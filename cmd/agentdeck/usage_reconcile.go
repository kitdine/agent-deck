package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	openCodeClient = string(sourceid.OpenCode)

	reconcileDefaultLimit = 20
	reconcileMaxLimit     = 200
)

var openCodeSlot = ingest.Container{Client: sourceid.OpenCode, Slot: ingest.OpenCodeDatabaseSlot}

var reconcileGroups = []string{"project", "session", "provider", "model", "day"}

// reconcileSourceState says where the result comes from. All but current and
// cached have no result to show.
const (
	reconcileCurrent     = "current"
	reconcileCached      = "cached"
	reconcileAbsent      = "absent"
	reconcileUnsupported = "unsupported"
	reconcileUnavailable = "unavailable"
	reconcileNotScanned  = "not_scanned"
)

const (
	reconcileReasonNoScan   = "no_scan"
	reconcileReasonScan     = usageWarningScanIncomplete
	reconcileReasonPlatform = "unsupported_platform"
)

type reconcileReport struct {
	Source    reconcileSource   `json:"source"`
	GroupBy   string            `json:"group_by"`
	Filters   reconcileFilters  `json:"filters"`
	Timezone  string            `json:"timezone,omitempty"`
	Page      int               `json:"page"`
	Limit     int               `json:"limit"`
	TotalRows int               `json:"total_rows"`
	Coverage  reconcileCoverage `json:"coverage"`
	Rows      []any             `json:"rows"`

	// empty is a database that was read just now and has no session.
	empty bool
	// lastSnapshot is the earliest view that a cached result adds up.
	lastSnapshot *string
}

type reconcileFilters struct {
	Client  string `json:"client"`
	Project string `json:"project,omitempty"`
	Session string `json:"session,omitempty"`
}

type reconcileSource struct {
	State  string  `json:"state"`
	Reason *string `json:"reason"`
	Cached bool    `json:"cached"`
	// AsOf is the time of the last complete history, as in HistoryCoverage.
	AsOf            *string                       `json:"as_of"`
	HistoryCoverage usage.OpenCodeHistoryCoverage `json:"history_coverage"`
	Reconciliation  reconcileScopeStatus          `json:"reconciliation"`
}

type reconcileStatus struct {
	State      string  `json:"state"`
	Reason     *string `json:"reason"`
	AsOf       *string `json:"as_of"`
	SnapshotAs *string `json:"snapshot_as_of"`
}

type reconcileScopeStatus struct {
	reconcileStatus
	PendingCount     *int `json:"pending_count"`
	UnavailableCount *int `json:"unavailable_count"`
}

type reconcileCoverage struct {
	Pending          *int `json:"pending"`
	Unattributed     *int `json:"unattributed"`
	WithoutUsageDate *int `json:"without_usage_date"`
}

// reconcileTokens always names the five columns; an unknown one is null.
type reconcileTokens struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	Reasoning  *int64 `json:"reasoning"`
	CacheRead  *int64 `json:"cache_read"`
	CacheWrite *int64 `json:"cache_write"`
}

func newReconcileTokens(tokens *usage.NativeTokens) *reconcileTokens {
	if tokens == nil {
		return nil
	}
	converted := reconcileTokens(*tokens)
	return &converted
}

var reconcileColumns = [...]string{"Input", "Output", "Reasoning", "Cache read", "Cache write"}

// column returns nil for an unknown value, also in a missing vector.
func (t *reconcileTokens) column(index int) *int64 {
	if t == nil {
		return nil
	}
	return [...]*int64{t.Input, t.Output, t.Reasoning, t.CacheRead, t.CacheWrite}[index]
}

type reconcileAmounts struct {
	Cumulative *reconcileTokens         `json:"cumulative"`
	Attributed *reconcileTokens         `json:"attributed"`
	Difference *reconcileTokens         `json:"difference"`
	Retained   *reconcileTokens         `json:"retained"`
	Comparison usage.OpenCodeComparison `json:"comparison"`
}

func newReconcileAmounts(amounts usage.OpenCodeReconcileAmounts) reconcileAmounts {
	if amounts.Comparison == "" {
		amounts.Comparison = usage.OpenCodeComparisonUnknown
	}
	return reconcileAmounts{Cumulative: newReconcileTokens(amounts.Cumulative), Attributed: newReconcileTokens(amounts.Attributed),
		Difference: newReconcileTokens(amounts.Difference), Retained: newReconcileTokens(amounts.Retained), Comparison: amounts.Comparison}
}

type reconcileSnapshot struct {
	AsOf *string `json:"as_of"`
	reconcileAmounts
}

type reconcileSessionRow struct {
	SessionID       string          `json:"session_id"`
	NativeSessionID string          `json:"native_session_id"`
	ProjectID       *string         `json:"project_id"`
	NativeProjectID *string         `json:"native_project_id"`
	ProjectLabel    *string         `json:"project_label"`
	MemberState     string          `json:"source_member_state"`
	Reconciliation  reconcileStatus `json:"reconciliation"`
	reconcileAmounts
	RetainedAsOf *string            `json:"retained_as_of"`
	Coverage     reconcileCoverage  `json:"coverage"`
	LastSnapshot *reconcileSnapshot `json:"last_snapshot"`
}

type reconcileProjectRow struct {
	ProjectID       string               `json:"project_id"`
	NativeProjectID string               `json:"native_project_id"`
	ProjectLabel    string               `json:"project_label"`
	Reconciliation  reconcileScopeStatus `json:"reconciliation"`
	reconcileAmounts
	RetainedAsOf          *string           `json:"retained_as_of"`
	Coverage              reconcileCoverage `json:"coverage"`
	ComparableSessions    int               `json:"comparable_sessions"`
	NotComparableSessions *int              `json:"not_comparable_sessions"`
	PositiveSessions      int               `json:"positive_sessions"`
	NegativeSessions      int               `json:"negative_sessions"`
	// LastSnapshot has the stored subtotal while there is no current one.
	LastSnapshot *reconcileProjectSnapshot `json:"last_snapshot"`
}

type reconcileProjectSnapshot struct {
	reconcileSnapshot
	RetainedAsOf *string `json:"retained_as_of"`
}

// reconcileDetail is the attributed usage of a provider, a model or a day.
type reconcileDetail struct {
	Attributed   *reconcileTokens         `json:"attributed"`
	LastSnapshot *reconcileDetailSnapshot `json:"last_snapshot,omitempty"`
}

type reconcileDetailSnapshot struct {
	AsOf       *string          `json:"as_of"`
	Attributed *reconcileTokens `json:"attributed"`
}

type reconcileProviderRow struct {
	ProviderID string `json:"provider_id"`
	reconcileDetail
}

type reconcileModelRow struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
	reconcileDetail
}

type reconcileDayRow struct {
	Day string `json:"day"`
	reconcileDetail
}

func newUsageReconcileCommand(opts *commandOptions) *cobra.Command {
	var client, group, project, sessionID string
	var page, limit int
	var noScan bool
	command := &cobra.Command{Use: "reconcile", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		switch {
		case client != openCodeClient:
			return &inputError{err: errors.New("usage reconcile requires --client opencode")}
		case !slices.Contains(reconcileGroups, group):
			return &inputError{err: errors.New("usage reconcile group-by must be project, session, provider, model, or day")}
		case page < 1:
			return &inputError{err: errors.New("usage reconcile --page must be positive")}
		case limit < 1 || limit > reconcileMaxLimit:
			return &inputError{err: fmt.Errorf("usage reconcile --limit must be between 1 and %d", reconcileMaxLimit)}
		}
		report := reconcileReport{GroupBy: group, Filters: reconcileFilters{Client: client, Project: project, Session: sessionID}, Page: page, Limit: limit}
		warnings, err := report.read(command.Context(), opts, noScan)
		if err != nil {
			return err
		}
		if opts.format == "text" {
			for _, warning := range warnings {
				if _, err := fmt.Fprintln(opts.stderr, "Warning: "+warning); err != nil {
					return err
				}
			}
		}
		return writeUsageEnvelope(opts.stdout, opts.format, commandOutputName(command), report, len(warnings) > 0, warnings, opts.quiet,
			usageTextRenderOptions{width: usageTerminalWidth(opts.stdout), color: newUsageTextPrimitives(opts.stdout, opts.noColor).color})
	}}
	command.Flags().StringVar(&client, "client", "", "Client to reconcile; opencode is required")
	command.Flags().StringVar(&group, "group-by", "project", "Rows: project, session, provider, model, or day")
	command.Flags().StringVar(&project, "project", "", "Filter by exact project ID, native or qualified")
	command.Flags().StringVar(&sessionID, "session", "", "Filter by exact session ID, native or qualified")
	command.Flags().IntVar(&page, "page", 1, "Page number, from 1")
	command.Flags().IntVar(&limit, "limit", reconcileDefaultLimit, "Rows per page, 1 to 200")
	command.Flags().BoolVar(&noScan, "no-scan", false, "Use stored results without scanning sources")
	return command
}

// read scans unless it must not, and then answers from the core database only.
// The warnings are the reasons for a partial result. The state of the current
// reconciliation is part of the result, and no reason.
func (r *reconcileReport) read(ctx context.Context, opts *commandOptions, noScan bool) (warnings []string, err error) {
	r.Rows = []any{}
	r.Source.HistoryCoverage.State = reconcileUnavailable
	r.Source.Reconciliation.State = string(usage.LogicalCurrentPending)
	if r.GroupBy == "day" {
		r.Timezone = displayTimezoneName(displayLocation(), commandNow())
	}
	scanFailure := ""
	var scanErr error
	if !noScan {
		if _, err := opts.scanStateRoot(ctx); err != nil {
			return nil, err
		}
		var issues []ingest.SourceIssue
		if _, scanErr = runUsageScanRound(ctx, opts, newUsageProgress(opts.stderr, opts.quiet), &issues); scanErr != nil {
			if ctx.Err() != nil {
				return nil, scanErr
			}
			scanFailure = reconcileReasonScan
		}
		for _, issue := range issues {
			if issue.Category == ingest.OpenCodeIssueCategory {
				scanFailure = reconcileIssueReason(issue.Reason)
			}
		}
	}
	root, err := opts.stateRoot()
	if err != nil {
		return nil, err
	}
	unregistered := store.OpenCodeHistory{ContainerCoverage: store.ContainerCoverage{State: store.ContainerUnregistered}}
	database, err := openUsageReportStore(ctx, opts, true)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if scanErr != nil {
			return nil, scanErr
		}
		return r.settle(unregistered, nil, scanFailure, noScan), nil
	}
	defer database.Close()
	// A query leaves older state as it is. A core from before the history pages
	// never stored any OpenCode usage.
	if version, err := database.SchemaVersion(ctx); err != nil {
		return nil, err
	} else if version < store.LogicalRecordPagesSchemaVersion {
		return r.settle(unregistered, nil, scanFailure, noScan), nil
	}
	stored, slot, err := readReconciliation(ctx, database, root, usage.OpenCodeReconcileOptions{
		ProjectID: r.Filters.Project, SessionID: r.Filters.Session, Location: displayLocation()})
	if errors.Is(err, usage.ErrOpenCodeReconcileAmbiguousID) {
		return nil, &inputError{err: err}
	}
	if err != nil {
		return nil, opts.olderStateError(err)
	}
	return r.settle(slot, &stored, scanFailure, noScan), nil
}

// readReconciliation reads the rows between two equal views of the slot, so
// that both describe the same published state. A scan by another process can
// move it; the last attempt then stands.
func readReconciliation(ctx context.Context, database *store.Store, root string, options usage.OpenCodeReconcileOptions) (report usage.OpenCodeReconcileReport, slot store.OpenCodeHistory, err error) {
	history := func() (slot store.OpenCodeHistory, err error) {
		// The reader has a budget of its own, which a busy machine can exceed.
		for range 5 {
			if slot, err = store.ReadOpenCodeHistory(ctx, root, openCodeSlot); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return slot, err
			}
		}
		return slot, err
	}
	before, err := history()
	if err != nil {
		return report, slot, err
	}
	for range 5 {
		if report, err = readReconcileRows(ctx, database, options); err != nil {
			return report, slot, err
		}
		if slot, err = history(); err != nil || slot == before {
			return report, slot, err
		}
		before = slot
	}
	return report, slot, nil
}

func readReconcileRows(ctx context.Context, database *store.Store, options usage.OpenCodeReconcileOptions) (usage.OpenCodeReconcileReport, error) {
	tx, err := database.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return usage.OpenCodeReconcileReport{}, err
	}
	defer tx.Rollback()
	return usage.ReadOpenCodeReconciliation(ctx, tx, openCodeSlot, options)
}

// settle fills the report. Only a database that this command could check has
// current values. What it last had is the cached snapshot of each row.
func (r *reconcileReport) settle(slot store.OpenCodeHistory, stored *usage.OpenCodeReconcileReport, scanFailure string, noScan bool) (warnings []string) {
	source := &r.Source
	source.HistoryCoverage = usage.OpenCodeHistoryCoverage{State: reconcileUnavailable, AsOf: reconcileTime(slot.HistoryObservedAt)}
	switch slot.History {
	case store.OpenCodeHistoryComplete:
		source.HistoryCoverage.State = "complete"
	case store.OpenCodeHistoryPartial:
		source.HistoryCoverage.State = "partial"
	}
	source.AsOf = source.HistoryCoverage.AsOf

	readable := slot.State == store.ContainerCovered || slot.History == store.OpenCodeHistoryPartial
	known := slot.State != store.ContainerUnregistered
	hasResult := known && (readable || slot.HistoryObservedAt != "" || slot.ObservedAt != "" || stored != nil && len(stored.Sessions) > 0)
	reason := scanFailure
	if reason == "" && !readable {
		reason = string(slot.Failure)
		if reason == "" && known {
			// Registered without a proven round, as after a restore.
			reason = reconcileReasonScan
		}
	}
	switch {
	case !hasResult && noScan:
		source.State, reason = reconcileNotScanned, reconcileReasonNoScan
	case !hasResult && reason == ingest.ErrOpenCodeUnsupportedSchema.Error():
		source.State = reconcileUnsupported
	case !hasResult && (reason == "" || reason == string(store.ContainerMissing)):
		source.State = reconcileAbsent
		if runtime.GOOS != "darwin" {
			source.State, reason = reconcileUnavailable, reconcileReasonPlatform
		}
	case !hasResult:
		source.State = reconcileUnavailable
	case noScan && reason == "":
		source.State, reason = reconcileCached, reconcileReasonNoScan
	case reason != "" || !readable:
		source.State = reconcileCached
	default:
		source.State = reconcileCurrent
	}
	source.Cached = source.State == reconcileCached
	source.Reason = optionalText(reason)

	if hasResult && stored != nil {
		r.empty = source.State == reconcileCurrent && stored.RosterKnown && stored.CurrentEmpty
		r.fill(*stored, source.State == reconcileCurrent, reason)
	} else {
		source.Reconciliation.State = string(usage.LogicalCurrentUnavailable)
		if source.State == reconcileNotScanned || source.State == reconcileAbsent {
			source.Reconciliation.State = string(usage.LogicalCurrentPending)
		}
		source.Reconciliation.Reason = source.Reason
	}
	if scanFailure != "" {
		warnings = append(warnings, usageWarningScanIncomplete)
	}
	if hasResult && source.HistoryCoverage.State != "complete" {
		warnings = append(warnings, "source_coverage_partial")
	}
	return warnings
}

func (r *reconcileReport) fill(stored usage.OpenCodeReconcileReport, current bool, reason string) {
	withdrawn := usage.OpenCodeReconcileScope{Status: usage.LogicalCurrentUnavailable, Reason: reason}
	totals := stored.Totals
	if !current {
		totals, r.lastSnapshot = withdrawn, reconcileTime(stored.Stored.ObservedAt)
		stored.Providers, stored.Models, stored.Days = stored.Stored.Providers, stored.Stored.Models, stored.Stored.Days
	}
	detail := func(stored usage.OpenCodeReconcileDetail) reconcileDetail {
		attributed := newReconcileTokens(&stored.Attributed)
		if current {
			return reconcileDetail{Attributed: attributed}
		}
		return reconcileDetail{LastSnapshot: &reconcileDetailSnapshot{AsOf: reconcileTime(stored.VerifiedAt), Attributed: attributed}}
	}
	r.Source.Reconciliation = newReconcileScopeStatus(totals)
	r.Coverage = newReconcileCoverage(totals.Coverage)
	var rows []any
	switch r.GroupBy {
	case "project":
		for _, project := range stored.Projects {
			var last *reconcileProjectSnapshot
			if !current {
				if scope := stored.Stored.Projects[project.ID]; scope.Attributed != nil || scope.Retained != nil {
					last = &reconcileProjectSnapshot{RetainedAsOf: reconcileTime(scope.RetainedAt), reconcileSnapshot: reconcileSnapshot{
						AsOf: reconcileTime(scope.VerifiedAt), reconcileAmounts: newReconcileAmounts(scope.OpenCodeReconcileAmounts)}}
				}
				project.OpenCodeReconcileScope = withdrawn
			}
			rows = append(rows, reconcileProjectRow{LastSnapshot: last, ProjectID: project.ID, NativeProjectID: project.NativeID, ProjectLabel: project.Label,
				Reconciliation: newReconcileScopeStatus(project.OpenCodeReconcileScope), reconcileAmounts: newReconcileAmounts(project.OpenCodeReconcileAmounts),
				RetainedAsOf: reconcileTime(project.RetainedAt), Coverage: newReconcileCoverage(project.Coverage),
				ComparableSessions: project.ComparableSessions, NotComparableSessions: project.NotComparableSessions,
				PositiveSessions: project.PositiveSessions, NegativeSessions: project.NegativeSessions})
		}
	case "session":
		for _, session := range stored.Sessions {
			if !current {
				withdrawCurrent(&session, reason)
			}
			row := reconcileSessionRow{SessionID: session.ID, NativeSessionID: session.NativeID, ProjectID: optionalText(session.ProjectID),
				NativeProjectID: optionalText(session.NativeProjectID), ProjectLabel: optionalText(session.ProjectLabel), MemberState: session.MemberState,
				Reconciliation: reconcileStatus{State: string(session.Status), Reason: optionalText(session.Reason),
					AsOf: reconcileTime(session.VerifiedAt), SnapshotAs: reconcileTime(session.ObservedAt)},
				reconcileAmounts: newReconcileAmounts(session.OpenCodeReconcileAmounts), RetainedAsOf: reconcileTime(session.RetainedAt),
				Coverage: newReconcileCoverage(session.Coverage)}
			if last := session.LastSnapshot; last != nil {
				row.LastSnapshot = &reconcileSnapshot{AsOf: reconcileTime(last.ObservedAt), reconcileAmounts: newReconcileAmounts(last.OpenCodeReconcileAmounts)}
			}
			rows = append(rows, row)
		}
	case "provider":
		for _, provider := range stored.Providers {
			rows = append(rows, reconcileProviderRow{ProviderID: provider.ProviderID, reconcileDetail: detail(provider)})
		}
	case "model":
		for _, model := range stored.Models {
			rows = append(rows, reconcileModelRow{ProviderID: model.ProviderID, ModelID: model.ModelID, reconcileDetail: detail(model)})
		}
	case "day":
		for _, day := range stored.Days {
			rows = append(rows, reconcileDayRow{Day: day.Day, reconcileDetail: detail(day)})
		}
	}
	r.TotalRows = len(rows)
	// The page may be any positive number, so it is compared before it is
	// multiplied.
	if start := r.Page - 1; start <= len(rows)/r.Limit {
		start *= r.Limit
		r.Rows = append(r.Rows, rows[start:min(len(rows), start+r.Limit)]...)
	}
}

// withdrawCurrent turns the committed projection of a session into its
// snapshot. A session that was confirmed absent stays so, with what it
// retained. Without a scan, one that had no current value keeps the cause.
func withdrawCurrent(session *usage.OpenCodeReconcileSession, reason string) {
	if session.Status == usage.LogicalCurrentAbsent {
		return
	}
	ready := session.Status == usage.LogicalCurrentReady
	if ready {
		session.LastSnapshot = &usage.OpenCodeReconcileSnapshot{OpenCodeReconcileAmounts: session.OpenCodeReconcileAmounts, ObservedAt: session.ObservedAt}
	}
	if ready || reason != reconcileReasonNoScan {
		session.Status, session.Reason = usage.LogicalCurrentUnavailable, reason
	}
	session.OpenCodeReconcileAmounts, session.MemberState = usage.OpenCodeReconcileAmounts{}, "unknown"
	session.ObservedAt, session.VerifiedAt, session.RetainedAt, session.Coverage = "", "", "", nil
}

func newReconcileScopeStatus(scope usage.OpenCodeReconcileScope) reconcileScopeStatus {
	return reconcileScopeStatus{reconcileStatus: reconcileStatus{State: string(scope.Status), Reason: optionalText(scope.Reason), AsOf: reconcileTime(scope.VerifiedAt)},
		PendingCount: scope.PendingCount, UnavailableCount: scope.UnavailableCount}
}

func newReconcileCoverage(coverage *usage.OpenCodeReconcileCoverage) reconcileCoverage {
	if coverage == nil {
		return reconcileCoverage{}
	}
	return reconcileCoverage{Pending: &coverage.Pending, Unattributed: &coverage.Unattributed, WithoutUsageDate: &coverage.WithoutUsageDate}
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// reconcileTime is a UTC time, or null for one that is not known.
func reconcileTime(value string) *string {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil
	}
	text := at.UTC().Format(time.RFC3339Nano)
	return &text
}

// reconcileText prints a report. Its separators are ASCII without color, as
// for a pipe. State never depends on color.
type reconcileText struct {
	out        strings.Builder
	primitives usageTextPrimitives
	dash, dot  string
}

func renderUsageReconcile(w io.Writer, report reconcileReport, options usageTextRenderOptions) error {
	if options.width <= 0 {
		options.width = statsDefaultWidth
	}
	t := &reconcileText{primitives: usageTextPrimitives{width: options.width, color: options.color}, dash: " - ", dot: " | "}
	if options.color {
		t.dash, t.dot = " — ", " · "
	}
	t.report(report)
	_, err := io.WriteString(w, t.out.String())
	return err
}

// line wraps at the width between words. A longer word, such as an ID, stays
// in one piece for the terminal to wrap.
func (t *reconcileText) line(text, color string) {
	width := t.primitives.width
	for _, line := range reconcileWrap(text, width) {
		t.out.WriteString(t.primitives.style(line, color))
		t.out.WriteByte('\n')
	}
}

func reconcileWrap(text string, width int) []string {
	if statsVisibleWidth(text) <= width {
		return []string{text}
	}
	indent := text[:len(text)-len(strings.TrimLeft(text, " "))]
	var lines []string
	current := ""
	for _, word := range strings.Fields(text) {
		if current != "" && statsVisibleWidth(indent+current+" "+word) > width {
			lines, current = append(lines, indent+current), ""
		}
		if current != "" {
			current += " "
		}
		current += word
	}
	return append(lines, indent+current)
}

func reconcileCell(value string) string {
	return strings.TrimSpace(output.SanitizeTerminalCell(value))
}

func reconcileCount(value *int64, signed bool) string {
	switch {
	case value == nil:
		return "n/a"
	case signed && *value > 0:
		return "+" + strconv.FormatInt(*value, 10)
	}
	return strconv.FormatInt(*value, 10)
}

func reconcileInt(value *int) string {
	if value == nil {
		return "n/a"
	}
	return strconv.Itoa(*value)
}

func reconcileDisplayTime(value *string) string {
	if value == nil {
		return "n/a"
	}
	return renderDisplayTimeWithZone(*value)
}

func (t *reconcileText) report(r reconcileReport) {
	t.line("OpenCode usage"+t.dash+"All history"+t.dash+statsTitle(r.GroupBy), usageColorBrand)
	source := r.Source
	switch source.State {
	case reconcileAbsent:
		t.line("OpenCode database not found.", "")
		return
	case reconcileUnsupported:
		t.line("OpenCode database format is not supported.", usageColorWarning)
		return
	case reconcileUnavailable:
		t.line("OpenCode usage unavailable.", usageColorWarning)
		return
	case reconcileNotScanned:
		t.line("No cached OpenCode usage. Run without --no-scan.", "")
		return
	}
	history := "History coverage: " + source.HistoryCoverage.State
	if source.HistoryCoverage.AsOf != nil {
		history += t.dot + reconcileDisplayTime(source.HistoryCoverage.AsOf)
	}
	color := usageColorWarning
	if source.HistoryCoverage.State == "complete" {
		color = ""
	}
	t.line(history, color)
	reason := ""
	if source.Reason != nil {
		reason = *source.Reason
	}
	if source.Cached {
		color := usageColorWarning
		if reason == reconcileReasonNoScan {
			color = ""
		}
		t.line("Stored results"+t.dot+reconcileSourceReason(reason), color)
	}
	t.scopeStatus(source.Reconciliation, "")
	if r.GroupBy != "project" && r.GroupBy != "session" {
		t.line("Attributed only", "")
	}
	if r.empty {
		t.line("No OpenCode usage in this database.", "")
	}
	switch {
	case len(r.Rows) != 0:
		t.rows(r)
	case !r.empty || r.TotalRows != 0:
		t.line("No matching rows on this page.", "")
	}
	if r.GroupBy == "day" {
		t.line("Days use "+r.Timezone, "")
	}
	t.line(reconcileCoverageText(r.Coverage), "")
	t.line(fmt.Sprintf("Page %d%s%s", r.Page, t.dot, countResult(r.TotalRows)), "")
}

func countResult(count int) string {
	if count == 1 {
		return "1 result"
	}
	return strconv.Itoa(count) + " results"
}

func reconcileCoverageText(c reconcileCoverage) string {
	return fmt.Sprintf("Coverage: %s pending, %s unattributed, %s without a usage date", reconcileInt(c.Pending), reconcileInt(c.Unattributed), reconcileInt(c.WithoutUsageDate))
}

// reconcileIssueReason names a failed read as the store names it, so that the
// reason does not depend on whether this command scanned.
func reconcileIssueReason(reason string) string {
	switch reason {
	case ingest.ErrOpenCodeUnsupportedSchema.Error():
		return reason
	case "source_disappeared":
		return string(store.ContainerMissing)
	}
	return string(store.ContainerUnreadable)
}

func reconcileSourceReason(reason string) string {
	switch reason {
	case reconcileReasonNoScan:
		return "Sources were not scanned (--no-scan)."
	case string(store.ContainerMissing):
		return "OpenCode database not found."
	case ingest.ErrOpenCodeUnsupportedSchema.Error():
		return "OpenCode database format is not supported."
	case reconcileReasonScan:
		return "The scan did not complete."
	}
	return "OpenCode database could not be read."
}

// reconcileReasonText explains a reconciliation that has no current value.
func reconcileReasonText(state string, reason *string) string {
	code := ""
	if reason != nil {
		code = *reason
	}
	switch {
	case code == usage.CurrentViewLimit:
		return "Current reconciliation unavailable: session exceeds the read budget."
	case code == usage.CurrentViewTimeout:
		return "Current reconciliation timed out; retry scheduled."
	case state == string(usage.LogicalCurrentUnavailable):
		return "Current reconciliation unavailable: " + reconcileSourceReason(code)
	}
	return "Current reconciliation pending."
}

// scopeStatus is the line of a scope, which counts its sessions if it knows
// them. name goes before the text of a project.
func (t *reconcileText) scopeStatus(status reconcileScopeStatus, name string) {
	if name != "" {
		name += t.dot
	}
	if status.State == string(usage.LogicalCurrentReady) {
		if status.AsOf != nil {
			t.line(name+"Current reconciliation"+t.dot+"Checked: "+reconcileDisplayTime(status.AsOf), "")
		} else {
			t.line(name+"Current reconciliation: no current session", "")
		}
		return
	}
	var counts []string
	if count := status.UnavailableCount; count != nil && *count > 0 {
		counts = append(counts, strconv.Itoa(*count)+" unavailable")
	}
	if count := status.PendingCount; count != nil && *count > 0 {
		counts = append(counts, strconv.Itoa(*count)+" pending")
	}
	if len(counts) != 0 {
		t.line(name+"Current reconciliation: "+strings.Join(counts, t.dot), usageColorWarning)
		return
	}
	t.line(name+reconcileReasonText(status.State, status.Reason), usageColorWarning)
}

func (t *reconcileText) rows(r reconcileReport) {
	var names []string
	var details []*reconcileTokens
	var cached bool
	add := func(name string, detail reconcileDetail) {
		tokens := detail.Attributed
		if last := detail.LastSnapshot; last != nil {
			name, tokens, cached = "Cached "+name, last.Attributed, true
		}
		names, details = append(names, name), append(details, tokens)
	}
	for _, row := range r.Rows {
		switch row := row.(type) {
		case reconcileProjectRow:
			t.out.WriteByte('\n')
			t.project(row)
		case reconcileSessionRow:
			t.out.WriteByte('\n')
			t.session(row)
		case reconcileProviderRow:
			add(reconcileCell(row.ProviderID), row.reconcileDetail)
		case reconcileModelRow:
			add(usage.QualifiedOpenCodeModel(row.ProviderID, row.ModelID), row.reconcileDetail)
		case reconcileDayRow:
			add(row.Day, row.reconcileDetail)
		}
	}
	if len(names) != 0 {
		if cached {
			t.line("Current attributed: n/a", "")
			t.lastSnapshot(r.lastSnapshot)
		}
		t.details(names, details)
		return
	}
	t.out.WriteByte('\n')
	t.line("Difference = database total - attributed.", "")
}

func (t *reconcileText) lastSnapshot(asOf *string) {
	t.line("Last complete reconciliation"+t.dot+reconcileDisplayTime(asOf), "")
}

// details prints one line per row with aligned columns if every row fits.
func (t *reconcileText) details(names []string, details []*reconcileTokens) {
	nameWidth, widths, total := 0, [len(reconcileColumns)]int{}, 0
	for i, name := range names {
		nameWidth = max(nameWidth, statsVisibleWidth(name))
		for column := range widths {
			widths[column] = max(widths[column], len(reconcileCount(details[i].column(column), false)))
		}
	}
	total = nameWidth
	for column, label := range reconcileColumns {
		total += 2 + len(label) + 1 + widths[column]
	}
	stacked := t.primitives.width < 80 || total > t.primitives.width
	for i, name := range names {
		if stacked {
			t.line(name, "")
			for column, label := range reconcileColumns {
				t.line("  "+label+" "+reconcileCount(details[i].column(column), false), "")
			}
			continue
		}
		var line strings.Builder
		line.WriteString(statsPad(name, nameWidth))
		for column, label := range reconcileColumns {
			line.WriteString("  " + label + " " + statsPad(reconcileCount(details[i].column(column), false), widths[column]))
		}
		t.out.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
}

func (t *reconcileText) project(row reconcileProjectRow) {
	name, id := reconcileCell(row.ProjectLabel), reconcileCell(row.NativeProjectID)
	ready := row.Reconciliation.State == string(usage.LogicalCurrentReady)
	if ready {
		t.line(name+" ("+id+")", usageColorSession)
		t.table(row.reconcileAmounts)
	} else {
		t.scopeStatus(row.Reconciliation, name)
		t.line("Project ID: "+id, "")
		if row.Cumulative != nil {
			t.inline("", row.reconcileAmounts, false)
		} else if row.LastSnapshot != nil {
			t.inline("Current ", row.reconcileAmounts, false)
		}
	}
	t.line("Comparison: "+string(row.Comparison), "")
	if row.NotComparableSessions == nil || *row.NotComparableSessions > 0 {
		t.line(fmt.Sprintf("Coverage: partial%s%d comparable, %s not comparable", t.dot, row.ComparableSessions, reconcileInt(row.NotComparableSessions)), usageColorWarning)
	}
	if row.Reconciliation.AsOf != nil {
		t.line("Comparable sessions checked through: "+reconcileDisplayTime(row.Reconciliation.AsOf), "")
	}
	t.retained(row.Retained, row.RetainedAsOf)
	t.line(reconcileCoverageText(row.Coverage), "")
	if last := row.LastSnapshot; last != nil {
		t.lastSnapshot(last.AsOf)
		t.inline("Cached ", last.reconcileAmounts, true)
		if last.RetainedAsOf != nil {
			t.line("Cached retained as of: "+reconcileDisplayTime(last.RetainedAsOf), "")
		}
	}
}

func (t *reconcileText) session(row reconcileSessionRow) {
	name := reconcileCell(row.NativeSessionID)
	project := ""
	if row.NativeProjectID != nil {
		label := ""
		if row.ProjectLabel != nil {
			label = reconcileCell(*row.ProjectLabel) + t.dot
		}
		project = " (" + label + reconcileCell(*row.NativeProjectID) + ")"
	}
	switch row.Reconciliation.State {
	case string(usage.LogicalCurrentReady):
		t.line(name+project, usageColorSession)
		t.table(row.reconcileAmounts)
		t.line("Comparison: "+string(row.Comparison), "")
		t.line("Checked: "+reconcileDisplayTime(row.Reconciliation.AsOf), "")
		t.retained(row.Retained, nil)
		t.line(reconcileCoverageText(row.Coverage), "")
	case string(usage.LogicalCurrentAbsent):
		t.line(name+project+t.dot+"Source row not present", usageColorWarning)
		t.inline("Current ", row.reconcileAmounts, false)
		t.retained(row.Retained, row.RetainedAsOf)
	default:
		t.line(name+t.dot+reconcileReasonText(row.Reconciliation.State, row.Reconciliation.Reason), usageColorWarning)
		if project != "" {
			t.line(strings.TrimSpace(project), "")
		}
		t.inline("Current ", row.reconcileAmounts, true)
	}
	if last := row.LastSnapshot; last != nil {
		t.lastSnapshot(last.AsOf)
		t.inline("Cached ", last.reconcileAmounts, true)
	}
}

func (t *reconcileText) retained(tokens *reconcileTokens, asOf *string) {
	if tokens == nil {
		t.line("Retained usage (separate): n/a", "")
		return
	}
	parts := make([]string, len(reconcileColumns))
	for column, label := range reconcileColumns {
		parts[column] = label + " " + reconcileCount(tokens.column(column), false)
	}
	t.line("Retained usage (separate): "+strings.Join(parts, "; "), "")
	if asOf != nil {
		t.line("Retained as of: "+reconcileDisplayTime(asOf), "")
	}
}

// inline prints each token column on its own line. prefix tells the current
// values from the cached ones, which never share a line.
func (t *reconcileText) inline(prefix string, amounts reconcileAmounts, retained bool) {
	for column, label := range reconcileColumns {
		if prefix != "" {
			label = strings.ToLower(label)
		}
		text := prefix + label + ": database total " + reconcileCount(amounts.Cumulative.column(column), false) +
			t.dot + "attributed " + reconcileCount(amounts.Attributed.column(column), false) +
			t.dot + "difference " + reconcileCount(amounts.Difference.column(column), true)
		if retained {
			text += t.dot + "retained " + reconcileCount(amounts.Retained.column(column), false)
		}
		t.line(text, "")
	}
}

func (t *reconcileText) table(amounts reconcileAmounts) {
	headers := [...]string{"Database total", "Attributed", "Difference"}
	widths := [...]int{14, 13, 14}
	var cells [len(reconcileColumns)][len(headers)]string
	for column := range reconcileColumns {
		cells[column] = [...]string{reconcileCount(amounts.Cumulative.column(column), false), reconcileCount(amounts.Attributed.column(column), false),
			reconcileCount(amounts.Difference.column(column), true)}
		for i, cell := range cells[column] {
			widths[i] = max(widths[i], len(cell)+2)
		}
	}
	const labelWidth = 20
	if t.primitives.width < 80 || labelWidth+widths[0]+widths[1]+widths[2] > t.primitives.width {
		for column, label := range reconcileColumns {
			t.line(label, "")
			for i, header := range headers {
				t.line("  "+header+" "+cells[column][i], "")
			}
		}
		return
	}
	row := func(label string, values [len(headers)]string) {
		t.out.WriteString(statsPad(label, labelWidth))
		for i, value := range values {
			t.out.WriteString(statsPadLeft(value, widths[i]))
		}
		t.out.WriteByte('\n')
	}
	row("Token column", headers)
	for column, label := range reconcileColumns {
		row(label, cells[column])
	}
}
