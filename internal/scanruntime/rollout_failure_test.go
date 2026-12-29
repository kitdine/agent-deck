package scanruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/klauspost/compress/zstd"
)

// A rollout that cannot be read keeps the OTel usage its thread already has,
// blocks new OTel usage, and releases it again when the file goes.
func TestUnreadableRolloutRoundKeepsOwnedOTelUsage(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			clock := now
			writeServingSource(t, home, "peer", now, 19)
			claude := filepath.Join(home, ".claude", "projects", "p", "gone.jsonl")
			if err := os.MkdirAll(filepath.Dir(claude), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(claude, []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			run := func() Result {
				t.Helper()
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return clock }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" {
					t.Fatalf("round=%+v err=%v", result, err)
				}
				return result
			}
			const thread = "019a1234-abcd-7000-8000-000000000009"
			record := func(id string, received time.Time) {
				t.Helper()
				core, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				input, output := int64(5), int64(1)
				if _, err := telemetry.Import(ctx, core, []telemetry.Record{{
					Producer: "codex-app-server", ProducerVersion: "0.169.0", Originator: "T3_Code",
					Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ResponseID: id,
					ThreadID: thread, Model: "gpt-5", RecordAt: received.UTC().Format(time.RFC3339Nano),
					InputTokens: &input, OutputTokens: &output,
				}}, received); err != nil {
					t.Fatal(err)
				}
			}
			counted := func(want int) {
				t.Helper()
				core, err := store.OpenReadOnly(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				var events, retracted int
				if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_events WHERE substr(source_path,1,5)='otel:'),(SELECT count(*) FROM telemetry_observations WHERE state='jsonl_owned')`).Scan(&events, &retracted); err != nil || events != want || retracted != 0 {
					t.Fatalf("otel events=%d want=%d retracted=%d err=%v", events, want, retracted, err)
				}
			}
			settle := func() {
				t.Helper()
				core, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				if _, err := core.SettleTelemetry(ctx, time.Now(), telemetry.SettleAfter); err != nil {
					t.Fatal(err)
				}
			}
			at := now.Add(-3 * telemetry.SettleAfter)
			run()
			record("first", at)
			run()
			counted(1)
			path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+thread+".jsonl.zst")
			if err := os.WriteFile(path, []byte("invalid synthetic frame"), 0600); err != nil {
				t.Fatal(err)
			}
			record("second", at.Add(time.Second))
			if err := os.Rename(claude, claude+".zst"); err != nil {
				t.Fatal(err)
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
			// An older publication makes a serving round import in batches.
			clock = now.AddDate(0, 0, 1)
			for range 2 {
				if result := run(); len(result.Usage.Issues) != 1 || result.Usage.Issues[0].Reason != "rollout_invalid" {
					t.Fatalf("issues=%+v", result.Usage.Issues)
				}
				counted(1)
				for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
					if raw, found, err := core.Setting(ctx, "scan.source_failures."+consumer); err != nil || !found || !strings.Contains(raw, "rollout_invalid") {
						t.Fatalf("%s failures=%q err=%v", consumer, raw, err)
					}
				}
				var kept int
				if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources WHERE source_path=?`, claude).Scan(&kept); err != nil || kept != 0 {
					t.Fatalf("removed Claude source kept=%d err=%v", kept, err)
				}
			}
			// A receiver settles inside the next round, which is cancelled after
			// it accepted its inventory and before it published, after that round
			// and against an accepted inventory that published nothing yet.
			cancelled, stop := context.WithCancel(ctx)
			r := newRound(home)
			r.serving = serving
			r.cacheNow = func() time.Time { return now.AddDate(0, 0, 2) }
			inside, batched := false, false
			settleInside := func() {
				t.Helper()
				inside = true
				var head string
				if err := core.DB.QueryRow(`SELECT i.inventory_id FROM domain_coverage_heads h JOIN inventory_runs i USING(inventory_id) WHERE i.state='pending'`).Scan(&head); err != nil || head != r.inventoryID {
					t.Fatalf("inventory %q is not accepted: head=%q err=%v", r.inventoryID, head, err)
				}
				settle()
				counted(1)
				stop()
			}
			r.beforeServingBatch = func(int) { batched = true; settleInside() }
			r.beforeImport = settleInside
			r.execute(cancelled, root, false)
			stop()
			if result, err := r.wait(ctx, ScopeBoth); err != nil || result.Usage.State == "completed" || !inside || batched != serving {
				t.Fatalf("cancelled round=%+v inside=%t batched=%t err=%v", result, inside, batched, err)
			}
			settle()
			counted(1)
			sources, err := ingest.Discover(home)
			if err != nil {
				t.Fatal(err)
			}
			if err := (&round{inventoryID: "accepted"}).acceptDomainInventory(ctx, core, sources, nil, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			settle()
			counted(1)
			run()
			counted(1)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			run()
			counted(2)
		})
	}
}

// Discovery reports a directory it could not list, and the round neither fails
// nor removes what the directory holds.
func TestUnlistedDirectoryRoundReportsAndRemovesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			hidden := writeServingSource(t, home, "hidden", now.AddDate(0, 0, -3), 19)
			run := func() Result {
				t.Helper()
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return now }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("round=%+v err=%v", result, err)
				}
				return result
			}
			fingerprints := func() string {
				t.Helper()
				core, err := store.OpenReadOnly(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				usage, _, err := core.Setting(ctx, "watch.fingerprint.usage")
				if err != nil {
					t.Fatal(err)
				}
				session, _, err := core.Setting(ctx, "watch.fingerprint.session")
				if err != nil {
					t.Fatal(err)
				}
				return usage + " " + session
			}
			run()
			settled := fingerprints()
			directory := filepath.Dir(hidden)
			if err := os.Chmod(directory, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
			writeServingSource(t, home, "later", now, 23)
			result := run()
			if after := fingerprints(); after != settled {
				t.Fatalf("a transient failure settled the inventory: %s -> %s", settled, after)
			}
			for _, issues := range [][]string{{result.Usage.Issues[0].Path, result.Usage.Issues[0].Reason}, {result.Session.Issues[0].Path, result.Session.Issues[0].Reason}} {
				if issues[0] != filepath.Join(".codex", "sessions", "hidden") || issues[1] != "source_permission_denied" {
					t.Fatalf("issues=%v", issues)
				}
			}
			core, err := store.OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			var active int
			if err := core.DB.QueryRow(`SELECT count(*) FROM usage_source_files WHERE changed_at>=0`).Scan(&active); err != nil || active != 2 {
				t.Fatalf("active sources=%d err=%v", active, err)
			}
			index, err := store.OpenSessionsReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources`).Scan(&active); err != nil || active != 2 {
				t.Fatalf("indexed sources=%d err=%v", active, err)
			}
		})
	}
}

// Rounds and standalone scans read the same sources of linked roots, and a copy
// below a directory that cannot be listed still takes over afterwards.
func TestRoundFollowsRootLinkAndKeepsTransferOfUnlistedDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			home, target := t.TempDir(), t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			archiveRoot := filepath.Join(home, ".codex", "archived_sessions")
			if err := os.MkdirAll(filepath.Dir(archiveRoot), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, archiveRoot); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			owner := writeServingSource(t, home, "owner", now, 19)
			body, err := os.ReadFile(owner)
			if err != nil {
				t.Fatal(err)
			}
			copied := filepath.Join(archiveRoot, "day", "copy.jsonl")
			if err := os.MkdirAll(filepath.Join(target, "day"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(copied, body, 0600); err != nil {
				t.Fatal(err)
			}
			batched := false
			run := func() Result {
				t.Helper()
				// Each round finds an older publication, so serving batches.
				now = now.AddDate(0, 0, 1)
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return now }
				r.beforeServingBatch = func(int) { batched = true }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("round=%+v err=%v", result, err)
				}
				return result
			}
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			run()
			if result, err := usage.New(core, home).Scan(ctx); err != nil || result["files"] != 2 || result["imported"] != 0 {
				t.Fatalf("standalone scan disagrees with the round: %v %v", result, err)
			}
			if err := os.Remove(owner); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(target, "day"), 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(target, "day"), 0700) })
			for range 2 {
				if result := run(); len(result.Usage.Issues) != 1 {
					t.Fatalf("issues=%+v", result.Usage.Issues)
				}
			}
			if err := os.Chmod(filepath.Join(target, "day"), 0700); err != nil {
				t.Fatal(err)
			}
			run()
			var owned, pending int
			if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_events WHERE source_path=?),(SELECT count(*) FROM usage_source_files WHERE changed_at=-1)`, copied).Scan(&owned, &pending); err != nil || owned != 1 || pending != 0 || batched != serving {
				t.Fatalf("copy owns %d pending=%d batched=%t err=%v", owned, pending, batched, err)
			}
		})
	}
}

// A directory that cannot be listed and a source of its name both count: the
// source is read, and the directory is reported and keeps what it holds.
func TestUnlistedDirectoryBesideSourceOfItsName(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	rollout := func(id string) []byte {
		return []byte(fmt.Sprintf(`{"type":"session_meta","payload":{"id":%[1]q}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}
{"type":"visible_user_prompt","session_id":%[1]q,"timestamp":"2026-10-01T00:00:01Z","payload":{"text":"needle"}}
{"type":"event_msg","timestamp":"2026-10-01T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}
`, id))
	}
	for name, row := range map[string]struct {
		directory, beside, issue string
		content                  []byte
		read                     int
	}{
		"codex plain":       {".codex/sessions/x.jsonl", ".zst", ".codex/sessions/x.jsonl/", encoder.EncodeAll(rollout("x"), nil), 1},
		"codex archived":    {".codex/archived_sessions/x.jsonl", ".zst", ".codex/archived_sessions/x.jsonl/", encoder.EncodeAll(rollout("x"), nil), 1},
		"codex compressed":  {".codex/sessions/x.jsonl.zst", "", ".codex/sessions/x.jsonl.zst/", rollout("x"), 1},
		"codex, unreadable": {".codex/sessions/x.jsonl", ".zst", ".codex/sessions/x.jsonl/", []byte("invalid synthetic frame"), 0},
		"claude":            {".claude/projects/x.jsonl", ".zst", ".claude/projects/x.jsonl", encoder.EncodeAll(rollout("x"), nil), 0},
	} {
		for _, mode := range []string{"scan", "rebuild", "round", "serving"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				home := t.TempDir()
				root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
				if err != nil {
					t.Fatal(err)
				}
				directory := filepath.Join(home, row.directory)
				child := filepath.Join(directory, "known.jsonl")
				beside := strings.TrimSuffix(directory, ".zst") + row.beside
				if err := os.MkdirAll(directory, 0700); err != nil {
					t.Fatal(err)
				}
				known := rollout("known")
				if name == "claude" {
					known = []byte(`{"type":"user","uuid":"u","sessionId":"known","timestamp":"2026-10-01T00:00:00Z","cwd":"/work","message":{"role":"user","content":"needle"}}
{"type":"assistant","uuid":"a","timestamp":"2026-10-01T00:00:01Z","sessionId":"known","requestId":"r","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":17,"output_tokens":1}}}
`)
				}
				if err := os.WriteFile(child, known, 0600); err != nil {
					t.Fatal(err)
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
				observe := func() (issues, sessionIssues []ingest.SourceIssue) {
					t.Helper()
					service := usage.New(core, home)
					sources, err := service.Sources(ctx)
					if err != nil {
						t.Fatal(err)
					}
					options := session.ScanOptions{PreparedSources: sources}
					switch mode {
					case "scan":
						_, usageErr := service.Scan(ctx)
						_, sessionErr := session.ScanWithOptions(ctx, index.DB, home, options)
						return ingest.SourceIssues(usageErr, home), ingest.SourceIssues(sessionErr, home)
					case "rebuild":
						if _, _, err := service.Rebuild(ctx); err != nil {
							t.Fatal(err)
						}
						_, sessionErr := session.RebuildWithOptions(ctx, index.DB, home, options)
						if issues, err = core.SourceIssues(ctx); err != nil {
							t.Fatal(err)
						}
						return issues, ingest.SourceIssues(sessionErr, home)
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
					return result.Usage.Issues, result.Session.Issues
				}
				check := func(step string, children int, denied bool) {
					t.Helper()
					reported := func(domain string, issues []ingest.SourceIssue) {
						t.Helper()
						want := 0
						if name == "codex, unreadable" && step != "seed" {
							want++
						}
						if denied {
							want++
						}
						found := false
						for _, issue := range issues {
							found = found || issue.Path == row.issue && issue.Reason == "source_permission_denied"
						}
						if len(issues) != want || found != denied {
							t.Fatalf("%s: %s issues=%+v", step, domain, issues)
						}
					}
					for range 2 {
						issues, sessionIssues := observe()
						reported("usage", issues)
						reported("session", sessionIssues)
						recorded, err := core.SourceIssues(ctx)
						if err != nil {
							t.Fatal(err)
						}
						reported("recorded", recorded)
						for path, want := range map[string]int{child: children, strings.TrimSuffix(beside, ".zst"): map[bool]int{true: row.read}[step != "seed"]} {
							var active, documents int
							if err := core.DB.QueryRow(`SELECT count(*) FROM usage_source_files WHERE changed_at>=0 AND path=?`, path).Scan(&active); err != nil {
								t.Fatal(err)
							}
							if err := index.DB.QueryRow(`SELECT count(*) FROM session_documents WHERE text='needle' AND source_path=?`, path).Scan(&documents); err != nil {
								t.Fatal(err)
							}
							if active != want || documents != want {
								t.Fatalf("%s: %s active=%d documents=%d want=%d", step, filepath.Base(path), active, documents, want)
							}
						}
					}
				}
				check("seed", 1, false)
				if name == "codex compressed" {
					// Rewrite the same inode at the new name to model immediate
					// reuse without relying on the filesystem's allocator.
					if err := os.Link(child, beside); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Remove(child); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(directory, 0100); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
				if err := os.WriteFile(beside, row.content, 0600); err != nil {
					t.Fatal(err)
				}
				check("unlisted", 1, true)
				if err := os.Chmod(directory, 0700); err != nil {
					t.Fatal(err)
				}
				// The source beside the directory stands for nothing below it.
				check("listed", 0, false)
			})
		}
	}
}
