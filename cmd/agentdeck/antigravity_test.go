package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
)

func TestAntigravityWatchCommandIndexesNativeSource(t *testing.T) {
	home, state := watchOriginFixture(t)
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[2], false), "native-watch", "", "")
	fixture.Log(t, roots[2], "native-watch", platform.AntigravityPrimaryLog,
		fixture.Planner(1, 10, `,"text":"FauxNativeWatch"`))
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Domain != "session" {
		t.Fatalf("native watch did not complete: %+v", event)
	}
	db, err := store.OpenSessionsReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if docs, err := session.Search(t.Context(), db.DB, "FauxNativeWatch"); err != nil || len(docs) != 1 {
		t.Fatalf("native watch FTS: %+v %v", docs, err)
	}
	settings := filepath.Join(roots[0], "settings.json")
	writeCohortFile(t, settings, "{\"fixture\":true}\n")
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Changes != 0 {
		t.Fatalf("settings-only change: %+v", event)
	}
	if _, err := os.Stat(settings); err != nil {
		t.Fatal(err)
	}
}

// A source changing between the inventory discovery and the native
// fingerprint of one poll must not produce a scan of the older inventory
// followed by a second scan. The hook runs inside the discovery step, so the
// change lands at a fixed point of the poll rather than in a time window.
func TestWatchSessionSnapshotSurvivesSourceChangeBetweenInventoryAndFingerprint(t *testing.T) {
	home, state := watchOriginFixture(t)
	roots := fixture.Roots(t, home)
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Domain != "session" {
		t.Fatalf("baseline watch did not complete: %+v", event)
	}

	original := discoverSessionInventory
	t.Cleanup(func() { discoverSessionInventory = original })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls, mutated := 0, false
	discoverSessionInventory = func(home string) ([]ingest.Source, error) {
		calls++
		sources, err := original(home)
		if !mutated {
			mutated = true
			fixture.Row(t, fixture.Summary(t, roots[2], false), "late-native", "", "")
			fixture.Log(t, roots[2], "late-native", platform.AntigravityPrimaryLog,
				fixture.Planner(1, 10, `,"text":"FauxLateNative"`))
		}
		// Enough later polls to expose a second scan, counted rather than timed.
		if calls >= 8 {
			cancel()
		}
		return sources, err
	}
	var output bytes.Buffer
	command := newRootCommand(bytes.NewReader(nil), &output)
	command.SetContext(ctx)
	command.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", "session", "--interval", "1ms"})
	if err := command.Execute(); err != nil {
		t.Fatalf("watch: %v", err)
	}
	var events []watch.Event
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var event watch.Event
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("watch output %q: %v", line, err)
		}
		events = append(events, event)
	}
	if len(events) != 1 || events[0].Type != "scan_completed" || events[0].Reason != "" || events[0].Changes != 1 {
		t.Fatalf("one source change must produce exactly one clean scan that sees it: %+v", events)
	}
	db, err := store.OpenSessionsReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if docs, err := session.Search(t.Context(), db.DB, "FauxLateNative"); err != nil || len(docs) != 1 {
		t.Fatalf("late native session FTS: %+v %v", docs, err)
	}
}

// The helper is shared by the usage and session domains. A change during the
// first observation re-observes once; a source that keeps changing stops after
// the bound and still yields the last matching pair.
func TestObserveStableInventoryReobservesAndStaysBounded(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	settings := filepath.Join(roots[0], "settings.json")
	touch := func(body string) { writeCohortFile(t, settings, body) }
	t.Run("settles after one change", func(t *testing.T) {
		calls := 0
		files, got, err := observeStableInventory(t.Context(), home, func() (string, error) {
			calls++
			if calls == 1 {
				touch("{\"first\":true}\n")
			}
			return "inv", nil
		})
		native, nativeErr := watch.AntigravityFingerprint(t.Context(), home)
		if err != nil || nativeErr != nil || calls != 2 || files != "inv" || got != native {
			t.Fatalf("got %q calls=%d err=%v/%v, want one re-observation matching %q", got, calls, err, nativeErr, native)
		}
	})
	t.Run("bounded when never stable", func(t *testing.T) {
		calls := 0
		var lastBefore string
		files, got, err := observeStableInventory(t.Context(), home, func() (string, error) {
			calls++
			// Runs right after the helper's own "before" observation and
			// before this attempt changes the source.
			var fpErr error
			if lastBefore, fpErr = watch.AntigravityFingerprint(t.Context(), home); fpErr != nil {
				t.Fatal(fpErr)
			}
			touch(fmt.Sprintf("{\"n\":%d}\n", calls+100))
			return "inv", nil
		})
		current, currentErr := watch.AntigravityFingerprint(t.Context(), home)
		if err != nil || currentErr != nil || calls != watchSnapshotAttempts {
			t.Fatalf("calls=%d err=%v/%v, want %d", calls, err, currentErr, watchSnapshotAttempts)
		}
		// The unstable pair must not look settled: the fingerprint is the one
		// from before the last observation, which the sources no longer match.
		if files != "inv" || got != lastBefore || lastBefore == current {
			t.Fatalf("exhausted result %q, want inventory with the pre-observation fingerprint %q (current %q)", got, lastBefore, current)
		}
	})
}

// Usage and session both take their watch fingerprint through the shared
// stabilizing helper. A domain that observed its inventory and the native
// fingerprint separately would reintroduce the stale-inventory scan, and the
// usage domain has no seam for an end-to-end test, so the wiring is checked on
// the source of the watch command itself.
func TestWatchDomainsSnapshotThroughObserveStableInventory(t *testing.T) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	callsOf := func(node ast.Node, name string) (count int) {
		ast.Inspect(node, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				if fn.Name == name {
					count++
				}
			case *ast.SelectorExpr:
				if fn.Sel.Name == name {
					count++
				}
			}
			return true
		})
		return count
	}
	found := map[string]bool{}
	for _, declaration := range file.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "newWatchCommand" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			var domain string
			var snapshot *ast.FuncLit
			for _, element := range lit.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, _ := pair.Key.(*ast.Ident)
				if key == nil {
					continue
				}
				switch value := pair.Value.(type) {
				case *ast.BasicLit:
					if key.Name == "Domain" {
						domain = strings.Trim(value.Value, `"`)
					}
				case *ast.FuncLit:
					if key.Name == "Snapshot" {
						snapshot = value
					}
				}
			}
			if snapshot == nil || (domain != "usage" && domain != "session") {
				return true
			}
			found[domain] = true
			if callsOf(snapshot, "observeStableInventory") != 1 {
				t.Errorf("%s Snapshot must take its fingerprint through observeStableInventory exactly once", domain)
			}
			if callsOf(snapshot, "AntigravityFingerprint") != 0 {
				t.Errorf("%s Snapshot observes the native fingerprint outside observeStableInventory", domain)
			}
			return true
		})
	}
	if !found["usage"] || !found["session"] {
		t.Fatalf("watch Snapshot wiring not found for both domains: %v", found)
	}
}
