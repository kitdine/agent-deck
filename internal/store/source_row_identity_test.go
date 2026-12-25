package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestSourceRowIdentityMigrationPreservesFactsAndRollsBack(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	old := openCoreAtVersion(t, root, AntigravityProofSchemaVersion)
	t.Setenv("HOME", "")
	ownershipExec(t, old.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,parser_version) VALUES
		('/not-opened/rollout.jsonl','file-id',7,7,'prefix',16),
		('/nested/home/.claude/projects/empty.jsonl','file-id',0,0,'',9),
		('/not-opened/conflict.jsonl','file-id',7,7,'prefix',16),
		('/not-opened/agy','agy:visible',0,0,'',1),
		('opencode:db-session:lineage:session','logical',0,0,'',1),
		('otel:observation','telemetry',0,0,'',1),
		('garbage','unknown',0,0,'',1);
	INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES
		('a','codex','s','a','2026-12-20T12:00:00Z','model',12,'/not-opened/rollout.jsonl',0),
		('b','codex','s','b','2026-12-20T12:00:00Z','model',5,'/not-opened/conflict.jsonl',0),
		('c','claude','s','c','2026-12-20T12:00:00Z','model',3,'/not-opened/conflict.jsonl',0),
		('d','codex','s','d','2026-12-20T12:00:00Z','model',10,'otel:observation',0);
	INSERT INTO telemetry_sessions(client,session_id,source_kind,model,first_at,last_at,support_entry,settled_at)
		VALUES('codex','s','codex-otel-background','model','2026-12-20T12:00:00Z','2026-12-20T12:00:00Z','','2026-12-20T12:00:00Z');
	CREATE TRIGGER interrupt_identity_schema BEFORE UPDATE OF version ON schema_metadata
		WHEN NEW.version=42 BEGIN SELECT RAISE(ABORT,'interrupt identity schema'); END`)
	read, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := read.SchemaVersion(ctx); err != nil || v != 41 {
		t.Fatalf("legacy read-only version %d: %v", v, err)
	}
	if err := read.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Open(ctx, root); err == nil || !strings.Contains(err.Error(), "interrupt identity schema") {
		if got != nil {
			got.Close()
		}
		t.Fatalf("wanted commit interruption: %v", err)
	}
	if n := ownershipCount(t, old.DB, `SELECT count(*) FROM sqlite_master WHERE name IN
		('telemetry_jsonl_retracts_otel','usage_correction_evidence','usage_replay_pending')`); n != 1 ||
		ownershipCount(t, old.DB, `SELECT count(*) FROM pragma_table_xinfo('usage_source_files') WHERE name='client'`) != 0 ||
		ownershipCount(t, old.DB, `SELECT version FROM schema_metadata`) != 41 {
		t.Fatal("interruption did not restore schema 41")
	}
	ownershipExec(t, old.DB, "DROP TRIGGER interrupt_identity_schema")
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if v, err := core.SchemaVersion(ctx); err != nil || v != CurrentSchemaVersion {
		t.Fatalf("upgraded version %d: %v", v, err)
	}
	for _, want := range []struct{ path, client, kind string }{
		{"/not-opened/rollout.jsonl", "codex", "transcript"},
		{"/nested/home/.claude/projects/empty.jsonl", "", ""},
		{"/not-opened/conflict.jsonl", "", ""},
		{"/not-opened/agy", "antigravity", "conversation"},
		{"opencode:db-session:lineage:session", "opencode", "db-session"},
		{"otel:observation", "codex", "telemetry"},
		{"garbage", "", ""},
	} {
		var client, kind, format, cursor string
		err := core.DB.QueryRow(`SELECT coalesce(client,''),source_kind,format_id,adapter_cursor FROM usage_source_files WHERE path=?`, want.path).
			Scan(&client, &kind, &format, &cursor)
		if err != nil || client != want.client || kind != want.kind || format != "" || cursor != "" {
			t.Errorf("%q: identity %q/%q, format %q, cursor %q: %v", want.path, client, kind, format, cursor, err)
		}
	}
	if n := ownershipCount(t, core.DB, "SELECT sum(input_tokens) FROM usage_events"); n != 30 {
		t.Fatalf("migration changed accounted usage to %d", n)
	}
	if n := ownershipCount(t, core.DB, `SELECT count(*) FROM usage_source_files WHERE path='/not-opened/rollout.jsonl'
	  AND cursor=7 AND prefix_hash='prefix' AND parser_version=16`); n != 1 {
		t.Fatal("migration reset a reusable checkpoint")
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := reopened.SchemaVersion(ctx); err != nil || v != CurrentSchemaVersion ||
		ownershipCount(t, reopened.DB, `SELECT sum(input_tokens) FROM usage_events`) != 30 {
		t.Fatalf("second Open changed the migration result: schema=%d err=%v", v, err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	ownershipExec(t, core.DB, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('late','codex','s','late','2026-12-20T12:01:00Z','model',1,'/not-opened/rollout.jsonl',7)`)
	if n := ownershipCount(t, core.DB, "SELECT sum(input_tokens) FROM usage_events"); n != 31 {
		t.Fatalf("obsolete trigger removed contributions: %d", n)
	}
}

func TestSourceRowPendingEvidenceIndependentCandidatesAndVersions(t *testing.T) {
	ctx := t.Context()
	core, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	scope := UsageEvidenceScope{Client: sourceid.Codex, Thread: "thread", RangeStart: 1, RangeEnd: 10}
	p := PendingUsageEvidence{UsageEvidenceScope: scope, SourcePath: "/source", CandidateKey: "new-a", RecordFamily: "native",
		OldKeys: []string{"other", "old", "old"}, Candidate: UsageEvidenceVector{Input: 10}, ReadGeneration: "g1", ProofRevision: 1}
	put := func(p PendingUsageEvidence) {
		t.Helper()
		if err := PutPendingUsageEvidence(ctx, tx, p); err != nil {
			t.Fatal(err)
		}
	}
	put(p)
	put(p)
	b := p
	b.CandidateKey = "new-b"
	put(b)
	excluded := b
	excluded.Thread, excluded.SourcePath = "other-thread", "/other"
	put(excluded)
	read := func() []PendingUsageEvidence {
		t.Helper()
		items, err := FindPendingUsageEvidence(ctx, tx, scope, "old")
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := read()
	if len(items) != 2 || items[0].Key == items[1].Key {
		t.Fatalf("wanted both candidates: %+v", items)
	}
	for _, item := range items {
		if fmt.Sprint(item.OldKeys) != "[old other]" || item.Version != 1 {
			t.Fatalf("noncanonical or nonidempotent evidence: %+v", item)
		}
	}
	p.Candidate.Input, p.ReadGeneration = 12, "g2"
	put(p)
	if err := ClearPendingUsageEvidence(ctx, tx, p.Client, pendingUsageKey(p), 1); !errors.Is(err, ErrUsageEvidenceChanged) {
		t.Fatalf("stale evidence clear: %v", err)
	}
	if err := ClearPendingUsageEvidence(ctx, tx, p.Client, pendingUsageKey(p), 2); err != nil {
		t.Fatal(err)
	}
	items = read()
	if len(items) != 1 || items[0].Key != pendingUsageKey(b) {
		t.Fatalf("clearing one candidate touched its sibling: %+v", items)
	}
	invalid := b
	invalid.RangeEnd = invalid.RangeStart
	if err := ReplacePendingUsageEvidence(ctx, tx, items[0], invalid); err == nil {
		t.Fatal("invalid replacement was accepted")
	}
	if got := read(); len(got) != 1 || got[0].Key != items[0].Key || got[0].Version != items[0].Version {
		t.Fatalf("invalid replacement deleted or changed the prior evidence: %+v", got)
	}
	// A replacement under the same key also needs the version it read.
	revised := b
	revised.Candidate.Input++
	put(revised)
	if err := ReplacePendingUsageEvidence(ctx, tx, items[0], b); !errors.Is(err, ErrUsageEvidenceChanged) {
		t.Fatalf("stale evidence replacement: %v", err)
	}
	items = read()
	if len(items) != 1 || items[0].Version != 2 || items[0].Candidate != revised.Candidate {
		t.Fatalf("a stale replacement changed the evidence: %+v", items)
	}

	rebound := b
	rebound.RangeStart++
	if err := ReplacePendingUsageEvidence(ctx, tx, items[0], rebound); err != nil {
		t.Fatal(err)
	}
	if err := ReplacePendingUsageEvidence(ctx, tx, items[0], b); !errors.Is(err, ErrUsageEvidenceChanged) {
		t.Fatalf("old scope remained independently replaceable: %v", err)
	}
	if items := read(); len(items) != 1 || items[0].Key != pendingUsageKey(rebound) {
		t.Fatalf("scope replacement left stale or duplicate candidates: %+v", items)
	}
}

func TestSourceRowReplayClosurePersistsAndClearsOnlyCapturedGeneration(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { core.Close() }()
	ownershipExec(t, core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,parser_version,client,source_kind)
	  VALUES('/main','i',1,1,'h','same',16,'claude','transcript'),
	        ('/copy','j',1,1,'h','same',16,'claude','transcript'),
	        ('/other','k',1,1,'h','same',16,'codex','transcript')`)
	main := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/main")
	copy := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/copy")
	other := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/other")
	inTransaction := func(commit bool, action func(*sql.Tx) error) {
		t.Helper()
		tx, err := core.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := action(tx); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	mark := func(tx *sql.Tx, digest string) error {
		return ingest.DefaultRegistry().MarkSessionReplayWithEvidence(ctx, tx, sourceid.Claude, "same", ingest.DomainUsage, ingest.ReasonEvidence, digest)
	}
	capture := func(key sourceid.Key) ingest.UsageReplayCapture {
		t.Helper()
		got, err := ingest.CaptureUsageReplay(ctx, core.DB, key, "same")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	inTransaction(true, func(tx *sql.Tx) error {
		if err := ingest.MarkReplay(ctx, tx, main, ingest.DomainSession, ingest.ReasonEvidence); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
			t.Fatalf("session domain: %v", err)
		}
		return mark(tx, "first")
	})
	first := capture(main)
	inTransaction(true, func(tx *sql.Tx) error { return mark(tx, "first") })
	if got := capture(main); !first.Pending() || got != first || capture(other).Pending() {
		t.Fatalf("same evidence changed generation or crossed clients: %+v → %+v", first, got)
	}
	inTransaction(false, func(tx *sql.Tx) error { return ingest.CompleteUsageReplay(ctx, tx, main, first) })
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	core, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if got := capture(main); got != first {
		t.Fatalf("rollback or reopen cleared pending generation: %+v", got)
	}
	inTransaction(true, func(tx *sql.Tx) error { return mark(tx, "second") })
	newer := capture(main)
	inTransaction(true, func(tx *sql.Tx) error { return ingest.CompleteUsageReplay(ctx, tx, main, first) })
	if got := capture(main); newer == first || got != newer {
		t.Fatalf("stale completion cleared new evidence: %+v → %+v, now %+v", first, newer, got)
	}
	inTransaction(true, func(tx *sql.Tx) error { return ingest.CompleteUsageReplay(ctx, tx, main, newer) })
	inTransaction(true, func(tx *sql.Tx) error { return mark(tx, "second") })
	if capture(main).Pending() || !capture(copy).Pending() {
		t.Fatalf("retry replayed completed source or discarded incomplete sibling")
	}
	last := capture(copy)
	inTransaction(true, func(tx *sql.Tx) error { return ingest.CompleteUsageReplay(ctx, tx, copy, last) })
	if n := ownershipCount(t, core.DB, "SELECT count(*) FROM usage_replay_pending"); n != 0 {
		t.Fatalf("completed closure retained %d replay items", n)
	}
	if n := ownershipCount(t, core.DB, "SELECT count(*) FROM usage_source_files WHERE parser_version=16"); n != 3 {
		t.Fatal("replay requests rewrote existing parser revisions")
	}
}

// The session database keeps the requests of its own domain, with the same
// rules as the core: they survive a restart, an empty closure stays pending,
// and only the captured generation is cleared.
func TestSessionReplayMarksLiveInTheSessionDatabase(t *testing.T) {
	ctx := t.Context()
	root, core, sessions := servingTestStores(t)
	inTransaction := func(db *Store, commit bool, action func(*sql.Tx) error) {
		t.Helper()
		tx, err := db.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := action(tx); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	mark := func(digest string) func(*sql.Tx) error {
		return func(tx *sql.Tx) error {
			return ingest.DefaultRegistry().MarkSessionReplayWithEvidence(ctx, tx, sourceid.Claude, "same", ingest.DomainSession, ingest.ReasonEvidence, digest)
		}
	}
	main := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/main")
	late := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/late")
	other := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/other")
	capture := func(key sourceid.Key) ingest.ReplayCapture {
		t.Helper()
		got, err := ingest.CaptureReplay(ctx, sessions.DB, key, "same", ingest.DomainSession)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	complete := func(key sourceid.Key, captured ingest.ReplayCapture) func(*sql.Tx) error {
		return func(tx *sql.Tx) error { return ingest.CompleteReplay(ctx, tx, key, captured, ingest.DomainSession) }
	}
	pending := func(want int) {
		t.Helper()
		if n := ownershipCount(t, sessions.DB, `SELECT count(*) FROM session_replay_pending`); n != want {
			t.Fatalf("%d pending session requests, want %d", n, want)
		}
	}
	source := func(key, client string) {
		t.Helper()
		ownershipExec(t, sessions.DB, `INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at)
		  VALUES('`+key+`','i',1,1,0,'h',0,1,'2026-12-23T00:00:00Z');
		  INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES('`+key+`','`+client+`','same',1,'','')`)
	}

	// Each domain is refused in the other domain's database.
	inTransaction(core, true, func(tx *sql.Tx) error {
		if err := ingest.MarkReplay(ctx, tx, main, ingest.DomainSession, ingest.ReasonEvidence); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
			t.Fatalf("session mark in the core: %v", err)
		}
		return nil
	})
	inTransaction(sessions, true, func(tx *sql.Tx) error {
		if err := ingest.MarkReplay(ctx, tx, main, ingest.DomainUsage, ingest.ReasonEvidence); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
			t.Fatalf("usage mark in the session index: %v", err)
		}
		if err := ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "same", ingest.DomainUsage, ingest.ReasonEvidence); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
			t.Fatalf("usage session mark in the session index: %v", err)
		}
		return nil
	})
	pending(0)

	// Nothing is indexed for the session yet: the request waits for it.
	inTransaction(sessions, true, mark("first"))
	pending(1)
	empty := capture(main)
	inTransaction(sessions, true, complete(main, empty))
	pending(1)
	if ownershipCount(t, core.DB, `SELECT count(*) FROM usage_replay_pending`) != 0 {
		t.Fatal("a session request reached the core")
	}

	source("/main", "claude")
	source("/late", "claude")
	source("/other", "codex")
	inTransaction(sessions, true, mark("second"))
	pending(3) // The session and its two Claude sources, not the Codex one.
	first := capture(main)
	if first.SourceGeneration == 0 || first.SessionGeneration == 0 || first.SessionGeneration == empty.SessionGeneration || capture(other).Pending() {
		t.Fatalf("captures %+v after %+v, other client %+v", first, empty, capture(other))
	}
	inTransaction(sessions, true, mark("second"))
	if got := capture(main); got != first {
		t.Fatalf("the same evidence changed the generation: %+v, want %+v", got, first)
	}
	// A rolled back completion and a restart keep it.
	inTransaction(sessions, false, complete(main, first))
	core.Close()
	sessions.Close()
	var err error
	if sessions, err = OpenSessions(ctx, root); err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	if got := capture(main); got != first {
		t.Fatalf("a restart changed the generation: %+v, want %+v", got, first)
	}
	// Newer evidence survives the completion of an older capture.
	inTransaction(sessions, true, mark("third"))
	newer := capture(main)
	inTransaction(sessions, true, complete(main, first))
	if got := capture(main); newer == first || got != newer {
		t.Fatalf("a stale completion cleared newer evidence: %+v, want %+v", got, newer)
	}
	inTransaction(sessions, true, complete(main, newer))
	pending(2)
	inTransaction(sessions, true, complete(late, capture(late)))
	pending(0)
}

func TestSourceRowSessionReplayRetryPreservesNewerSourceEvidence(t *testing.T) {
	ctx := t.Context()
	core, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	ownershipExec(t, core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind)
	  VALUES('/main','i',1,1,'h','same','claude','transcript')`)
	key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/main")
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	mark := func() {
		t.Helper()
		if err := ingest.DefaultRegistry().MarkSessionReplayWithEvidence(ctx, tx, sourceid.Claude, "same",
			ingest.DomainUsage, ingest.ReasonEvidence, "session-proof"); err != nil {
			t.Fatal(err)
		}
	}
	mark()
	if err := ingest.MarkReplayWithEvidence(ctx, tx, key, ingest.DomainUsage, ingest.ReasonEvidence, "new-source-proof"); err != nil {
		t.Fatal(err)
	}
	capture, err := ingest.CaptureUsageReplay(ctx, tx, key, "same")
	if err != nil || capture.SourceGeneration == 0 {
		t.Fatalf("source capture: %+v, %v", capture, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind)
	  VALUES('/late','i',1,1,'h','same','claude','transcript')`); err != nil {
		t.Fatal(err)
	}
	mark()
	var generation uint64
	var digest string
	if err := tx.QueryRowContext(ctx, `SELECT generation,evidence_digest FROM usage_replay_pending
	  WHERE target_kind='source' AND target_key='/main'`).Scan(&generation, &digest); err != nil ||
		generation != capture.SourceGeneration || digest != "new-source-proof" {
		t.Fatalf("retry changed source evidence: generation=%d want=%d digest=%q: %v", generation, capture.SourceGeneration, digest, err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT evidence_digest FROM usage_replay_pending
	  WHERE target_kind='source' AND target_key='/late'`).Scan(&digest); err != nil || digest != "session-proof" {
		t.Fatalf("retry did not expand the closure to the newly found source: %q, %v", digest, err)
	}
}

func TestSourceRowPendingCoverageKeepsCompleteInventoryButRevisesPublication(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	generation, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.AcceptInventory(ctx, "observed", generation.Epoch, nil, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := core.FinishInventory(ctx, "observed", "complete"); err != nil {
		t.Fatal(err)
	}
	coverage := func(want string) {
		t.Helper()
		got, err := core.ReadSourceCoverage(ctx)
		if err != nil || got.State != want || got.InventoryID != "observed" {
			t.Fatalf("coverage=%+v, expect %s: %v", got, want, err)
		}
	}
	revision := func() int { return ownershipCount(t, core.DB, "SELECT revision FROM serving_generation") }
	coverage("complete")
	before := revision()
	item := PendingUsageEvidence{UsageEvidenceScope: UsageEvidenceScope{Client: "codex", Thread: "thread", RangeEnd: 1},
		SourcePath: "/source", CandidateKey: "candidate", RecordFamily: "native"}
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := PutPendingUsageEvidence(ctx, tx, item); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	coverage("partial")
	if got := revision(); got <= before {
		t.Fatalf("serving revision did not change: %d -> %d", before, got)
	}
	before = revision()
	ownershipExec(t, core.DB, "DELETE FROM usage_correction_evidence WHERE kind='pending'")
	coverage("complete")
	if got := revision(); got <= before {
		t.Fatalf("serving revision did not change on resolution: %d -> %d", before, got)
	}
}

func TestSourceRowIdentityRejectsIncompleteCurrentSchema(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, core.DB, "DROP TABLE usage_replay_pending")
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(ctx, root)
	if reader != nil {
		reader.Close()
	}
	if !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("current core without its replay table: %v", err)
	}
}
