package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sync/atomic"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// claudeHistory carries the prerequisites of the accepted inventory across
// usage batches. Changed and first-seen transcripts have unknown membership
// until their captured range commits, regardless of their filenames.
type claudeHistory struct {
	companions map[string]string
	unknown    []InventoryEntry
	unresolved map[string]bool
	prior      map[string][]string
	sessions   map[string][]InventoryEntry
	confirmed  map[string][]InventoryEntry
	bodyBytes  atomic.Int64
	failed     map[string]bool
}

func claudeCompanionSession(path string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
}

func (s *Service) planClaudeHistory(ctx context.Context, inv *Inventory, decisions map[string]sourceDecision) error {
	h := &claudeHistory{
		companions: make(map[string]string),
		unresolved: make(map[string]bool),
		sessions:   make(map[string][]InventoryEntry),
		confirmed:  make(map[string][]InventoryEntry),
	}
	targets := make(map[string]bool)
	var legacy []string
	for _, entry := range inv.Entries {
		if entry.format == ingest.FormatClaudeModelCalls {
			session := claudeCompanionSession(entry.Path)
			h.companions[entry.Path], targets[session] = session, true
		} else if entry.Client == string(sourceid.Claude) {
			d := decisions[entry.Path]
			if !d.listed && (d.content == ingest.ContentUnchanged || d.content == ingest.ContentAppended) {
				legacy = append(legacy, entry.Path)
			}
		}
	}
	if len(h.companions) == 0 {
		return nil
	}
	// The v16 ledger can contain several record sessions per source. The
	// checkpoint session alone only describes the parser's last context.
	members, err := s.claudeStoredSessions(ctx, legacy)
	if err != nil {
		return err
	}
	h.prior, err = s.claudeSessionPaths(ctx, targets)
	if err != nil {
		return err
	}
	for i := range inv.Entries {
		entry := &inv.Entries[i]
		if _, companion := h.companions[entry.Path]; companion {
			entry.claudeHistory = h
			continue
		}
		if entry.Client != string(sourceid.Claude) || entry.format != "" && entry.format != ingest.FormatClaudeProjectJSONL {
			continue
		}
		d := decisions[entry.Path]
		unknown := d.content != ingest.ContentUnchanged || d.replay
		sessions := members[entry.Path]
		if !unknown && !d.listed {
			unknown = len(sessions) == 0
		}
		if !unknown && !d.body && d.listed {
			for _, session := range h.prior[entry.Path] {
				h.confirmed[session] = append(h.confirmed[session], *entry)
			}
			continue
		}
		related := false
		for _, session := range sessions {
			related = related || targets[session]
		}
		if !unknown && !related {
			continue
		}
		// An append must be read before the companion, even when only its
		// suffix can affect the target. Its old prefix needs a replay only
		// when its counted sessions overlap or the old membership is unknown.
		if !d.listed && entry.readError == nil && (related || len(sessions) == 0) &&
			(d.content == ingest.ContentUnchanged || d.content == ingest.ContentAppended) {
			deps := ingest.DependencySet{Client: sourceid.Claude, Domain: ingest.DomainUsage, Members: []sourceid.Key{d.row.Key}, Complete: !unknown}
			replay := ingest.ReplayFor(d.row, ingest.DomainUsage, ingest.ReplayInputs{
				Content: d.content, SelectCompatible: true, Dependencies: deps,
				// A v17 suffix may still lack a full-source proof.
				Evidence: d.row.Revision < 9 || d.row.Revision == ingest.ClientRevision(string(sourceid.Claude), ingest.DomainUsage).Current,
			})
			if replay.Class == ingest.ReplayFull {
				entry.claudeBackfill, entry.forceReplay, entry.claudeHistory = true, true, h
				d.body, d.replay = true, true
				if d.change == unchanged {
					d.change = mutated
					inv.Mutated = append(inv.Mutated, entry.Path)
				}
				decisions[entry.Path] = d
			}
		}
		if unknown {
			entry.claudeHistory = h
			h.unknown = append(h.unknown, *entry)
			h.unresolved[entry.Path] = true
		} else {
			for _, session := range sessions {
				if targets[session] {
					h.sessions[session] = append(h.sessions[session], *entry)
				}
			}
		}
	}
	for _, path := range inv.hidden {
		if _, discovered := decisions[path]; !discovered && ingest.SourceClient(s.Home, path) == string(sourceid.Claude) {
			h.unknown = append(h.unknown, InventoryEntry{Path: path})
			h.unresolved[path] = true
		}
	}
	inv.history = h
	return nil
}

func (s *Service) claudeStoredSessions(ctx context.Context, paths []string) (map[string][]string, error) {
	sessions := make(map[string][]string)
	if len(paths) == 0 {
		return sessions, nil
	}
	return s.claudeSessionMembership(ctx, paths, `SELECT DISTINCT e.source_path,e.session_id
	  FROM json_each(?1) p CROSS JOIN usage_events e ON e.source_path=p.value
	  WHERE e.client='claude' AND e.session_id<>''`)
}

// Find the already certified ordinary sources with an event in the target
// sessions without scanning their bodies or unrelated ledger partitions.
func (s *Service) claudeSessionPaths(ctx context.Context, targets map[string]bool) (map[string][]string, error) {
	ids := make([]string, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	return s.claudeSessionMembership(ctx, ids, `SELECT DISTINCT e.source_path,e.session_id
	  FROM json_each(?1) t CROSS JOIN usage_events e ON e.client='claude' AND e.session_id=t.value
	  WHERE e.event_key NOT GLOB 'claude-call:*' AND e.source_path NOT GLOB 'detached:*'`)
}

func (s *Service) claudeSessionMembership(ctx context.Context, keys []string, query string) (map[string][]string, error) {
	raw, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.DB.QueryContext(ctx, query, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := make(map[string][]string)
	for rows.Next() {
		var path, session string
		if err := rows.Scan(&path, &session); err != nil {
			return nil, err
		}
		sessions[path] = append(sessions[path], session)
	}
	return sessions, rows.Err()
}

func (h *claudeHistory) prerequisites(path string) ([]InventoryEntry, []InventoryEntry) {
	if h == nil || h.companions[path] == "" {
		return nil, nil
	}
	return h.unknown, h.sessions[h.companions[path]]
}

// ClaudePrerequisites returns the captured ordinary sources that must run by
// the time the given sources' batch accepts compact usage.
func (p *SourcePlan) ClaudePrerequisites(paths []string) map[string]bool {
	if p.Inventory.history == nil {
		return nil
	}
	needed := make(map[string]bool)
	for _, path := range paths {
		unknown, known := p.Inventory.history.prerequisites(path)
		for _, group := range [][]InventoryEntry{unknown, known} {
			for _, entry := range group {
				needed[entry.Path] = true
			}
		}
	}
	return needed
}

func (h *claudeHistory) ready(ctx context.Context, q usageQueryer, path string) (bool, error) {
	if h == nil {
		return true, nil
	}
	if len(h.unresolved) > 0 {
		return false, nil
	}
	session := h.companions[path]
	for _, group := range [][]InventoryEntry{h.sessions[session], h.confirmed[session]} {
		for _, entry := range group {
			if h.failed[entry.Path] || entry.Client == "" || entry.readError != nil || ingest.Validate(entry.source()) != nil {
				return false, nil
			}
			var ready bool
			if err := q.QueryRowContext(ctx, `SELECT EXISTS(
			    SELECT 1 FROM usage_source_files f WHERE f.path=?1 AND f.client='claude'
			      AND f.source_kind='transcript' AND f.format_id IN ('',?6) AND f.identity=?2 AND f.size=?3
			      AND f.modified_at=?4 AND f.changed_at=?5 AND f.cursor>=?3
			      AND NOT EXISTS(SELECT 1 FROM usage_replay_pending p WHERE p.domain='usage'
			        AND p.client='claude' AND p.target_kind='source' AND p.target_key=f.path))`,
				entry.Path, entry.Identity, entry.Size, entry.ModifiedAt, entry.ChangedAt, ingest.FormatClaudeProjectJSONL).Scan(&ready); err != nil || !ready {
				return ready, err
			}
		}
	}
	return true, nil
}

// Register the companion's own obligation before any prerequisite can
// commit. The ordinary commit can clear its own mark, never the companion's.
func (s *Service) RegisterClaudeHistory(ctx context.Context, inv Inventory) error {
	if inv.history == nil {
		return nil
	}
	changed := make(map[string]bool)
	for _, paths := range [][]string{inv.Added, inv.Mutated, inv.Appended} {
		for _, path := range paths {
			changed[path] = true
		}
	}
	var needed, candidates []InventoryEntry
	for _, entry := range inv.Entries {
		unknown, known := inv.history.prerequisites(entry.Path)
		switch {
		case entry.claudeBackfill || len(unknown)+len(known) > 0 && changed[entry.Path]:
			needed = append(needed, entry)
		case len(unknown)+len(known) > 0:
			candidates = append(candidates, entry)
		}
	}
	if len(needed)+len(candidates) == 0 {
		return nil
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(candidates) > 0 {
		pending, err := pendingClaudeCompanions(ctx, tx)
		if err != nil {
			return err
		}
		for _, entry := range candidates {
			if pending[entry.Path] {
				needed = append(needed, entry)
			}
		}
	}
	for _, entry := range needed {
		if err := ingest.MarkReplay(ctx, tx, entry.sourceKey(), ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CheckClaudeHistory is used before making an accepted inventory complete.
// An unstable prerequisite keeps coverage partial even if the sidecar was
// unchanged and already had a checkpoint.
func (s *Service) CheckClaudeHistory(ctx context.Context, inv Inventory) (bool, error) {
	if inv.history == nil {
		return true, nil
	}
	for path := range inv.history.companions {
		ready, err := inv.history.ready(ctx, s.Store.DB, path)
		if err != nil || !ready {
			return ready, err
		}
	}
	return true, nil
}

func (s *Service) claudeCompanionWork(ctx context.Context, entries []InventoryEntry, changed map[string]bool) ([]InventoryEntry, []InventoryEntry, error) {
	var companions, unchanged, held []InventoryEntry
	due, err := dueClaudeCalls(ctx, s.Store.DB)
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		ready, err := entry.claudeHistory.ready(ctx, s.Store.DB, entry.Path)
		if err != nil {
			return nil, nil, err
		}
		if !ready {
			held = append(held, entry)
			continue
		}
		entry.claudeDue = entry.claudeDue || due[entry.Path]
		pending, err := ingest.CaptureUsageReplay(ctx, s.Store.DB, entry.sourceKey(), entry.replaySession)
		if err != nil {
			return nil, nil, err
		}
		if entry.claudeDue || changed[entry.Path] || entry.forceReplay || pending.Pending() {
			entry.forceReplay = entry.forceReplay || pending.Pending()
			companions = append(companions, entry)
		} else {
			unchanged = append(unchanged, entry)
		}
	}
	return companions, unchanged, s.markHeldClaudeCompanions(ctx, held)
}

func (s *Service) markHeldClaudeCompanions(ctx context.Context, entries []InventoryEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, entry := range entries {
		if err := ingest.MarkReplay(ctx, tx, entry.sourceKey(), ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, entry := range entries {
		s.held = append(s.held, entry.Path)
	}
	return nil
}

func (h *claudeHistory) validate(path string) error {
	if len(h.unresolved) > 0 {
		return ingest.ErrSourceChanged
	}
	session := h.companions[path]
	for _, group := range [][]InventoryEntry{h.sessions[session], h.confirmed[session]} {
		for _, entry := range group {
			if h.failed[entry.Path] || entry.Client == "" || entry.readError != nil || ingest.Validate(entry.source()) != nil {
				return ingest.ErrSourceChanged
			}
		}
	}
	return nil
}

func (s *Service) holdClaudeCompanion(ctx context.Context, tx *sql.Tx, entry InventoryEntry) (bool, error) {
	if !entry.isClaudeCompanion() {
		return false, nil
	}
	ready, err := entry.claudeHistory.ready(ctx, tx, entry.Path)
	return !ready, err
}

func (s *Service) settleHistoryFingerprint(ctx context.Context, inv Inventory) error {
	ready, err := s.CheckClaudeHistory(ctx, inv)
	if err != nil || !ready {
		return err
	}
	return s.settleFingerprint(ctx, inv)
}

func claudeRebuildOrder(entries []InventoryEntry) []InventoryEntry {
	ordered := make([]InventoryEntry, 0, len(entries))
	for _, companion := range []bool{false, true} {
		for i := len(entries) - 1; i >= 0; i-- {
			entry := entries[i]
			if entry.isClaudeCompanion() == companion {
				ordered = append(ordered, entry)
			}
		}
	}
	return ordered
}

// MergeHeldSources carries admission decisions to the service that owns
// finalization of a multi-batch inventory.
func (s *Service) MergeHeldSources(batch *Service) {
	s.held = append(s.held, batch.held...)
}

func (entry InventoryEntry) isClaudeCompanion() bool {
	return entry.claudeHistory != nil && entry.format == ingest.FormatClaudeModelCalls
}

// ClaudeDependencyBodyBytes counts the logical body range of full transcript
// backfills and companion rechecks selected by the dependency closure. Shared
// reads are included once on the usage side. Prefix verification has its own
// counters and ordinary ingestion keeps its existing totals.
func (inv Inventory) ClaudeDependencyBodyBytes() int64 {
	if inv.history == nil {
		return 0
	}
	return inv.history.bodyBytes.Load()
}

func pendingClaudeCompanions(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT source_path FROM usage_correction_evidence
	  WHERE client='claude' AND kind='pending' AND candidate_key GLOB 'claude-call:*'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths[path] = true
	}
	return paths, rows.Err()
}

// A failed observation must not borrow a matching checkpoint from a prior
// attempt at the same generation.
func (h *claudeHistory) rememberFailures(err error) {
	if h == nil {
		return
	}
	for _, issue := range ingest.SourceFailures(err) {
		if issue.Client == string(sourceid.Claude) {
			if h.failed == nil {
				h.failed = make(map[string]bool)
			}
			h.failed[issue.Path] = true
		}
	}
}

// An unknown transcript is narrowed only after all captured records were
// reduced and the final checkpoint committed. An append inherits the known
// sessions of the prefix and can add any record session from its suffix.
func (h *claudeHistory) observe(entry InventoryEntry, sessions map[string]bool, full bool) {
	if h == nil || !h.unresolved[entry.Path] || sessions == nil {
		return
	}
	delete(h.unresolved, entry.Path)
	if !full {
		for _, session := range h.prior[entry.Path] {
			sessions[session] = true
		}
	}
	for session := range sessions {
		h.confirmed[session] = append(h.confirmed[session], entry)
	}
}
