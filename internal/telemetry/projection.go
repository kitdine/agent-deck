package telemetry

import (
	"context"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// ProjectSessionIndex writes the OTel-owned conversations held in core into
// the session index, so the existing session list, show and popover session
// panel read them. Core stays the source of truth; the index projection is
// regenerated from it after any purge or rebuild.
func ProjectSessionIndex(ctx context.Context, core, index *store.Store) error {
	owned, err := core.TelemetrySessions(ctx)
	if err != nil {
		return err
	}
	return session.ProjectTelemetrySessions(ctx, index.DB, projected(owned))
}

// SettleAndProject runs one settle pass and refreshes the session-index
// projection whenever the core holds OTel-owned sessions or the index still
// holds projected sources, so a retraction made by a JSONL write, or a
// purged and rebuilt index, converges without its own trigger. The caller
// passes its open index connection. It reports whether counted usage changed.
//
// prepare, when set, is the usage layer's source identity preparation and
// runs first. A pass the store could not complete for lack of source
// identities still projects its retractions and returns
// store.ErrTelemetrySourceIdentityPending.
func SettleAndProject(ctx context.Context, core, index *store.Store, now time.Time, prepare func(context.Context) (bool, error)) (bool, error) {
	var prepareErr error
	var preparedChanged bool
	if prepare != nil {
		preparedChanged, prepareErr = prepare(ctx)
	}
	result, settleErr := core.SettleTelemetry(ctx, now, SettleAfter)
	if settleErr != nil && settleErr != store.ErrTelemetrySourceIdentityPending {
		// The store can return tentative counts before a rollback.
		return preparedChanged, errors.Join(prepareErr, settleErr)
	}
	return preparedChanged || result.Changed, errors.Join(prepareErr, settleErr, ProjectSettledSessions(ctx, core, index))
}

// ProjectSettledSessions refreshes the session index from committed ownership
// without preparing identities or settling new observations. A stale projection
// must be removed even when the core no longer has any owned conversations.
func ProjectSettledSessions(ctx context.Context, core, index *store.Store) error {
	owned, err := core.TelemetrySessions(ctx)
	if err != nil {
		return err
	}
	var present int
	if err := index.DB.QueryRowContext(ctx, `SELECT count(*) FROM session_sources WHERE substr(source_path,1,5)='otel:'`).Scan(&present); err != nil {
		return err
	}
	if len(owned) == 0 && present == 0 {
		return nil
	}
	return session.ProjectTelemetrySessions(ctx, index.DB, projected(owned))
}

func projected(owned []store.TelemetrySession) []session.TelemetrySession {
	out := make([]session.TelemetrySession, 0, len(owned))
	for _, item := range owned {
		out = append(out, session.TelemetrySession{Client: item.Client, SessionID: item.SessionID, Model: item.Model, FirstAt: item.FirstAt, LastAt: item.LastAt})
	}
	return out
}
