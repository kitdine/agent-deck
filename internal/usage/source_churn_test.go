package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// churnSource is one client's fixture for source churn between the reduction
// and the publication of a coordinated scan.
type churnSource struct {
	client string
	// path is the source file of index i.
	path func(home string, i int) string
	// lines is the content of index i with the given number of usage events.
	lines func(i, events int) []string
}

var churnSources = []churnSource{{
	client: "claude",
	path: func(home string, i int) string {
		return filepath.Join(home, ".claude", "projects", "p", fmt.Sprintf("%02d.jsonl", i))
	},
	lines: func(i, events int) []string {
		var lines []string
		for n := range events {
			at := churnTime(n)
			lines = append(lines, claudeUser(fmt.Sprintf("s%d", i), at, "hello"),
				claudeAssistant(fmt.Sprintf("s%d", i), fmt.Sprintf("m%d-%d", i, n), at, ""))
		}
		return lines
	},
}, {
	client: "codex",
	path: func(home string, i int) string {
		return filepath.Join(home, ".codex", "sessions", "2026", "10", "28", fmt.Sprintf("rollout-%02d.jsonl", i))
	},
	lines: func(i, events int) []string {
		lines := []string{
			fmt.Sprintf(`{"timestamp":"2026-10-28T00:00:00Z","type":"session_meta","payload":{"id":"s%d"}}`, i),
			`{"timestamp":"2026-10-28T00:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}`,
		}
		for n := range events {
			lines = append(lines, codexTokens(churnTime(n)))
		}
		return lines
	},
}}

// A source that changes after it was reduced from the shared stream and before
// it is published is one failed source: the other sources of the round stay
// committed, the scan reports a source read error rather than failing as a
// whole, and the next scan converges. The churn is what a client does to its
// own files: an atomic same-directory replacement, a move out of the scanned
// tree, and the compression of a Codex rollout into its .jsonl.zst sibling.
func TestSharedStreamSourceChurnBeforePublishFailsOnlyThatSource(t *testing.T) {
	type churn struct {
		name string
		// apply changes the target and reports the events a scan after the
		// churn holds for it.
		apply func(t *testing.T, src churnSource, home, path string) int
		codex bool // only a Codex rollout can be compressed in place
	}
	for _, c := range []churn{
		{name: "replace", apply: func(t *testing.T, src churnSource, home, path string) int {
			temp := filepath.Join(filepath.Dir(path), ".replacement.part")
			writeSource(t, temp, src.lines(1, 2)...)
			if err := os.Rename(temp, path); err != nil {
				t.Fatal(err)
			}
			return 2
		}},
		{name: "move", apply: func(t *testing.T, src churnSource, home, path string) int {
			parked := filepath.Join(home, "parked", filepath.Base(path))
			if err := os.MkdirAll(filepath.Dir(parked), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, parked); err != nil {
				t.Fatal(err)
			}
			return 0
		}},
		{name: "compress", codex: true, apply: func(t *testing.T, src churnSource, home, path string) int {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path+".zst", rolloutEncoder(t).EncodeAll(raw, nil), 0o600); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
			return 1
		}},
	} {
		for _, src := range churnSources {
			if c.codex && src.client != "codex" {
				continue
			}
			t.Run(c.name+"/"+src.client, func(t *testing.T) {
				ctx := context.Background()
				root := t.TempDir()
				home := filepath.Join(root, "home")
				const sources, target = 4, 1
				for i := range sources {
					writeSource(t, src.path(home, i), src.lines(i, 1)...)
				}
				database, err := store.Open(ctx, filepath.Join(root, "state"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { database.Close() })
				targetPath := src.path(home, target)
				var wanted int
				err = churnRound(t, ctx, database, home, nil, targetPath, func() {
					wanted = c.apply(t, src, home, targetPath)
				})
				requireSourceFailure(t, err, home, targetPath, "source_unreadable", true)
				if got := countUsageEvents(t, database); got != sources-1 {
					t.Fatalf("events after the churned round = %d, want %d from the unchanged sources", got, sources-1)
				}

				if err = churnRound(t, ctx, database, home, nil, "", nil); err != nil {
					t.Fatalf("scan after the churn = %v, want convergence", err)
				}
				if got := countUsageEvents(t, database); got != sources-1+wanted {
					t.Fatalf("events after convergence = %d, want %d", got, sources-1+wanted)
				}
			})
		}
	}
}

func countUsageEvents(t *testing.T, database *store.Store) int {
	t.Helper()
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM usage_events`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// churnProgress runs update for every progress report of a scan.
type churnProgress struct{ update func(ScanProgress) }

func (churnProgress) Start()                       {}
func (p churnProgress) Update(update ScanProgress) { p.update(update) }
func (churnProgress) Stop()                        {}

// requireSourceFailure asserts that err is the failure of the one source at
// path, with the reason a user sees for it, and that the wrapped cause is still
// the source change when changed is set.
func requireSourceFailure(t *testing.T, err error, home, path, reason string, changed bool) {
	t.Helper()
	failures := ingest.SourceFailures(err)
	if err == nil || !ingest.IsSourceReadError(err) || len(failures) != 1 || failures[0].Path != path {
		t.Fatalf("scan error = %v, want the single source failure of %s", err, path)
	}
	if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != reason {
		t.Fatalf("source issues = %+v, want one with reason %s", issues, reason)
	}
	if errors.Is(err, errUsageSourceChanged) != changed {
		t.Fatalf("errors.Is(%v, errUsageSourceChanged) = %v, want %v", err, !changed, changed)
	}
}

// churnRound stages the second source after reduction until the first source
// commits. Churn then runs on the test goroutine before publication resumes.
// A round without a target runs unhindered.
func churnRound(t *testing.T, ctx context.Context, database *store.Store, home string, stat func(string) (os.FileInfo, error), target string, before func()) error {
	t.Helper()
	service := New(database, home)
	service.MachineIdentity = func(context.Context) (string, error) { return "machine-a", nil }
	service.ReduceWorkers = 4
	service.Stat = stat
	discovered, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := ingest.NewCoordinator(discovered, ingest.Options{Workers: 1})
	t.Cleanup(coordinator.Close)
	coordinator.ConsumerDone(ingest.ConsumerSession)
	service.Coordinator = coordinator
	if before == nil {
		_, err = service.Scan(ctx)
		return err
	}
	if len(discovered) < 2 || discovered[1].Path != target {
		return fmt.Errorf("churn fixture requires the target to follow the first source")
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	reduced, release := make(chan struct{}), make(chan struct{})
	service.afterSourceReduced = func(path string) {
		if path != target {
			return
		}
		close(reduced)
		// Withhold the result from the writer's nextReady check.
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	service.Progress = churnProgress{update: func(progress ScanProgress) {
		if progress.Processed != 1 || progress.Skipped != 0 {
			return
		}
		select {
		case <-reduced:
			before()
			close(release)
		case <-ctx.Done():
		}
	}}
	_, err = service.Scan(ctx)
	if ctx.Err() != nil {
		return errors.Join(err, fmt.Errorf("churn fixture waiting for the first commit and target reduction: %w", ctx.Err()))
	}
	return err
}

func TestChurnRoundHandshakeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sources int
	}{
		{"single source", 1},
		{"first source unreadable", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			src := churnSources[0]
			for i := range tc.sources {
				writeSource(t, src.path(home, i), src.lines(i, 1)...)
			}
			db, err := store.Open(t.Context(), filepath.Join(root, "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if tc.sources == 1 {
				if err := churnRound(t, t.Context(), db, home, nil, "", nil); err != nil {
					t.Fatalf("single source without churn: %v", err)
				}
				if err := churnRound(t, t.Context(), db, home, nil, src.path(home, 0), func() {
					t.Error("churn requires a predecessor")
				}); err == nil {
					t.Fatal("accepted a churn target without a predecessor")
				}
				return
			}

			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			stat := func(path string) (os.FileInfo, error) {
				if path == src.path(home, 0) {
					return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrPermission}
				}
				return os.Stat(path)
			}
			err = churnRound(t, ctx, db, home, stat, src.path(home, 1), func() {
				t.Error("churn ran without a committed predecessor")
			})
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("missing commit should stop at the context deadline: %v", err)
			}
		})
	}
}

// The head of an appended Codex rollout whose checkpoint has no thread identity
// is proven again at publication. Rewriting that head in place leaves the
// captured append intact, so only the head proof notices; it fails the source
// alone.
func TestSharedStreamHeadChurnBeforePublishFailsOnlyThatSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	src := churnSources[1]
	const sources, target = 4, 1
	for i := range sources {
		writeSource(t, src.path(home, i), src.lines(i, 1)...)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err = churnRound(t, ctx, database, home, nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.ExecContext(ctx, `UPDATE usage_source_files SET thread_id=NULL`); err != nil {
		t.Fatal(err)
	}
	for i := range sources {
		writeSource(t, src.path(home, i), src.lines(i, 2)...)
	}
	targetPath := src.path(home, target)
	err = churnRound(t, ctx, database, home, nil, targetPath, func() {
		file, openErr := os.OpenFile(targetPath, os.O_WRONLY, 0)
		if openErr != nil {
			t.Error(openErr)
			return
		}
		defer file.Close()
		if _, openErr = file.WriteAt([]byte("{"), 0); openErr != nil {
			t.Error(openErr)
		}
	})
	requireSourceFailure(t, err, home, targetPath, "source_unreadable", true)
	if got := countUsageEvents(t, database); got != 2*(sources-1)+1 {
		t.Fatalf("events after the churned round = %d, want the unchanged sources' %d and the target's committed 1", got, 2*(sources-1)+1)
	}
}

// A first import larger than one transaction publishes in blocks, and every
// block proves the source again. A source that is gone by then fails alone.
func TestSharedStreamPrefixBlockChurnFailsOnlyThatSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	src := churnSources[0]
	const sources, target = 4, 1
	for i := range sources {
		events := 1
		if i == target {
			events = writeTxRows + 88
		}
		writeSource(t, src.path(home, i), src.lines(i, events)...)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	targetPath := src.path(home, target)
	var gone atomic.Bool
	stat := func(path string) (os.FileInfo, error) {
		if path == targetPath && gone.Load() {
			return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrNotExist}
		}
		return os.Stat(path)
	}
	err = churnRound(t, ctx, database, home, stat, targetPath, func() { gone.Store(true) })
	requireSourceFailure(t, err, home, targetPath, "source_disappeared", false)
	if got := countUsageEvents(t, database); got != sources-1 {
		t.Fatalf("events after the churned round = %d, want %d from the unchanged sources", got, sources-1)
	}
	gone.Store(false)
	if err = churnRound(t, ctx, database, home, stat, "", nil); err != nil {
		t.Fatalf("scan after the churn = %v, want convergence", err)
	}
	if got := countUsageEvents(t, database); got != sources-1+writeTxRows+88 {
		t.Fatalf("events after convergence = %d, want %d", got, sources-1+writeTxRows+88)
	}
}

// churnTime is the timestamp of the n-th record of a fixture source.
func churnTime(n int) string {
	return time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Second).Format(time.RFC3339)
}
