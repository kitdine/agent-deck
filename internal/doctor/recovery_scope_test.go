package doctor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScopeRecoveryCommandsUsesResolvedRoot(t *testing.T) {
	const root = "/tmp/profile with spaces"
	for _, command := range []string{
		"state migrate",
		"provider recover",
		"credential update 'my relay' --credential default --rotate",
		"session rebuild",
		"usage diagnose",
		"usage rebuild",
		"price status",
		"price update",
		"extension scan",
		"desktop quota-refresh --manual --format json",
	} {
		t.Run(command, func(t *testing.T) {
			report := Report{Checks: []Check{{Recovery: "agentdeck " + command}}}
			report.ScopeRecoveryCommands(root)
			got := report.Checks[0]
			if want := "agentdeck --state-dir '" + root + "' " + command; got.Recovery != want || got.RecoveryNote() != "" {
				t.Fatalf("scope = %+v; want %q", got, want)
			}
		})
	}
	report := Report{Checks: []Check{{DiagnosticCommand: "agentdeck extension doctor", ManualPrerequisite: "prereq_extension_native_unavailable"}}}
	report.ScopeRecoveryCommands(root)
	if got := report.Checks[0]; got.DiagnosticCommand != "agentdeck --state-dir '"+root+"' extension doctor" || got.ManualPrerequisite != "prereq_extension_native_unavailable" {
		t.Fatalf("scope changed the extension prerequisite or lost its diagnostic: %+v", got)
	}
}

func TestScopeRecoveryCommandsRejectsPathThatJSONCannotRoundTrip(t *testing.T) {
	for _, check := range []Check{
		{Code: "schema_outdated", Recovery: "agentdeck state migrate"},
		{Code: "extension_native_unavailable", DiagnosticCommand: "agentdeck extension doctor", ManualPrerequisite: "prereq_extension_native_unavailable"},
	} {
		report := Report{Checks: []Check{check}}
		report.ScopeRecoveryCommands("/tmp/\xff")
		got := report.Checks[0]
		if got.Recovery != "" || got.DiagnosticCommand != "" || got.Code != check.Code ||
			got.ManualPrerequisite != check.ManualPrerequisite || !strings.Contains(got.RecoveryNote(), "same --state-dir") {
			t.Fatalf("unsafe root changed the diagnostic or omitted the text guidance: %+v", got)
		}
	}
}

func TestScopeRecoveryCommandsWithholdsClientAndAccountWideActions(t *testing.T) {
	for _, command := range []string{
		"agentdeck provider use official --client codex",
		"agentdeck install claim",
		"agentdeck usage hook setup --client all",
		"agentdeck usage hook setup --client codex",
		"agentdeck usage hook setup --client claude",
		"agentdeck desktop quota-statusline enable --format json",
		antigravityStatusLineRecovery,
		"agentdeck telemetry enable --write-codex-config",
	} {
		t.Run(command, func(t *testing.T) {
			report := Report{Checks: []Check{{Recovery: command}}}
			report.ScopeRecoveryCommands("/tmp/profile")
			wire, err := json.Marshal(report.Checks[0])
			if err != nil || strings.Contains(string(wire), "recovery_command") ||
				strings.Contains(string(wire), "manual_prerequisite") || strings.Contains(string(wire), "same --state-dir") ||
				!strings.Contains(report.Checks[0].RecoveryNote(), "same --state-dir") {
				t.Fatalf("expected no command or prose in JSON and guidance in text, got %s (%v)", wire, err)
			}
		})
	}
}
