package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// These two types become aliases of ingest.UsageReplayGroup and
// ingest.UsageReplayMember once that package defines them. This is their only
// declaration, and the fields are the same.
type (
	// UsageReplayGroup binds one full read of a source to every affected
	// session. Its checkpoint names only the last session of the source.
	UsageReplayGroup struct {
		Key      sourceid.Key
		Sessions []UsageReplayMember
	}
	// UsageReplayMember is one session's captured request and the complete set
	// of sources that must be read before the request ends.
	UsageReplayMember struct {
		Capture ingest.UsageReplayCapture
		Members []sourceid.Key
	}
)

var errReplayGroupIncomplete = errors.New("incomplete usage replay group")

// ErrReplayUnbound reports a source that holds a session with an open replay
// request that is not bound to the source's read. No later read binds it by
// itself, because it is not the source's last session. A scan returns this
// after the facts of the source are committed, without its coverage, and keeps
// every request: the caller has to dispatch the requests of all its sessions
// and promote them as one group.
var ErrReplayUnbound = fmt.Errorf("usage replay requests are not bound to the read of their source: %w", ingest.ErrSourceChanged)

// PromoteReplayGroup is PromoteReplay for a source that holds several
// sessions. Call it at the same point, for every such source of a closure,
// also when another member of the closure was promoted on its own. The source
// is read from its start, and the transaction that commits its facts,
// checkpoint and coverage clears the requests of all sessions or of none.
//
// A stale or incomplete group is refused and changes nothing, with
// ErrReplayUnbound when it leaves out a session of the source that has an open
// request. Repeating a group is idempotent, and a group with other sessions
// extends the first. A group of one session is valid, and unlike PromoteReplay
// it need not be the last one of the source.
func (p *SourcePlan) PromoteReplayGroup(ctx context.Context, group UsageReplayGroup) error {
	path := group.Key.Stored
	d, ok := p.sources[path]
	if !ok || p.Inventory.Entries[d.index].sourceKey() != group.Key {
		return fmt.Errorf("unknown usage plan member %q", path)
	}
	entry := &p.Inventory.Entries[d.index]
	capture := func(session string) (ingest.UsageReplayCapture, error) {
		return ingest.CaptureUsageReplay(ctx, p.service.Store.DB, group.Key, session)
	}
	if len(group.Sessions) == 0 {
		return errReplayGroupIncomplete
	}
	promoted := make(map[string]bool, len(group.Sessions))
	next := make([]UsageReplayMember, 0, len(group.Sessions))
	for _, member := range group.Sessions {
		session := member.Capture.Session
		if session == "" || promoted[session] || !member.Capture.Pending() || !slices.Contains(member.Members, group.Key) {
			return errReplayGroupIncomplete
		}
		current, err := capture(session)
		if err != nil {
			return err
		}
		if current != member.Capture {
			return ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
		}
		promoted[session] = true
		next = append(next, UsageReplayMember{Capture: current, Members: slices.Clone(member.Members)})
	}
	for _, earlier := range entry.replayGroup {
		if promoted[earlier.Capture.Session] {
			continue
		}
		// The source is not read yet, so the read also answers what was
		// requested since the earlier promotion.
		current, err := capture(earlier.Capture.Session)
		if err != nil {
			return err
		}
		promoted[earlier.Capture.Session] = true
		next = append(next, UsageReplayMember{Capture: current, Members: earlier.Members})
	}
	if open, err := unansweredReplay(ctx, p.service.Store.DB, group.Key, next); err != nil {
		return err
	} else if len(open) > 0 {
		return ingest.SourceFailure(entry.source(), ErrReplayUnbound)
	}

	d.body, d.replay = true, true
	p.sources[path] = d
	entry.forceReplay = true
	entry.plannedReplay = nil
	entry.replayGroup = next
	// Another source of these sessions may be read on its own. Its checkpoint
	// does not show that this one is still outstanding.
	for _, member := range next {
		for _, key := range member.Members {
			other, ok := p.sources[key.Stored]
			if !ok {
				continue
			}
			target := &p.Inventory.Entries[other.index]
			closure := maps.Clone(target.replayClosure)
			if closure == nil {
				closure = map[string][]sourceid.Key{}
			}
			closure[member.Capture.Session] = member.Members
			target.replayClosure = closure
		}
	}
	return nil
}

// verifyReplayGroup refuses a source when any request of its group changed.
func verifyReplayGroup(ctx context.Context, q usageQueryer, entry InventoryEntry) error {
	for _, member := range entry.replayGroup {
		current, err := ingest.CaptureUsageReplay(ctx, q, entry.sourceKey(), member.Capture.Session)
		if err != nil {
			return err
		}
		if current != member.Capture {
			return ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
		}
	}
	return nil
}

// unansweredReplay lists the sessions the source holds whose request is open
// and was captured by none of the members.
func unansweredReplay(ctx context.Context, q usageQueryer, key sourceid.Key, members []UsageReplayMember) (open []string, err error) {
	sessions := make([]string, 0, len(members))
	for _, member := range members {
		sessions = append(sessions, member.Capture.Session)
	}
	raw, err := json.Marshal(sessions)
	if err != nil {
		return nil, err
	}
	var list string
	err = q.QueryRowContext(ctx, `SELECT json_group_array(p.target_key) FROM usage_replay_pending p
	  WHERE p.client=?1 AND p.domain='usage' AND p.target_kind='session' AND p.target_key NOT IN (SELECT value FROM json_each(?3))
	    AND NOT EXISTS(SELECT 1 FROM json_each(p.completed_sources) WHERE value=?2)
	    AND (EXISTS(SELECT 1 FROM usage_events e WHERE e.client=?1 AND e.session_id=p.target_key AND e.source_path=?2)
	      OR EXISTS(SELECT 1 FROM usage_source_files s WHERE s.path=?2 AND s.session_id=p.target_key))`,
		key.Client, key.Stored, string(raw)).Scan(&list)
	if err == nil {
		err = json.Unmarshal([]byte(list), &open)
	}
	return open, err
}

// completeReplay clears the requests this read answers, in the transaction
// that commits the source. It clears none and reports false when the source
// also holds a session whose request was not captured before the read: ending
// the source's own request would leave that one without a reader.
//
// The request captured before the read stays bound to it when a session that
// was appended since is the last one by now. A last session that only this
// read discovered is bound by the next one. Any other session is unbound.
func (p *preparedSource) completeReplay(ctx context.Context, tx *sql.Tx, session string) (answered bool, err error) {
	key := p.entry.sourceKey()
	capture := p.pendingReplay
	members := p.entry.replayGroup
	closure, known := p.entry.replayClosure[capture.Session]
	if len(members) == 0 && capture.SessionGeneration != 0 && capture.Session != session {
		read, holders, err := p.replayHolders(ctx, tx, capture.Session)
		if err != nil {
			return false, err
		}
		if !read {
			capture.SessionGeneration = 0
		} else if !known {
			closure, known = holders, true
		}
	}
	switch {
	case len(members) > 0:
		err = verifyReplayGroup(ctx, tx, p.entry)
	case capture.SessionGeneration == 0:
		known = false
	default:
		members = []UsageReplayMember{{Capture: capture, Members: closure}}
		if known {
			err = verifyUsageReplay(ctx, tx, p.entry, capture)
		}
	}
	if err != nil {
		return false, err
	}
	if open, err := unansweredReplay(ctx, tx, key, members); err != nil || len(open) > 0 {
		p.unbound = slices.ContainsFunc(open, func(other string) bool { return other != session })
		return false, err
	}
	if len(p.entry.replayGroup) == 0 && !known {
		return true, ingest.CompleteUsageReplay(ctx, tx, key, capture)
	}
	return true, completeReplayMembers(ctx, tx, key, members)
}

// replayHolders reports whether this read covered a session that is not the
// last one of the source, and every source known to hold usage of it. No
// checkpoint names the session for this source any more.
func (p *preparedSource) replayHolders(ctx context.Context, tx *sql.Tx, session string) (read bool, holders []sourceid.Key, err error) {
	key := p.entry.sourceKey()
	read = p.checkpoint.found && p.checkpoint.session == session ||
		slices.ContainsFunc(p.events, func(event Event) bool { return event.SessionID == session })
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT s.path FROM usage_events e JOIN usage_source_files s ON s.path=e.source_path
	  WHERE e.client=? AND e.session_id=? AND s.changed_at>=0 ORDER BY s.path`, key.Client, session)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		holder := key
		if err := rows.Scan(&holder.Stored); err != nil {
			return false, nil, err
		}
		if holder.Stored != key.Stored {
			holders = append(holders, holder)
		}
	}
	return read, append(holders, key), rows.Err()
}

// replayClosureMembers returns the authoritative dependencies of a captured
// session request, read in the transaction that would end it.
//
// Placeholder: it knows only what the caller passed. The change-set planner
// also stores the members of a request, and its reader of the stored, still
// open ones of the same generation replaces this body.
func replayClosureMembers(_ context.Context, _ *sql.Tx, _ sourceid.Client, member UsageReplayMember) ([]sourceid.Key, error) {
	return member.Members, nil
}

// completeReplayMembers ends the source's own request, records the source as
// read for every session, and ends a session's request once all its
// dependencies were read: its authoritative closure and, as for a single
// session, every source whose checkpoint names the session by now. The caller
// verified the captures in tx.
func completeReplayMembers(ctx context.Context, tx *sql.Tx, key sourceid.Key, members []UsageReplayMember) error {
	for _, member := range members {
		if member.Capture.SourceGeneration != 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM usage_replay_pending
			  WHERE client=? AND domain='usage' AND target_kind='source' AND target_key=? AND generation=?`,
				key.Client, key.Stored, member.Capture.SourceGeneration); err != nil {
				return err
			}
		}
		if member.Capture.SessionGeneration == 0 {
			continue
		}
		closure, err := replayClosureMembers(ctx, tx, key.Client, member)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_replay_pending SET completed_sources=json_insert(completed_sources,'$[#]',?)
		  WHERE target_kind='session' AND generation=?`, key.Stored, member.Capture.SessionGeneration); err != nil {
			return err
		}
		dependencies := make([]string, 0, len(closure))
		for _, dependency := range closure {
			dependencies = append(dependencies, dependency.Stored)
		}
		raw, err := json.Marshal(dependencies)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM usage_replay_pending WHERE target_kind='session' AND generation=?1
		  AND NOT EXISTS(SELECT 1 FROM (SELECT value AS path FROM json_each(?2)
		      UNION SELECT path FROM usage_source_files WHERE session_id=?3 AND COALESCE(client,'') IN ('',?4)) AS d
		    WHERE d.path NOT IN (SELECT value FROM json_each(usage_replay_pending.completed_sources)))`,
			member.Capture.SessionGeneration, string(raw), member.Capture.Session, key.Client); err != nil {
			return err
		}
	}
	return nil
}
