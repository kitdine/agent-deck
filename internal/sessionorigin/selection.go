package sessionorigin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// MaxSelectionRetries bounds how often a selection is re-read when the
// serving vector moves between capture and verification. Usage reads follow
// the same vector under the same bound; this package imports usage, so the
// value is defined there.
const MaxSelectionRetries = usage.MaxTreeReadRetries

var (
	// ErrSelectionStale reports a vector that kept moving through every retry.
	ErrSelectionStale = errors.New("session selection generation kept changing")
	// ErrSessionsUnavailable reports an unreadable session index.
	ErrSessionsUnavailable = errors.New("session index unavailable")
	// ErrClassificationUnavailable reports an unreadable core. Missing
	// classification metadata is not this error: it reads as unknown.
	ErrClassificationUnavailable = errors.New("session classification unavailable")
	// ErrGenerationUnavailable reports a vector that could not be verified.
	ErrGenerationUnavailable = errors.New("serving generation unavailable")
)

// Selection is one read-only session-scope request. A zero From/To selects
// every time; otherwise a session belongs to the window when its last event
// falls in [From, To). Query, when set, selects search matches instead of
// sessions.
type Selection struct {
	Scope  string    `json:"scope"`
	Client string    `json:"client"`
	Period string    `json:"period,omitempty"`
	From   time.Time `json:"-"`
	To     time.Time `json:"-"`
	Query  string    `json:"-"`
}

// Validate rejects a selection before any state is read.
func (s Selection) Validate() error {
	if s.Scope != ScopeWork && s.Scope != ScopeAuxiliary && s.Scope != ScopeAll {
		return fmt.Errorf("%w: session scope", ErrInvalidArgument)
	}
	if s.Client != "" && !KnownClient(s.Client) {
		return fmt.Errorf("%w: client", ErrInvalidArgument)
	}
	if s.From.IsZero() != s.To.IsZero() || (!s.From.IsZero() && !s.From.Before(s.To)) {
		return fmt.Errorf("%w: time range", ErrInvalidArgument)
	}
	return nil
}

// key identifies what a publication answers; a result for another key is
// never a fallback for this one.
func (s Selection) key() string {
	bound := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("scope=%q client=%q period=%q from=%q to=%q query=%q", s.Scope, s.Client, s.Period, bound(s.From), bound(s.To), s.Query)
}

// Vector is the serving generation a selection was read at.
type Vector struct {
	CoreEpoch       int64 `json:"core_epoch"`
	UsageRevision   int64 `json:"usage_revision"`
	SessionEpoch    int64 `json:"session_epoch"`
	SessionRevision int64 `json:"session_revision"`
}

func vectorOf(generation store.ServingGeneration) Vector {
	return Vector{CoreEpoch: generation.CoreEpoch, UsageRevision: generation.UsageRevision, SessionEpoch: generation.SessionEpoch, SessionRevision: generation.SessionRevision}
}

func (v Vector) sameEpochs(other Vector) bool {
	return v.CoreEpoch == other.CoreEpoch && v.SessionEpoch == other.SessionEpoch
}

// OverrideState is the user override a session's classification considered.
// Applied is false for an unmatched binding: the override is kept for review
// and revocation but does not classify.
type OverrideState struct {
	Value          string `json:"value"`
	BindingStatus  string `json:"binding_status"`
	BindingLimited bool   `json:"binding_limited"`
	Applied        bool   `json:"applied"`
}

// Origin is one session's classification as every consumer shows it.
type Origin struct {
	Automatic   string         `json:"automatic"`
	Effective   string         `json:"effective"`
	ReasonCode  string         `json:"reason_code"`
	RuleVersion string         `json:"rule_version"`
	Override    *OverrideState `json:"override"`
	Revision    int64          `json:"revision"`
}

// SelectedSession is one session of a selection.
type SelectedSession struct {
	session.Metadata
	Origin Origin `json:"origin"`
}

// Counts are non-additive figures recomputed from the selected set.
type Counts struct {
	Sessions             int    `json:"sessions"`
	Projects             int    `json:"projects"`
	KnownDurationMS      int64  `json:"known_duration_ms"`
	MissingDurationCount int    `json:"missing_duration_count"`
	AverageDurationMS    *int64 `json:"average_duration_ms"`
}

// Snapshot is one same-generation selection. Sessions is the final selected
// set in List order, before pagination. For a search, Sessions are the
// selected sessions with a match and Documents their matches in Search order.
type Snapshot struct {
	Selection            Selection
	Vector               Vector
	Sessions             []SelectedSession
	Documents            []session.Document
	SelectedSessionCount int
	UnknownCount         int
	Counts               Counts
	// Projects adds up to Counts, longest known duration first.
	Projects []ProjectCount
	// CoverageGaps counts, by reason, the sessions of the selection's client
	// and time window — before the scope is applied — whose effective class is
	// unknown only because classification input could not be read or no longer
	// matches the indexed source (CoverageGapReasons). A scope that excludes
	// unknown sessions, such as auxiliary, is incomplete exactly when this is
	// not empty, even though none of those sessions is in its own set.
	CoverageGaps map[string]int
	// The root projection shares the vector and selection with the node
	// rows, but has its own denominator and coverage.
	Tree             session.Tree
	Roots            []SelectedSession
	RootCounts       Counts
	RootProjects     []ProjectCount
	RootUnknownCount int
	RootCoverageGaps map[string]int
	treeScopes       map[session.TreeKey]string
	auxiliary        []usage.SessionKey
}

func (s Snapshot) TreeScope(client, id string) string {
	if classified := s.treeScopes[session.TreeKey{Client: client, ID: id}]; classified != "" {
		return classified
	}
	return ClassUnknown
}

func (s Snapshot) UsageSessionRowsOptions() usage.SessionRowsOptions {
	return usage.SessionRowsOptions{
		Client: s.Selection.Client, From: s.Selection.From, To: s.Selection.To,
		Filter: s.SessionFilter(), Scopes: s.treeScopes,
		Generation: &store.ServingGeneration{
			CoreEpoch: s.Vector.CoreEpoch, UsageRevision: s.Vector.UsageRevision,
			SessionEpoch: s.Vector.SessionEpoch, SessionRevision: s.Vector.SessionRevision,
		},
	}
}

// CoverageGapReasons are the diagnostic reasons that mean classification input
// was missing or stale rather than confirmed: a session with one of them might
// be auxiliary once its source is readable again. Confirmed unknown states
// (metadata missing, unconfirmed task child, conflict, unsupported rule) are
// not coverage gaps.
var CoverageGapReasons = []string{ReasonOriginInputMismatch, ReasonOriginSourceUnavailable}

func isCoverageGap(reason string) bool {
	for _, gap := range CoverageGapReasons {
		if reason == gap {
			return true
		}
	}
	return false
}

// SessionFilter restricts work signals to the snapshot's scope. Work keeps
// every session that is not effectively auxiliary, so unknown and
// usage-only sessions stay in Work; All selects everything.
func (s Snapshot) SessionFilter() *usage.SessionFilter {
	switch s.Selection.Scope {
	case ScopeWork:
		return usage.ExcludeSessions(s.auxiliary)
	case ScopeAuxiliary:
		return usage.IncludeSessions(s.auxiliary)
	}
	return nil
}

// Reader assembles selections from read-only stores. Verify reads the
// current serving vector over a fresh connection; when nil it verifies
// StateRoot's serving generation under the same bound as the selection's own
// reads, not the startup identity budget. Home locates the directories that
// project grouping knows by name.
type Reader struct {
	Core      *store.Store
	Sessions  *store.Store
	StateRoot string
	Home      string
	Verify    func(context.Context) (store.ServingGeneration, error)
}

// beforeSelectionVerify lets tests interleave writes between a selection's
// reads and its verification.
var beforeSelectionVerify = func(attempt int) {}

// Select reads the selection in a read transaction per database, runs attach
// for further data that must share its generation (for example work
// signals), then verifies the vector over a new connection. A moved vector
// discards the candidate and retries at most MaxSelectionRetries times.
// Select never writes, scans or opens a source.
func (r Reader) Select(ctx context.Context, selection Selection, attach func(context.Context, *Snapshot) error) (Snapshot, error) {
	if err := selection.Validate(); err != nil {
		return Snapshot{}, err
	}
	verify := r.Verify
	if verify == nil {
		verify = func(ctx context.Context) (store.ServingGeneration, error) {
			return store.VerifyServingGeneration(ctx, r.StateRoot)
		}
	}
	observerDir := ObserverDataDir(r.StateRoot)
	for attempt := 0; attempt <= MaxSelectionRetries; attempt++ {
		snapshot, err := r.read(ctx, selection, observerDir)
		if errors.Is(err, ErrSelectionStale) {
			continue
		}
		if err != nil {
			return Snapshot{}, err
		}
		if attach != nil {
			if err := attach(ctx, &snapshot); err != nil {
				return Snapshot{}, err
			}
		}
		beforeSelectionVerify(attempt)
		current, err := verify(ctx)
		if err != nil {
			return Snapshot{}, fmt.Errorf("%w: %v", ErrGenerationUnavailable, err)
		}
		if vectorOf(current) == snapshot.Vector {
			return snapshot, nil
		}
	}
	return Snapshot{}, ErrSelectionStale
}

// SelectAbsentCore answers a selection when the core database file does not
// exist. A core that was never created holds no origin, evidence, override or
// preference, so every indexed session is unknown/origin_metadata_missing and
// stays in Work. The index is read in one read transaction, so the result is
// self-consistent without a cross-database vector check; the core half of
// its vector is zero. It must never be used for a core that exists but cannot
// be read: that remains ErrClassificationUnavailable.
func (r Reader) SelectAbsentCore(ctx context.Context, selection Selection) (Snapshot, error) {
	if err := selection.Validate(); err != nil {
		return Snapshot{}, err
	}
	index, err := session.ReadIndexSnapshot(ctx, r.Sessions.DB, selection.Query)
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrSessionsUnavailable, err)
	}
	snapshot := Snapshot{Selection: selection, Vector: Vector{SessionEpoch: index.Epoch, SessionRevision: index.Revision}}
	return assemble(snapshot, index, store.OriginSelectionState{}, session.CoreTreeSnapshot{}, r.Home, ObserverDataDir(r.StateRoot)), nil
}

func (r Reader) read(ctx context.Context, selection Selection, observerDir string) (Snapshot, error) {
	index, err := session.ReadIndexSnapshot(ctx, r.Sessions.DB, selection.Query)
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrSessionsUnavailable, err)
	}
	state, err := r.Core.ReadOriginSelectionState(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrClassificationUnavailable, err)
	}
	tx, err := r.Core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrClassificationUnavailable, err)
	}
	defer tx.Rollback()
	tree, err := session.ReadCoreTree(ctx, tx, r.Home)
	if err != nil {
		return Snapshot{}, fmt.Errorf("%w: %v", ErrClassificationUnavailable, err)
	}
	if tree.Epoch != state.Epoch || tree.Revision != state.Revision {
		return Snapshot{}, ErrSelectionStale
	}
	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Selection: selection, Vector: Vector{CoreEpoch: state.Epoch, UsageRevision: state.Revision, SessionEpoch: index.Epoch, SessionRevision: index.Revision}}
	return assemble(snapshot, index, state, tree, r.Home, observerDir), nil
}

type sessionKey struct{ client, sessionID string }

// assemble applies canonical identity (already resolved by the index read),
// then classification, then client, time and scope, and only then counts.
func assemble(snapshot Snapshot, index session.IndexSnapshot, state store.OriginSelectionState, core session.CoreTreeSnapshot, home, observerDir string) Snapshot {
	selection := snapshot.Selection
	origins := make(map[sessionKey]store.SessionOrigin, len(state.Origins))
	for _, item := range state.Origins {
		origins[sessionKey{item.Client, item.SessionID}] = item
	}
	overrides := make(map[sessionKey]store.OriginOverride, len(state.Overrides))
	for _, item := range state.Overrides {
		overrides[sessionKey{item.Client, item.SessionID}] = item
	}
	classes := make([]Origin, len(index.Sessions))
	for i, indexed := range index.Sessions {
		key := sessionKey{indexed.Client, indexed.SessionID}
		var origin *store.SessionOrigin
		if item, ok := origins[key]; ok {
			origin = &item
			if indexed.Client == "codex" && !core.TelemetryOwns(session.TreeKey{Client: indexed.Client, ID: indexed.SessionID}) {
				switch item.RuleVersion {
				case RuleCodexOTelBackgroundV1, RuleCodexOTelTUIBackgroundV1, RuleCodexOTelExecWorkV1:
					projected := session.TelemetrySourcePath(indexed.Client, indexed.SessionID)
					if slices.ContainsFunc(indexed.Copies, func(copy session.SourceCopy) bool { return copy.Identity == projected }) {
						// Ownership may move before the synthetic copy is
						// removed. Its stored class has lost its input proof.
						origin.InputToken = ""
					}
				}
			}
		}
		var override *store.OriginOverride
		if item, ok := overrides[key]; ok {
			override = &item
		}
		classes[i] = classify(indexed, origin, override, state.SchemaVersion == 34)
		index.Sessions[i].SetBackground(classes[i].Effective == ClassAuxiliary)
	}
	index.ResolveProjects(home, observerDir)
	snapshot.Tree = session.BuildTree(index, core)
	indexedPositions := make(map[session.TreeKey]int, len(index.Sessions))
	for position, row := range index.Sessions {
		indexedPositions[session.TreeKey{Client: row.Client, ID: row.SessionID}] = position
	}
	snapshot.treeScopes = make(map[session.TreeKey]string, len(index.Sessions))
	snapshot.RootCoverageGaps = map[string]int{}
	seenRootCoverage := map[session.TreeKey]bool{}
	selected := map[sessionKey]bool{}
	snapshot.Sessions = []SelectedSession{}
	snapshot.CoverageGaps = map[string]int{}
	for i, indexed := range index.Sessions {
		key, classified := sessionKey{indexed.Client, indexed.SessionID}, classes[i]
		treeKey := session.TreeKey{Client: indexed.Client, ID: indexed.SessionID}
		node := snapshot.Tree.Node(treeKey)
		rootKey := session.TreeKey{Client: indexed.Client, ID: node.Root}
		rootIndex, hasRoot := indexedPositions[rootKey]
		effective := ClassUnknown
		if hasRoot {
			effective = classes[rootIndex].Effective
		} else if core.TelemetryOwns(treeKey) && slices.Contains(node.Warnings, session.TreeReindexRequired) {
			// An archive copy can be indexed before it takes usage ownership.
			// Keep the current telemetry classification for selection. The
			// unproved file still supplies neither a root nor a tree edge.
			effective = classified.Effective
		}
		snapshot.treeScopes[treeKey] = effective
		if effective == ClassAuxiliary {
			snapshot.auxiliary = append(snapshot.auxiliary, usage.SessionKey{Client: indexed.Client, SessionID: indexed.SessionID})
		}
		if !selection.inWindow(indexed.Metadata) {
			continue
		}
		if (classified.Override == nil || !classified.Override.Applied) && isCoverageGap(classified.ReasonCode) {
			snapshot.CoverageGaps[classified.ReasonCode]++
		}
		for _, reason := range node.Warnings {
			snapshot.RootCoverageGaps[reason]++
		}
		if hasRoot && !seenRootCoverage[rootKey] {
			rootOrigin := classes[rootIndex]
			if (rootOrigin.Override == nil || !rootOrigin.Override.Applied) && isCoverageGap(rootOrigin.ReasonCode) {
				snapshot.RootCoverageGaps[rootOrigin.ReasonCode]++
			}
			seenRootCoverage[rootKey] = true
		}
		if !InScope(selection.Scope, effective) {
			continue
		}
		selected[key] = true
		snapshot.Sessions = append(snapshot.Sessions, SelectedSession{Metadata: indexed.Metadata, Origin: classified})
	}
	// A published execution can precede its searchable index row. An
	// already verified link still takes the indexed root's scope.
	for _, key := range snapshot.Tree.Postorder() {
		if _, indexed := indexedPositions[key]; indexed {
			continue
		}
		node := snapshot.Tree.Node(key)
		if root, found := indexedPositions[session.TreeKey{Client: key.Client, ID: node.Root}]; found {
			class := classes[root].Effective
			snapshot.treeScopes[key] = class
			if class == ClassAuxiliary {
				snapshot.auxiliary = append(snapshot.auxiliary, usage.SessionKey{Client: key.Client, SessionID: key.ID})
			}
		}
	}
	if selection.Query != "" {
		snapshot.Documents = []session.Document{}
		matched := map[sessionKey]bool{}
		for _, document := range index.Documents {
			key := sessionKey{document.Client, document.SessionID}
			if selected[key] {
				snapshot.Documents = append(snapshot.Documents, document)
				matched[key] = true
			}
		}
		withMatches := snapshot.Sessions[:0]
		for _, item := range snapshot.Sessions {
			if matched[sessionKey{item.Client, item.SessionID}] {
				withMatches = append(withMatches, item)
			}
		}
		snapshot.Sessions = withMatches
		snapshot.SelectedSessionCount = len(withMatches)
	}
	snapshot.Counts, snapshot.UnknownCount = countSessions(snapshot.Sessions, selection.From, selection.To)
	snapshot.Projects = countProjects(snapshot.Sessions, selection.From, selection.To)
	roots := map[session.TreeKey]bool{}
	for _, item := range snapshot.Sessions {
		node := snapshot.Tree.Node(session.TreeKey{Client: item.Client, ID: item.SessionID})
		if node.Root != "" {
			roots[session.TreeKey{Client: item.Client, ID: node.Root}] = true
		}
	}
	snapshot.Roots = []SelectedSession{}
	// ReadIndexSnapshot already sorted the originals by their own LastAt.
	for i, row := range index.Sessions {
		if roots[session.TreeKey{Client: row.Client, ID: row.SessionID}] {
			snapshot.Roots = append(snapshot.Roots, SelectedSession{Metadata: row.Metadata, Origin: classes[i]})
		}
	}
	snapshot.RootCounts, snapshot.RootUnknownCount = countSessions(snapshot.Roots, selection.From, selection.To)
	snapshot.RootProjects = countProjects(snapshot.Roots, selection.From, selection.To)
	return snapshot
}

// inWindow applies the selection's client and time window, which come before
// the scope.
func (s Selection) inWindow(metadata session.Metadata) bool {
	if s.Client != "" && metadata.Client != s.Client {
		return false
	}
	if !s.From.IsZero() {
		last, err := time.Parse(time.RFC3339Nano, metadata.LastAt)
		if err != nil || last.Before(s.From) || !last.Before(s.To) {
			return false
		}
	}
	return true
}

// InScope reports whether an effective class belongs to a scope: Work holds
// work and unknown, Auxiliary only auxiliary, All everything.
func InScope(scope, effective string) bool {
	switch scope {
	case ScopeWork:
		return effective != ClassAuxiliary
	case ScopeAuxiliary:
		return effective == ClassAuxiliary
	}
	return true
}

// Classify derives one indexed session's classification. The stored
// automatic class applies only when its input token equals the token of the
// copies indexed now: otherwise it is work/origin_input_mismatch, so an
// outdated auxiliary class never hides a session. A missing row is
// unknown/origin_metadata_missing. An override classifies only while its
// binding is matched and equals a current or previous birth of a copy.
func Classify(indexed session.IndexedSession, origin *store.SessionOrigin, override *store.OriginOverride) Origin {
	return classify(indexed, origin, override, false)
}

func classify(indexed session.IndexedSession, origin *store.SessionOrigin, override *store.OriginOverride, legacySchema bool) Origin {
	generations := make([]SourceGeneration, 0, len(indexed.Copies))
	for _, copy := range indexed.Copies {
		generations = append(generations, SourceGeneration{Identity: copy.Identity, PrefixHash: copy.PrefixHash, ParserVersion: copy.ParserVersion})
	}
	result := Origin{Automatic: ClassUnknown, ReasonCode: ReasonOriginMetadataMissing, RuleVersion: ReducerVersion}
	if origin != nil {
		matches := origin.InputToken == InputToken(indexed.Client, indexed.SessionID, generations, nil)
		// Schema34 reads must not migrate or reinterpret intact legacy results.
		// Still verify the source generation; schema35 never accepts the retired rules.
		if legacySchema {
			matches = matches || origin.InputToken == inputTokenWithRules(indexed.Client, indexed.SessionID, generations, nil, "origin-reducer-v1", []string{RuleClaudeMemSDKMapV1, RuleCodexOTelBackgroundV1})
		}
		if matches {
			result.Automatic, result.ReasonCode, result.RuleVersion = origin.Automatic, origin.ReasonCode, origin.RuleVersion
		} else {
			result.Automatic, result.ReasonCode = ClassWork, ReasonOriginInputMismatch
		}
	}
	result.Effective = result.Automatic
	if override == nil {
		return result
	}
	result.Revision = override.Revision
	if override.Value == nil {
		return result
	}
	state := OverrideState{Value: *override.Value, BindingStatus: BindingUnmatched, BindingLimited: override.BindingLimited}
	if override.BindingState == BindingMatched && slices.ContainsFunc(indexed.Copies, func(copy session.SourceCopy) bool {
		return matchesCopyBirth(*override, copy.FirstAt, copy.BirthAliases)
	}) {
		state.BindingStatus, state.Applied = BindingMatched, true
		result.Effective = *override.Value
	}
	result.Override = &state
	return result
}

// countSessions recomputes the selection's figures from its own sessions.
// A duration is known when both ends parse and the last is not before the
// first; any other session counts as missing, never as zero.
func countSessions(values []SelectedSession, from, to time.Time) (Counts, int) {
	counts := Counts{Sessions: len(values)}
	projects := map[string]struct{}{}
	unknown, known := 0, 0
	for _, value := range values {
		if value.Origin.Effective == ClassUnknown {
			unknown++
		}
		projects[value.ProjectID] = struct{}{}
		duration, ok := value.DurationWithin(from, to)
		if !ok {
			counts.MissingDurationCount++
			continue
		}
		counts.KnownDurationMS += duration
		known++
	}
	counts.Projects = len(projects)
	if known > 0 {
		average := counts.KnownDurationMS / int64(known)
		counts.AverageDurationMS = &average
	}
	return counts, unknown
}

// ProjectCount is one project's share of a selection. KnownDurationMS is null
// when none of its sessions has a measurable duration.
type ProjectCount struct {
	Label                string `json:"label"`
	Sessions             int    `json:"sessions"`
	KnownDurationMS      *int64 `json:"known_duration_ms"`
	MissingDurationCount int    `json:"missing_duration_count"`
}

func countProjects(values []SelectedSession, from, to time.Time) []ProjectCount {
	totals := map[string]*ProjectCount{}
	for _, value := range values {
		total := totals[value.ProjectID]
		if total == nil {
			total = &ProjectCount{Label: value.ProjectLabel}
			totals[value.ProjectID] = total
		}
		total.Sessions++
		duration, ok := value.DurationWithin(from, to)
		if !ok {
			total.MissingDurationCount++
			continue
		}
		if total.KnownDurationMS == nil {
			total.KnownDurationMS = new(int64)
		}
		*total.KnownDurationMS += duration
	}
	known := func(total *ProjectCount) int64 {
		if total.KnownDurationMS == nil {
			return -1
		}
		return *total.KnownDurationMS
	}
	identities := make([]string, 0, len(totals))
	for identity := range totals {
		identities = append(identities, identity)
	}
	sort.Slice(identities, func(i, j int) bool {
		a, b := totals[identities[i]], totals[identities[j]]
		if known(a) != known(b) {
			return known(a) > known(b)
		}
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		return identities[i] < identities[j]
	})
	out := make([]ProjectCount, 0, len(identities))
	for _, identity := range identities {
		out = append(out, *totals[identity])
	}
	return out
}
