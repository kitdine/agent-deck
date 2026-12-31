package store

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// recountMixedA spells recountThreadA as neither lower nor upper case does.
const recountMixedA = "8199B283-4635-4e6A-aCB0-bE35e3Af26aA"

const (
	recountThreadA = "8199b283-4635-4e6a-acb0-be35e3af26aa"
	recountThreadB = "8199b283-4635-4e6a-acb0-be35e3af26bb"
	recountThreadC = "8199b283-4635-4e6a-acb0-be35e3af26cc"
)

var recountDay = time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)

func recountUsage(at time.Time, input, cached, output int64) UsageEvidenceVector {
	return UsageEvidenceVector{Model: "gpt-6-luna", EventAt: formatTelemetryTime(at), Input: input, CachedInput: cached, Output: output}
}

// recountRequest is one real request of a world. sides lists where Codex
// recorded it: L the executor's transcript, P the parent's projection, O
// telemetry and D a second delivery of the same completion.
type recountRequest struct {
	id, thread, model string
	input, output     int64
	sides             string
	at                time.Time
	// lag is how much later than telemetry the transcripts date the request.
	lag time.Duration
	// differs makes the two sides disagree outside the compared counts: their
	// cached input, the day telemetry is dated by its receipt, or the spelling
	// of the model. The two deliveries of a completion can disagree as well.
	differs string
}

func (r recountRequest) bucket() [2]int64 { return [2]int64{r.input, r.output} }

// vector is what a row of the request reports on one side, L, P, O or D.
func (r recountRequest) vector(side rune) UsageEvidenceVector {
	v := recountUsage(r.at.Add(r.lag), r.input, 0, r.output)
	v.Model = r.model
	switch side {
	case 'O', 'D':
		v.EventAt = formatTelemetryTime(r.at)
	}
	if side != 'O' && side != 'D' {
		return v
	}
	switch r.differs {
	case "cache":
		v.CachedInput = 7
	case "day":
		v.EventAt = formatTelemetryTime(r.at.AddDate(0, 0, 1))
	case "model":
		v.Model += "-2026-11-12"
	case "delivery":
		if side == 'D' {
			v.CachedInput = 9
		}
	}
	return v
}

// recountWorld stores rows the way the ledger does and applies only the
// decisions it is handed, so its totals do not come from the counted state of
// the code under test.
type recountWorld struct {
	t         *testing.T
	rng       *rand.Rand
	requests  []recountRequest
	legacy    map[string]bool
	now       time.Time
	stops     []codexRecountStop
	logs      map[string]codexRecountLog
	obs       map[string]codexRecountObservation
	projected map[[2]int64]bool
	tokens    map[string]int64 // booked rows, by log digest or observation key
	seen      map[string]int64 // real tokens of every request that arrived
	last      int64
	open      map[[2]int64]*codexRecountBucket
	trace     []string
	holds     map[string]codexHold // of the last review, by observation key
	unclear   map[string]bool      // whether that of a thread reported a missing request
	// What this order of events covers.
	reviewed                  bool
	linked, reversed, carried map[[2]int64]bool
}

func newRecountWorld(t *testing.T, rng *rand.Rand, requests []recountRequest, legacy map[string]bool) *recountWorld {
	return &recountWorld{t: t, rng: rng, requests: requests, legacy: legacy, now: recountDay.AddDate(0, 0, 3),
		logs: map[string]codexRecountLog{}, obs: map[string]codexRecountObservation{}, projected: map[[2]int64]bool{},
		tokens: map[string]int64{}, seen: map[string]int64{}, holds: map[string]codexHold{}, unclear: map[string]bool{},
		linked: map[[2]int64]bool{}, reversed: map[[2]int64]bool{}, carried: map[[2]int64]bool{}}
}

// clone copies the stored rows, so one state can be reviewed in several ways.
func (w *recountWorld) clone() *recountWorld {
	c := *w
	c.logs, c.obs, c.tokens = maps.Clone(w.logs), maps.Clone(w.obs), maps.Clone(w.tokens)
	c.holds, c.unclear = maps.Clone(w.holds), maps.Clone(w.unclear)
	c.open, c.trace = nil, slices.Clone(w.trace)
	return &c
}

// spell returns the thread in lower, upper or arbitrarily mixed case.
func (w *recountWorld) spell(thread string) string {
	mode := w.rng.Intn(4)
	return strings.Map(func(c rune) rune {
		if mode == 1 || mode == 2 && w.rng.Intn(2) == 0 {
			return unicode.ToUpper(c)
		}
		return c
	}, thread)
}

func (w *recountWorld) load() map[[2]int64]*codexRecountBucket {
	buckets := map[[2]int64]*codexRecountBucket{}
	at := func(v UsageEvidenceVector) *codexRecountBucket {
		k := [2]int64{v.Input, v.Output}
		if buckets[k] == nil {
			buckets[k] = &codexRecountBucket{projected: w.projected[k]}
		}
		return buckets[k]
	}
	for _, log := range w.logs {
		at(log.usage).logs = append(at(log.usage).logs, log)
	}
	for _, o := range w.obs {
		at(o.usage).observations = append(at(o.usage).observations, o)
	}
	return buckets
}

func (w *recountWorld) fail(format string, args ...any) {
	w.t.Helper()
	w.t.Fatalf("%s\nrequests %+v\nlegacy %v\nevents %v", fmt.Sprintf(format, args...), w.requests, w.legacy, w.trace)
}

func (w *recountWorld) log(r recountRequest, projection bool) {
	log := codexRecountLog{digest: "d" + r.id, usage: r.vector('L'), projected: projection}
	if !projection {
		log.thread = w.spell(r.thread)
	}
	w.seen[r.id] = r.input + r.output
	k := r.bucket()
	// Consecutive responses of one scan share a transaction and its bucket.
	if w.open == nil || w.rng.Intn(2) == 0 {
		w.open = w.load()
	}
	if w.open[k] == nil {
		w.open[k] = &codexRecountBucket{projected: w.projected[k]}
	}
	got := w.open[k].settleLog(log)
	if reloaded := w.load()[k]; reloaded != nil {
		if again := reloaded.settleLog(log); !reflect.DeepEqual(again, got) {
			w.fail("%s: %+v, but %+v from the stored rows", log.digest, got, again)
		}
	}
	w.projected[k] = w.projected[k] || projection
	stored, known := w.logs[log.digest]
	if !known {
		stored = log
	}
	if known && projection && !stored.projected {
		w.reversed[k] = true
	}
	stored.projected = stored.projected || projection
	if stored.thread == "" && !projection {
		stored.thread = log.thread
		w.linked[k] = known
	}
	stored.countedBy, stored.held = "", got.action == codexLogHold
	switch got.action {
	case codexLogRepresent:
		stored.countedBy = got.observation
		w.carried[k] = true
	case codexLogCount, codexLogTakeOver:
		w.tokens[log.digest] = r.input + r.output
	}
	w.logs[log.digest] = stored
	if got.action == codexLogTakeOver {
		o := w.obs[got.observation]
		if w.tokens[o.key] == 0 || !strings.EqualFold(o.thread, r.thread) || !equalTelemetryUsage(o.usage, log.usage) {
			w.fail("%s took over %+v", log.digest, o)
		}
		delete(w.tokens, o.key)
		o.state = codexObservationTakenOver
		w.obs[o.key] = o
	}
	w.release(got.released)
}

func (w *recountWorld) release(digests []string) {
	for _, digest := range digests {
		log := w.logs[digest]
		log.countedBy, log.held = "", false
		w.logs[digest] = log
		w.tokens[digest] = log.usage.Input + log.usage.Output
	}
}

func (w *recountWorld) observe(r recountRequest, again bool) {
	w.seen[r.id] = r.input + r.output
	o := codexRecountObservation{key: "o" + r.id, thread: w.spell(r.thread), source: "receiver", version: "0.180.0",
		usage: r.vector('O'), observed: r.at, received: w.now}
	if again {
		o.key, o.usage = "d2"+o.key, r.vector('D')
	}
	if _, known := w.obs[o.key]; !known {
		w.obs[o.key] = o
	}
}

func (w *recountWorld) ripen(id string) {
	for _, key := range []string{"o" + id, "d2o" + id} {
		if o, ok := w.obs[key]; ok {
			o.received = w.now.Add(-time.Hour)
			w.obs[key] = o
		}
	}
}

// recount reviews one thread in one transaction of at most limit changes and
// reports whether it wrote anything.
func (w *recountWorld) recount(thread string, limit int) bool {
	w.open = nil
	gates := map[string]codexThreadGate{}
	for _, id := range []string{recountThreadA, recountThreadB, recountThreadC} {
		gates[id] = codexThreadGate{inventory: w.now, published: true, legacy: w.legacy[id]}
	}
	plan := planCodexRecount(codexRecountInput{thread: w.spell(thread), now: w.now, settleAfter: 10 * time.Minute, gates: gates,
		buckets: slices.Collect(maps.Values(w.load())), stops: w.stops, rule: codexRecountRule})
	if len(plan.suspects)+len(plan.stops) != 0 {
		w.fail("suspects %+v stops %+v", plan.suspects, plan.stops)
	}
	batch := plan.batch(limit)
	if len(w.stops) > 0 && len(batch.released) != 0 {
		w.fail("released %v after a stop", batch.released)
	}
	for _, digest := range batch.released {
		if w.tokens[digest] != 0 {
			w.fail("%s is released though it holds tokens", digest)
		}
	}
	w.release(batch.released)
	for _, d := range batch.decisions {
		o := w.obs[d.observation]
		if d.action != codexObservationCount {
			o.settled = true
			w.obs[o.key] = o
			continue
		}
		if w.legacy[strings.ToLower(o.thread)] || len(w.stops) > 0 || w.tokens[o.key] != 0 || !strings.EqualFold(o.thread, thread) {
			w.fail("counted %+v", o)
		}
		o.state = codexObservationCounted
		w.obs[o.key], w.tokens[o.key] = o, o.usage.Input+o.usage.Output
	}
	for _, placed := range batch.placed {
		log := w.logs[placed.digest]
		if !log.held {
			w.fail("%s is placed though it is not held", placed.digest)
		}
		log.countedBy, log.held = placed.observation, false
		w.logs[placed.digest] = log
	}
	for _, d := range plan.decisions {
		w.holds[d.observation] = d.hold
	}
	w.unclear[thread] = plan.waits.bucket
	return len(batch.released)+len(batch.decisions)+len(batch.placed) != 0
}

// reconcile gives every row with tokens the request it was recorded for. It
// names a row that is of another thread, model, day or amount than its request,
// or the second one of a request. Nothing is excused.
func (w *recountWorld) reconcile() (held map[string]string, wrong string) {
	held = map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(w.tokens)) {
		id, thread, usage, sides := strings.TrimLeft(key, "d2o"), w.obs[key].thread, w.obs[key].usage, "OD"
		if log, ok := w.logs[key]; ok {
			id, thread, usage, sides = key[1:], log.thread, log.usage, "L"
		}
		i := slices.IndexFunc(w.requests, func(r recountRequest) bool { return r.id == id })
		r := w.requests[i]
		open := thread == "" && sides == "L" && strings.Contains(r.sides, "P")
		if held[id] != "" || w.tokens[key] != r.input+r.output || !open && !strings.EqualFold(thread, r.thread) ||
			!slices.ContainsFunc([]rune(sides), func(side rune) bool { return equalTelemetryUsage(r.vector(side), usage) }) {
			return held, key
		}
		held[id] = key
	}
	return held, ""
}

func (w *recountWorld) check() {
	if _, wrong := w.reconcile(); wrong != "" {
		w.fail("%s holds usage of no request of its own, or of one that is held already: %v", wrong, slices.Sorted(maps.Keys(w.tokens)))
	}
	var total int64
	for _, v := range w.tokens {
		total += v
	}
	if total < w.last {
		w.fail("total fell from %d to %d", w.last, total)
	}
	w.last = total
	carried := map[string]bool{}
	for digest, log := range w.logs {
		by := log.countedBy
		if log.paid() != (w.tokens[digest] != 0) || log.held && by != "" {
			w.fail("%s is stored as %+v", digest, log)
		}
		if by == "" {
			continue
		}
		if carried[by] || w.tokens[by] == 0 {
			w.fail("%s is counted by %s", digest, by)
		}
		carried[by] = true
	}
}

// recountEvidence is what the list of real requests alone says about a bucket.
type recountEvidence struct {
	// due is how many requests the rows of both sides prove.
	due int
	// even buckets show each thread's requests on one side only, or as many on
	// either side. Nothing is ever ambiguous at the end.
	even bool
	// uniform ones are also even because every request of a thread was recorded
	// on the same sides, not because different losses balance.
	uniform bool
}

func (w *recountWorld) evidence() map[[2]int64]recountEvidence {
	type side struct{ logs, instants, both, requests int }
	out, sides, unlinked := map[[2]int64]recountEvidence{}, map[[2]int64]map[string]*side{}, map[[2]int64]int{}
	ragged := map[[2]int64]bool{}
	for _, r := range w.requests {
		k := r.bucket()
		if sides[k] == nil {
			sides[k] = map[string]*side{}
		}
		if sides[k][r.thread] == nil {
			sides[k][r.thread] = &side{}
		}
		s := sides[k][r.thread]
		log, telemetry := strings.Contains(r.sides, "L"), strings.Contains(r.sides, "O") && !w.legacy[r.thread]
		s.requests++
		if log {
			s.logs++
		} else if strings.Contains(r.sides, "P") {
			unlinked[k]++
		}
		if telemetry {
			s.instants++
		}
		if log && telemetry {
			s.both++
		}
		ragged[k] = ragged[k] || r.differs == "delivery" && strings.Contains(r.sides, "D") || !log && !telemetry
	}
	for k, threads := range sides {
		e, surplus := recountEvidence{even: unlinked[k] == 0 && !ragged[k]}, 0
		e.uniform = e.even
		for _, s := range threads {
			e.due += s.logs
			surplus += max(0, s.instants-s.logs)
			e.even = e.even && (s.logs == 0 || s.instants == 0 || s.logs == s.instants)
			e.uniform = e.uniform && (s.logs == 0 || s.instants == 0 || s.both == s.requests)
		}
		e.due += max(surplus, unlinked[k])
		out[k] = e
	}
	return out
}

// The check of the worlds must itself see every kind of wrong row.
func TestCodexRecountWorldsNoticeWrongRows(t *testing.T) {
	request := func(id, thread, model string, hour int) recountRequest {
		return recountRequest{id: id, thread: thread, model: model, input: 100, output: 10, sides: "LO", at: recountDay.Add(time.Duration(hour) * time.Hour)}
	}
	requests := []recountRequest{request("p", recountThreadA, "gpt-6-luna", 1), request("q", recountThreadA, "gpt-6.2-sol", 2),
		request("r", recountThreadB, "gpt-6-luna", 3), request("s", recountThreadA, "gpt-6-luna", 4)}
	for _, tc := range []struct {
		name   string
		rows   []string
		change func(w *recountWorld)
		wrong  bool
	}{
		{"one row each", []string{"dp", "oq", "or", "ds"}, nil, false},
		{"both sides of one request", []string{"dp", "op"}, nil, true},
		{"two deliveries of one request", []string{"op", "d2op"}, nil, true},
		{"another thread", []string{"dp"}, func(w *recountWorld) { log := w.logs["dp"]; log.thread = recountThreadB; w.logs["dp"] = log }, true},
		{"another thread's telemetry", []string{"oq"}, func(w *recountWorld) { o := w.obs["oq"]; o.thread = recountThreadB; w.obs["oq"] = o }, true},
		{"another model", []string{"dp"}, func(w *recountWorld) { log := w.logs["dp"]; log.usage.Model = "gpt-6.2-sol"; w.logs["dp"] = log }, true},
		{"another day", []string{"op"}, func(w *recountWorld) {
			o := w.obs["op"]
			o.usage.EventAt = formatTelemetryTime(recountDay.AddDate(0, 0, 3))
			w.obs["op"] = o
		}, true},
		{"another amount", []string{"dp"}, func(w *recountWorld) { w.tokens["dp"]++ }, true},
		{"a response without executor that is no projection", []string{"dp"}, func(w *recountWorld) { log := w.logs["dp"]; log.thread = ""; w.logs["dp"] = log }, true},
		{"a projection without executor", []string{"dp"}, func(w *recountWorld) {
			log := w.logs["dp"]
			log.thread = ""
			w.logs["dp"], w.requests[0].sides = log, "PO"
		}, false},
		{"beside its telemetry", []string{"dp", "op"}, func(w *recountWorld) {
			log := w.logs["dp"]
			log.thread = ""
			w.logs["dp"], w.requests[0].sides = log, "PO"
		}, true},
	} {
		w := newRecountWorld(t, nil, slices.Clone(requests), nil)
		for _, r := range requests {
			w.logs["d"+r.id] = codexRecountLog{digest: "d" + r.id, thread: r.thread, usage: r.vector('L')}
			for _, key := range []string{"o" + r.id, "d2o" + r.id} {
				w.obs[key] = codexRecountObservation{key: key, thread: r.thread, usage: r.vector('O')}
			}
		}
		for _, key := range tc.rows {
			w.tokens[key] = 110
		}
		if tc.change != nil {
			tc.change(w)
		}
		if held, wrong := w.reconcile(); wrong != "" != tc.wrong || !tc.wrong && len(held) != len(tc.rows) {
			t.Errorf("%s: held %v, wrong %q", tc.name, held, wrong)
		}
	}
}

// settle reviews all threads until nothing is written.
func (w *recountWorld) settle(order []int, limit func() int) {
	threads := []string{recountThreadA, recountThreadB, recountThreadC}
	writes := 0
	for again := true; again; {
		again = false
		for _, i := range order {
			for w.recount(threads[i], limit()) {
				again = true
				w.check()
				// Every row changes at most three times: held, placed, booked.
				if writes++; writes > 3*(len(w.logs)+len(w.obs)) {
					w.fail("the reviews do not come to an end")
				}
			}
		}
	}
}

// recountShape is how the requests of a world lie to each other.
type recountShape struct {
	seed int64
	// counts is how many different numbers there are. With one, all requests
	// share a bucket.
	counts int64
	// models is how many models there are, and gap how far apart the requests
	// start: between a second and gap.
	models int
	gap    time.Duration
	// lag is how late transcripts can date a request. It can exceed the gap, so
	// that they lie closer to the telemetry of another request.
	lag time.Duration
}

var recountShapes = []recountShape{
	{20261225, 3, 3, 0, 50 * time.Second},
	{5, 1, 3, 0, 50 * time.Second},
	{7, 1, 1, 20 * time.Second, 50 * time.Second},
	{8, 1, 2, 20 * time.Second, 3 * time.Hour},
	{9, 1000, 3, 0, 50 * time.Second},
	{10, 1, 1, 40 * time.Hour, 30 * time.Hour},
}

func (shape recountShape) world(rng *rand.Rand, threads []string, count int) []recountRequest {
	models := []string{"gpt-6-luna", "gpt-6.2-sol", "gpt-6.2-astra"}
	// Half of the worlds record every request of a thread on the same sides.
	uniform, sides := rng.Intn(2) == 0, []string{"L", "O", "O", "LO", "LO", "LOD", "OD", "P", "PO", "LP", "LPO", "LPO", "LPO"}
	of := map[string]string{}
	for _, thread := range threads {
		of[thread] = []string{"L", "O", "LO", "LP", "LPO", "LPO"}[rng.Intn(6)]
	}
	var requests []recountRequest
	at := recountDay
	for i := range count {
		n := 1 + rng.Int63n(shape.counts)
		wait := 5*time.Minute + time.Duration(rng.Int63n(int64(2*time.Hour)))
		if shape.gap != 0 {
			wait = time.Second + time.Duration(rng.Int63n(int64(shape.gap)))
		}
		at = at.Add(wait)
		r := recountRequest{id: string(rune('p' + i)), thread: threads[rng.Intn(len(threads))], model: models[rng.Intn(shape.models)], input: 100 * n, output: 10 * n,
			at: at, lag: time.Duration(rng.Int63n(int64(shape.lag))), sides: sides[rng.Intn(len(sides))],
			differs: []string{"", "", "", "cache", "day", "model", "delivery"}[rng.Intn(7)]}
		if uniform {
			r.sides = of[r.thread]
		}
		requests = append(requests, r)
	}
	// Digests and keys say nothing about the order of requests.
	rng.Shuffle(len(requests), func(i, j int) { requests[i].id, requests[j].id = requests[j].id, requests[i].id })
	return requests
}

// After every step, whatever the evidence and its order, each row with tokens
// is of one real request of its thread and model, and no request has two.
// Nothing is withdrawn. What the evidence proves without telling which request
// it is stays visible; everything else is complete at the end.
func TestCodexRecountWorlds(t *testing.T) {
	threads := []string{recountThreadA, recountThreadB, recountThreadC}
	for _, shape := range recountShapes {
		t.Run(fmt.Sprint(shape.seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewSource(shape.seed))
			complete, short, covered := 0, 0, map[string]int{}
			for range 500 {
				legacy := map[string]bool{recountThreadB: rng.Intn(8) == 0, recountThreadC: rng.Intn(8) == 0}
				requests := shape.world(rng, threads[:1+rng.Intn(3)], 2+rng.Intn(5))
				stopping := rng.Intn(5) == 0
				for range 6 {
					w := newRecountWorld(t, rng, requests, legacy)
					var events []func()
					add := func(name string, act func()) {
						events = append(events, func() { w.trace = append(w.trace, name); act() })
					}
					for _, r := range requests {
						prompt := rng.Intn(2) == 0
						for _, side := range r.sides {
							for range 1 + rng.Intn(7)/6 {
								add(string(side)+r.id, func() {
									switch side {
									case 'L', 'P':
										w.log(r, side == 'P')
									default:
										w.observe(r, side == 'D')
										if prompt {
											w.ripen(r.id)
											w.reviewed = w.recount(r.thread, 1) || w.reviewed
										}
									}
								})
							}
						}
						add("ripe"+r.id, func() { w.ripen(r.id) })
					}
					for range rng.Intn(8) {
						thread := threads[rng.Intn(3)]
						add("recount "+thread[34:], func() { w.reviewed = w.recount(thread, 1+rng.Intn(3)) || w.reviewed })
					}
					if stopping {
						scope := []string{codexStopAll, "0.180.0"}[rng.Intn(2)]
						add("stop", func() { w.stops = []codexRecountStop{{scope: scope}} })
					}
					rng.Shuffle(len(events), func(i, j int) { events[i], events[j] = events[j], events[i] })
					for _, event := range events {
						event()
						w.check()
					}
					w.trace = append(w.trace, "settle")
					for _, r := range requests {
						w.ripen(r.id)
					}
					// The same stored rows, reviewed in any order of threads and
					// in transactions of any size, end with the same rows booked.
					small, large := w.clone(), w.clone()
					small.settle(rng.Perm(3), func() int { return 1 })
					large.settle(rng.Perm(3), func() int { return 256 })
					w.settle(rng.Perm(3), func() int { return 1 + rng.Intn(3) })
					if !maps.Equal(small.tokens, w.tokens) || !maps.Equal(large.tokens, w.tokens) {
						w.fail("batches of any size end with %v, of one with %v, of 256 with %v", w.tokens, small.tokens, large.tokens)
					}
					if stopping {
						continue
					}
					held, _ := w.reconcile()
					for k, e := range w.evidence() {
						rows, ambiguous, reported := w.outcome(k)
						if rows > e.due || e.even && rows != e.due {
							w.fail("bucket %v holds %d rows of %d", k, rows, e.due)
						}
						if ambiguous && rows == e.due || rows < e.due && !reported {
							w.fail("bucket %v holds %d rows of %d, rows held as ambiguous %v, reported %v", k, rows, e.due, ambiguous, reported)
						}
						if rows < e.due {
							short++
						}
						for _, r := range requests {
							if e.uniform && r.bucket() == k && !(w.legacy[r.thread] && !strings.Contains(r.sides, "L")) {
								if complete++; held[r.id] == "" {
									w.fail("request %s has no row: %v", r.id, held)
								}
							}
						}
					}
					for combination := range w.combinations() {
						covered[combination]++
					}
				}
			}
			t.Logf("%d requests held exactly once, %d buckets short, buckets %v", complete, short, covered)
			if complete < 1500 || shape.counts == 1 && short < 200 {
				t.Errorf("only %d requests had to be held exactly once, only %d buckets were ambiguous", complete, short)
			}
			for combination, least := range shape.combinations() {
				if covered[combination] < least {
					t.Errorf("only %d buckets: %s", covered[combination], combination)
				}
			}
		})
	}
}

// outcome counts the rows of a bucket. ambiguous tells that a row of it is held
// because a request is missing, reported that a thread with rows in it says so.
func (w *recountWorld) outcome(k [2]int64) (rows int, ambiguous, reported bool) {
	in := func(v UsageEvidenceVector) bool { return v.Input == k[0] && v.Output == k[1] }
	for key, log := range w.logs {
		if in(log.usage) {
			ambiguous = ambiguous || log.held
			reported = reported || w.unclear[strings.ToLower(log.thread)]
			if w.tokens[key] != 0 {
				rows++
			}
		}
	}
	for key, o := range w.obs {
		if in(o.usage) {
			ambiguous = ambiguous || w.tokens[key] == 0 && w.holds[key] == codexHoldAmbiguous
			reported = reported || w.unclear[strings.ToLower(o.thread)]
			if w.tokens[key] != 0 {
				rows++
			}
		}
	}
	return rows, ambiguous, reported
}

// combinations names what each bucket with several requests went through.
func (w *recountWorld) combinations() map[string]bool {
	out := map[string]bool{}
	for k := range w.evidence() {
		var requests []recountRequest
		threads, models := map[string]bool{}, map[string]bool{}
		for _, r := range w.requests {
			if r.bucket() == k {
				requests = append(requests, r)
				threads[r.thread], models[r.model] = true, true
			}
		}
		link, review := "never linked", "reviewed at the end"
		if w.linked[k] {
			link = "projection first"
		} else if w.reversed[k] {
			link = "execution first"
		}
		if w.reviewed {
			review = "reviewed between"
		}
		if len(threads) > 1 && len(models) > 1 {
			out["threads and models, "+link+", "+review] = true
		}
		if len(requests) > 1 && w.carried[k] {
			out["telemetry counted first"] = true
		}
		both := func(r recountRequest) bool { return strings.Contains(r.sides, "L") && strings.Contains(r.sides, "O") }
		for _, a := range requests {
			for _, b := range requests {
				if a.id == b.id || a.thread != b.thread || !both(a) {
					continue
				}
				// b was lost on one side, or its other side is there as well.
				loss := map[bool]string{true: "complete", false: "one side lost"}[both(b)]
				apart, logged := b.at.Sub(a.at).Abs(), a.at.Add(a.lag)
				if a.model == b.model && apart < time.Minute {
					out["near, same model, "+loss] = true
				}
				if a.model == b.model && apart > a.lag && a.differs == "model" && apart > 30*time.Minute {
					out["far, spelled as the transcript, "+loss] = true
				}
				if b.at.Sub(logged).Abs() < a.lag {
					out["transcript closer to the other request, "+loss] = true
				}
			}
		}
	}
	return out
}

// combinations is how many buckets of each kind a shape has to produce.
func (shape recountShape) combinations() map[string]int {
	out := map[string]int{}
	if shape.counts > 1 {
		return out
	}
	if out["telemetry counted first"] = 200; shape.models > 1 {
		for _, link := range []string{"never linked", "projection first", "execution first"} {
			for _, review := range []string{"reviewed between", "reviewed at the end"} {
				out["threads and models, "+link+", "+review] = 25
			}
		}
	}
	for _, loss := range []string{"complete", "one side lost"} {
		switch {
		case shape.gap == 0:
			out["far, spelled as the transcript, "+loss] = 40
		case shape.gap < time.Minute:
			out["near, same model, "+loss] = 200
			out["transcript closer to the other request, "+loss] = 200
		default:
			out["far, spelled as the transcript, "+loss] = 40
			out["transcript closer to the other request, "+loss] = 40
		}
	}
	return out
}

func recountObservation(key, thread string, at time.Time, cached int64, state codexObservationState) codexRecountObservation {
	return codexRecountObservation{key: key, thread: thread, source: "receiver", version: "0.180.0",
		usage: recountUsage(at, 100, cached, 10), observed: at, received: at, state: state}
}

func recountLog(digest, thread string, at time.Time, cached int64) codexRecountLog {
	return codexRecountLog{digest: digest, thread: thread, usage: recountUsage(at, 100, cached, 10)}
}

// One scan can publish several equal requests while one counted observation is
// stored. The first takes it over; the takeover is written only at the end of
// the transaction, so the others must not see the observation as available.
func TestCodexRecountReservedObservation(t *testing.T) {
	counted, taken := codexObservationCounted, codexObservationTakenOver
	at := recountDay.Add(time.Hour)
	o1, o2 := recountObservation("o1", recountThreadA, at, 0, counted), recountObservation("o2", recountThreadA, at.Add(time.Hour), 0, counted)
	equal, cached := func(d string) codexRecountLog { return recountLog(d, recountThreadA, at, 0) }, func(d string) codexRecountLog { return recountLog(d, recountThreadA, at, 20) }
	nextDay := func(d string) codexRecountLog { return recountLog(d, recountThreadA, at.AddDate(0, 0, 1), 0) }
	count, hold := codexLogDecision{}, codexLogDecision{action: codexLogHold}
	takeover := func(o string, released ...string) codexLogDecision {
		return codexLogDecision{codexLogTakeOver, o, released}
	}
	represent := func(o string) codexLogDecision {
		return codexLogDecision{action: codexLogRepresent, observation: o}
	}
	for _, tc := range []struct {
		name         string
		observations []codexRecountObservation
		logs         []codexRecountLog
		want         []codexLogDecision
		booked       int
	}{
		{"both equal", []codexRecountObservation{o1}, []codexRecountLog{equal("d1"), equal("d2")}, []codexLogDecision{takeover("o1"), count}, 2},
		{"second differs in cache", []codexRecountObservation{o1}, []codexRecountLog{equal("d1"), cached("d2")}, []codexLogDecision{takeover("o1"), count}, 2},
		{"second is a day later", []codexRecountObservation{o1}, []codexRecountLog{equal("d1"), nextDay("d2")}, []codexLogDecision{takeover("o1"), count}, 2},
		{"the second is equal and frees the first", []codexRecountObservation{o1}, []codexRecountLog{cached("d1"), equal("d2")}, []codexLogDecision{represent("o1"), takeover("o1", "d1")}, 2},
		{"neither is equal", []codexRecountObservation{o1}, []codexRecountLog{cached("d1"), nextDay("d2")}, []codexLogDecision{represent("o1"), hold}, 1},
		{"until a third is", []codexRecountObservation{o1}, []codexRecountLog{cached("d1"), nextDay("d2"), equal("d3")}, []codexLogDecision{represent("o1"), hold, takeover("o1", "d1", "d2")}, 3},
		// The third request is missing, but o1 and o2 can be any two of them.
		{"two observations", []codexRecountObservation{o2, o1}, []codexRecountLog{equal("d1"), equal("d2"), equal("d3")}, []codexLogDecision{represent("o1"), represent("o2"), hold}, 2},
		{"same response again", []codexRecountObservation{o1}, []codexRecountLog{cached("d1"), cached("d1"), nextDay("d2"), nextDay("d2"), equal("d3"), equal("d3"), nextDay("d2")},
			[]codexLogDecision{represent("o1"), represent("o1"), hold, hold, takeover("o1", "d1", "d2"), count, count}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// kept uses one bucket for the scan. The other rebuilds it before
			// each response from stored rows plus the reservations so far.
			kept := &codexRecountBucket{observations: slices.Clone(tc.observations)}
			rows, logs := slices.Clone(tc.observations), []codexRecountLog(nil)
			for i, log := range tc.logs {
				got := kept.settleLog(log)
				if fmt.Sprint(got) != fmt.Sprint(tc.want[i]) {
					t.Fatalf("response %d: %+v, want %+v", i, got, tc.want[i])
				}
				for _, o := range kept.observations {
					if got.action == codexLogTakeOver && o.key == got.observation && o.state != taken {
						t.Fatalf("response %d is not reserved: %+v", i, o)
					}
				}
				reloaded := &codexRecountBucket{observations: slices.Clone(rows), logs: slices.Clone(logs)}
				if again := reloaded.settleLog(log); !reflect.DeepEqual(again, got) {
					t.Fatalf("response %d after a reload: %+v, want %+v", i, again, got)
				}
				for _, digest := range got.released {
					row := &logs[slices.IndexFunc(logs, func(old codexRecountLog) bool { return old.digest == digest })]
					row.countedBy, row.held = "", false
				}
				if got.action == codexLogTakeOver {
					rows[slices.IndexFunc(rows, func(o codexRecountObservation) bool { return o.key == got.observation })].state = taken
				}
				if slices.ContainsFunc(logs, func(old codexRecountLog) bool { return old.digest == log.digest }) {
					continue
				}
				if log.held = got.action == codexLogHold; got.action == codexLogRepresent {
					log.countedBy = got.observation
				}
				logs = append(logs, log)
			}
			booked := 0
			for _, log := range logs {
				if log.paid() {
					booked++
				}
				if i := slices.IndexFunc(rows, func(o codexRecountObservation) bool { return o.key == log.countedBy }); i >= 0 && rows[i].state != counted {
					t.Errorf("%s is counted by %+v", log.digest, rows[i])
				}
			}
			for _, o := range rows {
				if o.state == counted {
					booked++
				}
			}
			if booked != tc.booked {
				t.Errorf("booked %d requests, want %d", booked, tc.booked)
			}
		})
	}
}

func TestCodexRecountLogDecisions(t *testing.T) {
	at := recountDay.Add(time.Hour)
	counted := func(key, thread string, hour int, cached int64) codexRecountObservation {
		return recountObservation(key, thread, at.Add(time.Duration(hour)*time.Hour), cached, codexObservationCounted)
	}
	projection := func(digest string) codexRecountLog {
		return codexRecountLog{digest: digest, usage: recountUsage(at, 100, 0, 10), projected: true}
	}
	settle := func(t *testing.T, b *codexRecountBucket, log codexRecountLog, action codexLogAction, observation string, released ...string) {
		t.Helper()
		got := b.settleLog(log)
		if got.action != action || got.observation != observation || !slices.Equal(got.released, released) {
			t.Fatalf("%s: %+v, want %v %q %v", log.digest, got, action, observation, released)
		}
	}
	t.Run("each column decides a takeover", func(t *testing.T) {
		for name, change := range map[string]func(*UsageEvidenceVector){
			"cached input": func(v *UsageEvidenceVector) { v.CachedInput++ },
			"cache write":  func(v *UsageEvidenceVector) { v.Write++ },
			"model":        func(v *UsageEvidenceVector) { v.Model = "gpt-6.2-sol" },
			"UTC day":      func(v *UsageEvidenceVector) { v.EventAt = formatTelemetryTime(at.AddDate(0, 0, 1)) },
		} {
			log := recountLog("d", recountThreadA, at, 0)
			change(&log.usage)
			b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
			if got := b.settleLog(log); got.action != codexLogRepresent || got.observation != "o" {
				t.Errorf("%s: %+v", name, got)
			}
		}
	})
	t.Run("of two observations none is taken over", func(t *testing.T) {
		// Whichever is equal or closer, the other one could be the request.
		for _, cached := range []int64{0, 5} {
			b := &codexRecountBucket{observations: []codexRecountObservation{counted("o2", recountThreadA, 1, 0), counted("o3", recountThreadA, 0, cached)}}
			settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogRepresent, "o2")
		}
	})
	t.Run("nor one whose response would lose its place", func(t *testing.T) {
		// x stands under o1 and may be what o9 counted.
		b := &codexRecountBucket{projected: true, logs: []codexRecountLog{{digest: "x", thread: recountThreadC, usage: recountUsage(at, 100, 0, 10), countedBy: "o1"}},
			observations: []codexRecountObservation{counted("o1", recountThreadA, 0, 0), counted("o9", recountThreadC, 0, 0)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogRepresent, "o9")
		if b.logs[0].countedBy != "o1" || b.observations[0].state != codexObservationCounted {
			t.Errorf("%+v", b)
		}
	})
	t.Run("another thread's observation stands in only for a complete bucket", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, logs: []codexRecountLog{{digest: "x", thread: recountThreadA, usage: recountUsage(at, 100, 0, 10), countedBy: "o1"}},
			observations: []codexRecountObservation{counted("o1", recountThreadA, 0, 5), counted("o2", recountThreadB, 0, 0)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogHold, "")
	})
	t.Run("a link that shows a missing request gives up the place", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o1", recountThreadA, 0, 5), counted("o2", recountThreadB, 0, 0)}}
		settle(t, b, projection("p"), codexLogRepresent, "o1")
		settle(t, b, projection("q"), codexLogRepresent, "o2")
		settle(t, b, recountLog("p", recountThreadA, at, 0), codexLogRepresent, "o1")
		// Both reviews were of A: three requests, two rows, and nothing says
		// which of p and q is the one that o1 counted.
		settle(t, b, recountLog("q", recountThreadA, at, 0), codexLogHold, "")
	})
	t.Run("a missing request is reported when every row has a place", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o1", recountThreadA, 0, 5), counted("o2", recountThreadB, 0, 0)}}
		settle(t, b, projection("p"), codexLogRepresent, "o1")
		settle(t, b, projection("q"), codexLogRepresent, "o2")
		settle(t, b, recountLog("q", recountThreadA, at, 0), codexLogRepresent, "o2")
		settle(t, b, recountLog("p", recountThreadA, at, 0), codexLogRepresent, "o1")
		if plan := planCodexRecount(recountPlan(recountThreadA, at.AddDate(0, 0, 1), b)); !plan.waits.bucket {
			t.Errorf("%+v", plan)
		}
	})
	t.Run("while that one is in use another represents", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, logs: []codexRecountLog{{digest: "x", thread: recountThreadC, usage: recountUsage(at, 100, 0, 10), countedBy: "o9"}},
			observations: []codexRecountObservation{counted("o1", recountThreadC, 0, 0), counted("o3", recountThreadA, 7, 0), counted("o2", recountThreadA, 5, 0), counted("o9", recountThreadA, 0, 0)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogRepresent, "o2")
	})
	t.Run("the same thread precedes another", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, observations: []codexRecountObservation{counted("o1", recountThreadB, 0, 0), counted("o2", recountThreadA, 1, 5)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogRepresent, "o2")
		settle(t, b, projection("p"), codexLogRepresent, "o1")
	})
	t.Run("another thread is never taken over", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, observations: []codexRecountObservation{counted("o1", recountThreadB, 0, 0), counted("o2", recountThreadB, 1, 0)},
			logs: []codexRecountLog{projection("p1"), projection("p2")}}
		// Both projections were booked by an earlier version beside the
		// telemetry of their executors.
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogRepresent, "o1")
	})
	t.Run("a projection is never a takeover", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
		log := recountLog("d", recountThreadA, at, 0)
		log.projected = true
		settle(t, b, log, codexLogRepresent, "o")
	})
	t.Run("a source of another publication is never a takeover", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
		log := recountLog("d", recountThreadA, at, 0)
		log.foreign = true
		settle(t, b, log, codexLogRepresent, "o")
	})
	t.Run("threads are separate until a projection appears", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadB, 0, 0)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogCount, "")
		settle(t, b, projection("p"), codexLogRepresent, "o")
	})
	t.Run("linking a projection releases represented responses in order", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o1", recountThreadA, 0, 0), counted("o2", recountThreadA, 1, 0)}}
		settle(t, b, projection("p2"), codexLogRepresent, "o1")
		settle(t, b, projection("p1"), codexLogRepresent, "o2")
		// Executed elsewhere, so both observations are other requests.
		settle(t, b, recountLog("p2", recountThreadB, at, 0), codexLogCount, "", "p2")
		settle(t, b, recountLog("p1", recountThreadB, at, 0), codexLogCount, "", "p1")
		settle(t, b, recountLog("p1", recountThreadB, at, 0), codexLogCount, "")
	})
	t.Run("a projection executed by the counted thread releases nothing", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
		settle(t, b, projection("p"), codexLogRepresent, "o")
		settle(t, b, recountLog("p", recountThreadA, at, 0), codexLogRepresent, "o")
	})
	t.Run("a projection does not unlink a known execution", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{recountObservation("o", recountThreadA, at, 0, codexObservationWaiting)}}
		settle(t, b, recountLog("d", recountThreadA, at, 0), codexLogCount, "")
		settle(t, b, projection("d"), codexLogCount, "")
		if got := b.tally(recountThreadA, true); got.settleObservation(&b.observations[0]).action != codexObservationCovered {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the response just linked can be released", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
		settle(t, b, projection("p"), codexLogRepresent, "o")
		settle(t, b, recountLog("p", recountThreadB, at, 0), codexLogCount, "", "p")
	})
	t.Run("a thread that is not a UUID stays outside", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, observations: []codexRecountObservation{counted("o", recountThreadA, 0, 0)}}
		settle(t, b, recountLog("d", "archive grouping", at, 0), codexLogCount, "")
		if len(b.logs) != 0 {
			t.Errorf("logs %+v", b.logs)
		}
	})
	t.Run("a response without counts stays outside", func(t *testing.T) {
		o := counted("o", recountThreadA, 0, 0)
		o.usage.Input, o.usage.Output = 0, 0
		b := &codexRecountBucket{observations: []codexRecountObservation{o}}
		log := recountLog("d", recountThreadA, at, 0)
		log.usage.Input, log.usage.Output = 0, 0
		settle(t, b, log, codexLogCount, "")
	})
}

func recountPlan(thread string, now time.Time, buckets ...*codexRecountBucket) codexRecountInput {
	return codexRecountInput{thread: thread, now: now, settleAfter: 10 * time.Minute, buckets: buckets, rule: codexRecountRule,
		gates:    map[string]codexThreadGate{thread: {inventory: now, published: true}},
		coverage: []TelemetryCoverageInterval{{Kind: "listening", StartedAt: formatTelemetryTime(recountDay)}}}
}

func TestCodexRecountObservationDecisions(t *testing.T) {
	at := recountDay.Add(time.Hour)
	now := at.AddDate(0, 0, 1)
	o := func(key, thread string, hour int, state codexObservationState) codexRecountObservation {
		return recountObservation(key, thread, at.Add(time.Duration(hour)*time.Hour), 0, state)
	}
	const waiting, counted = codexObservationWaiting, codexObservationCounted
	projection := codexRecountLog{digest: "p", usage: recountUsage(at, 100, 0, 10), projected: true}
	imported := o("o0", recountThreadA, 0, waiting)
	imported.source = "import"
	other := o("o2", recountThreadA, 2, waiting)
	other.usage.Model = "gpt-6.2-sol"
	for _, tc := range []struct {
		name   string
		bucket codexRecountBucket
		want   []codexObservationDecision
	}{
		{"only telemetry", codexRecountBucket{observations: []codexRecountObservation{o("o2", recountThreadA, 1, waiting), o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCount, ""}, {"o2", codexObservationCount, ""}}},
		{"a transcript for each", codexRecountBucket{logs: []codexRecountLog{recountLog("d1", recountThreadA, at, 0), recountLog("d2", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting), o("o2", recountThreadA, 9, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCovered, ""}, {"o2", codexObservationCovered, ""}}},
		{"either can be the transcript", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o2", recountThreadA, 1, waiting), o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldAmbiguous}, {"o2", codexObservationKeep, codexHoldAmbiguous}}},
		{"another thread's rows are not compared", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadB, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting), o("o2", recountThreadB, 1, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCount, ""}}},
		{"time does not tell", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at.Add(2*time.Hour), 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting), o("o2", recountThreadA, 2, waiting), o("o3", recountThreadA, 20, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldAmbiguous}, {"o2", codexObservationKeep, codexHoldAmbiguous}, {"o3", codexObservationKeep, codexHoldAmbiguous}}},
		{"nor does the model", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting), other}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldAmbiguous}, {"o2", codexObservationKeep, codexHoldAmbiguous}}},
		{"a transcript can be another request than the observation it took over", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at.Add(2*time.Hour), 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, codexObservationTakenOver), o("o2", recountThreadA, 2, waiting)}},
			[]codexObservationDecision{{"o2", codexObservationKeep, codexHoldAmbiguous}}},
		{"another delivery of a counted request is not the missing one", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadB, at, 0)},
			observations: []codexRecountObservation{o("o9", recountThreadA, 0, counted), o("o1", recountThreadA, 0, waiting), o("o2", recountThreadA, 4, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCovered, ""}, {"o2", codexObservationCount, ""}}},
		{"a projection holds it", codexRecountBucket{projected: true, logs: []codexRecountLog{projection},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldGuardian}}},
		{"a projection does not hold what the thread covers", codexRecountBucket{projected: true,
			logs:         []codexRecountLog{projection, recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCovered, ""}}},
		{"an observation that stands for a response covers no other", codexRecountBucket{projected: true,
			logs:         []codexRecountLog{projection, {digest: "d", thread: recountThreadA, usage: recountUsage(at, 100, 0, 10), countedBy: "o1"}},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, counted), o("o2", recountThreadA, 1, waiting)}},
			[]codexObservationDecision{{"o2", codexObservationKeep, codexHoldGuardian}}},
		{"an earlier double count absorbs it", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, counted), o("o2", recountThreadA, 1, waiting)}},
			[]codexObservationDecision{{"o2", codexObservationCovered, ""}}},
		{"a transcript that stands under another thread still accounts for its own", codexRecountBucket{projected: true,
			logs:         []codexRecountLog{projection, {digest: "d", thread: recountThreadA, usage: recountUsage(at, 100, 0, 10), countedBy: "ob"}},
			observations: []codexRecountObservation{o("ob", recountThreadB, 0, counted), o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCovered, ""}}},
		{"a held observation proves nothing", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{imported, o("o1", recountThreadA, 1, waiting)}},
			[]codexObservationDecision{{"o0", codexObservationKeep, codexHoldNever}, {"o1", codexObservationCovered, ""}}},
		{"beside an earlier double count one of two", codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadA, at, 0)},
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, counted), o("o2", recountThreadA, 1, waiting), o("o3", recountThreadA, 2, waiting)}},
			[]codexObservationDecision{{"o2", codexObservationKeep, codexHoldAmbiguous}, {"o3", codexObservationKeep, codexHoldAmbiguous}}},
		{"an earlier double count leaves one place for two", codexRecountBucket{projected: true, logs: []codexRecountLog{recountLog("d", recountThreadC, at, 0)},
			observations: []codexRecountObservation{o("o0", recountThreadC, 0, counted), o("o1", recountThreadA, 1, waiting), o("o2", recountThreadA, 2, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldAmbiguous}, {"o2", codexObservationKeep, codexHoldAmbiguous}}},
		{"two deliveries agree", codexRecountBucket{observations: []codexRecountObservation{o("o2", recountThreadA, 0, waiting), o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCount, ""}, {"o2", codexObservationCovered, ""}}},
		{"two deliveries disagree", codexRecountBucket{observations: []codexRecountObservation{o("o1", recountThreadA, 0, waiting), recountObservation("o2", recountThreadA, at, 9, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationKeep, codexHoldAmbiguous}, {"o2", codexObservationKeep, codexHoldAmbiguous}}},
		{"another delivery of one that was taken over", codexRecountBucket{logs: []codexRecountLog{recountLog("d1", recountThreadB, at, 0)},
			observations: []codexRecountObservation{o("o2", recountThreadA, 0, codexObservationTakenOver), o("o1", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o1", codexObservationCovered, ""}}},
		{"one instant is one request", codexRecountBucket{
			observations: []codexRecountObservation{o("o1", recountThreadA, 0, counted), o("o2", recountThreadA, 0, waiting)}},
			[]codexObservationDecision{{"o2", codexObservationCovered, ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := planCodexRecount(recountPlan(recountThreadA, now, &tc.bucket)); !slices.Equal(got.decisions, tc.want) || len(got.suspects) != 0 {
				t.Errorf("%+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("an unprojected bucket counts one thread only", func(t *testing.T) {
		b := codexRecountBucket{logs: []codexRecountLog{recountLog("d", recountThreadB, at, 0)},
			observations: []codexRecountObservation{o("oa", recountThreadA, 0, waiting), o("ob1", recountThreadB, 0, counted), o("ob2", recountThreadB, 1, waiting)}}
		if got := b.tally(recountThreadA, true); got.due != 1 || got.counted != 0 {
			t.Errorf("tally %+v", got)
		}
	})
	t.Run("counted rows without an observed time stay distinct", func(t *testing.T) {
		one, two := o("o1", recountThreadA, 0, counted), o("o2", recountThreadA, 0, counted)
		one.observed, two.observed = time.Time{}, time.Time{}
		b := codexRecountBucket{observations: []codexRecountObservation{one, two}}
		if got := b.tally(recountThreadA, false); got.due != 2 || got.counted != 2 {
			t.Errorf("tally %+v", got)
		}
	})
	t.Run("a thread that is not a UUID is not reviewed", func(t *testing.T) {
		in := recountPlan("background", now, &codexRecountBucket{observations: []codexRecountObservation{o("o1", "background", 0, waiting)}})
		in.gates[""] = in.gates["background"]
		if got := planCodexRecount(in); len(got.decisions) != 0 {
			t.Errorf("%+v", got)
		}
	})
}

// The totals of a shared bucket can balance while one thread is charged for
// another. Each case checks which rows are written, in either order of review.
func TestCodexRecountBooksTheThreadThatIsShort(t *testing.T) {
	at := recountDay.Add(time.Hour)
	now := at.AddDate(0, 0, 2)
	observe := func(key, thread string, hour int, model string, state codexObservationState) codexRecountObservation {
		o := recountObservation(key, thread, at.Add(time.Duration(hour)*time.Hour), 0, state)
		o.usage.Model = model
		return o
	}
	carried := func(digest, thread string, hour int, by string) codexRecountLog {
		log := recountLog(digest, thread, at.Add(time.Duration(hour)*time.Hour), 0)
		log.countedBy = by
		return log
	}
	const waiting, counted = codexObservationWaiting, codexObservationCounted
	for _, tc := range []struct {
		name     string
		bucket   codexRecountBucket
		counted  []string
		released []string
	}{
		{"A is covered by its transcript, B is missing", codexRecountBucket{
			logs: []codexRecountLog{carried("a", recountThreadA, 0, ""), carried("review", recountThreadC, 0, "")},
			observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6.2-sol", waiting),
				observe("ob", recountThreadB, 30, "gpt-6-luna", waiting)}}, []string{"ob"}, nil},
		{"A already holds one row for each request", codexRecountBucket{
			logs: []codexRecountLog{carried("a", recountThreadA, 0, ""), carried("open", "", 0, "oa1"), carried("review", recountThreadC, 0, "")},
			observations: []codexRecountObservation{observe("oa1", recountThreadA, 0, "gpt-6.2-sol", counted), observe("oa2", recountThreadA, 5, "gpt-6.2-sol", waiting),
				observe("ob1", recountThreadB, 30, "gpt-6-luna", waiting), observe("ob2", recountThreadB, 31, "gpt-6-luna", waiting)}}, []string{"ob1", "ob2"}, nil},
		{"a transcript counted by another thread is booked itself", codexRecountBucket{
			logs:         []codexRecountLog{carried("a", recountThreadA, 0, "ob1"), carried("review", recountThreadB, 0, "")},
			observations: []codexRecountObservation{observe("ob1", recountThreadB, 0, "gpt-6-luna", counted), observe("ob2", recountThreadB, 5, "gpt-6-luna", waiting)}},
			nil, []string{"a"}},
		{"an open projection is not what telemetry lacks", codexRecountBucket{
			logs:         []codexRecountLog{carried("open", "", 0, "ob1")},
			observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", waiting), observe("ob1", recountThreadB, 0, "gpt-6-luna", counted)}},
			[]string{"oa"}, nil},
	} {
		for _, order := range [][]string{{recountThreadA, recountThreadB}, {recountThreadB, recountThreadA}} {
			b := codexRecountBucket{projected: true, logs: slices.Clone(tc.bucket.logs), observations: slices.Clone(tc.bucket.observations)}
			var rows, released []string
			for _, thread := range order {
				in := recountPlan(thread, now, &b)
				gate := in.gates[thread]
				in.gates[recountThreadA], in.gates[recountThreadB] = gate, gate
				plan := planCodexRecount(in)
				released = append(released, plan.released...)
				for _, d := range plan.decisions {
					if d.action == codexObservationCount {
						rows = append(rows, d.observation)
					}
				}
			}
			slices.Sort(rows)
			if got := b.tally("", true); !slices.Equal(rows, tc.counted) || !slices.Equal(released, tc.released) || got.counted != got.due {
				t.Errorf("%s, %s first: counted %v released %v of %d/%d, want %v %v", tc.name, order[0][34:], rows, released, got.counted, got.due, tc.counted, tc.released)
			}
		}
	}

	// Rows of a thread that is not compared are never touched.
	apart := &codexRecountBucket{logs: []codexRecountLog{carried("b", recountThreadB, 0, "unloaded")},
		observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", waiting)}}
	if plan := planCodexRecount(recountPlan(recountThreadA, now, apart)); len(plan.released) != 0 || plan.decisions[0].action != codexObservationCount {
		t.Errorf("another thread's row: %+v", plan)
	}

	settle := func(name string, b *codexRecountBucket, log codexRecountLog, action codexLogAction, observation string, released ...string) {
		t.Helper()
		if got := b.settleLog(log); got.action != action || got.observation != observation || !slices.Equal(got.released, released) {
			t.Errorf("%s: %+v, want %v %q %v", name, got, action, observation, released)
		}
	}
	settle("a new transcript belongs to its own telemetry, not to a projection it stood for",
		&codexRecountBucket{projected: true, logs: []codexRecountLog{carried("open", "", 0, "oa")}, observations: []codexRecountObservation{observe("oa", recountThreadA, 3, "gpt-6-luna", counted)}},
		carried("a", recountThreadA, 0, ""), codexLogTakeOver, "oa", "open")
	for _, hour := range []int{1, 5, 9} {
		settle("any equal transcript replaces the only observation, whatever its time", &codexRecountBucket{
			logs: []codexRecountLog{carried("other", recountThreadA, 5, "oa")}, observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", counted)}},
			carried("own", recountThreadA, hour, ""), codexLogTakeOver, "oa", "other")
	}
	two := func(first, second codexRecountLog) *codexRecountBucket {
		return &codexRecountBucket{projected: codexThreadKey(first.thread) == "", logs: []codexRecountLog{first, second},
			observations: []codexRecountObservation{observe("o1", recountThreadA, 0, "gpt-6-luna", counted), observe("o2", recountThreadA, 3, "gpt-6-luna", counted)}}
	}
	settle("three transcripts and two observations do not say which is missing",
		two(carried("d1", recountThreadA, 0, "o1"), carried("d2", recountThreadA, 3, "o2")), carried("d3", recountThreadA, 9, ""), codexLogHold, "")
	settle("nor with a projection among them",
		two(carried("open", "", 9, "o1"), carried("d2", recountThreadA, 3, "o2")), carried("d1", recountThreadA, 0, ""), codexLogHold, "")
	// p1 and p2 are requests of A, which has the telemetry of one. Booking both
	// transcripts is right whichever it was.
	settle("a link books both responses in place of one observation", &codexRecountBucket{projected: true,
		logs:         []codexRecountLog{carried("p1", "", 0, "oc"), carried("p2", recountThreadA, 5, "o1")},
		observations: []codexRecountObservation{observe("oc", recountThreadC, 0, "gpt-6-luna", counted), observe("o1", recountThreadA, 0, "gpt-6-luna", counted)}},
		carried("p1", recountThreadA, 0, ""), codexLogTakeOver, "o1", "p2")
	// The response of A is counted by its own telemetry and stays so, though
	// its digest comes first.
	settle("a release leaves a thread that lacks nothing", &codexRecountBucket{projected: true,
		logs:         []codexRecountLog{carried("a", recountThreadA, 0, "oa"), carried("p", "", 0, "ob")},
		observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", counted), observe("ob", recountThreadB, 0, "gpt-6-luna", counted)}},
		carried("p", recountThreadC, 0, ""), codexLogCount, "", "p")
	// q was counted beside its telemetry earlier. One place is left for two
	// responses that both have no row.
	settle("an earlier double count leaves one place for two responses", &codexRecountBucket{projected: true,
		logs:         []codexRecountLog{carried("p2", "", 5, "ob2"), carried("p1", recountThreadA, 0, "ob1"), carried("q", "", 9, "")},
		observations: []codexRecountObservation{observe("ob1", recountThreadB, 0, "gpt-6-luna", counted), observe("ob2", recountThreadB, 5, "gpt-6-luna", counted)}},
		carried("p2", recountThreadA, 5, ""), codexLogHold, "")
	// Until now two responses of B shared the one place that a double count in
	// C left. The next request of A makes room for both and completes the
	// bucket, so that any observation can stand for it.
	crowded := func() *codexRecountBucket {
		x1, x2 := carried("x1", recountThreadB, 0, ""), carried("x2", recountThreadB, 1, "")
		x1.held, x2.held = true, true
		return &codexRecountBucket{projected: true, logs: []codexRecountLog{carried("c", recountThreadC, 0, ""), x1, x2, carried("d0", recountThreadA, 0, "oa")},
			observations: []codexRecountObservation{observe("oc", recountThreadC, 0, "gpt-6-luna", counted), observe("oa", recountThreadA, 0, "gpt-6-luna", counted)}}
	}
	settle("the released rows count before a place is sought", crowded(), carried("d1", recountThreadA, 48, ""), codexLogRepresent, "oc", "x1", "x2")
	x := carried("x", recountThreadB, 0, "")
	x.held = true
	settle("a takeover keeps what was released before it", &codexRecountBucket{projected: true, logs: []codexRecountLog{carried("open", "", 0, ""), x},
		observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", counted)}},
		carried("d1", recountThreadA, 0, ""), codexLogTakeOver, "oa", "x")
	// A holds d1 twice, so d2 is not what the bucket lacks.
	settle("nor is a thread booked that holds enough", &codexRecountBucket{projected: true,
		logs: []codexRecountLog{carried("d1", recountThreadA, 0, ""), carried("d2", recountThreadA, 5, "oc1"), carried("d9", recountThreadB, 9, "oc2")},
		observations: []codexRecountObservation{observe("oa", recountThreadA, 0, "gpt-6-luna", counted),
			observe("oc1", recountThreadC, 0, "gpt-6-luna", counted), observe("oc2", recountThreadC, 5, "gpt-6-luna", counted)}},
		carried("d1", recountThreadA, 0, ""), codexLogCount, "", "d9")
	settle("telemetry that is still waiting releases nothing", &codexRecountBucket{projected: true,
		logs: []codexRecountLog{carried("open", "", 0, ""), carried("a", recountThreadA, 0, "ob")},
		observations: []codexRecountObservation{observe("ob", recountThreadB, 0, "gpt-6-luna", counted),
			observe("o1", recountThreadA, 0, "gpt-6-luna", waiting), observe("o2", recountThreadA, 5, "gpt-6-luna", waiting)}},
		carried("a", recountThreadA, 0, ""), codexLogRepresent, "ob")
}

// A and B were counted from telemetry before any transcript. The first response
// to arrive is a projection and stands under A. It turns out to be the request
// of B that B's own telemetry counted. Whatever B lacks next is not that one.
func TestCodexRecountKeepsPaidRequestsApart(t *testing.T) {
	at := recountDay.Add(20 * time.Hour)
	luna, sol := "gpt-6-luna", "gpt-6.2-sol"
	for _, tc := range []struct {
		name, paid, missing string
		after               time.Duration
		reload              bool
	}{
		{"another model", luna, sol, time.Hour, false},
		{"models swapped", sol, luna, time.Hour, false},
		{"another UTC day", luna, luna, 5 * time.Hour, false},
		{"an earlier request", luna, sol, -10 * time.Hour, false},
		{"rows read again", luna, sol, time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observe := func(key, thread, model string, at time.Time, state codexObservationState) codexRecountObservation {
				o := recountObservation(key, thread, at, 0, state)
				o.usage.Model = model
				return o
			}
			b := &codexRecountBucket{observations: []codexRecountObservation{
				observe("a", recountThreadA, luna, at.Add(-time.Hour), codexObservationCounted), observe("b1", recountThreadB, tc.paid, at, codexObservationCounted)}}
			review := recountLog("review", "", at.Add(time.Second), 0)
			review.usage.Model, review.projected = tc.paid, true
			if got := b.settleLog(review); got.action != codexLogRepresent || got.observation != "a" {
				t.Fatalf("projection: %+v", got)
			}
			review.thread, review.projected = recountThreadB, false
			if got := b.settleLog(review); got.action != codexLogRepresent || len(got.released) != 0 {
				t.Fatalf("link: %+v", got)
			}
			b.observations = append(b.observations, observe("b0", recountThreadB, tc.missing, at.Add(tc.after), codexObservationWaiting))
			for range 3 {
				if tc.reload {
					b = &codexRecountBucket{projected: true, logs: slices.Clone(b.logs), observations: slices.Clone(b.observations)}
				}
				got := planCodexRecount(recountPlan(recountThreadB, at.AddDate(0, 0, 1), b))
				if waiting := len(got.decisions) != 0; len(got.released) != 0 || waiting && got.decisions[0] != (codexObservationDecision{"b0", codexObservationCount, ""}) {
					t.Fatalf("%+v", got)
				}
			}
			// The transcripts of the other two requests add nothing.
			for _, late := range []codexRecountObservation{b.observations[2], b.observations[0]} {
				log := recountLog("late-"+late.key, late.thread, late.observed.Add(time.Second), 0)
				log.usage.Model = late.usage.Model
				if got := b.settleLog(log); got.action == codexLogCount || len(got.released) != 0 {
					t.Errorf("%s: %+v", log.digest, got)
				}
			}
			carried := map[string]bool{}
			for _, log := range b.logs {
				if by := log.countedBy; by != "" && carried[by] {
					t.Errorf("%s stands for two responses", by)
				}
				carried[log.countedBy] = true
			}
			if got := b.tally("", true); got.due != 3 || got.counted != 3 {
				t.Errorf("tally %+v", got)
			}
		})
	}
}

// recountRows drives a bucket the way its caller does and collects the rows
// with tokens.
type recountRows struct {
	t      *testing.T
	bucket *codexRecountBucket
	now    time.Time
}

func (r recountRows) review(threads ...string) map[string]codexHold {
	r.t.Helper()
	holds := map[string]codexHold{}
	for _, thread := range threads {
		in := recountPlan(thread, r.now, r.bucket)
		for _, id := range []string{recountThreadA, recountThreadB, recountThreadC} {
			in.gates[id] = codexThreadGate{inventory: r.now, published: true}
		}
		for _, d := range planCodexRecount(in).decisions {
			holds[d.observation] = d.hold
		}
	}
	return holds
}

func (r recountRows) rows() string {
	var rows []string
	for _, log := range r.bucket.logs {
		if log.paid() {
			rows = append(rows, log.digest)
		}
	}
	for _, o := range r.bucket.observations {
		if o.state == codexObservationCounted {
			rows = append(rows, o.key)
		}
	}
	slices.Sort(rows)
	return strings.Join(rows, " ")
}

// One more row that may be the same request turns a certain addition into a
// held one, and evidence that settles the question brings it back.
func TestCodexRecountBooksOnlyWhatIsCertain(t *testing.T) {
	at := recountDay.Add(time.Hour)
	const waiting, counted = codexObservationWaiting, codexObservationCounted
	observe := func(key, thread string, state codexObservationState) codexRecountObservation {
		return recountObservation(key, thread, at.Add(time.Duration(key[1])*time.Minute), 0, state)
	}
	log := func(digest, thread string) codexRecountLog { return recountLog(digest, thread, at, 0) }
	projection := recountLog("p", "", at, 0)
	projection.projected = true
	unequal := func(digest string) codexRecountLog { return recountLog(digest, recountThreadA, at, 4) }
	type step struct {
		log     *codexRecountLog
		observe []codexRecountObservation
		rows    string
		holds   map[string]codexHold
	}
	some := func(l codexRecountLog) *codexRecountLog { return &l }
	ambiguous, guardian := codexHoldAmbiguous, codexHoldGuardian
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"alone", []step{{observe: []codexRecountObservation{observe("o1", recountThreadA, waiting)}, rows: "o1"}}},
		{"beside a transcript", []step{
			{log: some(log("d1", recountThreadA)), rows: "d1"},
			{observe: []codexRecountObservation{observe("o1", recountThreadA, waiting)}, rows: "d1", holds: map[string]codexHold{"o1": ""}},
			{observe: []codexRecountObservation{observe("o2", recountThreadA, waiting)}, rows: "d1", holds: map[string]codexHold{"o1": ambiguous, "o2": ambiguous}},
			{log: some(log("d2", recountThreadA)), rows: "d1 d2", holds: map[string]codexHold{"o1": "", "o2": ""}}}},
		{"beside another thread's transcript", []step{
			{log: some(log("d1", recountThreadB)), rows: "d1"},
			{observe: []codexRecountObservation{observe("o1", recountThreadA, waiting), observe("o2", recountThreadA, waiting)}, rows: "d1 o1 o2"}}},
		{"a projection of one of two threads", []step{
			{log: &projection, rows: "p"},
			{observe: []codexRecountObservation{observe("o1", recountThreadA, waiting)}, rows: "p", holds: map[string]codexHold{"o1": guardian}},
			{observe: []codexRecountObservation{observe("o2", recountThreadB, waiting)}, rows: "p", holds: map[string]codexHold{"o1": guardian, "o2": guardian}},
			{log: some(log("p", recountThreadB)), rows: "o1 p", holds: map[string]codexHold{"o1": "", "o2": ""}}}},
		{"a transcript that telemetry counted, then its missing neighbour", []step{
			{observe: []codexRecountObservation{observe("o1", recountThreadA, counted)}, rows: "o1"},
			{log: some(unequal("d1")), rows: "o1"},
			{log: some(unequal("d2")), rows: "o1"},
			{observe: []codexRecountObservation{observe("o2", recountThreadA, waiting)}, rows: "o1 o2"}}},
		{"or an equal transcript", []step{
			{observe: []codexRecountObservation{observe("o1", recountThreadA, counted)}, rows: "o1"},
			{log: some(unequal("d1")), rows: "o1"},
			{log: some(unequal("d2")), rows: "o1"},
			{log: some(log("d3", recountThreadA)), rows: "d1 d2 d3"}}},
		{"an earlier double count", []step{
			{log: &projection, rows: "p"},
			{log: some(log("p", recountThreadC)), observe: []codexRecountObservation{observe("o0", recountThreadC, counted)}, rows: "o0 p"},
			{observe: []codexRecountObservation{observe("o1", recountThreadA, waiting), observe("o2", recountThreadB, waiting)}, rows: "o0 p", holds: map[string]codexHold{"o1": ambiguous, "o2": ambiguous}},
			// The thread that was counted twice has a second request after all.
			{log: some(log("d1", recountThreadC)), rows: "d1 o1 o2 p"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := recountRows{t, &codexRecountBucket{}, at.AddDate(0, 0, 3)}
			for i, next := range tc.steps {
				if next.log != nil {
					r.bucket.settleLog(*next.log)
				}
				r.bucket.observations = append(r.bucket.observations, next.observe...)
				holds := r.review(recountThreadA, recountThreadB)
				// A held one is decided again until the last thread is reviewed.
				maps.Copy(holds, r.review(recountThreadB, recountThreadA))
				for key, want := range next.holds {
					if got, ok := holds[key]; !ok && want != "" || got != want {
						t.Errorf("step %d: %s is held for %q, want %q", i, key, got, want)
					}
				}
				if got := r.rows(); got != next.rows {
					t.Fatalf("step %d: rows %s, want %s", i, got, next.rows)
				}
			}
		})
	}
	t.Run("a held response finds its place", func(t *testing.T) {
		held := unequal("d2")
		held.held = true
		first := unequal("d1")
		first.countedBy = "o1"
		b := &codexRecountBucket{logs: []codexRecountLog{first, held}, observations: []codexRecountObservation{observe("o1", recountThreadA, counted)}}
		plan := planCodexRecount(recountPlan(recountThreadA, at.AddDate(0, 0, 3), b))
		if len(plan.placed) != 0 || !plan.waits.bucket || !b.logs[1].held {
			t.Fatalf("while a request is missing: %+v", plan)
		}
		b.observations = append(b.observations, observe("o2", recountThreadA, waiting))
		plan = planCodexRecount(recountPlan(recountThreadA, at.AddDate(0, 0, 3), b))
		if !slices.Equal(plan.placed, []codexPlacedLog{{"d2", "o2"}}) || plan.waits.bucket || plan.decisions[0].action != codexObservationCount {
			t.Fatalf("after its telemetry was counted: %+v", plan)
		}
	})
}

// A held response is booked before telemetry that may be the same request, and
// takes a place only when the additions of the same review have made one.
func TestCodexRecountPlansHeldResponses(t *testing.T) {
	at := recountDay.Add(time.Hour)
	held := func(digest, thread string) codexRecountLog {
		log := recountLog(digest, thread, at, 4)
		log.held, log.projected = true, thread == ""
		return log
	}
	observe := func(key, thread string, state codexObservationState) codexRecountObservation {
		return recountObservation(key, thread, at.Add(time.Duration(key[1])*time.Minute), 0, state)
	}
	first := recountLog("d0", recountThreadA, at, 4)
	first.countedBy = "o1"
	const waiting, counted = codexObservationWaiting, codexObservationCounted
	for _, tc := range []struct {
		name   string
		bucket codexRecountBucket
		want   codexRecountBatch
		hold   codexHold
	}{
		{"its thread has no counted telemetry", codexRecountBucket{logs: []codexRecountLog{held("d", recountThreadA)}, observations: []codexRecountObservation{observe("o1", recountThreadA, waiting)}},
			codexRecountBatch{released: []string{"d"}, decisions: []codexObservationDecision{{"o1", codexObservationCovered, ""}}}, ""},
		{"no thread has any", codexRecountBucket{projected: true, logs: []codexRecountLog{held("p", "")}, observations: []codexRecountObservation{observe("o1", recountThreadA, waiting)}},
			codexRecountBatch{released: []string{"p"}}, codexHoldGuardian},
		{"an addition completes the bucket", codexRecountBucket{projected: true,
			logs:         []codexRecountLog{first, held("d1", recountThreadA), recountLog("c", recountThreadC, at, 0)},
			observations: []codexRecountObservation{observe("o1", recountThreadA, counted), observe("o3", recountThreadC, counted), observe("o2", recountThreadB, waiting)}},
			codexRecountBatch{decisions: []codexObservationDecision{{"o2", codexObservationCount, ""}}, placed: []codexPlacedLog{{"d1", "o2"}}}, ""},
		{"another thread's response is left alone", codexRecountBucket{logs: []codexRecountLog{held("d", recountThreadC)}, observations: []codexRecountObservation{observe("o1", recountThreadC, counted), observe("o2", recountThreadB, waiting)}},
			codexRecountBatch{decisions: []codexObservationDecision{{"o2", codexObservationCount, ""}}}, ""},
	} {
		thread := codexThreadKey(tc.bucket.observations[len(tc.bucket.observations)-1].thread)
		plan := planCodexRecount(recountPlan(thread, at.AddDate(0, 0, 1), &tc.bucket))
		if got := plan.batch(256); fmt.Sprint(got) != fmt.Sprint(tc.want) || plan.decisions[0].hold != tc.hold {
			t.Errorf("%s: %+v, want %+v held for %q", tc.name, plan, tc.want, tc.hold)
		}
	}
}

// Rows of the same evidence at different times: what is booked stays, so an
// ambiguous bucket can end with fewer rows in one order than in another. It
// never holds a request twice, and says that one is missing.
func TestCodexRecountAmbiguityDependsOnWhatCameFirst(t *testing.T) {
	at := recountDay.Add(time.Hour)
	log := recountLog("d", recountThreadA, at, 4)
	telemetry := []codexRecountObservation{recountObservation("o1", recountThreadA, at, 0, codexObservationWaiting), recountObservation("o2", recountThreadA, at.Add(time.Minute), 0, codexObservationWaiting)}
	for _, tc := range []struct {
		first string
		rows  string
		hold  codexHold
	}{{"transcript", "d", codexHoldAmbiguous}, {"telemetry", "o1 o2", ""}} {
		r := recountRows{t, &codexRecountBucket{}, at.AddDate(0, 0, 1)}
		if tc.first == "transcript" {
			r.bucket.settleLog(log)
		}
		r.bucket.observations = slices.Clone(telemetry)
		r.review(recountThreadA)
		r.bucket.settleLog(log)
		if holds := r.review(recountThreadA); r.rows() != tc.rows || holds["o1"] != tc.hold || holds["o2"] != tc.hold {
			t.Errorf("%s first: rows %s, holds %v", tc.first, r.rows(), holds)
		}
	}
}

// Requests that lie close together, or whose two sides spell the model
// differently, look as if time or model could tell them apart. They cannot: in
// each case either observation may be the one the transcript recorded.
func TestCodexRecountNeverGuessesByTimeOrModel(t *testing.T) {
	at := recountDay.Add(time.Hour)
	luna, sol, dated := "gpt-6-luna", "gpt-6.2-sol", "gpt-6.2-sol-2026-11-12"
	for _, tc := range []struct {
		name               string
		log, first, second string
		logged, later      time.Duration
	}{
		{"the transcript is closer to the next request", luna, luna, luna, 5 * time.Second, 3 * time.Second},
		{"which has another model", luna, luna, sol, 5 * time.Second, 3 * time.Second},
		{"the transcript is exact, a distant request spells the model alike", sol, dated, sol, 2 * time.Millisecond, 30 * time.Minute},
		{"everything alike but a distant time", luna, luna, luna, time.Millisecond, 40 * time.Hour},
		{"the transcript was written after a suspension", luna, luna, luna, 9 * time.Hour, 9 * time.Hour},
		{"nothing alike", luna, sol, dated, time.Hour, time.Second},
	} {
		first, second := recountObservation("a", recountThreadA, at, 6, codexObservationWaiting), recountObservation("z", recountThreadA, at.Add(tc.later), 0, codexObservationWaiting)
		first.usage.Model, second.usage.Model = tc.first, tc.second
		log := recountLog("d", recountThreadA, at.Add(tc.logged), 6)
		log.usage.Model = tc.log
		for _, swap := range []bool{false, true} {
			a, z := first, second
			if swap {
				a.key, z.key = z.key, a.key
			}
			r := recountRows{t, &codexRecountBucket{logs: []codexRecountLog{log}, observations: []codexRecountObservation{a, z}}, at.AddDate(0, 0, 5)}
			if holds := r.review(recountThreadA); r.rows() != "d" || holds["a"] != codexHoldAmbiguous || holds["z"] != codexHoldAmbiguous {
				t.Errorf("%s, keys swapped %v: rows %s, holds %v", tc.name, swap, r.rows(), holds)
			}
			// The transcript of the other request completes the bucket.
			late := log
			late.digest = "e"
			if got := r.bucket.settleLog(late); got.action != codexLogCount || r.rows() != "d e" {
				t.Errorf("%s: %+v, rows %s", tc.name, got, r.rows())
			}
		}
	}
}

// What is booked depends on threads, numbers and which rows hold tokens. New
// times, models, keys and digests of the same rows change nothing.
func TestCodexRecountIgnoresTimeModelAndNames(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	threads := []string{recountThreadA, recountThreadB}
	now := recountDay.AddDate(0, 1, 0)
	booked, held := 0, 0
	for range 4000 {
		b := &codexRecountBucket{projected: rng.Intn(2) == 0}
		for i := range rng.Intn(4) {
			log := recountLog(fmt.Sprint("d", i), threads[rng.Intn(2)], recountDay, 0)
			if b.projected && rng.Intn(3) == 0 {
				log.thread = ""
			}
			log.held = rng.Intn(3) == 0
			b.logs = append(b.logs, log)
		}
		for i := range 1 + rng.Intn(4) {
			state := []codexObservationState{codexObservationWaiting, codexObservationWaiting, codexObservationCounted, codexObservationTakenOver}[rng.Intn(4)]
			b.observations = append(b.observations, recountObservation(fmt.Sprint("o", i), threads[rng.Intn(2)], recountDay, 0, state))
		}
		var want string
		for variant := range 4 {
			c := &codexRecountBucket{projected: b.projected, logs: slices.Clone(b.logs), observations: slices.Clone(b.observations)}
			names := map[string]string{}
			for i, name := range rng.Perm(len(c.logs)) {
				log := &c.logs[i]
				log.digest = fmt.Sprint("d", name)
				names[log.digest] = b.logs[i].digest
				log.usage.EventAt, log.usage.Model = formatTelemetryTime(recountDay.Add(time.Duration(rng.Int63n(int64(400*time.Hour))))), fmt.Sprint("m", rng.Intn(3))
			}
			for i, name := range rng.Perm(len(c.observations)) {
				o := &c.observations[i]
				o.key = fmt.Sprint("o", name)
				names[o.key] = b.observations[i].key
				o.observed = recountDay.Add(time.Duration(rng.Int63n(int64(400 * time.Hour))))
				o.usage.EventAt, o.usage.Model = formatTelemetryTime(o.observed), fmt.Sprint("m", rng.Intn(3))
			}
			in := recountPlan(recountThreadA, now, c)
			in.gates[recountThreadB] = in.gates[recountThreadA]
			plan := planCodexRecount(in)
			var got []string
			for _, digest := range plan.released {
				got = append(got, names[digest])
			}
			for _, d := range plan.decisions {
				got = append(got, fmt.Sprint(names[d.observation], d.action, d.hold))
				if d.action == codexObservationCount {
					booked++
				} else if d.hold == codexHoldAmbiguous {
					held++
				}
			}
			slices.Sort(got)
			if text := fmt.Sprint(got); variant == 0 {
				want = text
			} else if text != want {
				t.Fatalf("%+v: %s, renamed %s", b, want, text)
			}
		}
	}
	if booked < 1000 || held < 1000 {
		t.Errorf("only %d booked and %d held", booked, held)
	}
}

// Every write brings a review closer to its end, even one row at a time.
func TestCodexRecountReviewsEnd(t *testing.T) {
	at := recountDay.Add(time.Hour)
	b := &codexRecountBucket{projected: true}
	for i := range 8 {
		log := recountLog(fmt.Sprint("d", i), recountThreadB, at, 0)
		log.held = i > 1
		b.logs = append(b.logs, log)
		b.observations = append(b.observations, recountObservation(fmt.Sprint("o", i), recountThreadA, at.Add(time.Duration(i)*time.Minute), 0, codexObservationWaiting))
	}
	writes := 0
	for {
		// Only what the batch names is stored.
		loaded := &codexRecountBucket{projected: true, logs: slices.Clone(b.logs), observations: slices.Clone(b.observations)}
		in := recountPlan(recountThreadA, at.AddDate(0, 0, 1), loaded)
		batch := planCodexRecount(in).batch(1)
		if len(batch.released)+len(batch.decisions) == 0 {
			break
		}
		for _, digest := range batch.released {
			log := &b.logs[slices.IndexFunc(b.logs, func(l codexRecountLog) bool { return l.digest == digest })]
			if log.paid() {
				t.Fatalf("%s is released again", digest)
			}
			log.held = false
		}
		for _, d := range batch.decisions {
			b.observations[slices.IndexFunc(b.observations, func(o codexRecountObservation) bool { return o.key == d.observation })].state = codexObservationCounted
		}
		if writes++; writes > 14 {
			t.Fatal("the review does not come to an end")
		}
	}
	if r := (recountRows{t, b, at}); writes != 14 || len(strings.Fields(r.rows())) != 16 {
		t.Errorf("%d writes, rows %s", writes, r.rows())
	}
	if again := b.tally("", true); len(again.release()) != 0 || again.due != again.counted {
		t.Errorf("%+v", again)
	}
}

// One observation can wait for votes while another waits for an inventory.
// Either kind of evidence must reach the thread, in any order.
func TestCodexRecountWaitsAreIndependent(t *testing.T) {
	at := recountDay.Add(3 * time.Hour)
	now := at.Add(2 * time.Hour)
	vote := recountObservation("vote", recountThreadA, at.Add(-time.Hour), 0, codexObservationWaiting)
	vote.usage.Output = 88
	inventory := recountObservation("inventory", recountThreadA, now.Add(-20*time.Minute), 0, codexObservationWaiting)
	inventory.usage.Output = 99
	var votes []codexSuspect
	for i := range codexStopPairs - 1 {
		seen := at.Add(time.Duration(i) * time.Minute)
		votes = append(votes, codexSuspect{observation: fmt.Sprint("b", i), thread: recountThreadB, version: vote.version, observed: seen, recorded: seen, stale: true})
	}
	type event string
	const refreshed, scanned event = "votes", "inventory"
	for _, order := range [][]event{{refreshed, scanned}, {scanned, refreshed}} {
		rows := []codexRecountObservation{vote, inventory}
		gate, suspects := codexThreadGate{inventory: at.Add(time.Hour), published: true}, votes
		var waits codexRecountWaits
		var counted []string
		review := func() codexRecountPlan {
			buckets := suspectPair(30, at, time.Second)
			for _, o := range rows {
				buckets = append(buckets, &codexRecountBucket{observations: []codexRecountObservation{o}})
			}
			in := recountPlan(recountThreadA, now, buckets...)
			in.gates[recountThreadA], in.suspects = gate, suspects
			plan := planCodexRecount(in)
			waits = plan.waits
			for _, d := range plan.decisions {
				if d.action == codexObservationCount {
					counted = append(counted, d.observation)
					rows = slices.DeleteFunc(rows, func(o codexRecountObservation) bool { return o.key == d.observation })
				}
			}
			return plan
		}
		if plan := review(); waits != (codexRecountWaits{inventory: true, votes: true}) || !plan.due.IsZero() || len(counted) != 0 {
			t.Fatalf("first review: %+v", plan)
		}
		for i, next := range order {
			woken := false
			switch next {
			case refreshed:
				woken, suspects = waits.votes, nil
			case scanned:
				woken, gate.inventory = waits.inventory, now
			}
			if !woken {
				t.Fatalf("%v: %s does not reach the thread: %+v", order, next, waits)
			}
			review()
			// The first event settles only what waits for it. An inventory
			// moves its observation on to the votes.
			want := map[event]codexRecountWaits{refreshed: {inventory: true}, scanned: {votes: true}}[next]
			if i == 1 {
				want = codexRecountWaits{}
			}
			if waits != want {
				t.Errorf("%v: after %s it waits for %+v, want %+v", order, next, waits, want)
			}
		}
		if slices.Sort(counted); !slices.Equal(counted, []string{"inventory", "vote"}) {
			t.Errorf("%v: counted %v", order, counted)
		}
	}

	// What each hold waits for.
	for _, tc := range []struct {
		name   string
		change func(in *codexRecountInput)
		want   codexRecountWaits
	}{
		{"nothing", func(*codexRecountInput) {}, codexRecountWaits{}},
		{"time", func(in *codexRecountInput) { in.now = at.Add(-time.Hour) }, codexRecountWaits{}},
		{"a newer inventory", func(in *codexRecountInput) {
			in.gates[recountThreadA] = codexThreadGate{inventory: at.Add(-2 * time.Hour), published: true}
		}, codexRecountWaits{inventory: true}},
		{"a publication", func(in *codexRecountInput) { in.gates[recountThreadA] = codexThreadGate{inventory: now} }, codexRecountWaits{inventory: true}},
		{"another thread's inventory", func(in *codexRecountInput) {
			in.buckets[0].projected = true
			in.buckets[0].observations = append(in.buckets[0].observations, recountObservation("b", recountThreadB, at, 0, codexObservationWaiting))
		}, codexRecountWaits{}},
		{"an executor", func(in *codexRecountInput) {
			in.buckets[0].projected = true
			in.buckets[0].logs = []codexRecountLog{{digest: "p", usage: recountUsage(at, 100, 0, 10), projected: true}}
		}, codexRecountWaits{bucket: true}},
		{"another transcript", func(in *codexRecountInput) {
			in.buckets[0].logs = []codexRecountLog{recountLog("d", recountThreadA, at, 0)}
			in.buckets[0].observations = append(in.buckets[0].observations, recountObservation("b", recountThreadA, at, 0, codexObservationWaiting))
		}, codexRecountWaits{bucket: true}},
	} {
		in := recountPlan(recountThreadA, now, &codexRecountBucket{observations: []codexRecountObservation{recountObservation("o", recountThreadA, at.Add(-time.Hour), 0, codexObservationWaiting)}})
		tc.change(&in)
		if got := planCodexRecount(in); got.waits != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Settled rows stay part of the count and are decided again on every review.
// They must not use up the transactions of a thread.
func TestCodexRecountBatch(t *testing.T) {
	const limit = 256
	at := recountDay.Add(time.Hour)
	now := at.AddDate(0, 0, 1)
	var rows []codexRecountObservation
	logs := map[int64]codexRecountLog{}
	add := func(key string, input int, settled, covered bool) {
		o := recountObservation(key, recountThreadA, at, 0, codexObservationWaiting)
		o.usage.Input, o.settled = int64(input), settled
		rows = append(rows, o)
		if covered {
			log := recountLog("d"+key, recountThreadA, at, 0)
			log.usage.Input = int64(input)
			logs[log.usage.Input] = log
		}
	}
	for i := range 2 * limit {
		add(fmt.Sprintf("a%04d", i), 1+i, true, true)
	}
	for i := range limit {
		add(fmt.Sprintf("b%04d", i), 10000+i, false, true)
	}
	for i := range 3 {
		add(fmt.Sprintf("z%04d", i), 20000+i, false, false)
	}
	var writes []int
	for more := true; more; {
		if len(writes) == 3 {
			t.Fatalf("the thread is never reviewed: %v", writes)
		}
		// Every transaction reads the stored rows again.
		var buckets []*codexRecountBucket
		for _, o := range rows {
			b := &codexRecountBucket{observations: []codexRecountObservation{o}}
			if log, ok := logs[o.usage.Input]; ok {
				b.logs = append(b.logs, log)
			}
			buckets = append(buckets, b)
		}
		batch := planCodexRecount(recountPlan(recountThreadA, now, buckets...)).batch(limit)
		for i, d := range batch.decisions {
			n := slices.IndexFunc(rows, func(o codexRecountObservation) bool { return o.key == d.observation })
			if rows[n].settled || len(writes) == 0 && (i < 3) != (d.action == codexObservationCount) {
				t.Fatalf("transaction %d writes %+v at %d", len(writes), d, i)
			}
			if d.action == codexObservationCount {
				rows[n].state = codexObservationCounted
			} else {
				rows[n].settled = true
			}
		}
		writes, more = append(writes, len(batch.decisions)), batch.more
	}
	if !slices.Equal(writes, []int{limit, 3}) {
		t.Errorf("writes %v", writes)
	}

	plan := codexRecountPlan{released: []string{"d1", "d2"}, placed: []codexPlacedLog{{"d3", "o4"}}, settled: map[string]bool{"o1": true}, decisions: []codexObservationDecision{
		{"o1", codexObservationCovered, ""}, {"o2", codexObservationCovered, ""}, {"o3", codexObservationKeep, codexHoldGuardian}, {"o4", codexObservationCount, ""}}}
	for limit, want := range map[int]string{
		1: "[d1] [] [] true", 2: "[d1 d2] [] [] true", 3: "[d1 d2] [o4] [] true", 4: "[d1 d2] [o4] [{d3 o4}] true", 5: "[d1 d2] [o4 o2] [{d3 o4}] false", 6: "[d1 d2] [o4 o2] [{d3 o4}] false",
	} {
		batch, keys := plan.batch(limit), []string{}
		for _, d := range batch.decisions {
			keys = append(keys, d.observation)
		}
		if got := fmt.Sprint(batch.released, keys, batch.placed, batch.more); got != want {
			t.Errorf("limit %d: %s, want %s", limit, got, want)
		}
	}
	// An observation settled before can turn out to be missing after all.
	late := recountObservation("o", recountThreadA, at, 0, codexObservationWaiting)
	late.settled = true
	batch := planCodexRecount(recountPlan(recountThreadA, now, &codexRecountBucket{observations: []codexRecountObservation{late}})).batch(limit)
	if len(batch.decisions) != 1 || batch.decisions[0].action != codexObservationCount || batch.more {
		t.Errorf("%+v", batch)
	}
}

// Any spelling of a thread ID names the same thread, on every side.
func TestCodexRecountThreadSpelling(t *testing.T) {
	at := recountDay.Add(time.Hour)
	spellings := []string{recountThreadA, strings.ToUpper(recountThreadA), recountMixedA}
	for _, stored := range spellings {
		if got := codexThreadKey(stored); got != recountThreadA {
			t.Fatalf("%s is %s", stored, got)
		}
		for _, asked := range spellings {
			b := &codexRecountBucket{observations: []codexRecountObservation{recountObservation("o", stored, at, 0, codexObservationCounted)}}
			if got := b.settleLog(recountLog("d", asked, at, 0)); got.action != codexLogTakeOver || got.observation != "o" {
				t.Errorf("telemetry %s, transcript %s: %+v", stored, asked, got)
			}
			in := recountPlan(recountThreadA, at.Add(time.Hour), &codexRecountBucket{logs: []codexRecountLog{recountLog("d", stored, at, 0)},
				observations: []codexRecountObservation{recountObservation("o", asked, at, 0, codexObservationWaiting)}})
			in.thread = stored
			if got := planCodexRecount(in); len(got.decisions) != 1 || got.decisions[0].action != codexObservationCovered {
				t.Errorf("transcript %s, telemetry %s: %+v", stored, asked, got)
			}
		}
	}
}

func TestCodexRecountGate(t *testing.T) {
	received := recountDay.Add(time.Hour)
	ready := received.Add(10 * time.Minute)
	open := codexThreadGate{inventory: received.Add(1), published: true}
	for _, tc := range []struct {
		name string
		now  time.Time
		gate func(*codexThreadGate)
		o    func(*codexRecountObservation)
		want codexHold
		due  time.Time
	}{
		{"ten minutes", ready, nil, nil, "", time.Time{}},
		{"just short of ten minutes", ready.Add(-time.Millisecond), nil, nil, codexHoldWaiting, ready},
		{"inventory of the same instant", ready, func(g *codexThreadGate) { g.inventory = received }, nil, codexHoldWaiting, time.Time{}},
		{"unpublished source", ready, func(g *codexThreadGate) { g.published = false }, nil, codexHoldSource, time.Time{}},
		{"legacy usage", ready, func(g *codexThreadGate) { g.legacy = true }, nil, codexHoldLegacy, time.Time{}},
		{"imported", ready, nil, func(o *codexRecountObservation) { o.source = "import" }, codexHoldNever, time.Time{}},
		{"no observed time", ready, nil, func(o *codexRecountObservation) { o.observed = time.Time{} }, codexHoldNever, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, gate := recountObservation("o", recountThreadA, received, 0, codexObservationWaiting), open
			if tc.gate != nil {
				tc.gate(&gate)
			}
			if tc.o != nil {
				tc.o(&o)
			}
			in := recountPlan(recountThreadA, tc.now, &codexRecountBucket{observations: []codexRecountObservation{o}})
			in.gates[recountThreadA] = gate
			want := codexObservationDecision{"o", codexObservationKeep, tc.want}
			if tc.want == "" {
				want.action = codexObservationCount
			}
			if got := planCodexRecount(in); !slices.Equal(got.decisions, []codexObservationDecision{want}) || !got.due.Equal(tc.due) {
				t.Errorf("%+v, want %+v due %v", got, want, tc.due)
			}
		})
	}
	t.Run("a thread without a gate is not ready", func(t *testing.T) {
		in := recountPlan(recountThreadA, ready, &codexRecountBucket{observations: []codexRecountObservation{recountObservation("o", recountThreadA, received, 0, codexObservationWaiting)}})
		in.gates = nil
		if got := planCodexRecount(in); got.decisions[0].action != codexObservationKeep {
			t.Errorf("%+v", got)
		}
	})
	t.Run("another thread's waiting time is its own", func(t *testing.T) {
		in := recountPlan(recountThreadA, ready.Add(-time.Second), &codexRecountBucket{projected: true,
			observations: []codexRecountObservation{recountObservation("o", recountThreadB, received, 0, codexObservationWaiting)}})
		in.gates[recountThreadB] = open
		if got := planCodexRecount(in); !got.due.IsZero() || len(got.decisions) != 0 {
			t.Errorf("%+v", got)
		}
	})
}

// A legacy record blocks the thread that executed it, not the session it is
// billed to, and still does after its source is gone.
func TestCodexRecountLegacyThread(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	event := func(key, session, source string, input int) {
		exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset)
		 VALUES(?,'codex',?,'turn','2026-11-12T01:00:00Z','gpt-6-luna',?,0,0,?,1)`, key, session, input, source)
	}
	legacy := func(thread string) bool {
		t.Helper()
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		facts, err := rolloutExecutions(ctx, tx, &rolloutSources{}, thread)
		if err != nil {
			t.Fatal(err)
		}
		return codexThreadHasLegacyUsage(thread, facts)
	}
	exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,source_kind,session_id,thread_id) VALUES('/child.jsonl','i',1,1,'h','codex','transcript',?,?)`, recountThreadA, strings.ToUpper(recountThreadB))
	event("legacy", recountThreadA, "/child.jsonl", 300)
	if legacy(recountThreadA) || !legacy(recountThreadB) || !legacy(strings.ToUpper(recountThreadB)) {
		t.Error("the source's own thread does not decide")
	}
	exec(`DELETE FROM usage_source_files`)
	if legacy(recountThreadB) {
		t.Error("a missing source without proof names no thread")
	}
	exec(`INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,source_evidence)
	 VALUES('codex','detached','legacy',?,1,2,'/child.jsonl','','codex_legacy','')`, recountThreadB)
	if legacy(recountThreadA) || !legacy(recountThreadB) {
		t.Error("the proof of a detached source does not decide")
	}

	fact := RolloutExecution{Thread: recountThreadA, UsageEvidenceVector: recountUsage(recountDay, 300, 0, 30)}
	response, empty, other := fact, fact, fact
	response.ResponseDigest, empty.UsageEvidenceVector, other.Thread = "d", UsageEvidenceVector{}, recountThreadB
	if codexThreadHasLegacyUsage(recountThreadA, []RolloutExecution{response, empty, other}) || !codexThreadHasLegacyUsage(recountMixedA, []RolloutExecution{fact}) {
		t.Error("only positive usage without a response ID is legacy")
	}
}

// suspectPair is one receiver-only and one transcript-only request.
func suspectPair(i int, at time.Time, gap time.Duration) []*codexRecountBucket {
	o := recountObservation(fmt.Sprintf("o%02d", i), recountThreadA, at, 0, codexObservationWaiting)
	log := recountLog(fmt.Sprintf("d%02d", i), recountThreadA, at.Add(gap), 0)
	o.usage.Input, log.usage.Input = int64(1000+i), int64(5000+i)
	return []*codexRecountBucket{{observations: []codexRecountObservation{o}}, {logs: []codexRecountLog{log}}}
}

func TestCodexRecountSuspects(t *testing.T) {
	at := recountDay.Add(6 * time.Hour)
	now := at.Add(time.Hour)
	for _, tc := range []struct {
		name   string
		gap    time.Duration
		change func(in *codexRecountInput, o *codexRecountBucket, log *codexRecountBucket)
		held   bool
	}{
		{"same moment", 0, nil, true},
		{"one second before", -time.Second, nil, true},
		{"more than one second before", -time.Second - time.Millisecond, nil, false},
		{"sixty seconds after", time.Minute, nil, true},
		{"sixty-one seconds after", 61 * time.Second, nil, false},
		{"another model", 0, func(_ *codexRecountInput, _, log *codexRecountBucket) { log.logs[0].usage.Model = "gpt-6.2-sol" }, false},
		{"another thread", 0, func(_ *codexRecountInput, _, log *codexRecountBucket) { log.logs[0].thread = recountThreadB }, false},
		{"thread case", 0, func(_ *codexRecountInput, o, log *codexRecountBucket) {
			log.logs[0].thread = recountMixedA
		}, true},
		{"transcript record has telemetry", 0, func(_ *codexRecountInput, _, log *codexRecountBucket) {
			o := recountObservation("own", recountThreadA, at.Add(-5*time.Hour), 0, codexObservationTakenOver)
			log.observations = append(log.observations, o)
		}, false},
		{"another thread's telemetry does not explain it", 0, func(_ *codexRecountInput, _, log *codexRecountBucket) {
			log.observations = append(log.observations, recountObservation("other", recountThreadB, at, 0, codexObservationCounted))
		}, true},
		{"another thread's transcript does not explain it", 0, func(_ *codexRecountInput, o, _ *codexRecountBucket) {
			o.logs = append(o.logs, recountLog("other", recountThreadB, at, 0))
		}, true},
		{"observation's counts were projected", 0, func(_ *codexRecountInput, o, _ *codexRecountBucket) { o.projected = true }, false},
		{"unreadable transcript time", 0, func(_ *codexRecountInput, _, log *codexRecountBucket) { log.logs[0].usage.EventAt = "" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := suspectPair(1, at, tc.gap)
			in := recountPlan(recountThreadA, now, pair...)
			if tc.change != nil {
				tc.change(&in, pair[0], pair[1])
			}
			got := planCodexRecount(in)
			want, suspects := codexObservationDecision{"o01", codexObservationCount, ""}, []codexSuspect(nil)
			if tc.held {
				want = codexObservationDecision{"o01", codexObservationKeep, codexHoldSuspect}
				suspects = []codexSuspect{{observation: "o01", thread: recountThreadA, version: "0.180.0", observed: at, recorded: at.Add(tc.gap), heard: true}}
			}
			if !slices.Contains(got.decisions, want) || !slices.Equal(got.suspects, suspects) {
				t.Errorf("%+v, want %+v", got, want)
			}
		})
	}
	t.Run("not before the gate", func(t *testing.T) {
		in := recountPlan(recountThreadA, at.Add(10*time.Minute-1), suspectPair(1, at, 0)...)
		if got := planCodexRecount(in); len(got.suspects) != 0 || got.decisions[0].hold != codexHoldWaiting {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a counted observation is not held", func(t *testing.T) {
		pair := suspectPair(1, at, 0)
		pair[0].observations[0].state = codexObservationCounted
		if got := planCodexRecount(recountPlan(recountThreadA, now, pair...)); len(got.suspects) != 0 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("matching evidence lifts the hold", func(t *testing.T) {
		pair := suspectPair(1, at, 0)
		log := pair[1].logs[0]
		log.digest, log.usage.Input = "late", pair[0].observations[0].usage.Input
		pair[0].logs = append(pair[0].logs, log)
		in := recountPlan(recountThreadA, now, pair...)
		in.suspects = []codexSuspect{{observation: "o01", thread: recountMixedA, version: "0.180.0", observed: at, heard: true}}
		if got := planCodexRecount(in); len(got.suspects) != 0 || got.decisions[0].action != codexObservationCovered {
			t.Errorf("%+v", got)
		}
	})
	t.Run("another thread's observation is not paired", func(t *testing.T) {
		pair := suspectPair(1, at, 0)
		pair[0].observations[0].thread = recountThreadB
		in := recountPlan(recountThreadA, now, pair...)
		in.gates[recountThreadB] = in.gates[recountThreadA]
		if got := planCodexRecount(in); len(got.suspects) != 0 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("rows arrive in no particular order", func(t *testing.T) {
		buckets := slices.Concat(suspectPair(1, at, 5*time.Second), suspectPair(2, at.Add(30*time.Minute), 0), suspectPair(3, at, 100*time.Second)[1:])
		slices.Reverse(buckets)
		got := planCodexRecount(recountPlan(recountThreadA, now, buckets...))
		if len(got.suspects) != 2 || got.suspects[0].observation != "o01" || got.suspects[1].observation != "o02" {
			t.Errorf("%+v", got)
		}
	})
	holds := func(plan codexRecountPlan) string {
		var out []string
		for _, d := range plan.decisions {
			hold := string(d.hold)
			if i := slices.IndexFunc(plan.suspects, func(s codexSuspect) bool { return s.observation == d.observation && s.heard }); i >= 0 {
				hold += " heard"
			}
			out = append(out, fmt.Sprint(d.observation, " ", d.action, " ", hold))
		}
		return strings.Join(out, ", ")
	}
	t.Run("every observation next to a record is held, one is a sign", func(t *testing.T) {
		// o01 and o02 lie next to both records, o03 only next to the later one,
		// o04 next to none.
		for _, reversed := range []bool{false, true} {
			buckets := slices.Concat(suspectPair(1, at, 30*time.Second), suspectPair(2, at.Add(time.Second), 0)[:1], suspectPair(3, at.Add(40*time.Second), time.Second), suspectPair(4, at.Add(10*time.Minute), 0)[:1])
			if reversed {
				slices.Reverse(buckets)
			}
			got := holds(planCodexRecount(recountPlan(recountThreadA, now, buckets...)))
			if want := "o01 0 suspect heard, o02 0 suspect heard, o03 0 suspect, o04 1 "; got != want {
				t.Errorf("reversed %v: %s, want %s", reversed, got, want)
			}
		}
	})
	// Two observations lie next to one record. Whichever of them it is with
	// other counts, neither is booked until the evidence settles it.
	t.Run("two observations next to one record", func(t *testing.T) {
		log := func(digest string, bucket *codexRecountBucket) {
			l := recountLog(digest, recountThreadA, at, 0)
			l.usage.Input = bucket.observations[0].usage.Input
			bucket.logs = append(bucket.logs, l)
		}
		for _, tc := range []struct {
			name   string
			change func(first, second, record *codexRecountBucket)
			want   string
		}{
			{"nothing new", func(_, _, _ *codexRecountBucket) {}, "o01 0 suspect heard, o02 0 suspect"},
			{"the transcript of the first", func(first, _, _ *codexRecountBucket) { log("late", first) }, "o01 2 , o02 0 suspect heard"},
			{"the transcript of the second", func(_, second, _ *codexRecountBucket) { log("late", second) }, "o01 0 suspect heard, o02 2 "},
			{"both transcripts", func(first, second, _ *codexRecountBucket) { log("late1", first); log("late2", second) }, "o01 2 , o02 2 "},
			{"the telemetry of the record", func(_, _, record *codexRecountBucket) {
				o := recountObservation("own", recountThreadA, at, 0, codexObservationWaiting)
				o.usage.Input = record.logs[0].usage.Input
				record.observations = append(record.observations, o)
			}, "o01 1 , o02 1 , own 2 "},
		} {
			pair, other := suspectPair(1, at, 2*time.Second), suspectPair(2, at.Add(time.Second), 0)
			first, record, second := pair[0], pair[1], other[0]
			review := func() string {
				// Only the rows are kept, as if they were read again.
				var buckets []*codexRecountBucket
				for _, b := range []*codexRecountBucket{first, second, record} {
					buckets = append(buckets, &codexRecountBucket{logs: slices.Clone(b.logs), observations: slices.Clone(b.observations)})
				}
				return holds(planCodexRecount(recountPlan(recountThreadA, now, buckets...)))
			}
			if got := review(); got != "o01 0 suspect heard, o02 0 suspect" {
				t.Fatalf("%s: at first %s", tc.name, got)
			}
			if tc.change(first, second, record); review() != tc.want {
				t.Errorf("%s: %s, want %s", tc.name, review(), tc.want)
			}
		}
	})
	t.Run("another delivery is held but not heard", func(t *testing.T) {
		pair := suspectPair(1, at, 0)
		again := pair[0].observations[0]
		again.key = "o01b"
		pair[0].observations = append(pair[0].observations, again)
		got := planCodexRecount(recountPlan(recountThreadA, now, pair...))
		if len(got.suspects) != 2 || !got.suspects[0].heard || got.suspects[1].heard || got.decisions[1].hold != codexHoldSuspect {
			t.Errorf("%+v", got)
		}
	})
	t.Run("another thread's stored suspect stays out of the count", func(t *testing.T) {
		b := &codexRecountBucket{projected: true, observations: []codexRecountObservation{
			recountObservation("o1", recountThreadA, at, 0, codexObservationWaiting), recountObservation("o2", recountThreadB, at, 0, codexObservationWaiting)},
			logs: []codexRecountLog{{digest: "p", usage: recountUsage(at, 100, 0, 10), projected: true}}}
		in := recountPlan(recountThreadA, now, b)
		in.gates[recountThreadB] = in.gates[recountThreadA]
		in.suspects = []codexSuspect{{observation: "o2", thread: recountThreadB}}
		if got := planCodexRecount(in); got.decisions[0].hold != codexHoldGuardian {
			t.Errorf("%+v", got)
		}
	})
}

// If the two sides ever disagree on the counts of a request, its telemetry must
// not be booked beside its transcript. Other requests nearby must not hide it.
// The set of held observations is compared with every pair of rows.
func TestCodexRecountMismatchedRequestsStayHeld(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	now := recountDay.AddDate(0, 0, 3)
	crowded, free := 0, 0
	for range 3000 {
		var buckets []*codexRecountBucket
		var logs []codexRecountLog
		transcript, observed := map[string]time.Time{}, map[string]codexRecountObservation{}
		at := recountDay.Add(time.Hour)
		names := rng.Perm(6)
		for i, name := range names[:2+rng.Intn(5)] {
			at = at.Add(time.Duration(rng.Int63n(int64(45 * time.Second))))
			pair := suspectPair(name, at, time.Duration(rng.Int63n(int64(time.Minute))))
			o, log := &pair[0].observations[0], &pair[1].logs[0]
			o.usage.Model = fmt.Sprint("m", rng.Intn(2))
			log.usage.Model = o.usage.Model
			observed[o.key] = *o
			buckets = append(buckets, pair[0])
			// Some requests were recorded with other counts, some only once.
			if i == 0 || rng.Intn(3) == 0 {
				transcript[o.key], _ = time.Parse(time.RFC3339Nano, log.usage.EventAt)
				logs = append(logs, *log)
				buckets = append(buckets, pair[1])
			}
		}
		rng.Shuffle(len(buckets), func(i, j int) { buckets[i], buckets[j] = buckets[j], buckets[i] })
		plan := planCodexRecount(recountPlan(recountThreadA, now, buckets...))
		heard := 0
		for _, s := range plan.suspects {
			if s.heard {
				heard++
			}
		}
		for _, d := range plan.decisions {
			o, near := observed[d.observation], false
			for _, log := range logs {
				logged, _ := time.Parse(time.RFC3339Nano, log.usage.EventAt)
				gap := logged.Sub(o.observed)
				near = near || log.usage.Model == o.usage.Model && gap >= -time.Second && gap <= time.Minute
			}
			if _, mismatched := transcript[d.observation]; mismatched && !near || near != (d.hold == codexHoldSuspect) || near == (d.action == codexObservationCount) {
				t.Fatalf("%+v next to a record %v, mismatched %v: %+v", d, near, mismatched, plan)
			}
			if !near {
				free++
			}
		}
		// Each record is one sign, however many observations it holds.
		if heard > len(logs) || heard == 0 {
			t.Fatalf("%d signs from %d records: %+v", heard, len(logs), plan)
		}
		if len(plan.suspects) > len(logs) {
			crowded++
		}
	}
	if crowded < 500 || free < 500 {
		t.Errorf("only %d runs held more observations than records, only %d were booked", crowded, free)
	}
}

func TestCodexRecountHeard(t *testing.T) {
	stamp := formatTelemetryTime
	start, end := recountDay.Add(time.Hour), recountDay.Add(5*time.Hour)
	listening := func(ended string) TelemetryCoverageInterval {
		return TelemetryCoverageInterval{Kind: "listening", StartedAt: stamp(start), EndedAt: ended}
	}
	gapStart, gapEnd := recountDay.Add(2*time.Hour), recountDay.Add(3*time.Hour)
	gap := TelemetryCoverageInterval{Kind: "gap", StartedAt: stamp(gapStart), EndedAt: stamp(gapEnd)}
	now := end
	for _, tc := range []struct {
		name     string
		coverage []TelemetryCoverageInterval
		at       time.Time
		heard    bool
		recheck  time.Time
	}{
		{"inside", []TelemetryCoverageInterval{listening(stamp(end))}, start.Add(2 * time.Hour), true, time.Time{}},
		{"sixty seconds after the start", []TelemetryCoverageInterval{listening(stamp(end))}, start.Add(time.Minute), true, time.Time{}},
		{"sooner after the start", []TelemetryCoverageInterval{listening(stamp(end))}, start.Add(time.Minute - 1), false, time.Time{}},
		{"600 seconds before the end", []TelemetryCoverageInterval{listening(stamp(end))}, end.Add(-10 * time.Minute), true, time.Time{}},
		{"closer to the end", []TelemetryCoverageInterval{listening(stamp(end))}, end.Add(-10*time.Minute + 1), false, time.Time{}},
		{"exit unrecorded", []TelemetryCoverageInterval{listening("unknown")}, start.Add(2 * time.Hour), false, time.Time{}},
		{"unreadable start", []TelemetryCoverageInterval{{Kind: "listening", StartedAt: "?", EndedAt: stamp(end)}}, start.Add(2 * time.Hour), false, time.Time{}},
		{"still listening", []TelemetryCoverageInterval{listening("")}, now.Add(-10 * time.Minute), true, time.Time{}},
		{"still listening, tail open", []TelemetryCoverageInterval{listening("")}, now.Add(-10*time.Minute + 1), false, now.Add(1)},
		{"still listening, before the lead", []TelemetryCoverageInterval{listening("")}, start.Add(time.Minute - 1), false, time.Time{}},
		{"tail open beside a closed interval that covers it", []TelemetryCoverageInterval{listening(stamp(end.Add(time.Hour))), listening("")}, now.Add(-time.Minute), true, time.Time{}},
		{"gap", []TelemetryCoverageInterval{listening(stamp(end)), gap}, gapStart.Add(time.Minute), false, time.Time{}},
		{"600 seconds before a gap", []TelemetryCoverageInterval{gap, listening(stamp(end))}, gapStart.Add(-10 * time.Minute), false, time.Time{}},
		{"earlier than that", []TelemetryCoverageInterval{gap, listening(stamp(end))}, gapStart.Add(-10*time.Minute - 1), true, time.Time{}},
		{"sixty seconds after a gap", []TelemetryCoverageInterval{gap, listening(stamp(end))}, gapEnd.Add(time.Minute), false, time.Time{}},
		{"later than that", []TelemetryCoverageInterval{gap, listening(stamp(end))}, gapEnd.Add(time.Minute + 1), true, time.Time{}},
		{"gap without an end", []TelemetryCoverageInterval{listening(stamp(end)), {Kind: "gap", StartedAt: stamp(gapStart), EndedAt: "unknown"}}, gapEnd.Add(time.Hour), false, time.Time{}},
		{"gap without a start", []TelemetryCoverageInterval{listening(stamp(end)), {Kind: "gap", StartedAt: "", EndedAt: stamp(gapEnd)}}, start.Add(2 * time.Minute), false, time.Time{}},
		{"no coverage", nil, start, false, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if heard, recheck := codexHeard(tc.coverage, tc.at, now); heard != tc.heard || !recheck.Equal(tc.recheck) {
				t.Errorf("heard %v recheck %v, want %v %v", heard, recheck, tc.heard, tc.recheck)
			}
		})
	}
}

// The first review runs ten minutes after receipt. A transcript record written
// after that receipt is then still inside the tail of the running listener,
// and must be looked at again without any new evidence.
func TestCodexRecountOnlineSuspectIsReviewedAgain(t *testing.T) {
	received := recountDay.Add(6 * time.Hour)
	first := received.Add(10 * time.Minute)
	pair := suspectPair(1, received, 3*time.Second)
	again := first.Add(3 * time.Second)
	got := planCodexRecount(recountPlan(recountThreadA, first, pair...))
	if len(got.suspects) != 1 || got.suspects[0].heard || got.decisions[0].hold != codexHoldSuspect || !got.due.Equal(again) {
		t.Fatalf("first review %+v, want due %v", got, again)
	}
	got = planCodexRecount(recountPlan(recountThreadA, again, pair...))
	if len(got.suspects) != 1 || !got.suspects[0].heard || !got.due.IsZero() {
		t.Fatalf("second review %+v", got)
	}

	// A stop recorded in between makes the loss explainable for good.
	in := recountPlan(recountThreadA, again, pair...)
	in.coverage[0].EndedAt = formatTelemetryTime(first)
	if got = planCodexRecount(in); got.suspects[0].heard || !got.due.IsZero() {
		t.Fatalf("after the listener stopped %+v", got)
	}

	// The earliest of several times is kept.
	early := recountPlan(recountThreadA, first, slices.Concat(pair, suspectPair(2, received.Add(-10*time.Second), 11*time.Second))...)
	if got = planCodexRecount(early); !got.due.Equal(first.Add(time.Second)) {
		t.Fatalf("due %v", got.due)
	}
}

func TestCodexRecountStops(t *testing.T) {
	at := recountDay.Add(6 * time.Hour)
	entries := func(n int, version string, heard bool) []codexSuspect {
		var out []codexSuspect
		for i := range n {
			out = append(out, codexSuspect{observation: fmt.Sprint(version, i), thread: recountThreadB, version: version, observed: at.Add(time.Duration(i) * time.Minute), recorded: at.Add(time.Duration(i) * time.Minute), heard: heard})
		}
		return out
	}
	spread := func(last time.Duration) []codexSuspect {
		out := entries(10, "v", true)
		out[9].observed = at.Add(last)
		// Order of processing is not order of occurrence.
		slices.Reverse(out)
		return out
	}
	for _, tc := range []struct {
		name     string
		suspects []codexSuspect
		want     []string
	}{
		{"nine", entries(9, "v", true), nil},
		{"ten", entries(10, "v", true), []string{"v"}},
		{"ten, one not heard", append(entries(9, "v", true), codexSuspect{version: "v", observed: at}), nil},
		{"nine of each version", append(entries(9, "v", true), entries(9, "w", true)...), nil},
		{"several versions", slices.Concat(entries(10, "z", true), entries(10, "y", true), entries(10, "x", true), entries(10, "w", true), entries(12, "v", true), entries(10, "u", true)),
			[]string{"u", "v", "w", "x", "y", "z"}},
		{"exactly seven days", spread(7 * 24 * time.Hour), []string{"v"}},
		{"more than seven days", spread(7*24*time.Hour + 1), nil},
		{"a later window", append(entries(10, "v", true), codexSuspect{version: "v", heard: true, observed: at.AddDate(0, 0, -30)}), []string{"v"}},
	} {
		if got := codexVersionsToStop(tc.suspects); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}

	// The tenth pair stops the version before the same review counts anything.
	now := at.Add(time.Hour)
	free := func(key, version string, output int64) *codexRecountBucket {
		o := recountObservation(key, recountThreadA, at.Add(-time.Hour), 0, codexObservationWaiting)
		o.version, o.usage.Output = version, output
		return &codexRecountBucket{observations: []codexRecountObservation{o}}
	}
	review := func(stored []codexSuspect, stops []codexRecountStop, rule int) (codexRecountPlan, []codexObservationDecision) {
		in := recountPlan(recountThreadA, now, append(suspectPair(1, at, 0), free("a", "0.180.0", 77), free("b", "0.181.0", 78))...)
		in.suspects, in.stops, in.rule = stored, stops, rule
		plan := planCodexRecount(in)
		return plan, plan.decisions[:2]
	}
	keep := func(key string) codexObservationDecision {
		return codexObservationDecision{key, codexObservationKeep, codexHoldStopped}
	}
	count := func(key string) codexObservationDecision {
		return codexObservationDecision{key, codexObservationCount, ""}
	}
	stop := codexRecountStop{"0.180.0", codexRepeatedMismatchReason}
	for _, tc := range []struct {
		name   string
		stored []codexSuspect
		stops  []codexRecountStop
		rule   int
		want   []codexObservationDecision
		added  []codexRecountStop
	}{
		{"nine pairs", entries(8, "0.180.0", true), nil, codexRecountRule, []codexObservationDecision{count("a"), count("b")}, nil},
		{"ten pairs", entries(9, "0.180.0", true), nil, codexRecountRule, []codexObservationDecision{keep("a"), count("b")}, []codexRecountStop{stop}},
		{"already stopped", entries(9, "0.180.0", true), []codexRecountStop{stop}, codexRecountRule, []codexObservationDecision{keep("a"), count("b")}, nil},
		{"stopped, suspects gone", nil, []codexRecountStop{stop}, codexRecountRule, []codexObservationDecision{keep("a"), count("b")}, nil},
		{"every version", nil, []codexRecountStop{{codexStopAll, codexResponseMismatchReason}}, codexRecountRule, []codexObservationDecision{keep("a"), keep("b")}, nil},
		{"newer rule", nil, nil, codexRecountRule + 1, []codexObservationDecision{keep("a"), keep("b")}, nil},
	} {
		if plan, got := review(tc.stored, tc.stops, tc.rule); !slices.Equal(got, tc.want) || !slices.Equal(plan.stops, tc.added) {
			t.Errorf("%s: %+v", tc.name, plan)
		}
	}
	t.Run("own stored suspects are not counted twice", func(t *testing.T) {
		stored := append(entries(8, "0.180.0", true), codexSuspect{observation: "o01", thread: recountMixedA, version: "0.180.0", observed: at, recorded: at, heard: true})
		if plan, _ := review(stored, nil, codexRecountRule); len(plan.stops) != 0 {
			t.Errorf("%+v", plan)
		}
	})
	t.Run("an earlier reason is kept", func(t *testing.T) {
		in := recountPlan(recountThreadA, now, free("a", "0.180.0", 77))
		in.gates[recountThreadA] = codexThreadGate{inventory: now, published: true, legacy: true}
		in.stops = []codexRecountStop{stop}
		if got := planCodexRecount(in); got.decisions[0].hold != codexHoldLegacy {
			t.Errorf("%+v", got)
		}
	})
	t.Run("transcripts are not stopped", func(t *testing.T) {
		b := &codexRecountBucket{observations: []codexRecountObservation{recountObservation("o", recountThreadA, at, 0, codexObservationWaiting)}}
		in := recountPlan(recountThreadA, now, b)
		in.stops = []codexRecountStop{{codexStopAll, codexResponseMismatchReason}}
		planCodexRecount(in)
		if got := b.settleLog(recountLog("d", recountThreadA, at, 0)); got.action != codexLogCount {
			t.Errorf("%+v", got)
		}
	})
}

// Two requests can each be lost on one side. They look like one request with
// different counts, are held, and ten of them stop the version, though both
// sides agree wherever both recorded a request. Holding back is the safe side.
func TestCodexRecountIndependentLossesAreHeld(t *testing.T) {
	at := recountDay.Add(6 * time.Hour)
	for _, complete := range []bool{false, true} {
		var buckets []*codexRecountBucket
		for i := range codexStopPairs {
			pair := suspectPair(i, at.Add(time.Duration(i)*time.Minute), time.Second)
			if log := pair[1].logs[0]; complete {
				o := recountObservation("late-"+log.digest, recountThreadA, at, 0, codexObservationWaiting)
				o.usage.Input = log.usage.Input
				pair[1].observations = append(pair[1].observations, o)
			}
			buckets = append(buckets, pair...)
		}
		got := planCodexRecount(recountPlan(recountThreadA, at.Add(time.Hour), buckets...))
		counted := slices.ContainsFunc(got.decisions, func(d codexObservationDecision) bool { return d.action == codexObservationCount })
		if len(got.suspects) == 0 != complete || len(got.stops) == 0 != complete || counted != complete {
			t.Errorf("other sides present %v: %+v", complete, got)
		}
	}
}

// Votes of other threads are stored. What they say about the listener is
// decided again on every use, because coverage changes after they are written.
func TestCodexRecountVotesFollowCoverage(t *testing.T) {
	stamp := formatTelemetryTime
	old, restart := recountDay.Add(6*time.Hour), recountDay.Add(12*time.Hour)
	at := restart.Add(time.Hour)
	now := at.Add(time.Hour)
	listening := func(from time.Time, to string) TelemetryCoverageInterval {
		return TelemetryCoverageInterval{Kind: "listening", StartedAt: stamp(from), EndedAt: to}
	}
	for _, tc := range []struct {
		name     string
		coverage []TelemetryCoverageInterval
		stopped  bool
	}{
		{"one listener", []TelemetryCoverageInterval{listening(recountDay, "")}, true},
		{"closed and restarted", []TelemetryCoverageInterval{listening(recountDay, stamp(restart)), listening(restart, "")}, true},
		{"the first listener crashed", []TelemetryCoverageInterval{listening(recountDay, "unknown"), listening(restart, "")}, false},
		{"it stopped before the last votes were safe", []TelemetryCoverageInterval{listening(recountDay, stamp(old.Add(12*time.Minute))), listening(restart, "")}, false},
		{"a gap was found", []TelemetryCoverageInterval{listening(recountDay, ""), {Kind: "gap", StartedAt: stamp(old), EndedAt: stamp(old.Add(time.Minute))}}, false},
	} {
		for _, stored := range []bool{true, false} {
			var votes []codexSuspect
			for i := range codexStopPairs - 1 {
				seen := old.Add(time.Duration(i) * time.Minute)
				votes = append(votes, codexSuspect{observation: fmt.Sprint("old", i), thread: recountThreadB, version: "0.180.0", observed: seen, recorded: seen.Add(time.Second), heard: stored})
			}
			in := recountPlan(recountThreadA, now, suspectPair(1, at, time.Second)...)
			in.coverage, in.suspects = tc.coverage, votes
			got := planCodexRecount(in)
			if len(got.suspects) != 1 || !got.suspects[0].heard || len(got.stops) != 0 != tc.stopped || len(got.refresh) != 0 {
				t.Errorf("%s, stored as heard %v: %+v", tc.name, stored, got)
			}
		}
	}
}

// Votes whose thread has new evidence neither stop a version nor let it
// continue. Threads that wait for each other must still come to an end.
func TestCodexRecountStaleVotes(t *testing.T) {
	at := recountDay.Add(6 * time.Hour)
	now := at.Add(2 * time.Hour)
	votes := func(thread string, n int, stale bool) (out []codexSuspect) {
		for i := range n {
			seen := at.Add(time.Duration(i) * time.Minute)
			out = append(out, codexSuspect{observation: thread + fmt.Sprint(i), thread: thread, version: "0.180.0", observed: seen, recorded: seen, stale: stale})
		}
		return out
	}
	unrelated := codexSuspect{observation: "x", thread: "8199b283-4635-4e6a-acb0-be35e3af26dd", version: "0.179.0", observed: at, recorded: at, stale: true}
	stop := codexRecountStop{"0.180.0", codexRepeatedMismatchReason}
	for _, tc := range []struct {
		name    string
		stored  []codexSuspect
		stops   []codexRecountStop
		hold    codexHold
		refresh []string
	}{
		{"they decide", slices.Concat(votes(recountThreadC, 5, true), votes(strings.ToUpper(recountThreadB), 4, true)), nil, codexHoldVotes, []string{recountThreadB, recountThreadC}},
		{"only the stale ones of the version are reviewed", append(slices.Concat(votes(recountThreadC, 5, true), votes(recountThreadB, 4, false)), unrelated), nil, codexHoldVotes, []string{recountThreadC}},
		{"too few either way", votes(recountThreadC, 8, true), nil, "", nil},
		{"enough without them", slices.Concat(votes(recountThreadC, 9, false), votes(recountThreadB, 1, true)), nil, codexHoldStopped, nil},
		{"stopped already", votes(recountThreadC, 9, true), []codexRecountStop{stop}, codexHoldStopped, nil},
	} {
		// One pair, and one observation of each version nothing speaks against.
		buckets := suspectPair(1, at, 0)
		for i, version := range []string{"0.180.0", "0.181.0"} {
			o := recountObservation(version, recountThreadA, at.Add(-time.Hour), 0, codexObservationWaiting)
			o.version, o.usage.Output = version, int64(70+i)
			buckets = append(buckets, &codexRecountBucket{observations: []codexRecountObservation{o}})
		}
		in := recountPlan(recountThreadA, now, buckets...)
		in.suspects, in.stops = tc.stored, tc.stops
		got := planCodexRecount(in)
		want := codexObservationDecision{"0.180.0", codexObservationKeep, tc.hold}
		if tc.hold == "" {
			want.action = codexObservationCount
		}
		if got.decisions[0] != want || got.decisions[1].action != codexObservationCount || !slices.Equal(got.refresh, tc.refresh) || len(got.stops) != 0 != (tc.hold == codexHoldStopped && tc.stops == nil) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}

	// Every thread has new evidence and waits for the votes of the others. The
	// caller stores what a review found, marks it current, and reviews the
	// threads that still wait once more.
	threads := []string{recountThreadA, recountThreadB, recountThreadC}
	for _, matched := range []bool{false, true} {
		buckets := map[string][]*codexRecountBucket{}
		var stored []codexSuspect
		for n, thread := range threads {
			for i := range 5 {
				pair := suspectPair(10*n+i, at.Add(time.Duration(i)*time.Minute), 0)
				pair[0].observations[0].thread, pair[1].logs[0].thread = thread, thread
				if log := pair[1].logs[0]; matched {
					// The new evidence is the telemetry of the transcripts.
					o := recountObservation("late-"+log.digest, thread, at, 0, codexObservationWaiting)
					o.usage.Input = log.usage.Input
					pair[1].observations = append(pair[1].observations, o)
				}
				buckets[thread] = append(buckets[thread], pair...)
			}
			free := recountObservation("free-"+thread, thread, at.Add(-time.Hour), 0, codexObservationWaiting)
			free.usage.Output = 77
			buckets[thread] = append(buckets[thread], &codexRecountBucket{observations: []codexRecountObservation{free}})
			stored = append(stored, votes(thread, 5, true)...)
		}
		var stops []codexRecountStop
		waiting, counted, reviews := slices.Clone(threads), 0, 0
		for len(waiting) > 0 {
			if reviews++; reviews > 2*len(threads) {
				t.Fatalf("matched %v: still waiting for %v", matched, waiting)
			}
			thread := waiting[0]
			waiting = waiting[1:]
			in := recountPlan(thread, now, buckets[thread]...)
			in.suspects, in.stops = stored, stops
			plan := planCodexRecount(in)
			stored = append(slices.DeleteFunc(slices.Clone(stored), func(s codexSuspect) bool { return s.thread == thread }), plan.suspects...)
			stops = append(stops, plan.stops...)
			for _, d := range plan.decisions {
				if d.action == codexObservationCount {
					counted++
				}
			}
			if len(plan.refresh) != 0 {
				if slices.ContainsFunc(plan.refresh, func(id string) bool { return !slices.Contains(waiting, id) }) {
					t.Fatalf("matched %v: %s waits for a thread that was reviewed: %v", matched, thread, plan.refresh)
				}
				waiting = append(waiting, thread)
			}
		}
		// Unmatched, all fifteen stand and nothing may be counted. Matched, all
		// are gone, and each thread counts its five and the free one.
		if want := map[bool]int{false: 0, true: 18}[matched]; counted != want || slices.Contains(stops, stop) == matched {
			t.Errorf("matched %v: counted %d, want %d, stops %v", matched, counted, want, stops)
		}
	}
}

func TestCodexResponseMismatch(t *testing.T) {
	observation := telemetryExecution{source: "receiver", response: "response", vector: recountUsage(recountDay, 100, 0, 10)}
	fact := RolloutExecution{ResponseDigest: telemetryResponseDigest("response"), UsageEvidenceVector: recountUsage(recountDay, 100, 0, 10)}
	for _, tc := range []struct {
		name   string
		change func(o *telemetryExecution, f *RolloutExecution)
		want   bool
	}{
		{"equal", func(*telemetryExecution, *RolloutExecution) {}, false},
		{"input", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Input++ }, true},
		{"output", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Output++ }, true},
		{"equal totals", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Input++; o.vector.Output-- }, true},
		{"other columns", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.CachedInput++; o.vector.Model = "x" }, false},
		{"imported", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Input++; o.source = "import" }, false},
		{"another response", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Input++; o.response = "other" }, false},
		{"no response", func(o *telemetryExecution, f *RolloutExecution) {
			o.vector.Input++
			o.response, f.ResponseDigest = "", ""
		}, false},
		{"empty observation", func(o *telemetryExecution, _ *RolloutExecution) { o.vector.Input, o.vector.Output = 0, 0 }, false},
		{"empty execution", func(_ *telemetryExecution, f *RolloutExecution) { f.Input, f.Output = 0, 0 }, false},
	} {
		o, f := observation, fact
		tc.change(&o, &f)
		if got := codexResponseMismatch(o, f); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
