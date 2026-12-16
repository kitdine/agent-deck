package installation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxPublicationRenames(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "candidate"), filepath.Join(dir, "installed")
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v, want %q", path, got, err, want)
		}
	}
	write(source, "candidate")
	write(destination, "installed")
	if err := renamePublicationExclusive(source, destination); !errors.Is(err, unix.EEXIST) {
		t.Fatalf("exclusive rename over existing destination = %v, want EEXIST", err)
	}
	check(source, "candidate")
	check(destination, "installed")
	if err := swapPublicationPaths(source, destination); err != nil {
		t.Fatal(err)
	}
	check(source, "installed")
	check(destination, "candidate")
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	if err := swapPublicationPaths(source, destination); !errors.Is(err, unix.ENOENT) {
		t.Fatalf("swap with absent destination = %v, want ENOENT", err)
	}
	check(source, "installed")
	if err := renamePublicationExclusive(source, destination); err != nil {
		t.Fatal(err)
	}
	check(destination, "installed")
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exclusive rename left source behind: %v", err)
	}
}

func TestLinuxPublicationRefusesPathsAcrossMounts(t *testing.T) {
	source := filepath.Join(t.TempDir(), "candidate")
	if err := os.WriteFile(source, []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	// procfs is a separate mount and cannot hold a regular candidate file.
	destination := "/proc/self/agentdeck-publication-test"
	if err := renamePublicationExclusive(source, destination); !errors.Is(err, unix.EXDEV) {
		t.Fatalf("cross-mount exclusive rename = %v, want EXDEV", err)
	}
	if err := swapPublicationPaths(source, destination); !errors.Is(err, unix.EXDEV) {
		t.Fatalf("cross-mount swap = %v, want EXDEV", err)
	}
	got, err := os.ReadFile(source)
	if err != nil || string(got) != "candidate" {
		t.Fatalf("failed renames changed source: %q, %v", got, err)
	}
}
