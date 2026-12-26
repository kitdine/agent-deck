package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/buildinfo"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

// The App starts this entry directly with its inherited pipes. It never
// enters the command tree, state upgrade, or process trace setup.
const residentCommand = "desktop-resident"

func runResidentCommand(args []string, stdin, stdout, stderr *os.File) int {
	if len(args) != 0 {
		return residentExit(stderr, desktop.ErrResidentProtocol)
	}
	if err := validateResidentPipes(stdin, stdout); err != nil {
		return residentExit(stderr, err)
	}
	// Give the transport an interruptible owner for each descriptor. The
	// original standard streams may have been opened in blocking mode.
	input, err := takeResidentPipe(stdin, "resident input")
	if err != nil {
		return residentExit(stderr, err)
	}
	out, err := takeResidentPipe(stdout, "resident output")
	if err != nil {
		_ = input.Close()
		return residentExit(stderr, err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	process := &residentProcess{}
	server := desktop.ResidentServer{
		Build: buildinfo.Current(), Resolve: process.resolve,
		CheckDescriptors: process.checkDescriptors, ReleaseOwnership: platform.ReleaseStateOwnership,
	}
	return residentExit(stderr, server.Serve(ctx, input, residentPipeOutput{out}))
}

type residentPipeOutput struct{ *os.File }

func (p residentPipeOutput) TryWriteResidentFrame(frame []byte) error {
	conn, err := p.SyscallConn()
	if err != nil {
		return err
	}
	var writeErr error
	controlErr := conn.Control(func(fd uintptr) {
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil || flags&unix.O_NONBLOCK == 0 {
			writeErr = desktop.ErrResidentIO
			return
		}
		n, err := unix.Write(int(fd), frame)
		if err != nil || n != len(frame) {
			writeErr = desktop.ErrResidentIO
		}
	})
	return errors.Join(controlErr, writeErr)
}

func residentExit(stderr *os.File, err error) int {
	var refused *platform.ErrStateOwnershipRefused
	var event string
	switch {
	case errors.Is(err, desktop.ErrResidentCleanup):
		event = desktop.ErrResidentCleanup.Error()
	case errors.As(err, &refused):
		event = "state_ownership_refused"
	case errors.Is(err, desktop.ErrResidentIdentity):
		event = desktop.ErrResidentIdentity.Error()
	case errors.Is(err, desktop.ErrResidentProtocol):
		event = desktop.ErrResidentProtocol.Error()
	case err == nil || errors.Is(err, context.Canceled):
		return 0
	default:
		event = desktop.ErrResidentIO.Error()
	}
	// A diagnostic is one bounded classification. A stalled or missing parent
	// must not keep the process alive on its diagnostic pipe.
	fd := int(stderr.Fd())
	var info unix.Stat_t
	if unix.Fstat(fd, &info) == nil && info.Mode&unix.S_IFMT == unix.S_IFIFO && unix.SetNonblock(fd, true) == nil {
		_, _ = unix.Write(fd, []byte(event+"\n"))
	}
	return 1
}

func validateResidentPipes(input, output *os.File) error {
	inFD, outFD := input.Fd(), output.Fd()
	var inputStat unix.Stat_t
	for i, fd := range []uintptr{inFD, outFD} {
		var info unix.Stat_t
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil || unix.Fstat(int(fd), &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFIFO || info.Nlink != 0 ||
			flags&unix.O_ACCMODE != []int{unix.O_RDONLY, unix.O_WRONLY}[i] {
			return desktop.ErrResidentProtocol
		}
		if i == 0 {
			inputStat = info
		} else if info.Ino != 0 && info.Dev == inputStat.Dev && info.Ino == inputStat.Ino {
			return desktop.ErrResidentProtocol
		}
	}
	// Exec may inherit a copy of a parent pipe end, preventing EOF when the
	// parent dies. The private entry admits only its designated streams.
	return visitResidentFDs(func(fd int, info unix.Stat_t) error {
		if fd <= 2 || uintptr(fd) == inFD || uintptr(fd) == outFD {
			return nil
		}
		switch info.Mode & unix.S_IFMT {
		case unix.S_IFIFO, unix.S_IFREG, unix.S_IFSOCK, unix.S_IFDIR:
			return desktop.ErrResidentProtocol
		default:
			return nil
		}
	})
}

func takeResidentPipe(original *os.File, name string) (*os.File, error) {
	fd, err := unix.FcntlInt(original.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, desktop.ErrResidentIO
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, desktop.ErrResidentIO
	}
	pipe := os.NewFile(uintptr(fd), name)
	if err := errors.Join(pipe.SetDeadline(time.Time{}), original.Close()); err != nil {
		_ = pipe.Close()
		return nil, desktop.ErrResidentIO
	}
	return pipe, nil
}

type residentProcess struct {
	accountHome string
}

func (p *residentProcess) resolve(ctx context.Context) (desktop.ResidentBinding, error) {
	if err := ctx.Err(); err != nil {
		return desktop.ResidentBinding{}, err
	}
	home, err := userHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return desktop.ResidentBinding{}, residentRootRefusal("real_root_unresolved")
	}
	home, err = platform.ResolveStatePath(home)
	if err != nil {
		return desktop.ResidentBinding{}, residentRootRefusal("state_path_unresolved")
	}
	account, err := platform.AccountHome()
	if err != nil {
		return desktop.ResidentBinding{}, residentRootRefusal("real_root_unresolved")
	}
	account, err = platform.ResolveStatePath(account)
	if err != nil {
		return desktop.ResidentBinding{}, residentRootRefusal("real_root_unresolved")
	}
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	var executableStat unix.Stat_t
	if err != nil || unix.Lstat(executable, &executableStat) != nil || executableStat.Mode&unix.S_IFMT != unix.S_IFREG {
		return desktop.ResidentBinding{}, residentRootRefusal("executable_unresolved")
	}
	if !strings.HasSuffix(executable, ".app/Contents/Helpers/agentdeck") {
		return desktop.ResidentBinding{}, residentRootRefusal("receipt_other_executable")
	}
	identity := platform.CurrentInstallation()
	isolated := os.Getenv("AGENTDECK_TEST_HOME")
	root := filepath.Join(home, ".agentdeck")
	if isolated != "" {
		if identity.Installed || home == account || !residentIsolatedHome(home, isolated) {
			return desktop.ResidentBinding{}, residentRootRefusal("state_path_unresolved")
		}
		root = filepath.Join(home, ".agentdeck-dev")
		// The isolation entrance must never acquire a protected ownership lock.
		root, err = platform.ResolveStatePath(root)
		if err != nil {
			return desktop.ResidentBinding{}, residentRootRefusal("state_path_unresolved")
		}
	} else {
		if !identity.Installed {
			return desktop.ResidentBinding{}, residentRootRefusal(identity.Reason)
		}
		if home != account {
			return desktop.ResidentBinding{}, residentRootRefusal("receipt_other_executable")
		}
	}
	if p.accountHome != "" && (p.accountHome != account || platform.StateOwnershipHeld() != identity.Installed) {
		return desktop.ResidentBinding{}, desktop.ErrResidentIdentity
	}
	p.accountHome = account
	root, err = platform.GuardStateRoot(root)
	if err != nil {
		return desktop.ResidentBinding{}, err
	}
	if platform.CurrentInstallation() != identity || platform.StateOwnershipHeld() != identity.Installed {
		return desktop.ResidentBinding{}, desktop.ErrResidentIdentity
	}
	var rootStat unix.Stat_t
	if unix.Lstat(root, &rootStat) != nil || rootStat.Mode&unix.S_IFMT != unix.S_IFDIR || rootStat.Uid != uint32(os.Getuid()) {
		return desktop.ResidentBinding{}, desktop.ErrResidentIdentity
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("agentdeck-resident-root-v1\x00%s\x00%s\x00%d\x00%d", root, home, uint64(rootStat.Dev), uint64(rootStat.Ino))))
	return desktop.ResidentBinding{
		Service:      desktop.Service{StateRoot: root, Home: home, Now: desktopNow, Location: displayLocation()},
		RootIdentity: hex.EncodeToString(digest[:]),
		InstallationIdentity: fmt.Sprintf("%t\x00%s\x00%s\x00%s\x00%d\x00%d", identity.Installed,
			identity.Channel, identity.Reason, executable, uint64(executableStat.Dev), uint64(executableStat.Ino)),
	}, nil
}

func residentRootRefusal(reason string) error {
	return &platform.ErrStateOwnershipRefused{Resource: "state_root", Reason: reason}
}

func residentIsolatedHome(home, isolated string) bool {
	if !filepath.IsAbs(isolated) {
		return false
	}
	expected, err := platform.ResolveStatePath(isolated)
	if err != nil || expected != home {
		return false
	}
	for _, candidate := range []string{os.TempDir(), "/tmp"} {
		temporary, err := platform.ResolveStatePath(candidate)
		if err == nil && strings.HasPrefix(home, temporary+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (p *residentProcess) checkDescriptors() error {
	var allowed unix.Stat_t
	installed := platform.StateOwnershipHeld()
	if installed {
		lock := filepath.Join(p.accountHome, "Library", "Application Support", "AgentDeck", "ownership.lock")
		if err := unix.Lstat(lock, &allowed); err != nil || allowed.Mode&unix.S_IFMT != unix.S_IFREG {
			return desktop.ErrResidentCleanup
		}
	}
	// An ordinary file descriptor other than the shared ownership lock means
	// the read has not drained. This includes renamed or unlinked databases
	// and WAL/SHM files whose original path no longer names their inode.
	seenLock := false
	err := visitResidentFDs(func(_ int, stat unix.Stat_t) error {
		if stat.Mode&unix.S_IFMT != unix.S_IFREG {
			return nil
		}
		if !installed || seenLock || stat.Dev != allowed.Dev || stat.Ino != allowed.Ino {
			return desktop.ErrResidentCleanup
		}
		seenLock = true
		return nil
	})
	if err != nil || seenLock != installed {
		return desktop.ErrResidentCleanup
	}
	return nil
}

func visitResidentFDs(visit func(fd int, stat unix.Stat_t) error) error {
	directory := "/dev/fd"
	if runtime.GOOS == "linux" {
		directory = "/proc/self/fd"
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			if errors.Is(err, unix.EBADF) {
				continue // Includes ReadDir's own, now-closed descriptor.
			}
			return err
		}
		if err := visit(fd, stat); err != nil {
			return err
		}
	}
	return nil
}
