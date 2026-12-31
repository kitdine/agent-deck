package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
)

// Every state root below is an isolated fixture under t.TempDir().

type originSeed struct {
	client, id, automatic, reason, rule string
}

// seedOrigins commits classification rows whose input token matches the copy
// seedSessions indexes, so they apply exactly as the reconciler's would.
func seedOrigins(t *testing.T, root string, seeds []originSeed) {
	t.Helper()
	ctx := context.Background()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	defer core.Close()
	generation := []sessionorigin.SourceGeneration{{Identity: "synthetic", PrefixHash: "", ParserVersion: session.ParserVersion}}
	for _, seed := range seeds {
		token := sessionorigin.InputToken(seed.client, seed.id, generation, nil)
		if _, err := core.DB.ExecContext(ctx, `INSERT INTO session_origins(client,session_id,automatic,reason_code,rule_version,input_token,evidence_revision) VALUES(?,?,?,?,?,?,1)`,
			seed.client, seed.id, seed.automatic, seed.reason, seed.rule, token); err != nil {
			t.Fatalf("seed origin: %v", err)
		}
	}
}

func setDefaultScope(t *testing.T, root, value string) {
	t.Helper()
	ctx := context.Background()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	defer core.Close()
	current := (sessionorigin.Service{Store: core}).DefaultScope(ctx)
	if _, err := (sessionorigin.Service{Store: core}).SetDefaultScope(ctx, sessionorigin.ScopeRequest{RequestID: "test-default", Value: value, ExpectedRevision: *current.Revision}); err != nil {
		t.Fatalf("SetDefaultScope: %v", err)
	}
}

func scopeService(t *testing.T, root string) Service {
	t.Helper()
	return Service{
		RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails { return doctor.RegistrationDetails{} },
		StateRoot:         root, Home: t.TempDir(), Workdir: t.TempDir(),
		Now: func() time.Time { return fixtureNow }, Location: time.UTC,
	}
}

// scopeFixture is the complete fixture's state plus committed classes:
// codex-today is a maintenance session (it has usage, so scoped signals are
// observable), claude-today's source was unreadable, and the rest have no
// classification evidence and stay unknown in Work.
func scopeFixture(t *testing.T) string {
	t.Helper()
	root := fixtureStateRoot(t)
	seedUsage(t, root, []usageSeed{
		{client: "codex", session: "codex-today", at: "2026-08-13T08:00:00Z", model: "gpt-5", input: 1200, output: 240, activityKind: "coding", activitySub: "feature", toolKind: "edit", baseName: "main.go", wrote: true},
		{client: "claude", session: "claude-today", at: "2026-08-13T09:00:00Z", model: "claude-sonnet-5", input: 300, output: 60, activityKind: "coding", activitySub: "testing", toolKind: "mcp", mcpServer: "codegraph"},
	})
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "codex-today", project: "/Users/example/private/maintenance", model: "gpt-5", first: "2026-08-13T08:00:00Z", last: "2026-08-13T09:00:00Z"},
		{client: "codex", id: "codex-other", project: "/Users/example/private/other/agent-deck", model: "gpt-5", first: "2026-08-13T09:10:00Z", last: "2026-08-13T09:40:00Z"},
		{client: "codex", id: "codex-week", project: "/Users/example/private/agent-deck", model: "gpt-5", first: "2026-08-10T08:00:00Z", last: "2026-08-10T08:45:00Z"},
		{client: "claude", id: "claude-today", project: "/Users/example/private/notes", model: "claude-sonnet-5", first: "2026-08-13T09:00:00Z", last: "2026-08-13T09:20:00Z"},
		{client: "claude", id: "claude-child", project: "/Users/example/private/notes", model: "claude-sonnet-5", first: "2026-08-13T09:21:00Z", last: "2026-08-13T09:30:00Z"},
	})
	seedOrigins(t, root, []originSeed{
		{client: "codex", id: "codex-today", automatic: "auxiliary", reason: sessionorigin.ReasonMaintenanceOrigin, rule: "codex-otel-background-v1"},
		{client: "claude", id: "claude-today", automatic: "unknown", reason: sessionorigin.ReasonOriginSourceUnavailable, rule: "claude-mem-sdk-map-v1"},
		{client: "claude", id: "claude-child", automatic: "unknown", reason: sessionorigin.ReasonTaskChildUnconfirmed, rule: sessionorigin.ReducerVersion},
	})
	return root
}

func readScope(t *testing.T, s Service, scope, client, period string, limit int) SessionScopeView {
	t.Helper()
	view, err := s.SessionScopeView(context.Background(), SessionScopeRequest{Scope: scope, Client: client, Period: period, RecentLimit: limit})
	if err != nil {
		t.Fatalf("SessionScopeView(%s/%s/%s): %v", scope, client, period, err)
	}
	return view
}

func recentKeys(view SessionScopeView) []string {
	keys := []string{}
	for _, item := range view.Recent {
		keys = append(keys, item.Client+"/"+item.SessionID)
	}
	sort.Strings(keys)
	return keys
}

func TestSessionScopeViewPartitionsTheSelectionWithoutTouchingLegacySessions(t *testing.T) {
	root := scopeFixture(t)
	s := scopeService(t, root)
	result, err := s.Build(context.Background(), Request{WireVersion: 1, RecentLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	// The legacy section keeps describing every indexed session.
	legacy := result.Snapshot.Sessions
	if !legacy.Available || legacy.Total != 5 {
		t.Fatalf("legacy sessions changed meaning: available=%v total=%d", legacy.Available, legacy.Total)
	}
	for _, item := range legacy.Periods.Items {
		if item.Period == "today" && item.Client == "all" && item.Sessions != 4 {
			t.Fatalf("legacy today/all = %d, want every indexed session (4)", item.Sessions)
		}
	}
	// The published view is the confirmed default (work, never saved) for
	// every client today.
	embedded := result.Snapshot.SessionScopeView
	if embedded == nil || !embedded.Available || !embedded.Default.Confirmed || *embedded.Default.Value != "work" ||
		!reflect.DeepEqual(*embedded.Selection, SessionScopeSelection{Scope: "work", Client: "all", Period: "today"}) {
		t.Fatalf("embedded view = %+v", embedded)
	}

	work := readScope(t, s, "work", "all", "today", 20)
	aux := readScope(t, s, "auxiliary", "all", "today", 20)
	all := readScope(t, s, "all", "all", "today", 20)
	if !reflect.DeepEqual(*embedded.Counts, *work.Counts) || *embedded.PublicationID != *work.PublicationID {
		t.Fatalf("embedded %+v differs from the explicit read of the same selection %+v", embedded.Counts, work.Counts)
	}
	// Unknown sessions — the task child included — stay in Work.
	if got := recentKeys(work); !reflect.DeepEqual(got, []string{"claude/claude-child", "claude/claude-today", "codex/codex-other"}) {
		t.Fatalf("work = %v", got)
	}
	if got := recentKeys(aux); !reflect.DeepEqual(got, []string{"codex/codex-today"}) {
		t.Fatalf("auxiliary = %v", got)
	}
	if work.Counts.Sessions+aux.Counts.Sessions != all.Counts.Sessions || all.Counts.Sessions != 4 {
		t.Fatalf("work %d + aux %d != all %d", work.Counts.Sessions, aux.Counts.Sessions, all.Counts.Sessions)
	}
	// Projects are a set per selection, never a sum of the two scopes.
	if work.Counts.Projects != 2 || aux.Counts.Projects != 1 || all.Counts.Projects != 3 {
		t.Fatalf("projects work=%d aux=%d all=%d", work.Counts.Projects, aux.Counts.Projects, all.Counts.Projects)
	}
	if *work.Counts.KnownDurationMS != (59*time.Minute).Milliseconds() || *aux.Counts.KnownDurationMS != time.Hour.Milliseconds() {
		t.Fatalf("known durations work=%d aux=%d", *work.Counts.KnownDurationMS, *aux.Counts.KnownDurationMS)
	}
	if *work.OriginCoverage.UnknownCount != 3 || *aux.OriginCoverage.UnknownCount != 0 || *all.OriginCoverage.UnknownCount != 3 {
		t.Fatalf("unknown work=%d aux=%d all=%d", *work.OriginCoverage.UnknownCount, *aux.OriginCoverage.UnknownCount, *all.OriginCoverage.UnknownCount)
	}
	// claude-today's unreadable source makes every scope's coverage partial —
	// Auxiliary too, although the session itself is not in it.
	for name, view := range map[string]SessionScopeView{"work": work, "auxiliary": aux, "all": all} {
		if view.OriginCoverage.Complete || !reflect.DeepEqual(view.OriginCoverage.Reasons, []string{sessionorigin.ReasonOriginSourceUnavailable}) {
			t.Fatalf("%s coverage %+v", name, view.OriginCoverage)
		}
	}
	// Each recent row carries its classification and only safe fields.
	maintenance := aux.Recent[0]
	if maintenance.Origin.Effective != "auxiliary" || maintenance.Origin.ReasonCode != sessionorigin.ReasonMaintenanceOrigin ||
		maintenance.Origin.RuleVersion != "codex-otel-background-v1" || maintenance.Project != "maintenance" {
		t.Fatalf("maintenance row %+v", maintenance)
	}
	encoded, err := json.Marshal(work)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "/Users/example") || strings.Contains(string(encoded), "/private/source.jsonl") {
		t.Fatalf("view leaked a path: %s", encoded)
	}
	// Signals follow the same membership: the maintenance session's edit call
	// is Auxiliary's only tool call and absent from Work; All has both.
	calls := func(view SessionScopeView) int64 {
		var total int64
		for _, item := range view.WorkSignals.Tooling.Items {
			if item.Period != "today" || item.Client != "all" {
				t.Fatalf("signal item for another selection: %+v", item)
			}
			total += item.Calls
		}
		return total
	}
	if !work.WorkSignals.Tooling.Available || calls(work) != 1 || calls(aux) != 1 || calls(all) != 2 {
		t.Fatalf("tooling calls work=%d aux=%d all=%d", calls(work), calls(aux), calls(all))
	}
	// Client and period come before scope.
	codexWeek := readScope(t, s, "work", "codex", "7d", 20)
	if got := recentKeys(codexWeek); !reflect.DeepEqual(got, []string{"codex/codex-other", "codex/codex-week"}) {
		t.Fatalf("codex/7d work = %v", got)
	}
	// One generation answers all of these reads.
	if *work.PublicationID == *aux.PublicationID || readScope(t, s, "work", "all", "today", 20).PublicationID == nil {
		t.Fatal("publication identity must name the selection it answers")
	}
}

func TestSessionScopeViewRecentIsBoundedAndCountsAreNot(t *testing.T) {
	s := scopeService(t, scopeFixture(t))
	view := readScope(t, s, "all", "all", "30d", 2)
	if len(view.Recent) != 2 || view.Counts.Sessions != 5 {
		t.Fatalf("recent %d counts %d", len(view.Recent), view.Counts.Sessions)
	}
}

// The project list is the same selection as the counts: it adds up to them,
// longest first, and the rest of a long list is counted.
func TestSessionScopeViewProjectsAddUpToTheCounts(t *testing.T) {
	root := scopeFixture(t)
	extra := []sessionSeed{}
	for i := range 14 {
		extra = append(extra, sessionSeed{client: "codex", id: fmt.Sprintf("many-%02d", i), project: fmt.Sprintf("/Users/example/private/p%02d", i), first: "2026-08-01T08:00:00Z", last: fmt.Sprintf("2026-08-01T08:%02d:00Z", i+1)})
	}
	extra = append(extra, sessionSeed{client: "claude", id: "untimed", project: "/Users/example/private/p00", first: "", last: "2026-08-01T09:00:00Z"})
	index, err := store.OpenSessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range extra {
		var facts session.RecordFacts
		if seed.client == "codex" {
			facts = session.FactCodexTreeRoot
		}
		if _, err := index.DB.Exec(`INSERT INTO session_metadata(source_path,client,session_id,project,model,parser_version,first_at,last_at,custom_title,record_facts) VALUES('/private/source.jsonl',?,?,?,'',?,?,?,'title of '||?,?)`, seed.client, seed.id, seed.project, session.ParserVersion, seed.first, seed.last, seed.id, facts); err != nil {
			t.Fatal(err)
		}
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	s := scopeService(t, root)
	for _, scope := range []string{"work", "auxiliary", "all"} {
		for _, client := range []string{"all", "codex", "claude", "antigravity"} {
			for _, period := range []string{"today", "7d", "30d"} {
				view := readScope(t, s, scope, client, period, 5)
				sessions, missing, known := view.ProjectsMore.Sessions, 0, int64(0)
				for i, project := range view.Projects {
					if project.Label == "" || strings.Contains(project.Label, "/") {
						t.Fatalf("label %q", project.Label)
					}
					sessions += project.Sessions
					missing += project.MissingDurationCount
					if project.KnownDurationMS != nil {
						known += *project.KnownDurationMS
						if i > 0 && (view.Projects[i-1].KnownDurationMS == nil || *view.Projects[i-1].KnownDurationMS < *project.KnownDurationMS) {
							t.Fatalf("%s/%s/%s order: %+v", scope, client, period, view.Projects)
						}
					}
				}
				if sessions != view.Counts.Sessions || len(view.Projects)+view.ProjectsMore.Projects != view.Counts.Projects || len(view.Projects) > SessionScopeProjectLimit {
					t.Fatalf("%s/%s/%s: %d sessions, %+v, counts %+v", scope, client, period, sessions, view.ProjectsMore, view.Counts)
				}
				if view.ProjectsMore.Projects == 0 && (missing != view.Counts.MissingDurationCount || known != *view.Counts.KnownDurationMS) {
					t.Fatalf("%s/%s/%s: missing %d known %d, counts %+v", scope, client, period, missing, known, view.Counts)
				}
			}
		}
	}
	month := readScope(t, s, "all", "all", "30d", 20)
	if len(month.Projects) != SessionScopeProjectLimit || month.ProjectsMore.Projects != 18-SessionScopeProjectLimit || month.Projects[0].Label != "maintenance" {
		t.Fatalf("projects %+v more %+v", month.Projects, month.ProjectsMore)
	}
	titled := map[string]string{}
	for _, item := range month.Recent {
		titled[item.SessionID] = item.Title
	}
	if titled["untimed"] != "title of untimed" || titled["codex-today"] != "" {
		t.Fatalf("titles %v", titled)
	}
}

func TestSessionScopeViewDurationIsNullOnlyWhenEveryDurationIsMissing(t *testing.T) {
	root := fixtureStateRoot(t)
	seedSelections(t, root)
	// Both sessions end today, but neither has a measurable span: one has no
	// start, the other ends before it starts.
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "no-start", project: "/p/a", model: "gpt-5", first: "", last: "2026-08-13T09:00:00Z"},
		{client: "claude", id: "reversed", project: "/p/b", model: "m", first: "2026-08-13T09:30:00Z", last: "2026-08-13T09:00:00Z"},
	})
	s := scopeService(t, root)
	missing := readScope(t, s, "work", "all", "today", 5)
	if missing.Counts.Sessions != 2 || missing.Counts.KnownDurationMS != nil || missing.Counts.MissingDurationCount != 2 {
		t.Fatalf("every duration missing must be null, never 0: %+v", missing.Counts)
	}
	// One measurable session makes the subtotal known; the other stays counted
	// as missing rather than as zero.
	partial := readScope(t, scopeService(t, scopeFixture(t)), "all", "all", "30d", 5)
	if partial.Counts.KnownDurationMS == nil || partial.Counts.MissingDurationCount != 0 {
		t.Fatalf("measurable selection %+v", partial.Counts)
	}
	empty := readScope(t, s, "auxiliary", "all", "today", 5)
	if !empty.Available || empty.Counts.Sessions != 0 || empty.Counts.KnownDurationMS == nil || *empty.Counts.KnownDurationMS != 0 {
		t.Fatalf("an empty selection is a trusted 0: %+v", empty.Counts)
	}
}

// ASC-DM-R2-F1: the session list and the work signals are different data
// domains. When every indexed session is Auxiliary, Work has no session to
// list, while usage with no text index still belongs to Work (unknown origin)
// and carries real signals. The view states both facts; it neither invents a
// session nor drops the signals.
func TestSessionScopeViewKeepsUsageOnlySignalsWhenNoIndexedSessionIsInScope(t *testing.T) {
	root := fixtureStateRoot(t)
	seedUsage(t, root, []usageSeed{
		{client: "codex", session: "usage-only-work", at: "2026-08-13T08:00:00Z", model: "gpt-5", input: 1200, output: 240, activityKind: "coding", activitySub: "feature", toolKind: "edit", baseName: "main.go", wrote: true},
	})
	seedSessions(t, root, []sessionSeed{
		{client: "codex", id: "indexed-maintenance", project: "/Users/example/private/maintenance", model: "gpt-5", first: "2026-08-13T08:30:00Z", last: "2026-08-13T09:00:00Z"},
	})
	seedOrigins(t, root, []originSeed{
		{client: "codex", id: "indexed-maintenance", automatic: "auxiliary", reason: sessionorigin.ReasonMaintenanceOrigin, rule: "codex-otel-background-v1"},
	})
	s := scopeService(t, root)
	result, err := s.Build(context.Background(), Request{WireVersion: 1, RecentLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if legacy := result.Snapshot.Sessions; !legacy.Available || legacy.Total != 1 {
		t.Fatalf("legacy sessions available=%v total=%d, want the one indexed session", legacy.Available, legacy.Total)
	}
	if all := readScope(t, s, "all", "all", "today", 5); all.Counts.Sessions != 1 {
		t.Fatalf("all sessions = %d, want 1", all.Counts.Sessions)
	}

	work := readScope(t, s, "work", "all", "today", 5)
	if !work.Available || work.Counts.Sessions != 0 || work.Counts.Projects != 0 || len(work.Recent) != 0 {
		t.Fatalf("work must list no session: available=%v counts=%+v recent=%d", work.Available, work.Counts, len(work.Recent))
	}
	signals := work.WorkSignals
	if !signals.Activity.Available || len(signals.Activity.Items) != 1 {
		t.Fatalf("work activity = %+v", signals.Activity)
	}
	var coding, feature int64
	for _, kind := range signals.Activity.Items[0].Kinds {
		if kind.Kind != "coding" {
			continue
		}
		coding = kind.Events
		for _, sub := range kind.Sub {
			if sub.Kind == "feature" {
				feature = sub.Events
			}
		}
	}
	if coding != 1 || feature != 1 {
		t.Fatalf("work coding/feature events = %d/%d, want 1/1", coding, feature)
	}
	if !signals.Workflow.Available || len(signals.Workflow.Items) != 1 ||
		signals.Workflow.Items[0].FilesTouched == nil || *signals.Workflow.Items[0].FilesTouched != 1 {
		t.Fatalf("work workflow = %+v", signals.Workflow)
	}
	if !signals.Tooling.Available || len(signals.Tooling.Items) != 1 || signals.Tooling.Items[0].Calls != 1 ||
		len(signals.Tooling.Items[0].Rows) != 1 || signals.Tooling.Items[0].Rows[0].Kind != "edit" || signals.Tooling.Items[0].Rows[0].Share != 100 {
		t.Fatalf("work tooling = %+v", signals.Tooling)
	}
	for _, item := range signals.Tooling.Items {
		if item.Period != "today" || item.Client != "all" {
			t.Fatalf("signal item for another selection: %+v", item)
		}
	}
	// The usage-only session is not Auxiliary: its signals never move there.
	if aux := readScope(t, s, "auxiliary", "all", "today", 5); aux.Counts.Sessions != 1 || aux.WorkSignals.Tooling.Available {
		t.Fatalf("auxiliary sessions=%d tooling=%+v", aux.Counts.Sessions, aux.WorkSignals.Tooling)
	}
}

func TestSessionScopeViewDefaultsAndUnavailableStates(t *testing.T) {
	ctx := context.Background()
	t.Run("saved default", func(t *testing.T) {
		root := scopeFixture(t)
		setDefaultScope(t, root, "auxiliary")
		result, err := scopeService(t, root).Build(ctx, Request{WireVersion: 1, RecentLimit: 5})
		if err != nil {
			t.Fatal(err)
		}
		view := result.Snapshot.SessionScopeView
		if view.Selection.Scope != "auxiliary" || *view.Default.Revision != 1 || view.Counts.Sessions != 1 {
			t.Fatalf("saved default view %+v", view)
		}
	})
	t.Run("unreadable core", func(t *testing.T) {
		root := scopeFixture(t)
		if err := os.WriteFile(filepath.Join(root, "agentdeck.sqlite3"), []byte("not a database"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := scopeService(t, root)
		result, err := s.Build(ctx, Request{WireVersion: 1, RecentLimit: 5})
		if err != nil {
			t.Fatal(err)
		}
		view := result.Snapshot.SessionScopeView
		// An unconfirmed default never becomes Work: there is no selection.
		if view.Available || view.Default.Confirmed || view.Default.Value != nil || view.Selection != nil || *view.Reason != SessionScopeReasonDefaultUnconfirmed || view.Counts != nil {
			t.Fatalf("unconfirmed default view %+v", view)
		}
		explicit := readScope(t, s, "work", "all", "today", 5)
		if explicit.Available || *explicit.Reason != sessionorigin.PublicationReasonClassificationUnavailable || explicit.Counts != nil || explicit.OriginCoverage != nil {
			t.Fatalf("unreadable classification must be unavailable, not unknown: %+v", explicit)
		}
	})
	t.Run("absent core", func(t *testing.T) {
		root := fixtureStateRoot(t)
		seedSessions(t, root, []sessionSeed{
			{client: "codex", id: "only", project: "/p/a", model: "gpt-5", first: "2026-08-13T08:00:00Z", last: "2026-08-13T09:00:00Z"},
		})
		view := readScope(t, scopeService(t, root), "work", "all", "today", 5)
		if !view.Available || view.Counts.Sessions != 1 || *view.OriginCoverage.UnknownCount != 1 || view.Recent[0].Origin.ReasonCode != sessionorigin.ReasonOriginMetadataMissing {
			t.Fatalf("a never-created core is a confirmed empty classification: %+v", view)
		}
		if _, err := os.Lstat(filepath.Join(root, "agentdeck.sqlite3")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading created the core: %v", err)
		}
	})
	t.Run("absent session index", func(t *testing.T) {
		root := fixtureStateRoot(t)
		seedSelections(t, root)
		view := readScope(t, scopeService(t, root), "work", "all", "today", 5)
		if view.Available || *view.Reason != sessionorigin.PublicationReasonSessionsUnavailable || !view.Default.Confirmed {
			t.Fatalf("missing index %+v", view)
		}
	})
}

func TestSessionScopeRequestValidationRejectsBeforeReading(t *testing.T) {
	root := filepath.Join(t.TempDir(), "never-created")
	s := scopeService(t, root)
	for _, request := range []SessionScopeRequest{
		{Scope: "", Client: "all", Period: "today", RecentLimit: 5},
		{Scope: "Work", Client: "all", Period: "today", RecentLimit: 5},
		{Scope: "work", Client: "", Period: "today", RecentLimit: 5},
		{Scope: "work", Client: "all", Period: "90d", RecentLimit: 5},
		{Scope: "work", Client: "all", Period: "today", RecentLimit: 0},
		{Scope: "work", Client: "all", Period: "today", RecentLimit: MaxRecentLimit + 1},
	} {
		if _, err := s.SessionScopeView(context.Background(), request); !errors.Is(err, ErrInvalidSessionScope) {
			t.Fatalf("%+v: %v", request, err)
		}
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation touched state: %v", err)
	}
}

// treeDigest fingerprints every regular file under root, so a read that
// writes, migrates or adds anything is detected.
func treeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	digests := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(contents)
		digests[path] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return digests
}

func TestSessionScopeViewReadsWithoutWriting(t *testing.T) {
	root := scopeFixture(t)
	s := scopeService(t, root)
	before := treeDigest(t, root)
	generation, err := store.ReadServingGeneration(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"work", "auxiliary", "all"} {
		for _, client := range []string{"all", "codex", "claude", "antigravity"} {
			for _, period := range []string{"today", "7d", "30d"} {
				readScope(t, s, scope, client, period, 5)
			}
		}
	}
	after, err := store.ReadServingGeneration(context.Background(), root)
	if err != nil || after != generation {
		t.Fatalf("generation moved: %+v -> %+v (%v)", generation, after, err)
	}
	if !reflect.DeepEqual(before, treeDigest(t, root)) {
		t.Fatal("session-scope reads changed state bytes")
	}
}

func TestServingPublicationCarriesTheViewAndTrimsItsRecentRows(t *testing.T) {
	root := scopeFixture(t)
	s := scopeService(t, root)
	ctx := context.Background()
	published, err := s.PublishServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: 5}, false)
	if err != nil {
		t.Fatal(err)
	}
	view := published.Payload.Data.SessionScopeView
	if view == nil || !view.Available || len(view.Recent) != 3 {
		t.Fatalf("published view %+v", view)
	}
	read, err := s.ReadOrBootstrapServingSnapshot(ctx, Request{WireVersion: 1, RecentLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	trimmed := read.Payload.Data.SessionScopeView
	if len(trimmed.Recent) != 1 || trimmed.Counts.Sessions != 3 || *trimmed.PublicationID != *view.PublicationID {
		t.Fatalf("trimmed view %+v", trimmed)
	}
	// A today-only bootstrap names the default selection but carries no
	// session data, so it is unavailable rather than legacy or empty.
	today, err := s.BuildToday(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap := today.Snapshot.SessionScopeView
	if bootstrap == nil || bootstrap.Available || *bootstrap.Reason != sessionorigin.PublicationReasonSessionsUnavailable ||
		bootstrap.Selection == nil || bootstrap.Selection.Scope != "work" || bootstrap.Counts != nil {
		t.Fatalf("today-only view %+v", bootstrap)
	}
}

func TestPeriodDurationAgreementKeepsSessionSpans(t *testing.T) {
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, location)
	windows := desktopPeriodRanges(now, location)
	if windows[0].end.Sub(windows[0].start) != 25*time.Hour {
		t.Fatal("fixture day must include the fall-back hour")
	}
	for _, window := range windows {
		t.Run(window.name, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			lo, hi := window.start, window.end
			hour := time.Hour
			seeds := []sessionSeed{}
			values := []session.Metadata{}
			add := func(id string, first, last time.Time) {
				var firstAt string
				if !first.IsZero() {
					firstAt = first.Format(time.RFC3339Nano)
				}
				lastAt := last.Format(time.RFC3339Nano)
				seeds = append(seeds, sessionSeed{client: "codex", id: id, project: "/work/" + id, first: firstAt, last: lastAt})
				values = append(values, session.Metadata{Client: "codex", SessionID: id, ProjectID: id, ProjectLabel: id, FirstAt: firstAt, LastAt: lastAt})
			}
			add("cross", lo.Add(-48*hour), lo.Add(hour))
			add("inside", lo.Add(hour), lo.Add(3*hour))
			add("edge", lo, lo.Add(hour))
			add("last-at-start", lo.Add(-hour), lo)
			add("missing", time.Time{}, lo.Add(hour))
			add("backwards", lo.Add(2*hour), lo.Add(hour))
			add("last-at-end", lo, hi)
			add("future", lo, hi.Add(hour))
			seedSessions(t, root, seeds)
			seedOrigins(t, root, []originSeed{
				{client: "codex", id: "inside", automatic: "auxiliary", reason: sessionorigin.ReasonMaintenanceOrigin, rule: sessionorigin.RuleCodexOTelTUIBackgroundV1},
				{client: "codex", id: "last-at-start", automatic: "auxiliary", reason: sessionorigin.ReasonMaintenanceOrigin, rule: sessionorigin.RuleCodexOTelTUIBackgroundV1},
				{client: "codex", id: "backwards", automatic: "auxiliary", reason: sessionorigin.ReasonMaintenanceOrigin, rule: sessionorigin.RuleCodexOTelTUIBackgroundV1},
			})
			s := scopeService(t, root)
			s.Now, s.Location = func() time.Time { return now }, location
			core, err := store.OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			index, err := store.OpenSessionsReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			reader := sessionorigin.Reader{Core: core, Sessions: index, StateRoot: root, Home: s.Home}
			for _, scope := range []string{"work", "auxiliary", "all"} {
				wantSessions, wantMissing := 3, 1
				wantHours := int64(2)
				if scope == "all" {
					wantSessions, wantMissing, wantHours = 6, 2, 4
				}
				view := readScope(t, s, scope, "all", window.name, 10)
				if view.Counts == nil || view.Counts.Sessions != wantSessions || view.Counts.MissingDurationCount != wantMissing ||
					view.Counts.KnownDurationMS == nil || *view.Counts.KnownDurationMS != wantHours*hour.Milliseconds() {
					t.Fatalf("%s scope duration/count: %+v", scope, view.Counts)
				}
				raw, err := reader.Select(ctx, sessionorigin.Selection{Scope: scope, From: lo, To: hi}, nil)
				if err != nil || raw.Counts.AverageDurationMS == nil || *raw.Counts.AverageDurationMS != hour.Milliseconds() {
					t.Fatalf("%s scope average: %+v %v", scope, raw.Counts, err)
				}
				var projectMS int64
				var projectSessions, missing int
				for _, project := range view.Projects {
					projectSessions += project.Sessions
					missing += project.MissingDurationCount
					if project.KnownDurationMS != nil {
						projectMS += *project.KnownDurationMS
					}
					if project.Label == "last-at-start" && (project.KnownDurationMS == nil || *project.KnownDurationMS != 0) {
						t.Fatalf("valid zero at period start: %+v", project)
					}
				}
				if projectSessions != wantSessions || missing != wantMissing || projectMS != *view.Counts.KnownDurationMS {
					t.Fatalf("%s project totals %d/%d/%d, counts %+v", scope, projectSessions, missing, projectMS, view.Counts)
				}
				if scope == "all" {
					if view.Projects[0].Label != "inside" {
						t.Fatalf("scope projects sorted by full duration: %+v", view.Projects)
					}
					for _, row := range view.Recent {
						if row.SessionID == "cross" && (row.FirstAt != seeds[0].first || row.LastAt != seeds[0].last) {
							t.Fatalf("recent row changed the full span: %+v", row)
						}
					}
				}
			}
			legacy := sessionsPeriodItem(values, window.name, lo, hi, "all")
			if legacy.Sessions != 6 || legacy.TotalDurationSeconds != 14400 || legacy.MedianDurationSeconds != 3600 ||
				len(legacy.Projects) != 6 || legacy.Projects[0].Project != "inside" || legacy.Projects[0].DurationSeconds != 7200 {
				t.Fatalf("desktop period duration/order: %+v", legacy)
			}
		})
	}
	t.Run("DST repeated hour counts", func(t *testing.T) {
		day := windows[0]
		value := session.Metadata{Client: "codex", FirstAt: day.start.Add(-time.Hour).Format(time.RFC3339),
			LastAt: day.end.Add(-time.Hour).Format(time.RFC3339)}
		item := sessionsPeriodItem([]session.Metadata{value}, day.name, day.start, day.end, "all")
		if item.TotalDurationSeconds != 24*3600 {
			t.Fatalf("clipped 25-hour DST day: %+v", item)
		}
	})
}

func TestScopeDurationUsesCalendarStartsAcrossBothDSTTransitions(t *testing.T) {
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, period, start string
		month               time.Month
		day                 int
	}{
		{"spring", "7d", "2026-03-04T00:00:00-08:00", time.March, 10},
		{"spring", "30d", "2026-02-09T00:00:00-08:00", time.March, 10},
		{"fall", "7d", "2026-10-28T00:00:00-07:00", time.November, 3},
		{"fall", "30d", "2026-10-05T00:00:00-07:00", time.November, 3},
	} {
		t.Run(tc.name+"/"+tc.period, func(t *testing.T) {
			start, err := time.Parse(time.RFC3339, tc.start)
			if err != nil {
				t.Fatal(err)
			}
			first := start.Add(-30 * time.Minute)
			last := start.Add(time.Hour + time.Millisecond)
			root := t.TempDir()
			seedSessions(t, root, []sessionSeed{{
				client: "codex", id: "across-start", project: "/work/fixture",
				first: first.Format(time.RFC3339Nano), last: last.Format(time.RFC3339Nano),
			}})
			seedOrigins(t, root, nil)
			s := scopeService(t, root)
			s.Location = location
			s.Now = func() time.Time { return time.Date(2026, tc.month, tc.day, 12, 0, 0, 0, location) }
			view := readScope(t, s, "all", "all", tc.period, 1)
			const want = int64(3600001)
			if view.Counts == nil || view.Counts.Sessions != 1 || view.Counts.MissingDurationCount != 0 ||
				view.Counts.KnownDurationMS == nil || *view.Counts.KnownDurationMS != want {
				t.Fatalf("calendar start %s did not clip to %d milliseconds: %+v", tc.start, want, view.Counts)
			}
		})
	}
}

func TestConfiguredObserverProjectsReachBothDesktopSessionViews(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	s := scopeService(t, root)
	repo := filepath.Join(s.Home, "repository")
	dataDir := filepath.Join(repo, "instrumentation")
	custom := filepath.Join(dataDir, "observer-sessions")
	seedSessions(t, root, []sessionSeed{
		{client: "claude", id: "custom", project: custom, first: "2026-08-13T07:01:00Z", last: "2026-08-13T07:02:00Z"},
		{client: "claude", id: "standard", project: filepath.Join(s.Home, ".claude-mem", "observer-sessions"), first: "2026-08-13T07:01:00Z", last: "2026-08-13T07:03:00Z"},
	})
	seedOrigins(t, root, nil)
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err := index.DB.Exec("UPDATE session_metadata SET project_root=? WHERE session_id='custom'", repo); err != nil {
		t.Fatal(err)
	}
	if err := sessionorigin.SaveSourceConfig(root, sessionorigin.SourceConfig{
		ClaudeMem: sessionorigin.AdapterConfig{DataDir: dataDir, Disabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	revision := func() int64 {
		t.Helper()
		var value int64
		if err := index.DB.QueryRow("SELECT revision FROM serving_generation").Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := revision()
	assertGroups := func(customLabel string, projects int) {
		t.Helper()
		var legacy Result
		s.loadSessions(ctx, 5, fixtureNow, &legacy)
		scope := readScope(t, s, "all", "all", "today", 5)
		if scope.Counts == nil || scope.Counts.Projects != projects || len(scope.Projects) != projects ||
			len(scope.Recent) != 2 || len(legacy.Snapshot.Sessions.Items) != 2 {
			t.Fatalf("legacy=%+v scope=%+v", legacy.Snapshot.Sessions, scope)
		}
		want := map[string]string{"custom": customLabel, "standard": session.LabelClaudeMem}
		for _, row := range legacy.Snapshot.Sessions.Items {
			if row.Project != want[row.SessionID] {
				t.Fatalf("legacy row %s: %q want %q", row.SessionID, row.Project, want[row.SessionID])
			}
		}
		for _, row := range scope.Recent {
			if row.Project != want[row.SessionID] {
				t.Fatalf("scope row %s: %q want %q", row.SessionID, row.Project, want[row.SessionID])
			}
		}
	}
	assertGroups(session.LabelClaudeMem, 1)
	if err := os.WriteFile(filepath.Join(sessionorigin.SourceConfigDir(root), "sources.json"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertGroups("repository", 2)
	if after := revision(); after != before {
		t.Fatalf("the desktop read advanced the index: %d -> %d", before, after)
	}
}

func TestOpenCodeDesktopUsageKeepsSessionScopeContract(t *testing.T) {
	root := scopeFixture(t)
	s := scopeService(t, root)
	ctx := t.Context()
	asOf := fixtureNow
	batch, err := s.SessionScopeBatch(ctx, SessionScopeRequest{Scope: "all", AsOf: asOf, RecentLimit: DefaultRecentLimit})
	if err != nil || len(batch.Views) != 12 {
		t.Fatalf("batch has %d views: %v", len(batch.Views), err)
	}
	var generation string
	for i, view := range batch.Views {
		client := []string{"all", "codex", "claude", "antigravity"}[i/3]
		period := []string{"today", "7d", "30d"}[i%3]
		if !view.Available || view.Selection == nil || view.Selection.Client != client || view.Selection.Period != period ||
			view.GenerationID == nil || view.GeneratedAt == nil || *view.GeneratedAt != asOf.UTC().Format(time.RFC3339Nano) {
			t.Fatalf("%s/%s: %+v", client, period, view)
		}
		if i == 0 {
			generation = *view.GenerationID
		} else if *view.GenerationID != generation {
			t.Fatal("session batch mixed generations")
		}
	}
	if _, err := s.SessionScopeView(ctx, SessionScopeRequest{Scope: "all", Client: "opencode", Period: "today", RecentLimit: DefaultRecentLimit}); !errors.Is(err, ErrInvalidSessionScope) {
		t.Fatalf("OpenCode origin scope was accepted: %v", err)
	}
	result, err := s.Build(ctx, Request{WireVersion: 1, RecentLimit: DefaultRecentLimit})
	if err != nil || !result.Snapshot.Sessions.Available || result.Snapshot.Sessions.Total != 5 {
		t.Fatalf("legacy session totals: %+v, %v", result.Snapshot.Sessions, err)
	}
	for _, item := range result.Snapshot.Sessions.Periods.Items {
		if item.Client == "opencode" {
			t.Fatal("OpenCode appeared in legacy session periods")
		}
	}
	for _, item := range result.Snapshot.Sessions.WorkSignals.Activity.Items {
		if item.Client == "opencode" {
			t.Fatal("OpenCode appeared in work signals")
		}
	}
}

// UseOpenCodeHistoryReaderForTest lets the integration fixture expire just
// the T2 query, leaving the rest of the desktop publication on a live context.
func UseOpenCodeHistoryReaderForTest(service *Service, read func(context.Context, string, ingest.Container) (store.OpenCodeHistory, error)) {
	service.readOpenCodeHistory = read
}
