package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// GuardianRound belongs to the caller that accepted the full inventory.
// Reductions share only the immutable planning snapshot. The serial writer
// transfers receipts to the round after COMMIT, never on SAVEPOINT release.
type GuardianRound struct {
	rebuildWarnings                map[string]bool // non-nil only during explicit Rebuild
	progress                       ScanProgress
	service                        *Service
	inventory                      Inventory
	plan                           *codexProofPlan
	failures                       *ingest.FailureCache
	entries                        map[string]InventoryEntry
	visited                        map[string]bool
	deferred                       map[string]bool
	accepted                       map[string]codexProofCommit
	failed                         map[string]bool
	unreadable                     map[string]bool
	before                         map[string]map[string]string
	pending                        map[string]bool
	executions                     map[string]*codexExecutionOffsets
	executionBytes                 int64
	results                        map[string]int
	issues                         error
	head                           guardianHead
	revision                       int64
	started, finalized, incomplete bool
}

type guardianHead struct {
	epoch     int64
	inventory string
}

type guardianCommit struct {
	codexProofCommit
	ranges []ingest.RangeProof
	stats  map[string]int
	before map[string]map[string]string
}

type guardianDelta struct {
	imported, updated int
	pending           bool
	// spans collects the sessions of every swap in the transaction. The
	// caller rebuilds them once before it commits.
	spans *codexSessionSpans
}

// The dirty bit can already be set. The serving revision advances for
// every fact, binding and checkpoint change, even between two batches.
func guardianRevision(ctx context.Context, q usageQueryer) (int64, error) {
	var revision int64
	err := q.QueryRowContext(ctx, "SELECT revision FROM serving_generation WHERE singleton=1").Scan(&revision)
	return revision, err
}

func (r *GuardianRound) verifyRevision(ctx context.Context, q usageQueryer) error {
	revision, err := guardianRevision(ctx, q)
	if err != nil {
		return err
	}
	if revision != r.revision {
		return errUsageSourceChanged
	}
	return nil
}

func (r *GuardianRound) commit(ctx context.Context, tx *sql.Tx) error {
	next, err := guardianRevision(ctx, tx)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	r.revision = next
	return nil
}

func readGuardianHead(ctx context.Context, q usageQueryer) (guardianHead, error) {
	var h guardianHead
	err := q.QueryRowContext(ctx, `SELECT g.epoch,COALESCE(h.inventory_id,'')
 FROM derived_snapshot_generation g LEFT JOIN domain_coverage_heads h ON h.singleton=g.singleton
 WHERE g.singleton=1`).Scan(&h.epoch, &h.inventory)
	return h, err
}

func (r *GuardianRound) checkHead(ctx context.Context, q usageQueryer) error {
	h, err := readGuardianHead(ctx, q)
	if err != nil {
		return err
	}
	if h != r.head {
		return errUsageSourceChanged
	}
	if id := r.service.CoverageInventoryID; id != "" {
		var count int
		if err = q.QueryRowContext(ctx, `SELECT source_count FROM inventory_runs WHERE inventory_id=? AND epoch=? AND state='pending'`, id, h.epoch).Scan(&count); err != nil {
			return err
		}
		if h.inventory != id || count != len(r.entries) {
			return errUsageSourceChanged
		}
	}
	return nil
}

// BeginGuardianRound is called once before sealing any batch. Inventory and
// its source identities are fixed even if a later batch opens a new Service.
func (s *Service) BeginGuardianRound(ctx context.Context, inv Inventory) (*GuardianRound, error) {
	if err := s.ImportBundledCatalog(ctx); err != nil {
		return nil, err
	}
	failures, err := s.failureCache(ctx)
	if err != nil {
		return nil, err
	}
	head, err := readGuardianHead(ctx, s.Store.DB)
	if err != nil {
		return nil, err
	}
	// Native removal admission may shorten a caller's batch in place.
	inv.Removed = slices.Clone(inv.Removed)
	inv.Entries = slices.Clone(inv.Entries)
	r := &GuardianRound{service: s, inventory: inv, failures: failures, head: head, deferred: make(map[string]bool),
		entries: make(map[string]InventoryEntry), visited: make(map[string]bool), accepted: make(map[string]codexProofCommit),
		unreadable: make(map[string]bool), failed: make(map[string]bool), before: make(map[string]map[string]string), pending: make(map[string]bool),
		results: newScanResult(len(inv.Entries))}
	for _, e := range inv.Entries {
		if _, dup := r.entries[e.Path]; dup {
			return nil, errUsageSourceChanged
		}
		r.entries[e.Path] = e
		r.unreadable[e.Path] = e.readError != nil
	}
	if err = r.checkHead(ctx, s.Store.DB); err != nil {
		return nil, err
	}
	r.revision, err = guardianRevision(ctx, s.Store.DB)
	if err != nil {
		return nil, err
	}
	r.plan, err = s.planCodexProof(ctx, inv, failures, ingest.DefaultBudget)
	if err != nil {
		return nil, err
	}
	maps.Copy(r.pending, r.plan.pending)
	if err = r.verifyRevision(ctx, s.Store.DB); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *GuardianRound) batch(s *Service, inv Inventory) (Inventory, error) {
	if r.finalized || s.Store != r.service.Store || s.Home != r.service.Home || s.CoverageInventoryID != r.service.CoverageInventoryID || inv.Fingerprint != r.inventory.Fingerprint {
		return Inventory{}, errUsageSourceChanged
	}
	batch := r.inventory
	batch.Entries = make([]InventoryEntry, 0, len(inv.Entries))
	for _, e := range inv.Entries {
		original, ok := r.entries[e.Path]
		if !ok || original.Identity != e.Identity || original.Size != e.Size || original.ModifiedAt != e.ModifiedAt || original.ChangedAt != e.ChangedAt || r.visited[e.Path] {
			return Inventory{}, errUsageSourceChanged
		}
		batch.Entries = append(batch.Entries, original)
	}
	return batch, nil
}

func (r *GuardianRound) PlanForCoordinator(ctx context.Context, s *Service, inv Inventory) error {
	batch, err := r.batch(s, inv)
	if err != nil {
		return err
	}
	if s.Coordinator == nil || s.Failures != r.failures {
		return ingest.ErrPlanMismatch
	}
	_, err = s.planUsageInventory(ctx, s.Coordinator, batch, r.plan)
	return err
}

func (r *GuardianRound) retainRemoved(ctx context.Context, removed []string) error {
	if r.started {
		return nil
	}
	r.started = true
	s := r.service
	// A native deletion can have been committed by the joint removal
	// owner between planning and the first ordinary shared batch.
	if len(r.inventory.Removed) != len(removed) {
		var err error
		r.revision, err = guardianRevision(ctx, s.Store.DB)
		if err != nil {
			return err
		}
	}
	if err := r.verifyRevision(ctx, s.Store.DB); err != nil {
		return err
	}
	retain := s.plannedRemovalWriter()
	r.inventory.Removed = nil
	for _, path := range removed {
		if ingest.SourceClient(s.Home, path) == "codex" && !ingest.SourceGone("codex", path, r.unreadable, s.stat) {
			r.issue(ingest.SourceFailure(ingest.Source{Client: "codex", Path: path}, ingest.ErrSourceChanged))
			continue
		}
		if err := retain(ctx, path); err != nil {
			if !ingest.IsSourceReadError(err) {
				return err
			}
			r.issue(err)
			continue
		}
		r.inventory.Removed = append(r.inventory.Removed, path)
		maps.Copy(r.pending, r.plan.byPath[path])
	}
	if len(removed) > 0 {
		var err error
		r.revision, err = guardianRevision(ctx, s.Store.DB)
		return err
	}
	return nil
}

func (r *GuardianRound) issue(err error) {
	for _, failure := range ingest.SourceFailures(err) {
		r.failed[failure.Path] = true
		maps.Copy(r.pending, r.plan.byPath[failure.Path])
	}
	r.issues = errors.Join(r.issues, err)
}

func (r *GuardianRound) receipt(ctx context.Context, tx *sql.Tx, p *preparedSource) (guardianCommit, error) {
	c := guardianCommit{stats: p.r, before: p.proofBefore, ranges: p.capturedRanges}
	c.path = p.entry.Path
	if p.entry.Client == "codex" {
		cp, err := loadUsageCheckpoint(ctx, tx, c.path)
		if err != nil {
			return c, err
		}
		if !cp.found || cp.identity != p.entry.Identity || cp.size != p.entry.Size || cp.changed != p.entry.ChangedAt || cp.modified != p.entry.ModifiedAt || usageParserOutdated("codex", cp.parserVersion) {
			return c, ingest.SourceFailure(p.entry.source(), ingest.ErrSourceChanged)
		}
		c.checkpoint = cp
		c.digests = slices.Sorted(maps.Keys(p.proofBefore))
	}
	return c, nil
}

func (r *GuardianRound) committed(c guardianCommit) {
	// Native conflicts commit independent steps without advancing the
	// checkpoint. Rebuild must retry the source and exclude all its counts.
	if r.rebuildWarnings != nil && c.stats["native_conflicts"] > 0 {
		r.failRebuildSource(r.entries[c.path], errAntigravityEventConflict)
		return
	}
	if _, seen := r.accepted[c.path]; !seen && r.service.Progress != nil {
		r.progress.Processed++
		if c.stats == nil {
			r.progress.Skipped++
		}
		r.service.Progress.Update(r.progress)
	}
	r.accepted[c.path] = c.codexProofCommit
	if len(c.ranges) > 0 {
		r.plan.sources[c.path].ranges = c.ranges
	}
	if c.stats != nil {
		delete(r.deferred, c.path)
	}
	r.failures.Clear(c.path)
	mergeScanResult(r.results, c.stats)
	for d, keys := range c.before {
		if _, ok := r.before[d]; !ok {
			r.before[d] = keys
		}
		r.pending[d] = true
	}
}

// Reuse also requires a matching committed checkpoint. Deferring proof I/O
// until the shared reader exits must not make a skipped stream an observation.
func (r *GuardianRound) reuse(ctx context.Context, s *Service, entries []InventoryEntry) error {
	for block := range slices.Chunk(entries, writeTxRows) {
		tx, release, err := beginSourcePublication(ctx, s.Store.DB)
		if err != nil {
			return err
		}
		var receipts []guardianCommit
		if err = r.verifyRevision(ctx, tx); err != nil {
			release()
			return err
		}
		for _, entry := range block {
			var c guardianCommit
			c, err = r.receipt(ctx, tx, &preparedSource{entry: entry})
			if err == nil && !r.deferred[entry.Path] {
				err = s.commitUnchangedCoverageTx(ctx, tx, entry)
			}
			if ingest.IsSourceReadError(err) {
				r.failures.Remember(entry.source(), err, s.Home, false)
				r.issue(err)
				err = nil
				continue
			}
			if err != nil {
				break
			}
			receipts = append(receipts, c)
		}
		if err == nil {
			err = r.commit(ctx, tx)
		}
		release()
		if err != nil {
			return err
		}
		for _, c := range receipts {
			r.committed(c)
		}
	}
	return nil
}

// ScanBatch consumes only assigned entries. No batch advances the watch
// fingerprint, hands off missing history or signs cross-source evidence.
func (r *GuardianRound) ScanBatch(ctx context.Context, s *Service, inv Inventory) error {
	batch, err := r.batch(s, inv)
	if err != nil {
		return err
	}
	if len(r.visited) == 0 && r.service.Progress != nil {
		r.progress.Total = len(r.entries)
		if r.inventory.ParserVersionReread {
			r.progress.Reason = ParserVersionRereadReason
		}
		r.service.Progress.Update(r.progress)
	}
	if err = r.retainRemoved(ctx, inv.Removed); err != nil {
		return err
	}
	_, recovery, err := s.orphanRecoveryCandidates(ctx, batch.Entries, batch.Removed, batch.PendingMissing)
	if err != nil {
		return err
	}
	decisions := classifyUsageSources(batch, recovery, r.failures, r.plan)
	var reuse, work []InventoryEntry
	for _, e := range batch.Entries {
		if r.visited[e.Path] {
			return errUsageSourceChanged
		}
		r.visited[e.Path] = true
		d := decisions[e.Path]
		if d.reuse || d.supplement {
			if d.supplement {
				r.deferred[e.Path] = true
			}
			if s.Coordinator != nil {
				s.Coordinator.Skip(e.Path, ingest.ConsumerUsage)
			}
			reuse = append(reuse, e)
		} else {
			work = append(work, e)
		}
	}
	if err = r.reuse(ctx, s, reuse); err != nil {
		return err
	}
	err = s.scanSourcesInRound(ctx, work, r.failures, func(e InventoryEntry) bool { return decisions[e.Path].replay }, r)
	if err != nil {
		if !ingest.IsSourceReadError(err) {
			return err
		}
		r.issue(err)
	}
	return err
}

// Publish only this source's changes against the transaction's current
// digest, including rows owned by another source. The final pass alone
// supplies observations for other paths.
//
// The caller rebuilds the sessions in rebuilt itself, after this call and in
// the same transaction, so they are left out of this call's aggregate. A
// rebuild is a function of the session's events, their facts and the stored
// session starts alone, and nothing between the two calls reads the row, so
// the later aggregate leaves the same rows as one after each swap would.
func (r *GuardianRound) publishProof(ctx context.Context, tx *sql.Tx, p *preparedSource, rebuilt map[string][2]string) error {
	digests := make(map[string]bool)
	for d := range p.proof.Members {
		digests[d] = true
	}
	if p.reset || p.sourceMutated {
		maps.Copy(digests, r.plan.byPath[p.entry.Path])
	}
	p.proofBefore = make(map[string]map[string]string, len(digests))
	// Only the swaps write between here and the rebuild, so one aggregate
	// per session leaves the state a rebuild after every digest would.
	delta := guardianDelta{spans: newCodexSessionSpans(nil)}
	for _, d := range slices.Sorted(maps.Keys(digests)) {
		if err := r.settle(ctx, tx, d, p, &delta); err != nil {
			return err
		}
	}
	due := delta.spans.due()
	maps.DeleteFunc(due, func(key string, _ [2]string) bool { _, ok := rebuilt[key]; return ok })
	return rebuildSessions(ctx, tx, due)
}

func (r *GuardianRound) publishSupplement(ctx context.Context, tx *sql.Tx, p *preparedSource) error {
	if err := p.validateSupplement(ctx, tx); err != nil {
		return err
	}
	if err := r.publishProof(ctx, tx, p, nil); err != nil {
		return err
	}
	if p.proofTurn != p.checkpoint.turn {
		if _, err := tx.ExecContext(ctx, `UPDATE usage_source_files SET turn_id=? WHERE path=?`, p.proofTurn, p.entry.Path); err != nil {
			return err
		}
	}
	return store.CommitSourceCoverage(ctx, tx, r.service.CoverageInventoryID, p.entry.Path, p.entry.Identity, p.entry.Size,
		ingest.CoverageOffset(p.entry.Identity, p.entry.Size, p.cursor))
}

// A replay can refine a member in place without surrendering a witnessed
// relation. A replacement at the same offset with a different identity
// instead removes the old endpoint, including its local legacy partner.
func reconcileGuardianProof(in *codexSettlementInput, proof *codexSourceProof) {
	fresh := make(map[string]codexEvidenceMember)
	bySlot := make(map[string]bool)
	for _, m := range proof.Members[in.Digest] {
		fresh[m.ID] = m
		bySlot[m.Slot] = true
	}
	update := func(members []codexEvidenceMember) {
		for i, old := range members {
			if old.Candidate.Source != proof.path {
				continue
			}
			if m, ok := fresh[old.ID]; ok {
				m.GroupOnly = old.GroupOnly
				if prior := old.dualID(); prior != "" && prior != m.dualID() {
					in.Snapshot.Revoked = append(in.Snapshot.Revoked, prior)
				}
				members[i] = m
				delete(fresh, m.ID)
				continue
			}
			if old.Candidate.Offset >= proof.prefix || bySlot[old.Slot] || old.Generation != "" && old.Generation != proof.generation {
				in.Snapshot.Revoked = append(in.Snapshot.Revoked, old.ID)
				if dual := old.dualID(); dual != "" {
					in.Snapshot.Revoked = append(in.Snapshot.Revoked, dual)
				}
			}
		}
	}
	for _, g := range in.Snapshot.Groups {
		update(g.Members)
	}
	update(in.Snapshot.Unassigned)
	for slot, cs := range in.Snapshot.Conflicts {
		if len(cs) > 0 && cs[0].Source == proof.path && (bySlot[slot] || cs[0].Offset >= proof.prefix) {
			delete(in.Snapshot.Conflicts, slot)
		}
	}
	for _, m := range proof.Members[in.Digest] {
		if _, ok := fresh[m.ID]; ok {
			in.Added = append(in.Added, m)
		}
	}
}

// A legacy raw must not borrow an execution across a different digest.
// Load only the census ranges for the affected sources, once per source.
// A surviving old pair lies within the original checkpoint: later appends
// cannot insert an intervening request, and a reset revokes the old pair.
func (r *GuardianRound) localWitnesses(ctx context.Context, tx *sql.Tx, in *codexSettlementInput, local []*codexEvidenceMember) error {
	if r.executions == nil {
		r.executions = make(map[string]*codexExecutionOffsets)
	}
	paths, digests := make(map[string]bool), make(map[string]bool)
	for _, m := range local {
		path := m.Candidate.Source
		if _, loaded := r.executions[path]; loaded || m.Candidate.Kind != codexRawProof || !m.Usage.possible() {
			continue
		}
		paths[path] = true
		r.executions[path] = &codexExecutionOffsets{}
		r.executionBytes += int64(len(path))
		maps.Copy(digests, r.plan.byPath[path])
	}
	if len(paths) != 0 {
		delete(digests, in.Digest)
		add := func(c codexResponseCandidate, verified bool) {
			if paths[c.Source] {
				r.executionBytes += r.executions[c.Source].add(c.Offset, verified)
			}
		}
		in.Snapshot.executionOffsets(r.plan.origin, add)
		err := walkCodexProofRows(ctx, tx, digests, r.plan.limit, func(d string, rows []codexEvidenceRow, owners []string) error {
			if len(rows) == 0 {
				return errCodexEvidence
			}
			snapshot, err := decodeCodexEvidence(d, rows, r.plan.origin)
			if err != nil {
				return err
			}
			snapshot.executionOffsets(r.plan.origin, func(c codexResponseCandidate, verified bool) {
				add(c, verified && len(rows) == len(owners))
			})
			if r.executionBytes >= r.plan.limit {
				return errCodexProofLimit
			}
			return nil
		})
		if err != nil {
			return err
		}
		for path := range paths {
			r.executions[path].sort()
		}
	}
	if r.executionBytes >= in.ByteLimit {
		return errCodexProofLimit
	}
	in.ByteLimit -= r.executionBytes
	return in.localWitnesses(ctx, local, r.executions)
}

func (r *GuardianRound) settle(ctx context.Context, tx *sql.Tx, d string, p *preparedSource, delta *guardianDelta) error {
	limit := r.plan.limit
	prefix := codexResponsePrefix + d + ":"
	var size int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(length(CAST(f.facts_json AS BLOB))+length(e.event_key)),0)
 FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.event_key>=? AND e.event_key<?`, prefix, prefix+"~").Scan(&size); err != nil {
		return err
	}
	if size >= limit {
		return errCodexProofLimit
	}
	// Read checkpoint identities in the writer snapshot. This includes earlier
	// sources in the same savepoint group, whose receipts are not public yet.
	sources := make(map[string]*codexPlanSource)
	var loadErr error
	source := func(path string) *codexPlanSource {
		if src := sources[path]; src != nil {
			return src
		}
		src := &codexPlanSource{entry: r.entries[path]}
		sources[path] = src
		if loadErr == nil {
			var cp usageCheckpoint
			cp, loadErr = loadUsageCheckpoint(ctx, tx, path)
			if loadErr == nil {
				loadErr = src.bind(cp)
			}
		}
		return src
	}
	observed := make(map[int64]codexEvidenceMember)
	if p != nil && !p.sourceMutated {
		for _, m := range p.proof.Members[d] {
			observed[m.Candidate.Offset] = m
		}
	}
	sw, err := loadCodexLedgerSwap(ctx, tx, d, func(c codexResponseCandidate) codexEvidenceOrigin {
		src := source(c.Source)
		if !src.owns(c) {
			return codexEvidenceOrigin{}
		}
		o := codexEvidenceOrigin{Original: true, Generation: src.cursor.Generation}
		if m, ok := observed[c.Offset]; ok && c.Source == p.entry.Path && o.Generation == "" &&
			codexEvidenceHash("candidate", c) == codexEvidenceHash("candidate", m.Candidate) {
			o.Generation, o.Boundary = m.Generation, m.Boundary
		}
		return o
	})
	if loadErr != nil {
		return loadErr
	}
	if err != nil {
		return err
	}
	if delta != nil {
		sw.spans = delta.spans
	}
	in := codexSettlementInput{Digest: d, Mode: codexFinalObservation, Snapshot: sw.Snapshot, Before: sw.Before,
		State: map[string]codexObservationState{}, ByteLimit: limit - size, StepLimit: limit}
	if p != nil {
		in.Mode = codexSourceObservation
		reconcileGuardianProof(&in, p.proof)
		keys := make(map[string]string, len(sw.old))
		for key, row := range sw.old {
			keys[key] = codexEvidenceHash("ledger", usageEventValues(row.Event), row.raw)
		}
		p.proofBefore[d] = keys
	}
	// Conflicting copies cannot be written as one original. Preserve the
	// durable history and require a successful capture of that source.
	if len(in.Snapshot.Conflicts) > 0 {
		return errCodexEvidence
	}
	check := func(members []codexEvidenceMember) error {
		for _, m := range members {
			path := m.Candidate.Source
			if p != nil {
				if path == p.entry.Path {
					in.State[m.ID] = codexVerified
				}
				continue
			}
			src := source(path)
			if loadErr != nil {
				return loadErr
			}
			if r.failed[path] {
				continue
			}
			if c, ok := r.accepted[path]; ok {
				if c.checkpoint != src.checkpoint {
					return ingest.SourceFailure(src.entry.source(), ingest.ErrSourceChanged)
				}
				if src.current && src.owns(m.Candidate) {
					if err := r.validateCapture(ctx, src.entry, c.checkpoint); err != nil {
						return ingest.SourceFailure(src.entry.source(), err)
					}
					in.State[m.ID] = codexVerified
				}
			} else if src.entry.Path == "" && src.checkpoint.changed < 0 &&
				ingest.SourceGone("codex", path, r.unreadable, r.service.stat) {
				in.State[m.ID] = codexMissing
			}
		}
		return nil
	}
	for _, g := range in.Snapshot.Groups {
		if err = check(g.Members); err != nil {
			return err
		}
	}
	if err = check(in.Snapshot.Unassigned); err != nil {
		return err
	}
	if err = check(in.Added); err != nil {
		return err
	}
	local := in.localOriginals(func(c codexResponseCandidate) codexEvidenceOrigin {
		return codexEvidenceOrigin{Original: sources[c.Source].owns(c)}
	})
	if len(local) != 0 {
		if err = r.localWitnesses(ctx, tx, &in, local); err != nil {
			return err
		}
	}
	out, err := settleCodexEvidence(ctx, in)
	if err != nil {
		return err
	}
	change, err := sw.apply(ctx, out)
	if err != nil {
		return err
	}
	if p != nil {
		return nil
	}
	for _, g := range out.Groups {
		if g.Pending {
			delta.pending = true
		}
	}
	// The public counters describe committed changes since the first touch,
	// not provisional carriers, extra rounds of settlement or rollbacks.
	before, changed := r.before[d]
	if !changed {
		delta.imported += change.Imported
		delta.updated += change.Updated
		return nil
	}
	events := make(map[string]Event, len(out.Events))
	for _, e := range out.Events {
		events[e.Key] = e
	}
	return walkCodexProofRows(ctx, tx, map[string]bool{d: true}, limit, func(_ string, rows []codexEvidenceRow, _ []string) error {
		for _, row := range rows {
			if prev, ok := before[row.Key]; !ok {
				delta.imported++
			} else if prev != codexEvidenceHash("ledger", usageEventValues(events[row.Key]), string(row.Raw)) {
				delta.updated++
			}
		}
		return nil
	})
}

// finishTxRows is the row target of one final settlement transaction. Tests
// lower it through withFinishTxRows to split the settlement into
// transactions whatever the clock does. It is package state, so those tests
// must not run in parallel with any scan. It must stay positive.
var finishTxRows = writeTxRows

// Digest swaps have their own savepoints and cannot be split across
// commits. Charge the terminal changes only once the transaction commits.
//
// A session is rebuilt at most once per transaction, however many digests
// touch it, and only if it was not already left matching its inputs by an
// earlier commit of this loop and no swap changed them since. A session whose
// span a later transaction changes again is rebuilt there once more: every
// commit must carry the aggregate of the keys it commits (architecture 3.3),
// so that rebuild cannot wait for a later transaction.
func (r *GuardianRound) finishDigests(ctx context.Context) error {
	s := r.service
	digests := slices.Sorted(maps.Keys(r.pending))
	// Sessions an earlier commit of this loop left matching their inputs.
	// Every transaction first verifies that the serving revision, which
	// advances on any event, fact, source file or session change, is still
	// the one this loop committed. Such a session therefore still matches
	// until a swap here changes its span inputs; a facts-only rewrite that
	// keeps whether each event counts does not.
	fresh := make(map[string]bool)
	for len(digests) > 0 {
		tx, release, err := beginSourcePublication(ctx, s.Store.DB)
		if err != nil {
			return err
		}
		err = r.checkHead(ctx, tx)
		if err == nil {
			err = r.verifyRevision(ctx, tx)
		}
		delta := guardianDelta{spans: newCodexSessionSpans(fresh)}
		started := time.Now()
		for n := 0; err == nil && len(digests) > 0 && n < finishTxRows; n++ {
			err = r.settle(ctx, tx, digests[0], nil, &delta)
			digests = digests[1:]
			if ingest.IsSourceReadError(err) {
				r.issue(err)
				delta.pending = true
				err = nil
			}
			// The rebuild below scans every event of each due session, so it
			// counts as rows against the same target. A digest's keys never
			// split across commits, so the transaction that first settles a
			// large session ends with it and carries its rebuild alone.
			var rebuild int
			if err == nil {
				rebuild, err = delta.spans.price(ctx, tx)
			}
			if delta.imported+delta.updated+rebuild >= finishTxRows || time.Since(started) >= writeTxTime {
				break
			}
		}
		if err == nil {
			// The digests' summaries commit with them, once per session.
			err = rebuildSessions(ctx, tx, delta.spans.due())
		}
		if err == nil {
			err = r.commit(ctx, tx)
		}
		release()
		if err != nil {
			return err
		}
		for key := range delta.spans.touched {
			fresh[key] = true
		}
		r.results["imported"] += delta.imported
		r.results["updated"] += delta.updated
		r.results["replaced"] += delta.updated
		r.incomplete = r.incomplete || delta.pending
	}
	return nil
}

func (r *GuardianRound) supplements(ctx context.Context) error {
	s := r.service
	var commits []codexProofCommit
	for path, src := range r.plan.sources {
		c, ok := r.accepted[path]
		if !ok || r.failed[path] {
			src.current = false
			continue
		}
		if src.checkpoint != c.checkpoint || len(c.digests) > 0 {
			commits = append(commits, c)
		}
	}
	writer := usageWriter{s: s, ctx: ctx, round: r}
	defer writer.abort()
	err := r.plan.prepareSupplements(ctx, s, commits, r.failures, func(p *preparedSource) error {
		_, err := writer.write(p, false)
		return err
	})
	if err != nil {
		if !ingest.IsSourceReadError(err) {
			return err
		}
		r.issue(err)
	}
	maps.Copy(r.pending, r.plan.pending)
	// A later batch can withdraw the only prospective peer. In that
	// case no supplement is due and ordinary reuse can now cover it.
	var reuse []InventoryEntry
	for path := range r.deferred {
		if !r.failed[path] {
			delete(r.deferred, path)
			reuse = append(reuse, r.entries[path])
		}
	}
	return r.reuse(ctx, s, reuse)
}

func guardianRange(entry InventoryEntry, start, end int64, digest string) (ingest.RangeProof, error) {
	p := ingest.RangeProof{Generation: entry.source(), Start: start, End: end}
	if len(digest) != hex.EncodedLen(sha256.Size) {
		return p, ingest.ErrSourceChanged
	}
	if _, err := hex.Decode(p.Digest[:], []byte(digest)); err != nil {
		return p, ingest.ErrSourceChanged
	}
	return p, nil
}

func (r *GuardianRound) validateCapture(ctx context.Context, entry InventoryEntry, cp usageCheckpoint) error {
	return r.service.validateGuardianCapture(ctx, entry, cp, &r.plan.sources[entry.Path].ranges)
}

// Reuse covers only committed records. A partial line starts at the
// cursor and belongs to the next capture, even after its newline arrives.
func guardianAnchor(entry InventoryEntry, cp usageCheckpoint) (ingest.RangeProof, error) {
	anchor, _, partial := ingest.UnpackPrefix(cp.hash)
	if cp.cursor < 0 || cp.cursor > entry.Size || partial != (cp.cursor < entry.Size) {
		return ingest.RangeProof{}, ingest.ErrSourceChanged
	}
	return guardianRange(entry, max(0, cp.cursor-4096), cp.cursor, anchor)
}

func guardianGrowth(src ingest.Source, info os.FileInfo) bool {
	identity, _, stable := ingest.FileGeneration(info)
	return !src.Compressed() && src.Stable && stable && identity == src.Identity && info.Size() > src.Size
}

// A plain rollout may keep growing between inventory, supplementation and
// settlement. Rebinding a range never advances the accepted cursor.
func (s *Service) validateGuardianCapture(ctx context.Context, entry InventoryEntry, cp usageCheckpoint, ranges *[]ingest.RangeProof) error {
	src := entry.source()
	if src.Compressed() {
		return ingest.Validate(src)
	}
	info, err := s.stat(entry.Path)
	if err != nil {
		return err
	}
	if ingest.SameGeneration(src, info) {
		return nil
	}
	if !guardianGrowth(src, info) {
		return ingest.ErrSourceChanged
	}
	if len(*ranges) == 0 {
		bound, err := guardianAnchor(entry, cp)
		if err != nil {
			return err
		}
		*ranges = []ingest.RangeProof{bound}
	}
	for i, bound := range *ranges {
		if ingest.SameGeneration(bound.Generation, info) {
			continue
		}
		if !guardianGrowth(bound.Generation, info) {
			return ingest.ErrSourceChanged
		}
		next, err := bound.Reprove(ctx)
		if err != nil {
			return err
		}
		if next.Generation.Size < info.Size() || !next.Current() {
			return ingest.ErrSourceChanged
		}
		(*ranges)[i] = next
	}
	return nil
}

func (r *GuardianRound) verifySources(ctx context.Context) error {
	if err := r.verifyRevision(ctx, r.service.Store.DB); err != nil {
		return err
	}
	// Older checkpoints may lack a thread identity. Resolve it before
	// settlement so a late OTel retraction cannot invalidate a completed
	// inventory. Only this one previously unassessed field may advance.
	var assessed bool
	if r.service.CoverageInventoryID != "" {
		var err error
		assessed, err = r.service.PrepareSourceIdentities(ctx)
		if err != nil && !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
			return err
		}
		if err != nil {
			r.incomplete = true
		}
		if assessed {
			r.revision, err = guardianRevision(ctx, r.service.Store.DB)
			if err != nil {
				return err
			}
		}
	}
	if err := r.checkHead(ctx, r.service.Store.DB); err != nil {
		return err
	}
	for path, entry := range r.entries {
		if r.failed[path] {
			continue
		}
		receipt, ok := r.accepted[path]
		if !ok {
			return ingest.ErrPlanIncomplete
		}
		if entry.Client != "codex" {
			continue
		}
		current, err := loadUsageCheckpoint(ctx, r.service.Store.DB, path)
		if err != nil {
			return err
		}
		if assessed && !receipt.checkpoint.thread.Valid && current.thread.Valid {
			receipt.checkpoint.thread = current.thread
			r.accepted[path] = receipt
		}
		if current != receipt.checkpoint || r.validateCapture(ctx, entry, receipt.checkpoint) != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			err = ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
			r.failures.Remember(entry.source(), err, r.service.Home, false)
			r.issue(err)
		}
	}
	return nil
}

// Pending reports an incomplete relationship separately from a fully
// evaluated disagreement, which is not a source failure.
func (r *GuardianRound) Pending() bool { return r.incomplete }

// FinalizeInventory runs exactly once even with no accepted sources. The
// returned source errors include any failures during late supplementation.
func (r *GuardianRound) FinalizeInventory(ctx context.Context) (map[string]int, error) {
	return r.finish(ctx, false)
}

func (r *GuardianRound) finish(ctx context.Context, rebuildFailed bool) (map[string]int, error) {
	if r.finalized || len(r.visited) != len(r.entries) {
		return nil, ingest.ErrPlanIncomplete
	}
	r.finalized = true
	s := r.service
	if err := r.retainRemoved(ctx, r.inventory.Removed); err != nil {
		return nil, err
	}
	if err := r.verifySources(ctx); err != nil {
		return r.results, err
	}
	if err := r.supplements(ctx); err != nil {
		return r.results, err
	}
	if err := r.finishDigests(ctx); err != nil {
		return r.results, err
	}
	if err := r.verifyRevision(ctx, s.Store.DB); err != nil {
		return r.results, err
	}
	if s.Failures == nil {
		if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, r.failures, r.inventory.sources()); err != nil {
			return r.results, err
		}
	}
	retry := ingest.NeedsRetry(r.issues)
	// Native replacements have been settled by digest. Only the ordinary
	// hidden-source retry and tombstone transfer remain. A scan hands them
	// off even while a source needs a retry: an unreadable copy holds back
	// only its own session, so visible copies are not reopened every round.
	// Rebuild keeps its rule of finishing only after every source succeeded.
	if !rebuildFailed && (r.rebuildWarnings == nil || !retry) && (r.inventory.PendingMissing || len(r.inventory.Removed) > 0) {
		if err := s.finishMissingTransfers(ctx, r.inventory); err != nil {
			return r.results, err
		}
	}
	if !rebuildFailed && !retry {
		if !r.incomplete || r.issues != nil {
			if err := s.Store.SetSetting(ctx, "watch.fingerprint.usage", r.inventory.Fingerprint); err != nil {
				return r.results, err
			}
		}
	}
	return r.results, r.issues
}

func (s *Service) Scan(ctx context.Context) (map[string]int, error) {
	if s.Progress != nil {
		s.Progress.Start()
		defer s.Progress.Stop()
	}
	inv, err := s.Inventory(ctx)
	if err != nil {
		return nil, err
	}
	return s.ScanInventory(ctx, inv)
}

func (s *Service) ScanInventory(ctx context.Context, inv Inventory) (map[string]int, error) {
	r, err := s.BeginGuardianRound(ctx, inv)
	if err != nil {
		return nil, err
	}
	if err = r.ScanBatch(ctx, s, inv); err != nil && !ingest.IsSourceReadError(err) {
		return r.results, err
	}
	return r.FinalizeInventory(ctx)
}

func (r *GuardianRound) failRebuildSource(e InventoryEntry, cause error) {
	src := e.source()
	issue := ingest.SourceFailure(src, cause)
	r.failures.Remember(src, issue, r.service.Home, true)
	r.issue(issue)
	warning := "usage_source_rebuild_failed"
	if errors.Is(cause, errUsageSourceChanged) || errors.Is(cause, ingest.ErrSourceChanged) {
		warning = "usage_source_unstable"
	}
	r.rebuildWarnings[warning] = true
}

// Rebuild visits higher-priority paths first and keeps a failed
// owner's committed row. The next ordinary scan must retry a failed replay.
func (s *Service) Rebuild(ctx context.Context) (map[string]int, []string, error) {
	if s.Progress != nil {
		s.Progress.Start()
		defer s.Progress.Stop()
	}
	inv, err := s.Inventory(ctx)
	if err != nil {
		return nil, nil, err
	}
	r, err := s.BeginGuardianRound(ctx, inv)
	if err != nil {
		return nil, nil, err
	}
	if err = r.retainRemoved(ctx, inv.Removed); err != nil {
		return nil, nil, err
	}
	r.rebuildWarnings = map[string]bool{}
	if r.issues != nil {
		r.rebuildWarnings["usage_source_rebuild_failed"] = true
	}
	if s.Progress != nil {
		r.progress.Total = len(inv.Entries)
		s.Progress.Update(r.progress)
	}
	writer := usageWriter{s: s, ctx: ctx, round: r}
	defer writer.abort()
	for _, e := range slices.Backward(inv.Entries) {
		if err = ctx.Err(); err != nil {
			return nil, nil, err
		}
		r.visited[e.Path] = true
		p, readErr := s.prepareSourceForPlan(ctx, e, true, nil, codexReplayEvidence{}, r.plan)
		if readErr == nil {
			_, readErr = writer.write(p, false)
		}
		if readErr != nil {
			writer.abort()
			r.failRebuildSource(e, readErr)
		}
	}
	out, err := r.finish(ctx, len(r.rebuildWarnings) > 0)
	if ingest.IsSourceReadError(err) {
		if len(r.rebuildWarnings) == 0 {
			r.rebuildWarnings["usage_source_rebuild_failed"] = true
		}
		err = nil
	}
	return out, slices.Sorted(maps.Keys(r.rebuildWarnings)), err
}
