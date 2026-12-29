package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

type Verdict int

const (
	Undecided Verdict = iota
	Recognized
	Empty
	Unrecognized
)

// StructuralEvidence holds one borrowed record. Never retain its payload in
// the accumulator, including when the first matching line comes very late.
type StructuralEvidence struct {
	Value                  map[string]any
	NativeRecord           bool
	Complete, EOF, Pending bool
}

func (e StructuralEvidence) otherwise() Verdict {
	if !e.EOF || e.Pending {
		return Undecided
	}
	if !e.Complete {
		return Empty
	}
	return Unrecognized
}

func nonempty(v any) bool { s, _ := v.(string); return strings.TrimSpace(s) != "" }

func recognizeCodex(e StructuralEvidence) Verdict {
	p, _ := e.Value["payload"].(map[string]any)
	switch e.Value["type"] {
	case "session_meta":
		if nonempty(p["id"]) || nonempty(p["session_id"]) {
			return Recognized
		}
	case "event_msg":
		switch p["type"] {
		case "task_started", "task_complete", "turn_aborted", "token_count", "thread_settings_applied", "user_message", "agent_message", "agent_reasoning", "agent_reasoning_raw_content", "context_compacted", "exec_command_begin", "exec_command_end", "error", "warning":
			return Recognized
		}
	case "response_item":
		// The document, signal and tool parsers also accept a nested item.
		item := p
		if nested, ok := p["item"].(map[string]any); ok {
			item = nested
		}
		switch item["type"] {
		case "message", "reasoning", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output", "mcp_tool_call", "mcp_tool_call_output", "web_search_call", "web_search_call_output", "computer_call", "computer_call_output", "compaction", "image_generation_call":
			return Recognized
		}
	case "visible_user_prompt", "visible_assistant_final":
		if nonempty(e.Value["session_id"]) && nonempty(p["text"]) {
			return Recognized
		}
	case "turn_context":
		if nonempty(p["turn_id"]) || nonempty(p["model"]) {
			return Recognized
		}
	}
	return e.otherwise()
}

func recognizeClaude(e StructuralEvidence) Verdict {
	v := e.Value
	msg, _ := v["message"].(map[string]any)
	switch v["type"] {
	case "assistant", "user":
		if msg["role"] == "assistant" || msg["role"] == "user" {
			return Recognized
		}
		switch msg["content"].(type) {
		case string, []any:
			return Recognized
		}
	case "custom-title":
		if nonempty(v["customTitle"]) {
			return Recognized
		}
	case "file-history-snapshot":
		if _, ok := v["snapshot"].(map[string]any); ok {
			return Recognized
		}
	case "queue-operation":
		if nonempty(v["operation"]) {
			return Recognized
		}
	case "summary":
		if nonempty(v["summary"]) {
			return Recognized
		}
	case "system", "progress":
		if nonempty(v["sessionId"]) && (nonempty(v["subtype"]) || v["data"] != nil) {
			return Recognized
		}
	}
	if v["type"] != "assistant" {
		return e.otherwise()
	}
	usage, _ := msg["usage"].(map[string]any)
	for _, key := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
		if n, ok := usage[key].(float64); ok && n >= 0 {
			return Recognized
		}
	}
	return e.otherwise()
}

func recognizeAntigravity(e StructuralEvidence) Verdict {
	if e.NativeRecord {
		return Recognized
	}
	return e.otherwise()
}

// recognizeClaudeModelCalls accepts any record of a model call. Which calls
// count is decided by the usage reader.
func recognizeClaudeModelCalls(e StructuralEvidence) Verdict {
	attachment, _ := e.Value["attachment"].(map[string]any)
	if e.Value["type"] == "attachment" && attachment["type"] == "model_call" {
		return Recognized
	}
	return e.otherwise()
}

func fileKind(client string) sourceid.Kind {
	if client == Antigravity {
		return sourceid.Conversation
	}
	return sourceid.Transcript
}

// sourceKind is the kind of the formats src can hold.
func (r *Registry) sourceKind(src Source) sourceid.Kind {
	if format, ok := r.Format(src.Format); ok {
		return format.Kind
	}
	return fileKind(src.Client)
}

func (r *Registry) recognitionKey(src Source, domain Domain) string {
	client, kind := src.Client, r.sourceKind(src)
	var parts []string
	for _, f := range r.formats {
		if string(f.Client) == client && f.Kind == kind && f.Serves(domain) {
			rev := f.Revisions[domain]
			parts = append(parts, fmt.Sprintf("%q:%d:%d:%d:%d", f.ID, f.RecognizerVersion, len(parts), rev.Current, rev.CompatibleSince))
		}
	}
	sort.Strings(parts)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q:%q", client, kind, domain, parts))))
}

// Recognition folds complete records as the decoder delivers them. A batch
// boundary is never EOF. Once the highest priority format wins, later records
// cost no further probes.
type Recognition struct {
	client   string
	kind     sourceid.Kind
	domain   Domain
	registry *Registry
	complete bool
	match    string
}

func NewRecognition(client string, domain Domain) Recognition {
	return NewSourceRecognition(Source{Client: client}, domain)
}

// NewSourceRecognition probes only the formats of the kind discovery gave src.
func NewSourceRecognition(src Source, domain Domain) Recognition {
	registry := DefaultRegistry()
	return Recognition{client: src.Client, kind: registry.sourceKind(src), domain: domain, registry: registry}
}

func (r *Recognition) Observe(v map[string]any) {
	r.observe(StructuralEvidence{Value: v, Complete: true})
}

func (r *Recognition) observe(e StructuralEvidence) {
	r.complete = r.complete || e.Complete
	for _, f := range r.registry.formats {
		if f.ID == r.match {
			break
		}
		if string(f.Client) == r.client && f.Kind == r.kind && f.Serves(r.domain) && f.Recognize != nil && f.Recognize(e) == Recognized {
			r.match = f.ID
			break
		}
	}
}

func (r Recognition) Finish(src Source, prefix bool, tail []byte) (string, error) {
	end := StructuralEvidence{EOF: true, Complete: r.complete, Pending: len(bytes.Trim(tail, " \t\r\n")) != 0}
	if r.match != "" || prefix || end.otherwise() != Unrecognized {
		return r.match, nil
	}
	return "", &SourceReadError{Path: src.Path, Client: src.Client, Reason: ReasonSourceFormatUnrecognized, Remembered: true, Err: formatFailure{r.domain}}
}

// FinishAppend checks the whole source when a suffix that ends the source
// says nothing of its own and the prefix has no format ID. That prefix can be
// blank, unknown, or recognized by an older checkpoint, so neither accepting
// nor refusing the suffix alone gives the verdict of a whole read. Re-probing
// structural evidence must never feed the old records into either reducer.
func (r Recognition) FinishAppend(ctx context.Context, src Source, prior int64, formatID string, tail []byte) (string, error) {
	id, err := r.Finish(src, prior > 0 && formatID != "", tail)
	pending := len(bytes.Trim(tail, " \t\r\n")) != 0
	if prior <= 0 || err == nil && (id != "" || formatID != "" || pending) {
		return id, err
	}
	full := NewRecognition(src.Client, r.domain)
	_, readErr := ReadRollout(readset.With(ctx, string(r.domain), src.Path, readset.Why(true, false, false, true, 0)), src, func(path string) (io.ReadCloser, error) { return os.Open(path) }, 0, nil, nil, func(record Record) {
		if !record.Malformed {
			full.Observe(record.Value)
		}
	})
	if readErr != nil {
		return "", SourceFailure(src, readErr)
	}
	return full.Finish(src, false, tail)
}

type formatFailure struct{ domain Domain }

func (formatFailure) Error() string { return ReasonSourceFormatUnrecognized }

func (c AntigravityCapture) Recognize(src Source, domain Domain) (string, error) {
	r := NewRecognition(src.Client, domain)
	r.observe(StructuralEvidence{NativeRecord: c.ProofChange.Recognized, Complete: c.unknownRecord})
	return r.Finish(src, c.pendingRecord, nil)
}

// Undecided reports a read without any native record whose unfinished tail
// may still become one.
func (c AntigravityCapture) Undecided() bool {
	return c.pendingRecord && !c.ProofChange.Recognized
}

// HasRecord excludes blank lines and unfinished tails.
func (r Recognition) HasRecord() bool { return r.complete }
