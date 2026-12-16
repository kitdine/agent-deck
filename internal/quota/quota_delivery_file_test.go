package quota

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	corestore "github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

func TestQuotaDeliveryIndependentDomains(t *testing.T) {
	ctx, r, lock := refreshFixture(t) // enters through a directory alias
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	dir, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	if err := unix.Flock(dir, unix.LOCK_SH|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	g, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil {
		t.Fatal("root shared lock interfered with reconciliation", err)
	}
	if err := g.locked(ctx, func(heldDeliveryGuard) error {
		other, err := unix.Openat(dir, deliveryName, deliveryOpenFlags, 0)
		if err != nil {
			return err
		}
		defer unix.Close(other)
		if err := unix.Flock(other, unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
			t.Fatal("second guard acquired", err)
		}
		if err := unix.Flock(dir, unix.LOCK_UN); err != nil {
			return err
		}

		// A managed core can hold its own shared drain pin. Simulate drain
		// after retiring the core while the independent delivery file is held.
		r.Close()
		if err := corestore.CloseReadPools(); err != nil {
			return err
		}
		return unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB)
	}); err != nil {
		t.Fatal("delivery guard interfered with directory exclusivity after drain", err)
	}

	// Like the App, this guard checks the binding without a SQLite cycle.
	appGuard := QuotaDeliveryGuard{root: g.root, id: g.id, inode: g.inode}
	if err := appGuard.locked(ctx, func(heldDeliveryGuard) error { return nil }); err != nil {
		t.Fatal("root exclusive lock interfered with delivery", err)
	}
}

func TestQuotaDeliveryInterruptedPublication(t *testing.T) {
	// Actual sync boundaries in the first reconciliation. An injected error
	// immediately after fsync leaves the same namespace as an interruption.
	for idx, label := range []string{"pending-inode", "pending-directory", "binding-directory", "linked-directory", "unlinked-directory", "epoch-inode", "epoch-directory"} {
		t.Run(label, func(t *testing.T) {
			ctx, r, l := refreshFixture(t)
			c := startIdentityCycle(t, ctx, r.store, l, time.Now())
			interrupted := QuotaDeliveryGuard{cycle: c, root: r.root, id: r.id}
			syncs := 0
			interrupted.syncFD = func(fd int) error {
				if e := unix.Fsync(fd); e != nil {
					return e
				}
				syncs++
				if syncs == idx+1 {
					return unix.EIO
				}
				return nil
			}
			e := interrupted.acquire(ctx, time.Now().Add(time.Second), true, func(h heldDeliveryGuard) error { return interrupted.publish(h, 0) })
			if !errors.Is(e, ErrQuotaDeliveryUnavailable) || syncs != idx+1 {
				t.Fatalf("syncs=%d err=%v", syncs, e)
			}
			dir, e := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if e != nil {
				t.Fatal(e)
			}
			defer unix.Close(dir)
			p, hasP, e := deliveryEntry(dir, deliveryPending)
			if e != nil {
				t.Fatal(e)
			}
			o, hasO, e := deliveryEntry(dir, deliveryName)
			if e != nil {
				t.Fatal(e)
			}
			b, hasB, e := deliveryBinding(dir)
			if e != nil {
				t.Fatal(e)
			}
			if hasP != (idx <= 3) || hasO != (idx >= 3) || hasB != (idx >= 2) {
				t.Fatalf("wrong crash image pending=%v official=%v binding=%v", hasP, hasO, hasB)
			}
			original := deliveryID(&o)
			if hasP {
				original = deliveryID(&p)
			}
			if hasB && original != b {
				t.Fatal("binding changed before recovery")
			}
			if hasP && hasO && (deliveryID(&o) != original || p.Nlink != 2 || o.Nlink != 2) {
				t.Fatal("not two names for one inode")
			}
			g, e := r.store.reconcileQuotaDelivery(ctx, c, r)
			if e != nil {
				t.Fatal(e)
			}
			final, ok, e := deliveryEntry(dir, deliveryName)
			if e != nil || !ok || !privateDeliveryInode(&final, 1) || deliveryID(&final) != original || g.inode != original {
				t.Fatal("rebound on resume", e)
			}
			if e = requireDeliveryAbsent(dir, deliveryPending); e != nil {
				t.Fatal(e)
			}
			checkEpochImage(t, filepath.Join(r.root, quotaEpochName), 0)
		})
	}
}

func TestQuotaDeliverySetupDeadline(t *testing.T) {
	for _, cancelIt := range []bool{false, true} {
		ctx, r, l := refreshFixture(t)
		c := startIdentityCycle(t, ctx, r.store, l, time.Now())
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		until := time.Now().Add(70 * time.Millisecond)
		g := QuotaDeliveryGuard{cycle: c, root: r.root, id: r.id}
		calls := 0
		g.syncFD = func(fd int) error {
			calls++
			if cancelIt {
				cancel()
			} else {
				time.Sleep(time.Until(until) + time.Millisecond)
			}
			return unix.Fsync(fd)
		}
		e := g.acquire(ctx, until, true, func(heldDeliveryGuard) error { t.Fatal("late lock authorized"); return nil })
		want := ErrQuotaDeliveryBusy
		if cancelIt {
			want = context.Canceled
		}
		if !errors.Is(e, want) || calls != 1 {
			t.Fatal(e, calls)
		}
		dir, e := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if e != nil {
			t.Fatal(e)
		}
		_, bound, e := deliveryBinding(dir)
		if e != nil || bound {
			t.Fatal("late binding", e)
		}
		if e = requireDeliveryAbsent(dir, deliveryName); e != nil {
			t.Fatal(e)
		}
		unix.Close(dir)
	}
}

func TestQuotaDeliveryRefusesRebind(t *testing.T) {
	for _, kind := range []string{"missing", "replaced", "wrong-mode", "symlink", "fifo", "directory", "extra-link", "binding-missing", "binding-malformed", "binding-different", "pending-different", "bound-stage-missing", "bound-stage-replaced", "two-names-different", "prior-epoch", "unbound-official", "unsafe-unbound-stage"} {
		t.Run(kind, func(t *testing.T) {
			ctx, r, l := refreshFixture(t)
			c := startIdentityCycle(t, ctx, r.store, l, time.Now())
			g, e := r.store.reconcileQuotaDelivery(ctx, c, r)
			if e != nil {
				t.Fatal(e)
			}
			dir, e := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if e != nil {
				t.Fatal(e)
			}
			defer unix.Close(dir)
			old, e := unix.Openat(dir, deliveryName, deliveryOpenFlags, 0)
			if e != nil {
				t.Fatal(e)
			}
			defer unix.Close(old)
			if e = unix.Flock(old, unix.LOCK_EX|unix.LOCK_NB); e != nil {
				t.Fatal(e)
			}
			file := filepath.Join(r.root, deliveryName)
			stage := filepath.Join(r.root, deliveryPending)
			epoch := filepath.Join(r.root, quotaEpochName)
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			switch kind {
			case "missing":
				must(os.Remove(file))
			case "replaced":
				must(os.Remove(file))
				must(os.WriteFile(file, nil, 0600))
			case "wrong-mode":
				must(os.Chmod(file, 0644))
			case "symlink":
				must(os.Rename(file, file+".old"))
				must(os.Symlink(file+".old", file))
			case "fifo":
				must(os.Remove(file))
				must(unix.Mkfifo(file, 0600))
			case "directory":
				must(os.Remove(file))
				must(os.Mkdir(file, 0700))
			case "extra-link":
				must(os.Link(file, file+".extra"))
			case "binding-missing":
				must(unix.Fremovexattr(dir, deliveryAttr))
			case "binding-malformed":
				must(unix.Fsetxattr(dir, deliveryAttr, []byte{1}, unix.XATTR_REPLACE))
			case "binding-different":
				id := g.inode
				binary.BigEndian.PutUint64(id[8:], binary.BigEndian.Uint64(id[8:])+1)
				must(unix.Fsetxattr(dir, deliveryAttr, id[:], unix.XATTR_REPLACE))
			case "pending-different":
				must(os.WriteFile(stage, nil, 0600))
			case "bound-stage-missing":
				must(os.Remove(file))
				must(os.Remove(epoch))
			case "bound-stage-replaced":
				must(os.Remove(file))
				must(os.Remove(epoch))
				must(os.WriteFile(stage, nil, 0600))
			case "two-names-different":
				must(os.Remove(epoch))
				must(os.WriteFile(stage, nil, 0600))
			case "prior-epoch":
				must(os.Remove(file))
				must(unix.Fremovexattr(dir, deliveryAttr))
			case "unbound-official":
				must(os.Remove(epoch))
				must(unix.Fremovexattr(dir, deliveryAttr))
			case "unsafe-unbound-stage":
				must(os.Remove(file))
				must(os.Remove(epoch))
				must(unix.Fremovexattr(dir, deliveryAttr))
				must(os.Symlink("absent", stage))
			}
			attr := func() string {
				var b [128]byte
				n, e := unix.Fgetxattr(dir, deliveryAttr, b[:])
				if e != nil {
					return e.Error()
				}
				return string(b[:n])
			}
			// The read-only report agrees with the guard on every refused state.
			if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || usable {
				t.Fatalf("a refused guard is reported as %v, %v", present, usable)
			}
			before := attr()
			if newGuard, e := r.store.reconcileQuotaDelivery(ctx, c, r); newGuard != nil || !errors.Is(e, ErrQuotaDeliveryUnavailable) {
				t.Fatalf("refreshed invalid guard: %v", e)
			}
			if after := attr(); after != before {
				t.Fatal("silently changed binding")
			}
			if kind == "missing" || kind == "replaced" {
				out, e := g.ApplyClaudeIdentity(ctx, IdentityObservation{State: IdentitySignedOut}, time.Time{}, time.Time{})
				if !errors.Is(e, ErrQuotaDeliveryUnavailable) || out.Outcome != WriteUnresolved {
					t.Fatal(out, e)
				}
				state, e := r.store.CommittedClaudeContext(ctx, c)
				if e != nil || state.Generation != 0 {
					t.Fatal(state, e)
				}
			}
		})
	}
}

func TestQuotaDeliveryOwnerValidation(t *testing.T) {
	var st unix.Stat_t
	st.Mode = unix.S_IFREG | 0600
	st.Nlink = 1
	st.Uid = uint32(os.Geteuid())
	if !privateDeliveryInode(&st, 1) {
		t.Fatal("valid inode refused")
	}
	st.Uid ^= 1
	if privateDeliveryInode(&st, 1) {
		t.Fatal("foreign owner accepted")
	}
}

// The notifier XCTest launches this test binary only in its private fixture
// directory. No CLI, service, account, or notification center participates.
func TestQuotaDeliverySwiftPeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "sai-independent-guard-peer" {
		t.Skip("Swift subprocess fixture")
	}
	root, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	marker, e := os.ReadFile(filepath.Join(root, "test-fixture"))
	if e != nil || string(marker) != "synthetic delivery guard\n" {
		t.Fatal("missing fixture")
	}
	ctx := t.Context()
	core, e := corestore.Open(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer core.Close()
	l, e := corestore.AcquireQuotaRefreshLock(ctx, root, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Release()
	s := NewWritableStore(core)
	c := startIdentityCycle(t, ctx, s, l, time.Now())
	g, e := s.ReconcileQuotaDelivery(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	in := bufio.NewScanner(os.Stdin)
	e = g.locked(ctx, func(_ heldDeliveryGuard) error {
		fmt.Println("held " + g.StateRootID())
		if !in.Scan() || in.Text() != "release" {
			return errors.New("missing release")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	fmt.Println("released")
	for _, wantBusy := range []bool{true, false} {
		if !in.Scan() || in.Text() != "apply" {
			t.Fatal("missing apply")
		}
		result, e := g.ApplyClaudeIdentity(ctx, IdentityObservation{State: IdentitySignedOut}, time.Time{}, time.Time{})
		if wantBusy {
			if !errors.Is(e, ErrQuotaDeliveryBusy) || result.Outcome != WriteUnresolved {
				t.Fatal(result, e)
			}
			fmt.Println("busy")
		} else {
			if e != nil || result.Outcome != WriteCommitted || result.Generation != 1 {
				t.Fatal(result, e)
			}
			fmt.Println("committed")
		}
	}
}

func TestQuotaDeliverySetupAndFlockShareDeadline(t *testing.T) {
	ctx, r, l := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, l, time.Now())
	fd, e := unix.Open(filepath.Join(r.root, deliveryPending), unix.O_RDONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(fd)
	if e = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
		t.Fatal(e)
	}
	g := QuotaDeliveryGuard{cycle: c, root: r.root, id: r.id}
	first := true
	g.syncFD = func(fd int) error {
		if first {
			first = false
			time.Sleep(250 * time.Millisecond)
		}
		return unix.Fsync(fd)
	}
	began := time.Now()
	e = g.acquire(ctx, began.Add(450*time.Millisecond), true, func(heldDeliveryGuard) error { t.Fatal("admitted late"); return nil })
	elapsed := time.Since(began)
	if !errors.Is(e, ErrQuotaDeliveryBusy) || elapsed < 450*time.Millisecond || elapsed > 630*time.Millisecond {
		t.Fatal(elapsed, e)
	}
	if _, e = os.Stat(filepath.Join(r.root, deliveryName)); e != nil {
		t.Fatal("never reached flock", e)
	}
	t.Logf("250 ms of setup consumed the same 450 ms budget; returned at %v", elapsed)
}

func canonicalQuotaFixtureRoot(t *testing.T, path string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve fixture root: %v", err)
	}
	return root
}

func TestQuotaDeliveryProcessDeathDuringSetup(t *testing.T) {
	const fixture = "quota-file-crash-fixture"
	const phaseTimeout = 8 * time.Second
	open := func(t *testing.T, root string) (*Store, RefreshCycle) {
		t.Helper()
		core, e := corestore.Open(t.Context(), root)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { core.Close() })
		lock, e := corestore.AcquireQuotaRefreshLock(t.Context(), root, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { lock.Release() })
		s := NewWritableStore(core)
		return s, startIdentityCycle(t, t.Context(), s, lock, time.Now())
	}
	if len(os.Args) >= 3 && os.Args[len(os.Args)-2] == fixture {
		root, e := os.Getwd()
		if e != nil {
			t.Fatal(e)
		}
		if b, e := os.ReadFile("test-fixture"); e != nil || string(b) != fixture {
			t.Fatal("wrong fixture")
		}
		at, e := strconv.Atoi(os.Args[len(os.Args)-1])
		if e != nil || at < 1 || at > 7 {
			t.Fatal("bad boundary")
		}
		root = canonicalQuotaFixtureRoot(t, root)
		s, c := open(t, root)
		g := QuotaDeliveryGuard{root: root, cycle: c}
		count := 0
		g.syncFD = func(fd int) error {
			count++
			// Exit with descriptors and leases held, before acknowledging this sync.
			if count == at {
				os.Exit(73)
			}
			return unix.Fsync(fd)
		}
		e = g.acquire(t.Context(), time.Now().Add(time.Second), true, func(h heldDeliveryGuard) error {
			state, e := s.CommittedClaudeContext(t.Context(), c)
			if e != nil {
				return e
			}
			return g.publish(h, state.Generation)
		})
		t.Fatalf("child survived (syncs=%d err=%v)", count, e)
	}
	for idx, label := range []string{"created", "before-binding", "after-binding", "two-names", "after-unlink", "epoch-staged", "epoch-renamed"} {
		t.Run(label, func(t *testing.T) {
			root := canonicalQuotaFixtureRoot(t, t.TempDir())
			if e := os.WriteFile(filepath.Join(root, "test-fixture"), []byte(fixture), 0600); e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), phaseTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuotaDeliveryProcessDeathDuringSetup$", "--", fixture, strconv.Itoa(idx+1))
			cmd.Dir = root
			b, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("child %v: %s", e, b)
			}
			file := deliveryPending
			if idx >= 4 {
				file = deliveryName
			}
			before, e := os.Lstat(filepath.Join(root, file))
			if e != nil {
				t.Fatal(e)
			}
			// A setup that died part way can resume, so it is never a guard
			// the manual rebuild may remove.
			if present, usable := DeliveryGuardUsable(root, ClientClaude); !present || !usable {
				t.Fatalf("an interrupted setup is reported as %v, %v", present, usable)
			}
			if runtime.GOOS != "darwin" {
				// CombinedOutput has reaped this fixture's only child. Simulate
				// manual recovery of its refresh lease without touching the delivery files.
				owner := fmt.Sprintf("v1:%d:", cmd.Process.Pid)
				path := filepath.Join(root, "quota-refresh.lock")
				token, err := os.ReadFile(path)
				if err != nil || !strings.HasPrefix(string(token), owner) {
					t.Fatalf("quota-refresh.lock is not the reaped child's lease: %v", err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			s, c := open(t, root)
			if idx == 2 {
				// The child exited after XATTR_CREATE but before fsync(root).
				// Neither a failed re-sync nor expiry during a successful re-sync
				// may publish the final name on a later cycle.
				dir, err := unix.Open(root, unix.O_DIRECTORY|unix.O_RDONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(dir)
				original, ok, err := deliveryBinding(dir)
				if err != nil || !ok {
					t.Fatal("missing committed binding", err)
				}
				for _, expire := range []bool{false, true} {
					calls := 0
					deadline := time.Now().Add(time.Second)
					if expire {
						deadline = time.Now().Add(100 * time.Millisecond)
					}
					interrupted := QuotaDeliveryGuard{root: root, cycle: c, syncFD: func(fd int) error {
						calls++
						var st, physical unix.Stat_t
						if unix.Fstat(fd, &st) != nil || unix.Fstat(dir, &physical) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || deliveryID(&st) != deliveryID(&physical) {
							t.Fatal("resumption did not sync the original root")
						}
						if e := requireDeliveryAbsent(dir, deliveryName); e != nil {
							t.Fatal("published before resumed sync")
						}
						if !expire {
							return unix.EIO
						}
						time.Sleep(time.Until(deadline) + time.Millisecond)
						return unix.Fsync(fd)
					}}
					err = interrupted.acquire(ctx, deadline, true, func(heldDeliveryGuard) error { t.Fatal("late publication"); return nil })
					want := ErrQuotaDeliveryUnavailable
					if expire {
						want = ErrQuotaDeliveryBusy
					}
					if !errors.Is(err, want) || calls != 1 {
						t.Fatalf("resume calls=%d err=%v", calls, err)
					}
					if err = requireDeliveryAbsent(dir, deliveryName); err != nil {
						t.Fatal("continued publication after failed/late sync", err)
					}
					got, ok, e := deliveryBinding(dir)
					if e != nil || !ok || got != original {
						t.Fatal("changed binding", e)
					}
					stage, ok, e := deliveryEntry(dir, deliveryPending)
					if e != nil || !ok || deliveryID(&stage) != original || stage.Nlink != 1 {
						t.Fatal("lost pending inode", e)
					}
				}
			}
			reconcileCtx, stopReconcile := context.WithTimeout(t.Context(), phaseTimeout)
			defer stopReconcile()
			if _, e = s.ReconcileQuotaDelivery(reconcileCtx, c); e != nil {
				t.Fatal(e)
			}
			after, e := os.Lstat(filepath.Join(root, deliveryName))
			if e != nil || !os.SameFile(before, after) {
				t.Fatal("recovery switched inode", e)
			}
			if _, e = os.Lstat(filepath.Join(root, deliveryPending)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("pending survived", e)
			}
			checkEpochImage(t, filepath.Join(root, quotaEpochName), 0)
		})
	}
}

// A volume's device number can differ after a restart. The binding names an
// inode of the state root, so a recorded device number that no longer matches
// must not make the guard unavailable; a different inode still does.
func TestQuotaDeliveryBindingSurvivesAnotherDeviceNumber(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	if present, _ := DeliveryGuardUsable(r.root, ClientClaude); present {
		t.Fatal("a guard is reported before any was set up")
	}
	g, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil {
		t.Fatal(err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || !usable {
		t.Fatalf("a new guard is reported as %v, %v", present, usable)
	}
	if present, _ := DeliveryGuardUsable(r.root, ClientAntigravity); present {
		t.Fatal("the other client's guard is reported")
	}
	dir, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	recorded := g.inode
	binary.BigEndian.PutUint64(recorded[:8], binary.BigEndian.Uint64(recorded[:8])+1)
	if err := unix.Fsetxattr(dir, deliveryAttr, recorded[:], unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	again, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil || again == nil || again.inode != g.inode {
		t.Fatalf("guard after the device number changed = %v, %v", again, err)
	}
	if err := again.locked(ctx, func(heldDeliveryGuard) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || !usable {
		t.Fatalf("after the device number changed the guard is reported as %v, %v", present, usable)
	}
	binary.BigEndian.PutUint64(recorded[8:], binary.BigEndian.Uint64(recorded[8:])+1)
	if err := unix.Fsetxattr(dir, deliveryAttr, recorded[:], unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	if other, err := r.store.reconcileQuotaDelivery(ctx, c, r); other != nil || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("guard bound to another inode = %v, %v", other, err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || usable {
		t.Fatalf("a guard bound to another inode is reported as %v, %v", present, usable)
	}
}

// A guard whose binding no longer matches stays refused on scheduled
// refreshes. A refresh the person asked for sets it up again, with the
// committed generation, because nothing else can.
func TestManualRefreshRebuildsAnUnusableDeliveryGuard(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	g, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	before, ok := readQuotaEpoch(dir)
	if !ok {
		t.Fatal("no epoch was published")
	}
	other := g.inode
	binary.BigEndian.PutUint64(other[8:], binary.BigEndian.Uint64(other[8:])+1)
	if err := unix.Fsetxattr(dir, deliveryAttr, other[:], unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	s := Scheduler{Store: r.store}
	if again, err := s.reconcileDelivery(ctx, c, r, ClientClaude, TriggerBackground); again != nil || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("a scheduled refresh rebuilt the guard: %v, %v", again, err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || usable {
		t.Fatalf("after a scheduled refresh the guard is %v, %v", present, usable)
	}
	rebuilt, err := s.reconcileDelivery(ctx, c, r, ClientClaude, TriggerManual)
	if err != nil || rebuilt == nil {
		t.Fatalf("a manual refresh left the guard unusable: %v", err)
	}
	if err := rebuilt.locked(ctx, func(heldDeliveryGuard) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || !usable {
		t.Fatalf("the rebuilt guard is %v, %v", present, usable)
	}
	if after, ok := readQuotaEpoch(dir); !ok || after != before {
		t.Fatalf("epoch after the rebuild = %v, %v, want %v", after, ok, before)
	}
	// A usable guard is left as it is.
	kept, err := s.reconcileDelivery(ctx, c, r, ClientClaude, TriggerManual)
	if err != nil || kept == nil || kept.inode != rebuilt.inode {
		t.Fatalf("a usable guard was replaced: %v, %v", kept, err)
	}
}

// The rebuild removes files only from a guard its own files show to be
// unusable. A guard refused for another reason keeps them.
func TestManualRefreshKeepsAGuardRefusedForAnotherReason(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	g, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil {
		t.Fatal(err)
	}
	// The generation file cannot be replaced, so reconciliation is refused
	// while the lock file and its binding still agree.
	epoch := filepath.Join(r.root, quotaEpochName)
	if err := os.Remove(epoch); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(epoch, 0700); err != nil {
		t.Fatal(err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || !usable {
		t.Fatalf("the guard's own files are reported as %v, %v", present, usable)
	}
	s := Scheduler{Store: r.store}
	if again, err := s.reconcileDelivery(ctx, c, r, ClientClaude, TriggerManual); again != nil || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("reconciliation = %v, %v", again, err)
	}
	dir, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	if id, bound, err := deliveryBinding(dir); err != nil || !bound || id != g.inode {
		t.Fatalf("binding after the refused refresh = %v, %v, %v", id, bound, err)
	}
	if st, live, err := deliveryEntry(dir, deliveryName); err != nil || !live || deliveryID(&st) != g.inode {
		t.Fatalf("lock file after the refused refresh: %v, %v", live, err)
	}
}

// A stray staged file makes the guard unusable; the rebuild removes it too.
func TestManualRefreshRebuildsAGuardWithAStrayStagedFile(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	if _, err := r.store.reconcileQuotaDelivery(ctx, c, r); err != nil {
		t.Fatal(err)
	}
	// Not a private file, so a later setup cannot adopt and remove it itself.
	if err := os.WriteFile(filepath.Join(r.root, deliveryPending), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(r.root, deliveryPending), 0644); err != nil {
		t.Fatal(err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || usable {
		t.Fatalf("a guard with a stray staged file is reported as %v, %v", present, usable)
	}
	rebuilt, err := (Scheduler{Store: r.store}).reconcileDelivery(ctx, c, r, ClientClaude, TriggerManual)
	if err != nil || rebuilt == nil {
		t.Fatalf("manual refresh: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(r.root, deliveryPending)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the staged file is still there: %v", err)
	}
	if present, usable := DeliveryGuardUsable(r.root, ClientClaude); !present || !usable {
		t.Fatalf("the rebuilt guard is %v, %v", present, usable)
	}
}

// Nothing is removed by a cycle that no longer holds the refresh lock.
func TestManualRefreshRemovesNothingWithoutTheRefreshLock(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	c := startIdentityCycle(t, ctx, r.store, lock, time.Now())
	g, err := r.store.reconcileQuotaDelivery(ctx, c, r)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	other := g.inode
	binary.BigEndian.PutUint64(other[8:], binary.BigEndian.Uint64(other[8:])+1)
	if err := unix.Fsetxattr(dir, deliveryAttr, other[:], unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.root, "quota-refresh.lock")); err != nil {
		t.Fatal(err)
	}
	if again, err := (Scheduler{Store: r.store}).reconcileDelivery(ctx, c, r, ClientClaude, TriggerManual); again != nil || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("reconciliation without the refresh lock = %v, %v", again, err)
	}
	if st, live, err := deliveryEntry(dir, deliveryName); err != nil || !live || deliveryID(&st) != g.inode {
		t.Fatalf("lock file after the refused refresh: %v, %v", live, err)
	}
	if id, bound, err := deliveryBinding(dir); err != nil || !bound || id != other {
		t.Fatalf("binding after the refused refresh = %v, %v, %v", id, bound, err)
	}
}
