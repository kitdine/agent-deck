package ingest

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func rolloutFrame(t *testing.T, body string) []byte {
	t.Helper()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	return encoder.EncodeAll([]byte(body), nil)
}

func observeRollout(t *testing.T, path string, data []byte) Source {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return ObserveSource("codex", path, 0, info)
}

// failingReader serves a prefix of the file and then one error.
type failingReader struct {
	*os.File
	left int
	err  error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, r.err
	}
	n, err := r.File.Read(p[:min(len(p), r.left)])
	r.left -= n
	return n, err
}

func TestOnlyContentFailuresOfAGenerationAreRemembered(t *testing.T) {
	home := t.TempDir()
	frame := rolloutFrame(t, "{\"type\":\"synthetic\"}\n")
	oversized := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x88, 0x0b, 0x00, 0x00, '\n'}
	file := func(left int, err error) func(string) (io.ReadCloser, error) {
		return func(path string) (io.ReadCloser, error) {
			handle, openErr := os.Open(path)
			return &failingReader{File: handle, left: left, err: err}, openErr
		}
	}
	plain := func(path string) (io.ReadCloser, error) { return os.Open(path) }
	for name, row := range map[string]struct {
		data       []byte
		open       func(string) (io.ReadCloser, error)
		reason     string
		remembered bool
	}{
		"invalid":      {[]byte("not a frame"), plain, "rollout_invalid", true},
		"truncated":    {frame[:len(frame)-2], plain, "rollout_truncated_or_empty", true},
		"empty file":   {nil, plain, "rollout_truncated_or_empty", true},
		"empty output": {rolloutFrame(t, ""), plain, "rollout_truncated_or_empty", true},
		"window":       {oversized, plain, "rollout_limit_exceeded", true},
		"open": {frame, func(path string) (io.ReadCloser, error) {
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
		}, "source_unreadable", false},
		"permission": {frame, func(string) (io.ReadCloser, error) { return nil, os.ErrPermission }, "source_permission_denied", false},
		"read":       {frame, file(6, errors.New("synthetic device failure")), "source_unreadable", false},
		"first read": {frame, file(0, syscall.EIO), "source_unreadable", false},
		"cut while read": {frame, func(path string) (io.ReadCloser, error) {
			handle, err := os.Open(path)
			if err == nil {
				err = os.Truncate(path, 6)
			}
			// The opener hides the handle's own state, so the file is cut
			// after the check that precedes reading.
			return struct{ io.ReadCloser }{handle}, err
		}, "source_changed", false},
		"short read": {frame, func(path string) (io.ReadCloser, error) {
			handle, err := os.Open(path)
			if err == nil {
				err = os.Truncate(path, 6)
			}
			return handle, err
		}, "source_changed", false},
	} {
		t.Run(name, func(t *testing.T) {
			src := observeRollout(t, filepath.Join(home, ".codex", "sessions", name+".jsonl.zst"), row.data)
			_, err := ReadRollout(context.Background(), src, row.open, 0, nil, nil, func(Record) {})
			err = SourceFailure(src, err)
			cache := NewFailureCache(nil)
			cache.Remember(src, err, home, false)
			if issues := SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != row.reason || issues[0].Category != "codex_active" {
				t.Fatalf("issues=%+v err=%v", issues, err)
			}
			// Usage observes the same generation without a scan priority.
			src.Priority++
			if known := cache.Known(src) != nil; known != row.remembered || NeedsRetry(err) == row.remembered {
				t.Fatalf("remembered=%t retry=%t", known, NeedsRetry(err))
			}
			if row.remembered && UnprovenFailures(cache.Known(src), src.Client, nil) == nil {
				t.Fatal("a remembered failure lost its client")
			}
			if reported := cache.Snapshot([]Source{src}); reported[src.Path].Issue.Reason != row.reason {
				t.Fatalf("failure is not reported: %+v", reported)
			}
		})
	}
	src := observeRollout(t, filepath.Join(home, "version.jsonl.zst"), []byte("bad"))
	_, err := ReadRollout(context.Background(), src, plain, 0, nil, nil, nil)
	cache := NewFailureCache(nil)
	cache.Remember(src, SourceFailure(src, err), home, false)
	previous := rolloutDecoder
	t.Cleanup(func() { rolloutDecoder = previous })
	rolloutDecoder += " next"
	if cache.Known(src) != nil {
		t.Fatal("another decoder or limit reused an old verdict")
	}
}

func TestRememberedDecoderVersionMatchesVendoredModule(t *testing.T) {
	modules, err := os.ReadFile(filepath.Join("..", "..", "vendor", "modules.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(modules), "# github.com/klauspost/compress "+rolloutDecoderVersion+"\n") {
		t.Fatalf("rolloutDecoderVersion %s is not the vendored version", rolloutDecoderVersion)
	}
}

func TestPartialTailIsKeptOnlyForPlainRollouts(t *testing.T) {
	const body, tail = "{\"type\":\"synthetic\"}\n", `{"type":"unfinished`
	home := t.TempDir()
	for path, data := range map[string][]byte{"plain.jsonl": []byte(body + tail), "old.jsonl.zst": rolloutFrame(t, body+tail)} {
		src := observeRollout(t, filepath.Join(home, path), data)
		capture, err := ReadRollout(context.Background(), src, func(path string) (io.ReadCloser, error) { return os.Open(path) }, 0, nil, nil, nil)
		want := tail
		if src.Compressed() {
			want = ""
		}
		if err != nil || !capture.Incomplete || capture.Cursor != int64(len(body)) || string(capture.Partial) != want {
			t.Fatalf("%s capture=%+v err=%v", path, capture, err)
		}
	}
}

func TestDiscoverReportsUnlistedDirectoryAndKeepsItsScope(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	home := t.TempDir()
	for _, root := range []string{".codex/sessions", ".codex/archived_sessions", ".claude/projects"} {
		for _, name := range []string{"a/kept.jsonl", "m/hidden.jsonl", "z/kept.jsonl"} {
			observeRollout(t, filepath.Join(home, root, name), []byte("{}\n"))
		}
		blocked := filepath.Join(home, root, "m")
		if err := os.Chmod(blocked, 0300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	}
	// A link that leads nowhere is reported as its own source.
	if err := os.Symlink(filepath.Join(home, "nowhere"), filepath.Join(home, ".claude", "projects", "dangling.jsonl")); err != nil {
		t.Fatal(err)
	}
	// A name that exists but cannot be resolved is reported as its own source.
	for _, loop := range []string{".codex/sessions/loop.jsonl", ".claude/projects/loop.jsonl"} {
		if err := os.Symlink(filepath.Join(home, loop), filepath.Join(home, loop)); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := Discover(home)
	if err != nil || len(sources) != 12 {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
	observed := map[string]bool{}
	for _, src := range sources {
		observed[src.Path] = src.ReadError != nil
		reason := ""
		if issues := SourceIssues(SourceFailure(src, src.ReadError), home); len(issues) == 1 {
			reason = issues[0].Reason
		}
		if want := map[string]string{"m": "source_permission_denied", "loop.jsonl": "source_unreadable", "dangling.jsonl": "source_unreadable"}[filepath.Base(src.Path)]; reason != want {
			t.Fatalf("source %+v reason=%q want=%q", src, reason, want)
		}
	}
	// The directory cannot be listed, so even a name that does not exist there
	// stays; a removed name elsewhere goes.
	if SourceGone("codex", filepath.Join(home, ".codex", "sessions", "m", "deeper", "absent.jsonl"), observed, os.Stat) {
		t.Fatal("an unlisted directory removed its source")
	}
	if !SourceGone("codex", filepath.Join(home, ".codex", "sessions", "a", "absent.jsonl"), observed, os.Stat) {
		t.Fatal("a removed source stayed")
	}
}

func TestSourceGoneNeedsBothNamesAbsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.jsonl")
	for _, name := range []string{path, path + ".zst"} {
		if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if SourceGone("codex", path, nil, os.Stat) {
			t.Fatalf("%s exists", name)
		}
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if !SourceGone("codex", path, nil, os.Stat) {
		t.Fatal("absent source reported as present")
	}
	for _, client := range []string{"codex", "claude", ""} {
		if SourceGone(client, path, nil, func(string) (os.FileInfo, error) { return nil, os.ErrPermission }) {
			t.Fatal("an unreadable name counts as removed")
		}
	}
	// A directory that closed since the name was looked up proves nothing.
	if err := os.Chmod(filepath.Dir(path), 0); err != nil {
		t.Fatal(err)
	}
	gone := SourceGone("codex", path, nil, func(string) (os.FileInfo, error) { return nil, os.ErrNotExist })
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil || gone && os.Geteuid() != 0 {
		t.Fatalf("a name that cannot be examined counts as removed: %v", err)
	}
	if err := os.WriteFile(path+".zst", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !SourceGone("claude", path, nil, os.Stat) || SourceGone("", path, nil, os.Stat) {
		t.Fatal("only a Claude source has one representation")
	}
	// A parent that became a file proves its former children absent, even when
	// the inventory reports that file.
	for _, client := range []string{"codex", "claude"} {
		if !SourceGone(client, filepath.Join(path+".zst", "child.jsonl"), map[string]bool{path + ".zst": true}, os.Stat) {
			t.Fatal("a source below a file counts as present")
		}
	}
}

func TestDiscoverTreatsRootBelowAFileAsAbsent(t *testing.T) {
	home := t.TempDir()
	for _, parent := range []string{".codex", ".claude"} {
		if err := os.WriteFile(filepath.Join(home, parent), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if sources, err := Discover(home); err != nil || len(sources) != 0 {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
}

func TestUnprovenFailuresComparesGenerationsOfOneClient(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "a.jsonl")
	src := observeRollout(t, path, []byte("{}\n"))
	failure := SourceFailure(src, os.ErrPermission)
	for name, row := range map[string]struct {
		client   string
		before   []Source
		unproven bool
	}{
		"unchanged":    {"codex", []Source{src}, false},
		"not seen":     {"codex", nil, true},
		"other client": {"claude", nil, false},
		"unlisted":     {"codex", []Source{{Client: "codex", Path: path, Identity: "unreadable", ReadError: os.ErrPermission}}, true},
	} {
		if err := UnprovenFailures(errors.Join(failure), row.client, row.before); (err != nil) != row.unproven {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Links that stay unresolvable prove themselves; any change to one does not.
	for _, at := range []string{path, filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		for name, change := range map[string]func(hop string) error{
			"":         func(string) error { return nil },
			"replaced": func(string) error { return errors.Join(os.Rename(at, at+".old"), os.Symlink("none", at)) },
			"target":   func(string) error { return errors.Join(os.Remove(at), os.Symlink("gone", at)) },
			"hop":      func(hop string) error { return errors.Join(os.Remove(hop), os.Symlink("gone", hop)) },
			"resolves": func(hop string) error { return errors.Join(os.Remove(hop), os.Mkdir(hop, 0700)) },
			"removed":  func(string) error { return os.Remove(at) },
			"locked": func(hop string) error {
				locked := hop + ".locked"
				return errors.Join(os.Mkdir(locked, 0), os.Remove(hop), os.Symlink(filepath.Join(locked, "x"), hop))
			},
		} {
			for target, replaced := range map[string]bool{"none": true, "hop": false, filepath.Base(at): true} {
				if (name == "hop" || name == "resolves" || name == "locked") && replaced {
					continue
				}
				kept := filepath.Join(home, "kept")
				if err := os.Rename(at, kept); err != nil {
					t.Fatal(err)
				}
				hop := filepath.Join(filepath.Dir(at), "hop")
				if err := errors.Join(os.Symlink(target, at), os.Symlink("none", hop)); err != nil {
					t.Fatal(err)
				}
				before, err := Discover(home)
				if err != nil {
					t.Fatal(err)
				}
				before = WithHidden(home, before, []string{path})
				var failures error
				for _, src := range before {
					failures = errors.Join(failures, SourceFailure(src, src.ReadError))
				}
				if len(SourceFailures(failures)) == 0 {
					t.Fatalf("%s was not reported: %+v", at, before)
				}
				if err := change(hop); err != nil {
					t.Fatal(err)
				}
				if got := UnprovenFailures(failures, "codex", before) != nil; got != (name != "") {
					t.Errorf("%s -> %s %s: unproven=%t", filepath.Base(at), target, name, got)
				}
				for _, stale := range []string{at, at + ".old", hop, hop + ".locked"} {
					if err := os.RemoveAll(stale); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Rename(kept, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// A link to what exists but cannot be read is not unresolvable.
	locked := filepath.Join(home, "locked")
	if err := errors.Join(os.Mkdir(locked, 0), os.Rename(path, path+".kept"), os.Symlink(filepath.Join(locked, "file"), path)); err != nil {
		t.Fatal(err)
	}
	if before, err := Discover(home); err != nil || os.Geteuid() != 0 && UnprovenFailures(failure, "codex", before) == nil {
		t.Fatalf("a locked target was proven unchanged: %+v %v", before, err)
	}
	if err := os.Rename(path+".kept", path); err != nil {
		t.Fatal(err)
	}
	src = observeRollout(t, path, []byte("{}\n"))
	failure = SourceFailure(src, os.ErrPermission)
	// A rewrite that restores the size and the modification time.
	if err := os.WriteFile(path, []byte("[]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Unix(0, src.ModifiedAt), time.Unix(0, src.ModifiedAt)); err != nil {
		t.Fatal(err)
	}
	if UnprovenFailures(failure, "codex", []Source{src}) == nil {
		t.Fatal("a rewritten source was proven unchanged")
	}
	if err := os.WriteFile(path, []byte("{}\n{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if UnprovenFailures(failure, "codex", []Source{src}) == nil {
		t.Fatal("a changed source was proven unchanged")
	}
}

func TestDiscoverFollowsRootLinksInTheirOwnSpelling(t *testing.T) {
	home, real := t.TempDir(), t.TempDir()
	for _, name := range []string{"kept/a.jsonl", "elsewhere/b.jsonl"} {
		observeRollout(t, filepath.Join(real, name), []byte("{}\n"))
	}
	if err := os.Symlink(filepath.Join(real, "elsewhere"), filepath.Join(real, "kept", "linked")); err != nil {
		t.Fatal(err)
	}
	roots := []string{".codex/sessions", ".codex/archived_sessions", ".claude/projects"}
	link := func(target string) {
		t.Helper()
		for _, root := range roots {
			path := filepath.Join(home, root)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(path)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A file beside a root is no other name of the root.
	for _, root := range roots {
		observeRollout(t, filepath.Join(home, root+".zst"), []byte("{}\n"))
	}
	link(filepath.Join(real, "kept"))
	sources, err := Discover(home)
	if err != nil || len(sources) != len(roots) {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
	for _, src := range sources {
		if !slices.Contains(roots, strings.TrimPrefix(filepath.Dir(src.Path), home+"/")) || filepath.Base(src.Path) != "a.jsonl" || src.ReadError != nil || Validate(src) != nil || SourceClient(home, src.Path) != src.Client {
			t.Fatalf("source=%+v", src)
		}
	}
	for _, target := range []string{filepath.Join(real, "none"), "loop"} {
		var unlisted []Source
		// Concurrent walks may observe a new looping root as the link itself.
		for range 50 {
			if target == "loop" {
				for _, root := range roots {
					_ = os.Remove(filepath.Join(home, root))
					if err := os.Symlink(filepath.Join(home, root), filepath.Join(home, root)); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				link(target)
			}
			if unlisted, err = Discover(home); err != nil || len(unlisted) != len(roots) {
				t.Fatalf("%s sources=%+v err=%v", target, unlisted, err)
			}
		}
		observed := map[string]bool{}
		for _, src := range unlisted {
			observed[src.Path] = src.ReadError != nil
			if issues := SourceIssues(SourceFailure(src, src.ReadError), home); src.Path != filepath.Clean(src.Path) || src.Client == "" || src.Link == "" || len(issues) != 1 || issues[0].Reason != "source_unreadable" {
				t.Fatalf("source=%+v issues=%+v", src, issues)
			}
		}
		for _, src := range sources {
			if SourceGone(src.Client, src.Path, observed, os.Stat) {
				t.Fatalf("%s removed %s", target, src.Path)
			}
		}
	}
}

// Every pair of things two names can be resolves to one source, one report or
// a proven absence, for each client.
func TestSourceNamesResolveOneWay(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	const valid, nothing, unresolved, denied = "valid", "nothing", "unresolved", "denied"
	away := t.TempDir()
	observeRollout(t, filepath.Join(away, "file"), []byte("{}\n"))
	if err := os.MkdirAll(filepath.Join(away, "locked"), 0700); err != nil {
		t.Fatal(err)
	}
	observeRollout(t, filepath.Join(away, "locked", "file"), []byte("{}\n"))
	if err := os.Chmod(filepath.Join(away, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(away, "locked"), 0700) })
	link := func(target string) func(string) error {
		return func(name string) error { return os.Symlink(filepath.Join(away, target), name) }
	}
	kinds := map[string]struct {
		put   func(string) error
		class string
	}{
		"absent":               {func(string) error { return nil }, nothing},
		"file":                 {func(name string) error { return os.WriteFile(name, []byte("{}\n"), 0600) }, valid},
		"directory":            {func(name string) error { return os.Mkdir(name, 0700) }, nothing},
		"searchable directory": {func(name string) error { return os.Mkdir(name, 0300) }, "unlisted"},
		"pipe":                 {func(name string) error { return syscall.Mkfifo(name, 0600) }, unresolved},
		"link to file":         {link("file"), valid},
		"link to directory":    {link("locked"), unresolved},
		"link to nothing":      {link("none"), unresolved},
		"link below a file":    {link("file/none"), unresolved},
		"chain to nothing": {func(name string) error {
			if err := os.Symlink(filepath.Join(away, "none"), name+".hop"); err != nil {
				return err
			}
			return os.Symlink(name+".hop", name)
		}, unresolved},
		"looping link":          {func(name string) error { return os.Symlink(name, name) }, unresolved},
		"link to a locked file": {link("locked/file"), denied},
	}
	for client, root := range map[string]string{"codex": ".codex/sessions", "claude": ".claude/projects"} {
		for plainKind, plain := range kinds {
			for compressedKind, compressed := range kinds {
				home := t.TempDir()
				path := filepath.Join(home, root, "source.jsonl")
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				for name, put := range map[string]func(string) error{path: plain.put, path + ".zst": compressed.put} {
					if err := put(name); err != nil {
						t.Fatal(err)
					}
				}
				want := nothing
				switch classes := []string{plain.class, compressed.class}; {
				case classes[0] == valid:
					want = path
				case client == "codex" && classes[0] != denied && classes[1] == valid:
					want = path + ".zst"
				case classes[0] != nothing && classes[0] != "unlisted", client == "codex" && classes[1] != nothing && classes[1] != "unlisted":
					want = unresolved
				}
				sources, err := Discover(home)
				if err != nil {
					t.Fatal(err)
				}
				got, observed := nothing, map[string]bool{}
				for _, src := range sources {
					observed[src.Path] = src.ReadError != nil
					if src.Path == path && src.ReadError == nil {
						got = src.PhysicalPath()
						if Validate(src) != nil {
							t.Errorf("%s %s beside %s does not validate", client, plainKind, compressedKind)
						}
					} else if src.Path == path && (client == "codex" || plain.class != "unlisted") {
						got = unresolved
					}
				}
				// A directory that cannot be listed is reported beside a source of its
				// name, and keeps what it holds.
				for name, class := range map[string]string{path: plain.class, path + ".zst": compressed.class} {
					directory := SourceIssue{Path: strings.TrimPrefix(name, home+"/"), Reason: "source_permission_denied"}
					reported := false
					for _, src := range sources {
						for _, issue := range SourceIssues(SourceFailure(src, src.ReadError), home) {
							reported = reported || strings.TrimSuffix(issue.Path, "/") == directory.Path && issue.Reason == directory.Reason && src.PhysicalPath() != want
							if strings.Contains(issue.Path, "*") || strings.Contains(SourceFailure(src, src.ReadError).Error(), "*") {
								t.Errorf("%s %s beside %s: issue path %q", client, plainKind, compressedKind, issue.Path)
							}
						}
					}
					if class == "unlisted" && !reported {
						t.Errorf("%s %s beside %s: %s was not reported", client, plainKind, compressedKind, filepath.Base(name))
					}
					gone := SourceGone(client, filepath.Join(name, "child.jsonl"), observed, os.Stat)
					if class == "unlisted" && gone || (class == nothing || class == valid) && !gone {
						t.Errorf("%s %s beside %s: child of %s gone=%t", client, plainKind, compressedKind, filepath.Base(name), gone)
					}
				}
				// What discovery selected stays proven while nothing changes, unless
				// something that cannot be examined may be another source.
				var failures error
				for _, src := range sources {
					failures = errors.Join(failures, SourceFailure(src, src.ReadError))
				}
				examined := plain.class != denied && plain.class != "unlisted" && compressed.class != "unlisted" && (client == "claude" || compressed.class != denied)
				if unproven := UnprovenFailures(failures, client, sources); examined && unproven != nil {
					t.Errorf("%s %s beside %s: unchanged but unproven: %v", client, plainKind, compressedKind, unproven)
				} else if unproven == nil && compressed.class == denied && strings.Contains(plainKind, "nothing") && client == "codex" {
					t.Errorf("%s beside %s was proven", plainKind, compressedKind)
				} else if plain.class == "unlisted" && len(SourceFailures(failures)) != 0 && unproven == nil {
					t.Errorf("%s: an unlisted directory beside %s was proven", client, compressedKind)
				}
				gone := SourceGone(client, path, nil, os.Stat)
				if got != want || gone != (want == nothing) {
					t.Errorf("%s %s beside %s: got %s gone=%t, want %s", client, plainKind, compressedKind, got, gone, want)
				}
				if client == "codex" && strings.HasPrefix(want, home) && RolloutPath(client, path) != want {
					t.Errorf("%s beside %s reads %s", plainKind, compressedKind, RolloutPath(client, path))
				}
			}
		}
	}
}

// Only known sources below a link that leads nowhere, and not below a directory
// that is already reported, are added.
func TestWithHiddenAddsKnownSourcesBelowUnresolvableLinks(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(filepath.Join(home, "away"), 0700); err != nil {
		t.Fatal(err)
	}
	observeRollout(t, filepath.Join(root, "seen.jsonl"), []byte("{}\n"))
	for name, target := range map[string]string{"dangling": "none", "loop": "loop", "live": filepath.Join(home, "away"), "unused": "none"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	claude := filepath.Join(home, ".claude", "projects")
	if err := os.MkdirAll(filepath.Dir(claude), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("none", claude); err != nil {
		t.Fatal(err)
	}
	sources, err := Discover(home)
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
	if err := os.Symlink("none", filepath.Join(home, "stray")); err != nil {
		t.Fatal(err)
	}
	known := []string{"otel:thread", filepath.Join(home, "stray", "elsewhere.jsonl"), filepath.Join(claude, "day", "a.jsonl")}
	for _, name := range []string{"seen", "gone", "dangling/a", "loop/deep/a", "live/a"} {
		known = append(known, filepath.Join(root, name+".jsonl"))
	}
	got := []string{}
	// Both indexes may name the same source.
	for _, src := range WithHidden(home, sources, append(known, known...)) {
		got = append(got, strings.TrimPrefix(src.Path, home)+" "+src.Client)
		if filepath.Base(src.Path) != "seen.jsonl" && (src.ReadError == nil || src.Link == "" || len(SourceIssues(SourceFailure(src, src.ReadError), home)) != 1) {
			t.Fatalf("source=%+v", src)
		}
	}
	want := []string{"/.claude/projects claude", "/.codex/sessions/dangling/a.jsonl codex", "/.codex/sessions/loop/deep/a.jsonl codex", "/.codex/sessions/seen.jsonl codex"}
	if !slices.Equal(got, want) {
		t.Fatalf("sources=%v", got)
	}
}

// A source of the directory's name does not hide that the directory is reported.
func TestWithHiddenLeavesSourcesOfUnlistedDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	home := t.TempDir()
	directory := filepath.Join(home, ".codex", "sessions", "x.jsonl")
	observeRollout(t, directory+".zst", []byte("{}\n"))
	if err := errors.Join(os.Mkdir(directory, 0700), os.Symlink("none", filepath.Join(directory, "a.jsonl")), os.Chmod(directory, 0300)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
	sources, err := Discover(home)
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
	if got := WithHidden(home, sources, []string{filepath.Join(directory, "a.jsonl")}); len(got) != 2 {
		t.Fatalf("sources=%+v", got)
	}
}
