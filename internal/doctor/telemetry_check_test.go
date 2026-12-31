package doctor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

func telemetryCheck(report Report) *Check {
	for i := range report.Checks {
		if report.Checks[i].Name == "telemetry" {
			return &report.Checks[i]
		}
	}
	return nil
}

func TestTelemetryGapIsReportedOnlyWhenMemoriesNeedsCollection(t *testing.T) {
	ctx := context.Background()
	state, home := filepath.Join(t.TempDir(), "state"), t.TempDir()
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	database.Close()
	service := Service{RegistrationProbe: deterministicRegistration, StateRoot: state, Home: home, Vault: doctorVault(state)}
	check := func() *Check {
		report, err := service.Check(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		return telemetryCheck(report)
	}
	if got := check(); got != nil {
		t.Fatalf("gap reported without a Codex configuration: %+v", got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[features]\nmemories = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := check()
	if got == nil || got.Status != "warning" || got.Code != telemetry.WarningMemoriesNotCounted || got.Recovery != "agentdeck telemetry enable --write-codex-config" {
		t.Fatalf("memories on, collection off = %+v", got)
	}
	if err := telemetry.SaveConfig(state, telemetry.Config{Enabled: true, Port: telemetry.DefaultPort, RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	if got := check(); got != nil {
		t.Fatalf("gap reported while collection is enabled: %+v", got)
	}
}

func TestDoctorRecountStopped(t *testing.T) {
	ctx := t.Context()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := Service{RegistrationProbe: deterministicRegistration, StateRoot: state, Home: t.TempDir(), Vault: doctorVault(state)}
	check := func(statement string) *Check {
		t.Helper()
		if _, err := database.DB.Exec(statement); err != nil {
			t.Fatal(err)
		}
		report, err := service.Check(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		return telemetryCheck(report)
	}
	if got := check(`UPDATE codex_recount_state SET added=3`); got != nil {
		t.Fatalf("a running recount is reported: %+v", got)
	}
	got := check(`INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('0.169.0','repeated_mismatch',1,'2026-12-01T00:00:00Z','[]')`)
	if got == nil || got.Status != "warning" || got.Code != telemetry.WarningRecountStopped || got.Recovery != "" {
		t.Fatalf("stopped recount = %+v", got)
	}
	if got := check(`DROP TABLE codex_recount_state`); got != nil {
		t.Fatalf("a database from before the recount = %+v", got)
	}
}
