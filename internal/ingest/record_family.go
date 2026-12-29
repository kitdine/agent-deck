package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

// KeyStability says whether a record family keeps its key across offsets,
// copies and rereads of the same execution.
type KeyStability int

const (
	KeyUnknown KeyStability = iota
	StableKey
	// DriftingKey may change when the source changes, as the legacy Codex
	// cumulative hash does; a changed key alone proves nothing.
	DriftingKey
)

// FactIdentity is the redacted identity of one committed or candidate usage
// record: no source text, path detail or credential.
type FactIdentity struct {
	Client   sourceid.Client
	FormatID string
	EventKey string
	// Session is the accounting session; Thread is the canonical execution.
	Session, Thread string
	// NativeID is a native request, response, step or row identity, if any.
	NativeID string
	// Range is a proven bounded range of the execution, if any.
	Range string
}

// ExecutionLocator is the normalizable execution position of a record.
type ExecutionLocator struct {
	Client          sourceid.Client
	Thread, Session string
	Range, NativeID string
}

// RecordFamily is the family a format assigns to one record.
type RecordFamily struct {
	Name      string
	Stability KeyStability
	Locator   ExecutionLocator
}

// EvidenceRef is a typed reference to verified bounded evidence: a digest,
// never the evidence text itself.
type EvidenceRef struct {
	Kind   string
	Digest string
}

// UsageEvidence is the verified finite input a comparison may use.
type UsageEvidence struct {
	Refs []EvidenceRef
}

// RelationKind is what a comparison proved about two records.
type RelationKind int

const (
	Unproven RelationKind = iota
	SameExecution
	Independent
)

// UsageRelation is a comparison result with its evidence reference.
type UsageRelation struct {
	Kind        RelationKind
	EvidenceRef string
}

func locatorOf(fact FactIdentity) ExecutionLocator {
	return ExecutionLocator{Client: fact.Client, Thread: fact.Thread, Session: fact.Session, Range: fact.Range, NativeID: fact.NativeID}
}

func codexUsageFamily(fact FactIdentity) RecordFamily {
	switch {
	case strings.HasPrefix(fact.EventKey, "codex:response:"):
		return RecordFamily{Name: "codex-response", Stability: StableKey, Locator: locatorOf(fact)}
	case strings.HasPrefix(fact.EventKey, "codex:"):
		return RecordFamily{Name: "codex-legacy", Stability: DriftingKey, Locator: locatorOf(fact)}
	}
	return RecordFamily{}
}

// ClaudeCallKeyPrefix is the record namespace of Claude model calls. It is
// apart from "claude:" because a message ID may itself contain a colon.
const ClaudeCallKeyPrefix = "claude-call:"

// ClaudeCallKey is the record key of one Claude model call. Every reader and
// writer of such a key uses it, so that they agree byte for byte. It reports
// false for an empty or invalid session or request ID.
func ClaudeCallKey(sessionID, requestID string) (string, bool) {
	if sessionID == "" || requestID == "" || !utf8.ValidString(sessionID) || !utf8.ValidString(requestID) {
		return "", false
	}
	encode := base64.RawURLEncoding.EncodeToString
	return ClaudeCallKeyPrefix + encode([]byte(sessionID)) + ":" + encode([]byte(requestID)), true
}

func claudeUsageFamily(fact FactIdentity) RecordFamily {
	switch {
	case strings.HasPrefix(fact.EventKey, ClaudeCallKeyPrefix):
		return RecordFamily{Name: "claude-call", Stability: StableKey, Locator: locatorOf(fact)}
	case strings.HasPrefix(fact.EventKey, "claude:"):
		return RecordFamily{Name: "claude-message", Stability: StableKey, Locator: locatorOf(fact)}
	}
	return RecordFamily{}
}

func antigravityUsageFamily(fact FactIdentity) RecordFamily {
	if len(fact.EventKey) == sha256.Size*2 && strings.ToLower(fact.EventKey) == fact.EventKey {
		if _, err := hex.DecodeString(fact.EventKey); err == nil {
			return RecordFamily{Name: "antigravity-step", Stability: StableKey, Locator: locatorOf(fact)}
		}
	}
	return RecordFamily{}
}

// UsageFamily classifies a record with the format it names, or the client's
// default. The zero family means the record is not classified.
func (r *Registry) UsageFamily(fact FactIdentity) RecordFamily {
	format, ok := r.Resolve(fact.Client, fact.FormatID)
	if !ok || format.UsageFamily == nil {
		return RecordFamily{}
	}
	return format.UsageFamily(fact)
}

// CompareUsage compares records with the default registry.
func CompareUsage(prior, next FactIdentity, proof UsageEvidence) UsageRelation {
	return defaultRegistry.CompareUsage(prior, next, proof)
}

// CompareUsage never relates records of different clients, treats the same
// key in one client namespace as the same record, and otherwise defers to the
// format hook. Without a hook, different keys are Unproven: a new key alone
// never proves an independent execution.
func (r *Registry) CompareUsage(prior, next FactIdentity, proof UsageEvidence) UsageRelation {
	if prior.Client != next.Client {
		return UsageRelation{Kind: Independent, EvidenceRef: "client"}
	}
	if prior.EventKey != "" && prior.EventKey == next.EventKey {
		return UsageRelation{Kind: SameExecution, EvidenceRef: "record-key"}
	}
	format, ok := r.Resolve(prior.Client, prior.FormatID)
	if !ok || format.CompareUsage == nil {
		return UsageRelation{Kind: Unproven}
	}
	relation := format.CompareUsage(prior, next, proof)
	switch relation.Kind {
	case SameExecution, Independent:
		return relation
	default:
		return UsageRelation{Kind: Unproven}
	}
}

// FactState is whether a committed fact still has an active source.
type FactState string

const (
	FactActive   FactState = "active"
	FactDetached FactState = "detached"
)

// UsageScope bounds a committed fact query. Client, Session and Family are
// required, with either known anchor keys or a finite event time range.
type UsageScope struct {
	Client  sourceid.Client
	Session string
	Family  string
	Anchors []string
	// From and To bound event_at as [From, To).
	From, To string
}

// UsageMeasure holds the committed token columns of one event.
type UsageMeasure struct {
	Input, CachedInput, Output           int64
	CacheRead, CacheCreation, CacheWrite int64
	CacheWrite5m, CacheWrite1h           int64
}

// CommittedFact is one committed usage fact in a scope.
type CommittedFact struct {
	EventKey string
	// CanonicalKey is the key the fact is counted under.
	CanonicalKey string
	State        FactState
	Family       RecordFamily
	EventAt      string
	Model        string
	Measure      UsageMeasure
	// Proofs reference the holding source and any available execution evidence.
	Proofs []EvidenceRef
}

// Queryer is satisfied by *sql.DB and *sql.Tx.
type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// ErrUnboundedUsageScope rejects a query that names no bounded scope.
var ErrUnboundedUsageScope = errors.New("committed usage query requires a client, session, family and bounded anchors or range")

// FindCommittedUsage queries committed facts with the default registry.
func FindCommittedUsage(ctx context.Context, q Queryer, scope UsageScope) ([]CommittedFact, error) {
	return defaultRegistry.FindCommittedUsage(ctx, q, scope)
}

// FindCommittedUsage returns active and detached committed facts of one
// client, session and family within known anchors or a finite range.
func (r *Registry) FindCommittedUsage(ctx context.Context, q Queryer, scope UsageScope) ([]CommittedFact, error) {
	hasRange := scope.From != "" && scope.To != "" && scope.From < scope.To
	if _, ok := sourceid.LookupClient(string(scope.Client)); !ok || scope.Session == "" || scope.Family == "" ||
		len(scope.Anchors) == 0 && !hasRange {
		return nil, ErrUnboundedUsageScope
	}
	anchors, err := json.Marshal(append([]string{}, scope.Anchors...))
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_at,e.model,e.input_tokens,e.cached_input_tokens,e.output_tokens,
	e.cache_read_tokens,e.cache_creation_tokens,e.cache_write_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,
	e.source_path,e.source_offset,e.event_id,COALESCE(s.thread_id,''),COALESCE(f.facts_json,'')
	FROM usage_events e
	LEFT JOIN usage_source_files s ON e.client='codex' AND e.event_key NOT GLOB 'codex:response:*'
		AND s.path=e.source_path AND s.client='codex' AND s.source_kind='transcript' AND e.source_offset>=0 AND e.source_offset<s.cursor
	LEFT JOIN usage_request_facts f ON e.client='codex' AND e.event_key GLOB 'codex:response:*' AND f.event_key=e.event_key
	WHERE e.client=? AND e.session_id=? AND (e.event_key IN (SELECT value FROM json_each(?)) OR (? AND e.event_at>=? AND e.event_at<?))
	ORDER BY e.event_at,e.event_key`, string(scope.Client), scope.Session, string(anchors), hasRange, scope.From, scope.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	detachedPrefix := "detached:" + string(scope.Client) + ":"
	var facts []CommittedFact
	for rows.Next() {
		var fact CommittedFact
		var session, source, turn, thread, requestFacts string
		var offset int64
		m := &fact.Measure
		if err := rows.Scan(&fact.EventKey, &session, &fact.EventAt, &fact.Model, &m.Input, &m.CachedInput, &m.Output,
			&m.CacheRead, &m.CacheCreation, &m.CacheWrite, &m.CacheWrite5m, &m.CacheWrite1h,
			&source, &offset, &turn, &thread, &requestFacts); err != nil {
			return nil, err
		}
		identity := FactIdentity{Client: scope.Client, EventKey: fact.EventKey, Session: session}
		fact.Proofs = []EvidenceRef{usageEvidenceRef("source", source)}
		if scope.Client == sourceid.Codex {
			if proof, ok := codexCommittedEvidence(&identity, source, offset, turn, thread, requestFacts); ok {
				fact.Proofs = append(fact.Proofs, proof)
			}
		}
		fact.Family = r.UsageFamily(identity)
		if fact.Family.Name != scope.Family {
			continue
		}
		fact.CanonicalKey, fact.State = fact.EventKey, FactActive
		if strings.HasPrefix(source, detachedPrefix) {
			fact.State = FactDetached
		}
		facts = append(facts, fact)
	}
	return facts, rows.Err()
}

func usageEvidenceRef(kind string, fields ...string) EvidenceRef {
	digest := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return EvidenceRef{Kind: kind, Digest: hex.EncodeToString(digest[:])}
}

func codexCommittedEvidence(identity *FactIdentity, source string, offset int64, turn, checkpointThread, raw string) (EvidenceRef, bool) {
	if key, native := strings.CutPrefix(identity.EventKey, "codex:response:"); native {
		digest, _, _ := strings.Cut(key, ":")
		if len(digest) != sha256.Size*2 || digest != strings.ToLower(digest) {
			return EvidenceRef{}, false
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return EvidenceRef{}, false
		}
		identity.NativeID = digest
		return codexResponseProof(identity, source, offset, turn, raw)
	}
	if thread := CodexRecordID(checkpointThread); thread != "" {
		identity.Thread = thread
		identity.Range = codexTurnRange(turn)
		return usageEvidenceRef("codex-source-thread", source, thread, identity.Range, strconv.FormatInt(offset, 10)), true
	}
	return EvidenceRef{}, false
}

// Read the allowlisted identity columns of the existing response ledger.
// A response can have several representations, including a requester and
// its executor. Only the representation selected by the event can place it.
func codexResponseProof(identity *FactIdentity, source string, offset int64, turn, raw string) (EvidenceRef, bool) {
	var stored struct {
		Rollout struct {
			Scope           string
			Representations []struct {
				Source, Thread, Turn, Kind string
				Offset                     int64
			}
		} `json:"codex_rollout"`
	}
	if offset < 0 || json.Unmarshal([]byte(raw), &stored) != nil {
		return EvidenceRef{}, false
	}
	kind := stored.Rollout.Scope
	switch stored.Rollout.Scope {
	case "execution", "guardian":
	case "unplaced":
		kind = "guardian"
	default:
		return EvidenceRef{}, false
	}
	for _, rep := range stored.Rollout.Representations {
		if rep.Kind != kind || rep.Offset != offset || rep.Turn != turn {
			continue
		}
		key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, rep.Source)
		if rep.Source != source && sourceid.Detached(key).Stored != source {
			continue
		}
		thread := CodexRecordID(rep.Thread)
		if thread == "" {
			continue
		}
		window := codexTurnRange(rep.Turn)
		if stored.Rollout.Scope == "execution" {
			identity.Thread, identity.Range = thread, window
		}
		return usageEvidenceRef("codex-response-"+stored.Rollout.Scope, source, identity.NativeID, thread, window, strconv.FormatInt(offset, 10)), true
	}
	return EvidenceRef{}, false
}

func codexTurnRange(turn string) string {
	if turn = CodexRecordID(turn); turn != "" {
		return "turn:" + turn
	}
	return ""
}

func decodeClients(encoded string) []sourceid.Client {
	var names []string
	if json.Unmarshal([]byte(encoded), &names) != nil {
		return []sourceid.Client{""}
	}
	clients := make([]sourceid.Client, len(names))
	for i, name := range names {
		clients[i] = sourceid.Client(name)
	}
	return clients
}
