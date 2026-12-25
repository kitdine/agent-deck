package store

import (
	"context"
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
