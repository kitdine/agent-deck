//go:build pricingacceptance

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/platform"
)

const (
	acceptanceHomePrefix = "/private/tmp/agentdeck-menubar-acceptance."
	acceptanceDirectory  = ".agentdeck-acceptance"
	acceptanceClockPath  = acceptanceDirectory + "/clock.json"
)

type acceptanceClock struct {
	SchemaVersion int       `json:"schema_version"`
	Now           time.Time `json:"now"`
	TimeZone      *string   `json:"time_zone,omitempty"`
}

func init() {
	registerAcceptanceCommands = addPricingAcceptanceCommands
	root, err := openAcceptanceHome()
	processInstallationResolver = func() (platform.InstallationResolver, error) {
		return nil, err
	}
	if err != nil {
		return
	}
	home := root.Name()
	clock, location, err := readAcceptanceClock(root)
	if err == nil {
		_, err = loadPricingAcceptanceIdentities(root)
	}
	_ = root.Close()
	if err == nil && clock != nil {
		// An explicit executable lets the scan client carry CacheNow to a
		// detached worker, including a worker started under an earlier clock.
		var executable string
		executable, err = os.Executable()
		if err == nil {
			commandNow = func() time.Time { return clock.Now }
			time.Local = location
			scanRuntimeExecutable = func() string { return executable }
		}
	}
	processInstallationResolver = func() (platform.InstallationResolver, error) {
		return acceptanceInstallation(home), err
	}
}

// The regular resolver reads the real account's installation receipt even
// when HOME names a temporary directory. Acceptance has no installed owner.
type acceptanceInstallation string

func (h acceptanceInstallation) AccountHome() (string, error) { return string(h), nil }

func (acceptanceInstallation) Resolve() platform.InstallationIdentity {
	return platform.InstallationIdentity{Reason: "receipt_missing"}
}

func openAcceptanceHome() (*os.Root, error) {
	home := os.Getenv("HOME")
	suffix, prefixed := strings.CutPrefix(home, acceptanceHomePrefix)
	if !prefixed || suffix == "" || strings.HasPrefix(suffix, "/") || filepath.Clean(home) != home {
		return nil, errors.New("acceptance requires a physical /private/tmp/agentdeck-menubar-acceptance.* HOME")
	}
	physical, err := filepath.EvalSymlinks(home)
	if err != nil || physical != home {
		return nil, errors.New("acceptance HOME must exist without symlinks")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !privateAcceptanceHome(info, uint32(os.Geteuid())) {
		_ = root.Close()
		return nil, errors.New("acceptance HOME must be owned by the current user with mode 0700")
	}
	return root, nil
}

func privateAcceptanceHome(info fs.FileInfo, uid uint32) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uid && info.Mode() == fs.ModeDir|0o700
}

func readAcceptanceFile(root *os.Root, path string, limit int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) {
		return nil, fmt.Errorf("acceptance file %s must be a regular, unlinked file owned by the current user", path)
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("acceptance file %s changed while opening", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("acceptance file %s exceeds %d bytes", path, limit)
	}
	return data, err
}

func readAcceptanceClock(root *os.Root) (*acceptanceClock, *time.Location, error) {
	info, err := root.Lstat(acceptanceDirectory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, nil, errors.New("acceptance clock: expected a physical .agentdeck-acceptance directory")
	}
	data, err := readAcceptanceFile(root, acceptanceClockPath, 4096)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("acceptance clock: %w", err)
	}
	var clock acceptanceClock
	if err := json.Unmarshal(data, &clock); err != nil {
		return nil, nil, fmt.Errorf("acceptance clock: %w", err)
	}
	if clock.SchemaVersion != 1 || clock.Now.IsZero() {
		return nil, nil, errors.New("acceptance clock: expected schema_version 1 and an RFC3339 now")
	}
	location := time.Local
	if clock.TimeZone != nil {
		zone := *clock.TimeZone
		if zone == "" || zone == "Local" {
			return nil, nil, errors.New("acceptance clock: time_zone must name a time zone")
		}
		location, err = time.LoadLocation(zone)
		if err != nil {
			return nil, nil, fmt.Errorf("acceptance clock: %w", err)
		}
	}
	return &clock, location, nil
}

func writeAcceptanceClock(root *os.Root, clock acceptanceClock) error {
	if err := root.MkdirAll(acceptanceDirectory, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(clock)
	if err != nil {
		return err
	}
	// Rename inside the same private directory so readers never see a partial clock.
	temporary := acceptanceDirectory + "/.clock-" + rand.Text()
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, writeErr := file.Write(append(data, '\n'))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return root.Rename(temporary, acceptanceClockPath)
}

func newAcceptanceSetClockCommand(opts *commandOptions) *cobra.Command {
	var at string
	command := &cobra.Command{
		Use:   "set-clock",
		Short: "Set the isolated acceptance clock",
		Args:  exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			instant, err := time.Parse(time.RFC3339Nano, at)
			if err != nil || instant.IsZero() {
				return &inputError{err: errors.New("--at must be an RFC3339 instant")}
			}
			root, err := openAcceptanceHome()
			if err != nil {
				return err
			}
			defer root.Close()
			clock, _, err := readAcceptanceClock(root)
			if err != nil {
				return err
			}
			if clock == nil {
				clock = &acceptanceClock{SchemaVersion: 1}
			}
			clock.Now = instant
			if err := writeAcceptanceClock(root, *clock); err != nil {
				return err
			}
			return writeAcceptanceResult(opts, command, clock, "CLOCK "+instant.Format(time.RFC3339Nano))
		},
	}
	command.Flags().StringVar(&at, "at", "", "RFC3339 instant")
	_ = command.MarkFlagRequired("at")
	return command
}

func writeAcceptanceResult(opts *commandOptions, command *cobra.Command, data any, summary string) error {
	if opts.format == "json" {
		return writeResult(opts.stdout, opts.format, commandOutputName(command), data, opts.quiet)
	}
	if opts.quiet {
		return nil
	}
	_, err := fmt.Fprintln(opts.stdout, summary)
	return err
}
