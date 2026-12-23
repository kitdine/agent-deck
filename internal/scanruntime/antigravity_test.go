package scanruntime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityServingKeepsVerifiedOwnerDuringAdmissionFailure(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	roots := fixture.Roots(t, home)
	for _, nativeRoot := range roots[:2] {
		fixture.Row(t, fixture.Summary(t, nativeRoot, false), "shared", "", "")
	}
	cli := fixture.Log(t, roots[0], "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 8, `,"text":"FirstOwner"`))
	app := fixture.Log(t, roots[1], "shared", platform.AntigravityPrimaryLog, fixture.Planner(2, 19, `,"text":"LowerCopy"`))
	checkRound := func(coverage, visible string, eventCount int) {
		t.Helper()
		r := newRound(home)
		r.serving = true
		r.execute(ctx, root, false)
		if _, err := r.wait(ctx, ScopeBoth); err != nil {
			t.Fatal(err)
		}
		core, err := store.OpenReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		sessions, err := store.OpenSessionsReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer sessions.Close()
		for _, db := range []*store.Store{core, sessions} {
			var state string
			err := db.DB.QueryRow("SELECT state FROM inventory_runs WHERE inventory_id=?", r.inventoryID).Scan(&state)
			if err != nil || state != coverage {
				t.Fatalf("inventory state = %q, want %q (%v)", state, coverage, err)
			}
		}
		var count, lowerCount int
		err = core.DB.QueryRow("SELECT count(*),count(CASE WHEN event_id='2' THEN 1 END) FROM usage_events WHERE client='antigravity' AND session_id='shared'").Scan(&count, &lowerCount)
		if err != nil || count != eventCount || lowerCount != 0 {
			t.Fatalf("usage has %d events (%d from App), want %d from CLI (%v)", count, lowerCount, eventCount, err)
		}
		for _, text := range []string{"FirstOwner", "LowerCopy", "UpdatedOwner"} {
			documents, err := session.Search(ctx, sessions.DB, text)
			if err != nil || (len(documents) > 0) != (text == visible) {
				t.Fatalf("search %q returned %d documents, only %q should be indexed (%v)", text, len(documents), visible, err)
			}
		}
	}
	checkRound("complete", "FirstOwner", 1)
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(app, cli); err != nil {
		t.Fatal(err)
	}
	checkRound("partial", "FirstOwner", 1)
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, roots[0], "shared", platform.AntigravityPrimaryLog, fixture.Planner(3, 12, `,"text":"UpdatedOwner"`))
	checkRound("complete", "UpdatedOwner", 2)
	fixture.Log(t, roots[0], "shared", platform.AntigravityPrimaryLog, "corrupt transcript\n")
	checkRound("partial", "UpdatedOwner", 2)
}

func TestAntigravitySettledServingSharesNativeFailures(t *testing.T) {
	for _, name := range []string{"usage", "session", "pending", "ordinary-usage", "ordinary-session", "ordinary-pending"} {
		t.Run(name, func(t *testing.T) {
			failingDomain, ordinary := strings.CutPrefix(name, "ordinary-")
			ctx := t.Context()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			native := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, native, true), "joint", "", "")
			const user = `{"type":"USER_INPUT","step_index":3,"text":"fix the crash"}` + "\n"
			accepted := user + fixture.Planner(4, 12, `,"text":"AcceptedAnswer","tool_calls":[{"name":"run_command","id":"first-call"}]`)
			log := fixture.Log(t, native, "joint", platform.AntigravityPrimaryLog, accepted)
			clock := func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local) }
			check := func(state, issueDomain string, conflicts int) {
				t.Helper()
				r := newRound(home)
				r.serving, r.cacheNow = !ordinary, clock
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("scan failed: %+v, %v", result, err)
				}
				if (len(result.Usage.Issues) > 0) != (issueDomain == "usage") || (len(result.Session.Issues) > 0) != (issueDomain == "session") {
					t.Fatalf("want %q source issue, got usage=%+v session=%+v", issueDomain, result.Usage.Issues, result.Session.Issues)
				}
				if got := result.Usage.Changes["native_conflicts"]; got != conflicts {
					t.Fatalf("native conflicts=%d, want %d", got, conflicts)
				}
				publication, err := (desktop.Service{StateRoot: root, Home: home, Now: clock}).ReadServingSnapshot(ctx)
				if err != nil || !publication.Header.SessionPrepared {
					t.Fatalf("expected a readable session-prepared snapshot: %+v, %v", publication.Header, err)
				}
				sessionState := state
				if failingDomain == "pending" {
					sessionState = "complete"
				}
				for domain, coverage := range []store.SourceCoverage{publication.Header.UsageCoverage, publication.Header.SessionCoverage} {
					want := state
					if domain == 1 {
						want = sessionState
					}
					if coverage.InventoryID != r.inventoryID || coverage.State != want {
						t.Errorf("want receipt %s for inventory %s, got usage=%+v session=%+v", want, r.inventoryID, publication.Header.UsageCoverage, publication.Header.SessionCoverage)
						break
					}
				}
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
				cache, err := core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
				if err != nil {
					t.Fatal(err)
				}
				if cache.NeedsReplay(log) != (issueDomain == "usage") {
					t.Fatalf("replay=%t for %s", cache.NeedsReplay(log), issueDomain)
				}
				for domain, db := range []*store.Store{core, index} {
					want := state
					if domain == 1 {
						want = sessionState
					}
					var receipt string
					err := db.DB.QueryRowContext(ctx, "SELECT state FROM inventory_runs WHERE inventory_id=?", r.inventoryID).Scan(&receipt)
					if err != nil || receipt != want {
						t.Errorf("inventory %s: stored state=%q, want %q: %v", r.inventoryID, receipt, want, err)
					}
				}
				var events, tokens, tools, signals int
				var tool, class string
				err = core.DB.QueryRowContext(ctx, `SELECT * FROM
					(SELECT count(*),sum(input_tokens) FROM usage_events WHERE session_id='joint'),
					(SELECT count(*),min(tool_name) FROM usage_tool_calls WHERE session_id='joint'),
					(SELECT count(*),min(message_class) FROM usage_work_signals WHERE session_id='joint')`).Scan(&events, &tokens, &tools, &tool, &signals, &class)
				if err != nil || events != 1 || tokens != 12 || tools != 1 || tool != "run_command" || signals != 1 || class != "fault" {
					t.Fatalf("accepted facts: %d events, %d input, %d tools (%q), %d signals (%q): %v", events, tokens, tools, tool, signals, class, err)
				}
				docs, err := session.Search(ctx, index.DB, "AcceptedAnswer")
				if err != nil || len(docs) != 1 {
					t.Fatalf("accepted session text: %d matches, %v", len(docs), err)
				}
				docs, err = session.Search(ctx, index.DB, "RejectedAnswer")
				if err != nil || len(docs) != 0 {
					t.Fatalf("conflicting session text: %d matches, %v", len(docs), err)
				}
			}
			check("complete", "", 0)
			if failingDomain == "usage" {
				replica := fixture.ACPRoot(t, home, "fixtureinstancealpha")
				fixture.Row(t, fixture.Summary(t, replica, false), "joint", "", "")
				fixture.Log(t, replica, "joint", platform.AntigravityPrimaryLog, fixture.Planner(4, 91, ""))
				check("partial", "usage", 1)
				fixture.Log(t, replica, "joint", platform.AntigravityPrimaryLog, accepted)
			} else if failingDomain == "pending" {
				conflict := fixture.Planner(4, 91, `,"text":"RejectedAnswer","tool_calls":[{"name":"manage_task","id":"conflicting-call"}]`)
				fixture.Append(t, log, strings.Replace(conflict, fixture.At, "2026-11-21T08:00:00Z", 1))
				check("partial", "", 1)
				check("partial", "", 0)
			} else {
				// Only the session reducer has a remembered failure for this generation.
				fixture.Append(t, log, `{"type":"CHECKPOINT"}`+"\n")
				sources, err := ingest.Discover(home)
				if err != nil || len(sources) != 1 {
					t.Fatalf("native source: %+v, %v", sources, err)
				}
				cache := ingest.NewFailureCache(nil)
				cache.Remember(sources[0], &ingest.SourceReadError{Client: ingest.Antigravity, Path: sources[0].Path, Reason: "source_unreadable", Remembered: true}, home, false)
				core, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				err = core.SaveSourceFailures(ctx, ingest.ConsumerSession, cache, sources)
				core.Close()
				if err != nil {
					t.Fatal(err)
				}
				check("partial", failingDomain, 0)
			}
			fixture.Log(t, native, "joint", platform.AntigravityPrimaryLog, accepted)
			check("complete", "", 0)
		})
	}
}

func TestAntigravitySettledServingRejectsMalformedCompleteLine(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	fixture.Row(t, summary, "target", "", "")
	fixture.Row(t, summary, "healthy", "", "")
	accepted := fixture.Planner(4, 12, `,"text":"VerifiedAnswer"`)
	path := fixture.Log(t, native, "target", platform.AntigravityPrimaryLog, accepted)
	healthy := fixture.Log(t, native, "healthy", platform.AntigravityPrimaryLog,
		fixture.Planner(1, 31, `,"text":"HealthyAnswer"`))
	clock := func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local) }

	check := func(state string, wantCursor, wantHealthy int) {
		t.Helper()
		round := newRound(home)
		round.serving, round.cacheNow = true, clock
		round.execute(ctx, root, false)
		result, err := round.wait(ctx, ScopeBoth)
		if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
			t.Fatalf("scan failed: %+v, %v", result, err)
		}
		publication, err := (desktop.Service{StateRoot: root, Home: home, Now: clock}).ReadServingSnapshot(ctx)
		if err != nil || !publication.Header.SessionPrepared {
			t.Fatalf("serving snapshot is unavailable: %+v, %v", publication.Header, err)
		}
		for _, coverage := range []store.SourceCoverage{publication.Header.UsageCoverage, publication.Header.SessionCoverage} {
			if coverage.InventoryID != round.inventoryID || coverage.State != state {
				t.Errorf("published coverage = %+v, want %s for %s", coverage, state, round.inventoryID)
			}
		}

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
		for _, db := range []*store.Store{core, index} {
			var receipt string
			err := db.DB.QueryRowContext(ctx, "SELECT state FROM inventory_runs WHERE inventory_id=?", round.inventoryID).Scan(&receipt)
			if err != nil || receipt != state {
				t.Errorf("inventory receipt = %q, want %q: %v", receipt, state, err)
			}
		}
		var cursor int
		err = core.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", path).Scan(&cursor)
		if err != nil || cursor != wantCursor {
			t.Errorf("target cursor = %d, want %d: %v", cursor, wantCursor, err)
		}
		for _, hit := range []struct {
			query string
			count int
		}{
			{"VerifiedAnswer", 1},
			{"HealthyAnswer", wantHealthy},
		} {
			results, err := session.Search(ctx, index.DB, hit.query)
			if err != nil || len(results) != hit.count {
				t.Errorf("search %q returned %d documents, want %d: %v", hit.query, len(results), hit.count, err)
			}
		}
	}

	check("complete", len(accepted), 1)
	const malformed = `{"type":"CHECKPOINT"}` + "\n" + `{"type":"PLANNER_RESPONSE","step_index":4,"text":` + "\n"
	fixture.Log(t, native, "target", platform.AntigravityPrimaryLog, malformed)
	fixture.Append(t, healthy, fixture.Planner(2, 7, `,"text":"HealthyAnswer Again"`))
	check("partial", len(accepted), 2)
	restored := accepted + `{"type":"FUTURE_EVENT","payload":true}` + "\n"
	fixture.Log(t, native, "target", platform.AntigravityPrimaryLog, restored)
	check("complete", len(restored), 2)
}

func TestAntigravityServingUsesJointInventoryGeneration(t *testing.T) {
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[1], false), "serving", "", "")
	path := fixture.Log(t, roots[1], "serving", platform.AntigravityPrimaryLog, fixture.Planner(1, 8, `,"text":"FauxServingFirst"`))
	ctx := t.Context()
	run := func(change bool) string {
		t.Helper()
		r := newRound(home)
		r.serving = true
		if change {
			r.afterDiscovery = func(_ []ingest.Source) {
				fixture.Append(t, path, fixture.Planner(2, 19, `,"text":"FauxServingAppend"`))
			}
		}
		r.execute(ctx, root, false)
		result, err := r.wait(ctx, ScopeBoth)
		if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
			t.Fatalf("native round failed: %+v %v", result, err)
		}
		return r.inventoryID
	}
	check := func(id, state string, facts int) {
		t.Helper()
		core, err := store.OpenReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		sessions, err := store.OpenSessionsReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer sessions.Close()
		for _, db := range []*store.Store{core, sessions} {
			var got string
			if err := db.DB.QueryRow("SELECT state FROM inventory_runs WHERE inventory_id=?", id).Scan(&got); err != nil || got != state {
				t.Fatalf("inventory %q should be %q, got %q / %v", id, state, got, err)
			}
		}
		for _, q := range []struct {
			db    *store.Store
			query string
		}{
			{core, "SELECT count(*) FROM usage_events WHERE client='antigravity'"},
			{sessions, "SELECT count(*) FROM session_documents WHERE client='antigravity'"},
		} {
			var got int
			if err := q.db.DB.QueryRow(q.query).Scan(&got); err != nil || got != facts {
				t.Fatalf("query %q should have %d rows, got %d / %v", q.query, facts, got, err)
			}
		}
	}
	check(run(false), "complete", 1)
	check(run(true), "partial", 1)
	check(run(false), "complete", 2)
}

func TestAntigravitySettledServingWaitsForSummaryHandoff(t *testing.T) {
	for _, resolution := range []string{"replacement", "all logs gone"} {
		t.Run(resolution, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			roots := fixture.Roots(t, home)
			appSummary := fixture.Summary(t, roots[1], false)
			fixture.Row(t, appSummary, "handoff", "", "")
			appLog := fixture.Planner(1, 12, `,"text":"VerifiedAppSource"`)
			appPath := fixture.Log(t, roots[1], "handoff", platform.AntigravityPrimaryLog, appLog)
			logicalPath := platform.AntigravityLogPath(roots[0], "handoff", platform.AntigravityPrimaryLog)
			clock := func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local) }
			physicalIdentity := func(path string) string {
				t.Helper()
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				return "agy:" + ingest.FileIdentity(info) + ":"
			}
			check := func(state, owner, visible string, cursor, events, input, sources int, afterDiscovery func([]ingest.Source)) {
				t.Helper()
				r := newRound(home)
				r.serving, r.cacheNow, r.afterDiscovery = true, clock, afterDiscovery
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("scan failed: %+v, %v", result, err)
				}
				publication, err := (desktop.Service{StateRoot: root, Home: home, Now: clock}).ReadServingSnapshot(ctx)
				if err != nil || !publication.Header.SessionPrepared {
					t.Fatalf("serving snapshot unavailable: %+v, %v", publication.Header, err)
				}
				committed := sources
				if state == "partial" {
					committed--
				}
				for _, coverage := range []store.SourceCoverage{publication.Header.UsageCoverage, publication.Header.SessionCoverage} {
					if coverage.State != state || coverage.InventoryID != r.inventoryID || coverage.Sources != sources || coverage.Committed != committed {
						t.Errorf("published coverage = %+v, want %s, inventory %s, %d of %d sources", coverage, state, r.inventoryID, committed, sources)
					}
				}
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
				for _, db := range []*store.Store{core, index} {
					var receipt string
					err := db.DB.QueryRow("SELECT state FROM inventory_runs WHERE inventory_id=?", r.inventoryID).Scan(&receipt)
					if err != nil || receipt != state {
						t.Errorf("stored coverage = %q, want %q: %v", receipt, state, err)
					}
				}
				var coreIdentity, indexIdentity string
				var coreCursor, indexCursor int
				if err := core.DB.QueryRow("SELECT identity,cursor FROM usage_source_files WHERE path=?", logicalPath).Scan(&coreIdentity, &coreCursor); err != nil {
					t.Fatal(err)
				}
				if err := index.DB.QueryRow("SELECT identity,cursor FROM session_sources WHERE source_path=?", logicalPath).Scan(&indexIdentity, &indexCursor); err != nil {
					t.Fatal(err)
				}
				if coreIdentity != indexIdentity || !strings.HasPrefix(coreIdentity, owner) || coreCursor != cursor || indexCursor != cursor {
					t.Errorf("checkpoints = (%q, %d) and (%q, %d), want same %q generation with cursor %d", coreIdentity, coreCursor, indexIdentity, indexCursor, owner, cursor)
				}
				var count, tokens, accepted int
				err = core.DB.QueryRow(`SELECT count(*),sum(input_tokens),count(CASE WHEN event_id='1' AND input_tokens=12 THEN 1 END)
					FROM usage_events WHERE client='antigravity' AND session_id='handoff'`).Scan(&count, &tokens, &accepted)
				if err != nil || count != events || tokens != input || accepted != 1 {
					t.Errorf("usage history = %d events, %d input, %d original events, want %d/%d/1: %v", count, tokens, accepted, events, input, err)
				}
				for _, query := range []string{"VerifiedAppSource", "VerifiedCLI", "OrphanIDE", "FreshPrivateSummary"} {
					want := 0
					if query == visible {
						want = 1
					}
					docs, err := session.Search(ctx, index.DB, query)
					if err != nil || len(docs) != want {
						t.Errorf("search %q returned %d matches, want %d: %v", query, len(docs), want, err)
					}
				}
				if sources == 2 {
					var fresh int
					err := index.DB.QueryRow("SELECT count(*) FROM session_metadata WHERE client='antigravity' AND session_id='fresh-summary'").Scan(&fresh)
					if err != nil || fresh != 1 {
						t.Errorf("new summary-only session count = %d, want 1: %v", fresh, err)
					}
				}
			}
			appOwner := physicalIdentity(appPath)
			check("complete", appOwner, "VerifiedAppSource", 195, 1, 12, 1, nil)
			cliSummary := fixture.Summary(t, roots[0], false)
			fixture.Row(t, cliSummary, "handoff", "", "")
			fixture.Row(t, cliSummary, "fresh-summary", "", "FreshPrivateSummary")
			check("complete", appOwner, "VerifiedAppSource", 195, 1, 12, 2, nil)
			if _, err := appSummary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='handoff'"); err != nil {
				t.Fatal(err)
			}
			check("partial", appOwner, "VerifiedAppSource", 195, 1, 12, 2, nil)

			replacement := fixture.Planner(2, 19, `,"text":"VerifiedCLI"`)
			orphan := fixture.Planner(3, 27, `,"text":"OrphanIDE"`)
			if resolution == "replacement" {
				fixture.Log(t, roots[2], "handoff", platform.AntigravityPrimaryLog, orphan)
				fixture.Row(t, fixture.Summary(t, roots[2], false), "handoff", "", "")
				fixture.Log(t, roots[0], "handoff", platform.AntigravityPrimaryLog, replacement)
				check("complete", physicalIdentity(logicalPath), "VerifiedCLI", len(replacement), 2, 31, 2, nil)
				return
			}
			if err := os.Remove(appPath); err != nil {
				t.Fatal(err)
			}
			// A fallback at an unrepresented root appeared after discovery.
			var orphanPath string
			check("partial", appOwner, "VerifiedAppSource", 195, 1, 12, 2, func([]ingest.Source) {
				orphanPath = fixture.Log(t, roots[2], "handoff", platform.AntigravityFullLog, orphan)
			})
			if err := os.Remove(orphanPath); err != nil {
				t.Fatal(err)
			}
			// A rejected path is not proof of deletion, even with no summary at that root.
			if err := os.Symlink(appPath, orphanPath); err != nil {
				t.Fatal(err)
			}
			check("partial", appOwner, "VerifiedAppSource", 195, 1, 12, 2, nil)
			if err := os.Remove(orphanPath); err != nil {
				t.Fatal(err)
			}
			check("complete", "agy:summary:", "", 0, 1, 12, 2, nil)
			check("complete", "agy:summary:", "", 0, 1, 12, 2, nil)
		})
	}
}

func TestAntigravityServingLastSummaryRemoved(t *testing.T) {
	for _, mode := range []string{"settled", "fresh"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			roots := fixture.Roots(t, home)
			summary := fixture.Summary(t, roots[1], true)
			fixture.Row(t, summary, "target", "", "")
			fixture.Row(t, summary, "peer", "", "")
			target := fixture.Planner(1, 12, `,"text":"OriginalTarget"`)
			targetLog := fixture.Log(t, roots[1], "target", platform.AntigravityPrimaryLog, target)
			peer := fixture.Planner(1, 5, `,"text":"OriginalPeer"`)
			peerLog := fixture.Log(t, roots[1], "peer", platform.AntigravityPrimaryLog, peer)
			fixture.Log(t, roots[2], "unknown", platform.AntigravityFullLog, fixture.Planner(1, 88, `,"text":"UnknownOrphan"`))
			logical := platform.AntigravityLogPath(roots[0], "target", platform.AntigravityPrimaryLog)

			now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
			clock := func() time.Time { return now }
			var restore func()
			check := func(state string, committed, sources, cursor, tokens int, visible string, peerAdvanced bool) {
				t.Helper()
				r := newRound(home)
				r.serving, r.cacheNow = true, clock
				if restore != nil {
					checkRemovalPlan := func() {
						core, err := store.OpenReadOnly(ctx, root)
						if err != nil {
							t.Fatal(err)
						}
						defer core.Close()
						captured, err := core.ReadSourceCoverage(ctx)
						if err != nil || captured.InventoryID != r.inventoryID || captured.Sources != 1 || captured.Committed != 0 {
							t.Fatalf("restore must follow acceptance of only the peer: %+v, %v", captured, err)
						}
						restore()
					}
					if mode == "settled" {
						r.beforeImport = checkRemovalPlan
					} else {
						r.beforeServingBatch = func(i int) {
							if i == 0 {
								checkRemovalPlan()
							}
						}
					}
				}
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("round failed: %+v, %v", result, err)
				}
				publication, err := (desktop.Service{StateRoot: root, Home: home, Now: clock}).ReadServingSnapshot(ctx)
				if err != nil || !publication.Header.SessionPrepared {
					t.Fatalf("reading prepared publication: %+v, %v", publication.Header, err)
				}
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
				checkCoverage := func(where string, got store.SourceCoverage) {
					t.Helper()
					if got.InventoryID != r.inventoryID || got.State != state || got.Committed != committed || got.Sources != sources {
						t.Errorf("%s coverage = %s %s %d/%d, want %s %s %d/%d", where, got.InventoryID, got.State, got.Committed, got.Sources, r.inventoryID, state, committed, sources)
					}
				}
				checkCoverage("usage header", publication.Header.UsageCoverage)
				checkCoverage("session header", publication.Header.SessionCoverage)
				for _, db := range []*store.Store{core, index} {
					got, err := db.ReadSourceCoverage(ctx)
					if err != nil {
						t.Fatal(err)
					}
					checkCoverage("stored receipt", got)
				}
				for _, q := range []struct {
					db  *store.Store
					sql string
				}{
					{core, "SELECT coalesce(max(cursor),-1) FROM usage_source_files WHERE path=? AND changed_at>=0"},
					{index, "SELECT coalesce(max(cursor),-1) FROM session_sources WHERE source_path=?"},
				} {
					var got int
					if err := q.db.DB.QueryRowContext(ctx, q.sql, logical).Scan(&got); err != nil || got != cursor {
						t.Errorf("current target cursor = %d, want %d: %v", got, cursor, err)
					}
				}
				var input, original, unadmitted, progressed int
				err = core.DB.QueryRowContext(ctx, `SELECT sum(CASE WHEN session_id='target' THEN input_tokens ELSE 0 END),
					count(CASE WHEN session_id='target' AND event_id='1' AND input_tokens=12 THEN 1 END),
					count(CASE WHEN session_id='unknown' OR (session_id='target' AND event_id='9') THEN 1 END),
					count(CASE WHEN session_id='peer' AND event_id='2' AND input_tokens=7 THEN 1 END)
					FROM usage_events WHERE client='antigravity'`).Scan(&input, &original, &unadmitted, &progressed)
				if err != nil || input != tokens || original != 1 || unadmitted != 0 || (progressed == 1) != peerAdvanced {
					t.Errorf("target tokens=%d original=%d orphan events=%d peer progress=%d: %v", input, original, unadmitted, progressed, err)
				}
				for _, term := range []string{"OriginalTarget", "ReturnedTarget", "UnknownOrphan", "HiddenAppend", "PeerAdvanced"} {
					want := term == visible || (term == "PeerAdvanced" && peerAdvanced)
					matches, err := session.Search(ctx, index.DB, term)
					if err != nil || (len(matches) != 0) != want {
						t.Errorf("search %s = %d matches, want visible=%v: %v", term, len(matches), want, err)
					}
				}
			}
			check("complete", 2, 2, len(target), 12, "OriginalTarget", false)
			priorSources, err := ingest.Discover(home)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "fresh" {
				now = now.AddDate(0, 0, 1)
			}
			if servingSettled(ctx, root, home, clock) != (mode == "settled") {
				t.Fatal("fixture entered the wrong Serving dispatch path")
			}
			if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='target'"); err != nil {
				t.Fatal(err)
			}
			check("partial", 1, 2, len(target), 12, "OriginalTarget", false)
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = core.Close() })
			priorFailures := make(map[string]ingest.FailedGeneration)
			for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
				cache := ingest.NewFailureCache(nil)
				for _, src := range priorSources {
					if src.Path == logical {
						cache.Remember(src, ingest.SourceFailure(src, ingest.ErrSourceChanged), home, consumer == ingest.ConsumerUsage)
					}
				}
				priorFailures[consumer] = cache.Snapshot(priorSources)[logical]
				if !priorFailures[consumer].Retry {
					t.Fatalf("%s has no failure before removal", consumer)
				}
				if err := core.SaveSourceFailures(ctx, consumer, cache, priorSources); err != nil {
					t.Fatal(err)
				}
			}
			checkRemovalFailures := func(confirmed bool) {
				t.Helper()
				for consumer, prior := range priorFailures {
					cache, err := core.LoadSourceFailures(ctx, consumer)
					if err != nil {
						t.Fatal(err)
					}
					if confirmed {
						if !cache.CanLendAntigravity(logical) {
							t.Errorf("%s kept a failure after confirmed deletion", consumer)
						}
					} else if saved := cache.Snapshot(priorSources)[logical]; saved != prior || cache.CanLendAntigravity(logical) {
						t.Errorf("%s changed failed generation during reacceptance: %+v, want %+v", consumer, saved, prior)
					}
				}
			}
			advance := fixture.Planner(2, 7, `,"text":"PeerAdvanced"`)
			fixture.Append(t, peerLog, advance)
			holding := filepath.Join(t.TempDir(), "held-log")
			if err := os.Rename(targetLog, holding); err != nil {
				t.Fatal(err)
			}
			if mode == "fresh" {
				now = now.AddDate(0, 0, 1)
			}
			restored := false
			restore = func() {
				if err := os.Rename(holding, targetLog); err != nil {
					t.Fatal(err)
				}
				restored = true
			}
			check("partial", 1, 2, len(target), 12, "OriginalTarget", true)
			if !restored {
				t.Fatal("log was not restored between planning and cleanup")
			}
			checkRemovalFailures(false)
			restore = nil
			fixture.Append(t, targetLog, fixture.Planner(9, 99, `,"text":"HiddenAppend"`))
			check("partial", 1, 2, len(target), 12, "OriginalTarget", true)
			if err := os.Remove(targetLog); err != nil {
				t.Fatal(err)
			}
			fixture.Log(t, roots[1], "peer", platform.AntigravityPrimaryLog, "broken\n")
			check("partial", 0, 1, -1, 12, "", true)
			checkRemovalFailures(true)

			// Retained historical usage alone must not readmit a deleted source.
			fixture.Log(t, roots[1], "target", platform.AntigravityPrimaryLog, fixture.Planner(9, 99, `,"text":"HiddenAppend"`))
			check("partial", 0, 1, -1, 12, "", true)

			// A summary in another admitted root can establish a new owner.
			fixture.Row(t, fixture.Summary(t, roots[0], true), "target", "", "")
			returned := fixture.Planner(2, 19, `,"text":"ReturnedTarget"`)
			fixture.Log(t, roots[0], "target", platform.AntigravityPrimaryLog, returned)
			fixture.Log(t, roots[1], "peer", platform.AntigravityPrimaryLog, peer+advance)
			check("complete", 2, 2, len(returned), 31, "ReturnedTarget", true)
		})
	}
}
