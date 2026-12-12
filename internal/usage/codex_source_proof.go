package usage

import (
	"context"
	"slices"
)

// A capture is opt-in. The normal importer still reduces and stores its
// original candidates and cursor. Only the proof reader retains masks.
type codexProofCapture struct {
	generation string
	prefix     int64
	prior      codexCursorVectors
	native     *codexNativeTail
	observed   map[int64]codexSourceVectors
	pairs      map[int64]int // native offset -> index chosen by the existing reducer
	covered    []codexLegacyProof
}

type codexSourceVectors struct {
	usage, cumulative *codexVectorEvidence
}

// Independent legacy rows and compaction partners have no native dual
// endpoint in the codec. Keep their observations separate from the admitted
// event delta. Only a unique match has a partner.
type codexLegacyProof struct {
	ID, Turn, At, Partner string
	Offset                int64
	Last, Total           *codexVectorEvidence
}

type codexSourceProof struct {
	path, generation string
	prefix           int64
	Events           []Event
	Members          map[string][]codexEvidenceMember
	Legacy           []codexLegacyProof
	// Multi-response snapshots have no single partner and never enter
	// the legacy pairing index or contribute an additional usage event.
	Covered []codexLegacyProof
	Vectors codexCursorVectors
}

// The caller verifies the logical source and prefix before carrying a
// generation across captures. A verified old cursor may still lack masks
// and endpoint IDs. Preserve that uncertainty until the source is reread.
func newCodexProofReducer(state *parseState, path string, prefix int64, replay codexReplayEvidence, generation string, prior codexCursorEvidence) (*codexSourceReducer, error) {
	if path == "" || prefix < 0 || !codexHex(generation, 16) {
		return nil, errCodexEvidence
	}
	p := &codexProofCapture{
		generation: generation, prefix: prefix, observed: make(map[int64]codexSourceVectors), pairs: make(map[int64]int),
	}
	if prefix > 0 {
		p.native = state.codexRollout.NativeTail
		if prior.Generation == "" {
			v, err := codexTailVectors(state.codexRollout)
			if err != nil {
				return nil, err
			}
			p.prior = v
		} else {
			if prior.Generation != generation || !prior.Vectors.matches(state.codexRollout) {
				return nil, errCodexEvidence
			}
			p.prior = prior.Vectors
		}
	}
	return &codexSourceReducer{state: state, path: path, fromCursor: prefix > 0, replay: replay, proof: p}, nil
}

func (p *codexProofCapture) observe(offset int64, usage, cumulative map[string]any, exact bool) {
	var v codexSourceVectors
	if u, ok := codexObservedVector(usage, exact); ok {
		v.usage = &u
	} else if exact {
		return
	}
	if total, ok := codexObservedVector(cumulative, false); ok {
		v.cumulative = &total
	}
	p.observed[offset] = v
}

func (p *codexProofCapture) pair(offset int64, index int) {
	if p != nil {
		p.pairs[offset] = index
	}
}

// Resolve the original member, never the temporary candidate inserted by
// reduce. Its response-time pricing and request identity survive a tail fill.
type codexTailLookup func(digest, id string) (codexEvidenceMember, error)

func (p *codexProofCapture) priorMember(path string, lookup codexTailLookup) (codexEvidenceMember, error) {
	t, v := p.native, p.prior
	if t == nil || v.NativeID == "" || lookup == nil {
		return codexEvidenceMember{}, errCodexEvidence
	}
	m, err := lookup(t.Digest, v.NativeID)
	if err != nil {
		return codexEvidenceMember{}, err
	}
	r := m.Candidate
	if m.ID != v.NativeID || m.Generation != p.generation || m.Boundary == "" || !m.valid(t.Digest) ||
		r.Source != path || r.Offset != t.Offset || r.Turn != t.Turn || r.Kind != codexExecution ||
		m.Usage != *v.NativeUsage || (m.Cumulative == nil) != (v.NativeCumulative == nil) ||
		m.Cumulative != nil && *m.Cumulative != *v.NativeCumulative {
		return codexEvidenceMember{}, errCodexEvidence
	}
	return m, nil
}

// A revisit discards this entire pass. As in prepareSourceWithReplay, the
// caller restarts with a clean parseState and c.replay from the abandoned pass.
func (c *codexSourceReducer) reduceWithProof(ctx context.Context, q usageQueryer, lookup codexTailLookup) (*codexSourceProof, error) {
	p := c.proof
	if p == nil {
		return nil, errCodexEvidence
	}
	if q == nil && c.fromCursor && c.state.codexRollout.PendingContextOverflow && len(c.contexts) > 0 {
		// Without a committed prefix to query we cannot exclude a late
		// context for one of the turns dropped from the bounded cursor.
		c.revisit = true
	}
	if err := c.checkPendingContextOverflow(ctx, q, p.prefix); err != nil {
		return nil, err
	}
	events, _ := c.reduce()
	if c.revisit {
		return nil, nil
	}
	out := &codexSourceProof{path: c.path, generation: p.generation, prefix: p.prefix, Events: events,
		Members: make(map[string][]codexEvidenceMember), Vectors: p.prior}
	out.collectLegacy(c)
	if err := out.collectMembers(c, lookup); err != nil || c.revisit {
		return nil, err
	}
	return out, nil
}

func (p *codexProofCapture) legacyProof(path string, e Event) codexLegacyProof {
	v := p.observed[e.SourceOffset]
	id := codexEvidenceHash("legacy-record", path, p.generation, e.SourceOffset, e.SessionID, e.EventID, e.EventAt)
	return codexLegacyProof{ID: id, Turn: e.EventID, At: e.EventAt, Offset: e.SourceOffset, Last: v.usage, Total: v.cumulative}
}

func (out *codexSourceProof) collectLegacy(c *codexSourceReducer) {
	p := c.proof
	cursor := &c.state.codexRollout
	out.Covered = p.covered
	for _, o := range c.legacy {
		old := p.legacyProof(c.path, o.event)
		out.Legacy = append(out.Legacy, old)
		if t := cursor.LegacyTail; t != nil && t.Offset == old.Offset {
			out.Vectors.LegacyID, out.Vectors.LegacyLast, out.Vectors.LegacyTotal = old.ID, old.Last, old.Total
		}
	}
	if cursor.LegacyTail == nil {
		out.Vectors.LegacyID, out.Vectors.LegacyLast, out.Vectors.LegacyTotal = "", nil, nil
	}
	if cursor.CompactTail == nil {
		out.Vectors.CompactID, out.Vectors.Compact = "", nil
	}
}

func (out *codexSourceProof) collectMembers(c *codexSourceReducer, lookup codexTailLookup) error {
	p, cursor := c.proof, &c.state.codexRollout
	// Consecutive representations of one native request share its first
	// locator. Another execution closes that window. Ordinary raw can occur
	// on either side, but never searches past the adjacent request.
	var prev codexEvidenceMember
	var prevDigest string
	var pending []codexExactObservation
	if p.native != nil {
		prevDigest = p.native.Digest
	}
	for _, o := range c.exact {
		r := o.candidate
		if r.Offset < p.prefix && c.tailPair == nil {
			continue
		}
		if prev.ID == "" && p.native != nil && r.Kind != codexGuardian && o.digest == prevDigest && r.Turn == p.native.Turn {
			if p.prior.NativeID == "" {
				c.revisit = true
				return nil
			}
			m, err := p.priorMember(c.path, lookup)
			if err != nil {
				return err
			}
			prev = m
		}
		same := prev.ID != "" && o.digest == prevDigest && prev.Candidate.Turn == r.Turn
		if r.Kind == codexRawProof {
			if same {
				out.addRaw(o, prev.Boundary, p.observed[r.Offset])
			} else {
				pending = append(pending, o)
			}
			continue
		}
		var m codexEvidenceMember
		if r.Offset < p.prefix {
			if !same || prev.Candidate.Pair != "" || prev.Candidate.Compaction {
				return errCodexEvidence
			}
			m = prev
			m.Candidate.Pair, m.Candidate.Corroborated = r.Pair, r.Corroborated
			if m.Candidate.Model == "" {
				m.Candidate.Model = r.Model
			}
		} else {
			boundary := codexEvidenceHash("request", c.path, p.generation, r.Thread, r.Turn, o.digest, r.Offset)
			if r.Kind == codexExecution && same {
				boundary = prev.Boundary
			}
			v := p.observed[r.Offset]
			m = newCodexMember(o.digest, r, p.generation, boundary, *v.usage)
			m.Cumulative = v.cumulative
		}
		if r.Kind == codexExecution {
			for _, raw := range pending {
				if raw.digest == o.digest && raw.candidate.Turn == r.Turn {
					out.addRaw(raw, m.Boundary, p.observed[raw.candidate.Offset])
				}
			}
			pending = pending[:0]
			if j, ok := p.pairs[r.Offset]; ok {
				old := &out.Legacy[j]
				old.Partner = m.ID
				if r.Pair == "dual" && codexTime(old.At) != "" {
					m.Legacy = &codexDualEndpoint{Offset: old.Offset, At: old.At, Last: *old.Last, Total: old.Total}
					old.ID = m.dualID()
				}
			}
			if t := cursor.NativeTail; t != nil && t.Offset == r.Offset {
				out.Vectors.NativeID, out.Vectors.NativeUsage, out.Vectors.NativeCumulative = m.ID, &m.Usage, m.Cumulative
			}
			if cursor.CompactTail == r.Usage {
				out.Vectors.CompactID, out.Vectors.Compact = m.ID, &m.Usage
			}
			prev, prevDigest = m, o.digest
		}
		out.Members[o.digest] = append(out.Members[o.digest], m)
	}
	return nil
}

func (p *codexSourceProof) addRaw(o codexExactObservation, boundary string, v codexSourceVectors) {
	m := newCodexMember(o.digest, o.candidate, p.generation, boundary, *v.usage)
	p.Members[o.digest] = append(p.Members[o.digest], m)
}

// Reconcile one digest, including prior digests absent from a full reread.
// An append retains the verified prefix except for a filled native tail.
// Return only locators that actually vanished, including old dual endpoints.
func (p *codexSourceProof) reconcile(digest string, prior []codexEvidenceMember) ([]codexEvidenceMember, []string) {
	added := p.Members[digest]
	active := make(map[string]bool)
	var members []codexEvidenceMember
	for _, m := range added {
		active[m.ID] = true
		if id := m.dualID(); id != "" {
			active[id] = true
		}
	}
	var withdrawn []string
	for _, m := range prior {
		// A newly tagged cursor cannot confer its generation on an older
		// member, or by itself revoke that member's unexamined prefix.
		retained := (m.Generation == "" || m.Generation == p.generation) && m.Candidate.Offset < p.prefix && !active[m.ID]
		if m.Candidate.Source != p.path || retained {
			members = append(members, m)
			continue
		}
		if !active[m.ID] {
			withdrawn = append(withdrawn, m.ID)
		}
		if id := m.dualID(); id != "" && !active[id] {
			withdrawn = append(withdrawn, id)
		}
	}
	members = append(members, added...)
	slices.SortStableFunc(members, func(a, b codexEvidenceMember) int { return codexCandidateOrder(a.Candidate, b.Candidate) })
	return members, withdrawn
}

// Eligibility is local to this verified source. Only settlement can decide
// which pairs actually witnessed one another in a completed observation.
type codexLocalMatch struct {
	Kind, From, To string
	Value          codexTokenVector
}

func codexLocalEligibility(digest string, members []codexEvidenceMember) []codexLocalMatch {
	byID := make(map[string]codexEvidenceMember)
	raw := make(map[string][]string)
	var executions []string
	for _, m := range members {
		if _, seen := byID[m.ID]; seen || !m.valid(digest) {
			continue
		}
		byID[m.ID] = m
		switch m.Candidate.Kind {
		case codexRawProof:
			raw[m.Boundary] = append(raw[m.Boundary], m.ID)
		case codexExecution:
			executions = append(executions, m.ID)
		}
	}
	var matches []codexLocalMatch
	for _, id := range executions {
		m := byID[id]
		add := func(kind, to string) {
			r := codexEvidenceRelation{Kind: kind, From: m.ID, To: to, State: codexConfirmed, Value: &m.Usage.Value}
			if r.valid(byID) {
				matches = append(matches, codexLocalMatch{kind, m.ID, to, m.Usage.Value})
			}
		}
		if m.Legacy != nil {
			add(codexDualVote, m.dualID())
		}
		for _, id := range raw[m.Boundary] {
			add(codexRawVote, id)
		}
	}
	return matches
}
