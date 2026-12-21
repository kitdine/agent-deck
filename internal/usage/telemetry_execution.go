package usage

import (
	"context"
	"database/sql"
	"errors"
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

func reconcilePreparedRollout(ctx context.Context, tx *sql.Tx, p *preparedSource, event Event, digest, family string, startedAt int64, rebindPending bool,
	affected map[string][2]string) (bool, error) {
	if event.Client != "codex" || !p.thread.Valid || event.SourcePath != p.entry.Path {
		return true, nil
	}
	var start time.Time
	if p.localExecutionSource && startedAt > 0 {
		at, err := time.Parse(time.RFC3339Nano, event.EventAt)
		bound := time.Unix(startedAt, 0).UTC()
		if err == nil && !at.Before(bound) {
			start = bound
		}
	}
	if p.telemetrySettlement == nil {
		batch, err := store.BeginRolloutSettlement(ctx, tx, p.thread.String)
		if err != nil {
			return false, err
		}
		p.telemetrySettlement = &batch
	}
	tokens := event.Tokens
	admit, previousSession, err := p.telemetrySettlement.Admit(ctx, tx, store.RolloutExecution{
		Thread: p.thread.String, ResponseDigest: digest, Source: event.SourcePath,
		EventKey: event.Key, Offset: event.SourceOffset, Family: family, LocalStart: start, ReadGeneration: p.anchorHash,
		RebindPending: rebindPending,
		UsageEvidenceVector: store.UsageEvidenceVector{
			Session: event.SessionID, Model: event.Model, EventAt: event.EventAt,
			Input: tokens["input_tokens"], CachedInput: tokens["cached_input_tokens"], Output: tokens["output_tokens"],
			Read: tokens["cache_read_tokens"], Creation: tokens["cache_creation_tokens"], Write5m: tokens["cache_write_5m_tokens"],
			Write1h: tokens["cache_write_1h_tokens"], Write: tokens["cache_write_tokens"],
		},
	})
	if previousSession != "" {
		affected["codex\x00"+previousSession] = [2]string{"codex", previousSession}
	}
	return admit, err
}

// prepareCodexReset snapshots existing keys before the old reset delete.
// While OTel still holds a contribution for this rollout, the replacement
// admission rules cannot invalidate its already counted legacy usage.
func prepareCodexReset(ctx context.Context, tx *sql.Tx, p *preparedSource) (map[string]bool, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT event_key FROM usage_events
	  WHERE client='codex' AND source_path=? AND event_key NOT GLOB 'codex:response:*'`, p.entry.Path)
	if err != nil {
		return nil, false, err
	}
	booked := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return nil, false, err
		}
		booked[key] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, false, err
	}
	// Bind the writer's reconciliation to the same snapshot as the reset.
	batch, err := store.BeginRolloutSettlement(ctx, tx, p.thread.String)
	if err != nil {
		return nil, false, err
	}
	p.telemetrySettlement = &batch
	preserve := p.pendingReplay.Pending() || batch.HasCountedObservations()
	if !preserve && p.checkpoint.thread.Valid && p.checkpoint.thread.String != p.thread.String {
		prior, err := store.BeginRolloutSettlement(ctx, tx, p.checkpoint.thread.String)
		if err != nil {
			return nil, false, err
		}
		preserve = prior.HasCountedObservations()
	}
	return booked, preserve, nil
}

func uniqueRolloutCandidateKeys(events []Event) map[string]bool {
	keys := make(map[string]bool, len(events))
	for _, event := range events {
		_, duplicate := keys[event.Key]
		keys[event.Key] = !duplicate
	}
	return keys
}
