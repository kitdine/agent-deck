package quota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

func TestResidentQuotaSharedChecksAndBoundedQueryStart(t *testing.T) {
	_, root, _ := refreshFixture(t)
	checker, err := openQuotaQueryMarker(root.dir, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	defer checker.Close()
	if err := flockQuotaQuery(int(checker.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, busy, err := root.queryStatus(ClientClaude); err != nil || busy {
			t.Fatalf("one shared check blocked another: busy=%v, err=%v", busy, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if query, err := beginQuotaQuery(ctx, root.dir, ClientClaude); query != nil || !errors.Is(err, context.DeadlineExceeded) {
		if query != nil {
			query.release()
		}
		t.Fatalf("query started under a shared check: %v", err)
	}
	if err := flockQuotaQuery(int(checker.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	query, err := beginQuotaQuery(ctx, root.dir, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	defer query.release()
	for client, want := range map[Client]bool{ClientClaude: true, ClientCodex: false, ClientAntigravity: false} {
		if _, got, err := root.queryStatus(client); got != want || err != nil {
			t.Fatalf("query status for %s: got %v want %v, err %v", client, got, want, err)
		}
	}
	query.release()
	if _, busy, err := root.queryStatus(ClientClaude); busy || err != nil {
		t.Fatalf("unlocked marker kept blocking: busy=%v, err=%v", busy, err)
	}
}

func TestResidentQuotaInvalidMarkerReportsRealError(t *testing.T) {
	ctx, root, _ := refreshFixture(t)
	target := filepath.Join(t.TempDir(), "sentinel")
	if err := os.WriteFile(target, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root.Root(), "quota-query-claude.lock")
	if err := os.Symlink(target, marker); err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []Client{ClientClaude}
	_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(10*time.Second), TriggerManual, settings, nil)
	if err == nil || errors.Is(err, store.ErrStateBusy) || len(excluded) != 0 || lock != nil {
		t.Fatalf("bad marker was treated as a conflict: lock=%v, exclusions=%v, err=%v", lock, excluded, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "unchanged" {
		t.Fatalf("marker followed symlink: %q, %v", data, err)
	}
}

func TestResidentQuotaRechecksWhileWaitingForWriteLock(t *testing.T) {
	ctx, root, _ := refreshFixture(t)
	settings := DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []Client{ClientClaude}
	type admission struct {
		lock     *store.Lock
		excluded map[Client]Reason
		err      error
	}
	done := make(chan admission, 1)
	go func() {
		_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(20*time.Second), TriggerManual, settings, nil)
		done <- admission{lock, excluded, err}
	}()
	// No marker exists before the request's first clean shared check.
	waitQuotaMarker(t, root, ClientClaude)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	query, err := beginQuotaQuery(ctx, root.dir, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	defer query.release()
	select {
	case result := <-done:
		if result.err != nil || result.lock != nil || result.excluded[ClientClaude] != RefreshQueryBusy {
			t.Fatalf("waiting did not classify same-client query: %+v", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("blocked request did not notice query while waiting for the root lock")
	}
}

// A query can begin and end between two looks at the marker. The button that
// was waiting then must not run a second one.
func TestResidentQuotaQueryFinishedDuringTheWaitIsNotRepeated(t *testing.T) {
	for _, trigger := range []Trigger{TriggerManual, TriggerLegacyManual, TriggerBackground} {
		ctx, root, write := refreshFixture(t)
		settings := DefaultSettings()
		settings.ProbeEnabled = true
		settings.ProbeClients = []Client{ClientCodex, ClientClaude}
		type admission struct {
			lock     *store.Lock
			excluded map[Client]Reason
			err      error
		}
		done := make(chan admission, 1)
		go func() {
			_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(20*time.Second), trigger, settings, nil)
			done <- admission{lock, excluded, err}
		}()
		// Claude is checked after Codex, so both arrival counts are known.
		waitQuotaMarker(t, root, ClientClaude)
		time.Sleep(2 * quotaQueryPoll)
		// The holder of the write lock queries only Codex, and at once ends.
		query, err := beginQuotaQuery(ctx, root.dir, ClientCodex)
		if err != nil {
			t.Fatal(err)
		}
		query.release()
		if err := write.Release(); err != nil {
			t.Fatal(err)
		}
		result := <-done
		if result.err != nil || result.lock == nil {
			t.Fatalf("trigger %d was not admitted for Claude: %+v", trigger, result)
		}
		if err := result.lock.Release(); err != nil {
			t.Fatal(err)
		}
		want := RefreshQueryBusy
		if trigger == TriggerBackground {
			want = ReasonProbeDisabled
		}
		if len(result.excluded) != 1 || result.excluded[ClientCodex] != want {
			t.Fatalf("trigger %d exclusions after a finished query = %v, want only Codex %q", trigger, result.excluded, want)
		}
	}
}

// The last look at the markers and the write lock are not one step. A query
// that ran in between shows only in the check made under the lock.
func TestResidentQuotaRecheckUnderTheWriteLockSeesAFinishedQuery(t *testing.T) {
	ctx, root, _ := refreshFixture(t)
	admission := queryAdmission{root: root, busy: RefreshQueryBusy, arrival: map[Client]uint64{}, excluded: map[Client]Reason{}, refused: map[Client]Reason{}}
	for _, client := range []Client{ClientCodex, ClientClaude} {
		if err := admission.check(client); err != nil {
			t.Fatal(err)
		}
	}
	query, err := beginQuotaQuery(ctx, root.dir, ClientCodex)
	if err != nil {
		t.Fatal(err)
	}
	query.release()
	if err := admission.recheck(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(admission.excluded) != 1 || admission.excluded[ClientCodex] != RefreshQueryBusy {
		t.Fatalf("exclusions = %v, want only Codex", admission.excluded)
	}
}

func waitQuotaMarker(t *testing.T, root *RefreshCore, client Client) {
	t.Helper()
	marker := filepath.Join(root.Root(), "quota-query-"+string(client)+".lock")
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(marker); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) || time.Now().After(until) {
			t.Fatalf("the request did not reach admission for %s: %v", client, err)
		}
	}
}

func TestResidentQuotaWriteContentionKeepsCutoffAndCancellation(t *testing.T) {
	ctx, root, _ := refreshFixture(t)
	settings := DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []Client{ClientClaude}
	for _, kind := range []string{"cutoff", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			waitCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			var want error = store.ErrStateBusy
			cutoff := time.Now().Add(80 * time.Millisecond)
			if kind == "canceled" {
				want = context.Canceled
				cutoff = time.Now().Add(2 * time.Second)
				timer := time.AfterFunc(50*time.Millisecond, cancel)
				defer timer.Stop()
			}
			_, lock, excluded, err := root.AcquireDesktopRefresh(waitCtx, cutoff, TriggerManual, settings, nil)
			if !errors.Is(err, want) || lock != nil || len(excluded) != 0 {
				t.Fatalf("local contention produced lock=%v, exclusions=%v, err=%v (want %v)", lock, excluded, err, want)
			}
		})
	}
}

func TestResidentQuotaActualSampleOnlyMarksTheProbe(t *testing.T) {
	f := newSampleFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	root, err := OpenRefreshCore(ctx, f.sampler.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	f.probing = func() {
		close(entered)
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.sampler.Run(ctx, SampleStart, ClientCodex, "selected")
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("sample ended before its probe: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	settings := DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []Client{ClientCodex}
	_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(10*time.Second), TriggerManual, settings, nil)
	if err != nil || lock != nil || excluded[ClientCodex] != RefreshQueryBusy {
		t.Fatalf("active sample did not exclude a Codex button: %v %v %v", lock, excluded, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, busy, err := root.queryStatus(ClientCodex); busy || err != nil {
		t.Fatalf("completed probe kept the marker: %v %v", busy, err)
	}
	if _, err := f.sampler.Run(ctx, SampleStart, ClientCodex, "selected"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sampler.Run(ctx, SampleCancel, ClientCodex, "selected"); err != nil {
		t.Fatal(err)
	}
	if f.calls != 1 {
		t.Fatalf("replay or cancellation called the sampled client: %d", f.calls)
	}
	if started, _, err := root.queryStatus(ClientCodex); started != 1 || err != nil {
		t.Fatalf("replay or cancellation took the marker: %d queries, %v", started, err)
	}
	held, err := beginQuotaQuery(ctx, root.dir, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	if _, err := f.sampler.Run(ctx, SampleStart, ClientClaude, "selected"); !errors.Is(err, store.ErrStateBusy) || f.calls != 1 {
		t.Fatalf("a sample during a query of its client = %v after %d calls, want a busy state", err, f.calls)
	}
}

// Admission can fail before "agy --version" runs. That failure is not a fact
// about the executable and must not put its capability into backoff.
func TestResidentQuotaRefusedAdmissionLeavesCapabilityUnknown(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	marker := filepath.Join(f.root.Root(), "quota-query-antigravity.lock")
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := refreshContext(t)
	if _, _, _, err := f.scheduler.RunRefreshWithGuards(ctx, f.root, f.lock, TriggerManual, map[Client]Reason{ClientAntigravity: ""}); !errors.Is(err, errQuotaQueryMarker) {
		t.Fatalf("an unusable marker was not reported: %v", err)
	}
	// The same marker, had it broken after the check that found no query.
	cycle, err := f.scheduler.Store.BeginRefreshCycle(ctx, f.lock, f.scheduler.now())
	if err != nil {
		t.Fatal(err)
	}
	guard, err := f.scheduler.reconcileDelivery(ctx, cycle, f.root, ClientAntigravity, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.scheduler.runAntigravityProbe(ctx, guard, TriggerManual); !errors.Is(err, errQuotaQueryMarker) {
		t.Fatalf("a refused start was not reported: %v", err)
	}
	for _, name := range []string{filepath.Join(f.home, "fixture-calls"), filepath.Join(f.root.Root(), antigravityCapabilityName)} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s exists after a refused start: %v", filepath.Base(name), err)
		}
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", "--version", "usage --json", "-p /credits --output-format json")
}

func TestResidentQuotaIdentityChangeDuringLocalWaitRejectsOldAction(t *testing.T) {
	ctx, root, write := refreshFixture(t)
	if _, err := root.core.DB.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,context_generation) VALUES('claude',1)`); err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []Client{ClientClaude}
	done := make(chan error, 1)
	go func() {
		_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(20*time.Second), TriggerManual, settings, nil)
		if err == nil && lock == nil {
			err = errors.New("identity recheck did not follow normal writer admission")
		}
		if lock != nil {
			err = errors.Join(err, lock.Release())
		}
		if excluded[ClientClaude] != ReasonProbeDisabled {
			err = errors.Join(err, errors.New("old action was admitted against the new account generation"))
		}
		done <- err
	}()
	waitQuotaMarker(t, root, ClientClaude)
	if _, err := root.core.DB.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET context_generation=2 WHERE client='claude'`); err != nil {
		t.Fatal(err)
	}
	if err := write.Release(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
