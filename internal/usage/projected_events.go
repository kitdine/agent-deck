package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// A partition retains pricing contributions, not transcript material. Reducers
// still own their distinct sets, medians, peaks and top rankings; cached daily
// averages or medians are never added together.
// Version 9 retains tree warnings and unmeasured response occurrences, which
// earlier payloads dropped, so those payloads are rebuilt.
const projectedEventAlgorithmVersion = 10

type projectedEvent struct {
	Pricing       *PricingReport `json:"request_pricing"`
	Event         Event          `json:"event"`
	Quality       string         `json:"quality"`
	Reason        string         `json:"reason"`
	Provider      string         `json:"provider"`
	SpendEligible bool           `json:"spend_eligible"`
	Result        Result         `json:"result"`
	PricingError  string         `json:"pricing_error,omitempty"`
	TreeScope     string         `json:"tree_scope,omitempty"`
	TreeWarning   string         `json:"tree_warning,omitempty"`
	// Unmeasured marks a response occurrence without a confirmed
	// measurement. It is not an event: it supplies only its tree warning.
	Unmeasured bool `json:"unmeasured,omitempty"`
}

type projectedEventPartition struct {
	Events   []projectedEvent `json:"events"`
	Checksum string           `json:"checksum"`
}

type projectedPricing func(storedEvent) (eventAttribution, Result, *PricingReport, error)

type presentationPricingWindow struct {
	RuleSet      string
	Start        time.Time
	End          time.Time
	treeWarnings []string
}

// PresentationDependencies closes the gaps in the coalescing derived
// revision. The serving revision covers events, sources (including hidden
// carriers), request facts, runs, bindings, routes, prices and tree evidence.
// Run intervals and the raw inventory state have no such trigger.
type PresentationDependencies struct {
	Generation     store.DerivedSnapshotGeneration
	UsageRevision  int64
	Coverage       store.SourceCoverage
	InventoryState string
	RunSources     string
}

func (r *ReportSnapshot) PresentationDependencies(ctx context.Context) (PresentationDependencies, error) {
	return presentationDependencies(ctx, r.store, r.read.tx)
}

// ReadPresentationDependencies validates a file without opening a rollout
// or materializing the report. A miss uses the report transaction instead.
func ReadPresentationDependencies(ctx context.Context, core *store.Store) (PresentationDependencies, error) {
	tx, err := core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PresentationDependencies{}, err
	}
	defer tx.Rollback()
	d, err := presentationDependencies(ctx, core, tx)
	if err != nil {
		return PresentationDependencies{}, err
	}
	return d, tx.Commit()
}

func presentationDependencies(ctx context.Context, core *store.Store, tx *sql.Tx) (PresentationDependencies, error) {
	var d PresentationDependencies
	g := &d.Generation
	err := tx.QueryRowContext(ctx, `SELECT d.epoch,d.revision,d.dirty,s.version,g.revision
FROM derived_snapshot_generation d JOIN schema_metadata s USING(singleton)
JOIN serving_generation g USING(singleton) WHERE d.singleton=1`).Scan(&g.Epoch, &g.Revision, &g.Dirty, &g.SchemaVersion, &d.UsageRevision)
	if err != nil {
		return d, err
	}
	d.Coverage, err = core.ReadSourceCoverageTx(ctx, tx)
	if err != nil {
		return d, err
	}
	if d.InventoryState, err = InventoryHeadState(ctx, tx, d.Coverage); err != nil {
		return d, err
	}
	// Order and length-delimit the exact bytes. Paths and hashes never
	// leave this read; only the digest enters private cache material.
	rows, err := tx.QueryContext(ctx, `SELECT r.run_id,r.path,r.start_offset,r.end_offset,r.start_hash,r.end_hash
FROM usage_run_sources r JOIN usage_runs u ON u.id=r.run_id
WHERE u.client='codex' AND r.end_offset>r.start_offset ORDER BY r.run_id,r.path`)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var id, start, end int64
		var path, prefix string
		var suffix sql.NullString
		if err := rows.Scan(&id, &path, &start, &end, &prefix, &suffix); err != nil {
			return d, err
		}
		fmt.Fprintf(h, "%d:%d:%d:%q:%q:%t:%q\n", id, start, end, path, prefix, suffix.Valid, suffix.String)
	}
	d.RunSources = hex.EncodeToString(h.Sum(nil))
	return d, rows.Err()
}

// InventoryHeadState distinguishes terminal states which intentionally
// share the same public coverage label, in either domain.
func InventoryHeadState(ctx context.Context, tx *sql.Tx, coverage store.SourceCoverage) (string, error) {
	// ReadSourceCoverageTx returns no ID for an absent table, absent head
	// or a head from an earlier database epoch. None is a current inventory.
	if coverage.InventoryID == "" {
		return "", nil
	}
	var state string
	err := tx.QueryRowContext(ctx, `SELECT state FROM inventory_runs WHERE inventory_id=?`, coverage.InventoryID).Scan(&state)
	return state, err
}

// presentationInputs follows a serving vector that moves under its tree
// capture, at most MaxTreeReadRetries times. The events, their pricing and
// the root warnings of one result always come from the same attempt.
func (s *Service) presentationInputs(ctx context.Context, from, to, now time.Time, incremental bool) (events []storedEvent, pricing projectedPricing, window presentationPricingWindow, err error) {
	err = rereadTree(func(attempt int) (err error) {
		events, pricing, window, err = s.presentationInputsOnce(ctx, from, to, now, incremental, attempt)
		return err
	})
	return events, pricing, window, err
}

func (s *Service) presentationInputsOnce(ctx context.Context, from, to, now time.Time, incremental bool, attempt int) ([]storedEvent, projectedPricing, presentationPricingWindow, error) {
	var plan *presentationPartitions
	if incremental && !s.Store.ReadOnly() {
		var err error
		if plan, err = s.preparePresentationPartitions(ctx, from, to); err != nil {
			return nil, nil, presentationPricingWindow{}, err
		}
	}
	read, graph, err := s.projectedReader().openWithTree(ctx, now.UTC(), true, attempt, nil)
	if err != nil {
		return nil, nil, presentationPricingWindow{}, err
	}
	defer read.tx.Rollback()
	var events []storedEvent
	var pricing projectedPricing
	var window presentationPricingWindow
	if plan == nil {
		events, pricing, window, err = s.presentationFacts(ctx, read, graph, from, to)
	} else {
		events, pricing, window, err = s.partitionInputs(ctx, read, graph, plan, now)
	}
	if err == nil {
		err = read.tx.Commit()
	}
	// A standalone read with nothing to publish is complete at the
	// verified snapshot. Later commits belong to the next read.
	if err == nil && plan != nil && len(plan.writes) != 0 {
		err = plan.publish(ctx, s.Store)
	}
	return events, pricing, window, err
}

func (s *Service) presentationFacts(ctx context.Context, read *pricingRead, graph usageTreeRead, from, to time.Time) ([]storedEvent, projectedPricing, presentationPricingWindow, error) {
	window := read.rules.presentationWindow()
	treeWarnings := map[string]bool{}
	s.eventsRangeReads.Add(1)
	events := []storedEvent{}
	// Occurrences include unmeasured responses, which add only their
	// warning, as they do in usage stats.
	err := read.visit(ctx, InvocationPricingFilter{From: from, To: to, occurrences: true}, func(event storedEvent, _ time.Time) error {
		if _, measured, warning := codexEventScope(event); !measured {
			if warning != "" {
				treeWarnings[warning] = true
			}
			return nil
		}
		graph.countRoot(&event, treeWarnings)
		events = append(events, event)
		return nil
	})
	if err != nil {
		return nil, nil, window, err
	}
	window.treeWarnings = treeReasons(treeWarnings)
	return events, read.signalPrice, window, nil
}

type presentationPartitions struct {
	from, to   time.Time
	partitions []store.UsagePartition
	revision   int64
	evidence   *PresentationDependencies
	writes     []store.UsagePartition
}

// Dirty revisions coalesce. Clear them all before opening the report,
// retaining the metadata revision that preceded the partition listing.
func (s *Service) preparePresentationPartitions(ctx context.Context, from, to time.Time) (*presentationPartitions, error) {
	if err := s.Store.FlushUsagePartitionInvalidations(ctx); err != nil {
		return nil, err
	}
	metadata, err := s.Store.UsageProjectionMetadataRevision(ctx)
	if err != nil {
		return nil, err
	}
	partitions, err := s.Store.UsagePartitions(ctx, from, to)
	if err != nil {
		return nil, err
	}
	for i, p := range partitions {
		if p.Dirty {
			revision, err := s.Store.BeginUsagePartition(ctx, p)
			if err != nil {
				return nil, err
			}
			partitions[i].Revision = revision
		}
	}
	return &presentationPartitions{from: from, to: to, partitions: partitions, revision: metadata}, nil
}

// The payloads were fetched before the pricing transaction. Validate the
// whole ordered key set against that transaction, including new days and
// unflushed invalidations. The Store publication checks use a live connection.
func (plan *presentationPartitions) checkSnapshot(ctx context.Context, read *pricingRead) error {
	var pending bool
	if err := read.tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_derived_invalidations)`).Scan(&pending); err != nil {
		return err
	}
	if pending || read.revision != plan.revision {
		return store.ErrUsagePartitionChanged
	}
	rows, err := read.tx.QueryContext(ctx, `SELECT client,model,day,revision,dirty FROM usage_derived_partitions
WHERE day>=? AND day<=? ORDER BY day,client,model`, plan.from.UTC().Format(time.DateOnly), plan.to.UTC().Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	expected := plan.partitions
	for rows.Next() {
		var p store.UsagePartition
		if err := rows.Scan(&p.Client, &p.Model, &p.Day, &p.Revision, &p.Dirty); err != nil {
			return err
		}
		if p.Dirty || len(expected) == 0 || p.Client != expected[0].Client || p.Model != expected[0].Model ||
			p.Day != expected[0].Day || p.Revision != expected[0].Revision {
			return store.ErrUsagePartitionChanged
		}
		expected = expected[1:]
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return store.ErrUsagePartitionChanged
	}
	return nil
}

func (plan *presentationPartitions) publish(ctx context.Context, db *store.Store) error {
	if err := db.CheckUsagePartitions(ctx, plan.from, plan.to, plan.partitions); err != nil {
		return err
	}
	if err := db.CheckUsageProjectionMetadata(ctx, plan.revision); err != nil {
		return err
	}
	// A changed non-owner or run interval need not mark the partitions
	// being published. Check it after leaving the report transaction. Each
	// payload also carries that transaction's identity, never a newer one.
	if plan.evidence != nil {
		current, err := ReadPresentationDependencies(ctx, db)
		if err != nil {
			return err
		}
		if current != *plan.evidence {
			return store.ErrUsagePartitionChanged
		}
	}
	for _, p := range plan.writes {
		if err := db.PublishUsagePartition(ctx, p, p.Revision, plan.revision, p.Version, p.Payload); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) partitionInputs(ctx context.Context, read *pricingRead, graph usageTreeRead, plan *presentationPartitions, now time.Time) ([]storedEvent, projectedPricing, presentationPricingWindow, error) {
	defer perftrace.Span(perftrace.UsageProjectedInputs)()
	window := read.rules.presentationWindow()
	treeWarnings := map[string]bool{}
	from, to, partitions := plan.from, plan.to, plan.partitions
	if err := plan.checkSnapshot(ctx, read); err != nil {
		return nil, nil, window, err
	}
	// Partitions cover every client, so they consume the full projection.
	// A window without a Codex partition still refuses evidence it cannot
	// prove: the projection could move a Codex response into the window.
	if err := read.requireCodex(ctx); err != nil {
		return nil, nil, window, err
	}
	// Bind the key to the same snapshot as the event stream. Both the
	// standalone and report readers must use the projected dependencies
	// whenever they consume a projected stream.
	var inputs PresentationDependencies
	if read.codex != nil {
		var err error
		inputs, err = presentationDependencies(ctx, s.Store, read.tx)
		if err != nil {
			return nil, nil, window, err
		}
		plan.evidence = &inputs
		// A new owner may have no physical day/model partition at all.
		// In that case the physical key set is not an enumeration oracle.
		keys := make(map[[3]string]bool, len(partitions))
		for _, p := range partitions {
			keys[[3]string{p.Client, p.Model, p.Day}] = true
		}
		for _, e := range read.codex.changes {
			at, err := time.Parse(time.RFC3339Nano, e.EventAt)
			if err != nil {
				return nil, nil, window, err
			}
			if !at.Before(from) && at.Before(to) && !keys[[3]string{e.Client, e.Model, at.UTC().Format("2006-01-02")}] {
				return s.presentationFacts(ctx, read, graph, from, to)
			}
		}
	} else if err := read.tx.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&inputs.Generation.Epoch); err != nil {
		return nil, nil, window, err
	}
	byKey := map[string]projectedEvent{}
	events := []storedEvent{}
	collect := func(values []projectedEvent) error {
		for _, value := range values {
			at, err := time.Parse(time.RFC3339Nano, value.Event.EventAt)
			if err != nil {
				return err
			}
			if at.Before(from) || !at.Before(to) {
				continue
			}
			if _, exists := byKey[value.Event.Key]; exists {
				return fmt.Errorf("duplicate projected event identity")
			}
			if value.Pricing != nil && value.Pricing.APIEquivalent.value == nil && value.Pricing.APIEquivalent.KnownAmount != nil {
				value.Pricing.APIEquivalent.value = knownPricingAmount(&value.Pricing.APIEquivalent)
			}
			if value.Unmeasured {
				if value.TreeWarning != "" {
					treeWarnings[value.TreeWarning] = true
				}
				continue
			}
			byKey[value.Event.Key] = value
			scope := value.TreeScope
			if scope == "" && value.TreeWarning != "" {
				scope = codexExecution
			}
			events = append(events, storedEvent{Event: value.Event, treeScope: scope, treeWarning: value.TreeWarning})
		}
		return nil
	}
	type partitionRebuild struct {
		index   int
		version string
	}
	var rebuilds []partitionRebuild
	for index, p := range partitions {
		if err := ctx.Err(); err != nil {
			return nil, nil, window, err
		}
		identity, _ := json.Marshal(struct {
			Algorithm, Parser int
			TreeEvidence      int
			Epoch             int64
			RuleSet           string
			WindowStart       time.Time
		}{projectedEventAlgorithmVersion, ParserVersion, session.CodexTreeParserVersion, inputs.Generation.Epoch, window.RuleSet, window.Start})
		if read.codex != nil {
			// Physical markers alone miss a hidden carrier, and a changed
			// span reprices ordinary rows even in another day/model.
			identity = append(identity, "/evidence"...)
			if p.Client == "codex" {
				identity = fmt.Appendf(identity, "/%d/%s", inputs.UsageRevision, inputs.RunSources)
			}
		}
		digest := sha256.Sum256(identity)
		version := hex.EncodeToString(digest[:])
		var values []projectedEvent
		if !p.Dirty && p.ActiveRevision == p.Revision && p.Version == version {
			var cached projectedEventPartition
			if json.Unmarshal(p.Payload, &cached) == nil {
				bytes, _ := json.Marshal(cached.Events)
				sum := sha256.Sum256(bytes)
				if cached.Checksum == hex.EncodeToString(sum[:]) && validProjectedEvents(cached.Events, p, now) {
					values = cached.Events
				}
			}
		}
		if values != nil {
			if err := collect(values); err != nil {
				return nil, nil, window, err
			}
			continue
		}
		rebuilds = append(rebuilds, partitionRebuild{index: index, version: version})
	}
	pendingBytes := 0
	for _, rebuild := range rebuilds {
		p := partitions[rebuild.index]
		start, err := time.Parse("2006-01-02", p.Day)
		if err != nil {
			return nil, nil, window, err
		}
		s.eventsRangeReads.Add(1)
		values := []projectedEvent{}
		hasCutoffEvent := false
		filter := InvocationPricingFilter{From: start, To: start.AddDate(0, 0, 1), Client: p.Client, Model: p.Model, occurrences: true}
		err = read.visitPage(ctx, filter, 0, 0, true, func(event storedEvent, at time.Time) error {
			hasCutoffEvent = hasCutoffEvent || at.Equal(now)
			scope, measured, warning := codexEventScope(event)
			if !measured {
				if warning != "" {
					occurrence := event.Event
					occurrence.SourcePath, occurrence.SourceOffset, occurrence.Facts, occurrence.Tokens = "", 0, nil, nil
					values = append(values, projectedEvent{Event: occurrence, TreeWarning: warning, Unmeasured: true})
				}
				return nil
			}
			a, priced, err := read.price(event, at)
			if err != nil {
				return err
			}
			contribution := event.Event
			contribution.SourcePath, contribution.SourceOffset, contribution.Facts = "", 0, nil
			legacy := priced.Legacy
			legacy.Tokens = nil // reducers use the event's canonical token components
			if scope == codexExecution {
				scope = ""
			}
			values = append(values, projectedEvent{
				Event: contribution, Quality: a.quality, Reason: a.reason, Provider: a.provider,
				SpendEligible: a.spendEligible, Result: legacy, PricingError: priced.LegacyError, Pricing: pricingContribution(priced),
				TreeScope: scope, TreeWarning: warning,
			})
			return nil
		})
		if err != nil {
			return nil, nil, window, err
		}
		bytes, err := json.Marshal(values)
		if err != nil {
			return nil, nil, window, err
		}
		sum := sha256.Sum256(bytes)
		payload, err := json.Marshal(projectedEventPartition{Events: values, Checksum: hex.EncodeToString(sum[:])})
		if err != nil {
			return nil, nil, window, err
		}
		// Oversized partitions remain correct but uncached; their full oracle
		// inputs never become a partially written active payload.
		if !hasCutoffEvent && pendingBytes+len(payload) <= 8<<20 {
			p.Version, p.Payload = rebuild.version, payload
			plan.writes = append(plan.writes, p)
			pendingBytes += len(payload)
		}
		if err := collect(values); err != nil {
			return nil, nil, window, err
		}
	}
	for i := range events {
		graph.countRoot(&events[i], treeWarnings)
	}

	sort.Slice(events, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, events[i].EventAt)
		b, _ := time.Parse(time.RFC3339Nano, events[j].EventAt)
		if !a.Equal(b) {
			return a.Before(b)
		}
		return events[i].Key < events[j].Key
	})
	pricing := func(event storedEvent) (eventAttribution, Result, *PricingReport, error) {
		v, ok := byKey[event.Key]
		if !ok {
			return eventAttribution{}, Result{}, nil, fmt.Errorf("missing projected event identity")
		}
		// UTC partitions may extend past a local-day or caller filter boundary.
		// Only a selected event may surface its deterministic pricing error.
		if v.PricingError != "" {
			return eventAttribution{}, Result{}, nil, errors.New(v.PricingError)
		}
		return eventAttribution{quality: v.Quality, reason: v.Reason, provider: v.Provider, spendEligible: v.SpendEligible}, v.Result, v.Pricing, nil
	}
	window.treeWarnings = treeReasons(treeWarnings)
	return events, pricing, window, nil
}

func validProjectedEvents(events []projectedEvent, p store.UsagePartition, now time.Time) bool {
	if events == nil {
		return false
	}
	seen := map[string]bool{}
	for _, v := range events {
		if v.Event.Client != p.Client || v.Event.Model != p.Model || len(v.Event.EventAt) < 10 || v.Event.EventAt[:10] != p.Day || seen[v.Event.Key] {
			return false
		}
		at, err := time.Parse(time.RFC3339Nano, v.Event.EventAt)
		if err != nil || at.Equal(now) || v.Pricing == nil && !v.Unmeasured {
			return false
		}
		seen[v.Event.Key] = true
	}
	return true
}
