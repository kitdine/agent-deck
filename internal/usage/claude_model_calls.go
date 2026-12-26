package usage

import (
	"bytes"
	"encoding/json"
	"maps"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type claudeModelCallCounts struct {
	Malformed, NonModelCall, NoUsage, UnsupportedSource, Unprovable, Zero, Ambiguous, Candidate int
}

func (c claudeModelCallCounts) ignoredNonUsage() int {
	return c.NonModelCall + c.NoUsage + c.Zero
}

// The scan reports this same count as unsupported and unsupported_usage.
func (c claudeModelCallCounts) unsupportedUsage() int {
	return c.UnsupportedSource + c.Unprovable + c.Ambiguous
}

type claudeModelCallObject map[string]json.RawMessage

func decodeClaudeModelCallObject(raw []byte) claudeModelCallObject {
	var object claudeModelCallObject
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil
	}
	return object
}

func (o claudeModelCallObject) text(key string) string {
	var value string
	_ = json.Unmarshal(o[key], &value)
	return value
}

func (o claudeModelCallObject) object(key string) claudeModelCallObject {
	return decodeClaudeModelCallObject(o[key])
}

type claudeModelCallSent struct {
	model, source, session string
	offset                 int64
	duplicate              bool
}

type claudeModelCallReturn struct {
	came                    claudeModelCallObject
	parent, source, session string
	timestamp, version      string
	offset                  int64
}

// parseClaudeModelCalls reads one capture. Candidate order follows the first
// valid return for each request. The caller supplies the event key and path.
func parseClaudeModelCalls(data []byte, sessionDir string) ([]Event, claudeModelCallCounts) {
	var counts claudeModelCallCounts
	sends := make(map[string]claudeModelCallSent)
	var returns []claudeModelCallReturn
	var offset int64
	for line := range bytes.Lines(data) {
		lineOffset := offset
		offset += int64(len(line))
		record := decodeClaudeModelCallObject(line)
		if record == nil {
			counts.Malformed++
			continue
		}
		attachment := record.object("attachment")
		if record.text("type") != "attachment" || attachment.text("type") != "model_call" {
			counts.NonModelCall++
			continue
		}
		source, session := attachment.text("source"), record.text("sessionId")
		if sent := attachment.object("sent"); sent != nil {
			if id := record.text("uuid"); id != "" {
				_, duplicate := sends[id]
				sends[id] = claudeModelCallSent{sent.text("model"), source, session, lineOffset, duplicate}
			}
		}
		if came := attachment["came"]; came != nil {
			returns = append(returns, claudeModelCallReturn{
				came: decodeClaudeModelCallObject(came), parent: record.text("parentUuid"),
				source: source, session: session, timestamp: record.text("timestamp"),
				version: record.text("version"), offset: lineOffset,
			})
		}
	}

	type requestGroup struct {
		first     Event
		ambiguous bool
	}
	groups := make(map[string]int)
	var ordered []requestGroup
	for _, returned := range returns {
		event, valid := returned.candidate(sends[returned.parent], sessionDir, &counts)
		if !valid {
			continue
		}
		if i, exists := groups[event.EventID]; exists {
			group := &ordered[i]
			firstDay, _, _ := strings.Cut(group.first.EventAt, "T")
			day, _, _ := strings.Cut(event.EventAt, "T")
			if group.first.Model != event.Model || !maps.Equal(group.first.Tokens, event.Tokens) || firstDay != day {
				group.ambiguous = true
			}
			continue
		}
		groups[event.EventID] = len(ordered)
		ordered = append(ordered, requestGroup{first: event})
	}

	var candidates []Event
	for _, group := range ordered {
		if group.ambiguous {
			counts.Ambiguous++
			continue
		}
		candidates = append(candidates, group.first)
	}
	counts.Candidate = len(candidates)
	return candidates, counts
}

func (r claudeModelCallReturn) candidate(sent claudeModelCallSent, sessionDir string, counts *claudeModelCallCounts) (Event, bool) {
	rawUsage := r.came["usage"]
	if rawUsage == nil || bytes.Equal(rawUsage, []byte("null")) {
		counts.NoUsage++
		return Event{}, false
	}
	if r.source != "compact" {
		counts.UnsupportedSource++
		return Event{}, false
	}
	requestID := r.came.text("requestId")
	at, err := time.Parse(time.RFC3339Nano, r.timestamp)
	if sent.duplicate || sent.offset >= r.offset || sent.source != "compact" ||
		r.session == "" || r.session != sessionDir || sent.session != r.session ||
		!bytes.Equal(r.came["isAnswered"], []byte("true")) || requestID == "" ||
		sent.model == "" || sent.model == "<synthetic>" || err != nil {
		counts.Unprovable++
		return Event{}, false
	}

	usage := decodeClaudeModelCallObject(rawUsage)
	tokens := make(map[string]int64, 6)
	factUsage := map[string]any{"service_tier": usage.text("service_tier")}
	if _, present := usage["speed"]; present {
		factUsage["speed"] = usage.text("speed")
	}
	factCreation := make(map[string]any, 2)
	if !readClaudeModelCallTokens(usage, factUsage, tokens, true, claudeModelCallTotals[:]) ||
		!readClaudeModelCallCreation(usage["cache_creation"], factCreation, tokens) {
		counts.Unprovable++
		return Event{}, false
	}
	// The counts are non-negative. Test for zero without adding them.
	if tokens["input_tokens"] == 0 && tokens["output_tokens"] == 0 &&
		tokens["cache_read_tokens"] == 0 && tokens["cache_creation_tokens"] == 0 {
		counts.Zero++
		return Event{}, false
	}

	eventAt := at.UTC().Format(time.RFC3339Nano)
	facts := claudeRequestFacts(factUsage, factCreation, eventAt, r.version)
	facts.Source = "claude_model_call"
	facts.Association = "compact_model_call"
	return Event{
		Client: "claude", SessionID: r.session, EventID: requestID, EventAt: eventAt,
		Model: sent.model, SourceOffset: r.offset, Tokens: tokens, Facts: facts,
	}, true
}

type claudeModelCallTokenField struct{ name, column string }

var claudeModelCallTotals = [...]claudeModelCallTokenField{
	{"input_tokens", "input_tokens"},
	{"output_tokens", "output_tokens"},
	{"cache_read_input_tokens", "cache_read_tokens"},
	{"cache_creation_input_tokens", "cache_creation_tokens"},
}

var claudeModelCallSplits = [...]claudeModelCallTokenField{
	{"ephemeral_5m_input_tokens", "cache_write_5m_tokens"},
	{"ephemeral_1h_input_tokens", "cache_write_1h_tokens"},
}

func readClaudeModelCallCreation(raw json.RawMessage, facts map[string]any, tokens map[string]int64) bool {
	if raw == nil || bytes.Equal(raw, []byte("null")) {
		return true
	}
	creation := decodeClaudeModelCallObject(raw)
	return creation != nil && readClaudeModelCallTokens(creation, facts, tokens, false, claudeModelCallSplits[:])
}

func readClaudeModelCallTokens(raw claudeModelCallObject, facts map[string]any, tokens map[string]int64, required bool, fields []claudeModelCallTokenField) bool {
	for _, field := range fields {
		value, present := raw[field.name]
		if !present && !required {
			continue
		}
		count, valid := claudeModelCallCount(value)
		if !valid {
			return false
		}
		tokens[field.column] = count
		// The shared helper leaves counts outside its exact range unknown.
		facts[field.name] = float64(count)
	}
	return true
}

func claudeModelCallCount(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	text := string(raw)
	if count, err := strconv.ParseInt(text, 10, 64); err == nil {
		return count, count >= 0
	}
	if !strings.ContainsAny(text, ".eE") {
		return 0, false
	}
	// Decimal and exponent notation can also represent exact integers.
	// Validate before converting so a rounded fraction cannot become a count.
	number, ok := new(big.Rat).SetString(text)
	if !ok || number.Sign() < 0 || !number.IsInt() || !number.Num().IsInt64() {
		return 0, false
	}
	return number.Num().Int64(), true
}
