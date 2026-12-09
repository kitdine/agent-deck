package desktop

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestCodexSessionTreeDesktopCountsProjectsCoverageAndWindow(t *testing.T) {
	ctx := context.Background()
	root := fixtureStateRoot(t)
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "P", project: "/Users/example/Alpha", first: "2026-08-13T09:00:00Z", last: "2026-08-13T09:09:00Z"},
		{client: "codex", id: "U", project: "/Users/example/Beta", first: "2026-08-13T09:04:00Z", last: "2026-08-13T09:10:00Z"},
		{client: "codex", id: "C", project: "/Users/example/Child", first: "2026-08-13T09:05:00Z", last: "2026-08-13T09:20:00Z"},
		{client: "codex", id: "G", project: "/Users/example/Guardian", first: "2026-08-13T09:10:00Z", last: "2026-08-13T09:15:00Z"},
	})
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err = index.DB.Exec(`UPDATE session_metadata SET record_facts=?,parent_id='P' WHERE session_id='C';
UPDATE session_metadata SET record_facts=?,parent_id='U' WHERE session_id='G'`,
		session.FactCodexTreeSpawn|session.FactCodexTreeParent, session.FactCodexTreeGuardian|session.FactCodexTreeParent); err != nil {
		t.Fatal(err)
	}
	seedOrigins(t, root, []originSeed{
		{"codex", "P", sessionorigin.ClassWork, sessionorigin.ReasonOriginMetadataMissing, sessionorigin.ReducerVersion},
		{"codex", "G", sessionorigin.ClassAuxiliary, sessionorigin.ReasonMaintenanceOrigin, sessionorigin.ReducerVersion},
	})
	s := scopeService(t, root)
	for _, scope := range []string{"work", "all"} {
		view := readScope(t, s, scope, "codex", "today", 20)
		if !view.Available || view.Counts.Sessions != 2 || view.Counts.Projects != 2 ||
			view.Counts.KnownDurationMS == nil || *view.Counts.KnownDurationMS != 900000 ||
			len(view.Recent) != 2 || view.Recent[0].SessionID != "U" || view.Recent[1].SessionID != "P" ||
			view.OriginCoverage.UnknownCount == nil || *view.OriginCoverage.UnknownCount != 1 ||
			!view.OriginCoverage.Complete || *view.ProjectsMore != (SessionScopeProjectsMore{}) {
			t.Fatalf("%s projection %+v recent %+v coverage %+v", scope, view.Counts, view.Recent, view.OriginCoverage)
		}
		if view.Projects[0].Label != "Alpha" || view.Projects[0].Sessions != 1 || view.Projects[1].Label != "Beta" || view.Projects[1].Sessions != 1 {
			t.Fatalf("root projects %+v", view.Projects)
		}
		narrow := readScope(t, s, scope, "codex", "today", 1)
		if len(narrow.Recent) != 1 || narrow.Recent[0].SessionID != "U" || narrow.Counts.Sessions != 2 || *narrow.OriginCoverage.UnknownCount != 1 {
			t.Fatalf("limit affected counts: %+v", narrow)
		}
	}
	aux := readScope(t, s, "auxiliary", "codex", "today", 20)
	if aux.Counts.Sessions != 0 || *aux.OriginCoverage.UnknownCount != 0 {
		t.Fatalf("unproved auxiliary scope: %+v", aux)
	}
	seedOrigins(t, root, []originSeed{{"codex", "U", sessionorigin.ClassUnknown, sessionorigin.ReasonOriginSourceUnavailable, sessionorigin.ReducerVersion}})
	setDefaultScope(t, root, "work")
	batch := s.SessionScopeDefaultBatch(ctx, 1)
	found := false
	for _, view := range batch.Views {
		if view.Selection.Client == "codex" && view.Selection.Period == "today" {
			found = true
			if !view.Available || view.Counts.Sessions != 2 || view.OriginCoverage.Complete || *view.OriginCoverage.UnknownCount != 1 {
				t.Fatalf("Widget producer lost verified roots or coverage: %+v", view)
			}
		}
	}
	if !found {
		t.Fatal("no Widget producer entry")
	}
	if _, err = index.DB.Exec(`UPDATE session_metadata SET last_at='2026-08-14T09:20:00Z' WHERE session_id='C'`); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return fixtureNow.AddDate(0, 0, 1) }
	next := readScope(t, s, "work", "codex", "today", 20)
	if !next.Available || next.Counts.Sessions != 1 || *next.Counts.KnownDurationMS != 0 ||
		len(next.Recent) != 1 || next.Recent[0].SessionID != "P" || next.Recent[0].LastAt != "2026-08-13T09:09:00Z" {
		t.Fatalf("a descendant must carry its root into the time window: %+v", next)
	}
}

func TestCodexSessionTreeDesktopProjectOverflow(t *testing.T) {
	root := fixtureStateRoot(t)
	seeds := make([]sessionSeed, 0, 14)
	for i := range 14 {
		group, last := i, "2026-08-13T09:09:00Z"
		if i >= 12 {
			group, last = 12, "2026-08-13T09:01:00Z"
		}
		seeds = append(seeds, sessionSeed{client: "codex", id: fmt.Sprintf("R%02d", i),
			project: fmt.Sprintf("/Users/example/Group%02d", group), first: "2026-08-13T09:00:00Z", last: last})
	}
	seedSessions(t, root, seeds)
	view := readScope(t, scopeService(t, root), "all", "codex", "today", 6)
	var visible int
	for _, project := range view.Projects {
		visible += project.Sessions
	}
	if view.Counts.Sessions != 14 || view.Counts.Projects != 13 || len(view.Projects) != 12 || visible != 12 ||
		*view.ProjectsMore != (SessionScopeProjectsMore{Projects: 1, Sessions: 2}) || len(view.Recent) != 6 {
		t.Fatalf("project overflow counts=%+v visible=%d more=%+v", view.Counts, visible, view.ProjectsMore)
	}
}

func TestCodexSessionTreeDerivedCacheBindsIndexRevision(t *testing.T) {
	ctx := context.Background()
	s, root := derivedCacheFixtureService(t)
	if err := s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
		t.Fatal(err)
	}
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	old, found := s.loadDerivedSnapshotCache(ctx, core, fixtureNow, WireVersion)
	if !found || old.Presentation.Scopes[0].Periods.Items[0].Totals.Sessions != 1 {
		t.Fatalf("expected a cached verified root: %t", found)
	}
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err = index.DB.Exec(`UPDATE session_metadata SET record_facts=0 WHERE session_id='cache-session'`); err != nil {
		t.Fatal(err)
	}
	if _, found = s.loadDerivedSnapshotCache(ctx, core, fixtureNow, WireVersion); found {
		t.Fatal("an index-only write left the root-count cache current")
	}
	if err = s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
		t.Fatal(err)
	}
	next, found := s.loadDerivedSnapshotCache(ctx, core, fixtureNow, WireVersion)
	if !found || next.Presentation.Scopes[0].Periods.Items[0].Totals.Sessions != 0 ||
		next.Presentation.Scopes[0].Periods.Items[0].Totals.Tokens != old.Presentation.Scopes[0].Periods.Items[0].Totals.Tokens {
		t.Fatalf("rebuilt cache counts did not preserve the ledger: %t", found)
	}
}

func TestCodexSessionTreeDesktopTelemetryRootsRespectsScope(t *testing.T) {
	ctx := context.Background()
	root := fixtureStateRoot(t)
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	const first, last = "2026-08-13T09:00:00Z", "2026-08-13T09:10:00Z"
	copies := []session.TelemetrySession{
		{Client: "codex", SessionID: "background", Model: "gpt-5.6-terra", FirstAt: first, LastAt: last},
		{Client: "codex", SessionID: "overridden", Model: "gpt-5.6-terra", FirstAt: first, LastAt: last},
	}
	if err := session.ProjectTelemetrySessions(ctx, index.DB, copies); err != nil {
		t.Fatal(err)
	}
	for _, row := range copies {
		if _, err := core.Exec(ctx, `INSERT INTO telemetry_sessions(client,session_id,source_kind,model,first_at,last_at,support_entry,settled_at)
VALUES(?,?,?,?,?,?,'fixture',?)`, row.Client, row.SessionID, store.TelemetrySessionSourceKind, row.Model, first, last, last); err != nil {
			t.Fatal(err)
		}
		source := session.TelemetrySourcePath(row.Client, row.SessionID)
		token := sessionorigin.InputToken(row.Client, row.SessionID, []sessionorigin.SourceGeneration{{Identity: source, ParserVersion: session.ParserVersion}}, nil)
		if _, err := core.Exec(ctx, `INSERT INTO session_origins(client,session_id,automatic,reason_code,rule_version,input_token,evidence_revision)
VALUES(?,?,'auxiliary',?,?,?,1)`, row.Client, row.SessionID, sessionorigin.ReasonMaintenanceOrigin, sessionorigin.RuleCodexOTelTUIBackgroundV1, token); err != nil {
			t.Fatal(err)
		}
	}
	proof, err := index.SessionOriginSourcesFor(ctx, "codex", "overridden")
	if err != nil || len(proof) != 1 {
		t.Fatalf("projected override birth: %v %v", proof, err)
	}
	if _, err := core.ApplyOriginMutation(ctx, store.OriginMutation{
		RequestID: "fixture-otel-work", PayloadHash: "fixture-otel-work", Kind: store.OriginMutationOverrideSet,
		Client: "codex", SessionID: "overridden", Value: sessionorigin.ClassWork,
		Binding: sessionorigin.BindingFor("codex", "overridden", sessionorigin.BirthOf(proof)), Now: fixtureNow,
	}); err != nil {
		t.Fatal(err)
	}
	s := scopeService(t, root)
	for _, tc := range []struct {
		scope, id, rule string
		roots           int
	}{
		{scope: "work", id: "overridden", roots: 1},
		{scope: "auxiliary", id: "background", rule: sessionorigin.RuleCodexOTelTUIBackgroundV1, roots: 1},
		{scope: "all", roots: 2},
	} {
		view := readScope(t, s, tc.scope, "codex", "today", 20)
		if !view.Available || view.Counts.Sessions != tc.roots || len(view.Recent) != tc.roots ||
			!view.OriginCoverage.Complete || *view.OriginCoverage.UnknownCount != 0 || len(view.OriginCoverage.Reasons) != 0 {
			t.Fatalf("%s telemetry roots: counts=%+v coverage=%+v recent=%+v", tc.scope, view.Counts, view.OriginCoverage, view.Recent)
		}
		if tc.id != "" && view.Recent[0].SessionID != tc.id || tc.rule != "" && view.Recent[0].Origin.RuleVersion != tc.rule {
			t.Fatalf("%s lost the classified telemetry node: %+v", tc.scope, view.Recent)
		}
	}
}
