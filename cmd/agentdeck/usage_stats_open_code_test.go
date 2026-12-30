package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const workSignalsSentence = "Work signals unavailable for OpenCode."

const inventorySettled = "UPDATE inventory_runs SET state='complete' WHERE state='update_pending'"

// openCodeStats is the combined usage of the CLI specimens: two priced calls
// of provider-a, of which one was deleted since, an unpriced one of the same
// model at provider-b, and five calls of the other clients.
func openCodeStats(t *testing.T) *openCodeCLI {
	t.Helper()
	f := reconcileSpecimen(t)
	f.at("2026-08-18T14:05:00Z")
	db, err := store.Open(t.Context(), f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := usage.New(db, "")
	service.Now = commandNow
	prices := `{"input":"2000","output":"2000","cache_read":"2000","cache_write":"2000"}`
	if err := service.ImportOfficialCatalog(t.Context(), []byte(`{"schema_version":1,"catalog_version":"fixture","currency":"USD",
	  "models":{"catalog-x":{"provider":"openai","effective_from":"2026-08-01T00:00:00Z","prices_per_million":`+prices+`}}}`), "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(t.Context(), query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.pricing_evidence',json('{"actual_model":"catalog-x"}')) WHERE json_extract(facts_json,'$.opencode.provider_id')='provider-a'`)
	exec(`INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES (810,'codex','official','1','2026-08-18T00:00:00Z',1),(811,'claude','official','1','2026-08-18T00:00:00Z',1)`)
	for i, call := range []struct {
		client string
		run    any
	}{{"codex", 810}, {"codex", 810}, {"claude", 811}, {"claude", 811}, {"antigravity", nil}} {
		at, key := fmt.Sprintf("2026-08-18T13:0%d:00Z", i), fmt.Sprintf("%s-%d", call.client, i)
		exec(`INSERT OR IGNORE INTO usage_sessions(client,session_id,first_at,last_at) VALUES (?,'other',?,?)`, call.client, at, at)
		exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset,run_id) VALUES (?,?,'other',?,?,'catalog-x',60,'fixture',?,?)`, key, call.client, key, at, i, call.run)
		exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES (?,?)`, key,
			fmt.Sprintf(`{"source":%q,"observed_at":"","association":"","input_tokens":60,"cached_read_tokens":0,"output_tokens":0}`, call.client))
	}
	seedCodexTreeSource(t, db, "other", "root", "")
	// The rows above are the whole update that they announce.
	exec(inventorySettled)
	return f
}

func statsArgs(args ...string) []string {
	return append([]string{"usage", "stats", "--no-scan"}, args...)
}

func assertTimes(t *testing.T, when, text string, times int, parts ...string) {
	t.Helper()
	text = strings.Join(strings.Fields(text), " ")
	for _, part := range parts {
		if count := strings.Count(text, part); count != times {
			t.Fatalf("%s: %q is there %d times, want %d:\n%s", when, part, count, times, text)
		}
	}
}

func TestUsageStatsOpenCodeText(t *testing.T) {
	f := openCodeStats(t)
	t.Setenv("COLUMNS", "200")
	out := f.ok(statsArgs("--client", "opencode")...)
	if !strings.Contains(out, "≈$0.23") {
		t.Fatalf("no partial cost:\n%s", out)
	}
	assertTimes(t, "one client", out, 1, "provider-a/model-x → catalog-x · 2 calls", "provider-b/model-x (", "⚠ WARNINGS", "! "+workSignalsSentence)
	assertTimes(t, "one client", out, 0, usageWarningWorkSignals, " tools", "WORK KIND", "$0.60", "$0.83", "2026-08-18T")
	if warnings := strings.Index(out, "⚠ WARNINGS"); warnings < strings.Index(out, "provider-a/model-x →") || !strings.HasSuffix(out, "! "+workSignalsSentence+"\n") {
		t.Fatalf("the sentence is not in the section at the end:\n%s", out)
	}

	all := f.ok(statsArgs()...)
	if !strings.Contains(all, "≈$0.83") {
		t.Fatalf("no partial cost:\n%s", all)
	}
	assertTimes(t, "all clients", all, 1, "provider-a/model-x → catalog-x · 2 calls", "provider-b/model-x (", "WORK KIND")
	assertTimes(t, "all clients", all, 0, workSignalsSentence, usageWarningWorkSignals)
	if !strings.Contains(all, "OpenCode") {
		t.Fatalf("OpenCode is not among the clients:\n%s", all)
	}

	for _, args := range [][]string{statsArgs("--client", "opencode", "--model", "model-x", "--activity"), statsArgs("--client", "opencode", "--provider", "provider-a", "--model", "model-x", "--activity")} {
		out, stderr, exit := f.run(append([]string{"--quiet"}, args...)...)
		if exit != 0 || stderr != "" {
			t.Fatalf("%q: exit %d, %s", args, exit, stderr)
		}
		assertTimes(t, "activity", out, 0, "0 tools", "0 completed")
		// The name alone stands for the models of both providers.
		title := "MODEL ACTIVITY · OpenCode"
		if slices.Contains(args, "provider-a") {
			title = "MODEL ACTIVITY · provider-a/model-x"
		}
		assertTimes(t, "activity", out, 1, title, "MODEL ACTIVITY", "Tool activity unavailable for OpenCode.")
	}
	if _, stderr, exit := f.run(statsArgs("--client", "opencode", "--activity")...); exit != 2 || !strings.Contains(stderr, "--model") {
		t.Fatalf("activity without a model: exit %d, %s", exit, stderr)
	}
	for _, width := range []string{"40", "80", "120"} {
		t.Setenv("COLUMNS", width)
		if out := f.ok(statsArgs("--client", "opencode")...); strings.Count(strings.Join(strings.Fields(out), " "), workSignalsSentence) != 1 {
			t.Fatalf("%s columns:\n%s", width, out)
		}
	}
}

func TestUsageStatsOpenCodeJSON(t *testing.T) {
	f := openCodeStats(t)
	envelope := f.json(statsArgs("--client", "opencode")...)
	if envelope.Command != "usage.stats" || envelope.Partial || !slices.Equal(envelope.Warnings, []string{usageWarningWorkSignals}) {
		t.Fatalf("envelope: partial %v, warnings %v", envelope.Partial, envelope.Warnings)
	}
	data := envelope.Data
	if _, listed := data["signals"]; listed || envelope.Selection != nil {
		t.Fatalf("signals of a client that has none: %v for %v", data["signals"], envelope.Selection)
	}
	if path(data, "totals", "tokens") != 230.0 || path(data, "totals", "known_provider_cost") != "0.000000000" || path(data, "totals", "provider_cost") != nil ||
		path(data, "coverage", "priced_events") != 2.0 || path(data, "coverage", "total_events") != 3.0 {
		t.Fatalf("totals %v, coverage %v", data["totals"], data["coverage"])
	}
	identity := func(key string) (identities []string) {
		for _, row := range data[key].([]any) {
			identities = append(identities, fmt.Sprint(path(row, "client"), " ", path(row, "provider_id")))
		}
		return identities
	}
	if mapped, unpriced := identity("mapped_models"), identity("unpriced_models"); !slices.Equal(mapped, []string{"opencode provider-a"}) || !slices.Equal(unpriced, []string{"opencode provider-b"}) {
		t.Fatalf("mapped %v, unpriced %v", mapped, unpriced)
	}
	if models := identity("models"); !slices.Equal(models, []string{"opencode provider-a", "opencode provider-b"}) {
		t.Fatalf("models %v", models)
	}

	all := f.json(statsArgs()...)
	if all.Selection == nil || all.Partial || slices.Contains(all.Warnings, usageWarningWorkSignals) ||
		path(all.Data, "totals", "tokens") != 530.0 || path(all.Data, "totals", "known_provider_cost") != "0.600000000" {
		t.Fatalf("all clients: warnings %v, totals %v, selection %v", all.Warnings, all.Data["totals"], all.Selection)
	}
	for provider, tokens := range map[string]float64{"provider-a": 115, "provider-b": 115, "official": 0, "Provider-A": 0} {
		if got := path(f.json(statsArgs("--client", "opencode", "--provider", provider)...).Data, "totals", "tokens"); got != tokens {
			t.Errorf("--provider %s has %v tokens, want %v", provider, got, tokens)
		}
	}
	// The meaning of a runtime provider of the other clients is unchanged.
	if got := path(f.json(statsArgs("--client", "codex", "--provider", "official")...).Data, "totals", "tokens"); got != 120.0 {
		t.Errorf("codex at official has %v tokens", got)
	}
}

// The reports of the other three clients keep their shape beside OpenCode.
func TestUsageStatsOpenCodeKeepsOtherClients(t *testing.T) {
	f := openCodeStats(t)
	// This synthetic source is no file, and a signals report scans.
	f.core("DELETE FROM usage_source_files WHERE path='fixture-tree/other'")
	f.core(inventorySettled)
	clients := []string{"codex", "claude", "antigravity"}
	with := map[string]any{}
	// A signals report always scans, and a scan makes the stored coverage of the
	// synthetic rows partial. So the stats come first.
	var reports [][]string
	for _, client := range clients {
		reports = append(reports, statsArgs("--client", client))
	}
	for _, client := range clients {
		reports = append(reports, []string{"usage", "signals", "--period", "all", "--client", client})
	}
	reports = append(reports, []string{"usage", "signals", "--period", "all"})
	for _, args := range reports {
		envelope := f.json(args...)
		if envelope.Partial || envelope.Selection == nil || slices.Contains(envelope.Warnings, usageWarningWorkSignals) {
			t.Fatalf("%q: %v, selection %v", args, envelope.Warnings, envelope.Selection)
		}
		with[strings.Join(args, " ")] = envelope.Data
		out := f.ok(args...)
		if strings.Contains(out, "OpenCode") || strings.Contains(out, "provider-a") || !strings.Contains(out, "WORKFLOW") {
			t.Fatalf("%q shows OpenCode, or no signals:\n%s", args, out)
		}
	}
	for _, client := range clients {
		for _, model := range path(with[strings.Join(statsArgs("--client", client), " ")], "models").([]any) {
			if _, listed := model.(map[string]any)["provider_id"]; listed {
				t.Fatalf("%s has a native provider: %v", client, model)
			}
		}
	}
	f.core("DELETE FROM usage_events WHERE client='opencode'")
	f.core("DELETE FROM usage_sessions WHERE client='opencode'")
	for _, args := range reports {
		if without, with := any(f.json(args...).Data), with[strings.Join(args, " ")]; !reflect.DeepEqual(without, with) {
			t.Fatalf("%q changes with OpenCode usage:\n%v\nwithout\n%v", args, with, without)
		}
	}

	_, stderr, exit := f.run("usage", "signals", "--client", "opencode")
	if exit != 2 || !strings.Contains(stderr, "usage signals client must be codex, claude or antigravity") {
		t.Fatalf("signals of OpenCode: exit %d, %s", exit, stderr)
	}
	_, stderr, exit = f.run(statsArgs("--client", "cursor")...)
	if exit != 2 || !strings.Contains(stderr, "usage stats client must be codex, claude, antigravity or opencode") {
		t.Fatalf("stats of another client: exit %d, %s", exit, stderr)
	}
}

func TestUsageSummaryOpenCode(t *testing.T) {
	f := openCodeStats(t)
	t.Setenv("COLUMNS", "200")
	for _, args := range [][]string{{"usage", "summary", "--no-scan"}, {"usage", "summary", "weekly", "--no-scan"}} {
		out := f.ok(args...)
		assertTimes(t, "summary", out, 1, "COST ≈USD 0.83", "provider-a/model-x → catalog-x · 2 calls", "provider-b/model-x (", "OpenCode / provider-a/model-x", "OpenCode / provider-b/model-x")
		envelope := f.json(args...)
		if envelope.Partial || path(envelope.Data, "known_provider_cost") != "0.600000000" || path(envelope.Data, "counts", "events") != 8.0 || path(envelope.Data, "counts", "priced") != 7.0 {
			t.Fatalf("%q: %+v", args, envelope)
		}
		mapped, unpriced := path(envelope.Data, "mapped_models").([]any), path(envelope.Data, "unpriced_models").([]any)
		if len(mapped) != 1 || path(mapped[0], "provider_id") != "provider-a" || len(unpriced) != 1 || path(unpriced[0], "provider_id") != "provider-b" {
			t.Fatalf("%q: mapped %v, unpriced %v", args, mapped, unpriced)
		}
	}
	sessions := f.ok("--format", "json", "usage", "sessions")
	if !strings.Contains(sessions, `"session_id":"session-02"`) || !strings.Contains(sessions, `"client":"opencode"`) {
		t.Fatalf("sessions: %s", sessions)
	}
	if out := f.ok("usage", "sessions"); !strings.Contains(out, "session-02") {
		t.Fatalf("sessions:\n%s", out)
	}
}

// Two Providers list the same model. What is missing on one side must not be
// told of the other, whichever comes first.
func TestUsageStatsOpenCodeMissingPriceKeys(t *testing.T) {
	mapped := func(provider string, missing int64) usage.MappedModel {
		return usage.MappedModel{Client: "opencode", ProviderID: provider, Model: "model-x", ResolvedModel: "catalog-x", Calls: 2, PricedCalls: 2 - missing, RateMissingCalls: missing}
	}
	unpriced := func(provider string, reasons ...string) usage.StatsUnpricedModel {
		return usage.StatsUnpricedModel{Client: "opencode", ProviderID: provider, Model: "model-x", UnmappedReasons: reasons}
	}
	text := func(mappings []usage.MappedModel, models []usage.StatsUnpricedModel) string {
		var lines []string
		for _, field := range mappingSummaryFields(mappings, models) {
			lines = append(lines, field.label+" "+field.value)
		}
		return strings.Join(lines, "\n")
	}
	for _, test := range []struct {
		name     string
		mapped   []usage.MappedModel
		unpriced []usage.StatsUnpricedModel
		want     []string
		refuse   []string
	}{
		{"one side", []usage.MappedModel{mapped("provider-a", 2), mapped("provider-b", 0)}, []usage.StatsUnpricedModel{unpriced("provider-a")},
			[]string{"provider-a/model-x → catalog-x · 2 calls · response fact, per response · no price for catalog-x", "provider-a/model-x (confirmed model has no price)"}, []string{"provider-b/model-x ("}},
		{"different reasons", []usage.MappedModel{mapped("provider-a", 2)}, []usage.StatsUnpricedModel{unpriced("provider-a"), unpriced("provider-b", "model_unresolved")},
			[]string{"provider-a/model-x (confirmed model has no price)", "provider-b/model-x (no price for this model)"}, nil},
		{"no reason", []usage.MappedModel{mapped("provider-a", 2)}, []usage.StatsUnpricedModel{unpriced("provider-b"), unpriced("provider-a")},
			[]string{"provider-a/model-x (confirmed model has no price)", "provider-b/model-x"}, []string{"provider-b/model-x ("}},
	} {
		for _, swapped := range []bool{false, true} {
			mappings, models := slices.Clone(test.mapped), slices.Clone(test.unpriced)
			if swapped {
				slices.Reverse(mappings)
				slices.Reverse(models)
			}
			got := text(mappings, models)
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("%s, swapped %v: no %q in\n%s", test.name, swapped, want, got)
				}
			}
			for _, refuse := range test.refuse {
				if strings.Contains(got, refuse) {
					t.Errorf("%s, swapped %v: %q in\n%s", test.name, swapped, refuse, got)
				}
			}
		}
	}
}
