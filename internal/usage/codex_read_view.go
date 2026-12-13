package usage

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// A view belongs to one pricing transaction. Keep only the changes to the
// ordered event stream, plus the session aggregates needed by ordinary calls.
type codexReadView struct {
	removed map[string]bool
	changes []storedEvent
	spans   map[string]codexReadSpan
}

type codexReadSpan struct {
	first, last, started sql.NullString
	calls                int // projected native executions only
}

func (s *Service) projectedReader() usageReader {
	return usageReader{Service: s}
}

func (s *Service) openProjectedPricingRead(ctx context.Context, cutoff time.Time) (*pricingRead, error) {
	return s.projectedReader().open(ctx, cutoff)
}

func prepareCodexReadView(ctx context.Context, r *pricingRead) error {
	v := &codexReadView{removed: map[string]bool{}, spans: map[string]codexReadSpan{}}
	if r.native {
		if !r.supported {
			return errCodexEvidence
		}
		if err := v.load(ctx, r.tx); err != nil {
			return err
		}
	}
	r.codex = v
	return nil
}

// codexIndependent reports whether a read selecting client can observe no
// Codex row: it names a client and that client is not Codex.
func codexIndependent(client string) bool {
	return client != "" && client != "codex"
}

// requireCodex builds the deferred projection at most once per read. A
// failure stays the answer for every later Codex read in the transaction.
func (r *pricingRead) requireCodex(ctx context.Context) error {
	if r.codex == nil && r.codexLazy && r.codexErr == nil {
		r.codexErr = prepareCodexReadView(ctx, r)
	}
	return r.codexErr
}

// codexFor returns the view for a read selecting client. The projection
// only replaces, removes and respans Codex rows, so a read restricted to
// another client sees exactly the empty view, whatever the Codex ledger
// holds. An unrestricted or Codex read still requires the full projection.
func (r *pricingRead) codexFor(ctx context.Context, client string) (*codexReadView, error) {
	if r.codex == nil && r.codexLazy && codexIndependent(client) {
		return &codexReadView{}, nil
	}
	if err := r.requireCodex(ctx); err != nil {
		return nil, err
	}
	return r.codex, nil
}

type codexReadSource struct {
	cursor     int64
	missing    bool
	generation string
	meta       ingest.CodexRolloutMeta
}

type codexReadRun struct {
	id, exact                     sql.NullInt64
	multiplier, provider, started sql.NullString
}

type codexRunRange struct {
	start, end int64
	anchored   bool
	run        codexReadRun
}

type codexReadInputs struct {
	sources map[string]codexReadSource
	ranges  map[string][]codexRunRange
	// Old raw responses have no request-boundary ID. Look for an
	// intervening execution even when another row carries it.
	executions   map[string]*codexExecutionOffsets
	local        []codexReadGroup
	pendingBytes int64
}

type codexReadGroup struct {
	input codexSettlementInput
	old   map[string]*codexPhysicalResponse
	local []*codexEvidenceMember
}

func (in *codexReadInputs) loadSources(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT path,cursor,changed_at,COALESCE(turn_id,''),parser_version
FROM usage_source_files WHERE changed_at<0 OR turn_id GLOB 'codex-signal-cursor:*'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	in.sources = make(map[string]codexReadSource)
	for rows.Next() {
		var path string
		var changed int64
		var version int
		var src codexReadSource
		var state parseState
		if err := rows.Scan(&path, &src.cursor, &changed, &state.turn, &version); err != nil {
			return err
		}
		src.missing = changed < 0
		if version >= codexRolloutOwnershipVersion || version == replayParserVersion {
			if ok, evidence, err := restoreCodexSignalWithEvidence(&state); err == nil && ok {
				src.generation = evidence.Generation
				src.meta = state.codexRollout.Meta
			}
		}
		in.sources[path] = src
	}
	return rows.Err()
}

func (in *codexReadInputs) origin(c codexResponseCandidate) codexEvidenceOrigin {
	src, ok := in.sources[c.Source]
	if !ok {
		return codexEvidenceOrigin{}
	}
	meta := src.meta
	// Losing a generation marker alone is not a rewrite. A different owner
	// or a record beyond the surviving prefix does disprove the locator.
	invalid := meta.Owner != "" && (c.Offset >= src.cursor || meta.Owner != c.Thread || meta.Role != c.Role ||
		c.Kind == codexExecution && c.Requester != "" && (meta.Parent != c.Requester || meta.RootThread != c.Requester))
	return codexEvidenceOrigin{Original: !invalid && meta.Owner == c.Thread, Generation: src.generation, Revoked: invalid}
}

// Match restoreEventRunBindingsForSourceRange, including its first-run
// ordering and the time boundary for sources first seen during a run.
func (in *codexReadInputs) loadRuns(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT r.path,r.start_offset,r.end_offset,r.start_hash<>'',u.id,u.exact,u.multiplier,u.provider,u.started_at
FROM usage_run_sources r JOIN usage_runs u ON u.id=r.run_id
WHERE u.client='codex' AND r.end_offset IS NOT NULL AND r.end_offset>r.start_offset ORDER BY r.run_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	in.ranges = make(map[string][]codexRunRange)
	for rows.Next() {
		var path string
		var interval codexRunRange
		u := &interval.run
		if err := rows.Scan(&path, &interval.start, &interval.end, &interval.anchored, &u.id, &u.exact, &u.multiplier, &u.provider, &u.started); err != nil {
			return err
		}
		in.ranges[path] = append(in.ranges[path], interval)
	}
	return rows.Err()
}

type codexPhysicalResponse struct {
	codexLedgerRow
	raw                          []byte
	model                        string
	index                        int
	input, cached, output, write int64
	run                          codexReadRun
	facts                        RequestFacts
}

func (old *codexPhysicalResponse) sameExecution(e Event) bool {
	return old.path == e.SourcePath && old.offset == e.SourceOffset && old.session == e.SessionID &&
		old.turn == e.EventID && old.at == e.EventAt && old.input == e.Tokens["input_tokens"] &&
		old.cached == e.Tokens["cached_input_tokens"] && old.output == e.Tokens["output_tokens"] &&
		old.write == e.Tokens["cache_write_tokens"]
}

func (old *codexPhysicalResponse) unchanged(e Event, run codexReadRun) bool {
	c := e.Facts.codexResponse
	if old.model != e.Model || old.index != e.TurnIndex || !old.sameExecution(e) || old.run != run ||
		old.evidence.Scope != c.Scope || old.evidence.Measured != c.Measured || old.evidence.Warning != c.Warning {
		return false
	}
	// The full representation list is needed for settlement only. Compare
	// the evidence consumed by pricing independently of its storage envelope.
	facts := *e.Facts
	facts.codexResponse = nil
	return reflect.DeepEqual(old.facts, facts)
}

func (in *codexReadInputs) runFor(e Event, out codexSettlement, old map[string]*codexPhysicalResponse) codexReadRun {
	c := e.Facts.codexResponse
	if !c.Measured || c.Scope != codexExecution || out.Carrier[e.Key] == "" {
		return codexReadRun{}
	}
	if prior := old[out.Previous[e.Key]]; prior != nil && prior.sameExecution(e) && prior.run.id.Valid {
		return prior.run
	}
	for _, span := range in.ranges[e.SourcePath] {
		if e.SourceOffset >= span.start && e.SourceOffset < span.end &&
			(span.anchored || strings.TrimSuffix(e.EventAt, "Z") >= strings.TrimSuffix(span.run.started.String, "Z")) {
			return span.run
		}
	}
	return codexReadRun{}
}

func (v *codexReadView) load(ctx context.Context, tx *sql.Tx) error {
	in := codexReadInputs{executions: make(map[string]*codexExecutionOffsets)}
	if err := in.loadSources(ctx, tx); err != nil {
		return err
	}
	if err := in.loadRuns(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.source_path,e.source_offset,e.event_at,
e.model,COALESCE(e.turn_index,0),e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_write_tokens,
r.id,r.exact,r.multiplier,r.provider,r.started_at,f.facts_json
FROM usage_events e LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
LEFT JOIN usage_run_bindings b ON b.event_key=e.event_key
LEFT JOIN usage_runs r ON r.id=COALESCE(b.run_id,e.run_id) AND r.client=e.client
WHERE e.event_key GLOB 'codex:response:*' ORDER BY e.event_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var digest string
	var group []codexPhysicalResponse
	var size int64
	for rows.Next() {
		var row codexPhysicalResponse
		u := &row.run
		if err := rows.Scan(&row.key, &row.session, &row.turn, &row.path, &row.offset, &row.at, &row.model, &row.index,
			&row.input, &row.cached, &row.output, &row.write, &u.id, &u.exact, &u.multiplier, &u.provider, &u.started, &row.raw); err != nil {
			return err
		}
		d := codexResponseDigest(row.key)
		if len(group) > 0 && d != digest {
			if err := v.readGroup(ctx, &in, digest, group, size); err != nil {
				return err
			}
			group = nil
			size = 0
		}
		digest = d
		size += int64(len(row.raw) + len(row.key) + len(row.path) + len(row.session) + len(row.turn) + len(row.at) + len(row.model))
		if size >= ingest.DefaultBudget {
			return errCodexSettlementLimit
		}
		group = append(group, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(group) > 0 {
		if err := v.readGroup(ctx, &in, digest, group, size); err != nil {
			return err
		}
	}
	if len(in.local) > 0 {
		for _, offsets := range in.executions {
			offsets.sort()
		}
		for _, group := range in.local {
			if err := group.input.localWitnesses(ctx, group.local, in.executions); err != nil {
				return err
			}
			if err := v.settle(ctx, &in, group); err != nil {
				return err
			}
		}
	}
	slices.SortFunc(v.changes, compareReadEvents)
	return v.completeSpans(ctx, tx)
}

func (v *codexReadView) readGroup(ctx context.Context, in *codexReadInputs, digest string, rows []codexPhysicalResponse, size int64) error {
	raw := make([]codexEvidenceRow, 0, len(rows))
	for _, row := range rows {
		if len(row.raw) > 0 {
			raw = append(raw, codexEvidenceRow{Key: row.key, Raw: row.raw})
		}
	}
	// Without any readable compatibility material, fail the read instead
	// of admitting an invocation through the legacy SQL defaults.
	snapshot, err := decodeCodexEvidence(digest, raw, in.origin)
	if err != nil {
		return err
	}
	args := codexSettlementInput{Digest: digest, Mode: codexSnapshotRead, Snapshot: snapshot,
		State: make(map[string]codexObservationState), ByteLimit: ingest.DefaultBudget - size, StepLimit: ingest.DefaultBudget}
	// A checkpoint can prove absence, never a fresh meeting.
	snapshot.eachMember(func(m *codexEvidenceMember) {
		if in.sources[m.Candidate.Source].missing {
			args.State[m.ID] = codexMissing
		}
	})
	snapshot.executionOffsets(in.origin, func(c codexResponseCandidate, verified bool) {
		if in.executions[c.Source] == nil {
			in.executions[c.Source] = &codexExecutionOffsets{}
		}
		in.executions[c.Source].add(c.Offset, verified && len(raw) == len(rows))
	})
	old := make(map[string]*codexPhysicalResponse, len(rows))
	var missing []codexLedgerRow
	for i := range rows {
		row := &rows[i]
		old[row.key] = row
		if _, ok := v.spans[row.session]; !ok {
			v.spans[row.session] = codexReadSpan{}
		}
		if len(row.raw) > 0 {
			if err := row.facts.Scan(row.raw); err != nil {
				return err
			}
			row.evidence = *row.facts.codexResponse
			row.facts.codexResponse = nil
			row.raw = nil
			args.Before = append(args.Before, row.codexLedgerRow)
		} else {
			missing = append(missing, row.codexLedgerRow)
		}
	}
	// A peer can still carry the missing row's representations. Without
	// even a matching locator we cannot decide which occurrence was lost.
	for _, row := range missing {
		if !slices.ContainsFunc(args.Before, func(peer codexLedgerRow) bool {
			return slices.ContainsFunc(peer.evidence.Representations, func(c codexResponseCandidate) bool {
				return c.Kind != codexRawProof && c.Source == row.path && c.Offset == row.offset && c.Thread == row.session && c.Turn == row.turn && c.At == row.at
			})
		}) {
			return errCodexEvidence
		}
	}
	group := codexReadGroup{input: args, old: old, local: args.localOriginals(in.origin)}
	if len(group.local) != 0 {
		in.pendingBytes += size
		if in.pendingBytes > ingest.DefaultBudget {
			return errCodexSettlementLimit
		}
		in.local = append(in.local, group)
		return nil
	}
	return v.settle(ctx, in, group)
}

func (s codexEvidenceSnapshot) eachMember(visit func(*codexEvidenceMember)) {
	for i := range s.Unassigned {
		visit(&s.Unassigned[i])
	}
	for _, g := range s.Groups {
		for i := range g.Members {
			visit(&g.Members[i])
		}
	}
}

// An uncertain locator blocks a mandatory witness, but cannot rule out a
// possible vote. Index both kinds of position without trusting a disputed one.
type codexExecutionOffsets struct {
	verified, uncertain []int64
}

func (o *codexExecutionOffsets) add(offset int64, verified bool) int64 {
	dst := &o.uncertain
	if verified {
		dst = &o.verified
	}
	before := cap(*dst)
	*dst = append(*dst, offset)
	return int64(cap(*dst)-before) * 8
}

func (o *codexExecutionOffsets) sort() {
	slices.Sort(o.verified)
	slices.Sort(o.uncertain)
	o.verified = slices.Compact(o.verified)
	o.uncertain = slices.Compact(o.uncertain)
}

func (s codexEvidenceSnapshot) revokedIDs() map[string]bool {
	revoked := make(map[string]bool, len(s.Revoked))
	for _, id := range s.Revoked {
		revoked[id] = true
	}
	return revoked
}

func (s codexEvidenceSnapshot) executionOffsets(origin func(codexResponseCandidate) codexEvidenceOrigin, visit func(codexResponseCandidate, bool)) {
	revoked := s.revokedIDs()
	s.eachMember(func(m *codexEvidenceMember) {
		if m.Candidate.Kind == codexExecution {
			if !revoked[m.ID] && !revoked[m.Slot] {
				visit(m.Candidate, !m.Unverified && !m.GroupOnly && origin(m.Candidate).Original)
			}
		}
	})
	for _, copies := range s.Conflicts {
		for _, c := range copies {
			if c.Kind == codexExecution {
				visit(c, false)
			}
		}
	}
}

// Re-encoding legacy originals in a group neither supplies a request ID
// nor erases their independently verifiable counts. Only those originals
// need inferred boundaries. Identified endpoints use their stored relations.
func (in *codexSettlementInput) localOriginals(origin func(codexResponseCandidate) codexEvidenceOrigin) []*codexEvidenceMember {
	var amounts codexAmounts
	var raw bool
	observe := func(m *codexEvidenceMember) {
		if !m.GroupOnly && m.Candidate.Kind != codexRawProof {
			amounts.add(m.Usage.Value)
		}
	}
	in.Snapshot.eachMember(func(m *codexEvidenceMember) {
		observe(m)
		raw = raw || m.Candidate.Kind == codexRawProof && !m.Unverified && !m.GroupOnly && m.Generation == "" && m.Boundary == "" && m.Usage.possible()
	})
	for i := range in.Added {
		observe(&in.Added[i])
	}
	if !raw || !amounts.conflict {
		return nil
	}
	revoked := in.Snapshot.revokedIDs()
	var local []*codexEvidenceMember
	in.Snapshot.eachMember(func(m *codexEvidenceMember) {
		if m.GroupOnly || m.Unverified || revoked[m.ID] || revoked[m.Slot] {
			return
		}
		// Include identified executions when counting copies of this
		// digest, but keep their own stored boundaries authoritative.
		if c := m.Candidate; (c.Kind == codexExecution || c.Kind == codexRawProof && m.Generation == "" && m.Boundary == "") && origin(c).Original {
			local = append(local, m)
		}
	})
	return local
}

// An intact legacy execution and local raw with all six counters can
// themselves witness an amount. Match the source reducer's adjacent request
// rule. The witness constrains settlement without creating a receipt.
func (in *codexSettlementInput) localWitnesses(ctx context.Context, members []*codexEvidenceMember, executions map[string]*codexExecutionOffsets) error {
	slices.SortFunc(members, func(a, b *codexEvidenceMember) int { return codexCandidateOrder(a.Candidate, b.Candidate) })
	denied := make(map[string]bool)
	for _, g := range in.Snapshot.Groups {
		for _, r := range g.Relations {
			if r.Kind == codexRawVote && r.State == codexRevoked {
				denied[r.key()] = true
			}
		}
	}
	type scope struct{ source, turn string }
	type localKey struct {
		scope              scope
		request, uncertain int
		thread, role       string
		usage              codexTokenVector
	}
	// Count earlier verified executions except copies of this digest and
	// turn. Consecutive copies and the gaps on either side share a rank.
	// Only another verified request changes it. An uncertain intervening
	// position prevents forcing a match without excluding that history.
	copies := make(map[scope]int)
	in.localRequest = make(map[string]int)
	native := make(map[localKey][]string)
	raws := make(map[string]localKey)
	for _, m := range members {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := m.Candidate
		offsets := executions[c.Source]
		if offsets == nil {
			continue
		}
		i, found := slices.BinarySearch(offsets.verified, c.Offset)
		u, disputed := slices.BinarySearch(offsets.uncertain, c.Offset)
		if disputed || found != (c.Kind == codexExecution) {
			continue
		}
		s := scope{c.Source, c.Turn}
		rank := i - copies[s]
		if c.Kind == codexExecution {
			copies[s]++
		}
		if m.Generation != "" || m.Boundary != "" {
			continue
		}
		in.localRequest[m.ID] = rank
		if !m.Usage.complete() {
			continue
		}
		key := localKey{s, rank, u, c.Thread, c.Role, m.Usage.Value}
		if c.Kind == codexExecution {
			native[key] = append(native[key], m.ID)
		} else {
			raws[m.ID] = key
		}
	}
	// Bound the candidate product before allocating witness sets. The
	// settlement pass still charges the actual encoded sets and edges.
	budget := codexSettlementWork{ctx: ctx, in: *in}
	for _, raw := range members {
		key, ok := raws[raw.ID]
		if !ok {
			continue
		}
		var matches []codexEvidenceRelation
		for _, id := range native[key] {
			if err := budget.charge(int64(len(id) + len(raw.ID))); err != nil {
				return err
			}
			r := codexEvidenceRelation{Kind: codexRawVote, From: id, To: raw.ID, State: codexUnknown}
			if !denied[r.key()] {
				matches = append(matches, r)
			}
		}
		if len(matches) != 0 {
			in.Witnesses = append(in.Witnesses, matches)
		}
	}
	return nil
}

func (v *codexReadView) settle(ctx context.Context, in *codexReadInputs, group codexReadGroup) error {
	old := group.old
	out, err := settleCodexEvidence(ctx, group.input)
	if err != nil {
		return err
	}
	for key := range old {
		v.removed[key] = true
	}
	for _, e := range out.Events {
		scope := e.Facts.codexResponse
		span := v.spans[e.SessionID]
		if scope.Measured && scope.Scope == codexExecution {
			span.add(e.EventAt, e.EventAt)
			span.calls++
		}
		v.spans[e.SessionID] = span
		run := in.runFor(e, out, old)
		if prev := old[e.Key]; prev != nil && prev.unchanged(e, run) {
			delete(v.removed, e.Key)
			continue
		}
		scope.Representations = nil
		v.changes = append(v.changes, storedEvent{Event: e, runID: run.id, runExact: run.exact,
			runProvider: run.provider, runMultiplier: run.multiplier, runStart: run.started})
	}
	return nil
}

// Codex rebuildSessions uses SQLite MIN/MAX on the stored text. This is
// deliberately distinct from invocation ordering within a second.
func (s *codexReadSpan) add(first, last string) {
	if !s.first.Valid || first < s.first.String {
		s.first = sql.NullString{String: first, Valid: true}
	}
	if !s.last.Valid || last > s.last.String {
		s.last = sql.NullString{String: last, Valid: true}
	}
}

func (v *codexReadView) completeSpans(ctx context.Context, tx *sql.Tx) error {
	if len(v.spans) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT session_id,MIN(event_at),MAX(event_at) FROM usage_events
WHERE client='codex' AND event_key NOT GLOB 'codex:response:*' GROUP BY session_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, first, last string
		if err := rows.Scan(&id, &first, &last); err != nil {
			return err
		}
		if span, ok := v.spans[id]; ok {
			span.add(first, last)
			v.spans[id] = span
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	starts, err := tx.QueryContext(ctx, `SELECT session_id,MIN(session_started_at) FROM usage_source_files
WHERE session_id IS NOT NULL AND session_started_at<>'' GROUP BY session_id`)
	if err != nil {
		return err
	}
	defer starts.Close()
	for starts.Next() {
		var id, started string
		if err := starts.Scan(&id, &started); err != nil {
			return err
		}
		if span, ok := v.spans[id]; ok && span.first.Valid {
			span.started.String = started
			v.spans[id] = span
		}
	}
	return starts.Err()
}

func (r *pricingRead) toolSessionStart(ctx context.Context, client, id string, physical sql.NullString) (sql.NullString, error) {
	if client != "codex" {
		return physical, nil
	}
	if err := r.requireCodex(ctx); err != nil {
		return sql.NullString{}, err
	}
	if r.codex != nil {
		if span, ok := r.codex.spans[id]; ok {
			return span.first, nil
		}
	}
	return physical, nil
}

// An unresolved occurrence can be the only reason a report needs the
// earliest day. Its measurement is irrelevant to period selection.
func (r *pricingRead) earliestOccurrence(ctx context.Context) (*time.Time, error) {
	var first *time.Time
	err := r.visitPage(ctx, InvocationPricingFilter{occurrences: true}, 1, 0, false, func(_ storedEvent, at time.Time) error {
		first = &at
		return nil
	})
	return first, err
}

// earliestPhysicalOccurrence is the first stored event of any client,
// without the Codex projection. A report restricted to another client takes
// its `all` start from here: the start stays global, so none of the selected
// rows can fall before it, and unrelated Codex evidence cannot refuse it.
// As in earliestSignalAt, the index bounds the sort to the first second.
func earliestPhysicalOccurrence(ctx context.Context, db usageQueryer) (*time.Time, error) {
	const query = `WITH first_second(t) AS (
		SELECT substr(MIN(event_at),1,19) FROM usage_events
	)
	SELECT event_at FROM first_second JOIN usage_events ON event_at BETWEEN t AND t||'Z'
	ORDER BY rtrim(event_at,'Z') LIMIT 1`
	var raw string
	if err := db.QueryRowContext(ctx, query).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

func compareReadEvents(a, b storedEvent) int {
	if cmp := strings.Compare(strings.TrimSuffix(a.EventAt, "Z"), strings.TrimSuffix(b.EventAt, "Z")); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.Key, b.Key)
}

func (r *pricingRead) visitProjectedPage(ctx context.Context, v *codexReadView, filter InvocationPricingFilter, limit, offset int, exact bool, visit func(storedEvent, time.Time) error) error {
	done := errors.New("end of invocation page")
	emit := func(e storedEvent, at time.Time) error {
		scope, measured, _ := codexEventScope(e)
		if !filter.occurrences && (!measured || filter.SessionID != "" && scope != codexExecution) {
			return nil
		}
		if offset > 0 {
			offset--
			return nil
		}
		if span, ok := v.spans[e.SessionID]; e.Client == "codex" && ok {
			e.sessionStart, e.processStart, e.sessionEnd = span.first, span.started, span.last
			e.processStart.Valid = span.first.Valid
		}
		if err := visit(e, at); err != nil {
			return err
		}
		if limit > 0 {
			limit--
			if limit == 0 {
				return done
			}
		}
		return nil
	}
	changes := v.changes
	drain := func(before *storedEvent) error {
		for len(changes) > 0 && (before == nil || compareReadEvents(changes[0], *before) < 0) {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := changes[0]
			changes = changes[1:]
			if (filter.Client != "" || exact) && filter.Client != e.Client ||
				(filter.Model != "" || exact) && filter.Model != e.Model ||
				filter.SessionID != "" && filter.SessionID != e.SessionID ||
				len(filter.treeIDs) > 0 && !slices.Contains(filter.treeIDs, e.SessionID) {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, e.EventAt)
			if err != nil {
				return err
			}
			if !filter.From.IsZero() && at.Before(filter.From) || !filter.To.IsZero() && !at.Before(filter.To) {
				continue
			}
			if err := emit(e, at); err != nil {
				return err
			}
		}
		return nil
	}
	// The SQL stream is safe to narrow only now. Replaced keys are
	// suppressed even if their new carrier falls outside the selection.
	physical := filter
	physical.occurrences = true
	err := r.visitStoredPage(ctx, physical, 0, 0, exact, func(e storedEvent, at time.Time) error {
		if v.removed[e.Key] {
			return nil
		}
		if err := drain(&e); err != nil {
			return err
		}
		return emit(e, at)
	})
	if err == nil {
		err = drain(nil)
	}
	if err == done {
		return nil
	}
	return err
}

// Direct readers and partition consumers can share an already open report
// snapshot without checking capabilities through Store.DB a second time.
func (r *pricingRead) events(ctx context.Context, client, session string) ([]storedEvent, error) {
	return r.filteredEvents(ctx, InvocationPricingFilter{Client: client, SessionID: session}, false)
}

func (r *pricingRead) eventsRangeFiltered(ctx context.Context, from, to time.Time, client, model string, exact bool) ([]storedEvent, error) {
	return r.filteredEvents(ctx, InvocationPricingFilter{Client: client, Model: model, From: from, To: to}, exact)
}

func (r *pricingRead) filteredEvents(ctx context.Context, f InvocationPricingFilter, exact bool) ([]storedEvent, error) {
	out := []storedEvent{}
	err := r.visitPage(ctx, f, 0, 0, exact, func(e storedEvent, _ time.Time) error {
		out = append(out, e)
		return nil
	})
	return out, err
}
