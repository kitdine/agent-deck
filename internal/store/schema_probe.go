package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// errSchemaProbeSourceChanged reports that a source file changed while it was
// being copied, so the private snapshot may be torn and was discarded.
var errSchemaProbeSourceChanged = errors.New("probe source changed")

// A contention probe is diagnostic only. Do not copy and hash a large store
// when the operation already failed to acquire the state lock.
const schemaContentionProbeMaxBytes = 16 << 20
const schemaContentionProbeTimeout = time.Second

// APFS can spend seconds discarding the extents of a large clone. Small
// probe directories are cheap to remove in the opening process.
const schemaProbeAsyncCleanupBytes = 16 << 20

// The state lock does not stop Store handles opened earlier from committing
// while a locked open copies the files. Bound the fresh-snapshot retries so
// sustained instability still fails closed.
const schemaProbeLockedAttempts = 8

// The pause doubles after each attempt up to schemaProbeRetryPauseLimit, so
// the attempts span about a second. Tests shorten it.
var schemaProbeRetryPause = 20 * time.Millisecond

const schemaProbeRetryPauseLimit = 320 * time.Millisecond

// schemaProbeCopied runs after each attempt copies the sources and before it
// checks them. Tests replace it to change a source at that point.
var schemaProbeCopied = func() {}

// SQLite's read-only WAL connections can still create or update shared memory.
// Copy the main file and its recovery journals so SQLite can replay committed
// WAL frames or roll back uncommitted pages in the writable private snapshot.
//
// A snapshot whose settled function is not nil reads the main file in place
// through a hard link. Only readLinkedSchemaVersion may read it, and the
// caller must call settled afterwards: a main file that changed meanwhile
// makes what was read unusable.
type schemaProbe struct {
	path    string
	cleanup func()
	settled func() error
}

// retrySchemaProbe repeats a locked probe while its source keeps changing.
func retrySchemaProbe(ctx context.Context, attempt func() error) error {
	pause := schemaProbeRetryPause
	for count := 1; ; count++ {
		err := attempt()
		if !errors.Is(err, errSchemaProbeSourceChanged) || count == schemaProbeLockedAttempts {
			return err
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		pause = min(2*pause, schemaProbeRetryPauseLimit)
	}
}

func schemaProbeSnapshotAttempt(ctx context.Context, root string, verifyContent, allowLink bool) (schemaProbe, error) {
	path, cleanup, settled, err := schemaProbeFiles(ctx, root, verifyContent, allowLink)
	return schemaProbe{path: path, cleanup: cleanup, settled: settled}, err
}

// schemaProbeSQLite is the system SQLite shell that reads a linked main file.
// Tests replace it.
var schemaProbeSQLite = "/usr/bin/sqlite3"

// schemaProbeLinkRead runs after a linked main file was read and before the
// source is checked again. Tests replace it to change the source at that point.
var schemaProbeLinkRead = func() {}

// readLinkedSchemaVersion reads the schema version through a linked main file
// and a copy of its log. ok is false when the result is anything other than
// one version row; the caller then probes a private copy instead.
//
// The read runs in a child process without file locks and with the log index
// in memory. In this process SQLite would find the store's connections by the
// inode of the link and use their log index for the copied log, and closing a
// lock-free descriptor here would release the locks those connections hold.
func readLinkedSchemaVersion(ctx context.Context, path string) (version int, ok bool) {
	command := exec.CommandContext(ctx, schemaProbeSQLite, "-init", os.DevNull, "-batch", "-bail", "-readonly", "-vfs", "unix-none", path,
		"PRAGMA locking_mode=EXCLUSIVE; SELECT version FROM schema_metadata;")
	command.Env = []string{}
	output, err := command.Output()
	if err != nil {
		return 0, false
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 2 || lines[0] != "exclusive" {
		return 0, false
	}
	version, err = strconv.Atoi(lines[1])
	return version, err == nil && version >= 0
}

// schemaProbeFiles links the main file instead of copying it when allowLink is
// set and the store is in WAL mode with no rollback journal. Copying a large
// main file can block for many seconds while another process checkpoints into
// it, and the caller holds the state lock meanwhile.
func schemaProbeFiles(ctx context.Context, root string, verifyContent, allowLink bool) (string, func(), func() error, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, nil, err
	}
	// The contention fallback has no state lock and verifies the source
	// contents. A routine open can clone the files onto the same volume.
	clone := runtime.GOOS == "darwin" && !verifyContent
	var parent string
	if clone {
		parent = root
	}
	name := "agentdeck.sqlite3"
	type sourceFile struct {
		suffix string
		exists bool
		digest [32]byte
		info   os.FileInfo
	}
	files := []sourceFile{{suffix: ""}, {suffix: "-wal"}, {suffix: "-journal"}}
	var bytesLeft int64 = schemaContentionProbeMaxBytes
	var totalBytes int64
	var err error
	for i := range files {
		file := &files[i]
		source := filepath.Join(root, name+file.suffix)
		file.info, err = os.Stat(source)
		if os.IsNotExist(err) && file.suffix != "" {
			continue
		}
		if err != nil {
			return "", nil, nil, err
		}
		if !file.info.Mode().IsRegular() {
			return "", nil, nil, fmt.Errorf("invalid probe source")
		}
		if verifyContent {
			if file.info.Size() > bytesLeft {
				return "", nil, nil, errors.New("schema probe exceeds contention size limit")
			}
			bytesLeft -= file.info.Size()
		}
		totalBytes += file.info.Size()
		file.exists = true
	}
	// A rollback journal with content needs a writable private copy.
	link := allowLink && !verifyContent && runtime.GOOS == "darwin" && files[1].exists && (!files[2].exists || files[2].info.Size() == 0)
	if link {
		if _, err := os.Stat(schemaProbeSQLite); err != nil {
			link = false
		}
	}
	if link {
		// A hard link needs the volume of the source.
		parent = root
	}
	dir, err := os.MkdirTemp(parent, schemaProbeDirPrefix)
	if err != nil {
		return "", nil, nil, err
	}
	if link {
		if os.Link(filepath.Join(root, name), filepath.Join(dir, name)) != nil {
			_ = os.RemoveAll(dir)
			return schemaProbeFiles(ctx, root, verifyContent, false)
		}
	}
	cleanup := func() { removeSchemaProbe(dir, clone && !link && totalBytes >= schemaProbeAsyncCleanupBytes) }
	ok := false
	defer func() {
		if !ok {
			cleanup()
		}
	}()
	for i := range files {
		file := &files[i]
		if !file.exists {
			continue
		}
		source := filepath.Join(root, name+file.suffix)
		target := filepath.Join(dir, name+file.suffix)
		if link && file.suffix != "-wal" {
			// The main file is linked and an empty journal holds nothing.
			continue
		}
		if clone && !link {
			if err := cloneSchemaProbeFile(ctx, source, target); err != nil {
				return "", nil, nil, err
			}
			continue
		}
		dest, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", nil, nil, err
		}
		if verifyContent {
			hash := sha256.New()
			err = streamSchemaProbeFile(ctx, source, io.MultiWriter(dest, hash))
			copy(file.digest[:], hash.Sum(nil))
		} else {
			err = streamSchemaProbeFile(ctx, source, dest)
		}
		closeErr := dest.Close()
		if err != nil {
			return "", nil, nil, err
		}
		if closeErr != nil {
			return "", nil, nil, closeErr
		}
	}
	schemaProbeCopied()
	for _, file := range files {
		source := filepath.Join(root, name+file.suffix)
		info, err := os.Stat(source)
		if !file.exists && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", nil, nil, err
		}
		if link && file.suffix != "" {
			// Frames appended to the log since it was copied do not make the
			// copy inconsistent with an unchanged main file: SQLite reads the
			// valid frames of the copy and ignores the rest. A log restarted
			// during the copy does: its copy can begin with frames that were
			// already moved into the main file and are older than it.
			if !linkedSchemaProbeSidecarUnchanged(file.suffix, file.exists, file.info, info) {
				return "", nil, nil, errSchemaProbeSourceChanged
			}
			if file.suffix == "-wal" && !sameSchemaProbeLogGeneration(source, filepath.Join(dir, name+file.suffix)) {
				return "", nil, nil, errSchemaProbeSourceChanged
			}
			continue
		}
		if !file.exists || !os.SameFile(file.info, info) || file.info.Size() != info.Size() || !file.info.ModTime().Equal(info.ModTime()) {
			return "", nil, nil, errSchemaProbeSourceChanged
		}
		if !verifyContent {
			continue
		}
		hash := sha256.New()
		if err := streamSchemaProbeFile(ctx, source, hash); err != nil {
			return "", nil, nil, err
		}
		var digest [sha256.Size]byte
		copy(digest[:], hash.Sum(nil))
		if digest != file.digest {
			return "", nil, nil, errSchemaProbeSourceChanged
		}
	}
	ok = true
	if !link {
		return filepath.Join(dir, name), cleanup, nil, nil
	}
	main, journal := files[0].info, filepath.Join(root, name+"-journal")
	settled := func() error {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if !os.SameFile(main, info) || main.Size() != info.Size() || !main.ModTime().Equal(info.ModTime()) {
			return errSchemaProbeSourceChanged
		}
		if info, err := os.Stat(journal); err == nil && info.Size() != 0 {
			return errSchemaProbeSourceChanged
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return filepath.Join(dir, name), cleanup, settled, nil
}

// SQLite writes a new header, with new salts, before the first frame of each
// log generation.
const schemaProbeLogHeaderBytes = 32

// sameSchemaProbeLogGeneration reports whether the source log still has the
// header its copy began with, so the copy holds frames of one generation in
// the order they were appended. An empty copy holds no frames at all.
func sameSchemaProbeLogGeneration(source, copied string) bool {
	head := func(path string) ([]byte, bool) {
		file, err := os.Open(path)
		if err != nil {
			return nil, false
		}
		defer file.Close()
		buffer := make([]byte, schemaProbeLogHeaderBytes)
		n, err := io.ReadFull(file, buffer)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, false
		}
		return buffer[:n], true
	}
	copiedHead, ok := head(copied)
	if !ok {
		return false
	}
	if len(copiedHead) == 0 {
		return true
	}
	sourceHead, ok := head(source)
	return ok && len(copiedHead) == schemaProbeLogHeaderBytes && string(sourceHead) == string(copiedHead)
}

// linkedSchemaProbeSidecarUnchanged reports whether a sidecar of a linked main
// file still allows reading it: the same log file, and no rollback journal
// with content.
func linkedSchemaProbeSidecarUnchanged(suffix string, existed bool, before, after os.FileInfo) bool {
	if suffix == "-wal" {
		return existed && os.SameFile(before, after)
	}
	return after.Size() == 0
}

// A probe terminated before its cleanup leaves its directory behind, and a
// clone of a large store keeps that space allocated.
const schemaProbeDirPrefix = "agentdeck-schema-probe-"

// Contention probes run without the state lock, so one in the system temporary
// directory may still be in use. They are bounded by
// schemaContentionProbeTimeout; this age is far beyond any live one.
const schemaProbeAbandonedAge = time.Hour

// sweepAbandonedSchemaProbes removes probe directories that an earlier process
// left behind. The caller holds the state lock. Probes in the state root are
// created only under that lock, so each one found there is abandoned. That
// does not hold when the system temporary directory is the state root, because
// contention probes are created there without the lock.
func sweepAbandonedSchemaProbes(root string) {
	temp := os.TempDir()
	rootInfo, rootErr := os.Stat(root)
	tempInfo, tempErr := os.Stat(temp)
	if rootErr != nil || tempErr != nil || os.SameFile(rootInfo, tempInfo) {
		// Unknown identity takes the conservative threshold as well.
		sweepSchemaProbeDirs(root, schemaProbeAbandonedAge)
		return
	}
	sweepSchemaProbeDirs(root, 0)
	sweepSchemaProbeDirs(temp, schemaProbeAbandonedAge)
}

func sweepSchemaProbeDirs(parent string, minAge time.Duration) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), schemaProbeDirPrefix) {
			continue
		}
		// Lstat rejects a symlink planted under the probe name.
		dir := filepath.Join(parent, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !ownedByCurrentUser(info) {
			continue
		}
		if minAge > 0 && time.Since(info.ModTime()) < minAge {
			continue
		}
		removeSchemaProbe(dir, schemaProbeDirBytes(dir) >= schemaProbeAsyncCleanupBytes)
	}
}

func schemaProbeDirBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid()
}

func removeSchemaProbe(dir string, async bool) {
	if async {
		// The child owns cleanup even if the desktop runner terminates the
		// helper's process group. No SQLite connection to the snapshot remains.
		command := exec.Command("/bin/rm", "-rf", "--", dir)
		command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if command.Start() == nil {
			go func() { _ = command.Wait() }()
			return
		}
	}
	_ = os.RemoveAll(dir)
}

// schemaProbeCP is the system copy tool that clones probe files in a child
// process. Tests replace it.
var schemaProbeCP = "/bin/cp"

func runSchemaProbeCommand(ctx context.Context, command *exec.Cmd) error {
	var killedByCancel atomic.Bool
	if cancel := command.Cancel; cancel != nil {
		command.Cancel = func() error {
			err := cancel()
			if err == nil {
				killedByCancel.Store(true)
			}
			return err
		}
	}
	err := command.Run()
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil && killedByCancel.Load() && exitedBySIGKILL(err) {
		return ctxErr
	}
	return err
}

func exitedBySIGKILL(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ProcessState == nil {
		return false
	}
	status, ok := exitErr.ProcessState.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}

func cloneSchemaProbeFile(ctx context.Context, source, target string) error {
	// macOS cp -c uses clonefile with a copyfile fallback. Keeping both
	// operations in a child process preserves SQLite locks owned by this one.
	if err := runSchemaProbeCommand(ctx, exec.CommandContext(ctx, schemaProbeCP, "-c", source, target)); err != nil {
		return fmt.Errorf("copy schema probe file: %w", err)
	}
	return os.Chmod(target, 0600)
}

func streamSchemaProbeFile(ctx context.Context, path string, dest io.Writer) error {
	// Closing a descriptor for the main file releases this process's POSIX
	// locks on it. Keep source descriptors in the child during copy and hash.
	command := exec.CommandContext(ctx, "/bin/cat", path)
	command.Stdout = dest
	return runSchemaProbeCommand(ctx, command)
}
