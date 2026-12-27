package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// awaitProof waits for the other domain to release a source.
var awaitProof = (*store.AntigravityProofRound).Await

// unverifiedBatch reports a batch that may not touch Antigravity sources.
var unverifiedBatch = (*store.AntigravityPublication).Unverified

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
// sources share a transaction while their results are already reduced; a
// failing source rolls back alone and everything before it stays committed, as
// in the serial loop. See protect for how.
type usageWriter struct {
	s        *Service
	ctx      context.Context
	tx       *sql.Tx
	release  func()
	guard    *store.AntigravityPublication
	rows     int
	started  time.Time
	scoped   bool // the savepoint usage_source is open
	finish   func(...perftrace.Count)
	pending  []usagePublication
	applied  func(usagePublication)
	failures *ingest.FailureCache
	// A failed savepoint may leave earlier successful writes open. Failure
	// registration can wait for a loan, so drain it only after releasing SQL.
	deferred []func()
	// unread holds the failures of transcripts that were read only to check
	// the requests of other sources.
	unread error
}

// SourceAdmission is what the dependencies between sources allow for one of them.
type SourceAdmission uint8

const (
	// AdmitSource lets the source publish as if it had no dependency.
	AdmitSource SourceAdmission = iota
	// AdmitWhole requires one transaction for the whole source, without
	// prefix blocks. A takeover written by the callback commits with it.
	AdmitWhole
	// HoldSource writes nothing, and undoes what the callback wrote for this
	// answer. The source keeps its checkpoint, its replay marks and an
	// uncommitted coverage row, and is asked for again next time.
	HoldSource
)

// SourceClaim is one source about to publish. Events are the ones not yet
// written: all of them at first, fewer before each later prefix block.
type SourceClaim struct {
	Key     sourceid.Key
	Session string
	Events  []Event
	// Unchanged means that nothing of the source would be written but its
	// coverage and checkpoint metadata. Its facts are already counted, so
	// there is nothing to take over: the callback only answers whether the
	// source may be covered, and whatever it writes is undone.
	Unchanged bool
}

// AdmissionFunc answers for a source inside the transaction that would write
// it. It is asked before the bulk insert, before each prefix block, before a
// regular publication, and before a source is reused unread. What it writes is
// undone with the source. An answer must not become stricter between the
// blocks of one source, because a committed block is counted. The source then
// fails with ErrAdmissionTightened, and the next scan asks for all of it.
type AdmissionFunc func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error)

// ErrAdmissionTightened reports an answer that an already committed prefix
// block of the same source contradicts.
var ErrAdmissionTightened = fmt.Errorf("usage source admission changed between blocks: %w", ingest.ErrSourceChanged)

func (s *Service) admitSource(ctx context.Context, tx *sql.Tx, p *preparedSource) (SourceAdmission, error) {
	if s.Admission == nil {
		return AdmitSource, nil
	}
	admission, err := s.askAdmission(ctx, tx, SourceClaim{Key: p.entry.sourceKey(), Session: p.state.session, Events: p.events})
	if err == nil && p.split && admission != AdmitSource {
		err = ingest.SourceFailure(p.entry.source(), ErrAdmissionTightened)
	}
	return admission, err
}

// admitUnchanged asks for a source whose facts are already counted.
func (s *Service) admitUnchanged(ctx context.Context, tx *sql.Tx, entry InventoryEntry) (held bool, err error) {
	if held, err := s.holdClaudeCompanion(ctx, tx, entry); err != nil || held {
		return held, err
	}
	if s.Admission == nil {
		return false, nil
	}
	admission, err := s.askAdmission(ctx, tx, SourceClaim{Key: entry.sourceKey(), Session: entry.replaySession, Unchanged: true})
	return admission == HoldSource, err
}

// askAdmission keeps the callback's writes only for an admitted source that
// is about to be written.
func (s *Service) askAdmission(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT usage_admission"); err != nil {
		return HoldSource, err
	}
	admission, err := s.Admission(ctx, tx, claim)
	if err != nil || admission == HoldSource || claim.Unchanged {
		if _, undoErr := tx.ExecContext(ctx, "ROLLBACK TO usage_admission"); undoErr != nil {
			return HoldSource, errors.Join(err, undoErr)
		}
	}
	if _, releaseErr := tx.ExecContext(ctx, "RELEASE usage_admission"); releaseErr != nil {
		return HoldSource, errors.Join(err, releaseErr)
	}
	return admission, err
}

// HeldSources lists the sources Admission held in the last scan or rebuild of
// this service, or in all of its batches since FinalizeInventory. A round that
// finalizes with another service must not do so while a batch held a source.
func (s *Service) HeldSources() []string { return slices.Clone(s.held) }

// Keep only the observations and counters until the real commit, not the
// reducer's events or tools. Releasing a savepoint does not publish a source.
type usagePublication struct {
	captureConflict bool
	entry           InventoryEntry
	validate        func() error
	stats           map[string]int
	unchanged       bool
	held, unbound   bool
	claudeSessions  map[string]bool
	claudeFromStart bool
}

func (w *usageWriter) begin() error { return w.start(nil) }

// beginSource protects both the initial source write and any prefix reopens.
func (w *usageWriter) beginSource(p *preparedSource) error {
	fresh := w.tx == nil
	if err := w.start(p); err != nil {
		return err
	}
	if w.unverified() && p.touchesAntigravity() {
		if fresh {
			// No savepoint exists yet. A shared batch still belongs to its earlier sources.
			w.abort()
		}
		return ingest.SourceProofFailure(p.entry.source(), store.ErrAntigravityProofUnavailable)
	}
	return nil
}

func (w *usageWriter) start(p *preparedSource) error {
	if w.tx != nil {
		return nil
	}
	finishWait := perftrace.Span(perftrace.UsagePublicationWait)
	defer finishWait()
	var err error
	if round := w.s.ProofRound; round != nil {
		if p != nil && p.proof.candidate != nil {
			// A missing second observation may drop a prospective E, never
			// a dependency on a loan. A rejected local connection must not
			// be retried as an unguarded or independently admitted write.
			begin := p.proof.candidate.Begin
			if p.proof.change.Action == ingest.AntigravityProofBorrow {
				begin = p.proof.candidate.BeginBorrow
			}
			admitted := false
			w.guard, err = begin(w.ctx, w.s.Store.DB, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
				admitted = true
				return beginSourcePublication(ctx, db)
			})
			if !admitted && errors.Is(err, store.ErrAntigravityProofUnavailable) {
				if p.proof.change.Action == ingest.AntigravityProofBorrow {
					return ingest.SourceFailure(p.entry.source(), err)
				}
				p.proof.peer, p.proof.candidate = nil, nil
				err = nil
			}
		}
		if err == nil && w.guard == nil {
			w.guard, err = round.Begin(w.ctx, ingest.AntigravityProofUsage, w.s.Store.DB, beginSourcePublication)
		}
		if err != nil {
			return err
		}
		w.tx = w.guard.Tx
	} else {
		if p != nil && p.proof.candidate != nil {
			return store.ErrAntigravityProofUnavailable
		}
		w.tx, w.release, err = beginSourcePublication(w.ctx, w.s.Store.DB)
		if err != nil {
			return err
		}
	}
	w.rows = 0
	w.finish = perftrace.Span(perftrace.IngestWrite)
	w.started = time.Now()
	return nil
}

func (w *usageWriter) mark(path string) error {
	if w.guard != nil {
		return w.guard.Mark(path)
	}
	return nil
}

func (w *usageWriter) rememberFailure(entry InventoryEntry, cause error, replay bool) {
	failures := w.failures
	if failures == nil {
		failures = w.s.Failures
	}
	register := func() {
		w.s.ProofRound.RememberFailure(failures, entry.source(), cause, w.s.Home, replay)
	}
	if w.tx != nil {
		w.deferred = append(w.deferred, register)
		return
	}
	register()
}

// Every rolled-back native source must replay before it can lend again.
// Only the source whose observation failed owns the specific read error.
func (w *usageWriter) failedPublication(entry InventoryEntry, cause error) {
	if entry.native == nil {
		return
	}
	src := entry.source()
	var failure *ingest.SourceReadError
	if !errors.As(cause, &failure) || failure.Path != entry.Path {
		cause = ingest.SourceFailure(src, store.ErrAntigravityProofUnavailable)
	}
	w.rememberFailure(entry, cause, true)
}

func (w *usageWriter) end(rows int, cause error) {
	if w.release != nil {
		w.release()
	}
	w.finish(perftrace.Count{Key: "rows", Value: int64(rows)})
	pending, deferred := w.pending, w.deferred
	w.tx, w.guard, w.release, w.finish, w.pending, w.deferred = nil, nil, nil, nil, nil, nil
	w.scoped = false
	for _, result := range pending {
		if cause == nil && result.held {
			w.s.held = append(w.s.held, result.entry.Path)
		}
		if cause == nil && result.unbound {
			w.s.unbound = append(w.s.unbound, result.entry)
		}
		if cause != nil {
			w.failedPublication(result.entry, cause)
			continue
		}
		result.entry.claudeHistory.observe(result.entry, result.claudeSessions, result.claudeFromStart)
		if w.applied != nil {
			w.applied(result)
		}
	}
	for _, register := range deferred {
		register()
	}
}

// commit ends the open transaction, if any.
func (w *usageWriter) commit() error {
	if w.tx == nil {
		return nil
	}
	for _, result := range w.pending {
		if result.validate != nil {
			if err := result.validate(); err != nil {
				w.rollback(err)
				if canceled := w.ctx.Err(); canceled != nil {
					return canceled
				}
				return err
			}
		}
	}
	if err := w.ctx.Err(); err != nil {
		w.rollback(err)
		return err
	}
	finishCommit := perftrace.Span(perftrace.UsageCommit)
	var err error
	if w.guard != nil {
		err = w.guard.Commit()
	} else {
		err = w.tx.Commit()
	}
	finishCommit()
	w.end(w.rows, err)
	return err
}

func (w *usageWriter) abort() { w.rollback(nil) }

func (w *usageWriter) rollback(cause error) {
	if w.tx == nil {
		return
	}
	if w.guard != nil {
		_ = w.guard.Rollback()
	} else {
		_ = w.tx.Rollback()
	}
	if cause == nil {
		cause = store.ErrAntigravityProofUnavailable
	}
	w.end(0, cause)
}

func (w *usageWriter) savepoint(statement string) error {
	_, err := w.tx.ExecContext(w.ctx, statement)
	return err
}

// protect makes the writes of p that follow revocable on their own. A savepoint
// is needed only when the transaction holds something else to keep. SQLite
// keeps the original of every page changed under it in memory, and walks that
// whole list as each later statement ends, so a large source would pay for its
// size once per row. The first source of a transaction rolls all of it back.
func (w *usageWriter) protect(p *preparedSource) error {
	if len(w.pending) == 0 && !p.touchesAntigravity() {
		return nil
	}
	if err := w.savepoint("SAVEPOINT usage_source"); err != nil {
		return err
	}
	w.scoped = true
	return nil
}

// write publishes p and closes it. A candidate must be checked outside all
// local transactions. Reprepare at most once, as for a stale local checkpoint.
func (w *usageWriter) write(p *preparedSource, nextReady bool) (bool, error) {
	defer p.close()
	if p.entry.native != nil && p.proof.round != w.s.ProofRound {
		w.failedPublication(p.entry, store.ErrAntigravityProofUnavailable)
		return false, store.ErrAntigravityProofUnavailable
	}
	for attempt := 0; ; attempt++ {
		exclusive := p.proof.candidate != nil
		if !exclusive && p.proof.change.Action == ingest.AntigravityProofBorrow {
			return false, ingest.SourceFailure(p.entry.source(), store.ErrAntigravityProofUnavailable)
		}
		// Native sources revalidate at commit. Keep that rollback scoped
		// to a single source, including when no peer proof is involved.
		isolate := exclusive || p.entry.native != nil
		if isolate || p.rows() >= writeTxRows {
			if err := w.commit(); err != nil {
				return false, err
			}
		}
		if err := w.checkClaudeRequests(p); err != nil {
			return false, err
		}
		err := w.beginSource(p)
		if err == nil && p.touchesAntigravity() {
			err = w.mark(p.entry.Path)
		}
		current := true
		if err == nil {
			current, err = w.s.checkpointCurrent(w.ctx, w.tx, p)
		}
		if err == nil && current {
			committed, writeErr := w.writeCurrent(p, nextReady && !isolate && attempt == 0)
			if writeErr == nil || !exclusive {
				return committed, writeErr
			}
			w.abort()
			// The peer can disappear even after its second observation. Only
			// an independent read may retry after that rollback. Prepare it
			// anew so rolled-back fact merges and counters cannot escape.
			if !errors.Is(writeErr, store.ErrAntigravityProofUnavailable) {
				return committed, writeErr
			}
			if p.proof.change.Action == ingest.AntigravityProofBorrow {
				// A newly failed lender can still have a valid target P.
				return committed, ingest.SourceFailure(p.entry.source(), writeErr)
			}
			if p.proof.candidate == nil || p.proof.candidate.Target() != nil {
				return false, writeErr
			}
		} else {
			if exclusive {
				w.abort()
			}
			if err != nil && !errors.Is(err, store.ErrAntigravityProofBusy) {
				if !ingest.IsSourceReadError(err) {
					w.failedPublication(p.entry, err)
				}
				return false, err
			}
		}
		busy := errors.Is(err, store.ErrAntigravityProofBusy)
		if err := w.commit(); err != nil {
			return false, err
		}
		if attempt != 0 {
			if p.entry.native != nil {
				return false, ingest.SourceFailure(p.entry.source(), ingest.ErrSourceChanged)
			}
			return false, errUsageSourceChanged
		}
		p.close()
		if busy {
			awaitProof(w.s.ProofRound, w.ctx, p.entry.Path)
		}
		var coordinator *ingest.Coordinator
		if p.entry.native != nil {
			coordinator = w.s.Coordinator // native metrics only, never a shared stream
		}
		retry, err := w.s.prepareSource(w.ctx, p.entry, p.forceRebuild, coordinator)
		if err != nil {
			return false, err
		}
		*p = *retry
	}
}

// checkClaudeRequests runs before p's transaction. Earlier sources are
// committed first when a transcript must be read, and what they recorded
// counts, so that each transcript is read once however many sources need it.
func (w *usageWriter) checkClaudeRequests(p *preparedSource) error {
	if len(p.claudeCaptured) == 0 {
		return nil
	}
	var paths []string
	var err error
	if w.tx != nil {
		paths, err = uncheckedClaudeSources(w.ctx, w.tx, p)
	} else {
		paths, err = uncheckedClaudeSources(w.ctx, w.s.Store.DB, p)
	}
	if err != nil || len(paths) == 0 {
		return err
	}
	if err := w.commit(); err != nil {
		return err
	}
	return w.s.checkClaudeRequests(w.ctx, p, paths, func(entry InventoryEntry, failure error) {
		w.rememberFailure(entry, failure, false)
		w.unread = errors.Join(w.unread, failure)
	})
}

func (w *usageWriter) writeCurrent(p *preparedSource, nextReady bool) (committed bool, err error) {
	// A failure settling a prior batch must not affect a source whose
	// publication has not started. Account for this write only here.
	defer func() {
		if !committed && err != nil && !ingest.IsSourceReadError(err) {
			w.failedPublication(p.entry, err)
		}
	}()
	if err := w.protect(p); err != nil {
		return false, err
	}
	err = w.publish(p)
	if err != nil && !w.scoped {
		w.abort()
		return false, err
	}
	if err != nil {
		if rollbackErr := w.savepoint("ROLLBACK TO usage_source"); rollbackErr != nil {
			w.abort()
			return false, rollbackErr
		}
	}
	if w.scoped {
		if releaseErr := w.savepoint("RELEASE usage_source"); releaseErr != nil {
			w.abort()
			return false, releaseErr
		}
		w.scoped = false
	}
	if err != nil {
		return false, err
	}
	result := usagePublication{entry: p.entry, stats: p.r, unchanged: p.unchanged, held: p.held, unbound: p.unbound}
	if !p.unchanged && !p.held && !p.unbound && p.cursor == p.entry.Size {
		result.claudeSessions, result.claudeFromStart = p.claudeSessions, p.claudeFromStart
	}
	if p.entry.native != nil {
		result.captureConflict = p.captureConflict
		result.validate = p.validateCaptured
	} else if p.entry.isClaudeCompanion() && !p.held {
		entry := p.entry
		result.validate = func() error {
			if err := entry.claudeHistory.validate(entry.Path); err != nil {
				return ingest.SourceFailure(entry.source(), err)
			}
			return nil
		}
	} else if len(p.codexPeers) > 0 {
		source, peers := p.entry.source(), p.codexPeers
		result.validate = func() error {
			if err := ingest.Validate(source); err != nil {
				return ingest.SourceFailure(source, err)
			}
			return peers.validate()
		}
	}
	w.pending = append(w.pending, result)
	w.rows += p.rows()
	if w.rows < writeTxRows && nextReady && time.Since(w.started) < writeTxTime {
		return false, nil
	}
	return true, w.commit()
}

// unverified reports a batch whose connection proves nothing about which
// database it writes. It may carry only what has no part in proofs.
func (w *usageWriter) unverified() bool { return unverifiedBatch(w.guard) }

func (w *usageWriter) publish(p *preparedSource) (err error) {
	if p.unchanged {
		var err error
		if p.held, err = w.s.admitUnchanged(w.ctx, w.tx, p.entry); err != nil || p.held {
			return err
		}
		return w.s.commitUnchangedCoverageTx(w.ctx, w.tx, p.entry)
	}
	if err := p.validate(); err != nil {
		return err
	}
	if p.held, err = w.s.holdClaudeCompanion(w.ctx, w.tx, p.entry); err != nil || p.held {
		if p.held {
			p.r = newSourceStats()
		}
		return err
	}
	if err := w.publishPrefix(p); err != nil {
		return err
	}
	return w.s.publishPrepared(w.ctx, w.tx, p)
}

// publishPrefix commits the facts of a large first import in transactions of
// at most writeTxRows rows, leaving the last block for publishPrepared. Those
// commits expose only a prefix of a source no query has seen before. The
// checkpoint row, signals, turn classification, sessions and coverage commit
// with the last block, so a crash leaves no checkpoint and the next scan
// imports the source again over the committed prefix. A rewritten or reset
// source is never split: its replacement must not become visible in parts.
// Nor is a file of model calls, which may hold the calls of many messages.
func (w *usageWriter) publishPrefix(p *preparedSource) error {
	if p.found || p.reset || p.entry.native != nil || p.entry.format == ingest.FormatClaudeModelCalls || ingest.CompressedIdentity(p.entry.Identity) || len(p.events)+len(p.tools) <= writeTxRows {
		return nil
	}
	if err := w.commit(); err != nil {
		return err
	}
	checked := false
	for len(p.events)+len(p.tools) > writeTxRows {
		events := p.events[:min(len(p.events), writeTxRows)]
		tools := p.tools[:min(len(p.tools), writeTxRows-len(events))]
		if err := w.beginSource(p); err != nil {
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
		if !checked {
			// What this finds about older events is undone here. It commits
			// with p's checkpoint only, never with a prefix.
			if err := w.savepoint("SAVEPOINT usage_source"); err != nil {
				return err
			}
			whole, err := p.mayRepeatClaudeRequest(w.ctx, w.tx)
			if err == nil {
				err = w.savepoint("ROLLBACK TO usage_source")
			}
			if err != nil {
				w.abort()
				return err
			}
			if err := w.savepoint("RELEASE usage_source"); err != nil {
				w.abort()
				return err
			}
			if whole {
				return w.protect(p)
			}
			checked = true
		}
		if w.s.Admission != nil {
			// A takeover belongs to the source: it is undone with it.
			if err := w.savepoint("SAVEPOINT usage_source"); err != nil {
				w.abort()
				return err
			}
			admission, err := w.s.admitSource(w.ctx, w.tx, p)
			if err != nil {
				w.abort()
				return err
			}
			if admission != AdmitSource {
				p.admission, p.admissionAsked = admission, true
				w.scoped = true
				return nil
			}
			if err := w.savepoint("RELEASE usage_source"); err != nil {
				w.abort()
				return err
			}
		}
		if p.entry.Client == "codex" && p.thread.Valid {
			batch, err := store.BeginRolloutSettlement(w.ctx, w.tx, p.thread.String)
			if err != nil {
				w.abort()
				return err
			}
			if batch.HasObservations() {
				// A takeover publishes its verified source row and new owner
				// together. Unrelated imports can still commit prefix blocks.
				return w.protect(p)
			}
		}
		if p.entry.Client == "codex" {
			var missing map[[2]string][]string
			if err := p.includeMissingLegacyCopies(w.ctx, w.tx, &missing); err != nil {
				w.abort()
				return err
			}
			booked, err := p.findReplayKeys(w.ctx, w.tx)
			if err != nil {
				w.abort()
				return err
			}
			for _, state := range booked {
				if state == replayAlias {
					return w.protect(p)
				}
			}
			held, err := p.holdRelocatedLegacy(w.ctx, w.tx)
			if err != nil {
				w.abort()
				return err
			}
			if held || len(missing) != 0 {
				return w.protect(p)
			}
		}
		if _, err := publishFacts(w.ctx, w.tx, p.entry.Path, true, events, tools, p.r, p); err != nil {
			w.abort()
			return err
		}
		w.rows = len(events) + len(tools)
		if err := w.commit(); err != nil {
			return err
		}
		p.split = true
		p.recognizedUsagePrefix = p.recognizedUsagePrefix || len(events) > 0
		p.events, p.tools = p.events[len(events):], p.tools[len(tools):]
	}
	if err := w.beginSource(p); err != nil {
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
	return w.protect(p)
}

// validatePrefix avoids rereading the entire captured source for every block
// while its stable filesystem generation is unchanged. A changed generation
// still requires the original byte-range proof (including append-only growth).
func (w *usageWriter) validatePrefix(p *preparedSource) error {
	info, err := w.s.stat(p.entry.Path)
	if err != nil {
		return ingest.SourceFailure(p.entry.source(), err)
	}
	identity, changed, stable := ingest.FileGeneration(info)
	if p.entry.Stable && stable && identity == p.entry.Identity && changed == p.entry.ChangedAt && info.Size() == p.entry.Size && info.ModTime().UnixNano() == p.entry.ModifiedAt {
		return nil
	}
	return p.validate()
}

func (w *usageWriter) writeReduced(_ int, p *preparedSource, nextReady bool) (bool, error) {
	committed, err := w.write(p, nextReady)
	// write may have flushed a different source's pending transaction.
	var failure *ingest.SourceReadError
	// A settled publication already registered its rollback.
	if !committed && errors.As(err, &failure) && failure.Path == p.entry.Path {
		w.rememberFailure(p.entry, failure, p.forceRebuild)
	}
	return committed, err
}

// scanSources reduces entries in parallel and publishes them in order. stats
// receives each source's counts after its publication.
func (s *Service) scanSources(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache, forceRebuild func(InventoryEntry) bool, stats func(map[string]int)) error {
	if len(entries) == 0 {
		return nil
	}
	if !s.acceptsFailureCache(failures) {
		return store.ErrAntigravityProofUnavailable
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
	writer := &usageWriter{s: s, ctx: ctx, failures: failures}
	defer writer.abort()
	var sourceErrors error
	writer.applied = func(result usagePublication) {
		stats(result.stats)
		if result.held {
			return
		}
		if result.captureConflict {
			conflict := ingest.SourceFailure(result.entry.source(), errAntigravityEventConflict)
			s.ProofRound.RememberFailure(failures, result.entry.source(), conflict, s.Home, true)
			sourceErrors = errors.Join(sourceErrors, conflict)
		} else if !result.unchanged {
			failures.Clear(result.entry.Path)
		} else if result.validate != nil {
			failures.ClearConfirmed(result.entry.source())
		}
	}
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
			if err := failures.KnownFor(entry.source(), ingest.DomainUsage); err != nil {
				if s.Coordinator != nil {
					s.Coordinator.Discard(entry.Path, ingest.ConsumerUsage)
				}
				return ingest.Reduced[*preparedSource]{Err: err}
			}
			finish := perftrace.Span(perftrace.IngestReduce)
			p, err := s.prepareSource(ctx, entry, forceRebuild(entry), s.Coordinator)
			finish()
			if err != nil {
				s.ProofRound.RememberFailure(failures, entry.source(), err, s.Home, forceRebuild(entry))
				return ingest.Reduced[*preparedSource]{Err: err}
			}
			p.forceRebuild = forceRebuild(entry)
			if s.afterSourceReduced != nil {
				s.afterSourceReduced(entry.Path)
			}
			return ingest.Reduced[*preparedSource]{Value: p, Weight: p.weight(), Discard: p.close}
		},
		writer.writeReduced,
		writer.commit,
	)
	if err != nil {
		return err
	}
	return errors.Join(sourceErrors, writer.unread)
}

// commitUnchangedCoverageTx is commitUnchangedSourcesCoverage for one entry
// inside the caller's transaction. It accepts the checkpoints the inventory
// reuses.
func (s *Service) commitUnchangedCoverageTx(ctx context.Context, tx *sql.Tx, entry InventoryEntry) error {
	if s.CoverageInventoryID == "" && !entry.needsSourceIdentity {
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
	if errors.Is(err, sql.ErrNoRows) || err == nil && entry.usageRevision().Outdated(parserVersion) {
		return errUsageSourceChanged
	}
	if err != nil {
		return err
	}
	if err := store.FillUsageSourceIdentity(ctx, tx, entry.sourceKey()); err != nil {
		return err
	}
	return store.CommitUsageSourceCoverage(ctx, tx, s.CoverageInventoryID, entry.Path, entry.Identity, entry.Client, entry.Size, ingest.CoverageOffset(entry.Identity, entry.Size, cursor))
}
