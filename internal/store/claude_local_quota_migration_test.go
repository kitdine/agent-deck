package store

import (
	"context"
	"fmt"
	"testing"
)

func TestClaudeLocalQuotaMigrationPreservesQuotaRows(t *testing.T) {
	for _, released := range []int{37, 38} {
		t.Run(fmt.Sprintf("schema_%d", released), func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			legacy := openCoreAtVersion(t, root, released)
			ownershipExec(t, legacy.DB, `
				INSERT INTO quota_windows_v2(client,window_key,source,observed_at,used_percent,resets_at,context_generation,cycle_seq)
					VALUES('claude','five_hour','claude_status_line','2026-11-27T00:00:00Z',25,'2026-11-27T05:00:00Z',3,7);
				INSERT INTO quota_envelopes_v2(client,cycle_seq,context_generation,capture_gate,failure_detail)
					VALUES('claude',7,3,'blocked','fixture');
				INSERT INTO quota_identities(client,attempt_cycle_seq,success_state,email_masked)
					VALUES('claude',7,'identified','a***@example.test');
				INSERT INTO quota_alert_notices_v2(client,window_key,kind,instance_unix,notified_at,context_generation)
					VALUES('claude','five_hour','threshold',42,'2026-11-27T01:00:00Z',3);
				UPDATE quota_cycle SET seq=7,revalidate_seq=4;`)
			if err := legacy.Close(); err != nil {
				t.Fatal(err)
			}

			core, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			if version, err := core.SchemaVersion(ctx); err != nil || version != AntigravitySchemaVersion {
				t.Fatalf("upgraded schema=%d, want %d: %v", version, AntigravitySchemaVersion, err)
			}
			for _, query := range []string{
				`SELECT count(*) FROM quota_windows_v2 WHERE client='claude' AND window_key='five_hour'
					AND used_percent=25 AND context_generation=3 AND cycle_seq=7 AND account_evidence=0`,
				`SELECT count(*) FROM quota_envelopes_v2 WHERE client='claude' AND cycle_seq=7 AND context_generation=3
					AND capture_gate='blocked' AND failure_detail='fixture'
					AND usage_attempted_at='' AND usage_unchanged_runs=0 AND usage_interval_seconds=0`,
				`SELECT count(*) FROM quota_identities WHERE client='claude' AND attempt_cycle_seq=7
					AND success_state='identified' AND email_masked='a***@example.test' AND identity_source=''`,
				`SELECT count(*) FROM quota_alert_notices_v2 WHERE client='claude' AND window_key='five_hour'
					AND instance_unix=42 AND context_generation=3`,
				`SELECT count(*) FROM quota_cycle WHERE seq=7 AND revalidate_seq=4`,
			} {
				if count := ownershipCount(t, core.DB, query); count != 1 {
					t.Errorf("%s = %d, want 1", query, count)
				}
			}
		})
	}
}

// Some development builds left databases without the index of version 26.
func TestClaudeLocalQuotaMigrationRestoresToolCallTurnIndex(t *testing.T) {
	for _, statement := range []string{`SELECT 1`, `DROP INDEX usage_tool_calls_turn`} {
		ctx := context.Background()
		root := t.TempDir()
		legacy := openCoreAtVersion(t, root, 36)
		ownershipExec(t, legacy.DB, statement)
		if err := legacy.Close(); err != nil {
			t.Fatal(err)
		}
		core, err := Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		var definition string
		if err := core.DB.QueryRow(`SELECT coalesce(max(sql),'') FROM sqlite_master WHERE type='index' AND name='usage_tool_calls_turn'`).Scan(&definition); err != nil {
			t.Fatal(err)
		}
		if want := `CREATE INDEX usage_tool_calls_turn ON usage_tool_calls(client,session_id,turn_index)`; definition != want {
			t.Errorf("%s: index=%q, want %q", statement, definition, want)
		}
	}
}
