package sessionorigin

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin/adapters/claudemem"
	"github.com/kitdine/agent-deck/internal/store"
)

// ReconcileOptions configures one classification pass.
type ReconcileOptions struct {
	// StateRoot locates the local origin-source configuration.
	StateRoot string
	// Home locates claude-mem's default data root and Claude Code's installed
	// plugin catalog.
	Home string
	Now  func() time.Time
	// ReadClaudeMem replaces the claude-mem adapter in tests.
	ReadClaudeMem func(ctx context.Context, home, dataDir string, candidates []string) claudemem.Result
}

// ReconcileSummary reports one pass.
type ReconcileSummary struct {
	Sessions int
	Changed  int
	Removed  int
	// Reactivated counts restored overrides whose stable birth was confirmed
	// by this pass and which therefore apply again.
	Reactivated int
	ClaudeMem   *store.OriginAdapterRun
	// Pending reports index rows whose sources a later pass goes on reading,
	// without any change to the sources.
	Pending bool
}

type originKey struct{ client, sessionID string }

// adapterFor names the evidence set of each client, which holds the index
// rules' evidence too. It never crosses clients, so each client's derivation
// is replaced in one transaction.
func adapterFor(client string) string {
	switch client {
	case "codex":
		return SourceCodexOTelBackground
	case "claude":
		return SourceClaudeMem
	case ingest.Antigravity:
		return "antigravity_native"
	}
	return ""
}

// Reconcile classifies every canonical session of the session index in the
// existing scan/rebuild coordination phase. It reads the index's identity,
// project and record-fact columns, the core OTel markers and, when explicitly
// configured and enabled, the optional claude-mem mapping, whose absence or
// failure is never a diagnostic of a session; it writes only rows whose
// classification or evidence changed, so an unchanged pass publishes nothing.
// Index rows written before record facts existed are repaired first. claude-mem's
// run summary is written with its evidence in one transaction. Scope
// switching never calls it.
func Reconcile(ctx context.Context, core, sessions *store.Store, options ReconcileOptions) (ReconcileSummary, error) {
	var summary ReconcileSummary
	now := time.Now().UTC()
	if options.Now != nil {
		now = options.Now().UTC()
	}
	observedAt := now.Format(time.RFC3339Nano)
	readClaudeMem := options.ReadClaudeMem
	if readClaudeMem == nil {
		readClaudeMem = claudemem.Read
	}

	if !sessions.ReadOnly() {
		var err error
		if summary.Pending, err = repairIndexFacts(ctx, sessions); err != nil {
			return summary, err
		}
		if err := session.CompleteIndex(ctx, sessions.DB, options.Home); err != nil {
			return summary, err
		}
	}
	sources, err := sessions.SessionOriginSources(ctx)
	if err != nil {
		return summary, err
	}
	generations := map[originKey][]SourceGeneration{}
	copies := map[originKey][]store.SessionOriginSource{}
	byClient := map[string][]string{}
	for _, source := range sources {
		key := originKey{source.Client, source.SessionID}
		if _, seen := generations[key]; !seen {
			byClient[source.Client] = append(byClient[source.Client], source.SessionID)
		}
		generations[key] = append(generations[key], SourceGeneration{Identity: source.Identity, PrefixHash: source.PrefixHash, ParserVersion: source.ParserVersion})
		copies[key] = append(copies[key], source)
	}
	summary.Sessions = len(generations)

	stored, err := core.OriginDerivedState(ctx)
	if err != nil {
		return summary, err
	}
	storedOrigins := map[originKey]store.SessionOrigin{}
	for _, item := range stored.Origins {
		storedOrigins[originKey{item.Client, item.SessionID}] = item
	}
	storedEvidence := map[originKey][]store.OriginEvidence{}
	for _, item := range stored.Evidence {
		if item.Adapter != adapterFor(item.Client) {
			continue
		}
		key := originKey{item.Client, item.SessionID}
		storedEvidence[key] = append(storedEvidence[key], item)
	}

	assessments := map[originKey]Assessment{}
	markers, err := core.TelemetrySessionOriginMarkers(ctx, "codex", byClient["codex"])
	if err != nil {
		return summary, err
	}
	for id, marker := range markers {
		assessments[originKey{"codex", id}] = AssessCodexMarker(marker)
	}

	var run *store.OriginAdapterRun
	// An unreadable configuration only withholds the optional mapping.
	config, configErr := LoadSourceConfig(options.StateRoot)
	observers := session.NewObserverPaths(options.Home, config.ClaudeMem.DataDir)
	if len(byClient[ingest.Antigravity]) != 0 {
		if err := assessAntigravityChildren(ctx, sessions, assessments); err != nil {
			return summary, err
		}
	}
	for key, indexed := range copies {
		if key.client == ingest.Antigravity {
			continue
		}
		if evidence := indexEvidence(indexed, observers); len(evidence) > 0 {
			assessment := assessments[key]
			assessment.Evidence = append(assessment.Evidence, evidence...)
			assessments[key] = assessment
		}
	}
	if configErr == nil && config.ClaudeMem.Enabled() {
		result := readClaudeMem(ctx, options.Home, config.ClaudeMem.DataDir, byClient["claude"])
		run = &store.OriginAdapterRun{Adapter: SourceClaudeMem, Outcome: result.Outcome, FinishedAt: observedAt}
		if result.Reason != "" {
			reason := result.Reason
			run.Reason = &reason
		}
		if result.ValidatedVersion != "" {
			version := result.ValidatedVersion
			run.ValidatedVersion = &version
		}
		usable := result.Outcome == claudemem.OutcomeOK || result.Outcome == claudemem.OutcomePartial
		for _, id := range byClient["claude"] {
			key := originKey{"claude", id}
			if row, mapped := result.Mapped[id]; usable && mapped {
				assessment := assessments[key]
				assessment.Evidence = append(assessment.Evidence, Evidence{Adapter: SourceClaudeMem, RuleVersion: RuleClaudeMemSDKMapV1,
					Purpose: PurposeAuxiliary, SourceToken: claudemem.SourceToken(row), ValidatedVersion: result.ValidatedVersion})
				assessments[key] = assessment
			}
		}
	}
	summary.ClaudeMem = run

	type change struct {
		ids      []string
		evidence []store.OriginEvidence
		origins  []store.SessionOrigin
	}
	changes := map[string]*change{}
	changeFor := func(client string) *change {
		if changes[client] == nil {
			changes[client] = &change{}
		}
		return changes[client]
	}
	for key, gens := range generations {
		assessment := assessments[key]
		inputToken := InputToken(key.client, key.sessionID, gens, nil)
		if key.client == ingest.Antigravity {
			assessment = assessAntigravityMaintenance(assessment, copies[key], inputToken)
		}
		result := Reduce(assessment)
		evidence := make([]store.OriginEvidence, 0, len(assessment.Evidence))
		for _, item := range assessment.Evidence {
			evidence = append(evidence, store.OriginEvidence{Adapter: item.Adapter, RuleVersion: item.RuleVersion, Client: key.client, SessionID: key.sessionID,
				SourceToken: item.SourceToken, Purpose: item.Purpose, ValidatedVersion: item.ValidatedVersion, ObservedAt: observedAt})
		}
		previous, had := storedOrigins[key]
		evidenceSame := keepObservedAt(evidence, storedEvidence[key])
		origin := store.SessionOrigin{Client: key.client, SessionID: key.sessionID, Automatic: result.Automatic, ReasonCode: result.ReasonCode,
			RuleVersion: result.RuleVersion, InputToken: inputToken, EvidenceRevision: previous.EvidenceRevision}
		if !evidenceSame {
			origin.EvidenceRevision++
		}
		if had && evidenceSame && previous == origin {
			continue
		}
		c := changeFor(key.client)
		c.ids = append(c.ids, key.sessionID)
		c.evidence = append(c.evidence, evidence...)
		c.origins = append(c.origins, origin)
		summary.Changed++
	}
	// Sessions no longer indexed lose their derived rows; user overrides stay.
	removed := map[originKey]bool{}
	for key := range storedOrigins {
		if _, indexed := generations[key]; !indexed {
			removed[key] = true
		}
	}
	for key := range storedEvidence {
		if _, indexed := generations[key]; !indexed {
			removed[key] = true
		}
	}
	for key := range removed {
		c := changeFor(key.client)
		c.ids = append(c.ids, key.sessionID)
		summary.Removed++
	}
	if run != nil {
		changeFor("claude")
	}

	clients := make([]string, 0, len(changes))
	for client := range changes {
		clients = append(clients, client)
	}
	sort.Strings(clients)
	for _, client := range clients {
		c := changes[client]
		sort.Strings(c.ids)
		derivation := store.OriginDerivation{Adapter: adapterFor(client), Client: client, SessionIDs: c.ids, Evidence: c.evidence, Origins: c.origins}
		if client == "claude" {
			derivation.Run = run
		}
		if err := core.ReplaceOriginDerivation(ctx, derivation); err != nil {
			return summary, err
		}
	}
	if err := rebindCorrectedBirths(ctx, core, copies); err != nil {
		return summary, err
	}
	if summary.Reactivated, err = reactivateOverrides(ctx, core, copies); err != nil {
		return summary, err
	}
	if sessions.ReadOnly() || !slices.ContainsFunc(sources, func(source store.SessionOriginSource) bool { return session.IsTelemetrySource(source.Identity) }) {
		return summary, nil
	}
	return summary, markBackgroundSessions(ctx, core, sessions, options.Home, config.ClaudeMem.DataDir)
}

// An indexed parent identifies a task child. Classifying the child's purpose
// requires native evidence tying it to a specific delegation step.
func assessAntigravityChildren(ctx context.Context, sessions *store.Store, assessments map[originKey]Assessment) error {
	rows, err := sessions.DB.QueryContext(ctx, `SELECT session_id, parent_id FROM session_metadata
WHERE client=? AND parent_id<>''`, ingest.Antigravity)
	if err != nil {
		return err
	}
	defer rows.Close()
	parents := map[string]string{}
	for rows.Next() {
		var id, parent string
		if err := rows.Scan(&id, &parent); err != nil {
			return err
		}
		if !platform.AntigravityConversationID(parent) {
			continue
		}
		key := originKey{ingest.Antigravity, id}
		assessment := assessments[key]
		assessment.TaskChild = assessment.TaskChild || parent != id
		previous, had := parents[id]
		assessment.Conflicting = assessment.Conflicting || parent == id || had && parent != previous
		parents[id] = parent
		assessments[key] = assessment
	}
	return rows.Err()
}

func assessAntigravityMaintenance(assessment Assessment, copies []store.SessionOriginSource, inputToken string) Assessment {
	var hasUserInput bool
	for _, copy := range copies {
		facts := session.RecordFacts(copy.RecordFacts)
		if facts&session.FactAntigravityBrainUpdate == 0 {
			return assessment
		}
		hasUserInput = hasUserInput || facts&session.FactAntigravityUserInput != 0
	}
	// Reconcile visits keys with at least one current indexed copy.
	assessment.Conflicting = assessment.Conflicting || hasUserInput
	assessment.Evidence = append(assessment.Evidence, Evidence{
		Adapter: adapterFor(ingest.Antigravity), RuleVersion: RuleAntigravityBrainUpdateV1,
		Purpose: PurposeAuxiliary, SourceToken: inputToken, ValidatedVersion: "1.5.21",
	})
	return assessment
}

// markBackgroundSessions records on telemetry-only rows whether they are
// Auxiliary, so that every reader of the index names their project alike.
func markBackgroundSessions(ctx context.Context, core, sessions *store.Store, home, observerDir string) error {
	snapshot, err := Reader{Core: core, Sessions: sessions, Home: home}.read(ctx, Selection{Scope: ScopeAll}, observerDir)
	if err != nil {
		return err
	}
	background := map[string]bool{}
	for _, item := range snapshot.Sessions {
		if item.Client == "codex" && session.IsTelemetrySource(item.SourcePath) {
			background[item.SessionID] = item.Origin.Effective == ClassAuxiliary
		}
	}
	return session.MarkBackground(ctx, sessions.DB, background)
}

// reactivateOverrides re-applies the overrides a portable restore left
// unmatched, using the same stable births and aliases as the read path.
func reactivateOverrides(ctx context.Context, core *store.Store, copies map[originKey][]store.SessionOriginSource) (int, error) {
	waiting, err := core.UnmatchedOriginOverrides(ctx)
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	var confirmed []store.OriginActivation
	for _, override := range waiting {
		indexed, present := copies[originKey{override.Client, override.SessionID}]
		if !present {
			continue
		}
		if !matchesSourceBirth(override, indexed) {
			continue
		}
		confirmed = append(confirmed, store.OriginActivation{Client: override.Client, SessionID: override.SessionID, Digest: override.BindingDigest})
	}
	return core.ActivateOriginOverrides(ctx, confirmed)
}

// keepObservedAt reports whether the evidence set equals the stored one,
// ignoring observation time, and if so keeps the stored observation times so
// an unchanged pass writes nothing.
func keepObservedAt(evidence []store.OriginEvidence, stored []store.OriginEvidence) bool {
	if len(evidence) != len(stored) {
		return false
	}
	previous := map[store.OriginEvidence]string{}
	for _, item := range stored {
		observed := item.ObservedAt
		item.ObservedAt = ""
		previous[item] = observed
	}
	times := make([]string, len(evidence))
	for index, item := range evidence {
		item.ObservedAt = ""
		observed, ok := previous[item]
		if !ok {
			return false
		}
		times[index] = observed
	}
	for index := range evidence {
		evidence[index].ObservedAt = times[index]
	}
	return true
}
