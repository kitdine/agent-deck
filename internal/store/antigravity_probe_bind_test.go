package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestScanSchemaProbeKeepsBothProofBindings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("linked schema probe requires Darwin")
	}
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

// A watch keeps the core open. Model an already running probe from another
// process before the next scan takes its lock, with no intervening core Open.
func TestScanProofWatchRebindsDuringProbe(t *testing.T) {
	f := newCoordinationFixture(t)
	f.round.Close()
	if err := f.scan.Release(); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(f.root, schemaProbeDirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f.core.path, filepath.Join(dir, "agentdeck.sqlite3")); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	lock, err := AcquireScanLock(ctx, f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	r := NewAntigravityProofRound(ctx, f.root, f.access)
	if r == nil || !r.canExchange() {
		t.Fatal("reused Store failed to bind with probe in progress")
	}
	defer r.Close()
	p, err := r.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatalf("commit during probe: %v", err)
	}
}

func TestScanProofRefusesUnaccountedLinks(t *testing.T) {
	f := newCoordinationFixture(t)
	for _, tc := range []string{"outside", "wrong_directory", "symlink_directory", "permissions", "wrong_name", "case", "symlink_file", "different_file", "extra", "session"} {
		t.Run(tc, func(t *testing.T) {
			parent := t.TempDir()
			dir, err := os.MkdirTemp(f.root, schemaProbeDirPrefix)
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			b := f.round.usage
			name := "agentdeck.sqlite3"
			target := filepath.Join(dir, name)
			switch tc {
			case "outside":
				target = filepath.Join(parent, name)
			case "wrong_directory":
				target = filepath.Join(f.root, "unmanaged")
			case "symlink_directory":
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(parent, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(parent, dir); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(parent, name)
			case "permissions":
				if err := os.Chmod(dir, 0750); err != nil {
					t.Fatal(err)
				}
			case "wrong_name":
				target = filepath.Join(dir, "wrong")
			case "case":
				target = filepath.Join(dir, "AgentDeck.sqlite3")
			case "symlink_file":
				if err := os.Symlink(f.core.path, target); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(parent, name)
			case "different_file":
				if err := os.WriteFile(target, nil, 0600); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(parent, name)
			case "extra":
				if err := os.Link(f.core.path, target); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(parent, name)
			case "session":
				b = f.round.session
			}
			if err := os.Link(b.store.path, target); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(target)
			var bind *ProofBindError
			if err := b.checkCurrent(); !errors.As(err, &bind) || bind.Check() != "file_link_count" {
				t.Fatalf("unexpected link decision: %v", err)
			}
			if b.store.BindAntigravityProof(t.Context(), f.root, b.domain) != nil {
				t.Fatal("bound an unexpected link")
			}
		})
	}
}

func TestScanProofLinkRecheck(t *testing.T) {
	f := newCoordinationFixture(t)
	b := f.round.usage
	stat := func() os.FileInfo {
		info, err := os.Lstat(f.core.path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	never := func(string, os.FileInfo) (uint64, error) { t.Fatal("unexpected enumeration"); return 0, nil }
	if !b.validLinks(stat(), never) {
		t.Fatal("single link refused")
	}
	zero := stat()
	zero.Sys().(*syscall.Stat_t).Nlink = 0
	if !b.validLinks(zero, never) {
		t.Fatal("transient APFS zero count refused")
	}
	dir, err := os.MkdirTemp(f.root, schemaProbeDirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "agentdeck.sqlite3")
	if err := os.Link(f.core.path, probe); err != nil {
		t.Fatal(err)
	}
	if !b.validLinks(stat(), func(root string, file os.FileInfo) (uint64, error) {
		if err := os.Remove(probe); err != nil {
			t.Fatal(err)
		}
		return countSchemaProbeLinks(root, file)
	}) {
		t.Fatal("lost binding while probe ended")
	}
	if err := os.Link(f.core.path, probe); err != nil {
		t.Fatal(err)
	}
	second, err := os.MkdirTemp(f.root, schemaProbeDirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(second, "agentdeck.sqlite3")
	calls := 0
	if !b.validLinks(stat(), func(root string, file os.FileInfo) (uint64, error) {
		calls++
		n, err := countSchemaProbeLinks(root, file)
		if calls == 1 {
			if err := os.Link(f.core.path, link); err != nil {
				t.Fatal(err)
			}
		}
		return n, err
	}) || calls != 2 || !b.current() {
		t.Fatalf("probe started during enumeration: checks=%d", calls)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(f.root, "extra")
	calls = 0
	if b.validLinks(stat(), func(root string, file os.FileInfo) (uint64, error) {
		calls++
		n, err := countSchemaProbeLinks(root, file)
		if calls == 1 {
			if err := os.Link(f.core.path, extra); err != nil {
				t.Fatal(err)
			}
		}
		return n, err
	}) || calls > proofLinkAttempts {
		t.Fatalf("extra link admitted or unbounded rechecks: %d", calls)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if b.validLinks(stat(), func(root string, file os.FileInfo) (uint64, error) {
		n, err := countSchemaProbeLinks(root, file)
		if err := os.Rename(f.core.path, extra); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.core.path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(f.core.path, filepath.Join(dir, "other")); err != nil {
			t.Fatal(err)
		}
		return n, err
	}) {
		t.Fatal("replacement with equal link count admitted")
	}
	if err := os.Rename(extra, f.core.path); err != nil {
		t.Fatal(err)
	}
}

func TestProofBindingHidesOwnershipCause(t *testing.T) {
	cause := &platform.ErrStateOwnershipRefused{Resource: "state_root", Reason: "test"}
	err := &ProofBindError{"ownership", cause}
	var public *platform.ErrStateOwnershipRefused
	if errors.As(err, &public) || !errors.Is(err, ErrAntigravityProofUnavailable) || err.DiagnosticCause() != cause || err.Error() != ErrAntigravityProofUnavailable.Error() {
		t.Fatal("binding changed public ownership or lost private cause")
	}
}
