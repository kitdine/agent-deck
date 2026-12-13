package usage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

// The pre-evidence scanner selects 200 for this actual JSONL input. A
// snapshot reader cannot establish that the requester met that execution.
func writeGuardianDispute(t *testing.T, s *Service) {
	t.Helper()
	lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)
	lines = append(lines, treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(200, 10, 10), nil))
	writeSource(t, treePath(s, "executor"), lines...)
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "origin", "gpt-5.4", 200))
}

func TestGuardianReadProjection(t *testing.T) {
	t.Run("local proof and hidden carrier", testGuardianReadLocalProof)
	t.Run("quota completion and page", testGuardianReadQuota)
	ctx := context.Background()
	t.Run("legacy cumulative delta without request facts", func(t *testing.T) {
		s := codexTreeService(t)
		first := treeTokens(100, 0, 1)
		writeSource(t, treePath(s, "history"), treeMeta(t, treeOther, treeOther, nil), treeContext(t, "own", "own", "gpt-5.4"),
			treeLegacy(t, first, first), strings.ReplaceAll(treeLegacy(t, nil, treeTokens(142, 0, 2)), treeAt, treeLater))
		writeGuardianDispute(t, s)
		scanFacts(t, s)
		r, err := s.openProjectedPricingRead(ctx, s.now())
		if err != nil {
			t.Fatal(err)
		}
		defer r.tx.Rollback()
		calls, err := r.events(ctx, "codex", treeOther)
		if err != nil || len(calls) != 2 || calls[1].Tokens["input_tokens"] != 42 || calls[1].Facts != nil {
			t.Fatalf("legacy calls without native evidence: %+v %v", calls, err)
		}
	})
	t.Run("uncertain old winner and empty page", func(t *testing.T) {
		f := newTreeFixture(t, true)
		s := f.service
		writeGuardianDispute(t, s)
		f.legacyFixture(t)
		db, err := store.OpenReadOnly(ctx, filepath.Join(filepath.Dir(s.Home), "state"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		s = New(db, s.Home)
		s.Now = f.service.Now
		s.Store.DB.SetMaxOpenConns(1)
		old := treeLedger(t, s)
		if len(old) != 1 || old[0].input != 200 || !old[0].measured {
			t.Fatalf("legacy writer: %+v", old)
		}
		before := storedFacts(t, s)
		reader := s.projectedReader()
		rows, err := reader.readSessionRows(ctx, SessionRowsOptions{Client: "codex", Model: "gpt-5.4"})
		if err != nil || len(rows.Sessions) != 0 || !rows.Partial || !slices.Contains(rows.Warnings, codexResponseConflict) {
			t.Fatalf("empty selection lost occurrence: %+v %v", rows, err)
		}
		summary, calls, page, err := reader.readSessionUsage(ctx, "codex", treeChild, 2, 1, false, true, true)
		if err != nil || len(calls) != 0 || page.Total != 0 || page.Shown != 0 || page.HasMore || summary.SessionTree == nil ||
			summary.SessionTree.Self != nil || summary.SessionTree.Total != nil || summary.Pricing.APIEquivalent.KnownAmount != nil ||
			!slices.Contains(summary.Warnings, codexResponseConflict) {
			t.Fatalf("gap page: %+v %+v %+v %v", summary, calls, page, err)
		}
		assertTreeTokens(t, summary.SessionTree.Descendants, 0, 0, pricingComplete)
		parent, _, _, err := reader.readSessionUsage(ctx, "codex", treeParent, 1, 0, false, true, false)
		if err != nil || parent.SessionTree == nil || parent.SessionTree.Descendants != nil || parent.SessionTree.Total != nil ||
			!slices.Contains(parent.SessionTree.Warnings, codexResponseConflict) {
			t.Fatalf("ancestor: %+v %v", parent.SessionTree, err)
		}
		assertTreeTokens(t, parent.SessionTree.Self, 0, 0, pricingComplete)
		got, err := reader.priceInvocations(ctx, InvocationPricingFilter{})
		if err != nil || len(got.Invocations) != 0 {
			t.Fatalf("priced an unmeasured response: %+v %v", got, err)
		}
		if !slices.Equal(before, storedFacts(t, s)) || !slices.Equal(old, treeLedger(t, s)) {
			t.Fatal("read changed the stored evidence or event")
		}
		read, err := s.openProjectedPricingRead(ctx, s.now())
		if err != nil {
			t.Fatal(err)
		}
		defer read.tx.Rollback()
		first, err := read.earliestOccurrence(ctx)
		if err != nil || first == nil || !first.Equal(pricingTime(treeAt)) {
			t.Fatalf("lost first occurrence: %v %v", first, err)
		}
		var oldStart sql.NullString
		if err := read.tx.QueryRowContext(ctx, `SELECT first_at FROM usage_sessions WHERE client='codex' AND session_id=?`, treeChild).Scan(&oldStart); err != nil || !oldStart.Valid {
			t.Fatalf("stored session: %v %v", oldStart, err)
		}
		if start, err := read.toolSessionStart(ctx, "codex", treeChild, oldStart); err != nil || start.Valid {
			t.Fatalf("tool kept first_at after the only execution became unresolved: %v %v", start, err)
		}
	})
	t.Run("requester then one execution then unplaced and independent", func(t *testing.T) {
		f := newTreeFixture(t, true)
		s := f.service
		reader := s.projectedReader()
		writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "shared", "origin", "gpt-5.4", 200))
		f.scan(t)
		parent := func() *SessionTreeProjection {
			t.Helper()
			sum, calls, page, err := reader.readSessionUsage(ctx, "codex", treeParent, 1, 1, false, true, true)
			if err != nil || len(calls) != 0 || page.Total != 0 || sum.SessionTree == nil {
				t.Fatalf("parent calls: %+v %+v %v", calls, page, err)
			}
			assertTreeTokens(t, sum.SessionTree.Self, 0, 0, pricingComplete)
			return sum.SessionTree
		}
		first := parent()
		if !first.HasGuardian {
			t.Fatal("lost requester subtotal")
		}
		assertTreeTokens(t, first.Guardian, 200, 1, pricingComplete)
		assertTreeTokens(t, first.Total, 200, 1, pricingComplete)
		writeSource(t, treePath(s, "executor"), guardianChildLines(t, treeChild, treeParent, "shared", "origin", 200)...)
		f.scan(t)
		if _, err := reader.readSessionRows(ctx, SessionRowsOptions{Generation: &first.Generation}); !errors.Is(err, store.ErrUsagePartitionChanged) {
			t.Fatalf("stale pinned generation returned %v", err)
		}
		next := parent()
		if next.HasGuardian {
			t.Fatal("requester subtotal survived placement")
		}
		assertTreeTokens(t, next.Descendants, 200, 1, pricingComplete)
		assertTreeTokens(t, next.Total, 200, 1, pricingComplete)
		writeSource(t, treePath(s, "other"), guardianChildLines(t, treeOther, treeParent, "shared", "origin", 200)...)
		const independent = testTreeGrandchild
		writeSource(t, treePath(s, "independent"), treeMeta(t, independent, independent, nil), treeUsage(t, independent, independent, "own", "own", "shared", "gpt-5.4", treeTokens(42, 1, 1), nil))
		f.scan(t)
		rows, err := reader.readSessionRows(ctx, SessionRowsOptions{})
		if err != nil || !slices.Contains(rows.Warnings, codexResponseConflict) || len(rows.Sessions) != 1 || rows.Sessions[0].SessionID != independent {
			t.Fatalf("unplaced rows: %+v %v", rows, err)
		}
		assertTreeTokens(t, rows.Sessions[0].SessionTree.Total, 42, 1, pricingComplete)
		read, graph, err := reader.openWithTree(ctx, s.now(), true, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer read.tx.Rollback()
		all, err := read.events(ctx, "codex", "")
		if err != nil || len(all) != 2 {
			t.Fatalf("global: %+v %v", all, err)
		}
		roots := map[string]bool{}
		warnings := map[string]bool{}
		for _, event := range all {
			graph.countRoot(&event, warnings)
			if event.treeRoot != "" {
				roots[event.treeRoot] = true
			}
			scope, measured, _ := codexEventScope(event)
			if !measured || scope == "unplaced" && (event.Tokens["input_tokens"] != 200 || event.treeRoot != "" || event.runID.Valid) ||
				scope == codexExecution && (event.SessionID != independent || event.Tokens["input_tokens"] != 42) {
				t.Fatalf("wrong owner or denominator: %+v", event)
			}
		}
		if len(roots) != 1 || !roots[independent] || !warnings[codexResponseConflict] {
			t.Fatalf("root set %v warnings %v", roots, warnings)
		}
	})
}

// The ordinary token_count is a distinct request in the same session in
// another partition. No stored event, binding or session is edited by hand.
func TestGuardianProjectedSessionSpan(t *testing.T) {
	ctx := context.Background()
	at := pricingTime(treeAt)
	later := at.Add(24 * time.Hour)
	// This scanner records a process opening from Claude, not from a
	// Codex session_meta timestamp. Keep that independent lower bound
	// intact on a mixed-client read without manufacturing a Codex start.
	t.Run("observed process start", func(t *testing.T) {
		s := codexTreeService(t)
		writeGuardianDispute(t, s)
		writeSource(t, filepath.Join(s.Home, ".claude", "projects", "fixture", "session.jsonl"),
			`{"type":"user","timestamp":"`+treeAt+`","sessionId":"session","message":{"role":"user","content":"go"}}`,
			`{"type":"assistant","timestamp":"`+treeLater+`","sessionId":"session","message":{"role":"assistant","id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1}}}`)
		scanFacts(t, s)
		r, err := s.openProjectedPricingRead(ctx, s.now())
		if err != nil {
			t.Fatal(err)
		}
		defer r.tx.Rollback()
		events, err := r.events(ctx, "claude", "session")
		if err != nil || len(events) != 1 {
			t.Fatalf("mixed-client read: %+v %v", events, err)
		}
		start, end, known, observed, err := sessionSpan(events[0])
		if err != nil || !known || !observed || !start.Equal(at) || !end.Equal(pricingTime(treeLater)) {
			t.Fatalf("lost process opening: %v %v %t %t %v", start, end, known, observed, err)
		}
	})
	for _, tc := range []struct {
		name  string
		exact bool
	}{{"timeline", false}, {"exact run", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := codexTreeService(t)
			s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
			now := at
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
			legacyFixture(t, s)
			selectProvider("second", "3", at.Add(time.Hour))
			now = later.Add(-time.Minute)
			var run int64
			var start time.Time
			if tc.exact {
				var err error
				run, start, err = s.StartRun(ctx, "codex", os.Getpid())
				if err != nil {
					t.Fatal(err)
				}
			}
			count := treeTokens(42, 0, 1)
			appendSource(t, treePath(s, "executor"), treeContext(t, "following", "origin", "gpt-5.4"), strings.ReplaceAll(treeLegacy(t, count, count), treeAt, later.Format(time.RFC3339Nano)))
			legacyFixture(t, s)
			now = later.Add(time.Minute)
			if tc.exact {
				if err := s.EndRun(ctx, run, "codex", start); err != nil {
					t.Fatal(err)
				}
			}
			s.Store.DB.SetMaxOpenConns(1)
			physical, err := s.openPricingRead(ctx, s.now())
			if err != nil {
				t.Fatal(err)
			}
			old, err := physical.eventsRangeFiltered(ctx, later, later.Add(time.Hour), "codex", "gpt-5.4", true)
			physical.tx.Rollback()
			if err != nil || len(old) != 1 || old[0].sessionStart.String != treeAt || old[0].Tokens["input_tokens"] != 42 || strings.HasPrefix(old[0].Key, codexResponsePrefix) {
				t.Fatalf("old span and ordinary event: %+v %v", old, err)
			}
			type result struct {
				Route eventAttribution
				Price InvocationPricing
				Call  quota.ValuationCall
			}
			inspect := func(projected bool) result {
				t.Helper()
				open := s.openPricingRead
				if projected {
					open = s.openProjectedPricingRead
				}
				r, err := open(ctx, s.now())
				if err != nil {
					t.Fatal(err)
				}
				defer r.tx.Rollback()
				events, err := r.eventsRangeFiltered(ctx, later, later.Add(time.Hour), "codex", "gpt-5.4", true)
				if err != nil || len(events) != 1 {
					t.Fatalf("projected partition: %+v %v", events, err)
				}
				e := events[0]
				if e.Key != old[0].Key || e.sessionStart.String != e.EventAt || e.sessionEnd.String != e.EventAt || e.runID.Valid != tc.exact || e.runID.Int64 != run {
					t.Fatalf("execution span or binding: %+v", e)
				}
				if start, err := r.toolSessionStart(ctx, "codex", treeChild, old[0].sessionStart); err != nil || start != e.sessionStart && projected {
					t.Fatalf("tool and invocation have different first_at: %v %v", start, err)
				}
				route, price, err := r.priceDetailed(e, later)
				if err != nil || route.provider != "second" || route.multiplier != "3" || (route.reason == attributionReasonExactRun) != tc.exact || price.APIEquivalent.Amount == nil {
					t.Fatalf("attribution=%+v price=%+v %v", route, price, err)
				}
				var input quota.ValuationInput
				if err := r.visit(ctx, InvocationPricingFilter{Client: "codex", SessionID: treeChild}, func(e storedEvent, at time.Time) error { return r.addQuotaCall(&input, e, at) }); err != nil || len(input.Calls) != 1 || !input.Calls[0].OccurredAt.Equal(later) {
					t.Fatalf("quota handoff: %+v %v", input.Calls, err)
				}
				return result{route, price, input.Calls[0]}
			}
			got := inspect(true)
			reader := s.projectedReader()
			for _, include := range []bool{false, true} {
				summary, calls, page, err := reader.readSessionUsage(ctx, "codex", treeChild, 1, 1, false, include, include)
				if err != nil || page.Total != 1 || page.Shown != 1 || page.HasMore || len(calls) != 1 || calls[0].Tokens["input_tokens"] != 42 || calls[0].Sequence != 1 {
					t.Fatalf("42-only page: %+v %+v %v", calls, page, err)
				}
				if include {
					if summary.SessionTree == nil || summary.FirstAt != calls[0].EventAt || summary.LastAt != summary.FirstAt || !slices.Contains(summary.Warnings, codexResponseConflict) {
						t.Fatalf("summary: %+v", summary)
					}
					assertTreeTokens(t, summary.SessionTree.Self, 42, 1, pricingPartial)
				}
			}
			// A normal rewrite retracts G's deciding vote in the old writer
			// and rebuilds usage_sessions with only the ordinary call.
			writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil))
			scanFacts(t, s)
			if want := inspect(false); !reflect.DeepEqual(got, want) {
				t.Fatalf("differs from a committed withdrawal: got %+v want %+v", got, want)
			}
		})
	}
}

// This is the optional-component control from the architecture. The old
// writer sees both raw100 and G200 as votes even when G omitted a component.
// Only the local pair has independently complete, adjacent original records.
func testGuardianReadLocalProof(t *testing.T) {
	ctx := context.Background()
	s := codexTreeService(t)
	at := pricingTime(treeAt)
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
	moved := at.Add(100 * time.Millisecond)
	original := treeTokens(100, 10, 20)
	original["cache_write_input_tokens"] = 1
	original["reasoning_output_tokens"] = 2
	other := treeTokens(200, 10, 20)
	other["reasoning_output_tokens"] = 2
	child := guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)
	native := func(v map[string]any) string {
		return treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", v, nil)
	}
	child[3] = native(other)
	child = append(child, strings.ReplaceAll(native(original), treeAt, moved.Format(time.RFC3339Nano)),
		treeJSON(t, moved.Format(time.RFC3339Nano), "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": original}))
	// An ordinary call sorts before the projected 100, even though its
	// whole-second timestamp sorts after the fractional one as plain text.
	plain := treeTokens(42, 0, 1)
	lines := append(slices.Clone(child[:2]), treeContext(t, "previous", "origin", "gpt-5.4"), treeLegacy(t, plain, plain))
	writeSource(t, treePath(s, "executor"), append(lines, child[2:]...)...)
	request := func(write any) {
		t.Helper()
		other["cache_write_input_tokens"] = write
		writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
			treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": other}))
		legacyFixture(t, s)
	}
	now = at.Add(time.Minute)
	request(nil)
	if err := s.EndRun(ctx, run, "codex", start); err != nil {
		t.Fatal(err)
	}
	if identityCount(t, s, `SELECT count(*) FROM usage_run_bindings WHERE event_key GLOB 'codex:response:*'`) != 0 {
		t.Fatal("unmeasured old carrier had a binding")
	}
	rows := treeLedger(t, s)
	if len(rows) != 2 || identityCount(t, s, `SELECT COUNT(*) FROM usage_events WHERE event_key GLOB 'codex:response:*' AND event_at=? AND input_tokens=0`, treeAt) != 1 {
		t.Fatalf("expected a legacy conflict anchored outside the window: %+v", rows)
	}
	check := func() {
		t.Helper()
		reader := s.projectedReader()
		got, err := reader.priceInvocations(ctx, InvocationPricingFilter{Client: "codex", SessionID: treeChild, Model: "gpt-5.4", From: moved, To: moved.Add(time.Nanosecond)})
		if err != nil || len(got.Invocations) != 1 || got.Invocations[0].Legacy.Tokens["input_tokens"] != 100 ||
			got.Invocations[0].EventKey != codexLedgerKey(codexDigest("response"), codexGuardian, treeParent) || got.Invocations[0].EventAt != moved.Format(time.RFC3339Nano) {
			t.Fatalf("hidden independently proved call: %+v %v", got, err)
		}
		for page, want := range []int64{42, 100} {
			_, calls, p, err := reader.readSessionUsage(ctx, "codex", treeChild, page+1, 1, false, false, false)
			if err != nil || p.Total != 2 || len(calls) != 1 || p.HasMore != (page == 0) || calls[0].Sequence != page+1 || calls[0].Tokens["input_tokens"] != want {
				t.Fatalf("merged page: %+v %+v %v", calls, p, err)
			}
		}
		r, err := s.openProjectedPricingRead(ctx, s.now())
		if err != nil {
			t.Fatal(err)
		}
		defer r.tx.Rollback()
		window, err := r.eventsRangeFiltered(ctx, at, moved, "codex", "gpt-5.4", true)
		if err != nil || len(window) != 1 || window[0].Tokens["input_tokens"] != 42 {
			t.Fatalf("exclusive end: %+v %v", window, err)
		}
		seen := 0
		if err := r.visitPage(ctx, InvocationPricingFilter{Client: "codex", Model: "gpt-5.4", From: moved, To: moved.Add(time.Nanosecond)}, 1, 0, true, func(e storedEvent, at time.Time) error {
			seen++
			if e.Tokens["input_tokens"] != 100 || !at.Equal(moved) || !e.runID.Valid || e.runID.Int64 != run || e.runProvider.String != "official" {
				t.Fatalf("wrong partition %+v", e)
			}
			return nil
		}); err != nil || seen != 1 {
			t.Fatalf("projected partition returned %d calls: %v", seen, err)
		}
	}
	check()
	// The same normalized zero, explicitly present, permits a competing
	// history. The old writer's two matching endpoints cannot settle it.
	request(0)
	conflict, err := s.projectedReader().readSessionRows(ctx, SessionRowsOptions{Client: "codex"})
	if err != nil || !slices.Contains(conflict.Warnings, codexResponseConflict) {
		t.Fatalf("ignored possible competing vote: %+v %v", conflict, err)
	}
	request(nil)
	for _, name := range []string{"executor", "requester"} {
		if err := os.Remove(treePath(s, name)); err != nil {
			t.Fatal(err)
		}
	}
	scanFacts(t, s)
	check()
}

// Use the real sample start/finish writer, with only the external probe
// replaced by the same offline window shape as the quota CLI fixtures.
func testGuardianReadQuota(t *testing.T) {
	ctx := context.Background()
	s := codexTreeService(t)
	start := pricingTime(treeAt)
	now := start.Add(time.Minute)
	s.Now = func() time.Time { return now }
	if err := s.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: start.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	if err := quota.SaveSettings(ctx, s.Store, settings); err != nil {
		t.Fatal(err)
	}
	probe := func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
		used := 40.0
		if now.After(start.Add(3 * time.Minute)) {
			used = 44
		}
		now = now.Add(time.Second)
		return quota.CodexResult{AccountID: "fixture", Windows: []quota.Observation{{
			Client: quota.ClientCodex, Source: quota.SourceCodex, WindowKey: "codex", Slot: "primary", Pool: "codex", WindowMinutes: 300,
			UsedPercent: used, ResetsAt: start.Add(3 * time.Hour),
		}}}, nil
	}
	sampler := quota.Sampler{
		StateRoot: filepath.Join(filepath.Dir(s.Home), "state"), UsagePending: QuotaSampleUsagePending,
		Scheduler: quota.Scheduler{Store: quota.NewWritableStore(s.Store), Now: s.Now, ProbeCodex: probe},
		Gate: func(ctx context.Context, tx *sql.Tx, client quota.Client, _ time.Time) (quota.SampleGate, error) {
			selection, err := store.CurrentProviderSnapshotTx(ctx, tx, string(client))
			if err != nil {
				return quota.SampleGate{}, err
			}
			settings, err := quota.LoadSettings(ctx, store.TransactionSettings{Tx: tx})
			return quota.SampleGate{ProbeEnabled: settings.ProbeEnabled && settings.ClientEnabled(client), RecordedOfficial: selection.Name == "official", SelectedAt: selection.SelectedAt}, err
		},
	}
	path := treePath(s, "executor")
	writeSource(t, path, guardianChildLines(t, treeChild, treeParent, "prior", "origin", 100)...)
	scanFacts(t, s)
	if _, err := sampler.Run(ctx, quota.SampleStart, quota.ClientCodex, treeChild); err != nil {
		t.Fatal(err)
	}
	timed := func(line string, m int) string {
		return strings.ReplaceAll(line, treeAt, start.Add(time.Duration(m)*time.Minute).Format(time.RFC3339Nano))
	}
	response := func(n int64) string {
		return timed(treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(n, 10, 10), nil), 2)
	}
	plain := treeTokens(42, 0, 1)
	appendSource(t, path, response(100), response(200), timed(treeContext(t, "following", "origin", "gpt-5.4"), 3), timed(treeLegacy(t, plain, plain), 3))
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), timed(treeGuardian(t, "response", "origin", "gpt-5.4", 200), 2))
	now = start.Add(4 * time.Minute)
	legacyFixture(t, s)
	result, err := sampler.Run(ctx, quota.SampleFinish, quota.ClientCodex, treeChild)
	if err != nil || result.Completion() == nil {
		t.Fatalf("sample finish: %v", err)
	}
	s.Store.DB.SetMaxOpenConns(1)
	reader := s.projectedReader()
	value, err := reader.completedSampleValuation(ctx, quota.ClientCodex, treeChild, result.Completion())
	if err != nil || value == nil || len(value.Windows) != 1 || value.Windows[0].ObservedDeltaPP == nil || *value.Windows[0].ObservedDeltaPP != 4 {
		t.Fatalf("sample: %+v %v", value, err)
	}
	summary, calls, page, err := reader.readSessionUsage(ctx, "codex", treeChild, 1, 1, false, true, true)
	if err != nil || page.Total != 2 || !page.HasMore || len(calls) != 1 || calls[0].EventAt != treeAt || !reflect.DeepEqual(summary.QuotaValuation, value) {
		t.Fatalf("paged valuation: %+v %+v %+v %v", page, calls, summary.QuotaValuation, err)
	}
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil))
	scanFacts(t, s)
	want, err := s.CompletedSampleValuation(ctx, quota.ClientCodex, treeChild, result.Completion())
	if err != nil || !reflect.DeepEqual(value, want) {
		t.Fatalf("quota after committed withdrawal: %+v projected: %+v %v", want, value, err)
	}
}
