package telemetry_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

// A thread the recount cannot decide is reviewed again at least every ten
// minutes. The next review must leave the published snapshot current.
func TestReceiverUnchangedReviewPreservesPublishedSnapshot(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := filepath.Join(home, ".agentdeck")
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
	const thread = "019a1234-abcd-7000-8000-000000000790"
	received := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	now := received.Add(time.Hour)
	path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-29T07-00-00-"+thread+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	line := func(at, response string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":%q,"model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}`+"\n", at, thread, thread, response)
	}
	content := fmt.Sprintf(`{"timestamp":"2026-10-29T07:00:00Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":"2026-10-29T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
`, thread, thread) + line("2026-10-29T11:00:00Z", "one")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := usage.New(core, home).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	n, out := int64(500), int64(5)
	for _, request := range []string{"a", "b"} {
		at := map[string]string{"a": "2026-10-29T11:00:00Z", "b": "2026-10-29T11:20:00Z"}[request]
		rec := telemetry.Record{Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: request, Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5", RecordAt: at, ObservedAt: at, InputTokens: &n, OutputTokens: &out}
		if _, err := core.ApplyTelemetryObservations(ctx, []store.TelemetryObservation{telemetry.Observation(rec, "receiver", received)}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	notified := 0
	r := &telemetry.Reconciler{Store: core, Journal: &telemetry.Journal{}, Now: func() time.Time { return now }, RefreshSessions: true,
		SessionsChanged: func(context.Context) error { notified++; return nil }}
	state := func(label string) (due, revision int64) {
		var tokens int64
		var order string
		if err := core.DB.QueryRow(`SELECT (SELECT revision FROM serving_generation),(SELECT sum(input_tokens) FROM usage_events),json_array(wanted,done,more,tries,due_ms,hold),COALESCE(due_ms,0) FROM codex_recount_threads WHERE thread=?`, thread).Scan(&revision, &tokens, &order, &due); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: revision=%d input=%d order=%s refreshes=%d", label, revision, tokens, order, notified)
		return due, revision
	}
	for range 3 {
		if _, err := r.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	due, original := state("settled")
	service := desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }, Location: time.UTC,
		RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails { return doctor.RegistrationDetails{} }}
	// Publishing and reading both check identity. This is a freshness test,
	// independent of the App's startup deadline.
	servingCtx := store.WithServingIdentityBudget(ctx, time.Minute)
	if _, err := service.PublishServingSnapshot(servingCtx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}, false); err != nil {
		t.Fatal(err)
	}
	read := func(label string) string {
		snapshot, err := service.ReadServingSnapshot(servingCtx)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: freshness=%s", label, snapshot.Header.Freshness)
		return snapshot.Header.Freshness
	}
	if first := read("published"); first != "current" {
		t.Fatalf("publication starts %s", first)
	}
	if due <= now.UnixMilli() {
		t.Fatalf("expected a future review, due=%d", due)
	}
	now = now.Add(11 * time.Minute)
	if due > now.UnixMilli() {
		t.Fatalf("review not due at %v", now)
	}
	before := notified
	got, err := r.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next, rev := state("reviewed again")
	if got.Changed || notified != before || next <= due || rev != original {
		t.Errorf("review changed=%v callbacks=%d due=%d -> %d revision=%d -> %d", got.Changed, notified-before, due, next, original, rev)
	}
	if after := read("after unchanged review"); after != "current" {
		t.Errorf("snapshot became %s", after)
	}
}
