package scanruntime

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Every entry that settles telemetry also reviews threads whose observations
// an earlier version settled because of the transcript. No source changes and
// nothing new arrives in between, and no observation is pending.
func TestEverySettlementEntryRecounts(t *testing.T) {
	const thread = "019a1234-abcd-7000-8000-000000000009"
	for _, entry := range []string{"round", "serving round", "projection", "reconciler", "receiver", "receiver without an inventory"} {
		t.Run(entry, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			home := t.TempDir()
			t.Setenv("HOME", home)
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			at := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339Nano) }
			path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+thread+".jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":"logged","model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}
`, at(6*time.Hour), thread, thread, at(6*time.Hour), at(5*time.Hour), thread, thread)
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			round := func(serving bool) error {
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return now.Local() }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err == nil && result.Usage.State != "completed" {
					err = fmt.Errorf("round %+v", result.Usage)
				}
				return err
			}
			if err := round(entry == "serving round"); err != nil {
				t.Fatal(err)
			}
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := core.DB.Exec(query, args...); err != nil {
					t.Fatal(err)
				}
			}
			var records []store.TelemetryObservation
			for i, input := range []int64{500, 1000} { // The first one is the logged response.
				output := input / 100
				records = append(records, telemetry.Observation(telemetry.Record{
					Producer: "codex-app-server", ProducerVersion: "0.169.0", Originator: "T3_Code", RequestID: fmt.Sprint(i),
					Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5",
					RecordAt: at(5*time.Hour - time.Duration(i)*2*time.Hour), ObservedAt: at(5*time.Hour - time.Duration(i)*2*time.Hour), InputTokens: &input, OutputTokens: &output,
				}, "receiver", now.Add(-time.Hour)))
			}
			if _, err := core.ApplyTelemetryObservations(ctx, records, nil, nil); err != nil {
				t.Fatal(err)
			}
			exec(`UPDATE telemetry_observations SET state='jsonl_owned',reason='jsonl_overlap_suppressed'`)
			exec(`DELETE FROM codex_recount_threads`)
			exec(`UPDATE codex_recount_state SET seeded=0,seed_cursor=0`)
			if entry == "receiver" { // Nothing in the database is later than the telemetry.
				exec(`UPDATE inventory_runs SET captured_at=?`, at(2*time.Hour))
			}
			switch entry {
			case "round", "serving round":
				err = round(entry == "serving round")
			case "projection":
				var index *store.Store
				if index, err = store.OpenSessions(ctx, root); err != nil {
					t.Fatal(err)
				}
				defer index.Close()
				var changed bool
				if changed, err = telemetry.SettleAndProject(ctx, core, index, now, usage.New(core, home).PrepareSourceIdentities); !changed {
					t.Fatalf("no change was reported: %v", err)
				}
			case "reconciler":
				projected := 0
				reconciler := &telemetry.Reconciler{Store: core, Now: func() time.Time { return now },
					SessionsChanged: func(context.Context) error { projected++; return nil }}
				var result store.TelemetrySettleResult
				if result, err = reconciler.Settle(ctx); !result.Changed || result.Owned != 1 || projected != 1 {
					t.Fatalf("settled %+v, projected %d", result, projected)
				}
			default:
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port := listener.Addr().(*net.TCPAddr).Port
				listener.Close()
				if err := telemetry.SaveConfig(root, telemetry.Config{Enabled: true, Port: port, RetentionDays: 7}); err != nil {
					t.Fatal(err)
				}
				serve, stop := context.WithCancel(ctx)
				inventories, published, done := make(chan struct{}, 8), make(chan struct{}, 8), make(chan error, 1)
				go func() {
					done <- telemetry.Serve(serve, telemetry.ServeOptions{StateRoot: root, Home: home, Store: core, SettleEvery: 50 * time.Millisecond,
						Published: func() { published <- struct{}{} },
						Inventory: func(context.Context) error { inventories <- struct{}{}; return round(false) }})
				}()
				select {
				case <-published:
				case <-ctx.Done():
					t.Error("nothing was published")
				}
				stop()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if asked := len(inventories); asked > 1 || (asked == 1) != (entry == "receiver") {
					t.Fatalf("asked for %d inventories", asked)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			var tokens, events int
			if err := core.DB.QueryRow(`SELECT sum(input_tokens),count(*) FROM usage_events`).Scan(&tokens, &events); err != nil || tokens != 1500 || events != 2 {
				t.Fatalf("tokens=%d events=%d err=%v", tokens, events, err)
			}
			status, err := core.CodexRecountStatus(ctx, time.Now())
			if err != nil || status.State != "complete" || status.AddedRequests != 1 {
				t.Fatalf("status=%+v err=%v", status, err)
			}
		})
	}
}
