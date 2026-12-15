package store

import (
	"context"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// heldSource reserves the fixture's source exclusively for one domain.
func heldSource(t *testing.T, f *coordinationFixture) *AntigravityPublication {
	t.Helper()
	const usage = ingest.AntigravityProofUsage
	local := f.round.Store(usage)
	p, err := f.round.reserve(local, local.db, f.src.Path)
	if err != nil {
		t.Fatal(err)
	}
	p, err = p.start(t.Context(), local.db, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Rollback() })
	return p
}

// await starts Await and returns once it is blocked.
func await(t *testing.T, ctx context.Context, f *coordinationFixture) <-chan bool {
	t.Helper()
	done := make(chan bool, 1)
	go func() { done <- f.round.Await(ctx, f.src.Path) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		f.round.mu.Lock()
		blocked := f.round.released != nil
		f.round.mu.Unlock()
		if blocked {
			return done
		}
		if len(done) != 0 || time.Now().After(deadline) {
			t.Fatal("did not wait for the holder")
		}
	}
}

func awaited(t *testing.T, done <-chan bool) bool {
	t.Helper()
	select {
	case free := <-done:
		return free
	case <-time.After(30 * time.Second):
		t.Fatal("still waiting")
		return false
	}
}

// ample keeps a slow machine from spending the allowance before the event
// under test arrives.
func ample(r *AntigravityProofRound) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waited = -time.Hour
}

func TestAntigravityProofCoordinationAwait(t *testing.T) {
	t.Run("free", func(t *testing.T) {
		f := newCoordinationFixture(t)
		if !f.round.Await(t.Context(), f.src.Path) || f.round.waited != 0 {
			t.Fatal("waited for a free source")
		}
		if (*AntigravityProofRound)(nil).Await(t.Context(), f.src.Path) {
			t.Fatal("no round has no free source")
		}
	})
	t.Run("released", func(t *testing.T) {
		f := newCoordinationFixture(t)
		held := heldSource(t, f)
		ample(f.round)
		done := await(t, t.Context(), f)
		if err := held.Rollback(); err != nil {
			t.Fatal(err)
		}
		if !awaited(t, done) {
			t.Fatal("released source reported held")
		}
	})
	t.Run("canceled", func(t *testing.T) {
		f := newCoordinationFixture(t)
		heldSource(t, f)
		ample(f.round)
		ctx, cancel := context.WithCancel(t.Context())
		done := await(t, ctx, f)
		cancel()
		if awaited(t, done) {
			t.Fatal("held source reported free")
		}
	})
	t.Run("closed", func(t *testing.T) {
		f := newCoordinationFixture(t)
		heldSource(t, f)
		ample(f.round)
		done := await(t, t.Context(), f)
		f.round.Close()
		if awaited(t, done) {
			t.Fatal("closed round reported a free source")
		}
	})
	t.Run("allowance", func(t *testing.T) {
		f := newCoordinationFixture(t)
		heldSource(t, f)
		f.round.waited = antigravityProofWait - 20*time.Millisecond
		// Only the allowance may end these waits, never the deadline.
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if f.round.Await(ctx, f.src.Path) || ctx.Err() != nil || f.round.waited < antigravityProofWait {
			t.Fatalf("waited %v of %v: %v", f.round.waited, antigravityProofWait, ctx.Err())
		}
		// The round has no allowance left: the next source returns at once.
		spent := f.round.waited
		if f.round.Await(ctx, f.src.Path) || f.round.waited != spent {
			t.Fatalf("waited past the allowance: %v", f.round.waited-spent)
		}
	})
}
