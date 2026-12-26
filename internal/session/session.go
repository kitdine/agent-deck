// Package session indexes only explicitly approved visible conversation text.
package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	ParserVersion                  = 6
	CodexTreeParserVersion         = 7
	CodeSessionNotFound            = "session_not_found"
	replaceDocumentsSourcePath     = "agentdeck://replace-documents"
	replaceDocumentsSourceIdentity = "synthetic:replace-documents"
)

// sourceParserVersion is the session revision the format registry holds for
// the client's default format: CodexTreeParserVersion for Codex rollouts and
// ParserVersion otherwise.
func sourceParserVersion(client string) int64 {
	return int64(ingest.ClientRevision(client, ingest.DomainSession).Current)
}

const MaxPageLimit = 1000

var beginSessionTx = func(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, nil)
}

// beforeSharedSessionReduction is a deterministic test barrier for the point
// at which shared input begins domain reduction, before publication starts.
var beforeSharedSessionReduction = func() {}

type Document struct {
	Client    string `json:"client"`
	SessionID string `json:"session_id"`
	EventAt   string `json:"event_at"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
}
type Metadata struct {
	recognition ingest.Recognition
	Client      string `json:"client"`
	SessionID   string `json:"session_id"`
	Project     string `json:"project"`
	SourcePath  string `json:"source_path"`
	Model       string `json:"model"`
	FirstAt     string `json:"first_at"`
	LastAt      string `json:"last_at"`
	// Title is shown on this machine only: it is never encoded with the rest.
	Title string `json:"-"`
	// ProjectID and ProjectLabel are set by ResolveProjects.
	ProjectID       string `json:"-"`
	ProjectLabel    string `json:"-"`
	projectPriority int
	facts           RecordFacts
	projectRoot     string
	parentID        string
	customTitle     string
	aiTitle         string
	codexTreeOwner  string
}
type Result struct {
	Metadata
	Documents       []Document        `json:"documents"`
	Activity        []activity.Detail `json:"activity,omitempty"`
	ActivitySummary *ActivitySummary  `json:"activity_summary,omitempty"`
	Signals         *WorkSignals      `json:"signals,omitempty"`
}

type WorkSignals struct {
	CostBasis        string `json:"cost_basis"`
	Kind             string `json:"kind,omitempty"`
	ToolCalls        int64  `json:"tool_calls"`
	FilesTouched     *int   `json:"files_touched"`
	FirstEditSeconds *int   `json:"first_edit_seconds"`
}
type Pagination struct {
	Page     int  `json:"page"`
	Limit    int  `json:"limit"`
	Total    int  `json:"total"`
	Shown    int  `json:"shown"`
	HasMore  bool `json:"has_more"`
	NextPage int  `json:"next_page,omitempty"`
}
type ActivitySummary struct {
	Total             int         `json:"total"`
	Completed         int         `json:"completed"`
	Failed            int         `json:"failed"`
	Incomplete        int         `json:"incomplete"`
	TotalDurationMS   int64       `json:"total_duration_ms"`
	AverageDurationMS *int64      `json:"average_duration_ms,omitempty"`
	ByTool            []ToolCount `json:"by_tool"`
}
type ToolCount struct {
	Tool  string `json:"tool"`
	Count int    `json:"count"`
}

func Paginate[T any](values []T, page, limit int, all bool) ([]T, Pagination, error) {
	if page < 1 || limit < 1 || limit > MaxPageLimit {
		return nil, Pagination{}, fmt.Errorf("page must be positive and limit must be between 1 and %d", MaxPageLimit)
	}
	p := Pagination{Page: page, Limit: limit, Total: len(values)}
	if all {
		p.Page, p.Limit, p.Shown = 1, len(values), len(values)
		return values, p, nil
	}
	// Check the quotient first: page may be a user-supplied max-int value.
	if page-1 > len(values)/limit {
		return []T{}, p, nil
	}
	start := (page - 1) * limit
	end := start + limit
	if end > len(values) {
		end = len(values)
	}
	p.Shown, p.HasMore = end-start, end < len(values)
	if p.HasMore {
		p.NextPage = page + 1
	}
	return values[start:end], p, nil
}

func SummarizeActivity(values []activity.Detail) *ActivitySummary {
	s := &ActivitySummary{Total: len(values), ByTool: []ToolCount{}}
	tools := map[string]int{}
	known := int64(0)
	knownCount := int64(0)
	for _, v := range values {
		tools[v.Tool]++
		switch v.Status {
		case "completed":
			s.Completed++
		case "failed":
			s.Failed++
		default:
			s.Incomplete++
		}
		if v.DurationMS != nil {
			known += *v.DurationMS
			knownCount++
		}
	}
	s.TotalDurationMS = known
	if knownCount > 0 {
		average := known / knownCount
		s.AverageDurationMS = &average
	}
	for tool, count := range tools {
		s.ByTool = append(s.ByTool, ToolCount{tool, count})
	}
	sort.Slice(s.ByTool, func(i, j int) bool { return s.ByTool[i].Tool < s.ByTool[j].Tool })
	return s
}

// ActivitySummaryFromSourceSummary converts the bounded source-reader summary
// into the stable session-show JSON contract.
func ActivitySummaryFromSourceSummary(value activity.Summary) *ActivitySummary {
	summary := &ActivitySummary{
		Total:             value.Total,
		Completed:         value.Completed,
		Failed:            value.Failed,
		Incomplete:        value.Incomplete,
		TotalDurationMS:   value.TotalDurationMS,
		AverageDurationMS: value.AverageDurationMS,
		ByTool:            make([]ToolCount, 0, len(value.ByTool)),
	}
	for tool, count := range value.ByTool {
		summary.ByTool = append(summary.ByTool, ToolCount{Tool: tool, Count: count})
	}
	sort.Slice(summary.ByTool, func(i, j int) bool { return summary.ByTool[i].Tool < summary.ByTool[j].Tool })
	return summary
}

type ScanResult struct {
	Sources   int `json:"sources"`
	Documents int `json:"documents"`
	Skipped   int `json:"skipped"`
	Removed   int `json:"removed"`
}

// ScanProgress reports aggregate scan progress without source identifiers or content.
type ScanProgress struct {
	Processed int
	Total     int
	Documents int
	Skipped   int
}

// ScanProgressReporter receives synchronous scan lifecycle and aggregate progress updates.
type ScanProgressReporter interface {
	Start()
	Update(ScanProgress)
	Stop()
}

// ScanOptions configures optional observers for a session scan.
type ScanOptions struct {
	Progress            ScanProgressReporter
	PreparedSources     []ingest.Source
	Coordinator         *ingest.Coordinator
	CoverageInventoryID string
	// UnreadablePaths carries observations from the whole inventory when
	// PreparedSources is only one batch.
	UnreadablePaths map[string]bool
	// Batch retains the global source set; a priority batch cannot delete history.
	Batch bool
	// RereadRound optionally shares the document deletion plan across batches.
	RereadRound *RereadRound
	// ReduceWorkers overrides ingest.ReduceWorkers when positive.
	ReduceWorkers int
	Failures      *ingest.FailureCache
	// ProofRound is shared by all authorized writers under the scan lock.
	// In dual mode Failures must be the exact SessionFailures instance
	// supplied to the round. A snapshot or replacement cache cannot revoke
	// a loan being committed against the original instance.
	ProofRound *store.AntigravityProofRound
	// Metrics counts the reads the session domain opens itself and its
	// coverage batches. Coordinator counts the streams it shares, so both
	// may use the same value.
	Metrics *ingest.Metrics
	// Replays are the session-domain replay requests the round captured,
	// by stored source path. Such a file source is read again from its start,
	// and the requests are completed in the transaction that publishes that
	// read with its coverage. A request of another path, such as the old
	// path of a source archived meanwhile, stays pending: it neither forces
	// a read nor makes coverage incomplete.
	Replays map[string][]ingest.ReplayCapture
	// Registry resolves replay dependencies. It must be the registry that
	// scheduled Replays; nil is the default registry.
	Registry *ingest.Registry
}

// replayPending reports a captured request that still needs a full read.
func replayPending(captures []ingest.ReplayCapture) bool {
	for _, capture := range captures {
		if capture.Pending() {
			return true
		}
	}
	return false
}

// A session-only round has no peer and need not carry a failure cache.
func (o ScanOptions) missingFailureCache() bool {
	return o.Failures == nil && o.ProofRound.Store(ingest.AntigravityProofUsage) != nil
}

// ApprovedDocument is the privacy boundary: only text already classified by a
// client-specific allowlist as a visible user prompt or final assistant reply
// can enter sessions.sqlite3.
func ApprovedDocument(client, sessionID, kind, text string) (Document, error) {
	if client != "codex" && client != "claude" && client != ingest.Antigravity {
		return Document{}, errors.New("unsupported client")
	}
	if sessionID == "" || strings.TrimSpace(text) == "" {
		return Document{}, errors.New("session id and text are required")
	}
	if kind != "user_prompt" && kind != "assistant_final" {
		return Document{}, fmt.Errorf("prohibited session content kind %q", kind)
	}
	return Document{Client: client, SessionID: sessionID, Kind: kind, Text: strings.TrimSpace(text)}, nil
}

// Scan reads only known JSONL shapes. Unknown records and content types are
// deliberately ignored, so a client format change fails closed.
func Scan(ctx context.Context, db *sql.DB, home string) (ScanResult, error) {
	return ScanWithOptions(ctx, db, home, ScanOptions{})
}

// ScanWithOptions reads known session sources with optional aggregate progress reporting.
func ScanWithOptions(ctx context.Context, db *sql.DB, home string, options ScanOptions) (ScanResult, error) {
	if options.Progress != nil {
		options.Progress.Start()
		defer options.Progress.Stop()
	}
	if options.missingFailureCache() {
		return ScanResult{}, store.ErrAntigravityProofUnavailable
	}
	paths, err := sessionSourcesWithUnreadablePaths(home, options.PreparedSources, options.UnreadablePaths)
	if err != nil {
		return ScanResult{}, err
	}
	if options.PreparedSources != nil && options.CoverageInventoryID != "" {
		for i := range paths {
			paths[i].bounded = true
		}
	}
	replays := false
	for i := range paths {
		paths[i].metrics = options.Metrics
		// Native sources keep their own read plan; their requests wait.
		paths[i].replay = paths[i].native == nil && replayPending(options.Replays[paths[i].path])
		replays = replays || paths[i].replay
	}
	unchanged := false
	if !replays {
		// A pending replay is never acknowledged by the unchanged set.
		unchanged, err = unchangedSourceSet(ctx, db, paths, !options.Batch)
		if err != nil && !ingest.IsSourceReadError(err) {
			return ScanResult{}, err
		}
	}
	if unchanged {
		err = commitUnchangedCoverage(ctx, db, paths, options.CoverageInventoryID, options.ProofRound, options.RereadRound.writerPlan(db), options.Metrics)
		if err != nil {
			if !errors.Is(err, errUnchangedSetChanged) && !ingest.IsSourceReadError(err) {
				return ScanResult{}, err
			}
			if canceled := ctx.Err(); canceled != nil {
				return ScanResult{}, canceled
			}
			// A source may change during the second validation, after the
			// unchanged set has been rechecked. The per-source scan records
			// that failure and still confirms the other checkpoints.
			unchanged = false
		}
	}
	if unchanged {
		for _, src := range paths {
			// The set proof observed every source again in this scan, and any
			// coverage it confirms has committed.
			options.Failures.ClearConfirmed(src.observed())
			if options.Coordinator != nil {
				// Release this consumer even if its read was already sealed.
				options.Coordinator.Discard(src.path, ingest.ConsumerSession)
			}
		}
		if options.Progress != nil {
			options.Progress.Update(ScanProgress{Processed: len(paths), Total: len(paths), Skipped: len(paths)})
		}
		return ScanResult{Skipped: len(paths)}, nil
	}
	return scanMode(ctx, db, paths, options.Progress,
		func(paths []source, each func(bool, int)) error {
			return scanSources(ctx, db, paths, options, each, home)
		},
		func(seen map[string]bool) error {
			if options.Batch {
				return nil
			}
			return removeMissingWithRound(ctx, db, home, seen, options.ProofRound, options.Failures)
		},
		true, !options.Batch,
	)
}

func scan(
	ctx context.Context,
	executor sessionExecutor,
	paths []source,
	progress ScanProgressReporter,
	scanOne func(source) (bool, int, error),
	removeMissing func(map[string]bool) error,
) (ScanResult, error) {
	return scanMode(ctx, executor, paths, progress, serialScan(scanOne), removeMissing, false, true)
}

// serialScan publishes sources one at a time in inventory order.
func serialScan(scanOne func(source) (bool, int, error)) func([]source, func(bool, int)) error {
	return func(paths []source, each func(bool, int)) error {
		for _, p := range paths {
			changed, documents, err := scanOne(p)
			if err != nil {
				return err
			}
			each(changed, documents)
		}
		return nil
	}
}

// scanMode publishes paths through scanAll, which reports each source's
// outcome in inventory order, and derives the visible document changes.
func scanMode(ctx context.Context, executor sessionExecutor, paths []source, progress ScanProgressReporter, scanAll func([]source, func(bool, int)) error, removeMissing func(map[string]bool) error, scoped, fullSet bool) (ScanResult, error) {
	// Only new paths need an orphan check. Unchanged scans must not walk FTS
	// merely to establish that they have no new projections to insert.
	registered := map[string]bool{}
	registeredIdentities := map[string][]string{}
	observed := map[string]source{}
	for _, p := range paths {
		observed[filepath.Clean(p.path)] = p
	}
	changedPaths := map[string]bool{}
	owned, err := logicalSessionOwnedColumn(ctx, executor, "s")
	if err != nil {
		return ScanResult{}, err
	}
	registeredRows, err := executor.QueryContext(ctx, "SELECT source_path,identity,size,cursor,modified_at,changed_at,priority,parser_version,"+owned+" FROM session_sources s")
	if err != nil {
		return ScanResult{}, err
	}
	for registeredRows.Next() {
		var path string
		var identity string
		var size, cursor, modified, changed, priority, parser int64
		var logical bool
		if err := registeredRows.Scan(&path, &identity, &size, &cursor, &modified, &changed, &priority, &parser, &logical); err != nil {
			registeredRows.Close()
			return ScanResult{}, err
		}
		registered[path] = true
		if IsTelemetrySource(path) || logical {
			// Projected from OTel or a database, never a file: inventory
			// cannot remove it.
			continue
		}
		registeredIdentities[identity] = append(registeredIdentities[identity], path)
		p, found := observed[path]
		state := sourceState{path: path, identity: identity, size: size, cursor: cursor, modifiedAt: modified, changedAt: changed, priority: priority, parserVersion: parser}
		if (!found && fullSet) || (found && !observedUnchanged(p, state, path)) {
			changedPaths[path] = true
		}
	}
	err = registeredRows.Err()
	registeredRows.Close()
	if err != nil {
		return ScanResult{}, err
	}
	needsOrphanCheck := false
	for _, item := range paths {
		if !registered[filepath.Clean(item.path)] {
			// prepareAntigravity never reads the orphan set. A summary whose
			// transcript stays unrecognized is never registered, so counting it
			// here would walk the whole FTS table on every round. This relies on
			// every Antigravity source carrying native state or a read error, the
			// two cases prepareSourceUpdate handles before the JSONL path.
			needsOrphanCheck = needsOrphanCheck || item.client != ingest.Antigravity
			changedPaths[filepath.Clean(item.path)] = true
			// prepareSourceUpdate resolves new paths by identity before moving
			// their rows. Capture moved-from owners before that mutation, even
			// when a priority batch omits the old path from its inventory.
			for _, oldPath := range registeredIdentities[item.identity] {
				changedPaths[oldPath] = true
			}
		}
	}
	// FTS source_path is UNINDEXED. Find orphan projections once, rather
	// than probing the growing FTS table for every new file.
	orphans := map[string]bool{}
	if needsOrphanCheck {
		rows, orphanErr := executor.QueryContext(ctx, `SELECT DISTINCT d.source_path FROM session_documents d WHERE NOT EXISTS (SELECT 1 FROM session_sources s WHERE s.source_path=d.source_path)`)
		if orphanErr != nil {
			return ScanResult{}, orphanErr
		}
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				rows.Close()
				return ScanResult{}, err
			}
			orphans[path] = true
		}
		orphanErr = rows.Err()
		rows.Close()
		if orphanErr != nil {
			return ScanResult{}, orphanErr
		}
	}
	scoped = scoped && len(changedPaths) <= 128
	var oldKeys map[string]affectedSession
	if scoped {
		oldKeys, err = affectedSessionKeys(ctx, executor, changedPaths)
		if err != nil {
			return ScanResult{}, err
		}
		if len(oldKeys) > 128 {
			scoped = false
		}
	}
	var before map[string][]visibleDocument
	if scoped {
		before, err = visibleDocumentsFiltered(ctx, executor, oldKeys, nil)
	} else {
		before, err = visibleDocuments(ctx, executor)
	}
	if err != nil {
		return ScanResult{}, err
	}
	result := ScanResult{}
	progressDocuments := 0
	if progress != nil {
		progress.Update(ScanProgress{Total: len(paths)})
	}
	seen := make(map[string]bool, len(paths))
	scanned := make([]source, len(paths))
	for index, p := range paths {
		p.noOrphanDocuments = !orphans[filepath.Clean(p.path)]
		scanned[index] = p
	}
	processed := 0
	err = scanAll(scanned, func(changed bool, documents int) {
		seen[filepath.Clean(scanned[processed].path)] = true
		processed++
		if !changed {
			result.Skipped++
		} else {
			result.Sources++
			result.Documents += documents
			progressDocuments += documents
		}
		if progress != nil {
			progress.Update(ScanProgress{Processed: processed, Total: len(paths), Documents: progressDocuments, Skipped: result.Skipped})
		}
	})
	scanErr := err
	if err != nil && !ingest.IsSourceReadError(err) {
		return result, err
	}
	for _, p := range scanned {
		if p.client == ingest.Antigravity {
			seen[p.path] = true
		}
	}
	if err = removeMissing(seen); err != nil {
		if !ingest.IsSourceReadError(err) {
			return result, err
		}
		scanErr = errors.Join(scanErr, err)
	}
	if scoped {
		result.Documents, result.Removed, err = affectedViewChanges(ctx, executor, changedPaths, oldKeys, before)
	} else {
		after, viewErr := visibleDocuments(ctx, executor)
		err = viewErr
		if err == nil {
			result.Documents, result.Removed = visibleDocumentChanges(before, after)
		}
	}
	if err != nil {
		return result, err
	}
	if progress != nil {
		progress.Update(ScanProgress{Processed: len(paths), Total: len(paths), Documents: progressDocuments, Skipped: result.Skipped})
	}
	return result, scanErr
}

func sessionSources(home string, prepared []ingest.Source) ([]source, error) {
	return sessionSourcesWithUnreadablePaths(home, prepared, nil)
}

// UnreadableSourcePaths collects the observations that protect checkpoints
// below directories the inventory could not list.
func UnreadableSourcePaths(sources []ingest.Source) map[string]bool {
	var unreadable map[string]bool
	for _, source := range sources {
		if source.ReadError != nil {
			if unreadable == nil {
				unreadable = make(map[string]bool)
			}
			unreadable[source.Path] = true
		}
	}
	return unreadable
}

func sessionSourcesWithUnreadablePaths(home string, prepared []ingest.Source, unreadable map[string]bool) ([]source, error) {
	if prepared == nil {
		var err error
		prepared, err = ingest.Discover(home)
		if err != nil {
			return nil, err
		}
	}
	if unreadable == nil {
		unreadable = UnreadableSourcePaths(prepared)
	}
	// The protection above keeps every observation; only formats that serve
	// the session domain are read.
	prepared = ingest.SourcesFor(ingest.DomainSession, prepared)
	paths := make([]source, 0, len(prepared))
	for _, item := range prepared {
		paths = append(paths, source{client: item.Client, path: item.Path, home: home, priority: item.Priority, identity: item.Identity, size: item.Size, modifiedAt: item.ModifiedAt, changedAt: item.ChangedAt, stable: item.Stable, readError: item.ReadError, native: item.Native, unreadablePaths: unreadable, format: item.Format})
	}
	sort.Slice(paths, func(i, j int) bool {
		if paths[i].priority != paths[j].priority {
			return paths[i].priority < paths[j].priority
		}
		return paths[i].path < paths[j].path
	})
	return paths, nil
}

// PlanForCoordinator seals the session domain's eligibility decisions before
// a shared reader can admit source bodies. ScanWithOptions performs the same
// checks again at publication time; a source mutation between those phases is
// rejected as a plan mismatch instead of falling back to an unplanned read.
func PlanForCoordinator(ctx context.Context, db *sql.DB, home string, prepared []ingest.Source, coordinator *ingest.Coordinator) error {
	return PlanForCoordinatorWithUnreadablePaths(ctx, db, home, prepared, coordinator, nil)
}

// PlanForCoordinatorWithUnreadablePaths keeps the full discovery's removal
// protection when planning reads for only one batch.
func PlanForCoordinatorWithUnreadablePaths(ctx context.Context, db *sql.DB, home string, prepared []ingest.Source, coordinator *ingest.Coordinator, unreadable map[string]bool) error {
	return PlanForCoordinatorWithReplays(ctx, db, home, prepared, coordinator, unreadable, nil)
}

// PlanForCoordinatorWithReplays also plans the whole range of every file
// source with a pending replay in replays, the requests ScanOptions.Replays
// passes to the same round.
func PlanForCoordinatorWithReplays(ctx context.Context, db *sql.DB, home string, prepared []ingest.Source, coordinator *ingest.Coordinator, unreadable map[string]bool, replays map[string][]ingest.ReplayCapture) error {
	if coordinator == nil {
		return errors.New("shared ingestion coordinator is required")
	}
	paths, err := sessionSourcesWithUnreadablePaths(home, prepared, unreadable)
	if err != nil {
		return err
	}
	pending := false
	for i := range paths {
		paths[i].replay = paths[i].native == nil && replayPending(replays[paths[i].path])
		pending = pending || paths[i].replay
	}
	unchanged := false
	if !pending {
		unchanged, err = unchangedSources(ctx, db, paths)
		if err != nil && !ingest.IsSourceReadError(err) {
			return err
		}
	}
	if unchanged {
		for _, src := range paths {
			coordinator.Skip(src.path, ingest.ConsumerSession)
		}
		return coordinator.Seal(ingest.ConsumerSession)
	}
	for _, src := range paths {
		read, needed, err := plannedReadRange(ctx, db, src)
		if err != nil {
			return err
		}
		if !needed {
			coordinator.Skip(src.path, ingest.ConsumerSession)
			continue
		}
		if err = coordinator.Plan(src.path, ingest.ConsumerSession, read); err != nil {
			return err
		}
	}
	return coordinator.Seal(ingest.ConsumerSession)
}

// observedUnchanged reports whether src's captured observation matches the
// committed checkpoint. A native cursor stops at the last complete line.
// Reuse also requires the native cursor key and a current observation.
func observedUnchanged(src source, state sourceState, path string) bool {
	return state.path == path && src.readError == nil && src.stable && src.changedAt != 0 &&
		(state.cursor == src.size || ingest.CompressedIdentity(src.identity) ||
			(src.native != nil && state.cursor >= 0 && state.cursor < src.size)) &&
		state.identity == src.identity && state.parserVersion == sourceParserVersion(src.client) && src.size == state.size && state.modifiedAt == src.modifiedAt && state.changedAt == src.changedAt && state.priority == int64(src.priority)
}

func plannedReadRange(ctx context.Context, executor sessionExecutor, src source) (ingest.ReadRange, bool, error) {
	path := filepath.Clean(src.path)
	if src.readError != nil || src.native != nil || ingest.CompressedIdentity(src.identity) {
		return ingest.ReadRange{}, false, nil
	}
	if src.replay {
		plan := ingest.ReadRange{End: src.size}
		if readset.Enabled {
			plan.Trace = readset.SessionReason(true, true, false, 0)
		}
		return plan, true, nil
	}
	state, found, err := loadCheckpoint(ctx, executor, path, false)
	if err != nil {
		return ingest.ReadRange{}, false, err
	}
	if !found {
		state, found, err = loadMovedSource(ctx, executor, src.home, src.client, path, src.identity, src.unreadablePaths)
		if err != nil {
			return ingest.ReadRange{}, false, err
		}
	}
	if found && ingest.CompressedIdentity(state.identity) {
		return ingest.ReadRange{}, false, nil
	}
	anchor, _, _ := ingest.UnpackPrefix(state.prefixHash)
	if found && observedUnchanged(src, state, path) {
		return ingest.ReadRange{}, false, nil
	}
	oldPrefix := ""
	if found {
		oldPrefix, err = prefixHash(path, state.cursor)
		if err != nil {
			// The file may switch representations before this plan opens it.
			// Keep a finite full-range plan and report the source locally at read time.
			return ingest.ReadRange{End: src.size}, true, nil
		}
	}
	appendOnly := found && state.identity == src.identity && state.parserVersion == sourceParserVersion(src.client) && src.size > state.cursor && oldPrefix == anchor && tailMatches(path, state)
	if appendOnly {
		appendOnly, err = canAppendSession(ctx, executor, state, src.client)
		if err != nil {
			return ingest.ReadRange{}, false, err
		}
	}
	start := int64(0)
	if appendOnly {
		start = state.cursor - int64(len(state.partial))
		if start < 0 {
			return ingest.ReadRange{}, false, ingest.ErrSourceChanged
		}
	}
	plan := ingest.ReadRange{Start: start, End: src.size}
	if readset.Enabled {
		plan.Trace = readset.SessionReason(src.rebuild, found, state.parserVersion != sourceParserVersion(src.client), start)
	}
	return plan, true, nil
}

type source struct {
	client, path      string
	home              string
	priority          int
	noOrphanDocuments bool
	identity          string
	size, modifiedAt  int64
	changedAt         int64
	stable            bool
	readError         error
	native            *ingest.AntigravitySource
	unreadablePaths   map[string]bool
	// Rebuild removes the checkpoint in its transaction before reading the source.
	rebuildPriorIdentity string
	proofRound           *store.AntigravityProofRound
	rebuild              bool
	// bounded marks a source of an accepted inventory: no read passes its
	// captured size, so an append after capture is left to the next round.
	bounded bool
	// replay is a pending session replay: the source is read from its start.
	replay bool
	format string
	// metrics, when set, counts the reads this domain opens itself.
	metrics *ingest.Metrics
}

func (src source) observed() ingest.Source {
	return ingest.Source{Client: src.client, Path: src.path, Priority: src.priority,
		Identity: src.identity, Size: src.size, ModifiedAt: src.modifiedAt, ChangedAt: src.changedAt, Stable: src.stable, Native: src.native, ReadError: src.readError}
}

type sourceState struct {
	// Keep the original SQLite type as well as the bytes. TEXT is never a proof.
	antigravityProof                                             any
	proofOwner                                                   string
	path, identity, prefixHash, tailHash, parserContext          string
	cursor, size, modifiedAt, changedAt, priority, parserVersion int64
	partial                                                      []byte
}

type sessionExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type sourceUpdate struct {
	publication *sessionProof
	newSource   bool
	// A non-nil slice is the verified set of old documents, including an
	// empty set. It is supplied only for the current write transaction.
	deleteRowIDs []int64
	// proof is the file observation, taken before reduce validated it, that
	// vouches for an unchanged source's accepted bytes. Publication checks
	// it again under the reserved writer before confirming coverage.
	proof ingest.Source
	// rangeProof binds the bytes a bounded update read to the generation that
	// held them. Publication needs only a stat while that generation lasts.
	rangeProof ingest.RangeProof
	movedFrom  string
	path       string
	appendOnly bool
	// sameGeneration is a source that still begins with what was read of it.
	sameGeneration  bool
	writeState      bool
	sharedStream    *ingest.Stream
	validateRollout func() error
	state           sourceState
	results         []Result
	precondition    sourcePrecondition
	// undecided is a whole read without structural evidence whose unfinished
	// tail may still supply it.
	undecided bool
}

// errUndecidedGeneration keeps a rebuild from replacing a source whose current
// generation cannot be recognized yet. It is not a read failure.
var errUndecidedGeneration = errors.New("session source generation is undecided")

func undecidedGeneration(appendOnly bool, formatID string, partial []byte) bool {
	return !appendOnly && formatID == "" && len(bytes.Trim(partial, " \t\r\n")) != 0
}

// withhold publishes nothing of an undecided generation. An index published
// from an earlier generation stays with its own checkpoint, so the source is
// read again. Without one, only the unfinished read is recorded.
func (update *sourceUpdate) withhold() {
	update.undecided, update.results = true, nil
	prior := update.precondition.state.parserContext
	if sessionFormat(prior) != "" || decodeParserContext(prior).SessionID != "" {
		update.writeState = false
	}
}

// retained reports an update that leaves the published index untouched.
func (update sourceUpdate) retained() bool { return update.undecided && !update.writeState }

type sourcePrecondition struct {
	found                       bool
	bounded                     bool
	state                       sourceState
	identity, prefixHash        string
	size, modifiedAt, changedAt int64
}

// commitUnchangedSessionCoverageBatch commits in transactions of at most
// writeTxRows sources. Each row is independent; the inventory stays pending
// until every source has committed, so a split commit exposes nothing early.
func commitUnchangedSessionCoverageBatch(ctx context.Context, db *sql.DB, sources []source, inventoryID string) error {
	return commitUnchangedCoverage(ctx, db, sources, inventoryID, nil, nil, nil)
}

// commitUnchangedCoverage confirms the set block by block. A block that no
// longer holds rolls back alone; the blocks before it stay committed and the
// caller falls back to the per-source scan, which confirms them again. Only a
// committed block counts as a coverage batch.
func commitUnchangedCoverage(ctx context.Context, db *sql.DB, sources []source, inventoryID string, round *store.AntigravityProofRound, rereads *sessionRereadPlan, metrics *ingest.Metrics) error {
	if inventoryID == "" {
		return nil
	}
	// This writes only coverage. Using the same connection preserves the
	// document plan, with the usual validation after reserving the writer.
	w := sessionWriter{ctx: ctx, db: db, round: round, rereads: rereads}
	defer w.abort()
	for start := 0; start < len(sources); start += writeTxRows {
		if err := w.begin(); err != nil {
			return err
		}
		chunk := sources[start:min(start+writeTxRows, len(sources))]
		// The set was proven before the writer was reserved; confirm each
		// observation still holds under it, or leave the set to the normal scan.
		err := unchangedSetCurrent(ctx, chunk)
		if err == nil {
			err = commitUnchangedSessionCoverageTx(ctx, w.tx, chunk, inventoryID)
		}
		if err == nil {
			err = w.commit()
		}
		if err != nil {
			return err
		}
		metrics.RecordBatch(ingest.BatchSessionCoverage)
	}
	return nil
}

func sessionCoverageOffset(identity string, size, cursor int64, partial []byte) int64 {
	if len(bytes.Trim(partial, " \t\r\n")) != 0 {
		cursor -= int64(len(partial))
	}
	return ingest.CoverageOffset(identity, size, cursor)
}

func commitUnchangedSessionCoverageTx(ctx context.Context, tx *sql.Tx, sources []source, inventoryID string) error {
	if inventoryID == "" {
		return nil
	}
	lookup, err := tx.PrepareContext(ctx, `SELECT cursor,partial_line FROM session_sources WHERE source_path=? AND identity=? AND size=? AND parser_version=? AND modified_at=? AND changed_at=?`)
	if err != nil {
		return err
	}
	defer lookup.Close()
	coverage, err := store.PrepareSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	defer coverage.Close()
	for _, src := range sources {
		if src.native != nil {
			if err = ingest.Validate(src.observed()); err != nil {
				return ingest.SourceFailure(src.observed(), err)
			}
		}
		var cursor int64
		var partial []byte
		if err = lookup.QueryRowContext(ctx, src.path, src.identity, src.size, sourceParserVersion(src.client), src.modifiedAt, src.changedAt).Scan(&cursor, &partial); errors.Is(err, sql.ErrNoRows) {
			// The checkpoint no longer matches the observation it covers.
			return errUnchangedSetChanged
		} else if err != nil {
			return err
		}
		if err = coverage.Commit(ctx, inventoryID, src.path, src.identity, src.size, sessionCoverageOffset(src.identity, src.size, cursor, partial)); err != nil {
			return err
		}
	}
	return nil
}

func scanSourceExec(ctx context.Context, executor sessionExecutor, src source) (bool, int, error) {
	return scanSourceExecWithCoordinator(ctx, executor, src, nil, nil)
}

func scanSourceExecWithCoordinator(ctx context.Context, executor sessionExecutor, src source, coordinator *ingest.Coordinator, rebuild *sessionWriter) (bool, int, error) {
	if rebuild != nil {
		src.rebuild, src.proofRound = true, rebuild.round
	}
	update, changed, err := prepareSourceUpdate(ctx, executor, src, coordinator)
	if err != nil {
		return false, 0, err
	}
	if !changed && update.movedFrom == "" {
		return false, 0, nil
	}
	if rebuild != nil && update.undecided {
		return false, 0, errUndecidedGeneration
	}
	if src.native != nil {
		if err := validateSourceUpdate(ctx, executor, update); err != nil {
			return false, 0, err
		}
		if rebuild != nil {
			if err := rebuild.mark(src.path); err != nil {
				return false, 0, err
			}
			if update.publication != nil {
				if err := update.publication.bind(&update.state); err != nil {
					return false, 0, err
				}
			}
			rebuild.pending = append(rebuild.pending, pendingSource{source: src.observed(), validate: update.validateRollout})
		}
	}
	docs, err := applySourceUpdate(ctx, executor, update)
	if err != nil {
		return false, 0, err
	}
	return changed && !update.retained(), docs, nil
}

func prepareSourceUpdate(ctx context.Context, executor sessionExecutor, src source, coordinator *ingest.Coordinator) (update sourceUpdate, changed bool, err error) {
	defer func() {
		if ingest.IsFileReadFailure(err) {
			err = ingest.SourceFailure(src.observed(), err)
		}
		if coordinator != nil && ingest.IsSourceReadError(err) {
			coordinator.Discard(src.path, ingest.ConsumerSession)
		}
	}()
	path := filepath.Clean(src.path)
	if src.readError != nil {
		return sourceUpdate{}, false, ingest.SourceFailure(src.observed(), src.readError)
	}
	if src.native != nil {
		return prepareAntigravity(ctx, executor, src, coordinator)
	}
	state, found, err := loadSource(ctx, executor, path)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	if ingest.CompressedIdentity(src.identity) || (found && ingest.CompressedIdentity(state.identity)) {
		if !found {
			state, found, err = loadMovedSource(ctx, executor, src.home, src.client, path, src.identity, src.unreadablePaths)
			if err != nil {
				return sourceUpdate{}, false, err
			}
		}
		return prepareRolloutUpdate(ctx, executor, src, state, found)
	}
	info, err := os.Stat(path)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	identity, err := fileIdentity(info)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	// A scan can have legitimately skipped this source at planning time.
	// If the captured generation was then replaced, report a local retry
	// before attempting to obtain that skipped shared stream.
	changedSinceCapture := src.stable && !ingest.SameGeneration(src.observed(), info)
	if changedSinceCapture && (identity != src.identity || info.Size() <= src.size) {
		return sourceUpdate{}, false, ingest.ErrSourceChanged
	}
	_, changedAt, stable := ingest.FileGeneration(info)
	update = sourceUpdate{path: path, precondition: sourcePrecondition{identity: identity, size: info.Size(), modifiedAt: info.ModTime().UnixNano(), changedAt: changedAt}}
	if !found {
		// A rename preserves source ownership and avoids a full index rebuild.
		state, found, err = loadMovedSource(ctx, executor, src.home, src.client, path, identity, src.unreadablePaths)
		if err != nil {
			return sourceUpdate{}, false, err
		}
	}
	if found {
		// Another scan may have committed bytes beyond this inventory's capture.
		// A stale capture cannot replace that newer checkpoint.
		if src.bounded && changedSinceCapture && state.identity == identity && state.cursor > src.size {
			return sourceUpdate{}, false, ingest.ErrSourceChanged
		}
		// A checkpoint of the captured size but another generation is not the
		// observation this inventory accepted; it may be newer, so it stays.
		if src.bounded && changedSinceCapture && state.path == path && state.identity == identity && state.cursor == src.size && !observedUnchanged(src, state, path) {
			return sourceUpdate{}, false, ingest.ErrSourceChanged
		}
		// A checkpoint observed after this capture is newer; it stays.
		if src.bounded && state.identity == identity && state.changedAt > src.changedAt {
			return sourceUpdate{}, false, ingest.ErrSourceChanged
		}
		update.precondition.found = true
		update.precondition.state = state
		if state.path != path {
			update.movedFrom = state.path
			state.path = path
		}
	}
	unchangedMetadata := !src.replay && found && update.movedFrom == "" && stable && changedAt != 0 && state.cursor == info.Size() &&
		state.identity == identity && state.parserVersion == sourceParserVersion(src.client) && info.Size() == state.size &&
		state.modifiedAt == info.ModTime().UnixNano() && state.changedAt == changedAt && state.priority == int64(src.priority)
	if unchangedMetadata {
		if coordinator != nil {
			coordinator.Discard(path, ingest.ConsumerSession)
		}
		update.proof = observedFile(src, path, identity, info, changedAt, stable)
		return update, false, nil
	}
	rebuildCaptured := false
	if !src.replay && (coordinator != nil || src.bounded) && found && update.movedFrom == "" && observedUnchanged(src, state, path) {
		// Planning sealed a skip for this captured, unchanged observation.
		// Bytes appended after that boundary belong to a later round; this
		// round commits only the captured coverage once every accepted byte
		// is proven intact. Otherwise the source fails locally, keeping its
		// committed rows and checkpoint for the next round to replan.
		// Without a coordinator, a bounded source has nothing to read below
		// its captured size and is proven the same way.
		// A read planned before another scan committed exactly this
		// observation is obsolete: release it and prove the coverage instead
		// of replacing the committed index from a stream that starts later.
		if coordinator != nil {
			skipped, skipErr := coordinator.SkippedSource(path, ingest.ConsumerSession)
			if skipErr != nil {
				return sourceUpdate{}, false, skipErr
			}
			if !skipped {
				coordinator.Discard(path, ingest.ConsumerSession)
			}
		}
		if err = validateUnchangedObservation(src, state.prefixHash); err == nil {
			err = validateAcceptedRange(ctx, path, state, src.metrics)
		}
		// Without a whole digest, the accepted bytes of a bounded source are
		// rebuilt from its captured range below instead of being trusted.
		rebuildCaptured = src.bounded && errors.Is(err, errAcceptedRangeUnprovable)
		if err != nil && !rebuildCaptured {
			return sourceUpdate{}, false, ingest.SourceFailure(src.observed(), err)
		}
		if !rebuildCaptured {
			update.proof = observedFile(src, path, identity, info, changedAt, stable)
			return update, false, nil
		}
		// Replay the accepted range outside the writer. When it yields exactly
		// the committed projection, only the coverage is confirmed; the proof
		// binds the replayed bytes to their generation for publication.
		generation := observedFile(src, path, identity, info, changedAt, stable)
		matches, proof, replayErr := capturedProjectionMatches(ctx, executor, src.client, state, generation, src.metrics)
		if replayErr != nil {
			return sourceUpdate{}, false, replayErr
		}
		if matches {
			update.precondition.bounded = true
			update.rangeProof = proof
			return update, false, nil
		}
	}
	// A bounded source is read only up to its captured size.
	captured := src.bounded && src.stable && identity == src.identity && info.Size() >= src.size
	limit := info.Size()
	if captured {
		limit = src.size
	}
	prefix, err := prefixHashWithMetrics(path, limit, src.metrics)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	update.precondition.prefixHash = prefix
	oldPrefix := ""
	update.newSource = !found && src.noOrphanDocuments
	if found {
		if state.cursor >= 4096 && limit >= 4096 {
			// Both checks cover exactly the first 4096 bytes.
			oldPrefix = prefix
		} else {
			oldPrefix, err = prefixHashWithMetrics(path, state.cursor, src.metrics)
			if err != nil {
				return sourceUpdate{}, false, err
			}
		}
	}
	oldAnchor, _, _ := ingest.UnpackPrefix(state.prefixHash)
	update.sameGeneration = found && state.identity == identity && limit >= state.cursor && oldPrefix == oldAnchor && tailMatchesWithMetrics(path, state, src.metrics)
	update.appendOnly = !rebuildCaptured && !src.replay && update.sameGeneration && state.parserVersion == sourceParserVersion(src.client) &&
		(limit > state.cursor || (update.movedFrom != "" && limit == state.cursor))
	// An append may omit both session ID and cwd. Recover the established
	// session from this source, never from another source or a filename.
	var previousMeta Metadata
	if update.appendOnly {
		previousMeta = decodeParserContext(state.parserContext)
		// Missing/malformed context is never evidence for a guessed identity.
		update.appendOnly, err = canAppendSession(ctx, executor, update.precondition.state, src.client)
		if err != nil {
			return sourceUpdate{}, false, err
		}
		if !update.appendOnly {
			previousMeta = Metadata{}
		}
	}
	var partial []byte
	var sharedStream *ingest.Stream
	var sharedSource *ingest.Source
	generation := observedFile(src, path, identity, info, changedAt, stable)
	// Shadow parseRange so that every read below, including a full reparse,
	// stays within a bounded source's captured size.
	parseRange := func(client, path string, offset int64, previous []byte, meta *Metadata) ([]Result, []byte, error) {
		var results []Result
		var rest []byte
		readCtx := ctx
		if readset.Enabled {
			readCtx = readset.With(ctx, "session", generation.Path, readset.SessionReason(src.rebuild, found, state.parserVersion != sourceParserVersion(client), offset))
		}
		if !captured {
			return parseRangeWithMetrics(readCtx, client, path, offset, previous, src.metrics, meta)
		}
		results, rest, update.rangeProof, err = parseCapturedRangeWithMetrics(readCtx, client, generation, offset, limit, previous, meta, src.metrics)
		return results, rest, err
	}
	if coordinator != nil && !rebuildCaptured {
		// A sealed skip has no stream. Reaching here means the checkpoint it
		// was proven against changed after planning; defer this source alone.
		if skipped, skipErr := coordinator.SkippedSource(path, ingest.ConsumerSession); skipErr != nil {
			return sourceUpdate{}, false, skipErr
		} else if skipped {
			return sourceUpdate{}, false, ingest.ErrSourceChanged
		}
		stream, shared, streamErr := coordinator.Stream(ctx, path, ingest.ConsumerSession)
		if streamErr != nil {
			return sourceUpdate{}, false, streamErr
		}
		if shared {
			sharedStream = &stream
			sharedSource = &stream.Source
			offset, previous := int64(0), []byte(nil)
			if update.appendOnly {
				offset, previous = state.cursor, state.partial
			}
			beforeSharedSessionReduction()
			update.results, partial, err = parsePreparedStream(ctx, src.client, path, stream, offset, previous, &previousMeta)
		} else if update.appendOnly {
			update.results, partial, err = parseRange(src.client, path, state.cursor, state.partial, &previousMeta)
		} else {
			update.results, partial, err = parseRange(src.client, path, 0, nil, &previousMeta)
		}
	} else if update.appendOnly {
		update.results, partial, err = parseRange(src.client, path, state.cursor, state.partial, &previousMeta)
	} else {
		update.results, partial, err = parseRange(src.client, path, 0, nil, &previousMeta)
	}
	if err != nil {
		return sourceUpdate{}, false, err
	}
	var priorFormat string
	var prior int64
	if update.appendOnly {
		prior = state.cursor - int64(len(state.partial))
		priorFormat = sessionFormat(state.parserContext)
	}
	formatID, err := previousMeta.recognition.FinishAppend(ctx, src.observed(), prior, priorFormat, partial)
	if formatID == "" {
		formatID = priorFormat
	}
	if err != nil {
		return sourceUpdate{}, false, err
	}
	undecided := undecidedGeneration(update.appendOnly, formatID, partial)
	if undecided {
		// The next read must not resume from a record nothing recognized.
		previousMeta = Metadata{}
	}
	seedID := decodeParserContext(state.parserContext).SessionID
	multi := len(update.results) > 1
	if update.appendOnly {
		otherSession := false
		for _, result := range update.results {
			otherSession = otherSession || result.SessionID != seedID
		}
		multi = otherSession || parserContextMulti(state.parserContext)
		if otherSession && parserContextMulti(state.parserContext) {
			// An appended record may continue an earlier session of a
			// multi-session source; only a full parse has its metadata.
			if sharedStream != nil {
				if _, err = sharedStream.CapturedRangeProof(ctx); err != nil {
					return sourceUpdate{}, false, err
				}
			}
			sharedStream, sharedSource = nil, nil
			update.appendOnly = false
			previousMeta = Metadata{}
			update.results, partial, err = parseRange(src.client, path, 0, nil, &previousMeta)
			if err != nil {
				return sourceUpdate{}, false, err
			}
			multi = len(update.results) > 1
		}
	}
	if sharedStream != nil {
		if update.rangeProof, err = sharedStream.CapturedRangeProof(ctx); err != nil {
			return sourceUpdate{}, false, err
		}
		if !ingest.SameGeneration(*sharedSource, info) {
			prefix, err = prefixHashWithMetrics(path, sharedSource.Size, src.metrics)
			if err != nil {
				return sourceUpdate{}, false, err
			}
		}
		update.precondition.bounded = true
		update.precondition.identity = sharedSource.Identity
		update.precondition.size = sharedSource.Size
		update.precondition.modifiedAt = sharedSource.ModifiedAt
		update.precondition.changedAt = sharedSource.ChangedAt
		update.precondition.prefixHash = prefix
		identity, info = sharedSource.Identity, nil
		update.sharedStream = sharedStream
	} else if captured {
		update.precondition.bounded = true
		update.precondition.identity = src.identity
		update.precondition.size = src.size
		update.precondition.modifiedAt = src.modifiedAt
		update.precondition.changedAt = src.changedAt
	}
	if partial == nil {
		partial = []byte{}
	}
	update.writeState = true
	if sharedSource != nil {
		update.state = sourceState{path: path, identity: identity, cursor: sharedSource.Size, size: sharedSource.Size, modifiedAt: sharedSource.ModifiedAt, changedAt: sharedSource.ChangedAt, prefixHash: prefix, priority: int64(src.priority), parserVersion: sourceParserVersion(src.client), partial: partial}
	} else if captured {
		update.state = sourceState{path: path, identity: identity, cursor: src.size, size: src.size, modifiedAt: src.modifiedAt, changedAt: src.changedAt, prefixHash: prefix, priority: int64(src.priority), parserVersion: sourceParserVersion(src.client), partial: partial}
	} else {
		update.state = sourceState{path: path, identity: identity, cursor: info.Size(), size: info.Size(), modifiedAt: info.ModTime().UnixNano(), changedAt: changedAt, prefixHash: prefix, priority: int64(src.priority), parserVersion: sourceParserVersion(src.client), partial: partial}
	}
	tail, err := fileTailHashWithMetrics(path, update.state.cursor, src.metrics)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	update.state.tailHash = packTail(update.state.cursor, tail)
	if src.client == "codex" {
		f, err := os.Open(path)
		if err != nil {
			return sourceUpdate{}, false, err
		}
		start, previous := int64(0), ""
		if update.appendOnly {
			start, previous = state.cursor-int64(len(state.partial)), state.prefixHash
		}
		digest, err := ingest.ExtendPrefixWithMetrics(ctx, readset.At(f, "session", path, "checkpoint_digest"), start, update.state.cursor-int64(len(partial)), previous, src.metrics)
		_ = f.Close()
		if err != nil {
			return sourceUpdate{}, false, err
		}
		current := ingest.PackPrefix(prefix, digest, len(partial) > 0)
		update.state.prefixHash = ingest.PackSessionPrefix(current, update.state.identity, state.prefixHash, state.identity, update.appendOnly)
	}
	encoded, err := json.Marshal(parserContext{FormatID: formatID, Metadata: previousMeta, ProjectPriority: previousMeta.projectPriority, Multi: multi, CodexTreeOwner: previousMeta.codexTreeOwner})
	if err != nil {
		return sourceUpdate{}, false, err
	}
	update.state.parserContext = string(encoded)
	if undecided {
		update.withhold()
	}
	return update, true, nil
}

func validateSourceUpdate(ctx context.Context, executor sessionExecutor, update sourceUpdate) (err error) {
	defer func() {
		if ingest.IsFileReadFailure(err) {
			err = ingest.SourceFailure(ingest.Source{Path: update.path, Identity: update.state.identity}, err)
		}
	}()
	if update.validateRollout != nil {
		if err := update.validateRollout(); err != nil {
			return ingest.SourceFailure(ingest.Source{Path: update.path, Identity: update.state.identity}, err)
		}
		if current, err := checkpointCurrent(ctx, executor, update); err != nil {
			return err
		} else if !current {
			return ingest.ErrSourceChanged
		}
		return nil
	}
	// The writer holds: only a stat confirms the range proven before it.
	if update.precondition.bounded && !update.rangeProof.Current() {
		return errRangeProofStale
	}
	info, err := os.Stat(update.path)
	if err != nil {
		return err
	}
	identity, err := fileIdentity(info)
	if err != nil {
		return err
	}
	limit := info.Size()
	if update.precondition.bounded {
		limit = update.precondition.size
	}
	precondition := update.precondition
	_, changedAt, stable := ingest.FileGeneration(info)
	exactMismatch := info.Size() != precondition.size || info.ModTime().UnixNano() != precondition.modifiedAt || (precondition.changedAt != 0 && (!stable || changedAt != precondition.changedAt))
	prefix := precondition.prefixHash
	if identity != precondition.identity || !stable || precondition.changedAt == 0 || exactMismatch {
		prefix, err = prefixHash(update.path, limit)
		if err != nil {
			return err
		}
	}
	boundedMismatch := info.Size() < precondition.size
	if identity != precondition.identity || ((!precondition.bounded && exactMismatch) || (precondition.bounded && boundedMismatch)) || prefix != precondition.prefixHash {
		return ingest.ErrSourceChanged
	}
	current, err := checkpointCurrent(ctx, executor, update)
	if err != nil {
		return err
	}
	if !current {
		return ingest.ErrSourceChanged
	}
	return nil
}

func sameSourceState(left, right sourceState) bool {
	if left.proofOwner != right.proofOwner || !reflect.DeepEqual(left.antigravityProof, right.antigravityProof) {
		return false
	}
	return left.path == right.path && left.identity == right.identity && left.prefixHash == right.prefixHash && left.tailHash == right.tailHash && left.cursor == right.cursor && left.size == right.size && left.modifiedAt == right.modifiedAt && left.changedAt == right.changedAt && left.priority == right.priority && left.parserVersion == right.parserVersion && left.parserContext == right.parserContext && bytes.Equal(left.partial, right.partial)
}

func applySourceUpdate(ctx context.Context, executor sessionExecutor, update sourceUpdate) (int, error) {
	if update.movedFrom != "" {
		if err := moveSource(ctx, executor, update.movedFrom, update.path); err != nil {
			return 0, err
		}
	}
	if !update.writeState {
		return 0, nil
	}
	var replaced []replacedBirth
	if update.sameGeneration {
		var err error
		if replaced, err = replacedBirths(ctx, executor, update.path); err != nil {
			return 0, err
		}
	}
	if !update.appendOnly && !update.newSource {
		if err := deleteSourceWithRows(ctx, executor, update.path, update.deleteRowIDs); err != nil {
			return 0, err
		}
	}
	if previous := update.precondition.state; update.appendOnly && !ingest.IsAntigravitySourceIdentity(update.state.identity) &&
		tailAt(previous.cursor, previous.tailHash) == "" {
		// A legacy writer may have left complete bits on metadata it changed.
		// Keep those facts eligible for bounded repair when this append upgrades the anchor.
		if _, err := executor.ExecContext(ctx, `UPDATE session_metadata SET record_facts=record_facts&? WHERE source_path=?`,
			int64(FactTitlesDropped|FactProjectWorktree), update.path); err != nil {
			return 0, err
		}
	}
	if err := saveSource(ctx, executor, update.state); err != nil {
		return 0, err
	}
	docs := 0
	for _, r := range update.results {
		r.SourcePath = update.path
		excluded, err := excluded(ctx, executor, r.Metadata)
		if err != nil {
			return 0, err
		}
		if excluded {
			if update.state.antigravityProof != nil {
				if _, err := executor.ExecContext(ctx, "UPDATE session_sources SET antigravity_proof=NULL WHERE source_path=?", update.path); err != nil {
					return 0, err
				}
			}
			// A stronger late cwd may now match an exclusion. Remove this
			// session's earlier fallback projection in the same cursor transaction.
			if update.appendOnly {
				if _, err := executor.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE source_path=? AND client=? AND session_id=?", update.path, r.Client, r.SessionID); err != nil {
					return 0, err
				}
				if _, err := executor.ExecContext(ctx, "DELETE FROM session_metadata WHERE source_path=? AND client=? AND session_id=?", update.path, r.Client, r.SessionID); err != nil {
					return 0, err
				}
			}
			continue
		}
		if err = insertResult(ctx, executor, r); err != nil {
			return 0, err
		}
		docs += len(r.Documents)
	}
	if update.appendOnly && !update.sameGeneration {
		_, err := executor.ExecContext(ctx, "UPDATE session_metadata SET previous_first_at='' WHERE source_path=? AND previous_first_at<>''", update.path)
		return docs, err
	}
	return docs, markCorrectedBirths(ctx, executor, replaced)
}

func loadSource(ctx context.Context, executor sessionExecutor, path string) (sourceState, bool, error) {
	return loadCheckpoint(ctx, executor, path, true)
}

// Read planning never consumes a native proof and can run against a legacy
// read-only index. Only publication reads need the new column and its owner.
func loadCheckpoint(ctx context.Context, executor sessionExecutor, path string, withProof bool) (sourceState, bool, error) {
	var s sourceState
	s.path = path
	projection := "NULL,''"
	args := []any{path}
	if withProof {
		projection = `antigravity_proof, CASE WHEN antigravity_proof IS NULL THEN '' ELSE (
 SELECT CASE WHEN count(*)=1 THEN min(session_id) ELSE '' END
 FROM session_metadata WHERE source_path=s.source_path AND client=?) END`
		args = []any{ingest.Antigravity, path}
	}
	err := executor.QueryRowContext(ctx, `SELECT identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,priority,parser_version,parser_context,`+
		projection+` FROM session_sources AS s WHERE source_path=?`, args...).Scan(&s.identity, &s.cursor, &s.partial, &s.size, &s.modifiedAt, &s.changedAt, &s.prefixHash, &s.tailHash, &s.priority, &s.parserVersion, &s.parserContext, &s.antigravityProof, &s.proofOwner)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}
func loadMovedSource(ctx context.Context, executor sessionExecutor, home, client, path, identity string, unreadable map[string]bool) (sourceState, bool, error) {
	rows, err := executor.QueryContext(ctx, `SELECT source_path FROM session_sources WHERE identity=? AND source_path<>? ORDER BY source_path`, identity, path)
	if err != nil {
		return sourceState{}, false, err
	}
	defer rows.Close()
	var moved string
	for rows.Next() {
		var old string
		if err := rows.Scan(&old); err != nil {
			return sourceState{}, false, err
		}
		// File identity can be reused across clients, but their checkpoints
		// are only transferable within the same client.
		oldClient := ingest.SourceClient(home, old)
		if oldClient == "" || oldClient != client {
			continue
		}
		// An inode match cannot transfer text from a source whose absence
		// the current inventory could not establish.
		if ingest.SourceGone(oldClient, old, unreadable, os.Stat) {
			moved = old
			break
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return sourceState{}, false, err
	}
	if moved == "" {
		return sourceState{}, false, nil
	}
	// Native sources keep a stable logical key across physical handoffs.
	return loadCheckpoint(ctx, executor, moved, false)
}

func moveSource(ctx context.Context, executor sessionExecutor, old, new string) error {
	if _, err := executor.ExecContext(ctx, "INSERT INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,priority,parser_version,scanned_at,parser_context,antigravity_proof) SELECT ?,identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,priority,parser_version,scanned_at,parser_context,NULL FROM session_sources WHERE source_path=?", new, old); err != nil {
		return err
	}
	if _, err := executor.ExecContext(ctx, searchTextChanged+"UPDATE session_documents SET source_path=? WHERE source_path=?", new, old); err != nil {
		return err
	}
	if _, err := executor.ExecContext(ctx, "UPDATE session_metadata SET source_path=? WHERE source_path=?", new, old); err != nil {
		return err
	}
	_, err := executor.ExecContext(ctx, "DELETE FROM session_sources WHERE source_path=?", old)
	return err
}
func deleteSource(ctx context.Context, executor sessionExecutor, path string) error {
	return deleteSourceWithRows(ctx, executor, path, nil)
}

func deleteSourceWithRows(ctx context.Context, executor sessionExecutor, path string, rowids []int64) error {
	if err := deleteSourceDocuments(ctx, executor, path, rowids); err != nil {
		return err
	}
	if _, err := executor.ExecContext(ctx, "DELETE FROM session_metadata WHERE source_path=?", path); err != nil {
		return err
	}
	return nil
}

func deleteSourceDocuments(ctx context.Context, executor sessionExecutor, path string, rowids []int64) error {
	if rowids == nil {
		finish := perftrace.Tx("session", "reread_path_delete")
		_, err := executor.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE source_path=?", path)
		finish(err)
		return err
	}
	rowidSet, err := json.Marshal(rowids)
	if err != nil {
		return err
	}
	finish := perftrace.Tx("session", "reread_rowid_delete")
	_, err = executor.ExecContext(ctx, searchTextChanged+
		"DELETE FROM session_documents WHERE rowid IN (SELECT value FROM json_each(?)) AND source_path=?", string(rowidSet), path)
	finish(err)
	return err
}
func saveSource(ctx context.Context, executor sessionExecutor, s sourceState) error {
	if !ingest.IsAntigravitySourceIdentity(s.identity) {
		s.antigravityProof = nil
	}
	_, err := executor.ExecContext(ctx, `INSERT INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,priority,parser_version,scanned_at,parser_context,antigravity_proof)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source_path) DO UPDATE SET
 identity=excluded.identity,cursor=excluded.cursor,partial_line=excluded.partial_line,size=excluded.size,modified_at=excluded.modified_at,changed_at=excluded.changed_at,
 prefix_hash=excluded.prefix_hash,tail_hash=excluded.tail_hash,priority=excluded.priority,parser_version=excluded.parser_version,scanned_at=excluded.scanned_at,
 parser_context=excluded.parser_context,antigravity_proof=excluded.antigravity_proof`, s.path, s.identity, s.cursor, s.partial, s.size, s.modifiedAt, s.changedAt, s.prefixHash, s.tailHash, s.priority, s.parserVersion, time.Now().UTC().Format(time.RFC3339Nano), s.parserContext, s.antigravityProof)
	return err
}
func removeMissingSources(ctx context.Context, db *sql.DB, home string, seen map[string]bool) error {
	return removeMissingWithRound(ctx, db, home, seen, nil, nil)
}

func removeMissingWithRound(ctx context.Context, db *sql.DB, home string, seen map[string]bool, round *store.AntigravityProofRound, failures *ingest.FailureCache) error {
	w := sessionWriter{ctx: ctx, db: db, round: round}
	defer w.abort()
	held := ""
	mark := func(path string) error {
		held = path
		return w.mark(path)
	}
	var issues error
	waited := false
	for {
		if err := w.begin(); err != nil {
			return err
		}
		removed, err := removeMissingGuarded(ctx, w.tx, home, seen, w.unverified(), mark, failures)
		if err == nil {
			if err := w.commit(); err != nil {
				return err
			}
			for _, path := range removed {
				failures.Clear(path)
			}
			return issues
		}
		w.abort()
		if !waited && errors.Is(err, store.ErrAntigravityProofBusy) {
			waited = true
			awaitProof(round, ctx, held)
			continue
		}
		if !ingest.IsSourceReadError(err) {
			return err
		}
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if issues == nil {
			prior := seen
			seen = make(map[string]bool, len(prior)+1)
			maps.Copy(seen, prior)
		}
		// The staged deletion was rolled back. Exclude the sources that
		// failed validation and settle the other removals in a fresh batch.
		for _, failure := range ingest.SourceFailures(err) {
			seen[failure.Path] = true
		}
		issues = errors.Join(issues, err)
	}
}

// FinalizeInventory removes missing text projections after all accepted
// batches have run, including paths that were present but unreadable.
func FinalizeInventory(ctx context.Context, db *sql.DB, home string, sources []ingest.Source) error {
	return FinalizeInventoryWithRound(ctx, db, home, sources, nil, nil)
}

// FinalizeInventoryWithRound shares the batches' scan-lock coordinator.
func FinalizeInventoryWithRound(ctx context.Context, db *sql.DB, home string, sources []ingest.Source, round *store.AntigravityProofRound, failures *ingest.FailureCache) error {
	seen := make(map[string]bool, len(sources))
	for _, source := range sources {
		seen[source.Path] = true
	}
	return removeMissingWithRound(ctx, db, home, seen, round, failures)
}

// removeMissingSourcesExec removes the text of sources the inventory did not
// see. Discovery can miss a source that switches names while its directory is
// read, so each path is checked again before its text goes.
func removeMissingSourcesExec(ctx context.Context, executor sessionExecutor, home string, seen map[string]bool) error {
	_, err := removeMissingGuarded(ctx, executor, home, seen, false, nil, nil)
	return err
}

func removeMissingGuarded(ctx context.Context, executor sessionExecutor, home string, seen map[string]bool, unverified bool, mark func(string) error, failures *ingest.FailureCache) ([]string, error) {
	missing, err := fileSourcePaths(ctx, executor, func(path string, nativeCheckpoint bool) bool {
		if seen[path] {
			return false
		}
		// A checkpoint from a previous home may have no client in this inventory.
		native := ingest.SourceClient(home, path) == ingest.Antigravity
		if native || unverified && nativeCheckpoint {
			failures.PreserveUnconfirmedRemoval(path)
			if unverified {
				return false
			}
		}
		return ingest.DiscoveredSourceGone(home, path, seen, os.Stat)
	})
	if err != nil {
		return nil, err
	}
	var native []string
	for _, path := range missing {
		if ingest.SourceClient(home, path) == ingest.Antigravity {
			if mark != nil {
				if err := mark(path); err != nil {
					return nil, err
				}
			}
			native = append(native, path)
		}
	}
	var proof *ingest.AntigravityDeletionProof
	if len(native) > 0 {
		proof = ingest.CaptureAntigravityDeletion(home)
	}
	if err := deleteSources(ctx, executor, missing); err != nil {
		return nil, err
	}
	var issues error
	for _, path := range native {
		issues = errors.Join(issues, proof.Validate([]string{path}))
	}
	return missing, issues
}

const nativeSessionCheckpointSQL = "(identity GLOB 'agy:*' OR antigravity_proof IS NOT NULL)"

// fileSourcePaths lists the selected registered sources that are files.
func fileSourcePaths(ctx context.Context, executor sessionExecutor, selected func(string, bool) bool) ([]string, error) {
	owned, err := logicalSessionOwnedColumn(ctx, executor, "s")
	if err != nil {
		return nil, err
	}
	rows, err := executor.QueryContext(ctx, "SELECT source_path,"+nativeSessionCheckpointSQL+
		" FROM session_sources s WHERE identity != ? AND substr(source_path,1,5) != 'otel:' AND NOT "+owned, replaceDocumentsSourceIdentity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type checkpoint struct {
		path   string
		native bool
	}
	var checkpoints []checkpoint
	for rows.Next() {
		var row checkpoint
		if err = rows.Scan(&row.path, &row.native); err != nil {
			return nil, err
		}
		checkpoints = append(checkpoints, row)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	var paths []string
	for _, row := range checkpoints {
		if selected(row.path, row.native) {
			paths = append(paths, row.path)
		}
	}
	return paths, nil
}

// deleteSources removes every document, metadata row and registry entry of
// paths through the caller's executor, so a transaction covers all of them.
// source_path is an UNINDEXED FTS5 column: filtering on it scans the whole
// virtual table, so the documents of all paths are collected in one scan and
// then deleted by rowid, which FTS5 looks up directly.
func deleteSources(ctx context.Context, executor sessionExecutor, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	pathSet, err := sourcePathSet(paths)
	if err != nil {
		return err
	}
	rows, err := executor.QueryContext(ctx, "SELECT rowid FROM session_documents WHERE source_path IN "+sourcePathSetSQL, pathSet)
	if err != nil {
		return err
	}
	defer rows.Close()
	var rowids []int64
	for rows.Next() {
		var rowid int64
		if err = rows.Scan(&rowid); err != nil {
			return err
		}
		rowids = append(rowids, rowid)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if len(rowids) > 0 {
		rowidSet, err := json.Marshal(rowids)
		if err != nil {
			return err
		}
		if _, err = executor.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE rowid IN (SELECT value FROM json_each(?))", string(rowidSet)); err != nil {
			return err
		}
	}
	if _, err = executor.ExecContext(ctx, "DELETE FROM session_metadata WHERE source_path IN "+sourcePathSetSQL, pathSet); err != nil {
		return err
	}
	_, err = executor.ExecContext(ctx, "DELETE FROM session_sources WHERE source_path IN "+sourcePathSetSQL, pathSet)
	return err
}

// sourcePathSetSQL expands the parameter built by sourcePathSet back into the
// exact stored paths. A stored path is whatever bytes its source path had,
// which need not be valid UTF-8, and JSON text cannot carry such bytes: each
// path travels hex-encoded and is cast back to TEXT byte for byte, so the
// comparison stays exact and the primary key indexes still apply.
const sourcePathSetSQL = "(SELECT CAST(unhex(value) AS TEXT) FROM json_each(?))"

func sourcePathSet(paths []string) (string, error) {
	encoded := make([]string, len(paths))
	for index, path := range paths {
		encoded[index] = hex.EncodeToString([]byte(path))
	}
	set, err := json.Marshal(encoded)
	return string(set), err
}

type visibleDocument struct {
	eventAt string
	kind    string
	text    string
}

func visibleDocuments(ctx context.Context, executor sessionExecutor) (map[string][]visibleDocument, error) {
	rows, err := executor.QueryContext(ctx, `WITH visible AS (SELECT m.source_path,m.client,m.session_id,row_number() OVER (PARTITION BY m.client,m.session_id ORDER BY s.priority DESC,m.source_path) AS n FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path) SELECT d.client,d.session_id,d.event_at,d.kind,d.text FROM session_documents d JOIN visible v ON v.source_path=d.source_path AND v.client=d.client AND v.session_id=d.session_id WHERE v.n=1 ORDER BY d.client,d.session_id,d.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]visibleDocument{}
	for rows.Next() {
		var client, sessionID string
		var document visibleDocument
		if err = rows.Scan(&client, &sessionID, &document.eventAt, &document.kind, &document.text); err != nil {
			return nil, err
		}
		key := client + "\x00" + sessionID
		out[key] = append(out[key], document)
	}
	return out, rows.Err()
}

func visibleDocumentChanges(before, after map[string][]visibleDocument) (changed, removed int) {
	keys := make(map[string]bool, len(before)+len(after))
	for key := range before {
		keys[key] = true
	}
	for key := range after {
		keys[key] = true
	}
	for key := range keys {
		keyChanged, keyRemoved := logicalDocumentChanges(before[key], after[key])
		changed += keyChanged
		removed += keyRemoved
	}
	return changed, removed
}

type documentChangeCount struct {
	changed int
	removed int
}

func logicalDocumentChanges(before, after []visibleDocument) (changed, removed int) {
	before, after = trimCommonDocumentWindow(before, after)
	if len(before) == 0 {
		return len(after), 0
	}
	if len(after) == 0 {
		return 0, len(before)
	}
	previous := make([]documentChangeCount, len(after)+1)
	current := make([]documentChangeCount, len(after)+1)
	for index := 1; index <= len(after); index++ {
		previous[index].changed = index
	}
	for beforeIndex, oldDocument := range before {
		current[0] = documentChangeCount{removed: beforeIndex + 1}
		for afterIndex, newDocument := range after {
			if oldDocument == newDocument {
				current[afterIndex+1] = previous[afterIndex]
				continue
			}
			replaced := previous[afterIndex]
			replaced.changed++
			inserted := current[afterIndex]
			inserted.changed++
			deleted := previous[afterIndex+1]
			deleted.removed++
			current[afterIndex+1] = bestDocumentChange(replaced, inserted, deleted)
		}
		previous, current = current, previous
	}
	result := previous[len(after)]
	return result.changed, result.removed
}

func trimCommonDocumentWindow(before, after []visibleDocument) ([]visibleDocument, []visibleDocument) {
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	before, after = before[prefix:], after[prefix:]
	suffix := 0
	for suffix < len(before) && suffix < len(after) && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	return before[:len(before)-suffix], after[:len(after)-suffix]
}

func bestDocumentChange(candidates ...documentChangeCount) documentChangeCount {
	// Equal-cost rewrites prefer update semantics over a remove-plus-add split.
	best := candidates[0]
	for _, candidate := range candidates[1:] {
		candidateTotal := candidate.changed + candidate.removed
		bestTotal := best.changed + best.removed
		if candidateTotal < bestTotal || (candidateTotal == bestTotal && candidate.removed < best.removed) {
			best = candidate
		}
	}
	return best
}
func prefixHash(path string, limit int64) (string, error) {
	return prefixHashWithMetrics(path, limit, nil)
}

// prefixHashWithMetrics counts the anchor read as verification I/O.
func prefixHashWithMetrics(path string, limit int64, metrics *ingest.Metrics) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if limit > 4096 {
		limit = 4096
	}
	buf := make([]byte, limit)
	n, err := metrics.MeasureRead(readset.Reader(f, "session", path, "prefix_verify", "head_anchor"), ingest.ReadVerification).Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	sum := sha256.Sum256(buf[:n])
	return fmt.Sprintf("%x", sum[:]), nil
}
func fileIdentity(info fs.FileInfo) (string, error) {
	identity, _, stable := ingest.FileGeneration(info)
	if !stable {
		return "", errors.New("unsupported file identity")
	}
	return identity, nil
}

// Context belongs to the source cursor, including excluded sessions. Deriving
// it from the visible index loses both the last ID and cwd provenance.
type parserContext struct {
	FormatID string `json:"format_id,omitempty"`
	Metadata
	ProjectPriority int `json:"project_priority"`
	// Multi records that the source holds more than one session. Its context
	// is the tail session's, which an append may extend only while it stays in
	// that session: an earlier session reappearing needs its earlier metadata.
	Multi          bool   `json:"multi,omitempty"`
	CodexTreeOwner string `json:"codex_tree_owner,omitempty"`
}

func parserContextMulti(encoded string) bool {
	var value parserContext
	return json.Unmarshal([]byte(encoded), &value) == nil && value.Multi
}

func sessionFormat(encoded string) string {
	var value parserContext
	_ = json.Unmarshal([]byte(encoded), &value)
	return value.FormatID
}

func decodeParserContext(encoded string) Metadata {
	var value parserContext
	if json.Unmarshal([]byte(encoded), &value) != nil {
		return Metadata{}
	}
	value.Metadata.projectPriority = value.ProjectPriority
	value.Metadata.codexTreeOwner = value.CodexTreeOwner
	return value.Metadata
}

func canAppendSession(ctx context.Context, executor sessionExecutor, state sourceState, client string) (bool, error) {
	seed := decodeParserContext(state.parserContext)
	if seed.SessionID == "" || seed.Client != client {
		return false, nil
	}
	// Eligibility describes the previous projection, before a possible rename.
	seed.SourcePath = state.path
	if seed.Project == "" {
		seed.Project = fallbackProject(client, state.path)
	}
	// Excluded sources did not publish their earlier documents. A stronger late
	// cwd can make them eligible, so retain a full replay range for those sources.
	isExcluded, err := excluded(ctx, executor, seed)
	return !isExcluded, err
}

func parsePreparedStream(ctx context.Context, client, path string, stream ingest.Stream, offset int64, previous []byte, contextMeta *Metadata) ([]Result, []byte, error) {
	start := offset - int64(len(previous))
	// A stream that starts after the required record cannot replace it.
	if start < 0 || start < stream.Start || offset > stream.Source.Size {
		return nil, nil, ingest.ErrSourceChanged
	}
	reducer := newSourceReducer(client, path, *contextMeta)
	for batch := range stream.Batches {
		for _, record := range batch.Records {
			if record.Offset >= start {
				reducer.consume(record)
			}
		}
	}
	tail, err := stream.Wait(ctx)
	if err != nil {
		return nil, nil, err
	}
	return reducer.results(contextMeta), tail, nil
}

type sourceReducer struct {
	recognition  ingest.Recognition
	client, path string
	byID         map[string]*Result
	seed         Metadata
	currentID    string
	treeOwner    string
}

func newSourceReducer(client, path string, seed Metadata) *sourceReducer {
	return &sourceReducer{recognition: ingest.NewRecognition(client, ingest.DomainSession), client: client, path: path, seed: seed, currentID: seed.SessionID, treeOwner: seed.codexTreeOwner, byID: map[string]*Result{}}
}

func (r *sourceReducer) consume(record ingest.Record) {
	if record.Malformed {
		return
	}
	r.recognition.Observe(record.Value)
	id, doc, meta := extract(r.client, record.Value, r.currentID)
	if id != "" {
		r.currentID = id
	} else {
		id = r.currentID
	}
	if id == "" {
		return
	}
	if doc.Kind == "" {
		doc = fixtureDocument(r.client, id, record.Value)
	}
	if doc.SessionID == "" && doc.Kind != "" {
		doc.SessionID = id
	}
	meta.SessionID = id
	observeTreeOwner(r.client, record.Value, &r.treeOwner, &meta)
	result := r.byID[id]
	if result == nil {
		result = &Result{Metadata: Metadata{Client: r.client, SessionID: id, SourcePath: r.path}}
		if id == r.seed.SessionID {
			mergeMeta(&result.Metadata, r.seed)
		}
		r.byID[id] = result
	}
	mergeMeta(&result.Metadata, meta)
	if doc.Kind != "" {
		result.Documents = append(result.Documents, doc)
	}
}

func (r *sourceReducer) results(contextMeta *Metadata) []Result {
	if last := r.byID[r.currentID]; last != nil {
		*contextMeta = last.Metadata
		contextMeta.codexTreeOwner = r.treeOwner
	}
	contextMeta.recognition = r.recognition
	fillProjects(r.client, r.path, r.byID)
	out := make([]Result, 0, len(r.byID))
	for _, result := range r.byID {
		out = append(out, *result)
	}
	return out
}

// parseRange consumes only complete JSONL records. The unterminated suffix is
// returned byte-for-byte so a later append resumes without indexing partial text.
func parseRange(ctx context.Context, client, path string, offset int64, previous []byte, initial ...*Metadata) ([]Result, []byte, error) {
	return parseRangeWithMetrics(ctx, client, path, offset, previous, nil, initial...)
}

// parseRangeWithMetrics counts the body read as a plain stream.
func parseRangeWithMetrics(ctx context.Context, client, path string, offset int64, previous []byte, metrics *ingest.Metrics, initial ...*Metadata) ([]Result, []byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return nil, nil, err
	}
	contents, err := io.ReadAll(metrics.MeasureRead(readset.Body(ctx, f, path, offset, false, metrics != nil, ""), ingest.ReadPlain))
	if err != nil {
		return nil, nil, err
	}
	return parseContents(client, path, contents, previous, initial...)
}

// parseCapturedRange parses only [offset,end) of a bounded source and binds
// the digest of the bytes it read to generation, observed before the read.
func parseCapturedRange(ctx context.Context, client string, generation ingest.Source, offset, end int64, previous []byte, meta *Metadata) ([]Result, []byte, ingest.RangeProof, error) {
	return parseCapturedRangeWithMetrics(ctx, client, generation, offset, end, previous, meta, nil)
}

func parseCapturedRangeWithMetrics(ctx context.Context, client string, generation ingest.Source, offset, end int64, previous []byte, meta *Metadata, metrics *ingest.Metrics) ([]Result, []byte, ingest.RangeProof, error) {
	return parseCapturedRangeAs(ctx, client, generation, offset, end, previous, meta, metrics, ingest.ReadPlain)
}

// parseCapturedRangeAs counts the read as kind: a body read, or a replay
// that only proves an accepted range.
func parseCapturedRangeAs(ctx context.Context, client string, generation ingest.Source, offset, end int64, previous []byte, meta *Metadata, metrics *ingest.Metrics, kind ingest.ReadKind) ([]Result, []byte, ingest.RangeProof, error) {
	f, err := os.Open(generation.Path)
	if err != nil {
		return nil, nil, ingest.RangeProof{}, err
	}
	defer f.Close()
	contents := make([]byte, end-offset)
	body := readset.Body(ctx, io.NewSectionReader(f, offset, end-offset), generation.Path, offset, false, metrics != nil, "")
	if _, err = io.ReadFull(metrics.MeasureRead(body, kind), contents); err != nil {
		return nil, nil, ingest.RangeProof{}, ingest.ErrSourceChanged
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, ingest.RangeProof{}, err
	}
	proof := ingest.RangeProof{Generation: generation, Start: offset, End: end, Digest: sha256.Sum256(contents)}
	results, partial, err := parseContents(client, generation.Path, contents, previous, meta)
	return results, partial, proof, err
}

func parseContents(client, path string, contents, previous []byte, initial ...*Metadata) ([]Result, []byte, error) {
	data := append(append([]byte(nil), previous...), contents...)
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 {
		return nil, data, nil
	}
	complete, partial := data[:last+1], append([]byte(nil), data[last+1:]...)
	var seed Metadata
	if len(initial) > 0 {
		seed = *initial[0]
	}
	reducer := newSourceReducer(client, filepath.Clean(path), seed)
	for _, line := range bytes.Split(complete, []byte{'\n'}) {
		var value map[string]any
		if len(line) != 0 && json.Unmarshal(line, &value) == nil {
			reducer.consume(ingest.Record{Value: value})
		}
	}
	if len(initial) > 0 {
		return reducer.results(initial[0]), partial, nil
	}
	return reducer.results(&seed), partial, nil
}

func parseFile(client, path string) ([]Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	byID := map[string]*Result{}
	scanner := bufio.NewScanner(readset.Reader(f, "session", path, "parse", "parse_file"))
	scanner.Buffer(make([]byte, 4096), 8<<20)
	currentID := ""
	for scanner.Scan() {
		var v map[string]any
		if json.Unmarshal(scanner.Bytes(), &v) != nil {
			continue
		}
		id, doc, meta := extract(client, v, currentID)
		if id != "" {
			currentID = id
		}
		if id == "" {
			id = currentID
		}
		if id == "" {
			continue
		}
		if doc.Kind == "" {
			doc = fixtureDocument(client, id, v)
		}
		if doc.SessionID == "" && doc.Kind != "" {
			doc.SessionID = id
		}
		meta.SessionID = id
		r := byID[id]
		if r == nil {
			r = &Result{Metadata: Metadata{Client: client, SessionID: id, SourcePath: filepath.Clean(path)}}
			byID[id] = r
		}
		mergeMeta(&r.Metadata, meta)
		if doc.Kind != "" {
			r.Documents = append(r.Documents, doc)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	fillProjects(client, path, byID)
	out := make([]Result, 0, len(byID))
	for _, r := range byID {
		out = append(out, *r)
	}
	return out, nil
}
func fixtureDocument(client, id string, v map[string]any) Document {
	if client != "codex" {
		return Document{}
	}
	p, _ := v["payload"].(map[string]any)
	switch str(v["type"]) {
	case "visible_user_prompt":
		d, _ := ApprovedDocument(client, id, "user_prompt", str(p["text"]))
		d.EventAt = normalizedEventAt(str(v["timestamp"]), str(p["timestamp"]))
		return d
	case "visible_assistant_final":
		d, _ := ApprovedDocument(client, id, "assistant_final", str(p["text"]))
		d.EventAt = normalizedEventAt(str(v["timestamp"]), str(p["timestamp"]))
		return d
	}
	return Document{}
}
func extract(client string, v map[string]any, currentID string) (string, Document, Metadata) {
	if client == "codex" {
		return extractCodex(v, currentID)
	}
	return extractClaude(v, currentID)
}
func extractCodex(v map[string]any, fallback ...string) (string, Document, Metadata) {
	p, _ := v["payload"].(map[string]any)
	typ, _ := v["type"].(string)
	id := ""
	if typ == "session_meta" {
		id = str(p["id"])
	}
	if id == "" {
		id = str(p["session_id"])
	}
	if id == "" {
		id = str(v["session_id"])
	}
	if id == "" {
		id = str(v["sessionId"])
	}
	if id == "" && len(fallback) > 0 {
		id = fallback[0]
	}
	if canonical := ingest.CodexThreadID(id); canonical != "" {
		id = canonical
	}
	m := meta("codex", id, p, v)
	m.facts = codexFacts(typ, p)
	if typ == "session_meta" {
		m.parentID = codexParent(id, p)
	}
	// Explicit fixture protocol is intentionally accepted as an adapter contract.
	if typ == "visible_user_prompt" {
		d, _ := ApprovedDocument("codex", id, "user_prompt", str(p["text"]))
		d.EventAt = normalizedEventAt(str(v["timestamp"]), str(p["timestamp"]))
		return id, d, m
	}
	if typ == "visible_assistant_final" {
		d, _ := ApprovedDocument("codex", id, "assistant_final", str(p["text"]))
		d.EventAt = normalizedEventAt(str(v["timestamp"]), str(p["timestamp"]))
		return id, d, m
	}
	// Real record allowlist: response_item/message with exactly text content.
	if typ != "response_item" {
		return id, Document{}, m
	}
	item, _ := p["item"].(map[string]any)
	if item == nil {
		item = p
	}
	if str(item["type"]) != "message" {
		return id, Document{}, m
	}
	role := str(item["role"])
	if role != "user" && role != "assistant" {
		return id, Document{}, m
	}
	text, ok := textContent(item["content"], map[string]string{"user": "input_text", "assistant": "output_text"}[role])
	if !ok {
		return id, Document{}, m
	}
	if role == "user" && m.Project == "" {
		m.Project = environmentProject(text)
	}
	kind := "user_prompt"
	if role == "assistant" {
		kind = "assistant_final"
	}
	d, _ := ApprovedDocument("codex", id, kind, text)
	d.EventAt = normalizedEventAt(str(v["timestamp"]), str(p["timestamp"]))
	return id, d, m
}
func extractClaude(v map[string]any, fallback ...string) (string, Document, Metadata) {
	typ := str(v["type"])
	id := str(v["sessionId"])
	if id == "" {
		id = str(v["session_id"])
	}
	if id == "" && len(fallback) > 0 {
		id = fallback[0]
	}
	m := meta("claude", id, v, v)
	m.facts = claudeFacts(typ, v)
	m.customTitle, m.aiTitle = claudeTitles(v)
	if typ != "user" && typ != "assistant" {
		return id, Document{}, m
	}
	msg, _ := v["message"].(map[string]any)
	if typ == "assistant" && m.Model == "" {
		m.Model = str(msg["model"])
	}
	if msg == nil {
		return id, Document{}, m
	}
	var text string
	var ok bool
	if typ == "user" {
		text, ok = msg["content"].(string)
	} else {
		text, ok = textContent(msg["content"], "text")
	}
	if !ok {
		return id, Document{}, m
	}
	kind := "user_prompt"
	if typ == "assistant" {
		kind = "assistant_final"
	}
	d, _ := ApprovedDocument("claude", id, kind, text)
	d.EventAt = normalizedEventAt(str(v["timestamp"]))
	return id, d, m
}

func normalizedEventAt(values ...string) string {
	for _, value := range values {
		at, err := time.Parse(time.RFC3339Nano, value)
		if err == nil {
			return at.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}
func textContent(raw any, want string) (string, bool) {
	if s, ok := raw.(string); ok && want == "input_text" {
		return s, true
	}
	a, ok := raw.([]any)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, x := range a {
		m, ok := x.(map[string]any)
		if !ok || str(m["type"]) != want {
			return "", false
		}
		t := str(m["text"])
		if t == "" {
			return "", false
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(t)
	}
	return b.String(), b.Len() > 0
}
func meta(client, id string, a, b map[string]any) Metadata {
	project := first(str(a["cwd"]), str(b["cwd"]))
	priority := 2
	if project == "" {
		project, priority = first(str(a["project"]), str(b["project"])), 1
	}
	return Metadata{Client: client, SessionID: id, Project: NormalizeProject(project), projectPriority: priority, Model: first(str(a["model"]), str(b["model"])), FirstAt: first(str(a["timestamp"]), str(b["timestamp"])), LastAt: first(str(a["timestamp"]), str(b["timestamp"]))}
}
func first(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
func str(v any) string { s, _ := v.(string); return s }

// NormalizeProject returns the project identity stored for a client session.
func NormalizeProject(v string) string {
	if v == "" {
		return ""
	}
	return filepath.Clean(v)
}
func mergeMeta(dst *Metadata, src Metadata) {
	if src.Project != "" && (dst.Project == "" || src.projectPriority > dst.projectPriority) {
		dst.Project = src.Project
		dst.projectPriority = src.projectPriority
	}
	if dst.Model == "" {
		dst.Model = src.Model
	}
	dst.FirstAt = earliestTime(dst.FirstAt, src.FirstAt)
	dst.facts |= src.facts
	if src.facts&FactCodexTreeParent != 0 {
		dst.parentID = src.parentID
	} else {
		dst.parentID = first(dst.parentID, src.parentID)
	}
	dst.customTitle, dst.aiTitle = first(src.customTitle, dst.customTitle), first(src.aiTitle, dst.aiTitle)
	if src.LastAt > dst.LastAt {
		dst.LastAt = src.LastAt
	}
}

// earliestTime ignores records without a timestamp: an unknown time is never
// earlier than a known one.
func earliestTime(a, b string) string {
	if a == "" || (b != "" && b < a) {
		return b
	}
	return a
}

func replace(ctx context.Context, db *sql.DB, r Result) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = replaceExec(ctx, tx, r); err != nil {
		return err
	}
	return tx.Commit()
}
func replaceExec(ctx context.Context, executor sessionExecutor, r Result) error {
	if _, err := executor.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE source_path=? AND client=? AND session_id=?", r.SourcePath, r.Client, r.SessionID); err != nil {
		return err
	}
	return insertResult(ctx, executor, r)
}
func insertResult(ctx context.Context, executor sessionExecutor, r Result) error {
	if err := insertDocuments(ctx, executor, r.SourcePath, r.Documents); err != nil {
		return err
	}
	// Native timestamps are canonical UTC. Dropping the suffix makes a
	// whole second sort before its fractional instants, at full precision.
	_, err := executor.ExecContext(ctx, `INSERT INTO session_metadata(source_path,client,session_id,project,model,parser_version,first_at,last_at,record_facts,parent_id,custom_title,ai_title)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source_path,client,session_id) DO UPDATE SET
project_root=CASE WHEN excluded.project IN ('',session_metadata.project) THEN session_metadata.project_root ELSE '' END,
project=CASE WHEN excluded.project='' THEN session_metadata.project ELSE excluded.project END,
model=CASE WHEN excluded.model='' THEN session_metadata.model ELSE excluded.model END,
parser_version=excluded.parser_version,
first_at=CASE WHEN session_metadata.first_at='' OR (excluded.first_at<>'' AND
	CASE WHEN excluded.client='antigravity' THEN rtrim(excluded.first_at,'Z')<rtrim(session_metadata.first_at,'Z')
	ELSE excluded.first_at<session_metadata.first_at END) THEN excluded.first_at ELSE session_metadata.first_at END,
last_at=CASE WHEN
	CASE WHEN excluded.client='antigravity' THEN rtrim(excluded.last_at,'Z')>rtrim(session_metadata.last_at,'Z')
	ELSE excluded.last_at>session_metadata.last_at END THEN excluded.last_at ELSE session_metadata.last_at END,
record_facts=(session_metadata.record_facts|(excluded.record_facts&~1)) &
	CASE WHEN excluded.project IN ('',session_metadata.project) THEN -1 ELSE ~? END,
parent_id=CASE WHEN (excluded.record_facts&?)<>0 OR session_metadata.parent_id='' THEN excluded.parent_id ELSE session_metadata.parent_id END,
custom_title=CASE WHEN excluded.custom_title='' THEN session_metadata.custom_title ELSE excluded.custom_title END,
ai_title=CASE WHEN excluded.ai_title='' THEN session_metadata.ai_title ELSE excluded.ai_title END`,
		r.SourcePath, r.Client, r.SessionID, r.Project, r.Model, sourceParserVersion(r.Client), r.FirstAt, r.LastAt,
		int64(r.facts|FactsComplete), r.parentID, r.customTitle, r.aiTitle, int64(FactProjectWorktree), int64(FactCodexTreeParent))
	return err
}

// searchTextChanged prefixes every statement that deletes or rewrites
// session_documents rows; inserts go through insertDocuments.
const searchTextChanged = "UPDATE serving_generation SET revision=revision+1 WHERE singleton=1; "

// MarkSearchTextChanged advances the session serving revision after a write
// to session_documents. Searchable text is a selection input, so every such
// write must move the revision in its own transaction; the FTS5 content table
// cannot carry a trigger for it (see the store's serving storage).
func MarkSearchTextChanged(ctx context.Context, executor sessionExecutor) error {
	_, err := executor.ExecContext(ctx, strings.TrimSuffix(searchTextChanged, "; "))
	return err
}

func insertDocuments(ctx context.Context, executor sessionExecutor, sourcePath string, documents []Document) error {
	if len(documents) > 0 {
		if err := MarkSearchTextChanged(ctx, executor); err != nil {
			return err
		}
	}
	for start := 0; start < len(documents); {
		end, bytes := start, 0
		for end < len(documents) && end-start < 64 && (end == start || bytes+len(documents[end].Text) <= 1<<20) {
			bytes += len(documents[end].Text)
			end++
		}
		args := make([]any, 0, (end-start)*6)
		for _, d := range documents[start:end] {
			args = append(args, sourcePath, d.Client, d.SessionID, d.EventAt, d.Kind, d.Text)
		}
		query := "INSERT INTO session_documents(source_path,client,session_id,event_at,kind,text) VALUES" + strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?),", end-start), ",")
		if _, err := executor.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		start = end
	}
	return nil
}

func ReplaceDocuments(ctx context.Context, db *sql.DB, client, sessionID string, docs []Document) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES(?,?,?,?,?,?,?,?,?,?)", replaceDocumentsSourcePath, replaceDocumentsSourceIdentity, 0, []byte{}, 0, 0, "", 1, ParserVersion, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if err = replaceExec(ctx, tx, Result{Metadata: Metadata{Client: client, SessionID: sessionID, SourcePath: replaceDocumentsSourcePath}, Documents: docs}); err != nil {
		return err
	}
	return tx.Commit()
}
func Search(ctx context.Context, db *sql.DB, query string) ([]Document, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("search query is required")
	}
	return searchDocuments(ctx, db, query)
}

// The stored UTC RFC3339Nano values sort chronologically without the final Z,
// including a whole second and fractional times of different lengths.
const searchSQL = `WITH visible AS (SELECT m.source_path,m.client,m.session_id,row_number() OVER (PARTITION BY m.client,m.session_id ORDER BY s.priority DESC,m.source_path) AS n FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path)
SELECT d.client,d.session_id,d.event_at,d.kind,d.text FROM session_documents d JOIN visible v ON v.source_path=d.source_path AND v.client=d.client AND v.session_id=d.session_id
WHERE v.n=1 AND session_documents MATCH ?
ORDER BY CASE WHEN d.event_at='' THEN 1 ELSE 0 END,rtrim(d.event_at,'Z') DESC,d.client,d.session_id,d.rowid`

// List returns every visible session, newest first. Project labels are set by
// ResolveProjects.
func List(ctx context.Context, db *sql.DB) ([]Metadata, error) {
	return metadataRows(ctx, db, "")
}
func Show(ctx context.Context, db *sql.DB, client, id string) (Result, error) {
	return ShowWithActivity(ctx, db, client, id, false)
}

// ShowMetadata returns the selected authoritative source metadata for one session.
func ShowMetadata(ctx context.Context, db *sql.DB, client, id string) (Metadata, error) {
	values, err := metadataRows(ctx, db, "WHERE m.client=? AND m.session_id=?", client, id)
	if err != nil {
		return Metadata{}, err
	}
	if len(values) == 0 {
		return Metadata{}, sql.ErrNoRows
	}
	return values[0], nil
}

// DocumentsPage returns a deterministic selected-source page without retaining
// off-page approved document text.
func DocumentsPage(ctx context.Context, db *sql.DB, metadata Metadata, page, limit int, all bool) ([]Document, Pagination, error) {
	if page < 1 || limit < 1 || limit > MaxPageLimit {
		return nil, Pagination{}, fmt.Errorf("page must be positive and limit must be between 1 and %d", MaxPageLimit)
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_documents WHERE source_path=? AND client=? AND session_id=?`, metadata.SourcePath, metadata.Client, metadata.SessionID).Scan(&total); err != nil {
		return nil, Pagination{}, err
	}
	pagination := Pagination{Page: page, Limit: limit, Total: total}
	offset, queryLimit := 0, limit
	if all {
		pagination.Page, pagination.Limit = 1, total
		queryLimit = total
	} else {
		if page-1 > total/limit {
			return []Document{}, pagination, nil
		}
		offset = (page - 1) * limit
	}
	if total == 0 {
		return []Document{}, pagination, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT client,session_id,event_at,kind,text FROM session_documents WHERE source_path=? AND client=? AND session_id=? ORDER BY rowid LIMIT ? OFFSET ?`, metadata.SourcePath, metadata.Client, metadata.SessionID, queryLimit, offset)
	if err != nil {
		return nil, Pagination{}, err
	}
	defer rows.Close()
	documents := make([]Document, 0, queryLimit)
	for rows.Next() {
		var document Document
		if err := rows.Scan(&document.Client, &document.SessionID, &document.EventAt, &document.Kind, &document.Text); err != nil {
			return nil, Pagination{}, err
		}
		documents = append(documents, document)
	}
	if err := rows.Err(); err != nil {
		return nil, Pagination{}, err
	}
	pagination.Shown = len(documents)
	pagination.HasMore = offset+len(documents) < total
	if pagination.HasMore {
		pagination.NextPage = page + 1
	}
	return documents, pagination, nil
}

func ShowWithActivity(ctx context.Context, db *sql.DB, client, id string, includeActivity bool) (Result, error) {
	var r Result
	metadata, err := ShowMetadata(ctx, db, client, id)
	if err != nil {
		return r, err
	}
	r.Metadata = metadata
	docs, err := db.QueryContext(ctx, "SELECT client,session_id,kind,text FROM session_documents WHERE source_path=? AND client=? AND session_id=? ORDER BY rowid", r.SourcePath, client, id)
	if err != nil {
		return r, err
	}
	defer docs.Close()
	for docs.Next() {
		var d Document
		if err = docs.Scan(&d.Client, &d.SessionID, &d.Kind, &d.Text); err != nil {
			return r, err
		}
		r.Documents = append(r.Documents, d)
	}
	if err = docs.Err(); err != nil {
		return r, err
	}
	// Native activity is reduced during ingestion into the core database.
	if includeActivity && client != ingest.Antigravity && !IsTelemetrySource(r.SourcePath) {
		r.Activity, err = activity.ReadDetails(r.SourcePath, client, id)
		if err == nil {
			r.ActivitySummary = SummarizeActivity(r.Activity)
		}
	}
	return r, err
}
func Exclude(ctx context.Context, db *sql.DB, kind, value string) error {
	if kind != "project" && kind != "path" && kind != "session" && kind != "client" {
		return errors.New("exclusion kind must be project, path, session, or client")
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("exclusion value is required")
	}
	if kind == "project" || kind == "path" {
		value = filepath.Clean(value)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO session_exclusions(kind,value) VALUES(?,?)", kind, value); err != nil {
		return err
	}
	// Exclusion retains the local prefix but removes the owning projection.
	column := map[string]string{"project": "project", "path": "source_path", "session": "session_id", "client": "client"}[kind]
	if _, err = tx.ExecContext(ctx, `UPDATE session_sources SET antigravity_proof=NULL
 WHERE antigravity_proof IS NOT NULL AND source_path IN (SELECT source_path FROM session_metadata WHERE `+column+`=?)`, value); err != nil {
		return err
	}
	switch kind {
	case "project":
		_, err = tx.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE (source_path,client,session_id) IN (SELECT source_path,client,session_id FROM session_metadata WHERE project=?)", value)
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM session_metadata WHERE project=?", value)
		}
	case "path":
		_, err = tx.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE source_path=?", value)
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM session_metadata WHERE source_path=?", value)
		}
	case "session":
		_, err = tx.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE session_id=?", value)
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM session_metadata WHERE session_id=?", value)
		}
	case "client":
		_, err = tx.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents WHERE client=?", value)
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM session_metadata WHERE client=?", value)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ExclusionSettled reports, without writing, that Exclude would change nothing.
func ExclusionSettled(ctx context.Context, db *sql.DB, kind, value string) (settled bool, err error) {
	column := map[string]string{"project": "project", "path": "source_path", "session": "session_id", "client": "client"}[kind]
	if column == "" {
		return false, nil
	}
	if kind == "project" || kind == "path" {
		value = filepath.Clean(value)
	}
	query := `SELECT EXISTS(SELECT 1 FROM session_exclusions WHERE kind=? AND value=?) AND NOT EXISTS(SELECT 1 FROM session_metadata WHERE ` + column + `=?)`
	args := []any{kind, value, value}
	if kind != "project" { // Documents name no project of their own.
		query += ` AND NOT EXISTS(SELECT 1 FROM session_documents WHERE ` + column + `=?)`
		args = append(args, value)
	}
	err = db.QueryRowContext(ctx, query, args...).Scan(&settled)
	return settled, err
}

func excluded(ctx context.Context, executor sessionExecutor, m Metadata) (bool, error) {
	rows, err := executor.QueryContext(ctx, "SELECT kind,value FROM session_exclusions")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return false, err
		}
		if (k == "project" && m.Project == v) || (k == "path" && m.SourcePath == v) || (k == "session" && m.SessionID == v) || (k == "client" && m.Client == v) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ErrRebuildUnverified means the entire rebuild stopped before changing the index.
var ErrRebuildUnverified = errors.New("session rebuild requires a verified connection for Antigravity")

func Rebuild(ctx context.Context, db *sql.DB, home string) (ScanResult, error) {
	return RebuildWithOptions(ctx, db, home, ScanOptions{})
}

// RebuildWithOptions replaces the rebuildable session index with optional
// aggregate progress reporting. Every source is read again. A source that
// cannot be read keeps its indexed documents, the others are replaced, and the
// result carries the source failures as its error.
func RebuildWithOptions(ctx context.Context, db *sql.DB, home string, options ScanOptions) (ScanResult, error) {
	if options.Progress != nil {
		options.Progress.Start()
		defer options.Progress.Stop()
	}
	if options.missingFailureCache() {
		return ScanResult{}, store.ErrAntigravityProofUnavailable
	}
	w := sessionWriter{ctx: ctx, db: db, round: options.ProofRound, failures: options.Failures, home: home}
	if err := w.begin(); err != nil {
		return ScanResult{}, err
	}
	defer w.abort()
	tx := w.tx
	paths, err := sessionSources(home, options.PreparedSources)
	if err != nil {
		return ScanResult{}, err
	}
	if w.unverified() {
		if err := refuseUnverifiedRebuild(ctx, tx, paths); err != nil {
			return ScanResult{}, err
		}
	}
	if w.publication != nil {
		// DELETE also revokes checkpoints for no-longer-discovered sources.
		rows, err := tx.QueryContext(ctx, "SELECT source_path FROM session_sources WHERE "+nativeSessionCheckpointSQL)
		if err != nil {
			return ScanResult{}, err
		}
		for rows.Next() {
			var path string
			if err = rows.Scan(&path); err == nil {
				err = w.mark(path)
			}
			if err != nil {
				rows.Close()
				return ScanResult{}, err
			}
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return ScanResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, searchTextChanged+"DELETE FROM session_documents; DELETE FROM session_metadata; DELETE FROM session_sources; DELETE FROM session_fact_progress"); err != nil {
		return ScanResult{}, err
	}
	var sourceErrors error
	rebuilt, unread := map[string]bool{}, map[string]bool{}
	var retry []string
	result, err := scan(ctx, tx, paths, options.Progress,
		func(src source) (bool, int, error) {
			if src.native.SummaryOnly() {
				prior, _, err := loadSource(ctx, db, src.path)
				if err != nil {
					return false, 0, err
				}
				src.rebuildPriorIdentity = prior.identity
			}
			var changed bool
			var documents int
			err := options.Failures.KnownFormatFailure(src.observed(), ingest.DomainSession)
			if err == nil {
				changed, documents, err = scanSourceExecWithCoordinator(ctx, tx, src, options.Coordinator, &w)
			}
			if errors.Is(err, errUndecidedGeneration) {
				// Not rebuilt: the previous index of this source is kept.
				return false, 0, nil
			}
			if err != nil {
				w.rememberAfterWrite(src.observed(), err)
			}
			if ctx.Err() == nil && ingest.IsSourceReadError(err) {
				if options.Failures != nil {
					// Remember classifies persistent content errors in place.
					// Decide replay inside the rebuild without publishing to
					// the live cache until the transaction ends.
					ingest.NewFailureCache(nil).Remember(src.observed(), err, home, false)
				}
				sourceErrors = errors.Join(sourceErrors, err)
				unread[filepath.Clean(src.path)] = true
				if ingest.NeedsRetry(err) {
					retry = append(retry, filepath.Clean(src.path))
				}
				return false, 0, nil
			}
			if err == nil {
				rebuilt[filepath.Clean(src.path)] = true
			}
			return changed, documents, err
		},
		func(map[string]bool) error { return nil },
	)
	if err != nil {
		return result, err
	}
	// The index before this transaction still holds the sources to keep.
	var nativeRemovals, unconfirmedRemovals []string
	kept, err := fileSourcePaths(ctx, db, func(path string, _ bool) bool {
		keep := unread[path] || !rebuilt[path] && !ingest.DiscoveredSourceGone(home, path, unread, os.Stat)
		if !unread[path] && !rebuilt[path] && ingest.SourceClient(home, path) == ingest.Antigravity {
			if keep {
				unconfirmedRemovals = append(unconfirmedRemovals, path)
			} else {
				nativeRemovals = append(nativeRemovals, path)
			}
		}
		return keep
	})
	if err != nil {
		return result, err
	}
	var proof *ingest.AntigravityDeletionProof
	if len(nativeRemovals) > 0 {
		proof = ingest.CaptureAntigravityDeletion(home)
	}
	if err = keepRebuiltBirths(ctx, db, tx, rebuilt); err != nil {
		return result, err
	}
	if err = restoreSources(ctx, db, tx, kept); err != nil {
		return result, err
	}
	if err = replaySources(ctx, tx, retry); err != nil {
		return result, err
	}
	if _, err = store.MintSessionIndexEpoch(ctx, tx); err != nil {
		return ScanResult{}, err
	}
	if err = proof.Validate(nativeRemovals); err == nil {
		err = w.commit()
	}
	if err != nil {
		w.abort()
		if ingest.IsSourceReadError(err) {
			for _, path := range append(unconfirmedRemovals, nativeRemovals...) {
				options.Failures.PreserveUnconfirmedRemoval(path)
			}
		}
		return ScanResult{}, err
	}
	for _, path := range unconfirmedRemovals {
		options.Failures.PreserveUnconfirmedRemoval(path)
	}
	for _, path := range nativeRemovals {
		options.Failures.Clear(path)
	}
	for path := range rebuilt {
		options.Failures.Clear(path)
	}
	return result, sourceErrors
}

// Rebuild clears the whole index, so a native checkpoint or projection that
// discovery missed requires verification just as much as an incoming source.
func refuseUnverifiedRebuild(ctx context.Context, tx *sql.Tx, paths []source) error {
	refuse := func(src ingest.Source) error {
		return fmt.Errorf("%w: %w", ErrRebuildUnverified, ingest.SourceProofFailure(src, store.ErrAntigravityProofUnavailable))
	}
	for _, src := range paths {
		if src.client == ingest.Antigravity {
			return refuse(src.observed())
		}
	}
	var path string
	err := tx.QueryRowContext(ctx, `SELECT source_path FROM session_sources WHERE `+nativeSessionCheckpointSQL+`
UNION ALL SELECT source_path FROM session_metadata WHERE client=?
UNION ALL SELECT source_path FROM session_documents WHERE client=?
LIMIT 1`, ingest.Antigravity, ingest.Antigravity).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return refuse(ingest.Source{Path: path, Client: ingest.Antigravity})
}

// restoreSources copies the committed rows of paths into tx, which deleted them.
func restoreSources(ctx context.Context, db *sql.DB, tx *sql.Tx, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	pathSet, err := sourcePathSet(paths)
	if err != nil {
		return err
	}
	for _, table := range []struct{ name, columns string }{
		{"session_sources", "source_path,identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,priority,parser_version,scanned_at,parser_context"},
		{"session_metadata", "source_path,client,session_id,project,model,parser_version,first_at,last_at,record_facts,project_root,parent_id,custom_title,ai_title,previous_first_at"},
		{"session_documents", "source_path,client,session_id,event_at,kind,text"},
	} {
		if err := copyRows(ctx, db, tx, table.name, table.columns, pathSet); err != nil {
			return err
		}
	}
	return nil
}

// replaySources keeps the checkpoints of paths, which may still match their
// sources, from standing in for reading them in full.
func replaySources(ctx context.Context, tx *sql.Tx, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	pathSet, err := sourcePathSet(paths)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE session_sources SET parser_version=-1,antigravity_proof=NULL WHERE source_path IN "+sourcePathSetSQL, pathSet)
	return err
}

func copyRows(ctx context.Context, db *sql.DB, tx *sql.Tx, table, columns, pathSet string) error {
	rows, err := db.QueryContext(ctx, "SELECT "+columns+" FROM "+table+" WHERE source_path IN "+sourcePathSetSQL+" ORDER BY rowid", pathSet)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]any, strings.Count(columns, ",")+1)
	targets := make([]any, len(values))
	for index := range values {
		targets[index] = &values[index]
	}
	params := "?" + strings.Repeat(",?", len(values)-1)
	if table == "session_sources" {
		// A retained checkpoint protects this index but cannot authorize a peer.
		columns += ",antigravity_proof"
		params += ",NULL"
	}
	insert := "INSERT INTO " + table + "(" + columns + ") VALUES(" + params + ")"
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return err
		}
		for index, value := range values {
			if blob, ok := value.([]byte); ok && len(blob) == 0 {
				values[index] = []byte{} // An empty blob scans as nil bytes, which bind as NULL.
			}
		}
		if _, err := tx.ExecContext(ctx, insert, values...); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ScanCodexFixture remains a small test adapter for the explicit fixture
// protocol. Production callers use Scan, which discovers client source trees.
func ScanCodexFixture(ctx context.Context, db *sql.DB, path string) (int, error) {
	results, err := parseFile("codex", path)
	if err != nil {
		return 0, err
	}
	if len(results) == 0 {
		return 0, errors.New("missing session metadata")
	}
	n := 0
	clean := filepath.Clean(path)
	if _, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES(?,?,?,?,?,?,?,?,?,?)", clean, "fixture:"+clean, 0, []byte{}, 0, 0, "", 1, ParserVersion, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return 0, err
	}
	for _, r := range results {
		r.SourcePath = clean
		if err := replace(ctx, db, r); err != nil {
			return n, err
		}
		n += len(r.Documents)
	}
	return n, nil
}
