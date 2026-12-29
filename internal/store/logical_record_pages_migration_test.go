package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// A schema-43 core with a covered slot upgrades to the layout of a fresh core.
// The registration, lineage, coverage and counted usage stay; the history
// state starts empty, and nothing claims a completed history range.
func TestLogicalRecordPagesMigration(t *testing.T) {
	ctx := t.Context()
	_, freshCore, _ := servingTestStores(t)
	fresh := layout(t, freshCore.DB)
	if version := ownershipCount(t, freshCore.DB, `SELECT version FROM schema_metadata`); version != CurrentSchemaVersion || LogicalRecordPagesSchemaVersion != 45 {
		t.Fatalf("fresh core schema %d", version)
	}

	root, core, _ := servingTestStores(t)
	newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
	ownershipExec(t, core.DB, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('opencode:k','opencode','a','e','2026-12-20T12:00:00Z','model',37,'opencode:db-session:lineage:a',-1)`)
	ownershipExec(t, core.DB, storetest.CoreSchema43)
	covered := wantCoverage(t, root, ContainerCovered, "", 1)
	registration := ownershipRows(t, core, `SELECT client,container_slot,version,lineage,availability,coverage_members,observed_at FROM logical_container_registrations`)

	// An interrupted upgrade commits the Claude request index and nothing of 45.
	ownershipExec(t, core.DB, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF version ON schema_metadata WHEN NEW.version=45 BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
	if err := MigrateState(ctx, root); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("migration error = %v", err)
	}
	if version := ownershipCount(t, core.DB, `SELECT version FROM schema_metadata`); version != 44 ||
		ownershipCount(t, core.DB, claudeRequestTables) != 2 ||
		ownershipCount(t, core.DB, `SELECT count(*) FROM sqlite_master WHERE name IN ('opencode_session_state','opencode_record_state')`) != 0 {
		t.Fatalf("an interrupted upgrade left schema %d with a part of 45", version)
	}
	ownershipExec(t, core.DB, `DROP TRIGGER interrupt_upgrade`)
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	upgraded := layout(t, core.DB)
	for object, want := range fresh {
		if upgraded[object] != want {
			t.Errorf("%s differs after an upgrade:\n%s\nwant\n%s", object, upgraded[object], want)
		}
	}
	if len(fresh) != len(upgraded) {
		t.Errorf("%d objects after an upgrade, want %d", len(upgraded), len(fresh))
	}
	if got := ownershipRows(t, core, `SELECT client,container_slot,version,lineage,availability,coverage_members,observed_at FROM logical_container_registrations`); strings.Join(got, "\n") != strings.Join(registration, "\n") {
		t.Fatalf("the upgrade changed the registration: %v, want %v", got, registration)
	}
	if ownershipCount(t, core.DB, `SELECT count(*) FROM logical_container_registrations WHERE history_sweep_id IS NULL AND history_source_object IS NULL AND history_observed_at IS NULL`) != 1 ||
		ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_session_state`)+ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_record_state`) != 0 ||
		ownershipCount(t, core.DB, `SELECT sum(input_tokens) FROM usage_events`) != 37 {
		t.Fatal("the upgrade invented history state or changed counted usage")
	}
	if again := wantCoverage(t, root, ContainerCovered, "", 1); again.Lineage != covered.Lineage || again.ObservedAt != covered.ObservedAt || again.Version != covered.Version {
		t.Fatalf("the upgrade changed the covered slot: %+v, want %+v", again, covered)
	}
	// Another run is a no-op.
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	if version := ownershipCount(t, core.DB, `SELECT version FROM schema_metadata`); version != CurrentSchemaVersion {
		t.Fatalf("schema %d after the upgrade", version)
	}
}

// A core that states schema 45 must have all of it.
func TestLogicalRecordPagesSchemaRequiresItsTables(t *testing.T) {
	for name, statement := range map[string]string{
		"schema 43 layout":   storetest.CoreSchema43 + `UPDATE schema_metadata SET version=45;`,
		"no session state":   `DROP TABLE opencode_session_state`,
		"no record state":    `DROP TABLE opencode_record_state`,
		"no sweep column":    `ALTER TABLE logical_container_registrations DROP COLUMN history_sweep_id`,
		"no object column":   `ALTER TABLE logical_container_registrations DROP COLUMN history_source_object`,
		"no observed column": `ALTER TABLE logical_container_registrations DROP COLUMN history_observed_at`,
	} {
		t.Run(name, func(t *testing.T) {
			root, core, _ := servingTestStores(t)
			ownershipExec(t, core.DB, statement)
			for _, open := range []func(context.Context, string) (*Store, error){Open, OpenReadOnly} {
				if db, err := open(t.Context(), root); !errors.Is(err, ErrUnknownSchema) {
					if db != nil {
						db.Close()
					}
					t.Fatalf("damaged schema 45: %v", err)
				}
			}
		})
	}
}

func ownershipRows(t *testing.T, s *Store, query string) []string {
	t.Helper()
	rows, err := s.DB.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		line := []string{}
		for _, value := range values {
			line = append(line, fmtValue(value))
		}
		out = append(out, strings.Join(line, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func fmtValue(value any) string {
	switch v := value.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(v)
	}
	return fmt.Sprint(value)
}
