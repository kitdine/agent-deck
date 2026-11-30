package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRolloutCorpusFreezeAndShiftKeepCompressedCodex(t *testing.T) {
	home, storage := t.TempDir(), t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "2026", "10", "21", "source.jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	records := `{"timestamp":"2026-10-21T10:00:00Z","type":"session_meta","payload":{"id":"fixture"}}
{"timestamp":"2026-10-25T00:00:00Z","type":"ignored"}
`
	if err := writeCorpusSource(path, []byte(records)); err != nil {
		t.Fatal(err)
	}
	manifest, err := freezeCorpus(home, storage, "UTC", time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC))
	if err != nil || manifest.Files != 1 {
		t.Fatalf("freeze skipped compressed Codex: %+v %v", manifest, err)
	}
	corpus := filepath.Join(storage, manifest.Identity)
	out := filepath.Join(t.TempDir(), "shifted")
	result, err := shiftCorpus(corpus, out, 2, time.UTC)
	if err != nil || result.Files != 1 || result.Rewritten != 1 {
		t.Fatalf("shift skipped compressed Codex: %+v %v", result, err)
	}
	actual, err := readCorpusSource(filepath.Join(out, ".codex", "sessions", "2026", "10", "23", "source.jsonl.zst"))
	if err != nil || !strings.Contains(string(actual), "2026-10-23T10:00:00Z") || strings.Contains(string(actual), "ignored") {
		t.Fatalf("shifted compressed source: %q %v", actual, err)
	}
}
