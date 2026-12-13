package usage

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestGuardianReportReadCut(t *testing.T) {
	t.Run("native signal windows", testGuardianNativeSignalWindows)
	ctx := context.Background()
	at := pricingTime(treeAt)
	end := at.AddDate(0, 0, 2)
	t.Run("occurrence before pricing and adjusted tool span", func(t *testing.T) {
		writer := codexTreeService(t)
		selectRoute := func(name string, when time.Time) {
			t.Helper()
			provider, err := writer.Store.CreateProvider(ctx, store.Provider{Name: name, Endpoint: "https://fixture.invalid", Multiplier: "2", CredentialRef: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderID: provider.ID, MultiplierSnapshot: "2", SelectedAt: when}); err != nil {
				t.Fatal(err)
			}
		}
		selectRoute("first", at.Add(-time.Hour))
		writeGuardianDispute(t, writer)
		legacyFixture(t, writer)
		selectRoute("second", at.Add(time.Hour))
		later := at.AddDate(0, 0, 1)
		plain := treeTokens(42, 0, 1)
		appendSource(t, treePath(writer, "executor"), treeContext(t, "following", "origin", "gpt-5.4"),
			treeJSON(t, later.Format(time.RFC3339Nano), "event_msg", map[string]any{"type": "user_message", "message": "implement the cache"}),
			codexPatch("edit", later.Add(time.Second).Format(time.RFC3339Nano), "/project/cache.go"),
			strings.ReplaceAll(treeLegacy(t, plain, plain), treeAt, later.Add(2*time.Second).Format(time.RFC3339Nano)))
		legacyFixture(t, writer)
		db, err := store.OpenReadOnly(ctx, filepath.Join(filepath.Dir(writer.Home), "state"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.DB.SetMaxOpenConns(1)
		reader := New(db, writer.Home)
		reader.Open = func(string) (SourceFile, error) {
			t.Error("report opened a rollout")
			return nil, errors.New("unexpected rollout read")
		}
		options := StatsOptions{GroupBy: "day", Metric: "tokens", Location: time.UTC, Client: "codex", From: at, To: end}
		// Standalone summary must match the same projected report.
		prior, err := reader.Summary(ctx)
		if err != nil || prior.Tokens["input_tokens"] != 42 || !slices.Contains(prior.Warnings, codexResponseConflict) {
			t.Fatalf("standalone projection: %+v %v", prior, err)
		}
		err = reader.ReadReport(ctx, end, &options, func(r *ReportSnapshot) error {
			first, err := r.EarliestEventAt(ctx)
			if err != nil || first == nil || !first.Equal(at) {
				t.Fatalf("earliest occurrence %v %v", first, err)
			}
			gap, err := r.SummaryRange(ctx, at, later)
			if err != nil || gap.Counts["events"] != 0 || !slices.Contains(gap.Warnings, codexResponseConflict) {
				t.Fatalf("gap: %+v %v", gap, err)
			}
			total, err := r.SummaryRange(ctx, time.Time{}, time.Time{})
			if err != nil || total.Counts["events"] != 1 || total.Tokens["input_tokens"] != 42 || !slices.Contains(total.Warnings, codexResponseConflict) {
				t.Fatalf("summary: %+v %v", total, err)
			}
			stats, err := r.Stats(ctx, options)
			if err != nil || stats.Totals.Events != 1 || stats.Totals.InputTokens != 42 || !slices.Contains(stats.Warnings, codexResponseConflict) || stats.Totals.KnownProviderCost != valueString(total.KnownProviderCost) {
				t.Fatalf("stats: %+v %v %v", stats.Totals, stats.Warnings, err)
			}
			filtered := options
			filtered.From, filtered.Model, filtered.Provider, filtered.Activity = later, "gpt-5.4", "second", true
			only, err := r.Stats(ctx, filtered)
			if err != nil || only.Totals.InputTokens != 42 || len(only.Models) != 1 || only.Models[0].Activity == nil || only.Models[0].Activity.ToolCalls != 1 || slices.Contains(only.Warnings, codexResponseConflict) {
				t.Fatalf("ordinary call and tool after switch: %+v %+v %v %v", only.Totals, only.Models, only.Warnings, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	// These are cuts in an isolated two-connection contract check. Both
	// generations come from a normal scan, without mutating any fact row.
	for _, cut := range []string{"range", "price", "coverage only"} {
		t.Run(cut, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			root := t.TempDir()
			writer, core, home := newSignalService(t, root)
			write := func(id string) {
				writeSource(t, filepath.Join(home, ".claude", "projects", id+".jsonl"),
					claudeUser(id, treeAt, "implement the cache"), claudeAssistant(id, "m-"+id, treeLater, claudeEdit("edit-"+id, "/project/"+id+".go")))
			}
			write("one")
			generation, err := core.DerivedSnapshotGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			inventory, err := writer.Inventory(ctx)
			if err != nil || len(inventory.Entries) != 1 {
				t.Fatalf("inventory: %v %v", inventory, err)
			}
			entry := inventory.Entries[0]
			if err := core.AcceptInventory(ctx, "initial", generation.Epoch, []store.InventorySource{{Path: entry.Path, Identity: entry.Identity, End: entry.Size}}, at); err != nil {
				t.Fatal(err)
			}
			writer.CoverageInventoryID = "initial"
			if _, err := writer.ScanInventory(ctx, inventory); err != nil {
				t.Fatal(err)
			}
			writer.CoverageInventoryID = ""
			if cut != "coverage only" {
				if err := core.FinishInventory(ctx, "initial", "complete"); err != nil {
					t.Fatal(err)
				}
				// Discovery uses the shared read-only pool. Freeze the next
				// manifest before holding that pool's only reader.
				write("two")
				inventory, err = writer.Inventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
			}
			db, err := store.OpenReadOnly(ctx, filepath.Join(root, "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.DB.SetMaxOpenConns(1)
			reader := New(db, home)
			before, err := db.ReadSourceCoverage(ctx)
			if err != nil || before.Committed != 1 {
				t.Fatalf("coverage before: %+v %v", before, err)
			}
			opts := StatsOptions{Client: "claude", From: at, To: end, Location: time.UTC, Metric: "tokens", GroupBy: "day"}
			publish := func() {
				if cut == "coverage only" {
					if err := core.FinishInventory(ctx, "initial", "complete"); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := writer.ScanInventory(ctx, inventory); err != nil {
						t.Fatal(err)
					}
				}
			}
			check := func(during bool, want int64, coverage store.SourceCoverage) {
				t.Helper()
				err := reader.ReadReport(ctx, end, &opts, func(r *ReportSnapshot) error {
					earliest, err := r.EarliestSignalAt(ctx)
					if err != nil || earliest == nil || !earliest.Equal(at) {
						t.Fatalf("turn: %v %v", earliest, err)
					}
					if during && cut == "range" {
						publish()
					}
					summary, err := r.SummaryRange(ctx, at, end)
					if err != nil || summary.Counts["events"] != want {
						t.Fatalf("summary count %v %v", summary.Counts, err)
					}
					if during && cut != "range" {
						publish()
					}
					stats, err := r.Stats(ctx, opts)
					if err != nil || stats.Totals.Events != want || stats.Totals.KnownCatalogBaseCost != valueString(summary.KnownCatalogBaseCost) {
						t.Fatalf("stats: %+v %v", stats.Totals, err)
					}
					scope := SignalOptions{From: at, To: end}
					signals, err := r.Signals(ctx, scope)
					if err != nil || signals.Workflow == nil || signals.Tooling == nil || signals.Tooling.Calls != want || signals.Workflow.FilesTouched == nil || *signals.Workflow.FilesTouched != int(want) {
						t.Fatalf("signals: %+v %+v %v", signals.Workflow, signals.Tooling, err)
					}
					batch, err := r.SignalsBatch(ctx, []SignalOptions{scope, {From: at, To: end, Client: "claude"}})
					if err != nil || len(batch) != 2 || !reflect.DeepEqual(batch[0], signals) || batch[1].Tooling.Calls != want {
						t.Fatalf("batch disagrees: %+v %v", batch, err)
					}
					own, found, err := r.SessionSignals(ctx, "claude", "two")
					if err != nil || found != (want == 2) || found && own.ToolCalls != 1 {
						t.Fatalf("session signal leaked a different generation: %+v found=%v %v", own, found, err)
					}
					got, err := r.SourceCoverage(ctx)
					if err != nil || got != coverage {
						t.Fatalf("mixed coverage: %+v want %+v %v", got, coverage, err)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			check(true, 1, before)
			after, err := db.ReadSourceCoverage(ctx)
			if err != nil || after == before {
				t.Fatalf("missing control commit: %+v %v", after, err)
			}
			want := int64(2)
			if cut == "coverage only" {
				want = 1
			}
			check(false, want, after)
		})
	}
}

func testGuardianNativeSignalWindows(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s := acpUsageService(t, home)
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "times", "", "")
	const whole = "2026-11-20T12:00:00Z"
	const fraction = "2026-11-20T12:00:00.000000001Z"
	const tool = `,"tool_calls":[{"id":"read","name":"read_file","status":"completed"}]`
	fixture.Log(t, root, "times", platform.AntigravityPrimaryLog,
		strings.Replace(fixture.Planner(1, 10, tool), fixture.At, fraction, 1)+
			strings.Replace(fixture.Planner(2, 20, ""), fixture.At, whole, 1))
	scanFacts(t, s)
	start, split, end := pricingTime(whole), pricingTime(fraction), pricingTime("2026-11-21T00:00:00Z")
	// Use the two recorded instants themselves as the inclusive start
	// and exclusive end. No extra source or fabricated event is needed.
	options := []SignalOptions{{From: start, To: end}, {From: start, To: split, Client: "antigravity"}, {From: split, To: end, Client: "antigravity"}}
	type windowReader interface {
		EarliestEventAt(context.Context) (*time.Time, error)
		EarliestSignalAt(context.Context) (*time.Time, error)
		SummaryRange(context.Context, time.Time, time.Time) (Summary, error)
		Stats(context.Context, StatsOptions) (StatsReport, error)
		Signals(context.Context, SignalOptions) (SignalReport, error)
		SignalsBatch(context.Context, []SignalOptions) ([]SignalReport, error)
	}
	check := func(t *testing.T, r windowReader, db priceRowsQueryer) error {
		first, err := r.EarliestEventAt(ctx)
		if err != nil || first == nil || !first.Equal(start) {
			t.Errorf("earliest event = %v, want %s: %v", first, whole, err)
		}
		first, err = r.EarliestSignalAt(ctx)
		if err != nil || first == nil || !first.Equal(start) {
			t.Errorf("earliest signal = %v, want %s: %v", first, whole, err)
		}
		batch, err := r.SignalsBatch(ctx, options)
		if err != nil {
			return err
		}
		if len(batch) != len(options) {
			t.Fatalf("got %d reports for %d windows", len(batch), len(options))
		}
		for i, o := range options {
			scope := SignalScope{Client: "antigravity", Session: "times", From: o.From, To: o.To}
			starts, err := workflowSessionStarts(ctx, db, scope)
			if err != nil {
				return err
			}
			calls, err := workflowCalls(ctx, db, scope)
			if err != nil {
				return err
			}
			signals, err := r.Signals(ctx, o)
			if err != nil {
				return err
			}
			stats, err := r.Stats(ctx, StatsOptions{Client: "antigravity", Model: "gemini-4-carbon-high", Activity: true, Location: time.UTC, Metric: "tokens", GroupBy: "hour", From: o.From, To: o.To})
			if err != nil {
				return err
			}
			summary, err := r.SummaryRange(ctx, o.From, o.To)
			if err != nil {
				return err
			}
			wantEvents := []int64{2, 1, 1}[i]
			wantTools := []int64{1, 0, 1}[i]
			wantInput := []int64{30, 20, 10}[i]
			if summary.Counts["events"] != wantEvents || summary.Tokens["input_tokens"] != wantInput || stats.Totals.Events != wantEvents {
				t.Errorf("window %d: summary=%v tokens=%v stats=%+v", i, summary.Counts, summary.Tokens, stats.Totals)
			}
			if signals.Activity == nil || signals.Tooling == nil || signals.Workflow == nil {
				t.Fatalf("window %d: missing signal family: %+v", i, signals)
			}
			var activityEvents int64
			for _, kind := range signals.Activity.Kinds {
				activityEvents += kind.Events
			}
			if activityEvents != wantEvents {
				t.Errorf("window %d: activity events=%d, want %d", i, activityEvents, wantEvents)
			}
			if got := starts[workflowSessionKey("antigravity", "times")]; got != o.From.Format(time.RFC3339Nano) || int64(len(calls)) != wantTools || len(calls) > 0 && calls[0].startedAt != fraction {
				t.Errorf("window %d: workflow start %q, calls=%+v", i, got, calls)
			}
			if stats.Totals.InputTokens != wantInput || len(stats.Models) != 1 || stats.Models[0].Activity == nil ||
				stats.Models[0].Activity.ToolCalls != wantTools || signals.Tooling.Calls != wantTools || !signals.Workflow.Available {
				t.Errorf("window %d: input=%d models=%+v tooling=%+v workflow=%+v", i, stats.Totals.InputTokens, stats.Models, signals.Tooling, signals.Workflow)
			}
			if !reflect.DeepEqual(batch[i], signals) {
				t.Errorf("window %d: batch=%+v, individual=%+v", i, batch[i].Activity, signals.Activity)
			}
		}
		return nil
	}
	t.Run("stored", func(t *testing.T) {
		if err := check(t, s, s.Store.DB); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("projected", func(t *testing.T) {
		err := s.ReadReport(ctx, end, &StatsOptions{Client: "antigravity"}, func(r *ReportSnapshot) error {
			return check(t, r, r.read.tx)
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
