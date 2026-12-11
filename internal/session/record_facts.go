package session

import (
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// RecordFacts are content-free facts about the records of one indexed source
// copy of a session. Zero is a row written before facts were collected.
type RecordFacts int64

const (
	// FactsComplete marks facts and first_at that cover every read record.
	FactsComplete RecordFacts = 1 << iota
	// FactModelCall is a real Claude model response.
	FactModelCall
	// FactLocalCommand is a Claude command handled locally.
	FactLocalCommand
	// FactPrompt is a Claude user message that is not a command.
	FactPrompt
	// FactGuardian is a Codex automatic review.
	FactGuardian
	// FactSDKEntry is a Claude record written by the SDK.
	FactSDKEntry
	// FactOtherEntry is a Claude record of any other entry point.
	FactOtherEntry
	// FactBackground marks a telemetry-only session classified as Auxiliary.
	FactBackground
	// FactTitlesDropped asks for a row's titles to be read again.
	FactTitlesDropped
	// FactProjectWorktree marks a resolved project root from a gitdir pointer.
	FactProjectWorktree
	// FactAntigravityBrainUpdate marks an explicitly typed native maintenance trajectory.
	FactAntigravityBrainUpdate
	// FactAntigravityUserInput preserves work when a maintenance trajectory also has prompts.
	FactAntigravityUserInput
	// These facts come from the source's first valid meta. The parent flag
	// qualifies parent_id, which also serves legacy project inference.
	FactCodexTreeRoot
	FactCodexTreeSpawn
	FactCodexTreeGuardian
	FactCodexTreeReview
	FactCodexTreeParent
)

const codexTreeRoles = FactCodexTreeRoot | FactCodexTreeSpawn | FactCodexTreeGuardian | FactCodexTreeReview

func observeTreeOwner(client string, value map[string]any, owner *string, meta *Metadata) {
	if client != "codex" || value["type"] != "session_meta" || *owner != "" {
		return
	}
	payload, _ := value["payload"].(map[string]any)
	proof := ingest.ReadCodexRolloutMeta(payload)
	if proof.Owner == "" || proof.Owner != meta.SessionID {
		return
	}
	*owner = proof.Owner
	switch proof.Role {
	case "root":
		meta.facts |= FactCodexTreeRoot
	case "spawn":
		meta.facts |= FactCodexTreeSpawn
	case "guardian":
		meta.facts |= FactCodexTreeGuardian
	case "review":
		meta.facts |= FactCodexTreeReview
	}
	if proof.Parent != "" {
		meta.facts |= FactCodexTreeParent
		meta.parentID = proof.Parent
	}
}

// LocalCommandsOnly reports a fully read copy that holds local commands and
// neither a prompt nor a model call.
func (f RecordFacts) LocalCommandsOnly() bool {
	return f&(FactsComplete|FactModelCall|FactLocalCommand|FactPrompt) == FactsComplete|FactLocalCommand
}

// BackgroundCommands reports a fully read Claude copy that an SDK started at
// the root directory and that holds local commands alone.
func (f RecordFacts) BackgroundCommands(project string) bool {
	return cleanProject(project) == "/" && f.LocalCommandsOnly() && f&(FactSDKEntry|FactOtherEntry) == FactSDKEntry
}

func codexFacts(typ string, payload map[string]any) RecordFacts {
	if typ != "session_meta" || str(payload["thread_source"]) != "guardian_review" {
		return 0
	}
	source, _ := payload["source"].(map[string]any)
	subagent, _ := source["subagent"].(map[string]any)
	if str(subagent["other"]) != "guardian" {
		return 0
	}
	return FactGuardian
}

func claudeFacts(typ string, v map[string]any) RecordFacts {
	facts := claudeRecordFacts(typ, v)
	switch str(v["entrypoint"]) {
	case "":
	case "sdk-cli":
		facts |= FactSDKEntry
	default:
		facts |= FactOtherEntry
	}
	return facts
}

// codexParent is the thread a Codex session was started from.
func codexParent(id string, payload map[string]any) string {
	source, _ := payload["source"].(map[string]any)
	subagent, _ := source["subagent"].(map[string]any)
	spawn, _ := subagent["thread_spawn"].(map[string]any)
	if parent := first(str(payload["parent_thread_id"]), str(spawn["parent_thread_id"]), str(payload["forked_from_id"])); parent != id {
		return parent
	}
	return ""
}

// environmentProject is the working directory a Codex environment message
// names.
func environmentProject(text string) string {
	if !strings.HasPrefix(strings.TrimSpace(text), "<environment_context>") {
		return ""
	}
	_, rest, _ := strings.Cut(text, "<cwd>")
	cwd, _, ok := strings.Cut(rest, "</cwd>")
	if !ok {
		return ""
	}
	return NormalizeProject(strings.TrimSpace(cwd))
}

func claudeRecordFacts(typ string, v map[string]any) RecordFacts {
	message, _ := v["message"].(map[string]any)
	switch typ {
	case "assistant":
		if str(message["model"]) == "<synthetic>" {
			return 0
		}
		return FactModelCall
	case "system":
		if str(v["subtype"]) == "local_command" {
			return FactLocalCommand
		}
	case "user":
		if meta, _ := v["isMeta"].(bool); meta {
			return 0
		}
		text, ok := message["content"].(string)
		if !ok {
			return FactPrompt
		}
		text = strings.TrimSpace(text)
		switch {
		case strings.HasPrefix(text, "<local-command-stdout>"), strings.HasPrefix(text, "<local-command-stderr>"):
			return FactLocalCommand
		case strings.HasPrefix(text, "<local-command-caveat>"), strings.HasPrefix(text, "<command-name>"), strings.HasPrefix(text, "<command-message>"):
			return 0
		}
		return FactPrompt
	}
	return 0
}
