package sourceid_test

import (
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestLookupClient(t *testing.T) {
	tests := []struct {
		name string
		want sourceid.Client
	}{
		{"codex", sourceid.Codex},
		{"claude", sourceid.Claude},
		{"antigravity", sourceid.Antigravity},
		{"opencode", sourceid.OpenCode},
		{"", ""},
		{"Codex", ""},
		{"codex ", ""},
		{"otel", ""},
		{"agentdeck", ""},
		{"detached", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := sourceid.LookupClient(tt.name); got != tt.want || ok != (tt.want != "") {
				t.Fatalf("LookupClient(%q) = (%q, %t), want (%q, %t)", tt.name, got, ok, tt.want, tt.want != "")
			}
			if tt.want != "" && string(tt.want) != tt.name {
				t.Fatalf("client constant = %q, want %q", tt.want, tt.name)
			}
		})
	}
}

func TestPathKey(t *testing.T) {
	tests := []struct {
		name   string
		client sourceid.Client
		kind   sourceid.Kind
		path   string
		valid  bool
	}{
		{"transcript", sourceid.Codex, "transcript", "/fixture/.codex/sessions/rollout.jsonl", true},
		{"conversation", sourceid.Antigravity, "conversation", "/fixture/.gemini/antigravity-cli/brain/session/.system_generated/logs/transcript.jsonl", true},
		{"sidecar", sourceid.Claude, "sidecar", "/fixture/projects//x/subagents/model-calls/calls.jsonl.record", true},
		{"relative", sourceid.Claude, "transcript", "projects/claude.jsonl", false},
		{"nul", sourceid.Claude, "transcript", "/projects/a\x00b.jsonl", false},
		{"reserved", sourceid.Codex, "transcript", "otel:obs", false},
		{"logical", sourceid.OpenCode, "transcript", "opencode:db-session:L:abc", false},
		{"db-kind", sourceid.OpenCode, "db-session", "/db", false},
		{"telemetry-kind", sourceid.Codex, "telemetry", "/file", false},
		{"unknown-client", "other", "transcript", "/file", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := sourceid.Key{}
			if tt.valid {
				want = sourceid.Key{Client: tt.client, Kind: tt.kind, Stored: tt.path}
			}
			if got := sourceid.PathKey(tt.client, tt.kind, tt.path); got != want {
				t.Fatalf("PathKey = %#v, want %#v", got, want)
			}
		})
	}
}

func TestLogicalKey(t *testing.T) {
	const prefix = "opencode:db-session:"
	session := strings.Repeat("a", 512-len(prefix)-len("lineage:"))
	tests := []struct {
		name     string
		segments []string
		want     string
	}{
		{"grammar", []string{"L9.z_~-", "c2Vzc2lvbg"}, prefix + "L9.z_~-:c2Vzc2lvbg"},
		{"512-bytes", []string{"lineage", session}, prefix + "lineage:" + session},
		{"513-bytes", []string{"lineage", session + "a"}, ""},
		{"no-locator", nil, ""},
		{"empty-segment", []string{"L", ""}, ""},
		{"colon", []string{"L", "two:segments"}, ""},
		{"space", []string{"L", "my project"}, ""},
		{"padding", []string{"L", "YWJj="}, ""},
		{"unicode", []string{"L", "résumé"}, ""},
		{"home-path", []string{"L", "/Users/fixture/project"}, ""},
		{"relative-home-path", []string{"L", "~/project"}, ""},
		{"backslash", []string{"L", `folder\file`}, ""},
		{"windows-home-path", []string{"L", `C:\Users\fixture\project`}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := sourceid.Key{}
			if tt.want != "" {
				want = sourceid.Key{Client: sourceid.OpenCode, Kind: "db-session", Stored: tt.want}
			}
			got, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, tt.segments...)
			if got != want || (err == nil) != (tt.want != "") {
				t.Fatalf("LogicalKey = (%#v, %v), want key %#v and success %t", got, err, want, tt.want != "")
			}
		})
	}
	for _, tt := range []struct {
		client sourceid.Client
		kind   sourceid.Kind
	}{
		{"unknown", sourceid.DBSession},
		{sourceid.Claude, sourceid.Sidecar},
		{sourceid.Codex, sourceid.Telemetry},
	} {
		if got, err := sourceid.LogicalKey(tt.client, tt.kind, "L", "abc"); got != (sourceid.Key{}) || err == nil {
			t.Errorf("LogicalKey(%q, %q) = (%#v, %v), want zero Key and error", tt.client, tt.kind, got, err)
		}
	}
}

func TestStoredKeySpellings(t *testing.T) {
	const logicalPrefix = "opencode:db-session:L:"
	maxLogical := logicalPrefix + strings.Repeat("x", 512-len(logicalPrefix))
	tests := []struct {
		name   string
		stored string
		row    sourceid.RowIdentity
		client sourceid.Client
		kind   sourceid.Kind
	}{
		{"path-shaped-like-reserved", "/otel:obs", sourceid.RowIdentity{Client: sourceid.Claude, Kind: sourceid.Sidecar}, sourceid.Claude, "sidecar"},
		{"logical", "opencode:db-session:L:abc", sourceid.RowIdentity{}, sourceid.OpenCode, "db-session"},
		{"logical-single-segment", "opencode:db-session:abc", sourceid.RowIdentity{}, sourceid.OpenCode, "db-session"},
		{"logical-with-kind", "opencode:db-session:L:abc", sourceid.RowIdentity{Kind: sourceid.DBSession}, sourceid.OpenCode, "db-session"},
		{"logical-max-length", maxLogical, sourceid.RowIdentity{}, sourceid.OpenCode, "db-session"},
		{"logical-oversize", maxLogical + "a", sourceid.RowIdentity{}, "", ""},
		{"logical-missing-locator", "opencode:db-session", sourceid.RowIdentity{}, "", ""},
		{"logical-shaped-like-reserved", "opencode:db-session:otel:obs", sourceid.RowIdentity{}, sourceid.OpenCode, "db-session"},
		{"otel-observation", "otel:obs", sourceid.RowIdentity{}, sourceid.Codex, "telemetry"},
		{"otel-projection", "otel:codex/session", sourceid.RowIdentity{}, sourceid.Codex, "telemetry"},
		{"otel-projection-session-with-slash", "otel:codex/team/session", sourceid.RowIdentity{}, sourceid.Codex, "telemetry"},
		{"otel-projection-explicit-client", "otel:claude/session", sourceid.RowIdentity{Kind: sourceid.Telemetry}, sourceid.Claude, "telemetry"},
		{"synthetic-explicit-client", "agentdeck://replace-documents", sourceid.RowIdentity{Client: sourceid.Claude}, sourceid.Claude, ""},
		{"synthetic-shared-across-clients", "agentdeck://replace-documents", sourceid.RowIdentity{}, "", ""},
		{"unknown-logical-client", "future:db-session:L:abc", sourceid.RowIdentity{Client: sourceid.OpenCode}, "", ""},
		{"unknown-logical-kind", "opencode:transcript:L:abc", sourceid.RowIdentity{}, "", ""},
		{"malformed-logical", "opencode:db-session:L::abc", sourceid.RowIdentity{}, "", ""},
		{"empty-otel", "otel:", sourceid.RowIdentity{}, "", ""},
		{"empty-projection-session", "otel:codex/", sourceid.RowIdentity{}, "", ""},
		{"unknown-otel-client", "otel:unknown/session", sourceid.RowIdentity{}, "", ""},
		{"empty-synthetic", "agentdeck://", sourceid.RowIdentity{Client: sourceid.Claude}, "", ""},
		{"detached-with-kind", detachedA, sourceid.RowIdentity{Kind: sourceid.Transcript}, sourceid.Codex, "transcript"},
		{"detached-without-kind", detachedA, sourceid.RowIdentity{}, sourceid.Codex, ""},
		{"malformed-detached", "detached:codex:abc", sourceid.RowIdentity{}, "", ""},
		{"uppercase-detached-digest", "detached:codex:" + strings.Repeat("A", 64), sourceid.RowIdentity{}, "", ""},
		{"non-hex-detached-digest", "detached:codex:" + strings.Repeat("g", 64), sourceid.RowIdentity{}, "", ""},
		{"unknown-detached-client", strings.Replace(detachedA, "codex", "unknown", 1), sourceid.RowIdentity{}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertStored(t, tt.stored, tt.row, tt.client, tt.kind)
		})
	}
}

func TestParseStoredLegacy(t *testing.T) {
	const home = "/fixture/nested/account"
	discovery := sourceid.RowIdentity{Home: home}
	agy := sourceid.RowIdentity{Identity: "agy:native:0123456789"}
	const generationDigest = "b369840d1e80a2acf4496db8c5b3d36257a5d0de66fd95451a867a8f9cd256f8"
	codexEvents := sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Codex, sourceid.Codex}}
	claudeEvents := sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Claude, sourceid.Claude}}
	claudeSidecar := sourceid.RowIdentity{
		Home: home, Client: sourceid.Claude, Kind: sourceid.Sidecar, EventClients: []sourceid.Client{sourceid.Claude},
	}
	tests := []struct {
		name   string
		stored string
		row    sourceid.RowIdentity
		client sourceid.Client
		kind   sourceid.Kind
	}{
		{"agy-identity", "/fixture/replica/file", agy, sourceid.Antigravity, "conversation"},
		{"agy-log-identity", "/fixture/restored/transcript.jsonl", sourceid.RowIdentity{Identity: "agy:16777221:9472:" + generationDigest}, sourceid.Antigravity, "conversation"},
		{"agy-summary-identity", "/fixture/restored/transcript.jsonl", sourceid.RowIdentity{Identity: "agy:summary:" + generationDigest}, sourceid.Antigravity, "conversation"},
		{"empty-agy-identity", "/fixture/replica/file", sourceid.RowIdentity{Identity: "agy:"}, "", ""},
		{"codex-active", home + "/.codex/sessions/2026/12/rollout.jsonl", discovery, sourceid.Codex, "transcript"},
		{"codex-archive", home + "/.codex/archived_sessions/rollout.jsonl.zst", discovery, sourceid.Codex, "transcript"},
		{"claude", home + "/.claude/projects/project/session.jsonl", discovery, sourceid.Claude, "transcript"},
		{"antigravity-native", home + "/.gemini/antigravity-cli/brain/session/.system_generated/logs/transcript.jsonl", discovery, sourceid.Antigravity, "conversation"},
		{"antigravity-acp", home + "/.t3/userdata/providers/antigravity/.agentdeck-acp/record/transcript.jsonl", discovery, sourceid.Antigravity, "conversation"},
		{"exact-key-event-agreement", "/fixture/restored/source", codexEvents, sourceid.Codex, "transcript"},
		{"claude-events", "/fixture/restored/source", claudeEvents, sourceid.Claude, "transcript"},
		{"claude-sidecar", home + "/.claude/projects/p/subagents/model-calls/calls.jsonl.record", claudeSidecar, sourceid.Claude, "sidecar"},
		{"unrecognized-path", home + "/other/file.jsonl", discovery, "", ""},
		{"root-lookalike", home + "/.codex/sessions-copy/rollout.jsonl", discovery, "", ""},
		{"different-home", "/fixture/nested/account-copy/.claude/projects/file", discovery, "", ""},
		{"nested-false-root", home + "/vendor/.codex/sessions/rollout.jsonl", discovery, "", ""},
		{"escaped-root", home + "/.codex/sessions/../../other/file", discovery, "", ""},
		{"no-home", home + "/.claude/projects/file", sourceid.RowIdentity{}, "", ""},
		{"relative-home", home + "/.claude/projects/file", sourceid.RowIdentity{Home: "fixture/nested/account"}, "", ""},
		{"malformed-home", home + "/.claude/projects/file", sourceid.RowIdentity{Home: home + "/\x00/.."}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertStored(t, tt.stored, tt.row, tt.client, tt.kind)
		})
	}
}

func TestParseStoredNativeRootFailures(t *testing.T) {
	const home = "/fixture/nested/account"
	for _, tt := range []struct {
		name, stored, home string
		client             sourceid.Client
		kind               sourceid.Kind
	}{
		{"cli-root", home + "/.gemini/antigravity-cli", home, sourceid.Antigravity, "conversation"},
		{"desktop-root", home + "/.gemini/antigravity", home, sourceid.Antigravity, "conversation"},
		{"ide-root", home + "/.gemini/antigravity-ide", home, sourceid.Antigravity, "conversation"},
		{"lookalike-root", home + "/.gemini/antigravity-cli-copy", home, "", ""},
		{"other-home", home + "-copy/.gemini/antigravity-cli", home, "", ""},
		{"missing-home", home + "/.gemini/antigravity-cli", "", "", ""},
		{"non-exact-native-root", home + "/.gemini/antigravity-cli/.", home, "", ""},
		{"codex-root", home + "/.codex/sessions", home, "", ""},
		{"claude-root", home + "/.claude/projects", home, "", ""},
		{"acp-container", home + "/.t3/userdata/providers/antigravity", home, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertStored(t, tt.stored, sourceid.RowIdentity{Identity: "unreadable", Home: tt.home}, tt.client, tt.kind)
		})
	}
}

func TestParseStoredRejectsConflictingEvidence(t *testing.T) {
	tests := []struct {
		name   string
		stored string
		row    sourceid.RowIdentity
	}{
		{"events", "/fixture/file", sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Codex, sourceid.Claude}}},
		{"unknown-event", "/fixture/file", sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Codex, "other"}}},
		{"blank-event", "/fixture/file", sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Codex, ""}}},
		{"root-and-events", "/fixture/.claude/projects/file", sourceid.RowIdentity{Home: "/fixture", EventClients: []sourceid.Client{sourceid.Codex}}},
		{"client-column-and-agy", "/fixture/file", sourceid.RowIdentity{Client: sourceid.Codex, Identity: "agy:native:proof"}},
		{"otel-and-agy", "otel:obs", sourceid.RowIdentity{Identity: "agy:native:proof"}},
		{"synthetic-and-agy", "agentdeck://replace-documents", sourceid.RowIdentity{Identity: "agy:native:proof"}},
		{"otel-and-events", "otel:obs", sourceid.RowIdentity{EventClients: []sourceid.Client{sourceid.Claude}}},
		{"logical-client-column", "opencode:db-session:L:abc", sourceid.RowIdentity{Client: sourceid.Codex}},
		{"logical-kind-column", "opencode:db-session:L:abc", sourceid.RowIdentity{Kind: sourceid.Sidecar}},
		{"unknown-kind-column", "agentdeck://replace-documents", sourceid.RowIdentity{Client: sourceid.Claude, Kind: "other"}},
		{"kind-incompatible-with-path", "/fixture/file", sourceid.RowIdentity{Client: sourceid.OpenCode, Kind: sourceid.DBSession}},
		{"no-default-kind-for-opencode-path", "/fixture/file", sourceid.RowIdentity{Client: sourceid.OpenCode}},
		{"detached-client-column", detachedA, sourceid.RowIdentity{Client: sourceid.Claude}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertStored(t, tt.stored, tt.row, "", "")
		})
	}
}

const detachedA = "detached:codex:b369840d1e80a2acf4496db8c5b3d36257a5d0de66fd95451a867a8f9cd256f8"

func TestDetached(t *testing.T) {
	const detachedB = "detached:codex:14393dba6d685c983852337b68673d0a1979c07f5f0b468b098ed14c2bce1ea8"
	const detachedSidecar = "detached:claude:a3c2e6155a8ac0301b4da9fbf6605a3a3b1156d13760bbe880182024a1b50fc2"
	for _, tt := range []struct {
		name, stored string
		client       sourceid.Client
		kind         sourceid.Kind
		want         string
	}{
		{"codex-a", "/fixtures/a.jsonl", sourceid.Codex, "transcript", detachedA},
		{"codex-b", "/fixtures/b.jsonl", sourceid.Codex, "transcript", detachedB},
		{"claude-sidecar", "/fixtures/.claude/projects/p/subagents/model-calls/calls.jsonl.record", sourceid.Claude, "sidecar", detachedSidecar},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := sourceid.PathKey(tt.client, tt.kind, tt.stored)
			want := sourceid.Key{Client: tt.client, Kind: tt.kind, Stored: tt.want}
			for attempt := 1; attempt <= 2; attempt++ {
				if got := sourceid.Detached(original); got != want {
					t.Errorf("Detached(%q), attempt %d = %#v, want %#v", tt.stored, attempt, got, want)
				}
			}
		})
	}
	for _, original := range []sourceid.Key{
		{Client: "other", Kind: sourceid.Transcript, Stored: "/fixtures/a.jsonl"},
		{Client: sourceid.Codex, Kind: sourceid.Transcript},
	} {
		if got := sourceid.Detached(original); got != (sourceid.Key{}) {
			t.Errorf("Detached(%#v) = %#v, want zero Key", original, got)
		}
	}
}

func assertStored(t *testing.T, stored string, row sourceid.RowIdentity, client sourceid.Client, kind sourceid.Kind) {
	t.Helper()
	want := sourceid.Key{}
	if client != "" {
		want = sourceid.Key{Client: client, Kind: kind, Stored: stored}
	}
	if got, ok := sourceid.ParseStored(stored, row); got != want || ok != (client != "") {
		t.Fatalf("ParseStored(%q, %#v) = (%#v, %t), want (%#v, %t)", stored, row, got, ok, want, client != "")
	}
}
