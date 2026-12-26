package scanruntime

import (
	"context"
	"strings"
	"time"

	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

// Session coverage completes without a checkpoint for a source that only
// serves usage, in ordinary and serving rounds.
func TestSessionCoverageDoesNotAwaitClaudeModelCalls(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(map[bool]string{false: "Ordinary", true: "Serving"}[serving], func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			project := filepath.Join(home, ".claude", "projects", "p")
			record := filepath.Join(project, "S", "subagents", "model-calls", "calls.jsonl.record")
			if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
				t.Fatal(err)
			}
			for path, content := range map[string]string{
				filepath.Join(project, "S.jsonl"): `{"type":"assistant","sessionId":"S","timestamp":"2026-11-21T12:00:00Z","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":11,"output_tokens":3}}}` + "\n",
				record:                            `{"type":"attachment","uuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}` + "\n",
			} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := newRound(home)
			r.serving = serving
			r.execute(t.Context(), root, false)
			result, err := r.wait(t.Context(), ScopeBoth)
			if err != nil {
				t.Fatal(err)
			}
			if err := result.ErrorFor(ScopeSession); err != nil || len(result.Session.Issues) != 0 {
				t.Fatalf("session result = %+v (%v)", result.Session, err)
			}
			if result.Usage.Changes["imported"] != 1 {
				t.Fatalf("usage result = %+v, want the transcript's event", result.Usage)
			}
			sessions, err := store.OpenSessions(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer sessions.Close()
			coverage, err := sessions.ReadSourceCoverage(t.Context())
			if err != nil || coverage.State != "complete" || coverage.Committed != 1 {
				t.Fatalf("session coverage = %+v (%v)", coverage, err)
			}
		})
	}
}

// The call and the message of one request are counted once by whole rounds,
// whichever round brings which, and a round without changes reads neither.
func TestClaudeModelCallsAreCountedOnceAcrossRounds(t *testing.T) {
	const (
		usage   = `"usage":{"input_tokens":11,"output_tokens":3,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`
		message = `{"type":"assistant","sessionId":"S","requestId":"r","timestamp":"2026-11-21T12:00:00Z","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"reply"}],` + usage + `}}` + "\n"
		call    = `{"type":"attachment","uuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}` + "\n" +
			`{"type":"attachment","uuid":"v","parentUuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","came":{"requestId":"r","isAnswered":true,` + usage + `}}}` + "\n"
	)
	for _, serving := range []bool{false, true} {
		for _, callFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("serving=%t, call first=%t", serving, callFirst), func(t *testing.T) {
				home, root := t.TempDir(), acpStateRoot(t)
				project := filepath.Join(home, ".claude", "projects", "p")
				sources := [][2]string{{filepath.Join(project, "S.jsonl"), message},
					{filepath.Join(project, "S", "subagents", "model-calls", "calls.jsonl.record"), call}}
				imported := []int{1, 0, 0}
				if callFirst {
					sources[0], sources[1] = sources[1], sources[0]
					imported[1] = 1 // The message takes the place of the call.
				}
				for i, want := range imported {
					if i < len(sources) {
						if err := os.MkdirAll(filepath.Dir(sources[i][0]), 0o700); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(sources[i][0], []byte(sources[i][1]), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					r := newRound(home)
					r.serving = serving
					r.execute(t.Context(), root, false)
					result, err := r.wait(t.Context(), ScopeBoth)
					if err != nil {
						t.Fatal(err)
					}
					if err := result.ErrorFor(ScopeBoth); err != nil || result.Usage.Changes["imported"] != want || result.Usage.Changes["unsupported"] != 0 {
						t.Fatalf("round %d = %+v (%v)", i, result.Usage, err)
					}
				}
				core, err := store.Open(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				var events, tokens int
				var key string
				if err := core.DB.QueryRow(`SELECT count(*),sum(input_tokens+output_tokens),max(event_key) FROM usage_events`).Scan(&events, &tokens, &key); err != nil {
					t.Fatal(err)
				}
				if events != 1 || tokens != 14 || key != "claude:S:m" {
					t.Fatalf("%d events with %d tokens, last %s", events, tokens, key)
				}
				coverage, err := core.ReadSourceCoverage(t.Context())
				if err != nil || coverage.State != "complete" || coverage.Sources != 2 {
					t.Fatalf("usage coverage = %+v (%v)", coverage, err)
				}
			})
		}
	}
}

func TestClaudeCompactUpgradeServingCrossesTodayAndHistory(t *testing.T) {
	for _, fault := range []string{"none", "unreadable", "cancel", "rollback", "late-change"} {
		t.Run(fault, func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			base := filepath.Join(home, ".claude", "projects", "p")
			archive := filepath.Join(base, "archived-with-another-name.jsonl")
			record := filepath.Join(base, "S", "subagents", "model-calls", "calls.jsonl.record")
			now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)
			history := now.AddDate(0, 0, -7)
			for path, body := range map[string]string{
				archive: runtimeClaudeMessage("other", "o", "other-request", 2) + runtimeClaudeMessage("S", "m", "r", 5),
				record:  runtimeClaudeCall("S", "r", 5) + runtimeClaudeCall("S", "independent", 7),
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				stamp := now
				if path == archive {
					stamp = history
				}
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			core, err := store.Open(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			if fault == "unreadable" {
				if err := os.Chmod(archive, 0); err != nil {
					t.Fatal(err)
				}
			}
			if fault == "rollback" {
				if _, err := core.DB.Exec(`CREATE TRIGGER reject_archive BEFORE INSERT ON usage_source_files
				  WHEN NEW.path LIKE '%archived-with-another-name.jsonl'
				  BEGIN SELECT RAISE(ABORT,'test rolls back ordinary source'); END`); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := newRound(home)
			r.serving, r.cacheNow = true, func() time.Time { return now }
			r.beforeServingBatch = func(index int) {
				if index != 1 {
					return
				}
				if fault == "unreadable" {
					if r.publication != nil {
						t.Errorf("unreadable prerequisite batch published prematurely: %+v", r.publication.Header)
					}
					if snap, err := r.desktopService(root).ReadServingSnapshot(t.Context()); err == nil {
						t.Errorf("unreadable prerequisite batch wrote a serving snapshot prematurely: %+v", snap.Header)
					}
				}
				if r.publication != nil && r.publication.Header.UsageCoverage.State == "complete" {
					t.Error("the first publication was complete before the companion's batch")
				}
				if fault == "cancel" || fault == "late-change" || fault == "none" {
					checkRuntimeClaudeTotal(t, core, 27, 2)
					checkRuntimeClaudeReplay(t, core, record, 1)
				}
				switch fault {
				case "cancel":
					cancel()
				case "late-change":
					f, err := os.OpenFile(archive, os.O_WRONLY|os.O_APPEND, 0)
					if err != nil {
						t.Error(err)
						return
					}
					_, err = f.WriteString(runtimeClaudeMessage("S", "late", "independent", 7))
					if closeErr := f.Close(); err != nil || closeErr != nil {
						t.Errorf("append: %v / %v", err, closeErr)
					}
				}
			}
			r.execute(ctx, root, false)
			if fault == "none" {
				if r.publication == nil || r.publication.Header.UsageCoverage.State != "complete" {
					t.Fatal("the round never published complete coverage")
				}
			} else {
				if r.publication != nil && r.publication.Header.UsageCoverage.State == "complete" {
					t.Fatal("the interrupted inventory was published complete")
				}
				checkRuntimeClaudeReplay(t, core, record, 1)
				wantEvents, wantTotal := 0, 0
				if fault == "cancel" || fault == "late-change" {
					wantEvents, wantTotal = 2, 27
				}
				checkRuntimeClaudeTotal(t, core, wantTotal, wantEvents)
				if fault == "unreadable" {
					if err := os.Chmod(archive, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if fault == "rollback" {
					if _, err := core.DB.Exec("DROP TRIGGER reject_archive"); err != nil {
						t.Fatal(err)
					}
				}
				r = newRound(home)
				r.serving, r.cacheNow = true, func() time.Time { return now }
				r.execute(t.Context(), root, false)
			}
			result, err := r.wait(t.Context(), ScopeBoth)
			if err != nil || result.ErrorFor(ScopeBoth) != nil {
				t.Fatalf("final scan: %+v, %v", result, err)
			}
			checkRuntimeClaudeTotal(t, core, 44, 3)
			checkRuntimeClaudeReplay(t, core, record, 0)
			coverage, err := core.ReadSourceCoverage(t.Context())
			if err != nil || coverage.State != "complete" {
				t.Fatalf("final coverage: %+v, %v", coverage, err)
			}
		})
	}
}

func runtimeClaudeMessage(session, message, request string, output int) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":%q,"requestId":%q,"timestamp":"2026-12-25T19:00:00Z","message":{"id":%q,"role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":10,"output_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`+"\n",
		session, request, message, output)
}

func runtimeClaudeCall(session, request string, output int) string {
	uuid := "sent-" + request
	return fmt.Sprintf(`{"type":"attachment","uuid":%q,"sessionId":%q,"timestamp":"2026-12-25T19:01:00Z","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}`+"\n", uuid, session) +
		fmt.Sprintf(`{"type":"attachment","parentUuid":%q,"sessionId":%q,"timestamp":"2026-12-25T19:01:00Z","attachment":{"type":"model_call","source":"compact","came":{"requestId":%q,"isAnswered":true,"usage":{"input_tokens":10,"output_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}}`+"\n", uuid, session, request, output)
}

func checkRuntimeClaudeTotal(t *testing.T, db *store.Store, total, events int) {
	t.Helper()
	var gotTotal, gotEvents int
	var keys string
	err := db.DB.QueryRow(`SELECT count(*),coalesce(sum(input_tokens+output_tokens),0),coalesce(group_concat(event_key),'')
	  FROM usage_events WHERE client='claude'`).Scan(&gotEvents, &gotTotal, &keys)
	if err != nil || gotTotal != total || gotEvents != events ||
		events > 0 && !strings.Contains(keys, "claude:S:m") {
		t.Fatalf("ledger: total=%d count=%d keys=%s error=%v, want total=%d count=%d", gotTotal, gotEvents, keys, err, total, events)
	}
}

func checkRuntimeClaudeReplay(t *testing.T, db *store.Store, path string, want int) {
	t.Helper()
	var got int
	err := db.DB.QueryRow(`SELECT count(*) FROM usage_replay_pending WHERE client='claude' AND target_kind='source' AND target_key=?`, path).Scan(&got)
	if err != nil || got != want {
		t.Fatalf("companion replay obligations = %d, %v, want %d", got, err, want)
	}
}
