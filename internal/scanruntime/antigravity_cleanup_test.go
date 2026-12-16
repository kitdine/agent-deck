package scanruntime

import (
	"os"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// A removal whose batch cannot prove which database it writes is left for a
// later round, row and proof included.
func TestRetireNativeUsageLeavesUnverifiedRemoval(t *testing.T) {
	ctx, home, root := t.Context(), t.TempDir(), acpStateRoot(t)
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	fixture.Row(t, summary, "proof", "", "")
	path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, `,"text":"Alpha"`))
	first := newRound(home)
	first.execute(ctx, root, false)
	if v, err := first.wait(ctx, ScopeBoth); err != nil || v.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("first round: %v %v", err, v.ErrorFor(ScopeBoth))
	}
	lock, err := store.AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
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
	round := store.NewAntigravityProofRound(ctx, root, store.AntigravityProofAccess{
		Usage: core, Session: sessions, UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil), AllWriters: true,
	})
	if round == nil {
		t.Fatal("round refused")
	}
	defer round.Close()
	if _, err = summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	row := func() (changed int64, proof bool) {
		t.Helper()
		if err := core.DB.QueryRow("SELECT changed_at,antigravity_proof IS NOT NULL FROM usage_source_files WHERE path=?", path).Scan(&changed, &proof); err != nil {
			t.Fatal(err)
		}
		return changed, proof
	}
	original := unverifiedBatch
	t.Cleanup(func() { unverifiedBatch = original })
	unverifiedBatch = func(*store.AntigravityPublication) bool { return true }
	gone, err := retireNativeUsage(ctx, core.DB, path, ingest.CaptureAntigravityDeletion(home), round)
	if changed, proof := row(); err != nil || gone || changed < 0 || !proof {
		t.Fatalf("unverified removal: gone=%v changed_at=%d proof=%v: %v", gone, changed, proof, err)
	}
	unverifiedBatch = original
	gone, err = retireNativeUsage(ctx, core.DB, path, ingest.CaptureAntigravityDeletion(home), round)
	if changed, proof := row(); err != nil || !gone || changed != -2 || proof {
		t.Fatalf("proven removal: gone=%v changed_at=%d proof=%v: %v", gone, changed, proof, err)
	}
}
