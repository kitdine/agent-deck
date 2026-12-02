package sessionorigin

import (
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAntigravitySelectionKeepsUnprovenChildrenAndReplaysOverrides(t *testing.T) {
	s := openStores(t)
	ctx := t.Context()
	at := "2026-10-29T08:00:00Z"
	s.indexSession(t, "antigravity", "parent", "/synthetic/parent", "origin-parent", "prefix-parent", at)
	s.indexSession(t, "antigravity", "child", "/synthetic/child", "origin-child", "prefix-child", at)
	s.indexSession(t, "codex", "child", "/synthetic/codex", "origin-codex", "prefix-codex", at)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET parent_id='parent' WHERE client='antigravity' AND session_id='child'`); err != nil {
		t.Fatal(err)
	}
	selection := Selection{Scope: ScopeWork, Client: "antigravity"}
	if got := s.selectScope(t, selection); got.Counts.Sessions != 2 || got.UnknownCount != 2 {
		t.Fatalf("underived work selection = %+v", got)
	}
	s.reconcile(t, ReconcileOptions{})
	s.wantOrigin(t, "antigravity", "parent", ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
	s.wantOrigin(t, "antigravity", "child", ClassWork, ReasonTaskChildUnconfirmed, ReducerVersion)
	if got := s.reconcile(t, ReconcileOptions{}); got.Changed != 0 {
		t.Fatalf("unchanged derivation = %+v", got)
	}

	sources, err := s.sessions.SessionOriginSourcesFor(ctx, "antigravity", "child")
	if err != nil || len(sources) != 1 {
		t.Fatalf("child source = %+v, %v", sources, err)
	}
	binding := BindingFor("antigravity", "child", BirthOf(sources))
	service := Service{Store: s.core}
	request := OverrideSetRequest{RequestID: "native-override", Client: "antigravity", SessionID: "child", Value: ClassAuxiliary, Binding: &binding}
	initial, err := service.SetOverride(ctx, request)
	if err != nil || initial.Revision != 1 || initial.Replayed {
		t.Fatalf("set = %+v, %v", initial, err)
	}
	replayed, err := service.SetOverride(ctx, request)
	if err != nil || replayed.Revision != initial.Revision || !replayed.Replayed {
		t.Fatalf("replay = %+v, %v", replayed, err)
	}
	conflicting := request
	conflicting.RequestID = "stale-antigravity-revision"
	var originErr *Error
	if _, err := service.SetOverride(ctx, conflicting); !errors.As(err, &originErr) || originErr.Code != CodeConflict {
		t.Fatalf("stale revision = %v", err)
	}
	aux := s.selectScope(t, Selection{Scope: ScopeAuxiliary, Client: "antigravity"})
	if got := keysOf(aux.Sessions); !reflect.DeepEqual(got, []string{"antigravity/child"}) {
		t.Fatalf("auxiliary = %v", got)
	}
	work := s.selectScope(t, selection)
	all := s.selectScope(t, Selection{Scope: ScopeAll})
	if work.SessionFilter().Allows("antigravity", "child") || !all.SessionFilter().Allows("antigravity", "child") ||
		!all.SessionFilter().Allows("codex", "child") || all.Counts.Sessions != 3 {
		t.Fatalf("override changed All or another client's matching ID: work=%+v all=%+v", work.Counts, all.Counts)
	}
	clear, err := service.ClearOverride(ctx, OverrideClearRequest{
		RequestID: "native-clear", Client: "antigravity", SessionID: "child", ExpectedRevision: &initial.Revision,
	})
	if err != nil || clear.Revision != 2 || clear.ClassificationReason != ReasonNotQueried {
		t.Fatalf("clear = %+v, %v", clear, err)
	}
}

func TestAntigravityBrainUpdateUsesCurrentNativeSummary(t *testing.T) {
	s := openStores(t)
	s.home = t.TempDir()
	root := fixture.Roots(t, s.home)[0]
	db := fixture.Summary(t, root, true)
	for _, id := range []string{"maintenance", "other-owner", "metadata-only", "ambiguous-type"} {
		fixture.Row(t, db, id, "", "")
	}
	if _, err := db.Exec("ALTER TABLE conversation_summaries ADD COLUMN raw_summary BLOB"); err != nil {
		t.Fatal(err)
	}
	setSummary := func(id string, raw []byte) {
		t.Helper()
		if _, err := db.Exec("UPDATE conversation_summaries SET raw_summary=? WHERE conversation_id=?", raw, id); err != nil {
			t.Fatal(err)
		}
	}
	setSummary("maintenance", antigravityTrajectorySummary("maintenance", 16))
	setSummary("other-owner", antigravityTrajectorySummary("another-conversation", 16))
	setSummary("metadata-only", antigravityTrajectorySummary("metadata-only", 16))
	bothTypes := binary.AppendUvarint(antigravityTrajectorySummary("ambiguous-type", 16), 22<<3)
	setSummary("ambiguous-type", binary.AppendUvarint(bothTypes, 4))
	log := fixture.Log(t, root, "maintenance", platform.AntigravityPrimaryLog, fixture.Planner(1, 12, `,"text":"MaintenanceOutput"`))
	for _, id := range []string{"other-owner", "ambiguous-type"} {
		fixture.Log(t, root, id, platform.AntigravityPrimaryLog, fixture.Planner(1, 9, `,"text":"NormalWork"`))
	}
	s.scan(t, s.home)
	s.reconcile(t, ReconcileOptions{})
	first := s.wantOrigin(t, "antigravity", "maintenance", ClassAuxiliary, ReasonMaintenanceOrigin, RuleAntigravityBrainUpdateV1)
	for _, id := range []string{"other-owner", "metadata-only", "ambiguous-type"} {
		s.wantOrigin(t, "antigravity", id, ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
	}
	aux := s.selectScope(t, Selection{Scope: ScopeAuxiliary, Client: "antigravity"})
	work := s.selectScope(t, Selection{Scope: ScopeWork, Client: "antigravity"})
	all := s.selectScope(t, Selection{Scope: ScopeAll, Client: "antigravity"})
	if got := keysOf(aux.Sessions); !reflect.DeepEqual(got, []string{"antigravity/maintenance"}) ||
		work.SessionFilter().Allows("antigravity", "maintenance") || !all.SessionFilter().Allows("antigravity", "maintenance") {
		t.Fatalf("maintenance selection = %v; work=%+v all=%+v", got, work.Counts, all.Counts)
	}
	if got := s.reconcile(t, ReconcileOptions{}); got.Changed != 0 {
		t.Fatalf("unchanged derivation = %+v", got)
	}

	// Replace only the summary's purpose while leaving the physical log intact.
	setSummary("maintenance", antigravityTrajectorySummary("maintenance", 4))
	s.scan(t, s.home)
	work = s.selectScope(t, Selection{Scope: ScopeWork, Client: "antigravity"})
	if !work.SessionFilter().Allows("antigravity", "maintenance") {
		t.Fatal("stale maintenance evidence hid work before reconciliation")
	}
	s.reconcile(t, ReconcileOptions{})
	updated := s.wantOrigin(t, "antigravity", "maintenance", ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
	if updated.InputToken == first.InputToken || updated.EvidenceRevision <= first.EvidenceRevision {
		t.Fatalf("source purpose changed without invalidating evidence: before=%+v after=%+v", first, updated)
	}

	setSummary("maintenance", antigravityTrajectorySummary("maintenance", 16))
	s.scan(t, s.home)
	s.reconcile(t, ReconcileOptions{})
	s.wantOrigin(t, "antigravity", "maintenance", ClassAuxiliary, ReasonMaintenanceOrigin, RuleAntigravityBrainUpdateV1)
	fixture.Append(t, log, `{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":2,"created_at":"2026-11-20T08:00:01Z","text":"UserTask"}`+"\n")
	s.scan(t, s.home)
	s.reconcile(t, ReconcileOptions{})
	s.wantOrigin(t, "antigravity", "maintenance", ClassWork, ReasonConflictingOrigin, ReducerVersion)
}

func TestAntigravityBrainUpdateKeepsWorkWithUnreadableReplica(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unreadable file permissions")
	}
	s := openStores(t)
	s.home = t.TempDir()
	roots := fixture.Roots(t, s.home)
	const id = "mixed-replica"
	for _, root := range roots[:2] {
		db := fixture.Summary(t, root, true)
		fixture.Row(t, db, id, "", "")
		if _, err := db.Exec("ALTER TABLE conversation_summaries ADD COLUMN raw_summary BLOB"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE conversation_summaries SET raw_summary=? WHERE conversation_id=?", antigravityTrajectorySummary(id, 16), id); err != nil {
			t.Fatal(err)
		}
	}
	plan := fixture.Planner(2, 12, `,"text":"ReplicaMaintenanceOutput"`)
	fixture.Log(t, roots[0], id, platform.AntigravityPrimaryLog, plan)
	secondary := fixture.Log(t, roots[1], id, platform.AntigravityPrimaryLog,
		`{"type":"USER_INPUT","source":"USER_EXPLICIT","step_index":1,"created_at":"2026-11-20T07:59:59Z","text":"UserTask"}`+"\n"+plan)
	wantWork := func() {
		t.Helper()
		s.scan(t, s.home)
		s.reconcile(t, ReconcileOptions{})
		work := s.selectScope(t, Selection{Scope: ScopeWork, Client: "antigravity"})
		if !work.SessionFilter().Allows("antigravity", id) {
			t.Fatalf("session with an unverified or mixed replica disappeared from Work: %+v", work.Counts)
		}
	}
	wantWork()
	if err := os.Chmod(secondary, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secondary, 0o600) })
	if f, err := os.Open(secondary); !errors.Is(err, os.ErrPermission) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("expected an unreadable secondary log, got %v", err)
	}
	wantWork()
	if err := os.Chmod(secondary, 0o600); err != nil {
		t.Fatal(err)
	}
	wantWork()
	if err := os.Remove(secondary); err != nil {
		t.Fatal(err)
	}
	s.scan(t, s.home)
	s.reconcile(t, ReconcileOptions{})
	s.wantOrigin(t, "antigravity", id, ClassAuxiliary, ReasonMaintenanceOrigin, RuleAntigravityBrainUpdateV1)
}

// agy 1.5.21 CascadeTrajectorySummary uses field 17 for trajectory_metadata
// and field 22 for trajectory_type. Metadata field 6 is root_conversation_id.
func antigravityTrajectorySummary(root string, trajectoryType uint64) []byte {
	metadata := binary.AppendUvarint(nil, 6<<3|2)
	metadata = binary.AppendUvarint(metadata, uint64(len(root)))
	metadata = append(metadata, root...)
	summary := binary.AppendUvarint(nil, 17<<3|2)
	summary = binary.AppendUvarint(summary, uint64(len(metadata)))
	summary = append(summary, metadata...)
	summary = binary.AppendUvarint(summary, 22<<3)
	return binary.AppendUvarint(summary, trajectoryType)
}
