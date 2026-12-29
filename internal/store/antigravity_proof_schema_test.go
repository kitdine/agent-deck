package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAntigravityProofSchemaFresh(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if version, err := core.SchemaVersion(ctx); err != nil || version != CurrentSchemaVersion {
		t.Errorf("fresh core schema = %d, want %d: %v", version, CurrentSchemaVersion, err)
	}
	sessions, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	for table, db := range map[string]*Store{"usage_source_files": core, "session_sources": sessions} {
		if n := ownershipCount(t, db.DB, "SELECT count(*) FROM pragma_table_xinfo('"+table+"') WHERE name='antigravity_proof' AND type='BLOB' AND [notnull]=0 AND hidden=0 AND dflt_value IS NULL"); n != 1 {
			t.Errorf("%s: got %d nullable BLOB proof columns, want 1", table, n)
		}
	}
}

func TestAntigravityProofSchemaRejectsUnexpectedColumns(t *testing.T) {
	ctx := context.Background()
	type opener func(context.Context, string) (*Store, error)
	refuse := func(t *testing.T, root string, open opener) {
		t.Helper()
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		db, err := open(attempt, root)
		if db != nil {
			db.Close()
		}
		if db != nil || !errors.Is(err, ErrUnknownSchema) {
			t.Errorf("open returned store=%t, error=%v, want unknown_schema", db != nil, err)
		}
	}
	for _, value := range []string{"NULL", "X'0102'"} {
		t.Run("unversioned-"+value, func(t *testing.T) {
			root := t.TempDir()
			db := openCoreAtVersion(t, root, 40)
			ownershipExec(t, db.DB, "ALTER TABLE usage_source_files ADD COLUMN antigravity_proof BLOB")
			ownershipExec(t, db.DB, "INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,antigravity_proof) VALUES('p','i',1,1,'h',"+value+")")
			refuse(t, root, OpenReadOnly)
			refuse(t, root, Open)
			if ownershipCount(t, db.DB, "SELECT count(*) FROM usage_source_files, schema_metadata WHERE version=40 AND antigravity_proof IS "+value) != 1 {
				t.Fatal("unexpected column or version changed")
			}
		})
	}
	for _, tc := range []struct{ name, definition string }{
		{"missing", ""},
		{"type", "TEXT"},
		{"required", "BLOB NOT NULL"},
		{"default", "BLOB DEFAULT X'00'"},
		{"generated", "BLOB AS (X'00') VIRTUAL"},
	} {
		t.Run("core-"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			core := openCoreAtVersion(t, root, 41)
			ownershipExec(t, core.DB, "ALTER TABLE usage_source_files DROP COLUMN antigravity_proof")
			if tc.definition != "" {
				ownershipExec(t, core.DB, "ALTER TABLE usage_source_files ADD COLUMN antigravity_proof "+tc.definition)
			}
			refuse(t, root, OpenReadOnly)
			refuse(t, root, OpenExistingCurrent)
			refuse(t, root, OpenExisting)
			if ownershipCount(t, core.DB, "SELECT count(*) FROM schema_metadata WHERE version=41") != 1 {
				t.Fatal("version changed")
			}
		})
		if tc.definition == "" {
			continue
		}
		t.Run("session-"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			db, err := OpenSessions(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ownershipExec(t, db.DB, "ALTER TABLE session_sources DROP COLUMN antigravity_proof")
			ownershipExec(t, db.DB, "ALTER TABLE session_sources ADD COLUMN antigravity_proof "+tc.definition)
			refuse(t, root, OpenSessionsReadOnly)
			refuse(t, root, OpenSessions)
			if ownershipCount(t, db.DB, "SELECT count(*) FROM pragma_table_xinfo('session_sources') WHERE name='antigravity_proof'") != 1 {
				t.Fatal("bad column removed")
			}
		})
	}
}

func checkProofProjection(t *testing.T, db *Store, table string, legacy bool) {
	t.Helper()
	projection := db.AntigravityProofProjection()
	want := "antigravity_proof"
	if legacy {
		want = "NULL"
	}
	if projection != want {
		t.Fatalf("%s: projection %q, want %q", table, projection, want)
	}
	if ownershipCount(t, db.DB, "SELECT count(*) FROM "+table+" WHERE "+projection+" IS NULL") != 1 {
		t.Fatalf("%s: expected one preserved source with NULL proof", table)
	}
	if legacy && ownershipCount(t, db.DB, "SELECT count(*) FROM pragma_table_xinfo(?) WHERE name='antigravity_proof'", table) != 0 {
		t.Fatalf("read-only open altered %s", table)
	}
}

func TestAntigravityProofSchemaSessionUpgrade(t *testing.T) {
	ctx, root := context.Background(), oldSessionIndex(t)
	index, err := OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	checkProofProjection(t, index, "session_sources", true)
	epoch, err := index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}

	for _, open := range []func(context.Context, string) (*Store, error){OpenSessions, OpenSessions, OpenSessionsReadOnly} {
		index, err = open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		checkProofProjection(t, index, "session_sources", false)
		if got, err := index.SessionIndexEpoch(ctx); err != nil || got != epoch {
			t.Fatalf("session epoch=%d, want %d: %v", got, epoch, err)
		}
		if ownershipCount(t, index.DB, `SELECT count(*) FROM session_sources JOIN session_metadata USING(source_path)
			WHERE source_path='/p' AND identity='i' AND cursor=0 AND session_id='s'`) != 1 ||
			ownershipCount(t, index.DB, "SELECT schema_version FROM serving_generation") != ServingStorageVersion {
			t.Fatal("session checkpoint, metadata or serving schema is not the expected one")
		}
		if err := index.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAntigravityProofSchemaUpgradeRollsBackAndRetries(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	legacy := openCoreAtVersion(t, root, 40)
	// Synthetic rows check storage preservation only, not proof eligibility.
	ownershipExec(t, legacy.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,turn_id)
		VALUES('p','i',23,17,'hash','turn');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('k','claude','s','e','2026-01-01T00:00:00Z','model',37,'p',2)`)
	want, err := legacy.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want.SchemaVersion = 41
	reader, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	checkProofProjection(t, reader, "usage_source_files", true)
	if version, err := reader.SchemaVersion(ctx); err != nil || version != 40 {
		t.Fatalf("legacy schema=%d: %v", version, err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	// Abort the version update after the column has been added.
	raw := legacy.DB
	ownershipExec(t, raw, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF version ON schema_metadata
		WHEN NEW.version=41 BEGIN SELECT RAISE(ABORT,'interrupt 41'); END`)
	if got, err := Open(ctx, root); err == nil {
		got.Close()
		t.Fatal("upgrade ignored version update failure")
	} else if !strings.Contains(err.Error(), "interrupt 41") {
		t.Fatal(err)
	}
	if ownershipCount(t, raw, "SELECT count(*) FROM schema_metadata WHERE version=40") != 1 ||
		ownershipCount(t, raw, "SELECT count(*) FROM pragma_table_xinfo('usage_source_files') WHERE name='antigravity_proof'") != 0 {
		t.Fatal("partial migration persisted")
	}
	ownershipExec(t, raw, "DROP TRIGGER interrupt_upgrade")
	if err := migrate(ctx, raw, migrations[:AntigravityProofSchemaVersion]); err != nil {
		t.Fatal(err)
	}
	core, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	checkProofProjection(t, core, "usage_source_files", false)
	if version, err := core.SchemaVersion(ctx); err != nil || version != 41 {
		t.Fatalf("upgraded schema=%d: %v", version, err)
	}
	if got, err := core.DerivedSnapshotGeneration(ctx); err != nil || got != want {
		t.Fatalf("core generation=%+v, want %+v: %v", got, want, err)
	}
	if ownershipCount(t, core.DB, `SELECT count(*) FROM usage_source_files JOIN usage_events ON source_path=path
		WHERE path='p' AND cursor=17 AND prefix_hash='hash' AND turn_id='turn' AND event_key='k' AND input_tokens=37`) != 1 {
		t.Fatal("usage checkpoint or event changed")
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
}
