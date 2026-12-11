package ingest

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// Fictional instance directory names. They appear only in directory names and
// never in synthetic content, so a search for them only finds derived data.
const (
	acpAlpha = "fixtureinstancealpha"
	acpBravo = "fixtureinstancebravo"
)

func acpLogical(t *testing.T, home, id string) string {
	t.Helper()
	return platform.AntigravityLogPath(fixture.Roots(t, home)[0], id, platform.AntigravityPrimaryLog)
}

func acpFind(t *testing.T, sources []Source, path string) (Source, bool) {
	t.Helper()
	for _, src := range sources {
		if src.Path == path {
			return src, true
		}
	}
	return Source{}, false
}

// acpChmod changes a mode for the rest of the test and restores it before the
// temporary home is removed.
func acpChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0700) })
}

type acpView struct {
	Present, Unreadable, SummaryOnly bool
	Log, Cursor, Identity, Project   string
	Brain                            bool
	Summaries                        string
	Duplicates                       int
}

func viewACP(t *testing.T, sources []Source, path string) acpView {
	t.Helper()
	home := strings.TrimSuffix(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path))))))), "/")
	src, found := acpFind(t, sources, path)
	if !found {
		return acpView{}
	}
	view := acpView{Present: true, Unreadable: src.ReadError != nil, Identity: src.Identity}
	if a := src.Native; a != nil {
		var keys []string
		for key := range a.summaries {
			keys = append(keys, strings.TrimPrefix(key, home))
		}
		slices.Sort(keys)
		view.SummaryOnly, view.Log, view.Cursor, view.Project = a.SummaryOnly(), strings.TrimPrefix(a.log, home), a.cursorKey()[:12], a.Summary.Project
		view.Brain, view.Summaries, view.Duplicates = a.Summary.BrainUpdate, strings.Join(keys, ","), len(a.duplicates)
	}
	return view
}

// acpIsolationHome holds a native maintenance conversation whose summary row
// has no workspace, an Alpha conversation whose row carries the workspace of
// the same project ID, and a Bravo conversation of its own.
func acpIsolationHome(t *testing.T) (home, alpha, bravo string) {
	t.Helper()
	home = t.TempDir()
	cli := fixture.Roots(t, home)[0]
	native := fixture.Summary(t, cli, false)
	fixture.RowAt(t, native, "native-maint", "", "", "shared-project")
	fixture.MarkBrainUpdate(t, native, "native-maint")
	fixture.Log(t, cli, "native-maint", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	alpha = fixture.ACPRoot(t, home, acpAlpha)
	alphaDB := fixture.Summary(t, alpha, true)
	fixture.RowAt(t, alphaDB, "alpha-own", "", "/synthetic/acp-project", "shared-project")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 6, ""))
	bravo = fixture.ACPRoot(t, home, acpBravo)
	bravoDB := fixture.Summary(t, bravo, false)
	fixture.RowAt(t, bravoDB, "bravo-own", platform.AntigravityACPRootName, "/synthetic/bravo-project", "bravo-project")
	fixture.MarkBrainUpdate(t, bravoDB, "bravo-own")
	fixture.Log(t, bravo, "bravo-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 7, ""))
	return home, alpha, bravo
}

func TestAntigravityACPFailureIsolation(t *testing.T) {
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
			home, alpha, _ := acpIsolationHome(t)
			ids := []string{"native-maint", "bravo-own"}
			before := map[string]acpView{}
			sources := nativeSources(t, home)
			for _, id := range ids {
				before[id] = viewACP(t, sources, acpLogical(t, home, id))
			}
			if v := before["native-maint"]; !v.Present || v.Unreadable || !v.Brain || v.Project != "" {
				t.Fatalf("native maintenance baseline must keep BRAIN_UPDATE and borrow no ACP project: %+v", v)
			}
			if v := before["bravo-own"]; !v.Present || !v.Brain || v.Project != "/synthetic/bravo-project" {
				t.Fatalf("Bravo baseline: %+v", v)
			}
			fail(t, alpha)
			sources = nativeSources(t, home)
			for _, id := range ids {
				if after := viewACP(t, sources, acpLogical(t, home, id)); after != before[id] {
					t.Errorf("%s changed when Alpha failed:\nbefore %+v\nafter  %+v", id, before[id], after)
				}
			}
			alphaView := viewACP(t, sources, acpLogical(t, home, "alpha-own"))
			if name != "brain unreadable" && name != "log unreadable" && alphaView.Present {
				t.Errorf("Alpha's own conversation was discovered through its failed root: %+v", alphaView)
			}
		})
	}
}

func TestAntigravityACPSummaryChangeBetweenObservations(t *testing.T) {
	home, alpha, _ := acpIsolationHome(t)
	sources := nativeSources(t, home)
	db, err := sql.Open("sqlite", filepath.Join(alpha, platform.AntigravitySummaryDB))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fixture.Row(t, db, "alpha-later", "", "")
	consume := func(AntigravityRecord) {}
	for _, id := range []string{"native-maint", "bravo-own"} {
		src, _ := acpFind(t, sources, acpLogical(t, home, id))
		capture, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, consume)
		if err != nil || capture.Validate() != nil {
			t.Errorf("%s was marked partial by a change of Alpha's summary: %v", id, err)
		}
	}
	src, _ := acpFind(t, sources, acpLogical(t, home, "alpha-own"))
	if _, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, consume); !errors.Is(err, ErrSourceChanged) {
		t.Errorf("Alpha's own conversation ignored the change of its summary: %v", err)
	}
}

func TestAntigravityACPReplicaInFailedRoot(t *testing.T) {
	for _, name := range []string{platform.AntigravityPrimaryLog, platform.AntigravityFullLog} {
		t.Run(name, func(t *testing.T) {
			home, alpha, _ := acpIsolationHome(t)
			cli := fixture.Roots(t, home)[0]
			db, err := sql.Open("sqlite", filepath.Join(cli, platform.AntigravitySummaryDB))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			fixture.RowAt(t, db, "replicated", "", "", "")
			fixture.MarkBrainUpdate(t, db, "replicated")
			log := fixture.Log(t, cli, "replicated", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
			fixture.Log(t, alpha, "replicated", name, fixture.Planner(1, 5, ""))
			acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
			sources := nativeSources(t, home)
			src, found := acpFind(t, sources, acpLogical(t, home, "replicated"))
			if !found || src.ReadError != nil || src.Native == nil || src.Native.log != log {
				t.Fatalf("the healthy native primary must remain selected: found=%v err=%v", found, src.ReadError)
			}
			if src.Native.Summary.BrainUpdate {
				t.Error("a readable replica under a failed root must clear BRAIN_UPDATE")
			}
			if v := viewACP(t, sources, acpLogical(t, home, "native-maint")); !v.Brain {
				t.Errorf("a conversation without a replica in the failed root lost BRAIN_UPDATE: %+v", v)
			}
		})
	}
	t.Run("probe error", func(t *testing.T) {
		home, alpha, _ := acpIsolationHome(t)
		fixture.Log(t, alpha, "alpha-own", platform.AntigravityFullLog, fixture.Planner(1, 6, ""))
		before := viewACP(t, nativeSources(t, home), acpLogical(t, home, "native-maint"))
		acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
		acpChmod(t, filepath.Join(alpha, "brain"), 0)
		after := viewACP(t, nativeSources(t, home), acpLogical(t, home, "native-maint"))
		if !before.Brain || after != before {
			t.Errorf("a failed probe was taken as a replica:\nbefore %+v\nafter  %+v", before, after)
		}
	})
}

type acpRemovalCase struct {
	name  string
	apply func(t *testing.T, home, alpha string)
}

func acpPad(t *testing.T, container string, count int, root bool) {
	t.Helper()
	for i := range count {
		name := filepath.Join(container, fmt.Sprintf("aaa-pad-%03d", i))
		if root {
			if err := os.MkdirAll(filepath.Join(name, platform.AntigravityACPRootName), 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func acpRemovalCases() []acpRemovalCase {
	return []acpRemovalCase{
		{"container permission", func(t *testing.T, home, alpha string) { acpChmod(t, fixture.ACPContainer(t, home), 0) }},
		{"container symlink", func(t *testing.T, home, alpha string) {
			container := fixture.ACPContainer(t, home)
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(container, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, container); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor not a directory", func(t *testing.T, home, alpha string) {
			providers := filepath.Dir(fixture.ACPContainer(t, home))
			if err := os.Rename(providers, filepath.Join(t.TempDir(), "providers")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(providers, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"instance unreadable", func(t *testing.T, home, alpha string) { acpChmod(t, filepath.Dir(alpha), 0) }},
		{"data root unreadable", func(t *testing.T, home, alpha string) { acpChmod(t, alpha, 0) }},
		{"entry limit", func(t *testing.T, home, alpha string) {
			acpPad(t, fixture.ACPContainer(t, home), platform.AntigravityACPMaxEntries, false)
		}},
		{"root limit", func(t *testing.T, home, alpha string) {
			acpPad(t, fixture.ACPContainer(t, home), platform.AntigravityACPMaxRoots, true)
		}},
	}
}

func acpObserved(sources []Source) map[string]bool {
	observed := make(map[string]bool, len(sources))
	for _, src := range sources {
		observed[src.Path] = src.ReadError != nil
	}
	return observed
}

func TestAntigravityACPIncompleteEnumerationNeverRemoves(t *testing.T) {
	for _, c := range acpRemovalCases() {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			alpha := fixture.ACPRoot(t, home, acpAlpha)
			fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-only", "", "")
			fixture.Log(t, alpha, "alpha-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
			logical := acpLogical(t, home, "alpha-only")
			if _, found := acpFind(t, nativeSources(t, home), logical); !found {
				t.Fatal("fixture conversation was not discovered")
			}
			c.apply(t, home, alpha)
			sources := nativeSources(t, home)
			planned, removals := PlanHidden(home, sources, []string{logical})
			if len(removals) != 0 {
				t.Errorf("PlanHidden removed %v", removals)
			}
			if held, found := acpFind(t, planned, logical); !found || held.ReadError == nil {
				t.Errorf("the conversation was not held: %+v", held)
			}
			if AntigravityGone(home, logical, acpObserved(sources)) {
				t.Error("AntigravityGone accepted removal")
			}
			if proof := CaptureAntigravityDeletion(home); proof != nil {
				t.Error("CaptureAntigravityDeletion produced a proof")
			}
		})
	}
}

func TestAntigravityACPSummaryOnlyConversationKeptWhileItsSummaryFails(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-summary-only", "", "")
	logical := acpLogical(t, home, "alpha-summary-only")
	if src, found := acpFind(t, nativeSources(t, home), logical); !found || !src.Native.SummaryOnly() {
		t.Fatalf("fixture conversation was not discovered from its summary: %+v", src)
	}
	acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
	sources := nativeSources(t, home)
	if enum := mustPaths(t, home).EnumerateRoots(); len(enum.Issues) != 0 || enum.Truncated {
		t.Fatalf("the enumeration itself must be complete: %+v", enum)
	}
	if _, removals := PlanHidden(home, sources, []string{logical}); len(removals) != 0 {
		t.Errorf("PlanHidden removed %v", removals)
	}
	if AntigravityGone(home, logical, acpObserved(sources)) {
		t.Error("AntigravityGone accepted removal")
	}
}

func mustPaths(t *testing.T, home string) platform.AntigravityPaths {
	t.Helper()
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestAntigravityACPRemovalRechecksEnumerationAtDecision(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-only", "", "")
	fixture.Log(t, alpha, "alpha-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	logical := acpLogical(t, home, "alpha-only")
	instance := filepath.Dir(alpha)
	away := filepath.Join(t.TempDir(), "away")
	if err := os.Rename(instance, away); err != nil {
		t.Fatal(err)
	}
	sources := nativeSources(t, home)
	for _, src := range sources {
		if src.ReadError != nil {
			t.Fatalf("discovery without the instance reported %s", src.Path)
		}
	}
	if err := os.Rename(away, instance); err != nil {
		t.Fatal(err)
	}
	acpChmod(t, instance, 0)
	planned, removals := PlanHidden(home, sources, []string{logical})
	if len(removals) != 0 {
		t.Fatalf("PlanHidden removed %v", removals)
	}
	held, found := acpFind(t, planned, logical)
	if !found || held.Identity != "unreadable" || held.ReadError == nil {
		t.Fatalf("held record = %+v, want identity unreadable", held)
	}
	if AntigravityGone(home, logical, acpObserved(sources)) {
		t.Error("AntigravityGone accepted removal")
	}
	failures := NewFailureCache(nil)
	err := SourceFailure(held, held.ReadError)
	failures.Remember(held, err, home, false)
	if !NeedsRetry(err) {
		t.Error("a hold without a root record in this round must retry")
	}
}

func TestAntigravityACPCommitRejectsReturnedInstance(t *testing.T) {
	for _, change := range []string{"new instance", "restored instance"} {
		t.Run(change, func(t *testing.T) {
			home := t.TempDir()
			alpha := fixture.ACPRoot(t, home, acpAlpha)
			fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-only", "", "")
			fixture.Log(t, alpha, "alpha-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
			logical := acpLogical(t, home, "alpha-only")
			away := filepath.Join(t.TempDir(), "away")
			if err := os.Rename(filepath.Dir(alpha), away); err != nil {
				t.Fatal(err)
			}
			proof := CaptureAntigravityDeletion(home)
			if proof == nil || !proof.Gone(logical) {
				t.Fatal("a complete enumeration without the conversation must prove its absence")
			}
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec("CREATE TABLE checkpoint(cursor INTEGER); INSERT INTO checkpoint VALUES(7)"); err != nil {
				t.Fatal(err)
			}
			gone, err := proof.Commit(t.Context(), db, logical, func(tx *sql.Tx) error {
				if _, err := tx.Exec("DELETE FROM checkpoint"); err != nil {
					return err
				}
				if change == "new instance" {
					fixture.ACPRoot(t, home, acpBravo)
					return nil
				}
				return os.Rename(away, filepath.Dir(alpha))
			})
			if err != nil || gone {
				t.Fatalf("commit accepted a changed enumeration: gone=%v err=%v", gone, err)
			}
			var cursor int
			if err := db.QueryRow("SELECT coalesce(max(cursor),-1) FROM checkpoint").Scan(&cursor); err != nil || cursor != 7 {
				t.Fatalf("checkpoint = %d, want 7: %v", cursor, err)
			}
		})
	}
}

// acpRewriteHome indexes a native conversation from its CLI log and then
// removes the log from every root while its summary row remains.
func acpRewriteHome(t *testing.T) (home, alpha string, verified Source) {
	t.Helper()
	home = t.TempDir()
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "rewritten", "", "")
	log := fixture.Log(t, cli, "rewritten", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	alpha = fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-own", "", "")
	fixture.Log(t, alpha, "alpha-own", platform.AntigravityPrimaryLog, fixture.Planner(1, 6, ""))
	verified, _ = acpFind(t, nativeSources(t, home), acpLogical(t, home, "rewritten"))
	if verified.Native == nil || verified.Native.SummaryOnly() {
		t.Fatalf("fixture conversation was not read from its log: %+v", verified)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	return home, alpha, verified
}

func TestAntigravityACPSummaryRewriteWaitsForRootProblems(t *testing.T) {
	states := []struct {
		name   string
		apply  func(t *testing.T, home, alpha string)
		stable bool
	}{
		{"summary unreadable", func(t *testing.T, home, alpha string) {
			acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
		}, false},
		{"instance unreadable", func(t *testing.T, home, alpha string) { acpChmod(t, filepath.Dir(alpha), 0) }, true},
		{"root limit", func(t *testing.T, home, alpha string) {
			acpPad(t, fixture.ACPContainer(t, home), platform.AntigravityACPMaxRoots, true)
		}, true},
	}
	consume := func(AntigravityRecord) { t.Fatal("decoded a deleted log") }
	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			home, alpha, verified := acpRewriteHome(t)
			checkpoint := AntigravityCheckpoint{Identity: verified.Identity}
			state.apply(t, home, alpha)
			if state.name == "summary unreadable" {
				if enum := mustPaths(t, home).EnumerateRoots(); len(enum.Issues) != 0 || enum.Truncated {
					t.Fatalf("the enumeration must be complete: %+v", enum)
				}
				if !antigravityLogsGone(mustPaths(t, home), "rewritten") {
					t.Fatal("logs must be absent from every enumerated root")
				}
			}
			failures := NewFailureCache(nil)
			sources := nativeSources(t, home)
			src, found := acpFind(t, sources, verified.Path)
			if !found || src.Native == nil || !src.Native.SummaryOnly() {
				t.Fatalf("the summary row must still be discovered: %+v", src)
			}
			_, err := ReadAntigravity(t.Context(), src, checkpoint, consume)
			if !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("a log-backed conversation was rewritten while a root failed: %v", err)
			}
			err = SourceFailure(src, err)
			failures.Remember(src, err, home, false)
			for _, root := range sources {
				if root.ReadError != nil && root.Path != src.Path {
					rootErr := SourceFailure(root, root.ReadError)
					failures.Remember(root, rootErr, home, false)
					err = errors.Join(err, rootErr)
				}
			}
			if got := SourceFailures(err)[0].Issue(home).Reason; got != "source_changed" {
				t.Errorf("deferred rewrite reason = %q", got)
			}
			if state.stable && NeedsRetry(err) {
				t.Errorf("a stable root problem must not retry the round: %v", err)
			}
			if failures.Known(src) != nil {
				t.Error("a deferred rewrite was short-circuited by the failure cache")
			}
			if !failures.NeedsRetry() {
				t.Error("a deferred rewrite must stay marked for retry in the cache")
			}
			for _, path := range []string{filepath.Join(alpha, platform.AntigravitySummaryDB), filepath.Dir(alpha), alpha} {
				_ = os.Chmod(path, 0700)
			}
			if state.name == "root limit" {
				entries, _ := os.ReadDir(fixture.ACPContainer(t, home))
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), "aaa-pad-") {
						_ = os.RemoveAll(filepath.Join(fixture.ACPContainer(t, home), entry.Name()))
					}
				}
			}
			retry, _ := acpFind(t, nativeSources(t, home), verified.Path)
			if failures.Known(retry) != nil {
				t.Fatal("the failure cache short-circuited the retry after the problem cleared")
			}
			if capture, err := ReadAntigravity(t.Context(), retry, checkpoint, consume); err != nil || capture.Cursor != 0 {
				t.Errorf("the rewrite did not happen after the problem cleared: %+v %v", capture, err)
			}
		})
	}
}

func TestAntigravityACPSourceClient(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.ACPRoot(t, home, acpBravo)
	if err := os.Symlink(t.TempDir(), filepath.Join(fixture.ACPContainer(t, home), "fixtureinstancelink")); err != nil {
		t.Fatal(err)
	}
	paths := mustPaths(t, home)
	enum := paths.EnumerateRoots()
	var keys []string
	for _, root := range enum.Roots {
		if root.ACP {
			keys = append(keys, root.RecordKey)
		}
	}
	for _, issue := range enum.Issues {
		keys = append(keys, issue.RecordKey)
	}
	if len(keys) != 3 {
		t.Fatalf("expected two root keys and one issue key: %+v", enum)
	}
	keys = append(keys, paths.ACPContainerKey(), paths.ACPContainer(), alpha,
		platform.AntigravityLogPath(alpha, "alpha-own", platform.AntigravityPrimaryLog))
	for _, path := range keys {
		if !AntigravitySourceClient(home, path) || SourceClient(home, path) != Antigravity {
			t.Errorf("%s was not attributed to Antigravity", strings.TrimPrefix(path, home))
		}
	}
	for _, path := range []string{filepath.Dir(paths.ACPContainer()), filepath.Join(filepath.Dir(paths.ACPContainer()), "codex")} {
		if AntigravitySourceClient(home, path) {
			t.Errorf("%s was attributed to Antigravity", strings.TrimPrefix(path, home))
		}
	}
}

func TestAntigravityACPRootOrder(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "shared", "", "")
	fixture.Log(t, cli, "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	bravo := fixture.ACPRoot(t, home, acpBravo)
	for _, root := range []string{bravo, alpha} {
		db := fixture.Summary(t, root, false)
		fixture.Row(t, db, "shared", "", "")
		fixture.Row(t, db, "pair", "", "")
		fixture.Log(t, root, "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		fixture.Log(t, root, "pair", platform.AntigravityPrimaryLog, fixture.Planner(1, 6, ""))
	}
	sources := nativeSources(t, home)
	for id, want := range map[string]struct {
		log        string
		duplicates []string
	}{
		"shared": {cli, []string{alpha, bravo}},
		"pair":   {alpha, []string{bravo}},
	} {
		src, _ := acpFind(t, sources, acpLogical(t, home, id))
		if src.Native == nil || src.Native.log != platform.AntigravityLogPath(want.log, id, platform.AntigravityPrimaryLog) {
			t.Errorf("%s selected the wrong root: %+v", id, src)
			continue
		}
		var got []string
		for _, duplicate := range src.Native.duplicates {
			got = append(got, filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(duplicate.Path))))))
		}
		if !slices.Equal(got, want.duplicates) {
			t.Errorf("%s duplicates are not in root order", id)
		}
	}
}

func TestAntigravityACPAppDataDirStaysInItsFamily(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	bravo := fixture.ACPRoot(t, home, acpBravo)
	fixture.Summary(t, bravo, false)
	alphaDB := fixture.Summary(t, alpha, false)
	fixture.Row(t, alphaDB, "acp-row", "", "")
	fixture.Log(t, alpha, "acp-row", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	nativeDB := fixture.Summary(t, roots[1], false)
	fixture.Row(t, nativeDB, "native-row", "", "")
	fixture.Log(t, roots[1], "native-row", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	alphaRecord := func(sources []Source) bool {
		for _, src := range sources {
			if src.ReadError != nil && strings.HasPrefix(src.Path, fixture.ACPContainer(t, home)+"/.agentdeck-acp-") {
				return true
			}
		}
		return false
	}
	nativeRecord := func(sources []Source) bool {
		_, found := acpFind(t, sources, roots[1])
		return found
	}
	for _, c := range []struct {
		db, id, value string
		readable      bool
	}{
		{"acp", "acp-row", "", true},
		{"acp", "acp-row", platform.AntigravityACPRootName, true},
		{"acp", "acp-row", alpha, true},
		{"acp", "acp-row", bravo, false},
		{"acp", "acp-row", "antigravity-cli", false},
		{"acp", "acp-row", roots[0], false},
		{"acp", "acp-row", "/synthetic/elsewhere", false},
		{"native", "native-row", "", true},
		{"native", "native-row", roots[0], true},
		{"native", "native-row", "antigravity-ide", true},
		{"native", "native-row", alpha, false},
		{"native", "native-row", platform.AntigravityACPRootName, false},
	} {
		db := alphaDB
		if c.db == "native" {
			db = nativeDB
		}
		if _, err := db.Exec("UPDATE conversation_summaries SET app_data_dir=? WHERE conversation_id=?", c.value, c.id); err != nil {
			t.Fatal(err)
		}
		sources := nativeSources(t, home)
		unreadable := alphaRecord(sources)
		if c.db == "native" {
			unreadable = nativeRecord(sources)
		}
		if unreadable == c.readable {
			t.Errorf("%s row app_data_dir %q: unreadable=%v", c.db, strings.TrimPrefix(c.value, home), unreadable)
		}
		if _, err := db.Exec("UPDATE conversation_summaries SET app_data_dir='' WHERE conversation_id=?", c.id); err != nil {
			t.Fatal(err)
		}
	}
	src, _ := acpFind(t, nativeSources(t, home), acpLogical(t, home, "acp-row"))
	if src.Native == nil || !strings.HasPrefix(src.Native.log, alpha+"/") {
		t.Errorf("an ACP row without app_data_dir does not read its own root: %+v", src)
	}
}

func TestAntigravityACPBoundedRetry(t *testing.T) {
	remember := func(t *testing.T, cache *FailureCache, home string, src Source) error {
		t.Helper()
		err := SourceFailure(src, src.ReadError)
		cache.Remember(src, err, home, false)
		return err
	}
	rootRecord := func(t *testing.T, sources []Source, home string) Source {
		t.Helper()
		for _, src := range sources {
			if src.ReadError != nil && strings.HasPrefix(src.Path, fixture.ACPContainer(t, home)+"/") {
				return src
			}
		}
		t.Fatal("no ACP root record")
		return Source{}
	}
	t.Run("stable root problem and held conversations", func(t *testing.T) {
		home := t.TempDir()
		cli := fixture.Roots(t, home)[0]
		alpha := fixture.ACPRoot(t, home, acpAlpha)
		alphaDB := fixture.Summary(t, alpha, false)
		fixture.Row(t, alphaDB, "held-gone", "", "")
		fixture.Log(t, alpha, "held-gone", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		// A log without any summary row is held under the existing identity.
		fixture.Log(t, cli, "held-log", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		acpChmod(t, filepath.Dir(alpha), 0)
		known := []string{acpLogical(t, home, "held-gone"), acpLogical(t, home, "held-log")}
		cache := NewFailureCache(nil)
		round := func() (Source, Source, Source, error) {
			sources, removals := PlanHidden(home, nativeSources(t, home), known)
			if len(removals) != 0 {
				t.Fatalf("removed %v", removals)
			}
			root := rootRecord(t, sources, home)
			gone, _ := acpFind(t, sources, known[0])
			log, _ := acpFind(t, sources, known[1])
			return root, gone, log, nil
		}
		root, gone, log, _ := round()
		if root.Identity != "unreadable:permission" || gone.Identity != antigravityHeldIdentity || log.Identity != "unreadable" {
			t.Errorf("identities: root %q, held %q, log-backed %q", root.Identity, gone.Identity, log.Identity)
		}
		if reason := SourceIssues(SourceFailure(gone, gone.ReadError), home)[0].Reason; reason != "source_unreadable" {
			t.Errorf("held reason = %q", reason)
		}
		for _, src := range []Source{root, gone} {
			if err := remember(t, cache, home, src); NeedsRetry(err) {
				t.Errorf("%s must not retry while the stable problem lasts", src.Identity)
			}
		}
		if err := remember(t, cache, home, log); !NeedsRetry(err) {
			t.Error("a held conversation whose log remains must retry")
		}
		root, gone, _, _ = round()
		for _, src := range []Source{root, gone} {
			if err := cache.Known(src); err == nil || NeedsRetry(err) {
				t.Errorf("%s was not short-circuited by its remembered failure: %v", src.Identity, err)
			}
		}
		// The problem clears while the conversation's log exists and its summary
		// row is not yet written: it must return to the existing retry.
		if err := os.Chmod(filepath.Dir(alpha), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := alphaDB.Exec("DELETE FROM conversation_summaries"); err != nil {
			t.Fatal(err)
		}
		sources, removals := PlanHidden(home, nativeSources(t, home), known[:1])
		switched, _ := acpFind(t, sources, known[0])
		if len(removals) != 0 || switched.Identity != "unreadable" || cache.Known(switched) != nil {
			t.Fatalf("switched hold = %+v, removals %v, known %v", switched, removals, cache.Known(switched))
		}
		if err := remember(t, cache, home, switched); !NeedsRetry(err) {
			t.Error("the switched hold must retry")
		}
	})
	t.Run("category change", func(t *testing.T) {
		home := t.TempDir()
		container := fixture.ACPContainer(t, home)
		fixture.ACPRoot(t, home, acpAlpha)
		for i := range platform.AntigravityACPMaxEntries {
			if err := os.WriteFile(filepath.Join(container, fmt.Sprintf("zz-pad-%03d", i)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		cache := NewFailureCache(nil)
		first := rootRecord(t, nativeSources(t, home), home)
		if err := remember(t, cache, home, first); NeedsRetry(err) || first.Identity != "unreadable:entry_limit" {
			t.Fatalf("entry limit record %q retry=%v", first.Identity, NeedsRetry(err))
		}
		for i := range platform.AntigravityACPMaxEntries {
			_ = os.Remove(filepath.Join(container, fmt.Sprintf("zz-pad-%03d", i)))
		}
		acpPad(t, container, platform.AntigravityACPMaxRoots, true)
		second := rootRecord(t, nativeSources(t, home), home)
		if second.Path != first.Path || second.Identity != "unreadable:root_limit" || cache.Known(second) != nil {
			t.Fatalf("a new category reused the remembered failure: %q -> %q", first.Identity, second.Identity)
		}
	})
	t.Run("unstable problem", func(t *testing.T) {
		home := t.TempDir()
		alpha := fixture.ACPRoot(t, home, acpAlpha)
		fixture.Summary(t, alpha, false)
		acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
		record := rootRecord(t, nativeSources(t, home), home)
		if err := remember(t, NewFailureCache(nil), home, record); !NeedsRetry(err) {
			t.Error("an unreadable ACP summary must retry")
		}
	})
}

func TestAntigravityACPSummaryShapes(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	db := fixture.Summary(t, alpha, false)
	fixture.RowAt(t, db, "zero-time", platform.AntigravityACPRootName, "/synthetic/acp-project", "")
	if _, err := db.Exec("UPDATE conversation_summaries SET last_modified_time='0001-01-01T00:00:00Z', last_user_input_time='0001-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, alpha, "zero-time", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	fixture.Row(t, db, "summary-only", "", "")
	fixture.Row(t, db, "maintenance", "", "")
	fixture.MarkBrainUpdate(t, db, "maintenance")
	fixture.Log(t, alpha, "maintenance", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	sources := nativeSources(t, home)
	if v := viewACP(t, sources, acpLogical(t, home, "zero-time")); !v.Present || v.Unreadable || v.Project != "/synthetic/acp-project" || v.SummaryOnly {
		t.Errorf("zero-time row: %+v", v)
	}
	if v := viewACP(t, sources, acpLogical(t, home, "summary-only")); !v.Present || !v.SummaryOnly {
		t.Errorf("summary-only row: %+v", v)
	}
	if v := viewACP(t, sources, acpLogical(t, home, "maintenance")); !v.Brain {
		t.Errorf("BRAIN_UPDATE was not projected for an ACP row: %+v", v)
	}
	for _, src := range sources {
		if strings.Contains(src.Path, acpAlpha) || strings.Contains(src.Identity, acpAlpha) {
			t.Errorf("a source carries the instance name: %s", src.Identity)
		}
	}
}

func TestAntigravityACPDeletedInstanceIsRemoved(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-only", "", "")
	fixture.Log(t, alpha, "alpha-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	logical := acpLogical(t, home, "alpha-only")
	if err := os.RemoveAll(filepath.Dir(alpha)); err != nil {
		t.Fatal(err)
	}
	sources := nativeSources(t, home)
	if _, removals := PlanHidden(home, sources, []string{logical}); !slices.Equal(removals, []string{logical}) {
		t.Errorf("removals = %v", removals)
	}
	if !AntigravityGone(home, logical, acpObserved(sources)) {
		t.Error("AntigravityGone refused a complete enumeration")
	}
	if proof := CaptureAntigravityDeletion(home); proof == nil || !proof.Gone(logical) {
		t.Error("no deletion proof for a deleted instance")
	}
}

func TestAntigravityACPBrainPermissionErrorKeepsConversation(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	alphaDB := fixture.Summary(t, alpha, false)
	fixture.Row(t, alphaDB, "alpha-brain-denied", "", "")
	fixture.Log(t, alpha, "alpha-brain-denied", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	logical := acpLogical(t, home, "alpha-brain-denied")
	if _, found := acpFind(t, nativeSources(t, home), logical); !found {
		t.Fatal("fixture conversation was not discovered")
	}
	if _, err := alphaDB.Exec("DELETE FROM conversation_summaries WHERE conversation_id='alpha-brain-denied'"); err != nil {
		t.Fatal(err)
	}
	acpChmod(t, filepath.Join(alpha, "brain"), 0)
	if enum := mustPaths(t, home).EnumerateRoots(); len(enum.Issues) != 0 || enum.Truncated {
		t.Fatalf("the enumeration itself must be complete: %+v", enum)
	}
	sources := nativeSources(t, home)
	for _, src := range sources {
		if src.ReadError != nil {
			t.Fatalf("unexpected root-level error in discovery: %s %v", src.Path, src.ReadError)
		}
	}
	planned, removals := PlanHidden(home, sources, []string{logical})
	if len(removals) != 0 {
		t.Errorf("PlanHidden removed %v despite unreadable ACP brain/", removals)
	}
	if held, found := acpFind(t, planned, logical); !found || held.Identity != "unreadable" || held.ReadError == nil {
		t.Errorf("held record = %+v, want identity unreadable with read error", held)
	}
	if AntigravityGone(home, logical, acpObserved(sources)) {
		t.Error("AntigravityGone accepted removal despite unreadable ACP brain/")
	}
	proof := CaptureAntigravityDeletion(home)
	if proof == nil {
		t.Fatal("CaptureAntigravityDeletion returned nil for a complete enumeration and readable summaries")
	}
	if proof.Gone(logical) {
		t.Error("proof.Gone accepted removal despite unreadable ACP brain/")
	}
}

func TestAntigravityACPDeletionProofChecksACPLogs(t *testing.T) {
	t.Run("log present without summary", func(t *testing.T) {
		home := t.TempDir()
		alpha := fixture.ACPRoot(t, home, acpAlpha)
		fixture.Summary(t, alpha, false)
		fixture.Log(t, alpha, "acp-primary-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		fixture.Log(t, alpha, "acp-full-only", platform.AntigravityFullLog, fixture.Planner(1, 5, ""))
		proof := CaptureAntigravityDeletion(home)
		if proof == nil {
			t.Fatal("CaptureAntigravityDeletion returned nil for a healthy ACP root")
		}
		for _, id := range []string{"acp-primary-only", "acp-full-only"} {
			if proof.Gone(acpLogical(t, home, id)) {
				t.Errorf("proof.Gone ignored an unlisted log in a healthy ACP root for %s", id)
			}
		}
	})
	t.Run("log reappears before commit", func(t *testing.T) {
		home := t.TempDir()
		alpha := fixture.ACPRoot(t, home, acpAlpha)
		fixture.Summary(t, alpha, false)
		logical := acpLogical(t, home, "acp-reappeared")
		beforeDigest := mustPaths(t, home).EnumerateRoots().Digest
		proof := CaptureAntigravityDeletion(home)
		if proof == nil || !proof.Gone(logical) {
			t.Fatal("expected a valid proof before the ACP log appeared")
		}
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("CREATE TABLE checkpoint(cursor INTEGER); INSERT INTO checkpoint VALUES(7)"); err != nil {
			t.Fatal(err)
		}
		gone, err := proof.Commit(t.Context(), db, logical, func(tx *sql.Tx) error {
			if _, err := tx.Exec("DELETE FROM checkpoint"); err != nil {
				return err
			}
			fixture.Log(t, alpha, "acp-reappeared", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
			return nil
		})
		if err != nil || gone {
			t.Fatalf("commit accepted removal after an ACP log reappeared: gone=%v err=%v", gone, err)
		}
		if afterDigest := mustPaths(t, home).EnumerateRoots().Digest; afterDigest != beforeDigest {
			t.Fatalf("enumeration digest changed unexpectedly; test must exercise ACP log check")
		}
		var cursor int
		if err := db.QueryRow("SELECT coalesce(max(cursor),-1) FROM checkpoint").Scan(&cursor); err != nil || cursor != 7 {
			t.Fatalf("checkpoint = %d, want 7: %v", cursor, err)
		}
	})
}

func TestAntigravityACPRootRecordsMergeAndChanged(t *testing.T) {
	t.Run("merge categories and unstable precedence", func(t *testing.T) {
		home := t.TempDir()
		paths := mustPaths(t, home)
		key := paths.ACPContainerKey()
		enum := platform.AntigravityRootEnumeration{
			Issues: []platform.AntigravityRootIssue{
				{RecordKey: key, Err: platform.ErrAntigravityACPRootLimit, Stable: true, Category: platform.AntigravityIssueRootLimit},
				{RecordKey: key, Err: platform.ErrAntigravityEnumerationChanged, Stable: false, Category: platform.AntigravityIssueChanged},
				{RecordKey: key, Err: platform.ErrAntigravityACPRootLimit, Stable: true, Category: platform.AntigravityIssueRootLimit},
			},
		}
		records := antigravityRootRecords(enum)
		if len(records) != 1 {
			t.Fatalf("records = %d, want 1", len(records))
		}
		rec := records[0]
		if rec.Path != key || rec.Identity != "unreadable:changed,root_limit" {
			t.Fatalf("merged record = %+v, want path %q identity unreadable:changed,root_limit", rec, key)
		}
		cache := NewFailureCache(nil)
		err := SourceFailure(rec, rec.ReadError)
		cache.Remember(rec, err, home, false)
		if !NeedsRetry(err) {
			t.Error("merged record containing an unstable issue must retry")
		}
		if cache.Known(rec) != nil {
			t.Error("unstable merged record must not be short-circuited by failure cache")
		}
		if got := SourceFailures(err)[0].Issue(home).Reason; got != "source_changed" {
			t.Errorf("merged unstable reason = %q, want source_changed", got)
		}

		stableEnum := platform.AntigravityRootEnumeration{
			Issues: []platform.AntigravityRootIssue{
				{RecordKey: key, Err: platform.ErrAntigravityUnreadable, Stable: true, Category: platform.AntigravityIssueSymlink},
				{RecordKey: key, Err: platform.ErrAntigravityUnreadable, Stable: true, Category: platform.AntigravityIssueNotDirectory},
			},
		}
		stableRecords := antigravityRootRecords(stableEnum)
		if len(stableRecords) != 1 || stableRecords[0].Identity != "unreadable:not_directory,symlink" {
			t.Fatalf("stable merged records = %+v", stableRecords)
		}
		stableErr := SourceFailure(stableRecords[0], stableRecords[0].ReadError)
		cache.Remember(stableRecords[0], stableErr, home, false)
		if NeedsRetry(stableErr) {
			t.Error("merged record with only stable issues must not retry")
		}
	})
	t.Run("changed issue blocks PlanHidden and retries", func(t *testing.T) {
		home := t.TempDir()
		alpha := fixture.ACPRoot(t, home, acpAlpha)
		fixture.Row(t, fixture.Summary(t, alpha, false), "alpha-disappeared", "", "")
		fixture.Log(t, alpha, "alpha-disappeared", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		logical := acpLogical(t, home, "alpha-disappeared")
		if err := os.RemoveAll(filepath.Dir(alpha)); err != nil {
			t.Fatal(err)
		}
		paths := mustPaths(t, home)
		sources := antigravityRootRecords(platform.AntigravityRootEnumeration{
			Issues: []platform.AntigravityRootIssue{
				{RecordKey: paths.ACPContainerKey(), Err: platform.ErrAntigravityEnumerationChanged, Stable: false, Category: platform.AntigravityIssueChanged},
			},
		})
		planned, removals := PlanHidden(home, sources, []string{logical})
		if len(removals) != 0 {
			t.Fatalf("PlanHidden removed %v under a changed enumeration issue", removals)
		}
		held, found := acpFind(t, planned, logical)
		if !found || held.Identity != antigravityHeldIdentity || held.ReadError == nil {
			t.Fatalf("held record = %+v, want %q with read error", held, antigravityHeldIdentity)
		}
		if AntigravityGone(home, logical, acpObserved(sources)) {
			t.Error("AntigravityGone accepted removal under a changed enumeration issue")
		}
		cache := NewFailureCache(nil)
		var joined error
		for _, src := range planned {
			if src.ReadError != nil {
				err := SourceFailure(src, src.ReadError)
				cache.Remember(src, err, home, false)
				joined = errors.Join(joined, err)
			}
		}
		if !NeedsRetry(joined) {
			t.Error("round with a changed enumeration issue must retry")
		}
		rootRec, _ := acpFind(t, planned, paths.ACPContainerKey())
		if got := SourceFailures(SourceFailure(rootRec, rootRec.ReadError))[0].Issue(home).Reason; got != "source_changed" {
			t.Errorf("changed issue reason = %q, want source_changed", got)
		}
	})
}

func TestAntigravityACPHeldRequiresAbsentACPLogs(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Summary(t, alpha, false)
	fixture.Log(t, alpha, "alpha-log-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	bravo := fixture.ACPRoot(t, home, acpBravo)
	acpChmod(t, filepath.Dir(bravo), 0)
	sources := nativeSources(t, home)
	hasRootRecord := false
	for _, src := range sources {
		if src.ReadError != nil && strings.HasPrefix(src.Path, fixture.ACPContainer(t, home)+"/") {
			hasRootRecord = true
			break
		}
	}
	if !hasRootRecord {
		t.Fatal("expected a stable root-level record from Bravo")
	}
	logical := acpLogical(t, home, "alpha-log-only")
	planned, removals := PlanHidden(home, sources, []string{logical})
	if len(removals) != 0 {
		t.Fatalf("PlanHidden removed %v while its ACP log still existed", removals)
	}
	held, found := acpFind(t, planned, logical)
	if !found || held.Identity != "unreadable" || held.ReadError == nil {
		t.Fatalf("held record = %+v, want identity unreadable (not %q)", held, antigravityHeldIdentity)
	}
	cache := NewFailureCache(nil)
	err := SourceFailure(held, held.ReadError)
	cache.Remember(held, err, home, false)
	if !NeedsRetry(err) {
		t.Error("held conversation whose log still exists in a healthy ACP root must retry")
	}
}

func TestAntigravityACPProbeOnlyFailedACPRoots(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	cliDB := fixture.Summary(t, cli, false)
	fixture.RowAt(t, cliDB, "native-maint", "", "", "")
	fixture.MarkBrainUpdate(t, cliDB, "native-maint")
	fixture.Log(t, cli, "native-maint", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	fixture.RowAt(t, cliDB, "native-summary-only", "", "", "")

	// Healthy Alpha has a readable summary DB that does not list either native
	// conversation, yet holds unlisted logs under the same conversation IDs.
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Summary(t, alpha, false)
	fixture.Log(t, alpha, "native-maint", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	fixture.Log(t, alpha, "native-summary-only", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))

	// Another ACP root fails so failedACP is non-empty during discovery.
	bravo := fixture.ACPRoot(t, home, acpBravo)
	fixture.Summary(t, bravo, false)
	acpChmod(t, filepath.Join(bravo, platform.AntigravitySummaryDB), 0)

	sources := nativeSources(t, home)
	if v := viewACP(t, sources, acpLogical(t, home, "native-maint")); !v.Present || v.Unreadable || !v.Brain || v.Duplicates != 0 {
		t.Errorf("unlisted log in a healthy ACP root affected native maintenance conversation: %+v", v)
	}
	if v := viewACP(t, sources, acpLogical(t, home, "native-summary-only")); !v.Present || v.Unreadable || !v.SummaryOnly {
		t.Errorf("unlisted log in a healthy ACP root affected native summary-only conversation: %+v", v)
	}
}

func TestAntigravityACPSummaryReadErrorStripsPath(t *testing.T) {
	home := t.TempDir()
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Summary(t, alpha, false)
	acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
	sources := nativeSources(t, home)
	var rec Source
	found := false
	for _, src := range sources {
		if src.ReadError != nil && strings.HasPrefix(src.Path, fixture.ACPContainer(t, home)+"/") {
			rec, found = src, true
			break
		}
	}
	if !found {
		t.Fatal("expected an ACP summary failure record")
	}
	if strings.Contains(rec.Path, acpAlpha) {
		t.Errorf("record path leaked instance directory name")
	}
	if strings.Contains(rec.ReadError.Error(), acpAlpha) {
		t.Errorf("record ReadError leaked instance directory name: %v", rec.ReadError)
	}
	failure := SourceFailure(rec, rec.ReadError)
	if strings.Contains(failure.Error(), acpAlpha) {
		t.Errorf("SourceFailure text leaked instance directory name")
	}
	if !errors.Is(rec.ReadError, os.ErrPermission) {
		t.Errorf("stripped error lost os.ErrPermission: %v", rec.ReadError)
	}
	if got := SourceFailures(failure)[0].Issue(home).Reason; got != "source_permission_denied" {
		t.Errorf("summary failure reason = %q, want source_permission_denied", got)
	}
}

func TestAntigravityACPCrossFamilyProjectBorrowConflict(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	cliDB := fixture.Summary(t, cli, false)
	fixture.RowAt(t, cliDB, "cross-conflict", "", "", "contested-proj")
	fixture.Log(t, cli, "cross-conflict", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	fixture.RowAt(t, cliDB, "cross-conflict-summary", "", "", "contested-proj")
	fixture.RowAt(t, cliDB, "native-peer", "", "/synthetic/native-ws", "contested-proj")
	fixture.RowAt(t, cliDB, "cross-agree", "", "", "agreed-proj")
	fixture.Log(t, cli, "cross-agree", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
	fixture.RowAt(t, cliDB, "native-agree-peer", "", "/synthetic/agreed-ws", "agreed-proj")

	alpha := fixture.ACPRoot(t, home, acpAlpha)
	alphaDB := fixture.Summary(t, alpha, false)
	fixture.RowAt(t, alphaDB, "cross-conflict", "", "", "contested-proj")
	fixture.RowAt(t, alphaDB, "cross-conflict-summary", "", "", "contested-proj")
	fixture.RowAt(t, alphaDB, "acp-peer", "", "/synthetic/acp-ws", "contested-proj")
	fixture.RowAt(t, alphaDB, "cross-agree", "", "", "agreed-proj")
	fixture.RowAt(t, alphaDB, "acp-agree-peer", "", "/synthetic/agreed-ws", "agreed-proj")

	for round := range 20 {
		sources := nativeSources(t, home)
		if v := viewACP(t, sources, acpLogical(t, home, "cross-conflict")); !v.Present || v.Project != "" {
			t.Fatalf("round %d: cross-family project conflict borrowed %q, want empty", round, v.Project)
		}
		if v := viewACP(t, sources, acpLogical(t, home, "cross-conflict-summary")); !v.Present || !v.SummaryOnly || v.Project != "" {
			t.Fatalf("round %d: summary-only cross-family conflict borrowed %q, want empty", round, v.Project)
		}
		if v := viewACP(t, sources, acpLogical(t, home, "cross-agree")); !v.Present || v.Project != "/synthetic/agreed-ws" {
			t.Fatalf("round %d: matching cross-family project borrowed %q, want /synthetic/agreed-ws", round, v.Project)
		}
	}
}

func TestAntigravityACPSummaryRewriteRechecksEnumerationAtDecision(t *testing.T) {
	cases := []struct {
		name  string
		apply func(t *testing.T, home string)
	}{
		{"new instance with log", func(t *testing.T, home string) {
			bravo := fixture.ACPRoot(t, home, acpBravo)
			fixture.Log(t, bravo, "rewritten", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
		}},
		{"new unreadable instance", func(t *testing.T, home string) {
			bravo := fixture.ACPRoot(t, home, acpBravo)
			acpChmod(t, filepath.Dir(bravo), 0)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, _, verified := acpRewriteHome(t)
			checkpoint := AntigravityCheckpoint{Identity: verified.Identity}
			src, found := acpFind(t, nativeSources(t, home), verified.Path)
			if !found || src.Native == nil || !src.Native.SummaryOnly() || !src.Native.logsAbsent {
				t.Fatalf("expected summary-only source with absent logs at discovery: %+v", src)
			}
			tc.apply(t, home)
			consume := func(AntigravityRecord) { t.Fatal("decoded during rejected summary rewrite") }
			_, err := ReadAntigravity(t.Context(), src, checkpoint, consume)
			if !errors.Is(err, ErrSourceChanged) || errors.Is(err, errAntigravityRewriteDeferred) {
				t.Fatalf("ReadAntigravity err = %v, want plain ErrSourceChanged", err)
			}
		})
	}
}

func TestAntigravityACPDeferredRewriteRequiresAbsentACPLogs(t *testing.T) {
	cases := []struct {
		name  string
		apply func(t *testing.T, alpha string)
	}{
		{"summary unreadable", func(t *testing.T, alpha string) {
			acpChmod(t, filepath.Join(alpha, platform.AntigravitySummaryDB), 0)
		}},
		{"instance unreadable", func(t *testing.T, alpha string) {
			acpChmod(t, filepath.Dir(alpha), 0)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, alpha, verified := acpRewriteHome(t)
			checkpoint := AntigravityCheckpoint{Identity: verified.Identity}
			bravo := fixture.ACPRoot(t, home, acpBravo)
			fixture.Summary(t, bravo, false)
			fixture.Log(t, bravo, "rewritten", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, ""))
			tc.apply(t, alpha)
			sources := nativeSources(t, home)
			src, found := acpFind(t, sources, verified.Path)
			if !found || src.Native == nil || !src.Native.SummaryOnly() {
				t.Fatalf("expected summary-only source for rewritten conversation: %+v", src)
			}
			consume := func(AntigravityRecord) { t.Fatal("decoded during rejected summary rewrite") }
			_, err := ReadAntigravity(t.Context(), src, checkpoint, consume)
			if !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("ReadAntigravity err = %v, want ErrSourceChanged", err)
			}
			if errors.Is(err, errAntigravityRewriteDeferred) {
				t.Fatalf("ReadAntigravity returned deferred sentinel despite existing ACP log: %v", err)
			}
			cache := NewFailureCache(nil)
			sf := SourceFailure(src, err)
			cache.Remember(src, sf, home, false)
			if !NeedsRetry(sf) {
				t.Error("rewrite blocked by an existing ACP log must retry")
			}
		})
	}
}

func BenchmarkAntigravityACPPlanHiddenScaling(b *testing.B) {
	for _, nSources := range []int{1_000, 100_000} {
		b.Run(fmt.Sprintf("sources=%d", nSources), func(b *testing.B) {
			home := b.TempDir()
			for _, name := range []string{acpAlpha, acpBravo, "fixtureinstancecharlie"} {
				fixture.ACPRoot(b, home, name)
			}
			cli := fixture.Roots(b, home)[0]
			const nKnown = 200
			known := make([]string, nKnown)
			for i := range nKnown {
				known[i] = platform.AntigravityLogPath(cli, fmt.Sprintf("known-conv-%04d", i), platform.AntigravityPrimaryLog)
			}
			base := make([]Source, nSources)
			for i := range nSources {
				base[i] = Source{Client: "codex", Path: fmt.Sprintf("%s/.codex/sessions/2026/01/01/rollout-%06d.jsonl", home, i)}
			}
			b.ResetTimer()
			start := time.Now()
			for range b.N {
				in := make([]Source, len(base))
				copy(in, base)
				_, removals := PlanHidden(home, in, known)
				if len(removals) != nKnown {
					b.Fatalf("removals = %d, want %d", len(removals), nKnown)
				}
			}
			elapsed := time.Since(start)
			b.StopTimer()
			b.ReportMetric(float64(elapsed.Nanoseconds())/float64(b.N*nKnown), "ns/known")
		})
	}
}
