package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const AntigravityClient = "antigravity"
const AntigravitySummaryDB = "conversation_summaries.db"
const AntigravityPrimaryLog = "transcript.jsonl"
const AntigravityFullLog = "transcript_full.jsonl"
const AntigravityACPRootName = "antigravity-acp"
const AntigravityNativeFamily = "native"

const (
	AntigravityACPMaxEntries = 256
	AntigravityACPMaxRoots   = 64
)

const (
	AntigravityIssuePermission   = "permission"
	AntigravityIssueSymlink      = "symlink"
	AntigravityIssueNotDirectory = "not_directory"
	AntigravityIssueEntryLimit   = "entry_limit"
	AntigravityIssueRootLimit    = "root_limit"
	AntigravityIssueChanged      = "changed"
	AntigravityIssueUnreadable   = "unreadable"
)

const (
	antigravityACPContainerKeyDir = ".agentdeck-acp"
	antigravityACPInstanceKeyPref = ".agentdeck-acp-"
	antigravityACPRecordKeySeed   = "agentdeck-antigravity-acp-root"
)

var antigravityRoots = [...]string{"antigravity-cli", "antigravity", "antigravity-ide"}
var antigravityACPContainerParts = [...]string{".t3", "userdata", "providers", "antigravity"}

var (
	ErrAntigravityPath               = errors.New("unadmitted Antigravity path")
	ErrAntigravityACPEntryLimit      = errors.New("Antigravity ACP container entry limit exceeded")
	ErrAntigravityACPRootLimit       = errors.New("Antigravity ACP root limit exceeded")
	ErrAntigravityEnumerationChanged = fmt.Errorf("Antigravity ACP container changed during enumeration: %w", io.ErrUnexpectedEOF)
	ErrAntigravityUnreadable         = errors.New("unreadable Antigravity ACP root")
)

// antigravityEnumerateAfterList is a test hook invoked after listing the ACP
// container directory and before stating entries.
var antigravityEnumerateAfterList func()

// AntigravitySourceRoot describes one admitted Antigravity source root.
type AntigravitySourceRoot struct {
	Path      string
	RecordKey string
	Family    string
	ACP       bool
}

// AntigravityRootIssue describes a container- or instance-level enumeration
// problem. Err never contains a filesystem path or instance directory name.
// EnumerateRoots deduplicates issues that share the same (RecordKey, Category,
// Stable) tuple; a single RecordKey may still carry multiple issues with
// distinct categories (for example, changed and root_limit on the container key
// within the same enumeration).
type AntigravityRootIssue struct {
	RecordKey string
	Err       error
	Stable    bool
	Category  string
}

// AntigravityRootEnumeration is the result of enumerating native and ACP roots.
// ContainerPresent is true iff the ACP container directory existed and was
// opened without error. EligibleEntries is the count of direct container
// entries matching AntigravityACPInstanceName inspected during enumeration; it
// is 0 when the container is absent, unreadable, or truncated by the entry
// limit.
type AntigravityRootEnumeration struct {
	Roots            []AntigravitySourceRoot
	Issues           []AntigravityRootIssue
	Truncated        bool
	Digest           string
	ContainerPresent bool
	EligibleEntries  int
}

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

// ACPContainer returns the fixed T3 Antigravity ACP container directory under
// the physical home.
func (p AntigravityPaths) ACPContainer() string {
	return filepath.Join(p.home, ".t3", "userdata", "providers", "antigravity")
}

// ACPContainerKey returns the non-path record key for container-level ACP
// issues.
func (p AntigravityPaths) ACPContainerKey() string {
	return filepath.Join(p.ACPContainer(), antigravityACPContainerKeyDir, AntigravityACPRootName)
}

func antigravityACPInstanceKey(container string, dev uint64, ino uint64) string {
	normalizedDev := int64(SourceDevice(dev))
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d:%d", antigravityACPRecordKeySeed, normalizedDev, ino)))
	return filepath.Join(container, antigravityACPInstanceKeyPref+hex.EncodeToString(sum[:16]), AntigravityACPRootName)
}

// AntigravityACPInstanceName validates a T3 ACP instance directory name.
func AntigravityACPInstanceName(name string) bool {
	if len(name) == 0 || len(name) > 128 || name[0] == '.' {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if !((b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}

func sanitizeEnumerationErr(err error) error {
	if err == nil {
		return nil
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return ErrAntigravityUnreadable
}

func isPermissionErr(err error) bool {
	return errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) || errors.Is(err, os.ErrPermission)
}

type acpRootIdentity struct {
	dev int64
	ino uint64
}

// EnumerateRoots returns the ordered native and ACP source roots, any
// enumeration issues, truncation status, and a deterministic SHA-256 digest.
func (p AntigravityPaths) EnumerateRoots() AntigravityRootEnumeration {
	native := p.Roots()
	enum := AntigravityRootEnumeration{
		Roots: make([]AntigravitySourceRoot, 0, len(native)),
	}
	for _, root := range native {
		enum.Roots = append(enum.Roots, AntigravitySourceRoot{
			Path:      root,
			RecordKey: root,
			Family:    AntigravityNativeFamily,
		})
	}

	container := p.ACPContainer()
	containerKey := p.ACPContainerKey()
	var acpIDs []acpRootIdentity

	fd, present, issue := p.openACPContainerNoFollow(containerKey)
	enum.ContainerPresent = present
	if issue != nil {
		enum.Issues = append(enum.Issues, *issue)
		enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
		return enum
	}
	if !present {
		enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
		return enum
	}
	defer unix.Close(fd)

	listFD, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		enum.Issues = append(enum.Issues, AntigravityRootIssue{
			RecordKey: containerKey,
			Err:       sanitizeEnumerationErr(err),
			Stable:    false,
			Category:  AntigravityIssueUnreadable,
		})
		enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
		return enum
	}
	listFile := os.NewFile(uintptr(listFD), "")
	names, err := listFile.Readdirnames(AntigravityACPMaxEntries + 1)
	_ = listFile.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		enum.Issues = append(enum.Issues, AntigravityRootIssue{
			RecordKey: containerKey,
			Err:       sanitizeEnumerationErr(err),
			Stable:    isPermissionErr(err),
			Category:  issueCategoryForErr(err),
		})
		enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
		return enum
	}
	if len(names) > AntigravityACPMaxEntries {
		enum.Truncated = true
		enum.Issues = append(enum.Issues, AntigravityRootIssue{
			RecordKey: containerKey,
			Err:       ErrAntigravityACPEntryLimit,
			Stable:    true,
			Category:  AntigravityIssueEntryLimit,
		})
		enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
		return enum
	}

	sort.Strings(names)
	if antigravityEnumerateAfterList != nil {
		antigravityEnumerateAfterList()
	}

	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	type issueKey struct {
		recordKey string
		category  string
		stable    bool
	}
	seenIssues := make(map[issueKey]bool)
	addIssue := func(issue AntigravityRootIssue) {
		key := issueKey{recordKey: issue.RecordKey, category: issue.Category, stable: issue.Stable}
		if seenIssues[key] {
			return
		}
		seenIssues[key] = true
		enum.Issues = append(enum.Issues, issue)
	}
	acpCount := 0
	recordChanged := func() {
		addIssue(AntigravityRootIssue{
			RecordKey: containerKey,
			Err:       ErrAntigravityEnumerationChanged,
			Stable:    false,
			Category:  AntigravityIssueChanged,
		})
	}

	for _, name := range names {
		if !AntigravityACPInstanceName(name) {
			continue
		}
		enum.EligibleEntries++

		var entryStat unix.Stat_t
		if err := unix.Fstatat(fd, name, &entryStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) {
				recordChanged()
				continue
			}
			addIssue(AntigravityRootIssue{
				RecordKey: containerKey,
				Err:       sanitizeEnumerationErr(err),
				Stable:    isPermissionErr(err),
				Category:  issueCategoryForErr(err),
			})
			continue
		}

		entryType := entryStat.Mode & unix.S_IFMT
		if entryType == unix.S_IFLNK {
			instKey := antigravityACPInstanceKey(container, uint64(entryStat.Dev), entryStat.Ino)
			addIssue(AntigravityRootIssue{
				RecordKey: instKey,
				Err:       unix.ELOOP,
				Stable:    true,
				Category:  AntigravityIssueSymlink,
			})
			continue
		}
		if entryType != unix.S_IFDIR {
			continue
		}

		instKey := antigravityACPInstanceKey(container, uint64(entryStat.Dev), entryStat.Ino)
		instFD, err := unix.Openat(fd, name, flags|unix.O_DIRECTORY, 0)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				recordChanged()
				continue
			}
			addIssue(issueForOpenErr(instKey, err))
			continue
		}

		var acpStat unix.Stat_t
		err = unix.Fstatat(instFD, AntigravityACPRootName, &acpStat, unix.AT_SYMLINK_NOFOLLOW)
		if err != nil {
			_ = unix.Close(instFD)
			if errors.Is(err, unix.ENOENT) {
				continue
			}
			addIssue(issueForOpenErr(instKey, err))
			continue
		}

		acpType := acpStat.Mode & unix.S_IFMT
		if acpType == unix.S_IFLNK {
			_ = unix.Close(instFD)
			addIssue(AntigravityRootIssue{
				RecordKey: instKey,
				Err:       unix.ELOOP,
				Stable:    true,
				Category:  AntigravityIssueSymlink,
			})
			continue
		}
		if acpType != unix.S_IFDIR {
			_ = unix.Close(instFD)
			addIssue(AntigravityRootIssue{
				RecordKey: instKey,
				Err:       unix.ENOTDIR,
				Stable:    true,
				Category:  AntigravityIssueNotDirectory,
			})
			continue
		}

		acpFD, err := unix.Openat(instFD, AntigravityACPRootName, flags|unix.O_DIRECTORY, 0)
		_ = unix.Close(instFD)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				recordChanged()
				continue
			}
			addIssue(issueForOpenErr(instKey, err))
			continue
		}

		var openedACPStat unix.Stat_t
		statErr := unix.Fstat(acpFD, &openedACPStat)
		_ = unix.Close(acpFD)
		if statErr != nil {
			addIssue(AntigravityRootIssue{
				RecordKey: instKey,
				Err:       sanitizeEnumerationErr(statErr),
				Stable:    false,
				Category:  AntigravityIssueUnreadable,
			})
			continue
		}

		if acpCount >= AntigravityACPMaxRoots {
			enum.Truncated = true
			addIssue(AntigravityRootIssue{
				RecordKey: containerKey,
				Err:       ErrAntigravityACPRootLimit,
				Stable:    true,
				Category:  AntigravityIssueRootLimit,
			})
			continue
		}

		acpCount++
		enum.Roots = append(enum.Roots, AntigravitySourceRoot{
			Path:      filepath.Join(container, name, AntigravityACPRootName),
			RecordKey: instKey,
			Family:    instKey,
			ACP:       true,
		})
		acpIDs = append(acpIDs, acpRootIdentity{
			dev: int64(SourceDevice(uint64(openedACPStat.Dev))),
			ino: openedACPStat.Ino,
		})
	}

	enum.Digest = antigravityEnumerationDigest(enum.Roots, acpIDs, enum.Issues, enum.Truncated)
	return enum
}

func issueCategoryForErr(err error) string {
	switch {
	case isPermissionErr(err):
		return AntigravityIssuePermission
	case errors.Is(err, unix.ELOOP):
		return AntigravityIssueSymlink
	case errors.Is(err, unix.ENOTDIR):
		return AntigravityIssueNotDirectory
	default:
		return AntigravityIssueUnreadable
	}
}

func issueForOpenErr(recordKey string, err error) AntigravityRootIssue {
	switch {
	case isPermissionErr(err):
		return AntigravityRootIssue{
			RecordKey: recordKey,
			Err:       sanitizeEnumerationErr(err),
			Stable:    true,
			Category:  AntigravityIssuePermission,
		}
	case errors.Is(err, unix.ELOOP):
		return AntigravityRootIssue{
			RecordKey: recordKey,
			Err:       unix.ELOOP,
			Stable:    true,
			Category:  AntigravityIssueSymlink,
		}
	case errors.Is(err, unix.ENOTDIR):
		return AntigravityRootIssue{
			RecordKey: recordKey,
			Err:       unix.ENOTDIR,
			Stable:    true,
			Category:  AntigravityIssueNotDirectory,
		}
	default:
		return AntigravityRootIssue{
			RecordKey: recordKey,
			Err:       sanitizeEnumerationErr(err),
			Stable:    false,
			Category:  AntigravityIssueUnreadable,
		}
	}
}

func (p AntigravityPaths) openACPContainerNoFollow(containerKey string) (int, bool, *AntigravityRootIssue) {
	if !filepath.IsAbs(p.home) {
		issue := AntigravityRootIssue{
			RecordKey: containerKey,
			Err:       ErrAntigravityPath,
			Stable:    true,
			Category:  AntigravityIssueUnreadable,
		}
		return -1, false, &issue
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_DIRECTORY
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		issue := issueForOpenErr(containerKey, err)
		return -1, false, &issue
	}
	homeParts := strings.Split(strings.TrimPrefix(p.home, "/"), "/")
	for _, part := range homeParts {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, flags, 0)
		_ = unix.Close(fd)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				return -1, false, nil
			}
			issue := issueForOpenErr(containerKey, err)
			return -1, false, &issue
		}
		fd = next
	}

	for _, seg := range antigravityACPContainerParts {
		var st unix.Stat_t
		if err := unix.Fstatat(fd, seg, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			_ = unix.Close(fd)
			if errors.Is(err, unix.ENOENT) {
				return -1, false, nil
			}
			issue := issueForOpenErr(containerKey, err)
			return -1, false, &issue
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			_ = unix.Close(fd)
			issue := AntigravityRootIssue{
				RecordKey: containerKey,
				Err:       unix.ELOOP,
				Stable:    true,
				Category:  AntigravityIssueSymlink,
			}
			return -1, false, &issue
		case unix.S_IFDIR:
		default:
			_ = unix.Close(fd)
			issue := AntigravityRootIssue{
				RecordKey: containerKey,
				Err:       unix.ENOTDIR,
				Stable:    true,
				Category:  AntigravityIssueNotDirectory,
			}
			return -1, false, &issue
		}
		next, err := unix.Openat(fd, seg, flags, 0)
		_ = unix.Close(fd)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				return -1, false, nil
			}
			issue := issueForOpenErr(containerKey, err)
			return -1, false, &issue
		}
		fd = next
	}
	return fd, true, nil
}

func antigravityEnumerationDigest(roots []AntigravitySourceRoot, acpIDs []acpRootIdentity, issues []AntigravityRootIssue, truncated bool) string {
	h := sha256.New()
	writeField := func(s string) {
		_, _ = h.Write([]byte(strconv.Itoa(len(s))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	acpIdx := 0
	writeField("roots")
	for _, root := range roots {
		writeField(root.RecordKey)
		writeField(root.Family)
		if root.ACP {
			writeField("acp")
			if acpIdx < len(acpIDs) {
				writeField(fmt.Sprintf("%d:%d", acpIDs[acpIdx].dev, acpIDs[acpIdx].ino))
				acpIdx++
			}
		} else {
			writeField("native")
		}
	}
	writeField("issues")
	for _, issue := range issues {
		writeField(issue.RecordKey)
		writeField(issue.Category)
		if issue.Stable {
			writeField("1")
		} else {
			writeField("0")
		}
		if issue.Err != nil {
			writeField(issue.Err.Error())
		} else {
			writeField("")
		}
	}
	writeField("truncated")
	if truncated {
		writeField("1")
	} else {
		writeField("0")
	}
	return hex.EncodeToString(h.Sum(nil))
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
	if parts[0] == ".t3" {
		return antigravityACPPathKind(parts)
	}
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
	return antigravityRootSubpathKind(parts[2:], parts[1] == antigravityRoots[0])
}

func antigravityACPPathKind(parts []string) (directory, allowed bool) {
	if len(parts) < 4 || parts[0] != ".t3" || parts[1] != "userdata" || parts[2] != "providers" || parts[3] != "antigravity" {
		return false, false
	}
	if len(parts) == 4 {
		return true, true
	}
	if !AntigravityACPInstanceName(parts[4]) {
		return false, false
	}
	if len(parts) == 5 {
		return true, true
	}
	if parts[5] != AntigravityACPRootName {
		return false, false
	}
	if len(parts) == 6 {
		return true, true
	}
	return antigravityRootSubpathKind(parts[6:], false)
}

func antigravityRootSubpathKind(sub []string, allowQuotaFiles bool) (directory, allowed bool) {
	switch sub[0] {
	case AntigravitySummaryDB, AntigravitySummaryDB + "-wal", AntigravitySummaryDB + "-shm":
		return false, len(sub) == 1
	case "settings.json":
		return false, allowQuotaFiles && len(sub) == 1
	case "cache":
		if allowQuotaFiles {
			if len(sub) == 1 {
				return true, true
			}
			return false, len(sub) == 2 && sub[1] == "onboarding.json"
		}
	case "brain":
		if len(sub) >= 2 && !AntigravityConversationID(sub[1]) ||
			len(sub) >= 3 && sub[2] != ".system_generated" ||
			len(sub) >= 4 && sub[3] != "logs" {
			return false, false
		}
		if len(sub) <= 4 {
			return true, true
		}
		return false, len(sub) == 5 && (sub[4] == AntigravityPrimaryLog || sub[4] == AntigravityFullLog)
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
	var name string
	switch {
	case len(parts) == 4 && parts[0] == ".gemini" && parts[2] == "conversations":
		switch parts[1] {
		case "antigravity-cli", "antigravity", "antigravity-ide":
		default:
			return nil, ErrAntigravityPath
		}
		name = parts[3]
	case len(parts) == 8 && parts[0] == ".t3" && parts[1] == "userdata" && parts[2] == "providers" &&
		parts[3] == "antigravity" && AntigravityACPInstanceName(parts[4]) &&
		parts[5] == AntigravityACPRootName && parts[6] == "conversations":
		name = parts[7]
	default:
		return nil, ErrAntigravityPath
	}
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
