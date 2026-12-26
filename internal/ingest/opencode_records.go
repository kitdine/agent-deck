package ingest

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

type OpenCodeCountState uint8

const (
	OpenCodeCountMissing OpenCodeCountState = iota
	OpenCodeCountNull
	OpenCodeCountInvalid
	OpenCodeCountKnown
)

// OpenCodeCount distinguishes a measured zero from a missing or invalid column.
type OpenCodeCount struct {
	State OpenCodeCountState
	Value int64 // meaningful only if State is OpenCodeCountKnown
}

// OpenCodeTokens preserves the five native columns. Output excludes Reasoning.
type OpenCodeTokens struct {
	Input, Output, Reasoning, CacheRead, CacheWrite OpenCodeCount
}

type OpenCodeModel struct {
	ProviderID, ModelID string
}

type OpenCodeMessageState string

const (
	OpenCodeAttributed         OpenCodeMessageState = "attributed"
	OpenCodePendingCompletion  OpenCodeMessageState = "pending_completion"
	OpenCodeNoTokenEvidence    OpenCodeMessageState = "no_token_evidence"
	OpenCodeMissingAttribution OpenCodeMessageState = "missing_attribution"
	OpenCodeUnsupportedMessage OpenCodeMessageState = "unsupported_message"
	OpenCodeInherited          OpenCodeMessageState = "inherited"
	OpenCodeUnresolvedFork     OpenCodeMessageState = "unresolved_fork"
)

// OpenCodeMessage is an observed row, not a persistence action. Only
// OpenCodeAttributed rows qualify for current attributed detail.
type OpenCodeMessage struct {
	ID, Kind string
	Model    OpenCodeModel
	Tokens   OpenCodeTokens
	State    OpenCodeMessageState
	Failed   bool
	At       time.Time // UTC; zero if no reliable event date
}

type OpenCodeCombinedTokens struct {
	Input, Output, CacheRead, CacheWrite int64
}

// CombinedTokens admits only attributable, dated messages with the supported
// disjoint token shape. Output folds in reasoning once. No cache TTL is inferred.
func (m OpenCodeMessage) CombinedTokens() (OpenCodeCombinedTokens, bool) {
	if m.State != OpenCodeAttributed || m.At.IsZero() {
		return OpenCodeCombinedTokens{}, false
	}
	var total int64
	for _, count := range m.Tokens.counts() {
		if count.State != OpenCodeCountKnown || count.Value < 0 || count.Value > math.MaxInt64-total {
			return OpenCodeCombinedTokens{}, false
		}
		total += count.Value
	}
	return OpenCodeCombinedTokens{
		Input: m.Tokens.Input.Value, Output: m.Tokens.Output.Value + m.Tokens.Reasoning.Value,
		CacheRead: m.Tokens.CacheRead.Value, CacheWrite: m.Tokens.CacheWrite.Value,
	}, true
}

type OpenCodeSessionRecords struct {
	SessionID, ProjectID, ProjectLabel string // native IDs; empty project means no proven relationship
	Cumulative                         OpenCodeTokens
	Messages                           []OpenCodeMessage
}

// DecodeOpenCodeRecords interprets one member read by LogicalSnapshot.Read.
// readParent must look up a usage mark in the same complete enumeration and
// read from that snapshot, returning false only when the mark is absent.
// Keep the original Prepared for revalidation. No result implies withdrawal.
func DecodeOpenCodeRecords(ctx context.Context, capture ContainerCapture, prepared Prepared,
	readParent func(context.Context, sourceid.Key) (Prepared, bool, error),
) (OpenCodeSessionRecords, error) {
	if err := ctx.Err(); err != nil {
		return OpenCodeSessionRecords{}, err
	}
	if capture.FormatID != FormatOpenCodeSQLite || capture.FormatRevision != openCodeRevision {
		return OpenCodeSessionRecords{}, ErrOpenCodeUnsupportedSchema
	}
	project, session, messages, err := openCodeMemberRows(capture, prepared)
	if err != nil {
		return OpenCodeSessionRecords{}, err
	}
	result := OpenCodeSessionRecords{
		SessionID: openCodeText(session, "id"), Cumulative: decodeOpenCodeTokens(session),
	}
	if id := openCodeText(session, "project_id"); id != "" && id == openCodeText(project, "id") {
		result.ProjectID = id
		result.ProjectLabel = openCodeText(project, "name")
		if strings.TrimSpace(result.ProjectLabel) == "" {
			result.ProjectLabel = id
		}
	}
	fork, err := openCodeFork(ctx, capture, session, readParent)
	if err != nil {
		return OpenCodeSessionRecords{}, err
	}
	for _, record := range messages {
		if err := ctx.Err(); err != nil {
			return OpenCodeSessionRecords{}, err
		}
		if openCodeText(record.Value, "row") != "message" ||
			openCodeText(record.Value, "session_id") != result.SessionID || openCodeText(record.Value, "id") == "" {
			return OpenCodeSessionRecords{}, ErrPlanMismatch
		}
		if message, include := decodeOpenCodeMessage(record.Value, fork); include {
			result.Messages = append(result.Messages, message)
		}
	}
	return result, ctx.Err()
}

func openCodeMemberRows(capture ContainerCapture, prepared Prepared) (project, session map[string]any, messages []Record, err error) {
	mark := prepared.Mark
	if capture.Client != sourceid.OpenCode || mark.Domain != DomainUsage || mark.Lineage != capture.Lineage ||
		mark.Generation == "" || mark.Generation != capture.Generation ||
		mark.CapturedToken == "" || mark.CapturedToken != prepared.VerifiedToken {
		return nil, nil, nil, ErrPlanMismatch
	}
	rows := prepared.Records
	if len(rows) > 0 && openCodeText(rows[0].Value, "row") == "project" {
		project, rows = rows[0].Value, rows[1:]
	}
	if len(rows) == 0 || openCodeText(rows[0].Value, "row") != "session" {
		return nil, nil, nil, ErrPlanMismatch
	}
	session = rows[0].Value
	key, err := OpenCodeSessionKey(mark.Lineage, openCodeText(session, "id"))
	if err != nil || mark.Key != key {
		return nil, nil, nil, ErrPlanMismatch
	}
	return project, session, rows[1:], nil
}

func openCodeText(row map[string]any, key string) string {
	value, _ := row[key].(string)
	return value
}

func openCodeCount(row map[string]any, key string) OpenCodeCount {
	if value, present := row[key]; present {
		if n, ok := value.(int64); ok && n >= 0 {
			return OpenCodeCount{State: OpenCodeCountKnown, Value: n}
		}
		return OpenCodeCount{State: OpenCodeCountInvalid}
	}
	if row[key+"_invalid"] == true {
		return OpenCodeCount{State: OpenCodeCountInvalid}
	}
	if row[key+"_null"] == true {
		return OpenCodeCount{State: OpenCodeCountNull}
	}
	return OpenCodeCount{}
}

func decodeOpenCodeTokens(row map[string]any) OpenCodeTokens {
	return OpenCodeTokens{
		Input: openCodeCount(row, "input"), Output: openCodeCount(row, "output"),
		Reasoning: openCodeCount(row, "reasoning"), CacheRead: openCodeCount(row, "cache_read"),
		CacheWrite: openCodeCount(row, "cache_write"),
	}
}

func (t OpenCodeTokens) counts() [5]OpenCodeCount {
	return [5]OpenCodeCount{t.Input, t.Output, t.Reasoning, t.CacheRead, t.CacheWrite}
}

func decodeOpenCodeMessage(row map[string]any, fork openCodeForkProof) (OpenCodeMessage, bool) {
	m := OpenCodeMessage{
		ID: openCodeText(row, "id"), Kind: openCodeText(row, "type"),
		Model:  OpenCodeModel{ProviderID: openCodeText(row, "provider_id"), ModelID: openCodeText(row, "model_id")},
		Tokens: decodeOpenCodeTokens(row),
	}
	hasKnown := false
	for _, count := range m.Tokens.counts() {
		hasKnown = hasKnown || count.State == OpenCodeCountKnown
	}
	switch m.Kind {
	case "user", "synthetic", "system", "skill", "agent-switched", "model-switched", "location-switched", "shell", "idle":
		return OpenCodeMessage{}, false
	case "assistant", "compaction":
	default:
		m.State = OpenCodeUnsupportedMessage
		return m, true
	}
	if state := fork.classify(m.ID, openCodeCount(row, "seq")); state != "" {
		m.State = state
		return m, true
	}
	m.State = OpenCodeUnsupportedMessage
	switch m.Kind {
	case "assistant":
		m.Failed = openCodeText(row, "finish") == "error" || openCodeText(row, "error_type") != ""
		completed := openCodeCount(row, "time_completed")
		switch completed.State {
		case OpenCodeCountMissing, OpenCodeCountNull:
			m.State = OpenCodePendingCompletion
			return m, true
		case OpenCodeCountInvalid:
			return m, true
		}
		at := time.UnixMilli(completed.Value).UTC()
		if at.Year() > 9999 {
			return m, true
		}
		m.At = at
	case "compaction":
		switch openCodeText(row, "status") {
		case "running":
			m.State = OpenCodePendingCompletion
			return m, true
		case "completed":
			// The supported writer can carry the running row's time.created
			// forward and projects no terminal event timestamp for compaction.
		case "failed":
			// v2.4.6 and v2.6.3 do not project a model on failed compactions.
			m.Failed = true
		default:
			return m, true
		}
	}
	switch {
	case !hasKnown:
		m.State = OpenCodeNoTokenEvidence
	case (m.Kind == "compaction" && m.Failed) || strings.TrimSpace(m.Model.ProviderID) == "" || strings.TrimSpace(m.Model.ModelID) == "":
		m.State = OpenCodeMissingAttribution
	default:
		m.State = OpenCodeAttributed
	}
	return m, true
}

type openCodeForkProof struct {
	forked, known, before bool
	parentPresent         bool
	boundary, copied      int64
}

func openCodeFork(ctx context.Context, capture ContainerCapture, session map[string]any,
	readParent func(context.Context, sourceid.Key) (Prepared, bool, error),
) (openCodeForkProof, error) {
	if session["fork_session_id_null"] == true && session["fork_boundary_type"] == nil &&
		session["fork_boundary_id"] == nil && session["fork_boundary_type_invalid"] == nil &&
		session["fork_boundary_id_invalid"] == nil && session["fork_boundary_type_null"] == nil &&
		session["fork_boundary_id_null"] == nil {
		return openCodeForkProof{}, nil
	}
	fork := openCodeForkProof{forked: true, copied: -1}
	parentID := openCodeText(session, "fork_session_id")
	boundaryID := openCodeText(session, "fork_boundary_id")
	kind := openCodeText(session, "fork_boundary_type")
	if parentID == "" || parentID == openCodeText(session, "id") || boundaryID == "" ||
		(kind != "before" && kind != "through") || readParent == nil {
		return fork, nil
	}
	key, err := OpenCodeSessionKey(capture.Lineage, parentID)
	if err != nil {
		return fork, nil
	}
	prepared, found, err := readParent(ctx, key)
	if err != nil || !found {
		return fork, err
	}
	_, _, rows, err := openCodeMemberRows(capture, prepared)
	if err != nil || prepared.Mark.Key != key {
		return fork, ErrPlanMismatch
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return fork, err
		}
		if openCodeText(row.Value, "id") == boundaryID && openCodeText(row.Value, "session_id") == parentID {
			if seq := openCodeCount(row.Value, "seq"); seq.State == OpenCodeCountKnown {
				fork.known, fork.before, fork.boundary = true, kind == "before", seq.Value
			}
			break
		}
	}
	if fork.known && fork.before {
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return fork, err
			}
			if seq := openCodeCount(row.Value, "seq"); seq.State == OpenCodeCountKnown && seq.Value < fork.boundary {
				fork.copied = max(fork.copied, seq.Value)
			}
		}
	}
	return fork, nil
}

// Native allocators use msg_ plus a 26-character identifier. The fork
// projector preserves the parent sequence but appends "_<seq>" to that form.
var openCodeNativeMessageID = regexp.MustCompile(`^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$`)

func (f openCodeForkProof) classify(id string, seq OpenCodeCount) OpenCodeMessageState {
	if !f.forked {
		return ""
	}
	if !f.known || seq.State != OpenCodeCountKnown {
		return OpenCodeUnresolvedFork
	}
	if !f.before {
		if seq.Value <= f.boundary {
			return OpenCodeInherited
		}
		return ""
	}
	if seq.Value >= f.boundary {
		return ""
	}
	if seq.Value <= f.copied {
		return OpenCodeInherited
	}
	// For "before", the writer reserves the last existing sequence below
	// the boundary, not necessarily boundary-1. In this gap, only known
	// native ID shapes can distinguish an independent row from a copy
	// whose original is no longer visible.
	if base, ok := strings.CutSuffix(id, "_"+strconv.FormatInt(seq.Value, 10)); ok && openCodeNativeMessageID.MatchString(base) {
		return OpenCodeInherited
	}
	if openCodeNativeMessageID.MatchString(id) {
		return ""
	}
	return OpenCodeUnresolvedFork
}

// readForkProof reads only the named boundary and its actual predecessor.
// No matching row is unresolved evidence. SQL failure invalidates the read.
func readForkProof(ctx context.Context, tx *sql.Tx, session map[string]any, capture ContainerCapture) (openCodeForkProof, error) {
	proof, err := openCodeFork(ctx, capture, session, nil)
	if err != nil || !proof.forked {
		return proof, err
	}
	parent, boundary, kind := openCodeText(session, "fork_session_id"), openCodeText(session, "fork_boundary_id"), openCodeText(session, "fork_boundary_type")
	if parent == "" || parent == openCodeText(session, "id") || boundary == "" || (kind != "before" && kind != "through") {
		return proof, nil
	}
	if _, err := OpenCodeSessionKey(capture.Lineage, parent); err != nil {
		return proof, nil
	}
	var seq sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT m.seq,CASE WHEN ?3='before' THEN coalesce((SELECT max(seq) FROM session_message
 WHERE session_id=m.session_id AND typeof(seq)='integer' AND seq>=0 AND seq<m.seq),-1) ELSE -1 END
 FROM session_v2 s LEFT JOIN session_message m ON m.session_id=s.id AND m.id=?2 AND typeof(m.seq)='integer' AND m.seq>=0
 WHERE s.id=?1`, parent, boundary, kind).Scan(&seq, &proof.copied)
	if errors.Is(err, sql.ErrNoRows) {
		return proof, nil
	}
	if err != nil {
		return proof, err
	}
	proof.parentPresent = true
	proof.known, proof.boundary, proof.before = seq.Valid, seq.Int64, kind == "before"
	return proof, nil
}
