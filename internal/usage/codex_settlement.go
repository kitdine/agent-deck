package usage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type codexSettlementMode uint8

const (
	codexSnapshotRead codexSettlementMode = iota
	codexSourceObservation
	codexFinalObservation
)

type codexObservationState uint8

const (
	// A retained checkpoint is not a positive observation. This is also
	// the state of an unvisited, failed or concurrently changed source.
	codexRetained codexObservationState = iota
	codexVerified
	codexMissing
)

// Settle one whole response digest. Snapshot holds the surviving historical
// facts (including legacy uncertainty). Added contains only genuinely new
// endpoints, never a replay of an old endpoint with its history stripped.
// State is keyed by member ID, so a new generation cannot observe its
// predecessor. Before is used only to retain a carrier and to map stable
// physical executions for the ledger swap. Neither its keys nor its amounts
// participate in measurement.
type codexSettlementInput struct {
	Digest   string
	Mode     codexSettlementMode
	Snapshot codexEvidenceSnapshot
	Added    []codexEvidenceMember
	State    map[string]codexObservationState
	Before   []codexLedgerRow

	// Each set identifies a witnessed vote with ambiguous endpoints.
	// Without such evidence, no meeting is always a possible history.
	Witnesses [][]codexEvidenceRelation
	// Transient request ranks for intact legacy endpoints. No rank means
	// the original cannot rule out a meeting. Never persist these as IDs.
	localRequest map[string]int

	// The caller supplies the remaining per-digest admission and search
	// budgets. Decoding and the SQL transaction have separate costs.
	ByteLimit, StepLimit int64
}

type codexSettlement struct {
	Events   []Event
	Groups   []codexEvidenceGroup
	Values   map[string]codexTokenVector // includes reasoning and total. Absent for unresolved usage.
	Carrier  map[string]string           // new key -> actual member, including unmeasured anchors
	Previous map[string]string           // new key -> old key, only for the same measured execution
	// Unplaced key -> the possible executions name different models. An
	// empty model alone only says that one of them is unknown.
	ModelConflict map[string]bool
	Bytes, Steps  int64
}

var errCodexSettlementLimit = errors.New("Codex settlement budget exhausted")

type codexParentTurn struct{ thread, turn string }

type codexSettlementWork struct {
	ctx        context.Context
	in         codexSettlementInput
	out        codexSettlement
	members    map[string]codexEvidenceMember
	closed     map[string]bool
	pending    map[string]bool
	replaced   map[string][]codexEvidenceRelation
	fresh      map[string]bool
	prior      map[string]codexEvidenceRelation
	owners     map[string]codexLedgerRow
	historical map[codexParentTurn]bool
	linkedTurn map[string]bool
	candidates []codexResponseCandidate
	rows       []codexSettlementRow
}

func (w *codexSettlementWork) charge(bytes int64) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if bytes < 0 || bytes > w.in.ByteLimit-w.out.Bytes || w.out.Steps >= w.in.StepLimit {
		return errCodexSettlementLimit
	}
	w.out.Steps++
	w.out.Bytes += bytes
	return nil
}

// Count variable-length storage using the actual private representation.
// The compatibility list is shared in memory and repeated on disk.
func (w *codexSettlementWork) reserve(v any) error {
	if err := w.charge(0); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return errCodexEvidence
	}
	return w.charge(int64(len(data)))
}

func settleCodexEvidence(ctx context.Context, in codexSettlementInput) (codexSettlement, error) {
	w := codexSettlementWork{
		ctx: ctx, in: in, members: make(map[string]codexEvidenceMember),
		closed: make(map[string]bool), fresh: make(map[string]bool),
		pending: make(map[string]bool), replaced: make(map[string][]codexEvidenceRelation),
		prior: make(map[string]codexEvidenceRelation), owners: make(map[string]codexLedgerRow),
		historical: make(map[codexParentTurn]bool),
		linkedTurn: make(map[string]bool),
		out:        codexSettlement{Carrier: make(map[string]string), Previous: make(map[string]string)},
	}
	w.out.Values = make(map[string]codexTokenVector)
	if err := w.run(); err != nil {
		return codexSettlement{}, err
	}
	return w.out, nil
}

func (w *codexSettlementWork) run() error {
	in := w.in
	if err := w.charge(0); err != nil {
		return err
	}
	if !codexHex(in.Digest, 32) || in.Mode > codexFinalObservation || in.Mode == codexSnapshotRead && len(in.Added) != 0 {
		return errCodexEvidence
	}
	if len(in.Snapshot.Conflicts) != 0 {
		return w.conflictingCopies()
	}
	revoked := map[string]bool{}
	for _, id := range in.Snapshot.Revoked {
		if err := w.charge(int64(len(id))); err != nil {
			return err
		}
		revoked[id] = true
	}
	for _, set := range in.Witnesses {
		if len(set) == 0 {
			return errCodexEvidence
		}
		if err := w.reserve(set); err != nil {
			return err
		}
	}
	slots := map[string]string{}
	add := func(m codexEvidenceMember, closed, fresh bool) error {
		if !fresh && (revoked[m.ID] || revoked[m.Slot]) {
			return nil
		}
		if err := w.reserve(m); err != nil {
			return err
		}
		if err := w.reserve(m.Candidate); err != nil {
			return err
		}
		if !m.valid(in.Digest) || in.State[m.ID] > codexMissing || revoked[m.ID] {
			return errCodexEvidence
		}
		if prev, ok := w.members[m.ID]; ok {
			if codexEvidenceHash("copy", prev, prev.Candidate) != codexEvidenceHash("copy", m, m.Candidate) {
				return errCodexEvidence
			}
			return nil
		}
		if slots[m.Slot] != "" {
			return errCodexEvidence
		}
		slots[m.Slot] = m.ID
		if slot := m.legacySlot(in.Digest); slot != "" {
			if slots[slot] != "" {
				return errCodexEvidence
			}
			slots[slot] = m.ID
		}
		w.members[m.ID], w.closed[m.ID], w.fresh[m.ID] = m, closed, fresh
		return nil
	}
	// A verified partition of distinct requester turns is structural
	// evidence. Keep that partition when one execution has since been
	// revoked. An unpaired warning on its own proves no extra request.
	turns := map[string]map[string]bool{}
	for _, g := range in.Snapshot.Groups {
		var parent codexParentTurn
		single, linked := true, false
		for _, m := range g.Members {
			if g.Pending {
				w.pending[m.ID] = true
			}
			if c := m.Candidate; c.Kind == codexGuardian {
				key := codexParentTurn{c.Thread, c.Turn}
				if parent.thread != "" && parent != key {
					single = false
				}
				parent = key
			}
			if err := add(m, g.Closed, false); err != nil {
				return err
			}
		}
		for _, r := range g.Relations {
			if err := w.reserve(r); err != nil {
				return err
			}
			if r.Kind == codexGroupLink && r.State == codexConfirmed && revoked[r.From] {
				c := w.members[r.To].Candidate
				if c.Kind == codexGuardian {
					w.historical[codexParentTurn{c.Thread, c.Turn}] = true
				}
			}
			if revoked[r.From] || revoked[r.To] {
				continue
			}
			if !r.valid(w.members) {
				return errCodexEvidence
			}
			if old, ok := w.prior[r.key()]; ok && old.State != r.State {
				return errCodexEvidence
			}
			w.prior[r.key()] = r
			if r.Kind == codexGroupLink && r.State == codexConfirmed {
				linked = true
			}
			if r.Kind == codexReplacement {
				w.replaced[r.From] = append(w.replaced[r.From], r)
			}
		}
		// A pending sibling still establishes its own turn through a
		// surviving, verified link. Its omitted edges remain unknown.
		if single && parent.thread != "" && (g.Closed || g.Pending && linked) {
			if turns[parent.thread] == nil {
				turns[parent.thread] = map[string]bool{}
			}
			turns[parent.thread][parent.turn] = true
			if linked {
				w.linkedTurn[parent.thread] = true
			}
		}
	}
	for thread, set := range turns {
		if len(set) > 1 {
			for turn := range set {
				w.historical[codexParentTurn{thread, turn}] = true
			}
		}
	}
	for _, m := range in.Snapshot.Unassigned {
		if err := add(m, false, false); err != nil {
			return err
		}
	}
	for _, m := range in.Added {
		if err := add(m, false, true); err != nil {
			return err
		}
	}
	for _, row := range in.Before {
		if err := w.charge(0); err != nil {
			return err
		}
		id := slots[codexEvidenceSlot(in.Digest, codexResponseCandidate{Source: row.path, Offset: row.offset})]
		m := w.members[id]
		c := m.Candidate
		if id == "" || w.fresh[id] || c.Thread != row.session || c.Turn != row.turn || c.At != row.at || c.Offset != row.offset {
			continue
		}
		if _, ok := w.owners[id]; ok {
			return errCodexEvidence
		}
		w.owners[id] = row
	}
	if err := w.partition(); err != nil {
		return err
	}
	return w.publish()
}

// A bucket represents either one execution thread or one requester turn.
// Its links are direct matches, not a transitive equivalence relation.
type codexSettlementBucket struct {
	parent codexParentTurn
	thread string
	ids    []string
	links  []*codexSettlementBucket
	seen   bool
}

type codexSettlementPart struct {
	*codexSettlementWork
	children, parents []*codexSettlementBucket
	group             codexEvidenceGroup
	relations         map[string]codexEvidenceRelation
	votes             []codexEvidenceRelation
	raw               map[codexRawKey][]codexEvidenceMember
	orphanConflict    bool
	complete          bool
}

func (w *codexSettlementWork) partition() error {
	children := map[string]*codexSettlementBucket{}
	parents := map[codexParentTurn]*codexSettlementBucket{}
	var buckets []*codexSettlementBucket
	ids := slices.Sorted(maps.Keys(w.members))
	for _, id := range ids {
		if err := w.charge(0); err != nil {
			return err
		}
		c := w.members[id].Candidate
		switch c.Kind {
		case codexExecution:
			b := children[c.Thread]
			if b == nil {
				b = &codexSettlementBucket{thread: c.Thread}
				children[c.Thread] = b
				buckets = append(buckets, b)
			}
			b.ids = append(b.ids, id)
		case codexGuardian:
			key := codexParentTurn{c.Thread, c.Turn}
			b := parents[key]
			if b == nil {
				b = &codexSettlementBucket{parent: key}
				parents[key] = b
				buckets = append(buckets, b)
			}
			b.ids = append(b.ids, id)
		}
	}
	for _, id := range ids {
		c := w.members[id].Candidate
		if c.Kind == codexRawProof && children[c.Thread] != nil {
			children[c.Thread].ids = append(children[c.Thread].ids, id)
		}
	}
	for _, b := range buckets {
		if b.thread == "" {
			continue
		}
		linked := map[*codexSettlementBucket]bool{}
		for _, id := range b.ids {
			c := w.members[id].Candidate
			g := parents[codexParentTurn{c.Requester, c.RootTurn}]
			if g != nil && !linked[g] && c.Role == codexGuardian && codexMatchingRequester(c, w.members[g.ids[0]].Candidate) {
				linked[g] = true
				b.links = append(b.links, g)
				g.links = append(g.links, b)
			}
		}
	}
	// An unmatched requester cannot prove another execution using an ID
	// alone. Coalesce unproved turns on the same thread into one warning.
	unresolved := map[string]*codexSettlementBucket{}
	for _, b := range buckets {
		if b.thread != "" || len(b.links) != 0 || w.historical[b.parent] {
			continue
		}
		if first := unresolved[b.parent.thread]; first != nil {
			first.ids = append(first.ids, b.ids...)
			b.seen = true
		} else {
			unresolved[b.parent.thread] = b
		}
	}
	for _, b := range buckets {
		if b.seen {
			continue
		}
		p := codexSettlementPart{codexSettlementWork: w, relations: map[string]codexEvidenceRelation{}, complete: w.in.Mode == codexFinalObservation}
		p.orphanConflict = b.thread == "" && len(b.links) == 0 && !w.historical[b.parent] && (len(children) > 0 || len(parents) > 1)
		queue := []*codexSettlementBucket{b}
		b.seen = true
		for len(queue) > 0 {
			x := queue[0]
			queue = queue[1:]
			if x.thread != "" {
				p.children = append(p.children, x)
			} else {
				p.parents = append(p.parents, x)
			}
			for _, id := range x.ids {
				m := w.members[id]
				p.group.Members = append(p.group.Members, m)
				if w.in.State[id] == codexRetained {
					p.complete = false
				}
			}
			for _, next := range x.links {
				if !next.seen {
					queue = append(queue, next)
					next.seen = true
				}
			}
		}
		// If the last primary was truly revoked, a structural predecessor
		// and its raw record cannot bring the old occurrence back.
		if !slices.ContainsFunc(p.group.Members, func(m codexEvidenceMember) bool {
			return !m.GroupOnly && m.Candidate.Kind != codexRawProof
		}) {
			continue
		}
		if err := p.settle(); err != nil {
			return err
		}
	}
	return nil
}

func codexIdentified(m codexEvidenceMember) bool {
	return !m.Unverified && m.Generation != "" && m.Boundary != ""
}

// Removing an execution from a closed partition leaves no pair to check
// on its requester-only side. Preserve that existing closure only for
// unchanged members of a distinct turn with a still-linked sibling. The
// sibling stays pending, so the digest still requires finalization.
func (p *codexSettlementPart) keepClosedRequest() bool {
	if len(p.children) != 0 || len(p.parents) != 1 {
		return false
	}
	key := p.parents[0].parent
	if !p.historical[key] || !p.linkedTurn[key.thread] {
		return false
	}
	for _, m := range p.group.Members {
		if !p.closed[m.ID] || !codexIdentified(m) {
			return false
		}
	}
	return true
}

func (p *codexSettlementPart) settle() error {
	g := &p.group
	g.Pending = p.in.Mode == codexSourceObservation && !p.keepClosedRequest() ||
		p.in.Mode == codexFinalObservation && !p.complete
	g.Closed = !g.Pending && !p.orphanConflict
	p.raw = map[codexRawKey][]codexEvidenceMember{}
	byID := map[string]bool{}
	for _, m := range g.Members {
		byID[m.ID] = true
		if c := m.Candidate; c.Kind == codexRawProof {
			k := codexRawKey{c.Source, c.Thread, c.Turn, c.Role, m.Generation, m.Boundary, m.Usage.Value}
			p.raw[k] = append(p.raw[k], m)
		}
		if !codexIdentified(m) {
			g.Closed = false
		}
		if p.in.Mode == codexSnapshotRead {
			g.Pending = g.Pending || p.pending[m.ID]
			g.Closed = g.Closed && p.closed[m.ID] && !g.Pending
		}
		if m.Legacy == nil && m.Candidate.Corroborated && !p.closed[m.ID] && !p.fresh[m.ID] {
			// The old writer did not identify the second endpoint. A closed
			// negative set would lose its uncertainty on the next read.
			g.Closed = false
		}
	}
	for _, m := range g.Members {
		if err := p.charge(0); err != nil {
			return err
		}
		if m.Candidate.Kind == codexExecution {
			if err := p.localProofs(m); err != nil {
				return err
			}
		}
	}
	for _, parent := range p.parents {
		for _, child := range parent.links {
			for _, id := range child.ids {
				if err := p.charge(0); err != nil {
					return err
				}
				a := p.members[id]
				if a.Candidate.Kind != codexExecution || !codexMatchingRequester(a.Candidate, p.members[parent.ids[0]].Candidate) {
					continue
				}
				for _, other := range parent.ids {
					b := p.members[other]
					if err := p.relate(codexGroupLink, a, b, true); err != nil {
						return err
					}
					if err := p.relate(codexGuardianVote, a, b, len(parent.links) == 1 && len(child.links) == 1); err != nil {
						return err
					}
				}
			}
		}
	}
	for id := range byID {
		for _, r := range p.replaced[id] {
			if byID[r.To] {
				p.relations[r.key()] = r
			}
		}
	}
	if err := p.allocate(); err != nil {
		return err
	}
	for _, r := range p.relations {
		g.Relations = append(g.Relations, r)
	}
	if err := g.normalize(p.in.Digest); err != nil {
		return err
	}
	for _, m := range g.Members {
		p.candidates = append(p.candidates, m.Candidate)
	}
	p.out.Groups = append(p.out.Groups, *g)
	return nil
}

// All uses of an endpoint ask the same question: can its original vector
// have all six components? A shared null disjunction excludes every use.
// A possible vector never becomes a confirmed vote by passing this test.
func (p *codexSettlementPart) relate(kind string, a, b codexEvidenceMember, unique bool) error {
	if err := p.charge(0); err != nil {
		return err
	}
	r := codexEvidenceRelation{Kind: kind, From: a.ID, To: b.ID}
	if kind == codexDualVote {
		r.To = a.dualID()
	}
	key := r.key()
	prev, known := p.prior[key]
	link := kind == codexGroupLink
	if !link && (a.GroupOnly || b.GroupOnly || a.Usage.Value != b.Usage.Value || !a.Usage.possible() || !b.Usage.possible()) {
		return nil
	}
	verified := p.in.State[a.ID] == codexVerified && p.in.State[b.ID] == codexVerified
	observe := p.in.Mode != codexSnapshotRead && verified && unique
	if link {
		// A direct request match supplies structure even after loss of
		// one source. It says nothing about when the two lived together.
		observe = p.in.Mode == codexFinalObservation && p.in.State[a.ID] != codexRetained && p.in.State[b.ID] != codexRetained
	} else if kind == codexGuardianVote {
		observe = observe && p.in.Mode == codexFinalObservation
	}
	if known && prev.State == codexConfirmed {
		r = prev
	} else {
		if observe && codexIdentified(a) && codexIdentified(b) {
			r.State = codexConfirmed
			if !link {
				r.Value = a.Candidate.Usage
			}
			if !r.valid(p.members) {
				r.State, r.Value = "", nil
			}
		}
		if r.State == "" {
			switch {
			case known:
				r = prev
			case !p.fresh[a.ID] && !p.fresh[b.ID] && (!p.closed[a.ID] || !p.closed[b.ID]):
				r.State = codexUnknown
			case p.group.Closed:
				return nil
			default:
				// Open snapshots cannot use omission for a known negative.
				// Keep the endpoints distinct from old, unrecorded pairs.
				r.State = codexRevoked
			}
		}
	}
	if r.State == codexRevoked && p.group.Closed {
		return nil
	}
	if err := p.reserve(r); err != nil {
		return err
	}
	p.relations[key] = r
	if !link && r.State != codexRevoked && (unique || r.State == codexConfirmed) {
		p.votes = append(p.votes, r)
	}
	return nil
}

func (p *codexSettlementPart) localProofs(m codexEvidenceMember) error {
	if m.GroupOnly || !m.Usage.possible() {
		return nil
	}
	c := m.Candidate
	if c.Pair == "dual" && c.Corroborated {
		if old := m.Legacy; old != nil {
			if old.Last.possible() && old.Total != nil && m.Cumulative != nil && old.Total.Value == m.Cumulative.Value && old.Total.possible() && m.Cumulative.possible() {
				if err := p.relate(codexDualVote, m, m, true); err != nil {
					return err
				}
			}
		} else if !p.closed[m.ID] && !p.fresh[m.ID] {
			// Old writers kept the cumulative comparison but could lose
			// the endpoint. Its flags admit a possible past vote only.
			p.votes = append(p.votes, codexEvidenceRelation{Kind: codexDualVote, From: m.ID, State: codexUnknown})
		}
	}
	x, haveExecution := p.in.localRequest[m.ID]
	for _, b := range p.raw[codexRawKey{c.Source, c.Thread, c.Turn, c.Role, m.Generation, m.Boundary, m.Usage.Value}] {
		// Keep the historical edge, but only admit it as a possible vote
		// if no verified intervening execution separates its endpoints.
		y, haveRaw := p.in.localRequest[b.ID]
		if err := p.relate(codexRawVote, m, b, !haveExecution || !haveRaw || x == y); err != nil {
			return err
		}
	}
	return nil
}

type codexRawKey struct {
	source, thread, turn, role, generation, boundary string
	vector                                           codexTokenVector
}

type codexSettlementRow struct {
	group          int
	parent         codexParentTurn
	scope          string
	carrier        string
	executionModel string
	modelConflict  bool
	measured       bool
	value          codexTokenVector
	warn           bool
}

func (r *codexSettlementRow) disagree() {
	r.measured, r.warn, r.value = false, true, codexTokenVector{}
}

// Assignment precedes voting. Only a thread with multiple direct matches
// branches. All its copies remain one execution in every assignment.
func (p *codexSettlementPart) allocate() error {
	if len(p.parents) == 0 {
		row, err := p.measure(nil, p.children, true)
		if err == nil {
			p.rows = append(p.rows, row)
		}
		return err
	}
	if len(p.parents) == 1 {
		row, err := p.measure(p.parents[0], p.children, true)
		if err != nil {
			return err
		}
		if p.orphanConflict {
			row.disagree()
		}
		p.rows = append(p.rows, row)
		return nil
	}
	assigned := map[*codexSettlementBucket][]*codexSettlementBucket{}
	var shared []*codexSettlementBucket
	for _, b := range p.children {
		if len(b.links) == 1 {
			assigned[b.links[0]] = append(assigned[b.links[0]], b)
		} else {
			shared = append(shared, b)
		}
	}
	// A single execution with several possible parents is still one
	// execution. No particular Guardian key or cross-thread vote is proved.
	if len(p.children) == 1 {
		row, err := p.measure(nil, p.children, false)
		if err != nil {
			return err
		}
		row.warn = true
		p.rows = append(p.rows, row)
		return nil
	}
	type consensus struct {
		row  codexSettlementRow
		seen int
	}
	results := map[*codexSettlementBucket]consensus{}
	rounds := 0
	var search func(int) error
	search = func(i int) error {
		if err := p.charge(0); err != nil {
			return err
		}
		if i < len(shared) {
			b := shared[i]
			for _, parent := range b.links {
				list := assigned[parent]
				assigned[parent] = append(list, b)
				if err := search(i + 1); err != nil {
					return err
				}
				assigned[parent] = list
			}
			return nil
		}
		rounds++
		for _, parent := range p.parents {
			if len(assigned[parent]) == 0 {
				continue
			}
			row, err := p.measure(parent, assigned[parent], false)
			if err != nil {
				return err
			}
			c := results[parent]
			if c.seen == 0 {
				c.row = row
			} else {
				if !row.measured || row.value != c.row.value {
					c.row.disagree()
				}
				c.row.modelConflict = c.row.modelConflict || row.modelConflict ||
					row.executionModel != "" && c.row.executionModel != "" && row.executionModel != c.row.executionModel
				if row.executionModel != c.row.executionModel {
					c.row.executionModel = ""
				}
				if row.scope != c.row.scope || p.members[row.carrier].Candidate.Thread != p.members[c.row.carrier].Candidate.Thread {
					c.row.scope, c.row.carrier, c.row.warn = "unplaced", parent.ids[0], true
				}
			}
			c.seen++
			results[parent] = c
		}
		return nil
	}
	if err := search(0); err != nil {
		return err
	}
	if rounds == 0 {
		return errCodexEvidence
	}
	// Never add a measured row for an optional occurrence. Keep the
	// attribution gap on the common occurrences of this component.
	start := len(p.rows)
	for _, parent := range p.parents {
		c := results[parent]
		if c.seen == rounds {
			p.rows = append(p.rows, c.row)
		}
	}
	if len(p.rows) == start {
		// No stable parent. There is at least one occurrence, but the
		// number and assignment are unsettled.
		r := results[p.parents[0]].row
		r.scope, r.carrier = "unplaced", p.parents[0].ids[0]
		r.disagree()
		p.rows = append(p.rows, r)
	}
	if len(p.rows)-start < len(p.parents) {
		for i := start; i < len(p.rows); i++ {
			p.rows[i].warn = true
		}
	}
	return nil
}

// Voting is by vector, never by frequency. For a fixed allocation, a
// positive vote requires presence of *all* components on both endpoints.
// Thus every possible use of one endpoint has the same presence assignment.
// An endpoint that cannot satisfy that assignment was excluded in relate.
type codexAmounts struct {
	value         codexTokenVector
	any, conflict bool
}

func (s *codexAmounts) add(v codexTokenVector) {
	if !s.any {
		s.value, s.any = v, true
	} else if s.value != v {
		s.conflict = true
	}
}

func (s codexAmounts) unique() bool { return s.any && !s.conflict }

type codexOccurrence struct {
	*codexSettlementPart
	primary, request []string
	included         map[string]bool
	proofs           []codexEvidenceRelation
	witnesses        [][]codexEvidenceRelation
	previous         []string
}

func (p *codexSettlementPart) measure(parent *codexSettlementBucket, children []*codexSettlementBucket, fixed bool) (codexSettlementRow, error) {
	o := codexOccurrence{codexSettlementPart: p, included: map[string]bool{}}
	row := codexSettlementRow{group: len(p.out.Groups), scope: codexExecution}
	if parent != nil {
		row.parent = parent.parent
		o.request = parent.ids
		for _, id := range o.request {
			o.included[id] = true
		}
	}
	for _, child := range children {
		for _, id := range child.ids {
			if p.members[id].Candidate.Kind == codexExecution {
				o.primary = append(o.primary, id)
			}
			o.included[id] = true
		}
	}
	if len(children) == 0 {
		o.primary = o.request
		row.scope = codexGuardian
	}
	for _, r := range p.votes {
		if !o.included[r.From] || r.Kind != codexDualVote && !o.included[r.To] {
			continue
		}
		o.proofs = append(o.proofs, r)
	}
	for _, r := range p.relations {
		if r.Kind == codexReplacement && r.State == codexUnknown && o.included[r.From] && o.included[r.To] {
			o.previous = append(o.previous, r.From)
		}
	}
	for _, set := range p.in.Witnesses {
		if o.included[set[0].From] {
			o.witnesses = append(o.witnesses, set)
		}
	}
	if fixed && p.complete && len(children) == 1 {
		if err := o.replace(); err != nil {
			return row, err
		}
	}
	amount, err := o.histories()
	if err != nil {
		return row, err
	}
	row.measured, row.value = amount.unique(), amount.value
	if !row.measured {
		row.disagree()
	} else if len(children) > 0 {
		row.executionModel, row.modelConflict = o.commonExecutionModel()
	}
	if len(children) > 1 {
		// The parent supplies only a physical anchor, never a price,
		// owner, or a deciding vote between candidate execution threads.
		row.scope, row.warn = "unplaced", true
		row.carrier = o.best(o.request, codexAmounts{})
	} else {
		row.carrier = o.best(o.primary, amount)
		if len(children) > 0 && parent != nil {
			id := o.best(o.request, amount)
			_, held := o.owners[row.carrier]
			_, parentHeld := o.owners[id]
			// A provisional publication cannot transfer a surviving
			// execution or reclaim an established requester subtotal.
			move := row.carrier == "" || p.in.State[row.carrier] == codexMissing && p.in.State[id] != codexMissing
			if o.group.Pending && (held || parentHeld) {
				move = parentHeld && !held
			}
			if id != "" && move {
				row.carrier, row.scope = id, codexGuardian
			}
		}
	}
	if row.carrier == "" {
		return row, errCodexEvidence
	}
	return row, nil
}

// The model can be known even when the execution thread is not. Only
// execution candidates for this allocation contribute to that agreement.
// Without a common model the second result tells two different models from
// a candidate whose model is not known.
func (o *codexOccurrence) commonExecutionModel() (string, bool) {
	var model string
	unknown, disagree := false, false
	for _, id := range o.primary {
		m := o.members[id]
		switch {
		case m.GroupOnly:
		case m.Candidate.Model == "":
			unknown = true
		case model != "" && model != m.Candidate.Model:
			disagree = true
		default:
			model = m.Candidate.Model
		}
	}
	if unknown || disagree {
		return "", disagree
	}
	return model, false
}

func (o *codexOccurrence) live(r codexEvidenceRelation) bool {
	return o.in.State[r.From] == codexVerified && (r.Kind == codexDualVote || o.in.State[r.To] == codexVerified)
}

// A new owner is not a successor proof. Only a unique independently
// corroborated live vector may retire a missing predecessor. GroupOnly
// prevents later rereads from recreating its local proofs.
func (o *codexOccurrence) replace() error {
	var active codexAmounts
	var successors []string
	for _, r := range o.proofs {
		if !o.live(r) {
			continue
		}
		active.add(o.members[r.From].Usage.Value)
		if r.State != codexConfirmed {
			continue
		}
		successors = append(successors, r.From)
		if r.Kind == codexGuardianVote {
			successors = append(successors, r.To)
		}
	}
	if !active.unique() || len(successors) == 0 {
		return nil
	}
	retired := map[string]bool{}
	for i, m := range o.group.Members {
		if m.GroupOnly || m.Candidate.Kind == codexRawProof || !codexIdentified(m) || o.in.State[m.ID] != codexMissing || m.Usage.Value == active.value {
			continue
		}
		for _, id := range successors {
			if err := o.charge(0); err != nil {
				return err
			}
			r := codexEvidenceRelation{From: m.ID, To: id, Kind: codexReplacement, State: codexConfirmed}
			if !r.valid(o.members) {
				continue
			}
			m.GroupOnly = true
			o.group.Members[i], o.members[m.ID] = m, m
			retired[m.ID] = true
			if err := o.reserve(r); err != nil {
				return err
			}
			o.relations[r.key()] = r
			break
		}
	}
	if len(retired) == 0 {
		return nil
	}
	for key, r := range o.relations {
		if r.Kind != codexGroupLink && (retired[r.To] || retired[r.From] && r.Kind != codexReplacement) {
			delete(o.relations, key)
		}
	}
	return nil
}

func (o *codexOccurrence) histories() (codexAmounts, error) {
	// A partially overwritten replacement changes the available primary
	// records as well as every vote incident on its predecessor. Explore
	// that decision once per member, never independently for each edge.
	slices.Sort(o.previous)
	o.previous = slices.Compact(o.previous)
	excluded := map[string]bool{}
	var answer codexAmounts
	found := false
	var visit func(int) error
	visit = func(i int) error {
		if err := o.charge(0); err != nil {
			return err
		}
		if i < len(o.previous) {
			if err := visit(i + 1); err != nil {
				return err
			}
			if found && !answer.unique() {
				return nil
			}
			id := o.previous[i]
			excluded[id] = true
			err := visit(i + 1)
			delete(excluded, id)
			return err
		}
		got, ok, err := o.outcome(excluded)
		if err != nil || !ok {
			return err
		}
		if !found {
			answer, found = got, true
		} else if !got.unique() || got.value != answer.value {
			answer.conflict = true
		}
		return nil
	}
	if err := visit(0); err != nil {
		return codexAmounts{}, err
	}
	if !found {
		return codexAmounts{}, errCodexEvidence
	}
	return answer, nil
}

func (o *codexOccurrence) outcome(excluded map[string]bool) (codexAmounts, bool, error) {
	var active, all, late codexAmounts
	for _, id := range o.primary {
		if err := o.charge(0); err != nil {
			return codexAmounts{}, false, err
		}
		m := o.members[id]
		if m.GroupOnly || excluded[id] {
			continue
		}
		all.add(m.Usage.Value)
		if o.in.State[id] != codexMissing {
			active.add(m.Usage.Value)
		}
	}
	if !active.any {
		for _, id := range o.request {
			m := o.members[id]
			if !m.GroupOnly && !excluded[id] && o.in.State[id] != codexMissing {
				late.add(m.Usage.Value)
			}
		}
	}
	base := all
	if active.any {
		base = active
	} else if late.any && !all.conflict {
		base = late
	}
	if !base.any {
		return codexAmounts{}, false, nil
	}

	// The set of possible positive votes is monotone. Without an explicit
	// witness the empty subset must also be tried. With one, at least one
	// surviving edge of each witnessed set must be usable. Edges carrying
	// different vectors cannot share a complete endpoint, so testing the
	// possible vectors and the no-meeting case suffices; enumerating all
	// subsets of equal votes would only re-count the same answer.
	var votes, retained codexAmounts
	eligible := map[string]bool{}
	forced := false
	for _, r := range o.proofs {
		if err := o.charge(0); err != nil {
			return codexAmounts{}, false, err
		}
		if excluded[r.From] || excluded[r.To] || o.members[r.From].GroupOnly || o.members[r.To].GroupOnly {
			continue
		}
		eligible[r.key()] = true
		v := o.members[r.From].Usage.Value
		votes.add(v)
		if r.State == codexConfirmed {
			forced = true
			if o.in.State[r.From] == codexMissing || o.in.State[r.To] == codexMissing {
				retained.add(v)
			}
		}
	}
	for _, witness := range o.witnesses {
		if !slices.ContainsFunc(witness, func(r codexEvidenceRelation) bool { return eligible[r.key()] }) {
			return codexAmounts{}, false, nil
		}
		forced = true
	}
	if o.group.Pending && retained.unique() {
		return retained, true, nil
	}
	if !votes.any {
		return base, true, nil
	}
	if !forced && (!base.unique() || base.value != votes.value) {
		votes.conflict = true
	}
	return votes, true, nil
}

func (o *codexOccurrence) best(ids []string, amount codexAmounts) string {
	best := ""
	for _, id := range ids {
		m := o.members[id]
		if m.GroupOnly || amount.unique() && m.Usage.Value != amount.value {
			continue
		}
		if best == "" || o.prefer(id, best) {
			best = id
		}
	}
	return best
}

func (o *codexOccurrence) prefer(id, prior string) bool {
	_, held := o.owners[id]
	_, wasHeld := o.owners[prior]
	if o.group.Pending && held != wasHeld {
		return held
	}
	live, oldLive := o.in.State[id] != codexMissing, o.in.State[prior] != codexMissing
	if live != oldLive {
		return live
	}
	a, b := o.members[id].Candidate, o.members[prior].Candidate
	if (a.Model != "") != (b.Model != "") {
		return a.Model != ""
	}
	return codexCandidateOrder(a, b) < 0
}

func (w *codexSettlementWork) publish() error {
	anchors := map[string]int{}
	for _, r := range w.rows {
		anchors[r.parent.thread]++
	}
	slices.SortFunc(w.candidates, codexCandidateOrder)
	// Count the encoded compatibility list once, then debit its exact
	// size per projected row without constructing k copies.
	list, err := json.Marshal(w.candidates)
	if err != nil {
		return errCodexEvidence
	}
	listBytes := int64(len(list))
	for _, r := range w.rows {
		if err := w.charge(0); err != nil {
			return err
		}
		m := w.members[r.carrier]
		c := m.Candidate
		key := codexLedgerKey(w.in.Digest, codexExecution, c.Thread)
		if parent := r.parent; parent.thread != "" {
			key = codexLedgerKey(w.in.Digest, codexGuardian, parent.thread)
			if anchors[parent.thread] > 1 {
				enc := base64.RawURLEncoding.EncodeToString
				key = codexLedgerKey(w.in.Digest, "guardian-turn-v1", enc([]byte(parent.thread))+":"+enc([]byte(parent.turn)))
			}
		}
		if w.out.Carrier[key] != "" {
			return errCodexEvidence
		}
		if r.scope == "unplaced" {
			c.Model, c.Facts, c.Usage = r.executionModel, nil, &r.value
		}
		e := codexLedgerEvent(key, r.scope, c, r.measured, r.warn || c.Pair == "compaction_partial", w.candidates)
		if r.scope == "unplaced" && r.modelConflict {
			if w.out.ModelConflict == nil {
				w.out.ModelConflict = make(map[string]bool)
			}
			w.out.ModelConflict[key] = true
		}
		if err := w.charge(listBytes); err != nil {
			return err
		}
		if err := w.reserve(e); err != nil {
			return err
		}
		if r.measured {
			w.out.Values[key] = r.value
		}
		w.out.Carrier[key] = m.ID
		g := &w.out.Groups[r.group]
		g.Keys = append(g.Keys, key)
		w.out.Events = append(w.out.Events, e)
		if old, ok := w.owners[m.ID]; ok && r.measured && r.scope == codexExecution && codexIdentified(m) &&
			old.evidence.Measured && old.evidence.Scope == codexExecution && slices.ContainsFunc(old.evidence.Representations, func(v codexResponseCandidate) bool {
			return v.Kind == c.Kind && v.Source == c.Source && v.Offset == c.Offset && v.Thread == c.Thread && v.Turn == c.Turn && v.At == c.At && v.Usage != nil && *v.Usage == r.value
		}) {
			w.out.Previous[key] = old.key
		}
	}
	slices.SortFunc(w.out.Events, func(a, b Event) int { return strings.Compare(a.Key, b.Key) })
	for i := range w.out.Groups {
		slices.Sort(w.out.Groups[i].Keys)
	}
	slices.SortFunc(w.out.Groups, func(a, b codexEvidenceGroup) int { return strings.Compare(a.Keys[0], b.Keys[0]) })
	return w.ctx.Err()
}

// A missing value is unknown, not a counterexample. Join the facts of two
// copies of one response field by field: an absent field takes the value of
// the other copy, and only two present, different values conflict. The
// result does not depend on the order of the copies. After a conflict the
// caller must discard the result.
func joinCodexFacts(dst, a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Pointer:
		switch {
		case a.IsNil():
			dst.Set(b)
			return true
		case b.IsNil():
			dst.Set(a)
			return true
		case a.Type().Elem().Kind() == reflect.Struct:
			joined := reflect.New(a.Type().Elem())
			ok := joinCodexFacts(joined.Elem(), a.Elem(), b.Elem())
			dst.Set(joined)
			return ok
		}
		dst.Set(a)
		return reflect.DeepEqual(a.Interface(), b.Interface())
	case reflect.Struct:
		ok := true
		for i := range a.NumField() {
			if a.Type().Field(i).IsExported() {
				ok = joinCodexFacts(dst.Field(i), a.Field(i), b.Field(i)) && ok
			}
		}
		return ok
	case reflect.String, reflect.Slice:
		// The zero value is the absent one. A flag has no absent value
		// and so compares like a number.
		if a.IsZero() || a.Kind() == reflect.Slice && a.Len() == 0 {
			dst.Set(b)
			return true
		}
		dst.Set(a)
		return b.IsZero() || b.Kind() == reflect.Slice && b.Len() == 0 || reflect.DeepEqual(a.Interface(), b.Interface())
	}
	dst.Set(a)
	return reflect.DeepEqual(a.Interface(), b.Interface())
}

// A copy that carries no request facts is stored as the base facts of its
// response. They state nothing about the request, so they are absent facts.
func joinCodexRequestFacts(a, b *RequestFacts, aAt, bAt string) (*RequestFacts, bool) {
	absent := func(f *RequestFacts, at string) bool {
		plain := *f
		plain.codexResponse = nil
		return reflect.DeepEqual(plain, RequestFacts{Source: "codex_jsonl", ObservedAt: at, Association: "rollout_response"})
	}
	switch {
	case absent(a, aAt):
		joined := *b
		return &joined, true
	case absent(b, bAt):
		joined := *a
		return &joined, true
	}
	joined := *a
	ok := joinCodexFacts(reflect.ValueOf(&joined).Elem(), reflect.ValueOf(*a), reflect.ValueOf(*b))
	return &joined, ok
}

// What the copies of one event have already been found to disagree on. A
// conflict is final: a later copy cannot supply a value for it.
type codexCopyConflict struct{ pricing, turn bool }

// Conflicting copies at one immutable slot are alternatives. Only a
// read-only projection can use them until the source has been reconciled:
// the codec cannot write either alternative as the sole original.
func (w *codexSettlementWork) conflictingCopies() error {
	if w.in.Mode != codexSnapshotRead {
		return errCodexEvidence
	}
	slots := slices.Sorted(maps.Keys(w.in.Snapshot.Conflicts))
	in := w.in
	in.Snapshot.Conflicts = nil
	in.Snapshot.Unassigned = slices.Clone(in.Snapshot.Unassigned)
	first := true
	conflicts := map[string]*codexCopyConflict{}
	var visit func(int) error
	visit = func(i int) error {
		if err := w.charge(0); err != nil {
			return err
		}
		if i < len(slots) {
			slot := slots[i]
			for _, c := range w.in.Snapshot.Conflicts[slot] {
				if c.Usage == nil {
					return errCodexEvidence
				}
				v, ok := codexStoredVector(*c.Usage, true)
				if !ok || codexEvidenceSlot(in.Digest, c) != slot {
					return errCodexEvidence
				}
				m := newCodexMember(in.Digest, c, "", "", v)
				m.Unverified = true
				in.Snapshot.Unassigned = append(in.Snapshot.Unassigned, m)
				if err := visit(i + 1); err != nil {
					return err
				}
				in.Snapshot.Unassigned = in.Snapshot.Unassigned[:len(in.Snapshot.Unassigned)-1]
			}
			return nil
		}
		in.ByteLimit = w.in.ByteLimit - w.out.Bytes
		in.StepLimit = w.in.StepLimit - w.out.Steps
		out, err := settleCodexEvidence(w.ctx, in)
		if err != nil {
			return err
		}
		w.out.Bytes += out.Bytes
		w.out.Steps += out.Steps
		if first {
			w.out.Events = out.Events
			w.out.Carrier = out.Carrier
			w.out.Values = out.Values
			w.out.ModelConflict = out.ModelConflict
			first = false
			return nil
		}
		other := map[string]Event{}
		for _, e := range out.Events {
			other[e.Key] = e
		}
		for i, e := range w.out.Events {
			b, ok := other[e.Key]
			c := e.Facts.codexResponse
			if conflicts[e.Key] == nil {
				conflicts[e.Key] = &codexCopyConflict{}
			}
			conflict := conflicts[e.Key]
			// The turn index is supplied with the model, also outside the
			// member identity. Zero is the existing "no turn" value, so a
			// copy without a turn adopts the turn of the other; two
			// different turns confirm none.
			if ok && !conflict.turn {
				switch {
				case e.TurnIndex == 0:
					w.out.Events[i].TurnIndex = b.TurnIndex
				case b.TurnIndex != 0 && b.TurnIndex != e.TurnIndex:
					w.out.Events[i].TurnIndex = 0
					conflict.turn = true
				}
			}
			reset := func() {
				conflict.pricing = true
				w.out.Events[i].Model = ""
				w.out.Events[i].Facts = &RequestFacts{Source: "codex_jsonl", ObservedAt: e.EventAt, Association: "rollout_response", codexResponse: c}
			}
			if !ok || !b.Facts.codexResponse.Measured || !c.Measured || w.out.Values[e.Key] != out.Values[e.Key] {
				c.Measured, c.Warning = false, codexResponseConflict
				w.out.Events[i].Tokens = nil
				delete(w.out.Values, e.Key)
			} else if b.Facts.codexResponse.Scope != c.Scope || b.SessionID != e.SessionID {
				c.Scope, c.Warning = "unplaced", codexResponseConflict
			} else if w.out.Carrier[e.Key] == out.Carrier[e.Key] {
				// Model and request facts are late pricing evidence outside
				// the member identity. Copies may disagree on them alone.
				// Keep the agreed amount, scope and carrier. A copy that
				// lacks a model or a fact adds nothing against the other,
				// so the known value stands. Two different values leave no
				// agreed pricing basis: confirm no amount rather than
				// default to either alternative.
				if w.out.ModelConflict[e.Key] || out.ModelConflict[e.Key] {
					reset()
				} else if !conflict.pricing {
					model := e.Model
					if model == "" {
						model = b.Model
					}
					joined, factsAgreed := joinCodexRequestFacts(e.Facts, b.Facts, e.EventAt, b.EventAt)
					if factsAgreed && (b.Model == "" || e.Model == "" || b.Model == e.Model) {
						joined.codexResponse = c
						w.out.Events[i].Model, w.out.Events[i].Facts = model, joined
					} else {
						reset()
					}
				}
				continue
			}
			reset()
			delete(w.out.Carrier, e.Key)
		}
		return nil
	}
	if err := visit(0); err != nil {
		return err
	}
	if first {
		return errCodexEvidence
	}
	return nil
}
