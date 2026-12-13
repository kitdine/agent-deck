package usage

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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
