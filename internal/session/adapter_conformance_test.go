package session

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestSessionAdapterConformance(t *testing.T) {
	adaptertest.Run(t, ingest.DomainSession, openSessionConformance, adaptertest.Builtins()...)
	t.Run("CodexDoubleWriteCompression", func(t *testing.T) {
		adaptertest.RunCodexRepresentations(t, ingest.DomainSession, openSessionConformance)
	})
}

func openSessionConformance(t *testing.T, home, state string) adaptertest.Scanner {
	t.Helper()
	db, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	options := ScanOptions{Failures: ingest.NewFailureCache(nil)}
	return adaptertest.Scanner{
		SessionExists: func(ctx context.Context, client sourceid.Client, id string) (bool, error) {
			_, err := ShowMetadata(ctx, db.DB, string(client), id)
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return err == nil, err
		},
		Scan: func(ctx context.Context, rebuild bool) (adaptertest.Changes, error) {
			scan := ScanWithOptions
			if rebuild {
				scan = RebuildWithOptions
			}
			changes, err := scan(ctx, db.DB, home, options)
			return adaptertest.Changes{Imported: changes.Documents, Removed: changes.Removed}, err
		},
		Rows: func(ctx context.Context) ([]adaptertest.Row, error) {
			snapshot, err := ReadIndexSnapshot(ctx, db.DB, adaptertest.SearchTerm)
			if err != nil {
				return nil, err
			}
			sourceBySession := make(map[[2]string]string, len(snapshot.Sessions))
			for _, value := range snapshot.Sessions {
				sourceBySession[[2]string{value.Client, value.SessionID}] = value.SourcePath
			}
			rows := make([]adaptertest.Row, 0, len(snapshot.Documents))
			for _, d := range snapshot.Documents {
				rows = append(rows, adaptertest.Row{Client: d.Client, Session: d.SessionID, Text: d.Text,
					Source: sourceBySession[[2]string{d.Client, d.SessionID}]})
			}
			return rows, nil
		},
	}
}
