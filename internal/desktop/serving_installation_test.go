package desktop

import (
	"testing"

	"github.com/kitdine/agent-deck/internal/platform"
)

type fixedInstallation struct{ identity platform.InstallationIdentity }

func (f fixedInstallation) Resolve() platform.InstallationIdentity { return f.identity }
func (f fixedInstallation) AccountHome() (string, error)           { return platform.RealAccountHome() }

func TestServedHealthRefreshesTheInstallationRow(t *testing.T) {
	previous := platform.CurrentInstallationResolver()
	t.Cleanup(func() { platform.SetInstallationResolver(previous) })
	health := func(status, code string, problems int) HealthSnapshot {
		return HealthSnapshot{Available: true, Status: "degraded", Problems: problems, Warnings: problems,
			Checks: []HealthCheck{{Name: "installation", Status: status, Code: code}}}
	}
	s := Service{StateRoot: t.TempDir()}

	platform.SetInstallationResolver(fixedInstallation{platform.InstallationIdentity{Installed: true, Channel: "homebrew_cask"}})
	old := health("warning", "not_installed", 1)
	s.refreshLockHealth(&old)
	if old.Checks[0].Status != "ok" || old.Checks[0].Code != "" || old.Problems != 0 || !old.Healthy {
		t.Fatalf("a past installation warning is still served: %+v", old)
	}

	platform.SetInstallationResolver(fixedInstallation{platform.InstallationIdentity{Reason: "receipt_other_executable"}})
	current := health("ok", "", 0)
	s.refreshLockHealth(&current)
	if current.Checks[0].Code != "not_installed" || current.Warnings != 1 || current.Healthy {
		t.Fatalf("a current installation warning is not served: %+v", current)
	}
}
