package telemetry

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestProjectionFailureRetainsCommittedPreparationAndPending(t *testing.T) {
	core, root := openStore(t)
	ownedConversation(t, core, "019a1234-abcd-7000-8000-000000000001")
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err = index.DB.Exec(`CREATE TRIGGER refuse_projection BEFORE INSERT ON session_sources BEGIN SELECT RAISE(ABORT,'projection refused'); END`); err != nil {
		t.Fatal(err)
	}
	changed, err := SettleAndProject(t.Context(), core, index, receivedAt.Add(time.Hour), func(context.Context) (bool, error) {
		return true, store.ErrTelemetrySourceIdentityPending
	})
	if !changed || !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || !strings.Contains(err.Error(), "projection refused") {
		t.Fatalf("changed=%t err=%v", changed, err)
	}
}

func TestSettlementRollbackDoesNotReportTentativeChanges(t *testing.T) {
	core, root := openStore(t)
	thread := "019a1234-abcd-7000-8000-000000000001"
	importRecords(t, core, exportBody(codexResource, completed(thread, "1000", "10")))
	recordInventory(t, core, "checked", receivedAt.Add(time.Minute))
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err = core.DB.Exec(`CREATE TRIGGER abort_marker BEFORE INSERT ON telemetry_sessions BEGIN SELECT RAISE(ABORT,'refuse marker'); END`); err != nil {
		t.Fatal(err)
	}
	changed, err := SettleAndProject(t.Context(), core, index, receivedAt.Add(time.Hour), nil)
	if changed || err == nil || !strings.Contains(err.Error(), "refuse marker") || ownershipOf(t, core, thread).otelEvents != 0 {
		t.Fatalf("tentative pass reported changed=%t err=%v", changed, err)
	}
	if _, err = core.DB.Exec("DROP TRIGGER abort_marker"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		changed, err = SettleAndProject(t.Context(), core, index, receivedAt.Add(time.Hour), nil)
		if err != nil || changed != want || ownershipOf(t, core, thread).otelEvents != 1 {
			t.Fatalf("retry: changed=%t want=%t err=%v", changed, want, err)
		}
	}
}
