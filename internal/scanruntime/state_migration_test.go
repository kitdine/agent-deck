package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"golang.org/x/sys/unix"
)

// migrationFixture leaves a state root whose databases have the given coverage
// storage, one counted usage row, and one source nobody has scanned.
func migrationFixture(t *testing.T, core, sessions int) (home, state string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state = filepath.Join(home, "state")
	writeRolloutFixture(t, home, "2026/12/02/alpha.jsonl", "alpha", "alpha-title", time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC), 9)
	coreDB, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer coreDB.Close()
	index, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	statements := map[*store.Store]string{coreDB: `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('old','codex','old','e','2026-12-01T12:00:00Z','model',37,'otel:gone',2);`}
	if core == 1 {
		statements[coreDB] += storetest.CoreSchema42
	}
	if sessions == 1 {
		statements[index] = storetest.SessionStorage1
	}
	for db, statement := range statements {
		if _, err := db.DB.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return home, state
}

func storageVersions(t *testing.T, state string) (versions [2]int, tokens int) {
	t.Helper()
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessionsReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	for i, db := range []*store.Store{core, index} {
		if versions[i], err = db.StorageVersion(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err := core.DB.QueryRow(`SELECT coalesce(sum(input_tokens),0) FROM usage_events WHERE event_key='old'`).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	return versions, tokens
}

func execIndex(t *testing.T, state, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(state, "sessions.sqlite3"))
	if err == nil {
		_, err = db.Exec(statement)
		err = errors.Join(err, db.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestRoundUpgradesBothDatabasesBeforeScanning(t *testing.T) {
	for name, pair := range map[string][2]int{"old pair": {1, 1}, "sessions behind": {2, 1}, "core behind": {1, 2}} {
		t.Run(name, func(t *testing.T) {
			home, state := migrationFixture(t, pair[0], pair[1])
			if versions, _ := storageVersions(t, state); versions != pair {
				t.Fatalf("fixture storage %v, want %v", versions, pair)
			}
			r := newRound(home)
			r.execute(t.Context(), state, false)
			result, err := r.wait(t.Context(), ScopeBoth)
			if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
				t.Fatalf("round %+v, %v", result, err)
			}
			if versions, tokens := storageVersions(t, state); versions != [2]int{2, 2} || tokens != 37 {
				t.Fatalf("storage %v with %d old tokens", versions, tokens)
			}
			// The same read without the startup budget, which a loaded run can miss.
			if generation, err := store.VerifyServingGeneration(t.Context(), state); err != nil || generation.SessionSchema != 2 {
				t.Fatalf("generation %+v, %v", generation, err)
			}
		})
	}
}

// When the second database cannot be upgraded, the first one is not scanned
// either and nothing is published.
func TestRoundStopsWhenTheUpgradeFails(t *testing.T) {
	home, state := migrationFixture(t, 1, 1)
	execIndex(t, state, `CREATE TRIGGER stop BEFORE UPDATE OF schema_version ON serving_generation BEGIN SELECT RAISE(ABORT,'stop'); END`)
	r := newRound(home)
	r.serving = true
	r.execute(t.Context(), state, false)
	result, err := r.wait(t.Context(), ScopeBoth)
	if err != nil || result.Usage.State != "failed" || result.Session.State != "failed" {
		t.Fatalf("round %+v, %v", result, err)
	}
	if versions, tokens := storageVersions(t, state); versions != [2]int{2, 1} || tokens != 37 {
		t.Fatalf("storage %v with %d old tokens", versions, tokens)
	}
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	var sources, runs int
	err = core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_source_files),(SELECT count(*) FROM inventory_runs)`).Scan(&sources, &runs)
	core.Close()
	if err != nil || sources != 0 || runs != 0 {
		t.Fatalf("scanned %d sources in %d inventories on half an upgrade: %v", sources, runs, err)
	}
	for _, name := range []string{"desktop-serving-snapshot.json", "desktop-derived-cache.json"} {
		if _, err := os.Stat(filepath.Join(state, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was published: %v", name, err)
		}
	}
	execIndex(t, state, `DROP TRIGGER stop`)
	r = newRound(home)
	r.execute(t.Context(), state, false)
	if result, err := r.wait(t.Context(), ScopeBoth); err != nil || result.Usage.State != "completed" {
		t.Fatalf("round after the repair %+v, %v", result, err)
	}
	if versions, tokens := storageVersions(t, state); versions != [2]int{2, 2} || tokens != 37 {
		t.Fatalf("storage %v with %d old tokens", versions, tokens)
	}
}

func TestMaintenanceUpgradesOldStateAfterOtherScans(t *testing.T) {
	_, state := migrationFixture(t, 1, 1)
	lock, err := store.AcquireScanLock(t.Context(), state, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	release, err := AcquireMaintenance(ctx, state, 0)
	cancel()
	if err == nil {
		release()
		t.Fatal("upgraded during another scan")
	}
	if !errors.Is(err, store.ErrStateBusy) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("maintenance during another scan: %v", err)
	}
	if versions, _ := storageVersions(t, state); versions != [2]int{1, 1} {
		t.Fatalf("storage changed to %v without the scan lock", versions)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if release, err = AcquireMaintenance(t.Context(), state, time.Second); err != nil {
		t.Fatal(err)
	}
	defer release()
	if versions, tokens := storageVersions(t, state); versions != [2]int{2, 2} || tokens != 37 {
		t.Fatalf("storage %v with %d old tokens", versions, tokens)
	}
}

// A round without the session domain leaves that database alone whatever its
// state is: only the start of a watch may upgrade it.
func TestCoreMaintenanceNeverTouchesTheSessionDatabase(t *testing.T) {
	for name, tc := range map[string]struct {
		sessions  int
		statement string
	}{
		"current":      {2, `UPDATE serving_generation SET revision=revision+1`},
		"behind":       {1, `UPDATE serving_generation SET revision=revision+1`},
		"newer":        {2, `UPDATE serving_generation SET schema_version=3`},
		"without rows": {2, `DELETE FROM serving_generation`},
	} {
		t.Run(name, func(t *testing.T) {
			_, state := migrationFixture(t, 2, tc.sessions)
			execIndex(t, state, tc.statement)
			if err := store.CloseReadPools(); err != nil {
				t.Fatal(err)
			}
			files := func() map[string]os.FileInfo {
				found := map[string]os.FileInfo{}
				for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
					if info, err := os.Lstat(filepath.Join(state, "sessions.sqlite3"+suffix)); err == nil {
						found[suffix] = info
					}
				}
				return found
			}
			before := files()
			for range 2 {
				release, err := AcquireCoreMaintenance(t.Context(), state, time.Second)
				if err != nil {
					t.Fatalf("maintenance consulted the session database: %v", err)
				}
				if err := release(); err != nil {
					t.Fatal(err)
				}
			}
			after := files()
			if len(after) != len(before) {
				t.Fatalf("session files %v, want %v", after, before)
			}
			for suffix, info := range before {
				if now := after[suffix]; now == nil || !os.SameFile(info, now) || !now.ModTime().Equal(info.ModTime()) || now.Size() != info.Size() {
					t.Fatalf("sessions.sqlite3%s changed: %v, want %v", suffix, now, info)
				}
			}
		})
	}
}

func checkMigrationState(t *testing.T, root string, want [2]int) {
	t.Helper()
	if got, tokens := storageVersions(t, root); got != want || tokens != 37 {
		t.Fatalf("storage=%v old tokens=%d, want %v and 37", got, tokens, want)
	}
}

// Maintenance already owns intent but has not yet taken scan.lock. No new
// scanner can use that interval to upgrade either database, even on restart.
func TestScanMigrationHonorsMaintenanceIntent(t *testing.T) {
	for _, tc := range []struct {
		path string
		pair [2]int
	}{
		{"client", [2]int{1, 1}},
		{"local", [2]int{1, 1}},
		{"worker", [2]int{1, 1}},
		{"client", [2]int{2, 1}},
		{"worker", [2]int{1, 2}},
	} {
		t.Run(fmt.Sprintf("%s/%d-%d", tc.path, tc.pair[0], tc.pair[1]), func(t *testing.T) {
			home, root := migrationFixture(t, tc.pair[0], tc.pair[1])
			checkMigrationState(t, root, tc.pair)
			launched := errors.New("detached launch reached")
			client := Client{StateRoot: root, Home: home, ForceLocal: tc.path == "local", RequestID: "migration", Launch: func(context.Context, string) error { return launched }}
			intent, err := tryIntent(root, unix.LOCK_EX)
			if err != nil {
				t.Fatal(err)
			}
			closeIntent := sync.OnceFunc(func() {
				if err := intent.Close(); err != nil {
					t.Error(err)
				}
			})
			defer closeIntent()
			if tc.path == "worker" {
				p := startRecoveryProcess(t, root, "idle")
				select {
				case <-p.done:
					if p.err == nil || !strings.Contains(p.out.String(), errMaintenance.Error()) {
						t.Fatalf("worker %v: %s", p.err, p.out.String())
					}
				case <-time.After(30 * time.Second):
					t.Fatal("worker blocked waiting for maintenance")
				}
			} else if _, err = client.Request(t.Context(), ScopeBoth); !errors.Is(err, errMaintenance) {
				t.Fatalf("scanner bypassed maintenance: %v", err)
			}
			checkMigrationState(t, root, tc.pair)
			for _, name := range []string{"scan.lock", receiptJournalFilename} {
				if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected %s: %v", name, err)
				}
			}
			closeIntent()
			switch tc.path {
			case "worker":
				startRecoveryProcess(t, root, "idle").finish(t)
			case "local":
				got, err := client.Request(t.Context(), ScopeBoth)
				if err != nil || got.ErrorFor(ScopeBoth) != nil {
					t.Fatalf("local result %+v err=%v", got, err)
				}
			default:
				if _, err = client.Request(t.Context(), ScopeBoth); !errors.Is(err, launched) {
					t.Fatalf("launch: %v", err)
				}
			}
			checkMigrationState(t, root, [2]int{2, 2})
		})
	}
}

// Stop the first contended election at its cancellable wait, after the
// nonblocking attempt. No timing guess is needed to insert maintenance.
type migrationWait struct {
	context.Context
	once            sync.Once
	waiting, resume chan struct{}
}

func (c *migrationWait) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.waiting)
		select {
		case <-c.resume:
		case <-c.Context.Done():
		}
	})
	return c.Context.Done()
}

func TestScanMigrationReleasesIntentWhileContended(t *testing.T) {
	for _, action := range []string{"maintenance", "cancel", "timeout"} {
		t.Run(action, func(t *testing.T) {
			_, root := migrationFixture(t, 2, 1)
			lock, err := store.AcquireScanLock(t.Context(), root, 0)
			if err != nil {
				t.Fatal(err)
			}
			unlock := sync.OnceFunc(func() {
				if err := lock.Release(); err != nil {
					t.Error(err)
				}
			})
			defer unlock()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			wait := &migrationWait{Context: ctx, waiting: make(chan struct{}), resume: make(chan struct{})}
			election := func(_ context.Context, root string, budget time.Duration) (*store.Lock, error) {
				return electScanner(wait, root, budget)
			}
			migration := store.WithScanMigrationElection(ctx, election)
			done := make(chan error, 1)
			go func() {
				if action == "timeout" {
					done <- store.MigrateStateBefore(migration, root, time.Now().Add(150*time.Millisecond))
					return
				}
				done <- installation.EnsureStateMigrated(migration, root)
			}()
			select {
			case <-wait.waiting:
			case err := <-done:
				t.Fatalf("migration skipped election: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("no wait after contention")
			}
			intent, err := tryIntent(root, unix.LOCK_EX)
			if err != nil {
				t.Fatalf("waiter retained intent: %v", err)
			}
			want := errMaintenance
			switch action {
			case "maintenance":
				defer intent.Close()
				unlock()
			case "timeout":
				intent.Close()
				want = store.ErrStateBusy
			case "cancel":
				intent.Close()
				cancel()
				want = context.Canceled
			}
			close(wait.resume)
			if err := <-done; !errors.Is(err, want) {
				t.Fatalf("got %v want %v", err, want)
			}
			checkMigrationState(t, root, [2]int{2, 1})
		})
	}
}

// TestMain supplies a synthetic account. Move a closed old pair beneath
// its protected root before installing the synthetic ownership resolver.
func TestProtectedScanMigrationElection(t *testing.T) {
	account, err := platform.AccountHome()
	if err != nil || account == "" || account != os.Getenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME") {
		t.Fatalf("missing isolated account: %v", err)
	}
	home, fixture := migrationFixture(t, 1, 1)
	closeSession := func() {
		t.Helper()
		if err := store.CloseReadPools(); err != nil {
			t.Fatal(err)
		}
		if err := platform.ReleaseStateOwnership(); err != nil {
			t.Fatal(err)
		}
	}
	closeSession()
	resolver := &admissionOwnershipResolver{account: account, reason: "receipt_other_executable"}
	platform.SetInstallationResolver(resolver)
	t.Cleanup(func() {
		defer platform.SetInstallationResolver(isolatedStateTestResolver{account: account})
		closeSession()
	})
	root := filepath.Join(account, ".agentdeck", "migration-"+newID())
	if err = os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(fixture, root); err != nil {
		t.Fatal(err)
	}
	root, err = platform.GuardStateRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	launched := errors.New("launch reached")
	c := Client{StateRoot: root, Home: home, Launch: func(context.Context, string) error { return launched }}
	if _, err := c.Request(t.Context(), ScopeBoth); !errors.Is(err, store.ErrMigrationRequired) || !platform.StateOwnershipHeld() {
		t.Fatalf("borrowed or dropped caller's shared session: %v", err)
	}
	closeSession()

	// The installation must still own the exclusive migration session at
	// election. Losing the installation before the lock attempt must fail.
	checked := false
	ctx := store.WithScanMigrationElection(t.Context(), func(ctx context.Context, physical string, timeout time.Duration) (*store.Lock, error) {
		if physical != root || !platform.StateOwnershipHeld() || !platform.StateMigrationAdmitted(root) {
			t.Fatal("election preceded exclusive ownership")
		}
		checked = true
		resolver.revoked.Store(true)
		return electScanner(ctx, physical, timeout)
	})
	err = installation.EnsureStateMigrated(ctx, root)
	resolver.revoked.Store(false)
	var refused *platform.ErrStateOwnershipRefused
	if !checked || !errors.As(err, &refused) || platform.StateOwnershipHeld() {
		t.Fatalf("revoked election checked=%t err=%v", checked, err)
	}
	checkMigrationState(t, root, [2]int{1, 1})
	closeSession()

	intent, err := tryIntent(root, unix.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Request(t.Context(), ScopeBoth)
	if closeErr := intent.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, errMaintenance) || platform.StateOwnershipHeld() {
		t.Fatalf("maintenance rejection: %v", err)
	}
	checkMigrationState(t, root, [2]int{1, 1})
	closeSession()
	if _, err = c.Request(t.Context(), ScopeBoth); !errors.Is(err, launched) {
		t.Fatalf("upgrade after release: %v", err)
	}
	checkMigrationState(t, root, [2]int{2, 2})
}

// A current root may serve an existing receipt while maintenance waits.
// Only a new obligation should be refused, even through the real Client.
func TestScanIntentAllowsTerminalReplay(t *testing.T) {
	home, root := migrationFixture(t, 2, 2)
	_, id, err := prepareStateRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	j, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = j.accept(scanReceipt{ID: "known", Home: home, StateID: id, Scope: ScopeBoth, RoundID: "old", Observation: 1}); err != nil {
		t.Fatal(err)
	}
	if err = j.terminal("old", Result{RoundID: "old", Usage: UsageResult{State: "completed"}, Session: SessionResult{State: "completed"}}); err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, "growth")
	p.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })
	ack, read := recoveryWire(t, endpoint, wireRequest{Protocol: ProtocolVersion, StateID: id, Home: home, Request: "drain", Scope: ScopeBoth})
	if ack.Type != "accepted" {
		t.Fatal(ack)
	}
	p.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "captured")); return err == nil })
	intent, err := tryIntent(root, unix.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	defer intent.Close()
	client := Client{StateRoot: root, Home: home, RequestID: "known", Launch: func(context.Context, string) error { return errors.New("unwanted launch") }}
	if result, err := client.Request(t.Context(), ScopeBoth); err != nil || result.RoundID != "old" {
		t.Fatalf("terminal replay %+v %v", result, err)
	}
	client.RequestID = "new"
	if _, err = client.Request(t.Context(), ScopeBoth); err == nil || err.Error() != errMaintenance.Error() {
		t.Fatalf("new request: %v", err)
	}
	signalRecovery(t, root, "continue")
	var reply wireResponse
	if err = read.Decode(&reply); err != nil || reply.Type != "terminal" || reply.RoundID != ack.RoundID {
		t.Fatalf("draining: %+v %v", reply, err)
	}
	p.finish(t)
}

func TestScanMigrationStillRequiresPhysicalLock(t *testing.T) {
	_, root := migrationFixture(t, 1, 1)
	ctx := store.WithScanMigrationElection(t.Context(), func(context.Context, string, time.Duration) (*store.Lock, error) {
		return nil, nil
	})
	if err := installation.EnsureStateMigrated(ctx, root); !errors.Is(err, store.ErrLockLost) {
		t.Fatalf("election without ownership: %v", err)
	}
	checkMigrationState(t, root, [2]int{1, 1})
}
