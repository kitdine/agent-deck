package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	receiverExitEnv  = "AGENTDECK_TEST_RECEIVER_EXIT"
	receiverExitCode = 87
)

// The initial drain commits a journal record. Ordinary settlement pays the
// background request and each subsequent review pays one missing request.
// The journal record is too recent for this inventory and is only paid on restart.
func TestReceiverExitAtEveryCommit(t *testing.T) {
	cuts := []struct {
		name, statement string
		skip            int
	}{
		{"journal", "UPDATE telemetry_journal_cursor", 0},
		{"ordinary", "INSERT INTO telemetry_contributions", 0},
		{"recount1", "INSERT INTO telemetry_contributions", 1},
		{"recount2", "INSERT INTO telemetry_contributions", 2},
	}
	childPoint := os.Getenv(receiverExitEnv)
	for i, cut := range cuts {
		for _, when := range []string{"before", "after"} {
			point := cut.name + "/" + when
			if childPoint != "" {
				if childPoint != point {
					continue
				}
				// Only the child exits abruptly. The parent's temporary directory owns
				// the state files and the child's isolated TestMain account.
				root, home := filepath.Join(os.TempDir(), "state"), filepath.Join(os.TempDir(), "home")
				core, err := store.OpenExisting(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				hook := loseCommitReply(t, core, root)
				hook.statement, hook.skip = cut.statement, cut.skip
				exit := func() {
					fmt.Println("receiver exit at", point)
					os.Exit(receiverExitCode)
				}
				if when == "after" {
					hook.afterCommit = exit
				} else {
					hook.beforeCommit = exit
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if err := Serve(ctx, ServeOptions{
					Store: core, StateRoot: root, Home: home,
					Now: func() time.Time { return receivedAt.Add(time.Hour) },
					ClassifySessions: func(context.Context, *store.Store) error {
						cancel() // Reaching projection means we missed the requested commit.
						return ctx.Err()
					},
				}); err != nil {
					t.Fatal(err)
				}
				t.Fatal("missed commit boundary")
			}
			t.Run(point, func(t *testing.T) {
				dir := t.TempDir()
				root, home := filepath.Join(dir, "state"), filepath.Join(dir, "home")
				records, end := prepareReceiverExit(t, root, home)
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReceiverExitAtEveryCommit$", "-test.timeout=4m")
				cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TEMP="+dir, "TMP="+dir, receiverExitEnv+"="+point)
				raw, err := cmd.CombinedOutput()
				var status *exec.ExitError
				if !errors.As(err, &status) || status.ExitCode() != receiverExitCode || !strings.Contains(string(raw), "receiver exit at "+point) {
					t.Fatalf("exit at %s: %v\n%s", point, err, raw)
				}
				committed := i
				if when == "after" {
					committed++
				}
				drained := committed > 0
				paid := max(0, committed-1)
				checkReceiverExit(t, root, records, end, drained, paid)
				t.Logf("before restart: drained=%v paid=%d", drained, paid)

				core, err := store.OpenExisting(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				recordInventory(t, core, "after-restart", receivedAt.Add(150*time.Minute))
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
				defer cancel()
				passes := 0
				var published, classified []int
				err = Serve(ctx, ServeOptions{Store: core, StateRoot: root, Home: home, SettleEvery: 500 * time.Millisecond,
					PrepareSources: func(ctx context.Context) (bool, error) {
						if ctx.Err() != nil {
							return false, ctx.Err()
						}
						passes++
						if passes == 5 {
							cancel()
							return false, ctx.Err()
						}
						return false, nil
					},
					Now: func() time.Time {
						if passes <= 1 {
							return receivedAt.Add(2 * time.Hour)
						}
						return receivedAt.Add(3 * time.Hour)
					},
					ClassifySessions: func(context.Context, *store.Store) error { classified = append(classified, passes); return nil },
					Published:        func() { published = append(published, passes) },
				})
				if err != nil {
					t.Fatal(err)
				}
				checkReceiverExit(t, root, records, end, true, 4)
				want := []int{1}
				if !drained {
					// Replayed on restart, mature on the second pass.
					want = []int{1, 2}
				}
				t.Logf("after restart: paid=4 classified=%v published=%v", classified, published)
				if passes != 5 || !slices.Equal(classified, want) || !slices.Equal(published, want) {
					t.Fatalf("passes=%d classified=%v published=%v want %v", passes, classified, published, want)
				}
			})
		}
	}
	if childPoint != "" {
		t.Fatal("unknown commit boundary")
	}
}

func prepareReceiverExit(t *testing.T, root, home string) ([]Record, store.TelemetryCursor) {
	t.Helper()
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	record := func(thread string, input, output int64) Record {
		zero := int64(0)
		return Record{Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: thread,
			Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5",
			RecordAt: "2026-10-29T11:00:00Z", ObservedAt: "2026-10-29T11:00:00Z", InputTokens: &input, OutputTokens: &output, CachedTokens: &zero}
	}
	records := []Record{record("background-exit", 40, 4)}
	sessions := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	for n := 60; n <= 61; n++ {
		thread := fmt.Sprintf("019a1234-abcd-7000-8000-%012d", n)
		data := fmt.Sprintf(`{"timestamp":"2026-10-29T07:00:00Z","type":"session_meta","payload":{"id":%[1]q,"session_id":%[1]q,"cwd":"/fixture"}}
{"timestamp":"2026-10-29T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
{"timestamp":"2026-10-29T08:00:00Z","type":"token_usage_record","payload":{"thread_id":%[1]q,"session_id":%[1]q,"turn_id":"t","response_id":"logged-%[2]d","model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}
`, thread, n)
		path := filepath.Join(sessions, "rollout-2026-10-29T07-00-00-"+thread+".jsonl")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		records = append(records, record(thread, 1000+int64(n), 1))
	}
	if _, err := usage.New(core, home).Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if got, err := core.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{Observation(r, "receiver", receivedAt)}, nil, nil); err != nil || got.Pending != 1 {
			t.Fatalf("stage %+v: %v", got, err)
		}
	}
	recordInventory(t, core, "before-exit", receivedAt.Add(time.Minute))
	if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	journal := &Journal{Dir: JournalDir(root), SegmentBytes: DefaultSegmentBytes, Cap: DefaultJournalCap, Retention: 7 * 24 * time.Hour, Now: func() time.Time { return receivedAt }}
	delivered := record("journal-exit", 33, 3)
	if err := journal.Append([]Record{delivered}); err != nil {
		t.Fatal(err)
	}
	batch, end, err := journal.ReadFrom(store.TelemetryCursor{}, 2)
	if err != nil || len(batch) != 1 || batch[0].Key() != delivered.Key() || end.Offset <= 0 {
		t.Fatalf("journal batch=%d end=%+v: %v", len(batch), end, err)
	}
	return append(records, delivered), end
}

// Verify the cursor, exact observation keys, payment prefix and the ledger
// independently, before allowing a new receiver to normalize or settle.
func checkReceiverExit(t *testing.T, root string, records []Record, end store.TelemetryCursor, drained bool, paid int) {
	t.Helper()
	db, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wantCursor := store.TelemetryCursor{}
	if drained {
		wantCursor = end
	}
	if pos, err := db.TelemetryCursorPosition(t.Context()); err != nil || pos != wantCursor {
		t.Fatalf("journal cursor=%+v want=%+v: %v", pos, wantCursor, err)
	}
	wantIn, wantOut := int64(1000), int64(10)
	for i, r := range records {
		state := "pending"
		if i == len(records)-1 && !drained {
			state = ""
		}
		if i < paid {
			state = "otel_owned"
			wantIn += *r.InputTokens
			wantOut += *r.OutputTokens
		}
		var got string
		var linked bool
		err = db.DB.QueryRowContext(t.Context(), `SELECT coalesce((SELECT state FROM telemetry_observations WHERE observation_key=?1),''),
    EXISTS(SELECT 1 FROM telemetry_contributions c JOIN usage_events e USING(event_key)
      WHERE c.observation_key=?1 AND e.session_id=?2 AND e.input_tokens=?3 AND e.output_tokens=?4)`, r.Key(), r.ThreadID, *r.InputTokens, *r.OutputTokens).Scan(&got, &linked)
		if err != nil || got != state || linked != (i < paid) {
			t.Fatalf("payment %d state=%q link=%t want state=%q paid=%d: %v", i, got, linked, state, paid, err)
		}
	}
	var in, out int64
	var links, events, added int
	var receipt bool
	err = db.DB.QueryRowContext(t.Context(), `SELECT sum(input_tokens),sum(output_tokens),count(*),
  (SELECT count(*) FROM telemetry_contributions),(SELECT added FROM codex_recount_state),
  EXISTS(SELECT 1 FROM settings WHERE key='telemetry.receiver.last_commit' AND value<>'') FROM usage_events`).Scan(&in, &out, &events, &links, &added, &receipt)
	if err != nil || in != wantIn || out != wantOut || events != 2+paid || links != paid || added != min(2, max(0, paid-1)) || receipt != (paid > 0) {
		t.Fatalf("ledger input/output=%d/%d want=%d/%d events=%d links=%d paid=%d added=%d receipt=%t: %v", in, out, wantIn, wantOut, events, links, paid, added, receipt, err)
	}
}
