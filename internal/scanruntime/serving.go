package scanruntime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

// servingPublishAttempts bounds retries of one publication's generation conflict.
const servingPublishAttempts = 5

func (r *round) acceptDomainInventory(ctx context.Context, db *store.Store, sources []ingest.Source, databases *roundDatabases, sessions bool, at time.Time) error {
	var epoch int64
	var err error
	if sessions {
		epoch, err = db.SessionIndexEpoch(ctx)
	} else {
		var generation store.DerivedSnapshotGeneration
		generation, err = db.DerivedSnapshotGeneration(ctx)
		epoch = generation.Epoch
	}
	if err != nil {
		return err
	}
	domain := roundDomain(sessions)
	sources = r.formats().SourcesFor(domain, sources)
	marks := make([]store.InventorySource, 0, len(sources))
	for _, source := range sources {
		marks = append(marks, store.InventorySource{Path: source.Path, Identity: source.Identity, End: source.Size})
	}
	members, containers := databases.accepted(domain)
	if err := db.AcceptInventoryWithContainers(ctx, r.inventoryID, epoch, append(marks, members...), containers, at); err != nil {
		return err
	}
	return databases.invalidate(ctx, db, domain)
}

func roundDomain(sessions bool) ingest.Domain {
	if sessions {
		return ingest.DomainSession
	}
	return ingest.DomainUsage
}

// formats is the registry both paths plan with.
func (r *round) formats() *ingest.Registry {
	if r.registry != nil {
		return r.registry
	}
	return ingest.DefaultRegistry()
}

// A canceled round pauses both domains only after its readers and writers
// have joined. One absolute deadline leaves 500 ms for receipts and release.
func pauseCancelledInventories(cancelledAt time.Time, id string, stores ...*store.Store) {
	deadline := cancelledAt.Add(1500 * time.Millisecond)
	if !time.Now().Before(deadline) {
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	var wg sync.WaitGroup
	for _, db := range stores {
		if db == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A contested head is reclaimed under the next scan lock.
			_ = db.FinishInventory(ctx, id, "paused")
		}()
	}
	wg.Wait()
}

func finishDomainInventory(db *store.Store, id string, cause error) {
	finishFailedInventory(context.Background(), db, id, cause)
}

func finishFailedInventory(parent context.Context, db *store.Store, id string, cause error) {
	if parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	state := "failed"
	if errors.Is(cause, store.ErrTelemetrySourceIdentityPending) || ingest.IsSourceReadError(cause) {
		state = "partial"
	} else if errors.Is(cause, context.Canceled) {
		state = "paused"
	}
	_ = db.FinishInventory(ctx, id, state)
}

func finishAcceptedInventory(ctx context.Context, db *store.Store, id string, nativePartial bool) error {
	if nativePartial {
		return db.FinishInventory(ctx, id, "partial")
	}
	err := db.FinishInventory(ctx, id, "complete")
	if errors.Is(err, store.ErrCoverageIncomplete) {
		// A captured unfinished physical record keeps coverage partial without
		// changing the finite CLI obligation for complete records into failure.
		return db.FinishInventory(ctx, id, "partial")
	}
	return err
}

// finishUsageInventory finishes the core inventory of a completed usage scan.
// It first prepares the thread identity of sources stored before identities
// were recorded. While a Codex source with JSONL facts still has none, the
// inventory finishes partial: coverage is not reported complete, and OTel
// settlement, which the store defers for the same reason, cannot take this
// inventory as proof that a conversation has no JSONL. The next round retries.
func finishUsageInventory(ctx context.Context, core *store.Store, service *usage.Service, id string, nativePartial bool, inventories ...usage.Inventory) error {
	for _, inv := range inventories {
		ready, err := service.CheckClaudeHistory(ctx, inv)
		if err != nil {
			return err
		}
		nativePartial = nativePartial || !ready
	}
	nativePartial = nativePartial || len(service.HeldSources()) > 0
	if _, err := service.PrepareSourceIdentities(ctx); err != nil {
		_ = core.FinishInventory(ctx, id, "partial")
		return err
	}
	ready, err := core.TelemetrySourceIdentityReady(ctx)
	if err != nil {
		return err
	}
	if !ready {
		if err := core.FinishInventory(ctx, id, "partial"); err != nil {
			return err
		}
		return store.ErrTelemetrySourceIdentityPending
	}
	return finishAcceptedInventory(ctx, core, id, nativePartial)
}

// Native reducers share a discovery generation. Identify their failures by the
// accepted path, including publish-time errors carrying only a path.
type nativeInventoryPaths map[string]bool

func acceptedNativePaths(sources []ingest.Source) nativeInventoryPaths {
	var paths nativeInventoryPaths
	for _, src := range sources {
		if src.Client == ingest.Antigravity {
			if paths == nil {
				paths = make(nativeInventoryPaths)
			}
			paths[src.Path] = true
		}
	}
	return paths
}

func (paths nativeInventoryPaths) failures(issues error) error {
	if len(paths) == 0 {
		return nil
	}
	var native error
	for _, failure := range ingest.SourceFailures(issues) {
		if paths[failure.Path] {
			native = errors.Join(native, failure)
		}
	}
	return native
}

// servingSettled reports whether today's full publication is already readable.
// Priority batches then buy nothing: their today-only publications neither
// replace that file nor bind in the App, so the round plans and publishes once.
func servingSettled(ctx context.Context, stateRoot, home string, now func() time.Time) bool {
	snapshot, err := (desktop.Service{StateRoot: stateRoot, Home: home, Now: now}).ReadServingSnapshot(ctx)
	return err == nil && snapshot.Header.SessionPrepared
}

// Date and mtime are priority hints, not filters or event-time coverage proof.
func servingRecent(now time.Time) func(ingest.Source) bool {
	local := now.In(time.Local)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	var days []string
	for day := start.UTC(); day.Before(end.UTC()); day = day.Add(24 * time.Hour) {
		days = append(days, "/"+day.Format("2006/01/02")+"/")
	}
	return func(source ingest.Source) bool {
		return source.ModifiedAt >= start.UnixNano() ||
			slices.ContainsFunc(days, func(day string) bool { return strings.Contains(source.Path, day) })
	}
}

const servingBatchSize = 64

func servingSourceBatches(sources []ingest.Source, now time.Time) [][]ingest.Source {
	recent := servingRecent(now)
	priority, history := []ingest.Source{}, []ingest.Source{}
	for _, source := range sources {
		if recent(source) {
			priority = append(priority, source)
		} else {
			history = append(history, source)
		}
	}
	batches := [][]ingest.Source{}
	for _, group := range [][]ingest.Source{priority, history} {
		for batch := range slices.Chunk(group, servingBatchSize) {
			batches = append(batches, batch)
		}
	}
	return batches
}

// planRound captures one plan per domain over the complete discovery. Both
// scan paths only slice it: no batch enumerates or classifies the inventory
// again. A domain without a store, or whose planning fails, leaves the other
// domain's plan usable.
func (r *round) planRound(ctx context.Context, sources []ingest.Source, core, sessions *store.Store, service *usage.Service) (plan *changeSet, usageErr, sessionErr error) {
	plan = &changeSet{captured: sources, live: map[ingest.Domain][]ingest.Source{}, sessionsPending: map[string][]ingest.ReplayCapture{}}
	if service != nil {
		usagePlan, err := planChanges(ctx, r.formats(), sources, r.home, service, nil, (*usage.SourcePlan).PromoteReplayGroup)
		if err == nil {
			plan.usage, plan.groups = usagePlan.usage, usagePlan.groups
			plan.live[ingest.DomainUsage] = usagePlan.live[ingest.DomainUsage]
			// Every scan of this service is now a slice of the plan. The
			// caller finalizes the complete inventory once.
			service.CoverageBatch = true
			err = r.planCompanions(ctx, plan, core)
		}
		usageErr = err
	}
	if sessions != nil {
		sessionPlan, err := planChanges(ctx, r.formats(), sources, r.home, nil, sessions.DB, nil)
		if err == nil {
			plan.sessions, plan.sessionsPending = sessionPlan.sessions, sessionPlan.sessionsPending
			plan.live[ingest.DomainSession] = sessionPlan.live[ingest.DomainSession]
		}
		sessionErr = err
	}
	return plan, usageErr, sessionErr
}

// companionSource answers for the sources whose write depends on another
// source's committed evidence. plan reports every dependent item and which
// ordinary evidence is committed; it is asked again after each body batch. The
// same answer at the write is admit, for every writer.
type companionSource struct {
	plan  func(ctx context.Context, core *store.Store, sources []ingest.Source) (companionPlan, error)
	admit usage.AdmissionFunc
}

// planCompanions registers the ordinary sources a dependent item still needs,
// and promotes the present ones to a full read. The requests are durable: a
// source this round cannot read keeps its request for the next one.
func (r *round) planCompanions(ctx context.Context, plan *changeSet, core *store.Store) error {
	if r.companions == nil {
		return nil
	}
	companions, err := r.companions.plan(ctx, core, plan.captured)
	if err != nil {
		return err
	}
	plan.companions = companions
	digest := sha256.New()
	for _, item := range companions.items {
		fmt.Fprintf(digest, "%q\n", []string{string(item.key.Client), item.key.Stored, item.target.session, item.generation, item.proof})
	}
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	sets, err := companions.registerPrerequisites(ctx, tx, hex.EncodeToString(digest.Sum(nil)))
	if err != nil {
		return err
	}
	if len(sets) == 0 {
		return nil
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	live := make(map[string]string, len(plan.live[ingest.DomainUsage]))
	for _, source := range plan.live[ingest.DomainUsage] {
		live[source.Path] = source.Client
	}
	for _, set := range sets {
		for _, key := range set.Members {
			if live[key.Stored] != string(key.Client) {
				continue
			}
			if _, err := plan.usage.PromoteReplay(ctx, key.Stored); err != nil {
				return err
			}
		}
	}
	return nil
}

// withheld reports a source whose usage its dependencies do not release yet,
// also one whose bytes are unchanged but whose evidence is about to be judged
// again. It is neither read nor covered, and its checkpoint stays.
func (c *changeSet) withheld(path string) bool {
	if c.usage == nil {
		return false
	}
	return c.usage.NeedsBody(path) && !c.companions.admitted(path) ||
		slices.ContainsFunc(c.companions.items, func(item companionItem) bool {
			return item.key.Stored == path && item.state == companionUnread && !c.companions.ready(item)
		})
}

// dependent reports a source with an item that other sources' evidence settles.
func (c *changeSet) dependent(path string) bool {
	return slices.ContainsFunc(c.companions.items, func(item companionItem) bool { return item.key.Stored == path })
}

func sourcePaths(sources []ingest.Source) []string {
	paths := make([]string, len(sources))
	for i, source := range sources {
		paths[i] = source.Path
	}
	return paths
}

// servingStep is one batch of a serving round: sources to read, or unchanged
// sources whose coverage is only confirmed. A dependent source can take part
// twice, first with its session and later with its usage.
type servingStep struct {
	sources  []ingest.Source
	body     []bodyWork
	priority bool
	// usage and sessions are the sources that this step settles in each domain.
	usage, sessions []ingest.Source
}

// servingQueue slices a round's plan. Dates only order what the plan releases:
// evidence that today's dependent sources wait for comes first, then today,
// then history. Each domain gets a source once.
type servingQueue struct {
	plan *changeSet
	now  time.Time
	// indexed sources were handed to the session domain, settled ones to usage.
	indexed, settled map[string]bool
	recentConfirmed  bool
}

func newServingQueue(plan *changeSet, now time.Time) *servingQueue {
	return &servingQueue{plan: plan, now: now, indexed: map[string]bool{}, settled: map[string]bool{}}
}

// take hands out the step's sources to the domains that still wait for them.
// An unchanged dependent source is not confirmed while ordinary sources are
// still to be read: their evidence may ask for its body.
func (q *servingQueue) take(step servingStep) servingStep {
	evidence := slices.ContainsFunc(q.due(), func(work bodyWork) bool { return work.usage && !q.plan.dependent(work.source.Path) })
	for _, source := range step.sources {
		if !q.indexed[source.Path] {
			q.indexed[source.Path] = true
			step.sessions = append(step.sessions, source)
		}
		if q.plan.withheld(source.Path) || evidence && q.plan.dependent(source.Path) && !q.plan.usage.NeedsBody(source.Path) {
			continue
		}
		q.settled[source.Path] = true
		step.usage = append(step.usage, source)
	}
	return step
}

// waiting counts the sources whose usage no step has settled.
func (q *servingQueue) waiting() int {
	count := 0
	for _, source := range q.plan.captured {
		if !q.settled[source.Path] && q.plan.withheld(source.Path) {
			count++
		}
	}
	return count
}

// withheldFailure keeps the watch fingerprint from recording an inventory whose
// dependent sources still wait. It is never a public issue.
func (q *servingQueue) withheldFailure() error {
	var failure error
	for _, source := range q.plan.captured {
		if !q.settled[source.Path] && q.plan.withheld(source.Path) {
			failure = errors.Join(failure, ingest.SourceFailure(source, ingest.ErrSourceChanged))
		}
	}
	return failure
}

// due lists the released body work that no step has taken.
func (q *servingQueue) due() []bodyWork {
	due := q.plan.bodies()
	for i := range due {
		due[i].usage = due[i].usage && !q.settled[due[i].source.Path]
		due[i].session = due[i].session && !q.indexed[due[i].source.Path]
	}
	return slices.DeleteFunc(due, func(work bodyWork) bool { return !work.usage && !work.session })
}

// steps counts what is left to hand out as the plan stands.
func (q *servingQueue) steps() int {
	rest := *q
	rest.indexed, rest.settled = maps.Clone(q.indexed), maps.Clone(q.settled)
	count := 0
	for {
		if _, ok := rest.next(); !ok {
			return count
		}
		count++
	}
}

// companionsDue reports a dependent source whose turn comes next. Usage that
// waits for its takeover is not published before.
func (q *servingQueue) companionsDue() bool {
	return !q.plan.companions.settled() && slices.ContainsFunc(q.due(), func(work bodyWork) bool {
		return q.plan.dependent(work.source.Path)
	})
}

func (q *servingQueue) next() (servingStep, bool) {
	due := q.due()
	recent := servingRecent(q.now)
	needed := q.neededToday(recent)
	bySource := make(map[string]bodyWork, len(due))
	var first, rest []ingest.Source
	for _, work := range due {
		bySource[work.source.Path] = work
		if needed[work.source.Path] {
			first = append(first, work.source)
		} else {
			rest = append(rest, work.source)
		}
	}
	batches := slices.Collect(slices.Chunk(first, servingBatchSize))
	batches = append(batches, servingSourceBatches(rest, q.now)...)
	if q.plan.usage != nil && len(batches) > 1 {
		batches = orderClaudePrerequisites(q.plan.usage, batches)
	}
	priority := len(first) > 0 || len(batches) > 0 && recent(batches[0][0])
	if !priority && !q.recentConfirmed {
		q.recentConfirmed = true
		if unchanged := q.reusable(func(source ingest.Source) bool {
			return len(batches) == 0 || recent(source) && !q.plan.dependent(source.Path)
		}); len(unchanged) > 0 {
			return q.take(servingStep{sources: unchanged}), true
		}
	}
	if len(batches) == 0 {
		unchanged := q.reusable(func(ingest.Source) bool { return true })
		return q.take(servingStep{sources: unchanged}), len(unchanged) > 0
	}
	step := servingStep{sources: batches[0], priority: priority}
	for _, source := range step.sources {
		step.body = append(step.body, bySource[source.Path])
	}
	return q.take(step), true
}

// reusable are the sources without body work that a domain still waits for. A
// withheld source only has its session confirmed.
func (q *servingQueue) reusable(selected func(ingest.Source) bool) []ingest.Source {
	work := make(map[string]bool)
	for _, item := range q.due() {
		work[item.source.Path] = true
	}
	var sources []ingest.Source
	for _, source := range q.plan.captured {
		open := !q.indexed[source.Path] || !q.settled[source.Path] && !q.plan.withheld(source.Path)
		if open && !work[source.Path] && selected(source) {
			sources = append(sources, source)
		}
	}
	return sources
}

// neededToday are the sources that a dependent item of today waits for.
func (q *servingQueue) neededToday(recent func(ingest.Source) bool) map[string]bool {
	needed := map[string]bool{}
	if q.plan.companions.settled() {
		return needed
	}
	today := map[string]bool{}
	for _, source := range q.plan.captured {
		today[source.Path] = recent(source)
	}
	for _, item := range q.plan.companions.items {
		if item.state != companionUnread || !today[item.key.Stored] {
			continue
		}
		for key, index := range q.plan.companions.ordinary {
			if index.blocks(item.target, key) {
				needed[key.Stored] = true
			}
		}
	}
	return needed
}

func (r *round) desktopService(stateRoot string) desktop.Service {
	vault := r.servingVault
	if vault == nil {
		vault = credentialvault.New(stateRoot, platform.MachineIdentity)
	}
	return desktop.Service{StateRoot: stateRoot, Home: r.home, Now: r.cacheNow, Vault: vault}
}

func domainStage(step string, sessions bool) string {
	if sessions {
		return step + " sessions"
	}
	return step + " core"
}

// recordFailure keeps the stage and a structured description of a failure
// of domain ("usage", "session" or both) in the worker's private log under
// this round's id. The public result carries only the classified code.
func (r *round) recordFailure(domain string, err error) {
	if r.diagnostics != nil {
		_ = r.diagnostics.record(r.id, r.inventoryID, domain, err)
	}
}

// closingSessionScan runs the round's full session scan over its accepted
// inventory under a sealed session plan, as each batch does. A source
// appended after capture is then bounded at its captured range, or fails
// locally when that range cannot be proven, and its suffix is left to the
// next round instead of moving the cursor past the accepted inventory.
func (r *round) closingSessionScan(ctx context.Context, sessions *store.Store, sources []ingest.Source, failures *ingest.FailureCache) error {
	sources = r.formats().SourcesFor(ingest.DomainSession, sources)
	coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true, AntigravityMetrics: r.metrics})
	defer coordinator.Close()
	// Usage finished its inventory before this scan and reads nothing here.
	if err := coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
		return err
	}
	coordinator.ConsumerDone(ingest.ConsumerUsage)
	if err := session.PlanForCoordinator(ctx, sessions.DB, r.home, sources, coordinator); err != nil {
		return err
	}
	coordinator.Start(ctx)
	defer coordinator.ConsumerDone(ingest.ConsumerSession)
	_, err := session.ScanWithOptions(ctx, sessions.DB, r.home, session.ScanOptions{
		PreparedSources: sources, Coordinator: coordinator, CoverageInventoryID: r.inventoryID,
		Failures: failures, ProofRound: r.proofs, Metrics: r.metrics, Registry: r.formats(),
	})
	return err
}

func (r *round) failUsage(err error, duration int64) {
	r.usageErr = err
	r.recordFailure("usage", err)
	r.setUsage(failedUsage(err, duration))
}

func (r *round) failSession(err error, duration int64) {
	r.recordFailure("session", err)
	r.setSession(failedSession(err, duration))
}

// Each consumer reports local counts against disjoint batches of one accepted
// inventory. One writer updates each domain until both batch goroutines join.
type servingDomainProgress struct {
	publish func(DomainProgress)
	base    DomainProgress
	current DomainProgress
}

func (p *servingDomainProgress) update(processed, skipped int) {
	p.current = p.base
	p.current.Committed += processed - skipped
	p.current.Skipped += skipped
	p.publish(p.current)
}

// settle counts a member that no scan of the domain reports.
func (p *servingDomainProgress) settle(committed bool) {
	if committed {
		p.current.Committed++
	} else {
		p.current.Skipped++
	}
	p.base = p.current
	p.publish(p.current)
}

// finishBatch settles a batch that adds size sources to the domain's count.
func (p *servingDomainProgress) finishBatch(size int) {
	// Recoverable reads settle a source without claiming a commit. Session
	// progress already reports those as skips. Usage may leave them uncounted.
	handled := (p.current.Committed - p.base.Committed) + (p.current.Skipped - p.base.Skipped)
	if handled < size {
		p.current.Skipped += size - handled
		p.publish(p.current)
	}
	p.base = p.current
}

// domainProgress counts towards what each domain's inventory accepted: the
// files that the domain serves and the members of the captured containers.
func (r *round) domainProgress(sources []ingest.Source, databases *roundDatabases) (usageProgress, sessionProgress servingDomainProgress) {
	start := func(domain ingest.Domain) servingDomainProgress {
		members, _ := databases.accepted(domain)
		total := len(r.formats().SourcesFor(domain, sources)) + len(members)
		progress := DomainProgress{State: "processing", Total: &total}
		return servingDomainProgress{base: progress, current: progress, publish: func(p DomainProgress) { r.setDomainProgress(domain == ingest.DomainUsage, p) }}
	}
	return start(ingest.DomainUsage), start(ingest.DomainSession)
}

// startServingProgress shows both domains before their first batch.
func (s *servingScan) startServingProgress(sources []ingest.Source, databases *roundDatabases) {
	s.usageProgress, s.sessionProgress = s.domainProgress(sources, databases)
	s.memberProgress = map[ingest.Domain]*servingDomainProgress{ingest.DomainUsage: &s.usageProgress, ingest.DomainSession: &s.sessionProgress}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress.Stage = "importing"
	s.progress.Usage, s.progress.Session = s.usageProgress.base, s.sessionProgress.base
	s.progressSeq++
	s.progress.Sequence = s.progressSeq
}

// usageService is the one service of a round, so that a source held by any of
// its scans keeps the round's watch fingerprint back.
func (r *round) usageService(core *store.Store, progress *servingDomainProgress) *usage.Service {
	service := usage.New(core, r.home)
	service.Failures, service.ProofRound = r.usageFailures, r.proofs
	service.CoverageInventoryID, service.Metrics = r.inventoryID, r.metrics
	service.Progress = usageRoundProgress{round: r, serving: progress}
	if r.companions != nil {
		service.Admission = r.companions.admit
	}
	if r.native != nil {
		service.WatchParts = map[string]string{usage.AntigravityWatchFingerprint: *r.native}
	}
	return service
}

func (r *round) sessionOptions(plan *changeSet, sources []ingest.Source, coordinator *ingest.Coordinator) session.ScanOptions {
	return session.ScanOptions{
		PreparedSources: sources, Coordinator: coordinator, CoverageInventoryID: r.inventoryID,
		UnreadablePaths: plan.sessions.UnreadablePaths, Failures: r.sessionFailures, ProofRound: r.proofs,
		Metrics: r.metrics, Replays: plan.sessionsPending, Registry: r.formats(),
	}
}

// usagePaths are the paths of the sources that the usage domain serves.
func (r *round) usagePaths(sources []ingest.Source) []string {
	return sourcePaths(r.formats().SourcesFor(ingest.DomainUsage, sources))
}

// skipUsageExcept releases the sources that members leaves out, before the
// usage plan is sealed.
func skipUsageExcept(coordinator *ingest.Coordinator, sources []ingest.Source, members []string) {
	planned := make(map[string]bool, len(members))
	for _, path := range members {
		planned[path] = true
	}
	for _, source := range sources {
		if !planned[source.Path] {
			coordinator.Skip(source.Path, ingest.ConsumerUsage)
		}
	}
}

// servingScan is what the steps of one serving round share.
type servingScan struct {
	*round
	plan                           *changeSet
	service                        *usage.Service
	sessions                       *store.Store
	rereads                        *session.RereadRound
	usageProgress, sessionProgress servingDomainProgress
	removalsDone                   bool
	changes                        map[string]int
	scan                           session.ScanResult
	usageIssues, sessionIssues     error
}

func (s *servingScan) countUsage(changes map[string]int) {
	for key, value := range changes {
		if key != "files" {
			s.changes[key] += value
		}
	}
}

// usageChanges counts what the round's scans changed in the counted usage.
func (s *servingScan) usageChanges() int {
	return s.changes["imported"] + s.changes["updated"] + s.changes["removed"] + s.changes["replaced"] + s.changes["source_resets"]
}

// run commits one step in both domains. Only a step with body work opens a
// shared reader; the others confirm coverage of what the plan proved unchanged.
func (s *servingScan) run(ctx context.Context, step servingStep, stage func(string) string) error {
	members := s.usagePaths(step.usage)
	indexed := s.formats().SourcesFor(ingest.DomainSession, step.sessions)
	first := !s.removalsDone
	s.removalsDone = true
	var coordinator *ingest.Coordinator
	var inventory usage.Inventory
	var sessionCurrent bool
	var err error
	if len(step.body) == 0 {
		s.metrics.RecordBatch(ingest.BatchConfirmation)
		inventory, err = s.plan.usage.Batch(members, first)
		if err != nil {
			return withStage(stage("plan_usage"), err)
		}
	} else {
		kind := ingest.BatchBody
		if step.priority {
			kind = ingest.BatchPriorityBody
		}
		s.metrics.RecordBatch(kind)
		coordinator = bodyCoordinator(step.body, ingest.Options{Metrics: s.metrics})
		defer coordinator.Close()
		skipUsageExcept(coordinator, step.sources, members)
		inventory, err = s.plan.usage.PlanForCoordinator(ctx, coordinator, members, first)
		if err != nil {
			return withStage(stage("plan_usage"), err)
		}
		sessionCurrent, err = planSessionScan(ctx, s.plan, s.sessions, s.home, indexed, coordinator)
		if err != nil {
			return withStage(stage("plan_session"), err)
		}
		coordinator.Start(ctx)
	}
	s.service.Coordinator = coordinator
	done := func(consumer string) {
		if coordinator != nil {
			coordinator.ConsumerDone(consumer)
		}
	}
	catchup := s.planNativeCatchup(step.sources, inventory, sessionCurrent)
	var usageErr, sessionErr error
	var changes map[string]int
	var scan session.ScanResult
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		defer done(ingest.ConsumerUsage)
		defer perftrace.Span(perftrace.ScanUsage)()
		if first || len(members) > 0 {
			changes, usageErr = catchup.scanUsage(ctx, s.service, inventory)
		}
	}()
	go func() {
		defer wait.Done()
		defer done(ingest.ConsumerSession)
		defer perftrace.Span(perftrace.ScanSession)()
		if len(indexed) > 0 {
			options := s.sessionOptions(s.plan, indexed, coordinator)
			options.Batch, options.RereadRound = true, s.rereads
			options.Progress = sessionRoundProgress{round: s.round, serving: &s.sessionProgress}
			scan, sessionErr = session.ScanWithOptions(ctx, s.sessions.DB, s.home, options)
		}
		catchup.sessionFinished()
	}()
	wait.Wait()
	s.service.Coordinator = nil
	if ingest.IsSourceReadError(usageErr) {
		s.usageIssues, usageErr = errors.Join(s.usageIssues, usageErr), nil
	}
	if ingest.IsSourceReadError(sessionErr) {
		s.sessionIssues, sessionErr = errors.Join(s.sessionIssues, sessionErr), nil
	}
	if usageErr != nil {
		if sessionErr != nil {
			// The public outcome keeps the usage error; the session error
			// of the same batch is kept only in the private log.
			s.recordFailure("session", withStage(stage("scan_session"), sessionErr))
		}
		return withStage(stage("scan_usage"), usageErr)
	}
	if sessionErr != nil {
		return withStage(stage("scan_session"), sessionErr)
	}
	s.usageProgress.finishBatch(len(members))
	s.sessionProgress.finishBatch(len(indexed))
	s.countUsage(changes)
	s.scan.Sources += scan.Sources
	s.scan.Documents += scan.Documents
	s.scan.Skipped += scan.Skipped
	return nil
}

// The caller owns the scan lock and both stores, and has sealed the accepted
// inventory.
func (r *round) executeServingDiscovered(ctx context.Context, stateRoot string, started time.Time, sources []ingest.Source, core, sessions *store.Store, cleanup *nativeCleanup) {
	fail := func(err error) {
		r.recordFailure("usage,session", err)
		r.setUsage(failedUsage(err, time.Since(started).Milliseconds()))
		r.setSession(failedSession(err, time.Since(started).Milliseconds()))
	}
	abort := func(err error) {
		finishFailedInventory(ctx, core, r.inventoryID, err)
		finishFailedInventory(ctx, sessions, r.inventoryID, err)
		fail(err)
	}
	accepted := false
	for _, db := range []*store.Store{core, sessions} {
		exists, err := db.AbandonScanInventories(ctx, r.id)
		if err != nil {
			fail(withStage("abandon_round_inventories", err))
			return
		}
		accepted = accepted || exists
	}
	r.inventoryID = roundInventoryID(r.id, accepted)
	databases, err := r.captureDatabases(ctx, core, sessions)
	if err != nil {
		fail(withStage("capture_databases", err))
		return
	}
	defer databases.close()
	r.evidence = databases.evidence(core, sessions)
	for _, domain := range []struct {
		db      *store.Store
		session bool
	}{{core, false}, {sessions, true}} {
		if err := r.acceptDomainInventory(ctx, domain.db, sources, databases, domain.session, started); err != nil {
			fail(withStage(domainStage("accept_inventory", domain.session), err))
			return
		}
	}
	scan := &servingScan{round: r, sessions: sessions, changes: map[string]int{"files": len(sources)}}
	scan.service = r.usageService(core, &scan.usageProgress)
	plan, usagePlanErr, sessionPlanErr := r.planRound(ctx, sources, core, sessions, scan.service)
	if err := errors.Join(withStage("plan_usage", usagePlanErr), withStage("plan_session", sessionPlanErr)); err != nil {
		abort(err)
		return
	}
	scan.plan = plan
	now := time.Now()
	if r.cacheNow != nil {
		now = r.cacheNow()
	}
	queue := newServingQueue(plan, now)
	metadataOnly := false
	if len(sources) > 0 && len(plan.bodies()) == 0 && len(plan.usage.Inventory.Removed) == 0 && plan.companions.complete() && databases.empty() {
		// The complete set also proves that nothing was removed.
		unchanged, checkErr := session.PreparedSourcesUnchanged(ctx, sessions.DB, r.home, plan.live[ingest.DomainSession])
		if checkErr != nil && !ingest.IsSourceReadError(checkErr) {
			abort(withStage("unchanged_check", checkErr))
			return
		}
		metadataOnly = unchanged
	}
	total := queue.steps()
	nativeBoundary := len(cleanup.paths) > 0
	if nativeBoundary && total > 0 && r.beforeServingBatch != nil && ctx.Err() == nil {
		r.beforeServingBatch(0)
	}
	if err := cleanup.resolve(ctx, r.home, core, sessions, r.proofs, &plan.usage.Inventory, r.metrics); err != nil {
		fail(withStage("native_cleanup", err))
		return
	}
	if len(cleanup.retry) != 0 {
		return
	}
	if err := scan.service.RegisterClaudeHistory(ctx, plan.usage.Inventory); err != nil {
		fail(withStage("register_claude_history", err))
		return
	}
	scan.scan = session.ScanResult{Documents: cleanup.documents, Removed: cleanup.removed}
	scan.startServingProgress(sources, databases)
	finishIngest := perftrace.Span(perftrace.IngestRead)
	if total > 1 {
		scan.rereads = session.NewRereadRound(sessions.DB, sources)
		defer scan.rereads.Close()
	}
	// due holds while something that today shows is not published yet, also
	// because an attempt failed.
	published, due := false, true
	files := r.work.begin()
	defer files()
	for index := 0; err == nil; index++ {
		step, ok := queue.next()
		if !ok {
			break
		}
		total = max(total, index+1)
		stage := func(step string) string { return fmt.Sprintf("batch %d of %d %s", index+1, total, step) }
		if err = withStage(stage("start"), ctx.Err()); err != nil {
			break
		}
		if r.beforeServingBatch != nil && (len(step.body) > 0 && index != 0 || index == 0 && !nativeBoundary && !cleanup.superseded) {
			r.beforeServingBatch(index)
		}
		if err = withStage(stage("start"), r.batchBoundary(ctx)); err != nil {
			break
		}
		shown := scan.usageChanges()
		if err = scan.run(ctx, step, stage); err != nil {
			break
		}
		due = due || step.priority && scan.usageChanges() != shown
		if len(step.body) > 0 {
			if err = withStage(stage("plan_companions"), r.planCompanions(ctx, plan, core)); err != nil {
				break
			}
		}
		metadataOnly = metadataOnly && scan.usageIssues == nil && scan.sessionIssues == nil && len(scan.service.HeldSources()) == 0
		ready, checkErr := scan.service.CheckClaudeHistory(ctx, plan.usage.Inventory)
		if checkErr != nil {
			err = withStage(stage("claude_history"), checkErr)
			break
		}
		if !ready {
			metadataOnly = false
			continue
		}
		if metadataOnly {
			if err = withStage(stage("finish_usage_inventory"), finishUsageInventory(ctx, core, scan.service, r.inventoryID, false, plan.usage.Inventory)); err == nil {
				err = withStage(stage("finish_session_inventory"), finishAcceptedInventory(ctx, sessions, r.inventoryID, false))
			}
			if err != nil {
				break
			}
		}
		// Publish after this safe commit checkpoint, before any history body is
		// admitted. Neither a global terminal nor worker exit is required.
		// History and a confirmation add nothing to today's publication, and
		// the final one has them.
		if !due || queue.companionsDue() {
			continue
		}
		finishBatchDerive := perftrace.Span(perftrace.ScanDerive)
		publishErr := r.publishServing(ctx, stateRoot, true)
		finishBatchDerive()
		if publishErr == nil {
			due = false
			if !published && databases.owed() {
				// A long import must not keep a database that already waited
				// for this round waiting for its end.
				err = withStage(stage("scan_databases"), databases.scan(ctx, core, sessions, true))
			}
			published = true
		}
	}
	if err == nil && !scan.removalsDone {
		// No step scanned, but removed sources still require
		// detach/reconciliation before coverage can become complete 0/0.
		var inventory usage.Inventory
		if inventory, err = plan.usage.Batch(nil, true); err == nil {
			var changes map[string]int
			changes, err = scan.service.ScanInventory(ctx, inventory)
			scan.countUsage(changes)
			if ingest.IsSourceReadError(err) {
				scan.usageIssues, err = errors.Join(scan.usageIssues, err), nil
			}
		}
		err = withStage("usage_removed_scan", err)
	}
	if err == nil {
		// What still waits for its evidence is skipped in this round.
		scan.usageProgress.finishBatch(queue.waiting())
	}
	// Only the batch writers share the plan. Final session maintenance may
	// commit from other connections and needs no reservation from the plan.
	scan.rereads.Close()
	if r.metrics != nil {
		finishIngest(append(r.metrics.Counts(), perftrace.Count{Key: "claude_dependency_body_bytes", Value: plan.usage.Inventory.ClaudeDependencyBodyBytes()})...)
	}
	usageHeld := len(scan.service.HeldSources()) > 0
	usageIssues, sessionIssues := scan.usageIssues, scan.sessionIssues
	if err == nil {
		finishFinalize := perftrace.Span(perftrace.ScanUsage)
		err = withStage("finalize_usage", scan.service.FinalizeInventory(ctx, plan.usage.Inventory, errors.Join(usageIssues, queue.withheldFailure())))
		finishFinalize()
	}
	if err == nil {
		finishSession := perftrace.Span(perftrace.ScanSession)
		if sessionIssues == nil {
			err = r.closingSessionScan(ctx, sessions, sources, r.sessionFailures)
			if ingest.IsSourceReadError(err) {
				sessionIssues, err = err, nil
			}
		} else {
			err = session.FinalizeInventoryWithRound(ctx, sessions.DB, r.home, plan.live[ingest.DomainSession], r.proofs, r.sessionFailures)
		}
		err = withStage("full_session_scan", err)
		finishSession()
	}
	nativePaths := acceptedNativePaths(sources)
	usageNative, sessionNative := nativePaths.failures(usageIssues), nativePaths.failures(sessionIssues)
	for _, domain := range []struct {
		db       *store.Store
		consumer string
		cache    *ingest.FailureCache
		issues   error
	}{
		{core, ingest.ConsumerUsage, r.usageFailures, errors.Join(usageIssues, sessionNative)},
		{sessions, ingest.ConsumerSession, r.sessionFailures, errors.Join(sessionIssues, usageNative)},
	} {
		if err == nil {
			err = withStage("save_source_failures", core.SaveSourceFailures(ctx, domain.consumer, domain.cache, sources))
		}
		if err == nil {
			err = withStage("mark_source_failures", domain.db.MarkInventorySourceFailures(ctx, r.inventoryID, domain.issues))
		}
	}
	files()
	if err == nil {
		err = withStage("scan_databases", databases.scan(ctx, core, sessions, false))
	}
	if err == nil {
		err = withStage("record_databases", databases.record(ctx, core))
	}
	if err == nil && !metadataOnly {
		if usageNative != nil || sessionNative != nil {
			err = withStage("finish_native_inventory", errors.Join(
				core.FinishInventory(ctx, r.inventoryID, "partial"),
				sessions.FinishInventory(ctx, r.inventoryID, "partial"),
			))
		} else {
			err = withStage("finish_usage_inventory", finishUsageInventory(ctx, core, scan.service, r.inventoryID, usageHeld || !plan.companions.complete() || databases.partial(ingest.DomainUsage), plan.usage.Inventory))
			if err == nil {
				err = withStage("finish_session_inventory", finishAcceptedInventory(ctx, sessions, r.inventoryID, databases.partial(ingest.DomainSession)))
			}
		}
	}
	if err == nil || errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		// Source identities were prepared when the usage inventory finished;
		// an unsettled pass left that inventory partial and retries next round.
		err = errors.Join(err, withStage("settle_and_classify", r.settleAndClassify(ctx, stateRoot, core, sessions, scan.service)))
	}
	if err != nil {
		abort(err)
		return
	}
	r.handOver(databases)
	usageIssues = errors.Join(usageIssues, databases.failures(ingest.DomainUsage))
	sessionIssues = errors.Join(sessionIssues, databases.failures(ingest.DomainSession))
	addDatabaseChanges(scan.changes, r.databaseChanges)
	r.setUsage(UsageResult{State: "completed", Changes: scan.changes, Issues: ingest.SourceIssues(usageIssues, r.home), DurationMS: time.Since(started).Milliseconds()})
	r.setSession(SessionResult{State: "completed", Scan: scan.scan, Issues: ingest.SourceIssues(sessionIssues, r.home), DurationMS: time.Since(started).Milliseconds()})
	r.setProgressStage("statistics")
	finishDerive := perftrace.Span(perftrace.ScanDerive)
	_ = r.desktopService(stateRoot).PublishDerivedSnapshotCache(ctx, desktop.WireVersion)
	r.publishFinalServing(ctx, stateRoot)
	finishDerive()
	perftrace.Mark(perftrace.ProjectionDone)
}

// settleAndClassify is shared by regular and bootstrap scan completion.
// Unfinished numerical ownership must not prevent classifying readable sessions.
func (r *round) settleAndClassify(ctx context.Context, stateRoot string, core, sessions *store.Store, service *usage.Service) error {
	_, settleErr := telemetry.SettleAndProject(ctx, core, sessions, time.Now(), service.PrepareSourceIdentities)
	if settleErr != nil && !errors.Is(settleErr, store.ErrTelemetrySourceIdentityPending) {
		return settleErr
	}
	summary, classifyErr := sessionorigin.Reconcile(ctx, core, sessions, sessionorigin.ReconcileOptions{StateRoot: stateRoot, Home: r.home})
	r.classified = summary
	return errors.Join(settleErr, classifyErr)
}

// publishFinalServing may be the round's only publication, and the App treats
// a bootstrap without one as a failed refresh.
func (r *round) publishFinalServing(ctx context.Context, stateRoot string) {
	_ = r.publishServing(ctx, stateRoot, false)
}

// publishServing retries a publication raced by an unrelated commit, such as
// the App's parallel quota probe. A failure leaves the last valid publication
// and what the round committed.
func (r *round) publishServing(ctx context.Context, stateRoot string, todayOnly bool) error {
	publish := r.publishFullServing
	if publish == nil || todayOnly {
		publish = func(ctx context.Context, stateRoot string) (desktop.ServingSnapshot, error) {
			return r.desktopService(stateRoot).PublishObservedSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}, todayOnly, r.evidence)
		}
	}
	err := error(nil)
	for range servingPublishAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		var publication desktop.ServingSnapshot
		publication, err = publish(ctx, stateRoot)
		if errors.Is(err, desktop.ErrServingChanged) {
			continue
		}
		if err == nil {
			r.setServingPublication(publication)
		}
		break
	}
	return err
}

// handOver freezes the per-request outcome before waking usage waiters.
// A failed source already has a domain issue shared by every request.
func (r *round) handOver(databases *roundDatabases) {
	if r.requests == nil || len(r.databases) == 0 {
		return
	}
	ids := r.requests.handOver(r.duty)
	if len(ids) == 0 || databases.empty() {
		return
	}
	var unmet error
	for _, d := range databases.items {
		if d.serves(ingest.DomainUsage) && d.source.pages != nil && d.failure == nil {
			unmet = errors.Join(unmet, d.source.readError(errSweepUnmet))
		}
	}
	if unmet == nil {
		return
	}
	issues := ingest.SourceIssues(unmet, r.home)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unmetIssues = make(map[string][]ingest.SourceIssue, len(ids))
	for _, id := range ids {
		r.unmetIssues[id] = issues
	}
}

// receiptResult is shared by domain waiters and whole-round journal writes.
// Keep the round's slices immutable for concurrent readers and replays.
func (r *round) receiptResult(id string, result Result) Result {
	r.mu.RLock()
	issues := r.unmetIssues[id]
	r.mu.RUnlock()
	for _, issue := range issues {
		if !slices.Contains(result.Usage.Issues, issue) {
			result.Usage.Issues = slices.Concat(result.Usage.Issues, []ingest.SourceIssue{issue})
		}
	}
	return result
}

// addUsageIssues adds to a usage result that is already set. Callers may hold
// the earlier issues, so these are not changed.
func (r *round) addUsageIssues(issues []ingest.SourceIssue) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.result.Usage.Issues = slices.Concat(r.result.Usage.Issues, issues)
}

func (r *round) setServingPublication(snapshot desktop.ServingSnapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.publication = &snapshot
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
}

// refreshed notes a rescan that joined an in-process round.
func (r *round) refreshed(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refreshID = id
}

func (r *round) registerOwner(id string, app bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !app {
		r.cliObligation = true
		return
	}
	if r.appOwners == nil {
		r.appOwners = map[string]int{}
	}
	r.appOwners[id]++
}

func (r *round) releaseAppOwner(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if count := r.appOwners[id]; count > 1 {
		r.appOwners[id]--
	} else {
		delete(r.appOwners, id)
	}
	r.pauseIfUnowned()
}

// Called with r.mu held, under the admission mutex.
func (r *round) pauseIfUnowned() {
	if len(r.appOwners) == 0 && !r.cliObligation && r.cancelWork != nil && !r.completed() {
		r.pausing = true
		r.cancelWork()
	}
}

func localServingRequest(ctx context.Context, stateRoot, home string, scope Scope, now func() time.Time, progress func(Progress), app bool, publication func(desktop.ServingSnapshot), refresh ...bool) (Result, error) {
	if !app && publication == nil {
		return localRequest(ctx, stateRoot, home, scope, now, progress, refresh...)
	}
	localRounds.Lock()
	r, start, err := selectLocalRoundLocked(stateRoot, home, scope, now, publication != nil)
	if err != nil {
		localRounds.Unlock()
		return Result{}, err
	}
	id := newID()
	r.registerOwner(id, app)
	if slices.Contains(refresh, true) {
		r.refreshed(id)
	}
	if start {
		launchLocalRoundLocked(stateRoot, r)
	}
	localRounds.Unlock()
	defer func() { localRounds.Lock(); defer localRounds.Unlock(); r.releaseAppOwner(id) }()
	last := ""
	return r.waitWithProgress(ctx, scope, func(value Progress) error {
		r.mu.RLock()
		latest := r.publication
		r.mu.RUnlock()
		if latest != nil && publication != nil && latest.Header.PublicationID != last {
			publication(*latest)
			last = latest.Header.PublicationID
		}
		if progress != nil {
			progress(value)
		}
		return nil
	})
}

// databaseSource is one container slot of a database client. It outlives a
// round, so that its schedule continues where the last round stopped.
type databaseSource struct {
	container ingest.Container
	// path names the database in the issues of a round. It is the slot's name
	// if empty.
	path    string
	adapter ingest.DatabaseAdapter
	// usageWrite and sessionWrite derive one member's change from a complete
	// read of it. A nil change means that the committed member still describes
	// the source. A client without session documents has no sessionWrite.
	usageWrite   func(ingest.Prepared, *usage.LogicalMember) (*usage.LogicalMemberWrite, error)
	sessionWrite func(ingest.Prepared, *store.SessionLogicalCursor) (*session.LogicalSessionWrite, error)
	// pages replaces whole-member commits with units of the two OpenCode axes.
	pages    historyPages
	current  currentProjection
	schedule databaseSchedule
	// grown reports commits after the capture, or with pages after the captured
	// session list was read: that may be several rounds ago, and no later
	// capture shows what the list lacks. They never widen the round.
	grown func(context.Context, ingest.ContainerCapture) (bool, error)
	// bind lends the adapter this round's handles and counters. A nil core
	// ends the loan before the round closes its stores.
	bind           func(*store.Store, *ingest.Registry, *ingest.Metrics, func(string) bool)
	recoveredSweep func() string
	// fingerprint is what ingest.OpenCodeFingerprint gave before the current
	// list was read. It is empty if an earlier process began to read that list.
	fingerprint func() string
}

// historyPages reads the history axis. Every call is one bounded read
// transaction on the client's database, which ends before the call returns.
type historyPages interface {
	// List stages a complete session list for the next capture.
	List(context.Context) error
	// Renew drops the staged list, so that the next capture reads a new one or
	// reports errDatabaseListPending. It is called only after the sweep of the
	// dropped list ended.
	Renew()
	// Sweep names the staged list that the capture enumerated. A name is never
	// empty and never used for another list, also not by another process: the
	// requests that wait for a list are bound to its name.
	Sweep(ingest.ContainerCapture) string
	Head(context.Context, ingest.LogicalMark) (historyHead, error)
	// Page reads at most rows records after a position, up to upper. An empty
	// upper lets the first page freeze its own.
	Page(ctx context.Context, mark ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error)
}

// historyHead is a member's head from one read. Digest is empty when no
// complete head could be read.
type historyHead struct {
	Digest, Upper, Resume string
	Restored              bool
}

// currentProjection finalizes the current axis. Read takes one read
// transaction, and commit runs after that transaction has ended.
//
// The round confirms the roster itself, before its first history write and
// before Pending. A commit refused with store.ErrCurrentConflict says that the
// session moved on: Read starts over with a new stage and view. An
// implementation that records an attempt which read no head must pass an empty
// one, since an earlier head says nothing about the view that failed.
type currentProjection interface {
	// Pending lists the members to finalize or to confirm as absent.
	Pending(context.Context, usage.LogicalRound) ([]string, error)
	Read(ctx context.Context, round usage.LogicalRound, member string) (commit func(context.Context) error, err error)
}

// errDatabaseListPending is a capture whose session list is still to be read.
// Reading it is a unit of work, so the round goes on without the container.
var errDatabaseListPending = errors.New("database session list is not staged")

const (
	// databaseReadLimit bounds one read transaction on a client database.
	databaseReadLimit = 15 * time.Second
	// databaseSlice is how long units run while something else waits. It is
	// checked between units and is no deadline.
	databaseSlice   = 10 * time.Second
	historyPageRows = 1000
	fruitlessUnits  = 3
	// exclusiveShare is the percentage of a view's time that this process must
	// have run for the view to count as exclusive.
	exclusiveShare   = 75
	databaseListUnit = "list"
	containerUnit    = "container"
	growthUnit       = "growth"
)

var databaseRetryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute}

type databaseRetry struct {
	failures int
	until    time.Time
	err      error
}

// databaseSchedule is what the next round needs to continue fairly.
type databaseSchedule struct {
	now         func() time.Time
	readContext func(context.Context) (context.Context, context.CancelFunc)
	// owed is set while a round left work that needs no retry delay.
	owed bool
	// restart is set when the committed sweep can no longer be continued, and
	// relisted from then on until a unit commits with the new list.
	restart, relisted bool
	// open is the frozen sweep that rounds are reading. closed is the last one
	// that ended: complete, failed, or on a database that is gone. renewed is
	// closed again once its list was dropped for a new one, and grown asks for
	// that without a request. No new list is read while a sweep is open.
	open, closed, renewed string
	grown                 bool

	currentTurn              bool
	lastHistory, lastCurrent string
	// heads belong to sweep. rows is a member's page size after a timeout.
	sweep   string
	heads   map[string]historyHead
	rows    map[string]int
	retries map[string]databaseRetry
	// refresh is the replay generation: the latest rescan that a sweep was read
	// for. It stays until another one, so that every member can tell whether it
	// had its attempt. listed is the latest one that a list was tried for.
	refresh, listed string
	// exclusive proves, while a current view is read and right after, that the
	// view had the round to itself. Without a proof there is none.
	exclusive func() bool
	// cpu is the processor time that this process used.
	cpu func() time.Duration
}

// replay starts the generation of a rescan. The delays of all members end
// once; what fails again for the same rescan waits like anything else.
func (s *databaseSchedule) replay(id string) {
	if id == "" || id == s.refresh {
		return
	}
	s.refresh = id
	for unit := range s.retries {
		if strings.HasPrefix(unit, historyUnit) || strings.HasPrefix(unit, currentUnit) {
			delete(s.retries, unit)
		}
	}
}

// relist ends the delay of a list that failed, once for each rescan.
func (s *databaseSchedule) relist(id string) {
	if id != "" && id != s.listed {
		s.listed = id
		delete(s.retries, databaseListUnit)
	}
}

func (s *databaseSchedule) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *databaseSchedule) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.readContext != nil {
		return s.readContext(ctx)
	}
	return context.WithTimeout(ctx, databaseReadLimit)
}

func (s *databaseSchedule) postpone(unit string, err error) {
	if s.retries == nil {
		s.retries = map[string]databaseRetry{}
	}
	retry := s.retries[unit]
	retry.until = s.clock().Add(databaseRetryDelays[min(retry.failures, len(databaseRetryDelays)-1)])
	retry.failures++
	retry.err = err
	s.retries[unit] = retry
}

func (s *databaseSchedule) ready(unit string) bool { return !s.clock().Before(s.retries[unit].until) }

// renews reports that the next capture needs a new list. closed is empty while
// a sweep is open.
func (s *databaseSchedule) renews(waited bool) bool {
	return s.closed != "" && s.renewed != s.closed && !s.restart && (waited || s.grown)
}

// end closes the open sweep.
func (s *databaseSchedule) end() {
	if s.open != "" {
		s.open, s.closed, s.renewed = "", s.open, ""
	}
}

// begin forgets the heads of another sweep.
func (s *databaseSchedule) begin(sweep string) {
	if s.sweep != sweep || s.heads == nil {
		s.sweep, s.heads, s.rows = sweep, map[string]historyHead{}, map[string]int{}
	}
}

// rotateBehind sorts keys so that the round starts behind the last one served.
func rotateBehind(keys []string, last string) []string {
	slices.Sort(keys)
	index, found := slices.BinarySearch(keys, last)
	if found {
		index++
	}
	return slices.Concat(keys[index:], keys[:index])
}

// databaseOutcome is what a round's databases left for a later round.
type databaseOutcome struct {
	// More asks for another round. RetryAt is set when all that is left waits
	// for a retry until then.
	More    bool
	RetryAt time.Time
	// Yielded is the reason a time slice ended early: "waiting" or "sources".
	Yielded string
}

func (o *databaseOutcome) add(other databaseOutcome) {
	switch {
	case !other.More:
	case !o.More:
		o.RetryAt = other.RetryAt
	case other.RetryAt.IsZero() || !o.RetryAt.IsZero() && other.RetryAt.Before(o.RetryAt):
		o.RetryAt = other.RetryAt
	}
	o.More = o.More || other.More
	if other.Yielded != "" {
		o.Yielded = other.Yielded
	}
}

// sweepRequests are the requests that wait for a history sweep. A round
// outside a worker has none.
type sweepRequests interface {
	// waiting reports a request that no frozen sweep is bound to yet.
	waiting() bool
	// refresh returns the latest accepted rescan that is bound to the sweep, or
	// that is not bound yet if it is empty. "" is none: a report never is one.
	refresh(sweep string) string
	// freeze durably binds every waiting request to the sweep, unless requests
	// are bound to it already. The sweep must not be read after an error.
	freeze(sweep string) error
	// handOver moves the requests that still wait to the next round. unmet
	// lists the IDs that had to stay behind without their sweep.
	handOver(sweepDuty) (unmet []string)
}

// sweepDuty is what a round leaves of the requests' wait for OpenCode.
type sweepDuty struct {
	// sweep is the frozen sweep that goes on in the next round. A request that
	// is bound to another one waits no longer: its sweep is complete or failed.
	// done is the one that the round completed.
	sweep, done string
	// next reports that a request without a sweep can still get one.
	next bool
	// again asks for another round without a request.
	again bool
}

func (d sweepDuty) keeps(receipt scanReceipt) bool {
	switch {
	case !receipt.awaitsSweep():
		return false
	case receipt.Sweep == "":
		return d.next
	}
	return receipt.Sweep == d.sweep
}

// capturedDatabase is one container in one round. Its candidate ends with the
// first failure of the container itself; committed members stay.
type capturedDatabase struct {
	source *databaseSource
	// before is the slot's registration when the round captured it.
	before      store.ContainerRegistration
	snapshot    ingest.LogicalSnapshot
	capture     ingest.ContainerCapture
	domains     map[ingest.Domain]logicalChanges
	observed    bool
	listPending bool
	// sweep is the frozen sweep that this round reads. It is empty for a list
	// whose sweep ended earlier, which is stale if a new one was asked for.
	sweep string
	stale bool
	// goesOn is set if the sweep has ready members left for the next round.
	goesOn bool
	// rostered is set once the round's list was offered to the current axis.
	rostered bool
	// Time spent on the owed turn after the first file publication.
	// Only the rest of this inventory shares that slice.
	owedTime time.Duration
	// A turn can also end after unsuccessful attempts. Only a committed
	// unit satisfies the progress guarantee for the rest of this inventory.
	owedCommitted bool
	// failed ends the candidate; kind is set when the slot was not observed.
	failed bool
	kind   store.ContainerFailureKind
	// held members were read but their usage stays unresolved.
	held bool
	// swept is set once the history sweep of this round ended.
	swept bool
	// History receipts already bound to this inventory in either scan pass.
	historyConfirmed map[string]bool
	// completed are the domains in which the round committed the container as
	// complete. confirmed is set once it was then proven again, and withdrawn
	// if that was taken back.
	completed            map[ingest.Domain]bool
	confirmed, withdrawn bool
	// failure is what kept the round from reading all that it should have. The
	// result reports it as an issue of the source.
	failure error
	// settled are the members of each domain that the round's progress counted.
	settled map[ingest.Domain]map[string]bool
	// relist is set once this round turned to another session list. Its own
	// candidate cannot complete any more, and nothing about that is a failure
	// of the container.
	relist         *databaseOutcome
	recoveredSweep string
}

func (d *capturedDatabase) serves(domain ingest.Domain) bool {
	return domain == ingest.DomainUsage || d.source.sessionWrite != nil
}

func (d *capturedDatabase) container(domain ingest.Domain) store.InventoryContainer {
	return store.InventoryContainer{Capture: d.capture, Manifest: d.domains[domain].manifest}
}

// roundDatabases are the containers a round captured. Nil has none.
type roundDatabases struct {
	round *round
	items []*capturedDatabase
}

// captureDatabases captures and enumerates every container before acceptance.
// Only cancellation and the round's own store end the round: a container that
// cannot be observed is this container's failure.
func (r *round) captureDatabases(ctx context.Context, core, sessions *store.Store) (_ *roundDatabases, err error) {
	if len(r.databases) == 0 {
		return nil, nil
	}
	databases := &roundDatabases{round: r}
	defer func() {
		if err != nil {
			databases.close()
		}
	}()
	r.duty = sweepDuty{}
	registry := r.formats()
	var awaitsSweep func(string) bool
	if requests, ok := r.requests.(roundRequests); ok {
		awaitsSweep = requests.awaitsSweep
	}
	for _, source := range r.databases {
		// Register cleanup before even the first registration read can fail.
		d := &capturedDatabase{source: source, domains: map[ingest.Domain]logicalChanges{}}
		databases.items = append(databases.items, d)
		if source.bind != nil {
			source.bind(core, registry, r.metrics, awaitsSweep)
		}
		if source.pages != nil && r.requests != nil {
			source.schedule.relist(r.requests.refresh(""))
		}
		if source.pages != nil && source.schedule.renews(r.requests != nil && r.requests.waiting()) {
			source.pages.Renew()
			source.schedule.renewed = source.schedule.closed
		}
		registration, err := core.ReadContainerRegistration(ctx, source.container)
		if err != nil {
			return nil, err
		}
		d.before = registration
		if err := d.observe(ctx, registry, registration.CommittedRegistration); errors.Is(err, errDatabaseListPending) {
			d.failed, d.listPending = true, true
		} else if err != nil {
			if canceled := ctx.Err(); canceled != nil {
				return nil, canceled
			}
			if errors.Is(err, fs.ErrNotExist) && registration.Version == 0 {
				// A slot that was never there is no source.
				databases.items = databases.items[:len(databases.items)-1]
				d.close()
				continue
			}
			d.reject(r, err)
		} else if source.pages != nil {
			progress, err := usage.NewLogicalUsage(core, registry).HistoryProgress(ctx, source.container)
			if err != nil {
				return nil, err
			}
			if err := r.freeze(d, progress); err != nil {
				d.reject(r, err)
			}
		}
	}
	return databases, nil
}

// freeze makes the captured list the sweep that the round reads. A sweep that
// is being read goes on, and one that ended is only confirmed: neither can
// answer a request accepted since it was frozen. Any other list is a new
// sweep, which binds the requests before the round reads it. The committed one
// was bound by an earlier process, and its first write is refused if a round
// could not observe the database since.
func (r *round) freeze(d *capturedDatabase, progress usage.LogicalHistoryProgress) error {
	schedule, sweep := &d.source.schedule, d.source.pages.Sweep(d.capture)
	switch {
	case sweep == "":
		return errors.New("database session list has no name")
	case schedule.restart:
		// Another list is read first.
		return nil
	case sweep == schedule.open:
		d.sweep = sweep
		return nil
	case sweep == schedule.closed:
		d.stale, schedule.renewed = schedule.renewed == sweep, ""
		return nil
	}
	if progress.Sweep != sweep && r.requests != nil {
		if err := r.requests.freeze(sweep); err != nil {
			return withStage("freeze_sweep", err)
		}
	}
	schedule.open, schedule.closed, schedule.renewed, schedule.grown = sweep, "", "", false
	d.sweep = sweep
	return nil
}

func (d *capturedDatabase) observe(ctx context.Context, registry *ingest.Registry, committed ingest.CommittedRegistration) error {
	bounded, cancel := ctx, context.CancelFunc(func() {})
	if d.source.pages != nil {
		bounded, cancel = d.source.schedule.bounded(ctx)
	}
	defer cancel()
	var err error
	if d.snapshot, d.capture, err = d.source.adapter.Capture(bounded, d.source.container, committed); err != nil {
		return err
	}
	for _, domain := range []ingest.Domain{ingest.DomainUsage, ingest.DomainSession} {
		if !d.serves(domain) {
			continue
		}
		if d.domains[domain], err = enumerateChanges(bounded, registry, d.snapshot, d.capture, domain, nil); err != nil {
			return err
		}
	}
	d.observed = true
	return nil
}

// reject ends the candidate. An absent, unreadable or unproven container also
// ends the slot's availability; a change during the round only this candidate,
// and the next round takes the container as it finds it.
func (d *capturedDatabase) reject(r *round, err error) {
	d.failed = true
	var members memberFailures
	switch {
	case errors.As(err, &members):
	case errors.Is(err, fs.ErrNotExist):
		d.kind = store.ContainerMissing
	case errors.Is(err, store.ErrContainerEvidence):
		d.kind = store.ContainerUnproven
	case d.observed || errors.Is(err, ingest.ErrSourceChanged) || errors.Is(err, context.DeadlineExceeded):
	default:
		d.kind = store.ContainerUnreadable
	}
	if d.sweep != "" || d.kind != "" {
		// A capture that only took too long leaves the open sweep as it is.
		d.source.schedule.end()
	}
	d.source.schedule.postpone(containerUnit, err)
	d.failure, d.confirmed = err, false
	r.recordFailure("usage", withStage("scan_database", err))
}

// addDatabaseChanges adds usage events to those of the files. A database event
// that is removed from its source stays counted, so none is ever removed.
func addDatabaseChanges(changes, more map[string]int) {
	for key, value := range more {
		changes[key] += value
	}
}

// memberFailures says nothing about the container that holds the members.
type memberFailures struct{ error }

func (m memberFailures) Unwrap() error { return m.error }

// again asks for another round after a rejected candidate, at once the first
// time and then after a delay.
func (d *capturedDatabase) again() databaseOutcome {
	outcome := databaseOutcome{More: d.kind == ""}
	if retry := d.source.schedule.retries[containerUnit]; outcome.More && retry.failures > 1 {
		outcome.RetryAt = retry.until
	}
	return outcome
}

// proven reports a container whose usage this round completed.
func (d *capturedDatabase) proven() bool {
	return !d.failed && d.relist == nil && !d.held && (d.source.pages == nil || d.swept)
}

// duty is what the round leaves of the wait for this container. A list that
// could not be read ends it, as does one that was not renewed; neither asks
// for another round.
func (d *capturedDatabase) duty(outcome databaseOutcome) sweepDuty {
	again := outcome.More && outcome.RetryAt.IsZero()
	switch {
	case d.relist != nil:
		duty := sweepDuty{next: again, again: again}
		if again {
			duty.sweep = d.recoveredSweep
		}
		return duty
	case d.stale, d.failed && d.sweep == "":
		return sweepDuty{}
	}
	duty := sweepDuty{next: true, again: again}
	if d.goesOn {
		duty.sweep = d.sweep
	}
	if d.swept && !d.failed {
		duty.done = d.sweep
	}
	return duty
}

// settle counts a member once in the progress of its domain. committed is
// false for a member that was only confirmed.
func (d *capturedDatabase) settle(r *round, domain ingest.Domain, member string, committed bool) {
	progress := r.memberProgress[domain]
	if progress == nil || d.settled[domain][member] {
		return
	}
	if d.settled == nil {
		d.settled = map[ingest.Domain]map[string]bool{}
	}
	if d.settled[domain] == nil {
		d.settled[domain] = map[string]bool{}
	}
	d.settled[domain][member] = true
	progress.settle(committed)
}

// errSweepUnmet is a request that ends without the sweep it waited for, and
// without a failure of the database that explains it.
var errSweepUnmet = errors.New("database history was not read for the request")

// failures are the containers of a domain that the round could not read as it
// should have. What it did commit stays, and so do the healthy sources: these
// are issues of a completed domain. A round that only yielded has none.
func (r *roundDatabases) failures(domain ingest.Domain) (failures error) {
	if r.empty() {
		return nil
	}
	for _, d := range r.items {
		if !d.serves(domain) {
			continue
		}
		if failure := d.failure; failure != nil {
			failures = errors.Join(failures, d.source.readError(failure))
		}
	}
	return failures
}

// record keeps what the round found out about its databases: a failure for
// later health checks, and what a complete read answered for the next watch. A
// round that only listed or yielded found out nothing yet.
func (r *roundDatabases) record(ctx context.Context, core *store.Store) error {
	if r == nil {
		return nil
	}
	for _, source := range r.round.databases {
		var failure error
		if i := slices.IndexFunc(r.items, func(d *capturedDatabase) bool { return d.source == source }); i >= 0 {
			d := r.items[i]
			failure = d.failure
			if failure == nil && (d.failed || d.relist != nil || source.pages != nil && !d.swept) {
				continue
			}
		}
		if failure != nil {
			failure = source.readError(failure)
		}
		if err := core.SaveDatabaseFailure(ctx, source.container, failure, r.round.home); err != nil {
			return err
		}
	}
	if left := r.round.databaseOutcome; r.round.withheld != nil || left.More && left.RetryAt.IsZero() {
		return nil
	}
	for _, d := range r.items {
		if d.source.fingerprint == nil || !d.confirmed || d.failure != nil {
			continue
		}
		if fingerprint := d.source.fingerprint(); fingerprint != "" {
			if err := core.SetSetting(ctx, usage.OpenCodeWatchFingerprint, fingerprint); err != nil {
				return err
			}
		}
	}
	return nil
}

// readError reports a failure of the database. Reading a missing database or
// one of an unknown format again cannot help until the file is another one.
func (s *databaseSource) readError(err error) error {
	return &ingest.SourceReadError{Client: string(s.container.Client), Path: cmp.Or(s.path, s.container.Slot), Err: err,
		Remembered: errors.Is(err, ingest.ErrOpenCodeUnsupportedSchema) || errors.Is(err, fs.ErrNotExist)}
}

func (d *capturedDatabase) close() {
	if d.snapshot != nil {
		_ = d.snapshot.Close()
		d.snapshot = nil
	}
	if d.source.bind != nil {
		d.source.bind(nil, nil, nil, nil)
	}
}

func (r *roundDatabases) close() {
	if r != nil {
		for _, d := range r.items {
			d.close()
		}
	}
}

func (r *roundDatabases) empty() bool { return r == nil || len(r.items) == 0 }

// partial reports a container whose slot the domain's inventory does not hold.
func (r *roundDatabases) partial(domain ingest.Domain) bool {
	return !r.empty() && slices.ContainsFunc(r.items, func(d *capturedDatabase) bool {
		return (d.failed || d.relist != nil) && d.serves(domain) || d.held && domain == ingest.DomainUsage
	})
}

func (r *roundDatabases) accepted(domain ingest.Domain) (members []store.InventorySource, containers []store.InventoryContainer) {
	if r.empty() {
		return nil, nil
	}
	for _, d := range r.items {
		if d.failed || !d.serves(domain) {
			continue
		}
		containers = append(containers, d.container(domain))
		for _, mark := range d.domains[domain].live {
			members = append(members, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken,
				Client: mark.Key.Client, Container: d.capture.ContainerKey})
		}
	}
	return members, containers
}

// invalidate records the slots that the capture could not observe.
func (r *roundDatabases) invalidate(ctx context.Context, db *store.Store, domain ingest.Domain) error {
	if r.empty() {
		return nil
	}
	for _, d := range r.items {
		if err := d.invalidate(ctx, db, r.round.inventoryID, domain); err != nil {
			return err
		}
	}
	return nil
}

func (d *capturedDatabase) invalidate(ctx context.Context, db *store.Store, inventoryID string, domain ingest.Domain) error {
	if d.kind == "" || !d.serves(domain) {
		return nil
	}
	err := db.InvalidateContainer(ctx, inventoryID, store.ContainerFailure{Container: d.source.container, RegistrationVersion: d.before.Version, Kind: d.kind})
	if errors.Is(err, store.ErrCoverageConflict) {
		// A newer registration is not this round's to end.
		return nil
	}
	return err
}

// RFC3339Nano strings with different fractional precision do not sort by
// time. Once any slot has no usable bound, later slots cannot supply one.
func includeWithdrawal(bound *desktop.WithdrawnObservation, at string) *desktop.WithdrawnObservation {
	observed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return &desktop.WithdrawnObservation{}
	}
	if bound != nil {
		prior, err := time.Parse(time.RFC3339Nano, bound.ObservedAt)
		if err != nil || !observed.Before(prior) {
			return bound
		}
	}
	return &desktop.WithdrawnObservation{ObservedAt: at}
}

// evidence proves the containers that the round completed once more for a
// publication: still the captured objects, at the registration the round
// committed. A container that is not any more loses what the round recorded
// about it before anything is published, and the publication starts over.
func (r *roundDatabases) evidence(core, sessions *store.Store) func(context.Context) error {
	if r.empty() {
		return nil
	}
	return func(ctx context.Context) error {
		var failure error
		var withdrawn *desktop.WithdrawnObservation
		for _, d := range r.items {
			if d.withdrawn {
				withdrawn = includeWithdrawal(withdrawn, d.before.ObservedAt())
				continue
			}
			if !d.confirmed {
				failure = store.ErrCoverageIncomplete
				continue
			}
			err := d.snapshot.RevalidateContainer(ctx, d.capture, d.domains[ingest.DomainUsage].manifest)
			if canceled := ctx.Err(); canceled != nil {
				return canceled
			}
			if err != nil {
				err = errors.Join(store.ErrCoverageIncomplete, r.withdraw(ctx, d, core, sessions, err))
			} else if registration, readErr := core.ReadContainerRegistration(ctx, d.source.container); readErr != nil {
				err = readErr
			} else if registration.Version != d.before.Version+1 {
				err = store.ErrCoverageConflict
			}
			failure = errors.Join(failure, err)
		}
		if withdrawn != nil {
			return withdrawn
		}
		return failure
	}
}

// withdraw takes back a container that changed after the round's inventories
// had ended. The round's usage is known by then, so that only a caller that
// waits for the whole round still gets the issue. The next round takes the
// container as it finds it.
func (r *roundDatabases) withdraw(ctx context.Context, d *capturedDatabase, core, sessions *store.Store, cause error) error {
	round := r.round
	d.reject(round, cause)
	if err := d.uncomplete(ctx, core, sessions, round.inventoryID); err != nil {
		return err
	}
	err := core.FinishInventory(ctx, round.inventoryID, "partial")
	if sessions != nil && d.serves(ingest.DomainSession) {
		err = errors.Join(err, sessions.FinishInventory(ctx, round.inventoryID, "partial"))
	}
	err = errors.Join(err, r.record(ctx, core))
	round.addUsageIssues(ingest.SourceIssues(d.source.readError(cause), round.home))
	if outcome := d.again(); round.requests != nil && outcome.More && outcome.RetryAt.IsZero() {
		round.requests.handOver(sweepDuty{again: true})
	}
	return err
}

// uncomplete takes back that the round completed the container, and records
// what it was found to be instead. The inventories are pending afterwards.
func (d *capturedDatabase) uncomplete(ctx context.Context, core, sessions *store.Store, inventoryID string) error {
	for _, domain := range []struct {
		db   *store.Store
		name ingest.Domain
	}{{core, ingest.DomainUsage}, {sessions, ingest.DomainSession}} {
		if domain.db == nil || !d.serves(domain.name) {
			continue
		}
		if d.completed[domain.name] {
			if err := domain.db.WithdrawContainer(ctx, inventoryID, d.source.container, d.before); err != nil {
				return err
			}
			d.withdrawn = true
		}
		if err := d.invalidate(ctx, domain.db, inventoryID, domain.name); err != nil {
			return err
		}
	}
	return nil
}

// owed reports a container whose last round left work.
func (r *roundDatabases) owed() bool {
	return !r.empty() && slices.ContainsFunc(r.items, func(d *capturedDatabase) bool { return d.source.schedule.owed })
}

// scan commits the captured containers. A container's failure keeps what it
// committed, leaves its coverage partial and never fails the round. With
// single, a paged container commits one unit and nothing else runs.
func (r *roundDatabases) scan(ctx context.Context, core, sessions *store.Store, single bool) error {
	if r.empty() {
		return nil
	}
	if !single {
		r.round.databaseOutcome = databaseOutcome{}
	}
	for _, d := range r.items {
		if single && (d.source.pages == nil || !d.source.schedule.owed) {
			continue
		}
		var outcome databaseOutcome
		var err error
		switch {
		case d.relist != nil:
			outcome = *d.relist
		case d.failed && !d.listPending:
			outcome = d.again()
		case d.source.pages != nil:
			outcome, err = r.round.scanPages(ctx, d, core, single)
		default:
			err = r.round.scanMembers(ctx, d, core, sessions)
		}
		if err == nil && !single && d.proven() {
			// The current axis may have read long after the history completed.
			err = d.snapshot.RevalidateContainer(ctx, d.capture, d.domains[ingest.DomainUsage].manifest)
			d.confirmed = err == nil
		}
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if err != nil {
			d.reject(r.round, err)
			outcome = d.again()
			// A slot that another writer registered since is not this round's.
			if err := d.uncomplete(ctx, core, sessions, r.round.inventoryID); err != nil && !errors.Is(err, store.ErrCoverageConflict) {
				return err
			}
		}
		if single {
			continue
		}
		if !d.failed && d.relist == nil {
			delete(d.source.schedule.retries, containerUnit)
		}
		if d.source.grown != nil && !d.failed && d.relist == nil && (!outcome.More || !outcome.RetryAt.IsZero()) {
			outcome.add(d.growth(ctx))
		}
		if d.source.pages != nil {
			r.round.duty = d.duty(outcome)
		}
		r.round.databaseOutcome.add(outcome)
	}
	return ctx.Err()
}

// growth asks for the next round if the source committed something since the
// capture. That does not wait for the retry of a member. A source that cannot
// tell is asked again after a delay.
func (d *capturedDatabase) growth(ctx context.Context) databaseOutcome {
	schedule := &d.source.schedule
	more, err := d.source.grown(ctx, d.capture)
	if err != nil {
		schedule.grown = true
		schedule.postpone(growthUnit, err)
		return databaseOutcome{More: true, RetryAt: schedule.retries[growthUnit].until}
	}
	delete(schedule.retries, growthUnit)
	schedule.grown = schedule.grown || more
	return databaseOutcome{More: more}
}

// scanMembers commits whole members in batches and then completes the
// container in every domain it serves. Both domains share one read of a member.
func (r *round) scanMembers(ctx context.Context, d *capturedDatabase, core, sessions *store.Store) error {
	counted := usage.NewLogicalUsage(core, r.formats())
	round := usage.LogicalRound{InventoryID: r.inventoryID, Container: d.container(ingest.DomainUsage), Snapshot: d.snapshot}
	members, err := counted.Members(ctx, d.capture.Client, d.capture.Lineage)
	if err != nil {
		return err
	}
	first, failures := true, error(nil)
	commitUsage := func(batch []usage.LogicalMemberCommit) error {
		_, err := counted.CommitMembers(ctx, round, first, batch)
		first = first && err != nil
		for _, item := range batch {
			if err == nil {
				d.settle(r, ingest.DomainUsage, item.Prepared.Mark.Key.Stored, item.Write != nil)
			}
		}
		return err
	}
	var indexed *session.LogicalSessions
	var sessionRound session.LogicalSessionRound
	var cursors map[string]store.SessionLogicalCursor
	documents := map[string]ingest.LogicalMark{}
	if d.source.sessionWrite != nil && sessions != nil {
		indexed = session.NewLogicalSessions(sessions, r.formats())
		sessionRound = session.LogicalSessionRound{InventoryID: r.inventoryID, Container: d.container(ingest.DomainSession), Snapshot: d.snapshot}
		if cursors, err = indexed.Members(ctx, d.capture.Client, d.capture.Lineage); err != nil {
			return err
		}
		for _, mark := range d.domains[ingest.DomainSession].live {
			documents[mark.Key.Stored] = mark
		}
	}
	firstSession := true
	commitSession := func(batch []session.LogicalSessionCommit) error {
		err := indexed.CommitMembers(ctx, sessionRound, firstSession, batch)
		firstSession = firstSession && err != nil
		for _, item := range batch {
			if err == nil {
				d.settle(r, ingest.DomainSession, item.Prepared.Mark.Key.Stored, item.Write != nil)
			}
		}
		return err
	}
	read := func(mark ingest.LogicalMark) (ingest.Prepared, error) {
		prepared, err := d.snapshot.Read(ctx, mark, ingest.Cursor{})
		if err == nil && prepared.Mark != mark {
			err = ingest.ErrSourceChanged
		}
		return prepared, err
	}
	for batch := range slices.Chunk(d.domains[ingest.DomainUsage].live, servingBatchSize) {
		var usageBatch []usage.LogicalMemberCommit
		var sessionBatch []session.LogicalSessionCommit
		for _, mark := range batch {
			prepared, err := read(mark)
			if canceled := ctx.Err(); canceled != nil {
				return canceled
			}
			if err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			change := usage.LogicalMemberCommit{Prepared: prepared}
			var committed *usage.LogicalMember
			if member, ok := members[mark.Key.Stored]; ok {
				committed = &member
			}
			if change.Write, err = d.source.usageWrite(prepared, committed); err == nil && change.Write == nil {
				change.Unchanged = committed
			}
			if err != nil {
				failures = errors.Join(failures, err)
			} else {
				usageBatch = append(usageBatch, change)
			}
			document, ok := documents[mark.Key.Stored]
			if !ok || document.CapturedToken != mark.CapturedToken {
				continue
			}
			delete(documents, mark.Key.Stored)
			prepared.Mark = document
			item, err := d.sessionCommit(prepared, cursors)
			if err != nil {
				failures = errors.Join(failures, err)
			} else {
				sessionBatch = append(sessionBatch, item)
			}
		}
		failures = errors.Join(failures, commitMembers(ctx, usageBatch, commitUsage), commitMembers(ctx, sessionBatch, commitSession))
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
	}
	// Members that only the session domain lists, or lists at another bound.
	var rest []session.LogicalSessionCommit
	for _, mark := range d.domains[ingest.DomainSession].live {
		if _, ok := documents[mark.Key.Stored]; !ok {
			continue
		}
		prepared, err := read(mark)
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		var item session.LogicalSessionCommit
		if err == nil {
			item, err = d.sessionCommit(prepared, cursors)
		}
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		rest = append(rest, item)
	}
	for batch := range slices.Chunk(rest, servingBatchSize) {
		failures = errors.Join(failures, commitMembers(ctx, batch, commitSession))
	}
	if failures != nil {
		// An unread member proves nothing about the container or an absence.
		return memberFailures{failures}
	}
	_, held, err := counted.Complete(ctx, round)
	if err != nil {
		return err
	}
	d.completed = map[ingest.Domain]bool{ingest.DomainUsage: !held}
	if indexed != nil {
		if _, err := indexed.Complete(ctx, sessionRound); err != nil {
			return err
		}
		d.completed[ingest.DomainSession] = true
	}
	d.held = held
	return nil
}

func (d *capturedDatabase) sessionCommit(prepared ingest.Prepared, cursors map[string]store.SessionLogicalCursor) (session.LogicalSessionCommit, error) {
	item := session.LogicalSessionCommit{Prepared: prepared}
	var committed *store.SessionLogicalCursor
	if cursor, ok := cursors[prepared.Mark.Key.Stored]; ok {
		committed = &cursor
	}
	var err error
	if item.Write, err = d.source.sessionWrite(prepared, committed); err == nil && item.Write == nil {
		item.Unchanged = committed
	}
	return item, err
}

// commitMembers retries a refused batch member by member, so that one changed
// member does not hold back the others.
func commitMembers[T any](ctx context.Context, batch []T, commit func([]T) error) error {
	if len(batch) == 0 {
		return nil
	}
	err := commit(batch)
	if err == nil || len(batch) == 1 || ctx.Err() != nil {
		return err
	}
	var failures error
	for i := range batch {
		failures = errors.Join(failures, commit(batch[i:i+1]))
		if ctx.Err() != nil {
			break
		}
	}
	return failures
}

// pagedScan is one round's work on the two axes of a paged container.
type pagedScan struct {
	*round
	database *capturedDatabase
	schedule *databaseSchedule
	counted  *usage.LogicalUsage
	sweep    usage.LogicalHistoryRound
	marks    map[string]ingest.LogicalMark
	progress usage.LogicalHistoryProgress
	// history and current are the members left on each axis, next first.
	history, current []string
	// admitted is set once the container's registration is committed.
	admitted             bool
	committed, fruitless int
	sliceStart           time.Time
}

const historyUnit, currentUnit = "history:", "current:"

func (r *round) scanPages(ctx context.Context, d *capturedDatabase, core *store.Store, single bool) (databaseOutcome, error) {
	source := d.source
	schedule := &source.schedule
	if d.listPending || schedule.restart {
		return r.stageList(ctx, d)
	}
	s := &pagedScan{round: r, database: d, schedule: schedule, counted: usage.NewLogicalUsage(core, r.formats()),
		marks: map[string]ingest.LogicalMark{}, admitted: d.capture.State == ingest.KnownLineage}
	s.sweep = usage.LogicalHistoryRound{
		LogicalRound: usage.LogicalRound{InventoryID: r.inventoryID, Container: d.container(ingest.DomainUsage), Snapshot: d.snapshot},
		Sweep:        store.HistorySweep{ID: source.pages.Sweep(d.capture), Object: d.capture.ObjectProof},
	}
	var err error
	if s.progress, err = s.counted.HistoryProgress(ctx, source.container); err != nil {
		return databaseOutcome{}, err
	}
	if s.progress.Sweep != s.sweep.Sweep.ID {
		s.sweep.Sweep.Prior = s.progress.Sweep
	} else {
		s.sweep.Sweep.Prior = s.progress.Prior
	}
	schedule.begin(s.sweep.Sweep.ID)
	if r.requests != nil {
		schedule.replay(r.requests.refresh(s.sweep.Sweep.ID))
	}
	for _, mark := range d.domains[ingest.DomainUsage].live {
		s.marks[mark.Key.Stored] = mark
	}
	s.history = rotateBehind(slices.Collect(maps.Keys(s.marks)), schedule.lastHistory)
	if err := s.confirmRoster(ctx); err != nil {
		return databaseOutcome{}, err
	}
	if err := s.carryHistory(ctx); err != nil {
		return s.conflict(err)
	}
	if source.current != nil {
		if s.current, err = source.current.Pending(ctx, s.sweep.LogicalRound); err != nil {
			return databaseOutcome{}, err
		}
		s.current = rotateBehind(s.current, schedule.lastCurrent)
	}
	return s.run(ctx, single)
}

// Carry the ranges settled in earlier inventories as one write, before
// scheduling the units still due. The checkpoint rows are round-local; the
// ranges they certify survive both a slice and a worker restart.
func (s *pagedScan) carryHistory(ctx context.Context) error {
	if s.database.capture.Client != sourceid.OpenCode || s.progress.Sweep != s.sweep.Sweep.ID {
		return nil
	}
	d := s.database
	pending := s.history[:0]
	var carry []ingest.LogicalMark
	for _, key := range s.history {
		if d.historyConfirmed[key] {
			continue
		}
		if member := s.progress.Members[key]; member.Sweep == s.sweep.Sweep.ID && member.Done {
			carry = append(carry, s.marks[key])
		} else {
			pending = append(pending, key)
		}
	}
	if len(carry) != 0 {
		if err := s.batchBoundary(ctx); err != nil {
			return err
		}
		if err := s.counted.CarryHistoryMembers(ctx, s.sweep, carry); err != nil {
			return err
		}
		s.admitted = true
		for _, mark := range carry {
			s.confirmedHistory(mark.Key.Stored, false)
		}
	}
	s.history = pending
	return nil
}

func (s *pagedScan) confirmedHistory(key string, written bool) {
	if s.database.historyConfirmed == nil {
		s.database.historyConfirmed = make(map[string]bool)
	}
	s.database.historyConfirmed[key] = true
	s.database.settle(s.round, ingest.DomainUsage, key, written)
}

// confirmRoster offers the round's complete list to the current axis, once and
// before any history write of the round: usage counted after the list was read
// must not be taken for usage of a session that the list no longer has. A slot
// without a lineage has no session to miss, and its first history page commits
// the lineage. A refused roster leaves only the absences unconfirmed.
func (s *pagedScan) confirmRoster(ctx context.Context) error {
	d := s.database
	if d.source.current == nil || d.rostered {
		return nil
	}
	checker, ok := d.source.current.(interface {
		CurrentRoster(context.Context, usage.LogicalRound) (bool, error)
	})
	if ok {
		// The first admission shares the slice across file batches too,
		// even though only an existing lineage can confirm absences.
		s.sliceStart = s.schedule.clock()
	}
	if d.capture.State != ingest.KnownLineage {
		return nil
	}
	d.rostered = true
	// A frozen history list can outlive its evidence of absence. Check
	// here, after the files and before acquiring the core writer. Declining
	// just the roster leaves Pending and both member queues intact.
	if ok {
		if err := s.batchBoundary(ctx); err != nil {
			return err
		}
		bounded, cancel := s.schedule.bounded(ctx)
		ready, err := checker.CurrentRoster(bounded, s.sweep.LogicalRound)
		cancel()
		if err := s.batchBoundary(ctx); err != nil {
			return err
		}
		if err != nil || !ready {
			return err
		}
	}
	_, err := s.counted.ConfirmCurrentRoster(ctx, usage.LogicalCurrentRound{LogicalRound: s.sweep.LogicalRound, Object: d.capture.ObjectProof})
	if errors.Is(err, store.ErrCurrentConflict) {
		s.recordFailure("usage", withStage("confirm_roster", err))
		return nil
	}
	return err
}

// stageList reads the session list of the next capture. The committed pages of
// this round's list stay where they are, and the round cannot complete the
// container.
func (r *round) stageList(ctx context.Context, d *capturedDatabase) (databaseOutcome, error) {
	schedule := &d.source.schedule
	outcome := databaseOutcome{More: true}
	schedule.owed = schedule.ready(databaseListUnit)
	if schedule.owed {
		bounded, cancel := schedule.bounded(ctx)
		err := d.source.pages.List(bounded)
		cancel()
		if canceled := ctx.Err(); canceled != nil {
			return outcome, canceled
		}
		if err != nil && containerFailure(err) {
			d.listPending = false
			return outcome, err
		}
		if err == nil {
			delete(schedule.retries, databaseListUnit)
			schedule.relisted, schedule.restart = schedule.restart, false
			if d.source.recoveredSweep != nil {
				d.recoveredSweep = d.source.recoveredSweep()
			}
		} else {
			r.recordFailure("usage", withStage("scan_database_list", err))
			schedule.postpone(databaseListUnit, err)
			schedule.owed = false
		}
	}
	if !schedule.owed {
		outcome.RetryAt, d.failure = schedule.retries[databaseListUnit].until, schedule.retries[databaseListUnit].err
	}
	d.relist = &outcome
	return outcome, nil
}

// containerFailure reports an error about the container, not about one unit. A
// refused current projection is about its session, although it is a coverage
// conflict as well.
func containerFailure(err error) bool {
	if errors.Is(err, store.ErrCurrentConflict) {
		return false
	}
	return errors.Is(err, ingest.ErrSourceChanged) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrContainerEvidence) ||
		errors.Is(err, store.ErrCoverageConflict)
}

// run takes the axes in turn, one unit at a time. Once the slice is used up it
// yields to a waiting request or a changed file source, but not before one
// unit committed or several failed.
func (s *pagedScan) run(ctx context.Context, single bool) (databaseOutcome, error) {
	started := s.sliceStart
	if started.IsZero() {
		started = s.schedule.clock()
	}
	// Charge the owed turn once, excluding intervening file work.
	spent := s.database.owedTime
	if s.database.owedCommitted && spent >= databaseSlice && s.nextAxis() != "" {
		if err := s.batchBoundary(ctx); err != nil {
			return databaseOutcome{}, err
		}
		if reason := s.yieldReason(ctx); reason != "" {
			if err := s.batchBoundary(ctx); err != nil {
				return databaseOutcome{}, err
			}
			return s.left(reason), nil
		}
	}
	yielded := ""
	for {
		if err := s.batchBoundary(ctx); err != nil {
			return databaseOutcome{}, err
		}
		if len(s.history) == 0 && !s.database.swept {
			held, err := s.counted.FinishHistorySweep(ctx, s.sweep.LogicalRound)
			if err != nil {
				return databaseOutcome{}, err
			}
			s.database.swept, s.admitted, s.database.held = true, true, held
			s.database.completed = map[ingest.Domain]bool{ingest.DomainUsage: !held}
			s.schedule.end()
		}
		axis := s.nextAxis()
		if axis == "" {
			break
		}
		if err := s.unit(ctx, axis); err != nil {
			if canceled := ctx.Err(); canceled != nil {
				return databaseOutcome{}, canceled
			}
			return s.conflict(err)
		}
		enough := s.database.owedCommitted || s.committed > 0 || s.fruitless >= fruitlessUnits
		if single && enough {
			if !s.sliceStart.IsZero() {
				s.database.owedTime = s.schedule.clock().Sub(started)
				s.database.owedCommitted = s.committed > 0
			}
			return databaseOutcome{}, nil
		}
		if enough && spent+s.schedule.clock().Sub(started) >= databaseSlice && s.nextAxis() != "" {
			if yielded = s.yieldReason(ctx); yielded != "" {
				if err := s.batchBoundary(ctx); err != nil {
					return databaseOutcome{}, err
				}
				break
			}
		}
	}
	return s.left(yielded), nil
}

// conflict turns to another list when the committed sweep cannot be continued,
// as after the database was replaced. Its pages stay. Only a list that
// conflicts again before a unit commits counts as a failure.
func (s *pagedScan) conflict(err error) (databaseOutcome, error) {
	if !errors.Is(err, store.ErrHistoryConflict) {
		return databaseOutcome{}, err
	}
	s.schedule.restart = true
	s.schedule.end()
	if s.schedule.relisted {
		return databaseOutcome{}, err
	}
	s.recordFailure("usage", withStage("scan_database", err))
	s.database.failure = errors.Join(ingest.ErrSourceChanged, err)
	s.database.relist = &databaseOutcome{More: true}
	return *s.database.relist, nil
}

// left describes the members of both axes that the round did not settle.
func (s *pagedScan) left(yielded string) databaseOutcome {
	outcome := databaseOutcome{Yielded: yielded, More: len(s.history)+len(s.current) > 0}
	if outcome.More && yielded == "" {
		for _, unit := range slices.Concat(prefixed(historyUnit, s.history), prefixed(currentUnit, s.current)) {
			until := s.schedule.retries[unit].until
			if !until.IsZero() && (outcome.RetryAt.IsZero() || until.Before(outcome.RetryAt)) {
				outcome.RetryAt = until
			}
		}
	}
	s.schedule.owed = yielded != ""
	if !s.database.swept {
		// Members that only wait for their retry do not keep a sweep open: it
		// ends with what it could read, and later rounds may still finish it.
		// After its last page a sweep can still be waiting for publication.
		s.database.goesOn = yielded != "" && (len(s.history) == 0 || bringReady(s.history, historyUnit, s.schedule))
		if !s.database.goesOn {
			s.schedule.end()
			for _, unit := range prefixed(historyUnit, s.history) {
				s.database.failure = errors.Join(s.database.failure, s.schedule.retries[unit].err)
			}
		}
	}
	return outcome
}

func prefixed(prefix string, keys []string) []string {
	units := make([]string, len(keys))
	for i, key := range keys {
		units[i] = prefix + key
	}
	return units
}

// nextAxis picks the axis whose turn it is, or the other one when that has no
// member ready. A current projection needs the lineage a first page commits.
func (s *pagedScan) nextAxis() string {
	history := bringReady(s.history, historyUnit, s.schedule)
	current := s.admitted && bringReady(s.current, currentUnit, s.schedule)
	switch {
	case current && (s.schedule.currentTurn || !history):
		return currentUnit
	case history:
		return historyUnit
	}
	return ""
}

// bringReady rotates members that wait for their retry behind the next ready
// one, in place.
func bringReady(keys []string, prefix string, schedule *databaseSchedule) bool {
	index := slices.IndexFunc(keys, func(key string) bool { return schedule.ready(prefix + key) })
	if index > 0 {
		copy(keys, slices.Concat(keys[index:], keys[:index]))
	}
	return index >= 0
}

func (s *pagedScan) unit(ctx context.Context, axis string) error {
	queue, last, work := &s.history, &s.schedule.lastHistory, s.historyUnit
	if axis == currentUnit {
		queue, last, work = &s.current, &s.schedule.lastCurrent, s.finalize
	}
	member := (*queue)[0]
	s.schedule.currentTurn = axis == historyUnit
	step, err := work(ctx, member)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil {
		if containerFailure(err) {
			return err
		}
		s.recordFailure("usage", withStage("scan_database_unit", err))
		s.schedule.postpone(axis+member, err)
		s.fruitless++
		*queue, *last = append((*queue)[1:], member), member
		return nil
	}
	switch step {
	case unitRead:
		return nil
	case unitSmaller:
		s.fruitless++
		return nil
	}
	delete(s.schedule.retries, axis+member)
	s.committed++
	s.schedule.relisted = false
	switch step {
	case unitDone, unitConfirmed:
		*queue, *last = (*queue)[1:], member
		if axis == historyUnit {
			s.confirmedHistory(member, step == unitDone)
		}
	case unitMoved:
		*queue, *last = append((*queue)[1:], member), member
	}
	return nil
}

// unitStep is what a unit did for its member.
type unitStep int

const (
	unitRead    unitStep = iota // nothing to commit yet, the member stays next
	unitSmaller                 // timed out, the member stays next with a smaller page
	unitMoved                   // committed, more to do behind the others
	unitDone
	unitConfirmed // nothing new, the member is done
)

func timedOut(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// historyUnit advances one member: it confirms the member's receipt, reads its
// head, or reads and commits one page.
func (s *pagedScan) historyUnit(ctx context.Context, key string) (unitStep, error) {
	mark, id := s.marks[key], s.sweep.Sweep.ID
	member := s.progress.Members[key]
	continued := member.Sweep == id
	confirm := usage.LogicalHistoryConfirm{Mark: mark, VerifiedToken: mark.CapturedToken, ResumeDigest: member.ResumeDigest, Upper: member.Upper}
	if continued && member.Done {
		return s.confirm(ctx, confirm)
	}
	var head historyHead
	if !continued {
		var known bool
		if head, known = s.schedule.heads[key]; !known {
			var err error
			if head, err = s.readHead(ctx, mark); err != nil {
				return unitRead, err
			}
			s.schedule.heads[key] = head
			if !(member.Reusable && member.Done && member.Sweep != "" && member.Sweep == s.sweep.Sweep.Prior && member.Object == hex.EncodeToString(s.sweep.Sweep.Object) && !head.Restored && head.Digest != "" &&
				head.Digest == member.Head && head.Upper == member.Upper && head.Resume == member.ResumeDigest) {
				return unitRead, nil
			}
			confirm.Reuse, confirm.Head = true, head.Digest
			return s.confirm(ctx, confirm)
		}
		member = usage.LogicalHistoryMember{Upper: head.Upper, Head: head.Digest}
	}
	rows := s.schedule.rows[key]
	if rows == 0 {
		rows = historyPageRows
	}
	bounded, cancel := s.schedule.bounded(ctx)
	page, err := s.database.source.pages.Page(bounded, mark, member.After, member.Upper, rows)
	cancel()
	if timedOut(ctx, err) && rows > 1 {
		s.schedule.rows[key] = rows / 2
		return unitSmaller, nil
	}
	if err != nil {
		return unitRead, err
	}
	page.Mark = mark
	if member.After == "" {
		page.FirstHead = member.Head
	}
	if page.Done && member.Head != "" {
		last, err := s.readHead(ctx, mark)
		if err != nil {
			return unitRead, err
		}
		page.LastHead = last.Digest
	}
	result, err := s.counted.CommitHistoryPage(ctx, s.sweep, page)
	if err != nil {
		return unitRead, err
	}
	s.admitted = true
	if s.databaseChanges == nil {
		s.databaseChanges = map[string]int{}
	}
	s.databaseChanges["imported"] += result.New
	s.databaseChanges["updated"] += result.Corrected
	s.databaseChanges["replaced"] += result.Corrected
	s.progress.Members[key] = usage.LogicalHistoryMember{Sweep: id, ResumeDigest: page.ResumeDigest, After: page.Through, Upper: page.Upper,
		Head: member.Head, Object: hex.EncodeToString(s.sweep.Sweep.Object), Done: page.Done, Reusable: result.Reusable}
	if page.Done {
		return unitDone, nil
	}
	return unitMoved, nil
}

func (s *pagedScan) confirm(ctx context.Context, confirm usage.LogicalHistoryConfirm) (unitStep, error) {
	if err := s.counted.ConfirmHistoryMember(ctx, s.sweep, confirm); err != nil {
		return unitRead, err
	}
	s.admitted = true
	return unitConfirmed, nil
}

// readHead returns an empty head when the member's head takes too long. Its
// range is still read, but no later sweep can reuse it.
func (s *pagedScan) readHead(ctx context.Context, mark ingest.LogicalMark) (historyHead, error) {
	bounded, cancel := s.schedule.bounded(ctx)
	defer cancel()
	head, err := s.database.source.pages.Head(bounded, mark)
	if timedOut(ctx, err) {
		return historyHead{}, nil
	}
	return head, err
}

// finalize reads a session again when its projection was refused, once: the
// stage it had is void, and a new view may be just as short-lived. After that
// the session waits like any other that failed.
func (s *pagedScan) finalize(ctx context.Context, key string) (unitStep, error) {
	var err error
	for range 2 {
		s.schedule.exclusive = s.exclusiveView()
		bounded, cancel := s.schedule.bounded(ctx)
		var commit func(context.Context) error
		commit, err = s.database.source.current.Read(bounded, s.sweep.LogicalRound, key)
		cancel()
		s.schedule.exclusive = nil
		if err == nil {
			err = commit(ctx)
		}
		if !errors.Is(err, store.ErrCurrentConflict) || ctx.Err() != nil {
			break
		}
	}
	return unitDone, err
}

// workload counts what a round has under way beside its database views.
type workload struct {
	mu              sync.Mutex
	active, started int
}

// begin returns the end of the work, which may be called more than once.
func (w *workload) begin() func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active++
	w.started++
	return sync.OnceFunc(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.active--
	})
}

// idle reports that nothing is under way, and how much ever was.
func (w *workload) idle() (started int, idle bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.started, w.active == 0
}

// exclusiveView starts the proof that a view had the machine budget to itself.
// The round must have nothing else under way from the first to the last moment.
// Load outside this process shows as a view that did not get a processor: a
// view that waited for one, or for the disk, says little about its session.
func (s *pagedScan) exclusiveView() func() bool {
	cpu := s.schedule.cpu
	if cpu == nil {
		cpu = func() time.Duration { return currentProcessResources().cpuTime }
	}
	started, idle := s.work.idle()
	since, used := s.schedule.clock(), cpu()
	return func() bool {
		now, still := s.work.idle()
		elapsed := s.schedule.clock().Sub(since)
		return idle && still && now == started && cpu()-used >= elapsed*exclusiveShare/100
	}
}

// yieldReason names what waits for the scan lock: a request, or a file source
// that changed after this round's discovery.
func (r *round) yieldReason(ctx context.Context) string {
	r.mu.RLock()
	waiting := r.cliObligation || len(r.appOwners) > 0
	r.mu.RUnlock()
	if waiting || r.waiting != nil && r.waiting() {
		return "waiting"
	}
	if r.sourcesChanged(ctx) {
		return "sources"
	}
	return ""
}

// sourcesChanged lists the file sources again, which finds both a longer file
// and a new one without an event. Its cost keeps the checks apart. A listing
// that fails proves nothing and counts as a change.
func (r *round) sourcesChanged(ctx context.Context) bool {
	started := time.Now()
	if started.Before(r.nextSourceCheck) {
		return false
	}
	sources, err := ingest.DiscoverWithMetrics(ctx, r.home, r.metrics)
	r.nextSourceCheck = time.Now().Add(10 * time.Since(started))
	return err != nil || ingest.FingerprintSources(sources) != r.discovered
}
