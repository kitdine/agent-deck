package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

// The golden was written by the last build before the desktop delivery
// existed. The public command shares its builder and must not follow it.
func TestQuotaCommandOutputCompatibility(t *testing.T) {
	path := filepath.Join("testdata", "quota-command-output-v1.json")
	if override := os.Getenv("AGENTDECK_TEST_QUOTA_OUTPUT_GOLDEN"); override != "" {
		path = override
	}
	got := map[string]map[string]any{}
	for _, tc := range []struct{ name, fault string }{
		{name: "readings"},
		{"failed", `UPDATE quota_envelopes_v2 SET failure='probe_failed',failure_at='2026-08-18T14:29:30Z',failure_observed_at='2026-08-18T14:29:30Z' WHERE client<>'antigravity'`},
		{"withdrawn", `UPDATE quota_envelopes_v2 SET context_generation=1,invalidated_at='2026-08-18T14:29:30Z',invalidated_reason='context_changed',capture_gate='blocked',source='',observed_at='' WHERE client='claude'; DELETE FROM quota_windows_v2 WHERE client='claude'`},
		{"old", `UPDATE quota_windows_v2 SET observed_at='2026-08-17T10:00:00Z',resets_at='2026-08-17T12:00:00Z'; UPDATE quota_envelopes_v2 SET observed_at='2026-08-17T10:00:00Z'`},
		{"reading off", `UPDATE settings SET value='off' WHERE key='quota.probe'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, state := quotaLocalCLIFixture(t, "14:30:00")
			seedQuotaState(t, state, func(s *quota.Settings) {
				s.ProbeEnabled, s.ProbeClients = true, []quota.Client{quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity}
			}, "codex", "claude")
			writeAntigravitySettings(t, home, "{}")
			core, err := store.Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			const at = "2026-08-18T14:28:00Z"
			for _, statement := range []string{
				`UPDATE quota_cycle SET seq=4,revalidate_seq=1`,
				`INSERT INTO quota_envelopes_v2(client,source,observed_at,plan,cycle_seq,account_id,reset_allowance_reason) VALUES('codex','codex_app_server','` + at + `','prolite',4,'digest','not_reported')`,
				`INSERT INTO quota_identities(client,attempt_cycle_seq,attempted_at,success_cycle_seq,success_state,success_observed_at,email_masked,org_kind,org_name,plan_sources_json,association,association_cycle_seq)
					VALUES('codex',4,'` + at + `',4,'identified','` + at + `','a***e@example.test','workspace','Test workspace','[{"value":"prolite"},{},{}]','confirmed',4)`,
				`INSERT INTO quota_envelopes_v2(client,source,observed_at) VALUES('claude','claude_status_line','` + at + `')`,
				`UPDATE quota_envelopes_v2 SET applicable=1,source='antigravity_statusline',observed_at='` + at + `' WHERE client='antigravity'`,
				`INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,cycle_seq) VALUES
					('codex','digest','codex','codex_app_server','` + at + `',0,300,'','',79,'2026-08-18T17:00:00Z','',4),
					('codex','digest','codex_secondary','codex_app_server','` + at + `',1,10080,'','',0,'2026-08-24T17:00:00Z','',4),
					('claude','','five_hour','claude_status_line','` + at + `',0,300,'','',22,'2026-08-18T17:50:00Z','',0),
					('claude','','seven_day','claude_status_line','` + at + `',1,10080,'','',18,'2026-08-24T19:30:00Z','',0)`,
				`INSERT INTO quota_windows_v2(client,window_key,source,observed_at,vendor_order,window_minutes_reason,label,used_percent,resets_at,account_evidence,used_percent_known,remaining_amount) VALUES
					('antigravity','agy:one','antigravity_statusline','` + at + `',0,'not_reported','Quota window',50,'',1,1,NULL),
					('antigravity','agy:two','antigravity_statusline','` + at + `',1,'not_reported','Quota window',0,'',1,0,10)`,
				tc.fault,
			} {
				if _, err := core.DB.Exec(statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
			var envelope map[string]any
			if err := json.Unmarshal([]byte(readQuotaCLI(t, state, "json")), &envelope); err != nil {
				t.Fatal(err)
			}
			delete(envelope, "generated_at")
			// These name this run's database and clock, not the output's shape.
			if projection, ok := envelope["data"].(map[string]any)["projection"].(map[string]any); ok {
				for _, key := range []string{"boot", "core_epoch", "mono", "revision"} {
					if _, ok := projection[key]; !ok {
						t.Fatalf("projection lost %s: %v", key, projection)
					}
					projection[key] = "run"
				}
			}
			got[tc.name] = map[string]any{"json": envelope, "text": readQuotaCLI(t, state, "text")}
		})
	}
	body, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, '\n')
	if os.Getenv("AGENTDECK_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(body) {
		t.Fatalf("public quota output changed:\n%s", body)
	}
}
