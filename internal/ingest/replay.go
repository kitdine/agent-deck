package ingest

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

// ReplayMarker is the stored revision of a source row marked to be read in
// full when it is next seen. The registry translates it into recovery.
const ReplayMarker = -1

// ReplayClass orders how much of a source a replay derives again.
type ReplayClass int

const (
	ReplayNone ReplayClass = iota
	// ReplayFactsOnly adds facts to the events the source already holds,
	// without rewriting events, tools, signals, sessions, bindings or owners.
	ReplayFactsOnly
	// ReplayFull rebuilds the source from its logical start in one transaction.
	ReplayFull
)

// ReplayReason is why a source is replayed.
type ReplayReason string

const (
	ReasonForced   ReplayReason = "forced"
	ReasonRecovery ReplayReason = "recovery"
	ReasonMutation ReplayReason = "mutation"
	ReasonRevision ReplayReason = "revision"
	ReasonEvidence ReplayReason = "evidence"
	ReasonTakeover ReplayReason = "takeover"
)

var reasonOrder = map[ReplayReason]int{
	ReasonForced: 0, ReasonRecovery: 1, ReasonMutation: 2, ReasonRevision: 3, ReasonEvidence: 4, ReasonTakeover: 5,
}

func (r ReplayReason) valid() bool {
	_, ok := reasonOrder[r]
	return ok
}

// SourceRow is the committed state of one logical source in one domain.
type SourceRow struct {
	Key sourceid.Key
	// FormatID is empty for a legacy row, which keeps its client's default.
	FormatID string
	// Session is the canonical session the source belongs to, if known.
	Session string
	// Revision is the stored derivation revision, or ReplayMarker.
	Revision int
}

// DependencySet is the closure of sources one (client, session, domain)
// depends on. Complete is false when some source could belong to the session
// but its client is unproven.
type DependencySet struct {
	Client   sourceid.Client
	Session  string
	Domain   Domain
	Members  []sourceid.Key
	Complete bool
}

// Contains reports whether the closure holds a source.
func (d DependencySet) Contains(key sourceid.Key) bool {
	for _, member := range d.Members {
		if member.Stored == key.Stored && member.Client == key.Client {
			return true
		}
	}
	return false
}

// ReplayStep upgrades stored revisions FromMin through FromMax.
type ReplayStep struct {
	FromMin, FromMax int
	Class            ReplayClass
	// Select is optional. Nil replays every source of the format. Otherwise
	// only selected sources are replayed, and an unselected source with a
	// complete closure and no other member moves to the current revision.
	Select func(SourceRow, DependencySet) bool
}

// ContentProof is what this round proved about a source's content since its
// checkpoint. It is independent of every replay reason.
type ContentProof int

const (
	// ContentUnproven has no cheap proof; the body must be verified.
	ContentUnproven ContentProof = iota
	ContentUnchanged
	ContentAppended
	// ContentMutated is a reset: truncation, replacement or rewrite.
	ContentMutated
)

// PendingReplay is a committed replay marker for a source.
type PendingReplay struct {
	Reasons []ReplayReason
	Epoch   uint64
}

// ReplayInputs is everything besides the stored row that decides a replay.
type ReplayInputs struct {
	Forced bool
	// Pending is a committed replay marker other than ReplayMarker.
	Pending *PendingReplay
	// FailureReread is a remembered failure that asks for a reread.
	FailureReread bool
	Content       ContentProof
	// Evidence is late evidence that changes how read records are explained.
	Evidence bool
	// Takeover is another representation that needs ownership decided again.
	Takeover     bool
	Dependencies DependencySet
}

// ReplayPlan is the decision for one source in one domain.
type ReplayPlan struct {
	Class   ReplayClass
	Reasons []ReplayReason
	Epoch   uint64
	// MigrateRevision records the current revision without reading: the
	// upgrade step did not select the source and it has no dependency.
	MigrateRevision bool
	// SkipBody is true only for proven unchanged content with no replay.
	SkipBody bool
}

// ReplayFor decides a replay with the default registry.
func ReplayFor(row SourceRow, domain Domain, inputs ReplayInputs) ReplayPlan {
	return defaultRegistry.ReplayFor(row, domain, inputs)
}

// ReplayFor unions every reason that applies; one reason never hides another.
// A format that does not serve the domain has nothing to replay there.
func (r *Registry) ReplayFor(row SourceRow, domain Domain, inputs ReplayInputs) ReplayPlan {
	revision, fullOnChange, ok := r.rowRevision(row, domain)
	if !ok {
		return ReplayPlan{}
	}
	var plan ReplayPlan
	reasons := map[ReplayReason]bool{}
	full := false
	add := func(reason ReplayReason, isFull bool) {
		reasons[reason] = true
		full = full || isFull
	}
	if inputs.Forced {
		add(ReasonForced, true)
	}
	if row.Revision == ReplayMarker || inputs.Pending != nil || inputs.FailureReread {
		add(ReasonRecovery, true)
	}
	if inputs.Pending != nil {
		plan.Epoch = inputs.Pending.Epoch
	}
	if inputs.Content == ContentMutated || fullOnChange && inputs.Content == ContentAppended {
		add(ReasonMutation, true)
	}
	factsOnly := false
	if row.Revision != ReplayMarker && revision.Outdated(row.Revision) {
		step, stepped := revision.Step(row.Revision)
		switch {
		case !stepped:
			add(ReasonRevision, true)
		case step.Select != nil && !step.Select(row, inputs.Dependencies) && noOtherDependency(row, inputs.Dependencies):
			reasons[ReasonRevision] = true
			plan.MigrateRevision = true
		default:
			add(ReasonRevision, step.Class == ReplayFull)
			factsOnly = step.Class == ReplayFactsOnly
		}
	}
	if inputs.Evidence {
		add(ReasonEvidence, true)
	}
	if inputs.Takeover {
		add(ReasonTakeover, true)
	}
	for reason := range reasons {
		plan.Reasons = append(plan.Reasons, reason)
	}
	sort.Slice(plan.Reasons, func(i, j int) bool { return reasonOrder[plan.Reasons[i]] < reasonOrder[plan.Reasons[j]] })
	switch {
	case full:
		plan.Class, plan.MigrateRevision = ReplayFull, false
	case factsOnly:
		plan.Class, plan.MigrateRevision = ReplayFactsOnly, false
	}
	plan.SkipBody = plan.Class == ReplayNone && inputs.Content == ContentUnchanged
	return plan
}

// An unselected source moves only when its closure is proven and it is the
// closure's sole member.
func noOtherDependency(row SourceRow, deps DependencySet) bool {
	if !deps.Complete {
		return false
	}
	for _, member := range deps.Members {
		if member.Stored != row.Key.Stored || member.Client != row.Key.Client {
			return false
		}
	}
	return true
}

func (r *Registry) rowRevision(row SourceRow, domain Domain) (Revision, bool, bool) {
	format, ok := r.Resolve(row.Key.Client, row.FormatID)
	if !ok {
		if row.FormatID != "" {
			return Revision{}, false, false
		}
		return r.ClientRevision(string(row.Key.Client), domain), false, true
	}
	revision, served := format.Revisions[domain]
	return revision, format.FullOnChange, served
}

// Discover keeps the rows whose format serves a domain. A usage-only format
// has no source row, cursor or checkpoint in the session domain.
// Pass the original rows to Dependencies so unresolved formats can block a skip.
func (r *Registry) Discover(domain Domain, rows []SourceRow) []SourceRow {
	var out []SourceRow
	for _, row := range rows {
		if format, ok := r.Resolve(row.Key.Client, row.FormatID); ok && format.Serves(domain) {
			out = append(out, row)
		}
	}
	return out
}

// Dependencies enumerates the closure of one (client, session, domain) from
// unfiltered rows. A row of the session with an unproven client or an
// unresolved format of this client leaves the closure incomplete.
func (r *Registry) Dependencies(client sourceid.Client, session string, domain Domain, rows []SourceRow) DependencySet {
	deps := DependencySet{Client: client, Session: session, Domain: domain, Complete: true}
	if session == "" {
		deps.Complete = false
		return deps
	}
	for _, row := range rows {
		if row.Session != session {
			continue
		}
		if row.Key.Client == "" {
			deps.Complete = false
			continue
		}
		if row.Key.Client != client {
			continue
		}
		format, ok := r.Resolve(row.Key.Client, row.FormatID)
		if !ok {
			deps.Complete = false
			continue
		}
		if format.Serves(domain) {
			deps.Members = append(deps.Members, row.Key)
		}
	}
	sort.Slice(deps.Members, func(i, j int) bool { return deps.Members[i].Stored < deps.Members[j].Stored })
	return deps
}

// ErrReplayDomainUnsupported rejects a persistent replay marker for a domain
// whose pending table does not exist in this database.
var ErrReplayDomainUnsupported = errors.New("replay marker domain is not supported in the core database")

// MarkReplay persists a replay request for one usage source in the core
// database transaction. Until the replay pending table exists it uses the
// compatible ReplayMarker, so repeated requests are idempotent and a source
// that has no row yet is read in full when first seen anyway.
func MarkReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, domain Domain, reason ReplayReason) error {
	if err := markableReplay(tx, domain, reason); err != nil {
		return err
	}
	if _, ok := sourceid.LookupClient(string(key.Client)); !ok || key.Stored == "" {
		return errors.New("replay marker requires a source key with a known client")
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_source_files SET parser_version=? WHERE path=?`, ReplayMarker, key.Stored)
	return err
}

// MarkSessionReplay marks the usage closure of (client, session) in the core
// database transaction, one MarkReplay per member. A row joins only when its
// stored key and event clients prove the client.
func MarkSessionReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason) error {
	return defaultRegistry.MarkSessionReplay(ctx, tx, client, sessionID, domain, reason)
}

// MarkSessionReplay marks a session's usage closure in this registry.
func (r *Registry) MarkSessionReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason) error {
	if err := markableReplay(tx, domain, reason); err != nil {
		return err
	}
	if _, ok := sourceid.LookupClient(string(client)); !ok || sessionID == "" {
		return errors.New("session replay marker requires a known client and session")
	}
	rows, err := committedSessionRows(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	for _, key := range r.Dependencies(client, sessionID, domain, rows).Members {
		if err := MarkReplay(ctx, tx, key, domain, reason); err != nil {
			return err
		}
	}
	return nil
}

func markableReplay(tx *sql.Tx, domain Domain, reason ReplayReason) error {
	if domain != DomainUsage {
		return ErrReplayDomainUnsupported
	}
	if tx == nil {
		return errors.New("replay marker requires a core database transaction")
	}
	if !reason.valid() {
		return errors.New("invalid replay reason")
	}
	return nil
}

func committedSessionRows(ctx context.Context, tx *sql.Tx, sessionID string) ([]SourceRow, error) {
	result, err := tx.QueryContext(ctx, `SELECT s.path,s.identity,s.parser_version,
	COALESCE((SELECT json_group_array(client) FROM (SELECT DISTINCT e.client FROM usage_events e WHERE e.source_path=s.path)),'[]')
	FROM usage_source_files s WHERE s.session_id=? ORDER BY s.path`, sessionID)
	if err != nil {
		return nil, err
	}
	defer result.Close()
	var rows []SourceRow
	for result.Next() {
		var path, identity, clients string
		var revision int
		if err := result.Scan(&path, &identity, &revision, &clients); err != nil {
			return nil, err
		}
		row := SourceRow{Session: sessionID, Revision: revision}
		if key, ok := sourceid.ParseStored(path, sourceid.RowIdentity{Identity: identity, EventClients: decodeClients(clients)}); ok {
			row.Key = key
		} else {
			row.Key = sourceid.Key{Stored: path}
		}
		rows = append(rows, row)
	}
	return rows, result.Err()
}
