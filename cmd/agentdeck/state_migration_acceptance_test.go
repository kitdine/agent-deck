//go:build agentdeck_acceptance && darwin

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/ownershiptest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/watch"
)

// migrationProbe runs one side of an upgrade in its own process.
func migrationProbe(mode, root string) int {
	ctx := context.Background()
	wait := func(line string) error {
		fmt.Println(line)
		_, err := io.ReadFull(os.Stdin, make([]byte, 1))
		return err
	}
	var err error
	switch mode {
	case "migration-old-watch":
		err = oldWatch(ctx, root, wait)
	case "migration-half":
		// Exit without any cleanup once the core alone is upgraded.
		if _, err = platform.AcquireStateMigration(ctx, root); err != nil {
			break
		}
		var core *store.Store
		if core, err = store.Open(ctx, root); err != nil {
			break
		}
		if err = core.Close(); err == nil && wait("ready") == nil {
			os.Exit(7)
		}
	case "migration-app":
		// The App's helper calls share one process-wide session with its owner.
		if _, err = platform.GuardStateRoot(root); err != nil {
			break
		}
		started := time.Now()
		if err = installation.EnsureStateMigrated(ctx, root); !errors.Is(err, store.ErrMigrationRequired) || !platform.StateOwnershipHeld() {
			err = fmt.Errorf("migration under a held session: %v", err)
			break
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			err = fmt.Errorf("migration waited %v for this process's own session", elapsed)
			break
		}
		if err = platform.ReleaseStateOwnership(); err != nil {
			break
		}
		if err = installation.EnsureStateMigrated(ctx, root); err == nil {
			fmt.Println("upgraded")
		}
	default:
		err = errors.New("unknown migration probe")
	}
	if err != nil {
		renderCommandErrorText(os.Stderr, err)
		return 1
	}
	return 0
}

// oldWatch stands for a watch of the previous release: it keeps its shared
// session and an open version 1 database for its whole life, but holds the
// scan lock only during a round.
func oldWatch(ctx context.Context, root string, wait func(string) error) error {
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		return err
	}
	defer core.Close()
	round := 0
	service := watch.Service{StateRoot: root, Sources: watch.SourceSet{{Domain: "fixture",
		Snapshot: func(context.Context) (string, error) { return fmt.Sprint(round), nil },
		Scan: func(ctx context.Context) (int, error) {
			round++
			if storage, err := core.StorageVersion(ctx); err != nil || storage != 1 {
				return 0, fmt.Errorf("cached storage %d: %w", storage, err)
			}
			return 0, nil
		}}}, Lock: func(ctx context.Context) (func() error, error) {
		lock, err := store.AcquireScanLock(ctx, root, time.Second)
		if err != nil {
			return nil, err
		}
		return lock.Release, nil
	}}
	if _, err := service.Poll(ctx); err != nil {
		return err
	}
	for {
		if err := wait("ready"); err != nil {
			return err
		}
		if _, err := service.Poll(ctx); err != nil {
			return err
		}
	}
}

// seedOldState leaves the databases of the previous release below root, with
// counted usage and finished coverage.
func seedOldState(t *testing.T, root string) {
	t.Helper()
	ctx := t.Context()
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
	for db, statements := range map[*store.Store][]string{
		core: {storetest.CoreSchema42, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
			VALUES('k','codex','s','e','2026-12-20T12:00:00Z','model',37,'/a',2)`,
			`INSERT INTO inventory_runs SELECT 'done',epoch,'2026-12-20T12:00:00Z',1,'complete' FROM derived_snapshot_generation`},
		sessions: {storetest.SessionStorage1, `INSERT INTO inventory_runs SELECT 'done',epoch,'2026-12-20T12:00:00Z',1,'complete' FROM session_index_generation`},
	} {
		for _, statement := range append(statements, `INSERT INTO domain_coverage_heads VALUES(1,'done')`,
			`INSERT INTO source_domain_checkpoints VALUES('done','/a','i',10,10,'complete')`) {
			if _, err := db.DB.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
	}
}

// stateFiles is the content of every file directly in root. Locks and shared
// memory say nothing about stored data.
func stateFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasSuffix(name, "-shm") || strings.HasSuffix(name, ".lock") || strings.HasPrefix(name, ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "-wal") && len(data) == 0 {
			continue
		}
		result[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return result
}

type migrationState struct {
	Core, CoreStorage, SessionStorage, Tokens int
	CoreCoverage, SessionCoverage             string
}

// readMigrationState reads a private copy, so that it needs no session.
func readMigrationState(t *testing.T, root string) migrationState {
	t.Helper()
	copied := t.TempDir()
	for _, name := range []string{"agentdeck.sqlite3", "agentdeck.sqlite3-wal", "sessions.sqlite3", "sessions.sqlite3-wal"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(copied, name), data, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	const coverage = `(SELECT group_concat(inventory_id||source_path||identity||captured_end||'-'||committed_end||state) FROM source_domain_checkpoints)||(SELECT inventory_id FROM domain_coverage_heads)`
	var state migrationState
	for name, query := range map[string]struct {
		sql     string
		targets []any
	}{
		"agentdeck.sqlite3": {`SELECT (SELECT version FROM schema_metadata),(SELECT schema_version FROM serving_generation),(SELECT sum(input_tokens) FROM usage_events),` + coverage,
			[]any{&state.Core, &state.CoreStorage, &state.Tokens, &state.CoreCoverage}},
		"sessions.sqlite3": {`SELECT (SELECT schema_version FROM serving_generation),` + coverage, []any{&state.SessionStorage, &state.SessionCoverage}},
	} {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(copied, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(db.QueryRow(query.sql).Scan(query.targets...), db.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func queryStateLocation(t *testing.T, f ownershiptest.Fixture, executable string) (location desktopStateLocation) {
	t.Helper()
	code, out := runOwnedCommand(t, f, executable, "--format", "json", "desktop", "state-location")
	var envelope struct {
		Data desktopStateLocation `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); code != 0 || err != nil {
		t.Fatalf("state-location: %d, %v, %s", code, err, out)
	}
	return envelope.Data
}

// migrationAccount is a fixture account whose default state is the protected
// root of an installed program.
func migrationAccount(t *testing.T) (ownershiptest.Fixture, string) {
	t.Helper()
	f := ownershiptest.New(t)
	program := copyProgram(t, f, "AgentDeck.app/Contents/Helpers/agentdeck")
	seedOwnedState(t, f)
	seedOldState(t, f.Real)
	f.Home = f.Account
	registerOwnershipFixture(t, f, program, "homebrew_cask")
	return f, program
}

var upgradedState = migrationState{Core: store.CurrentSchemaVersion, CoreStorage: 2, SessionStorage: 2, Tokens: 37, CoreCoverage: "done/ai10-10completedone", SessionCoverage: "done/ai10-10completedone"}

func TestStateMigrationWaitsForOldProgramAndResumes(t *testing.T) {
	f, program := migrationAccount(t)
	old := startHeldOwnership(t, f, program, "migration-old-watch")
	receipt := receiptSnapshot(t)

	// The package manager replaces the program at the same path. Registering
	// again succeeds without touching the receipt, so the receipt alone cannot
	// tell that an old program still runs.
	staged := copyProgram(t, f, "staged/agentdeck")
	before, err := os.Stat(program)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, program); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(program); err != nil || os.SameFile(before, after) {
		t.Fatalf("the program was not replaced: %v", err)
	}
	code, out := runOwnedCommand(t, f, program, "--format", "json", "install", "register", "--channel", "homebrew_cask", "--executable", program)
	if code != 0 || !strings.Contains(out, `"unchanged":true`) || !bytes.Equal(receipt, receiptSnapshot(t)) {
		t.Fatalf("registration during the old watch: %d %s", code, out)
	}

	files := stateFiles(t, f.Real)
	for name, args := range map[string][]string{
		"state migrate":  {"state", "migrate"},
		"ordinary write": {"provider", "update", "existing-owner-data", "--multiplier", "2"},
		"scan":           {"usage", "scan"},
		"worker":         {"scan-worker"},
	} {
		code, out := runOwnedCommand(t, f, program, args...)
		if code != 1 || !strings.Contains(out, "ownership_busy") {
			t.Fatalf("%s during the old watch: exit %d, %s", name, code, out)
		}
		if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
			t.Fatalf("%s changed the old state: %v, want %v", name, got, files)
		}
	}
	if location := queryStateLocation(t, f, program); !location.Installed || !location.MigrationRequired || location.StateRoot != f.Real {
		t.Fatalf("location during the old watch: %+v", location)
	}
	if _, err := os.Stat(filepath.Join(f.Account, ".agentdeck-dev")); !os.IsNotExist(err) {
		t.Fatalf("a busy upgrade used the development root: %v", err)
	}
	// The old watch survived all of it and still completes a round.
	if _, err := old.input.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if line, err := old.output.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the old watch stopped: %q %v %s", line, err, old.errors.String())
	}
	if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
		t.Fatalf("the state changed: %v, want %v", got, files)
	}

	// Stop exactly that process.
	if err := old.command.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if err := old.command.Wait(); err == nil || old.command.ProcessState == nil {
		t.Fatalf("the old watch is still running: %v", err)
	}

	// The new program upgrades the core and is killed before the sessions.
	half := startHeldOwnership(t, f, program, "migration-half")
	if state := readMigrationState(t, f.Real); state.CoreStorage != 2 || state.SessionStorage != 1 {
		t.Fatalf("interrupted state: %+v", state)
	}
	files = stateFiles(t, f.Real)
	for _, args := range [][]string{{"provider", "list"}, {"usage", "scan"}, {"desktop", "snapshot"}} {
		if code, out := runOwnedCommand(t, f, program, args...); code != 1 || !strings.Contains(out, "ownership_busy") {
			t.Fatalf("%v was admitted to a half upgraded state: %d %s", args, code, out)
		}
	}
	half.finish(t, 7)
	if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
		t.Fatal("a refused reader or the crash changed the half upgraded state")
	}
	want := upgradedState
	want.SessionStorage = 1
	if state := readMigrationState(t, f.Real); state != want {
		t.Fatalf("state after the crash: %+v, want %+v", state, want)
	}
	// A reader may look at the pair, but nothing is served from it.
	if code, out := runOwnedCommand(t, f, program, "--format", "json", "desktop", "snapshot", "--wire-version", "2"); code == 0 {
		t.Fatalf("served a snapshot of a half upgraded state: %s", out)
	}
	if location := queryStateLocation(t, f, program); !location.MigrationRequired {
		t.Fatalf("location of a half upgraded state: %+v", location)
	}

	// A query answers from the half as it is; any write finishes the pair first.
	if code, out := runOwnedCommand(t, f, program, "provider", "list"); code != 0 || !strings.Contains(out, "existing-owner-data") {
		t.Fatalf("query of a half upgraded state: %d %s", code, out)
	}
	if state := readMigrationState(t, f.Real); state != want {
		t.Fatalf("a query changed the half upgraded state: %+v, want %+v", state, want)
	}
	if code, out := runOwnedCommand(t, f, program, "provider", "update", "existing-owner-data", "--multiplier", "2"); code != 0 {
		t.Fatalf("resume through an ordinary command: %d %s", code, out)
	}
	if state := readMigrationState(t, f.Real); state != upgradedState {
		t.Fatalf("resumed state: %+v, want %+v", state, upgradedState)
	}
	if location := queryStateLocation(t, f, program); location.MigrationRequired {
		t.Fatalf("location after the upgrade: %+v", location)
	}
	files = stateFiles(t, f.Real)
	if code, out := runOwnedCommand(t, f, program, "state", "migrate"); code != 0 {
		t.Fatalf("second migration: %d %s", code, out)
	}
	if state := readMigrationState(t, f.Real); state != upgradedState {
		t.Fatalf("a second migration changed the state: %+v", state)
	}
}

func TestStateMigrationReadsNeverUpgrade(t *testing.T) {
	f, program := migrationAccount(t)
	files := stateFiles(t, f.Real)
	for _, args := range [][]string{
		{"version"}, {"doctor"}, {"backup", "list"}, {"desktop", "state-location"}, {"desktop", "snapshot"}, {"quota"},
		{"usage", "stats", "--no-scan"}, {"usage", "summary", "--no-scan"}, {"session", "scope", "get"}, {"session", "classify", "list"}, {"telemetry", "status"},
		{"session", "show", "s1", "--tokens"}, {"usage", "hook", "status"}, {"extension", "doctor"},
		{}, {"help"}, {"completion", "zsh"}, {"provider", "list"}, {"credential", "list"}, {"extension", "list"}, {"price", "list"}, {"session", "list"},
		{"usage", "hook", "event", "codex"}, {"usage", "hook", "setup"}, {"usage", "hook", "remove"},
		{"telemetry", "enable"}, {"telemetry", "disable"}, {"provider", "update", "existing-owner-data"}, {"provider", "remove", "nonsense"},
	} {
		_, out := runOwnedCommand(t, f, program, args...)
		if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
			t.Fatalf("%v changed the old state: %v, want %v\n%s", args, got, files, out)
		}
	}
}

// A Hook upgrades the protected state like any other writer. It waits longer
// than those for a program that is upgrading, and stays silent whatever comes
// of it.
func TestStateMigrationThroughAHook(t *testing.T) {
	f, program := migrationAccount(t)
	transcript := filepath.Join(f.Home, ".codex", "sessions", "2026", "12", "20", "rollout-hooked.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := fmt.Sprintf(`{"session_id":"hooked","hook_event_name":"SessionStart","source":"startup","transcript_path":%q}`, transcript)
	send := func(client, event string) time.Duration {
		t.Helper()
		command := ownershipChild(f, []string{"usage", "hook", "event", client}, false)
		command.Path, command.Args[0], command.Stdin = program, program, strings.NewReader(event)
		command.Env = append(command.Env, hookHostEnvironment(client)...)
		started := time.Now()
		if out, err := command.CombinedOutput(); err != nil || len(out) != 0 {
			t.Errorf("hook: %v, %s", err, out)
		}
		return time.Since(started)
	}
	const end = `{"session_id":"hooked","hook_event_name":"SessionEnd"}`
	files := stateFiles(t, f.Real)
	unchanged := func(when string) {
		t.Helper()
		if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
			t.Fatalf("the hook changed the state %s: %v, want %v", when, got, files)
		}
	}

	// A program of the previous version may run for days: the Hook gives up on
	// it after the usual wait.
	old := startHeldOwnership(t, f, program, "migration-old-watch")
	if waited := send("codex", start); waited > time.Minute {
		t.Fatalf("waited %v for an old program", waited)
	}
	unchanged("beside an old program")
	if err := old.command.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = old.command.Wait()

	// Another program upgrades for longer than the usual wait.
	lock, err := platform.AcquireOwnershipLock(t.Context(), f.Account, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if waited := send("claude", end); waited > time.Minute {
		t.Fatalf("waited %v at the end of a session", waited)
	}
	unchanged("while another program owned it")
	hooked := make(chan time.Duration, 1)
	go func() { hooked <- send("codex", start) }()
	time.Sleep(7 * time.Second)
	unchanged("while another program owned it")
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if waited := <-hooked; waited < 6*time.Second {
		t.Fatalf("the hook gave up after %v", waited)
	}
	if state := readMigrationState(t, f.Real); state != upgradedState {
		t.Fatalf("state after the hook: %+v, want %+v", state, upgradedState)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.Real, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var events string
	if err := db.QueryRow(`SELECT group_concat(hook_event) FROM usage_session_observations WHERE session_id='hooked'`).Scan(&events); err != nil || events != "SessionStart" {
		t.Fatalf("recorded %q: %v", events, err)
	}
}

func TestStateMigrationHeldSessionReleasesAndRetries(t *testing.T) {
	f, program := migrationAccount(t)
	command := ownershipProbeChild(f, "migration-app", f.Real)
	command.Path, command.Args[0] = program, program
	out, err := command.CombinedOutput()
	if err != nil || string(out) != "upgraded\n" {
		t.Fatalf("app stand-in: %v, %s", err, out)
	}
	if state := readMigrationState(t, f.Real); state != upgradedState {
		t.Fatalf("state: %+v, want %+v", state, upgradedState)
	}
}

func TestStateMigrationOtherRootsAndPrograms(t *testing.T) {
	t.Run("sessions first", func(t *testing.T) {
		f, program := migrationAccount(t)
		// A raw copy of the current index stands beside the old core.
		current := filepath.Join(t.TempDir(), "current")
		seedOldState(t, current)
		if err := store.MigrateState(t.Context(), current); err != nil {
			t.Fatal(err)
		}
		if err := store.CloseReadPools(); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"-wal", "-shm"} {
			_ = os.Remove(filepath.Join(f.Real, "sessions.sqlite3"+suffix))
		}
		for _, suffix := range []string{"", "-wal"} {
			data, err := os.ReadFile(filepath.Join(current, "sessions.sqlite3"+suffix))
			if os.IsNotExist(err) {
				continue
			}
			if err == nil {
				err = os.WriteFile(filepath.Join(f.Real, "sessions.sqlite3"+suffix), data, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if state := readMigrationState(t, f.Real); state.CoreStorage != 1 || state.SessionStorage != 2 {
			t.Fatalf("reverse mix: %+v", state)
		}
		if code, out := runOwnedCommand(t, f, program, "state", "migrate"); code != 0 {
			t.Fatalf("reverse mix: %d %s", code, out)
		}
		if state := readMigrationState(t, f.Real); state != upgradedState {
			t.Fatalf("state: %+v, want %+v", state, upgradedState)
		}
	})
	t.Run("unregistered copy", func(t *testing.T) {
		f, _ := migrationAccount(t)
		other := copyProgram(t, f, "saved/agentdeck")
		files := stateFiles(t, f.Real)
		for _, args := range [][]string{{"state", "migrate"}, {"provider", "list"}} {
			code, out := runOwnedCommand(t, f, other, append([]string{"--state-dir", f.Real}, args...)...)
			if code != 1 || !strings.Contains(out, "receipt_other_executable") {
				t.Fatalf("%v from another copy: %d %s", args, code, out)
			}
		}
		if got := stateFiles(t, f.Real); !reflect.DeepEqual(got, files) {
			t.Fatalf("another copy changed the state: %v, want %v", got, files)
		}
	})
	t.Run("custom root", func(t *testing.T) {
		f, program := migrationAccount(t)
		custom := filepath.Join(f.Base, "custom")
		seedOldState(t, custom)
		// Another process owns the protected root; a custom root needs only
		// its own scan lock.
		held := startHeldOwnership(t, f, program, "migration-old-watch")
		lock, err := store.AcquireScanLock(t.Context(), custom, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		files := stateFiles(t, custom)
		code, out := runOwnedCommand(t, f, program, "--state-dir", custom, "state", "migrate")
		if code != 1 || !strings.Contains(out, "state_busy") || !reflect.DeepEqual(stateFiles(t, custom), files) {
			t.Fatalf("migration during another scan: %d %s", code, out)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
		if code, out := runOwnedCommand(t, f, program, "--state-dir", custom, "state", "migrate"); code != 0 {
			t.Fatalf("custom root: %d %s", code, out)
		}
		if state := readMigrationState(t, custom); state != upgradedState {
			t.Fatalf("state: %+v, want %+v", state, upgradedState)
		}
		if state := readMigrationState(t, f.Real); state.Core != 42 || state.SessionStorage != 1 {
			t.Fatalf("the custom root changed the real one: %+v", state)
		}
		_ = held
	})
}
