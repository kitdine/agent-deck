package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A writing condition regenerates the template between attempts; each attempt
// must record the template it actually restored, and an interrupted attempt
// keeps its record when it is moved aside.
func TestUnitIdentityRecordsTheTemplateEachAttemptRestored(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	binding, err := sourceBinding(home)
	if err != nil {
		t.Fatal(err)
	}
	b := &batchState{Root: root, Home: home, Anchor: "2026-10-29", Binding: binding,
		WorkingCopy: shiftResult{Corpus: "corpus", Identity: "copy", Days: 7}}
	cfg := runConfig{Agentdeck: fakeStateLocation(t, reportIsolatedRoot), TZ: "UTC", Batch: b}
	if err := bindStateRoot(&cfg, false); err != nil {
		t.Fatal(err)
	}
	generate := func(generation int) {
		template := filepath.Join(root, "template")
		if err := os.MkdirAll(template, 0o700); err != nil {
			t.Fatal(err)
		}
		core := fmt.Sprintf("core-%d", generation)
		session := fmt.Sprintf("session-%d", generation)
		for name, body := range map[string]string{"agentdeck.sqlite3": core, "sessions.sqlite3": session} {
			if err := os.WriteFile(filepath.Join(template, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		b.Template = templateManifest{CoreSHA256: sha256Hex(core), SessionSHA256: sha256Hex(session)}
		b.Generations = generation
	}
	start := func(dir string) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		b.UnitDir = dir
		defer func() { b.UnitDir = "" }()
		if err := b.startRunUnit(stateFull); err != nil {
			t.Fatal(err)
		}
	}
	read := func(dir string) []unitIdentity {
		raw, err := os.ReadFile(filepath.Join(dir, unitIdentityFile))
		if err != nil {
			t.Fatal(err)
		}
		var records []unitIdentity
		if err := json.Unmarshal(raw, &records); err != nil {
			t.Fatal(err)
		}
		return records
	}
	attempt := filepath.Join(root, "sample-0001")
	generate(1)
	start(attempt)
	kept := filepath.Join(root, interruptedDir, "sample-0001-attempt-1")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(attempt, kept); err != nil {
		t.Fatal(err)
	}
	generate(2)
	start(attempt)
	for dir, generation := range map[string]int{kept: 1, attempt: 2} {
		records := read(dir)
		if len(records) != 1 {
			t.Fatalf("%s: %d records", dir, len(records))
		}
		got := records[0]
		core, session := sha256Hex(fmt.Sprintf("core-%d", generation)), sha256Hex(fmt.Sprintf("session-%d", generation))
		if got.Generation != generation || got.Mode != "full" || got.Binding != binding || got.Template.CoreSHA256 != core ||
			got.Restored["agentdeck.sqlite3"] != core || got.Restored["sessions.sqlite3"] != session ||
			got.WorkingCopy != "copy" || got.Corpus != "corpus" || got.AnchorDate != "2026-10-29" || got.StateRoot != b.State {
			t.Fatalf("%s: record = %+v, want generation %d as restored", dir, got, generation)
		}
	}
	// A template whose bytes differ from the batch manifest is never measured.
	if err := os.WriteFile(filepath.Join(root, "template", "agentdeck.sqlite3"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.UnitDir = filepath.Join(root, "sample-0002")
	if err := os.MkdirAll(b.UnitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.startRunUnit(stateFull); err == nil {
		t.Fatal("a restore that differs from the batch template must fail")
	}
}
