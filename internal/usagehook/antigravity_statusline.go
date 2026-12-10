package usagehook

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

const (
	antigravityStatusLinePath  = "~/.gemini/antigravity-cli/settings.json"
	antigravityStatusLinePrior = "usagehook-statusline-antigravity-prior.json"
	maxStatusLineConfigBytes   = 1 << 20
	antigravityInstalling      = "installing"
	antigravityRestoring       = "restoring"
)

var antigravityCaptureArgv = []string{"quota", "capture", "--client", "antigravity"}

var errAntigravityConfigChanged = errors.New("config_changed")

// StatusLinePreview contains only the settings UI's safe management facts.
type StatusLinePreview struct {
	Owner               string
	PriorCommandPresent *bool
	FingerprintMatches  *bool
	CanRestore          bool
}

type antigravityStatusLineRecord struct {
	Version      int    `json:"version"`
	RootID       string `json:"root_id"`
	Executable   string `json:"executable"`
	BeforeDigest string `json:"before_digest"`
	Prior        string `json:"prior"`
	Installed    string `json:"installed"`
	Phase        string `json:"phase"`
}

type antigravityStatusLineSnapshot struct {
	path string
	mode fs.FileMode
	doc  []byte
	raw  json.RawMessage
}

func (m *Manager) readAntigravityStatusLine() (antigravityStatusLineSnapshot, error) {
	paths, err := platform.NewAntigravityPaths(m.environment.Home)
	if err != nil {
		return antigravityStatusLineSnapshot{}, err
	}
	path := filepath.Join(paths.Roots()[0], "settings.json")
	file, err := paths.Open(path)
	if err != nil {
		return antigravityStatusLineSnapshot{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !m.ownsFile(info) {
		return antigravityStatusLineSnapshot{}, errAntigravityConfigChanged
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxStatusLineConfigBytes+1))
	if err != nil || len(raw) > maxStatusLineConfigBytes || !json.Valid(raw) {
		return antigravityStatusLineSnapshot{}, errAntigravityConfigChanged
	}
	keys, err := orderedObjectKeys(raw)
	if err != nil {
		return antigravityStatusLineSnapshot{}, errAntigravityConfigChanged
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if seen[key] {
			return antigravityStatusLineSnapshot{}, errAntigravityConfigChanged
		}
		seen[key] = true
	}
	value, _, err := topLevelValueSpanRaw(raw, statusLineKey)
	return antigravityStatusLineSnapshot{path: path, mode: info.Mode(), doc: raw, raw: value}, err
}

func readPrivateStatusLineFile(path string) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 ||
		st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 {
		return nil, errors.New("invalid private status-line record")
	}
	const maxRecord = 8 * maxStatusLineConfigBytes
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil || len(data) > maxRecord {
		return nil, errors.New("invalid private status-line record")
	}
	return data, nil
}

func (m *Manager) antigravityOwner() (root, id, executable string) {
	if !filepath.IsAbs(m.environment.StateDir) {
		return "", "", ""
	}
	root, err := platform.GuardStateRoot(m.environment.StateDir)
	if err != nil {
		return "", "", ""
	}
	var st unix.Stat_t
	if unix.Lstat(root, &st) != nil || st.Uid != uint32(os.Geteuid()) ||
		st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&07777 != 0700 {
		return "", "", ""
	}
	id = fmt.Sprintf("%d:%d", uint64(st.Dev), st.Ino)
	executable = m.environment.Executable
	if executable == "" {
		executable, _ = os.Executable()
	}
	executable, _ = filepath.EvalSymlinks(executable)
	if !filepath.IsAbs(executable) {
		return "", "", ""
	}
	return root, id, executable
}

func (m *Manager) antigravityRecord(root string) (rec antigravityStatusLineRecord, exists bool, err error) {
	if root == "" {
		return rec, false, errors.New("missing status-line state root")
	}
	data, err := readPrivateStatusLineFile(filepath.Join(root, antigravityStatusLinePrior))
	if errors.Is(err, fs.ErrNotExist) {
		return rec, false, nil
	}
	if err != nil || json.Unmarshal(data, &rec) != nil || rec.Version != 1 ||
		rec.RootID == "" || !filepath.IsAbs(rec.Executable) || !json.Valid([]byte(rec.Installed)) ||
		(rec.Prior != "" && !json.Valid([]byte(rec.Prior))) ||
		(rec.Phase != antigravityInstalling && rec.Phase != antigravityRestoring) {
		return antigravityStatusLineRecord{}, true, errors.New("invalid private status-line record")
	}
	command, ok := decodeStatusLineCommandEntry(json.RawMessage(rec.Installed))
	if _, state, managed := parseManagedCommandRoute(command, antigravityCaptureArgv); !ok || !managed || !m.sameAntigravityRoot(state, root) {
		return antigravityStatusLineRecord{}, true, errors.New("invalid private status-line binding")
	}
	return rec, true, nil
}

func (m *Manager) sameAntigravityRoot(state, root string) bool {
	if state == "" {
		state = filepath.Join(m.environment.Home, ".agentdeck")
	}
	physical, err := filepath.EvalSymlinks(state)
	return err == nil && filepath.IsAbs(physical) && physical == root
}

func (m *Manager) currentAntigravityOwner(raw json.RawMessage, root, ownExecutable string) string {
	command, ok := decodeStatusLineCommandEntry(raw)
	if !ok || !anyManagedStatusLineCommand(command) {
		return "none"
	}
	exe, state, ok := parseManagedCommandRoute(command, antigravityCaptureArgv)
	if !ok || !m.sameAntigravityRoot(state, root) {
		return "other"
	}
	if exe != "" {
		target, _ := filepath.EvalSymlinks(exe)
		if target == "" || target != ownExecutable {
			return "other"
		}
	}
	return "self"
}

func priorAntigravityCommand(raw json.RawMessage) (string, bool) {
	command, ok := decodeStatusLineCommandEntry(raw)
	if !ok || strings.TrimSpace(command) == "" || anyManagedStatusLineCommand(command) {
		return "", false
	}
	var flags struct {
		Enabled json.RawMessage `json:"enabled"`
	}
	if json.Unmarshal(raw, &flags) != nil || flags.Enabled != nil && !bytes.Equal(flags.Enabled, []byte("true")) {
		return "", false
	}
	return command, true
}

func (m *Manager) AntigravityStatusLinePreview() StatusLinePreview {
	snapshot, err := m.readAntigravityStatusLine()
	if errors.Is(err, fs.ErrNotExist) {
		return StatusLinePreview{Owner: "none", PriorCommandPresent: boolPointer(false)}
	}
	if err != nil {
		return StatusLinePreview{Owner: "unknown"}
	}
	root, id, exe := m.antigravityOwner()
	owner := m.currentAntigravityOwner(snapshot.raw, root, exe)
	preview := StatusLinePreview{Owner: owner}
	record, exists, err := m.antigravityRecord(root)
	if err != nil {
		return preview
	}
	if !exists || owner == "none" && record.Phase == antigravityRestoring && sameStatusLine(snapshot.raw, record.Prior) {
		if owner == "none" {
			_, prior := priorAntigravityCommand(snapshot.raw)
			preview.PriorCommandPresent = boolPointer(prior)
		}
		return preview
	}
	if !sameAntigravityRoot(record.RootID, id) || record.Executable != exe {
		preview.Owner = "other"
		return preview
	}
	_, prior := priorAntigravityCommand(json.RawMessage(record.Prior))
	matched := owner == "self" && sameStatusLine(snapshot.raw, record.Installed)
	preview.PriorCommandPresent = boolPointer(prior)
	preview.FingerprintMatches = boolPointer(matched)
	preview.CanRestore = matched && m.antigravityCanWrite(snapshot.path, snapshot.mode)
	return preview
}

func boolPointer(value bool) *bool { return &value }

func (m *Manager) AntigravityCaptureManaged() bool {
	snapshot, err := m.readAntigravityStatusLine()
	if err != nil {
		return false
	}
	root, id, exe := m.antigravityOwner()
	rec, exists, err := m.antigravityRecord(root)
	return err == nil && exists && sameAntigravityRoot(rec.RootID, id) && rec.Executable == exe &&
		sameStatusLine(snapshot.raw, rec.Installed) && m.currentAntigravityOwner(snapshot.raw, root, exe) == "self"
}

// AntigravityCaptureRegistered reports whether Antigravity's settings still
// hold the registration recorded for this state root. It does not compare the
// running program, which the managed-command check covers.
func (m *Manager) AntigravityCaptureRegistered() bool {
	snapshot, err := m.readAntigravityStatusLine()
	if err != nil {
		return false
	}
	root, id, _ := m.antigravityOwner()
	rec, exists, err := m.antigravityRecord(root)
	return err == nil && exists && sameAntigravityRoot(rec.RootID, id) && sameStatusLine(snapshot.raw, rec.Installed)
}

func (m *Manager) PriorAntigravityStatusLineCommand() (string, bool) {
	root, id, exe := m.antigravityOwner()
	rec, found, err := m.antigravityRecord(root)
	if err != nil || !found || !sameAntigravityRoot(rec.RootID, id) || rec.Executable != exe {
		return "", false
	}
	return priorAntigravityCommand(json.RawMessage(rec.Prior))
}

func (m *Manager) antigravityCanWrite(path string, mode fs.FileMode) bool {
	physical, err := platform.GuardClientWrite(path)
	return err == nil && physical == path && mode.Perm()&0200 != 0 && unix.Access(filepath.Dir(path), unix.W_OK) == nil
}

// AntigravityStatusLineChange pins the native snapshot used for preflight.
// A parent settings change can preflight every restoration before any write.
type AntigravityStatusLineChange struct {
	manager  *Manager
	snapshot antigravityStatusLineSnapshot
	record   antigravityStatusLineRecord
	root     string
	want     string
	result   Result
	applied  bool
}

func (m *Manager) PlanAntigravityStatusLine(enable, consent bool) (*AntigravityStatusLineChange, Result) {
	result := Result{Client: ClientAntigravity, Path: antigravityStatusLinePath, Trust: TrustNotApplicable, Configuration: ConfigurationAbsent}
	failed := func(reason string) (*AntigravityStatusLineChange, Result) {
		result.Outcome, result.Error = OutcomeFailed, reason
		result.Configuration = ConfigurationModified
		return nil, result
	}
	writeRefused := "write_refused"
	if !enable {
		writeRefused = "disable_write_refused"
	}
	root, id, exe := m.antigravityOwner()
	if root == "" {
		return failed(writeRefused)
	}
	snapshot, err := m.readAntigravityStatusLine()
	if errors.Is(err, fs.ErrNotExist) && !enable {
		result.Outcome = OutcomeAbsent
		if consent {
			result.Outcome, result.Error = OutcomeRestoreIncomplete, "restore_incomplete"
		}
		return nil, result
	}
	if err != nil {
		return failed(writeRefused)
	}
	record, exists, readErr := m.antigravityRecord(root)
	if readErr == nil && exists && (!sameAntigravityRoot(record.RootID, id) || record.Executable != exe) {
		return failed("owner_mismatch")
	}
	owner := m.currentAntigravityOwner(snapshot.raw, root, exe)
	if owner == "other" {
		return failed("owner_mismatch")
	}
	matched := readErr == nil && exists && owner == "self" && sameStatusLine(snapshot.raw, record.Installed)

	var want string
	if enable {
		if matched {
			result.Outcome, result.Configuration = OutcomeUnchanged, ConfigurationConfigured
			return nil, result
		}
		if readErr != nil || owner != "none" || consent && (!exists || record.Phase != antigravityRestoring || !sameStatusLine(snapshot.raw, record.Prior)) {
			return failed("config_changed")
		}
		digest := antigravityConfigDigest(snapshot.doc)
		if exists && record.Phase == antigravityInstalling && (!sameStatusLine(snapshot.raw, record.Prior) || digest != record.BeforeDigest) {
			return failed("config_changed")
		}
		command := strings.TrimSpace(m.environment.AgentDeckCommand) + " " + strings.Join(antigravityCaptureArgv, " ")
		if m.currentAntigravityOwner(commandStatusLine(command), root, exe) != "self" {
			return failed(writeRefused)
		}
		want = string(commandStatusLine(command))
		record = antigravityStatusLineRecord{Version: 1, RootID: id, Executable: exe, BeforeDigest: digest,
			Prior: string(snapshot.raw), Installed: want, Phase: antigravityInstalling}
		result.Outcome, result.Configuration = OutcomeConfigured, ConfigurationConfigured
	} else {
		if !matched {
			switch {
			case readErr == nil && exists && record.Phase == antigravityRestoring && sameStatusLine(snapshot.raw, record.Prior):
				result.Outcome = OutcomeRemoved
			case exists && readErr == nil:
				return failed("config_changed")
			case owner == "self" || consent:
				result.Outcome, result.Error = OutcomeRestoreIncomplete, "restore_incomplete"
			default:
				result.Outcome = OutcomeAbsent
			}
			return nil, result
		}
		want = record.Prior
		record.Phase = antigravityRestoring
		result.Outcome = OutcomeRemoved
	}
	if !m.antigravityCanWrite(snapshot.path, snapshot.mode) {
		return failed(writeRefused)
	}
	return &AntigravityStatusLineChange{manager: m, snapshot: snapshot, record: record, root: root, want: want, result: result}, result
}

// sameAntigravityRoot compares the state root a record was written for with
// the current one by inode. Both are "device:inode"; a volume's device number
// can differ after a restart, and the record is read from inside that root.
func sameAntigravityRoot(recorded, current string) bool {
	_, was, okWas := strings.Cut(recorded, ":")
	_, is, okIs := strings.Cut(current, ":")
	return okWas && okIs && was != "" && was == is
}

// sameStatusLine compares a native statusLine value with a recorded one by
// content. Antigravity rewrites its settings file with its own indentation,
// which changes the bytes of a value it did not change.
func sameStatusLine(native json.RawMessage, recorded string) bool {
	if string(native) == recorded {
		return true
	}
	decode := func(raw []byte) (any, bool) {
		// Numbers compare by their text, not as floating point.
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		return value, decoder.Decode(new(any)) == io.EOF
	}
	left, leftOK := decode(native)
	right, rightOK := decode([]byte(recorded))
	return leftOK && rightOK && reflect.DeepEqual(left, right)
}

func commandStatusLine(command string) json.RawMessage {
	entry := struct {
		statusLineCommandEntry
		Enabled          bool `json:"enabled"`
		StackWithDefault bool `json:"stack_with_default"`
	}{statusLineCommandEntry{Type: "command", Command: command}, true, true}
	raw, _ := json.Marshal(entry)
	return raw
}

func antigravityConfigDigest(raw []byte) string {
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func (c *AntigravityStatusLineChange) Apply() Result {
	m := c.manager
	result := c.result
	fail := func(reason string) Result {
		result.Outcome, result.Configuration, result.Error = OutcomeFailed, ConfigurationModified, reason
		return result
	}
	recordPath := filepath.Join(c.root, antigravityStatusLinePrior)
	rootOK := func() bool {
		root, id, exe := m.antigravityOwner()
		return root == c.root && sameAntigravityRoot(c.record.RootID, id) && exe == c.record.Executable
	}
	writeRefused := "write_refused"
	if c.record.Phase == antigravityRestoring {
		writeRefused = "disable_write_refused"
	}
	if !rootOK() || !m.antigravityCanWrite(c.snapshot.path, c.snapshot.mode) {
		return fail(writeRefused)
	}
	encoded, _ := json.Marshal(c.record)
	if err := m.replaceFileAtomic(recordPath, encoded, privateFileMode, func() error {
		if !rootOK() {
			return errAntigravityConfigChanged
		}
		return m.checkAntigravitySnapshot(c.snapshot)
	}); err != nil || syncStatusLineDir(c.root) != nil {
		if errors.Is(err, errAntigravityConfigChanged) {
			return fail("config_changed")
		}
		return fail(writeRefused)
	}
	if err := m.replaceAntigravityValue(c.snapshot, c.want); err != nil {
		if errors.Is(err, errAntigravityConfigChanged) {
			return fail("config_changed")
		}
		return fail(writeRefused)
	}
	c.applied = true
	after, err := m.readAntigravityStatusLine()
	if err != nil || string(after.raw) != c.want || !rootOK() || syncStatusLineDir(filepath.Dir(c.snapshot.path)) != nil {
		return fail("config_changed")
	}
	return result
}

func (c *AntigravityStatusLineChange) Compensate() error {
	if !c.applied {
		return nil
	}
	root, id, exe := c.manager.antigravityOwner()
	if root != c.root || !sameAntigravityRoot(c.record.RootID, id) || exe != c.record.Executable {
		return errAntigravityConfigChanged
	}
	current, err := c.manager.readAntigravityStatusLine()
	if err != nil || current.path != c.snapshot.path || string(current.raw) != c.want {
		return errAntigravityConfigChanged
	}
	if err := c.manager.replaceAntigravityValue(current, string(c.snapshot.raw)); err != nil {
		return errors.New("restore_incomplete")
	}
	return syncStatusLineDir(filepath.Dir(current.path))
}

func (m *Manager) replaceAntigravityValue(snapshot antigravityStatusLineSnapshot, want string) error {
	var contents []byte
	var err error
	if want == "" {
		contents, err = removeTopLevelValue(snapshot.doc, statusLineKey)
	} else {
		contents, err = setTopLevelValue(snapshot.doc, statusLineKey, json.RawMessage(want))
	}
	if err != nil || len(contents) > maxStatusLineConfigBytes {
		return errAntigravityConfigChanged
	}
	if !m.antigravityCanWrite(snapshot.path, snapshot.mode) {
		return errors.New("write_refused")
	}
	return m.replaceFileAtomic(snapshot.path, contents, snapshot.mode, func() error {
		if !m.antigravityCanWrite(snapshot.path, snapshot.mode) {
			return errors.New("write_refused")
		}
		return m.checkAntigravitySnapshot(snapshot)
	})
}

func (m *Manager) checkAntigravitySnapshot(previous antigravityStatusLineSnapshot) error {
	current, err := m.readAntigravityStatusLine()
	if err != nil || current.mode != previous.mode || current.path != previous.path || !bytes.Equal(current.doc, previous.doc) {
		return errAntigravityConfigChanged
	}
	return nil
}

func syncStatusLineDir(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
