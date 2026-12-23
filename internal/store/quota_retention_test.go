package store

import "testing"

func TestQuotaRetentionMigration(t *testing.T) {
	root := t.TempDir()
	old := openCoreAtVersion(t, root, SourceRowIdentitySchemaVersion)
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
}
