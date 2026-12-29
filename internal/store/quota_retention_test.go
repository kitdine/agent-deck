package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store/storetest"
)

func TestQuotaRetentionMigration(t *testing.T) {
	for name, version := range map[string]int{"source identity": SourceRowIdentitySchemaVersion, "logical pages": LogicalRecordPagesSchemaVersion} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			old := openCoreAtVersion(t, root, version)
			ownershipExec(t, old.DB, `INSERT INTO quota_envelopes_v2(client) VALUES('claude');
 INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,account_evidence)
 VALUES('claude','','five_hour','claude_status_line','2034-01-01T00:00:00Z',0,300,'','',0,'','',1)`)
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			core, err := Open(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			if n := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_windows_v2 JOIN quota_envelopes_v2 USING(client)
 WHERE client='claude' AND account_evidence=1 AND used_percent=0 AND presentation_evidence IS NULL AND expected_update_at IS NULL AND effective_interval_seconds IS NULL AND rejected_through_seq=0`); n != 1 {
				t.Fatalf("legacy evidence inferred or lost: %d", n)
			}

		})
	}
}

func TestQuotaRetentionMigrationAdmissionAndRollback(t *testing.T) {
	ctx := t.Context()
	root, core, sessions := servingTestStores(t)
	ownershipExec(t, core.DB, storetest.CoreSchema45)
	if pending, err := StateMigrationPending(ctx, root); err != nil || !pending {
		t.Fatalf("schema 45 pending=%t: %v", pending, err)
	}
	before, index := databaseState(t, core.DB), databaseState(t, sessions.DB)
	reader, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if version, err := reader.SchemaVersion(ctx); err != nil || version != 45 {
		t.Fatalf("read-only schema %d: %v", version, err)
	}
	reader.Close()
	if existing, err := OpenExisting(ctx, root); !errors.Is(err, ErrMigrationRequired) || !errors.Is(err, ErrStateBusy) {
		if existing != nil {
			existing.Close()
		}
		t.Fatalf("background open: %v", err)
	}
	if databaseState(t, core.DB) != before || databaseState(t, sessions.DB) != index {
		t.Fatal("read or background open changed the pair")
	}
	ownershipExec(t, core.DB, `CREATE TRIGGER interrupt_retention BEFORE UPDATE OF version ON schema_metadata WHEN NEW.version=46 BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
	interrupted := databaseState(t, core.DB)
	if err := MigrateState(ctx, root); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("migration error = %v", err)
	}
	if databaseState(t, core.DB) != interrupted || databaseState(t, sessions.DB) != index {
		t.Fatal("interrupted migration left changes behind")
	}
	ownershipExec(t, core.DB, `DROP TRIGGER interrupt_retention`)
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	generation, err := VerifyServingGeneration(ctx, root)
	if err != nil || QuotaRetentionSchemaVersion != 46 || generation.CoreSchema != 46 || generation.SessionSchema != 2 || databaseState(t, sessions.DB) != index {
		t.Fatalf("quota migration changed the index or left a bad pair: %+v, %v", generation, err)
	}
	if pending, err := StateMigrationPending(ctx, root); err != nil || pending {
		t.Fatalf("schema 46 pending=%t: %v", pending, err)
	}
}

func TestQuotaRetentionSchemaRefusesIncompleteLayout(t *testing.T) {
	for name, statement := range map[string]string{
		"predecessor":           storetest.CoreSchema45 + `UPDATE schema_metadata SET version=46`,
		"no display":            `DROP TABLE quota_display_state`,
		"no rejected caches":    `ALTER TABLE quota_display_state DROP COLUMN rejected_caches`,
		"no rejection sequence": `ALTER TABLE quota_envelopes_v2 DROP COLUMN rejected_through_seq`,
		"no evidence":           `ALTER TABLE quota_windows_v2 DROP COLUMN presentation_evidence`,
		"no interval":           `ALTER TABLE quota_windows_v2 DROP COLUMN effective_interval_seconds`,
		"no expected time":      `ALTER TABLE quota_windows_v2 RENAME COLUMN expected_update_at TO missing_time`,
	} {
		t.Run(name, func(t *testing.T) {
			root, core, _ := servingTestStores(t)
			ownershipExec(t, core.DB, statement)
			before := databaseState(t, core.DB)
			for _, open := range []func(context.Context, string) (*Store, error){Open, OpenReadOnly, OpenExisting} {
				db, err := open(t.Context(), root)
				if db != nil {
					db.Close()
				}
				if !errors.Is(err, ErrUnknownSchema) {
					t.Fatalf("damaged schema 46: %v", err)
				}
			}
			if databaseState(t, core.DB) != before {
				t.Fatal("a refused open changed the core")
			}
		})
	}
}
