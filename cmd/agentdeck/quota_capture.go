package main

import (
	"context"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

func newQuotaCaptureCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use: "capture",
		Short: "Read one status-line payload from stdin, persist any rate-limit fields it carries, " +
			"then invoke the command AgentDeck's registration replaced (if any) with the same stdin " +
			"and pass its stdout through unchanged.",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runQuotaCapture(command.Context(), opts)
		},
	}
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
// Ordering is deliberate and load-bearing (CLA-R1-F3): the prior command is
// chained before capture performs any I/O. Only the entry clocks are sampled
// before stdin; boot resolution and database access follow the chain.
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
	entry := quota.BeginStatusLineCapture()
	payload, readErr := io.ReadAll(opts.stdin)

	var priorCommand string
	home, homeErr := userHomeDir()
	if homeErr == nil {
		stateDir, stateErr := opts.stateRoot()
		if stateErr != nil {
			stateDir = ""
		}
		manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
		priorCommand, _ = manager.PriorStatusLineCommand()
	}

	quota.ChainStatusLine(ctx, priorCommand, payload, opts.stdout)

	if readErr != nil || len(payload) > quota.MaxStatusLinePayloadBytes {
		return nil
	}

	stamp := entry.BootStamp()
	captureCtx, cancel := context.WithTimeout(ctx, quotaCaptureStoreTimeout)
	defer cancel()
	database, root, err := opts.openStore(captureCtx)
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
	if err != nil || !settings.ProbeEnabled || !settings.StatusLineConsent {
		return nil
	}
	// captureCtx, not the uncapped parent ctx: another connection can hold the
	// write lock without holding the state lock, so opening the store can
	// return quickly while the guarded capture transaction contends for the
	// same busy database (CLA-R1-F3's bound covers persistence, not just open).
	quota.RecordStatusLinePayload(captureCtx, quota.NewStore(database.DB), payload, entry.ObservedAt, stamp,
		func() quota.StatusLineAccountEvidence {
			if homeErr != nil || captureCtx.Err() != nil {
				return quota.StatusLineAccountEvidence{}
			}
			return readAccount(home, root)
		})
	return nil
}
