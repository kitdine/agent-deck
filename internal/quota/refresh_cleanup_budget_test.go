package quota

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestRefreshLockDeadlineReservesWriteCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		if RefreshTimeout != 50*time.Second || DefaultClaudeProseTimeout != 25*time.Second || claudeUsageBudget != 28*time.Second {
			t.Fatalf("refresh=%s prose=%s usage with reread=%s", RefreshTimeout, DefaultClaudeProseTimeout, claudeUsageBudget)
		}
		ctx, cancel := context.WithTimeout(t.Context(), RefreshTimeout)
		defer cancel()
		if got := RefreshLockDeadline(ctx).Sub(now); got != 6400*time.Millisecond {
			t.Fatalf("open and lock budget = %s, want 6.4s", got)
		}
		if refreshPreparation != 3100*time.Millisecond || refreshProbes != 38*time.Second ||
			RefreshReportBudget != 2500*time.Millisecond {
			t.Fatalf("phase budgets: preparation=%s probes=%s report=%s", refreshPreparation, refreshProbes, RefreshReportBudget)
		}
		time.Sleep(6400 * time.Millisecond)
		if !hasRefreshBudget(ctx, refreshPreparation+refreshProbes) {
			t.Fatal("full period has room at the lock cutoff")
		}
		time.Sleep(time.Nanosecond)
		if hasRefreshBudget(ctx, refreshPreparation+refreshProbes) {
			t.Fatal("admitted work after consuming some of its cleanup reserve")
		}
	})
}
