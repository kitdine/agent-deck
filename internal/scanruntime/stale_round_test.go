package scanruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func writeRolloutFixture(t *testing.T, home, relPath, sessionID, prompt string, at time.Time, tokens int) string {
	t.Helper()
	path := filepath.Join(home, ".codex", "sessions", relPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf(
		"{\"type\":\"session_meta\",\"payload\":{\"id\":%q}}\n"+
			"{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"turn-1\",\"model\":\"gpt-5\"}}\n"+
			"{\"type\":\"visible_user_prompt\",\"session_id\":%q,\"payload\":{\"text\":%q}}\n"+
			"{\"timestamp\":%q,\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":%d,\"output_tokens\":0,\"total_tokens\":%d}}}}\n",
		sessionID, sessionID, prompt, at.UTC().Format(time.RFC3339Nano), tokens, tokens,
	)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendRolloutFixture(t *testing.T, path, sessionID, prompt string, at time.Time, tokens int) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf(
		"{\"type\":\"visible_user_prompt\",\"session_id\":%q,\"payload\":{\"text\":%q}}\n"+
			"{\"timestamp\":%q,\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":%d,\"output_tokens\":0,\"total_tokens\":%d}}}}\n",
		sessionID, prompt, at.UTC().Format(time.RFC3339Nano), tokens, tokens,
	)
	_, writeErr := f.WriteString(text)
	closeErr := f.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func queryTotalUsageTokens(t *testing.T, ctx context.Context, stateRoot string) int {
	t.Helper()
	core, err := store.OpenReadOnly(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var total int
	if err := core.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM usage_events`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	return total
}

func querySessionContains(t *testing.T, ctx context.Context, stateRoot, needle string) bool {
	t.Helper()
	sessions, err := store.OpenSessionsReadOnly(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	var count int
	if err := sessions.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_documents WHERE text LIKE ?`, "%"+needle+"%").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

func waitLocalStateIdle(t *testing.T, stateRoot string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := WithMaintenance(ctx, stateRoot, 30*time.Second, func(context.Context) error { return nil }); err != nil {
			t.Errorf("wait local maintenance barrier: %v", err)
		}
	})
}

func TestServerTerminalTransitionDoesNotStrandPendingRound(t *testing.T) {
	firstStarted := make(chan struct{})
	allowFirstFinish := make(chan struct{})
	inWindow := make(chan struct{})
	releaseWindow := make(chan struct{})

	var mu sync.Mutex
	calls := 0
	srv := &server{
		ctx:       context.Background(),
		stateRoot: t.TempDir(),
		run: func(_ context.Context, _ string, _ string, roundID string, _ bool) Result {
			mu.Lock()
			calls++
			call := calls
			mu.Unlock()
			if call == 1 {
				close(firstStarted)
				<-allowFirstFinish
			}
			return Result{
				RoundID: roundID,
				Usage:   UsageResult{State: "completed"},
				Session: SessionResult{State: "completed"},
			}
		},
	}

	r1, err := srv.startOrJoin("home")
	if err != nil {
		t.Fatalf("start r1: %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("r1 did not start")
	}

	r1.afterTerminal = func() {
		close(inWindow)
		<-releaseWindow
	}
	close(allowFirstFinish)

	select {
	case <-inWindow:
	case <-time.After(2 * time.Second):
		t.Fatal("r1 did not enter post-onTerminal window")
	}

	r2, err := srv.startOrJoin("home")
	close(releaseWindow)
	if err != nil {
		t.Fatalf("start r2: %v", err)
	}
	if r2 == r1 {
		t.Fatal("r2 unexpectedly joined completing r1")
	}

	for name, r := range map[string]*round{"r1": r1, "r2": r2} {
		select {
		case <-r.done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not complete", name)
		}
	}

	r3, err := srv.startOrJoin("home")
	if err != nil {
		t.Fatalf("start r3: %v", err)
	}
	if r3 == r2 {
		t.Fatalf("r3 returned stale stranded pending round %s", r2.id)
	}
	select {
	case <-r3.done:
	case <-time.After(2 * time.Second):
		t.Fatal("r3 did not complete")
	}

	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 3 {
		t.Fatalf("round executions = %d, want 3", gotCalls)
	}

	srv.mu.Lock()
	strandedPending := srv.pending
	srv.lastActivity = time.Now().Add(-2 * defaultIdleTimeout)
	srv.mu.Unlock()
	if strandedPending != nil {
		t.Fatalf("server retained stranded pending round %s", strandedPending.id)
	}
	if !srv.idle() {
		t.Fatal("server never became idle after all rounds completed")
	}
}

func TestForceLocalZeroIntervalDiscoversNewAndAppendedRollouts(t *testing.T) {
	t.Run("ScopeUsage_then_ScopeUsage", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		home := t.TempDir()
		state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
		if err != nil {
			t.Fatal(err)
		}
		waitLocalStateIdle(t, state)
		base := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
		alpha := writeRolloutFixture(t, home, "2026/12/01/alpha.jsonl", "alpha", "alpha-prompt-1", base, 10)

		client := Client{StateRoot: state, Home: home, ForceLocal: true}
		res1, err := client.Request(ctx, ScopeUsage)
		if err != nil || res1.ErrorFor(ScopeUsage) != nil {
			t.Fatalf("first ScopeUsage: res=%+v err=%v", res1, err)
		}

		appendRolloutFixture(t, alpha, "alpha", "alpha-prompt-2", base.Add(time.Minute), 20)
		writeRolloutFixture(t, home, "2026/12/01/beta.jsonl", "beta", "beta-prompt-1", base.Add(2*time.Minute), 30)

		res2, err := client.Request(ctx, ScopeUsage)
		if err != nil || res2.ErrorFor(ScopeUsage) != nil {
			t.Fatalf("second ScopeUsage: res=%+v err=%v", res2, err)
		}
		if res2.RoundID == res1.RoundID {
			t.Fatalf("second ScopeUsage reused stale round %s", res1.RoundID)
		}
		if got := queryTotalUsageTokens(t, ctx, state); got != 60 {
			t.Fatalf("usage total tokens = %d, want 60 (new + appended rollouts)", got)
		}
	})

	t.Run("ScopeUsage_then_ScopeSession", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		home := t.TempDir()
		state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
		if err != nil {
			t.Fatal(err)
		}
		waitLocalStateIdle(t, state)
		base := time.Date(2026, time.December, 1, 11, 0, 0, 0, time.UTC)
		alpha := writeRolloutFixture(t, home, "2026/12/01/alpha.jsonl", "alpha", "alpha-prompt-1", base, 10)

		client := Client{StateRoot: state, Home: home, ForceLocal: true}
		res1, err := client.Request(ctx, ScopeUsage)
		if err != nil || res1.ErrorFor(ScopeUsage) != nil {
			t.Fatalf("first ScopeUsage: res=%+v err=%v", res1, err)
		}

		appendRolloutFixture(t, alpha, "alpha", "alpha-prompt-appended", base.Add(time.Minute), 20)
		writeRolloutFixture(t, home, "2026/12/01/beta.jsonl", "beta", "beta-prompt-new", base.Add(2*time.Minute), 30)

		res2, err := client.Request(ctx, ScopeSession)
		if err != nil || res2.ErrorFor(ScopeSession) != nil {
			t.Fatalf("ScopeSession after ScopeUsage: res=%+v err=%v", res2, err)
		}
		if res2.RoundID == res1.RoundID {
			t.Fatalf("ScopeSession reused stale round %s", res1.RoundID)
		}
		if !querySessionContains(t, ctx, state, "alpha-prompt-appended") {
			t.Fatal("session store missing appended rollout prompt")
		}
		if !querySessionContains(t, ctx, state, "beta-prompt-new") {
			t.Fatal("session store missing newly written rollout prompt")
		}
	})

	t.Run("InterleavedSingleDomainRequests", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		home := t.TempDir()
		state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
		if err != nil {
			t.Fatal(err)
		}
		waitLocalStateIdle(t, state)
		base := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
		alpha := writeRolloutFixture(t, home, "2026/12/01/alpha.jsonl", "alpha", "alpha-1", base, 10)

		client := Client{StateRoot: state, Home: home, ForceLocal: true}
		r1, err := client.Request(ctx, ScopeUsage)
		if err != nil || r1.ErrorFor(ScopeUsage) != nil {
			t.Fatalf("round 1 ScopeUsage: %+v %v", r1, err)
		}

		appendRolloutFixture(t, alpha, "alpha", "alpha-2", base.Add(time.Minute), 15)
		beta := writeRolloutFixture(t, home, "2026/12/01/beta.jsonl", "beta", "beta-1", base.Add(2*time.Minute), 20)

		r2, err := client.Request(ctx, ScopeSession)
		if err != nil || r2.ErrorFor(ScopeSession) != nil {
			t.Fatalf("round 2 ScopeSession: %+v %v", r2, err)
		}
		if r2.RoundID == r1.RoundID {
			t.Fatalf("round 2 reused round 1 %s", r1.RoundID)
		}
		if !querySessionContains(t, ctx, state, "alpha-2") || !querySessionContains(t, ctx, state, "beta-1") {
			t.Fatal("round 2 session store missing alpha-2 or beta-1")
		}

		appendRolloutFixture(t, beta, "beta", "beta-2", base.Add(3*time.Minute), 25)
		writeRolloutFixture(t, home, "2026/12/01/gamma.jsonl", "gamma", "gamma-1", base.Add(4*time.Minute), 30)

		r3, err := client.Request(ctx, ScopeUsage)
		if err != nil || r3.ErrorFor(ScopeUsage) != nil {
			t.Fatalf("round 3 ScopeUsage: %+v %v", r3, err)
		}
		if r3.RoundID == r2.RoundID {
			t.Fatalf("round 3 reused round 2 %s", r2.RoundID)
		}
		if got := queryTotalUsageTokens(t, ctx, state); got != 100 {
			t.Fatalf("round 3 usage tokens = %d, want 100", got)
		}

		r4, err := client.Request(ctx, ScopeBoth)
		if err != nil || r4.ErrorFor(ScopeBoth) != nil {
			t.Fatalf("round 4 ScopeBoth: %+v %v", r4, err)
		}
		if !querySessionContains(t, ctx, state, "beta-2") || !querySessionContains(t, ctx, state, "gamma-1") {
			t.Fatal("round 4 session store missing beta-2 or gamma-1")
		}
	})
}

func TestForceLocalObservedInventoryQueuesFollowUpEvenWhileCoversScope(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 10, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-only", base, 11)

	r1 := newRound(home)
	enteredAfterDiscovery := make(chan struct{})
	releaseAfterDiscovery := make(chan struct{})
	r1.afterDiscovery = func([]ingest.Source) {
		close(enteredAfterDiscovery)
		<-releaseAfterDiscovery
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-enteredAfterDiscovery:
	case <-ctx.Done():
		t.Fatal("r1 did not reach afterDiscovery")
	}

	// r1 has observedInventory() == true, while both usageDone and sessionDone
	// are still open (r1.covers(ScopeSession) == true and r1.covers(ScopeBoth) == true).
	if !r1.observedInventory() || !r1.covers(ScopeSession) {
		close(releaseAfterDiscovery)
		t.Fatalf("unexpected r1 state: observed=%t coversSession=%t", r1.observedInventory(), r1.covers(ScopeSession))
	}
	writeRolloutFixture(t, home, "2026/12/02/beta.jsonl", "beta", "beta-after-discovery", base.Add(time.Minute), 22)

	type outcome struct {
		res Result
		err error
	}
	secondReady := make(chan struct{})
	thirdReady := make(chan struct{})
	var secondOnce, thirdOnce sync.Once
	secondDone := make(chan outcome, 1)
	thirdDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeSession, nil, func(Progress) {
			secondOnce.Do(func() { close(secondReady) })
		})
		secondDone <- outcome{res: res, err: reqErr}
	}()
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeUsage, nil, func(Progress) {
			thirdOnce.Do(func() { close(thirdReady) })
		})
		thirdDone <- outcome{res: res, err: reqErr}
	}()

	for _, ready := range []chan struct{}{secondReady, thirdReady} {
		select {
		case <-ready:
		case <-ctx.Done():
			close(releaseAfterDiscovery)
			t.Fatal("late local requests did not attach before predecessor release")
		}
	}
	close(releaseAfterDiscovery)

	out2 := <-secondDone
	out3 := <-thirdDone
	if out2.err != nil || out2.res.ErrorFor(ScopeSession) != nil {
		t.Fatalf("follow-up ScopeSession localRequest: res=%+v err=%v", out2.res, out2.err)
	}
	if out3.err != nil || out3.res.ErrorFor(ScopeUsage) != nil {
		t.Fatalf("follow-up ScopeUsage localRequest: res=%+v err=%v", out3.res, out3.err)
	}
	if out2.res.RoundID == r1.id {
		t.Fatalf("request after observedInventory joined stale round %s", r1.id)
	}
	if out3.res.RoundID != out2.res.RoundID {
		t.Fatalf("concurrent late requests did not coalesce into one follow-up round: %s vs %s", out2.res.RoundID, out3.res.RoundID)
	}
	if !querySessionContains(t, ctx, state, "beta-after-discovery") {
		t.Fatal("follow-up round did not rediscover beta-after-discovery")
	}
	if got := queryTotalUsageTokens(t, ctx, state); got != 33 {
		t.Fatalf("follow-up usage tokens = %d, want 33", got)
	}
}

func TestForceLocalCoversCheckQueuesFollowUpBeforeInventoryObserved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 11, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-covers", base, 17)

	r1 := newRound(home)
	r1.setResult(Result{RoundID: r1.id, Session: SessionResult{State: "processing"}})
	r1.setUsage(UsageResult{State: "completed"})
	r1.onTerminal = func(Result) error { return completeLocalRound(state, r1) }

	localRounds.Lock()
	localRounds.byState[state] = r1
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	// r1 has NOT observed inventory yet, covers ScopeSession, does NOT cover ScopeUsage.
	type outcome struct {
		res Result
		err error
	}
	usageReady := make(chan struct{})
	sessionReady := make(chan struct{})
	var usageOnce, sessionOnce sync.Once
	usageCh := make(chan outcome, 1)
	sessionCh := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeUsage, nil, func(Progress) {
			usageOnce.Do(func() { close(usageReady) })
		})
		usageCh <- outcome{res: res, err: reqErr}
	}()
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeSession, nil, func(Progress) {
			sessionOnce.Do(func() { close(sessionReady) })
		})
		sessionCh <- outcome{res: res, err: reqErr}
	}()

	for _, ready := range []chan struct{}{usageReady, sessionReady} {
		select {
		case <-ready:
		case <-ctx.Done():
			r1.complete()
			t.Fatal("local requests did not attach")
		}
	}

	localRounds.Lock()
	pending := localRounds.pending[state]
	localRounds.Unlock()
	if pending == nil || pending == r1 {
		r1.complete()
		t.Fatalf("ScopeUsage did not queue follow-up round; pending=%v", pending)
	}
	select {
	case out := <-usageCh:
		r1.complete()
		t.Fatalf("ScopeUsage joined round that no longer covered ScopeUsage: res=%+v err=%v", out.res, out.err)
	default:
	}

	r1.setSession(SessionResult{State: "completed"})
	sessionOut := <-sessionCh
	if sessionOut.err != nil || sessionOut.res.RoundID != r1.id {
		r1.complete()
		t.Fatalf("ScopeSession did not coalesce into covered round: res=%+v err=%v", sessionOut.res, sessionOut.err)
	}

	r1.complete()
	usageOut := <-usageCh
	if usageOut.err != nil || usageOut.res.ErrorFor(ScopeUsage) != nil {
		t.Fatalf("queued ScopeUsage follow-up failed: res=%+v err=%v", usageOut.res, usageOut.err)
	}
	if usageOut.res.RoundID != pending.id || usageOut.res.RoundID == r1.id {
		t.Fatalf("ScopeUsage follow-up round=%s, want pending %s (not %s)", usageOut.res.RoundID, pending.id, r1.id)
	}
}

func TestForceLocalCoalescesConcurrentRequestsBeforeInventoryObserved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-coalesce", base, 13)

	r1 := newRound(home)
	enteredBeforeDiscovery := make(chan struct{})
	releaseBeforeDiscovery := make(chan struct{})
	r1.beforeDiscovery = func() {
		close(enteredBeforeDiscovery)
		<-releaseBeforeDiscovery
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-enteredBeforeDiscovery:
	case <-ctx.Done():
		t.Fatal("r1 did not reach beforeDiscovery")
	}

	type outcome struct {
		scope Scope
		res   Result
		err   error
	}
	scopes := []Scope{ScopeUsage, ScopeSession, ScopeBoth}
	ready := make(chan struct{}, len(scopes))
	results := make(chan outcome, len(scopes))
	for _, sc := range scopes {
		sc := sc
		go func() {
			var once sync.Once
			res, reqErr := localRequest(ctx, state, home, sc, nil, func(Progress) {
				once.Do(func() { ready <- struct{}{} })
			})
			results <- outcome{scope: sc, res: res, err: reqErr}
		}()
	}
	for range scopes {
		select {
		case <-ready:
		case <-ctx.Done():
			close(releaseBeforeDiscovery)
			t.Fatal("concurrent local requests did not attach before discovery")
		}
	}
	close(releaseBeforeDiscovery)

	for range scopes {
		out := <-results
		if out.err != nil || out.res.ErrorFor(out.scope) != nil {
			t.Fatalf("scope %s failed: res=%+v err=%v", out.scope, out.res, out.err)
		}
		if out.res.RoundID != r1.id {
			t.Fatalf("scope %s created separate round %s instead of coalescing into %s", out.scope, out.res.RoundID, r1.id)
		}
	}
}

func TestLocalRoundHoldsScanLockUntilAfterDoneCloses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, time.December, 2, 13, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-lock", base, 9)

	r := newRound(home)
	var terminalLockErr error
	var afterTerminalLockErr error
	r.onTerminal = func(Result) error {
		release, lockErr := AcquireMaintenance(ctx, state, 0)
		terminalLockErr = lockErr
		if release != nil {
			_ = release()
		}
		return nil
	}
	r.afterTerminal = func() {
		release, lockErr := AcquireMaintenance(ctx, state, 0)
		afterTerminalLockErr = lockErr
		if release != nil {
			_ = release()
		}
	}

	r.execute(ctx, state, false)

	if !errors.Is(terminalLockErr, store.ErrStateBusy) {
		t.Fatalf("AcquireMaintenance inside onTerminal err = %v, want state_busy while round is not done", terminalLockErr)
	}
	if !errors.Is(afterTerminalLockErr, store.ErrStateBusy) {
		t.Fatalf("AcquireMaintenance before close(done) err = %v, want state_busy", afterTerminalLockErr)
	}
	if !r.completed() {
		t.Fatal("round.completed() is false after execute returned")
	}
	release, err := AcquireMaintenance(ctx, state, 0)
	if err != nil {
		t.Fatalf("AcquireMaintenance after execute returned failed: %v", err)
	}
	_ = release()
}

func TestForceLocalPromotesPendingOnPredecessorCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 14, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-promote", base, 11)

	r1 := newRound(home)
	inR1 := make(chan struct{})
	releaseR1 := make(chan struct{})
	r1.afterDiscovery = func([]ingest.Source) {
		close(inR1)
		<-releaseR1
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-inR1:
	case <-ctx.Done():
		t.Fatal("r1 did not reach afterDiscovery")
	}

	type outcome struct {
		res Result
		err error
	}
	bReady := make(chan struct{})
	var bOnce sync.Once
	bDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			bOnce.Do(func() { close(bReady) })
		})
		bDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-bReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("follow-up request B did not attach")
	}

	localRounds.Lock()
	followUp := localRounds.pending[state]
	localRounds.Unlock()
	if followUp == nil || followUp == r1 {
		close(releaseR1)
		t.Fatalf("expected follow-up round pending behind r1, got %v", followUp)
	}

	inFollowUp := make(chan struct{})
	releaseFollowUp := make(chan struct{})
	followUp.beforeDiscovery = func() {
		close(inFollowUp)
		<-releaseFollowUp
	}
	close(releaseR1)

	select {
	case <-inFollowUp:
	case <-ctx.Done():
		close(releaseFollowUp)
		t.Fatal("follow-up round did not start discovery")
	}

	localRounds.Lock()
	current := localRounds.byState[state]
	pending := localRounds.pending[state]
	localRounds.Unlock()
	if current != followUp || pending != nil {
		close(releaseFollowUp)
		t.Fatalf("follow-up not promoted on predecessor completion: current=%v pending=%v want=%v", current, pending, followUp)
	}

	cReady := make(chan struct{})
	var cOnce sync.Once
	cDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			cOnce.Do(func() { close(cReady) })
		})
		cDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-cReady:
	case <-ctx.Done():
		close(releaseFollowUp)
		t.Fatal("request C did not attach before follow-up discovery")
	}
	close(releaseFollowUp)

	b := <-bDone
	c := <-cDone
	if b.err != nil || b.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("request B failed: res=%+v err=%v", b.res, b.err)
	}
	if c.err != nil || c.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("request C failed: res=%+v err=%v", c.res, c.err)
	}
	if b.res.RoundID != followUp.id || c.res.RoundID != followUp.id {
		t.Fatalf("request C did not coalesce into promoted follow-up: B=%s C=%s followUp=%s", b.res.RoundID, c.res.RoundID, followUp.id)
	}
}

func TestForceLocalFollowUpWaitsForPredecessorCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 15, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-wait", base, 12)

	r1 := newRound(home)
	inR1 := make(chan struct{})
	releaseR1 := make(chan struct{})
	r1.afterDiscovery = func([]ingest.Source) {
		close(inR1)
		<-releaseR1
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-inR1:
	case <-ctx.Done():
		t.Fatal("r1 did not reach afterDiscovery")
	}

	type outcome struct {
		res Result
		err error
	}
	bReady := make(chan struct{})
	var bOnce sync.Once
	bDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			bOnce.Do(func() { close(bReady) })
		})
		bDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-bReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("follow-up request did not attach")
	}
	close(releaseR1)

	r1Res, err := r1.wait(ctx, ScopeBoth)
	if err != nil || r1Res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("r1 failed: res=%+v err=%v", r1Res, err)
	}
	bOut := <-bDone
	if bOut.err != nil || bOut.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("follow-up failed: res=%+v err=%v", bOut.res, bOut.err)
	}
	if bOut.res.RoundID == r1.id {
		t.Fatalf("follow-up reused r1 %s", r1.id)
	}
	if bOut.res.StartedAt.Before(r1Res.CompletedAt) {
		t.Fatalf("follow-up started at %v before predecessor completed at %v", bOut.res.StartedAt, r1Res.CompletedAt)
	}
}

func TestForceLocalDoesNotJoinPausingRound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 16, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-pausing", base, 14)

	r1 := newRound(home)
	inR1 := make(chan struct{})
	releaseR1 := make(chan struct{})
	r1.beforeDiscovery = func() {
		close(inR1)
		<-releaseR1
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	appCtx, appCancel := context.WithCancel(ctx)
	appReady := make(chan struct{})
	var appOnce sync.Once
	appDone := make(chan error, 1)
	go func() {
		_, reqErr := localServingRequest(appCtx, state, home, ScopeBoth, nil, func(Progress) {
			appOnce.Do(func() { close(appReady) })
		}, true, nil)
		appDone <- reqErr
	}()

	select {
	case <-appReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("app owner did not attach to r1")
	}
	select {
	case <-inR1:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("r1 did not reach beforeDiscovery")
	}

	appCancel()
	<-appDone

	r1.mu.RLock()
	r1Pausing := r1.pausing
	r1.mu.RUnlock()
	if !r1Pausing {
		close(releaseR1)
		t.Fatal("r1 was not marked pausing after sole app owner left")
	}

	type outcome struct {
		res Result
		err error
	}
	cliReady := make(chan struct{})
	var cliOnce sync.Once
	cliDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			cliOnce.Do(func() { close(cliReady) })
		})
		cliDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-cliReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("CLI request did not attach")
	}
	close(releaseR1)

	<-r1.done
	cliOut := <-cliDone
	if cliOut.err != nil || cliOut.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("CLI request failed after joining pausing round: res=%+v err=%v", cliOut.res, cliOut.err)
	}
	if cliOut.res.RoundID == r1.id {
		t.Fatalf("CLI request joined pausing round %s", r1.id)
	}
}

func TestForceLocalUpgradesPendingRoundForServingRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 17, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-upgrade", base, 19)

	r1 := newRound(home)
	inR1 := make(chan struct{})
	releaseR1 := make(chan struct{})
	r1.afterDiscovery = func([]ingest.Source) {
		close(inR1)
		<-releaseR1
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-inR1:
	case <-ctx.Done():
		t.Fatal("r1 did not reach afterDiscovery")
	}

	type outcome struct {
		res Result
		err error
	}
	cliReady := make(chan struct{})
	var cliOnce sync.Once
	cliDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			cliOnce.Do(func() { close(cliReady) })
		})
		cliDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-cliReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("CLI request did not queue pending round")
	}

	localRounds.Lock()
	pending := localRounds.pending[state]
	localRounds.Unlock()
	if pending == nil || pending == r1 {
		close(releaseR1)
		t.Fatalf("expected non-serving pending round, got %v", pending)
	}
	pending.mu.RLock()
	initialServing := pending.serving
	pending.mu.RUnlock()
	if initialServing {
		close(releaseR1)
		t.Fatal("CLI-queued pending round unexpectedly started with serving=true")
	}

	var publications atomic.Int32
	servingReady := make(chan struct{})
	var servingOnce sync.Once
	servingDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localServingRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			servingOnce.Do(func() { close(servingReady) })
		}, true, func(desktop.ServingSnapshot) {
			publications.Add(1)
		})
		servingDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-servingReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("serving request did not attach to pending round")
	}

	pending.mu.RLock()
	upgraded := pending.serving
	pending.mu.RUnlock()
	r1.mu.RLock()
	r1Serving := r1.serving
	r1.mu.RUnlock()
	if !upgraded || r1Serving {
		close(releaseR1)
		t.Fatalf("pending serving upgrade failed: pending.serving=%t r1.serving=%t", upgraded, r1Serving)
	}
	close(releaseR1)

	cliOut := <-cliDone
	servingOut := <-servingDone
	if cliOut.err != nil || cliOut.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("CLI pending round failed: res=%+v err=%v", cliOut.res, cliOut.err)
	}
	if servingOut.err != nil || servingOut.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("serving pending round failed: res=%+v err=%v", servingOut.res, servingOut.err)
	}
	if cliOut.res.RoundID != pending.id || servingOut.res.RoundID != pending.id {
		t.Fatalf("requests did not coalesce into upgraded pending round: cli=%s serving=%s pending=%s", cliOut.res.RoundID, servingOut.res.RoundID, pending.id)
	}
	if publications.Load() == 0 {
		t.Fatal("upgraded pending round emitted no serving publication")
	}
}

func TestForceLocalDoesNotJoinPausedPendingRound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	state, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	waitLocalStateIdle(t, state)
	base := time.Date(2026, time.December, 2, 18, 0, 0, 0, time.UTC)
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-paused-pending", base, 15)

	r1 := newRound(home)
	inR1 := make(chan struct{})
	releaseR1 := make(chan struct{})
	r1.afterDiscovery = func([]ingest.Source) {
		close(inR1)
		<-releaseR1
	}
	localRounds.Lock()
	localRounds.byState[state] = r1
	r1.registerOwner("r1", false)
	launchLocalRoundLocked(state, r1)
	localRounds.Unlock()
	t.Cleanup(func() {
		localRounds.Lock()
		delete(localRounds.byState, state)
		delete(localRounds.pending, state)
		localRounds.Unlock()
	})

	select {
	case <-inR1:
	case <-ctx.Done():
		t.Fatal("r1 did not reach afterDiscovery")
	}
	writeRolloutFixture(t, home, "2026/12/02/beta.jsonl", "beta", "beta-after-paused-pending", base.Add(time.Minute), 25)

	appCtx, appCancel := context.WithCancel(ctx)
	appReady := make(chan struct{})
	var appOnce sync.Once
	appDone := make(chan error, 1)
	go func() {
		_, reqErr := localServingRequest(appCtx, state, home, ScopeBoth, nil, func(Progress) {
			appOnce.Do(func() { close(appReady) })
		}, true, nil)
		appDone <- reqErr
	}()
	select {
	case <-appReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("app request did not queue pending round")
	}

	localRounds.Lock()
	p1 := localRounds.pending[state]
	localRounds.Unlock()
	if p1 == nil || p1 == r1 {
		close(releaseR1)
		t.Fatalf("expected app-owned pending round, got %v", p1)
	}

	appCancel()
	<-appDone

	p1.mu.RLock()
	p1Paused := p1.pausing
	p1.mu.RUnlock()
	if !p1Paused {
		close(releaseR1)
		t.Fatal("pending round was not marked pausing after sole app owner left")
	}
	var p1Discovered atomic.Bool
	p1.beforeDiscovery = func() {
		p1Discovered.Store(true)
	}

	type outcome struct {
		res Result
		err error
	}
	cliReady := make(chan struct{})
	var cliOnce sync.Once
	cliDone := make(chan outcome, 1)
	go func() {
		res, reqErr := localRequest(ctx, state, home, ScopeBoth, nil, func(Progress) {
			cliOnce.Do(func() { close(cliReady) })
		})
		cliDone <- outcome{res: res, err: reqErr}
	}()
	select {
	case <-cliReady:
	case <-ctx.Done():
		close(releaseR1)
		t.Fatal("CLI request did not attach")
	}

	localRounds.Lock()
	p2 := localRounds.pending[state]
	localRounds.Unlock()
	if p2 == nil || p2 == p1 || p2 == r1 {
		close(releaseR1)
		t.Fatalf("CLI request did not replace paused pending round: p1=%v p2=%v", p1, p2)
	}
	close(releaseR1)

	<-p1.done
	cliOut := <-cliDone
	if cliOut.err != nil || cliOut.res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("CLI request inherited paused pending cancellation: res=%+v err=%v", cliOut.res, cliOut.err)
	}
	if cliOut.res.RoundID != p2.id || cliOut.res.RoundID == p1.id {
		t.Fatalf("CLI request round=%s, want replacement %s (not paused %s)", cliOut.res.RoundID, p2.id, p1.id)
	}
	if p1Discovered.Load() {
		t.Fatal("paused pending round unexpectedly entered discovery instead of short-circuiting")
	}
	if p1Res := p1.snapshot(); p1Res.RoundID != p1.id || !p1Res.StartedAt.IsZero() || p1Res.Usage.ErrorCode != "cancelled" || p1Res.Session.ErrorCode != "cancelled" {
		t.Fatalf("paused pending round outcome=%+v, want round %s cancelled before start", p1Res, p1.id)
	}
	if !querySessionContains(t, ctx, state, "beta-after-paused-pending") {
		t.Fatal("replacement follow-up round did not discover beta-after-paused-pending")
	}
}

func TestServerDoesNotJoinPausedPendingRound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state := t.TempDir()
	journal, err := openReceiptJournal(state)
	if err != nil {
		t.Fatal(err)
	}

	r1Started := make(chan struct{})
	releaseR1 := make(chan struct{})
	releaseR3 := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	var executed []string
	srv := &server{
		ctx:       ctx,
		stateRoot: state,
		stateID:   "state",
		journal:   journal,
		rounds:    map[string]*round{},
		run: func(_ context.Context, _ string, _ string, roundID string, _ bool) Result {
			mu.Lock()
			calls++
			call := calls
			executed = append(executed, roundID)
			mu.Unlock()
			if call == 1 {
				close(r1Started)
				<-releaseR1
			} else if call == 3 {
				select {
				case <-releaseR3:
				case <-ctx.Done():
				}
			}
			return Result{
				RoundID: roundID,
				Usage:   UsageResult{State: "completed"},
				Session: SessionResult{State: "completed"},
			}
		},
	}

	r1, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "cli-1", StateID: "state", Home: "home", Scope: ScopeBoth,
	})
	if err != nil || terminal != nil {
		t.Fatalf("accept cli-1: round=%v terminal=%v err=%v", r1, terminal, err)
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseR1) }) }
	t.Cleanup(func() {
		release()
		srv.waitForLaunchedRounds()
	})
	select {
	case <-r1Started:
	case <-ctx.Done():
		t.Fatal("r1 did not start")
	}
	r1.inventoryOnce.Do(func() { close(r1.inventoryObserved) })

	p1, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "app-1", StateID: "state", Home: "home", Scope: ScopeBoth, AppOwned: true, Serving: true,
	})
	if err != nil || terminal != nil || p1 == r1 {
		t.Fatalf("accept app-1: round=%v terminal=%v err=%v", p1, terminal, err)
	}

	srv.mu.Lock()
	p1.releaseAppOwner("app-1")
	srv.mu.Unlock()
	p1.mu.RLock()
	p1Paused := p1.pausing
	p1.mu.RUnlock()
	if !p1Paused {
		t.Fatal("server pending round was not marked pausing after sole app owner left")
	}

	p2, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "cli-2", StateID: "state", Home: "home", Scope: ScopeBoth,
	})
	if err != nil || terminal != nil || p2 == p1 || p2 == r1 {
		t.Fatalf("accept cli-2 joined paused pending: p2=%v p1=%v terminal=%v err=%v", p2, p1, terminal, err)
	}

	srv.mu.Lock()
	gotPending := srv.pending
	srv.mu.Unlock()
	if gotPending != p2 {
		t.Fatalf("server.pending = %v, want replacement round %v", gotPending, p2)
	}

	p2Joined, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "cli-2b", StateID: "state", Home: "home", Scope: ScopeBoth,
	})
	if err != nil || terminal != nil || p2Joined != p2 {
		t.Fatalf("accept cli-2b did not join replacement pending: got=%v want=%v terminal=%v err=%v", p2Joined, p2, terminal, err)
	}

	release()

	for name, r := range map[string]*round{"r1": r1, "p1": p1, "p2": p2} {
		select {
		case <-r.done:
		case <-ctx.Done():
			t.Fatalf("%s did not complete", name)
		}
	}

	p2Res, err := p2.wait(ctx, ScopeBoth)
	if err != nil || p2Res.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("replacement server round p2 failed: res=%+v err=%v", p2Res, err)
	}
	if p1Res := p1.snapshot(); p1Res.RoundID != p1.id || !p1Res.StartedAt.IsZero() || p1Res.Usage.ErrorCode != "cancelled" || p1Res.Session.ErrorCode != "cancelled" {
		t.Fatalf("paused server pending round p1 outcome=%+v, want round %s cancelled before start", p1Res, p1.id)
	}
	if receipt, found := journal.get("app-1"); !found || receipt.Result == nil || receipt.Result.RoundID != p1.id {
		t.Fatalf("persisted receipt for paused app-1 = %+v (found=%t), want RoundID %s", receipt, found, p1.id)
	}

	mu.Lock()
	gotCalls := calls
	gotExecuted := append([]string(nil), executed...)
	mu.Unlock()
	if gotCalls != 2 || gotExecuted[0] != r1.id || gotExecuted[1] != p2.id {
		t.Fatalf("executed rounds = %v (count=%d), want [%s %s]", gotExecuted, gotCalls, r1.id, p2.id)
	}

	srv.mu.Lock()
	pendingLeft := srv.pending
	roundsLeft := len(srv.rounds)
	srv.mu.Unlock()
	if pendingLeft != nil || roundsLeft != 0 {
		t.Fatalf("server retained rounds after completion: pending=%v rounds=%d", pendingLeft, roundsLeft)
	}

	// Admission wins first. Even if the idle interval elapses while cli-3
	// is running, the listener must keep serving the accepted round.
	r3, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "cli-3", StateID: "state", Home: "home", Scope: ScopeBoth,
	})
	if err != nil || terminal != nil || r3 == nil || r3 == r1 || r3 == p1 || r3 == p2 {
		t.Fatalf("accept cli-3: round=%v terminal=%v err=%v", r3, terminal, err)
	}
	srv.mu.Lock()
	srv.lastActivity = time.Now().Add(-2 * defaultIdleTimeout)
	srv.mu.Unlock()
	closing := srv.idle()
	close(releaseR3)
	if closing {
		t.Fatal("idle check closed a worker with an accepted round")
	}
	select {
	case <-r3.done:
	case <-ctx.Done():
		t.Fatal("r3 did not complete")
	}

	// Once idle commits to shutdown, a late handler cannot revive this worker.
	srv.mu.Lock()
	srv.lastActivity = time.Now().Add(-2 * defaultIdleTimeout)
	srv.mu.Unlock()
	if !srv.idle() {
		t.Fatal("server did not become idle after paused pending replacement completed")
	}
	late, terminal, err := srv.accept(wireRequest{
		Protocol: ProtocolVersion, Request: "cli-4", StateID: "state", Home: "home", Scope: ScopeBoth,
	})
	if err == nil || late != nil || terminal != nil {
		t.Fatalf("closing worker accepted cli-4: round=%v terminal=%v err=%v", late, terminal, err)
	}
	if _, found := journal.get("cli-4"); found {
		t.Fatal("closing worker persisted a late request")
	}

	mu.Lock()
	finalCalls := calls
	mu.Unlock()
	if finalCalls != 3 {
		t.Fatalf("final executions = %d, want 3", finalCalls)
	}
}
