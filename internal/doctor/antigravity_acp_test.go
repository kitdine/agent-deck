package doctor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// Fictional instance directory names; they appear only in directory names.
const (
	acpDoctorAlpha = "fixtureinstancealpha"
	acpDoctorBravo = "fixtureinstancebravo"
)

func TestAntigravityACPDoctorReportsRootsWithoutPaths(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpDoctorAlpha)
	fixture.Summary(t, alpha, false)
	if err := os.WriteFile(filepath.Join(alpha, "settings.json"), []byte(`{"auth":"MarkerDoctorSettings"}`), 0600); err != nil {
		t.Fatal(err)
	}
	bravo := fixture.ACPRoot(t, home, acpDoctorBravo)
	for path, mode := range map[string]os.FileMode{filepath.Join(alpha, platform.AntigravitySummaryDB): 0, filepath.Dir(bravo): 0} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0700) })
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var keys []string
	for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
		cache := ingest.NewFailureCache(nil)
		for _, src := range sources {
			if src.ReadError != nil {
				cache.Remember(src, ingest.SourceFailure(src, src.ReadError), home, false)
				keys = append(keys, src.Path)
			}
		}
		if err := database.SaveSourceFailures(ctx, consumer, cache, sources); err != nil {
			t.Fatal(err)
		}
	}
	if len(keys) != 4 {
		t.Fatalf("expected two ACP root records per consumer, got %d", len(keys))
	}
	report, err := (Service{StateRoot: root, Home: home}).Check(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, check := range report.Checks {
		if check.Name == "source" && check.Code == "source_unreadable" {
			if check.Resource != "transcript" || check.Reason != "source_permission_denied" {
				t.Errorf("unexpected source check %+v", check)
			}
			count += check.Count
		}
	}
	// Both record keys render as the same issue, which the store lists once.
	if count != 1 {
		t.Errorf("ACP source checks count %d, want 1", count)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range append([]string{acpDoctorAlpha, acpDoctorBravo, ".agentdeck-acp", "MarkerDoctorSettings"}, keys...) {
		if bytes.Contains(encoded, []byte(text)) {
			t.Errorf("doctor report renders %q", text)
		}
	}
}
