package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// Stop the maintenance process between its first busy scan.lock attempt
// and retry. Dropping the preceding scan lock leaves only intent held.
type scanMigrationWait struct {
	context.Context
	once          sync.Once
	ready, resume chan struct{}
}

func (w *scanMigrationWait) Done() <-chan struct{} {
	w.once.Do(func() {
		close(w.ready)
		<-w.resume
	})
	return w.Context.Done()
}

func holdScanMigrationIntent(t *testing.T, root string) func() {
	t.Helper()
	previous, err := store.AcquireScanLock(t.Context(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	w := &scanMigrationWait{Context: context.Background(), ready: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		release, err := scanruntime.AcquireCoreMaintenance(w, root, 30*time.Second)
		if err == nil {
			err = release()
		}
		done <- err
	}()
	finish := sync.OnceFunc(func() {
		close(w.resume)
		if err := <-done; err != nil {
			t.Errorf("maintenance failed: %v", err)
		}
	})
	t.Cleanup(finish)
	select {
	case <-w.ready:
	case <-time.After(10 * time.Second):
		previous.Release()
		t.Fatal("maintenance did not wait for the scan lock")
	}
	if err := previous.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "scan.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a free scan lock, got %v", err)
	}
	return finish
}

func scanMigrationPair(t *testing.T, root string, versions [3]int) {
	t.Helper()
	for _, open := range []func(context.Context, string) (*store.Store, error){store.Open, store.OpenSessions} {
		db, err := open(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if versions[1] == 1 {
		execState(t, root, "agentdeck.sqlite3", storetest.CoreSchema42)
	}
	if versions[2] == 1 {
		execState(t, root, "sessions.sqlite3", storetest.SessionStorage1)
	}
	execState(t, root, "agentdeck.sqlite3", `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('before-scan','codex','s','e','2026-12-20T12:00:00Z','model',37,'/a',2)`)
}

func checkScanMigrationPair(t *testing.T, root string, want [3]int) {
	t.Helper()
	got := stateVersions(t, root)
	core, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var tokens int
	if err = core.DB.QueryRow("SELECT input_tokens FROM usage_events WHERE event_key='before-scan'").Scan(&tokens); err != nil || tokens != 37 || got != want {
		t.Fatalf("storage %v, prior tokens %d, want %v and 37: %v", got, tokens, want, err)
	}
}

func TestScanCommandMigrationAdmission(t *testing.T) {
	old := [3]int{42, 1, 1}
	current := [3]int{store.CurrentSchemaVersion, 2, 2}
	for _, tc := range []struct {
		name     string
		before   [3]int
		commands []string
	}{
		{"scan", old, []string{"scan", "usage scan", "session scan"}},
		{"reports", old, []string{"usage summary", "usage stats", "usage signals"}},
		{"worker", [3]int{42, 1, 2}, []string{"scan-worker"}},
		{"bootstrap", [3]int{store.CurrentSchemaVersion, 2, 1}, []string{"desktop bootstrap --format ndjson"}},
		{"refresh", old, []string{"desktop refresh-indexes --format json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			withTestHome(t, home)
			root := filepath.Join(home, "state")
			scanMigrationPair(t, root, tc.before)
			checkScanMigrationPair(t, root, tc.before)
			run := func(args string) error {
				cmd := newRootCommandWithError(bytes.NewReader(nil), io.Discard, io.Discard)
				cmd.SetContext(t.Context())
				cmd.SetArgs(append([]string{"--state-dir", root}, strings.Fields(args)...))
				return cmd.Execute()
			}
			release := holdScanMigrationIntent(t, root)
			for _, args := range tc.commands {
				if err := run(args); err == nil || err.Error() != "scan worker is waiting for maintenance" {
					t.Fatalf("%s during maintenance: %v", args, err)
				}
				checkScanMigrationPair(t, root, tc.before)
			}
			if tc.name == "reports" {
				if err := run("usage summary --no-scan"); err != nil {
					t.Fatal(err)
				}
				checkScanMigrationPair(t, root, tc.before)
			}
			release()
			if tc.name == "reports" {
				waitForBackgroundScan(t, root)
			}
			if err := run(tc.commands[0]); err != nil {
				t.Fatalf("after maintenance: %v", err)
			}
			checkScanMigrationPair(t, root, current)
		})
	}
}

// A pre-existing shared session belongs to the caller. A command that
// opened its own shared session may release it to migrate and guard again.
func TestScanPreflightKeepsOwnershipBoundary(t *testing.T) {
	account, err := platform.AccountHome()
	if err != nil || account == "" || account != os.Getenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME") {
		t.Fatalf("missing isolated account: %v", err)
	}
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
	t.Cleanup(closeSession)
	home := t.TempDir()
	withTestHome(t, home)
	legacy := filepath.Join(home, "legacy")
	old := [3]int{42, 1, 1}
	scanMigrationPair(t, legacy, old)
	root := filepath.Join(account, ".agentdeck", "scan-preflight")
	if err = os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(legacy, root); err != nil {
		t.Fatal(err)
	}
	if _, err = platform.GuardStateRoot(root); err != nil {
		t.Fatal(err)
	}
	opts := commandOptions{format: "json", stateDir: root}
	if _, err = opts.scanStateRoot(t.Context()); !errors.Is(err, store.ErrMigrationRequired) || !platform.StateOwnershipHeld() {
		t.Fatalf("caller session not preserved: %v", err)
	}
	checkScanMigrationPair(t, root, old)
	closeSession()

	opts = commandOptions{format: "json", stateDir: root}
	initial, err := opts.stateRoot()
	if err != nil || opts.ownershipPredates || !platform.StateOwnershipHeld() {
		t.Fatalf("initial command session: %v", err)
	}
	physical, err := opts.scanStateRoot(t.Context())
	if err != nil || physical != initial || !platform.StateOwnershipHeld() || platform.StateMigrationAdmitted(physical) {
		t.Fatalf("post-upgrade guard: root=%q, want %q: %v", physical, initial, err)
	}
	checkScanMigrationPair(t, root, [3]int{store.CurrentSchemaVersion, 2, 2})
}

func TestExplicitStateMigrationKeepsItsOwnAdmission(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	root := filepath.Join(home, "state")
	scanMigrationPair(t, root, [3]int{42, 1, 1})
	release := holdScanMigrationIntent(t, root)
	command := newRootCommandWithError(bytes.NewReader(nil), io.Discard, io.Discard)
	command.SetContext(t.Context())
	command.SetArgs([]string{"--state-dir", root, "state", "migrate"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	checkScanMigrationPair(t, root, [3]int{store.CurrentSchemaVersion, 2, 2})
	release()
}

// A report may need to create the first core before it can open its reader.
// An existing old index must be upgraded with it; a pure read does neither.
func TestUsageReportScanNewRoot(t *testing.T) {
	for _, index := range []bool{false, true} {
		name := "empty"
		if index {
			name = "index-only"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			withTestHome(t, home)
			root := filepath.Join(home, "state")
			before := [3]int{-1, -1, -1}
			if index {
				root = indexWithoutCore(t)
				before[2] = 1
			} else if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) error {
				c := newRootCommandWithError(bytes.NewReader(nil), io.Discard, io.Discard)
				c.SetContext(t.Context())
				c.SetArgs(append([]string{"--state-dir", root, "usage", "stats"}, args...))
				return c.Execute()
			}
			release := holdScanMigrationIntent(t, root)
			if err := run("--no-scan"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("stored-only without a core: %v", err)
			}
			if got := stateVersions(t, root); got != before {
				t.Fatalf("stored-only changed %v to %v", before, got)
			}
			err := run()
			if got := stateVersions(t, root); got != before || err == nil || err.Error() != "scan worker is waiting for maintenance" {
				t.Fatalf("report preflight: %v -> %v, err=%v", before, got, err)
			}
			release()
			waitForBackgroundScan(t, root)
			if err := run(); err != nil {
				t.Fatal(err)
			}
			if got := stateVersions(t, root); got != [3]int{store.CurrentSchemaVersion, 2, 2} {
				t.Fatalf("after release: %v", got)
			}
		})
	}
}
