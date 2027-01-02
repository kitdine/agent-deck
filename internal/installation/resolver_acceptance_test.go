//go:build agentdeck_acceptance

package installation

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAcceptanceResolverIsolatesIdentityAndPlatform(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", home)
	platform.SetInstallationResolver(DefaultResolver())
	t.Cleanup(func() { platform.SetInstallationResolver(nil) })
	if got, err := platform.AccountHome(); err != nil || got != home {
		t.Fatalf("platform account=%s err=%v", got, err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	register(t, DefaultResolver(), self, "make")
	if got := platform.CurrentInstallation(); !got.Installed || got.Channel != "make" {
		t.Fatalf("identity=%+v", got)
	}
	if _, err := os.Stat(receiptPath(home)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", "")
	if got := platform.CurrentInstallation(); got.Installed || got.Reason != "real_root_unresolved" {
		t.Fatalf("missing acceptance home=%+v", got)
	}
}

// scripts/test-resident.sh takes the bundle away at one of these lookups and
// counts on what each of them comes between.
func TestAcceptancePauseComesBetweenTheStepsOfTheStateRoot(t *testing.T) {
	const refused = "state_ownership_refused "
	for _, test := range []struct{ lookup, want string }{
		{"", "installed"},
		{"1", "isolated"},
		{"2", refused + "executable_unresolved"},
		{"3", refused + "receipt_missing"},
		{"4", refused + "executable_unresolved"},
		{"5", refused + "receipt_missing"},
		{"6", "installed"},
	} {
		t.Run("lookup "+test.lookup, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			installed := filepath.Join(home, "installed", "agentdeck")
			copyTestBinary(t, installed)
			t.Setenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", home)
			register(t, DefaultResolver(), installed, "homebrew_cask")

			place := t.TempDir()
			child := exec.Command(installed, "-test.run=^TestAcceptanceStateRootChild$")
			child.Env = append(os.Environ(), "AGENTDECK_ACCEPTANCE_CHILD="+home)
			if test.lookup != "" {
				child.Env = append(child.Env, "AGENTDECK_ACCEPTANCE_ACCOUNT_PAUSE="+test.lookup+":"+place)
			}
			var output strings.Builder
			child.Stdout, child.Stderr = &output, &output
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- child.Wait() }()
			paused := false
			for deadline := time.Now().Add(time.Minute); !paused && len(ended) == 0; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					_ = child.Process.Kill()
					t.Fatalf("neither paused nor ended: %s", output.String())
				}
				_, err := os.Stat(filepath.Join(place, "reached"))
				paused = err == nil
			}
			if want := test.lookup != "" && test.lookup != "6"; paused != want {
				t.Fatalf("paused=%v, want %v", paused, want)
			}
			if paused {
				if err := os.Rename(filepath.Dir(installed), filepath.Join(home, "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(place, "release"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := <-ended; err != nil {
				t.Fatalf("%v: %s", err, output.String())
			}
			if got, _, _ := strings.Cut(output.String(), "\n"); got != "root: "+test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestAcceptanceStateRootChild(t *testing.T) {
	home := os.Getenv("AGENTDECK_ACCEPTANCE_CHILD")
	if home == "" {
		t.Skip("only a child of the test above")
	}
	// TestMain gave this process an account of its own.
	t.Setenv("HOME", home)
	t.Setenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", home)
	platform.SetInstallationResolver(DefaultResolver())
	root, err := StateRoot("")
	var refused *platform.ErrStateOwnershipRefused
	switch {
	case errors.As(err, &refused):
		fmt.Println("root: state_ownership_refused " + refused.Reason)
	case err != nil:
		fmt.Println("root:", err)
	case filepath.Base(root) == ".agentdeck":
		fmt.Println("root: installed")
	default:
		fmt.Println("root: isolated")
	}
}

func TestAcceptancePauseRefusesWhatItCannotRead(t *testing.T) {
	for _, setting := range []string{"1", "0:" + t.TempDir(), "x:" + t.TempDir(), "1:relative"} {
		if err := acceptancePause(setting, 1); err == nil {
			t.Errorf("%q was accepted", setting)
		}
	}
	// A child that inherits the setting finds the pause already over.
	place := t.TempDir()
	if err := os.WriteFile(filepath.Join(place, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := acceptancePause("1:"+place, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(place, "reached")); !os.IsNotExist(err) {
		t.Fatalf("a pause that was over was reached again: %v", err)
	}
}

func copyTestBinary(t *testing.T, target string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(file, source)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
}
