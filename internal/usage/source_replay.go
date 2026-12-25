package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// Detaching changes only the source locator. Request facts and run bindings
// remain attached to the already counted event key. proof is the revision that
// had read the source from its start, or 0 when that is not proven.
func detachUsageFact(ctx context.Context, tx *sql.Tx, client sourceid.Client, key, path, thread, family string, offset int64, proof int) error {
	history := sourceid.Detached(sourceid.Key{Client: client, Stored: path}).Stored
	if history == "" || offset < 0 || offset == math.MaxInt64 {
		return errors.New("invalid historical usage source or range")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE usage_events SET source_path=?
		WHERE client=? AND event_key=? AND source_path=?`, history, client, key, path); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
		client,kind,evidence_key,thread_id,range_start,range_end,source_path,record_family,source_evidence,proof_revision)
		VALUES(?,'detached',?,?,?,?,?,?,?,?) ON CONFLICT(client,kind,evidence_key) DO UPDATE SET
		thread_id=excluded.thread_id,range_start=excluded.range_start,range_end=excluded.range_end,
		source_path=excluded.source_path,record_family=excluded.record_family,source_evidence=excluded.source_evidence,
		proof_revision=excluded.proof_revision
		WHERE (thread_id,range_start,range_end,source_path,record_family,source_evidence,proof_revision) IS NOT
			(excluded.thread_id,excluded.range_start,excluded.range_end,excluded.source_path,excluded.record_family,excluded.source_evidence,excluded.proof_revision)`,
		client, key, thread, offset, offset+1, path, family, history, proof)
	return err
}

type replayUsageFact struct {
	key, session, turn, source string
	offset                     int64
	vector                     store.UsageEvidenceVector
}

func replayFactsForSource(ctx context.Context, tx *sql.Tx, entry InventoryEntry) ([]replayUsageFact, error) {
	rows, err := tx.QueryContext(ctx, `SELECT event_key,session_id,event_id,source_offset,source_path,event_at,model,
		input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens
		FROM usage_events
		WHERE client=? AND source_path IN (?,?)`, entry.Client, entry.Path, sourceid.Detached(entry.sourceKey()).Stored)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var facts []replayUsageFact
	for rows.Next() {
		var f replayUsageFact
		if err := rows.Scan(&f.key, &f.session, &f.turn, &f.offset, &f.source, &f.vector.EventAt, &f.vector.Model,
			&f.vector.Input, &f.vector.CachedInput, &f.vector.Output, &f.vector.Read, &f.vector.Creation,
			&f.vector.Write5m, &f.vector.Write1h, &f.vector.Write); err != nil {
			return nil, err
		}
		facts = append(facts, f)
	}
	return facts, rows.Err()
}

func (p *preparedSource) fullUsageReplay() bool { return p.reset || p.fullNativeReplay }

func (p *preparedSource) replayComplete() bool {
	_, _, partial := ingest.UnpackPrefix(p.anchorHash)
	return p.r["malformed"] == 0 && !partial &&
		ingest.CoverageOffset(p.entry.Identity, p.entry.Size, p.cursor) >= p.entry.Size
}

func (p *preparedSource) detachMissingReplayFacts(ctx context.Context, tx *sql.Tx, previous []replayUsageFact) error {
	events := p.events
	if whole, ok := p.claudeWholeSource(); ok {
		events = whole
	}
	seen := make(map[string]bool, len(events))
	for _, event := range events {
		seen[event.Key] = true
	}
	client, proof := sourceid.Client(p.entry.Client), 0
	if client == sourceid.Claude {
		proven, err := claudeSourceProven(ctx, tx, p.entry.Path)
		if err != nil {
			return err
		}
		if proven {
			proof = currentUsageRevision(p.entry.Client)
		}
	}
	for _, fact := range previous {
		if seen[fact.key] || fact.source != p.entry.Path || client == sourceid.Codex && codexResponseDigest(fact.key) != "" {
			continue
		}
		thread := fact.session
		if client == sourceid.Codex && p.checkpoint.thread.String != "" {
			thread = p.checkpoint.thread.String
		}
		family := ingest.DefaultRegistry().UsageFamily(ingest.FactIdentity{Client: client, EventKey: fact.key}).Name
		if err := detachUsageFact(ctx, tx, client, fact.key, p.entry.Path, thread, family, fact.offset, proof); err != nil {
			return err
		}
	}
	return nil
}

func pendingReplayFact(p *preparedSource, e Event, family string, oldKeys []string) store.PendingUsageEvidence {
	thread := e.SessionID
	if e.Client == "codex" && p.thread.String != "" {
		thread = p.thread.String
	}
	return store.PendingUsageEvidence{
		UsageEvidenceScope: store.UsageEvidenceScope{Client: sourceid.Client(e.Client), Thread: thread,
			RangeStart: e.SourceOffset, RangeEnd: e.SourceOffset + 1},
		CandidateKey: e.Key, SourcePath: e.SourcePath, RecordFamily: family, OldKeys: oldKeys,
		ReadGeneration: p.anchorHash, ProofRevision: 1, Candidate: replayUsageVector(e),
	}
}

func replayUsageVector(e Event) store.UsageEvidenceVector {
	return store.UsageEvidenceVector{
		Session: e.SessionID, Model: e.Model, EventAt: e.EventAt,
		Input: e.Tokens["input_tokens"], CachedInput: e.Tokens["cached_input_tokens"], Output: e.Tokens["output_tokens"],
		Read: e.Tokens["cache_read_tokens"], Creation: e.Tokens["cache_creation_tokens"],
		Write5m: e.Tokens["cache_write_5m_tokens"], Write1h: e.Tokens["cache_write_1h_tokens"], Write: e.Tokens["cache_write_tokens"],
	}
}

// Existing native facts enter the overlap check only when their execution
// is no longer present in the verified rewrite. They are detached by the
// response ledger, which retains their measured identity and votes separately.
func (p *preparedSource) replayPriorForLegacy(prior []replayUsageFact) []replayUsageFact {
	var replay []replayUsageFact
	for _, old := range prior {
		digest := codexResponseDigest(old.key)
		matched := false
		for _, native := range p.codexResponses[digest] {
			if native.Kind == codexExecution && native.Thread == old.session && native.Turn == old.turn {
				matched = true
				break
			}
		}
		if !matched {
			replay = append(replay, old)
		}
	}
	return replay
}

func (p *preparedSource) unpairedLegacyReplayKeys(prior []replayUsageFact) map[[2]string][]string {
	present := make(map[string]bool, len(p.events))
	for _, event := range p.events {
		present[event.Key] = true
	}
	for _, candidates := range p.codexResponses {
		for _, candidate := range candidates {
			if candidate.LegacyKey != "" {
				present[candidate.LegacyKey] = true
			}
		}
	}
	missing := make(map[[2]string][]string)
	for _, old := range prior {
		if present[old.key] || !strings.HasPrefix(old.key, "codex:") || codexResponseDigest(old.key) != "" {
			continue
		}
		scope := [2]string{old.session, old.turn}
		missing[scope] = append(missing[scope], old.key)
	}
	return missing
}

// heldLegacyReplay keeps the decision of an earlier rewrite when the same
// source is read in full again. Its bytes prove nothing new, so a record that
// waits for a counted one missing from the source keeps waiting. Waits for
// telemetry name no record of this source and are decided on their own.
func (p *preparedSource) heldLegacyReplay(ctx context.Context, tx *sql.Tx, prior []replayUsageFact) (map[pendingReplayPosition][]string, error) {
	missing := make(map[string]bool)
	for _, fact := range prior {
		if fact.source != p.entry.Path {
			missing[fact.key] = true
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	for _, event := range p.events {
		delete(missing, event.Key)
	}
	rows, err := tx.QueryContext(ctx, `SELECT candidate_key,range_start,old_keys FROM usage_correction_evidence
	  WHERE client='codex' AND kind='pending' AND record_family='codex_legacy' AND source_path=?`, p.entry.Path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	held := make(map[pendingReplayPosition][]string)
	for rows.Next() {
		position := pendingReplayPosition{path: p.entry.Path, family: "codex_legacy"}
		var raw string
		var old []string
		if err := rows.Scan(&position.candidate, &position.offset, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return nil, err
		}
		if old = slices.DeleteFunc(old, func(key string) bool { return !missing[key] }); len(old) > 0 {
			held[position] = old
		}
	}
	return held, rows.Err()
}

// Pin possible replacements to their own turn and, when available, the
// interval between two ordered unchanged records of the same source.
func replayOverlapByTurn(prior []replayUsageFact, events []Event, path string) map[pendingReplayPosition][]string {
	type anchor struct{ old, current int64 }
	type turnEvidence struct {
		anchors []anchor
		missing []replayUsageFact
	}
	type keyCapture struct {
		event Event
		count int
	}
	current := make(map[string]keyCapture, len(events))
	for _, e := range events {
		current[e.Key] = keyCapture{e, current[e.Key].count + 1}
	}
	turns := make(map[[2]string]*turnEvidence)
	for _, fact := range prior {
		key := [2]string{fact.session, fact.turn}
		turn := turns[key]
		if turn == nil {
			turn = &turnEvidence{}
			turns[key] = turn
		}
		capture := current[fact.key]
		if capture.count == 0 {
			turn.missing = append(turn.missing, fact)
			continue
		}
		vector := replayUsageVector(capture.event)
		vector.Session = ""
		if capture.count == 1 && fact.source == path && vector == fact.vector {
			turn.anchors = append(turn.anchors, anchor{fact.offset, capture.event.SourceOffset})
		}
	}
	overlaps := make(map[pendingReplayPosition][]string)
	for _, turn := range turns {
		sort.Slice(turn.anchors, func(i, j int) bool { return turn.anchors[i].current < turn.anchors[j].current })
		for i := 1; i < len(turn.anchors); i++ {
			if turn.anchors[i].old <= turn.anchors[i-1].old {
				turn.anchors = nil
				break
			}
		}
	}
	for _, e := range events {
		turn := turns[[2]string{e.SessionID, e.EventID}]
		if turn == nil || len(turn.missing) == 0 {
			continue
		}
		index := sort.Search(len(turn.anchors), func(i int) bool { return turn.anchors[i].current >= e.SourceOffset })
		pos := replayPosition(e, "codex_legacy")
		for _, fact := range turn.missing {
			if fact.source == path && index > 0 && index < len(turn.anchors) &&
				(fact.offset <= turn.anchors[index-1].old || fact.offset >= turn.anchors[index].old) {
				continue
			}
			overlaps[pos] = append(overlaps[pos], fact.key)
		}
	}
	return overlaps
}

// A cumulative-only delta cannot bridge a removed record. An unchanged
// endpoint after all potentially missing records restores continuity. A
// producer's independently matching last-usage vector needs no endpoint.
func legacyReplayCumulativeGaps(prior []replayUsageFact, events []Event, path string) map[pendingReplayPosition][]string {
	byKey := make(map[string]replayUsageFact, len(prior))
	seen := make(map[string]bool, len(events))
	for _, e := range events {
		seen[e.Key] = true
	}
	type missingScope struct {
		keys []string
		last int64
	}
	missing := make(map[string]missingScope)
	for _, fact := range prior {
		if fact.source == path && codexResponseDigest(fact.key) == "" {
			byKey[fact.key] = fact
		}
		if !seen[fact.key] {
			scope := missing[fact.session]
			scope.keys = append(scope.keys, fact.key)
			if fact.source != path {
				scope.last = math.MaxInt64
			} else {
				scope.last = max(scope.last, fact.offset)
			}
			missing[fact.session] = scope
		}
	}
	gaps := make(map[pendingReplayPosition][]string)
	anchored := make(map[string]bool)
	for _, e := range events {
		scope := missing[e.SessionID]
		if len(scope.keys) == 0 || anchored[e.SessionID] {
			continue
		}
		vector := replayUsageVector(e)
		vector.Session = ""
		if fact, exists := byKey[e.Key]; exists && fact.offset > scope.last && fact.vector == vector {
			anchored[e.SessionID] = true
		}
		if e.Facts == nil || e.Facts.Association != "last_usage_matches_admitted_counts" {
			gaps[replayPosition(e, "codex_legacy")] = scope.keys
		}
	}
	return gaps
}

// A candidate's position may move after a verified reread. A unique old
// candidate at this source can be replaced using its captured version.
func putReplayPending(ctx context.Context, tx *sql.Tx, next store.PendingUsageEvidence) error {
	items, err := store.FindPendingUsageEvidence(ctx, tx, store.UsageEvidenceScope{
		Client: next.Client, Thread: next.Thread, RangeEnd: math.MaxInt64,
	}, "")
	if err != nil {
		return err
	}
	var previous *store.PendingUsageEvidence
	for i := range items {
		item := &items[i]
		// Repeated native steps share a key, but each disputed offset
		// carries its own evidence until resolved or absent on full replay.
		if next.Client == "antigravity" && item.RangeStart != next.RangeStart {
			continue
		}
		if item.SourcePath != next.SourcePath || item.RecordFamily != next.RecordFamily || item.CandidateKey != next.CandidateKey {
			continue
		}
		if previous != nil {
			return store.PutPendingUsageEvidence(ctx, tx, next)
		}
		previous = item
	}
	if previous == nil {
		return store.PutPendingUsageEvidence(ctx, tx, next)
	}
	return store.ReplacePendingUsageEvidence(ctx, tx, *previous, next)
}

type pendingReplayPosition struct {
	path, family, candidate string
	offset                  int64
}

// Read a set of evidence versions before making any clearing decision. Each
// candidate is independent, even when several refer to the same old key.
func clearReplayEvidence(ctx context.Context, tx *sql.Tx, client sourceid.Client, inventoryID, where string, args []any, keep func(pendingReplayPosition) bool) error {
	args = append([]any{client}, args...)
	rows, err := tx.QueryContext(ctx, `SELECT evidence_key,evidence_version,source_path,record_family,candidate_key,range_start
	  FROM usage_correction_evidence WHERE client=? AND kind='pending' AND (`+where+`)`, args...)
	if err != nil {
		return err
	}
	type versionedKey struct {
		key, path string
		version   int64
	}
	var stale []versionedKey
	for rows.Next() {
		var item versionedKey
		var location pendingReplayPosition
		if err := rows.Scan(&item.key, &item.version, &location.path, &location.family, &location.candidate, &location.offset); err != nil {
			rows.Close()
			return err
		}
		if !keep(location) {
			item.path = location.path
			stale = append(stale, item)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	sources := make(map[string]bool)
	for _, item := range stale {
		sources[item.path] = true
		if err := store.ClearPendingUsageEvidence(ctx, tx, client, item.key, item.version); err != nil {
			return err
		}
	}
	for path := range sources {
		if err := store.RefreshUsageEvidenceCoverage(ctx, tx, inventoryID, client, path); err != nil {
			return err
		}
	}
	return nil
}

func replayPosition(event Event, family string) pendingReplayPosition {
	return pendingReplayPosition{event.SourcePath, family, event.Key, event.SourceOffset}
}

var errConflictingReplay = errors.New("replayed usage disagrees with a committed fact")

func (p *preparedSource) includeMissingLegacyCopies(ctx context.Context, tx *sql.Tx, missing *map[[2]string][]string) error {
	if len(p.events) == 0 {
		return nil
	}
	var sessions []string
	seen := make(map[string]bool, len(p.events))
	for _, event := range p.events {
		sessions = append(sessions, event.SessionID)
		seen[event.Key] = true
	}
	payload, err := json.Marshal(sessions)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id FROM
		(SELECT DISTINCT value FROM json_each(?)) j CROSS JOIN usage_events e ON e.client='codex' AND e.session_id=j.value
		LEFT JOIN usage_source_files f ON f.path=e.source_path
		WHERE e.event_key GLOB 'codex:*' AND e.event_key NOT GLOB 'codex:response:*'
		  AND e.source_path NOT IN (?,?) AND (e.source_path GLOB 'detached:*' OR f.changed_at<0)`,
		string(payload), p.entry.Path, sourceid.Detached(p.entry.sourceKey()).Stored)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var turn [2]string
		if err := rows.Scan(&key, &turn[0], &turn[1]); err != nil {
			return err
		}
		if !seen[key] {
			if *missing == nil {
				*missing = make(map[[2]string][]string)
			}
			(*missing)[turn] = append((*missing)[turn], key)
		}
	}
	return rows.Err()
}

type replayKeyState uint8

const (
	replayUnbooked replayKeyState = iota
	replayCommitted
	replayAlias
)

func (p *preparedSource) findReplayKeys(ctx context.Context, tx *sql.Tx) (map[string]replayKeyState, error) {
	if p.entry.Client != "codex" || len(p.events) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(p.events))
	for _, e := range p.events {
		keys = append(keys, e.Key)
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH keys AS (SELECT DISTINCT value FROM json_each(?))
	SELECT e.event_key,1 FROM keys CROSS JOIN usage_events e ON e.event_key=keys.value AND e.client='codex'
	UNION ALL
	SELECT a.evidence_key,2 FROM keys CROSS JOIN usage_correction_evidence a
	  ON a.client='codex' AND a.kind='alias' AND a.evidence_key=keys.value
	  JOIN usage_events e ON e.event_key=a.canonical_key AND e.client=a.client`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string]replayKeyState)
	for rows.Next() {
		var key string
		var state replayKeyState
		if err := rows.Scan(&key, &state); err != nil {
			return nil, err
		}
		found[key] = max(found[key], state)
	}
	return found, rows.Err()
}

func (p *preparedSource) clearGenericReplayEvidence(ctx context.Context, tx *sql.Tx, admitted []Event, rejected map[int64]bool) error {
	if len(p.events) == 0 && !p.fullUsageReplay() {
		return nil
	}
	seen, resolved := make(map[pendingReplayPosition]bool, len(p.events)), make(map[pendingReplayPosition]bool, len(admitted))
	for _, e := range p.events {
		seen[replayPosition(e, "")] = true
	}
	for _, e := range admitted {
		if !rejected[e.SourceOffset] {
			resolved[replayPosition(e, "")] = true
		}
	}
	complete := p.fullUsageReplay() && p.replayComplete()
	return clearReplayEvidence(ctx, tx, sourceid.Client(p.entry.Client), p.coverageInventoryID, `source_path=? AND record_family<>'codex_response'`,
		[]any{p.entry.Path}, func(pos pendingReplayPosition) bool {
			pos.family = ""
			return !resolved[pos] && (!complete || seen[pos])
		})
}

func hasEarlierClaudeReplayEvidence(ctx context.Context, q usageQueryer, path string, cursor int64, events []Event) (bool, error) {
	keys := make([]string, 0, len(events))
	for _, event := range events {
		keys = append(keys, event.Key)
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return false, err
	}
	var revisit bool
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence
	  WHERE client='claude' AND kind='pending' AND source_path=? AND range_start<?
	  AND candidate_key IN (SELECT value FROM json_each(?)))`, path, cursor, string(raw)).Scan(&revisit)
	return revisit, err
}

func finalClaudeReplayEvents(events []Event) ([]Event, map[string][]Event) {
	if len(events) < 2 {
		return events, nil
	}
	last := make(map[string]int, len(events))
	for i, event := range events {
		last[event.Key] = i
	}
	if len(last) == len(events) {
		return events, nil
	}
	final := make([]Event, 0, len(last))
	snapshots := make(map[string][]Event)
	for i, event := range events {
		if last[event.Key] == i {
			// Every line of a message belongs to its request.
			for earlier := snapshots[event.Key]; event.RequestID == "" && len(earlier) > 0; earlier = earlier[:len(earlier)-1] {
				event.RequestID = earlier[len(earlier)-1].RequestID
			}
			final = append(final, event)
		} else {
			snapshots[event.Key] = append(snapshots[event.Key], event)
		}
	}
	return final, snapshots
}

// An exact earlier snapshot in this capture links the booked charge to its
// final revision even when a rewrite or copy has changed its source offset.
func (p *preparedSource) provesClaudeStreamCompletion(key string, oldAt time.Time, oldModel string, prior store.UsageEvidenceVector) bool {
	for _, snapshot := range p.claudeReplaySnapshots[key] {
		if snapshot.Model != oldModel {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, snapshot.EventAt)
		if err != nil || !stamp.Equal(oldAt) {
			continue
		}
		vector := replayUsageVector(snapshot)
		vector.Session, vector.EventAt, vector.Model = "", "", ""
		if vector == prior {
			return true
		}
	}
	return false
}
