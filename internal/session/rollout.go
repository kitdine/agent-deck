package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
)

func prepareRolloutUpdate(ctx context.Context, executor sessionExecutor, src source, state sourceState, found bool) (sourceUpdate, bool, error) {
	observation := src.observed()
	update := sourceUpdate{path: src.path,
		precondition: sourcePrecondition{found: found, state: state, identity: src.identity}}
	if found && state.path != src.path {
		update.movedFrom = state.path
	}
	// A pending session replay reads the whole generation again: neither an
	// unchanged checkpoint nor its prefix may acknowledge it.
	if !src.replay && found && update.movedFrom == "" && state.identity == src.identity && src.stable && state.size == src.size &&
		state.modifiedAt == src.modifiedAt && state.changedAt == src.changedAt &&
		state.priority == int64(src.priority) && state.parserVersion == sourceParserVersion(src.client) {
		if err := ingest.Validate(observation); err != nil {
			return sourceUpdate{}, false, ingest.SourceFailure(observation, err)
		}
		return update, false, nil
	}
	var err error
	var capture ingest.RolloutCapture
	var meta Metadata
	read := func(prior int64, partial []byte, verify func(ingest.PrefixProof) bool, reduce bool) error {
		reducer := newSourceReducer(src.client, src.path, meta)
		var consume func(ingest.Record)
		if reduce {
			consume = reducer.consume
		}
		var err error
		readCtx := ctx
		if readset.Enabled {
			readCtx = readset.With(ctx, "session", src.path, readset.SessionReason(src.rebuild, found, state.parserVersion != sourceParserVersion(src.client), prior))
		}
		// The metrics count the compressed input and its decoded output, and
		// the separate validation read capture.Validate performs later.
		capture, err = ingest.ReadRolloutWithMetrics(readCtx, observation, func(path string) (io.ReadCloser, error) {
			return os.Open(path)
		}, prior, partial, verify, consume, src.metrics)
		if err == nil {
			update.results = reducer.results(&meta)
		}
		return err
	}
	if !src.replay && found && state.parserVersion == sourceParserVersion(src.client) {
		update.appendOnly, err = canAppendSession(ctx, executor, state, src.client)
		if err != nil {
			return sourceUpdate{}, false, err
		}
		meta = decodeParserContext(state.parserContext)
		prior, partial := state.cursor, state.partial
		if _, digest, _ := ingest.UnpackPrefix(state.prefixHash); digest != "" {
			prior -= int64(len(partial))
			partial = nil
		}
		expected := tailAt(prior, state.tailHash)
		err = read(prior, partial, func(proof ingest.PrefixProof) bool {
			tailMatches := state.identity != src.identity || expected == "" || expected == proof.Anchor
			return ingest.MatchPrefix(state.prefixHash, proof, true) && tailMatches
		}, update.appendOnly)
		update.sameGeneration = err == nil && state.identity == src.identity && src.size >= state.size
		if errors.Is(err, ingest.ErrRolloutPrefix) {
			update.appendOnly, err = false, nil
		} else if err == nil && capture.Cursor == state.cursor-int64(len(state.partial)) {
			// A matching complete prefix needs only a cursor update even
			// when the old source had no indexable parser context.
			update.appendOnly = true
		}
		if err == nil && update.appendOnly && parserContextMulti(state.parserContext) {
			priorID := decodeParserContext(state.parserContext).SessionID
			for _, result := range update.results {
				if result.SessionID != priorID {
					update.appendOnly = false
					break
				}
			}
		}
	}
	if err == nil && !update.appendOnly {
		meta = Metadata{}
		err = read(0, nil, nil, true)
	}
	if err != nil {
		return sourceUpdate{}, false, ingest.SourceFailure(observation, err)
	}
	var priorFormat string
	var prior int64
	if update.appendOnly {
		prior = state.cursor - int64(len(state.partial))
		priorFormat = sessionFormat(state.parserContext)
	}
	formatID, err := meta.recognition.FinishAppend(ctx, observation, prior, priorFormat, capture.Partial)
	if formatID == "" {
		formatID = priorFormat
	}
	if err != nil {
		return sourceUpdate{}, false, err
	}
	undecided := undecidedGeneration(update.appendOnly, formatID, capture.Partial)
	if undecided {
		meta = Metadata{}
	}
	multi := len(update.results) > 1
	if update.appendOnly {
		multi = parserContextMulti(state.parserContext)
		priorID := decodeParserContext(state.parserContext).SessionID
		for _, result := range update.results {
			multi = multi || result.SessionID != priorID
		}
	}
	encoded, err := json.Marshal(parserContext{FormatID: formatID, Metadata: meta, ProjectPriority: meta.projectPriority, Multi: multi, CodexTreeOwner: meta.codexTreeOwner})
	if err != nil {
		return sourceUpdate{}, false, err
	}
	// A compressed rollout cannot grow, so its trailing record is not kept.
	head, tail, partial := capture.Complete.Head, capture.Complete.Anchor, []byte{}
	if !src.observed().Compressed() {
		head, tail, partial = capture.Whole.Head, capture.Whole.Anchor, append(partial, capture.Partial...)
	}
	cursor := capture.Cursor + int64(len(partial))
	tail = packTail(cursor, tail)
	if !update.sameGeneration && found && (src.replay || state.parserVersion != sourceParserVersion(src.client)) {
		current := sourceState{identity: src.identity, cursor: cursor, size: src.size, prefixHash: head, tailHash: tail}
		update.sameGeneration = src.size >= state.size && continues(ctx, src.path, state, current)
	}
	update.newSource = !found && src.noOrphanDocuments
	update.writeState = true
	update.validateRollout = capture.Validate
	update.state = sourceState{path: src.path, identity: src.identity, cursor: cursor, size: src.size,
		modifiedAt: src.modifiedAt, changedAt: src.changedAt, priority: int64(src.priority), parserVersion: sourceParserVersion(src.client),
		prefixHash: ingest.PackSessionPrefix(ingest.PackPrefix(head, capture.Complete.Digest, capture.Incomplete),
			src.identity, state.prefixHash, state.identity, update.appendOnly),
		tailHash: tail, partial: partial, parserContext: string(encoded)}
	if undecided {
		update.withhold()
	}
	return update, true, nil
}
