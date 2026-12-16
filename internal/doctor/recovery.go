package doctor

import (
	"context"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/provider"
)

const commandName = "agentdeck"

const providerSwitchPrerequisite = "Switching providers changes the client configuration under the current HOME. Confirm this is the client you intend to change, then use the same --state-dir to switch to the provider you want."

// A check's recovery_command holds only a command that runs as pasted. Where
// doctor cannot name what the command would act on, the check carries none and
// NextStep says what to do in words.

// NextStep is the guidance for a check code that has no command. It is empty
// for every other code.
func NextStep(code string) string {
	switch code {
	case "project_attribution_gate_missing", "project_attribution_gate_stale":
		return "Run agentdeck provider use in a terminal for the provider you intend to use."
	case "project_attribution_gate_unreadable":
		return "Check the permissions of AgentDeck's state directory, then switch to the provider you intend to use again."
	case "credential_missing":
		return "Add a credential for each provider that lacks one, giving its endpoint and clients."
	case "provider_config_drift":
		return "Check the client configuration file, then switch to the provider you intend to use again."
	default:
		return ""
	}
}

// NextStep returns text for checks that had no command to scope.
func (r Report) NextStep(code string) string {
	next := NextStep(code)
	if !r.ExplicitStateDir || next == "" {
		return next
	}
	switch code {
	case "project_attribution_gate_missing", "project_attribution_gate_stale":
		return providerSwitchPrerequisite
	case "project_attribution_gate_unreadable":
		return "Check the permissions of AgentDeck's state directory. " + providerSwitchPrerequisite
	case "provider_config_drift":
		return "Check the client configuration file. " + providerSwitchPrerequisite
	default:
		return next + " Pass the same --state-dir when you run the recovery."
	}
}

// ScopeRecoveryCommands prepares a CLI report for an explicitly chosen root.
// The resolved root is already absolute. A refused root is passed as empty.
// Desktop checks retain their context-free command strings.
func (r *Report) ScopeRecoveryCommands(stateRoot string) {
	r.ExplicitStateDir = true
	r.recoveryCommandPrefix = ""
	if rootWord, quoted := commandWord(stateRoot); quoted && filepath.IsAbs(stateRoot) && utf8.ValidString(stateRoot) {
		r.recoveryCommandPrefix = commandName + " --state-dir " + rootWord + " "
	}
	for i := range r.Checks {
		check := &r.Checks[i]
		for _, field := range []*string{&check.Recovery, &check.DiagnosticCommand} {
			args, command := strings.CutPrefix(*field, commandName+" ")
			if !command {
				continue
			}
			note := scopedRecoveryPrerequisite(args)
			if note == "" && r.recoveryCommandPrefix == "" {
				note = "The state directory cannot be included in a copyable command. Enter the recovery manually with the same --state-dir."
			}
			if note == "" {
				*field = r.recoveryCommandPrefix + args
				continue
			}
			*field = ""
			if check.recoveryNote == note {
				continue
			}
			check.recoveryNote = note
			if check.ManualPrerequisite == "" {
				check.ManualPrerequisite = note
			} else {
				check.ManualPrerequisite += " " + note
			}
		}
	}
}

func scopedRecoveryPrerequisite(args string) string {
	switch {
	case args == "install claim":
		return "Review installation ownership separately. To diagnose this directory again, pass the same --state-dir."
	case strings.HasPrefix(args, "usage hook setup "):
		return "Review the client's Hook registration before changing it. For this state directory, use an isolated client configuration and pass the same --state-dir."
	case strings.HasPrefix(args, "desktop quota-statusline enable "):
		return "Review the client's status-line registration and quota settings before changing them. For this state directory, use an isolated client configuration and pass the same --state-dir."
	case args == "telemetry enable --write-codex-config":
		return "Review the Codex telemetry configuration before changing it. For this state directory, use an isolated client configuration and pass the same --state-dir."
	case strings.HasPrefix(args, "provider use "):
		return providerSwitchPrerequisite
	default:
		return ""
	}
}

// RecoveryNote is the CLI guidance when a command cannot be emitted.
func (c Check) RecoveryNote() string { return c.recoveryNote }

// commandLine renders agentdeck arguments as one shell line. ok is false for an
// argument no quoting carries safely into every supported shell.
func commandLine(args ...string) (string, bool) {
	words := []string{commandName}
	for _, arg := range args {
		word, ok := commandWord(arg)
		if !ok {
			return "", false
		}
		words = append(words, word)
	}
	return strings.Join(words, " "), true
}

func commandWord(value string) (string, bool) {
	if value == "" || strings.ContainsRune(value, '\\') || strings.ContainsFunc(value, unicode.IsControl) {
		return "", false
	}
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
	}
	if strings.IndexFunc(value, func(r rune) bool { return !plain(r) }) < 0 {
		return value, true
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'", true
}

// rotateCommand asks for a new value of one named credential.
func rotateCommand(providerName, credentialName string) string {
	// A name starting with a dash would be read as a flag.
	if strings.HasPrefix(providerName, "-") || strings.HasPrefix(credentialName, "-") {
		return ""
	}
	command, ok := commandLine("credential", "update", providerName, "--credential", credentialName, "--rotate")
	if !ok {
		return ""
	}
	return command
}

func reapplyCommand(ctx context.Context, service provider.Service, client provider.Client) (string, bool) {
	args, ok, err := service.ReapplySelection(ctx, client)
	if err != nil || !ok || strings.HasPrefix(args[2], "-") {
		return "", false
	}
	return commandLine(args...)
}
