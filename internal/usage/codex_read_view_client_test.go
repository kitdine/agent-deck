package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// A read restricted to another client never depends on Codex evidence. The
// same snapshot holds a native Codex response whose facts are gone and that
// no peer can prove, inside the very window being read. Claude reads return
// exactly what they returned before the loss; every read that can observe a
// Codex row still refuses.
func TestNonCodexReadsIgnoreUnprovableCodexEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	s := codexTreeService(t)
	writeGuardianDispute(t, s)
	writeSource(t, filepath.Join(s.Home, ".claude", "projects", "fixture", "session.jsonl"),
		`{"type":"user","timestamp":"`+treeAt+`","sessionId":"session","message":{"role":"user","content":"go"}}`,
		`{"type":"assistant","timestamp":"`+treeLater+`","sessionId":"session","message":{"role":"assistant","id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1}}}`)
	scanFacts(t, s)
	from, to := pricingTime(treeAt).Add(-24*time.Hour), pricingTime(treeLater).Add(24*time.Hour)
	stats := StatsOptions{From: from, To: to, GroupBy: "day", Metric: "tokens", Location: time.UTC}

	type claudeReads struct {
		Stats, ReportStats StatsReport
		ReportSignals      SignalReport
		Signals            SignalReport
		Batch              []SignalReport
		Rows               SessionRows
		Summary            SessionSummary
		Invocations        []SessionInvocation
		Prices             []InvocationPricing
	}
	claude := func(t *testing.T) (out claudeReads) {
		t.Helper()
		options := stats
		options.Client = "claude"
		var err error
		if out.Stats, err = s.readStats(ctx, options, 0); err != nil {
			t.Fatalf("usage stats --client claude: %v", err)
		}
		signals := SignalOptions{From: from, To: to, Client: "claude", IncludeSub: true}
		// The CLI report: stats, its session-scope signals and coverage.
		if err = s.ReadReport(ctx, s.now(), &options, func(r *ReportSnapshot) error {
			if out.ReportStats, err = r.Stats(ctx, options); err != nil {
				return err
			}
			if out.ReportSignals, err = r.Signals(ctx, signals); err != nil {
				return err
			}
			if out.Batch, err = r.SignalsBatch(ctx, []SignalOptions{signals}); err != nil {
				return err
			}
			_, err = r.SourceCoverage(ctx)
			return err
		}); err != nil {
			t.Fatalf("claude report snapshot: %v", err)
		}
		if out.Signals, err = s.Signals(ctx, signals); err != nil {
			t.Fatalf("usage signals --client claude: %v", err)
		}
		if out.Rows, err = s.ReadSessionRows(ctx, SessionRowsOptions{Client: "claude", From: from, To: to}); err != nil {
			t.Fatalf("claude session rows: %v", err)
		}
		if out.Summary, out.Invocations, _, err = s.SessionUsagePage(ctx, "claude", "session", 1, 10, true); err != nil {
			t.Fatalf("session show --tokens (claude): %v", err)
		}
		priced, err := s.PriceInvocations(ctx, InvocationPricingFilter{Client: "claude"})
		if err != nil {
			t.Fatalf("claude invocation pricing: %v", err)
		}
		out.Prices = priced.Invocations
		return out
	}
	before := claude(t)
	if before.Stats.Totals.InputTokens != 10 || before.Stats.Totals.OutputTokens != 1 || before.Stats.Totals.Events != 1 ||
		len(before.Rows.Sessions) != 1 || len(before.Invocations) != 1 || len(before.Prices) != 1 {
		t.Fatalf("claude baseline: %+v %+v %+v %+v", before.Stats.Totals, before.Rows.Sessions, before.Invocations, before.Prices)
	}
	// Codex reads succeed on intact evidence, so the refusals below are
	// caused by the loss and not by the fixture.
	if _, err := s.readStats(ctx, stats, 0); err != nil {
		t.Fatalf("intact all-client stats: %v", err)
	}

	result, err := s.Store.DB.ExecContext(ctx, `DELETE FROM usage_request_facts WHERE event_key GLOB 'codex:response:*'`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		t.Fatal("fixture has no native Codex response facts")
	}

	after := claude(t)
	want, _ := json.Marshal(before)
	got, _ := json.Marshal(after)
	if string(want) != string(got) {
		t.Fatalf("claude reads changed with unrelated Codex evidence\nbefore %s\nafter  %s", want, got)
	}

	codexStats := stats
	codexStats.Client = "codex"
	refuse := map[string]func() error{
		"usage stats":                func() error { _, err := s.readStats(ctx, stats, 0); return err },
		"usage stats --client codex": func() error { _, err := s.readStats(ctx, codexStats, 0); return err },
		"usage summary":              func() error { _, err := s.SummaryRange(ctx, from, to); return err },
		"earliest event (period all)": func() error {
			_, err := s.EarliestEventAt(ctx)
			return err
		},
		"usage sessions": func() error { _, err := s.ReadSessionRows(ctx, SessionRowsOptions{}); return err },
		"session show --tokens (codex)": func() error {
			_, _, _, err := s.SessionUsagePage(ctx, "codex", treeChild, 1, 10, true)
			return err
		},
		"usage signals": func() error {
			_, err := s.Signals(ctx, SignalOptions{From: from, To: to, IncludeSub: true})
			return err
		},
		"all-client pricing": func() error { _, err := s.PriceInvocations(ctx, InvocationPricingFilter{}); return err },
		"desktop presentation": func() error {
			return s.ReadPresentation(ctx, s.now(), time.UTC, false, false, func(*ReportSnapshot, PresentationReport) error { return nil })
		},
		"claude report then codex in one snapshot": func() error {
			return s.ReadReport(ctx, s.now(), &StatsOptions{Client: "claude"}, func(r *ReportSnapshot) error {
				options := stats
				options.Client = "claude"
				if _, err := r.Stats(ctx, options); err != nil {
					t.Fatalf("claude stats in a shared snapshot: %v", err)
				}
				_, err := r.Stats(ctx, codexStats)
				return err
			})
		},
	}
	for name, read := range refuse {
		if err := read(); !errors.Is(err, errCodexEvidence) {
			t.Errorf("%s admitted unprovable Codex evidence: %v", name, err)
		}
	}
}

// unprovableCodexFixture is the dispute fixture beside one Claude session,
// both on the tree day, with a window that holds them.
func unprovableCodexFixture(t *testing.T) (*Service, time.Time, time.Time) {
	t.Helper()
	s := codexTreeService(t)
	writeGuardianDispute(t, s)
	writeSource(t, filepath.Join(s.Home, ".claude", "projects", "fixture", "session.jsonl"),
		`{"type":"user","timestamp":"`+treeAt+`","sessionId":"session","message":{"role":"user","content":"go"}}`,
		`{"type":"assistant","timestamp":"`+treeLater+`","sessionId":"session","message":{"role":"assistant","id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1}}}`)
	scanFacts(t, s)
	return s, pricingTime(treeAt).Add(-24 * time.Hour), pricingTime(treeLater).Add(24 * time.Hour)
}

// loseCodexFacts removes every native Codex response fact; no peer can
// prove those responses again.
func loseCodexFacts(t *testing.T, s *Service) {
	t.Helper()
	result, err := s.Store.DB.ExecContext(t.Context(), `DELETE FROM usage_request_facts WHERE event_key GLOB 'codex:response:*'`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		t.Fatal("fixture has no native Codex response facts")
	}
}

// The invocation-only and summary-only session reads count and page a
// Codex session without the summary visit that U1 relies on. On evidence
// that cannot be proven each must refuse, never report a guessed zero.
func TestCodexSessionReadsRefuseUnprovableEvidence(t *testing.T) {
	ctx := t.Context()
	s, _, _ := unprovableCodexFixture(t)
	rows, page, err := s.SessionInvocations(ctx, "codex", treeChild, 1, 10, true)
	if err != nil || page.Total == 0 || len(rows) == 0 {
		t.Fatalf("intact Codex invocations: rows=%d total=%d err=%v", len(rows), page.Total, err)
	}
	loseCodexFacts(t, s)
	for _, read := range []struct {
		name        string
		id          string
		limit       int
		all         bool
		summaryOnly bool
	}{
		{name: "invocations", id: treeChild, limit: 10, all: true},
		{name: "one invocation page", id: treeChild, limit: 1},
		{name: "invocations of the requester", id: treeParent, limit: 10, all: true},
		{name: "invocations of an absent session", id: "no-such-session", limit: 10, all: true},
		{name: "summary", id: treeChild, summaryOnly: true},
	} {
		if read.summaryOnly {
			if summary, err := s.SessionUsageSummary(ctx, "codex", read.id); !errors.Is(err, errCodexEvidence) {
				t.Errorf("%s admitted unprovable Codex evidence: %+v %v", read.name, summary, err)
			}
			continue
		}
		if rows, page, err := s.SessionInvocations(ctx, "codex", read.id, 1, read.limit, read.all); !errors.Is(err, errCodexEvidence) {
			t.Errorf("%s admitted unprovable Codex evidence: rows=%d total=%d err=%v", read.name, len(rows), page.Total, err)
		}
	}
	if _, _, err := s.SessionInvocations(ctx, "claude", "session", 1, 10, true); err != nil {
		t.Errorf("claude invocations: %v", err)
	}
}

// Within one snapshot a Claude read neither depends on nor changes with an
// earlier Codex read: after a full projection it equals the standalone read,
// and after a refused projection it still succeeds while every later Codex
// read keeps refusing. The `all` start of a Claude report stays readable.
func TestNonCodexReadsAcrossCodexOutcomesInOneSnapshot(t *testing.T) {
	ctx := t.Context()
	s, from, to := unprovableCodexFixture(t)
	all := StatsOptions{From: from, To: to, GroupBy: "day", Metric: "tokens", Location: time.UTC}
	claude, codex := all, all
	claude.Client, codex.Client = "claude", "codex"
	standalone, err := s.readStats(ctx, claude, 0)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(standalone)
	physical, err := s.EarliestEventAtFor(ctx, "claude")
	if err != nil || physical == nil {
		t.Fatalf("claude all start: %v %v", physical, err)
	}

	if err := s.ReadReport(ctx, s.now(), nil, func(r *ReportSnapshot) error {
		if _, err := r.Stats(ctx, all); err != nil {
			return err
		}
		got, err := r.Stats(ctx, claude)
		if err != nil {
			return err
		}
		if encoded, _ := json.Marshal(got); string(encoded) != string(want) {
			t.Errorf("claude after the full projection differs\nwant %s\ngot  %s", want, encoded)
		}
		start, err := r.EarliestEventAtFor(ctx, "claude")
		if err != nil || start == nil || !start.Equal(*physical) {
			t.Errorf("claude all start after the full projection = %v %v, want %v", start, err, physical)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	loseCodexFacts(t, s)
	if err := s.ReadReport(ctx, s.now(), nil, func(r *ReportSnapshot) error {
		if _, err := r.Stats(ctx, codex); !errors.Is(err, errCodexEvidence) {
			t.Errorf("first Codex read: %v", err)
		}
		got, err := r.Stats(ctx, claude)
		if err != nil {
			t.Errorf("claude after a refused Codex read: %v", err)
		} else if encoded, _ := json.Marshal(got); string(encoded) != string(want) {
			t.Errorf("claude after a refused Codex read differs\nwant %s\ngot  %s", want, encoded)
		}
		if start, err := r.EarliestEventAtFor(ctx, "claude"); err != nil || start == nil || !start.Equal(*physical) {
			t.Errorf("claude all start after a refused Codex read = %v %v, want %v", start, err, physical)
		}
		for name, read := range map[string]func() error{
			"second Codex read":       func() error { _, err := r.Stats(ctx, codex); return err },
			"all-client read":         func() error { _, err := r.Stats(ctx, all); return err },
			"all-client start":        func() error { _, err := r.EarliestEventAtFor(ctx, ""); return err },
			"Codex start":             func() error { _, err := r.EarliestEventAtFor(ctx, "codex"); return err },
			"all-client summary":      func() error { _, err := r.SummaryRange(ctx, from, to); return err },
			"projected earliest only": func() error { _, err := r.EarliestEventAt(ctx); return err },
		} {
			if err := read(); !errors.Is(err, errCodexEvidence) {
				t.Errorf("%s admitted unprovable Codex evidence: %v", name, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The physical `all` start orders a second the way the projected read does:
// whole seconds sort among their fractions by the time they denote, not by
// the trailing Z. The first stored second here holds a fraction on either
// side of its whole-second row, so a plain text order would start later than
// the row it must not drop.
func TestEarliestPhysicalOccurrenceOrdersFractionsWithinOneSecond(t *testing.T) {
	ctx := t.Context()
	s := codexTreeService(t)
	for i, at := range []string{"2026-07-20T00:30:00.5Z", "2026-07-20T00:30:00Z", "2026-07-20T00:30:00.25Z", "2026-07-20T00:31:00Z"} {
		identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
VALUES(?, 'claude', 'session', ?, ?, 'claude-opus', 10, 1, 'fixture', ?)`, fmt.Sprintf("claude:row-%d", i), fmt.Sprintf("m%d", i), at, i)
	}
	want := time.Date(2026, 7, 20, 0, 30, 0, 0, time.UTC)
	if err := s.ReadReport(ctx, s.now(), nil, func(r *ReportSnapshot) error {
		physical, err := r.EarliestEventAtFor(ctx, "claude")
		if err != nil || physical == nil || !physical.Equal(want) {
			t.Errorf("physical start = %v %v, want the whole second %v", physical, err, want)
		}
		projected, err := r.EarliestEventAt(ctx)
		if err != nil || projected == nil || !projected.Equal(want) {
			t.Errorf("projected start = %v %v, want %v", projected, err, want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Desktop partitions cover every client. A window whose only partition is
// Claude's still consumes the full projection, which could move a Codex
// response into it, so the incremental read refuses exactly as the full
// oracle does instead of reading the Claude partition alone.
func TestIncrementalPresentationWithoutCodexPartitionRefusesUnprovableEvidence(t *testing.T) {
	ctx := t.Context()
	s, _, _ := unprovableCodexFixture(t)
	const later = "2026-11-20T03:00:00Z"
	writeSource(t, filepath.Join(s.Home, ".claude", "projects", "fixture", "later.jsonl"),
		`{"type":"user","timestamp":"`+later+`","sessionId":"later","message":{"role":"user","content":"go"}}`,
		`{"type":"assistant","timestamp":"`+later+`","sessionId":"later","message":{"role":"assistant","id":"m2","model":"claude-opus","usage":{"input_tokens":7,"output_tokens":1}}}`)
	scanFacts(t, s)
	now := pricingTime(later).Add(time.Hour)
	partitions, err := s.Store.UsagePartitions(ctx, pricingTime(later).Truncate(24*time.Hour), pricingTime(later).Truncate(24*time.Hour).AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range partitions {
		if p.Client == "codex" {
			t.Fatalf("the window holds a Codex partition: %+v", p)
		}
	}
	if len(partitions) == 0 {
		t.Fatal("the window holds no partition")
	}
	var available bool
	if err := s.ReadPresentation(ctx, now, time.UTC, true, true, func(_ *ReportSnapshot, report PresentationReport) error {
		available = report.Available
		return nil
	}); err != nil || !available {
		t.Fatalf("intact incremental presentation: available=%v err=%v", available, err)
	}
	loseCodexFacts(t, s)
	for _, incremental := range []bool{true, false} {
		err := s.ReadPresentation(ctx, now, time.UTC, true, incremental, func(*ReportSnapshot, PresentationReport) error { return nil })
		if !errors.Is(err, errCodexEvidence) {
			t.Errorf("presentation (incremental=%v) of a Claude-only window admitted unprovable Codex evidence: %v", incremental, err)
		}
	}
}

// Workflow and tooling read only the persisted work signals and tool calls,
// never a response row, so they need no Codex projection: Codex and
// all-client selections of those families return the same report whether
// or not the response evidence can be proven. Activity prices responses and
// still refuses.
func TestWorkSignalFamiliesDoNotDependOnCodexProjection(t *testing.T) {
	ctx := t.Context()
	s, from, to := unprovableCodexFixture(t)
	if _, err := s.Store.DB.ExecContext(ctx, `INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,activity_kind,activity_sub,source_path)
VALUES ('codex',?1,9001,?2,'classified','default_work','coding','feature','fixture');
INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,status,source_path,source_offset,turn_index,tool_kind,command_hint)
VALUES ('work-signal-edit','codex',?1,'gpt-5.4','apply_patch',?2,'completed','fixture',0,9001,'edit','')`, treeChild, treeAt); err != nil {
		t.Fatal(err)
	}
	type selection struct {
		name string
		opts SignalOptions
	}
	var families []selection
	for _, client := range []string{"codex", ""} {
		for _, kind := range []string{"workflow", "tooling"} {
			families = append(families, selection{name: kind + " client=" + client, opts: SignalOptions{From: from, To: to, Client: client, Kinds: []string{kind}}})
		}
	}
	read := func(t *testing.T) map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, family := range families {
			report, err := s.Signals(ctx, family.opts)
			if err != nil {
				t.Fatalf("%s: %v", family.name, err)
			}
			encoded, _ := json.Marshal(report)
			out[family.name] = string(encoded)
		}
		return out
	}
	before := read(t)
	for _, client := range []string{"codex", ""} {
		report, err := s.Signals(ctx, SignalOptions{From: from, To: to, Client: client, Kinds: []string{"tooling"}})
		if err != nil || report.Tooling == nil || report.Tooling.Calls == 0 {
			t.Fatalf("tooling client=%q has no call to compare: %+v %v", client, report.Tooling, err)
		}
	}
	loseCodexFacts(t, s)
	if after := read(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("work signal families changed with unprovable Codex evidence\nbefore %v\nafter  %v", before, after)
	}
	for _, client := range []string{"codex", ""} {
		for _, kinds := range [][]string{{"activity"}, nil, {"workflow", "activity"}} {
			if _, err := s.Signals(ctx, SignalOptions{From: from, To: to, Client: client, Kinds: kinds, IncludeSub: true}); !errors.Is(err, errCodexEvidence) {
				t.Errorf("signals client=%q kinds=%v admitted unprovable Codex evidence: %v", client, kinds, err)
			}
		}
	}
}
