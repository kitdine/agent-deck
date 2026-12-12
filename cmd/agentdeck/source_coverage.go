package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

type usageRangeReader interface {
	EarliestEventAt(context.Context) (*time.Time, error)
	EarliestSignalAt(context.Context) (*time.Time, error)
}

type usageReportQuery struct {
	service          *usage.Service
	opts             *commandOptions
	period, from, to string
	now              time.Time
	location         *time.Location
	storedOnly       bool
	stats            *usage.StatsOptions
	meta             *sessionSelectionMeta
}

type usageCommandReport struct {
	data     any
	asOf     time.Time
	warnings []string
	coverage store.SourceCoverage
	conflict bool
}

type usageReportReader func(context.Context, usageReportQuery) (usageCommandReport, error)

func (read usageReportReader) run(ctx context.Context, q usageReportQuery, scanErr error) (any, bool, []string, error) {
	report, err := read(ctx, q)
	if err != nil {
		return nil, false, nil, err
	}
	if q.meta != nil {
		report.data = withSessionSelection{data: report.data, meta: q.meta}
	}
	var warnings []string
	if scanErr != nil {
		warnings = append(warnings, usageWarningScanIncomplete)
	}
	warnings = append(warnings, report.warnings...)
	return report, scanErr != nil || report.conflict, warnings, nil
}

func (q usageReportQuery) window(ctx context.Context, reader usageRangeReader) (sessionorigin.Selection, error) {
	if q.stats == nil && q.period == "" {
		return sessionorigin.Selection{}, nil
	}
	from, to, err := resolveUsageRange(ctx, reader, q.period, q.from, q.to, q.now, q.location)
	return usageSelectionWindow(q.period, q.from, from, to), err
}

func (q usageReportQuery) options(window sessionorigin.Selection) (usage.StatsOptions, error) {
	options := *q.stats
	options.From, options.To = window.From, window.To
	if options.GroupBy == "auto" {
		options.GroupBy = automaticUsageGroup(options.From, options.To)
	}
	switch options.GroupBy {
	case "hour", "day", "week", "month":
		return options, nil
	default:
		return usage.StatsOptions{}, &inputError{err: fmt.Errorf("usage stats group-by must be auto, hour, day, week, or month")}
	}
}

func (q usageReportQuery) signals(window sessionorigin.Selection, sessions *usage.SessionFilter) usage.SignalOptions {
	return usage.SignalOptions{Period: q.period, From: window.From, To: window.To, Client: q.stats.Client, Sessions: sessions}
}

// The current CLI retains its stored ledger and standalone reads until
// all writers, readers and cache versions switch together.
func readStoredUsageReport(ctx context.Context, q usageReportQuery) (usageCommandReport, error) {
	s := q.service
	window, err := q.window(ctx, s)
	if err != nil {
		return usageCommandReport{}, err
	}
	var result usageCommandReport
	if q.stats == nil {
		result.data, err = s.SummaryRange(ctx, window.From, window.To)
	} else {
		options, optionErr := q.options(window)
		if optionErr != nil {
			return usageCommandReport{}, optionErr
		}
		var report usage.StatsReport
		report, err = s.Stats(ctx, options)
		if err == nil && q.meta != nil {
			var signals usage.SignalReport
			signals, err = scopedSignals(ctx, q.opts, s.Store, q.meta.EffectiveScope, options.Client, window, q.meta, func(ctx context.Context, sessions *usage.SessionFilter) (usage.SignalReport, error) {
				return s.Signals(ctx, q.signals(window, sessions))
			})
			report.Signals = &signals
		}
		result.data, result.warnings = report, report.Warnings
	}
	if err == nil && q.storedOnly {
		result.coverage, err = s.Store.ReadSourceCoverage(ctx)
	}
	return result, err
}

// A session selection may retry its attachment. Each attempt owns a new
// report, including the range, totals and coverage. No command output or
// selection metadata is published by the transaction callback.
func readProjectedUsageReport(ctx context.Context, q usageReportQuery) (usageCommandReport, error) {
	var result usageCommandReport
	read := func(ctx context.Context, sessions *usage.SessionFilter) (sessionorigin.Selection, error) {
		candidate := usageCommandReport{asOf: q.now}
		var window sessionorigin.Selection
		err := q.service.ReadReport(ctx, q.now, q.stats, func(snapshot *usage.ReportSnapshot) error {
			var err error
			window, err = q.window(ctx, snapshot)
			if err != nil {
				return err
			}
			if q.stats == nil {
				summary, err := snapshot.SummaryRange(ctx, window.From, window.To)
				if err != nil {
					return err
				}
				candidate.data, candidate.warnings = summary, summary.Warnings
			} else {
				options, err := q.options(window)
				if err != nil {
					return err
				}
				stats, err := snapshot.Stats(ctx, options)
				if err != nil {
					return err
				}
				if q.meta != nil {
					signals, err := snapshot.Signals(ctx, q.signals(window, sessions))
					if err != nil {
						return err
					}
					stats.Signals = &signals
				}
				candidate.data, candidate.warnings = stats, stats.Warnings
			}
			candidate.conflict = slices.Contains(candidate.warnings, sessionTreeResponseConflict)
			if q.storedOnly {
				candidate.coverage, err = snapshot.SourceCoverage(ctx)
			}
			return err
		})
		if err == nil {
			result = candidate
		}
		return window, err
	}
	if q.meta == nil {
		_, err := read(ctx, nil)
		return result, err
	}
	propose := func() (sessionorigin.Selection, error) {
		// Only an indexed, data-dependent selection needs a preliminary
		// window. Its result is checked against the actual report below.
		if q.period != "all" || q.from != "" || q.to != "" {
			return q.window(ctx, nil)
		}
		var window sessionorigin.Selection
		err := q.service.ReadReport(ctx, q.now, nil, func(snapshot *usage.ReportSnapshot) error {
			var err error
			window, err = q.window(ctx, snapshot)
			return err
		})
		return window, err
	}
	if err := scopedSignalReport(ctx, q.opts, q.service.Store, q.meta.EffectiveScope, q.stats.Client, q.meta, propose, read); err != nil {
		return usageCommandReport{}, err
	}
	return result, nil
}

func sourceCoverageWarning(state string) string {
	switch state {
	case "complete":
		return ""
	case "partial":
		return "source_coverage_partial"
	case "update_pending":
		return "source_update_pending"
	default:
		return "source_coverage_unknown"
	}
}
