package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func claudeRow(path, session string, revision int) SourceRow {
	return SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Transcript, path), Session: session, Revision: revision}
}

func TestReplayForReasonsTakePrecedenceOverUnchangedSkip(t *testing.T) {
	current := claudeRow("/h/.claude/projects/a.jsonl", "A", 17)
	unchanged := ReplayInputs{Content: ContentUnchanged}
	if plan := ReplayFor(current, DomainUsage, unchanged); !plan.SkipBody || plan.Class != ReplayNone || len(plan.Reasons) != 0 || plan.MigrateRevision {
		t.Fatalf("unchanged current source plan = %+v, want a body skip", plan)
	}
	for name, input := range map[string]struct {
		row     SourceRow
		inputs  ReplayInputs
		class   ReplayClass
		reasons []ReplayReason
		epoch   uint64
	}{
		"forced":         {current, ReplayInputs{Content: ContentUnchanged, Forced: true}, ReplayFull, []ReplayReason{ReasonForced}, 0},
		"marker":         {claudeRow("/a", "A", ReplayMarker), unchanged, ReplayFull, []ReplayReason{ReasonRecovery}, 0},
		"pending":        {current, ReplayInputs{Content: ContentUnchanged, Pending: &PendingReplay{Reasons: []ReplayReason{ReasonEvidence}, Epoch: 4}}, ReplayFull, []ReplayReason{ReasonRecovery}, 4},
		"failure":        {current, ReplayInputs{Content: ContentUnchanged, FailureReread: true}, ReplayFull, []ReplayReason{ReasonRecovery}, 0},
		"revision":       {claudeRow("/a", "A", 3), unchanged, ReplayFull, []ReplayReason{ReasonRevision}, 0},
		"ahead":          {claudeRow("/a", "A", 18), unchanged, ReplayFull, []ReplayReason{ReasonRevision}, 0},
		"facts only":     {claudeRow("/a", "A", 8), unchanged, ReplayFactsOnly, []ReplayReason{ReasonRevision}, 0},
		"mutation":       {current, ReplayInputs{Content: ContentMutated}, ReplayFull, []ReplayReason{ReasonMutation}, 0},
		"late evidence":  {current, ReplayInputs{Content: ContentUnchanged, Evidence: true}, ReplayFull, []ReplayReason{ReasonEvidence}, 0},
		"takeover":       {current, ReplayInputs{Content: ContentUnchanged, Takeover: true}, ReplayFull, []ReplayReason{ReasonTakeover}, 0},
		"facts+mutation": {claudeRow("/a", "A", 7), ReplayInputs{Content: ContentMutated}, ReplayFull, []ReplayReason{ReasonMutation, ReasonRevision}, 0},
		"facts+evidence": {claudeRow("/a", "A", 8), ReplayInputs{Content: ContentUnchanged, Evidence: true}, ReplayFull, []ReplayReason{ReasonRevision, ReasonEvidence}, 0},
		"all": {claudeRow("/a", "A", ReplayMarker), ReplayInputs{Content: ContentMutated, Forced: true, Evidence: true, Takeover: true, Pending: &PendingReplay{Epoch: 9}},
			ReplayFull, []ReplayReason{ReasonForced, ReasonRecovery, ReasonMutation, ReasonEvidence, ReasonTakeover}, 9},
	} {
		plan := ReplayFor(input.row, DomainUsage, input.inputs)
		if plan.SkipBody || plan.Class != input.class || !reflect.DeepEqual(plan.Reasons, input.reasons) || plan.Epoch != input.epoch || plan.MigrateRevision {
			t.Errorf("%s plan = %+v, want class %d reasons %v epoch %d without a skip", name, plan, input.class, input.reasons, input.epoch)
		}
	}
	// Without a cheap content proof nothing is skipped, and an append is read
	// incrementally rather than replayed.
	for content, want := range map[ContentProof]ReplayPlan{ContentUnproven: {}, ContentAppended: {}} {
		if plan := ReplayFor(current, DomainUsage, ReplayInputs{Content: content}); !reflect.DeepEqual(plan, want) {
			t.Errorf("content %d plan = %+v, want %+v", content, plan, want)
		}
	}
}

func TestReplayForFullOnChangeTreatsAppendAsMutation(t *testing.T) {
	registry := MustRegistry(append(builtinFormats(), sidecarFormat())...)
	row := SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/s"), FormatID: "claude-test-sidecar/v1", Session: "A", Revision: 1}
	if plan := registry.ReplayFor(row, DomainUsage, ReplayInputs{Content: ContentAppended}); plan.Class != ReplayFull || !reflect.DeepEqual(plan.Reasons, []ReplayReason{ReasonMutation}) {
		t.Fatalf("appended sidecar plan = %+v", plan)
	}
	if plan := registry.ReplayFor(row, DomainSession, ReplayInputs{Content: ContentMutated, Forced: true}); !reflect.DeepEqual(plan, ReplayPlan{}) {
		t.Fatalf("usage-only format planned a session replay: %+v", plan)
	}
	if plan := registry.ReplayFor(SourceRow{Key: row.Key, FormatID: "missing/v1", Revision: 1}, DomainUsage, ReplayInputs{Forced: true}); !reflect.DeepEqual(plan, ReplayPlan{}) {
		t.Fatalf("an unregistered format planned a replay: %+v", plan)
	}
}

func TestReplayStepSelectMigratesOnlyUnselectedSourcesWithoutDependencies(t *testing.T) {
	selected := "/h/.claude/projects/selected.jsonl"
	var calls []string
	registry := raised(t, FormatClaudeProjectJSONL, DomainUsage, Revision{Current: 18, CompatibleSince: 18, Steps: []ReplayStep{{
		FromMin: 9, FromMax: 17, Class: ReplayFull,
		Select: func(row SourceRow, deps DependencySet) bool {
			calls = append(calls, row.Key.Stored)
			return row.Key.Stored == selected
		},
	}}})
	alone := func(path string) DependencySet {
		return DependencySet{Client: sourceid.Claude, Session: "S", Domain: DomainUsage, Complete: true, Members: []sourceid.Key{claudeRow(path, "S", 16).Key}}
	}
	for name, tc := range map[string]struct {
		path    string
		deps    DependencySet
		class   ReplayClass
		migrate bool
	}{
		"selected":           {selected, alone(selected), ReplayFull, false},
		"unselected alone":   {"/u", alone("/u"), ReplayNone, true},
		"unselected empty":   {"/e", DependencySet{Complete: true}, ReplayNone, true},
		"with a dependency":  {"/d", DependencySet{Complete: true, Members: []sourceid.Key{claudeRow("/d", "S", 16).Key, claudeRow("/x", "S", 16).Key}}, ReplayFull, false},
		"incomplete closure": {"/i", DependencySet{Complete: false, Members: []sourceid.Key{claudeRow("/i", "S", 16).Key}}, ReplayFull, false},
	} {
		plan := registry.ReplayFor(claudeRow(tc.path, "S", 16), DomainUsage, ReplayInputs{Content: ContentUnchanged, Dependencies: tc.deps})
		if plan.Class != tc.class || plan.MigrateRevision != tc.migrate || !reflect.DeepEqual(plan.Reasons, []ReplayReason{ReasonRevision}) || plan.SkipBody != tc.migrate {
			t.Errorf("%s plan = %+v, want class %d migrate %t", name, plan, tc.class, tc.migrate)
		}
	}
	// A reason other than the revision still replays an unselected source.
	if plan := registry.ReplayFor(claudeRow("/u", "S", 16), DomainUsage, ReplayInputs{Content: ContentUnchanged, Evidence: true, Dependencies: alone("/u")}); plan.Class != ReplayFull || plan.MigrateRevision {
		t.Errorf("late evidence on an unselected source = %+v", plan)
	}
	calls = nil
	// Sources already at the current revision, and other formats, never reach Select.
	registry.ReplayFor(claudeRow("/c", "S", 18), DomainUsage, ReplayInputs{Content: ContentUnchanged})
	registry.ReplayFor(SourceRow{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/x"), Revision: 16}, DomainUsage, ReplayInputs{Content: ContentUnchanged})
	registry.ReplayFor(claudeRow("/c", "S", 6), DomainSession, ReplayInputs{Content: ContentUnchanged})
	if len(calls) != 0 {
		t.Errorf("Select consulted for %v", calls)
	}
}

func sidecarFormat() Format {
	return Format{ID: "claude-test-sidecar/v1", Client: sourceid.Claude, Kind: sourceid.Sidecar, Domains: []Domain{DomainUsage}, FullOnChange: true,
		Revisions: map[Domain]Revision{DomainUsage: {Current: 1, CompatibleSince: 1}}}
}

func TestReplayClosureReadsOnlyTheChangedSessionMainLogAndSidecar(t *testing.T) {
	registry := MustRegistry(append(builtinFormats(), sidecarFormat())...)
	sidecar := func(path, session string) SourceRow {
		return SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, path), FormatID: "claude-test-sidecar/v1", Session: session, Revision: 1}
	}
	rows := []SourceRow{
		claudeRow("/h/.claude/projects/p/A.jsonl", "A", 16),
		sidecar("/h/.claude/projects/p/A/calls.jsonl", "A"),
		claudeRow("/h/.claude/projects/p/B.jsonl", "B", 16),
		sidecar("/h/.claude/projects/p/B/calls.jsonl", "B"),
		{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/h/.codex/sessions/A.jsonl"), Session: "A", Revision: 16},
	}
	sessionRevision := map[string]int{"/h/.claude/projects/p/A.jsonl": 6, "/h/.claude/projects/p/B.jsonl": 6, "/h/.codex/sessions/A.jsonl": 7}
	// Late evidence changed only Claude session A.
	closure := registry.Dependencies(sourceid.Claude, "A", DomainUsage, registry.Discover(DomainUsage, rows))
	if want := []string{"/h/.claude/projects/p/A.jsonl", "/h/.claude/projects/p/A/calls.jsonl"}; !closure.Complete || len(closure.Members) != 2 ||
		closure.Members[0].Stored != want[0] || closure.Members[1].Stored != want[1] {
		t.Fatalf("closure = %+v", closure)
	}
	reads := map[Domain][]string{}
	for _, domain := range []Domain{DomainUsage, DomainSession} {
		var evidence DependencySet
		if domain == DomainUsage {
			evidence = closure
		}
		for _, row := range registry.Discover(domain, rows) {
			if domain == DomainSession {
				row.Revision = sessionRevision[row.Key.Stored]
			}
			plan := registry.ReplayFor(row, domain, ReplayInputs{Content: ContentUnchanged, Evidence: evidence.Contains(row.Key),
				Dependencies: registry.Dependencies(row.Key.Client, row.Session, domain, rows)})
			if !plan.SkipBody {
				reads[domain] = append(reads[domain], row.Key.Stored)
			}
		}
	}
	if want := []string{"/h/.claude/projects/p/A.jsonl", "/h/.claude/projects/p/A/calls.jsonl"}; !reflect.DeepEqual(reads[DomainUsage], want) {
		t.Fatalf("usage reads = %v, want %v", reads[DomainUsage], want)
	}
	if len(reads[DomainSession]) != 0 {
		t.Fatalf("session reads = %v, want none", reads[DomainSession])
	}
	if deps := registry.Dependencies(sourceid.Claude, "A", DomainSession, rows); !deps.Complete || len(deps.Members) != 1 || deps.Members[0].Stored != "/h/.claude/projects/p/A.jsonl" {
		t.Fatalf("session closure = %+v, want the main log without its usage-only sidecar", deps)
	}
	if discovered := registry.Discover(DomainSession, rows); len(discovered) != 3 {
		t.Fatalf("session discovery = %+v, want the three main logs without sidecars", discovered)
	}
}

func TestReplayDependenciesStayWithinClientAndSession(t *testing.T) {
	rows := []SourceRow{
		claudeRow("/a", "S", 16),
		{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/c"), Session: "S", Revision: 16},
		claudeRow("/b", "T", 16),
		{Key: sourceid.PathKey(sourceid.Antigravity, sourceid.Conversation, "/g"), Session: "S", Revision: 16},
	}
	deps := DefaultRegistry().Dependencies(sourceid.Claude, "S", DomainUsage, rows)
	if !deps.Complete || len(deps.Members) != 1 || deps.Members[0].Stored != "/a" {
		t.Fatalf("closure = %+v, want only the Claude source of S", deps)
	}
	unknown := append(rows, SourceRow{Key: sourceid.Key{Stored: "/unknown"}, Session: "S"})
	if deps := DefaultRegistry().Dependencies(sourceid.Claude, "S", DomainUsage, unknown); deps.Complete || len(deps.Members) != 1 {
		t.Fatalf("closure with an unproven client = %+v, want incomplete", deps)
	}
	if deps := DefaultRegistry().Dependencies(sourceid.Claude, "", DomainUsage, rows); deps.Complete || len(deps.Members) != 0 {
		t.Fatalf("closure without a session = %+v", deps)
	}
	if deps := DefaultRegistry().Dependencies(sourceid.Codex, "S", DomainSession, rows); !deps.Complete || len(deps.Members) != 1 || deps.Members[0].Stored != "/c" {
		t.Fatalf("Codex session closure = %+v", deps)
	}
}

func TestReplayUnknownFormatBlocksRevisionMigration(t *testing.T) {
	formats := append(builtinFormats(), sidecarFormat())
	for _, format := range formats {
		if format.ID == FormatClaudeProjectJSONL {
			format.Revisions[DomainSession] = Revision{Current: 17, CompatibleSince: 17, Steps: []ReplayStep{{
				FromMin: 6, FromMax: 6, Class: ReplayFull,
				Select: func(SourceRow, DependencySet) bool { return false },
			}}}
		}
	}
	registry := MustRegistry(formats...)
	main := claudeRow("/home/.claude/projects/main.jsonl", "A", 6)
	sidecar := SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/home/.claude/projects/main/calls.jsonl"), Session: "A"}
	for _, tc := range []struct {
		format   string
		complete bool
	}{
		{sidecarFormat().ID, true},
		{"claude-test-sidecar/v2", false},
		{FormatCodexRollout, false},
	} {
		t.Run(tc.format, func(t *testing.T) {
			sidecar.FormatID = tc.format
			deps := registry.Dependencies(sourceid.Claude, "A", DomainSession, []SourceRow{main, sidecar})
			plan := registry.ReplayFor(main, DomainSession, ReplayInputs{Content: ContentUnchanged, Dependencies: deps})
			wantClass := ReplayFull
			if tc.complete {
				wantClass = ReplayNone
			}
			if !reflect.DeepEqual(deps.Members, []sourceid.Key{main.Key}) || deps.Complete != tc.complete ||
				plan.Class != wantClass || plan.MigrateRevision != tc.complete || plan.SkipBody != tc.complete {
				t.Fatalf("closure = %+v, replay = %+v, want complete and allowed to skip = %t", deps, plan, tc.complete)
			}
		})
	}
}

func TestFormatRegistryCompareUsageDefaultsToUnproven(t *testing.T) {
	claude := func(key string) FactIdentity {
		return FactIdentity{Client: sourceid.Claude, EventKey: key, Session: "S"}
	}
	if got := CompareUsage(claude("claude:S:m1"), FactIdentity{Client: sourceid.Codex, EventKey: "claude:S:m1", Session: "S"}, UsageEvidence{}); got.Kind != Independent {
		t.Errorf("cross-client relation = %+v, want Independent", got)
	}
	if got := CompareUsage(claude("claude:S:m1"), claude("claude:S:m1"), UsageEvidence{}); got.Kind != SameExecution {
		t.Errorf("same key relation = %+v, want SameExecution", got)
	}
	if got := CompareUsage(claude("claude:S:m1"), claude("claude:S:m2"), UsageEvidence{Refs: []EvidenceRef{{Kind: "request", Digest: "d"}}}); got.Kind != Unproven {
		t.Errorf("different keys without a hook = %+v, want Unproven", got)
	}
	if got := CompareUsage(FactIdentity{Client: sourceid.Claude}, FactIdentity{Client: sourceid.Claude}, UsageEvidence{}); got.Kind != Unproven {
		t.Errorf("empty keys = %+v, want Unproven", got)
	}
	var seen UsageEvidence
	hooked := func(kind RelationKind) *Registry {
		format := sidecarFormat()
		format.CompareUsage = func(prior, next FactIdentity, proof UsageEvidence) UsageRelation {
			seen = proof
			return UsageRelation{Kind: kind, EvidenceRef: "hook"}
		}
		return MustRegistry(format)
	}
	proof := UsageEvidence{Refs: []EvidenceRef{{Kind: "request", Digest: "d"}}}
	for kind, want := range map[RelationKind]RelationKind{SameExecution: SameExecution, Independent: Independent, Unproven: Unproven, RelationKind(9): Unproven} {
		got := hooked(kind).CompareUsage(claude("a"), claude("b"), proof)
		if got.Kind != want || !reflect.DeepEqual(seen, proof) {
			t.Errorf("hook %d relation = %+v proof=%+v, want %d", kind, got, seen, want)
		}
	}
}

func TestFormatRegistryUsageFamilies(t *testing.T) {
	step := sha256.Sum256([]byte("step"))
	for _, tc := range []struct {
		client    sourceid.Client
		key       string
		family    string
		stability KeyStability
	}{
		{sourceid.Codex, "codex:response:abc", "codex-response", StableKey},
		{sourceid.Codex, "codex:s:t:hash", "codex-legacy", DriftingKey},
		{sourceid.Codex, "otel:o", "", KeyUnknown},
		{sourceid.Claude, "claude:s:m", "claude-message", StableKey},
		{sourceid.Claude, "codex:s:t:h", "", KeyUnknown},
		{sourceid.Antigravity, hex.EncodeToString(step[:]), "antigravity-step", StableKey},
		{sourceid.Antigravity, "ABC", "", KeyUnknown},
		{sourceid.Antigravity, "abcd", "", KeyUnknown},
		{sourceid.OpenCode, "opencode:L:E", "", KeyUnknown},
	} {
		fact := FactIdentity{Client: tc.client, EventKey: tc.key, Session: "S", Thread: "T", NativeID: "N", Range: "R"}
		family := DefaultRegistry().UsageFamily(fact)
		if family.Name != tc.family || family.Stability != tc.stability {
			t.Errorf("%s %q family = %+v", tc.client, tc.key, family)
		}
		if tc.family != "" && family.Locator != (ExecutionLocator{Client: tc.client, Thread: "T", Session: "S", Range: "R", NativeID: "N"}) {
			t.Errorf("%s locator = %+v", tc.key, family.Locator)
		}
	}
}

func TestDomainManifestDigest(t *testing.T) {
	empty := NewDomainManifest(DomainUsage, nil)
	digest := sha256.Sum256(nil)
	if empty.MemberCount != 0 || empty.MembersDigest != hex.EncodeToString(digest[:]) || empty.Domain != DomainUsage {
		t.Fatalf("empty manifest = %+v", empty)
	}
	a := LogicalMark{Key: sourceid.Key{Stored: "opencode:db-session:L:a"}, CapturedToken: "v1:1"}
	b := LogicalMark{Key: sourceid.Key{Stored: "opencode:db-session:L:b"}, CapturedToken: "v1:2"}
	one, two := NewDomainManifest(DomainUsage, []LogicalMark{a, b}), NewDomainManifest(DomainUsage, []LogicalMark{b, a})
	if one != two || one.MemberCount != 2 {
		t.Fatalf("manifest depends on enumeration order: %+v %+v", one, two)
	}
	changed := b
	changed.CapturedToken = "v1:3"
	if NewDomainManifest(DomainUsage, []LogicalMark{a, changed}).MembersDigest == one.MembersDigest {
		t.Fatal("manifest ignores a changed captured token")
	}
	// The digest follows the documented encoding: uint32 big-endian length
	// prefixes of Stored then CapturedToken, members sorted by Stored bytes.
	var input []byte
	for _, field := range []string{a.Key.Stored, a.CapturedToken, b.Key.Stored, b.CapturedToken} {
		input = append(input, byte(len(field)>>24), byte(len(field)>>16), byte(len(field)>>8), byte(len(field)))
		input = append(input, field...)
	}
	if pinned := sha256.Sum256(input); one.MembersDigest != hex.EncodeToString(pinned[:]) {
		t.Fatalf("manifest digest = %s, want %x", one.MembersDigest, pinned)
	}
	// Length prefixes keep field boundaries distinct.
	shifted := []LogicalMark{{Key: sourceid.Key{Stored: "ab"}, CapturedToken: "c"}}
	if NewDomainManifest(DomainUsage, shifted).MembersDigest == NewDomainManifest(DomainUsage, []LogicalMark{{Key: sourceid.Key{Stored: "a"}, CapturedToken: "bc"}}).MembersDigest {
		t.Fatal("manifest digest merges field boundaries")
	}
}

func TestClaudeCompatibleReplayNeedsAnExplicitDependencyRequest(t *testing.T) {
	row := claudeRow("/archive.jsonl", "actual-session", 16)
	inputs := ReplayInputs{Content: ContentUnchanged, Dependencies: DependencySet{
		Client: sourceid.Claude, Domain: DomainUsage, Members: []sourceid.Key{row.Key}, Complete: true,
	}}
	if plan := ReplayFor(row, DomainUsage, inputs); !plan.SkipBody || plan.Class != ReplayNone {
		t.Fatalf("an ordinary closure replayed a compatible source: %+v", plan)
	}
	inputs.SelectCompatible = true
	if plan := ReplayFor(row, DomainUsage, inputs); plan.SkipBody || plan.Class != ReplayFull {
		t.Fatalf("an explicit dependency left the legacy source unindexed: %+v", plan)
	}
	inputs.Dependencies.Members = nil
	if plan := ReplayFor(row, DomainUsage, inputs); !plan.SkipBody || plan.Class != ReplayNone {
		t.Fatalf("an unrelated source was selected: %+v", plan)
	}
}
