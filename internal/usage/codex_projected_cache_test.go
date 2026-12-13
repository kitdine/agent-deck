package usage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestProjectedPresentationRejectsSupersededPlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f := newTreeFixture(t, true)
	s := f.service
	writeTreeUsageOwner(t, s, "parent", treeParent, "", "turn", 42)
	f.scan(t)
	s.Store.DB.SetMaxOpenConns(1)
	at := pricingTime(treeAt)
	now := at.Add(time.Minute)
	if _, err := s.ProjectedPresentation(ctx, now, time.UTC); err != nil {
		t.Fatal(err)
	}
	day := localDateStart(now, time.UTC)
	plan, err := s.preparePresentationPartitions(ctx, day, day.AddDate(0, 0, 1))
	if err != nil || len(plan.partitions) != 1 || plan.partitions[0].Dirty ||
		plan.partitions[0].ActiveRevision != plan.partitions[0].Revision {
		t.Fatalf("expected a warm partition: %v", err)
	}

	// A provider selection invalidates pricing before the next flush
	// changes any physical partition. The old plan must not be relabelled
	// with the new pricing snapshot's metadata.
	if err := s.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: at.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.CheckUsagePartitions(ctx, plan.from, plan.to, plan.partitions); err != nil {
		t.Fatalf("the partition alone should still match: %v", err)
	}
	read, graph, err := s.projectedReader().openWithTree(ctx, now, true, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	if _, _, _, err := s.partitionInputs(ctx, read, graph, plan, now); !errors.Is(err, store.ErrUsagePartitionChanged) {
		t.Fatalf("superseded plan accepted by a newer pricing snapshot: %v", err)
	}
}

func TestGuardianPartitionDependencies(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	t.Run("unchanged legacy pair then proof and withdrawal", func(t *testing.T) {
		f := newTreeFixture(t, true)
		s := f.service
		at := pricingTime(treeAt)
		later := at.AddDate(0, 0, 1)
		now := later.Add(time.Hour)
		s.Now = func() time.Time { return now }
		selectProvider := func(name, multiplier string, when time.Time) {
			t.Helper()
			p, err := s.Store.CreateProvider(ctx, store.Provider{Name: name, Endpoint: "https://fixture.invalid", CredentialRef: "fixture", Multiplier: multiplier})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderID: p.ID, SelectedAt: when, MultiplierSnapshot: multiplier}); err != nil {
				t.Fatal(err)
			}
		}
		selectProvider("first", "2", at.Add(-time.Hour))
		writeGuardianDispute(t, s)
		f.legacyFixture(t)
		selectProvider("second", "3", at.Add(time.Hour))
		count := treeTokens(42, 0, 1)
		appendSource(t, treePath(s, "executor"), treeContext(t, "following", "origin", "gpt-5.4"),
			strings.ReplaceAll(treeLegacy(t, count, count), treeAt, later.Format(time.RFC3339Nano)))
		f.legacyFixture(t)
		old, err := s.ProjectedPresentation(ctx, now, time.UTC)
		if err != nil || old.Scopes[0].Periods.Items[1].Totals.InputTokens != 42 || !slices.Contains(old.Summary.Warnings, codexResponseConflict) {
			t.Fatalf("unproved stored winner leaked through the partition: %v", err)
		}
		s.Store.DB.SetMaxOpenConns(1)
		read := func(reader *Service, incremental bool) PresentationReport {
			t.Helper()
			var out PresentationReport
			err := reader.ReadPresentation(ctx, now, time.UTC, false, incremental, func(r *ReportSnapshot, report PresentationReport) error {
				out = report
				coverage, err := r.SourceCoverage(ctx)
				if err != nil || coverage.State != "unknown" {
					t.Fatalf("unexpected untracked coverage: %+v %v", coverage, err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		check := func(input int64, conflict bool) PresentationReport {
			t.Helper()
			full := read(s, false)
			built := read(s, true)
			reads := s.eventsRangeReads.Load()
			hit := read(s, true)
			if !reflect.DeepEqual(full, built) || !reflect.DeepEqual(full, hit) || s.eventsRangeReads.Load() != reads {
				t.Fatal("rebuilt or reused partition diverged from the full projection, or did not hit")
			}
			today, week := full.Scopes[0].Periods.Items[0].Totals, full.Scopes[0].Periods.Items[1].Totals
			if today.InputTokens != 42 || today.Events != 1 || week.InputTokens != input || week.Sessions != 1 ||
				slices.Contains(full.Summary.Warnings, codexResponseConflict) != conflict {
				t.Fatalf("today=%+v week=%+v warnings=%v", today, week, full.Summary.Warnings)
			}
			// The disputed response is before this window. Its effect on
			// the ordinary call's attribution still crosses midnight.
			if err := s.ReadPresentation(ctx, now, time.UTC, true, true, func(_ *ReportSnapshot, day PresentationReport) error {
				if !reflect.DeepEqual(day.Scopes[0].Periods.Items[0], full.Scopes[0].Periods.Items[0]) ||
					slices.Contains(day.Summary.Warnings, codexResponseConflict) {
					t.Fatal("today inherited the earlier conflict warning or lost its span-dependent price")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			return full
		}
		gap := check(42, true)
		if gap.Summary.ProviderCost == nil || !reflect.DeepEqual(gap, old) {
			t.Fatal("standalone partition and full projection differ")
		}
		oldFacts := storedFacts(t, s)
		oldRows := treeLedger(t, s)
		before, err := ReadPresentationDependencies(ctx, s.Store)
		if err != nil {
			t.Fatal(err)
		}
		// The same sources are revisited by the actual evidence writer.
		// The physical winner and its counts were already 200.
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		after, err := ReadPresentationDependencies(ctx, s.Store)
		if err != nil || !before.Generation.Dirty || before.Generation != after.Generation || before.UsageRevision == after.UsageRevision ||
			slices.Equal(oldFacts, storedFacts(t, s)) || !slices.Equal(oldRows, treeLedger(t, s)) {
			t.Fatalf("expected changed evidence behind the same dirty winner: %+v -> %+v (%v)", before, after, err)
		}
		restored := check(242, false)
		if valueString(restored.Summary.ProviderCost) == valueString(gap.Summary.ProviderCost) {
			t.Fatal("proof did not reprice the next day's 42")
		}
		// A rewrite of the requester (not the carrier) withdraws the vote.
		writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil))
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		withdrawn := check(42, true)
		if !reflect.DeepEqual(gap.RequestPricing, withdrawn.RequestPricing) {
			t.Fatal("virtual withdrawal differs from committed session recomputation")
		}
		ro, err := store.OpenReadOnly(ctx, filepath.Join(filepath.Dir(s.Home), "state"))
		if err != nil {
			t.Fatal(err)
		}
		defer ro.Close()
		ro.DB.SetMaxOpenConns(1)
		reader := New(ro, s.Home)
		start := later.AddDate(0, 0, -2)
		partitions := func() []store.UsagePartition {
			values, err := ro.UsagePartitions(ctx, start, now)
			if err != nil || !slices.ContainsFunc(values, func(p store.UsagePartition) bool {
				return p.Day == at.Format("2006-01-02") && p.Model == ""
			}) || !slices.ContainsFunc(values, func(p store.UsagePartition) bool {
				return p.Day == later.Format("2006-01-02") && p.Model == "gpt-5.4"
			}) {
				t.Fatalf("partitions=%d err=%v", len(values), err)
			}
			return values
		}
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		prior := partitions()
		if got := read(reader, true); !reflect.DeepEqual(got, withdrawn) || !reflect.DeepEqual(prior, partitions()) {
			t.Fatal("stored-only read changed the report or repaired a partition")
		}
	})

	t.Run("hidden carrier beyond the physical day", func(t *testing.T) {
		// Same complete local raw proof and null requester component as
		// TestGuardianReadProjection. The adjacent responses straddle UTC
		// midnight. Only the earlier day has a physical event; the
		// partition registry can retain keys from intermediate owners.
		s := codexTreeService(t)
		at := time.Date(2026, 11, 12, 23, 59, 59, 950000000, time.UTC)
		moved := at.Add(100 * time.Millisecond)
		now := at.Add(-time.Minute)
		s.Now = func() time.Time { return now }
		s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
		if err := s.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: at.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		run, start, err := s.StartRun(ctx, "codex", os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		child := guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)
		token := func(n int, write any) map[string]any {
			return map[string]any{"input_tokens": n, "cached_input_tokens": 10, "output_tokens": 20,
				"cache_write_input_tokens": write, "reasoning_output_tokens": 2, "total_tokens": n + 20}
		}
		native := func(when time.Time, tokens map[string]any) string {
			line := treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", tokens, nil)
			return strings.ReplaceAll(line, treeAt, when.Format(time.RFC3339Nano))
		}
		writeSource(t, treePath(s, "executor"), child[0], child[1], child[2], native(at, token(200, 0)), native(moved, token(100, 1)),
			treeJSON(t, moved.Format(time.RFC3339Nano), "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": token(100, 1)}))
		writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
			treeJSON(t, at.Format(time.RFC3339Nano), "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response",
				"guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": token(200, nil)}))
		now = moved.Add(time.Minute)
		legacyFixture(t, s)
		if identityCount(t, s, `SELECT COUNT(*) FROM usage_events WHERE event_at=? AND input_tokens=0`, at.Format(time.RFC3339Nano)) != 1 ||
			identityCount(t, s, `SELECT COUNT(*) FROM usage_events`) != 1 {
			t.Fatalf("expected only the earlier physical conflict; rows=%v partitions=%v",
				tableRows(t, s, `SELECT event_at,model,input_tokens FROM usage_events`),
				tableRows(t, s, `SELECT day,model FROM usage_derived_partitions`))
		}
		before, err := ReadPresentationDependencies(ctx, s.Store)
		if err != nil {
			t.Fatal(err)
		}
		// Warm the projection with the open run. Only EndRun supplies a
		// committed byte interval; the physical conflict cannot bind it.
		if err := s.ReadPresentation(ctx, now, time.UTC, false, true, func(r *ReportSnapshot, p PresentationReport) error {
			events, err := r.read.events(ctx, "codex", treeChild)
			if err != nil || len(events) != 1 || events[0].runID.Valid || p.Summary.AttributionReasons[attributionReasonExactRun] != 0 ||
				p.Summary.Tokens["input_tokens"] != 100 {
				t.Fatalf("premature run attribution: events=%d reasons=%v err=%v", len(events), p.Summary.AttributionReasons, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.EndRun(ctx, run, "codex", start); err != nil {
			t.Fatal(err)
		}
		after, err := ReadPresentationDependencies(ctx, s.Store)
		if err != nil || before.RunSources == after.RunSources || identityCount(t, s, `SELECT count(*) FROM usage_run_bindings`) != 0 {
			t.Fatalf("expected a committed run range without a physical binding: %v", err)
		}
		for _, today := range []bool{true, false} {
			var oracle PresentationReport
			if err := s.ReadPresentation(ctx, now, time.UTC, today, false, func(_ *ReportSnapshot, p PresentationReport) error {
				oracle = p
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			err := s.ReadPresentation(ctx, now, time.UTC, today, true, func(r *ReportSnapshot, p PresentationReport) error {
				events, err := r.read.events(ctx, "codex", treeChild)
				if err != nil || len(events) != 1 || !events[0].runID.Valid || events[0].runID.Int64 != run ||
					events[0].EventAt != moved.Format(time.RFC3339Nano) || p.Summary.AttributionReasons[attributionReasonExactRun] != 1 ||
					p.Summary.Counts["exact"] != 1 || p.Summary.Tokens["input_tokens"] != 100 || p.Scopes[0].Periods.Items[0].Totals.Events != 1 {
					t.Fatalf("hidden execution lost: %+v counts=%v err=%v", events, p.Summary.Counts, err)
				}
				if !reflect.DeepEqual(p, oracle) || !today && p.Scopes[0].Periods.Items[1].Totals.InputTokens != 100 {
					t.Fatal("old day or open-run pricing survived the carrier change")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}
