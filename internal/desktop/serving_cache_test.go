package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func newServingFixture(t *testing.T) (Service, *store.Store, *store.Store) {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()
	root := filepath.Join(home, ".agentdeck")
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	sessions, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sessions.Close() })
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	return Service{StateRoot: root, Home: home, Now: func() time.Time { return now }, Location: time.UTC,
		RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails { return doctor.RegistrationDetails{} }}, core, sessions
}

func seedServingUsage(t *testing.T, s Service, core *store.Store) {
	t.Helper()
	path := filepath.Join(s.Home, ".codex", "sessions", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"session_meta","payload":{"id":"serving-fixture"}}`,
		`{"type":"turn_context","payload":{"turn_id":"serving-turn","model":"gpt-5"}}`,
		`{"timestamp":"2026-10-12T10:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":21,"output_tokens":7,"total_tokens":28}}}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	service := usage.New(core, s.Home)
	if _, err := service.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestServingSnapshotReadOnlyBootstrapAndTodayOracle(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	generation, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.ReadOrBootstrapServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit})
	if err != nil {
		t.Fatal(err)
	}
	if !prepared.Payload.Data.Usage.Available || prepared.Payload.Data.Sessions.Available || prepared.Header.SessionPrepared || !prepared.Payload.Partial {
		t.Fatalf("bootstrap availability is not truthful: %+v", prepared.Header)
	}
	if _, err = os.Stat(filepath.Join(s.StateRoot, servingFilename)); !os.IsNotExist(err) {
		t.Fatalf("readonly bootstrap wrote a cache: %v", err)
	}
	after, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil || generation != after {
		t.Fatalf("readonly bootstrap wrote state: %v", err)
	}
	full, err := usage.New(core, s.Home).Presentation(ctx, s.now(), s.location())
	if err != nil {
		t.Fatal(err)
	}
	today := prepared.Payload.Data.Usage.Presentation
	for index, scope := range today.Scopes {
		if len(scope.Periods.Items) > 0 && !reflect.DeepEqual(scope.Periods.Items[0], full.Scopes[index].Periods.Items[0]) {
			t.Fatalf("today differs from full oracle for %s", scope.Client)
		}
		if len(scope.Periods.Items) > 1 || scope.Rhythm.Available {
			t.Fatalf("bootstrap fabricated historical windows for %s", scope.Client)
		}
	}
}

func TestServingSnapshotRejectsUsageRevisionAndEpoch(t *testing.T) {
	s, core, sessions := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	before, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = core.SetSetting(ctx, "changed", "yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("obsolete usage revision was accepted: %v", err)
	}
	fresh, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true)
	if err != nil || fresh.Header.PublicationID == before.Header.PublicationID {
		t.Fatalf("new usage generation not published: %v", err)
	}
	if _, err = store.MintSessionIndexEpoch(ctx, sessions.DB); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("foreign session epoch accepted: %v", err)
	}
}

// A bootstrap has no recent-session rows. Indexing a Claude transcript
// cannot change its Codex tree, but a changed core must invalidate it.
func TestGuardianServingRevisionAndPricing(t *testing.T) {
	ctx := t.Context()
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	service, core, sessions := newServingFixture(t)
	seedServingUsage(t, service, core)
	s := service
	if _, err := s.PublishServingSnapshot(ctx, request, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Home, ".claude", "projects", "fixture")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(`{"type":"user","timestamp":"2026-10-12T11:00:00Z","sessionId":"session","message":{"role":"user","content":"go"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Scan(ctx, sessions.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	// The same home also contains a Codex rollout. Establish its index
	// first, then change just the unrelated session.
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("accepted a changed Codex index: %v", err)
	}
	before, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "another.jsonl"), []byte(`{"type":"user","timestamp":"2026-10-12T11:10:00Z","sessionId":"another","message":{"role":"user","content":"go"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Scan(ctx, sessions.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	stale, err := s.ReadServingSnapshot(ctx)
	if err != nil || stale.Header.PublicationID != before.Header.PublicationID || stale.Header.GeneratedAt != before.Header.GeneratedAt ||
		stale.Header.Freshness != "stale" || stale.Payload.Data.Usage.Tokens["input_tokens"] != 21 {
		t.Fatalf("unrelated session revision lost its dated publication: %+v %v", stale.Header, err)
	}
	if err := core.SetSetting(ctx, "changed", "yes"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("accepted a changed usage generation: %v", err)
	}
	now := time.Date(2026, 10, 12, 23, 59, 30, 0, time.UTC)
	s.Location = time.FixedZone("fixture", -4*60*60)
	s.Now = func() time.Time { return now }
	publication, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("expired pricing retained as stale: %v", err)
	}
	next, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || next.Payload.Data.Pricing == nil || next.Payload.Data.Pricing.ValidUntil == publication.Payload.Data.Pricing.ValidUntil ||
		next.Header.WindowStart != publication.Header.WindowStart || next.Header.PublicationID == publication.Header.PublicationID {
		t.Fatalf("pricing refresh failed within one local day: %+v %v", next.Header, err)
	}
}

func TestServingSnapshotDoesNotReplaceFullPublicationWithPartial(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	full, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !full.Header.SessionPrepared {
		t.Fatal("fixture did not prepare sessions")
	}
	partial, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true)
	if err != nil || partial.Header.SessionPrepared {
		t.Fatalf("partial publication failed: %v", err)
	}
	restored, err := s.ReadServingSnapshot(ctx)
	if err != nil || restored.Header.PublicationID != full.Header.PublicationID {
		t.Fatalf("partial erased last full publication: %v", err)
	}
}

func TestServingSnapshotPrivacyCorruptionPermissionAndLimit(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	prepared, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.StateRoot, servingFilename)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document servingDocument
	if err = json.Unmarshal(original, &document); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(document.Body), "serving-turn") || strings.Contains(string(document.Body), ".jsonl") {
		t.Fatal("source context leaked into serving payload")
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("public cache accepted: %v", err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(`{"format_version":1,"body":"e30=","checksum":"bad"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("corrupt cache accepted: %v", err)
	}
	// A document written before the projected content changed is not read.
	older := document
	older.ContentVersion--
	stale, err := json.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, stale, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("cache of an older projection accepted: %v", err)
	}
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadServingSnapshot(ctx); err != nil {
		t.Fatalf("restored cache refused: %v", err)
	}
	prepared.Payload.Warnings = []string{strings.Repeat("x", servingMaxBytes)}
	if _, err = encodeServingSnapshot(prepared); !errors.Is(err, ErrServingTooLarge) {
		t.Fatalf("oversize payload accepted: %v", err)
	}
	if err = writeServingSnapshot(s.StateRoot, make([]byte, servingMaxBytes+1)); !errors.Is(err, ErrServingTooLarge) {
		t.Fatalf("oversize write accepted: %v", err)
	}
	remaining, err := os.ReadFile(path)
	if err != nil || string(remaining) != string(original) {
		t.Fatal("failed publication removed last valid file")
	}
}

func TestServingSnapshotDateTimezoneAndMissingState(t *testing.T) {
	s, _, _ := newServingFixture(t)
	ctx := context.Background()
	if _, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true); err != nil {
		t.Fatal(err)
	}
	next := s
	next.Now = func() time.Time { return s.now().AddDate(0, 0, 1) }
	if _, err := next.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("yesterday relabelled today: %v", err)
	}
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	next = s
	next.Location = zone
	if _, err = next.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("wrong timezone accepted: %v", err)
	}
	next.StateRoot = filepath.Join(t.TempDir(), "absent")
	if _, err = next.ReadOrBootstrapServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}); err == nil {
		t.Fatal("missing identity accepted")
	}
	if _, err = os.Stat(next.StateRoot); !os.IsNotExist(err) {
		t.Fatal("readonly path created state")
	}
}

func TestServingSnapshotRechecksIdentityAfterRead(t *testing.T) {
	s, core, _ := newServingFixture(t)
	ctx := context.Background()
	if _, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, true); err != nil {
		t.Fatal(err)
	}
	reader := s
	reader.Now = func() time.Time {
		if err := core.MintDerivedSnapshotEpoch(ctx); err != nil {
			t.Fatal(err)
		}
		return s.now()
	}
	if _, err := reader.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("identity changed during file decode was accepted: %v", err)
	}
}

func TestFullPublicationKeepsEmptyIncompleteCoverageUnavailable(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name      string
		state     string
		events    bool
		available bool
	}{
		{name: "empty partial proves no zero", state: "partial"},
		{name: "empty complete is a measured zero", state: "complete", available: true},
		{name: "committed usage stays visible under partial", state: "partial", events: true, available: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, core, _ := newServingFixture(t)
			if test.events {
				seedServingUsage(t, s, core)
			}
			generation, err := core.DerivedSnapshotGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = core.AcceptInventory(ctx, "inventory", generation.Epoch, nil, s.now()); err != nil {
				t.Fatal(err)
			}
			if err = core.FinishInventory(ctx, "inventory", test.state); err != nil {
				t.Fatal(err)
			}
			published, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, false)
			if err != nil {
				t.Fatal(err)
			}
			usage := published.Payload.Data.Usage
			if usage.Available != test.available {
				t.Fatalf("usage available=%v coverage=%+v warnings=%v", usage.Available, published.Header.UsageCoverage, published.Payload.Warnings)
			}
			if !test.available && len(usage.Presentation.Scopes) != 0 {
				t.Fatalf("unavailable usage kept presentation totals: %+v", usage.Presentation.Scopes)
			}
		})
	}
}

func TestServingSnapshotHonorsTheRequestedRecentLimit(t *testing.T) {
	s, core, sessions := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	projected := make([]session.TelemetrySession, 0, 7)
	for index := range 7 {
		at := time.Date(2026, 10, 12, 10, index, 0, 0, time.UTC).Format(time.RFC3339)
		id := fmt.Sprintf("bg-%d", index)
		if _, err := core.Exec(ctx, `INSERT INTO telemetry_sessions(client,session_id,source_kind,model,first_at,last_at,support_entry,settled_at)
VALUES('codex',?,?,'',?,?,'fixture',?)`, id, store.TelemetrySessionSourceKind, at, at, at); err != nil {
			t.Fatal(err)
		}
		projected = append(projected, session.TelemetrySession{Client: "codex", SessionID: id, FirstAt: at, LastAt: at})
	}
	if err := session.ProjectTelemetrySessions(ctx, sessions.DB, projected); err != nil {
		t.Fatal(err)
	}
	full, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !full.Header.SessionPrepared || len(full.Payload.Data.Sessions.Items) != DefaultRecentLimit {
		t.Fatalf("fixture did not publish the default limit: %+v", full.Payload.Data.Sessions)
	}
	checkPanelRows := func(label string, view *SessionScopeView) {
		t.Helper()
		if view == nil || !view.Available || len(view.Recent) != 6 || view.Recent[0].SessionID != "bg-6" || view.Recent[5].SessionID != "bg-1" {
			t.Fatalf("%s did not return the six most recent sessions: %+v", label, view)
		}
	}
	checkPanelRows("initial publication", full.Payload.Data.SessionScopeView)
	selected := readScope(t, s, "work", "codex", "7d", DefaultRecentLimit)
	checkPanelRows("explicit selection", &selected)
	batch := s.SessionScopeDefaultBatch(ctx, DefaultRecentLimit)
	var preloaded *SessionScopeView
	for i := range batch.Views {
		if selection := batch.Views[i].Selection; selection != nil && selection.Client == "codex" && selection.Period == "7d" {
			preloaded = &batch.Views[i]
			break
		}
	}
	checkPanelRows("preloaded selection", preloaded)

	for _, test := range []struct {
		limit, want int
		cached      bool
	}{{limit: 1, want: 1, cached: true}, {limit: DefaultRecentLimit, want: DefaultRecentLimit, cached: true}, {limit: 20, want: 7}} {
		read, err := s.ReadOrBootstrapServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: test.limit})
		if err != nil {
			t.Fatalf("limit %d: %v", test.limit, err)
		}
		items := read.Payload.Data.Sessions.Items
		if len(items) != test.want || read.Payload.Data.Sessions.Total != 7 || items[0].SessionID != "bg-6" {
			t.Fatalf("limit %d served %+v", test.limit, read.Payload.Data.Sessions)
		}
		if (read.Header.PublicationID == full.Header.PublicationID) != test.cached {
			t.Fatalf("limit %d: publication %s, cached %s", test.limit, read.Header.PublicationID, full.Header.PublicationID)
		}
	}
	if kept, err := s.ReadServingSnapshot(ctx); err != nil || kept.Header.PublicationID != full.Header.PublicationID || len(kept.Payload.Data.Sessions.Items) != DefaultRecentLimit {
		t.Fatalf("a request's limit changed the publication: %+v %v", kept.Header, err)
	}
}

func TestServingRequestPricingRefreshRetainsPreviousPublicationOnReadFailure(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	first, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil || first.Payload.Data.Pricing == nil {
		t.Fatalf("initial pricing publication: %v", err)
	}
	pricing := first.Payload.Data.Pricing.Scopes[0].Periods[0].Pricing
	if pricing == nil || pricing.RuleSet == "" || len(first.Payload.Data.Usage.Presentation.Scopes) != 4 {
		t.Fatalf("pricing/legacy usage unavailable: %+v", first.Payload.Data.Pricing)
	}
	saved, err := os.ReadFile(filepath.Join(s.StateRoot, servingFilename))
	if err != nil {
		t.Fatal(err)
	}
	dbErr := func() error {
		_, err := core.DB.ExecContext(ctx, `INSERT INTO usage_request_facts(event_key,facts_json)
SELECT event_key,'{malformed' FROM usage_events LIMIT 1
ON CONFLICT(event_key) DO UPDATE SET facts_json=excluded.facts_json`)
		return err
	}()
	if dbErr != nil {
		t.Fatal(dbErr)
	}
	if _, err := s.PublishServingSnapshot(ctx, request, false); err == nil {
		t.Fatal("failed pricing read replaced a usable publication")
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("returned obsolete pricing after read failure: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(s.StateRoot, servingFilename)); err != nil || !reflect.DeepEqual(data, saved) {
		t.Fatalf("failed refresh overwrote the publication: %v", err)
	}
	if _, err := core.DB.ExecContext(ctx, "DELETE FROM usage_request_facts"); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil || recovered.Header.PublicationID == first.Header.PublicationID ||
		recovered.Header.Freshness != "current" || recovered.Payload.Data.Pricing == nil {
		t.Fatalf("fresh publication failed to recover: %+v (%v)", recovered.Header, err)
	}
}

func TestServingRequestPricingCutoffInvalidatesWithinLocalDay(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	now := time.Date(2026, 10, 12, 23, 59, 30, 0, time.UTC)
	s.Location = time.FixedZone("fixture", -4*60*60)
	s.Now = func() time.Time { return now }
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	initial, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil || initial.Payload.Data.Pricing == nil {
		t.Fatalf("initial publication = %+v (%v)", initial.Header, err)
	}
	now = now.Add(time.Minute)
	if _, err = s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("obsolete pricing after cutoff: %v", err)
	}
	next, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil || next.Payload.Data.Pricing == nil || next.Header.Freshness != "current" ||
		next.Payload.Data.Pricing.ValidUntil == initial.Payload.Data.Pricing.ValidUntil {
		t.Fatalf("rebuild did not refresh pricing cutoff: %+v (%v)", next.Header, err)
	}
}

func TestServingSnapshotBootstrapsAfterCompiledCatalogChangeWithoutScan(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	before, err := s.PublishServingSnapshot(ctx, request, true)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.StateRoot, servingFilename)
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document servingDocument
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatal(err)
	}
	document.CompiledPricing = "older-compiled-fixture"
	contents, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeServingSnapshot(s.StateRoot, contents); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("accepted publication with older compiled pricing: %v", err)
	}
	after, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || before.Header.PublicationID == after.Header.PublicationID || !after.Payload.Data.Usage.Available {
		t.Fatalf("compiled price change did not bootstrap current usage: %v", err)
	}
}
