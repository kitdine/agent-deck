package usage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// The current projection is OpenCode's second axis: what one session holds
// now, from one read view of it. It counts nothing and completes no history.
//
// A session is finalized in four steps. Begin freezes the session's counted
// history as the next generation's retained set, before the caller opens its
// view. Stage adds the view's records in batches and takes each of them out of
// that set. Publish switches the session to the generation in one transaction.
// Until then readers see the last published one, also after a failure or a
// restart. History pages may run between the steps: what they count or correct
// after Begin is not part of the retained set.
//
// A session whose head is still the one its projection was read with is only
// confirmed. A session that is gone is confirmed absent by a complete list,
// which freezes everything it has counted.

// LogicalCurrentAttributed classifies the current records that a session's
// attributed detail adds up. Any other classification is kept as the adapter
// names it, only as evidence that the view has the record.
const LogicalCurrentAttributed = "attributed"

// Reasons a session is not current. RecordCurrentUnavailable also takes
// reasons of its caller's own.
const (
	// CurrentViewTimeout is one view that did not finish in time.
	CurrentViewTimeout = "view_timeout_retry"
	// CurrentDeferred is work that was yielded, cancelled or not started. It
	// neither delays the next attempt nor ends a confirmed limit.
	CurrentDeferred = "deferred"
	// CurrentViewLimit is confirmed by repeated timeouts of the same head. It
	// makes a session unavailable; every other reason leaves it pending.
	CurrentViewLimit = "session_view_limit"

	// The database was replaced since the session's last finalization.
	currentSourceChanged = "source_changed"
	// The session was confirmed absent and is listed again.
	currentReappeared = "reappeared"
	// The last list does not have the session, and no absence is committed.
	currentAbsenceUnconfirmed = "absence_unconfirmed"
	// The stored state has no evidence on this state root, as after a restore.
	currentUnproven = "unproven"
	// The session is listed and was never finalized.
	currentNotFinalized = "not_finalized"
)

const (
	currentPending     = "pending"
	currentFinalized   = "finalized"
	currentUnavailable = "unavailable"
	currentAbsent      = "absent"
)

const (
	// A limit needs this many timeouts of exclusive attempts at one head, each
	// in another round and at least a minute after the one before, and a head
	// that proves this many records.
	currentLimitAttempts = 3
	currentLimitSpacing  = time.Minute
	currentLimitRecords  = 500_000
	currentLimitRecheck  = 30 * time.Minute
)

var currentRetryDelays = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// LogicalCurrentRound is one accepted container of a pending usage inventory
// and the database object its current reads come from, as in HistorySweep.
type LogicalCurrentRound struct {
	LogicalRound
	Object []byte
}

// LogicalCurrentMember is a listed session to finalize.
type LogicalCurrentMember struct {
	Mark           ingest.LogicalMark
	FormatID       string
	FormatRevision int
	Session        string
	StartedAt      time.Time
	// ResumeDigest is the history page's: format, replay and fork evidence.
	ResumeDigest string
}

// LogicalCurrentRecord is one record the view has. The caller lists every
// record whose key could ever have counted, also an unfinished, undated or no
// longer metered one: a counted record that is not listed is retained usage.
type LogicalCurrentRecord struct {
	Key            string
	Classification string
	// At is the usage date, zero if the record has no reliable one.
	At              time.Time
	Source          LogicalSourceRevision
	Provider, Model string
	Native          NativeTokens
}

// LogicalCurrentProjection is what the view says about the session itself, and
// what makes the staged records complete.
type LogicalCurrentProjection struct {
	Mark ingest.LogicalMark
	// Stage is what Begin returned, View the view every batch came from, and
	// Records how many records the view has.
	Stage, View string
	Records     int
	Cumulative  NativeTokens
	// Project is nil if the view proves none. With a time it also settles the
	// session's history project, by that one's rule.
	Project    *LogicalHistoryProject
	ObservedAt time.Time
	// Head is a complete head read from the same view, empty if there is none.
	// Only a session with a head can be confirmed without another view.
	Head string
}

// LogicalCurrentCheck is an unchanged session: a complete head, read in this
// round, that is the one its projection was read with. Restored reports a
// known restore of the database since then, which never confirms one.
type LogicalCurrentCheck struct {
	Mark               ingest.LogicalMark
	Head, ResumeDigest string
	VerifiedAt         time.Time
	Restored           bool
}

// LogicalCurrentFailure is an attempt that did not finalize a session.
type LogicalCurrentFailure struct {
	Mark   ingest.LogicalMark
	Reason string
	// Head and Records are what a complete head proved, zero if none was read.
	Head         string
	Records      int64
	ResumeDigest string
	// Exclusive marks an attempt that only read this session, from the start,
	// without queueing, a busy database or a cancellation.
	Exclusive bool
	// Request names a user's explicit rescan. Each one allows one attempt
	// before the retry time, and clears what earlier attempts confirmed.
	Request string
	At      time.Time
}

// currentReceipt proves the committed status on this state root. It is kept
// under "current" in head_evidence, which a restore clears.
type currentReceipt struct {
	State  string `json:"state"`
	Stage  string `json:"stage,omitempty"`
	View   string `json:"view,omitempty"`
	Head   string `json:"head,omitempty"`
	Object string `json:"object,omitempty"`
	Resume string `json:"resume,omitempty"`
}

// currentStage is the generation being staged, under "stage" in head_evidence.
type currentStage struct {
	ID         string `json:"id"`
	Inventory  string `json:"inventory"`
	Object     string `json:"object"`
	Resume     string `json:"resume"`
	Session    string `json:"session"`
	Started    string `json:"started,omitempty"`
	Format     string `json:"format"`
	Revision   int    `json:"revision"`
	View       string `json:"view,omitempty"`
	Generation int64  `json:"generation"`
}

// LogicalCurrentRetry is what failed attempts committed about a session.
type LogicalCurrentRetry struct {
	Inventory string `json:"inventory"`
	Object    string `json:"object"`
	Resume    string `json:"resume,omitempty"`
	Head      string `json:"head,omitempty"`
	Records   int64  `json:"records,omitempty"`
	Request   string `json:"request,omitempty"`
	Attempts  int    `json:"attempts,omitempty"`
	// Exclusive are consecutive exclusive timeouts of Head. The last one was in
	// ExclusiveRound at ExclusiveAt.
	Exclusive      int        `json:"exclusive,omitempty"`
	ExclusiveRound string     `json:"exclusive_round,omitempty"`
	ExclusiveAt    *time.Time `json:"exclusive_at,omitempty"`
	// Next is when the next attempt is due, nil for at once.
	Next *time.Time `json:"next,omitempty"`
}

// cleared reports evidence that ends what earlier attempts confirmed: another
// object, format or fork evidence, a truncated session, or a user's rescan.
func (r LogicalCurrentRetry) cleared(object, resume string, records int64, request string) bool {
	return r.Object != object || resume != "" && r.Resume != "" && r.Resume != resume ||
		records > 0 && records < r.Records || request != "" && request != r.Request
}

// Due reports whether a session may be attempted at a time, given what is known
// before the attempt. An empty value is unknown and clears nothing.
func (r LogicalCurrentRetry) Due(at time.Time, object []byte, resume string, records int64, request string) bool {
	return r.Next == nil || !at.Before(*r.Next) || r.cleared(hex.EncodeToString(object), resume, records, request)
}

// currentMember is a session's committed current state.
type currentMember struct {
	found          bool
	generation     int64
	status, reason string
	receipt        currentReceipt
	stage          currentStage
	retry          LogicalCurrentRetry
}

func readCurrentMember(ctx context.Context, tx *sql.Tx, key string) (currentMember, error) {
	var member currentMember
	var receipt, stage, retry string
	err := tx.QueryRowContext(ctx, `SELECT current_generation,current_status,current_reason,coalesce(json_extract(head_evidence,'$.current'),'{}'),
	  coalesce(json_extract(head_evidence,'$.stage'),'{}'),current_retry FROM opencode_session_state WHERE source_key=?`, key).Scan(
		&member.generation, &member.status, &member.reason, &receipt, &stage, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return currentMember{status: currentPending}, nil
	}
	if err != nil {
		return currentMember{}, err
	}
	member.found = true
	return member, errors.Join(json.Unmarshal([]byte(receipt), &member.receipt), json.Unmarshal([]byte(stage), &member.stage),
		json.Unmarshal([]byte(retry), &member.retry))
}

// addCurrentMember adds a session that no history page has seen. It waits like
// one that a page added, so it changes nothing a reader sees.
func addCurrentMember(ctx context.Context, tx *sql.Tx, key, slot string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO opencode_session_state(source_key,container_slot) VALUES(?,?) ON CONFLICT(source_key) DO NOTHING`, key, slot)
	return err
}

func validCurrentRound(round LogicalCurrentRound) bool {
	return round.Snapshot != nil && round.Container.Capture.Client == sourceid.OpenCode && len(round.Object) > 0
}

func validCurrentMark(round LogicalCurrentRound, mark ingest.LogicalMark) bool {
	key, ok := sourceid.ParseStored(mark.Key.Stored, sourceid.RowIdentity{Client: mark.Key.Client, Kind: sourceid.DBSession})
	return ok && key == mark.Key && key.Client == sourceid.OpenCode && mark.Domain == ingest.DomainUsage && mark.Lineage != "" &&
		mark.Lineage == round.Container.Capture.Lineage && mark.CapturedToken != ""
}

// currentWrite runs one write about a member the round lists, in its own
// transaction. Whether history already covered the member does not matter.
func (l *LogicalUsage) currentWrite(ctx context.Context, round LogicalCurrentRound, mark ingest.LogicalMark, snapshot store.ContainerRevalidator, run func(*sql.Tx, currentMember) error) error {
	if !validCurrentRound(round) || !validCurrentMark(round, mark) {
		return ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return err
	}
	defer release()
	if _, err := l.core.RequireCurrentRound(ctx, tx, round.InventoryID, round.Container, snapshot); err != nil {
		return err
	}
	if _, err := l.core.RequireHistoryMember(ctx, tx, round.InventoryID, round.Container.Capture.ContainerKey, mark); err != nil {
		if errors.Is(err, store.ErrHistoryConflict) {
			return store.ErrCurrentConflict
		}
		return err
	}
	member, err := readCurrentMember(ctx, tx, mark.Key.Stored)
	if err != nil {
		return err
	}
	if err := run(tx, member); err != nil {
		return err
	}
	return tx.Commit()
}

// staged checks that a write continues the session's stage in this round.
func (m currentMember) staged(round LogicalCurrentRound, id string) bool {
	return id != "" && m.stage.ID == id && m.stage.Inventory == round.InventoryID && m.stage.Object == hex.EncodeToString(round.Object) &&
		m.stage.Generation == m.generation+1
}

// BeginCurrentProjection starts the session's next generation and freezes the
// history committed until now as its retained set. The caller opens its view of
// the session only after Begin returned. An unpublished earlier stage of the
// session is dropped, and its ID no longer writes anything.
func (l *LogicalUsage) BeginCurrentProjection(ctx context.Context, round LogicalCurrentRound, member LogicalCurrentMember) (stage string, err error) {
	if member.Session == "" || member.FormatID == "" || member.ResumeDigest == "" {
		return "", ErrLogicalWrite
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	key, slot := member.Mark.Key.Stored, round.Container.Capture.ContainerKey
	next := currentStage{ID: hex.EncodeToString(id[:]), Inventory: round.InventoryID, Object: hex.EncodeToString(round.Object), Resume: member.ResumeDigest,
		Session: member.Session, Format: member.FormatID, Revision: member.FormatRevision}
	if !member.StartedAt.IsZero() {
		next.Started = member.StartedAt.UTC().Format(sessionStartLayout)
	}
	err = l.currentWrite(ctx, round, member.Mark, round.Snapshot, func(tx *sql.Tx, prior currentMember) error {
		var foreign bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_source_files WHERE path=?
		  AND (client,source_kind,identity,session_id) IS NOT (?,?,?,?))`, key, sourceid.OpenCode, sourceid.DBSession, member.Mark.Lineage, member.Session).Scan(&foreign); err != nil {
			return err
		}
		if foreign {
			return ErrLogicalWrite
		}
		if err := addCurrentMember(ctx, tx, key, slot); err != nil {
			return err
		}
		if err := dropCurrentStage(ctx, tx, key); err != nil {
			return err
		}
		next.Generation = prior.generation + 1
		if err := freezeHistory(ctx, tx, key, member.Session, next.Generation); err != nil {
			return err
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET head_evidence=json_set(head_evidence,'$.stage',json(?)) WHERE source_key=?`, string(encoded), key))
	})
	if err != nil {
		return "", err
	}
	return next.ID, nil
}

// freezeHistory copies everything a session has counted, with and without a
// date, into a retained set. Counted records belong to the session they are
// booked to, which a move changes without moving their source.
func freezeHistory(ctx context.Context, tx *sql.Tx, key, session string, generation int64) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind,classification,event_at,revision_at,revision_digest,
	    provider_id,model_id,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
	  SELECT ?1,?2,e.event_key,'retained','dated',e.event_at,f.facts_json->>'$.opencode.revision_at',coalesce(f.facts_json->>'$.logical_revision',''),
	    f.facts_json->>'$.opencode.provider_id',e.model,f.facts_json->>'$.opencode.input',f.facts_json->>'$.opencode.output',
	    f.facts_json->>'$.opencode.reasoning',f.facts_json->>'$.opencode.cache_read',f.facts_json->>'$.opencode.cache_write'
	  FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.client=?3 AND e.session_id=?4`,
		key, generation, sourceid.OpenCode, session); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind,classification,revision_at,revision_digest,
	    provider_id,model_id,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
	  SELECT source_key,?,record_key,'retained','undated',revision_at,revision_digest,provider_id,model_id,
	    tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write
	  FROM opencode_record_state WHERE record_kind='undated_history' AND source_key=?`, generation, key)
	return err
}

// dropCurrentStage removes what a session has staged and not published.
func dropCurrentStage(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM opencode_record_state WHERE record_kind IN ('current','retained') AND source_key=?1
	  AND generation>(SELECT current_generation FROM opencode_session_state WHERE source_key=?1)`, key); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE opencode_session_state SET head_evidence=json_remove(head_evidence,'$.stage')
	  WHERE source_key=? AND json_type(head_evidence,'$.stage') IS NOT NULL`, key)
	return err
}

// StageCurrentRecords adds one batch of the view's records to a stage. Every
// batch names the same view; a batch of another one is refused, so that no
// projection mixes two. Nothing staged is visible to a reader.
func (l *LogicalUsage) StageCurrentRecords(ctx context.Context, round LogicalCurrentRound, mark ingest.LogicalMark, stage, view string, records []LogicalCurrentRecord) error {
	if view == "" {
		return ErrLogicalWrite
	}
	prefix := string(sourceid.OpenCode) + ":"
	keys := make([]string, 0, len(records))
	for _, record := range records {
		switch {
		case len(record.Key) <= len(prefix) || !strings.HasPrefix(record.Key, prefix):
			return ErrLogicalForeignKey
		case record.Classification == "" || !record.Native.valid():
			return fmt.Errorf("%w: a current record needs a classification and valid counts", ErrLogicalWrite)
		}
		keys = append(keys, record.Key)
	}
	return l.currentWrite(ctx, round, mark, round.Snapshot, func(tx *sql.Tx, prior currentMember) error {
		if !prior.staged(round, stage) || prior.stage.View != "" && prior.stage.View != view {
			return store.ErrCurrentConflict
		}
		key := mark.Key.Stored
		if prior.stage.View == "" {
			if _, err := tx.ExecContext(ctx, `UPDATE opencode_session_state SET head_evidence=json_set(head_evidence,'$.stage.view',?) WHERE source_key=?`, view, key); err != nil {
				return err
			}
		}
		insert, err := tx.PrepareContext(ctx, `INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind,classification,event_at,revision_at,revision_digest,
		    provider_id,model_id,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
		  VALUES(?,?,?,'current',?,nullif(?,''),nullif(?,''),?,nullif(?,''),nullif(?,''),?,?,?,?,?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, record := range records {
			at, revised, native := "", "", record.Native
			if !record.At.IsZero() {
				at = record.At.UTC().Format(time.RFC3339Nano)
			}
			if !record.Source.UpdatedAt.IsZero() {
				revised = historyTime(record.Source.UpdatedAt)
			}
			result, err := insert.ExecContext(ctx, key, prior.stage.Generation, record.Key, record.Classification, at, revised, record.Source.Digest,
				record.Provider, record.Model, native.Input, native.Output, native.Reasoning, native.CacheRead, native.CacheWrite)
			if err != nil {
				return err
			}
			if added, err := result.RowsAffected(); err != nil {
				return err
			} else if added != 1 {
				return ErrLogicalDuplicateKey
			}
		}
		// Whatever the view still has is not retained, settled or not.
		present, err := json.Marshal(keys)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM opencode_record_state WHERE record_kind='retained' AND source_key=? AND generation=?
		  AND record_key IN (SELECT value FROM json_each(?))`, key, prior.stage.Generation, string(present))
		return err
	})
}

func (n NativeTokens) counts() [5]*int64 {
	return [5]*int64{n.Input, n.Output, n.Reasoning, n.CacheRead, n.CacheWrite}
}

func (n NativeTokens) valid() bool {
	for _, count := range n.counts() {
		if count != nil && *count < 0 {
			return false
		}
	}
	return true
}

// DiscardCurrentStaging drops a stage that will not be published. The last
// published projection stays. A stage that is no longer the session's is
// already gone.
func (l *LogicalUsage) DiscardCurrentStaging(ctx context.Context, mark ingest.LogicalMark, stage string) error {
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return err
	}
	defer release()
	member, err := readCurrentMember(ctx, tx, mark.Key.Stored)
	if err != nil || stage == "" || member.stage.ID != stage {
		return err
	}
	if err := dropCurrentStage(ctx, tx, mark.Key.Stored); err != nil {
		return err
	}
	return tx.Commit()
}

// PublishCurrentProjection switches a session to its staged generation: the
// records, retained set, cumulative counts, project, visibility, times and
// head receipt become current together or not at all. It writes no counted
// usage and completes no history. repeated reports a stage that is already the
// published one; nothing changed.
func (l *LogicalUsage) PublishCurrentProjection(ctx context.Context, round LogicalCurrentRound, projection LogicalCurrentProjection) (repeated bool, err error) {
	if projection.Stage == "" || projection.View == "" || projection.Records < 0 || projection.ObservedAt.IsZero() || !projection.Cumulative.valid() ||
		projection.Project != nil && projection.Project.ID == "" {
		return false, ErrLogicalWrite
	}
	key, slot := projection.Mark.Key.Stored, round.Container.Capture.ContainerKey
	err = l.currentWrite(ctx, round, projection.Mark, round.Snapshot, func(tx *sql.Tx, prior currentMember) error {
		if prior.status == currentFinalized && prior.receipt.State == currentFinalized && prior.receipt.Object == hex.EncodeToString(round.Object) &&
			prior.receipt.Stage == projection.Stage && prior.receipt.View == projection.View {
			repeated = true
			return nil
		}
		if !prior.staged(round, projection.Stage) || prior.stage.View != projection.View && (prior.stage.View != "" || projection.Records > 0) {
			return store.ErrCurrentConflict
		}
		stage := prior.stage
		var records int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND source_key=? AND generation=?`, key, stage.Generation).Scan(&records); err != nil {
			return err
		}
		if records != projection.Records {
			return fmt.Errorf("%w: staged %d of %d records", store.ErrCurrentConflict, records, projection.Records)
		}
		receipt, err := json.Marshal(currentReceipt{State: currentFinalized, Stage: stage.ID, View: projection.View, Head: projection.Head, Object: stage.Object, Resume: stage.Resume})
		if err != nil {
			return err
		}
		var project LogicalHistoryProject
		if projection.Project != nil {
			project = *projection.Project
		}
		at, total := historyTime(projection.ObservedAt), projection.Cumulative
		if err := expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET container_slot=?,current_observed_at=?,current_verified_at=?,
		    current_status='finalized',current_reason='',current_retry='{}',head_evidence=json_set(json_remove(head_evidence,'$.stage'),'$.current',json(?)),
		    current_project_id=nullif(?,''),current_project_label=nullif(?,''),
		    cumulative_input=?,cumulative_output=?,cumulative_reasoning=?,cumulative_cache_read=?,cumulative_cache_write=? WHERE source_key=?`,
			slot, at, at, string(receipt), project.ID, project.Label, total.Input, total.Output, total.Reasoning, total.CacheRead, total.CacheWrite, key)); err != nil {
			return err
		}
		if err := showCurrentSource(ctx, tx, projection.Mark, stage); err != nil {
			return err
		}
		if !project.UpdatedAt.IsZero() {
			if err := saveHistoryProject(ctx, tx, key, stage.Session, project); err != nil {
				return err
			}
		}
		return store.SwitchOpenCodeCurrent(ctx, tx, key, prior.generation)
	})
	return repeated, err
}

// showCurrentSource makes a finalized session's source visible, and adds one
// that no history page has added. A visible one is not rewritten.
func showCurrentSource(ctx context.Context, tx *sql.Tx, mark ingest.LogicalMark, stage currentStage) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,session_started_at,
	    parser_version,client,source_kind,format_id,adapter_cursor,changed_at)
	  VALUES(?,?,?,?,'',?,?,?,?,?,?,'',0) ON CONFLICT(path) DO UPDATE SET changed_at=0 WHERE usage_source_files.changed_at<0`,
		mark.Key.Stored, mark.Lineage, notAFile, notAFile, stage.Session, stage.Started, stage.Revision, sourceid.OpenCode, sourceid.DBSession, stage.Format); err != nil {
		return err
	}
	return nil
}

// ConfirmCurrentMember confirms a finalized session whose complete head is the
// one its projection was read with, without reading it again. Only the time of
// the check moves: records, counts, the retained set and the time they were
// read stay, and nothing is published unless the session was not current.
func (l *LogicalUsage) ConfirmCurrentMember(ctx context.Context, round LogicalCurrentRound, check LogicalCurrentCheck) error {
	if check.Restored {
		return store.ErrCurrentConflict
	}
	if check.Head == "" || check.ResumeDigest == "" || check.VerifiedAt.IsZero() {
		return ErrLogicalWrite
	}
	return l.currentWrite(ctx, round, check.Mark, round.Snapshot, func(tx *sql.Tx, prior currentMember) error {
		receipt := prior.receipt
		if prior.generation == 0 || receipt.State != currentFinalized || receipt.Head != check.Head || receipt.Resume != check.ResumeDigest ||
			receipt.Object != hex.EncodeToString(round.Object) {
			return store.ErrCurrentConflict
		}
		if err := expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_status='finalized',current_reason='',current_retry='{}',
		    current_verified_at=max(coalesce(current_verified_at,''),?) WHERE source_key=?`, historyTime(check.VerifiedAt), check.Mark.Key.Stored)); err != nil {
			return err
		}
		if prior.status == currentFinalized {
			return nil
		}
		return store.MarkOpenCodeCurrentChanged(ctx, tx)
	})
}

// RecordCurrentUnavailable commits that an attempt did not finalize a session:
// its reason, status and next retry. The last published projection stays, but
// is no longer current. History and its coverage do not change.
func (l *LogicalUsage) RecordCurrentUnavailable(ctx context.Context, round LogicalCurrentRound, failure LogicalCurrentFailure) (retry LogicalCurrentRetry, err error) {
	if failure.Reason == "" || failure.Reason == CurrentViewLimit || failure.At.IsZero() || failure.Records < 0 {
		return LogicalCurrentRetry{}, ErrLogicalWrite
	}
	key := failure.Mark.Key.Stored
	// The container may be why the attempt failed, so it is not revalidated.
	err = l.currentWrite(ctx, round, failure.Mark, nil, func(tx *sql.Tx, prior currentMember) error {
		if err := addCurrentMember(ctx, tx, key, round.Container.Capture.ContainerKey); err != nil {
			return err
		}
		if err := dropCurrentStage(ctx, tx, key); err != nil {
			return err
		}
		object := hex.EncodeToString(round.Object)
		limited := prior.status == currentUnavailable
		retry = prior.retry
		if retry.cleared(object, failure.ResumeDigest, failure.Records, failure.Request) {
			retry, limited = LogicalCurrentRetry{Request: retry.Request}, false
		}
		status, reason := currentPending, failure.Reason
		// Neither another failure nor a head that did not finish in time
		// disproves a confirmed limit. Only a timeout under a new head does.
		limited = limited && (reason != CurrentViewTimeout || failure.Head == "")
		if retry.fail(round.InventoryID, object, failure, limited) {
			status, reason = currentUnavailable, CurrentViewLimit
		}
		encoded, err := json.Marshal(retry)
		if err != nil {
			return err
		}
		if err := expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_status=?,current_reason=?,current_retry=? WHERE source_key=?`,
			status, reason, string(encoded), key)); err != nil {
			return err
		}
		if prior.found && prior.status == status && prior.reason == reason {
			return nil
		}
		return store.MarkOpenCodeCurrentChanged(ctx, tx)
	})
	if err != nil {
		return LogicalCurrentRetry{}, err
	}
	return retry, nil
}

// fail adds one attempt, and reports whether timeouts confirm that this head is
// too large to be read in one view. limited is a confirmation that the attempt
// does not end; it also keeps the time between its rechecks.
func (r *LogicalCurrentRetry) fail(inventory, object string, failure LogicalCurrentFailure, limited bool) (limit bool) {
	at := failure.At.UTC()
	r.Inventory, r.Object = inventory, object
	if failure.ResumeDigest != "" {
		r.Resume = failure.ResumeDigest
	}
	if failure.Request != "" {
		r.Request = failure.Request
	}
	if failure.Reason == CurrentDeferred {
		return limited
	}
	if failure.Head != "" {
		if failure.Head != r.Head {
			r.Exclusive, r.ExclusiveRound, r.ExclusiveAt = 0, "", nil
		}
		r.Head, r.Records = failure.Head, failure.Records
	}
	timeout := failure.Reason == CurrentViewTimeout && failure.Head != ""
	if timeout && failure.Exclusive && (r.Exclusive == 0 || r.ExclusiveRound != inventory && at.Sub(*r.ExclusiveAt) >= currentLimitSpacing) {
		r.Exclusive, r.ExclusiveRound, r.ExclusiveAt = r.Exclusive+1, inventory, &at
	}
	r.Attempts++
	limit = limited || timeout && r.Exclusive >= currentLimitAttempts && r.Records >= currentLimitRecords
	delay := currentRetryDelays[min(r.Attempts, len(currentRetryDelays))-1]
	if limit {
		delay = currentLimitRecheck
	}
	next := at.Add(delay)
	r.Next = &next
	return limit
}

// ConfirmCurrentRoster settles which sessions exist, from the complete list the
// round accepted. A known session that is not listed becomes absent: in the
// same transaction its source is hidden, everything it has counted until now,
// finalized before or not, is frozen as its retained set, and the last
// published projection stays as its last snapshot. A listed session that was
// absent, or whose finalization or confirmed limit is another database's, waits
// for a new finalization.
//
// It must run before the round's first history write, and is refused after it:
// usage counted after the list was read would be frozen with it. A caller that
// was interrupted needs a new list, which is a new round. Repeating it in the
// same round changes nothing.
func (l *LogicalUsage) ConfirmCurrentRoster(ctx context.Context, round LogicalCurrentRound) (absent int, err error) {
	if !validCurrentRound(round) {
		return 0, ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return 0, err
	}
	defer release()
	untouched, err := l.core.RequireCurrentRound(ctx, tx, round.InventoryID, round.Container, round.Snapshot)
	if err != nil {
		return 0, err
	}
	if !untouched {
		return 0, store.ErrCurrentConflict
	}
	capture := round.Container.Capture
	type session struct{ key, id, status string }
	var gone, stale []session
	// Listed sessions that keep their state and have no stage are left out.
	rows, err := tx.QueryContext(ctx, `SELECT * FROM (SELECT s.source_key,coalesce(f.session_id,''),
	    EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=?1 AND c.source_path=s.source_key) AS listed,
	    s.current_status AS status,coalesce(json_extract(s.head_evidence,'$.current.state'),'') AS proven,
	    coalesce(CASE s.current_status WHEN 'unavailable' THEN json_extract(s.current_retry,'$.object') ELSE json_extract(s.head_evidence,'$.current.object') END,'') AS object,
	    coalesce(json_extract(s.head_evidence,'$.stage.inventory'),?1)<>?1 AS abandoned
	  FROM opencode_session_state s LEFT JOIN usage_source_files f ON f.path=s.source_key
	  WHERE s.container_slot=?2 AND substr(s.source_key,1,length(?3)+21)='opencode:db-session:'||?3||':')
	  WHERE abandoned OR NOT listed AND (status<>'absent' OR proven<>'absent') OR listed AND (status='absent' OR status IN ('finalized','unavailable') AND object<>?4)
	  ORDER BY source_key`, round.InventoryID, capture.ContainerKey, capture.Lineage, hex.EncodeToString(round.Object))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var abandoned []string
	for rows.Next() {
		var item session
		var listed, leftover bool
		var proven, object string
		if err := rows.Scan(&item.key, &item.id, &listed, &item.status, &proven, &object, &leftover); err != nil {
			return 0, err
		}
		if leftover {
			abandoned = append(abandoned, item.key)
		}
		switch {
		case !listed && (item.status != currentAbsent || proven != currentAbsent):
			gone = append(gone, item)
		case listed && (item.status == currentAbsent || (item.status == currentFinalized || item.status == currentUnavailable) && object != hex.EncodeToString(round.Object)):
			stale = append(stale, item)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	for _, key := range abandoned {
		if err := dropCurrentStage(ctx, tx, key); err != nil {
			return 0, err
		}
	}
	for _, item := range stale {
		reason := currentSourceChanged
		if item.status == currentAbsent {
			reason = currentReappeared
		}
		if err := expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_status='pending',current_reason=?,current_retry='{}' WHERE source_key=?`, reason, item.key)); err != nil {
			return 0, err
		}
	}
	if len(gone) > 0 {
		var captured string
		if err := tx.QueryRowContext(ctx, `SELECT captured_at FROM inventory_runs WHERE inventory_id=?`, round.InventoryID).Scan(&captured); err != nil {
			return 0, err
		}
		at, err := time.Parse(time.RFC3339Nano, captured)
		if err != nil {
			return 0, err
		}
		for _, item := range gone {
			if err := l.confirmAbsent(ctx, tx, item.key, item.id, historyTime(at)); err != nil {
				return 0, err
			}
		}
	}
	if len(gone)+len(stale) > 0 {
		if err := store.MarkOpenCodeCurrentChanged(ctx, tx); err != nil {
			return 0, err
		}
	}
	return len(gone), tx.Commit()
}

// confirmAbsent freezes a session's history as generation 0, apart from every
// published one. A session without a source has no history.
func (l *LogicalUsage) confirmAbsent(ctx context.Context, tx *sql.Tx, key, session, at string) error {
	if err := dropCurrentStage(ctx, tx, key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM opencode_record_state WHERE record_kind='retained' AND source_key=? AND generation=0`, key); err != nil {
		return err
	}
	if session != "" {
		if err := freezeHistory(ctx, tx, key, session, 0); err != nil {
			return err
		}
		if err := l.MarkAbsent(ctx, tx, sourceid.OpenCode, []string{key}); err != nil {
			return err
		}
	}
	return expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_status='absent',current_reason='',current_retry='{}',current_verified_at=?,
	  head_evidence=json_set(head_evidence,'$.current',json_object('state','absent')) WHERE source_key=?`, at, key))
}
