package usage

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
)

const codexSignalCursorPrefix = "codex-signal-cursor:"

// replayParserVersion marks a checkpoint whose source is read in full when it
// is next seen.
const replayParserVersion = ingest.ReplayMarker

// usageParserOutdated consults the usage revision the format registry holds
// for the client's default format.
func usageParserOutdated(client string, version int) bool {
	return ingest.ClientRevision(client, ingest.DomainUsage).Outdated(version)
}

func factsOnlyUpgrade(client string, version int) bool {
	return ingest.ClientRevision(client, ingest.DomainUsage).FactsOnly(version)
}

// currentUsageRevision is the usage revision a publication records.
func currentUsageRevision(client string) int {
	return ingest.ClientRevision(client, ingest.DomainUsage).Current
}

// Like the Claude pending marker, this is private source-cursor metadata, not
// an event turn ID. It preserves an already observed context's index even when
// its message is still pending and therefore absent from the committed turns.
type codexSignalCursor struct {
	Turn            string              `json:"turn"`
	Index           int                 `json:"index"`
	Output          bool                `json:"output"`
	AwaitingContext bool                `json:"awaiting_context"`
	ProducerVersion string              `json:"producer_version,omitempty"`
	Pricing         *codexPricingCursor `json:"pricing,omitempty"`
	Rollout         *codexRolloutCursor `json:"rollout,omitempty"`
}

func restoreCodexSignalCursor(state *parseState) (bool, error) {
	if !strings.HasPrefix(state.turn, codexSignalCursorPrefix) {
		return false, nil
	}
	var cursor codexSignalCursor
	if err := json.Unmarshal([]byte(strings.TrimPrefix(state.turn, codexSignalCursorPrefix)), &cursor); err != nil {
		return false, fmt.Errorf("invalid Codex signal cursor: %w", err)
	}
	if cursor.Index < 0 {
		return false, fmt.Errorf("invalid Codex signal cursor index")
	}
	state.turn, state.turnIndex = cursor.Turn, cursor.Index
	state.codexProducerVersion = requestProducerVersion(cursor.ProducerVersion)
	if cursor.Pricing != nil {
		state.codexPricing = *cursor.Pricing
	}
	if cursor.Rollout != nil {
		state.codexRollout = *cursor.Rollout
	}
	state.codexOutput, state.codexAwaitingContext, state.codexHasSignal = cursor.Output, cursor.AwaitingContext, true
	return true, nil
}

func storedCodexTurn(state parseState) string {
	// A context may be captured in a scan before its first user message. Its
	// index must survive even when no pending/classified signal exists yet.
	if !state.codexHasSignal && state.turn == "" && state.codexProducerVersion == "" && state.codexPricing == (codexPricingCursor{}) &&
		state.codexRollout.Meta.Owner == "" {
		return state.turn
	}
	// All fields are supported JSON primitives; the message reduction remains
	// solely in usage_work_signals and no prompt text enters this cursor.
	cursor := codexSignalCursor{
		Turn: state.turn, Index: state.turnIndex, Output: state.codexOutput,
		AwaitingContext: state.codexAwaitingContext, ProducerVersion: state.codexProducerVersion,
	}
	if state.codexPricing != (codexPricingCursor{}) {
		cursor.Pricing = &state.codexPricing
	}
	if state.codexRollout.Meta.Owner != "" {
		cursor.Rollout = &state.codexRollout
	}
	data, _ := json.Marshal(cursor)
	return codexSignalCursorPrefix + string(data)
}

func codexHasOutput(recordType string, payload map[string]any) bool {
	if recordType == "event_msg" {
		switch payload["type"] {
		case "agent_message", "agent_reasoning", "task_complete":
			return true
		}
	}
	if recordType != "response_item" {
		return false
	}
	item := payload
	if nested, ok := payload["item"].(map[string]any); ok {
		item = nested
	}
	if item["type"] == "message" {
		return item["role"] == "assistant"
	}
	switch item["type"] {
	case "function_call", "custom_tool_call", "mcp_tool_call", "web_search_call", "computer_call":
		return true
	}
	return false
}

// codexSignalMessage reads only user message envelopes. Only the reduction in
// turnSignal leaves the parse call; message text never enters the usage store.
func codexSignalMessage(recordType string, payload map[string]any) (string, bool) {
	var text string
	switch recordType {
	case "event_msg":
		if payload["type"] != "user_message" {
			return "", false
		}
		text, _ = payload["message"].(string)
	case "response_item":
		item := payload
		if nested, ok := payload["item"].(map[string]any); ok {
			item = nested
		}
		if item["type"] != "message" || item["role"] != "user" {
			return "", false
		}
		if value, ok := item["content"].(string); ok {
			text = value
			break
		}
		content, _ := item["content"].([]any)
		var parts []string
		for _, raw := range content {
			block, _ := raw.(map[string]any)
			if block["type"] == "input_text" {
				if value, ok := block["text"].(string); ok && !codexInjectedContext(value) {
					parts = append(parts, value)
				}
			}
		}
		if len(parts) == 0 {
			return "", false
		}
		text = strings.Join(parts, "\n")
	default:
		return "", false
	}
	return text, !codexInjectedContext(text)
}

func codexInjectedContext(text string) bool {
	text = strings.TrimSpace(text)
	for _, prefix := range []string{
		"# AGENTS.md instructions for ",
		"<INSTRUCTIONS>",
		"<environment_context>",
		"<turn_aborted>",
		"<subagent_notification>",
	} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}
