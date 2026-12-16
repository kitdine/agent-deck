package scanruntime

import (
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// Antigravity writes its shared summary database while a managed serving
// round runs. Every native observation of that round fails in both domains.
// The next serving rounds confirm the unchanged sources, and neither the
// round results, doctor's source issues nor the watch retry state keep the
// write.
func TestServingSummaryWriteFailuresSettleOnNextRounds(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), acpStateRoot(t)
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	paths := make(map[string]string)
	for _, id := range []string{"ahealthy", "bhealthy", "zgrown"} {
		fixture.Row(t, summary, id, "", "")
		paths[id] = fixture.Log(t, native, id, platform.AntigravityPrimaryLog, fixture.Planner(1, 11, ""))
	}
	if seed := acpRound(t, home, root); seed.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("seed: %+v", seed)
	}
	// A healthy increment needs the serving batches.
	fixture.Append(t, paths["zgrown"], fixture.Planner(2, 12, ""))
	// A later serving clock keeps the published snapshot from settling the
	// request, so every round runs its serving batches.
	day := time.Now().AddDate(0, 0, 2)
	serve := func(write bool) Result {
		t.Helper()
		r := newRound(home)
		r.serving = true
		r.cacheNow = func() time.Time { return day }
		batches := 0
		r.beforeServingBatch = func(index int) {
			batches++
			if write && index == 0 {
				fixture.Row(t, summary, "transient", "", "")
				if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='transient'"); err != nil {
					t.Fatal(err)
				}
			}
		}
		r.execute(ctx, root, false)
		result, err := r.wait(ctx, ScopeBoth)
		if err != nil || result.ErrorFor(ScopeBoth) != nil || write != (batches != 0) {
			t.Fatalf("serving round: batches=%d %+v err=%v", batches, result, err)
		}
		return result
	}
	written := serve(true)
	if len(written.Usage.Issues) == 0 || len(written.Session.Issues) == 0 {
		t.Fatalf("summary write was not observed: usage=%+v session=%+v", written.Usage, written.Session)
	}
	stores := acpOpen(t, root)
	for round := range 2 {
		next := serve(false)
		if len(next.Usage.Issues)+len(next.Session.Issues) != 0 {
			t.Fatalf("round %d kept issues: usage=%+v session=%+v", round, next.Usage, next.Session)
		}
		issues, err := stores.core.SourceIssues(ctx)
		if err != nil || len(issues) != 0 {
			t.Fatalf("round %d doctor source issues=%v err=%v", round, issues, err)
		}
		for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
			failures, err := stores.core.LoadSourceFailures(ctx, consumer)
			if err != nil || failures.NeedsRetry() {
				t.Fatalf("round %d: %s failures force watch to rescan (%v)", round, consumer, err)
			}
		}
	}
}
