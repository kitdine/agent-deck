package quota

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The production probe must confirm the association through the certified
// common key, and only through a byte-equal string value. An absent key or a
// null routing object leaves the association unconfirmed; a present key that
// is null or not a string is a parse failure of the identity side (A2), while
// usage still succeeds.
func TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey(t *testing.T) {
	for _, tc := range []struct {
		name, routing string
		matched       bool
		failure       IdentityFailure
	}{
		{"equal", `,"workspaceRouting":{"accountRoutingOverride":"NO_CONSTRAINT","backendOrigin":"https://example.test","chatgptAccountId":"acct-private"}`, true, ""},
		{"different", `,"workspaceRouting":{"accountRoutingOverride":"NO_CONSTRAINT","backendOrigin":"https://example.test","chatgptAccountId":"acct-other"}`, false, ""},
		{"case differs", `,"workspaceRouting":{"chatgptAccountId":"Acct-private"}`, false, ""},
		{"absent", ``, false, ""},
		{"null routing", `,"workspaceRouting":null`, false, ""},
		{"key absent", `,"workspaceRouting":{}`, false, ""},
		{"null key", `,"workspaceRouting":{"chatgptAccountId":null}`, false, IdentityParseFailed},
		{"empty", `,"workspaceRouting":{"chatgptAccountId":""}`, false, ""},
		{"not a string", `,"workspaceRouting":{"chatgptAccountId":7}`, false, IdentityParseFailed},
		{"routing not an object", `,"workspaceRouting":"acct-private"`, false, IdentityParseFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withFakeCodex(t, fakeInitialize+fakeAccountRequest+`echo '{"id":3,"result":{"requiresOpenaiAuth":true,"userId":"user-private","account":{"type":"chatgpt","email":"tester@example.test","planType":"prolite","workspaceName":null}`+tc.routing+`}}'
`+fakeUsageRequest+fakeLimits)
			v := ProbeCodexCycle(context.Background(), time.Now(), true, true)
			if v.Identity == nil || v.Usage == nil || v.Failure != nil {
				t.Fatal("joint cycle lost a side", v.Identity, v.Failure)
			}
			if tc.failure != "" {
				if v.Identity.Failure != tc.failure || v.Identity.State != "" {
					t.Fatalf("identity = %+v, want failure %s", v.Identity, tc.failure)
				}
			} else if v.Identity.State != IdentityIdentified || v.Identity.Failure != "" {
				t.Fatalf("identity = %+v, want identified", v.Identity)
			}
			if v.proof.matched != tc.matched {
				t.Fatalf("matched = %v, want %v", v.proof.matched, tc.matched)
			}
		})
	}
}

// The common key is screened like any other account identifier: a display
// field carrying its value is rejected rather than shown.
func TestProbeCodexCycleScreensWorkspaceAccountKey(t *testing.T) {
	withFakeCodex(t, fakeInitialize+fakeAccountRequest+`echo '{"id":3,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","email":"tester@example.test","planType":"prolite","workspaceName":"acct-routing"},"workspaceRouting":{"chatgptAccountId":"acct-routing"}}}'
`+fakeUsageRequest+fakeLimits)
	v := ProbeCodexCycle(context.Background(), time.Now(), true, true)
	if v.Identity == nil || v.Identity.State != IdentityIdentified || v.Identity.Display.OrganizationName != "" {
		t.Fatal("common key escaped into a display field", v.Identity)
	}
}

// account/read took 1.2–1.9 s against codex-cli 0.172.0; a reply slower than
// the former 2 s limit must still identify the account.
func TestProbeCodexCycleAllowsSlowAccountRead(t *testing.T) {
	withFakeCodex(t, fakeInitialize+fakeAccountRequest+`sleep 2.5
echo '{"id":3,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","email":"tester@example.test","planType":"prolite"},"workspaceRouting":{"chatgptAccountId":"acct-private"}}}'
`+fakeUsageRequest+fakeLimits)
	v := ProbeCodexCycle(context.Background(), time.Now(), true, true)
	if v.Identity == nil || v.Identity.State != IdentityIdentified || v.Usage == nil || !v.proof.matched {
		t.Fatal("slow account/read lost the identity or the association", v.Identity, v.Failure)
	}
}

// The extractor reads exactly the key the frozen schema certifies.
func TestCodexIdentitySchemaFixtureCertifiesWorkspaceAccountKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "codex-identity-schema-0.172.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		GetAccountResponse struct {
			Properties map[string]struct {
				AnyOf []struct {
					Ref string `json:"$ref"`
				} `json:"anyOf"`
			} `json:"properties"`
		}
		WorkspaceRouting struct {
			Properties map[string]struct{ Type string } `json:"properties"`
			Required   []string                         `json:"required"`
		}
		RateLimitsAccountID struct {
			Type []string `json:"type"`
		} `json:"GetAccountRateLimitsResponse.accountId"`
		Certified map[string]string `json:"certified_common_key"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	declared := false
	for _, alt := range f.GetAccountResponse.Properties["workspaceRouting"].AnyOf {
		declared = declared || alt.Ref == "#/definitions/WorkspaceRouting"
	}
	if !declared ||
		f.WorkspaceRouting.Properties["chatgptAccountId"].Type != "string" ||
		len(f.RateLimitsAccountID.Type) == 0 || f.RateLimitsAccountID.Type[0] != "string" {
		t.Fatal("fixture no longer declares the common key", f)
	}
	required := false
	for _, k := range f.WorkspaceRouting.Required {
		required = required || k == "chatgptAccountId"
	}
	if !required || f.Certified["account/read"] != "workspaceRouting.chatgptAccountId" || f.Certified["account/rateLimits/read"] != "accountId" {
		t.Fatal("certified key mismatch", f.Certified)
	}
	if got := string(codexWorkspaceAccountKey(json.RawMessage(`{"workspaceRouting":{"chatgptAccountId":"k"}}`))); got != "k" {
		t.Fatal("extractor does not read the certified key", got)
	}
}
