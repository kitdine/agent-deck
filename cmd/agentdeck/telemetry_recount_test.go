package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestTelemetryStatusRecount(t *testing.T) {
	state, _ := telemetryState(t)
	read := func() (map[string]any, []any, string) {
		t.Helper()
		stdout, stderr, code := runTelemetry(t, state, "--format", "json", "telemetry", "status")
		if code != 0 || stderr != "" {
			t.Fatalf("status exit %d stderr %q", code, stderr)
		}
		envelope := decodeEnvelope(t, stdout)
		data := envelope["data"].(map[string]any)
		if _, present := data["recount"]; !present {
			t.Fatalf("no recount field: %s", stdout)
		}
		recount, _ := data["recount"].(map[string]any)
		text, _, _ := runTelemetry(t, state, "telemetry", "status")
		return recount, envelope["warnings"].([]any), text
	}
	recount, warnings, text := read()
	if recount != nil || len(warnings) != 0 || strings.Contains(text, "ecount") {
		t.Fatalf("without a database: %v %v\n%s", recount, warnings, text)
	}
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for _, tc := range []struct {
		name, statement, state string
		lines                  []string
		absent                 []string
		stops                  string
	}{
		{"nothing to do", `UPDATE codex_recount_state SET seeded=1`, "complete", nil, []string{"ecount", "shortfall"}, `[]`},
		{"added", `UPDATE codex_recount_state SET added=1`, "complete", []string{"Recounted from telemetry: 1 request\n"}, []string{"Recount: "}, `[]`},
		{"missing requests nobody can name", `INSERT INTO codex_recount_shortfalls(scope,input_tokens,output_tokens,shortfall) VALUES('019a1234-abcd-7000-8000-000000000001',10,1,4)`, "waiting",
			[]string{"Pending ambiguous shortfall: 4 requests\n", "Recount: waiting\n"}, nil, `[]`},
		{"open", `UPDATE codex_recount_state SET added=12;
			INSERT INTO codex_recount_threads(thread,wanted,done,due_ms,wait_bucket,hold) VALUES('019a1234-abcd-7000-8000-000000000001',1,1,9000000000000,1,'{"votes":2,"suspect":3}')`, "waiting",
			[]string{"Recounted from telemetry: 12 requests\n", "Pending ambiguous shortfall: 4 requests\n", "Recount: waiting\n"}, []string{"stopped"}, `[]`},
		{"due", `UPDATE codex_recount_threads SET due_ms=1`, "running", []string{"Recount: running\n"}, []string{"stopped"}, `[]`},
		{"one version", `INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('0.169.0','repeated_mismatch',1,'2026-12-01T00:00:00Z','[]')`, "stopped",
			[]string{"Recounted from telemetry: 12 requests\n", "Pending ambiguous shortfall: 4 requests\n", "Recount: stopped for Codex 0.169.0 (transcripts and telemetry repeatedly disagree)\n",
				"Warning: Requests that only telemetry recorded are not added to these sessions."}, []string{"Recount: running", "all Codex"},
			`[{"reason":"repeated_mismatch","scope":"0.169.0","stopped_at":"2026-12-01T00:00:00Z"}]`},
		{"all versions", `INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('*','response_mismatch',1,'2026-12-02T00:00:00Z','[]')`, "stopped",
			[]string{"Recount: stopped for all Codex versions (transcripts and telemetry disagree about the same request)\n", "Recount: stopped for Codex 0.169.0 "}, nil,
			`[{"reason":"response_mismatch","scope":"all","stopped_at":"2026-12-02T00:00:00Z"},{"reason":"repeated_mismatch","scope":"0.169.0","stopped_at":"2026-12-01T00:00:00Z"}]`},
		{"newer rule", `DELETE FROM codex_recount_stops; UPDATE codex_recount_state SET rule=99`, "stopped",
			[]string{"Recount: stopped (a newer AgentDeck reviewed this data)\n"}, []string{"stopped for"}, `[]`},
	} {
		if _, err := core.DB.Exec(tc.statement); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		recount, warnings, text := read()
		stops, _ := json.Marshal(recount["stops"])
		if recount["state"] != tc.state || string(stops) != tc.stops || slices.Contains(warnings, any(telemetry.WarningRecountStopped)) != (tc.state == "stopped") {
			t.Fatalf("%s: %v warnings=%v", tc.name, recount, warnings)
		}
		held := recount["held_requests"].(map[string]any)
		if tc.name == "open" && (len(held) != 8 || held["votes"] != 2.0 || held["suspect"] != 3.0 || held["ambiguous"] != 0.0 || recount["ambiguous_shortfall"] != 4.0 || recount["added_requests"] != 12.0) {
			t.Fatalf("%s: %v", tc.name, recount)
		}
		for _, line := range tc.lines {
			if !strings.Contains(text, line) {
				t.Errorf("%s: missing %q in\n%s", tc.name, line, text)
			}
		}
		for _, line := range tc.absent {
			if strings.Contains(text, line) {
				t.Errorf("%s: unexpected %q in\n%s", tc.name, line, text)
			}
		}
	}
}

// While the receiver does not run, a session scan of the watcher and a one-time
// import settle telemetry and with it what the recount left due. A watcher
// that sees no change scans nothing and settles nothing.
func TestTelemetryRecountEntriesWithoutReceiver(t *testing.T) {
	const thread = "019a1234-abcd-7000-8000-000000000009"
	state, home := telemetryState(t)
	now := time.Now().UTC()
	at := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339Nano) }
	path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+thread+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, fmt.Appendf(nil, `{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":"logged","model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}
`, at(6*time.Hour), thread, thread, at(6*time.Hour), at(5*time.Hour), thread, thread), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if _, err := usage.New(core, home).Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.Exec(`INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('fixture',1,?,0,'complete')`, at(time.Minute)); err != nil {
		t.Fatal(err)
	}
	miss := func(input int64) {
		t.Helper()
		output := int64(1)
		if _, err := core.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{telemetry.Observation(telemetry.Record{
			Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: fmt.Sprint(input),
			Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5",
			RecordAt: at(2 * time.Hour), ObservedAt: at(2 * time.Hour), InputTokens: &input, OutputTokens: &output,
		}, "receiver", now.Add(-time.Hour))}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	counted := func(want int) {
		t.Helper()
		var got int
		if err := core.DB.QueryRow(`SELECT sum(input_tokens) FROM usage_events`).Scan(&got); err != nil || got != want {
			t.Fatalf("counted %d, want %d: %v", got, want, err)
		}
	}
	miss(1000)
	proofWatch(t, state, "session", 1, nil)
	counted(1500)
	miss(2000)
	proofWatch(t, state, "session", 0, nil)
	counted(1500)
	file := filepath.Join(t.TempDir(), "otel.json")
	if err := os.WriteFile(file, []byte(importFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runTelemetry(t, state, "telemetry", "import", file); code != 0 {
		t.Fatalf("import: %s", stderr)
	}
	counted(3500)
}
