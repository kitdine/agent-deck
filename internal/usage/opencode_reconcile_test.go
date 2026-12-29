package usage

import (
	"database/sql"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/store"
)

func reconcileFixture(t *testing.T, sessions map[string][]LogicalHistoryRecord) *pagesFixture {
	t.Helper()
	f := newPagesFixture(t)
	f.sessions = sessions
	return f
}

func reconcileRead(t *testing.T, f *pagesFixture, options OpenCodeReconcileOptions) OpenCodeReconcileReport {
	t.Helper()
	tx, err := f.core.DB.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	report, err := ReadOpenCodeReconciliation(t.Context(), tx, f.container, options)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func reconcileSession(t *testing.T, report OpenCodeReconcileReport, id string) OpenCodeReconcileSession {
	t.Helper()
	for _, session := range report.Sessions {
		if session.NativeID == id {
			return session
		}
	}
	t.Fatalf("missing session %q in %+v", id, report.Sessions)
	return OpenCodeReconcileSession{}
}

func reconcileVector(input, output, reasoning, cacheRead, cacheWrite int64) NativeTokens {
	return NativeTokens{Input: &input, Output: &output, Reasoning: &reasoning, CacheRead: &cacheRead, CacheWrite: &cacheWrite}
}

func reconcileRecord(id, provider, model string, at time.Time, tokens NativeTokens) LogicalCurrentRecord {
	return LogicalCurrentRecord{Key: "opencode:" + id, Classification: LogicalCurrentAttributed, Provider: provider, Model: model, At: at, Native: tokens}
}

func reconcilePublish(f *pagesFixture, round pagesRound, session, stage string, cumulative NativeTokens, project *LogicalHistoryProject, n int) {
	f.t.Helper()
	repeated, err := f.usage.PublishCurrentProjection(f.t.Context(), round.current(), LogicalCurrentProjection{
		Mark: round.marks[session], Stage: stage, View: "reconcile-view", Head: "reconcile-head",
		Records: n, Cumulative: cumulative, Project: project, ObservedAt: adaptertest.Clock(),
	})
	if err != nil || repeated {
		f.t.Fatalf("publish %s: repeated=%t, err=%v", session, repeated, err)
	}
}

func reconcileFinalize(f *pagesFixture, round pagesRound, session string, cumulative NativeTokens, project *LogicalHistoryProject, records ...LogicalCurrentRecord) {
	f.t.Helper()
	stage := f.begin(round, session)
	f.stage(round, session, stage, "reconcile-view", records...)
	reconcilePublish(f, round, session, stage, cumulative, project, len(records))
}

func assertReconcileVector(t *testing.T, name string, got *NativeTokens, want NativeTokens) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: no vector, want %v", name, reconcileCounts(want))
	}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("%s: got %v, want %v", name, reconcileCounts(*got), reconcileCounts(want))
	}
}

func reconcileCounts(tokens NativeTokens) [5]string {
	var out [5]string
	for i, v := range tokens.counts() {
		out[i] = count(v)
	}
	return out
}

func TestOpenCodeReconcileProjectsAndDimensions(t *testing.T) {
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"alpha": nil, "beta": nil, "zero": nil})
	round := f.round("sweep-1", "")
	f.sweepMember(round, "alpha", 1)
	p1, p2 := &LogicalHistoryProject{ID: "p1", Label: "Same name"}, &LogicalHistoryProject{ID: "p2", Label: "Same name"}
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	beforeMidnight := time.Date(2026, 8, 18, 6, 59, 0, 0, time.UTC)
	afterMidnight := beforeMidnight.Add(2 * time.Minute)
	otherDay := afterMidnight.AddDate(0, 0, 1)
	a := reconcileRecord("a", "provider-a", "model-x", beforeMidnight, reconcileVector(40, 10, 2, 24, 0))
	b := reconcileRecord("b", "provider-b", "model-x", afterMidnight, reconcileVector(60, 14, 1, 40, 0))
	c := reconcileRecord("c", "provider-b", "model-x", afterMidnight, reconcileVector(100, 24, 3, 64, 0))
	unattributed := reconcileRecord("unattributed", "", "model-x", otherDay, reconcileVector(999, 999, 999, 999, 999))
	unattributed.Classification = string(ingest.OpenCodeMissingAttribution)
	inherited := reconcileRecord("inherited", "provider-a", "model-x", otherDay, reconcileVector(999, 999, 999, 999, 999))
	inherited.Classification = string(ingest.OpenCodeInherited)
	presenceOnly := LogicalCurrentRecord{Key: "opencode:user", Classification: string(ingest.OpenCodeUnsupportedMessage)}
	reconcileFinalize(f, round, "alpha", reconcileVector(120, 19, 3, 64, 0), p1, a, b, unattributed, inherited, unsettled("pending"), presenceOnly)
	reconcileFinalize(f, round, "beta", reconcileVector(80, 29, 3, 64, 0), p1, c)
	reconcileFinalize(f, round, "zero", reconcileVector(0, 0, 0, 0, 0), p2)
	early := adaptertest.Clock().Add(time.Hour)
	late := early.Add(time.Hour)
	for _, check := range []struct {
		session string
		at      time.Time
	}{{"alpha", late}, {"beta", early}, {"zero", late}} {
		confirmation := LogicalCurrentCheck{Mark: round.marks[check.session], Head: "reconcile-head", ResumeDigest: "resume-1", VerifiedAt: check.at}
		if err := f.usage.ConfirmCurrentMember(t.Context(), round.current(), confirmation); err != nil {
			t.Fatal(err)
		}
	}

	report := reconcileRead(t, f, OpenCodeReconcileOptions{Location: location})
	alpha, beta, zero := reconcileSession(t, report, "alpha"), reconcileSession(t, report, "beta"), reconcileSession(t, report, "zero")
	assertReconcileVector(t, "alpha C", alpha.Cumulative, reconcileVector(120, 19, 3, 64, 0))
	assertReconcileVector(t, "alpha A", alpha.Attributed, reconcileVector(100, 24, 3, 64, 0))
	assertReconcileVector(t, "alpha C-A", alpha.Difference, reconcileVector(20, -5, 0, 0, 0))
	assertReconcileVector(t, "beta C-A", beta.Difference, reconcileVector(-20, 5, 0, 0, 0))
	assertReconcileVector(t, "known empty session A", zero.Attributed, reconcileVector(0, 0, 0, 0, 0))
	if alpha.Comparison != OpenCodeComparisonMixed || beta.Comparison != OpenCodeComparisonMixed || zero.Comparison != OpenCodeComparisonEqual {
		t.Fatalf("comparisons: %s, %s, %s", alpha.Comparison, beta.Comparison, zero.Comparison)
	}
	if want := (OpenCodeReconcileCoverage{Pending: 1, Unattributed: 1}); report.Totals.Coverage == nil || *report.Totals.Coverage != want {
		t.Fatalf("record coverage %+v, want %+v", report.Totals.Coverage, want)
	}
	if len(report.Projects) != 2 || report.Projects[0].NativeID != "p1" || report.Projects[1].NativeID != "p2" {
		t.Fatalf("same-name projects merged or out of order: %+v", report.Projects)
	}
	p := report.Projects[0]
	assertReconcileVector(t, "p1 C", p.Cumulative, reconcileVector(200, 48, 6, 128, 0))
	assertReconcileVector(t, "p1 A", p.Attributed, reconcileVector(200, 48, 6, 128, 0))
	assertReconcileVector(t, "p1 net C-A", p.Difference, reconcileVector(0, 0, 0, 0, 0))
	if p.PositiveSessions != 2 || p.NegativeSessions != 2 || p.ComparableSessions != 2 || p.NotComparableSessions == nil || *p.NotComparableSessions != 0 || p.Comparison != OpenCodeComparisonEqual {
		t.Fatalf("project lost session directions: %+v", p.OpenCodeReconcileScope)
	}
	if len(report.Providers) != 2 || len(report.Models) != 2 || len(report.Days) != 2 ||
		report.Models[0].ProviderID != "provider-a" || report.Models[1].ProviderID != "provider-b" ||
		report.Models[0].ModelID != "model-x" || report.Models[1].ModelID != "model-x" ||
		report.Timezone != "America/Los_Angeles" || report.Days[0].Day != "2026-08-18" || report.Days[1].Day != "2026-08-17" {
		t.Fatalf("unexpected dimensions: providers=%+v models=%+v days=%+v", report.Providers, report.Models, report.Days)
	}
	for _, test := range []struct {
		name string
		got  NativeTokens
		want NativeTokens
	}{
		{"provider a", report.Providers[0].Attributed, reconcileVector(40, 10, 2, 24, 0)},
		{"provider b", report.Providers[1].Attributed, reconcileVector(160, 38, 4, 104, 0)},
		{"model a/x", report.Models[0].Attributed, reconcileVector(40, 10, 2, 24, 0)},
		{"model b/x", report.Models[1].Attributed, reconcileVector(160, 38, 4, 104, 0)},
		{"local Aug 17", report.Days[1].Attributed, reconcileVector(40, 10, 2, 24, 0)},
		{"local Aug 18", report.Days[0].Attributed, reconcileVector(160, 38, 4, 104, 0)},
	} {
		assertReconcileVector(t, test.name, &test.got, test.want)
	}
	for _, check := range []struct {
		scope, got string
		want       time.Time
	}{
		{"slot", report.Totals.VerifiedAt, early},
		{"project p1", report.Projects[0].VerifiedAt, early},
		{"project p2", report.Projects[1].VerifiedAt, late},
		{"provider a", report.Providers[0].VerifiedAt, late},
		{"provider b", report.Providers[1].VerifiedAt, early},
		{"model a/x", report.Models[0].VerifiedAt, late},
		{"model b/x", report.Models[1].VerifiedAt, early},
		{"local Aug 17", report.Days[1].VerifiedAt, late},
		{"local Aug 18", report.Days[0].VerifiedAt, early},
	} {
		if want := historyTime(check.want); check.got != want {
			t.Errorf("%s earliest check = %q, want %q", check.scope, check.got, want)
		}
	}
	only := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "p1", SessionID: alpha.ID, Location: location})
	if len(only.Sessions) != 1 || only.Sessions[0].ID != alpha.ID || only.Totals.PositiveSessions != 1 || only.Totals.NegativeSessions != 1 {
		t.Fatalf("filters did not scope the groups: %+v", only)
	}
	assertReconcileVector(t, "filtered model b/x", &only.Models[1].Attributed, reconcileVector(60, 14, 1, 40, 0))
	mismatch := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: zero.ProjectID, SessionID: "alpha"})
	if len(mismatch.Sessions)+len(mismatch.Projects)+len(mismatch.Models) != 0 || mismatch.Totals.Attributed != nil {
		t.Fatalf("mismatched project and session should have no matches: %+v", mismatch)
	}
}

func TestOpenCodeReconcileUnassignedPendingMember(t *testing.T) {
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{
		"ready":       {historyRecord("booked-ready", 3, 1, "ready")},
		"later":       {historyRecord("booked-later", 7, 1, "later")},
		"projectless": nil,
	})
	alpha := &LogicalHistoryProject{ID: "alpha", Label: "Alpha", UpdatedAt: adaptertest.Clock()}
	round := f.round("first", "")
	for _, id := range []string{"ready", "later"} {
		page := f.page(round, id, 0, 1)
		page.Project = alpha
		f.commit(round, page)
	}
	f.sweepMember(round, "projectless", 1)
	reconcileFinalize(f, round, "projectless", reconcileVector(0, 0, 0, 0, 0), nil)
	amount := reconcileVector(3, 2, 1, 4, 5)
	current := reconcileRecord("booked-ready", "provider", "model", adaptertest.Clock(), amount)
	reconcileFinalize(f, round, "ready", amount, alpha, current)
	failure := LogicalCurrentFailure{Mark: round.marks["later"], Reason: CurrentViewTimeout, At: adaptertest.Clock()}
	if _, err := f.usage.RecordCurrentUnavailable(t.Context(), round.current(), failure); err != nil {
		t.Fatal(err)
	}
	f.finish(round)
	f.total(10)

	all := reconcileRead(t, f, OpenCodeReconcileOptions{Location: time.UTC})
	later := reconcileSession(t, all, "later")
	if !all.RosterKnown || all.Totals.Status != LogicalCurrentPending || all.Totals.PendingCount == nil || *all.Totals.PendingCount != 1 ||
		all.Totals.NotComparableSessions == nil || *all.Totals.NotComparableSessions != 1 ||
		later.MemberState != "present" || later.Status != LogicalCurrentPending || later.ProjectID != "" || later.Attributed != nil || later.LastSnapshot != nil {
		t.Fatalf("slot did not preserve the in-roster pending session with an unknown current project: %+v", later)
	}
	filtered := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "alpha", Location: time.UTC})
	if len(all.Projects) != 1 || len(filtered.Projects) != 1 || len(filtered.Sessions) != 1 || filtered.Sessions[0].NativeID != "ready" {
		t.Fatalf("project membership used historical attribution: all=%+v filtered=%+v", all.Projects, filtered.Sessions)
	}
	assertGap := func(t *testing.T, scope OpenCodeReconcileScope) {
		t.Helper()
		if scope.Status != LogicalCurrentPending || scope.PendingCount != nil || scope.UnavailableCount != nil || scope.NotComparableSessions != nil {
			t.Fatalf("unknown project membership looked settled: status=%s pending known=%t unavailable known=%t not comparable known=%t",
				scope.Status, scope.PendingCount != nil, scope.UnavailableCount != nil, scope.NotComparableSessions != nil)
		}
	}
	t.Run("ProjectList", func(t *testing.T) {
		assertGap(t, all.Projects[0].OpenCodeReconcileScope)
		assertReconcileVector(t, "verified project subtotal", all.Projects[0].Attributed, amount)
	})
	t.Run("ProjectFilter", func(t *testing.T) {
		assertGap(t, filtered.Totals)
		assertGap(t, filtered.Projects[0].OpenCodeReconcileScope)
		assertReconcileVector(t, "verified scope subtotal", filtered.Totals.Attributed, amount)
	})
	for _, dimension := range []struct {
		name string
		rows []OpenCodeReconcileDetail
	}{
		{"Provider", filtered.Providers},
		{"Model", filtered.Models},
		{"Day", filtered.Days},
	} {
		t.Run(dimension.name, func(t *testing.T) {
			assertGap(t, filtered.Totals)
			if len(dimension.rows) != 1 {
				t.Fatalf("expected a single attributed row, got %+v", dimension.rows)
			}
			assertReconcileVector(t, "partial detail subtotal", &dimension.rows[0].Attributed, amount)
		})
	}
	t.Run("ExactSessionFilter", func(t *testing.T) {
		known := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "alpha", SessionID: "ready"})
		if len(known.Sessions) != 1 || known.Totals.Status != LogicalCurrentReady || known.Totals.PendingCount == nil || *known.Totals.PendingCount != 0 {
			t.Fatalf("an unrelated pending member contaminated an exact session filter: %+v", known.Totals)
		}
		unknown := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "alpha", SessionID: "later"})
		assertGap(t, unknown.Totals)
		if len(unknown.Sessions) != 0 || unknown.Totals.Attributed != nil {
			t.Fatalf("unverified project membership produced a row or a subtotal: %+v", unknown)
		}
	})

	next := f.round("second", "first")
	beta := &LogicalHistoryProject{ID: "beta", Label: "Beta"}
	laterRecord := reconcileRecord("booked-later", "provider", "model", adaptertest.Clock(), amount)
	reconcileFinalize(f, next, "later", amount, beta, laterRecord)
	recovered := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "alpha"})
	if len(recovered.Sessions) != 1 || recovered.Totals.Status != LogicalCurrentReady || recovered.Totals.PendingCount == nil || *recovered.Totals.PendingCount != 0 ||
		recovered.Totals.NotComparableSessions == nil || *recovered.Totals.NotComparableSessions != 0 {
		t.Fatalf("new current project proof did not clear the coverage gap: %+v", recovered.Totals)
	}
	assertReconcileVector(t, "recovered Alpha subtotal", recovered.Totals.Attributed, amount)
}

func TestOpenCodeReconcileUnknownUndatedAndOverflow(t *testing.T) {
	h1 := undatedRecord("retained-large", math.MaxInt64, 1, "large")
	h2 := undatedRecord("retained-small", 1, 1, "small")
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"native": {h1, h2}, "positive": nil, "negative": nil})
	round := f.round("sweep-1", "")
	f.sweepMember(round, "native", 1)
	now := adaptertest.Clock()

	dating := reconcileVector(math.MaxInt64, 4, 1, 0, 0)
	dating.CacheRead = nil
	undated := reconcileVector(1, 5, 0, 7, 0)
	undated.Reasoning = nil
	c := reconcileVector(math.MaxInt64, 9, 3, 8, 0)
	c.Reasoning = nil
	reconcileFinalize(f, round, "native", c, &LogicalHistoryProject{ID: "native-project"},
		reconcileRecord("dated", "provider", "model", now, dating),
		reconcileRecord("qualified-compaction", "provider", "model", time.Time{}, undated))

	report := reconcileRead(t, f, OpenCodeReconcileOptions{SessionID: "native", Location: time.UTC})
	session := report.Sessions[0]
	wantA := reconcileVector(0, 9, 0, 0, 0)
	wantA.Input, wantA.Reasoning, wantA.CacheRead = nil, nil, nil
	wantD := reconcileVector(0, 0, 0, 0, 0)
	wantD.Input, wantD.Reasoning, wantD.CacheRead = nil, nil, nil
	assertReconcileVector(t, "known C", session.Cumulative, c)
	assertReconcileVector(t, "overflow or missing A", session.Attributed, wantA)
	assertReconcileVector(t, "only comparable columns of C-A", session.Difference, wantD)
	assertReconcileVector(t, "frozen retained overflow", session.Retained, NativeTokens{Reasoning: new(int64)})
	if session.Coverage == nil || session.Coverage.WithoutUsageDate != 1 || session.Comparison != OpenCodeComparisonEqual ||
		len(report.Days) != 1 || len(report.Models) != 1 || len(report.Projects) != 1 || report.Projects[0].Label != "native-project" {
		t.Fatalf("unexpected unknown/undated projection: %+v", report)
	}
	assertReconcileVector(t, "undated excluded from days", &report.Days[0].Attributed, dating)
	assertReconcileVector(t, "undated included in model total", &report.Models[0].Attributed, wantA)
	assertReconcileVector(t, "project compares matched columns only", report.Projects[0].Cumulative, wantA)
	f.total(0) // undated history and all current rows are outside the dated ledger.

	// Both sessions are individually representable; neither project subtotal
	// can fit its input column. Other columns and the directions still survive.
	p := &LogicalHistoryProject{ID: "overflow"}
	reconcileFinalize(f, round, "positive", reconcileVector(math.MaxInt64, 2, 0, 0, 0), p,
		reconcileRecord("positive", "provider", "pos", now, reconcileVector(math.MaxInt64-1, 2, 0, 0, 0)))
	reconcileFinalize(f, round, "negative", reconcileVector(1, 5, 0, 0, 0), p,
		reconcileRecord("negative", "provider", "neg", now, reconcileVector(2, 5, 0, 0, 0)))
	overflow := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "overflow", Location: time.UTC})
	pos, neg := reconcileSession(t, overflow, "positive"), reconcileSession(t, overflow, "negative")
	assertReconcileVector(t, "positive C-A", pos.Difference, reconcileVector(1, 0, 0, 0, 0))
	assertReconcileVector(t, "negative C-A", neg.Difference, reconcileVector(-1, 0, 0, 0, 0))
	if pos.Comparison != OpenCodeComparisonPositive || neg.Comparison != OpenCodeComparisonNegative {
		t.Fatalf("positive=%s negative=%s", pos.Comparison, neg.Comparison)
	}
	project := overflow.Projects[0]
	wantSubtotal, wantDifference := reconcileVector(0, 7, 0, 0, 0), reconcileVector(0, 0, 0, 0, 0)
	wantSubtotal.Input, wantDifference.Input = nil, nil
	assertReconcileVector(t, "project C overflow", project.Cumulative, wantSubtotal)
	assertReconcileVector(t, "project A overflow", project.Attributed, wantSubtotal)
	assertReconcileVector(t, "project difference after overflow", project.Difference, wantDifference)
	assertReconcileVector(t, "provider overflow", &overflow.Providers[0].Attributed, wantSubtotal)
	assertReconcileVector(t, "day overflow", &overflow.Days[0].Attributed, wantSubtotal)
	if project.PositiveSessions != 1 || project.NegativeSessions != 1 {
		t.Fatalf("overflow hid directions: %+v", project)
	}
}

func TestOpenCodeReconcilePublishedAxes(t *testing.T) {
	older := historyRecord("same", 10, 1, "old")
	newer := historyRecord("same", 12, 2, "new")
	removed := historyRecord("removed", 2, 1, "removed")
	never := undatedRecord("never-dated", 7, 1, "never-dated")
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"kept": {newer, removed}, "never": {never}})
	p := &LogicalHistoryProject{ID: "project", UpdatedAt: adaptertest.Clock()}
	first := f.round("sweep-1", "")
	f.sweepMember(first, "kept", 1)
	neverPage := f.page(first, "never", 0, 1)
	neverPage.Project = p
	f.commit(first, neverPage)
	f.finish(first)

	f.sessions["kept"] = []LogicalHistoryRecord{older}
	round := f.round("sweep-2", "sweep-1")
	f.roster(round, 0)
	ten := reconcileVector(10, 0, 0, 0, 0)
	records := currentRecords(older)
	records[0].Native = ten
	records[0].Provider, records[0].Model = "restored-provider", "restored-model"
	records[0].At = older.At.AddDate(0, 0, -1)
	reconcileFinalize(f, round, "kept", ten, p, records...)
	read := func() OpenCodeReconcileReport {
		return reconcileRead(t, f, OpenCodeReconcileOptions{SessionID: "kept", Location: time.UTC})
	}
	before := read()
	old := before.Sessions[0]
	assertReconcileVector(t, "restored C", old.Cumulative, ten)
	assertReconcileVector(t, "restored A (older than the ledger)", old.Attributed, ten)
	assertReconcileVector(t, "restored C-A", old.Difference, reconcileVector(0, 0, 0, 0, 0))
	assertReconcileVector(t, "retained subset", old.Retained, removed.Native)
	if len(before.Models) != 1 || before.Models[0].ProviderID != "restored-provider" || before.Models[0].ModelID != "restored-model" ||
		len(before.Days) != 1 || before.Days[0].Day != records[0].At.UTC().Format(time.DateOnly) {
		t.Fatalf("restored dimensions did not come from the current view: models=%+v days=%+v", before.Models, before.Days)
	}
	assertReconcileVector(t, "restored model", &before.Models[0].Attributed, ten)
	assertReconcileVector(t, "restored day", &before.Days[0].Attributed, ten)
	f.total(14)

	staged := reconcileRecord("unpublished", "staged-provider", "staged-model", adaptertest.Clock(), reconcileVector(200, 0, 0, 0, 0))
	stage := f.begin(round, "kept")
	f.stage(round, "kept", stage, "reconcile-view", staged)
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Fatal("staging leaked into the published reconciliation")
	}

	// Only history sees the correction and the newly booked key. The last
	// published reconciliation, including retained and its date, stays put.
	f.sessions["kept"] = []LogicalHistoryRecord{historyRecord("same", 13, 3, "newer"), historyRecord("added", 5, 1, "added")}
	f.sweepMember(round, "kept", 1)
	f.sweepMember(round, "never", 1)
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Fatal("history changed the published reconciliation")
	}
	f.total(20)
	checkedAt := adaptertest.Clock().Add(time.Hour)
	check := LogicalCurrentCheck{Mark: round.marks["kept"], Head: "reconcile-head", ResumeDigest: "resume-1", VerifiedAt: checkedAt}
	if err := f.usage.ConfirmCurrentMember(t.Context(), round.current(), check); err != nil {
		t.Fatal(err)
	}
	checked := read().Sessions[0]
	if checked.ObservedAt != old.ObservedAt || checked.RetainedAt != old.RetainedAt || checked.VerifiedAt != historyTime(checkedAt) {
		t.Fatalf("head verification changed observation or retained time: %+v", checked)
	}

	failure := LogicalCurrentFailure{Mark: round.marks["kept"], Reason: CurrentViewTimeout, At: checkedAt}
	if _, err := f.usage.RecordCurrentUnavailable(t.Context(), round.current(), failure); err != nil {
		t.Fatal(err)
	}
	pending := read().Sessions[0]
	if pending.Status != LogicalCurrentPending || pending.Cumulative != nil || pending.Attributed != nil || pending.Difference != nil ||
		pending.Retained != nil || pending.ObservedAt != "" || pending.VerifiedAt != "" || pending.LastSnapshot == nil ||
		pending.LastSnapshot.ObservedAt != old.ObservedAt || !reflect.DeepEqual(pending.LastSnapshot.OpenCodeReconcileAmounts, old.OpenCodeReconcileAmounts) {
		t.Fatalf("timeout is not an absent or current view: %+v", pending)
	}
	f.finish(round)

	clear(f.sessions)
	absentRound := f.round("sweep-3", "sweep-2")
	f.roster(absentRound, 2)
	absentReport := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "project"})
	for _, id := range []string{"kept", "never"} {
		lost := reconcileSession(t, absentReport, id)
		if lost.Status != LogicalCurrentAbsent || lost.MemberState != "absent" || lost.Cumulative != nil ||
			lost.Attributed != nil || lost.Difference != nil || lost.RetainedAt == "" || lost.VerifiedAt != "" {
			t.Fatalf("absence did not separate the views: %+v", lost)
		}
	}
	lost := reconcileSession(t, absentReport, "kept")
	twenty := int64(20)
	assertReconcileVector(t, "all dated history frozen on absence", lost.Retained, NativeTokens{Input: &twenty, Reasoning: new(int64)})
	assertReconcileVector(t, "never finalized: undated history retained", reconcileSession(t, absentReport, "never").Retained, never.Native)
	if lost.LastSnapshot == nil || !reflect.DeepEqual(lost.LastSnapshot.OpenCodeReconcileAmounts, old.OpenCodeReconcileAmounts) ||
		reconcileSession(t, absentReport, "never").LastSnapshot != nil || len(absentReport.Models) != 0 || len(absentReport.Days) != 0 ||
		absentReport.Totals.ComparableSessions != 0 || absentReport.Totals.NotComparableSessions != nil {
		t.Fatalf("absence leaked cached amounts into current groups: %+v", absentReport)
	}
	projectRetained := int64(27)
	assertReconcileVector(t, "project retained including absent members", absentReport.Projects[0].Retained, NativeTokens{Input: &projectRetained, Reasoning: new(int64)})
	f.finish(absentRound)
	empty := reconcileRead(t, f, OpenCodeReconcileOptions{})
	if !empty.CurrentEmpty || len(empty.Sessions) != 2 || empty.Totals.NotComparableSessions == nil || *empty.Totals.NotComparableSessions != 0 {
		t.Fatalf("confirmed empty source lost the retained sessions: %+v", empty)
	}
	assertReconcileVector(t, "confirmed empty current A", empty.Totals.Attributed, reconcileVector(0, 0, 0, 0, 0))
	assertReconcileVector(t, "confirmed empty retained history", empty.Totals.Retained, NativeTokens{Input: &projectRetained, Reasoning: new(int64)})

	f.sessions["kept"] = []LogicalHistoryRecord{older}
	restore := f.round("sweep-4", "")
	f.roster(restore, 0)
	reconcileFinalize(f, restore, "kept", ten, p, records...)
	f.sweepMember(restore, "kept", 1)
	f.finish(restore)
	f.total(20)
	recovered := read().Sessions[0]
	assertReconcileVector(t, "restored current A", recovered.Attributed, ten)
	if recovered.Status != LogicalCurrentReady || recovered.LastSnapshot != nil {
		t.Fatalf("restored key did not become current again: %+v", recovered)
	}
	summary, err := New(f.core, t.TempDir()).Summary(t.Context())
	if err != nil || summary.Tokens["input_tokens"] != 20 || summary.Counts["events"] != 3 {
		t.Fatalf("combined history must count only its dated ledger: tokens=%+v counts=%+v error=%v", summary.Tokens, summary.Counts, err)
	}
}

func TestOpenCodeReconcileRetainedPresenceAndProjectUnknowns(t *testing.T) {
	stillPresent := historyRecord("pending-again", 7, 1, "first-completion")
	large := undatedRecord("removed-large", math.MaxInt64, 1, "large")
	small := undatedRecord("removed-small", 1, 1, "small")
	large.Native = reconcileVector(math.MaxInt64, 1, 0, 0, 0)
	small.Native = reconcileVector(1, 2, 0, 3, 4)
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"active": {stillPresent, large, small}, "empty": nil})
	round := f.round("sweep", "")
	f.sweepMember(round, "active", 3)
	project := &LogicalHistoryProject{ID: "p"}
	zero := reconcileVector(0, 0, 0, 0, 0)
	// The first completion still counts in history, but a pending current
	// record with the same key belongs to neither A nor the retained subset.
	reconcileFinalize(f, round, "active", reconcileVector(7, 0, 0, 0, 0), project, unsettled("pending-again"))
	reconcileFinalize(f, round, "empty", zero, project)
	report := reconcileRead(t, f, OpenCodeReconcileOptions{})
	active := reconcileSession(t, report, "active")
	want := reconcileVector(0, 3, 0, 3, 4)
	want.Input = nil
	assertReconcileVector(t, "pending is excluded from A", active.Attributed, zero)
	assertReconcileVector(t, "retained includes only disappeared keys", active.Retained, want)
	assertReconcileVector(t, "project retained overflow stays unknown", report.Projects[0].Retained, want)
	if active.Coverage == nil || active.Coverage.Pending != 1 || len(report.Models) != 0 || len(report.Days) != 0 {
		t.Fatalf("pending and retained records leaked into attributed details: %+v", report)
	}
	f.total(7)
}

func TestOpenCodeReconcileProjectRemainsCurrentAfterUnassignedAbsence(t *testing.T) {
	booked := historyRecord("booked", 7, 1, "booked")
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"active": nil, "gone": {booked}})
	first := f.round("first", "")
	f.sweepMember(first, "active", 1)
	f.sweepMember(first, "gone", 1)
	project := &LogicalHistoryProject{ID: "p"}
	amount := reconcileVector(3, 2, 1, 4, 5)
	current := reconcileRecord("live", "provider", "model", adaptertest.Clock(), amount)
	reconcileFinalize(f, first, "active", amount, project, current)
	f.finish(first)

	// The history page was accepted without a project, and the session
	// disappeared before any current view was published for it.
	delete(f.sessions, "gone")
	next := f.round("second", "first")
	f.roster(next, 1)
	f.sweepMember(next, "active", 1)
	f.finish(next)

	all := reconcileRead(t, f, OpenCodeReconcileOptions{})
	gone := reconcileSession(t, all, "gone")
	if !all.RosterKnown || gone.Status != LogicalCurrentAbsent || gone.MemberState != "absent" || gone.ProjectID != "" || gone.LastSnapshot != nil {
		t.Fatalf("expected a confirmed absence without project or current snapshot: %+v", gone)
	}
	assertReconcileVector(t, "retained unassigned history", gone.Retained, booked.Native)
	f.total(7)

	filtered := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "p"})
	if len(all.Projects) != 1 || all.Projects[0].NativeID != "p" || len(filtered.Sessions) != 1 || filtered.Sessions[0].NativeID != "active" {
		t.Fatalf("expected only the active session in project p: projects=%+v sessions=%+v", all.Projects, filtered.Sessions)
	}
	for _, check := range []struct {
		name  string
		scope OpenCodeReconcileScope
	}{
		{"project list", all.Projects[0].OpenCodeReconcileScope},
		{"project filter", filtered.Totals},
	} {
		scope := check.scope
		if scope.Status != LogicalCurrentReady || scope.PendingCount == nil || *scope.PendingCount != 0 ||
			scope.UnavailableCount == nil || *scope.UnavailableCount != 0 || scope.NotComparableSessions == nil || *scope.NotComparableSessions != 0 || scope.ComparableSessions != 1 {
			t.Errorf("%s: confirmed unassigned absence reduced project coverage, got status %s", check.name, scope.Status)
		}
		assertReconcileVector(t, check.name+" subtotal", scope.Attributed, amount)
	}
}

func TestOpenCodeReconcileAssignedPendingPreservesProjectCoverage(t *testing.T) {
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"alpha": nil, "beta": nil})
	first := f.round("first", "")
	amount := reconcileVector(3, 2, 1, 4, 5)
	for _, id := range []string{"alpha", "beta"} {
		f.sweepMember(first, id, 1)
		project := &LogicalHistoryProject{ID: id}
		current := reconcileRecord(id, "provider", "model", adaptertest.Clock(), amount)
		reconcileFinalize(f, first, id, amount, project, current)
	}
	f.finish(first)

	// Beta's next current view times out, keeping its last published project
	// and snapshot. Its membership is still known for project coverage.
	next := f.round("second", "first")
	f.roster(next, 0)
	failure := LogicalCurrentFailure{Mark: next.marks["beta"], Reason: CurrentViewTimeout, At: adaptertest.Clock().Add(time.Minute)}
	if _, err := f.usage.RecordCurrentUnavailable(t.Context(), next.current(), failure); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha", "beta"} {
		f.sweepMember(next, id, 1)
	}
	f.finish(next)

	all := reconcileRead(t, f, OpenCodeReconcileOptions{})
	pending := reconcileSession(t, all, "beta")
	if !all.RosterKnown || pending.MemberState != "present" || pending.NativeProjectID != "beta" ||
		pending.Status != LogicalCurrentPending || pending.Reason != CurrentViewTimeout || pending.LastSnapshot == nil {
		t.Fatalf("expected a listed, previously assigned session awaiting a retry: %+v", pending)
	}
	if len(all.Projects) != 2 || all.Projects[0].NativeID != "alpha" || all.Projects[1].NativeID != "beta" {
		t.Fatalf("expected both published projects: %+v", all.Projects)
	}
	filtered := reconcileRead(t, f, OpenCodeReconcileOptions{ProjectID: "alpha"})
	for _, check := range []struct {
		name  string
		scope OpenCodeReconcileScope
	}{
		{"project list", all.Projects[0].OpenCodeReconcileScope},
		{"project filter", filtered.Totals},
	} {
		scope := check.scope
		if scope.Status != LogicalCurrentReady || scope.PendingCount == nil || *scope.PendingCount != 0 ||
			scope.UnavailableCount == nil || *scope.UnavailableCount != 0 || scope.NotComparableSessions == nil || *scope.NotComparableSessions != 0 {
			t.Errorf("%s: assigned pending session reduced Alpha project coverage, got status %s", check.name, scope.Status)
		}
		assertReconcileVector(t, check.name+" Alpha subtotal", scope.Attributed, amount)
	}
	beta := all.Projects[1]
	if beta.Status != LogicalCurrentPending || beta.PendingCount == nil || *beta.PendingCount != 1 ||
		beta.UnavailableCount == nil || *beta.UnavailableCount != 0 || beta.NotComparableSessions == nil || *beta.NotComparableSessions != 1 {
		t.Errorf("assigned pending session must preserve exact Beta project counts: %+v", beta.OpenCodeReconcileScope)
	}
}

func TestOpenCodeReconcileEmptyAndMixedRoster(t *testing.T) {
	f := newPagesFixture(t)
	read := func() OpenCodeReconcileReport {
		return reconcileRead(t, f, OpenCodeReconcileOptions{})
	}
	assertUnknown := func(report OpenCodeReconcileReport) {
		t.Helper()
		if report.RosterKnown || report.CurrentEmpty || report.Totals.Cumulative != nil || report.Totals.Attributed != nil ||
			report.Totals.Difference != nil || report.Totals.Coverage != nil || report.Totals.PendingCount != nil || report.Totals.UnavailableCount != nil || report.Totals.NotComparableSessions != nil {
			t.Fatalf("unverified roster looked empty or complete: %+v", report)
		}
	}
	assertUnknown(read())
	emptyRound := f.round("empty", "")
	assertUnknown(read())
	f.finish(emptyRound)
	empty := read()
	if !empty.CurrentEmpty || !empty.RosterKnown || empty.Totals.Status != LogicalCurrentReady || len(empty.Sessions) != 0 {
		t.Fatalf("confirmed empty roster: %+v", empty)
	}
	assertReconcileVector(t, "confirmed empty", empty.Totals.Difference, reconcileVector(0, 0, 0, 0, 0))

	missing := f.round("missing", "")
	failure := store.ContainerFailure{Container: f.container, RegistrationVersion: missing.Container.Capture.RegistrationVersion, Kind: store.ContainerMissing}
	if err := f.core.InvalidateContainer(t.Context(), missing.InventoryID, failure); err != nil {
		t.Fatal(err)
	}
	assertUnknown(read())

	// One confirmed limit, two pending sessions (one with no state row yet),
	// and one ready session coexist. A confirmed limit is not a missing source.
	f.sessions = map[string][]LogicalHistoryRecord{"a": nil, "wait": nil, "large": nil, "bmV3": nil}
	var round pagesRound
	for i := range 3 {
		round = f.round("first", "")
		if i == 0 {
			f.sweepMember(round, "a", 1)
			p := &LogicalHistoryProject{ID: "known"}
			one := reconcileVector(1, 0, 0, 0, 0)
			reconcileFinalize(f, round, "a", one, p, reconcileRecord("a", "provider", "model", adaptertest.Clock(), one))
			reconcileFinalize(f, round, "wait", one, p)
			reconcileFinalize(f, round, "large", one, p)
			wait := LogicalCurrentFailure{Mark: round.marks["wait"], Reason: CurrentViewTimeout, At: adaptertest.Clock()}
			if _, err := f.usage.RecordCurrentUnavailable(t.Context(), round.current(), wait); err != nil {
				t.Fatal(err)
			}
		}
		limit := LogicalCurrentFailure{Mark: round.marks["large"], Reason: CurrentViewTimeout, Head: "large", Records: 500_000,
			Exclusive: true, ResumeDigest: "resume-1", At: adaptertest.Clock().Add(time.Duration(i) * time.Minute)}
		if _, err := f.usage.RecordCurrentUnavailable(t.Context(), round.current(), limit); err != nil {
			t.Fatal(err)
		}
		f.partial(round)
	}
	report := read()
	newMember := reconcileSession(t, report, "new")
	large := reconcileSession(t, report, "large")
	if newMember.MemberState != "present" || newMember.Status != LogicalCurrentPending || newMember.LastSnapshot != nil ||
		large.Status != LogicalCurrentUnavailable || large.Reason != CurrentViewLimit || large.LastSnapshot == nil ||
		large.Cumulative != nil || large.Attributed != nil || large.Difference != nil || large.Retained != nil {
		t.Fatalf("new or limited session has incorrect evidence: new=%+v large=%+v", newMember, large)
	}
	totals := report.Totals
	if totals.Status != LogicalCurrentUnavailable || totals.Reason != CurrentViewLimit || totals.PendingCount == nil || *totals.PendingCount != 2 ||
		totals.UnavailableCount == nil || *totals.UnavailableCount != 1 || totals.ComparableSessions != 1 || totals.NotComparableSessions == nil || *totals.NotComparableSessions != 3 ||
		len(report.Projects) != 1 {
		t.Fatalf("mixed roster did not preserve current values and individual gaps: %+v", report)
	}
	project := report.Projects[0]
	if project.Status != LogicalCurrentUnavailable || project.Reason != CurrentViewLimit || project.PendingCount != nil || project.UnavailableCount != nil || project.NotComparableSessions != nil {
		t.Fatalf("project lost its confirmed limit or claimed exact counts: %+v", project)
	}
	assertReconcileVector(t, "only ready A", totals.Attributed, reconcileVector(1, 0, 0, 0, 0))
}

func TestOpenCodeReconcileRosterVersionAndSourceFailure(t *testing.T) {
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"a": nil})
	first := f.round("first", "")
	f.sweepMember(first, "a", 1)
	f.finish(first)
	round := f.round("second", "first")
	one := reconcileVector(1, 2, 3, 4, 5)
	reconcileFinalize(f, round, "a", one, nil, reconcileRecord("a", "provider", "model", adaptertest.Clock(), one))
	f.sweepMember(round, "a", 1)
	f.finish(round)
	read := func() OpenCodeReconcileReport { return reconcileRead(t, f, OpenCodeReconcileOptions{}) }
	if covered := read(); !covered.RosterKnown || covered.Totals.PendingCount == nil || *covered.Totals.PendingCount != 0 {
		t.Fatalf("committed roster was not available: %+v", covered)
	}

	// Acceptance freezes the manifest before a writer uses it. An acceptance
	// with the earlier registration version must not become a proven roster.
	mark := round.marks["a"]
	sources := []store.InventorySource{{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken, Client: mark.Key.Client, Container: f.container.Slot}}
	epoch := int64(f.count(`SELECT epoch FROM derived_snapshot_generation`))
	if err := f.core.AcceptInventoryWithContainers(t.Context(), "late-roster", epoch, sources, []store.InventoryContainer{round.Container}, adaptertest.Clock()); err != nil {
		t.Fatal(err)
	}
	if late := read(); late.RosterKnown || late.CurrentEmpty || late.Totals.PendingCount != nil || late.Totals.UnavailableCount != nil {
		t.Fatalf("obsolete acceptance supplied a known roster: %+v", late)
	}

	missing := f.round("missing", "second")
	failure := store.ContainerFailure{Container: f.container, RegistrationVersion: missing.Container.Capture.RegistrationVersion, Kind: store.ContainerMissing}
	if err := f.core.InvalidateContainer(t.Context(), missing.InventoryID, failure); err != nil {
		t.Fatal(err)
	}
	report := read()
	row := reconcileSession(t, report, "a")
	if report.RosterKnown || row.Status != LogicalCurrentPending || row.MemberState != "unknown" || row.Reason != "source_unavailable" ||
		row.Cumulative != nil || row.Attributed != nil || row.Difference != nil || row.Retained != nil || row.LastSnapshot == nil || len(report.Models) != 0 {
		t.Fatalf("missing source published old reconciliation as current: %+v", report)
	}
	assertReconcileVector(t, "cached A after source loss", row.LastSnapshot.Attributed, one)
}

func TestOpenCodeReconcileReadSnapshot(t *testing.T) {
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"one": nil})
	round := f.round("sweep", "")
	f.sweepMember(round, "one", 1)
	now := adaptertest.Clock()
	old := reconcileVector(1, 0, 0, 0, 0)
	reconcileFinalize(f, round, "one", old, nil, reconcileRecord("old", "old-provider", "old-model", now, old))
	core, err := store.OpenReadOnly(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	tx, err := core.DB.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	read := func() OpenCodeReconcileReport {
		t.Helper()
		report, err := ReadOpenCodeReconciliation(t.Context(), tx, f.container, OpenCodeReconcileOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	before := read()
	current := reconcileVector(3, 2, 1, 0, 0)
	reconcileFinalize(f, round, "one", current, nil, reconcileRecord("new", "new-provider", "new-model", now, current))
	if after := read(); !reflect.DeepEqual(before, after) {
		t.Fatal("a writer moved a pinned reader to a newer published generation")
	}
	after := reconcileRead(t, f, OpenCodeReconcileOptions{})
	if len(after.Models) != 1 || after.Models[0].ProviderID != "new-provider" || after.Models[0].ModelID != "new-model" {
		t.Fatalf("new reader did not see the new generation: %+v", after.Models)
	}
	assertReconcileVector(t, "new view C", after.Sessions[0].Cumulative, current)
	assertReconcileVector(t, "new view A", after.Sessions[0].Attributed, current)
	assertReconcileVector(t, "new model", &after.Models[0].Attributed, current)
}

func TestOpenCodeReconcileConvergesWithSameRetainedBaseline(t *testing.T) {
	// Both paths have the same observed keys, trusted revisions and final
	// current view. One path commits several partial rounds before re-opening.
	old := historyRecord("same", 10, 1, "old")
	newer := historyRecord("same", 12, 2, "new")
	removed := historyRecord("removed", 2, 1, "removed")
	neverDated := undatedRecord("compaction", 7, 1, "compaction")
	rebuild := func(incremental bool) OpenCodeReconcileReport {
		f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"one": {old, removed, neverDated}})
		first := f.round("first", "")
		pageSize := 10
		if incremental {
			pageSize = 1
		}
		f.sweepMember(first, "one", pageSize)
		f.finish(first)
		if incremental {
			early := f.round("early", "first")
			reconcileFinalize(f, early, "one", reconcileVector(19, 0, 0, 0, 0), nil, currentRecords(old, removed, neverDated)...)
			f.partial(early)
			f.open()
		}
		f.sessions["one"] = []LogicalHistoryRecord{newer, neverDated}
		last := f.round("last", "first")
		f.sweepMember(last, "one", pageSize)
		p := &LogicalHistoryProject{ID: "final"}
		reconcileFinalize(f, last, "one", reconcileVector(20, 0, 0, 0, 0), p, currentRecords(newer, neverDated)...)
		f.finish(last)
		f.total(14)
		report := reconcileRead(t, f, OpenCodeReconcileOptions{Location: time.UTC})
		row := report.Sessions[0]
		difference := int64(1)
		assertReconcileVector(t, "converged difference", row.Difference, NativeTokens{Input: &difference, Reasoning: new(int64)})
		assertReconcileVector(t, "converged retained", row.Retained, removed.Native)
		if incremental {
			prior := "last"
			for _, sweep := range []string{"force-1", "force-2"} {
				forced := f.round(sweep, prior)
				f.roster(forced, 0)
				f.sweepMember(forced, "one", 10)
				reconcileFinalize(f, forced, "one", reconcileVector(20, 0, 0, 0, 0), p, currentRecords(newer, neverDated)...)
				f.finish(forced)
				f.total(14)
				if replay := reconcileRead(t, f, OpenCodeReconcileOptions{Location: time.UTC}); !reflect.DeepEqual(replay, report) {
					t.Fatalf("replaying the same snapshot changed the reconciliation: %+v", replay)
				}
				prior = sweep
			}
		}
		return report
	}
	if rebuilt, incremental := rebuild(false), rebuild(true); !reflect.DeepEqual(rebuilt, incremental) {
		t.Fatalf("same input and retained evidence did not converge:\nrebuilt: %+v\nincremental: %+v", rebuilt, incremental)
	}
}
