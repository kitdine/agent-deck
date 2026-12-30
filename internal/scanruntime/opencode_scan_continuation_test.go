package scanruntime

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

func TestOpenCodeScanWideWorkerFinishesItsSweep(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin birth time")
	}
	w := newSweepWorker(t)
	w.patience = 5 * time.Minute
	f := &openCodeScanFixture{t: t, home: w.home, root: w.root, core: w.core}
	s := &scheduledOpenCode{batchRounds: w.batchRounds, fixture: f, db: f.create(true)}
	const sessions = 180
	s.seed(sessions, 1)
	s.attach()
	w.server.registry = s.registry
	w.server.databases[w.home] = s.databases
	now := time.Now()
	s.databases[0].schedule.now = func() time.Time {
		now = now.Add(80 * time.Millisecond)
		return now
	}

	const requestID = "wide-cli"
	request := w.send(requestID, ScopeUsage, func(req *wireRequest) { req.Serving = true })
	result := request.result()
	if result.ErrorFor(ScopeUsage) != nil || len(result.Usage.Issues) != 0 {
		t.Fatalf("request ended before its history was complete: %+v", result.Usage)
	}
	rounds := w.idle()
	if rounds < 3 || rounds > 64 || len(w.sweepsOf(requestID)) != 1 || s.coverage(s.core) != "complete" {
		t.Fatalf("coverage=%s rounds=%d request sweeps=%v", s.coverage(s.core), rounds, w.sweepsOf(requestID))
	}
	s.checkKeys(sessions)
}

func TestOpenCodeScanWideSweep(t *testing.T) {
	t.Run("accelerated", func(t *testing.T) {
		s := scheduledFixture(t)
		const sessions = 180
		s.seed(sessions, 1)
		s.done()
		wideOpenCodeAppend(t, s, "accelerated", sessions+1, 2, 80*time.Millisecond, true)
	})
	t.Run("scale", func(t *testing.T) {
		if os.Getenv("AGENTDECK_OC_WIDE") != "1" {
			t.Skip("enable the twenty-thousand-session fixture with AGENTDECK_OC_WIDE=1")
		}
		s := scheduledFixture(t)
		const sessions = 20000
		start := time.Now()
		s.seed(sessions, 1)
		seeded := time.Now()
		s.done()
		t.Logf("sessions=%d seed=%s initial=%s", sessions, seeded.Sub(start), time.Since(seeded))
		wideOpenCodeAppend(t, s, "accelerated", sessions+1, 2, time.Millisecond, true)
		wideOpenCodeAppend(t, s, "real clock", sessions+2, 3, 0, false)
	})
}

func TestOpenCodeScanYieldsAfterLastHistoryPage(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	clock := &batchClock{now: time.Now()}
	s.databases[0].schedule.now = clock.read
	s.adapter.observe = func(unit openCodeUnit) {
		if unit.Kind == "page" {
			clock.advance(databaseSlice)
		}
	}
	first := s.execute(waitingRound)
	sweep := s.adapter.sweep
	if first.databaseOutcome.Yielded != "waiting" || first.duty.done != "" || first.duty.sweep != sweep || sweep == "" {
		t.Fatalf("yield after the last page ended its bound request: %+v, %+v", first.databaseOutcome, first.duty)
	}
	if next := s.done(); next.duty.done != sweep {
		t.Fatalf("the next round did not finish the original sweep: %+v", next.duty)
	}
	s.checkKeys(1)
}

func wideOpenCodeAppend(t *testing.T, s *scheduledOpenCode, name string, records int, changedRows int64, step time.Duration, restart bool) {
	t.Helper()
	f := s.fixture
	previous := f.query("SELECT history_sweep_id FROM logical_container_registrations WHERE client='opencode'")
	observed := f.query("SELECT history_observed_at FROM logical_container_registrations WHERE client='opencode'")
	s.appendRow(records)
	now := time.Now()
	if step != 0 {
		s.databases[0].schedule.now = func() time.Time {
			now = now.Add(step)
			return now
		}
	} else {
		s.databases[0].schedule.now = nil
	}

	var sweep, completedSweep string
	var pages, views int64
	var yields int
	var healthyBeforeComplete, reopened bool
	fileSession := fmt.Sprintf("wide-sweep-%d", records)
	start := time.Now()
	for round := 1; round <= 64; round++ {
		s.units = nil
		r := s.roundOnly(t.Context(), waitingRound)
		if err := r.snapshot().ErrorFor(ScopeBoth); err != nil {
			t.Fatal(err)
		}
		pages += s.rows("page")
		views += s.rows("view")
		if s.adapter.sweep != "" && s.adapter.sweep != previous {
			if sweep != "" && s.adapter.sweep != sweep {
				t.Fatalf("the wait moved from sweep %q to %q", sweep, s.adapter.sweep)
			}
			sweep = s.adapter.sweep
		}
		if r.duty.done != "" {
			completedSweep = r.duty.done
		}
		if pages > changedRows || views > changedRows {
			t.Fatalf("%s reread unchanged sessions: page rows=%d view rows=%d", name, pages, views)
		}
		if r.databaseOutcome.Yielded != "" {
			yields++
			if r.duty.done == "" && s.coverage(s.core) == "partial" &&
				f.query("SELECT count(*) FROM usage_events WHERE client='codex' AND input_tokens=19 AND session_id=?", fileSession) == "1" {
				healthyBeforeComplete = true
			}
			if yields == 1 {
				writeServingSource(t, s.home, fileSession, s.now, 19)
			}
			if restart && !reopened && r.duty.sweep == sweep && sweep != "" &&
				f.query("SELECT history_sweep_id FROM logical_container_registrations WHERE client='opencode'") == sweep {
				clock := s.databases[0].schedule.now
				s.attach()
				s.databases[0].schedule.now = clock
				reopened = true
			}
		}
		if !r.databaseOutcome.More {
			if yields == 0 || !healthyBeforeComplete || completedSweep != sweep || sweep == "" || (restart && !reopened) ||
				f.query("SELECT history_observed_at FROM logical_container_registrations WHERE client='opencode'") == observed ||
				pages != changedRows || views != pages {
				t.Fatalf("%s ended out of order: yields=%d healthy=%t pages=%d views=%d sweep=%q duty=%+v", name, yields, healthyBeforeComplete, pages, views, sweep, r.duty)
			}
			s.checkKeys(records)
			t.Logf("%s records=%d wall=%s rounds=%d yields=%d page_rows=%d view_rows=%d", name, records, time.Since(start), round, yields, pages, views)
			return
		}
	}
	t.Fatalf("%s did not finish the frozen sweep in 64 rounds: yields=%d pages=%d views=%d", name, yields, pages, views)
}

func TestOpenCodeScanTruncationClearsRetry(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 3)
	f := s.fixture
	clock := &batchClock{now: time.Now()}
	s.databases[0].schedule.now = clock.read
	s.adapter.viewBudget = time.Nanosecond
	r := s.execute()
	key := f.query("SELECT source_key FROM opencode_session_state")
	start := clock.read()
	retry := s.databases[0].schedule.retries[currentUnit+key]
	if !r.databaseOutcome.More || !retry.until.After(start) || !errors.Is(retry.err, context.DeadlineExceeded) ||
		f.query("SELECT current_reason FROM opencode_session_state") != usage.CurrentViewTimeout {
		t.Fatalf("did not establish current retry: %+v %+v", r.databaseOutcome, retry)
	}
	f.exec(s.db, "DELETE FROM session_message WHERE seq>1")
	s.adapter.viewBudget = 0
	r = s.execute(waitingRound)
	if !clock.read().Equal(start) || r.databaseOutcome.More || s.input() != 3 ||
		f.query("SELECT current_status FROM opencode_session_state") != "finalized" ||
		f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current'") != "1" {
		t.Fatalf("truncation waited for the old retry: %+v, units=%v", r.databaseOutcome, s.units)
	}
}

// A range that ended without full proof stays unproven when a later slice, or
// a new process, carries it into its own inventory.
func TestOpenCodeScanCarryKeepsUnprovenRange(t *testing.T) {
	const unprovenDone = `SELECT count(*) FROM opencode_session_state s
 WHERE s.history_done=1 AND (json_extract(s.head_evidence,'$.history.state') IS NOT 'reusable'
   OR EXISTS(SELECT 1 FROM usage_correction_evidence p WHERE p.client='opencode' AND p.kind='pending' AND p.source_path=s.source_key))`
	const misclassifiedCheckpoints = `SELECT count(*) FROM source_domain_checkpoints c
 JOIN opencode_session_state s ON s.source_key=c.source_path
 WHERE c.inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1)
   AND c.committed_token IS NOT NULL AND s.history_done=1
   AND (json_extract(s.head_evidence,'$.history.state') IS NOT 'reusable'
     OR EXISTS(SELECT 1 FROM usage_correction_evidence p WHERE p.client='opencode' AND p.kind='pending' AND p.source_path=s.source_key))
   AND c.state<>'failed'`
	for _, restart := range []bool{false, true} {
		for _, kind := range []string{"lost tail", "pending evidence"} {
			name := kind
			if restart {
				name += " after a restart"
			}
			t.Run(name, func(t *testing.T) {
				s := scheduledFixture(t)
				f := s.fixture
				clock := &batchClock{now: time.Now()}
				edited := false
				if kind == "lost tail" {
					s.seed(3, 1500)
				} else {
					for _, id := range []string{"a", "b"} {
						f.session(s.db, id, 1)
						f.message(s.db, id, "m"+id, 1, 5, 3)
						f.exec(s.db, "UPDATE session_message SET time_updated=NULL WHERE session_id=?", id)
					}
					s.done()
					f.exec(s.db, "UPDATE session_message SET time_updated=7,data=json_set(data,'$.tokens.input',9) WHERE session_id='a'")
					f.message(s.db, "b", "later", 2, 6, 1)
				}
				observe := func(u openCodeUnit) {
					if kind == "lost tail" && u.Kind == "head" {
						s.databases[0].schedule.rows[u.Key] = 768
					}
					if u.Kind == "page" {
						clock.advance(databaseSlice)
						if kind == "lost tail" && !edited {
							edited = true
							for i := 1; i <= 3; i++ {
								if id := fmt.Sprintf("s%06d", i); strings.HasSuffix(u.Key, base64.RawURLEncoding.EncodeToString([]byte(id))) {
									f.exec(s.db, "DELETE FROM session_message WHERE seq>100 AND session_id=?", id)
									t.Logf("%s lost its tail", id)
								}
							}
						}
					}
				}
				bind := func() { s.adapter.observe, s.databases[0].schedule.now = observe, clock.read }
				bind()
				unprovenSweep := ""
				carried := false
				for round := 1; round <= 40; round++ {
					wasUnproven := unprovenSweep != ""
					r := s.roundOnly(t.Context(), waitingRound)
					if wasUnproven && s.adapter.sweep == unprovenSweep &&
						f.query("SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1) AND committed_token IS NOT NULL") != "0" {
						carried = true
					}
					if bad := f.query(misclassifiedCheckpoints); bad != "0" {
						t.Fatalf("round %d carried an unproven range as complete (misclassified=%s, checkpoints=%s)", round, bad,
							f.query("SELECT group_concat(state) FROM source_domain_checkpoints WHERE inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1)"))
					}
					if unprovenSweep == "" && f.query(unprovenDone) != "0" {
						unprovenSweep = f.query("SELECT history_sweep_id FROM opencode_session_state WHERE history_done=1 AND json_extract(head_evidence,'$.history.state') IS NOT 'reusable' LIMIT 1")
					}
					if r.databaseOutcome.Yielded != "" && restart {
						s.attach()
						bind()
					}
					if r.duty.done != "" {
						if !carried {
							t.Fatal("the unproven range was never carried into a later inventory")
						}
						if s.coverage(s.core) == "complete" && f.query(unprovenDone) != "0" {
							t.Fatal("the sweep ended complete with an unproven range")
						}
						if kind == "lost tail" && !restart {
							if s.coverage(s.core) != "partial" {
								t.Fatalf("expected partial coverage after lost tail carry, got %s", s.coverage(s.core))
							}
							s.adapter.observe = nil
							s.done()
						}
						return
					}
				}
				t.Fatal("the sweep did not end")
			})
		}
	}
}
