package scanruntime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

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

func openCodeNative(t ingest.OpenCodeTokens) usage.NativeTokens {
	value := func(c ingest.OpenCodeCount) *int64 {
		if c.State != ingest.OpenCodeCountKnown {
			return nil
		}
		return &c.Value
	}
	return usage.NativeTokens{Input: value(t.Input), Output: value(t.Output), Reasoning: value(t.Reasoning), CacheRead: value(t.CacheRead), CacheWrite: value(t.CacheWrite)}
}

func openCodeProject(h ingest.OpenCodeHead) *usage.LogicalHistoryProject {
	if h.Session.ProjectID == "" {
		return nil
	}
	return &usage.LogicalHistoryProject{ID: h.Session.ProjectID, Label: h.Session.ProjectLabel, UpdatedAt: h.Updated}
}

func openCodeEntry(m ingest.LogicalMark, h ingest.OpenCodeHead, e ingest.OpenCodeEntry) (usage.LogicalCurrentRecord, error) {
	msg := e.Message
	key, err := ingest.OpenCodeRecordKey(m.Lineage, msg.ID)
	if err != nil {
		return usage.LogicalCurrentRecord{}, err
	}
	return usage.LogicalCurrentRecord{Key: key, Classification: string(msg.State), At: msg.At, Provider: msg.Model.ProviderID, Model: msg.Model.ModelID,
		Native: openCodeNative(msg.Tokens), Source: usage.LogicalSourceRevision{UpdatedAt: e.Updated, Digest: openCodeFactDigest(h.Session.SessionID, msg)}}, nil
}

func openCodeHistoryPage(c ingest.ContainerCapture, m ingest.LogicalMark, p ingest.OpenCodePage, after string) (usage.LogicalHistoryPage, error) {

	page := usage.LogicalHistoryPage{Mark: m, FormatID: c.FormatID, FormatRevision: c.FormatRevision, Session: p.Session.SessionID, StartedAt: p.Started,
		ResumeDigest: p.Resume, Upper: strconv.FormatInt(p.Upper, 10), Through: strconv.FormatInt(p.Through, 10), Done: p.Done}
	if !p.Updated.IsZero() {
		page.Project = openCodeProject(p.OpenCodeHead)
	}
	if after == "" {
		page.FirstHead = p.Digest
	} else {
		page.After = after
	}
	for _, e := range p.Entries {
		msg := e.Message
		if msg.State != ingest.OpenCodeAttributed {
			continue
		}
		rec, err := openCodeEntry(m, p.OpenCodeHead, e)
		if err != nil {
			return usage.LogicalHistoryPage{}, err
		}
		item := usage.LogicalHistoryRecord{LogicalRecord: usage.LogicalRecord{NativeID: msg.ID, Key: rec.Key, EventID: msg.ID, At: rec.At, Model: rec.Model}, Native: rec.Native, Provider: rec.Provider, Source: rec.Source}
		if t, ok := msg.CombinedTokens(); ok {
			item.Tokens = map[string]int64{"input_tokens": t.Input, "output_tokens": t.Output, "cache_read_tokens": t.CacheRead, "cache_write_tokens": t.CacheWrite}
		} else if !msg.At.IsZero() {
			continue
		}
		page.Records = append(page.Records, item)
	}
	if p.Done {
		page.VerifiedToken = m.CapturedToken
	}
	return page, nil
}

func publishOpenCode(ctx context.Context, ledger *usage.LogicalUsage, round usage.LogicalCurrentRound, m ingest.LogicalMark, resume, stage string, view *ingest.OpenCodeProjection) error {
	if view.Resume != resume {
		return store.ErrCurrentConflict
	}
	projection := usage.LogicalCurrentProjection{Mark: m, Stage: stage, View: stage, Head: view.Digest, ObservedAt: time.Now(), Project: openCodeProject(view.OpenCodeHead), Cumulative: openCodeNative(view.Session.Cumulative)}
	for int64(projection.Records) < view.Count {
		batch := make([]usage.LogicalCurrentRecord, 0, 256)
		for len(batch) < cap(batch) && int64(projection.Records) < view.Count {
			e, err := view.Next()
			if err != nil {
				return err
			}
			record, err := openCodeEntry(m, view.OpenCodeHead, e)
			if err != nil {
				return err
			}
			batch = append(batch, record)
			projection.Records++
		}
		if err := ledger.StageCurrentRecords(ctx, round, m, stage, projection.View, batch); err != nil {
			return err
		}
	}
	_, err := ledger.PublishCurrentProjection(ctx, round, projection)
	return err
}

// openCodeDatabase is retained by the single writer for a (state root, home)
// pair. Only the roster and its scheduling state survive a round. No SQLite
// source connection is held across calls.
type openCodeDatabase struct {
	home, root  string
	core        *store.Store
	registry    *ingest.Registry
	source      *databaseSource
	ledger      *usage.LogicalUsage
	metrics     *ingest.Metrics
	awaitsSweep func(string) bool

	snapshot      *ingest.OpenCodeSegments
	capture       ingest.ContainerCapture
	marks         map[string]ingest.LogicalMark
	sweep, replay string
	fingerprint   string
	staged        bool
	rosterErr     error
	recovering    map[string]usage.LogicalHistoryMember
	changed       bool
	restored      bool
	tail          string
	settled       map[string]bool
	retry         map[string]usage.LogicalCurrentRetry
	stages        map[string]openCodeStage
	viewBudget    time.Duration
	observe       func(openCodeUnit)
}

type openCodeUnit struct {
	Kind, Key          string
	Rows, Bytes, Spool int64
	Duration           time.Duration
}

func newOpenCodeDatabase(home, root string) *databaseSource {
	a := &openCodeDatabase{home: home, root: root}
	a.source = &databaseSource{container: ingest.Container{Client: sourceid.OpenCode, Slot: ingest.OpenCodeDatabaseSlot},
		adapter: a, pages: a, current: a, grown: a.grown, bind: a.bind, recoveredSweep: a.recoveredSweep,
		fingerprint: func() string { return a.fingerprint }}
	return a.source
}

func (a *openCodeDatabase) bind(core *store.Store, registry *ingest.Registry, metrics *ingest.Metrics, awaitsSweep func(string) bool) {
	if core == nil {
		// finalize can stop between freezing history and reading the view.
		// Drain synchronously while this inventory still owns the writer.
		if len(a.stages) != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), openCodeDiscardLimit)
			defer cancel()
			for key, stage := range a.stages {
				if ctx.Err() != nil {
					break
				}
				_ = a.ledger.DiscardCurrentStaging(ctx, a.marks[key], stage.id)
			}
		}
		a.stages, a.retry, a.ledger = nil, nil, nil
	} else {
		a.ledger = usage.NewLogicalUsage(core, registry)
	}
	a.core, a.registry, a.metrics = core, registry, metrics
	a.awaitsSweep = awaitsSweep
}

func (a *openCodeDatabase) measured(kind, key string, start time.Time, rows, bytes, spool int64) {
	if kind == "page" || kind == "view" {
		a.metrics.AccountOpenCode(rows, bytes)
	}
	if a.observe != nil {
		a.observe(openCodeUnit{Kind: kind, Key: key, Rows: rows, Bytes: bytes, Spool: spool, Duration: time.Since(start)})
	}
}

// Replay IDs are supplied by the owner and must remain stable over retries.
func (a *openCodeDatabase) replayFromStart(id string, restored bool) {
	a.clearMemberDelays()
	a.source.schedule.end()
	a.Renew()
	a.replay, a.restored = id, restored
}

func (a *openCodeDatabase) clearMemberDelays() {
	for unit := range a.source.schedule.retries {
		if strings.HasPrefix(unit, currentUnit) || strings.HasPrefix(unit, historyUnit) {
			delete(a.source.schedule.retries, unit)
		}
	}
}

func (a *openCodeDatabase) Renew() {
	if a.snapshot != nil {
		a.restored = false
	}
	a.snapshot = nil
	a.staged = false
	a.changed = false
	a.rosterErr = nil
	a.recovering = nil
	a.sweep = ""
	a.settled = nil
}

func (a *openCodeDatabase) Sweep(c ingest.ContainerCapture) string {
	if a.snapshot == nil || !reflect.DeepEqual(c, a.capture) {
		return ""
	}
	return a.sweep
}

func (a *openCodeDatabase) grown(ctx context.Context, c ingest.ContainerCapture) (bool, error) {
	if a.snapshot == nil || a.Sweep(c) == "" {
		return false, ingest.ErrSourceChanged
	}
	more, err := a.snapshot.Grown(ctx)
	if err == nil && !more && !a.changed {
		// Use the scheduler's delayed growth retry for an inconclusive
		// roster. Real growth still gets its immediate successor.
		err = a.rosterErr
	}
	return more || a.changed, err
}

func openCodeSourceError(err error) error {
	switch {
	case errors.Is(err, ingest.ErrOpenCodeMissing):
		return fs.ErrNotExist
	case errors.Is(err, ingest.ErrOpenCodeRegistration):
		return fmt.Errorf("%w: %w", store.ErrContainerEvidence, err)
	}
	return err
}

func (a *openCodeDatabase) registration(ctx context.Context) (ingest.CommittedRegistration, error) {
	reg, err := a.core.ReadContainerRegistration(ctx, a.source.container)
	if err != nil {
		return ingest.CommittedRegistration{}, err
	}
	if reg.Lineage == "" && len(reg.History) == 0 {
		return reg.CommittedRegistration, nil
	}
	for _, lineage := range reg.History {
		if reg.Lineage != "" && lineage.Lineage == reg.Lineage && lineage.Slot == a.source.container.Slot {
			return reg.CommittedRegistration, nil
		}
	}
	return ingest.CommittedRegistration{}, openCodeSourceError(ingest.ErrOpenCodeRegistration)
}

// List is the scheduler's relist unit. Release its directory handle here;
// the accepting inventory will rebind the frozen marks to fresh tokens.
func (a *openCodeDatabase) List(ctx context.Context) error {
	reg, err := a.registration(ctx)
	if err != nil {
		return err
	}
	a.Renew()
	if err = a.list(ctx, reg, a.source.schedule.closed == "" && !a.source.schedule.restart); err != nil {
		return err
	}
	if err = errors.Join(a.snapshot.Close(), ctx.Err()); err != nil {
		a.Renew()
		return err
	}
	a.staged = true
	return nil
}

func (a *openCodeDatabase) list(ctx context.Context, reg ingest.CommittedRegistration, recoverSweep bool) error {
	start, fingerprint := time.Now(), ingest.OpenCodeFingerprint(a.home)
	adapter, _, ok, err := ingest.DiscoverOpenCode(a.home, a.registry)
	if err != nil {
		return openCodeSourceError(err)
	}
	if !ok {
		return fs.ErrNotExist
	}
	snap, c, err := adapter.Segments(ctx, reg, a.root)
	if err != nil {
		return openCodeSourceError(err)
	}
	marks := make(map[string]ingest.LogicalMark)
	_, err = snap.Enumerate(ctx, ingest.DomainUsage, func(m ingest.LogicalMark) error { marks[m.Key.Stored] = m; return nil })
	if err != nil {
		snap.Close()
		return err
	}
	// The prefix identifies membership and replay, not message contents.
	// The suffix distinguishes two complete observations of identical IDs.
	digest := sha256.Sum256([]byte(c.ProjectionDigest + ":" + strconv.Itoa(c.FormatRevision) + ":" + a.replay))
	prefix := hex.EncodeToString(digest[:]) + ":"
	sweep := prefix + newID()
	if recoverSweep && !a.restored && reg.Lineage != "" {
		progress, err := a.ledger.HistoryProgress(ctx, a.source.container)
		if err != nil {
			snap.Close()
			return err
		}
		if strings.HasPrefix(progress.Sweep, prefix) && bytes.Equal(progress.Object, c.ObjectProof) {
			// History coverage may already be durable when a worker crashes
			// before writing the terminal receipt.
			resume := a.awaitsSweep != nil && a.awaitsSweep(progress.Sweep)
			for k := range marks {
				prev := progress.Members[k]
				if prev.Sweep != progress.Sweep || !prev.Done {
					resume = true
					break
				}
			}
			if resume {
				sweep, a.recovering, fingerprint = progress.Sweep, progress.Members, ""
			}
		}
	}
	if !bytes.Equal(a.capture.ObjectProof, c.ObjectProof) || a.restored {
		a.clearMemberDelays()
	}
	a.snapshot, a.capture, a.sweep, a.marks, a.fingerprint = snap, c, sweep, marks, fingerprint
	a.settled = map[string]bool{}
	a.measured("list", "", start, int64(len(marks)), 0, 0)
	return nil
}

// The staged roster can carry a bound receipt across the list-only round
// only when the persisted sweep matched its source object and membership.
func (a *openCodeDatabase) recoveredSweep() string {
	if a.staged && a.recovering != nil {
		return a.sweep
	}
	return ""
}

func (a *openCodeDatabase) Capture(ctx context.Context, slot ingest.Container, reg ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	if slot != a.source.container {
		return nil, ingest.ContainerCapture{}, ingest.ErrPlanMismatch
	}
	current, err := a.registration(ctx)
	if err != nil {
		return nil, ingest.ContainerCapture{}, err
	}
	if current.Version != reg.Version || current.Lineage != reg.Lineage {
		a.Renew()
		return nil, ingest.ContainerCapture{}, errors.Join(ingest.ErrSourceChanged, store.ErrCoverageConflict)
	}
	// A rebuild since the last round asked for everything again.
	if replay, found, err := a.core.Setting(ctx, openCodeReplaySetting); err != nil {
		return nil, ingest.ContainerCapture{}, err
	} else if found && replay != a.replay {
		a.replayFromStart(replay, a.restored)
	}
	schedule := &a.source.schedule
	if schedule.restart {
		return nil, ingest.ContainerCapture{}, errDatabaseListPending
	}

	// An owed turn can survive rejection. It grants time to a new
	// observation, never permission to reuse the rejected list.
	if a.snapshot != nil && schedule.closed == a.sweep && (!schedule.owed || schedule.retries[containerUnit].failures != 0) {
		a.Renew()
	}
	if a.snapshot == nil {
		adapter, _, found, err := ingest.DiscoverOpenCode(a.home, a.registry)
		if err != nil {
			return nil, ingest.ContainerCapture{}, openCodeSourceError(err)
		}
		if !found {
			return nil, ingest.ContainerCapture{}, fs.ErrNotExist
		}
		if err = adapter.CheckSegments(ctx); err != nil {
			return nil, ingest.ContainerCapture{}, openCodeSourceError(err)
		}
		return nil, ingest.ContainerCapture{}, errDatabaseListPending
	}
	// A staged roster has not yet been accepted. Do not silently rebase
	// its absence evidence on an intervening registration.
	if a.staged && reg.Version != a.capture.RegistrationVersion {
		a.Renew()
		return nil, ingest.ContainerCapture{}, errors.Join(ingest.ErrSourceChanged, store.ErrCoverageConflict)
	}
	// Empty sweeps have no page on which to discover a reappearance.
	// Reject a stale empty candidate before it can freeze a zero-member
	// history. Nonempty sweeps keep their members across unrelated growth.
	if a.staged && reg.Lineage != "" && len(a.marks) == 0 {
		matches, err := a.snapshot.MatchesRoster(ctx)
		if err != nil || !matches {
			schedule.end()
			a.Renew()
			if err != nil {
				return nil, ingest.ContainerCapture{}, openCodeSourceError(err)
			}
			return nil, ingest.ContainerCapture{}, errDatabaseListPending
		}
	}
	snap, c, err := a.snapshot.Rebind(ctx, reg, a.root)
	if err != nil {
		a.Renew()
		schedule.end()
		return nil, ingest.ContainerCapture{}, openCodeSourceError(err)
	}
	a.snapshot, a.capture = snap, c
	a.marks = map[string]ingest.LogicalMark{}
	if _, err = snap.Enumerate(ctx, ingest.DomainUsage, func(m ingest.LogicalMark) error { a.marks[m.Key.Stored] = m; return nil }); err != nil {
		snap.Close()
		return nil, ingest.ContainerCapture{}, err
	}
	a.tail = ""
	a.stages = map[string]openCodeStage{}
	c = a.capture
	c.ObjectProof = bytes.Clone(c.ObjectProof)
	return a.snapshot, c, nil
}

func (a *openCodeDatabase) Head(ctx context.Context, m ingest.LogicalMark) (historyHead, error) {
	start := time.Now()
	tail := a.tail == m.Key.Stored
	a.tail = ""
	h, err := a.snapshot.Head(ctx, m, a.replay)
	if err != nil {
		err = openCodeSourceError(err)
		// A tail recheck after the page lost its member denies a reusable
		// receipt, not the facts just read. The store rechecks the object.
		if tail && !containerFailure(err) && ctx.Err() == nil && !errors.Is(err, ingest.ErrPlanMismatch) {
			return historyHead{}, nil
		}
		return historyHead{}, err
	}
	// A new object, replay or shorter source should not sit behind an
	// earlier projection failure. Use the independently observed head.
	if retry, ok := a.retry[m.Key.Stored]; ok && openCodeDue(retry, a.source.schedule.clock(), a.capture.ObjectProof, h, a.source.schedule.refresh) {
		delete(a.source.schedule.retries, currentUnit+m.Key.Stored)
	}
	a.measured("head", m.Key.Stored, start, h.Count, 0, 0)
	return historyHead{Digest: h.Digest, Upper: strconv.FormatInt(h.Upper, 10), Resume: h.Resume, Restored: a.restored}, nil
}

func (a *openCodeDatabase) Page(ctx context.Context, m ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error) {
	start := time.Now()
	from, to := int64(-1), int64(-1)
	var err error
	if after != "" {
		from, err = strconv.ParseInt(after, 10, 64)
		if err != nil || from < 0 || upper == "" {
			return usage.LogicalHistoryPage{}, store.ErrHistoryConflict
		}
	}
	if upper != "" {
		to, err = strconv.ParseInt(upper, 10, 64)
		if err != nil || to < -1 || after != "" && from >= to {
			return usage.LogicalHistoryPage{}, store.ErrHistoryConflict
		}
	}
	var bound *int64
	if upper != "" {
		bound = &to
	}
	p, err := a.snapshot.HistoryPage(ctx, m, a.replay, from, bound, rows)
	if err != nil {
		return usage.LogicalHistoryPage{}, openCodeSourceError(err)
	}
	page, err := openCodeHistoryPage(a.capture, m, p, after)
	if err != nil {
		return usage.LogicalHistoryPage{}, err
	}
	if page.Done {
		a.tail = m.Key.Stored
	}
	var size int64
	for _, e := range p.Entries {
		size += e.Bytes
	}
	a.measured("page", m.Key.Stored, start, int64(len(p.Entries)), size, 0)
	return page, nil
}

// CurrentRoster is called immediately before ConfirmCurrentRoster, once
// per inventory and before any same-slot history write. A mismatch defers
// only the negative evidence. The scheduler can still read the frozen
// members and must observe the new list after the sweep ends.
func (a *openCodeDatabase) CurrentRoster(ctx context.Context, round usage.LogicalRound) (bool, error) {
	if round.Snapshot != a.snapshot || a.Sweep(round.Container.Capture) == "" {
		return false, store.ErrCoverageConflict
	}
	if !a.staged {
		// A resumed sweep carries no new absence claim.
		return false, nil
	}
	start := time.Now()
	matches, err := a.snapshot.MatchesRoster(ctx)
	a.measured("roster", "", start, 0, 0, 0)
	if err == nil {
		err = ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) && !containerFailure(err) {
		// Only this proof timed out. Let the member units have their own
		// budgets. The scheduler separately checks outer cancellation.
		a.rosterErr = err
		return false, nil
	}
	if err != nil {
		return false, openCodeSourceError(err)
	}
	if !matches {
		a.changed = true
	}
	return matches, nil
}

func (a *openCodeDatabase) Pending(ctx context.Context, round usage.LogicalRound) ([]string, error) {
	if round.Snapshot != a.snapshot || a.Sweep(round.Container.Capture) == "" {
		return nil, store.ErrCoverageConflict
	}
	// Only retry metadata is needed. Reading all current records here would
	// turn a single resumed page into a full-ledger read.
	rows, err := a.core.DB.QueryContext(ctx, `SELECT source_key,current_retry FROM opencode_session_state WHERE container_slot=? AND current_retry<>'{}'`, a.source.container.Slot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	a.retry = map[string]usage.LogicalCurrentRetry{}
	for rows.Next() {
		var key string
		var raw []byte
		if err = rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var retry usage.LogicalCurrentRetry
		if err = json.Unmarshal(raw, &retry); err != nil {
			return nil, err
		}
		a.retry[key] = retry
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Pending follows inventory acceptance and roster confirmation. Only
	// now may a yielded sweep continue without re-opening its membership.
	a.staged = false
	keys := make([]string, 0, len(a.marks))
	for k := range a.marks {
		if !a.settled[k] {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func openCodeDue(retry usage.LogicalCurrentRetry, now time.Time, object []byte, h ingest.OpenCodeHead, refresh string) bool {
	// Due treats zero as unknown; a complete empty head proves truncation.
	return h.Digest != "" && h.Count == 0 && retry.Records > 0 || retry.Due(now, object, h.Resume, h.Count, refresh)
}

type openCodeStage struct {
	head      ingest.OpenCodeHead
	id        string
	inventory string
}

// A failed view can already have a cancelled context. Spend only a small
// part of the existing inventory pause window on synchronous cleanup.
// A busy writer leaves an unpublished generation for the next roster or
// BeginCurrentProjection. Its timeout says nothing about the source view.
const openCodeDiscardLimit = 100 * time.Millisecond

func (a *openCodeDatabase) discard(m ingest.LogicalMark, stage string) error {
	ctx, cancel := context.WithTimeout(context.Background(), openCodeDiscardLimit)
	defer cancel()
	err := a.ledger.DiscardCurrentStaging(ctx, m, stage)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// Read never holds a source view across the returned commit. A first head
// check consumes one bounded call. Freeze retained history in the callback,
// outside both source budgets. T2 then supplies a fresh bounded context
// for the projection, even if the core writer had to wait.
func (a *openCodeDatabase) Read(ctx context.Context, r usage.LogicalRound, key string) (func(context.Context) error, error) {
	m, ok := a.marks[key]
	if !ok || r.Snapshot != a.snapshot || a.Sweep(r.Container.Capture) == "" {
		return nil, store.ErrCoverageConflict
	}
	round := usage.LogicalCurrentRound{LogicalRound: r, Object: a.capture.ObjectProof}
	pending, project := a.stages[key]
	delete(a.stages, key)
	if !project {
		start := time.Now()
		h, err := a.snapshot.Head(ctx, m, a.replay)
		if err != nil {
			err = openCodeSourceError(err)
			// A new process has no delay in memory. A session that still waits
			// for its next attempt does not spend one on the check before it.
			retry := a.retry[key]
			waits := !openCodeDue(retry, a.source.schedule.clock(), round.Object, ingest.OpenCodeHead{}, a.source.schedule.refresh)
			if waits && !containerFailure(err) && !errors.Is(err, context.Canceled) {
				return func(call context.Context) error { return cmp.Or(call.Err(), errOpenCodeDeferred) }, nil
			}
			return a.failedCurrent(round, m, ingest.OpenCodeHead{}, err, false), nil
		}
		// A process restart loses the original WAL sample. A change before
		// the reopened roster therefore needs its own successor signal.
		if prev, ok := a.recovering[key]; ok && prev.Sweep == a.sweep && prev.Head != h.Digest {
			a.changed = true
		}
		a.measured("current-head", key, start, h.Count, 0, 0)
		return func(call context.Context) error {
			if !openCodeDue(a.retry[key], a.source.schedule.clock(), round.Object, h, a.source.schedule.refresh) {
				return errOpenCodeDeferred
			}
			if !a.restored {
				err := a.ledger.ConfirmCurrentMember(call, round, usage.LogicalCurrentCheck{Mark: m, ResumeDigest: h.Resume, Head: h.Digest, VerifiedAt: time.Now()})
				if err == nil {
					a.settled[key] = true
					return nil
				}
				if !errors.Is(err, store.ErrCurrentConflict) {
					return a.failedCurrent(round, m, h, err, false)(call)
				}
			}
			ledger := a.ledger
			stage, err := ledger.BeginCurrentProjection(call, round, usage.LogicalCurrentMember{Mark: m, FormatID: a.capture.FormatID, FormatRevision: a.capture.FormatRevision, Session: h.Session.SessionID, StartedAt: h.Started, ResumeDigest: h.Resume})
			if err != nil {
				return a.failedCurrent(round, m, h, err, false)(call)
			}
			a.stages[key] = openCodeStage{head: h, id: stage, inventory: r.InventoryID}
			return store.ErrCurrentConflict
		}, nil
	}
	stage, h := pending.id, pending.head
	if pending.inventory != r.InventoryID {
		return nil, errors.Join(store.ErrCoverageConflict, a.discard(m, stage))
	}
	start := time.Now()
	readCtx := ctx
	if a.viewBudget > 0 {
		var cancel context.CancelFunc
		readCtx, cancel = context.WithTimeout(ctx, a.viewBudget)
		defer cancel()
	}
	view, err := a.snapshot.Current(readCtx, m, a.replay)
	if err != nil {
		discard := a.discard(m, stage)
		return a.failedCurrent(round, m, h, errors.Join(openCodeSourceError(err), discard), a.exclusive()), nil
	}
	a.measured("view", key, start, view.Count, view.RawBytes, view.SpoolBytes)
	return func(call context.Context) error {
		defer view.Close()
		start := time.Now()
		err := publishOpenCode(call, a.ledger, round, m, h.Resume, stage, view)
		if err != nil {
			discard := a.discard(m, stage)
			return a.failedCurrent(round, m, h, errors.Join(err, discard), false)(call)
		}
		a.measured("publish", key, start, view.Count, 0, 0)
		a.settled[key] = true
		return nil
	}, nil
}

// Exclusive attempts require a positive signal from the scheduler, which owns
// the machine budget. A timeout alone proves no limit.
func (a *openCodeDatabase) exclusive() bool {
	proof := a.source.schedule.exclusive
	return proof != nil && proof()
}

var errOpenCodeDeferred = errors.New("OpenCode current projection deferred")

func (a *openCodeDatabase) failedCurrent(round usage.LogicalCurrentRound, m ingest.LogicalMark, h ingest.OpenCodeHead, cause error, exclusive bool) func(context.Context) error {
	return func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if containerFailure(cause) || errors.Is(cause, context.Canceled) {
			return cause
		}
		reason := "current_read_failed"
		if errors.Is(cause, context.DeadlineExceeded) {
			reason = usage.CurrentViewTimeout
		}
		if errors.Is(cause, store.ErrCurrentConflict) {
			reason = usage.CurrentDeferred
		}
		now := a.source.schedule.clock()
		retry, err := a.ledger.RecordCurrentUnavailable(ctx, round, usage.LogicalCurrentFailure{Mark: m, Head: h.Digest, Records: h.Count, ResumeDigest: h.Resume, Request: a.source.schedule.refresh, At: now, Reason: reason, Exclusive: exclusive})
		if errors.Is(err, store.ErrCurrentConflict) {
			return store.ErrCoverageConflict
		}
		if err != nil && containerFailure(err) {
			return err
		}
		if err == nil {
			a.retry[m.Key.Stored] = retry
			// T2 postpones the unsuccessful unit immediately after this callback.
			// Align its next delay with the persistent limit, including cold starts.
			if retry.Next != nil {
				for i, delay := range databaseRetryDelays {
					if retry.Next.Sub(now) == delay {
						schedule := &a.source.schedule
						if schedule.retries == nil {
							schedule.retries = map[string]databaseRetry{}
						}
						schedule.retries[currentUnit+m.Key.Stored] = databaseRetry{failures: i}
					}
				}
			}
		}
		if reason == usage.CurrentDeferred {
			cause = errOpenCodeDeferred
		}
		return errors.Join(cause, err)
	}
}
