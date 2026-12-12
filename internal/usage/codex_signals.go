package usage

import (
	"encoding/json"
	"fmt"
	"strings"
)

const codexSignalCursorPrefix = "codex-signal-cursor:"

// replayParserVersion marks a checkpoint whose source is read in full when it
// is next seen.
const replayParserVersion = -1

func usageParserOutdated(client string, version int) bool {
	return version != ParserVersion && (client == "codex" || version < 9 || version >= ParserVersion)
}

func factsOnlyUpgrade(client string, version int) bool {
	return client != "codex" && (version == 8 || client == "claude" && version == 7)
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
	data, _ := json.Marshal(codexStoredSignal(state))
	return codexSignalCursorPrefix + string(data)
}

func codexStoredSignal(state parseState) codexSignalCursor {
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
	return cursor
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

// Evidence-aware entry points are separate until the source reader and writer
// switch together. A bare turn or old signal never acquires a generation here.
type codexCursorVectors struct {
	NativeUsage      *codexVectorEvidence `json:"native_usage,omitempty"`
	NativeCumulative *codexVectorEvidence `json:"native_cumulative,omitempty"`
	LegacyLast       *codexVectorEvidence `json:"legacy_last,omitempty"`
	LegacyTotal      *codexVectorEvidence `json:"legacy_total,omitempty"`
	Compact          *codexVectorEvidence `json:"compact,omitempty"`
	// These are endpoint digests, never response IDs. Old tails have none.
	// The compact tail in particular has no locator in the old cursor.
	NativeID  string `json:"native_id,omitempty"`
	LegacyID  string `json:"legacy_id,omitempty"`
	CompactID string `json:"compact_id,omitempty"`
}

type codexCursorEvidence struct {
	Version    int                `json:"version"`
	Generation string             `json:"generation"`
	Vectors    codexCursorVectors `json:"vectors"`
	Content    string             `json:"content"`
}

func codexTailVectors(r codexRolloutCursor) (codexCursorVectors, error) {
	var v codexCursorVectors
	var err error
	read := func(value *codexTokenVector, exact bool) *codexVectorEvidence {
		if value == nil {
			return nil
		}
		p, ok := codexStoredVector(*value, exact)
		if !ok {
			err = errCodexEvidence
		}
		return &p
	}
	if t := r.NativeTail; t != nil {
		if !codexHex(t.Digest, 32) || t.Offset < 0 || t.Turn == "" {
			return v, errCodexEvidence
		}
		v.NativeUsage = read(&t.Usage, true)
		v.NativeCumulative = read(t.Cumulative, false)
	}
	if t := r.LegacyTail; t != nil {
		if t.Offset < 0 || t.Turn == "" {
			return v, errCodexEvidence
		}
		v.LegacyLast = read(&t.Usage, false)
		v.LegacyTotal = read(&t.Total, false)
	}
	v.Compact = read(r.CompactTail, false)
	return v, err
}

func (v codexCursorVectors) matches(r codexRolloutCursor) bool {
	old, err := codexTailVectors(r)
	if err != nil {
		return false
	}
	same := func(p, q *codexVectorEvidence, exact bool) bool {
		if p == nil || q == nil {
			return p == q
		}
		return p.Value == q.Value && p.valid(exact)
	}
	bound := func(id string, p *codexVectorEvidence) bool { return id == "" || p != nil && codexHex(id, 32) }
	return bound(v.NativeID, v.NativeUsage) && bound(v.LegacyID, v.LegacyLast) && bound(v.CompactID, v.Compact) &&
		same(v.NativeUsage, old.NativeUsage, true) && same(v.NativeCumulative, old.NativeCumulative, false) &&
		same(v.LegacyLast, old.LegacyLast, false) && same(v.LegacyTotal, old.LegacyTotal, false) && same(v.Compact, old.Compact, false)
}

type codexEvidenceSignal struct {
	codexSignalCursor
	Evidence codexCursorEvidence `json:"evidence_v1"`
}

func storedCodexTurnWithEvidence(state parseState, generation string, vectors codexCursorVectors) (string, error) {
	if generation == "" && vectors == (codexCursorVectors{}) {
		return storedCodexTurn(state), nil
	}
	if !codexHex(generation, 16) || !vectors.matches(state.codexRollout) ||
		state.codexRollout.Meta.Owner == "" && vectors != (codexCursorVectors{}) {
		return "", errCodexEvidence
	}
	// Explicitly supplied evidence must survive the empty-state fast path.
	signal := codexStoredSignal(state)
	e := codexCursorEvidence{Version: codexEvidenceVersion, Generation: generation, Vectors: vectors}
	e.Content = codexEvidenceHash("cursor", signal, e)
	raw, err := json.Marshal(codexEvidenceSignal{signal, e})
	if err != nil {
		return "", err
	}
	return codexSignalCursorPrefix + string(raw), nil
}

// An old writer can drop or replace evidence independently of the rollout.
// On a mismatch retain the ordinary cursor, but never inherit the generation.
func restoreCodexSignalWithEvidence(state *parseState) (bool, codexCursorEvidence, error) {
	stored := state.turn
	ok, err := restoreCodexSignalCursor(state)
	if err != nil || !ok {
		return ok, codexCursorEvidence{}, err
	}
	raw := []byte(strings.TrimPrefix(stored, codexSignalCursorPrefix))
	var cursor codexEvidenceSignal
	if json.Unmarshal(raw, &cursor) != nil {
		return true, codexCursorEvidence{}, nil
	}
	e := cursor.Evidence
	if e.Version != codexEvidenceVersion || !codexHex(e.Generation, 16) ||
		!codexOriginalJSON(raw, cursor) || !e.Vectors.matches(state.codexRollout) {
		return true, codexCursorEvidence{}, nil
	}
	content := e.Content
	e.Content = ""
	signal := codexStoredSignal(*state)
	if content != codexEvidenceHash("cursor", signal, e) {
		return true, codexCursorEvidence{}, nil
	}
	e.Content = content
	return true, e, nil
}
