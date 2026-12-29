package usage

import (
	"encoding/json"
	"fmt"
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
	// A replica that disagrees on a step is reported, does not rewrite it,
	// and does not advance its stored source cursor.
	pairCursors := func() string {
		rows, err := s.Store.DB.Query("SELECT path, cursor FROM usage_source_files WHERE session_id='pair' ORDER BY path")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var path string
			var cursor int64
			if err := rows.Scan(&path, &cursor); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s=%d", path, cursor))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(out) != 1 {
			t.Fatalf("pair source rows = %d, want 1 (%v)", len(out), out)
		}
		return strings.Join(out, " ")
	}
	priorCursors := pairCursors()
	fixture.Log(t, roots[1], "pair", platform.AntigravityPrimaryLog, fixture.Planner(1, 99, ""))
	for range 2 {
		changes, err := s.Scan(t.Context())
		if !ingest.IsSourceReadError(err) || !ingest.NeedsRetry(err) || changes["native_conflicts"] != 1 || totals() != "shared=2/30 pair=1/30" {
			t.Errorf("conflicting replica: changes %v totals %s err %v", changes, totals(), err)
		}
		if gotCursors := pairCursors(); gotCursors != priorCursors {
			t.Errorf("conflicting replica advanced cursor:\ngot:  %s\nwant: %s", gotCursors, priorCursors)
		}
	}
	// Even when the primary replica grows with a new valid step, an active
	// replica conflict must keep the stored source cursor from advancing.
	fixture.Log(t, roots[0], "pair", platform.AntigravityPrimaryLog, fixture.Planner(1, 30, "")+fixture.Planner(2, 40, ""))
	for range 2 {
		changes, err := s.Scan(t.Context())
		if !ingest.IsSourceReadError(err) || !ingest.NeedsRetry(err) || changes["native_conflicts"] != 1 || totals() != "shared=2/30 pair=2/70" {
			t.Errorf("growing primary with conflicting replica: changes %v totals %s err %v", changes, totals(), err)
		}
		if gotCursors := pairCursors(); gotCursors != priorCursors {
			t.Errorf("conflicting replica advanced cursor:\ngot:  %s\nwant: %s", gotCursors, priorCursors)
		}
	}
}
