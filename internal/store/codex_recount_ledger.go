package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"
)

// CodexRecount is what one write transaction knows about the requests both
// sides may have recorded. It keeps a single bucket per pair of counts, so
// every response of the transaction sees what the ones before it reserved.
type CodexRecount struct {
	now time.Time
	// sources, when set, resolves threads for a transaction that writes no
	// source row. A publication resolves them anew for every thread.
	sources *rolloutSources
	threads map[string]*codexRecountThread
	buckets map[codexCounts]*codexRecountBucket
	joined  map[codexCounts]map[string]bool
	// counted reports, by thread, a counted observation without a response ID.
	counted    map[string]bool
	identified map[string][]telemetryExecution
	// registered is false while no response is registered at all.
	registered, checked bool
	stopWritten         bool // load can already have acquired the writer before the batch reservation

	// What the transaction changed, for its end.
	booked   map[string]bool // digests booked again by another response
	sessions map[string]bool // their billing sessions
	changed  map[string]bool // threads of all rows this wrote
	touched  map[codexCounts]bool
	promoted map[codexCounts]bool
	waiting  map[codexCounts]bool // buckets with a registered response
}

// codexRecountThread holds every row of one thread that takes part.
type codexRecountThread struct {
	logs         map[codexCounts][]codexRecountLog
	observations map[codexCounts][]codexRecountObservation
	legacy       bool
	// executions reports a positive transcript execution of the thread,
	// whether it holds its tokens or not.
	executions bool
	facts      []RolloutExecution
}

// NewCodexRecount returns the recount state of one transaction.
func NewCodexRecount(now time.Time) *CodexRecount {
	return &CodexRecount{now: now, threads: map[string]*codexRecountThread{}, buckets: map[codexCounts]*codexRecountBucket{},
		joined: map[codexCounts]map[string]bool{}, counted: map[string]bool{}, identified: map[string][]telemetryExecution{},
		booked: map[string]bool{}, sessions: map[string]bool{}, changed: map[string]bool{},
		touched: map[codexCounts]bool{}, promoted: map[codexCounts]bool{}, waiting: map[codexCounts]bool{}}
}

func (r *CodexRecount) rollouts() *rolloutSources {
	if r.sources != nil {
		return r.sources
	}
	return &rolloutSources{}
}

// add merges the representations of one digest into one row.
func addCodexLog(logs []codexRecountLog, log codexRecountLog) []codexRecountLog {
	i := slices.IndexFunc(logs, func(old codexRecountLog) bool { return old.digest == log.digest })
	if i < 0 {
		return append(logs, log)
	}
	logs[i].projected = logs[i].projected || log.projected
	if codexThreadKey(logs[i].thread) == "" {
		logs[i].thread = log.thread
	}
	return logs
}

func (r *CodexRecount) thread(ctx context.Context, tx *sql.Tx, thread string) (*codexRecountThread, error) {
	if t := r.threads[thread]; t != nil {
		return t, nil
	}
	t := &codexRecountThread{logs: map[codexCounts][]codexRecountLog{}, observations: map[codexCounts][]codexRecountObservation{}}
	var err error
	if t.facts, err = rolloutExecutions(ctx, tx, r.rollouts(), thread); err != nil {
		return nil, err
	}
	seats, err := readCodexSeats(ctx, tx, `WHERE s.thread=?`, thread)
	if err != nil {
		return nil, err
	}
	observations, err := readCodexObservations(ctx, tx, `lower(o.thread_id)=?`, thread)
	if err != nil {
		return nil, err
	}
	t.legacy = codexThreadHasLegacyUsage(thread, t.facts)
	t.executions = len(t.facts)+len(seats) != 0
	for _, log := range codexThreadLogs(thread, t.facts, seats) {
		counts := codexCountsOf(log.usage)
		t.logs[counts] = append(t.logs[counts], log)
	}
	for _, o := range observations {
		counts := codexCountsOf(o.usage)
		t.observations[counts] = append(t.observations[counts], o)
	}
	r.threads[thread] = t
	return t, nil
}

// codexThreadLogs joins the counted responses of a thread with its registered
// ones. A response in both is one row.
func codexThreadLogs(thread string, facts []RolloutExecution, seats []codexSeat) []codexRecountLog {
	var logs []codexRecountLog
	known := make(map[string]int, len(facts))
	add := func(log codexRecountLog) {
		if i, found := known[log.digest]; found {
			logs[i].projected = logs[i].projected || log.projected
			return
		}
		known[log.digest] = len(logs)
		logs = append(logs, log)
	}
	for _, seat := range seats {
		add(seat.codexRecountLog)
	}
	for _, fact := range facts {
		if fact.ResponseDigest != "" && fact.Input+fact.Output > 0 {
			add(codexRecountLog{digest: fact.ResponseDigest, thread: thread, usage: fact.UsageEvidenceVector})
		}
	}
	return logs
}

// bucket returns the transaction's bucket of the counts, holding at least the
// rows of thread. Where a projection was ever seen, it holds every thread that
// can matter there: any with an observation or a registered response. A thread
// with nothing but counted responses adds the same number to what is due and
// to what is counted, and so changes no decision.
func (r *CodexRecount) bucket(ctx context.Context, tx *sql.Tx, counts codexCounts, thread string, projected bool) (*codexRecountBucket, error) {
	b, joined := r.buckets[counts], r.joined[counts]
	if b == nil {
		b, joined = &codexRecountBucket{}, map[string]bool{}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM codex_recount_seats WHERE input_tokens=? AND output_tokens=? AND projected=1)`,
			counts.input, counts.output).Scan(&b.projected); err != nil {
			return nil, err
		}
		r.buckets[counts], r.joined[counts] = b, joined
		projected = projected || b.projected
	}
	join := func(thread string, logs []codexRecountLog, observations []codexRecountObservation) {
		joined[thread] = true
		for _, log := range logs {
			b.logs = addCodexLog(b.logs, log)
		}
		b.observations = append(b.observations, observations...)
	}
	if thread != "" && !joined[thread] {
		t, err := r.thread(ctx, tx, thread)
		if err != nil {
			return nil, err
		}
		join(thread, t.logs[counts], t.observations[counts])
	}
	if !projected || joined[""] {
		return b, nil
	}
	if !b.projected {
		b.projected, r.promoted[counts] = true, true
	}
	seats, err := readCodexSeats(ctx, tx, `WHERE s.input_tokens=? AND s.output_tokens=?`, counts.input, counts.output)
	if err != nil {
		return nil, err
	}
	observations, err := readCodexObservations(ctx, tx, `o.response_id='' AND o.input_tokens=? AND o.output_tokens=?`, counts.input, counts.output)
	if err != nil {
		return nil, err
	}
	byThread := map[string][]codexSeat{"": nil}
	for _, seat := range seats {
		byThread[codexThreadKey(seat.thread)] = append(byThread[codexThreadKey(seat.thread)], seat)
	}
	observed := map[string][]codexRecountObservation{}
	for _, o := range observations {
		observed[o.thread] = append(observed[o.thread], o)
		byThread[o.thread] = byThread[o.thread]
	}
	sources := r.rollouts()
	for _, member := range slices.Sorted(maps.Keys(byThread)) {
		if joined[member] {
			continue
		}
		var facts []RolloutExecution
		if member != "" {
			if facts, err = selectRolloutExecutions(ctx, tx, sources, member, ` AND e.input_tokens=? AND e.output_tokens=?`, counts.input, counts.output); err != nil {
				return nil, err
			}
		}
		join(member, codexThreadLogs(member, facts, byThread[member]), observed[member])
	}
	return b, nil
}

// threadCounted reports whether telemetry without a response ID is counted for
// the thread. Without one, nothing can stand in the place of a response.
func (r *CodexRecount) threadCounted(ctx context.Context, tx *sql.Tx, thread string) (bool, error) {
	counted, known := r.counted[thread]
	if known || thread == "" {
		return counted, nil
	}
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM telemetry_observations o WHERE lower(o.thread_id)=? AND o.state='otel_owned'
	  AND o.metered=1 AND +o.response_id='')`, thread).Scan(&counted)
	r.counted[thread] = counted
	return counted, err
}

func (r *CodexRecount) hasSeats(ctx context.Context, tx *sql.Tx, counts codexCounts) (bool, error) {
	if !r.checked {
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM codex_recount_seats)`).Scan(&r.registered); err != nil {
			return false, err
		}
		r.checked = true
	}
	if !r.registered {
		return false, nil
	}
	var found bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM codex_recount_seats WHERE input_tokens=? AND output_tokens=?)`, counts.input, counts.output).Scan(&found)
	return found, err
}

// CodexLog is one measured response as its publication presents it.
type CodexLog struct {
	Digest string
	// Thread executed the response. It is empty for a projection whose
	// executor is unknown.
	Thread string
	Usage  UsageEvidenceVector
	// Projected marks the publication of a parent projection; Linked a
	// response that has one among its representations.
	Projected, Linked bool
	// Foreign marks a response whose source this transaction does not publish.
	Foreign bool
	// Booked marks a response whose ledger row already holds its tokens.
	Booked bool
}

// CodexLogState is how a response enters the ledger.
type CodexLogState struct {
	// CountedBy names the observation that stands for the response, which then
	// has no tokens of its own. Held keeps it without tokens as pending.
	CountedBy string
	Held      bool
	// TakeOver names the equal observation the response replaces.
	TakeOver string
	// Direct marks a response nothing else can stand for. Its row can be
	// written later in the transaction.
	Direct bool
}

// Paid reports that the response holds its own tokens.
func (s CodexLogState) Paid() bool { return s.CountedBy == "" && !s.Held }

// SettleLog decides whether a response may hold its tokens and registers what
// the decision needs. It books other responses that this one makes certain.
// The caller writes the row of the response itself in the same transaction.
func (r *CodexRecount) SettleLog(ctx context.Context, tx *sql.Tx, log CodexLog) (CodexLogState, error) {
	counts, thread := codexCountsOf(log.Usage), codexThreadKey(log.Thread)
	direct := CodexLogState{Direct: true}
	if log.Usage.Input == 0 && log.Usage.Output == 0 {
		return direct, nil
	}
	if err := r.stopOnMismatch(ctx, tx, thread, log); err != nil {
		return direct, err
	}
	linked := log.Projected || log.Linked
	if thread == "" && !linked {
		return direct, nil
	}
	counted, err := r.threadCounted(ctx, tx, thread)
	if err != nil {
		return direct, err
	}
	if !linked && !counted {
		if seats, err := r.hasSeats(ctx, tx, counts); err != nil || !seats {
			return direct, err
		}
	}
	b, err := r.bucket(ctx, tx, counts, thread, linked)
	if err != nil {
		return direct, err
	}
	find := func() int {
		return slices.IndexFunc(b.logs, func(l codexRecountLog) bool { return l.digest == log.Digest })
	}
	next := codexRecountLog{digest: log.Digest, thread: thread, usage: log.Usage, projected: log.Projected || linked && thread == "", foreign: log.Foreign}
	if log.Booked {
		if i := find(); i < 0 {
			paid := next
			paid.foreign = false
			b.logs = append(b.logs, paid)
		} else {
			b.logs[i].countedBy, b.logs[i].held = "", false
		}
	}
	decision := b.settleLog(next)
	for _, digest := range decision.released {
		i := slices.IndexFunc(b.logs, func(l codexRecountLog) bool { return l.digest == digest })
		if digest == log.Digest {
			continue
		}
		if err := r.book(ctx, tx, codexSeat{b.logs[i], counts}); err != nil {
			return direct, err
		}
	}
	i := find()
	own := b.logs[i]
	own.projected = own.projected || linked
	b.logs[i].projected = own.projected
	if err := (codexSeat{own, counts}).put(ctx, tx); err != nil {
		return direct, err
	}
	if own.projected || !own.paid() {
		r.registered, r.checked, r.waiting[counts] = true, true, true
	}
	if own.thread != "" {
		r.changed[own.thread] = true
	}
	r.touched[counts] = r.touched[counts] || b.projected
	state := CodexLogState{CountedBy: own.countedBy, Held: own.held}
	if decision.action == codexLogTakeOver {
		state.TakeOver = decision.observation
	}
	return state, nil
}

func (r *CodexRecount) book(ctx context.Context, tx *sql.Tx, seat codexSeat) error {
	rows, err := bookCodexLog(ctx, tx, seat)
	if err != nil {
		return err
	}
	r.booked[seat.digest] = true
	for _, row := range rows {
		r.sessions[row.session] = true
		if err := r.rollouts().measured(ctx, tx, row.path); err != nil {
			return err
		}
	}
	if seat.thread != "" {
		r.changed[seat.thread] = true
	}
	return nil
}

// Rewritten reports that a response's stored row changed since the transaction
// read it, because another response made it certain.
func (r *CodexRecount) Rewritten(digest string) bool { return r.booked[digest] }

// Sessions returns the billing sessions of the responses booked again.
func (r *CodexRecount) Sessions() []string { return slices.Sorted(maps.Keys(r.sessions)) }

// stopOnMismatch looks for the same response in the telemetry of its thread
// with other counts. A projection does not know its thread.
func (r *CodexRecount) stopOnMismatch(ctx context.Context, tx *sql.Tx, thread string, log CodexLog) error {
	if thread == "" && !log.Projected {
		return nil
	}
	known, read := r.identified[thread]
	if !read {
		var err error
		if known, err = readCodexIdentified(ctx, tx, thread); err != nil {
			return err
		}
		r.identified[thread] = known
	}
	fact := RolloutExecution{ResponseDigest: log.Digest, UsageEvidenceVector: log.Usage}
	for _, o := range known {
		if codexResponseMismatch(o, fact) {
			if err := stopCodexAdditions(ctx, tx, codexRecountStop{codexStopAll, codexResponseMismatchReason}, r.now, o.key, log.Digest); err != nil {
				return err
			}
			r.stopWritten = true
			return nil
		}
	}
	return nil
}

// Finish leaves every thread whose evidence the publication changed with a
// work order, and a thread that a transcript executes without the marker of a
// session that only telemetry knows. thread is the execution thread of the
// published source, whose rows are written by now.
func (r *CodexRecount) Finish(ctx context.Context, tx *sql.Tx, thread string) error {
	if id := codexThreadKey(thread); id != "" {
		var marked bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM telemetry_sessions WHERE client='codex' AND lower(session_id)=?)`, id).Scan(&marked); err != nil {
			return err
		}
		if marked {
			if err := syncTelemetrySession(ctx, tx, &rolloutSources{}, id, r.now); err != nil {
				return err
			}
		}
	}
	soon, now := codexDueMS(r.now.Add(codexRecountFirstDelay)), r.now.UnixMilli()
	for counts := range r.waiting {
		// A held projection has no thread. A member of the bucket reviews it.
		if owner := r.buckets[counts].owner(); owner != "" {
			if err := ensureCodexRecountThread(ctx, tx, owner, soon); err != nil {
				return err
			}
		}
		for _, log := range r.buckets[counts].logs {
			if id := codexThreadKey(log.thread); id != "" && (log.projected || !log.paid()) {
				if err := ensureCodexRecountThread(ctx, tx, id, soon); err != nil {
					return err
				}
			}
		}
	}
	for counts := range r.promoted {
		if _, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_shortfalls WHERE scope<>'' AND input_tokens=? AND output_tokens=?`, counts.input, counts.output); err != nil {
			return err
		}
	}
	if !codexRecountHints {
		return nil
	}
	wake := maps.Clone(r.changed)
	if thread = codexThreadKey(thread); thread != "" && !wake[thread] {
		if err := wakeKnownCodexThread(ctx, tx, thread, now); err != nil {
			return err
		}
	}
	for counts := range r.promoted {
		// Suspects are only looked for where no projection was seen, so every
		// uncounted observation of the bucket is decided anew.
		for _, o := range r.buckets[counts].observations {
			wake[o.thread] = wake[o.thread] || o.state == codexObservationWaiting
		}
	}
	for id, needed := range wake {
		if needed {
			if err := wakeCodexRecount(ctx, tx, id, now); err != nil {
				return err
			}
		}
	}
	waiting := map[string]bool{}
	for counts, projected := range r.touched {
		if projected {
			for _, id := range r.buckets[counts].members() {
				waiting[id] = true
			}
		}
	}
	maps.DeleteFunc(waiting, func(id string, _ bool) bool { return wake[id] })
	if err := wakeCodexBucketWaits(ctx, tx, waiting, now); err != nil {
		return err
	}
	return wakeCodexInventoryWaits(ctx, tx, now)
}

// owner is the thread that reviews what has none in the bucket: the first one
// with an observation there. A response is only held while one exists.
func (b *codexRecountBucket) owner() string {
	owner := ""
	for _, o := range b.observations {
		if owner == "" || o.thread < owner {
			owner = o.thread
		}
	}
	return owner
}

// members are the threads that hold a row in the bucket.
func (b *codexRecountBucket) members() []string {
	seen := map[string]bool{}
	for _, o := range b.observations {
		seen[o.thread] = true
	}
	for _, log := range b.logs {
		seen[codexThreadKey(log.thread)] = true
	}
	delete(seen, "")
	return slices.Sorted(maps.Keys(seen))
}

// The queue. due_ms is when a thread is reviewed next. Every write that leaves
// something undecided ensures an order in the same transaction, so no thread
// depends on a later event to be reviewed. The other events only bring an
// order forward.

const (
	codexRecountFirstDelay = time.Minute
	codexRecountMaxDelay   = 10 * time.Minute
	codexRecountMaxTries   = 4
	codexRecountBatchSize  = 256
)

// codexRecountBudget is how long one pass starts further threads.
var codexRecountBudget = 2 * time.Second

// codexRecountHints lets a test turn off every early wake, to prove that the
// ensured orders alone settle a thread.
var codexRecountHints = true

// codexDueMS rounds up, so a review never starts before its time.
func codexDueMS(at time.Time) int64 {
	return (at.UnixNano() + int64(time.Millisecond) - 1) / int64(time.Millisecond)
}

// codexRecountDelay doubles from one minute to ten. The shift is limited
// before it is applied.
func codexRecountDelay(tries int) time.Duration {
	return min(codexRecountFirstDelay<<min(max(tries, 0), codexRecountMaxTries), codexRecountMaxDelay)
}

const codexEarlierDue = `due_ms=min(COALESCE(due_ms,excluded.due_ms),excluded.due_ms)`

// ensureCodexRecountThread guarantees an order no later than due.
func ensureCodexRecountThread(ctx context.Context, tx *sql.Tx, thread string, due int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO codex_recount_threads(thread,due_ms) VALUES(?,?)
	  ON CONFLICT(thread) DO UPDATE SET `+codexEarlierDue, thread, due)
	return err
}

// ensureCodexRecountThreads does the same for every thread in the set.
func ensureCodexRecountThreads(ctx context.Context, tx *sql.Tx, threads map[string]bool, due int64) error {
	if len(threads) == 0 {
		return nil
	}
	encoded, err := json.Marshal(slices.Sorted(maps.Keys(threads)))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO codex_recount_threads(thread,due_ms) SELECT value,?1 FROM json_each(?2) WHERE true
	  ON CONFLICT(thread) DO UPDATE SET `+codexEarlierDue+` WHERE due_ms IS NULL OR due_ms>excluded.due_ms`, due, string(encoded))
	return err
}

// wakeCodexRecount records new evidence for the thread.
func wakeCodexRecount(ctx context.Context, tx *sql.Tx, thread string, due int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO codex_recount_threads(thread,wanted,due_ms) VALUES(?,1,?)
	  ON CONFLICT(thread) DO UPDATE SET wanted=wanted+1,tries=0,`+codexEarlierDue, thread, due)
	return err
}

// wakeKnownCodexThread wakes a thread that has telemetry or a registered
// response. Any other has nothing to review, however often its transcript grows.
func wakeKnownCodexThread(ctx context.Context, tx *sql.Tx, thread string, due int64) error {
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM telemetry_observations o WHERE lower(o.thread_id)=?1
	  AND o.state IN ('pending','otel_owned','jsonl_owned') AND o.metered=1) OR EXISTS(SELECT 1 FROM codex_recount_seats WHERE thread=?1)`,
		thread).Scan(&known); err != nil || !known {
		return err
	}
	return wakeCodexRecount(ctx, tx, thread, due)
}

// scheduleEarlier brings a review forward that no new evidence asks for.
func scheduleEarlier(ctx context.Context, tx *sql.Tx, thread string, due int64) error {
	if !codexRecountHints {
		return nil
	}
	return ensureCodexRecountThread(ctx, tx, thread, due)
}

// deferFallback replaces the order seen at the start of the transaction. It
// never replaces one that newer evidence has set since.
func deferFallback(ctx context.Context, tx *sql.Tx, thread string, seen sql.NullInt64, due int64, tries int) error {
	_, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET due_ms=?,tries=? WHERE thread=? AND due_ms IS ?`, due, tries, thread, seen)
	return err
}

// wakeCodexBucketWaits wakes those of the threads that wait for another row of
// a projected bucket.
func wakeCodexBucketWaits(ctx context.Context, tx *sql.Tx, threads map[string]bool, due int64) error {
	if !codexRecountHints || len(threads) == 0 {
		return nil
	}
	encoded, err := json.Marshal(slices.Sorted(maps.Keys(threads)))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE codex_recount_threads SET wanted=wanted+1,tries=0,due_ms=min(COALESCE(due_ms,?1),?1)
	  WHERE wait_bucket=1 AND thread IN (SELECT value FROM json_each(?2))`, due, string(encoded))
	return err
}

// wakeCodexInventoryWaits wakes every thread that waits for an inventory, a
// publication or a source identity. The session index finishes inventories too
// and has no recount.
func wakeCodexInventoryWaits(ctx context.Context, tx *sql.Tx, due int64) error {
	if !codexRecountHints {
		return nil
	}
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='codex_recount_threads')`).Scan(&present); err != nil || !present {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET wanted=wanted+1,tries=0,due_ms=min(COALESCE(due_ms,?1),?1) WHERE wait_inventory=1`, due)
	return err
}

func scheduleCodexVoteWaits(ctx context.Context, tx *sql.Tx, thread string, due int64) error {
	if !codexRecountHints {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET due_ms=min(COALESCE(due_ms,?1),?1) WHERE wait_votes=1 AND thread<>?2`, due, thread)
	return err
}

func codexRecountRevision(ctx context.Context, tx *sql.Tx) (rule int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT rule FROM codex_recount_state WHERE singleton=1`).Scan(&rule)
	return rule, err
}

// stopCodexAdditions stores a stop with the observations and responses that
// caused it. An older program leaves the store of a newer one alone.
func stopCodexAdditions(ctx context.Context, tx *sql.Tx, stop codexRecountStop, now time.Time, evidence ...string) error {
	rule, err := codexRecountRevision(ctx, tx)
	if err != nil || rule > codexRecountRule {
		return err
	}
	encoded, err := json.Marshal(append([]string{}, evidence...))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES(?,?,?,?,?) ON CONFLICT(scope) DO NOTHING`,
		stop.scope, stop.reason, codexRecountRule, formatTelemetryTime(now), string(encoded))
	return err
}

// stopOnMeasuredMismatch compares one incoming observation with the response
// of the same ID in the ledger, whichever thread executed it.
func stopOnMeasuredMismatch(ctx context.Context, tx *sql.Tx, o telemetryExecution, now time.Time) error {
	digest := telemetryResponseDigest(o.response)
	if digest == "" {
		return nil
	}
	fact := RolloutExecution{ResponseDigest: digest}
	prefix := codexResponseKeyPrefix + digest + ":"
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(s.input_tokens,e.input_tokens),COALESCE(s.output_tokens,e.output_tokens)
	  FROM usage_events e JOIN usage_request_facts f ON f.event_key=e.event_key LEFT JOIN codex_recount_seats s ON s.digest=?
	  WHERE e.event_key>=? AND e.event_key<? AND (json_extract(f.facts_json,'$.codex_rollout.measured')=1 OR s.digest IS NOT NULL)`, digest, prefix, prefix+"~")
	if err != nil {
		return err
	}
	defer rows.Close()
	mismatch := false
	for rows.Next() {
		if err := rows.Scan(&fact.Input, &fact.Output); err != nil {
			return err
		}
		mismatch = mismatch || codexResponseMismatch(o, fact)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || !mismatch {
		return err
	}
	return stopCodexAdditions(ctx, tx, codexRecountStop{codexStopAll, codexResponseMismatchReason}, now, o.key, digest)
}
