package scanruntime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDarwinRuntimeParentUsesProtectedPerUserTemporaryDirectory(t *testing.T) {
	longTemp := filepath.Join(t.TempDir(), strings.Repeat("x", 98))
	t.Setenv("TMPDIR", longTemp)
	state := t.TempDir()
	parent, err := scanRuntimeParent(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(parent) })
	if parent == filepath.Join(os.TempDir(), "ad-s") {
		t.Fatalf("long TMPDIR was not replaced with compact runtime parent: %q", parent)
	}
	if parent == filepath.Join("/tmp", fmt.Sprintf("ad-s-%d", os.Geteuid())) {
		t.Fatalf("long TMPDIR used predictable pre-creatable parent: %q", parent)
	}
	again, err := scanRuntimeParent(state)
	if err != nil || again != parent {
		t.Fatalf("stable compact runtime parent=%q err=%v, want %q", again, err, parent)
	}
	if endpoint := filepath.Join(parent, strings.Repeat("f", 24), "w"); len(endpoint) >= 104 {
		t.Fatalf("runtime endpoint exceeds macOS sockaddr_un limit: %d %q", len(endpoint), endpoint)
	}
}

func TestCompactDarwinRuntimeParentConvergesAcrossConcurrentCallers(t *testing.T) {
	state := t.TempDir()
	const callers = 16
	parents := make(chan string, callers)
	errorsFound := make(chan error, callers)
	var wait sync.WaitGroup
	for index := 0; index < callers; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			parent, err := compactDarwinRuntimeParent(state)
			if err != nil {
				errorsFound <- err
				return
			}
			parents <- parent
		}()
	}
	wait.Wait()
	close(parents)
	close(errorsFound)
	for err := range errorsFound {
		t.Fatal(err)
	}
	want := ""
	for parent := range parents {
		if want == "" {
			want = parent
			t.Cleanup(func() { _ = os.Remove(want) })
		}
		if parent != want {
			t.Fatalf("concurrent runtime parent=%q want=%q", parent, want)
		}
	}
	if want == "" {
		t.Fatal("no concurrent caller resolved a runtime parent")
	}
	info, err := os.Lstat(want)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("runtime parent mode=%v isDir=%t", info.Mode(), info.IsDir())
	}
}
