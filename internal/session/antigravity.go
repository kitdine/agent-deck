package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

// -1 records a scanned source with no indexable steps.
const noAntigravityStep int64 = -1

type antigravityParserContext struct {
	MaxStep      *int64 `json:"antigravity_max_step"`
	CursorKey    string `json:"cursor_key"`
	SummaryAt    string `json:"summary_at"`
	StepCount    *int64 `json:"step_count"`
	TitleMatched bool   `json:"title_matched"`
}

func antigravityContext(encoded string) (antigravityParserContext, bool) {
	var state antigravityParserContext
	valid := json.Unmarshal([]byte(encoded), &state) == nil && state.MaxStep != nil && *state.MaxStep >= noAntigravityStep && state.CursorKey != ""
	return state, valid
}

// sessionProof belongs to one preparation. A candidate survives only if the
// reader actually needed a loan or proved an independent clean replacement.
type sessionProof struct {
	observation ingest.Source
	local       *store.AntigravityProofStore
	prior       *ingest.AntigravityProofRecord
	candidate   *store.AntigravityProofCandidate
	change      ingest.AntigravityProofChange
}

func (p *sessionProof) input(round *store.AntigravityProofRound, previous sourceState) *ingest.AntigravityProofInput {
	if previous.antigravityProof == nil || previous.proofOwner != p.observation.Native.Summary.ID {
		return nil
	}
	row, ok := p.local.Row(p.observation, previous.identity, previous.size, previous.cursor, previous.prefixHash)
	if !ok {
		return nil
	}
	// Bad or obsolete proof bytes never weaken the committed local prefix.
	p.prior, _ = ingest.DecodeAntigravityProofRecord(previous.antigravityProof, row)
	if p.prior == nil {
		return nil
	}
	return &ingest.AntigravityProofInput{Local: p.prior, LookupPeer: func(ctx context.Context) *ingest.AntigravityProofRecord {
		p.candidate = round.Prepare(ctx, ingest.AntigravityProofSession, p.observation)
		// A failed peer can still be the target of a clean rewrite. Check
		// Lender separately before accepting a provisional borrow.
		return p.candidate.Target()
	}}
}

func (p *sessionProof) unavailable() error {
	return ingest.SourceFailure(p.observation, store.ErrAntigravityProofUnavailable)
}

// bind runs only after local writer admission and (for a candidate) the
// coordinator's second observation. It never opens a peer connection.
func (p *sessionProof) bind(state *sourceState) error {
	state.antigravityProof = nil
	if p.change.Action == ingest.AntigravityProofClear || state.cursor == 0 {
		return nil
	}
	row, ok := p.local.Row(p.observation, state.identity, state.size, state.cursor, state.prefixHash)
	if !ok {
		return p.unavailable()
	}
	peer := p.candidate.Target()
	if p.change.Action == ingest.AntigravityProofBorrow {
		peer = p.candidate.Lender()
		if peer == nil {
			return p.unavailable()
		}
	}
	record, err := p.change.Apply(row, p.prior, peer)
	if err != nil {
		return err
	}
	raw, err := record.MarshalBinary()
	if err == nil && raw != nil {
		state.antigravityProof = raw
	}
	return err
}

func prepareAntigravity(ctx context.Context, executor sessionExecutor, src source, coordinator *ingest.Coordinator) (sourceUpdate, bool, error) {
	previous, found, err := loadSource(ctx, executor, src.path)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	update := sourceUpdate{
		path: src.path, newSource: !found,
		precondition: sourcePrecondition{state: previous, found: found},
	}
	observation := src.observed()
	summary := src.native.Summary
	prior, known := antigravityContext(previous.parserContext)
	current := antigravityParserContext{
		CursorKey: src.native.SessionCursorKey(prior.CursorKey),
		SummaryAt: laterAntigravityTime(summary.ModifiedAt, summary.UserInputAt),
		StepCount: summary.StepCount,
	}
	known = known && prior.CursorKey == current.CursorKey
	revision := sourceParserVersion(ingest.Antigravity)
	sameRevision := previous.parserVersion == revision
	sameIdentity := found && previous.identity == src.identity && sameRevision
	if sameIdentity && known && previous.size == src.size && previous.modifiedAt == src.modifiedAt && previous.changedAt == src.changedAt {
		return update, false, ingest.SourceFailure(observation, ingest.Validate(observation))
	}
	checkpoint := ingest.AntigravityCheckpoint{Identity: previous.identity, CursorKey: prior.CursorKey}
	if !found {
		checkpoint.Identity = src.rebuildPriorIdentity
	} else {
		checkpoint.CommittedCursor, checkpoint.CommittedPrefix = previous.cursor, previous.prefixHash
	}
	if _, ok := observation.AntigravityProofSource(); ok && src.proofRound != nil {
		p := &sessionProof{observation: observation, local: src.proofRound.Store(ingest.AntigravityProofSession)}
		update.publication = p
		if !src.rebuild {
			checkpoint.Proof = p.input(src.proofRound, previous)
		}
	}
	priorMax := noAntigravityStep
	// The metadata upsert retains the latest time. Replay when summary
	// progress retreats so a superseded summary time cannot survive.
	if known && sameRevision && src.size >= previous.size &&
		(prior.StepCount == nil || current.StepCount != nil && *current.StepCount >= *prior.StepCount) &&
		laterAntigravityTime(current.SummaryAt, prior.SummaryAt) == current.SummaryAt {
		checkpoint.Cursor, checkpoint.Prefix, priorMax = previous.cursor, previous.prefixHash, *prior.MaxStep
	}
	readCtx := ctx
	if readset.Enabled {
		readCtx = readset.With(ctx, "session", observation.Path, readset.SessionReason(src.rebuild, found, previous.parserVersion != sourceParserVersion(src.client), checkpoint.Cursor))
	}
	result, capture, maxStep, modelInSuffix, err := readAntigravitySession(readCtx, observation, checkpoint, priorMax, coordinator)
	if err != nil {
		return sourceUpdate{}, false, ingest.SourceFailure(observation, err)
	}
	if _, err = capture.Recognize(observation, ingest.DomainSession); err != nil {
		return sourceUpdate{}, false, err
	}
	if (found || src.rebuild) && !capture.Append && capture.Undecided() {
		// The rewritten log holds no native record yet. Keep the published
		// index and its proof until the log can be recognized.
		validate := capture.Validate
		update.publication, update.undecided = nil, true
		update.validateRollout = func() error { return ingest.SourceFailure(observation, validate()) }
		update.state.cursor = capture.Cursor
		return update, true, nil
	}
	if p := update.publication; p != nil {
		p.change = capture.ProofChange
		if capture.ProofPeer == nil {
			p.candidate = nil
		}
		if p.change.Action == ingest.AntigravityProofBorrow && p.candidate.Lender() == nil {
			return sourceUpdate{}, false, p.unavailable()
		}
		if src.rebuild && p.change.Action == ingest.AntigravityProofPublish {
			p.change.Action = ingest.AntigravityProofSessionRebuild
		}
	}
	if capture.Append && prior.TitleMatched {
		// A preview matched by the suffix cannot displace the title proved by the prefix.
		result.aiTitle = cleanTitle(summary.Title)
	}
	current.MaxStep = &maxStep
	current.TitleMatched = result.aiTitle != "" && result.aiTitle == cleanTitle(summary.Title)
	update.sameGeneration = capture.Append || sameIdentity && (prior.CursorKey == "" || prior.CursorKey == current.CursorKey)
	if capture.ProofChange.Action == ingest.AntigravityProofBorrow {
		// The replacement cannot inherit even the old birth aliases.
		update.sameGeneration = false
	}
	current.CursorKey = capture.CursorKey
	if (capture.RetryGenerations || capture.MissingGenerations) && !capture.Conflict &&
		!capture.Append && capture.PreservedPrefix &&
		!modelInSuffix {
		var priorModel string
		err := executor.QueryRowContext(ctx, `SELECT model FROM session_metadata
WHERE source_path=? AND client=? AND session_id=?`, src.path, ingest.Antigravity, summary.ID).Scan(&priorModel)
		if err != nil && err != sql.ErrNoRows {
			return sourceUpdate{}, false, err
		}
		if ingest.AntigravityModelName(priorModel) != "" {
			result.Model = priorModel
		}
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		return sourceUpdate{}, false, err
	}
	update.appendOnly = capture.Append
	validate := capture.Validate
	update.validateRollout = func() error { return ingest.SourceFailure(observation, validate()) }
	update.writeState = true
	update.state = sourceState{
		path: src.path, identity: src.identity, cursor: capture.Cursor, prefixHash: capture.Prefix,
		size: src.size, modifiedAt: src.modifiedAt, changedAt: src.changedAt, priority: int64(src.priority),
		parserVersion: revision, partial: []byte{}, parserContext: string(encoded),
	}
	update.results = []Result{result}
	return update, true, nil
}

func readAntigravitySession(ctx context.Context, observation ingest.Source, checkpoint ingest.AntigravityCheckpoint, priorMax int64, coordinator *ingest.Coordinator) (Result, ingest.AntigravityCapture, int64, bool, error) {
	summary := observation.Native.Summary
	result := Result{Metadata: Metadata{
		Client: ingest.Antigravity, SessionID: summary.ID, SourcePath: observation.Path, Project: summary.Project,
		LastAt: laterAntigravityTime(summary.ModifiedAt, summary.UserInputAt), parentID: summary.ParentID,
	}}
	seen := make(map[int64]bool)
	modelStep, modelOffset := noAntigravityStep, int64(-1)
	maxStep := noAntigravityStep
	overlaps := false
	capture, err := coordinator.ResumeAntigravity(ctx, observation, checkpoint, nil, func(r ingest.AntigravityRecord) {
		if summary.BrainUpdate && r.Kind == "USER_INPUT" {
			result.facts |= FactAntigravityUserInput
		}
		if r.Kind != "USER_INPUT" && r.Kind != "PLANNER_RESPONSE" {
			return
		}
		step := *r.Step
		if seen[step] {
			if step > modelStep && ingest.AntigravityModelName(r.Model) != "" {
				result.Model, modelStep, modelOffset = r.Model, step, r.Offset
			}
			return
		}
		seen[step] = true
		maxStep = max(maxStep, *r.Step)
		overlaps = overlaps || *r.Step <= priorMax
		result.FirstAt = pickAntigravityTime(result.FirstAt, r.At, time.Time.Before)
		result.LastAt = laterAntigravityTime(result.LastAt, r.At)
		if r.Model != "" {
			result.Model = r.Model
			if ingest.AntigravityModelName(r.Model) != "" {
				modelStep, modelOffset = step, r.Offset
			}
		}
		kind := "user_prompt"
		if r.Kind == "PLANNER_RESPONSE" {
			kind = "assistant_final"
		}
		document, err := ApprovedDocument(ingest.Antigravity, summary.ID, kind, r.Text)
		if err != nil {
			return
		}
		document.EventAt = r.At
		result.Documents = append(result.Documents, document)
		// A summary display string is used only if a visible source proves it.
		if title := strings.TrimSpace(summary.Title); title != "" && strings.HasPrefix(document.Text, title) {
			result.aiTitle = cleanTitle(title)
		} else if preview := strings.TrimSpace(summary.Preview); result.aiTitle == "" && preview != "" && strings.HasPrefix(document.Text, preview) {
			result.aiTitle = cleanTitle(preview)
		}
	})
	if err == nil && capture.Append {
		if overlaps {
			// Only a full read can distinguish an earlier unseen step from a
			// replay and preserve the first occurrence. Offset zero forces it.
			checkpoint.Cursor, checkpoint.Prefix = 0, ""
			return readAntigravitySession(ctx, observation, checkpoint, noAntigravityStep, coordinator)
		}
		maxStep = max(maxStep, priorMax)
	}
	if err == nil && summary.BrainUpdate && capture.Cursor > 0 {
		result.facts |= FactAntigravityBrainUpdate
	}
	return result, capture, maxStep, modelOffset >= checkpoint.CommittedCursor, err
}

func laterAntigravityTime(a, b string) string {
	return pickAntigravityTime(a, b, time.Time.After)
}

func pickAntigravityTime(a, b string, prefer func(time.Time, time.Time) bool) string {
	aTime, aErr := time.Parse(time.RFC3339Nano, a)
	bTime, bErr := time.Parse(time.RFC3339Nano, b)
	if aErr != nil && bErr != nil {
		return ""
	}
	if bErr == nil && (aErr != nil || prefer(bTime, aTime)) {
		return b
	}
	return a
}

// DeleteAntigravitySourceWithRound retires one confirmed removal under the
// same guard as publication. The usage domain owns its separate transaction.
func DeleteAntigravitySourceWithRound(ctx context.Context, db *sql.DB, path string, proof *ingest.AntigravityDeletionProof, round *store.AntigravityProofRound) (documents, removed int, gone bool, err error) {
	w := sessionWriter{ctx: ctx, db: db, round: round}
	defer w.abort()
	for attempt := 0; ; attempt++ {
		if !proof.Gone(path) {
			return 0, 0, false, ctx.Err()
		}
		if err = w.begin(); err != nil {
			return 0, 0, false, err
		}
		if w.unverified() {
			// Left for a round that can prove its connection.
			return 0, 0, false, nil
		}
		err = w.mark(path)
		if attempt == 0 && errors.Is(err, store.ErrAntigravityProofBusy) {
			w.abort()
			awaitProof(round, ctx, path)
			continue
		}
		if err != nil {
			return 0, 0, false, err
		}
		documents, removed, err = DeleteAntigravitySource(ctx, w.tx, path)
		if err != nil {
			return 0, 0, false, err
		}
		if !proof.Gone(path) {
			return 0, 0, false, ctx.Err()
		}
		if err = w.commit(); err != nil {
			return 0, 0, false, err
		}
		return documents, removed, true, nil
	}
}

// DeleteAntigravitySource stages a previously indexed logical source's removal
// in the caller's transaction and preserves the visible-document delta.
func DeleteAntigravitySource(ctx context.Context, tx *sql.Tx, path string) (int, int, error) {
	changed := map[string]bool{path: true}
	keys, err := affectedSessionKeys(ctx, tx, changed)
	if err != nil {
		return 0, 0, err
	}
	before, err := visibleDocumentsFiltered(ctx, tx, keys, nil)
	if err != nil {
		return 0, 0, err
	}
	if err := deleteSources(ctx, tx, []string{path}); err != nil {
		return 0, 0, err
	}
	return affectedViewChanges(ctx, tx, changed, keys, before)
}
