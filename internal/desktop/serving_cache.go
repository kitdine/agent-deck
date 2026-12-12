package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"golang.org/x/sys/unix"
)

const (
	ServingWireVersion       = 2
	servingFormatVersion     = 1
	servingProjectionVersion = 1
	// servingContentVersion changes when the same inputs project to different
	// content. It is checked only when the stored document is read; the
	// desktop validates the header's versions, which stay as they are.
	// Version 3 carries the tree warnings that earlier content omitted, such
	// as session_tree_response_conflict.
	servingContentVersion = 3
	servingFilename       = "desktop-serving-snapshot.json"
	servingMaxBytes       = 8 << 20
)

var (
	ErrServingInvalid  = errors.New("serving_snapshot_invalid")
	ErrServingChanged  = errors.New("serving_generation_changed")
	ErrServingTooLarge = errors.New("serving_payload_limit")
)

type ServingHeader struct {
	FormatVersion       int                     `json:"format_version"`
	WireVersion         int                     `json:"wire_version"`
	Generation          store.ServingGeneration `json:"generation"`
	PublicationID       string                  `json:"publication_id"`
	ProjectionVersion   int                     `json:"projection_version"`
	UsageParserVersion  int                     `json:"usage_parser_version"`
	ActiveGeneration    string                  `json:"active_generation"`
	PricingRevision     int64                   `json:"pricing_revision"`
	DataObservedThrough string                  `json:"data_observed_through"`
	Freshness           string                  `json:"freshness"`
	SessionPrepared     bool                    `json:"session_prepared"`
	Timezone            string                  `json:"timezone"`
	WindowStart         string                  `json:"window_start"`
	WindowEnd           string                  `json:"window_end"`
	GeneratedAt         string                  `json:"generated_at"`
	UsageCoverage       store.SourceCoverage    `json:"usage_coverage"`
	SessionCoverage     store.SourceCoverage    `json:"session_coverage"`
}

// The nested envelope remains v1 so existing Widget serialization and native
// presentation reducers do not interpret a new mandatory field as legacy data.
type ServingEnvelope struct {
	SchemaVersion int      `json:"schema_version"`
	Command       string   `json:"command"`
	GeneratedAt   string   `json:"generated_at"`
	Partial       bool     `json:"partial"`
	Warnings      []string `json:"warnings"`
	Data          Snapshot `json:"data"`
}

type ServingSnapshot struct {
	Header  ServingHeader   `json:"header"`
	Payload ServingEnvelope `json:"payload"`
}

// Body is the exact UTF-8 header+payload byte sequence. A native reader verifies
// its checksum before decoding, without reserializing floating point or keys.
type servingDocument struct {
	CompiledPricing string         `json:"compiled_pricing"`
	FormatVersion   int            `json:"format_version"`
	ContentVersion  int            `json:"content_version"`
	Body            []byte         `json:"body"`
	Checksum        string         `json:"checksum"`
	Inputs          *desktopInputs `json:"inputs,omitempty"`
	InputChecksum   string         `json:"input_checksum,omitempty"`
}

func (s checkedDesktop) buildToday(ctx context.Context) (Result, error) {
	return s.build(ctx, Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}, true)
}

func (s Service) BuildToday(ctx context.Context) (Result, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return Result{}, err
	}
	s.StateRoot = root
	now := s.now().UTC()
	result := Result{Snapshot: Snapshot{
		WireVersion: WireVersion, GeneratedAt: now.Format(time.RFC3339Nano), NextRefreshAt: now.Add(RefreshInterval).Format(time.RFC3339Nano),
		Provider: ProviderSnapshot{Routes: []ProviderRoute{}, Candidates: []ProviderCandidate{}},
		Usage:    emptyUsageSnapshot(now, s.location()), Sessions: emptySessionsSnapshot(),
		Health: HealthSnapshot{Checks: []HealthCheck{}}, Subscription: unavailableSubscription(),
	}}
	core, err := store.OpenReadOnly(ctx, s.StateRoot)
	if err != nil {
		return Result{}, err
	}
	defer core.Close()
	coverage, err := core.ReadSourceCoverage(ctx)
	if err != nil {
		return Result{}, err
	}
	service := usage.New(core, s.Home)
	service.Now = func() time.Time { return now }
	presentation, err := service.TodayPresentation(ctx, now, s.location())
	if err != nil {
		return Result{}, err
	}
	from, to := localDay(now, s.location())
	result.Snapshot.Usage = usageSnapshot(presentation.Summary, from, to)
	result.Snapshot.Usage.Presentation = presentation
	result.Snapshot.Pricing = presentation.RequestPricing
	observed, observedErr := time.Parse(time.RFC3339Nano, coverage.ObservedAt)
	if coverage.State == "complete" && (observedErr != nil || observed.Before(from)) {
		coverage.State = "unknown"
	}
	if coverage.State != "complete" {
		result.warn(coverageWarning(coverage.State))
		withholdUnprovenZero(&result, false)
	}
	s.loadProvider(ctx, core, &result)
	s.loadSubscription(ctx, core, now, &result)
	result.Snapshot.SessionScopeView = todaySessionScopeView(ctx, core)
	result.warn("sessions_unavailable")
	result.warn("work_signals_unavailable")
	result.warn("health_unavailable")
	sort.Strings(result.Warnings)
	return result, nil
}

// withholdUnprovenZero keeps an empty partial source set from reading as a
// measured zero. Only a complete inventory proves one.
func withholdUnprovenZero(result *Result, verifiedDaily bool) {
	for _, scope := range result.Snapshot.Usage.Presentation.Scopes {
		for _, period := range scope.Periods.Items {
			if period.Totals.Events != 0 {
				return
			}
		}
		// Until the reader cutover, a stored daily bucket can still
		// include an unverified winner outside the short periods.
		if !verifiedDaily {
			continue
		}
		// The 90-day series also contains empty calendar slots.
		for _, day := range scope.Daily.Items {
			if day.Value.Events > 0 {
				return
			}
		}
	}
	result.Snapshot.Usage.Available = false
	result.Snapshot.Usage.Presentation = usage.EmptyPresentationReport()
	result.Snapshot.Pricing = nil
}

func coverageWarning(state string) string {
	switch state {
	case "update_pending":
		return "source_update_pending"
	case "partial":
		return "source_coverage_partial"
	default:
		return "source_coverage_unknown"
	}
}

func (s Service) PublishServingSnapshot(ctx context.Context, request Request, todayOnly bool) (ServingSnapshot, error) {
	return s.prepareServingSnapshot(ctx, request, todayOnly, true)
}

// ReadOrBootstrapServingSnapshot never starts ingestion or creates state. A
// damaged/missing serving file falls back only to committed today's facts.
func (s Service) ReadOrBootstrapServingSnapshot(ctx context.Context, request Request) (ServingSnapshot, error) {
	return s.bootstrap(ctx, request, s.ReadServingSnapshot, s.prepareServingSnapshot)
}

func (s checkedDesktop) readOrBootstrap(ctx context.Context, request Request) (ServingSnapshot, error) {
	return s.bootstrap(ctx, request, s.readServing, s.prepareServing)
}

func (s Service) bootstrap(ctx context.Context, request Request, read func(context.Context) (ServingSnapshot, error), prepare func(context.Context, Request, bool, bool) (ServingSnapshot, error)) (ServingSnapshot, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	s.StateRoot = root
	if err := request.Validate(); err != nil {
		return ServingSnapshot{}, err
	}
	if snapshot, err := read(ctx); err == nil {
		s.refreshLockHealth(&snapshot.Payload.Data.Health)
		// A persisted publication may carry null or absent checks; native
		// readers decode them as a required array. Serve [] without
		// touching the summary or the persisted bytes.
		if snapshot.Payload.Data.Health.Checks == nil {
			snapshot.Payload.Data.Health.Checks = []HealthCheck{}
		}
		sessions := &snapshot.Payload.Data.Sessions
		if view := snapshot.Payload.Data.SessionScopeView; view != nil && request.RecentLimit < len(view.Recent) {
			view.Recent = view.Recent[:request.RecentLimit]
		}
		if request.RecentLimit < len(sessions.Items) {
			sessions.Items = sessions.Items[:request.RecentLimit]
		} else if len(sessions.Items) < min(request.RecentLimit, sessions.Total) {
			// The publication holds fewer rows than this request can see, and
			// only the session index has them. Serve them without persisting,
			// so one caller's limit never narrows or widens the shared snapshot.
			return prepare(ctx, request, false, false)
		}
		return snapshot, nil
	} else if errors.Is(err, store.ErrSchemaAhead) {
		return ServingSnapshot{}, err
	}
	return prepare(ctx, request, true, false)
}

func (s Service) prepareServingSnapshot(ctx context.Context, request Request, todayOnly, persist bool) (ServingSnapshot, error) {
	return s.preparePublication(ctx, request, todayOnly, persist, nil)
}

func (s checkedDesktop) prepareServing(ctx context.Context, request Request, todayOnly, persist bool) (ServingSnapshot, error) {
	for attempt := 0; attempt <= usage.MaxTreeReadRetries; attempt++ {
		snapshot, err := s.preparePublication(ctx, request, todayOnly, persist, &s)
		if !errors.Is(err, ErrServingChanged) {
			return snapshot, err
		}
	}
	return ServingSnapshot{}, ErrServingChanged
}

func (s Service) preparePublication(ctx context.Context, request Request, todayOnly, persist bool, checked *checkedDesktop) (ServingSnapshot, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	s.StateRoot = root
	if err := request.Validate(); err != nil {
		return ServingSnapshot{}, err
	}
	if persist {
		lock, err := store.AcquireServingSnapshotLock(ctx, s.StateRoot, time.Second)
		if err != nil {
			return ServingSnapshot{}, err
		}
		defer lock.Release()
	}
	before, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	var result Result
	if checked != nil {
		checked.StateRoot = root
		result, err = checked.buildOnce(ctx, request, todayOnly)
	} else if todayOnly {
		result, err = s.BuildToday(ctx)
	} else {
		result, err = s.Build(ctx, request)
	}
	if err != nil {
		return ServingSnapshot{}, err
	}
	if result.usageErr != nil {
		return ServingSnapshot{}, fmt.Errorf("prepare desktop usage and pricing: %w", result.usageErr)
	}
	var usageCoverage, sessionCoverage store.SourceCoverage
	if checked != nil {
		if result.inputs == nil || before != result.inputs.Generation {
			return ServingSnapshot{}, ErrServingChanged
		}
		usageCoverage, sessionCoverage = result.coverage, result.inputs.SessionCoverage
	} else {
		core, err := store.OpenReadOnly(ctx, s.StateRoot)
		if err != nil {
			return ServingSnapshot{}, err
		}
		usageCoverage, err = core.ReadSourceCoverage(ctx)
		core.Close()
		if err != nil {
			return ServingSnapshot{}, err
		}
		sessions, err := store.OpenSessionsReadOnly(ctx, s.StateRoot)
		if err != nil {
			return ServingSnapshot{}, err
		}
		sessionCoverage, err = sessions.ReadSourceCoverage(ctx)
		sessions.Close()
		if err != nil {
			return ServingSnapshot{}, err
		}
	}
	for _, coverage := range []store.SourceCoverage{usageCoverage, sessionCoverage} {
		if coverage.State != "complete" {
			result.warn(coverageWarning(coverage.State))
		}
	}
	if usageCoverage.State != "complete" {
		withholdUnprovenZero(&result, checked != nil)
	}
	after, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	if before != after {
		return ServingSnapshot{}, ErrServingChanged
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return ServingSnapshot{}, err
	}
	now := s.now()
	if valid, err := result.Snapshot.Pricing.ValidAt(now); err != nil || !valid {
		return ServingSnapshot{}, ErrServingChanged
	}
	start, end := localDay(now, s.location())
	if result.Snapshot.GeneratedAt != now.UTC().Format(time.RFC3339Nano) {
		generated, parseErr := time.Parse(time.RFC3339Nano, result.Snapshot.GeneratedAt)
		if parseErr != nil {
			return ServingSnapshot{}, ErrServingInvalid
		}
		oldStart, oldEnd := localDay(generated, s.location())
		if !start.Equal(oldStart) || !end.Equal(oldEnd) {
			return ServingSnapshot{}, ErrServingChanged
		}
	}
	sort.Strings(result.Warnings)
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
	prepared := ServingSnapshot{
		Header: ServingHeader{FormatVersion: servingFormatVersion, WireVersion: ServingWireVersion, Generation: after,
			PublicationID: hex.EncodeToString(id[:]), ProjectionVersion: servingProjectionVersion, UsageParserVersion: usage.ParserVersion,
			ActiveGeneration: fmt.Sprintf("%d:%d/%d:%d", after.CoreEpoch, after.UsageRevision, after.SessionEpoch, after.SessionRevision), PricingRevision: after.UsageRevision,
			DataObservedThrough: usageCoverage.ObservedAt, Freshness: "current",
			SessionPrepared: !todayOnly && result.Snapshot.Sessions.Available, Timezone: s.location().String(), WindowStart: start.UTC().Format(time.RFC3339Nano), WindowEnd: end.UTC().Format(time.RFC3339Nano),
			GeneratedAt: result.Snapshot.GeneratedAt, UsageCoverage: usageCoverage, SessionCoverage: sessionCoverage},
		Payload: ServingEnvelope{SchemaVersion: 1, Command: "desktop.snapshot", GeneratedAt: result.Snapshot.GeneratedAt, Partial: result.Partial, Warnings: result.Warnings, Data: result.Snapshot},
	}
	contents, err := encodePublication(prepared, result.inputs)
	if err != nil {
		return ServingSnapshot{}, err
	}
	var current func() bool
	if checked != nil {
		current = func() bool { return checked.currentPublication(ctx, prepared, result.inputs) }
	}
	if !persist && current != nil && !current() {
		return ServingSnapshot{}, ErrServingChanged
	}
	if persist {
		if todayOnly {
			// Do not replace the last full, identity-valid publication with a
			// narrower bootstrap while it remains readable. Empty/no-cache
			// startups still persist each first usable partial publication.
			read := s.ReadServingSnapshot
			if checked != nil {
				read = checked.readServing
			}
			if previous, err := read(ctx); err == nil && previous.Header.SessionPrepared {
				if current != nil && !current() {
					return ServingSnapshot{}, ErrServingChanged
				}
				return prepared, nil
			}
		}
		if err = writeServingSnapshotIf(s.StateRoot, contents, current); err != nil {
			return ServingSnapshot{}, err
		}
		complete := int64(0)
		if usageCoverage.State == "complete" {
			complete = 1
		}
		perftrace.Mark(perftrace.PublicationCommit, perftrace.Count{Key: "committed", Value: int64(usageCoverage.Committed)},
			perftrace.Count{Key: "sources", Value: int64(usageCoverage.Sources)}, perftrace.Count{Key: "coverage_complete", Value: complete})
	}
	return prepared, nil
}

func encodeServingSnapshot(snapshot ServingSnapshot) ([]byte, error) {
	return encodePublication(snapshot, nil)
}

func encodePublication(snapshot ServingSnapshot, inputs *desktopInputs) ([]byte, error) {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	contents, err := encodePublicationBody(body, inputs)
	if err != nil {
		return nil, err
	}
	contents = append(contents, '\n')
	if len(contents) > servingMaxBytes {
		return nil, ErrServingTooLarge
	}
	return contents, nil
}

func encodeServingDocument(body []byte) ([]byte, error) {
	return encodePublicationBody(body, nil)
}

func encodePublicationBody(body []byte, inputs *desktopInputs) ([]byte, error) {
	compiledPricing, err := usage.CompiledPricingVersion()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	doc := servingDocument{CompiledPricing: compiledPricing, FormatVersion: servingFormatVersion, ContentVersion: servingContentVersion, Body: body, Checksum: hex.EncodeToString(sum[:]), Inputs: inputs}
	if inputs != nil {
		doc.InputChecksum = doc.inputsChecksum()
	}
	return json.Marshal(doc)
}

// Preserve the native checksum over the exact public body. Bind the
// additional private validation material to that body independently.
func (d servingDocument) inputsChecksum() string {
	raw, _ := json.Marshal(d.Inputs)
	sum := sha256.Sum256(append(raw, d.Checksum...))
	return hex.EncodeToString(sum[:])
}

func (s checkedDesktop) publicationInputs(ctx context.Context) (*desktopInputs, error) {
	core, err := store.OpenReadOnly(ctx, s.StateRoot)
	if err != nil {
		return nil, err
	}
	defer core.Close()
	return s.desktopInputs(ctx, core)
}

func (s checkedDesktop) currentPublication(ctx context.Context, snapshot ServingSnapshot, expected *desktopInputs) bool {
	inputs, err := s.publicationInputs(ctx)
	if err != nil || !sameDesktopInputs(expected, inputs) {
		return false
	}
	created, err := time.Parse(time.RFC3339Nano, snapshot.Header.GeneratedAt)
	return err == nil && s.validSnapshotTime(created, snapshot.Payload.Data.Pricing)
}

func (s checkedDesktop) readServing(ctx context.Context) (ServingSnapshot, error) {
	return s.readPublication(ctx, s.publicationInputs)
}

func (s Service) ReadServingSnapshot(ctx context.Context) (ServingSnapshot, error) {
	return s.readPublication(ctx, nil)
}

func (s Service) readPublication(ctx context.Context, capture func(context.Context) (*desktopInputs, error)) (ServingSnapshot, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	s.StateRoot = root
	var inputs *desktopInputs
	if capture != nil {
		inputs, err = capture(ctx)
		if err != nil {
			return ServingSnapshot{}, err
		}
	}
	reader, err := store.OpenServingGenerationReader(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	defer reader.Close()
	identity, err := reader.Read()
	if err != nil {
		return ServingSnapshot{}, err
	}
	directory, err := openServingDirectory(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, err
	}
	defer unix.Close(directory)
	fd, err := unix.Openat(directory, servingFilename, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return ServingSnapshot{}, err
	}
	file := os.NewFile(uintptr(fd), servingFilename)
	defer file.Close()
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(os.Getuid()) || stat.Size > servingMaxBytes {
		return ServingSnapshot{}, ErrServingInvalid
	}
	contents, err := io.ReadAll(io.LimitReader(file, servingMaxBytes+1))
	if err != nil || len(contents) > servingMaxBytes {
		return ServingSnapshot{}, ErrServingInvalid
	}
	var document servingDocument
	if err = json.Unmarshal(contents, &document); err != nil || document.FormatVersion != servingFormatVersion || document.ContentVersion != servingContentVersion {
		return ServingSnapshot{}, ErrServingInvalid
	}
	compiledPricing, err := usage.CompiledPricingVersion()
	if err != nil {
		return ServingSnapshot{}, err
	}
	if document.CompiledPricing != compiledPricing {
		return ServingSnapshot{}, ErrServingInvalid
	}
	if (document.Inputs == nil) != (inputs == nil) || inputs != nil && document.InputChecksum != document.inputsChecksum() {
		return ServingSnapshot{}, ErrServingInvalid
	}
	sum := sha256.Sum256(document.Body)
	if document.Checksum != hex.EncodeToString(sum[:]) {
		return ServingSnapshot{}, ErrServingInvalid
	}
	var snapshot ServingSnapshot
	if err = json.Unmarshal(document.Body, &snapshot); err != nil {
		return ServingSnapshot{}, ErrServingInvalid
	}
	header := snapshot.Header
	old := header.Generation
	if header.FormatVersion != servingFormatVersion || header.WireVersion != ServingWireVersion || header.ProjectionVersion != servingProjectionVersion || header.PublicationID == "" ||
		old.StateIdentity != identity.StateIdentity || old.CoreEpoch != identity.CoreEpoch || old.SessionEpoch != identity.SessionEpoch || !compatibleServingCoreSchema(old.CoreSchema, identity.CoreSchema) || old.SessionSchema != identity.SessionSchema ||
		snapshot.Payload.SchemaVersion != 1 || snapshot.Payload.Command != "desktop.snapshot" || snapshot.Payload.Data.WireVersion != WireVersion || snapshot.Payload.Data.GeneratedAt != header.GeneratedAt {
		return ServingSnapshot{}, ErrServingInvalid
	}
	now := s.now()
	start, end := localDay(now, s.location())
	if header.Timezone != s.location().String() || header.WindowStart != start.UTC().Format(time.RFC3339Nano) || header.WindowEnd != end.UTC().Format(time.RFC3339Nano) {
		return ServingSnapshot{}, ErrServingInvalid
	}
	generatedAt, err := time.Parse(time.RFC3339Nano, header.GeneratedAt)
	if err != nil || generatedAt.Before(start) || !generatedAt.Before(end) || snapshot.Payload.GeneratedAt != header.GeneratedAt || (header.Freshness != "current" && header.Freshness != "stale") {
		return ServingSnapshot{}, ErrServingInvalid
	}
	final, err := reader.Read()
	if err != nil {
		return ServingSnapshot{}, err
	}
	if final.StateIdentity != identity.StateIdentity || final.CoreEpoch != identity.CoreEpoch || final.SessionEpoch != identity.SessionEpoch || final.CoreSchema != identity.CoreSchema || final.SessionSchema != identity.SessionSchema {
		return ServingSnapshot{}, ErrServingInvalid
	}
	if old.UsageRevision != final.UsageRevision || old.SessionRevision != final.SessionRevision || old.CoreSchema != final.CoreSchema {
		snapshot.Header.Freshness = "stale"
	}
	if valid, err := snapshot.Payload.Data.Pricing.ValidAt(now); err != nil || !valid {
		snapshot.Header.Freshness = "stale"
	}
	if inputs != nil {
		if identity != inputs.Generation || final != identity || header.UsageParserVersion != usage.ParserVersion ||
			header.PricingRevision != old.UsageRevision || document.Inputs.Generation != old ||
			header.DataObservedThrough != inputs.Usage.Coverage.ObservedAt ||
			header.UsageCoverage != inputs.Usage.Coverage || header.SessionCoverage != inputs.SessionCoverage ||
			!s.validSnapshotTime(generatedAt, snapshot.Payload.Data.Pricing) {
			return ServingSnapshot{}, ErrServingInvalid
		}
		expected := *document.Inputs
		// Only the session revision may move. An identical index tree
		// and coverage prove that today's usage and warnings still apply.
		view := snapshot.Payload.Data.SessionScopeView
		if inputs.SessionTree != "" && !header.SessionPrepared && !snapshot.Payload.Data.Sessions.Available && (view == nil || !view.Available) {
			expected.Generation.SessionRevision = final.SessionRevision
		}
		if expected != *inputs {
			return ServingSnapshot{}, ErrServingInvalid
		}
	}
	// The cached subscription can predate an identity invalidation even at
	// the same schema. Only this section is disposable on reprojection failure.
	snapshot.Payload.Data.Subscription = unavailableSubscription()
	if core, err := store.OpenReadOnly(ctx, s.StateRoot); err == nil {
		defer core.Close()
		if sub, err := s.BuildSubscription(ctx, core, time.Time{}); err == nil && (sub.Projection == nil || sub.Projection.CoreEpoch == final.CoreEpoch) {
			snapshot.Payload.Data.Subscription = sub
		}
	}
	if inputs != nil {
		after, err := capture(ctx)
		if err != nil || !sameDesktopInputs(inputs, after) || !s.validSnapshotTime(generatedAt, snapshot.Payload.Data.Pricing) {
			return ServingSnapshot{}, ErrServingInvalid
		}
	}
	// Revision differences retain readable, honestly dated data. Native consumers
	// use the committed generation and coverage rather than treating it as fresh.
	return snapshot, nil
}

func openServingDirectory(root string) (int, error) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, err
	}
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err != nil || stat.Mode&07777 != 0700 || stat.Uid != uint32(os.Getuid()) {
		unix.Close(fd)
		return -1, ErrServingInvalid
	}
	return fd, nil
}

func writeServingSnapshot(root string, contents []byte) error {
	return writeServingSnapshotIf(root, contents, nil)
}

func writeServingSnapshotIf(root string, contents []byte, current func() bool) error {
	if len(contents) > servingMaxBytes {
		return ErrServingTooLarge
	}
	directory, err := openServingDirectory(root)
	if err != nil {
		return err
	}
	defer unix.Close(directory)
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	name := ".desktop-serving-" + hex.EncodeToString(id[:])
	fd, err := unix.Openat(directory, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(directory, name, 0)
	file := os.NewFile(uintptr(fd), filepath.Join(root, name))
	if _, err = file.Write(contents); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if current != nil && !current() {
		return ErrServingChanged
	}
	if err = unix.Renameat(directory, name, directory, servingFilename); err != nil {
		return err
	}
	// The publisher still owns the serving lock and this directory handle.
	// If the vector moved at rename, withdraw only our own publication.
	if current != nil && !current() {
		_ = unix.Unlinkat(directory, servingFilename, 0)
		return ErrServingChanged
	}
	return unix.Fsync(directory)
}
