//go:build darwin || linux

package storetest

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestFaultVFSIsolation(t *testing.T) {
	for _, rule := range []Rule{
		{Kind: Main, Op: "xLock", Nth: 1, Code: sqlite3.SQLITE_IOERR_LOCK},
		{Kind: Main, Op: "xFileSize", Nth: 1, Code: sqlite3.SQLITE_IOERR_FSTAT},
		{Kind: Journal, Op: "xWrite", Nth: 2, Code: sqlite3.SQLITE_IOERR_WRITE},
	} {
		t.Run(string(rule.Kind)+"/"+rule.Op, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			name := "sqlite.db"
			v := RegisterFaultVFS(t, dir, name)
			dsn := v.DSN(url.Values{"mode": {"rwc"}})
			db, err := sql.Open("sqlite", dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			exec := func(stmt string) {
				t.Helper()
				if _, err := db.ExecContext(t.Context(), stmt); err != nil {
					t.Fatal(err)
				}
			}
			exec("CREATE TABLE ledger (amount INTEGER NOT NULL)")
			exec("INSERT INTO ledger VALUES (10)")
			// A reopened pager will need both the real file size and a lock.
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = sql.Open("sqlite", dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			v.Arm(rule)
			_, err = db.ExecContext(t.Context(), "INSERT INTO ledger VALUES (100)")
			var coded *sqlite.Error
			if !errors.As(err, &coded) || coded.Code() != int(rule.Code) {
				t.Fatalf("fault error = %v, want %d", err, rule.Code)
			}
			matches, injections := 0, 0
			for _, event := range v.Events() {
				if event.Kind == rule.Kind && event.Op == rule.Op {
					matches++
				}
				if event.Injected {
					injections++
					if matches != rule.Nth || event.Kind != rule.Kind || event.Op != rule.Op {
						t.Fatalf("wrong file or call injected: %+v at call %d", event, matches)
					}
				}
			}
			if injections != 1 {
				t.Fatalf("want one injection, got %d", injections)
			}
			bypass := url.URL{Scheme: "file", Path: filepath.Join(dir, name), RawQuery: "mode=ro"}
			reader, err := sql.Open("sqlite", bypass.String())
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			var sum int
			if err := reader.QueryRowContext(t.Context(), "SELECT sum(amount) FROM ledger").Scan(&sum); err != nil || sum != 10 {
				t.Fatalf("default VFS reader saw sum %d: %v", sum, err)
			}
			exec("INSERT INTO ledger VALUES (20)")
			if err := reader.QueryRowContext(t.Context(), "SELECT sum(amount) FROM ledger").Scan(&sum); err != nil || sum != 30 {
				t.Fatalf("one-shot recovery sum %d: %v", sum, err)
			}
			unrelated := url.URL{Scheme: "file", Path: filepath.Join(t.TempDir(), name), RawQuery: "mode=rwc&vfs=" + v.name}
			outside, err := sql.Open("sqlite", unrelated.String())
			if err != nil {
				t.Fatal(err)
			}
			defer outside.Close()
			err = outside.PingContext(t.Context())
			if !errors.As(err, &coded) || coded.Code() != sqlite3.SQLITE_CANTOPEN {
				t.Fatalf("named VFS accepted a different database: %v", err)
			}
		})
	}
}
