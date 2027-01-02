package desktop_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Scanruntime builds serving snapshots during integration tests. Stub the
// default probe for the desktop test process, including its subprocesses,
// so those snapshots never consult the installed app or extensions.
func init() {
	doctor.DefaultRegistrationProbe = func(context.Context, bool) doctor.RegistrationDetails {
		return doctor.RegistrationDetails{Applicable: false, ApplicabilityReason: "canonical_host_absent"}
	}
}

const openCodeSchema = `
CREATE TABLE project (id TEXT PRIMARY KEY, name TEXT, worktree TEXT);
CREATE TABLE session_v2 (
	id TEXT PRIMARY KEY, project_id TEXT REFERENCES project(id) ON DELETE CASCADE, time_created INTEGER,
	fork_session_id TEXT, fork_boundary TEXT, tokens_input INTEGER, tokens_output INTEGER,
	tokens_reasoning INTEGER, tokens_cache_read INTEGER, tokens_cache_write INTEGER, title TEXT,
	time_updated INTEGER
);
CREATE TABLE session_message (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES session_v2(id) ON DELETE CASCADE, time_created INTEGER,
	seq INTEGER, type TEXT, data TEXT, time_updated INTEGER, UNIQUE(session_id,seq)
);
INSERT INTO project VALUES ('private-project-id', 'Project Alpha', '/private/source/project');
`

var openCodeRequest = desktop.Request{WireVersion: 1, RecentLimit: desktop.DefaultRecentLimit}
var openCodeSlot = ingest.Container{Client: sourceid.OpenCode, Slot: ingest.OpenCodeDatabaseSlot}

// openCodeReadBudget bounds a read of these tests where the product allows
// 200 ms, its startup identity budget. They hold what a read returns. How soon
// it has to answer is held by the tests of the budget itself, and a busy
// machine misses it.
const openCodeReadBudget = time.Minute

// readOpenCodeHistory is store.ReadOpenCodeHistory within openCodeReadBudget.
// The store takes its 200 ms from no context, so an attempt that used them up
// starts over. Every other answer, and a context that ended, is returned.
func readOpenCodeHistory(ctx context.Context, root string, slot ingest.Container) (store.OpenCodeHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, openCodeReadBudget)
	defer cancel()
	for {
		evidence, err := store.ReadOpenCodeHistory(ctx, root, slot)
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return evidence, err
		}
	}
}

type desktopOpenCodeFixture struct {
	t       *testing.T
	service desktop.Service
	now     time.Time
	path    string
}

func newDesktopOpenCodeFixture(t *testing.T, codex bool) *desktopOpenCodeFixture {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("OpenCode database evidence requires macOS birth times")
	}
	f := &desktopOpenCodeFixture{t: t, now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	home := t.TempDir()
	t.Setenv("HOME", home)
	f.path = filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	f.service = desktop.Service{StateRoot: filepath.Join(home, ".agentdeck"), Home: home, Workdir: home,
		Now: func() time.Time { return f.now }, Location: time.UTC,
		RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails { return doctor.RegistrationDetails{} }}
	desktop.UseOpenCodeHistoryReaderForTest(&f.service, readOpenCodeHistory)
	if codex {
		path := filepath.Join(home, ".codex", "sessions", "healthy.jsonl")
		f.write(path, []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"healthy-codex\"}}\n"+
			"{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"healthy-turn\",\"model\":\"gpt-5\"}}\n"+
			"{\"timestamp\":\"2026-12-08T08:00:00Z\",\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":21,\"output_tokens\":7,\"total_tokens\":28}}}}\n"))
	}
	return f
}

// reading is the context of every read and publication: each identity check
// in it has openCodeReadBudget.
func (f *desktopOpenCodeFixture) reading() context.Context {
	return store.WithServingIdentityBudget(f.t.Context(), openCodeReadBudget)
}

func (f *desktopOpenCodeFixture) write(path string, raw []byte) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *desktopOpenCodeFixture) exec(db *sql.DB, statement string, args ...any) {
	f.t.Helper()
	if _, err := db.ExecContext(f.t.Context(), statement, args...); err != nil {
		f.t.Fatal(err)
	}
}

type openCodeEvent struct {
	session, provider, model string
	when                     time.Time
	input                    int
}

func (f *desktopOpenCodeFixture) create(events ...openCodeEvent) {
	f.t.Helper()
	f.write(f.path, nil)
	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	f.exec(db, openCodeSchema)
	f.add(db, events...)
}

func (f *desktopOpenCodeFixture) add(db *sql.DB, events ...openCodeEvent) {
	f.t.Helper()
	for i, event := range events {
		at := event.when.UnixMilli()
		f.exec(db, `INSERT OR IGNORE INTO session_v2 VALUES (?, 'private-project-id', ?, NULL, NULL, 115, 0, 0, 0, 0, 'private-title', ?)`, event.session, at, at)
		f.exec(db, `INSERT INTO session_message VALUES (?, ?, ?, ?, 'assistant', ?, ?)`, fmt.Sprintf("private-message-%s-%d", event.session, i), event.session, at, i+1,
			fmt.Sprintf(`{"time":{"created":%d,"completed":%d},"model":{"providerID":%q,"id":%q},"finish":"stop","tokens":{"input":%d,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}`,
				at, at+1, event.provider, event.model, event.input), at)
	}
}

func (f *desktopOpenCodeFixture) scan(expected string) {
	f.t.Helper()
	// Under the race detector a scan takes about ten seconds, and several times
	// that on a busy machine. The limit only ends one that hangs.
	ctx, cancel := context.WithTimeout(f.t.Context(), 2*time.Minute)
	defer cancel()
	client := scanruntime.Client{Home: f.service.Home, StateRoot: f.service.StateRoot, ForceLocal: true, Now: f.service.Now}
	for step := range 2 {
		result, err := client.Request(scanruntime.WithScanMigration(ctx), scanruntime.ScopeBoth)
		if err != nil || result.Session.State != "completed" {
			f.t.Fatalf("scan: %+v, %v", result, err)
		}
		core, err := store.OpenReadOnly(ctx, f.service.StateRoot)
		if err != nil {
			f.t.Fatal(err)
		}
		coverage, err := core.ReadSourceCoverage(ctx)
		core.Close()
		if err == nil && coverage.State == expected {
			return
		}
		// ForceLocal returns the roster round separately from its successor.
		// A successful inventory with no issues can still have the staged
		// OpenCode roster to consume on that second request.
		if err != nil || step != 0 || expected != "complete" || len(result.Usage.Issues) != 0 {
			f.t.Fatalf("coverage: %+v, %v; scan %+v", coverage, err, result)
		}
	}
}

func (f *desktopOpenCodeFixture) servingFile() string {
	return filepath.Join(f.service.StateRoot, "desktop-serving-snapshot.json")
}

func (f *desktopOpenCodeFixture) publish(today bool) desktop.ServingSnapshot {
	f.t.Helper()
	snapshot, err := f.service.PublishServingSnapshot(f.reading(), openCodeRequest, today)
	if err != nil {
		f.t.Fatal(err)
	}
	return snapshot
}

func (f *desktopOpenCodeFixture) build() desktop.Result {
	f.t.Helper()
	result, err := f.service.Build(f.reading(), openCodeRequest)
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f *desktopOpenCodeFixture) history(state store.ContainerCoverageState) store.OpenCodeHistory {
	f.t.Helper()
	evidence, err := readOpenCodeHistory(f.t.Context(), f.service.StateRoot, openCodeSlot)
	if err != nil || evidence.State != state {
		f.t.Fatalf("slot evidence: %+v, %v; expected state %d", evidence, err, state)
	}
	return evidence
}

func openCodeUsageScope(t *testing.T, result desktop.Snapshot, client string) usage.PresentationScope {
	t.Helper()
	for _, scope := range result.Usage.Presentation.Scopes {
		if scope.Client == client {
			return scope
		}
	}
	t.Fatalf("missing %q usage scope", client)
	return usage.PresentationScope{}
}

func openCodePeriod(t *testing.T, result desktop.Snapshot, client, key string) usage.PresentationPeriod {
	t.Helper()
	for _, period := range openCodeUsageScope(t, result, client).Periods.Items {
		if period.Period == key {
			return period
		}
	}
	t.Fatalf("missing %s/%s period", client, key)
	return usage.PresentationPeriod{}
}

var openCodeFixtureObservation = regexp.MustCompile(`("as_of": ")20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z"`)

func openCodeFixtureJSON(t *testing.T, envelope desktop.ServingEnvelope) []byte {
	t.Helper()
	// Session-scope identity and subscription identity include machine-specific
	// epochs. Normalize them as in the existing producer goldens.
	if view := envelope.Data.SessionScopeView; view != nil && view.PublicationID != nil {
		copy := *view
		id, generation := "fixture-session-scope-publication", "fixture-session-scope-generation"
		copy.PublicationID = &id
		if copy.GenerationID != nil {
			copy.GenerationID = &generation
		}
		envelope.Data.SessionScopeView = &copy
	}
	if projection := envelope.Data.Subscription.Projection; projection != nil {
		copy := *projection
		copy.CoreEpoch, copy.Boot, copy.Mono = 1, "fixture-boot", 1
		envelope.Data.Subscription.Projection = &copy
	}
	raw, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	// Scanruntime uses wall time for committed observations even with a
	// fixed presentation clock. Only the goldens normalize those timestamps.
	raw = openCodeFixtureObservation.ReplaceAll(raw, []byte(`${1}2026-12-08T10:00:00Z"`))
	return append(raw, '\n')
}

func checkOpenCodeGolden(t *testing.T, byName string, envelope desktop.ServingEnvelope) {
	t.Helper()
	checkOpenCodeFixtureBytes(t, byName, envelope, os.Getenv("AGENTDECK_UPDATE_OPENCODE_FIXTURES") == "1")
}

func checkOpenCodeWidgetGolden(t *testing.T, byName string, envelope desktop.ServingEnvelope) {
	t.Helper()
	checkOpenCodeFixtureBytes(t, byName, envelope, os.Getenv("AGENTDECK_UPDATE_OPENCODE_WIDGET_FIXTURES") == "1")
}

// checkOpenCodeServingGolden freezes a whole serving publication, for a reader
// that also goes by its header. Normalized are the identities of this run, its
// wall times and its revisions: how many commits a scan makes depends on the
// load. The round keeps the order of the publications of one state root. Quota
// is the same in every round.
func checkOpenCodeServingGolden(t *testing.T, name string, round int64, snapshot desktop.ServingSnapshot) {
	t.Helper()
	header, observed := snapshot.Header, "2026-12-08T10:00:00Z"
	header.PublicationID = "fixture-" + name
	header.Generation.StateIdentity, header.Generation.CoreEpoch, header.Generation.SessionEpoch = "fixture-state", 1, 2
	header.Generation.UsageRevision, header.Generation.SessionRevision, header.PricingRevision = round, round, round
	header.ActiveGeneration = fmt.Sprintf("1:%d/2:%d", round, round)
	header.DataObservedThrough = observed
	header.UsageCoverage.InventoryID, header.UsageCoverage.ObservedAt = "fixture-inventory", observed
	header.SessionCoverage.InventoryID, header.SessionCoverage.ObservedAt = "fixture-inventory", observed
	payload := snapshot.Payload
	if projection := payload.Data.Subscription.Projection; projection != nil {
		copy := *projection
		copy.Revision = 1
		payload.Data.Subscription.Projection = &copy
	}
	// On one line, as the producer writes it.
	raw := openCodeJSON(t, struct {
		Header  desktop.ServingHeader `json:"header"`
		Payload json.RawMessage       `json:"payload"`
	}{header, openCodeFixtureJSON(t, payload)})
	checkOpenCodeFixtureFile(t, "serving-opencode-"+name+".json", append(raw, '\n'), os.Getenv("AGENTDECK_UPDATE_OPENCODE_WIDGET_FIXTURES") == "1")
}

func checkOpenCodeFixtureBytes(t *testing.T, byName string, envelope desktop.ServingEnvelope, update bool) {
	t.Helper()
	checkOpenCodeFixtureFile(t, byName, openCodeFixtureJSON(t, envelope), update)
}

func checkOpenCodeFixtureFile(t *testing.T, byName string, raw []byte, update bool) {
	t.Helper()
	path := filepath.Join("..", "..", "desktop", "fixtures", "v1", byName)
	if update {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, expected) {
		first := 0
		for first < min(len(raw), len(expected)) && raw[first] == expected[first] {
			first++
		}
		t.Fatalf("%s differs at byte %d (actual %d, expected %d)", byName, first, len(raw), len(expected))
	}
}

func checkOpenCodeLostZero(t *testing.T, data desktop.Snapshot, partial bool, warnings []string, wantPeriods []string) {
	t.Helper()
	scope := openCodeUsageScope(t, data, "opencode")
	if !partial || !slices.Contains(warnings, "source_coverage_partial") {
		t.Fatalf("lost proof did not become partial: %t %v", partial, warnings)
	}
	var periods, subtotals, pricing []string
	for _, period := range scope.Periods.Items {
		if period.Totals.Events == 0 {
			t.Fatalf("unproven zero: %+v", period)
		}
		periods = append(periods, period.Period)
	}
	for _, subtotal := range data.Usage.Presentation.ClientSubtotals.Items {
		if subtotal.Client == "opencode" {
			subtotals = append(subtotals, subtotal.Period)
		}
	}
	for _, scope := range data.Pricing.Scopes {
		if scope.Client == "opencode" {
			for _, period := range scope.Periods {
				pricing = append(pricing, period.Period)
			}
		}
	}
	if !slices.Equal(periods, wantPeriods) || !slices.Equal(subtotals, wantPeriods) || !slices.Equal(pricing, wantPeriods) ||
		!data.Usage.Presentation.ClientSubtotals.Available || !openCodeUsageScope(t, data, "all").Periods.Available {
		t.Fatalf("periods %v, subtotals %v, pricing %v, want %v", periods, subtotals, pricing, wantPeriods)
	}
	if len(wantPeriods) == 0 {
		if scope.Periods.Available || scope.Daily.Available || scope.Hourly.Available || scope.Quality.Available ||
			scope.Pricing.Available || scope.Rhythm.Available || scope.Periods.Items == nil || scope.Daily.Items == nil ||
			scope.Hourly.Items == nil || scope.Quality.Items == nil || scope.Pricing.Items == nil || scope.Rhythm.Tokens == nil {
			t.Fatalf("expected unavailable families and empty arrays: %+v", scope)
		}
	}
}

func TestOpenCodeDesktopUsageZeroThenMissing(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.scan("complete")
	legacy := f.publish(false)
	if legacy.Payload.Partial || bytes.Contains(openCodeFixtureJSON(t, legacy.Payload), []byte(`"opencode"`)) {
		t.Fatalf("unregistered OpenCode changed the old publication: %v", legacy.Payload.Warnings)
	}

	f.create()
	f.scan("complete")
	proof := f.history(store.ContainerCovered)
	zero := f.publish(false)
	if zero.Payload.Partial || zero.Header.UsageCoverage.State != "complete" {
		t.Fatalf("zero publication: %+v %v", zero.Header, zero.Payload.Warnings)
	}
	for _, key := range []string{"today", "7d", "30d"} {
		period := openCodePeriod(t, zero.Payload.Data, "opencode", key)
		index := slices.IndexFunc(zero.Payload.Data.Usage.Presentation.ClientSubtotals.Items, func(item usage.PresentationClientSubtotal) bool {
			return item.Client == "opencode" && item.Period == key && item.Value.Events == 0
		})
		if period.Totals.Events != 0 || period.Totals.Tokens != 0 || index < 0 {
			t.Fatalf("without a measured zero in %s", key)
		}
	}
	if today := f.publish(true); openCodePeriod(t, today.Payload.Data, "opencode", "today").Totals.Events != 0 {
		t.Fatal("Today did not keep the proved zero")
	}
	// The fixture replaces the reader of the slot. The service's own one has
	// to prove the same history, in any build in which its time was enough.
	own := f.service
	desktop.UseOpenCodeHistoryReaderForTest(&own, nil)
	for until := time.Now().Add(openCodeReadBudget); ; {
		result, err := own.Build(f.reading(), openCodeRequest)
		if err != nil {
			t.Fatal(err)
		}
		history := openCodeUsageScope(t, result.Snapshot, "opencode").OpenCodeHistory
		if history != nil && history.State == "complete" && history.AsOf != nil && *history.AsOf == proof.HistoryObservedAt {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the service's own reader did not prove the slot: %+v, want %s", history, proof.HistoryObservedAt)
		}
	}
	checkOpenCodeGolden(t, "snapshot-opencode-zero.json", zero.Payload)
	checkOpenCodeServingGolden(t, "zero", 1, zero)

	file := f.servingFile()
	old, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	f.scan("partial")
	// Model exit after the coverage commit and before replacing the file.
	// ForceLocal normally publishes the new file as part of its round.
	f.write(file, old)
	missingProof := f.history(store.ContainerUnavailable)
	if missingProof.Failure != store.ContainerMissing || missingProof.ObservedAt != proof.ObservedAt || missingProof.Revision <= proof.Revision {
		t.Fatalf("coverage did not commit failure with the original observation: %+v", missingProof)
	}
	cold, err := f.service.ReadServingSnapshot(f.reading())
	if err != nil || cold.Header.PublicationID != zero.Header.PublicationID || cold.Header.Freshness != "stale" ||
		!bytes.Equal(openCodeJSON(t, cold.Payload.Data.Usage), openCodeJSON(t, zero.Payload.Data.Usage)) {
		t.Fatalf("cold read lost the original nested usage: %+v %v", cold.Header, err)
	}
	if err := f.service.PublishDerivedSnapshotCache(f.reading(), 1); err != nil {
		t.Fatal(err)
	}
	cached := f.build()
	if !cached.DerivedCacheHit {
		t.Fatal("direct snapshot did not hit the derived cache")
	}
	checkOpenCodeLostZero(t, cached.Snapshot, cached.Partial, cached.Warnings, nil)
	for _, today := range []bool{true, false} {
		snapshot := f.publish(today)
		checkOpenCodeLostZero(t, snapshot.Payload.Data, snapshot.Payload.Partial, snapshot.Payload.Warnings, nil)
		if snapshot.Header.UsageCoverage.State != "partial" || openCodePeriod(t, snapshot.Payload.Data, "all", "today").Totals.Tokens != 28 {
			t.Fatalf("missing source changed All or the serving header: %+v", snapshot.Header)
		}
		if !today {
			checkOpenCodeGolden(t, "snapshot-opencode-missing.json", snapshot.Payload)
			read, err := f.service.ReadServingSnapshot(f.reading())
			if err != nil || read.Header.PublicationID != snapshot.Header.PublicationID || read.Header.UsageCoverage.State != "partial" {
				t.Fatalf("replacement cold read: %+v %v", read.Header, err)
			}
			checkOpenCodeServingGolden(t, "missing", 2, read)
		}
	}

	f.write(f.path, []byte("not an SQLite database"))
	f.scan("partial")
	if state := f.history(store.ContainerUnavailable); state.Failure != store.ContainerUnreadable || state.ObservedAt != proof.ObservedAt {
		t.Fatalf("unreadable source: %+v", state)
	}
	unreadable := f.build()
	checkOpenCodeLostZero(t, unreadable.Snapshot, unreadable.Partial, unreadable.Warnings, nil)
}

func TestOpenCodeDesktopUsageReadableReplacementAndRetainedHistory(t *testing.T) {
	for name, missingBetweenScans := range map[string]bool{"direct-replacement": false, "missing-between-scans": true} {
		t.Run(name, func(t *testing.T) {
			f := newDesktopOpenCodeFixture(t, true)
			f.create(openCodeEvent{"shared-id", "provider-a", "model-x", f.now.AddDate(0, 0, -1), 115})
			f.scan("complete")
			first := f.history(store.ContainerCovered)
			if err := os.Rename(f.path, f.path+".away"); err != nil {
				t.Fatal(err)
			}
			if missingBetweenScans {
				f.now = f.now.Add(time.Minute)
				f.scan("partial")
				history := f.publish(false)
				checkOpenCodeLostZero(t, history.Payload.Data, history.Payload.Partial, history.Payload.Warnings, []string{"7d", "30d"})
				for _, period := range []string{"7d", "30d"} {
					if got := openCodePeriod(t, history.Payload.Data, "opencode", period).Totals; got.Tokens != 115 || got.Events != 1 {
						t.Fatalf("retained %s: %+v", period, got)
					}
				}
				today := f.publish(true)
				checkOpenCodeLostZero(t, today.Payload.Data, today.Payload.Partial, today.Payload.Warnings, nil)
			}

			f.create(openCodeEvent{"replacement-id", "provider-b", "model-x", f.now.Add(-time.Hour), 115})
			f.now = f.now.Add(time.Minute)
			f.scan("complete")
			newProof := f.history(store.ContainerCovered)
			if newProof.Version <= first.Version || newProof.ObservedAt <= first.ObservedAt {
				t.Fatalf("new database reused the old proof: %+v then %+v", first, newProof)
			}
			snapshot := f.publish(false)
			if snapshot.Payload.Partial || slices.Contains(snapshot.Payload.Warnings, "source_coverage_partial") {
				t.Fatalf("readable replacement is partial: %v", snapshot.Payload.Warnings)
			}
			for _, period := range []string{"7d", "30d"} {
				if got := openCodePeriod(t, snapshot.Payload.Data, "opencode", period).Totals; got.Tokens != 230 || got.Events != 2 {
					t.Fatalf("replacement %s: %+v", period, got)
				}
			}
			if got := openCodePeriod(t, snapshot.Payload.Data, "opencode", "today").Totals; got.Tokens != 115 || got.Events != 1 {
				t.Fatalf("replacement today: %+v", got)
			}
		})
	}
}

func TestOpenCodeDesktopUsageMixedReconciliation(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	at := f.now.Add(-time.Hour)
	f.create(openCodeEvent{"private-ready", "provider-a", "model-x", at, 115},
		openCodeEvent{"private-pending", "provider-b", "model-x", at, 115},
		openCodeEvent{"private-limited", "other-provider", "other-model", at, 0})
	f.scan("complete")

	// Freeze current outcomes independently of history. The scanner has
	// already committed the real roster, accounting and verification evidence.
	// Task 6 tests exercise how retries turn into the confirmed limit.
	core, err := store.Open(f.t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for session, status := range map[string][2]string{
		"private-pending": {"pending", usage.CurrentViewTimeout},
		"private-limited": {"unavailable", usage.CurrentViewLimit},
	} {
		f.exec(core.DB, `UPDATE opencode_session_state SET current_status=?,current_reason=? WHERE source_key=(
			SELECT path FROM usage_source_files WHERE session_id=? AND client='opencode')`, status[0], status[1], session)
	}
	snapshot := f.publish(false)
	if snapshot.Payload.Partial || snapshot.Header.UsageCoverage.State != "complete" {
		t.Fatalf("current reconciliation changed historical coverage: %+v %v", snapshot.Header, snapshot.Payload.Warnings)
	}
	checkOpenCodeGolden(t, "snapshot-opencode-reconciliation-mixed.json", snapshot.Payload)
	raw := openCodeFixtureJSON(t, snapshot.Payload)
	for _, forbidden := range []string{"private-ready", "private-pending", "private-limited", "private-message", "private-project-id", "/private/source", "private-title", f.service.Home} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatalf("public v1 leaked %q", forbidden)
		}
	}
	var decoded struct {
		Data struct {
			Usage struct {
				Presentation struct {
					Scopes []struct {
						Client         string
						History        *usage.OpenCodeHistoryCoverage `json:"history_coverage"`
						Reconciliation *struct {
							State, Reason string
							AsOf          *string `json:"as_of"`
							Pending       *int    `json:"pending_count"`
							Unavailable   *int    `json:"unavailable_count"`
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, scope := range decoded.Data.Usage.Presentation.Scopes {
		if scope.Client != "opencode" && scope.Client != "all" {
			if scope.History != nil || scope.Reconciliation != nil {
				t.Fatalf("OpenCode metadata appeared in %s", scope.Client)
			}
			continue
		}
		r := scope.Reconciliation
		if scope.History == nil || scope.History.State != "complete" || r == nil || r.Pending == nil || *r.Pending != 1 ||
			r.Unavailable == nil || *r.Unavailable != 1 || r.State != "unavailable" || r.Reason != usage.CurrentViewLimit || r.AsOf == nil {
			t.Fatalf("%s mixed status: %+v, history %+v", scope.Client, r, scope.History)
		}
	}
	period := openCodePeriod(t, snapshot.Payload.Data, "opencode", "today")
	if period.UsageProjects == nil || period.UsageProjects.Count == nil || *period.UsageProjects.Count != 1 ||
		!slices.Equal(period.UsageProjects.Labels, []string{"Project Alpha"}) || period.Totals.Tokens != 230 {
		t.Fatalf("project or totals: %+v", period)
	}
	if len(raw) > 8<<20 {
		t.Fatalf("public fixture exceeds the App Group byte limit: %d", len(raw))
	}
	if strings.Count(string(raw), `"model_id": "model-x"`) == 0 {
		t.Fatal("missing native model extension")
	}
	read, err := f.service.ReadServingSnapshot(f.reading())
	if err != nil || !bytes.Equal(raw, openCodeFixtureJSON(t, read.Payload)) {
		t.Fatalf("serving round trip changed the wire usage: %v", err)
	}
}

func openCodeJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOpenCodeDesktopUsageUnconfirmedEvidence(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create()
	f.scan("complete")
	initial := f.history(store.ContainerCovered)
	core, err := store.Open(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	f.exec(core.DB, `UPDATE logical_container_registrations SET coverage_digest='contradictory' WHERE client='opencode'`)
	current := f.history(store.ContainerUnconfirmed)
	if current.Failure != "" || current.ObservedAt != initial.ObservedAt {
		t.Fatalf("conflicting evidence was treated as a failure: %+v", current)
	}
	result := f.build()
	scope := openCodeUsageScope(t, result.Snapshot, "opencode")
	if !result.Partial || !slices.Contains(result.Warnings, "source_coverage_unknown") || slices.Contains(result.Warnings, "source_coverage_partial") ||
		scope.Periods.Available || len(scope.Periods.Items) != 0 || scope.OpenCodeHistory == nil || scope.OpenCodeHistory.State != "unavailable" {
		t.Fatalf("conflicting evidence appears complete or committed partial: %v %+v", result.Warnings, scope)
	}
	f.exec(core.DB, `UPDATE logical_container_registrations SET coverage_digest=?,availability_revision=(SELECT revision FROM serving_generation)+100 WHERE client='opencode'`, ingest.NewDomainManifest(ingest.DomainUsage, nil).MembersDigest)
	f.history(store.ContainerUnconfirmed)
	conflict := f.build()
	if !slices.Contains(conflict.Warnings, "source_coverage_unknown") || slices.Contains(conflict.Warnings, "source_coverage_partial") ||
		openCodeUsageScope(t, conflict.Snapshot, "opencode").Periods.Available {
		t.Fatalf("revision conflict was displayed as committed coverage: %v", conflict.Warnings)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	if evidence, err := store.ReadOpenCodeHistory(ctx, f.service.StateRoot, openCodeSlot); err == nil || evidence.State != store.ContainerUnconfirmed || evidence.Failure != "" {
		t.Fatalf("timed-out query returned committed coverage: %+v, %v", evidence, err)
	}
}

func TestOpenCodeDesktopUsageWireModelIdentity(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	at := f.now.Add(-time.Hour)
	f.create(openCodeEvent{"one", "huggingface", "a%2Fsame%model", at, 115}, openCodeEvent{"two", "huggingface", "a/same%model", at, 115})
	f.scan("complete")
	snapshot := f.publish(false).Payload.Data
	assertKeys := func(data desktop.Snapshot, price bool) {
		t.Helper()
		var wire struct {
			Usage struct {
				Presentation struct {
					Scopes []struct {
						Client  string
						Periods struct {
							Items []struct {
								Models []struct {
									Client, Model string
									ProviderID    string `json:"provider_id"`
									ModelID       string `json:"model_id"`
									Value         usage.PresentationDisplayValue
								}
							}
						}
					}
				}
			}
			Pricing *struct {
				Scopes []struct {
					Client  string
					Periods []struct {
						Models []struct {
							Key, Client, Model string
							ProviderID         string `json:"provider_id"`
							ModelID            string `json:"model_id"`
							Tokens             int64
						}
					}
				}
			}
		}
		if err := json.Unmarshal(openCodeJSON(t, data), &wire); err != nil {
			t.Fatal(err)
		}
		want := []string{"huggingface/a%252Fsame%25model", "huggingface/a%2Fsame%25model"}
		for _, scope := range wire.Usage.Presentation.Scopes {
			if scope.Client == "all" || scope.Client == "opencode" {
				var keys []string
				for _, row := range scope.Periods.Items[0].Models {
					if row.Client != "opencode" || row.ProviderID == "" || row.ModelID == "" || row.Value.Tokens != 115 {
						t.Fatalf("legacy/native base row: %+v", row)
					}
					keys = append(keys, row.Client+"/"+row.Model)
				}
				slices.Sort(keys)
				if !slices.Equal(keys, []string{"opencode/" + want[0], "opencode/" + want[1]}) {
					t.Fatalf("%s/%v fallback IDs: %v", scope.Client, price, keys)
				}
			}
		}
		if !price {
			if wire.Pricing != nil {
				t.Fatal("missing price projection was synthesized")
			}
			return
		}
		if wire.Pricing == nil {
			t.Fatal("missing price projection")
		}
		for _, scope := range wire.Pricing.Scopes {
			if scope.Client == "all" || scope.Client == "opencode" {
				var keys []string
				for _, row := range scope.Periods[0].Models {
					if row.Key != row.Model || row.Client != "opencode" || row.ProviderID == "" || row.ModelID == "" || row.Tokens != 115 {
						t.Fatalf("legacy/native priced row: %+v", row)
					}
					keys = append(keys, row.Key)
				}
				slices.Sort(keys)
				if !slices.Equal(keys, want) {
					t.Fatalf("%s priced IDs: %v", scope.Client, keys)
				}
			}
		}
	}
	assertKeys(snapshot, true)
	// A reader must preserve the compatible label and key if optional
	// native identity is missing or contradicts the qualified label.
	original := openCodeJSON(t, snapshot)
	for _, extension := range [][]byte{nil, []byte(`,"model_id":"wrong"`)} {
		edited := bytes.ReplaceAll(original, []byte(`,"model_id":"a/same%model"`), extension)
		var fallback desktop.Snapshot
		if err := json.Unmarshal(edited, &fallback); err != nil {
			t.Fatal(err)
		}
		for _, row := range openCodePeriod(t, fallback, "opencode", "today").Models {
			if row.ProviderID == "" && row.Model != "huggingface/a%2Fsame%25model" {
				t.Fatalf("broken optional identity changed the fallback label: %+v", row)
			}
		}
		reencoded := openCodeJSON(t, fallback)
		if bytes.Count(reencoded, []byte(`"model":"huggingface/a%2Fsame%25model"`)) == 0 ||
			bytes.Contains(reencoded, []byte(`"model_id":"wrong"`)) || bytes.Contains(reencoded, []byte(`"model_id":"a/same%model"`)) {
			t.Fatal("fallback re-encoding changed the compatible row")
		}
	}
	if total := openCodePeriod(t, snapshot, "all", "today").Totals; total.Events != 2 || total.Tokens != 230 {
		t.Fatalf("same apparent labels merged or duplicated: %+v", total)
	}
	snapshot.Pricing = nil
	assertKeys(snapshot, false)
}

func TestOpenCodeDesktopUsageClaudeCoverageParity(t *testing.T) {
	for _, tc := range []struct {
		client   string
		retained bool
	}{{"claude", false}, {"opencode", false}, {"claude", true}, {"opencode", true}} {
		t.Run(fmt.Sprintf("%s/retained=%t", tc.client, tc.retained), func(t *testing.T) {
			f := newDesktopOpenCodeFixture(t, true)
			at := f.now.AddDate(0, 0, -1)
			claude := filepath.Join(f.service.Home, ".claude", "projects", "project", "retained.jsonl")
			var retained []string
			var historicalTokens int64
			if tc.retained {
				f.write(claude, fmt.Appendf(nil, `{"type":"assistant","sessionId":"retained","requestId":"request","timestamp":%q,"message":{"role":"assistant","id":"message","model":"model-x","usage":{"input_tokens":115,"output_tokens":0}}}`+"\n", at.Format(time.RFC3339)))
				f.create(openCodeEvent{"retained", "provider-a", "model-x", at, 115})
				historicalTokens = 115
				retained = []string{"7d", "30d"}
			} else {
				f.write(claude, []byte(`{"type":"user","uuid":"user","sessionId":"empty","timestamp":"2026-12-07T11:00:00Z","message":{"role":"user","content":"fixture"}}`+"\n"))
				f.create()
			}
			f.scan("complete")
			original := f.publish(false)
			body, err := os.ReadFile(f.servingFile())
			if err != nil {
				t.Fatal(err)
			}
			if tc.client == "claude" {
				if err := os.Chmod(claude, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(claude, 0o600) })
			} else {
				f.write(f.path, []byte("unreadable SQLite file"))
			}
			f.scan("partial")
			f.write(f.servingFile(), body)
			cold, err := f.service.ReadServingSnapshot(f.reading())
			if err != nil || cold.Header.PublicationID != original.Header.PublicationID || cold.Header.Freshness != "stale" ||
				!bytes.Equal(openCodeJSON(t, cold.Payload.Data.Usage), openCodeJSON(t, original.Payload.Data.Usage)) ||
				!bytes.Equal(openCodeJSON(t, cold.Payload.Data.Pricing), openCodeJSON(t, original.Payload.Data.Pricing)) {
				t.Fatalf("old nested usage: %+v, %v", cold.Header, err)
			}
			replacement := f.publish(false)
			if !replacement.Payload.Partial || replacement.Header.UsageCoverage.State != "partial" ||
				!slices.Contains(replacement.Payload.Warnings, "source_coverage_partial") {
				t.Fatalf("new coverage did not show partial: %+v %v", replacement.Header, replacement.Payload.Warnings)
			}
			for _, check := range []struct {
				client, period string
				tokens         int64
			}{{"all", "today", 28}, {"codex", "today", 28}, {"all", "7d", 28 + 2*historicalTokens}} {
				if got := openCodePeriod(t, replacement.Payload.Data, check.client, check.period).Totals.Tokens; got != check.tokens {
					t.Fatalf("%s/%s tokens=%d, wanted %d", check.client, check.period, got, check.tokens)
				}
			}
			if tc.retained {
				checkOpenCodeWidgetGolden(t, "snapshot-opencode-retained-"+tc.client+"-unavailable.json", replacement.Payload)
				for _, client := range []string{"claude", "opencode"} {
					if got := openCodePeriod(t, replacement.Payload.Data, client, "7d").Totals.Tokens; got != historicalTokens {
						t.Fatalf("%s retained %d of %d tokens", client, got, historicalTokens)
					}
				}
			}
			if tc.client == "opencode" {
				checkOpenCodeLostZero(t, replacement.Payload.Data, replacement.Payload.Partial, replacement.Payload.Warnings, retained)
			} else if history := openCodeUsageScope(t, replacement.Payload.Data, "opencode").OpenCodeHistory; history == nil || history.State != "complete" {
				t.Fatalf("Claude failure affected the healthy OpenCode range: %+v", history)
			}
			if !tc.retained {
				failed := openCodeUsageScope(t, replacement.Payload.Data, tc.client)
				if failed.Periods.Available || failed.Daily.Available || failed.Quality.Available || failed.Pricing.Available {
					t.Fatalf("%s unreadable range with no retained rows was available: %+v", tc.client, failed)
				}
			}
			read, err := f.service.ReadServingSnapshot(f.reading())
			if err != nil || read.Header.PublicationID != replacement.Header.PublicationID || read.Header.UsageCoverage.State != "partial" {
				t.Fatalf("cold read did not move to the new publication: %+v %v", read.Header, err)
			}
			if tc.retained {
				// Both subtests start from the same publication.
				checkOpenCodeServingGolden(t, "retained", 1, original)
				checkOpenCodeServingGolden(t, "retained-"+tc.client+"-unavailable", 2, read)
			}
		})
	}
}

func TestOpenCodeDesktopUsagePricingAndOracle(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	codex := filepath.Join(f.service.Home, ".codex", "sessions", "healthy.jsonl")
	log, err := os.ReadFile(codex)
	if err != nil {
		t.Fatal(err)
	}
	log = bytes.ReplaceAll(log, []byte(`"gpt-5"`), []byte(`"catalog-desktop-fixture"`))
	log = bytes.ReplaceAll(log, []byte(`"input_tokens":21,"output_tokens":7,"total_tokens":28`), []byte(`"input_tokens":300,"output_tokens":0,"total_tokens":300`))
	f.write(codex, log)
	at := f.now.Add(-time.Hour)
	f.create(
		openCodeEvent{"cost-a", "provider-a", "model-x", at.Add(-time.Hour), 76},
		openCodeEvent{"cost-a", "provider-a", "model-x", at, 39},
		openCodeEvent{"cost-b", "provider-b", "model-x", at, 115},
	)
	f.scan("complete")

	core, err := store.Open(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	calculator := usage.New(core, f.service.Home)
	calculator.Now = f.service.Now
	if err := calculator.ImportOfficialCatalog(t.Context(), []byte(`{
		"catalog_version":"fixture-desktop-cost","schema_version":1,"currency":"USD","models":{
			"catalog-desktop-fixture":{"provider":"openai","effective_from":"2026-10-01T00:00:00Z",
			"prices_per_million":{"input":"2000","output":"2000","cache_read":"2000","cache_write":"2000"}}
		}
	}`), "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
	f.exec(core.DB, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.pricing_evidence.actual_model','catalog-desktop-fixture')
		WHERE json_extract(facts_json,'$.opencode.provider_id')='provider-a'`)
	f.exec(core.DB, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact)
		VALUES (810,'codex','official','1','2026-12-08T00:00:00Z',1)`)
	f.exec(core.DB, `UPDATE usage_events SET run_id=810 WHERE client='codex'`)

	// The unrelated Codex fact commit moves the serving vector without a
	// new observation of the OpenCode slot.
	oldObservation := f.history(store.ContainerCovered).HistoryObservedAt
	if current := openCodeUsageScope(t, f.build().Snapshot, "opencode").OpenCodeHistory; current == nil ||
		current.AsOf == nil || *current.AsOf != oldObservation {
		t.Fatalf("unrelated projection moved the OpenCode observation: %+v", current)
	}

	oracle, err := calculator.Presentation(t.Context(), f.now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.PublishDerivedSnapshotCache(f.reading(), 1); err != nil {
		t.Fatal(err)
	}
	fast := f.build()
	if !fast.DerivedCacheHit {
		t.Fatal("direct publication did not use the derived cache")
	}
	todayOracle, err := calculator.TodayPresentation(t.Context(), f.now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	full := f.publish(false)
	for _, publication := range []struct {
		name     string
		snapshot func() desktop.Snapshot
		oracle   usage.PresentationReport
	}{
		{"derived-cache", func() desktop.Snapshot { return fast.Snapshot }, oracle},
		{"full", func() desktop.Snapshot { return f.publish(false).Payload.Data }, oracle},
		{"today", func() desktop.Snapshot { return f.publish(true).Payload.Data }, todayOracle},
	} {
		t.Run(publication.name, func(t *testing.T) {
			snapshot := publication.snapshot()
			for _, expected := range []struct{ client, api, paid string }{
				{"opencode", "0.230000000", "0.000000000"}, {"all", "0.830000000", "0.600000000"},
			} {
				totals := openCodePeriod(t, snapshot, expected.client, "today").Totals
				if totals.ProviderCost != nil || totals.KnownProviderCost != expected.paid {
					t.Fatalf("%s provider known subtotal: %+v", expected.client, totals)
				}
				period := openCodePricingPeriod(t, snapshot.Pricing, expected.client, "today")
				status, currency, amount := period.Pricing.DisplayAPI()
				if status != "partial" || currency != "USD" || amount != expected.api {
					t.Fatalf("%s API pricing: %s %s %s, want %s", expected.client, status, currency, amount, expected.api)
				}
			}
			if !bytes.Equal(openCodeJSON(t, publication.oracle.RequestPricing), openCodeJSON(t, snapshot.Pricing)) ||
				!bytes.Equal(openCodeJSON(t, publication.oracle.Scopes), openCodeJSON(t, snapshot.Usage.Presentation.Scopes)) {
				t.Fatal("usage or pricing differs from the corresponding oracle")
			}
			checkOpenCodePricingFallback(t, snapshot)
			scope := openCodeUsageScope(t, snapshot, "opencode")
			index := slices.IndexFunc(scope.Pricing.Items, func(item usage.PresentationPricingItem) bool {
				return item.Period == "today"
			})
			if index < 0 || scope.Pricing.Items[index].PricedEvents != 2 || scope.Pricing.Items[index].UnpricedEvents != 1 {
				t.Fatalf("OpenCode did not publish the expected 2/3 catalog coverage: %+v", scope.Pricing)
			}
			if totals := openCodePeriod(t, snapshot, "opencode", "today").Totals; totals.Tokens != 230 || totals.Events != 3 {
				t.Fatalf("OpenCode model usage was duplicated or lost: %+v", totals)
			}
		})
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-pricing.json", full.Payload)
	withoutPricing := full.Payload
	withoutPricing.Data.Pricing = nil
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-pricing-fallback.json", withoutPricing)
}

// createWidgetGeometry gives OpenCode four model rows at one time, the most a
// medium composition card shows.
func (f *desktopOpenCodeFixture) createWidgetGeometry(at time.Time) {
	f.t.Helper()
	f.create(
		openCodeEvent{"geometry-ready", "provider-a", "model-x", at, 115},
		openCodeEvent{"geometry-pending", "provider-b", "model-x", at, 115},
		openCodeEvent{"geometry-limited", "provider-c", "model-y", at, 0},
		openCodeEvent{"geometry-ready", "provider-d", "model-z", at, 0},
	)
}

// addWidgetGeometryPeers gives Claude and Antigravity usage today, so that
// every comparison row beside Codex is a full one.
func (f *desktopOpenCodeFixture) addWidgetGeometryPeers(db *sql.DB) {
	f.t.Helper()
	at := f.now.Add(-time.Hour)
	for _, client := range []string{"claude", "antigravity"} {
		id := "widget-geometry-" + client
		f.exec(db, `INSERT INTO usage_events
			(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset,turn_index)
			VALUES (?,?,?,?,?,'public-shared-model',80,20,?,0,0)`, id, client, id, id, at.UTC().Format(time.RFC3339), id)
	}
}

func (f *desktopOpenCodeFixture) leaveWidgetGeometryUnreconciled(db *sql.DB) {
	f.t.Helper()
	f.exec(db, `UPDATE opencode_session_state SET current_status=?,current_reason=? WHERE source_key=(
		SELECT path FROM usage_source_files WHERE session_id='geometry-pending' AND client='opencode')`,
		"pending", usage.CurrentViewTimeout)
	f.exec(db, `UPDATE opencode_session_state SET current_status=?,current_reason=? WHERE source_key=(
		SELECT path FROM usage_source_files WHERE session_id='geometry-limited' AND client='opencode')`,
		"unavailable", usage.CurrentViewLimit)
}

func (f *desktopOpenCodeFixture) openCore() *store.Store {
	f.t.Helper()
	core, err := store.Open(f.t.Context(), f.service.StateRoot)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { core.Close() })
	return core
}

// checkWidgetGeometry holds the readings that make a publication a worst case
// for the Widget layout, then compares it with its frozen file.
func checkWidgetGeometry(t *testing.T, name string, payload desktop.ServingEnvelope, period, history string, counts *[2]int) {
	t.Helper()
	for _, client := range []string{"codex", "claude", "antigravity"} {
		if usage := openCodePeriod(t, payload.Data, client, "today"); usage.Totals.Tokens <= 0 {
			t.Fatalf("missing geometry stress data for %s: %+v", client, usage.Totals)
		}
	}
	if usage := openCodePeriod(t, payload.Data, "opencode", period); usage.Totals.Tokens != 230 || len(usage.Models) != 4 {
		t.Fatalf("expected four model rows and 230 OpenCode tokens: %+v", usage)
	}
	var wire struct {
		Usage struct {
			Presentation struct {
				Scopes []struct {
					Client         string
					History        *usage.OpenCodeHistoryCoverage `json:"history_coverage"`
					Reconciliation *struct {
						Pending     *int `json:"pending_count"`
						Unavailable *int `json:"unavailable_count"`
					}
				}
			}
		}
	}
	if err := json.Unmarshal(openCodeJSON(t, payload.Data), &wire); err != nil {
		t.Fatal(err)
	}
	for _, scope := range wire.Usage.Presentation.Scopes {
		if scope.Client != "opencode" {
			continue
		}
		if scope.History == nil || scope.History.State != history || scope.History.AsOf == nil || scope.Reconciliation == nil {
			t.Fatalf("history %+v, reconciliation %+v, want %s", scope.History, scope.Reconciliation, history)
		}
		pending, unavailable := scope.Reconciliation.Pending, scope.Reconciliation.Unavailable
		if counts == nil && (pending != nil || unavailable != nil) ||
			counts != nil && (pending == nil || unavailable == nil || *unavailable != counts[0] || *pending != counts[1]) {
			t.Fatalf("reconciliation counts %v %v, want %v", unavailable, pending, counts)
		}
		checkOpenCodeWidgetGolden(t, name, payload)
		return
	}
	t.Fatal("no OpenCode scope was published")
}

func TestOpenCodeDesktopUsageWidgetMixedGeometry(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.createWidgetGeometry(f.now.Add(-time.Hour))
	f.scan("complete")
	core := f.openCore()
	f.addWidgetGeometryPeers(core.DB)
	// The usual state has nothing to disclose, and is no smaller.
	checkWidgetGeometry(t, "snapshot-opencode-widget-four-usage.json", f.publish(false).Payload, "today", "complete", &[2]int{0, 0})

	f.leaveWidgetGeometryUnreconciled(core.DB)
	checkWidgetGeometry(t, "snapshot-opencode-widget-mixed-geometry.json", f.publish(false).Payload, "today", "complete", &[2]int{1, 1})
}

// The source can no longer be read. The counted history stays with the time it
// was observed, and no session count is known.
func TestOpenCodeDesktopUsageWidgetObservedGeometry(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.createWidgetGeometry(f.now.Add(-time.Hour))
	f.scan("complete")
	f.write(f.path, []byte("unreadable SQLite file"))
	f.scan("partial")
	f.addWidgetGeometryPeers(f.openCore().DB)
	checkWidgetGeometry(t, "snapshot-opencode-widget-observed-geometry.json", f.publish(false).Payload, "today", "partial", nil)
}

// During the scan that recovers a failed source, the kept observation time and
// the counts of sessions that still wait are known at once.
func TestOpenCodeDesktopUsageWidgetRecoveryGeometry(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.createWidgetGeometry(f.now.AddDate(0, 0, -1))
	f.scan("complete")
	core := f.openCore()
	f.addWidgetGeometryPeers(core.DB)
	f.leaveWidgetGeometryUnreconciled(core.DB)
	// The answer of the cold reader in the recovery cases of
	// TestServingColdReadDuringAnImport, over this slot's real generation.
	desktop.UseOpenCodeHistoryReaderForTest(&f.service, func(ctx context.Context, root string, slot ingest.Container) (store.OpenCodeHistory, error) {
		evidence, err := readOpenCodeHistory(ctx, root, slot)
		evidence.State, evidence.Failure = store.ContainerUnavailable, store.ContainerUnreadable
		evidence.History = store.OpenCodeHistoryPartial
		return evidence, err
	})
	payload := f.publish(false).Payload
	if slices.ContainsFunc(openCodeUsageScope(t, payload.Data, "opencode").Periods.Items, func(period usage.PresentationPeriod) bool { return period.Period == "today" }) {
		t.Fatal("a partial history published an unproven zero for today")
	}
	checkWidgetGeometry(t, "snapshot-opencode-widget-recovery-geometry.json", payload, "7d", "partial", &[2]int{1, 1})
}

// While the history is imported for the first time, only today is published.
// No shorter window stands for the missing ones, and a client that was last
// used on an earlier day has nothing at all.
func TestOpenCodeDesktopUsageWidgetFirstImport(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.createWidgetGeometry(f.now.Add(-time.Hour))
	f.scan("complete")
	db := f.openCore().DB
	f.addWidgetGeometryPeers(db)
	f.exec(db, `UPDATE usage_events SET event_at=? WHERE client='antigravity'`, f.now.AddDate(0, 0, -3).Format(time.RFC3339))

	payload := f.publish(true).Payload
	if !payload.Partial {
		t.Fatalf("today alone was published as a whole snapshot: %v", payload.Warnings)
	}
	for client, tokens := range map[string]int64{"all": 358, "codex": 28, "claude": 100, "opencode": 230, "antigravity": 0} {
		scope := openCodeUsageScope(t, payload.Data, client)
		if scope.Rhythm.Available {
			t.Fatalf("%s: one day published a rhythm", client)
		}
		if tokens == 0 {
			if scope.Periods.Available || scope.Quality.Available || scope.Daily.Available {
				t.Fatalf("%s: usage of an earlier day was published: %+v", client, scope)
			}
			continue
		}
		if len(scope.Periods.Items) != 1 || scope.Periods.Items[0].Period != "today" || scope.Periods.Items[0].Totals.Tokens != tokens ||
			len(scope.Daily.Items) != 1 || !scope.Quality.Available {
			t.Fatalf("%s: want today alone with %d tokens: %+v", client, tokens, scope)
		}
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-first-import.json", payload)
}

func TestOpenCodeDesktopUsageWidgetZeroEvent(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create(openCodeEvent{"zero-event", "provider-a", "model-x", f.now.Add(-time.Hour), 0})
	f.scan("complete")
	payload := f.publish(false).Payload
	totals := openCodePeriod(t, payload.Data, "opencode", "today").Totals
	if totals.Tokens != 0 || totals.Events != 1 {
		t.Fatalf("expected one measured zero-token event: %+v", totals)
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-zero-event.json", payload)
}

// Calls without tokens that a scan adds to days already published. No card gets
// another token, and today's hours stay the same.
func TestOpenCodeDesktopUsageWidgetLateZeroCalls(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create()
	f.scan("complete")
	checkOpenCodeGolden(t, "snapshot-opencode-zero.json", f.publish(false).Payload)

	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, late := range []struct {
		name          string
		days          int
		month, active int64
	}{
		{"quarter", 45, 0, 1},
		{"month", 10, 1, 2},
	} {
		f.add(db, openCodeEvent{"late-" + late.name, "provider-a", "model-x", f.now.AddDate(0, 0, -late.days), 0})
		f.scan("complete")
		payload := f.publish(false).Payload
		scope := openCodeUsageScope(t, payload.Data, "opencode")
		var calls, tokens int64
		for _, day := range scope.Daily.Items {
			calls, tokens = calls+day.Value.Events, tokens+day.Value.Tokens
		}
		if month := openCodePeriod(t, payload.Data, "opencode", "30d").Totals; payload.Partial || tokens != 0 || calls != late.active ||
			month.Events != late.month || month.Tokens != 0 || !scope.Rhythm.Available || scope.Rhythm.ActiveDays != 0 {
			t.Fatalf("%s: %d calls and %d tokens in 90 days, 30 days %+v, rhythm %+v", late.name, calls, tokens, month, scope.Rhythm)
		}
		checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-late-call-"+late.name+".json", payload)
	}
}

// A publication without any usage proves nothing, and the next one may prove
// nothing either, however much later the App is refreshed. The two then differ
// in their times alone.
func TestOpenCodeDesktopUsageWidgetUnread(t *testing.T) {
	for _, tc := range []struct {
		name  string
		today bool
		prove func(*desktopOpenCodeFixture)
	}{
		{"source cannot be read and no call is counted", false, func(f *desktopOpenCodeFixture) {
			f.create()
			f.scan("complete")
			f.write(f.path, []byte("unreadable SQLite file"))
			f.scan("partial")
		}},
		{"day has no call yet and is not scanned", true, func(f *desktopOpenCodeFixture) {
			// A scan takes its own time from the real clock.
			f.now = time.Now().UTC()
			f.create(openCodeEvent{"earlier", "provider-a", "model-x", f.now.Add(-time.Hour), 100})
			f.scan("complete")
			f.now = time.Date(f.now.Year(), f.now.Month(), f.now.Day()+2, 5, 0, 0, 0, time.UTC)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDesktopOpenCodeFixture(t, false)
			f.now = f.now.Add(-7 * time.Hour)
			tc.prove(f)
			first := f.publish(tc.today).Payload
			f.now = f.now.Add(7 * time.Hour)
			later := f.publish(tc.today).Payload
			for _, payload := range []desktop.ServingEnvelope{first, later} {
				if !payload.Partial || payload.Data.Usage.Available || payload.Data.Usage.Presentation.Available || len(payload.Data.Usage.Presentation.Scopes) != 0 {
					t.Fatalf("%s: partial %v, usage %+v", payload.GeneratedAt, payload.Partial, payload.Data.Usage)
				}
			}
			if first.GeneratedAt == later.GeneratedAt || !bytes.Equal(openCodeJSON(t, first.Data.Usage), openCodeJSON(t, later.Data.Usage)) {
				t.Fatalf("%s and %s do not publish the same usage", first.GeneratedAt, later.GeneratedAt)
			}
			if !tc.today {
				checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-unread.json", first)
				checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-unread-later.json", later)
			}
		})
	}
}

// widgetCall is one completed call in a client's own session log.
type widgetCall struct {
	at    time.Time
	model string
	input int
}

func widgetCodexLog(session string, calls ...widgetCall) []byte {
	log := fmt.Appendf(nil, `{"type":"session_meta","payload":{"id":%q}}`+"\n", session)
	for i, call := range calls {
		log = fmt.Appendf(log, `{"type":"turn_context","payload":{"turn_id":"turn-%d","model":%q}}`+"\n", i, call.model)
		log = fmt.Appendf(log, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"output_tokens":0,"total_tokens":%[2]d}}}}`+"\n",
			call.at.Format(time.RFC3339), call.input)
	}
	return log
}

func widgetClaudeLog(session string, calls ...widgetCall) []byte {
	var log []byte
	for i, call := range calls {
		log = fmt.Appendf(log, `{"type":"assistant","sessionId":%[1]q,"requestId":"request-%[1]s-%[2]d","timestamp":%[3]q,"message":{"role":"assistant","id":"message-%[1]s-%[2]d","model":%[4]q,"usage":{"input_tokens":%[5]d,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`+"\n",
			session, i, call.at.Format(time.RFC3339), call.model, call.input)
	}
	return log
}

// writeWidgetLog stores a session log where its client keeps it.
func (f *desktopOpenCodeFixture) writeWidgetLog(client, session string, calls ...widgetCall) {
	f.t.Helper()
	if client == "codex" {
		f.write(filepath.Join(f.service.Home, ".codex", "sessions", session+".jsonl"), widgetCodexLog(session, calls...))
		return
	}
	f.write(filepath.Join(f.service.Home, ".claude", "projects", "project", session+".jsonl"), widgetClaudeLog(session, calls...))
}

// routeWidgetCalls binds the calls of a client whose time matches the pattern
// to one managed run of a provider.
func (f *desktopOpenCodeFixture) routeWidgetCalls(db *sql.DB, run int, client, provider, events string) {
	f.t.Helper()
	f.exec(db, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact)
		VALUES (?,?,?,'1','2026-12-08T00:00:00Z',1)`, run, client, provider)
	f.exec(db, `UPDATE usage_events SET run_id=? WHERE client=? AND event_at LIKE ?`, run, client, events)
}

// addAntigravityCall stores a call and its request facts as the reader of the
// Antigravity log does.
func (f *desktopOpenCodeFixture) addAntigravityCall(db *sql.DB, call widgetCall) {
	f.t.Helper()
	at, input, zero := call.at.Format(time.RFC3339), int64(call.input), int64(0)
	key := "antigravity-" + at
	f.exec(db, `INSERT INTO usage_events
		(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset,turn_index)
		VALUES (?,'antigravity','widget-antigravity',?,?,?,?,0,'widget-antigravity',0,0)`, key, at, at, call.model, input)
	f.exec(db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES (?,?)`, key, string(openCodeJSON(f.t, usage.RequestFacts{
		Source: "antigravity_jsonl", Association: "planner_response", ObservedAt: at,
		InputTokens: &input, CachedReadTokens: &zero, OutputTokens: &zero, ContextInputTokens: &input, CacheWriteTokens: &zero,
	})))
}

// settleWidgetCoverage ends the update that the direct writes above announced,
// as the scan that stores such rows does.
func (f *desktopOpenCodeFixture) settleWidgetCoverage(db *sql.DB) {
	f.t.Helper()
	f.exec(db, `UPDATE inventory_runs SET state='complete' WHERE state='update_pending'`)
}

// widgetTiers reads today's attribution: the tiers of the client, then those of
// each provider.
func widgetTiers(t *testing.T, payload desktop.ServingEnvelope, client string) []string {
	t.Helper()
	var out []string
	for _, item := range openCodeUsageScope(t, payload.Data, client).Quality.Items {
		if item.Period != "today" {
			continue
		}
		name := "today"
		if item.Provider != nil {
			name = *item.Provider
		}
		for _, tier := range item.Tiers {
			name += fmt.Sprintf(" %s", strings.TrimRight(tier.Value.ProviderCost, "0"))
			if tier.Value.CostIncomplete {
				name += "+"
			}
		}
		out = append(out, name)
	}
	return out
}

// Two readings the Widget draws apart. Claude made calls that finished without
// a token, which known routes price at a true $0.00 each. Codex used five
// providers in one day, whose amounts do not follow their names, and one of
// its calls has no price.
func TestOpenCodeDesktopUsageWidgetUsageStates(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	hour := func(value, minute int) time.Time { return time.Date(2026, 12, 8, value, minute, 0, 0, time.UTC) }
	providers := []string{"official", "provider-a", "provider-b", "provider-c", "provider-d", "provider-b"}
	f.writeWidgetLog("codex", "provider-codex",
		widgetCall{hour(3, 0), "gpt-5", 4_144_000}, widgetCall{hour(4, 0), "gpt-5", 680_000}, widgetCall{hour(5, 0), "gpt-5", 1_888_000},
		widgetCall{hour(6, 0), "gpt-5", 7_536_000}, widgetCall{hour(7, 0), "gpt-5", 1_416_000},
		widgetCall{hour(8, 0), "fixture-without-price", 1_888_000})
	f.writeWidgetLog("claude", "empty-calls", widgetCall{hour(1, 30), "claude-opus-5-5", 0},
		widgetCall{hour(2, 30), "claude-opus-5-5", 0}, widgetCall{hour(3, 30), "claude-opus-5-5", 0})
	f.create()
	f.scan("complete")

	db := f.openCore().DB
	for i, provider := range []string{"provider-b", "official", "provider-a"} {
		f.routeWidgetCalls(db, 811+i, "claude", provider, fmt.Sprintf("2026-12-08T%02d:%%", i+1))
	}
	for i, provider := range providers {
		f.routeWidgetCalls(db, 821+i, "codex", provider, fmt.Sprintf("2026-12-08T%02d:%%", i+3))
	}

	payload := f.publish(false).Payload
	for _, key := range []string{"today", "7d", "30d"} {
		totals := openCodePeriod(t, payload.Data, "claude", key).Totals
		if totals.Tokens != 0 || totals.Events != 3 || !totals.PricingComplete || totals.ProviderCost == nil || *totals.ProviderCost != "0.000000000" {
			t.Fatalf("%s: expected three priced calls without tokens: %+v", key, totals)
		}
	}
	for client, want := range map[string][]string{
		"codex": {
			"today 19.58+ 0. 0.", "official 5.18 0. 0.", "provider-a 0.85 0. 0.", "provider-b 2.36+ 0. 0.",
			"provider-c 9.42 0. 0.", "provider-d 1.77 0. 0.",
		},
		"claude": {"today 0. 0. 0.", "official 0. 0. 0.", "provider-a 0. 0. 0.", "provider-b 0. 0. 0."},
	} {
		if tiers := widgetTiers(t, payload, client); !slices.Equal(tiers, want) {
			t.Fatalf("%s tiers %q, want %q", client, tiers, want)
		}
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-usage-states.json", payload)
}

// checkWidgetPrice holds the amount, the calls and the price gap of a period.
func checkWidgetPrice(t *testing.T, payload desktop.ServingEnvelope, client, period, known string, complete bool, priced, unpriced int64) {
	t.Helper()
	totals := openCodePeriod(t, payload.Data, client, period).Totals
	if totals.KnownProviderCost != known || (totals.ProviderCost != nil) != complete || totals.Events != priced+unpriced {
		t.Fatalf("%s %s: %+v, want %s, complete %t", client, period, totals, known, complete)
	}
	for _, item := range openCodeUsageScope(t, payload.Data, client).Pricing.Items {
		if item.Period == period && (item.PricedEvents != priced || item.UnpricedEvents != unpriced) {
			t.Fatalf("%s %s: %d of %d calls have a price, want %d", client, period, item.PricedEvents, totals.Events, priced)
		}
	}
}

// Three clients whose 30 days are priced in part. Codex made 5,000 calls today
// and one has no price. Claude's only call today has none, and Antigravity was
// idle today. Each of the two was busiest on a Wednesday, once up to midnight.
func TestOpenCodeDesktopUsageWidgetPriceStates(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	wednesday := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	const calls, apart = 5_000, 8
	call := func(i int, model string) widgetCall {
		return widgetCall{f.now.Add(time.Duration(i-calls) * apart * time.Second), model, 1_975_708}
	}
	f.writeWidgetLog("codex", "many-calls", call(0, "fixture-without-price"), call(1, "gpt-5"), call(calls-1, "gpt-5"))
	f.writeWidgetLog("claude", "late-call", widgetCall{wednesday.Add(23*time.Hour + 10*time.Minute), "claude-opus-5-5", 30_862_500})
	f.writeWidgetLog("claude", "unpriced-call", widgetCall{f.now.Add(-time.Hour), "fixture-without-price", 1_000})
	f.create()
	f.scan("complete")

	db := f.openCore().DB
	// The calls between the second and the last are copies of the second as the
	// scan stored it. Reading them all from the log makes the scan, which is not
	// what this test is about, four times as long.
	const copies = `WITH RECURSIVE copies(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM copies WHERE n<?) `
	f.exec(db, copies+`INSERT INTO usage_events
		(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset,turn_index)
		SELECT event_key||'-'||n,client,session_id,event_id||'-'||n,strftime('%Y-%m-%dT%H:%M:%SZ',event_at,(n*?)||' seconds'),
			model,input_tokens,output_tokens,source_path,source_offset,turn_index
		FROM usage_events,copies WHERE client='codex' AND event_id='turn-1'`, calls-3, apart)
	f.exec(db, copies+`INSERT INTO usage_request_facts(event_key,facts_json)
		SELECT event_key||'-'||n,json_set(facts_json,'$.observed_at',strftime('%Y-%m-%dT%H:%M:%SZ',event_at,(n*?)||' seconds'))
		FROM usage_events JOIN usage_request_facts USING(event_key),copies WHERE client='codex' AND event_id='turn-1'`, calls-3, apart)
	f.routeWidgetCalls(db, 831, "codex", "official", "2026-12-%")
	f.routeWidgetCalls(db, 832, "claude", "official", "2026-12-%")
	f.addAntigravityCall(db, widgetCall{wednesday.Add(-time.Hour), "fixture-without-price", 1_000})
	for hour := 14; hour < 17; hour++ {
		f.addAntigravityCall(db, widgetCall{wednesday.Add(time.Duration(hour) * time.Hour), "gemini-3-flash-preview", 1_000_000})
	}
	f.settleWidgetCoverage(db)

	payload := f.publish(false).Payload
	if payload.Partial {
		t.Fatalf("a whole publication was partial: %v", payload.Warnings)
	}
	checkWidgetPrice(t, payload, "codex", "today", "12345.705365000", false, 4_999, 1)
	checkWidgetPrice(t, payload, "claude", "today", "0.000000000", false, 0, 1)
	checkWidgetPrice(t, payload, "claude", "30d", "123.450000000", false, 1, 1)
	checkWidgetPrice(t, payload, "antigravity", "today", "0.000000000", true, 0, 0)
	checkWidgetPrice(t, payload, "antigravity", "30d", "1.500000000", false, 3, 1)
	for client, hours := range map[string][]int{"claude": {23}, "antigravity": {14, 15, 16}} {
		rhythm := openCodeUsageScope(t, payload.Data, client).Rhythm
		var busiest []int
		for index, intensity := range rhythm.Intensities {
			if intensity == 100 {
				busiest = append(busiest, index-2*24)
			}
		}
		if rhythm.BusiestDay != "wednesday" || !slices.Equal(busiest, hours) {
			t.Fatalf("%s was busiest on %s at %v, want Wednesday at %v", client, rhythm.BusiestDay, busiest, hours)
		}
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-price-states.json", payload)
}

// Today's attribution in three states. Codex knows every amount, one of them
// inferred from a provider change during the session, and misses one only
// yesterday. One call of Claude has a price and no route, so its cost has a gap
// and no model is to blame. Antigravity used a free model. The provider of the
// largest OpenCode model has a name that no small card fits.
func TestOpenCodeDesktopUsageWidgetTrustStates(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	at := func(hour int) time.Time { return time.Date(2026, 12, 8, hour, 0, 0, 0, time.UTC) }
	f.writeWidgetLog("codex", "routed", widgetCall{at(1), "gpt-5", 1_000_000})
	f.writeWidgetLog("codex", "moved", widgetCall{at(3), "gpt-5", 200_000}, widgetCall{at(9), "gpt-5", 200_000})
	f.writeWidgetLog("codex", "before", widgetCall{at(-12), "gpt-5", 100_000})
	f.writeWidgetLog("claude", "routes", widgetCall{at(1), "claude-opus-5-5", 250_000}, widgetCall{at(3), "claude-opus-5-5", 1_000_000},
		widgetCall{at(4), "claude-opus-5-5", 500_000}, widgetCall{at(5), "claude-opus-5-5", 257_500})
	f.writeWidgetLog("claude", "unrouted", widgetCall{at(6), "claude-opus-5-5", 125_000})
	f.create(
		openCodeEvent{"long-provider", "github-copilot-enterprise", "model-x", at(10), 115},
		openCodeEvent{"short-provider", "provider-a", "model-y", at(10), 80},
	)
	f.scan("complete")

	core := f.openCore()
	for _, selection := range []store.Selection{
		{Client: "codex", ProviderName: "provider-a", MultiplierSnapshot: "1", SelectedAt: at(2)},
		{Client: "codex", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: at(8)},
		{Client: "claude", ProviderName: "provider-c", MultiplierSnapshot: "1", SelectedAt: at(2)},
	} {
		if err := core.RecordSelection(t.Context(), selection); err != nil {
			t.Fatal(err)
		}
	}
	f.routeWidgetCalls(core.DB, 841, "codex", "official", "2026-12-08T01:%")
	for i, provider := range []string{"official", "provider-a", "provider-b"} {
		f.routeWidgetCalls(core.DB, 842+i, "claude", provider, fmt.Sprintf("2026-12-08T%02d:%%", i+3))
	}
	for _, day := range []int{-1, 0} {
		f.addAntigravityCall(core.DB, widgetCall{at(7).AddDate(0, 0, day), "gemma-4-31b-it", 600})
	}
	f.settleWidgetCoverage(core.DB)

	payload := f.publish(false).Payload
	if payload.Partial {
		t.Fatalf("a whole publication was partial: %v", payload.Warnings)
	}
	checkWidgetPrice(t, payload, "codex", "today", "1.750000000", true, 3, 0)
	checkWidgetPrice(t, payload, "codex", "30d", "1.750000000", false, 4, 0)
	checkWidgetPrice(t, payload, "claude", "today", "7.530000000", false, 5, 0)
	checkWidgetPrice(t, payload, "antigravity", "30d", "0.000000000", true, 2, 0)
	for client, want := range map[string][]string{
		"codex":  {"today 1.25 0.5 0.", "official 1.25 0. 0.", "provider-a 0. 0.5 0."},
		"claude": {"today 7.03 0.5 0.+", "official 4. 0. 0.", "provider-a 2. 0. 0.", "provider-b 1.03 0. 0.", "provider-c 0. 0.5 0.", "unknown 0. 0. 0.+"},
	} {
		if tiers := widgetTiers(t, payload, client); !slices.Equal(tiers, want) {
			t.Fatalf("%s tiers %q, want %q", client, tiers, want)
		}
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-trust-states.json", payload)
}

// Usage of 25 days ago, which is in the 30 days of a card and not among the last
// 7 or 20 that its bars show. Codex has a price for one of its two calls, and
// OpenCode for none. Claude's periods each end in half a dollar, above $100.
func TestOpenCodeDesktopUsageWidgetQuietDays(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, false)
	quiet := f.now.AddDate(0, 0, -25)
	f.writeWidgetLog("codex", "november", widgetCall{quiet, "gpt-5", 1_000_000}, widgetCall{quiet.Add(time.Hour), "fixture-without-price", 20_000})
	f.writeWidgetLog("claude", "half-dollars", widgetCall{quiet, "claude-opus-5-5", 250_000},
		widgetCall{f.now.AddDate(0, 0, -3), "claude-opus-5-5", 250_000}, widgetCall{f.now.Add(-time.Hour), "claude-opus-5-5", 25_125_000})
	f.create(openCodeEvent{"november", "provider-a", "model-x", quiet, 230})
	f.scan("complete")

	db := f.openCore().DB
	f.routeWidgetCalls(db, 851, "codex", "official", "2026-1%")
	f.routeWidgetCalls(db, 852, "claude", "official", "2026-1%")
	f.settleWidgetCoverage(db)

	payload := f.publish(false).Payload
	if payload.Partial {
		t.Fatalf("a whole publication was partial: %v", payload.Warnings)
	}
	checkWidgetPrice(t, payload, "codex", "7d", "0.000000000", true, 0, 0)
	checkWidgetPrice(t, payload, "codex", "30d", "1.250000000", false, 1, 1)
	checkWidgetPrice(t, payload, "opencode", "30d", "0.000000000", false, 0, 1)
	checkWidgetPrice(t, payload, "claude", "today", "100.500000000", true, 1, 0)
	checkWidgetPrice(t, payload, "claude", "7d", "101.500000000", true, 2, 0)
	checkWidgetPrice(t, payload, "claude", "30d", "102.500000000", true, 3, 0)
	for client, tokens := range map[string]int64{"codex": 1_020_000, "opencode": 230} {
		var used []int
		for index, day := range openCodeUsageScope(t, payload.Data, client).Daily.Items {
			if day.Value.Tokens > 0 {
				used = append(used, index)
			}
		}
		if total := openCodePeriod(t, payload.Data, client, "30d").Totals.Tokens; total != tokens || !slices.Equal(used, []int{90 - 26}) {
			t.Fatalf("%s used %d tokens on the days %v, want %d on day 64 of 90", client, total, used, tokens)
		}
	}
	checkOpenCodeWidgetGolden(t, "snapshot-opencode-widget-quiet-days.json", payload)
}

func openCodePricingPeriod(t *testing.T, pricing *usage.PricingPresentation, client, key string) usage.PricingPeriod {
	t.Helper()
	if pricing == nil {
		t.Fatal("missing public pricing projection")
	}
	for _, scope := range pricing.Scopes {
		if scope.Client != client {
			continue
		}
		for _, period := range scope.Periods {
			if period.Period == key {
				if period.Pricing == nil || len(period.Models) == 0 {
					t.Fatalf("%s/%s has no pricing totals or model rows", client, key)
				}
				return period
			}
		}
	}
	t.Fatalf("missing pricing scope or period %s/%s", client, key)
	return usage.PricingPeriod{}
}

func checkOpenCodePricingFallback(t *testing.T, snapshot desktop.Snapshot) {
	t.Helper()
	type wireSections struct{ Usage, Pricing json.RawMessage }
	var withPricing, withoutPricing wireSections
	if err := json.Unmarshal(openCodeJSON(t, snapshot), &withPricing); err != nil {
		t.Fatal(err)
	}
	snapshot.Pricing = nil
	if err := json.Unmarshal(openCodeJSON(t, snapshot), &withoutPricing); err != nil {
		t.Fatal(err)
	}
	if len(withPricing.Pricing) == 0 || len(withoutPricing.Pricing) != 0 ||
		!bytes.Equal(withoutPricing.Usage, withPricing.Usage) {
		t.Fatal("absent pricing changed the compatible usage projection")
	}
	for _, label := range []string{"provider-a/model-x", "provider-b/model-x"} {
		if !bytes.Contains(withoutPricing.Usage, []byte(`"model":"`+label+`"`)) {
			t.Fatalf("missing compatible fallback model %s", label)
		}
	}
}

func TestOpenCodeDesktopUsageOllamaTag(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create(openCodeEvent{"ollama", "ollama", "qwen3:8b", f.now.Add(-time.Hour), 115})
	f.scan("complete")
	f.history(store.ContainerCovered)

	for _, name := range []string{"direct", "today", "full"} {
		t.Run(name, func(t *testing.T) {
			var snapshot desktop.Snapshot
			if name == "direct" {
				snapshot = f.build().Snapshot
			} else {
				published, err := f.service.PublishServingSnapshot(f.reading(), openCodeRequest, name == "today")
				if err != nil {
					t.Fatal(err)
				}
				snapshot = published.Payload.Data
			}
			if got := openCodePeriod(t, snapshot, "opencode", "today").Totals.Tokens; got != 115 {
				t.Fatalf("OpenCode tokens = %d, want 115", got)
			}
			if got := openCodePeriod(t, snapshot, "codex", "today").Totals.Tokens; got != 28 {
				t.Fatalf("healthy Codex tokens = %d, want 28", got)
			}
			type usageScope struct {
				Client  string
				Periods struct {
					Items []struct{ Models []openCodeWireRow }
				}
			}
			type pricingScope struct {
				Client  string
				Periods []struct{ Models []openCodeWireRow }
			}
			var wire struct {
				Usage struct {
					Presentation struct{ Scopes []usageScope }
				}
				Pricing struct{ Scopes []pricingScope }
			}
			if err := json.Unmarshal(openCodeJSON(t, snapshot), &wire); err != nil {
				t.Fatal(err)
			}
			for _, client := range []string{"all", "opencode"} {
				base := slices.IndexFunc(wire.Usage.Presentation.Scopes, func(scope usageScope) bool { return scope.Client == client })
				price := slices.IndexFunc(wire.Pricing.Scopes, func(scope pricingScope) bool { return scope.Client == client })
				if base < 0 || price < 0 || len(wire.Usage.Presentation.Scopes[base].Periods.Items) == 0 ||
					len(wire.Pricing.Scopes[price].Periods) == 0 {
					t.Fatalf("missing published scope or period %s in usage or pricing", client)
				}
				checkOllamaWireRow(t, wire.Usage.Presentation.Scopes[base].Periods.Items[0].Models, false)
				checkOllamaWireRow(t, wire.Pricing.Scopes[price].Periods[0].Models, true)
			}
		})
	}
}

type openCodeWireRow struct {
	Client, Key, Model string
	ProviderID         string `json:"provider_id"`
	ModelID            string `json:"model_id"`
	Tokens             int64
	Share              *string
	Value              usage.PresentationDisplayValue
}

func checkOllamaWireRow(t *testing.T, rows []openCodeWireRow, priced bool) {
	t.Helper()
	openCode := slices.DeleteFunc(slices.Clone(rows), func(row openCodeWireRow) bool { return row.Client != "opencode" })
	if len(openCode) != 1 {
		t.Fatalf("published %d OpenCode model rows: %+v", len(openCode), openCode)
	}
	row := openCode[0]
	if row.Model != "ollama/qwen3:8b" || row.ProviderID != "ollama" || row.ModelID != "qwen3:8b" ||
		priced && (row.Key != row.Model || row.Tokens != 115) || !priced && row.Value.Tokens != 115 {
		t.Fatalf("Ollama row changed identity or usage: %+v", row)
	}
}

func TestOpenCodeDesktopUsageLegacyPricingBytes(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	claude := filepath.Join(f.service.Home, ".claude", "projects", "project", "legacy.jsonl")
	f.write(claude, []byte(`{"type":"assistant","sessionId":"legacy-claude","requestId":"request","timestamp":"2026-12-08T09:00:00Z","message":{"role":"assistant","id":"message","model":"claude-sonnet-4-5","usage":{"input_tokens":115,"output_tokens":0}}}`+"\n"))
	f.scan("complete")
	f.history(store.ContainerUnregistered)
	published := f.publish(false)
	if published.Payload.Partial || published.Header.UsageCoverage.State != "complete" || published.Header.SessionCoverage.State != "complete" {
		t.Fatalf("legacy publication is degraded: %+v %v", published.Header, published.Payload.Warnings)
	}
	// The hash covers the entire normalized v1 envelope, including Pricing.
	// It is frozen from the pre-Task-7 desktop producer at HEAD 1fc0eb26.
	const expected = "3b456029eb9d6259fe8eb62ee3517e51a3f43ccedbf01395c29cf375d972a5e3"
	if actual := fmt.Sprintf("%x", sha256.Sum256(openCodeFixtureJSON(t, published.Payload))); actual != expected {
		t.Fatalf("legacy v1 envelope with pricing changed: got %s, want %s", actual, expected)
	}
	openCodePricingPeriod(t, published.Payload.Data.Pricing, "claude", "today")
}

func TestOpenCodeDesktopUsagePartialHistoryOutsideVisibleWindow(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create(openCodeEvent{"older-history", "provider-a", "model-x", f.now.AddDate(0, 0, -100), 115})
	f.scan("complete")

	// An admitted history page can contain only records before the Widget's
	// visible windows. Keep the real generation, supplying the partial history
	// result as the reader would during such a sweep.
	desktop.UseOpenCodeHistoryReaderForTest(&f.service, func(ctx context.Context, root string, slot ingest.Container) (store.OpenCodeHistory, error) {
		evidence, err := readOpenCodeHistory(ctx, root, slot)
		if err != nil {
			return evidence, err
		}
		evidence.State = store.ContainerUnconfirmed
		evidence.History = store.OpenCodeHistoryPartial
		return evidence, nil
	})
	result := f.build()
	checkOpenCodeLostZero(t, result.Snapshot, result.Partial, result.Warnings, nil)
	for _, client := range []string{"opencode", "all"} {
		scope := openCodeUsageScope(t, result.Snapshot, client)
		if scope.OpenCodeHistory == nil || scope.OpenCodeHistory.State != "partial" {
			t.Fatalf("%s lost committed partial history outside the display window: %+v", client, scope.OpenCodeHistory)
		}
	}
	if scope := openCodeUsageScope(t, result.Snapshot, "opencode"); scope.Daily.Available || len(scope.Daily.Items) != 0 {
		t.Fatalf("an old history page must not fabricate a daily series: %+v", scope.Daily)
	}
}

func TestOpenCodeDesktopUsageT2TimeoutPublication(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.create(openCodeEvent{"retained", "provider-a", "model-x", f.now.AddDate(0, 0, -1), 115})
	f.scan("complete")
	before := f.history(store.ContainerCovered)
	// The scan publishes in the process's time zone, which this service
	// rejects unless it is UTC as well.
	f.publish(false)
	previous, err := f.service.ReadServingSnapshot(f.reading())
	if err != nil || !previous.Header.SessionPrepared || previous.Header.UsageCoverage.State != "complete" {
		t.Fatalf("expected a complete serving file before the timeout: %+v, %v", previous.Header, err)
	}
	if today := openCodePeriod(t, f.build().Snapshot, "opencode", "today"); today.Totals.Events != 0 {
		t.Fatalf("expected a proved zero today: %+v", today.Totals)
	}

	wantRoot, err := os.Stat(f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	queryCount := 0
	desktop.UseOpenCodeHistoryReaderForTest(&f.service, func(ctx context.Context, root string, slot ingest.Container) (store.OpenCodeHistory, error) {
		queryCount++
		gotRoot, err := os.Stat(root)
		if ctx.Err() != nil || err != nil || !os.SameFile(gotRoot, wantRoot) || slot != openCodeSlot {
			t.Fatalf("unexpected T2 query: context=%v root=%s slot=%+v stat=%v", ctx.Err(), root, slot, err)
		}
		expired, cancel := context.WithTimeout(ctx, 0)
		defer cancel()
		evidence, err := store.ReadOpenCodeHistory(expired, root, slot)
		if !errors.Is(err, context.DeadlineExceeded) || evidence.State != store.ContainerUnconfirmed || evidence.Failure != "" {
			t.Fatalf("expected T2 timeout without a committed failure: %+v, %v", evidence, err)
		}
		return evidence, err
	})

	check := func(t *testing.T, snapshot desktop.Snapshot, partial bool, warnings []string, todayOnly bool) {
		t.Helper()
		if !partial || !slices.Contains(warnings, "source_coverage_unknown") || slices.Contains(warnings, "source_coverage_partial") {
			t.Fatalf("T2 timeout must produce unknown coverage: partial=%t warnings=%v", partial, warnings)
		}
		if got := openCodePeriod(t, snapshot, "codex", "today").Totals.Tokens; got != 28 {
			t.Fatalf("T2 timeout changed healthy Codex usage: %d", got)
		}
		if got := openCodePeriod(t, snapshot, "all", "today").Totals.Tokens; got != 28 {
			t.Fatalf("T2 timeout changed today's aggregate: %d", got)
		}
		scope := openCodeUsageScope(t, snapshot, "opencode")
		if scope.OpenCodeHistory == nil || scope.OpenCodeHistory.State != "unavailable" || scope.OpenCodeHistory.AsOf == nil ||
			*scope.OpenCodeHistory.AsOf != before.HistoryObservedAt {
			t.Fatalf("T2 timeout overwrote the last known history observation: %+v", scope.OpenCodeHistory)
		}
		for _, period := range scope.Periods.Items {
			if period.Totals.Events == 0 || period.Period == "today" {
				t.Fatalf("T2 timeout published an unproven zero: %+v", period)
			}
		}
		for _, subtotal := range snapshot.Usage.Presentation.ClientSubtotals.Items {
			if subtotal.Client == "opencode" && (subtotal.Value.Events == 0 || subtotal.Period == "today") {
				t.Fatalf("T2 timeout published an unproven subtotal: %+v", subtotal)
			}
		}
		if snapshot.Pricing == nil {
			t.Fatal("T2 timeout discarded pricing from the healthy scope")
		}
		for _, scope := range snapshot.Pricing.Scopes {
			if scope.Client == "opencode" && (todayOnly || slices.ContainsFunc(scope.Periods, func(period usage.PricingPeriod) bool { return period.Period == "today" })) {
				t.Fatalf("T2 timeout published unproven today pricing: %+v", scope.Periods)
			}
		}
		if !todayOnly {
			for _, period := range []string{"7d", "30d"} {
				totals := openCodePeriod(t, snapshot, "opencode", period).Totals
				if totals.Tokens != 115 || totals.Events != 1 {
					t.Fatalf("T2 timeout changed retained %s usage: %+v", period, totals)
				}
			}
		}
	}
	t.Run("direct", func(t *testing.T) {
		result := f.build()
		check(t, result.Snapshot, result.Partial, result.Warnings, false)
	})
	for _, publication := range []struct {
		name      string
		todayOnly bool
	}{{"today", true}, {"full", false}} {
		t.Run(publication.name, func(t *testing.T) {
			result := f.publish(publication.todayOnly)
			if result.Header.UsageCoverage.State != "unknown" {
				t.Fatalf("serving header reported %s on T2 timeout", result.Header.UsageCoverage.State)
			}
			check(t, result.Payload.Data, result.Payload.Partial, result.Payload.Warnings, publication.todayOnly)
			read, err := f.service.ReadServingSnapshot(f.reading())
			// A narrow Today result cannot replace the existing full file.
			if publication.todayOnly {
				if err != nil || read.Header.PublicationID != previous.Header.PublicationID || read.Header.UsageCoverage.State != "complete" {
					t.Fatalf("Today failed to preserve the complete file: %+v, %v", read.Header, err)
				}
				return
			}
			if err != nil || read.Header.PublicationID != result.Header.PublicationID {
				t.Fatalf("reading back the unknown publication: %+v, %v", read.Header, err)
			}
			check(t, read.Payload.Data, read.Payload.Partial, read.Payload.Warnings, publication.todayOnly)
		})
	}
	if after := f.history(store.ContainerCovered); after != before || queryCount != 3 {
		t.Fatalf("desktop timeout changed the slot proof or escaped the fixture: before=%+v after=%+v queries=%d", before, after, queryCount)
	}
}

func TestOpenCodeDesktopUsageModelDisclosure(t *testing.T) {
	for _, tc := range []struct {
		name, provider, model, private, publicKey string
	}{
		{"absolute", "vllm", "/srv/private-checkpoint-a/Qwen3-8B", "private-checkpoint-a", ""},
		{"directory-relative", "vllm", "models/private-checkpoint-b/Qwen3-8B", "private-checkpoint-b", ""},
		{"home-relative", "vllm", "~/private-checkpoint-home/Qwen3-8B", "private-checkpoint-home", ""},
		{"dot-relative", "vllm", "./private-checkpoint-c/Qwen3-8B", "private-checkpoint-c", ""},
		{"parent-relative", "vllm", "../private-checkpoint-d/Qwen3-8B", "private-checkpoint-d", ""},
		{"url", "custom", "https://example.test/private-model-endpoint", "example.test|private-model-endpoint", ""},
		{"host-port", "custom", "private-gpu-host:8000/Qwen3-8B", "private-gpu-host", ""},
		{"provider-path", "/srv/private-provider-dir", "Qwen3-8B", "private-provider-dir", ""},
		{"control", "custom", "private-control-label\nvariant", "private-control-label", ""},
		{"windows-path", "custom", `C:\private-model-folder\example`, "private-model-folder", ""},
		{"drive-slash", "custom", "C:/private-model-folder/example.gguf", "private-model-folder", ""},
		{"drive-relative", "custom", "D:private-model-folder/example.gguf", "private-model-folder", ""},
		{"drive-parent", "custom", "D:../private-model-folder/example.gguf", "private-model-folder", ""},
		{"unc", "custom", `\\private-model-host\share\example`, "private-model-host", ""},
		{"backslash-relative", "custom", `models\private-model-folder`, "private-model-folder", ""},
		{"letter-tag", "custom", "a:b", "", "custom/a:b"},
		{"arn", "amazon-bedrock", "arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/private-profile", "123456789012|private-profile", ""},
		{"routed-arn", "custom", "bedrock/arn:aws:bedrock:us-west-2:123456789012:application-inference-profile/private-profile", "123456789012|private-profile", ""},
		{"tag", "ollama", "qwen3:8b", "", "ollama/qwen3:8b"},
		{"custom-tag", "local-backend", "qwen3:8b", "", "local-backend/qwen3:8b"},
		{"qualified", "huggingface", "Qwen/Qwen3-8B", "", "huggingface/Qwen%2FQwen3-8B"},
		// The configured provider does not decide disclosure.
		{"served-name", "vllm", "team-checkpoint", "", "vllm/team-checkpoint"},
		{"custom-qualified", "local-vllm", "Qwen/Qwen3-8B", "", "local-vllm/Qwen%2FQwen3-8B"},
		{"catalog-path", "cloudflare-workers-ai", "@cf/meta/llama-guard-3-8b", "", "cloudflare-workers-ai/@cf%2Fmeta%2Fllama-guard-3-8b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDesktopOpenCodeFixture(t, true)
			at := f.now.Add(-time.Hour)
			f.create(openCodeEvent{"model-under-test", tc.provider, tc.model, at, 115},
				openCodeEvent{"public-sibling", "provider", "safe-sibling", at, 115})
			f.scan("complete")
			proof := f.history(store.ContainerCovered)
			for _, mode := range []string{"direct", "today", "full"} {
				t.Run(mode, func(t *testing.T) {
					var snapshot desktop.Snapshot
					if mode == "direct" {
						snapshot = f.build().Snapshot
					} else {
						publication, err := f.service.PublishServingSnapshot(f.reading(), openCodeRequest, mode == "today")
						if err != nil {
							t.Fatal(err)
						}
						if publication.Header.UsageCoverage.State != "complete" || slices.Contains(publication.Payload.Warnings, "source_coverage_partial") {
							t.Fatalf("model disclosure changed source coverage: %+v", publication.Header.UsageCoverage)
						}
						snapshot = publication.Payload.Data
					}
					checkDesktopModelDisclosure(t, snapshot, tc.private, tc.publicKey, proof.HistoryObservedAt)
				})
			}
		})
	}
}

func checkDesktopModelDisclosure(t *testing.T, snapshot desktop.Snapshot, private, publicKey, observedAt string) {
	t.Helper()
	raw := openCodeJSON(t, snapshot)
	for _, marker := range strings.Split(private, "|") {
		if marker != "" && bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("private model identity escaped into public v1: %q", marker)
		}
	}
	for client, tokens := range map[string]int64{"all": 258, "codex": 28, "opencode": 230} {
		if got := openCodePeriod(t, snapshot, client, "today").Totals.Tokens; got != tokens {
			t.Fatalf("%s today tokens = %d, want %d", client, got, tokens)
		}
	}
	scope := openCodeUsageScope(t, snapshot, "opencode")
	if scope.OpenCodeHistory == nil || scope.OpenCodeHistory.State != "complete" ||
		scope.OpenCodeHistory.AsOf == nil || *scope.OpenCodeHistory.AsOf != observedAt {
		t.Fatalf("model disclosure changed history evidence: %+v", scope.OpenCodeHistory)
	}
	if !slices.ContainsFunc(snapshot.Usage.Presentation.ClientSubtotals.Items, func(item usage.PresentationClientSubtotal) bool {
		return item.Client == "opencode" && item.Period == "today" && item.Value.Tokens == 230 && item.Value.Events == 2
	}) {
		t.Fatal("model disclosure changed the OpenCode subtotal")
	}
	if publicKey != "" && (!bytes.Contains(raw, []byte(`"model":"`+publicKey+`"`)) ||
		!bytes.Contains(raw, []byte(`"key":"`+publicKey+`"`))) {
		t.Fatalf("missing public model key %q in base and priced projections", publicKey)
	}
	// Inspect the emitted groups, including the public sibling. A group with
	// one unpublishable identity must not read as a complete model breakdown.
	type wireScope struct {
		Client  string
		Periods struct {
			Items []struct{ Models []openCodeWireRow }
		}
	}
	type priceScope struct {
		Client  string
		Periods []struct {
			Models  []openCodeWireRow
			Pricing *usage.PricingReport
		}
	}
	var wire struct {
		Usage   struct{ Presentation struct{ Scopes []wireScope } }
		Pricing struct{ Scopes []priceScope }
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	wantRows := 2
	if publicKey == "" {
		wantRows = 0
	}
	check := func(client string, rows []openCodeWireRow) {
		if rows == nil {
			t.Fatalf("%s model list encoded as null", client)
		}
		count := 0
		for _, row := range rows {
			if row.Client == "opencode" {
				count++
			}
		}
		if count != wantRows {
			t.Fatalf("%s published %d OpenCode model rows, want %d", client, count, wantRows)
		}
		if client == "all" && !slices.ContainsFunc(rows, func(row openCodeWireRow) bool { return row.Client == "codex" }) {
			t.Fatal("healthy Codex model row was lost")
		}
	}
	for _, client := range []string{"all", "opencode"} {
		base := slices.IndexFunc(wire.Usage.Presentation.Scopes, func(s wireScope) bool { return s.Client == client })
		priced := slices.IndexFunc(wire.Pricing.Scopes, func(s priceScope) bool { return s.Client == client })
		if base < 0 || priced < 0 || len(wire.Usage.Presentation.Scopes[base].Periods.Items) == 0 || len(wire.Pricing.Scopes[priced].Periods) == 0 {
			t.Fatalf("public usage or pricing scope missing for %s", client)
		}
		pricing := wire.Pricing.Scopes[priced].Periods[0]
		check(client, wire.Usage.Presentation.Scopes[base].Periods.Items[0].Models)
		check(client, pricing.Models)
		i := slices.IndexFunc(snapshot.Pricing.Scopes, func(scope usage.PricingScope) bool { return scope.Client == client })
		original := snapshot.Pricing.Scopes[i].Periods[0].Pricing
		if original == nil || pricing.Pricing == nil || !bytes.Equal(openCodeJSON(t, pricing.Pricing.APIEquivalent), openCodeJSON(t, original.APIEquivalent)) {
			t.Fatalf("%s model disclosure changed price totals: %+v", client, pricing.Pricing)
		}
	}
}

func TestOpenCodeDesktopUsageModelDisclosureAlias(t *testing.T) {
	for _, tc := range []struct{ name, resolved, key string }{
		{"proved", "public-catalog-model", "vllm/public-catalog-model"},
		{"collision", "public-sibling", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDesktopOpenCodeFixture(t, true)
			at := f.now.Add(-time.Hour)
			f.create(openCodeEvent{"resolved", "vllm", "/srv/private-alias-checkpoint", at, 115},
				openCodeEvent{"sibling", "vllm", "/srv/private-alias-sibling", at, 115})
			f.scan("complete")
			proof := f.history(store.ContainerCovered)
			core, err := store.Open(t.Context(), f.service.StateRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			// Use the existing recorded response-model evidence consumed by
			// pricing. The original observed identifier stays on the ledger.
			f.exec(core.DB, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.pricing_evidence.actual_model',?)
				WHERE event_key IN (SELECT event_key FROM usage_events WHERE model='/srv/private-alias-checkpoint')`, tc.resolved)
			f.exec(core.DB, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.pricing_evidence.actual_model','public-sibling')
				WHERE event_key IN (SELECT event_key FROM usage_events WHERE model='/srv/private-alias-sibling')`)
			for _, mode := range []string{"direct", "today", "full"} {
				t.Run(mode, func(t *testing.T) {
					var snapshot desktop.Snapshot
					if mode == "direct" {
						snapshot = f.build().Snapshot
					} else {
						snapshot = f.publish(mode == "today").Payload.Data
					}
					checkDesktopModelDisclosure(t, snapshot, "private-alias-checkpoint|private-alias-sibling", tc.key, proof.HistoryObservedAt)
					if mode == "full" {
						read, err := f.service.ReadServingSnapshot(f.reading())
						if err != nil {
							t.Fatal(err)
						}
						// A compatibility alias is safe on disk and remains
						// the same after decoding without native model_id.
						checkDesktopModelDisclosure(t, read.Payload.Data, "private-alias-checkpoint|private-alias-sibling", tc.key, proof.HistoryObservedAt)
					}
				})
			}
		})
	}
}

// A public name can be priced through a recorded response model that is a
// path. The rows stay and the mapping target is left out.
func TestOpenCodeDesktopUsageModelDisclosureMappedTarget(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	at := f.now.Add(-time.Hour)
	f.create(openCodeEvent{"mapped", "vllm", "served-name", at, 115}, openCodeEvent{"sibling", "vllm", "public-sibling", at, 115})
	f.scan("complete")
	proof := f.history(store.ContainerCovered)
	core, err := store.Open(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for _, target := range []string{"/srv/private-mapped-target", "public-target"} {
		f.exec(core.DB, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.pricing_evidence.actual_model',?)
			WHERE event_key IN (SELECT event_key FROM usage_events WHERE model='served-name')`, target)
		snapshot := f.build().Snapshot
		checkDesktopModelDisclosure(t, snapshot, "private-mapped-target", "vllm/served-name", proof.HistoryObservedAt)
		var wire struct{ Usage, Pricing json.RawMessage }
		if err := json.Unmarshal(openCodeJSON(t, snapshot), &wire); err != nil {
			t.Fatal(err)
		}
		for section, raw := range map[string][]byte{"usage": wire.Usage, "pricing": wire.Pricing} {
			if got, want := bytes.Contains(raw, []byte(`"resolved_model":"public-target"`)), target == "public-target"; got != want {
				t.Fatalf("%s published the mapping target for %q = %t, want %t", section, target, got, want)
			}
		}
	}
}

func TestOpenCodeDesktopUsageModelDisclosureDatedPricing(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	at := f.now.AddDate(0, 0, -45)
	f.create(openCodeEvent{"dated", "vllm", "/srv/private-dated-checkpoint", at, 115})
	f.scan("complete")
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	f.scan("partial")
	original := f.publish(false).Payload
	raw := openCodeJSON(t, original)
	if bytes.Contains(raw, []byte("private-dated-checkpoint")) {
		t.Fatal("historical aggregate price metadata leaked the model path")
	}
	scope := openCodeUsageScope(t, original.Data, "opencode")
	if !scope.Daily.Available || !slices.ContainsFunc(scope.Daily.Items, func(item usage.PresentationDailyItem) bool {
		return item.Date == at.Format(time.DateOnly) && item.Value.Tokens == 115
	}) {
		t.Fatal("model disclosure lost the historical daily usage")
	}
}

// openCodeModelRows returns the published base and priced rows of one scope.
func openCodeModelRows(t *testing.T, snapshot desktop.Snapshot, client, key string) (base, priced []openCodeWireRow) {
	t.Helper()
	var wire struct {
		Usage struct {
			Presentation struct {
				Scopes []struct {
					Client  string
					Periods struct {
						Items []struct {
							Period string
							Models []openCodeWireRow
						}
					}
				}
			}
		}
		Pricing struct {
			Scopes []struct {
				Client  string
				Periods []struct {
					Period string
					Models []openCodeWireRow
				}
			}
		}
	}
	if err := json.Unmarshal(openCodeJSON(t, snapshot), &wire); err != nil {
		t.Fatal(err)
	}
	for _, scope := range wire.Usage.Presentation.Scopes {
		for _, period := range scope.Periods.Items {
			if scope.Client == client && period.Period == key {
				base = period.Models
			}
		}
	}
	for _, scope := range wire.Pricing.Scopes {
		for _, period := range scope.Periods {
			if scope.Client == client && period.Period == key {
				priced = period.Models
			}
		}
	}
	return base, priced
}

func TestOpenCodeDesktopUsageHiddenModelsKeepOtherClients(t *testing.T) {
	f := newDesktopOpenCodeFixture(t, true)
	f.write(filepath.Join(f.service.Home, ".claude", "projects", "project", "healthy.jsonl"),
		[]byte(`{"type":"assistant","sessionId":"healthy-claude","requestId":"request","timestamp":"2026-12-08T09:00:00Z","message":{"role":"assistant","id":"message","model":"claude-sonnet-4-5","usage":{"input_tokens":57,"output_tokens":0}}}`+"\n"))
	// Enough withheld models to fill every All row ahead of the others.
	var events []openCodeEvent
	for i := range 12 {
		events = append(events, openCodeEvent{fmt.Sprintf("private-%d", i), "vllm", fmt.Sprintf("/srv/private-ranked-%d", i), f.now.Add(-time.Hour), 115})
	}
	f.create(events...)
	f.scan("complete")
	const total = 12*115 + 57 + 28

	check := func(t *testing.T, snapshot desktop.Snapshot) {
		t.Helper()
		if bytes.Contains(openCodeJSON(t, snapshot), []byte("private-ranked")) {
			t.Fatal("withheld model path was published")
		}
		if got := openCodePeriod(t, snapshot, "all", "today").Totals.Tokens; got != total {
			t.Fatalf("All tokens = %d, want %d", got, total)
		}
		base, priced := openCodeModelRows(t, snapshot, "all", "today")
		var rows, prices []string
		for _, row := range base {
			rows = append(rows, fmt.Sprintf("%s/%s %d %s", row.Client, row.Model, row.Value.Tokens, *row.Share))
		}
		for _, row := range priced {
			prices = append(prices, fmt.Sprintf("%s/%s %d", row.Client, row.Model, row.Tokens))
		}
		// Shares are parts of all 1465 tokens, withheld usage included.
		if want := []string{"claude/claude-sonnet-4-5 57 3.89", "codex/gpt-5 28 1.91"}; !slices.Equal(rows, want) {
			t.Fatalf("All base rows = %q, want %q", rows, want)
		}
		slices.Sort(prices)
		if want := []string{"claude/claude-sonnet-4-5 57", "codex/gpt-5 28"}; !slices.Equal(prices, want) {
			t.Fatalf("All priced rows = %q, want %q", prices, want)
		}
	}
	t.Run("direct", func(t *testing.T) { check(t, f.build().Snapshot) })
	t.Run("today", func(t *testing.T) { check(t, f.publish(true).Payload.Data) })
	t.Run("full", func(t *testing.T) {
		check(t, f.publish(false).Payload.Data)
		read, err := f.service.ReadServingSnapshot(f.reading())
		if err != nil {
			t.Fatal(err)
		}
		check(t, read.Payload.Data)
	})
}

// openCodeModelSnapshot is a projection with the given rows and no ledger.
func openCodeModelSnapshot(scopes map[string][]usage.PresentationModel, periods ...string) desktop.Snapshot {
	var snapshot desktop.Snapshot
	for _, client := range []string{"all", "codex", "claude", "opencode"} {
		scope := usage.PresentationScope{Client: client}
		for _, period := range periods {
			scope.Periods.Items = append(scope.Periods.Items, usage.PresentationPeriod{Period: period,
				Totals: usage.PresentationTotals{Tokens: 1000}, Models: scopes[client+" "+period]})
		}
		snapshot.Usage.Presentation.Scopes = append(snapshot.Usage.Presentation.Scopes, scope)
	}
	return snapshot
}

// The refilled ranking keeps All's limit and order, and a period that
// withholds nothing keeps its own rows.
func TestOpenCodeDesktopUsageHiddenModelsRanking(t *testing.T) {
	row := func(client, model string, tokens int64) usage.PresentationModel {
		out := usage.PresentationModel{Client: client, Model: model, Value: usage.PresentationDisplayValue{Tokens: tokens}}
		if client == "opencode" {
			out.ProviderID = "vllm"
		}
		return out
	}
	scopes := map[string][]usage.PresentationModel{}
	var want []string
	for i := range 12 {
		scopes["all today"] = append(scopes["all today"], row("opencode", fmt.Sprintf("/srv/m-%d", i), 90))
		scopes["opencode today"] = append(scopes["opencode today"], row("opencode", fmt.Sprintf("/srv/m-%d", i), 90))
		model, tokens := fmt.Sprintf("m-%02d", i), int64(50-i)
		scopes["codex today"] = append(scopes["codex today"], row("", model, tokens))
		scopes["claude today"] = append(scopes["claude today"], row("", model, tokens))
		if i < 6 {
			want = append(want, "claude/"+model, "codex/"+model)
		}
	}
	scopes["all 7d"] = []usage.PresentationModel{row("opencode", "shown", 90)}
	scopes["codex 7d"] = []usage.PresentationModel{row("", "below-the-limit", 1)}
	snapshot := openCodeModelSnapshot(scopes, "today", "7d")

	var got []string
	rows, _ := openCodeModelRows(t, snapshot, "all", "today")
	for _, row := range rows {
		got = append(got, row.Client+"/"+row.Model)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("refilled All rows = %q, want %q", got, want)
	}
	if rows[0].Share == nil || *rows[0].Share != "5.00" {
		t.Fatalf("refilled share = %v, want 5.00 of all usage", rows[0].Share)
	}
	if rows, _ := openCodeModelRows(t, snapshot, "all", "7d"); len(rows) != 1 || rows[0].Model != "vllm/shown" {
		t.Fatalf("a period without withheld models changed: %+v", rows)
	}
}

func TestOpenCodeDesktopUsageModelShape(t *testing.T) {
	published := func(t *testing.T, provider, model string) bool {
		t.Helper()
		rows, _ := openCodeModelRows(t, openCodeModelSnapshot(map[string][]usage.PresentationModel{
			"opencode today": {{Client: "opencode", ProviderID: provider, Model: model}},
		}, "today"), "opencode", "today")
		if len(rows) == 0 {
			return false
		}
		if len(rows) != 1 || rows[0].ModelID != model || rows[0].ProviderID != provider || rows[0].Model != usage.QualifiedOpenCodeModel(provider, model) {
			t.Fatalf("published identity changed: %+v", rows)
		}
		return true
	}
	names := map[string][]string{
		"plain":       {"gpt-5", "My Model (preview)", "Model v .5", "wait...", "通义千问", "team-checkpoint", "Qwen3-8B-Q4_K_M.gguf", "$auto", "same%model"},
		"tag":         {"qwen3:8b", "model:latest", "llama3:instruct", "anthropic.claude-haiku-4-5-20251001-v1:0", "claude-opus-4@20250514"},
		"letter tag":  {"a:b", "D:latest", "d:8b", "x:model.gguf"},
		"namespace":   {"Qwen/Qwen3-8B", "team-checkpoints/Qwen3-8B", "models/gemini-3-pro", "a/b", "inference.net/glm-5.4", "a%2Fsame"},
		"namespace+":  {"qwen/qwen3-coder:free", "hf:zai-org/GLM-4.6", "hf.co/bartowski/Qwen3-8B-GGUF:Q4_K_M", "org/a:b", "file:latest"},
		"router path": {"@cf/meta/llama-guard-3-8b", "accounts/fireworks/models/kimi-k3", "fal-ai/elevenlabs/tts/multilingual-v2"},
		"tilde alias": {"~grok-latest", "~anthropic/claude-opus-latest"},
	}
	for class, values := range names {
		t.Run("name/"+class, func(t *testing.T) {
			for _, name := range values {
				if !published(t, "custom", name) {
					t.Errorf("name %q was withheld", name)
				}
				if !published(t, name, "model") {
					t.Errorf("provider %q was withheld", name)
				}
			}
		})
	}
	locators := map[string][]string{
		"posix absolute":     {"/srv/x", "/x", "//share/x", " /srv/x"},
		"dot relative":       {"./x", "../x", "a/../b", "a/./b", ".", "..", ".cache/x", "a/.cache/b"},
		"empty segment":      {"a//b", "a/"},
		"home":               {"~", "~/x", "~user/models/x"},
		"variable":           {"$HOME/x", "%USERPROFILE%/x"},
		"directory":          {"home/user/x", "Users/user/x", "models/team/x", "checkpoints/run/x"},
		"drive absolute":     {`C:\x`, `c:\models\x`, "C:/x", "c:/models/x"},
		"drive relative":     {"D:..", "D:.", "D:../models/x", "D:./x", "D:models/x", "d:team/run/x", `D:models\x`, `D:..\x`, "D:"},
		"unc":                {`\\host\share\x`, `\\?\C:\x`, "//host/share/x"},
		"backslash relative": {`models\x`, `..\x`, `.\x`, `~\x`, `\x`, `%USERPROFILE%\x`},
		"behind a prefix": {"file=/srv/x", "local:/srv/x", "x (/srv/x)", "local:../x", "path=./x", "local:~/x",
			"local:models/team/x", "file:models/x", "vllm/D:models/x", "local:D:models/x"},
		"url":     {"https://example.test/x", "HTTP://example.test", "s3://bucket/x", "file:///x"},
		"address": {"localhost/x", "10.0.0.5/x", "gpu.example:8000/x", "[::1]:8000/x"},
		"arn":     {"arn:aws:bedrock:us-west-2:123456789012:inference-profile/x", "ARN:aws-cn:sagemaker:x", "bedrock/arn:aws:bedrock:x"},
		"encoded": {"%2Fsrv%2Fx", "%252Fsrv%252Fx", "%2E%2E/x", "D%3A..%2Fx", "D:models%5Cx", "https%3A%2F%2Fexample.test", "arn%3Aaws%3Abedrock%3Ax"},
		"unsafe":  {"", " ", "a\nb", "a\u202eb", "a%0Ab", strings.Repeat("a", 257)},
	}
	for class, values := range locators {
		t.Run("locator/"+class, func(t *testing.T) {
			for _, locator := range values {
				if published(t, "custom", locator) {
					t.Errorf("locator %q was published", locator)
				}
				if published(t, locator, "model") {
					t.Errorf("provider locator %q was published", locator)
				}
			}
		})
	}
}

// OpenCode and Codex can report the same unpriced label. Withholding the
// OpenCode group removes its notes and leaves Codex's in every All aggregate.
func TestOpenCodeDesktopUsageHiddenModelsKeepOtherNotes(t *testing.T) {
	const shared, openCodeOnly = "ollama/qwen3:8b", "ollama/only-opencode:8b"
	f := newDesktopOpenCodeFixture(t, true)
	f.write(filepath.Join(f.service.Home, ".codex", "sessions", "shared.jsonl"), []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"shared-codex\"}}\n"+
		"{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"shared-turn\",\"model\":\""+shared+"\"}}\n"+
		"{\"timestamp\":\"2026-12-08T08:30:00Z\",\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":21,\"output_tokens\":7,\"total_tokens\":28}}}}\n"))
	at, yesterday := f.now.Add(-time.Hour), f.now.AddDate(0, 0, -1)
	f.create(openCodeEvent{"shared", "ollama", "qwen3:8b", at, 115}, openCodeEvent{"only", "ollama", "only-opencode:8b", at, 115},
		openCodeEvent{"private", "vllm", "/srv/private-noted", at, 115}, openCodeEvent{"earlier", "ollama", "qwen3:8b", yesterday, 115})
	f.scan("complete")

	check := func(t *testing.T, snapshot desktop.Snapshot, todayOnly bool) {
		t.Helper()
		raw := openCodeJSON(t, snapshot)
		if bytes.Contains(raw, []byte("private-noted")) || bytes.Contains(raw, []byte(openCodeOnly)) {
			t.Fatal("a note of the withheld group was published")
		}
		var wire struct {
			Usage struct {
				Presentation usage.PresentationReport
			}
			Pricing usage.PricingPresentation
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		all := wire.Pricing.Scopes[slices.IndexFunc(wire.Pricing.Scopes, func(scope usage.PricingScope) bool { return scope.Client == "all" })]
		codex := wire.Pricing.Scopes[slices.IndexFunc(wire.Pricing.Scopes, func(scope usage.PricingScope) bool { return scope.Client == "codex" })]
		expect := func(where string, report *usage.PricingReport, want bool) {
			t.Helper()
			if report == nil {
				t.Fatalf("%s has no pricing", where)
			}
			if got := slices.Contains(report.UnpricedModels, shared); got != want {
				t.Fatalf("%s unpriced models %q, want the Codex note: %t", where, report.UnpricedModels, want)
			}
		}
		for i, period := range all.Periods {
			expect("All "+period.Period, period.Pricing, true)
			if period.Peak == nil {
				t.Fatalf("%s has no peak", period.Period)
			}
			expect("All peak "+period.Period, period.Peak.Pricing, true)
			// Codex is the only other client, so its rows say which of All's
			// rows carry the note.
			for family, rows := range map[string][2][]usage.PricingRow{
				"tier": {period.Tiers, codex.Periods[i].Tiers}, "quality": {period.Quality, codex.Periods[i].Quality},
			} {
				noted := 0
				for _, row := range rows[0] {
					want := slices.ContainsFunc(rows[1], func(own usage.PricingRow) bool {
						return own.Key == row.Key && own.Provider == row.Provider && slices.Contains(own.Pricing.UnpricedModels, shared)
					})
					expect(fmt.Sprintf("All %s %s/%s", family, row.Provider, row.Key), row.Pricing, want)
					if want {
						noted++
					}
				}
				if noted == 0 {
					t.Fatalf("no %s row carries the Codex note", family)
				}
			}
			if !slices.ContainsFunc(period.Providers, func(row usage.PricingRow) bool {
				return row.Client != "opencode" && slices.Contains(row.Pricing.UnpricedModels, shared)
			}) {
				t.Fatal("All provider rows lost the Codex note")
			}
		}
		// OpenCode alone used the label at 11:00 and yesterday.
		for _, bucket := range all.Hourly {
			expect("All hour "+bucket.Key, bucket.Pricing, bucket.Key == "8")
		}
		if len(all.Hourly) != 2 {
			t.Fatalf("All hours: %+v", all.Hourly)
		}
		for _, bucket := range all.Daily {
			expect("All day "+bucket.Key, bucket.Pricing, bucket.Key == "2026-12-08")
		}
		if !todayOnly {
			if len(all.Daily) != 2 || len(all.Rhythm) == 0 {
				t.Fatalf("All days or rhythm missing: %d, %d", len(all.Daily), len(all.Rhythm))
			}
			// Tuesday 08:00.
			cell := slices.IndexFunc(all.Rhythm, func(bucket usage.PricingTimeBucket) bool { return bucket.Key == fmt.Sprint(24+8) })
			expect("All rhythm", all.Rhythm[cell].Pricing, true)
		}
		for _, scope := range wire.Usage.Presentation.Scopes {
			if scope.Client == "all" {
				for _, item := range scope.Pricing.Items {
					if !slices.Equal(item.UnpricedIdentifiers, []string{"codex/" + shared}) {
						t.Fatalf("All %s unpriced identifiers: %q", item.Period, item.UnpricedIdentifiers)
					}
				}
			}
		}
	}
	t.Run("direct", func(t *testing.T) { check(t, f.build().Snapshot, false) })
	t.Run("today", func(t *testing.T) { check(t, f.publish(true).Payload.Data, true) })
	t.Run("full", func(t *testing.T) {
		check(t, f.publish(false).Payload.Data, false)
		read, err := f.service.ReadServingSnapshot(f.reading())
		if err != nil {
			t.Fatal(err)
		}
		check(t, read.Payload.Data, false)
	})
}

// Mapping notes name their client, and only the withheld group's go.
func TestOpenCodeDesktopUsageHiddenModelsKeepOtherMappings(t *testing.T) {
	const shared = "ollama/qwen3:8b"
	snapshot := openCodeModelSnapshot(map[string][]usage.PresentationModel{
		"opencode today": {{Client: "opencode", ProviderID: "vllm", Model: "/srv/x"}, {Client: "opencode", ProviderID: "ollama", Model: "qwen3:8b"}},
	}, "today")
	mapped := func(identifier string) usage.PresentationMappedIdentifier {
		return usage.PresentationMappedIdentifier{Identifier: identifier, Groups: []usage.PresentationMappingGroup{{EvidenceClass: "response_fact", ResolvedModel: "target", Calls: 1}}}
	}
	snapshot.Usage.Presentation.Scopes[0].Pricing.Items = []usage.PresentationPricingItem{{Period: "today",
		UnpricedIdentifiers: []string{"codex/" + shared, "opencode/" + shared},
		UnpricedReasons:     map[string]string{"codex/" + shared: "codex-reason", "opencode/" + shared: "opencode-reason"},
		MappedIdentifiers:   []usage.PresentationMappedIdentifier{mapped("codex/" + shared), mapped("opencode/" + shared)}}}
	var wire struct {
		Usage struct{ Presentation usage.PresentationReport }
	}
	if err := json.Unmarshal(openCodeJSON(t, snapshot), &wire); err != nil {
		t.Fatal(err)
	}
	item := wire.Usage.Presentation.Scopes[0].Pricing.Items[0]
	if !slices.Equal(item.UnpricedIdentifiers, []string{"codex/" + shared}) || len(item.UnpricedReasons) != 1 || item.UnpricedReasons["codex/"+shared] != "codex-reason" ||
		len(item.MappedIdentifiers) != 1 || item.MappedIdentifiers[0].Identifier != "codex/"+shared || len(item.MappedIdentifiers[0].Groups) != 1 {
		t.Fatalf("All notes after withholding OpenCode: %+v", item)
	}
}

// With nothing withheld, a label both clients report stays listed once.
func TestOpenCodeDesktopUsageSharedNoteListedOnce(t *testing.T) {
	const shared = "ollama/qwen3:8b"
	var snapshot desktop.Snapshot
	snapshot.Pricing = &usage.PricingPresentation{}
	for _, client := range []string{"all", "codex", "opencode"} {
		row := usage.PricingRow{Client: client, Key: shared, Model: shared, Calls: 1}
		if client == "opencode" {
			row.ProviderID, row.Key, row.Model = "ollama", "qwen3:8b", "qwen3:8b"
		}
		snapshot.Pricing.Scopes = append(snapshot.Pricing.Scopes, usage.PricingScope{Client: client, Periods: []usage.PricingPeriod{{
			Period: "today", Pricing: &usage.PricingReport{UnpricedModels: []string{shared}}, Models: []usage.PricingRow{row}}}})
	}
	var wire struct{ Pricing usage.PricingPresentation }
	if err := json.Unmarshal(openCodeJSON(t, snapshot), &wire); err != nil {
		t.Fatal(err)
	}
	for _, scope := range wire.Pricing.Scopes {
		if got := scope.Periods[0].Pricing.UnpricedModels; !slices.Equal(got, []string{shared}) {
			t.Fatalf("%s unpriced models: %q", scope.Client, got)
		}
	}
}
