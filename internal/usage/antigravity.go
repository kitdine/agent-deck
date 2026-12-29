package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

var errAntigravityEventConflict = errors.New("conflicting Antigravity step evidence")

// A candidate belongs to one preparation only. It is retained for the
// exclusive transaction only when this read actually needs the peer.
type usageProof struct {
	round       *store.AntigravityProofRound
	prior, peer *ingest.AntigravityProofRecord
	change      ingest.AntigravityProofChange
	candidate   *store.AntigravityProofCandidate
}

func (s *Service) usageProofInput(p *preparedSource) *ingest.AntigravityProofInput {
	c, src := p.checkpoint, p.entry.source()
	if s.ProofRound == nil || c.proofType != "blob" || c.session != p.state.session ||
		c.changed < 0 || c.parserVersion == replayParserVersion {
		return nil
	}
	row, ok := s.ProofRound.Store(ingest.AntigravityProofUsage).Row(src, c.identity, c.size, c.cursor, c.hash)
	if !ok {
		return nil
	}
	local, err := ingest.DecodeAntigravityProofRecord([]byte(c.proofBytes), row)
	if err != nil || local == nil {
		return nil
	}
	p.proof.prior = local
	return &ingest.AntigravityProofInput{Local: local, LookupPeer: func(ctx context.Context) *ingest.AntigravityProofRecord {
		p.proof.candidate = s.ProofRound.Prepare(ctx, ingest.AntigravityProofUsage, src)
		// A failed peer can still be superseded. Check lending eligibility
		// separately before admitting a borrow, never by a second lookup.
		return p.proof.candidate.Target()
	}}
}

// Called only inside the admitted publication transaction, after checking
// the original row and merging the independently verified steps.
func (s *Service) usageProofValue(p *preparedSource) ([]byte, error) {
	if s.ProofRound == nil || p.entry.native == nil || p.proof.change.Action == ingest.AntigravityProofClear || p.cursor == 0 {
		return nil, nil
	}
	row, ok := s.ProofRound.Store(ingest.AntigravityProofUsage).Row(p.entry.source(), p.entry.Identity, p.entry.Size, p.cursor, p.anchorHash)
	if !ok || row.SessionID != p.state.session {
		return nil, store.ErrAntigravityProofUnavailable
	}
	record, err := p.proof.change.Apply(row, p.proof.prior, p.proof.peer)
	if err != nil {
		return nil, err
	}
	return record.MarshalBinary()
}

// A legacy class:sub checkpoint has no proof of physical source ownership.
func decodeAntigravityCursor(turn string) (key, class, intent string) {
	key, pending, _ := strings.Cut(turn, ":")
	class, intent, ok := strings.Cut(pending, ":")
	if !ok || class == "" {
		return "", "", ""
	}
	return key, class, intent
}

func (s *Service) prepareAntigravity(ctx context.Context, p *preparedSource, coordinator *ingest.Coordinator) error {
	entry := p.entry
	src := entry.source()
	p.proof.round = s.ProofRound
	checkpoint, err := loadUsageCheckpoint(ctx, s.Store.DB, entry.Path)
	if err != nil {
		return err
	}
	p.checkpoint, p.found = checkpoint, checkpoint.found
	p.thread = sql.NullString{Valid: true}
	p.priorStarted = checkpoint.started
	p.state.session = src.Native.Summary.ID
	if err := p.captureReplay(ctx, s.Store.DB, p.state.session); err != nil {
		return err
	}
	priorKey, priorClass, priorIntent := decodeAntigravityCursor(checkpoint.turn)
	cursorKey := src.Native.SessionCursorKey(priorKey)
	reuse := !p.forceRebuild && priorKey == cursorKey && checkpoint.parserVersion == currentUsageRevision(entry.Client) &&
		checkpoint.changed >= 0 && entry.Size >= checkpoint.size
	if reuse && checkpoint.identity == entry.Identity && checkpoint.size == entry.Size &&
		checkpoint.modified == entry.ModifiedAt && checkpoint.changed == entry.ChangedAt {
		p.unchanged = true
		p.validateCaptured = func() error { return ingest.SourceFailure(src, ingest.Validate(src)) }
		return p.validate()
	}
	prior := ingest.AntigravityCheckpoint{Identity: checkpoint.identity, CursorKey: priorKey}
	if checkpoint.found {
		prior.CommittedCursor, prior.CommittedPrefix = checkpoint.cursor, checkpoint.hash
		prior.Proof = s.usageProofInput(p)
	}
	if reuse {
		prior.Cursor, prior.Prefix = checkpoint.cursor, checkpoint.hash
	}
	var machine string
	messageClass, intent := activity.MessageClassNone, ""
	restore := func() { messageClass, intent = priorClass, priorIntent }
	readCtx := ctx
	if readset.Enabled {
		readCtx = readset.With(ctx, "usage", src.Path, readset.Why(checkpoint.found, usageParserOutdated(entry.Client, checkpoint.parserVersion), p.forceRebuild, false, prior.Cursor))
	}
	capture, err := coordinator.ResumeAntigravity(readCtx, src, prior, restore, func(r ingest.AntigravityRecord) {
		if r.Kind == "USER_INPUT" {
			messageClass, intent = activity.ScanMessage(r.Text)
		}
		if r.Kind != "PLANNER_RESPONSE" {
			return
		}
		if r.At == "" || r.Step == nil || *r.Step >= math.MaxInt {
			p.r["unsupported"]++
			return
		}
		id := strconv.FormatInt(*r.Step, 10)
		key := ingest.AntigravityEventKey(p.state.session, id)
		turn := int(*r.Step) + 1
		zero := int64(0)
		facts := &RequestFacts{
			Source: "antigravity_jsonl", Association: "planner_response", ObservedAt: r.At,
			InputTokens: r.Input, CachedReadTokens: r.CacheRead, OutputTokens: r.Output,
			ContextInputTokens: r.LogicalInput, CacheWriteTokens: &zero,
		}
		tokens := make(map[string]int64, 3)
		for component, value := range map[string]*int64{"input_tokens": r.Input, "cache_read_tokens": r.CacheRead, "output_tokens": r.Output} {
			if value != nil {
				tokens[component] = *value
			}
		}
		p.events = append(p.events, Event{
			Key: key, Client: ingest.Antigravity, SessionID: p.state.session, EventID: id,
			EventAt: r.At, Model: r.Model, SourcePath: entry.Path, SourceOffset: r.Offset,
			TurnIndex: turn, Tokens: tokens, Facts: facts,
		})
		p.state.startedAt = earlierSessionStart(p.state.startedAt, r.At)
		p.state.signals = append(p.state.signals, turnSignal{
			client: ingest.Antigravity, session: p.state.session, turnIndex: turn, startedAt: r.At,
			messageClass: messageClass, intentSub: intent, sourceOffset: r.Offset,
		})
		messageClass, intent = activity.MessageClassNone, ""
		if len(r.Tools) != 0 {
			if machine == "" {
				machine = s.activityMachineIdentity(ctx)
			}
			p.tools = append(p.tools, activity.AntigravityCalls(key, p.state.session, r.Model, r.At,
				entry.Path, src.Native.Summary.Project, machine, r.Offset, turn, r.Tools)...)
		}
	})
	if err != nil {
		return ingest.SourceFailure(src, err)
	}
	p.formatID, err = capture.Recognize(src, ingest.DomainUsage)
	if err != nil {
		return err
	}
	p.proof.change, p.proof.peer = capture.ProofChange, capture.ProofPeer
	if capture.ProofPeer == nil {
		p.proof.candidate = nil
	} else if capture.ProofChange.Action == ingest.AntigravityProofBorrow && p.proof.candidate.Lender() == nil {
		return ingest.SourceFailure(src, store.ErrAntigravityProofUnavailable)
	}
	if capture.Conflict {
		p.r["native_conflicts"]++
	}
	p.r["malformed"] += capture.Torn - capture.Recovered
	p.fullNativeReplay = checkpoint.found && !capture.Append
	p.cursor, p.anchorHash = capture.Cursor, capture.Prefix
	p.state.turn = capture.CursorKey + ":" + messageClass + ":" + intent
	p.readBytes = capture.Cursor
	if capture.Append {
		p.readBytes -= prior.Cursor
	}
	p.validateCaptured = func() error { return ingest.SourceFailure(src, capture.Validate()) }
	return nil
}

// Merge newly established components without replacing previously verified
// values. A conflicting replay cannot mutate the historical request.
func mergeAntigravityRequest(event *Event, at, model string, stored sql.NullString) error {
	// A known enum identifies the model just as a recorded name does.
	priorModel := ingest.AntigravityModelName(model)
	incomingModel := ingest.AntigravityModelName(event.Model)
	if at != event.EventAt || priorModel != "" && incomingModel != "" && priorModel != incomingModel {
		return errAntigravityEventConflict
	}
	if priorModel != "" {
		event.Model = priorModel
	} else if incomingModel != "" {
		event.Model = incomingModel
	} else if event.Model == "" {
		event.Model = model
	}
	if !stored.Valid || event.Facts == nil {
		return nil
	}
	var prior RequestFacts
	if err := json.Unmarshal([]byte(stored.String), &prior); err != nil {
		return err
	}
	facts := *event.Facts
	if prior.Source == facts.Source && prior.Association == facts.Association &&
		prior.ObservedAt == at && facts.ObservedAt == at && prior.Pricing != nil {
		if facts.Pricing != nil && !reflect.DeepEqual(facts.Pricing, prior.Pricing) {
			return errAntigravityEventConflict
		}
		facts.Pricing = prior.Pricing
	}
	tokens := make(map[string]int64, 3)
	for _, component := range []struct {
		name    string
		prior   *int64
		current **int64
	}{
		{"input_tokens", prior.InputTokens, &facts.InputTokens},
		{"cache_read_tokens", prior.CachedReadTokens, &facts.CachedReadTokens},
		{"output_tokens", prior.OutputTokens, &facts.OutputTokens},
	} {
		if component.prior != nil {
			if *component.current != nil && **component.current != *component.prior {
				return errAntigravityEventConflict
			}
			*component.current = component.prior
		}
		if *component.current != nil {
			tokens[component.name] = **component.current
		}
	}
	if facts.InputTokens != nil && facts.CachedReadTokens != nil {
		if *facts.InputTokens > math.MaxInt64-*facts.CachedReadTokens {
			return errAntigravityEventConflict
		}
		total := *facts.InputTokens + *facts.CachedReadTokens
		facts.ContextInputTokens = &total
	}
	event.Tokens, event.Facts = tokens, &facts
	return nil
}
