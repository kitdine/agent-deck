package store

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const lockPublicationRootEnv = "AGENTDECK_TEST_LOCK_PUBLICATION_ROOT"
const lockPublicationNameEnv = "AGENTDECK_TEST_LOCK_PUBLICATION_NAME"

func acquirePublicationTestLock(ctx context.Context, root, name string, wait time.Duration) (*Lock, error) {
	if name == "state.lock" {
		return AcquireLock(ctx, root, wait)
	}
	return AcquireScanLock(ctx, root, wait)
}

// TestLockPublicationProcess coordinates one real acquirer with the parent
// test. TestMain binds both processes to isolated home and account roots.
func TestLockPublicationProcess(t *testing.T) {
	root := os.Getenv(lockPublicationRootEnv)
	if root == "" {
		return
	}
	name := os.Getenv(lockPublicationNameEnv)
	commands := bufio.NewReader(os.Stdin)
	writeLockToken = func(file *os.File, token string) (int, error) {
		writeLockToken = (*os.File).WriteString
		fmt.Fprintln(os.Stdout, "opened")
		command, err := commands.ReadString('\n')
		if err != nil {
			return 0, err
		}
		if command == "partial\n" {
			n, err := file.WriteString(token[:3])
			if err != nil {
				return n, err
			}
			fmt.Fprintln(os.Stdout, "partial")
			_, err = commands.ReadByte()
			return n, errors.Join(io.ErrShortWrite, err)
		}
		if command != "publish\n" {
			return 0, fmt.Errorf("unexpected write command %q", command)
		}
		return file.WriteString(token)
	}
	lock, err := acquirePublicationTestLock(t.Context(), root, name, 0)
	var busy *ErrLockContention
	switch {
	case errors.As(err, &busy):
		fmt.Fprintf(os.Stdout, "busy %s %s\n", busy.Resource, busy.Reason)
	case errors.Is(err, io.ErrShortWrite):
		fmt.Fprintln(os.Stdout, "short write")
	case err != nil:
		t.Fatal(err)
	default:
		fmt.Fprintln(os.Stdout, "held")
		if command, err := commands.ReadString('\n'); err != nil || command != "release\n" {
			t.Fatalf("release command = %q, %v", command, err)
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

type lockPublicationProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Scanner
}

func startLockPublicationProcess(t *testing.T, root, name string) *lockPublicationProcess {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockPublicationProcess$", "-test.timeout=10s")
	cmd.Env = append(os.Environ(), lockPublicationRootEnv+"="+root, lockPublicationNameEnv+"="+name, "TMPDIR="+t.TempDir())
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return &lockPublicationProcess{cmd: cmd, stdin: stdin, stdout: bufio.NewScanner(stdout)}
}

func (p *lockPublicationProcess) expect(t *testing.T, want string) {
	t.Helper()
	if !p.stdout.Scan() || p.stdout.Text() != want {
		t.Fatalf("child output = %q, scan error = %v, want %q", p.stdout.Text(), p.stdout.Err(), want)
	}
}

func (p *lockPublicationProcess) send(t *testing.T, command string) {
	t.Helper()
	if _, err := fmt.Fprintln(p.stdin, command); err != nil {
		t.Fatal(err)
	}
}

func TestLockPublicationInterruptedBeforeToken(t *testing.T) {
	for _, name := range []string{"state.lock", "scan.lock"} {
		for _, checkpoint := range []string{"empty", "partial"} {
			t.Run(name+"/"+checkpoint, func(t *testing.T) {
				root := t.TempDir()
				path := filepath.Join(root, name)
				writer := startLockPublicationProcess(t, root, name)
				writer.expect(t, "opened")
				if checkpoint == "partial" {
					writer.send(t, "partial")
					writer.expect(t, "partial")
				}
				if info, err := os.Lstat(path); err == nil {
					t.Errorf("final name visible before publication: %d bytes", info.Size())
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if err := writer.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				if err := writer.cmd.Wait(); err == nil {
					t.Fatal("interrupted writer exited successfully")
				}
				lock, err := acquirePublicationTestLock(t.Context(), root, name, 0)
				if err != nil {
					t.Fatalf("acquire after interrupted writer: %v", err)
				}
				if err := lock.Release(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestLockPublicationNeverReplacesCompetingOwner(t *testing.T) {
	for _, name := range []string{"state.lock", "scan.lock"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, name)
			first := startLockPublicationProcess(t, root, name)
			first.expect(t, "opened")
			second := startLockPublicationProcess(t, root, name)
			second.expect(t, "opened")

			first.send(t, "publish")
			first.expect(t, "held")
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			token, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			pid, ok := lockOwnerPID(string(token))
			if !ok || pid != first.cmd.Process.Pid || before.Mode().Perm() != 0o600 {
				t.Fatalf("published token valid=%v owner PID=%d mode=%04o", ok, pid, before.Mode().Perm())
			}

			second.send(t, "publish")
			reason := LockReasonOwnerUnknown
			if runtime.GOOS == "darwin" {
				reason = LockReasonLive
			}
			second.expect(t, "busy "+strings.TrimSuffix(name, ".lock")+" "+string(reason))
			if err := second.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			current, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, current) {
				t.Fatalf("contender changed the published inode: %v", err)
			}
			contents, err := os.ReadFile(path)
			if err != nil || string(contents) != string(token) {
				t.Fatalf("contender changed the published token: %v", err)
			}

			first.send(t, "release")
			if err := first.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("lock entries after release = %v, %v", entries, err)
			}
		})
	}
}

func TestLockPublicationWriteFailureDoesNotPublish(t *testing.T) {
	for _, name := range []string{"state.lock", "scan.lock"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, name)
			writer := startLockPublicationProcess(t, root, name)
			writer.expect(t, "opened")
			writer.send(t, "partial")
			writer.expect(t, "partial")
			writer.send(t, "fail")
			writer.expect(t, "short write")
			if err := writer.cmd.Wait(); err != nil {
				t.Fatalf("short-write writer exited with error: %v", err)
			}
			if info, err := os.Lstat(path); err == nil {
				t.Fatalf("final lock published after write failure: %d bytes", info.Size())
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("residual entries after write failure = %v, %v", entries, err)
			}
			lock, err := acquirePublicationTestLock(t.Context(), root, name, 0)
			if err != nil {
				t.Fatalf("acquire after write failure: %v", err)
			}
			if err := lock.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLockPublicationStatFailureUnlinksStagingFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.lock")
	statErr := errors.New("injected stat failure")
	statLockFile = func(file *os.File) (os.FileInfo, error) {
		statLockFile = (*os.File).Stat
		return nil, statErr
	}
	t.Cleanup(func() { statLockFile = (*os.File).Stat })

	if _, err := AcquireLock(t.Context(), root, 0); !errors.Is(err, statErr) {
		t.Fatalf("AcquireLock error = %v, want %v", err, statErr)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("final lock Lstat = %v, want not exist", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("residual entries after stat failure = %v, %v", entries, err)
	}
	lock, err := AcquireLock(t.Context(), root, 0)
	if err != nil {
		t.Fatalf("acquire after stat failure: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestLockPublicationRetryUsesDistinctStagingSuffix(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.lock")
	seen := make(map[string]bool)
	var stagingNames []string

	writeLockToken = func(file *os.File, token string) (int, error) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return 0, err
		}
		var current string
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".agentdeck-lock-") && strings.HasSuffix(name, ".pending") && !seen[name] {
				current = name
				seen[name] = true
				break
			}
		}
		if current == "" {
			return 0, errors.New("missing distinct pending staging file")
		}
		stagingNames = append(stagingNames, current)
		if len(stagingNames) == 1 {
			if err := os.WriteFile(path, []byte("v1:999999:00112233445566778899aabbccddeeff"), 0o600); err != nil {
				return 0, err
			}
		}
		return file.WriteString(token)
	}
	t.Cleanup(func() { writeLockToken = (*os.File).WriteString })

	lock, err := acquireNamedLockWithChecks(
		t.Context(),
		root,
		"state.lock",
		time.Second,
		func(int) (bool, bool) { return false, true },
		func(*os.File) (bool, error) {
			if len(stagingNames) == 1 {
				// Simulate an earlier staging cleanup failure before retrying.
				if err := os.WriteFile(filepath.Join(root, stagingNames[0]), nil, 0o600); err != nil {
					return false, err
				}
			}
			return true, nil
		},
	)
	writeLockToken = (*os.File).WriteString
	if err != nil {
		t.Fatalf("acquireNamedLockWithChecks failed: %v", err)
	}
	t.Cleanup(func() {
		if lock != nil {
			_ = lock.Release()
		}
	})

	if len(stagingNames) != 2 || stagingNames[0] == stagingNames[1] {
		t.Fatalf("staging names across retry = %v, want 2 distinct names", stagingNames)
	}
	tokenBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, ok := lockOwnerPID(string(tokenBytes))
	if !ok || pid != os.Getpid() || string(tokenBytes) != lock.token {
		t.Fatalf("published token = %q (valid=%v pid=%d), want %q", string(tokenBytes), ok, pid, lock.token)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	lock = nil

	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != stagingNames[0] {
		t.Fatalf("entries after release = %v, %v; want only simulated leftover %s", entries, err, stagingNames[0])
	}
}

func BenchmarkAcquireLock(b *testing.B) {
	root := b.TempDir()
	ctx := context.Background()
	var totalAcquire time.Duration
	for b.Loop() {
		start := time.Now()
		lock, err := AcquireLock(ctx, root, 0)
		totalAcquire += time.Since(start)
		if err != nil {
			b.Fatal(err)
		}
		if err := lock.Release(); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(totalAcquire.Nanoseconds())/float64(b.N), "acquire-ns/op")
}
