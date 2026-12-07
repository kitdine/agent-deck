package usagehook

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func antigravityManagerFixture(t *testing.T, document string) (*Manager, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	manager := New(Environment{Home: home, StateDir: root, AgentDeckCommand: "agentdeck --state-dir '" + root + "'"})
	path := manager.path(ClientAntigravity)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	return manager, path, root
}

func TestAntigravityStatusLineInstallRestoreAndReplay(t *testing.T) {
	for _, prior := range []string{"", "null", "{\n  \"type\": \"command\", \"command\": \"cat\", \"enabled\":true\n}"} {
		t.Run(prior, func(t *testing.T) {
			doc := `{"modelProvider":"","keep":{"sentinel":42}}`
			if prior != "" {
				doc = strings.TrimSuffix(doc, "}") + `,"statusLine":` + prior + "}"
			}
			m, path, root := antigravityManagerFixture(t, doc)
			change, planned := m.PlanAntigravityStatusLine(true, false)
			if change == nil || planned.Outcome != OutcomeConfigured {
				t.Fatalf("plan install: %+v", planned)
			}
			if result := change.Apply(); result.Outcome != OutcomeConfigured || result.Path != antigravityStatusLinePath {
				t.Fatalf("install: %+v", result)
			}
			snapshot, err := m.readAntigravityStatusLine()
			if err != nil || !bytes.Contains(snapshot.raw, []byte(`"stack_with_default":true`)) ||
				!bytes.Contains(snapshot.raw, []byte(`"enabled":true`)) || !bytes.Contains(snapshot.doc, []byte(`"keep":{"sentinel":42}`)) {
				t.Fatal("registration or unrelated content lost", err)
			}
			info, err := os.Stat(filepath.Dir(path))
			if err != nil || info.Mode().Perm() != 0755 {
				t.Fatalf("native directory mode changed: %v %v", info, err)
			}
			if p := m.AntigravityStatusLinePreview(); p.Owner != "self" || p.FingerprintMatches == nil || !*p.FingerprintMatches ||
				!p.CanRestore || p.PriorCommandPresent == nil || *p.PriorCommandPresent != strings.Contains(prior, "cat") {
				t.Fatalf("preview = %+v", p)
			}
			if command, ok := m.PriorAntigravityStatusLineCommand(); ok != strings.Contains(prior, "cat") || ok && command != "cat" {
				t.Fatal("prior command not preserved")
			}
			// The install may have reached the native file before consent.
			if c, r := m.PlanAntigravityStatusLine(true, false); c != nil || r.Outcome != OutcomeUnchanged {
				t.Fatalf("interrupted install replay: %+v", r)
			}
			record := filepath.Join(root, antigravityStatusLinePrior)
			if info, err := os.Lstat(record); err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("recovery file is not private: %v %v", info, err)
			}
			change, planned = m.PlanAntigravityStatusLine(false, true)
			if change == nil || planned.Outcome != OutcomeRemoved {
				t.Fatalf("plan restore: %+v", planned)
			}
			if result := change.Apply(); result.Outcome != OutcomeRemoved {
				t.Fatalf("restore: %+v", result)
			}
			snapshot, err = m.readAntigravityStatusLine()
			if err != nil || string(snapshot.raw) != prior || !bytes.Contains(snapshot.doc, []byte(`"keep":{"sentinel":42}`)) {
				t.Fatalf("original value did not restore: %v", err)
			}
			if c, r := m.PlanAntigravityStatusLine(false, true); c != nil || r.Outcome != OutcomeRemoved {
				t.Fatalf("interrupted restore replay: %+v", r)
			}
		})
	}
}

func TestAntigravityStatusLineSafeRefusals(t *testing.T) {
	m, path, root := antigravityManagerFixture(t, `{"statusLine":{"type":"command","command":"cat"}}`)
	change, _ := m.PlanAntigravityStatusLine(true, false)
	if change == nil {
		t.Fatal("no install plan")
	}
	rename := m.files.rename
	m.files.rename = func(from, to string) error {
		if filepath.Base(to) == "settings.json" {
			return errors.New("fixture rename refusal")
		}
		return rename(from, to)
	}
	if result := change.Apply(); result.Outcome != OutcomeFailed || result.Error != "write_refused" {
		t.Fatalf("native write refusal: %+v", result)
	}
	m.files.rename = rename
	change, plan := m.PlanAntigravityStatusLine(true, false)
	if change == nil || plan.Outcome != OutcomeConfigured {
		t.Fatalf("write-ahead replay: %+v", plan)
	}
	if result := change.Apply(); result.Outcome != OutcomeConfigured {
		t.Fatalf("replay: %+v", result)
	}
	installed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	current, err := m.readAntigravityStatusLine()
	if err != nil {
		t.Fatal(err)
	}
	modified, err := setTopLevelValue(current.doc, statusLineKey, append(append([]byte{}, current.raw[:len(current.raw)-1]...), []byte(`,"padding":1}`)...))
	if err != nil || os.WriteFile(path, modified, 0600) != nil {
		t.Fatal("fixture change failed", err)
	}
	if change, result := m.PlanAntigravityStatusLine(false, true); change != nil || result.Error != "config_changed" || m.AntigravityCaptureManaged() {
		t.Fatalf("fingerprint mismatch: %+v", result)
	}
	if err := os.WriteFile(path, installed, 0600); err != nil {
		t.Fatal(err)
	}
	other := New(Environment{Home: m.environment.Home, StateDir: t.TempDir()})
	if change, result := other.PlanAntigravityStatusLine(false, false); change != nil || result.Error != "owner_mismatch" {
		t.Fatalf("another root restore: %+v", result)
	}
	private := filepath.Join(root, antigravityStatusLinePrior)
	backup := private + ".fixture"
	if err := os.Rename(private, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backup, private); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.PriorAntigravityStatusLineCommand(); ok || m.AntigravityCaptureManaged() {
		t.Fatal("linked recovery record supplied authority")
	}
	if change, result := m.PlanAntigravityStatusLine(false, true); change != nil ||
		result.Outcome != OutcomeRestoreIncomplete || result.Error != "restore_incomplete" {
		t.Fatalf("unsafe prior recovery: %+v", result)
	}
}

// Antigravity rewrites its settings file on start with its own indentation.
// A registration whose content did not change stays managed.
func TestAntigravityStatusLineSurvivesANativeRewrite(t *testing.T) {
	m, path, _ := antigravityManagerFixture(t, `{"keep":{"sentinel":42},"statusLine":{"type":"command","command":"cat"}}`)
	change, planned := m.PlanAntigravityStatusLine(true, false)
	if change == nil || planned.Outcome != OutcomeConfigured {
		t.Fatalf("plan install: %+v", planned)
	}
	if result := change.Apply(); result.Outcome != OutcomeConfigured {
		t.Fatalf("install: %+v", result)
	}
	rewrite := func(edit func(statusLine map[string]any)) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		edit(document["statusLine"].(map[string]any))
		// Indented, and with the keys in another order than AgentDeck wrote.
		indented, err := json.MarshalIndent(document, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, indented, 0600); err != nil {
			t.Fatal(err)
		}
	}
	rewrite(func(map[string]any) {})
	if !m.AntigravityCaptureManaged() {
		t.Fatal("a reformatted registration is no longer managed")
	}
	if !m.AntigravityCaptureRegistered() {
		t.Fatal("a reformatted registration is reported as missing")
	}
	if p := m.AntigravityStatusLinePreview(); p.Owner != "self" || p.FingerprintMatches == nil || !*p.FingerprintMatches || !p.CanRestore {
		t.Fatalf("preview after rewrite = %+v", p)
	}
	if c, r := m.PlanAntigravityStatusLine(true, false); c != nil || r.Outcome != OutcomeUnchanged {
		t.Fatalf("enable after rewrite: %+v", r)
	}

	for name, edit := range map[string]func(map[string]any){
		"disabled":  func(statusLine map[string]any) { statusLine["enabled"] = false },
		"extra key": func(statusLine map[string]any) { statusLine["padding"] = 1 },
	} {
		rewrite(edit)
		if m.AntigravityCaptureManaged() || m.AntigravityCaptureRegistered() {
			t.Fatalf("%s: a changed registration is still managed", name)
		}
		if p := m.AntigravityStatusLinePreview(); p.FingerprintMatches == nil || *p.FingerprintMatches {
			t.Fatalf("%s: preview = %+v", name, p)
		}
		rewrite(func(statusLine map[string]any) {
			delete(statusLine, "padding")
			statusLine["enabled"] = true
		})
	}

	change, planned = m.PlanAntigravityStatusLine(false, true)
	if change == nil || planned.Outcome != OutcomeRemoved {
		t.Fatalf("plan restore after rewrite: %+v", planned)
	}
	if result := change.Apply(); result.Outcome != OutcomeRemoved {
		t.Fatalf("restore after rewrite: %+v", result)
	}
	if command, ok := priorCommandInFile(t, path); !ok || command != "cat" {
		t.Fatalf("prior command after restore = %q %v", command, ok)
	}
}

func priorCommandInFile(t *testing.T, path string) (string, bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		StatusLine json.RawMessage `json:"statusLine"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	return priorAntigravityCommand(document.StatusLine)
}

// The record names the state root by inode. A device number that differs
// after a restart does not make the registration someone else's.
func TestAntigravityRootIsComparedByInode(t *testing.T) {
	for _, test := range []struct {
		recorded, current string
		want              bool
	}{
		{"16777223:601516864", "16777222:601516864", true},
		{"16777222:601516864", "16777222:601516864", true},
		{"16777222:601516864", "16777222:601516865", false},
		{"", "16777222:601516864", false},
		{"601516864", "16777222:601516864", false},
		{"16777222:", "16777222:", false},
	} {
		if got := sameAntigravityRoot(test.recorded, test.current); got != test.want {
			t.Errorf("sameAntigravityRoot(%q, %q) = %v", test.recorded, test.current, got)
		}
	}
}
