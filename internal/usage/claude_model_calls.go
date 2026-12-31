package usage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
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
// valid return for each request. disputed has every return of the requests
// whose returns disagree, which are no candidates. The caller supplies the
// event key and path.
func parseClaudeModelCalls(data []byte, sessionDir string) (candidates, disputed []Event, counts claudeModelCallCounts) {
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
		returns   []Event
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
			first := group.returns[0]
			group.returns = append(group.returns, event)
			if first.Model != event.Model || !maps.Equal(first.Tokens, event.Tokens) || usageDay(first.EventAt) != usageDay(event.EventAt) {
				group.ambiguous = true
			}
			continue
		}
		groups[event.EventID] = len(ordered)
		ordered = append(ordered, requestGroup{returns: []Event{event}})
	}

	for _, group := range ordered {
		if group.ambiguous {
			counts.Ambiguous++
			disputed = append(disputed, group.returns...)
			continue
		}
		candidates = append(candidates, group.returns[0])
	}
	counts.Candidate = len(candidates)
	return candidates, disputed, counts
}

// usageDay is the UTC day of a stored event time.
func usageDay(eventAt string) string {
	day, _, _ := strings.Cut(eventAt, "T")
	return day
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

// A model call and an assistant message can describe one execution. Only an
// equal request within one session pairs them, and the pair is counted once:
// the message takes over a call with the same measurement, and a call is never
// added beside its message. A different measurement changes nothing and waits
// as pending evidence. A message without a request proves neither, so the one
// of the two that is counted first stays, unless their prompts differ.

// claudeUnnumbered is the evidence of a pending event that may describe the
// same execution as one with an unknown request.
const claudeUnnumbered = "claude-unnumbered"

func isClaudeCall(eventKey string) bool {
	return claudeRequestOwner(eventKey) == claudeCompactOwner
}

// claudeCallKeyRange bounds the keys of all calls of a session.
func claudeCallKeyRange(session string) (from, before string) {
	from = ingest.ClaudeCallKeyPrefix + base64.RawURLEncoding.EncodeToString([]byte(session))
	return from + ":", from + ";" // The next byte.
}

// claudeCallRequest is the request ID a call key was made from.
func claudeCallRequest(eventKey string) string {
	encoded, call := strings.CutPrefix(eventKey, ingest.ClaudeCallKeyPrefix)
	if !call {
		return ""
	}
	_, encoded, _ = strings.Cut(encoded, ":")
	request, _ := base64.RawURLEncoding.DecodeString(encoded)
	return string(request)
}

// diagnose adds what c counted beyond earlier, the counts of the part an
// earlier read already reported.
func (c claudeModelCallCounts) diagnose(r map[string]int, earlier claudeModelCallCounts) {
	unsupported := max(0, c.unsupportedUsage()-earlier.unsupportedUsage())
	r["unsupported"] += unsupported
	r["unsupported_usage"] += unsupported
	r["ignored_non_usage"] += max(0, c.ignoredNonUsage()-earlier.ignoredNonUsage())
	r["malformed"] += max(0, c.Malformed-earlier.Malformed)
}

// captureClaudeModelCalls reduces the complete records of the file at path,
// which discovery lists as <project>/<session>/subagents/model-calls/<name>.
func captureClaudeModelCalls(data []byte, path string) (events, disputed []Event, counts claudeModelCallCounts) {
	session := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
	events, disputed, counts = parseClaudeModelCalls(data, session)
	for _, list := range [][]Event{events, disputed} {
		for i := range list {
			// Both parts come from valid JSON strings and are not empty.
			list[i].Key, _ = ingest.ClaudeCallKey(list[i].SessionID, list[i].EventID)
			list[i].RequestID, list[i].SourcePath = list[i].EventID, path
		}
	}
	return events, disputed, counts
}

// prepareClaudeModelCalls reads a file of model calls. Any change reads all of
// it, because a return can complete a call that was sent before the checkpoint.
func (s *Service) prepareClaudeModelCalls(ctx context.Context, p *preparedSource, coordinator *ingest.Coordinator) error {
	entry := p.entry
	if coordinator != nil {
		coordinator.Skip(entry.Path, ingest.ConsumerUsage)
	}
	checkpoint, err := loadUsageCheckpoint(ctx, s.Store.DB, entry.Path)
	if err != nil {
		return err
	}
	if err := p.captureReplay(ctx, s.Store.DB, checkpoint.session); err != nil {
		return err
	}
	p.checkpoint, p.found = checkpoint, checkpoint.found
	p.forceRebuild = p.forceRebuild || entry.claudeDue
	outdated := p.found && entry.usageRevision().Outdated(checkpoint.parserVersion)
	if p.found && !outdated && !p.forceRebuild && entry.Stable && checkpoint.changed != 0 && checkpoint.changed == entry.ChangedAt &&
		checkpoint.identity == entry.Identity && checkpoint.size == entry.Size && checkpoint.modified == entry.ModifiedAt {
		p.unchanged = true
		return nil
	}
	if p.file, err = s.open(entry.Path); err != nil {
		return ingest.SourceFailure(entry.source(), err)
	}
	reason := readset.Why(p.found, outdated, p.forceRebuild, false, 0)
	body := s.Metrics.MeasureRead(io.NewSectionReader(p.file, 0, entry.Size), ingest.ReadPlain)
	data, err := io.ReadAll(readset.Body(readset.With(ctx, "usage", entry.Path, reason), body, entry.Path, 0, false, false, ""))
	if entry.isClaudeCompanion() && p.found && p.forceRebuild && !entry.commandRebuild {
		entry.claudeHistory.bodyBytes.Add(int64(len(data)))
	}
	if err != nil {
		return err
	}
	file := p.file
	p.readBytes = int64(len(data))
	p.validateCaptured = func() error {
		return ingest.SourceFailure(entry.source(), s.validateSnapshot(entry.Path, file, entry, 0, data, 0, nil))
	}
	if err := p.validateCaptured(); err != nil {
		return err
	}
	records := data[:bytes.LastIndexByte(data, '\n')+1]
	recognition := ingest.NewSourceRecognition(entry.source(), ingest.DomainUsage)
	for line := range bytes.Lines(records) {
		var value map[string]any
		if json.Unmarshal(line, &value) == nil {
			recognition.Observe(value)
		}
	}
	tail := data[len(records):]
	if _, err := recognition.Finish(entry.source(), false, tail); err != nil {
		return err
	}
	p.formatID, p.cursor = entry.format, int64(len(records))
	if len(bytes.TrimSpace(data)) == 0 {
		p.cursor = entry.Size
	}
	digest := func(end int64) (string, error) { return ingest.ExtendPrefixFromSuffix(0, "", nil, data[:end]) }
	intact := p.found && checkpoint.identity == entry.Identity && p.cursor >= checkpoint.cursor
	if intact {
		prefix, err := digest(checkpoint.cursor)
		if err != nil {
			return err
		}
		_, previousDigest, _ := ingest.UnpackPrefix(checkpoint.hash)
		intact = previousDigest != "" && ingest.MatchPrefix(checkpoint.hash, ingest.PrefixProof{Digest: prefix}, false)
	}
	prefix, err := digest(p.cursor)
	if err != nil {
		return err
	}
	p.anchorHash = ingest.PackPrefix(hash(data[max(0, p.cursor-4096):p.cursor]), prefix, p.cursor < entry.Size)
	// The whole file is compared with what it counted before. Nothing is
	// deleted by path: a call it no longer has is detached.
	p.reset, p.sourceMutated = p.found, p.found && !intact
	p.callsReparsed = intact && outdated
	if p.sourceMutated {
		p.r["source_resets"]++
	}
	if p.sourceMutated || outdated || p.found && entry.commandRebuild {
		p.r["replaced"]++
	}
	var counts, earlier claudeModelCallCounts
	p.events, p.disputedCalls, counts = captureClaudeModelCalls(records, entry.Path)
	if intact && !outdated {
		_, _, earlier = captureClaudeModelCalls(data[:checkpoint.cursor], entry.Path)
	}
	counts.diagnose(p.r, earlier)
	p.claudeCaptured = p.events
	p.state = parseState{codexCumulative: map[string]map[string]int64{}, session: claudeCompanionSession(entry.Path)}
	p.thread = sql.NullString{Valid: true}
	return nil
}

// addDisputedCalls compares the disagreeing returns of a request with the call
// that was already counted for it. Without one they count nothing.
func (p *preparedSource) addDisputedCalls(ctx context.Context, tx *sql.Tx) error {
	for _, e := range p.disputedCalls {
		counted, err := usageEventStored(ctx, tx, e.Key)
		if err != nil {
			return err
		}
		if counted {
			p.events = append(p.events, e)
		}
	}
	return nil
}

func usageEventStored(ctx context.Context, q usageQueryer, key string) (stored bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE event_key=?)`, key).Scan(&stored)
	return stored, err
}

type claudeQueryer interface {
	usageQueryer
	ingest.Queryer
}

// claudeSessionHasCalls reports whether a call of session is counted, under
// its own key or under the message that took it over.
func claudeSessionHasCalls(ctx context.Context, q usageQueryer, session string) (found bool, err error) {
	from, before := claudeCallKeyRange(session)
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE event_key>=?1 AND event_key<?2)
	  OR EXISTS(SELECT 1 FROM usage_correction_evidence WHERE client='claude' AND kind='alias' AND evidence_key>=?1 AND evidence_key<?2)`,
		from, before).Scan(&found)
	return found, err
}

// claudeOverlaps finds possible cross-format duplicates without a verified
// request identity. Neither a different model nor different token values
// establish that two producers observed different executions.
func claudeOverlaps(ctx context.Context, q claudeQueryer, e Event) (keys []string, err error) {
	query := `SELECT e.event_key FROM usage_events e WHERE e.client='claude' AND e.session_id=? AND e.event_key NOT GLOB 'claude-call:*'
	  AND NOT EXISTS (SELECT 1 FROM usage_claude_requests r WHERE r.session_id=e.session_id AND r.event_key=e.event_key)
	  ORDER BY 1`
	args := []any{e.SessionID}
	if !isClaudeCall(e.Key) {
		from, before := claudeCallKeyRange(e.SessionID)
		query = `SELECT e.event_key FROM usage_events e WHERE e.client='claude' AND e.session_id=? AND e.event_key IN (
		    SELECT event_key FROM usage_events WHERE event_key>=? AND event_key<?
		    UNION SELECT canonical_key FROM usage_correction_evidence WHERE client='claude' AND kind='alias' AND evidence_key>=? AND evidence_key<?)
		  ORDER BY 1`
		args = []any{e.SessionID, from, before, from, before}
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// newClaudeOverlaps is claudeOverlaps for an event of a publication. An event
// whose request has a holder, or that is counted already, has none.
// withoutCalls remembers the sessions that have no call, which a publication
// of messages does not change.
func newClaudeOverlaps(ctx context.Context, tx *sql.Tx, e Event, holder string, withoutCalls map[string]bool) ([]string, error) {
	call := isClaudeCall(e.Key)
	if e.Client != "claude" || holder != "" || !call && (e.RequestID != "" || withoutCalls[e.SessionID]) {
		return nil, nil
	}
	if !call {
		found, err := claudeSessionHasCalls(ctx, tx, e.SessionID)
		if err != nil || !found {
			withoutCalls[e.SessionID] = true
			return nil, err
		}
	}
	if stored, err := usageEventStored(ctx, tx, e.Key); err != nil || stored {
		return nil, err
	}
	return claudeOverlaps(ctx, tx, e)
}

// correctsClaudeCall reports whether a different reading of a counted call is
// a proven correction: a newer parser read the same committed bytes.
func (p *preparedSource) correctsClaudeCall(e Event, path string, offset int64) bool {
	return p.callsReparsed && path == e.SourcePath && offset == e.SourceOffset && offset < p.checkpoint.cursor
}

// claudeCallCorrection retains the original checkpoint proof alongside the
// exact stored and corrected measurements. The request row survives takeover.
type claudeCallCorrection struct {
	EventKey     string                    `json:"event_key"`
	PrefixDigest string                    `json:"prefix_digest"`
	PrefixEnd    int64                     `json:"prefix_end"`
	SourceOffset int64                     `json:"source_offset"`
	FromRevision int                       `json:"from_revision"`
	ToRevision   int                       `json:"to_revision"`
	Before       store.UsageEvidenceVector `json:"before"`
	After        store.UsageEvidenceVector `json:"after"`
	Delta        map[string]int64          `json:"delta"`
}

const appendClaudeCallCorrectionSQL = `UPDATE usage_claude_requests SET corrections_json=json_insert(corrections_json,'$[#]',json(?))
	  WHERE session_id=? AND request_digest=? AND event_key=?`

func (p *preparedSource) recordClaudeCallCorrection(ctx context.Context, tx ingestionExecutor, e Event, before store.UsageEvidenceVector) error {
	after := replayUsageVector(e)
	_, prefix, _ := ingest.UnpackPrefix(p.checkpoint.hash)
	digest, _, _ := strings.Cut(prefix, ".")
	proof, err := json.Marshal(claudeCallCorrection{
		EventKey: e.Key, PrefixDigest: digest, PrefixEnd: p.checkpoint.cursor, SourceOffset: e.SourceOffset,
		FromRevision: p.checkpoint.parserVersion, ToRevision: p.entry.usageRevision().Current,
		Before: before, After: after,
		Delta: map[string]int64{
			"input_tokens": after.Input - before.Input, "cached_input_tokens": after.CachedInput - before.CachedInput,
			"output_tokens": after.Output - before.Output, "cache_read_tokens": after.Read - before.Read,
			"cache_creation_tokens": after.Creation - before.Creation, "cache_write_tokens": after.Write - before.Write,
			"cache_write_5m_tokens": after.Write5m - before.Write5m, "cache_write_1h_tokens": after.Write1h - before.Write1h,
		},
	})
	if err != nil {
		return err
	}
	if err := registerClaudeRequest(ctx, tx, e); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, appendClaudeCallCorrectionSQL, string(proof), e.SessionID, claudeRequestDigest(e.RequestID), e.Key)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return err
	} else if changed != 1 {
		return fmt.Errorf("record model call correction: %w", store.ErrUsageEvidenceChanged)
	}
	return nil
}

// takeOverClaudeCall lets message, which was just stored, count the request in
// place of call. The transaction that decided it checks both again here: the
// call must still count the same usage in the session of the message. What the
// call was known by stays associated with the message.
func takeOverClaudeCall(ctx context.Context, tx *sql.Tx, message Event, call string) error {
	for _, step := range []struct {
		query string
		args  []any
		one   bool
	}{
		{`INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family)
		  SELECT 'claude','alias',c.event_key,c.session_id,c.source_offset,c.source_offset+1,c.source_path,m.event_key,'claude-call'
		  FROM usage_events c JOIN usage_events m ON m.event_key=?2 AND m.client=c.client AND m.session_id=c.session_id
		  LEFT JOIN usage_request_facts cf ON cf.event_key=c.event_key
		  LEFT JOIN usage_request_facts mf ON mf.event_key=m.event_key
		    WHERE json_extract(mf.facts_json,'$.cache_write_5m_tokens') IS json_extract(cf.facts_json,'$.cache_write_5m_tokens')
		    AND json_extract(mf.facts_json,'$.cache_write_1h_tokens') IS json_extract(cf.facts_json,'$.cache_write_1h_tokens')
		    AND (m.model,m.input_tokens,m.cached_input_tokens,m.output_tokens,m.cache_read_tokens,m.cache_creation_tokens,
		      m.cache_write_5m_tokens,m.cache_write_1h_tokens,m.cache_write_tokens)
		     =(c.model,c.input_tokens,c.cached_input_tokens,c.output_tokens,c.cache_read_tokens,c.cache_creation_tokens,
		      c.cache_write_5m_tokens,c.cache_write_1h_tokens,c.cache_write_tokens)
		  AND c.event_key=?1 AND c.client='claude' AND c.event_key GLOB 'claude-call:*'`, []any{call, message.Key}, true},
		{`DELETE FROM usage_correction_evidence WHERE client='claude' AND (kind='alias' AND evidence_key=?2 OR kind='detached' AND evidence_key=?1)`,
			[]any{call, message.Key}, false},
		{`UPDATE usage_correction_evidence SET canonical_key=?2 WHERE client='claude' AND kind='alias' AND canonical_key=?1`, []any{call, message.Key}, false},
		{`UPDATE usage_claude_requests SET owner='assistant',event_key=?2 WHERE session_id=?3 AND event_key=?1`,
			[]any{call, message.Key, message.SessionID}, false},
		{`INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id) SELECT ?2,run_id FROM usage_run_bindings WHERE event_key=?1`,
			[]any{call, message.Key}, false},
		// Its request facts and run binding go with it.
		{`DELETE FROM usage_events WHERE event_key=?`, []any{call}, true},
	} {
		result, err := tx.ExecContext(ctx, step.query, step.args...)
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if step.one && changed != 1 {
			return fmt.Errorf("take over a counted model call: %w", store.ErrUsageEvidenceChanged)
		}
	}
	return nil
}

// noteUncoveredCall reports, once for each event, a call and a message whose
// relation is not proven.
func noteUncoveredCall(ctx context.Context, tx *sql.Tx, replay *preparedSource, pending store.PendingUsageEvidence, r map[string]int) error {
	if !isClaudeCall(pending.CandidateKey) && !slices.ContainsFunc(pending.OldKeys, isClaudeCall) && pending.SourceEvidence != claudeUnnumbered ||
		slices.ContainsFunc(replay.disputedCalls, func(e Event) bool { return e.Key == pending.CandidateKey }) {
		return nil
	}
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence WHERE client='claude' AND kind='pending' AND candidate_key=?)`,
		pending.CandidateKey).Scan(&known); err != nil || known {
		return err
	}
	r["unsupported"]++
	r["unsupported_usage"]++
	return nil
}

// dueClaudeCalls returns the sources with a pending event whose relation to a
// call, or to the message of a call, was decided since. Reading the source once
// more settles it. An event that is still open names no source, so it is not
// read again for nothing.
func dueClaudeCalls(ctx context.Context, q interface {
	claudeQueryer
	ingestionExecutor
}) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT source_path,candidate_key,candidate_json FROM usage_correction_evidence
	  WHERE client='claude' AND kind='pending' AND source_evidence NOT GLOB ?
	    AND (candidate_key GLOB 'claude-call:*' OR source_evidence=? OR EXISTS(SELECT 1 FROM json_each(old_keys) WHERE value GLOB 'claude-call:*'))`,
		claudeUnread+"*", claudeUnnumbered)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var waiting []Event
	for rows.Next() {
		e := Event{Client: "claude"}
		var raw string
		var v store.UsageEvidenceVector
		if err := rows.Scan(&e.SourcePath, &e.Key, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, fmt.Errorf("decode pending usage vector: %w", err)
		}
		e.SessionID, e.Model, e.EventAt, e.RequestID = v.Session, v.Model, v.EventAt, claudeCallRequest(e.Key)
		e.Tokens = map[string]int64{"input_tokens": v.Input, "cached_input_tokens": v.CachedInput, "output_tokens": v.Output,
			"cache_read_tokens": v.Read, "cache_creation_tokens": v.Creation, "cache_write_5m_tokens": v.Write5m,
			"cache_write_1h_tokens": v.Write1h, "cache_write_tokens": v.Write}
		e.Facts = &RequestFacts{}
		if v.ClaudeCacheSplit&claudeCacheSplit5m != 0 {
			e.Facts.CacheWrite5m = &v.Write5m
		}
		if v.ClaudeCacheSplit&claudeCacheSplit1h != 0 {
			e.Facts.CacheWrite1h = &v.Write1h
		}
		waiting = append(waiting, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	due := make(map[string]bool)
	for _, e := range waiting {
		if !due[e.SourcePath] {
			if due[e.SourcePath], err = claudeCallSettled(ctx, q, e); err != nil {
				return nil, err
			}
		}
	}
	return due, nil
}

// claudeCallSettled reports whether a pending event would no longer wait.
func claudeCallSettled(ctx context.Context, q interface {
	claudeQueryer
	ingestionExecutor
}, e Event) (bool, error) {
	var held store.UsageEvidenceVector
	err := q.QueryRowContext(ctx, `SELECT `+claudeVectorColumns+` FROM usage_events e WHERE e.event_key=?`, e.Key).Scan(claudeVectorTargets(&held)...)
	if err == nil {
		// Its own key is counted. Only equal counts end the dispute.
		next, err := claudeRequestVector(e)
		next.Session, held.EventAt = "", usageDay(held.EventAt)
		return held == next, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	holder, same, err := claudeRequestHolder(ctx, q, e)
	if err != nil || holder != "" {
		return same, err
	}
	overlaps, err := claudeOverlaps(ctx, q, e)
	return len(overlaps) == 0, err
}

// The watch checkpoint of the usage domain. What the inventory of the files does
// not tell has its own parts: the Antigravity roots, and the databases, which a
// scan can leave unread. A watch compares the parts joined in this order.
const (
	WatchFingerprint            = "watch.fingerprint.usage"
	AntigravityWatchFingerprint = "watch.fingerprint.usage.antigravity"
	OpenCodeWatchFingerprint    = "watch.fingerprint.usage.opencode"
)

// settleFingerprint records that a finished round needs no other one until a
// source changes. A pending event that can be decided now does need one.
func (s *Service) settleFingerprint(ctx context.Context, inventory Inventory) error {
	due, err := dueClaudeCalls(ctx, s.Store.DB)
	if err != nil {
		return err
	}
	for _, entry := range inventory.Entries {
		if due[entry.Path] {
			return nil
		}
	}
	settled := map[string]string{WatchFingerprint: inventory.Fingerprint}
	maps.Copy(settled, s.WatchParts)
	return s.Store.SettleCheckpoint(ctx, settled)
}
