package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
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
	CompiledPricing string `json:"compiled_pricing"`
	FormatVersion   int    `json:"format_version"`
	ContentVersion  int    `json:"content_version"`
	Body            []byte `json:"body"`
	Checksum        string `json:"checksum"`
}

func (s Service) BuildToday(ctx context.Context) (Result, error) {
	return s.buildToday(ctx, "")
}

func (s Service) buildToday(ctx context.Context, requestID string) (Result, error) {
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
	quotaRoot, _ := quota.OpenReadRoot(s.StateRoot)
	defer quotaRoot.Close()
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
		withholdUnprovenZero(&result)
	}
	s.loadProvider(ctx, core, &result)
	s.loadSubscription(ctx, quotaRoot, core, requestID, &result)
	result.Snapshot.SessionScopeView = todaySessionScopeView(ctx, core)
	result.warn("sessions_unavailable")
	result.warn("work_signals_unavailable")
	result.warn("health_unavailable")
	sort.Strings(result.Warnings)
	return result, nil
}

// withholdUnprovenZero keeps an empty partial source set from reading as a
// measured zero. Only a complete inventory proves one.
func withholdUnprovenZero(result *Result) {
	for _, scope := range result.Snapshot.Usage.Presentation.Scopes {
		for _, period := range scope.Periods.Items {
			if period.Totals.Events != 0 {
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
	return s.PublishObservedSnapshot(ctx, request, todayOnly, nil)
}

// WithdrawnObservation reports a container that is not the one the round read.
// The round's observation of it was taken back, and ObservedAt is the last one
// that still stands: empty if there is none.
type WithdrawnObservation struct{ ObservedAt string }

func (*WithdrawnObservation) Error() string { return "the observation of a container was withdrawn" }

// PublishObservedSnapshot publishes for a round that read logical containers.
// evidence proves them once more, after everything that is published was read.
// If it fails, complete coverage no longer describes the sources, so the
// publication is partial and shows no zero as measured. Evidence that changed
// what is committed starts the publication over, like any other commit. With a
// WithdrawnObservation the publication is not current either, and claims no
// later observation than that one. Nil has none to prove.
func (s Service) PublishObservedSnapshot(ctx context.Context, request Request, todayOnly bool, evidence func(context.Context) error) (ServingSnapshot, error) {
	snapshot, _, err := s.PublishObservedSnapshotWithCommit(ctx, request, todayOnly, evidence)
	return snapshot, err
}

// PublishObservedSnapshotWithCommit also reports whether this snapshot replaced
// the serving file. A usable in-memory snapshot may leave the file as it was.
func (s Service) PublishObservedSnapshotWithCommit(ctx context.Context, request Request, todayOnly bool, evidence func(context.Context) error) (ServingSnapshot, bool, error) {
	today := int64(0)
	if todayOnly {
		today = 1
	}
	perftrace.Mark(perftrace.PublicationAttempt, perftrace.Count{Key: "today_only", Value: today})
	return s.prepareObservedSnapshot(ctx, request, todayOnly, true, evidence)
}

// ReadOrBootstrapServingSnapshot never starts ingestion or creates state. A
// damaged/missing serving file falls back only to committed today's facts.
func (s Service) ReadOrBootstrapServingSnapshot(ctx context.Context, request Request) (ServingSnapshot, error) {
	snapshot, fallback, err := s.readServingHit(ctx, request)
	if err != nil || fallback == servingNoFallback {
		return snapshot, err
	}
	return s.prepareServingSnapshot(ctx, request, fallback == servingBootstrapToday, false)
}

// ReadResidentServingSnapshot returns a verified publication projected for this
// request. A false hit with no error asks the caller to use the finite command
// once. The resident read never builds a snapshot or fills in missing rows.
func (s Service) ReadResidentServingSnapshot(ctx context.Context, request Request) (snapshot ServingSnapshot, hit bool, err error) {
	snapshot, fallback, err := s.readServingHit(ctx, request)
	return snapshot, err == nil && fallback == servingNoFallback, err
}

type servingFallback uint8

const (
	servingNoFallback servingFallback = iota
	servingBootstrapToday
	servingFillSessions
)

// readServingHit sets the physical root on the request's service copy so the
// finite fallback, when needed, uses the same root.
func (s *Service) readServingHit(ctx context.Context, request Request) (ServingSnapshot, servingFallback, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, servingNoFallback, err
	}
	s.StateRoot = root
	if err := request.Validate(); err != nil {
		return ServingSnapshot{}, servingNoFallback, err
	}
	snapshot, _, err := s.readServingSnapshot(ctx, nil, request.RequestID)
	if servingReadRefused(err) {
		return ServingSnapshot{}, servingNoFallback, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ServingSnapshot{}, servingNoFallback, ctxErr
	}
	if err != nil {
		return ServingSnapshot{}, servingBootstrapToday, nil
	}
	s.refreshLockHealth(&snapshot.Payload.Data.Health)
	// Native readers require an array, including for older publications that
	// omitted checks or stored null.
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
		// Only the session index has the missing rows. The finite path can
		// fill them in without widening the shared publication.
		return ServingSnapshot{}, servingFillSessions, nil
	}
	return snapshot, servingNoFallback, nil
}

func servingReadRefused(err error) bool {
	var refused *platform.ErrStateOwnershipRefused
	return errors.Is(err, store.ErrSchemaAhead) || errors.As(err, &refused)
}

func (s Service) prepareServingSnapshot(ctx context.Context, request Request, todayOnly, persist bool) (ServingSnapshot, error) {
	snapshot, _, err := s.prepareObservedSnapshot(ctx, request, todayOnly, persist, nil)
	return snapshot, err
}

func (s Service) prepareObservedSnapshot(ctx context.Context, request Request, todayOnly, persist bool, evidence func(context.Context) error) (ServingSnapshot, bool, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	s.StateRoot = root
	if err := request.Validate(); err != nil {
		return ServingSnapshot{}, false, err
	}
	if persist {
		// The file serves every later reader, so it answers no request.
		request.RequestID = ""
		lock, err := store.AcquireServingSnapshotLock(ctx, s.StateRoot, time.Second)
		if err != nil {
			return ServingSnapshot{}, false, err
		}
		defer lock.Release()
	}
	before, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	if before.SessionSchema != store.ServingStorageVersion {
		return ServingSnapshot{}, false, store.ErrMigrationRequired
	}
	var result Result
	if todayOnly {
		result, err = s.buildToday(ctx, request.RequestID)
	} else {
		result, err = s.Build(ctx, request)
	}
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	if result.usageErr != nil {
		return ServingSnapshot{}, false, fmt.Errorf("prepare desktop usage and pricing: %w", result.usageErr)
	}
	core, err := store.OpenReadOnly(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	usageCoverage, err := core.ReadSourceCoverage(ctx)
	containers := containerEvidence{state: "complete"}
	if err == nil && !persist {
		containers = readContainerEvidence(ctx, s.StateRoot, before)
	}
	core.Close()
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	sessions, err := store.OpenSessionsReadOnly(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	sessionCoverage, err := sessions.ReadSourceCoverage(ctx)
	sessions.Close()
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	freshness, observedThrough := "current", usageCoverage.ObservedAt
	if evidence != nil {
		var withdrawn *WithdrawnObservation
		// A cancelled caller fails at the generation that is read next.
		err := evidence(ctx)
		if err != nil && usageCoverage.State == "complete" {
			usageCoverage.State = "partial"
		}
		if errors.As(err, &withdrawn) {
			freshness, observedThrough = "stale", earlierObservation(observedThrough, withdrawn.ObservedAt)
		}
	}
	if !persist && containers.state != "complete" {
		// The inventory of an unfinished round only says that it waits. The
		// slots say what it already found, and when they were last observed.
		freshness = "stale"
		usageCoverage.State, observedThrough = containers.withdraw(&result, usageCoverage.State, sessionCoverage.State, observedThrough)
	}
	for _, coverage := range []store.SourceCoverage{usageCoverage, sessionCoverage} {
		if coverage.State != "complete" {
			result.warn(coverageWarning(coverage.State))
		}
	}
	if usageCoverage.State != "complete" {
		withholdUnprovenZero(&result)
	}
	after, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	if before != after {
		return ServingSnapshot{}, false, ErrServingChanged
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return ServingSnapshot{}, false, err
	}
	now := s.now()
	if valid, err := result.Snapshot.Pricing.ValidAt(now); err != nil || !valid {
		return ServingSnapshot{}, false, ErrServingChanged
	}
	start, end := localDay(now, s.location())
	if result.Snapshot.GeneratedAt != now.UTC().Format(time.RFC3339Nano) {
		generated, parseErr := time.Parse(time.RFC3339Nano, result.Snapshot.GeneratedAt)
		if parseErr != nil {
			return ServingSnapshot{}, false, ErrServingInvalid
		}
		oldStart, oldEnd := localDay(generated, s.location())
		if !start.Equal(oldStart) || !end.Equal(oldEnd) {
			return ServingSnapshot{}, false, ErrServingChanged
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
			DataObservedThrough: observedThrough, Freshness: freshness,
			SessionPrepared: !todayOnly && result.Snapshot.Sessions.Available, Timezone: s.location().String(), WindowStart: start.UTC().Format(time.RFC3339Nano), WindowEnd: end.UTC().Format(time.RFC3339Nano),
			GeneratedAt: result.Snapshot.GeneratedAt, UsageCoverage: usageCoverage, SessionCoverage: sessionCoverage},
		Payload: ServingEnvelope{SchemaVersion: 1, Command: "desktop.snapshot", GeneratedAt: result.Snapshot.GeneratedAt, Partial: result.Partial, Warnings: result.Warnings, Data: result.Snapshot},
	}
	contents, err := encodeServingSnapshot(prepared)
	if err != nil {
		return ServingSnapshot{}, false, err
	}
	if persist {
		if !prepared.Header.SessionPrepared {
			// A full build can also be narrow when the session query fails.
			// Report that partial result, but keep a valid publication of a
			// retained predecessor schema until a full one can replace it.
			// Today's bootstrap retains any valid full view.
			previous, state, readErr := s.readServingSnapshot(ctx, &after, "")
			if err := ctx.Err(); err != nil {
				return ServingSnapshot{}, false, err
			}
			if errors.Is(readErr, store.ErrSchemaAhead) {
				return ServingSnapshot{}, false, readErr
			}
			switch state {
			case servingMissing, servingRejected:
				// No valid publication to protect.
			case servingVerified:
				upgrade := previous.Header.Generation.CoreSchema != after.CoreSchema
				if previous.Header.SessionPrepared && (todayOnly || upgrade) {
					return prepared, false, nil
				}
			default:
				// An inconclusive read grants neither reuse nor replacement.
				return prepared, false, nil
			}
		}
		if err = writeServingSnapshot(s.StateRoot, contents); err != nil {
			return ServingSnapshot{}, false, err
		}
		complete := int64(0)
		if usageCoverage.State == "complete" {
			complete = 1
		}
		perftrace.Mark(perftrace.PublicationCommit, perftrace.Count{Key: "committed", Value: int64(usageCoverage.Committed)},
			perftrace.Count{Key: "sources", Value: int64(usageCoverage.Sources)}, perftrace.Count{Key: "coverage_complete", Value: complete})
		return prepared, true, nil
	}
	return prepared, false, nil
}

func encodeServingSnapshot(snapshot ServingSnapshot) ([]byte, error) {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	contents, err := encodeServingDocument(body)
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
	compiledPricing, err := usage.CompiledPricingVersion()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	return json.Marshal(servingDocument{CompiledPricing: compiledPricing, FormatVersion: servingFormatVersion, ContentVersion: servingContentVersion, Body: body, Checksum: hex.EncodeToString(sum[:])})
}

func validServingFile(stat unix.Stat_t) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Mode&07777 == 0600 &&
		stat.Uid == uint32(os.Getuid()) && stat.Size <= servingMaxBytes
}

func (s Service) ReadServingSnapshot(ctx context.Context) (ServingSnapshot, error) {
	snapshot, _, err := s.readServingSnapshot(ctx, nil, "")
	return snapshot, err
}

// Public errors can describe several stages of a read. Only the failing
// operation can say whether a partial publication may replace the file.
type servingReadState uint8

const (
	servingUnconfirmed servingReadState = iota
	servingMissing
	servingRejected
	servingVerified
)

func (s Service) readServingSnapshot(ctx context.Context, expected *store.ServingGeneration, requestID string) (ServingSnapshot, servingReadState, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	s.StateRoot = root
	reader, err := store.OpenServingGenerationReader(ctx, s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	defer reader.Close()
	identity, err := reader.Read()
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	if expected != nil && identity != *expected {
		return ServingSnapshot{}, servingUnconfirmed, ErrServingChanged
	}
	directory, err := openServingDirectory(s.StateRoot)
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	defer unix.Close(directory)
	fd, err := unix.Openat(directory, servingFilename, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		switch err {
		case unix.ENOENT:
			return ServingSnapshot{}, servingMissing, err
		case unix.ELOOP: // O_NOFOLLOW rejected a symlink at the cache name.
			return ServingSnapshot{}, servingRejected, err
		}
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	file := os.NewFile(uintptr(fd), servingFilename)
	defer file.Close()
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err != nil {
		return ServingSnapshot{}, servingUnconfirmed, ErrServingInvalid
	}
	if !validServingFile(stat) {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	contents, err := io.ReadAll(io.LimitReader(file, servingMaxBytes+1))
	if err != nil || int64(len(contents)) != stat.Size {
		return ServingSnapshot{}, servingUnconfirmed, ErrServingInvalid
	}
	var document servingDocument
	if err = json.Unmarshal(contents, &document); err != nil || document.FormatVersion != servingFormatVersion || document.ContentVersion != servingContentVersion {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	compiledPricing, err := usage.CompiledPricingVersion()
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	if document.CompiledPricing != compiledPricing {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	sum := sha256.Sum256(document.Body)
	if document.Checksum != hex.EncodeToString(sum[:]) {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	var snapshot ServingSnapshot
	if err = json.Unmarshal(document.Body, &snapshot); err != nil {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	header := snapshot.Header
	old := header.Generation
	if header.FormatVersion != servingFormatVersion || header.WireVersion != ServingWireVersion || header.ProjectionVersion != servingProjectionVersion || header.PublicationID == "" ||
		header.UsageParserVersion != usage.ParserVersion ||
		old.StateIdentity != identity.StateIdentity || old.CoreEpoch != identity.CoreEpoch || old.SessionEpoch != identity.SessionEpoch || !compatibleServingGeneration(old, identity) ||
		snapshot.Payload.SchemaVersion != 1 || snapshot.Payload.Command != "desktop.snapshot" || snapshot.Payload.Data.WireVersion != WireVersion || snapshot.Payload.Data.GeneratedAt != header.GeneratedAt {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	now := s.now()
	start, end := localDay(now, s.location())
	if header.Timezone != s.location().String() || header.WindowStart != start.UTC().Format(time.RFC3339Nano) || header.WindowEnd != end.UTC().Format(time.RFC3339Nano) {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	generatedAt, err := time.Parse(time.RFC3339Nano, header.GeneratedAt)
	if err != nil || generatedAt.Before(start) || !generatedAt.Before(end) || snapshot.Payload.GeneratedAt != header.GeneratedAt || (header.Freshness != "current" && header.Freshness != "stale") {
		return ServingSnapshot{}, servingRejected, ErrServingInvalid
	}
	final, err := reader.Read()
	if err != nil {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	if final.StateIdentity != identity.StateIdentity || final.CoreEpoch != identity.CoreEpoch || final.SessionEpoch != identity.SessionEpoch || final.CoreSchema != identity.CoreSchema || final.SessionSchema != identity.SessionSchema {
		return ServingSnapshot{}, servingUnconfirmed, ErrServingInvalid
	}
	if expected != nil && final != *expected {
		return ServingSnapshot{}, servingUnconfirmed, ErrServingChanged
	}
	if old.UsageRevision != final.UsageRevision || old.SessionRevision != final.SessionRevision || old.CoreSchema != final.CoreSchema {
		snapshot.Header.Freshness = "stale"
	}
	if valid, err := snapshot.Payload.Data.Pricing.ValidAt(now); err != nil || !valid {
		snapshot.Header.Freshness = "stale"
	}
	if old.UsageRevision != final.UsageRevision {
		coverage, readErr := reader.ReadRegisteredCoverage()
		if containers := summarizeContainers(final, coverage, readErr); containers.state != "complete" {
			snapshot.withdrawCoverage(containers)
		}
	}
	// The cached subscription can predate an identity invalidation even at
	// the same schema. A failed subscription reprojection drops that section.
	sub, err := s.ServingSubscription(ctx, final.CoreEpoch, requestID)
	if servingReadRefused(err) {
		return ServingSnapshot{}, servingUnconfirmed, err
	}
	snapshot.Payload.Data.Subscription = sub
	if old.UsageRevision != final.UsageRevision {
		if core, err := store.OpenReadOnly(ctx, s.StateRoot); err == nil {
			s.reprojectPriceFreshness(ctx, core.DB, &snapshot.Payload.Data.Health, now)
			core.Close()
		} else if servingReadRefused(err) {
			return ServingSnapshot{}, servingUnconfirmed, err
		}
	}
	// Revision differences retain readable, honestly dated data. Native consumers
	// use the committed generation and coverage rather than treating it as fresh.
	return snapshot, servingVerified, nil
}

// ServingSubscription reads the quota section again for one delivery of a
// publication built under coreEpoch. A stored or shared publication never
// supplies its own figures or request id; the section answers requestID.
// An unowned state root returns the refusal with a section that has no root.
// A core database whose open is refused returns that refusal with the section
// read without it.
func (s Service) ServingSubscription(ctx context.Context, coreEpoch int64, requestID string) (SubscriptionSnapshot, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		section, _ := s.DesktopSubscription(ctx, nil, nil, requestID)
		return section, err
	}
	s.StateRoot = root
	quotaRoot, _ := quota.OpenReadRoot(s.StateRoot)
	defer quotaRoot.Close()
	core, refusal := store.OpenReadOnly(ctx, s.StateRoot)
	if refusal != nil {
		core = nil
		if !servingReadRefused(refusal) {
			refusal = nil
		}
	} else {
		defer core.Close()
	}
	section, _ := s.DesktopSubscription(ctx, quotaRoot, core, requestID)
	if tx := section.Presentation.Transaction; core != nil && tx != nil && tx.CoreEpoch != coreEpoch {
		section, _ = s.DesktopSubscription(ctx, quotaRoot, nil, requestID)
	}
	return section, refusal
}

// containerEvidence sums up what is committed about the registered container
// slots. observedAt is the earliest last observation of those that are not
// proven, and empty if one of them never was or nothing can be said.
type containerEvidence struct{ state, observedAt string }

// readContainerEvidence reads the committed state of every registered
// container slot in one view of the core database, without a scan and
// without the file it is read for. A slot that a later round could not observe
// is partial until the slot itself is proven again. A slot whose evidence is
// missing, contradicts itself or cannot be read allows no conclusion, nor does
// one of another generation than the caller's. A root without slots has nothing to
// withdraw.
func readContainerEvidence(ctx context.Context, stateRoot string, generation store.ServingGeneration) containerEvidence {
	coverage, err := store.ReadRegisteredCoverage(ctx, stateRoot)
	return summarizeContainers(generation, coverage, err)
}

func summarizeContainers(generation store.ServingGeneration, coverage store.RegisteredCoverage, err error) containerEvidence {
	if err != nil || coverage.Epoch != generation.CoreEpoch || coverage.Revision != generation.UsageRevision {
		return containerEvidence{state: "unknown"}
	}
	result := containerEvidence{state: "complete"}
	for _, slot := range coverage.Slots {
		switch {
		case slot.State == store.ContainerCovered:
			continue
		case slot.State != store.ContainerUnavailable && slot.History != store.OpenCodeHistoryPartial:
			return containerEvidence{state: "unknown"}
		}
		if result.state == "complete" {
			if _, err := time.Parse(time.RFC3339Nano, slot.ObservedAt); err == nil {
				result.observedAt = slot.ObservedAt
			}
		} else {
			result.observedAt = earlierObservation(result.observedAt, slot.ObservedAt)
		}
		result.state = "partial"
	}
	return result
}

// RFC3339Nano omits trailing zeros. A missing or invalid bound cannot
// establish an observation, even if the other timestamp is valid.
func earlierObservation(a, b string) string {
	first, err := time.Parse(time.RFC3339Nano, a)
	if err != nil {
		return ""
	}
	second, err := time.Parse(time.RFC3339Nano, b)
	if err != nil {
		return ""
	}
	if second.Before(first) {
		return b
	}
	return a
}

// Slot evidence can weaken a publication or bootstrap, never establish what
// the original inventory did not prove. Warnings are shared by both domains.
func (c containerEvidence) withdraw(result *Result, old, session, through string) (string, string) {
	if old == "unknown" {
		return "unknown", ""
	}
	if old != "complete" && old != session && old != c.state {
		result.Warnings = slices.DeleteFunc(result.Warnings, func(w string) bool { return w == coverageWarning(old) })
	}
	return c.state, earlierObservation(through, c.observedAt)
}

// withdrawCoverage ends what a publication proved about its sources. The file,
// its counted history and any earlier observation bound stay.
func (s *ServingSnapshot) withdrawCoverage(containers containerEvidence) {
	result := Result{Snapshot: s.Payload.Data, Partial: s.Payload.Partial, Warnings: slices.Clone(s.Payload.Warnings)}
	h := &s.Header
	h.UsageCoverage.State, h.DataObservedThrough = containers.withdraw(&result, h.UsageCoverage.State, h.SessionCoverage.State, h.DataObservedThrough)
	h.Freshness = "stale"
	result.warn(coverageWarning(h.UsageCoverage.State))
	withholdUnprovenZero(&result)
	sort.Strings(result.Warnings)
	s.Payload.Data, s.Payload.Partial, s.Payload.Warnings = result.Snapshot, result.Partial, result.Warnings
}

func (s Service) reprojectPriceFreshness(ctx context.Context, db *sql.DB, health *HealthSnapshot, now time.Time) {
	if !health.Available || !slices.ContainsFunc(health.Checks, func(check HealthCheck) bool {
		return check.Name == "price_freshness"
	}) {
		return
	}
	read := s.readPriceFreshnessFacts
	if read == nil {
		read = func(ctx context.Context, db *sql.DB) (usage.PriceFreshnessFacts, error) {
			return usage.ReadPriceFreshnessFacts(ctx, db)
		}
	}
	facts, err := read(ctx, db)
	if err != nil || !facts.Present || !facts.Recognizable {
		return
	}
	fresh := doctor.PriceFreshnessCheck(facts.Inputs(), now)
	replaceHealthRows(health, func(check HealthCheck) (doctor.Check, bool) {
		return fresh, check.Name == fresh.Name
	})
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
	if err = unix.Renameat(directory, name, directory, servingFilename); err != nil {
		return err
	}
	return unix.Fsync(directory)
}
