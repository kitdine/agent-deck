package usage

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestPrepareSourceIdentitiesReportsCommittedBatches(t *testing.T) {
	for _, tc := range []struct {
		name          string
		sources       int
		rejected      bool
		wantCommitted int
	}{
		{name: "commit", sources: 1, wantCommitted: 1},
		{name: "first batch rejected", sources: 2, rejected: true},
		{name: "second batch rejected", sources: sourceIdentityBatch + 2, rejected: true, wantCommitted: sourceIdentityBatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			base := t.TempDir()
			root := filepath.Join(base, "state")
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = core.Close() })
			service := New(core, filepath.Join(base, "home"))

			var paths []string
			for i := 0; i < tc.sources; i++ {
				name := fmt.Sprintf("copy-%06d.jsonl", i)
				if tc.rejected && i == tc.sources-1 {
					name = "reject.jsonl"
				}
				path := filepath.Join(service.Home, ".codex", "sessions", name)
				oldIdentitySource(t, service, path, childThread)
				paths = append(paths, path)
			}
			if tc.rejected {
				// reject.jsonl sorts last so only its batch fails at COMMIT.
				identityExec(t, service, `
					CREATE TABLE identity_test_parent (id INTEGER PRIMARY KEY);
					CREATE TABLE identity_test_child (
						id INTEGER REFERENCES identity_test_parent(id) DEFERRABLE INITIALLY DEFERRED
					);
					CREATE TRIGGER identity_test_reject AFTER UPDATE OF thread_id ON usage_source_files
					WHEN NEW.path LIKE '%/reject.jsonl'
					BEGIN INSERT INTO identity_test_child VALUES (1); END;`)
			}

			changed, prepareErr := service.PrepareSourceIdentities(ctx)

			reader, err := store.OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			durable := 0
			for i, path := range paths {
				var thread sql.NullString
				if err := reader.DB.QueryRowContext(ctx, `SELECT thread_id FROM usage_source_files WHERE path=?`, path).Scan(&thread); err != nil {
					t.Fatal(err)
				}
				if thread.Valid {
					durable++
				}
				var want sql.NullString
				if i < tc.wantCommitted {
					want = sql.NullString{String: childThread, Valid: true}
				}
				if thread != want {
					t.Errorf("%s thread_id = %+v, want %+v", filepath.Base(path), thread, want)
				}
			}
			t.Logf("changed=%t durable=%d/%d error=%v", changed, durable, len(paths), prepareErr)

			if tc.rejected {
				var sqliteErr *sqlite.Error
				if !errors.As(prepareErr, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY {
					t.Errorf("prepare error = %v, want SQLite foreign-key rejection", prepareErr)
				}
			} else if prepareErr != nil {
				t.Errorf("prepare error = %v", prepareErr)
			}
			if want := tc.wantCommitted > 0; changed != want {
				t.Errorf("changed = %t, want %t", changed, want)
			}
		})
	}
}
