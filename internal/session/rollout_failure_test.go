package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func openRolloutIndex(t *testing.T) *store.Store {
	t.Helper()
	index, err := store.OpenSessions(context.Background(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return index
}

func promptRollout(id, prompt string) string {
	return strings.ReplaceAll(strings.ReplaceAll(sessionRolloutFixture, "fixture", id), "originalprompt", prompt)
}

func indexedPrompts(t *testing.T, db *sql.DB, prompts ...string) []string {
	t.Helper()
	var found []string
	for _, prompt := range prompts {
		if documents, err := Search(context.Background(), db, prompt); err != nil {
			t.Fatal(err)
		} else if len(documents) == 1 {
			found = append(found, prompt)
		}
	}
	return found
}

func TestRebuildKeepsUnreadableSourceAndReplacesTheRest(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	dir := filepath.Join(home, ".codex", "sessions")
	for _, id := range []string{"bad", "good", "removed", "switched"} {
		writeSessionRollout(t, filepath.Join(dir, id+".jsonl.zst"), promptRollout(id, id+"prompt"))
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "bad.jsonl")
	rows := func() [][]string {
		t.Helper()
		var tables [][]string
		for _, query := range []string{
			`SELECT * FROM session_sources WHERE source_path=`, `SELECT * FROM session_metadata WHERE source_path=`,
			`SELECT source_path,client,session_id,event_at,kind,text FROM session_documents WHERE source_path=`,
		} {
			tables = append(tables, snapshotSessionRows(t, index.DB, query+sqlQuote(kept)))
		}
		return tables
	}
	before := rows()
	if err := os.WriteFile(filepath.Join(dir, "bad.jsonl.zst"), []byte("invalid synthetic frame"), 0600); err != nil {
		t.Fatal(err)
	}
	writeSessionRollout(t, filepath.Join(dir, "good.jsonl.zst"), promptRollout("good", "replacedprompt"))
	if err := os.Remove(filepath.Join(dir, "removed.jsonl.zst")); err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	// Discovery missed a source that still exists.
	sources = slices.DeleteFunc(sources, func(src ingest.Source) bool { return filepath.Base(src.Path) == "switched.jsonl" })
	failures := ingest.NewFailureCache(nil)
	result, err := RebuildWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Failures: failures})
	if !ingest.IsSourceReadError(err) || ingest.NeedsRetry(err) || result.Sources != 1 || result.Documents != 1 {
		t.Fatalf("rebuild=%+v err=%v", result, err)
	}
	if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Category != "codex_active" || issues[0].Reason != "rollout_invalid" {
		t.Fatalf("issues=%+v", issues)
	}
	if entry := failures.Snapshot(sources)[filepath.Join(dir, "bad.jsonl")]; entry.Issue.Reason != "rollout_invalid" {
		t.Fatalf("rebuild did not remember the failure: %+v", entry)
	}
	if got := indexedPrompts(t, index.DB, "badprompt", "goodprompt", "replacedprompt", "removedprompt", "switchedprompt"); !slices.Equal(got, []string{"badprompt", "replacedprompt", "switchedprompt"}) {
		t.Fatalf("indexed after rebuild: %v", got)
	}
	if after := rows(); len(after[2]) != 1 || !reflect.DeepEqual(after, before) {
		t.Fatalf("rows of the unreadable source changed:\n%v\n%v", before, after)
	}
	// The memory never stands in for an explicit rebuild.
	writeSessionRollout(t, kept+".zst", promptRollout("bad", "repairedprompt"))
	if _, err := RebuildWithOptions(ctx, index.DB, home, ScanOptions{Failures: failures}); err != nil {
		t.Fatal(err)
	}
	if got := indexedPrompts(t, index.DB, "badprompt", "repairedprompt"); !slices.Equal(got, []string{"repairedprompt"}) {
		t.Fatalf("indexed after repair: %v", got)
	}
}

func TestRebuildReadsRememberedGenerationAgain(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "source.jsonl.zst")
	writeSessionRollout(t, path, promptRollout("s", "recovered"))
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	// A verdict another build reached for exactly this generation.
	failures := ingest.NewFailureCache(nil)
	failures.Remember(sources[0], &ingest.SourceReadError{Path: sources[0].Path, Reason: "rollout_invalid", Remembered: true}, home, false)
	if _, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Failures: failures}); !ingest.IsSourceReadError(err) {
		t.Fatalf("scan ignored the remembered generation: %v", err)
	}
	if _, err := RebuildWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Failures: failures}); err != nil {
		t.Fatal(err)
	}
	if len(failures.Snapshot(sources)) != 0 || len(indexedPrompts(t, index.DB, "recovered")) != 1 {
		t.Fatal("rebuild did not replace the remembered verdict")
	}
}

// A rebuild that could not open an unchanged source leaves it to the next scan,
// which reads it in full instead of reusing the checkpoint.
func TestScanReadsUnchangedSourceRebuildCouldNotOpen(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root opens everything")
	}
	ctx := context.Background()
	for _, name := range []string{"s.jsonl", "s.jsonl.zst"} {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t", name, shared), func(t *testing.T) {
				home := t.TempDir()
				index := openRolloutIndex(t)
				dir := filepath.Join(home, ".codex", "sessions")
				path := filepath.Join(dir, name)
				writeSessionRollout(t, path, promptRollout("s", "recovered"))
				if name == "s.jsonl" {
					if err := os.WriteFile(path, []byte(promptRollout("s", "recovered")), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := Scan(ctx, index.DB, home); err != nil {
					t.Fatal(err)
				}
				sources, err := ingest.Discover(home)
				if err != nil {
					t.Fatal(err)
				}
				// The directory's permission leaves the file's own generation alone.
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
				failures := ingest.NewFailureCache(nil)
				for range 2 {
					if _, err := RebuildWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Failures: failures}); !ingest.NeedsRetry(err) {
						t.Fatalf("rebuild err=%v", err)
					}
				}
				if err := os.Chmod(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if len(indexedPrompts(t, index.DB, "recovered")) != 1 || len(failures.Snapshot(sources)) != 1 {
					t.Fatal("rebuild lost the unreadable source")
				}
				for _, sourcesRead := range []int{1, 0} {
					options := ScanOptions{PreparedSources: sources, Failures: failures}
					if shared {
						coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
						defer coordinator.Close()
						if err := PlanForCoordinator(ctx, index.DB, home, sources, coordinator); err != nil {
							t.Fatal(err)
						}
						for _, src := range sources {
							coordinator.Skip(src.Path, ingest.ConsumerUsage)
						}
						if err := coordinator.Seal(ingest.ConsumerUsage); err != nil {
							t.Fatal(err)
						}
						coordinator.Start(ctx)
						options.Coordinator = coordinator
					}
					result, err := ScanWithOptions(ctx, index.DB, home, options)
					if err != nil || result.Sources != sourcesRead || len(failures.Snapshot(sources)) != 0 {
						t.Fatalf("scan=%+v want sources %d err=%v failures=%v", result, sourcesRead, err, failures.Snapshot(sources))
					}
				}
				if len(indexedPrompts(t, index.DB, "recovered")) != 1 {
					t.Fatal("recovered source left the index")
				}
			})
		}
	}
}

func TestScanRechecksSourceMissedByDiscovery(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "missed.jsonl")
	writeSessionRollout(t, path+".zst", promptRollout("s", "kept"))
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	present := func(want int, sources []ingest.Source, finalize bool) {
		t.Helper()
		var err error
		if finalize {
			err = FinalizeInventory(ctx, index.DB, home, sources)
		} else {
			_, err = ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources})
		}
		if err != nil && !ingest.IsSourceReadError(err) {
			t.Fatal(err)
		}
		if got := len(indexedPrompts(t, index.DB, "kept")); got != want {
			t.Fatalf("documents=%d want=%d sources=%v finalize=%t", got, want, sources, finalize)
		}
	}
	unlisted := []ingest.Source{{Client: "codex", Path: filepath.Dir(path), Identity: "unreadable", ReadError: errors.New("synthetic enumeration failure")}}
	for _, finalize := range []bool{false, true} {
		present(1, []ingest.Source{}, finalize)
	}
	if err := os.Remove(path + ".zst"); err != nil {
		t.Fatal(err)
	}
	for _, finalize := range []bool{false, true} {
		present(1, unlisted, finalize)
	}
	present(0, []ingest.Source{}, false)
}

// The old path still has its other representation, so its text did not move.
func TestMovedSourceNeedsBothOldNamesAbsent(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	dir := filepath.Join(home, ".codex", "sessions")
	old, moved := filepath.Join(dir, "old.jsonl"), filepath.Join(dir, "moved.jsonl")
	writeSessionRollout(t, old+".zst", promptRollout("s", "text"))
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old+".zst", moved+".zst"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(moved + ".zst")
	if err != nil {
		t.Fatal(err)
	}
	identity := ingest.ObserveSource("codex", moved+".zst", 0, info).Identity
	if err := os.WriteFile(old, []byte(promptRollout("s", "text")), 0600); err != nil {
		t.Fatal(err)
	}
	if state, found, err := loadMovedSource(ctx, index.DB, home, "codex", moved, identity, nil); err != nil || found {
		t.Fatalf("took the text of an existing source: %+v err=%v", state, err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if state, found, err := loadMovedSource(ctx, index.DB, home, "codex", moved, identity, nil); err != nil || !found || state.path != old {
		t.Fatalf("moved source not found: %+v %t err=%v", state, found, err)
	}
}

func TestCrossClientInodeReuseRetainsUnlistedSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can enumerate the unlisted fixture directory")
	}
	type transcript struct{ client, root, prompt, body string }
	codex := transcript{"codex", ".codex/sessions", "codexprompt", promptRollout("codex", "codexprompt")}
	claude := transcript{"claude", ".claude/projects", "claudeprompt",
		`{"type":"user","timestamp":"2026-10-01T00:00:00Z","sessionId":"claude","message":{"role":"user","content":"claudeprompt"}}` + "\n"}
	for _, pair := range [][2]transcript{{codex, claude}, {claude, codex}} {
		old, next := pair[0], pair[1]
		t.Run(old.client+"_to_"+next.client, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			index := openRolloutIndex(t)
			directory := filepath.Join(home, old.root, "unlisted.jsonl.zst")
			oldPath := filepath.Join(directory, "known.jsonl")
			nextPath := filepath.Join(home, next.root, "new.jsonl")
			for _, parent := range []string{directory, filepath.Dir(nextPath)} {
				if err := os.MkdirAll(parent, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(oldPath, []byte(old.body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Scan(ctx, index.DB, home); err != nil {
				t.Fatal(err)
			}
			assertDocument := func(path string, src transcript) {
				t.Helper()
				var count int
				if err := index.DB.QueryRowContext(ctx, `SELECT count(*) FROM session_documents WHERE source_path=? AND client=? AND text=?`, path, src.client, src.prompt).Scan(&count); err != nil || count != 1 {
					t.Fatalf("%s documents at %s = %d, %v; want 1", src.client, filepath.Base(path), count, err)
				}
			}
			assertDocument(oldPath, old)
			before, found, err := loadSource(ctx, index.DB, oldPath)
			if err != nil || !found {
				t.Fatalf("seed checkpoint: found=%t, err=%v", found, err)
			}
			// Rewrite the same inode under the other client's root to model
			// reuse independently of the filesystem allocator.
			if err := os.Link(oldPath, nextPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(oldPath); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
			if err := os.Chmod(directory, 0100); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(nextPath, []byte(next.body), 0600); err != nil {
				t.Fatal(err)
			}
			_, err = Scan(ctx, index.DB, home)
			if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != "source_permission_denied" {
				t.Fatalf("scan issues = %+v, err=%v; want one unlisted directory", issues, err)
			}
			assertDocument(oldPath, old)
			assertDocument(nextPath, next)
			if after, found, err := loadSource(ctx, index.DB, oldPath); err != nil || !found || !reflect.DeepEqual(after, before) {
				t.Fatalf("unlisted checkpoint changed: found=%t, err=%v", found, err)
			}
		})
	}
}

func TestCompressedPartialTailIsNotStored(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "s.jsonl")
	const unfinished = `{"type":"visible_assistant_final","payload":{"text":"unfinished`
	full := promptRollout("s", "first")
	stored := func() (tail, cursor int) {
		t.Helper()
		if err := index.DB.QueryRow(`SELECT length(partial_line),cursor FROM session_sources`).Scan(&tail, &cursor); err != nil {
			t.Fatal(err)
		}
		return tail, cursor
	}
	for _, compressed := range []bool{false, true, false, true} {
		_ = os.Remove(path)
		_ = os.Remove(path + ".zst")
		if compressed {
			writeSessionRollout(t, path+".zst", full+unfinished)
		} else if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		} else if err := os.WriteFile(path, []byte(full+unfinished), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		wantTail, wantCursor := len(unfinished), len(full+unfinished)
		if compressed {
			wantTail, wantCursor = 0, len(full)
		}
		if tail, cursor := stored(); tail != wantTail || cursor != wantCursor {
			t.Fatalf("compressed=%t tail=%d cursor=%d", compressed, tail, cursor)
		}
		if got := len(indexedPrompts(t, index.DB, "first")); got != 1 {
			t.Fatalf("compressed=%t documents=%d", compressed, got)
		}
	}
	// Restored and finished, the tail record is read once.
	if err := os.Remove(path + ".zst"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(full+unfinished+"answer\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	if got := indexedPrompts(t, index.DB, "first", "unfinishedanswer"); len(got) != 2 {
		t.Fatalf("documents=%v", got)
	}
}

// A .zst beside a Claude transcript is no representation of it, and a path
// below a file does not exist.
func TestRemovedSourceIgnoresForeignSiblingAndParentFile(t *testing.T) {
	ctx := context.Background()
	for _, rebuild := range []bool{false, true} {
		home := t.TempDir()
		index := openRolloutIndex(t)
		claude := filepath.Join(home, ".claude", "projects", "p", "gone.jsonl")
		codex := filepath.Join(home, ".codex", "sessions", "day", "gone.jsonl")
		writeSessionRollout(t, codex+".zst", promptRollout("codex", "codexprompt"))
		if err := os.MkdirAll(filepath.Dir(claude), 0700); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{claude, filepath.Join(filepath.Dir(claude), "empty.jsonl")} {
			body := `{"type":"user","timestamp":"2026-10-01T00:00:00Z","sessionId":"claude","message":{"role":"user","content":"claudeprompt"}}` + "\n"
			if path != claude {
				body = `{"type":"custom-title","customTitle":"Fixture"}` + "\n" // Registered without metadata that names its client.
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Scan(ctx, index.DB, home); err != nil || len(indexedPrompts(t, index.DB, "claudeprompt", "codexprompt")) != 2 {
			t.Fatalf("seed err=%v", err)
		}
		for _, path := range []string{claude, filepath.Join(filepath.Dir(claude), "empty.jsonl")} {
			if err := os.Rename(path, path+".zst"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.RemoveAll(filepath.Dir(codex)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Dir(codex), nil, 0600); err != nil {
			t.Fatal(err)
		}
		run := Scan
		if rebuild {
			run = Rebuild
		}
		if _, err := run(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		var sources int
		if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources`).Scan(&sources); err != nil || sources != 0 {
			t.Fatalf("rebuild=%t kept %d removed sources err=%v", rebuild, sources, err)
		}
	}
}

func TestMovedClaudeSourceIgnoresForeignSibling(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index := openRolloutIndex(t)
	old := filepath.Join(home, ".claude", "projects", "p", "old.jsonl")
	moved := filepath.Join(filepath.Dir(old), "moved.jsonl")
	if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(`{"type":"custom-title","customTitle":"Fixture"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old+".zst", nil, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(moved)
	if err != nil {
		t.Fatal(err)
	}
	if state, found, err := loadMovedSource(ctx, index.DB, home, "claude", moved, ingest.FileIdentity(info), nil); err != nil || !found || state.path != old {
		t.Fatalf("moved source not found: %+v %t err=%v", state, found, err)
	}
}

func TestSessionScanFollowsSourceRootLink(t *testing.T) {
	ctx := context.Background()
	for _, root := range []string{".codex/sessions", ".codex/archived_sessions", ".claude/projects"} {
		home := t.TempDir()
		index := openRolloutIndex(t)
		target := filepath.Join(t.TempDir(), "real")
		name := "a.jsonl.zst"
		if root == ".claude/projects" {
			name = "a.jsonl"
			body := `{"type":"user","timestamp":"2026-10-01T00:00:00Z","sessionId":"claude","message":{"role":"user","content":"linkedprompt"}}` + "\n"
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		} else {
			writeSessionRollout(t, filepath.Join(target, name), promptRollout("linked", "linkedprompt"))
		}
		link := filepath.Join(home, root)
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		indexed := func(want int) {
			t.Helper()
			if got := indexedPrompts(t, index.DB, "linkedprompt"); len(got) != want {
				t.Fatalf("%s indexed=%v want=%d", root, got, want)
			}
		}
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		indexed(1)
		if err := os.Rename(target, target+".away"); err != nil {
			t.Fatal(err)
		}
		for _, run := range []func(context.Context, *sql.DB, string) (ScanResult, error){Scan, Rebuild} {
			if _, err := run(ctx, index.DB, home); !ingest.NeedsRetry(err) {
				t.Fatalf("%s err=%v", root, err)
			}
			indexed(1)
		}
		if err := os.Rename(target+".away", target); err != nil {
			t.Fatal(err)
		}
		if _, err := Rebuild(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		indexed(1)
		if err := os.Remove(filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		indexed(0)
	}
}
