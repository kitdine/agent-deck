package platform

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrStateOwnershipRefused is deliberately path-free: diagnostics must not
// disclose the receipt's executable or the account's installation layout.
type ErrStateOwnershipRefused struct {
	Resource string `json:"resource"`
	Reason   string `json:"reason"`
	Revoked  bool   `json:"revoked,omitempty"`
}

// Busy reports that another AgentDeck program holds the ownership lock. It says
// nothing about whether this program is the installed one.
func (e *ErrStateOwnershipRefused) Busy() bool { return e.Reason == "ownership_busy" }

// LockUnavailable reports that the ownership lock file could not be opened or
// locked for a reason other than another holder, for example its permissions.
func (e *ErrStateOwnershipRefused) LockUnavailable() bool {
	return e.Reason == ownershipLockUnavailable
}

// ownershipLockUnavailable is the path-free reason for a lock that failed
// without a holder. Only *OwnershipLockError means another program holds it.
const ownershipLockUnavailable = "ownership_lock_unavailable"

// ownershipLockRefusal keeps lock contention apart from a lock that cannot be
// used at all, so neither is reported as the other.
func ownershipLockRefusal(err error) error {
	var held *OwnershipLockError
	if errors.As(err, &held) {
		return stateRefused("ownership_busy")
	}
	return stateRefused(ownershipLockUnavailable)
}

func (e *ErrStateOwnershipRefused) Error() string {
	if e.LockUnavailable() {
		return "AgentDeck could not open its ownership lock file. Check access to the lock file."
	}
	if e.Busy() {
		if e.Resource == "client_config" {
			return clientConfigBusyMessage
		}
		return "Another AgentDeck program is upgrading or using AgentDeck data. Try again shortly."
	}
	if e.Resource == "client_config" {
		return clientConfigRefusedMessage
	}
	return "This AgentDeck is not the installed program and cannot use the real state directory."
}

func stateRefused(reason string) error {
	return &ErrStateOwnershipRefused{Resource: "state_root", Reason: reason}
}

type formulaRenewer interface {
	CanRenewFormula() (bool, error)
	RenewFormula(context.Context) (bool, error)
}

// ResolveInstallationForState is shared by default selection and the guard's
// protected-root branch. It never reads state contents. Explicit isolated roots
// bypass this function so they cannot claim an installation as a side effect.
func ResolveInstallationForState() (InstallationIdentity, error) {
	identity := CurrentInstallation()
	if identity.Installed {
		return identity, nil
	}
	installationResolver.RLock()
	renewer, ok := installationResolver.value.(formulaRenewer)
	installationResolver.RUnlock()
	if !ok {
		return identity, nil
	}
	eligible, err := renewer.CanRenewFormula()
	if err != nil || !eligible {
		return identity, nil
	}
	if _, err := renewer.RenewFormula(context.Background()); err != nil {
		reason := "receipt_invalid"
		var busy *OwnershipLockError
		if errors.As(err, &busy) {
			reason = "ownership_busy"
		}
		return InstallationIdentity{}, stateRefused(reason)
	}
	identity = CurrentInstallation()
	if !identity.Installed {
		return identity, stateRefused(identity.Reason)
	}
	return identity, nil
}

// The process session covers nested package calls and handles retained between
// rounds. No package may release it when only its own handle has closed. The CLI
// retains it through kernel process teardown; explicit release is for consumers
// that have first closed every handle in the process session.
var stateOwnership struct {
	sync.Mutex
	lock *OwnershipLock
	// waitUntil, when set, replaces the usual wait for a shared session.
	waitUntil time.Time
}

// LimitOwnershipWait lets this process wait until deadline for its shared
// session, instead of the usual few seconds. restore ends that.
func LimitOwnershipWait(deadline time.Time) (restore func()) {
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	previous := stateOwnership.waitUntil
	stateOwnership.waitUntil = deadline
	return func() {
		stateOwnership.Lock()
		defer stateOwnership.Unlock()
		stateOwnership.waitUntil = previous
	}
}

// GuardStateRoot returns the physical path that every subsequent operation
// must use. Protected contents are resolved only after a shared session exists
// and the receipt has been checked inside that session.
func GuardStateRoot(root string) (string, error) {
	physical, err := guardStateRoot(root)
	if err == nil {
		bindSourceDevice(physical, false)
	}
	return physical, err
}

func guardStateRoot(root string) (string, error) {
	protected, err := ProtectedStatePaths()
	if err != nil {
		return "", stateRefused("real_root_unresolved")
	}
	physical, err := statePaths.walk(root, protected, nil)
	if err == nil {
		return physical, nil
	}
	if !errors.Is(err, ErrProtectedStatePath) {
		return "", stateRefused("state_path_unresolved")
	}
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	if stateOwnership.lock == nil {
		identity, err := ResolveInstallationForState()
		if err != nil {
			return "", err
		}
		if !identity.Installed {
			return "", stateRefused(identity.Reason)
		}
		account, err := AccountHome()
		if err != nil {
			return "", stateRefused("real_root_unresolved")
		}
		wait := ownershipLockWait
		if !stateOwnership.waitUntil.IsZero() {
			wait = time.Until(stateOwnership.waitUntil)
		}
		lock, err := acquireOwnershipLock(context.Background(), account, false, wait)
		if err != nil {
			return "", ownershipLockRefusal(err)
		}
		if identity = CurrentInstallation(); !identity.Installed {
			_ = lock.Release()
			return "", stateRefused(identity.Reason)
		}
		stateOwnership.lock = lock
	} else if identity := CurrentInstallation(); !identity.Installed {
		return "", stateRefused(identity.Reason)
	}
	physical, err = statePaths.walk(root, nil, nil)
	if err != nil {
		return "", stateRefused("state_path_unresolved")
	}
	return physical, nil
}

// RevalidateOwnership runs before a long-lived consumer begins its next round.
// On failure the caller tears down its handles before releasing the session.
func RevalidateOwnership(root string) error {
	_, err := GuardStateRoot(root)
	var refused *ErrStateOwnershipRefused
	if errors.As(err, &refused) {
		return &ErrStateOwnershipRefused{Resource: refused.Resource, Reason: refused.Reason, Revoked: true}
	}
	return err
}

// StateOwnershipHeld reports whether this process already has a session. Only
// the caller that opened a session may end it to ask for a migration.
func StateOwnershipHeld() bool {
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	return stateOwnership.lock != nil
}

func protectedStateRoot(root string) (bool, error) {
	protected, err := ProtectedStatePaths()
	if err != nil {
		return false, stateRefused("real_root_unresolved")
	}
	_, err = statePaths.walk(root, protected, nil)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, ErrProtectedStatePath) {
		return true, nil
	}
	return false, stateRefused("state_path_unresolved")
}

// StateMigrationAdmitted reports whether this process may upgrade the databases
// below root. A protected root needs the exclusive session: a program of the
// previous version keeps its shared one while it can still write.
func StateMigrationAdmitted(root string) bool {
	protected, err := protectedStateRoot(root)
	if err != nil {
		return false
	}
	if !protected {
		return true
	}
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	return stateOwnership.lock != nil && stateOwnership.lock.exclusive
}

// AcquireStateMigration makes this process's session exclusive until release.
// Guards inside it reuse the session. It never waits for a session of its own
// process and never upgrades one: that is reported as busy. An unprotected
// root needs no session.
func AcquireStateMigration(ctx context.Context, root string) (release func() error, err error) {
	protected, err := protectedStateRoot(root)
	if err != nil {
		return nil, err
	}
	if !protected {
		return func() error { return nil }, nil
	}
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	if stateOwnership.lock != nil {
		return nil, stateRefused("ownership_busy")
	}
	identity, err := ResolveInstallationForState()
	if err != nil {
		return nil, err
	}
	if !identity.Installed {
		return nil, stateRefused(identity.Reason)
	}
	account, err := AccountHome()
	if err != nil {
		return nil, stateRefused("real_root_unresolved")
	}
	lock, err := AcquireOwnershipLock(ctx, account, true)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ownershipLockRefusal(err)
	}
	if identity = CurrentInstallation(); !identity.Installed {
		_ = lock.Release()
		return nil, stateRefused(identity.Reason)
	}
	stateOwnership.lock = lock
	return ReleaseStateOwnership, nil
}

// ReleaseStateOwnership ends a process session after ALL consumers, including
// background goroutines, database pools and state locks, have stopped.
func ReleaseStateOwnership() error {
	stateOwnership.Lock()
	defer stateOwnership.Unlock()
	err := stateOwnership.lock.Release()
	stateOwnership.lock = nil
	return err
}
