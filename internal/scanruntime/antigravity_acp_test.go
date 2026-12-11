package scanruntime

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Fictional instance directory names; they appear only in directory names.
const (
	acpAlpha = "fixtureinstancealpha"
	acpBravo = "fixtureinstancebravo"
)

func acpChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0700) })
}

func acpStateRoot(t *testing.T) string {
	t.Helper()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func acpRound(t *testing.T, home, stateRoot string) Result {
	t.Helper()
	r := newRound(home)
	r.execute(t.Context(), stateRoot, false)
	result, err := r.wait(t.Context(), ScopeBoth)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// acpRequireNoNames searches every byte of the state root, including SQLite
// sidecars, for the given fictional names.
func acpRequireNoNames(t *testing.T, root string, names ...string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, name := range names {
			if bytes.Contains(data, []byte(name)) {
				t.Errorf("%s contains %q", strings.TrimPrefix(path, root), name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityACPUnreadableRootsNeverStoreInstanceNames(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "native-own", "", "")
	fixture.Log(t, cli, "native-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 6, ""))
	bravo := fixture.ACPRoot(t, home, acpBravo)
	fixture.Row(t, fixture.Summary(t, bravo, false), "bravo-own", "", "")
	fixture.Log(t, bravo, "bravo-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 7, ""))
	acpRound(t, home, stateRoot)
	acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
	acpChmod(t, filepath.Dir(bravo), 0)
	result := acpRound(t, home, stateRoot)
	want := map[string]bool{"source_permission_denied": true}
	for _, issues := range [][]ingest.SourceIssue{result.Usage.Issues, result.Session.Issues} {
		var acp int
		for _, issue := range issues {
			if issue.Path == platform.AntigravityACPRootName {
				acp++
				if issue.Category != "transcript" || !want[issue.Reason] {
					t.Errorf("unexpected ACP issue %+v", issue)
				}
			}
		}
		if acp == 0 {
			t.Errorf("no ACP root issue in %+v", issues)
		}
	}
	core, err := store.OpenReadOnly(t.Context(), stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := core.SourceIssues(t.Context())
	_ = core.Close()
	if err != nil {
		t.Fatal(err)
	}
	var acpStored int
	for _, issue := range stored {
		if issue.Path == platform.AntigravityACPRootName && issue.Category == "transcript" && issue.Reason == "source_permission_denied" {
			acpStored++
		}
	}
	if acpStored == 0 {
		t.Errorf("stored source issues lack the ACP root: %+v", stored)
	}
	acpRequireNoNames(t, stateRoot, acpAlpha, acpBravo)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{acpAlpha, acpBravo, ".agentdeck-acp"} {
		if bytes.Contains(encoded, []byte(text)) {
			t.Errorf("scan result renders %q", text)
		}
	}

	// After recovery, and after a round of only one domain while the roots
	// fail again, the databases still hold no instance name.
	_ = os.Chmod(filepath.Join(alpha, platform.AntigravitySummaryDB), 0600)
	_ = os.Chmod(filepath.Dir(bravo), 0700)
	if result := acpRound(t, home, stateRoot); len(result.Usage.Issues)+len(result.Session.Issues) != 0 {
		t.Fatalf("issues remained after recovery: %+v %+v", result.Usage.Issues, result.Session.Issues)
	}
	acpRequireNoNames(t, stateRoot, acpAlpha, acpBravo)
	acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
	acpChmod(t, filepath.Dir(bravo), 0)
	acpUsageOnly(t, home, stateRoot)
	acpRequireNoNames(t, stateRoot, acpAlpha, acpBravo)
	acpSessionOnly(t, home, stateRoot)
	acpRequireNoNames(t, stateRoot, acpAlpha, acpBravo)
}

// acpUsageOnly runs one usage-domain scan with its remembered failures, the
// way a scan of only that domain saves them.
func acpUsageOnly(t *testing.T, home, stateRoot string) {
	t.Helper()
	ctx := t.Context()
	core, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	failures, err := core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	service := usage.New(core, home)
	service.Failures = failures
	if _, err := service.Scan(ctx); err != nil && !ingest.IsSourceReadError(err) {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveSourceFailures(ctx, ingest.ConsumerUsage, failures, ingest.WithHidden(home, sources, store.KnownSources(ctx, stateRoot))); err != nil {
		t.Fatal(err)
	}
}

func acpSessionOnly(t *testing.T, home, stateRoot string) {
	t.Helper()
	ctx := t.Context()
	core, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	sessions, err := store.OpenSessions(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	failures, err := core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	sources = ingest.WithHidden(home, sources, store.KnownSources(ctx, stateRoot))
	if _, err := session.ScanWithOptions(ctx, sessions.DB, home, session.ScanOptions{PreparedSources: sources, Failures: failures}); err != nil && !ingest.IsSourceReadError(err) {
		t.Fatal(err)
	}
	if err := core.SaveSourceFailures(ctx, ingest.ConsumerSession, failures, sources); err != nil {
		t.Fatal(err)
	}
}

func acpLogical(t *testing.T, home, id string) string {
	t.Helper()
	return platform.AntigravityLogPath(fixture.Roots(t, home)[0], id, platform.AntigravityPrimaryLog)
}

func acpText(id, text string, step, input int) string {
	return fixture.Planner(step, input, `,"text":"`+text+`"`)
}

// acpRow returns every column of one row as text, or "" when it is absent.
func acpRow(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(values...))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

type acpStores struct{ core, sessions *store.Store }

func acpOpen(t *testing.T, stateRoot string) acpStores {
	t.Helper()
	core, err := store.OpenReadOnly(t.Context(), stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	sessions, err := store.OpenSessionsReadOnly(t.Context(), stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sessions.Close() })
	return acpStores{core, sessions}
}

// acpCheckpointRows are the committed per-source checkpoints of both domains.
func (s acpStores) checkpointRows(t *testing.T, path string) string {
	t.Helper()
	return acpRow(t, s.core.DB, "SELECT * FROM usage_source_files WHERE path=?", path) + "\n" +
		acpRow(t, s.sessions.DB, "SELECT * FROM session_sources WHERE source_path=?", path)
}

// coverage is the state of path in the current inventory of each database.
func (s acpStores) coverage(t *testing.T, path string) [2]string {
	t.Helper()
	var states [2]string
	for i, db := range []*store.Store{s.core, s.sessions} {
		states[i] = acpRow(t, db.DB, `SELECT c.state FROM source_domain_checkpoints c JOIN domain_coverage_heads h USING(inventory_id) WHERE c.source_path=?`, path)
	}
	return states
}

func (s acpStores) events(t *testing.T, sessionID string) string {
	t.Helper()
	return acpRow(t, s.core.DB, "SELECT count(*), coalesce(sum(input_tokens),0) FROM usage_events WHERE client='antigravity' AND session_id=?", sessionID)
}

func (s acpStores) found(t *testing.T, text string) bool {
	t.Helper()
	matches, err := session.Search(t.Context(), s.sessions.DB, text)
	if err != nil {
		t.Fatal(err)
	}
	return len(matches) > 0
}

func TestAntigravityACPFailureLeavesOtherConversationsUntouched(t *testing.T) {
	failures := map[string]func(t *testing.T, alpha string){
		"instance unreadable": func(t *testing.T, alpha string) { acpChmod(t, filepath.Dir(alpha), 0) },
		"summary unreadable": func(t *testing.T, alpha string) {
			acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
		},
		"brain unreadable": func(t *testing.T, alpha string) { acpChmod(t, filepath.Join(alpha, "brain"), 0) },
		"log unreadable": func(t *testing.T, alpha string) {
			acpChmod(t, platform.AntigravityLogPath(alpha, "alpha-own", platform.AntigravityPrimaryLog), 0)
		},
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			stateRoot := acpStateRoot(t)
			cli := fixture.Roots(t, home)[0]
			native := fixture.Summary(t, cli, false)
			fixture.RowAt(t, native, "native-maint", "", "", "shared-project")
			fixture.MarkBrainUpdate(t, native, "native-maint")
			fixture.Log(t, cli, "native-maint", platform.AntigravityPrimaryLog, acpText("native-maint", "NativeMaintText", 1, 5))
			alpha := fixture.ACPRoot(t, home, acpAlpha)
			fixture.RowAt(t, fixture.Summary(t, alpha, true), "alpha-own", "", "/synthetic/acp-project", "shared-project")
			fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, acpText("alpha-own", "AlphaOwnText", 1, 6))
			bravo := fixture.ACPRoot(t, home, acpBravo)
			fixture.Row(t, fixture.Summary(t, bravo, false), "bravo-own", platform.AntigravityACPRootName, "")
			fixture.Log(t, bravo, "bravo-own", platform.AntigravityPrimaryLog, acpText("bravo-own", "BravoOwnText", 1, 7))
			acpRound(t, home, stateRoot)
			others := []string{acpLogical(t, home, "native-maint"), acpLogical(t, home, "bravo-own")}
			before := map[string]string{}
			stores := acpOpen(t, stateRoot)
			for _, path := range others {
				before[path] = stores.checkpointRows(t, path)
			}
			alphaEvents := stores.events(t, "alpha-own")
			fail(t, alpha)
			acpRound(t, home, stateRoot)
			stores = acpOpen(t, stateRoot)
			for _, path := range others {
				if got := stores.checkpointRows(t, path); got != before[path] {
					t.Errorf("%s was read again:\nbefore %s\nafter  %s", filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path)))), before[path], got)
				}
				if got := stores.coverage(t, path); got != [2]string{"complete", "complete"} {
					t.Errorf("%s coverage = %v", filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path)))), got)
				}
			}
			if got := stores.coverage(t, acpLogical(t, home, "alpha-own")); got[0] == "complete" || got[1] == "complete" {
				t.Errorf("Alpha's own conversation was not marked partial: %v", got)
			}
			if got := stores.events(t, "alpha-own"); got != alphaEvents || !stores.found(t, "AlphaOwnText") {
				t.Errorf("Alpha's own conversation lost its facts: events %s, was %s", got, alphaEvents)
			}
		})
	}
}

func TestAntigravityACPScansWithUnavailableNativeRoot(t *testing.T) {
	home, stateRoot := t.TempDir(), acpStateRoot(t)
	roots := fixture.Roots(t, home)
	const retained, retainedText = "native-retained", "FauxNativeRetained"
	fixture.Row(t, fixture.Summary(t, roots[0], false), retained, "", "")
	fixture.Log(t, roots[0], retained, platform.AntigravityPrimaryLog, acpText(retained, retainedText, 1, 5))
	acpRound(t, home, stateRoot)
	before := acpOpen(t, stateRoot)
	if before.events(t, retained) != "1 5" || !before.found(t, retainedText) {
		t.Fatal("the native source must be published before its root becomes unavailable")
	}

	// A no-follow open fails at the native root, even for a log whose
	// existence under that root has never been established.
	moved := filepath.Join(t.TempDir(), "native")
	if err := os.Rename(roots[0], moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, roots[0]); err != nil {
		t.Fatal(err)
	}

	const listed, replica = "native-listed", "native-replica"
	fixture.Row(t, fixture.Summary(t, roots[1], false), listed, "", "")
	fixture.Log(t, roots[2], replica, platform.AntigravityPrimaryLog, acpText(replica, "FauxUnverifiedNativeReplica", 1, 10))

	acp := fixture.ACPRoot(t, home, acpAlpha)
	summary := fixture.Summary(t, acp, false)
	cases := []struct {
		id, text, log string
		imported      bool
	}{
		{"acp-primary", "FauxACPOnlyPrimary", platform.AntigravityPrimaryLog, true},
		{"acp-fallback", "FauxACPOnlyFallback", platform.AntigravityFullLog, true},
		{listed, "FauxACPNativeListed", platform.AntigravityPrimaryLog, false},
		{replica, "FauxACPNativeReplica", platform.AntigravityPrimaryLog, false},
	}
	for _, tc := range cases {
		fixture.Row(t, summary, tc.id, platform.AntigravityACPRootName, "")
		fixture.Log(t, acp, tc.id, tc.log, acpText(tc.id, tc.text, 1, 7))
	}

	result := acpRound(t, home, stateRoot)
	issue := ingest.SourceIssue{Path: filepath.Base(roots[0]), Category: "transcript", Reason: "source_unreadable"}
	if !slices.Contains(result.Usage.Issues, issue) || !slices.Contains(result.Session.Issues, issue) {
		t.Errorf("native root failure must remain visible in both domains: usage=%v session=%v", result.Usage.Issues, result.Session.Issues)
	}
	stores := acpOpen(t, stateRoot)
	const coverageState = `SELECT i.state FROM inventory_runs i JOIN domain_coverage_heads h USING(inventory_id)`
	if usage, session := acpRow(t, stores.core.DB, coverageState), acpRow(t, stores.sessions.DB, coverageState); usage != "partial" || session != "partial" {
		t.Errorf("native root failure must keep both inventories partial: usage=%q session=%q", usage, session)
	}
	for _, tc := range cases {
		wantEvents, wantCoverage := "0 0", [2]string{"failed", "failed"}
		if tc.imported {
			wantEvents, wantCoverage = "1 7", [2]string{"complete", "complete"}
		}
		events := stores.events(t, tc.id)
		indexed := stores.found(t, tc.text)
		coverage := stores.coverage(t, acpLogical(t, home, tc.id))
		if events != wantEvents || indexed != tc.imported || coverage != wantCoverage {
			t.Errorf("%s: usage=%q indexed=%v coverage=%v, want %q, %v, %v", tc.id, events, indexed, coverage, wantEvents, tc.imported, wantCoverage)
		}
	}
	if stores.events(t, retained) != "1 5" || !stores.found(t, retainedText) {
		t.Error("the unavailable native source lost previously committed usage or session facts")
	}
}

func TestAntigravityACPSummaryRewriteAcrossScans(t *testing.T) {
	states := map[string]func(t *testing.T, home, alpha string) func(){
		"summary unreadable": func(t *testing.T, home, alpha string) func() {
			path := filepath.Join(alpha, platform.AntigravitySummaryDB)
			acpChmod(t, path, 0)
			return func() { _ = os.Chmod(path, 0600) }
		},
		"instance unreadable": func(t *testing.T, home, alpha string) func() {
			acpChmod(t, filepath.Dir(alpha), 0)
			return func() { _ = os.Chmod(filepath.Dir(alpha), 0700) }
		},
		"root limit": func(t *testing.T, home, alpha string) func() {
			container := fixture.ACPContainer(t, home)
			for i := range platform.AntigravityACPMaxRoots {
				if err := os.MkdirAll(filepath.Join(container, fmt.Sprintf("aaa-pad-%03d", i), platform.AntigravityACPRootName), 0700); err != nil {
					t.Fatal(err)
				}
			}
			return func() {
				for i := range platform.AntigravityACPMaxRoots {
					_ = os.RemoveAll(filepath.Join(container, fmt.Sprintf("aaa-pad-%03d", i)))
				}
			}
		},
	}
	for name, apply := range states {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			stateRoot := acpStateRoot(t)
			cli := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, cli, false), "rewritten", "", "")
			log := fixture.Log(t, cli, "rewritten", platform.AntigravityPrimaryLog, acpText("rewritten", "RewrittenText", 1, 9))
			alpha := fixture.ACPRoot(t, home, acpAlpha)
			fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
			fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, acpText("alpha-own", "AlphaOwnText", 1, 6))
			acpRound(t, home, stateRoot)
			logical := acpLogical(t, home, "rewritten")
			stores := acpOpen(t, stateRoot)
			events := stores.events(t, "rewritten")
			if err := os.Remove(log); err != nil {
				t.Fatal(err)
			}
			clear := apply(t, home, alpha)
			acpRound(t, home, stateRoot)
			stores = acpOpen(t, stateRoot)
			identity := acpRow(t, stores.core.DB, "SELECT identity FROM usage_source_files WHERE path=?", logical)
			if strings.HasPrefix(identity, "agy:summary:") || stores.events(t, "rewritten") != events || !stores.found(t, "RewrittenText") {
				t.Errorf("the conversation was rewritten while a root failed: identity %s events %s", identity, stores.events(t, "rewritten"))
			}
			if got := stores.coverage(t, logical); got[0] == "complete" || got[1] == "complete" {
				t.Errorf("the deferred conversation was not marked partial: %v", got)
			}
			for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
				raw, _, err := stores.core.Setting(t.Context(), "scan.source_failures."+consumer)
				if err != nil {
					t.Fatal(err)
				}
				var entries map[string]ingest.FailedGeneration
				if err := json.Unmarshal([]byte(raw), &entries); err != nil {
					t.Fatal(err)
				}
				if entry, ok := entries[logical]; !ok || !entry.Retry || entry.Issue.Reason != "source_changed" {
					t.Errorf("%s cache entry of the deferred rewrite = %+v, found=%v", consumer, entry, ok)
				}
			}
			clear()
			acpRound(t, home, stateRoot)
			stores = acpOpen(t, stateRoot)
			if identity := acpRow(t, stores.core.DB, "SELECT identity FROM usage_source_files WHERE path=?", logical); !strings.HasPrefix(identity, "agy:summary:") {
				t.Errorf("the rewrite did not happen after the problem cleared: %s", identity)
			}
		})
	}
}

func TestAntigravityACPInstancesComeAndGo(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	cli := fixture.Roots(t, home)[0]
	native := fixture.Summary(t, cli, false)
	fixture.Row(t, native, "native-own", "", "")
	fixture.Row(t, native, "shared", "", "")
	fixture.Log(t, cli, "native-own", platform.AntigravityPrimaryLog, acpText("native-own", "NativeOwnText", 1, 5))
	fixture.Log(t, cli, "shared", platform.AntigravityPrimaryLog, acpText("shared", "SharedText", 1, 11))
	noIssues := func(result Result) {
		t.Helper()
		if len(result.Usage.Issues)+len(result.Session.Issues) != 0 {
			t.Fatalf("unexpected issues: %+v %+v", result.Usage.Issues, result.Session.Issues)
		}
	}
	// No container, then an empty container: no ACP source and no warning.
	noIssues(acpRound(t, home, stateRoot))
	if err := os.MkdirAll(fixture.ACPContainer(t, home), 0700); err != nil {
		t.Fatal(err)
	}
	noIssues(acpRound(t, home, stateRoot))
	writeInstance := func(instance, id, text string, input int) string {
		root := fixture.ACPRoot(t, home, instance)
		db := fixture.Summary(t, root, false)
		fixture.Row(t, db, id, "", "")
		fixture.Row(t, db, "shared", "", "")
		fixture.Log(t, root, id, platform.AntigravityPrimaryLog, acpText(id, text, 1, input))
		fixture.Log(t, root, "shared", platform.AntigravityPrimaryLog, acpText("shared", "SharedText", 1, 11))
		fixture.Log(t, root, "pair", platform.AntigravityPrimaryLog, acpText("pair", "PairText", 1, 13))
		fixture.Row(t, db, "pair", "", "")
		return root
	}
	alpha := writeInstance(acpAlpha, "alpha-own", "AlphaOwnText", 6)
	noIssues(acpRound(t, home, stateRoot))
	stores := acpOpen(t, stateRoot)
	if !stores.found(t, "AlphaOwnText") || stores.events(t, "alpha-own") != "1 6" || stores.events(t, "shared") != "1 11" {
		t.Fatalf("a new instance was not read once: alpha %s shared %s", stores.events(t, "alpha-own"), stores.events(t, "shared"))
	}
	writeInstance(acpBravo, "bravo-own", "BravoOwnText", 7)
	noIssues(acpRound(t, home, stateRoot))
	noIssues(acpRound(t, home, stateRoot))
	stores = acpOpen(t, stateRoot)
	for id, want := range map[string]string{"alpha-own": "1 6", "bravo-own": "1 7", "shared": "1 11", "pair": "1 13", "native-own": "1 5"} {
		if got := stores.events(t, id); got != want {
			t.Errorf("%s events = %s, want %s", id, got, want)
		}
	}
	// Removing an instance removes its only conversation from the index and
	// keeps its history; a copy elsewhere keeps the shared conversations.
	saved := filepath.Join(t.TempDir(), "saved")
	if err := os.Rename(filepath.Dir(alpha), saved); err != nil {
		t.Fatal(err)
	}
	noIssues(acpRound(t, home, stateRoot))
	stores = acpOpen(t, stateRoot)
	if stores.found(t, "AlphaOwnText") || !stores.found(t, "BravoOwnText") || !stores.found(t, "PairText") || stores.events(t, "alpha-own") != "1 6" {
		t.Fatalf("instance removal: alpha indexed=%v events=%s", stores.found(t, "AlphaOwnText"), stores.events(t, "alpha-own"))
	}
	if err := os.Rename(saved, filepath.Dir(alpha)); err != nil {
		t.Fatal(err)
	}
	noIssues(acpRound(t, home, stateRoot))
	stores = acpOpen(t, stateRoot)
	if !stores.found(t, "AlphaOwnText") || stores.events(t, "alpha-own") != "1 6" {
		t.Fatalf("a restored instance was counted twice or not indexed: %s", stores.events(t, "alpha-own"))
	}
}

func TestAntigravityACPFirstIntroductionKeepsNativeCheckpoints(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "native-own", "", "")
	fixture.Log(t, cli, "native-own", platform.AntigravityPrimaryLog, acpText("native-own", "NativeOwnText", 1, 5))
	acpRound(t, home, stateRoot)
	native := acpLogical(t, home, "native-own")
	before := acpOpen(t, stateRoot).checkpointRows(t, native)
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, acpText("alpha-own", "AlphaOwnText", 1, 6))
	acpRound(t, home, stateRoot)
	stores := acpOpen(t, stateRoot)
	if got := stores.checkpointRows(t, native); got != before {
		t.Errorf("the native checkpoint changed:\nbefore %s\nafter  %s", before, got)
	}
	if stores.events(t, "alpha-own") != "1 6" || !stores.found(t, "AlphaOwnText") {
		t.Errorf("the ACP conversation was not read as a first observation")
	}
}

var acpMarker = regexp.MustCompile(`Marker[A-Za-z]+Q[0-9]`)

func TestAntigravityACPMarkersStayOutOfDerivedState(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, acpText("alpha-own", "AlphaOwnText", 1, 6))
	instance := filepath.Dir(alpha)
	markers := map[string]string{
		filepath.Join(alpha, "settings.json"):                                                    `{"auth":{"token":"MarkerSettingsQ1"}}`,
		filepath.Join(alpha, "cache", "acp-auth-state.json"):                                     "MarkerCacheQ2",
		filepath.Join(alpha, "cache", "onboarding.json"):                                         "MarkerOnboardingQ3",
		filepath.Join(alpha, "log", "daemon.log"):                                                "MarkerLogQ4",
		filepath.Join(alpha, "installation_id"):                                                  "MarkerInstallationQ5",
		filepath.Join(instance, "t3-runtime-modes.json"):                                         `{"authMethod":"MarkerAuthMethodQ6"}`,
		filepath.Join(instance, "AGENTS.md"):                                                     "MarkerInstanceQ7",
		filepath.Join(fixture.ACPContainer(t, home), "notes.txt"):                                "MarkerContainerQ8",
		filepath.Join(filepath.Dir(filepath.Dir(fixture.ACPContainer(t, home))), "state.sqlite"): "MarkerUserdataQ9",
	}
	var names []string
	for path, content := range markers {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		names = append(names, acpMarker.FindString(content))
	}
	result := acpRound(t, home, stateRoot)
	if !acpOpen(t, stateRoot).found(t, "AlphaOwnText") {
		t.Fatal("the fixture conversation was not indexed")
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if bytes.Contains(encoded, []byte(name)) {
			t.Errorf("scan result contains %s", name)
		}
	}
	acpRequireNoNames(t, stateRoot, names...)
}
