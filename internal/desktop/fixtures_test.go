package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/hookrefusal"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// fixtureNow is the instant every canonical fixture is generated at, so the
// files stay byte-reproducible.
var fixtureNow = time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)

// The canonical fixtures are producer output rather than hand-written examples.
// A hand-written fixture can satisfy a decoder while being a payload the
// producer cannot emit — which is how a complete fixture came to carry one
// scope where the contract requires three, and how a partial fixture came to
// declare an available session-period family beside an unavailable session
// index, hiding the null-collection defect that blocked real decoding.
func TestCanonicalFixturesAreReproducibleProducerOutput(t *testing.T) {
	update := os.Getenv("AGENTDECK_UPDATE_FIXTURES") == "1"
	for _, fixture := range []struct {
		name  string
		build func(*testing.T) string
	}{
		{name: "snapshot-complete.json", build: buildCompleteFixture},
		{name: "snapshot-partial.json", build: buildPartialFixture},
		{name: "snapshot-empty-client.json", build: buildEmptyClientFixture},
		{name: "snapshot-schema-ahead.json", build: buildSchemaAheadFixture},
		{name: "subscription-antigravity.json", build: buildAntigravitySubscriptionFixture},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			generated := fixture.build(t)
			path := filepath.Join("..", "..", "desktop", "fixtures", "v1", fixture.name)
			if update {
				if err := os.WriteFile(path, []byte(generated), 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
				t.Logf("updated %s", path)
				return
			}
			existing, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if string(existing) != generated {
				t.Fatalf(
					"%s does not match producer output at %s; regenerate with AGENTDECK_UPDATE_FIXTURES=1 go test ./internal/desktop",
					fixture.name, firstDifference(string(existing), generated),
				)
			}
		})
	}
}

func buildAntigravitySubscriptionFixture(t *testing.T) string {
	t.Helper()
	core := openSubscriptionStore(t)
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	saveQuotaSettings(t, core, func(settings *quota.Settings) {
		settings.ProbeEnabled, settings.ProbeClients = true, []quota.Client{quota.ClientAntigravity}
	})
	amount := int64(120)
	pool, precision := "synthetic-private-pool", 0.125
	// The title uses the latest window, while consumers that show the older
	// window must retain its own read time and provenance.
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientAntigravity, Source: quota.SourceAntigravityStatusLine, WindowKey: "fixture-unknown-percent",
		Label: "Quota window", WindowMinutesReason: quota.ReasonNotReported, ObservedAt: fixtureNow.Add(-2 * time.Minute),
		RemainingAmount: &amount, PoolKey: &pool, PrecisionPP: &precision,
	})
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientAntigravity, Source: quota.SourceAntigravityQuota, WindowKey: "fixture-known-zero",
		Label: "Quota window", WindowMinutesReason: quota.ReasonNotReported, ObservedAt: fixtureNow,
		VendorOrder: 1, UsedPercentKnown: true, ResetsAt: fixtureNow.Add(time.Hour),
	})
	view, err := (Service{Home: home}).BuildSubscription(t.Context(), core, fixtureNow)
	if err != nil {
		t.Fatal(err)
	}
	if view.Projection != nil {
		view.Projection = &SubscriptionProjection{CoreEpoch: 1, Revision: view.Projection.Revision, Boot: "fixture-boot", Mono: 1}
	}
	data, err := json.MarshalIndent(view, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

// firstDifference names the first differing line so a mismatch is diagnosable
// from the failure alone rather than by regenerating and diffing by hand.
func firstDifference(existing, generated string) string {
	existingLines := strings.Split(existing, "\n")
	generatedLines := strings.Split(generated, "\n")
	for index := 0; index < len(existingLines) && index < len(generatedLines); index++ {
		if existingLines[index] != generatedLines[index] {
			return fmt.Sprintf("line %d: have %q, want %q", index+1, existingLines[index], generatedLines[index])
		}
	}
	return fmt.Sprintf("line %d: length %d vs %d", min(len(existingLines), len(generatedLines))+1, len(existingLines), len(generatedLines))
}

// fixtureSessionScopePublication replaces the session-scope view's
// publication ID in canonical fixtures, and fixtureSessionScopeGeneration its
// generation ID. Both digest the serving vector, whose epochs every new
// database mints at random, so no two producer runs emit the same value. Every
// other byte stays producer output;
// TestSessionScopeViewPartitionsTheSelectionWithoutTouchingLegacySessions
// checks the real identity.
const (
	fixtureSessionScopePublication = "fixture-session-scope-publication"
	fixtureSessionScopeGeneration  = "fixture-session-scope-generation"
)

func encodeFixture(t *testing.T, result Result) string {
	t.Helper()
	if p := result.Snapshot.Subscription.Projection; p != nil {
		// Boot, monotonic time and core epoch are local to the fixture run.
		result.Snapshot.Subscription.Projection = &SubscriptionProjection{CoreEpoch: 1, Revision: p.Revision, Boot: "fixture-boot", Mono: 1}
	}
	if view := result.Snapshot.SessionScopeView; view != nil && view.PublicationID != nil {
		normalized := *view
		id := fixtureSessionScopePublication
		normalized.PublicationID = &id
		if normalized.GenerationID != nil {
			generation := fixtureSessionScopeGeneration
			normalized.GenerationID = &generation
		}
		result.Snapshot.SessionScopeView = &normalized
	}
	// The original canonical goldens also replay the legacy Widget contract.
	result.Snapshot.Pricing = nil
	envelope := output.New("desktop.snapshot", result.Snapshot, fixtureNow)
	envelope.Partial, envelope.Warnings = result.Partial, result.Warnings
	if envelope.Warnings == nil {
		envelope.Warnings = []string{}
	}
	var builder strings.Builder
	encoder := json.NewEncoder(&builder)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(envelope); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return builder.String()
}

// fixtureStateRoot creates the state root explicitly at 0700. Doctor reports on
// the directory's mode, so leaving the root to be created implicitly made the
// health section depend on ambient filesystem state and the fixture stopped
// being reproducible. A real state root is 0700; the fixture uses the same.
func fixtureStateRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatalf("Mkdir state root: %v", err)
	}
	return root
}

// The deterministic complete fixtures have no external files to scan.
// Their stored rows are final only after both domains close their inventory.
func completeFixtureInventory(t *testing.T, root string) {
	t.Helper()
	ctx := t.Context()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	g, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for db, id := range map[*store.Store]int64{core: g.Epoch, index: epoch} {
		if err := db.AcceptInventory(ctx, "complete", id, nil, fixtureNow); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishInventory(ctx, "complete", "complete"); err != nil {
			t.Fatal(err)
		}
	}
}

func buildFixtureResult(t *testing.T, root string) Result {
	t.Helper()
	result, err := (Service{RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails {
		return doctor.RegistrationDetails{Applicable: false, ApplicabilityReason: "canonical_host_absent"}
	},
		StateRoot: root, Home: t.TempDir(), Workdir: t.TempDir(),
		Now: func() time.Time { return fixtureNow }, Location: time.UTC,
	}).Build(context.Background(), Request{WireVersion: 1, RecentLimit: 5})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return result
}

// buildCompleteFixture seeds both clients with values that differ per client and
// per period, so a producer that copied today's figures into 7d and 30d, or one
// client's into the other, cannot leave this fixture unchanged.
func buildCompleteFixture(t *testing.T) string {
	t.Helper()
	root := fixtureStateRoot(t)
	seedSelections(t, root)
	seedUsage(t, root, []usageSeed{
		{client: "codex", session: "codex-today", at: "2026-08-13T08:00:00Z", model: "gpt-5", input: 1200, output: 240, activityKind: "coding", activitySub: "feature", toolKind: "edit", baseName: "main.go", wrote: true},
		{client: "codex", session: "codex-week", at: "2026-08-10T08:00:00Z", model: "gpt-5", input: 800, output: 160, activityKind: "debugging", activitySub: "repair", toolKind: "bash"},
		{client: "codex", session: "codex-month", at: "2026-07-28T08:00:00Z", model: "gpt-5-mini", input: 400, output: 80, activityKind: "delegation", activitySub: "subagent", toolKind: "other"},
		{client: "claude", session: "claude-today", at: "2026-08-13T09:00:00Z", model: "claude-sonnet-5", input: 300, output: 60, activityKind: "coding", activitySub: "testing", toolKind: "mcp", mcpServer: "codegraph"},
		{client: "claude", session: "claude-week", at: "2026-08-09T09:00:00Z", model: "claude-opus-5", input: 150, output: 30, activityKind: "conversation", activitySub: "exploration", toolKind: "read"},
		{client: "claude", session: "claude-month", at: "2026-07-25T09:00:00Z", model: "claude-opus-5", input: 90, output: 18, activityKind: "delegation", activitySub: "workflow", toolKind: "other"},
	})
	// The monthly Codex request contributes usage while its conversation
	// is outside the searchable index. Retain the usage cursor's verified
	// root witness, as a normal source scan would.
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.Exec(t.Context(), `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,turn_id,parser_version)
VALUES('fixture-codex-month','fixture-codex-month',0,0,'','codex-month',
'codex-signal-cursor:{"rollout":{"meta":{"owner":"codex-month","role":"root"}}}',?)`, usage.ParserVersion)
	if closeErr := core.Close(); err != nil || closeErr != nil {
		t.Fatalf("seed usage-only root: %v %v", err, closeErr)
	}
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "codex-today", project: "/Users/example/private/agent-deck", model: "gpt-5", first: "2026-08-13T08:00:00Z", last: "2026-08-13T09:00:00Z"},
		{client: "codex", id: "codex-other", project: "/Users/example/private/other/agent-deck", model: "gpt-5", first: "2026-08-13T09:10:00Z", last: "2026-08-13T09:40:00Z"},
		{client: "codex", id: "codex-week", project: "/Users/example/private/agent-deck", model: "gpt-5", first: "2026-08-10T08:00:00Z", last: "2026-08-10T08:45:00Z"},
		{client: "claude", id: "claude-today", project: "/Users/example/private/notes", model: "claude-sonnet-5", first: "2026-08-13T09:00:00Z", last: "2026-08-13T09:20:00Z"},
		{client: "claude", id: "claude-month", project: "/Users/example/private/notes", model: "claude-opus-5", first: "2026-07-25T09:00:00Z", last: "2026-07-25T10:00:00Z"},
	})
	seedQuota(t, root)
	completeFixtureInventory(t, root)
	if err := os.WriteFile(filepath.Join(root, "state.lock"), []byte("legacy-lock"), 0o600); err != nil {
		t.Fatalf("WriteFile legacy state lock: %v", err)
	}
	return encodeFixture(t, buildFixtureResult(t, root))
}

// buildPartialFixture is the real degraded state: nothing in the state root, so
// every domain reports unavailable and every collection is an empty array.
func buildPartialFixture(t *testing.T) string {
	t.Helper()
	return encodeFixture(t, buildFixtureResult(t, fixtureStateRoot(t)))
}

func schemaAheadFixtureRoot(t *testing.T) string {
	t.Helper()
	root := fixtureStateRoot(t)
	db, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), "UPDATE schema_metadata SET version=99"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := hookrefusal.Write(root, 99, store.CurrentSchemaVersion); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func buildSchemaAheadFixture(t *testing.T) string {
	t.Helper()
	return encodeFixture(t, buildFixtureResult(t, schemaAheadFixtureRoot(t)))
}

// buildEmptyClientFixture covers the contract's empty concrete client: the
// record exists, its families report that nothing was supplied, and no
// synthetic zero is presented as a measurement.
func buildEmptyClientFixture(t *testing.T) string {
	t.Helper()
	root := fixtureStateRoot(t)
	seedUsage(t, root, []usageSeed{
		{client: "codex", session: "codex-today", at: "2026-08-13T08:00:00Z", model: "gpt-5", input: 1200, output: 240, activityKind: "coding", activitySub: "feature", toolKind: "edit", baseName: "main.go", wrote: true},
	})
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "codex-today", project: "/Users/example/private/agent-deck", model: "gpt-5", first: "2026-08-13T08:00:00Z", last: "2026-08-13T09:00:00Z"},
	})
	completeFixtureInventory(t, root)
	return encodeFixture(t, buildFixtureResult(t, root))
}

type usageSeed struct {
	client                        string
	session                       string
	at                            string
	model                         string
	activityKind, activitySub     string
	toolKind, mcpServer, baseName string
	input, output                 int64
	wrote                         bool
}

type sessionSeed struct {
	client  string
	id      string
	project string
	model   string
	first   string
	last    string
}

// seedSelections records a current route per client so the footer's provider
// state and the already_selected option reason are both exercised.
func seedSelections(t *testing.T, root string) {
	t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			t.Fatalf("close core: %v", closeErr)
		}
	}()
	for _, client := range []string{"codex", "claude"} {
		if err = database.RecordSelection(ctx, store.Selection{
			Client: client, ProviderName: "official", MultiplierSnapshot: "1",
			SelectedAt: time.Date(2026, 8, 13, 9, 55, 0, 0, time.UTC),
		}); err != nil {
			t.Fatalf("record selection: %v", err)
		}
	}
}

func seedUsage(t *testing.T, root string, seeds []usageSeed) {
	t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			t.Fatalf("close core: %v", closeErr)
		}
	}()
	for index, seed := range seeds {
		if _, err = database.Exec(ctx,
			`INSERT OR IGNORE INTO usage_sessions(client,session_id,first_at,last_at) VALUES(?,?,?,?)`,
			seed.client, seed.session, seed.at, seed.at,
		); err != nil {
			t.Fatalf("seed usage session: %v", err)
		}
		if _, err = database.Exec(ctx,
			`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset,turn_index) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			seed.session+"-event", seed.client, seed.session, seed.session, seed.at, seed.model,
			seed.input, seed.output, "fixture", index, 1,
		); err != nil {
			t.Fatalf("seed usage event: %v", err)
		}
		if _, err = database.Exec(ctx,
			`INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,intent_sub,activity_kind,activity_sub,source_path) VALUES(?,?,?,?,?,'','',?,?,?)`,
			seed.client, seed.session, 1, seed.at, "classified", seed.activityKind, seed.activitySub, "fixture",
		); err != nil {
			t.Fatalf("seed work signal: %v", err)
		}
		activityKey := seed.session + "-tool"
		if _, err = database.Exec(ctx,
			`INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,completed_at,status,duration_ms,source_path,source_offset,turn_index,tool_kind,mcp_server,command_read,command_hint) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			activityKey, seed.client, seed.session, seed.model, fixtureToolName(seed.client, seed.toolKind), seed.at, seed.at, "completed", 0, "fixture", index, 1, seed.toolKind, nullableFixtureString(seed.mcpServer), false, "",
		); err != nil {
			t.Fatalf("seed tool call: %v", err)
		}
		if seed.baseName != "" {
			if _, err = database.Exec(ctx,
				`INSERT INTO usage_tool_files(activity_key,path_digest,base_name,wrote) VALUES(?,?,?,?)`,
				activityKey, fmt.Sprintf("fixture-digest-%d", index), seed.baseName, seed.wrote,
			); err != nil {
				t.Fatalf("seed tool file: %v", err)
			}
		}
	}
}

func fixtureToolName(client, kind string) string {
	if client == "claude" {
		return map[string]string{"edit": "Edit", "read": "Read", "bash": "Bash", "mcp": "mcp__codegraph__explore", "other": "TodoWrite"}[kind]
	}
	return map[string]string{"edit": "apply_patch", "read": "exec_command", "bash": "exec_command", "mcp": "mcp", "other": "update_plan"}[kind]
}

func nullableFixtureString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func seedSessions(t *testing.T, root string, seeds []sessionSeed) {
	t.Helper()
	ctx := context.Background()
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatalf("OpenSessions: %v", err)
	}
	if _, err = index.DB.ExecContext(ctx,
		`INSERT INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		"/private/source.jsonl", "synthetic", 0, []byte{}, 0, 0, "", 1, session.ParserVersion, "2026-08-13T10:00:00Z",
	); err != nil {
		index.Close()
		t.Fatalf("seed session source: %v", err)
	}
	for _, seed := range seeds {
		var facts session.RecordFacts
		if seed.client == "codex" {
			facts = session.FactCodexTreeRoot
		}
		if _, err = index.DB.ExecContext(ctx,
			`INSERT INTO session_metadata(source_path,client,session_id,project,model,parser_version,first_at,last_at,record_facts) VALUES(?,?,?,?,?,?,?,?,?)`,
			"/private/source.jsonl", seed.client, seed.id, seed.project, seed.model, session.ParserVersion, seed.first, seed.last, facts,
		); err != nil {
			index.Close()
			t.Fatalf("seed session metadata: %v", err)
		}
	}
	if err = index.Close(); err != nil {
		t.Fatalf("close sessions: %v", err)
	}
}
