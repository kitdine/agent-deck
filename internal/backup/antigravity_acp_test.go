package backup

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// Fictional instance directory names; they appear only in directory names.
const (
	acpBackupAlpha = "fixtureinstancealpha"
	acpBackupBravo = "fixtureinstancebravo"
)

// TestAntigravityACPBackupHoldsNoInstanceName archives a state whose failure
// caches remember two unreadable ACP roots and one readable ACP conversation.
func TestAntigravityACPBackupHoldsNoInstanceName(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpBackupAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, `,"text":"AlphaBackupText"`))
	bravo := fixture.ACPRoot(t, home, acpBackupBravo)
	fixture.Summary(t, bravo, false)
	root := filepath.Join(t.TempDir(), "source")
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	sessions, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	if _, err := session.Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	for path := range map[string]bool{filepath.Join(alpha, platform.AntigravitySummaryDB): true, filepath.Dir(bravo): true} {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0700) })
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	sources = ingest.WithHidden(home, sources, store.KnownSources(ctx, root))
	failures := ingest.NewFailureCache(nil)
	if _, err := session.ScanWithOptions(ctx, sessions.DB, home, session.ScanOptions{PreparedSources: sources, Failures: failures}); !ingest.IsSourceReadError(err) {
		t.Fatalf("expected unreadable ACP roots, got %v", err)
	}
	for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
		if err := core.SaveSourceFailures(ctx, consumer, failures, sources); err != nil {
			t.Fatal(err)
		}
	}
	raw, _, err := core.Setting(ctx, "scan.source_failures."+ingest.ConsumerSession)
	if err != nil || !strings.Contains(raw, ".agentdeck-acp-") {
		t.Fatalf("the fixture must remember ACP root keys: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "acp.adb")
	service := Service{Core: core, StateRoot: root, Vault: testBackupVault(t, "source-machine"), Version: "test"}
	if _, err := service.Create(ctx, archive, "passphrase", true); err != nil {
		t.Fatal(err)
	}
	_, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range entries {
		if strings.Contains(name, ".t3") || strings.Contains(name, platform.AntigravityACPRootName) {
			t.Errorf("archive entry %q names an ACP path", name)
		}
		for _, text := range []string{acpBackupAlpha, acpBackupBravo} {
			if bytes.Contains(data, []byte(text)) {
				t.Errorf("archive entry %q contains %q", name, text)
			}
		}
	}
	target := restoreInto(t, archive)
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		for _, text := range []string{acpBackupAlpha, acpBackupBravo} {
			if bytes.Contains(data, []byte(text)) {
				t.Errorf("restored %s contains %q", filepath.Base(path), text)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
