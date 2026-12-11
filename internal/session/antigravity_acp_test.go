package session

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// A fictional instance directory name; it appears only in directory names.
const acpSessionInstance = "fixtureinstancealpha"

func TestAntigravityACPIndexKeepsSessionAfterRootRelocation(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, false)
	const id, message = "moved-session", "FauxMovedSession"
	data := fixture.Planner(1, 5, `,"text":"FauxMovedSession"`)
	fixture.Row(t, summary, id, "", "")
	logical := fixture.Log(t, native, id, platform.AntigravityPrimaryLog, data)
	index := openAntigravityTestIndex(t)
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(logical); err != nil {
		t.Fatal(err)
	}

	// The ACP root has no summary to independently invalidate the proof.
	alpha := fixture.ACPRoot(t, home, acpSessionInstance)
	moved := filepath.Join(filepath.Dir(filepath.Dir(alpha)), "fixtureinstancebravo")
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	before := paths.EnumerateRoots()
	proof := ingest.CaptureAntigravityDeletion(home)
	if proof == nil || !proof.Gone(logical) {
		t.Fatal("expected a valid absence proof before the ACP log returned")
	}

	gone, err := proof.Commit(ctx, index, logical, func(tx *sql.Tx) error {
		if _, _, err := DeleteAntigravitySource(ctx, tx, logical); err != nil {
			return err
		}
		fixture.Log(t, alpha, id, platform.AntigravityPrimaryLog, data)
		return os.Rename(filepath.Dir(alpha), moved)
	})
	if err != nil {
		t.Fatal(err)
	}
	after := paths.EnumerateRoots()
	if after.Digest != before.Digest || after.Roots[len(after.Roots)-1].Path != filepath.Join(moved, platform.AntigravityACPRootName) {
		t.Fatal("fixture must move the ACP path while keeping the same enumeration digest")
	}
	if gone {
		t.Error("committed removal after the indexed session's log returned in the relocated ACP root")
	}
	state, found, err := loadSource(ctx, index, logical)
	if err != nil || !found || state.cursor != int64(len(data)) {
		t.Errorf("index cursor = %d, want %d (found=%v): %v", state.cursor, len(data), found, err)
	}
	documents, err := Search(ctx, index, message)
	if err != nil || len(documents) != 1 {
		t.Errorf("indexed session has %d matching documents, want 1: %v", len(documents), err)
	}
}

func TestAntigravityACPSessionsIndexLikeNativeSessions(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpSessionInstance)
	db := fixture.Summary(t, alpha, false)
	fixture.RowAt(t, db, "acp-session", platform.AntigravityACPRootName, "/synthetic/acp-project", "acp-project")
	fixture.RowAt(t, db, "acp-maintenance", "", "", "acp-project")
	fixture.MarkBrainUpdate(t, db, "acp-maintenance")
	fixture.Log(t, alpha, "acp-session", platform.AntigravityPrimaryLog,
		`{"type":"USER_INPUT","step_index":0,"text":"FauxAcpPrompt","created_at":"2026-11-20T08:00:00Z"}`+"\n"+
			fixture.Planner(1, 12, `,"text":"FauxAcpReply","thinking":"FauxAcpThinkingPrivate","tool_calls":[{"name":"read_file","result":"FauxAcpResultPrivate"}]`))
	fixture.Log(t, alpha, "acp-maintenance", platform.AntigravityPrimaryLog,
		`{"type":"USER_INPUT","step_index":0,"text":"FauxAcpMaintenance","created_at":"2026-11-20T08:00:00Z"}`+"\n"+fixture.Planner(1, 3, ""))
	index := openAntigravityTestIndex(t)
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]int{"FauxAcpPrompt": 1, "FauxAcpReply": 1, "FauxAcpThinkingPrivate": 0, "FauxAcpResultPrivate": 0, "FauxPreviewPrivate": 0} {
		documents, err := Search(ctx, index, text)
		if err != nil || len(documents) != want {
			t.Errorf("search %s = %d documents, want %d: %v", text, len(documents), want, err)
		}
	}
	snapshot, err := ReadIndexSnapshot(ctx, index, "")
	if err != nil {
		t.Fatal(err)
	}
	projects := map[string]string{}
	for _, session := range snapshot.Sessions {
		if session.Client != "antigravity" {
			t.Errorf("client = %q", session.Client)
		}
		projects[session.SessionID] = session.Project
		if session.SourcePath != platform.AntigravityLogPath(fixture.Roots(t, home)[0], session.SessionID, platform.AntigravityPrimaryLog) {
			t.Errorf("%s is not keyed by its logical path", session.SessionID)
		}
	}
	// A row without a workspace borrows the project of its own family.
	if projects["acp-session"] != "/synthetic/acp-project" || projects["acp-maintenance"] != "/synthetic/acp-project" {
		t.Errorf("projects = %v", projects)
	}
}
