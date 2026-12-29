package ingest

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func writeModelCallFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func discoverModelCalls(t *testing.T, home string) []Source {
	t.Helper()
	sources, err := Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

func TestClaudeModelCallsDiscoveryLayout(t *testing.T) {
	home := t.TempDir()
	projects := filepath.Join(home, ".claude", "projects")
	transcripts := []string{
		filepath.Join(projects, "p", "s.jsonl"),
		filepath.Join(projects, "p", "s", "subagents", "agent-1.jsonl"),
		// A transcript name keeps its meaning in the record directory.
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "nested.jsonl"),
		filepath.Join(home, ".codex", "sessions", "rollout.jsonl"),
	}
	for _, path := range transcripts {
		writeModelCallFile(t, path, "{}\n")
	}
	before := discoverModelCalls(t, home)
	if len(before) != len(transcripts) {
		t.Fatalf("transcripts = %+v", before)
	}

	want := []string{
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "calls.jsonl.record"),
		filepath.Join(projects, "q", "r", "subagents", "model-calls", "other.jsonl.record"),
	}
	for _, path := range append(slices.Clone(want),
		filepath.Join(projects, "calls.jsonl.record"),
		filepath.Join(projects, "p", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "subagents", "calls.jsonl.record"),
		filepath.Join(projects, "p", "subagents", "model-calls", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "model-calls", "subagents", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "agents", "model-calls", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "subagents", "model-calls-old", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "deep", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "x", "subagents", "model-calls", "calls.jsonl.record"),
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "calls.record"),
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "calls.jsonl.record.bak"),
		filepath.Join(projects, "p", "s", "subagents", "model-calls", "calls.jsonl.zst"),
		filepath.Join(home, ".codex", "sessions", "p", "s", "subagents", "model-calls", "calls.jsonl.record"),
	) {
		writeModelCallFile(t, path, "{}\n")
	}

	after := discoverModelCalls(t, home)
	if session := SourcesFor(DomainSession, after); !reflect.DeepEqual(session, before) {
		t.Fatalf("records changed the transcript inventory:\n got %+v\nwant %+v", session, before)
	}
	if usage := SourcesFor(DomainUsage, after); !reflect.DeepEqual(usage, after) {
		t.Fatalf("usage sources = %+v, want the whole inventory", usage)
	}
	var got []string
	for _, source := range after {
		if source.Format == "" {
			continue
		}
		got = append(got, source.Path)
		if source.Client != "claude" || source.Format != FormatClaudeModelCalls || source.ReadError != nil || !source.Stable || source.Size != 3 {
			t.Errorf("model call source = %+v", source)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("model call sources = %v, want %v", got, want)
	}
}

// A record file obeys the transcript rules for links, directories, and
// failures, so each case compares it with a transcript in the same state.
func TestClaudeModelCallsFollowTranscriptFileRules(t *testing.T) {
	target := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "target")
		writeModelCallFile(t, path, "{}\n")
		return path
	}
	link := func(t *testing.T, to, path string) {
		t.Helper()
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, path string)
		found bool
		check func(Source) bool
	}{
		{"Directory", func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, false, nil},
		{"FileLink", func(t *testing.T, path string) { link(t, target(t), path) }, true,
			func(s Source) bool { return s.ReadError == nil && s.Size == 3 }},
		{"DirectoryLink", func(t *testing.T, path string) { link(t, t.TempDir(), path) }, true,
			func(s Source) bool { return s.ReadError != nil && s.Link == "" }},
		{"DanglingLink", func(t *testing.T, path string) { link(t, filepath.Join(t.TempDir(), "gone"), path) }, true,
			func(s Source) bool { return s.ReadError == errLeadsNowhere && s.Link != "" }},
		{"LinkLoop", func(t *testing.T, path string) { link(t, path, path) }, true,
			func(s Source) bool { return errors.Is(s.ReadError, syscall.ELOOP) && s.Link != "" }},
		{"UnreadableFile", func(t *testing.T, path string) {
			writeModelCallFile(t, path, "{}\n")
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
		}, true, func(s Source) bool { return s.ReadError == nil && s.Size == 3 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			observe := func(name string) (string, []Source) {
				home := t.TempDir()
				path := filepath.Join(home, ".claude", "projects", "p", "s", "subagents", "model-calls", name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				test.setup(t, path)
				return path, discoverModelCalls(t, home)
			}
			for _, name := range []string{"calls.jsonl", "calls.jsonl.record"} {
				path, sources := observe(name)
				if !test.found {
					if len(sources) != 0 {
						t.Fatalf("%s: sources = %+v", name, sources)
					}
					continue
				}
				if len(sources) != 1 || sources[0].Path != path || !test.check(sources[0]) {
					t.Fatalf("%s: sources = %+v", name, sources)
				}
				if isRecord := strings.HasSuffix(name, ".record"); isRecord != (sources[0].Format == FormatClaudeModelCalls) {
					t.Fatalf("%s: format = %q", name, sources[0].Format)
				}
			}
		})
	}
}

func TestClaudeModelCallsMissingAndHiddenSources(t *testing.T) {
	home := t.TempDir()
	session := filepath.Join(home, ".claude", "projects", "p", "s")
	directory := filepath.Join(session, "subagents", "model-calls")
	path := filepath.Join(directory, "calls.jsonl.record")
	writeModelCallFile(t, path, "{}\n")
	if DiscoveredSourceGone(home, path, nil, os.Stat) {
		t.Fatal("a present record is gone")
	}

	t.Run("UnlistedDirectoryServesBothDomains", func(t *testing.T) {
		if err := os.Chmod(directory, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
		if _, err := os.ReadDir(directory); err == nil {
			t.Skip("permissions are not enforced")
		}
		sources := discoverModelCalls(t, home)
		if len(sources) != 1 || sources[0].Path != directory || sources[0].ReadError == nil || sources[0].Format != "" ||
			len(SourcesFor(DomainSession, sources)) != 1 {
			t.Fatalf("sources = %+v", sources)
		}
		if DiscoveredSourceGone(home, path, map[string]bool{directory: true}, os.Stat) {
			t.Fatal("a record below an unlisted directory is gone")
		}
	})

	t.Run("HiddenByLink", func(t *testing.T) {
		moved := session + "-moved"
		if err := os.Rename(session, moved); err != nil {
			t.Fatal(err)
		}
		if !DiscoveredSourceGone(home, path, nil, os.Stat) {
			t.Fatal("a removed record is not gone")
		}
		if err := os.Symlink(filepath.Join(home, "unavailable"), session); err != nil {
			t.Fatal(err)
		}
		hidden := WithHidden(home, nil, []string{path})
		if len(hidden) != 1 || hidden[0].Path != path || hidden[0].Format != FormatClaudeModelCalls || hidden[0].ReadError == nil {
			t.Fatalf("hidden = %+v", hidden)
		}
		if sessions := SourcesFor(DomainSession, hidden); sessions == nil || len(sessions) != 0 {
			t.Fatalf("session sources = %#v, want a non-nil empty inventory", sessions)
		}
	})
}

func TestCoordinatorDoesNotWaitForAnUnservedDomain(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "projects", "p", "s", "subagents", "model-calls", "calls.jsonl.record")
	writeModelCallFile(t, path, "{\"n\":1}\n")
	sources := discoverModelCalls(t, home)
	coordinator := NewCoordinator(sources, Options{RequirePlans: true})
	defer coordinator.Close()
	// The session domain has nothing to plan or skip.
	if err := coordinator.Seal(ConsumerSession); err != nil {
		t.Fatalf("session seal: %v", err)
	}
	if err := coordinator.Seal(ConsumerUsage); !errors.Is(err, ErrPlanIncomplete) {
		t.Fatalf("usage seal without a plan: %v", err)
	}
	if err := coordinator.Plan(path, ConsumerUsage, ReadRange{End: sources[0].Size}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Seal(ConsumerUsage); err != nil {
		t.Fatal(err)
	}
	coordinator.Start(t.Context())
	snapshot, shared, err := coordinator.Snapshot(t.Context(), path, ConsumerUsage)
	if err != nil || !shared || len(snapshot.Records) != 1 {
		t.Fatalf("usage snapshot = %+v shared=%t err=%v", snapshot, shared, err)
	}
}

func TestClaudeModelCallsRowsReplayWhole(t *testing.T) {
	registry := DefaultRegistry()
	row := SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/p/calls.jsonl.record"), FormatID: FormatClaudeModelCalls, Revision: 1}
	if got := registry.ReplayFor(row, DomainUsage, ReplayInputs{Content: ContentAppended}); got.Class != ReplayFull {
		t.Fatalf("appended record plan = %+v", got)
	}
	if got := registry.ReplayFor(row, DomainUsage, ReplayInputs{Content: ContentUnchanged}); !got.SkipBody {
		t.Fatalf("unchanged record plan = %+v", got)
	}
	if got := registry.Discover(DomainSession, []SourceRow{row}); len(got) != 0 {
		t.Fatalf("session rows = %+v", got)
	}
}
