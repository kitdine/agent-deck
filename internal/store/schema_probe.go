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
	"strings"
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
const (
	schemaProbeLockedAttempts = 3
	schemaProbeRetryPause     = 20 * time.Millisecond
)

// schemaProbeCopied runs after each attempt copies the sources and before it
// checks them. Tests replace it to change a source at that point.
var schemaProbeCopied = func() {}

// SQLite's read-only WAL connections can still create or update shared memory.
// Copy the main file and its recovery journals so SQLite can replay committed
// WAL frames or roll back uncommitted pages in the writable private snapshot.
func schemaProbeSnapshot(ctx context.Context, root string, verifyContent bool) (string, func(), error) {
	if verifyContent {
		// The contention fallback treats any failure as an unknown version.
		return schemaProbeSnapshotAttempt(ctx, root, true)
	}
	for attempt := 1; ; attempt++ {
		path, cleanup, err := schemaProbeSnapshotAttempt(ctx, root, false)
		if !errors.Is(err, errSchemaProbeSourceChanged) || attempt == schemaProbeLockedAttempts {
			return path, cleanup, err
		}
		timer := time.NewTimer(time.Duration(attempt) * schemaProbeRetryPause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func schemaProbeSnapshotAttempt(ctx context.Context, root string, verifyContent bool) (string, func(), error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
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
			return "", nil, err
		}
		if !file.info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("invalid probe source")
		}
		if verifyContent {
			if file.info.Size() > bytesLeft {
				return "", nil, errors.New("schema probe exceeds contention size limit")
			}
			bytesLeft -= file.info.Size()
		}
		totalBytes += file.info.Size()
		file.exists = true
	}
	dir, err := os.MkdirTemp(parent, schemaProbeDirPrefix)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { removeSchemaProbe(dir, clone && totalBytes >= schemaProbeAsyncCleanupBytes) }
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
		if clone {
			if err := cloneSchemaProbeFile(ctx, source, target); err != nil {
				return "", nil, err
			}
			continue
		}
		dest, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", nil, err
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
			return "", nil, err
		}
		if closeErr != nil {
			return "", nil, closeErr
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
			return "", nil, err
		}
		if !file.exists || !os.SameFile(file.info, info) || file.info.Size() != info.Size() || !file.info.ModTime().Equal(info.ModTime()) {
			return "", nil, errSchemaProbeSourceChanged
		}
		if !verifyContent {
			continue
		}
		hash := sha256.New()
		if err := streamSchemaProbeFile(ctx, source, hash); err != nil {
			return "", nil, err
		}
		var digest [sha256.Size]byte
		copy(digest[:], hash.Sum(nil))
		if digest != file.digest {
			return "", nil, errSchemaProbeSourceChanged
		}
	}
	ok = true
	return filepath.Join(dir, name), cleanup, nil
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

func cloneSchemaProbeFile(ctx context.Context, source, target string) error {
	// macOS cp -c uses clonefile with a copyfile fallback. Keeping both
	// operations in a child process preserves SQLite locks owned by this one.
	if err := exec.CommandContext(ctx, "/bin/cp", "-c", source, target).Run(); err != nil {
		return fmt.Errorf("copy schema probe file: %w", err)
	}
	return os.Chmod(target, 0600)
}

func streamSchemaProbeFile(ctx context.Context, path string, dest io.Writer) error {
	// Closing a descriptor for the main file releases this process's POSIX
	// locks on it. Keep source descriptors in the child during copy and hash.
	command := exec.CommandContext(ctx, "/bin/cat", path)
	command.Stdout = dest
	return command.Run()
}
