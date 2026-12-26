package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// oldSessionIndex writes an index without the named columns.
func oldSessionIndex(t *testing.T, columns ...string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	index, err := OpenSessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	ownershipExec(t, index.DB, storetest.SessionStorage1+"ALTER TABLE session_sources DROP COLUMN antigravity_proof")
	for _, column := range columns {
		if _, err := index.DB.Exec(`ALTER TABLE session_metadata DROP COLUMN ` + column); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := index.DB.Exec(`INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES('/p','i',0,0,0,'',1,1,'');
INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES('/p','claude','s',1,'a','b')`); err != nil {
		t.Fatal(err)
	}
	return root
}

func sessionColumns(t *testing.T, root string, wantProof int) string {
	t.Helper()
	index, err := OpenSessionsReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if got := ownershipCount(t, index.DB, "SELECT count(*) FROM pragma_table_info('session_sources') WHERE name='antigravity_proof' AND type='BLOB' AND [notnull]=0"); got != wantProof {
		t.Fatalf("proof columns = %d, want %d", got, wantProof)
	}
	var out string
	if err := index.DB.QueryRow(`SELECT group_concat(name) FROM pragma_table_info('session_metadata')`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConcurrentOpenersAddTheSessionColumnsOnce(t *testing.T) {
	all := make([]string, 0, len(sessionMetadataColumns))
	for _, column := range sessionMetadataColumns {
		all = append(all, column.name)
	}
	for _, missing := range [][]string{all, all[2:]} { // the second is an interrupted upgrade
		for range 5 {
			root := oldSessionIndex(t, missing...)
			if columns := sessionColumns(t, root, 0); strings.Contains(columns, missing[0]) {
				t.Fatalf("a read-only open migrated: %s", columns)
			}
			start, failures := make(chan struct{}), make(chan error, 12)
			var wait sync.WaitGroup
			for range 12 {
				wait.Add(1)
				go func() {
					defer wait.Done()
					<-start
					index, err := OpenSessions(context.Background(), root)
					if err == nil {
						err = index.Close()
					}
					failures <- err
				}()
			}
			close(start)
			wait.Wait()
			close(failures)
			for err := range failures {
				if err != nil {
					t.Fatal(err)
				}
			}
			columns := sessionColumns(t, root, 1)
			for _, name := range all {
				if strings.Count(","+columns+",", ","+name+",") != 1 {
					t.Fatalf("%s in %s", name, columns)
				}
			}
		}
	}
}

// upgradeBetweenReads upgrades the database from another connection just
// before the layout of inventory_runs is read, after the version was.
type upgradeBetweenReads struct {
	*sql.DB
	sqliteRowQueryer
	upgrade func()
}

func (o *upgradeBetweenReads) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if o.upgrade != nil && len(args) > 0 && args[0] == "inventory_runs" {
		upgrade := o.upgrade
		o.upgrade = nil
		upgrade()
	}
	return o.sqliteRowQueryer.QueryRowContext(ctx, query, args...)
}

// An opener that upgrades the index while another one checks it changes the
// version and the layout together, and the check sees one state of both.
func TestSessionAdmissionReadsOneStateOfAConcurrentUpgrade(t *testing.T) {
	open := func(t *testing.T) (*sql.DB, string, func()) {
		root := oldSessionIndex(t)
		db, err := sql.Open("sqlite", sqliteFileURI(filepath.Join(root, "sessions.sqlite3"), "mode=ro&_pragma=busy_timeout(5000)"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db, root, func() {
			index, err := OpenSessions(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			if err := index.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("admission", func(t *testing.T) {
		db, root, upgrade := open(t)
		if err := admitSessionStorage(t.Context(), &upgradeBetweenReads{db, db, upgrade}, root); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the check itself", func(t *testing.T) {
		db, _, upgrade := open(t)
		var version int
		read := func(q sqliteRowQueryer) (err error) {
			version, err = servingStorageVersion(t.Context(), &upgradeBetweenReads{nil, q, upgrade})
			return err
		}
		if err := inReadSnapshot(t.Context(), db, read); err != nil || version != servingStorageV1 {
			t.Fatalf("version %d: %v", version, err)
		}
		// The snapshot is gone, so the upgrade shows.
		if err := inReadSnapshot(t.Context(), db, read); err != nil || version != ServingStorageVersion {
			t.Fatalf("version %d after the upgrade: %v", version, err)
		}
	})
	t.Run("damage is still refused", func(t *testing.T) {
		db, root, _ := open(t)
		index, err := sql.Open("sqlite", filepath.Join(root, "sessions.sqlite3"))
		if err != nil {
			t.Fatal(err)
		}
		defer index.Close()
		for statement, want := range map[string]error{
			`ALTER TABLE inventory_runs ADD COLUMN stray TEXT`: ErrUnknownSchema,
			`UPDATE serving_generation SET schema_version=99`:  ErrSchemaAhead,
		} {
			ownershipExec(t, index, statement)
			if err := admitSessionStorage(t.Context(), db, root); !errors.Is(err, want) {
				t.Fatalf("%s: %v, want %v", statement, err, want)
			}
			if err := admitSessionPeer(t.Context(), root); !errors.Is(err, ErrSessionStorageRefused) || !errors.Is(err, want) {
				t.Fatalf("%s: peer %v", statement, err)
			}
			if want == ErrUnknownSchema {
				ownershipExec(t, index, `ALTER TABLE inventory_runs DROP COLUMN stray`)
			} else {
				ownershipExec(t, index, `UPDATE serving_generation SET schema_version=1`)
			}
		}
	})
}

// Another program can commit its upgrade between any two reads of an opener.
// Whichever side of it the opener sees, it never mistakes the pair for damaged.
func TestVersionChecksDuringAnotherUpgrade(t *testing.T) {
	ctx := t.Context()
	root := oldSessionIndex(t)
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	reader, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for name, test := range map[string]struct {
		old     string
		upgrade func() error
		db      *Store
		check   func() error
	}{
		"opening the sessions": {storetest.SessionStorage1, func() error { return ensureSessionServingStorage(ctx, index.DB) }, index, func() error {
			db, err := openWritableSQL(sqliteFileURI(index.path, "mode=rw&"+writablePragmas), "session")
			if err != nil {
				return err
			}
			defer db.Close()
			return admitSessionStorage(ctx, db, root)
		}},
		"sessions beside the core": {storetest.SessionStorage1, func() error { return ensureSessionServingStorage(ctx, index.DB) }, index, func() error { return admitSessionPeer(ctx, root) }},
		"the core": {storetest.CoreSchema42, func() error { return migrate(ctx, core.DB, migrations) }, core, func() error {
			_, err := reader.StorageVersion(ctx)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			const upgrades = 30
			finished := make(chan error, 1)
			go func() {
				finished <- func() error {
					for range upgrades {
						// Each step is one commit: a reader never finds a layout
						// that no program would leave.
						tx, err := test.db.DB.BeginTx(ctx, nil)
						if err != nil {
							return err
						}
						if _, err = tx.ExecContext(ctx, test.old); err != nil {
							return errors.Join(err, tx.Rollback())
						}
						if err = errors.Join(tx.Commit(), test.upgrade()); err != nil {
							return err
						}
					}
					return nil
				}()
			}()
			var refused error
			for {
				if err := test.check(); refused == nil {
					refused = err
				}
				select {
				case err := <-finished:
					if refused != nil || err != nil {
						t.Fatalf("a check during another upgrade: %v; the upgrades: %v", refused, err)
					}
					return
				default:
				}
			}
		})
	}
}
