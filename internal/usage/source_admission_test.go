package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func claudeAdmissionSource(t *testing.T, s *Service, records int) string {
	t.Helper()
	path := filepath.Join(s.Home, ".claude", "projects", "project", "source.jsonl")
	lines := make([]string, records)
	for i := range lines {
		lines[i] = claudeAssistant("s", fmt.Sprintf("m%05d", i), "2026-11-01T00:00:00Z", "")
	}
	writeSource(t, path, lines...)
	return path
}

const admissionRowsSQL = `SELECT (SELECT count(*) FROM usage_events)+(SELECT count(*) FROM usage_source_files)+(SELECT count(*) FROM usage_sessions)`

// A held source writes nothing on either publication path and keeps its
// checkpoint. Once admitted, it is counted once.
func TestAdmissionHoldsSourceBeforeEveryWrite(t *testing.T) {
	for _, records := range []int{2, 2*writeTxRows + 10} {
		t.Run(fmt.Sprintf("records=%d", records), func(t *testing.T) {
			s := identityService(t)
			path := claudeAdmissionSource(t, s, records)
			decision := HoldSource
			var asked []int
			s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
				asked = append(asked, len(claim.Events))
				if claim.Key != sourceid.PathKey(sourceid.Claude, sourceid.Transcript, path) || claim.Session != "s" {
					t.Errorf("claim %+v", claim.Key)
				}
				var written int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM usage_events`).Scan(&written); err != nil {
					return 0, err
				}
				if written+len(claim.Events) != records {
					t.Errorf("asked after %d of %d records with %d left", written, records, len(claim.Events))
				}
				return decision, nil
			}
			for range 2 {
				if stats := scanFacts(t, s); stats["imported"] != 0 || !slices.Equal(s.HeldSources(), []string{path}) {
					t.Fatalf("held scan: %v, %v", stats, s.HeldSources())
				}
				if n := identityCount(t, s, admissionRowsSQL); n != 0 {
					t.Fatalf("a held source wrote %d rows", n)
				}
				if n := identityCount(t, s, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`); n != 0 {
					t.Fatal("a held source settled the watch fingerprint")
				}
			}
			if stats, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 || stats["imported"] != 0 || !slices.Equal(s.HeldSources(), []string{path}) {
				t.Fatalf("held rebuild: %v, %v, %v", stats, warnings, err)
			}
			if n := identityCount(t, s, admissionRowsSQL); n != 0 {
				t.Fatalf("a held rebuild wrote %d rows", n)
			}
			decision, asked = AdmitSource, nil
			if stats := scanFacts(t, s); stats["imported"] != records || len(s.HeldSources()) != 0 {
				t.Fatalf("admitted scan: %v, %v", stats, s.HeldSources())
			}
			// One question per block that commits, each before its write.
			want := []int{records}
			for want[len(want)-1] > writeTxRows {
				want = append(want, want[len(want)-1]-writeTxRows)
			}
			if !slices.Equal(asked, want) {
				t.Fatalf("asked with %v records left, want %v", asked, want)
			}
			if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 10*records {
				t.Fatalf("admission counted %d tokens, want %d", n, 10*records)
			}
			scanFacts(t, s)
			if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 10*records {
				t.Fatalf("a repeated scan counted %d tokens", n)
			}
		})
	}
}

// Coverage of a held source stays uncommitted, so its inventory cannot
// complete, and another source is not affected.
func TestAdmissionLeavesHeldCoverageOpen(t *testing.T) {
	s := identityService(t)
	path := claudeAdmissionSource(t, s, 2)
	other := filepath.Join(filepath.Dir(path), "other.jsonl")
	writeSource(t, other, claudeAssistant("free", "o1", "2026-11-01T00:00:00Z", ""))
	inventory, err := s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var sources []store.InventorySource
	for _, entry := range inventory.Entries {
		sources = append(sources, store.InventorySource{Path: entry.Path, Identity: entry.Identity, End: entry.Size})
	}
	epoch := int64(identityCount(t, s, `SELECT epoch FROM derived_snapshot_generation`))
	if err := s.Store.AcceptInventory(t.Context(), "held", epoch, sources, s.now()); err != nil {
		t.Fatal(err)
	}
	s.CoverageInventoryID = "held"
	s.Admission = func(_ context.Context, _ *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
		if claim.Key.Stored == path {
			return HoldSource, nil
		}
		return AdmitSource, nil
	}
	if stats, err := s.ScanInventory(t.Context(), inventory); err != nil || stats["imported"] != 1 {
		t.Fatalf("scan: %v, %v", stats, err)
	}
	if got := tableRows(t, s, `SELECT source_path,state FROM source_domain_checkpoints ORDER BY source_path`); len(got) != 2 ||
		identityCount(t, s, `SELECT count(*) FROM source_domain_checkpoints WHERE (source_path=?)=(state='pending')`, path) != 2 {
		t.Fatalf("coverage %v", got)
	}
	if err := s.Store.FinishInventory(t.Context(), "held", "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
		t.Fatalf("an inventory with a held source completed: %v", err)
	}
}

// A takeover and its source commit in one transaction, however large the
// source is.
func TestAdmissionTakesOverInOneTransaction(t *testing.T) {
	records := 2*writeTxRows + 10
	s := identityService(t)
	claudeAdmissionSource(t, s, records)
	identityExec(t, s, `CREATE TABLE synthetic_takeover(event_key TEXT)`)
	decision := AdmitWhole
	s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
		if len(claim.Events) != records {
			t.Errorf("a source to take over was split: %d of %d records left", len(claim.Events), records)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO synthetic_takeover VALUES(?)`, claim.Events[0].Key)
		return decision, err
	}
	written := func() int {
		return identityCount(t, s, admissionRowsSQL) + identityCount(t, s, `SELECT count(*) FROM synthetic_takeover`)
	}
	identityExec(t, s, `CREATE TRIGGER synthetic_crash BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
	if _, err := s.Scan(t.Context()); err == nil {
		t.Fatal("scan succeeded without its checkpoint")
	}
	if n := written(); n != 0 {
		t.Fatalf("an interrupted takeover left %d rows", n)
	}
	identityExec(t, s, `DROP TRIGGER synthetic_crash`)
	refused := errors.New("dependency unknown")
	admit := s.Admission
	s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
		if _, err := admit(ctx, tx, claim); err != nil {
			return 0, err
		}
		return 0, refused
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, refused) || written() != 0 {
		t.Fatalf("a failed decision left %d rows: %v", written(), err)
	}
	s.Admission = admit
	if stats := scanFacts(t, s); stats["imported"] != records {
		t.Fatalf("takeover: %v", stats)
	}
	if identityCount(t, s, `SELECT count(*) FROM synthetic_takeover`) != 1 || identityCount(t, s, `SELECT count(*) FROM usage_events`) != records {
		t.Fatal("the takeover and its source did not commit together")
	}
}

// Legacy Codex records have no native identity. After a rewrite an anchored
// record stays one use, an independent turn counts, and only the turn that
// might repeat a missing record waits. All of it commits with the read
// position, and the wait can be found again by thread and range.
func TestLegacyRecordsWithoutIdentityCommitWithTheReadPosition(t *testing.T) {
	root := t.TempDir()
	s := openIdentityService(t, root)
	path := treePath(s, "without-identity")
	meta, turn := treeMeta(t, treeParent, treeParent, nil), func(id string) string { return treeContext(t, id, id, "gpt-5.4") }
	kept := []string{meta, turn("a"), treeLegacy(t, treeTokens(10, 0, 0), treeTokens(10, 0, 0))}
	writeSource(t, path, append(slices.Clone(kept), turn("b"), treeLegacy(t, treeTokens(4, 0, 0), treeTokens(14, 0, 0)))...)
	scanFacts(t, s)
	original := tableRows(t, s, `SELECT event_key,input_tokens FROM usage_events ORDER BY event_key`)
	missing := tableRows(t, s, `SELECT event_key FROM usage_events WHERE event_id='b'`)
	writeSource(t, path, append(slices.Clone(kept),
		turn("b"), treeLegacy(t, treeTokens(6, 0, 0), treeTokens(16, 0, 0)),
		turn("c"), treeLegacy(t, treeTokens(3, 0, 0), treeTokens(19, 0, 0)))...)
	ledger := func() []string {
		var state []string
		for _, table := range []string{"usage_events", "usage_source_files", "usage_sessions", "usage_correction_evidence"} {
			rows := tableRows(t, s, "SELECT * FROM "+table)
			slices.Sort(rows)
			state = append(state, rows...)
		}
		return state
	}
	before := ledger()
	for _, event := range []string{"INSERT ON usage_correction_evidence", "INSERT ON usage_source_files"} {
		identityExec(t, s, `CREATE TRIGGER synthetic_crash BEFORE `+event+` BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
		if _, err := s.Scan(t.Context()); err == nil {
			t.Fatalf("%s: scan succeeded", event)
		}
		identityExec(t, s, `DROP TRIGGER synthetic_crash`)
		if got := ledger(); !slices.Equal(got, before) {
			t.Fatalf("%s: an interrupted rewrite left rows behind: %v -> %v", event, before, got)
		}
	}
	scanFacts(t, s)
	check := func(stage string) store.PendingUsageEvidence {
		t.Helper()
		if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 10+4+3 {
			t.Fatalf("%s: counted %d tokens, want the old 14 and the independent 3", stage, n)
		}
		for _, row := range original {
			if !slices.Contains(tableRows(t, s, `SELECT event_key,input_tokens FROM usage_events ORDER BY event_key`), row) {
				t.Fatalf("%s: lost %s", stage, row)
			}
		}
		if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE path=? AND cursor=size`, path); n != 1 {
			t.Fatalf("%s: the read position did not advance", stage)
		}
		tx, err := s.Store.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		scope := store.UsageEvidenceScope{Client: sourceid.Codex, Thread: treeParent, RangeEnd: math.MaxInt64}
		found, err := store.FindPendingUsageEvidence(t.Context(), tx, scope, "")
		if err != nil || len(found) != 1 || found[0].Candidate.Input != 6 || !slices.Equal(found[0].OldKeys, missing) {
			t.Fatalf("%s: waiting records %+v, %v; want one for %v", stage, found, err, missing)
		}
		scope.RangeStart, scope.RangeEnd = found[0].RangeEnd, math.MaxInt64
		if after, err := store.FindPendingUsageEvidence(t.Context(), tx, scope, ""); err != nil || len(after) != 0 {
			t.Fatalf("%s: a disjoint range found %+v, %v", stage, after, err)
		}
		// A decision made from another version changes nothing.
		if err := store.ClearPendingUsageEvidence(t.Context(), tx, sourceid.Codex, found[0].Key, found[0].Version+1); !errors.Is(err, store.ErrUsageEvidenceChanged) {
			t.Fatalf("%s: cleared another version: %v", stage, err)
		}
		stale, next := found[0], found[0]
		stale.Version++
		next.OldKeys = nil
		if err := store.ReplacePendingUsageEvidence(t.Context(), tx, stale, next); !errors.Is(err, store.ErrUsageEvidenceChanged) {
			t.Fatalf("%s: replaced another version: %v", stage, err)
		}
		return found[0]
	}
	first := check("rewrite")
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s = openIdentityService(t, root)
	if stats, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 || stats["imported"]+stats["updated"] != 0 {
		t.Fatalf("replay: %v, %v, %v", stats, warnings, err)
	}
	if again := check("replay after restart"); again.Key != first.Key || again.Version != first.Version {
		t.Fatalf("a replay changed the wait: %+v -> %+v", first, again)
	}
	// Removing the source ends the wait without counting it. The same bytes
	// coming back prove nothing new either.
	hidden := path + ".moved"
	if err := os.Rename(path, hidden); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 17 {
		t.Fatalf("a removed source left %d tokens", n)
	}
	if err := os.Rename(hidden, path); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	check("restored")
	if stats := scanFacts(t, s); stats["imported"] != 0 {
		t.Fatalf("a scan after the restoration imported %v", stats)
	}
	// A later independent turn is counted once, whatever still waits.
	appendSource(t, path, turn("d"), treeLegacy(t, treeTokens(2, 0, 0), treeTokens(21, 0, 0)))
	scanFacts(t, s)
	if _, _, err := s.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 19 {
		t.Fatalf("an independent append left %d tokens, want 19", n)
	}
}

// What the callback wrote before it held a source is undone with the source,
// wherever it was asked. Another source of the same transaction stays.
func TestAdmissionUndoesHeldTakeover(t *testing.T) {
	for _, records := range []int{2, 2*writeTxRows + 10} {
		t.Run(fmt.Sprintf("records=%d", records), func(t *testing.T) {
			s := identityService(t)
			path := claudeAdmissionSource(t, s, records)
			other := filepath.Join(filepath.Dir(path), "other.jsonl")
			writeSource(t, other, claudeAssistant("free", "o1", "2026-11-01T00:00:00Z", ""))
			identityExec(t, s, `CREATE TABLE synthetic_takeover(source TEXT)`)
			decision := HoldSource
			s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
				if _, err := tx.ExecContext(ctx, `INSERT INTO synthetic_takeover VALUES(?)`, claim.Key.Stored); err != nil {
					return 0, err
				}
				if claim.Key.Stored == path {
					return decision, nil
				}
				return AdmitWhole, nil
			}
			takeovers := func() []string {
				return tableRows(t, s, `SELECT source FROM synthetic_takeover ORDER BY source`)
			}
			scanFacts(t, s)
			if got := takeovers(); !slices.Equal(got, []string{other}) || !slices.Equal(s.HeldSources(), []string{path}) {
				t.Fatalf("held scan kept the takeovers of %v, held %v", got, s.HeldSources())
			}
			// The replay an earlier failure asked for stays due with it.
			s.Failures = ingest.NewFailureCache(nil)
			for _, source := range []string{path, other} {
				src := ingest.Source{Client: "claude", Path: source}
				s.Failures.Remember(src, ingest.SourceFailure(src, ingest.ErrSourceChanged), s.Home, true)
			}
			if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
				t.Fatalf("held rebuild: %v, %v", warnings, err)
			}
			if !s.Failures.NeedsReplay(path) || s.Failures.NeedsReplay(other) {
				t.Fatal("a held rebuild settled the replay of its source")
			}
			if got := takeovers(); !slices.Equal(got, []string{other, other}) {
				t.Fatalf("held rebuild kept the takeovers of %v", got)
			}
			decision = AdmitWhole
			if stats := scanFacts(t, s); stats["imported"] != records || !slices.Contains(takeovers(), path) {
				t.Fatalf("admitted scan: %v, %v", stats, takeovers())
			}
		})
	}
}

// A source whose bytes did not change can still wait for another one. It is
// asked for before its coverage is reused, and nothing the callback writes
// for it is kept, so no takeover runs twice.
func TestAdmissionHoldsUnchangedSource(t *testing.T) {
	type observed struct{ asked, unchanged int }
	start := func(t *testing.T) (*Service, string, *SourceAdmission, *observed) {
		s := identityService(t)
		path := claudeAdmissionSource(t, s, 2)
		writeSource(t, filepath.Join(filepath.Dir(path), "other.jsonl"), claudeAssistant("free", "o1", "2026-11-01T00:00:00Z", ""))
		identityExec(t, s, `CREATE TABLE synthetic_takeover(source TEXT)`)
		decision, seen := HoldSource, &observed{}
		scanFacts(t, s)
		identityExec(t, s, `DELETE FROM settings WHERE key='watch.fingerprint.usage'`)
		s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
			if claim.Key.Stored != path {
				return AdmitSource, nil
			}
			seen.asked++
			if claim.Unchanged {
				seen.unchanged++
				if claim.Session != "s" || len(claim.Events) != 0 {
					t.Errorf("claim of an unchanged source %+v", claim)
				}
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO synthetic_takeover VALUES(?)`, claim.Key.Stored)
			return decision, err
		}
		return s, path, &decision, seen
	}
	fingerprint := `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`
	states := `SELECT group_concat(state) FROM (SELECT state FROM source_domain_checkpoints WHERE inventory_id=(SELECT max(inventory_id) FROM inventory_runs) ORDER BY source_path)`
	accept := func(t *testing.T, s *Service, id string) Inventory {
		t.Helper()
		s.CoverageInventoryID = ""
		inventory, err := s.Inventory(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		acceptUsageCoverage(t, s, id, inventory)
		return inventory
	}
	t.Run("batch reuse", func(t *testing.T) {
		s, path, decision, seen := start(t)
		inventory := accept(t, s, "round-1")
		for _, round := range []struct {
			decision SourceAdmission
			states   string
			held     []string
			settled  int
		}{{HoldSource, "complete,pending", []string{path}, 0}, {AdmitWhole, "complete,complete", nil, 1}} {
			*decision, *seen = round.decision, observed{}
			stats, err := s.ScanInventory(t.Context(), inventory)
			if err != nil || stats["imported"]+stats["updated"] != 0 {
				t.Fatalf("scan: %v, %v", stats, err)
			}
			if *seen != (observed{1, 1}) || !slices.Equal(s.HeldSources(), round.held) {
				t.Fatalf("asked %+v, held %v, want one question and %v", *seen, s.HeldSources(), round.held)
			}
			if got := tableRows(t, s, states); len(got) != 1 || got[0] != round.states {
				t.Fatalf("coverage %v, want %s", got, round.states)
			}
			if n := identityCount(t, s, fingerprint); n != round.settled {
				t.Fatalf("%d fingerprints, want %d", n, round.settled)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM synthetic_takeover`); n != 0 {
				t.Fatalf("a reused source ran %d takeovers", n)
			}
		}
		if err := s.Store.FinishInventory(t.Context(), "round-1", "complete"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("without coverage", func(t *testing.T) {
		s, path, decision, seen := start(t)
		scanFacts(t, s)
		if *seen != (observed{1, 1}) || !slices.Equal(s.HeldSources(), []string{path}) || identityCount(t, s, fingerprint) != 0 {
			t.Fatalf("asked %+v, held %v", *seen, s.HeldSources())
		}
		*decision = AdmitSource
		scanFacts(t, s)
		if len(s.HeldSources()) != 0 || identityCount(t, s, fingerprint) != 1 {
			t.Fatalf("still held %v", s.HeldSources())
		}
	})
	// The reducer finds the checkpoint current only after the plan was made.
	t.Run("single reuse", func(t *testing.T) {
		s, path, decision, seen := start(t)
		inventory := accept(t, s, "round-1")
		inventory.Mutated = []string{path}
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
			t.Fatal(err)
		}
		if *seen != (observed{1, 1}) || !slices.Equal(s.HeldSources(), []string{path}) || tableRows(t, s, states)[0] != "complete,pending" {
			t.Fatalf("asked %+v, held %v, coverage %v", *seen, s.HeldSources(), tableRows(t, s, states))
		}
		*decision = AdmitSource
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil || tableRows(t, s, states)[0] != "complete,complete" {
			t.Fatalf("coverage %v, %v", tableRows(t, s, states), err)
		}
	})
	// Batches of one round share the service. The round is not settled while
	// one of them held a source.
	t.Run("finalized batches", func(t *testing.T) {
		s, path, decision, _ := start(t)
		inventory := accept(t, s, "round-1")
		s.CoverageBatch = true
		for _, entry := range inventory.Entries {
			batch := inventory
			batch.Entries = []InventoryEntry{entry}
			if _, err := s.ScanInventory(t.Context(), batch); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(s.HeldSources(), []string{path}) {
			t.Fatalf("held %v", s.HeldSources())
		}
		if err := s.FinalizeInventory(t.Context(), inventory, nil); err != nil || identityCount(t, s, fingerprint) != 0 {
			t.Fatalf("a round with a held source settled its fingerprint: %v", err)
		}
		*decision = AdmitSource
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
			t.Fatal(err)
		}
		if err := s.FinalizeInventory(t.Context(), inventory, nil); err != nil || identityCount(t, s, fingerprint) != 1 {
			t.Fatalf("the round is not settled: %v", err)
		}
	})
	t.Run("checkpoint only", func(t *testing.T) {
		s := identityService(t)
		path := treePath(s, "metadata")
		writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "a", "a", "gpt-5.4"), treeLegacy(t, treeTokens(10, 0, 0), treeTokens(10, 0, 0)))
		scanFacts(t, s)
		// Compression replaces the file and keeps the records.
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll(data, nil))
		removeRollout(t, path)
		checkpoint := `SELECT identity,size,modified_at,changed_at,prefix_hash FROM usage_source_files`
		before := tableRows(t, s, checkpoint)
		inventory := accept(t, s, "round-1")
		decision, unchanged := HoldSource, 0
		s.Admission = func(_ context.Context, _ *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
			if claim.Unchanged {
				unchanged++
			}
			return decision, nil
		}
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil || unchanged != 1 || len(s.HeldSources()) != 1 {
			t.Fatalf("held %v after %d questions, %v", s.HeldSources(), unchanged, err)
		}
		if got := tableRows(t, s, checkpoint); !slices.Equal(got, before) || tableRows(t, s, states)[0] != "pending" {
			t.Fatalf("a held source moved its checkpoint: %v -> %v, %v", before, got, tableRows(t, s, states))
		}
		decision = AdmitSource
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil || slices.Equal(tableRows(t, s, checkpoint), before) || tableRows(t, s, states)[0] != "complete" {
			t.Fatalf("admitted: %v, %v", tableRows(t, s, states), err)
		}
	})
}

// A stricter answer after a committed block is a conflict. The rest of the
// source is not written, and the next scan asks for all of it.
func TestAdmissionRefusesStricterAnswerBetweenBlocks(t *testing.T) {
	records := 2*writeTxRows + 1
	for name, stricter := range map[string]SourceAdmission{"hold": HoldSource, "whole": AdmitWhole} {
		for _, block := range []int{2, 3} {
			t.Run(fmt.Sprintf("%s at block %d", name, block), func(t *testing.T) {
				s := identityService(t)
				claudeAdmissionSource(t, s, records)
				identityExec(t, s, `CREATE TABLE synthetic_takeover(source TEXT)`)
				calls := 0
				s.Admission = func(ctx context.Context, tx *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
					if calls++; calls < block {
						return AdmitSource, nil
					}
					_, err := tx.ExecContext(ctx, `INSERT INTO synthetic_takeover VALUES('late')`)
					return stricter, err
				}
				if _, err := s.Scan(t.Context()); !errors.Is(err, ErrAdmissionTightened) || !ingest.NeedsRetry(err) {
					t.Fatalf("a stricter answer: %v", err)
				}
				if n := identityCount(t, s, `SELECT (SELECT count(*) FROM synthetic_takeover)+(SELECT count(*) FROM usage_source_files)`); n != 0 || len(s.HeldSources()) != 0 {
					t.Fatalf("a refused source left %d rows, held %v", n, s.HeldSources())
				}
				if n := identityCount(t, s, `SELECT count(*) FROM usage_events`); n != (block-1)*writeTxRows {
					t.Fatalf("%d committed events", n)
				}
				s.Admission = func(_ context.Context, _ *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
					if len(claim.Events) != records {
						t.Errorf("asked for %d of %d records", len(claim.Events), records)
					}
					return AdmitWhole, nil
				}
				scanFacts(t, s)
				if n := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); n != 10*records || identityCount(t, s, `SELECT count(*) FROM usage_source_files`) != 1 {
					t.Fatalf("counted %d tokens, want %d", n, 10*records)
				}
			})
		}
	}
}

func ingestCounts(metrics *ingest.Metrics) map[string]int64 {
	counts := map[string]int64{}
	for _, count := range slices.Concat(metrics.Counts(), metrics.ClassifiedCounts()) {
		counts[count.Key] = count.Value
	}
	return counts
}

// A standalone scan counts the bodies, proofs and compressed streams it reads
// itself. With a coordinator the shared body is counted there, once.
func TestUsageScanMeasuresItsReads(t *testing.T) {
	size := func(s *Service) int64 {
		return int64(identityCount(t, s, `SELECT sum(size) FROM usage_source_files`))
	}
	t.Run("plain", func(t *testing.T) {
		s := identityService(t)
		s.Metrics = &ingest.Metrics{}
		path := claudeAdmissionSource(t, s, 3)
		scanFacts(t, s)
		first := ingestCounts(s.Metrics)
		if first["plain_read_bytes"] != size(s) || first["read_bytes"] != size(s) || first["verification_read_bytes"] < size(s) || first["compressed_read_bytes"] != 0 {
			t.Fatalf("first scan of %d bytes: %v", size(s), first)
		}
		scanFacts(t, s)
		if again := ingestCounts(s.Metrics); again["plain_read_bytes"] != first["plain_read_bytes"] || again["verification_read_bytes"] != first["verification_read_bytes"] {
			t.Fatalf("an unchanged scan read %v after %v", again, first)
		}
		old := size(s)
		appendSource(t, path, claudeAssistant("s", "appended", "2026-11-01T00:00:01Z", ""))
		scanFacts(t, s)
		if grown := ingestCounts(s.Metrics); grown["plain_read_bytes"]-first["plain_read_bytes"] != size(s)-old {
			t.Fatalf("an append of %d bytes read %v after %v", size(s)-old, grown, first)
		}
	})
	t.Run("compressed", func(t *testing.T) {
		s := identityService(t)
		s.Metrics = &ingest.Metrics{}
		body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "row"))
		packed := rolloutEncoder(t).EncodeAll(body, nil)
		writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "source.jsonl.zst"), packed)
		scanFacts(t, s)
		got := ingestCounts(s.Metrics)
		if got["compressed_read_bytes"] != int64(len(packed)) || got["decompressed_bytes"] != int64(len(body)) || got["plain_read_bytes"] != 0 {
			t.Fatalf("%d compressed and %d decoded bytes measured as %v", len(packed), len(body), got)
		}
	})
	t.Run("shared", func(t *testing.T) {
		s := identityService(t)
		s.Metrics = &ingest.Metrics{}
		claudeAdmissionSource(t, s, 3)
		sources, err := s.Sources(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		s.PreparedSources = sources
		s.Coordinator = ingest.NewCoordinator(sources, ingest.Options{Metrics: s.Metrics})
		s.Coordinator.ConsumerDone(ingest.ConsumerSession)
		inventory, err := s.PlanForCoordinator(t.Context(), s.Coordinator)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
			t.Fatal(err)
		}
		if got := ingestCounts(s.Metrics); got["read_bytes"] != size(s) || got["plain_read_bytes"] != size(s) {
			t.Fatalf("a shared body of %d bytes measured as %v", size(s), got)
		}
	})
	t.Run("coverage batches", func(t *testing.T) {
		s := identityService(t)
		s.Metrics = &ingest.Metrics{}
		claudeAdmissionSource(t, s, 1)
		scanFacts(t, s)
		if got := ingestCounts(s.Metrics)["usage_coverage_batches"]; got != 0 {
			t.Fatalf("a scan without an inventory counted %d coverage batches", got)
		}
		inventory, err := s.Inventory(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		entry := inventory.Entries[0]
		epoch := int64(identityCount(t, s, `SELECT epoch FROM derived_snapshot_generation`))
		if err := s.Store.AcceptInventory(t.Context(), "measured", epoch, []store.InventorySource{{Path: entry.Path, Identity: entry.Identity, End: entry.Size}}, s.now()); err != nil {
			t.Fatal(err)
		}
		s.CoverageInventoryID = "measured"
		if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
			t.Fatal(err)
		}
		if got := ingestCounts(s.Metrics)["usage_coverage_batches"]; got != 1 {
			t.Fatalf("one coverage commit counted as %d", got)
		}
		if err := s.Store.FinishInventory(t.Context(), "measured", "complete"); err != nil {
			t.Fatal(err)
		}
	})
}
