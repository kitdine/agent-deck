package session

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
)

// unchangedSources proves the entire discovered source set against committed
// checkpoints in one query. Without any index writes there can be no document
// delta, so the caller need not materialize two copies of the full FTS view.
// Unknown change times and incomplete legacy checkpoints always fall back.
func unchangedSources(ctx context.Context, db *sql.DB, paths []source) (bool, error) {
	return unchangedSourceSet(ctx, db, paths, true)
}

func unchangedSourceSet(ctx context.Context, db *sql.DB, paths []source, fullSet bool) (bool, error) {
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name IN ('session_sources','session_metadata','session_documents')`).Scan(&tables); err != nil {
		return false, err
	}
	if tables != 3 {
		return false, nil
	}
	anchors, err := matchingCheckpoints(ctx, db, paths, fullSet, nil)
	if err != nil || anchors == nil || len(anchors) != len(paths) {
		return false, err
	}
	// Validate the same observation again after the registry read. Never bless
	// a checkpoint using source metadata from before an intervening mutation.
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		current, err := unchangedObservationCurrent(src, anchors[filepath.Clean(src.path)])
		if err != nil {
			return false, ingest.SourceFailure(src.observed(), err)
		}
		if !current {
			return false, nil
		}
	}
	return true, nil
}

// SourcePlan partitions a complete session inventory by stored path.
// Reusable is a provisional file proof only. Replay dependencies may override
// it and coverage must revalidate it under the writer. NeedsScan includes
// native and compressed work, not just shared streams. Unobserved is a diff,
// never permission to remove a projection. Pass UnreadablePaths to every batch.
// Deferred can be keyed by an unreadable directory as well as a source.
// FactRepairs is independent of reindexing. Candidates include sources that
// exhausted their retries, so a nonempty set need not imply work this round.
type SourcePlan struct {
	Reusable        map[string]bool
	NeedsScan       map[string]bool
	Deferred        map[string]error
	Unobserved      map[string]bool
	UnreadablePaths map[string]bool
	FactRepairs     map[string]bool
}

// PlanSources uses only the supplied capture (nil means empty) and one view of
// the session index. Release the view before checking file generations.
func PlanSources(ctx context.Context, db *sql.DB, home string, captured []ingest.Source) (SourcePlan, error) {
	if captured == nil {
		captured = []ingest.Source{}
	}
	unreadable := UnreadableSourcePaths(captured)
	paths, err := sessionSourcesWithUnreadablePaths(home, captured, unreadable)
	if err != nil {
		return SourcePlan{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SourcePlan{}, err
	}
	defer tx.Rollback()
	missing := make(map[string]bool)
	anchors, err := matchingCheckpoints(ctx, tx, paths, true, missing)
	if err != nil {
		return SourcePlan{}, err
	}
	repairs, err := factRepairPaths(ctx, tx)
	if err != nil {
		return SourcePlan{}, err
	}
	if err = tx.Commit(); err != nil {
		return SourcePlan{}, err
	}
	plan := SourcePlan{
		Reusable: make(map[string]bool), NeedsScan: make(map[string]bool), Deferred: make(map[string]error),
		Unobserved: missing, UnreadablePaths: unreadable, FactRepairs: repairs,
	}
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return SourcePlan{}, err
		}
		path := src.path
		if src.readError != nil {
			plan.Deferred[path] = ingest.SourceFailure(src.observed(), src.readError)
			continue
		}
		if anchor, ok := anchors[filepath.Clean(path)]; ok {
			current, err := unchangedObservationCurrent(src, anchor)
			if err != nil {
				plan.Deferred[path] = ingest.SourceFailure(src.observed(), err)
				continue
			}
			if current {
				plan.Reusable[path] = true
				continue
			}
		}
		plan.NeedsScan[path] = true
	}
	return plan, nil
}

// A nil missing set asks only for an all-or-nothing proof. Keep the
// fast path's early exit on the first mismatch, including an extra row.
func matchingCheckpoints(ctx context.Context, db sessionExecutor, paths []source, fullSet bool, missing map[string]bool) (map[string]string, error) {
	expected := make(map[string]source, len(paths))
	for _, src := range paths {
		expected[filepath.Clean(src.path)] = src
	}
	anchors := make(map[string]string, len(paths))

	owned, err := logicalSessionOwnedColumn(ctx, db, "s")
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT source_path,identity,size,cursor,modified_at,changed_at,prefix_hash,priority,parser_version,parser_context,`+owned+` FROM session_sources s`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var state sourceState
		var logical bool
		if err := rows.Scan(&state.path, &state.identity, &state.size, &state.cursor, &state.modifiedAt, &state.changedAt, &state.prefixHash, &state.priority, &state.parserVersion, &state.parserContext, &logical); err != nil {
			return nil, err
		}
		src, found := expected[state.path]
		if !found {
			// Projections of OTel and database sources name no file.
			if fullSet && !IsTelemetrySource(state.path) && !logical {
				if missing == nil {
					return nil, nil
				}
				missing[state.path] = true
			}
			continue
		}
		matches := observedUnchanged(src, state, state.path)
		if matches && src.native != nil {
			// The all-or-nothing coverage shortcut still requires a complete
			// native cursor. Only the per-source plan can reuse a torn tail.
			if missing == nil && state.cursor != src.size {
				return nil, nil
			}
			native, known := antigravityContext(state.parserContext)
			matches = known && native.CursorKey == src.native.SessionCursorKey(native.CursorKey)
		}
		if matches {
			anchors[state.path] = state.prefixHash
		} else if missing == nil {
			return nil, nil
		}
	}
	return anchors, rows.Err()
}

// unchangedObservationCurrent reports whether src's captured observation is
// still the file's current generation, the only state in which metadata and
// the committed checkpoint vouch for the whole captured range. Growth after
// discovery that keeps the bounded anchor is not a failure, but the anchor
// cannot vouch for the captured bytes after it, so the caller leaves the set
// to per-source planning or the normal scan instead of committing coverage.
func unchangedObservationCurrent(src source, storedAnchor string) (bool, error) {
	if !ingest.CompressedIdentity(src.identity) && ingest.Validate(src.observed()) == nil {
		return true, nil
	}
	if err := validateUnchangedObservation(src, storedAnchor); err != nil {
		return false, err
	}
	return ingest.CompressedIdentity(src.identity), nil
}

// PreparedSourcesUnchanged proves a full captured inventory without touching
// FTS projections or reading unchanged source bodies.
func PreparedSourcesUnchanged(ctx context.Context, db *sql.DB, home string, sources []ingest.Source) (bool, error) {
	paths, err := sessionSources(home, sources)
	if err != nil {
		return false, err
	}
	return unchangedSources(ctx, db, paths)
}

func validateUnchangedObservation(src source, storedAnchor string) error {
	if src.native != nil || ingest.CompressedIdentity(src.identity) {
		if err := ingest.Validate(src.observed()); err != nil {
			return ingest.SourceFailure(src.observed(), err)
		}
		return nil
	}
	info, err := os.Stat(src.path)
	if err != nil {
		return err
	}
	observed := ingest.Source{Path: src.path, Identity: src.identity, Size: src.size,
		ModifiedAt: src.modifiedAt, ChangedAt: src.changedAt, Stable: src.stable}
	if info.Size() == src.size {
		return ingest.Validate(observed)
	}
	if err = ingest.ValidateCapturedRange(observed, src.size); err != nil {
		return err
	}
	anchor, err := prefixHashWithMetrics(src.path, src.size, src.metrics)
	if err != nil {
		return err
	}
	if expected, _, _ := ingest.UnpackPrefix(storedAnchor); anchor != expected {
		return ingest.ErrSourceChanged
	}
	return nil
}

// validateAcceptedRange proves that every byte state accepted is still the
// file's content: the stored whole-prefix digest over the complete records,
// and the stored partial record after them. A checkpoint without a whole
// digest, such as a legacy or non-Codex source, cannot prove it, so the
// caller must not reuse the observation.
func validateAcceptedRange(ctx context.Context, path string, state sourceState, metrics *ingest.Metrics) error {
	_, encoded, _ := ingest.UnpackPrefix(state.prefixHash)
	stored, _, _ := strings.Cut(encoded, ".")
	complete := state.cursor - int64(len(state.partial))
	if stored == "" {
		return errAcceptedRangeUnprovable
	}
	if complete < 0 {
		return ingest.ErrSourceChanged
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	digest, err := ingest.ExtendPrefixWithMetrics(ctx, readset.At(file, "session", path, "unchanged_digest"), 0, complete, "", metrics)
	if err != nil {
		return err
	}
	if observed, _, _ := strings.Cut(digest, "."); observed != stored {
		return ingest.ErrSourceChanged
	}
	if len(state.partial) == 0 {
		return nil
	}
	partial := make([]byte, len(state.partial))
	tail := readset.Reader(io.NewSectionReader(file, complete, int64(len(partial))), "session", path, "prefix_verify", "partial_tail")
	if _, err = io.ReadFull(metrics.MeasureRead(tail, ingest.ReadVerification), partial); err != nil {
		return ingest.ErrSourceChanged
	}
	if !bytes.Equal(partial, state.partial) {
		return ingest.ErrSourceChanged
	}
	return nil
}

// errUnchangedSetChanged reports that a source of a proven unchanged set no
// longer matched its observation once the writer was reserved. The set's
// coverage is not confirmed; the caller hands every source to the normal scan.
var errUnchangedSetChanged = fmt.Errorf("%w: unchanged set changed before publication", ingest.ErrSourceChanged)

// errAcceptedRangeUnprovable reports a checkpoint without a whole accepted
// digest, such as a plain Claude or legacy one. Its accepted bytes are not
// known to be intact; a bounded caller rebuilds them from the captured range.
var errAcceptedRangeUnprovable = fmt.Errorf("%w: checkpoint has no whole accepted digest", ingest.ErrSourceChanged)

// errRangeProofStale reports that the generation which held a bounded
// update's range changed before the writer was reserved.
var errRangeProofStale = fmt.Errorf("%w: captured range proof is stale", ingest.ErrSourceChanged)

// unchangedSetCurrent re-checks, with one stat per source, that each captured
// observation is still the file's current generation.
func unchangedSetCurrent(ctx context.Context, sources []source) error {
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ingest.Validate(src.observed()) != nil {
			return errUnchangedSetChanged
		}
	}
	return nil
}

// observedFile is the file observation info records for src.
func observedFile(src source, path, identity string, info os.FileInfo, changedAt int64, stable bool) ingest.Source {
	return ingest.Source{Client: src.client, Path: path, Priority: src.priority, Identity: identity,
		Size: info.Size(), ModifiedAt: info.ModTime().UnixNano(), ChangedAt: changedAt, Stable: stable}
}

// capturedProjectionMatches replays [0,cursor) of a checkpoint without a
// whole digest and reports whether the committed projection of its source is
// exactly what those bytes yield: every session's documents in order, the
// parsed metadata of every session, and the partial record. Only then can the
// coverage be confirmed without rewriting it. The proof binds the replayed
// bytes to generation; any difference leaves the source to a bounded rebuild.
func capturedProjectionMatches(ctx context.Context, executor sessionExecutor, client string, state sourceState, generation ingest.Source, metrics *ingest.Metrics) (bool, ingest.RangeProof, error) {
	var meta Metadata
	// The replay only proves the accepted range, so it is verification I/O.
	results, partial, proof, err := parseCapturedRangeAs(readset.With(ctx, "session", generation.Path, readset.Why(true, false, false, false, 0)), client, generation, 0, state.cursor, nil, &meta, metrics, ingest.ReadVerification)
	if err != nil {
		return false, ingest.RangeProof{}, err
	}
	if !bytes.Equal(partial, state.partial) {
		return false, proof, nil
	}
	type key struct{ client, session string }
	type parsed struct {
		project, model, firstAt, lastAt, parentID, customTitle, aiTitle string
		facts                                                           RecordFacts
	}
	const fileFacts = FactModelCall | FactLocalCommand | FactPrompt | FactGuardian | FactSDKEntry | FactOtherEntry
	wantDocs := map[key][]Document{}
	wantMeta := map[key]parsed{}
	for _, r := range results {
		r.SourcePath = state.path
		skip, err := excluded(ctx, executor, r.Metadata)
		if err != nil {
			return false, proof, err
		}
		if skip {
			continue
		}
		k := key{r.Client, r.SessionID}
		if len(r.Documents) > 0 {
			wantDocs[k] = r.Documents
		}
		wantMeta[k] = parsed{r.Project, r.Model, r.FirstAt, r.LastAt, r.parentID, r.customTitle, r.aiTitle, r.facts & fileFacts}
	}
	gotDocs := map[key][]Document{}
	rows, err := executor.QueryContext(ctx, `SELECT client,session_id,event_at,kind,text FROM session_documents WHERE source_path=? ORDER BY rowid`, state.path)
	if err != nil {
		return false, proof, err
	}
	for rows.Next() {
		var d Document
		if err = rows.Scan(&d.Client, &d.SessionID, &d.EventAt, &d.Kind, &d.Text); err != nil {
			rows.Close()
			return false, proof, err
		}
		k := key{d.Client, d.SessionID}
		gotDocs[k] = append(gotDocs[k], d)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, proof, err
	}
	if len(gotDocs) != len(wantDocs) {
		return false, proof, nil
	}
	for k, want := range wantDocs {
		got := gotDocs[k]
		if len(got) != len(want) {
			return false, proof, nil
		}
		for i := range want {
			if got[i].Client != want[i].Client || got[i].SessionID != want[i].SessionID || got[i].EventAt != want[i].EventAt || got[i].Kind != want[i].Kind || got[i].Text != want[i].Text {
				return false, proof, nil
			}
		}
	}
	gotMeta := map[key]parsed{}
	metaRows, err := executor.QueryContext(ctx, `SELECT client,session_id,project,model,first_at,last_at,parent_id,custom_title,ai_title,record_facts FROM session_metadata WHERE source_path=?`, state.path)
	if err != nil {
		return false, proof, err
	}
	for metaRows.Next() {
		var k key
		var m parsed
		if err = metaRows.Scan(&k.client, &k.session, &m.project, &m.model, &m.firstAt, &m.lastAt, &m.parentID, &m.customTitle, &m.aiTitle, &m.facts); err != nil {
			metaRows.Close()
			return false, proof, err
		}
		gotMeta[k] = m
	}
	if err = errors.Join(metaRows.Err(), metaRows.Close()); err != nil {
		return false, proof, err
	}
	if len(gotMeta) != len(wantMeta) {
		return false, proof, nil
	}
	for k, want := range wantMeta {
		got, ok := gotMeta[k]
		// Rows with incomplete facts remain eligible for fact repair.
		if got.facts&FactsComplete == 0 {
			got.facts = want.facts
		}
		got.facts &= fileFacts
		if !ok || got != want {
			return false, proof, nil
		}
	}
	return true, proof, nil
}
