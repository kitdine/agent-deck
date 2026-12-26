package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUsageAdapterConformance(t *testing.T) {
	fixtures := append(adaptertest.Builtins(), adaptertest.UsageOnlyFixtures()...)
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
	database := conformanceDatabase(t, db, home)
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
			logical, databaseErr := database(ctx, rebuild)
			return adaptertest.Changes{Imported: changes["imported"] + logical.New, Updated: changes["updated"] + logical.Corrected,
				Replaced: changes["replaced"] + logical.Corrected, Removed: changes["removed"]}, errors.Join(err, databaseErr)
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

// conformanceDatabase scans the suite's synthetic databases through the usage
// write entry, and orders their revisions as an adapter does. The two files
// are copies of one database in one slot: the active one is read when it
// exists.
func conformanceDatabase(t *testing.T, core *store.Store, home string) func(context.Context, bool) (LogicalWriteResult, error) {
	f := &logicalFixture{t: t, core: core, registry: logicalRegistry(), database: &logicalDatabase{lineage: "fixture-lineage"}}
	f.newer = func(revision, counted string) bool {
		var next, prior int
		_, nextErr := fmt.Sscanf(revision, "%d:", &next)
		_, priorErr := fmt.Sscanf(counted, "%d:", &prior)
		return nextErr == nil && priorErr == nil && next > prior
	}
	f.usage = NewLogicalUsage(core, f.registry)
	return func(ctx context.Context, rebuild bool) (LogicalWriteResult, error) {
		registration, err := core.ReadContainerRegistration(ctx, logicalContainer)
		if err != nil {
			return LogicalWriteResult{}, err
		}
		lose := func(kind store.ContainerFailureKind) error {
			f.rounds++
			id := fmt.Sprintf("lost-%d", f.rounds)
			if err := core.AcceptInventory(ctx, id, int64(f.count(`SELECT epoch FROM derived_snapshot_generation`)), nil, adaptertest.Clock()); err != nil {
				return err
			}
			if err := core.InvalidateContainer(ctx, id, store.ContainerFailure{Container: logicalContainer, RegistrationVersion: registration.Version, Kind: kind}); err != nil {
				return err
			}
			return core.FinishInventory(ctx, id, "partial")
		}
		path := filepath.Join(home, "synthetic-active.db")
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			path = filepath.Join(home, "synthetic-archive.db")
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if registration.Version == 0 {
				return LogicalWriteResult{}, nil
			}
			return LogicalWriteResult{}, lose(store.ContainerMissing)
		}
		sessions, err := readConformanceDatabase(ctx, path)
		if err != nil {
			return LogicalWriteResult{}, errors.Join(&ingest.SourceReadError{Client: string(sourceid.OpenCode), Path: path,
				Reason: ingest.ReasonSourceFormatUnrecognized, Remembered: true, Err: err}, lose(store.ContainerUnreadable))
		}
		f.database.sessions = sessions
		result, _, held, err := f.scanWith(rebuild)
		if err == nil && held {
			err = errors.New("a record with a native identity was held")
		}
		return result, err
	}
}

func readConformanceDatabase(ctx context.Context, path string) (map[string][]LogicalRecord, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id,session,revision,input,output FROM fixture_records ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[string][]LogicalRecord{}
	for rows.Next() {
		var id, revision int
		var session string
		var input, output int64
		if err := rows.Scan(&id, &session, &revision, &input, &output); err != nil {
			return nil, err
		}
		record := nativeRecord(fmt.Sprintf("fixture-lineage:%d", id), input)
		record.Revision = fmt.Sprintf("%d:%d:%d", revision, input, output)
		record.Tokens["output_tokens"] = output
		sessions[session] = append(sessions[session], record)
	}
	return sessions, rows.Err()
}
