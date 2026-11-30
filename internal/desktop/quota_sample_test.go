package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
)

func TestSampleQuotaReadsClaudeCacheFromServiceHome(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	// Only the service's home may supply the file, never the process's.
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	for _, withHome := range []bool{true, false} {
		t.Run(fmt.Sprintf("home %t", withHome), func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "state")
			core := openWritableQuotaTestStore(t, root)
			seedSelections(t, root)
			settings := quota.DefaultSettings()
			settings.ProbeEnabled = true
			if err := quota.SaveSettings(ctx, core, settings); err != nil {
				t.Fatal(err)
			}
			at := now.Add(-time.Hour).Format(time.RFC3339Nano)
			if _, err := core.DB.ExecContext(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('claude','target',?,?)`, at, at); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			service := Service{StateRoot: root, Now: func() time.Time { return now },
				QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
					data := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"private-account","emailAddress":"private@example.test","organizationUuid":"private-org"},
						"cachedUsageUtilization":{"accountUuid":"private-account","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":41,"resets_at":"2026-11-19T15:00:00Z"}}}}`, now.UnixMilli())
					if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(data), 0600); err != nil {
						return quota.ClaudeProseResult{}, err
					}
					return quota.ClaudeProseResult{Windows: []quota.Observation{{Client: quota.ClientClaude, Source: quota.SourceClaudeProse,
						WindowKey: quota.ClaudeWindowFiveHour, UsedPercent: 12, WindowMinutes: 300, ResetsAt: now.Add(time.Hour)}}}, nil
				}}
			want := `"source":"claude_prose"`
			if withHome {
				service.Home, want = home, `"source":"claude_local_cache"`
			}
			if _, err := service.SampleQuota(ctx, core, 0, quota.SampleStart, quota.ClientClaude, "target"); err != nil {
				t.Fatal(err)
			}
			var stored string
			if err := core.DB.QueryRowContext(ctx, `SELECT start_json FROM quota_session_samples WHERE client='claude'`).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(stored, want) || strings.Contains(stored, "private") {
				t.Fatalf("stored endpoint = %s, want %s", stored, want)
			}
		})
	}
}
