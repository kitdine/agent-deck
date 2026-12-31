package usage

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// Local chronology can establish independence only for a currently discovered
// rollout in the active tree, with a validated capture and no prefix reset.
func (s *Service) localCodexExecutionSource(p *preparedSource) bool {
	if p.sourceMutated || p.entry.Client != "codex" || !p.entry.Stable || ingest.CompressedIdentity(p.entry.Identity) {
		return false
	}
	id, ok := store.CodexRolloutThreadID(p.entry.Path)
	if !ok || !p.thread.Valid || id != p.thread.String {
		return false
	}
	home, err := filepath.EvalSymlinks(s.Home)
	if err != nil {
		return false
	}
	path, err := filepath.EvalSymlinks(p.entry.source().PhysicalPath())
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(filepath.Join(home, ".codex", "sessions"), path)
	return err == nil && relative != "." && relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// rolloutExecution describes an event of this source to the settlement.
// startedAt is when its execution is known to have started locally, or zero.
func (p *preparedSource) rolloutExecution(event Event, digest, family string, startedAt int64) store.RolloutExecution {
	var start time.Time
	if p.localExecutionSource && startedAt > 0 {
		at, err := time.Parse(time.RFC3339Nano, event.EventAt)
		bound := time.Unix(startedAt, 0).UTC()
		if err == nil && !at.Before(bound) {
			start = bound
		}
	}
	return store.RolloutExecution{
		Thread: p.thread.String, ResponseDigest: digest, Source: event.SourcePath,
		EventKey: event.Key, Offset: event.SourceOffset, Family: family, LocalStart: start, ReadGeneration: p.anchorHash,
		UsageEvidenceVector: replayUsageVector(event),
	}
}

func (p *preparedSource) settlement(ctx context.Context, tx *sql.Tx) (*store.RolloutSettlement, error) {
	if p.telemetrySettlement == nil {
		batch, err := store.BeginRolloutSettlement(ctx, tx, p.thread.String)
		if err != nil {
			return nil, err
		}
		p.telemetrySettlement = &batch
	}
	return p.telemetrySettlement, nil
}

func (p *preparedSource) takeOverTelemetry(ctx context.Context, tx *sql.Tx, observation string, fact store.RolloutExecution, affected map[string][2]string) error {
	settlement, err := p.settlement(ctx, tx)
	if err != nil {
		return err
	}
	session, err := settlement.TakeOver(observation, fact)
	if err != nil {
		return err
	}
	affected["codex\x00"+session] = [2]string{"codex", session}
	return nil
}

func reconcilePreparedRollout(ctx context.Context, tx *sql.Tx, p *preparedSource, event Event, fact store.RolloutExecution,
	affected map[string][2]string) (bool, error) {
	if event.Client != "codex" || !p.thread.Valid || event.SourcePath != p.entry.Path {
		return true, nil
	}
	settlement, err := p.settlement(ctx, tx)
	if err != nil {
		return false, err
	}
	admit, previousSession, err := settlement.Admit(ctx, tx, fact)
	if previousSession != "" {
		affected["codex\x00"+previousSession] = [2]string{"codex", previousSession}
	}
	return admit, err
}

func uniqueRolloutCandidateKeys(events []Event) map[string]bool {
	keys := make(map[string]bool, len(events))
	for _, event := range events {
		_, duplicate := keys[event.Key]
		keys[event.Key] = !duplicate
	}
	return keys
}
