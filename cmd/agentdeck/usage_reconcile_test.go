package main

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const openCodeCLISchema = `
CREATE TABLE project (id TEXT PRIMARY KEY, name TEXT, worktree TEXT);
CREATE TABLE session_v2 (
	id TEXT PRIMARY KEY, project_id TEXT REFERENCES project(id) ON DELETE CASCADE,
	time_created INTEGER, fork_session_id TEXT, fork_boundary TEXT,
	tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER,
	tokens_cache_read INTEGER, tokens_cache_write INTEGER, title TEXT, time_updated INTEGER
);
CREATE TABLE session_message (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES session_v2(id) ON DELETE CASCADE,
	time_created INTEGER, seq INTEGER, type TEXT, data TEXT, time_updated INTEGER, UNIQUE(session_id,seq)
);`

// openCodeCLI runs commands over a synthetic OpenCode database below a
// temporary home. The clock and the time zone are fixed.
type openCodeCLI struct {
	t           *testing.T
	home, state string
	now         time.Time
	source      *sql.DB
	seq         int
}

type tokenColumns [5]int64

func newOpenCodeCLI(t *testing.T, at string) *openCodeCLI {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("an OpenCode database is only read where files have a birth time")
	}
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	f := &openCodeCLI{t: t, home: t.TempDir(), state: filepath.Join(t.TempDir(), "state")}
	f.at(at)
	usePinnedDisplayZone(t, location)
	previousNow, previousHome := commandNow, userHomeDir
	commandNow = func() time.Time { return f.now }
	userHomeDir = func() (string, error) { return f.home, nil }
	t.Cleanup(func() { commandNow, userHomeDir = previousNow, previousHome })
	t.Setenv("HOME", f.home)
	t.Setenv("NO_COLOR", "1")
	t.Setenv("COLUMNS", "120")
	waitForDetachedScanCleanup(t, f.state)
	refuseNetwork(t)
	return f
}

func (f *openCodeCLI) at(raw string) {
	f.t.Helper()
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	f.now = at
}

func (f *openCodeCLI) path() string {
	return filepath.Join(f.home, ".local", "share", "opencode", "opencode.db")
}

func (f *openCodeCLI) create(path string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path}).String())
	if err != nil {
		f.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	f.t.Cleanup(func() { db.Close() })
	f.source = db
	f.exec(openCodeCLISchema)
}

func (f *openCodeCLI) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.source.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *openCodeCLI) session(id, project, label string, totals tokenColumns) {
	f.t.Helper()
	f.exec("INSERT OR IGNORE INTO project VALUES (?,?,'/private/worktree')", project, label)
	f.exec(`INSERT INTO session_v2(id,project_id,time_created,title,time_updated) VALUES (?,?,?,'private title',?)`, id, project, f.now.UnixMilli(), f.now.UnixMilli())
	f.totals(id, totals)
}

func (f *openCodeCLI) totals(id string, totals tokenColumns) {
	f.t.Helper()
	f.exec(`UPDATE session_v2 SET tokens_input=?,tokens_output=?,tokens_reasoning=?,tokens_cache_read=?,tokens_cache_write=?,time_updated=? WHERE id=?`,
		totals[0], totals[1], totals[2], totals[3], totals[4], f.now.UnixMilli(), id)
}

func (f *openCodeCLI) message(session, id, provider, model, at string, tokens tokenColumns) {
	f.t.Helper()
	completed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		f.t.Fatal(err)
	}
	ms := completed.UnixMilli()
	f.raw(session, id, ms, fmt.Sprintf(`{"time":{"created":%d,"completed":%d},"model":{"providerID":%q,"id":%q},"finish":"stop",
	  "tokens":{"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}}}`,
		ms-1, ms, provider, model, tokens[0], tokens[1], tokens[2], tokens[3], tokens[4]))
}

func (f *openCodeCLI) raw(session, id string, created int64, data string) {
	f.t.Helper()
	f.seq++
	f.exec("INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data) VALUES (?,?,?,?,?,'assistant',?)", id, session, created, created, f.seq, data)
}

func (f *openCodeCLI) core(query string, args ...any) {
	f.t.Helper()
	db, err := store.Open(f.t.Context(), f.state)
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(f.t.Context(), query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *openCodeCLI) query(query string) (value string) {
	f.t.Helper()
	db, err := store.OpenReadOnly(f.t.Context(), f.state)
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	if err := db.DB.QueryRowContext(f.t.Context(), query).Scan(&value); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return value
}

func (f *openCodeCLI) run(args ...string) (stdout, stderr string, exit int) {
	f.t.Helper()
	var out, errs bytes.Buffer
	exit = execute(append([]string{"--state-dir", f.state}, args...), strings.NewReader(""), &out, &errs)
	return out.String(), errs.String(), exit
}

func (f *openCodeCLI) ok(args ...string) string {
	f.t.Helper()
	out, stderr, exit := f.run(append([]string{"--quiet"}, args...)...)
	if exit != 0 || stderr != "" {
		f.t.Fatalf("%q exited %d: %s", args, exit, stderr)
	}
	if strings.Contains(out, "\x1b") {
		f.t.Fatalf("%q printed ANSI without a terminal", args)
	}
	return out
}

type openCodeEnvelope struct {
	Command     string
	GeneratedAt string `json:"generated_at"`
	Partial     bool
	Warnings    []string
	Error       any
	Data        map[string]any
	Selection   any `json:"session_selection"`
}

func (f *openCodeCLI) json(args ...string) openCodeEnvelope {
	f.t.Helper()
	out, stderr, exit := f.run(append([]string{"--quiet", "--format", "json"}, args...)...)
	var envelope openCodeEnvelope
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || exit != 0 || stderr != "" {
		f.t.Fatalf("%q exited %d, %v: %s%s", args, exit, err, out, stderr)
	}
	return envelope
}

func reconcileArgs(args ...string) []string {
	return append([]string{"usage", "reconcile", "--client", "opencode"}, args...)
}

// stamp puts the clock of the test on what the last scan observed: a scan takes
// its times from the machine.
func (f *openCodeCLI) stamp() {
	f.t.Helper()
	at := f.now.UTC().Format(time.RFC3339Nano)
	f.core("UPDATE logical_container_registrations SET observed_at=?1,history_observed_at=?1", at)
	f.core("UPDATE opencode_session_state SET current_verified_at=?1,current_observed_at=CASE WHEN current_status='finalized' THEN ?1 ELSE current_observed_at END", at)
}

// scanned runs a command whose scan reads what an earlier one listed. A scan
// takes its times from the machine.
func (f *openCodeCLI) scanned(args ...string) string {
	f.t.Helper()
	f.ok("usage", "scan")
	return regexp.MustCompile(`[0-9-]{10} [0-9:]{8} America/Los_Angeles`).ReplaceAllString(f.ok(args...), "TIME")
}

func (f *openCodeCLI) scannedJSON(args ...string) openCodeEnvelope {
	f.t.Helper()
	f.ok("usage", "scan")
	envelope := f.json(args...)
	var stampless func(any)
	stampless = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				stampless(item)
			}
		case map[string]any:
			for key, item := range value {
				if text, ok := item.(string); ok && strings.HasSuffix(key, "as_of") {
					if _, err := time.Parse(time.RFC3339Nano, text); err != nil || !strings.HasSuffix(text, "Z") {
						f.t.Fatalf("%s is %q", key, text)
					}
					value[key] = "TIME"
				}
				stampless(item)
			}
		}
	}
	stampless(any(envelope.Data))
	return envelope
}

// settle scans until the database is read completely. A round of its own
// lists the sessions, so the first import takes more than one command.
func (f *openCodeCLI) settle() {
	f.t.Helper()
	var last openCodeEnvelope
	for range 5 {
		last = f.json(reconcileArgs()...)
		if state := path(last.Data, "source", "reconciliation", "state"); !last.Partial && path(last.Data, "source", "state") == "current" && state == "current" {
			// The round goes on after the command has its result. It would take
			// the result back if the database changed before its end.
			waitForScanCheckpoint(f.t, f.state)
			f.stamp()
			return
		}
	}
	f.t.Fatalf("the database was not read completely: %+v", last)
}

func path(value any, keys ...string) any {
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

func rowsOf(e openCodeEnvelope) []map[string]any {
	var rows []map[string]any
	for _, row := range e.Data["rows"].([]any) {
		rows = append(rows, row.(map[string]any))
	}
	return rows
}

func assertJSON(t *testing.T, when string, got any, want string) {
	t.Helper()
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("%s: %v", when, err)
	}
	if !reflect.DeepEqual(got, expected) {
		encoded, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("%s:\n%s\nwant\n%s", when, encoded, want)
	}
}

func assertText(t *testing.T, when, got, want string) {
	t.Helper()
	if want = strings.TrimPrefix(want, "\n"); got != want {
		t.Fatalf("%s:\n%s\nwant\n%s", when, got, want)
	}
}

// columnsJSON lists the five columns in their order.
func columnsJSON(values ...string) string {
	return fmt.Sprintf(`{"input":%s,"output":%s,"reasoning":%s,"cache_read":%s,"cache_write":%s}`, values[0], values[1], values[2], values[3], values[4])
}

// reconcileSpecimen is the session of the CLI specimens: one of its messages
// was deleted after it was counted.
func reconcileSpecimen(t *testing.T) *openCodeCLI {
	t.Helper()
	f := newOpenCodeCLI(t, "2026-08-18T13:59:00Z")
	f.create(f.path())
	f.session("session-02", "project-01", "Project Alpha", tokenColumns{145, 23, 3, 74, 0})
	f.message("session-02", "a", "provider-a", "model-x", "2026-08-18T06:30:00Z", tokenColumns{40, 10, 2, 24, 0})
	f.message("session-02", "b", "provider-b", "model-x", "2026-08-18T07:30:00Z", tokenColumns{60, 14, 1, 40, 0})
	f.message("session-02", "gone", "provider-a", "model-x", "2026-08-17T20:00:00Z", tokenColumns{25, 4, 0, 10, 0})
	f.settle()
	f.at("2026-08-18T14:00:00Z")
	f.exec("DELETE FROM session_message WHERE id='gone'")
	f.totals("session-02", tokenColumns{120, 19, 3, 64, 0})
	f.settle()
	// The head can be confirmed again after the history was completed.
	f.core("UPDATE opencode_session_state SET current_verified_at='2026-08-18T14:01:00Z'")
	return f
}

const reconcileCurrentHead = `History coverage: complete | TIME
Current reconciliation | Checked: TIME
`

const reconcileCachedHead = `History coverage: complete | 2026-08-18 07:00:00 America/Los_Angeles
Stored results | Sources were not scanned (--no-scan).
Current reconciliation unavailable: Sources were not scanned (--no-scan).
`

const reconcileNoCurrentColumns = `Current input: database total n/a | attributed n/a | difference n/a
Current output: database total n/a | attributed n/a | difference n/a
Current reasoning: database total n/a | attributed n/a | difference n/a
Current cache read: database total n/a | attributed n/a | difference n/a
Current cache write: database total n/a | attributed n/a | difference n/a
`

const reconcileCachedColumns = `Cached input: database total 120 | attributed 100 | difference +20 | retained 25
Cached output: database total 19 | attributed 24 | difference -5 | retained 4
Cached reasoning: database total 3 | attributed 3 | difference 0 | retained 0
Cached cache read: database total 64 | attributed 64 | difference 0 | retained 10
Cached cache write: database total 0 | attributed 0 | difference 0 | retained 0
`

const reconcileNoCoverage = `Coverage: n/a pending, n/a unattributed, n/a without a usage date
`

func TestUsageReconcileOpenCodeText(t *testing.T) {
	f := reconcileSpecimen(t)

	// Without a scan nothing is current. The stored values have a part of their
	// own, with the time they are from.
	assertText(t, "stored sessions", f.ok(reconcileArgs("--no-scan", "--group-by", "session")...), `
OpenCode usage - All history - Session
`+reconcileCachedHead+`
session-02 | Current reconciliation unavailable: Sources were not scanned (--no-scan).
(Project Alpha | project-01)
`+strings.ReplaceAll(reconcileNoCurrentColumns, "\n", " | retained n/a\n")+`Last complete reconciliation | 2026-08-18 07:00:00 America/Los_Angeles
`+reconcileCachedColumns+`
Difference = database total - attributed.
`+reconcileNoCoverage+`Page 1 | 1 result
`)
	assertText(t, "stored projects", f.ok(reconcileArgs("--no-scan")...), `
OpenCode usage - All history - Project
`+reconcileCachedHead+`
Project Alpha | Current reconciliation unavailable: Sources were not scanned (--no-scan).
Project ID: project-01
`+reconcileNoCurrentColumns+`Comparison: unknown
Coverage: partial | 0 comparable, n/a not comparable
Retained usage (separate): n/a
`+reconcileNoCoverage+`Last complete reconciliation | 2026-08-18 07:00:00 America/Los_Angeles
`+reconcileCachedColumns+`Cached retained as of: 2026-08-18 07:00:00 America/Los_Angeles

Difference = database total - attributed.
`+reconcileNoCoverage+`Page 1 | 1 result
`)
	assertText(t, "stored models", f.ok(reconcileArgs("--no-scan", "--group-by", "model")...), `
OpenCode usage - All history - Model
`+reconcileCachedHead+`Attributed only
Current attributed: n/a
Last complete reconciliation | 2026-08-18 07:00:00 America/Los_Angeles
Cached provider-a/model-x  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
Cached provider-b/model-x  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
`+reconcileNoCoverage+`Page 1 | 2 results
`)
	for group, want := range map[string]string{"provider": "Cached provider-a  Input 40  ", "day": "Cached 2026-08-17  Input 40  "} {
		if out := f.ok(reconcileArgs("--no-scan", "--group-by", group)...); !strings.Contains(out, "\nCurrent attributed: n/a\n") || !strings.Contains(out, "\n"+want) {
			t.Fatalf("stored by %s:\n%s", group, out)
		}
	}

	// A scan finds the same head: no line says that the result is stored.
	assertText(t, "session", f.scanned(reconcileArgs("--group-by", "session")...), `
OpenCode usage - All history - Session
`+reconcileCurrentHead+`
session-02 (Project Alpha | project-01)
Token column        Database total   Attributed    Difference
Input                          120          100           +20
Output                          19           24            -5
Reasoning                        3            3             0
Cache read                      64           64             0
Cache write                      0            0             0
Comparison: mixed
Checked: TIME
Retained usage (separate): Input 25; Output 4; Reasoning 0; Cache read 10; Cache write 0
Coverage: 0 pending, 0 unattributed, 0 without a usage date

Difference = database total - attributed.
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 1 result
`)
	assertText(t, "project", f.scanned(reconcileArgs()...), `
OpenCode usage - All history - Project
`+reconcileCurrentHead+`
Project Alpha (project-01)
Token column        Database total   Attributed    Difference
Input                          120          100           +20
Output                          19           24            -5
Reasoning                        3            3             0
Cache read                      64           64             0
Cache write                      0            0             0
Comparison: mixed
Comparable sessions checked through: TIME
Retained usage (separate): Input 25; Output 4; Reasoning 0; Cache read 10; Cache write 0
Retained as of: TIME
Coverage: 0 pending, 0 unattributed, 0 without a usage date

Difference = database total - attributed.
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 1 result
`)
	assertText(t, "model", f.scanned(reconcileArgs("--group-by", "model")...), `
OpenCode usage - All history - Model
`+reconcileCurrentHead+`Attributed only
provider-a/model-x  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
provider-b/model-x  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 2 results
`)
	assertText(t, "provider", f.scanned(reconcileArgs("--group-by", "provider")...), `
OpenCode usage - All history - Provider
`+reconcileCurrentHead+`Attributed only
provider-a  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
provider-b  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 2 results
`)
	// The two messages are an hour apart, on both sides of local midnight.
	assertText(t, "day", f.scanned(reconcileArgs("--group-by", "day")...), `
OpenCode usage - All history - Day
`+reconcileCurrentHead+`Attributed only
2026-08-18  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
2026-08-17  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
Days use America/Los_Angeles
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 2 results
`)
}

func TestUsageReconcileOpenCodeJSON(t *testing.T) {
	f := reconcileSpecimen(t)
	const nulls = `"cumulative":null,"attributed":null,"difference":null,"retained":null,"comparison":"unknown","retained_as_of":null`
	amounts := `"cumulative":` + columnsJSON("120", "19", "3", "64", "0") + `,"attributed":` + columnsJSON("100", "24", "3", "64", "0") + `,
	    "difference":` + columnsJSON("20", "-5", "0", "0", "0") + `,"retained":` + columnsJSON("25", "4", "0", "10", "0") + `,"comparison":"mixed"`
	session := reconcileArgs("--group-by", "session", "--project", "project-01")
	unqualified := func(envelope openCodeEnvelope) map[string]any {
		row := rowsOf(envelope)[0]
		lineage, encoded, _ := strings.Cut(row["session_id"].(string), ":")
		if lineage == "" || encoded != base64.RawURLEncoding.EncodeToString([]byte("session-02")) || row["project_id"] != lineage+":"+base64.RawURLEncoding.EncodeToString([]byte("project-01")) {
			t.Fatalf("qualified IDs %v and %v", row["session_id"], row["project_id"])
		}
		delete(row, "session_id")
		delete(row, "project_id")
		return envelope.Data
	}
	envelope := f.json(append(session, "--no-scan")...)
	if envelope.Command != "usage.reconcile" || envelope.GeneratedAt != "2026-08-18T14:00:00Z" || envelope.Partial || len(envelope.Warnings) != 0 || envelope.Error != nil {
		t.Fatalf("envelope: %+v", envelope)
	}
	assertJSON(t, "stored session", any(unqualified(envelope)), `{
	  "source": {"state":"cached","reason":"no_scan","cached":true,"as_of":"2026-08-18T14:00:00Z",
	    "history_coverage":{"state":"complete","as_of":"2026-08-18T14:00:00Z"},
	    "reconciliation":{"state":"unavailable","reason":"no_scan","as_of":null,"snapshot_as_of":null,"pending_count":null,"unavailable_count":null}},
	  "group_by":"session","filters":{"client":"opencode","project":"project-01"},"page":1,"limit":20,"total_rows":1,
	  "coverage":{"pending":null,"unattributed":null,"without_usage_date":null},
	  "rows":[{"native_session_id":"session-02","native_project_id":"project-01","project_label":"Project Alpha","source_member_state":"unknown",
	    "reconciliation":{"state":"unavailable","reason":"no_scan","as_of":null,"snapshot_as_of":null},`+nulls+`,
	    "coverage":{"pending":null,"unattributed":null,"without_usage_date":null},"last_snapshot":{"as_of":"2026-08-18T14:00:00Z",`+amounts+`}}]}`)
	stored := rowsOf(f.json(reconcileArgs("--no-scan")...))[0]
	delete(stored, "project_id")
	assertJSON(t, "stored project", any(stored), `{"native_project_id":"project-01","project_label":"Project Alpha",
	  "reconciliation":{"state":"unavailable","reason":"no_scan","as_of":null,"snapshot_as_of":null,"pending_count":null,"unavailable_count":null},`+nulls+`,
	  "coverage":{"pending":null,"unattributed":null,"without_usage_date":null},"comparable_sessions":0,"not_comparable_sessions":null,"positive_sessions":0,"negative_sessions":0,
	  "last_snapshot":{"as_of":"2026-08-18T14:00:00Z",`+amounts+`,"retained_as_of":"2026-08-18T14:00:00Z"}}`)
	details := map[string][2]string{
		"provider": {`"provider_id":"provider-a"`, `"provider_id":"provider-b"`},
		"model":    {`"provider_id":"provider-a","model_id":"model-x"`, `"provider_id":"provider-b","model_id":"model-x"`},
		"day":      {`"day":"2026-08-17"`, `"day":"2026-08-18"`},
	}
	columns := [2]string{columnsJSON("40", "10", "2", "24", "0"), columnsJSON("60", "14", "1", "40", "0")}
	rows := func(group, format string) string {
		var rows [2]string
		for i, key := range details[group] {
			rows[i] = fmt.Sprintf(`{%s,`+format+`}`, key, columns[i])
		}
		if group == "day" {
			slices.Reverse(rows[:])
		}
		return "[" + rows[0] + "," + rows[1] + "]"
	}
	for group := range details {
		assertJSON(t, "stored by "+group, f.json(reconcileArgs("--no-scan", "--group-by", group)...).Data["rows"],
			rows(group, `"attributed":null,"last_snapshot":{"as_of":"2026-08-18T14:00:00Z","attributed":%s}`))
	}
	for _, private := range []string{"/private/worktree", "private title", f.home} {
		if out := f.ok(append([]string{"--format", "json"}, reconcileArgs("--no-scan")...)...); strings.Contains(out, private) {
			t.Fatalf("the report exposes %q", private)
		}
	}

	assertJSON(t, "session", any(unqualified(f.scannedJSON(session...))), `{
	  "source": {"state":"current","reason":null,"cached":false,"as_of":"TIME","history_coverage":{"state":"complete","as_of":"TIME"},
	    "reconciliation":{"state":"current","reason":null,"as_of":"TIME","snapshot_as_of":null,"pending_count":0,"unavailable_count":0}},
	  "group_by":"session","filters":{"client":"opencode","project":"project-01"},"page":1,"limit":20,"total_rows":1,
	  "coverage":{"pending":0,"unattributed":0,"without_usage_date":0},
	  "rows":[{"native_session_id":"session-02","native_project_id":"project-01","project_label":"Project Alpha","source_member_state":"present",
	    "reconciliation":{"state":"current","reason":null,"as_of":"TIME","snapshot_as_of":"TIME"},`+amounts+`,"retained_as_of":"TIME",
	    "coverage":{"pending":0,"unattributed":0,"without_usage_date":0},"last_snapshot":null}]}`)
	for group := range details {
		envelope := f.scannedJSON(reconcileArgs("--group-by", group)...)
		assertJSON(t, "by "+group, envelope.Data["rows"], rows(group, `"attributed":%s`))
		if zone, listed := envelope.Data["timezone"]; listed != (group == "day") || listed && zone != "America/Los_Angeles" {
			t.Fatalf("by %s in the time zone %v", group, zone)
		}
	}
}

// The session no longer fits the read budget. What it had is shown apart from
// the current columns, with its own time.
func TestUsageReconcileOpenCodeLastSnapshot(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-12-19T14:00:00Z")
	f.create(f.path())
	f.session("session-02", "project-01", "Project Alpha", tokenColumns{145, 23, 3, 74, 0})
	f.message("session-02", "a", "provider-a", "model-x", "2026-12-19T06:00:00Z", tokenColumns{100, 24, 3, 64, 0})
	f.message("session-02", "gone", "provider-a", "model-x", "2026-12-18T06:00:00Z", tokenColumns{25, 4, 0, 10, 0})
	f.settle()
	f.exec("DELETE FROM session_message WHERE id='gone'")
	f.totals("session-02", tokenColumns{120, 19, 3, 64, 0})
	f.settle()
	f.core("UPDATE opencode_session_state SET current_status='unavailable',current_reason='session_view_limit'")
	f.at("2026-12-20T14:01:00Z")

	assertText(t, "text", f.ok(reconcileArgs("--no-scan", "--group-by", "session")...), `
OpenCode usage - All history - Session
History coverage: complete | 2026-12-19 06:00:00 America/Los_Angeles
Stored results | Sources were not scanned (--no-scan).
Current reconciliation unavailable: Sources were not scanned (--no-scan).

session-02 | Current reconciliation unavailable: session exceeds the read budget.
(Project Alpha | project-01)
`+strings.ReplaceAll(reconcileNoCurrentColumns, "\n", " | retained n/a\n")+`Last complete reconciliation | 2026-12-19 06:00:00 America/Los_Angeles
`+reconcileCachedColumns+`
Difference = database total - attributed.
Coverage: n/a pending, n/a unattributed, n/a without a usage date
Page 1 | 1 result
`)
	envelope := f.json(reconcileArgs("--no-scan", "--group-by", "session")...)
	if envelope.Partial || len(envelope.Warnings) != 0 {
		t.Fatalf("an unavailable reconciliation is no partial read: %+v", envelope)
	}
	assertJSON(t, "source", path(envelope.Data, "source", "reconciliation"), `{"state":"unavailable","reason":"no_scan","as_of":null,"snapshot_as_of":null,"pending_count":null,"unavailable_count":null}`)
	row := rowsOf(envelope)[0]
	for _, key := range []string{"cumulative", "attributed", "difference", "retained", "retained_as_of"} {
		if value, listed := row[key]; !listed || value != nil {
			t.Fatalf("current %s is %v", key, value)
		}
	}
	if row["comparison"] != "unknown" || row["source_member_state"] != "unknown" {
		t.Fatalf("row %v", row)
	}
	assertJSON(t, "reconciliation", row["reconciliation"], `{"state":"unavailable","reason":"session_view_limit","as_of":null,"snapshot_as_of":null}`)
	assertJSON(t, "last snapshot", row["last_snapshot"], `{"as_of":"2026-12-19T14:00:00Z",
	  "cumulative":`+columnsJSON("120", "19", "3", "64", "0")+`,"attributed":`+columnsJSON("100", "24", "3", "64", "0")+`,
	  "difference":`+columnsJSON("20", "-5", "0", "0", "0")+`,"retained":`+columnsJSON("25", "4", "0", "10", "0")+`,"comparison":"mixed"}`)
	assertJSON(t, "stored models", f.json(reconcileArgs("--no-scan", "--group-by", "model")...).Data["rows"], `[{"provider_id":"provider-a","model_id":"model-x","attributed":null,
	  "last_snapshot":{"as_of":"2026-12-19T14:00:00Z","attributed":`+columnsJSON("100", "24", "3", "64", "0")+`}}]`)

	// The same after a scan that has to leave the session as it is.
	f.holdBack("session-02", "unavailable", "session_view_limit")
	envelope = f.scannedJSON(reconcileArgs("--group-by", "session")...)
	assertJSON(t, "scanned source", path(envelope.Data, "source", "reconciliation"), `{"state":"unavailable","reason":"session_view_limit","as_of":null,"snapshot_as_of":null,"pending_count":0,"unavailable_count":1}`)
	row = rowsOf(envelope)[0]
	assertJSON(t, "scanned reconciliation", row["reconciliation"], `{"state":"unavailable","reason":"session_view_limit","as_of":null,"snapshot_as_of":null}`)
	if row["cumulative"] != nil || row["source_member_state"] != "present" || path(row, "last_snapshot", "cumulative", "input") != 120.0 {
		t.Fatalf("scanned row %v", row)
	}
	if rows := f.scannedJSON(reconcileArgs("--group-by", "model")...).Data["rows"]; len(rows.([]any)) != 0 {
		t.Fatalf("models list usage of an unavailable session: %v", rows)
	}
}

// holdBack gives a session a state without current values, and a next attempt
// that no scan of a test reaches.
func (f *openCodeCLI) holdBack(session, status, reason string) {
	f.t.Helper()
	f.core(`UPDATE opencode_session_state SET current_status=?,current_reason=?,
	  current_retry=json_object('inventory','','object',json_extract(head_evidence,'$.current.object'),'attempts',1,'next','2100-01-01T00:00:00Z')
	  WHERE source_key LIKE '%:'||?`, status, reason, base64.RawURLEncoding.EncodeToString([]byte(session)))
}

func TestUsageReconcileOpenCodeMixedScope(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:01:00Z")
	f.create(f.path())
	for _, id := range []string{"session-01", "session-02", "session-03"} {
		f.session(id, "project-01", "Project Alpha", tokenColumns{120, 19, 3, 64, 0})
		f.message(id, "message-"+id, "provider-a", "model-x", "2026-08-18T06:30:00Z", tokenColumns{100, 24, 3, 64, 0})
	}
	f.settle()
	f.holdBack("session-01", "pending", "view_timeout_retry")
	f.holdBack("session-03", "unavailable", "session_view_limit")

	assertText(t, "project", f.scanned(reconcileArgs()...), `
OpenCode usage - All history - Project
History coverage: complete | TIME
Current reconciliation: 1 unavailable | 1 pending

Project Alpha | Current reconciliation: 1 unavailable | 1 pending
Project ID: project-01
Input: database total 120 | attributed 100 | difference +20
Output: database total 19 | attributed 24 | difference -5
Reasoning: database total 3 | attributed 3 | difference 0
Cache read: database total 64 | attributed 64 | difference 0
Cache write: database total 0 | attributed 0 | difference 0
Comparison: mixed
Coverage: partial | 1 comparable, 2 not comparable
Comparable sessions checked through: TIME
Retained usage (separate): Input 0; Output 0; Reasoning 0; Cache read 0; Cache write 0
Retained as of: TIME
Coverage: 0 pending, 0 unattributed, 0 without a usage date

Difference = database total - attributed.
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 1 result
`)
	envelope := f.scannedJSON(reconcileArgs()...)
	row := rowsOf(envelope)[0]
	if row["comparable_sessions"] != 1.0 || row["not_comparable_sessions"] != 2.0 || row["comparison"] != "mixed" ||
		path(row, "cumulative", "input") != 120.0 || path(row, "reconciliation", "pending_count") != 1.0 || path(row, "reconciliation", "unavailable_count") != 1.0 {
		t.Fatalf("project row %v", row)
	}
	sessions := f.scanned(reconcileArgs("--group-by", "session")...)
	timedOut, ready, limited := strings.Index(sessions, "session-01 | Current reconciliation timed out; retry scheduled."), strings.Index(sessions, "session-02 (Project Alpha | project-01)"),
		strings.Index(sessions, "session-03 | Current reconciliation unavailable: session exceeds the read budget.")
	if timedOut < 0 || ready < timedOut || limited < ready {
		t.Fatalf("sessions at %d, %d, %d:\n%s", timedOut, ready, limited, sessions)
	}
	// The other groups only add what is reconciled.
	if out := f.scanned(reconcileArgs("--group-by", "provider")...); !strings.Contains(out, "Current reconciliation: 1 unavailable | 1 pending\nAttributed only\nprovider-a  Input 100  ") {
		t.Fatalf("providers:\n%s", out)
	}
	// What is stored of the project has the last snapshot of each session.
	stored := rowsOf(f.json(reconcileArgs("--no-scan")...))[0]
	if stored["cumulative"] != nil || stored["comparable_sessions"] != 0.0 || path(stored, "last_snapshot", "cumulative", "input") != 360.0 || path(stored, "last_snapshot", "comparison") != "mixed" {
		t.Fatalf("stored project row %v", stored)
	}
	one := f.scannedJSON(reconcileArgs("--session", "session-02")...)
	if path(one.Data, "source", "reconciliation", "state") != "current" || rowsOf(one)[0]["not_comparable_sessions"] != 0.0 {
		t.Fatalf("a filter keeps the coverage of the other sessions: %v", one.Data)
	}
}

// A database that is gone, unreadable or of another format says nothing about
// what is in it: no report may take it for an empty one.
func TestUsageReconcileOpenCodeSourceStates(t *testing.T) {
	garbage := func(f *openCodeCLI) {
		if err := os.WriteFile(f.path(), bytes.Repeat([]byte("not a database\n"), 1000), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	unsupported := func(f *openCodeCLI) {
		f.create(f.path())
		f.exec("ALTER TABLE session_message DROP COLUMN data")
		f.source.Close()
	}
	for _, test := range []struct {
		name                       string
		break_                     func(*openCodeCLI)
		state, reason, first, then string
		partial                    bool
	}{
		{"missing", func(*openCodeCLI) {}, "absent", "missing", "OpenCode database not found.", "OpenCode database not found.", false},
		{"unreadable", garbage, "unavailable", "unreadable", "OpenCode usage unavailable.", "OpenCode database could not be read.", true},
		{"unsupported", unsupported, "unsupported", "opencode_unsupported_schema", "OpenCode database format is not supported.", "OpenCode database format is not supported.", true},
	} {
		t.Run("first/"+test.name, func(t *testing.T) {
			f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
			if err := os.MkdirAll(filepath.Dir(f.path()), 0o700); err != nil {
				t.Fatal(err)
			}
			out, stderr, exit := f.run(append([]string{"--quiet"}, reconcileArgs("--no-scan")...)...)
			if exit != 0 || stderr != "" || out != "OpenCode usage - All history - Project\nNo cached OpenCode usage. Run without --no-scan.\n" {
				t.Fatalf("before a scan: %d %q %q", exit, stderr, out)
			}
			if source := f.json(reconcileArgs("--no-scan")...).Data["source"]; path(source, "state") != "not_scanned" || path(source, "reason") != "no_scan" {
				t.Fatalf("before a scan: %v", source)
			}
			test.break_(f)
			warning := ""
			if test.partial {
				warning = "Warning: scan_incomplete\n"
			}
			if out, stderr, exit := f.run(append([]string{"--quiet"}, reconcileArgs()...)...); exit != 0 || stderr != warning || out != "OpenCode usage - All history - Project\n"+test.first+"\n" {
				t.Fatalf("exit %d, %q:\n%s", exit, stderr, out)
			}
			envelope := f.json(reconcileArgs()...)
			if reason := path(envelope.Data, "source", "reason"); reason != test.reason && !(test.name == "missing" && reason == nil) {
				t.Fatalf("reason %v", reason)
			}
			if path(envelope.Data, "source", "state") != test.state || envelope.Partial != test.partial || envelope.Data["total_rows"] != 0.0 {
				t.Fatalf("result %+v", envelope)
			}
			assertJSON(t, "coverage", envelope.Data["coverage"], `{"pending":null,"unattributed":null,"without_usage_date":null}`)
		})
		t.Run("later/"+test.name, func(t *testing.T) {
			f := reconcileSpecimen(t)
			f.source.Close()
			f.at("2026-08-19T14:00:00Z")
			if err := os.Remove(f.path()); err != nil {
				t.Fatal(err)
			}
			test.break_(f)
			var envelope openCodeEnvelope
			for range 2 {
				envelope = f.json(reconcileArgs("--group-by", "session")...)
			}
			source := envelope.Data["source"]
			if path(source, "state") != "cached" || path(source, "cached") != true || path(source, "as_of") != "2026-08-18T14:00:00Z" ||
				path(source, "history_coverage", "as_of") != "2026-08-18T14:00:00Z" || path(source, "history_coverage", "state") == "complete" || path(source, "reconciliation", "as_of") != nil {
				t.Fatalf("source %v", source)
			}
			if reason := path(source, "reason"); reason != test.reason {
				t.Fatalf("reason %v", reason)
			}
			if !envelope.Partial || !slices.Contains(envelope.Warnings, "source_coverage_partial") {
				t.Fatalf("warnings %v", envelope.Warnings)
			}
			// The store does not keep why a database cannot be read.
			stored := f.json(reconcileArgs("--no-scan")...).Data["source"]
			if reason := path(stored, "reason"); path(stored, "state") != "cached" || reason != map[bool]string{true: "missing", false: "unreadable"}[test.name == "missing"] {
				t.Fatalf("stored source %v", stored)
			}
			row := rowsOf(envelope)[0]
			if row["cumulative"] != nil || row["attributed"] != nil || row["retained"] != nil || path(row, "reconciliation", "state") != "unavailable" ||
				path(row, "last_snapshot", "as_of") != "2026-08-18T14:00:00Z" || path(row, "last_snapshot", "cumulative", "input") != 120.0 || path(row, "last_snapshot", "retained", "input") != 25.0 {
				t.Fatalf("row %v", row)
			}
			out, _, _ := f.run(append([]string{"--quiet"}, reconcileArgs("--group-by", "session")...)...)
			for _, want := range []string{"Stored results | " + test.then, "Last complete reconciliation | 2026-08-18 07:00:00 America/Los_Angeles",
				"Current input: database total n/a | attributed n/a | difference n/a | retained n/a", "Cached input: database total 120 | attributed 100 | difference +20 | retained 25"} {
				if !strings.Contains(out, want) {
					t.Fatalf("no %q in\n%s", want, out)
				}
			}
			if strings.Contains(out, "No OpenCode usage in this database.") {
				t.Fatalf("an unread database is reported as empty:\n%s", out)
			}
			assertJSON(t, "days that are not current", f.json(reconcileArgs("--group-by", "day")...).Data["rows"], `[
			  {"day":"2026-08-18","attributed":null,"last_snapshot":{"as_of":"2026-08-18T14:00:00Z","attributed":`+columnsJSON("60", "14", "1", "40", "0")+`}},
			  {"day":"2026-08-17","attributed":null,"last_snapshot":{"as_of":"2026-08-18T14:00:00Z","attributed":`+columnsJSON("40", "10", "2", "24", "0")+`}}]`)
			if out, _, _ := f.run(append([]string{"--quiet"}, reconcileArgs()...)...); !strings.Contains(out, "Current input: database total n/a | attributed n/a | difference n/a\n") || !strings.Contains(out, "Cached input: database total 120 | attributed 100 | difference +20 | retained 25\n") {
				t.Fatalf("project:\n%s", out)
			}
			// What was counted stays in the combined reports, with their
			// warning of a source that was not read.
			for _, command := range [][]string{{"summary"}, {"stats", "--period", "all"}} {
				args := append(append([]string{"usage"}, command...), "--no-scan")
				report := f.json(args...)
				tokens := path(report.Data, "tokens", "input_tokens")
				if command[0] == "stats" {
					tokens = path(report.Data, "totals", "input_tokens")
				}
				if tokens != 125.0 || !report.Partial || !slices.Contains(report.Warnings, "source_coverage_partial") {
					t.Fatalf("%s has %v input tokens, partial %v, warnings %v", command[0], tokens, report.Partial, report.Warnings)
				}
				if _, stderr, exit := f.run(args...); exit != 0 || !strings.Contains(stderr, "source_coverage_partial: ") {
					t.Fatalf("%s exited %d: %s", command[0], exit, stderr)
				}
			}
		})
	}

	t.Run("empty", func(t *testing.T) {
		f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
		f.create(f.path())
		assertText(t, "an empty database", f.scanned(reconcileArgs()...), `
OpenCode usage - All history - Project
History coverage: complete | TIME
Current reconciliation: no current session
No OpenCode usage in this database.
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 0 results
`)

		// What the scan found is no statement about the database now.
		f.at("2026-08-18T15:00:00Z")
		f.session("s", "p", "Project", tokenColumns{11, 1, 0, 0, 0})
		f.message("s", "a", "provider-a", "model-x", "2026-08-18T14:30:00Z", tokenColumns{11, 1, 0, 0, 0})
		stored := func(when, reason string, args ...string) {
			t.Helper()
			for _, group := range []string{"project", "session", "provider", "model", "day"} {
				out, _, _ := f.run(append([]string{"--quiet"}, reconcileArgs(append(args, "--group-by", group)...)...)...)
				if strings.Contains(out, "No OpenCode usage in this database.") || !strings.Contains(out, "\nStored results | "+reason+"\n") || !strings.Contains(out, "\nNo matching rows on this page.\n") {
					t.Fatalf("%s by %s:\n%s", when, group, out)
				}
			}
		}
		stored("not scanned", "Sources were not scanned (--no-scan).", "--no-scan")
		f.exec("ALTER TABLE session_message RENAME COLUMN data TO content")
		stored("unsupported", "OpenCode database format is not supported.")
	})
}

// State from before the history pages has no OpenCode usage. That is an answer
// like that of a new state, not a request to upgrade it.
func TestUsageReconcileOpenCodeOlderState(t *testing.T) {
	withTestHome(t, t.TempDir())
	state := oldState(t)
	for _, group := range reconcileGroups {
		var out bytes.Buffer
		args := append([]string{"--state-dir", state}, reconcileArgs("--no-scan", "--group-by", group)...)
		if err := run(args, strings.NewReader(""), &out); err != nil || !strings.HasSuffix(out.String(), "\nNo cached OpenCode usage. Run without --no-scan.\n") {
			t.Fatalf("by %s: %v\n%s", group, err, out.String())
		}
	}
	if got, want := stateVersions(t, state), [3]int{42, 1, 1}; got != want {
		t.Fatalf("state versions %v, want %v", got, want)
	}
}

// Another readable database takes over the slot. Its sessions are current, and
// the usage of the old one stays as retained.
func TestUsageReconcileOpenCodeReplacedDatabase(t *testing.T) {
	f := reconcileSpecimen(t)
	f.source.Close()
	if err := os.Rename(f.path(), f.path()+".old"); err != nil {
		t.Fatal(err)
	}
	f.at("2026-08-19T14:00:00Z")
	f.create(f.path())
	f.session("session-90", "project-09", "Project New", tokenColumns{7, 3, 0, 0, 0})
	f.message("session-90", "new", "provider-c", "model-y", "2026-08-19T13:00:00Z", tokenColumns{7, 3, 0, 0, 0})

	// Stored results do not open the database, whatever is there now, and start
	// no scan. One scan alone would only list the new database.
	scans := func() string {
		return f.query("SELECT group_concat(inventory_id) FROM (SELECT inventory_id FROM inventory_runs ORDER BY inventory_id)")
	}
	before := scans()
	if out := f.ok(reconcileArgs("--no-scan", "--group-by", "session")...); !strings.Contains(out, "session-02 | ") || strings.Contains(out, "session-90") {
		t.Fatalf("--no-scan read the source:\n%s", out)
	}
	if got := scans(); got != before {
		t.Fatalf("--no-scan changed the scans from %s to %s", before, got)
	}
	f.settle()
	if scans() == before {
		t.Fatal("a scan leaves no trace to compare")
	}
	envelope := f.json(reconcileArgs("--no-scan", "--group-by", "session")...)
	rows := rowsOf(envelope)
	if len(rows) != 2 || rows[0]["native_session_id"] != "session-02" || rows[1]["native_session_id"] != "session-90" {
		t.Fatalf("rows %v", rows)
	}
	if rows[0]["source_member_state"] != "absent" || rows[0]["cumulative"] != nil || rows[0]["attributed"] != nil || rows[0]["difference"] != nil ||
		rows[0]["retained_as_of"] != "2026-08-19T14:00:00Z" {
		t.Fatalf("old session %v", rows[0])
	}
	assertJSON(t, "retained", rows[0]["retained"], columnsJSON("125", "28", "3", "74", "0"))
	assertJSON(t, "new session", path(rows[1], "last_snapshot", "cumulative"), columnsJSON("7", "3", "0", "0", "0"))
	out := f.ok(reconcileArgs("--no-scan", "--group-by", "session")...)
	for _, want := range []string{"session-02 (Project Alpha | project-01) | Source row not present\nCurrent input: database total n/a | attributed n/a | difference n/a\n",
		"Retained usage (separate): Input 125; Output 28; Reasoning 3; Cache read 74; Cache write 0\nRetained as of: 2026-08-19 07:00:00 America/Los_Angeles\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if tokens := path(f.json("usage", "summary", "--no-scan").Data, "tokens", "input_tokens"); tokens != 132.0 {
		t.Fatalf("summary has %v input tokens", tokens)
	}
}

func TestUsageReconcileOpenCodeUnknownValues(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	f.create(f.path())
	f.session("s", "p", "Project", tokenColumns{10, 5, 0, 0, 0})
	f.exec("UPDATE session_v2 SET tokens_reasoning=NULL")
	f.message("s", "ok", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{10, 5, 0, 0, 0})
	f.raw("s", "running", f.now.UnixMilli(), `{"time":{"created":1},"model":{"providerID":"provider-a","id":"model-x"},"tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}`)
	f.settle()
	envelope := f.scannedJSON(reconcileArgs("--group-by", "session")...)
	row := rowsOf(envelope)[0]
	if path(row, "cumulative", "reasoning") != nil || path(row, "difference", "reasoning") != nil || path(row, "difference", "cache_read") != 0.0 {
		t.Fatalf("row %v", row)
	}
	if path(envelope.Data, "coverage", "pending") != 1.0 {
		t.Fatalf("coverage %v", envelope.Data["coverage"])
	}
	out := f.scanned(reconcileArgs("--group-by", "session")...)
	for _, want := range []string{"Reasoning                      n/a            0           n/a\n", "Cache read                       0            0             0\n", "Coverage: 1 pending, 0 unattributed, 0 without a usage date\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
}

func TestUsageReconcileOpenCodeFiltersAndPages(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	f.create(f.path())
	for i := 1; i <= 5; i++ {
		id, project := fmt.Sprintf("session-%02d", i), "project-b"
		if i > 3 {
			project = "project-a"
		}
		tokens := tokenColumns{int64(i), 1, 0, 0, 0}
		f.session(id, project, "Same name", tokens)
		f.message(id, "message-"+id, "provider-"+strconv.Itoa(i), "model-x", "2026-08-18T10:00:00Z", tokens)
	}
	f.settle()
	ids := func(key string, args ...string) (ids []string, envelope openCodeEnvelope) {
		envelope = f.json(reconcileArgs(append([]string{"--no-scan"}, args...)...)...)
		for _, row := range rowsOf(envelope) {
			ids = append(ids, row[key].(string))
		}
		return ids, envelope
	}
	projects, envelope := ids("native_project_id")
	if !slices.Equal(projects, []string{"project-a", "project-b"}) {
		t.Fatalf("projects %v", projects)
	}
	qualifiedProject := rowsOf(envelope)[1]["project_id"].(string)
	all, envelope := ids("native_session_id", "--group-by", "session")
	if len(all) != 5 || !slices.IsSorted(all) {
		t.Fatalf("sessions %v", all)
	}
	qualifiedSession := rowsOf(envelope)[1]["session_id"].(string)
	for _, project := range []string{"project-b", qualifiedProject} {
		// The filter comes before the page, whose size changes no total.
		page, envelope := ids("native_session_id", "--group-by", "session", "--project", project, "--limit", "2", "--page", "2")
		if !slices.Equal(page, []string{"session-03"}) || envelope.Data["total_rows"] != 3.0 || envelope.Data["page"] != 2.0 || envelope.Data["limit"] != 2.0 {
			t.Fatalf("second page of %s: %v of %v", project, page, envelope.Data["total_rows"])
		}
		providers, _ := ids("provider_id", "--group-by", "provider", "--project", project)
		if !slices.Equal(providers, []string{"provider-1", "provider-2", "provider-3"}) {
			t.Fatalf("providers of %s: %v", project, providers)
		}
	}
	for _, session := range []string{"session-02", qualifiedSession} {
		if one, _ := ids("native_session_id", "--group-by", "session", "--session", session, "--project", "project-b"); !slices.Equal(one, []string{"session-02"}) {
			t.Fatalf("session %s: %v", session, one)
		}
	}
	for _, args := range [][]string{{"--session", "unknown"}, {"--session", "session-02", "--project", "project-a"}, {"--page", "9"}, {"--page", "9223372036854775807", "--limit", "200"}} {
		none, _ := ids("native_session_id", append([]string{"--group-by", "session"}, args...)...)
		out := f.ok(reconcileArgs(append([]string{"--no-scan"}, args...)...)...)
		if len(none) != 0 || !strings.Contains(out, "\nNo matching rows on this page.\n") || strings.Contains(out, "No OpenCode usage in this database.") {
			t.Fatalf("%v: %v\n%s", args, none, out)
		}
	}

	// A native ID of two databases is no key.
	f.core(`INSERT INTO opencode_session_state(source_key,container_slot) VALUES (?,'local-db')`, "opencode:db-session:other:"+base64.RawURLEncoding.EncodeToString([]byte("session-02")))
	out, stderr, exit := f.run(append([]string{"--format", "json"}, reconcileArgs("--no-scan", "--session", "session-02")...)...)
	if out != "" || exit != 2 || !strings.Contains(stderr, `"invalid_argument"`) || !strings.Contains(stderr, "qualified") {
		t.Fatalf("ambiguous ID: exit %d, %q, %s", exit, out, stderr)
	}
	if one, _ := ids("native_session_id", "--group-by", "session", "--session", qualifiedSession); !slices.Equal(one, []string{"session-02"}) {
		t.Fatalf("qualified ID: %v", one)
	}
}

func TestUsageReconcileOpenCodeArguments(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	previous := userHomeDir
	home := t.TempDir()
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = previous })
	for _, args := range [][]string{
		{}, {"--client", ""}, {"--client", "codex"}, {"--client", "OpenCode"},
		reconcileArgs("--group-by", "month")[2:], reconcileArgs("--group-by", "")[2:],
		reconcileArgs("--page", "0")[2:], reconcileArgs("--page", "-1")[2:], reconcileArgs("--page", "x")[2:],
		reconcileArgs("--limit", "0")[2:], reconcileArgs("--limit", "201")[2:],
		reconcileArgs("extra")[2:], reconcileArgs("--provider", "provider-a")[2:],
	} {
		var out, stderr bytes.Buffer
		exit := execute(append([]string{"--state-dir", state, "--format", "json", "usage", "reconcile"}, args...), strings.NewReader(""), &out, &stderr)
		var envelope struct {
			Command string
			Error   struct{ Code string }
		}
		if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil || exit != 2 || out.Len() != 0 || envelope.Command != "usage.reconcile" || envelope.Error.Code != "invalid_argument" {
			t.Errorf("%q: exit %d, stdout %q, stderr %s", args, exit, out.String(), stderr.String())
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("a rejected command made the state directory: %v", err)
	}
	for _, args := range [][]string{{"--limit", "200", "--page", "3"}, {"--group-by", "project"}, {"--group-by", "session"}, {"--group-by", "provider"}, {"--group-by", "model"}, {"--group-by", "day"}} {
		var out, stderr bytes.Buffer
		if exit := execute(append([]string{"--state-dir", state, "--quiet"}, reconcileArgs(append(args, "--no-scan")...)...), strings.NewReader(""), &out, &stderr); exit != 0 {
			t.Errorf("%q: exit %d, %s", args, exit, stderr.String())
		}
	}
}

func TestUsageReconcileOpenCodeWidths(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	f.create(f.path())
	longID := "session-" + strings.Repeat("0123456789", 6)
	longName := "项目甲 e\u0301 🚀 " + strings.TrimSpace(strings.Repeat("很长的名称 ", 12))
	f.session(longID, "project-01", longName, tokenColumns{1234567890, 19, 3, 64, 0})
	f.message(longID, "a", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{100, 24, 3, 64, 0})
	f.settle()
	for _, width := range []int{20, 40, 79, 80, 120} {
		t.Setenv("COLUMNS", strconv.Itoa(width))
		for _, group := range append([]string{"current project", "current session"}, reconcileGroups...) {
			group, current := strings.CutPrefix(group, "current ")
			var out string
			if current {
				out = f.scanned(reconcileArgs("--group-by", group)...)
			} else {
				out = f.ok(reconcileArgs("--no-scan", "--group-by", group)...)
			}
			for _, line := range strings.Split(out, "\n") {
				if statsVisibleWidth(line) > width && strings.Contains(strings.TrimSpace(line), " ") && !strings.Contains(line, longID) {
					t.Errorf("%s at %d columns: %q has %d", group, width, line, statsVisibleWidth(line))
				}
			}
			if strings.ContainsAny(out, "\x1b\r") || strings.Contains(out, "—") || strings.Contains(out, "·") {
				t.Errorf("%s at %d columns has escapes or decoration:\n%q", group, width, out)
			}
			// Nothing is cut: every width prints the same words.
			words := strings.Join(strings.Fields(out), " ")
			var want []string
			switch group {
			case "session":
				want = []string{longID, "1234567890", "+1234567790"}
			case "project":
				want = []string{longName, "project-01", "+1234567790"}
			case "model":
				want = []string{"provider-a/model-x", "Cache write 0"}
			}
			for _, text := range want {
				if !strings.Contains(words, text) {
					t.Errorf("%s at %d columns has no %q:\n%s", group, width, text, out)
				}
			}
			if table := strings.Contains(out, "Token column"); table != (current && width >= 80) {
				t.Errorf("%s at %d columns: table %v", group, width, table)
			}
		}
	}

	var styled bytes.Buffer
	report := reconcileReport{GroupBy: "day", Page: 1, Source: reconcileSource{State: reconcileUnavailable}}
	if err := renderUsageReconcile(&styled, report, usageTextRenderOptions{width: 80, color: true}); err != nil {
		t.Fatal(err)
	}
	if out := styled.String(); !strings.Contains(out, "\x1b[") || !strings.Contains(out, "OpenCode usage — All history — Day") {
		t.Fatalf("a terminal has no style: %q", out)
	}

	// Whatever a stored name has, it moves no cursor and starts no line.
	var plain bytes.Buffer
	report = reconcileReport{GroupBy: "project", Page: 1, TotalRows: 1, Source: reconcileSource{State: reconcileCurrent},
		Rows: []any{reconcileProjectRow{NativeProjectID: "project-01", ProjectLabel: "one\ntwo\x1b[31mred\x1b[0m\r\x07"}}}
	if err := renderUsageReconcile(&plain, report, usageTextRenderOptions{width: 80}); err != nil {
		t.Fatal(err)
	}
	if out := plain.String(); strings.ContainsAny(out, "\x1b\r\x07") || strings.Contains(out, "\ntwo") || !strings.Contains(out, "project-01") {
		t.Fatalf("control characters in %q", out)
	}
}

// The database of a redirected data directory is not the one of this home.
func TestUsageReconcileOpenCodeStandardRootOnly(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	redirected := t.TempDir()
	t.Setenv("XDG_DATA_HOME", redirected)
	f.create(filepath.Join(redirected, "opencode", "opencode.db"))
	f.session("redirected", "p", "Project", tokenColumns{1, 1, 0, 0, 0})
	f.message("redirected", "a", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{1, 1, 0, 0, 0})
	for range 3 {
		if state := path(f.json(reconcileArgs()...).Data, "source", "state"); state != "absent" {
			t.Fatalf("source is %v", state)
		}
	}
	f.create(f.path())
	f.session("standard", "p", "Project", tokenColumns{1, 1, 0, 0, 0})
	f.message("standard", "b", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{1, 1, 0, 0, 0})
	f.settle()
	if rows := rowsOf(f.json(reconcileArgs("--no-scan", "--group-by", "session")...)); len(rows) != 1 || rows[0]["native_session_id"] != "standard" {
		t.Fatalf("rows %v", rows)
	}
}

// A session waits for its next attempt. The reports that scan first leave it
// waiting, and the two commands that are a scan do not.
func TestUsageReconcileOpenCodeRetryDelay(t *testing.T) {
	for _, command := range [][]string{{"scan"}, {"usage", "scan"}} {
		f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
		f.create(f.path())
		f.session("s", "p", "Project", tokenColumns{1, 1, 0, 0, 0})
		f.message("s", "a", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{1, 1, 0, 0, 0})
		f.settle()
		f.core(`UPDATE opencode_session_state SET current_status='pending',current_reason='view_timeout_retry',
		  current_retry=json_object('inventory','','object',json_extract(head_evidence,'$.current.object'),'attempts',1,'next','2100-01-01T00:00:00Z')`)
		// The second round of each command reads what the first one listed.
		state := func(args ...string) string {
			f.ok(args...)
			f.ok(args...)
			return f.query("SELECT current_status FROM opencode_session_state")
		}
		for _, args := range [][]string{reconcileArgs(), {"usage", "summary"}, {"usage", "stats", "--client", "opencode"}, {"session", "scan"}, reconcileArgs()} {
			if got := state(args...); got != "pending" {
				t.Fatalf("%q went around the delay: %v", args, got)
			}
		}
		if got := state(command...); got != "finalized" {
			t.Fatalf("%q did not try again: %v", command, got)
		}
	}
}

// The report is the only output on stdout, and what is missing goes to stderr
// also when the progress is quiet.
func TestUsageReconcileOpenCodeStreams(t *testing.T) {
	f := reconcileSpecimen(t)
	f.source.Close()
	if err := os.WriteFile(f.path(), bytes.Repeat([]byte("not a database\n"), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, quiet := range []bool{true, false} {
		args := reconcileArgs()
		if quiet {
			args = append([]string{"--quiet"}, args...)
		}
		out, stderr, exit := f.run(args...)
		if exit != 0 || !strings.HasPrefix(out, "OpenCode usage - All history - Project\n") || strings.Contains(out, "Warning") || !strings.Contains(stderr, "Warning: scan_incomplete\n") {
			t.Fatalf("quiet %v: exit %d\nstdout %s\nstderr %s", quiet, exit, out, stderr)
		}
		out, stderr, exit = f.run(append([]string{"--format", "json"}, args...)...)
		var envelope openCodeEnvelope
		if err := json.Unmarshal([]byte(out), &envelope); err != nil || exit != 0 || !envelope.Partial || !slices.Contains(envelope.Warnings, "scan_incomplete") || strings.Contains(stderr, "Warning") {
			t.Fatalf("quiet %v: exit %d, %v\nstdout %s\nstderr %s", quiet, exit, err, out, stderr)
		}
		if strings.Contains(out+stderr, f.home) {
			t.Fatalf("a failure names the path: %s%s", out, stderr)
		}
	}
	scan := f.json("usage", "scan")
	if want := `opencode_db ".local/share/opencode/opencode.db": `; !scan.Partial || len(scan.Warnings) != 1 || !strings.HasPrefix(scan.Warnings[0], want) {
		t.Fatalf("usage scan: partial %v, warnings %q", scan.Partial, scan.Warnings)
	}
}
