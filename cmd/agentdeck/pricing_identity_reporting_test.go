package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	reportAlias       = "acme-route-alias"
	reportIntervalID  = "fixture.acme-route-alias.gpt-5.4"
	reportEvidenceURL = "https://example.invalid/fixture-vendor-statement"
	reportFrom        = "2026-08-12T00:00:00Z"
	reportUntil       = "2026-08-18T06:00:00Z"
	reportRangeText   = "2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC"
)

func reportInterval(label, target, from, until string) usage.ModelIdentityInterval {
	return usage.ModelIdentityInterval{
		ID: "fixture." + label + "." + target, EvidenceClass: "scoped_vendor_identity",
		ResolvesTo: target, Provider: "openai", From: from, To: until,
		Scope: &usage.ModelIdentityScope{Endpoint: "official", IncludeChannels: []string{"api_key"}},
		Sources: []usage.ModelIdentitySource{{
			URL: reportEvidenceURL, Revision: "fixture", VerifiedOn: "2026-08-18", Kind: "vendor_dated",
			Quote: "synthetic evidence for the model, time and route",
		}},
	}
}

func withReportIdentity(t *testing.T, label string, intervals ...usage.ModelIdentityInterval) {
	t.Helper()
	table, err := usage.CurrentModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	table.Digest = ""
	table.Entries = append(table.Entries, usage.ModelIdentityEntry{
		ID: "fixture." + label, Client: "codex", Label: label, State: "display_name",
		Intervals: intervals, Sources: []usage.ModelIdentitySource{}, PublicStatements: []usage.ModelIdentityStatement{},
	})
	usage.InjectModelIdentitiesForTest(t, mustJSON(t, table))
}

// Every command uses the same private database and a transport that rejects
// requests. The assertions belong to the individual command entry points.
type identityReportCLI struct {
	*priceSeed
	calls *int
}

func newIdentityReportCLI(t *testing.T, clock string) identityReportCLI {
	t.Helper()
	useCommandClock(t, clock)
	useUTCDisplayClock(t)
	t.Setenv("COLUMNS", "260")
	t.Setenv("NO_COLOR", "1")
	home := t.TempDir()
	previous := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = previous })

	seed := newPriceSeed(t).at(clock)
	if err := seed.service.ImportBundledCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	seed.exec(`INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact) VALUES
		(801,'codex','official','1','2026-08-12T00:00:00Z','2027-01-03T00:00:00Z',1),
		(802,'codex','relay-fixture','1','2026-08-12T00:00:00Z','2027-01-03T00:00:00Z',1)`)
	return identityReportCLI{priceSeed: seed, calls: refuseNetwork(t)}
}

func (f identityReportCLI) run(t *testing.T, format string, args ...string) []byte {
	t.Helper()
	var out, stderr bytes.Buffer
	before := *f.calls
	argv := append([]string{"--state-dir", f.state, "--format", format}, args...)
	exit := execute(argv, bytes.NewReader(nil), &out, &stderr)
	if exit != 0 || *f.calls != before {
		t.Fatalf("%q: exit=%d HTTP calls=%d stdout=%q stderr=%q", args, exit, *f.calls-before, out.String(), stderr.String())
	}
	if format == "text" && bytes.Contains(out.Bytes(), []byte("\x1b[")) {
		t.Fatalf("%q emitted ANSI escapes under NO_COLOR", args)
	}
	return out.Bytes()
}

func (f identityReportCLI) addCodexCall(t *testing.T, id, at, model, channel, actual string, run int) {
	t.Helper()
	var runID any
	if run != 0 {
		runID = run
	}
	f.exec(`INSERT OR IGNORE INTO usage_sessions(client,session_id,first_at,last_at) VALUES ('codex',?,?,?)`, id, at, at)
	f.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset,run_id)
		VALUES (?,'codex',?,?,?,?,10000,8000,500,'fixture',0,?)`, id+at, id, id+at, at, model, runID)
	input, cached, output := int64(10000), int64(8000), int64(500)
	facts := usage.RequestFacts{Source: "codex_jsonl", ObservedAt: at, Association: "last_usage_matches_admitted_counts",
		InputTokens: &input, CachedReadTokens: &cached, OutputTokens: &output, ExecutedTier: "standard",
		Pricing: &usage.RequestPricingEvidence{Channel: channel, ActualModel: actual, RequestedTier: "standard"}}
	f.exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES (?,?)`, id+at, string(mustJSON(t, facts)))
}

func (f identityReportCLI) indexSession(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	index, err := store.OpenSessions(ctx, f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := session.ReplaceDocuments(ctx, index.DB, "codex", id, []session.Document{{
		Client: "codex", SessionID: id, Kind: "user_prompt", Text: "Synthetic pricing invocation",
	}}); err != nil {
		t.Fatal(err)
	}
	seedCodexTreeSource(t, f.db, id, "root", "")
}

func identityJSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, raw)
	}
	return value
}

func assertReportJSON(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %s\nwant %s", mustJSON(t, got), mustJSON(t, want))
	}
}

func TestIdentityReportingSessionAndViewer(t *testing.T) {
	f := newIdentityReportCLI(t, "2026-10-07T12:00:00Z")
	const (
		official    = 801
		relay       = 802
		routeDenied = "Display name · the interval at this time covers the official API key route; this call: "
	)
	for _, tc := range []struct {
		name, at, model, channel, actual, intervalTarget string
		run                                              int
		state, detail, endpoint, pricedModel, phrase     string
		covered, rateMissing                             bool
		billing, plan                                    string
	}{
		{name: "mapped", at: "2026-08-18T02:00:00Z", model: reportAlias, channel: "api_key", run: official,
			state: "confirmed_alias", endpoint: "official", pricedModel: "gpt-5.4", covered: true,
			phrase: "Confirmed alias · acme-route-alias → gpt-5.4 · official API key route · " + reportRangeText},
		{name: "outside", at: reportUntil, model: reportAlias, channel: "api_key", run: official,
			state: "display_name", detail: "outside_interval", endpoint: "official",
			phrase: "Display name · no confirmed interval for acme-route-alias covers this time"},
		{name: "auto-review", at: "2026-08-18T08:00:00Z", model: "codex-auto-review", channel: "api_key", run: official,
			state: "display_name", detail: "no_interval", endpoint: "official",
			phrase: "Display name · no source confirms the model behind codex-auto-review"},
		{name: "api-key-unproven", model: reportAlias, channel: "api_key", state: "display_name", detail: "route_not_covered", covered: true,
			phrase: routeDenied + "API key, route not proven official (unattributed)", billing: "Official API key · Unattributed attribution", plan: "Metered"},
		{name: "third-party", model: reportAlias, run: relay, state: "display_name", detail: "route_not_covered", endpoint: "third_party", covered: true,
			phrase: routeDenied + "third-party route", billing: "Third-party route · Exact attribution", plan: "Metered"},
		{name: "unknown-route", model: reportAlias, state: "display_name", detail: "route_not_covered", covered: true,
			phrase: routeDenied + "route not proven official (unattributed)", billing: "Unverified · Unattributed attribution", plan: "Unknown"},
		{name: "subscription-out-of-scope", model: reportAlias, channel: "personal_subscription", run: official,
			state: "display_name", detail: "route_not_covered", endpoint: "official", covered: true,
			phrase: routeDenied + "official personal subscription route", billing: "Personal subscription · Exact attribution", plan: "Included"},
		{name: "official-no-credential", model: reportAlias, run: official,
			state: "display_name", detail: "route_not_covered", endpoint: "official", covered: true,
			phrase: routeDenied + "official endpoint, credential not proven (exact)", billing: "Personal subscription · Exact attribution", plan: "Included"},
		{name: "no-rate", at: "2026-08-18T04:00:00Z", model: reportAlias, channel: "api_key", run: official,
			intervalTarget: "fixture-unlisted-model", state: "confirmed_alias", endpoint: "official", pricedModel: "fixture-unlisted-model", covered: true, rateMissing: true,
			phrase: "Confirmed alias · acme-route-alias → fixture-unlisted-model · official API key route · " + reportRangeText + " · no price for fixture-unlisted-model"},
		{name: "unknown-label", at: "2026-08-18T04:30:00Z", model: "fixture-mystery-model", channel: "api_key", run: official},
		{name: "client-named", at: "2026-08-18T09:00:00Z", model: "gpt-5.4", pricedModel: "gpt-5.4"},
		{name: "response-fact", at: "2026-08-18T10:00:00Z", model: reportAlias, channel: "api_key", run: official,
			actual: "gpt-5.4", state: "response_fact", endpoint: "official", pricedModel: "gpt-5.4",
			phrase: "Response fact · acme-route-alias → gpt-5.4 · this response only"},
		{name: "response-fact-no-rate", at: "2026-08-18T10:30:00Z", model: reportAlias, channel: "api_key", run: official,
			actual: "fixture-unlisted-model", state: "response_fact", endpoint: "official", pricedModel: "fixture-unlisted-model", rateMissing: true,
			phrase: "Response fact · acme-route-alias → fixture-unlisted-model · this response only · no price for fixture-unlisted-model"},
		{name: "free-response-fact", at: "2026-10-07T00:00:00Z", model: "codex-auto-review", channel: "personal_subscription", run: official,
			actual: "gpt-5.4", pricedModel: "gpt-5.4", billing: "Personal subscription · Exact attribution",
			plan: "Auto-review · No extra charge · No quota used · openai.codex.guardian.free.2026-10-06"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := tc.at
			if at == "" {
				at = "2026-08-18T03:00:00Z"
			}
			target := tc.intervalTarget
			if target == "" {
				target = "gpt-5.4"
			}
			interval := reportInterval(reportAlias, target, reportFrom, reportUntil)
			withReportIdentity(t, reportAlias, interval)
			f.addCodexCall(t, tc.name, at, tc.model, tc.channel, tc.actual, tc.run)
			f.indexSession(t, tc.name)
			args := []string{"session", "show", tc.name, "--client", "codex", "--tokens"}
			raw := f.run(t, "json", args...)
			var wire struct {
				Data struct {
					Invocations []struct{ Pricing map[string]any }
				}
			}
			if err := json.Unmarshal(raw, &wire); err != nil || len(wire.Data.Invocations) != 1 {
				t.Fatalf("want one invocation: %v\n%s", err, raw)
			}
			price := wire.Data.Invocations[0].Pricing
			assertReportJSON(t, price["observed_model"], tc.model)
			if tc.pricedModel != "" {
				assertReportJSON(t, price["priced_model"], tc.pricedModel)
			}
			got, hasResolution := price["model_resolution"]
			if hasResolution != (tc.state != "") {
				t.Fatalf("unexpected model_resolution presence: %s", raw)
			}
			evidence := ""
			if hasResolution {
				attribution := "unattributed"
				if tc.run != 0 {
					attribution = "exact"
				}
				nullable := func(value string) any {
					if value == "" {
						return nil
					}
					return value
				}
				want := map[string]any{
					"state": tc.state, "evidence_class": "unverifiable", "observed_model": tc.model,
					"resolved_model": nullable(tc.pricedModel), "rule_id": nil,
					"effective_from": nil, "effective_until": nil,
					"route": map[string]any{"endpoint": nullable(tc.endpoint), "channel": nullable(tc.channel), "attribution": attribution},
				}
				if tc.state == "confirmed_alias" {
					want["evidence_class"], want["effective_from"], want["effective_until"] = "scoped_vendor_identity", reportFrom, reportUntil
				}
				if tc.state == "response_fact" {
					want["evidence_class"] = "response_fact"
				}
				if tc.state != "display_name" {
					want["rate_missing"] = tc.rateMissing
				} else {
					want["unproven_detail"] = tc.detail
					if value, present := price["priced_model"]; !present || value != nil {
						t.Fatalf("unproven model should have null priced_model: %s", raw)
					}
				}
				if tc.covered {
					want["rule_id"] = interval.ID
					want["scope"] = map[string]any{"endpoint": "official", "include_channels": []any{"api_key"}}
					want["sources"] = []any{map[string]any{"url": reportEvidenceURL, "revision": "fixture", "verified_on": "2026-08-18", "kind": "vendor_dated"}}
					evidence = interval.ID + " · " + reportEvidenceURL
				}
				if tc.name == "auto-review" {
					table, err := usage.CurrentModelIdentities()
					if err != nil {
						t.Fatal(err)
					}
					entry := slices.IndexFunc(table.Entries, func(entry usage.ModelIdentityEntry) bool { return entry.Label == tc.model })
					if entry < 0 {
						t.Fatalf("fixture identity table does not contain %q", tc.model)
					}
					want["public_statements"] = identityJSON(t, mustJSON(t, map[string]any{"statements": table.Entries[entry].PublicStatements}))["statements"]
				}
				assertReportJSON(t, got, want)
			}

			text := string(f.run(t, "text", args...))
			const mappingLabel = "  MODEL MAPPING     "
			mappingLine := mappingLabel + tc.phrase + "\n"
			if evidence != "" {
				mappingLine += "                    " + evidence + "\n"
			}
			if tc.phrase == "" {
				if strings.Contains(text, mappingLabel) {
					t.Fatalf("unexpected mapping in %s", text)
				}
			} else if !strings.Contains(text, mappingLine) {
				t.Fatalf("missing model mapping %q in:\n%s", mappingLine, text)
			}
			if tc.state == "confirmed_alias" {
				line := "  PRICE RULE        " + evidence + "\n"
				if !strings.Contains(text, line) {
					t.Fatalf("missing price rule %q in:\n%s", line, text)
				}
				assertReportJSON(t, price["sources"], []any{map[string]any{"rule_id": interval.ID, "source_url": reportEvidenceURL}})
			}
			for label, value := range map[string]string{"BILLING PATH": tc.billing, "PLAN STATUS": tc.plan} {
				want := fmt.Sprintf("  %-18s%s\n", label, value)
				if value != "" && !strings.Contains(text, want) {
					t.Fatalf("missing %q in:\n%s", want, text)
				}
			}
			if tc.name == "free-response-fact" && !strings.Contains(text, "  COST              USD 0.00\n") {
				t.Fatalf("free activity lost its cost: %s", text)
			}

			t.Setenv("COLUMNS", "48")
			narrow := string(f.run(t, "text", args...))
			assertUsageStatsWidth(t, narrow, 48)
			if tc.phrase != "" && !strings.Contains(withoutReportWhitespace(narrow), withoutReportWhitespace("MODEL MAPPING"+tc.phrase+evidence)) {
				t.Fatalf("narrow detail lost mapping text:\n%s", narrow)
			}

			if tc.name == "mapped" || tc.name == "official-no-credential" {
				load := newSessionViewerLoad(context.Background(), f.db, session.Metadata{Client: "codex", SessionID: tc.name}, f.service)
				before := *f.calls
				page, err := load(context.Background(), viewerTokens, 1, sessionViewerPageLimit)
				if err != nil || page.Partial != (tc.state != "confirmed_alias") || len(page.Rows) != 1 || *f.calls != before {
					t.Fatalf("TOKENS page=%+v HTTP calls=%d err=%v", page, *f.calls-before, err)
				}
				var gotMapping, gotEvidence, gotRule string
				for _, field := range page.Rows[0].Detail.fields {
					switch field.label {
					case "MODEL MAPPING":
						gotMapping, gotEvidence = field.value, field.continuation
					case "PRICE RULE":
						gotRule = field.value
					}
				}
				wantRule := ""
				if tc.state == "confirmed_alias" {
					wantRule = evidence
				}
				if gotMapping != tc.phrase || gotEvidence != evidence || gotRule != wantRule {
					t.Fatalf("TOKENS detail mismatch: mapping=%q evidence=%q rule=%q", gotMapping, gotEvidence, gotRule)
				}
				plain := strings.Join(sessionViewerDetail(page.Rows[0], 48, usageTextPrimitives{}), "\n")
				assertUsageStatsWidth(t, plain, 48)
				if strings.Contains(plain, "\x1b[") || !strings.Contains(withoutReportWhitespace(plain), withoutReportWhitespace("MODEL MAPPING"+tc.phrase+evidence)) {
					t.Fatalf("narrow TOKENS detail lost mapping or color contract:\n%s", plain)
				}
			}
		})
	}
}

func withoutReportWhitespace(text string) string {
	return strings.Join(strings.Fields(text), "")
}

func TestIdentityReportingPriceListAndStatus(t *testing.T) {
	f := newIdentityReportCLI(t, "2026-08-18T12:00:00Z")
	table, err := usage.CurrentModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	const label = "codex-auto-review"
	list := identityJSON(t, f.run(t, "json", "price", "list", label))
	assertReportJSON(t, list["data"], []any{})
	expected := identityJSON(t, []byte(`{"identities":[{
		"id":"openai.codex.auto-review","client":"codex","label":"codex-auto-review","state":"display_name","used_for_pricing":false,
		"intervals":[],"public_statements":[
			{"publisher":"OpenAI","url":"https://openai.com/safety-alignment/auto-review/","published_on":"2026-04-30","verified_on":"2026-12-08","quote":"Auto-review uses GPT-5.4 Thinking (low reasoning)."},
			{"publisher":"OpenAI","url":"https://x.com/OpenAI/status/2082878180478910571","published_on":"2026-07-30","verified_on":"2026-12-08","quote":"We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna."}
		]}]}`))
	assertReportJSON(t, list["identities"], expected["identities"])
	const publicNotes = `codex-auto-review · Display name · no confirmed model, not priced
  Public statements (not used for pricing):
    OpenAI 2026-04-30 · "Auto-review uses GPT-5.4 Thinking (low reasoning)." · https://openai.com/safety-alignment/auto-review/
    OpenAI 2026-07-30 · "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna." · https://x.com/OpenAI/status/2082878180478910571
  No price rows match codex-auto-review.
`
	if got := string(f.run(t, "text", "price", "list", label)); got != publicNotes {
		t.Fatalf("price list identity notes = %q, want %q", got, publicNotes)
	}

	status := identityJSON(t, f.run(t, "json", "price", "status"))
	data, ok := status["data"].(map[string]any)
	if !ok {
		t.Fatalf("price.status data must be an object: %v", status["data"])
	}
	assertReportJSON(t, data["model_identities"], map[string]any{
		"schema_version": float64(1), "sha256": table.Digest,
		"entries": float64(1), "intervals": float64(0), "unpriced_targets": float64(0),
	})
	if _, exists := status["model_identities"]; exists {
		t.Fatal("identity summary belongs in price.status data")
	}
	statusText := string(f.run(t, "text", "price", "status"))
	statusLines := strings.Split(statusText, "\n")
	wantStatus := "model identities · 1 entry · 0 confirmed intervals · 0 targets without a price · " + table.Digest
	index := slices.Index(statusLines, wantStatus)
	if index < 1 || !strings.Contains(statusLines[index-1], " tariff rules · ") {
		t.Fatalf("identity summary did not follow the tariff summary:\n%s", statusText)
	}

	t.Run("confirmed and missing targets", func(t *testing.T) {
		known := reportInterval(reportAlias, "gpt-5.4", reportFrom, reportUntil)
		missing := reportInterval("fixture-missing", "fixture-unlisted-model", reportFrom, reportUntil)
		table.Digest = ""
		for _, interval := range []usage.ModelIdentityInterval{known, missing} {
			label := reportAlias
			if interval.ID == missing.ID {
				label = "fixture-missing"
			}
			table.Entries = append(table.Entries, usage.ModelIdentityEntry{ID: "fixture." + label, Client: "codex", Label: label,
				State: "display_name", Intervals: []usage.ModelIdentityInterval{interval}, Sources: []usage.ModelIdentitySource{}, PublicStatements: []usage.ModelIdentityStatement{}})
		}
		usage.InjectModelIdentitiesForTest(t, mustJSON(t, table))
		for _, date := range [][]string{nil, {"--at", "2026-08-17"}, {"--at", "2026-08-17T01:00:00Z"}} {
			direct := identityJSON(t, f.run(t, "json", append([]string{"price", "list", "gpt-5.4"}, date...)...))
			alias := identityJSON(t, f.run(t, "json", append([]string{"price", "list", reportAlias}, date...)...))
			if rows, ok := direct["data"].([]any); !ok || len(rows) == 0 {
				t.Fatalf("direct target prices = %v", direct["data"])
			}
			assertReportJSON(t, alias["data"], direct["data"])
			if _, exists := direct["identities"]; exists {
				t.Fatalf("direct target got identity notes: %v", direct["identities"])
			}
			assertReportJSON(t, alias["identities"], []any{map[string]any{
				"id": "fixture.acme-route-alias", "client": "codex", "label": reportAlias, "state": "display_name",
				"used_for_pricing": true, "public_statements": []any{}, "intervals": []any{map[string]any{
					"id": reportIntervalID, "resolves_to": "gpt-5.4", "target_priced": true,
					"effective_from": reportFrom, "effective_until": reportUntil,
					"scope":   map[string]any{"endpoint": "official", "include_channels": []any{"api_key"}},
					"sources": []any{map[string]any{"url": reportEvidenceURL, "revision": "fixture", "verified_on": "2026-08-18", "kind": "vendor_dated"}},
				}},
			}})
		}
		targetText := string(f.run(t, "text", "price", "list", "gpt-5.4"))
		want := targetText + "acme-route-alias · Display name · 1 confirmed interval\n" +
			"  → gpt-5.4 · official API key route · " + reportRangeText + " · " + reportIntervalID + " · " + reportEvidenceURL + "\n"
		if got := string(f.run(t, "text", "price", "list", reportAlias)); got != want {
			t.Fatalf("confirmed identity text = %q, want %q", got, want)
		}
		unpriced := identityJSON(t, f.run(t, "json", "price", "list", "fixture-missing"))
		assertReportJSON(t, unpriced["data"], []any{})
		note := unpriced["identities"].([]any)[0].(map[string]any)
		assertReportJSON(t, note["intervals"].([]any)[0].(map[string]any)["target_priced"], false)
		all := identityJSON(t, f.run(t, "json", "price", "list"))
		if _, exists := all["identities"]; exists {
			t.Fatalf("unfiltered price list contains identity notes: %v", all["identities"])
		}
		if rows, ok := all["data"].([]any); !ok || len(rows) == 0 {
			t.Fatalf("unfiltered price rows = %T", all["data"])
		}
		status := identityJSON(t, f.run(t, "json", "price", "status"))
		identity := status["data"].(map[string]any)["model_identities"].(map[string]any)
		assertReportJSON(t, identity["entries"], float64(3))
		assertReportJSON(t, identity["intervals"], float64(2))
		assertReportJSON(t, identity["unpriced_targets"], float64(1))
	})
}

func assertIdentityReports(t *testing.T, f identityReportCLI, date string, wantDTO string, mappings ...priceTextField) {
	t.Helper()
	want := identityJSON(t, []byte(wantDTO))
	for _, command := range []string{"stats", "summary"} {
		args := []string{"usage", command, "--no-scan"}
		labelWidth := 24
		if command == "stats" {
			args = append(args, "--from", date, "--to", date)
			labelWidth = 8
		}
		envelope := identityJSON(t, f.run(t, "json", args...))
		report, ok := envelope["data"].(map[string]any)
		if !ok {
			t.Fatalf("%s report has unexpected data type %T", command, envelope["data"])
		}
		for _, key := range []string{"mapped_models", "unpriced_models"} {
			assertReportJSON(t, report[key], want[key])
		}
		var expected strings.Builder
		for _, field := range mappings {
			fmt.Fprintf(&expected, "%-*s %s\n", labelWidth, field.label, field.value)
		}
		text := string(f.run(t, "text", args...))
		if !strings.Contains(text, expected.String()) {
			t.Fatalf("%s report missing exact identity lines %q:\n%s", command, expected.String(), text)
		}
		if command == "summary" && !strings.HasPrefix(strings.Split(text, expected.String())[1], "EVENTS ") {
			t.Fatalf("summary identity lines are out of order:\n%s", text)
		}
		t.Run(command+" narrow", func(t *testing.T) {
			t.Setenv("COLUMNS", "48")
			narrow := string(f.run(t, "text", args...))
			if command == "stats" && strings.HasPrefix(narrow, "Scope: ") {
				// Scope metadata is prepended by the envelope, outside the report layout.
				_, narrow, _ = strings.Cut(narrow, "\n")
			}
			assertUsageStatsWidth(t, narrow, 48)
			if !strings.Contains(withoutReportWhitespace(narrow), withoutReportWhitespace(expected.String())) {
				t.Fatalf("%s report lost narrow identity text:\n%s", command, narrow)
			}
		})
	}
}

func TestIdentityReportingSharedCoverage(t *testing.T) {
	t.Run("same-day split and partial rate", func(t *testing.T) {
		f := newIdentityReportCLI(t, "2027-01-02T12:00:00Z")
		first := reportInterval("split-alias", "gpt-5.4", "2027-01-02T00:00:00Z", "2027-01-02T09:00:00Z")
		second := reportInterval("split-alias", "fixture-late-model", "2027-01-02T09:00:00Z", "2027-01-09T00:00:00Z")
		withReportIdentity(t, "split-alias", second, first)
		err := f.service.ImportOfficialCatalog(context.Background(), []byte(`{
			"catalog_version":"fixture-price-late", "schema_version":1, "currency":"USD", "models":{
				"fixture-late-model":{"provider":"openai", "effective_from":"2027-01-02T10:00:00Z",
					"prices_per_million":{"input":"1", "cache_read":"0.1", "output":"4"}}
			}}`), "https://developers.openai.com/api/docs/pricing")
		if err != nil {
			t.Fatal(err)
		}
		f.addCodexCall(t, "split", "2027-01-02T02:00:00Z", "split-alias", "api_key", "", 801)
		f.addCodexCall(t, "split", "2027-01-02T09:30:00Z", "split-alias", "api_key", "", 801)
		f.addCodexCall(t, "split", "2027-01-02T11:00:00Z", "split-alias", "api_key", "", 801)
		f.addCodexCall(t, "split", "2027-01-02T11:30:00Z", "split-alias", "api_key", "", 0)
		assertIdentityReports(t, f, "2027-01-02", `{
			"mapped_models":[
				{"client":"codex","model":"split-alias","evidence_class":"scoped_vendor_identity","resolved_model":"gpt-5.4",
				 "rule_id":"fixture.split-alias.gpt-5.4","effective_from":"2027-01-02T00:00:00Z","effective_until":"2027-01-02T09:00:00Z",
				 "scope":{"endpoint":"official","include_channels":["api_key"]},"calls":1,"priced_calls":1,"rate_missing_calls":0},
				{"client":"codex","model":"split-alias","evidence_class":"scoped_vendor_identity","resolved_model":"fixture-late-model",
				 "rule_id":"fixture.split-alias.fixture-late-model","effective_from":"2027-01-02T09:00:00Z","effective_until":"2027-01-09T00:00:00Z",
				 "scope":{"endpoint":"official","include_channels":["api_key"]},"calls":2,"priced_calls":1,"rate_missing_calls":1}],
			"unpriced_models":[{"client":"codex","model":"split-alias","missing_components":["model_mapping_unproven","model_unresolved"],
			 "unmapped_unpriced_calls":1,"unmapped_reasons":["model_mapping_unproven"]}]
		}`,
			priceTextField{"MAPPED", "split-alias → gpt-5.4 · 1 call · official API key route · 2027-01-02 00:00:00 UTC to 2027-01-02 09:00:00 UTC · fixture.split-alias.gpt-5.4"},
			priceTextField{"MAPPED", "split-alias → fixture-late-model · 2 calls · official API key route · 2027-01-02 09:00:00 UTC to 2027-01-09 00:00:00 UTC · fixture.split-alias.fixture-late-model · 1 without a price for fixture-late-model"},
			priceTextField{"UNPRICED", "split-alias (model not confirmed)"})
	})
	t.Run("response fact and unknown label", func(t *testing.T) {
		f := newIdentityReportCLI(t, "2026-08-18T12:00:00Z")
		withReportIdentity(t, reportAlias, reportInterval(reportAlias, "gpt-5.4", reportFrom, reportUntil))
		f.addCodexCall(t, "response", "2026-08-18T10:30:00Z", reportAlias, "api_key", "fixture-unlisted-model", 801)
		f.addCodexCall(t, "response", "2026-08-18T11:00:00Z", "fixture-mystery-model", "api_key", "", 801)
		assertIdentityReports(t, f, "2026-08-18", `{
			"mapped_models":[{"client":"codex","model":"acme-route-alias","evidence_class":"response_fact","resolved_model":"fixture-unlisted-model",
			 "rule_id":null,"effective_from":null,"effective_until":null,"scope":null,"calls":1,"priced_calls":0,"rate_missing_calls":1}],
			"unpriced_models":[
				{"client":"codex","model":"acme-route-alias","missing_components":["model_unresolved"],"unmapped_unpriced_calls":0,"unmapped_reasons":[]},
				{"client":"codex","model":"fixture-mystery-model","missing_components":["model_unresolved"],"unmapped_unpriced_calls":1,"unmapped_reasons":["model_unresolved"]}]
		}`,
			priceTextField{"MAPPED", "acme-route-alias → fixture-unlisted-model · 1 call · response fact, per response · no price for fixture-unlisted-model"},
			priceTextField{"UNPRICED", "acme-route-alias (confirmed model has no price), fixture-mystery-model (no price for this model)"})
	})
	t.Run("PR122 empty model", func(t *testing.T) {
		f := newIdentityReportCLI(t, "2026-08-18T12:00:00Z")
		f.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,output_tokens,source_path,source_offset)
			VALUES ('blank','antigravity','fixture-session','blank','2026-08-18T01:00:00Z','',1,'fixture',0)`)
		// A stored invocation without a model keeps the catalog evaluator's
		// legacy component reason. The PR122 renderer fixture supplies output
		// explicitly and is checked by the companion text/JSON test.
		assertIdentityReports(t, f, "2026-08-18", `{
			"mapped_models":[],
			"unpriced_models":[{"client":"antigravity","model":"","missing_components":["model_unresolved"],"unmapped_unpriced_calls":1,"unmapped_reasons":[]}]
		}`, priceTextField{"UNPRICED", "(no model)"})

		var wire struct{ Data doctor.Report }
		if raw := f.run(t, "json", "doctor", "--full"); json.Unmarshal(raw, &wire) != nil {
			t.Fatalf("invalid doctor report: %s", raw)
		}
		checks := map[string]doctor.Check{}
		for _, check := range wire.Data.Checks {
			checks[check.Name] = check
		}
		missing, blank := checks["unpriced_models"], checks["model_not_recorded"]
		if missing.Status != "ok" || missing.Count != 0 || missing.Code != "" ||
			blank.Status != "ok" || blank.Code != "model_not_recorded" || blank.Count != 1 {
			t.Fatalf("PR122 diagnostics unpriced=%+v no-model=%+v", missing, blank)
		}
		text := string(f.run(t, "text", "doctor", "--full"))
		if !strings.Contains(text, "unpriced_models: ok\nmodel_not_recorded: ok (model_not_recorded; count=1)\n") {
			t.Fatalf("PR122 diagnostics text:\n%s", text)
		}
	})
}

func TestIdentityReportingPR122RendererFixture(t *testing.T) {
	row := usage.StatsUnpricedModel{Client: "antigravity", Model: "", Components: []string{"output"}, UnmappedUnpricedCalls: 1, UnmappedReasons: []string{}}
	rows := []usage.StatsUnpricedModel{row}
	stats := usageStatsTextFixture()
	stats.MappedModels, stats.UnpricedModels = []usage.MappedModel{}, rows
	summary := usage.Summary{Pricing: &usage.PricingReport{}, MappedModels: []usage.MappedModel{}, UnpricedModels: rows,
		Counts: map[string]int64{"events": 1},
		Models: []usage.ModelCoverage{{Client: "antigravity", Model: "", Events: 1, UnpricedEvents: 1}}}
	for _, report := range []struct {
		name string
		data any
		want []string
	}{
		{"usage.stats", stats, []string{"Antigravity/(no model) · output", "UNPRICED (no model)"}},
		{"usage.summary", summary, []string{"UNPRICED                 (no model)\nEVENTS "}},
	} {
		t.Run(report.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := writeUsageEnvelope(&out, "json", report.name, report.data, false, nil, false, usageTextRenderOptions{}); err != nil {
				t.Fatal(err)
			}
			data := identityJSON(t, out.Bytes())["data"].(map[string]any)
			assertReportJSON(t, data["mapped_models"], []any{})
			assertReportJSON(t, data["unpriced_models"], []any{map[string]any{
				"client": "antigravity", "model": "", "missing_components": []any{"output"},
				"unmapped_unpriced_calls": float64(1), "unmapped_reasons": []any{},
			}})
			for _, width := range []int{48, 100} {
				out.Reset()
				if err := writeUsageEnvelope(&out, "text", report.name, report.data, false, nil, false, usageTextRenderOptions{width: width}); err != nil {
					t.Fatal(err)
				}
				text := out.String()
				assertUsageStatsWidth(t, text, width)
				if report.name == "usage.summary" && width == 100 && !strings.Contains(text, "Antigravity / (no model) ") {
					t.Fatalf("legacy summary model row lost its label:\n%s", text)
				}
				for _, line := range report.want {
					if !strings.Contains(text, line) {
						t.Fatalf("%d-column output missing %q:\n%s", width, line, text)
					}
				}
			}
		})
	}
}

func TestIdentityReportingMappedRowsSanitizeTerminalControls(t *testing.T) {
	mapped := []usage.MappedModel{{
		Model: "alias\x1b[31m", ResolvedModel: "target\x1b]0;x\x07",
		EvidenceClass: "response_fact", Calls: 1, PricedCalls: 1,
	}}
	stats := usageStatsTextFixture()
	stats.Totals.Pricing = &usage.PricingReport{}
	stats.MappedModels = mapped
	summary := usage.Summary{Pricing: &usage.PricingReport{}, MappedModels: mapped}
	for _, report := range []struct {
		name string
		data any
	}{
		{"usage.stats", stats},
		{"usage.summary", summary},
	} {
		t.Run(report.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := writeUsageEnvelope(&out, "text", report.name, report.data, false, nil, false, usageTextRenderOptions{width: 100}); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			if !strings.Contains(text, "MAPPED") || !strings.Contains(text, "alias") || !strings.Contains(text, "target") {
				t.Fatalf("missing model mapping in %q", text)
			}
			if strings.ContainsAny(text, "\x1b\x07") {
				t.Fatalf("mapping leaked terminal control bytes in %q", text)
			}
		})
	}
}

func TestIdentityReportingEmptyAndLegacyCoverage(t *testing.T) {
	mapped := []usage.MappedModel{{Model: "alias", ResolvedModel: "known", EvidenceClass: "response_fact", Calls: 1, PricedCalls: 1}}
	identityLine := "alias → known · 1 call · response fact, per response"
	const width = 100
	for _, groups := range [][]usage.MappedModel{nil, mapped} {
		for _, pricing := range []*usage.PricingReport{nil, {}} {
			report := usageStatsTextFixture()
			report.Totals.Pricing = pricing
			report.UnpricedModels = nil
			report.MappedModels = groups
			var out bytes.Buffer
			if err := renderUsageStatsWithOptions(&out, report, usageTextRenderOptions{width: width}); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			legacy := pricing == nil
			if strings.Contains(text, "No unpriced models in this range.") != legacy ||
				strings.Contains(text, "\nMAPPED   "+identityLine+"\n") != (len(groups) != 0) ||
				strings.Count(text, "\nUNPRICED ") != map[bool]int{true: 1, false: 0}[legacy] {
				t.Fatalf("empty stats coverage legacy=%t groups=%v:\n%s", legacy, groups, text)
			}
		}
		var out bytes.Buffer
		if err := renderUsageFamilySummary(&out, usage.Summary{Pricing: &usage.PricingReport{}, MappedModels: groups}, usageTextRenderOptions{width: width}); err != nil {
			t.Fatal(err)
		}
		if text := out.String(); strings.Contains(text, "\nUNPRICED ") ||
			strings.Contains(text, "\nMAPPED                   "+identityLine+"\n") != (len(groups) != 0) {
			t.Fatalf("empty summary coverage groups=%v:\n%s", groups, text)
		}
	}

	legacy := usage.Summary{Unpriced: []string{"output"}}
	var base, enriched bytes.Buffer
	if err := renderUsageFamilySummary(&base, legacy, usageTextRenderOptions{width: width}); err != nil {
		t.Fatal(err)
	}
	legacy.MappedModels, legacy.UnpricedModels = mapped, []usage.StatsUnpricedModel{{Model: "old"}}
	if err := renderUsageFamilySummary(&enriched, legacy, usageTextRenderOptions{width: width}); err != nil {
		t.Fatal(err)
	}
	if enriched.String() != base.String() {
		t.Fatalf("identity fields changed the legacy summary:\n%s", enriched.String())
	}
}

func TestIdentityReportingUsageStatsTopHelp(t *testing.T) {
	f := newIdentityReportCLI(t, "2026-08-18T12:00:00Z")
	const want = "Text-list cap for MODELS/PROVIDERS/UNPRICED MODELS/per-model CACHE/cache sessions: unset keeps each section's default cap, 0 shows every row, N overrides the cap to N. TREND, CLIENTS and the UNPRICED line are unaffected; --format json always has every row."
	text := string(f.run(t, "text", "usage", "stats", "--help"))
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if rest, found := strings.CutPrefix(trimmed, "--top int"); found {
			if strings.TrimSpace(rest) != want {
				t.Fatalf("--top help = %q, want %q", strings.TrimSpace(rest), want)
			}
			return
		}
	}
	t.Fatalf("--top flag missing in help:\n%s", text)
}
