package doctor

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUnreadableSourcesAreGroupedByLocationAndReason(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	record := func(consumer string, names map[string]string) {
		t.Helper()
		cache := ingest.NewFailureCache(nil)
		var sources []ingest.Source
		for name, reason := range names {
			src := ingest.Source{Client: "codex", Path: filepath.Join(home, name)}
			cache.Remember(src, &ingest.SourceReadError{Path: src.Path, Reason: reason}, home, false)
			sources = append(sources, src)
		}
		if err := database.SaveSourceFailures(ctx, consumer, cache, sources); err != nil {
			t.Fatal(err)
		}
	}
	record(ingest.ConsumerSession, map[string]string{".codex/sessions/a.jsonl": "rollout_invalid", ".codex/sessions/d.jsonl": "source_unreadable"})
	record(ingest.ConsumerUsage, map[string]string{
		".codex/sessions/a.jsonl": "rollout_invalid", ".codex/sessions/b.jsonl": "rollout_invalid",
		".codex/archived_sessions/c.jsonl":   "rollout_invalid",
		"native/ordinary/transcript.jsonl":   "source_unreadable",
		"native/unverified/transcript.jsonl": "source_proof_unverifiable",
	})
	report, err := (Service{StateRoot: root, Home: home}).Check(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[[2]string]int{}
	for _, check := range report.Checks {
		if check.Code == "source_unreadable" {
			key := [2]string{check.Resource, check.Reason}
			if check.Name != "source" || check.Status != "warning" || got[key] != 0 {
				t.Fatalf("check=%+v earlier count=%d", check, got[key])
			}
			got[key] = check.Count
		}
	}
	want := map[[2]string]int{
		{"codex_active", "rollout_invalid"}: 2, {"codex_archive", "rollout_invalid"}: 1, {"codex_active", "source_unreadable"}: 1,
		{"transcript", "source_unreadable"}: 1, {"transcript", "source_proof_unverifiable"}: 1,
	}
	if len(got) != len(want) {
		t.Fatalf("checks=%v", got)
	}
	for key, count := range want {
		if got[key] != count {
			t.Fatalf("%v=%d want=%d", key, got[key], count)
		}
	}
}

func TestSourceIssueUnrecognizedFormat(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := t.TempDir()
	db, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, domain := range []ingest.Domain{ingest.DomainSession, ingest.DomainUsage} {
		cache := ingest.NewFailureCache(nil)
		var sources []ingest.Source
		for _, name := range []string{"a", "b", "c"} {
			src := ingest.Source{Client: "codex", Path: filepath.Join(home, ".codex/sessions", name+".jsonl")}
			r := ingest.NewRecognition(src.Client, domain)
			r.Observe(map[string]any{})
			_, err := r.Finish(src, false, nil)
			cache.Remember(src, err, home, false)
			sources = append(sources, src)
		}
		if err := db.SaveSourceFailures(ctx, string(domain), cache, sources); err != nil {
			t.Fatal(err)
		}
	}
	report, err := (Service{StateRoot: root, Home: home}).Check(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, c := range report.Checks {
		if c.Name == "source" {
			count++
			if c.Reason != "source_format_unrecognized" || c.Resource != "codex_active" || c.Count != 3 || c.Code != "source_unreadable" || c.Status != "warning" {
				t.Fatal(c)
			}
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}
