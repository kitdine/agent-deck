package telemetry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Run a real scan on a second handle after the payment commits but before its
// acknowledgement is lost. The next pass must refresh even though the original
// contribution is gone. A later, unrelated payment must also be settled.
func TestReceiverContinuesAfterTakeover(t *testing.T) {
	for _, mode := range []string{"ordinary", "recount", "epoch_changed", "other_writer"} {
		t.Run(mode, func(t *testing.T) {
			core, root := openStore(t)
			other, err := store.Open(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			home := t.TempDir()
			const thread = "019a1234-abcd-7000-8000-000000000009"
			now := receivedAt.Add(time.Hour)
			if mode == "ordinary" {
				input, output, cached := int64(1000), int64(1), int64(0)
				record := Record{Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: "request", ResponseID: "late", Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5", RecordAt: "2026-10-29T11:00:00Z", ObservedAt: "2026-10-29T11:00:00Z", InputTokens: &input, OutputTokens: &output, CachedTokens: &cached}
				if applied, err := core.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{Observation(record, "receiver", receivedAt)}, nil, nil); err != nil || applied.Pending != 1 {
					t.Fatalf("apply %+v %v", applied, err)
				}
				recordInventory(t, core, "receipt-after", receivedAt.Add(time.Minute))
			} else {
				stageReceiptPayment(t, core, home, false)
			}
			if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
				t.Fatal(err)
			}
			read := func(input, output, events, links int) {
				t.Helper()
				var in, out, n, c, duplicates int
				err := other.DB.QueryRow(`SELECT sum(input_tokens),sum(output_tokens),count(*),
     (SELECT count(*) FROM telemetry_contributions),
     (SELECT count(*) FROM (SELECT 1 FROM usage_events GROUP BY session_id,input_tokens,output_tokens HAVING count(*)>1))
     FROM usage_events`).Scan(&in, &out, &n, &c, &duplicates)
				if err != nil || in != input || out != output || n != events || c != links || duplicates != 0 {
					t.Fatalf("ledger %d/%d events=%d links=%d duplicates=%d err=%v", in, out, n, c, duplicates, err)
				}
			}
			baseIn, baseOut, events, links := 1500, 6, 2, 1
			if mode == "ordinary" {
				baseIn, baseOut, events = 1000, 1, 1
			}
			c := loseCommitReply(t, core, root)
			c.afterCommit = func() {
				read(baseIn, baseOut, events, links)
				switch mode {
				case "epoch_changed":
					if err := other.MintDerivedSnapshotEpoch(t.Context()); err != nil {
						t.Fatal(err)
					}
				case "other_writer":
					importRecords(t, other, exportBody(codexResource, completed("other-payment", "23", "3")))
					writer := Reconciler{Store: other, Journal: &Journal{}, Now: func() time.Time { return now }}
					if got, err := writer.Settle(t.Context()); err != nil || got.Owned != 1 {
						t.Fatalf("other writer %+v %v", got, err)
					}
					baseIn, baseOut, events, links = baseIn+23, baseOut+3, events+1, links+1
				default:
					path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-29T07-00-00-"+thread+".jsonl")
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					content := ""
					if mode == "ordinary" {
						content = fmt.Sprintf(`{"timestamp":"2026-10-29T07:00:00Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":"2026-10-29T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
`, thread, thread)
					}
					content += fmt.Sprintf(`{"timestamp":"2026-10-29T11:00:00Z","type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":"late","model":"gpt-5","usage":{"input_tokens":1000,"output_tokens":1,"total_tokens":1001}}}
`, thread, thread)
					file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
					if err != nil {
						t.Fatal(err)
					}
					_, err = file.WriteString(content)
					closeErr := file.Close()
					if err != nil || closeErr != nil {
						t.Fatalf("write=%v close=%v", err, closeErr)
					}
					if _, err := usage.New(other, home).Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
					links = 0
				}
				read(baseIn, baseOut, events, links)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			var classified, published []int
			pass := 0
			err = Serve(ctx, ServeOptions{StateRoot: root, Home: home, Store: core, SettleEvery: 500 * time.Millisecond,
				Now: func() time.Time {
					if pass <= 1 {
						return receivedAt.Add(2 * time.Minute)
					}
					return now
				},
				PrepareSources: func(ctx context.Context) (bool, error) {
					if ctx.Err() != nil {
						return false, ctx.Err()
					}
					pass++
					switch pass {
					case 3:
						c.check(t, false)
						read(baseIn, baseOut, events, links)
					case 4:
						read(baseIn, baseOut, events, links)
						importRecords(t, other, exportBody(codexResource, completed("unrelated-payment", "77", "7")))
					case 6:
						cancel()
						return false, ctx.Err()
					}
					return false, nil
				},
				ClassifySessions: func(context.Context, *store.Store) error { classified = append(classified, pass); return nil },
				Published:        func() { published = append(published, pass) },
			})
			t.Logf("prepared=%d classified=%v Published=%v", pass, classified, published)
			if err != nil || pass != 6 || !slices.Equal(classified, []int{1, 3, 4}) || !slices.Equal(published, []int{1, 3, 4}) {
				t.Fatalf("incorrect recovery: %v", err)
			}
			read(baseIn+77, baseOut+7, events+1, links+1)
		})
	}
}
