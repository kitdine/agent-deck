package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

// currentExecutable is the owner program the managed commands are compared
// with; tests replace it.
var currentExecutable = func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// managedCommandOwnerCheck reads AgentDeck's Hook and statusline commands
// from the client configurations and reports absolute commands that point to
// another program. It only runs for the installed program and never reports
// a path.
func managedCommandOwnerCheck(home string) (Check, bool) {
	if !platform.CurrentInstallation().Installed {
		return Check{}, false
	}
	check := Check{Name: "managed_command_owner", Status: "ok"}
	commands := usagehook.New(usagehook.Environment{Home: home}).ManagedCommands()
	self, selfErr := currentExecutable()
	absolute, pathOnly := false, false
	var hookClients []string
	claudeStatusLine, antigravityStatusLine := false, false
	for _, command := range commands {
		if command.Executable == "" {
			pathOnly = true
			continue
		}
		absolute = true
		if selfErr == nil {
			if resolved, err := filepath.EvalSymlinks(command.Executable); err == nil && resolved == self {
				continue
			}
		}
		if command.Kind == usagehook.ManagedStatusLine {
			if command.Client == usagehook.ClientAntigravity {
				antigravityStatusLine = true
			} else {
				claudeStatusLine = true
			}
		} else if !containsString(hookClients, string(command.Client)) {
			hookClients = append(hookClients, string(command.Client))
		}
	}
	affected := append([]string{}, hookClients...)
	if claudeStatusLine && !containsString(affected, string(usagehook.ClientClaude)) {
		affected = append(affected, string(usagehook.ClientClaude))
	}
	sortClients(affected)
	if antigravityStatusLine {
		affected = append(affected, string(usagehook.ClientAntigravity))
	}
	if len(affected) == 0 {
		if pathOnly && !absolute {
			check.Reason = "path_resolved"
		}
		return check, true
	}
	check.Status = "warning"
	check.Code = "managed_command_owner_mismatch"
	check.Reason = strings.Join(affected, ",")
	switch {
	case len(hookClients) == 2:
		check.Recovery = "agentdeck usage hook setup --client all"
	case len(hookClients) == 1:
		check.Recovery = "agentdeck usage hook setup --client " + hookClients[0]
	case claudeStatusLine:
		check.Recovery = "agentdeck desktop quota-statusline enable --format json"
	default:
		check.Recovery = antigravityStatusLineRecovery
	}
	return check, true
}

// ManagedCommandOwnerNext is the text-only explanation for a mismatch.
func ManagedCommandOwnerNext(reason string, includeCommand bool) string {
	names := []string{}
	antigravity := false
	for _, client := range strings.Split(reason, ",") {
		switch client {
		case "claude":
			names = append(names, "Claude")
		case "codex":
			names = append(names, "Codex")
		case "antigravity":
			antigravity = true
		}
	}
	const agy = "Antigravity status-line command points to another AgentDeck installation and is ignored."
	switch {
	case !antigravity:
		return strings.Join(names, " and ") + " hooks point to another AgentDeck program and are ignored."
	case len(names) == 0:
		return agy
	default:
		next := strings.Join(names, " and ") + " managed commands point to another AgentDeck program and are ignored. " + agy
		if includeCommand {
			next += " For Antigravity, use " + antigravityStatusLineRecovery + "."
		}
		return next
	}
}

const antigravityStatusLineRecovery = "agentdeck desktop quota-statusline enable --client antigravity --format json"

func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// sortClients keeps the contract order claude, codex.
func sortClients(values []string) {
	if len(values) == 2 && values[0] == "codex" {
		values[0], values[1] = values[1], values[0]
	}
}

// antigravityCaptureCheck reports a StatusLine capture that the person turned
// on but that cannot record anything: Antigravity's settings no longer hold
// the registration AgentDeck wrote, so each capture is dropped without a trace.
// It reports nothing when capture is off or the switches cannot be read.
func antigravityCaptureCheck(ctx context.Context, settings quota.SettingReader, home, stateRoot string) (Check, bool) {
	current, err := quota.LoadSettings(ctx, settings)
	if err != nil || !current.ProbeEnabled || !current.ClientEnabled(quota.ClientAntigravity) || !current.AntigravityStatusLineConsent {
		return Check{}, false
	}
	check := Check{Name: "antigravity_capture", Status: "ok"}
	if !usagehook.New(usagehook.Environment{Home: home, StateDir: stateRoot}).AntigravityCaptureRegistered() {
		check.Status, check.Code, check.Recovery = "warning", "antigravity_capture_inactive", antigravityStatusLineRecovery
	}
	return check, true
}

// A refresh the person asks for sets an unusable guard up again.
const quotaDeliveryRecovery = "agentdeck desktop quota-refresh --manual --format json"

// quotaDeliveryChecks reports the quota delivery guard of each client whose
// quota is being read, once it has been set up. One that can no longer be used
// refuses every commit of that client's quota readings, so the stored readings
// stop changing with no other sign. A client that is not read has no check:
// its guard does nothing, and a manual refresh would not reach it.
func quotaDeliveryChecks(ctx context.Context, settings quota.SettingReader, stateRoot string) []Check {
	current, err := quota.LoadSettings(ctx, settings)
	if err != nil || !current.ProbeEnabled {
		return nil
	}
	var checks []Check
	for _, check := range []struct {
		client quota.Client
		check  Check
	}{
		{quota.ClientClaude, Check{Name: "claude_quota_delivery", Status: "ok"}},
		{quota.ClientAntigravity, Check{Name: "antigravity_quota_delivery", Status: "ok"}},
	} {
		if !current.ClientEnabled(check.client) {
			continue
		}
		present, usable := quota.DeliveryGuardUsable(stateRoot, check.client)
		if !present {
			continue
		}
		if !usable {
			check.check.Status, check.check.Code, check.check.Recovery = "warning", "quota_delivery_unavailable", quotaDeliveryRecovery
		}
		checks = append(checks, check.check)
	}
	return checks
}
