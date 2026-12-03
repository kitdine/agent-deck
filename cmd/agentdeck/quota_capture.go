package main

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

func newQuotaCaptureCommand(opts *commandOptions) *cobra.Command {
	var client string
	command := &cobra.Command{
		Use: "capture",
		Short: "Read one status-line payload from stdin, persist any rate-limit fields it carries, " +
			"then invoke the command AgentDeck's registration replaced (if any) with the same stdin " +
			"and pass its stdout through unchanged.",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			target, err := parseStatusLineClient(client)
			if err != nil {
				return err
			}
			return runQuotaCaptureForClient(command.Context(), opts, target, quota.ReadStatusLineAccountEvidence)
		},
	}
	command.Flags().StringVar(&client, "client", "claude", "Status-line client: claude or antigravity")
	return command
}

// quotaCaptureStoreTimeout bounds how long runQuotaCapture will wait for the
// core database's lock (CLA-R1-F3). Capture is best-effort by design (C3);
// losing one cycle's persistence is an acceptable cost, delaying the user's
// status line while another process holds the lock — or while a first-run
// migration executes — is not.
const quotaCaptureStoreTimeout = 200 * time.Millisecond

// runQuotaCapture is fail-open throughout, matching runUsageHookEvent's
// posture: a status-line command runs on every refresh of a live session, so
// nothing here may block or corrupt that refresh.
//
// Ordering is deliberate and load-bearing (CLA-R1-F3): Claude samples only
// the entry clocks before stdin. Antigravity also checks the guarded native
// route at entry. Boot resolution and database access follow the chain.
// The full original stdin is read once, unbounded, and that exact
// slice always reaches the prior command via ChainStatusLine regardless of
// size (CLA-R1-F5) — the chain must never see a truncated or substituted
// payload. Capture's own parsing is a separate, smaller concern: once stdin
// exceeds quota.MaxStatusLinePayloadBytes, this skips calling
// RecordStatusLinePayload — and therefore skips opening the store at all —
// for this cycle, rather than parsing an oversized blob (CLA-R2-F1). Losing
// one cycle's capture is the acceptable cost C3 already assumes; the chain
// having already fully run by that point is unaffected either way.
func runQuotaCapture(ctx context.Context, opts *commandOptions) error {
	return runQuotaCaptureWithReader(ctx, opts, quota.ReadStatusLineAccountEvidence)
}

func runQuotaCaptureWithReader(ctx context.Context, opts *commandOptions, readAccount func(string, string) quota.StatusLineAccountEvidence) error {
	return runQuotaCaptureForClient(ctx, opts, quota.ClientClaude, readAccount)
}

func runQuotaCaptureForClient(ctx context.Context, opts *commandOptions, client quota.Client, readAccount func(string, string) quota.StatusLineAccountEvidence) error {
	if os.Getenv(quota.StatusLineChainEnvironment) == "1" {
		return nil
	}
	var entry quota.CaptureEntry
	var antigravityEntry quota.AntigravityCaptureEntry
	var home string
	var homeErr error
	if client == quota.ClientAntigravity {
		home, homeErr = userHomeDir()
		if homeErr == nil {
			antigravityEntry = quota.BeginAntigravityStatusLineCapture(home)
		}
	} else {
		entry = quota.BeginStatusLineCapture()
	}
	payload, readErr := io.ReadAll(opts.stdin)

	var priorCommand string
	if client != quota.ClientAntigravity {
		home, homeErr = userHomeDir()
	}
	stateRoot, stateErr := opts.stateRoot()
	var manager *usagehook.Manager
	if homeErr == nil && stateErr == nil {
		executable, _ := quotaExecutable()
		manager = usagehook.New(usagehook.Environment{Home: home, StateDir: stateRoot, Executable: executable})
		if client == quota.ClientAntigravity {
			priorCommand, _ = manager.PriorAntigravityStatusLineCommand()
		} else {
			priorCommand, _ = manager.PriorStatusLineCommand()
		}
	}

	quota.ChainStatusLine(ctx, priorCommand, payload, opts.stdout)

	if readErr != nil || len(payload) > quota.MaxStatusLinePayloadBytes || stateErr != nil {
		return nil
	}

	captureCtx, cancel := context.WithTimeout(ctx, quotaCaptureStoreTimeout)
	defer cancel()
	if client == quota.ClientAntigravity {
		if manager != nil {
			_, _ = quota.CaptureAntigravityStatusLine(captureCtx, stateRoot, antigravityEntry, payload,
				manager.AntigravityCaptureManaged, usage.QuotaSampleUsagePending)
		}
		return nil
	}
	database, err := store.OpenExistingCurrent(captureCtx, stateRoot)
	if err != nil {
		return nil
	}
	defer database.Close()
	// Codex PR #5 eleventh review, P1: AgentDeck's command can remain
	// registered in ~/.claude/settings.json after its state directory is
	// deleted, reset, or replaced, or after the user has turned reading or
	// status-line consent back off without the route itself being restored
	// yet. Persisting on every invocation regardless bypasses the feature's
	// default-off and explicit-consent boundary. Load the current switches
	// after the chain has already run (CLA-R1-F3 ordering, unaffected either
	// way) and persist only when both authorize capture.
	settings, err := quota.LoadSettings(captureCtx, database)
	if err != nil || !settings.ProbeEnabled || !settings.ClientEnabled(quota.ClientClaude) || !settings.StatusLineConsent {
		return nil
	}
	// captureCtx, not the uncapped parent ctx: another connection can hold the
	// write lock without holding the state lock, so opening the store can
	// return quickly while the guarded capture transaction contends for the
	// same busy database (CLA-R1-F3's bound covers persistence, not just open).
	quota.RecordStatusLinePayload(captureCtx, quota.NewStore(database.DB), payload, entry.ObservedAt, entry.BootStamp(),
		func() quota.StatusLineAccountEvidence {
			if homeErr != nil || captureCtx.Err() != nil {
				return quota.StatusLineAccountEvidence{}
			}
			return readAccount(home, stateRoot)
		})
	return nil
}
