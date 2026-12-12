package desktop

import (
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
	"path/filepath"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	derivedSnapshotCacheFilename = "desktop-derived-cache.json"
	derivedSnapshotCacheVersion  = 1
	// derivedSnapshotCacheAlgorithmVersion changes when the same inputs
	// produce a different payload. Version 4 carries the tree warnings that
	// earlier payloads omitted, such as session_tree_response_conflict.
	derivedSnapshotCacheAlgorithmVersion = 4
	derivedSnapshotCacheMaxBytes         = 8 << 20
	derivedSnapshotCacheLockWait         = time.Second
)

var ErrDerivedSnapshotCacheChanged = errors.New("derived snapshot cache inputs changed during publication")
var ErrDerivedSnapshotCacheTooLarge = errors.New("derived snapshot cache exceeds size limit")
var beforeDerivedSnapshotCacheGenerationRecheck = func(*store.Store) {}

type derivedSnapshotCacheHeader struct {
	Inputs               *desktopInputs `json:"inputs,omitempty"`
	Version              int            `json:"version"`
	AlgorithmVersion     int            `json:"algorithm_version"`
	WireVersion          int            `json:"wire_version"`
	DatabaseIdentity     string         `json:"database_identity"`
	SchemaVersion        int            `json:"schema_version"`
	UsageParserVersion   int            `json:"usage_parser_version"`
	CompiledPricing      string         `json:"compiled_pricing"`
	SessionParserVersion int            `json:"session_parser_version"`
	TreeIndex            string         `json:"tree_index"`
	Epoch                int64          `json:"epoch"`
	Revision             int64          `json:"revision"`
	Timezone             string         `json:"timezone"`
	WindowStart          string         `json:"window_start"`
	WindowEnd            string         `json:"window_end"`
	CreatedAt            string         `json:"created_at"`
	ValidUntil           string         `json:"valid_until"`
}

// desktopInputs never enters a public snapshot. Capture each domain's
// coverage with its generation, including inventory changes which do not
// touch a serving trigger. The tree digest permits an unrelated session
// update to leave a today-only publication readable.
type desktopInputs struct {
	Generation      store.ServingGeneration
	Usage           usage.PresentationDependencies
	SessionCoverage store.SourceCoverage
	SessionState    string
	SessionTree     string
	SessionParser   int
	TreeParser      int
}

func (s Service) desktopInputs(ctx context.Context, core *store.Store) (*desktopInputs, error) {
	u, err := usage.ReadPresentationDependencies(ctx, core)
	if err != nil {
		return nil, err
	}
	d := &desktopInputs{Usage: u, SessionParser: session.ParserVersion, TreeParser: session.CodexTreeParserVersion}
	sessions, err := store.OpenSessionsReadOnly(ctx, s.StateRoot)
	if err != nil {
		if _, statErr := os.Lstat(filepath.Join(s.StateRoot, "sessions.sqlite3")); errors.Is(statErr, os.ErrNotExist) {
			d.Generation = store.ServingGeneration{CoreEpoch: u.Generation.Epoch, CoreSchema: u.Generation.SchemaVersion, UsageRevision: u.UsageRevision}
			d.SessionCoverage.State = "unknown"
			return d, nil
		}
		return nil, err
	}
	defer sessions.Close()
	tx, err := sessions.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var epoch, revision int64
	var schema int
	if err = tx.QueryRowContext(ctx, `SELECT e.epoch,g.revision,g.schema_version FROM session_index_generation e
JOIN serving_generation g USING(singleton) WHERE e.singleton=1`).Scan(&epoch, &revision, &schema); err != nil {
		return nil, err
	}
	if d.SessionCoverage, err = sessions.ReadSourceCoverageTx(ctx, tx); err != nil {
		return nil, err
	}
	if d.SessionState, err = usage.InventoryHeadState(ctx, tx, d.SessionCoverage); err != nil {
		return nil, err
	}
	if d.SessionTree, err = sessionTreeDigest(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	g, err := store.VerifyServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return nil, err
	}
	if g.CoreEpoch != u.Generation.Epoch || g.CoreSchema != u.Generation.SchemaVersion || g.UsageRevision != u.UsageRevision ||
		g.SessionEpoch != epoch || g.SessionRevision != revision || g.SessionSchema != schema {
		return nil, ErrServingChanged
	}
	d.Generation = g
	return d, nil
}

func sessionTreeDigest(ctx context.Context, tx *sql.Tx) (string, error) {
	// ReadIndexSnapshot supports old indexes without one or both tree
	// columns. Their revision must match exactly: no digest means we
	// cannot prove a later session update left the tree unchanged.
	var haveTree bool
	if err := tx.QueryRowContext(ctx, `SELECT count(*)=2 FROM pragma_table_info('session_metadata')
WHERE name IN ('record_facts','parent_id')`).Scan(&haveTree); err != nil || !haveTree {
		return "", err
	}
	// These are the Codex indexTreeEvidence inputs of ReadIndexSnapshot.
	rows, err := tx.QueryContext(ctx, `SELECT m.session_id,m.source_path,s.identity,s.prefix_hash,m.record_facts,m.parent_id
FROM session_metadata m JOIN session_sources s USING(source_path)
WHERE m.client='codex' ORDER BY m.session_id,m.source_path`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var id, path, identity, prefix, parent string
		var facts int64
		if err := rows.Scan(&id, &path, &identity, &prefix, &facts, &parent); err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%q:%q:%q:%q:%d:%q\n", id, path, identity, prefix, facts, parent)
	}
	return hex.EncodeToString(h.Sum(nil)), rows.Err()
}

func sameDesktopInputs(a, b *desktopInputs) bool {
	return a == b || a != nil && b != nil && *a == *b
}

type derivedSnapshotPriceAvailability struct {
	Validated          bool `json:"validated"`
	PricingComplete    bool `json:"pricing_complete"`
	UnpricedComponents int  `json:"unpriced_components"`
}

// Provider, session, health, credentials, and source material
// remain live inputs to each desktop snapshot.
type derivedSnapshotCachePayload struct {
	Pricing           *usage.PricingPresentation       `json:"pricing,omitempty"`
	Presentation      usage.PresentationReport         `json:"presentation"`
	Summary           usage.Summary                    `json:"summary"`
	WorkSignals       WorkSignalsSnapshot              `json:"work_signals"`
	ScopedSignals     *selectedWorkSignals             `json:"scoped_signals,omitempty"`
	PriceAvailability derivedSnapshotPriceAvailability `json:"price_availability"`
}

type derivedSnapshotCacheDocument struct {
	Header   derivedSnapshotCacheHeader  `json:"header"`
	Payload  derivedSnapshotCachePayload `json:"payload"`
	Checksum string                      `json:"checksum"`
}

type derivedSnapshotCacheUnsigned struct {
	Header  derivedSnapshotCacheHeader  `json:"header"`
	Payload derivedSnapshotCachePayload `json:"payload"`
}

func (s Service) derivedSnapshotCachePath() string {
	return filepath.Join(s.StateRoot, derivedSnapshotCacheFilename)
}

func (s Service) derivedSnapshotPayload(ctx context.Context, core *store.Store, now time.Time) (derivedSnapshotCachePayload, error) {
	service := usage.New(core, s.Home)
	service.Now = func() time.Time { return now }
	presentation, err := service.ProjectedPresentation(ctx, now, s.location())
	if err != nil {
		return derivedSnapshotCachePayload{}, err
	}
	workSignals, err := s.workSignalsSnapshotWithProjection(ctx, core, now, true)
	if err != nil {
		return derivedSnapshotCachePayload{}, err
	}
	return derivedPayload(presentation, workSignals), nil
}

func derivedPayload(presentation usage.PresentationReport, workSignals WorkSignalsSnapshot) derivedSnapshotCachePayload {
	return derivedSnapshotCachePayload{
		Presentation: presentation,
		Pricing:      presentation.RequestPricing,
		Summary:      presentation.Summary,
		WorkSignals:  workSignals,
		PriceAvailability: derivedSnapshotPriceAvailability{
			Validated:          true,
			PricingComplete:    len(presentation.Summary.Unpriced) == 0,
			UnpricedComponents: len(presentation.Summary.Unpriced),
		},
	}
}

func (s Service) applyDerivedSnapshotPayload(now time.Time, result *Result, payload derivedSnapshotCachePayload) {
	from, to := localDay(now, s.location())
	presentation := payload.Presentation
	presentation.Summary = payload.Summary
	presentation.RequestPricing = payload.Pricing
	usageSnapshot := usageSnapshot(payload.Summary, from, to)
	usageSnapshot.Presentation = presentation
	result.Snapshot.Usage = usageSnapshot
	result.Snapshot.Pricing = payload.Pricing
	result.Snapshot.Sessions.WorkSignals = payload.WorkSignals
}

func (s Service) derivedSnapshotCacheHeader(ctx context.Context, core *store.Store, generation store.DerivedSnapshotGeneration, now time.Time, wireVersion int) (derivedSnapshotCacheHeader, error) {
	identity, err := derivedSnapshotDatabaseIdentity(filepath.Join(s.StateRoot, "agentdeck.sqlite3"))
	if err != nil {
		return derivedSnapshotCacheHeader{}, err
	}
	location := s.location()
	from, to := localDay(now, location)
	validUntil, err := nextDerivedSnapshotValidityBoundary(ctx, core, now, location, to)
	if err != nil {
		return derivedSnapshotCacheHeader{}, err
	}
	compiledPricing, err := usage.CompiledPricingVersion()
	if err != nil {
		return derivedSnapshotCacheHeader{}, err
	}
	treeIndex, err := s.derivedSnapshotTreeIndex(ctx)
	if err != nil {
		return derivedSnapshotCacheHeader{}, err
	}
	return derivedSnapshotCacheHeader{
		CompiledPricing:      compiledPricing,
		Version:              derivedSnapshotCacheVersion,
		AlgorithmVersion:     derivedSnapshotCacheAlgorithmVersion,
		WireVersion:          wireVersion,
		DatabaseIdentity:     identity,
		SchemaVersion:        generation.SchemaVersion,
		UsageParserVersion:   usage.ParserVersion,
		SessionParserVersion: session.ParserVersion,
		TreeIndex:            treeIndex,
		Epoch:                generation.Epoch,
		Revision:             generation.Revision,
		Timezone:             location.String(),
		WindowStart:          from.UTC().Format(time.RFC3339Nano),
		WindowEnd:            to.UTC().Format(time.RFC3339Nano),
		CreatedAt:            now.UTC().Format(time.RFC3339Nano),
		ValidUntil:           validUntil.UTC().Format(time.RFC3339Nano),
	}, nil
}

// Root counts in the existing usage presentation also depend on the index.
// An absent index has a deliberate core-only value. An unreadable index
// cannot validate a reusable cache entry.
func (s Service) derivedSnapshotTreeIndex(ctx context.Context) (string, error) {
	_, err := os.Lstat(filepath.Join(s.StateRoot, "sessions.sqlite3"))
	if errors.Is(err, os.ErrNotExist) {
		return "absent", nil
	}
	if err != nil {
		return "", err
	}
	generation, err := store.VerifyServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", generation.SessionEpoch, generation.SessionRevision), nil
}

func derivedSnapshotDatabaseIdentity(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	identity, _, stable := ingest.FileGeneration(info)
	if !stable {
		return "", errors.New("unsupported derived cache database identity")
	}
	return identity, nil
}

func nextDerivedSnapshotValidityBoundary(ctx context.Context, core *store.Store, now time.Time, location *time.Location, nextDay time.Time) (time.Time, error) {
	local := now.In(location)
	nextHour := time.Date(local.Year(), local.Month(), local.Day(), local.Hour()+1, 0, 0, 0, location)
	validUntil := nextHour
	if nextDay.Before(validUntil) {
		validUntil = nextDay
	}
	rows, err := core.DB.QueryContext(ctx, `SELECT effective_from FROM price_catalogs UNION SELECT effective_from FROM model_prices`)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return time.Time{}, err
		}
		effective, parseErr := parseDerivedSnapshotPriceBoundary(raw)
		if parseErr != nil {
			return time.Time{}, parseErr
		}
		if effective.After(now) && effective.Before(validUntil) {
			validUntil = effective
		}
	}
	return validUntil, rows.Err()
}

func parseDerivedSnapshotPriceBoundary(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid price effective boundary %q", raw)
}

func (s Service) loadDerivedSnapshotCache(ctx context.Context, core *store.Store, now time.Time, wireVersion int) (derivedSnapshotCachePayload, bool) {
	return s.loadDerivedSnapshotFor(ctx, core, now, wireVersion, nil)
}

func (s Service) loadDerivedSnapshotFor(ctx context.Context, core *store.Store, now time.Time, wireVersion int, inputs *desktopInputs) (derivedSnapshotCachePayload, bool) {
	document, err := readDerivedSnapshotCache(s.derivedSnapshotCachePath())
	if err != nil {
		return derivedSnapshotCachePayload{}, false
	}
	generation, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil || generation.Dirty {
		return derivedSnapshotCachePayload{}, false
	}
	header, err := s.derivedSnapshotCacheHeader(ctx, core, generation, now, wireVersion)
	header.Inputs = inputs
	if err != nil || !derivedSnapshotCacheHeaderMatches(document.Header, header, now) || !validDerivedSnapshotCachePayload(document.Payload) {
		return derivedSnapshotCachePayload{}, false
	}
	if valid, err := document.Payload.Pricing.ValidAt(now); err != nil || !valid {
		return derivedSnapshotCachePayload{}, false
	}
	// Recheck after the bounded cache read so a writer cannot make a stale hit
	// appear current merely because it committed during validation.
	after, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil || after.Dirty || after.Epoch != generation.Epoch || after.Revision != generation.Revision {
		return derivedSnapshotCachePayload{}, false
	}
	if actual, err := s.derivedSnapshotTreeIndex(ctx); err != nil || actual != header.TreeIndex {
		return derivedSnapshotCachePayload{}, false
	}
	return document.Payload, true
}

func derivedSnapshotCacheHeaderMatches(actual, expected derivedSnapshotCacheHeader, now time.Time) bool {
	if actual.TreeIndex != expected.TreeIndex || !sameDesktopInputs(actual.Inputs, expected.Inputs) {
		return false
	}
	if actual.Version != expected.Version || actual.AlgorithmVersion != expected.AlgorithmVersion || actual.WireVersion != expected.WireVersion || actual.DatabaseIdentity != expected.DatabaseIdentity || actual.SchemaVersion != expected.SchemaVersion || actual.UsageParserVersion != expected.UsageParserVersion || actual.CompiledPricing != expected.CompiledPricing || actual.SessionParserVersion != expected.SessionParserVersion || actual.Epoch != expected.Epoch || actual.Revision != expected.Revision || actual.Timezone != expected.Timezone || actual.WindowStart != expected.WindowStart || actual.WindowEnd != expected.WindowEnd {
		return false
	}
	created, err := time.Parse(time.RFC3339Nano, actual.CreatedAt)
	if err != nil || now.Before(created) {
		return false
	}
	validUntil, err := time.Parse(time.RFC3339Nano, actual.ValidUntil)
	return err == nil && now.Before(validUntil)
}

func validDerivedSnapshotCachePayload(payload derivedSnapshotCachePayload) bool {
	return payload.PriceAvailability.Validated && payload.Presentation.Available && payload.Summary.Tokens != nil && payload.Summary.Counts != nil && payload.Summary.AttributionReasons != nil && payload.WorkSignals.Activity.Items != nil && payload.WorkSignals.Workflow.Items != nil && payload.WorkSignals.Tooling.Items != nil
}

func readDerivedSnapshotCache(path string) (derivedSnapshotCacheDocument, error) {
	directory, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return derivedSnapshotCacheDocument{}, err
	}
	if !directory.IsDir() || directory.Mode().Perm() != platform.DirectoryMode {
		return derivedSnapshotCacheDocument{}, errors.New("invalid derived snapshot cache directory")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return derivedSnapshotCacheDocument{}, err
	}
	if info.Size() > derivedSnapshotCacheMaxBytes {
		return derivedSnapshotCacheDocument{}, ErrDerivedSnapshotCacheTooLarge
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != platform.FileMode || info.Size() <= 0 {
		return derivedSnapshotCacheDocument{}, errors.New("invalid derived snapshot cache file")
	}
	file, err := os.Open(path)
	if err != nil {
		return derivedSnapshotCacheDocument{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return derivedSnapshotCacheDocument{}, err
	}
	if !opened.Mode().IsRegular() || opened.Mode().Perm() != platform.FileMode || !os.SameFile(info, opened) {
		return derivedSnapshotCacheDocument{}, errors.New("derived snapshot cache changed while opening")
	}
	contents, err := io.ReadAll(io.LimitReader(file, derivedSnapshotCacheMaxBytes+1))
	if err != nil || len(contents) > derivedSnapshotCacheMaxBytes {
		if err != nil {
			return derivedSnapshotCacheDocument{}, err
		}
		return derivedSnapshotCacheDocument{}, ErrDerivedSnapshotCacheTooLarge
	}
	var document derivedSnapshotCacheDocument
	if err = json.Unmarshal(contents, &document); err != nil {
		return derivedSnapshotCacheDocument{}, err
	}
	checksum, err := derivedSnapshotCacheChecksum(document.Header, document.Payload)
	if err != nil || document.Checksum == "" || document.Checksum != checksum {
		return derivedSnapshotCacheDocument{}, errors.New("derived snapshot cache checksum mismatch")
	}
	return document, nil
}

func derivedSnapshotCacheChecksum(header derivedSnapshotCacheHeader, payload derivedSnapshotCachePayload) (string, error) {
	contents, err := json.Marshal(derivedSnapshotCacheUnsigned{Header: header, Payload: payload})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(contents)
	return hex.EncodeToString(sum[:]), nil
}

func encodeDerivedSnapshotCache(header derivedSnapshotCacheHeader, payload derivedSnapshotCachePayload) ([]byte, error) {
	checksum, err := derivedSnapshotCacheChecksum(header, payload)
	if err != nil {
		return nil, err
	}
	contents, err := json.Marshal(derivedSnapshotCacheDocument{Header: header, Payload: payload, Checksum: checksum})
	if err != nil {
		return nil, err
	}
	contents = append(contents, '\n')
	if len(contents) > derivedSnapshotCacheMaxBytes {
		return nil, ErrDerivedSnapshotCacheTooLarge
	}
	return contents, nil
}

func writeDerivedSnapshotCache(path string, contents []byte) error {
	if len(contents) > derivedSnapshotCacheMaxBytes {
		return ErrDerivedSnapshotCacheTooLarge
	}
	directory := filepath.Dir(path)
	info, err := os.Stat(directory)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != platform.DirectoryMode {
		return errors.New("invalid derived snapshot cache directory")
	}
	temporary, err := os.CreateTemp(directory, ".desktop-derived-cache-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err = temporary.Chmod(platform.FileMode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err = temporary.Write(contents); err != nil {
		_ = temporary.Close()
		return err
	}
	if err = temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return os.Chmod(path, platform.FileMode)
}

func cleanupDerivedSnapshotCacheTemps(directory string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".desktop-derived-cache-") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		info, err := os.Lstat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != platform.FileMode {
			continue
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// PublishDerivedSnapshotCache is the worker-only publisher. It never runs from
// the read-only snapshot path and deliberately does not include session data.
func (s Service) PublishDerivedSnapshotCache(ctx context.Context, wireVersion int) error {
	return s.publishDerivedSnapshotCache(ctx, wireVersion, nil)
}

func (s checkedDesktop) publishDerived(ctx context.Context, wireVersion int) error {
	for attempt := 0; ; attempt++ {
		err := s.publishDerivedSnapshotCache(ctx, wireVersion, s.desktopInputs)
		if attempt == usage.MaxTreeReadRetries || (!errors.Is(err, ErrDerivedSnapshotCacheChanged) &&
			!errors.Is(err, ErrServingChanged) && !errors.Is(err, store.ErrUsagePartitionChanged)) {
			return err
		}
	}
}

type captureInputs func(context.Context, *store.Store) (*desktopInputs, error)

func (s Service) publishDerivedSnapshotCache(ctx context.Context, wireVersion int, capture captureInputs) error {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return err
	}
	s.StateRoot = root
	lock, err := store.AcquireDerivedSnapshotCacheLock(ctx, s.StateRoot, derivedSnapshotCacheLockWait)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err = cleanupDerivedSnapshotCacheTemps(s.StateRoot); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	core, err := store.OpenExisting(ctx, s.StateRoot)
	if err != nil {
		return err
	}
	defer core.Close()
	now := s.now().UTC()
	current, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		return err
	}
	observe := func() (*desktopInputs, error) {
		if capture == nil {
			return nil, nil
		}
		return capture(ctx, core)
	}
	if !current.Dirty {
		inputs, err := observe()
		if err != nil {
			return err
		}
		if payload, found := s.loadDerivedSnapshotFor(ctx, core, now, wireVersion, inputs); found {
			if final, err := observe(); err == nil && sameDesktopInputs(inputs, final) && (inputs == nil || s.validSnapshotTime(now, payload.Pricing)) {
				return nil
			}
			return ErrDerivedSnapshotCacheChanged
		}
	}
	before, err := core.BeginDerivedSnapshotGenerationBuild(ctx)
	if err != nil {
		return err
	}
	beforeHeader, err := s.derivedSnapshotCacheHeader(ctx, core, before, now, wireVersion)
	if err != nil {
		return err
	}
	beforeHeader.Inputs, err = observe()
	if err != nil {
		return err
	}
	var payload derivedSnapshotCachePayload
	if beforeHeader.Inputs != nil {
		var read checkedUsage
		read, err = s.readCheckedUsage(ctx, core, now, false, true, beforeHeader.Inputs)
		if err == nil {
			err = read.signalErr
		}
		payload = read.payload
	} else {
		payload, err = s.derivedSnapshotPayload(ctx, core, now)
	}
	if err != nil {
		return err
	}
	beforeDerivedSnapshotCacheGenerationRecheck(core)
	after, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		return err
	}
	if after.Dirty || before.Epoch != after.Epoch || before.Revision != after.Revision {
		return ErrDerivedSnapshotCacheChanged
	}
	now = s.now().UTC()
	header, err := s.derivedSnapshotCacheHeader(ctx, core, after, now, wireVersion)
	if err != nil {
		return err
	}
	header.Inputs, err = observe()
	if err != nil {
		return err
	}
	if beforeHeader.TreeIndex != header.TreeIndex || beforeHeader.Timezone != header.Timezone || beforeHeader.WindowStart != header.WindowStart || beforeHeader.WindowEnd != header.WindowEnd || !now.Before(parseDerivedSnapshotCacheValidUntil(beforeHeader)) {
		return ErrDerivedSnapshotCacheChanged
	}
	if capture != nil {
		if !derivedSnapshotCacheHeaderMatches(beforeHeader, header, now) || !s.validSnapshotTime(now, payload.Pricing) {
			return ErrDerivedSnapshotCacheChanged
		}
	}
	contents, err := encodeDerivedSnapshotCache(header, payload)
	if err != nil {
		return err
	}
	if err = writeDerivedSnapshotCache(s.derivedSnapshotCachePath(), contents); err != nil {
		return err
	}
	final, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil || final.Dirty || final.Epoch != after.Epoch || final.Revision != after.Revision {
		_ = os.Remove(s.derivedSnapshotCachePath())
		if err != nil {
			return err
		}
		return ErrDerivedSnapshotCacheChanged
	}
	if actual, err := s.derivedSnapshotTreeIndex(ctx); err != nil || actual != header.TreeIndex {
		_ = os.Remove(s.derivedSnapshotCachePath())
		return ErrDerivedSnapshotCacheChanged
	}
	if finalInputs, err := observe(); err != nil || !sameDesktopInputs(header.Inputs, finalInputs) || capture != nil && !s.validSnapshotTime(now, payload.Pricing) {
		_ = os.Remove(s.derivedSnapshotCachePath())
		return ErrDerivedSnapshotCacheChanged
	}
	return nil
}

func parseDerivedSnapshotCacheValidUntil(header derivedSnapshotCacheHeader) time.Time {
	validUntil, err := time.Parse(time.RFC3339Nano, header.ValidUntil)
	if err != nil {
		return time.Time{}
	}
	return validUntil
}
