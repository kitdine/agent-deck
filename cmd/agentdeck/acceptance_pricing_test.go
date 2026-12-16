//go:build pricingacceptance

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestPricingAcceptanceIdentityFixtures(t *testing.T) {
	if fixture := os.Getenv("AGENTDECK_TEST_PRICING_FIXTURE"); fixture != "" {
		home := os.Getenv("AGENTDECK_TEST_PRICING_HOME")
		t.Setenv("HOME", home) // TestMain supplies a different temporary home.
		prohibitAcceptanceNetwork(t)
		if _, err := processInstallationResolver(); err != nil {
			t.Fatalf("acceptance initialization: %v", err)
		}
		checkSeededPricingFixture(t, fixture, home)
		return
	}

	for _, name := range []string{"F-PRICING-1", "F-PRICING-3", "F-PRICING-3-complete", "unproven"} {
		t.Run(name, func(t *testing.T) {
			home := newPricingAcceptanceTestHome(t)
			prohibitAcceptanceNetwork(t)
			priceAcceptanceCLI(t, 0, "acceptance", "seed-pricing", "--fixture", name)
			priceAcceptanceCLI(t, 1, "acceptance", "seed-pricing", "--fixture", name)
			if name == "F-PRICING-3" {
				// Distinguish the daily lower bound and the current-time upper
				// bound from merely counting all events in the fixture state.
				for index, at := range []string{"2027-01-01T23:00:00Z", "2027-01-02T13:00:00Z"} {
					id := fmt.Sprintf("019a0000-0000-7000-8000-%012x", 0xf300+index)
					body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"clock-control","model":"gpt-5.4"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10000,"cached_input_tokens":8000,"output_tokens":500}}}}
`, at, id, at, at)
					path := filepath.Join(home, ".codex", "sessions", id+".jsonl")
					if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(t.Context(), executable, "-test.run=^TestPricingAcceptanceIdentityFixtures$", "-test.v")
			child.Dir = home
			child.Env = []string{
				"HOME=" + home, "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir(), "TZ=America/Los_Angeles",
				"AGENTDECK_TEST_PRICING_FIXTURE=" + name, "AGENTDECK_TEST_PRICING_HOME=" + home,
			}
			if output, err := child.CombinedOutput(); err != nil {
				t.Fatalf("fresh helper process: %v\n%s", err, output)
			}
		})
	}
}

func checkSeededPricingFixture(t *testing.T, name, home string) {
	t.Helper()
	fixture, err := pricingAcceptanceFixture(name)
	if err != nil {
		t.Fatal(err)
	}
	now := commandNow()
	if got := now.Format(time.RFC3339); got != fixture.now || time.Local != time.UTC {
		t.Fatalf("file clock = %s (%v), want %s UTC", got, time.Local, fixture.now)
	}
	priceAcceptanceCLI(t, 0, "usage", "scan")
	db, err := store.OpenReadOnly(t.Context(), filepath.Join(home, ".agentdeck-dev"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := usage.New(db, home)
	service.Now = commandNow
	day := now.Truncate(24 * time.Hour)
	read, err := service.PriceInvocations(t.Context(), usage.InvocationPricingFilter{From: day, To: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Invocations) != len(fixture.calls) {
		t.Fatalf("scanned calls = %d, want %d", len(read.Invocations), len(fixture.calls))
	}
	type expectedCall struct{ target, amount, detail, reason string }
	success := expectedCall{target: "gpt-5.4", amount: "0.014500000"}
	aliasOutside := expectedCall{detail: "outside_interval", reason: "model_mapping_unproven"}
	unresolved := expectedCall{reason: "model_unresolved"}
	unproven := expectedCall{detail: "no_interval", reason: "model_mapping_unproven"}
	outOfScope := expectedCall{detail: "route_not_covered", reason: "model_mapping_unproven"}
	luna := expectedCall{target: "gpt-5.6-luna", amount: "0.001160000"}
	var expected []expectedCall
	switch name {
	case "F-PRICING-1":
		expected = []expectedCall{success, success, aliasOutside, unproven, success}
	case "F-PRICING-3":
		expected = []expectedCall{success, success, success, success, success, success, unproven, unresolved, luna, outOfScope}
	case "F-PRICING-3-complete":
		expected = []expectedCall{success, success, success, success, success, success, luna}
	case "unproven":
		expected = []expectedCall{success, success, unproven, success}
	}
	byTime := make(map[string]usage.InvocationPricing)
	for _, call := range read.Invocations {
		byTime[call.EventAt] = call
	}
	for index, call := range fixture.calls {
		priced := byTime[call.at]
		want := expected[index]
		got := expectedCall{target: priced.PricedModel, reason: strings.Join(priced.Reasons, ",")}
		wantStatus := "unavailable"
		if priced.APIEquivalent.Amount != nil {
			got.amount = *priced.APIEquivalent.Amount
		}
		if want.amount != "" {
			wantStatus = "complete"
		}
		if priced.ModelResolution != nil {
			got.detail = priced.ModelResolution.UnprovenDetail
			if priced.ModelResolution.Route.Channel != call.channel ||
				(priced.ModelResolution.Route.Endpoint == "official") != call.official {
				t.Errorf("%s at %s: wrong resolution route: %+v", call.model, call.at, priced.ModelResolution.Route)
			}
		}
		if priced.ObservedModel != call.model || got != want || priced.APIEquivalent.Status != wantStatus {
			t.Errorf("%s at %s: got %+v (%s), want %+v (%s)", call.model, call.at, got, priced.APIEquivalent.Status, want, wantStatus)
		}
	}
	if name == "F-PRICING-1" {
		checkPricingAliasCLI(t)
	}
	if name == "F-PRICING-3" {
		checkPricingFixtureCommands(t, now, day)
	}
}

func checkPricingAliasCLI(t *testing.T) {
	t.Helper()
	priceAcceptanceCLI(t, 0, "session", "scan")
	detail := []string{"session", "show", "019a0000-0000-7000-8000-00000000f001", "--client", "codex", "--tokens"}
	stats := []string{"usage", "stats", "--period", "all", "--no-scan"}
	summary := []string{"usage", "summary", "daily"}
	calls := priceAcceptanceCLI(t, 0, detail...)["invocations"].([]any)
	var confirmed, outside int
	for _, call := range calls {
		resolution := jsonAt(t, call, "pricing", "model_resolution").(map[string]any)
		if resolution["state"] == "confirmed_alias" && resolution["resolved_model"] == "gpt-5.4" {
			confirmed++
		}
		if resolution["unproven_detail"] == "outside_interval" {
			outside++
		}
	}
	if len(calls) != 3 || confirmed != 2 || outside != 1 {
		t.Fatalf("wrong alias invocation evidence: %d calls, %d confirmed, %d outside", len(calls), confirmed, outside)
	}
	a, b := priceAcceptanceCLI(t, 0, stats...), priceAcceptanceCLI(t, 0, summary...)
	for field, count := range map[string]int{"mapped_models": 1, "unpriced_models": 2} {
		if len(a[field].([]any)) != count || !reflect.DeepEqual(a[field], b[field]) {
			t.Fatalf("unexpected %s: %v vs %v", field, a[field], b[field])
		}
	}
	for _, args := range [][]string{detail, stats, summary} {
		var stdout, stderr bytes.Buffer
		if code := execute(args, strings.NewReader(""), &stdout, &stderr); code != 0 {
			t.Fatalf("%v failed (%d): %s", args, code, &stderr)
		}
		expected := []string{"MAPPED", "UNPRICED", "acme-route-alias", "codex-auto-review", "gpt-5.4"}
		if args[0] == "session" {
			expected = []string{"MODEL MAPPING", "PRICE RULE", "acme-route-alias", "gpt-5.4"}
		}
		for _, phrase := range expected {
			if !strings.Contains(stdout.String(), phrase) {
				t.Errorf("%v missing %q in %s", args, phrase, &stdout)
			}
		}
	}
}

func checkPricingFixtureCommands(t *testing.T, now, day time.Time) {
	t.Helper()
	run := func(args ...string) map[string]any {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := execute(append([]string{"--format", "json"}, args...), strings.NewReader(""), &stdout, &stderr); code != 0 {
			t.Fatalf("%v failed (%d): %s", args, code, &stderr)
		}
		var envelope map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if got := envelope["generated_at"]; got != now.Format(time.RFC3339) {
			t.Fatalf("%v generated_at = %v", args, got)
		}
		return envelope["data"].(map[string]any)
	}
	stats := run("usage", "stats", "--period", "all", "--no-scan")
	if jsonAt(t, stats, "range", "from") != "2027-01-01T23:00:00Z" ||
		jsonAt(t, stats, "range", "to") != now.Format(time.RFC3339) ||
		jsonAt(t, stats, "totals", "events") != float64(11) || stats["timezone"] != "UTC" {
		t.Fatalf("all-time report used the wrong window: range=%v totals=%v timezone=%v", stats["range"], stats["totals"], stats["timezone"])
	}
	summary := run("usage", "summary", "daily")
	if jsonAt(t, summary, "counts", "events") != float64(10) {
		t.Fatalf("daily summary used the wrong window: %v", summary["counts"])
	}
	for _, report := range []map[string]any{stats, summary} {
		var models []string
		for _, model := range report["unpriced_models"].([]any) {
			models = append(models, jsonAt(t, model, "model").(string))
		}
		slices.Sort(models)
		if len(report["mapped_models"].([]any)) != 3 ||
			!slices.Equal(models, []string{"codex-auto-review", "fixture-mystery-model", "relay-pool-alias"}) {
			t.Fatalf("mapping and unpriced rows = %v / %v", report["mapped_models"], models)
		}
	}
	snapshot := run("desktop", "snapshot", "--wire-version", "1")
	if jsonAt(t, snapshot, "usage", "available") != true ||
		jsonAt(t, snapshot, "usage", "from") != day.Format(time.RFC3339) ||
		jsonAt(t, snapshot, "usage", "to") != day.AddDate(0, 0, 1).Format(time.RFC3339) {
		t.Fatalf("desktop usage used the wrong window: %v", snapshot["usage"])
	}
}
