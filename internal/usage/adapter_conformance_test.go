package usage

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUsageAdapterConformance(t *testing.T) {
	fixtures := append(adaptertest.Builtins(), adaptertest.PendingPublicFixtures()...)
	adaptertest.Run(t, ingest.DomainUsage, openUsageConformance, fixtures...)
	t.Run("CodexDoubleWriteCompression", func(t *testing.T) {
		adaptertest.RunCodexRepresentations(t, ingest.DomainUsage, openUsageConformance)
	})
	t.Run("CodexCorrectionConflict", func(t *testing.T) {
		adaptertest.RunCodexCorrectionConflict(t, openUsageConformance)
	})
}

func openUsageConformance(t *testing.T, home, state string) adaptertest.Scanner {
	t.Helper()
	db, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, home)
	s.Now = adaptertest.Clock
	s.MachineIdentity = func(context.Context) (string, error) { return "synthetic-conformance-machine", nil }
	return adaptertest.Scanner{
		Scan: func(ctx context.Context, rebuild bool) (adaptertest.Changes, error) {
			var changes map[string]int
			var err error
			if rebuild {
				var warnings []string
				changes, warnings, err = s.Rebuild(ctx)
				if err == nil && len(warnings) != 0 {
					err = fmt.Errorf("usage rebuild warnings: %v", warnings)
				}
			} else {
				changes, err = s.Scan(ctx)
			}
			return adaptertest.Changes{Imported: changes["imported"], Updated: changes["updated"],
				Replaced: changes["replaced"], Removed: changes["removed"]}, err
		},
		PendingUsage: func(ctx context.Context, client sourceid.Client, thread string) ([]store.PendingUsageEvidence, error) {
			tx, err := db.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				return nil, err
			}
			defer tx.Rollback()
			return store.FindPendingUsageEvidence(ctx, tx, store.UsageEvidenceScope{
				Client: client, Thread: thread, RangeEnd: math.MaxInt64,
			}, "")
		},
		Rows: func(ctx context.Context) ([]adaptertest.Row, error) {
			// The public usage aggregates cannot distinguish two different
			// event keys or detect a lost owner at the same total.
			rows, err := db.DB.QueryContext(ctx, `SELECT client,session_id,event_key,source_path,input_tokens,output_tokens FROM usage_events`)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var result []adaptertest.Row
			for rows.Next() {
				var row adaptertest.Row
				if err := rows.Scan(&row.Client, &row.Session, &row.Key, &row.Source, &row.Input, &row.Output); err != nil {
					return nil, err
				}
				result = append(result, row)
			}
			return result, rows.Err()
		},
	}
}
