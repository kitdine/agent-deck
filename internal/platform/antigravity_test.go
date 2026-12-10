package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAntigravityOpenConversationDBRejectsCombinedSidecarSuffix(t *testing.T) {
	paths, err := NewAntigravityPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(paths.Roots()[0], "conversations")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.db-shm-wal")
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := paths.OpenConversationDB(path)
	if file != nil {
		_ = file.Close()
	}
	if !errors.Is(err, ErrAntigravityPath) {
		t.Fatalf("OpenConversationDB(%q) = %v, want ErrAntigravityPath", filepath.Base(path), err)
	}
}

func TestAntigravityPathAdmission(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEMINI_HOME", t.TempDir())
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("AGY_HOME", t.TempDir())
	paths, err := NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	roots := paths.Roots()
	secret := filepath.Join(home, "outside-native-roots")
	if err := os.WriteFile(secret, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		file, err := paths.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	target := filepath.Join(roots[0], AntigravitySummaryDB)
	for name, create := range map[string]func() error{
		"symlink":   func() error { return os.Symlink(secret, target) },
		"hardlink":  func() error { return os.Link(secret, target) },
		"directory": func() error { return os.Mkdir(target, 0700) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := create(); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(target)
			if f, err := paths.Open(target); !errors.Is(err, ErrAntigravityPath) {
				if f != nil {
					_ = f.Close()
				}
				t.Fatalf("expected path rejection, got %v", err)
			}
		})
	}
	for _, p := range []string{
		secret, filepath.Join(roots[0], "credentials.json"),
		filepath.Join(roots[0], "conversations", "sample.db"),
		roots[0] + "/brain/../" + AntigravitySummaryDB, filepath.Join(roots[2], "settings.json"),
	} {
		if _, err := paths.Open(p); !errors.Is(err, ErrAntigravityPath) {
			t.Errorf("unexpected admission for %s: %v", p, err)
		}
	}
	if err := os.Remove(roots[2]); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(roots[0], roots[2]); err != nil {
		t.Fatal(err)
	}
	if f, err := paths.Open(roots[2]); err == nil {
		_ = f.Close()
		t.Fatal("opened linked root")
	}
}

func TestAntigravityOpenConversationDBPaths(t *testing.T) {
	paths, err := NewAntigravityPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	create := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path string, admitted bool) {
		t.Helper()
		f, err := paths.OpenConversationDB(path)
		if f != nil {
			_ = f.Close()
		}
		if admitted && (f == nil || err != nil) || !admitted && (f != nil || err == nil) {
			t.Errorf("OpenConversationDB(%q) admitted=%t, want %t (err=%v)", path, f != nil, admitted, err)
		}
	}
	roots := paths.Roots()
	for _, root := range roots {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			path := AntigravityConversationDB(root, "valid", suffix)
			create(path)
			check(path, true)
		}
	}
	dir := filepath.Join(roots[0], "conversations")
	for _, path := range []string{
		filepath.Join(t.TempDir(), ".gemini", "antigravity-cli", "conversations", "valid.db"),
		filepath.Join(filepath.Dir(roots[0]), "unknown", "conversations", "valid.db"),
		filepath.Join(roots[0], "other", "valid.db"),
		filepath.Join(dir, "nested.db", "valid.db"),
		filepath.Join(dir, "valid.sqlite"),
		filepath.Join(dir, "...db"),
		filepath.Join(dir, "invalid\\id.db"),
		filepath.Join(dir, "valid.db-journal-wal"),
	} {
		create(path)
		check(path, false)
	}
	check("conversations/valid.db", false)
	check(dir+"/../conversations/valid.db", false)

	target := filepath.Join(t.TempDir(), "outside.db")
	create(target)
	link := filepath.Join(dir, "linked.db")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	check(link, false)
	hard := filepath.Join(dir, "hard.db")
	if err := os.Link(target, hard); err != nil {
		t.Fatal(err)
	}
	check(hard, false)

	other, err := NewAntigravityPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := other.Roots()[0]
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(root, "conversations")); err != nil {
		t.Fatal(err)
	}
	f, err := other.OpenConversationDB(AntigravityConversationDB(root, "valid", ""))
	if f != nil {
		_ = f.Close()
	}
	if f != nil || err == nil {
		t.Fatal("admitted a database through a symlinked parent")
	}
}

func antigravityReadFailureReason(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "source_disappeared"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "source_changed"
	case errors.Is(err, os.ErrPermission):
		return "source_permission_denied"
	default:
		return "source_unreadable"
	}
}

func assertNoPathOrInstanceLeak(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		t.Fatalf("issue error must not be *os.PathError: %#v", err)
	}
	text := err.Error()
	for _, token := range forbidden {
		if token != "" && strings.Contains(text, token) {
			t.Fatalf("issue error %q leaked %q", text, token)
		}
	}
}

func newSyntheticACPPaths(t *testing.T) (AntigravityPaths, string) {
	t.Helper()
	paths, err := NewAntigravityPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return paths, paths.ACPContainer()
}

func createSyntheticACPRoot(t *testing.T, container, instance string) string {
	t.Helper()
	root := filepath.Join(container, instance, AntigravityACPRootName)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAntigravityACPEnumerateOrderAndCount(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)

	// Zero instances (container does not exist).
	enum := paths.EnumerateRoots()
	if len(enum.Roots) != 3 {
		t.Fatalf("expected 3 native roots, got %d", len(enum.Roots))
	}
	native := paths.Roots()
	for i, want := range native {
		got := enum.Roots[i]
		if got.Path != want || got.RecordKey != want || got.Family != AntigravityNativeFamily || got.ACP {
			t.Fatalf("native root[%d] = %+v, want path/key=%q native", i, got, want)
		}
	}
	if len(enum.Issues) != 0 || enum.Truncated || enum.ContainerPresent {
		t.Fatalf("expected clean absent enumeration, got issues=%+v truncated=%t present=%t", enum.Issues, enum.Truncated, enum.ContainerPresent)
	}

	// Empty container: still 0 ACP roots, container present.
	if err := os.MkdirAll(container, 0700); err != nil {
		t.Fatal(err)
	}
	enumEmpty := paths.EnumerateRoots()
	if len(enumEmpty.Roots) != 3 || len(enumEmpty.Issues) != 0 || enumEmpty.Truncated || !enumEmpty.ContainerPresent {
		t.Fatalf("empty container enum = %+v", enumEmpty)
	}

	// Single instance.
	oneRoot := createSyntheticACPRoot(t, container, "synth-inst-solo")
	enumOne := paths.EnumerateRoots()
	if len(enumOne.Roots) != 4 || len(enumOne.Issues) != 0 || enumOne.Truncated {
		t.Fatalf("single instance enum = %+v", enumOne)
	}
	if enumOne.Roots[3].Path != oneRoot || !enumOne.Roots[3].ACP {
		t.Fatalf("acp root = %+v, want path %q", enumOne.Roots[3], oneRoot)
	}
	if enumOne.Roots[3].Family != enumOne.Roots[3].RecordKey || enumOne.Roots[3].Family == AntigravityNativeFamily {
		t.Fatalf("acp root family = %q, recordKey = %q", enumOne.Roots[3].Family, enumOne.Roots[3].RecordKey)
	}

	// Multiple instances sorted in ascending byte order of instance name.
	createSyntheticACPRoot(t, container, "synth-inst-zeta")
	createSyntheticACPRoot(t, container, "synth-inst-alpha")
	createSyntheticACPRoot(t, container, "Synth-Inst-Upper")
	enumMulti := paths.EnumerateRoots()
	if len(enumMulti.Issues) != 0 || enumMulti.Truncated {
		t.Fatalf("multi instance unexpected issues=%+v truncated=%t", enumMulti.Issues, enumMulti.Truncated)
	}
	wantPaths := []string{
		native[0],
		native[1],
		native[2],
		filepath.Join(container, "Synth-Inst-Upper", AntigravityACPRootName),
		filepath.Join(container, "synth-inst-alpha", AntigravityACPRootName),
		filepath.Join(container, "synth-inst-solo", AntigravityACPRootName),
		filepath.Join(container, "synth-inst-zeta", AntigravityACPRootName),
	}
	if len(enumMulti.Roots) != len(wantPaths) {
		t.Fatalf("got %d roots, want %d", len(enumMulti.Roots), len(wantPaths))
	}
	for i, want := range wantPaths {
		if enumMulti.Roots[i].Path != want {
			t.Fatalf("roots[%d].Path = %q, want %q", i, enumMulti.Roots[i].Path, want)
		}
	}
	// Roots() signature and result remain unchanged.
	if paths.Roots() != native {
		t.Fatalf("Roots() changed: got %v, want %v", paths.Roots(), native)
	}
}

func TestAntigravityACPInstanceNameRules(t *testing.T) {
	valid := []string{
		"a",
		"0",
		"_",
		"-",
		"Inst_01-AZ.v2",
		strings.Repeat("a", 64),
		strings.Repeat("x", 128),
	}
	for _, name := range valid {
		if !AntigravityACPInstanceName(name) {
			t.Errorf("AntigravityACPInstanceName(%q) = false, want true", name)
		}
	}
	invalid := []string{
		"",
		".",
		"..",
		".DS_Store",
		".hidden",
		".agentdeck-acp",
		".agentdeck-acp-0123456789abcdef0123456789abcdef",
		strings.Repeat("x", 129),
		"has space",
		"has/slash",
		"has\\backslash",
		"bad@char",
		"utf8-\u00e9",
	}
	for _, name := range invalid {
		if AntigravityACPInstanceName(name) {
			t.Errorf("AntigravityACPInstanceName(%q) = true, want false", name)
		}
	}

	// Verify EnumerateRoots applies the exact name rules.
	paths, container := newSyntheticACPPaths(t)
	createSyntheticACPRoot(t, container, "a")
	createSyntheticACPRoot(t, container, strings.Repeat("b", 128))
	createSyntheticACPRoot(t, container, "Inst_01-AZ.v2")
	createSyntheticACPRoot(t, container, ".hidden-inst")
	createSyntheticACPRoot(t, container, "bad space")
	createSyntheticACPRoot(t, container, strings.Repeat("c", 129))

	enum := paths.EnumerateRoots()
	if len(enum.Issues) != 0 || enum.Truncated {
		t.Fatalf("unexpected issues=%+v truncated=%t", enum.Issues, enum.Truncated)
	}
	if len(enum.Roots) != 6 {
		t.Fatalf("got %d roots (3 native + 3 valid ACP), want 6", len(enum.Roots))
	}
	if enum.EligibleEntries != 3 {
		t.Fatalf("EligibleEntries = %d, want 3", enum.EligibleEntries)
	}
}

func TestAntigravityACPEntryLimit256And257(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	if err := os.MkdirAll(container, 0700); err != nil {
		t.Fatal(err)
	}
	// Create 1 valid ACP root + 255 regular files = 256 entries total.
	createSyntheticACPRoot(t, container, "synth-inst-000")
	for i := 1; i < 256; i++ {
		name := fmt.Sprintf("filler-%03d", i)
		if err := os.WriteFile(filepath.Join(container, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	enum256 := paths.EnumerateRoots()
	if enum256.Truncated || len(enum256.Issues) != 0 {
		t.Fatalf("at 256 entries: truncated=%t issues=%+v, want false/empty", enum256.Truncated, enum256.Issues)
	}
	if len(enum256.Roots) != 4 {
		t.Fatalf("at 256 entries: got %d roots, want 4", len(enum256.Roots))
	}

	// Add 257th entry: exceeds entry limit, no ACP roots read, truncated=true, stable container issue.
	if err := os.WriteFile(filepath.Join(container, "filler-256"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	enum257 := paths.EnumerateRoots()
	if !enum257.Truncated {
		t.Fatal("at 257 entries: expected Truncated=true")
	}
	if len(enum257.Roots) != 3 {
		t.Fatalf("at 257 entries: got %d roots, want 3 native only", len(enum257.Roots))
	}
	if len(enum257.Issues) != 1 {
		t.Fatalf("at 257 entries: got %d issues, want 1", len(enum257.Issues))
	}
	issue := enum257.Issues[0]
	if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssueEntryLimit {
		t.Fatalf("unexpected entry limit issue: %+v", issue)
	}
	if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
		t.Fatalf("reason = %q, want source_unreadable", antigravityReadFailureReason(issue.Err))
	}
	assertNoPathOrInstanceLeak(t, issue.Err, paths.home, "synth-inst-000")
}

func TestAntigravityACPRootLimit64And65(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	for i := 0; i < 64; i++ {
		createSyntheticACPRoot(t, container, fmt.Sprintf("synth-root-%03d", i))
	}

	enum64 := paths.EnumerateRoots()
	if enum64.Truncated || len(enum64.Issues) != 0 {
		t.Fatalf("at 64 roots: truncated=%t issues=%+v", enum64.Truncated, enum64.Issues)
	}
	if len(enum64.Roots) != 3+64 {
		t.Fatalf("at 64 roots: got %d roots, want %d", len(enum64.Roots), 3+64)
	}

	// Add 65th root: keeps first 64 sorted by name, sets Truncated=true and container issue.
	extra := fmt.Sprintf("synth-root-%03d", 64)
	createSyntheticACPRoot(t, container, extra)
	enum65 := paths.EnumerateRoots()
	if !enum65.Truncated {
		t.Fatal("at 65 roots: expected Truncated=true")
	}
	if len(enum65.Roots) != 3+64 {
		t.Fatalf("at 65 roots: got %d roots, want %d", len(enum65.Roots), 3+64)
	}
	lastRoot := enum65.Roots[len(enum65.Roots)-1].Path
	if !strings.HasSuffix(lastRoot, filepath.Join("synth-root-063", AntigravityACPRootName)) {
		t.Fatalf("last kept root = %q, want synth-root-063", lastRoot)
	}
	if len(enum65.Issues) != 1 {
		t.Fatalf("at 65 roots: got %d issues, want 1", len(enum65.Issues))
	}
	issue := enum65.Issues[0]
	if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssueRootLimit {
		t.Fatalf("unexpected root limit issue: %+v", issue)
	}
	if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
		t.Fatalf("reason = %q, want source_unreadable", antigravityReadFailureReason(issue.Err))
	}
	assertNoPathOrInstanceLeak(t, issue.Err, paths.home, extra)
}

func TestAntigravityACPDisposalTableAncestors(t *testing.T) {
	levels := []string{".t3", "userdata", "providers", "antigravity"}

	for depth := 0; depth < len(levels); depth++ {
		levelName := levels[depth]
		t.Run("missing_"+levelName, func(t *testing.T) {
			paths, _ := newSyntheticACPPaths(t)
			parent := paths.home
			for i := 0; i < depth; i++ {
				parent = filepath.Join(parent, levels[i])
			}
			if depth > 0 {
				if err := os.MkdirAll(parent, 0700); err != nil {
					t.Fatal(err)
				}
			}
			enum := paths.EnumerateRoots()
			if len(enum.Roots) != 3 || len(enum.Issues) != 0 || enum.Truncated || enum.ContainerPresent {
				t.Fatalf("missing %s: got roots=%d issues=%+v truncated=%t present=%t", levelName, len(enum.Roots), enum.Issues, enum.Truncated, enum.ContainerPresent)
			}
		})

		t.Run("symlink_"+levelName, func(t *testing.T) {
			paths, _ := newSyntheticACPPaths(t)
			target := filepath.Join(paths.home, "symlink-target")
			if err := os.MkdirAll(filepath.Join(target, "userdata", "providers", "antigravity", "synth-inst-hidden", AntigravityACPRootName), 0700); err != nil {
				t.Fatal(err)
			}
			cur := paths.home
			for i := 0; i < depth; i++ {
				cur = filepath.Join(cur, levels[i])
			}
			if err := os.MkdirAll(cur, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(cur, levelName)); err != nil {
				t.Fatal(err)
			}
			enum := paths.EnumerateRoots()
			if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
				t.Fatalf("symlink %s: roots=%d issues=%+v truncated=%t", levelName, len(enum.Roots), enum.Issues, enum.Truncated)
			}
			issue := enum.Issues[0]
			if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssueSymlink {
				t.Fatalf("symlink %s: unexpected issue %+v", levelName, issue)
			}
			if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
				t.Fatalf("symlink %s: reason=%q, want source_unreadable", levelName, antigravityReadFailureReason(issue.Err))
			}
			assertNoPathOrInstanceLeak(t, issue.Err, paths.home, "synth-inst-hidden")
		})

		t.Run("regular_file_"+levelName, func(t *testing.T) {
			paths, _ := newSyntheticACPPaths(t)
			cur := paths.home
			for i := 0; i < depth; i++ {
				cur = filepath.Join(cur, levels[i])
			}
			if err := os.MkdirAll(cur, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cur, levelName), []byte("not-a-dir"), 0600); err != nil {
				t.Fatal(err)
			}
			enum := paths.EnumerateRoots()
			if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
				t.Fatalf("file %s: roots=%d issues=%+v truncated=%t", levelName, len(enum.Roots), enum.Issues, enum.Truncated)
			}
			issue := enum.Issues[0]
			if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssueNotDirectory {
				t.Fatalf("file %s: unexpected issue %+v", levelName, issue)
			}
			if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
				t.Fatalf("file %s: reason=%q, want source_unreadable", levelName, antigravityReadFailureReason(issue.Err))
			}
			assertNoPathOrInstanceLeak(t, issue.Err, paths.home)
		})

		t.Run("permission_denied_"+levelName, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("permission checks do not fail as root")
			}
			paths, container := newSyntheticACPPaths(t)
			createSyntheticACPRoot(t, container, "synth-inst-perm")
			target := paths.home
			for i := 0; i <= depth; i++ {
				target = filepath.Join(target, levels[i])
			}
			if err := os.Chmod(target, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(target, 0700) })

			enum := paths.EnumerateRoots()
			if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
				t.Fatalf("perm %s: roots=%d issues=%+v truncated=%t", levelName, len(enum.Roots), enum.Issues, enum.Truncated)
			}
			issue := enum.Issues[0]
			if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssuePermission {
				t.Fatalf("perm %s: unexpected issue %+v", levelName, issue)
			}
			if antigravityReadFailureReason(issue.Err) != "source_permission_denied" {
				t.Fatalf("perm %s: reason=%q, want source_permission_denied", levelName, antigravityReadFailureReason(issue.Err))
			}
			assertNoPathOrInstanceLeak(t, issue.Err, paths.home, "synth-inst-perm")
		})
	}
}

func TestAntigravityACPDisposalTableEntriesAndRoot(t *testing.T) {
	t.Run("regular_and_special_entry_ignored", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		if err := os.MkdirAll(container, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(container, "synth-regular-file"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(filepath.Join(container, "synth-fifo-entry"), 0600); err != nil {
			t.Fatal(err)
		}
		enum := paths.EnumerateRoots()
		if len(enum.Roots) != 3 || len(enum.Issues) != 0 || enum.Truncated {
			t.Fatalf("regular/special entry should be ignored: roots=%d issues=%+v", len(enum.Roots), enum.Issues)
		}
	})

	t.Run("entry_symlink", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		if err := os.MkdirAll(container, 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(paths.home, "outside-inst")
		if err := os.MkdirAll(filepath.Join(target, AntigravityACPRootName), 0700); err != nil {
			t.Fatal(err)
		}
		instName := "synth-inst-symlink"
		if err := os.Symlink(target, filepath.Join(container, instName)); err != nil {
			t.Fatal(err)
		}
		enum := paths.EnumerateRoots()
		if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
			t.Fatalf("entry symlink: roots=%d issues=%+v", len(enum.Roots), enum.Issues)
		}
		issue := enum.Issues[0]
		if issue.RecordKey == paths.ACPContainerKey() || !strings.HasPrefix(filepath.Base(filepath.Dir(issue.RecordKey)), antigravityACPInstanceKeyPref) {
			t.Fatalf("expected instance record key, got %q", issue.RecordKey)
		}
		if strings.Contains(issue.RecordKey, instName) {
			t.Fatalf("record key leaked instance name: %q", issue.RecordKey)
		}
		if !issue.Stable || issue.Category != AntigravityIssueSymlink || antigravityReadFailureReason(issue.Err) != "source_unreadable" {
			t.Fatalf("unexpected entry symlink issue: %+v", issue)
		}
		assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
	})

	t.Run("instance_no_read_and_no_exec", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permission checks do not fail as root")
		}
		for name, mode := range map[string]os.FileMode{
			"no_read": 0100,
			"no_exec": 0400,
		} {
			t.Run(name, func(t *testing.T) {
				paths, container := newSyntheticACPPaths(t)
				instName := "synth-inst-" + name
				createSyntheticACPRoot(t, container, instName)
				instDir := filepath.Join(container, instName)
				if err := os.Chmod(instDir, mode); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(instDir, 0700) })

				enum := paths.EnumerateRoots()
				if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
					t.Fatalf("%s: roots=%d issues=%+v", name, len(enum.Roots), enum.Issues)
				}
				issue := enum.Issues[0]
				if !strings.HasPrefix(filepath.Base(filepath.Dir(issue.RecordKey)), antigravityACPInstanceKeyPref) {
					t.Fatalf("expected instance record key, got %q", issue.RecordKey)
				}
				if !issue.Stable || issue.Category != AntigravityIssuePermission || antigravityReadFailureReason(issue.Err) != "source_permission_denied" {
					t.Fatalf("%s: unexpected issue %+v", name, issue)
				}
				assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
			})
		}
	})

	t.Run("acp_root_missing_ignored", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		if err := os.MkdirAll(filepath.Join(container, "synth-inst-uninit"), 0700); err != nil {
			t.Fatal(err)
		}
		enum := paths.EnumerateRoots()
		if len(enum.Roots) != 3 || len(enum.Issues) != 0 || enum.Truncated {
			t.Fatalf("uninitialized instance should be ignored: roots=%d issues=%+v", len(enum.Roots), enum.Issues)
		}
	})

	t.Run("acp_root_symlink_file_special_noperm", func(t *testing.T) {
		cases := []struct {
			name     string
			setup    func(t *testing.T, home, instDir string)
			category string
			reason   string
		}{
			{
				name: "symlink",
				setup: func(t *testing.T, home, instDir string) {
					target := filepath.Join(home, "acp-target")
					if err := os.MkdirAll(target, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, filepath.Join(instDir, AntigravityACPRootName)); err != nil {
						t.Fatal(err)
					}
				},
				category: AntigravityIssueSymlink,
				reason:   "source_unreadable",
			},
			{
				name: "regular_file",
				setup: func(t *testing.T, _, instDir string) {
					if err := os.WriteFile(filepath.Join(instDir, AntigravityACPRootName), []byte("x"), 0600); err != nil {
						t.Fatal(err)
					}
				},
				category: AntigravityIssueNotDirectory,
				reason:   "source_unreadable",
			},
			{
				name: "special_fifo",
				setup: func(t *testing.T, _, instDir string) {
					if err := unix.Mkfifo(filepath.Join(instDir, AntigravityACPRootName), 0600); err != nil {
						t.Fatal(err)
					}
				},
				category: AntigravityIssueNotDirectory,
				reason:   "source_unreadable",
			},
			{
				name: "permission_denied",
				setup: func(t *testing.T, _, instDir string) {
					if os.Geteuid() == 0 {
						t.Skip("permission checks do not fail as root")
					}
					acpDir := filepath.Join(instDir, AntigravityACPRootName)
					if err := os.MkdirAll(acpDir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(acpDir, 0000); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(acpDir, 0700) })
				},
				category: AntigravityIssuePermission,
				reason:   "source_permission_denied",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				paths, container := newSyntheticACPPaths(t)
				instName := "synth-acp-" + tc.name
				instDir := filepath.Join(container, instName)
				if err := os.MkdirAll(instDir, 0700); err != nil {
					t.Fatal(err)
				}
				tc.setup(t, paths.home, instDir)

				enum := paths.EnumerateRoots()
				if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
					t.Fatalf("%s: roots=%d issues=%+v", tc.name, len(enum.Roots), enum.Issues)
				}
				issue := enum.Issues[0]
				if !strings.HasPrefix(filepath.Base(filepath.Dir(issue.RecordKey)), antigravityACPInstanceKeyPref) {
					t.Fatalf("%s: expected instance record key, got %q", tc.name, issue.RecordKey)
				}
				if !issue.Stable || issue.Category != tc.category || antigravityReadFailureReason(issue.Err) != tc.reason {
					t.Fatalf("%s: issue=%+v reason=%q, want stable=true cat=%q reason=%q", tc.name, issue, antigravityReadFailureReason(issue.Err), tc.category, tc.reason)
				}
				assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
			})
		}
	})

	t.Run("entry_disappears_after_listing", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		instName := "synth-inst-vanish"
		createSyntheticACPRoot(t, container, instName)
		instDir := filepath.Join(container, instName)

		prev := antigravityEnumerateAfterList
		antigravityEnumerateAfterList = func() {
			_ = os.RemoveAll(instDir)
		}
		t.Cleanup(func() { antigravityEnumerateAfterList = prev })

		enum := paths.EnumerateRoots()
		if len(enum.Roots) != 3 || len(enum.Issues) != 1 || enum.Truncated {
			t.Fatalf("vanished entry: roots=%d issues=%+v truncated=%t", len(enum.Roots), enum.Issues, enum.Truncated)
		}
		issue := enum.Issues[0]
		if issue.RecordKey != paths.ACPContainerKey() || issue.Stable || issue.Category != AntigravityIssueChanged {
			t.Fatalf("vanished entry issue = %+v, want container key, stable=false, cat=changed", issue)
		}
		if antigravityReadFailureReason(issue.Err) != "source_changed" {
			t.Fatalf("reason = %q, want source_changed", antigravityReadFailureReason(issue.Err))
		}
		assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
	})
}

func TestAntigravityACPPathWhitelistAndOpen(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	instName := "synth-inst-whitelist"
	root := createSyntheticACPRoot(t, container, instName)
	convID := "12345678-1234-1234-1234-1234567890ab"

	allowedDirs := []string{
		container,
		filepath.Join(container, instName),
		root,
		filepath.Join(root, "brain"),
		filepath.Join(root, "brain", convID),
		filepath.Join(root, "brain", convID, ".system_generated"),
		filepath.Join(root, "brain", convID, ".system_generated", "logs"),
	}
	for _, dir := range allowedDirs {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		isDir, ok := AntigravityPathKind(paths.home, dir)
		if !ok || !isDir {
			t.Errorf("AntigravityPathKind(%q) = (%t, %t), want (true, true)", dir, isDir, ok)
		}
		f, err := paths.Open(dir)
		if err != nil {
			t.Errorf("Open(%q) failed: %v", dir, err)
		} else {
			_ = f.Close()
		}
	}

	allowedFiles := []string{
		filepath.Join(root, AntigravitySummaryDB),
		filepath.Join(root, AntigravitySummaryDB+"-wal"),
		filepath.Join(root, AntigravitySummaryDB+"-shm"),
		AntigravityLogPath(root, convID, AntigravityPrimaryLog),
		AntigravityLogPath(root, convID, AntigravityFullLog),
	}
	for _, filePath := range allowedFiles {
		if err := os.WriteFile(filePath, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		isDir, ok := AntigravityPathKind(paths.home, filePath)
		if !ok || isDir {
			t.Errorf("AntigravityPathKind(%q) = (%t, %t), want (false, true)", filePath, isDir, ok)
		}
		f, err := paths.Open(filePath)
		if err != nil {
			t.Errorf("Open(%q) failed: %v", filePath, err)
		} else {
			_ = f.Close()
		}
	}

	enum := paths.EnumerateRoots()
	if len(enum.Roots) != 4 {
		t.Fatalf("expected 4 roots, got %d", len(enum.Roots))
	}
	instKey := enum.Roots[3].RecordKey
	containerKey := paths.ACPContainerKey()

	rejected := []string{
		filepath.Join(paths.home, ".t3"),
		filepath.Join(paths.home, ".t3", "userdata"),
		filepath.Join(paths.home, ".t3", "userdata", "providers"),
		filepath.Join(paths.home, ".t3", "state.sqlite3"),
		filepath.Join(container, instName, "t3-runtime-modes.json"),
		filepath.Join(container, instName, "AGENTS.md"),
		filepath.Join(root, "settings.json"),
		filepath.Join(root, "cache"),
		filepath.Join(root, "cache", "onboarding.json"),
		filepath.Join(root, "cache", "acp-auth-state.json"),
		filepath.Join(root, "log"),
		filepath.Join(root, "log", "acp.log"),
		filepath.Join(root, "installation_id"),
		filepath.Join(root, "daemon"),
		filepath.Join(root, "mcp"),
		filepath.Join(root, "brain", convID, "notes.md"),
		filepath.Join(root, "brain", convID, ".system_generated", "other"),
		AntigravityLogPath(root, convID, "other.jsonl"),
		filepath.Join(AntigravityLogPath(root, convID, AntigravityPrimaryLog), "x"),
		filepath.Join(AntigravityLogPath(root, convID, AntigravityFullLog), "x"),
		filepath.Join(root, "brain", convID, "other", "logs", AntigravityPrimaryLog),
		filepath.Join(root, AntigravitySummaryDB, "x"),
		filepath.Join(root, AntigravitySummaryDB+"-wal", "x"),
		filepath.Join(root, "brain", "bad\x01id"),
		AntigravityLogPath(root, "bad\x01id", AntigravityPrimaryLog),
		AntigravityConversationDB(root, convID, ""),
		containerKey,
		instKey,
		filepath.Join(containerKey, AntigravitySummaryDB),
		filepath.Join(instKey, AntigravitySummaryDB),
		filepath.Join(container, ".hidden-inst", AntigravityACPRootName),
		root + "/brain/../" + AntigravitySummaryDB,
	}
	for _, p := range rejected {
		if _, ok := AntigravityPathKind(paths.home, p); ok {
			t.Errorf("AntigravityPathKind(%q) = allowed, want rejected", p)
		}
		if f, err := paths.Open(p); !errors.Is(err, ErrAntigravityPath) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("Open(%q) = %v, want ErrAntigravityPath", p, err)
		}
	}

	// Hardlink (nlink > 1) under ACP root must be rejected.
	outside := filepath.Join(paths.home, "outside-hardlink")
	if err := os.WriteFile(outside, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	hardSummary := filepath.Join(root, AntigravitySummaryDB)
	if err := os.Remove(hardSummary); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, hardSummary); err != nil {
		t.Fatal(err)
	}
	if f, err := paths.Open(hardSummary); !errors.Is(err, ErrAntigravityPath) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("Open(hardlinked summary) = %v, want ErrAntigravityPath", err)
	}

	// OpenConversationDB accepts ACP conversations/<id>.db and sidecars, rejects record keys and hardlinks.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		dbPath := AntigravityConversationDB(root, convID, suffix)
		if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbPath, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := paths.OpenConversationDB(dbPath)
		if err != nil {
			t.Errorf("OpenConversationDB(%q) failed: %v", dbPath, err)
		} else {
			_ = f.Close()
		}
	}
	hardDB := AntigravityConversationDB(root, "hardlinked-conv", "")
	if err := os.Link(outside, hardDB); err != nil {
		t.Fatal(err)
	}
	if f, err := paths.OpenConversationDB(hardDB); !errors.Is(err, ErrAntigravityPath) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("OpenConversationDB(hardlinked) = %v, want ErrAntigravityPath", err)
	}
	for _, badDB := range []string{
		AntigravityConversationDB(instKey, convID, ""),
		AntigravityConversationDB(containerKey, convID, ""),
		AntigravityConversationDB(root, convID, "-shm-wal"),
		filepath.Join(root, "conversations", "not-a-db.sqlite"),
	} {
		if f, err := paths.OpenConversationDB(badDB); !errors.Is(err, ErrAntigravityPath) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("OpenConversationDB(%q) = %v, want ErrAntigravityPath", badDB, err)
		}
	}
}

func TestAntigravityACPT3CodeHomeEnvIgnored(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	altT3 := t.TempDir()
	createSyntheticACPRoot(t, filepath.Join(altT3, "userdata", "providers", "antigravity"), "synth-alt-only")
	createSyntheticACPRoot(t, container, "synth-real-home")

	t.Setenv("T3CODE_HOME", altT3)
	t.Setenv("GEMINI_HOME", t.TempDir())

	enum := paths.EnumerateRoots()
	if len(enum.Roots) != 4 || len(enum.Issues) != 0 {
		t.Fatalf("enum with T3CODE_HOME set = %+v", enum)
	}
	want := filepath.Join(container, "synth-real-home", AntigravityACPRootName)
	if enum.Roots[3].Path != want {
		t.Fatalf("acp root = %q, want %q", enum.Roots[3].Path, want)
	}
}

func TestAntigravityACPRecordKeyStabilityAndPrivacy(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	instName := "synth-secret-instance-alpha"
	createSyntheticACPRoot(t, container, instName)

	enum1 := paths.EnumerateRoots()
	enum2 := paths.EnumerateRoots()
	if len(enum1.Roots) != 4 || len(enum2.Roots) != 4 {
		t.Fatalf("expected 4 roots, got %d and %d", len(enum1.Roots), len(enum2.Roots))
	}
	key1 := enum1.Roots[3].RecordKey
	key2 := enum2.Roots[3].RecordKey
	if key1 != key2 {
		t.Fatalf("record key not stable across identical calls: %q != %q", key1, key2)
	}
	if strings.Contains(key1, instName) {
		t.Fatalf("record key leaked instance name: %q", key1)
	}
	if filepath.Base(key1) != AntigravityACPRootName {
		t.Fatalf("record key base = %q, want %q", filepath.Base(key1), AntigravityACPRootName)
	}

	// Renaming the directory preserves its (dev, ino), so the record key must stay identical.
	renamed := "synth-secret-instance-beta"
	if err := os.Rename(filepath.Join(container, instName), filepath.Join(container, renamed)); err != nil {
		t.Fatal(err)
	}
	enumRenamed := paths.EnumerateRoots()
	if len(enumRenamed.Roots) != 4 {
		t.Fatalf("expected 4 roots after rename, got %d", len(enumRenamed.Roots))
	}
	if enumRenamed.Roots[3].RecordKey != key1 {
		t.Fatalf("record key changed after rename (same dev/ino): got %q, want %q", enumRenamed.Roots[3].RecordKey, key1)
	}

	// Removing and recreating with the same name produces a new inode, so the record key must change.
	if err := os.RemoveAll(filepath.Join(container, renamed)); err != nil {
		t.Fatal(err)
	}
	// Hold a placeholder file so filesystems cannot trivially reuse the freed inode immediately.
	if err := os.WriteFile(filepath.Join(container, ".inode-barrier"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	createSyntheticACPRoot(t, container, renamed)
	enumRecreated := paths.EnumerateRoots()
	if len(enumRecreated.Roots) != 4 {
		t.Fatalf("expected 4 roots after recreate, got %d", len(enumRecreated.Roots))
	}
	if enumRecreated.Roots[3].RecordKey == key1 {
		t.Fatalf("record key did not change after directory recreation: %q", key1)
	}
}

func TestAntigravityACPEnumerationDigest(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	createSyntheticACPRoot(t, container, "synth-digest-a")

	d1 := paths.EnumerateRoots().Digest
	d2 := paths.EnumerateRoots().Digest
	if d1 == "" || d1 != d2 {
		t.Fatalf("digest not deterministic: %q vs %q", d1, d2)
	}

	// Adding an instance changes the digest.
	createSyntheticACPRoot(t, container, "synth-digest-b")
	dAdded := paths.EnumerateRoots().Digest
	if dAdded == d1 {
		t.Fatal("digest did not change after adding instance")
	}

	// Removing an instance changes the digest back.
	if err := os.RemoveAll(filepath.Join(container, "synth-digest-b")); err != nil {
		t.Fatal(err)
	}
	dRemoved := paths.EnumerateRoots().Digest
	if dRemoved == dAdded || dRemoved != d1 {
		t.Fatalf("digest after removal = %q, want %q (added was %q)", dRemoved, d1, dAdded)
	}

	// Adding an issue (e.g. symlink entry) changes the digest.
	target := filepath.Join(paths.home, "outside-digest-link")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(container, "synth-digest-link")); err != nil {
		t.Fatal(err)
	}
	dIssue := paths.EnumerateRoots().Digest
	if dIssue == d1 {
		t.Fatal("digest did not change after adding an issue")
	}
}

func TestAntigravityACPContainerReadableNotExecutableDeduplicatesIssue(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not fail as root")
	}
	paths, container := newSyntheticACPPaths(t)
	instances := []string{"synth-dedup-a", "synth-dedup-b", "synth-dedup-c"}
	for _, name := range instances {
		createSyntheticACPRoot(t, container, name)
	}
	if err := os.Chmod(container, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(container, 0700) })

	enum := paths.EnumerateRoots()
	if len(enum.Roots) != 3 {
		t.Fatalf("expected 3 native roots only, got %d", len(enum.Roots))
	}
	if len(enum.Issues) != 1 {
		t.Fatalf("expected exactly 1 deduplicated container issue, got %d: %+v", len(enum.Issues), enum.Issues)
	}
	issue := enum.Issues[0]
	if issue.RecordKey != paths.ACPContainerKey() || !issue.Stable || issue.Category != AntigravityIssuePermission {
		t.Fatalf("unexpected container issue: %+v", issue)
	}
	if antigravityReadFailureReason(issue.Err) != "source_permission_denied" {
		t.Fatalf("reason = %q, want source_permission_denied", antigravityReadFailureReason(issue.Err))
	}
	assertNoPathOrInstanceLeak(t, issue.Err, append([]string{paths.home}, instances...)...)
}

func probeNextFD(t *testing.T) int {
	t.Helper()
	fd, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("probe /dev/null failed: %v", err)
	}
	if err := unix.Close(fd); err != nil {
		t.Fatalf("close probe fd failed: %v", err)
	}
	return fd
}

func TestAntigravityACPOtherOpenErrorsUnstable(t *testing.T) {
	var orig unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &orig); err != nil {
		t.Fatalf("Getrlimit(RLIMIT_NOFILE): %v", err)
	}
	restore := func() {
		_ = unix.Setrlimit(unix.RLIMIT_NOFILE, &orig)
	}
	t.Cleanup(restore)

	t.Run("container_open_emfile", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		instName := "synth-emfile-container"
		createSyntheticACPRoot(t, container, instName)

		nextFD := probeNextFD(t)
		limit := unix.Rlimit{Cur: uint64(nextFD), Max: orig.Max}
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatalf("Setrlimit(Cur=%d): %v", nextFD, err)
		}
		enum := paths.EnumerateRoots()
		restore()

		if len(enum.Roots) != 3 || enum.Truncated {
			t.Fatalf("container EMFILE: roots=%d truncated=%t", len(enum.Roots), enum.Truncated)
		}
		if len(enum.Issues) != 1 {
			t.Fatalf("container EMFILE: got %d issues, want 1: %+v", len(enum.Issues), enum.Issues)
		}
		issue := enum.Issues[0]
		if issue.RecordKey != paths.ACPContainerKey() || issue.Stable || issue.Category != AntigravityIssueUnreadable {
			t.Fatalf("container EMFILE: unexpected issue %+v", issue)
		}
		if !errors.Is(issue.Err, unix.EMFILE) {
			t.Fatalf("container EMFILE: err=%v, want EMFILE", issue.Err)
		}
		if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
			t.Fatalf("container EMFILE: reason=%q, want source_unreadable", antigravityReadFailureReason(issue.Err))
		}
		assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
	})

	t.Run("instance_open_emfile", func(t *testing.T) {
		paths, container := newSyntheticACPPaths(t)
		instName := "synth-emfile-instance"
		createSyntheticACPRoot(t, container, instName)

		var setErr error
		prev := antigravityEnumerateAfterList
		antigravityEnumerateAfterList = func() {
			nextFD, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				setErr = err
				return
			}
			_ = unix.Close(nextFD)
			limit := unix.Rlimit{Cur: uint64(nextFD), Max: orig.Max}
			setErr = unix.Setrlimit(unix.RLIMIT_NOFILE, &limit)
		}
		t.Cleanup(func() {
			antigravityEnumerateAfterList = prev
			restore()
		})

		enum := paths.EnumerateRoots()
		restore()
		if setErr != nil {
			t.Fatalf("failed to tighten RLIMIT_NOFILE in hook: %v", setErr)
		}
		if len(enum.Roots) != 3 || enum.Truncated {
			t.Fatalf("instance EMFILE: roots=%d truncated=%t", len(enum.Roots), enum.Truncated)
		}
		if len(enum.Issues) != 1 {
			t.Fatalf("instance EMFILE: got %d issues, want 1: %+v", len(enum.Issues), enum.Issues)
		}
		issue := enum.Issues[0]
		if issue.RecordKey == paths.ACPContainerKey() || !strings.HasPrefix(filepath.Base(filepath.Dir(issue.RecordKey)), antigravityACPInstanceKeyPref) {
			t.Fatalf("instance EMFILE: expected instance record key, got %q", issue.RecordKey)
		}
		if strings.Contains(issue.RecordKey, instName) {
			t.Fatalf("instance EMFILE: record key leaked instance name: %q", issue.RecordKey)
		}
		if issue.Stable || issue.Category != AntigravityIssueUnreadable {
			t.Fatalf("instance EMFILE: unexpected issue %+v", issue)
		}
		if !errors.Is(issue.Err, unix.EMFILE) {
			t.Fatalf("instance EMFILE: err=%v, want EMFILE", issue.Err)
		}
		if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
			t.Fatalf("instance EMFILE: reason=%q, want source_unreadable", antigravityReadFailureReason(issue.Err))
		}
		assertNoPathOrInstanceLeak(t, issue.Err, paths.home, instName)
	})
}

func TestAntigravityACPRecordKeyIndependentFormulaAndACPRootRecreate(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	instName := "synth-formula-inst"
	acpRoot := createSyntheticACPRoot(t, container, instName)
	instDir := filepath.Join(container, instName)

	var st unix.Stat_t
	if err := unix.Lstat(instDir, &st); err != nil {
		t.Fatalf("Lstat(%q): %v", instDir, err)
	}
	normalizedDev := int64(SourceDevice(uint64(st.Dev)))
	wantSum := sha256.Sum256([]byte(fmt.Sprintf("agentdeck-antigravity-acp-root\x00%d:%d", normalizedDev, st.Ino)))
	wantKey := filepath.Join(container, ".agentdeck-acp-"+hex.EncodeToString(wantSum[:16]), AntigravityACPRootName)

	enum1 := paths.EnumerateRoots()
	if len(enum1.Roots) != 4 || len(enum1.Issues) != 0 {
		t.Fatalf("enum1 = %+v", enum1)
	}
	if enum1.Roots[3].RecordKey != wantKey {
		t.Fatalf("RecordKey = %q, want %q", enum1.Roots[3].RecordKey, wantKey)
	}

	// Recreate only antigravity-acp while keeping the instance directory intact:
	// RecordKey must remain unchanged, while Digest must change due to new ACP root inode.
	if err := os.RemoveAll(acpRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instDir, ".inode-barrier"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(acpRoot, 0700); err != nil {
		t.Fatal(err)
	}

	enum2 := paths.EnumerateRoots()
	if len(enum2.Roots) != 4 || len(enum2.Issues) != 0 {
		t.Fatalf("enum2 = %+v", enum2)
	}
	if enum2.Roots[3].RecordKey != enum1.Roots[3].RecordKey {
		t.Fatalf("RecordKey changed when only antigravity-acp was recreated: %q != %q", enum2.Roots[3].RecordKey, enum1.Roots[3].RecordKey)
	}
	if enum2.Digest == enum1.Digest {
		t.Fatalf("Digest did not change after recreating antigravity-acp: %q", enum2.Digest)
	}
}

func TestAntigravityACPMultipleInstancesSameCategoryIssuesNotMerged(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	target := filepath.Join(paths.home, "outside-acp-symlink-target")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	instNames := []string{"synth-samecat-a", "synth-samecat-b"}
	wantKeys := make([]string, len(instNames))
	for i, name := range instNames {
		instDir := filepath.Join(container, name)
		if err := os.MkdirAll(instDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(instDir, AntigravityACPRootName)); err != nil {
			t.Fatal(err)
		}
		var st unix.Stat_t
		if err := unix.Lstat(instDir, &st); err != nil {
			t.Fatalf("Lstat(%q): %v", instDir, err)
		}
		wantKeys[i] = antigravityACPInstanceKey(container, uint64(st.Dev), st.Ino)
	}

	enum := paths.EnumerateRoots()
	if len(enum.Roots) != 3 || enum.Truncated {
		t.Fatalf("roots=%d truncated=%t, want 3 native only", len(enum.Roots), enum.Truncated)
	}
	if len(enum.Issues) != 2 {
		t.Fatalf("got %d issues, want 2 distinct instance issues: %+v", len(enum.Issues), enum.Issues)
	}
	if enum.Issues[0].RecordKey == enum.Issues[1].RecordKey {
		t.Fatalf("expected distinct record keys, both were %q", enum.Issues[0].RecordKey)
	}
	for i, issue := range enum.Issues {
		if issue.RecordKey != wantKeys[i] {
			t.Errorf("issues[%d].RecordKey = %q, want %q", i, issue.RecordKey, wantKeys[i])
		}
		if !issue.Stable || issue.Category != AntigravityIssueSymlink {
			t.Errorf("issues[%d] = %+v, want stable symlink issue", i, issue)
		}
		if antigravityReadFailureReason(issue.Err) != "source_unreadable" {
			t.Errorf("issues[%d] reason = %q, want source_unreadable", i, antigravityReadFailureReason(issue.Err))
		}
		assertNoPathOrInstanceLeak(t, issue.Err, append([]string{paths.home}, instNames...)...)
	}
}

func TestAntigravityNativeAndACPQuotaFileAdmission(t *testing.T) {
	paths, container := newSyntheticACPPaths(t)
	roots := paths.Roots()
	cliRoot, appRoot, ideRoot := roots[0], roots[1], roots[2]
	acpRoot := createSyntheticACPRoot(t, container, "synth-quota-inst")
	convID := "12345678-1234-1234-1234-1234567890ab"

	for _, dir := range []string{
		filepath.Join(cliRoot, "cache"),
		filepath.Join(appRoot, "cache"),
		filepath.Join(ideRoot, "cache"),
		filepath.Join(acpRoot, "cache"),
	} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "settings.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "onboarding.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Positive assertions for CLI root quota-related paths and their dir/file kinds.
	allowedCLI := []struct {
		path  string
		isDir bool
	}{
		{filepath.Join(cliRoot, "settings.json"), false},
		{filepath.Join(cliRoot, "cache"), true},
		{filepath.Join(cliRoot, "cache", "onboarding.json"), false},
	}
	for _, tc := range allowedCLI {
		isDir, ok := AntigravityPathKind(paths.home, tc.path)
		if !ok || isDir != tc.isDir {
			t.Errorf("AntigravityPathKind(%q) = (%t, %t), want (%t, true)", tc.path, isDir, ok, tc.isDir)
		}
		f, err := paths.Open(tc.path)
		if err != nil {
			t.Errorf("Open(%q) failed: %v", tc.path, err)
		} else {
			_ = f.Close()
		}
	}

	// Negative assertions for App, IDE, and ACP roots, plus deeper paths under native logs.
	rejected := []string{
		filepath.Join(appRoot, "settings.json"),
		filepath.Join(appRoot, "cache"),
		filepath.Join(appRoot, "cache", "onboarding.json"),
		filepath.Join(ideRoot, "settings.json"),
		filepath.Join(ideRoot, "cache"),
		filepath.Join(ideRoot, "cache", "onboarding.json"),
		filepath.Join(acpRoot, "settings.json"),
		filepath.Join(acpRoot, "cache"),
		filepath.Join(acpRoot, "cache", "onboarding.json"),
		filepath.Join(cliRoot, "settings.json", "x"),
		filepath.Join(cliRoot, "cache", "other.json"),
		filepath.Join(cliRoot, "cache", "onboarding.json", "x"),
		filepath.Join(AntigravityLogPath(cliRoot, convID, AntigravityPrimaryLog), "x"),
		filepath.Join(AntigravityLogPath(cliRoot, convID, AntigravityFullLog), "x"),
	}
	for _, p := range rejected {
		if _, ok := AntigravityPathKind(paths.home, p); ok {
			t.Errorf("AntigravityPathKind(%q) = allowed, want rejected", p)
		}
		if f, err := paths.Open(p); !errors.Is(err, ErrAntigravityPath) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("Open(%q) = %v, want ErrAntigravityPath", p, err)
		}
	}
}
