package ingest

import (
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// CodexRolloutMeta is the attribution evidence from the rollout's own meta.
// RootThread describes the native session context, which can differ from Owner.
type CodexRolloutMeta struct {
	Owner       string `json:"owner"`
	RootThread  string `json:"root_thread,omitempty"`
	Role        string `json:"role"`
	Parent      string `json:"parent,omitempty"`
	ForkedFrom  string `json:"forked_from,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	OwnOrdinal  *int64 `json:"own_ordinal,omitempty"`
	HistoryBase bool   `json:"history_base,omitempty"`
}

// CodexRecordID preserves older non-UUID identifiers and normalizes UUIDs
// using the same policy as telemetry ownership.
func CodexRecordID(raw any) string {
	s, _ := raw.(string)
	if len(s) == 36 {
		if id, err := uuid.Parse(s); err == nil {
			return id.String()
		}
	}
	if s == "" || len(s) > 128 || strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || strings.ContainsRune("-_.:", r))
	}) >= 0 {
		return ""
	}
	return s
}

// CodexThreadID also accepts bounded, printable accounting identifiers from
// legacy metadata. Those opaque IDs identify usage, while telemetry requires
// a separately verified UUID or canonical rollout filename.
func CodexThreadID(raw any) string {
	if id := CodexRecordID(raw); id != "" {
		return id
	}
	id, _ := raw.(string)
	if len(id) > 128 || strings.TrimSpace(id) == "" ||
		strings.IndexFunc(id, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	return id
}

func ReadCodexRolloutMeta(payload map[string]any) CodexRolloutMeta {
	m := CodexRolloutMeta{
		Owner: CodexThreadID(payload["id"]), RootThread: CodexThreadID(payload["session_id"]),
		ForkedFrom: CodexThreadID(payload["forked_from_id"]), Role: "root",
	}
	// Some legacy records specify only session_id.
	if m.Owner == "" && (payload["id"] == nil || payload["id"] == "") {
		m.Owner = m.RootThread
	}
	created, _ := payload["timestamp"].(string)
	if len(created) <= 40 {
		m.CreatedAt = created
	}
	if ordinal, ok := payload["subagent_history_start_ordinal"].(float64); ok &&
		ordinal >= 0 && ordinal < 1<<53 && ordinal == float64(int64(ordinal)) {
		n := int64(ordinal)
		m.OwnOrdinal = &n
	}
	_, m.HistoryBase = payload["history_base"].(map[string]any)
	source, _ := payload["source"].(map[string]any)
	subagent, _ := source["subagent"].(map[string]any)
	spawn, isSpawn := subagent["thread_spawn"].(map[string]any)
	direct, nested := CodexThreadID(payload["parent_thread_id"]), CodexThreadID(spawn["parent_thread_id"])
	switch {
	case isSpawn:
		m.Role = "spawn"
	case payload["thread_source"] == "guardian_review" && subagent["other"] == "guardian":
		m.Role = "guardian"
	case source["subagent"] == "review":
		m.Role = "review"
	case source["subagent"] != nil || payload["thread_source"] == "subagent" || payload["thread_source"] == "guardian_review":
		m.Role = "unknown"
	}
	if m.Role == "root" || m.Role == "unknown" || direct != "" && nested != "" && direct != nested {
		return m
	}
	m.Parent = direct
	if m.Parent == "" {
		m.Parent = nested
	}
	if m.Parent == m.Owner {
		m.Parent = ""
	}
	return m
}
