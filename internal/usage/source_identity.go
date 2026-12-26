package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

// Bounds of the historical source identity preparation: sources per
// transaction and bytes read from the head of one source.
const (
	sourceIdentityBatch     = 64
	sourceIdentityHeadBytes = 1 << 20
)

// PrepareSourceIdentities assesses the thread identity of every source stored
// before identities were recorded, so that settlement can tell a child
// thread's JSONL from an OTel-only conversation. It captures the unassessed
// sources once and walks that finite set in path order, one transaction per
// batch. The resulting identities locate executions during settlement. A source that cannot be read stays unassessed and the walk moves
// past it, so it never holds back the sources after it and is tried again on
// the next call. Committed batches survive cancellation and restart.
//
// Whether settlement may promote afterwards is the store's decision
// (TelemetrySourceIdentityReady), which the settle transaction applies itself.
func (s *Service) PrepareSourceIdentities(ctx context.Context) (changed bool, err error) {
	through, err := s.Store.LastUnassessedSourcePath(ctx)
	if err != nil {
		return changed, err
	}
	after := ""
	for through != "" {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		batch, err := s.Store.UnassessedSources(ctx, after, through, sourceIdentityBatch)
		if err != nil {
			return changed, err
		}
		if len(batch) == 0 {
			break
		}
		assessed := make([]store.SourceThreadIdentity, 0, len(batch))
		for _, source := range batch {
			after = source.Path
			if thread, ok := s.assessSourceIdentity(source); ok {
				assessed = append(assessed, store.SourceThreadIdentity{Path: source.Path, Identity: source.Identity, ThreadID: thread})
			}
		}
		if len(assessed) == 0 {
			continue
		}
		n, err := s.Store.SaveSourceThreadIdentities(ctx, assessed, s.now())
		changed = changed || n > 0
		if err != nil {
			return changed, err
		}
	}
	ready, err := s.Store.TelemetrySourceIdentityReady(ctx)
	if err == nil && !ready {
		err = store.ErrTelemetrySourceIdentityPending
	}
	return changed, err
}

// sourceClient names the client of a stored source from what is known about
// it: Codex facts already imported from it, or the discovery root it lies
// under. Any other source is unknown and is assessed by its content.
func (s *Service) sourceClient(source store.UnassessedSource) string {
	if source.CodexFacts {
		return "codex"
	}
	return ingest.SourceClient(s.Home, source.Path)
}

// assessSourceIdentity returns the thread identity to store for a source, or
// false to leave it unassessed. A Claude source carries none. A Codex source's
// identity is the payload.id of its first session_meta, taken only from
// complete records of the still-unchanged file. A read failure, a changed
// source or a head without a decisive record leaves the source unassessed; it
// is never recorded as carrying no identity. A filename cannot supply the
// execution thread of an unreadable source.
func (s *Service) assessSourceIdentity(source store.UnassessedSource) (string, bool) {
	if client := s.sourceClient(source); client == "claude" || client == ingest.Antigravity || ingest.IsAntigravitySourceIdentity(source.Identity) {
		return "", true
	}
	physical := ingest.RolloutPhysicalPath(source.Path, source.Identity)
	info, err := s.stat(physical)
	if err != nil || info.IsDir() {
		if !ingest.SourceGone("codex", source.Path, nil, s.stat) {
			return "", false
		}
		return "", true
	}
	observed := ingest.ObserveSource("codex", physical, 0, info)
	if observed.Identity != source.Identity {
		return "", false
	}
	if observed.Compressed() {
		handle, closeHandle, err := ingest.OpenRolloutContent("codex", source.Path)
		if err != nil {
			return "", false
		}
		defer closeHandle()
		head, err := io.ReadAll(readset.Reader(io.LimitReader(handle, sourceIdentityHeadBytes+1), "usage", source.Path, "discovery", "identity_head"))
		if err != nil || ingest.Validate(observed) != nil {
			return "", false
		}
		return firstSessionThread(head[:min(len(head), sourceIdentityHeadBytes)], len(head) <= sourceIdentityHeadBytes)
	}
	file, err := s.open(source.Path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	head, err := io.ReadAll(readset.Reader(io.NewSectionReader(file, 0, min(info.Size(), int64(sourceIdentityHeadBytes))), "usage", source.Path, "discovery", "identity_head"))
	if err != nil {
		return "", false
	}
	thread, decided := firstSessionThread(head, info.Size() <= sourceIdentityHeadBytes)
	if !decided {
		return "", false
	}
	identity, changedAt, stable := ingest.FileGeneration(info)
	entry := InventoryEntry{Path: source.Path, Identity: identity, Size: info.Size(), ModifiedAt: info.ModTime().UnixNano(), ChangedAt: changedAt, Stable: stable}
	if s.validateSnapshot(source.Path, file, entry, 0, head, 0, nil) != nil {
		return "", false
	}
	return thread, true
}

// firstSessionThread reads complete JSONL records of a source head. It
// returns the first session_meta's payload.id, empty when that ID is not a
// thread ID. Without a session_meta it decides "no identity" only when whole
// is set and the head held at least one complete record.
func firstSessionThread(head []byte, whole bool) (thread string, decided bool) {
	records := 0
	for len(head) > 0 {
		end := bytes.IndexByte(head, '\n')
		if end < 0 {
			break
		}
		line := head[:end]
		head = head[end+1:]
		var record struct {
			Type    string `json:"type"`
			Payload struct {
				ID string `json:"id"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		records++
		if record.Type == "session_meta" {
			// The legacy accounting session_id cannot establish telemetry
			// ownership. It can refer to a different thread.
			id, _ := store.NormalizeThreadID(record.Payload.ID)
			return id, true
		}
	}
	return "", whole && records > 0 && len(bytes.TrimSpace(head)) == 0
}
