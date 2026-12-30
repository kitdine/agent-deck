package usage

import (
	"context"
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

// History pages are OpenCode's usage entry for its history axis. A sweep reads
// a fixed manifest of sessions, each up to an upper bound frozen with its
// first page, and may take several rounds. Each page commits its facts and its
// resume position in one transaction; the last page of a member and every
// later confirmation commit the member's coverage in the current round. A
// page never touches what the current projection owns: the current pointer,
// visibility, absence or current observation.
//
// Records are counted by native key, like the whole-member entry, but compared
// by source revision: the client's update time and a digest of the record's
// values. A counted key with the same digest only advances the time it was
// compared at. Another digest corrects it only with a strictly later time; at
// an equal time the counted amount stays and the record waits, and an older
// one changes nothing. A record without a date is kept aside and moves into
// the dated ledger, in one transaction, once a dated revision arrives.

// LogicalSourceRevision is a history record's source revision.
type LogicalSourceRevision struct {
	// Zero means unknown. It permits first admission but cannot order
	// different values. A later observation of identical values can supply it.
	UpdatedAt time.Time
	Digest    string
}

// LogicalHistoryRecord is one decoded record of a history page. Its Revision
// and Corrects stay empty: the source revision decides.
type LogicalHistoryRecord struct {
	LogicalRecord
	Source LogicalSourceRevision
	// Provider and Native are kept with the record as the client recorded
	// them. The digest covers both. Tokens decide what is counted; a record
	// without a date counts nothing and keeps only these.
	Provider string
	Native   NativeTokens
}

// LogicalHistoryProject is the session's project as the page's view of the
// database had it. Only a strictly later update replaces the one kept.
type LogicalHistoryProject struct {
	ID, Label string
	UpdatedAt time.Time
}

// LogicalHistoryRound is one accepted container of a pending usage inventory
// and the sweep its history writes belong to. Snapshot only revalidates the
// container: a sweep holds no view of the database across pages.
type LogicalHistoryRound struct {
	LogicalRound
	Sweep store.HistorySweep
}

// LogicalHistoryPage is one page of one member. After and Upper are the
// committed position and the member's frozen upper bound; a first page in a
// sweep has no After. Positions are opaque and compared only for equality.
// Through ends this page's range. Done marks the member's last page, whose
// range ends at Upper, and then VerifiedToken must be the captured token.
type LogicalHistoryPage struct {
	Mark           ingest.LogicalMark
	VerifiedToken  string
	FormatID       string
	FormatRevision int
	Session        string
	StartedAt      time.Time
	// ResumeDigest combines the format, the replay generation and the fork
	// evidence. A member continues and reuses receipts only while it holds.
	ResumeDigest string
	// Restored means the source was restored since this range was frozen.
	// Discard the range and start a fresh sweep from the first page.
	Restored     bool
	After, Upper string
	Through      string
	Done         bool
	// FirstHead is a complete head of the member, read before the first page
	// for the same upper bound, and LastHead one read after the last page.
	// Only equal complete heads make the completed range reusable by a later
	// sweep. Empty means that no complete head could be read.
	FirstHead, LastHead string
	Records             []LogicalHistoryRecord
	Project             *LogicalHistoryProject
}

// LogicalHistoryConfirm confirms a member of the round without reading it.
// Without Reuse the member's range must be complete in the round's own sweep.
// With Reuse it must be complete in the round's prior sweep with a reusable
// receipt for the same object, resume digest, upper bound and this round's
// complete Head. Restored reports a known restore of the database since the
// receipt, which never reuses one.
type LogicalHistoryConfirm struct {
	Mark                ingest.LogicalMark
	VerifiedToken       string
	ResumeDigest, Upper string
	Reuse               bool
	Head                string
	Restored            bool
}

// LogicalHistoryResult counts what a page changed.
type LogicalHistoryResult struct {
	LogicalWriteResult
	// Compared are counted records whose equal values only advanced their
	// comparison time. Promoted were undated and now count with a date.
	Compared, Promoted int
	// Repeated reports a page that was already committed, a last page together
	// with the round's coverage of its member. Nothing changed.
	Repeated bool
	// Reusable reports a last page whose complete heads agreed and whose member
	// has no unresolved record.
	Reusable bool
}

// historyHead is a member's history head receipt, kept under "history" in
// head_evidence. State is "pending" until the member's range is complete, and
// then "reusable" or "sweep": the range of a "sweep" receipt confirms the
// member only in rounds of the same sweep.
type historyHead struct {
	Sweep  string `json:"sweep"`
	Prior  string `json:"prior,omitempty"`
	State  string `json:"state"`
	Head   string `json:"head,omitempty"`
	Upper  string `json:"upper"`
	Object string `json:"object"`
	Resume string `json:"resume"`
}

// historyMember is a member's committed history state.
type historyMember struct {
	found                       bool
	sweep, after, upper, resume string
	done                        bool
	head                        historyHead
}

// LogicalHistoryProgress is a slot's committed history sweep.
type LogicalHistoryProgress struct {
	// Sweep and Object are the sweep the slot is bound to and the database it
	// reads. Sweep is the Prior of the next sweep: empty for a slot's first,
	// after a sweep without members and after a restore. The sweep itself
	// continues only while Object is not nil and still the same database.
	Sweep  string
	Object []byte
	// Prior is the predecessor recorded by this sweep's committed receipts.
	Prior string
	// Members are the slot's sessions by stored key.
	Members map[string]LogicalHistoryMember
}

// LogicalHistoryMember is a session's committed range. Its After, Upper and
// ResumeDigest continue it in the slot's sweep. A Reusable range of the slot's
// sweep may confirm the member in the next one if Head is still its head and
// that one reads the same Object, which is kept in hexadecimal.
type LogicalHistoryMember struct {
	Sweep, ResumeDigest, After, Upper, Head, Object string
	Done, Reusable                                  bool
}

// HistoryProgress reads what a page or confirmation continues from, in one
// view, so that a new process needs no memory of an earlier round.
func (l *LogicalUsage) HistoryProgress(ctx context.Context, container ingest.Container) (LogicalHistoryProgress, error) {
	progress := LogicalHistoryProgress{Members: map[string]LogicalHistoryMember{}}
	tx, err := l.core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return LogicalHistoryProgress{}, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT coalesce(history_sweep_id,''),history_source_object FROM logical_container_registrations WHERE client=? AND container_slot=?`,
		container.Client, container.Slot).Scan(&progress.Sweep, &progress.Object)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return LogicalHistoryProgress{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT source_key,history_sweep_id,history_resume_digest,history_after,history_upper,history_done,
	  coalesce(json_extract(head_evidence,'$.history.head'),''),coalesce(json_extract(head_evidence,'$.history.object'),''),coalesce(json_extract(head_evidence,'$.history.state')='reusable',0),
	  coalesce(json_extract(head_evidence,'$.history.sweep'),''),coalesce(json_extract(head_evidence,'$.history.prior'),'')
	  FROM opencode_session_state WHERE container_slot=? AND history_sweep_id<>''`, container.Slot)
	if err != nil {
		return LogicalHistoryProgress{}, err
	}
	defer rows.Close()
	object := hex.EncodeToString(progress.Object)
	for rows.Next() {
		var key string
		var member LogicalHistoryMember
		var receiptSweep, prior string
		if err := rows.Scan(&key, &member.Sweep, &member.ResumeDigest, &member.After, &member.Upper, &member.Done, &member.Head, &member.Object, &member.Reusable, &receiptSweep, &prior); err != nil {
			return LogicalHistoryProgress{}, err
		}
		if prior != "" && member.Sweep == progress.Sweep && receiptSweep == progress.Sweep && len(progress.Object) != 0 && member.Object == object {
			if progress.Prior != "" && progress.Prior != prior {
				return LogicalHistoryProgress{}, store.ErrHistoryConflict
			}
			progress.Prior = prior
		}
		progress.Members[key] = member
	}
	return progress, rows.Err()
}

func readHistoryMember(ctx context.Context, tx *sql.Tx, key string) (historyMember, error) {
	var member historyMember
	var head sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT history_sweep_id,history_after,history_upper,history_resume_digest,history_done,json_extract(head_evidence,'$.history')
	  FROM opencode_session_state WHERE source_key=?`, key).Scan(&member.sweep, &member.after, &member.upper, &member.resume, &member.done, &head)
	if errors.Is(err, sql.ErrNoRows) {
		return historyMember{}, nil
	}
	if err != nil {
		return historyMember{}, err
	}
	member.found = true
	if head.Valid {
		if err := json.Unmarshal([]byte(head.String), &member.head); err != nil {
			return historyMember{}, err
		}
	}
	return member, nil
}

// saveHistoryMember replaces the committed history state it read, and keeps
// what the current projection owns.
func saveHistoryMember(ctx context.Context, tx *sql.Tx, key, slot string, prior, next historyMember) error {
	head, err := json.Marshal(next.head)
	if err != nil {
		return err
	}
	if !prior.found {
		return expectOneRow(tx.ExecContext(ctx, `INSERT INTO opencode_session_state(source_key,container_slot,history_sweep_id,history_after,history_upper,history_done,history_resume_digest,head_evidence)
		  VALUES(?,?,?,?,?,?,?,json_object('history',json(?))) ON CONFLICT(source_key) DO NOTHING`,
			key, slot, next.sweep, next.after, next.upper, next.done, next.resume, string(head)))
	}
	return expectOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET container_slot=?,history_sweep_id=?,history_after=?,history_upper=?,history_done=?,
	    history_resume_digest=?,head_evidence=json_set(head_evidence,'$.history',json(?))
	  WHERE source_key=? AND history_sweep_id=? AND history_after=? AND history_upper=? AND history_done=? AND history_resume_digest=?`,
		slot, next.sweep, next.after, next.upper, next.done, next.resume, string(head),
		key, prior.sweep, prior.after, prior.upper, prior.done, prior.resume))
}

func (p *LogicalHistoryPage) validate(round LogicalHistoryRound) error {
	capture := round.Container.Capture
	key, ok := sourceid.ParseStored(p.Mark.Key.Stored, sourceid.RowIdentity{Client: p.Mark.Key.Client, Kind: sourceid.DBSession})
	if !ok || key != p.Mark.Key || key.Client != sourceid.OpenCode || p.Mark.Domain != ingest.DomainUsage || p.Mark.Lineage == "" ||
		p.Mark.Lineage != capture.Lineage || p.Mark.CapturedToken == "" || p.Session == "" || p.FormatID == "" || p.ResumeDigest == "" ||
		p.Upper == "" || p.Through == "" || p.Through == p.After || p.Done != (p.Through == p.Upper) ||
		p.Done && p.VerifiedToken != p.Mark.CapturedToken || !p.Done && p.LastHead != "" {
		return fmt.Errorf("%w: a history page needs a member, a finite range and its evidence", ErrLogicalWrite)
	}
	if p.Project != nil && (p.Project.ID == "" || p.Project.UpdatedAt.IsZero()) {
		return fmt.Errorf("%w: project evidence without an identity or time", ErrLogicalWrite)
	}
	prefix := string(sourceid.OpenCode) + ":"
	seen, native := make(map[string]bool, len(p.Records)), make(map[string]bool, len(p.Records))
	for _, record := range p.Records {
		switch {
		case record.NativeID == "":
			return ErrLogicalNoNativeID
		case len(record.Key) <= len(prefix) || !strings.HasPrefix(record.Key, prefix):
			return ErrLogicalForeignKey
		case seen[record.Key] || native[record.NativeID]:
			return ErrLogicalDuplicateKey
		case record.Revision != "" || record.Corrects != "" || record.Source.Digest == "":
			return fmt.Errorf("%w: a history record needs its source revision", ErrLogicalWrite)
		}
		seen[record.Key], native[record.NativeID] = true, true
		for name, count := range record.Tokens {
			if count < 0 || !slices.Contains(tokenNames, name) {
				return fmt.Errorf("%w: token count %q", ErrLogicalWrite, name)
			}
		}
		for _, count := range []*int64{record.Native.Input, record.Native.Output, record.Native.Reasoning, record.Native.CacheRead, record.Native.CacheWrite} {
			if count != nil && *count < 0 {
				return fmt.Errorf("%w: a negative native count", ErrLogicalWrite)
			}
		}
	}
	return nil
}

func validHistoryRound(round LogicalHistoryRound) bool {
	return round.Snapshot != nil && round.Container.Capture.Client == sourceid.OpenCode && round.Sweep.ID != ""
}

// CommitHistoryPage commits one page of one member in its own transaction.
// The round's first history write also admits the container, so that a first
// page commits the registration and lineage with its facts and position. A
// page commits on the member's committed position in the round's sweep, or
// starts the member's range in that sweep. A page that was already committed
// returns Repeated without a change; any other mismatch is refused, also a last
// page that an earlier round committed: only ConfirmHistoryMember covers its
// member in this round.
func (l *LogicalUsage) CommitHistoryPage(ctx context.Context, round LogicalHistoryRound, page LogicalHistoryPage) (LogicalHistoryResult, error) {
	if !validHistoryRound(round) {
		return LogicalHistoryResult{}, ErrLogicalWrite
	}
	if page.Restored {
		return LogicalHistoryResult{}, store.ErrHistoryConflict
	}
	if err := page.validate(round); err != nil {
		return LogicalHistoryResult{}, err
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return LogicalHistoryResult{}, err
	}
	defer release()
	slot := round.Container.Capture.ContainerKey
	if err := l.core.AdmitHistoryRound(ctx, tx, round.InventoryID, round.Container, round.Snapshot, round.Sweep); err != nil {
		return LogicalHistoryResult{}, err
	}
	committed, err := l.core.RequireHistoryMember(ctx, tx, round.InventoryID, slot, page.Mark)
	if err != nil {
		return LogicalHistoryResult{}, err
	}
	key := page.Mark.Key.Stored
	prior, err := readHistoryMember(ctx, tx, key)
	if err != nil {
		return LogicalHistoryResult{}, err
	}
	object := hex.EncodeToString(round.Sweep.Object)
	next := historyMember{found: true, sweep: round.Sweep.ID, after: page.Through, upper: page.Upper, resume: page.ResumeDigest, done: page.Done, head: prior.head}
	switch {
	case prior.found && prior.sweep == round.Sweep.ID && prior.after == page.Through && prior.upper == page.Upper && prior.resume == page.ResumeDigest &&
		prior.done == page.Done && (!page.Done || committed) && (page.After != "" || prior.head.Head == page.FirstHead):
		// Already committed. Nothing about the earlier transaction changes.
		return LogicalHistoryResult{Repeated: true}, nil
	case committed:
		return LogicalHistoryResult{}, store.ErrHistoryConflict
	case page.After == "":
		// A member's range starts over in this sweep. Whatever the member had
		// in an earlier sweep, including a reusable receipt, no longer holds.
		if prior.found && prior.sweep == round.Sweep.ID {
			return LogicalHistoryResult{}, store.ErrHistoryConflict
		}
		next.head = historyHead{Sweep: round.Sweep.ID, Prior: round.Sweep.Prior, State: "pending", Head: page.FirstHead, Upper: page.Upper, Object: object, Resume: page.ResumeDigest}
	case !prior.found || prior.sweep != round.Sweep.ID || prior.done || prior.after != page.After || prior.upper != page.Upper ||
		prior.resume != page.ResumeDigest || prior.head.Sweep != round.Sweep.ID || prior.head.Object != object:
		return LogicalHistoryResult{}, store.ErrHistoryConflict
	}
	var result LogicalHistoryResult
	w := l.historyWriter(ctx, tx, round.Sweep.ID, page)
	if err := w.run(&result); err != nil {
		return LogicalHistoryResult{}, err
	}
	if page.Done {
		// Only the complete, stable range can retire earlier waits. Pages
		// mark disputes with this sweep, but never settle them individually.
		verified := next.head.Head != "" && page.LastHead == next.head.Head && next.head.Object == object && next.head.Upper == page.Upper && next.head.Resume == page.ResumeDigest
		if verified {
			if err := clearReplayEvidence(ctx, tx, w.client, "", "source_path=? AND read_generation<>?", []any{w.path, w.Mark.Generation},
				func(pendingReplayPosition) bool { return false }); err != nil {
				return LogicalHistoryResult{}, err
			}
		}
		held, err := w.held()
		if err != nil {
			return LogicalHistoryResult{}, err
		}
		next.head.State = "sweep"
		if !held && verified {
			next.head.State, result.Reusable = "reusable", true
		}
	}
	if err := saveHistoryMember(ctx, tx, key, slot, prior, next); err != nil {
		return LogicalHistoryResult{}, historyConflict(err)
	}
	if page.Project != nil {
		if err := saveHistoryProject(ctx, tx, key, page.Session, *page.Project); err != nil {
			return LogicalHistoryResult{}, err
		}
	}
	if page.Done {
		if err := l.core.CommitHistoryCoverage(ctx, tx, round.InventoryID, slot, page.Mark, page.VerifiedToken, result.Reusable); err != nil {
			return LogicalHistoryResult{}, err
		}
	}
	return result, tx.Commit()
}

// ConfirmHistoryMember commits a member's coverage in the round from its
// committed receipt, without reading it again or writing a fact. A reused
// receipt becomes the receipt of the round's sweep in the same transaction.
func (l *LogicalUsage) ConfirmHistoryMember(ctx context.Context, round LogicalHistoryRound, confirm LogicalHistoryConfirm) error {
	if confirm.Restored {
		return store.ErrHistoryConflict
	}
	mark := confirm.Mark
	if !validHistoryRound(round) || mark.Key.Client != sourceid.OpenCode || mark.Domain != ingest.DomainUsage || mark.Lineage != round.Container.Capture.Lineage ||
		mark.CapturedToken == "" || confirm.VerifiedToken != mark.CapturedToken || confirm.ResumeDigest == "" || confirm.Upper == "" || confirm.Reuse == (confirm.Head == "") {
		return ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return err
	}
	defer release()
	slot := round.Container.Capture.ContainerKey
	if err := l.core.AdmitHistoryRound(ctx, tx, round.InventoryID, round.Container, round.Snapshot, round.Sweep); err != nil {
		return err
	}
	committed, err := l.core.RequireHistoryMember(ctx, tx, round.InventoryID, slot, mark)
	if err != nil {
		return err
	}
	prior, err := readHistoryMember(ctx, tx, mark.Key.Stored)
	if err != nil {
		return err
	}
	object := hex.EncodeToString(round.Sweep.Object)
	receipt := prior.found && prior.done && prior.upper == confirm.Upper && prior.resume == confirm.ResumeDigest &&
		prior.head.Sweep == prior.sweep && prior.head.Upper == confirm.Upper && prior.head.Resume == confirm.ResumeDigest
	switch {
	case !receipt:
		return store.ErrHistoryConflict
	case committed:
		// Already confirmed in this round, from the receipt of its sweep.
		if prior.sweep != round.Sweep.ID || prior.head.Object != object || confirm.Reuse && prior.head.Head != confirm.Head {
			return store.ErrHistoryConflict
		}
		return nil
	case !confirm.Reuse:
		if prior.sweep != round.Sweep.ID || prior.head.Object != object {
			return store.ErrHistoryConflict
		}
	default:
		if round.Sweep.Prior == "" || prior.sweep != round.Sweep.Prior || prior.head.State != "reusable" ||
			prior.head.Head != confirm.Head || prior.head.Object != object {
			return store.ErrHistoryConflict
		}
		next := prior
		next.sweep, next.head.Sweep = round.Sweep.ID, round.Sweep.ID
		next.head.Prior = round.Sweep.Prior
		if err := saveHistoryMember(ctx, tx, mark.Key.Stored, slot, prior, next); err != nil {
			return historyConflict(err)
		}
	}
	if err := l.core.CommitHistoryCoverage(ctx, tx, round.InventoryID, slot, mark, confirm.VerifiedToken, prior.head.State == "reusable"); err != nil {
		return err
	}
	return tx.Commit()
}

// CarryHistoryMembers binds completed ranges of the same sweep to this
// inventory's tokens in one transaction. Only the history axis is written.
func (l *LogicalUsage) CarryHistoryMembers(ctx context.Context, round LogicalHistoryRound, marks []ingest.LogicalMark) error {
	if !validHistoryRound(round) || len(marks) == 0 {
		return ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return err
	}
	defer release()
	if err := l.core.CarryHistoryCoverage(ctx, tx, round.InventoryID, round.Container, round.Snapshot, round.Sweep, marks); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishHistorySweep ends a round of a history sweep once every member of its
// manifest is confirmed, also a manifest without members. It hides no source:
// the history axis never confirms an absence. held reports confirmed members
// with unstable heads or unresolved records: the container stays uncovered and the inventory
// can only finish as partial.
func (l *LogicalUsage) FinishHistorySweep(ctx context.Context, round LogicalRound) (held bool, err error) {
	if round.Snapshot == nil || round.Container.Capture.Client != sourceid.OpenCode {
		return false, ErrLogicalWrite
	}
	tx, release, err := beginSourcePublication(ctx, l.core.DB)
	if err != nil {
		return false, err
	}
	defer release()
	if held, err = l.core.ContainerHeld(ctx, tx, round.InventoryID, round.Container); err != nil || held {
		return held, err
	}
	if err := l.core.CompleteHistorySweep(ctx, tx, round.InventoryID, round.Container, round.Snapshot); err != nil {
		return false, err
	}
	return false, tx.Commit()
}

// historyConflict reports a state row that changed since it was read.
func historyConflict(err error) error {
	if errors.Is(err, ErrLogicalWrite) {
		return store.ErrHistoryConflict
	}
	return err
}

// saveHistoryProject keeps one project per session. Only a strictly later
// update replaces it; older or equally old evidence changes nothing. The same
// project later only moves its time, which publishes nothing.
func saveHistoryProject(ctx context.Context, tx *sql.Tx, key, session string, project LogicalHistoryProject) error {
	at := historyTime(project.UpdatedAt)
	var changed bool
	err := tx.QueryRowContext(ctx, `SELECT (history_project_id,history_project_label) IS NOT (?,?) FROM opencode_session_state
	  WHERE source_key=? AND (history_project_updated_at IS NULL OR history_project_updated_at<?)`, project.ID, project.Label, key, at).Scan(&changed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if changed {
		if err := store.MarkOpenCodeHistoryChanged(ctx, tx, session); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE opencode_session_state SET history_project_id=?,history_project_label=?,history_project_updated_at=?
	  WHERE source_key=? AND (history_project_updated_at IS NULL OR history_project_updated_at<?)`,
		project.ID, project.Label, at, key, at)
	return err
}

// historyTimeLayout has a fixed width, so that stored times compare as text.
const historyTimeLayout = "2006-01-02T15:04:05.000000000Z"

func historyTime(at time.Time) string { return at.UTC().Format(historyTimeLayout) }

// historyWriter is one page's facts.
type historyWriter struct {
	*logicalWriter
	page LogicalHistoryPage
}

// historyWriter writes under the sweep as its generation, so that the waits a
// page adds name the sweep that read them, across the sweep's rounds.
func (l *LogicalUsage) historyWriter(ctx context.Context, tx *sql.Tx, sweep string, page LogicalHistoryPage) *historyWriter {
	mark := page.Mark
	mark.Generation = sweep
	write := &LogicalMemberWrite{Mark: mark, FormatID: page.FormatID, FormatRevision: page.FormatRevision, Session: page.Session, StartedAt: page.StartedAt}
	return &historyWriter{logicalWriter: &logicalWriter{LogicalMemberWrite: write, registry: l.registry, ctx: ctx, tx: tx, client: page.Mark.Key.Client,
		path: page.Mark.Key.Stored, detached: sourceid.Detached(page.Mark.Key).Stored, present: map[string]bool{}, older: map[LogicalSuperseded]bool{},
		counted: map[string]bool{}, affected: map[string][2]string{}}, page: page}
}

func (w *historyWriter) run(result *LogicalHistoryResult) error {
	for _, record := range w.page.Records {
		var err error
		if record.At.IsZero() {
			err = w.undated(record, result)
		} else {
			err = w.dated(record, result)
		}
		if err != nil {
			return err
		}
	}
	if err := w.saveSource(); err != nil {
		return err
	}
	result.LogicalWriteResult.add(w.result)
	return rebuildSessions(w.ctx, w.tx, w.affected)
}

// held reports that a record of the member still waits.
func (w *historyWriter) held() (held bool, err error) {
	err = w.tx.QueryRowContext(w.ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence WHERE client=? AND kind='pending' AND source_path=?)`,
		w.client, w.path).Scan(&held)
	return held, err
}

// saveSource adds a source that no current projection has made
// visible yet. An existing source keeps its visibility and position, and is
// only rewritten when this page counted or corrected a record or knows an
// earlier session start, so that a page that only moves its position changes
// no published source.
func (w *historyWriter) saveSource() error {
	started := ""
	if !w.StartedAt.IsZero() {
		started = w.StartedAt.UTC().Format(sessionStartLayout)
	}
	result, err := w.tx.ExecContext(w.ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,session_started_at,
	    parser_version,imported,replaced,client,source_kind,format_id,adapter_cursor,changed_at)
	  VALUES(?,?,?,?,'',?,?,?,?,?,?,?,?,'',-2) ON CONFLICT(path) DO NOTHING`,
		w.path, w.Mark.Lineage, notAFile, notAFile, w.Session, started, w.FormatRevision, w.result.New, w.result.Corrected, w.client, sourceid.DBSession, w.FormatID)
	if err != nil {
		return err
	}
	if added, err := result.RowsAffected(); err != nil || added == 1 {
		return err
	}
	var owned, changed bool
	err = w.tx.QueryRowContext(w.ctx, `SELECT client=?2 AND source_kind=?3 AND identity=?4,
	    ?5>0 OR ?6>0 OR ?7<>'' AND (session_started_at='' OR ?7<session_started_at)
	  FROM usage_source_files WHERE path=?1`, w.path, w.client, sourceid.DBSession, w.Mark.Lineage, w.result.New, w.result.Corrected, started).Scan(&owned, &changed)
	if err != nil {
		return err
	}
	if !owned {
		return ErrLogicalWrite
	}
	if !changed {
		return nil
	}
	return expectOneRow(w.tx.ExecContext(w.ctx, `UPDATE usage_source_files SET imported=imported+?,replaced=replaced+?,
	    session_started_at=CASE WHEN ?='' OR (session_started_at<>'' AND session_started_at<?) THEN session_started_at ELSE ? END
	  WHERE path=? AND client=? AND source_kind=? AND identity=?`,
		w.result.New, w.result.Corrected, started, started, started, w.path, w.client, sourceid.DBSession, w.Mark.Lineage))
}

func (r LogicalSourceRevision) comparisonTime() string {
	if r.UpdatedAt.IsZero() {
		return ""
	}
	return historyTime(r.UpdatedAt)
}

func (w *historyWriter) event(record LogicalHistoryRecord) Event {
	event := w.logicalWriter.event(record.LogicalRecord)
	event.Facts.logicalRevision = record.Source.Digest
	event.Facts.openCode = &openCodeFacts{RevisionAt: record.Source.comparisonTime(), Digest: record.Source.Digest, Provider: record.Provider, NativeTokens: record.Native}
	return event
}

// dated counts a dated record, or compares it with what its key counts.
func (w *historyWriter) dated(record LogicalHistoryRecord, result *LogicalHistoryResult) error {
	event := w.event(record)
	var prior Event
	var turn sql.NullInt64
	var stored sql.NullString
	var vector store.UsageEvidenceVector
	err := w.tx.QueryRowContext(w.ctx, `SELECT e.client,e.session_id,e.source_path,e.event_id,e.model,e.turn_index,
	  e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,
	  e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,f.facts_json
	  FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.event_key=?`, record.Key).Scan(
		&prior.Client, &prior.SessionID, &prior.SourcePath, &prior.EventID, &prior.Model, &turn,
		&vector.Input, &vector.CachedInput, &vector.Output, &vector.Read, &vector.Creation,
		&vector.Write5m, &vector.Write1h, &vector.Write, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		promoted, err := w.dropUndated(record.Key)
		if err != nil {
			return err
		}
		if promoted {
			result.Promoted++
		}
		return w.insert(event)
	}
	if err != nil {
		return err
	}
	if prior.Client != event.Client {
		return ErrLogicalForeignKey
	}
	var facts RequestFacts
	if stored.Valid {
		if err := facts.Scan(stored.String); err != nil {
			return err
		}
	}
	compared, known := time.Time{}, facts.openCode != nil && facts.openCode.RevisionAt != ""
	if known {
		if compared, err = time.Parse(historyTimeLayout, facts.openCode.RevisionAt); err != nil {
			return err
		}
	}
	at := record.Source.UpdatedAt
	switch digest := record.Source.Digest; {
	case digest == facts.logicalRevision:
		if at.IsZero() || known && !at.After(compared) {
			break
		}
		// The same values, compared later: only the comparison advances.
		facts.openCode = event.Facts.openCode
		encoded, err := encodeRequestFacts(Event{Facts: &facts, EventAt: facts.ObservedAt})
		if err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, upsertRequestFactsSQL, record.Key, encoded.String); err != nil {
			return err
		}
		result.Compared++
	case at.IsZero():
		return w.hold(event)
	case facts.openCode == nil && slices.Contains(facts.logicalSuperseded, digest), known && at.Before(compared):
		// A revision known to be older. Between compared revisions only time
		// decides: a digest names values, and a later revision may return to
		// values that an earlier one had.
	case known && at.After(compared):
		// A page never attaches or moves a record between sources: that is
		// the current projection's. The record keeps its source.
		event.SourcePath = prior.SourcePath
		event.Facts.logicalSuperseded = supersededRevisions(facts, digest, facts.logicalRevision)
		encoded, err := encodeRequestFacts(event)
		if err != nil {
			return err
		}
		if err := expectOneRow(w.tx.ExecContext(w.ctx, replaceUsageEventSQL, append(usageEventValues(event)[2:], event.Key, event.Client)...)); err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, upsertRequestFactsSQL, event.Key, encoded.String); err != nil {
			return err
		}
		w.touch(prior.SessionID)
		w.touch(event.SessionID)
		w.result.Corrected++
	default:
		// Other values at the same time, or a count no page compared: nothing
		// proves either one newer.
		return w.hold(event)
	}
	return nil
}

// dropUndated removes the undated history of a key that now counts with a
// date.
func (w *historyWriter) dropUndated(key string) (bool, error) {
	result, err := w.tx.ExecContext(w.ctx, `DELETE FROM opencode_record_state WHERE record_kind='undated_history' AND record_key=?`, key)
	if err != nil {
		return false, err
	}
	removed, err := result.RowsAffected()
	return removed == 1, err
}

// undated keeps a record without a date aside. A key that counts with a date
// keeps it: a restored undated revision never removes date evidence.
func (w *historyWriter) undated(record LogicalHistoryRecord, result *LogicalHistoryResult) error {
	var dated bool
	if err := w.tx.QueryRowContext(w.ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE event_key=?)`, record.Key).Scan(&dated); err != nil || dated {
		return err
	}
	w.result.Undated++
	at, native := record.Source.comparisonTime(), record.Native
	// The same values in the same session, compared later, publish nothing.
	var prior string
	var same bool
	err := w.tx.QueryRowContext(w.ctx, `SELECT coalesce(revision_at,''),(source_key,revision_digest)=(?,?) FROM opencode_record_state
      WHERE record_kind='undated_history' AND record_key=?`, w.path, record.Source.Digest, record.Key).Scan(&prior, &same)
	if err == nil {
		if !same && (at == "" || prior == "") {
			return w.hold(w.event(record))
		}
		if prior >= at {
			return nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind,revision_at,revision_digest,provider_id,model_id,
	    tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
	  VALUES(?,0,?,'undated_history',nullif(?,''),?,nullif(?,''),?,?,?,?,?,?)
	  ON CONFLICT(record_key) WHERE record_kind='undated_history' DO UPDATE SET source_key=excluded.source_key,revision_at=excluded.revision_at,
	    revision_digest=excluded.revision_digest,provider_id=excluded.provider_id,model_id=excluded.model_id,tokens_input=excluded.tokens_input,
	    tokens_output=excluded.tokens_output,tokens_reasoning=excluded.tokens_reasoning,tokens_cache_read=excluded.tokens_cache_read,
	    tokens_cache_write=excluded.tokens_cache_write`,
		w.path, record.Key, at, record.Source.Digest, record.Provider, record.Model, native.Input, native.Output, native.Reasoning, native.CacheRead, native.CacheWrite); err != nil {
		return err
	}
	if same {
		return nil
	}
	return store.MarkOpenCodeHistoryChanged(w.ctx, w.tx, w.Session)
}
