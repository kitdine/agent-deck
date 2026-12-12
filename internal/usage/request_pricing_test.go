package usage

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func pricingTime(raw string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		panic(err)
	}
	return at
}

func pricingInt(n int64) *int64 { return &n }

func codexPricingEvent(model, at string, input, read, write, output int64) storedEvent {
	return storedEvent{Event: Event{Key: "codex:event", Client: "codex", Model: model, EventAt: at, SessionID: "session",
		Tokens: map[string]int64{"input_tokens": input, "cached_input_tokens": read, "cache_write_tokens": write, "output_tokens": output},
		Facts: &RequestFacts{
			Source: "codex_test", ObservedAt: at, Association: "fixture_invocation",
			InputTokens: &input, CachedReadTokens: &read, CacheWriteTokens: &write, OutputTokens: &output,
			ExecutedTier: "standard",
			Pricing:      &RequestPricingEvidence{APIEndpoint: "v1/responses", Region: "global", Channel: "api_key", Activity: "ordinary"},
		}}}
}

func claudePricingEvent(model, at string, input, read, write, short, long, output int64) storedEvent {
	return storedEvent{Event: Event{Key: "claude:event", Client: "claude", Model: model, EventAt: at, SessionID: "session",
		Tokens: map[string]int64{"input_tokens": input, "cache_read_tokens": read, "cache_creation_tokens": write,
			"cache_write_5m_tokens": short, "cache_write_1h_tokens": long, "output_tokens": output},
		Facts: &RequestFacts{
			Source: "claude_jsonl", ObservedAt: at, Association: "assistant_message_usage",
			InputTokens: &input, CachedReadTokens: &read, CacheWriteTokens: &write, OutputTokens: &output,
			CacheWrite5m: &short, CacheWrite1h: &long, ExecutedTier: "standard",
			Pricing: &RequestPricingEvidence{Region: "global", Channel: "api_key", Activity: "ordinary"},
		}}}
}

func checkPriceAmount(t *testing.T, result PricingAmount, status, amount, known string) {
	t.Helper()
	if result.Status != status || valueString(result.Amount) != amount || valueString(result.KnownAmount) != known ||
		result.Currency != "USD" {
		t.Fatalf("amount = %s %s amount=%q known=%q, want %s %q %q", result.Currency, result.Status,
			valueString(result.Amount), valueString(result.KnownAmount), status, amount, known)
	}
}

func valueString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func checkPricingReason(t *testing.T, got InvocationPricing, reason string) {
	t.Helper()
	if !slices.Contains(got.Reasons, reason) {
		t.Fatalf("reasons %v do not contain %q", got.Reasons, reason)
	}
}

func TestRequestPricingReadsAdmittedInvocationsAndSharedAmounts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	path := filepath.Join(home, ".codex", "sessions", "2026", "pricing.jsonl")
	const transcript = `{"type":"session_meta","payload":{"session_id":"s","cli_version":"0.169.0"}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-6.2-astra","service_tier":"priority"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","service_tier":"default","activity":"guardian_approval"}}
{"type":"event_msg","timestamp":"2026-11-21T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":272000,"cached_input_tokens":100000,"cache_write_input_tokens":20000,"output_tokens":10000,"input_tokens_details":{"cache_write_tokens_details":{"ttl_30m_tokens":20000}}},"total_token_usage":{"input_tokens":272000,"cached_input_tokens":100000,"cache_write_input_tokens":20000,"output_tokens":10000}}}}
{"type":"event_msg","timestamp":"2026-11-21T00:00:00.1Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":272001,"cached_input_tokens":100000,"cache_write_input_tokens":20000,"output_tokens":10000,"input_tokens_details":{"cache_write_tokens_details":{"ttl_30m_tokens":20000}}},"total_token_usage":{"input_tokens":544001,"cached_input_tokens":200000,"cache_write_input_tokens":40000,"output_tokens":20000}}}}
{"type":"event_msg","timestamp":"2026-11-21T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":2},"total_token_usage":{"input_tokens":544101,"cached_input_tokens":200000,"cache_write_input_tokens":40005,"output_tokens":20002}}}}
{"type":"event_msg","timestamp":"2026-11-21T00:00:02Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1,"output_tokens":1},"total_token_usage":{"input_tokens":544121,"cached_input_tokens":200000,"cache_write_input_tokens":40005,"output_tokens":20003}}}}
{"type":"event_msg","timestamp":"2026-11-21T00:00:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":0,"output_tokens":2,"input_tokens_details":{"cache_write_tokens_details":{"ttl_30m_tokens":0,"ttl_12h_tokens":0}}},"total_token_usage":{"input_tokens":544221,"cached_input_tokens":200000,"cache_write_input_tokens":40010,"output_tokens":20005}}}}
`
	writeFactsFixture(t, path, transcript)
	writeFactsFixture(t, filepath.Join(filepath.Dir(path), "pricing-copy.jsonl"), transcript)
	db := openPricingTestStore(t, filepath.Join(root, "state"))
	s := New(db, home)
	s.Now = func() time.Time { return pricingTime("2026-11-25T00:00:00Z") }
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.events(ctx, "codex", "s")
	if err != nil || len(events) != 5 {
		t.Fatalf("existing admission/deduplication read %d, %v", len(events), err)
	}
	execPricingSQL(t, db, `INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key)
VALUES('codex','s','2026-11-20T23:59:00Z','official','1',0,'SessionStart','fixture','exact','pricing-fixture')`)
	legacyBefore, err := s.SessionUsageSummary(ctx, "codex", "s")
	if err != nil || legacyBefore.ProviderCost == nil {
		t.Fatalf("legacy summary = %+v (%v)", legacyBefore, err)
	}
	byTime := make(map[string]storedEvent)
	for _, e := range events {
		byTime[e.EventAt] = e
	}
	if facts := byTime["2026-11-21T00:00:02Z"].Facts; facts == nil || facts.InputTokens != nil || valueOf(facts.ContextInputTokens) != 1 {
		t.Fatal("count mismatch established an invocation boundary")
	}
	third := byTime["2026-11-21T00:00:01Z"]
	if third.Facts == nil || third.Facts.CacheWriteTokens != nil || third.Tokens["cache_write_tokens"] != 5 {
		t.Fatalf("missing last field became a mismatch or a confirmed count: %+v", third)
	}
	conflicting := byTime["2026-11-21T00:00:03Z"]
	if conflicting.Facts == nil || conflicting.Facts.CacheWriteTokens != nil || conflicting.Tokens["cache_write_tokens"] != 5 ||
		conflicting.Facts.CacheWrite30m == nil || *conflicting.Facts.CacheWrite30m != 0 ||
		conflicting.Facts.CacheWrite12h == nil || *conflicting.Facts.CacheWrite12h != 0 {
		t.Fatalf("fixture did not retain conflicting TTL evidence: %+v", conflicting)
	}

	ungated, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: "s"})
	if err != nil || len(ungated.Invocations) != 5 || len(ungated.Reasons) != 0 {
		t.Fatalf("admitted pricing read: %+v (%v)", ungated, err)
	}
	for _, call := range ungated.Invocations {
		if call.ExecutedTier != "standard" || call.Subscription.Activity == "guardian_approval" {
			t.Fatalf("transcript context/response item proved execution or billing: %+v", call)
		}
	}
	checkPriceAmount(t, ungated.Invocations[3].APIEquivalent, pricingComplete, "0.000200000", "0.000200000")

	// Add test-only bound evidence to the existing fact rows. The producer
	// under test above supplied identity and counts; there is no live account.
	for _, at := range []string{"2026-11-21T00:00:00Z", "2026-11-21T00:00:00.1Z", "2026-11-21T00:00:01Z", "2026-11-21T00:00:03Z"} {
		e := byTime[at]
		e.Facts.ExecutedTier = "default"
		e.Facts.Pricing = &RequestPricingEvidence{
			APIEndpoint: "v1/responses", Region: "global", RequestedTier: "priority", Channel: "personal_subscription",
			ChannelEndpoint: "codex", Activity: "ordinary", Eligibility: []string{"chatgpt_sign_in_included_usage"},
		}
		payload, err := encodeRequestFacts(e.Event)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB.ExecContext(ctx, `UPDATE usage_request_facts SET facts_json=? WHERE event_key=?`, payload.String, e.Key); err != nil {
			t.Fatal(err)
		}
	}
	filter := InvocationPricingFilter{Client: "codex", SessionID: "s", Model: "gpt-6.2-astra"}
	priced, err := s.PriceInvocations(ctx, filter)
	if err != nil || len(priced.Invocations) != 5 || priced.RuleSet == "" {
		t.Fatalf("priced read: %+v (%v)", priced, err)
	}
	for i, want := range []string{"1.856000000", "3.512016000"} {
		got := priced.Invocations[i]
		checkPriceAmount(t, got.APIEquivalent, pricingComplete, want, want)
		if got.EventKey != byTime[got.EventAt].Key || got.Client != "codex" || got.SessionID != "s" || got.RuleSet != priced.RuleSet ||
			got.Version != RequestPricingVersion || got.Subscription.QuotaEligibility != "eligible" ||
			got.Subscription.QuotaReason != "included_observed" || got.ExecutedTier != "standard" {
			t.Fatalf("quota handoff = %+v", got)
		}
	}
	checkPriceAmount(t, priced.Invocations[2].APIEquivalent, pricingComplete, "0.000890000", "0.000890000")
	checkPriceAmount(t, priced.Invocations[4].APIEquivalent, pricingComplete, "0.000890000", "0.000890000")
	for i, after := range priced.Invocations {
		before := ungated.Invocations[i]
		if !reflect.DeepEqual(after.Legacy, before.Legacy) || before.Legacy.ProviderCost == nil ||
			!reflect.DeepEqual(after.Legacy.Tokens, byTime[after.EventAt].Tokens) {
			t.Fatalf("legacy output changed for %s: %+v -> %+v", after.EventKey, before.Legacy, after.Legacy)
		}
	}
	legacyAfter, err := s.SessionUsageSummary(ctx, "codex", "s")
	legacyAfter.Pricing, legacyBefore.Pricing = nil, nil
	// The v1 representation excludes the internal tree and its generation.
	legacyAfter.SessionTree, legacyBefore.SessionTree = nil, nil
	if err != nil || !reflect.DeepEqual(legacyAfter, legacyBefore) {
		t.Fatalf("v1 session output changed: %+v (%v)", legacyAfter, err)
	}
	if again, err := s.PriceInvocations(ctx, filter); err != nil || !reflect.DeepEqual(again, priced) {
		t.Fatalf("repeat differs: err=%v", err)
	}
	filter.From, filter.To = pricingTime("2026-11-21T00:00:00.01Z"), pricingTime("2026-11-21T00:00:01Z")
	window, err := s.PriceInvocations(ctx, filter)
	if err != nil || len(window.Invocations) != 1 || window.Invocations[0].EventKey != priced.Invocations[1].EventKey {
		t.Fatalf("half-open subsecond window = %+v, %v", window, err)
	}
	if window, err = s.PriceInvocations(ctx, InvocationPricingFilter{Client: "claude"}); err != nil || len(window.Invocations) != 0 || len(window.Reasons) != 0 {
		t.Fatalf("empty Claude window = %+v, %v", window, err)
	}
}

func TestRequestPricingReadOnlyCatalogWithoutFactsTables(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := openPricingTestStore(t, dir)
	s := New(db, "")
	s.Now = func() time.Time { return pricingTime("2026-11-25T00:00:00Z") }
	if err := s.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	event := codexPricingEvent("gpt-6.2-astra", "2026-11-21T00:00:00Z", 1000, 0, 0, 2)
	if _, _, err := upsertTx(ctx, db.DB, event.Event); err != nil {
		t.Fatal(err)
	}
	execPricingSQL(t, db, `ALTER TABLE usage_source_files DROP COLUMN antigravity_proof`)
	execPricingSQL(t, db, `DROP TABLE usage_request_facts; DROP TABLE price_rule_sets; UPDATE schema_metadata SET version=35`)
	readOnly, err := store.OpenReadOnly(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	legacyService := New(readOnly, "")
	legacyService.Now = s.Now
	priced, err := legacyService.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex"})
	if err != nil || len(priced.Invocations) != 1 {
		t.Fatalf("legacy read = %+v (%v)", priced, err)
	}
	result := priced.Invocations[0]
	checkPriceAmount(t, result.APIEquivalent, pricingComplete, "0.008080000", "0.008080000")
	if valueString(result.Legacy.CatalogBaseCost) != "0.008080000" {
		t.Fatalf("read-only cost = %+v", result)
	}
}

func TestRequestPricingHistoricalRatesThroughTheReader(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, t.TempDir()), "")
	read, err := service.openPricingRead(ctx, pricingTime("2026-08-01T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, tc := range []struct {
		model, before, boundary, old, current string
	}{
		{"gpt-5.6-sol", "2026-08-20T23:59:59Z", "2026-08-21T00:00:00Z", "0.500000000", "0.400000000"},
		{"gpt-5.6-terra", "2026-07-29T23:59:59Z", "2026-07-30T00:00:00Z", "0.250000000", "0.200000000"},
		{"claude-opus-4-6", "2026-03-12T23:59:59Z", "2026-03-13T00:00:00Z", "3.000000000", "1.500000000"},
		{"claude-sonnet-4-6", "2026-03-12T23:59:59Z", "2026-03-13T00:00:00Z", "1.800000000", "0.900000000"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			event := codexPricingEvent(tc.model, tc.before, 100000, 0, 0, 0)
			if strings.HasPrefix(tc.model, "claude-") {
				event = claudePricingEvent(tc.model, tc.before, 300000, 0, 0, 0, 0, 0)
			}
			got := read.evaluate(event, pricingTime(tc.before), eventAttribution{})
			checkPriceAmount(t, got.APIEquivalent, pricingComplete, tc.old, tc.old)
			got = read.evaluate(event, pricingTime(tc.boundary), eventAttribution{})
			checkPriceAmount(t, got.APIEquivalent, pricingComplete, tc.current, tc.current)
		})
	}
}
