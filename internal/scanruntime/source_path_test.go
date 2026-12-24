package scanruntime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// sourcePathChanges is what can happen to a source's name or to a directory
// above it. Only a proven removal may end the source: everything else keeps its
// text and its checkpoint, and is reported unless the scan never looks there.
func sourcePathChanges(home, away string, compressed []byte) map[string]struct {
	apply, undo    func(path string) error
	kept, reported bool
} {
	type change = struct {
		apply, undo    func(path string) error
		kept, reported bool
	}
	self := func(path string) string { return path }
	client := func(path string) string {
		rel, _ := filepath.Rel(home, path)
		for filepath.Dir(rel) != "." {
			rel = filepath.Dir(rel)
		}
		return filepath.Join(home, rel)
	}
	root := func(path string) string {
		rel, _ := filepath.Rel(client(path), path)
		for filepath.Dir(rel) != "." {
			rel = filepath.Dir(rel)
		}
		return filepath.Join(client(path), rel)
	}
	changes := map[string]change{}
	for level, at := range map[string]func(string) string{"file": self, "directory": filepath.Dir, "root": root, "client": client} {
		file := level == "file"
		replace := func(put func(name string) error) (apply, undo func(string) error) {
			return func(path string) error {
					if err := os.Rename(at(path), filepath.Join(away, "kept")); err != nil {
						return err
					}
					return put(at(path))
				}, func(path string) error {
					for _, name := range []string{at(path) + ".zst", at(path)} {
						if err := os.RemoveAll(name); err != nil {
							return err
						}
					}
					return os.Rename(filepath.Join(away, "kept"), at(path))
				}
		}
		add := func(name string, kept, reported bool, put func(string) error) {
			apply, undo := replace(put)
			changes[level+" "+name] = change{apply, undo, kept, reported}
		}
		add("removed", false, false, func(string) error { return nil })
		add("is a link to nothing", true, true, func(name string) error { return os.Symlink(filepath.Join(away, "none"), name) })
		add("is a link below a file", true, true, func(name string) error {
			return os.Symlink(filepath.Join(away, "plain", "none"), name)
		})
		add("is a looping link", true, true, func(name string) error { return os.Symlink(name, name) })
		add("is a link to where it went", true, false, func(name string) error { return os.Symlink(filepath.Join(away, "kept"), name) })
		add("is a link to an empty directory", file, file, func(name string) error { return os.Symlink(filepath.Join(away, "empty"), name) })
		for kind, put := range map[string]func(string) error{
			"a directory":       func(name string) error { return os.MkdirAll(filepath.Join(name, "inner"), 0700) },
			"an unlisted one":   func(name string) error { return os.Mkdir(name, 0300) },
			"a pipe":            func(name string) error { return syscall.Mkfifo(name, 0600) },
			"a link to nothing": func(name string) error { return os.Symlink(filepath.Join(away, "none"), name) },
			"a looping link":    func(name string) error { return os.Symlink(name, name) },
			"a directory link":  func(name string) error { return os.Symlink(away, name) },
		} {
			if !file || compressed == nil {
				break
			}
			add("is compressed beside "+kind, true, kind == "an unlisted one", func(name string) error {
				if err := put(name); err != nil {
					return err
				}
				return os.WriteFile(name+".zst", compressed, 0600)
			})
		}
		if file {
			add("is a pipe", true, true, func(name string) error { return syscall.Mkfifo(name, 0600) })
			add("is a directory", false, false, func(name string) error { return os.Mkdir(name, 0700) })
		} else {
			add("is a file", false, false, func(name string) error { return os.WriteFile(name, nil, 0600) })
		}
		modes := []os.FileMode{0}
		if !file {
			modes = []os.FileMode{0, 0300, 0400}
		}
		for _, mode := range modes {
			changes[fmt.Sprintf("%s has mode %03o", level, mode)] = change{
				func(path string) error { return os.Chmod(at(path), mode) },
				func(path string) error {
					return os.Chmod(at(path), map[bool]os.FileMode{true: 0600, false: 0700}[file])
				},
				true, mode != 0300 || level != "client",
			}
		}
	}
	return changes
}

func TestSourcePathChangesAgreeAcrossScans(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	codex := []byte(`{"type":"session_meta","payload":{"id":"own"}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}
{"type":"visible_user_prompt","session_id":"own","timestamp":"2026-10-01T00:00:01Z","payload":{"text":"needle"}}
{"type":"event_msg","timestamp":"2026-10-01T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}
`)
	claude := []byte(`{"type":"user","uuid":"u","sessionId":"own","timestamp":"2026-10-01T00:00:00Z","cwd":"/work","message":{"role":"user","content":"needle"}}
{"type":"assistant","uuid":"a","timestamp":"2026-10-01T00:00:01Z","sessionId":"own","requestId":"r","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":17,"output_tokens":1}}}
`)
	for form, row := range map[string]struct {
		path    string
		content []byte
		// compressed is the other representation of a plain Codex source.
		compressed []byte
		// rounds take longer, so they see only some of the changes.
		rounds []string
	}{
		"codex plain":      {".codex/sessions/day/custom.jsonl", codex, encoder.EncodeAll(codex, nil), []string{"round"}},
		"codex compressed": {".codex/archived_sessions/day/custom.jsonl.zst", encoder.EncodeAll(codex, nil), nil, []string{"serving"}},
		"claude":           {".claude/projects/day/custom.jsonl", claude, nil, []string{"round", "serving"}},
	} {
		for _, mode := range append(row.rounds, "scan", "rebuild") {
			t.Run(form+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				home, away := t.TempDir(), t.TempDir()
				root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(home, row.path)
				for _, dir := range []string{filepath.Dir(path), filepath.Join(away, "empty")} {
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
				}
				for file, content := range map[string][]byte{path: row.content, filepath.Join(away, "plain"): nil} {
					if err := os.WriteFile(file, content, 0600); err != nil {
						t.Fatal(err)
					}
				}
				core, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				index, err := store.OpenSessions(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer index.Close()
				now := time.Now()
				observe := func() (usageIssues, sessionIssues int) {
					t.Helper()
					service := usage.New(core, home)
					prepared := func() []ingest.Source {
						sources, err := service.Sources(ctx)
						if err != nil {
							t.Fatal(err)
						}
						return sources
					}
					switch mode {
					case "scan":
						_, usageErr := service.Scan(ctx)
						_, sessionErr := session.ScanWithOptions(ctx, index.DB, home, session.ScanOptions{PreparedSources: prepared()})
						return len(ingest.SourceFailures(usageErr)), len(ingest.SourceFailures(sessionErr))
					case "rebuild":
						_, warnings, err := service.Rebuild(ctx)
						if err != nil {
							t.Fatal(err)
						}
						_, sessionErr := session.RebuildWithOptions(ctx, index.DB, home, session.ScanOptions{PreparedSources: prepared()})
						return len(warnings), len(ingest.SourceFailures(sessionErr))
					}
					// Each round finds an older publication, so serving batches.
					now = now.AddDate(0, 0, 1)
					r := newRound(home)
					r.serving = mode == "serving"
					r.cacheNow = func() time.Time { return now }
					r.execute(ctx, root, false)
					result, err := r.wait(ctx, ScopeBoth)
					if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
						t.Fatalf("round=%+v err=%v", result, err)
					}
					return len(result.Usage.Issues), len(result.Session.Issues)
				}
				state := func() string {
					t.Helper()
					var active, events, documents int
					if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_source_files WHERE changed_at>=0),(SELECT count(*) FROM usage_events)`).Scan(&active, &events); err != nil {
						t.Fatal(err)
					}
					if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources WHERE source_path IN (SELECT source_path FROM session_documents WHERE text='needle')`).Scan(&documents); err != nil {
						t.Fatal(err)
					}
					return fmt.Sprintf("active=%d events=%d documents=%d", active, events, documents)
				}
				const present = "active=1 events=1 documents=1"
				observe()
				if got := state(); got != present {
					t.Fatalf("seed %s", got)
				}
				for name, change := range sourcePathChanges(home, away, row.compressed) {
					if slices.Contains(row.rounds, mode) && !slices.Contains([]string{"file removed", "file is a link to nothing", "directory is a link to nothing"}, name) {
						continue
					}
					if err := change.apply(path); err != nil {
						t.Fatal(name, err)
					}
					want := "active=0 events=1 documents=0"
					if change.kept {
						want = present
					}
					// A rebuild and a round decide once; a scan also repeats.
					for range map[bool]int{true: 2, false: 1}[mode == "scan"] {
						usageIssues, sessionIssues := observe()
						if (usageIssues != 0) != change.reported || (sessionIssues != 0) != change.reported {
							t.Errorf("%s: issues usage=%d session=%d, want reported=%t", name, usageIssues, sessionIssues, change.reported)
						}
						// Health shows what the scan recorded.
						recorded, err := core.SourceIssues(ctx)
						if err != nil || (len(recorded) != 0) != change.reported {
							t.Errorf("%s: recorded=%+v err=%v", name, recorded, err)
						}
						if got := state(); got != want {
							t.Errorf("%s: %s, want %s", name, got, want)
						}
					}
					if err := change.undo(path); err != nil {
						t.Fatal(name, err)
					}
					if usageIssues, sessionIssues := observe(); usageIssues+sessionIssues != 0 || state() != present {
						t.Errorf("%s: restored %s with issues usage=%d session=%d", name, state(), usageIssues, sessionIssues)
					}
				}
			})
		}
	}
}

// Every kind of round upgrades only the older sources and commits their
// usage coverage without indexing the sessions again. An older Codex source
// is reclassified, while v7/v8 Claude only backfills facts on its stored row.
func TestRoundsBackfillRequestFactsOnce(t *testing.T) {
	latest := [2]int{ingest.ClientRevision("claude", ingest.DomainUsage).Current, usage.ParserVersion}
	for name, versions := range map[string][2]int{"both": {7, 8}, "codex": {latest[0], 8}, "claude": {8, latest[1]}} {
		for _, mode := range []string{"scan", "round", "serving"} {
			t.Run(name+" "+mode, func(t *testing.T) {
				ctx := context.Background()
				home := t.TempDir()
				root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now()
				codex := writeServingSource(t, home, "codex", now, 19)
				claude := filepath.Join(home, ".claude", "projects", "p", "claude.jsonl")
				if err := os.MkdirAll(filepath.Dir(claude), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(claude, []byte(`{"type":"assistant","timestamp":"2026-10-01T00:00:01Z","sessionId":"own","requestId":"r","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":17,"output_tokens":1}}}`+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				core, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				batched := false
				observe := func(serving bool) (changes map[string]int, documents int) {
					t.Helper()
					if mode == "scan" {
						if changes, err = usage.New(core, home).Scan(ctx); err != nil {
							t.Fatal(err)
						}
						return changes, 0
					}
					now = now.AddDate(0, 0, 1)
					r := newRound(home)
					r.serving = serving
					r.cacheNow = func() time.Time { return now }
					r.beforeServingBatch = func(int) { batched = true }
					r.execute(ctx, root, false)
					if result, err := r.wait(ctx, ScopeBoth); err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
						t.Fatalf("round=%+v err=%v", result, err)
					} else {
						return result.Usage.Changes, result.Session.Scan.Documents
					}
					return nil, 0
				}
				observe(mode == "serving")
				var codexKey, claudeKey string
				if err := core.DB.QueryRow(`SELECT event_key FROM usage_events WHERE source_path=?`, codex).Scan(&codexKey); err != nil {
					t.Fatal(err)
				}
				if err := core.DB.QueryRow(`SELECT event_key FROM usage_events WHERE source_path=?`, claude).Scan(&claudeKey); err != nil {
					t.Fatal(err)
				}
				for i, path := range []string{claude, codex} {
					version := versions[i]
					if _, err := core.Exec(ctx, `DELETE FROM usage_request_facts WHERE ?<>? AND event_key IN (SELECT event_key FROM usage_events WHERE source_path=?)`, version, latest[i], path); err != nil {
						t.Fatal(err)
					}
					if _, err := core.Exec(ctx, `UPDATE usage_source_files SET parser_version=? WHERE path=?`, version, path); err != nil {
						t.Fatal(err)
					}
				}
				// Both the previous request and the appended one must publish
				// their own usage and facts together.
				file, err := os.OpenFile(codex, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = fmt.Fprintf(file, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":23,"output_tokens":1,"total_tokens":24}}}}`+"\n", now.UTC().Format(time.RFC3339Nano))
				if err = errors.Join(err, file.Close()); err != nil {
					t.Fatal(err)
				}
				for pass := range 2 {
					changes, documents := observe(mode == "serving")
					outdated := 0
					for i, version := range versions {
						if version != latest[i] && pass == 0 {
							outdated++
						}
					}
					imported := 1 - pass // Only the appended row is new.
					// Each missing fact updates one existing event. Only Codex also
					// replays attribution; Claude performs a facts-only backfill.
					replaced := outdated
					if pass == 0 && versions[1] != usage.ParserVersion {
						replaced++
					}
					if changes["replaced"] != replaced || changes["updated"] != outdated || changes["imported"] != imported || changes["source_resets"] != 0 || documents != 0 {
						t.Fatalf("pass=%d changes=%v documents=%d, want %d sources read and %d rows imported", pass, changes, documents, outdated, imported)
					}
					var current, facts, events int
					if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_source_files WHERE parser_version=CASE path WHEN ? THEN ? ELSE ? END),(SELECT count(*) FROM usage_request_facts),(SELECT count(*) FROM usage_events)`, claude, latest[0], latest[1]).Scan(&current, &facts, &events); err != nil || current != 2 || facts != 3 || events != 3 {
						t.Fatalf("current=%d facts=%d events=%d err=%v", current, facts, events, err)
					}
					var proved int
					err := core.DB.QueryRow(`SELECT count(*) FROM usage_events e JOIN usage_request_facts f USING(event_key)
WHERE json_extract(f.facts_json,'$.input_tokens')=e.input_tokens AND (
  e.event_key=? AND e.source_path=? AND e.input_tokens=19
  OR e.event_key=? AND e.source_path=? AND e.input_tokens=17
  OR e.event_key<>? AND e.source_path=? AND e.input_tokens=23)`,
						codexKey, codex, claudeKey, claude, codexKey, codex).Scan(&proved)
					if err != nil || proved != 3 {
						t.Fatalf("round kept or admitted %d requests with matching identity, owner and facts: %v", proved, err)
					}
					var pending int
					if err := core.DB.QueryRow(`SELECT count(*) FROM source_domain_checkpoints c JOIN domain_coverage_heads h USING(inventory_id) WHERE c.state<>'complete'`).Scan(&pending); err != nil || pending != 0 {
						t.Fatalf("pending coverage=%d err=%v", pending, err)
					}
				}
				if batched != (mode == "serving") {
					t.Fatalf("batched=%t", batched)
				}
			})
		}
	}
}

// A hidden source is reported from the index that opens when the other one is
// damaged or missing.
func TestRoundsReportHiddenSourceOfReadableIndex(t *testing.T) {
	names := map[string]string{"usage": "agentdeck.sqlite3", "session": "sessions.sqlite3"}
	for known, other := range map[string]string{"usage": "session", "session": "usage"} {
		for _, damage := range []string{"damaged", "missing"} {
			for _, mode := range []string{"command", "round", "serving"} {
				t.Run(strings.Join([]string{known, other, damage, mode}, "/"), func(t *testing.T) {
					ctx := context.Background()
					home := t.TempDir()
					root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
					if err != nil {
						t.Fatal(err)
					}
					now := time.Now()
					path := writeServingSource(t, home, "hidden", now, 19)
					core, err := store.Open(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					sessions, err := store.OpenSessions(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					_, usageErr := usage.New(core, home).Scan(ctx)
					_, sessionErr := session.Scan(ctx, sessions.DB, home)
					if err := errors.Join(usageErr, sessionErr, core.Close(), sessions.Close()); err != nil {
						t.Fatal(err)
					}
					for _, suffix := range []string{"", "-wal", "-shm"} {
						if err := os.Remove(filepath.Join(root, names[other]+suffix)); err != nil && !os.IsNotExist(err) {
							t.Fatal(err)
						}
					}
					if damage == "damaged" {
						if err := os.WriteFile(filepath.Join(root, names[other]), bytes.Repeat([]byte("damaged "), 4096), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if err := errors.Join(os.Rename(filepath.Dir(path), filepath.Join(home, "away")), os.Symlink("missing", filepath.Dir(path))); err != nil {
						t.Fatal(err)
					}
					if mode == "command" {
						open := map[string]func(context.Context, string) (*store.Store, error){"usage": store.Open, "session": store.OpenSessions}[known]
						index, err := open(ctx, root)
						if err != nil {
							t.Fatal(err)
						}
						defer index.Close()
						if hidden := index.KnownSources(ctx); !slices.Contains(hidden, path) {
							t.Fatalf("known=%v", hidden)
						}
						if known == "usage" {
							if _, err := usage.New(index, home).Scan(ctx); len(ingest.SourceFailures(err)) != 1 {
								t.Fatalf("scan err=%v", err)
							}
						}
						return
					}
					r := newRound(home)
					r.serving = mode == "serving"
					r.execute(ctx, root, false)
					result, err := r.wait(ctx, ScopeBoth)
					if err != nil {
						t.Fatal(err)
					}
					states := map[string]string{"usage": result.Usage.State, "session": result.Session.State}
					issues := map[string]int{"usage": len(result.Usage.Issues), "session": len(result.Session.Issues)}
					if states[known] != "completed" || issues[known] != 1 {
						t.Errorf("%s round=%+v", known, result)
					}
					if damage == "damaged" && states[other] != "failed" || damage == "missing" && (states[other] != "completed" || issues[other] != 1) {
						t.Errorf("%s round=%+v", other, result)
					}
				})
			}
		}
	}
}

// A hidden source that only one of the two indexes knows is reported all the
// same.
func TestRoundsReportHiddenSourceOfEitherIndex(t *testing.T) {
	for _, index := range []string{"usage", "session"} {
		for _, mode := range []string{"scan", "rebuild", "round", "serving"} {
			t.Run(index+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				home := t.TempDir()
				root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now()
				path := writeServingSource(t, home, "hidden", now, 19)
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
				if index == "usage" {
					_, err = usage.New(core, home).Scan(ctx)
				} else {
					_, err = session.Scan(ctx, sessions.DB, home)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Dir(path), filepath.Join(home, "away")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("missing", filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					switch mode {
					case "scan":
						if _, err := usage.New(core, home).Scan(ctx); len(ingest.SourceFailures(err)) != 1 {
							t.Fatalf("scan err=%v", err)
						}
						continue
					case "rebuild":
						if _, warnings, err := usage.New(core, home).Rebuild(ctx); err != nil || len(warnings) != 1 {
							t.Fatalf("rebuild=%v err=%v", warnings, err)
						}
						continue
					}
					now = now.AddDate(0, 0, 1)
					r := newRound(home)
					r.serving = mode == "serving"
					r.cacheNow = func() time.Time { return now }
					r.execute(ctx, root, false)
					result, err := r.wait(ctx, ScopeBoth)
					if err != nil || result.Usage.State != "completed" || len(result.Usage.Issues) != 1 || len(result.Session.Issues) != 1 {
						t.Fatalf("round=%+v err=%v", result, err)
					}
				}
			})
		}
	}
}
