package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// RolloutExecution describes a positive, reduced usage fact. Its thread
// comes from verified execution metadata, independently of the billing session.
type RolloutExecution struct {
	Thread, ResponseDigest, Source, EventKey, Family, ReadGeneration string
	Offset                                                           int64
	LocalStart                                                       time.Time
	RebindPending                                                    bool
	UsageEvidenceVector
}

type telemetryExecution struct {
	key, thread, state, source, recorded, received, response, contribution string
	vector                                                                 UsageEvidenceVector
}

const telemetryExecutionColumns = `o.observation_key,o.thread_id,o.state,o.source,o.record_at,o.received_at,o.response_id,
	COALESCE(e.event_key,''),COALESCE(e.session_id,o.thread_id),COALESCE(e.model,o.model),
	COALESCE(e.event_at,NULLIF(o.record_at,''),o.received_at),
	COALESCE(e.input_tokens,o.input_tokens,0),COALESCE(e.cached_input_tokens,o.cached_tokens,0),
	COALESCE(e.output_tokens,o.output_tokens,0),COALESCE(e.cache_read_tokens,0),COALESCE(e.cache_creation_tokens,0),
	COALESCE(e.cache_write_5m_tokens,0),COALESCE(e.cache_write_1h_tokens,0),COALESCE(e.cache_write_tokens,o.cache_write_tokens,0)`

const telemetryExecutionTables = ` FROM telemetry_observations o
	LEFT JOIN telemetry_contributions c USING(observation_key)
	LEFT JOIN usage_events e ON e.event_key=c.event_key AND e.client='codex'
	  AND e.event_key='otel:'||o.observation_key AND e.source_path=e.event_key`

func telemetryExecutions(ctx context.Context, tx *sql.Tx, clause string, args ...any) ([]telemetryExecution, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+telemetryExecutionColumns+telemetryExecutionTables+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []telemetryExecution
	for rows.Next() {
		var o telemetryExecution
		v := &o.vector
		if err := rows.Scan(&o.key, &o.thread, &o.state, &o.source, &o.recorded, &o.received, &o.response,
			&o.contribution, &v.Session, &v.Model, &v.EventAt, &v.Input, &v.CachedInput, &v.Output,
			&v.Read, &v.Creation, &v.Write5m, &v.Write1h, &v.Write); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func telemetryResponseDigest(raw string) string {
	if raw == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

func (v UsageEvidenceVector) positive() bool {
	return v.Input > 0 || v.Output > 0 || v.CachedInput > 0 || v.Write > 0 ||
		v.Read > 0 || v.Creation > 0 || v.Write5m > 0 || v.Write1h > 0
}

func equalTelemetryUsage(a, b UsageEvidenceVector) bool {
	at, errA := time.Parse(time.RFC3339Nano, a.EventAt)
	bt, errB := time.Parse(time.RFC3339Nano, b.EventAt)
	if errA != nil || errB != nil || a.Model == "" || b.Model == "" ||
		at.UTC().Format(time.DateOnly) != bt.UTC().Format(time.DateOnly) {
		return false
	}
	a.Session, b.Session, a.EventAt, b.EventAt = "", "", "", ""
	return a == b
}

func (o telemetryExecution) beforeLocalStart(start time.Time) bool {
	if o.source != "receiver" || start.IsZero() {
		return false
	}
	received, err := time.Parse(time.RFC3339Nano, o.received)
	if err != nil || !start.After(received) {
		return false
	}
	if o.recorded == "" {
		return true
	}
	recorded, err := time.Parse(time.RFC3339Nano, o.recorded)
	return err == nil && !recorded.After(received)
}

// RolloutSettlement holds the observations of one verified execution thread
// for the lifetime of a source publication transaction.
type RolloutSettlement struct {
	thread        string
	observations  []telemetryExecution
	takeovers     []rolloutTakeover
	oldPending    []PendingUsageEvidence
	pendingLoaded bool
}

type rolloutTakeover struct {
	old  telemetryExecution
	next RolloutExecution
}

func BeginRolloutSettlement(ctx context.Context, tx *sql.Tx, thread string) (RolloutSettlement, error) {
	canonical, valid := NormalizeThreadID(thread)
	batch := RolloutSettlement{thread: canonical}
	if !valid {
		return batch, nil
	}
	var err error
	batch.observations, err = telemetryExecutions(ctx, tx, ` WHERE lower(o.thread_id)=?
	  AND (o.state='otel_owned' AND e.event_key IS NOT NULL OR o.state='pending') ORDER BY o.observation_key`, canonical)
	return batch, err
}

// HasObservations reports whether a write should keep all of this rollout's
// accounting in one transaction rather than publish its prefix in blocks.
func (batch RolloutSettlement) HasObservations() bool {
	return len(batch.observations) != 0
}

func (batch RolloutSettlement) HasCountedObservations() bool {
	return slices.ContainsFunc(batch.observations, func(o telemetryExecution) bool {
		return o.state == "otel_owned" && o.contribution != ""
	})
}

// Admit checks a reduced execution before it is published in the same
// transaction. Ambiguous facts remain outside the counted event ledger.
func (batch *RolloutSettlement) Admit(ctx context.Context, tx *sql.Tx, fact RolloutExecution) (bool, string, error) {
	if batch.thread == "" || !fact.positive() {
		return true, "", nil
	}
	var overlaps []telemetryExecution
	for _, o := range batch.observations {
		if o.state != "otel_owned" {
			continue
		}
		digest := telemetryResponseDigest(o.response)
		if digest != "" && fact.ResponseDigest != "" && digest != fact.ResponseDigest {
			continue
		}
		if digest == "" && o.beforeLocalStart(fact.LocalStart) {
			continue
		}
		overlaps = append(overlaps, o)
	}
	if len(overlaps) == 0 {
		return true, "", nil
	}
	if o := overlaps[0]; len(overlaps) == 1 && fact.ResponseDigest != "" &&
		telemetryResponseDigest(o.response) == fact.ResponseDigest && equalTelemetryUsage(o.vector, fact.UsageEvidenceVector) {
		batch.takeovers = append(batch.takeovers, rolloutTakeover{old: o, next: fact})
		batch.observations = slices.DeleteFunc(batch.observations, func(other telemetryExecution) bool { return other.key == o.key })
		return true, o.vector.Session, nil
	}
	old := make([]string, 0, len(overlaps))
	for _, o := range overlaps {
		old = append(old, o.contribution)
	}
	pending := PendingUsageEvidence{
		UsageEvidenceScope: UsageEvidenceScope{Client: "codex", Thread: batch.thread, RangeStart: fact.Offset, RangeEnd: fact.Offset + 1},
		CandidateKey:       fact.EventKey, SourcePath: fact.Source, RecordFamily: fact.Family,
		SourceEvidence: fact.ResponseDigest, Candidate: fact.UsageEvidenceVector, OldKeys: old,
		ReadGeneration: fact.ReadGeneration, ProofRevision: 1,
	}
	if fact.RebindPending {
		if !batch.pendingLoaded {
			prior, err := FindPendingUsageEvidence(ctx, tx, UsageEvidenceScope{
				Client: pending.Client, Thread: pending.Thread, RangeEnd: math.MaxInt64,
			}, "")
			if err != nil {
				return false, "", err
			}
			batch.oldPending, batch.pendingLoaded = prior, true
		}
		var prior *PendingUsageEvidence
		for i := range batch.oldPending {
			candidate := &batch.oldPending[i]
			if candidate.SourcePath == pending.SourcePath && candidate.RecordFamily == pending.RecordFamily &&
				candidate.CandidateKey == pending.CandidateKey {
				if prior != nil {
					// More than one old span could be this candidate.
					return false, "", PutPendingUsageEvidence(ctx, tx, pending)
				}
				prior = candidate
			}
		}
		if prior != nil {
			return false, "", ReplacePendingUsageEvidence(ctx, tx, *prior, pending)
		}
	}
	return false, "", PutPendingUsageEvidence(ctx, tx, pending)
}

// Finalize verifies the actual published owner before removing a contribution
// or suppressing pending telemetry. A losing upsert cannot withdraw usage.
func (batch *RolloutSettlement) Finalize(ctx context.Context, tx *sql.Tx, now time.Time) error {
	if len(batch.takeovers) == 0 && !slices.ContainsFunc(batch.observations, func(o telemetryExecution) bool { return o.state == "pending" }) {
		return nil
	}
	// The source publication has just written this thread's rows, so its
	// evidence is resolved anew for every publication.
	facts, err := rolloutExecutions(ctx, tx, &rolloutSources{}, batch.thread)
	if err != nil {
		return err
	}
	for _, takeover := range batch.takeovers {
		matches := func(actual RolloutExecution) bool {
			return actual.EventKey == takeover.next.EventKey && actual.Source == takeover.next.Source &&
				actual.ResponseDigest == takeover.next.ResponseDigest && actual.Session == takeover.next.Session &&
				equalTelemetryUsage(actual.UsageEvidenceVector, takeover.next.UsageEvidenceVector)
		}
		if !slices.ContainsFunc(facts, matches) {
			return ErrUsageEvidenceChanged
		}
		if err := replaceTelemetryContribution(ctx, tx, takeover.old, takeover.next, now); err != nil {
			return err
		}
	}
	for _, o := range batch.observations {
		if o.state == "pending" {
			if _, _, err := reconcilePendingTelemetry(ctx, tx, o, facts); err != nil {
				return err
			}
		}
	}
	return nil
}

func replaceTelemetryContribution(ctx context.Context, tx *sql.Tx, o telemetryExecution, fact RolloutExecution, now time.Time) error {
	result, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET state='jsonl_owned',reason='jsonl_equivalent_execution'
	  WHERE observation_key=? AND state='otel_owned' AND EXISTS(
	    SELECT 1 FROM telemetry_contributions c WHERE c.observation_key=? AND c.event_key=?)`,
		o.key, o.key, o.contribution)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrUsageEvidenceChanged
	}
	if err := deleteContribution(ctx, tx, o.key); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,source_evidence)
	  VALUES('codex','alias',?,lower(?),?,?,?,?,?,?)`,
		o.contribution, o.thread, fact.Offset, fact.Offset+1, fact.Source, fact.EventKey, fact.Family, fact.ResponseDigest); err != nil {
		return err
	}
	pending, err := FindPendingUsageEvidence(ctx, tx, UsageEvidenceScope{
		Client: "codex", Thread: strings.ToLower(o.thread), RangeEnd: math.MaxInt64,
	}, o.contribution)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.CandidateKey == fact.EventKey {
			if err := ClearPendingUsageEvidence(ctx, tx, p.Client, p.Key, p.Version); err != nil {
				return err
			}
		}
	}
	return syncTelemetrySession(ctx, tx, o.thread, now)
}

const measuredNativeExecution = `e.event_key GLOB 'codex:response:*'
  AND json_extract(f.facts_json,'$.codex_rollout.measured')=1
  AND json_extract(f.facts_json,'$.codex_rollout.scope')='execution'`

const storedNativeExecutionThread = `EXISTS(
  SELECT 1 FROM json_each(f.facts_json,'$.codex_rollout.representations') r
  WHERE json_extract(r.value,'$.Source')=e.source_path
    AND json_extract(r.value,'$.Offset')=e.source_offset
    AND json_extract(r.value,'$.Kind')='execution'
    AND lower(json_extract(r.value,'$.Thread'))=?)`

const rolloutExecutionColumns = `SELECT e.event_key,e.source_path,e.source_offset,e.session_id,e.model,e.event_at,
	  e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,
	  e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens`

const countedRolloutFact = ` e.client='codex'
	  AND (e.input_tokens>0 OR e.cached_input_tokens>0 OR e.output_tokens>0 OR e.cache_write_tokens>0)
	  AND (e.event_key NOT GLOB 'codex:response:*' OR (` + measuredNativeExecution + `))`

const withoutSourceRow = ` AND NOT EXISTS(SELECT 1 FROM usage_source_files s WHERE s.path=e.source_path)`

// Counted executions of one source file the caller resolved to the thread.
const sourceRolloutFacts = rolloutExecutionColumns + ` FROM usage_events e
	LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
	WHERE e.source_path=? AND` + countedRolloutFact

// Native executions whose source row is gone name their thread themselves.
const storedRolloutFacts = rolloutExecutionColumns + ` FROM usage_events e
	JOIN usage_request_facts f ON f.event_key=e.event_key
	WHERE e.source_path=? AND` + countedRolloutFact + `
	  AND ` + measuredNativeExecution + ` AND ` + storedNativeExecutionThread

const detachedRolloutFacts = rolloutExecutionColumns + ` FROM usage_correction_evidence h
	CROSS JOIN usage_events e ON e.event_key=h.evidence_key
	LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
	WHERE h.client='codex' AND h.kind='detached' AND h.thread_id=? AND` + countedRolloutFact + withoutSourceRow

const rolloutSourceThreadsSQL = `SELECT lower(thread_id),path FROM usage_source_files
	WHERE client='codex' AND source_kind='transcript' AND thread_id<>''`

// The recursive walk steps through the distinct paths of the source index, so
// events are read only for the few paths without a source row.
const storedRolloutThreadsSQL = `WITH RECURSIVE source(path) AS (
	 SELECT min(source_path) FROM usage_events
	 UNION ALL
	 SELECT (SELECT min(source_path) FROM usage_events WHERE source_path > source.path) FROM source WHERE source.path IS NOT NULL),
	gone(path) AS MATERIALIZED (SELECT path FROM source WHERE path IS NOT NULL
	  AND NOT EXISTS(SELECT 1 FROM usage_source_files s WHERE s.path=source.path))
	SELECT DISTINCT lower(json_extract(r.value,'$.Thread')),e.source_path FROM gone
	CROSS JOIN usage_events e ON e.source_path=gone.path
	CROSS JOIN usage_request_facts f ON f.event_key=e.event_key
	CROSS JOIN json_each(f.facts_json,'$.codex_rollout.representations') r
	WHERE e.client='codex' AND ` + measuredNativeExecution + `
	  AND json_extract(r.value,'$.Source')=e.source_path
	  AND json_extract(r.value,'$.Offset')=e.source_offset
	  AND json_extract(r.value,'$.Kind')='execution'`

const detachedRolloutThreadsSQL = `SELECT DISTINCT thread_id,'' FROM usage_correction_evidence
	WHERE client='codex' AND kind='detached'`

// rolloutSources resolves execution threads to the places that hold their
// facts, so a pass over many threads reads the source rows once instead of
// every Codex event per thread. It is a view of one transaction: the caller
// that creates it must drop it before that transaction writes a source row, a
// rollout event with its request facts, or detached evidence. Writing
// observations, OTel contributions, and alias or pending evidence keeps it valid.
// The facts themselves are always read from the database.
type rolloutSources struct {
	loaded   bool
	files    map[string][]string
	stored   map[string][]string
	detached map[string][]string
}

func (r *rolloutSources) load(ctx context.Context, tx *sql.Tx) error {
	if r.loaded {
		return nil
	}
	for _, part := range []struct {
		into  *map[string][]string
		query string
	}{{&r.files, rolloutSourceThreadsSQL}, {&r.stored, storedRolloutThreadsSQL}, {&r.detached, detachedRolloutThreadsSQL}} {
		threads, err := readRolloutThreads(ctx, tx, part.query)
		if err != nil {
			return err
		}
		*part.into = threads
	}
	r.loaded = true
	return nil
}

func readRolloutThreads(ctx context.Context, tx *sql.Tx, query string) (map[string][]string, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads := map[string][]string{}
	for rows.Next() {
		var thread sql.NullString
		var path string
		if err := rows.Scan(&thread, &path); err != nil {
			return nil, err
		}
		threads[thread.String] = append(threads[thread.String], path)
	}
	return threads, rows.Err()
}

// rolloutExecutions returns the counted executions of one thread, each once.
func rolloutExecutions(ctx context.Context, tx *sql.Tx, sources *rolloutSources, thread string) ([]RolloutExecution, error) {
	normalized, valid := NormalizeThreadID(thread)
	if !valid {
		return nil, nil
	}
	if err := sources.load(ctx, tx); err != nil {
		return nil, err
	}
	var facts []RolloutExecution
	var err error
	for _, path := range sources.files[normalized] {
		if facts, err = appendRolloutFacts(ctx, tx, facts, normalized, sourceRolloutFacts, path); err != nil {
			return nil, err
		}
	}
	for _, path := range sources.stored[normalized] {
		if facts, err = appendRolloutFacts(ctx, tx, facts, normalized, storedRolloutFacts, path, normalized); err != nil {
			return nil, err
		}
	}
	if len(sources.detached[normalized]) != 0 {
		known := make(map[string]bool, len(facts))
		for _, fact := range facts {
			known[fact.EventKey] = true
		}
		detached, err := appendRolloutFacts(ctx, tx, nil, normalized, detachedRolloutFacts, normalized)
		if err != nil {
			return nil, err
		}
		for _, fact := range detached {
			// Evidence can name an execution its own facts already prove.
			if !known[fact.EventKey] {
				facts = append(facts, fact)
			}
		}
	}
	return facts, nil
}

func appendRolloutFacts(ctx context.Context, tx *sql.Tx, facts []RolloutExecution, thread, query string, args ...any) ([]RolloutExecution, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		fact := RolloutExecution{Thread: thread}
		v := &fact.UsageEvidenceVector
		if err := rows.Scan(&fact.EventKey, &fact.Source, &fact.Offset, &v.Session, &v.Model, &v.EventAt,
			&v.Input, &v.CachedInput, &v.Output, &v.Read, &v.Creation, &v.Write5m, &v.Write1h, &v.Write); err != nil {
			return nil, err
		}
		if tail, native := strings.CutPrefix(fact.EventKey, "codex:response:"); native {
			fact.ResponseDigest, _, _ = strings.Cut(tail, ":")
		}
		facts = append(facts, fact)
	}
	return facts, rows.Err()
}

// reconcilePendingTelemetry applies the inverse arrival order. A pending
// observation with no ID can be suppressed by an already measured execution.
func reconcilePendingTelemetry(ctx context.Context, tx *sql.Tx, o telemetryExecution, facts []RolloutExecution) (suppressed, blocked bool, err error) {
	digest := telemetryResponseDigest(o.response)
	var exact []RolloutExecution
	var possible []string
	for _, fact := range facts {
		if fact.ResponseDigest == "" || digest == "" || fact.ResponseDigest == digest {
			possible = append(possible, fact.EventKey)
			blocked = true
		}
		if digest != "" && fact.ResponseDigest == digest {
			exact = append(exact, fact)
		}
	}
	reason := ""
	if digest == "" && blocked {
		reason = "jsonl_overlap_suppressed"
	} else if len(exact) == 1 && equalTelemetryUsage(exact[0].UsageEvidenceVector, o.vector) {
		reason = "jsonl_equivalent_execution"
	}
	thread, valid := NormalizeThreadID(o.thread)
	pending := PendingUsageEvidence{
		UsageEvidenceScope: UsageEvidenceScope{Client: "codex", Thread: thread, RangeEnd: 1},
		SourcePath:         TelemetrySourcePrefix + o.key, CandidateKey: TelemetrySourcePrefix + o.key, RecordFamily: "codex_otel",
		SourceEvidence: digest, Candidate: o.vector, OldKeys: possible, ProofRevision: 1,
	}
	if reason != "" {
		err := suppressPendingTelemetry(ctx, tx, o, reason)
		return err == nil, true, err
	}
	if blocked && valid {
		return false, true, PutPendingUsageEvidence(ctx, tx, pending)
	}
	return false, blocked, nil
}

func suppressPendingTelemetry(ctx context.Context, tx *sql.Tx, o telemetryExecution, reason string) error {
	thread, valid := NormalizeThreadID(o.thread)
	if valid {
		path := TelemetrySourcePrefix + o.key
		key := pendingUsageKey(PendingUsageEvidence{
			UsageEvidenceScope: UsageEvidenceScope{Client: "codex", Thread: thread, RangeEnd: 1},
			SourcePath:         path, CandidateKey: path, RecordFamily: "codex_otel",
		})
		var version int64
		err := tx.QueryRowContext(ctx, `SELECT evidence_version FROM usage_correction_evidence
		  WHERE client='codex' AND kind='pending' AND evidence_key=?`, key).Scan(&version)
		if err == nil {
			if err := ClearPendingUsageEvidence(ctx, tx, "codex", key, version); err != nil {
				return err
			}
		} else if err != sql.ErrNoRows {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET state='jsonl_owned',reason=?
	  WHERE observation_key=? AND state='pending' AND NOT EXISTS(
	    SELECT 1 FROM telemetry_contributions WHERE observation_key=?)`, reason, o.key, o.key)
	return err
}

func suppressCoveredTelemetry(ctx context.Context, tx *sql.Tx, sources *rolloutSources, key string) error {
	observations, err := telemetryExecutions(ctx, tx, ` WHERE o.observation_key=? AND o.state='pending'`, key)
	if err != nil || len(observations) == 0 {
		return err
	}
	o := observations[0]
	facts, err := rolloutExecutions(ctx, tx, sources, o.thread)
	if err != nil {
		return err
	}
	_, _, err = reconcilePendingTelemetry(ctx, tx, o, facts)
	return err
}
