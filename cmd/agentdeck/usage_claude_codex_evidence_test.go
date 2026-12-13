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
	state := unprovableCodexState(t)
	window := []string{"--state-dir", state, "--format", "json", "usage", "stats", "--no-scan", "--from", "2026-07-20", "--to", "2026-07-20"}

	var encoded bytes.Buffer
	if err := run(append(window, "--client", "claude"), bytes.NewReader(nil), &encoded); err != nil {
		t.Fatalf("usage stats --client claude: %v", err)
	}
	var envelope struct {
		Data usage.StatsReport `json:"data"`
	}
	if err := json.Unmarshal(encoded.Bytes(), &envelope); err != nil {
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
	if err := run([]string{"--state-dir", state, "usage", "stats", "--no-scan", "--client", "claude", "--from", "2026-07-20", "--to", "2026-07-20"}, bytes.NewReader(nil), &text); err != nil {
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

// `--period all` keeps one start for every client filter: the earlier of the
// first occurrence and the first classified work signal across all clients.
// A report restricted to another client reads that start from the stored rows,
// so the unprovable Codex response neither refuses it nor moves it; here it
// is that very response, half an hour before the only Claude call. A report
// that includes Codex still starts from the projection and refuses.
func TestUsagePeriodAllNonCodexStartIgnoresUnprovableCodexEvidence(t *testing.T) {
	useUTCDisplayClock(t)
	ctx := context.Background()
	state := unprovableCodexState(t)
	stats := func(t *testing.T, client string) usage.StatsReport {
		t.Helper()
		var encoded bytes.Buffer
		if err := run([]string{"--state-dir", state, "--format", "json", "usage", "stats", "--no-scan", "--client", client, "--period", "all"}, bytes.NewReader(nil), &encoded); err != nil {
			t.Fatalf("usage stats --client %s --period all: %v", client, err)
		}
		var envelope struct {
			Data usage.StatsReport `json:"data"`
		}
		if err := json.Unmarshal(encoded.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}
	claude := stats(t, "claude")
	if claude.Range.From != "2026-07-20T00:30:00Z" {
		t.Errorf("claude --period all starts at %s, want the stored all-client first occurrence 2026-07-20T00:30:00Z", claude.Range.From)
	}
	if totals := claude.Totals; totals.InputTokens != 1000 || totals.OutputTokens != 10 || totals.Events != 1 {
		t.Errorf("claude --period all totals = %+v", totals)
	}
	// An antigravity report with no rows of its own has the same start.
	if other := stats(t, "antigravity"); other.Range.From != claude.Range.From || other.Totals.Events != 0 {
		t.Errorf("antigravity --period all = %+v from %s", other.Totals, other.Range.From)
	}

	// The `usage signals` start comes from the same resolver over the
	// service, which its command reads; its output carries no range.
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	service := usage.New(database, "")
	for _, client := range []string{"claude", "antigravity"} {
		from, _, err := resolveUsageRange(ctx, service, "all", client, "", "", time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC), time.UTC)
		if err != nil || !from.Equal(time.Date(2026, 7, 20, 0, 30, 0, 0, time.UTC)) {
			t.Errorf("usage signals --client %s --period all starts at %v: %v", client, from, err)
		}
	}
	for _, client := range []string{"", "codex"} {
		if _, _, err := resolveUsageRange(ctx, service, "all", client, "", "", time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC), time.UTC); err == nil || !strings.Contains(err.Error(), "invalid Codex response evidence") {
			t.Errorf("--client %q --period all start admitted unprovable Codex evidence: %v", client, err)
		}
	}
	// A classified signal of any client still moves the shared start.
	if _, err = database.Exec(ctx, `INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,source_path)
VALUES ('codex','thread',1,'2026-07-20T00:10:00Z','classified','default_work','/history/rollout.jsonl')`); err != nil {
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	if got := stats(t, "claude").Range.From; got != "2026-07-20T00:10:00Z" {
		t.Errorf("claude --period all starts at %s, want the classified Codex signal 2026-07-20T00:10:00Z", got)
	}

	var signals bytes.Buffer
	if err = run([]string{"--state-dir", state, "--format", "json", "usage", "signals", "--client", "claude", "--period", "all"}, bytes.NewReader(nil), &signals); err != nil {
		t.Fatalf("usage signals --client claude --period all: %v", err)
	}
	var signalEnvelope struct {
		Data usage.SignalReport `json:"data"`
	}
	if err = json.Unmarshal(signals.Bytes(), &signalEnvelope); err != nil {
		t.Fatal(err)
	}
	if signalEnvelope.Data.Period != "all" || signalEnvelope.Data.Client != "claude" || signalEnvelope.Data.Activity == nil {
		t.Errorf("usage signals --client claude --period all = %s", signals.String())
	}

	base := []string{"--state-dir", state, "--format", "json", "usage"}
	for _, args := range [][]string{
		{"stats", "--no-scan", "--period", "all"},
		{"stats", "--no-scan", "--client", "codex", "--period", "all"},
		{"signals", "--period", "all"},
		{"signals", "--client", "codex", "--period", "all"},
	} {
		if err := run(append(append([]string{}, base...), args...), bytes.NewReader(nil), io.Discard); err == nil || !strings.Contains(err.Error(), "invalid Codex response evidence") {
			t.Errorf("usage %v admitted unprovable Codex evidence: %v", args, err)
		}
	}
}

// Workflow and Tooling signals never read response evidence, but a `--period
// all` start for Codex or every client comes from the projection. The same
// state that answers a workflow selection for its default or an explicit
// period refuses it for `all`, until the start stops depending on Codex.
func TestUsageSignalsWorkflowPeriodAllStillRefusesUnprovableCodexEvidence(t *testing.T) {
	useUTCDisplayClock(t)
	state := unprovableCodexState(t)
	signals := func(args ...string) error {
		return run(append([]string{"--state-dir", state, "--format", "json", "usage", "signals"}, args...), bytes.NewReader(nil), io.Discard)
	}
	for _, scope := range [][]string{{"--client", "codex"}, {}} {
		for _, kind := range []string{"workflow", "tooling"} {
			base := append(append([]string{}, scope...), "--kind", kind)
			for _, period := range [][]string{{}, {"--period", "30d"}} {
				if err := signals(append(append([]string{}, base...), period...)...); err != nil {
					t.Errorf("usage signals %v %v: %v", base, period, err)
				}
			}
			if err := signals(append(append([]string{}, base...), "--period", "all")...); err == nil || !strings.Contains(err.Error(), "invalid Codex response evidence") {
				t.Errorf("usage signals %v --period all admitted unprovable Codex evidence: %v", base, err)
			}
		}
	}
}

// unprovableCodexState holds one Claude call and, half an hour earlier in the
// same window, an old native Codex response with neither facts nor a peer
// that could prove it.
func unprovableCodexState(t *testing.T) string {
	t.Helper()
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
	return state
}
