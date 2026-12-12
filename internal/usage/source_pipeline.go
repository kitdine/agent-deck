package usage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/store"
)

// writeTxRows and writeTxTime bound the work grouped into one write
// transaction: a group commits once it holds writeTxRows rows or has been open
// writeTxTime, since a source's fixed publication cost is not proportional to
// its rows. A source is never split beyond its blocks, so a larger source still
// commits alone.
const (
	writeTxRows = 512
	writeTxTime = 25 * time.Millisecond
)

// usageWriter publishes reduced sources in inventory order. Consecutive small
// sources share a transaction while their results are already reduced; each
// source runs under its own savepoint so a failing source rolls back alone and
// everything before it stays committed, as in the serial loop.
type usageWriter struct {
	round   *GuardianRound
	pending []guardianCommit
	s       *Service
	ctx     context.Context
	tx      *sql.Tx
	release func()
	rows    int
	started time.Time
	finish  func(...perftrace.Count)
}

func (w *usageWriter) begin() error {
	if w.tx != nil {
		return nil
	}
	finishWait := perftrace.Span(perftrace.UsagePublicationWait)
	tx, release, err := beginSourcePublication(w.ctx, w.s.Store.DB)
	finishWait()
	if err != nil {
		return err
	}
	if w.round != nil {
		// Check once under each new write lock, before a stale checkpoint
		// can commit an external revision as part of this round. Later
		// sources in this transaction see the writer's own changes.
		if err = w.round.checkHead(w.ctx, tx); err == nil {
			err = w.round.verifyRevision(w.ctx, tx)
		}
		if err != nil {
			release()
			return err
		}
	}
	w.tx, w.release, w.rows = tx, release, 0
	w.finish = perftrace.Span(perftrace.IngestWrite)
	w.started = time.Now()
	return nil
}

// commit ends the open transaction, if any.
func (w *usageWriter) commit() error {
	if w.tx == nil {
		return nil
	}
	finishCommit := perftrace.Span(perftrace.UsageCommit)
	var err error
	if w.round != nil {
		err = w.round.commit(w.ctx, w.tx)
	} else {
		err = w.tx.Commit()
	}
	if err == nil {
		for _, receipt := range w.pending {
			w.round.committed(receipt)
		}
	}
	w.pending = nil
	finishCommit()
	w.release()
	w.finish(perftrace.Count{Key: "rows", Value: int64(w.rows)})
	w.tx, w.release, w.finish = nil, nil, nil
	return err
}

// abort rolls back the open transaction, if any.
func (w *usageWriter) abort() {
	w.pending = nil
	if w.tx == nil {
		return
	}
	_ = w.tx.Rollback()
	w.release()
	w.finish(perftrace.Count{Key: "rows", Value: 0})
	w.tx, w.release, w.finish = nil, nil, nil
}

func (w *usageWriter) savepoint(statement string) error {
	_, err := w.tx.ExecContext(w.ctx, statement)
	return err
}

// write publishes p and closes it. It reports whether everything written so
// far is committed.
func (w *usageWriter) write(p *preparedSource, nextReady bool) (bool, error) {
	defer p.close()
	if err := w.begin(); err != nil {
		return false, err
	}
	if err := w.savepoint("SAVEPOINT usage_source"); err != nil {
		return false, err
	}
	err := w.publish(p)
	var receipt guardianCommit
	if err == nil && w.round != nil {
		receipt, err = w.round.receipt(w.ctx, w.tx, p)
	}
	if err != nil && w.tx != nil {
		if rollbackErr := w.savepoint("ROLLBACK TO usage_source"); rollbackErr != nil {
			w.abort()
			return false, rollbackErr
		}
	}
	if w.tx != nil {
		if releaseErr := w.savepoint("RELEASE usage_source"); releaseErr != nil {
			w.abort()
			return false, releaseErr
		}
	}
	if err != nil {
		return false, err
	}
	if w.round != nil {
		w.pending = append(w.pending, receipt)
	}
	w.rows += p.rows()
	if w.rows < writeTxRows && nextReady && time.Since(w.started) < writeTxTime {
		return false, nil
	}
	return true, w.commit()
}

func (w *usageWriter) publish(p *preparedSource) error {
	current, err := w.s.checkpointCurrent(w.ctx, w.tx, p)
	if err != nil {
		return err
	}
	if !current {
		if p.supplement != nil {
			return ingest.SourceFailure(p.entry.source(), ingest.ErrSourceChanged)
		}
		// An earlier source in this round published state this reduce read.
		// Recompute from the committed state; the shared stream is consumed,
		// so the source is read directly, once.
		if err = w.commit(); err != nil {
			return err
		}
		p.close()
		retry, prepareErr := w.s.prepareSourceForPlan(w.ctx, p.entry, p.forceRebuild, nil, codexReplayEvidence{}, w.round.proofs())
		if prepareErr != nil {
			return prepareErr
		}
		defer retry.close()
		if err = w.begin(); err != nil {
			return err
		}
		if err = w.savepoint("SAVEPOINT usage_source"); err != nil {
			return err
		}
		*p = *retry
		retry.file = nil
		if current, err = w.s.checkpointCurrent(w.ctx, w.tx, p); err != nil {
			return err
		}
		if !current {
			return errUsageSourceChanged
		}
	}
	if p.unchanged {
		return w.s.commitUnchangedCoverageTx(w.ctx, w.tx, p.entry)
	}
	if err = p.validate(); err != nil {
		return err
	}
	if p.supplement != nil {
		if w.round == nil {
			return errCodexEvidence
		}
		return w.round.publishSupplement(w.ctx, w.tx, p)
	}
	if err = w.publishPrefix(p); err != nil {
		return err
	}
	return w.s.publishPreparedInRound(w.ctx, w.tx, p, w.round)
}

// publishPrefix commits the facts of a large first import in transactions of
// at most writeTxRows rows, leaving the last block for publishPrepared. Those
// commits expose only a prefix of a source no query has seen before. The
// checkpoint row, signals, turn classification, sessions and coverage commit
// with the last block, so a crash leaves no checkpoint and the next scan
// imports the source again over the committed prefix. A rewritten or reset
// source is never split: its replacement must not become visible in parts.
func (w *usageWriter) publishPrefix(p *preparedSource) error {
	// The proof reducer may suppress a legacy event anywhere in this
	// source. No block can precede the atomic native ledger swap.
	if p.proof != nil {
		return nil
	}
	if p.found || p.reset || p.entry.native != nil || ingest.CompressedIdentity(p.entry.Identity) || len(p.events)+len(p.tools) <= writeTxRows {
		return nil
	}
	if err := w.commit(); err != nil {
		return err
	}
	for len(p.events)+len(p.tools) > writeTxRows {
		events := p.events[:min(len(p.events), writeTxRows)]
		tools := p.tools[:min(len(p.tools), writeTxRows-len(events))]
		if err := w.begin(); err != nil {
			return err
		}
		if current, err := w.s.checkpointCurrent(w.ctx, w.tx, p); err != nil || !current {
			w.abort()
			if err != nil {
				return err
			}
			return errUsageSourceChanged
		}
		if err := w.validatePrefix(p); err != nil {
			w.abort()
			return err
		}
		if _, err := publishFacts(w.ctx, w.tx, p.entry.Path, p.sourceThreads(), true, events, tools, p.r); err != nil {
			w.abort()
			return err
		}
		w.rows = len(events) + len(tools)
		if err := w.commit(); err != nil {
			return err
		}
		p.events, p.tools = p.events[len(events):], p.tools[len(tools):]
	}
	if err := w.begin(); err != nil {
		return err
	}
	if current, err := w.s.checkpointCurrent(w.ctx, w.tx, p); err != nil || !current {
		w.abort()
		if err != nil {
			return err
		}
		return errUsageSourceChanged
	}
	if err := w.validatePrefix(p); err != nil {
		w.abort()
		return err
	}
	return w.savepoint("SAVEPOINT usage_source")
}

// validatePrefix avoids rereading the entire captured source for every block
// while its stable filesystem generation is unchanged. A changed generation
// still requires the original byte-range proof (including append-only growth).
func (w *usageWriter) validatePrefix(p *preparedSource) error {
	info, err := w.s.stat(p.entry.Path)
	if err != nil {
		return err
	}
	identity, changed, stable := ingest.FileGeneration(info)
	if p.entry.Stable && stable && identity == p.entry.Identity && changed == p.entry.ChangedAt && info.Size() == p.entry.Size && info.ModTime().UnixNano() == p.entry.ModifiedAt {
		return nil
	}
	return p.validate()
}

// scanSources reduces entries in parallel and publishes them in order. stats
// receives each source's counts after its publication.
func (s *Service) scanSources(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache, forceRebuild func(InventoryEntry) bool, stats func(map[string]int)) error {
	return s.scanSourcesInRound(ctx, entries, failures, forceRebuild, stats, nil)
}

func (s *Service) scanSourcesInRound(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache,
	forceRebuild func(InventoryEntry) bool, stats func(map[string]int), round *GuardianRound) error {
	if len(entries) == 0 {
		return nil
	}
	options := ingest.OrderedOptions{Workers: ingest.ReduceWorkers()}
	if s.ReduceWorkers > 0 {
		options.Workers = s.ReduceWorkers
	}
	options.Window = 2 * options.Workers
	if s.Coordinator != nil {
		options.Budget = s.Coordinator
		// A failed source's stream is never drained, so the shared reader
		// would block on it while later reductions wait for that reader.
		options.Abort = func() { s.Coordinator.ConsumerDone(ingest.ConsumerUsage) }
	}
	writer := &usageWriter{s: s, ctx: ctx, round: round}
	defer writer.abort()
	var sourceErrors error
	options.Recover = func(err error) bool {
		if ctx.Err() != nil || !ingest.IsSourceReadError(err) {
			return false
		}
		sourceErrors = errors.Join(sourceErrors, err)
		return true
	}
	err := ingest.Ordered(ctx, len(entries), options,
		func(index int) ingest.Reduced[*preparedSource] {
			entry := entries[index]
			if err := failures.Known(entry.source()); err != nil {
				if s.Coordinator != nil {
					s.Coordinator.Discard(entry.Path, ingest.ConsumerUsage)
				}
				return ingest.Reduced[*preparedSource]{Err: err}
			}
			finish := perftrace.Span(perftrace.IngestReduce)
			p, err := s.prepareSourceForPlan(ctx, entry, forceRebuild(entry), s.Coordinator, codexReplayEvidence{}, round.proofs())
			finish()
			if err != nil {
				failures.Remember(entry.source(), err, s.Home, forceRebuild(entry))
				return ingest.Reduced[*preparedSource]{Err: err}
			}
			p.forceRebuild = forceRebuild(entry)
			return ingest.Reduced[*preparedSource]{Value: p, Weight: p.weight(), Discard: p.close}
		},
		func(_ int, p *preparedSource, nextReady bool) (bool, error) {
			committed, err := writer.write(p, nextReady)
			if err == nil {
				if round == nil {
					failures.Clear(p.entry.Path)
					stats(p.r)
				}
				if p.r["native_conflicts"] > 0 {
					sourceErrors = errors.Join(sourceErrors, ingest.SourceFailure(p.entry.source(), errAntigravityEventConflict))
				}
			} else {
				failures.Remember(p.entry.source(), err, s.Home, p.forceRebuild)
			}
			return committed, err
		},
		writer.commit,
	)
	if err != nil {
		return err
	}
	return sourceErrors
}

// commitUnchangedCoverageTx is commitUnchangedSourcesCoverage for one entry
// inside the caller's transaction. It accepts the checkpoints the inventory
// reuses.
func (s *Service) commitUnchangedCoverageTx(ctx context.Context, tx *sql.Tx, entry InventoryEntry) error {
	if s.CoverageInventoryID == "" {
		return nil
	}
	if entry.native != nil {
		if err := ingest.Validate(entry.source()); err != nil {
			return ingest.SourceFailure(entry.source(), err)
		}
	}
	var cursor int64
	var parserVersion int
	err := tx.QueryRowContext(ctx, `SELECT cursor,parser_version FROM usage_source_files WHERE path=? AND identity=? AND size=? AND modified_at=? AND changed_at=?`, entry.Path, entry.Identity, entry.Size, entry.ModifiedAt, entry.ChangedAt).Scan(&cursor, &parserVersion)
	if errors.Is(err, sql.ErrNoRows) || err == nil && usageParserOutdated(entry.Client, parserVersion) {
		return errUsageSourceChanged
	}
	if err != nil {
		return err
	}
	return store.CommitSourceCoverage(ctx, tx, s.CoverageInventoryID, entry.Path, entry.Identity, entry.Size, ingest.CoverageOffset(entry.Identity, entry.Size, cursor))
}
