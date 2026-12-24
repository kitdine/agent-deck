package adaptertest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/platform"
)

type testAccount struct{ home string }

func (a testAccount) AccountHome() (string, error) { return a.home, nil }
func (a testAccount) Resolve() platform.InstallationIdentity {
	return platform.InstallationIdentity{Reason: "receipt_missing"}
}

// RunIsolated is for TestMain in packages with no account isolation of their
// own. The platform guard obtains the account home independently of HOME.
func RunIsolated(m *testing.M) int {
	root, err := os.MkdirTemp("", "agentdeck-adapter-tests-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	home, account := filepath.Join(root, "home"), filepath.Join(root, "account")
	for _, path := range []string{home, account} {
		if err := os.Mkdir(path, 0700); err != nil {
			panic(err)
		}
	}
	if err := os.Setenv("HOME", home); err != nil {
		panic(err)
	}
	platform.SetInstallationResolver(testAccount{account})
	return m.Run()
}
