package store

import (
	"context"
	"time"
)

// CodexRecountStatus is what telemetry status reports about the recount.
type CodexRecountStatus struct {
	// State is stopped, running, waiting or complete. It is complete only when
	// no thread has anything left to decide.
	State string `json:"state"`
	// AddedRequests counts the requests only telemetry recorded in threads that
	// also have a transcript.
	AddedRequests int64 `json:"added_requests"`
	// HeldRequests counts, by reason, what is recorded but not counted.
	HeldRequests map[string]int64 `json:"held_requests"`
	// AmbiguousShortfall is how many requests are certainly missing although
	// nothing says which.
	AmbiguousShortfall int64              `json:"ambiguous_shortfall"`
	DetailDifferences  int64              `json:"detail_differences"`
	Stops              []CodexRecountStop `json:"stops"`
}

// CodexRecountStop ends additions for one client version, or for all.
type CodexRecountStop struct {
	Scope     string `json:"scope"`
	Reason    string `json:"reason"`
	StoppedAt string `json:"stopped_at"`
}

// CodexRecountStatus reads the state of the recount. It is nil for a database
// from before the recount.
func (s *Store) CodexRecountStatus(ctx context.Context, now time.Time) (*CodexRecountStatus, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='codex_recount_state')`).Scan(&present); err != nil || !present {
		return nil, err
	}
	status := &CodexRecountStatus{State: "complete", Stops: []CodexRecountStop{}, HeldRequests: map[string]int64{}}
	for _, hold := range []codexHold{codexHoldWaiting, codexHoldSource, codexHoldLegacy, codexHoldGuardian, codexHoldAmbiguous, codexHoldSuspect, codexHoldVotes, codexHoldStopped} {
		status.HeldRequests[string(hold)] = 0
	}
	var rule int
	var seeded, running, waiting bool
	var held int64
	if err := tx.QueryRowContext(ctx, `SELECT rule,seeded,added,
		EXISTS(SELECT 1 FROM codex_recount_threads WHERE due_ms<=?) OR EXISTS(SELECT 1 FROM codex_recount_threads WHERE due_ms IS NULL AND (done<wanted OR more=1)),
		EXISTS(SELECT 1 FROM codex_recount_threads WHERE due_ms IS NOT NULL OR more=1 OR wait_inventory=1 OR wait_bucket=1 OR wait_votes=1),
		(SELECT COALESCE(sum(shortfall),0) FROM codex_recount_shortfalls),
		(SELECT COALESCE(sum(detail_differences),0) FROM codex_recount_threads),
		(SELECT count(*) FROM codex_recount_seats WHERE held=1)
		FROM codex_recount_state WHERE singleton=1`, now.UnixMilli()).
		Scan(&rule, &seeded, &status.AddedRequests, &running, &waiting, &status.AmbiguousShortfall, &status.DetailDifferences, &held); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT h.key,sum(h.value) FROM codex_recount_threads t,json_each(t.hold) h WHERE t.hold<>'{}' GROUP BY h.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var reason string
		var count int64
		if err := rows.Scan(&reason, &count); err != nil {
			return nil, err
		}
		if _, known := status.HeldRequests[reason]; known {
			status.HeldRequests[reason] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	status.HeldRequests[string(codexHoldAmbiguous)] += held
	stops, err := tx.QueryContext(ctx, `SELECT scope,reason,stopped_at FROM codex_recount_stops ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	defer stops.Close()
	for stops.Next() {
		var stop CodexRecountStop
		if err := stops.Scan(&stop.Scope, &stop.Reason, &stop.StoppedAt); err != nil {
			return nil, err
		}
		if stop.Scope == codexStopAll {
			stop.Scope = "all"
		}
		status.Stops = append(status.Stops, stop)
	}
	if err := stops.Err(); err != nil {
		return nil, err
	}
	waiting = waiting || status.AmbiguousShortfall > 0
	for reason, count := range status.HeldRequests {
		waiting = waiting || count > 0 && reason != string(codexHoldStopped)
	}
	switch {
	case len(status.Stops) != 0 || rule > codexRecountRule:
		status.State = "stopped"
	case !seeded || running:
		status.State = "running"
	case waiting:
		status.State = "waiting"
	}
	return status, nil
}
