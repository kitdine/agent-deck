package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const AntigravityClient = "antigravity"
const AntigravitySummaryDB = "conversation_summaries.db"
const AntigravityPrimaryLog = "transcript.jsonl"
const AntigravityFullLog = "transcript_full.jsonl"

var antigravityRoots = [...]string{"antigravity-cli", "antigravity", "antigravity-ide"}
var ErrAntigravityPath = errors.New("unadmitted Antigravity path")

// AntigravityPaths is anchored to the physical home supplied by the caller.
type AntigravityPaths struct{ home string }

func NewAntigravityPaths(home string) (AntigravityPaths, error) {
	if !filepath.IsAbs(home) {
		return AntigravityPaths{}, ErrAntigravityPath
	}
	physical, err := filepath.EvalSymlinks(home)
	if err != nil {
		return AntigravityPaths{}, err
	}
	return AntigravityPaths{home: physical}, nil
}

func (p AntigravityPaths) Roots() [3]string {
	var roots [3]string
	for i, root := range antigravityRoots {
		roots[i] = filepath.Join(p.home, ".gemini", root)
	}
	return roots
}

func AntigravityConversationID(id string) bool {
	return id != "" && id != "." && id != ".." && len(id) <= 255 && utf8.ValidString(id) &&
		!strings.ContainsAny(id, "/\\\x00") && strings.IndexFunc(id, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func AntigravityLogPath(root, id, name string) string {
	return filepath.Join(root, "brain", id, ".system_generated", "logs", name)
}

// AntigravityPathKind identifies the fixed tree shape, including the directory
// ancestors needed to observe creation. The boolean is false outside the tree.
func AntigravityPathKind(home, path string) (directory, allowed bool) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false, false
	}
	relative, err := filepath.Rel(home, path)
	if err != nil {
		return false, false
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if parts[0] != ".gemini" {
		return false, false
	}
	if len(parts) == 1 {
		return true, true
	}
	switch parts[1] {
	case "antigravity-cli", "antigravity", "antigravity-ide":
	default:
		return false, false
	}
	if len(parts) == 2 {
		return true, true
	}
	switch parts[2] {
	case AntigravitySummaryDB, AntigravitySummaryDB + "-wal", AntigravitySummaryDB + "-shm":
		return false, len(parts) == 3
	case "settings.json":
		return false, len(parts) == 3 && parts[1] == antigravityRoots[0]
	case "cache":
		if parts[1] == antigravityRoots[0] {
			if len(parts) == 3 {
				return true, true
			}
			return false, len(parts) == 4 && parts[3] == "onboarding.json"
		}
	case "brain":
		if len(parts) >= 4 && !AntigravityConversationID(parts[3]) ||
			len(parts) >= 5 && parts[4] != ".system_generated" ||
			len(parts) >= 6 && parts[5] != "logs" {
			return false, false
		}
		if len(parts) <= 6 {
			return true, true
		}
		return false, len(parts) == 7 && (parts[6] == AntigravityPrimaryLog || parts[6] == AntigravityFullLog)
	}
	return false, false
}

// Open opens a whitelisted file or directory without following symlinks in
// any component. O_NONBLOCK prevents special files from blocking before fstat.
func (p AntigravityPaths) Open(path string) (*os.File, error) {
	directory, allowed := AntigravityPathKind(p.home, path)
	if !allowed {
		return nil, ErrAntigravityPath
	}
	return openAntigravityPath(path, directory)
}

// AntigravityConversationDB is the database a client keeps for one
// conversation; suffix names a SQLite sidecar or is empty.
func AntigravityConversationDB(root, id, suffix string) string {
	return filepath.Join(root, "conversations", id+".db"+suffix)
}

// OpenConversationDB opens one conversation database or sidecar under the
// same no-follow rules as Open. The directory is not part of the watched
// tree: it is read on demand, for a conversation whose log is being read.
func (p AntigravityPaths) OpenConversationDB(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrAntigravityPath
	}
	relative, err := filepath.Rel(p.home, path)
	if err != nil {
		return nil, ErrAntigravityPath
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != 4 || parts[0] != ".gemini" || parts[2] != "conversations" {
		return nil, ErrAntigravityPath
	}
	switch parts[1] {
	case "antigravity-cli", "antigravity", "antigravity-ide":
	default:
		return nil, ErrAntigravityPath
	}
	name := parts[3]
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if base, found := strings.CutSuffix(name, suffix); found {
			name = base
			break
		}
	}
	id, ok := strings.CutSuffix(name, ".db")
	if !ok || !AntigravityConversationID(id) {
		return nil, ErrAntigravityPath
	}
	return openAntigravityPath(path, false)
}

func openAntigravityPath(path string, directory bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Open("/", flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, part := range parts {
		openFlags := flags
		if directory || i < len(parts)-1 {
			openFlags |= unix.O_DIRECTORY
		}
		var expected unix.Stat_t
		isFile := !directory && i == len(parts)-1
		if isFile {
			err := unix.Fstatat(fd, part, &expected, unix.AT_SYMLINK_NOFOLLOW)
			if err != nil || expected.Mode&unix.S_IFMT != unix.S_IFREG || expected.Nlink != 1 {
				_ = unix.Close(fd)
				if err != nil {
					return nil, &os.PathError{Op: "stat Antigravity path", Path: path, Err: err}
				}
				return nil, ErrAntigravityPath
			}
		}
		next, err := unix.Openat(fd, part, openFlags, 0)
		_ = unix.Close(fd)
		if err != nil {
			if isFile && errors.Is(err, os.ErrNotExist) {
				// The file disappeared after the no-follow stat.
				return nil, ErrAntigravityPath
			}
			return nil, &os.PathError{Op: "open Antigravity path", Path: path, Err: err}
		}
		fd = next
		if isFile {
			var actual unix.Stat_t
			if err := unix.Fstat(fd, &actual); err != nil || actual.Dev != expected.Dev ||
				actual.Ino != expected.Ino || actual.Mode&unix.S_IFMT != unix.S_IFREG || actual.Nlink != 1 {
				_ = unix.Close(fd)
				return nil, ErrAntigravityPath
			}
		}
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || directory && !info.IsDir() || !directory && !info.Mode().IsRegular() {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrAntigravityPath
	}
	return file, nil
}
