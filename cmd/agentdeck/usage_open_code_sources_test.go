package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/watch"
)

// sourceChecks are the unreadable sources that doctor lists.
func (f *openCodeCLI) sourceChecks(args ...string) []any {
	f.t.Helper()
	var checks []any
	for _, check := range f.json(append([]string{"doctor"}, args...)...).Data["checks"].([]any) {
		if path(check, "name") == "source" {
			checks = append(checks, check)
		}
	}
	return checks
}

// A database that a scan could not read stays in the health report until a
// scan reads it again, as a session file does.
func TestOpenCodeSourceFailureReachesHealth(t *testing.T) {
	const check = `[{"name":"source","status":"warning","code":"source_unreadable","resource":"opencode_db","reason":"REASON","count":1}]`
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	f.ok("usage", "scan")
	if checks := f.sourceChecks(); len(checks) != 0 {
		t.Fatalf("a database that was never there is a problem: %v", checks)
	}

	f.create(f.path())
	f.session("s", "p", "Project", tokenColumns{1, 1, 0, 0, 0})
	f.exec("ALTER TABLE session_message RENAME COLUMN data TO content")
	if scan := f.json("usage", "scan"); !scan.Partial {
		t.Fatalf("scan %+v", scan)
	}
	unsupported := strings.Replace(check, "REASON", "opencode_unsupported_schema", 1)
	assertJSON(t, "unsupported", any(f.sourceChecks()), unsupported)
	assertJSON(t, "unsupported, full", any(f.sourceChecks("--full")), unsupported)
	if out := f.ok("--format", "json", "doctor"); strings.Contains(out, "opencode.db") {
		t.Fatalf("a health check names the path:\n%s", out)
	}
	snapshot := f.json("desktop", "snapshot", "--wire-version", "1")
	var projected []any
	for _, check := range path(snapshot.Data, "health", "checks").([]any) {
		if path(check, "name") == "source" {
			projected = append(projected, []any{path(check, "resource"), path(check, "reason"), path(check, "count")})
		}
	}
	assertJSON(t, "desktop", any(projected), `[["opencode_db","opencode_unsupported_schema",1]]`)

	// The scan that only lists the repaired database has not read it yet.
	f.exec("ALTER TABLE session_message RENAME COLUMN content TO data")
	f.settle()
	if checks := f.sourceChecks(); len(checks) != 0 {
		t.Fatalf("after the database was read: %v", checks)
	}

	// One that was counted before is missed when it is gone.
	f.source.Close()
	gone := filepath.Join(t.TempDir(), "opencode.db")
	if err := os.Rename(f.path(), gone); err != nil {
		t.Fatal(err)
	}
	f.json("usage", "scan")
	assertJSON(t, "missing", any(f.sourceChecks()), strings.Replace(check, "REASON", "source_disappeared", 1))
}

const openCodeInput = "SELECT coalesce(sum(input_tokens),0) FROM usage_events WHERE client='opencode'"

// openCodeSources has one counted OpenCode call of 11 input tokens and a Codex
// file that no scan has seen.
func openCodeSources(t *testing.T) *openCodeCLI {
	t.Helper()
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	f.create(f.path())
	f.session("s", "p", "Project", tokenColumns{11, 1, 0, 0, 0})
	f.message("s", "a", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{11, 1, 0, 0, 0})
	f.settle()
	f.codexFile("first")
	return f
}

func (f *openCodeCLI) codexFile(id string) {
	f.t.Helper()
	dir := filepath.Join(f.home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	content := `{"timestamp":"2026-08-18T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `"}}
{"timestamp":"2026-08-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5"}}
{"timestamp":"2026-08-18T10:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":5,"output_tokens":1},"last_token_usage":{"input_tokens":5,"output_tokens":1}}}}
`
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *openCodeCLI) wantInput(when, want string) {
	f.t.Helper()
	if got := f.query(openCodeInput); got != want {
		f.t.Fatalf("%s: %s OpenCode input tokens, want %s", when, got, want)
	}
}

// A rebuild reads the whole database again. A scan only reads what changed,
// before the rebuild and after it.
func TestUsageRebuildReadsOpenCode(t *testing.T) {
	f := openCodeSources(t)
	forget := func(when string) {
		f.core("DELETE FROM usage_events WHERE client='opencode' AND event_id='a'")
		for range 2 {
			f.ok("usage", "scan")
		}
		if got := f.query("SELECT count(*) FROM usage_events WHERE client='opencode' AND event_id='a'"); got != "0" {
			t.Fatalf("%s: a scan read an unchanged session again", when)
		}
	}
	forget("before a rebuild")
	f.message("s", "b", "provider-a", "model-x", "2026-08-18T15:00:00Z", tokenColumns{7, 1, 0, 0, 0})
	rebuild := f.json("usage", "rebuild")
	f.wantInput("after a rebuild", "18")
	if rebuild.Partial || len(rebuild.Warnings) != 0 || rebuild.Data["imported"] != 2.0 || rebuild.Data["files"] != 1.0 {
		t.Fatalf("rebuild %+v", rebuild)
	}
	if source := f.json(reconcileArgs("--no-scan")...).Data["source"]; path(source, "history_coverage", "state") != "complete" {
		t.Fatalf("after a rebuild: %v", source)
	}
	forget("after a rebuild")

	// A database that is gone is no failure, and keeps what it had.
	f.json("usage", "rebuild")
	f.wantInput("after another rebuild", "18")
	f.source.Close()
	if err := os.Rename(f.path(), f.path()+".old"); err != nil {
		t.Fatal(err)
	}
	if rebuild := f.json("usage", "rebuild"); rebuild.Partial {
		t.Fatalf("without the database: %+v", rebuild)
	}
	f.wantInput("without the database", "18")
}

// A database that cannot be read leaves the rebuild partial, and what it had
// as it was. The next scans finish what the rebuild could not.
func TestUsageRebuildKeepsUnreadOpenCode(t *testing.T) {
	f := openCodeSources(t)
	const checkpoint = "SELECT group_concat(key||'='||value) FROM (SELECT * FROM settings WHERE key LIKE 'watch.fingerprint.usage%' ORDER BY key)"
	before := f.query(checkpoint)
	if strings.Count(before, "=") != 2 {
		t.Fatalf("watch checkpoint %q", before)
	}
	f.exec("ALTER TABLE session_message RENAME COLUMN data TO content")
	rebuild := f.json("usage", "rebuild")
	if want := []string{`opencode_db ".local/share/opencode/opencode.db": opencode_unsupported_schema`, "usage_source_rebuild_failed"}; !rebuild.Partial || !slices.Equal(rebuild.Warnings, want) {
		t.Fatalf("partial %v, warnings %q", rebuild.Partial, rebuild.Warnings)
	}
	f.wantInput("after a partial rebuild", "11")
	if got := f.query("SELECT count(*) FROM usage_events WHERE client='codex'"); got != "1" {
		t.Fatalf("the files of a partial rebuild have %s events", got)
	}
	if after := f.query(checkpoint); after != before {
		t.Fatalf("a partial rebuild moved the watch checkpoint from %q to %q", before, after)
	}
	if out, stderr, exit := f.run("--quiet", "usage", "rebuild"); exit != 0 || !strings.Contains(stderr+out, "opencode_unsupported_schema") {
		t.Fatalf("quiet rebuild: exit %d, %s%s", exit, out, stderr)
	}

	f.exec("ALTER TABLE session_message RENAME COLUMN content TO data")
	f.core("DELETE FROM usage_events WHERE client='opencode'")
	for range 2 {
		f.ok("usage", "scan")
	}
	f.wantInput("after the scans that followed", "11")

	// The database that was read does not move the checkpoint past a file that
	// was not.
	before = f.query(checkpoint)
	f.message("s", "b", "provider-a", "model-x", "2026-08-18T15:00:00Z", tokenColumns{7, 1, 0, 0, 0})
	file := filepath.Join(f.home, ".codex", "sessions", "first.jsonl")
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	if rebuild := f.json("usage", "rebuild"); !rebuild.Partial {
		t.Fatalf("a rebuild without a file: %+v", rebuild)
	}
	f.wantInput("after a rebuild without a file", "18")
	if after := f.query(checkpoint); after != before {
		t.Fatalf("a rebuild without a file moved the watch checkpoint from %q to %q", before, after)
	}
}

// A watch that starts reads a database only if it changed since the last
// checkpoint, whatever other source did, or if its last read has to be retried.
func TestWatchReadsOnlyChangedOpenCode(t *testing.T) {
	f := openCodeSources(t)
	const verified = "SELECT current_verified_at FROM opencode_session_state WHERE current_status='finalized'"
	const failure = "SELECT value FROM settings WHERE key='scan.source_failures.database'"
	scanned := func(when string) (read bool) {
		t.Helper()
		before := f.query(verified)
		f.codexFile(when)
		f.watchUsage(func(event watch.Event, _ int) bool {
			if event.Type != "scan_completed" || event.Changes != 1 {
				t.Errorf("%s: event %+v", when, event)
			}
			return true
		})
		return f.query(verified) != before
	}
	f.ok("usage", "scan")
	waitForScanCheckpoint(t, f.state)
	if scanned("other-source") {
		t.Fatal("a watch read an unchanged database again")
	}

	// The same database, but its last read failed and can be retried.
	kept, err := os.ReadFile(f.path())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path(), bytes.Repeat([]byte("not a database\n"), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok("--quiet", "usage", "scan")
	waitForScanCheckpoint(t, f.state)
	recorded := f.query(failure)
	if err := os.WriteFile(f.path(), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.ok("usage", "scan")
		waitForScanCheckpoint(t, f.state)
	}
	if scanned("after-the-repair") {
		t.Fatal("a watch read a database again that a scan had read")
	}
	f.core("INSERT OR REPLACE INTO settings(key,value) VALUES('scan.source_failures.database',?)", recorded)
	if !scanned("after-a-failure") {
		t.Fatal("a watch did not retry a failed read")
	}
	if left := f.query("SELECT count(*) FROM settings WHERE key='scan.source_failures.database'"); left != "0" {
		t.Fatalf("the failure stays after the retry: %s", f.query(failure))
	}
}

// A corrected record counts as updated and as replaced, like that of any other
// client, whichever command reads it.
func TestUsageCountsOpenCodeCorrections(t *testing.T) {
	for _, action := range []string{"scan", "rebuild"} {
		t.Run(action, func(t *testing.T) {
			f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
			f.create(f.path())
			f.session("s", "p", "Project", tokenColumns{11, 1, 0, 0, 0})
			f.message("s", "a", "provider-a", "model-x", "2026-08-18T10:00:00Z", tokenColumns{11, 1, 0, 0, 0})
			f.settle()
			f.at("2026-08-18T15:00:00Z")
			f.exec("UPDATE session_message SET data=json_set(data,'$.tokens.input',18),time_updated=? WHERE id='a'", f.now.UnixMilli())
			f.message("s", "b", "provider-a", "model-x", "2026-08-18T14:30:00Z", tokenColumns{7, 1, 0, 0, 0})
			counts := map[string]float64{}
			for range 2 {
				data := f.json("usage", action).Data
				for _, key := range []string{"imported", "updated", "replaced", "removed"} {
					counts[key] += data[key].(float64)
				}
			}
			f.wantInput("after the correction", "25")
			want := map[string]float64{"imported": 1, "updated": 1, "replaced": 1, "removed": 0}
			if !maps.Equal(counts, want) {
				t.Fatalf("counts %v, want %v", counts, want)
			}
		})
	}
}

// Any command that read the sources leaves nothing to do for a watch, and none
// takes that back while the sources stay as they are.
func TestWatchCheckpointOutlivesScans(t *testing.T) {
	f := openCodeSources(t)
	f.watchUsage(func(event watch.Event, _ int) bool {
		if event.Type != "scan_completed" {
			t.Errorf("event %+v", event)
		}
		return true
	})
	message := func(id string) {
		f.message("s", id, "provider-a", "model-x", "2026-08-18T15:00:00Z", tokenColumns{7, 1, 0, 0, 0})
	}
	for _, step := range []struct {
		name, action string
		change       func()
	}{
		{"no change", "scan", nil},
		{"another file", "scan", func() { f.codexFile("second") }},
		{"another message", "scan", func() { message("b") }},
		{"a rebuild without a change", "rebuild", nil},
		{"a rebuild after a change", "rebuild", func() { message("c") }},
	} {
		t.Log(step.name)
		if step.change != nil {
			step.change()
		}
		// The first scan after a change of the database only lists it. Without
		// a change that is no reason for a watch to read it either.
		for scan := range 2 {
			f.ok("usage", step.action)
			waitForScanCheckpoint(t, f.state)
			if step.change == nil || scan == 1 {
				f.quiet()
			}
		}
	}
	f.wantInput("after the scans", "25")

	// What no scan has read is still found.
	message("d")
	f.watchUsage(func(event watch.Event, _ int) bool { return event.Type == "scan_completed" && event.Changes == 1 })
	f.wantInput("after the watch", "32")
}

func (f *openCodeCLI) watchUsage(step func(event watch.Event, count int) (done bool)) {
	f.t.Helper()
	f.watch("usage", step)
}

// watch runs a watch until step has no more to do. It is called with each
// event, while no scan runs.
func (f *openCodeCLI) watch(domains string, step func(event watch.Event, count int) (done bool)) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), time.Minute)
	defer cancel()
	count := 0
	out := lineFunc(func(line []byte) {
		var event watch.Event
		if err := json.Unmarshal(line, &event); err != nil {
			f.t.Errorf("%v: %s", err, line)
			cancel()
			return
		}
		if count++; step(event, count) {
			cancel()
		}
	})
	command := newRootCommand(bytes.NewReader(nil), out)
	command.SetArgs([]string{"--state-dir", f.state, "--format", "ndjson", "watch", "--domains", domains, "--interval", "25ms"})
	if err := command.ExecuteContext(ctx); err != nil {
		f.t.Fatal(err)
	}
	if context.Cause(ctx) == context.DeadlineExceeded {
		f.t.Fatalf("the watch ended after %d events", count)
	}
}

type lineFunc func([]byte)

func (f lineFunc) Write(line []byte) (int, error) {
	f(line)
	return len(line), nil
}

// quiet starts a usage watch and fails the test if it scans.
func (f *openCodeCLI) quiet() {
	f.t.Helper()
	if scanned := f.scannedDomains("usage"); scanned != "" {
		f.t.Fatalf("a watch without a change scanned %q", scanned)
	}
}

// scannedDomains names the domains that a new watch scans in its first poll. A
// changed extension root tells when that is over: a poll takes the snapshots of
// all domains before it scans the changed ones, and the extensions are last.
func (f *openCodeCLI) scannedDomains(domains string) string {
	f.t.Helper()
	marker := filepath.Join(f.home, ".codex", "config.toml")
	kept, err := os.ReadFile(marker)
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(marker, append(kept, "# changed\n"...), 0o600); err != nil {
		f.t.Fatal(err)
	}
	var scanned []string
	f.watch(domains+",extension", func(event watch.Event, _ int) bool {
		if event.Domain == "extension" {
			return true
		}
		if event.Type != "scan_completed" {
			f.t.Errorf("event %+v", event)
		}
		scanned = append(scanned, event.Domain)
		return false
	})
	return strings.Join(scanned, ",")
}

func TestWatchReadsOpenCode(t *testing.T) {
	f := openCodeSources(t)
	// A usage watch neither opens nor makes the session index.
	sessions := filepath.Join(f.state, "agentdeck-sessions.sqlite3")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(sessions + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	f.message("s", "b", "provider-a", "model-x", "2026-08-18T15:00:00Z", tokenColumns{7, 1, 0, 0, 0})
	type result struct {
		kind, reason string
		changes      int
		input        string
	}
	var results []result
	f.watchUsage(func(event watch.Event, count int) bool {
		results = append(results, result{event.Type, event.Reason, event.Changes, f.query(openCodeInput)})
		switch count {
		case 1:
			// No file source changes from here on.
			f.message("s", "c", "provider-a", "model-x", "2026-08-18T16:00:00Z", tokenColumns{20, 1, 0, 0, 0})
		case 2:
			f.exec("ALTER TABLE session_message RENAME COLUMN data TO content")
		case 3:
			f.exec("ALTER TABLE session_message RENAME COLUMN content TO data")
			f.message("s", "d", "provider-a", "model-x", "2026-08-18T17:00:00Z", tokenColumns{100, 1, 0, 0, 0})
		}
		return count == 4
	})
	want := []result{{"scan_completed", "", 2, "18"}, {"scan_completed", "", 1, "38"}, {"scan_completed", "source_unreadable", 0, "38"}, {"scan_completed", "", 1, "138"}}
	if !slices.Equal(results, want) {
		t.Fatalf("events %+v, want %+v", results, want)
	}
	if _, err := os.Stat(sessions); !os.IsNotExist(err) {
		t.Fatalf("a usage watch touched the session index: %v", err)
	}
	f.quiet()

	// Nothing is written while no source changed, also when the retry of a
	// session is due. The next change tries it.
	f.core(`UPDATE opencode_session_state SET current_status='pending',current_reason='view_timeout_retry',
	  current_retry=json_object('inventory','','object',json_extract(head_evidence,'$.current.object'),'attempts',1,'next','2026-01-01T00:00:00Z')`)
	f.quiet()
	state := func() string { return f.query("SELECT current_status FROM opencode_session_state") }
	if state() != "pending" {
		t.Fatalf("a watch without a change left the session %s", state())
	}
	f.message("s", "e", "provider-a", "model-x", "2026-08-18T18:00:00Z", tokenColumns{1, 1, 0, 0, 0})
	f.watchUsage(func(event watch.Event, _ int) bool {
		if event.Type != "scan_completed" || event.Changes != 1 {
			t.Errorf("event %+v", event)
		}
		return true
	})
	if state() != "finalized" {
		t.Fatalf("the watch left the session %s", state())
	}
	f.quiet()
}

// A counted database that is gone is reported once, by whichever watch finds it
// first, and also if no checkpoint had its part yet.
func TestWatchReportsGoneOpenCodeOnce(t *testing.T) {
	for _, stored := range []bool{true, false} {
		t.Run(fmt.Sprintf("stored=%t", stored), func(t *testing.T) {
			f := openCodeSources(t)
			f.ok("usage", "scan")
			waitForScanCheckpoint(t, f.state)
			if !stored {
				f.core("DELETE FROM settings WHERE key=?", usage.OpenCodeWatchFingerprint)
			}
			f.source.Close()
			for _, suffix := range []string{"", "-wal", "-shm"} {
				if err := os.Remove(f.path() + suffix); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			for i, reason := range []string{"source_unreadable", "", ""} {
				f.codexFile(fmt.Sprintf("watch-%d", i))
				f.watchUsage(func(event watch.Event, _ int) bool {
					if event.Type != "scan_completed" || event.Reason != reason || event.Changes != 1 {
						t.Errorf("watch %d: event %+v", i, event)
					}
					return true
				})
			}
			if got := f.query("SELECT coalesce(group_concat(key),'') FROM settings WHERE value=''"); got != usage.OpenCodeWatchFingerprint {
				t.Errorf("empty settings %q", got)
			}
			f.wantInput("after the database is gone", "11")
		})
	}
}

// A read that failed for another reason than the source's content is tried
// again without a change, also by the next watch.
func TestWatchRetriesUnreadableOpenCode(t *testing.T) {
	f := openCodeSources(t)
	f.source.Close()
	kept, err := os.ReadFile(f.path())
	if err != nil {
		t.Fatal(err)
	}
	write := func(content []byte) {
		if err := os.WriteFile(f.path(), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(bytes.Repeat([]byte("not a database\n"), 1000))
	pending := func(event watch.Event, count int) bool {
		if event.Type != "scan_pending" || event.Reason != "source_unreadable" {
			t.Errorf("event %d: %+v", count, event)
		}
		return count == 2
	}
	f.watchUsage(pending)
	f.watchUsage(pending)
	f.wantInput("while the database is unreadable", "11")
	if checks := f.sourceChecks(); len(checks) != 1 || path(checks[0], "resource") != "opencode_db" {
		t.Fatalf("health %v", checks)
	}
	write(kept)
	f.watchUsage(func(event watch.Event, _ int) bool { return event.Type == "scan_completed" })
	if checks := f.sourceChecks(); len(checks) != 0 {
		t.Fatalf("health after the database was read: %v", checks)
	}
}
