package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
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
	result, err := tx.ExecContext(ctx, `UPDATE usage_events SET source_path=?
		WHERE client=? AND event_key=? AND source_path=?`, history, client, key, path)
	if err != nil {
		return err
	}
	// The other form of a double write can already have replaced this event.
	// Evidence for a key that is not an event makes a backup unrestorable.
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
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

// The unary plus keeps the client out of index selection. Without it SQLite
// prefers the (client, session_id) index and reads every event of the client
// for each source. Rows come in no particular order: callers look them up by
// key, and the old keys of pending evidence are sorted when stored.
const replayFactsForSourceSQL = `SELECT event_key,session_id,event_id,source_offset,source_path,event_at,model,
		input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens
		FROM usage_events
		WHERE +client=? AND source_path IN (?,?)`

func replayFactsForSource(ctx context.Context, tx *sql.Tx, entry InventoryEntry) ([]replayUsageFact, error) {
	rows, err := tx.QueryContext(ctx, replayFactsForSourceSQL, entry.Client, entry.Path, sourceid.Detached(entry.sourceKey()).Stored)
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

// renameRederivedLegacy gives a stored legacy fact the key a newer parser
// revision derives from the same record. Codex fork and subagent rollouts are
// the known case: an older revision charged a child's own turns to the
// inherited parent session, the current one to the child thread, and the
// session is part of the legacy key.
//
// The source path and offset name the same bytes only inside the prefix this
// read compared in full. There, a new legacy event at the offset must equal
// the stored fact in every column, or the legacy half of a native double write
// must have its time, tokens and model. Each side must hold one record at the
// offset. The old key becomes an alias of the new one, so a later copy of it
// is never counted again, and the same-key and double-write rules then settle
// the fact once. An unfinished or damaged line elsewhere does not matter: the
// checkpoint still moves to the current revision, so a pair skipped here would
// stay counted twice.
//
// A pair that agrees without that proof, in a rewritten source or without a
// known older revision, is neither merged nor added up. p.unprovedLegacy makes its new half wait.
func (p *preparedSource) renameRederivedLegacy(ctx context.Context, tx *sql.Tx, prior []replayUsageFact, affected map[string][2]string) ([]replayUsageFact, error) {
	if p.entry.Client != "codex" || !p.found || !p.reset {
		return prior, nil
	}
	olderRevision := p.checkpoint.parserVersion != replayParserVersion &&
		p.checkpoint.parserVersion < currentUsageRevision(p.entry.Client)
	derived, present := p.legacyDerivations()
	stored := make(map[string]bool, len(prior))
	// A detached row belongs to an earlier generation of the source, whose
	// offsets this read did not verify. It can only make a record wait.
	own, detached := make(map[int64][]int), make(map[int64][]int)
	for i, fact := range prior {
		stored[fact.key] = true
		if !legacyUsageKey(fact.key) {
			continue
		}
		if fact.source == p.entry.Path {
			own[fact.offset] = append(own[fact.offset], i)
		} else if !present[fact.key] {
			detached[fact.offset] = append(detached[fact.offset], i)
		}
	}
	var renamed []string
	for offset, news := range derived {
		news = slices.CompactFunc(news, func(a, b legacyDerivation) bool { return a.key == b.key })
		olds, proved := own[offset], olderRevision && offset < p.provedPrefix
		proved = proved && len(olds) == 1 && len(news) == 1
		for _, next := range news {
			if stored[next.key] {
				continue
			}
			for _, i := range slices.Concat(olds, detached[offset]) {
				old := &prior[i]
				if present[old.key] || !p.sameLegacyRecord(old.vector, next) {
					continue
				}
				if !proved || old.source != p.entry.Path {
					p.holdLegacy(next.key, old.key)
					continue
				}
				var taken bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE event_key=?)
				  OR EXISTS(SELECT 1 FROM usage_correction_evidence WHERE client='codex' AND kind='alias' AND evidence_key IN (?,?))`,
					next.key, next.key, old.key).Scan(&taken); err != nil {
					return nil, err
				}
				if taken {
					continue
				}
				if err := renameLegacyFact(ctx, tx, old.key, next.key, next.session, next.turn, p.entry.Path, old.offset, old.session); err != nil {
					return nil, err
				}
				// affected already holds the sessions this source was charged to.
				affected["codex\x00"+next.session] = [2]string{"codex", next.session}
				renamed = append(renamed, old.key)
				old.key, old.session, old.turn = next.key, next.session, next.turn
				stored[next.key] = true
				break
			}
		}
	}
	return prior, p.replayHeldCopies(ctx, tx, renamed)
}

// legacyDerivation is one legacy record this read yields: an event of its own,
// or the legacy half of a native double write.
type legacyDerivation struct {
	key, session, turn string
	event              *Event
	usage              *codexTokenVector
	model              string
}

func legacyUsageKey(key string) bool {
	return strings.HasPrefix(key, "codex:") && codexResponseDigest(key) == ""
}

// legacyDerivations returns the legacy records of this read by offset, and
// every legacy key it yields.
func (p *preparedSource) legacyDerivations() (map[int64][]legacyDerivation, map[string]bool) {
	derived := make(map[int64][]legacyDerivation)
	present := make(map[string]bool, len(p.events))
	for i := range p.events {
		e := &p.events[i]
		present[e.Key] = true
		if e.SourcePath == p.entry.Path && legacyUsageKey(e.Key) {
			derived[e.SourceOffset] = append(derived[e.SourceOffset], legacyDerivation{key: e.Key, session: e.SessionID, turn: e.EventID, event: e})
		}
	}
	for _, candidates := range p.codexResponses {
		for _, c := range candidates {
			if c.LegacyKey == "" {
				continue
			}
			present[c.LegacyKey] = true
			parts := strings.SplitN(strings.TrimPrefix(c.LegacyKey, "codex:"), ":", 3)
			if c.Kind != codexExecution || c.Source != p.entry.Path || c.Usage == nil || len(parts) != 3 {
				continue
			}
			derived[c.LegacyOffset] = append(derived[c.LegacyOffset], legacyDerivation{key: c.LegacyKey, session: parts[0], turn: parts[1], usage: c.Usage, model: c.Model})
		}
	}
	return derived, present
}

func (p *preparedSource) sameLegacyRecord(old store.UsageEvidenceVector, next legacyDerivation) bool {
	if next.event != nil {
		return sameLegacyMeasurement(old, *next.event)
	}
	return sameInstant(old.EventAt, p.codexLegacyTimes[next.key]) &&
		next.usage.matchesAdmitted(map[string]int64{"input_tokens": old.Input,
			"cached_input_tokens": old.CachedInput, "output_tokens": old.Output, "cache_write_tokens": old.Write}) &&
		old.Read == 0 && old.Creation == 0 && old.Write5m == 0 && old.Write1h == 0 &&
		(old.Model == "" || next.model == "" || old.Model == next.model)
}

func (p *preparedSource) holdLegacy(next, old string) {
	if p.unprovedLegacy == nil {
		p.unprovedLegacy = make(map[string]string)
	}
	p.unprovedLegacy[next] = old
}

// holdRelocatedLegacy makes a record wait while the same record is still
// counted from another source under the session an older revision gave it.
// That happens when an exact copy is published before the source that holds
// the old key, or when a rollout was archived between the last scan of the
// old release and the first one of this release. Another source proves no
// rename, so the counted fact stays. A session_meta of this source must name
// the stored session, and turn, instant, model and every measured column must
// agree. Reports whether any record of this read has to wait.
func (p *preparedSource) holdRelocatedLegacy(ctx context.Context, tx *sql.Tx) (bool, error) {
	owner := p.state.codexRollout.Meta.Owner
	if len(p.codexSessions) == 0 || len(p.codexSessions) == 1 && p.codexSessions[owner] {
		return false, nil
	}
	derived, present := p.legacyDerivations()
	byTime := make(map[string][]legacyDerivation)
	for _, records := range derived {
		for _, next := range records {
			at := p.codexLegacyTimes[next.key]
			if next.event != nil {
				at = next.event.EventAt
			}
			if at = codexTime(at); at != "" {
				byTime[at] = append(byTime[at], next)
			}
		}
	}
	if len(byTime) == 0 {
		return false, nil
	}
	times, err := json.Marshal(slices.Collect(maps.Keys(byTime)))
	if err != nil {
		return false, err
	}
	// The unary plus keeps the planner on the event_at index.
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.event_at,e.model,
		e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,
		e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens
		FROM json_each(?) j CROSS JOIN usage_events e ON e.event_at=j.value
		WHERE +e.client='codex' AND e.event_key GLOB 'codex:*' AND e.event_key NOT GLOB 'codex:response:*'
		  AND e.source_path NOT IN (?,?)`, string(times), p.entry.Path, sourceid.Detached(p.entry.sourceKey()).Stored)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	held := false
	for rows.Next() {
		var key, session, turn string
		var v store.UsageEvidenceVector
		if err := rows.Scan(&key, &session, &turn, &v.EventAt, &v.Model, &v.Input, &v.CachedInput, &v.Output,
			&v.Read, &v.Creation, &v.Write5m, &v.Write1h, &v.Write); err != nil {
			return false, err
		}
		if present[key] || !p.codexSessions[session] {
			continue
		}
		for _, next := range byTime[v.EventAt] {
			if next.session != session && next.turn == turn && p.sameLegacyRecord(v, next) {
				p.holdLegacy(next.key, key)
				held = true
			}
		}
	}
	return held, rows.Err()
}

// replayHeldCopies schedules a reread, at the next scan, of the sources whose
// records wait for one of the renamed keys. They then join the renamed event.
func (p *preparedSource) replayHeldCopies(ctx context.Context, tx *sql.Tx, renamed []string) error {
	if len(renamed) == 0 {
		return nil
	}
	keys, err := json.Marshal(renamed)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT source_path FROM usage_correction_evidence
	  WHERE client='codex' AND kind='pending' AND source_path<>? AND EXISTS(SELECT 1 FROM json_each(old_keys) o
	    WHERE o.value IN (SELECT value FROM json_each(?)))`, p.entry.Path, string(keys))
	if err != nil {
		return err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, path := range paths {
		if err := ingest.MarkReplayWithEvidence(ctx, tx, sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path), ingest.DomainUsage, ingest.ReasonEvidence, renamedKeyEvidence); err != nil {
			return err
		}
	}
	return nil
}

// unprovedLegacyKeys returns the stored keys that event may repeat through its
// legacy half in the source being read.
func (p *preparedSource) unprovedLegacyKeys(event Event) []string {
	var keys []string
	for _, proof := range event.Facts.codexResponse.Representations {
		if key := p.unprovedLegacy[proof.LegacyKey]; key != "" && proof.Source == p.entry.Path && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// renamedKeyPrefix marks the alias row that lists, in old_keys, every key
// renamed to the event it is an alias of. No event key has this form. Finding
// the aliases of an event by canonical_key would read all of them.
const renamedKeyPrefix = "codex-renamed:"

// renamedKeyEvidence marks a replay requested because a key a source waits
// for was renamed. It has no purpose once the source is gone.
const renamedKeyEvidence = "codex-renamed"

// renameLegacyFact moves one counted row and what hangs on its key to a new
// key in the publication transaction and records the old key as its alias.
func renameLegacyFact(ctx context.Context, tx *sql.Tx, oldKey, newKey, session, turn, path string, offset int64, oldSession string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,turn_index,
	  input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,
	  cache_write_tokens,source_path,source_offset,run_id)
	  SELECT ?,client,?,?,event_at,model,turn_index,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,
	  cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens,source_path,source_offset,run_id
	  FROM usage_events WHERE client='codex' AND event_key=? AND source_path=?`, newKey, session, turn, oldKey, path); err != nil {
		return err
	}
	for _, table := range []string{"usage_request_facts", "usage_run_bindings"} {
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET event_key=? WHERE event_key=?`, newKey, oldKey); err != nil {
			return err
		}
	}
	keys, err := moveRenamedKeys(ctx, tx, oldKey, newKey)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_events WHERE client='codex' AND event_key=?`, oldKey); err != nil {
		return err
	}
	encoded, err := json.Marshal(append(keys, oldKey))
	if err != nil {
		return err
	}
	for _, row := range [][2]string{{oldKey, "[]"}, {renamedKeyPrefix + newKey, string(encoded)}} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
		  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,old_keys)
		  VALUES('codex','alias',?,?,?,?,?,?,'codex-legacy',?)`,
			row[0], oldSession, offset, offset+1, path, newKey, row[1]); err != nil {
			return err
		}
	}
	return nil
}

// moveRenamedKeys points every key once renamed to oldKey at newKey, before
// oldKey itself stops being an event, and returns those keys.
func moveRenamedKeys(ctx context.Context, tx *sql.Tx, oldKey, newKey string) ([]string, error) {
	var encoded string
	err := tx.QueryRowContext(ctx, `DELETE FROM usage_correction_evidence
	  WHERE client='codex' AND kind='alias' AND evidence_key=? RETURNING old_keys`, renamedKeyPrefix+oldKey).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var keys []string
	if err == nil {
		err = json.Unmarshal([]byte(encoded), &keys)
	}
	for _, key := range keys {
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE usage_correction_evidence SET canonical_key=?
			  WHERE client='codex' AND kind='alias' AND evidence_key=?`, newKey, key)
		}
	}
	return keys, err
}

func sameInstant(a, b string) bool {
	x, err := time.Parse(time.RFC3339Nano, a)
	if err != nil {
		return false
	}
	y, err := time.Parse(time.RFC3339Nano, b)
	return err == nil && x.Equal(y)
}

// sameLegacyMeasurement compares every stored column. A stored time keeps
// its normalized spelling and the parser yields the source's own, so the
// instants are compared.
func sameLegacyMeasurement(old store.UsageEvidenceVector, e Event) bool {
	next := replayUsageVector(e)
	next.Session = ""
	if !sameInstant(old.EventAt, next.EventAt) {
		return false
	}
	old.EventAt, next.EventAt = "", ""
	return old == next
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
