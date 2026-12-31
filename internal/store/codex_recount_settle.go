package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	codexSeedPage  = 256
	codexSeedPages = 4
)

// recountCodexTelemetry reviews the threads whose order is due, each in its own
// transaction, the earliest first. It is the last step of a settlement pass, so
// every process that settles telemetry also works off the list. The budget is
// checked before a thread starts; the remaining orders keep their place.
func (s *Store) recountCodexTelemetry(ctx context.Context, now time.Time, settleAfter time.Duration, result *TelemetrySettleResult, receiver bool) error {
	if err := s.reviseCodexRecount(ctx); err != nil {
		return err
	}
	if err := s.seedCodexRecount(ctx, codexSeedPages); err != nil {
		return err
	}
	started := time.Now()
	view := codexSourceView{receiver: receiver}
	// A zero budget is the single-batch mode used to inspect a durable prefix.
	expired := func() bool { return codexRecountBudget > 0 && time.Since(started) >= codexRecountBudget }
	for !expired() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var thread string
		err := s.DB.QueryRowContext(ctx, codexRecountNextSQL, now.UnixMilli()).Scan(&thread)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if expired() {
			break
		}
		if err := s.recountCodexThread(ctx, thread, now, settleAfter, &view, result); err != nil {
			return err
		}
		if codexRecountBudget == 0 {
			break
		}
	}
	return ctx.Err()
}

// An order without a time is only possible for evidence that arrived without
// one. It is reviewed as well, but nothing relies on it.
const codexRecountNextSQL = `SELECT thread FROM codex_recount_threads
	WHERE due_ms<=? OR (due_ms IS NULL AND done<wanted) ORDER BY due_ms,thread LIMIT 1`

// reviseCodexRecount starts over after the rules changed: stops and suspects
// are the verdict of the older rules.
func (s *Store) reviseCodexRecount(ctx context.Context) error {
	var rule int
	if err := s.DB.QueryRowContext(ctx, `SELECT rule FROM codex_recount_state WHERE singleton=1`).Scan(&rule); err != nil || rule >= codexRecountRule {
		return err
	}
	tx, release, err := beginReservedWrite(ctx, s.DB, codexRecountReserve)
	if err != nil {
		return err
	}
	defer release()
	for _, statement := range []string{
		`DELETE FROM codex_recount_stops`,
		`DELETE FROM codex_recount_suspects`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := RestartCodexRecount(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_state SET rule=?`, codexRecountRule); err != nil {
		return err
	}
	return tx.Commit()
}

const codexRecountReserve = `UPDATE codex_recount_threads SET wanted=wanted WHERE 0`

// RestartCodexRecount has every thread reviewed again and reads the older
// observations from the start. It keeps stops and suspects.
func RestartCodexRecount(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`UPDATE codex_recount_threads SET wanted=wanted+1,tries=0,due_ms=0`,
		`UPDATE codex_recount_state SET seeded=0,seed_cursor=0,seed_bound=NULL`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return enqueuePendingCodexThreads(ctx, tx)
}

// seedCodexRecount gives the threads of observations that an earlier version
// settled without comparing counts their order, a page at a time.
func (s *Store) seedCodexRecount(ctx context.Context, pages int) error {
	for range pages {
		var seeded bool
		if err := s.DB.QueryRowContext(ctx, `SELECT seeded FROM codex_recount_state WHERE singleton=1`).Scan(&seeded); err != nil || seeded {
			return err
		}
		if err := s.seedCodexPage(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedCodexPage(ctx context.Context) error {
	tx, release, err := beginReservedWrite(ctx, s.DB, codexRecountReserve)
	if err != nil {
		return err
	}
	defer release()
	var seeded bool
	var cursor int64
	var bound sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT seeded,seed_cursor,seed_bound FROM codex_recount_state WHERE singleton=1`).Scan(&seeded, &cursor, &bound); err != nil || seeded {
		return err
	}
	if !bound.Valid {
		// Whatever is settled later has its order already.
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(rowid),0) FROM telemetry_observations WHERE state='jsonl_owned'`).Scan(&bound.Int64); err != nil {
			return err
		}
	}
	// The page is cut before it is filtered, so its cost has a limit.
	const page = ` FROM (SELECT rowid AS id,thread_id,source,metered,response_id,reason FROM telemetry_observations
		WHERE state='jsonl_owned' AND rowid>? AND rowid<=? ORDER BY rowid LIMIT ?)`
	args := []any{cursor, bound.Int64, codexSeedPage}
	var last sql.NullInt64
	var rows int
	if err := tx.QueryRowContext(ctx, `SELECT max(id),count(*)`+page, args...).Scan(&last, &rows); err != nil {
		return err
	}
	threads, err := queryStrings(ctx, tx, `SELECT DISTINCT lower(thread_id)`+page+` WHERE source='receiver' AND metered=1 AND response_id='' AND length(thread_id)=36
		AND reason IN ('`+codexReviewedReasons[0]+`','`+codexReviewedReasons[1]+`','`+codexReviewedReasons[2]+`')`, args...)
	if err != nil {
		return err
	}
	for _, thread := range threads {
		if codexThreadKey(thread) == "" {
			continue
		}
		if err := wakeCodexRecount(ctx, tx, thread, 0); err != nil {
			return err
		}
	}
	if last.Valid {
		cursor = last.Int64
	}
	if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_state SET seeded=?,seed_cursor=?,seed_bound=?`, boolInt(rows < codexSeedPage), cursor, bound.Int64); err != nil {
		return err
	}
	return tx.Commit()
}

// codexRecountOrder is one row of the work list.
type codexRecountOrder struct {
	wanted, done, voted int64
	due                 sql.NullInt64
	tries               int
}

// codexSourceView is what one pass knows about the sources. Reading it takes
// a walk over every source, far longer than the review of a thread, so the
// transactions of a pass share it. Every write of a source, an event, its
// facts or the coverage advances the serving revision. A transaction uses the
// view only while its snapshot has the revision the view was left with.
type codexSourceView struct {
	receiver bool
	valid    bool
	revision int64
	threads  telemetrySourceThreads
	rollouts *rolloutSources
}

func (v *codexSourceView) read(ctx context.Context, tx *sql.Tx) error {
	revision, err := codexServingRevision(ctx, tx)
	if err != nil || v.valid && v.revision == revision {
		return err
	}
	threads, err := readTelemetrySourceThreads(ctx, tx)
	if err != nil {
		return err
	}
	*v = codexSourceView{receiver: v.receiver, valid: true, revision: revision, threads: threads, rollouts: &rolloutSources{}}
	return nil
}

// keep accounts for what the transaction itself wrote. Only a response that got
// its tokens back changes what the view was read from, and that is noted there.
func (v *codexSourceView) keep(ctx context.Context, tx *sql.Tx) error {
	revision, err := codexServingRevision(ctx, tx)
	v.valid, v.revision = err == nil, revision
	return err
}

func codexServingRevision(ctx context.Context, tx *sql.Tx) (revision int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT revision FROM serving_generation WHERE singleton=1`).Scan(&revision)
	return revision, err
}

// codexRecountReads is how often a review starts without the writer lock.
const codexRecountReads = 3

// recountCodexThread reviews one thread. Reading and comparing its rows takes
// far longer than writing the result, so other writers should not wait for it:
// the transaction asks for the lock only once it knows what to write. SQLite
// grants it only if nothing was committed since the transaction began to read.
// Otherwise the review starts again, the last time with the lock from the start.
func (s *Store) recountCodexThread(ctx context.Context, thread string, now time.Time, settleAfter time.Duration, view *codexSourceView, result *TelemetrySettleResult) error {
	for range codexRecountReads {
		if err := ctx.Err(); err != nil {
			return err
		}
		beforeWrite, err := s.reviewCodexThread(ctx, thread, now, settleAfter, view, result, false)
		var coded interface{ Code() int }
		if !beforeWrite || !errors.As(err, &coded) || (coded.Code() != 5 && coded.Code() != 517) {
			return err
		}
		// The next snapshot checks the serving revision. Orphan paths can also
		// change on disk without a database write, so check just those here.
		if view.valid && view.threads.orphanPresenceChanged() {
			view.valid = false
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.reviewCodexThread(ctx, thread, now, settleAfter, view, result, true)
	return err
}

// The first return value permits a retry only during the optimistic read
// or a failed upgrade, before the first business write or commit attempt.
func (s *Store) reviewCodexThread(ctx context.Context, thread string, now time.Time, settleAfter time.Duration, view *codexSourceView, result *TelemetrySettleResult, locked bool) (beforeWrite bool, failure error) {
	var tx *sql.Tx
	var err error
	if locked {
		var release func()
		if tx, release, err = beginReservedWrite(ctx, s.DB, codexRecountReserve); err != nil {
			return false, err
		}
		defer release()
	} else {
		if tx, err = s.DB.BeginTx(ctx, nil); err != nil {
			return true, err
		}
		defer tx.Rollback()
	}
	restoreCoverage, err := PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return !locked, err
	}
	var order codexRecountOrder
	if err := tx.QueryRowContext(ctx, `SELECT wanted,done,voted,due_ms,tries FROM codex_recount_threads WHERE thread=?`, thread).
		Scan(&order.wanted, &order.done, &order.voted, &order.due, &order.tries); err != nil {
		return !locked, err
	}
	if order.due.Valid && order.due.Int64 > now.UnixMilli() || !order.due.Valid && order.done >= order.wanted {
		return false, nil // another pass has just reviewed it
	}
	if err := view.read(ctx, tx); err != nil {
		return !locked, err
	}
	if !view.threads.ready {
		// No thread can be reviewed until every source has an identity. The
		// order moves back, so that the wait costs a check now and then.
		if err := deferFallback(ctx, tx, thread, order.due, codexDueMS(now.Add(codexRecountDelay(order.tries))), min(order.tries+1, codexRecountMaxTries)); err != nil {
			return !locked, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET wait_inventory=1 WHERE thread=?`, thread); err != nil {
			return false, err
		}
		return false, errors.Join(tx.Commit(), ErrTelemetrySourceIdentityPending)
	}
	review := codexReview{ledger: NewCodexRecount(now), thread: thread, now: now, settleAfter: settleAfter, sources: view.threads, order: order}
	review.ledger.sources = view.rollouts
	if err := review.load(ctx, tx); err != nil {
		return !locked && !review.ledger.stopWritten, err
	}
	plan := planCodexRecount(review.in)
	// Read the selected physical rows from the planning snapshot. If another
	// writer invalidates it, the reservation fails and we plan the batch again.
	batch, prepareErr := review.prepareBatch(ctx, tx, plan.batch(codexRecountBatchSize))
	appendOnly := len(batch.count) > 0 && len(batch.released) == 0 && len(batch.placed) == 0
	if prepareErr == nil && !locked && !review.ledger.stopWritten && review.currentRule && len(plan.stops) == 0 && appendOnly {
		prepareErr = review.spans.prepare(ctx, tx, thread, batch.count)
	}
	if _, err := tx.ExecContext(ctx, codexRecountReserve); err != nil {
		return !locked && !review.ledger.stopWritten, err
	}
	if prepareErr != nil {
		return !locked && !review.ledger.stopWritten, prepareErr
	}
	if err := review.write(ctx, tx, plan, batch); err != nil {
		return false, err
	}
	if err := restoreCoverage(); err != nil {
		return false, err
	}
	receipt, err := prepareTelemetryReceipt(ctx, tx, view.receiver, review.changed)
	if err != nil {
		return false, err
	}
	if err := view.keep(ctx, tx); err != nil {
		return false, err
	}
	if err := receipt.outcome(tx.Commit()); err != nil {
		return false, err
	}
	result.Owned += review.counted
	result.Changed = result.Changed || review.changed
	return false, nil
}

type codexReview struct {
	ledger      *CodexRecount
	thread      string
	now         time.Time
	settleAfter time.Duration
	sources     telemetrySourceThreads
	order       codexRecountOrder

	rows *codexRecountThread
	in   codexRecountInput
	// background is set on a thread without any transcript execution whose
	// counts no projection shares. Its telemetry is counted by the ordinary
	// settlement, which no stop affects.
	background bool

	counted     int
	changed     bool
	currentRule bool
	spans       settlementSpans
}

func (r *codexReview) load(ctx context.Context, tx *sql.Tx) error {
	var err error
	if r.rows, err = r.ledger.thread(ctx, tx, r.thread); err != nil {
		return err
	}
	all := map[codexCounts]bool{}
	for counts := range r.rows.logs {
		all[counts] = true
	}
	for counts := range r.rows.observations {
		all[counts] = true
	}
	r.in = codexRecountInput{thread: r.thread, now: r.now, settleAfter: r.settleAfter, gates: map[string]codexThreadGate{}}
	r.background = !r.rows.executions
	for _, counts := range slices.SortedFunc(maps.Keys(all), compareCodexCounts) {
		b, err := r.ledger.bucket(ctx, tx, counts, r.thread, false)
		if err != nil {
			return err
		}
		r.in.buckets = append(r.in.buckets, b)
		r.background = r.background && !b.projected
	}
	if err := r.loadGates(ctx, tx); err != nil {
		return err
	}
	if r.in.rule, err = codexRecountRevision(ctx, tx); err != nil {
		return err
	}
	r.currentRule = r.in.rule == codexRecountRule
	for _, logs := range r.rows.logs {
		for _, log := range logs {
			if err := r.ledger.stopOnMismatch(ctx, tx, r.thread, CodexLog{Digest: log.digest, Usage: log.usage}); err != nil {
				return err
			}
		}
	}
	if r.background {
		r.in.rule = codexRecountRule
		return nil
	}
	if r.in.stops, err = readCodexStops(ctx, tx); err != nil {
		return err
	}
	if r.in.suspects, err = readCodexSuspects(ctx, tx); err != nil {
		return err
	}
	r.in.coverage, err = readTelemetryCoverage(ctx, tx)
	return err
}

func compareCodexCounts(a, b codexCounts) int {
	if a.input != b.input {
		return int(max(-1, min(1, a.input-b.input)))
	}
	return int(max(-1, min(1, a.output-b.output)))
}

// loadGates reads what decides whether telemetry may be counted, for each
// thread with an uncounted observation in the buckets.
func (r *codexReview) loadGates(ctx context.Context, tx *sql.Tx) error {
	var captured sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT max(rtrim(i.captured_at,'Z'))||'Z' FROM inventory_runs i WHERE `+telemetryInventoryBoundary).Scan(&captured); err != nil {
		return err
	}
	inventory, _ := time.Parse(time.RFC3339Nano, captured.String)
	gate := func(thread string, legacy bool) {
		r.in.gates[thread] = codexThreadGate{inventory: inventory, published: !r.sources.unpublished[thread], legacy: legacy || r.sources.retainedLegacy[thread]}
	}
	gate(r.thread, r.rows.legacy)
	for _, b := range r.in.buckets {
		for _, o := range b.observations {
			if _, known := r.in.gates[o.thread]; known || o.state != codexObservationWaiting {
				continue
			}
			legacy, err := selectRolloutExecutions(ctx, tx, r.ledger.sources, o.thread, ` AND e.event_key NOT GLOB 'codex:response:*' LIMIT 1`)
			if err != nil {
				return err
			}
			gate(o.thread, len(legacy) != 0)
		}
	}
	return nil
}

func readCodexStops(ctx context.Context, q telemetryQueryer) ([]codexRecountStop, error) {
	rows, err := q.QueryContext(ctx, `SELECT scope,reason FROM codex_recount_stops ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stops []codexRecountStop
	for rows.Next() {
		var stop codexRecountStop
		if err := rows.Scan(&stop.scope, &stop.reason); err != nil {
			return nil, err
		}
		stops = append(stops, stop)
	}
	return stops, rows.Err()
}

// readCodexSuspects marks an entry stale while its thread has evidence that is
// newer than the entry.
func readCodexSuspects(ctx context.Context, tx *sql.Tx) ([]codexSuspect, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.observation_key,s.thread,s.version,s.observed_at,COALESCE(s.recorded_at,''),COALESCE(t.voted<t.wanted,1)
		FROM codex_recount_suspects s LEFT JOIN codex_recount_threads t USING(thread) ORDER BY s.observation_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []codexSuspect
	for rows.Next() {
		var item codexSuspect
		var observed, recorded string
		if err := rows.Scan(&item.observation, &item.thread, &item.version, &observed, &recorded, &item.stale); err != nil {
			return nil, err
		}
		if item.observed, err = time.Parse(time.RFC3339Nano, observed); err != nil {
			return nil, err
		}
		if recorded != "" {
			if item.recorded, err = time.Parse(time.RFC3339Nano, recorded); err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func readTelemetryCoverage(ctx context.Context, q telemetryQueryer) ([]TelemetryCoverageInterval, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, kind, started_at, ended_at, reason FROM telemetry_coverage ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelemetryCoverageInterval
	for rows.Next() {
		var interval TelemetryCoverageInterval
		if err := rows.Scan(&interval.ID, &interval.Kind, &interval.StartedAt, &interval.EndedAt, &interval.Reason); err != nil {
			return nil, err
		}
		out = append(out, interval)
	}
	return out, rows.Err()
}

// write stores the first part of the plan, and the review itself once nothing
// of the plan is left over. The order of the statements matters: a reference
// to an observation is given up before another response takes it.
func (r *codexReview) write(ctx context.Context, tx *sql.Tx, plan codexRecountPlan, batch codexReviewBatch) error {
	votes, err := r.writeSuspects(ctx, tx, plan)
	if err != nil {
		return err
	}
	for _, stop := range plan.stops {
		var evidence []string
		for _, s := range slices.Concat(plan.suspects, r.in.suspects) {
			if s.version == stop.scope && !s.recorded.IsZero() && len(evidence) < 2*codexStopPairs {
				evidence = append(evidence, s.observation)
			}
		}
		if err := stopCodexAdditions(ctx, tx, stop, r.now, evidence...); err != nil {
			return err
		}
	}
	if err := r.apply(ctx, tx, batch); err != nil {
		return err
	}
	now := r.now.UnixMilli()
	for _, thread := range plan.refresh {
		if err := scheduleEarlier(ctx, tx, thread, now); err != nil {
			return err
		}
	}
	if votes {
		if err := scheduleCodexVoteWaits(ctx, tx, r.thread, now); err != nil {
			return err
		}
	}
	waiting := map[string]bool{}
	for _, b := range r.in.buckets {
		if b.projected && batch.rewritten[b] {
			for _, id := range b.members() {
				waiting[id] = true
			}
		}
	}
	delete(waiting, r.thread)
	if err := wakeCodexBucketWaits(ctx, tx, waiting, now); err != nil {
		return err
	}
	if batch.more {
		voted := r.order.wanted
		if r.in.rule > codexRecountRule {
			voted = r.order.voted
		}
		_, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET more=1,tries=0,due_ms=?,voted=? WHERE thread=?`, now, voted, r.thread)
		return err
	}
	progress := r.order.done < r.order.wanted || votes || len(plan.stops)+len(batch.released)+len(batch.decisions)+len(batch.placed) != 0
	return r.finish(ctx, tx, plan, progress)
}

// writeSuspects replaces the entries of the thread and reports whether a
// thread that waits for votes can conclude anything new from them.
func (r *codexReview) writeSuspects(ctx context.Context, tx *sql.Tx, plan codexRecountPlan) (bool, error) {
	if r.in.rule > codexRecountRule {
		return false, nil
	}
	type entry struct{ version, observed, recorded string }
	entryOf := func(s codexSuspect) entry {
		e := entry{version: s.version, observed: formatTelemetryTime(s.observed)}
		if !s.recorded.IsZero() {
			e.recorded = formatTelemetryTime(s.recorded)
		}
		return e
	}
	old, next := map[string]entry{}, map[string]entry{}
	for _, s := range r.in.suspects {
		if s.thread == r.thread {
			old[s.observation] = entryOf(s)
		}
	}
	if r.background {
		// The input has no entries for it. It can have some from before its
		// transcript was replaced.
		result, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_suspects WHERE thread=?`, r.thread)
		if err != nil {
			return false, err
		}
		cleared, err := result.RowsAffected()
		return cleared != 0, err
	}
	for _, s := range plan.suspects {
		next[s.observation] = entryOf(s)
	}
	if maps.Equal(old, next) {
		return len(old) != 0 && r.order.voted < r.order.wanted, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_suspects WHERE thread=?`, r.thread); err != nil {
		return false, err
	}
	for key, e := range next {
		var recorded any
		if e.recorded != "" {
			recorded = e.recorded
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO codex_recount_suspects(observation_key,thread,version,observed_at,recorded_at) VALUES(?,?,?,?,?)
			ON CONFLICT(observation_key) DO UPDATE SET thread=excluded.thread,version=excluded.version,observed_at=excluded.observed_at,recorded_at=excluded.recorded_at`,
			key, r.thread, e.version, e.observed, recorded); err != nil {
			return false, err
		}
	}
	return true, nil
}

type codexReviewBatch struct {
	codexRecountBatch
	releaseSeats []codexSeat
	releaseRows  []codexReleaseRow
	placeSeats   []codexSeat
	count, cover []string
	rewritten    map[*codexRecountBucket]bool
}

func (r *codexReview) prepareBatch(ctx context.Context, tx *sql.Tx, batch codexRecountBatch) (codexReviewBatch, error) {
	out := codexReviewBatch{codexRecountBatch: batch, rewritten: map[*codexRecountBucket]bool{}}
	if len(batch.released)+len(batch.placed)+len(batch.decisions) == 0 {
		return out, nil
	}
	seats := make(map[string]codexSeat, len(batch.released)+len(batch.placed))
	for _, digest := range batch.released {
		seats[digest] = codexSeat{}
	}
	for _, placed := range batch.placed {
		seats[placed.digest] = codexSeat{}
	}
	counted := make(map[string]bool, len(batch.decisions))
	for _, d := range batch.decisions {
		switch d.action {
		case codexObservationCount:
			out.count = append(out.count, d.observation)
			counted[d.observation] = true
		case codexObservationCovered:
			out.cover = append(out.cover, d.observation)
		}
	}
	for _, b := range r.in.buckets {
		if len(seats) != 0 {
			for _, log := range b.logs {
				if seat, selected := seats[log.digest]; selected && seat.digest == "" {
					seats[log.digest] = codexSeat{log, codexCountsOf(log.usage)}
					out.rewritten[b] = true
				}
			}
		}
		if len(counted) != 0 {
			for _, o := range b.observations {
				if counted[o.key] {
					out.rewritten[b] = true
				}
			}
		}
	}
	for _, seat := range seats {
		if seat.digest == "" {
			return out, fmt.Errorf("%w: unknown response", ErrUsageEvidenceChanged)
		}
	}
	for _, digest := range batch.released {
		out.releaseSeats = append(out.releaseSeats, seats[digest])
	}
	for _, placed := range batch.placed {
		seat := seats[placed.digest]
		seat.countedBy, seat.held = placed.observation, false
		out.placeSeats = append(out.placeSeats, seat)
	}
	var err error
	out.releaseRows, err = readCodexReleaseBatch(ctx, tx, batch.released, seats)
	return out, err
}

// apply writes the selected releases, supplements, placements and covered
// observations in that order, with their publication effects in the same transaction.
func (r *codexReview) apply(ctx context.Context, tx *sql.Tx, batch codexReviewBatch) error {
	if len(batch.releaseSeats) != 0 {
		if err := writeCodexReleases(ctx, tx, batch.releaseSeats, batch.releaseRows); err != nil {
			return err
		}
		paths := map[string]bool{}
		for _, row := range batch.releaseRows {
			r.ledger.sessions[row.session] = true
			paths[row.path] = true
		}
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			if err := r.ledger.rollouts().measured(ctx, tx, path); err != nil {
				return err
			}
		}
	}
	if len(batch.count) != 0 {
		reason := telemetryMissingReason
		if r.background {
			reason = telemetryBackgroundReason
		}
		if err := settleCodexObservations(ctx, tx, r.thread, batch.count, "otel_owned", reason); err != nil {
			return err
		}
		if err := countCodexContributions(ctx, tx, r.thread, batch.count); err != nil {
			return err
		}
		r.counted = len(batch.count)
	}
	for _, seat := range batch.placeSeats {
		if err := placeCodexLog(ctx, tx, seat); err != nil {
			return err
		}
	}
	if len(batch.cover) != 0 {
		if err := settleCodexObservations(ctx, tx, r.thread, batch.cover, "jsonl_owned", telemetryMatchedReason); err != nil {
			return err
		}
	}
	r.changed = r.counted+len(batch.released)+len(batch.placed) != 0
	if r.counted != 0 && !r.background {
		if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_state SET added=added+?`, r.counted); err != nil {
			return err
		}
	}
	if r.changed {
		if err := syncTelemetrySessionWithSpans(ctx, tx, r.ledger.sources, r.thread, r.now, &r.spans); err != nil {
			return err
		}
	}
	for _, session := range r.ledger.Sessions() {
		if err := r.spans.sync(ctx, tx, session); err != nil {
			return err
		}
	}
	return nil
}

// finish stores what the finished review found: the missing requests nothing
// can name, why the rest waits, and when the thread is reviewed next.
func (r *codexReview) finish(ctx context.Context, tx *sql.Tx, plan codexRecountPlan, progress bool) error {
	later := codexDueMS(r.now.Add(codexRecountFirstDelay))
	unclear, differences := false, 0
	early, open := map[string]bool{}, map[string]bool{}
	if _, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_shortfalls WHERE scope=?`, r.thread); err != nil {
		return err
	}
	for _, b := range r.in.buckets {
		// The buckets hold the plan, all of which is written by now.
		t := b.tally(r.thread, true)
		counts := b.counts()
		scope := r.thread
		if b.projected {
			scope = ""
			if _, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_shortfalls WHERE input_tokens=? AND output_tokens=?`, counts.input, counts.output); err != nil {
				return err
			}
			for _, o := range t.observations {
				// Nothing else tells the thread that its observation became
				// certain when ours did.
				if o.thread != r.thread {
					early[o.thread] = true
				}
			}
		}
		if t.unclear > 0 {
			unclear = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO codex_recount_shortfalls(scope,input_tokens,output_tokens,shortfall) VALUES(?,?,?,?)`,
				scope, counts.input, counts.output, t.unclear); err != nil {
				return err
			}
			if b.projected {
				for _, id := range b.members() {
					open[id] = true
				}
			}
		}
		differences += b.detailDifferences(r.thread)
	}
	if codexRecountHints {
		if err := ensureCodexRecountThreads(ctx, tx, early, r.now.UnixMilli()); err != nil {
			return err
		}
	}
	if err := ensureCodexRecountThreads(ctx, tx, open, later); err != nil {
		return err
	}
	differences += r.identifiedDifferences()

	held, estimated := map[codexHold]int{}, unclear || plan.waits != codexRecountWaits{}
	recorded := map[string]time.Time{}
	for _, s := range plan.suspects {
		recorded[s.observation] = s.recorded
	}
	for _, d := range plan.decisions {
		if d.action != codexObservationKeep || d.hold == codexHoldNever {
			continue
		}
		held[d.hold]++
		switch d.hold {
		case codexHoldStopped:
			// A stop is final, unless it only means that a newer program has
			// to review the thread.
			estimated = estimated || r.in.rule > codexRecountRule
		case codexHoldWaiting:
			// It either has its time or sets a wait.
		case codexHoldSuspect:
			at := recorded[d.observation]
			_, recheck := codexHeard(r.in.coverage, at, r.now)
			estimated = estimated || at.IsZero() || recheck.IsZero()
		default:
			estimated = true
		}
	}
	for _, b := range r.in.buckets {
		for _, log := range b.logs {
			thread := codexThreadKey(log.thread)
			estimated = estimated || log.held && (thread == r.thread || thread == "" && b.owner() == r.thread)
		}
	}
	var due sql.NullInt64
	tries := 0
	if !plan.due.IsZero() {
		due = sql.NullInt64{Int64: codexDueMS(plan.due), Valid: true}
	}
	if estimated {
		if !progress {
			tries = min(r.order.tries+1, codexRecountMaxTries)
		}
		fallback := codexDueMS(r.now.Add(codexRecountDelay(tries)))
		if !due.Valid || fallback < due.Int64 {
			due = sql.NullInt64{Int64: fallback, Valid: true}
		}
	}
	if due.Valid {
		due.Int64 = min(due.Int64, codexDueMS(r.now.Add(codexRecountMaxDelay)))
	}
	encoded, err := json.Marshal(held)
	if err != nil {
		return err
	}
	voted := r.order.wanted
	if r.in.rule > codexRecountRule {
		voted = r.order.voted
	}
	_, err = tx.ExecContext(ctx, `UPDATE codex_recount_threads SET done=?,voted=?,more=0,due_ms=?,tries=?,wait_inventory=?,wait_bucket=?,wait_votes=?,hold=?,detail_differences=? WHERE thread=?`,
		r.order.wanted, voted, due, tries, boolInt(plan.waits.inventory), boolInt(plan.waits.bucket), boolInt(plan.waits.votes), string(encoded), differences, r.thread)
	return err
}

// counts returns the pair every row of the bucket shares.
func (b *codexRecountBucket) counts() codexCounts {
	if len(b.logs) != 0 {
		return codexCountsOf(b.logs[0].usage)
	}
	return codexCountsOf(b.observations[0].usage)
}

// detailDifferences counts a request whose two records differ in more than
// their counts. Only a single record on either side can be one request without
// doubt; who stands for whom says nothing.
func (b *codexRecountBucket) detailDifferences(thread string) int {
	var log *codexRecountLog
	var observation *codexRecountObservation
	for i := range b.logs {
		if id := codexThreadKey(b.logs[i].thread); !b.projected && id != thread {
			continue
		} else if log != nil || id == "" {
			return 0
		}
		log = &b.logs[i]
	}
	for i := range b.observations {
		if !b.projected && b.observations[i].thread != thread {
			continue
		} else if observation != nil {
			return 0
		}
		observation = &b.observations[i]
	}
	if log == nil || observation == nil || observation.thread != thread || codexThreadKey(log.thread) != thread {
		return 0
	}
	return boolInt(!equalTelemetryUsage(observation.usage, log.usage))
}

// identifiedDifferences does the same for records that name their response.
func (r *codexReview) identifiedDifferences() int {
	known := r.ledger.identified[r.thread]
	if len(known) == 0 {
		return 0
	}
	logs := map[string]codexRecountLog{}
	for _, group := range r.rows.logs {
		for _, log := range group {
			logs[log.digest] = log
		}
	}
	n := 0
	for _, o := range known {
		log, found := logs[telemetryResponseDigest(o.response)]
		if found && codexCountsOf(o.vector) == codexCountsOf(log.usage) && !equalTelemetryUsage(o.vector, log.usage) {
			n++
		}
	}
	return n
}
