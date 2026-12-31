package scanruntime

import (
	"context"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// openCodeReplaySetting holds the replay generation of the last rebuild. Every
// process reads the database under it, so that an interrupted rebuild goes on
// where it stopped and a finished one is not repeated.
const openCodeReplaySetting = "usage.opencode.replay"

// errSessionsNotRead keeps the session domain out of a round that must not
// open its database.
var errSessionsNotRead = errors.New("the session index is not read")

// unsettled is no fingerprint: the next scan reads the databases.
const unsettled = "\x00"

// HeldDatabases reads the clients' databases for a command that holds the
// maintenance barrier itself: a rebuild and the foreground watch. No worker can
// run beside them, so the rounds run here, with the units, inventories and
// retries of any other round but without the session database.
type HeldDatabases struct {
	stateRoot, home string
	databases       []*databaseSource

	// observed is the latest fingerprint of the databases and settled the one
	// that the last scan answered.
	observed, settled string
	// resumed is set once settled takes earlier processes into account.
	resumed bool
	// gone is set while a scan found none of the databases it had counted.
	gone bool
}

func NewHeldDatabases(stateRoot, home string) *HeldDatabases {
	return &HeldDatabases{stateRoot: stateRoot, home: home, databases: clientDatabases(stateRoot, home), settled: unsettled}
}

// HeldScan is what the command already opened. Sources are the file sources
// that it scanned: the databases complete one inventory together with them.
type HeldScan struct {
	Core     *store.Store
	Sources  []ingest.Source
	Failures *ingest.FailureCache
	Proofs   *store.AntigravityProofRound
}

// Observe fingerprints the databases without opening them. It is empty while
// there is none.
func (h *HeldDatabases) Observe() string {
	h.observed = ""
	if len(h.databases) != 0 {
		h.observed = ingest.OpenCodeFingerprint(h.home)
	}
	return h.observed
}

// Scan reads what changed in the observed databases. A session that waits for
// its retry is tried with the next change. Failures of a database are source
// failures, and what it had is kept.
func (h *HeldDatabases) Scan(ctx context.Context, scan HeldScan) (map[string]int, error) {
	if !h.resumed {
		if err := h.resume(ctx, scan.Core); err != nil {
			return nil, err
		}
	}
	if h.observed == h.settled {
		return nil, nil
	}
	if h.observed == "" {
		// A database that was counted and is gone is a failure once. One that
		// was never there is no source.
		registered, err := h.registered(ctx, scan.Core)
		if err != nil || !registered {
			h.settled = ""
			return nil, err
		}
	}
	h.gone = h.observed == ""
	changes, err := h.run(ctx, scan, nil)
	if h.settled = h.observed; err != nil && (!ingest.IsSourceReadError(err) || ingest.NeedsRetry(err)) {
		h.settled = unsettled
	}
	return changes, err
}

// resume takes over what an earlier process settled, unless a failure since
// then still has to be read again.
func (h *HeldDatabases) resume(ctx context.Context, core *store.Store) error {
	failures, err := core.LoadSourceFailures(ctx, store.DatabaseFailures)
	if err != nil {
		return err
	}
	settled, found, err := core.Setting(ctx, usage.OpenCodeWatchFingerprint)
	if err == nil && found && !failures.NeedsRetry() {
		h.settled = settled
	}
	h.resumed = err == nil
	return err
}

// Gone tells whether the last scan reported that a counted database is gone. The
// empty fingerprint then has to be kept, so that it is not reported again.
func (h *HeldDatabases) Gone() bool { return h.gone }

func (h *HeldDatabases) registered(ctx context.Context, core *store.Store) (bool, error) {
	for _, database := range h.databases {
		if registration, err := core.ReadContainerRegistration(ctx, database.container); err != nil || registration.Version != 0 {
			return err == nil, err
		}
	}
	return false, nil
}

// Rebuild reads every session of the databases again from its start, under a
// new replay generation. The counted usage stays, and changes only where the
// source has other values. Like a file that is gone, a missing database is
// left as it is.
func (h *HeldDatabases) Rebuild(ctx context.Context, scan HeldScan) (map[string]int, error) {
	if h.Observe() == "" {
		return nil, nil
	}
	if err := scan.Core.SetSetting(ctx, openCodeReplaySetting, newID()); err != nil {
		return nil, err
	}
	// Whether the watch checkpoint may move is for the rebuild to say.
	return h.run(ctx, scan, ingest.SourceFailure(ingest.Source{}, ingest.ErrSourceChanged))
}

// run repeats rounds as the worker does, until nothing is left that could be
// read now. The databases can grow all the time, so it ends with the second
// list that it completed: the first one can be of an earlier process.
func (h *HeldDatabases) run(ctx context.Context, scan HeldScan, withheld error) (map[string]int, error) {
	if scan.Failures == nil {
		var err error
		if scan.Failures, err = scan.Core.LoadSourceFailures(ctx, ingest.ConsumerUsage); err != nil {
			return nil, err
		}
	}
	changes, completed := map[string]int{}, 0
	for {
		r := newRound(h.home)
		r.coreOnly, r.withheld = true, withheld
		r.databases, r.requests = h.databases, localRequests{}
		r.usageFailures, r.sessionFailures, r.proofs = scan.Failures, ingest.NewFailureCache(nil), scan.Proofs
		// The command has no one to yield to.
		r.nextSourceCheck = time.Now().Add(24 * time.Hour)
		r.executeDiscovered(store.WithScanWrites(ctx), h.stateRoot, time.Now().UTC(), scan.Sources, scan.Core, nil, nil, errSessionsNotRead,
			&nativeCleanup{usageFailures: scan.Failures, sessionFailures: r.sessionFailures})
		if err := ctx.Err(); err != nil {
			if r.inventoryID != "" {
				pauseCancelledInventories(time.Now(), r.inventoryID, scan.Core)
			}
			return changes, err
		}
		if r.usageErr != nil {
			return changes, r.usageErr
		}
		for _, key := range []string{"imported", "updated", "removed", "replaced"} {
			changes[key] += r.result.Usage.Changes[key]
		}
		if r.duty.done != "" {
			completed++
		}
		if outcome := r.databaseOutcome; !outcome.More || !outcome.RetryAt.IsZero() || completed == 2 {
			return changes, r.databaseFailures
		}
	}
}
