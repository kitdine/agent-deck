package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestSchemaProbeWALPreservesSource(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(map[bool]string{false: "closed", true: "committed-wal"}[live], func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "agentdeck.sqlite3")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, query := range []string{
				"PRAGMA journal_mode=WAL",
				"CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY, version INTEGER NOT NULL)",
				"INSERT INTO schema_metadata VALUES (1, 23)",
				"PRAGMA wal_checkpoint(TRUNCATE)",
				"UPDATE schema_metadata SET version=99",
			} {
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if !live {
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				tx, err := db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if _, err := tx.Exec("UPDATE schema_metadata SET version=100"); err != nil {
					t.Fatal(err)
				}
			}
			before := probeSourceFiles(t, root)
			if live && len(before["agentdeck.sqlite3-wal"]) == 0 {
				t.Fatal("fixture lacks committed WAL")
			}
			lock, err := AcquireLock(context.Background(), root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			_, err = open(context.Background(), root, func(context.Context, string, time.Duration) (stateLock, error) { return nil, ErrStateBusy })
			assertSchemaAhead(t, err, 99)
			after := probeSourceFiles(t, root)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("probe created or changed database/sidecar bytes")
			}
		})
	}
}

func TestPrivateSchemaProbeReadsCommittedWALWithoutCheckpointing(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
	probe, err := schemaProbeSnapshotAttempt(ctx, root, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.cleanup()
	path := probe.path
	before := probeSourceFiles(t, filepath.Dir(path))
	if len(before["agentdeck.sqlite3-wal"]) == 0 {
		t.Fatal("probe fixture lacks a committed WAL")
	}

	assertSchemaAhead(t, readPrivateCoreSchema(ctx, path, CurrentSchemaVersion), CurrentSchemaVersion+1)
	after := probeSourceFiles(t, filepath.Dir(path))
	if before["agentdeck.sqlite3"] != after["agentdeck.sqlite3"] || before["agentdeck.sqlite3-wal"] != after["agentdeck.sqlite3-wal"] {
		t.Fatal("closing the schema probe checkpointed its private WAL")
	}
}

func probeSourceFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := "agentdeck.sqlite3" + suffix
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		result[name] = string(data)
	}
	return result
}

// replaceSchemaProbeCopied installs a hook that runs after each probe attempt
// copies the sources, and counts the attempts.
func replaceSchemaProbeCopied(t *testing.T, hook func(attempt int)) *int {
	t.Helper()
	attempts := new(int)
	previous, pause := schemaProbeCopied, schemaProbeRetryPause
	schemaProbeRetryPause = time.Millisecond
	t.Cleanup(func() { schemaProbeRetryPause = pause })
	schemaProbeCopied = func() {
		*attempts++
		hook(*attempts)
	}
	t.Cleanup(func() { schemaProbeCopied = previous })
	return attempts
}

// touchProbeSource changes only a source file's mtime, as the CLI failure did.
func touchProbeSource(t *testing.T, path string, attempt int) {
	t.Helper()
	when := time.Now().Add(time.Hour + time.Duration(attempt)*time.Second)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestLockedSchemaProbeRetriesAfterATransientSourceWrite(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"delete", "wal"} {
		t.Run(mode, func(t *testing.T) {
			root := antigravitySchemaAheadFixture(t, mode, CurrentSchemaVersion)
			path := filepath.Join(root, "agentdeck.sqlite3")
			// Another handle commits while the first attempt copies the files.
			attempts := replaceSchemaProbeCopied(t, func(attempt int) {
				if attempt != 1 {
					return
				}
				writer, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer writer.Close()
				ownershipExec(t, writer, `INSERT INTO settings(key,value) VALUES('probe.retry','committed')`)
			})
			core, err := Open(ctx, root)
			if err != nil {
				t.Fatalf("open after one transient source write = %v, attempts %d", err, *attempts)
			}
			defer core.Close()
			// A growing WAL invalidates a copied snapshot. The Darwin
			// linked probe checks that the WAL generation is still the same.
			want := 2
			if mode == "wal" && runtime.GOOS == "darwin" {
				want = 1
			}
			if *attempts != want {
				t.Fatalf("probe attempts = %d, want %d", *attempts, want)
			}
			if got, err := schemaVersion(ctx, core.DB); err != nil || got != CurrentSchemaVersion {
				t.Fatalf("schema version = %d, want %d: %v", got, CurrentSchemaVersion, err)
			}
			if got := ownershipCount(t, core.DB, `SELECT count(*) FROM settings WHERE key='probe.retry' AND value='committed'`); got != 1 {
				t.Fatal("lost the write that happened during the first probe attempt")
			}
		})
	}
}

func TestLockedSchemaProbeRetryReadsNewerSchema(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion)
	writer, err := sql.Open("sqlite", filepath.Join(root, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	ownershipExec(t, writer, "PRAGMA wal_autocheckpoint=0")

	newer := CurrentSchemaVersion + 1
	attempts := replaceSchemaProbeCopied(t, func(attempt int) {
		if attempt == 1 {
			// Commit the newer schema version after the first copy of the WAL
			// and move it into the main file, which the first attempt then
			// cannot trust.
			if _, err := writer.ExecContext(ctx, "UPDATE schema_metadata SET version = ?", newer); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Fatal(err)
			}
		}
	})

	err = probeCoreSchema(ctx, root, CurrentSchemaVersion, false)
	assertSchemaAhead(t, err, newer)
	if *attempts != 2 {
		t.Fatalf("probe attempts = %d, want 2", *attempts)
	}
	assertNoSchemaProbeDirs(t, root)
}

func TestLockedSchemaProbeFailsClosedBeforeWritingCore(t *testing.T) {
	ctx := context.Background()
	entries := []struct {
		name string
		open func(context.Context, string) (*Store, error)
	}{{"Open", Open}, {"OpenExisting", OpenExisting}}
	for _, scenario := range []struct {
		name         string
		version      int
		unstable     int // leading attempts whose source changes
		wantAttempts int
		wantAhead    bool
	}{
		{"supported/persistent", CurrentSchemaVersion, schemaProbeLockedAttempts, schemaProbeLockedAttempts, false},
		{"ahead/transient", CurrentSchemaVersion + 1, 1, 2, true},
		{"ahead/persistent", CurrentSchemaVersion + 1, schemaProbeLockedAttempts, schemaProbeLockedAttempts, false},
	} {
		for _, mode := range []string{"delete", "wal"} {
			for _, entry := range entries {
				t.Run(fmt.Sprintf("%s/%s/%s", scenario.name, mode, entry.name), func(t *testing.T) {
					root := antigravitySchemaAheadFixture(t, mode, scenario.version)
					// A main file that keeps changing cannot be read in place or
					// copied consistently in either journal mode.
					source := filepath.Join(root, "agentdeck.sqlite3")
					before := antigravityCoreFileStates(t, root)
					attempts := replaceSchemaProbeCopied(t, func(attempt int) {
						if attempt <= scenario.unstable {
							touchProbeSource(t, source, attempt)
						}
					})
					core, err := entry.open(ctx, root)
					if core != nil {
						core.Close()
						t.Fatal("open returned a writable store")
					}
					if *attempts != scenario.wantAttempts {
						t.Fatalf("probe attempts = %d, want %d", *attempts, scenario.wantAttempts)
					}
					if scenario.wantAhead {
						assertSchemaAhead(t, err, scenario.version)
					} else if !errors.Is(err, errSchemaProbeSourceChanged) {
						t.Fatalf("persistent instability = %v, want %v", err, errSchemaProbeSourceChanged)
					}
					if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
						t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
					}
					assertNoSchemaProbeDirs(t, root)
				})
			}
		}
	}
}

func TestLockedSchemaProbeRetryStopsOnCancellation(t *testing.T) {
	root := antigravitySchemaAheadFixture(t, "delete", CurrentSchemaVersion)
	before := antigravityCoreFileStates(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := replaceSchemaProbeCopied(t, func(attempt int) {
		touchProbeSource(t, filepath.Join(root, "agentdeck.sqlite3"), attempt)
		cancel()
	})
	core, err := Open(ctx, root)
	if core != nil {
		core.Close()
		t.Fatal("canceled open returned a store")
	}
	if !errors.Is(err, context.Canceled) || *attempts != 1 {
		t.Fatalf("canceled open = %v after %d attempts, want context.Canceled after 1", err, *attempts)
	}
	if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
	}
	assertNoSchemaProbeDirs(t, root)
}

func assertNoSchemaProbeDirs(t *testing.T, root string) {
	t.Helper()
	leftovers, err := filepath.Glob(filepath.Join(root, "agentdeck-schema-probe-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("probe snapshots left behind: %v %v", leftovers, err)
	}
}

func TestContentionSchemaProbeDoesNotRetry(t *testing.T) {
	root := antigravitySchemaAheadFixture(t, "delete", CurrentSchemaVersion+1)
	before := antigravityCoreFileStates(t, root)
	attempts := replaceSchemaProbeCopied(t, func(attempt int) {
		touchProbeSource(t, filepath.Join(root, "agentdeck.sqlite3"), attempt)
	})
	// Without the state lock, an unstable source leaves the version unknown and
	// the caller keeps its contention error.
	if ahead := schemaAheadAtRest(context.Background(), root, CurrentSchemaVersion); ahead != nil || *attempts != 1 {
		t.Fatalf("contention probe = %v after %d attempts, want unknown after 1", ahead, *attempts)
	}
	if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
	}
}

func TestContentionSchemaProbeSkipsOversizedWAL(t *testing.T) {
	root := antigravitySchemaAheadFixture(t, "delete", CurrentSchemaVersion+1)
	wal := filepath.Join(root, "agentdeck.sqlite3-wal")
	if err := os.WriteFile(wal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(wal, schemaContentionProbeMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	attempts := replaceSchemaProbeCopied(t, func(int) {})

	if ahead := schemaAheadAtRest(context.Background(), root, CurrentSchemaVersion); ahead != nil || *attempts != 0 {
		t.Fatalf("contention probe = %v after %d copies, want unknown without copying", ahead, *attempts)
	}
	assertNoSchemaProbeDirs(t, root)
}

// A probe whose process was terminated leaves its directory behind. The next
// locked open removes it, without following a planted symlink.
func TestLockedOpenSweepsAbandonedSchemaProbes(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)

	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	abandoned := filepath.Join(root, schemaProbeDirPrefix+"111")
	write(filepath.Join(abandoned, "agentdeck.sqlite3"))
	outside := filepath.Join(t.TempDir(), "kept")
	write(filepath.Join(outside, "data"))
	link := filepath.Join(root, schemaProbeDirPrefix+"222")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	plainFile := filepath.Join(root, schemaProbeDirPrefix+"333")
	write(plainFile)
	unrelated := filepath.Join(root, "backups", "kept")
	write(unrelated)

	staleTemp := filepath.Join(temp, schemaProbeDirPrefix+"444")
	write(filepath.Join(staleTemp, "agentdeck.sqlite3"))
	old := time.Now().Add(-2 * schemaProbeAbandonedAge)
	if err := os.Chtimes(staleTemp, old, old); err != nil {
		t.Fatal(err)
	}
	liveTemp := filepath.Join(temp, schemaProbeDirPrefix+"555")
	write(filepath.Join(liveTemp, "agentdeck.sqlite3"))

	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()

	for _, gone := range []string{abandoned, staleTemp} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("abandoned probe %s was not removed: %v", gone, err)
		}
	}
	for _, kept := range []string{filepath.Join(outside, "data"), link, plainFile, unrelated, filepath.Join(liveTemp, "agentdeck.sqlite3")} {
		if _, err := os.Lstat(kept); err != nil {
			t.Fatalf("sweep removed %s: %v", kept, err)
		}
	}
}

// With the temporary directory aliased to the state root, a contention probe
// of another process may be live there, so only old directories are removed.
func TestLockedOpenKeepsRecentProbesWhenTempIsTheStateRoot(t *testing.T) {
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", alias)
	recent := filepath.Join(root, schemaProbeDirPrefix+"111")
	stale := filepath.Join(root, schemaProbeDirPrefix+"222")
	for _, dir := range []string{recent, stale} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * schemaProbeAbandonedAge)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	sweepAbandonedSchemaProbes(root)
	if _, err := os.Lstat(recent); err != nil {
		t.Fatalf("recent probe was removed: %v", err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale probe was kept: %v", err)
	}
}

// A log replaced by another file is not the log the main file was read with.
func TestLinkedSchemaProbeFailsClosedWhenTheLogIsReplaced(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
	log := filepath.Join(root, "agentdeck.sqlite3-wal")
	attempts := replaceSchemaProbeCopied(t, func(int) {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		replacement := log + ".replacement"
		if err := os.WriteFile(replacement, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, log); err != nil {
			t.Fatal(err)
		}
	})
	links := countLinkedSchemaProbeReads(t, nil)
	if err := probeCoreSchema(ctx, root, CurrentSchemaVersion, false); !errors.Is(err, errSchemaProbeSourceChanged) {
		t.Fatalf("replaced log = %v, want %v", err, errSchemaProbeSourceChanged)
	}
	if *attempts != schemaProbeLockedAttempts || *links != 0 {
		t.Fatalf("attempts = %d, linked reads = %d", *attempts, *links)
	}
	assertNoSchemaProbeDirs(t, root)
}

func countLinkedSchemaProbeReads(t *testing.T, hook func()) *int {
	t.Helper()
	links := new(int)
	previous := schemaProbeLinkRead
	schemaProbeLinkRead = func() {
		*links++
		if hook != nil {
			hook()
		}
	}
	t.Cleanup(func() { schemaProbeLinkRead = previous })
	return links
}
