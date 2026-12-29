package scanruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// claudeRounds returns a function that runs one round. Each serving round is
// the first of its day, because a later one would read all sources at once. It
// must have the given number of batches: one for the recent source, and then
// one for the old one, if there are both and one of them has news.
func claudeRounds(t *testing.T, home, root string, serving bool) func(want int) Result {
	day := time.Now()
	return func(want int) Result {
		t.Helper()
		r := newRound(home)
		batches := 0
		if serving {
			day = day.AddDate(0, 0, 1)
			today := day
			r.serving, r.cacheNow = true, func() time.Time { return today }
			r.beforeServingBatch = func(int) { batches++ }
		}
		r.execute(t.Context(), root, false)
		result, err := r.wait(t.Context(), ScopeBoth)
		if err != nil {
			t.Fatal(err)
		}
		if serving && batches != want {
			t.Fatalf("the round had %d batches, want %d", batches, want)
		}
		return result
	}
}

// keepRecent keeps path in the first batch of every later round.
func keepRecent(t *testing.T, path string) {
	t.Helper()
	future := time.Now().AddDate(0, 0, 30)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
}

// A round reads today's sources and the history in different batches, with a
// plan for each. A new message is still compared with an old transcript of the
// other batch, and one that was held is decided by a full read of its source,
// although the plan holds an append or nothing for it.
func TestClaudeRequestsAreCheckedAcrossBatches(t *testing.T) {
	line := func(message, request string, output int, at time.Time) string {
		return fmt.Sprintf(`{"type":"assistant","requestId":%q,"timestamp":%q,"sessionId":"S","message":{"role":"assistant","id":%q,"model":"claude-opus-5-5","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":10,"output_tokens":%d}}}`+"\n",
			request, at.UTC().Format(time.RFC3339), message, output)
	}
	for _, serving := range []bool{false, true} {
		for _, appended := range []bool{false, true} {
			t.Run(fmt.Sprintf("serving=%t/appended=%t", serving, appended), func(t *testing.T) {
				home, root := t.TempDir(), acpStateRoot(t)
				project := filepath.Join(home, ".claude", "projects", "p")
				old, main := filepath.Join(project, "old.jsonl"), filepath.Join(project, "S.jsonl")
				now := time.Now()
				write := func(path, body string) {
					t.Helper()
					if err := os.MkdirAll(project, 0o700); err != nil {
						t.Fatal(err)
					}
					file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := file.WriteString(body); err != nil {
						t.Fatal(err)
					}
					if err := file.Close(); err != nil {
						t.Fatal(err)
					}
					if path == main {
						keepRecent(t, main)
					}
				}
				scan := claudeRounds(t, home, root, serving)
				inStore := func(read func(*store.Store)) {
					t.Helper()
					core, err := store.Open(context.Background(), root)
					if err != nil {
						t.Fatal(err)
					}
					defer core.Close()
					read(core)
				}
				expect := func(events, pending int) {
					t.Helper()
					inStore(func(core *store.Store) {
						var gotEvents, gotPending, repeated int
						if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_events),
						  (SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'),
						  (SELECT count(*) FROM usage_events WHERE event_key='claude:S:m2')`).Scan(&gotEvents, &gotPending, &repeated); err != nil {
							t.Fatal(err)
						}
						if gotEvents != events || gotPending != pending || repeated != 0 {
							t.Fatalf("events=%d pending=%d repeated=%d, want %d, %d and 0", gotEvents, gotPending, repeated, events, pending)
						}
					})
				}
				write(old, line("m1", "r1", 5, now))
				past := now.AddDate(0, 0, -9)
				if err := os.Chtimes(old, past, past); err != nil {
					t.Fatal(err)
				}
				scan(1)
				inStore(func(core *store.Store) {
					if _, err := core.DB.Exec(`DELETE FROM usage_claude_requests; DELETE FROM usage_claude_request_sources; UPDATE usage_source_files SET parser_version=16`); err != nil {
						t.Fatal(err)
					}
				})
				if err := os.Chmod(old, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(old, 0o600) })
				write(main, line("m2", "r1", 5, now)+line("m3", "r3", 6, now))
				for range 2 {
					if result := scan(2); len(result.Usage.Issues) == 0 {
						t.Fatalf("the unreadable transcript is not reported: %+v", result.Usage)
					}
					expect(2, 1)
				}
				if err := os.Chmod(old, 0o600); err != nil {
					t.Fatal(err)
				}
				events := 2
				if appended {
					write(main, line("m4", "r4", 7, now))
					events = 3
				}
				if result := scan(2); len(result.Usage.Issues) != 0 {
					t.Fatalf("issues after the recovery: %+v", result.Usage)
				}
				expect(events, 0)
			})
		}
	}
}

// The unreadable transcript is reported by every round until it is read, even
// when nothing changes and no message waits for it. The history batch, which
// finds it unchanged after the first batch failed to read it, settles nothing.
func TestClaudeReadFailureOutlivesTheRound(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			project := filepath.Join(home, ".claude", "projects", "p")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			old, now := filepath.Join(project, "old.jsonl"), time.Now()
			write := func(path, message string, output int) {
				t.Helper()
				body := fmt.Sprintf(`{"type":"assistant","requestId":"r-%s","timestamp":%q,"sessionId":"S","message":{"role":"assistant","id":%q,"model":"claude-opus-5-5","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":10,"output_tokens":%d}}}`+"\n",
					message, now.UTC().Format(time.RFC3339), message, output)
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			scan := claudeRounds(t, home, root, serving)
			// adopt makes the current metadata of the transcript the recorded
			// one, so that only an attempt to read it shows what changed.
			adopt := func(upgraded bool) {
				t.Helper()
				info, err := os.Stat(old)
				if err != nil {
					t.Fatal(err)
				}
				_, changed, _ := ingest.FileGeneration(info)
				core, err := store.Open(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				if upgraded {
					if _, err := core.DB.Exec(`DELETE FROM usage_claude_requests; DELETE FROM usage_claude_request_sources; UPDATE usage_source_files SET parser_version=16`); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := core.DB.Exec(`UPDATE usage_source_files SET changed_at=? WHERE path=?`, changed, old); err != nil {
					t.Fatal(err)
				}
			}
			write(old, "m1", 5)
			past := now.AddDate(0, 0, -9)
			if err := os.Chtimes(old, past, past); err != nil {
				t.Fatal(err)
			}
			scan(1)
			if err := os.Chmod(old, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(old, 0o600) })
			adopt(true)
			if result := scan(1); len(result.Usage.Issues) != 0 {
				t.Fatalf("nothing needs the transcript yet: %+v", result.Usage)
			}
			main := filepath.Join(project, "S.jsonl")
			write(main, "m2", 6)
			keepRecent(t, main)
			for round := range 4 {
				result := scan(2)
				if len(result.Usage.Issues) != 1 || result.Usage.Issues[0].Reason != "source_permission_denied" {
					t.Fatalf("round %d: issues = %+v", round, result.Usage)
				}
			}
			if err := os.Chmod(old, 0o600); err != nil {
				t.Fatal(err)
			}
			adopt(false)
			for _, batches := range []int{2, 1} { // Sessions have news, too, at first.
				if result := scan(batches); len(result.Usage.Issues) != 0 {
					t.Fatalf("issues after the recovery: %+v", result.Usage)
				}
			}
		})
	}
}

// An old transcript of which the ledger lacks a message is found by the batch
// of the recent sources. The replay it asks for ends in that round or in the
// next one, and both domains stay complete.
func TestClaudeReplayIsRequestedAcrossBatches(t *testing.T) {
	line := func(message string, output int, at time.Time) string {
		return fmt.Sprintf(`{"type":"assistant","requestId":"r-%s","timestamp":%q,"sessionId":"S","message":{"role":"assistant","id":%q,"model":"claude-opus-5-5","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":10,"output_tokens":%d}}}`+"\n",
			message, at.UTC().Format(time.RFC3339), message, output)
	}
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			project := filepath.Join(home, ".claude", "projects", "p")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			old, main, now := filepath.Join(project, "old.jsonl"), filepath.Join(project, "S.jsonl"), time.Now()
			write := func(path, body string, at time.Time) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			query := func(statement string) (n int) {
				t.Helper()
				core, err := store.Open(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				if err := core.DB.QueryRow(statement).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			indexed := func() (n int) {
				t.Helper()
				sessions, err := store.OpenSessions(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer sessions.Close()
				if err := sessions.DB.QueryRow(`SELECT count(*) FROM session_sources WHERE parser_version>1`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			scan := claudeRounds(t, home, root, serving)
			var rest string
			for i := range 32 {
				rest += line(fmt.Sprintf("m%02d", i), 5, now)
			}
			write(old, line("one", 5, now)+rest, now.AddDate(0, 0, -10))
			scan(1)
			write(old, line("two", 5, now)+rest+line("end", 5, now), now.AddDate(0, 0, -9))
			scan(1)
			core, err := store.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			_, err = core.DB.Exec(`DELETE FROM usage_claude_requests; DELETE FROM usage_claude_request_sources; UPDATE usage_source_files SET parser_version=16`)
			if err := errors.Join(err, core.Close()); err != nil {
				t.Fatal(err)
			}
			// The session index reads the old transcript in the round that asks.
			sessions, err := store.OpenSessions(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			_, err = sessions.DB.Exec(`UPDATE session_sources SET parser_version=1`)
			if err := errors.Join(err, sessions.Close()); err != nil {
				t.Fatal(err)
			}
			if n := query(`SELECT count(*) FROM usage_events WHERE event_id='two'`); n != 0 {
				t.Fatal("the append found the replaced line")
			}
			write(main, line("new", 6, now), now.AddDate(0, 0, 30))
			if result := scan(2); len(result.Usage.Issues) != 1 || result.Usage.Issues[0].Reason != "source_changed" || result.Session.State != "completed" || len(result.Session.Issues) != 0 {
				t.Fatalf("result = %+v", result)
			}
			if n := indexed(); n != 2 {
				t.Fatalf("the session index read %d sources", n)
			}
			for range 2 {
				batches := 1
				if query(`SELECT count(*) FROM usage_replay_pending`) != 0 {
					batches = 2
				}
				result := scan(batches)
				if len(result.Usage.Issues) != 0 || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("result = %+v", result)
				}
			}
			if n := query(`SELECT count(*) FROM usage_events`); n != 36 {
				t.Fatalf("events = %d", n)
			}
			if n := query(`SELECT count(*) FROM usage_claude_request_sources`); n != 2 {
				t.Fatalf("listed sources = %d", n)
			}
		})
	}
}
