package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
