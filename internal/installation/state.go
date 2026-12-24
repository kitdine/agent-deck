package installation

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// StateRoot selects the installed or isolated default and guards every result.
// HOME selects the default only; it never supplies the ownership account.
func StateRoot(override string) (string, error) {
	if override != "" {
		return platform.GuardStateRoot(override)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return StateRootWithHome(override, home)
}

// StateRootWithHome preserves callers' existing HOME lookup seams. The account
// and receipt still come exclusively from the injected installation resolver.
func StateRootWithHome(override, home string) (string, error) {
	if override != "" {
		return platform.GuardStateRoot(override)
	}
	identity, err := platform.ResolveInstallationForState()
	if err != nil {
		return "", err
	}
	name := ".agentdeck-dev"
	if identity.Installed {
		name = ".agentdeck"
	}
	// HOME may itself contain link/..; joining lexically before the guard
	// would change its physical meaning just like cleaning an explicit root.
	root := name
	if home != "" {
		root = home + string(os.PathSeparator) + name
	}
	return platform.GuardStateRoot(root)
}

// ErrStateMoved reports that the installation or the state root changed while
// a migration waited for the exclusive ownership session.
var ErrStateMoved = errors.New("the state root changed during the upgrade")

// EnsureStateMigrated upgrades the databases of root when an older version is
// stored. It runs before the caller opens any handle: a shared ownership
// session that this call started is ended before the exclusive one is
// requested, and a session the process already had makes it fail as busy. When
// nothing is pending the shared session stays for the caller.
func EnsureStateMigrated(ctx context.Context, root string) error {
	held := platform.StateOwnershipHeld()
	physical, err := platform.GuardStateRoot(root)
	if err != nil {
		return err
	}
	return FinishStateMigration(ctx, physical, held)
}

// FinishStateMigration is EnsureStateMigrated for a caller that already passed
// the guard. held tells whether the ownership session predates that guard.
func FinishStateMigration(ctx context.Context, root string, held bool) error {
	return FinishStateMigrationBefore(ctx, root, held, time.Time{})
}

// FinishStateMigrationBefore is FinishStateMigration for a caller whose own
// caller gives it little time. Unless deadline is zero, it limits the wait for
// the ownership session, the scan lock and the state lock. An upgrade that has
// them runs to its end.
func FinishStateMigrationBefore(ctx context.Context, root string, held bool, deadline time.Time) error {
	pending, err := store.StateMigrationPending(ctx, root)
	if err != nil || !pending {
		return err
	}
	// Idle readers of this process are consumers of its session, too.
	if err := store.CloseReadPools(); err != nil {
		return err
	}
	if platform.StateMigrationAdmitted(root) {
		return store.MigrateStateBefore(ctx, root, deadline)
	}
	if held {
		return store.ErrMigrationRequired
	}
	if err := platform.ReleaseStateOwnership(); err != nil {
		return err
	}
	return migrateState(ctx, root, deadline)
}

// MigrateState upgrades both databases of root. For a protected root it takes
// the exclusive ownership session, which proves that every program holding the
// previous version's shared session has ended, and then resolves the root
// again. The order is ownership, scan lock, state lock.
func MigrateState(ctx context.Context, root string) error {
	return migrateState(ctx, root, time.Time{})
}

func migrateState(ctx context.Context, root string, deadline time.Time) (err error) {
	lockCtx := ctx
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		lockCtx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	release, err := platform.AcquireStateMigration(lockCtx, root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	physical, err := platform.GuardStateRoot(root)
	if err != nil {
		return err
	}
	if physical != root {
		return ErrStateMoved
	}
	return store.MigrateStateBefore(ctx, physical, deadline)
}
