package scanruntime

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/klauspost/compress/zstd"
)

func TestAntigravityProofCatchUpSchedulesUnverifiableSource(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, true), "proof", "", "")
	path := fixture.Log(t, root, "proof", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, ""))
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != 1 || sources[0].Path != path {
		t.Fatalf("discover: %+v, %v", sources, err)
	}
	r := newRound(home)
	r.usageFailures, r.sessionFailures = ingest.NewFailureCache(nil), ingest.NewFailureCache(nil)
	failure := ingest.SourceProofFailure(sources[0], store.ErrAntigravityProofUnavailable)
	r.usageFailures.Remember(sources[0], failure, home, false)
	plan := r.planNativeCatchup(sources, usage.Inventory{Appended: []string{path}}, false)
	if !plan.paths[path] {
		t.Fatal("retryable Antigravity source was not scheduled after the session scan")
	}
}

// The two indexes need not have observed the same clean rewrite. Give the
// leader an actual scan of the rewrite and a later append before the worker
// has to catch up. No checkpoint or proof is supplied by the fixture.
func scanProofLeader(t *testing.T, root, home string, usageFirst bool) {
	t.Helper()
	ctx := t.Context()
	lock, err := store.AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	sessions, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	uf, err := core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	sf, err := core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	proofs := store.NewAntigravityProofRound(ctx, root, store.AntigravityProofAccess{
		Usage: core, Session: sessions, UsageFailures: uf, SessionFailures: sf, AllWriters: true,
	})
	if proofs == nil {
		t.Fatal("no scan proof round")
	}
	defer proofs.Close()
	if usageFirst {
		s := usage.New(core, home)
		s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
		s.ProofRound, s.Failures = proofs, uf
		_, err = s.Scan(ctx)
	} else {
		_, err = session.ScanWithOptions(ctx, sessions.DB, home, session.ScanOptions{ProofRound: proofs, Failures: sf})
	}
	if err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != 1 {
		t.Fatalf("leader discovery %d: %v", len(sources), err)
	}
	leader, follower := ingest.AntigravityProofSession, ingest.AntigravityProofUsage
	if usageFirst {
		leader, follower = follower, leader
	}
	loan := proofs.Prepare(ctx, follower, sources[0]).Lender()
	target := proofs.Prepare(ctx, leader, sources[0]).Target()
	if loan == nil || target == nil {
		t.Fatalf("missing published evidence: leader=%t follower=%t", loan != nil, target != nil)
	}
	clean, ok := loan.Replaces(target)
	if !ok || target.Current().Cursor != 183 || clean.Cursor != 220 || loan.Current().Cursor != sources[0].Size {
		t.Fatalf("replacement=%t clean=%d leader=%d follower=%d file=%d", ok, clean.Cursor, loan.Current().Cursor, target.Current().Cursor, sources[0].Size)
	}
}

func TestAntigravityProofRoundCatchUp(t *testing.T) {
	for _, tc := range []struct {
		name                string
		usageFirst, serving bool
	}{
		{"ordinary_usage_leads", true, false}, {"ordinary_session_leads", false, false},
		{"startup_usage_leads", true, true}, {"startup_session_leads", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, home, root := t.Context(), t.TempDir(), acpStateRoot(t)
			native := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
			a := fixture.Planner(1, 11, `,"text":"Alpha"`)
			b := fixture.Planner(2, 12, `,"text":"Beta"`)
			const k = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"
			path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, a)
			now := time.Now()
			run := func(serving bool, at time.Time) Result {
				t.Helper()
				r := newRound(home)
				r.serving, r.cacheNow = serving, func() time.Time { return at }
				r.execute(ctx, root, false)
				v, err := r.wait(ctx, ScopeBoth)
				if err != nil || v.ErrorFor(ScopeBoth) != nil || len(v.Usage.Issues)+len(v.Session.Issues) != 0 {
					t.Fatalf("scan: %+v, %v", v, err)
				}
				return v
			}
			run(false, now.AddDate(0, 0, -1))
			if err := os.WriteFile(path, []byte(k+a), 0600); err != nil {
				t.Fatal(err)
			}
			scanProofLeader(t, root, home, tc.usageFirst)
			fixture.Append(t, path, b[len(b)/2:])
			scanProofLeader(t, root, home, tc.usageFirst)
			if tc.serving {
				// Another day's history belongs to a separate startup batch.
				old := now.AddDate(0, 0, -7)
				history := writeServingSource(t, home, "history", old, 17)
				if err := os.Chtimes(history, old, old); err != nil {
					t.Fatal(err)
				}
				sources, err := ingest.Discover(home)
				if err != nil || len(servingSourceBatches(sources, now)) != 2 || servingSettled(ctx, root, home, func() time.Time { return now }) {
					t.Fatalf("expected an unsettled two-batch startup: %v", err)
				}
			}
			got := run(tc.serving, now)
			want := 1
			if tc.usageFirst {
				want = 0
			}
			if got.Usage.Changes["malformed"] != want {
				t.Fatalf("catch-up changes: %v", got.Usage.Changes)
			}
			if next := run(tc.serving, now); next.Usage.Changes["malformed"] != 0 {
				t.Fatalf("unchanged rescan: %v", next.Usage.Changes)
			}

			core, err := store.OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			index, err := store.OpenSessionsReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			var prefix string
			for db, q := range map[*store.Store]string{
				core:  "SELECT cursor,prefix_hash,antigravity_proof FROM usage_source_files WHERE path=?",
				index: "SELECT cursor,prefix_hash,antigravity_proof FROM session_sources WHERE source_path=?",
			} {
				var cursor int
				var hash string
				var proof []byte
				if err := db.DB.QueryRowContext(ctx, q, path).Scan(&cursor, &hash, &proof); err != nil || cursor != 311 || hash == "" || prefix != "" && hash != prefix || len(proof) == 0 {
					t.Fatalf("checkpoint %d prefix %q proof bytes %d: %v", cursor, hash, len(proof), err)
				}
				prefix = hash
			}
			var facts, tokens int
			if err := core.DB.QueryRowContext(ctx, "SELECT count(*),sum(input_tokens) FROM usage_events WHERE session_id='proof'").Scan(&facts, &tokens); err != nil || facts != 1 || tokens != 11 {
				t.Fatalf("facts=%d tokens=%d: %v", facts, tokens, err)
			}
			for word, want := range map[string]int{"Alpha": 1, "Beta": 0} {
				docs, err := session.Search(ctx, index.DB, word)
				if err != nil || len(docs) != want {
					t.Fatalf("%s: %d docs, %v", word, len(docs), err)
				}
			}
		})
	}
}

// A shared Codex read exercises concurrent consumers in the same accepted
// inventory. After the native summary and its log disappear, both guarded
// writers must retire their evidence while retaining historical usage.
func TestAntigravityProofRaceSharedScanAndRemoval(t *testing.T) {
	for _, mode := range []string{"ordinary", "startup"} {
		t.Run(mode, func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			native := fixture.Roots(t, home)[0]
			summary := fixture.Summary(t, native, true)
			fixture.Row(t, summary, "removed", "", "")
			path := fixture.Log(t, native, "removed", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, `,"text":"WithdrawnTranscript"`))
			now := time.Now()
			history := writeServingSource(t, home, "shared", now, 25)
			scan := func(at time.Time) {
				t.Helper()
				r := newRound(home)
				r.serving, r.cacheNow = mode == "startup", func() time.Time { return at }
				r.execute(t.Context(), root, false)
				v, err := r.wait(t.Context(), ScopeBoth)
				if err != nil || v.ErrorFor(ScopeBoth) != nil || len(v.Usage.Issues)+len(v.Session.Issues) != 0 {
					t.Fatalf("scan: %+v, %v", v, err)
				}
			}
			scan(now)
			s := acpOpen(t, root)
			if !s.found(t, "WithdrawnTranscript") || s.events(t, "removed") != "1 11" ||
				acpRow(t, s.core.DB, "SELECT antigravity_proof IS NOT NULL FROM usage_source_files WHERE path=?", path) != "1" ||
				acpRow(t, s.sessions.DB, "SELECT antigravity_proof IS NOT NULL FROM session_sources WHERE source_path=?", path) != "1" {
				t.Fatal("missing initial publication")
			}
			if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='removed'"); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{path, history} {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			scan(now.AddDate(0, 0, 1))
			if s.found(t, "WithdrawnTranscript") || s.events(t, "removed") != "1 11" ||
				acpRow(t, s.core.DB, "SELECT changed_at,antigravity_proof IS NULL FROM usage_source_files WHERE path=?", path) != "-2 1" ||
				acpRow(t, s.sessions.DB, "SELECT count(*) FROM session_sources WHERE source_path=?", path) != "0" {
				t.Fatal("removal did not revoke both proofs and retain usage")
			}
		})
	}
}

// Exercise the actual sealed plans, not a timing threshold. A legal append is
// skipped by both shared-stream consumers but must not enter the catch-up set.
func TestAntigravityProofRoundAppendScheduling(t *testing.T) {
	checkAppendScheduling(t, false)
}

func TestAntigravityProofRoundPartialProgress(t *testing.T) {
	checkAppendScheduling(t, true)
}

func checkAppendScheduling(t *testing.T, truncated bool) {
	t.Helper()
	ctx, home, root := t.Context(), t.TempDir(), acpStateRoot(t)
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	fixture.Row(t, summary, "proof", "", "")
	a, b := fixture.Planner(1, 11, `,"text":"Alpha"`), fixture.Planner(2, 12, `,"text":"Beta"`)
	path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, a)
	if v := acpRound(t, home, root); v.ErrorFor(ScopeBoth) != nil {
		t.Fatal(v)
	}

	checkPlan := func(want string) {
		t.Helper()
		sources, err := ingest.Discover(home)
		if err != nil {
			t.Fatal(err)
		}
		db := acpOpen(t, root)
		r := newRound(home)
		if r.usageFailures, err = db.core.LoadSourceFailures(ctx, ingest.ConsumerUsage); err != nil {
			t.Fatal(err)
		}
		if r.sessionFailures, err = db.core.LoadSourceFailures(ctx, ingest.ConsumerSession); err != nil {
			t.Fatal(err)
		}
		c := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
		defer c.Close()
		svc := usage.New(db.core, home)
		svc.Failures = r.usageFailures
		changes, usageErr, sessionErr := r.planRound(ctx, sources, db.core, db.sessions, svc)
		if err := errors.Join(usageErr, sessionErr); err != nil {
			t.Fatal(err)
		}
		inv, err := changes.usage.PlanForCoordinator(ctx, c, sourcePaths(sources), true)
		if err != nil {
			t.Fatal(err)
		}
		current, err := planSessionScan(ctx, changes, db.sessions, home, sources, c)
		if err != nil {
			t.Fatal(err)
		}
		for _, src := range sources {
			if src.Native == nil {
				continue
			}
			for _, domain := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
				if skipped, err := c.SkippedSource(src.Path, domain); err != nil || !skipped {
					t.Fatalf("native stream %s: skipped=%v err=%v", domain, skipped, err)
				}
			}
		}
		plan := r.planNativeCatchup(sources, inv, current)
		if want == "" && (plan.done != nil || len(plan.paths) != 0) || want != "" && (plan.done == nil || len(plan.paths) != 1 || !plan.paths[want]) {
			t.Fatalf("catch-up paths %v, want only %q", plan.paths, want)
		}
	}
	checkPlan("")
	const k = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"
	if err := os.WriteFile(path, []byte(k+a), 0600); err != nil {
		t.Fatal(err)
	}
	scanProofLeader(t, root, home, false)
	fixture.Append(t, path, b[len(b)/2:])
	scanProofLeader(t, root, home, false)
	checkPlan(path)

	// A local-only scan cannot borrow. Persist that real failure alongside
	// a readable source, then append to the independent log between scans.
	fixture.Row(t, summary, "other", "", "")
	other := fixture.Log(t, native, "other", platform.AntigravityPrimaryLog, a)
	if err := WithMaintenance(ctx, root, 0, func(ctx context.Context) error {
		proofs := store.ReserveLocalAntigravityProofRound(ctx, root, ingest.AntigravityProofUsage)
		defer proofs.Close()
		core, err := store.Open(ctx, root)
		if err != nil {
			return err
		}
		defer core.Close()
		if !proofs.BindLocal(ctx, core) {
			return store.ErrAntigravityProofUnavailable
		}
		s := usage.New(core, home)
		s.ProofRound = proofs
		if s.PreparedSources, err = ingest.Discover(home); err != nil {
			return err
		}
		_, err = s.Scan(ctx)
		return err
	}); !ingest.NeedsRetry(err) || len(ingest.SourceFailures(err)) != 1 || ingest.SourceFailures(err)[0].Path != path {
		t.Fatalf("expected one retryable local refusal: %v", err)
	}
	fixture.Append(t, other, b)
	wantSources, wantIssues, wantState := 2, 0, "complete"
	if truncated {
		// Same incomplete Codex frame as TestCompressedRolloutRoundCoverageAndRetry.
		// It belongs to the first portion alongside the independent append.
		rollout := writeServingSource(t, home, "a", time.Now(), 19)
		body, err := os.ReadFile(rollout)
		if err != nil {
			t.Fatal(err)
		}
		encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false), zstd.WithEncoderConcurrency(1))
		if err != nil {
			t.Fatal(err)
		}
		defer encoder.Close()
		frame := encoder.EncodeAll(body, nil)
		if err := os.WriteFile(rollout+".zst", frame[:len(frame)-1], 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(rollout); err != nil {
			t.Fatal(err)
		}
		wantSources, wantIssues, wantState = 3, 1, "partial"
	}
	checkPlan(path)
	r := newRound(home)
	r.execute(ctx, root, false)
	got, err := r.wait(ctx, ScopeBoth)
	if err != nil || got.ErrorFor(ScopeBoth) != nil || len(got.Usage.Issues) != wantIssues || len(got.Session.Issues) != wantIssues ||
		got.Usage.Changes["malformed"] != 1 || got.Usage.Changes["files"] != wantSources || got.Usage.Changes["imported"] != 1 {
		t.Fatalf("combined scan: %+v, %v", got, err)
	}
	if truncated && got.Usage.Issues[0].Reason != "rollout_truncated_or_empty" {
		t.Fatalf("unexpected usage issue: %+v", got.Usage.Issues)
	}
	db := acpOpen(t, root)
	coverage, err := db.core.ReadSourceCoverage(ctx)
	if err != nil || coverage.InventoryID != r.inventoryID || coverage.State != wantState || coverage.Sources != wantSources || coverage.Committed != 2 {
		t.Fatalf("usage coverage %+v, err=%v", coverage, err)
	}
	p := r.progress.Usage
	if p.Total == nil || *p.Total != coverage.Sources || p.Skipped != 0 || p.Committed != coverage.Committed {
		t.Fatalf("usage progress %+v (inventory size %d), SQLite coverage %+v", p, wantSources, coverage)
	}
	if db.events(t, "proof") != "1 11" || db.events(t, "other") != "2 23" || !db.found(t, "Beta") {
		t.Fatal("independent append and catch-up did not both publish")
	}
	checkPlan("")
	fixture.Append(t, other, fixture.Planner(3, 13, ""))
	checkPlan("")
}

// The first startup of a new day also takes the batch path when only one
// native transcript has grown. Both consumers read just the new records.
func TestAntigravityProofRaceStartupAppend(t *testing.T) {
	home, root := t.TempDir(), acpStateRoot(t)
	native := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, false), "append", "", "")
	path := fixture.Log(t, native, "append", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, ""))
	if v := acpRound(t, home, root); v.ErrorFor(ScopeBoth) != nil {
		t.Fatal(v)
	}
	delta := fixture.Planner(2, 12, `,"text":"AfterStartup"`)
	fixture.Append(t, path, delta)
	tomorrow := time.Now().AddDate(0, 0, 1)
	r := newRound(home)
	r.serving, r.cacheNow = true, func() time.Time { return tomorrow }
	if servingSettled(t.Context(), root, home, r.cacheNow) {
		t.Fatal("expected an unsettled startup")
	}
	records := traced(t, func() { r.execute(t.Context(), root, false) })
	if v, err := r.wait(t.Context(), ScopeBoth); err != nil || v.ErrorFor(ScopeBoth) != nil || len(v.Usage.Issues)+len(v.Session.Issues) != 0 {
		t.Fatalf("startup: %+v, %v", v, err)
	}
	if got := scanEnd(t, records)["read_bytes"]; got != int64(2*len(delta)) {
		t.Fatalf("startup read_bytes = %d, want %d", got, 2*len(delta))
	}
	db := acpOpen(t, root)
	if db.events(t, "append") != "2 23" || !db.found(t, "AfterStartup") {
		t.Fatal("the append did not reach both indexes")
	}
}
