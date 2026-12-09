package session

import (
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// A fictional instance directory name; it appears only in directory names.
const acpSessionInstance = "fixtureinstancealpha"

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
