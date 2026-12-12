package usage

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
)

const codexEvidenceVersion = 1

var errCodexEvidence = errors.New("invalid Codex response evidence")

// Digests use a domain and typed JSON values. Arrays, quoted strings (including
// their boundaries), explicit nulls and numeric masks distinguish missing fields,
// encoded zeroes and concatenations of differently sized inputs.
func codexEvidenceHash(domain string, values ...any) string {
	data := []byte("codex-evidence-v1")
	for _, v := range append([]any{domain}, values...) {
		b, err := json.Marshal(v)
		if err != nil {
			panic(err)
		} // Only fixed, protocol-owned primitive structures.
		data = binary.BigEndian.AppendUint64(data, uint64(len(b)))
		data = append(data, b...)
	}
	return hash(data)
}

func codexHex(s string, size int) bool {
	if len(s) != size*2 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func newCodexGeneration() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

type codexMask uint8

const (
	codexInputBit codexMask = 1 << iota
	codexCachedBit
	codexOutputBit
	codexWriteBit
	codexReasoningBit
	codexTotalBit
	codexAllBits      = 1<<iota - 1
	codexCacheBits    = codexCachedBit | codexWriteBit
	codexRequiredBits = codexInputBit | codexOutputBit
	codexBillingBits  = codexRequiredBits | codexCacheBits
)

// Known without Present means no usable value. Omitted is stronger: the key
// was absent, so it cannot explain a match failure caused by a JSON null.
type codexVectorEvidence struct {
	Value     codexTokenVector `json:"value"`
	Known     codexMask        `json:"known"`
	Present   codexMask        `json:"present"`
	Omitted   codexMask        `json:"omitted,omitempty"`
	Null      codexMask        `json:"null,omitempty"`
	NullOneOf codexMask        `json:"null_one_of,omitempty"`
}

func codexVectorValues(v codexTokenVector) [6]int64 {
	return [6]int64{v.Input, v.Cached, v.Output, v.CacheWrite, v.Reasoning, v.Total}
}

// A normalized old tail cannot establish presence from a zero. Only exact
// records had mandatory input and output; a cumulative endpoint never did.
func codexStoredVector(v codexTokenVector, exact bool) (codexVectorEvidence, bool) {
	p := codexVectorEvidence{Value: v}
	if exact {
		if v.Cached > v.Input || v.Reasoning > v.Output {
			return p, false
		}
		p.Present = codexRequiredBits
	}
	for i, n := range codexVectorValues(v) {
		if n < 0 || n >= 1<<53 {
			return p, false
		}
		if n != 0 {
			p.Present |= 1 << i
		}
	}
	p.Known = p.Present
	return p, true
}

// Called on the original object, before normalized zeroes replace absence.
func codexObservedVector(raw map[string]any, exact bool) (codexVectorEvidence, bool) {
	v, ok := readCodexVector(raw, exact)
	if !ok {
		return codexVectorEvidence{}, false
	}
	p := codexVectorEvidence{Value: v, Known: codexAllBits}
	for i, key := range [...]string{"input_tokens", "cached_input_tokens", "output_tokens", "cache_write_input_tokens", "reasoning_output_tokens", "total_tokens"} {
		if _, ok := raw[key]; !ok {
			p.Omitted |= 1 << i
		} else if requestCount(raw, key) != nil {
			p.Present |= 1 << i
		} else {
			p.Null |= 1 << i
		}
	}
	return p, true
}

func (p codexVectorEvidence) valid(exact bool) bool {
	base, ok := codexStoredVector(p.Value, exact)
	return ok && p.Known&^codexAllBits == 0 && p.Present&^p.Known == 0 &&
		base.Present&^p.Present == 0 && (p.Omitted|p.Null)&^(p.Known&^p.Present) == 0 && p.Omitted&p.Null == 0 &&
		(p.NullOneOf == 0 || p.NullOneOf == codexCacheBits && (p.Present|p.Omitted|p.Null)&codexCacheBits == 0)
}

func (p codexVectorEvidence) possible() bool {
	return p.valid(false) && p.Known == p.Present && p.NullOneOf == 0
}

func (p codexVectorEvidence) complete() bool {
	return p.Present == codexAllBits && p.possible()
}

// Intersect facts only after the caller has verified the same record and use.
// An unspecified absence does not say which key was null. Keep the disjunction
// until a definite null, omission or explicit zero can resolve it.
func (p codexVectorEvidence) intersect(q codexVectorEvidence) (codexVectorEvidence, bool) {
	if p.Value != q.Value || !p.valid(false) || !q.valid(false) ||
		p.Known&q.Known&(p.Present^q.Present) != 0 {
		return codexVectorEvidence{}, false
	}
	p.Known |= q.Known
	p.Present |= q.Present
	p.Omitted |= q.Omitted
	p.Null |= q.Null
	p.NullOneOf |= q.NullOneOf
	if z := p.NullOneOf; z != 0 {
		remaining := z &^ (p.Present | p.Omitted)
		switch {
		case p.Null&z != 0:
			p.NullOneOf = 0
		case remaining == 0:
			return codexVectorEvidence{}, false
		case remaining != z:
			p.Known |= remaining
			p.Null |= remaining
			p.NullOneOf = 0
		}
	}
	return p, p.valid(false)
}

// The first-party format has exact key spelling and omitempty semantics.
// Check before Scan loses missing-vs-null and accepts case-insensitive names.
// A duplicate is ambiguous even when both values happen to be identical.
func codexObject(raw []byte) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}
	obj := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || obj[name] != nil {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, false
		}
		obj[name] = value
	}
	_, err = d.Token()
	return obj, err == nil
}

// Compare the original with exactly what this writer could have emitted.
// Object order and whitespace do not matter. The fast path is the common case.
func codexOriginalJSON(raw []byte, value any) bool {
	canonical, err := json.Marshal(value)
	return err == nil && codexSameJSON(bytes.TrimSpace(raw), canonical)
}

func codexSameJSON(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if len(a) == 0 || len(b) == 0 || a[0] != b[0] {
		return false
	}
	switch b[0] {
	case '{':
		x, ok := codexObject(a)
		y, _ := codexObject(b)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range y {
			if !codexSameJSON(x[k], v) {
				return false
			}
		}
		return true
	case '[':
		var x, y []json.RawMessage
		if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !codexSameJSON(x[i], y[i]) {
				return false
			}
		}
		return true
	case '"':
		var x, y string
		return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && x == y
	}
	return false
}

// Original is supplied only for a verified intact first-party member at this
// source, offset and context. A version, winning row or reserialized nil alone
// cannot supply it. A nil Pricing leaves the historical settings unspecified.
type codexEvidenceOrigin struct {
	Original   bool
	Pricing    *codexPricingCursor
	Generation string
	// A changed, independently verified request boundary revokes this
	// endpoint even when the physical source generation survives.
	Boundary string
	Revoked  bool
}

func codexBillingPointers(f *RequestFacts) [4]*int64 {
	return [4]*int64{f.InputTokens, f.CachedReadTokens, f.OutputTokens, f.CacheWriteTokens}
}

func codexMemberPricing(f *RequestFacts, role string, expected *codexPricingCursor) bool {
	var ctx codexPricingCursor
	if f != nil {
		if f.ExecutedTier != pricingTier(f.ExecutedTier) {
			return false
		}
		ctx.Tier = f.ExecutedTier
		if p := f.Pricing; p != nil {
			ctx.Guardian = p.Activity == "guardian_approval"
			ctx.ChatGPT = p.ChatGPT
			if !ctx.Guardian && !ctx.ChatGPT || !codexOriginalPricing(p, ctx) {
				return false
			}
		}
	}
	return (role == "" || ctx.Guardian == (role == codexGuardian)) && (expected == nil || ctx == *expected)
}

func codexOriginalPricing(p *RequestPricingEvidence, ctx codexPricingCursor) bool {
	return p.ActualModel == "" && p.RequestedTier == "" && p.APIEndpoint == "" && p.Region == "" &&
		p.Channel == "" && p.ChannelEndpoint == "" && len(p.Eligibility) == 0 && (ctx.Guardian || p.Activity == "")
}

func codexFactHeader(f *RequestFacts, at string) bool {
	return f.Source == "codex_jsonl" && f.ObservedAt == at && f.ProducerVersion == requestProducerVersion(f.ProducerVersion) &&
		f.ContextInputTokens == nil && f.CacheWrite5m == nil && f.CacheWrite1h == nil &&
		(f.CacheWrite30m == nil || *f.CacheWrite30m >= 0 && *f.CacheWrite30m < 1<<53) &&
		(f.CacheWrite12h == nil || *f.CacheWrite12h >= 0 && *f.CacheWrite12h < 1<<53)
}

// False reports an impossible/unverified writer result, never a proof that
// the vector was incomplete. Preserve only the independent exact-vector facts.
func codexLegacyMember(c codexResponseCandidate, origin codexEvidenceOrigin) (codexVectorEvidence, bool) {
	if !validCodexRepresentation(c) {
		return codexVectorEvidence{}, false
	}
	base, ok := codexStoredVector(*c.Usage, true)
	if !ok || !origin.Original || origin.Revoked {
		return base, false
	}
	f := c.Facts
	if c.Kind == codexExecution {
		if !codexMemberPricing(f, c.Role, origin.Pricing) {
			return base, false
		}
	} else if f != nil && (f.ExecutedTier != "" || f.Pricing != nil) {
		return base, false
	}
	positive := c.Usage.Input > 0 || c.Usage.Cached > 0 || c.Usage.Output > 0 || c.Usage.CacheWrite > 0
	if f != nil {
		if !codexFactHeader(f, c.At) {
			return base, false
		}
		switch f.Association {
		case "last_usage_matches_admitted_counts":
			if !positive || f.InputTokens == nil || f.OutputTokens == nil {
				return base, false
			}
			p := base
			values := codexVectorValues(base.Value)
			for i, n := range codexBillingPointers(f) {
				if n == nil {
					if values[i] != 0 {
						return base, false
					}
					p.Omitted |= 1 << i
				} else if *n != values[i] {
					return base, false
				} else {
					p.Present |= 1 << i
				}
			}
			p.Known |= codexBillingBits
			return p, true
		case "rollout_settings":
			if c.Kind != codexExecution || f.ExecutedTier == "" && f.Pricing == nil ||
				codexBillingPointers(f) != [4]*int64{} || f.CacheWrite30m != nil || f.CacheWrite12h != nil {
				return base, false
			}
		default:
			return base, false
		}
	}
	if positive {
		switch zero := codexCacheBits &^ base.Present; zero {
		case 0:
			return base, false
		case codexCacheBits:
			base.NullOneOf = zero
		default:
			base.Known |= zero
			base.Null |= zero
		}
	}
	return base, true
}

// The independent token_count event has a different contract. Its pointers
// describe only last. A reported zero must match the admitted delta, while a
// missing pointer says nothing about that component of the cumulative record.
func codexLegacyLast(e Event, raw []byte, original bool) (codexVectorEvidence, bool) {
	var f RequestFacts
	var p codexVectorEvidence
	prefix := "codex:" + e.SessionID + ":" + e.EventID + ":"
	if !original || e.Client != "codex" || e.SourcePath == "" || e.SourceOffset < 0 || e.EventAt == "" ||
		e.SessionID == "" || e.EventID == "" || codexTime(e.EventAt) == "" ||
		!strings.HasPrefix(e.Key, prefix) || !codexHex(strings.TrimPrefix(e.Key, prefix), 32) ||
		json.Unmarshal(raw, &f) != nil || !codexOriginalJSON(raw, f) || !codexFactHeader(&f, e.EventAt) ||
		!codexMemberPricing(&f, "", nil) || f.Association != "last_usage_matches_admitted_counts" {
		return p, false
	}
	var counts [4]int64
	positive := false
	for i, n := range codexBillingPointers(&f) {
		if n == nil {
			continue
		}
		key := [...]string{"input_tokens", "cached_input_tokens", "output_tokens", "cache_write_tokens"}[i]
		if admitted, ok := e.Tokens[key]; !ok || *n != admitted || *n < 0 || *n >= 1<<53 {
			return codexVectorEvidence{}, false
		}
		counts[i] = *n
		positive = positive || *n > 0
		p.Present |= 1 << i
	}
	if !positive {
		return codexVectorEvidence{}, false
	}
	p.Value = codexTokenVector{Input: counts[0], Cached: counts[1], Output: counts[2], CacheWrite: counts[3]}
	p.Known = codexBillingBits
	return p, true
}

// Slot identifies an immutable position. ID also binds generation, request
// boundary and original context, but never pricing, the current key or winner.
// Candidate is resolved from the existing compatibility list on every read.
type codexEvidenceMember struct {
	Candidate  codexResponseCandidate `json:"-"`
	Slot       string                 `json:"slot"`
	ID         string                 `json:"id"`
	Counts     string                 `json:"counts"`
	Generation string                 `json:"generation,omitempty"`
	Boundary   string                 `json:"boundary,omitempty"`
	Usage      codexVectorEvidence    `json:"usage"`
	Cumulative *codexVectorEvidence   `json:"cumulative,omitempty"`
	Legacy     *codexDualEndpoint     `json:"legacy,omitempty"`
	GroupOnly  bool                   `json:"group_only,omitempty"`
	Unverified bool                   `json:"unverified,omitempty"`
}

// A local dual-write endpoint inherits source, generation, turn and request
// from its execution. Offset and event time pin the particular old record.
type codexDualEndpoint struct {
	Offset int64                `json:"offset"`
	At     string               `json:"at"`
	Last   codexVectorEvidence  `json:"last"`
	Total  *codexVectorEvidence `json:"total,omitempty"`
}

func codexEvidenceSlot(digest string, c codexResponseCandidate) string {
	return codexEvidenceHash("slot", digest, c.Source, c.Offset)
}

func newCodexMember(digest string, c codexResponseCandidate, generation, boundary string, p codexVectorEvidence) codexEvidenceMember {
	slot := codexEvidenceSlot(digest, c)
	id := codexEvidenceHash("member", slot, generation, boundary, c.Kind, c.Thread, c.Turn, c.At, c.Role, c.Requester, c.RootTurn, c.Usage)
	counts := codexEvidenceHash("unmatched")
	if f := c.Facts; f != nil && f.Association != "rollout_settings" {
		counts = codexEvidenceHash("matched", f.Source, f.ObservedAt, f.Association, codexBillingPointers(f))
	}
	return codexEvidenceMember{Candidate: c, Slot: slot, ID: id, Counts: counts, Generation: generation, Boundary: boundary, Usage: p}
}

func (m codexEvidenceMember) dualID() string {
	if m.Legacy == nil {
		return ""
	}
	return codexEvidenceHash("legacy", m.ID, m.Legacy.Offset, m.Legacy.At)
}

func (m codexEvidenceMember) legacySlot(digest string) string {
	if m.Legacy == nil {
		return ""
	}
	return codexEvidenceSlot(digest, codexResponseCandidate{Source: m.Candidate.Source, Offset: m.Legacy.Offset})
}

func validCodexRepresentation(c codexResponseCandidate) bool {
	if c.Source == "" || c.Offset < 0 || c.Index < 0 || c.Thread == "" || c.Thread != ingest.CodexThreadID(c.Thread) ||
		c.Turn == "" || c.Turn != ingest.CodexRecordID(c.Turn) || c.RootTurn != ingest.CodexRecordID(c.RootTurn) ||
		c.At == "" || codexTime(c.At) != c.At || c.Usage == nil || c.Requester != ingest.CodexThreadID(c.Requester) {
		return false
	}
	if _, ok := codexStoredVector(*c.Usage, true); !ok {
		return false
	}
	switch c.Role {
	case "root", "spawn", "guardian", "review", "unknown":
	default:
		return false
	}
	if c.Kind != codexExecution && (c.Pair != "" || c.Compaction || c.Corroborated || c.RootTurn != "" || c.Index != 0) {
		return false
	}
	switch c.Kind {
	case codexGuardian:
		return c.Requester == c.Thread
	case codexRawProof:
		return c.Requester == "" && c.Model == ""
	case codexExecution:
		if c.Requester != "" && (c.Role != codexGuardian || c.Requester == c.Thread) {
			return false
		}
		switch c.Pair {
		case "":
			return !c.Corroborated
		case "dual":
			return !c.Compaction
		case "compaction", "compaction_partial":
			return c.Compaction && !c.Corroborated
		}
	}
	return false
}

func (m codexEvidenceMember) valid(digest string) bool {
	c := m.Candidate
	if !validCodexRepresentation(c) || m.Generation != "" && !codexHex(m.Generation, 16) ||
		m.Boundary != "" && !codexHex(m.Boundary, 32) || !m.Usage.valid(true) || m.Usage.Value != *c.Usage {
		return false
	}
	want := newCodexMember(digest, c, m.Generation, m.Boundary, m.Usage)
	if m.Slot != want.Slot || m.ID != want.ID || m.Counts != want.Counts {
		return false
	}
	if !m.Unverified {
		// The masks may refine a writer's result, but never contradict it.
		writer, ok := codexLegacyMember(c, codexEvidenceOrigin{Original: true})
		if !ok {
			return false
		}
		if merged, compatible := m.Usage.intersect(writer); !compatible || merged != m.Usage {
			return false
		}
	}
	if m.Cumulative != nil && (c.Kind != codexExecution || !m.Cumulative.valid(false)) {
		return false
	}
	if old := m.Legacy; old != nil {
		if c.Kind != codexExecution || c.Pair != "dual" || old.At == "" || codexTime(old.At) == "" ||
			old.Offset < 0 || old.Offset == c.Offset || !old.Last.valid(false) || old.Last.Value != m.Usage.Value ||
			old.Total != nil && !old.Total.valid(false) {
			return false
		}
	}
	return true
}

const (
	codexGroupLink    = "group"
	codexGuardianVote = "guardian"
	codexRawVote      = "raw"
	codexDualVote     = "dual"
	codexReplacement  = "replacement"
	codexConfirmed    = "confirmed"
	codexUnknown      = "unknown"
	codexRevoked      = "revoked"
)

type codexEvidenceRelation struct {
	Kind  string            `json:"kind"`
	From  string            `json:"from"`
	To    string            `json:"to"`
	State string            `json:"state"`
	Value *codexTokenVector `json:"value,omitempty"`
}

// Only Closed permits treating a missing edge between eligible members as
// a negative observation. An unfinished round cannot supply that guarantee.
type codexEvidenceGroup struct {
	Keys      []string                `json:"-"`
	Rows      []string                `json:"rows"`
	Members   []codexEvidenceMember   `json:"members"`
	Relations []codexEvidenceRelation `json:"relations,omitempty"`
	Closed    bool                    `json:"closed"`
	Pending   bool                    `json:"pending,omitempty"`
}

type codexEvidenceRef struct {
	Version int                 `json:"version"`
	Digest  string              `json:"digest"`
	Carrier string              `json:"carrier"`
	Members string              `json:"members"`
	Content string              `json:"content"`
	Group   *codexEvidenceGroup `json:"group,omitempty"`
}

func (g codexEvidenceGroup) reference(digest string) codexEvidenceRef {
	ids := make([]string, len(g.Members))
	for i, m := range g.Members {
		ids[i] = m.ID
	}
	return codexEvidenceRef{Version: codexEvidenceVersion, Digest: digest, Carrier: g.Rows[0],
		Members: codexEvidenceHash("members", ids), Content: codexEvidenceHash("group", digest, g)}
}

// The settlement layer chooses which observations actually happened. The
// codec verifies dependencies; co-location or value equality never issues one.
func (r codexEvidenceRelation) valid(members map[string]codexEvidenceMember) bool {
	a, ok := members[r.From]
	b, found := members[r.To]
	if !ok || r.From == r.To || (r.State != codexConfirmed && r.State != codexUnknown && r.State != codexRevoked) {
		return false
	}
	if r.Kind == codexDualVote {
		if r.To == "" || r.To != a.dualID() {
			return false
		}
		b = a
	} else if !found {
		return false
	}
	x, y := a.Candidate, b.Candidate
	if r.State == codexConfirmed && (a.Unverified || b.Unverified || a.Generation == "" || b.Generation == "" || a.Boundary == "" || b.Boundary == "") {
		return false
	}
	if r.Kind == codexGroupLink || r.Kind == codexReplacement {
		if r.Value != nil {
			return false
		}
		if r.Kind == codexGroupLink {
			return x.Kind == codexExecution && y.Kind == codexGuardian && codexMatchingRequester(x, y)
		}
		if x.Kind == codexRawProof || y.Kind == codexRawProof || !canReplaceCodexRepresentation(x, y) {
			return false
		}
		if x.Kind == codexGuardian && y.Kind == codexGuardian && x.Turn != y.Turn {
			return false
		}
		return r.State != codexConfirmed || !b.GroupOnly && a.Usage.Value != b.Usage.Value
	}
	if a.GroupOnly || b.GroupOnly || x.Kind != codexExecution {
		return false
	}
	switch r.Kind {
	case codexGuardianVote:
		if y.Kind != codexGuardian || !codexMatchingRequester(x, y) {
			return false
		}
	case codexRawVote:
		if y.Kind != codexRawProof || x.Source != y.Source || a.Generation != b.Generation ||
			x.Thread != y.Thread || x.Turn != y.Turn || x.Role != y.Role || a.Boundary != b.Boundary {
			return false
		}
	case codexDualVote:
	default:
		return false
	}
	if r.State != codexConfirmed {
		return r.Value == nil
	}
	if !a.Usage.complete() || !b.Usage.complete() || r.Value == nil || *r.Value != a.Usage.Value || *r.Value != b.Usage.Value {
		return false
	}
	if r.Kind == codexDualVote {
		return x.Corroborated && a.Legacy.Last.complete() && a.Cumulative != nil && a.Legacy.Total != nil &&
			a.Cumulative.complete() && a.Legacy.Total.complete() && a.Cumulative.Value == a.Legacy.Total.Value
	}
	return true
}

func (r codexEvidenceRelation) key() string {
	return r.Kind + "\x00" + r.From + "\x00" + r.To
}

// A conflicting copy must not retire a member just because pruning its
// successor would hide the conflict from normalize. Keep unrelated claims.
func (g *codexEvidenceGroup) discardConflictingReplacements() bool {
	states := make(map[string]string)
	for _, r := range g.Relations {
		if r.Kind != codexReplacement {
			continue
		}
		key := r.key()
		previous, seen := states[key]
		if r.Value != nil || seen && previous != r.State {
			states[key] = "" // no state, including a later copy, can resolve this pair
		} else {
			states[key] = r.State
		}
	}
	n := len(g.Relations)
	if len(states) != 0 {
		g.Relations = slices.DeleteFunc(g.Relations, func(r codexEvidenceRelation) bool {
			return r.Kind == codexReplacement && states[r.key()] == ""
		})
	}
	return len(g.Relations) != n
}

// A confirmed replacement runs from the former member to its successor.
// A retained predecessor must be structural only, even with no explicit vote:
// a surviving raw or dual-write record must not restore its eligibility.
// Collect the whole set before changing any endpoint, independent of edge order.
func (g codexEvidenceGroup) activePredecessors(members map[string]codexEvidenceMember) map[string]bool {
	var active map[string]bool
	for _, r := range g.Relations {
		if r.Kind != codexReplacement || r.State != codexConfirmed || members[r.From].GroupOnly || !r.valid(members) {
			continue
		}
		if active == nil {
			active = make(map[string]bool)
		}
		active[r.From] = true
	}
	return active
}

// Deduplicate identical observations. Conflicts for one slot or one relation
// are errors; sorting must never break a tie between contradictory originals.
func (g *codexEvidenceGroup) normalize(digest string) error {
	members := make(map[string]codexEvidenceMember, len(g.Members))
	slots := make(map[string]string, len(g.Members))
	if len(g.Members) == 0 || g.Pending && g.Closed {
		return errCodexEvidence
	}
	for _, m := range g.Members {
		if !m.valid(digest) || g.Closed && (m.Unverified || m.Generation == "" || m.Boundary == "") {
			return errCodexEvidence
		}
		if prev, ok := members[m.ID]; ok {
			if codexEvidenceHash("record", prev, prev.Candidate) != codexEvidenceHash("record", m, m.Candidate) {
				return errCodexEvidence
			}
			continue
		}
		if slots[m.Slot] != "" {
			return errCodexEvidence
		}
		slots[m.Slot] = m.ID
		if slot := m.legacySlot(digest); slot != "" {
			if slots[slot] != "" {
				return errCodexEvidence
			}
			slots[slot] = m.dualID()
		}
		members[m.ID] = m
	}
	if len(g.activePredecessors(members)) != 0 {
		return errCodexEvidence
	}
	g.Members = slices.Clone(g.Members)
	slices.SortFunc(g.Members, func(a, b codexEvidenceMember) int { return strings.Compare(a.ID, b.ID) })
	g.Members = slices.CompactFunc(g.Members, func(a, b codexEvidenceMember) bool { return a.ID == b.ID })
	g.Relations = slices.Clone(g.Relations)
	slices.SortFunc(g.Relations, func(a, b codexEvidenceRelation) int { return strings.Compare(a.key(), b.key()) })
	for i, r := range g.Relations {
		if !r.valid(members) {
			return errCodexEvidence
		}
		if i > 0 && g.Relations[i-1].key() == r.key() && g.Relations[i-1].State != r.State {
			return errCodexEvidence
		}
	}
	g.Relations = slices.CompactFunc(g.Relations, func(a, b codexEvidenceRelation) bool { return a.key() == b.key() })
	return nil
}

type codexEvidenceRow struct {
	Key string
	Raw []byte
}

type codexEvidenceSnapshot struct {
	Groups []codexEvidenceGroup
	// Includes legacy members and members without a verifiable carrier.
	Unassigned []codexEvidenceMember
	// Mutually inconsistent copies of a slot are alternatives, never two
	// independent executions or a first-row winner.
	Conflicts  map[string][]codexResponseCandidate
	Revoked    []string
	Incomplete bool
}

func codexEvidenceRowID(key, scope string) string {
	return codexEvidenceHash("row", key, scope)
}

func codexGuardianTurnKey(digest, thread, turn string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return codexLedgerKey(digest, "guardian-turn-v1", enc([]byte(thread))+":"+enc([]byte(turn)))
}

func codexEvidenceRowMatches(key, digest string, r *codexResponseEvidence) bool {
	if r == nil || len(r.Representations) == 0 || codexResponseDigest(key) != digest ||
		r.Warning != "" && r.Warning != codexResponseConflict {
		return false
	}
	for _, c := range r.Representations {
		if c.Kind == codexRawProof {
			continue
		}
		if r.Scope == codexExecution && c.Kind == codexExecution && key == codexLedgerKey(digest, codexExecution, c.Thread) {
			return true
		}
		if c.Kind == codexGuardian && (r.Scope == codexGuardian || r.Scope == "unplaced" || r.Scope == codexExecution) {
			// Match the entire identifier. A colon can belong to a short
			// key's thread, and the turn format has its own scope segment.
			if key == codexLedgerKey(digest, codexGuardian, c.Thread) || key == codexGuardianTurnKey(digest, c.Thread, c.Turn) {
				if r.Scope != codexExecution || slices.ContainsFunc(r.Representations, func(x codexResponseCandidate) bool { return x.Kind == codexExecution && codexMatchingRequester(x, c) }) {
					return true
				}
			}
		}
	}
	return false
}

// Build all references from one partition, never from a caller-selected winner.
// Only the lexicographically first row stores a group's body.
func encodeCodexEvidence(digest string, events []Event, groups []codexEvidenceGroup) ([]codexEvidenceRow, error) {
	if !codexHex(digest, 32) || len(events) == 0 {
		return nil, errCodexEvidence
	}
	members := make(map[string]codexEvidenceMember)
	legacySlots := make(map[string]bool)
	byKey := make(map[string]Event, len(events))
	for _, e := range events {
		if _, dup := byKey[e.Key]; dup || e.Facts == nil || !codexEvidenceRowMatches(e.Key, digest, e.Facts.codexResponse) {
			return nil, errCodexEvidence
		}
		byKey[e.Key] = e
	}
	refs := make(map[string]codexEvidenceRef, len(events))
	for _, g := range groups {
		if err := g.normalize(digest); err != nil {
			return nil, err
		}
		for _, m := range g.Members {
			if _, dup := members[m.Slot]; dup || legacySlots[m.Slot] {
				return nil, errCodexEvidence
			}
			if slot := m.legacySlot(digest); slot != "" {
				if _, dup := members[slot]; dup || legacySlots[slot] {
					return nil, errCodexEvidence
				}
				legacySlots[slot] = true
			}
			members[m.Slot] = m
		}
		g.Keys = slices.Clone(g.Keys)
		slices.Sort(g.Keys)
		g.Keys = slices.Compact(g.Keys)
		if len(g.Keys) == 0 {
			return nil, errCodexEvidence
		}
		g.Rows = nil
		groupRows := &codexResponseEvidence{}
		for _, m := range g.Members {
			groupRows.Representations = append(groupRows.Representations, m.Candidate)
		}
		for _, k := range g.Keys {
			e, ok := byKey[k]
			if !ok {
				return nil, errCodexEvidence
			}
			groupRows.Scope = e.Facts.codexResponse.Scope
			if !codexEvidenceRowMatches(k, digest, groupRows) {
				return nil, errCodexEvidence
			}
			g.Rows = append(g.Rows, codexEvidenceRowID(k, groupRows.Scope))
		}
		ref := g.reference(digest)
		for i, k := range g.Keys {
			if _, dup := refs[k]; dup {
				return nil, errCodexEvidence
			}
			ref.Group = nil
			if i == 0 {
				ref.Group = &g
			}
			refs[k] = ref
		}
	}
	if len(refs) != len(byKey) {
		return nil, errCodexEvidence
	}
	// Derive the compatibility list once. Every physical row must already
	// agree with this partition, including copies of non-winning members.
	list := make([]codexResponseCandidate, 0, len(members))
	fingerprints := make(map[string]string, len(members))
	for slot, m := range members {
		list = append(list, m.Candidate)
		fingerprints[slot] = codexEvidenceHash("copy", m.Candidate)
	}
	slices.SortFunc(list, codexCandidateOrder)
	var rows []codexEvidenceRow
	for _, k := range slices.Sorted(maps.Keys(refs)) {
		e := byKey[k]
		f := *e.Facts
		rollout := *f.codexResponse
		seen := make(map[string]bool, len(list))
		for _, c := range rollout.Representations {
			slot := codexEvidenceSlot(digest, c)
			if fingerprints[slot] != codexEvidenceHash("copy", c) {
				return nil, errCodexEvidence
			}
			seen[slot] = true
		}
		if len(seen) != len(members) {
			return nil, errCodexEvidence
		}
		rollout.Representations = list
		f.codexResponse = &rollout
		e.Facts = &f
		ref := refs[k]
		raw, err := encodeRequestFactsWithEvidence(e, &ref)
		if err != nil {
			return nil, err
		}
		rows = append(rows, codexEvidenceRow{Key: k, Raw: []byte(raw.String)})
	}
	return rows, nil
}

// Keep the unprojected writer result separate from decoded RequestFacts. A
// nil pointer is meaningful only if that exact member really contained null.
type codexMemberCopy struct {
	candidate    codexResponseCandidate
	fingerprint  string
	intact       bool
	legacy       bool
	alternatives map[string]codexResponseCandidate
	rows         int
}

type codexDecodedRow struct {
	key   string
	id    string
	scope string
	ref   codexEvidenceRef
}

func readCodexEvidenceRow(digest string, row codexEvidenceRow, copies map[string]*codexMemberCopy) (codexDecodedRow, error) {
	result := codexDecodedRow{key: row.Key}
	obj, ok := codexObject(row.Raw)
	rollout, shape := codexObject(obj["codex_rollout"])
	var originals []json.RawMessage
	if !ok || !shape || json.Unmarshal(rollout["representations"], &originals) != nil {
		return result, errCodexEvidence
	}
	intact := make([]bool, len(originals))
	for i, raw := range originals {
		fields, unique := codexObject(raw)
		intact[i] = unique && fields["Facts"] != nil
	}
	var f RequestFacts
	if err := f.Scan(row.Raw); err != nil {
		return result, errCodexEvidence
	}
	r := f.codexResponse
	if !codexEvidenceRowMatches(row.Key, digest, r) || len(r.Representations) != len(originals) {
		return result, errCodexEvidence
	}
	result.id = codexEvidenceRowID(row.Key, r.Scope)
	result.scope = r.Scope
	block, versioned := obj["evidence_v1"]
	if versioned {
		var ref codexEvidenceRef
		if json.Unmarshal(block, &ref) == nil && ref.Version == codexEvidenceVersion && ref.Digest == digest && codexOriginalJSON(block, ref) {
			result.ref = ref
		}
	}
	// Scope and measured are required compatibility fields. Neither is
	// evidence of a match. The top-level Facts may belong to another member.
	header := codexOriginalJSON(rollout["scope"], r.Scope) && codexOriginalJSON(rollout["measured"], r.Measured)
	for key := range rollout {
		switch key {
		case "representations", "scope", "measured", "warning":
		default:
			header = false
		}
	}
	for key := range obj {
		if key != "codex_rollout" && strings.EqualFold(key, "codex_rollout") || key != "evidence_v1" && strings.EqualFold(key, "evidence_v1") {
			header = false
		}
	}
	if !header {
		result.ref = codexEvidenceRef{}
	}
	seen := make(map[string]bool, len(originals))
	for i, c := range r.Representations {
		if !validCodexRepresentation(c) {
			return result, errCodexEvidence
		}
		slot := codexEvidenceSlot(digest, c)
		whole := header && intact[i] && codexOriginalJSON(originals[i], c)
		fingerprint := codexEvidenceHash("copy", c)
		copy := copies[slot]
		if copy == nil {
			copy = &codexMemberCopy{candidate: c, fingerprint: fingerprint, intact: true, legacy: true}
			copies[slot] = copy
		}
		if copy.fingerprint != fingerprint {
			if copy.alternatives == nil {
				copy.alternatives = map[string]codexResponseCandidate{copy.fingerprint: copy.candidate}
			}
			copy.alternatives[fingerprint] = c
		}
		copy.intact = copy.intact && whole
		copy.legacy = copy.legacy && !versioned
		if !seen[slot] {
			copy.rows++
			seen[slot] = true
		}
	}
	return result, nil
}

func (r codexDecodedRow) carrier(rows map[string]codexDecodedRow) (codexEvidenceGroup, bool) {
	if r.ref.Group == nil || r.ref.Carrier != r.id {
		return codexEvidenceGroup{}, false
	}
	g := *r.ref.Group
	if len(g.Rows) == 0 || len(g.Members) == 0 {
		return codexEvidenceGroup{}, false
	}
	want := g.reference(r.ref.Digest)
	for i, id := range g.Rows {
		row, ok := rows[id]
		if !ok || (i == 0) != (row.ref.Group != nil) || i > 0 && row.key <= g.Keys[i-1] {
			return codexEvidenceGroup{}, false
		}
		ref := row.ref
		ref.Group = nil
		if ref != want {
			return codexEvidenceGroup{}, false
		}
		g.Keys = append(g.Keys, row.key)
	}
	return g, true
}

// Every compatibility list covers the whole digest. As on write, check each
// row against its own group's originals, before applying current revocations.
func (g codexEvidenceGroup) matchesRows(rows map[string]codexDecodedRow, members map[string]codexEvidenceMember) bool {
	local := codexResponseEvidence{Representations: make([]codexResponseCandidate, 0, len(members))}
	for _, m := range members {
		local.Representations = append(local.Representations, m.Candidate)
	}
	for _, id := range g.Rows {
		row := rows[id]
		local.Scope = row.scope
		if !codexEvidenceRowMatches(row.key, row.ref.Digest, &local) {
			return false
		}
	}
	return true
}

// Resolve a complete digest before any key change. The callback supplies
// independent checkpoint/locator evidence; nil means no such evidence.
// Invalid new blocks never turn into old originals merely by losing fields.
func decodeCodexEvidence(digest string, input []codexEvidenceRow, verify func(codexResponseCandidate) codexEvidenceOrigin) (codexEvidenceSnapshot, error) {
	var out codexEvidenceSnapshot
	if !codexHex(digest, 32) || len(input) == 0 {
		return out, errCodexEvidence
	}
	copies := make(map[string]*codexMemberCopy)
	rows := make(map[string]codexDecodedRow, len(input))
	keys := make(map[string]bool, len(input))
	for _, row := range input {
		r, err := readCodexEvidenceRow(digest, row, copies)
		if err != nil {
			return out, err
		}
		if _, dup := rows[r.id]; dup || keys[r.key] {
			return out, errCodexEvidence
		}
		keys[r.key] = true
		rows[r.id] = r
	}
	origins := make(map[string]codexEvidenceOrigin)
	for slot, copy := range copies {
		if copy.alternatives != nil {
			if out.Conflicts == nil {
				out.Conflicts = make(map[string][]codexResponseCandidate)
			}
			for _, id := range slices.Sorted(maps.Keys(copy.alternatives)) {
				out.Conflicts[slot] = append(out.Conflicts[slot], copy.alternatives[id])
			}
			out.Incomplete = true
		} else if verify != nil {
			origin := verify(copy.candidate)
			if !codexHex(origin.Generation, 16) {
				origin.Generation = ""
			}
			origins[slot] = origin
		}
	}
	claims := make(map[string]int)
	var groups []codexEvidenceGroup
	for _, r := range rows {
		if g, ok := r.carrier(rows); ok {
			groups = append(groups, g)
			for _, m := range g.Members {
				claims[m.Slot]++
				if copy := copies[m.Slot]; copy != nil && m.Legacy != nil {
					m.Candidate = copy.candidate
					claims[m.legacySlot(digest)]++
				}
			}
		}
	}
	assigned := make(map[string]bool)
	for _, g := range groups {
		byID := make(map[string]codexEvidenceMember, len(g.Members))
		for _, m := range g.Members {
			copy := copies[m.Slot]
			if copy == nil || copy.alternatives != nil || claims[m.Slot] != 1 || !copy.intact || copy.rows != len(rows) {
				g.Closed = false
				out.Incomplete = true
				continue
			}
			m.Candidate = copy.candidate
			legacySlot := m.legacySlot(digest)
			if !m.valid(digest) || legacySlot != "" && (claims[legacySlot] != 1 || copies[legacySlot] != nil) {
				g.Closed = false
				out.Incomplete = true
				continue
			}
			byID[m.ID] = m
		}
		if !g.matchesRows(rows, byID) {
			out.Incomplete = true
			continue
		}
		revoked := make(map[string]bool)
		for _, m := range byID {
			assigned[m.Slot] = true
			origin := origins[m.Slot]
			if origin.Revoked || origin.Generation != "" && m.Generation != "" && origin.Generation != m.Generation ||
				codexHex(origin.Boundary, 32) && m.Boundary != "" && origin.Boundary != m.Boundary {
				revoked[m.ID] = true
				out.Revoked = append(out.Revoked, m.ID)
			} else if m.Generation != "" && origin.Generation == "" {
				m.Unverified = true
				byID[m.ID] = m
			}
			if m.Unverified || m.Generation == "" || m.Boundary == "" {
				g.Closed = false
				out.Incomplete = true
			}
		}
		// A successor revoked now can still prove a past retirement. Check
		// the stored endpoints before pruning, without promoting an unknown
		// or unverified replacement to a confirmation.
		if g.discardConflictingReplacements() {
			out.Incomplete = true
			g.Closed = false
		}
		active := g.activePredecessors(byID)
		for id := range revoked {
			delete(byID, id)
		}
		if len(byID) == 0 {
			continue
		}
		g.Members = g.Members[:0]
		for id, m := range byID {
			if active[id] {
				// Earlier writers could leave the old member eligible. Keep
				// its grouping facts, but neither its votes nor negative inferences.
				m.GroupOnly = true
				byID[id] = m
				out.Incomplete = true
				g.Closed = false
			}
			g.Members = append(g.Members, m)
		}
		var relations []codexEvidenceRelation
		for _, edge := range g.Relations {
			if revoked[edge.From] || revoked[edge.To] {
				continue
			}
			if byID[edge.From].Unverified || byID[edge.To].Unverified {
				edge.State, edge.Value = codexUnknown, nil
			}
			if !edge.valid(byID) {
				out.Incomplete = true
				g.Closed = false
				continue
			}
			relations = append(relations, edge)
		}
		g.Relations = relations
		if err := g.normalize(digest); err != nil {
			return codexEvidenceSnapshot{}, err
		}
		out.Groups = append(out.Groups, g)
	}
	for slot, copy := range copies {
		if assigned[slot] || copy.alternatives != nil {
			continue
		}
		c := copy.candidate
		origin := origins[slot]
		if origin.Revoked {
			out.Revoked = append(out.Revoked, slot)
			continue
		}
		origin.Original = origin.Original && copy.legacy && copy.intact && copy.rows == len(rows)
		p, trusted := codexLegacyMember(c, origin)
		m := newCodexMember(digest, c, "", "", p)
		m.Unverified = !trusted
		out.Incomplete = true
		out.Unassigned = append(out.Unassigned, m)
	}
	slices.Sort(out.Revoked)
	slices.SortFunc(out.Groups, func(a, b codexEvidenceGroup) int { return strings.Compare(a.Keys[0], b.Keys[0]) })
	slices.SortFunc(out.Unassigned, func(a, b codexEvidenceMember) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
