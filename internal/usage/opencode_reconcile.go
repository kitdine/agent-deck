package usage

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// OpenCodeReconcileOptions selects the scope before any grouping. ProjectID
// and SessionID accept a qualified ID or a unique native ID.
type OpenCodeReconcileOptions struct {
	ProjectID, SessionID string
	Location             *time.Location // nil uses time.Local
}

// ErrOpenCodeReconcileAmbiguousID means a native filter needs qualification.
var ErrOpenCodeReconcileAmbiguousID = errors.New("ambiguous OpenCode reconciliation ID; use a qualified ID")

type OpenCodeComparison string

const (
	OpenCodeComparisonUnknown  OpenCodeComparison = "unknown"
	OpenCodeComparisonEqual    OpenCodeComparison = "equal"
	OpenCodeComparisonPositive OpenCodeComparison = "positive"
	OpenCodeComparisonNegative OpenCodeComparison = "negative"
	OpenCodeComparisonMixed    OpenCodeComparison = "mixed"
)

// OpenCodeReconcileAmounts preserves all five native columns. A nil vector
// means no snapshot or subtotal; a nil column is unknown or out of range.
// Retained is the separately frozen subset and never participates in C - A.
type OpenCodeReconcileAmounts struct {
	Cumulative, Attributed, Difference, Retained *NativeTokens
	Comparison                                   OpenCodeComparison
}

// OpenCodeReconcileCoverage describes rows in usable current views only.
type OpenCodeReconcileCoverage struct {
	Pending, Unattributed, WithoutUsageDate int
}

type OpenCodeReconcileSnapshot struct {
	OpenCodeReconcileAmounts
	ObservedAt string
}

// OpenCodeReconcileSession keeps the last complete snapshot separate when the
// session no longer has current values. Times are UTC; empty means unknown.
type OpenCodeReconcileSession struct {
	OpenCodeReconcileAmounts
	ID, NativeID                             string
	ProjectID, NativeProjectID, ProjectLabel string
	Status                                   LogicalCurrentStatus
	Reason, MemberState                      string
	ObservedAt, VerifiedAt, RetainedAt       string
	LastSnapshot                             *OpenCodeReconcileSnapshot
	Coverage                                 *OpenCodeReconcileCoverage
}

// OpenCodeReconcileScope totals comparable columns, with coverage and
// directions for the observed members. Counts of pending, unavailable and
// non-comparable sessions are nil when scope membership cannot be verified.
type OpenCodeReconcileScope struct {
	OpenCodeReconcileAmounts
	Status                                                 LogicalCurrentStatus
	Reason, VerifiedAt, RetainedAt                         string
	PendingCount, UnavailableCount, NotComparableSessions  *int
	ComparableSessions, PositiveSessions, NegativeSessions int
	Coverage                                               *OpenCodeReconcileCoverage
}

type OpenCodeReconcileProject struct {
	OpenCodeReconcileScope
	ID, NativeID, Label string
}

// OpenCodeReconcileDetail is attributed-only. Models are keyed by both
// ProviderID and ModelID; days use the report's local calendar. Coverage
// of these groups comes from the report's filtered Totals.
type OpenCodeReconcileDetail struct {
	ProviderID, ModelID, Day string
	Attributed               NativeTokens
	VerifiedAt               string
}

// OpenCodeReconcileReport supplies sorted, unpaginated groups to the CLI.
// RosterKnown and CurrentEmpty describe the source slot, before filtering.
type OpenCodeReconcileReport struct {
	RosterKnown, CurrentEmpty bool
	Timezone                  string
	Totals                    OpenCodeReconcileScope
	Sessions                  []OpenCodeReconcileSession
	Projects                  []OpenCodeReconcileProject
	Providers, Models, Days   []OpenCodeReconcileDetail
	Stored                    OpenCodeReconcileStored
}

// OpenCodeReconcileStored adds up what the sessions had when they were last
// finalized, whether or not that is still current. Times are of that view. A
// session that is confirmed absent only adds what it retained.
type OpenCodeReconcileStored struct {
	ObservedAt              string
	Projects                map[string]OpenCodeReconcileScope
	Providers, Models, Days []OpenCodeReconcileDetail
}

// ReadOpenCodeReconciliation only reads the AgentDeck core database. The caller's
// read transaction pins the roster, current pointers, C/A and frozen retained
// rows together. Combined history has a separate reader and is not an input.
func ReadOpenCodeReconciliation(ctx context.Context, tx *sql.Tx, container ingest.Container, options OpenCodeReconcileOptions) (OpenCodeReconcileReport, error) {
	if container.Client != sourceid.OpenCode || container.Slot == "" {
		return OpenCodeReconcileReport{}, errors.New("invalid OpenCode reconciliation slot")
	}
	var schema int
	if err := tx.QueryRowContext(ctx, `SELECT version FROM schema_metadata`).Scan(&schema); err != nil {
		return OpenCodeReconcileReport{}, err
	}
	if schema < store.LogicalRecordPagesSchemaVersion {
		return OpenCodeReconcileReport{}, fmt.Errorf("%w: OpenCode reconciliation", store.ErrMigrationRequired)
	}

	// Bind the accepted roster to the registration version, as the current
	// writer does. Zero members additionally need the committed empty proof.
	var inventory string
	var members int
	var empty bool
	emptyDigest := ingest.NewDomainManifest(ingest.DomainUsage, nil).MembersDigest
	err := tx.QueryRowContext(ctx, `SELECT k.inventory_id,k.member_count,
	    k.state='complete' AND k.member_count=0 AND k.members_digest=?3 AND c.availability='available'
	    AND c.coverage_epoch=d.epoch AND c.coverage_version=k.committed_version AND c.coverage_inventory_id=k.inventory_id
	    AND c.coverage_lineage=k.lineage AND c.coverage_generation=k.generation AND c.coverage_members=0
	    AND c.coverage_digest=?3 AND c.observed_at<>''
	  FROM domain_coverage_heads h JOIN inventory_runs r USING(inventory_id)
	  JOIN derived_snapshot_generation d ON d.singleton=1 AND d.epoch=r.epoch
	  JOIN inventory_containers k ON k.inventory_id=r.inventory_id AND k.client=?1 AND k.container_slot=?2
	  JOIN logical_container_registrations c ON c.client=k.client AND c.container_slot=k.container_slot AND c.lineage=k.lineage AND c.epoch=d.epoch
	  WHERE h.singleton=1 AND (k.state='pending' AND c.version=k.registration_version
	    OR k.state IN ('admitted','complete') AND c.version=k.committed_version AND c.inventory_id=k.inventory_id AND c.generation=k.generation)`,
		container.Client, container.Slot, emptyDigest).Scan(&inventory, &members, &empty)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return OpenCodeReconcileReport{}, err
	}

	sessions, err := readOpenCodeReconcileSessions(ctx, tx, container, inventory)
	if err != nil {
		return OpenCodeReconcileReport{}, err
	}
	projectID, err := resolveOpenCodeReconcileID(sessions, options.ProjectID, func(s OpenCodeReconcileSession) (string, string) {
		return s.ProjectID, s.NativeProjectID
	})
	if err != nil {
		return OpenCodeReconcileReport{}, err
	}
	sessionID, err := resolveOpenCodeReconcileID(sessions, options.SessionID, func(s OpenCodeReconcileSession) (string, string) {
		return s.ID, s.NativeID
	})
	if err != nil {
		return OpenCodeReconcileReport{}, err
	}
	if sessionID != "" {
		sessions = slices.DeleteFunc(sessions, func(s openCodeReconcileSession) bool { return s.row.ID != sessionID })
	}
	rosterKnown := inventory != "" && (members > 0 || empty)
	// A roster can name a session before a current publication places it in
	// a project. It is a coverage gap for any project it could belong to.
	projectRosterKnown := rosterKnown && !slices.ContainsFunc(sessions, func(s openCodeReconcileSession) bool {
		return s.row.MemberState == "present" && s.row.ProjectID == "" && s.row.Status != LogicalCurrentReady
	})
	if projectID != "" {
		sessions = slices.DeleteFunc(sessions, func(s openCodeReconcileSession) bool { return s.row.ProjectID != projectID })
	}
	location := cmp.Or(options.Location, time.Local)
	details, stored := openCodeDetails{}, openCodeDetails{}
	if err := readOpenCodeReconcileRecords(ctx, tx, sessions, location, details, stored); err != nil {
		return OpenCodeReconcileReport{}, err
	}
	report := openCodeReconcileReport(sessions, details, stored, rosterKnown, projectRosterKnown, empty, options)
	report.Timezone = location.String()
	return report, nil
}

type openCodeReconcileSession struct {
	key                          string
	generation                   int64
	row                          OpenCodeReconcileSession
	snapshot                     OpenCodeReconcileSnapshot
	attributed, retained, absent openCodeTokenFold
	coverage                     OpenCodeReconcileCoverage
}

func readOpenCodeReconcileSessions(ctx context.Context, tx *sql.Tx, container ingest.Container, inventory string) ([]openCodeReconcileSession, error) {
	// Read the current pointer and metadata, not T2's SQL SUM: reconciliation
	// needs the normalized records by dimension and must isolate overflow to
	// one column instead of failing the entire read.
	rows, err := tx.QueryContext(ctx, `WITH roster AS (
	    SELECT source_path AS source_key FROM source_domain_checkpoints WHERE inventory_id=?1 AND container_slot=?2 AND container_client=?3
	  ), members AS (
	    SELECT source_key FROM opencode_session_state WHERE container_slot=?2 UNION SELECT source_key FROM roster
	  )
	  SELECT m.source_key,coalesce(f.session_id,''),coalesce(s.current_project_id,''),coalesce(s.current_project_label,''),
	    coalesce(s.history_project_id,''),coalesce(s.history_project_label,''),coalesce(s.current_generation,0),coalesce(s.current_status,'pending'),coalesce(s.current_reason,''),
	    coalesce(s.current_observed_at,''),coalesce(s.current_verified_at,''),coalesce(json_extract(s.head_evidence,'$.current.state'),''),
	    s.cumulative_input,s.cumulative_output,s.cumulative_reasoning,s.cumulative_cache_read,s.cumulative_cache_write,r.source_key IS NOT NULL
	  FROM members m LEFT JOIN opencode_session_state s ON s.source_key=m.source_key AND s.container_slot=?2
	  LEFT JOIN roster r ON r.source_key=m.source_key
	  LEFT JOIN usage_source_files f ON f.path=s.source_key
	  ORDER BY m.source_key`, inventory, container.Slot, container.Client)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []openCodeReconcileSession
	for rows.Next() {
		var session openCodeReconcileSession
		var metadata LogicalCurrentSession
		var status, proof, historyProject, historyLabel string
		var listed bool
		var cumulative NativeTokens
		row := &session.row
		if err := rows.Scan(&session.key, &row.NativeID, &row.NativeProjectID, &row.ProjectLabel, &historyProject, &historyLabel,
			&session.generation, &status, &metadata.Reason, &session.snapshot.ObservedAt, &row.VerifiedAt, &proof,
			&cumulative.Input, &cumulative.Output, &cumulative.Reasoning, &cumulative.CacheRead, &cumulative.CacheWrite, &listed); err != nil {
			return nil, err
		}
		metadata.settle(status, proof, inventory != "", listed)
		row.Status, row.Reason = metadata.Status, metadata.Reason
		row.MemberState = "unknown"
		switch row.Status {
		case LogicalCurrentReady:
			row.MemberState = "present"
			row.ObservedAt, row.RetainedAt = session.snapshot.ObservedAt, session.snapshot.ObservedAt
		case LogicalCurrentAbsent:
			row.MemberState = "absent"
			row.RetainedAt, row.VerifiedAt = row.VerifiedAt, ""
			// A session can be confirmed absent before its first finalization.
			if session.generation == 0 {
				row.NativeProjectID, row.ProjectLabel = historyProject, historyLabel
			}
		default:
			row.VerifiedAt = ""
			if listed {
				row.MemberState = "present"
			}
		}
		session.snapshot.Cumulative = &cumulative
		row.identify(session.key)
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func (s *OpenCodeReconcileSession) identify(key string) {
	s.ID = strings.TrimPrefix(key, "opencode:db-session:")
	lineage, encoded, _ := strings.Cut(s.ID, ":")
	if s.NativeID == "" {
		// A member that only appears on the roster has no usage source row yet.
		if raw, err := base64.RawURLEncoding.DecodeString(encoded); err == nil {
			s.NativeID = string(raw)
		}
	}
	if s.NativeProjectID != "" {
		s.ProjectID = lineage + ":" + base64.RawURLEncoding.EncodeToString([]byte(s.NativeProjectID))
		if strings.TrimSpace(s.ProjectLabel) == "" {
			s.ProjectLabel = s.NativeProjectID
		}
	}
}

func resolveOpenCodeReconcileID(sessions []openCodeReconcileSession, filter string, ids func(OpenCodeReconcileSession) (qualified, native string)) (string, error) {
	if filter == "" {
		return "", nil
	}
	var matched string
	var ambiguous bool
	for _, session := range sessions {
		qualified, native := ids(session.row)
		if filter == qualified {
			return qualified, nil
		}
		if filter == native {
			ambiguous = ambiguous || matched != "" && matched != qualified
			matched = qualified
		}
	}
	if ambiguous {
		return "", ErrOpenCodeReconcileAmbiguousID
	}
	return cmp.Or(matched, filter), nil
}

func readOpenCodeReconcileRecords(ctx context.Context, tx *sql.Tx, sessions []openCodeReconcileSession, location *time.Location, details, stored openCodeDetails) error {
	if len(sessions) == 0 {
		return nil
	}
	byKey := make(map[string]*openCodeReconcileSession, len(sessions))
	keys := make([]string, 0, len(sessions))
	for i := range sessions {
		session := &sessions[i]
		byKey[session.key] = session
		keys = append(keys, session.key)
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.source_key,r.record_kind,r.generation,r.classification,
	    coalesce(r.provider_id,''),coalesce(r.model_id,''),coalesce(r.event_at,''),
	    r.tokens_input,r.tokens_output,r.tokens_reasoning,r.tokens_cache_read,r.tokens_cache_write
	  FROM json_each(?1) k JOIN opencode_session_state s ON s.source_key=k.value
	  CROSS JOIN opencode_record_state r ON r.source_key=s.source_key AND r.record_kind IN ('current','retained')
	    AND r.generation IN (s.current_generation,0)
	  WHERE r.generation<>0 OR r.record_kind='retained'`, string(encoded))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, kind, classification, provider, model, at string
		var generation int64
		var tokens NativeTokens
		if err := rows.Scan(&key, &kind, &generation, &classification, &provider, &model, &at,
			&tokens.Input, &tokens.Output, &tokens.Reasoning, &tokens.CacheRead, &tokens.CacheWrite); err != nil {
			return err
		}
		session := byKey[key]
		if kind == "retained" {
			if generation == 0 {
				session.absent.addRecord(tokens)
			} else {
				session.retained.addRecord(tokens)
			}
			continue
		}
		session.addCurrent(classification, provider, model, at, tokens, location, details, stored)
	}
	return rows.Err()
}

func (s *openCodeReconcileSession) addCurrent(classification, provider, model, at string, tokens NativeTokens, location *time.Location, details, stored openCodeDetails) {
	ready := s.row.Status == LogicalCurrentReady
	switch {
	case classification == LogicalCurrentAttributed && provider != "" && model != "":
		s.attributed.addRecord(tokens)
	case !ready || classification == string(ingest.OpenCodeInherited):
		return
	case classification == string(ingest.OpenCodePendingCompletion):
		s.coverage.Pending++
		return
	case classification == string(ingest.OpenCodeUnsupportedMessage) && tokens == (NativeTokens{}):
		// The writer also uses this shape for presence-only, unmetered rows.
		return
	default:
		s.coverage.Unattributed++
		return
	}
	day := ""
	if when, err := time.Parse(time.RFC3339Nano, at); err == nil && !when.IsZero() {
		day = when.In(location).Format(time.DateOnly)
	} else {
		s.coverage.WithoutUsageDate++
	}
	if ready {
		details.add(provider, model, day, tokens, s.row.VerifiedAt)
	}
	if s.row.Status != LogicalCurrentAbsent {
		stored.add(provider, model, day, tokens, s.snapshot.ObservedAt)
	}
}

func (s *openCodeReconcileSession) result() OpenCodeReconcileSession {
	row := s.row
	row.Comparison = OpenCodeComparisonUnknown
	if s.generation > 0 {
		s.snapshot.Attributed = s.attributed.records()
		s.snapshot.Retained = s.retained.records()
		s.snapshot.Difference, s.snapshot.Comparison = compareOpenCodeTokens(s.snapshot.Cumulative, s.snapshot.Attributed)
		if row.Status == LogicalCurrentReady {
			row.OpenCodeReconcileAmounts = s.snapshot.OpenCodeReconcileAmounts
			row.Coverage = &s.coverage
		} else {
			row.LastSnapshot = &s.snapshot
		}
	}
	if row.Status == LogicalCurrentAbsent {
		row.Retained = s.absent.records()
	}
	return row
}

// stored is the session as it was when it was last finalized.
func (s OpenCodeReconcileSession) stored() OpenCodeReconcileSession {
	switch {
	case s.Status == LogicalCurrentReady:
		s.VerifiedAt = s.ObservedAt
	case s.Status == LogicalCurrentAbsent || s.LastSnapshot == nil:
	default:
		s.OpenCodeReconcileAmounts = s.LastSnapshot.OpenCodeReconcileAmounts
		s.Status, s.VerifiedAt, s.RetainedAt = LogicalCurrentReady, s.LastSnapshot.ObservedAt, s.LastSnapshot.ObservedAt
		// The coverage of an earlier view is not known.
		s.Coverage = new(OpenCodeReconcileCoverage)
	}
	return s
}

// Nonnegative native counts make subtraction safe, but not addition. A
// missing input to a record set or an overflowing column stays unknown.
type openCodeTokenFold struct {
	values         [5]int64
	known, unknown [5]bool
	hasRecords     bool
}

func (f *openCodeTokenFold) addColumn(column int, value int64) {
	if !f.unknown[column] {
		sum, ok := countSum(f.values[column], value)
		f.values[column], f.known[column], f.unknown[column] = sum, ok, !ok
	}
}

func (f *openCodeTokenFold) addRecord(tokens NativeTokens) {
	f.hasRecords = true
	for i, count := range tokens.counts() {
		if count == nil {
			f.unknown[i] = true
		} else {
			f.addColumn(i, *count)
		}
	}
}

func (f *openCodeTokenFold) tokens() *NativeTokens {
	var tokens NativeTokens
	for i, column := range tokens.columns() {
		if f.known[i] && !f.unknown[i] {
			value := f.values[i]
			*column = &value
		}
	}
	return &tokens
}

func (f *openCodeTokenFold) records() *NativeTokens {
	if !f.hasRecords {
		return zeroTokens()
	}
	return f.tokens()
}

func compareOpenCodeTokens(cumulative, attributed *NativeTokens) (*NativeTokens, OpenCodeComparison) {
	if cumulative == nil || attributed == nil {
		return nil, OpenCodeComparisonUnknown
	}
	var differences NativeTokens
	var compared, positive, negative bool
	c, a := cumulative.counts(), attributed.counts()
	for i, difference := range differences.columns() {
		if c[i] != nil && a[i] != nil {
			value := *c[i] - *a[i]
			*difference = &value
			compared, positive, negative = true, positive || value > 0, negative || value < 0
		}
	}
	switch {
	case positive && negative:
		return &differences, OpenCodeComparisonMixed
	case positive:
		return &differences, OpenCodeComparisonPositive
	case negative:
		return &differences, OpenCodeComparisonNegative
	case compared:
		return &differences, OpenCodeComparisonEqual
	default:
		return &differences, OpenCodeComparisonUnknown
	}
}

type openCodeScopeFold struct {
	scope                               OpenCodeReconcileScope
	cumulative, attributed, retained    openCodeTokenFold
	pending, unavailable, notComparable int
	pendingReason, unavailableReason    string
}

func (f *openCodeScopeFold) add(session OpenCodeReconcileSession) {
	if session.Retained != nil {
		// Sum the frozen sets that are available for this scope. An unknown
		// column in one of those sets also makes the subtotal column unknown.
		f.retained.addRecord(*session.Retained)
		f.scope.RetainedAt = earliestOpenCodeTime(f.scope.RetainedAt, session.RetainedAt)
	}
	switch session.Status {
	case LogicalCurrentAbsent:
		return
	case LogicalCurrentPending:
		f.pending++
		f.pendingReason = cmp.Or(f.pendingReason, session.Reason)
	case LogicalCurrentUnavailable:
		f.unavailable++
		if f.unavailableReason == "" || session.Reason == CurrentViewLimit {
			f.unavailableReason = session.Reason
		}
	}
	if session.Coverage != nil {
		if f.scope.Coverage == nil {
			f.scope.Coverage = new(OpenCodeReconcileCoverage)
		}
		f.scope.Coverage.Pending += session.Coverage.Pending
		f.scope.Coverage.Unattributed += session.Coverage.Unattributed
		f.scope.Coverage.WithoutUsageDate += session.Coverage.WithoutUsageDate
	}
	if session.Comparison == OpenCodeComparisonUnknown {
		f.notComparable++
		return
	}
	f.scope.ComparableSessions++
	f.scope.VerifiedAt = earliestOpenCodeTime(f.scope.VerifiedAt, session.VerifiedAt)
	if session.Comparison == OpenCodeComparisonPositive || session.Comparison == OpenCodeComparisonMixed {
		f.scope.PositiveSessions++
	}
	if session.Comparison == OpenCodeComparisonNegative || session.Comparison == OpenCodeComparisonMixed {
		f.scope.NegativeSessions++
	}
	c, a := session.Cumulative.counts(), session.Attributed.counts()
	for i, difference := range session.Difference.counts() {
		if difference != nil {
			f.cumulative.addColumn(i, *c[i])
			f.attributed.addColumn(i, *a[i])
		}
	}
}

func (f *openCodeScopeFold) result(rosterKnown, confirmedEmpty bool) OpenCodeReconcileScope {
	scope := f.scope
	switch {
	case f.unavailable > 0:
		scope.Status, scope.Reason = LogicalCurrentUnavailable, f.unavailableReason
	case f.pending > 0 || !rosterKnown:
		scope.Status, scope.Reason = LogicalCurrentPending, f.pendingReason
	default:
		scope.Status = LogicalCurrentReady
	}
	if rosterKnown {
		scope.PendingCount, scope.UnavailableCount = &f.pending, &f.unavailable
		scope.NotComparableSessions = &f.notComparable
	}
	if scope.Coverage != nil {
		scope.Cumulative, scope.Attributed = f.cumulative.tokens(), f.attributed.tokens()
	} else if confirmedEmpty {
		scope.Cumulative, scope.Attributed = zeroTokens(), zeroTokens()
		scope.Coverage = new(OpenCodeReconcileCoverage)
	}
	if scope.RetainedAt != "" {
		scope.Retained = f.retained.tokens()
	} else if confirmedEmpty {
		scope.Retained = zeroTokens()
	}
	scope.Difference, scope.Comparison = compareOpenCodeTokens(scope.Cumulative, scope.Attributed)
	return scope
}

func earliestOpenCodeTime(earliest, at string) string {
	// T2 stores both observation and verification times in fixed-width UTC.
	if earliest == "" || at != "" && at < earliest {
		return at
	}
	return earliest
}

type openCodeDetailKey struct {
	provider, model, day string
}

type openCodeDetailFold struct {
	tokens     openCodeTokenFold
	verifiedAt string
}

type openCodeDetails map[openCodeDetailKey]*openCodeDetailFold

// add counts a record for its provider, its model and its day, if it has one.
func (d openCodeDetails) add(provider, model, day string, tokens NativeTokens, verifiedAt string) {
	keys := []openCodeDetailKey{{provider: provider}, {provider: provider, model: model}}
	if day != "" {
		keys = append(keys, openCodeDetailKey{day: day})
	}
	for _, key := range keys {
		fold := d[key]
		if fold == nil {
			fold = new(openCodeDetailFold)
			d[key] = fold
		}
		fold.tokens.addRecord(tokens)
		fold.verifiedAt = earliestOpenCodeTime(fold.verifiedAt, verifiedAt)
	}
}

// groups sorts providers and models by their IDs, and days from the latest.
func (d openCodeDetails) groups() (providers, models, days []OpenCodeReconcileDetail) {
	providers, models, days = []OpenCodeReconcileDetail{}, []OpenCodeReconcileDetail{}, []OpenCodeReconcileDetail{}
	for key, fold := range d {
		detail := OpenCodeReconcileDetail{ProviderID: key.provider, ModelID: key.model, Day: key.day, Attributed: *fold.tokens.tokens(), VerifiedAt: fold.verifiedAt}
		switch {
		case key.day != "":
			days = append(days, detail)
		case key.model != "":
			models = append(models, detail)
		default:
			providers = append(providers, detail)
		}
	}
	byProvider := func(a, b OpenCodeReconcileDetail) int {
		return cmp.Or(cmp.Compare(a.ProviderID, b.ProviderID), cmp.Compare(a.ModelID, b.ModelID))
	}
	slices.SortFunc(providers, byProvider)
	slices.SortFunc(models, byProvider)
	slices.SortFunc(days, func(a, b OpenCodeReconcileDetail) int { return cmp.Compare(b.Day, a.Day) })
	return providers, models, days
}

func openCodeReconcileReport(sessions []openCodeReconcileSession, details, stored openCodeDetails, rosterKnown, projectRosterKnown, empty bool, options OpenCodeReconcileOptions) OpenCodeReconcileReport {
	report := OpenCodeReconcileReport{RosterKnown: rosterKnown, CurrentEmpty: empty,
		Sessions: make([]OpenCodeReconcileSession, 0, len(sessions)), Projects: []OpenCodeReconcileProject{},
		Stored: OpenCodeReconcileStored{Projects: map[string]OpenCodeReconcileScope{}}}
	report.Providers, report.Models, report.Days = details.groups()
	report.Stored.Providers, report.Stored.Models, report.Stored.Days = stored.groups()
	type projectFold struct {
		nativeID, label string
		totals, stored  openCodeScopeFold
	}
	projects := make(map[string]*projectFold)
	var totals openCodeScopeFold
	for i := range sessions {
		session := sessions[i].result()
		report.Sessions = append(report.Sessions, session)
		totals.add(session)
		snapshot := session.stored()
		report.Stored.ObservedAt = earliestOpenCodeTime(report.Stored.ObservedAt, snapshot.VerifiedAt)
		if session.ProjectID != "" {
			project := projects[session.ProjectID]
			if project == nil {
				project = &projectFold{nativeID: session.NativeProjectID, label: session.ProjectLabel}
				projects[session.ProjectID] = project
			}
			project.totals.add(session)
			project.stored.add(snapshot)
		}
	}
	totalsRosterKnown := rosterKnown
	if options.ProjectID != "" {
		totalsRosterKnown = projectRosterKnown
	}
	report.Totals = totals.result(totalsRosterKnown, empty && options.ProjectID == "" && options.SessionID == "")
	for id, project := range projects {
		report.Projects = append(report.Projects, OpenCodeReconcileProject{
			ID: id, NativeID: project.nativeID, Label: project.label, OpenCodeReconcileScope: project.totals.result(projectRosterKnown, false),
		})
		report.Stored.Projects[id] = project.stored.result(false, false)
	}
	slices.SortFunc(report.Sessions, func(a, b OpenCodeReconcileSession) int {
		return cmp.Or(cmp.Compare(a.NativeID, b.NativeID), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(report.Projects, func(a, b OpenCodeReconcileProject) int {
		return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.NativeID, b.NativeID), cmp.Compare(a.ID, b.ID))
	})
	return report
}
