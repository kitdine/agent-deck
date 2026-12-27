package scanruntime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Keep both complete plans through finalization. In particular, Unobserved
// requires a removal proof and FactRepairs is not a body-read decision.
type changeSet struct {
	usage           *usage.SourcePlan
	groups          func(context.Context, ingest.UsageReplayGroup) error
	sessions        session.SourcePlan
	live            map[ingest.Domain][]ingest.Source
	captured        []ingest.Source
	sessionsPending map[string][]ingest.ReplayCapture
	companions      companionPlan
}

func planChanges(ctx context.Context, registry *ingest.Registry, captured []ingest.Source, home string, service *usage.Service, index *sql.DB, promoteGroup usageGroupPromotion) (*changeSet, error) {
	c := &changeSet{captured: captured, live: make(map[ingest.Domain][]ingest.Source), sessionsPending: make(map[string][]ingest.ReplayCapture)}
	var err error
	if service != nil {
		c.live[ingest.DomainUsage] = registry.SourcesFor(ingest.DomainUsage, captured)
		service.PreparedSources = c.live[ingest.DomainUsage]
		c.usage, err = service.PlanSources(ctx)
		if promoteGroup != nil {
			c.groups = func(ctx context.Context, group ingest.UsageReplayGroup) error {
				return promoteGroup(c.usage, ctx, group)
			}
		}
		if err != nil {
			return nil, err
		}
		if err := c.resumeUsageGroups(ctx, service.Store.DB); err != nil {
			return nil, err
		}
	}
	if index != nil {
		c.live[ingest.DomainSession] = registry.SourcesFor(ingest.DomainSession, captured)
		c.sessions, err = session.PlanSources(ctx, index, home, c.live[ingest.DomainSession])
		if err != nil {
			return nil, err
		}
		if err := c.loadSessionReplay(ctx, index); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type bodyWork struct {
	source         ingest.Source
	usage, session bool
}

// One entry per discovery, even when both consumers need the body.
func (c *changeSet) bodies() []bodyWork {
	var work []bodyWork
	for _, s := range c.captured {
		u := c.usage != nil && c.usage.NeedsBody(s.Path) && c.companions.admitted(s.Path)
		index := c.sessions.NeedsScan[s.Path] || len(c.sessionsPending[s.Path]) > 0 && c.sessions.Deferred[s.Path] == nil
		if u || index {
			work = append(work, bodyWork{s, u, index})
		}
	}
	return work
}

// Both consumers still seal their own plans. Skip the absent consumer even
// when its domain has no entry for this format.
func bodyCoordinator(work []bodyWork, options ingest.Options) *ingest.Coordinator {
	sources := make([]ingest.Source, len(work))
	for i, w := range work {
		sources[i] = w.source
	}
	options.RequirePlans = true
	co := ingest.NewCoordinator(sources, options)
	for _, w := range work {
		if !w.usage {
			co.Skip(w.source.Path, ingest.ConsumerUsage)
		}
		if !w.session {
			co.Skip(w.source.Path, ingest.ConsumerSession)
		}
	}
	return co
}

type logicalChanges struct {
	manifest ingest.DomainManifest
	live     []ingest.LogicalMark
	absent   []sourceid.Key
}

// active contains only previously active members, never historical facts.
// The writer must still revalidate the container before applying the diff.
func enumerateChanges(ctx context.Context, registry *ingest.Registry, snapshot ingest.LogicalSnapshot, capture ingest.ContainerCapture, domain ingest.Domain, active []ingest.LogicalMark) (logicalChanges, error) {
	var diff logicalChanges
	f, ok := registry.Resolve(capture.Client, capture.FormatID)
	if !ok || f.Kind != sourceid.DBSession || !f.Serves(domain) || capture.Generation == "" {
		return logicalChanges{}, ingest.ErrSourceChanged
	}
	seen := map[sourceid.Key]bool{}
	manifest, err := snapshot.Enumerate(ctx, domain, func(m ingest.LogicalMark) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.Key.Client != capture.Client || m.Key.Kind != f.Kind || m.Key.Stored == "" || m.Domain != domain || m.Lineage != capture.Lineage || m.Generation != capture.Generation || m.CapturedToken == "" || seen[m.Key] {
			return ingest.ErrSourceChanged
		}
		seen[m.Key] = true
		diff.live = append(diff.live, m)
		return nil
	})
	if err != nil {
		return logicalChanges{}, err
	}
	if manifest != ingest.NewDomainManifest(domain, diff.live) {
		return logicalChanges{}, ingest.ErrSourceChanged
	}
	diff.manifest = manifest
	switch capture.State {
	case ingest.KnownLineage, ingest.FirstAdmission:
		if capture.Lineage == "" || capture.State == ingest.FirstAdmission && len(diff.live) == 0 {
			return logicalChanges{}, ingest.ErrSourceChanged
		}
	case ingest.ObservedEmpty:
		if capture.Lineage != "" || len(diff.live) != 0 {
			return logicalChanges{}, ingest.ErrSourceChanged
		}
	default:
		return logicalChanges{}, ingest.ErrSourceChanged
	}
	if capture.State == ingest.KnownLineage {
		for _, m := range active {
			if err := ctx.Err(); err != nil {
				return logicalChanges{}, err
			}
			if m.Domain == domain && m.Lineage == capture.Lineage && m.Key.Client == capture.Client && m.Key.Kind == f.Kind && !seen[m.Key] {
				diff.absent = append(diff.absent, m.Key)
				seen[m.Key] = true
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return logicalChanges{}, err
	}
	return diff, nil
}

type replayTarget struct {
	client  sourceid.Client
	session string
}

// Only explicit evidence links expand a closure. An ordinary append alone
// must not replay every representation of its session.
type replayRequest struct {
	target replayTarget
	reason ingest.ReplayReason
	digest string
}

// The caller must fall back to the full safe plan on unresolved identity.
var errFullReplayRequired = errors.New("incomplete replay dependency scope")

// rows includes committed, newly discovered and missing representations.
// A source associated with multiple sessions connects their dependency sets.
func replayClosure(ctx context.Context, r *ingest.Registry, domain ingest.Domain, rows []ingest.SourceRow, root replayTarget) ([]ingest.DependencySet, error) {
	bySession := map[string][]ingest.SourceRow{}
	byKey := map[sourceid.Key][]string{}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		bySession[row.Session] = append(bySession[row.Session], row)
		if row.Session != "" {
			byKey[row.Key] = append(byKey[row.Key], row.Session)
		}
	}
	// Receipts must not depend on SQL row order.
	for key := range byKey {
		slices.Sort(byKey[key])
	}
	queue := []string{root.session}
	// Traverse the bipartite graph. A shared file is a single edge
	// between the owner and all newly reached sessions. Re-entering a
	// session through a different file closes a cycle.
	reached := map[string]bool{root.session: true}
	expanded := map[sourceid.Key]bool{}
	var sets []ingest.DependencySet
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := queue[0]
		queue = queue[1:]
		deps := r.Dependencies(root.client, id, domain, bySession[id])
		if !deps.Complete {
			return nil, errFullReplayRequired
		}
		deps.Members = slices.Compact(deps.Members)
		sets = append(sets, deps)
		for _, key := range deps.Members {
			if expanded[key] {
				continue
			}
			expanded[key] = true
			adjacent := map[string]bool{}
			for _, other := range byKey[key] {
				if other == id || adjacent[other] {
					continue
				}
				adjacent[other] = true
				if reached[other] {
					return nil, errFullReplayRequired
				}
				reached[other] = true
				queue = append(queue, other)
			}
		}
	}
	return sets, nil
}

// Task 6 implements this on *usage.SourcePlan. Until the writer can bind
// the whole group to its coverage transaction, refuse targeted registration.
// Use the method expression (*usage.SourcePlan).PromoteReplayGroup when
// wiring Task 6. Go checks the concrete signature at that call site.
type usageGroupPromotion func(*usage.SourcePlan, context.Context, ingest.UsageReplayGroup) error

// This is a partial round, not permission to certify a full replay
// through a writer that only knows the checkpoint's last session.
var errReplayGroupUnsupported = errors.New("usage writer cannot commit archive replay groups")

func sharedArchives(sets []ingest.DependencySet) map[sourceid.Key]bool {
	seen := map[sourceid.Key]bool{}
	shared := map[sourceid.Key]bool{}
	for _, set := range sets {
		for _, key := range set.Members {
			if seen[key] {
				shared[key] = true
			}
			seen[key] = true
		}
	}
	return shared
}

// A request is durably dispatched before either writer may consume it.
// Keep one receipt per root and reason, not one per scan. Only hashes enter
// settings. A changed dependency set (including late discovery), evidence
// or session index epoch is a new request for that domain.
func dispatchReceipt(req replayRequest, sets []ingest.DependencySet, epoch int64) (string, string, error) {
	identity, err := json.Marshal([]any{req.target.client, req.target.session, req.reason, sets[0].Domain})
	if err != nil {
		return "", "", err
	}
	proof, err := json.Marshal([]any{req.digest, sets, epoch})
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("scan.replay.%x", sha256.Sum256(identity)), fmt.Sprintf("%x", sha256.Sum256(proof)), nil
}

// dispatchUsageReplay is the usage-only admission path. A missing group
// writer is partial: commit the request first so another process can resume
// it, but do not permit a last-checkpoint-only writer to certify the round.
func (c *changeSet) dispatchUsageReplay(ctx context.Context, core *store.Store, r *ingest.Registry, rows []ingest.SourceRow, req replayRequest) error {
	sets, err := replayClosure(ctx, r, ingest.DomainUsage, rows, req.target)
	if err != nil {
		return err
	}
	return c.dispatchUsageSets(ctx, core, r, sets, req)
}

func (c *changeSet) dispatchUsageSets(ctx context.Context, core *store.Store, r *ingest.Registry, sets []ingest.DependencySet, req replayRequest) error {
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := registerUsageRequest(ctx, tx, r, sets, req); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return c.refreshReplay(ctx, core.DB, sets)
}

// Every stored member list is bound again, also that of a single session: a
// session appended since the dispatch may be the last one of its source by
// now. A source that holds yet another request stays unbound. Its scan still
// counts usage and reports usage.ErrReplayUnbound until a new dispatch.
func (c *changeSet) resumeUsageGroups(ctx context.Context, db *sql.DB) error {
	sets, err := ingest.PendingReplaySets(ctx, db, ingest.DomainUsage)
	if err != nil {
		return err
	}
	if c.groups == nil && len(sharedArchives(sets)) == 0 {
		return nil
	}
	if err := c.refreshReplay(ctx, db, sets); !errors.Is(err, usage.ErrReplayUnbound) {
		return err
	}
	return nil
}

// Call under scan.lock. Preflight both closures before any write. A crash
// before the session receipt commits leaves its idempotent pending marks;
// once acknowledged, a retry only recaptures outstanding generations.
func (c *changeSet) dispatchReplay(ctx context.Context, core, index *store.Store, r *ingest.Registry, rows []ingest.SourceRow, req replayRequest) error {
	u, err := replayClosure(ctx, r, ingest.DomainUsage, rows, req.target)
	if err != nil {
		return err
	}
	s, err := replayClosure(ctx, r, ingest.DomainSession, rows, req.target)
	if err != nil {
		return err
	}
	epoch, err := index.SessionIndexEpoch(ctx)
	if err != nil {
		return err
	}
	if err := c.dispatchUsageSets(ctx, core, r, u, req); err != nil {
		return err
	}
	key, value, err := dispatchReceipt(req, s, epoch)
	if err != nil {
		return err
	}
	sent, err := alreadyDispatched(ctx, core.DB, key, value)
	if err != nil {
		return err
	}
	if !sent {
		tx, err := index.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Reset completion even if an old request is still pending in the
		// index from before its epoch changed. Retries within this epoch agree.
		req.digest = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s", epoch, req.digest))))
		if err := markReplaySets(ctx, tx, r, s, req); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if _, err := core.DB.ExecContext(ctx, saveReplayReceipt, key, value); err != nil {
			return err
		}
	}
	return c.refreshReplay(ctx, index.DB, s)
}

const saveReplayReceipt = "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value"

func alreadyDispatched(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key, value string) (bool, error) {
	var sent bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=? AND value=?)", key, value).Scan(&sent)
	return sent, err
}

func registerUsageRequest(ctx context.Context, tx *sql.Tx, r *ingest.Registry, sets []ingest.DependencySet, req replayRequest) error {
	key, value, err := dispatchReceipt(req, sets, 0)
	if err != nil {
		return err
	}
	sent, err := alreadyDispatched(ctx, tx, key, value)
	if err != nil {
		return err
	}
	if sent {
		// A receipt proves dispatch only. Older writers could settle a
		// session before its newly discovered members had checkpoints.
		for _, deps := range sets {
			current, err := ingest.CaptureReplay(ctx, tx, sourceid.Key{Client: deps.Client}, deps.Session, ingest.DomainUsage)
			if err != nil {
				return err
			}
			if current.SessionGeneration != 0 {
				if len(deps.Members) > 0 {
					if err := ingest.BindReplayMembers(ctx, tx, deps, current.SessionGeneration); err != nil {
						return err
					}
				}
				continue
			}
			members, err := json.Marshal(deps.Members)
			if err != nil {
				return err
			}
			var outstanding bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(
    SELECT 1 FROM usage_replay_pending p JOIN json_each(?) m ON p.target_key=json_extract(m.value,'$.Stored')
    WHERE p.client=? AND p.domain='usage' AND p.target_kind='source' AND p.evidence_digest=?
    AND EXISTS(SELECT 1 FROM json_each(p.reasons) WHERE value=?))`, string(members), deps.Client, req.digest, req.reason).Scan(&outstanding)
			if err != nil {
				return err
			}
			if outstanding {
				if err := markReplaySets(ctx, tx, r, []ingest.DependencySet{deps}, req); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := markReplaySets(ctx, tx, r, sets, req); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, saveReplayReceipt, key, value)
	return err
}

// registerReplay is for single-domain work. Cross-domain producers must use
// dispatchReplay to persist the session receipt as well. The registry
// expands committed rows; additionally mark uncommitted discoveries. An
// empty closure keeps only its session request. Never resurrect a member
// already completed in this generation on retry.
func registerReplay(ctx context.Context, tx *sql.Tx, r *ingest.Registry, domain ingest.Domain, rows []ingest.SourceRow, request replayRequest) ([]ingest.DependencySet, error) {
	sets, err := replayClosure(ctx, r, domain, rows, request.target)
	if err != nil {
		return nil, err
	}
	if domain == ingest.DomainUsage {
		return sets, registerUsageRequest(ctx, tx, r, sets, request)
	}
	return sets, markReplaySets(ctx, tx, r, sets, request)
}

func markReplaySets(ctx context.Context, tx *sql.Tx, r *ingest.Registry, sets []ingest.DependencySet, request replayRequest) error {
	domain := sets[0].Domain
	var err error
	for _, deps := range sets {
		var prior ingest.ReplayCapture
		if len(deps.Members) > 0 {
			prior, err = ingest.CaptureReplay(ctx, tx, sourceid.Key{Client: deps.Client}, deps.Session, domain)
			if err != nil {
				return err
			}
		}
		if err := r.MarkSessionReplayWithEvidence(ctx, tx, deps.Client, deps.Session, domain, request.reason, request.digest); err != nil {
			return err
		}
		if len(deps.Members) == 0 {
			continue
		}
		current, err := ingest.CaptureReplay(ctx, tx, sourceid.Key{Client: deps.Client}, deps.Session, domain)
		if err != nil {
			return err
		}
		if err := ingest.BindReplayMembers(ctx, tx, deps, current.SessionGeneration); err != nil {
			return err
		}
		renewed := current.SessionGeneration != prior.SessionGeneration
		for _, key := range deps.Members {
			cap, err := ingest.CaptureReplay(ctx, tx, key, deps.Session, domain)
			if err != nil {
				return err
			}
			if cap.SessionGeneration != 0 && (cap.SourceGeneration == 0 || renewed) {
				if err := ingest.MarkReplayWithEvidence(ctx, tx, key, domain, request.reason, request.digest); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Recover existing requests independently of the evidence producer. The
// session index may associate a single source with several sessions.
func (c *changeSet) loadSessionReplay(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT p.client,p.target_key,'' FROM session_replay_pending p
 WHERE p.domain='session' AND p.target_kind='source'
 UNION ALL
 SELECT p.client,m.source_path,m.session_id FROM session_replay_pending p
 JOIN session_metadata m ON m.client=p.client AND m.session_id=p.target_key
 WHERE p.domain='session' AND p.target_kind='session'
 AND NOT EXISTS(SELECT 1 FROM json_each(p.completed_sources) WHERE value=m.source_path)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var sets []ingest.DependencySet
	for rows.Next() {
		var key sourceid.Key
		var id string
		if err := rows.Scan(&key.Client, &key.Stored, &id); err != nil {
			return err
		}
		sets = append(sets, ingest.DependencySet{Client: key.Client, Session: id, Domain: ingest.DomainSession, Members: []sourceid.Key{key}})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	explicit, err := ingest.PendingReplaySets(ctx, db, ingest.DomainSession)
	if err != nil {
		return err
	}
	return c.refreshReplay(ctx, db, append(sets, explicit...))
}

// Refresh after registration commits, before batch slicing and sealing.
// Missing members retain their requests but never get a body or cursor.
func (c *changeSet) refreshReplay(ctx context.Context, db *sql.DB, sets []ingest.DependencySet) error {
	if len(sets) == 0 {
		return nil
	}
	domain := sets[0].Domain
	live := make(map[string]string, len(c.live[domain]))
	for _, s := range c.live[domain] {
		live[s.Path] = s.Client
	}
	var shared map[sourceid.Key]bool
	groups := map[sourceid.Key][]ingest.UsageReplayMember{}
	if domain == ingest.DomainUsage {
		shared = sharedArchives(sets)
		if len(shared) > 0 && c.groups == nil {
			return errReplayGroupUnsupported
		}
	}
	for _, deps := range sets {
		if deps.Domain != domain {
			return ingest.ErrReplayDomainUnsupported
		}
		for _, key := range deps.Members {
			if live[key.Stored] != string(key.Client) {
				continue
			}
			cap, err := ingest.CaptureReplay(ctx, db, key, deps.Session, domain)
			if err != nil {
				return err
			}
			if domain == ingest.DomainUsage {
				if cap.Pending() {
					// The checkpoint may name another session than this one.
					if shared[key] || c.groups != nil {
						groups[key] = append(groups[key], ingest.UsageReplayMember{Capture: cap, Members: slices.Clone(deps.Members)})
						continue
					}
					if _, err := c.usage.PromoteReplay(ctx, key.Stored); err != nil {
						return err
					}
				}
				continue
			}
			pending := slices.DeleteFunc(c.sessionsPending[key.Stored], func(old ingest.ReplayCapture) bool { return old.Session == cap.Session })
			if cap.Pending() {
				pending = append(pending, cap)
			}
			c.sessionsPending[key.Stored] = pending
		}
	}
	var unbound error
	for key, members := range groups {
		err := c.groups(ctx, ingest.UsageReplayGroup{Key: key, Sessions: members})
		if errors.Is(err, usage.ErrReplayUnbound) {
			unbound = errors.Join(unbound, err)
		} else if err != nil {
			return err
		}
	}
	return unbound
}

// Call only after this member's facts and coverage succeeded in tx.
// Usage's source writer already does this for its own captured generation.
func (c *changeSet) completeSessionReplay(ctx context.Context, tx *sql.Tx, r *ingest.Registry, key sourceid.Key) error {
	for _, capture := range c.sessionsPending[key.Stored] {
		if err := r.CompleteReplay(ctx, tx, key, capture, ingest.DomainSession); err != nil {
			return err
		}
	}
	return nil
}

type companionState uint8

const (
	companionUnread companionState = iota
	companionComplete
	companionUnproven // consumed at this generation, still partial
)

// Companion items come from discovery, committed history and unresolved
// evidence, including records no longer on disk. A terminal item has already
// been adjudicated at this generation and needs no further body read.
type companionItem struct {
	key        sourceid.Key
	target     replayTarget
	generation string
	state      companionState
	// proof identifies the committed ordinary evidence for this session.
	// Discovery supplies the current version; persisted verdicts keep the
	// version at adjudication, even when the companion bytes are unchanged.
	proof string
}

// A nil session list means the ordinary source still needs parsing. A
// non-nil empty list proves it belongs to none of the affected sessions.
type ordinaryIndex struct {
	sessions  []string
	committed bool
}

type companionPlan struct {
	items      []companionItem
	reconsider map[int]bool
	ordinary   map[sourceid.Key]ordinaryIndex
}

// Merge before selecting bodies. A missing path can still have unresolved
// evidence; an identical item reported by two selectors is one obligation.
func planCompanions(ordinary map[sourceid.Key]ordinaryIndex, discovered, historical, unresolved []companionItem) companionPlan {
	plan := companionPlan{ordinary: ordinary, reconsider: map[int]bool{}}
	type identity struct {
		key        sourceid.Key
		target     replayTarget
		generation string
	}
	byID := make(map[identity]int)
	live := make(map[identity]bool, len(discovered))
	for groupIndex, group := range [][]companionItem{discovered, historical, unresolved} {
		for _, item := range group {
			id := identity{item.key, item.target, item.generation}
			if groupIndex == 0 {
				live[id] = true
			}
			if i, ok := byID[id]; ok {
				current := &plan.items[i]
				if live[id] && current.proof != "" && current.proof != item.proof {
					if item.state != companionUnread {
						plan.reconsider[i] = true
					}
					continue
				}
				// Without current proof, the durable unresolved input takes
				// precedence over historical success even at another proof version.
				if item.state > current.state || groupIndex == 2 && item.proof != current.proof && item.state == companionUnread {
					*current = item
				}
				continue
			}
			byID[id] = len(plan.items)
			plan.items = append(plan.items, item)
		}
	}
	return plan
}

// Keep a file out of a body batch until every nonterminal item in that
// file is eligible. A historical item never synthesizes a live source.
func (p companionPlan) admitted(path string) bool {
	found, work := false, false
	for _, item := range p.items {
		if item.key.Stored != path {
			continue
		}
		found = true
		if item.state == companionUnread {
			if !p.ready(item) {
				return false
			}
			work = true
		}
	}
	return !found || work
}

// Register missing ordinary evidence and newly eligible rechecks. Unknown ownership
// needs a source mark, never a guessed session mark. After commit, refresh
// these sets and parse the selected ordinary sources before testing ready.
func (p companionPlan) registerPrerequisites(ctx context.Context, tx *sql.Tx, digest string) ([]ingest.DependencySet, error) {
	var sets []ingest.DependencySet
	// A sidecar can be byte-identical and therefore absent from the
	// original body plan. Promote it once for the new ordinary evidence.
	needed := p.prerequisites()
	for i := range p.reconsider {
		item := p.items[i]
		if p.ready(item) {
			needed[item.key] = true
		}
	}
	for key := range needed {
		if err := ingest.MarkReplayWithEvidence(ctx, tx, key, ingest.DomainUsage, ingest.ReasonEvidence, digest); err != nil {
			return nil, err
		}
		sets = append(sets, ingest.DependencySet{Domain: ingest.DomainUsage, Client: key.Client, Members: []sourceid.Key{key}})
	}
	return sets, nil
}

func (i ordinaryIndex) blocks(target replayTarget, key sourceid.Key) bool {
	return key.Client == target.client && (i.sessions == nil || !i.committed && slices.Contains(i.sessions, target.session))
}

func (p companionPlan) prerequisites() map[sourceid.Key]bool {
	needed := make(map[sourceid.Key]bool)
	for _, item := range p.items {
		if item.state != companionUnread {
			continue
		}
		for key, index := range p.ordinary {
			if index.blocks(item.target, key) {
				needed[key] = true
			}
		}
	}
	return needed
}

// Recheck the specific item and generation, including after ordinary
// parsing supplies its actual session set. Dates never authorize a write.
func (p companionPlan) ready(item companionItem) bool {
	if item.state != companionUnread || item.generation == "" || item.target.session == "" || !slices.Contains(p.items, item) {
		return false
	}
	for key, index := range p.ordinary {
		if index.blocks(item.target, key) {
			return false
		}
	}
	return true
}

func (p companionPlan) settled() bool {
	for _, item := range p.items {
		if item.state == companionUnread {
			return false
		}
	}
	return true
}

// settled means no more reads. Publication also needs semantic proof.
func (p companionPlan) complete() bool {
	for _, item := range p.items {
		if item.state != companionComplete {
			return false
		}
	}
	return true
}

// Move only historical prerequisites across priority boundaries. Inside
// each batch, the usage writer commits ordinary sources before sidecars;
// the shared reader can keep its original source order.
func orderClaudePrerequisites(plan *usage.SourcePlan, batches [][]ingest.Source) [][]ingest.Source {
	ordered := make([][]ingest.Source, 0, len(batches))
	moved := make(map[string]bool)
	for i, batch := range batches {
		paths := make([]string, 0, len(batch))
		for _, source := range batch {
			paths = append(paths, source.Path)
		}
		needed := plan.ClaudePrerequisites(paths)
		var prior []ingest.Source
		if len(needed) > 0 {
			for _, later := range batches[i+1:] {
				for _, source := range later {
					if needed[source.Path] && !moved[source.Path] {
						prior = append(prior, source)
						moved[source.Path] = true
					}
				}
			}
		}
		for part := range slices.Chunk(prior, 64) {
			ordered = append(ordered, part)
		}
		if len(moved) > 0 {
			batch = slices.DeleteFunc(slices.Clone(batch), func(s ingest.Source) bool { return moved[s.Path] })
		}
		if len(batch) > 0 {
			ordered = append(ordered, batch)
		}
	}
	return ordered
}
