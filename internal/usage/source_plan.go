package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// SourcePlan belongs to one discovery and one failure cache. Inventory is the
// complete observation used for acceptance, progress and final reconciliation.
// Batch selects by stored key, never by a second discovery or a subset diff.
type SourcePlan struct {
	Inventory Inventory
	sources   map[string]sourceDecision
	service   *Service
}

type sourceDecision struct {
	index                    int
	change                   sourceChange
	body, standalone, replay bool
	appendCursor             int64
	content                  ingest.ContentProof
	row                      ingest.SourceRow
	listed                   bool
	anchor                   string
}

func (s *Service) Inventory(ctx context.Context) (Inventory, error) {
	var inv Inventory
	err := s.classifySources(ctx, &inv, nil, s.CoverageBatch)
	if err != nil {
		return Inventory{}, err
	}
	return inv, nil
}

// PlanSources requires the complete discovery, even when CoverageBatch is
// enabled. Set Service.Failures to the same round-wide cache here and on
// every batch service so a subset never persists failures for the whole round.
func (s *Service) PlanSources(ctx context.Context) (*SourcePlan, error) {
	return s.planSources(ctx, nil, false)
}

func (s *Service) planSources(ctx context.Context, removed []string, subset bool) (*SourcePlan, error) {
	p := &SourcePlan{sources: make(map[string]sourceDecision)}
	if err := s.classifySources(ctx, &p.Inventory, p.sources, subset); err != nil {
		return nil, err
	}
	inv := p.Inventory
	_, recovery, err := s.orphanRecoveryCandidates(ctx, inv.Entries, slices.Concat(removed, inv.Removed), inv.PendingMissing)
	if err != nil {
		return nil, err
	}
	p.service = s
	failures, err := s.failureCache(ctx)
	if err != nil {
		return nil, err
	}
	for path, d := range p.sources {
		if recovery[path] || failures.NeedsReplay(path) {
			d.body, d.replay = true, true
			p.sources[path] = d
			p.Inventory.Entries[d.index].forceReplay = true
		}
	}
	return p, nil
}

// PromoteReplay binds a discovered member to its committed usage replay.
// Call after the closure marks commit and before slicing or sealing batches.
// Repeating the same generation is idempotent. A new call can capture newer
// evidence before sealing, but never changes an already returned batch.
func (p *SourcePlan) PromoteReplay(ctx context.Context, path string) (ingest.UsageReplayCapture, error) {
	d, ok := p.sources[path]
	if !ok {
		return ingest.UsageReplayCapture{}, fmt.Errorf("unknown usage plan member %q", path)
	}
	entry := &p.Inventory.Entries[d.index]
	capture, err := ingest.CaptureUsageReplay(ctx, p.service.Store.DB, entry.sourceKey(), entry.replaySession)
	if err != nil {
		return ingest.UsageReplayCapture{}, err
	}
	if !capture.Pending() {
		return ingest.UsageReplayCapture{}, fmt.Errorf("no committed usage replay for %q", path)
	}
	d.body, d.replay = true, true
	p.sources[path] = d
	entry.forceReplay = true
	entry.plannedReplay = &capture
	return capture, nil
}

// NeedsBody includes standalone work (native and compressed sources) and
// failed observations. An absent path has no usage consumer.
func (p *SourcePlan) NeedsBody(path string) bool { return p.sources[path].body }

// Batch returns only selected entries and their differences. Across Batch
// and PlanForCoordinator pass first=true exactly once per round, including a
// removal-only round. Scan with CoverageBatch and the same round-wide Failures
// cache, then finalize the full inventory once.
func (p *SourcePlan) Batch(paths []string, first bool) (Inventory, error) {
	full := p.Inventory
	batch := Inventory{Fingerprint: full.Fingerprint, ParserVersionReread: full.ParserVersionReread,
		history: full.history, PendingMissing: full.PendingMissing || !first && len(full.Removed) > 0, hidden: full.hidden, plannedBatch: true}
	if first {
		batch.Removed = full.Removed
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		d, ok := p.sources[path]
		if !ok || seen[path] {
			return Inventory{}, fmt.Errorf("invalid usage batch member %q", path)
		}
		seen[path] = true
		batch.Entries = append(batch.Entries, full.Entries[d.index])
		switch d.change {
		case added:
			batch.Added = append(batch.Added, path)
		case appended:
			batch.Appended = append(batch.Appended, path)
		case mutated:
			batch.Mutated = append(batch.Mutated, path)
		}
	}
	return batch, nil
}

type sourceChange uint8

const (
	unchanged sourceChange = iota
	added
	appended
	mutated
)

func (s *Service) classifySources(ctx context.Context, inventory *Inventory, decisions map[string]sourceDecision, subset bool) error {
	if decisions == nil {
		decisions = make(map[string]sourceDecision)
	}
	entries, err := s.inventoryEntries(ctx)
	if err != nil {
		return err
	}
	*inventory = Inventory{Entries: entries, Fingerprint: inventoryFingerprint(entries)}
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT path,identity,size,cursor,modified_at,changed_at,parser_version,
		CASE WHEN identity GLOB 'agy:*' THEN COALESCE(turn_id,'') ELSE '' END,
		COALESCE(client,''),source_kind,format_id,COALESCE(session_id,''),prefix_hash,
		(SELECT json_group_array(DISTINCT p.client) FROM usage_replay_pending p WHERE p.domain='usage'
		  AND (NULLIF(usage_source_files.client,'') IS NULL OR p.client=usage_source_files.client)
		  AND ((p.target_kind='source' AND p.target_key=usage_source_files.path)
		    OR (p.target_kind='session' AND p.target_key=usage_source_files.session_id
		      AND NOT EXISTS(SELECT 1 FROM json_each(p.completed_sources) WHERE value=usage_source_files.path))))
		  , CASE WHEN COALESCE(client,'') IN ('','claude') THEN
	      EXISTS(SELECT 1 FROM usage_claude_request_sources r WHERE r.path=usage_source_files.path) ELSE 0 END
		FROM usage_source_files WHERE source_kind<>'db-session'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type storedEntry struct {
		identity, nativeCursorKey             string
		size, cursor, modified, changedAt     int64
		parserVersion                         int
		client, kind, format, session, prefix string
		replayClients                         []string
		listed                                bool
	}
	stored := map[string]storedEntry{}
	for rows.Next() {
		var path string
		var item storedEntry
		var nativeTurn, replayClients string
		if err = rows.Scan(&path, &item.identity, &item.size, &item.cursor, &item.modified, &item.changedAt, &item.parserVersion, &nativeTurn, &item.client, &item.kind, &item.format, &item.session, &item.prefix, &replayClients, &item.listed); err != nil {
			return err
		}
		if replayClients != "[]" {
			if err := json.Unmarshal([]byte(replayClients), &item.replayClients); err != nil {
				return err
			}
		}
		if nativeTurn != "" {
			item.nativeCursorKey, _, _ = decodeAntigravityCursor(nativeTurn)
		}
		stored[path] = item
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	// A requested replay is work that no file change announces. Generations
	// are never reused, so a request made again also changes the fingerprint.
	var replays string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(group_concat(generation),'') FROM
		(SELECT generation FROM usage_replay_pending WHERE domain='usage' ORDER BY generation)`).Scan(&replays); err != nil {
		return err
	}
	if replays != "" {
		inventory.Fingerprint = hash([]byte(inventory.Fingerprint + "\nreplay\x00" + replays))
	}
	parserVersionRereads := 0
	unreadable := map[string]bool{}
	for i := range inventory.Entries {
		entry := &inventory.Entries[i]
		if _, exists := decisions[entry.Path]; exists {
			return fmt.Errorf("duplicate usage source %q", entry.Path)
		}
		path := entry.Path
		previous, found := stored[path]
		delete(stored, path)
		key := entry.sourceKey()
		entry.replaySession = previous.session
		if entry.native != nil {
			entry.replaySession = entry.native.Summary.ID
		}
		entry.needsSourceIdentity = found && (previous.client == "" || previous.kind == "")
		// A legacy path alone is not client evidence. Only a matching
		// discovery under this service's root may label the checkpoint.
		wrongClient := previous.client != "" && previous.client != entry.Client
		wrongKind := previous.kind != "" && previous.kind != string(key.Kind)
		// A new root can legitimately reclassify a previously native path.
		// Rebuild through the publication guard, never reuse its old cursor.
		entry.forceReplay = wrongClient || wrongKind
		if entry.readError == nil && (entry.needsSourceIdentity || entry.forceReplay) &&
			(entry.Client == "" || ingest.SourceClient(s.Home, path) != entry.Client) {
			entry.readError = ingest.ErrSourceChanged
		}
		unreadable[path] = entry.readError != nil
		content := ingest.ContentMutated
		switch {
		case !found || entry.readError != nil:
			content = ingest.ContentUnproven
		case entry.native != nil && previous.nativeCursorKey != entry.native.SessionCursorKey(previous.nativeCursorKey):
			// A selected log or owner changed, or the legacy cursor lacks proof.
		case entry.Stable && previous.changedAt != 0 && previous.identity == entry.Identity && previous.size == entry.Size && previous.modified == entry.ModifiedAt && previous.changedAt == entry.ChangedAt:
			content = ingest.ContentUnchanged
		case previous.identity == entry.Identity && entry.Size > previous.size && entry.Size >= previous.cursor:
			content = ingest.ContentAppended
		}
		inputs := ingest.ReplayInputs{Content: content, Forced: entry.forceReplay}
		if slices.Contains(previous.replayClients, entry.Client) {
			inputs.Pending = &ingest.PendingReplay{}
		}
		row := ingest.SourceRow{Key: key, Revision: previous.parserVersion, FormatID: previous.format, Session: previous.session}
		replay := ingest.ReplayFor(row, ingest.DomainUsage, inputs)
		// A format that no longer resolves for usage carries no skip or
		// append authority. Re-enter recognition from the logical start.
		if found && previous.format != "" {
			format, ok := ingest.DefaultRegistry().Resolve(key.Client, previous.format)
			entry.forceReplay = entry.forceReplay || !ok || !format.Serves(ingest.DomainUsage)
		}
		revision := slices.Contains(replay.Reasons, ingest.ReasonRevision)
		recovery := slices.Contains(replay.Reasons, ingest.ReasonRecovery)
		if readset.Enabled {
			entry.trace = readset.Why(found, revision, recovery || entry.forceReplay, false, 0)
		}
		prior := usageCheckpoint{identity: previous.identity, changed: previous.changedAt}
		d := sourceDecision{index: i, row: row, content: content, listed: previous.listed, replay: recovery || entry.forceReplay,
			standalone: entry.readError != nil || entry.native != nil || entry.format == ingest.FormatClaudeModelCalls || standaloneRollout(*entry, prior) || ingest.CompressedIdentity(entry.Identity)}
		switch {
		case !found:
			d.change = added
			inventory.Added = append(inventory.Added, path)
		case entry.readError != nil:
			d.change = mutated
			inventory.Mutated = append(inventory.Mutated, path)
			inventory.hidden = append(inventory.hidden, path)
		case replay.SkipBody:
		case !entry.forceReplay && content == ingest.ContentAppended && replay.Class == ingest.ReplayNone && !replay.MigrateRevision:
			d.change = appended
			d.appendCursor = previous.cursor
			d.anchor, _, _ = ingest.UnpackPrefix(previous.prefix)
			inventory.Appended = append(inventory.Appended, path)
		default:
			d.change = mutated
			inventory.Mutated = append(inventory.Mutated, path)
			if revision && !recovery && content == ingest.ContentUnchanged {
				parserVersionRereads++
			}
		}
		d.body = d.change != unchanged
		decisions[path] = d
	}
	for path, previous := range stored {
		inventory.PendingMissing = inventory.PendingMissing || previous.changedAt == -1
		if previous.changedAt < 0 || subset {
			continue
		}
		if ingest.DiscoveredSourceGone(s.Home, path, unreadable, s.stat) {
			inventory.Removed = append(inventory.Removed, path)
		} else {
			inventory.hidden = append(inventory.hidden, path)
		}
	}
	round := s.newClaudeRound(*inventory)
	for i := range inventory.Entries {
		if inventory.Entries[i].Client == string(sourceid.Claude) {
			inventory.Entries[i].claude = round
		}
	}
	if !subset { // A batch only plans what the full inventory found.
		if err := s.planClaudeHistory(ctx, inventory, decisions); err != nil {
			return err
		}
		if err := s.markDueClaudeReplays(ctx, inventory, round); err != nil {
			return err
		}
		for _, entry := range inventory.Entries {
			d, planned := decisions[entry.Path]
			if !planned || entry.claude == nil || !entry.claudeDue && entry.readError == nil {
				continue
			}
			// The usage consumer reads a due source from its start by itself.
			d.body, d.standalone = true, true
			if d.change == unchanged {
				d.change = mutated
			}
			decisions[entry.Path] = d
		}
	}
	inventory.ParserVersionReread = parserVersionRereads > 0 && len(inventory.Added) == 0 && len(inventory.Appended) == 0 && len(inventory.Mutated) == parserVersionRereads
	sort.Strings(inventory.Removed)
	return nil
}

// PlanForCoordinator retains the legacy convention that CoverageBatch
// supplies only a subset. Absence in that subset never proves removal.
func (s *Service) PlanForCoordinator(ctx context.Context, coordinator *ingest.Coordinator, removed ...string) (Inventory, error) {
	if coordinator == nil {
		return Inventory{}, errors.New("shared ingestion coordinator is required")
	}
	p, err := s.planSources(ctx, removed, s.CoverageBatch)
	if err != nil {
		return Inventory{}, err
	}
	if err = p.seal(ctx, coordinator, p.Inventory); err != nil {
		return Inventory{}, err
	}
	return p.Inventory, nil
}

// PlanForCoordinator seals the exact slice ScanInventory will consume.
func (p *SourcePlan) PlanForCoordinator(ctx context.Context, coordinator *ingest.Coordinator, paths []string, first bool) (Inventory, error) {
	batch, err := p.Batch(paths, first)
	if err != nil {
		return Inventory{}, err
	}
	if err = p.seal(ctx, coordinator, batch); err != nil {
		return Inventory{}, err
	}
	return batch, nil
}

func (p *SourcePlan) seal(ctx context.Context, coordinator *ingest.Coordinator, batch Inventory) error {
	if coordinator == nil {
		return errors.New("shared ingestion coordinator is required")
	}
	for _, entry := range batch.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		d := p.sources[entry.Path]
		if !d.body || d.standalone {
			coordinator.Skip(entry.Path, ingest.ConsumerUsage)
			continue
		}
		start := int64(0)
		if d.change == appended && !d.replay {
			start = p.service.plannedAppendStart(entry, d)
		}
		plan := ingest.ReadRange{Start: start, End: entry.Size}
		if readset.Enabled {
			plan.Trace = entry.trace
			if d.replay || start > 0 {
				plan.Trace = readset.Why(true, false, d.replay, false, start)
			}
		}
		if err := coordinator.Plan(entry.Path, ingest.ConsumerUsage, plan); err != nil {
			return err
		}
	}
	return coordinator.Seal(ingest.ConsumerUsage)
}

func (s *Service) plannedAppendStart(entry InventoryEntry, d sourceDecision) int64 {
	cursor := d.appendCursor
	if cursor <= 0 || cursor >= entry.Size {
		return 0
	}
	file, err := s.open(entry.Path)
	if err != nil {
		return 0
	}
	defer file.Close()
	anchorStart := max(int64(0), cursor-4096)
	anchor := make([]byte, cursor-anchorStart)
	if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, anchorStart, int64(len(anchor))), "usage", entry.Path, "prefix_verify", "cursor_anchor"), anchor); err != nil {
		return 0
	}
	if hash(anchor) != d.anchor {
		return 0
	}
	return cursor
}
