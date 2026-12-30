package usage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// The pre-registry comparisons, kept as the equivalence oracle. Only Claude
// has moved since, to 17, without making 9 through 16 outdated. OpenCode had no
// source before the registry: its format has its own revisions from the start,
// and only the current one is up to date.
func legacyUsageParserOutdated(client string, version int) bool {
	current := legacyUsageRevision(client)
	if client == "opencode" {
		return version != current
	}
	return version != current && (client == "codex" || version < 9 || version >= current)
}

func legacyUsageRevision(client string) int {
	switch client {
	case "claude":
		return 17
	case "opencode":
		return 2
	}
	return 16
}

func legacyFactsOnlyUpgrade(client string, version int) bool {
	return client != "codex" && client != "opencode" && (version == 8 || client == "claude" && version == 7)
}

var formatRegistryClients = []string{"codex", "claude", "antigravity", ""}

func TestFormatRegistryParserVersionEquivalence(t *testing.T) {
	if ParserVersion != 16 || replayParserVersion != -1 {
		t.Fatalf("ParserVersion=%d replay=%d; the oracle copies the 16/-1 rules", ParserVersion, replayParserVersion)
	}
	outdated, factsOnly := 0, 0
	for _, client := range append(formatRegistryClients, "opencode") {
		if currentUsageRevision(client) != legacyUsageRevision(client) {
			t.Errorf("%q records usage revision %d, want %d", client, currentUsageRevision(client), legacyUsageRevision(client))
		}
		for version := -1; version <= 18; version++ {
			if got, want := usageParserOutdated(client, version), legacyUsageParserOutdated(client, version); got != want {
				t.Errorf("usageParserOutdated(%q, %d) = %t, want %t", client, version, got, want)
			} else if got {
				outdated++
			}
			if got, want := factsOnlyUpgrade(client, version), legacyFactsOnlyUpgrade(client, version); got != want {
				t.Errorf("factsOnlyUpgrade(%q, %d) = %t, want %t", client, version, got, want)
			} else if got {
				factsOnly++
			}
		}
	}
	// 5 clients x 20 versions: Codex outdates all but 16 and OpenCode all but 2;
	// the others the 10 below 9 and those above their own revision.
	if outdated != 19+2*12+11+19 || factsOnly != 2+1+1 {
		t.Fatalf("compared %d outdated and %d facts-only decisions", outdated, factsOnly)
	}
}

func TestFormatRegistryReplayForMatchesLegacyUsageDecisions(t *testing.T) {
	for _, client := range formatRegistryClients {
		for version := -1; version <= 18; version++ {
			row := ingest.SourceRow{Key: sourceid.Key{Client: sourceid.Client(client)}, Revision: version}
			plan := ingest.ReplayFor(row, ingest.DomainUsage, ingest.ReplayInputs{Content: ingest.ContentUnchanged})
			want := ingest.ReplayNone
			if legacyUsageParserOutdated(client, version) {
				want = ingest.ReplayFull
				if legacyFactsOnlyUpgrade(client, version) {
					want = ingest.ReplayFactsOnly
				}
			}
			if plan.Class != want || plan.SkipBody != (want == ingest.ReplayNone) || plan.MigrateRevision {
				t.Errorf("ReplayFor(%q, %d) = %+v, want class %d", client, version, plan, want)
			}
		}
	}
}

func replayFixture(t *testing.T) (*Service, *store.Store, map[string]string) {
	t.Helper()
	root := t.TempDir()
	service, database, home := newSignalService(t, root)
	paths := map[string]string{
		"claudeA": filepath.Join(home, ".claude", "projects", "p", "a.jsonl"),
		"claudeB": filepath.Join(home, ".claude", "projects", "p", "b.jsonl"),
		"codexA":  filepath.Join(home, ".codex", "sessions", "a.jsonl"),
	}
	writeSource(t, paths["claudeA"], claudeUser("A", "2026-10-08T12:00:00Z", "fix it"), claudeAssistant("A", "m1", "2026-10-08T12:00:01Z", ""))
	writeSource(t, paths["claudeB"], claudeUser("B", "2026-10-08T12:00:00Z", "fix it"), claudeAssistant("B", "m1", "2026-10-08T12:00:01Z", ""))
	writeSource(t, paths["codexA"],
		`{"timestamp":"2026-10-08T12:00:00Z","type":"session_meta","payload":{"id":"A"}}`,
		`{"timestamp":"2026-10-08T12:00:00Z","type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5"}}`,
		`{"timestamp":"2026-10-08T12:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":5,"output_tokens":1},"last_token_usage":{"input_tokens":5,"output_tokens":1}}}}`)
	if _, err := service.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	return service, database, paths
}

func sourceVersions(t *testing.T, database *store.Store) map[string]int {
	t.Helper()
	rows, err := database.DB.Query(`SELECT path,parser_version FROM usage_source_files`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	versions := map[string]int{}
	for rows.Next() {
		var path string
		var version int
		if err := rows.Scan(&path, &version); err != nil {
			t.Fatal(err)
		}
		versions[path] = version
	}
	return versions
}

func TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction(t *testing.T) {
	ctx := context.Background()
	service, database, paths := replayFixture(t)
	before := sourceVersions(t, database)
	if len(before) != 3 {
		t.Fatalf("fixture sources = %v", before)
	}
	var events int
	if err := database.DB.QueryRow(`SELECT count(*) FROM usage_events WHERE session_id='A'`).Scan(&events); err != nil || events != 2 {
		t.Fatalf("session A events = %d err=%v, want one Claude and one Codex event", events, err)
	}
	mark := func(fn func(tx *sql.Tx) error) error {
		tx, err := database.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}
	claudeA := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, paths["claudeA"])
	for name, fn := range map[string]func(tx *sql.Tx) error{
		"session source": func(tx *sql.Tx) error {
			return ingest.MarkReplay(ctx, tx, claudeA, ingest.DomainSession, ingest.ReasonEvidence)
		},
		"session closure": func(tx *sql.Tx) error {
			return ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "A", ingest.DomainSession, ingest.ReasonEvidence)
		},
	} {
		if err := mark(fn); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
			t.Errorf("%s marker error = %v, want unsupported", name, err)
		}
	}
	for name, fn := range map[string]func(tx *sql.Tx) error{
		"reason": func(tx *sql.Tx) error { return ingest.MarkReplay(ctx, tx, claudeA, ingest.DomainUsage, "later") },
		"client": func(tx *sql.Tx) error {
			return ingest.MarkReplay(ctx, tx, sourceid.Key{Stored: paths["claudeA"]}, ingest.DomainUsage, ingest.ReasonEvidence)
		},
		"session": func(tx *sql.Tx) error {
			return ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "", ingest.DomainUsage, ingest.ReasonEvidence)
		},
		"tx": func(*sql.Tx) error {
			return ingest.MarkReplay(ctx, nil, claudeA, ingest.DomainUsage, ingest.ReasonEvidence)
		},
	} {
		if err := mark(fn); err == nil {
			t.Errorf("invalid %s accepted", name)
		}
	}
	if got := sourceVersions(t, database); !reflect.DeepEqual(got, before) {
		t.Fatalf("rejected markers changed versions: %v", got)
	}
	type pendingTarget struct {
		client, domain, kind, key string
		generation                int64
	}
	pending := func() []pendingTarget {
		t.Helper()
		rows, err := database.DB.QueryContext(ctx, `SELECT client,domain,target_kind,target_key,generation
		  FROM usage_replay_pending ORDER BY target_kind,target_key`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []pendingTarget
		for rows.Next() {
			var item pendingTarget
			if err := rows.Scan(&item.client, &item.domain, &item.kind, &item.key, &item.generation); err != nil {
				t.Fatal(err)
			}
			out = append(out, item)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := pending(); len(got) != 0 {
		t.Fatalf("rejected markers left pending targets: %+v", got)
	}
	// A rolled-back marker leaves neither the session nor its source target.
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "A", ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
		t.Fatal(err)
	}
	var dirty int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM usage_replay_pending`).Scan(&dirty); err != nil || dirty != 2 {
		t.Fatalf("transaction contains %d targets, want session and source: %v", dirty, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := pending(); len(got) != 0 {
		t.Fatalf("rolled-back marker left pending targets: %+v", got)
	}
	if got := sourceVersions(t, database); !reflect.DeepEqual(got, before) {
		t.Fatalf("rolled-back marker changed versions: %v", got)
	}
	register := func() {
		t.Helper()
		if err := mark(func(tx *sql.Tx) error {
			return ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "A", ingest.DomainUsage, ingest.ReasonEvidence)
		}); err != nil {
			t.Fatal(err)
		}
	}
	register()
	targets := pending()
	if len(targets) != 2 || targets[0].generation <= 0 || targets[1].generation <= targets[0].generation ||
		targets[0] != (pendingTarget{"claude", "usage", "session", "A", targets[0].generation}) ||
		targets[1] != (pendingTarget{"claude", "usage", "source", paths["claudeA"], targets[1].generation}) {
		t.Fatalf("committed targets = %+v, want only Claude A session and source", targets)
	}
	register()
	if got := pending(); !slices.Equal(got, targets) {
		t.Fatalf("repeat changed pending targets or generations: %+v -> %+v", targets, got)
	}
	if got := sourceVersions(t, database); !reflect.DeepEqual(got, before) {
		t.Fatalf("markers changed parser versions: %v, want %v", got, before)
	}

	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inventory.Mutated, []string{paths["claudeA"]}) || inventory.ParserVersionReread {
		t.Fatalf("inventory mutated=%v parser reread=%t, want only Claude A as a recovery", inventory.Mutated, inventory.ParserVersionReread)
	}
	var total int
	if err := database.DB.QueryRow(`SELECT count(*) FROM usage_events`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ScanInventory(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	var replayed int
	if err := database.DB.QueryRow(`SELECT count(*) FROM usage_events`).Scan(&replayed); err != nil || replayed != total {
		t.Fatalf("replay changed events %d -> %d err=%v", total, replayed, err)
	}
	if got := sourceVersions(t, database); !reflect.DeepEqual(got, before) {
		t.Fatalf("replay left versions %v, want %v", got, before)
	}
	if got := pending(); len(got) != 0 {
		t.Fatalf("successful replay left pending targets: %+v", got)
	}

	if inventory, err = service.Inventory(ctx); err != nil || len(inventory.Mutated) != 0 {
		t.Fatalf("second inventory mutated=%v err=%v", inventory.Mutated, err)
	}
}

func TestFormatRegistryFindCommittedUsageReturnsActiveAndDetachedFacts(t *testing.T) {
	ctx := context.Background()
	_, database, paths := replayFixture(t)
	detached := sourceid.Detached(sourceid.PathKey(sourceid.Claude, sourceid.Transcript, paths["claudeA"])).Stored
	if _, err := database.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
	VALUES('claude:A:m0','claude','A','m0','2026-10-08T11:00:00Z','claude-opus',7,2,?,0),
	('claude:A:other','codex','A','x','2026-10-08T11:30:00Z','gpt-5',3,1,'/elsewhere',0)`, detached); err != nil {
		t.Fatal(err)
	}
	for name, scope := range map[string]ingest.UsageScope{
		"client":    {Session: "A", Family: "claude-message", Anchors: []string{"claude:A:m1"}},
		"session":   {Client: sourceid.Claude, Family: "claude-message", Anchors: []string{"claude:A:m1"}},
		"family":    {Client: sourceid.Claude, Session: "A", Anchors: []string{"claude:A:m1"}},
		"unbounded": {Client: sourceid.Claude, Session: "A", Family: "claude-message"},
		"open":      {Client: sourceid.Claude, Session: "A", Family: "claude-message", From: "2026-10-08"},
		"inverted":  {Client: sourceid.Claude, Session: "A", Family: "claude-message", From: "2026-10-09", To: "2026-10-08"},
	} {
		if _, err := ingest.FindCommittedUsage(ctx, database.DB, scope); !errors.Is(err, ingest.ErrUnboundedUsageScope) {
			t.Errorf("%s scope error = %v", name, err)
		}
	}
	facts, err := ingest.FindCommittedUsage(ctx, database.DB, ingest.UsageScope{Client: sourceid.Claude, Session: "A", Family: "claude-message", From: "2026-10-08T00:00:00Z", To: "2026-10-09T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 2 || facts[0].EventKey != "claude:A:m0" || facts[0].State != ingest.FactDetached || facts[0].Measure.Input != 7 || facts[0].Measure.Output != 2 ||
		facts[1].EventKey != "claude:A:m1" || facts[1].State != ingest.FactActive || facts[1].Measure.Input != 10 || facts[1].CanonicalKey != facts[1].EventKey ||
		facts[1].Family.Name != "claude-message" || facts[1].Family.Stability != ingest.StableKey {
		t.Fatalf("range facts = %+v", facts)
	}
	for _, fact := range facts {
		if len(fact.Proofs) != 1 || fact.Proofs[0].Kind != "source" || len(fact.Proofs[0].Digest) != 64 {
			t.Fatalf("proofs = %+v", fact.Proofs)
		}
	}
	anchored, err := ingest.FindCommittedUsage(ctx, database.DB, ingest.UsageScope{Client: sourceid.Claude, Session: "A", Family: "claude-message", Anchors: []string{"claude:A:m1", "claude:B:m1", "claude:A:other"}})
	if err != nil || len(anchored) != 1 || anchored[0].EventKey != "claude:A:m1" {
		t.Fatalf("anchored facts = %+v err=%v", anchored, err)
	}
	codex, err := ingest.FindCommittedUsage(ctx, database.DB, ingest.UsageScope{Client: sourceid.Codex, Session: "A", Family: "codex-legacy", From: "2026-10-08T00:00:00Z", To: "2026-10-09T00:00:00Z"})
	if err != nil || len(codex) != 1 || codex[0].Family.Stability != ingest.DriftingKey {
		t.Fatalf("Codex legacy facts = %+v err=%v", codex, err)
	}
}

func TestFormatRegistryCommittedCodexUsageKeepsExecutionEvidence(t *testing.T) {
	s := codexTreeService(t)
	const response = "response-for-proof"
	legacy := treePath(s, "legacy")
	writeSource(t, legacy, treeMeta(t, treeOther, treeOther, nil),
		treeContext(t, "legacy-turn", "legacy-turn", "gpt-5.4"),
		treeLegacy(t, treeTokens(7, 1, 2), treeTokens(7, 1, 2)))
	parent, child := treePath(s, "requester"), treePath(s, "executor")
	writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, response, "origin-turn", "", 100))
	scanFacts(t, s)

	check := func(session, family string, want ingest.ExecutionLocator, proof string) ingest.CommittedFact {
		t.Helper()
		scope := ingest.UsageScope{Client: sourceid.Codex, Session: session, Family: family, From: treeAt, To: treeLater}
		facts, err := ingest.FindCommittedUsage(t.Context(), s.Store.DB, scope)
		if err != nil || len(facts) != 1 {
			t.Fatalf("%s facts = %+v, err = %v", family, facts, err)
		}
		fact := facts[0]
		if fact.Family.Locator != want {
			t.Errorf("locator = %+v, want %+v", fact.Family.Locator, want)
		}
		if len(fact.Proofs) != 2 || fact.Proofs[0].Kind != "source" || fact.Proofs[1].Kind != proof ||
			len(fact.Proofs[1].Digest) != 64 || fact.Proofs[1].Digest == fact.Proofs[0].Digest {
			t.Errorf("proofs = %+v, want source and %s digests", fact.Proofs, proof)
		}
		return fact
	}

	var checkpointThread string
	if err := s.Store.DB.QueryRow("SELECT thread_id FROM usage_source_files WHERE path=?", legacy).Scan(&checkpointThread); err != nil ||
		checkpointThread != treeOther {
		t.Fatalf("committed legacy thread = %q, err = %v", checkpointThread, err)
	}
	legacyFact := check(treeOther, "codex-legacy", ingest.ExecutionLocator{
		Client: sourceid.Codex, Session: treeOther, Thread: treeOther, Range: "turn:legacy-turn",
	}, "codex-source-thread")
	// Retain the actual scanned checkpoint, with a historical event whose
	// accounting session differs from the thread independently proved by it.
	identityExec(t, s, "UPDATE usage_events SET session_id=? WHERE event_key=?", "billing-session", legacyFact.EventKey)
	check("billing-session", "codex-legacy", ingest.ExecutionLocator{
		Client: sourceid.Codex, Session: "billing-session", Thread: treeOther, Range: "turn:legacy-turn",
	}, "codex-source-thread")

	native := codexDigest(response)
	check(treeParent, "codex-response", ingest.ExecutionLocator{
		Client: sourceid.Codex, Session: treeParent, NativeID: native,
	}, "codex-response-guardian")
	writeSource(t, child, guardianChildLines(t, treeChild, treeParent, response, "origin-turn", 100)...)
	scanFacts(t, s)
	execution := check(treeChild, "codex-response", ingest.ExecutionLocator{
		Client: sourceid.Codex, Session: treeChild, Thread: treeChild, NativeID: native, Range: "turn:execution-turn",
	}, "codex-response-execution")
	if execution.EventKey != codexLedgerKey(native, codexGuardian, treeParent) {
		t.Fatalf("executor's response must still have the requester key: %+v", execution)
	}
	facts, err := ingest.FindCommittedUsage(t.Context(), s.Store.DB, ingest.UsageScope{
		Client: sourceid.Codex, Session: treeChild, Family: "codex-response",
		Anchors: []string{legacyFact.EventKey}, To: treeLater,
	})
	if err != nil || len(facts) != 0 {
		t.Fatalf("anchor query expanded into an open-ended range: %+v, err = %v", facts, err)
	}

	// Stale response representations and events beyond a checkpoint's cursor
	// are still committed facts. Neither can prove the event's execution.
	checkUnplaced := func(session, family string, fact ingest.CommittedFact) {
		t.Helper()
		facts, err := ingest.FindCommittedUsage(t.Context(), s.Store.DB, ingest.UsageScope{
			Client: sourceid.Codex, Session: session, Family: family, Anchors: []string{fact.EventKey},
		})
		if err != nil || len(facts) != 1 || facts[0].Family.Locator.Thread != "" || facts[0].Family.Locator.Range != "" ||
			len(facts[0].Proofs) != 1 || facts[0].Proofs[0].Kind != "source" {
			t.Fatalf("unplaced %s facts = %+v, err = %v", family, facts, err)
		}
	}
	// An upgraded mixed-client checkpoint can retain an assessed thread
	// while its source identity remains unknown.
	identityExec(t, s, `UPDATE usage_source_files SET client=NULL WHERE path=?`, legacy)
	checkUnplaced("billing-session", "codex-legacy", legacyFact)
	identityExec(t, s, `UPDATE usage_source_files SET client='codex',source_kind='sidecar' WHERE path=?`, legacy)
	checkUnplaced("billing-session", "codex-legacy", legacyFact)
	identityExec(t, s, `UPDATE usage_source_files SET source_kind='transcript' WHERE path=?`, legacy)

	identityExec(t, s, "UPDATE usage_events SET source_offset=source_offset+1 WHERE event_key=?", execution.EventKey)
	checkUnplaced(treeChild, "codex-response", execution)
	identityExec(t, s, "UPDATE usage_events SET source_offset=source_offset-1,source_path=? WHERE event_key=?", parent, execution.EventKey)
	checkUnplaced(treeChild, "codex-response", execution)
	detached := sourceid.Detached(sourceid.PathKey(sourceid.Codex, sourceid.Transcript, child)).Stored
	identityExec(t, s, "UPDATE usage_events SET source_path=? WHERE event_key=?", detached, execution.EventKey)
	if fact := check(treeChild, "codex-response", execution.Family.Locator, "codex-response-execution"); fact.State != ingest.FactDetached {
		t.Errorf("detached execution state = %q", fact.State)
	}
	identityExec(t, s, "UPDATE usage_source_files SET cursor=0 WHERE path=?", legacy)
	checkUnplaced("billing-session", "codex-legacy", legacyFact)
}

func TestFormatRegistryAntigravityUsageWritesAndReusesItsRevision(t *testing.T) {
	line := fixture.Planner(1, 7, "")
	log := newAntigravityUsageLog(t, line)
	format, _ := ingest.DefaultRegistry().Format(ingest.FormatAntigravityTranscript)
	current := format.Revisions[ingest.DomainUsage].Current
	if got := log.checkpoint(t).parserVersion; got != current {
		t.Fatalf("native usage checkpoint revision = %d, want %d", got, current)
	}
	if p := log.prepare(t, 0); !p.unchanged {
		t.Fatal("current Antigravity usage checkpoint was not reused")
	}
	identityExec(t, log.s, "UPDATE usage_source_files SET parser_version=? WHERE path=?", current-1, log.path)
	if p := log.prepare(t, len(line), 0); p.unchanged {
		t.Fatal("previous Antigravity usage revision was reused")
	}
}
