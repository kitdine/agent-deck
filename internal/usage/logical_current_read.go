package usage

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// LogicalCurrentStatus is what the current axis can say about one session or,
// for LogicalCurrentTotals, about several.
type LogicalCurrentStatus string

const (
	LogicalCurrentReady       LogicalCurrentStatus = "current"
	LogicalCurrentPending     LogicalCurrentStatus = currentPending
	LogicalCurrentUnavailable LogicalCurrentStatus = currentUnavailable
	LogicalCurrentAbsent      LogicalCurrentStatus = currentAbsent
)

// LogicalCurrentSession is one session of a slot. Unknown counts are nil, both
// a whole set and one column of it.
type LogicalCurrentSession struct {
	Key string
	// Session is empty for a listed session that nothing was read of yet.
	Session                 string
	ProjectID, ProjectLabel string
	Status                  LogicalCurrentStatus
	Reason                  string
	// Cumulative and Attributed come from one view, and only a current session
	// has them. ObservedAt is when that view was read, VerifiedAt when the
	// session was last found unchanged.
	Cumulative, Attributed *NativeTokens
	ObservedAt, VerifiedAt string
	// Retained is what the session has counted and its database no longer had:
	// at ObservedAt for a current session, at RetainedAt when a complete list
	// confirmed it absent. It is unknown for every other session.
	Retained   *NativeTokens
	RetainedAt string
	// Last is the last finalization of a session that is not current.
	Last *LogicalCurrentSnapshot
	// Retry is what failed attempts committed.
	Retry LogicalCurrentRetry
	// Head, Object, and ResumeDigest are what an unchanged session's check must
	// match. They are empty if only a new finalization makes it current.
	Head, Object, ResumeDigest string
}

// LogicalCurrentSnapshot is a finalization that is no longer proven current.
type LogicalCurrentSnapshot struct {
	ObservedAt                       string
	Cumulative, Attributed, Retained NativeTokens
}

// LogicalCurrentTotals adds up a set of sessions.
type LogicalCurrentTotals struct {
	// Status is the worst of the sessions that are not absent, and never
	// current for an unknown roster.
	Status LogicalCurrentStatus
	// Pending and Unavailable count sessions by that status. They are nil if
	// the roster is unknown, because sessions may be missing from the set.
	Pending, Unavailable *int
	// Comparable sessions have a column that both Cumulative and Attributed
	// know; each column adds up only sessions that know it on both sides. The
	// other sessions that are not absent are NotComparable. A column without a
	// comparable session is nil, or zero for a known roster without sessions.
	Comparable, NotComparable int
	Cumulative, Attributed    NativeTokens
	// Retained adds up the known retained sets, also of absent sessions. It is
	// nil without one, or zero for a known roster without sessions.
	Retained NativeTokens
	// VerifiedAt is the earliest check of the comparable sessions.
	VerifiedAt string
}

// LogicalCurrentView is the committed current axis of one slot.
type LogicalCurrentView struct {
	// RosterKnown reports that Sessions has every session of the last list
	// that a round accepted completely. It is false after a round could not
	// read the slot, after a restore, and once that list is reclaimed.
	RosterKnown bool
	Sessions    []LogicalCurrentSession
}

// Totals adds up the whole slot.
func (v LogicalCurrentView) Totals() LogicalCurrentTotals {
	return SumLogicalCurrent(v.Sessions, v.RosterKnown)
}

// ReadLogicalCurrent reads the current axis of an OpenCode slot in the caller's
// read transaction, so that it comes from the same view as the history the
// caller reports beside it. It never sees staged records. It says nothing about
// the slot's history: store.ReadOpenCodeHistory and the counted usage do, and
// neither changes with what is current.
func ReadLogicalCurrent(ctx context.Context, tx *sql.Tx, container ingest.Container) (LogicalCurrentView, error) {
	if container.Client != sourceid.OpenCode || container.Slot == "" {
		return LogicalCurrentView{}, ErrLogicalWrite
	}
	var view LogicalCurrentView
	var inventory string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(max(k.inventory_id),'') FROM domain_coverage_heads h JOIN inventory_runs r USING(inventory_id)
	  JOIN derived_snapshot_generation d ON d.singleton=1 AND d.epoch=r.epoch
	  JOIN inventory_containers k ON k.inventory_id=r.inventory_id AND k.client=?1 AND k.container_slot=?2 AND k.state IN ('pending','admitted','complete')
	  JOIN logical_container_registrations c ON c.client=k.client AND c.container_slot=k.container_slot AND c.lineage=k.lineage WHERE h.singleton=1`,
		container.Client, container.Slot).Scan(&inventory)
	if err != nil {
		return LogicalCurrentView{}, err
	}
	view.RosterKnown = inventory != ""
	sets, err := readCurrentSets(ctx, tx, container.Slot)
	if err != nil {
		return LogicalCurrentView{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.source_key,coalesce(f.session_id,''),coalesce(s.current_project_id,''),coalesce(s.current_project_label,''),
	    s.current_generation,s.current_status,s.current_reason,coalesce(s.current_observed_at,''),coalesce(s.current_verified_at,''),
	    s.cumulative_input,s.cumulative_output,s.cumulative_reasoning,s.cumulative_cache_read,s.cumulative_cache_write,s.current_retry,
	    coalesce(json_extract(s.head_evidence,'$.current.state'),''),coalesce(json_extract(s.head_evidence,'$.current.head'),''),
	    coalesce(json_extract(s.head_evidence,'$.current.object'),''),coalesce(json_extract(s.head_evidence,'$.current.resume'),''),
	    EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=?1 AND c.source_path=s.source_key)
	  FROM opencode_session_state s LEFT JOIN usage_source_files f ON f.path=s.source_key WHERE s.container_slot=?2
	  UNION ALL SELECT c.source_path,'','','',0,'pending','','','',NULL,NULL,NULL,NULL,NULL,'{}','','','','',1 FROM source_domain_checkpoints c
	    WHERE c.inventory_id=?1 AND c.container_client=?3 AND c.container_slot=?2 AND NOT EXISTS(SELECT 1 FROM opencode_session_state s WHERE s.source_key=c.source_path)
	  ORDER BY 1`, inventory, container.Slot, container.Client)
	if err != nil {
		return LogicalCurrentView{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var session LogicalCurrentSession
		var status, retry, proven string
		var generation int64
		var listed bool
		total := NativeTokens{}
		if err := rows.Scan(&session.Key, &session.Session, &session.ProjectID, &session.ProjectLabel, &generation, &status, &session.Reason, &session.ObservedAt, &session.VerifiedAt,
			&total.Input, &total.Output, &total.Reasoning, &total.CacheRead, &total.CacheWrite, &retry,
			&proven, &session.Head, &session.Object, &session.ResumeDigest, &listed); err != nil {
			return LogicalCurrentView{}, err
		}
		if err := json.Unmarshal([]byte(retry), &session.Retry); err != nil {
			return LogicalCurrentView{}, err
		}
		session.settle(status, proven, view.RosterKnown, listed)
		attributed, retained := sets[currentSet{session.Key, "current", generation}], sets[currentSet{session.Key, "retained", generation}]
		if generation == 0 {
			attributed, retained = nil, nil
		} else {
			attributed, retained = cmp.Or(attributed, zeroTokens()), cmp.Or(retained, zeroTokens())
		}
		switch {
		case session.Status == LogicalCurrentReady:
			session.Cumulative, session.Attributed, session.Retained, session.RetainedAt = &total, attributed, retained, session.ObservedAt
		case generation > 0:
			session.Last = &LogicalCurrentSnapshot{ObservedAt: session.ObservedAt, Cumulative: total, Attributed: *attributed, Retained: *retained}
		}
		if session.Status == LogicalCurrentAbsent {
			session.Retained, session.RetainedAt = cmp.Or(sets[currentSet{session.Key, "retained", 0}], zeroTokens()), session.VerifiedAt
		}
		if session.Status != LogicalCurrentReady {
			session.ObservedAt, session.VerifiedAt = "", ""
		}
		view.Sessions = append(view.Sessions, session)
	}
	return view, rows.Err()
}

// settle decides what the committed status proves now.
func (s *LogicalCurrentSession) settle(status, proven string, rosterKnown, listed bool) {
	s.Status = LogicalCurrentStatus(status)
	pending := func(reason string) { s.Status, s.Reason = LogicalCurrentPending, reason }
	switch {
	case (status == currentFinalized || status == currentAbsent) && proven != status:
		pending(currentUnproven)
	case status == currentAbsent:
		if rosterKnown && listed {
			pending(currentReappeared)
		}
	case rosterKnown && !listed:
		pending(currentAbsenceUnconfirmed)
	case status == currentFinalized:
		s.Status = LogicalCurrentReady
	case status == currentPending && s.Reason == "":
		s.Reason = currentNotFinalized
	}
	if proven != currentFinalized {
		s.Head, s.Object, s.ResumeDigest = "", "", ""
	}
}

func zeroTokens() *NativeTokens {
	return &NativeTokens{Input: new(int64), Output: new(int64), Reasoning: new(int64), CacheRead: new(int64), CacheWrite: new(int64)}
}

// currentSet names a published set of records.
type currentSet struct {
	key, kind  string
	generation int64
}

// readCurrentSets adds up each session's published attributed and retained
// records, and the retained ones of a confirmed absence. A column is unknown if
// one record does not know it. A set without records is not in the map.
func readCurrentSets(ctx context.Context, tx *sql.Tx, slot string) (map[currentSet]*NativeTokens, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.source_key,r.record_kind,r.generation,
	    CASE WHEN count(tokens_input)=count(*) THEN sum(tokens_input) END,CASE WHEN count(tokens_output)=count(*) THEN sum(tokens_output) END,
	    CASE WHEN count(tokens_reasoning)=count(*) THEN sum(tokens_reasoning) END,CASE WHEN count(tokens_cache_read)=count(*) THEN sum(tokens_cache_read) END,
	    CASE WHEN count(tokens_cache_write)=count(*) THEN sum(tokens_cache_write) END
	  FROM opencode_session_state s CROSS JOIN opencode_record_state r ON r.record_kind IN ('current','retained') AND r.source_key=s.source_key AND r.generation IN (0,s.current_generation)
	  WHERE s.container_slot=? AND (r.record_kind='retained' OR r.classification=?) GROUP BY r.source_key,r.record_kind,r.generation`, slot, LogicalCurrentAttributed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sets := map[currentSet]*NativeTokens{}
	for rows.Next() {
		var set currentSet
		var sum NativeTokens
		if err := rows.Scan(&set.key, &set.kind, &set.generation, &sum.Input, &sum.Output, &sum.Reasoning, &sum.CacheRead, &sum.CacheWrite); err != nil {
			return nil, err
		}
		sets[set] = &sum
	}
	return sets, rows.Err()
}

func (n *NativeTokens) columns() [5]**int64 {
	return [5]**int64{&n.Input, &n.Output, &n.Reasoning, &n.CacheRead, &n.CacheWrite}
}

// SumLogicalCurrent adds up sessions of one slot, such as a project's.
// rosterKnown is the view's: without it, sessions may be missing from the set.
func SumLogicalCurrent(sessions []LogicalCurrentSession, rosterKnown bool) LogicalCurrentTotals {
	totals := LogicalCurrentTotals{Status: LogicalCurrentReady}
	var pending, unavailable, active int
	add := func(sum **int64, value int64) {
		if *sum == nil {
			*sum = new(int64)
		}
		**sum += value
	}
	for _, session := range sessions {
		if session.Retained != nil {
			for i, value := range session.Retained.counts() {
				if value != nil {
					add(totals.Retained.columns()[i], *value)
				}
			}
		}
		if session.Status == LogicalCurrentAbsent {
			continue
		}
		active++
		switch session.Status {
		case LogicalCurrentPending:
			pending++
		case LogicalCurrentUnavailable:
			unavailable++
		}
		comparable := false
		if session.Cumulative != nil && session.Attributed != nil {
			attributed := session.Attributed.counts()
			for i, value := range session.Cumulative.counts() {
				if value != nil && attributed[i] != nil {
					comparable = true
					add(totals.Cumulative.columns()[i], *value)
					add(totals.Attributed.columns()[i], *attributed[i])
				}
			}
		}
		if !comparable {
			totals.NotComparable++
			continue
		}
		totals.Comparable++
		if totals.VerifiedAt == "" || session.VerifiedAt < totals.VerifiedAt {
			totals.VerifiedAt = session.VerifiedAt
		}
	}
	switch {
	case unavailable > 0:
		totals.Status = LogicalCurrentUnavailable
	case pending > 0 || !rosterKnown:
		totals.Status = LogicalCurrentPending
	}
	if rosterKnown {
		totals.Pending, totals.Unavailable = &pending, &unavailable
		if active == 0 {
			totals.Cumulative, totals.Attributed = *zeroTokens(), *zeroTokens()
		}
		if len(sessions) == 0 {
			totals.Retained = *zeroTokens()
		}
	}
	return totals
}
