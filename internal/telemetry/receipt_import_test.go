package telemetry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// Like telemetry import, construct a fresh coordinator, apply an eligible
// imported record and drive one settlement. No follow-up call can consume a receipt.
func TestImportSettlementLeavesNoReceipt(t *testing.T) {
	core, _ := openStore(t)
	now := receivedAt.Add(time.Hour)
	records, err := Decode([]byte(exportBody(codexResource, completed("receipt-import", "900", "1"))))
	if err != nil {
		t.Fatal(err)
	}
	callbacks := 0
	r := &Reconciler{Store: core, Now: func() time.Time { return now }, RefreshSessions: true, SessionsChanged: func(context.Context) error { callbacks++; return nil }}
	if applied, err := r.Import(t.Context(), records, receivedAt); err != nil || applied.Pending != 1 {
		t.Fatalf("import %+v: %v", applied, err)
	}
	recordInventory(t, core, "after-import", receivedAt.Add(time.Minute))
	if got, err := r.Settle(t.Context()); err != nil || got != (store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) || callbacks != 1 {
		t.Fatalf("settlement %+v: %v callbacks=%d", got, err, callbacks)
	}
	var keys int
	if err := core.DB.QueryRow("SELECT count(*) FROM settings WHERE key IN ('telemetry.receiver.last_commit','telemetry.import.last_commit')").Scan(&keys); err != nil {
		t.Fatal(err)
	}
	t.Logf("one-shot import: receipt keys=%d", keys)
	if keys != 0 {
		t.Error("one-shot import persisted a receipt without a reader")
	}
}

// A one-shot caller does not get a receipt, but it must still distinguish
// tentative counts from confirmed counts when COMMIT returns an error.
func TestImportSettlementHidesUnconfirmedCounts(t *testing.T) {
	core, root := openStore(t)
	stageReceiptPayment(t, core, t.TempDir(), true)
	c := loseCommitReply(t, core, root)
	r := Reconciler{Store: core, Now: func() time.Time { return receivedAt.Add(time.Hour) }}
	got, err := r.Settle(t.Context())
	c.check(t, false)
	if !errors.Is(err, errReceiptLost) || got != (store.TelemetrySettleResult{}) || r.unconfirmed != nil {
		t.Fatalf("one-shot result=%+v pending=%t err=%v", got, r.unconfirmed != nil, err)
	}
	assertOwnership(t, core, "ordinary-receipt", ownership{otelEvents: 1, otelTokens: 1001, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}})
}
