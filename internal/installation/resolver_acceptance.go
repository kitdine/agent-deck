//go:build agentdeck_acceptance

package installation

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func init() { processResolver.accountHome = acceptanceAccountHome }

//go:noinline
func acceptanceAccountHome() (string, error) {
	if err := acceptancePause(os.Getenv("AGENTDECK_ACCEPTANCE_ACCOUNT_PAUSE"), accountLookups.Add(1)); err != nil {
		return "", err
	}
	home := os.Getenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME")
	if home == "" {
		// Homebrew forwards only HOMEBREW_* variables to a cask's code.
		home = os.Getenv("HOMEBREW_AGENTDECK_ACCEPTANCE_ACCOUNT_HOME")
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("acceptance account home must be absolute")
	}
	return filepath.EvalSymlinks(home)
}

// accountLookups counts the account lookups of this process.
var accountLookups atomic.Int64

// acceptancePause holds the process at its n-th account lookup when setting is
// <n>:<directory>. Resolve looks the account up after it has found its own
// executable and before it looks for the recorded one, so a test can take the
// bundle away between the two, or between two resolutions. The pause creates
// <directory>/reached and ends when the test creates <directory>/release.
func acceptancePause(setting string, lookup int64) error {
	if setting == "" {
		return nil
	}
	number, directory, _ := strings.Cut(setting, ":")
	wanted, err := strconv.ParseInt(number, 10, 64)
	if err != nil || wanted < 1 || !filepath.IsAbs(directory) {
		return errors.New("invalid acceptance account pause")
	}
	if lookup != wanted {
		return nil
	}
	release := filepath.Join(directory, "release")
	// A child inherits the setting. It is not the process the test holds.
	if _, err := os.Stat(release); err == nil {
		return nil
	}
	if err := os.WriteFile(filepath.Join(directory, "reached"), nil, 0o600); err != nil {
		return err
	}
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(release); err == nil {
			return nil
		}
	}
	return errors.New("acceptance account pause was never released")
}
