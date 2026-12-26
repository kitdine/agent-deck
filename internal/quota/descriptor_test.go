package quota

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestQuotaDescriptor(t *testing.T) {
	claude, _ := descriptorFor(ClientClaude)
	want := map[Client]quotaDescriptor{
		ClientCodex: {
			shapes:   map[Source]string{SourceCodex: reflect.TypeFor[codexRateLimitsResult]().Name()},
			failures: []string{CodexFailureMalformed.String()},
		},
		ClientClaude: {
			shapes: map[Source]string{
				SourceClaudeLocalCache: claude.shapes[SourceClaudeLocalCache],
				SourceClaudeProse:      claudeProseLinePattern.String(),
			},
			failures: []string{string(DetailShapeInvalid), string(DetailMissingLine)},
		},
		ClientAntigravity: {
			shapes: map[Source]string{
				SourceAntigravityQuota:      registeredAntigravityProfiles.usage.id,
				SourceAntigravityStatusLine: reflect.TypeFor[antigravityStatusLineV1]().Name(),
			},
			failures: []string{string(antigravityUnsupported), string(antigravityUnknown)},
		},
	}
	for client := range want {
		if !slices.Contains(probeClients, client) {
			t.Errorf("missing probe client %q", client)
		}
	}
	for _, client := range probeClients {
		t.Run(string(client), func(t *testing.T) {
			got, ok := descriptorFor(client)
			if !ok {
				t.Fatal("missing quota descriptor")
			}
			if !maps.Equal(got.shapes, want[client].shapes) {
				t.Errorf("unexpected source shapes: %v", got.shapes)
			}
			if !slices.Equal(got.failures, want[client].failures) {
				t.Errorf("unexpected shape failures: %v", got.failures)
			}
			clear(got.shapes)
			clear(got.failures)
			again, ok := descriptorFor(client)
			if !ok || !reflect.DeepEqual(again, want[client]) {
				t.Error("descriptor changed across lookups")
			}
		})
	}
	for _, client := range []Client{"opencode", "unknown"} {
		if got, ok := descriptorFor(client); ok || !reflect.DeepEqual(got, quotaDescriptor{}) {
			t.Errorf("unexpected descriptor for %q", client)
		}
	}
}

func TestQuotaDescriptorProbeAuthority(t *testing.T) {
	// Exercise both settings paths with a selection outside the current roster.
	original := probeClients
	defer func() { probeClients = original }()
	probeClients = []Client{"fixture-quota-client", ClientClaude}
	got, err := ParseProbeClients("claude,fixture-quota-client")
	if err != nil || !slices.Equal(got, probeClients) {
		t.Fatalf("selection = %v, %v; want %v", got, err, probeClients)
	}
	s := DefaultSettings()
	s.ProbeClients = got
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.ProbeClients = []Client{ClientCodex}
	if s.Validate() == nil {
		t.Error("validated a client outside the selection")
	}
	if _, err := ParseProbeClients(string(ClientCodex)); err == nil {
		t.Error("parsed a client outside the selection")
	}
}

func TestQuotaDescriptorClaudeCacheDecoder(t *testing.T) {
	desc, _ := descriptorFor(ClientClaude)
	field := desc.shapes[SourceClaudeLocalCache]
	input := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"fixture"},%q:{"accountUuid":"fixture","fetchedAtMs":1735689600000}}`, field)
	config, err := decodeClaudeLocalConfig(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if config.usage == nil || config.usage.FetchedAtMS != 1735689600000 {
		t.Fatalf("no matching cache sample decoded from %q", field)
	}
}
