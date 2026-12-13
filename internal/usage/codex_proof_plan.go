package usage

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"sync/atomic"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// A supplement is deferred until all ordinary captures have been consumed.
// In particular, body=false does not imply that coverage may be completed.
type usageSourceDecision struct {
	body, appendOnly, replay, reuse, supplement bool
}

func classifyUsageSources(inv Inventory, recovery map[string]bool, failures *ingest.FailureCache, proofs *codexProofPlan) map[string]usageSourceDecision {
	out := make(map[string]usageSourceDecision, len(inv.Entries))
	for _, path := range inv.Appended {
		out[path] = usageSourceDecision{body: true, appendOnly: true}
	}
	for _, paths := range [][]string{inv.Added, inv.Mutated} {
		for _, path := range paths {
			out[path] = usageSourceDecision{body: true}
		}
	}
	for _, entry := range inv.Entries {
		d := out[entry.Path]
		d.replay = recovery[entry.Path] || failures.NeedsReplay(entry.Path)
		d.body = d.body || d.replay
		if !d.body && failures.Known(entry.source()) == nil {
			if proofs != nil {
				src := proofs.sources[entry.Path]
				d.supplement = src != nil && len(src.targets) != 0
			}
			d.reuse = !d.supplement
		}
		out[entry.Path] = d
	}
	return out
}

// One plan belongs to the outer inventory. During parallel reduction its
// starting checkpoints and native tails are immutable. Only the round writer
// extends the plan, after the last batch has released its streams.
type codexProofPlan struct {
	sources map[string]*codexPlanSource
	byPath  map[string]map[string]bool
	pending map[string]bool
	limit   int64
	drained bool
}

type codexPlanSource struct {
	entry      InventoryEntry
	checkpoint usageCheckpoint
	meta       ingest.CodexRolloutMeta
	cursor     codexCursorEvidence
	native     *codexEvidenceMember
	targets    map[int64]codexProofTarget
	current    bool
	// Only the serial writer updates the accepted capture. A supplement
	// works on a copy until its own transaction commits.
	ranges []ingest.RangeProof
	// A conversion can expose old endpoints while validating the prefix.
	// The captured members do not make this source current.
	converting bool
	captured   atomic.Pointer[codexPrefixEvidence]
}

type codexPrefixEvidence struct {
	rawTail  *codexRawTail
	join     *codexRawJoin
	expected usageCheckpoint
	proof    *codexSourceProof
	validate func() error
	replayed bool
}

type codexProofTarget struct {
	digest       string
	member       codexEvidenceMember
	read, replay bool
	rebind       bool
}

// A receipt describes an actual source commit, including a tail fill or
// removal of an old representation. Failed or rolled back writes supply no
// receipt. The current group is reread; the receipt is not a copy of it.
type codexProofCommit struct {
	path       string
	checkpoint usageCheckpoint
	digests    []string
}

type codexProofSupplement struct {
	targets         map[int64]codexProofTarget
	limit           int64
	priorGeneration string
}

var errCodexProofLimit = errors.New("Codex proof budget exhausted")

// beginCodexProofRead opens the snapshot the proof plan reads in. It must not
// request sql.TxOptions{ReadOnly: true}: the SQLite driver maps that only to the
// deferred BEGIN it already issues when no _txlock is configured, so the hint
// buys nothing, while database/sql rejects it outright on any connection that
// does not forward driver.ConnBeginTx. Scan begins every Guardian round here,
// so such a rejection would fail the scan before it reaches publication. A
// deferred transaction takes no write lock, and these reads issue no write.
func beginCodexProofRead(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, nil)
}

func (s *Service) planCodexProof(ctx context.Context, inv Inventory, failures *ingest.FailureCache, limit int64) (*codexProofPlan, error) {
	if limit <= 0 {
		limit = ingest.DefaultBudget
	}
	p := &codexProofPlan{
		sources: make(map[string]*codexPlanSource), byPath: make(map[string]map[string]bool),
		pending: make(map[string]bool), limit: limit,
	}
	for _, entry := range inv.Entries {
		if entry.Client == "codex" {
			p.sources[entry.Path] = &codexPlanSource{entry: entry}
		}
	}
	tx, err := beginCodexProofRead(ctx, s.Store.DB)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = p.loadSources(ctx, tx, failures); err != nil {
		return nil, err
	}
	if err = p.census(ctx, tx, nil); err != nil {
		return nil, err
	}
	return p, tx.Commit()
}

// Load checkpoints in the same snapshot, including retained sources. A
// winner's source_path alone misses losing members kept under other keys.
func (p *codexProofPlan) loadSources(ctx context.Context, tx *sql.Tx, failures *ingest.FailureCache) error {
	rows, err := tx.QueryContext(ctx, `SELECT path,cursor,identity,size,modified_at,changed_at,prefix_hash,
COALESCE(session_id,''),turn_id,COALESCE(model,''),COALESCE(session_started_at,''),parser_version,codex_cumulative_json,thread_id
FROM usage_source_files WHERE turn_id GLOB 'codex-signal-cursor:*'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		c := usageCheckpoint{found: true}
		if err := rows.Scan(&path, &c.cursor, &c.identity, &c.size, &c.modified, &c.changed, &c.hash,
			&c.session, &c.turn, &c.model, &c.started, &c.parserVersion, &c.cumulative, &c.thread); err != nil {
			return err
		}
		src := p.sources[path]
		if src == nil {
			src = &codexPlanSource{}
			p.sources[path] = src
		}
		if err := src.bind(c); err != nil {
			return err
		}
		if failures.NeedsReplay(path) || failures.Known(src.entry.source()) != nil {
			src.current = false
			src.converting = false
		}
	}
	return rows.Err()
}

func (src *codexPlanSource) bind(c usageCheckpoint) error {
	state := parseState{turn: c.turn}
	_, prior, err := restoreCodexSignalWithEvidence(&state)
	if err != nil {
		return err
	}
	src.checkpoint, src.cursor, src.meta = c, prior, state.codexRollout.Meta
	e := src.entry
	src.current = e.Path != "" && e.Stable && e.readError == nil && c.found &&
		c.changed > 0 && c.changed == e.ChangedAt && c.modified == e.ModifiedAt &&
		c.identity == e.Identity && c.size == e.Size && c.cursor > 0 && !usageParserOutdated("codex", c.parserVersion)
	src.converting = e.Stable && e.readError == nil && ingest.CompressedIdentity(e.Identity) &&
		!ingest.CompressedIdentity(c.identity) && c.found && c.changed > 0 && c.cursor > 0 &&
		!usageParserOutdated("codex", c.parserVersion)
	return nil
}

func (src *codexPlanSource) owns(c codexResponseCandidate) bool {
	return src != nil && c.Offset >= 0 && c.Offset < src.checkpoint.cursor &&
		src.meta.Owner == c.Thread && src.meta.Role == c.Role &&
		(c.Kind != codexExecution || c.Requester == "" ||
			c.Requester == src.meta.RootThread && c.Requester == src.meta.Parent)
}

func (p *codexProofPlan) origin(c codexResponseCandidate) codexEvidenceOrigin {
	src := p.sources[c.Source]
	if !src.owns(c) {
		return codexEvidenceOrigin{}
	}
	return codexEvidenceOrigin{Original: true, Generation: src.cursor.Generation}
}

func (p *codexProofPlan) tailLookup(path string) codexTailLookup {
	return func(digest, id string) (codexEvidenceMember, error) {
		src := p.sources[path]
		if src != nil && src.native != nil && src.native.ID == id && src.native.valid(digest) {
			return *src.native, nil
		}
		return codexEvidenceMember{}, errCodexEvidence
	}
}

func (p *codexProofPlan) index(path, digest string) {
	if p.byPath[path] == nil {
		p.byPath[path] = make(map[string]bool)
	}
	p.byPath[path][digest] = true
}

// Scan the key index once, buffering at most one complete response digest.
// A later batch needs only the indexed ranges for changed digests. Missing
// facts still contribute a physical owner and unfinished work, never a vote.
func walkCodexProofRows(ctx context.Context, tx *sql.Tx, digests map[string]bool, limit int64,
	visit func(string, []codexEvidenceRow, []string) error) error {
	if digests != nil && len(digests) == 0 {
		return nil
	}
	from := "usage_events e"
	where := "e.event_key >= 'codex:response:' AND e.event_key < 'codex:response;'"
	args := []any{limit}
	if digests != nil {
		keys, err := json.Marshal(slices.Sorted(maps.Keys(digests)))
		if err != nil {
			return err
		}
		from = "json_each(?) d CROSS JOIN usage_events e"
		where = "e.event_key >= 'codex:response:'||d.value||':' AND e.event_key < 'codex:response:'||d.value||';'"
		args = append(args, string(keys))
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.source_path,
CASE WHEN length(CAST(f.facts_json AS BLOB)) <= ? THEN f.facts_json END, f.facts_json IS NOT NULL
FROM `+from+` LEFT JOIN usage_request_facts f ON f.event_key=e.event_key WHERE `+where+` ORDER BY e.event_key`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var digest string
	var group []codexEvidenceRow
	var paths []string
	var size int64
	for rows.Next() {
		var row codexEvidenceRow
		var path string
		var present bool
		if err := rows.Scan(&row.Key, &path, &row.Raw, &present); err != nil {
			return err
		}
		d := codexResponseDigest(row.Key)
		if !codexHex(d, 32) {
			return errCodexEvidence
		}
		if digest != "" && d != digest {
			if err := visit(digest, group, paths); err != nil {
				return err
			}
			group, paths, size = nil, nil, 0
		}
		size += int64(len(row.Key) + len(path) + len(row.Raw))
		if size > limit || present && row.Raw == nil {
			return errCodexProofLimit
		}
		digest, paths = d, append(paths, path)
		if present {
			group = append(group, row)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if digest != "" {
		return visit(digest, group, paths)
	}
	return nil
}

func (p *codexProofPlan) census(ctx context.Context, tx *sql.Tx, digests map[string]bool) error {
	return walkCodexProofRows(ctx, tx, digests, p.limit, func(digest string, rows []codexEvidenceRow, paths []string) error {
		for _, path := range paths {
			p.index(path, digest)
		}
		if len(rows) != len(paths) {
			p.pending[digest] = true
		}
		if len(rows) == 0 {
			return nil
		}
		snapshot, err := decodeCodexEvidence(digest, rows, func(c codexResponseCandidate) codexEvidenceOrigin {
			// Index before decoding drops revoked members. Their original
			// path may not own any physical row in this digest.
			p.index(c.Source, digest)
			o := p.origin(c)
			o.Original = o.Original && len(paths) == len(rows)
			return o
		})
		if err != nil {
			return err
		}
		if snapshot.Incomplete || len(snapshot.Revoked) != 0 {
			p.pending[digest] = true
		}
		for _, cs := range snapshot.Conflicts {
			for _, c := range cs {
				p.index(c.Source, digest)
			}
		}
		members := snapshot.Unassigned
		for _, group := range snapshot.Groups {
			if !group.Closed || group.Pending {
				p.pending[digest] = true
			}
			members = append(members, group.Members...)
		}
		return p.schedule(ctx, digest, members)
	})
}

// Local raw requires the same request boundary. A legacy raw with no
// boundary can only be resolved by the source reducer. Guardian matching
// instead uses the direct requester and the parent turn, not the execution
// turn. Bucket by all six values before enumerating potential matches.
func (p *codexProofPlan) schedule(ctx context.Context, digest string, members []codexEvidenceMember) error {
	type pairKey struct {
		path, thread, turn, role string
		value                    codexTokenVector
	}
	peers := make(map[pairKey][]codexEvidenceMember)
	type request struct{ path, turn string }
	first := make(map[request]int64)
	var executions []codexEvidenceMember
	for _, m := range members {
		c := m.Candidate
		src := p.sources[c.Source]
		if src != nil && src.cursor.Vectors.NativeID == m.ID && codexIdentified(m) {
			copy := m
			src.native = &copy
		}
		if src == nil || src.meta.Owner == "" || c.Offset >= src.checkpoint.cursor {
			p.pending[digest] = true
			continue
		}
		if !src.current {
			p.pending[digest] = true
			if !src.converting {
				continue
			}
		}
		if c.Kind == codexExecution {
			key := request{c.Source, c.Turn}
			if earlier, ok := first[key]; !ok || c.Offset < earlier {
				first[key] = c.Offset
			}
		}
		if m.GroupOnly || !m.Usage.possible() {
			continue
		}
		switch c.Kind {
		case codexExecution:
			executions = append(executions, m)
		case codexGuardian:
			key := pairKey{thread: c.Thread, turn: c.Turn, value: m.Usage.Value}
			peers[key] = append(peers[key], m)
		case codexRawProof:
			// A verified original with a generation but no boundary was
			// replayed and had no adjacent execution. Only an append can
			// give it a partner. The cursor handles that next request.
			if !m.Unverified && m.Generation != "" && m.Generation == src.cursor.Generation && m.Boundary == "" && src.owns(c) {
				continue
			}
			key := pairKey{c.Source, c.Thread, c.Turn, c.Role, m.Usage.Value}
			peers[key] = append(peers[key], m)
		}
	}
	for _, m := range executions {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := m.Candidate
		// Adjacent copies of one execution share its first boundary.
		// A digest alone cannot tell whether another request intervened.
		ambiguous := (m.Boundary == "" || m.Unverified) && first[request{c.Source, c.Turn}] != c.Offset
		if c.Pair == "dual" && c.Corroborated {
			old := m.Legacy
			if old == nil && (m.Cumulative == nil || m.Cumulative.possible()) {
				p.target(digest, m, true)
			} else if old != nil && old.Last.possible() && old.Total != nil && m.Cumulative != nil &&
				old.Total.possible() && m.Cumulative.possible() && old.Total.Value == m.Cumulative.Value {
				p.target(digest, m, ambiguous || !old.Last.complete() || !old.Total.complete() || !m.Cumulative.complete())
			}
		}
		for _, g := range peers[pairKey{thread: c.Requester, turn: c.RootTurn, value: m.Usage.Value}] {
			if codexMatchingRequester(c, g.Candidate) {
				// Plan the conversion's own decode without opening another
				// source for it until its checkpoint actually commits.
				x, y := p.sources[c.Source], p.sources[g.Candidate.Source]
				if !x.current || y.current {
					p.target(digest, m, ambiguous)
				}
				if !y.current || x.current {
					p.target(digest, g, false)
				}
			}
		}
		for _, raw := range peers[pairKey{c.Source, c.Thread, c.Turn, c.Role, m.Usage.Value}] {
			replay := !codexIdentified(m) || !codexIdentified(raw)
			if !replay && raw.Boundary != m.Boundary {
				continue
			}
			p.target(digest, m, replay)
			p.target(digest, raw, replay)
		}
	}
	return nil
}

func (p *codexProofPlan) target(digest string, m codexEvidenceMember, replay bool) {
	if !replay && m.Usage.complete() && codexIdentified(m) {
		return
	}
	src := p.sources[m.Candidate.Source]
	if src.targets == nil {
		src.targets = make(map[int64]codexProofTarget)
	}
	offset := m.Candidate.Offset
	t := src.targets[offset]
	t.digest, t.member = digest, m
	// An older writer can append without replacing unrelated facts. A
	// missing cursor binding cannot certify the old generation or carry its
	// request boundary across to a newly verified endpoint.
	t.rebind = m.Unverified && m.Generation != "" && src.cursor.Generation == ""
	t.replay = t.replay || replay || !src.owns(m.Candidate) || t.rebind && m.Legacy != nil
	t.read = !m.Usage.complete() || m.Unverified
	src.targets[offset] = t
	p.pending[digest] = true
}

type codexRawTail struct {
	digests  []string
	overflow bool
}

// The first admitted execution closes the old wait, even if a later
// execution has the same digest. Only the suffix reducer can supply the
// actual request boundary for that execution.
type codexRawJoin struct {
	digest    string
	execution int64
	slots     map[int64]bool
}

func (c *codexPrefixEvidence) resumeRaw(ctx context.Context, prefix, suffix *codexSourceReducer) error {
	cursor := &suffix.state.codexRollout
	cursor.RawProofs, cursor.ProofOverflow = c.rawTail.digests, c.rawTail.overflow
	// The suffix reduction now owns the cursor, including new waits.
	c.rawTail = nil
	for _, o := range suffix.exact {
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.candidate.Kind != codexExecution {
			continue
		}
		if !cursor.ProofOverflow && !slices.Contains(cursor.RawProofs, o.digest) {
			return nil
		}
		join := &codexRawJoin{digest: o.digest, execution: o.candidate.Offset, slots: map[int64]bool{}}
		last := prefix.state.codexRollout.NativeTail
		for _, m := range c.proof.Members[o.digest] {
			r := m.Candidate
			if r.Kind == codexRawProof && m.Boundary == "" && r.Turn == o.candidate.Turn && (last == nil || r.Offset > last.Offset) {
				join.slots[r.Offset] = true
			}
		}
		for i := len(prefix.exact) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return err
			}
			old := prefix.exact[i]
			if last != nil && old.candidate.Offset <= last.Offset {
				break
			}
			if old.candidate.Kind == codexRawProof && old.digest == o.digest && old.candidate.Turn == o.candidate.Turn && !join.slots[old.candidate.Offset] {
				// An unselected original still needs the ordinary revisit.
				return nil
			}
		}
		// Every matching raw in the live tail was verified in this decode.
		// Leave all other reasons to revisit to the ordinary reducer.
		cursor.RawProofs, cursor.ProofOverflow = nil, false
		if len(join.slots) != 0 {
			c.join = join
		}
		return nil
	}
	return nil
}

func (c *codexPrefixEvidence) finishRaw(suffix *codexSourceProof) error {
	if c.join == nil {
		return nil
	}
	j := c.join
	for _, m := range suffix.Members[j.digest] {
		if m.Candidate.Offset != j.execution || m.Candidate.Kind != codexExecution {
			continue
		}
		if !codexIdentified(m) || m.Generation != c.proof.generation {
			return ingest.ErrSourceChanged
		}
		ms := c.proof.Members[j.digest]
		for i, raw := range ms {
			if j.slots[raw.Candidate.Offset] {
				ms[i] = newCodexMember(j.digest, raw.Candidate, m.Generation, m.Boundary, raw.Usage)
			}
		}
		c.join = nil
		return nil
	}
	return ingest.ErrSourceChanged
}

// The ordinary writer could retain an exact raw in the ledger without
// retaining its wait in the signal. The proof reducer emits only bound
// members. Recover an unbound original only from that same full replay,
// never from a digest match or the absence of a reduced member alone.
func (src *codexPlanSource) recoverRaw(ctx context.Context, c *codexSourceReducer, proof *codexSourceProof) (*codexRawTail, error) {
	if c.fromCursor || c.revisit || c.path != src.entry.Path || proof.prefix != 0 || len(src.targets) == 0 {
		return nil, nil
	}
	// Limit the extra index to the selected legacy raw slots. Bound
	// records already have the reducer's authoritative request ID.
	missing := make(map[int64]codexProofTarget)
	for offset, t := range src.targets {
		if t.replay && t.member.Candidate.Kind == codexRawProof && t.member.Boundary == "" {
			missing[offset] = t
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	for _, members := range proof.Members {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, m := range members {
			delete(missing, m.Candidate.Offset)
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	var tail *codexRawTail
	for _, o := range c.exact {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw := o.candidate
		t, ok := missing[raw.Offset]
		if raw.Kind != codexRawProof || !ok || t.digest != o.digest {
			continue
		}
		v := c.proof.observed[raw.Offset].usage
		if v == nil || !src.owns(raw) || raw.Source != src.entry.Path || codexEvidenceHash("candidate", raw) != codexEvidenceHash("candidate", t.member.Candidate) {
			return nil, ingest.ErrSourceChanged
		}
		m := newCodexMember(o.digest, raw, proof.generation, "", *v)
		if !t.accepts(m) {
			return nil, ingest.ErrSourceChanged
		}
		if tail == nil {
			prior := parseState{turn: src.checkpoint.turn}
			if ok, err := restoreCodexSignalCursor(&prior); err != nil || !ok {
				return nil, ingest.ErrSourceChanged
			}
			cursor := c.state.codexRollout
			prior.codexRollout.RawProofs, prior.codexRollout.ProofOverflow = cursor.RawProofs, cursor.ProofOverflow
			if storedCodexTurn(prior) != storedCodexTurn(*c.state) {
				return nil, ingest.ErrSourceChanged
			}
			tail = &codexRawTail{digests: cursor.RawProofs, overflow: cursor.ProofOverflow}
		}
		// A raw after the last execution must still have its wait in
		// this replay. A later intervening execution closes that window.
		if last := c.state.codexRollout.NativeTail; last == nil || raw.Offset > last.Offset {
			if !tail.overflow && !slices.Contains(tail.digests, o.digest) {
				return nil, ingest.ErrSourceChanged
			}
		}
		proof.Members[o.digest] = append(proof.Members[o.digest], m)
		delete(missing, raw.Offset)
	}
	if len(missing) != 0 {
		return nil, ingest.ErrSourceChanged
	}
	return tail, nil
}

// ReadRollout normally consumes the old prefix without parsing it. For a
// planned conversion, collect the selected lines in that same bounded
// decode. Only missing local request boundaries justify a full reduction.
func (src *codexPlanSource) capturePrefix(ctx context.Context, s *Service, next *codexSourceReducer,
	suffix func(ingest.Record)) (ingest.RolloutCapture, *codexPrefixEvidence, int64, error) {
	var read, replay bool
	for _, t := range src.targets {
		read, replay = read || t.read, replay || t.replay
	}
	if !read && !replay {
		return ingest.RolloutCapture{}, nil, 0, nil
	}
	entry, prior := src.entry, src.checkpoint
	state, priorProof := *next.state, next.proof
	selected := &codexSourceProof{generation: priorProof.generation, Members: make(map[string][]codexEvidenceMember), Vectors: priorProof.prior}
	lines := preparedSource{state: state, proof: selected}
	var reducer *codexSourceReducer
	var err error
	if replay {
		state = parseState{codexCumulative: map[string]map[string]int64{}}
		reducer, err = newCodexProofReducer(&state, entry.Path, 0, codexReplayEvidence{}, selected.generation, codexCursorEvidence{})
		if err != nil {
			return ingest.RolloutCapture{}, nil, 0, err
		}
	}
	emit := func(v map[string]any, offset int64) {
		ev, _ := parse("codex", v, &state, entry.Path, offset)
		reducer.observe(v, offset, ev)
	}
	var lineErr error
	prefix := func(r ingest.Record) {
		if !replay {
			if t, ok := src.targets[r.Offset]; ok && lineErr == nil {
				lineErr = lines.addProofLine(t, r.Value)
			}
			return
		}
		if r.Malformed {
			state.codexRollout.Ordinal++
			reducer.intervalBase = nil
			return
		}
		reducer.accept(r.Value, r.Offset, emit)
	}
	capture, decoded, err := ingest.ReadRolloutWithPrefix(ctx, entry.source(), func(path string) (io.ReadCloser, error) {
		return s.open(path)
	}, prior.cursor, func(proof ingest.PrefixProof) bool {
		return ingest.MatchPrefix(prior.hash, proof, false)
	}, prefix, suffix)
	if err != nil {
		return capture, nil, decoded, err
	}
	if lineErr != nil {
		return capture, nil, decoded, lineErr
	}
	var rawTail *codexRawTail
	if replay {
		full, err := reducer.reduceWithProof(ctx, s.Store.DB, nil)
		if err != nil || reducer.revisit {
			return capture, nil, decoded, err
		}
		rawTail, err = src.recoverRaw(ctx, reducer, full)
		if err != nil {
			return capture, nil, decoded, err
		}
		for digest, members := range full.Members {
			for _, m := range members {
				if t, ok := src.targets[m.Candidate.Offset]; ok && t.digest == digest {
					selected.Members[digest] = append(selected.Members[digest], m)
				}
			}
		}
	}
	captured := &codexPrefixEvidence{proof: selected, validate: capture.Validate, replayed: replay, rawTail: rawTail}
	if capture.Cursor > prior.cursor && rawTail != nil {
		if err := captured.resumeRaw(ctx, reducer, next); err != nil {
			return capture, nil, decoded, err
		}
	}
	return capture, captured, decoded, nil
}

// Bind the speculative prefix to the exact checkpoint the writer can publish.
// A metadata-only conversion retains the old cursor. An append must match
// the evidence-bearing signal actually published by this capture.
func (item *preparedSource) retainPrefix(ctx context.Context, plan *codexProofPlan, captured *codexPrefixEvidence) error {
	if err := captured.finishRaw(item.proof); err != nil {
		return ingest.SourceFailure(item.entry.source(), err)
	}
	if err := item.chargeProof(ctx, captured.proof, plan.limit); err != nil {
		return err
	}
	// A post-commit census can target later copies in the same digest.
	// Reuse their actual suffix boundaries without pairing them to the
	// prefix. encodeProof already charged these members in this capture.
	if captured.replayed && !item.checkpointOnly {
		for digest := range captured.proof.Members {
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, m := range item.proof.Members[digest] {
				if m.Candidate.Offset >= item.checkpoint.cursor {
					captured.proof.Members[digest] = append(captured.proof.Members[digest], m)
				}
			}
		}
	}
	expected, entry := item.checkpoint, item.entry
	expected.identity, expected.size = entry.Identity, entry.Size
	expected.modified, expected.changed = entry.ModifiedAt, entry.ChangedAt
	expected.hash = item.anchorHash
	if !item.checkpointOnly {
		state := item.state
		cumulative, err := json.Marshal(state.codexCumulative)
		if err != nil {
			return err
		}
		expected.cursor, expected.thread = item.cursor, item.thread
		expected.session, expected.turn, expected.model = state.session, item.proofTurn, state.model
		expected.started = earlierSessionStart(item.priorStarted, state.startedAt)
		expected.cumulative, expected.parserVersion = string(cumulative), ParserVersion
	}
	captured.expected = expected
	plan.sources[entry.Path].captured.Store(captured)
	return nil
}

// A newly arrived peer can expand the target set. Do not combine endpoints
// from separate captures or reuse a line read as proof of a local boundary.
func (c *codexPrefixEvidence) covers(targets map[int64]codexProofTarget) bool {
	n := 0
	for d, members := range c.proof.Members {
		for _, m := range members {
			if t, ok := targets[m.Candidate.Offset]; ok && t.digest == d && (!t.replay || c.replayed) {
				n++
			}
		}
	}
	return n == len(targets)
}

// Only the outer writer calls this, once. Replan just the touched ranges
// before doing any I/O: a later batch may supply (or withdraw) the peer of
// a source whose shared consumer was skipped in the first batch.
func (p *codexProofPlan) prepareSupplements(ctx context.Context, s *Service, commits []codexProofCommit,
	failures *ingest.FailureCache, publish func(*preparedSource) error) error {
	if p.drained {
		return errCodexEvidence
	}
	p.drained = true
	touched := make(map[string]bool)
	for _, commit := range commits {
		src := p.sources[commit.path]
		if src == nil || src.entry.Path == "" {
			return errUsageSourceChanged
		}
		if err := src.bind(commit.checkpoint); err != nil {
			return err
		}
		maps.Copy(touched, p.byPath[commit.path])
		for _, d := range commit.digests {
			touched[d] = true
		}
	}
	if len(touched) != 0 {
		maps.Copy(p.pending, touched)
		for _, src := range p.sources {
			maps.DeleteFunc(src.targets, func(_ int64, t codexProofTarget) bool { return touched[t.digest] })
		}
		tx, err := beginCodexProofRead(ctx, s.Store.DB)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, commit := range commits {
			current, err := loadUsageCheckpoint(ctx, tx, commit.path)
			if err != nil {
				return err
			}
			if current != commit.checkpoint {
				return ingest.SourceFailure(p.sources[commit.path].entry.source(), ingest.ErrSourceChanged)
			}
		}
		if err = p.census(ctx, tx, touched); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	var partial error
	for _, path := range slices.Sorted(maps.Keys(p.sources)) {
		src := p.sources[path]
		if len(src.targets) == 0 || !src.current {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if known := failures.Known(src.entry.source()); known != nil {
			partial = errors.Join(partial, known)
			continue
		}
		item, err := p.prepareSupplement(ctx, s, src)
		if err == nil {
			err = publish(item)
			item.close()
		}
		if err != nil {
			if !ingest.IsSourceReadError(err) {
				return err
			}
			failures.Remember(src.entry.source(), err, s.Home, false)
			partial = errors.Join(partial, err)
		} else {
			failures.Clear(path)
		}
	}
	return partial
}

// The supplement replaces only the old slots listed in targets. It has no
// billing events, no reset and no cursor advancement. The writer validates
// it in the publishing transaction before updating the cursor and members.
func (p *codexProofPlan) prepareSupplement(ctx context.Context, s *Service, src *codexPlanSource) (*preparedSource, error) {
	c, entry := src.checkpoint, src.entry
	current, err := loadUsageCheckpoint(ctx, s.Store.DB, entry.Path)
	if err != nil {
		return nil, err
	}
	changed := func() error { return ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged) }
	if current != c || !src.current {
		return nil, changed()
	}
	state := parseState{turn: c.turn, session: c.session, model: c.model, startedAt: c.started}
	_, prior, err := restoreCodexSignalWithEvidence(&state)
	if err != nil {
		return nil, err
	}
	if state.codexRollout.Meta.Owner == "" {
		return nil, changed()
	}
	if err = json.Unmarshal([]byte(c.cumulative), &state.codexCumulative); err != nil {
		return nil, err
	}
	proof := &codexSourceProof{path: entry.Path, generation: prior.Generation, prefix: c.cursor,
		Members: make(map[string][]codexEvidenceMember), Vectors: prior.Vectors}
	if proof.generation == "" {
		proof.generation = newCodexGeneration()
		proof.Vectors, err = codexTailVectors(state.codexRollout)
		if err != nil {
			return nil, err
		}
	}
	item := &preparedSource{entry: entry, checkpoint: c, found: true, cursor: c.cursor, anchorHash: c.hash,
		state: state, thread: c.thread, priorStarted: c.started, r: newSourceStats(), proof: proof,
		capturedRanges: slices.Clone(src.ranges),
		supplement:     &codexProofSupplement{targets: src.targets, limit: p.limit, priorGeneration: prior.Generation}}
	item.validateCaptured = func() error {
		return ingest.SourceFailure(entry.source(), s.validateGuardianCapture(ctx, entry, c, &item.capturedRanges))
	}
	if err := item.validate(); err != nil {
		return nil, err
	}
	var reads []int64
	var replay bool
	for _, off := range slices.Sorted(maps.Keys(src.targets)) {
		t := src.targets[off]
		replay = replay || t.replay
		if t.read {
			reads = append(reads, off)
		}
	}
	cached := src.captured.Swap(nil)
	if cached != nil && !cached.covers(src.targets) {
		cached = nil
	}
	if replay || cached != nil {
		var replayed *codexSourceProof
		var rawTail *codexRawTail
		if cached != nil {
			if cached.expected != c {
				return nil, changed()
			}
			item.validateCaptured = func() error { return ingest.SourceFailure(entry.source(), cached.validate()) }
			replayed = cached.proof
			rawTail = cached.rawTail
		} else {
			// Only the original owner/interval reducer can recover a
			// missing request or partner locator.
			full, err := s.prepareSourceForPlan(ctx, entry, true, nil, codexReplayEvidence{}, p)
			if err != nil {
				return nil, err
			}
			if full.sourceMutated {
				// A normal reset must retract all dependent slots and bindings.
				return full, nil
			}
			defer full.close()
			if full.checkpoint != c || full.cursor != c.cursor || full.proof == nil {
				return nil, changed()
			}
			item.readBytes = full.readBytes
			// Replay recovered request boundaries from the entire bounded
			// capture. Keep that proof through the writer and final settlement.
			item.capturedRanges = append(item.capturedRanges, full.capturedRanges...)
			replayed = full.proof
			rawTail = full.rawTail
		}
		if rawTail != nil {
			state.codexRollout.RawProofs, state.codexRollout.ProofOverflow = rawTail.digests, rawTail.overflow
			item.state = state
		}
		// Unrelated tails have not been upgraded in the ledger. Preserve
		// their prior references rather than importing identifiers from
		// records that this supplement will not write.
		proof.generation = replayed.generation
		for d, members := range replayed.Members {
			for _, m := range members {
				t, ok := src.targets[m.Candidate.Offset]
				if !ok || d != t.digest {
					continue
				}
				if !t.accepts(m) {
					return nil, changed()
				}
				proof.Members[d] = append(proof.Members[d], m)
			}
		}
	} else {
		if len(reads) != 0 {
			if err := item.readProofLines(ctx, s, reads); err != nil {
				return nil, ingest.SourceFailure(entry.source(), err)
			}
		}
		for _, off := range slices.Sorted(maps.Keys(src.targets)) {
			t := src.targets[off]
			if !t.read {
				if err := item.addProofLine(t, nil); err != nil {
					return nil, changed()
				}
			}
		}
	}
	found := 0
	for d, members := range proof.Members {
		found += len(members)
		for _, m := range members {
			if tail := state.codexRollout.NativeTail; tail != nil && tail.Digest == d && tail.Offset == m.Candidate.Offset {
				proof.Vectors.NativeID, proof.Vectors.NativeUsage, proof.Vectors.NativeCumulative = m.ID, &m.Usage, m.Cumulative
			}
		}
	}
	if found != len(src.targets) {
		return nil, changed()
	}
	if err := item.validate(); err != nil {
		return nil, err
	}
	if err := item.encodeProof(ctx, state, p.limit); err != nil {
		return nil, err
	}
	return item, nil
}

// A read may refine masks, never substitute a different occurrence, change
// the verified root/turn, or silently replace an already identified endpoint.
func (t codexProofTarget) accepts(m codexEvidenceMember) bool {
	old := t.member
	c := old.Candidate
	if !m.valid(t.digest) || m.Slot != old.Slot ||
		!t.rebind && (old.Generation != "" && old.Generation != m.Generation || old.Boundary != "" && old.Boundary != m.Boundary) ||
		m.ID != newCodexMember(t.digest, c, m.Generation, m.Boundary, old.Usage).ID {
		return false
	}
	merged, ok := old.Usage.intersect(m.Usage)
	return ok && merged == m.Usage
}

func (item *preparedSource) addProofLine(t codexProofTarget, v map[string]any) error {
	m := t.member
	c := m.Candidate
	meta := item.state.codexRollout.Meta
	generation := item.proof.generation
	boundary := m.Boundary
	if boundary == "" || t.rebind {
		boundary = codexEvidenceHash("request", c.Source, generation, c.Thread, c.Turn, t.digest, c.Offset)
	}
	usage, cumulative := m.Usage, m.Cumulative
	// The old representation has no cumulative column. Even a zero-I/O
	// upgrade must retain the independently checkpointed native vector,
	// including any unknown components, for a subsequent legacy tail.
	if tail := item.state.codexRollout.NativeTail; tail != nil && tail.Offset == c.Offset {
		if c.Kind != codexExecution || tail.Digest != t.digest || tail.Turn != c.Turn || tail.Usage != usage.Value {
			return ingest.ErrSourceChanged
		}
		if cumulative == nil {
			cumulative = item.proof.Vectors.NativeCumulative
		}
	}
	if t.read {
		payload := codexPayload(v)
		if meta.Owner != c.Thread || meta.Role != c.Role || codexDigest(payload["response_id"]) != t.digest ||
			codexTime(stringValue(v, "timestamp")) != c.At {
			return ingest.ErrSourceChanged
		}
		raw, _ := payload["token_usage"].(map[string]any)
		if c.Kind == codexExecution {
			if codexOwnedResponseTurn(v, payload, meta.Owner) != c.Turn ||
				ingest.CodexRecordID(payload["root_turn_id"]) != c.RootTurn ||
				c.Requester != "" && ingest.CodexThreadID(payload["session_id"]) != c.Requester {
				return ingest.ErrSourceChanged
			}
			raw, _ = payload["usage"].(map[string]any)
			thread, _ := payload["thread_token_usage"].(map[string]any)
			if observed, ok := codexObservedVector(thread, false); ok {
				if cumulative != nil {
					if both, ok := cumulative.intersect(observed); !ok || both != observed {
						return ingest.ErrSourceChanged
					}
				}
				cumulative = &observed
			} else if cumulative != nil {
				return ingest.ErrSourceChanged
			}
		} else {
			guardian, _ := payload["guardian"].(map[string]any)
			if !codexEventType(v, "raw_response_completed") || (c.Kind == codexGuardian) != (guardian != nil) ||
				guardian != nil && ingest.CodexRecordID(guardian["parent_turn_id"]) != c.Turn ||
				c.Kind == codexRawProof && m.Boundary == "" {
				return ingest.ErrSourceChanged
			}
		}
		var ok bool
		usage, ok = codexObservedVector(raw, true)
		if !ok {
			return ingest.ErrSourceChanged
		}
		if m.Unverified && c.Facts == nil {
			// A lost member key cannot be re-encoded as a trusted null.
			// Recover counts from this exact record, never from the winner
			// or the pricing context at the end of the source.
			c.Facts = codexRequestFacts(raw, usage.Value.tokens(), c.At, item.state.codexProducerVersion)
		}
	}
	filled := newCodexMember(t.digest, c, generation, boundary, usage)
	filled.Legacy, filled.Cumulative = m.Legacy, cumulative
	if !t.accepts(filled) {
		return ingest.ErrSourceChanged
	}
	item.proof.Members[t.digest] = append(item.proof.Members[t.digest], filled)
	return nil
}

// Decoded offsets are never used as physical seeks. Plain reads share one
// descriptor and keep the buffered suffix across adjacent target lines.
func (item *preparedSource) readProofLines(ctx context.Context, s *Service, offsets []int64) error {
	src, cp := item.entry.source(), item.checkpoint
	if src.Compressed() {
		var readErr error
		next := 0
		capture, decoded, err := ingest.ReadRolloutCounted(ctx, src, func(path string) (io.ReadCloser, error) { return s.open(path) }, 0, nil, nil, func(r ingest.Record) {
			if readErr != nil || next == len(offsets) || r.Offset < offsets[next] {
				return
			}
			if r.Malformed || r.Offset != offsets[next] || r.End > cp.cursor {
				readErr = ingest.ErrSourceChanged
				return
			}
			readErr = item.addProofLine(item.supplement.targets[r.Offset], r.Value)
			next++
		})
		item.readBytes += decoded
		if err != nil {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if next != len(offsets) || capture.Cursor != cp.cursor || !ingest.MatchPrefix(cp.hash, capture.Complete, false) {
			return ingest.ErrSourceChanged
		}
		item.validateCaptured = func() error { return ingest.SourceFailure(src, capture.Validate()) }
		return nil
	}
	f, err := s.open(src.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	generation := src
	if handle, ok := f.(interface{ Stat() (os.FileInfo, error) }); ok {
		info, err := handle.Stat()
		if err != nil {
			return err
		}
		if !ingest.SameGeneration(src, info) {
			if !guardianGrowth(src, info) {
				return ingest.ErrSourceChanged
			}
			generation = ingest.ObserveSource(src.Client, src.Path, 0, info)
		}
	}
	// A metadata-only receipt may still be at its original generation.
	// Keep its cursor anchor even when the selected lines are far earlier.
	if len(item.capturedRanges) == 0 {
		anchor, err := guardianAnchor(item.entry, cp)
		if err != nil {
			return err
		}
		item.capturedRanges = append(item.capturedRanges, anchor)
	}
	// Bind each contiguous run, including its leading delimiter, to the
	// bytes actually parsed. Growth after this read must prove them again.
	digest := sha256.New()
	var span ingest.RangeProof
	flush := func() {
		if span.End > span.Start {
			copy(span.Digest[:], digest.Sum(nil))
			item.capturedRanges = append(item.capturedRanges, span)
		}
	}
	// Position is the next unread byte. The previous complete line
	// witnesses the newline when two targets are adjacent.
	position := int64(-1)
	reader := bufio.NewReaderSize(nil, 512)
	for _, off := range offsets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if off < position || off < 0 || off >= cp.cursor || cp.cursor > src.Size {
			return ingest.ErrSourceChanged
		}
		if off != position {
			start := max(int64(0), off-1)
			flush()
			span = ingest.RangeProof{Generation: generation, Start: start}
			digest.Reset()
			if position < 0 || start-position >= int64(reader.Buffered()) {
				item.readBytes += int64(reader.Buffered())
				reader.Reset(io.NewSectionReader(f, start, cp.cursor-start))
			} else {
				n, err := reader.Discard(int(start - position))
				if err != nil {
					return err
				}
				item.readBytes += int64(n)
			}
			if off > 0 {
				b, err := reader.ReadByte()
				if err != nil || b != '\n' {
					return ingest.ErrSourceChanged
				}
				digest.Write([]byte{b})
				item.readBytes++
			}
		}
		var line []byte
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			part, err := reader.ReadSlice('\n')
			item.readBytes += int64(len(part))
			if int64(len(line)+len(part)) > item.supplement.limit {
				return errCodexProofLimit
			}
			line = append(line, part...)
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) {
				return err
			}
		}
		position = off + int64(len(line))
		digest.Write(line)
		span.End = position
		var v map[string]any
		if json.Unmarshal(line, &v) != nil {
			return ingest.ErrSourceChanged
		}
		if err := item.addProofLine(item.supplement.targets[off], v); err != nil {
			return err
		}
	}
	flush()
	item.readBytes += int64(reader.Buffered())
	return nil
}

// Include the actual encoded representation, including the private
// candidate omitted by the member's JSON tags. A digest can have many rows.
func (item *preparedSource) encodeProof(ctx context.Context, state parseState, limit int64) error {
	p := item.proof
	generation := p.generation
	if state.codexRollout.Meta.Owner == "" {
		generation = ""
	}
	turn, err := storedCodexTurnWithEvidence(state, generation, p.Vectors)
	if err != nil {
		return err
	}
	item.proofTurn = turn
	item.proofBytes = int64(len(turn))
	return item.chargeProof(ctx, p, limit)
}

func (item *preparedSource) chargeProof(ctx context.Context, p *codexSourceProof, limit int64) error {
	charge := func(v any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		item.proofBytes += int64(len(b))
		if item.proofBytes > limit {
			return errCodexProofLimit
		}
		return nil
	}
	for d, members := range p.Members {
		item.proofBytes += int64(len(d))
		for _, m := range members {
			if err := charge([]any{m, m.Candidate}); err != nil {
				return err
			}
		}
	}
	if err := charge(p.Legacy); err != nil {
		return err
	}
	return charge(p.Covered)
}

// Run inside the writer's transaction, before changing any targeted slot.
// Another source can change the winning key without moving this source's
// checkpoint, so verify the original member as well as the captured file.
func (item *preparedSource) validateSupplement(ctx context.Context, tx *sql.Tx) error {
	if item.supplement == nil {
		return errCodexEvidence
	}
	current, err := loadUsageCheckpoint(ctx, tx, item.entry.Path)
	if err != nil {
		return err
	}
	changed := func() error { return ingest.SourceFailure(item.entry.source(), ingest.ErrSourceChanged) }
	if current != item.checkpoint {
		return changed()
	}
	digests := make(map[string]bool)
	for _, t := range item.supplement.targets {
		digests[t.digest] = true
	}
	verified := 0
	err = walkCodexProofRows(ctx, tx, digests, item.supplement.limit, func(d string, rows []codexEvidenceRow, paths []string) error {
		if len(rows) == 0 {
			return changed()
		}
		snapshot, err := decodeCodexEvidence(d, rows, func(c codexResponseCandidate) codexEvidenceOrigin {
			if c.Source != item.entry.Path {
				return codexEvidenceOrigin{}
			}
			return codexEvidenceOrigin{Original: len(rows) == len(paths), Generation: item.supplement.priorGeneration}
		})
		if err != nil {
			return err
		}
		members := snapshot.Unassigned
		for _, g := range snapshot.Groups {
			members = append(members, g.Members...)
		}
		for _, m := range members {
			c := m.Candidate
			t, ok := item.supplement.targets[c.Offset]
			if !ok || c.Source != item.entry.Path || d != t.digest {
				continue
			}
			if codexEvidenceHash("prior", m, c) != codexEvidenceHash("prior", t.member, t.member.Candidate) {
				return changed()
			}
			verified++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if verified != len(item.supplement.targets) {
		return changed()
	}
	return item.validate()
}
