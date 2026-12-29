package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const claudeRequestTables = `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('usage_claude_requests','usage_claude_request_sources')`

// seedBeforeClaudeRequestIndex is a root as schema 43 left it, with one
// counted Claude message whose request was never recorded.
func seedBeforeClaudeRequestIndex(t *testing.T) (string, *Store) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	core := openCoreAtVersion(t, root, ClaudeRequestIndexSchemaVersion-1)
	ownershipExec(t, core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,parser_version,client,source_kind) VALUES('/a','i',10,10,'',16,'claude','transcript');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('claude:s:m','claude','s','m','2026-12-20T12:00:00Z','model',37,'/a',2)`)
	return root, core
}

func TestClaudeRequestIndexMigrationStartsEmptyAndKeepsUsage(t *testing.T) {
	root, old := seedBeforeClaudeRequestIndex(t)
	usage := `SELECT sum(input_tokens) FROM usage_events`
	revision := `SELECT revision FROM serving_generation`
	beforeRevision := ownershipCount(t, old.DB, revision)

	reader, err := OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if ownershipCount(t, reader.DB, usage) != 37 || ownershipCount(t, reader.DB, claudeRequestTables) != 0 {
		t.Fatal("a read-only open changed or lost the older state")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // A second open finds nothing left to do.
		core, err := Open(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if version, err := core.SchemaVersion(t.Context()); err != nil || version != CurrentSchemaVersion || ClaudeRequestIndexSchemaVersion != 44 {
			t.Fatalf("upgraded schema %d: %v", version, err)
		}
		for query, want := range map[string]int{
			usage: 37, claudeRequestTables: 2, revision: beforeRevision,
			`SELECT count(*) FROM pragma_table_xinfo('usage_claude_requests') WHERE name='corrections_json' AND type='TEXT' AND "notnull"=1 AND dflt_value=quote('[]')`: 1,
			`SELECT count(*) FROM usage_claude_requests`:                                                   0,
			`SELECT count(*) FROM usage_claude_request_sources`:                                            0,
			`SELECT count(*) FROM usage_source_files WHERE parser_version=16`:                              1,
			`SELECT count(*) FROM usage_replay_pending`:                                                    0,
			`SELECT count(*) FROM sqlite_master WHERE tbl_name='usage_claude_requests' AND type='trigger'`: 0,
		} {
			if got := ownershipCount(t, core.DB, query); got != want {
				t.Errorf("%s = %d, want %d", query, got, want)
			}
		}
		_, freshCore, _ := servingTestStores(t)
		fresh, upgraded := layout(t, freshCore.DB), layout(t, core.DB)
		compared := 0
		for object, sql := range fresh {
			if strings.HasSuffix(object, "usage_claude_requests") || strings.HasSuffix(object, "usage_claude_request_sources") {
				compared++
				if sql == "" || upgraded[object] != sql {
					t.Errorf("%s differs after an upgrade: %q, want %q", object, upgraded[object], sql)
				}
			}
		}
		if compared < 2 {
			t.Errorf("compared %d of the new tables", compared)
		}
		if err := core.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Both tables, and the version, appear together or not at all.
func TestClaudeRequestIndexMigrationRollsBackAndRetries(t *testing.T) {
	root, old := seedBeforeClaudeRequestIndex(t)
	ownershipExec(t, old.DB, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF version ON schema_metadata WHEN NEW.version=44 BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
	before := databaseState(t, old.DB)
	if core, err := Open(t.Context(), root); err == nil || !strings.Contains(err.Error(), "interrupted") {
		if core != nil {
			core.Close()
		}
		t.Fatalf("interrupted upgrade: %v", err)
	}
	if after := databaseState(t, old.DB); after != before || ownershipCount(t, old.DB, claudeRequestTables) != 0 {
		t.Fatal("an interrupted upgrade left changes behind")
	}
	ownershipExec(t, old.DB, `DROP TRIGGER interrupt_upgrade`)
	core, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if ownershipCount(t, core.DB, claudeRequestTables) != 2 || ownershipCount(t, core.DB, `SELECT version FROM schema_metadata`) != CurrentSchemaVersion {
		t.Fatal("the retry did not finish the upgrade")
	}
}

func TestClaudeRequestIndexSchemaRefusesDamagedAndNewerState(t *testing.T) {
	for name, tc := range map[string]struct {
		statement string
		want      error
	}{
		"no requests":     {`DROP TABLE usage_claude_requests`, ErrUnknownSchema},
		"no corrections":  {`ALTER TABLE usage_claude_requests DROP COLUMN corrections_json`, ErrUnknownSchema},
		"no sources":      {`DROP TABLE usage_claude_request_sources`, ErrUnknownSchema},
		"newer than this": {`UPDATE schema_metadata SET version=version+1`, ErrSchemaAhead},
	} {
		t.Run(name, func(t *testing.T) {
			root, core, _ := servingTestStores(t)
			ownershipExec(t, core.DB, tc.statement)
			before := databaseState(t, core.DB)
			for _, open := range []func(context.Context, string) (*Store, error){Open, OpenReadOnly, OpenExisting} {
				db, err := open(t.Context(), root)
				if db != nil {
					db.Close()
				}
				if !errors.Is(err, tc.want) {
					t.Fatalf("open: %v, want %v", err, tc.want)
				}
			}
			if after := databaseState(t, core.DB); after != before {
				t.Fatal("a refused open changed the state")
			}
		})
	}
	// A build that only knows schema 43 refuses this one the same way.
	root, _, _ := servingTestStores(t)
	var ahead *SchemaAhead
	if err := probeCoreSchema(t.Context(), root, 43, false); !errors.As(err, &ahead) || ahead.Stored != CurrentSchemaVersion || ahead.Supported != 43 {
		t.Fatalf("older build: %v", err)
	}
}
