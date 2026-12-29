package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestSaveSourceThreadIdentitiesCountsCommittedUpdates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rejected bool
		want     int
	}{
		{name: "commit", want: 2},
		{name: "commit rejected", rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			root := filepath.Join(t.TempDir(), "state")
			core, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = core.Close() })

			items := []SourceThreadIdentity{
				{Path: "fixtures/first.jsonl", Identity: "first", ThreadID: "019a1234-abcd-7000-8000-000000000001"},
				{Path: "fixtures/reject.jsonl", Identity: "second", ThreadID: "019a1234-abcd-7000-8000-000000000002"},
			}
			for _, item := range items {
				if _, err := core.DB.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,source_kind)
					VALUES(?,?,1,0,'','codex','transcript')`, item.Path, item.Identity); err != nil {
					t.Fatal(err)
				}
			}
			if tc.rejected {
				// Both updates can execute; the missing parent is checked at COMMIT.
				if _, err := core.DB.ExecContext(ctx, `
					CREATE TABLE identity_test_parent (id INTEGER PRIMARY KEY);
					CREATE TABLE identity_test_child (
						id INTEGER REFERENCES identity_test_parent(id) DEFERRABLE INITIALLY DEFERRED
					);
					CREATE TRIGGER identity_test_reject AFTER UPDATE OF thread_id ON usage_source_files
					WHEN NEW.path LIKE '%/reject.jsonl'
					BEGIN INSERT INTO identity_test_child VALUES (1); END;`); err != nil {
					t.Fatal(err)
				}
			}

			saved, saveErr := core.SaveSourceThreadIdentities(ctx, items, time.Now())

			// Check durability from another connection to the same on-disk database.
			reader, err := OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			durable := 0
			for _, item := range items {
				var thread sql.NullString
				if err := reader.DB.QueryRowContext(ctx, `SELECT thread_id FROM usage_source_files WHERE path=?`, item.Path).Scan(&thread); err != nil {
					t.Fatal(err)
				}
				if thread.Valid {
					durable++
				}
				var want sql.NullString
				if !tc.rejected {
					want = sql.NullString{String: item.ThreadID, Valid: true}
				}
				if thread != want {
					t.Errorf("%s thread_id = %+v, want %+v", item.Path, thread, want)
				}
			}
			t.Logf("saved=%d durable=%d/%d error=%v", saved, durable, len(items), saveErr)

			if tc.rejected {
				var sqliteErr *sqlite.Error
				if !errors.As(saveErr, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY {
					t.Errorf("commit error = %v, want SQLite foreign-key rejection", saveErr)
				}
			} else if saveErr != nil {
				t.Errorf("commit error = %v", saveErr)
			}
			if saved != tc.want {
				t.Errorf("saved = %d, want %d", saved, tc.want)
			}
		})
	}
}
