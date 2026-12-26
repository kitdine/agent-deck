package scanruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

var _ interface {
	PromoteReplayGroup(context.Context, ingest.UsageReplayGroup) error
} = (*usage.SourcePlan)(nil)

// 任务 5 的真实分派接任务 6 的真实写入方。
func TestChangeSetArchiveReplayRealWriter(t *testing.T) {
	core, home, rows := changeArchives(t, 1)
	ctx := t.Context()
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	s := usage.New(core, home)
	s.CoverageBatch, s.PreparedSources, s.Failures = true, src, ingest.NewFailureCache(nil)
	c, err := planChanges(ctx, changeRegistry(), src, home, s, index.DB, (*usage.SourcePlan).PromoteReplayGroup)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.dispatchReplay(ctx, core, index, changeRegistry(), rows, replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "archive"}); err != nil {
		t.Fatal(err)
	}
	batch, err := c.usage.Batch([]string{rows[0].Key.Stored}, true)
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := s.ScanInventory(ctx, batch); err != nil || stats["imported"]+stats["updated"] != 0 {
		t.Fatalf("%v %v", stats, err)
	}
	var open, total int
	if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_replay_pending)+(SELECT count(*) FROM settings WHERE key GLOB 'scan.replay-members.*'),(SELECT sum(input_tokens) FROM usage_events)`).Scan(&open, &total); err != nil || open != 0 || total != 30 {
		t.Fatalf("open %d total %d %v", open, total, err)
	}
}

func TestChangeSetUsageOnlyDispatchRealWriter(t *testing.T) {
	core, home, rows := changeArchives(t, 1)
	ctx := t.Context()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	s := usage.New(core, home)
	s.CoverageBatch, s.PreparedSources, s.Failures = true, src, ingest.NewFailureCache(nil)
	req := replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "archive"}
	c, err := planChanges(ctx, changeRegistry(), src, home, s, index.DB, (*usage.SourcePlan).PromoteReplayGroup)
	if err != nil {
		t.Fatal(err)
	}
	// 登记后本轮中断；下一轮重新计划并恢复会话组。
	if err := c.dispatchUsageReplay(ctx, core, changeRegistry(), rows, req); err != nil {
		t.Fatal(err)
	}
	if c, err = planChanges(ctx, changeRegistry(), src, home, s, index.DB, (*usage.SourcePlan).PromoteReplayGroup); err != nil {
		t.Fatal(err)
	}
	if err := c.resumeUsageGroups(ctx, core.DB); err != nil {
		t.Fatal(err)
	}
	batch, err := c.usage.Batch([]string{rows[0].Key.Stored}, true)
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := s.ScanInventory(ctx, batch); err != nil || stats["imported"]+stats["updated"] != 0 {
		t.Fatalf("%v %v", stats, err)
	}
	var open, total int
	if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_replay_pending)+(SELECT count(*) FROM settings WHERE key GLOB 'scan.replay-members.*'),(SELECT sum(input_tokens) FROM usage_events)`).Scan(&open, &total); err != nil || open != 0 || total != 30 {
		t.Fatalf("open %d total %d %v", open, total, err)
	}
}

// Only one session of an archive was requested, and another one is appended
// before the interrupted round is resumed. The stored members bind the request
// again, whichever session the checkpoint names by then.
func TestChangeSetSingleSessionResumesRealWriter(t *testing.T) {
	for _, unboundRead := range []bool{false, true} {
		t.Run(fmt.Sprintf("unbound read=%t", unboundRead), func(t *testing.T) {
			core, _ := changeStores(t, t.TempDir())
			ctx, home := t.Context(), t.TempDir()
			file := filepath.Join(home, ".claude", "projects", "fixture", "archive.jsonl")
			write := func(sessions ...string) {
				t.Helper()
				var lines strings.Builder
				for _, id := range sessions {
					fmt.Fprintf(&lines, `{"type":"assistant","timestamp":"2026-10-01T00:00:00Z","sessionId":%[1]q,"requestId":"r%[1]s","message":{"id":"m%[1]s","model":"claude-sonnet-4-5","usage":{"input_tokens":10,"output_tokens":1}}}`+"\n", id)
				}
				if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(lines.String()), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			write("first")
			changeScan(t, core, home, 1, 10)
			plan := func() (*changeSet, *usage.Service) {
				t.Helper()
				src, err := ingest.Discover(home)
				if err != nil {
					t.Fatal(err)
				}
				s := usage.New(core, home)
				s.CoverageBatch, s.Failures = true, ingest.NewFailureCache(nil)
				c, err := planChanges(ctx, changeRegistry(), src, home, s, nil, (*usage.SourcePlan).PromoteReplayGroup)
				if err != nil {
					t.Fatal(err)
				}
				return c, s
			}
			read := func(c *changeSet, s *usage.Service) error {
				t.Helper()
				batch, err := c.usage.Batch([]string{file}, true)
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.ScanInventory(ctx, batch)
				return err
			}
			check := func(stage string, wantOpen, wantTotal int) {
				t.Helper()
				var open, total int
				if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_replay_pending)+(SELECT count(*) FROM settings WHERE key GLOB 'scan.replay-members.*'),(SELECT sum(input_tokens) FROM usage_events)`).Scan(&open, &total); err != nil || open != wantOpen || total != wantTotal {
					t.Fatalf("%s: %d open rows, total %d, %v; want %d and %d", stage, open, total, err, wantOpen, wantTotal)
				}
			}
			key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, file)
			rows := []ingest.SourceRow{{Key: key, Session: "first"}}
			dispatch := func(c *changeSet, digest string) {
				t.Helper()
				if err := c.dispatchUsageReplay(ctx, core, changeRegistry(), rows, replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, digest}); err != nil {
					t.Fatal(err)
				}
			}
			c, s := plan()
			if unboundRead {
				// The checkpoint already names the appended session.
				write("first", "second")
				if err := read(plan()); err != nil {
					t.Fatal(err)
				}
				c, s = plan()
				dispatch(c, "one")
				check("dispatched", 3, 20)
			} else {
				dispatch(c, "one")
				check("dispatched", 3, 10)
				write("first", "second")
			}
			c, s = plan()
			if !c.usage.NeedsBody(file) {
				t.Fatal("the requested archive is not due")
			}
			if err := read(c, s); err != nil {
				t.Fatal(err)
			}
			check("resumed", 0, 20)
			if c, s = plan(); c.usage.NeedsBody(file) {
				t.Fatal("the archive is read again")
			}
			if err := read(c, s); err != nil {
				t.Fatal(err)
			}
			check("next round", 0, 20)

			// A request without stored members cannot be bound here. The plan
			// still works and the read reports it instead of repeating in
			// silence. The stored request stays for the next dispatch.
			dispatch(c, "two")
			tx, err := core.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, "second", ingest.DomainUsage, ingest.ReasonEvidence), tx.Commit()); err != nil {
				t.Fatal(err)
			}
			if err := read(plan()); !errors.Is(err, usage.ErrReplayUnbound) || !ingest.NeedsRetry(err) {
				t.Fatalf("an unbound request reported %v", err)
			}
			check("unbound", 4, 20)
			// A dispatch that leaves the other request out reports it as well.
			c, _ = plan()
			if err := c.dispatchUsageReplay(ctx, core, changeRegistry(), rows, replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "two-b"}); !errors.Is(err, usage.ErrReplayUnbound) {
				t.Fatalf("a dispatch beside an unbound request reported %v", err)
			}
			rows = append(rows, ingest.SourceRow{Key: key, Session: "second"})
			c, _ = plan()
			dispatch(c, "three")
			if err := read(plan()); err != nil {
				t.Fatal(err)
			}
			check("dispatched again", 0, 20)
		})
	}
}

// A pending archive receives a record of another session while its replay is
// still open: once after the dispatch and once after the round planned the
// read. The persistent state alone does not end the request; the group writer
// does, without counting a record twice, and the following round no longer
// reads the archive.
func TestChangeSetPendingArchiveAppendedConverges(t *testing.T) {
	for _, midRound := range []bool{false, true} {
		t.Run(fmt.Sprintf("after plan=%t", midRound), func(t *testing.T) {
			core, home, rows := changeArchives(t, 1)
			ctx := t.Context()
			file := rows[0].Key.Stored
			plan := func() (*changeSet, *usage.Service) {
				t.Helper()
				src, err := ingest.Discover(home)
				if err != nil {
					t.Fatal(err)
				}
				s := usage.New(core, home)
				s.CoverageBatch, s.PreparedSources, s.Failures = true, src, ingest.NewFailureCache(nil)
				c, err := planChanges(ctx, changeRegistry(), src, home, s, nil, (*usage.SourcePlan).PromoteReplayGroup)
				if err != nil {
					t.Fatal(err)
				}
				return c, s
			}
			read := func(c *changeSet, s *usage.Service) {
				t.Helper()
				batch, err := c.usage.Batch([]string{file}, true)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.ScanInventory(ctx, batch); err != nil {
					t.Fatal(err)
				}
			}
			check := func(stage string, wantOpen, wantTotal int) {
				t.Helper()
				var open, total int
				if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_replay_pending)+(SELECT count(*) FROM settings WHERE key GLOB 'scan.replay-members.*'),(SELECT sum(input_tokens) FROM usage_events)`).Scan(&open, &total); err != nil || open != wantOpen || total != wantTotal {
					t.Fatalf("%s: %d open rows, total %d, %v; want %d and %d", stage, open, total, err, wantOpen, wantTotal)
				}
			}
			appendThird := func() {
				t.Helper()
				f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.WriteString(`{"type":"assistant","timestamp":"2026-10-01T00:00:00Z","sessionId":"third","requestId":"r9","message":{"id":"m9","model":"claude-sonnet-4-5","usage":{"input_tokens":30,"output_tokens":1}}}` + "\n")
				if err := errors.Join(err, f.Close()); err != nil {
					t.Fatal(err)
				}
			}
			c, _ := plan()
			if err := c.dispatchUsageReplay(ctx, core, changeRegistry(), rows, replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "archive"}); err != nil {
				t.Fatal(err)
			}
			if !midRound {
				appendThird()
			}
			c, s := plan()
			if !c.usage.NeedsBody(file) {
				t.Fatal("the pending archive is not due")
			}
			if midRound {
				appendThird()
			}
			read(c, s)
			// The replay ends in this round. A record appended after the plan
			// waits for the next one.
			want := 60
			if midRound {
				want = 30
			}
			check("first round", 0, want)
			c, s = plan()
			read(c, s)
			check("second round", 0, 60)
			if c, s = plan(); c.usage.NeedsBody(file) {
				t.Fatal("the archive is read again")
			}
			read(c, s)
			check("idle round", 0, 60)
		})
	}
}
