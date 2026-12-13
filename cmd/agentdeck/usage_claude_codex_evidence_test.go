package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// An old native Codex response in the same window has neither facts nor a
// peer that could prove it. The Claude report does not depend on it and
// keeps its exact usage; every report that includes Codex still refuses.
func TestUsageStatsClaudeIgnoresUnprovableCodexEvidence(t *testing.T) {
	useUTCDisplayClock(t)
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	service := usage.New(database, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC) }
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES ('claude-call','claude','session','claude-call','2026-07-20T01:00:00Z','claude-haiku-4.5',1000,10,'fixture',0);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES ('claude','session','2026-07-20T01:00:00Z','2026-07-20T01:00:00Z');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES ('codex:response:feedface:execution:thread','codex','thread','turn','2026-07-20T00:30:00Z','gpt-5.4',200,10,'/history/rollout.jsonl',7);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES ('codex','thread','2026-07-20T00:30:00Z','2026-07-20T00:30:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	window := []string{"--state-dir", state, "--format", "json", "usage", "stats", "--no-scan", "--from", "2026-07-20", "--to", "2026-07-20"}

	var encoded bytes.Buffer
	if err = run(append(window, "--client", "claude"), bytes.NewReader(nil), &encoded); err != nil {
		t.Fatalf("usage stats --client claude: %v", err)
	}
	var envelope struct {
		Data usage.StatsReport `json:"data"`
	}
	if err = json.Unmarshal(encoded.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	totals := envelope.Data.Totals
	if totals.InputTokens != 1000 || totals.OutputTokens != 10 || totals.Events != 1 || totals.Pricing == nil {
		t.Fatalf("claude stats = %s", encoded.String())
	}
	if status, _, cost := totals.Pricing.DisplayAPI(); status != "complete" || cost == "" {
		t.Fatalf("claude pricing = %s %s", status, cost)
	}
	var text bytes.Buffer
	if err = run([]string{"--state-dir", state, "usage", "stats", "--no-scan", "--client", "claude", "--from", "2026-07-20", "--to", "2026-07-20"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("usage stats --client claude text: %v", err)
	}

	for _, args := range [][]string{
		window,
		append(append([]string{}, window...), "--client", "codex"),
		{"--state-dir", state, "--format", "json", "usage", "summary", "--no-scan"},
	} {
		if err := run(args, bytes.NewReader(nil), io.Discard); err == nil || !strings.Contains(err.Error(), "invalid Codex response evidence") {
			t.Errorf("%v admitted unprovable Codex evidence: %v", args[3:], err)
		}
	}
}
