package store

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Codex telemetry carries no response ID, so requests are reconciled by
// number: within one execution thread, requests with the same input and output
// counts are due as many times as the side that recorded more of them.
//
// How many are missing does not say which. A response and an observation of one
// thread and the same counts may be one request or two, and a projection
// without an executor may be the request of any observation. Neither time nor
// model excludes a pair: the two sides are written at different moments, by a
// process that can be suspended in between, and take the model from different
// places. A row is therefore booked only when no row that may be the same
// request holds tokens. It is then missing under every possible pairing, and
// nothing has to be chosen. Everything else is held.
//
// This file holds the rules only. It reads and writes no database; callers load
// the rows and store the decisions in one transaction.

const (
	// codexRecountRule is raised to review every thread again and lift stops.
	codexRecountRule = 1

	// A transcript record belongs to a completion seen up to this long after
	// or, for clock granularity, before it.
	codexSuspectAfter  = time.Minute
	codexSuspectBefore = time.Second

	// Telemetry around the edges of a listening interval may never have
	// arrived: the lead covers the pairing window, the tail late delivery.
	codexListenLead = time.Minute
	codexListenTail = 10 * time.Minute

	codexStopPairs  = 10
	codexStopWindow = 7 * 24 * time.Hour

	// codexStopAll is the scope of a stop that covers every client version.
	codexStopAll = "*"

	codexResponseMismatchReason = "response_mismatch"
	codexRepeatedMismatchReason = "repeated_mismatch"
)

// codexHold says why an observation is not counted yet.
type codexHold string

const (
	codexHoldWaiting codexHold = "waiting"
	codexHoldSource  codexHold = "source"
	codexHoldLegacy  codexHold = "legacy"
	// codexHoldGuardian waits for the executor of a projection that may be this
	// request.
	codexHoldGuardian codexHold = "guardian"
	// codexHoldAmbiguous means that the thread lacks a request, but that the
	// evidence does not say which. It also applies to responses.
	codexHoldAmbiguous codexHold = "ambiguous"
	codexHoldSuspect   codexHold = "suspect"
	codexHoldStopped   codexHold = "stopped"
	// codexHoldVotes waits until other threads have confirmed their suspects,
	// which may stop the client version.
	codexHoldVotes codexHold = "votes"
	// codexHoldNever marks an observation no later evidence can admit: an
	// imported one, or one without an observed time. It is not a thread state.
	codexHoldNever codexHold = "never"
)

type codexObservationState uint8

const (
	// codexObservationWaiting is not counted, whether still pending or already
	// matched by a transcript. It keeps taking part in the count.
	codexObservationWaiting codexObservationState = iota
	codexObservationCounted
	// codexObservationTakenOver has given its usage to an equal execution, or
	// is reserved for one by the running transaction. Either way it remains
	// evidence of one request, no longer holds usage, and cannot be chosen
	// again. A caller that reloads rows before the takeover is written must
	// load the observation in this state together with the successor.
	codexObservationTakenOver
)

// codexRecountObservation is one metered observation without a response ID.
type codexRecountObservation struct {
	key, thread, source, version string
	usage                        UsageEvidenceVector
	observed, received           time.Time
	state                        codexObservationState
	// settled is set when a waiting observation is already stored as covered,
	// so deciding the same again writes nothing.
	settled bool
	// blocked is why a waiting observation does not take part in the count.
	// planCodexRecount sets it.
	blocked codexHold
}

// codexRecountLog is one distinct response digest of the transcripts. The
// thread is empty while a parent projection has no known executor.
type codexRecountLog struct {
	digest, thread string
	usage          UsageEvidenceVector
	projected      bool
	// foreign is set when the running publication does not own the source of
	// the response. It cannot verify a takeover, so an observation stands for
	// the response instead. Only settleLog reads it.
	foreign bool
	// countedBy names the counted observation whose place the response takes in
	// the totals. It says that the response has no tokens of its own, not
	// whose request the observation is: that one can belong to another thread.
	countedBy string
	// held is set on a response without tokens that no observation stands for.
	// Its thread lacks a request, but counted telemetry of the thread may be
	// this one.
	held bool
}

func (l codexRecountLog) paid() bool { return l.countedBy == "" && !l.held }

// codexRecountBucket holds the rows of one pair of input and output counts. It
// may hold rows of any thread; an unprojected bucket compares each thread on
// its own.
type codexRecountBucket struct {
	// projected records that a parent projection was ever seen here. It never
	// reverts, so the comparison never narrows back to one thread.
	projected    bool
	logs         []codexRecountLog
	observations []codexRecountObservation
}

// codexThreadKey is the identity used to compare threads. An ID that is not a
// UUID cannot be matched with telemetry and yields the empty string.
func codexThreadKey(thread string) string {
	canonical, _ := NormalizeThreadID(thread)
	return canonical
}

// codexThreadTally is one thread's part of a bucket.
type codexThreadTally struct {
	// responses and instants are how many requests either side proves alone.
	responses, instants int
	// booked is how many rows with tokens the thread holds, from either side.
	booked int
	// response and observation report that a row of that side holds tokens, or
	// is about to. It may be the request of any row of the other side.
	response, observation bool
	// settled holds the instants that need no further row.
	settled map[any]bool
}

type codexTally struct {
	// due is how many requests the evidence proves; counted is how many the
	// ledger holds, from either side.
	due, counted int
	// unclear is how many requests stay missing after logs and observations
	// are booked, because nothing says which they are.
	unclear int
	threads map[string]*codexThreadTally
	// projection reports that a projection without an executor holds tokens, or
	// is about to. It may be the request of any observation.
	projection bool
	// logs and observations are missing under every possible pairing and are
	// all different requests, so booking all of them is right whichever is true.
	logs         []*codexRecountLog
	observations []*codexRecountObservation
}

// tally counts the bucket as seen from thread and finds what is certainly
// missing. Waiting observations take part only when withWaiting is set and
// nothing blocks them.
func (b *codexRecountBucket) tally(thread string, withWaiting bool) codexTally {
	thread = codexThreadKey(thread)
	t := codexTally{threads: map[string]*codexThreadTally{}}
	of := func(id string) *codexThreadTally {
		if !b.projected && id != thread {
			return nil
		}
		if t.threads[id] == nil {
			t.threads[id] = &codexThreadTally{settled: map[any]bool{}}
		}
		return t.threads[id]
	}
	type request struct {
		thread  string
		instant any
	}
	observed, requests := false, map[request][]*codexRecountObservation{}
	for i := range b.observations {
		o := &b.observations[i]
		id := codexThreadKey(o.thread)
		side := of(id)
		if side == nil || o.state == codexObservationWaiting && (!withWaiting || o.blocked != "") {
			continue
		}
		requests[request{id, o.instant()}] = append(requests[request{id, o.instant()}], o)
		if o.state == codexObservationWaiting {
			continue
		}
		side.settled[o.instant()] = true
		if o.state == codexObservationCounted {
			t.counted++
			side.booked++
			side.observation, observed = true, true
		}
	}
	unlinked := 0
	for i := range b.logs {
		log := &b.logs[i]
		id := codexThreadKey(log.thread)
		if id == "" {
			unlinked++
			if log.paid() {
				t.counted++
			} else if !observed {
				t.logs = append(t.logs, log)
			}
			t.projection = t.projection || log.paid() || !observed
		} else if side := of(id); side != nil {
			side.responses++
			if log.paid() {
				t.counted++
				side.booked++
			} else if !side.observation {
				t.logs = append(t.logs, log)
			}
			side.response = side.response || log.paid() || !side.observation
		}
	}
	for r, records := range requests {
		side := t.threads[r.thread]
		side.instants++
		if side.settled[r.instant] || side.response || t.projection {
			continue
		}
		first := slices.MinFunc(records, func(a, b *codexRecountObservation) int { return strings.Compare(a.key, b.key) })
		// Records of one instant that disagree do not say what to book.
		if !slices.ContainsFunc(records, func(o *codexRecountObservation) bool { return o != first && !equalTelemetryUsage(o.usage, first.usage) }) {
			t.observations = append(t.observations, first)
		}
	}
	surplus := 0
	for _, side := range t.threads {
		t.due += side.responses
		surplus += max(0, side.instants-side.responses)
	}
	t.due += max(surplus, unlinked)
	// A request that an earlier version counted twice takes the place of a
	// missing one. When that leaves fewer places than missing rows, nothing
	// says which of them to book.
	if len(t.logs)+len(t.observations) > t.due-t.counted {
		t.logs, t.observations = nil, nil
	}
	t.unclear = t.due - t.counted - len(t.logs) - len(t.observations)
	for _, o := range t.observations {
		t.threads[codexThreadKey(o.thread)].settled[o.instant()] = true
	}
	return t
}

// release books the responses that are certainly missing and returns them.
func (t *codexTally) release() []string {
	var released []string
	for _, log := range t.logs {
		log.countedBy, log.held = "", false
		t.counted++
		released = append(released, log.digest)
	}
	slices.Sort(released)
	return released
}

// instant identifies the request of an observation within its thread and
// bucket. Codex emits one completion per request, so records of one instant
// are one request however often they were delivered.
func (o codexRecountObservation) instant() any {
	if o.observed.IsZero() {
		return o.key
	}
	return o.observed.UnixNano()
}

type codexLogAction uint8

const (
	// codexLogCount books the response with its own tokens.
	codexLogCount codexLogAction = iota
	// codexLogTakeOver books it in place of an equal counted observation.
	codexLogTakeOver
	// codexLogRepresent keeps it without tokens, counted by an observation.
	codexLogRepresent
	// codexLogHold keeps it without tokens as ambiguous: a request is missing,
	// and it may be this one or one that telemetry already counted.
	codexLogHold
)

type codexLogDecision struct {
	action      codexLogAction
	observation string
	// released lists other responses without tokens that must now be booked with
	// their own, and no longer refer to an observation. It can include the
	// response just settled when that one was known before.
	released []string
}

// settleLog decides how a measured response enters the ledger and applies the
// decision to the bucket, so the next response of the same transaction sees
// it. Waiting observations, gates and stops do not affect transcripts.
func (b *codexRecountBucket) settleLog(log codexRecountLog) codexLogDecision {
	thread := codexThreadKey(log.thread)
	if log.usage.Input == 0 && log.usage.Output == 0 || thread == "" && !log.projected {
		return codexLogDecision{}
	}
	b.projected = b.projected || log.projected
	i := slices.IndexFunc(b.logs, func(old codexRecountLog) bool { return old.digest == log.digest })
	known := i >= 0
	if known {
		// The other representation of a known response adds no request. It can
		// name the executor of a projection.
		if old := &b.logs[i]; codexThreadKey(old.thread) == "" {
			old.thread = thread
		}
	} else {
		i = len(b.logs)
		log.countedBy, log.held = "", true
		b.logs = append(b.logs, log)
	}
	settled := &b.logs[i]
	thread = codexThreadKey(settled.thread)
	t := b.tally(thread, false)
	decision := codexLogDecision{released: t.release()}
	if !known && settled.paid() {
		// Its own booking is the action, not a release.
		decision.released = slices.DeleteFunc(decision.released, func(digest string) bool { return digest == log.digest })
	}
	if settled.paid() {
		return decision
	}
	if t.counted < t.due {
		// A place under the observation of another thread is only for a complete
		// bucket, and a link can have shown that this one is not.
		settled.countedBy, settled.held = "", true
	}
	if settled.held && !log.projected && !log.foreign {
		if observation, released := b.takeOver(settled); observation != "" {
			return codexLogDecision{codexLogTakeOver, observation, append(decision.released, released...)}
		}
	}
	if settled.held {
		b.place(settled, t.counted >= t.due)
	}
	decision.action, decision.observation = codexLogRepresent, settled.countedBy
	if settled.held {
		decision.action = codexLogHold
	}
	return decision
}

// takeOver books a held response in place of the only counted observation of
// its thread, if they are equal, and releases the responses this makes certain.
// The digest identifies the row from then on, so it is right whichever request
// the observation was. With a second counted observation left, that one could
// be the same request as the response.
func (b *codexRecountBucket) takeOver(log *codexRecountLog) (string, []string) {
	thread := codexThreadKey(log.thread)
	var only *codexRecountObservation
	for i := range b.observations {
		if o := &b.observations[i]; o.state == codexObservationCounted && codexThreadKey(o.thread) == thread {
			if only != nil {
				return "", nil
			}
			only = o
		}
	}
	if only == nil || !equalTelemetryUsage(only.usage, log.usage) {
		return "", nil
	}
	only.state, log.held = codexObservationTakenOver, false
	t := b.tally(thread, false)
	if i := slices.IndexFunc(b.logs, func(l codexRecountLog) bool { return l.countedBy == only.key }); i >= 0 && !slices.Contains(t.logs, &b.logs[i]) {
		// The response it stands for would be left without a place.
		only.state, log.held = codexObservationCounted, true
		return "", nil
	}
	return only.key, t.release()
}

// place lets a counted observation that stands for no response yet stand for a
// held one: one of its thread, or any other when the bucket is complete. There
// always is one then, because the bucket holds at least as many rows as there
// are responses. Which one says nothing about whose request it is.
func (b *codexRecountBucket) place(log *codexRecountLog, complete bool) {
	thread := codexThreadKey(log.thread)
	var free *codexRecountObservation
	for i := range b.observations {
		o := &b.observations[i]
		own := codexThreadKey(o.thread) == thread
		if o.state != codexObservationCounted || !own && !(complete && b.projected) ||
			slices.ContainsFunc(b.logs, func(l codexRecountLog) bool { return l.countedBy == o.key }) {
			continue
		}
		if free == nil || cmp.Or(boolFirst(own, codexThreadKey(free.thread) == thread), strings.Compare(o.key, free.key)) < 0 {
			free = o
		}
	}
	if free != nil {
		log.countedBy, log.held = free.key, false
	}
}

func boolFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

type codexObservationAction uint8

const (
	// codexObservationKeep leaves the observation uncounted, for its hold.
	codexObservationKeep codexObservationAction = iota
	codexObservationCount
	// codexObservationCovered settles it as already counted by its thread.
	codexObservationCovered
)

type codexObservationDecision struct {
	observation string
	action      codexObservationAction
	hold        codexHold
}

// settleObservation decides one waiting observation and applies the decision
// to the tally, which was taken with waiting observations and has released its
// responses.
func (t *codexTally) settleObservation(o *codexRecountObservation) codexObservationDecision {
	decision := codexObservationDecision{observation: o.key, hold: o.blocked}
	if o.blocked != "" {
		return decision
	}
	side := t.threads[codexThreadKey(o.thread)]
	switch {
	case slices.Contains(t.observations, o):
		o.state = codexObservationCounted
		t.counted++
		decision.action = codexObservationCount
	case side.settled[o.instant()] || side.instants <= max(side.responses, side.booked):
		// Telemetry proves no request that the thread lacks.
		decision.action = codexObservationCovered
	case t.unclear <= 0 || !side.response && t.projection:
		// A projection accounts for it, or may do so.
		decision.hold = codexHoldGuardian
	default:
		decision.hold = codexHoldAmbiguous
	}
	return decision
}

// codexThreadGate is what the admission of a thread's observations depends on.
type codexThreadGate struct {
	// inventory is when the newest accepted source inventory was captured.
	inventory time.Time
	// published is set when every source of the thread is published and has
	// a settled identity.
	published bool
	legacy    bool
}

// hold returns why the observation may not be counted yet, and when time alone
// can change that.
func (g codexThreadGate) hold(o codexRecountObservation, now time.Time, settleAfter time.Duration) (codexHold, time.Time) {
	ready := o.received.Add(settleAfter)
	switch {
	case o.source != "receiver" || o.observed.IsZero():
		return codexHoldNever, time.Time{}
	case now.Before(ready):
		return codexHoldWaiting, ready
	case !g.inventory.After(o.received):
		return codexHoldWaiting, time.Time{}
	case !g.published:
		return codexHoldSource, time.Time{}
	case g.legacy:
		return codexHoldLegacy, time.Time{}
	}
	return "", time.Time{}
}

// codexThreadHasLegacyUsage reports counted usage without a response identity,
// which can cover several requests. The facts must come from
// rolloutExecutions: it assigns them to the thread that executed them, by the
// source's own thread or the proof kept when the source was detached. The
// billing session of a child's fact can be its parent.
func codexThreadHasLegacyUsage(thread string, facts []RolloutExecution) bool {
	thread = codexThreadKey(thread)
	return slices.ContainsFunc(facts, func(f RolloutExecution) bool {
		return f.ResponseDigest == "" && f.positive() && codexThreadKey(f.Thread) == thread
	})
}

// codexSuspect is an observation held because a transcript record next to it
// may be the same request with different counts.
type codexSuspect struct {
	observation, thread, version string
	observed                     time.Time
	// recorded is when the transcript record was written. Entries are stored
	// with it, because the coverage that decides heard can still change. Each
	// record is evidence of one mismatch, whichever observation it belongs to,
	// so only one entry has it. It is zero for the others, which are held as
	// well but never heard.
	recorded time.Time
	// heard is set when the receiver was certainly listening, so the missing
	// telemetry of the transcript record is not a known loss. Every plan
	// decides it from the coverage it is given; a stored value has no effect.
	heard bool
	// stale is set by the caller on an entry whose thread has new evidence
	// since the entry was written. It may no longer be a suspect.
	stale bool
}

// codexSuspects returns the admitted observations of a thread that no
// transcript matches and that lie next to a transcript record that no telemetry
// matches. Any of them may be the request of that record, so all are held.
// Paired one to one, they tell how many mismatches there are; which observation
// stands for a pair says nothing. recheck is when a pair inside the open
// listening interval can become heard.
func codexSuspects(thread string, buckets []*codexRecountBucket, coverage []TelemetryCoverageInterval, now time.Time) (suspects []codexSuspect, recheck time.Time) {
	thread = codexThreadKey(thread)
	type lonely struct {
		id, version, model string
		at                 time.Time
		bucket             int
		used               bool
	}
	var observations, logs []lonely
	for n, b := range buckets {
		inThread := func(id string) bool { return codexThreadKey(id) == thread }
		hasLog := slices.ContainsFunc(b.logs, func(log codexRecountLog) bool { return inThread(log.thread) })
		hasObservation := slices.ContainsFunc(b.observations, func(o codexRecountObservation) bool { return inThread(o.thread) })
		if !hasLog && !b.projected {
			for _, o := range b.observations {
				if inThread(o.thread) && o.state == codexObservationWaiting && o.blocked == "" {
					observations = append(observations, lonely{id: o.key, version: o.version, model: o.usage.Model, at: o.observed, bucket: n})
				}
			}
		}
		if !hasObservation {
			for _, log := range b.logs {
				// An unreadable time is the zero time, outside every window.
				if at, _ := time.Parse(time.RFC3339Nano, log.usage.EventAt); inThread(log.thread) {
					logs = append(logs, lonely{id: log.digest, model: log.usage.Model, at: at})
				}
			}
		}
	}
	order := func(a, b lonely) int { return cmp.Or(a.at.Compare(b.at), strings.Compare(a.id, b.id)) }
	slices.SortFunc(observations, order)
	slices.SortFunc(logs, order)
	type instant struct {
		bucket int
		at     int64
	}
	// Every window has the same length, so taking the earliest free record in
	// time order gives the largest matching.
	paired := map[instant]bool{}
	first := 0
	for _, o := range observations {
		for first < len(logs) && logs[first].at.Before(o.at.Add(-codexSuspectBefore)) {
			first++
		}
		same, near := instant{o.bucket, o.at.UnixNano()}, false
		suspect := codexSuspect{observation: o.id, thread: thread, version: o.version, observed: o.at}
		for i := first; i < len(logs) && !logs[i].at.After(o.at.Add(codexSuspectAfter)); i++ {
			if logs[i].model != o.model {
				continue
			}
			near = true
			// Another delivery of a request is no further sign of a mismatch.
			if logs[i].used || paired[same] {
				continue
			}
			logs[i].used, paired[same] = true, true
			heard, again := codexHeard(coverage, logs[i].at, now)
			recheck = earlierTime(recheck, again)
			suspect.recorded, suspect.heard = logs[i].at, heard
		}
		if near {
			suspects = append(suspects, suspect)
		}
	}
	return suspects, recheck
}

func earlierTime(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// codexHeard reports whether telemetry of a request at the given time must
// have arrived. While the listener still runs, its interval ends now; when
// only the tail is missing, recheck is when it will have passed.
func codexHeard(coverage []TelemetryCoverageInterval, at, now time.Time) (heard bool, recheck time.Time) {
	for _, interval := range coverage {
		start, startErr := time.Parse(time.RFC3339Nano, interval.StartedAt)
		end, endErr := time.Parse(time.RFC3339Nano, interval.EndedAt)
		switch interval.Kind {
		case "gap":
			// An unreadable bound leaves the loss open on that side.
			if (startErr != nil || !at.Before(start.Add(-codexListenTail))) && (endErr != nil || !at.After(end.Add(codexListenLead))) {
				return false, time.Time{}
			}
		case "listening":
			// The end is "unknown" when the listener exited unrecorded. It
			// then reads as the zero time, and nothing lies before it.
			open := interval.EndedAt == ""
			if open {
				end = now
			}
			if startErr != nil || at.Before(start.Add(codexListenLead)) {
				continue
			}
			if settled := at.Add(codexListenTail); !settled.After(end) {
				heard = true
			} else if open {
				recheck = settled
			}
		}
	}
	if heard {
		return true, time.Time{}
	}
	return false, recheck
}

// codexRecountStop ends additions for one client version or for all.
type codexRecountStop struct{ scope, reason string }

// codexVersionsToStop returns the client versions with enough heard suspects
// inside one window of occurrence time.
func codexVersionsToStop(suspects []codexSuspect) []string {
	times := map[string][]time.Time{}
	for _, s := range suspects {
		if s.heard {
			times[s.version] = append(times[s.version], s.observed)
		}
	}
	var versions []string
	for version, at := range times {
		slices.SortFunc(at, time.Time.Compare)
		for i := codexStopPairs - 1; i < len(at); i++ {
			if at[i].Sub(at[i-codexStopPairs+1]) <= codexStopWindow {
				versions = append(versions, version)
				break
			}
		}
	}
	slices.Sort(versions)
	return versions
}

// codexResponseMismatch reports a response recorded with different input or
// output counts on the two sides, which stops additions for every version. The
// observation must be metered and the execution measured.
func codexResponseMismatch(o telemetryExecution, fact RolloutExecution) bool {
	return o.source == "receiver" && o.response != "" && telemetryResponseDigest(o.response) == fact.ResponseDigest &&
		o.vector.Input+o.vector.Output > 0 && fact.Input+fact.Output > 0 &&
		(o.vector.Input != fact.Input || o.vector.Output != fact.Output)
}

// codexAdditionsStopped reports whether additions are stopped for a client
// version. rule is the revision that last reviewed the store: an older program
// treats a newer one as stopped.
func codexAdditionsStopped(stops []codexRecountStop, rule int, version string) bool {
	return rule > codexRecountRule || slices.ContainsFunc(stops, func(s codexRecountStop) bool {
		return s.scope == codexStopAll || s.scope == version
	})
}

// codexRecountInput is everything the review of one thread depends on.
type codexRecountInput struct {
	thread      string
	now         time.Time
	settleAfter time.Duration
	// gates is keyed by canonical thread. A thread without one is not ready.
	gates map[string]codexThreadGate
	// buckets holds every row of the thread and, where a projection was ever
	// seen, the rows of the other threads that share the counts.
	buckets  []*codexRecountBucket
	coverage []TelemetryCoverageInterval
	// suspects holds the stored entries of every thread. Those of the reviewed
	// thread are replaced by the plan.
	suspects []codexSuspect
	stops    []codexRecountStop
	rule     int
}

type codexRecountPlan struct {
	// released lists represented responses to book with their own tokens.
	released []string
	// decisions holds one entry for every waiting observation of the thread,
	// by key, most of them without anything to write. Use batch to store them.
	decisions []codexObservationDecision
	// settled names the observations that are already stored as covered.
	settled  map[string]bool
	suspects []codexSuspect
	stops    []codexRecountStop
	// placed lists held responses that an observation now stands for.
	placed []codexPlacedLog
	// waits names every kind of evidence the thread waits for. One observation
	// can wait for an inventory while another waits for votes, so each kind is
	// stored and woken on its own.
	waits codexRecountWaits
	// refresh names the threads whose stale suspects decide whether a client
	// version is stopped. Until they are reviewed, its observations here are
	// held for votes. The suspects of this plan are current all the same, so
	// threads that wait for each other each settle the other's question.
	refresh []string
	// due is when time alone can change the result, zero when it cannot.
	due time.Time
}

type codexPlacedLog struct{ digest, observation string }

// codexRecountWaits is what can change the result of a review besides time and
// evidence of the thread itself.
type codexRecountWaits struct {
	// inventory waits for an accepted source inventory or a publication.
	inventory bool
	// bucket waits for other rows with the same counts, in any thread. It is
	// set whenever a request is missing and nothing says which, even if every
	// row of the thread has its place.
	bucket bool
	// votes waits for other threads to confirm their suspects.
	votes bool
}

// codexRecountBatch is the part of a plan one transaction writes.
type codexRecountBatch struct {
	released  []string
	decisions []codexObservationDecision
	placed    []codexPlacedLog
	// more is set when changes are left over. The thread is then planned again
	// from the stored rows before it counts as reviewed.
	more bool
}

// batch returns the first changes of the plan, at most limit of them. It skips
// decisions that write nothing, so every transaction makes progress however
// many settled observations the thread has. Usage comes before bookkeeping.
func (p codexRecountPlan) batch(limit int) codexRecountBatch {
	var out codexRecountBatch
	take := func() bool {
		if len(out.released)+len(out.decisions)+len(out.placed) == limit {
			out.more = true
		}
		return !out.more
	}
	for _, digest := range p.released {
		if take() {
			out.released = append(out.released, digest)
		}
	}
	write := func(action codexObservationAction) {
		for _, d := range p.decisions {
			if d.action == action && (action == codexObservationCount || !p.settled[d.observation]) && take() {
				out.decisions = append(out.decisions, d)
			}
		}
	}
	write(codexObservationCount)
	// These can refer to an observation counted just before.
	for _, placed := range p.placed {
		if take() {
			out.placed = append(out.placed, placed)
		}
	}
	write(codexObservationCovered)
	return out
}

// planCodexRecount reviews the waiting observations of one thread. Suspects
// and stops are settled before anything is counted.
func planCodexRecount(in codexRecountInput) codexRecountPlan {
	plan := codexRecountPlan{settled: map[string]bool{}}
	thread := codexThreadKey(in.thread)
	if thread == "" {
		return plan
	}
	type waiting struct {
		bucket      *codexRecountBucket
		observation *codexRecountObservation
	}
	var all []waiting
	for _, b := range in.buckets {
		for i := range b.observations {
			o := &b.observations[i]
			if o.state != codexObservationWaiting {
				continue
			}
			id := codexThreadKey(o.thread)
			var due time.Time
			o.blocked, due = in.gates[id].hold(*o, in.now, in.settleAfter)
			if id == thread {
				plan.due = earlierTime(plan.due, due)
				plan.waits.inventory = plan.waits.inventory || o.blocked == codexHoldSource || o.blocked == codexHoldWaiting && due.IsZero()
			}
			all = append(all, waiting{b, o})
		}
	}
	var recheck time.Time
	plan.suspects, recheck = codexSuspects(thread, in.buckets, in.coverage, in.now)
	plan.due = earlierTime(plan.due, recheck)
	current, confirmed := slices.Clone(plan.suspects), slices.Clone(plan.suspects)
	for _, s := range in.suspects {
		if codexThreadKey(s.thread) == thread {
			continue
		}
		s.heard, _ = codexHeard(in.coverage, s.recorded, in.now)
		current = append(current, s)
		if !s.stale {
			confirmed = append(confirmed, s)
		}
	}
	for _, version := range codexVersionsToStop(confirmed) {
		if stop := (codexRecountStop{version, codexRepeatedMismatchReason}); !slices.Contains(in.stops, stop) {
			plan.stops = append(plan.stops, stop)
		}
	}
	stops := slices.Concat(in.stops, plan.stops)
	open := slices.DeleteFunc(codexVersionsToStop(current), func(version string) bool { return codexAdditionsStopped(stops, in.rule, version) })
	for _, s := range current {
		if s.stale && s.heard && slices.Contains(open, s.version) {
			plan.refresh = append(plan.refresh, codexThreadKey(s.thread))
		}
	}
	slices.Sort(plan.refresh)
	plan.refresh = slices.Compact(plan.refresh)
	held := map[string]bool{}
	for _, s := range current {
		held[s.observation] = true
	}
	for _, w := range all {
		if o := w.observation; o.blocked != "" {
			continue
		} else if held[o.key] {
			o.blocked = codexHoldSuspect
		} else if codexAdditionsStopped(stops, in.rule, o.version) {
			o.blocked = codexHoldStopped
		} else if slices.Contains(open, o.version) {
			o.blocked = codexHoldVotes
		}
	}
	slices.SortFunc(all, func(a, b waiting) int { return strings.Compare(a.observation.key, b.observation.key) })
	tallies := map[*codexRecountBucket]*codexTally{}
	for _, b := range in.buckets {
		t := b.tally(thread, true)
		plan.released = append(plan.released, t.release()...)
		plan.waits.bucket = plan.waits.bucket || t.unclear > 0
		tallies[b] = &t
	}
	for _, w := range all {
		if codexThreadKey(w.observation.thread) == thread {
			d := tallies[w.bucket].settleObservation(w.observation)
			plan.settled[d.observation] = w.observation.settled
			plan.decisions = append(plan.decisions, d)
			plan.waits.bucket = plan.waits.bucket || d.hold == codexHoldGuardian
			plan.waits.votes = plan.waits.votes || d.hold == codexHoldVotes
		}
	}
	for _, b := range in.buckets {
		for i := range b.logs {
			log := &b.logs[i]
			if !log.held || !b.projected && codexThreadKey(log.thread) != thread {
				continue
			}
			if b.place(log, tallies[b].counted >= tallies[b].due); !log.held {
				plan.placed = append(plan.placed, codexPlacedLog{log.digest, log.countedBy})
			}
		}
	}
	return plan
}
