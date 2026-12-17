package sessionorigin

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestCodexSessionTreeScopeKeepsMatchedNodesAndUsesRoots(t *testing.T) {
	s := openStores(t)
	const first, last = "2026-10-29T09:00:00Z", "2026-10-29T09:10:00Z"
	for _, row := range []struct {
		id, parent string
		facts      session.RecordFacts
		docs       int
	}{
		{"P", "", session.FactCodexTreeRoot, 1},
		{"C", "P", session.FactCodexTreeSpawn | session.FactCodexTreeParent, 2},
		{"G", "C", session.FactCodexTreeGuardian | session.FactCodexTreeParent, 2},
		{"A", "", session.FactCodexTreeRoot, 1},
		{"Q", "A", session.FactCodexTreeReview | session.FactCodexTreeParent, 1},
		{"X", "P", 0, 0},
	} {
		s.indexCopy(t, "codex", row.id, "/codex/"+row.id, row.id, "prefix", "/work/"+row.id, first, last, 2)
		if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET parent_id=?,record_facts=? WHERE session_id=?`, row.parent, row.facts, row.id); err != nil {
			t.Fatal(err)
		}
		for range row.docs {
			if _, err := s.sessions.DB.Exec(`INSERT INTO session_documents(source_path,client,session_id,event_at,kind,text)
VALUES(?,'codex',?,?,'user','orchard')`, "/codex/"+row.id, row.id, last); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.override(t, "codex", "P", ClassWork)
	s.override(t, "codex", "A", ClassAuxiliary)
	s.override(t, "codex", "G", ClassAuxiliary) // direct class remains inspectable
	for _, id := range []string{"P", "C", "G", "A", "Q"} {
		if _, err := s.core.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES(?,'codex',?,'turn',?,'gpt-5.4',10,'fixture',0)`, id, id, last); err != nil {
			t.Fatal(err)
		}
	}
	work := s.selectScope(t, Selection{Scope: ScopeWork, Client: "codex", Query: "orchard"})
	if got := keysOfSorted(work.Sessions); !reflect.DeepEqual(got, []string{"codex/C", "codex/G", "codex/P"}) ||
		work.SelectedSessionCount != 3 || len(work.Documents) != 5 || work.UnknownCount != 1 ||
		work.RootCounts.Sessions != 1 || !reflect.DeepEqual(keysOf(work.Roots), []string{"codex/P"}) {
		t.Fatalf("work rows=%v matched=%d documents=%d unknown=%d roots=%+v", got, work.SelectedSessionCount, len(work.Documents), work.UnknownCount, work.RootCounts)
	}
	if !work.SessionFilter().Allows("codex", "G") || work.SessionFilter().Allows("codex", "Q") || work.TreeScope("codex", "G") != ClassWork {
		t.Fatal("descendants lost their root's scope")
	}
	aux := s.selectScope(t, Selection{Scope: ScopeAuxiliary, Client: "codex"})
	if got := keysOfSorted(aux.Sessions); !reflect.DeepEqual(got, []string{"codex/A", "codex/Q"}) || aux.RootCounts.Sessions != 1 {
		t.Fatalf("auxiliary rows=%v roots=%+v", got, aux.RootCounts)
	}
	if !aux.SessionFilter().Allows("codex", "Q") || aux.SessionFilter().Allows("codex", "G") {
		t.Fatal("scope leaked across trees")
	}
	for _, fixture := range []struct {
		snapshot Snapshot
		class    string
		want     int
	}{
		{work, ClassWork, 3},
		{aux, ClassAuxiliary, 2},
	} {
		result, err := usage.New(s.core, "").ReadSessionRows(context.Background(), fixture.snapshot.UsageSessionRowsOptions())
		if err != nil || len(result.Sessions) != fixture.want {
			t.Fatalf("scoped ledger %s: %+v %v", fixture.class, result, err)
		}
		for _, row := range result.Sessions {
			if row.SessionTree == nil || row.SessionTree.Scope != fixture.class {
				t.Errorf("scope disagreed with the attached selection: %+v", row)
			}
		}
	}
	all := s.selectScope(t, Selection{Scope: ScopeAll, Client: "codex"})
	if len(all.Sessions) != 6 || all.RootCounts.Sessions != 2 || all.RootCoverageGaps[session.TreeReindexRequired] != 1 {
		t.Fatalf("legacy node is retained in rows and diagnosed without a root: %+v", all.RootCoverageGaps)
	}
}

func TestCodexSessionTreeSelectionRetriesTheTwoStoreVector(t *testing.T) {
	s := openStores(t)
	s.indexCopy(t, "codex", "P", "/codex/P", "P", "prefix", "/work", "2026-10-29T09:00:00Z", "2026-10-29T09:10:00Z", 1)
	t.Cleanup(func() { beforeSelectionVerify = func(int) {} })
	attempts := 0
	beforeSelectionVerify = func(at int) {
		attempts++
		if at == 0 {
			if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=? WHERE session_id='P'`, session.FactCodexTreeRoot); err != nil {
				t.Fatal(err)
			}
		}
		if at == 1 {
			s.override(t, "codex", "P", ClassAuxiliary)
		}
	}
	after := s.selectScope(t, Selection{Scope: ScopeAuxiliary, Client: "codex",
		From: time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)})
	if attempts != 3 || after.RootCounts.Sessions != 1 || after.Roots[0].SessionID != "P" || after.TreeScope("codex", "P") != ClassAuxiliary {
		t.Fatalf("mixed generation: attempts=%d roots=%+v", attempts, after.Roots)
	}
}

func TestCodexSessionTreeTelemetryOwnershipPreservesScope(t *testing.T) {
	s := openStores(t)
	for _, id := range []string{"background", "override", "mixed"} {
		s.settleBackground(t, "codex-app-server", "codex-tui", id)
	}
	const first, last = "2026-10-29T09:00:00Z", "2026-10-29T09:10:00Z"
	s.indexCopy(t, "codex", "root", "/codex/root.jsonl", "root", "", "/work", first, last, 1)
	s.indexCopy(t, "codex", "legacy", "/codex/legacy.jsonl", "legacy", "", "/work", first, last, 1)
	s.indexCopy(t, "codex", "mixed", "/codex/mixed.jsonl", "mixed", "", "/work", first, last, 1)
	s.indexCopy(t, "claude", "background", "/claude/background.jsonl", "claude", "", "/work", first, last, 1)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=? WHERE source_path='/codex/root.jsonl';
UPDATE session_metadata SET parent_id='root' WHERE source_path IN ('/codex/mixed.jsonl','/codex/legacy.jsonl');
INSERT INTO session_documents(source_path,client,session_id,event_at,kind,text) VALUES
('/codex/mixed.jsonl','codex','mixed','2026-10-29T09:10:00Z','user','orchard'),
('/claude/background.jsonl','claude','background','2026-10-29T09:10:00Z','user','orchard')`, session.FactCodexTreeRoot); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{})
	s.override(t, "codex", "override", ClassWork)
	old := s.selectScope(t, Selection{Scope: ScopeAll})
	for _, id := range []string{"mixed", "legacy"} {
		if n := old.Tree.Node(session.TreeKey{Client: "codex", ID: id}); n.Root != "" || !reflect.DeepEqual(n.Warnings, []string{session.TreeReindexRequired}) {
			t.Fatalf("an old file borrowed a telemetry root: %s %+v", id, n)
		}
	}
	if old.TreeScope("codex", "mixed") != old.Sessions[indexOf(t, old.Sessions, "codex/mixed")].Origin.Effective ||
		old.TreeScope("codex", "legacy") != ClassUnknown {
		t.Fatal("an indexed file copy changed the active telemetry owner's scope")
	}
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET parser_version=? WHERE source_path='/codex/mixed.jsonl';
UPDATE session_sources SET parser_version=? WHERE source_path='/codex/mixed.jsonl'`,
		session.CodexTreeParserVersion, session.CodexTreeParserVersion); err != nil {
		t.Fatal(err)
	}
	read := s.selectScope(t, Selection{Scope: ScopeAll})
	if n := read.Tree.Node(session.TreeKey{Client: "codex", ID: "mixed"}); n.Root != "" ||
		!reflect.DeepEqual(n.Warnings, []string{session.TreeUnresolved}) ||
		read.TreeScope("codex", "mixed") != read.Sessions[indexOf(t, read.Sessions, "codex/mixed")].Origin.Effective {
		t.Fatalf("reading the archive changed the active telemetry scope or invented a root: %+v", n)
	}
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=? WHERE source_path='/codex/mixed.jsonl'`,
		session.FactCodexTreeSpawn|session.FactCodexTreeParent); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scope string
		want  []string
		roots int
		docs  int
	}{
		{ScopeWork, []string{"claude/background", "codex/legacy", "codex/mixed", "codex/override", "codex/root"}, 3, 2},
		{ScopeAuxiliary, []string{"codex/background"}, 1, 0},
		{ScopeAll, []string{"claude/background", "codex/background", "codex/legacy", "codex/mixed", "codex/override", "codex/root"}, 4, 2},
	} {
		got := s.selectScope(t, Selection{Scope: tc.scope})
		if !reflect.DeepEqual(keysOfSorted(got.Sessions), tc.want) || got.RootCounts.Sessions != tc.roots ||
			!reflect.DeepEqual(got.RootCoverageGaps, map[string]int{session.TreeReindexRequired: 1}) {
			t.Fatalf("scope=%s rows=%v roots=%+v coverage=%v", tc.scope, keysOfSorted(got.Sessions), got.RootCounts, got.RootCoverageGaps)
		}
		if got.TreeScope("codex", "background") != ClassAuxiliary || got.TreeScope("codex", "override") != ClassWork ||
			got.SessionFilter().Allows("codex", "background") != (tc.scope != ScopeWork) ||
			got.SessionFilter().Allows("codex", "override") != (tc.scope != ScopeAuxiliary) ||
			got.SessionFilter().Allows("claude", "background") != (tc.scope != ScopeAuxiliary) ||
			got.SessionFilter().Allows("codex", "mixed") != (tc.scope != ScopeAuxiliary) {
			t.Fatalf("scope=%s filter disagrees with root origin", tc.scope)
		}
		n := got.Tree.Node(session.TreeKey{Client: "codex", ID: "background"})
		if n.Root != "background" || n.Parent != "" || len(n.Children) != 0 || len(n.Warnings) != 0 {
			t.Fatalf("telemetry-only ownership: %+v", n)
		}
		if n := got.Tree.Node(session.TreeKey{Client: "codex", ID: "mixed"}); n.Root != "root" || n.Parent != "root" {
			t.Fatalf("typed rollout did not outrank telemetry: %+v", n)
		}
		search := s.selectScope(t, Selection{Scope: tc.scope, Query: "orchard"})
		if len(search.Documents) != tc.docs || search.SelectedSessionCount != tc.docs {
			t.Fatalf("scope=%s search matched %d docs, %d sessions", tc.scope, len(search.Documents), search.SelectedSessionCount)
		}
	}
	// Ownership can advance in core before the index drops its projection.
	if _, err := s.core.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES('new-file','codex','background','turn','2026-10-29T09:11:00Z','gpt-5.4',1,'/codex/new.jsonl',0)`); err != nil {
		t.Fatal(err)
	}
	view := s.selectScope(t, Selection{Scope: ScopeAll})
	n := view.Tree.Node(session.TreeKey{Client: "codex", ID: "background"})
	if n.Root != "" || !reflect.DeepEqual(n.Warnings, []string{session.TreeUnresolved}) {
		t.Fatalf("stale projection retained ownership after the marker moved: %+v", n)
	}
	// A typed file root can already be indexed while OTel is still the
	// published usage owner. Revoking the marker must also age the old class.
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=?,parent_id='' WHERE source_path='/codex/mixed.jsonl'`,
		session.FactCodexTreeRoot); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{})
	s.wantOrigin(t, "codex", "mixed", ClassAuxiliary, ReasonMaintenanceOrigin, RuleCodexOTelTUIBackgroundV1)
	if _, err := s.core.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES('new-mixed-file','codex','mixed','turn','2026-10-29T09:11:00Z','gpt-5.4',1,'/codex/mixed.jsonl',0)`); err != nil {
		t.Fatal(err)
	}
	now := s.selectScope(t, Selection{Scope: ScopeWork})
	direct := now.Sessions[indexOf(t, now.Sessions, "codex/mixed")]
	if n := now.Tree.Node(session.TreeKey{Client: "codex", ID: "mixed"}); n.Root != "mixed" ||
		len(n.Warnings) != 0 || direct.Origin.Effective != ClassWork || direct.Origin.ReasonCode != ReasonOriginInputMismatch {
		t.Fatalf("moved owner: node=%+v origin=%+v", n, direct.Origin)
	}
}
