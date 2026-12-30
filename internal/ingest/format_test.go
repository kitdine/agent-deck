package ingest

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

var registryClients = []string{"codex", "claude", "antigravity", ""}

func TestFormatRegistryOwnsNestedCollections(t *testing.T) {
	for _, boundary := range []string{"constructor", "Formats", "Format", "DefaultFormat", "Resolve"} {
		for _, field := range []string{"domains", "revisions", "steps"} {
			t.Run(boundary+"/"+field, func(t *testing.T) {
				formats := builtinFormats()
				registry := MustRegistry(formats...)
				var exposed Format
				switch boundary {
				case "constructor":
					exposed = formats[1]
				case "Formats":
					exposed = registry.Formats()[1]
				case "Format":
					exposed, _ = registry.Format(FormatClaudeProjectJSONL)
				case "DefaultFormat":
					exposed, _ = registry.DefaultFormat(sourceid.Claude)
				case "Resolve":
					exposed, _ = registry.Resolve(sourceid.Claude, FormatClaudeProjectJSONL)
				}
				switch field {
				case "domains":
					exposed.Domains[0] = DomainSession
				case "revisions":
					exposed.Revisions[DomainUsage] = Revision{Current: 101}
				case "steps":
					exposed.Revisions[DomainUsage].Steps[0].Class = ReplayFull
				}
				current, _ := registry.Format(FormatClaudeProjectJSONL)
				revision := current.Revisions[DomainUsage]
				if !current.Serves(DomainUsage) || revision.Current != 17 || !revision.FactsOnly(7) {
					t.Fatalf("caller changed registry: domains = %v, usage revision = %+v", current.Domains, revision)
				}
			})
		}
	}
	for _, client := range []string{"claude", ""} {
		registry := MustRegistry(builtinFormats()...)
		revision := registry.ClientRevision(client, DomainUsage)
		revision.Steps[0].Class = ReplayFull
		if !registry.ClientRevision(client, DomainUsage).FactsOnly(8) {
			t.Errorf("caller changed ClientRevision(%q) steps", client)
		}
	}
}

func TestFormatRegistryBuiltinSourceIssueHooks(t *testing.T) {
	const home = "/fixture/account"
	for _, tc := range []struct{ format, stored, category, display string }{
		{FormatCodexRollout, home + "/.codex/sessions/year/rollout.jsonl", "codex_active", ".codex/sessions/year/rollout.jsonl"},
		{FormatCodexRollout, unlistedPath("codex", home+"/.codex/sessions/group.jsonl"), "codex_active", ".codex/sessions/group.jsonl/"},
		{FormatCodexRollout, home + "/.codex/archived_sessions/rollout.jsonl", "codex_archive", ".codex/archived_sessions/rollout.jsonl"},
		{FormatCodexRollout, home + "/.codex/sessions-old/rollout.jsonl", "transcript", "rollout.jsonl"},
		{FormatClaudeProjectJSONL, home + "/.claude/projects/p/session.jsonl", "claude_project", ".claude/projects/p/session.jsonl"},
		{FormatClaudeModelCalls, home + "/.claude/projects/p/s/subagents/model-calls/calls.jsonl.record", "claude_project", ".claude/projects/p/s/subagents/model-calls/calls.jsonl.record"},
		{FormatAntigravityTranscript, home + "/.gemini/antigravity-cli/brain/session/transcript.jsonl", "transcript", "transcript.jsonl"},
		{FormatCodexOTel, "otel:codex/thread", "transcript", "thread"},
	} {
		t.Run(tc.format+"/"+tc.display, func(t *testing.T) {
			format, ok := DefaultRegistry().Format(tc.format)
			if !ok || format.Category == nil || format.Display == nil {
				t.Fatal("registered format is missing a source issue hook")
			}
			key := sourceid.Key{Client: format.Client, Kind: format.Kind, Stored: tc.stored}
			if got := format.Category(key); got != tc.category {
				t.Errorf("category = %q, want %q", got, tc.category)
			}
			if got := format.Display(home, key); got != tc.display {
				t.Errorf("display = %q, want %q", got, tc.display)
			}
		})
	}
}

func TestFormatRegistryBuiltinRevisionsAreThePreRegistryValues(t *testing.T) {
	type want struct {
		client      sourceid.Client
		kind        sourceid.Kind
		domains     []Domain
		usage       *Revision
		session     Revision
		factsFrom   []int
		usageFamily bool
		gone        bool
		whole       bool
	}
	wants := map[string]want{
		FormatCodexRollout: {sourceid.Codex, sourceid.Transcript, []Domain{DomainUsage, DomainSession},
			&Revision{Current: 16, CompatibleSince: 16}, Revision{Current: 7, CompatibleSince: 7}, nil, true, true, false},
		FormatClaudeProjectJSONL: {sourceid.Claude, sourceid.Transcript, []Domain{DomainUsage, DomainSession},
			&Revision{Current: 17, CompatibleSince: 9}, Revision{Current: 6, CompatibleSince: 6}, []int{7, 8}, true, true, false},
		FormatClaudeModelCalls: {sourceid.Claude, sourceid.Sidecar, []Domain{DomainUsage},
			&Revision{Current: 1, CompatibleSince: 1}, Revision{}, nil, false, true, true},
		FormatAntigravityTranscript: {sourceid.Antigravity, sourceid.Conversation, []Domain{DomainUsage, DomainSession},
			&Revision{Current: 16, CompatibleSince: 9}, Revision{Current: 6, CompatibleSince: 6}, []int{8}, true, true, false},
		FormatCodexOTel: {sourceid.Codex, sourceid.Telemetry, []Domain{DomainSession},
			nil, Revision{Current: 6, CompatibleSince: 6}, nil, false, false, false},
		FormatOpenCodeSQLite: {sourceid.OpenCode, sourceid.DBSession, []Domain{DomainUsage},
			&Revision{Current: 2, CompatibleSince: 2}, Revision{}, nil, false, false, true},
	}
	formats := DefaultRegistry().Formats()
	if len(formats) != len(wants) {
		t.Fatalf("registered %d formats, want %d", len(formats), len(wants))
	}
	for _, format := range formats {
		w, ok := wants[format.ID]
		if !ok {
			t.Fatalf("unexpected format %q", format.ID)
		}
		if format.Client != w.client || format.Kind != w.kind || !reflect.DeepEqual(format.Domains, w.domains) || format.FullOnChange != w.whole {
			t.Errorf("%s identity = %s/%s %v fullOnChange=%t", format.ID, format.Client, format.Kind, format.Domains, format.FullOnChange)
		}
		if (format.UsageFamily != nil) != w.usageFamily || (format.Gone != nil) != w.gone || format.CompareUsage != nil {
			t.Errorf("%s hooks family=%t gone=%t compare=%t", format.ID, format.UsageFamily != nil, format.Gone != nil, format.CompareUsage != nil)
		}
		usage, served := format.Revisions[DomainUsage]
		if served != (w.usage != nil) || served && (usage.Current != w.usage.Current || usage.CompatibleSince != w.usage.CompatibleSince) {
			t.Errorf("%s usage revision = %+v served=%t", format.ID, usage, served)
		}
		var factsFrom []int
		for v := ReplayMarker; v <= 17; v++ {
			if served && usage.FactsOnly(v) {
				factsFrom = append(factsFrom, v)
			}
		}
		if !reflect.DeepEqual(factsFrom, w.factsFrom) {
			t.Errorf("%s facts-only revisions = %v, want %v", format.ID, factsFrom, w.factsFrom)
		}
		if session := format.Revisions[DomainSession]; session.Current != w.session.Current || session.CompatibleSince != w.session.CompatibleSince || len(session.Steps) != 0 {
			t.Errorf("%s session revision = %+v", format.ID, session)
		}
	}
	for client, id := range map[sourceid.Client]string{sourceid.Codex: FormatCodexRollout, sourceid.Claude: FormatClaudeProjectJSONL, sourceid.Antigravity: FormatAntigravityTranscript, sourceid.OpenCode: FormatOpenCodeSQLite} {
		if format, ok := DefaultRegistry().DefaultFormat(client); !ok || format.ID != id {
			t.Errorf("default format of %s = %q %t, want %q", client, format.ID, ok, id)
		}
	}
	if _, ok := DefaultRegistry().DefaultFormat(""); ok {
		t.Error("a row without a client has a default format")
	}
	if format, ok := DefaultRegistry().Resolve(sourceid.Claude, FormatCodexOTel); ok {
		t.Errorf("a Claude row resolved the Codex format %q", format.ID)
	}
	if format, ok := DefaultRegistry().Resolve(sourceid.Codex, FormatCodexOTel); !ok || format.Kind != sourceid.Telemetry {
		t.Errorf("Codex telemetry format did not resolve: %+v %t", format, ok)
	}
}

func TestFormatRegistryRejectsInvalidRegistrations(t *testing.T) {
	valid := func() Format {
		return Format{ID: "x/v1", Client: sourceid.Claude, Kind: sourceid.Sidecar, Domains: []Domain{DomainUsage},
			Revisions: map[Domain]Revision{DomainUsage: {Current: 2, CompatibleSince: 1}}}
	}
	if _, err := NewRegistry(valid()); err != nil {
		t.Fatalf("valid format rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Format){
		"empty id":          func(f *Format) { f.ID = "" },
		"unknown client":    func(f *Format) { f.Client = "other" },
		"unknown kind":      func(f *Format) { f.Kind = "file" },
		"no domain":         func(f *Format) { f.Domains = nil },
		"invalid domain":    func(f *Format) { f.Domains = []Domain{"search"} },
		"repeated domain":   func(f *Format) { f.Domains = []Domain{DomainUsage, DomainUsage} },
		"missing revision":  func(f *Format) { f.Domains = []Domain{DomainUsage, DomainSession} },
		"undeclared domain": func(f *Format) { f.Revisions[DomainSession] = Revision{Current: 1, CompatibleSince: 1} },
		"inverted revision": func(f *Format) { f.Revisions[DomainUsage] = Revision{Current: 1, CompatibleSince: 2} },
		"negative revision": func(f *Format) { f.Revisions[DomainUsage] = Revision{Current: 1, CompatibleSince: -1} },
		"step not below": func(f *Format) {
			f.Revisions[DomainUsage] = Revision{Current: 2, CompatibleSince: 1, Steps: []ReplayStep{{FromMin: 0, FromMax: 1, Class: ReplayFull}}}
		},
		"step inverted": func(f *Format) {
			f.Revisions[DomainUsage] = Revision{Current: 3, CompatibleSince: 3, Steps: []ReplayStep{{FromMin: 2, FromMax: 1, Class: ReplayFull}}}
		},
		"step marker": func(f *Format) {
			f.Revisions[DomainUsage] = Revision{Current: 3, CompatibleSince: 3, Steps: []ReplayStep{{FromMin: ReplayMarker, FromMax: 1, Class: ReplayFull}}}
		},
		"step without class": func(f *Format) {
			f.Revisions[DomainUsage] = Revision{Current: 3, CompatibleSince: 3, Steps: []ReplayStep{{FromMin: 0, FromMax: 1}}}
		},
	} {
		format := valid()
		mutate(&format)
		if _, err := NewRegistry(format); err == nil {
			t.Errorf("%s: registration accepted", name)
		}
	}
	if _, err := NewRegistry(valid(), valid()); err == nil {
		t.Error("duplicate format ID accepted")
	}
}

func TestFormatRegistryRevisionNeverStepsTheReplayMarker(t *testing.T) {
	// A Revision built outside the registry may cover the marker; the marker
	// still means recovery, never a facts-only upgrade.
	revision := Revision{Current: 3, CompatibleSince: 3, Steps: []ReplayStep{{FromMin: ReplayMarker, FromMax: 2, Class: ReplayFactsOnly}}}
	if _, ok := revision.Step(ReplayMarker); ok || revision.FactsOnly(ReplayMarker) || !revision.FactsOnly(0) {
		t.Fatalf("marker step=%t facts(-1)=%t facts(0)=%t", ok, revision.FactsOnly(ReplayMarker), revision.FactsOnly(0))
	}
	if _, ok := revision.Step(3); ok {
		t.Fatal("a current revision has an upgrade step")
	}
}

// raised copies the built-in formats and changes one revision of one format.
func raised(t *testing.T, id string, domain Domain, revision Revision) *Registry {
	t.Helper()
	formats := builtinFormats()
	for i := range formats {
		if formats[i].ID == id {
			formats[i].Revisions[domain] = revision
		}
	}
	registry, err := NewRegistry(formats...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestFormatRegistryRaisingOneFormatInOneDomainChangesNothingElse(t *testing.T) {
	for _, change := range []struct {
		name     string
		id       string
		client   string
		domain   Domain
		revision Revision
	}{
		{"claude usage", FormatClaudeProjectJSONL, "claude", DomainUsage, Revision{Current: 18, CompatibleSince: 18, Steps: []ReplayStep{{FromMin: 9, FromMax: 17, Class: ReplayFull}}}},
		{"claude session", FormatClaudeProjectJSONL, "claude", DomainSession, Revision{Current: 7, CompatibleSince: 7}},
		{"codex usage", FormatCodexRollout, "codex", DomainUsage, Revision{Current: 17, CompatibleSince: 17}},
		{"antigravity session", FormatAntigravityTranscript, "antigravity", DomainSession, Revision{Current: 7, CompatibleSince: 7}},
	} {
		t.Run(change.name, func(t *testing.T) {
			before, after := DefaultRegistry(), raised(t, change.id, change.domain, change.revision)
			changed := 0
			for _, client := range append(registryClients, "opencode") {
				for _, domain := range []Domain{DomainUsage, DomainSession} {
					target := client == change.client && domain == change.domain
					old, now := before.ClientRevision(client, domain), after.ClientRevision(client, domain)
					for v := ReplayMarker; v <= 17; v++ {
						row := SourceRow{Key: sourceid.Key{Client: sourceid.Client(client)}, Revision: v}
						inputs := ReplayInputs{Content: ContentUnchanged}
						same := old.Current == now.Current && old.Outdated(v) == now.Outdated(v) && old.FactsOnly(v) == now.FactsOnly(v) &&
							reflect.DeepEqual(before.ReplayFor(row, domain, inputs), after.ReplayFor(row, domain, inputs))
						if !target && !same {
							t.Fatalf("%s %s revision %d changed", client, domain, v)
						}
						if target && !same {
							changed++
						}
					}
				}
			}
			if changed == 0 {
				t.Fatal("the raised revision changed no decision")
			}
			// The format's other formats of the same client keep their revisions.
			for _, format := range after.Formats() {
				original, _ := before.Format(format.ID)
				for domain, revision := range format.Revisions {
					if (format.ID != change.id || domain != change.domain) && !sameRegistryRevision(revision, original.Revisions[domain]) {
						t.Fatalf("%s %s revision changed to %+v", format.ID, domain, revision)
					}
				}
			}
		})
	}
}

// Function values cannot be compared with DeepEqual. Registration copies
// steps verbatim, so compare the registered selectors as well as the data.
func sameRegistryRevision(a, b Revision) bool {
	return a.Current == b.Current && a.CompatibleSince == b.CompatibleSince &&
		slices.EqualFunc(a.Steps, b.Steps, func(x, y ReplayStep) bool {
			return x.FromMin == y.FromMin && x.FromMax == y.FromMax && x.Class == y.Class &&
				reflect.ValueOf(x.Select).Pointer() == reflect.ValueOf(y.Select).Pointer()
		})
}

func legacySourceClient(home, path string) string {
	if AntigravitySourceClient(home, path) {
		return Antigravity
	}
	return sourceRoot(home, path).client
}

func legacyDiscoveredSourceGone(home, path string, observed map[string]bool, stat func(string) (os.FileInfo, error)) bool {
	client := legacySourceClient(home, path)
	if client == Antigravity {
		return AntigravityGone(home, path, observed)
	}
	return SourceGone(client, path, observed, stat)
}

func TestFormatRegistrySourceClientAndGoneMatchLegacyDispatch(t *testing.T) {
	home := t.TempDir()
	if physical, err := filepath.EvalSymlinks(home); err == nil {
		home = physical
	}
	roots := fixture.Roots(t, home)
	acp := fixture.ACPRoot(t, home, acpAlpha)
	present := []string{
		filepath.Join(home, ".codex", "sessions", "2026", "a.jsonl"),
		filepath.Join(home, ".codex", "archived_sessions", "b.jsonl.zst"),
		filepath.Join(home, ".claude", "projects", "p", "c.jsonl"),
		fixture.Log(t, roots[0], "kept", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, "")),
		fixture.Log(t, acp, "acp-kept", platform.AntigravityPrimaryLog, fixture.Planner(1, 5, "")),
	}
	for _, path := range present[:3] {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := append([]string{}, present...)
	paths = append(paths,
		filepath.Join(home, ".codex", "sessions", "2026", "gone.jsonl"),
		filepath.Join(home, ".codex", "archived_sessions", "gone.jsonl"),
		filepath.Join(home, ".claude", "projects", "p", "gone.jsonl"),
		filepath.Join(home, ".claude", "projects", "unlisted", "gone.jsonl"),
		platform.AntigravityLogPath(roots[1], "gone", platform.AntigravityPrimaryLog),
		platform.AntigravityLogPath(acp, "gone", platform.AntigravityPrimaryLog),
		roots[2], acp,
		filepath.Join(home, ".codex", "sessions"),
		filepath.Join(home, "elsewhere", "d.jsonl"),
		"otel:observation", "otel:codex/s", "agentdeck://replace-documents",
		"detached:claude:"+strings.Repeat("0", 64), "opencode:db-session:L:E",
		".codex/sessions/relative.jsonl", "",
	)
	observedSets := []map[string]bool{
		nil,
		{filepath.Join(home, ".claude", "projects", "unlisted"): true},
		{roots[1]: true},
		{present[0]: false},
	}
	for _, h := range []string{home, "", filepath.Join(home, "missing-home")} {
		for _, path := range paths {
			if got, want := SourceClient(h, path), legacySourceClient(h, path); got != want {
				t.Errorf("SourceClient(%q, %q) = %q, want %q", h, path, got, want)
			}
			for i, observed := range observedSets {
				if got, want := DiscoveredSourceGone(h, path, observed, os.Stat), legacyDiscoveredSourceGone(h, path, observed, os.Stat); got != want {
					t.Errorf("DiscoveredSourceGone(%q, %q, set %d) = %t, want %t", h, path, i, got, want)
				}
			}
		}
	}
	// The fixture must exercise every dispatch branch, so the comparison
	// above cannot pass on paths that all resolve to one client.
	seen := map[string]bool{}
	gone := map[bool]bool{}
	for _, path := range paths {
		seen[SourceClient(home, path)] = true
		gone[DiscoveredSourceGone(home, path, nil, os.Stat)] = true
	}
	for _, client := range registryClients {
		if !seen[client] {
			t.Errorf("no fixture path resolved to client %q", client)
		}
	}
	if !gone[true] || !gone[false] {
		t.Errorf("fixture gone outcomes = %v, want both", gone)
	}
}
