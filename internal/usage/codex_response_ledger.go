package usage

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

const codexResponsePrefix = "codex:response:"
const codexResponseConflict = "session_tree_response_conflict"

const codexMeasuredSQL = `(e.event_key NOT GLOB 'codex:response:*' OR
	json_extract(f.facts_json,'$.codex_rollout.measured')=1)`
const codexExecutionSQL = `(e.event_key NOT GLOB 'codex:response:*' OR
	json_extract(f.facts_json,'$.codex_rollout.scope')='execution')`

func invocationReadClauses(supported, own bool) []string {
	if !supported {
		return nil
	}
	if own {
		return []string{codexMeasuredSQL, codexExecutionSQL}
	}
	return []string{codexMeasuredSQL}
}

// Only allowlisted facts from a captured source generation enter this
// evidence. The response digest is part of the event key. Source and
// location are needed to retract just the superseded representation.
type codexResponseCandidate struct {
	Source, Thread, Turn, At, Role, Kind string
	Requester, RootTurn, Model, Pair     string
	Offset                               int64
	Index                                int
	Usage                                *codexTokenVector
	Facts                                *RequestFacts
	Compaction, Corroborated             bool
}

type codexResponseEvidence struct {
	Scope           string                   `json:"scope"`
	Measured        bool                     `json:"measured"`
	Warning         string                   `json:"warning,omitempty"`
	Representations []codexResponseCandidate `json:"representations"`
}

type codexLedgerRow struct {
	key, session, turn, path, at string
	offset                       int64
	evidence                     codexResponseEvidence
}

func codexResponseDigest(key string) string {
	s, ok := strings.CutPrefix(key, codexResponsePrefix)
	if !ok {
		return ""
	}
	digest, _, _ := strings.Cut(s, ":")
	return digest
}

// Keep the digest first so all its independently scoped representations can
// be looked up in the event_key index. A verified Guardian transfer uses the
// requester key in either arrival order.
func codexLedgerKey(digest, scope, thread string) string {
	return codexResponsePrefix + digest + ":" + scope + ":" + thread
}

func codexCandidateOrder(a, b codexResponseCandidate) int {
	if a.Source != b.Source {
		return strings.Compare(b.Source, a.Source)
	}
	if a.Offset < b.Offset {
		return -1
	}
	if a.Offset > b.Offset {
		return 1
	}
	return strings.Compare(a.Kind, b.Kind)
}

func codexMatchingRequester(execution, guardian codexResponseCandidate) bool {
	return execution.Requester != "" && execution.Requester == guardian.Thread &&
		execution.RootTurn != "" && execution.RootTurn == guardian.Turn
}

func canReplaceCodexRepresentation(old, other codexResponseCandidate) bool {
	return other.Usage != nil &&
		(other.Kind == old.Kind && other.Thread == old.Thread ||
			other.Kind == codexGuardian && old.Kind == codexExecution && codexMatchingRequester(old, other) ||
			old.Kind == codexGuardian && other.Kind == codexExecution && codexMatchingRequester(other, old))
}

func codexLedgerEvent(key, scope string, r codexResponseCandidate, measured, warn bool, all []codexResponseCandidate) Event {
	facts := RequestFacts{Source: "codex_jsonl", Association: "rollout_response", ObservedAt: r.At}
	if measured && r.Facts != nil {
		facts = *r.Facts
	}
	e := Event{Key: key, Client: "codex", SessionID: r.Thread, EventID: r.Turn, EventAt: r.At,
		SourcePath: r.Source, SourceOffset: r.Offset, TurnIndex: r.Index, Facts: &facts}
	if measured {
		e.Model, e.Tokens = r.Model, r.Usage.tokens()
	}
	facts.codexResponse = &codexResponseEvidence{Scope: scope, Measured: measured, Representations: all}
	if warn {
		facts.codexResponse.Warning = codexResponseConflict
	}
	return e
}

// Once the cursor has dropped pending turn digests, use committed execution
// representations to confirm a match before replaying the source. A response
// can be stored under another source's ledger row.
func (c *codexSourceReducer) checkPendingContextOverflow(ctx context.Context, q usageQueryer, prefix int64) error {
	if !c.fromCursor || c.revisit || !c.state.codexRollout.PendingContextOverflow || len(c.contexts) == 0 {
		return nil
	}
	turns, err := json.Marshal(slices.Sorted(maps.Keys(c.contexts)))
	if err != nil {
		return err
	}
	source, err := json.Marshal(c.path)
	if err != nil {
		return err
	}
	return q.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM usage_request_facts p
CROSS JOIN json_each(p.facts_json,'$.codex_rollout.representations') r
WHERE p.event_key GLOB 'codex:response:*' AND instr(p.facts_json,?)>0
AND json_extract(r.value,'$.Source')=? AND json_extract(r.value,'$.Offset')<?
AND json_extract(r.value,'$.Kind')='execution'
AND json_extract(r.value,'$.Turn') IN (SELECT value FROM json_each(?))
AND (json_extract(r.value,'$.Index')=0
  OR (json_extract(r.value,'$.Model')='' AND NOT json_extract(r.value,'$.Compaction')))
)`, string(source), c.path, prefix, string(turns)).Scan(&c.revisit)
}
