package usage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// These cases exercise observations through the public scanner. A shared
// response ID alone proves neither a meeting nor a measured invocation.
func TestGuardianLifecycleReplay(t *testing.T) {
	for _, rebuild := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("rebuild=%t/reverse=%t", rebuild, reverse), func(t *testing.T) {
				t.Run("Multi", func(t *testing.T) {
					f := newGuardianReplay(t, rebuild, reverse)
					f.child("B", treeChild, 200)
					f.child("C", treeOther, 200)
					if reverse {
						f.apply()
						f.checkIndependent(400, 2)
					}
					f.request("G", 200)
					f.apply()
					f.check("G", "unplaced", true, 200, 0, 0)
					f.remove("G")
					f.apply()
					f.check("G", "unplaced", true, 200, 0, 0)
					f.repeat(func() { f.check("G", "unplaced", true, 200, 0, 0) })
				})
				t.Run("Order", func(t *testing.T) {
					f := newGuardianReplay(t, rebuild, reverse)
					f.child("B", treeChild, 100)
					f.raw("B", 100)
					f.apply()
					f.check("B", codexExecution, false, 100, 0, 1)
					f.remove("B")
					f.apply()
					f.check("B", codexExecution, false, 100, 0, 1)
					f.child("C", treeChild, 200)
					f.apply()
					f.check("B", codexExecution, false, 100, 0, 1)
					f.child("C", treeChild, 300)
					f.request("A", 200)
					f.apply()
					f.check("B", codexExecution, true, 100, 0, 1)
					f.repeat(func() { f.check("B", codexExecution, true, 100, 0, 1) })
				})
				t.Run("Late", func(t *testing.T) {
					f := newGuardianReplay(t, rebuild, reverse)
					f.child("B", treeChild, 200)
					f.request("G", 200)
					f.apply()
					f.check("B", codexExecution, true, 200, 1, 0)
					f.remove("B", "G")
					f.apply()
					f.check("B", codexExecution, true, 200, 1, 0)
					f.request("A", 200)
					f.request("G", 0)
					f.apply()
					f.check("A", codexGuardian, true, 200, 0, 0)
					f.remove("A")
					f.apply()
					f.check("B", codexExecution, true, 200, 0, 0)
					f.child("G", treeChild, 100, 200)
					f.apply()
					f.check("G", codexExecution, true, 0, 0, 0)
					f.repeat(func() { f.check("G", codexExecution, true, 0, 0, 0) })
				})
				t.Run("first match", func(t *testing.T) {
					f := newGuardianReplay(t, rebuild, reverse)
					f.child("B", treeChild, 100)
					f.apply()
					f.check("B", codexExecution, false, 100, 0, 0)
					f.remove("B")
					if reverse {
						f.apply()
						f.check("B", codexExecution, false, 100, 0, 0)
					}
					f.request("G", 100)
					f.apply()
					f.check("G", codexGuardian, true, 100, 0, 0)
					f.repeat(func() { f.check("G", codexGuardian, true, 100, 0, 0) })
					if rebuild {
						f.child("C", treeChild, 100)
						f.apply()
						f.check("C", codexExecution, true, 100, 1, 0)
					}
					f.remove("G")
					f.apply()
					if rebuild {
						f.check("C", codexExecution, true, 100, 1, 0)
						f.append("C", 200)
					} else {
						f.check("B", codexExecution, true, 100, 0, 0)
						f.child("C", treeChild, 100, 200)
					}
					f.apply()
					if rebuild {
						f.check("C", codexExecution, true, 100, 1, 0)
					} else {
						f.check("C", codexExecution, true, 0, 0, 0)
					}
				})
			})
		}
	}
	t.Run("Binding", testGuardianBinding)
	t.Run("live meeting after a disputed replacement", func(t *testing.T) {
		f := newGuardianReplay(t, false, false)
		f.child("B", treeChild, 100)
		f.raw("B", 100)
		f.apply()
		f.remove("B")
		f.child("C", treeChild, 200)
		f.apply()
		f.check("B", codexExecution, false, 100, 0, 1)
		f.request("G", 200)
		f.apply()
		f.check("C", codexExecution, true, 200, 1, 0)
		f.remove("G")
		f.apply()
		f.check("C", codexExecution, true, 200, 1, 0)
	})
	t.Run("same amount copy does not inherit a vote", func(t *testing.T) {
		f := newGuardianReplay(t, false, false)
		f.child("B", treeChild, 100, 200)
		f.request("G", 200)
		f.apply()
		f.check("B", codexExecution, true, 200, 1, 0)
		f.remove("G")
		f.apply()
		f.child("C", treeChild, 200)
		f.apply()
		f.check("C", codexExecution, true, 200, 1, 0)
		f.child("B", treeChild, 300)
		f.apply()
		f.check("C", codexExecution, true, 0, 0, 0)
		f.repeat(func() { f.check("C", codexExecution, true, 0, 0, 0) })
	})
}

type guardianReplay struct {
	t                *testing.T
	s                *Service
	index            *store.Store
	rebuild, reverse bool
}

func newGuardianReplay(t *testing.T, rebuild, reverse bool) *guardianReplay {
	f := newTreeFixture(t, true)
	return &guardianReplay{t, f.service, f.index, rebuild, reverse}
}

func (f *guardianReplay) path(name string) string {
	if f.reverse {
		name = map[string]string{"A": "z", "B": "y", "C": "x", "G": "w"}[name]
	}
	return treePath(f.s, name)
}

func (f *guardianReplay) child(name, id string, ns ...int64) {
	t := f.t
	lines := guardianChildLines(t, id, treeParent, "response", "origin", ns[0])
	for _, n := range ns[1:] {
		lines = append(lines, treeUsage(t, id, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(n, 10, 10), nil))
	}
	writeSource(t, f.path(name), lines...)
}

func (f *guardianReplay) append(name string, n int64) {
	appendSource(f.t, f.path(name), treeUsage(f.t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(n, 10, 10), nil))
}

func (f *guardianReplay) raw(name string, n int64) {
	appendSource(f.t, f.path(name), treeJSON(f.t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": treeTokens(n, 10, 10)}))
}

func (f *guardianReplay) request(name string, n int64) {
	lines := []string{treeMeta(f.t, treeParent, treeParent, nil)}
	if n > 0 {
		lines = append(lines, treeGuardian(f.t, "response", "origin", "gpt-5.4", n))
	}
	writeSource(f.t, f.path(name), lines...)
}

func (f *guardianReplay) remove(names ...string) {
	for _, name := range names {
		removeRollout(f.t, f.path(name))
	}
}

func (f *guardianReplay) apply() {
	t := f.t
	t.Helper()
	if _, err := session.Scan(t.Context(), f.index.DB, f.s.Home); err != nil {
		t.Fatal(err)
	}
	if f.rebuild {
		if _, warnings, err := f.s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
			t.Fatalf("rebuild: %v %v", warnings, err)
		}
	} else {
		scanFacts(t, f.s)
	}
}

func (f *guardianReplay) repeat(check func()) {
	t := f.t
	t.Helper()
	f.apply()
	check()
	now := f.s.Now
	root := filepath.Dir(f.s.Home)
	if err := f.s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	f.s = openIdentityService(t, root)
	f.s.Now = now
	f.rebuild = !f.rebuild
	f.apply()
	check()
	f.rebuild = !f.rebuild
}

func (f *guardianReplay) checkIndependent(input, count int64) {
	t := f.t
	t.Helper()
	total, err := f.s.Summary(t.Context())
	if err != nil || total.Tokens["input_tokens"] != input || total.Counts["events"] != count || slices.Contains(total.Warnings, codexResponseConflict) {
		t.Fatalf("independent executions: %+v %v", total, err)
	}
}

func (f *guardianReplay) check(holder, scope string, paired bool, n int64, votes, raw int) {
	t, s := f.t, f.s
	t.Helper()
	ctx := t.Context()
	digest := codexDigest("response")
	key, owner := codexLedgerKey(digest, codexExecution, treeChild), treeChild
	if paired {
		key = codexLedgerKey(digest, codexGuardian, treeParent)
	}
	if scope != codexExecution {
		owner = treeParent
	}
	rows := treeLedger(t, s)
	conflict := scope == "unplaced" || n == 0
	measured := int64(0)
	if n != 0 {
		measured = 1
	}
	if len(rows) != 1 || rows[0].key != key || rows[0].owner != owner || rows[0].scope != scope || rows[0].measured != (n != 0) || rows[0].input != n || rows[0].cached != 10*measured || rows[0].output != 10*measured || (rows[0].warning == codexResponseConflict) != conflict {
		t.Fatalf("expected %s %s %d, got %+v", key, scope, n, rows)
	}
	plan, err := s.planCodexProof(ctx, Inventory{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	sw, err := loadCodexLedgerSwap(ctx, tx, digest, plan.origin)
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	image := sw.old[key]
	if image.SourcePath != f.path(holder) || image.binding.Valid || image.fallback.Valid || len(sw.Snapshot.Groups) != 1 || len(sw.Snapshot.Unassigned) != 0 || identityCount(t, s, "SELECT COUNT(*) FROM usage_run_sources") != 0 {
		t.Fatalf("carrier=%s want %s run=%v fallback=%v groups=%d", filepath.Base(image.SourcePath), holder, image.binding, image.fallback, len(sw.Snapshot.Groups))
	}
	group := sw.Snapshot.Groups[0]
	members := map[string]codexResponseCandidate{}
	for _, m := range group.Members {
		c := m.Candidate
		if !m.Usage.complete() || c.Usage == nil || codexVectorValues(m.Usage.Value) != [6]int64{c.Usage.Input, 10, 10, 0, 0, c.Usage.Input + 10} || m.Generation == "" || members[m.ID].Source != "" {
			t.Fatalf("invalid member: %+v", m)
		}
		members[m.ID] = c
	}
	seen, local := 0, 0
	for _, edge := range group.Relations {
		if edge.State != codexConfirmed {
			continue
		}
		a, b := members[edge.From], members[edge.To]
		if edge.Kind == codexGuardianVote || edge.Kind == codexRawVote {
			if a.Usage == nil || b.Usage == nil || *a.Usage != *b.Usage || a.Usage.Input != n || (edge.Kind == codexRawVote && a.Source != b.Source) || (edge.Kind == codexGuardianVote && !codexMatchingRequester(a, b)) {
				t.Fatalf("wrong vote endpoints: %+v", edge)
			}
			if edge.Kind == codexGuardianVote {
				seen++
			} else {
				local++
			}
		}
	}
	if !group.Closed || group.Pending || seen != votes || local != raw {
		t.Fatalf("closed=%v pending=%v votes=%d raw=%d edges=%v", group.Closed, group.Pending, seen, local, group.Relations)
	}
	sum, err := s.Summary(ctx)
	if err != nil || sum.Counts["events"] != measured || sum.Tokens["input_tokens"] != n || slices.Contains(sum.Warnings, codexResponseConflict) != conflict {
		t.Fatalf("summary: %v %v %v %v", sum.Counts, sum.Tokens, sum.Warnings, err)
	}
	price, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
	if err != nil || int64(len(price.Invocations)) != measured {
		t.Fatalf("prices: %+v %v", price, err)
	}
	if n != 0 {
		p := price.Invocations[0]
		if p.EventKey != key || p.SessionID != owner || p.APIEquivalent.Amount == nil || p.Legacy.Tokens["input_tokens"] != n || sum.Pricing.APIEquivalent.Amount == nil || *sum.Pricing.APIEquivalent.Amount != *p.APIEquivalent.Amount {
			t.Fatalf("wrong price: %+v", p)
		}
		free := p.Subscription.Status == "free_activity"
		if free != (*p.APIEquivalent.Amount == "0.000000000") || free && (p.Subscription.QuotaEligibility != "excluded" || p.Subscription.QuotaReason != "guardian_free" || p.Subscription.PolicyID == "") || scope == "unplaced" && free {
			t.Fatalf("wrong Guardian policy: %+v", p.Subscription)
		}
	}
	calls, page, err := s.SessionInvocations(ctx, "codex", treeChild, 1, 1, false)
	own := int(measured)
	if scope != codexExecution {
		own = 0
	}
	if err != nil || page.Total != own || len(calls) != own {
		t.Fatalf("child page=%+v calls=%+v err=%v", page, calls, err)
	}
	child, err := s.SessionUsageSummary(ctx, "codex", treeChild)
	if err != nil || child.SessionTree == nil {
		t.Fatalf("child tree: %v", err)
	}
	parent, err := s.SessionUsageSummary(ctx, "codex", treeParent)
	if err != nil || parent.SessionTree == nil {
		t.Fatalf("parent tree: %v", err)
	}
	ct, pt := child.SessionTree, parent.SessionTree
	if n == 0 {
		if ct.Self != nil || ct.Total != nil || !slices.Contains(child.Warnings, codexResponseConflict) {
			t.Fatalf("unmeasured child: %+v", ct)
		}
		return
	}
	if scope == codexExecution {
		assertTreeTokens(t, ct.Self, n, 1, pricingComplete)
		if ct.RootSessionID != nil && *ct.RootSessionID == treeParent {
			assertTreeTokens(t, pt.Descendants, n, 1, pricingComplete)
			assertTreeTokens(t, pt.Total, n, 1, pricingComplete)
		}
	} else {
		assertTreeTokens(t, ct.Self, 0, 0, pricingComplete)
	}
	if pt.HasGuardian != (scope == codexGuardian) {
		t.Fatalf("unexpected Guardian subtotal: %+v", pt)
	}
	if scope == codexGuardian {
		assertTreeTokens(t, pt.Self, 0, 0, pricingComplete)
		assertTreeTokens(t, pt.Guardian, n, 1, pricingComplete)
		if pt.Total != nil {
			assertTreeTokens(t, pt.Total, n, 1, pricingComplete)
		}
	}
	if scope == "unplaced" {
		selection, err := s.ReadSessionRows(ctx, SessionRowsOptions{})
		if err != nil || len(selection.Sessions) != 0 || !slices.Contains(selection.Warnings, codexResponseConflict) {
			t.Fatalf("unplaced charge gained a session: %+v %v", selection, err)
		}
	}
}

func testGuardianBinding(t *testing.T) {
	f := newGuardianReplay(t, false, false)
	s, ctx := f.s, t.Context()
	now := pricingTime(treeAt)
	s.Now = func() time.Time { return now }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	start := func(name, mult string) int64 {
		p, err := s.Store.CreateProvider(ctx, store.Provider{Name: name, Endpoint: "https://fixture.invalid", CredentialRef: "fixture", Multiplier: mult})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.RecordSelection(ctx, store.Selection{Client: "codex", ProviderID: p.ID, SelectedAt: now.Add(-time.Second), MultiplierSnapshot: mult}); err != nil {
			t.Fatal(err)
		}
		run, _, err := s.StartRun(ctx, "codex", os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	first := start("first", "2")
	f.child("B", treeChild, 100)
	const independent = treeOther
	writeSource(t, f.path("C"), treeMeta(t, independent, independent, nil), treeUsage(t, independent, independent, "own", "own", "response", "gpt-5.4", treeTokens(42, 1, 1), nil))
	f.apply()
	if err := s.EndRun(ctx, first, "codex", now); err != nil {
		t.Fatal(err)
	}
	d := codexDigest("response")
	b := codexLedgerKey(d, codexExecution, treeChild)
	g := codexLedgerKey(d, codexGuardian, treeParent)
	c := codexLedgerKey(d, codexExecution, independent)
	fixture := ledgerSwapFixture{s: s}
	check := func(key string, input, run int64, provider, mult string) {
		t.Helper()
		f.checkIndependent(input+42, 2)
		fixture.checkRun(t, key, f.path("B"), input, run, 0, provider, mult)
		fixture.checkRun(t, c, f.path("C"), 42, first, 0, "first", "2")
		read, err := s.openProjectedPricingRead(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		defer read.tx.Rollback()
		var calls quota.ValuationInput
		if err := read.visit(ctx, InvocationPricingFilter{}, func(e storedEvent, at time.Time) error { return read.addQuotaCall(&calls, e, at) }); err != nil {
			t.Fatal(err)
		}
		if len(calls.Calls) != 2 {
			t.Fatalf("quota calls: %+v", calls.Calls)
		}
		for _, call := range calls.Calls {
			if call.Eligibility != quota.EligibilityExcluded || !call.PriceComplete || call.Amount == "" {
				t.Fatalf("unverified channel or amount: %+v", call)
			}
		}
	}
	check(b, 100, first, "first", "2")
	f.request("G", 100)
	f.apply()
	check(g, 100, first, "first", "2")
	f.remove("G")
	f.apply()
	check(g, 100, first, "first", "2")
	f.rebuild = true
	f.apply()
	check(g, 100, first, "first", "2")
	f.request("G", 0)
	f.apply()
	check(b, 100, first, "first", "2")
	second := start("second", "3")
	offset := identityCount(t, s, "SELECT source_offset FROM usage_events WHERE event_key=?", b)
	f.child("B", treeChild, 200)
	f.apply()
	if identityCount(t, s, "SELECT count(*) FROM usage_run_sources WHERE path=? AND run_id=?", f.path("B"), first) != 0 || identityCount(t, s, "SELECT source_offset FROM usage_events WHERE event_key=?", b) != offset {
		t.Fatal("same-offset rewrite retained the old range")
	}
	check(b, 200, 0, "", "")
	if err := s.EndRun(ctx, second, "codex", now); err != nil {
		t.Fatal(err)
	}
	check(b, 200, second, "second", "3")
}
