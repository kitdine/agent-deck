package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

// A store in WAL mode is read through a link to its main file. Commits by
// handles opened earlier keep extending the log during a bulk import, and that
// alone must not fail the open.
func TestLinkedSchemaProbeAcceptsALogThatKeepsChanging(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion)
	path := filepath.Join(root, "agentdeck.sqlite3")
	live, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	live.SetMaxOpenConns(1)
	ownershipExec(t, live, "PRAGMA wal_autocheckpoint=0")
	ownershipExec(t, live, `INSERT INTO settings(key,value) VALUES('probe.live','before')`)
	attempts := replaceSchemaProbeCopied(t, func(attempt int) {
		ownershipExec(t, live, `UPDATE settings SET value = value || 'x' WHERE key='probe.live'`)
	})
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatalf("open while the log keeps changing = %v after %d attempts", err, *attempts)
	}
	defer core.Close()
	if *attempts != 1 {
		t.Fatalf("probe attempts = %d, want 1", *attempts)
	}
	// The connection opened before the probe still owns its locks and log index.
	ownershipExec(t, live, `UPDATE settings SET value = 'after' WHERE key='probe.live'`)
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM settings WHERE key='probe.live' AND value='after'`); got != 1 {
		t.Fatal("the earlier connection lost its write after the probe")
	}
	assertNoSchemaProbeDirs(t, root)
}

func TestLinkedSchemaProbeLeavesTheSourceAsItWas(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
	before := antigravityCoreFileStates(t, root)
	links := 0
	previous := schemaProbeLinkRead
	schemaProbeLinkRead = func() { links++ }
	t.Cleanup(func() { schemaProbeLinkRead = previous })
	assertSchemaAhead(t, probeCoreSchema(ctx, root, CurrentSchemaVersion, false), CurrentSchemaVersion+1)
	if links != 1 {
		t.Fatalf("linked reads = %d, want 1", links)
	}
	if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
	}
	info, err := os.Stat(filepath.Join(root, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
		t.Fatalf("main file keeps %+v links after the probe", info.Sys())
	}
	assertNoSchemaProbeDirs(t, root)
}

func TestLinkedSchemaProbeRetriesWhenTheMainFileChangesDuringTheRead(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []struct {
		name      string
		unstable  int
		wantReads int
		wantAhead bool
	}{
		{"transient", 1, 2, true},
		{"persistent", schemaProbeLockedAttempts, schemaProbeLockedAttempts, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
			replaceSchemaProbeCopied(t, func(int) {})
			reads := 0
			previous := schemaProbeLinkRead
			schemaProbeLinkRead = func() {
				reads++
				if reads <= scenario.unstable {
					touchProbeSource(t, filepath.Join(root, "agentdeck.sqlite3"), reads)
				}
			}
			t.Cleanup(func() { schemaProbeLinkRead = previous })
			err := probeCoreSchema(ctx, root, CurrentSchemaVersion, false)
			if reads != scenario.wantReads {
				t.Fatalf("linked reads = %d, want %d", reads, scenario.wantReads)
			}
			if scenario.wantAhead {
				assertSchemaAhead(t, err, CurrentSchemaVersion+1)
			} else if !errors.Is(err, errSchemaProbeSourceChanged) {
				t.Fatalf("persistent instability = %v, want %v", err, errSchemaProbeSourceChanged)
			}
			assertNoSchemaProbeDirs(t, root)
		})
	}
}

// The system shell is an optimisation. Without it, or when it answers with
// anything but one version, a private copy decides as before.
func TestLinkedSchemaProbeFallsBackToAPrivateCopy(t *testing.T) {
	ctx := context.Background()
	for _, shell := range []string{filepath.Join(t.TempDir(), "missing"), "/usr/bin/true", "/usr/bin/false"} {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
			before := antigravityCoreFileStates(t, root)
			previous := schemaProbeSQLite
			schemaProbeSQLite = shell
			t.Cleanup(func() { schemaProbeSQLite = previous })
			assertSchemaAhead(t, probeCoreSchema(ctx, root, CurrentSchemaVersion, false), CurrentSchemaVersion+1)
			if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
				t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
			}
			assertNoSchemaProbeDirs(t, root)
		})
	}
}

// A log that restarts while it is copied can leave a copy that begins with
// frames older than the main file. A restart writes a new header, so the probe
// discards the attempt even though the main file did not change.
func TestLinkedSchemaProbeRetriesWhenTheLogRestarts(t *testing.T) {
	ctx := context.Background()
	root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion)
	path := filepath.Join(root, "agentdeck.sqlite3")
	live, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	live.SetMaxOpenConns(1)
	ownershipExec(t, live, "PRAGMA wal_autocheckpoint=0")
	ownershipExec(t, live, `INSERT INTO settings(key,value) VALUES('probe.live','before')`)
	// Every frame is in the main file, so the next commit restarts the log
	// without touching the main file.
	if _, err := live.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)"); err != nil {
		t.Fatal(err)
	}
	header := func() []byte {
		data, err := os.ReadFile(path + "-wal")
		if err != nil || len(data) < schemaProbeLogHeaderBytes {
			t.Fatalf("log header: %d bytes, %v", len(data), err)
		}
		return data[:schemaProbeLogHeaderBytes]
	}
	first := header()
	var mainBefore, mainAfter os.FileInfo
	attempts := replaceSchemaProbeCopied(t, func(attempt int) {
		if attempt != 1 {
			return
		}
		mainBefore, _ = os.Stat(path)
		ownershipExec(t, live, `UPDATE settings SET value = 'restarted' WHERE key='probe.live'`)
		mainAfter, _ = os.Stat(path)
	})
	links := countLinkedSchemaProbeReads(t, nil)
	if err := probeCoreSchema(ctx, root, CurrentSchemaVersion, false); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, header()) {
		t.Fatal("the commit did not restart the log")
	}
	if mainBefore == nil || mainAfter == nil || mainBefore.Size() != mainAfter.Size() || !mainBefore.ModTime().Equal(mainAfter.ModTime()) {
		t.Fatal("the restart changed the main file, so it does not isolate the log check")
	}
	if *attempts != 2 || *links != 1 {
		t.Fatalf("attempts = %d, linked reads = %d, want 2 and 1", *attempts, *links)
	}
	assertNoSchemaProbeDirs(t, root)
}

// A rollback journal with content means the main file may be mid-transaction,
// so it is copied with the journal instead of being read in place.
func TestLinkedSchemaProbeIsNotUsedBesideARollbackJournal(t *testing.T) {
	ctx := context.Background()
	journal := func(root string) string { return filepath.Join(root, "agentdeck.sqlite3-journal") }
	t.Run("present before the probe", func(t *testing.T) {
		root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
		if err := os.WriteFile(journal(root), []byte("not a journal header"), 0o600); err != nil {
			t.Fatal(err)
		}
		links := countLinkedSchemaProbeReads(t, nil)
		assertSchemaAhead(t, probeCoreSchema(ctx, root, CurrentSchemaVersion, false), CurrentSchemaVersion+1)
		if *links != 0 {
			t.Fatalf("linked reads = %d, want 0", *links)
		}
		assertNoSchemaProbeDirs(t, root)
	})
	t.Run("appears during the read", func(t *testing.T) {
		root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
		attempts := replaceSchemaProbeCopied(t, func(int) {})
		links := countLinkedSchemaProbeReads(t, func() {
			if err := os.WriteFile(journal(root), []byte("not a journal header"), 0o600); err != nil {
				t.Fatal(err)
			}
		})
		assertSchemaAhead(t, probeCoreSchema(ctx, root, CurrentSchemaVersion, false), CurrentSchemaVersion+1)
		// The linked read is discarded and the next attempt copies the files.
		if *links != 1 || *attempts != 2 {
			t.Fatalf("linked reads = %d, attempts = %d, want 1 and 2", *links, *attempts)
		}
		assertNoSchemaProbeDirs(t, root)
	})
}

// Only the exact two-line answer is a version. Anything else the shell prints
// is not trusted, and the private copy decides.
func TestLinkedSchemaProbeRejectsUnexpectedShellOutput(t *testing.T) {
	ctx := context.Background()
	for name, output := range map[string]string{
		"extra line":   `exclusive\n0\n0\n`,
		"missing mode": `0\n`,
		"other mode":   `normal\n0\n`,
		"not a number": `exclusive\nforty\n`,
		"negative":     `exclusive\n-1\n`,
	} {
		t.Run(name, func(t *testing.T) {
			root := antigravitySchemaAheadFixture(t, "wal", CurrentSchemaVersion+1)
			shell := filepath.Join(t.TempDir(), "shell")
			if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '"+output+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			previous := schemaProbeSQLite
			schemaProbeSQLite = shell
			t.Cleanup(func() { schemaProbeSQLite = previous })
			links := countLinkedSchemaProbeReads(t, nil)
			assertSchemaAhead(t, probeCoreSchema(ctx, root, CurrentSchemaVersion, false), CurrentSchemaVersion+1)
			if *links != 1 {
				t.Fatalf("linked reads = %d, want 1", *links)
			}
			assertNoSchemaProbeDirs(t, root)
		})
	}
}

// Canceling the context while macOS cp -c is running must report the context
// error rather than leaking "signal: killed", clean up probe state and locks,
// handle special characters such as apostrophes in temporary paths, and
// preserve real non-zero exit codes even if cancellation arrives afterwards.
func TestCloneSchemaProbeFileCancellationAndFailureClassification(t *testing.T) {
	const waitLimit = 10 * time.Second
	runCloneCancel := func(t *testing.T, dir string, wrap func(context.Context) context.Context, want error) {
		t.Helper()
		readyFIFO := filepath.Join(dir, "ready.fifo")
		holdFIFO := filepath.Join(dir, "hold.fifo")
		for _, fifo := range []string{readyFIFO, holdFIFO} {
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		readyPipe, err := os.OpenFile(readyFIFO, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer readyPipe.Close()
		holdPipe, err := os.OpenFile(holdFIFO, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer holdPipe.Close()

		// Resolve FIFO paths from $0 instead of interpolating Go paths into shell
		// quotes, so directories containing apostrophes or spaces work safely.
		helper := filepath.Join(dir, "cp-hold")
		const script = "#!/bin/sh\ndir=$(dirname -- \"$0\")\nprintf 'r' > \"$dir/ready.fifo\"\nexec /bin/cat \"$dir/hold.fifo\"\n"
		if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		previous := schemaProbeCP
		schemaProbeCP = helper
		t.Cleanup(func() { schemaProbeCP = previous })

		root := antigravitySchemaAheadFixture(t, "delete", CurrentSchemaVersion)
		before := antigravityCoreFileStates(t, root)
		baseCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx := wrap(baseCtx)
		done := make(chan error, 1)
		go func() {
			core, openErr := Open(ctx, root)
			if core != nil {
				_ = core.Close()
			}
			done <- openErr
		}()

		readyCh := make(chan error, 1)
		go func() {
			var marker [1]byte
			_, rerr := readyPipe.Read(marker[:])
			readyCh <- rerr
		}()
		wakeReadyReader := func() {
			// On darwin, a blocking Read on an O_RDWR FIFO is not woken by Close;
			// writing a sentinel byte unblocks the reader goroutine cleanly.
			_, _ = readyPipe.Write([]byte{0})
			<-readyCh
		}

		select {
		case rerr := <-readyCh:
			if rerr != nil {
				cancel()
				<-done
				t.Fatalf("read clone readiness marker: %v", rerr)
			}
		case err := <-done:
			wakeReadyReader()
			t.Fatalf("Open exited before clone child readiness: %v", err)
		case <-time.After(waitLimit):
			cancel()
			wakeReadyReader()
			select {
			case err := <-done:
				t.Fatalf("timed out waiting for clone child readiness (result=%v)", err)
			case <-time.After(waitLimit):
				t.Fatal("timed out waiting for clone child readiness and shutdown")
			}
		}

		cancel()
		select {
		case err = <-done:
		case <-time.After(waitLimit):
			t.Fatal("timed out waiting for Open via cloneSchemaProbeFile after cancel")
		}
		if !errors.Is(err, want) {
			t.Fatalf("Open via cloneSchemaProbeFile = %v, want %v", err, want)
		}
		if after := antigravityCoreFileStates(t, root); !reflect.DeepEqual(before, after) {
			t.Fatalf("canceled probe changed source files: before %+v, after %+v", before, after)
		}
		assertNoSchemaProbeDirs(t, root)
		if _, err := os.Stat(filepath.Join(root, "state.lock")); !os.IsNotExist(err) {
			t.Fatalf("canceled open left state.lock behind: %v", err)
		}
	}

	cases := []struct {
		name string
		wrap func(context.Context) context.Context
		want error
	}{
		{name: "canceled", wrap: func(ctx context.Context) context.Context { return ctx }, want: context.Canceled},
		{name: "deadline_exceeded", wrap: func(ctx context.Context) context.Context { return deadlineCancelContext{ctx} }, want: context.DeadlineExceeded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runCloneCancel(t, t.TempDir(), tc.wrap, tc.want)
		})

		t.Run("late_cancel_preserves_exit_error/"+tc.name, func(t *testing.T) {
			lateCtx, cleanup := newLateCancelContext(t.Context(), tc.want)
			defer cleanup()
			dir := t.TempDir()
			err := cloneSchemaProbeFile(lateCtx, filepath.Join(dir, "missing"), filepath.Join(dir, "target"))
			if !lateCtx.canceled.Load() {
				t.Fatal("late cancellation was never observed after child exit")
			}
			assertExitStatus(t, err, 1)
		})
	}

	t.Run("apostrophe_dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "probe'dir")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		runCloneCancel(t, dir, func(ctx context.Context) context.Context { return ctx }, context.Canceled)
	})

	t.Run("non_cancel_failure_preserved", func(t *testing.T) {
		dir := t.TempDir()
		assertExitStatus(t, cloneSchemaProbeFile(t.Context(), filepath.Join(dir, "missing"), filepath.Join(dir, "target")), 1)
	})
}
