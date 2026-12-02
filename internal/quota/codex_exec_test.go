package quota

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installStandaloneCodex(t *testing.T, script string) (entry, executable string) {
	t.Helper()
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codexHome)

	// Mirror the GUI PATH with empty directories so a host installation
	// cannot be discovered during the test.
	guiPath := t.TempDir()
	var dirs []string
	for _, dir := range []string{"opt/homebrew/bin", "usr/local/bin", "usr/bin", "bin"} {
		path := filepath.Join(guiPath, dir)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, path)
	}
	t.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))

	standalone := filepath.Join(codexHome, "packages", "standalone")
	release := filepath.Join("releases", "fixture-version")
	executable = filepath.Join(standalone, release, "bin", "codex")
	entry = filepath.Join(home, ".local", "bin", "codex")
	for _, path := range []string{executable, entry} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(standalone, "current")
	if err := os.Symlink(release, current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(current, "bin", "codex"), entry); err != nil {
		t.Fatal(err)
	}
	return entry, executable
}

func TestProbeCodexFindsStandaloneInstallUnderRestrictedPATH(t *testing.T) {
	const start = `#!/bin/sh
[ "$#" -eq 1 ] && [ "$1" = app-server ] || exit 8
printf '%s\n' "$0" > "$HOME/executed"
` + fakeInitialize
	const account = fakeAccountRequest + `echo '{"id":3,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","email":"fixture@example.test","planType":"prolite"}}}'
`
	const limits = fakeUsageRequest + fakeLimits + `if IFS= read -r unexpected; then exit 9; fi
`

	for _, tc := range []struct {
		name  string
		joint bool
	}{
		{name: "quota"},
		{name: "account_and_quota", joint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := start + limits
			if tc.joint {
				script = start + account + limits
			}
			_, executable := installStandaloneCodex(t, script)
			ctx, now := context.Background(), time.Now()
			if tc.joint {
				result := ProbeCodexCycle(ctx, now, true, true)
				if result.Identity == nil || result.Identity.State != IdentityIdentified ||
					result.Identity.Display.EmailMasked != "f***e@example.test" {
					t.Errorf("account/read returned %+v", result.Identity)
				}
				if result.Failure != nil || result.Usage == nil ||
					len(result.Usage.Windows) != 1 || result.Usage.Windows[0].UsedPercent != 33 {
					t.Errorf("quota returned %+v with failure %+v", result.Usage, result.Failure)
				}
			} else {
				result, err := ProbeCodex(ctx, now, DefaultCodexTimeout)
				if err != nil || len(result.Windows) != 1 || result.Windows[0].UsedPercent != 33 {
					t.Errorf("quota returned %d windows: %v", len(result.Windows), err)
				}
			}
			canonical, err := filepath.EvalSymlinks(executable)
			if err != nil {
				t.Fatal(err)
			}
			executed, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "executed"))
			if err != nil || string(executed) != canonical+"\n" {
				t.Fatalf("executed %q, want verified target %q: %v", executed, canonical, err)
			}
		})
	}
}

func TestNewCodexCommandKeepsLookupPrecedence(t *testing.T) {
	installStandaloneCodex(t, "#!/bin/sh\nexit 0\n")
	ctx := context.Background()

	t.Run("PATH wins", func(t *testing.T) {
		bin := t.TempDir()
		path := filepath.Join(bin, "codex")
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		cmd := newCodexCommand(ctx)
		if cmd.Path != path || cmd.Err != nil {
			t.Fatalf("command = %q, err = %v, want %q", cmd.Path, cmd.Err, path)
		}
	})

	t.Run("ErrDot survives", func(t *testing.T) {
		cwd := t.TempDir()
		if err := os.WriteFile(filepath.Join(cwd, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Chdir(cwd)
		t.Setenv("PATH", ".")
		t.Setenv("GODEBUG", "execerrdot=1")
		if err := newCodexCommand(ctx).Err; !errors.Is(err, exec.ErrDot) {
			t.Fatalf("command error = %v, want exec.ErrDot", err)
		}
	})

	t.Run("explicit missing command", func(t *testing.T) {
		saved := codexCommandArgs
		t.Cleanup(func() { codexCommandArgs = saved })
		path := filepath.Join(t.TempDir(), "missing", "codex")
		codexCommandArgs = []string{path, "app-server"}
		cmd := newCodexCommand(ctx)
		if cmd.Path != path || cmd.Err != nil {
			t.Fatalf("command = %q, err = %v, want %q", cmd.Path, cmd.Err, path)
		}
		_, err := ProbeCodex(ctx, time.Now(), DefaultCodexTimeout)
		var failure *CodexFailureError
		if !errors.As(err, &failure) || failure.Kind != CodexFailureSpawn {
			t.Fatalf("probe error = %v, want spawn failure", err)
		}
	})
}

func TestNewCodexCommandRejectsWritableStandaloneAncestor(t *testing.T) {
	_, executable := installStandaloneCodex(t, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Dir(executable), 0775); err != nil {
		t.Fatal(err)
	}
	if err := newCodexCommand(context.Background()).Err; !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("command error = %v, want exec.ErrNotFound", err)
	}
}

func TestProbeCodexStandaloneInstallStaysDeadlineBounded(t *testing.T) {
	const waitForInput = `while IFS= read -r line; do :; done
`
	installStandaloneCodex(t, "#!/bin/sh\n"+fakeInitialize+waitForInput)

	_, err := ProbeCodex(t.Context(), time.Now(), time.Second)
	var failure *CodexFailureError
	if !errors.As(err, &failure) || failure.Kind != CodexFailureDeadline || failure.Kind.Reason() != ReasonProbeFailed {
		t.Fatalf("probe error = %v, want deadline mapping to probe_failed", err)
	}
}
