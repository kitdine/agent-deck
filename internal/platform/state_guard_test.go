package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type ownershipTestResolver struct {
	account   string
	installed atomic.Bool
	resolved  chan struct{}
}

func (r *ownershipTestResolver) AccountHome() (string, error) { return r.account, nil }
func (r *ownershipTestResolver) Resolve() InstallationIdentity {
	if r.resolved != nil {
		select {
		case r.resolved <- struct{}{}:
		default:
		}
	}
	if r.installed.Load() {
		return InstallationIdentity{Installed: true, Channel: "make"}
	}
	return InstallationIdentity{Reason: "receipt_other_executable"}
}

// Account injection stays private to this package's tests. These tests are
// serial because the production resolver is a process-startup dependency.
func ownershipFixture(t *testing.T) (*ownershipTestResolver, string) {
	t.Helper()
	account, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &ownershipTestResolver{account: account}
	installationResolver.RLock()
	old := installationResolver.value
	installationResolver.RUnlock()
	oldAccountHome := statePaths.accountHome
	SetInstallationResolver(r)
	statePaths = pathResolver{accountHome: AccountHome, lstat: os.Lstat, readlink: os.Readlink}
	t.Cleanup(func() {
		if err := ReleaseStateOwnership(); err != nil {
			t.Error(err)
		}
		SetInstallationResolver(old)
		statePaths = pathResolver{accountHome: oldAccountHome, lstat: os.Lstat, readlink: os.Readlink}
	})
	return r, filepath.Join(account, ".agentdeck")
}

func requireStateRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	var refused *ErrStateOwnershipRefused
	if !errors.As(err, &refused) || refused.Resource != "state_root" || refused.Reason != reason {
		t.Fatalf("refusal = %#v, %v; want %s", refused, err, reason)
	}
}

func TestGuardStateRootRefusesBeforeDescendantMetadata(t *testing.T) {
	r, real := ownershipFixture(t)
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(r.account, "outside")
	inner := filepath.Join(r.account, "inner")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(inner, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(inner, filepath.Join(outside, "jump")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(outside, "alias")); err != nil {
		t.Fatal(err)
	}
	statePaths.lstat = func(path string) (os.FileInfo, error) {
		if filepath.Dir(path) == real {
			t.Fatalf("guard reached protected child %q", path)
		}
		return os.Lstat(path)
	}
	paths := []string{real, real + "/sentinel", outside + "/alias/sentinel", outside + "/jump/../.agentdeck/sentinel"}
	// Case folding is a volume property, not a property of every supported
	// host. The macOS barrier suite independently checks native aliases too.
	caseAlias := filepath.Join(r.account, ".AGENTDECK")
	actual, _ := os.Stat(real)
	if alias, err := os.Stat(caseAlias); err == nil && os.SameFile(actual, alias) {
		paths = append(paths, caseAlias+"/sentinel")
	} else if _, err := GuardStateRoot(caseAlias + "/sentinel"); err != nil {
		t.Fatalf("distinct case-sensitive state path refused: %v", err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path)+path[len(r.account):], func(t *testing.T) {
			_, err := GuardStateRoot(path)
			requireStateRefusal(t, err, "receipt_other_executable")
		})
	}
	if _, err := os.Stat(filepath.Join(r.account, "Library")); !os.IsNotExist(err) {
		t.Fatalf("uninstalled guard created ownership-lock directory: %v", err)
	}
}

func TestGuardStateRootUsesPhysicalPathForAllowedWrites(t *testing.T) {
	r, _ := ownershipFixture(t)
	physical := filepath.Join(r.account, "physical")
	if err := os.MkdirAll(filepath.Join(physical, "inner"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(r.account, "link")
	if err := os.Symlink(filepath.Join(physical, "inner"), link); err != nil {
		t.Fatal(err)
	}
	input := link + "/../state"
	want := filepath.Join(physical, "state")
	got, err := GuardStateRoot(input)
	if err != nil || got != want {
		t.Fatalf("physical path = %q, %v; want %q", got, err, want)
	}
	if err := EnsureStateRoot(input); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.account, "state")); !os.IsNotExist(err) {
		t.Fatalf("lexically cleaned path was used: %v", err)
	}
}

func TestGuardStateRootSessionBlocksExclusiveUntilTeardown(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	got, err := GuardStateRoot(real)
	if err != nil || got != real {
		t.Fatalf("guard = %q, %v", got, err)
	}
	if _, err := GuardStateRoot(real); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if lock, err := AcquireOwnershipLock(ctx, r.account, true); !errors.Is(err, context.DeadlineExceeded) {
		if lock != nil {
			lock.Release()
		}
		t.Fatalf("exclusive acquired during shared session: %v", err)
	}
	if err := ReleaseStateOwnership(); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireOwnershipLock(context.Background(), r.account, true)
	if err != nil {
		t.Fatal(err)
	}
	lock.Release()
}

func TestGuardStateRootResolvesIdentityAfterWaitingForSharedLock(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	r.resolved = make(chan struct{}, 2)
	exclusive, err := AcquireOwnershipLock(context.Background(), r.account, true)
	if err != nil {
		t.Fatal(err)
	}
	defer exclusive.Release()
	done := make(chan error, 1)
	go func() { _, err := GuardStateRoot(real); done <- err }()
	select {
	case <-r.resolved:
	case <-time.After(2 * time.Second):
		t.Fatal("guard never checked initial identity")
	}
	r.installed.Store(false)
	exclusive.Release()
	select {
	case err := <-done:
		requireStateRefusal(t, err, "receipt_other_executable")
	case <-time.After(2 * time.Second):
		t.Fatal("guard did not resume")
	}
	if _, err := os.Stat(real); !os.IsNotExist(err) {
		t.Fatalf("refused root was created: %v", err)
	}
}

func TestRevalidateOwnershipMarksRevocationAndRetainsLockForTeardown(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	if _, err := GuardStateRoot(real); err != nil {
		t.Fatal(err)
	}
	r.installed.Store(false)
	err := RevalidateOwnership(real)
	requireStateRefusal(t, err, "receipt_other_executable")
	var refused *ErrStateOwnershipRefused
	if !errors.As(err, &refused) || !refused.Revoked {
		t.Fatal("missing revoked disposition")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if lock, err := AcquireOwnershipLock(ctx, r.account, true); !errors.Is(err, context.DeadlineExceeded) {
		if lock != nil {
			lock.Release()
		}
		t.Fatalf("session released before consumer teardown: %v", err)
	}
}

func TestGuardStateRootFailsClosedOnUnresolvablePathsAndMissingResolver(t *testing.T) {
	r, real := ownershipFixture(t)
	_, err := GuardStateRoot(filepath.Join(r.account, "missing") + "/../state")
	requireStateRefusal(t, err, "state_path_unresolved")
	SetInstallationResolver(nil)
	// Protected-set discovery uses the isolated test account independently of
	// the deliberately absent identity resolver.
	statePaths = pathResolver{accountHome: r.AccountHome, lstat: os.Lstat, readlink: os.Readlink}
	_, err = GuardStateRoot(real)
	requireStateRefusal(t, err, "receipt_missing")
	statePaths = pathResolver{accountHome: func() (string, error) { return "", errors.New("unavailable account") }, lstat: os.Lstat, readlink: os.Readlink}
	_, err = GuardStateRoot(filepath.Join(r.account, "isolated"))
	requireStateRefusal(t, err, "real_root_unresolved")
}

// A migration never waits for a session of its own process, never turns one
// into an exclusive session, and lets nobody else in while it runs.
func TestStateMigrationOwnsProtectedStateAlone(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	if StateMigrationAdmitted(real) || StateOwnershipHeld() {
		t.Fatal("admitted without a session")
	}
	if _, err := GuardStateRoot(real); err != nil {
		t.Fatal(err)
	}
	if StateMigrationAdmitted(real) || !StateOwnershipHeld() {
		t.Fatal("a shared session admitted an upgrade")
	}
	started := time.Now()
	_, err := AcquireStateMigration(t.Context(), real)
	requireStateRefusal(t, err, "ownership_busy")
	if waited := time.Since(started); waited > time.Second {
		t.Fatalf("waited %v for this process's own session", waited)
	}
	if !StateOwnershipHeld() {
		t.Fatal("a refused upgrade dropped the caller's session")
	}
	if err := ReleaseStateOwnership(); err != nil {
		t.Fatal(err)
	}

	release, err := AcquireStateMigration(t.Context(), real)
	if err != nil {
		t.Fatal(err)
	}
	if !StateMigrationAdmitted(real) {
		t.Fatal("the exclusive session does not admit an upgrade")
	}
	// Guards inside the upgrade reuse its session.
	if got, err := GuardStateRoot(real); err != nil || got != real {
		t.Fatalf("nested guard = %q, %v", got, err)
	}
	if err := RevalidateOwnership(real); err != nil || !StateMigrationAdmitted(real) {
		t.Fatalf("nested revalidation: %v", err)
	}
	for _, exclusive := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		lock, err := AcquireOwnershipLock(ctx, r.account, exclusive)
		cancel()
		if err == nil {
			lock.Release()
			t.Fatalf("another program was admitted during the upgrade, exclusive=%t", exclusive)
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if StateMigrationAdmitted(real) || StateOwnershipHeld() {
		t.Fatal("the session outlived the upgrade")
	}
	lock, err := AcquireOwnershipLock(t.Context(), r.account, true)
	if err != nil {
		t.Fatal(err)
	}
	lock.Release()
}

func TestStateMigrationAdmissionByRootAndInstallation(t *testing.T) {
	r, real := ownershipFixture(t)
	custom := filepath.Join(filepath.Dir(real), "custom")
	release, err := AcquireStateMigration(t.Context(), custom)
	if err != nil || StateOwnershipHeld() || !StateMigrationAdmitted(custom) {
		t.Fatalf("a custom root needs no ownership session: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	// Not the installed program.
	_, err = AcquireStateMigration(t.Context(), real)
	requireStateRefusal(t, err, "receipt_other_executable")
	// Another program holds a shared session past the caller's deadline.
	r.installed.Store(true)
	other, err := AcquireOwnershipLock(t.Context(), r.account, false)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := AcquireStateMigration(ctx, real); !errors.Is(err, context.DeadlineExceeded) || StateOwnershipHeld() {
		t.Fatalf("upgrade beside another program: %v", err)
	}
}

// A caller with its own limit waits exactly that long for its shared session,
// be it more or less than the usual time.
func TestLimitOwnershipWaitReplacesTheUsualWait(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	other, err := AcquireOwnershipLock(t.Context(), r.account, true)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	restore := LimitOwnershipWait(time.Now().Add(20 * time.Millisecond))
	started := time.Now()
	_, err = GuardStateRoot(real)
	requireStateRefusal(t, err, "ownership_busy")
	if waited := time.Since(started); waited >= ownershipLockWait {
		t.Fatalf("waited %v", waited)
	}
	restore()

	restore = LimitOwnershipWait(time.Now().Add(time.Minute))
	timer := time.AfterFunc(ownershipLockWait+200*time.Millisecond, func() { _ = other.Release() })
	defer timer.Stop()
	if _, err := GuardStateRoot(real); err != nil {
		t.Fatalf("gave up before the limit: %v", err)
	}
	restore()
	if !stateOwnership.waitUntil.IsZero() {
		t.Fatal("the limit outlived its caller")
	}
}

// A lock file nobody holds but that cannot be opened is not another program at
// work: neither the shared nor the exclusive entry reports it as busy, and
// neither waits for a holder that does not exist.
func TestUnusableOwnershipLockIsNotBusy(t *testing.T) {
	r, real := ownershipFixture(t)
	r.installed.Store(true)
	dir := filepath.Join(r.account, "Library", "Application Support", "AgentDeck")
	if err := os.MkdirAll(dir, DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ownership.lock")
	if err := os.WriteFile(path, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := GuardStateRoot(real)
	requireStateRefusal(t, err, "ownership_lock_unavailable")
	var refused *ErrStateOwnershipRefused
	if !errors.As(err, &refused) || refused.Busy() || !refused.LockUnavailable() ||
		refused.Error() != "AgentDeck could not open its ownership lock file. Check access to the lock file." {
		t.Fatalf("refusal %#v reads %q", refused, err)
	}
	_, err = AcquireStateMigration(t.Context(), real)
	requireStateRefusal(t, err, "ownership_lock_unavailable")
	if waited := time.Since(started); waited >= ownershipLockWait {
		t.Fatalf("waited %v for a holder that does not exist", waited)
	}
	if StateOwnershipHeld() {
		t.Fatal("a refused entry kept a session")
	}
	// The cause is the file, not this program: once it is usable again the
	// installed program gets its session.
	if err := os.Chmod(path, FileMode); err != nil {
		t.Fatal(err)
	}
	if _, err := GuardStateRoot(real); err != nil {
		t.Fatal(err)
	}
}
