package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// maxLogicalCursorBytes is the limit the session index also puts on a cursor.
const maxLogicalCursorBytes = 64 << 10

// notAFile is the stored size, cursor and record offset of a database source.
// Its position is the adapter cursor, never a byte offset.
const notAFile = -1

// ErrLogicalWrite reports a write that contradicts itself or the committed
// source, and that no retry with the same input can repair.
var ErrLogicalWrite = errors.New("invalid logical usage write")

// These refuse the records themselves. The whole member is rolled back, and
// nothing of it is counted, held or covered. Each one is an ErrLogicalWrite.
var (
	// ErrLogicalNoNativeID means a record without an identity its client
	// assigned. This entry cannot tell such a record from a repetition.
	ErrLogicalNoNativeID = fmt.Errorf("%w: a record has no native identity", ErrLogicalWrite)
	// ErrLogicalDuplicateKey means that one view of a database has a native
	// identity twice: in one source, or in two of them.
	ErrLogicalDuplicateKey = fmt.Errorf("%w: a native identity appears twice", ErrLogicalWrite)
	// ErrLogicalForeignKey means a key outside the client's namespace.
	ErrLogicalForeignKey = fmt.Errorf("%w: a record key is not in the client's namespace", ErrLogicalWrite)
)

// LogicalUsage is the usage domain's write entry for database sources. It
// writes facts, cursors and visibility in the caller's transaction and never
// decides whether a lineage continues: the store checks the registration
// version, round, epoch and capture generation the caller presents.
//
// It only accepts records with a native identity: one key is one execution, and
// a database has it in one place. Records are never compared under different
// keys. A new key counts. For a counted one, the first of these applies:
//
//   - The revision is known to be older: nothing changes.
//   - The record corrects the counted revision: it replaces the contribution.
//   - The amounts are equal: the counted record stays as it is, and moves here
//     if this database no longer has it in the source that held it.
//   - Otherwise the counted amount stays, and the record waits.
//
// Counted usage is never withdrawn. A record that is gone from its database is
// detached from the source, and a source that is gone is only hidden.
type LogicalUsage struct {
	core     *store.Store
	registry *ingest.Registry
}

// NewLogicalUsage uses the default registry when registry is nil.
func NewLogicalUsage(core *store.Store, registry *ingest.Registry) *LogicalUsage {
	if registry == nil {
		registry = ingest.DefaultRegistry()
	}
	return &LogicalUsage{core: core, registry: registry}
}

// LogicalMember is a committed database source.
type LogicalMember struct {
	Cursor, FormatID string
	FormatRevision   int
	// Absent is set after a complete enumeration without the source.
	Absent bool
}

// LogicalRecord is one metered record of a source.
type LogicalRecord struct {
	// Key starts with the client and a colon, and is built from NativeID, the
	// identity the client assigned. Both are required.
	Key, NativeID string
	// Revision identifies everything counted from the record. The adapter
	// defines it and compares it only for equality.
	Revision string
	// Corrects is the counted revision, as RecordRevision returned it, that the
	// caller proved this record to be newer than. Without it the record never
	// changes a counted amount, model, time or other fact, even if its revision
	// is unknown here. The write compares it with what is counted in its own
	// transaction. If that is another revision by now, nothing is proven.
	Corrects       string
	EventID, Model string
	// At is zero for a record without a reliable time. Such a record is
	// reported and not counted, because every stored event has a date.
	At        time.Time
	TurnIndex int
	Tokens    map[string]int64
	Facts     *RequestFacts
}

// LogicalMemberWrite is one source's change, from a complete read of it.
type LogicalMemberWrite struct {
	Mark           ingest.LogicalMark
	FormatID       string
	FormatRevision int
	// Cursor is opaque and at most 64 KiB.
	Cursor    string
	Session   string
	StartedAt time.Time
	// Records are the new, corrected and moved records. A record that brings
	// back a superseded revision changes nothing, whoever lists it. A counted
	// record that is not listed keeps what it counted.
	Records []LogicalRecord
	// Present lists the keys of every record the read found, and includes
	// Records. Counted records of this source it does not name are detached.
	// An emptied source has an empty list. Nil is refused, because only the
	// complete list proves where the database has a record.
	Present []string
	// Superseded are revisions known to be older than what their key counts
	// after this write, also those of Records. The key may be held by another
	// source, but must be counted. They are kept as long as the record,
	// without a limit. The revision a corrected record replaces is added
	// without being listed.
	Superseded []LogicalSuperseded
}

// LogicalSuperseded is an older revision of a counted record.
type LogicalSuperseded struct{ Key, Revision string }

// LogicalWriteResult counts what a write changed.
type LogicalWriteResult struct {
	// Corrected records replaced what was counted or moved it to another
	// session.
	New, Corrected, Detached int
	// Pending records have another amount than counted without being proven
	// newer. Nothing changed for them, and their source's coverage stays
	// incomplete.
	Pending int
	// Undated records were not counted.
	Undated int
}

func (r *LogicalWriteResult) add(other LogicalWriteResult) {
	r.New += other.New
	r.Corrected += other.Corrected
	r.Detached += other.Detached
	r.Pending += other.Pending
	r.Undated += other.Undated
}

// Members returns every committed source of a lineage by stored key,
// including the absent ones.
func (l *LogicalUsage) Members(ctx context.Context, client sourceid.Client, lineage string) (map[string]LogicalMember, error) {
	rows, err := l.core.DB.QueryContext(ctx, `SELECT path,adapter_cursor,format_id,parser_version,changed_at<0
	  FROM usage_source_files WHERE client=? AND source_kind=? AND identity=?`, client, sourceid.DBSession, lineage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := map[string]LogicalMember{}
	for rows.Next() {
		var key string
		var member LogicalMember
		if err := rows.Scan(&key, &member.Cursor, &member.FormatID, &member.FormatRevision, &member.Absent); err != nil {
			return nil, err
		}
		members[key] = member
	}
	return members, rows.Err()
}

// RecordRevision returns the revision a record key counts, and whether the
// given revision is an older one that was replaced. Counted is empty for a key
// that was never counted, which includes undated records. A caller that can
// prove a record newer than the counted revision passes that one as the
// record's Corrects.
func (l *LogicalUsage) RecordRevision(ctx context.Context, tx *sql.Tx, client sourceid.Client, key, revision string) (counted string, superseded bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(f.facts_json,'$.logical_revision'),''),
	    EXISTS(SELECT 1 FROM json_each(f.facts_json,'$.logical_superseded') WHERE value=?3)
	  FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.client=?1 AND e.event_key=?2`,
		client, key, revision).Scan(&counted, &superseded)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return counted, superseded, err
}

// MarkAbsent hides sources that a complete enumeration no longer lists. It
// keeps their usage and cursors. A pending record of such a source can no
// longer be resolved, so its wait ends with it.
func (l *LogicalUsage) MarkAbsent(ctx context.Context, tx *sql.Tx, client sourceid.Client, keys []string) error {
	for _, key := range keys {
		if err := expectOneRow(tx.ExecContext(ctx, `UPDATE usage_source_files SET changed_at=MIN(changed_at,-2)
		  WHERE path=? AND client=? AND source_kind=?`, key, client, sourceid.DBSession)); err != nil {
			return err
		}
		if err := clearReplayEvidence(ctx, tx, client, "", "source_path=?", []any{key},
			func(pendingReplayPosition) bool { return false }); err != nil {
			return err
		}
	}
	return nil
}

func expectOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed != 1 {
		return ErrLogicalWrite
	}
	return err
}

func (w *LogicalMemberWrite) validate() error {
	key, ok := sourceid.ParseStored(w.Mark.Key.Stored, sourceid.RowIdentity{Client: w.Mark.Key.Client, Kind: sourceid.DBSession})
	if !ok || key != w.Mark.Key || w.Mark.Domain != ingest.DomainUsage || w.Mark.Lineage == "" ||
		w.Session == "" || w.FormatID == "" || len(w.Cursor) > maxLogicalCursorBytes {
		return ErrLogicalWrite
	}
	if w.Present == nil {
		return fmt.Errorf("%w: a write needs the complete record set", ErrLogicalWrite)
	}
	prefix := string(w.Mark.Key.Client) + ":"
	owned := func(key string) bool { return len(key) > len(prefix) && strings.HasPrefix(key, prefix) }
	present := make(map[string]bool, len(w.Present))
	for _, key := range w.Present {
		if !owned(key) {
			return ErrLogicalForeignKey
		}
		if present[key] {
			return ErrLogicalDuplicateKey
		}
		present[key] = true
	}
	seen, native := make(map[string]bool, len(w.Records)), make(map[string]bool, len(w.Records))
	for _, record := range w.Records {
		switch {
		case record.NativeID == "":
			return ErrLogicalNoNativeID
		case !owned(record.Key):
			return ErrLogicalForeignKey
		case seen[record.Key] || native[record.NativeID]:
			return ErrLogicalDuplicateKey
		case record.Revision == "" || !present[record.Key]:
			return ErrLogicalWrite
		}
		seen[record.Key], native[record.NativeID] = true, true
		for name, count := range record.Tokens {
			if count < 0 || !slices.Contains(tokenNames, name) {
				return fmt.Errorf("%w: token count %q", ErrLogicalWrite, name)
			}
		}
	}
	for _, old := range w.Superseded {
		if !owned(old.Key) {
			return ErrLogicalForeignKey
		}
		if old.Revision == "" {
			return ErrLogicalWrite
		}
	}
	return nil
}

func (w *LogicalMemberWrite) event(record LogicalRecord) Event {
	facts := RequestFacts{}
	if record.Facts != nil {
		facts = *record.Facts
	}
	facts.logicalRevision = record.Revision
	return Event{Key: record.Key, Client: string(w.Mark.Key.Client), SessionID: w.Session, EventID: record.EventID,
		EventAt: record.At.UTC().Format(time.RFC3339Nano), Model: record.Model, SourcePath: w.Mark.Key.Stored,
		SourceOffset: notAFile, TurnIndex: record.TurnIndex, Tokens: record.Tokens, Facts: &facts}
}

// logicalWriter is one WriteMember call.
type logicalWriter struct {
	*LogicalMemberWrite
	registry *ingest.Registry
	ctx      context.Context
	tx       *sql.Tx
	client   sourceid.Client
	path     string
	detached string
	present  map[string]bool
	older    map[LogicalSuperseded]bool
	counted  map[string]bool
	affected map[string][2]string
	result   LogicalWriteResult
}

// WriteMember stores one source's records and cursor, and makes an absent
// source visible again. The caller commits its coverage in the same
// transaction.
func (l *LogicalUsage) WriteMember(ctx context.Context, tx *sql.Tx, write LogicalMemberWrite) (LogicalWriteResult, error) {
	if err := write.validate(); err != nil {
		return LogicalWriteResult{}, err
	}
	w := logicalWriter{LogicalMemberWrite: &write, registry: l.registry, ctx: ctx, tx: tx, client: write.Mark.Key.Client,
		path: write.Mark.Key.Stored, detached: sourceid.Detached(write.Mark.Key).Stored, present: map[string]bool{}, older: map[LogicalSuperseded]bool{},
		counted: map[string]bool{}, affected: map[string][2]string{}}
	if err := w.run(); err != nil {
		return LogicalWriteResult{}, err
	}
	return w.result, nil
}

func (w *logicalWriter) run() error {
	for _, key := range w.Present {
		w.present[key] = true
	}
	for _, old := range w.Superseded {
		w.older[old] = true
	}
	if err := w.unique(); err != nil {
		return err
	}
	if err := w.settleOwn(); err != nil {
		return err
	}
	for _, record := range w.Records {
		if record.At.IsZero() {
			w.result.Undated++
		} else if err := w.write(record); err != nil {
			return err
		}
	}
	if err := w.supersede(); err != nil {
		return err
	}
	if err := w.clearPending(); err != nil {
		return err
	}
	if err := w.saveSource(); err != nil {
		return err
	}
	return rebuildSessions(w.ctx, w.tx, w.affected)
}

// unique refuses a key that another source of this view of the database has
// as well. That source is in the current round, holds the counted record, and
// was read in the round or is unchanged since its last read. A complete read
// would have detached what it no longer has. One whose changed content is
// still to be read proves nothing yet, and refuses the key itself if it turns
// out to have it.
func (w *logicalWriter) unique() error {
	keys, err := json.Marshal(w.Present)
	if err != nil {
		return err
	}
	var twice bool
	err = w.tx.QueryRowContext(w.ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?1) k CROSS JOIN usage_events e ON e.event_key=k.value
	  JOIN usage_source_files s ON s.path=e.source_path
	  JOIN domain_coverage_heads h JOIN source_domain_checkpoints c ON c.inventory_id=h.inventory_id AND c.source_path=s.path
	  WHERE e.client=?2 AND s.path<>?3 AND s.client=?2 AND s.identity=?4
	    AND (c.committed_token=c.captured_token OR c.captured_token=(SELECT p.committed_token
	      FROM inventory_runs r CROSS JOIN source_domain_checkpoints p ON p.inventory_id=r.inventory_id AND p.source_path=s.path
	      WHERE r.inventory_id<>h.inventory_id AND p.committed_token IS NOT NULL ORDER BY r.captured_at DESC,r.inventory_id DESC LIMIT 1)))`,
		string(keys), w.client, w.path, w.Mark.Lineage).Scan(&twice)
	if err == nil && twice {
		return ErrLogicalDuplicateKey
	}
	return err
}

// sourceFactsSQL finds a source's facts, also the detached ones. They keep the
// session they were booked to when the source is booked to another one, so
// they are found by source alone. The unary plus keeps the client, which
// matches most of the table, from deciding the index.
const sourceFactsSQL = `SELECT event_key,session_id,source_path FROM usage_events WHERE +client=? AND source_path IN (?,?)`

// settleOwn detaches the source's counted records that the read no longer
// has, and returns the detached ones it has again.
func (w *logicalWriter) settleOwn() error {
	type fact struct{ key, session, source string }
	rows, err := w.tx.QueryContext(w.ctx, sourceFactsSQL, w.client, w.path, w.detached)
	if err != nil {
		return err
	}
	defer rows.Close()
	var facts []fact
	for rows.Next() {
		var f fact
		if err := rows.Scan(&f.key, &f.session, &f.source); err != nil {
			return err
		}
		facts = append(facts, f)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, f := range facts {
		switch present := w.present[f.key]; {
		case present && f.source == w.detached:
			err = w.attach(f.key)
		case !present && f.source == w.path:
			err = detachUsageFact(w.ctx, w.tx, w.client, f.key, w.path, f.session, w.family(f.key), 0, 0)
			w.result.Detached++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *logicalWriter) family(key string) string {
	if name := w.registry.UsageFamily(ingest.FactIdentity{Client: w.client, FormatID: w.FormatID, EventKey: key}).Name; name != "" {
		return name
	}
	return string(w.client) + "-record"
}

func (w *logicalWriter) touch(session string) {
	w.affected[string(w.client)+"\x00"+session] = [2]string{string(w.client), session}
}

func (w *logicalWriter) insert(event Event) error {
	facts, err := encodeRequestFacts(event)
	if err != nil {
		return err
	}
	if err := expectOneRow(w.tx.ExecContext(w.ctx, upsertUsageEventSQL, usageEventValues(event)...)); err != nil {
		return err
	}
	if _, err := w.tx.ExecContext(w.ctx, upsertRequestFactsSQL, event.Key, facts.String); err != nil {
		return err
	}
	w.touch(event.SessionID)
	w.result.New++
	w.counted[event.Key] = true
	return nil
}

// write counts a new record, or settles it with what its key counts.
func (w *logicalWriter) write(record LogicalRecord) error {
	event := w.event(record)
	var prior Event
	var turn sql.NullInt64
	var stored sql.NullString
	var vector store.UsageEvidenceVector
	var elsewhere bool
	err := w.tx.QueryRowContext(w.ctx, `SELECT e.client,e.session_id,e.event_id,e.event_at,e.model,e.turn_index,e.source_path,
	  e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,
	  e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,f.facts_json,
	  EXISTS(SELECT 1 FROM usage_source_files s WHERE s.path=e.source_path AND s.identity<>? AND s.changed_at>=0)
	  FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.event_key=?`, w.Mark.Lineage, record.Key).Scan(
		&prior.Client, &prior.SessionID, &prior.EventID, &prior.EventAt, &prior.Model, &turn, &prior.SourcePath,
		&vector.Input, &vector.CachedInput, &vector.Output, &vector.Read, &vector.Creation,
		&vector.Write5m, &vector.Write1h, &vector.Write, &stored, &elsewhere)
	if errors.Is(err, sql.ErrNoRows) {
		return w.insert(event)
	}
	if err != nil {
		return err
	}
	if prior.Client != event.Client {
		return ErrLogicalForeignKey
	}
	var priorFacts RequestFacts
	if stored.Valid {
		if err := priorFacts.Scan(stored.String); err != nil {
			return err
		}
	}
	vector.Session, vector.Model, vector.EventAt = prior.SessionID, prior.Model, prior.EventAt
	next, current := replayUsageVector(event), priorFacts.logicalRevision
	changed, moved := false, prior.SourcePath != event.SourcePath
	switch {
	case record.Revision != current && (slices.Contains(priorFacts.logicalSuperseded, record.Revision) ||
		w.older[LogicalSuperseded{record.Key, record.Revision}]):
		moved = false
	case record.Corrects != "" && record.Corrects == current:
		event.Facts.logicalSuperseded = supersededRevisions(priorFacts, record.Revision, current)
		facts, err := encodeRequestFacts(event)
		if err != nil {
			return err
		}
		changed = vector != next || prior.EventID != event.EventID || int(turn.Int64) != event.TurnIndex || stored != facts
		if !changed && !moved {
			break
		}
		if err := expectOneRow(w.tx.ExecContext(w.ctx, replaceUsageEventSQL, append(usageEventValues(event)[2:], event.Key, event.Client)...)); err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, upsertRequestFactsSQL, event.Key, facts.String); err != nil {
			return err
		}
	case !sameAmount(vector, next):
		return w.hold(event)
	case elsewhere:
		// Another database still has it. Nothing proves that it moved.
		moved = false
	default:
		changed = prior.SessionID != event.SessionID
		if !changed && !moved {
			break
		}
		if err := expectOneRow(w.tx.ExecContext(w.ctx, `UPDATE usage_events SET session_id=?,source_path=? WHERE event_key=? AND client=?`,
			event.SessionID, event.SourcePath, event.Key, event.Client)); err != nil {
			return err
		}
	}
	if changed || moved {
		if err := w.dropDetached(event.Key); err != nil {
			return err
		}
		w.touch(prior.SessionID)
		w.touch(event.SessionID)
	}
	if changed {
		w.result.Corrected++
	}
	w.counted[event.Key] = true
	return nil
}

// sameAmount compares what is metered. A session is no amount, and another
// time alone is not a dispute: the counted one stays.
func sameAmount(a, b store.UsageEvidenceVector) bool {
	a.Session, a.EventAt, b.Session, b.EventAt = "", "", "", ""
	return a == b
}

// supersededRevisions adds older revisions to those a record already
// replaced. What the record counts now is never one of them.
func supersededRevisions(facts RequestFacts, current string, older ...string) []string {
	revisions := slices.Clone(facts.logicalSuperseded)
	for _, revision := range older {
		if revision != "" && !slices.Contains(revisions, revision) {
			revisions = append(revisions, revision)
		}
	}
	return slices.DeleteFunc(revisions, func(revision string) bool { return revision == current })
}

// supersede stores the listed revisions with the facts of their records.
func (w *logicalWriter) supersede() error {
	older := map[string][]string{}
	for _, old := range w.Superseded {
		older[old.Key] = append(older[old.Key], old.Revision)
	}
	for key, revisions := range older {
		var facts RequestFacts
		err := w.tx.QueryRowContext(w.ctx, `SELECT f.facts_json FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key)
		  WHERE e.event_key=? AND e.client=?`, key, w.client).Scan(&facts)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: a superseded revision of a record that is not counted", ErrLogicalWrite)
		}
		if err != nil {
			return err
		}
		next := supersededRevisions(facts, facts.logicalRevision, revisions...)
		if slices.Equal(next, facts.logicalSuperseded) {
			continue
		}
		facts.logicalSuperseded = next
		encoded, err := encodeRequestFacts(Event{Facts: &facts, EventAt: facts.ObservedAt})
		if err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, upsertRequestFactsSQL, key, encoded.String); err != nil {
			return err
		}
	}
	return nil
}

// attach returns a detached record to its source after it reappeared.
func (w *logicalWriter) attach(key string) error {
	if err := expectOneRow(w.tx.ExecContext(w.ctx, `UPDATE usage_events SET source_path=? WHERE event_key=? AND client=? AND source_path=?`,
		w.path, key, w.client, w.detached)); err != nil {
		return err
	}
	return w.dropDetached(key)
}

func (w *logicalWriter) dropDetached(key string) error {
	_, err := w.tx.ExecContext(w.ctx, `DELETE FROM usage_correction_evidence WHERE client=? AND kind='detached' AND evidence_key=?`, w.client, key)
	return err
}

// hold keeps a counted amount that the event disputes without a proof.
func (w *logicalWriter) hold(event Event) error {
	w.result.Pending++
	digest := sha256.Sum256([]byte(event.Facts.logicalRevision))
	return putReplayPending(w.ctx, w.tx, store.PendingUsageEvidence{
		UsageEvidenceScope: store.UsageEvidenceScope{Client: w.client, Thread: w.Session, RangeEnd: 1},
		CandidateKey:       event.Key, SourcePath: w.path, OldKeys: []string{event.Key}, RecordFamily: w.family(event.Key),
		SourceEvidence: hex.EncodeToString(digest[:]), ReadGeneration: w.Mark.Generation,
		Candidate: replayUsageVector(event), ProofRevision: 1,
	})
}

// clearPending ends the waits this write resolved: the record was settled, or
// the read no longer has it. Each wait is cleared at the version read here.
func (w *logicalWriter) clearPending() error {
	return clearReplayEvidence(w.ctx, w.tx, w.client, "", "source_path=?", []any{w.path}, func(position pendingReplayPosition) bool {
		return !w.counted[position.candidate] && w.present[position.candidate]
	})
}

func (w *logicalWriter) saveSource() error {
	started := ""
	if !w.StartedAt.IsZero() {
		started = w.StartedAt.UTC().Format(sessionStartLayout)
	}
	return expectOneRow(w.tx.ExecContext(w.ctx, saveLogicalSourceSQL, w.path, w.Mark.Lineage, notAFile, notAFile, w.Session, started,
		w.FormatRevision, w.result.New, w.result.Corrected, w.client, sourceid.DBSession, w.FormatID, w.Cursor))
}

// LogicalRound is one accepted container of a pending usage inventory.
type LogicalRound struct {
	InventoryID string
	Container   store.InventoryContainer
	Snapshot    ingest.LogicalSnapshot
}

// LogicalMemberCommit is one member of a round: either a Write, or Unchanged
// when the committed cursor still describes the source and only its coverage
// commits. Unchanged is the member that Members returned and the caller
// compared. The commit is refused if it is no longer the committed one.
type LogicalMemberCommit struct {
	Prepared  ingest.Prepared
	Write     *LogicalMemberWrite
	Unchanged *LogicalMember
}

// CommitMembers commits one batch of a round. The first batch also commits
// the container's registration, so the registration, facts, cursors and
// coverage become visible together or not at all. The round stays incomplete
// until Complete. A container without members has no batch.
func (l *LogicalUsage) CommitMembers(ctx context.Context, round LogicalRound, first bool, members []LogicalMemberCommit) (LogicalWriteResult, error) {
	var result LogicalWriteResult
	if len(members) == 0 || round.Snapshot == nil {
		return result, ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return result, err
	}
	defer release()
	if first {
		if err := l.core.AdmitContainer(ctx, tx, round.InventoryID, round.Container, round.Snapshot); err != nil {
			return LogicalWriteResult{}, err
		}
	}
	for _, member := range members {
		mark := member.Prepared.Mark
		if (member.Write == nil) == (member.Unchanged == nil) {
			return LogicalWriteResult{}, fmt.Errorf("%w: a member is either written or unchanged", ErrLogicalWrite)
		}
		if member.Write != nil {
			if member.Write.Mark != mark {
				return LogicalWriteResult{}, ErrLogicalWrite
			}
			written, err := l.WriteMember(ctx, tx, *member.Write)
			if err != nil {
				return LogicalWriteResult{}, err
			}
			result.add(written)
		} else if err := l.requireUnchanged(ctx, tx, mark, *member.Unchanged); err != nil {
			return LogicalWriteResult{}, err
		}
		if err := round.Snapshot.Revalidate(ctx, mark, member.Prepared); err != nil {
			return LogicalWriteResult{}, err
		}
		if err := l.core.CommitLogicalCoverage(ctx, tx, round.InventoryID, round.Container.Capture.ContainerKey, mark, member.Prepared.VerifiedToken); err != nil {
			return LogicalWriteResult{}, err
		}
	}
	return result, tx.Commit()
}

// requireUnchanged keeps a source nobody wrote, or whose cursor is another one
// by now, from being covered. The cursor stays opaque.
func (l *LogicalUsage) requireUnchanged(ctx context.Context, tx *sql.Tx, mark ingest.LogicalMark, member LogicalMember) error {
	var current bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_source_files
	  WHERE path=? AND client=? AND source_kind=? AND identity=? AND changed_at>=0 AND adapter_cursor=? AND format_id=? AND parser_version=?)`,
		mark.Key.Stored, mark.Key.Client, sourceid.DBSession, mark.Lineage, member.Cursor, member.FormatID, member.FormatRevision).Scan(&current)
	if err == nil && (!current || member.Absent) {
		return fmt.Errorf("%w: the source is not the one that was compared", ErrLogicalWrite)
	}
	return err
}

// Complete ends a round whose members are all committed. In one transaction it
// hides the lineage's sources that the enumeration no longer lists and commits
// the container's proof and coverage. A container without members is admitted
// here, after RevalidateContainer and without any member check.
//
// held reports a complete enumeration with pending records. The absences are
// committed, but the container is not covered and the inventory can only
// finish as partial.
func (l *LogicalUsage) Complete(ctx context.Context, round LogicalRound) (absent int, held bool, err error) {
	if round.Snapshot == nil {
		return 0, false, ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return 0, false, err
	}
	defer release()
	capture := round.Container.Capture
	gone, err := l.missingMembers(ctx, tx, round.InventoryID, capture)
	if err != nil {
		return 0, false, err
	}
	if err := l.MarkAbsent(ctx, tx, capture.Client, gone); err != nil {
		return 0, false, err
	}
	if held, err = l.core.ContainerHeld(ctx, tx, round.InventoryID, round.Container); err != nil {
		return 0, false, err
	}
	if held {
		err = round.Snapshot.RevalidateContainer(ctx, capture, round.Container.Manifest)
	} else {
		// Last: it records the revision this transaction becomes visible in.
		err = l.core.CompleteContainer(ctx, tx, round.InventoryID, round.Container, round.Snapshot)
	}
	if err != nil {
		return 0, false, err
	}
	return len(gone), held, tx.Commit()
}

// missingMembers lists the visible sources of the container's lineage that
// the accepted inventory does not name.
func (l *LogicalUsage) missingMembers(ctx context.Context, tx *sql.Tx, inventoryID string, capture ingest.ContainerCapture) ([]string, error) {
	if capture.Lineage == "" {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.path FROM usage_source_files s
	  WHERE s.client=?1 AND s.source_kind=?2 AND s.identity=?3 AND s.changed_at>=0 AND NOT EXISTS(
	    SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=?4 AND c.source_path=s.path) ORDER BY s.path`,
		capture.Client, sourceid.DBSession, capture.Lineage, inventoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
