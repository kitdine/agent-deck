package usagehook

import (
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
)

// ClaudeStatusLinePreview describes the legacy registration without exposing
// its command or the recovery record.
func (m *Manager) ClaudeStatusLinePreview() StatusLinePreview {
	path := m.path(ClientClaude)
	snap, err := m.readSnapshot(path)
	if err != nil {
		return StatusLinePreview{Owner: "unknown"}
	}
	raw, found, err := topLevelValueSpanRaw(snap.original, statusLineKey)
	if err != nil {
		return StatusLinePreview{Owner: "unknown"}
	}
	command, isCommand := decodeStatusLineCommandEntry(raw)
	if !found || !isCommand || !anyManagedStatusLineCommand(command) {
		return StatusLinePreview{Owner: "none", PriorCommandPresent: boolPointer(isCommand && strings.TrimSpace(command) != "")}
	}
	desired, _ := decodeStatusLineCommandEntry(m.desiredStatusLineEntry())
	if command != desired && !m.sameStatusLineState(command) {
		return StatusLinePreview{Owner: "other"}
	}
	match := jsonEquivalent(raw, m.desiredStatusLineEntry())
	out := StatusLinePreview{Owner: "self", FingerprintMatches: boolPointer(match)}
	prior, exists, err := m.readStatusLinePrior()
	if err == nil && exists {
		priorCommand, ok := decodeStatusLineCommandEntry(prior.Value)
		out.PriorCommandPresent = boolPointer(prior.Existed && ok && priorCommand != "" && !anyManagedStatusLineCommand(priorCommand))
		_, err := platform.GuardClientWrite(path)
		out.CanRestore = match && err == nil && snap.mode.Perm()&0200 != 0
	}
	return out
}

// PreflightClaudeStatusLineRestore checks the legacy file before another
// client's restoration can be applied in the same settings request.
func (m *Manager) PreflightClaudeStatusLineRestore() (Result, bool) {
	path := m.path(ClientClaude)
	result := Result{Client: ClientClaude, Path: path, Trust: TrustNotApplicable, Outcome: OutcomeFailed}
	switch m.ClaudeStatusLinePreview().Owner {
	case "other":
		result.Configuration, result.Error = ConfigurationModified, "owner_mismatch"
		return result, false
	case "unknown":
		result.Configuration, result.Error = ConfigurationInvalid, "config_changed"
		return result, false
	}
	if _, err := platform.GuardClientWrite(path); err != nil {
		result.Configuration, result.Error = ConfigurationInvalid, "disable_write_refused"
		return result, false
	}
	if info, err := m.files.lstat(path); err == nil && info.Mode().Perm()&0200 == 0 {
		result.Configuration, result.Error = ConfigurationInvalid, "disable_write_refused"
		return result, false
	}
	return Result{}, true
}
