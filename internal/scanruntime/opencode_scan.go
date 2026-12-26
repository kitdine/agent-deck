package scanruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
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

// openCodePages is the single-writer adapter for the usage slot. The caller
// supplies a fresh inventory ID and a stable replay ID across interrupted
// attempts. A known restore invalidates both receipts and saved positions.
type openCodePages struct {
	// Test seam after the source transaction closes, before the tail check.
	afterPage       func()
	mu              sync.Mutex
	core            *store.Store
	home, stateRoot string
	pageSize        int
}

type openCodeWork struct {
	afterPage func()
	source    *ingest.OpenCodeSegments
	ledger    *usage.LogicalUsage
	history   usage.LogicalHistoryRound
	current   usage.LogicalCurrentRound
	replay    string
	restored  bool
	limit     int
}

// Current failures do not invalidate committed history. A shared error
// ends the round and is reported on History, including cancellation.
type openCodeOutcome struct {
	History error
	Partial bool
	Current map[string]error
}

func (s *openCodePages) scanAxes(ctx context.Context, id, replay string, restored bool) openCodeOutcome {
	result := openCodeOutcome{Current: make(map[string]error)}
	result.History = s.run(ctx, id, replay, restored, &result)
	return result
}

func sharedOpenCodeFailure(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, ingest.ErrSourceChanged) || errors.Is(err, ingest.ErrOpenCodeMissing) ||
		errors.Is(err, store.ErrCoverageConflict) && !errors.Is(err, store.ErrCurrentConflict)
}

func (s *openCodePages) run(ctx context.Context, id, replay string, restored bool, out *openCodeOutcome) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	registry, err := ingest.RegisterOpenCodeFormat(ingest.DefaultRegistry())
	if err != nil {
		return err
	}
	adapter, slot, found, err := ingest.DiscoverOpenCode(s.home, registry)
	if err != nil {
		return err
	}
	if !found {
		return ingest.ErrOpenCodeMissing
	}
	registration, err := s.core.ReadContainerRegistration(ctx, slot)
	if err != nil {
		return err
	}
	registered := false
	for _, item := range registration.History {
		if item.Lineage == registration.Lineage {
			registered = true
			break
		}
	}
	if registered != (registration.Lineage != "") || !registered && len(registration.History) > 0 {
		return ingest.ErrOpenCodeRegistration
	}
	ledger := usage.NewLogicalUsage(s.core, registry)
	old, err := ledger.HistoryProgress(ctx, slot)
	if err != nil {
		return err
	}
	source, c, err := adapter.Segments(ctx, ingest.CommittedRegistration{Version: registration.Version, Lineage: registration.Lineage}, s.stateRoot)
	if err != nil {
		return err
	}
	defer source.Close()
	var marks []ingest.LogicalMark
	var sources []store.InventorySource
	manifest, err := source.Enumerate(ctx, ingest.DomainUsage, func(m ingest.LogicalMark) error {
		marks = append(marks, m)
		sources = append(sources, store.InventorySource{Path: m.Key.Stored, Identity: m.Lineage, Token: m.CapturedToken, Client: m.Key.Client, Container: slot.Slot})
		return nil
	})
	if err != nil {
		return err
	}
	container := store.InventoryContainer{Capture: c, Manifest: manifest}
	generation, err := s.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		return err
	}
	if err = s.core.AcceptInventoryWithContainers(ctx, id, generation.Epoch, sources, []store.InventoryContainer{container}, time.Now()); err != nil {
		return err
	}
	finished := false
	defer func() {
		if !finished {
			out.Partial = true
			err = errors.Join(err, s.core.FinishInventory(context.WithoutCancel(ctx), id, "partial"))
		}
	}()
	round := usage.LogicalRound{InventoryID: id, Container: container, Snapshot: source}
	w := openCodeWork{afterPage: s.afterPage, source: source, ledger: ledger, replay: replay, restored: restored, limit: s.pageSize,
		current: usage.LogicalCurrentRound{LogicalRound: round, Object: c.ObjectProof},
		history: usage.LogicalHistoryRound{LogicalRound: round, Sweep: store.HistorySweep{ID: id, Prior: old.Sweep, Object: c.ObjectProof}}}
	if w.limit == 0 {
		w.limit = 1000
	}
	if c.State == ingest.KnownLineage {
		if _, err = ledger.ConfirmCurrentRoster(ctx, w.current); err != nil {
			return err
		}
	}
	// A changed roster starts a new sweep. Never continue a cursor solely
	// because its stored key happens to occur in this round.
	hash := sha256.New()
	for _, m := range marks {
		hash.Write([]byte(m.Key.Stored))
		hash.Write([]byte{0})
	}
	hash.Write([]byte(replay))
	prefix := hex.EncodeToString(hash.Sum(nil)) + ":"
	w.history.Sweep.ID = prefix + id
	same := !restored && bytes.Equal(old.Object, c.ObjectProof)
	if same && strings.HasPrefix(old.Sweep, prefix) {
		incomplete := false
		for _, m := range marks {
			prev := old.Members[m.Key.Stored]
			if prev.Sweep != old.Sweep || !prev.Done {
				incomplete = true
				break
			}
		}
		if incomplete {
			// A fork or format change invalidates old positions, even if the
			// file object and ordered session IDs have not changed.
			w.history.Sweep.ID = old.Sweep
			for _, m := range marks {
				prev := old.Members[m.Key.Stored]
				if prev.Sweep != old.Sweep {
					continue
				}
				proof, err := source.RangeProof(ctx, m, replay)
				if errors.Is(err, ingest.ErrOpenCodeMemberGone) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					// The actual member read below must prove the position
					// again. No other session depends on this proof.
					continue
				}
				if err != nil {
					return err
				}
				if proof.Resume != prev.ResumeDigest {
					w.history.Sweep.ID = prefix + id
					break
				}
			}
		}
	}
	var pending error
	registered = c.State == ingest.KnownLineage
	for _, m := range marks {
		prev := old.Members[m.Key.Stored]
		if !same || prev.Sweep != old.Sweep {
			prev = usage.LogicalHistoryMember{}
		}
		if err = w.writeHistory(ctx, m, prev); err != nil {
			if sharedOpenCodeFailure(ctx, err) || (!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ingest.ErrOpenCodeMemberGone)) {
				return err
			}
			pending = errors.Join(pending, err)
			if !registered {
				continue
			}
		} else {
			registered = true
		}
		if err = w.finalize(ctx, m, out); err != nil {
			return err
		}
	}
	if pending != nil {
		return pending
	}
	held, err := ledger.FinishHistorySweep(ctx, round)
	if err != nil {
		return err
	}
	state := "complete"
	if held {
		out.Partial = true
		state = "partial"
	}
	err = s.core.FinishInventory(ctx, id, state)
	finished = err == nil
	return err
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

func (w *openCodeWork) writeHistory(ctx context.Context, m ingest.LogicalMark, prev usage.LogicalHistoryMember) error {
	round := w.history
	var after, upper int64 = -1, -1
	resume := ""
	if prev.Sweep != "" {
		head, err := w.source.Head(ctx, m, w.replay)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			head, err = w.source.RangeProof(ctx, m, w.replay)
		}
		if err != nil {
			return err
		}
		same := prev.Sweep == round.Sweep.ID
		if same && prev.ResumeDigest != head.Resume {
			return store.ErrHistoryConflict
		}
		if prev.Done && (same || prev.Reusable && head.Digest != "" && prev.Head == head.Digest && prev.ResumeDigest == head.Resume && prev.Upper == strconv.FormatInt(head.Upper, 10)) {
			check := usage.LogicalHistoryConfirm{Mark: m, VerifiedToken: m.CapturedToken, Upper: prev.Upper, ResumeDigest: head.Resume, Reuse: !same}
			if !same {
				check.Head = head.Digest
			}
			return w.ledger.ConfirmHistoryMember(ctx, round, check)
		}
		if same {
			after, err = strconv.ParseInt(prev.After, 10, 64)
			if err != nil || after < 0 {
				return store.ErrHistoryConflict
			}
			upper, err = strconv.ParseInt(prev.Upper, 10, 64)
			if err != nil || upper <= after {
				return store.ErrHistoryConflict
			}
			resume = prev.ResumeDigest
		}
	}
	limit := w.limit
	for {
		p, err := w.source.Page(ctx, m, w.replay, after, upper, limit)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && limit > 1 {
			limit /= 2
			continue
		}
		if err != nil {
			return err
		}
		if resume != "" && resume != p.Resume {
			return store.ErrHistoryConflict
		}
		resume, upper = p.Resume, p.Upper
		c := round.Container.Capture
		page := usage.LogicalHistoryPage{Mark: m, FormatID: c.FormatID, FormatRevision: c.FormatRevision, Session: p.Session.SessionID, StartedAt: p.Started,
			ResumeDigest: p.Resume, Upper: strconv.FormatInt(upper, 10), Through: strconv.FormatInt(p.Through, 10), Done: p.Done}
		if !p.Updated.IsZero() {
			page.Project = openCodeProject(p.OpenCodeHead)
		}
		if after < 0 {
			page.FirstHead = p.Digest
		} else {
			page.After = strconv.FormatInt(after, 10)
		}
		for _, e := range p.Entries {
			msg := e.Message
			if msg.State != ingest.OpenCodeAttributed {
				continue
			}
			rec, err := openCodeEntry(m, p.OpenCodeHead, e)
			if err != nil {
				return err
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
			if w.afterPage != nil {
				w.afterPage()
			}
			last, err := w.source.Head(ctx, m, w.replay)
			// A second read can deny coverage, but cannot erase a page
			// already proved on this object. Commit revalidates it again.
			if err != nil && sharedOpenCodeFailure(ctx, err) {
				return err
			}
			page.LastHead = last.Digest
		}
		if _, err = w.ledger.CommitHistoryPage(ctx, round, page); err != nil {
			return err
		}
		if p.Done {
			return nil
		}
		after = p.Through
	}
}

// finalize reports member failures in Current. Only loss of the shared
// round, the source object or the caller's context stops the outer loop.
func (w *openCodeWork) finalize(ctx context.Context, m ingest.LogicalMark, out *openCodeOutcome) error {
	for attempt := 0; attempt < 2; attempt++ {
		head, err := w.source.Head(ctx, m, w.replay)
		if err == nil && !w.restored && attempt == 0 {
			err = w.ledger.ConfirmCurrentMember(ctx, w.current, usage.LogicalCurrentCheck{Mark: m, Head: head.Digest, ResumeDigest: head.Resume, VerifiedAt: time.Now()})
			if err == nil {
				return nil
			}
			if errors.Is(err, store.ErrCurrentConflict) {
				// A stale receipt requires a fresh projection.
				err = nil
			}
		}
		if err == nil {
			err = w.project(ctx, m, head)
		}
		if err == nil {
			return nil
		}
		if sharedOpenCodeFailure(ctx, err) {
			return err
		}
		if errors.Is(err, store.ErrCurrentConflict) {
			continue
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return w.unavailable(ctx, m, head, usage.CurrentViewTimeout, err, out)
		}
		return w.unavailable(ctx, m, ingest.OpenCodeHead{}, "current_read_failed", err, out)
	}
	return w.unavailable(ctx, m, ingest.OpenCodeHead{}, usage.CurrentDeferred, store.ErrCurrentConflict, out)
}

// RecordCurrentUnavailable checks the round and accepted member but no
// receipt, stage or pointer. A conflict here invalidates the shared claim.
// Keep the original member error even when recording it also fails.
func (w *openCodeWork) unavailable(ctx context.Context, m ingest.LogicalMark, h ingest.OpenCodeHead, reason string, cause error, out *openCodeOutcome) error {
	_, err := w.ledger.RecordCurrentUnavailable(ctx, w.current, usage.LogicalCurrentFailure{Mark: m, Reason: reason, Head: h.Digest, Records: h.Count, ResumeDigest: h.Resume, At: time.Now()})
	out.Current[m.Key.Stored] = errors.Join(cause, err)
	if errors.Is(err, store.ErrCurrentConflict) {
		return store.ErrCoverageConflict
	}
	if err != nil && sharedOpenCodeFailure(ctx, err) {
		return err
	}
	return nil
}

func (w *openCodeWork) project(ctx context.Context, m ingest.LogicalMark, h ingest.OpenCodeHead) (err error) {
	c := w.current.Container.Capture
	stage, err := w.ledger.BeginCurrentProjection(ctx, w.current, usage.LogicalCurrentMember{Mark: m, FormatID: c.FormatID, FormatRevision: c.FormatRevision, Session: h.Session.SessionID, StartedAt: h.Started, ResumeDigest: h.Resume})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.ledger.DiscardCurrentStaging(context.WithoutCancel(ctx), m, stage))
		}
	}()
	view, err := w.source.Current(ctx, m, w.replay)
	if err != nil {
		return err
	}
	defer view.Close()
	if view.Resume != h.Resume {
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
		if err = w.ledger.StageCurrentRecords(ctx, w.current, m, stage, projection.View, batch); err != nil {
			return err
		}
	}
	_, err = w.ledger.PublishCurrentProjection(ctx, w.current, projection)
	return err
}
