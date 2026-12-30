package usage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

const testTreeGrandchild = "8199b283-4635-4e6a-acb0-be35e3af2604"

type treeFixture struct {
	service *Service
	index   *store.Store
}

// The Codex tree and rollout matrices exercise current-schema behavior. Run
// the core migrations once, then give every case its own empty, writable store.
var codexTreeCoreImage = sync.OnceValues(func() ([]byte, error) {
	root, err := os.MkdirTemp("", "codex-tree-core-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)

	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		return nil, err
	}
	defer db.Close()

	image := filepath.Join(root, "template.sqlite3")
	if err := db.Backup(ctx, image); err != nil {
		return nil, err
	}
	return os.ReadFile(image)
})

func codexTreeService(t *testing.T) *Service {
	t.Helper()
	image, err := codexTreeCoreImage()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	state := filepath.Join(root, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "agentdeck.sqlite3"), image, 0o600); err != nil {
		t.Fatal(err)
	}
	s := openIdentityService(t, root)
	if err := s.Store.MintDerivedSnapshotEpoch(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionRowsOrderFirstEventByAbsoluteTime(t *testing.T) {
	s := codexTreeService(t)
	for _, fixture := range []struct{ session, at string }{
		{"whole-second", "2026-11-21T12:00:00Z"},
		{"fractional-second", "2026-11-21T12:00:00.5Z"},
	} {
		seedReportEvent(t, s.Store, fixture.session, storedEvent{Event: Event{
			Client: "claude", EventAt: fixture.at, Model: "claude-sonnet-4-6",
			Tokens: map[string]int64{"input_tokens": 1},
		}})
	}
	rows, err := s.ReadSessionRows(t.Context(), SessionRowsOptions{Client: "claude"})
	if err != nil || len(rows.Sessions) != 2 || rows.Sessions[0].SessionID != "fractional-second" ||
		rows.Sessions[1].SessionID != "whole-second" {
		t.Fatalf("expected latest first across the same second: %+v, %v", rows.Sessions, err)
	}
}

// These report fixtures seed events directly. Supply the same root witness
// that a current Codex scan would have committed beside each named session.
func seedVerifiedCodexRoots(t *testing.T, db *store.Store, ids ...string) {
	t.Helper()
	ctx := context.Background()
	for _, id := range ids {
		cursor := storedCodexTurn(parseState{codexRollout: codexRolloutCursor{
			Meta: ingest.CodexRolloutMeta{Owner: id, Role: "root"},
		}})
		path := "fixture-tree/" + id
		if _, err := db.Exec(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,turn_id,parser_version)
VALUES(?,?,0,0,'',?,?,?)`, path, path, id, cursor, ParserVersion); err != nil {
			t.Fatal(err)
		}
	}
}

func newTreeFixture(t *testing.T, withIndex bool) treeFixture {
	t.Helper()
	s := codexTreeService(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }
	f := treeFixture{service: s}
	if withIndex {
		var err error
		f.index, err = store.OpenSessions(context.Background(), filepath.Join(filepath.Dir(s.Home), "state"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.index.Close() })
	}
	return f
}

func (f treeFixture) scan(t *testing.T) {
	t.Helper()
	if f.index != nil {
		if _, err := session.Scan(context.Background(), f.index.DB, f.service.Home); err != nil {
			t.Fatal(err)
		}
	}
	scanFacts(t, f.service)
}

func writeTreeUsageOwner(t *testing.T, s *Service, name, id, parent, turn string, input int64) {
	t.Helper()
	meta := map[string]any{}
	if parent != "" {
		meta = map[string]any{"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": parent}}}}
	}
	writeSource(t, treePath(s, name), treeMeta(t, id, id, meta), treeContext(t, turn, turn, "gpt-5.4"),
		treeUsage(t, id, id, turn, turn, name+"-own", "gpt-5.4", treeTokens(input, 0, 0), nil))
}

func assertTreeTokens(t *testing.T, subtotal *SessionTreeUsage, input int64, count int64, status string) {
	t.Helper()
	if subtotal == nil || subtotal.Tokens["input_tokens"] != input || subtotal.EventCount != count ||
		subtotal.Pricing.APIEquivalent.Status != status || subtotal.Pricing.Cost != &subtotal.Pricing.APIEquivalent {
		t.Fatalf("subtotal=%+v, want input=%d count=%d status=%s with the shared cost", subtotal, input, count, status)
	}
}

func TestCodexSessionTreeBucketsKeepIndependentPricingCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, scope string
		self, desc  string
	}{
		{"parent", codexExecution, pricingPartial, pricingComplete},
		{"child", codexExecution, pricingComplete, pricingPartial},
		{"guardian", codexGuardian, pricingComplete, pricingComplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newTreeFixture(t, true)
			s := f.service
			writeTreeUsageOwner(t, s, "p", treeParent, "", "p", 100)
			writeTreeUsageOwner(t, s, "c", treeChild, treeParent, "c", 50)
			writeTreeUsageOwner(t, s, "g", testTreeGrandchild, treeChild, "g", 30)
			writeTreeUsageOwner(t, s, "f", treeOther, "", "f", 60)
			if tc.scope == codexGuardian {
				appendSource(t, treePath(s, "p"), treeGuardian(t, "disputed", "p", "gpt-5.4", 100),
					treeGuardian(t, "disputed", "p", "gpt-5.4", 120))
			} else {
				owner, name := treeParent, "p"
				if tc.name == "child" {
					owner, name = treeChild, "c"
				}
				appendSource(t, treePath(s, name),
					treeUsage(t, owner, owner, name, name, "disputed", "gpt-5.4", treeTokens(100, 0, 0), nil),
					treeUsage(t, owner, owner, name, name, "disputed", "gpt-5.4", treeTokens(120, 0, 0), nil))
			}
			f.scan(t)
			summary, invocations, page, err := s.SessionUsagePage(ctx, "codex", treeParent, 2, 1, false)
			tree := summary.SessionTree
			if err != nil || tree == nil || page.Total != 1 || len(invocations) != 0 || page.Shown != 0 ||
				tree.RootSessionID == nil || *tree.RootSessionID != treeParent || *tree.ChildCount != 1 || *tree.DescendantCount != 2 ||
				!slices.Contains(tree.Warnings, codexResponseConflict) || tree.Coverage != "partial" {
				t.Fatalf("detail summary=%+v tree=%+v page=%+v err=%v", summary, tree, page, err)
			}
			assertTreeTokens(t, tree.Self, 100, 1, tc.self)
			assertTreeTokens(t, tree.Descendants, 80, 2, tc.desc)
			assertTreeTokens(t, tree.Total, 180, 3, pricingPartial)
			if tree.HasGuardian != (tc.scope == codexGuardian) || tree.Guardian != nil ||
				summary.Pricing.APIEquivalent.Status != tc.self || slices.Contains(summary.Warnings, codexResponseConflict) != (tc.name == "parent") {
				t.Fatalf("self/Guardian coverage summary=%+v tree=%+v", summary, tree)
			}
			if *tree.Self.Pricing.APIEquivalent.KnownAmount != "0.000250000" ||
				*tree.Descendants.Pricing.APIEquivalent.KnownAmount != "0.000200000" ||
				*tree.Total.Pricing.APIEquivalent.KnownAmount != "0.000450000" {
				t.Fatalf("subtotal pricing self=%+v descendants=%+v total=%+v", tree.Self.Pricing, tree.Descendants.Pricing, tree.Total.Pricing)
			}
			independent, err := s.SessionUsageSummary(ctx, "codex", treeOther)
			if err != nil || independent.SessionTree == nil || independent.SessionTree.Coverage != "complete" {
				t.Fatalf("independent root affected: %+v %v", independent, err)
			}
			assertTreeTokens(t, independent.SessionTree.Descendants, 0, 0, pricingComplete)
			assertTreeTokens(t, independent.SessionTree.Total, 60, 1, pricingComplete)
			rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{Client: "codex"})
			if err != nil || len(rows.Sessions) != 4 || !rows.Partial || !slices.Contains(rows.Warnings, codexResponseConflict) {
				t.Fatalf("selection: %+v %v", rows, err)
			}
			own, pg, err := s.SessionInvocations(ctx, "codex", treeParent, 1, 1, false)
			if err != nil || pg.Total != 1 || len(own) != 1 || own[0].Tokens["input_tokens"] != 100 {
				t.Fatalf("own page %+v %+v %v", own, pg, err)
			}
		})
	}
}

func TestCodexSessionTreeEmptyRowsRetainApplicableOccurrence(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t, false)
	s := f.service
	writeSource(t, treePath(s, "p"), treeMeta(t, treeParent, treeParent, nil), treeContext(t, "p", "p", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "p", "p", "disputed", "gpt-5.4", treeTokens(100, 0, 0), nil),
		treeUsage(t, treeParent, treeParent, "p", "p", "disputed", "gpt-5.4", treeTokens(120, 0, 0), nil))
	f.scan(t)
	rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{Client: "codex", Model: "gpt-5.4"})
	if err != nil || len(rows.Sessions) != 0 || !rows.Partial || !slices.Equal(rows.Warnings, []string{codexResponseConflict}) {
		t.Fatalf("empty envelope: %+v %v", rows, err)
	}
	detail, invocations, pg, err := s.SessionUsagePage(ctx, "codex", treeParent, 1, 10, false)
	n := detail.SessionTree
	if err != nil || n == nil || n.Self != nil || n.Total != nil || n.RootSessionID == nil || *n.RootSessionID != treeParent ||
		len(invocations) != 0 || pg.Total != 0 || detail.Pricing.APIEquivalent.Amount != nil || detail.Pricing.APIEquivalent.KnownAmount != nil {
		t.Fatalf("occurrence became a fabricated charge: %+v %+v %+v %v", detail, n, pg, err)
	}
	assertTreeTokens(t, n.Descendants, 0, 0, pricingComplete)
}

func TestCodexSessionTreeGuardianMovesAndRootDenominators(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t, true)
	s := f.service
	parent, child := treePath(s, "p"), treePath(s, "c")
	writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "guardian-only", "p", "", 100))
	f.scan(t)
	rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{})
	if err != nil || len(rows.Sessions) != 1 || rows.Sessions[0].SessionID != treeParent ||
		rows.Sessions[0].FirstAt != "" || !rows.Sessions[0].SessionTree.HasGuardian {
		t.Fatalf("Guardian-only requester row: %+v %v", rows, err)
	}
	assertTreeTokens(t, rows.Sessions[0].SessionTree.Self, 0, 0, pricingComplete)
	assertTreeTokens(t, rows.Sessions[0].SessionTree.Guardian, 100, 1, pricingUnavailable)
	if !slices.Contains(rows.Sessions[0].SessionTree.Guardian.Pricing.Reasons, "model_unresolved") {
		t.Fatal("missing model reason")
	}
	writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "guardian-only", "p", 100)...)
	f.scan(t)
	detail, err := s.SessionUsageSummary(ctx, "codex", treeParent)
	if err != nil || detail.SessionTree.HasGuardian {
		t.Fatalf("Guardian retained its requester subtotal after proof: %+v %v", detail, err)
	}
	assertTreeTokens(t, detail.SessionTree.Descendants, 100, 1, pricingComplete)
	if slices.Contains(detail.SessionTree.Descendants.Pricing.Reasons, "model_unresolved") {
		t.Fatal("verified model did not clear the missing-price reason")
	}

	// Four priced execution nodes touch two roots. One root contributes
	// only through its descendants. This separate fixture has no approval
	// charges to which the existing Guardian free policy could apply.
	f = newTreeFixture(t, true)
	s = f.service
	writeSource(t, treePath(s, "p"), treeMeta(t, treeParent, treeParent, nil))
	writeTreeUsageOwner(t, s, "r2", treeOther, "", "other", 80)
	writeSource(t, treePath(s, "c"),
		treeMeta(t, treeChild, treeParent, map[string]any{"source": map[string]any{
			"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}},
		}}),
		treeContext(t, "c", "p", "gpt-5.4"),
		treeUsage(t, treeChild, treeParent, "c", "p", "priced-child", "gpt-5.4", treeTokens(100, 10, 0), nil))
	writeTreeUsageOwner(t, s, "grandchild", testTreeGrandchild, treeChild, "grand", 50)
	writeTreeUsageOwner(t, s, "other-child", "other-child", treeOther, "other-child", 70)
	f.scan(t)
	if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{{
		Model: "gpt-5.4", Provider: "openai", EffectiveFrom: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		SourceURL: "https://developers.openai.com/api/docs/pricing",
		Prices:    map[string]string{"input": "2000", "cached_input": "2000", "output": "2000"},
	}}); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact,ambiguity_reason)
VALUES(19,'codex','official','1','2026-11-12T02:59:59Z',1,'');
UPDATE usage_events SET run_id=19`)
	at, _ := time.Parse(time.RFC3339, treeAt)
	stats, err := s.Stats(ctx, StatsOptions{Client: "codex", Metric: "sessions", GroupBy: "day", From: at, To: at.Add(time.Hour), Location: time.UTC})
	got := stats.Totals
	if err != nil || got.Sessions != 2 || got.Tokens != 300 || got.Events != 4 || got.AverageTokens != "150.00" ||
		got.ProviderCost == nil || *got.ProviderCost != "0.600000000" || got.AverageCost == nil || *got.AverageCost != "0.300000000" {
		t.Fatalf("stats totals=%+v average=%s warnings=%v err=%v", got, valueString(got.AverageCost), stats.Warnings, err)
	}
	if len(stats.CacheSessions) != 1 || stats.CacheSessions[0].SessionID != treeChild {
		t.Fatalf("cache leaderboard moved its executing session: %+v", stats.CacheSessions)
	}
	presentation, err := s.Presentation(ctx, at.Add(time.Minute), time.UTC)
	if err != nil || presentation.Scopes[0].Periods.Items[0].Totals.Sessions != 2 {
		t.Fatalf("presentation root count: %+v %v", presentation.Scopes, err)
	}
	projection, err := s.ProjectedPresentation(ctx, at.Add(time.Minute), time.UTC)
	if err != nil || projection.Scopes[0].Periods.Items[0].Totals.Sessions != 2 {
		t.Fatalf("projected presentation root count: %+v %v", projection.Scopes, err)
	}
}

func TestCodexSessionTreeOpeningGapAndPriorUnreadableGeneration(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t, true)
	s := f.service
	writeTreeUsageOwner(t, s, "parent", treeParent, "", "p", 100)
	child := treePath(s, "child")
	meta := treeMeta(t, treeChild, treeParent, map[string]any{
		"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}},
	})
	writeSource(t, child, meta, treeJSON(t, treeAt, "event_msg", map[string]any{"type": "task_started", "turn_id": "c"}),
		treeContext(t, "c", "p", "gpt-5.4"), treeLegacy(t, treeTokens(120, 0, 0), treeTokens(120, 0, 0)))
	f.scan(t)
	root, err := s.SessionUsageSummary(ctx, "codex", treeParent)
	if err != nil || root.SessionTree == nil || root.SessionTree.Descendants != nil ||
		!slices.Contains(root.SessionTree.Warnings, session.TreeOpeningUnresolved) ||
		slices.Contains(root.Warnings, session.TreeOpeningUnresolved) {
		t.Fatalf("opening gap affected the wrong portion: %+v %v", root, err)
	}
	assertTreeTokens(t, root.SessionTree.Self, 100, 1, pricingComplete)
	assertTreeTokens(t, root.SessionTree.Total, 100, 1, pricingPartial)

	// The later exact evidence establishes the child and its usage.
	appendSource(t, child, treeUsage(t, treeChild, treeParent, "c", "p", "known", "gpt-5.4", treeTokens(120, 0, 0), treeTokens(120, 0, 0)))
	f.scan(t)
	failed, err := json.Marshal(map[string]ingest.FailedGeneration{
		child: {Generation: "fixture", Issue: ingest.SourceIssue{Reason: "source_unreadable"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetSetting(ctx, "scan.source_failures.usage", string(failed)); err != nil {
		t.Fatal(err)
	}
	// Inject an older index row whose legacy parent hint carries no role.
	oldPath := treePath(s, "unread-old")
	writeSource(t, oldPath, treeMeta(t, "old", "old", nil))
	if _, err := session.Scan(ctx, f.index.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	if _, err := f.index.DB.Exec(`UPDATE session_metadata SET parent_id=?, parser_version=?, record_facts=0 WHERE client='codex' AND session_id='old'`,
		treeParent, session.CodexTreeParserVersion-1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.index.DB.Exec(`UPDATE session_sources SET parser_version=? WHERE source_path=?`,
		session.CodexTreeParserVersion-1, oldPath); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES('older','codex','old','old','2026-11-12T03:00:00Z','gpt-5.4',30,?,0)`, oldPath)
	root, err = s.SessionUsageSummary(ctx, "codex", treeParent)
	if err != nil || root.SessionTree.Coverage != "partial" || !slices.Contains(root.SessionTree.Warnings, session.TreeSourceUnreadable) ||
		slices.Contains(root.SessionTree.Warnings, session.TreeOpeningUnresolved) {
		t.Fatalf("retained prior state: %+v %v", root, err)
	}
	assertTreeTokens(t, root.SessionTree.Self, 100, 1, pricingComplete)
	assertTreeTokens(t, root.SessionTree.Descendants, 120, 1, pricingPartial)
	rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{Client: "codex"})
	if err != nil || rows.Unlinked != 1 || !slices.Contains(rows.Warnings, session.TreeReindexRequired) {
		t.Fatalf("older evidence coverage: %+v %v", rows, err)
	}
	at := pricingTime(treeAt)
	stats, err := s.Stats(ctx, StatsOptions{Client: "codex", Metric: "sessions", GroupBy: "day", From: at, To: at.Add(time.Hour)})
	if err != nil || stats.Totals.Sessions != 1 || stats.Totals.Tokens != 250 ||
		!slices.Contains(stats.Warnings, session.TreeReindexRequired) {
		t.Fatalf("older usage disappeared or invented a root: %+v %v", stats.Totals, err)
	}
	if _, err = f.index.DB.Exec(`UPDATE session_metadata SET record_facts=? WHERE client='codex' AND session_id='old'`, session.FactCodexTreeRoot); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadSessionRows(ctx, SessionRowsOptions{Generation: &rows.Generation}); !errors.Is(err, store.ErrUsagePartitionChanged) {
		t.Fatalf("the ledger accepted a moved index generation: %v", err)
	}
}

func TestCodexSessionTreeUnreadableIndexKeepsCoreEvidence(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t, false)
	s := f.service
	writeTreeUsageOwner(t, s, "parent", treeParent, "", "p", 100)
	f.scan(t)
	index := filepath.Join(filepath.Dir(s.Home), "state", "sessions.sqlite3")
	if err := os.WriteFile(index, []byte("an unreadable SQLite index"), 0600); err != nil {
		t.Fatal(err)
	}
	want := []string{session.TreeSourceUnreadable}
	summary, err := s.SessionUsageSummary(ctx, "codex", treeParent)
	if err != nil || summary.SessionTree == nil {
		t.Fatalf("read summary from the published core: %+v %v", summary, err)
	}
	tree := summary.SessionTree
	if !slices.Equal(tree.Warnings, want) || tree.Coverage != "partial" || tree.RootSessionID == nil || *tree.RootSessionID != treeParent {
		t.Fatalf("index failure changed the core root or its coverage: %+v", tree)
	}
	assertTreeTokens(t, tree.Self, 100, 1, pricingComplete)
	at := pricingTime(treeAt)
	stats, err := s.Stats(ctx, StatsOptions{Client: "codex", Metric: "sessions", GroupBy: "day", From: at, To: at.Add(time.Hour)})
	if err != nil || stats.Totals.Sessions != 1 || stats.Totals.InputTokens != 100 || !slices.Equal(stats.Warnings, want) {
		t.Fatalf("index failure changed the stats root or its coverage: %+v %v", stats, err)
	}
}
