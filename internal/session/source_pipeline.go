package session

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/store"
	sqlite3 "modernc.org/sqlite/lib"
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

// preparedUpdate is one session source's reduce result.
type preparedUpdate struct {
	src        source
	update     sourceUpdate
	prepareErr error
	changed    bool
	documents  int
}

func (p preparedUpdate) rows() int {
	rows := 1
	for _, result := range p.update.results {
		rows += 1 + len(result.Documents)
	}
	return rows
}

func (p preparedUpdate) weight() int64 {
	var bytes int64
	for _, result := range p.update.results {
		for _, document := range result.Documents {
			bytes += int64(len(document.Text)) + 256
		}
		bytes += 512
	}
	return bytes
}

type pendingSource struct {
	source   ingest.Source
	validate func() error
	failure  error // Exact cause if final validation aborts an entire rebuild.
	// Ordered retains the result's budget until the batch settles. Reuse
	// that result for recovery without copying documents or reading ahead.
	prepared *preparedUpdate
}

type pendingFailure struct {
	source ingest.Source
	err    error
}

// sessionWriter publishes reduced sources in inventory order. Consecutive
// sources share a transaction while their results are already reduced; each
// runs under its own savepoint so a failing source rolls back alone and the
// sources before it stay committed, as in the serial loop.
type sessionWriter struct {
	ctx         context.Context
	db          *sql.DB
	round       *store.AntigravityProofRound
	publication *store.AntigravityPublication
	pending     []pendingSource
	failed      []pendingFailure
	report      func(bool, int, error)
	failures    *ingest.FailureCache
	home        string
	coordinator *ingest.Coordinator
	inventoryID string
	tx          *sql.Tx
	release     func()
	rows        int
	started     time.Time
	finish      func(...perftrace.Count)
	rereads     *sessionRereadPlan
}

var beginSessionPublication = beginSessionPublicationTx

// The scheduler and the transaction deadline normally determine the boundary.
// Tests can hold a particular batch open and mutate its files before commit.
var continueSessionBatch = func(started time.Time, nextReady bool) bool {
	return nextReady && time.Since(started) < writeTxTime
}

// Reserve the WAL writer before checkpoint reads can establish a snapshot.
// Use the connection's busy budget for cancellable admission only. The
// no-op UPDATE neither changes source rows nor fires row triggers.
func beginSessionPublicationTx(ctx context.Context, db *sql.DB) (tx *sql.Tx, release func(), err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	tx, err = beginSessionPublicationOnConn(ctx, conn)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return tx, func() { _ = conn.Close() }, nil
}

func beginSessionPublicationOnConn(ctx context.Context, conn *sql.Conn) (tx *sql.Tx, err error) {
	var timeoutMS int
	if err = conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeoutMS); err != nil {
		return nil, err
	}
	defer func() {
		_, restoreErr := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA busy_timeout=%d", timeoutMS))
		if err == nil && restoreErr == nil {
			return
		}
		if tx != nil {
			_ = tx.Rollback()
		}
		if restoreErr != nil {
			// Keep a changed connection setting out of the shared pool.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, restoreErr)
		}
		tx = nil
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		return
	}
	if tx, err = conn.BeginTx(ctx, nil); err != nil {
		return
	}

	deadline := time.Now().Add(time.Duration(timeoutMS) * time.Millisecond)
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		_, err = tx.ExecContext(ctx, "UPDATE session_sources SET cursor=cursor WHERE 0")
		if canceled := ctx.Err(); canceled != nil {
			err = canceled
		}
		if err == nil {
			return
		}
		remaining := time.Until(deadline)
		var coded interface{ Code() int }
		if !errors.As(err, &coded) || coded.Code() != sqlite3.SQLITE_BUSY || remaining <= 0 {
			return
		}
		timer := time.NewTimer(min(10*time.Millisecond, remaining))
		select {
		case <-ctx.Done():
			timer.Stop()
			err = ctx.Err()
			return
		case <-timer.C:
		}
	}
}

func (w *sessionWriter) begin() error {
	return w.start(nil)
}

// beginSource admits the prepared source on the current reservation. All
// source reopens go through here before creating a savepoint or writing rows.
func (w *sessionWriter) beginSource(p *preparedUpdate) error {
	proof := p.update.publication
	if proof != nil && proof.candidate == nil {
		proof = nil
	}
	fresh := w.tx == nil
	if err := w.start(proof); err != nil {
		return err
	}
	if err := w.refuseUnverified(p); err != nil {
		if fresh {
			// A rejected reservation has no source savepoint to roll back to.
			w.abort()
		}
		return err
	}
	return nil
}

func (w *sessionWriter) start(proof *sessionProof) error {
	if w.tx != nil {
		if proof != nil {
			return store.ErrAntigravityProofUnavailable
		}
		return nil
	}
	var err error
	begin := beginSessionPublication
	if w.rereads != nil && w.rereads.conn != nil {
		begin = w.rereads.begin
	}
	switch {
	case proof != nil && proof.change.Action == ingest.AntigravityProofBorrow:
		w.publication, err = proof.candidate.BeginBorrow(w.ctx, w.db, begin)
	case proof != nil:
		w.publication, err = proof.candidate.Begin(w.ctx, w.db, begin)
	case w.round != nil:
		w.publication, err = w.round.Begin(w.ctx, ingest.AntigravityProofSession, w.db, begin)
	default:
		w.tx, w.release, err = begin(w.ctx, w.db)
	}
	if err != nil {
		return err
	}
	if w.publication != nil {
		w.tx = w.publication.Tx
	}
	w.rereads.verify(w.ctx, w.tx)
	w.rows = 0
	w.finish = perftrace.Span(perftrace.IngestWrite)
	w.started = time.Now()
	return nil
}

func (w *sessionWriter) mark(path string) error {
	if w.publication != nil {
		return w.publication.Mark(path)
	}
	return nil
}

func (w *sessionWriter) commit() error {
	if w.tx == nil {
		return nil
	}
	for i, pending := range w.pending {
		if pending.validate == nil {
			continue
		}
		if err := pending.validate(); err != nil {
			if w.report != nil && ingest.IsSourceReadError(err) {
				return w.recoverBatch(i, err)
			}
			w.pending[i].failure = err
			w.abort()
			if w.report != nil {
				return batchCommitError{err}
			}
			return err
		}
	}
	// Validate first so cancellation cannot hide a source change. A canceled
	// transaction may already have been rolled back by database/sql.
	if err := w.ctx.Err(); err != nil && w.report != nil {
		w.abort()
		return batchCommitError{err}
	}
	var err error
	if w.rereads != nil {
		w.rereads.committing = true
	}
	if w.publication != nil {
		err = w.publication.Commit()
	} else if err = w.tx.Commit(); err != nil {
		_ = w.tx.Rollback()
	}
	batch := w.report != nil && len(w.pending) != 0
	w.finishTransaction(w.rows, err == nil)
	if w.rereads != nil {
		w.rereads.committing = false
		if err != nil {
			w.rereads.close()
		}
	}
	if err != nil && batch {
		return batchCommitError{err}
	}
	return err
}

// A commit may have been requested by the next source. The failed batch
// already recorded its own failures and must not be attributed to that caller.
type batchCommitError struct{ error }

func (e batchCommitError) Unwrap() error { return e.error }

// A late file change invalidates the transaction, not its other sources.
// After rollback retry only the other prepared results, in order, under
// fresh writer guards. Each retry ends its transaction so a second change
// cannot trigger another replay of the same group. Exclusive writes are
// always alone, and rebuild uses its original all-or-nothing validation.
func (w *sessionWriter) recoverBatch(failed int, failure error) error {
	batch := w.pending
	w.pending = nil
	w.abort()
	w.remember(batch[failed].source, failure)
	// Cancellation or a fatal retry leaves the remaining writes rolled back.
	// Preserve the actual validation failure even if it comes later in order.
	stop := func(from int, err error) error {
		for i := from; i < len(batch); i++ {
			if i != failed {
				w.rememberRollback(batch[i])
			}
		}
		return batchCommitError{err}
	}
	for i, item := range batch {
		if err := w.ctx.Err(); err != nil {
			return stop(i, err)
		}
		if i == failed {
			w.report(false, 0, failure)
			continue
		}
		if _, err := w.write(item.prepared, false); err != nil {
			// A failed savepoint can leave its otherwise empty transaction open.
			w.abort()
			w.rememberWrite(item.prepared, err)
			if w.ctx.Err() != nil || !ingest.IsSourceReadError(err) {
				return stop(i+1, err)
			}
			w.report(false, 0, err)
		}
	}
	return nil
}

// An unchanged source contributed no publication to roll back. Its existing
// failure, if any, is resolved by a successful reread, or for a retryable
// failure of the same generation, by a committed confirmation.
func (w *sessionWriter) rememberRollback(item pendingSource) {
	if item.failure != nil {
		w.remember(item.source, item.failure)
	} else if item.prepared == nil || item.prepared.changed {
		w.remember(item.source, store.ErrAntigravityProofUnavailable)
	}
}

func (w *sessionWriter) rememberWrite(p *preparedUpdate, err error) {
	if p.changed || ingest.IsSourceReadError(err) {
		w.rememberAfterWrite(p.src.observed(), err)
	}
}

// Rebuilds and failed savepoints may leave a write transaction open.
// Registration can wait for a peer's loan commit, so only the ordered
// writer queues failures, and drains them after releasing its connection.
func (w *sessionWriter) rememberAfterWrite(src ingest.Source, err error) {
	if w.failures == nil {
		return
	}
	if w.tx != nil {
		w.failed = append(w.failed, pendingFailure{src, err})
		return
	}
	w.remember(src, err)
}

// FailureCache accepts only source failures. Preserve a storage error for
// the caller but prevent the rolled-back P from lending until a real retry.
func (w *sessionWriter) remember(src ingest.Source, err error) {
	if _, recorded := err.(batchCommitError); recorded {
		return
	}
	if w.round != nil && src.Native != nil && !ingest.IsSourceReadError(err) {
		err = ingest.SourceFailure(src, store.ErrAntigravityProofUnavailable)
	}
	w.round.RememberFailure(w.failures, src, err, w.home, false)
}

func (w *sessionWriter) finishTransaction(rows int, committed bool) {
	if w.release != nil {
		w.release()
	}
	w.finish(perftrace.Count{Key: "rows", Value: int64(rows)})
	w.tx, w.publication, w.release, w.finish = nil, nil, nil, nil
	for _, pending := range w.pending {
		if committed {
			p := pending.prepared
			if p == nil || p.src.native == nil || p.changed {
				w.failures.Clear(pending.source.Path)
			} else {
				// Preparation validated this same observation again.
				w.failures.ClearConfirmed(pending.source)
			}
		} else {
			w.rememberRollback(pending)
		}
	}
	for _, failure := range w.failed {
		w.remember(failure.source, failure.err)
	}
	w.failed = nil
	if committed && w.report != nil {
		for _, pending := range w.pending {
			p := pending.prepared
			w.report(p.changed, p.documents, nil)
		}
	}
	w.pending = nil
}

func (w *sessionWriter) exec(statement string) error {
	_, err := w.tx.ExecContext(w.ctx, statement)
	return err
}

func (w *sessionWriter) write(p *preparedUpdate, nextReady bool) (bool, error) {
	// A prior batch's commit error must never be treated as the loss of
	// this source's target. The fresh peer read requires an idle writer.
	if proof := p.update.publication; proof != nil && proof.candidate != nil {
		if err := w.commit(); err != nil {
			return false, err
		}
	}
	// A reservation never waits behind another domain's writer. Release the
	// batch, then wait with nothing held and reprepare at most once, just as
	// for a stale checkpoint.
	for attempt := 0; ; attempt++ {
		committed, err := w.writeAttempt(p, nextReady)
		if err == nil || p.src.native == nil || w.round == nil {
			return committed, err
		}
		busy := errors.Is(err, store.ErrAntigravityProofBusy)
		if !busy && !errors.Is(err, store.ErrAntigravityProofUnavailable) {
			return committed, err
		}
		if w.tx != nil {
			if commitErr := w.commit(); commitErr != nil {
				return false, commitErr
			}
		}
		if busy && attempt == 0 {
			awaitProof(w.round, w.ctx, p.src.path)
			p.update, p.changed, err = w.prepareAgain(p.src)
			if err != nil {
				return false, err
			}
			continue
		}
		if proof := p.update.publication; proof != nil && proof.candidate != nil {
			if proof.change.Action == ingest.AntigravityProofBorrow {
				if _, recorded := err.(batchCommitError); recorded {
					// The failed commit already registered the rollback.
					return false, batchCommitError{proof.unavailable()}
				}
				return false, proof.unavailable()
			}
			// Losing the target cannot undo an independent clean read. Start
			// a new guarded local transaction, rechecking without issuing E.
			proof.candidate = nil
			committed, err = w.writeAttempt(p, nextReady)
			if errors.Is(err, store.ErrAntigravityProofBusy) {
				// The other domain still holds the source. Refuse this source
				// alone and keep the rest of the round.
				if w.tx != nil {
					if commitErr := w.commit(); commitErr != nil {
						return false, commitErr
					}
				}
				return false, ingest.SourceFailure(p.src.observed(), err)
			}
			return committed, err
		}
		if busy {
			return false, ingest.SourceFailure(p.src.observed(), err)
		}
		return false, err
	}
}

func (w *sessionWriter) writeAttempt(p *preparedUpdate, nextReady bool) (bool, error) {
	if err := w.beginSource(p); err != nil {
		return false, err
	}
	if err := w.exec("SAVEPOINT session_source"); err != nil {
		return false, err
	}
	err := w.publish(p)
	if err != nil && w.tx != nil {
		if rollbackErr := w.exec("ROLLBACK TO session_source"); rollbackErr != nil {
			w.abort()
			return false, rollbackErr
		}
	}
	if w.tx != nil {
		if releaseErr := w.exec("RELEASE session_source"); releaseErr != nil {
			w.abort()
			return false, releaseErr
		}
	}
	if err != nil {
		return false, err
	}
	w.rows += p.rows()
	if w.report != nil || p.src.native != nil && p.changed {
		item := pendingSource{source: p.src.observed(), prepared: p}
		if p.src.native != nil && p.changed {
			item.validate = p.update.validateRollout
		}
		w.pending = append(w.pending, item)
	}
	exclusive := p.update.publication != nil && p.update.publication.candidate != nil
	if !exclusive && w.rows < writeTxRows && continueSessionBatch(w.started, nextReady) {
		return false, nil
	}
	return true, w.commit()
}

func (w *sessionWriter) publish(p *preparedUpdate) error {
	current, err := checkpointCurrent(w.ctx, w.tx, p.update)
	if err != nil {
		return err
	}
	if !current {
		// An earlier source in this round published state this reduce read.
		// Recompute from the committed state; the shared stream is consumed,
		// so the source is read directly, once.
		if err = w.commit(); err != nil {
			return err
		}
		update, changed, prepareErr := w.prepareAgain(p.src)
		if prepareErr != nil {
			return prepareErr
		}
		p.update, p.changed = update, changed
		if err = w.beginSource(p); err != nil {
			return err
		}
		if err = w.exec("SAVEPOINT session_source"); err != nil {
			return err
		}
		if current, err = checkpointCurrent(w.ctx, w.tx, p.update); err != nil {
			return err
		}
		if !current {
			return ingest.ErrSourceChanged
		}
	}
	if !p.changed && p.update.movedFrom == "" {
		if p.update.precondition.bounded {
			// A replayed projection is confirmed by its range proof.
			err = w.confirmRange(p)
		} else {
			err = w.confirmUnchanged(p)
			if errors.Is(err, errAcceptedRangeUnprovable) {
				if err = w.rebuildCaptured(p); err == nil && !p.changed && p.update.precondition.bounded {
					err = w.confirmRange(p)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	if !p.changed && p.update.movedFrom == "" {
		err = commitUnchangedSessionCoverageTx(w.ctx, w.tx, []source{p.src}, w.inventoryID)
		if errors.Is(err, errUnchangedSetChanged) {
			return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
		}
		return err
	}
	if err = w.confirmRange(p); err != nil {
		return err
	}
	if err = validateSourceUpdate(w.ctx, w.tx, p.update); err != nil {
		return err
	}
	if p.src.native != nil {
		if err = w.mark(p.src.path); err != nil {
			return err
		}
		if proof := p.update.publication; proof != nil {
			if err = proof.bind(&p.update.state); err != nil {
				return err
			}
		}
	}
	rowids := w.rereads.take(p.update)
	prefix, err := w.publishPrefix(p)
	if err != nil {
		return err
	}
	update := p.update
	update.deleteRowIDs = rowids
	docs, err := applySourceUpdate(w.ctx, w.tx, update)
	if err != nil {
		return err
	}
	p.documents = prefix + docs
	partial := int64(len(p.update.state.partial))
	cursor := ingest.CoverageOffset(p.src.identity, p.src.size, p.update.state.cursor-partial)
	return store.CommitSourceCoverage(w.ctx, w.tx, w.inventoryID, p.src.path, p.src.identity, p.src.size, cursor)
}

// unverified reports a batch whose connection proves nothing about which
// database it writes. It may carry only what has no part in proofs.
func (w *sessionWriter) unverified() bool { return unverifiedBatch(w.publication) }

// refuseUnverified protects the checkpoint even if discovery classifies its
// path as a different client after a home change.
func (w *sessionWriter) refuseUnverified(p *preparedUpdate) error {
	if !w.unverified() {
		return nil
	}
	prior := p.update.precondition.state
	if p.src.native == nil && !ingest.IsAntigravitySourceIdentity(prior.identity) && prior.antigravityProof == nil {
		return nil
	}
	return ingest.SourceProofFailure(p.src.observed(), store.ErrAntigravityProofUnavailable)
}

// publishPrefix commits the documents of a large new source in transactions
// of at most writeTxRows documents and leaves the rest to applySourceUpdate.
// Search reaches documents only through their source and metadata rows, which
// commit with the last block, so the prefix stays invisible; a crash leaves
// orphan documents that the next scan's orphan check deletes before importing
// the source again. Rewritten, moved and appended sources are never split.
func (w *sessionWriter) publishPrefix(p *preparedUpdate) (int, error) {
	update := p.update
	if !update.newSource || update.movedFrom != "" || update.validateRollout != nil || p.rows() <= writeTxRows {
		return 0, nil
	}
	results := make([]Result, len(update.results))
	copy(results, update.results)
	pending := 0
	for i := range results {
		results[i].SourcePath = update.path
		excluded, err := excluded(w.ctx, w.tx, results[i].Metadata)
		if err != nil {
			return 0, err
		}
		if excluded {
			continue
		}
		pending += len(results[i].Documents)
	}
	if pending <= writeTxRows {
		return 0, nil
	}
	if err := w.commit(); err != nil {
		return 0, err
	}
	published := 0
	for i := range results {
		if pending <= writeTxRows {
			break
		}
		excluded, err := excluded(w.ctx, w.db, results[i].Metadata)
		if err != nil {
			return published, err
		}
		for !excluded && len(results[i].Documents) > 0 && pending > writeTxRows {
			block := results[i].Documents[:min(len(results[i].Documents), writeTxRows)]
			if err = w.beginSource(p); err != nil {
				return published, err
			}
			if err = insertDocuments(w.ctx, w.tx, update.path, block); err != nil {
				w.abort()
				return published, err
			}
			w.rows = len(block)
			if err = w.commit(); err != nil {
				return published, err
			}
			results[i].Documents = results[i].Documents[len(block):]
			published += len(block)
			pending -= len(block)
		}
	}
	p.update.results = results
	if err := w.beginSource(p); err != nil {
		return published, err
	}
	return published, w.exec("SAVEPOINT session_source")
}

// confirmUnchanged checks, under the reserved writer, that the file
// observation which proved an unchanged source at reduce time still holds;
// one stat suffices while it does. Otherwise the writer is released and the
// accepted range is proven once more outside it, so an ordinary append still
// confirms only the captured range. The new observation is checked again
// under a fresh reservation. A source whose proof fails rolls back alone,
// keeping its rows, checkpoint and pending coverage.
func (w *sessionWriter) confirmUnchanged(p *preparedUpdate) error {
	if w.inventoryID == "" {
		return nil
	}
	proof := p.update.proof
	if proof.Path == "" {
		proof = p.src.observed()
	}
	if ingest.Validate(proof) == nil {
		return nil
	}
	if ingest.CompressedIdentity(p.src.identity) {
		return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
	}
	if err := w.commit(); err != nil {
		return err
	}
	info, err := os.Stat(p.src.path)
	if err != nil {
		return ingest.SourceFailure(p.src.observed(), err)
	}
	identity, changedAt, stable := ingest.FileGeneration(info)
	proof = observedFile(p.src, p.src.path, identity, info, changedAt, stable)
	state := p.update.precondition.state
	if err = validateUnchangedObservation(p.src, state.prefixHash); err == nil {
		err = validateAcceptedRange(w.ctx, p.src.path, state)
	}
	if p.src.bounded && errors.Is(err, errAcceptedRangeUnprovable) {
		// The writer is released; the caller rebuilds the captured range.
		return errAcceptedRangeUnprovable
	}
	if err != nil {
		return ingest.SourceFailure(p.src.observed(), err)
	}
	if err = w.beginSource(p); err != nil {
		return err
	}
	if err = w.exec("SAVEPOINT session_source"); err != nil {
		return err
	}
	current, err := checkpointCurrent(w.ctx, w.tx, p.update)
	if err != nil {
		return err
	}
	if !current || ingest.Validate(proof) != nil {
		return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
	}
	return nil
}

// prepareAgain keeps Antigravity reads in the round's accounting. The
// shared stream for other sources has already been consumed.
func (w *sessionWriter) prepareAgain(src source) (sourceUpdate, bool, error) {
	var coordinator *ingest.Coordinator
	if src.native != nil {
		coordinator = w.coordinator
	}
	return prepareSourceUpdate(w.ctx, w.db, src, coordinator)
}

// rebuildCaptured prepares a bounded source again, with the writer released,
// when its checkpoint cannot prove the accepted bytes: the captured range is
// read and published as a bounded update, never trusted unread. The
// checkpoint it rebuilds from must still be current under the new writer.
func (w *sessionWriter) rebuildCaptured(p *preparedUpdate) error {
	update, changed, err := w.prepareAgain(p.src)
	if err != nil {
		return err
	}
	// The capture only covers the checkpoint held before releasing the writer.
	original := p.update.precondition
	if update.precondition.found != original.found || update.movedFrom != p.update.movedFrom ||
		!sameSourceState(update.precondition.state, original.state) {
		return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
	}
	p.update, p.changed = update, changed
	if err = w.beginSource(p); err != nil {
		return err
	}
	if err = w.exec("SAVEPOINT session_source"); err != nil {
		return err
	}
	current, err := checkpointCurrent(w.ctx, w.tx, p.update)
	if err != nil {
		return err
	}
	if !current {
		return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
	}
	return nil
}

// rangeProofAttempts bounds how often one source's range is read again
// because its file changed while the writer was awaited.
const rangeProofAttempts = 3

// beforeRangeReprove runs after the writer is released for a range read.
var beforeRangeReprove = func() {}

// confirmRange keeps the range read of a bounded update outside the writer.
// Under the writer only a stat confirms the generation that held the range.
// When the file changed meanwhile, the writer is released first, the range is
// read again, and the checkpoint and new generation are confirmed under a
// fresh reservation. An append after the range keeps proving it; any other
// change, or one more change than the attempts allow, fails the source alone.
func (w *sessionWriter) confirmRange(p *preparedUpdate) error {
	if !p.update.precondition.bounded {
		return nil
	}
	for attempt := 0; !p.update.rangeProof.Current(); attempt++ {
		if attempt == rangeProofAttempts {
			return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
		}
		if err := w.commit(); err != nil {
			return err
		}
		beforeRangeReprove()
		proof, err := p.update.rangeProof.Reprove(w.ctx)
		if err != nil {
			return ingest.SourceFailure(p.src.observed(), err)
		}
		p.update.rangeProof = proof
		if err = w.beginSource(p); err != nil {
			return err
		}
		if err = w.exec("SAVEPOINT session_source"); err != nil {
			return err
		}
		current, err := checkpointCurrent(w.ctx, w.tx, p.update)
		if err != nil {
			return err
		}
		if !current {
			return ingest.SourceFailure(p.src.observed(), ingest.ErrSourceChanged)
		}
	}
	return nil
}

// abort rolls back the open transaction, if any.
func (w *sessionWriter) abort() {
	if w.tx == nil {
		return
	}
	if w.publication != nil {
		_ = w.publication.Rollback()
	} else {
		_ = w.tx.Rollback()
	}
	w.finishTransaction(0, false)
}

// checkpointCurrent reports whether the committed source state update was
// reduced from is still what tx sees.
func checkpointCurrent(ctx context.Context, tx sessionExecutor, update sourceUpdate) (bool, error) {
	precondition := update.precondition
	state, found, err := loadSource(ctx, tx, update.path)
	if err != nil {
		return false, err
	}
	if update.movedFrom != "" {
		if found {
			return false, nil
		}
		state, found, err = loadSource(ctx, tx, update.movedFrom)
	}
	if err != nil {
		return false, err
	}
	return found == precondition.found && (!found || sameSourceState(state, precondition.state)), nil
}

// scanSources reduces paths in parallel and publishes them in order; each
// receives every source's outcome after its publication.
func scanSources(ctx context.Context, db *sql.DB, paths []source, scan ScanOptions, each func(bool, int), home string) error {
	if len(paths) == 0 {
		return nil
	}
	coordinator, failures, workers := scan.Coordinator, scan.Failures, scan.ReduceWorkers
	options := ingest.OrderedOptions{Workers: ingest.ReduceWorkers()}
	if workers > 0 {
		options.Workers = workers
	}
	options.Window = 2 * options.Workers
	if coordinator != nil {
		options.Budget = coordinator
		// A failed source's stream is never drained, so the shared reader
		// would block on it while later reductions wait for that reader.
		options.Abort = func() { coordinator.ConsumerDone(ingest.ConsumerSession) }
	}
	writer := &sessionWriter{ctx: ctx, db: db, coordinator: coordinator, inventoryID: scan.CoverageInventoryID, round: scan.ProofRound, failures: failures, home: home}
	defer func() { writer.rereads.close() }()
	defer writer.abort()
	var firstRewrites [2]string
	plannedRereads := len(paths) < 3 || len(paths) > maxRereadPaths || db.Stats().MaxOpenConnections == 1
	var sourceErrors, deferredFailure error
	writer.report = func(changed bool, documents int, err error) {
		if err != nil {
			sourceErrors = errors.Join(sourceErrors, err)
		}
		each(changed, documents)
	}
	options.Recover = func(err error) bool {
		if ctx.Err() != nil || !ingest.IsSourceReadError(err) {
			return false
		}
		// Ordered calls Recover before flush. Report this source only after
		// any earlier ordinary batch has committed or recovered.
		deferredFailure = err
		return true
	}
	flush := func() error {
		if err := writer.commit(); err != nil {
			return err
		}
		if deferredFailure != nil {
			writer.report(false, 0, deferredFailure)
			deferredFailure = nil
		}
		return nil
	}
	err := ingest.Ordered(ctx, len(paths), options,
		func(index int) ingest.Reduced[*preparedUpdate] {
			src := paths[index]
			src.proofRound = scan.ProofRound
			if err := failures.Known(src.observed()); err != nil {
				if coordinator != nil {
					coordinator.Discard(src.path, ingest.ConsumerSession)
				}
				return ingest.Reduced[*preparedUpdate]{Err: err}
			}
			finish := perftrace.Span(perftrace.IngestReduce)
			update, changed, err := prepareSourceUpdate(ctx, db, src, coordinator)
			finish()
			if err != nil {
				if canceled := ctx.Err(); canceled != nil && !ingest.IsSourceReadError(err) {
					return ingest.Reduced[*preparedUpdate]{Err: canceled}
				}
				// Deliver the failure in order without touching the writer
				// from a reduce worker. A discarded zero-weight result runs
				// only after Ordered has flushed the previous transaction.
				return ingest.Reduced[*preparedUpdate]{
					Value:   &preparedUpdate{src: src, prepareErr: err},
					Discard: func() { writer.remember(src.observed(), err) },
				}
			}
			p := &preparedUpdate{src: src, update: update, changed: changed}
			return ingest.Reduced[*preparedUpdate]{Value: p, Weight: p.weight()}
		},
		func(_ int, p *preparedUpdate, nextReady bool) (bool, error) {
			if p.prepareErr != nil {
				writer.rememberAfterWrite(p.src.observed(), p.prepareErr)
				return false, p.prepareErr
			}
			// Ordered still flushes the previous batch. This result never
			// entered the writer, so cancellation is not its failure.
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if !plannedRereads && p.update.writeState && !p.update.newSource && !p.update.appendOnly && p.update.movedFrom == "" {
				path := p.update.path
				switch {
				case path == firstRewrites[0] || path == firstRewrites[1]:
				case firstRewrites[0] == "":
					firstRewrites[0] = path
				case firstRewrites[1] == "":
					firstRewrites[1] = path
				default:
					plannedRereads = true
					if err := writer.commit(); err != nil {
						return false, err
					}
					writer.rereads = captureSessionRereads(ctx, db, paths, maxRereadRowIDs)
				}
			}
			committed, err := writer.write(p, nextReady)
			if err != nil {
				writer.rememberWrite(p, err)
			}
			return committed, err
		},
		flush,
	)
	if err != nil {
		return err
	}
	return sourceErrors
}
