package scanruntime

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

// servingPublishAttempts bounds retries of one publication's generation conflict.
const servingPublishAttempts = 5

func acceptDomainInventory(ctx context.Context, db *store.Store, id string, sources []ingest.Source, sessions bool, at time.Time) error {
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
	domain := ingest.DomainUsage
	if sessions {
		domain = ingest.DomainSession
	}
	// A domain never commits a checkpoint for a source it is not served.
	sources = ingest.SourcesFor(domain, sources)
	marks := make([]store.InventorySource, 0, len(sources))
	for _, source := range sources {
		marks = append(marks, store.InventorySource{Path: source.Path, Identity: source.Identity, End: source.Size})
	}
	return db.AcceptInventory(ctx, id, epoch, marks, at)
}

func finishDomainInventory(db *store.Store, id string, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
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
func servingSourceBatches(sources []ingest.Source, now time.Time) [][]ingest.Source {
	local := now.In(time.Local)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	priority, history := []ingest.Source{}, []ingest.Source{}
	for _, source := range sources {
		recent := source.ModifiedAt >= start.UnixNano()
		for day := start.UTC(); day.Before(end.UTC()); day = day.Add(24 * time.Hour) {
			recent = recent || strings.Contains(source.Path, "/"+day.Format("2006/01/02")+"/")
		}
		if recent {
			priority = append(priority, source)
		} else {
			history = append(history, source)
		}
	}
	batches := [][]ingest.Source{}
	for _, group := range [][]ingest.Source{priority, history} {
		for len(group) > 0 {
			n := min(len(group), 64)
			batches = append(batches, group[:n:n])
			group = group[n:]
		}
	}
	return batches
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
		Failures: failures, ProofRound: r.proofs,
	})
	return err
}

func (r *round) failUsage(err error, duration int64) {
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

func (r *round) startServingProgress(total int) (usageProgress, sessionProgress servingDomainProgress) {
	domain := DomainProgress{State: "processing", Total: &total}
	r.mu.Lock()
	r.progress.Stage = "importing"
	r.progress.Usage, r.progress.Session = domain, domain
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
	r.mu.Unlock()
	return servingDomainProgress{base: domain, current: domain, publish: func(p DomainProgress) { r.setDomainProgress(true, p) }},
		servingDomainProgress{base: domain, current: domain, publish: func(p DomainProgress) { r.setDomainProgress(false, p) }}
}

// The caller owns the scan lock and both stores, and has sealed the accepted
// inventory.
func (r *round) executeServingDiscovered(ctx context.Context, stateRoot string, started time.Time, sources []ingest.Source, core, sessions *store.Store, cleanup *nativeCleanup) {
	fail := func(err error) {
		r.recordFailure("usage,session", err)
		r.setUsage(failedUsage(err, time.Since(started).Milliseconds()))
		r.setSession(failedSession(err, time.Since(started).Milliseconds()))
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
	for _, domain := range []struct {
		db      *store.Store
		session bool
	}{{core, false}, {sessions, true}} {
		if err := acceptDomainInventory(ctx, domain.db, r.inventoryID, sources, domain.session, started); err != nil {
			fail(withStage(domainStage("accept_inventory", domain.session), err))
			return
		}
	}
	service := usage.New(core, r.home)
	service.Failures, service.ProofRound = r.usageFailures, r.proofs
	service.PreparedSources = sources
	plan, err := service.PlanSources(ctx)
	if err != nil {
		fail(withStage("usage_inventory", err))
		return
	}
	fullInventory := plan.Inventory
	now := time.Now()
	if r.cacheNow != nil {
		now = r.cacheNow()
	}
	batches := orderClaudePrerequisites(plan, servingSourceBatches(sources, now))
	metadataOnly := false
	if len(fullInventory.Added)+len(fullInventory.Appended)+len(fullInventory.Mutated)+len(fullInventory.Removed) == 0 {
		unchanged, checkErr := session.PreparedSourcesUnchanged(ctx, sessions.DB, r.home, sources)
		if checkErr != nil && !ingest.IsSourceReadError(checkErr) {
			finishDomainInventory(core, r.inventoryID, checkErr)
			finishDomainInventory(sessions, r.inventoryID, checkErr)
			fail(withStage("unchanged_check", checkErr))
			return
		}
		if unchanged && len(sources) > 0 {
			batches = [][]ingest.Source{sources}
			metadataOnly = true
		}
	}
	nativeBoundary := len(cleanup.paths) > 0
	if nativeBoundary && len(batches) > 0 && r.beforeServingBatch != nil && ctx.Err() == nil {
		r.beforeServingBatch(0)
	}
	if err := cleanup.resolve(ctx, r.home, core, sessions, r.proofs, &fullInventory); err != nil {
		fail(withStage("native_cleanup", err))
		return
	}
	if len(cleanup.retry) != 0 {
		return
	}
	plan.Inventory = fullInventory
	if err := service.RegisterClaudeHistory(ctx, fullInventory); err != nil {
		fail(withStage("register_claude_history", err))
		return
	}
	changes := map[string]int{"files": len(sources)}
	if len(batches) == 0 {
		// No batch will call ScanInventory, but removed sources still require
		// detach/reconciliation before coverage can become complete 0/0.
		changes, err = service.ScanInventory(ctx, fullInventory)
		err = withStage("usage_removed_scan", err)
	}
	scan := session.ScanResult{Documents: cleanup.documents, Removed: cleanup.removed}
	var usageIssues, sessionIssues error
	usageProgress, sessionProgress := r.startServingProgress(len(sources))
	finishIngest := perftrace.Span(perftrace.IngestRead)
	unreadable := session.UnreadableSourcePaths(sources)
	var rereads *session.RereadRound
	if len(batches) > 1 {
		rereads = session.NewRereadRound(sessions.DB, sources)
		defer rereads.Close()
	}
	for index, batch := range batches {
		batchStage := func(step string) string { return fmt.Sprintf("batch %d of %d %s", index+1, len(batches), step) }
		if err = withStage(batchStage("start"), ctx.Err()); err != nil {
			break
		}
		if r.beforeServingBatch != nil && (index != 0 || !nativeBoundary && !cleanup.superseded) {
			r.beforeServingBatch(index)
		}
		if err = withStage(batchStage("start"), ctx.Err()); err != nil {
			break
		}
		coordinator := ingest.NewCoordinator(batch, ingest.Options{RequirePlans: true, Metrics: r.metrics})
		batchService := usage.New(core, r.home)
		batchService.PreparedSources = batch
		batchService.Coordinator = coordinator
		batchService.Failures, batchService.ProofRound = r.usageFailures, r.proofs
		batchService.CoverageInventoryID = r.inventoryID
		batchService.CoverageBatch = true
		batchService.Progress = usageRoundProgress{round: r, serving: &usageProgress}
		// Planning discovers differences using the full accepted set. Only this
		// batch's plans must be sealed before its shared reader can start.
		batchPaths := make([]string, 0, len(batch))
		for _, source := range ingest.DefaultRegistry().SourcesFor(ingest.DomainUsage, batch) {
			batchPaths = append(batchPaths, source.Path)
		}
		batchPlan, planErr := plan.PlanForCoordinator(ctx, coordinator, batchPaths, index == 0)
		err = withStage(batchStage("plan_usage"), planErr)
		var sessionCurrent bool
		if err == nil {
			sessionCurrent, err = planSessionScan(ctx, sessions, r.home, batch, coordinator, unreadable)
			err = withStage(batchStage("plan_session"), err)
		}
		if err != nil {
			coordinator.Close()
			break
		}
		coordinator.Start(ctx)
		catchup := r.planNativeCatchup(batch, batchPlan, sessionCurrent)
		var usageErr, sessionErr error
		var batchChanges map[string]int
		var batchScan session.ScanResult
		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			defer coordinator.ConsumerDone(ingest.ConsumerUsage)
			defer perftrace.Span(perftrace.ScanUsage)()
			batchChanges, usageErr = catchup.scanUsage(ctx, batchService, batchPlan)
		}()
		go func() {
			defer wait.Done()
			defer coordinator.ConsumerDone(ingest.ConsumerSession)
			defer perftrace.Span(perftrace.ScanSession)()
			batchScan, sessionErr = session.ScanWithOptions(ctx, sessions.DB, r.home, session.ScanOptions{
				PreparedSources: batch, Coordinator: coordinator, CoverageInventoryID: r.inventoryID,
				UnreadablePaths: unreadable,
				Batch:           true, Failures: r.sessionFailures, ProofRound: r.proofs, RereadRound: rereads,
				Progress: sessionRoundProgress{round: r, serving: &sessionProgress},
			})
			catchup.sessionFinished()
		}()
		wait.Wait()
		service.MergeHeldSources(batchService)
		coordinator.Close()
		if ingest.IsSourceReadError(usageErr) {
			usageIssues = errors.Join(usageIssues, usageErr)
			usageErr = nil
		}
		if ingest.IsSourceReadError(sessionErr) {
			sessionIssues = errors.Join(sessionIssues, sessionErr)
			sessionErr = nil
		}
		if usageErr != nil {
			err = withStage(batchStage("scan_usage"), usageErr)
			if sessionErr != nil {
				// The public outcome keeps the usage error; the session error
				// of the same batch is kept only in the private log.
				r.recordFailure("session", withStage(batchStage("scan_session"), sessionErr))
			}
			break
		}
		if sessionErr != nil {
			err = withStage(batchStage("scan_session"), sessionErr)
			break
		}
		usageProgress.finishBatch(len(batch))
		sessionProgress.finishBatch(len(batch))
		for key, value := range batchChanges {
			if key != "files" {
				changes[key] += value
			}
		}
		scan.Sources += batchScan.Sources
		scan.Documents += batchScan.Documents
		scan.Skipped += batchScan.Skipped
		metadataOnly = metadataOnly && usageIssues == nil && sessionIssues == nil && len(service.HeldSources()) == 0
		ready, checkErr := service.CheckClaudeHistory(ctx, fullInventory)
		if checkErr != nil {
			err = withStage(batchStage("claude_history"), checkErr)
			break
		}
		if !ready {
			metadataOnly = false
			continue
		}
		if metadataOnly {
			if err = withStage(batchStage("finish_usage_inventory"), finishUsageInventory(ctx, core, service, r.inventoryID, false, fullInventory)); err == nil {
				err = withStage(batchStage("finish_session_inventory"), finishAcceptedInventory(ctx, sessions, r.inventoryID, false))
			}
			if err != nil {
				break
			}
		}
		// Publish after this safe commit checkpoint, before any history body is
		// admitted. Neither a global terminal nor worker exit is required.
		finishBatchDerive := perftrace.Span(perftrace.ScanDerive)
		publication, publishErr := r.desktopService(stateRoot).PublishServingSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}, true)
		finishBatchDerive()
		if publishErr == nil {
			r.setServingPublication(publication)
		}
	}
	// Only the batch writers share the plan. Final session maintenance may
	// commit from other connections and needs no reservation from the plan.
	rereads.Close()
	if r.metrics != nil {
		finishIngest(append(r.metrics.Counts(), perftrace.Count{Key: "claude_dependency_body_bytes", Value: fullInventory.ClaudeDependencyBodyBytes()})...)
	}
	usageHeld := len(service.HeldSources()) > 0
	if err == nil {
		finishFinalize := perftrace.Span(perftrace.ScanUsage)
		err = withStage("finalize_usage", service.FinalizeInventory(ctx, fullInventory, usageIssues))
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
			err = session.FinalizeInventoryWithRound(ctx, sessions.DB, r.home, sources, r.proofs, r.sessionFailures)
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
	if err == nil && !metadataOnly {
		if usageNative != nil || sessionNative != nil {
			err = withStage("finish_native_inventory", errors.Join(
				core.FinishInventory(ctx, r.inventoryID, "partial"),
				sessions.FinishInventory(ctx, r.inventoryID, "partial"),
			))
		} else {
			err = withStage("finish_usage_inventory", finishUsageInventory(ctx, core, service, r.inventoryID, usageHeld, fullInventory))
			if err == nil {
				err = withStage("finish_session_inventory", finishAcceptedInventory(ctx, sessions, r.inventoryID, false))
			}
		}
	}
	if err == nil || errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		// Source identities were prepared when the usage inventory finished;
		// an unsettled pass left that inventory partial and retries next round.
		err = errors.Join(err, withStage("settle_and_classify", r.settleAndClassify(ctx, stateRoot, core, sessions, service)))
	}
	if err != nil {
		finishDomainInventory(core, r.inventoryID, err)
		finishDomainInventory(sessions, r.inventoryID, err)
		fail(err)
		return
	}
	r.setUsage(UsageResult{State: "completed", Changes: changes, Issues: ingest.SourceIssues(usageIssues, r.home), DurationMS: time.Since(started).Milliseconds()})
	r.setSession(SessionResult{State: "completed", Scan: scan, Issues: ingest.SourceIssues(sessionIssues, r.home), DurationMS: time.Since(started).Milliseconds()})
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

// publishFinalServing retries a publication raced by an unrelated commit, such
// as the App's parallel quota probe. It may be the round's only publication,
// and the App treats a bootstrap without one as a failed refresh.
func (r *round) publishFinalServing(ctx context.Context, stateRoot string) {
	publish := r.publishFullServing
	if publish == nil {
		publish = func(ctx context.Context, stateRoot string) (desktop.ServingSnapshot, error) {
			return r.desktopService(stateRoot).PublishServingSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}, false)
		}
	}
	for range servingPublishAttempts {
		publication, err := publish(ctx, stateRoot)
		if errors.Is(err, desktop.ErrServingChanged) {
			continue
		}
		if err == nil {
			r.setServingPublication(publication)
		}
		return
	}
}

func (r *round) setServingPublication(snapshot desktop.ServingSnapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.publication = &snapshot
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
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
	if len(r.appOwners) == 0 && !r.cliObligation && r.cancelWork != nil {
		r.pausing = true
		r.cancelWork()
	}
}

func localServingRequest(ctx context.Context, stateRoot, home string, scope Scope, now func() time.Time, progress func(Progress), app bool, publication func(desktop.ServingSnapshot)) (Result, error) {
	if !app && publication == nil {
		return localRequest(ctx, stateRoot, home, scope, now, progress)
	}
	localRounds.Lock()
	r, start, err := selectLocalRoundLocked(stateRoot, home, scope, now, publication != nil)
	if err != nil {
		localRounds.Unlock()
		return Result{}, err
	}
	id := newID()
	r.registerOwner(id, app)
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
