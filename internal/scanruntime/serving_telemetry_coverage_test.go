package scanruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

func TestCompletedRoundsRetainCoverageWithTelemetrySessions(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "serving"}[serving], func(t *testing.T) {
			ctx := context.Background()
			home := physicalTempDir(t)
			root := filepath.Join(home, ".agentdeck")
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			input, output, cached := int64(1000), int64(10), int64(0)
			received := now.Add(-2 * telemetry.SettleAfter)
			_, err = telemetry.Import(ctx, core, []telemetry.Record{{Producer: "codex_exec", ProducerVersion: "0.165.0", Originator: "codex_exec", Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: "background", Model: "gpt-5", RecordAt: received.UTC().Format(time.RFC3339Nano), InputTokens: &input, OutputTokens: &output, CachedTokens: &cached}}, received)
			if err != nil {
				t.Fatal(err)
			}
			generation, err := core.DerivedSnapshotGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := core.AcceptInventory(ctx, "ownership-proof", generation.Epoch, nil, now.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := core.FinishInventory(ctx, "ownership-proof", "complete"); err != nil {
				t.Fatal(err)
			}
			if settled, err := core.SettleTelemetry(ctx, now, telemetry.SettleAfter); err != nil || settled.Owned != 1 {
				t.Fatalf("ownership=%+v err=%v", settled, err)
			}
			if err := core.Close(); err != nil {
				t.Fatal(err)
			}
			writeServingSource(t, home, "jsonl-session", now, 10)
			for pass := 0; pass < 2; pass++ {
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return now }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("pass %d result=%+v err=%v", pass, result, err)
				}
				publication, err := (desktop.Service{StateRoot: root, Home: home, Now: r.cacheNow}).ReadServingSnapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if publication.Header.UsageCoverage.State != "complete" || publication.Header.SessionCoverage.State != "complete" || slices.Contains(publication.Payload.Warnings, "source_update_pending") {
					t.Fatalf("pass %d final coverage invalidated: usage=%+v session=%+v warnings=%v", pass, publication.Header.UsageCoverage, publication.Header.SessionCoverage, publication.Payload.Warnings)
				}
			}
		})
	}
}

// Each ready settlement visits an owned thread once, even if its marker
// does not change. Count attempts inside SQLite, including no-op upserts.
func TestScanSettlementCount(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		f.file("today", 7, true)
		f.file("historical", 12, false)
		i3aObservation(t, f.core, "round-owned", i3aLate, "late-response")
		i3aExec(t, f.core, `UPDATE telemetry_observations SET received_at='2000-01-01T00:00:00Z' WHERE observation_key='round-owned';
		CREATE TABLE settle_calls(id TEXT);
		CREATE TRIGGER count_settlements BEFORE INSERT ON telemetry_sessions BEGIN INSERT INTO settle_calls VALUES(NEW.session_id); END`)
		batches := 0
		r := f.complete(serving, func(r *round) { r.beforeServingBatch = func(int) { batches++ } })
		if serving && batches < 2 {
			t.Fatalf("only %d batches", batches)
		}
		if n := count(t, f.core.DB, "SELECT count(*) FROM settle_calls WHERE id=?", i3aLate); n != 1 {
			t.Fatalf("settled %d times in round %s, want exactly once", n, r.id)
		}
		if n := count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE session_id=? AND source_path LIKE 'otel:%'", i3aLate); n != 1 {
			t.Fatalf("projected %d rows", n)
		}
	})
}

// The orphan is outside discovery. In the early case a concurrent assessment
// supplies its identity as the partial inventory is sealed. In the late case the
// fact appears only as the otherwise complete inventory is being sealed.
func TestScanPendingCoverage(t *testing.T) {
	for _, phase := range []string{"finish", "settle"} {
		t.Run(phase, func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				f := newBatchRounds(t)
				ctx := t.Context()
				g, err := f.core.DerivedSnapshotGeneration(ctx)
				if err != nil {
					t.Fatal(err)
				}
				f.file("known", 7, true)
				i3aObservation(t, f.core, "kept", i3aRetained, "keep")
				i3aObservation(t, f.core, "taken", i3aCounted, "match")
				if err = f.core.AcceptInventory(ctx, "prior", g.Epoch, nil, i3aNow); err != nil {
					t.Fatal(err)
				}
				if err = f.core.FinishInventory(ctx, "prior", "complete"); err != nil {
					t.Fatal(err)
				}
				if res, err := f.core.SettleTelemetry(ctx, i3aNow, time.Minute); err != nil || res.Owned != 2 {
					t.Fatalf("setup %+v %v", res, err)
				}
				if err := telemetry.ProjectSessionIndex(ctx, f.core, f.sessions); err != nil {
					t.Fatal(err)
				}
				if n := count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE source_path LIKE 'otel:%'"); n != 2 {
					t.Fatalf("initial projection %d", n)
				}
				i3aObservation(t, f.core, "new", i3aLate, "next")
				path := filepath.Join(f.home, "orphan.jsonl")
				writeUnassessedSource(t, path)
				i3aExec(t, f.core, "CREATE TABLE identity_probe(path TEXT)")
				i3aExec(t, f.core, "INSERT INTO identity_probe VALUES(?)", path)
				const orphan = `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
				SELECT 'orphan','codex','other','other','2026-10-01T02:00:00Z','gpt-5',10,1,path,0 FROM identity_probe;`
				if phase == "finish" {
					i3aExec(t, f.core, `CREATE TRIGGER introduce AFTER UPDATE OF inventory_id ON domain_coverage_heads BEGIN `+orphan+` END;
					CREATE TRIGGER assess AFTER UPDATE OF state ON inventory_runs WHEN NEW.state='pending' AND OLD.state='pending'
					BEGIN INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash,thread_id)
					SELECT 'codex','transcript',path,'known',0,0,'','' FROM identity_probe; END`)
				} else {
					i3aExec(t, f.core, `CREATE TRIGGER introduce BEFORE UPDATE OF state ON inventory_runs WHEN NEW.state='pending' AND OLD.state='pending' BEGIN `+orphan+` END`)
				}
				if err := f.core.SetSetting(ctx, "watch.fingerprint.session", "prior"); err != nil {
					t.Fatal(err)
				}
				// After capture, commit an equal takeover and a conflicting
				// candidate through the rollout writer, before usage finishes.
				published := false
				publish := func() {
					if published {
						return
					}
					published = true
					ledger := i3aFixture{root: f.root, home: f.home, core: f.core, index: f.sessions}
					if !ledger.publishRollout(t, i3aCounted, "match", 13) || ledger.publishRollout(t, i3aRetained, "keep", 12) {
						t.Fatal("rollout admission mismatch")
					}
				}
				r := f.run(ctx, serving, func(r *round) { r.beforeImport = publish; r.beforeServingBatch = func(int) { publish() } })
				got := r.snapshot()
				if !published || !r.settlement.committed || !errors.Is(r.settlement.err, store.ErrTelemetrySourceIdentityPending) {
					t.Fatalf("missing committed prefix %+v", r.settlement)
				}
				if count(t, f.core.DB, "SELECT count(*) FROM usage_events WHERE event_key=?", i3aNativeKey("match", i3aCounted)) != 1 ||
					count(t, f.core.DB, "SELECT count(*) FROM usage_events WHERE event_key='otel:taken'") != 0 ||
					count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='kept' AND event_key='otel:kept'") != 1 ||
					count(t, f.core.DB, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND thread_id=?", i3aRetained) != 1 ||
					count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE session_id=? AND source_path LIKE 'otel:%'", i3aCounted) != 0 {
					t.Fatal("committed takeover not reflected or unproved contribution lost")
				}
				if got.Usage.State != "failed" || got.Usage.ErrorCode != "source_identity_pending" || got.Session.State != "failed" || got.Session.ErrorCode != "source_identity_pending" {
					t.Errorf("expected pending failures in both domains: %+v", got)
				}
				if f.coverage(f.core) != "partial" || count(t, f.core.DB, "SELECT count(*) FROM inventory_runs WHERE inventory_id='prior' AND state='complete'") != 1 {
					t.Errorf("coverage=%s or previous boundary lost", f.coverage(f.core))
				}
				if v, ok, err := f.core.Setting(ctx, "watch.fingerprint.session"); err != nil || !ok || v != "prior" {
					t.Errorf("advanced fingerprint %q %v", v, err)
				}
				if count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE source_path LIKE 'otel:%' AND session_id=?", i3aRetained) != 1 ||
					count(t, f.core.DB, "SELECT count(*) FROM session_origins WHERE session_id=?", i3aRetained) != 1 {
					t.Error("committed ownership was not projected and classified")
				}
				want := int64(0)
				if phase == "finish" {
					want = 1
				}
				if int64(r.settlement.result.Owned) != want || r.settlement.result.Changed != (want > 0) {
					t.Errorf("saved result=%+v want %d new", r.settlement, want)
				}
				if n := count(t, f.core.DB, `SELECT count(*) FROM telemetry_contributions WHERE observation_key='new'`); n != want {
					t.Errorf("new contribution=%d want %d", n, want)
				}
			})
		})
	}
}

// The remaining historical source needs only confirmation. Removing the
// unreadable file makes both the missing fingerprint and the failure cache
// change in this round, even though no new body is admitted.
func TestSettlementAfterTransientFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 0000")
	}
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		ctx := t.Context()
		f.file("history", 7, false)
		bad := f.file("temporary", 9, false)
		if err := os.Chmod(bad, 0); err != nil {
			t.Fatal(err)
		}
		seed := f.complete(false)
		if err := os.Remove(bad); err != nil {
			t.Fatal(err)
		}
		if len(seed.snapshot().Usage.Issues) == 0 || f.input() != 7 {
			t.Fatalf("missing initial read failure: %+v", seed.snapshot())
		}
		checkSettings := func(fingerprint bool) {
			t.Helper()
			for key, want := range map[string]bool{"watch.fingerprint.usage": fingerprint, "scan.source_failures.usage": !fingerprint, "scan.source_failures.session": !fingerprint} {
				value, found, err := f.core.Setting(ctx, key)
				if err != nil || found != want || found && value == "" {
					t.Fatalf("%s present=%v want=%v err=%v", key, found, want, err)
				}
			}
		}
		checkSettings(false)
		stageObservation(t, f.core, "due-after-clear", i3aLate)
		// Observe durable SQL operations, independent of the final result fields.
		i3aExec(t, f.core, `CREATE TABLE seals (usage_ready INTEGER, session_ready INTEGER);
 CREATE TRIGGER observe_seal AFTER UPDATE OF state ON inventory_runs WHEN OLD.state='pending' AND NEW.state='pending'
 BEGIN INSERT INTO seals SELECT EXISTS(SELECT 1 FROM settings WHERE key='watch.fingerprint.usage')
 AND NOT EXISTS(SELECT 1 FROM settings WHERE key='scan.source_failures.usage'),
 NOT EXISTS(SELECT 1 FROM settings WHERE key='scan.source_failures.session'); END;
 CREATE TABLE settlements (thread TEXT);
 CREATE TRIGGER observe_settle BEFORE INSERT ON telemetry_sessions BEGIN INSERT INTO settlements VALUES(NEW.session_id); END`)
		var r *round
		records := traced(t, func() { r = f.run(ctx, serving) })
		got := r.snapshot()
		checkSettings(true)
		if got.Usage.State != "completed" || got.Session.State != "completed" || !r.settlement.committed || r.settlement.err != nil || r.settlement.result.Owned != 1 {
			t.Fatalf("after removal usage=%s session=%s settlement=%+v", got.Usage.State, got.Session.State, r.settlement)
		}
		// Ordinary sessions save their failures only after usageDone.
		if count(t, f.core.DB, "SELECT count(*) FROM seals") != 1 || count(t, f.core.DB, "SELECT count(*) FROM seals WHERE usage_ready AND session_ready=?", serving) != 1 {
			t.Fatal("inventory seal did not follow the expected domain writes")
		}
		if count(t, f.core.DB, "SELECT count(*) FROM settlements WHERE thread=?", i3aLate) != 1 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='due-after-clear'") != 1 {
			t.Fatal("settlement did not run exactly once")
		}
		for _, db := range []*store.Store{f.core, f.sessions} {
			view, err := db.ReadSourceCoverage(ctx)
			if err != nil || view.InventoryID != r.inventoryID || view.State != "complete" || view.Sources != 1 || view.Committed != 1 {
				t.Fatalf("coverage=%+v err=%v", view, err)
			}
		}
		if serving {
			counts := scanEnd(t, records)
			if counts["body_batches"] != 0 || counts["confirmation_batches"] != 1 || counts["read_bytes"] != 0 {
				t.Fatalf("not a metadata-only round: %v", counts)
			}
			attempts := stageRecords(records, "publication.attempt")
			if len(attempts) != 2 || attempts[0].N["today_only"] != 1 || attempts[1].N["today_only"] != 0 {
				t.Fatalf("today and final publication attempts: %+v", attempts)
			}
			commits := stageRecords(records, "publication.commit")
			if len(commits) != 2 || commits[0].N["coverage_complete"] != 1 || commits[1].N["coverage_complete"] != 1 {
				t.Fatalf("unconfirmed today or final publication: %+v", commits)
			}
		}
		if again := f.complete(serving); again.settlement.result.Owned != 0 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 1 {
			t.Fatalf("retry %+v", again.settlement)
		}
	})
}

// A batch confirms the unchanged checkpoint once. The full closing session
// scan checks it again. A failure there must precede both terminal writes.
func TestMetadataOnlyClosingScanFailure(t *testing.T) {
	f := newBatchRounds(t)
	f.file("history", 7, false)
	f.complete(false)
	stageObservation(t, f.core, "unsettled", i3aLate)
	i3aExec(t, f.sessions, `CREATE TRIGGER reject_close BEFORE UPDATE OF state ON source_domain_checkpoints
 WHEN OLD.state='complete' AND NEW.state='complete' BEGIN SELECT RAISE(ABORT,'closing scan refused'); END`)
	r := f.run(t.Context(), true)
	if got := r.snapshot(); got.Usage.State != "failed" || got.Session.State != "failed" || r.settlement.seal != nil || r.settlement.committed || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 0 {
		t.Fatalf("closing scan result=%+v settlement=%+v", got, r.settlement)
	}
	for _, db := range []*store.Store{f.core, f.sessions} {
		if count(t, db.DB, "SELECT count(*) FROM inventory_runs WHERE inventory_id=? AND state='failed'", r.inventoryID) != 1 {
			t.Fatalf("premature terminal coverage %s", f.coverage(db))
		}
	}
	i3aExec(t, f.sessions, "DROP TRIGGER reject_close")
	if next := f.complete(true); next.settlement.result.Owned != 1 {
		t.Fatalf("retry %+v", next.settlement)
	}
}

func TestMetadataOnlyExternalWriteAfterSeal(t *testing.T) {
	f := newBatchRounds(t)
	f.file("history", 7, false)
	prior := f.complete(false)
	stageObservation(t, f.core, "due", i3aLate)
	var writeErr error
	probe := &settlementWindow{Context: t.Context(), beforeReadiness: func() {
		writeErr = f.core.SetSetting(t.Context(), "external", "changed")
	}, beforeResolution: func() { t.Error("unconfirmed settlement reached resolution") }}
	r := f.run(probe, true)
	if writeErr != nil || !errors.Is(r.settlement.err, store.ErrCoverageConflict) || r.settlement.committed || r.snapshot().Usage.State != "failed" || f.coverage(f.core) == "complete" || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 0 {
		t.Fatalf("late write=%v settlement=%+v", writeErr, r.settlement)
	}
	if count(t, f.core.DB, "SELECT count(*) FROM inventory_runs WHERE inventory_id=? AND state='complete'", prior.inventoryID) != 1 {
		t.Fatal("discarded previous complete boundary")
	}
	if retry := f.complete(true); retry.settlement.result.Owned != 1 {
		t.Fatalf("retry %+v", retry.settlement)
	}
}

// Even without a new removal, finalizing a previous interruption writes a source checkpoint.
func TestMetadataOnlyRetiresPendingMissing(t *testing.T) {
	f := newBatchRounds(t)
	f.file("history", 7, false)
	gone := f.file("retired", 4, false)
	f.complete(false)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	// Interrupt after marking a removed source but before final retirement.
	i3aExec(t, f.core, `CREATE TRIGGER interrupt_retirement BEFORE UPDATE OF changed_at ON usage_source_files
 WHEN OLD.changed_at=-1 AND NEW.changed_at=-2 BEGIN SELECT RAISE(ABORT,'interrupted retirement'); END`)
	if failed := f.run(t.Context(), false); failed.snapshot().Usage.State != "failed" || count(t, f.core.DB, "SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-1", gone) != 1 {
		t.Fatalf("missing source was not left pending: %+v", failed.snapshot())
	}
	i3aExec(t, f.core, "DROP TRIGGER interrupt_retirement")
	stageObservation(t, f.core, "after-interruption", i3aLate)
	r, _, commits := f.publications(true)
	if count(t, f.core.DB, "SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-2", gone) != 1 || count(t, f.core.DB, "SELECT count(*) FROM usage_events WHERE source_path=?", gone) != 1 || r.settlement.result.Owned != 1 || len(commits) != 2 || commits[0].N["coverage_complete"] != 1 {
		t.Fatalf("missing source recovery: %+v commits=%+v", r.settlement, commits)
	}
}
