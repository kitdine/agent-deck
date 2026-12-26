package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

// Repair bounds. A visit reads a source for repairVisitBytes and leaves the
// rest to a later visit of the same or the next pass; one whose facts are
// decided stops after repairHead. A record longer than repairRecordBytes is
// projected to short fields without being held. A pass ends after repairTimeLimit, but every
// visit reads at least one record or repairHead bytes, so each pass advances.
var (
	repairHead        = int64(64 << 10)
	repairVisitBytes  = int64(4 << 20)
	repairRecordBytes = 8 << 20
	repairTimeLimit   = 30 * time.Second
)

// repairAttempts bounds the reads of one unreadable source generation.
const repairAttempts = 3

// FactRepair is the recomputed start time, facts, working directory, parent
// and titles of one row that predates RecordFacts.
type FactRepair struct {
	SourcePath, Client, SessionID string
	FirstAt                       string
	storedProject, aliases        string
	storedFacts                   RecordFacts
	partialFacts
}

// partialFacts is what the records read so far say about a row.
type partialFacts struct {
	FirstAt         string      `json:"first_at,omitempty"`
	Facts           RecordFacts `json:"facts,omitempty"`
	Project         string      `json:"project,omitempty"`
	ProjectPriority int         `json:"project_priority,omitempty"`
	ParentID        string      `json:"parent_id,omitempty"`
	CustomTitle     string      `json:"custom_title,omitempty"`
	AITitle         string      `json:"ai_title,omitempty"`
}

func (r *partialFacts) mergeTitles(custom, generated string) {
	r.CustomTitle, r.AITitle = first(custom, r.CustomTitle), first(generated, r.AITitle)
}

// repairState is the resumable part of one source's read.
type repairState struct {
	Checkpoint    string                   `json:"checkpoint,omitempty"`
	Current       string                   `json:"current,omitempty"`
	TreeOwner     string                   `json:"codex_tree_owner,omitempty"`
	TreeFromHead  bool                     `json:"codex_tree_from_head,omitempty"`
	SourceProject string                   `json:"source_project,omitempty"`
	ProjectID     string                   `json:"project_id,omitempty"`
	ProjectRank   int                      `json:"project_rank,omitempty"`
	Stalled       int                      `json:"stalled,omitempty"`
	Projection    *repairProjection        `json:"projection,omitempty"`
	Rows          map[string]*partialFacts `json:"rows"`
}

// repairSource is one source with rows to complete.
type repairSource struct {
	client, path, identity, prefixHash, tailHash string
	cursor, size, modifiedAt, changedAt          int64
	physical, generation                         string
	retry                                        bool
	recoveredTail                                string
	tailInput                                    *repairTail
	rows                                         map[string]*FactRepair

	offset           int64
	head             string
	failures         int
	failedGeneration string
	state            repairState
	done, changed    bool
}

// FactRepairs is the outcome of one planning pass.
type FactRepairs struct {
	sources []*repairSource
	// Pending reports unfinished repairs or a source due for another attempt.
	Pending bool
}

// Empty reports a pass that found nothing to write.
func (r FactRepairs) Empty() bool { return len(r.sources) == 0 }

// PlanFactRepairs reads the sources whose rows predate RecordFacts, from where
// the previous pass left them. A source that no longer matches the index must
// be scanned first. Read failures remain pending until the retry limit.
// Planning writes nothing.
func PlanFactRepairs(ctx context.Context, db *sql.DB) (FactRepairs, error) {
	var out FactRepairs
	sources, err := repairSources(ctx, db)
	if err != nil {
		return out, err
	}
	deadline := time.Now().Add(repairTimeLimit)
	for queue := sources; len(queue) > 0; {
		var next []*repairSource
		for at, source := range queue {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if at > 0 && time.Now().After(deadline) {
				next = append(next, queue[at:]...)
				break
			}
			if more, err := source.visit(ctx, deadline); err != nil {
				return out, err
			} else if more {
				next = append(next, source)
			}
		}
		if time.Now().After(deadline) {
			out.Pending = len(next) > 0
			break
		}
		queue = next
	}
	for _, source := range sources {
		out.Pending = out.Pending || source.retry
		if source.done || source.changed {
			out.sources = append(out.sources, source)
		}
	}
	return out, nil
}

// Old writers leave the tail column unchanged even when the cursor moves.
const legacyTailSQL = `(s.tail_hash NOT GLOB CAST(s.cursor AS TEXT)||':*' OR length(s.tail_hash)<>length(CAST(s.cursor AS TEXT))+65)`

const repairCandidatesSQL = `WHERE (m.record_facts&1=0 OR m.record_facts&?<>0 OR ` + legacyTailSQL + `) AND substr(m.source_path,1,5)<>'otel:' AND s.identity<>? AND m.client<>?`

// repairCandidates selects the rows to repair. A database source has no file to
// repair; its cursor's ownership excludes it.
func repairCandidates(ctx context.Context, executor sessionExecutor) (string, error) {
	owned, err := logicalSessionOwnedColumn(ctx, executor, "s")
	return repairCandidatesSQL + " AND NOT " + owned, err
}

// factRepairPaths selects candidates without opening files or decoding progress.
// A normal scan may replace these rows before repair, so PlanFactRepairs still
// checks eligibility when it resumes work.
func factRepairPaths(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	candidates, err := repairCandidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.source_path FROM session_metadata m
 JOIN session_sources s ON s.source_path=m.source_path `+candidates, int64(FactTitlesDropped), replaceDocumentsSourceIdentity, ingest.Antigravity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths[path] = true
	}
	return paths, rows.Err()
}

// repairSources lists the sources to complete, those already begun last, so
// one large source cannot keep the others waiting.
func repairSources(ctx context.Context, db *sql.DB) ([]*repairSource, error) {
	candidates, err := repairCandidates(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT m.source_path,m.client,m.session_id,m.model,m.first_at,m.record_facts,m.project,m.previous_first_at,s.identity,s.prefix_hash,s.tail_hash,s.cursor,s.size,s.modified_at,s.changed_at,
coalesce(p.identity,''),coalesce(p.offset,0),coalesce(p.head,''),coalesce(p.failures,0),coalesce(p.failed_generation,''),coalesce(p.state,'')
FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path LEFT JOIN session_fact_progress p ON p.source_path=m.source_path
`+candidates+` ORDER BY coalesce(p.offset,0),m.source_path,m.session_id`, int64(FactTitlesDropped), replaceDocumentsSourceIdentity, ingest.Antigravity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []*repairSource
	for rows.Next() {
		item, source := &FactRepair{}, &repairSource{rows: map[string]*FactRepair{}}
		var model, progressIdentity, state string
		if err := rows.Scan(&item.SourcePath, &item.Client, &item.SessionID, &model, &item.FirstAt, &item.storedFacts, &item.storedProject, &item.aliases, &source.identity, &source.prefixHash, &source.tailHash, &source.cursor, &source.size, &source.modifiedAt, &source.changedAt,
			&progressIdentity, &source.offset, &source.head, &source.failures, &source.failedGeneration, &state); err != nil {
			return nil, err
		}
		if last := len(sources) - 1; last >= 0 && sources[last].path == item.SourcePath {
			source = sources[last]
		} else {
			source.client, source.path = item.Client, item.SourcePath
			if progressIdentity != source.identity || json.Unmarshal([]byte(state), &source.state) != nil || source.state.Checkpoint != source.checkpoint() {
				source.restart()
			}
			sources = append(sources, source)
		}
		item.storedFacts &^= FactTitlesDropped
		if tailAt(source.cursor, source.tailHash) == "" {
			item.storedFacts &= FactBackground | FactProjectWorktree
		}
		// Only a session without any response can be local commands alone.
		if item.Client == "claude" && model != "" && model != "<synthetic>" {
			item.storedFacts |= FactModelCall
		}
		item.Facts = item.storedFacts
		if read := source.state.Rows[item.SessionID]; read != nil {
			item.merge(*read)
		}
		source.rows[item.SessionID] = item
	}
	return sources, errors.Join(rows.Err(), rows.Close())
}

func (s *repairSource) checkpoint() string {
	return fmt.Sprintf("%d:%s:%s", s.cursor, s.prefixHash, s.tailHash)
}

func (s *repairSource) restart() {
	s.offset, s.head, s.state = 0, "", repairState{Checkpoint: s.checkpoint()}
	for _, row := range s.rows {
		row.partialFacts = partialFacts{Facts: row.storedFacts}
	}
}

func (r *FactRepair) merge(read partialFacts) {
	r.partialFacts.FirstAt = earliestTime(r.partialFacts.FirstAt, read.FirstAt)
	r.Facts |= read.Facts
	if read.Facts&FactCodexTreeParent != 0 {
		r.ParentID = read.ParentID
	} else {
		r.ParentID = first(r.ParentID, read.ParentID)
	}
	r.mergeTitles(read.CustomTitle, read.AITitle)
	if read.Project != "" && read.ProjectPriority > r.ProjectPriority {
		r.Project, r.ProjectPriority = read.Project, read.ProjectPriority
	}
}

// visit reads the next part of a source and reports whether more is left.
func (s *repairSource) visit(ctx context.Context, deadline time.Time) (bool, error) {
	s.physical = ingest.RolloutPath(s.client, s.path)
	info, statErr := os.Stat(s.physical)
	if statErr == nil && !info.Mode().IsRegular() {
		return false, nil
	}
	input, file, closeInput, openErr := ingest.OpenRolloutContentFile(s.client, s.physical)
	var opened fs.FileInfo
	if openErr == nil {
		defer closeInput()
		opened, openErr = file.Stat()
	}
	if openErr != nil {
		s.generation = signatureOrError(info, statErr)
		if s.failures < repairAttempts || s.failedGeneration != s.generation {
			s.fail()
		}
		return false, nil
	}
	s.generation = fileSignature(opened)
	if !opened.Mode().IsRegular() || s.failures >= repairAttempts && s.failedGeneration == s.generation {
		return false, nil
	}
	plain := s.physical == s.path
	s.recoveredTail, s.tailInput = "", nil
	indexed, err := s.indexed(file, opened, plain)
	if err != nil {
		s.fail()
		return false, nil
	}
	if !indexed {
		return false, nil
	}
	if s.head != s.generation {
		s.restart()
	}
	if s.state.Stalled >= repairAttempts {
		return false, nil
	}
	if !plain && tailAt(s.cursor, s.tailHash) == "" {
		s.tailInput = &repairTail{Reader: input, end: s.cursor}
		input = s.tailInput
	}
	before := s.offset
	more, err := s.read(ctx, deadline, input, file, opened.Size(), plain)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return s.recordRead(before, more, err), nil
}

// recordRead advances the checkpoint and its retry budgets after a visit.
func (s *repairSource) recordRead(before int64, more bool, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		s.changed, s.head = true, s.generation
		s.state.Stalled++
		s.retry = s.state.Stalled < repairAttempts
		return false
	}
	if err != nil || (!more && s.tailInput != nil && s.tailInput.offset < s.cursor) {
		s.restart()
		s.fail()
		return false
	}
	if s.offset > before {
		s.state.Stalled = 0
	}
	s.changed, s.done, s.head = true, !more, s.generation
	if s.done && s.tailInput != nil {
		digest := sha256.Sum256(s.tailInput.bytes[:min(s.cursor, 4096)])
		s.recoveredTail = packTail(s.cursor, hex.EncodeToString(digest[:]))
	}
	s.keep()
	return more
}

// Capture only the tail of the indexed prefix while reading a legacy rollout.
type repairTail struct {
	io.Reader
	offset, end int64
	bytes       [4096]byte
}

func (r *repairTail) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	start := max(0, r.end-4096)
	lo, hi := max(r.offset, start), min(r.offset+int64(n), r.end)
	if lo < hi {
		copy(r.bytes[lo-start:], p[lo-r.offset:hi-r.offset])
	}
	r.offset += int64(n)
	return n, err
}

func (s *repairSource) fail() {
	if s.failedGeneration != s.generation {
		s.failures = 0
	}
	s.changed = true
	s.failures, s.failedGeneration = s.failures+1, s.generation
	s.retry = s.failures < repairAttempts
}

func signatureOrError(info fs.FileInfo, err error) string {
	if err != nil {
		return "unreadable:" + err.Error()
	}
	return fileSignature(info)
}

// indexed checks the source from the same descriptor used to read its facts.
func (s *repairSource) indexed(file *os.File, info fs.FileInfo, plain bool) (bool, error) {
	observed := ingest.ObserveSource(s.client, file.Name(), 0, info)
	indexedGeneration := observed.Identity == s.identity && observed.Size == s.size &&
		observed.ModifiedAt == s.modifiedAt && (s.changedAt == 0 || observed.ChangedAt == s.changedAt)
	if !plain {
		return indexedGeneration, nil
	}
	if observed.Identity != s.identity || observed.Size < s.cursor {
		return false, nil
	}
	anchor, _, _ := ingest.UnpackPrefix(s.prefixHash)
	head, err := anchorHash(readset.Reader(io.NewSectionReader(file, 0, s.cursor), "session", s.path, "prefix_verify", "repair_head"), min(s.cursor, 4096))
	if err != nil || head != anchor {
		return false, err
	}
	tail, err := tailHash(readset.At(file, "session", s.path, "repair_tail"), s.cursor)
	if err != nil {
		return false, err
	}
	expected := tailAt(s.cursor, s.tailHash)
	if expected == tail {
		return true, nil
	}
	// A matching indexed generation can also have a stale tail at the
	// same cursor: an old writer may have indexed an equal-length rewrite.
	if expected == "" || indexedGeneration && s.changedAt != 0 {
		s.recoveredTail = packTail(s.cursor, tail)
		return true, nil
	}
	return false, nil
}

func fileSignature(info fs.FileInfo) string {
	identity, changedAt, _ := ingest.FileGeneration(info)
	return identity + ":" + strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(changedAt, 10)
}

// read consumes whole records, or saves the bounded projection of a long
// record so the next visit can continue where it stopped.
func (s *repairSource) read(ctx context.Context, deadline time.Time, input io.Reader, file *os.File, size int64, plain bool) (bool, error) {
	if s.offset == 0 {
		s.state.TreeFromHead = true
	}
	if plain {
		if _, err := input.(io.Seeker).Seek(s.offset, io.SeekStart); err != nil {
			return false, err
		}
		input = readset.Reader(input, "session", s.path, "parse", "fact_repair")
	} else {
		input = readset.Reader(input, "session", s.path, "parse", "fact_repair")
		replay, cancel := context.WithDeadline(ctx, deadline)
		err := discard(replay, input, s.offset)
		cancel()
		if err != nil {
			return false, err
		}
	}
	reader := bufio.NewReaderSize(input, int(repairHead))
	start := s.offset
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) && !errors.Is(err, io.EOF) {
			return false, err
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			// An unfinished last record is read by the normal scan if completed.
			if s.state.Projection != nil {
				s.passOver()
			}
			s.finish()
			return false, nil
		}
		expired := time.Now().After(deadline)
		projection := s.state.Projection
		if projection == nil && (len(line)+len(chunk) > repairRecordBytes || (err != nil && expired)) {
			projection = &repairProjection{}
			projection.feed(line)
			s.offset += int64(len(line))
			line, s.state.Projection = nil, projection
		}
		if projection != nil {
			projection.feed(chunk)
			s.offset += int64(len(chunk))
			if err == nil {
				if projected := projection.record(); projected != nil {
					s.consumeRecord(projected)
				} else {
					s.passOver()
				}
				s.state.Projection = nil
			}
		} else if line = append(line, chunk...); err == nil {
			s.offset += int64(len(line))
			s.consume(bytes.TrimSuffix(line, []byte{'\n'}))
			line = line[:0]
		}
		if err == nil && s.offset >= repairHead && (s.tailInput == nil || s.tailInput.offset >= s.cursor) && s.decided() {
			s.finish()
			if s.client == "claude" {
				readTailTitles(readset.At(file, "session", s.path, "title_tail"), size, s.rows)
			}
			return false, nil
		}
		if s.offset > start && (expired || plain && s.offset-start >= repairVisitBytes) &&
			(s.state.Projection == nil || !s.state.Projection.pendingKey()) {
			return true, nil
		}
	}
}

func discard(ctx context.Context, input io.Reader, bytes int64) error {
	for bytes > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		read, err := io.CopyN(io.Discard, input, min(bytes, 1<<20))
		if err != nil {
			return err
		}
		bytes -= read
	}
	return nil
}

func (s *repairSource) consume(line []byte) {
	var v map[string]any
	if json.Unmarshal(line, &v) != nil {
		return
	}
	s.consumeRecord(v)
}

func (s *repairSource) consumeRecord(v map[string]any) {
	id, _, meta := extract(s.client, v, s.state.Current)
	if id != "" {
		s.state.Current = id
	}
	// An older interrupted repair did not retain the first-meta witness.
	// Leave its relationship to the normal versioned source read.
	if s.state.TreeFromHead {
		observeTreeOwner(s.client, v, &s.state.TreeOwner, &meta)
	}
	if row := s.rows[s.state.Current]; row != nil {
		row.merge(partialFacts{FirstAt: meta.FirstAt, Facts: meta.facts, Project: meta.Project, ProjectPriority: meta.projectPriority,
			ParentID: meta.parentID, CustomTitle: meta.customTitle, AITitle: meta.aiTitle})
	}
	if id != "" && meta.Project != "" && (s.state.ProjectID == "" || id < s.state.ProjectID ||
		id == s.state.ProjectID && meta.projectPriority > s.state.ProjectRank) {
		s.state.ProjectID, s.state.SourceProject, s.state.ProjectRank = id, meta.Project, meta.projectPriority
	}
}

// passOver accounts for a record too long to hold: it may be a prompt.
func (s *repairSource) passOver() {
	if s.client == "claude" {
		for _, row := range s.rows {
			row.Facts |= FactPrompt
		}
	}
}

// decided reports that the unread rest cannot change a start time, or the
// classification of a Claude session.
func (s *repairSource) decided() bool {
	for _, row := range s.rows {
		if row.partialFacts.FirstAt == "" {
			return false
		}
		if row.Client == "claude" && row.Facts&(FactsComplete|FactModelCall|FactPrompt|FactOtherEntry) == 0 {
			return false
		}
		if row.Client == "codex" && missingProject(row.Client, row.storedProject, row.SourcePath) &&
			(row.ProjectPriority < 2 || missingProject(row.Client, row.Project, row.SourcePath)) {
			return false
		}
	}
	return true
}

// keep stores what was read for the next visit.
func (s *repairSource) keep() {
	if s.state.Projection != nil {
		s.state.Projection.prepareCheckpoint()
	}
	s.state.Rows = make(map[string]*partialFacts, len(s.rows))
	for id, row := range s.rows {
		s.state.Rows[id] = &row.partialFacts
	}
}

func (s *repairSource) finish() {
	for _, row := range s.rows {
		// Only a Codex row that holds its source directory needs another.
		if s.client != "codex" || !missingProject(s.client, row.storedProject, row.SourcePath) {
			row.Project = ""
		} else {
			row.Project = first(row.Project, s.state.SourceProject)
		}
		row.partialFacts.FirstAt = first(row.partialFacts.FirstAt, row.FirstAt)
		row.Facts |= FactsComplete
	}
}

// ApplyFactRepairs writes a plan, writeTxRows sources per transaction: the
// finished rows that still need it, and how far the others were read. The
// sources' coverage is unchanged.
func ApplyFactRepairs(ctx context.Context, db *sql.DB, repairs *FactRepairs) error {
	for start := 0; start < len(repairs.sources); start += writeTxRows {
		tx, release, err := beginSessionPublicationTx(ctx, db)
		if err != nil {
			return err
		}
		err = applyFactRepairs(ctx, tx, &repairs.Pending, repairs.sources[start:min(start+writeTxRows, len(repairs.sources))])
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			_ = tx.Rollback()
		}
		release()
		if err != nil {
			return err
		}
	}
	return nil
}

func applyFactRepairs(ctx context.Context, tx *sql.Tx, pending *bool, sources []*repairSource) error {
	restoreCoverage, err := store.PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	for _, source := range sources {
		var current bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_sources WHERE source_path=? AND identity=? AND cursor=? AND prefix_hash=? AND tail_hash=?)`,
			source.path, source.identity, source.cursor, source.prefixHash, source.tailHash).Scan(&current)
		if err != nil {
			return err
		}
		physical := ingest.RolloutPath(source.client, source.path)
		info, statErr := os.Stat(physical)
		if !current || physical != source.physical || signatureOrError(info, statErr) != source.generation {
			*pending = true
			continue
		}
		legacy := tailAt(source.cursor, source.tailHash) == "" || source.recoveredTail != ""
		if !source.done {
			if legacy {
				if _, err := tx.ExecContext(ctx, `UPDATE session_metadata SET record_facts=record_facts&~1 WHERE source_path=? AND record_facts&1<>0`, source.path); err != nil {
					return err
				}
			}
			state, err := json.Marshal(source.state)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO session_fact_progress(source_path,identity,offset,head,failures,failed_generation,state) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(source_path) DO UPDATE SET identity=excluded.identity,offset=excluded.offset,head=excluded.head,failures=excluded.failures,failed_generation=excluded.failed_generation,state=excluded.state`,
				source.path, source.identity, source.offset, source.head, source.failures, source.failedGeneration, string(state)); err != nil {
				return err
			}
			continue
		}
		for _, item := range source.rows {
			if _, err := tx.ExecContext(ctx, `UPDATE session_metadata SET previous_first_at=?,first_at=?,
record_facts=? & CASE WHEN ? IN ('',project) THEN -1 ELSE ~? END,
project_root=CASE WHEN ? IN ('',project) THEN project_root ELSE '' END,
project=CASE WHEN ?='' THEN project ELSE ? END,parent_id=CASE WHEN ?='' THEN parent_id ELSE ? END,
custom_title=CASE WHEN ?='' THEN custom_title ELSE ? END,ai_title=CASE WHEN ?='' THEN ai_title ELSE ? END
WHERE source_path=? AND client=? AND session_id=? AND (? OR record_facts&1=0 OR record_facts&?<>0) AND EXISTS(SELECT 1 FROM session_sources s WHERE s.source_path=session_metadata.source_path AND s.identity=? AND s.cursor=? AND s.prefix_hash=? AND s.tail_hash=?)`,
				correctedAliases(item.aliases, item.FirstAt, item.partialFacts.FirstAt), item.partialFacts.FirstAt, int64(item.Facts), item.Project, int64(FactProjectWorktree),
				item.Project, item.Project, item.Project, item.ParentID, item.ParentID, item.CustomTitle, item.CustomTitle, item.AITitle, item.AITitle,
				item.SourcePath, item.Client, item.SessionID, legacy, int64(FactTitlesDropped), source.identity, source.cursor, source.prefixHash, source.tailHash); err != nil {
				return err
			}
		}
		if legacy {
			if _, err := tx.ExecContext(ctx, `UPDATE session_sources SET tail_hash=? WHERE source_path=? AND identity=? AND cursor=? AND prefix_hash=? AND tail_hash=?`,
				source.recoveredTail, source.path, source.identity, source.cursor, source.prefixHash, source.tailHash); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM session_fact_progress WHERE source_path=?`, source.path); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM session_fact_progress WHERE source_path NOT IN (SELECT source_path FROM session_metadata WHERE record_facts&1=0 OR record_facts&?<>0)`, int64(FactTitlesDropped)); err != nil {
		return err
	}
	return restoreCoverage()
}
