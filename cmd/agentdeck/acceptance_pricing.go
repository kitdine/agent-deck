//go:build pricingacceptance

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const acceptanceIdentityPath = acceptanceDirectory + "/model-identities.json"

func loadPricingAcceptanceIdentities(root *os.Root) (func(), error) {
	info, err := root.Lstat(acceptanceDirectory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("acceptance identities require a physical .agentdeck-acceptance directory")
	}
	document, err := readAcceptanceFile(root, acceptanceIdentityPath, 64<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("acceptance identities: %w", err)
	}
	return usage.InstallPricingAcceptanceIdentities(document)
}

type pricingFixtureCall struct {
	at, session, model, channel string
	official, guardian          bool
}

type pricingFixture struct {
	now     string
	entries []usage.ModelIdentityEntry
	calls   []pricingFixtureCall
}

func fixtureIdentity(label string, intervals ...usage.ModelIdentityInterval) usage.ModelIdentityEntry {
	return usage.ModelIdentityEntry{
		ID: "fixture." + label, Client: "codex", Label: label, State: usage.ModelIdentityStateDisplayName,
		Sources: []usage.ModelIdentitySource{}, PublicStatements: []usage.ModelIdentityStatement{}, Intervals: intervals,
	}
}

func fixtureInterval(label, model, from, to string, channels ...string) usage.ModelIdentityInterval {
	return usage.ModelIdentityInterval{
		ID: "fixture." + label + "." + model, EvidenceClass: usage.ModelIdentityScopedVendorIdentity,
		ResolvesTo: model, Provider: "openai", From: from, To: to,
		Scope: &usage.ModelIdentityScope{Endpoint: usage.ModelIdentityEndpointOfficial, IncludeChannels: channels},
		Sources: []usage.ModelIdentitySource{{
			URL: "https://example.invalid/fixture-vendor-statement", Revision: "fixture", VerifiedOn: from[:10],
			Kind: "vendor_dated", Quote: "Synthetic vendor statement for this model, routing scope, and interval.",
		}},
	}
}

func pricingAcceptanceFixture(name string) (pricingFixture, error) {
	const (
		acme            = "acme-route-alias"
		relay           = "relay-pool-alias"
		steady          = "steady-alias"
		apiKey          = "api_key"
		subscription    = "personal_subscription"
		guardian        = "codex-auto-review"
		gpt             = "gpt-5.4"
		acmeSession     = "019a0000-0000-7000-8000-00000000f001"
		guardianSession = "019a0000-0000-7000-8000-00000000f002"
		gptSession      = "019a0000-0000-7000-8000-00000000f003"
	)
	guardianCall := pricingFixtureCall{"2026-08-18T08:00:00Z", guardianSession, guardian, apiKey, true, true}
	gptCall := pricingFixtureCall{"2026-08-18T09:00:00Z", gptSession, gpt, "", false, false}
	switch name {
	case "F-PRICING-1":
		return pricingFixture{
			now: "2026-08-18T12:00:00Z",
			entries: []usage.ModelIdentityEntry{fixtureIdentity(acme,
				fixtureInterval(acme, gpt, "2026-08-12T00:00:00Z", "2026-08-18T06:00:00Z", apiKey))},
			calls: []pricingFixtureCall{
				{"2026-08-18T02:00:00Z", acmeSession, acme, apiKey, true, false},
				{"2026-08-18T05:59:59Z", acmeSession, acme, apiKey, true, false},
				{"2026-08-18T06:00:00Z", acmeSession, acme, apiKey, true, false},
				guardianCall, gptCall,
			},
		}, nil
	case "F-PRICING-3", "F-PRICING-3-complete":
		fixture := pricingFixture{
			now: "2027-01-02T12:00:00Z",
			entries: []usage.ModelIdentityEntry{
				fixtureIdentity(relay,
					fixtureInterval(relay, gpt, "2026-12-28T00:00:00Z", "2027-01-02T09:00:00Z", apiKey),
					fixtureInterval(relay, "gpt-5.6-luna", "2027-01-02T09:00:00Z", "2027-01-09T00:00:00Z", subscription, apiKey)),
				fixtureIdentity(steady, fixtureInterval(steady, gpt, "2026-12-01T00:00:00Z", "2027-02-01T00:00:00Z", apiKey)),
			},
			calls: []pricingFixtureCall{
				{at: "2027-01-02T01:00:00Z", model: gpt},
				{at: "2027-01-02T02:00:00Z", model: gpt},
				{at: "2027-01-02T03:00:00Z", model: relay, channel: apiKey, official: true},
				{at: "2027-01-02T08:59:59Z", model: relay, channel: apiKey, official: true},
				{at: "2027-01-02T04:00:00Z", model: steady, channel: apiKey, official: true},
				{at: "2027-01-02T05:00:00Z", model: steady, channel: apiKey, official: true},
				{at: "2027-01-02T06:00:00Z", model: guardian, channel: apiKey, official: true},
				{at: "2027-01-02T07:00:00Z", model: "fixture-mystery-model", channel: apiKey, official: true},
				{at: "2027-01-02T09:00:00Z", model: relay, channel: subscription, official: true},
				{at: "2027-01-02T10:00:00Z", model: relay, channel: apiKey},
			},
		}
		for index := range fixture.calls {
			fixture.calls[index].session = fmt.Sprintf("019a0000-0000-7000-8000-%012x", 0xf100+index+1)
		}
		if name == "F-PRICING-3-complete" {
			fixture.calls = append(fixture.calls[:6:6], fixture.calls[8])
		}
		return fixture, nil
	case "unproven":
		first, second := gptCall, gptCall
		first.at, second.at = "2026-08-18T02:00:00Z", "2026-08-18T05:59:59Z"
		return pricingFixture{now: "2026-08-18T12:00:00Z", calls: []pricingFixtureCall{first, second, guardianCall, gptCall}}, nil
	default:
		return pricingFixture{}, &inputError{err: fmt.Errorf("unknown pricing fixture %q", name)}
	}
}

func newAcceptanceSeedPricingCommand(opts *commandOptions) *cobra.Command {
	var name string
	command := &cobra.Command{
		Use:   "seed-pricing",
		Short: "Seed an isolated synthetic Codex pricing fixture",
		Args:  exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			fixture, err := pricingAcceptanceFixture(name)
			if err != nil {
				return err
			}
			root, err := openAcceptanceHome()
			if err != nil {
				return err
			}
			defer root.Close()
			if err := seedPricing(command.Context(), opts, root, fixture); err != nil {
				return err
			}
			return writeAcceptanceResult(opts, command, map[string]any{
				"fixture": name, "calls": len(fixture.calls), "clock": fixture.now,
			}, fmt.Sprintf("FIXTURE %s\nCALLS %d\nCLOCK %s", name, len(fixture.calls), fixture.now))
		},
	}
	command.Flags().StringVar(&name, "fixture", "", "F-PRICING-1, F-PRICING-3, F-PRICING-3-complete, or unproven")
	_ = command.MarkFlagRequired("fixture")
	return command
}

func seedPricing(ctx context.Context, opts *commandOptions, root *os.Root, fixture pricingFixture) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("seed-pricing requires an empty acceptance HOME")
	}
	clock, err := time.Parse(time.RFC3339, fixture.now)
	if err != nil {
		return err
	}
	table, err := usage.CurrentModelIdentities()
	if err != nil {
		return err
	}
	table.Entries = append(slices.Clone(table.Entries), fixture.entries...)
	table.Digest = ""
	document, err := json.Marshal(table)
	if err != nil {
		return err
	}
	if _, err := usage.DecodeModelIdentities(document); err != nil {
		return err
	}

	// Claim the empty home before creating any fixture files or opening SQLite.
	for _, directory := range []string{acceptanceDirectory, ".codex", ".codex/sessions", ".agentdeck-dev"} {
		if err := root.Mkdir(directory, 0o700); err != nil {
			return err
		}
	}
	if err := writePricingSessions(ctx, opts, root, fixture.calls); err != nil {
		return err
	}
	if err := root.WriteFile(acceptanceIdentityPath, append(document, '\n'), 0o600); err != nil {
		return err
	}
	zone := "UTC"
	return writeAcceptanceClock(root, acceptanceClock{SchemaVersion: 1, Now: clock, TimeZone: &zone})
}

func writePricingSessions(ctx context.Context, opts *commandOptions, root *os.Root, calls []pricingFixtureCall) error {
	sessions := make(map[string]*bytes.Buffer)
	routes := make(map[string]time.Time)
	for index, call := range calls {
		body := sessions[call.session]
		if body == nil {
			body = &bytes.Buffer{}
			sessions[call.session] = body
			start, err := time.Parse(time.RFC3339, call.at)
			if err != nil {
				return err
			}
			start = start.Add(-time.Second)
			role := ""
			if call.guardian {
				role = `,"thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}}`
			}
			fmt.Fprintf(body, "{\"timestamp\":%q,\"type\":\"session_meta\",\"payload\":{\"id\":%q%s}}\n", start.Format(time.RFC3339), call.session, role)
			// Supply visible text for session scan and session show --tokens.
			fmt.Fprintf(body, `{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Synthetic pricing fixture"}]}}
`, start.Format(time.RFC3339))
			if call.official {
				routes[call.session] = start
			}
		}
		fmt.Fprintf(body, `{"timestamp":%q,"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{%q:%q}}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"fixture-%d","model":%q}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10000,"cached_input_tokens":8000,"output_tokens":500}}}}
`, call.at, usage.AcceptanceCredentialField, call.channel, call.at, index+1, call.model, call.at)
	}
	for _, session := range slices.Sorted(maps.Keys(sessions)) {
		if err := root.WriteFile(".codex/sessions/"+session+".jsonl", sessions[session].Bytes(), 0o600); err != nil {
			return err
		}
	}
	database, err := openFreshnessStore(ctx, opts, root)
	if err != nil {
		return err
	}
	defer database.Close()
	service := usage.New(database, root.Name())
	for _, session := range slices.Sorted(maps.Keys(routes)) {
		observed := routes[session]
		service.Now = func() time.Time { return observed }
		// Seed an exact synthetic route through the normal observation boundary.
		// Token events and their explicit channel still come only from the scan.
		if err := service.RecordHookDelivery(ctx, usage.HookDelivery{
			Client: "codex", SessionID: session, HookEvent: "SessionStart", Source: "fixture",
			DeliveryID: "pricing-fixture-" + session, HasSelection: true,
			Selection: store.ProviderSnapshot{Name: "official", Multiplier: "1"},
		}); err != nil {
			return err
		}
	}
	return nil
}
