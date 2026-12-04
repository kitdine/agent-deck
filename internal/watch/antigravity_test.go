package watch

import (
	"os"
	"path/filepath"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAntigravityWatchBoundedPaths(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	snapshot := func() string {
		t.Helper()
		fingerprint, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprint
	}
	previous := snapshot()
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		filepath.Join(roots[0], "settings.json"),
		filepath.Join(roots[0], "cache", "onboarding.json"),
		filepath.Join(roots[1], platform.AntigravitySummaryDB+"-shm"),
		filepath.Join(roots[2], platform.AntigravitySummaryDB+"-wal"),
		platform.AntigravityLogPath(roots[1], "watch", platform.AntigravityPrimaryLog),
		platform.AntigravityLogPath(roots[1], "watch", platform.AntigravityFullLog),
	} {
		write(path)
		next := snapshot()
		if previous == next {
			t.Fatalf("missed %s", path)
		}
		previous = next
	}
	for _, path := range []string{
		filepath.Join(filepath.Dir(roots[0]), "oauth_creds.json"),
		filepath.Join(roots[1], "settings.json"),
		filepath.Join(roots[2], "conversations", "watch.db"),
		platform.AntigravityLogPath(roots[1], "watch", "tool_payload.log"),
	} {
		write(path)
		if actual := snapshot(); previous != actual {
			t.Fatalf("observed an unlisted file %s", path)
		}
	}
}
