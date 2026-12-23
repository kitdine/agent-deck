package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// The pre-registry selection, kept verbatim as the equivalence oracle.
func legacySourceParserVersion(client string) int64 {
	if client == "codex" {
		return 7
	}
	return 6
}

func TestFormatRegistrySessionParserVersionEquivalence(t *testing.T) {
	if ParserVersion != 6 || CodexTreeParserVersion != 7 {
		t.Fatalf("ParserVersion=%d CodexTreeParserVersion=%d; the oracle copies 6/7", ParserVersion, CodexTreeParserVersion)
	}
	current := 0
	for _, client := range []string{"codex", "claude", "antigravity", "", "opencode"} {
		if got, want := sourceParserVersion(client), legacySourceParserVersion(client); got != want {
			t.Errorf("sourceParserVersion(%q) = %d, want %d", client, got, want)
		}
		revision := ingest.ClientRevision(client, ingest.DomainSession)
		for stored := int64(-1); stored <= 17; stored++ {
			// Session checkpoints are reusable only at exactly the current revision.
			legacy := stored == legacySourceParserVersion(client)
			if got := stored == sourceParserVersion(client); got != legacy {
				t.Errorf("%q stored %d reusable = %t, want %t", client, stored, got, legacy)
			}
			if got := !revision.Outdated(int(stored)); got != legacy {
				t.Errorf("%q stored %d registry current = %t, want %t", client, stored, got, legacy)
			} else if got {
				current++
			}
			if revision.FactsOnly(int(stored)) {
				t.Errorf("%q stored %d has a facts-only session step", client, stored)
			}
		}
	}
	if current != 5 {
		t.Fatalf("matched %d current revisions, want one per client", current)
	}
}

func TestFormatRegistryTelemetryProjectionWritesItsRevision(t *testing.T) {
	db := openAntigravityTestIndex(t)
	home := t.TempDir()
	rollout := filepath.Join(home, ".codex", "sessions", "rollout.jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rollout, []byte(`{"timestamp":"2026-11-21T00:00:00Z","type":"session_meta","payload":{"id":"local"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(t.Context(), db, home); err != nil {
		t.Fatal(err)
	}
	otelFormat, _ := ingest.DefaultRegistry().Format(ingest.FormatCodexOTel)
	current := otelFormat.Revisions[ingest.DomainSession].Current
	items := []TelemetrySession{{Client: "codex", SessionID: "telemetry", FirstAt: fixture.At, LastAt: fixture.At}}
	project := func() {
		t.Helper()
		if err := ProjectTelemetrySessions(t.Context(), db, items); err != nil {
			t.Fatal(err)
		}
		for _, row := range []struct {
			table, path string
			want        int
		}{
			{"session_sources", TelemetrySourcePath("codex", "telemetry"), current},
			{"session_metadata", TelemetrySourcePath("codex", "telemetry"), current},
			{"session_sources", rollout, CodexTreeParserVersion},
			{"session_metadata", rollout, CodexTreeParserVersion},
		} {
			var version int
			err := db.QueryRow("SELECT parser_version FROM "+row.table+" WHERE source_path=?", row.path).Scan(&version)
			if err != nil || version != row.want {
				t.Errorf("%s(%s) revision = %d, want %d, err = %v", row.table, filepath.Base(row.path), version, row.want, err)
			}
		}
	}
	project()
	if _, err := db.Exec(`UPDATE session_sources SET parser_version=? WHERE source_path=?;
		UPDATE session_metadata SET parser_version=? WHERE source_path=?`,
		current-1, TelemetrySourcePath("codex", "telemetry"), current-1, TelemetrySourcePath("codex", "telemetry")); err != nil {
		t.Fatal(err)
	}
	project()
}

func TestFormatRegistryAntigravitySessionWritesAndReusesItsRevision(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	fixture.Row(t, summary, "revision", "", "")
	prefix, suffix := fixture.Planner(1, 7, ""), fixture.Planner(2, 8, "")
	path := fixture.Log(t, root, "revision", platform.AntigravityPrimaryLog, prefix)
	db := openAntigravityTestIndex(t)
	format, _ := ingest.DefaultRegistry().Format(ingest.FormatAntigravityTranscript)
	current := format.Revisions[ingest.DomainSession].Current
	scan := func() {
		t.Helper()
		if _, err := Scan(t.Context(), db, home); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"session_sources", "session_metadata"} {
			var version int
			err := db.QueryRow("SELECT parser_version FROM "+table+" WHERE source_path=?", path).Scan(&version)
			if err != nil || version != current {
				t.Errorf("%s revision = %d, want %d, err = %v", table, version, current, err)
			}
		}
	}
	scan()
	prepare := func(wantBytes int, wantWrite bool) {
		t.Helper()
		sources, err := sessionSourcesWithUnreadablePaths(home, nil, nil)
		if err != nil || len(sources) != 1 || sources[0].path != path {
			t.Fatalf("discovered %v, err = %v", sources, err)
		}
		metrics := &ingest.Metrics{}
		coordinator := ingest.NewCoordinator([]ingest.Source{sources[0].observed()}, ingest.Options{Metrics: metrics})
		defer coordinator.Close()
		update, changed, err := prepareSourceUpdate(t.Context(), db, sources[0], coordinator)
		if err != nil || changed != wantWrite || update.writeState != wantWrite {
			t.Fatalf("prepare = changed %t, checkpoint write %t, err %v; want write %t", changed, update.writeState, err, wantWrite)
		}
		for _, count := range metrics.Counts() {
			if count.Key == "read_bytes" && count.Value != int64(wantBytes) {
				t.Errorf("decoded bytes = %d, want %d", count.Value, wantBytes)
			}
		}
	}
	prepare(0, false)
	fixture.Append(t, path, suffix)
	prepare(len(suffix), true)
	if _, err := db.Exec("UPDATE session_sources SET parser_version=? WHERE source_path=?", current-1, path); err != nil {
		t.Fatal(err)
	}
	prepare(len(prefix)+len(suffix), true)
	scan()
}
