package scanruntime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	openCodeBatchMembers = 64

	openCodeCaptureAttempts = 3
	openCodeCaptureDelay    = 100 * time.Millisecond

	openCodeWriterTimeout = 5 * time.Second
)

// errOpenCodeWriterBusy ends a round because another program was writing to the
// core database. A round holds a source view, so it never waits for that.
var errOpenCodeWriterBusy = errors.New("core database is being written")

// openCodeFact is one attributed native message. Undated facts have a zero
// Message.At: they count in reconciliation, never in a dated total.
type openCodeFact struct {
	Key      string
	Revision openCodeRevision
	Message  ingest.OpenCodeMessage
}

// openCodeRevision is one version of a counted message.
type openCodeRevision struct {
	// At is when OpenCode wrote this version, in milliseconds, or zero if the
	// row does not tell. It orders versions and never dates usage.
	At int64
	// Digest identifies everything counted from the message.
	Digest string
}

func (r openCodeRevision) String() string { return strconv.FormatInt(r.At, 10) + ":" + r.Digest }

func parseOpenCodeRevision(stored string) (openCodeRevision, error) {
	at, digest, found := strings.Cut(stored, ":")
	millis, err := strconv.ParseInt(at, 10, 64)
	if !found || err != nil || digest == "" {
		return openCodeRevision{}, fmt.Errorf("invalid OpenCode revision %q", stored)
	}
	return openCodeRevision{At: millis, Digest: digest}, nil
}

// openCodeNewer reports whether a version replaces what is counted. Without
// both times nothing proves it, and equal times do not order two versions: a
// restored backup must not undo a correction or a move.
func openCodeNewer(at, counted int64) bool { return counted > 0 && at > counted }

// openCodeOwner is the project that the counted usage of a session belongs to.
// A session has one, whatever project its database shows now.
type openCodeOwner struct {
	ProjectID, ProjectLabel string
	// At is the session's own update time that decided it.
	At int64
}

// openCodeMemberWrite is one session's change, committed with its coverage.
type openCodeMemberWrite struct {
	Mark           ingest.LogicalMark
	FormatID       string
	FormatRevision int
	// Cursor is opaque to the ledger and at most 64 KiB.
	Cursor string
	// Records holds the session, its project and its cumulative columns.
	// Records.Messages also has rows that must not be counted.
	Records ingest.OpenCodeSessionRecords
	// Facts are the new and corrected facts only. A corrected fact replaces the
	// contribution of its key, also when another session held it. A fact that
	// is not listed keeps what it counted.
	Facts []openCodeFact
	// Confirmed are counted facts whose same value was seen in a later version.
	// Only their revision's time moves. That is neither usage nor a correction.
	Confirmed []openCodeFact
	// Owner replaces the owner of everything the session counted, before and
	// with this write. Nil keeps it.
	Owner *openCodeOwner
}

type openCodeCommittedMember struct {
	Cursor string
	Absent bool
}

// openCodeLedger is the usage domain's write entry for database sources. The
// usage writers own its tables, so this file only decides what to write.
type openCodeLedger interface {
	// Members returns every committed source of a lineage by stored key,
	// including the ones marked absent.
	Members(ctx context.Context, lineage string) (map[string]openCodeCommittedMember, error)
	// FactRevision returns the revision a record key counts, empty for a key
	// never counted.
	FactRevision(ctx context.Context, tx *sql.Tx, key string) (string, error)
	// SessionOwner returns the owner of a session's counted usage. The zero
	// value means that none was recorded.
	SessionOwner(ctx context.Context, tx *sql.Tx, key string) (openCodeOwner, error)
	// WriteMember stores the change and makes an absent source visible.
	WriteMember(ctx context.Context, tx *sql.Tx, write openCodeMemberWrite) error
	// MarkAbsent only changes visibility. It keeps facts and cursors.
	MarkAbsent(ctx context.Context, tx *sql.Tx, keys []string) error
}

// openCodeResult counts the work of one round.
type openCodeResult struct {
	// Failure is set when the round could not observe the container.
	Failure store.ContainerFailureKind
	Reason  error
	// Pending asks for another round: the database moved past this capture, or
	// the capture was given up. Batches committed before that stay.
	Pending bool

	Members, Unchanged, Written int
	New, Corrected              int
	// Kept counts values that differ from the counted ones without being
	// provably newer, as in a restored backup. The counted ones stay.
	Kept int
	// KeptOwner counts sessions shown in another project than the one that
	// owns their counted usage, again without newer evidence.
	KeptOwner int
	Absent    int
}

// openCodeScanner captures the OpenCode database of one home. It serves one
// round at a time, under the scan lock of its state root.
type openCodeScanner struct {
	core *store.Store
	// writer is a second handle on the core database that fails at once while
	// another program writes. Everything written with the source view open goes
	// through it: waiting would spend the view's time and pin OpenCode's WAL.
	writer   *store.Store
	ledger   openCodeLedger
	home     string
	root     string
	registry *ingest.Registry
	// replay compares every member again, whatever its cursor proves.
	replay bool
}

// newOpenCodeScanner serves the core store of a state root.
func newOpenCodeScanner(core *store.Store, ledger openCodeLedger, root, home string) (*openCodeScanner, error) {
	registry, err := ingest.RegisterOpenCodeFormat(ingest.DefaultRegistry())
	if err != nil {
		return nil, err
	}
	return &openCodeScanner{core: core, ledger: ledger, root: root, home: home, registry: registry}, nil
}

func (s *openCodeScanner) Close() {
	if s.writer != nil {
		_ = s.writer.Close()
		s.writer = nil
	}
}

// openWriter opens the handle that never waits, before any source view.
func (s *openCodeScanner) openWriter(ctx context.Context) error {
	for attempt := 1; s.writer == nil; attempt++ {
		bounded, cancel := context.WithTimeout(ctx, openCodeWriterTimeout)
		writer, err := store.OpenExistingCurrent(bounded, s.root)
		cancel()
		if err == nil {
			s.writer = writer
			break
		}
		if !errors.Is(err, store.ErrStateBusy) || attempt == openCodeCaptureAttempts {
			return err
		}
		if err := openCodePause(ctx); err != nil {
			return err
		}
	}
	return nil
}

func openCodePause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(openCodeCaptureDelay):
		return nil
	}
}

// openCodeRound is one capture between inventory acceptance and commit.
type openCodeRound struct {
	scanner *openCodeScanner
	slot    ingest.Container
	version uint64
	// failure and reason describe a container that could not be observed. A
	// round with neither a failure nor a snapshot found no source at all.
	failure store.ContainerFailureKind
	reason  error

	snapshot  ingest.LogicalSnapshot
	container store.InventoryContainer
	marks     []ingest.LogicalMark
	committed map[string]openCodeCommittedMember
	absent    []string
}

// prepare captures and enumerates the database before the round's inventory is
// accepted. A container that cannot be observed is a round with a failure;
// an error means that nothing about the source was decided.
//
// The round keeps the source view open, and the adapter ends every view after
// 15 seconds. Call prepare last before accept, and commit first after it, ahead
// of the files of the round. Whatever may wait for a lock, such as accepting
// the session domain's inventory, comes before prepare or after commit.
func (s *openCodeScanner) prepare(ctx context.Context) (*openCodeRound, error) {
	adapter, slot, found, discoverErr := ingest.DiscoverOpenCode(s.home, s.registry)
	registration, err := s.core.ReadContainerRegistration(ctx, slot)
	if err != nil {
		return nil, err
	}
	round := &openCodeRound{scanner: s, slot: slot, version: registration.Version}
	switch {
	case discoverErr != nil:
		return round.fail(ctx, discoverErr)
	case !found && registration.Version == 0:
		return round, nil
	case !found:
		return round.fail(ctx, ingest.ErrOpenCodeMissing)
	}
	// A registration that contradicts its lineage history is damaged. It is
	// never read as a database that was not counted before.
	if registered := slices.ContainsFunc(registration.History, func(item store.ContainerLineage) bool {
		return item.Lineage == registration.Lineage
	}); registered != (registration.Lineage != "") || !registered && len(registration.History) > 0 {
		return round.fail(ctx, ingest.ErrOpenCodeRegistration)
	}
	if err := s.openWriter(ctx); err != nil {
		return nil, err
	}
	committed := ingest.CommittedRegistration{Version: registration.Version, Lineage: registration.Lineage}
	round.snapshot, round.container.Capture, err = s.capture(ctx, adapter, slot, committed)
	if err != nil {
		return round.fail(ctx, err)
	}
	if lineage := round.container.Capture.Lineage; lineage != "" {
		if round.committed, err = s.ledger.Members(ctx, lineage); err != nil {
			round.Close()
			return nil, err
		}
	}
	if err := round.load(ctx); err != nil {
		round.Close()
		return round.fail(ctx, err)
	}
	return round, nil
}

// capture retries a source that moved while it was opened, as when OpenCode
// starts or exits.
func (s *openCodeScanner) capture(ctx context.Context, adapter *ingest.OpenCodeAdapter, slot ingest.Container, committed ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	for attempt := 1; ; attempt++ {
		snapshot, capture, err := adapter.Capture(ctx, slot, committed)
		if err == nil {
			return snapshot, capture, nil
		}
		transient := errors.Is(err, ingest.ErrSourceChanged) || errors.Is(err, ingest.ErrOpenCodeUnavailable)
		if !transient || attempt == openCodeCaptureAttempts {
			return nil, ingest.ContainerCapture{}, err
		}
		if err := openCodePause(ctx); err != nil {
			return nil, ingest.ContainerCapture{}, err
		}
	}
}

// fail classifies why the container could not be observed. Cancellation is no
// evidence about the source.
func (r *openCodeRound) fail(ctx context.Context, err error) (*openCodeRound, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r.reason = err
	r.failure = store.ContainerUnreadable
	if errors.Is(err, ingest.ErrOpenCodeMissing) {
		r.failure = store.ContainerMissing
	}
	return r, nil
}

// load enumerates the captured sessions and finds the committed ones that are
// gone.
func (r *openCodeRound) load(ctx context.Context) error {
	live := map[string]bool{}
	var err error
	r.container.Manifest, err = r.snapshot.Enumerate(ctx, ingest.DomainUsage, func(mark ingest.LogicalMark) error {
		r.marks = append(r.marks, mark)
		live[mark.Key.Stored] = true
		return nil
	})
	if err != nil {
		return err
	}
	for key, member := range r.committed {
		if !live[key] && !member.Absent {
			r.absent = append(r.absent, key)
		}
	}
	slices.Sort(r.absent)
	return nil
}

func (r *openCodeRound) read(ctx context.Context, mark ingest.LogicalMark) (ingest.Prepared, ingest.OpenCodeSessionRecords, error) {
	prepared, err := r.snapshot.Read(ctx, mark, ingest.Cursor{})
	if err != nil {
		return ingest.Prepared{}, ingest.OpenCodeSessionRecords{}, err
	}
	records, err := ingest.DecodeOpenCodeRecords(ctx, r.container.Capture, prepared, func(ctx context.Context, key sourceid.Key) (ingest.Prepared, bool, error) {
		// Marks are enumerated in stored key order.
		i, found := slices.BinarySearchFunc(r.marks, key.Stored, func(mark ingest.LogicalMark, stored string) int {
			return cmp.Compare(mark.Key.Stored, stored)
		})
		if !found {
			return ingest.Prepared{}, false, nil
		}
		parent, err := r.snapshot.Read(ctx, r.marks[i], ingest.Cursor{})
		return parent, err == nil, err
	})
	return prepared, records, err
}

// inventory is this source's part of the usage inventory. The session domain
// gets none: OpenCode has no members, containers or cursors there.
func (r *openCodeRound) inventory() ([]store.InventorySource, []store.InventoryContainer) {
	if r.snapshot == nil {
		return nil, nil
	}
	sources := make([]store.InventorySource, 0, len(r.marks))
	for _, mark := range r.marks {
		sources = append(sources, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken,
			Client: mark.Key.Client, Container: r.slot.Slot})
	}
	return sources, []store.InventoryContainer{r.container}
}

// core returns the handle to write with: one that waits for other writers only
// when no source view is open.
func (r *openCodeRound) core() *store.Store {
	if r.snapshot != nil {
		return r.scanner.writer
	}
	return r.scanner.core
}

// accept freezes the usage inventory of the round: this source and the files.
// An error ends the round and releases its view; openCodeCaptureLost tells
// whether a new one can continue. Rows staged until then belong to no accepted
// inventory, and the next scan abandons them.
func (r *openCodeRound) accept(ctx context.Context, inventoryID string, epoch int64, files []store.InventorySource, at time.Time) error {
	sources, containers := r.inventory()
	err := openCodeWriteError(r.core().AcceptInventoryWithContainers(ctx, inventoryID, epoch, append(sources, files...), containers, at))
	if err != nil {
		r.Close()
	}
	return err
}

// Close releases the source view of this round.
func (r *openCodeRound) Close() {
	if r.snapshot != nil {
		_ = r.snapshot.Close()
		r.snapshot = nil
	}
}

// commit writes the accepted round: members in batches, the first together
// with the container's admission, then the container's completion. The caller
// finishes the inventory, after an error always as partial: a failure that
// could not be recorded leaves nothing in the inventory that says so. The
// batches committed before stay, and the next round continues from their
// cursors. No source view is open after an error.
func (r *openCodeRound) commit(ctx context.Context, inventoryID string) (openCodeResult, error) {
	result, err := r.write(ctx, inventoryID)
	if err != nil {
		result.Pending = openCodeCaptureLost(ctx, err)
	}
	r.Close()
	return result, err
}

func (r *openCodeRound) write(ctx context.Context, inventoryID string) (openCodeResult, error) {
	result := openCodeResult{Failure: r.failure, Reason: r.reason}
	if r.failure != "" {
		return result, openCodeWriteError(r.core().InvalidateContainer(ctx, inventoryID, store.ContainerFailure{Container: r.slot, RegistrationVersion: r.version, Kind: r.failure}))
	}
	if r.snapshot == nil {
		return result, nil
	}
	for start := 0; start < len(r.marks); start += openCodeBatchMembers {
		if err := r.commitBatch(ctx, inventoryID, start == 0, r.marks[start:min(start+openCodeBatchMembers, len(r.marks))], &result); err != nil {
			return result, err
		}
	}
	if err := r.transaction(ctx, func(tx *sql.Tx) error {
		if len(r.absent) > 0 {
			if err := r.scanner.ledger.MarkAbsent(ctx, tx, r.absent); err != nil {
				return err
			}
		}
		// Last: it records the revision this transaction becomes visible in.
		return r.scanner.core.CompleteContainer(ctx, tx, inventoryID, r.container, r.snapshot)
	}); err != nil {
		return result, err
	}
	result.Members, result.Absent = len(r.marks), len(r.absent)
	pending, err := ingest.OpenCodePending(ctx, r.snapshot)
	// The round is committed. Without an answer, look again.
	result.Pending = pending || err != nil
	return result, nil
}

// openCodeCaptureLost reports a view that was replaced, reached its time limit
// or was given up for another writer, so that only a new capture can continue.
func openCodeCaptureLost(ctx context.Context, err error) bool {
	return ctx.Err() == nil && (errors.Is(err, errOpenCodeWriterBusy) || errors.Is(err, ingest.ErrSourceChanged) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

func openCodeWriteError(err error) error {
	var coded interface{ Code() int }
	if errors.As(err, &coded) && coded.Code()&0xff == sqlite3.SQLITE_BUSY {
		return errors.Join(errOpenCodeWriterBusy, err)
	}
	return err
}

// transaction runs with the source view open, so it tries for the writer lock
// once and never waits.
func (r *openCodeRound) transaction(ctx context.Context, run func(*sql.Tx) error) error {
	tx, err := r.scanner.writer.DB.BeginTx(ctx, nil)
	if err != nil {
		return openCodeWriteError(err)
	}
	defer tx.Rollback()
	// Take the writer lock before the first read, which a concurrent commit
	// would otherwise make too old to write from.
	if _, err := tx.ExecContext(ctx, `UPDATE inventory_runs SET state=state WHERE 0`); err != nil {
		return openCodeWriteError(err)
	}
	if err := run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type openCodePlannedMember struct {
	mark      ingest.LogicalMark
	prepared  ingest.Prepared
	records   ingest.OpenCodeSessionRecords
	cursor    openCodeCursor
	facts     []openCodeFact
	owner     openCodeOwner
	unchanged bool
}

func (r *openCodeRound) commitBatch(ctx context.Context, inventoryID string, first bool, marks []ingest.LogicalMark, result *openCodeResult) error {
	planned := make([]openCodePlannedMember, 0, len(marks))
	for _, mark := range marks {
		member, err := r.plan(ctx, mark)
		if err != nil {
			return err
		}
		planned = append(planned, member)
	}
	counted := *result
	if err := r.transaction(ctx, func(tx *sql.Tx) error {
		if first {
			if err := r.scanner.core.AdmitContainer(ctx, tx, inventoryID, r.container, r.snapshot); err != nil {
				return err
			}
		}
		for i := range planned {
			if err := r.commitMember(ctx, tx, inventoryID, &planned[i], &counted); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	*result = counted
	return nil
}

func (r *openCodeRound) plan(ctx context.Context, mark ingest.LogicalMark) (openCodePlannedMember, error) {
	member := openCodePlannedMember{mark: mark}
	previous, found := r.committed[mark.Key.Stored]
	if found {
		// An unreadable cursor proves nothing; compare the member again.
		if json.Unmarshal([]byte(previous.Cursor), &member.cursor) != nil {
			member.cursor = openCodeCursor{}
		}
	}
	var err error
	if member.prepared, member.records, err = r.read(ctx, mark); err != nil {
		return member, err
	}
	member.unchanged = found && !previous.Absent && !r.scanner.replay &&
		member.cursor.FormatRevision == r.container.Capture.FormatRevision && bytes.Equal(member.cursor.Adapter, member.prepared.Next.State)
	if member.unchanged {
		return member, nil
	}
	member.cursor.Adapter, member.cursor.FormatRevision = member.prepared.Next.State, r.container.Capture.FormatRevision
	sessionAt, messageAt := ingest.OpenCodeUpdated(member.prepared)
	member.owner = openCodeOwner{ProjectID: member.records.ProjectID, ProjectLabel: member.records.ProjectLabel, At: sessionAt}
	for _, message := range member.records.Messages {
		if message.State != ingest.OpenCodeAttributed {
			continue
		}
		key, err := ingest.OpenCodeRecordKey(mark.Lineage, message.ID)
		if err != nil {
			return member, err
		}
		member.facts = append(member.facts, openCodeFact{Key: key, Message: message,
			Revision: openCodeRevision{At: messageAt[message.ID], Digest: openCodeFactDigest(member.records.SessionID, message)}})
	}
	return member, nil
}

func (r *openCodeRound) commitMember(ctx context.Context, tx *sql.Tx, inventoryID string, member *openCodePlannedMember, result *openCodeResult) error {
	if member.unchanged {
		result.Unchanged++
	} else {
		write := openCodeMemberWrite{Mark: member.mark, FormatID: r.container.Capture.FormatID, FormatRevision: r.container.Capture.FormatRevision, Records: member.records}
		for _, fact := range member.facts {
			// Read in the transaction that replaces it. The key decides, not
			// the session: a correction may have moved it to another one.
			stored, err := r.scanner.ledger.FactRevision(ctx, tx, fact.Key)
			if err != nil {
				return err
			}
			if stored == "" {
				result.New++
				write.Facts = append(write.Facts, fact)
				continue
			}
			counted, err := parseOpenCodeRevision(stored)
			switch {
			case err != nil:
				return err
			case counted.Digest == fact.Revision.Digest:
				if fact.Revision.At > counted.At {
					write.Confirmed = append(write.Confirmed, fact)
				}
			case openCodeNewer(fact.Revision.At, counted.At):
				result.Corrected++
				write.Facts = append(write.Facts, fact)
			default:
				result.Kept++
			}
		}
		if err := r.own(ctx, tx, member, &write, result); err != nil {
			return err
		}
		cursor, err := json.Marshal(member.cursor)
		if err != nil {
			return err
		}
		write.Cursor = string(cursor)
		if err := r.scanner.ledger.WriteMember(ctx, tx, write); err != nil {
			return err
		}
		result.Written++
	}
	if err := r.snapshot.Revalidate(ctx, member.mark, member.prepared); err != nil {
		return err
	}
	return r.scanner.core.CommitLogicalCoverage(ctx, tx, inventoryID, r.slot.Slot, member.mark, member.prepared.VerifiedToken)
}

// own decides which project the session's counted usage belongs to. A session
// without a proven project says nothing about it.
func (r *openCodeRound) own(ctx context.Context, tx *sql.Tx, member *openCodePlannedMember, write *openCodeMemberWrite, result *openCodeResult) error {
	if member.owner.ProjectID == "" {
		return nil
	}
	owner, err := r.scanner.ledger.SessionOwner(ctx, tx, member.mark.Key.Stored)
	switch {
	case err != nil:
		return err
	case owner == member.owner:
	case owner.ProjectID == "", openCodeNewer(member.owner.At, owner.At),
		// Seeing the same project later still counts: a backup from in between
		// must not move the usage away.
		owner.ProjectID == member.owner.ProjectID && member.owner.At >= owner.At:
		write.Owner = &member.owner
	case owner.ProjectID != member.owner.ProjectID:
		result.KeptOwner++
	}
	return nil
}

// openCodeCursor is the committed position of one session.
type openCodeCursor struct {
	FormatRevision int             `json:"format_revision"`
	Adapter        json.RawMessage `json:"adapter"`
}

// openCodeFactDigest leaves the project out: it belongs to the session.
func openCodeFactDigest(sessionID string, message ingest.OpenCodeMessage) string {
	h := sha256.New()
	at := ""
	if !message.At.IsZero() {
		at = message.At.UTC().Format(time.RFC3339Nano)
	}
	for _, field := range []string{sessionID, message.Kind, message.Model.ProviderID, message.Model.ModelID, at} {
		_ = binary.Write(h, binary.BigEndian, uint32(len(field)))
		h.Write([]byte(field))
	}
	tokens := message.Tokens
	for _, count := range []ingest.OpenCodeCount{tokens.Input, tokens.Output, tokens.Reasoning, tokens.CacheRead, tokens.CacheWrite} {
		_ = binary.Write(h, binary.BigEndian, [2]int64{int64(count.State), count.Value})
	}
	return hex.EncodeToString(h.Sum(nil))
}
