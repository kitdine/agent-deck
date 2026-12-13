package usage

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// A fictional instance directory name; it appears only in directory names.
const acpUsageInstance = "fixtureinstancealpha"

func acpUsageService(t *testing.T, home string) *Service {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db, home)
}

func acpQuotaRows(t *testing.T, s *Service) string {
	t.Helper()
	rows, err := s.Store.DB.Query("SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'quota%' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	_ = rows.Close()
	var out []string
	for _, table := range tables {
		var count int
		var digest string
		if err := s.Store.DB.QueryRow(`SELECT count(*), coalesce(group_concat(quote(rowid)),'') FROM "`+table+`"`).Scan(&count, &digest); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s=%d:%s", table, count, digest))
	}
	if len(out) == 0 {
		t.Fatal("no quota tables")
	}
	return strings.Join(out, ";")
}

func TestAntigravityACPUsageIsPricedLikeNativeUsage(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "native-twin", "", "")
	fixture.Log(t, cli, "native-twin", platform.AntigravityPrimaryLog, fixture.Planner(1, 1000, ""))
	alpha := fixture.ACPRoot(t, home, acpUsageInstance)
	fixture.Row(t, fixture.Summary(t, alpha, false), "acp-twin", "", "")
	fixture.Log(t, alpha, "acp-twin", platform.AntigravityPrimaryLog, fixture.Planner(1, 1000, ""))
	// Neither the ACP sign-in state nor T3's configured method is evidence.
	for path, content := range map[string]string{
		filepath.Join(alpha, "settings.json"):                       `{"auth":{"method":"api-key","key":"synthetic"}}`,
		filepath.Join(filepath.Dir(alpha), "t3-runtime-modes.json"): `{"authMethod":"api-key"}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := acpUsageService(t, home)
	quotaBefore := acpQuotaRows(t, s)
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if quotaAfter := acpQuotaRows(t, s); quotaAfter != quotaBefore {
		t.Errorf("scanning ACP usage changed quota tables:\n%s\n%s", quotaBefore, quotaAfter)
	}
	summaries, err := s.Sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pricing := map[string]string{}
	for _, summary := range summaries {
		if summary.Pricing == nil {
			t.Fatalf("%s has no pricing", summary.SessionID)
		}
		encoded, _ := json.Marshal(summary.Pricing)
		pricing[summary.SessionID] = string(encoded)
	}
	if len(pricing) != 2 || pricing["acp-twin"] != pricing["native-twin"] {
		t.Errorf("ACP pricing differs from native pricing:\n%s\n%s", pricing["acp-twin"], pricing["native-twin"])
	}
	// Channel and provider are derived per call from the client and these
	// facts; identical facts carry no channel evidence for either call.
	facts := map[string]string{}
	rows, err := s.Store.DB.Query("SELECT e.session_id, f.facts_json FROM usage_events e JOIN usage_request_facts f USING(event_key)")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, fact string
		if err := rows.Scan(&id, &fact); err != nil {
			t.Fatal(err)
		}
		facts[id] = fact
	}
	_ = rows.Close()
	if len(facts) != 2 || facts["acp-twin"] != facts["native-twin"] || strings.Contains(facts["acp-twin"], "channel") {
		t.Errorf("request facts differ or carry channel evidence: %v", facts)
	}
	total, err := s.Summary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for reason, count := range total.AttributionReasons {
		if (reason == attributionReasonEffectiveRoute) != (count == 2) || count != 0 && count != 2 {
			t.Errorf("attribution reason %s = %d", reason, count)
		}
	}
	if total.AttributionReasons[attributionReasonEffectiveRoute] != 2 {
		t.Errorf("attribution reasons = %v", total.AttributionReasons)
	}
}

func TestAntigravityACPUsageCompletesMissingModelFromItsRoot(t *testing.T) {
	home := t.TempDir()
	const id, model = "acp-generation", "claude-opus-4-6-thinking"
	alpha := fixture.ACPRoot(t, home, acpUsageInstance)
	fixture.Row(t, fixture.Summary(t, alpha, false), id, "", "")
	fixture.Log(t, alpha, id, platform.AntigravityPrimaryLog, fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q}`+"\n", fixture.At))
	fixture.Conversation(t, alpha, id, fixture.Generation(1, model, 11, 7, 3))
	s := acpUsageService(t, home)
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireAntigravityRound10UsageModel(t, s, id, model)
	var input, cache, output int
	if err := s.Store.DB.QueryRow("SELECT input_tokens, cache_read_tokens, output_tokens FROM usage_events WHERE session_id=?", id).Scan(&input, &cache, &output); err != nil || input != 11 || cache != 7 || output != 3 {
		t.Errorf("completed counts = %d/%d/%d: %v", input, cache, output, err)
	}
}

func TestAntigravityACPUsageCountsEachStepOnce(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "shared", "", "")
	fixture.Log(t, cli, "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 10, "")+fixture.Planner(2, 20, ""))
	var roots []string
	for _, instance := range []string{"fixtureinstancealpha", "fixtureinstancebravo"} {
		root := fixture.ACPRoot(t, home, instance)
		db := fixture.Summary(t, root, false)
		fixture.Row(t, db, "shared", "", "")
		fixture.Row(t, db, "pair", "", "")
		fixture.Log(t, root, "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 10, "")+fixture.Planner(2, 20, ""))
		fixture.Log(t, root, "pair", platform.AntigravityPrimaryLog, fixture.Planner(1, 30, ""))
		roots = append(roots, root)
	}
	s := acpUsageService(t, home)
	totals := func() string {
		var out []string
		for _, id := range []string{"shared", "pair"} {
			var count, input int
			if err := s.Store.DB.QueryRow("SELECT count(*), coalesce(sum(input_tokens),0) FROM usage_events WHERE session_id=?", id).Scan(&count, &input); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s=%d/%d", id, count, input))
		}
		return strings.Join(out, " ")
	}
	for range 2 {
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := totals(); got != "shared=2/30 pair=1/30" {
			t.Fatalf("totals = %s", got)
		}
	}
	// A replica that disagrees on a step is reported and does not rewrite it.
	fixture.Log(t, roots[1], "pair", platform.AntigravityPrimaryLog, fixture.Planner(1, 99, ""))
	changes, err := s.Scan(t.Context())
	if changes["native_conflicts"] == 0 || totals() != "shared=2/30 pair=1/30" {
		t.Errorf("conflicting replica: changes %v totals %s err %v", changes, totals(), err)
	}
}

// Two ACP roots can report the same logical conversation. Rebuild must keep
// independently verified steps, but cannot count or checkpoint a partial source.
func TestAntigravityACPRebuildRetry(t *testing.T) {
	for _, tc := range []struct {
		name               string
		rebuild, extraStep bool
	}{
		{name: "scan"},
		{name: "rebuild", rebuild: true},
		{name: "rebuild with independent step", rebuild: true, extraStep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, home, state := t.Context(), t.TempDir(), t.TempDir()
			var roots []string
			first := fixture.Planner(1, 30, "")
			second := fixture.Planner(2, 7, "")
			for _, instance := range []string{acpUsageInstance, "fixtureinstancebravo"} {
				root := fixture.ACPRoot(t, home, instance)
				fixture.Row(t, fixture.Summary(t, root, false), "pair", "", "")
				fixture.Log(t, root, "pair", platform.AntigravityPrimaryLog, first)
				roots = append(roots, root)
			}
			open := func() *Service {
				t.Helper()
				db, err := store.Open(ctx, state)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				return New(db, home)
			}
			s := open()
			for range 2 {
				scanFacts(t, s)
			}
			inventory := func() Inventory {
				t.Helper()
				inv, err := s.Inventory(ctx)
				if err != nil || len(inv.Entries) != 1 {
					t.Fatalf("inventory size=%d err=%v", len(inv.Entries), err)
				}
				return inv
			}
			prior := inventory()
			path := prior.Entries[0].Path
			watch := func() string {
				t.Helper()
				value, ok, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
				if err != nil || !ok {
					t.Fatalf("watch fingerprint found=%t err=%v", ok, err)
				}
				return value
			}
			checkpoint := func() usageCheckpoint {
				t.Helper()
				cp, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
				if err != nil || !cp.found {
					t.Fatalf("checkpoint found=%t err=%v", cp.found, err)
				}
				return cp
			}
			checkSteps := func(wantSecond bool) {
				t.Helper()
				var count, one, two int
				err := s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(CASE WHEN event_id='1' AND input_tokens=30 THEN 1 END),
COUNT(CASE WHEN event_id='2' AND input_tokens=7 THEN 1 END) FROM usage_events WHERE client='antigravity' AND session_id='pair'`).Scan(&count, &one, &two)
				if err != nil || one != 1 || count != one+two || two > 1 || (two == 1) != wantSecond {
					t.Fatalf("steps=%d first30=%d second7=%d wantSecond=%t err=%v", count, one, two, wantSecond, err)
				}
			}
			before := checkpoint()
			checkSteps(false)
			if watch() != prior.Fingerprint {
				t.Fatal("initial scan did not settle")
			}
			conflict := fixture.Planner(1, 99, "")
			if tc.extraStep {
				fixture.Log(t, roots[0], "pair", platform.AntigravityPrimaryLog, first+second)
				conflict += second
			}
			fixture.Log(t, roots[1], "pair", platform.AntigravityPrimaryLog, conflict)
			if dirty := inventory(); dirty.Fingerprint == prior.Fingerprint || dirty.Entries[0].Path != path {
				t.Fatal("expected a new generation of the same source")
			}
			retry := func() (bool, bool) {
				t.Helper()
				failures, err := s.Store.LoadSourceFailures(ctx, ingest.ConsumerUsage)
				if err != nil {
					t.Fatal(err)
				}
				return failures.NeedsReplay(path), failures.NeedsRetry()
			}
			if tc.rebuild {
				progress := &scanProgressRecorder{}
				s.Progress = progress
				stats, warnings, err := s.Rebuild(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.Store.Close(); err != nil {
					t.Fatal(err)
				}
				s = open()
				replay, again := retry()
				t.Logf("rebuild warnings=%v stats=%v progress=%v old_checkpoint=%t old_watch=%t replay=%t retry=%t", warnings, stats, progress.updates, checkpoint() == before, watch() == prior.Fingerprint, replay, again)
				if len(warnings) != 1 || warnings[0] != "usage_source_rebuild_failed" || !replay || !again {
					t.Errorf("expected partial rebuild with a persisted replay")
				}
				if !maps.Equal(stats, newScanResult(1)) || len(progress.updates) != 1 || progress.updates[0] != (ScanProgress{Total: 1}) {
					t.Errorf("failed source counted as successful")
				}
			} else {
				stats, err := s.Scan(ctx)
				t.Logf("scan native_conflicts=%d retry=%t old_checkpoint=%t old_watch=%t", stats["native_conflicts"], ingest.NeedsRetry(err), checkpoint() == before, watch() == prior.Fingerprint)
				if !errors.Is(err, errAntigravityEventConflict) || !ingest.NeedsRetry(err) || stats["native_conflicts"] != 1 {
					t.Errorf("scan=%v err=%v", stats, err)
				}
			}
			if checkpoint() != before || watch() != prior.Fingerprint {
				t.Error("conflict settled a new generation")
			}
			checkSteps(tc.extraStep)
			// Once both replicas agree the next ordinary scan must cover the
			// source, clear its retry and avoid importing the same step twice.
			for _, root := range roots {
				fixture.Log(t, root, "pair", platform.AntigravityPrimaryLog, first+second)
			}
			recovered := inventory()
			stats := scanFacts(t, s)
			replay, again := retry()
			checkSteps(true)
			t.Logf("recovery imported=%d new_checkpoint=%t current_watch=%t replay=%t retry=%t", stats["imported"], checkpoint() != before, watch() == recovered.Fingerprint, replay, again)
			if replay || again || checkpoint() == before || watch() != recovered.Fingerprint || stats["native_conflicts"] != 0 || tc.extraStep && stats["imported"] != 0 {
				t.Fatal("source did not recover cleanly")
			}
		})
	}
}
