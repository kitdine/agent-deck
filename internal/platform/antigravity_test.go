package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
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
