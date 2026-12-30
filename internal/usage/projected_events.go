package usage

import (
	"context"
	"crypto/sha256"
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
// Version 11 retains native model identity and proved project membership.
const projectedEventAlgorithmVersion = 11

type projectedEvent struct {
	Pricing       *PricingReport   `json:"request_pricing"`
	Mapping       *MappedModel     `json:"model_mapping,omitempty"`
	Event         Event            `json:"event"`
	Project       *openCodeProject `json:"opencode_project,omitempty"`
	Quality       string           `json:"quality"`
	Reason        string           `json:"reason"`
	Provider      string           `json:"provider"`
	SpendEligible bool             `json:"spend_eligible"`
	Result        Result           `json:"result"`
	PricingError  string           `json:"pricing_error,omitempty"`
	TreeScope     string           `json:"tree_scope,omitempty"`
	TreeWarning   string           `json:"tree_warning,omitempty"`
	// Unmeasured marks a response occurrence without a confirmed
	// measurement. It is not an event: it supplies only its tree warning.
	Unmeasured bool `json:"unmeasured,omitempty"`
}

type projectedEventPartition struct {
	Events   []projectedEvent `json:"events"`
	Checksum string           `json:"checksum"`
}

type projectedPricing func(storedEvent) (eventAttribution, Result, *PricingReport, *MappedModel, error)

type presentationPricingWindow struct {
	RuleSet         string
	Start           time.Time
	End             time.Time
	treeWarnings    []string
	openCodeHistory *OpenCodeHistoryCoverage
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
	if incremental && !s.Store.ReadOnly() {
		if err := s.Store.FlushUsagePartitionInvalidations(ctx); err != nil {
			return nil, nil, presentationPricingWindow{}, err
		}
	}
	read, err := s.openPricingRead(ctx, now.UTC())
	if err != nil {
		return nil, nil, presentationPricingWindow{}, err
	}
	defer read.tx.Rollback()
	window := read.rules.presentationWindow()
	treeWarnings := map[string]bool{}
	if !incremental || s.Store.ReadOnly() {
		graph, err := s.readVerifiedTree(ctx, read, attempt, nil)
		if err != nil {
			return nil, nil, window, err
		}
		s.eventsRangeReads.Add(1)
		events := []storedEvent{}
		// Occurrences include unmeasured responses, which add only their
		// warning, as they do in usage stats.
		err = read.visit(ctx, InvocationPricingFilter{From: from, To: to, occurrences: true, projects: true}, func(event storedEvent, _ time.Time) error {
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
		fullPricing := func(event storedEvent) (eventAttribution, Result, *PricingReport, *MappedModel, error) {
			at, err := time.Parse(time.RFC3339Nano, event.EventAt)
			if err != nil {
				return eventAttribution{}, Result{}, nil, nil, err
			}
			a, p, err := read.price(event, at)
			if err != nil {
				return a, Result{}, nil, nil, err
			}
			return a, p.Legacy, pricingContribution(p), mappedInvocation(p), legacyPricingError(p)
		}
		window.treeWarnings = treeReasons(treeWarnings)
		window.openCodeHistory, err = read.openCodeHistoryCoverage(ctx, "")
		if err != nil {
			return nil, nil, window, err
		}
		return events, fullPricing, window, read.tx.Commit()
	}
	defer perftrace.Span(perftrace.UsageProjectedInputs)()
	generation, err := s.Store.DerivedSnapshotGeneration(ctx)
	if err != nil {
		return nil, nil, window, err
	}
	partitions, err := s.Store.UsagePartitions(ctx, from, to)
	if err != nil {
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
			events = append(events, storedEvent{Event: value.Event, project: value.Project, treeScope: scope, treeWarning: value.TreeWarning})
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
		}{projectedEventAlgorithmVersion, ParserVersion, session.CodexTreeParserVersion, generation.Epoch, window.RuleSet, window.Start})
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
		revision, err := s.Store.BeginUsagePartition(ctx, p)
		if err != nil {
			return nil, nil, window, err
		}
		partitions[index].Revision = revision
		rebuilds = append(rebuilds, partitionRebuild{index: index, version: version})
	}
	if len(rebuilds) > 0 {
		// A dirty partition coalesces writes without bumping its revision.
		// Open the event snapshot after every Begin has made its partition
		// clean, so any later write invalidates this build's revision.
		revision := read.revision
		if err := read.tx.Rollback(); err != nil {
			return nil, nil, window, err
		}
		read, err = s.openPricingRead(ctx, now.UTC())
		if err != nil {
			return nil, nil, window, err
		}
		defer read.tx.Rollback()
		if read.revision != revision {
			return nil, nil, window, store.ErrUsagePartitionChanged
		}
	}
	for _, rebuild := range rebuilds {
		p := partitions[rebuild.index]
		start, err := time.Parse("2006-01-02", p.Day)
		if err != nil {
			return nil, nil, window, err
		}
		s.eventsRangeReads.Add(1)
		values := []projectedEvent{}
		hasCutoffEvent := false
		filter := InvocationPricingFilter{From: start, To: start.AddDate(0, 0, 1), Client: p.Client, Model: p.Model, occurrences: true, projects: p.Client == openCodeUsageClient}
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
				Mapping: mappedInvocation(priced), Project: event.project, TreeScope: scope, TreeWarning: warning,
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
		if !hasCutoffEvent && len(payload) <= 8<<20 {
			if err := s.Store.PublishUsagePartition(ctx, p, p.Revision, read.revision, rebuild.version, payload); err != nil {
				return nil, nil, window, err
			}
		}
		if err := collect(values); err != nil {
			return nil, nil, window, err
		}
	}
	if err := s.Store.CheckUsagePartitions(ctx, from, to, partitions); err != nil {
		return nil, nil, window, err
	}
	if err := s.Store.CheckUsageProjectionMetadata(ctx, read.revision); err != nil {
		return nil, nil, window, err
	}
	// Keep the cached events unbound to a topology until the final pricing
	// snapshot is known. A write before a dirty partition begins can be
	// included safely, with the tree of that same read.
	graph, err := s.readVerifiedTree(ctx, read, attempt, nil)
	if err != nil {
		return nil, nil, window, err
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
	pricing := func(event storedEvent) (eventAttribution, Result, *PricingReport, *MappedModel, error) {
		v, ok := byKey[event.Key]
		if !ok {
			return eventAttribution{}, Result{}, nil, nil, fmt.Errorf("missing projected event identity")
		}
		// UTC partitions may extend past a local-day or caller filter boundary.
		// Only a selected event may surface its deterministic pricing error.
		if v.PricingError != "" {
			return eventAttribution{}, Result{}, nil, nil, errors.New(v.PricingError)
		}
		return eventAttribution{quality: v.Quality, reason: v.Reason, provider: v.Provider, spendEligible: v.SpendEligible}, v.Result, v.Pricing, v.Mapping, nil
	}
	window.treeWarnings = treeReasons(treeWarnings)
	window.openCodeHistory, err = read.openCodeHistoryCoverage(ctx, "")
	if err != nil {
		return nil, nil, window, err
	}
	return events, pricing, window, read.tx.Commit()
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
