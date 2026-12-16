package scanruntime

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/store"
)

// The production round publishes while it holds the state root's scan lock.
// Neither the streamed publication the App installs on Refresh nor the
// persisted file may report that lock as another live scan.
func TestRoundPublicationDoesNotReportItsOwnScanLock(t *testing.T) {
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	writeServingSource(t, home, now.UTC().Format("2006/01/02"), now.Add(-time.Minute), 27)
	ctx := context.Background()
	for _, serving := range []bool{true, false} {
		r := newRound(home)
		r.serving = serving
		r.cacheNow = func() time.Time { return now }
		r.executeWith(ctx, root, false, nil)
		if r.result.Usage.State != "completed" || r.result.Session.State != "completed" {
			t.Fatalf("serving=%t usage=%+v session=%+v", serving, r.result.Usage, r.result.Session)
		}
		r.mu.Lock()
		publication := r.publication
		r.mu.Unlock()
		if publication == nil {
			t.Fatalf("serving=%t round published nothing", serving)
		}
		check := publicationScanLockCheck(t, publication.Payload.Data.Health)
		if runtime.GOOS == "darwin" {
			if check.Status != "ok" || check.Code != "" {
				t.Fatalf("serving=%t round publication reports its own scan lock: %+v", serving, check)
			}
			continue
		}
		if check.Status != "warning" || check.Code != string(store.LockReasonOwnerUnknown) || check.ActionKind != nil {
			t.Fatalf("serving=%t unclassified scan lock = %+v, want unknown owner without a retry action", serving, check)
		}
		read, err := r.desktopService(root).ReadOrBootstrapServingSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit})
		if err != nil {
			t.Fatal(err)
		}
		if read.Header.PublicationID != publication.Header.PublicationID {
			t.Fatalf("serving=%t read replaced publication %s with %s", serving, publication.Header.PublicationID, read.Header.PublicationID)
		}
		if check := publicationScanLockCheck(t, read.Payload.Data.Health); check.Status != "ok" || check.Code != "" {
			t.Fatalf("serving=%t read retained the released scan lock: %+v", serving, check)
		}
	}
}

func publicationScanLockCheck(t *testing.T, health desktop.HealthSnapshot) desktop.HealthCheck {
	t.Helper()
	for _, check := range health.Checks {
		if check.Name == "scan_lock" {
			return check
		}
	}
	t.Fatal("publication has no scan_lock row")
	return desktop.HealthCheck{}
}
