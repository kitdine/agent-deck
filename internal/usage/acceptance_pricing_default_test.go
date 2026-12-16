//go:build !pricingacceptance

package usage

import (
	"encoding/json"
	"testing"
)

func TestDefaultPricingIgnoresAcceptanceCredential(t *testing.T) {
	var cursor codexPricingCursor
	if err := json.Unmarshal([]byte(`{"chatgpt":true,"acceptance_channel":"api_key"}`), &cursor); err != nil {
		t.Fatal(err)
	}
	cursor.observeSettings(map[string]any{"thread_settings": map[string]any{
		"agentdeck_acceptance_credential": "api_key", "auth_mode": "chatgpt",
	}})
	facts := cursor.facts(nil, "2026-08-18T02:00:00Z", "")
	if facts == nil || facts.Pricing == nil || !facts.Pricing.ChatGPT || facts.Pricing.Channel != "" {
		t.Fatalf("fixture credential affected default build: %+v", facts)
	}
}
