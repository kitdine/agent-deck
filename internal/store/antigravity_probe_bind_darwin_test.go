package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

func TestScanSchemaProbeKeepsBothProofBindings(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	reads := countLinkedSchemaProbeReads(t, func() {
		if !LockOwnedByCurrentProcess(filepath.Join(f.root, "scan.lock")) || !LockOwnedByCurrentProcess(filepath.Join(f.root, "state.lock")) {
			t.Fatal("probe outside expected locks")
		}
		info, err := os.Lstat(f.core.path)
		if err != nil || lockLinkCount(info) != 2 {
			t.Fatalf("linked probe: %v, %v", info, err)
		}
		usage := f.core.BindAntigravityProof(ctx, f.root, ingest.AntigravityProofUsage)
		sessions := f.sessions.BindAntigravityProof(ctx, f.root, ingest.AntigravityProofSession)
		if usage == nil || sessions == nil || !usage.current() || !sessions.current() || !f.round.canExchange() {
			t.Errorf("linked probe interrupted dual binding: usage=%v session=%v", usage != nil, sessions != nil)
		}
	})
	other, err := Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if *reads != 1 {
		t.Fatalf("linked reads during scan = %d, want 1", *reads)
	}
}
