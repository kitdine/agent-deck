package scanruntime

import (
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// A completed checkpoint alone does not exclude a reader at the last frame.
// RESTART must also obtain the WAL reader locks. Use a fresh non-checkpointed
// WAL for each observation, keeping the original writer open throughout.
func openCodeLockRestart(db *sql.DB) (int, error) {
	var busy, frames, copied int
	err := db.QueryRow("PRAGMA wal_checkpoint(RESTART)").Scan(&busy, &frames, &copied)
	if err != nil || frames <= 0 || busy == 0 && copied != frames {
		return busy, fmt.Errorf("checkpoint busy=%d frames=%d copied=%d err=%v", busy, frames, copied, err)
	}
	return busy, nil
}

type openCodeLockCapture struct {
	ingest.DatabaseAdapter
	ready func()
}

func (a openCodeLockCapture) Capture(ctx context.Context, c ingest.Container, r ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	snap, cap, err := a.DatabaseAdapter.Capture(ctx, c, r)
	if err == nil {
		a.ready()
	}
	return snap, cap, err
}

// Require a live wait in the intended writer, not a delay somewhere else
// during the round. The scan connection and publication reservation wait
// in Go after SQLITE_BUSY, where the scan can respond to cancellation.
func openCodeLockWaiting(writer string, finished <-chan struct{}) error {
	waitFrame := ".beginSourcePublication("
	if writer == "AcceptInventoryWithContainers" {
		waitFrame = ".scanWait["
	}
	buf := make([]byte, 1<<20)
	until := time.Now().Add(3 * time.Second)
	var last string
	for time.Now().Before(until) {
		select {
		case <-finished:
			return fmt.Errorf("round ended before %s waited", writer)
		default:
		}
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if !strings.Contains(g, "."+writer+"(") {
				continue
			}
			last = g
			if strings.Contains(g, waitFrame) && strings.Contains(g, "[select]") {
				return nil
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	return fmt.Errorf("no wait in %s: %s", writer, last)
}

func TestOpenCodeScanLockBoundary(t *testing.T) {
	t.Run("held-reader", func(t *testing.T) {
		s := scheduledFixture(t)
		s.fixture.session(s.db, "s", 1)
		a, _, ok, err := ingest.DiscoverOpenCode(s.home, s.registry)
		if err != nil || !ok {
			t.Fatalf("discovery %v %v", ok, err)
		}
		v, _, err := a.Capture(t.Context(), s.databases[0].container, ingest.CommittedRegistration{})
		if err != nil {
			t.Fatal(err)
		}
		busy, probe := openCodeLockRestart(s.db)
		if err := v.Close(); err != nil {
			t.Fatal(err)
		}
		if probe != nil || busy != 1 {
			t.Fatalf("held source reader undetected: %d %v", busy, probe)
		}
		if b, e := openCodeLockRestart(s.db); e != nil || b != 0 {
			t.Fatalf("released reader: %d %v", b, e)
		}
		t.Log("same adapter VFS: held busy=1, closed busy=0")
	})
	for _, tc := range []struct {
		kind, writer string
		empty        bool
	}{
		{"list", "AcceptInventoryWithContainers", false},
		{"page", "CommitHistoryPage", false},
		{"current-head", "ConfirmCurrentMember", false},
		{"view", "StageCurrentRecords", false},
		{"view", "PublishCurrentProjection", true},
	} {
		for _, cancelWait := range []bool{false, true} {
			mode := "before-release"
			if cancelWait {
				mode = "during-cancel"
			}
			t.Run(tc.writer+"/"+mode, func(t *testing.T) {
				s := scheduledFixture(t)
				f := s.fixture
				f.session(s.db, "s", 1)
				if !tc.empty {
					f.message(s.db, "s", "a", 1, 2, 10)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				lock, err := s.core.DB.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
				reached := make(chan struct{}, 1)
				proceed := make(chan struct{})
				hit := false
				var probeErr error
				var observed openCodeUnit
				check := func() {
					if b, e := openCodeLockRestart(s.db); e != nil || b != 0 {
						probeErr = fmt.Errorf("source reader at %s: busy=%d err=%v", tc.writer, b, e)
					}
				}
				block := func() {
					if hit {
						return
					}
					hit = true
					reached <- struct{}{}
					<-proceed
				}
				s.adapter.observe = func(u openCodeUnit) {
					s.units = append(s.units, u)
					if u.Kind != tc.kind || observed.Kind != "" {
						return
					}
					observed = u
					// Probe before the scheduler can cancel its bounded read context.
					if !cancelWait {
						check()
					}
					if tc.kind != "list" {
						block()
					}
				}
				first := s.roundOnly(ctx)
				if !s.adapter.staged || !first.databaseOutcome.More || s.rows("list") != 1 {
					t.Fatalf("no staged list: %+v %v", first.databaseOutcome, s.units)
				}
				// List is staged in round one. Only its successful rebind in round
				// two feeds the inventory writer. Do not block unrelated setup writes.
				if tc.kind == "list" {
					d := s.databases[0]
					d.adapter = openCodeLockCapture{d.adapter, block}
				}
				done := make(chan *round, 1)
				finished := make(chan struct{})
				go func() { defer close(finished); done <- s.roundOnly(ctx) }()
				select {
				case <-reached:
				case r := <-done:
					t.Fatalf("missed %s: %+v %v", tc.writer, r.snapshot().Usage, s.units)
				case <-time.After(15 * time.Second):
					cancel()
					close(proceed)
					<-done
					t.Fatal("stage timeout")
				}
				_, err = lock.ExecContext(t.Context(), "BEGIN IMMEDIATE")
				close(proceed)
				if err != nil {
					cancel()
					<-done
					t.Fatal(err)
				}
				wait := openCodeLockWaiting(tc.writer, finished)
				if wait == nil && cancelWait {
					check()
					cancel()
				}
				_, unlock := lock.ExecContext(t.Context(), "ROLLBACK")
				if wait != nil {
					cancel()
					<-done
					t.Fatal(wait)
				}
				r := <-done
				if unlock != nil {
					t.Fatal(unlock)
				}
				if probeErr != nil {
					t.Fatal(probeErr)
				}
				if observed.Kind != tc.kind || tc.kind != "list" && observed.Key == "" || !tc.empty && observed.Rows != 1 || tc.empty && observed.Rows != 0 {
					t.Fatalf("wrong unit %+v", observed)
				}
				res := r.snapshot()
				if cancelWait {
					if res.Usage.ErrorCode != "cancelled" || res.Usage.State == "completed" {
						t.Fatalf("cancel: %+v", res.Usage)
					}
				} else if res.ErrorFor(ScopeBoth) != nil || res.Usage.State != "completed" || r.publication == nil {
					t.Fatalf("release: %+v %+v", res.Usage, r.databaseOutcome)
				}
				// RESTART can change the sampled WAL header. Permit a scheduled
				// successor, but require publication now and convergence afterward.
				if !cancelWait {
					published := 0
					for _, u := range s.units {
						if u.Kind == "publish" {
							published++
						}
					}
					if published != 1 {
						t.Fatalf("expected one publication: %v", s.units)
					}
					if r.databaseOutcome.More {
						s.done()
					} else if r.publication.Header.UsageCoverage.State != "complete" {
						t.Fatal("incomplete")
					}
				}
				t.Logf("%s rows=%d source RESTART busy=0, %s waited, usage=%s/%s", tc.kind, observed.Rows, tc.writer, res.Usage.State, res.Usage.ErrorCode)
			})
		}
	}
}
