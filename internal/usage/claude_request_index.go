package usage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// usage_claude_requests names the event that counts a request within one
// session. usage_claude_request_sources lists the transcripts whose records up
// to their checkpoint were all read by a build that keeps this index, so an
// event they hold without a request is known to carry none. A counted event in
// neither table was not checked. It may hold any request of its session, so
// its transcript is read before a new numbered message is counted. While that
// transcript cannot be read, a new message with the same measurement waits as
// pending evidence, and every other message is counted.
//
// A message that shares its request with a counted event is not counted. An
// alias in usage_correction_evidence names that event, because a later record
// of the message may lack the request. An alias says nothing about the counts.

const (
	claudeAssistantOwner = "assistant"
	claudeCompactOwner   = "compact"
)

// claudeRequestDigest is what the index stores in place of a request ID.
func claudeRequestDigest(requestID string) string {
	sum := sha256.Sum256([]byte(requestID))
	return hex.EncodeToString(sum[:])
}

func claudeRequestOwner(eventKey string) string {
	if strings.HasPrefix(eventKey, ingest.ClaudeCallKeyPrefix) {
		return claudeCompactOwner
	}
	return claudeAssistantOwner
}

const registerClaudeRequestSQL = `INSERT INTO usage_claude_requests(session_id,request_digest,owner,event_key) VALUES(?,?,?,?)
ON CONFLICT(session_id,request_digest) DO NOTHING`

func claudeRequestValues(e Event) []any {
	return []any{e.SessionID, claudeRequestDigest(e.RequestID), claudeRequestOwner(e.Key), e.Key}
}

// registerClaudeRequest records the request of an event that is stored.
func registerClaudeRequest(ctx context.Context, tx ingestionExecutor, e Event) error {
	if e.Client != "claude" || e.RequestID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, registerClaudeRequestSQL, claudeRequestValues(e)...)
	return err
}

// lookupClaudeRequestSQL finds another event that already counts a request,
// through the index, under the key of a model call or by the alias of the
// asking message, unless the asking event is itself stored.
const lookupClaudeRequestSQL = `SELECT e.event_key,` + claudeVectorColumns + `,f.facts_json
FROM usage_events e LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
WHERE e.event_key IN ((SELECT event_key FROM usage_claude_requests WHERE session_id=?1 AND request_digest=?2),?3,
    (SELECT canonical_key FROM usage_correction_evidence WHERE client='claude' AND kind='alias' AND evidence_key=?4))
  AND e.client='claude' AND e.event_key<>?4 AND NOT EXISTS(SELECT 1 FROM usage_events WHERE event_key=?4)
ORDER BY e.event_key LIMIT 1`

const claudeVectorColumns = `e.event_at,e.model,e.input_tokens,e.cached_input_tokens,e.output_tokens,
	e.cache_read_tokens,e.cache_creation_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens`

func claudeVectorTargets(v *store.UsageEvidenceVector) []any {
	return []any{&v.EventAt, &v.Model, &v.Input, &v.CachedInput, &v.Output, &v.Read, &v.Creation, &v.Write5m, &v.Write1h, &v.Write}
}

// claudeRequestVector is the measurement of e as records of one request share
// it: their times differ, their day does not.
func claudeRequestVector(e Event) (store.UsageEvidenceVector, error) {
	at, err := time.Parse(time.RFC3339Nano, e.EventAt)
	if err != nil {
		return store.UsageEvidenceVector{}, fmt.Errorf("invalid usage event timestamp %q: %w", e.EventAt, err)
	}
	vector := replayUsageVector(e)
	vector.EventAt = at.UTC().Format(time.DateOnly)
	return vector, nil
}

// claudeRequestHolder returns the key of a different event that already counts
// e's request, or "" when e may be counted. same reports that both describe
// one measurement, so e adds nothing. Otherwise which of them is right is not
// proven. An event stored earlier always keeps its own key.
func claudeRequestHolder(ctx context.Context, tx ingestionExecutor, e Event) (key string, same bool, err error) {
	if e.Client != "claude" {
		return "", false, nil
	}
	var digest, callKey string // A message without a request has only its alias.
	if e.RequestID != "" {
		digest = claudeRequestDigest(e.RequestID)
		callKey, _ = ingest.ClaudeCallKey(e.SessionID, e.RequestID)
	}
	var held store.UsageEvidenceVector
	var facts RequestFacts
	err = tx.QueryRowContext(ctx, lookupClaudeRequestSQL, e.SessionID, digest, callKey, e.Key).Scan(
		append(append([]any{&key}, claudeVectorTargets(&held)...), &facts)...)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	next, err := claudeRequestVector(e)
	if err != nil {
		return "", false, err
	}
	next.Session = ""
	held.EventAt = usageDay(held.EventAt)
	if isClaudeCall(key) != isClaudeCall(e.Key) {
		// The two records have their own times. The one that stays decides the day.
		next.EventAt = held.EventAt
		if claudeCacheSplit(e.Facts) != claudeCacheSplit(&facts) {
			return key, false, nil
		}
	}
	return key, held == next, nil
}

const (
	claudeCacheSplit5m = 1 << iota
	claudeCacheSplit1h
	claudeCacheSplitBoth = claudeCacheSplit5m | claudeCacheSplit1h
)

// claudeCacheSplit distinguishes explicit zero from an unreported split.
func claudeCacheSplit(f *RequestFacts) (fields uint8) {
	if f != nil {
		if f.CacheWrite5m != nil {
			fields |= claudeCacheSplit5m
		}
		if f.CacheWrite1h != nil {
			fields |= claudeCacheSplit1h
		}
	}
	return fields
}

const aliasClaudeRequestSQL = `INSERT INTO usage_correction_evidence(
  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family)
VALUES('claude','alias',?,?,?,?,?,?,?) ON CONFLICT(client,kind,evidence_key) DO NOTHING`

// aliasClaudeRequest keeps the association of an event that is not counted
// with the event that counts its request.
func aliasClaudeRequest(ctx context.Context, tx ingestionExecutor, e Event, holder string) error {
	family := ingest.DefaultRegistry().UsageFamily(ingest.FactIdentity{Client: sourceid.Claude, EventKey: e.Key}).Name
	_, err := tx.ExecContext(ctx, aliasClaudeRequestSQL, e.Key, e.SessionID, e.SourceOffset, e.SourceOffset+1, e.SourcePath, holder, family)
	return err
}

// claudeRequestsOverlap reports whether events may count a request that
// another event counts, in this capture or in the store. Such a source is
// published in one ordinary transaction, where each event is decided alone.
func claudeRequestsOverlap(ctx context.Context, tx *sql.Tx, events []Event) (bool, error) {
	type request struct{ session, digest string }
	owners := make(map[request]string)
	var requests [][4]string
	var keys []string
	unnumbered := make(map[string]bool)
	var calls []Event
	for _, e := range events {
		if e.Client != "claude" {
			continue
		}
		if isClaudeCall(e.Key) {
			calls = append(calls, e)
		}
		keys = append(keys, e.Key)
		if e.RequestID == "" {
			unnumbered[e.SessionID] = true
			continue
		}
		id := request{e.SessionID, claudeRequestDigest(e.RequestID)}
		if key, seen := owners[id]; seen {
			if key != e.Key {
				return true, nil
			}
			continue
		}
		owners[id] = e.Key
		callKey, _ := ingest.ClaudeCallKey(e.SessionID, e.RequestID)
		requests = append(requests, [4]string{id.session, id.digest, e.Key, callKey})
	}
	if len(requests) != 0 {
		raw, err := json.Marshal(requests)
		if err != nil {
			return false, err
		}
		var overlap bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?1) j CROSS JOIN usage_claude_requests r
		    ON r.session_id=j.value->>0 AND r.request_digest=j.value->>1 WHERE r.event_key<>j.value->>2)
		  OR EXISTS(SELECT 1 FROM json_each(?1) j CROSS JOIN usage_events e
		    ON e.event_key=j.value->>3 WHERE e.event_key<>j.value->>2)`, string(raw)).Scan(&overlap)
		if err != nil || overlap {
			return overlap, err
		}
	}
	if len(keys) != 0 {
		raw, err := json.Marshal(keys)
		if err != nil {
			return false, err
		}
		var overlap bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?) j CROSS JOIN usage_correction_evidence a
		    ON a.client='claude' AND a.kind='alias' AND a.evidence_key=j.value)`, string(raw)).Scan(&overlap)
		if err != nil || overlap {
			return overlap, err
		}
	}
	// A message without a request cannot be told apart from a counted call.
	for session := range unnumbered {
		var overlap bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_claude_requests WHERE session_id=? AND owner=?)`,
			session, claudeCompactOwner).Scan(&overlap)
		if err == nil && !overlap {
			overlap, err = claudeSessionHasCalls(ctx, tx, session)
		}
		if err != nil || overlap {
			return overlap, err
		}
	}
	for _, e := range calls {
		if overlaps, err := claudeOverlaps(ctx, tx, e); err != nil || len(overlaps) != 0 {
			return true, err
		}
	}
	return false, nil
}

// claudeRound is what one discovery knows about Claude transcripts. A path
// stored earlier only helps to find a transcript in it: the path may belong to
// another home, or to a file that has moved. Nothing else is ever opened.
type claudeRound struct {
	root    string
	entries map[string]InventoryEntry
	// names holds the entry with a file name, or a zero one if several share it.
	names map[string]InventoryEntry
	// hidden lists stored paths below root that this discovery could not see.
	hidden map[string]bool
}

func (s *Service) newClaudeRound(inventory Inventory) *claudeRound {
	r := &claudeRound{root: filepath.Join(s.Home, claudeProjects), entries: map[string]InventoryEntry{},
		names: map[string]InventoryEntry{}, hidden: map[string]bool{}}
	for _, entry := range inventory.Entries {
		if entry.Client != string(sourceid.Claude) || entry.format != "" {
			continue // A file of model calls is not a transcript.
		}
		r.entries[entry.Path] = entry
		name := filepath.Base(entry.Path)
		if _, shared := r.names[name]; shared {
			entry = InventoryEntry{}
		}
		r.names[name] = entry
	}
	for _, path := range inventory.hidden {
		if ingest.SourceClient(s.Home, path) != string(sourceid.Claude) {
			continue
		}
		// A directory in the place of a transcript is not the transcript.
		if info, err := s.stat(path); err != nil || !info.IsDir() {
			r.hidden[path] = true
		}
	}
	return r
}

var claudeProjects = filepath.Join(".claude", "projects")

// locate finds the transcript that was stored under path. It reports neither
// an entry nor hidden when this discovery has no such transcript.
func (r *claudeRound) locate(path string) (entry InventoryEntry, found, hidden bool) {
	if r == nil {
		return entry, false, false
	}
	if entry, found = r.entries[path]; found || r.hidden[path] {
		return entry, found, !found
	}
	separator := string(filepath.Separator)
	if _, relative, ok := strings.Cut(path, separator+claudeProjects+separator); ok {
		if entry, found = r.entries[filepath.Join(r.root, relative)]; found {
			return entry, true, false
		}
	}
	entry = r.names[filepath.Base(path)]
	return entry, entry.Path != "", false
}

// claudeTranscriptRequests is what one read of a whole transcript showed about
// the requests of its messages.
type claudeTranscriptRequests struct {
	path   string
	events []Event
	// committed reports that the read contains the prefix which the checkpoint
	// recorded, so events before cursor are all the events it committed.
	committed, malformed  bool
	identity, hash        string
	cursor, committedSize int64
}

// heldClaudeEvent is a new message that may repeat one of the old events. Only
// the transcript once stored at unread can tell.
type heldClaudeEvent struct {
	old    []string
	unread string
}

// claudeUnread prefixes the path of that transcript in the evidence of a held
// message.
const claudeUnread = "claude-unread:"

// errClaudeUncounted reports a transcript with a message before its checkpoint
// that the ledger does not have.
var errClaudeUncounted = fmt.Errorf("a message before the checkpoint was never counted: %w", ingest.ErrSourceChanged)

// uncheckedClaudeSources returns the stored paths of counted events of which
// no request is known, in the sessions where p has a new message with a
// request. A detached event has no transcript left to read.
func uncheckedClaudeSources(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, p *preparedSource) ([]string, error) {
	numbered := p.numberedClaudeEvents()
	if len(numbered) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(numbered)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT e.source_path FROM (
	    SELECT DISTINCT j.value->>0 AS session_id FROM json_each(?1) j
	    WHERE NOT EXISTS(SELECT 1 FROM usage_events k WHERE k.event_key=j.value->>1)) s
	  CROSS JOIN usage_events e ON e.client='claude' AND e.session_id=s.session_id
	  WHERE e.source_path NOT GLOB 'detached:*'
	    AND NOT EXISTS(SELECT 1 FROM usage_claude_request_sources l WHERE l.path=e.source_path)
	    AND e.event_key NOT IN (SELECT r.event_key FROM usage_claude_requests r
	      WHERE r.session_id IN (SELECT j.value->>0 FROM json_each(?1) j))
	  ORDER BY 1`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		// A capture from the start already shows its own messages.
		if path != p.entry.Path || !p.claudeFromStart {
			paths = append(paths, path)
		}
	}
	return paths, rows.Err()
}

// numberedClaudeEvents returns the session and key of p's messages that have
// a request.
func (p *preparedSource) numberedClaudeEvents() (numbered [][2]string) {
	for _, e := range p.claudeCaptured {
		if e.RequestID != "" {
			numbered = append(numbered, [2]string{e.SessionID, e.Key})
		}
	}
	return numbered
}

// checkClaudeRequests reads the unchecked transcripts on which p's new
// messages depend, as far as this round discovered them. The caller holds no
// write transaction. A transcript that is gone proves nothing, and its events
// do not hold p back. One that exists but cannot be read is noted, so that p
// is published without the messages only that transcript could tell apart. Its
// failure is passed to unread. So is that of one whose content is not what was
// counted from it, and p's transaction asks for its replay.
func (s *Service) checkClaudeRequests(ctx context.Context, p *preparedSource, paths []string, unread func(InventoryEntry, error)) error {
	p.claudeChecked, p.claudeUnread, p.claudeReplay = nil, nil, nil
	seen := make(map[string]error)
	for _, path := range paths {
		entry, found, hidden := p.entry.claude.locate(path)
		if hidden {
			p.claudeUnread = append(p.claudeUnread, path) // Its directory is reported.
			continue
		}
		if !found {
			continue
		}
		failure, done := seen[entry.Path]
		if !done {
			// A transcript that moved may have been read at its new path.
			proven, err := claudeSourceProven(ctx, s.Store.DB, entry.Path)
			if err != nil {
				return err
			}
			if !proven {
				var read claudeTranscriptRequests
				if read, failure, err = s.readClaudeRequests(ctx, entry); err != nil {
					return err
				}
				if failure == nil {
					p.claudeChecked = append(p.claudeChecked, read)
				} else {
					unread(entry, failure)
					if errors.Is(failure, errClaudeUncounted) {
						p.claudeReplay = append(p.claudeReplay, entry.sourceKey())
					}
				}
			}
			seen[entry.Path] = failure
		}
		if failure != nil {
			p.claudeUnread = append(p.claudeUnread, path)
		}
	}
	return nil
}

// readClaudeRequests reads one discovered transcript up to its discovered
// size. failure reports a transcript that cannot be read now.
func (s *Service) readClaudeRequests(ctx context.Context, entry InventoryEntry) (read claudeTranscriptRequests, failure, err error) {
	read.path = entry.Path
	checkpoint, err := loadUsageCheckpoint(ctx, s.Store.DB, entry.Path)
	if err != nil {
		return read, nil, err
	}
	data, grown, failure := s.readClaudeTranscript(entry)
	if failure != nil {
		return read, failure, nil
	}
	anchored := false
	if checkpoint.found && checkpoint.cursor > 0 && entry.Identity == checkpoint.identity {
		anchor, _, _ := ingest.UnpackPrefix(checkpoint.hash)
		anchored = int64(len(data)) >= checkpoint.cursor && hash(data[max(0, checkpoint.cursor-4096):checkpoint.cursor]) == anchor
		if grown && !anchored {
			// It did not only grow. The next discovery sees what it is now.
			return read, ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged), nil
		}
	}
	state := parseState{codexCumulative: map[string]map[string]int64{}}
	recognition := ingest.NewRecognition(entry.Client, ingest.DomainUsage)
	offset := 0
	for offset < len(data) {
		if err := ctx.Err(); err != nil {
			return read, nil, err
		}
		length := bytes.IndexByte(data[offset:], '\n')
		if length < 0 {
			break
		}
		var value map[string]any
		if json.Unmarshal(data[offset:offset+length], &value) == nil {
			recognition.Observe(value)
			if e, ok := parse(entry.Client, value, &state, entry.Path, int64(offset)); ok && e.Key != "" {
				read.events = append(read.events, e)
			}
		} else {
			read.malformed = true
		}
		offset += length + 1
	}
	if anchored {
		// The anchor covers the end of the prefix only, and no Claude checkpoint
		// has a digest of all of it. An earlier line may have been replaced.
		uncounted, err := uncountedClaudeEvents(ctx, s.Store.DB, read.before(checkpoint.cursor))
		if err != nil {
			return read, nil, err
		}
		if uncounted {
			return read, ingest.SourceFailure(entry.source(), errClaudeUncounted), nil
		}
	}
	read.identity, read.hash, read.cursor, read.committedSize = checkpoint.identity, checkpoint.hash, checkpoint.cursor, checkpoint.size
	// A checkpoint written before formats were recorded names none. The whole
	// content is here to recognize it.
	format, unknown := recognition.Finish(entry.source(), false, data[offset:])
	read.committed = anchored && unknown == nil && format == ingest.FormatClaudeProjectJSONL && (checkpoint.formatID == "" || checkpoint.formatID == format)
	return read, nil, nil
}

// uncountedClaudeEvents reports whether the ledger lacks one of events: it is
// not counted, repeats no counted request, and waits for no decision.
func uncountedClaudeEvents(ctx context.Context, q usageQueryer, events []Event) (uncounted bool, err error) {
	keys := make([]string, 0, len(events))
	for _, event := range events {
		keys = append(keys, event.Key)
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return false, err
	}
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?) j
	  WHERE NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=j.value)
	    AND NOT EXISTS(SELECT 1 FROM usage_correction_evidence a WHERE a.client='claude' AND a.kind='alias' AND a.evidence_key=j.value)
	    AND NOT EXISTS(SELECT 1 FROM usage_correction_evidence w WHERE w.client='claude' AND w.kind='pending' AND w.candidate_key=j.value))`,
		string(raw)).Scan(&uncounted)
	return uncounted, err
}

// readClaudeTranscript reads entry up to its discovered size. grown reports
// that the file is longer by now.
func (s *Service) readClaudeTranscript(entry InventoryEntry) (data []byte, grown bool, err error) {
	if entry.readError != nil {
		return nil, false, ingest.SourceFailure(entry.source(), entry.readError)
	}
	// The path may lead to another file since the discovery.
	info, err := s.stat(entry.Path)
	if err != nil {
		return nil, false, ingest.SourceFailure(entry.source(), err)
	} else if !info.Mode().IsRegular() || ingest.FileIdentity(info) != entry.Identity {
		return nil, false, ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
	}
	file, err := s.open(entry.Path)
	if err != nil {
		return nil, false, ingest.SourceFailure(entry.source(), err)
	}
	defer file.Close()
	data = make([]byte, entry.Size)
	if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, 0, entry.Size), "usage", entry.Path, "discovery", "claude_requests"), data); err == nil {
		if err = s.validateSnapshot(entry.Path, file, entry, 0, nil, 0, nil); err == nil {
			info, err = s.stat(entry.Path)
			grown = err == nil && info.Size() > entry.Size
		}
	}
	if errors.Is(err, errUsageSourceChanged) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = ingest.ErrSourceChanged
	}
	return data, grown, ingest.SourceFailure(entry.source(), err)
}

// settleClaudeRequests gives counted events the requests that p's capture and
// the transcripts read for it show, before anything new is decided. The order
// of records in a transcript therefore does not matter. It then finds the new
// messages that only an unreadable transcript could tell from a counted event.
func (p *preparedSource) settleClaudeRequests(ctx context.Context, tx *sql.Tx) error {
	for _, key := range p.claudeReplay {
		if err := ingest.MarkReplay(ctx, tx, key, ingest.DomainUsage, ingest.ReasonMutation); err != nil {
			return err
		}
	}
	var known [][4]any
	add := func(events []Event) {
		for _, e := range events {
			if e.RequestID != "" {
				known = append(known, [4]any(claudeRequestValues(e)))
			}
		}
	}
	add(p.claudeCaptured)
	for _, read := range p.claudeChecked {
		add(read.events)
	}
	if len(known) != 0 {
		raw, err := json.Marshal(known)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_claude_requests(session_id,request_digest,owner,event_key)
		  SELECT j.value->>0,j.value->>1,j.value->>2,j.value->>3 FROM json_each(?) j
		  CROSS JOIN usage_events e ON e.event_key=j.value->>3 AND e.client='claude' WHERE true
		  ON CONFLICT(session_id,request_digest) DO NOTHING`, string(raw)); err != nil {
			return err
		}
	}
	for _, read := range p.claudeChecked {
		// p's own source is recorded with its new checkpoint.
		if read.path == p.entry.Path || !read.committed || ingest.CoverageOffset(read.identity, read.committedSize, read.cursor) < read.committedSize {
			continue
		}
		current, err := loadUsageCheckpoint(ctx, tx, read.path)
		if err != nil {
			return err
		}
		if current.identity != read.identity || current.hash != read.hash || current.cursor != read.cursor || current.size != read.committedSize {
			continue
		}
		missing, err := claudeEventsNotIn(ctx, tx, read.path, read.events)
		if err != nil {
			return err
		}
		if len(missing) != 0 && read.malformed {
			continue
		}
		// A rewrite before the upgrade left these. Reading its generation in
		// full detaches them, as a replay of the source would.
		for _, fact := range missing {
			family := ingest.DefaultRegistry().UsageFamily(ingest.FactIdentity{Client: sourceid.Claude, EventKey: fact.key}).Name
			if err := detachUsageFact(ctx, tx, sourceid.Claude, fact.key, read.path, fact.session, family, fact.offset, 0); err != nil {
				return err
			}
		}
		if err := listClaudeSource(ctx, tx, read.path); err != nil {
			return err
		}
	}
	return p.holdClaudeRepeats(ctx, tx)
}

// holdClaudeRepeats compares p's new messages with the unchecked events of
// the transcripts that could not be read. Cross-format observations need an
// execution identity to rule out overlap, even when measurements differ.
func (p *preparedSource) holdClaudeRepeats(ctx context.Context, tx *sql.Tx) error {
	p.claudeHeld = nil
	if len(p.claudeUnread) == 0 {
		return nil
	}
	numbered, err := json.Marshal(p.numberedClaudeEvents())
	if err != nil {
		return err
	}
	unread, err := json.Marshal(p.claudeUnread)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.session_id,e.source_path,e.event_key,`+claudeVectorColumns+` FROM (
	    SELECT DISTINCT j.value->>0 AS session_id FROM json_each(?1) j) s
	  CROSS JOIN usage_events e ON e.client='claude' AND e.session_id=s.session_id
	  WHERE e.source_path IN (SELECT value FROM json_each(?2))
	    AND NOT EXISTS(SELECT 1 FROM usage_claude_requests r WHERE r.session_id=e.session_id AND r.event_key=e.event_key)
	  ORDER BY e.source_path,e.event_key`, string(numbered), string(unread))
	if err != nil {
		return err
	}
	defer rows.Close()
	old := make(map[store.UsageEvidenceVector]heldClaudeEvent)
	sessions := make(map[string]heldClaudeEvent)
	add := func(held heldClaudeEvent, path, key string) heldClaudeEvent {
		if held.unread == "" {
			held.unread = path
		}
		held.old = append(held.old, key)
		return held
	}
	for rows.Next() {
		var session, path, key string
		var vector store.UsageEvidenceVector
		if err := rows.Scan(append([]any{&session, &path, &key}, claudeVectorTargets(&vector)...)...); err != nil {
			return err
		}
		vector.Session = session
		vector.EventAt, _, _ = strings.Cut(vector.EventAt, "T")
		old[vector] = add(old[vector], path, key)
		sessions[session] = add(sessions[session], path, key)
	}
	if err := rows.Err(); err != nil || len(old) == 0 {
		return err
	}
	for _, e := range p.claudeCaptured {
		if e.RequestID == "" {
			continue
		}
		vector, err := claudeRequestVector(e)
		if err != nil {
			return err
		}
		held, repeats := old[vector]
		if isClaudeCall(e.Key) {
			held, repeats = sessions[e.SessionID]
		}
		if !repeats {
			continue
		}
		var counted bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE event_key=?)`, e.Key).Scan(&counted); err != nil {
			return err
		}
		if !counted {
			if p.claudeHeld == nil {
				p.claudeHeld = make(map[string]heldClaudeEvent)
			}
			p.claudeHeld[e.Key] = held
		}
	}
	return nil
}

// mayRepeatClaudeRequest reports whether p must be published in one
// transaction, because a message in it may repeat a request.
func (p *preparedSource) mayRepeatClaudeRequest(ctx context.Context, tx *sql.Tx) (bool, error) {
	if len(p.claudeCaptured) == 0 {
		return false, nil
	}
	if err := p.settleClaudeRequests(ctx, tx); err != nil || len(p.claudeHeld) != 0 {
		return true, err
	}
	return claudeRequestsOverlap(ctx, tx, p.claudeCaptured)
}

// markDueClaudeReplays marks the sources whose held messages can be decided
// now: the transcript they wait for can be read again or is gone, or the old
// events were checked by other means. A transcript that could not be read
// before is read again, whether or not a message waits for it, and is
// reported by every scan until that succeeds or no event depends on it.
func (s *Service) markDueClaudeReplays(ctx context.Context, inventory *Inventory, round *claudeRound) error {
	due, tried := make(map[string]bool), make(map[string]error)
	try := func(entry InventoryEntry) error {
		if _, done := tried[entry.Path]; !done {
			_, _, tried[entry.Path] = s.readClaudeTranscript(entry)
		}
		return tried[entry.Path]
	}
	failed, err := s.failedClaudeSources(ctx, inventory, round)
	if err != nil {
		return err
	}
	for path, needed := range failed {
		if needed {
			_ = try(round.entries[path])
		}
	}
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT p.source_path,substr(p.source_evidence,?1),
	    NOT EXISTS(SELECT 1 FROM json_each(p.old_keys) k JOIN usage_events e ON e.event_key=k.value
	      WHERE NOT EXISTS(SELECT 1 FROM usage_claude_requests r WHERE r.session_id=e.session_id AND r.event_key=e.event_key)
	        AND NOT EXISTS(SELECT 1 FROM usage_claude_request_sources l WHERE l.path=e.source_path))
	  FROM usage_correction_evidence p WHERE p.client='claude' AND p.kind='pending' AND p.source_evidence GLOB ?2`,
		len(claudeUnread)+1, claudeUnread+"*")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, unread string
		var checked bool
		if err := rows.Scan(&path, &unread, &checked); err != nil {
			return err
		}
		if due[path] {
			continue
		}
		if !checked {
			entry, found, hidden := round.locate(unread)
			checked = !hidden && (!found || try(entry) == nil)
		}
		due[path] = checked
	}
	if err := rows.Err(); err != nil {
		return err
	}
	calls, err := dueClaudeCalls(ctx, s.Store.DB)
	if err != nil {
		return err
	}
	for path, ready := range calls {
		due[path] = due[path] || ready
	}
	for i := range inventory.Entries {
		entry := &inventory.Entries[i]
		_, entry.claudeSettled = failed[entry.Path]
		if failure := tried[entry.Path]; failure != nil {
			entry.readError = failure
		} else if entry.claudeDue = due[entry.Path]; !entry.claudeDue {
			continue
		}
		if !slices.Contains(inventory.Added, entry.Path) && !slices.Contains(inventory.Appended, entry.Path) && !slices.Contains(inventory.Mutated, entry.Path) {
			inventory.Mutated = append(inventory.Mutated, entry.Path)
		}
	}
	return nil
}

// failedClaudeSources returns the discovered transcripts for which an earlier
// scan recorded a read failure of the same generation. The value tells whether
// the source still holds an unchecked event, which only a read can settle, and
// awaits no replay, which reads it anyway.
func (s *Service) failedClaudeSources(ctx context.Context, inventory *Inventory, round *claudeRound) (map[string]bool, error) {
	failures := s.Failures
	if failures == nil {
		var err error
		if failures, err = s.Store.LoadSourceFailures(ctx, ingest.ConsumerUsage); err != nil {
			return nil, err
		}
	}
	failed := make(map[string]bool)
	for path, failure := range failures.Snapshot(inventory.sources()) {
		if _, claude := round.entries[path]; !claude || !failure.Retry {
			continue
		}
		var needed bool
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events e WHERE e.source_path=?1 AND e.client='claude'
		    AND NOT EXISTS(SELECT 1 FROM usage_claude_requests r WHERE r.session_id=e.session_id AND r.event_key=e.event_key))
		  AND NOT EXISTS(SELECT 1 FROM usage_claude_request_sources WHERE path=?1)
		  AND NOT EXISTS(SELECT 1 FROM usage_replay_pending WHERE client='claude' AND domain='usage' AND target_kind='source' AND target_key=?1)`, path).Scan(&needed); err != nil {
			return nil, err
		}
		failed[path] = needed
	}
	return failed, nil
}

func (r claudeTranscriptRequests) before(cursor int64) []Event {
	for i, e := range r.events {
		if e.SourceOffset >= cursor {
			return r.events[:i]
		}
	}
	return r.events
}

func claudeSourceProven(ctx context.Context, tx usageQueryer, path string) (proven bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_claude_request_sources WHERE path=?)`, path).Scan(&proven)
	return proven, err
}

func listClaudeSource(ctx context.Context, tx *sql.Tx, path string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO usage_claude_request_sources(path) VALUES(?) ON CONFLICT(path) DO NOTHING`, path)
	return err
}

// claudeEventsNotIn returns the events stored for path that are not among
// events. They belong to an older generation, which was not checked.
func claudeEventsNotIn(ctx context.Context, tx *sql.Tx, path string, events []Event) ([]replayUsageFact, error) {
	seen := make(map[string]bool, len(events))
	for _, event := range events {
		seen[event.Key] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT event_key,session_id,source_offset FROM usage_events WHERE source_path=? AND client='claude'`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var missing []replayUsageFact
	for rows.Next() {
		var fact replayUsageFact
		if err := rows.Scan(&fact.key, &fact.session, &fact.offset); err != nil {
			return nil, err
		}
		if !seen[fact.key] {
			missing = append(missing, fact)
		}
	}
	return missing, rows.Err()
}

// claudeWholeSource returns the events of p's whole transcript. It reports
// false when only a new part was read. The committed prefix and the part that
// continues it are the whole transcript too.
func (p *preparedSource) claudeWholeSource() ([]Event, bool) {
	if p.claudeFromStart {
		return p.claudeCaptured, true
	}
	if !p.sourceMutated {
		for _, read := range p.claudeChecked {
			if read.path == p.entry.Path && read.committed {
				return append(slices.Clone(read.before(p.checkpoint.cursor)), p.claudeCaptured...), true
			}
		}
	}
	return nil, false
}

// recordClaudeSource keeps the listing of p's transcript in step with the
// checkpoint that is written with it. A transcript is listed once it was read
// from its start to its end. An append and a reread of the same generation
// keep an earlier listing, because a torn end lies behind the checkpoint. A
// rewritten transcript loses it unless the new generation was read in full.
// While the source still holds an event the read did not contain, that event
// was not checked and the source stays unlisted.
func (p *preparedSource) recordClaudeSource(ctx context.Context, tx *sql.Tx) error {
	path := p.entry.Path
	events, whole := p.claudeWholeSource()
	if whole {
		complete := ingest.CoverageOffset(p.entry.Identity, p.entry.Size, p.cursor) >= p.entry.Size
		if !complete && !p.sourceMutated {
			var err error
			if complete, err = claudeSourceProven(ctx, tx, path); err != nil {
				return err
			}
		}
		if complete {
			missing, err := claudeEventsNotIn(ctx, tx, path, events)
			if err != nil {
				return err
			}
			if len(missing) == 0 {
				return listClaudeSource(ctx, tx, path)
			}
		}
	} else if !p.sourceMutated {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM usage_claude_request_sources WHERE path=?`, path)
	return err
}

// claudeRequestState is what the store knows about the request of one event.
type claudeRequestState string

const (
	// claudeRequestKnown is an event whose request is in the index.
	claudeRequestKnown claudeRequestState = "known"
	// claudeRequestAbsent is an event whose record was read and has no request.
	claudeRequestAbsent claudeRequestState = "absent"
	// claudeRequestUnchecked is an event of which neither is proven.
	claudeRequestUnchecked claudeRequestState = "unchecked"
)

type claudeRequestEvidence struct {
	EventKey string
	Request  claudeRequestState
	// Pending reports an unresolved candidate that names this event.
	Pending bool
}

// claudeSessionEvidence returns the evidence of every event a session counts,
// including the events of missing and detached sources. An active event takes
// it from its source, a detached one from its own correction evidence, so
// generations that left the same path are told apart.
func claudeSessionEvidence(ctx context.Context, tx *sql.Tx, session string) ([]claudeRequestEvidence, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,CASE
	    WHEN EXISTS(SELECT 1 FROM usage_claude_requests r WHERE r.session_id=e.session_id AND r.event_key=e.event_key) THEN 'known'
	    WHEN e.source_path GLOB 'detached:*' THEN CASE WHEN EXISTS(SELECT 1 FROM usage_correction_evidence d
	      WHERE d.client='claude' AND d.kind='detached' AND d.evidence_key=e.event_key AND d.proof_revision>0) THEN 'absent' ELSE 'unchecked' END
	    WHEN EXISTS(SELECT 1 FROM usage_claude_request_sources s WHERE s.path=e.source_path) THEN 'absent'
	    ELSE 'unchecked' END,
	  EXISTS(SELECT 1 FROM usage_correction_evidence p, json_each(p.old_keys) k
	    WHERE p.client='claude' AND p.kind='pending' AND p.thread_id=e.session_id AND k.value=e.event_key)
	  FROM usage_events e WHERE e.client='claude' AND e.session_id=? ORDER BY e.event_key`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var evidence []claudeRequestEvidence
	for rows.Next() {
		var item claudeRequestEvidence
		if err := rows.Scan(&item.EventKey, &item.Request, &item.Pending); err != nil {
			return nil, err
		}
		evidence = append(evidence, item)
	}
	return evidence, rows.Err()
}
