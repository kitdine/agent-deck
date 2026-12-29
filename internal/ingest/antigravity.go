package ingest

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
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/readset"
	_ "modernc.org/sqlite"
)

const Antigravity = platform.AntigravityClient
const antigravitySummaryIdentity = "summary"

var errAntigravitySummary = errors.New("unreadable Antigravity summary snapshot")
var errAntigravityTranscript = errors.New("unrecognized Antigravity transcript")

// AntigravitySummary carries allowlisted metadata for one logical conversation.
type AntigravitySummary struct {
	ID, Project, ProjectID, ParentID, AgentName, Title, Preview, Status string
	ModifiedAt, UserInputAt                                             string
	StepCount, NestingDepth                                             *int64
	BrainUpdate                                                         bool `json:",omitempty"`
}

type AntigravitySource struct {
	Summary     AntigravitySummary
	paths       platform.AntigravityPaths
	log         string
	summaries   map[string]Source
	logs        map[string]Source
	rejected    map[string]bool
	duplicates  []Source
	observation Source
	fallback    bool
	logsAbsent  bool
	// rewriteDeferred marks logs absent from every enumerated root while
	// another root failed: the rewrite waits for a round without failures.
	rewriteDeferred bool
}

func observeAntigravity(paths platform.AntigravityPaths, path string) (Source, error) {
	f, err := paths.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Source{}, nil
	}
	if err != nil {
		return Source{}, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return Source{}, err
	}
	return ObserveSource(Antigravity, path, 0, stat), nil
}

func validateAntigravityFiles(paths platform.AntigravityPaths, sources map[string]Source) error {
	for path, expected := range sources {
		current, err := observeAntigravity(paths, path)
		if err != nil || current != expected {
			return ErrSourceChanged
		}
	}
	return nil
}

func (a *AntigravitySource) validate() error {
	if err := validateAntigravityFiles(a.paths, a.summaries); err != nil {
		return err
	}
	for path, expected := range a.logs {
		current, err := observeAntigravity(a.paths, path)
		if (err != nil) != a.rejected[path] || current != expected {
			return ErrSourceChanged
		}
	}
	return nil
}

type antigravityCandidate struct {
	summary AntigravitySummary
	root    string
	family  string
}

// antigravityHeldIdentity marks a committed conversation kept only because a
// root-level problem recorded in the same discovery blocks its removal.
const antigravityHeldIdentity = "unreadable:held"

type antigravityError struct {
	text string
	err  error
}

func (e *antigravityError) Error() string { return e.text }
func (e *antigravityError) Unwrap() error { return e.err }

// errAntigravityHeld is the read error of a held conversation. Its retry is
// decided by the root-level record of the same round.
var errAntigravityHeld error = &antigravityError{"Antigravity conversation held behind an unreadable root", errAntigravitySummary}

// errAntigravityRewriteDeferred rejects a summary rewrite only because some
// root failed this round; the logs were absent from every enumerated root.
var errAntigravityRewriteDeferred error = &antigravityError{"Antigravity summary rewrite deferred by an unreadable root", ErrSourceChanged}

// antigravityRootError is a root-level enumeration problem. It never carries a
// filesystem path, and a stable problem is remembered until its state changes.
type antigravityRootError struct {
	err    error
	stable bool
}

func (e *antigravityRootError) Error() string { return e.err.Error() }
func (e *antigravityRootError) Unwrap() error { return e.err }

// antigravityRemembered reports a failure whose retry is bounded by the state of
// a root-level problem rather than repeated on every scan.
func antigravityRemembered(err error) bool {
	var root *antigravityRootError
	return errors.As(err, &root) && root.stable || errors.Is(err, errAntigravityHeld) || errors.Is(err, errAntigravityRewriteDeferred)
}

// antigravityRootRecords reports enumeration problems by record key, one record
// per key. The identity carries the categories, so the remembered generation
// changes with the kind of problem.
func antigravityRootRecords(enum platform.AntigravityRootEnumeration) []Source {
	byKey := make(map[string][]platform.AntigravityRootIssue)
	var keys []string
	for _, issue := range enum.Issues {
		if _, found := byKey[issue.RecordKey]; !found {
			keys = append(keys, issue.RecordKey)
		}
		byKey[issue.RecordKey] = append(byKey[issue.RecordKey], issue)
	}
	sources := make([]Source, 0, len(keys))
	for _, key := range keys {
		issues := byKey[key]
		stable, cause := true, issues[0].Err
		var categories []string
		for _, issue := range issues {
			if !issue.Stable && stable {
				stable, cause = false, issue.Err
			}
			if !slices.Contains(categories, issue.Category) {
				categories = append(categories, issue.Category)
			}
		}
		slices.Sort(categories)
		sources = append(sources, Source{Client: Antigravity, Path: key, Identity: "unreadable:" + strings.Join(categories, ","),
			ReadError: &antigravityRootError{err: cause, stable: stable}})
	}
	return sources
}

// antigravityRecordError removes the pathname that a file operation attached to
// a summary failure. A root-level record must not carry the real root path.
func antigravityRecordError(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func discoverAntigravity(ctx context.Context, home string, metrics *Metrics) []Source {
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || !filepath.IsAbs(home) {
			return nil
		}
		return []Source{antigravityUnreadable(filepath.Join(home, ".gemini"), err)}
	}
	enum := paths.EnumerateRoots()
	roots := enum.Roots
	nativeRoots := paths.Roots()
	sources := antigravityRootRecords(enum)
	// Any root problem keeps removals and summary rewrites for a later round.
	failed := len(enum.Issues) > 0 || enum.Truncated
	var nativeErr error
	failedACP := make(map[string]bool)
	observations := make(map[string]map[string]Source)
	candidates := make(map[string][]antigravityCandidate)
	for _, root := range roots {
		if ctx.Err() != nil {
			return nil
		}
		rows, observed, err := antigravitySummaries(ctx, paths, root, nativeRoots, metrics)
		if err != nil {
			failed = true
			if root.ACP {
				failedACP[root.Path] = true
				sources = append(sources, antigravityUnreadable(root.RecordKey, antigravityRecordError(err)))
			} else {
				nativeErr = err
				sources = append(sources, antigravityUnreadable(root.Path, err))
			}
			continue
		}
		if observations[root.Family] == nil {
			observations[root.Family] = make(map[string]Source)
		}
		for path, src := range observed {
			observations[root.Family][path] = src
		}
		for id, candidate := range rows {
			candidates[id] = append(candidates[id], candidate)
		}
	}
	// A summary row without a workspace borrows a project only within its family.
	projects := make(map[string]map[string]string)
	for _, rows := range candidates {
		for _, row := range rows {
			id, project := row.summary.ProjectID, row.summary.Project
			if id == "" || project == "" {
				continue
			}
			if projects[row.family] == nil {
				projects[row.family] = make(map[string]string)
			}
			if known, found := projects[row.family][id]; found && known != project {
				projects[row.family][id] = ""
			} else if !found {
				projects[row.family][id] = project
			}
		}
	}
	for id, rows := range candidates {
		logicalPath := platform.AntigravityLogPath(nativeRoots[0], id, platform.AntigravityPrimaryLog)
		native := &AntigravitySource{
			paths: paths, summaries: make(map[string]Source),
			logs: make(map[string]Source), rejected: make(map[string]bool),
		}
		byRoot := make(map[string]AntigravitySummary, len(rows))
		families := make(map[string]bool)
		for _, row := range rows {
			families[row.family] = true
			if _, found := byRoot[row.root]; !found {
				byRoot[row.root] = row.summary
			}
		}
		var readErr error
		var unverifiedReplica, nativeLog bool
	selection:
		for _, name := range []string{platform.AntigravityPrimaryLog, platform.AntigravityFullLog} {
			// A selected primary takes precedence over fallback logs, but an
			// openable fallback in a failed ACP root still counts as a replica.
			failedOnly := native.log != ""
			if failedOnly && len(failedACP) == 0 {
				break
			}
			for _, root := range roots {
				summary, admitted := byRoot[root.Path]
				nativeProbe := !admitted && !root.ACP && nativeErr != nil && native.log == ""
				failedProbe := !admitted && failedACP[root.Path]
				if !failedProbe && (failedOnly || !admitted && !nativeProbe) {
					continue
				}
				log := platform.AntigravityLogPath(root.Path, id, name)
				observed, err := observeAntigravity(paths, log)
				if nativeProbe && err != nil && !families[platform.AntigravityNativeFamily] {
					// A failed probe cannot establish a native copy for a
					// conversation listed only in ACP summaries.
					continue
				}
				if failedProbe {
					// A failed ACP summary may list this conversation. Only a
					// readable copy matters; an unknown result changes nothing.
					if err != nil || observed.Path == "" {
						continue
					}
					native.logs[log], native.rejected[log] = observed, false
					if native.log == "" {
						readErr = errAntigravitySummary
						break selection
					}
					unverifiedReplica = true
					continue
				}
				native.logs[log] = observed
				native.rejected[log] = err != nil
				if err == nil && observed.Path != "" {
					if !root.ACP {
						nativeLog = true
					}
					switch {
					case !admitted:
						// An unreadable native summary may refer to any native root.
						err = nativeErr
					case name == platform.AntigravityFullLog:
						var recognized bool
						recognized, err = checkAntigravityFallback(ctx, paths, observed, metrics)
						if err == nil && !recognized {
							readErr = errAntigravityTranscript
							unverifiedReplica = true
							continue
						}
					}
				}
				if err != nil {
					if native.log == "" {
						readErr = err
						break selection
					}
					unverifiedReplica = true
					continue
				}
				if observed.Path == "" {
					continue
				}
				if native.log == "" {
					native.Summary, native.log, native.observation = summary, log, observed
					native.fallback = name == platform.AntigravityFullLog
				} else {
					native.duplicates = append(native.duplicates, observed)
				}
			}
		}
		// Each conversation rechecks and borrows only from its contributing families.
		var borrowed map[string]string
		for family := range families {
			for path, src := range observations[family] {
				native.summaries[path] = src
			}
			for projectID, project := range projects[family] {
				if borrowed == nil {
					borrowed = make(map[string]string)
				}
				if known, found := borrowed[projectID]; found && known != project {
					borrowed[projectID] = ""
				} else if !found {
					borrowed[projectID] = project
				}
			}
		}
		if native.Summary.Project == "" {
			native.Summary.Project = borrowed[native.Summary.ProjectID]
		}
		// The conservative rule applies to the native family only when that
		// family failed and contributes to this conversation.
		conservative := nativeErr != nil && (families[platform.AntigravityNativeFamily] || nativeLog)
		// A replica with no verified maintenance purpose keeps this conversation in Work.
		native.Summary.BrainUpdate = native.Summary.BrainUpdate && !conservative && !unverifiedReplica && len(native.duplicates) == 0
		for _, row := range rows {
			native.Summary.BrainUpdate = native.Summary.BrainUpdate && row.summary.BrainUpdate
		}
		switch {
		case native.log != "":
			sources = append(sources, observeAntigravitySource(logicalPath, native.observation, native))
		case readErr != nil:
			sources = append(sources, antigravityUnreadable(logicalPath, readErr))
		default:
			// A current summary may precede the first transcript.
			native.Summary = rows[0].summary
			if native.Summary.Project == "" {
				native.Summary.Project = borrowed[native.Summary.ProjectID]
			}
			// Check absence against this round's enumeration without admitting
			// any additional root as a log owner; any failed root defers the rewrite.
			absent := antigravityLogsAbsent(paths, roots, id)
			if failed {
				native.rewriteDeferred = absent
			} else {
				native.logsAbsent = absent
			}
			empty := Source{Client: Antigravity, Identity: antigravitySummaryIdentity, Stable: true}
			sources = append(sources, observeAntigravitySource(logicalPath, empty, native))
		}
	}
	return sources
}

func checkAntigravityFallback(ctx context.Context, paths platform.AntigravityPaths, source Source, metrics *Metrics) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f, err := paths.Open(source.Path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !SameGeneration(source, stat) {
		return false, ErrSourceChanged
	}
	probe := contextReader{ctx, metrics.MeasureRead(readset.Reader(io.NewSectionReader(f, 0, min(source.Size, 4<<20)), "usage", source.Path, "discovery", "fallback_probe"), ReadVerification)}
	reader := bufio.NewReaderSize(probe, 64<<10)
	for range 32 {
		line, err := readAntigravityLine(reader)
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if antigravityRecord(line, 0).Kind != "" {
			return true, nil
		}
	}
	return false, nil
}

func observeAntigravitySource(path string, observation Source, native *AntigravitySource) Source {
	src := observation
	src.Path, src.Native = path, native
	// Both inventories use this generation to notice summary and replica changes.
	metadata, _ := json.Marshal(native.Summary)
	copies := FingerprintSources(native.duplicates)
	digest := sha256.Sum256(append(metadata, copies...))
	src.Identity = "agy:" + observation.Identity + ":" + hex.EncodeToString(digest[:])
	if native.log == "" {
		src.ChangedAt = 1
	}
	return src
}

// SessionCursorKey binds a transcript prefix to its selected physical log and
// the summary facts that affect interpretation of previously parsed records.
// antigravityReaderVersion changes when the same log bytes yield different
// records. It is part of the cursor key, so each source is read again once.
const antigravityReaderVersion = 6

func (a *AntigravitySource) SessionCursorKey(previous string) string {
	key := a.cursorKey()
	logKey, _, failed := strings.Cut(previous, ".")
	if _, _, recovered := strings.Cut(logKey, "~"); recovered {
		if recovery := a.recovery(); recovery != nil {
			key += "~" + recovery.key()
		}
	}
	if failed {
		key += "." + a.generationSnapshotKey()
	}
	return key
}

func (a *AntigravitySource) cursorKey() string {
	summary := a.Summary
	summary.ModifiedAt, summary.UserInputAt, summary.StepCount = "", "", nil
	data, _ := json.Marshal(struct {
		Log, Identity, Replicas string
		Summary                 AntigravitySummary
		Reader                  int
	}{a.log, a.observation.Identity, FingerprintSources(a.duplicates), summary, antigravityReaderVersion})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func IsAntigravitySourceIdentity(identity string) bool { return strings.HasPrefix(identity, "agy:") }

func (a *AntigravitySource) SummaryOnly() bool { return a != nil && a.log == "" }

func (a *AntigravitySource) validateSummaryReplacement() error {
	if !a.logsAbsent {
		if a.rewriteDeferred {
			return errAntigravityRewriteDeferred
		}
		return ErrSourceChanged
	}
	if err := validateAntigravityFiles(a.paths, a.summaries); err != nil {
		return err
	}
	if !antigravityLogsGone(a.paths, a.Summary.ID) {
		return ErrSourceChanged
	}
	return nil
}

// antigravityHeld keeps a committed conversation that cannot be removed. Only a
// conversation whose logs are absent from every root of a fresh enumeration,
// and that a root-level record of this round blocks, is held under its own
// identity; its retry follows that record. Any other hold retries as before.
func antigravityHeld(paths platform.AntigravityPaths, path, id string, rootRecorded bool) Source {
	if rootRecorded && antigravityLogsAbsent(paths, paths.EnumerateRoots().Roots, id) {
		return Source{Client: Antigravity, Path: path, Identity: antigravityHeldIdentity, ReadError: errAntigravityHeld}
	}
	return antigravityUnreadable(path, errAntigravitySummary)
}

func antigravityUnreadable(path string, err error) Source {
	return Source{Client: Antigravity, Path: path, Identity: "unreadable", ReadError: err}
}

func antigravitySummaries(ctx context.Context, paths platform.AntigravityPaths, source platform.AntigravitySourceRoot, nativeRoots [3]string, metrics *Metrics) (map[string]antigravityCandidate, map[string]Source, error) {
	root := source.Path
	file := filepath.Join(root, platform.AntigravitySummaryDB)
	observed := make(map[string]Source, 3)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := file + suffix
		src, err := observeAntigravity(paths, path)
		if err != nil {
			return nil, nil, err
		}
		observed[path] = src
	}
	if observed[file].Path == "" {
		if observed[file+"-wal"].Path != "" || observed[file+"-shm"].Path != "" {
			return nil, nil, errAntigravitySummary
		}
		return nil, observed, nil
	}
	if (observed[file+"-wal"].Path == "") != (observed[file+"-shm"].Path == "") {
		return nil, nil, errAntigravitySummary
	}
	// SQLite opens only private copies. No SQLite VFS open, recovery or lock
	// can operate on an untrusted native pathname or modify a native sidecar.
	temp, err := os.MkdirTemp("", "agentdeck-agy-summary-")
	if err != nil {
		return nil, nil, errAntigravitySummary
	}
	defer os.RemoveAll(temp)
	privateFile := filepath.Join(temp, platform.AntigravitySummaryDB)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if src := observed[file+suffix]; src.Path != "" {
			if err = copyAntigravitySnapshot(ctx, paths, src, privateFile+suffix, metrics); err != nil {
				return nil, nil, err
			}
		}
	}
	if err = validateAntigravityFiles(paths, observed); err != nil {
		return nil, nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: privateFile, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, nil, errAntigravitySummary
	}
	defer db.Close()
	var kind string
	var hasRawSummary bool
	err = db.QueryRowContext(ctx, `SELECT type, EXISTS (
SELECT 1 FROM pragma_table_xinfo('conversation_summaries', 'main')
WHERE name='raw_summary' AND upper(type)='BLOB' AND hidden=0
) FROM pragma_table_list WHERE schema='main' AND name='conversation_summaries'`).Scan(&kind, &hasRawSummary)
	if err != nil || kind != "table" {
		return nil, nil, errAntigravitySummary
	}
	rawSummary := "NULL"
	if hasRawSummary {
		rawSummary = `CASE WHEN typeof(raw_summary)='blob' AND length(raw_summary) BETWEEN 1 AND 1048576 THEN raw_summary END`
	}
	rows, err := db.QueryContext(ctx, `SELECT conversation_id, workspace_uris, project_id, app_data_dir,
last_modified_time, last_user_input_time, step_count, status, parent_conversation_id,
nesting_depth, agent_name, title, preview, `+rawSummary+` FROM main.conversation_summaries`)
	if err != nil {
		return nil, nil, errAntigravitySummary
	}
	defer rows.Close()
	summaries := make(map[string]antigravityCandidate)
	for rows.Next() {
		var values [14]any
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		if err = rows.Scan(dest...); err != nil {
			return nil, nil, errAntigravitySummary
		}
		id := summaryText(values[0], 255)
		if !platform.AntigravityConversationID(id) {
			return nil, nil, errAntigravitySummary
		}
		if _, duplicate := summaries[id]; duplicate {
			return nil, nil, errAntigravitySummary
		}
		dataRoot := root
		if dir := summaryText(values[3], 4096); values[3] != nil && values[3] != "" {
			dataRoot = antigravityDataRoot(source, nativeRoots, dir)
			if dataRoot == "" {
				return nil, nil, errAntigravitySummary
			}
		}
		parent := summaryText(values[8], 255)
		depth := summaryCount(values[9])
		rootSummary := (values[8] == nil || values[8] == "") && (values[9] == nil || depth != nil && *depth == 0)
		if !platform.AntigravityConversationID(parent) || parent == id {
			parent = ""
		}
		raw, _ := values[13].([]byte)
		summaries[id] = antigravityCandidate{root: dataRoot, family: source.Family, summary: AntigravitySummary{
			ID: id, Project: antigravityProject(summaryText(values[1], 16384)), ProjectID: summaryText(values[2], 255),
			ModifiedAt: AntigravityTime(summaryText(values[4], 64)), UserInputAt: AntigravityTime(summaryText(values[5], 64)),
			StepCount: summaryCount(values[6]), Status: summaryText(values[7], 64), ParentID: parent,
			NestingDepth: depth, AgentName: summaryText(values[10], 255),
			Title: summaryText(values[11], 4096), Preview: summaryText(values[12], 4096),
			BrainUpdate: rootSummary && rawAntigravityBrainUpdate(raw, id),
		}}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, errAntigravitySummary
	}
	if err = validateAntigravityFiles(paths, observed); err != nil {
		return nil, nil, err
	}
	return summaries, observed, nil
}

// antigravityDataRoot resolves app_data_dir within the family of the summary
// database. A native row may name any native root; an ACP row only its own root,
// whose directory name is shared by every instance. Anything else is unreadable.
func antigravityDataRoot(source platform.AntigravitySourceRoot, nativeRoots [3]string, dir string) string {
	if source.ACP {
		if dir == platform.AntigravityACPRootName || dir == source.Path {
			return source.Path
		}
		return ""
	}
	for _, allowed := range nativeRoots {
		if dir == allowed || dir == filepath.Base(allowed) {
			return allowed
		}
	}
	return ""
}

func copyAntigravitySnapshot(ctx context.Context, paths platform.AntigravityPaths, src Source, target string, metrics *Metrics) error {
	if src.Size > 256<<20 {
		return errAntigravitySummary
	}
	f, err := paths.Open(src.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !SameGeneration(src, info) {
		return ErrSourceChanged
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errAntigravitySummary
	}
	snapshot := contextReader{ctx, metrics.MeasureRead(readset.Reader(f, "usage", src.Path, "discovery", "summary_snapshot"), ReadSnapshot)}
	_, err = io.CopyN(out, snapshot, src.Size)
	if errors.Join(err, out.Close()) != nil {
		return errAntigravitySummary
	}
	return nil
}

func summaryText(value any, limit int) string {
	text, _ := value.(string)
	if len(text) > limit || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return ""
	}
	return text
}

func summaryCount(value any) *int64 {
	count, ok := value.(int64)
	if !ok || count < 0 {
		return nil
	}
	return &count
}

func antigravityProject(value string) string {
	var uris []string
	if json.Unmarshal([]byte(value), &uris) != nil {
		return ""
	}
	for _, raw := range uris {
		uri, err := url.Parse(raw)
		if err == nil && uri.Scheme == "file" && uri.Opaque == "" && uri.User == nil &&
			(uri.Host == "" || strings.EqualFold(uri.Host, "localhost")) && uri.RawQuery == "" &&
			!uri.ForceQuery && !strings.Contains(raw, "#") && filepath.IsAbs(uri.Path) && !strings.ContainsRune(uri.Path, 0) {
			return filepath.Clean(uri.Path)
		}
	}
	return ""
}

var antigravityTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([0-1][0-9]|2[0-3]):[0-5][0-9])$`)

func AntigravityTime(raw string) string {
	if !antigravityTimestamp.MatchString(raw) {
		return ""
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// antigravityVisibleText returns what the person typed or the reply they saw
// from a record's content field. Antigravity wraps a prompt in a request
// element and appends metadata the person did not write.
func antigravityVisibleText(kind, content string) string {
	if kind != "USER_INPUT" {
		return content
	}
	const open, closing = "<USER_REQUEST>\n", "\n</USER_REQUEST>"
	if !strings.HasPrefix(content, open) {
		// An element in another position is a shape this reader does not
		// know, and its metadata cannot be told from the prompt.
		if strings.Contains(content, "<USER_REQUEST>") || strings.Contains(content, "<ADDITIONAL_METADATA>") {
			return ""
		}
		return content
	}
	end := strings.LastIndex(content, closing)
	if end < len(open) {
		return ""
	}
	return content[len(open):end]
}

var antigravityModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type AntigravityRecord struct {
	Kind, Text, At, Model                  string
	Step                                   *int64
	Input, CacheRead, Output, LogicalInput *int64
	Tools                                  []any
	Offset                                 int64
	hasCounts                              bool
}

func antigravityRecord(line []byte, offset int64) AntigravityRecord {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return AntigravityRecord{}
	}
	text := func(name string) string { v, _ := value[name].(string); return v }
	count := func(name string) *int64 {
		number, ok := value[name].(json.Number)
		if !ok {
			return nil
		}
		n, err := number.Int64()
		if err != nil || n < 0 {
			return nil
		}
		return &n
	}
	r := AntigravityRecord{Kind: text("type"), Offset: offset, Step: count("step_index"), At: AntigravityTime(text("created_at"))}
	switch r.Kind {
	case "USER_INPUT", "PLANNER_RESPONSE":
		if r.Step == nil {
			return AntigravityRecord{}
		}
		if r.Text = text("text"); r.Text == "" {
			r.Text = antigravityVisibleText(r.Kind, text("content"))
		}
	case "CHECKPOINT", "SYSTEM_MESSAGE", "EPHEMERAL_MESSAGE":
		return r
	default:
		return AntigravityRecord{}
	}
	if r.Kind == "PLANNER_RESPONSE" {
		if model := text("model"); antigravityModel.MatchString(model) {
			r.Model = model
		}
		_, hasInput := value["input_tokens"]
		_, hasCache := value["cache_read_tokens"]
		_, hasOutput := value["output_tokens"]
		r.hasCounts = hasInput || hasCache || hasOutput
		r.Input, r.CacheRead, r.Output = count("input_tokens"), count("cache_read_tokens"), count("output_tokens")
		if r.Input != nil && r.CacheRead != nil {
			if *r.Input <= math.MaxInt64-*r.CacheRead {
				total := *r.Input + *r.CacheRead
				r.LogicalInput = &total
			} else {
				r.Input, r.CacheRead = nil, nil
			}
		}
		r.Tools, _ = value["tool_calls"].([]any)
	}
	return r
}

func AntigravityEventKey(id, step string) string {
	sum := sha256.Sum256([]byte(Antigravity + "\x00" + id + "\x00" + step))
	return hex.EncodeToString(sum[:])
}

type AntigravityCapture struct {
	unknownRecord, pendingRecord bool
	Cursor                       int64
	Prefix                       string
	Append                       bool
	Conflict                     bool
	// A failed generation snapshot keeps a checkpoint tied to that observation.
	RetryGenerations   bool
	MissingGenerations bool
	CursorKey          string
	PreservedPrefix    bool
	// Torn counts complete lines of this read that were not JSON.
	Torn int
	// Recovered counts the torn lines whose record was read from the full log.
	Recovered int
	Validate  func() error
	// ProofChange is provisional until the caller revalidates the source and
	// the exact ProofPeer observation at commit. It never restores parse state.
	ProofChange AntigravityProofChange
	ProofPeer   *AntigravityProofRecord
}

// AntigravityProofInput is scoped to one source and one preparation attempt.
// Local must be decoded against the committed row. LookupPeer returns only
// an eligible, independently committed peer, or nil if unavailable.
type AntigravityProofInput struct {
	Local      *AntigravityProofRecord
	LookupPeer func(context.Context) *AntigravityProofRecord
}

type AntigravityCheckpoint struct {
	// Identity identifies the committed source even when a full replay is needed.
	Identity  string
	Cursor    int64
	Prefix    string
	CursorKey string
	// CommittedCursor and CommittedPrefix prove the content already published
	// for this source. They stay set when Cursor is cleared for a full replay.
	CommittedCursor int64
	CommittedPrefix string
	Proof           *AntigravityProofInput
}

func ReadAntigravity(ctx context.Context, src Source, checkpoint AntigravityCheckpoint, consume func(AntigravityRecord)) (AntigravityCapture, error) {
	return ResumeAntigravity(ctx, src, checkpoint, nil, consume)
}

// ResumeAntigravity restores parser state only after the selected log proves
// the committed prefix, before delivering any records from the suffix.
func ResumeAntigravity(ctx context.Context, src Source, checkpoint AntigravityCheckpoint, restore func(), consume func(AntigravityRecord)) (AntigravityCapture, error) {
	return (*Coordinator)(nil).ResumeAntigravity(ctx, src, checkpoint, restore, consume)
}

// ResumeAntigravity accounts for native log reads in this coordinator. A nil
// coordinator reads without measurement for standalone consumers.
func (c *Coordinator) ResumeAntigravity(ctx context.Context, src Source, checkpoint AntigravityCheckpoint, restore func(), consume func(AntigravityRecord)) (AntigravityCapture, error) {
	var metrics *Metrics
	if c != nil {
		metrics = c.antigravityMetrics
	}
	a := src.Native
	validate := a.validate
	if a.SummaryOnly() && IsAntigravitySourceIdentity(checkpoint.Identity) &&
		!strings.HasPrefix(checkpoint.Identity, "agy:"+antigravitySummaryIdentity+":") {
		validate = a.validateSummaryReplacement
	}
	if err := validate(); err != nil {
		return AntigravityCapture{}, err
	}
	if a.SummaryOnly() {
		return AntigravityCapture{Validate: validate, CursorKey: a.cursorKey(),
			ProofChange: AntigravityProofChange{Action: AntigravityProofClear}}, nil
	}
	// The proof describes the log file that was selected when it was stored.
	// Another file selected since then is read as a first observation.
	if !strings.HasPrefix(checkpoint.Identity, "agy:"+a.observation.Identity+":") {
		checkpoint.CommittedCursor, checkpoint.CommittedPrefix = 0, ""
		// An identical prefix in another file cannot restore the old parser.
		checkpoint.Cursor, checkpoint.Prefix = 0, ""
	}
	if checkpoint.Proof != nil {
		// The resume position is a local optimization, never a second way
		// to override the committed boundary.
		if checkpoint.Cursor != checkpoint.CommittedCursor || checkpoint.Prefix != checkpoint.CommittedPrefix {
			checkpoint.Cursor, checkpoint.Prefix = 0, ""
		}
		local := checkpoint.Proof.Local
		if !local.valid() || local.Current().Cursor != checkpoint.CommittedCursor ||
			local.header.Log != proofBinding("log", a.observation.Identity) ||
			local.header.Source != proofBinding("source", src.Path, a.Summary.ID) {
			checkpoint.Proof = nil
		} else if sum, ok := proofRowDigest(checkpoint.CommittedPrefix, checkpoint.CommittedCursor); !ok || sum != local.Current().Digest {
			checkpoint.Proof = nil
		}
	}
	completion := antigravityCompletion{ctx: ctx, source: a, recovery: a.recovery(), metrics: metrics}
	priorLogKey, priorFailureKey, _ := strings.Cut(checkpoint.CursorKey, ".")
	_, priorRecoveryKey, _ := strings.Cut(priorLogKey, "~")
	if len(a.duplicates) > 0 {
		if err := completion.compareDuplicates(); err != nil {
			return AntigravityCapture{}, err
		}
	}
	capture, err := readAntigravityLog(ctx, a.paths, a.observation, checkpoint, a.fallback, restore, func(r AntigravityRecord) {
		consume(completion.complete(r))
	}, completion.recovery, metrics)
	if err != nil {
		return AntigravityCapture{}, err
	}
	var recoveryKey string
	recovery := completion.recovery
	if recovery != nil && (recovery.used || capture.Append && priorRecoveryKey != "") {
		recoveryKey = recovery.key()
		if capture.Append && priorRecoveryKey != "" && recoveryKey != priorRecoveryKey {
			return AntigravityCapture{}, ErrSourceChanged
		}
	}
	// Keep the file observations without retaining the per-step evidence maps.
	validateGenerations := completion.validateGenerations
	capture.Validate = func() error {
		if err := a.validate(); err != nil {
			return err
		}
		if recoveryKey != "" {
			if err := recovery.validate(); err != nil {
				return err
			}
		}
		if validateGenerations != nil {
			return validateGenerations()
		}
		return nil
	}
	if err := capture.Validate(); err != nil {
		return AntigravityCapture{}, err
	}
	capture.Conflict = completion.conflict
	capture.RetryGenerations = completion.status.retry()
	capture.MissingGenerations = completion.status == antigravityGenerationMissing
	if capture.Conflict || capture.RetryGenerations {
		if capture.ProofChange.Action == AntigravityProofBorrow {
			return AntigravityCapture{}, errAntigravityTranscript
		}
		capture.ProofChange.Action = AntigravityProofClear
		capture.ProofPeer = nil
	}
	capture.PreservedPrefix = capture.PreservedPrefix && recoveryKey == priorRecoveryKey
	capture.CursorKey = a.cursorKey()
	if recoveryKey != "" {
		capture.CursorKey += "~" + recoveryKey
	}
	if capture.RetryGenerations {
		capture.CursorKey += "." + completion.failureKey
		// An extra marker makes the next scan re-read even if the native
		// database is unchanged. One such retry is enough per observation.
		if completion.status == antigravityGenerationCopyFailed && strings.TrimSuffix(priorFailureKey, "!") != completion.failureKey {
			capture.CursorKey += "!"
		}
	} else if capture.Append && !completion.loaded && priorFailureKey != "" {
		capture.CursorKey += "." + priorFailureKey
	}
	return capture, nil
}

type antigravityFieldEvidence struct {
	value    string
	disputed bool
}

func (e antigravityFieldEvidence) differs(value string) bool {
	return value != "" && e.value != "" && (e.disputed || e.value != value)
}

func (e antigravityFieldEvidence) conflictsWith(other antigravityFieldEvidence) bool {
	return e.differs(other.value) || other.differs(e.value)
}

const antigravityModelEvidence = 1

type antigravityStepEvidence struct {
	// Time, model, input, cache read and output, in that order.
	fields                                      [5]antigravityFieldEvidence
	candidate, counted, invalidCounts, withheld bool
}

func (e antigravityStepEvidence) conflictsWith(other antigravityStepEvidence) bool {
	for i, field := range e.fields {
		if field.conflictsWith(other.fields[i]) {
			return true
		}
	}
	return false
}

func (e antigravityStepEvidence) countsConflict(other antigravityStepEvidence) bool {
	for i := 2; i < len(e.fields); i++ {
		if e.fields[i].conflictsWith(other.fields[i]) {
			return true
		}
	}
	return false
}

func addAntigravityEvidence(steps map[int64]antigravityStepEvidence, r AntigravityRecord) {
	step := *r.Step
	evidence := steps[step]
	count := func(n *int64) string {
		if n == nil {
			return ""
		}
		return strconv.FormatInt(*n, 10)
	}
	values := [...]string{r.At, AntigravityModelName(r.Model), count(r.Input), count(r.CacheRead), count(r.Output)}
	for i, value := range values {
		field := &evidence.fields[i]
		if field.differs(value) {
			field.disputed = true
		} else if field.value == "" {
			field.value = value
		}
	}
	counted := r.counted()
	evidence.counted = evidence.counted || counted
	evidence.invalidCounts = evidence.invalidCounts || r.hasCounts && !counted
	evidence.candidate = evidence.candidate || r.needsGeneration()
	steps[step] = evidence
}

func (c *antigravityCompletion) compareDuplicates() error {
	a := c.source
	if a.observation.Size > antigravityFullLogLimit {
		// Replica agreement could not be established within the evidence limit.
		c.conflict = true
		return nil
	}
	c.replicas = make(map[int64]antigravityStepEvidence)
	for _, source := range a.duplicates {
		_, err := c.readEvidence(source, a.fallback, nil, func(r AntigravityRecord) {
			if r.Kind == "PLANNER_RESPONSE" {
				addAntigravityEvidence(c.replicas, r)
			}
		})
		if err != nil {
			return err
		}
	}
	return c.checkEvidence()
}

type antigravityRecovery struct {
	paths    platform.AntigravityPaths
	path     string
	source   Source
	err      error
	observed bool
	used     bool
}

func (a *AntigravitySource) recovery() *antigravityRecovery {
	if a.fallback || filepath.Base(a.observation.Path) != platform.AntigravityPrimaryLog {
		return nil
	}
	return &antigravityRecovery{paths: a.paths, path: filepath.Join(filepath.Dir(a.observation.Path), platform.AntigravityFullLog)}
}

func (r *antigravityRecovery) key() string {
	source, err := r.observe()
	if err != nil || source.Path == "" {
		return ""
	}
	return FingerprintSources([]Source{source})
}

func (r *antigravityRecovery) observe() (Source, error) {
	if !r.observed {
		r.observed = true
		r.source, r.err = observeAntigravity(r.paths, r.path)
	}
	return r.source, r.err
}

func (r *antigravityRecovery) validate() error {
	current, err := observeAntigravity(r.paths, r.path)
	if err != nil || current != r.source {
		return ErrSourceChanged
	}
	return nil
}

func readAntigravityLog(ctx context.Context, paths platform.AntigravityPaths, src Source, checkpoint AntigravityCheckpoint, fallback bool, restore func(), consume func(AntigravityRecord), full *antigravityRecovery, metrics *Metrics) (AntigravityCapture, error) {
	cursor, prefix := checkpoint.Cursor, checkpoint.Prefix
	f, err := paths.Open(src.Path)
	if err != nil {
		return AntigravityCapture{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !SameGeneration(src, info) {
		return AntigravityCapture{}, ErrSourceChanged
	}
	digest := newPrefixDigest()
	appendOnly := false
	if cursor > 0 && cursor <= src.Size && prefix != "" {
		if _, err = io.CopyN(digest, contextReader{ctx, metrics.MeasureRead(readset.Proof(ctx, f, src.Path, false, "native_prefix"), ReadVerification)}, cursor); err != nil {
			return AntigravityCapture{}, err
		}
		appendOnly = digest.proof().Digest == prefix
	}
	var peer *AntigravityProofRecord
	var tip, clean AntigravityProofPrefix
	if !appendOnly {
		cursor = 0
		digest = newPrefixDigest()
		// Fetch at most once, before consuming the first record. An ordinary
		// verified append and a read without an eligible local P do no lookup.
		if input := checkpoint.Proof; input != nil && input.LookupPeer != nil {
			if candidate := input.LookupPeer(ctx); candidate.peerOf(input.Local) {
				peer = candidate
				tip = peer.Current()
				clean, _ = peer.Replaces(input.Local)
			}
		}
	} else if restore != nil {
		restore()
	}
	// Bound individual native records before decoding; the unresolved suffix
	// is read again on the next observation without storing raw fragments.
	reader := bufio.NewReaderSize(readset.Body(ctx, measuredAntigravity(io.NewSectionReader(f, cursor, src.Size-cursor), metrics), src.Path, cursor, false, metrics != nil, ""), 64<<10)
	var recognized, unknownRecord, pendingRecord bool
	torn := 0
	// Steps are numbered in order. When the lines torn between two numbered
	// records are exactly the steps missing between them, each torn line held
	// one of those steps and the full log may still have it.
	// pendingAt holds the offset of each torn line since the last numbered
	// record, so a recovered step is placed where its own line was.
	// A read that resumes after torn lines takes them, and the step before
	// them, from the part already read, so the result does not depend on
	// where an earlier read stopped. carried counts those earlier lines.
	start, pending, carried, recovered := cursor, int64(0), int64(0), 0
	var pendingAt []int64
	last, lastKnown := int64(-1), cursor == 0
	seen := make(map[int64]bool)
	var spare map[int64]AntigravityRecord
	// Lines torn at the end of the log are not matched: the steps they held
	// cannot be counted until a later numbered record, and the primary log
	// may still append them itself.
	recoverTorn := func(next *int64) {
		defer func() { pending, carried, pendingAt = 0, 0, pendingAt[:0] }()
		if pending == 0 || full == nil {
			return
		}
		if *next-last-1 != pending {
			return
		}
		if spare == nil {
			spare = map[int64]AntigravityRecord{}
			if observed, err := full.observe(); err == nil && observed.Path != "" {
				spare = antigravityFullSteps(ctx, paths, observed, metrics)
			}
		}
		for step := last + 1; step <= last+pending; step++ {
			if r, ok := spare[step]; ok && !seen[step] {
				seen[step] = true
				full.used = true
				r.Offset = pendingAt[step-last-1]
				// A line torn before this read began was counted then.
				if step-last-1 >= carried {
					recovered++
				}
				consume(r)
			}
		}
	}
	// A missing boundary (past EOF, inside a record, or in the unfinished
	// suffix) never matches. Only complete lines advance the digest.
	committed := checkpoint.CommittedCursor > 0 && checkpoint.CommittedPrefix != ""
	extends := appendOnly
	var tipMatches, cleanMatches bool
	var finalPrefix string
	for {
		if err = ctx.Err(); err != nil {
			return AntigravityCapture{}, err
		}
		line, err := readAntigravityLine(reader)
		if errors.Is(err, io.EOF) && len(bytes.Trim(line, " \t\r\n")) != 0 {
			pendingRecord = true
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return AntigravityCapture{}, err
		}
		if len(line) > 0 && line[len(line)-1] == '\n' {
			r := antigravityRecord(line, cursor)
			step := r.Step
			if r.Kind == "" && len(bytes.TrimSpace(line)) != 0 {
				if json.Valid(line) {
					unknownRecord = true
					step = antigravityLineStep(line)
				} else {
					// Antigravity can leave a record without its head. Drop
					// that record and keep the complete ones around it.
					torn++
					pending++
					pendingAt = append(pendingAt, cursor)
				}
			}
			if step != nil {
				if !lastKnown {
					lastKnown = true
					if full != nil {
						var earlier []int64
						last, earlier = antigravityPrefixTail(ctx, readset.At(f, readset.Domain(ctx), src.Path, "torn_lookback"), start, metrics)
						if err := ctx.Err(); err != nil {
							return AntigravityCapture{}, err
						}
						carried = int64(len(earlier))
						pending += carried
						pendingAt = append(earlier, pendingAt...)
					}
				}
				recoverTorn(step)
				last, lastKnown = *step, true
				seen[*step] = true
			}
			if r.Kind != "" {
				recognized = true
				consume(r)
			}
			_, _ = digest.Write(line)
			cursor += int64(len(line))
			finalPrefix = ""
			atLocal := committed && !extends && cursor == checkpoint.CommittedCursor
			if atLocal || cursor == tip.Cursor || cursor == clean.Cursor {
				finalPrefix = digest.proof().Digest
				if atLocal {
					extends = finalPrefix == checkpoint.CommittedPrefix
				}
				// The local checkpoint includes the hash state. The two peer
				// boundaries contain only the raw SHA-256, never that state.
				sum, _, _ := strings.Cut(finalPrefix, ".")
				if cursor == tip.Cursor {
					tipMatches = sum == hex.EncodeToString(tip.Digest[:])
				}
				if cursor == clean.Cursor {
					if clean.Cursor == tip.Cursor {
						cleanMatches = tipMatches // validated E requires equal digests
					} else {
						cleanMatches = sum == hex.EncodeToString(clean.Digest[:])
					}
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	if appendOnly && !recognized {
		// The digest verifies the bytes. Keep any complete unknown records
		// from the prefix as format evidence, even if the suffix is blank.
		var prefixUnknown bool
		recognized, prefixUnknown, err = antigravityPrefixRecognition(ctx, readset.At(f, readset.Domain(ctx), src.Path, "recognized_prefix"), start, metrics)
		if err != nil {
			return AntigravityCapture{}, err
		}
		unknownRecord = unknownRecord || prefixUnknown
	}
	// A full read with torn lines and no recognized record is not a transcript.
	if (fallback || torn > 0) && !recognized {
		return AntigravityCapture{}, errAntigravityTranscript
	}
	change := AntigravityProofChange{Action: AntigravityProofPublish, FullRead: !appendOnly, Recognized: recognized, Torn: torn}
	if committed {
		change.Local = AntigravityProofReplaced
		if extends {
			change.Local = AntigravityProofContinues
		}
	}
	if peer != nil {
		change.Peer = AntigravityProofReplaced
		if tipMatches {
			change.Peer = AntigravityProofContinues
		}
	}
	if torn > 0 && committed && !extends {
		if !cleanMatches || !tipMatches {
			return AntigravityCapture{}, errAntigravityTranscript
		}
		change.Action = AntigravityProofBorrow
	} else if extends || tipMatches || !recognized || torn > 0 {
		// No new E is possible. Do not ask the writer to recheck a peer.
		peer = nil
	}
	if finalPrefix == "" {
		finalPrefix = digest.proof().Digest
	}
	return AntigravityCapture{unknownRecord: unknownRecord, pendingRecord: pendingRecord, Cursor: cursor, Prefix: finalPrefix, Append: appendOnly, Torn: torn,
		Recovered: recovered, PreservedPrefix: committed && extends, ProofChange: change, ProofPeer: peer}, nil
}

// measuredAntigravity counts a record stream of a log in read_bytes through
// the same measuredInput the Coordinator uses. Prefix proofs and the lookback
// that finds the previous step are not record streams: they only count as
// verification reads, as anchor and prefix hashes do for Codex and Claude.
func measuredAntigravity(r io.Reader, metrics *Metrics) io.Reader {
	return metrics.MeasureRead(r, ReadLog)
}

// antigravityLineStep returns the step number of a complete record of any type.
func antigravityLineStep(line []byte) *int64 {
	var value struct {
		Step *json.Number `json:"step_index"`
	}
	if json.Unmarshal(line, &value) != nil || value.Step == nil {
		return nil
	}
	n, err := value.Step.Int64()
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

// antigravityPrefixTail reads the log before offset and returns its last step
// number, or -1, and the offsets of the lines torn after that step.
func antigravityPrefixTail(ctx context.Context, f io.ReaderAt, offset int64, metrics *Metrics) (last int64, torn []int64) {
	last = -1
	reader := bufio.NewReaderSize(contextReader{ctx, metrics.MeasureRead(io.NewSectionReader(f, 0, offset), ReadVerification)}, 64<<10)
	for at := int64(0); ; {
		line, err := readAntigravityLine(reader)
		if len(line) > 0 && line[len(line)-1] == '\n' {
			r := antigravityRecord(line, at)
			step := r.Step
			if r.Kind == "" && len(bytes.TrimSpace(line)) != 0 {
				if json.Valid(line) {
					step = antigravityLineStep(line)
				} else {
					torn = append(torn, at)
				}
			}
			if step != nil {
				last, torn = *step, torn[:0]
			}
		}
		at += int64(len(line))
		if err != nil {
			return last, torn
		}
	}
}

// antigravityPrefixRecognition collects complete-record evidence before offset.
// The first native record is enough to recognize the format.
func antigravityPrefixRecognition(ctx context.Context, f io.ReaderAt, offset int64, metrics *Metrics) (bool, bool, error) {
	prefix := metrics.MeasureRead(io.NewSectionReader(f, 0, offset), ReadVerification)
	reader := bufio.NewReaderSize(contextReader{ctx, prefix}, 64<<10)
	var unknown bool
	for {
		line, err := readAntigravityLine(reader)
		// Buffered lines need not call contextReader again.
		if canceled := ctx.Err(); canceled != nil {
			return false, false, canceled
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return false, false, err
		}
		if len(line) > 0 && line[len(line)-1] == '\n' {
			if antigravityRecord(line, 0).Kind != "" {
				return true, unknown, nil
			}
			unknown = unknown || json.Valid(line)
		}
		if err != nil {
			return false, unknown, nil
		}
	}
}

const antigravityFullLogLimit = 256 << 20

// antigravityFullSteps reads the visible records of the full log by step. It
// is best effort: a log that is missing, unreadable, too large, or changing
// yields nothing, and the torn lines stay dropped.
func antigravityFullSteps(ctx context.Context, paths platform.AntigravityPaths, source Source, metrics *Metrics) map[int64]AntigravityRecord {
	steps := map[int64]AntigravityRecord{}
	f, err := paths.Open(source.Path)
	if err != nil {
		return steps
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !SameGeneration(source, before) || source.Size > antigravityFullLogLimit {
		return steps
	}
	reader := bufio.NewReaderSize(readset.Body(ctx, measuredAntigravity(io.NewSectionReader(f, 0, before.Size()), metrics), source.Path, 0, false, metrics != nil, "recovery_log"), 64<<10)
	for {
		if ctx.Err() != nil {
			return map[int64]AntigravityRecord{}
		}
		line, err := readAntigravityLine(reader)
		if len(line) > 0 && line[len(line)-1] == '\n' {
			if r := antigravityRecord(line, 0); r.Kind == "USER_INPUT" || r.Kind == "PLANNER_RESPONSE" {
				if _, exists := steps[*r.Step]; !exists {
					steps[*r.Step] = r
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return map[int64]AntigravityRecord{}
		}
	}
	if after, err := observeAntigravity(paths, source.Path); err != nil || after != source || ctx.Err() != nil {
		return map[int64]AntigravityRecord{}
	}
	return steps
}

// AntigravityGone only accepts cleanup after the current inventory reports no
// unreadable root, a fresh enumeration is complete, and neither allowlisted log
// can still be opened under any enumerated root.
func AntigravityGone(home, path string, observed map[string]bool) bool {
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return antigravitySourceGone(paths, antigravityLogicalID(path), antigravityRootRecorded(paths, observed))
}

// A committed logical path establishes the conversation ID. A log without a
// current summary can block deletion, but cannot supply records to either index.
func antigravityLogicalPath(paths platform.AntigravityPaths, path string) (string, bool) {
	if filepath.Base(path) != platform.AntigravityPrimaryLog {
		return "", false
	}
	id := antigravityLogicalID(path)
	return id, platform.AntigravityConversationID(id) &&
		path == platform.AntigravityLogPath(paths.Roots()[0], id, platform.AntigravityPrimaryLog)
}

// AntigravityDeletionProof binds the absence of the candidate summaries to the
// snapshot generations and to the enumeration of the roots that held them. Log
// absence and the enumeration are checked again at each commit.
type AntigravityDeletionProof struct {
	paths     platform.AntigravityPaths
	digest    string
	roots     []platform.AntigravitySourceRoot
	summaries map[string]Source
	listed    map[string]bool
}

func CaptureAntigravityDeletion(home string) *AntigravityDeletionProof {
	return CaptureAntigravityDeletionWithMetrics(context.Background(), home, nil)
}

// CaptureAntigravityDeletionWithMetrics counts the summary snapshots it copies
// and stops with ctx. A stopped capture proves nothing.
func CaptureAntigravityDeletionWithMetrics(ctx context.Context, home string, metrics *Metrics) *AntigravityDeletionProof {
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		return nil
	}
	enum := paths.EnumerateRoots()
	if len(enum.Issues) > 0 || enum.Truncated {
		return nil
	}
	proof := &AntigravityDeletionProof{paths: paths, digest: enum.Digest, roots: enum.Roots, summaries: map[string]Source{}, listed: map[string]bool{}}
	for _, root := range enum.Roots {
		if ctx.Err() != nil {
			return nil
		}
		rows, generations, err := antigravitySummaries(ctx, paths, root, paths.Roots(), metrics)
		if err != nil {
			return nil
		}
		for id := range rows {
			proof.listed[id] = true
		}
		for path, generation := range generations {
			proof.summaries[path] = generation
		}
	}
	return proof
}

func (p *AntigravityDeletionProof) Gone(path string) bool {
	if p == nil {
		return false
	}
	id := antigravityLogicalID(path)
	if !platform.AntigravityConversationID(id) || path != platform.AntigravityLogPath(p.paths.Roots()[0], id, platform.AntigravityPrimaryLog) || p.listed[id] {
		return false
	}
	// A rename can preserve the logical roots and directory identities in the
	// digest. The captured paths must also still cover the enumerated roots.
	enum := p.paths.EnumerateRoots()
	if len(enum.Issues) > 0 || enum.Truncated || enum.Digest != p.digest || !slices.Equal(enum.Roots, p.roots) {
		return false
	}
	return antigravityLogsAbsent(p.paths, p.roots, id) && validateAntigravityFiles(p.paths, p.summaries) == nil
}

// Commit publishes a staged removal only while its summary and log absence
// proofs still hold. A false result leaves the previous checkpoint intact.
func (p *AntigravityDeletionProof) Commit(ctx context.Context, db interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}, path string, stage func(*sql.Tx) error) (bool, error) {
	if !p.Gone(path) {
		return false, ctx.Err()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := stage(tx); err != nil {
		return false, err
	}
	if !p.Gone(path) {
		return false, ctx.Err()
	}
	err = tx.Commit()
	return err == nil, err
}

// Validate guards the final commit of an existing cleanup or rebuild transaction.
func (p *AntigravityDeletionProof) Validate(paths []string) error {
	for _, path := range paths {
		if !p.Gone(path) {
			return SourceFailure(antigravityUnreadable(path, ErrSourceChanged), ErrSourceChanged)
		}
	}
	return nil
}

// These placeholders report a retry without recording a synthetic generation.
var errUnconfirmedAntigravityRemoval = fmt.Errorf("%w", ErrSourceChanged)

func WithPendingAntigravityRemovals(sources []Source, paths []string) []Source {
	for _, path := range paths {
		sources = append(sources, antigravityUnreadable(path, errUnconfirmedAntigravityRemoval))
	}
	sortSources(sources)
	return sources
}

func antigravityLogicalID(path string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
}

// antigravityRootRecorded reports a root-level unreadable record in the round's
// sources: the native parent, a native root, or anything at or below the ACP
// container, recognized by shape so that both record keys count.
func antigravityRootRecorded(paths platform.AntigravityPaths, observed map[string]bool) bool {
	roots := paths.Roots()
	if observed[filepath.Dir(roots[0])] {
		return true
	}
	for _, root := range roots {
		if observed[root] {
			return true
		}
	}
	container := paths.ACPContainer()
	for path, unreadable := range observed {
		if unreadable && (path == container || strings.HasPrefix(path, container+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

// antigravitySourceGone requires a round without root-level failures and a
// complete enumeration at the decision that finds neither log in any root.
func antigravitySourceGone(paths platform.AntigravityPaths, id string, rootRecorded bool) bool {
	if !platform.AntigravityConversationID(id) || rootRecorded {
		return false
	}
	return antigravityLogsGone(paths, id)
}

// antigravityLogsGone enumerates the roots again. Only a complete enumeration
// in which neither log of the conversation exists proves absence.
func antigravityLogsGone(paths platform.AntigravityPaths, id string) bool {
	enum := paths.EnumerateRoots()
	return len(enum.Issues) == 0 && !enum.Truncated && antigravityLogsAbsent(paths, enum.Roots, id)
}

// antigravityLogsAbsent reports that both logs are missing under every given
// root. Any error other than absence leaves the answer unknown.
func antigravityLogsAbsent(paths platform.AntigravityPaths, roots []platform.AntigravitySourceRoot, id string) bool {
	for _, root := range roots {
		for _, name := range []string{platform.AntigravityPrimaryLog, platform.AntigravityFullLog} {
			src, err := observeAntigravity(paths, platform.AntigravityLogPath(root.Path, id, name))
			if err != nil || src.Path != "" {
				return false
			}
		}
	}
	return true
}

func AntigravitySourceClient(home, path string) bool {
	gemini := strings.Contains(path, "/.gemini")
	if !gemini && !strings.Contains(path, "/.t3/") {
		return false
	}
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		return false
	}
	// The ACP container and everything below it, including both record keys.
	if container := paths.ACPContainer(); path == container || strings.HasPrefix(path, container+string(filepath.Separator)) {
		return true
	}
	if !gemini {
		return false
	}
	roots := paths.Roots()
	for _, root := range roots {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return path == filepath.Dir(roots[0])
}

// Bound memory used by an individual native line, including its partial tail.
func readAntigravityLine(reader *bufio.Reader) ([]byte, error) {
	line, err := reader.ReadSlice('\n')
	if !errors.Is(err, bufio.ErrBufferFull) {
		return line, err
	}
	complete := append([]byte(nil), line...)
	for errors.Is(err, bufio.ErrBufferFull) {
		line, err = reader.ReadSlice('\n')
		if len(complete)+len(line) > 4<<20 {
			return nil, errAntigravityTranscript
		}
		complete = append(complete, line...)
	}
	return complete, err
}
