package doctor

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCommandLineSurvivesAShellAndRefusesWhatItCannotCarry(t *testing.T) {
	for _, name := range []string{"relay", "my relay", "o'brien", "a;b", "$HOME", "`x`", "中转", "a\"b", "*", "~"} {
		line, ok := commandLine("provider", "use", name)
		if !ok {
			t.Fatalf("commandLine refused %q", name)
		}
		// The line is built here from the literals above.
		output, err := exec.Command("/bin/sh", "-c", `set -- `+line+`; printf '%s\n' "$@"`).Output()
		if err != nil {
			t.Fatalf("shell rejected %q: %v", line, err)
		}
		if got := strings.TrimRight(string(output), "\n"); got != "agentdeck\nprovider\nuse\n"+name {
			t.Fatalf("shell read %q as %q", line, got)
		}
	}
	for _, name := range []string{"", "a\\b", "two\nlines", "bell\a"} {
		if line, ok := commandLine("provider", "use", name); ok {
			t.Fatalf("commandLine accepted %q as %q", name, line)
		}
	}
	if command := rotateCommand("-leading", "default"); command != "" {
		t.Fatalf("a dash name would be read as a flag: %q", command)
	}
}

func TestNextStepAnswersOnlyCodesThatCanLackACommand(t *testing.T) {
	for _, code := range []string{
		"project_attribution_gate_missing", "project_attribution_gate_stale", "project_attribution_gate_unreadable",
		"credential_missing", "provider_config_drift",
	} {
		next := NextStep(code)
		if next == "" || strings.HasPrefix(next, "agentdeck ") {
			t.Fatalf("NextStep(%q) = %q, want a sentence", code, next)
		}
	}
	for _, code := range []string{"", "schema_outdated", "pending_operations", "price_catalog_missing"} {
		if next := NextStep(code); next != "" {
			t.Fatalf("NextStep(%q) = %q, want none", code, next)
		}
	}
}
