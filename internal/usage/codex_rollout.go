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

// These values are kept in the private source cursor for a replay report.
// They count source records and are never used as invocation counts.
type codexRolloutCounts struct {
	InheritedLegacy, InheritedExact, LegacyWithoutTurn, AmbiguousCompaction int
}

type codexRolloutCursor struct {
	Meta          ingest.CodexRolloutMeta `json:"meta"`
	Ordinal       int64                   `json:"ordinal"`
	Opening       bool                    `json:"opening,omitempty"`
	OpeningTurn   string                  `json:"opening_turn,omitempty"`
	OpeningFresh  bool                    `json:"opening_fresh,omitempty"`
	OpeningGap    *codexOpeningGap        `json:"opening_gap,omitempty"`
	NativeTail    *codexNativeTail        `json:"native_tail,omitempty"`
	LegacyTail    *codexLegacyTail        `json:"legacy_tail,omitempty"`
	CompactTail   *codexTokenVector       `json:"compact_tail,omitempty"`
	RawProofs     []string                `json:"raw_proof_digests,omitempty"`
	ProofOverflow bool                    `json:"raw_proof_overflow,omitempty"`
	Counts        codexRolloutCounts      `json:"counts"`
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
	AwaitingTurn bool
}

type codexLegacyTail struct {
	Turn         string
	Offset       int64
	Usage, Total codexTokenVector
}

type codexTailPair struct {
	Digest, Model, Tier string
	Offset              int64
	Corroborated        bool
}

type codexInputRecord struct {
	value  map[string]any
	offset int64
}

// codexSourceReducer runs in the captured range, before tools and work
// signals can be emitted. It holds the possible local startup in memory;
// the checkpoint contains only its unresolved status.
type codexSourceReducer struct {
	state         *parseState
	path          string
	fromCursor    bool
	revisit       bool
	batchAt       string
	startTurn     string
	startFresh    bool
	historical    bool
	leftReplay    bool
	sameBatch     bool
	seenContext   bool
	lastContext   int64
	opening       []codexInputRecord
	exact         []codexExactObservation
	legacy        []codexLegacyObservation
	compactions   []codexCompaction
	contexts      map[string]codexTurnEvidence
	tailPair      *codexTailPair
	openingProofs map[string]int64
}

type codexTurnEvidence struct {
	model, rootTurn string
	index           int
	pricing         codexPricingCursor
}

type codexExactObservation struct {
	digest     string
	candidate  codexResponseCandidate
	cumulative *codexTokenVector
	context    codexTurnEvidence
}

type codexLegacyObservation struct {
	event   Event
	usage   codexTokenVector
	matches bool
	total   *codexTokenVector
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
	if typ == "session_meta" {
		if cursor.Meta.Owner == "" {
			meta := ingest.ReadCodexRolloutMeta(p)
			if meta.Owner != "" {
				meta.CreatedAt = codexTime(meta.CreatedAt)
				if meta.CreatedAt == "" {
					meta.CreatedAt = codexTime(stringValue(v, "timestamp"))
				}
				cursor.Meta = meta
				cursor.Opening = !meta.HistoryBase && meta.OwnOrdinal == nil &&
					(meta.ForkedFrom != "" || meta.Parent != "")
				emit(v, offset)
			}
		}
		return
	}
	if cursor.Meta.Owner == "" {
		return
	}
	if cursor.Meta.OwnOrdinal != nil && ordinal < *cursor.Meta.OwnOrdinal {
		c.inherited(cursor, v)
		return
	}
	// Native thread IDs on copied requests and settings survive the copy.
	// They are useful even when a fork no longer has its original rollout.
	if id := ingest.CodexThreadID(p["thread_id"]); id != "" && id != cursor.Meta.Owner &&
		(typ == "token_usage_record" || codexEventType(v, "thread_settings_applied") || cursor.Opening) {
		c.inherited(cursor, v)
		return
	}
	if !cursor.Opening {
		emit(v, offset)
		return
	}
	ownedTurn := codexOwnedResponseTurn(v, p, cursor.Meta.Owner)
	if c.fromCursor {
		// An ordinary spawn can keep accumulating uncertain records at the
		// cursor. Only a newly evidenced boundary needs the withheld records
		// again, along with their original turn and tool ordering.
		startup := codexEventType(v, "task_started")
		turn := ingest.CodexRecordID(p["turn_id"])
		if ownedTurn != "" && ownedTurn != cursor.OpeningTurn {
			c.noteOpeningProof(ownedTurn, offset)
		}
		if ownedTurn != "" || cursor.Meta.ForkedFrom != "" ||
			startup && codexFreshStartup(p, cursor.Meta.CreatedAt) ||
			v["type"] == "turn_context" && cursor.OpeningFresh && turn == cursor.OpeningTurn {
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
	if codexEventType(v, "task_started") {
		// The old writer can copy several startup sequences in one batch.
		c.leftReplay = cursor.Meta.ForkedFrom != "" && c.startTurn != "" && c.seenContext && c.sameBatch && at == c.batchAt
		c.discardOpening(cursor, c.historical || c.leftReplay)
		c.startTurn = ingest.CodexRecordID(p["turn_id"])
		_, proved := c.openingProofs[c.startTurn]
		c.startFresh = proved || codexFreshStartup(p, cursor.Meta.CreatedAt)
		c.historical = cursor.Meta.ForkedFrom != "" && codexOlderStartup(p, cursor.Meta.CreatedAt)
		c.seenContext = false
	}
	if c.historical {
		c.inherited(cursor, v)
		return
	}
	if c.startTurn == "" {
		c.unresolvedOpening(v, offset, "")
		return
	}
	if typ == "turn_context" && ingest.CodexRecordID(p["turn_id"]) == c.startTurn {
		c.seenContext = true
	}
	// Legacy copies can replay lifecycle records. The matching startup and
	// context must continue beyond the opening replay batch before it is
	// accepted. A later startup in that batch supersedes the earlier one.
	if c.seenContext && (c.startFresh || c.leftReplay && laterCodexTime(at, c.batchAt) &&
		!laterCodexTime(cursor.Meta.CreatedAt, at)) {
		c.finishOpening(cursor, true, emit)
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

func (c *codexSourceReducer) observe(v map[string]any, offset int64, e Event) {
	p := codexPayload(v)
	cursor := &c.state.codexRollout
	switch {
	case v["type"] == "turn_context":
		c.lastContext = offset
		turn := c.state.turn
		if turn != "" {
			if c.contexts == nil {
				c.contexts = make(map[string]codexTurnEvidence)
			}
			c.contexts[turn] = codexTurnEvidence{c.state.model, ingest.CodexRecordID(p["root_turn_id"]), c.state.turnIndex, c.state.codexPricing}
			if tail := cursor.NativeTail; c.fromCursor && tail != nil && tail.AwaitingTurn && tail.Turn == turn {
				c.revisit = true
			}
		}
	case v["type"] == "token_usage_record", codexEventType(v, "raw_response_completed"):
		c.observeExact(v, p, offset)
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
		if e.Key == "" {
			if c.state.turn == "" && p["info"] != nil {
				cursor.Counts.LegacyWithoutTurn++
			}
			return
		}
		info, _ := p["info"].(map[string]any)
		last, _ := info["last_token_usage"].(map[string]any)
		total, _ := info["total_token_usage"].(map[string]any)
		vec, valid := readCodexVector(last, false)
		o := codexLegacyObservation{event: e, usage: vec, matches: valid && vec.matchesAdmitted(e.Tokens)}
		if counts, ok := readCodexVector(total, false); ok {
			o.total = &counts
		}
		c.legacy = append(c.legacy, o)
	}
}

func (c *codexSourceReducer) observeExact(v, p map[string]any, offset int64) {
	digest := codexDigest(p["response_id"])
	at := codexTime(stringValue(v, "timestamp"))
	if digest == "" || at == "" {
		return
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
			return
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
		return
	}
	if vec, ok := readCodexVector(raw, true); ok {
		r.Usage = &vec
		r.Facts = codexRequestFacts(raw, vec.tokens(), at, c.state.codexProducerVersion)
	}
	if r.Usage == nil {
		return
	}
	if r.Kind == codexExecution {
		c.noteOpeningProof(r.Turn, offset)
	}
	var ctx codexTurnEvidence
	if r.Kind == codexExecution {
		if c.state.turn == r.Turn {
			c.state.codexOutput = true
			ctx = codexTurnEvidence{c.state.model, "", c.state.turnIndex, c.state.codexPricing}
		} else if meta.Role == "guardian" {
			r.Facts = codexPricingCursor{Guardian: true}.facts(r.Facts, at, c.state.codexProducerVersion)
		}
	}
	c.exact = append(c.exact, codexExactObservation{digest, r, cumulative, ctx})
}

func (c *codexSourceReducer) noteOpeningProof(turn string, offset int64) {
	gap := c.state.codexRollout.OpeningGap
	if gap == nil || !slices.Contains(gap.Turns, hash([]byte(turn))) {
		return
	}
	if _, known := c.openingProofs[turn]; !known {
		if c.openingProofs == nil {
			c.openingProofs = make(map[string]int64)
		}
		c.openingProofs[turn] = offset
		c.revisit = true
	}
}

func codexModel(raw any) string {
	// Models already flow through the pricing and usage display paths. Use
	// only the protocol's model field and the same identifier character set.
	return ingest.CodexRecordID(raw)
}

func (c *codexSourceReducer) enrich(r *codexResponseCandidate, ctx codexTurnEvidence) {
	if r.Model == "" && !r.Compaction {
		r.Model = ctx.model
	}
	if r.Index == 0 {
		r.Index = ctx.index
	}
	if ctx.rootTurn != "" && r.RootTurn != ctx.rootTurn {
		r.Requester = ""
	}
	r.Facts = ctx.pricing.facts(r.Facts, r.At, c.state.codexProducerVersion)
}

func (c *codexSourceReducer) reduce() ([]Event, map[string][]codexResponseCandidate) {
	cursor := &c.state.codexRollout
	if cursor.Opening && !c.fromCursor {
		cursor.OpeningTurn, cursor.OpeningFresh = c.startTurn, c.startFresh
		c.discardOpening(cursor, c.historical)
	}
	priorNative := cursor.NativeTail
	readPriorNative := priorNative != nil && priorNative.AwaitingOld
	if readPriorNative {
		pairable := codexResponseCandidate{
			Turn: priorNative.Turn, Kind: codexExecution, Offset: priorNative.Offset,
			Usage: &priorNative.Usage, Facts: &RequestFacts{},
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
	seenExecutions := make(map[string]bool, len(c.exact))
	for i, anchor := range c.compactions {
		anchors[anchor.digest] = i
	}
	firstNewRequest := int64(-1)
	for i, o := range c.exact {
		if o.candidate.Kind == codexExecution {
			seenExecutions[o.digest] = true
			if firstNewRequest < 0 && (!readPriorNative || i > 0) {
				firstNewRequest = o.candidate.Offset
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
				c.tailPair = &codexTailPair{o.digest, r.Model, r.Facts.ExecutedTier, r.Offset, r.Corroborated}
				priorNative.AwaitingOld = false
				responses[o.digest] = nil
			}
			continue
		}
		if r.Kind != codexExecution {
			if r.Kind == codexRawProof && !seenExecutions[o.digest] {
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
		c.enrich(r, ctx)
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
			AwaitingOld: r.Pair == "" && !r.Compaction, AwaitingTurn: r.Index == 0 || r.Model == "" && !r.Compaction,
		}
		responses[o.digest] = append(responses[o.digest], *r)
	}
	var events []Event
	for i, o := range c.legacy {
		if !used[i] {
			events = append(events, o.event)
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
		offset, proved := c.openingProofs[r.Turn]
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
		if !compact {
			for j := start(r.Offset + 1); j < len(c.legacy); j++ {
				old := c.legacy[j]
				if next != nil && old.event.SourceOffset > next.candidate.Offset || old.event.EventID != r.Turn {
					break
				}
				if used[j] || !old.matches || old.usage != *r.Usage ||
					o.cumulative != nil && old.total != nil && *o.cumulative != *old.total {
					continue
				}
				used[j] = true
				r.Pair = "dual"
				// A matching cumulative endpoint is stronger than matching a
				// last-usage notification. Preserve it as an independent vote.
				r.Corroborated = o.cumulative != nil && old.total != nil
				if r.Model == "" {
					r.Model = old.event.Model
				}
				if old.event.Facts != nil && r.Facts != nil && r.Facts.ExecutedTier == "" {
					r.Facts.ExecutedTier = old.event.Facts.ExecutedTier
				}
				break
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
	for _, following := range c.exact[exact+1:] {
		if following.candidate.Kind == codexExecution && following.digest != o.digest && following.candidate.Offset > after {
			end = min(end, start(following.candidate.Offset))
			closed = true
			break
		}
	}
	if !closed {
		c.state.codexRollout.CompactTail = r.Usage
	}
	var matches []int
	for j := start(after + 1); j < end; j++ {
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
		r.Pair = "compaction"
	case 0:
	default:
		c.state.codexRollout.Counts.AmbiguousCompaction++
		r.Pair = "compaction_partial"
	}
}
