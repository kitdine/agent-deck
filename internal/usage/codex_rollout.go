package usage

import (
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

const (
	codexExecution = "execution"
	codexGuardian  = "guardian"
	codexRawProof  = "raw_proof"
)

// The rollout protocol reports inclusive input and output. Keep reasoning and
// total for representation matching, without billing either a second time.
type codexTokenVector struct {
	Input, Cached, Output, CacheWrite, Reasoning, Total int64
}

func readCodexVector(raw map[string]any, exact bool) (codexTokenVector, bool) {
	names := [...]string{"input_tokens", "cached_input_tokens", "output_tokens", "cache_write_input_tokens", "reasoning_output_tokens", "total_tokens"}
	var counts [len(names)]int64
	if raw == nil {
		return codexTokenVector{}, false
	}
	if exact && (requestCount(raw, names[0]) == nil || requestCount(raw, names[2]) == nil) {
		return codexTokenVector{}, false
	}
	for i, name := range names {
		if raw[name] == nil {
			continue
		}
		count := requestCount(raw, name)
		if count == nil {
			return codexTokenVector{}, false
		}
		counts[i] = *count
	}
	v := codexTokenVector{counts[0], counts[1], counts[2], counts[3], counts[4], counts[5]}
	return v, !exact || v.Cached <= v.Input && v.Reasoning <= v.Output
}

func (v codexTokenVector) tokens() map[string]int64 {
	return map[string]int64{
		"input_tokens": v.Input, "cached_input_tokens": v.Cached,
		"output_tokens": v.Output, "cache_write_tokens": v.CacheWrite,
	}
}

func (v codexTokenVector) matchesAdmitted(t map[string]int64) bool {
	return v.Input == t["input_tokens"] && v.Cached == t["cached_input_tokens"] &&
		v.Output == t["output_tokens"] && v.CacheWrite == t["cache_write_tokens"]
}

// A multi-response proof cannot infer missing components from a total.
func (v codexTokenVector) complete(raw map[string]any) bool {
	return raw["input_tokens"] != nil && raw["cached_input_tokens"] != nil &&
		raw["output_tokens"] != nil && raw["cache_write_input_tokens"] != nil &&
		raw["reasoning_output_tokens"] != nil && raw["total_tokens"] != nil &&
		v.Cached <= v.Input && v.Reasoning <= v.Output && v.Total == v.Input+v.Output
}

func (v codexTokenVector) plus(u codexTokenVector) codexTokenVector {
	return codexTokenVector{
		Input: v.Input + u.Input, Cached: v.Cached + u.Cached, Output: v.Output + u.Output,
		CacheWrite: v.CacheWrite + u.CacheWrite, Reasoning: v.Reasoning + u.Reasoning, Total: v.Total + u.Total,
	}
}

// These values are kept in the private source cursor for a replay report.
// They count source records and are never used as invocation counts.
type codexRolloutCounts struct {
	InheritedLegacy, InheritedExact, LegacyWithoutTurn, AmbiguousCompaction int
}

type codexRolloutCursor struct {
	Meta         ingest.CodexRolloutMeta `json:"meta"`
	Ordinal      int64                   `json:"ordinal"`
	Opening      bool                    `json:"opening,omitempty"`
	OpeningTurn  string                  `json:"opening_turn,omitempty"`
	OpeningFresh bool                    `json:"opening_fresh,omitempty"`
	OpeningGap   *codexOpeningGap        `json:"opening_gap,omitempty"`
	NativeTail   *codexNativeTail        `json:"native_tail,omitempty"`
	LegacyTail   *codexLegacyTail        `json:"legacy_tail,omitempty"`
	// A context can arrive after any number of later native responses.
	PendingContext         []string `json:"pending_context_digests,omitempty"`
	PendingContextOverflow bool     `json:"pending_context_overflow,omitempty"`
	// OrdinalPending marks a fork whose opening closed on a startup of its
	// own second while the declared ordinal still lies ahead and nothing
	// before it has shown the ordinal to be a later stamp.
	OrdinalPending     bool               `json:"ordinal_pending,omitempty"`
	CompactTail        *codexTokenVector  `json:"compact_tail,omitempty"`
	RawProofs          []string           `json:"raw_proof_digests,omitempty"`
	ProofOverflow      bool               `json:"raw_proof_overflow,omitempty"`
	Counts             codexRolloutCounts `json:"counts"`
	LocalStartFloor    int64              `json:"local_start_floor,omitempty"`
	LocalClockConflict bool               `json:"local_clock_conflict,omitempty"`
	LocalTurn          *codexLocalTurn    `json:"local_turn,omitempty"`
}

// This source evidence keeps unverified legacy candidates recoverable without
// treating their recorded deltas as session or global usage.
type codexOpeningGap struct {
	Records     int64    `json:"records"`
	Input       int64    `json:"input"`
	Cached      int64    `json:"cached"`
	Output      int64    `json:"output"`
	CacheWrite  int64    `json:"cache_write"`
	FirstOffset int64    `json:"first_offset"`
	LastOffset  int64    `json:"last_offset"`
	Turns       []string `json:"turn_digests,omitempty"`
}

// Only the last response can still accept a forward pair. The last admitted
// legacy candidate after that response is enough to verify an old-first pair.
// Digests, normalized usage and locators are sufficient across a checkpoint.
type codexNativeTail struct {
	Digest, Turn string
	Offset       int64
	Usage        codexTokenVector
	Cumulative   *codexTokenVector
	AwaitingOld  bool
}

const maxCodexPendingContexts = 8

func (c *codexRolloutCursor) rememberPendingContext(turn string) {
	digest := hash([]byte(turn))
	if slices.Contains(c.PendingContext, digest) {
		return
	}
	if len(c.PendingContext) == maxCodexPendingContexts {
		c.PendingContextOverflow = true
		return
	}
	c.PendingContext = append(c.PendingContext, digest)
}

type codexLegacyTail struct {
	Turn         string
	Offset       int64
	Usage, Total codexTokenVector
}

type codexTailPair struct {
	Digest, Model, LegacyKey string
	Offset, LegacyOffset     int64
	Corroborated             bool
}

type codexInputRecord struct {
	value  map[string]any
	offset int64
}

// codexSourceReducer runs in the captured range, before tools and work
// signals can be emitted. It holds the possible local startup in memory;
// the checkpoint contains only its unresolved status.
type codexLocalStart struct {
	At      int64 `json:"started_at"`
	Offset  int64 `json:"start_offset"`
	Context int64 `json:"context_offset"`
}

type codexLocalTurn struct {
	Turn string `json:"turn"`
	codexLocalStart
}

func (p codexLocalStart) bound(offset int64) int64 {
	if p.At == 0 || p.Context <= p.Offset || p.Context >= offset {
		return 0
	}
	return p.At
}

type codexSourceReducer struct {
	state       *parseState
	path        string
	fromCursor  bool
	revisit     bool
	replay      codexReplayEvidence
	batchAt     string
	startTurn   string
	startFresh  bool
	startLocal  bool
	startProved bool
	historical  bool
	counted     bool
	leftReplay  bool
	sameBatch   bool
	seenContext bool
	lastContext int64
	opening     []codexInputRecord
	exact       []codexExactObservation
	legacy      []codexLegacyObservation
	compactions []codexCompaction
	contexts    map[string]codexTurnEvidence
	tailPair    *codexTailPair

	// These proofs are local to a capture, never an unbounded cursor tail.
	seenExecutions        map[string]bool
	intervalBase          *codexTokenVector
	intervalStart         int
	localStarts           map[string]codexLocalStart
	legacyExecutionStarts map[string]int64
	// sessions holds the session every session_meta of this capture names,
	// copied ones included. Older revisions charged later records to it.
	sessions map[string]bool
}

// A reread of the whole source starts from what the abandoned pass learned.
// Neither fact can be known before the records that establish it are read.
type codexReplayEvidence struct {
	// openingProofs maps a turn of the withheld opening to the owner response
	// that later proved it local.
	openingProofs map[string]int64
	// ordinalBinding is set once the source holds the record its meta declares
	// as the start of own history and nothing before that record proves
	// earlier own work. The declaration then decides the prefix.
	ordinalBinding bool
	// reread marks a pass started by such evidence, as opposed to a rebuild
	// or a parser upgrade.
	reread bool
}

type codexTurnEvidence struct {
	model, rootTurn string
	index           int
	pricing         codexPricingCursor
}

type codexExactObservation struct {
	digest      string
	candidate   codexResponseCandidate
	cumulative  *codexTokenVector
	context     codexTurnEvidence
	intervalEnd bool
}

type codexLegacyObservation struct {
	event      Event
	usage      codexTokenVector
	matches    bool
	total      *codexTokenVector
	localStart int64
}

type codexCompaction struct {
	digest string
	offset int64
}

func codexPayload(v map[string]any) map[string]any {
	p, _ := v["payload"].(map[string]any)
	return p
}

func codexEventType(v map[string]any, typ string) bool {
	return v["type"] == "event_msg" && codexPayload(v)["type"] == typ
}

func codexTime(at string) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (c *codexSourceReducer) accept(v map[string]any, offset int64, emit func(map[string]any, int64)) {
	cursor := &c.state.codexRollout
	ordinal := cursor.Ordinal
	cursor.Ordinal++
	p := codexPayload(v)
	typ := stringValue(v, "type")
	if typ == "session_meta" || typ == "turn_context" || typ == "compacted" ||
		codexEventType(v, "task_started") || codexEventType(v, "task_complete") || codexEventType(v, "turn_aborted") {
		c.intervalBase = nil
	}
	if typ == "session_meta" {
		if c.sessions == nil {
			c.sessions = make(map[string]bool)
		}
		session := stringValue(p, "session_id")
		if session == "" {
			session = stringValue(p, "id")
		}
		c.sessions[session] = true
		if cursor.Meta.Owner == "" {
			meta := ingest.ReadCodexRolloutMeta(p)
			if meta.Owner != "" {
				meta.CreatedAt = codexTime(meta.CreatedAt)
				if meta.CreatedAt == "" {
					meta.CreatedAt = codexTime(stringValue(v, "timestamp"))
				}
				cursor.Meta = meta
				// The ordinal declares where this thread's own history starts.
				// Codex writes it when it creates a child with inherited
				// context, and its rollout migration stamps the record count
				// on an older child whose own work is already in the file.
				// The source has to hold the declared record, and show no
				// sign of the stamp, before the ordinal decides the prefix.
				cursor.Opening = !meta.HistoryBase && (meta.ForkedFrom != "" || meta.Parent != "" ||
					meta.OwnOrdinal != nil && *meta.OwnOrdinal > 1)
				emit(v, offset)
			}
		}
		return
	}
	if cursor.Meta.Owner == "" {
		return
	}
	own := cursor.Meta.OwnOrdinal
	ownedTurn := codexOwnedResponseTurn(v, p, cursor.Meta.Owner)
	startup := codexEventType(v, "task_started")
	counted := codexEventType(v, "token_count")
	if counted && cursor.Opening {
		c.counted = true
	}
	if cursor.OrdinalPending && own != nil {
		// A fork's same-second startup closed the opening by shape, ahead of
		// the declared ordinal. The ordinal is a later stamp when anything
		// before it cannot be inherited context: a token count, which Codex
		// strips from the context a paginated fork inherits, a startup after
		// the fork's own second, or a request of the thread itself.
		switch {
		case ordinal >= *own:
			c.replay.ordinalBinding, c.revisit = true, true
			return
		case counted || ownedTurn != "" || startup && codexFreshStartup(p, cursor.Meta.CreatedAt):
			cursor.OrdinalPending = false
		}
	}
	// Native thread IDs on copied requests and settings survive the copy.
	// They are useful even when a fork no longer has its original rollout.
	if id := ingest.CodexThreadID(p["thread_id"]); id != "" && id != cursor.Meta.Owner &&
		(typ == "token_usage_record" || codexEventType(v, "thread_settings_applied") || cursor.Opening) {
		c.intervalBase = nil
		c.inherited(cursor, v)
		return
	}
	if !cursor.Opening {
		emit(v, offset)
		return
	}
	forked := cursor.Meta.ForkedFrom != ""
	if own != nil && ordinal >= *own {
		// The declared start of own history closes whatever is still withheld.
		if c.fromCursor {
			c.revisit = true
			return
		}
		if forked && c.counted {
			// A stamped ordinal still means the thread wrote everything from
			// here on. It settles nothing before it: the records withheld so
			// far end as they would at the next startup, and an unresolved
			// gap stays reported.
			c.discardOpening(cursor, c.historical || c.startLocal && !c.startProved)
		} else {
			c.discardOpening(cursor, true)
			if gap := cursor.OpeningGap; gap != nil {
				cursor.Counts.InheritedLegacy += int(gap.Records)
				cursor.OpeningGap = nil
			}
		}
		cursor.Opening = false
		cursor.OpeningTurn, cursor.OpeningFresh = "", false
		emit(v, offset)
		return
	}
	if c.replay.ordinalBinding && own != nil {
		c.inherited(cursor, v)
		return
	}
	turn := ingest.CodexRecordID(p["turn_id"])
	if c.fromCursor {
		// An ordinary spawn can keep accumulating uncertain records at the
		// cursor. Only a newly evidenced boundary needs the withheld records
		// again, along with their original turn and tool ordering.
		if ownedTurn != "" && ownedTurn != cursor.OpeningTurn {
			c.noteOpeningProof(ownedTurn, offset)
		}
		if ownedTurn != "" || forked ||
			startup && codexLocalStartup(p, cursor.Meta.CreatedAt) ||
			typ == "turn_context" && cursor.OpeningFresh && turn == cursor.OpeningTurn {
			c.revisit = true
		} else {
			if startup {
				cursor.OpeningTurn = turn
				cursor.OpeningFresh = false
			}
			c.unresolvedOpening(v, offset, cursor.OpeningTurn)
		}
		return
	}
	at := codexTime(stringValue(v, "timestamp"))
	if c.batchAt == "" {
		c.batchAt = at
		c.sameBatch = at != ""
	}
	if ownedTurn != "" {
		c.finishOpening(cursor, ownedTurn == c.startTurn && !c.historical, emit)
		emit(v, offset)
		return
	}
	if startup {
		// The old fork writer wraps copied history in a startup of the fork's
		// own second that never gets a context. Reaching the next startup
		// without one settles the wrapped records as copies. A sequence that
		// had its context and shares one instant with this startup was
		// replayed in the same batch.
		c.leftReplay = forked && c.startTurn != "" && c.seenContext && c.sameBatch && at == c.batchAt
		c.discardOpening(cursor, c.historical || c.leftReplay || forked && c.startLocal && !c.startProved)
		c.startTurn = turn
		c.seenContext = false
		_, c.startProved = c.replay.openingProofs[turn]
		c.startLocal = codexLocalStartup(p, cursor.Meta.CreatedAt)
		c.startFresh = codexFreshStartup(p, cursor.Meta.CreatedAt)
		c.historical = forked && codexOlderStartup(p, cursor.Meta.CreatedAt)
		if !forked && c.startLocal {
			// Without a fork marker the rollout replays no lifecycle. A
			// startup at or after the thread's creation is its own.
			c.finishOpening(cursor, true, emit)
			emit(v, offset)
			return
		}
	}
	if c.historical {
		c.inherited(cursor, v)
		return
	}
	if c.startTurn == "" {
		c.unresolvedOpening(v, offset, "")
		return
	}
	if typ == "turn_context" && turn == c.startTurn {
		c.seenContext = true
	}
	// A fork can replay its parent's lifecycle records. A startup not older
	// than the fork begins local work once its own context follows. Record
	// timestamps take no part in that: the old writer restamps the whole file.
	accepted := c.startProved || forked && c.startLocal
	if forked && !c.startLocal {
		// A startup without a start time cannot be dated. It is accepted after
		// a replayed sequence once the records move past the batch instant.
		accepted = accepted || c.leftReplay && laterCodexTime(at, c.batchAt) && !laterCodexTime(cursor.Meta.CreatedAt, at)
	}
	if c.seenContext && accepted {
		c.finishOpening(cursor, true, emit)
		cursor.OrdinalPending = forked && own != nil && !c.startProved && !c.startFresh && !c.counted
		emit(v, offset)
		return
	}
	if at != "" && at != c.batchAt {
		c.sameBatch = false
	}
	if len(c.opening) == 1024 {
		c.discardOpening(cursor, false)
		c.startTurn, c.seenContext = "", false
		c.unresolvedOpening(v, offset, "")
		return
	}
	c.opening = append(c.opening, codexInputRecord{v, offset})
}

func codexOwnedResponseTurn(v, p map[string]any, owner string) string {
	if v["type"] != "token_usage_record" || ingest.CodexThreadID(p["thread_id"]) != owner ||
		codexDigest(p["response_id"]) == "" || codexTime(stringValue(v, "timestamp")) == "" {
		return ""
	}
	usage, _ := p["usage"].(map[string]any)
	if _, valid := readCodexVector(usage, true); !valid {
		return ""
	}
	return ingest.CodexRecordID(p["turn_id"])
}

func codexFreshStartup(p map[string]any, createdAt string) bool {
	started := requestCount(p, "started_at")
	created, err := time.Parse(time.RFC3339Nano, createdAt)
	return err == nil && started != nil && *started > created.Unix()
}

// started_at has one-second resolution. A turn begun in the creation second
// compares equal to it.
func codexLocalStartup(p map[string]any, createdAt string) bool {
	started := requestCount(p, "started_at")
	created, err := time.Parse(time.RFC3339Nano, createdAt)
	return err == nil && started != nil && *started >= created.Unix()
}

func codexOlderStartup(p map[string]any, createdAt string) bool {
	started := requestCount(p, "started_at")
	created, err := time.Parse(time.RFC3339Nano, createdAt)
	return err == nil && started != nil && *started < created.Unix()
}

func laterCodexTime(a, b string) bool {
	x, xErr := time.Parse(time.RFC3339Nano, a)
	y, yErr := time.Parse(time.RFC3339Nano, b)
	return xErr == nil && yErr == nil && x.After(y)
}

func (c *codexSourceReducer) discardOpening(cursor *codexRolloutCursor, inherited bool) {
	for _, r := range c.opening {
		if inherited {
			c.inherited(cursor, r.value)
		} else {
			c.unresolvedOpening(r.value, r.offset, c.startTurn)
		}
	}
	clear(c.opening)
	c.opening = c.opening[:0]
}

func (c *codexSourceReducer) finishOpening(cursor *codexRolloutCursor, local bool, emit func(map[string]any, int64)) {
	cursor.Opening = false
	cursor.OpeningTurn, cursor.OpeningFresh = "", false
	if local {
		for _, r := range c.opening {
			emit(r.value, r.offset)
		}
		clear(c.opening)
		c.opening = nil
	} else {
		c.discardOpening(cursor, c.historical)
	}
}

func (c *codexSourceReducer) unresolvedOpening(v map[string]any, offset int64, turn string) {
	if !codexEventType(v, "token_count") {
		return
	}
	info, _ := codexPayload(v)["info"].(map[string]any)
	tokens, ok := codexUsageDelta(c.state, info["last_token_usage"], info["total_token_usage"])
	input, cached, output, write := tokens["input_tokens"], tokens["cached_input_tokens"], tokens["output_tokens"], tokens["cache_write_tokens"]
	if !ok || input == 0 && cached == 0 && output == 0 && write == 0 {
		return
	}
	cursor := &c.state.codexRollout
	if cursor.OpeningGap == nil {
		cursor.OpeningGap = &codexOpeningGap{FirstOffset: offset}
	}
	gap := cursor.OpeningGap
	gap.Records++
	gap.Input, gap.Cached, gap.Output, gap.CacheWrite = gap.Input+input, gap.Cached+cached, gap.Output+output, gap.CacheWrite+write
	gap.LastOffset = offset
	if turn != "" {
		digest := hash([]byte(turn))
		if len(gap.Turns) < 16 && !slices.Contains(gap.Turns, digest) {
			gap.Turns = append(gap.Turns, digest)
		}
	}
}

func (c *codexSourceReducer) inherited(cursor *codexRolloutCursor, v map[string]any) {
	switch {
	case codexEventType(v, "token_count"):
		cursor.Counts.InheritedLegacy++
		info, _ := codexPayload(v)["info"].(map[string]any)
		// The legacy producer may continue its cumulative counter after a
		// copied prefix. Only the counter crosses this boundary.
		if total, ok := tokenUsage(info["total_token_usage"]); ok {
			c.state.codexCumulative[c.state.session] = total
		}
	case v["type"] == "token_usage_record", codexEventType(v, "raw_response_completed"):
		cursor.Counts.InheritedExact++
	}
}

func codexDigest(raw any) string {
	id, _ := raw.(string)
	if ingest.CodexRecordID(id) == "" {
		return ""
	}
	return hash([]byte(id))
}

// observe reports whether the native parser accepted a usage record that
// the legacy parser does not recognize.
func (c *codexSourceReducer) observe(v map[string]any, offset int64, e Event) bool {
	p := codexPayload(v)
	cursor := &c.state.codexRollout
	if c.localStarts == nil && c.fromCursor && cursor.LocalTurn != nil {
		c.localStarts = map[string]codexLocalStart{cursor.LocalTurn.Turn: cursor.LocalTurn.codexLocalStart}
	}
	switch {
	case codexEventType(v, "task_started"):
		turn := ingest.CodexRecordID(p["turn_id"])
		if started := requestCount(p, "started_at"); turn != "" && started != nil && *started > 0 {
			if c.localStarts == nil {
				c.localStarts = make(map[string]codexLocalStart)
			}
			if old := c.localStarts[turn]; *started < cursor.LocalStartFloor || old.At != 0 && old.At != *started {
				cursor.LocalClockConflict = true
			}
			opening := codexLocalStart{At: *started, Offset: offset}
			c.localStarts[turn] = opening
			cursor.LocalTurn = &codexLocalTurn{Turn: turn, codexLocalStart: opening}
			cursor.LocalStartFloor = max(cursor.LocalStartFloor, *started)
		}
	case v["type"] == "turn_context":
		c.lastContext = offset
		turn := c.state.turn
		if turn != "" {
			if opening, ok := c.localStarts[turn]; ok {
				if opening.Context == 0 {
					opening.Context = offset
				}
				c.localStarts[turn] = opening
				cursor.LocalTurn = &codexLocalTurn{Turn: turn, codexLocalStart: opening}
			} else {
				cursor.LocalTurn = nil
			}
			if c.contexts == nil {
				c.contexts = make(map[string]codexTurnEvidence)
			}
			c.contexts[turn] = codexTurnEvidence{c.state.model, ingest.CodexRecordID(p["root_turn_id"]), c.state.turnIndex, c.state.codexPricing}
			if c.fromCursor && len(cursor.PendingContext) > 0 && slices.Contains(cursor.PendingContext, hash([]byte(turn))) {
				c.revisit = true
			}
		}
	case v["type"] == "token_usage_record", codexEventType(v, "raw_response_completed"):
		admitted := c.observeExact(v, p, offset)
		// A parent's Guardian record is usage, but it cannot extend the
		// execution thread's cumulative interval.
		if !admitted || v["type"] != "token_usage_record" {
			c.intervalBase = nil
		}
		return admitted
	case v["type"] == "compacted":
		if digest := codexDigest(p["compaction_response_id"]); digest != "" {
			c.compactions = append(c.compactions, codexCompaction{digest, offset})
			// An anchor naming a response outside this suffix can change which
			// already-published representation wins.
			if c.fromCursor && !slices.ContainsFunc(c.exact, func(o codexExactObservation) bool {
				return o.digest == digest && o.candidate.Kind == codexExecution
			}) {
				c.revisit = true
			}
		}
	case codexEventType(v, "token_count"):
		info, _ := p["info"].(map[string]any)
		last, _ := info["last_token_usage"].(map[string]any)
		total, _ := info["total_token_usage"].(map[string]any)
		counts, hasTotal := readCodexVector(total, false)
		var base *codexTokenVector
		if hasTotal && counts.complete(total) && c.state.turn != "" && c.state.model != "" {
			base = &counts
		}
		previous, start := c.intervalBase, c.intervalStart
		c.intervalBase, c.intervalStart = base, len(c.exact)
		if e.Key == "" {
			if c.state.turn == "" && p["info"] != nil {
				cursor.Counts.LegacyWithoutTurn++
			}
			return false
		}
		vec, valid := readCodexVector(last, false)
		o := codexLegacyObservation{event: e, usage: vec, matches: valid && vec.matchesAdmitted(e.Tokens)}
		if o.matches && last["input_tokens"] != nil && last["output_tokens"] != nil && c.state.codexRollout.Meta.Owner != "" {
			o.localStart = c.localStarts[e.EventID].bound(offset)
		}
		if hasTotal {
			o.total = &counts
		}
		if !o.matches && valid && base != nil && vec.complete(last) && c.coveredInterval(previous, start, o) {
			break
		}
		c.legacy = append(c.legacy, o)
	}
	return false
}

// Guardian can reconsider a denial inside the sampling loop. Each response
// is recorded immediately, but only the final one emits a legacy snapshot.
// Require an unbroken chain from the preceding legacy endpoint through every
// native endpoint. Never subtract a partial overlap from a legacy delta.
func (c *codexSourceReducer) coveredInterval(base *codexTokenVector, start int, old codexLegacyObservation) bool {
	turn := old.event.EventID
	delta := old.event.Tokens
	if delta["input_tokens"] < old.usage.Input || delta["cached_input_tokens"] < old.usage.Cached ||
		delta["output_tokens"] < old.usage.Output || delta["cache_write_tokens"] < old.usage.CacheWrite {
		return false
	}
	if len(c.exact) == 0 {
		tail := c.state.codexRollout.NativeTail
		if c.fromCursor && tail != nil && tail.AwaitingOld && tail.Turn == turn &&
			tail.Usage == old.usage && tail.Cumulative != nil && *tail.Cumulative == *old.total {
			c.revisit = true
		}
		return false
	}
	last := &c.exact[len(c.exact)-1]
	if last.candidate.Kind != codexExecution || last.candidate.Turn != turn ||
		*last.candidate.Usage != old.usage || last.cumulative == nil || *last.cumulative != *old.total {
		return false
	}
	if c.fromCursor {
		// Recover earlier identities and all six baseline components before
		// dropping anything. The checkpoint retains only the last execution.
		c.revisit = true
		return false
	}
	if base == nil || len(c.exact)-start < 2 {
		return false
	}
	var sum codexTokenVector
	for _, o := range c.exact[start:] {
		r := o.candidate
		sum = sum.plus(*r.Usage)
		if r.Kind != codexExecution || r.Turn != turn || r.Usage.Total == 0 ||
			o.cumulative == nil || base.plus(sum) != *o.cumulative {
			return false
		}
	}
	if !sum.matchesAdmitted(delta) {
		return false
	}
	last.intervalEnd = true
	return true
}

func (c *codexSourceReducer) observeExact(v, p map[string]any, offset int64) bool {
	digest := codexDigest(p["response_id"])
	at := codexTime(stringValue(v, "timestamp"))
	if digest == "" || at == "" {
		return false
	}
	meta := c.state.codexRollout.Meta
	r := codexResponseCandidate{
		Source: c.path, Offset: offset, Thread: meta.Owner, At: at,
		Role: meta.Role, Kind: codexExecution,
	}
	raw, _ := p["usage"].(map[string]any)
	var cumulative *codexTokenVector
	if v["type"] == "token_usage_record" {
		if ingest.CodexThreadID(p["thread_id"]) != meta.Owner {
			return false
		}
		r.Turn = ingest.CodexRecordID(p["turn_id"])
		r.RootTurn = ingest.CodexRecordID(p["root_turn_id"])
		// A root turn belongs to session_id, not necessarily the immediate
		// parent. Only use it as the request link for a direct root parent.
		if meta.Role == "guardian" && meta.Parent != "" && meta.Parent == meta.RootThread &&
			ingest.CodexThreadID(p["session_id"]) == meta.Parent {
			r.Requester = meta.Parent
		}
		if cursor := c.state.codexRollout; c.fromCursor && (cursor.ProofOverflow || slices.Contains(cursor.RawProofs, digest)) {
			c.revisit = true
		}
		r.Model = codexModel(p["model"])
		threadUsage, _ := p["thread_token_usage"].(map[string]any)
		if total, ok := readCodexVector(threadUsage, false); ok {
			cumulative = &total
		}
	} else {
		raw, _ = p["token_usage"].(map[string]any)
		guardian, _ := p["guardian"].(map[string]any)
		if guardian != nil {
			r.Kind, r.Turn, r.Requester = codexGuardian, ingest.CodexRecordID(guardian["parent_turn_id"]), meta.Owner
			r.Model = codexModel(guardian["model"])
		} else {
			// Ordinary raw responses are corroboration only, from the
			// verified local execution context of the same rollout.
			r.Kind, r.Turn = codexRawProof, c.state.turn
		}
	}
	if r.Turn == "" {
		return false
	}
	if vec, ok := readCodexVector(raw, true); ok {
		r.Usage = &vec
		r.Facts = codexRequestFacts(raw, vec.tokens(), at, c.state.codexProducerVersion)
	}
	if r.Usage == nil {
		return false
	}
	if r.Kind == codexExecution {
		if c.seenExecutions == nil {
			c.seenExecutions = make(map[string]bool)
		}
		if c.intervalBase != nil {
			threadUsage, _ := p["thread_token_usage"].(map[string]any)
			if c.seenExecutions[digest] || meta.RootThread == "" ||
				r.Turn != c.state.turn || r.RootTurn == "" || r.RootTurn != c.contexts[r.Turn].rootTurn ||
				ingest.CodexThreadID(p["session_id"]) != meta.RootThread || !r.Usage.complete(raw) ||
				cumulative == nil || !cumulative.complete(threadUsage) {
				c.intervalBase = nil
			}
		}
		c.seenExecutions[digest] = true
		c.noteOpeningProof(r.Turn, offset)
	}
	var ctx codexTurnEvidence
	if r.Kind == codexExecution {
		if c.state.turn == r.Turn {
			c.state.codexOutput = true
			ctx = codexTurnEvidence{c.state.model, "", c.state.turnIndex, c.state.codexPricing}
		} else if earlier, ok := c.contexts[r.Turn]; ok {
			ctx = earlier
		} else {
			ctx.pricing.Guardian = meta.Role == "guardian"
			// An inactive turn's context may be in the checkpointed prefix.
			// A full read recovers whatever preceded this response.
			if c.fromCursor && c.state.turnIndex > 0 {
				c.revisit = true
			}
		}
		r.Facts = ctx.pricing.facts(r.Facts, at, c.state.codexProducerVersion)
	}
	c.exact = append(c.exact, codexExactObservation{digest: digest, candidate: r, cumulative: cumulative, context: ctx})
	return r.Kind == codexExecution || r.Kind == codexGuardian
}

func (c *codexSourceReducer) noteOpeningProof(turn string, offset int64) {
	gap := c.state.codexRollout.OpeningGap
	if gap == nil || !slices.Contains(gap.Turns, hash([]byte(turn))) {
		return
	}
	if _, known := c.replay.openingProofs[turn]; !known {
		if c.replay.openingProofs == nil {
			c.replay.openingProofs = make(map[string]int64)
		}
		c.replay.openingProofs[turn] = offset
		c.revisit = true
	}
}

func codexModel(raw any) string {
	// Models already flow through the pricing and usage display paths. Use
	// only the protocol's model field and the same identifier character set.
	return ingest.CodexRecordID(raw)
}

// A later turn context may supply location and model. Pricing was observed
// in source order at the native response.
func (ctx codexTurnEvidence) link(r *codexResponseCandidate) {
	if r.Model == "" && !r.Compaction {
		r.Model = ctx.model
	}
	if r.Index == 0 {
		r.Index = ctx.index
	}
	if ctx.rootTurn != "" && r.RootTurn != ctx.rootTurn {
		r.Requester = ""
	}
}

func (c *codexSourceReducer) reduce() ([]Event, map[string][]codexResponseCandidate) {
	cursor := &c.state.codexRollout
	if cursor.Opening && !c.fromCursor {
		cursor.OpeningTurn, cursor.OpeningFresh = c.startTurn, c.startProved
		c.discardOpening(cursor, c.historical)
	}
	priorNative := cursor.NativeTail
	readPriorNative := priorNative != nil && priorNative.AwaitingOld
	if readPriorNative {
		pairable := codexResponseCandidate{
			Turn: priorNative.Turn, Kind: codexExecution, Offset: priorNative.Offset,
			Usage: &priorNative.Usage,
		}
		c.exact = slices.Insert(c.exact, 0, codexExactObservation{
			digest: priorNative.Digest, candidate: pairable, cumulative: priorNative.Cumulative,
		})
	}
	used := make([]bool, len(c.legacy))
	responses := make(map[string][]codexResponseCandidate)
	start := func(offset int64) int {
		i, _ := slices.BinarySearchFunc(c.legacy, offset, func(o codexLegacyObservation, at int64) int {
			switch {
			case o.event.SourceOffset < at:
				return -1
			case o.event.SourceOffset > at:
				return 1
			default:
				return 0
			}
		})
		return i
	}
	anchors := make(map[string]int, len(c.compactions))
	for i, anchor := range c.compactions {
		anchors[anchor.digest] = i
	}
	firstNewRequest := int64(-1)
	for i, o := range c.exact {
		if o.candidate.Kind == codexExecution {
			if firstNewRequest < 0 && (!readPriorNative || i > 0) {
				firstNewRequest = o.candidate.Offset
				break
			}
		}
	}
	c.pairTurnRequests(used, start, anchors)
	c.pairLateOpeningProofs(used)
	if priorCompact := cursor.CompactTail; priorCompact != nil {
		for j, old := range c.legacy {
			if firstNewRequest >= 0 && old.event.SourceOffset > firstNewRequest {
				break
			}
			if !used[j] && old.matches && old.usage == *priorCompact {
				c.revisit = true
				break
			}
		}
		if firstNewRequest >= 0 {
			cursor.CompactTail = nil
		}
	}
	for i := range c.exact {
		o := &c.exact[i]
		r := &o.candidate
		if readPriorNative && i == 0 {
			if r.Pair == "dual" {
				c.tailPair = &codexTailPair{o.digest, r.Model, r.LegacyKey, r.Offset, r.LegacyOffset, r.Corroborated}
				priorNative.AwaitingOld = false
				responses[o.digest] = nil
			}
			continue
		}
		if r.Kind != codexExecution {
			if r.Kind == codexRawProof && !c.seenExecutions[o.digest] && (!readPriorNative || priorNative.Digest != o.digest) {
				const maxProofs = 8
				if !slices.Contains(cursor.RawProofs, o.digest) {
					if len(cursor.RawProofs) == maxProofs {
						cursor.ProofOverflow = true
					} else {
						cursor.RawProofs = append(cursor.RawProofs, o.digest)
					}
				}
			}
			responses[o.digest] = append(responses[o.digest], *r)
			continue
		}
		if index, ok := anchors[o.digest]; ok {
			c.pairCompaction(o, index, i, used, start)
		}
		ctx := o.context
		if observed, ok := c.contexts[r.Turn]; ok {
			ctx = observed
		}
		ctx.link(r)
		if !cursor.LocalClockConflict {
			r.LocalStart = c.localStarts[r.Turn].bound(r.Offset)
		}
		if r.Offset == firstNewRequest && r.Pair == "" && !r.Compaction && o.cumulative != nil {
			// The earlier fallback is already published. Replay only if this
			// response proves that specific earlier candidate is another form
			// of the same request.
			if old := cursor.LegacyTail; old != nil && old.Turn == r.Turn &&
				old.Usage == *r.Usage && old.Total == *o.cumulative &&
				(len(c.legacy) == 0 || c.legacy[0].event.SourceOffset > r.Offset) {
				c.revisit = true
			}
		}
		cursor.NativeTail = &codexNativeTail{
			Digest: o.digest, Turn: r.Turn, Offset: r.Offset, Usage: *r.Usage, Cumulative: o.cumulative,
			AwaitingOld: r.Pair == "" && !r.Compaction && !o.intervalEnd,
		}
		if r.Index == 0 || r.Model == "" && !r.Compaction {
			cursor.rememberPendingContext(r.Turn)
		}
		responses[o.digest] = append(responses[o.digest], *r)
	}
	var events []Event
	for i, o := range c.legacy {
		if !used[i] {
			events = append(events, o.event)
			if o.localStart > 0 && !cursor.LocalClockConflict {
				if c.legacyExecutionStarts == nil {
					c.legacyExecutionStarts = make(map[string]int64)
				}
				c.legacyExecutionStarts[o.event.Key] = o.localStart
			}
		}
	}
	if len(c.legacy) > 0 {
		j := len(c.legacy) - 1
		old := c.legacy[j]
		cursor.LegacyTail = nil
		if !used[j] && old.matches && old.total != nil &&
			(cursor.NativeTail == nil || old.event.SourceOffset > cursor.NativeTail.Offset) {
			cursor.LegacyTail = &codexLegacyTail{old.event.EventID, old.event.SourceOffset, old.usage, *old.total}
		}
	}
	if tail := cursor.LegacyTail; tail != nil &&
		(cursor.NativeTail != nil && cursor.NativeTail.Offset > tail.Offset ||
			c.lastContext > tail.Offset && tail.Turn != c.state.turn) {
		cursor.LegacyTail = nil
	}
	if tail := cursor.NativeTail; tail != nil && c.lastContext > tail.Offset && tail.Turn != c.state.turn {
		tail.AwaitingOld = false
	}
	return events, responses
}

// A native execution may establish a withheld earlier turn after another
// turn has begun. Only an independently established turn and a unique
// matching cumulative endpoint can link the late record to its old form.
func (c *codexSourceReducer) pairLateOpeningProofs(used []bool) {
	for i := range c.exact {
		o := &c.exact[i]
		r := &o.candidate
		offset, proved := c.replay.openingProofs[r.Turn]
		if !proved || offset != r.Offset || r.Kind != codexExecution || r.Compaction || r.Pair != "" || o.cumulative == nil {
			continue
		}
		match := -1
		for j, old := range c.legacy {
			if old.event.SourceOffset >= r.Offset {
				break
			}
			if !used[j] && old.event.EventID == r.Turn && old.matches && old.usage == *r.Usage &&
				old.total != nil && *old.total == *o.cumulative {
				if match >= 0 {
					match = -1
					break
				}
				match = j
			}
		}
		if match >= 0 {
			used[match] = true
			r.Pair, r.Corroborated = "dual", true
			r.LegacyKey, r.LegacyOffset = c.legacy[match].event.Key, c.legacy[match].event.SourceOffset
			if r.Model == "" {
				r.Model = c.legacy[match].event.Model
			}
		}
	}
}

func (c *codexSourceReducer) pairTurnRequests(used []bool, start func(int64) int, anchors map[string]int) {
	var next *codexExactObservation
	for i := len(c.exact) - 1; i >= 0; i-- {
		o := &c.exact[i]
		r := &o.candidate
		if r.Kind != codexExecution {
			continue
		}
		_, compact := anchors[o.digest]
		r.Compaction = compact
		if !compact && !o.intervalEnd {
			// The first old record with the same usage in the request's window
			// is its other form. That choice depends on record order alone, so
			// a capture that ends anywhere in the window pairs the same record
			// a whole read does.
			match := -1
			for j := start(r.Offset + 1); j < len(c.legacy); j++ {
				old := c.legacy[j]
				if next != nil && old.event.SourceOffset > next.candidate.Offset || old.event.EventID != r.Turn {
					break
				}
				if !used[j] && old.matches && old.usage == *r.Usage {
					match = j
					break
				}
			}
			if match >= 0 {
				old := c.legacy[match]
				used[match] = true
				r.Pair, r.LegacyKey, r.LegacyOffset = "dual", old.event.Key, old.event.SourceOffset
				// The thread counter and the legacy counter can start from
				// different baselines. An equal endpoint is an independent vote
				// for the pair. An unequal one does not refute it.
				r.Corroborated = o.cumulative != nil && old.total != nil && *o.cumulative == *old.total
				if r.Model == "" {
					r.Model = old.event.Model
				}
			}
		}
		next = o
	}
	var lowerBound int64
	for i := range c.exact {
		o := &c.exact[i]
		r := &o.candidate
		if r.Kind != codexExecution {
			continue
		}
		if !r.Compaction && r.Pair == "" && o.cumulative != nil {
			// An old-first pair needs the same cumulative endpoint. A
			// repeated vector by itself cannot bind an earlier request.
			j := start(r.Offset) - 1
			if j >= 0 {
				old := c.legacy[j]
				if !used[j] && old.event.SourceOffset >= lowerBound && old.event.EventID == r.Turn &&
					old.matches && old.usage == *r.Usage && old.total != nil && *old.total == *o.cumulative {
					used[j] = true
					r.Pair, r.Corroborated = "dual", true
					r.LegacyKey, r.LegacyOffset = old.event.Key, old.event.SourceOffset
					if r.Model == "" {
						r.Model = old.event.Model
					}
				}
			}
		}
		lowerBound = r.Offset + 1
	}
}

func (c *codexSourceReducer) pairCompaction(o *codexExactObservation, anchor, exact int, used []bool, start func(int64) int) {
	r := &o.candidate
	after := c.compactions[anchor].offset
	if after < r.Offset {
		return
	}
	end := len(c.legacy)
	closed := false
	if anchor+1 < len(c.compactions) {
		end = start(c.compactions[anchor+1].offset)
		closed = true
	}
	// The old form follows its response and can precede the checkpoint that
	// names the response. Another request in between ends the search: an old
	// record behind it belongs to that request or stands alone.
	for _, following := range c.exact[exact+1:] {
		if following.candidate.Kind == codexExecution && following.digest != o.digest {
			end = min(end, start(following.candidate.Offset))
			closed = true
			break
		}
	}
	if !closed {
		c.state.codexRollout.CompactTail = r.Usage
	}
	var matches []int
	for j := start(r.Offset + 1); j < end; j++ {
		old := c.legacy[j]
		if !used[j] && old.matches && old.usage == *r.Usage {
			matches = append(matches, j)
		}
	}
	for _, j := range matches {
		used[j] = true
	}
	switch len(matches) {
	case 1:
		r.Pair, r.LegacyKey, r.LegacyOffset = "compaction", c.legacy[matches[0]].event.Key, c.legacy[matches[0]].event.SourceOffset
	case 0:
	default:
		c.state.codexRollout.Counts.AmbiguousCompaction++
		r.Pair = "compaction_partial"
	}
}
