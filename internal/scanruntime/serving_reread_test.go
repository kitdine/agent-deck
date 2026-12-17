package scanruntime

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestServingSessionRereadAcrossBatches(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		external, cancel        bool
		samples, deletes, rowid int
	}{
		{name: "unchanged_batch_between_rewrites", samples: 1, deletes: 2, rowid: 130},
		{name: "external_document_write", external: true, samples: 2, deletes: 4, rowid: 128},
		{name: "cancel_between_batches", cancel: true, samples: 1, deletes: 2, rowid: 62},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			home := t.TempDir()
			now := time.Now()
			const total = 196
			for i := range total {
				name := fmt.Sprintf("reread-%03d", i)
				path := writeServingSource(t, home, name, now, 17)
				file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = fmt.Fprintf(file, "{\"type\":\"visible_user_prompt\",\"session_id\":%q,\"timestamp\":%q,\"payload\":{\"text\":%q}}\n",
					name, now.UTC().Format(time.RFC3339Nano), name)
				if closeErr := file.Close(); closeErr != nil || err != nil {
					t.Fatalf("write prompt: %v, close: %v", err, closeErr)
				}
			}
			sources, err := ingest.Discover(home)
			if err != nil {
				t.Fatal(err)
			}
			batches := servingSourceBatches(sources, now)
			if len(batches) != 4 {
				t.Fatalf("fixture batches = %d, want 4", len(batches))
			}
			root, index := seedServingRereadIndex(t, home, batches)
			if err := index.Close(); err != nil {
				t.Fatal(err)
			}

			r := newRound(home)
			r.serving = true
			r.cacheNow = func() time.Time { return now }
			var scanDB *sql.DB
			r.openSessions = func(ctx context.Context, root string) (*store.Store, error) {
				index, err := store.OpenSessions(ctx, root)
				if err == nil {
					scanDB = index.DB
				}
				return index, err
			}
			inUseAtCancel := -1
			r.beforeServingBatch = func(i int) {
				if tc.cancel && i == 1 {
					inUseAtCancel = scanDB.Stats().InUse
					cancel()
				}
				if tc.external && i == 2 {
					other, err := store.OpenSessions(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					defer other.Close()
					addStaleServingDocument(t, other.DB, batches[i][0].Path)
				}
			}
			records := traced(t, func() { r.execute(ctx, root, false) })
			if scanDB == nil || scanDB.Stats().InUse != 0 {
				t.Fatal("serving scan did not release all session connections")
			}
			if tc.cancel {
				if inUseAtCancel != 1 {
					t.Errorf("session connections held at cancellation = %d, want 1 live plan", inUseAtCancel)
				}
			} else {
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Session.State != "completed" || result.Usage.State != "completed" {
					t.Fatalf("serving scan: %+v, %v", result, err)
				}
				verifyServingRereadDocuments(t, root, home, batches, tc.external, total)
			}
			for stage, want := range map[string]int{
				"tx.session.reread_plan":         tc.samples,
				"tx.session.reread_path_delete":  tc.deletes,
				"tx.session.reread_rowid_delete": tc.rowid,
			} {
				if got := len(stageRecords(records, stage)); got != want {
					t.Errorf("%s = %d, want %d", stage, got, want)
				}
			}
			if !tc.external && !tc.cancel {
				logServingRereadTrace(t, records, len(batches))
			}
		})
	}
}

func seedServingRereadIndex(t *testing.T, home string, batches [][]ingest.Source) (string, *store.Store) {
	t.Helper()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	if _, err = session.Scan(t.Context(), index.DB, home); err != nil {
		t.Fatal(err)
	}
	tx, err := index.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, batch := range batches {
		if i == 1 {
			// Exercise the coverage-only fast path with a live plan.
			continue
		}
		for _, src := range batch {
			if _, err := tx.ExecContext(t.Context(), "UPDATE session_sources SET parser_version=0 WHERE source_path=?", src.Path); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return root, index
}

func addStaleServingDocument(t *testing.T, db *sql.DB, path string) {
	t.Helper()
	// A row added after sampling is absent from the old plan, even when the
	// source checkpoint and serving revision have not changed.
	result, err := db.ExecContext(t.Context(), `INSERT INTO session_documents (source_path,client,session_id,event_at,kind,text)
		SELECT source_path,client,session_id,event_at,kind,'stale external row' FROM session_documents WHERE source_path=?`, path)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("inserted %d stale documents, want 1: %v", n, err)
	}
}

func verifyServingRereadDocuments(t *testing.T, root, home string, batches [][]ingest.Source, external bool, total int) {
	t.Helper()
	_, reference := seedServingRereadIndex(t, home, batches)
	for i, batch := range batches {
		if external && i == 2 {
			addStaleServingDocument(t, reference.DB, batch[0].Path)
		}
		if _, err := session.ScanWithOptions(t.Context(), reference.DB, home, session.ScanOptions{
			PreparedSources: batch, Batch: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	candidate, err := store.OpenSessionsReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.Close()
	coverage, err := candidate.ReadSourceCoverage(t.Context())
	if err != nil || coverage.State != "complete" || coverage.Sources != total || coverage.Committed != total {
		t.Errorf("session coverage = %+v, want %d/%d complete: %v", coverage, total, total, err)
	}
	type document [6]string
	read := func(db *sql.DB) []document {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), `SELECT source_path, client, session_id, event_at, kind, text
			FROM session_documents ORDER BY 1, 2, 3, 4, 5, 6`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var documents []document
		for rows.Next() {
			var d document
			if err := rows.Scan(&d[0], &d[1], &d[2], &d[3], &d[4], &d[5]); err != nil {
				t.Fatal(err)
			}
			documents = append(documents, d)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return documents
	}
	if got, want := read(candidate.DB), read(reference.DB); len(want) != total || !slices.Equal(got, want) {
		t.Errorf("serving documents differ from independent batches (got %d, reference %d, fixture %d)", len(got), len(want), total)
	}
}

func logServingRereadTrace(t *testing.T, records []traceRecord, batches int) {
	t.Helper()
	for _, stage := range []string{string(perftrace.ScanSession), string(perftrace.ScanUsage), string(perftrace.ScanDerive),
		string(perftrace.IngestReduce), string(perftrace.IngestWrite),
		"tx.session.reread_plan", "tx.session.reread_path_delete", "tx.session.reread_rowid_delete"} {
		items := stageRecords(records, stage)
		switch stage {
		case string(perftrace.ScanSession), string(perftrace.ScanUsage), string(perftrace.ScanDerive):
			// Exclude the closing scan, reconciliation and final publication.
			items = items[:min(batches, len(items))]
		}
		var sum time.Duration
		for _, record := range items {
			sum += time.Duration(record.Dur)
		}
		t.Logf("%s: %d spans, %s accumulated", stage, len(items), sum)
	}
}
