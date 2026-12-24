package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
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
