package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"golang.org/x/sys/unix"
)

func (f *openCodeWorkerFixture) receipt(id string) scanReceipt {
	f.t.Helper()
	r, err := readOpenCodeWorkerReceipt(f.root, id)
	if err != nil || r.ID != id {
		f.t.Fatalf("receipt %q: %+v, %v", id, r, err)
	}
	return r
}

func (f *openCodeWorkerFixture) crash(p *recoveryProcess) {
	f.t.Helper()
	if err := p.Process.Kill(); err != nil {
		f.t.Fatal(err)
	}
	select {
	case <-p.done:
		if p.err == nil {
			f.t.Fatal("expected an interrupted worker")
		}
	case <-time.After(openCodeWorkerWait):
		f.t.Fatal("killed worker did not exit")
	}
}

func (f *openCodeWorkerFixture) coldHistory() store.OpenCodeHistory {
	f.t.Helper()
	slot := ingest.Container{Client: sourceid.OpenCode, Slot: ingest.OpenCodeDatabaseSlot}
	history, err := budgeted(func() (store.OpenCodeHistory, error) {
		return store.ReadOpenCodeHistory(f.t.Context(), f.root, slot)
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return history
}

func (f *openCodeWorkerFixture) cold() store.OpenCodeHistory {
	f.t.Helper()
	history := f.coldHistory()
	coverage, err := budgeted(func() (store.RegisteredCoverage, error) {
		return store.ReadRegisteredCoverage(f.t.Context(), f.root)
	})
	if err != nil || len(coverage.Slots) != 1 || coverage.Slots[0] != history {
		f.t.Fatalf("coverage %+v, history %+v, error %v", coverage, history, err)
	}
	return history
}

func (f *openCodeWorkerFixture) scalar(query string) string {
	f.t.Helper()
	core, err := store.OpenReadOnly(f.t.Context(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	defer core.Close()
	var got string
	if err := core.DB.QueryRowContext(f.t.Context(), query).Scan(&got); err != nil {
		f.t.Fatal(err)
	}
	return got
}

func TestOpenCodeScanWorkerCrashRecovery(t *testing.T) {
	for _, mode := range []string{"before-freeze", "before-page", "after-page", "after-handover", "after-history"} {
		t.Run(mode, func(t *testing.T) {
			f := newOpenCodeWorkerFixture(t)
			worker := f.start(mode)
			first := f.request(openCodeWorkerCLI, ScopeUsage)
			f.wait(worker, mode)
			accepted := f.receipt(openCodeWorkerCLI)
			unfrozen := mode == "before-freeze"
			committed := mode == "after-page" || mode == "after-handover"
			finished := mode == "after-history"
			if accepted.State != receiptAccepted || (accepted.Sweep == "") != unfrozen {
				t.Fatalf("unexpected binding at crash: %+v", accepted)
			}
			if mode == "after-handover" {
				round, err := os.ReadFile(filepath.Join(f.base, "first-page-round"))
				if err != nil || string(round) == accepted.RoundID {
					t.Fatalf("crash did not follow durable handover, first round %q current %q: %v", round, accepted.RoundID, err)
				}
			}
			if finished {
				f.checkLedger(openCodeWorkerRows, true)
				if h := f.cold(); h.History != store.OpenCodeHistoryComplete {
					t.Fatalf("history was not durable before terminal receipt: %+v", h)
				}
			} else if committed {
				f.checkLedger(3, false)
				if got := f.scalar("SELECT history_after FROM opencode_session_state"); got != "3" {
					t.Fatalf("position before crash: %q", got)
				}
			} else if got := f.scalar("SELECT count(*) FROM usage_events"); got != "0" {
				t.Fatalf("first page committed before the crash: %s", got)
			}
			f.crash(worker)
			first.cancel()
			if committed {
				history := f.cold()
				if history.State != store.ContainerUnconfirmed || history.History != store.OpenCodeHistoryPartial || history.HistoryObservedAt != "" {
					t.Fatalf("independent cold read after prefix: %+v", history)
				}
			}
			restarted := f.start("recover-pages")
			reply := f.request(openCodeWorkerCLI, ScopeUsage).await(t)
			if mode == "before-page" {
				got := f.receipt(openCodeWorkerCLI)
				if reply.err != nil || len(reply.result.Usage.Issues) == 0 ||
					got.State != receiptTerminal || got.RoundID != accepted.RoundID || !got.AcceptedAt.Equal(accepted.AcceptedAt) {
					t.Fatalf("lost sweep was not reported for the original request: %+v, %+v", got, reply)
				}
				fresh := f.request("s4-fresh", ScopeBoth).await(t)
				if fresh.err != nil || fresh.result.ErrorFor(ScopeBoth) != nil || fresh.result.Usage.State != "completed" || len(fresh.result.Usage.Issues) != 0 {
					t.Fatalf("fresh request after the lost sweep: %+v", fresh)
				}
			} else {
				f.terminal(accepted, reply)
				if reply.result.Usage.State != "completed" || len(reply.result.Usage.Issues) != 0 {
					t.Fatalf("original request did not receive complete coverage: %+v", reply.result.Usage)
				}
			}
			restarted.finish(t)
			f.checkLedger(openCodeWorkerRows, true)
			if committed {
				data, err := os.ReadFile(filepath.Join(f.base, "recovered-page-1"))
				lines := strings.Fields(string(data))
				if err != nil || len(lines) != 3 || lines[0] != accepted.Sweep || lines[2] != "2" {
					t.Fatalf("recovery did not read only the tail of the frozen generation: %q, %v", data, err)
				}
				if err := openCodeWorkerMarker(f.base, "recovered-page-2"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected extra history body after recovery: %v", err)
				}
			}
			if finished {
				if err := openCodeWorkerMarker(f.base, "recovered-page-1"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("finished generation decoded its history again: %v", err)
				}
			}
		})
	}

	t.Run("app-only", func(t *testing.T) {
		f := newOpenCodeWorkerFixture(t)
		worker := f.start("before-page")
		first := f.appRequest("s4-app", ScopeBoth)
		f.wait(worker, "before-page")
		accepted := f.receipt("s4-app")
		if !accepted.AppOwned || accepted.State != receiptAccepted || accepted.Sweep == "" {
			t.Fatalf("App receipt before crash: %+v", accepted)
		}
		f.crash(worker)
		first.cancel()
		restarted := f.start("recover-app")
		reply := f.appRequest("s4-app", ScopeBoth).await(t)
		done := f.receipt("s4-app")
		if reply.err != nil || reply.result.Usage.ErrorCode != "cancelled" ||
			done.State != receiptTerminal || done.RoundID != accepted.RoundID || !done.AcceptedAt.Equal(accepted.AcceptedAt) {
			t.Fatalf("crashed App request was not cancelled: %+v, %+v", done, reply)
		}
		restarted.finish(t)
		if got := f.scalar("SELECT count(*) FROM usage_events"); got != "0" {
			t.Fatalf("quiet restart counted %s keys for the crashed App", got)
		}
	})
}

func TestOpenCodeScanWorkerCancelWithTwoWriters(t *testing.T) {
	for _, mode := range []string{"cancel-page", "cancel-view"} {
		t.Run(mode, func(t *testing.T) { cancelOpenCodeWorkerWithTwoWriters(t, mode) })
	}
}

func cancelOpenCodeWorkerWithTwoWriters(t *testing.T, mode string) {
	t.Helper()
	f := newOpenCodeWorkerFixture(t)
	worker := f.start("resume")
	initial := f.request("s4-initial", ScopeBoth).await(t)
	if initial.err != nil || initial.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("initial scan: %+v", initial)
	}
	worker.finish(t)
	f.checkLedger(openCodeWorkerRows, true)
	const generation = "SELECT current_generation FROM opencode_session_state"
	f.appendMessage(openCodeWorkerRows + 1)
	worker = f.start(mode)
	app := f.appRequest("s4-cancel", ScopeBoth)
	f.wait(worker, mode)
	before := f.scalar(generation)
	counted := f.scalar("SELECT count(*) FROM usage_events")

	var locks []*sql.Conn
	for _, open := range []func(context.Context, string) (*store.Store, error){store.Open, store.OpenSessions} {
		db, err := open(t.Context(), f.root)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		conn, err := db.DB.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
			t.Fatal(err)
		}
		locks = append(locks, conn)
	}
	start := time.Now()
	app.cancel()
	f.release(mode)
	lock, err := store.AcquireScanLock(t.Context(), f.root, 2*time.Second)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("scan lock after cancellation with both SQLite writers held (%s): %v", elapsed, err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	t.Logf("cancel to cross-process scan lock: %s", elapsed)
	if elapsed > 2*time.Second {
		t.Fatal("scan worker exceeded cancellation budget")
	}
	worker.finish(t)
	cancelled := f.receipt("s4-cancel")
	if cancelled.State != receiptTerminal || cancelled.Result == nil || cancelled.Result.Usage.ErrorCode != "cancelled" {
		t.Fatalf("cancelled App was not recorded: %+v", cancelled)
	}
	for _, conn := range locks {
		if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.scalar(generation); got != before {
		t.Fatalf("cancelled projection replaced generation %s with %s", before, got)
	}
	if got := f.scalar("SELECT count(*) FROM usage_events"); got != counted {
		t.Fatalf("interrupted history changed from %s to %s", counted, got)
	}
	worker = f.start("resume")
	resumed := f.request("s4-after-cancel", ScopeBoth).await(t)
	if resumed.err != nil || resumed.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("retry after cancellation: %+v", resumed)
	}
	worker.finish(t)
	f.checkLedger(openCodeWorkerRows+1, true)
}

func TestOpenCodeScanWorkerPortableRestore(t *testing.T) {
	f := newOpenCodeWorkerFixture(t)
	first := f.start("resume")
	initial := f.request("s4-initial", ScopeBoth).await(t)
	if initial.err != nil || initial.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("initial scan: %+v", initial)
	}
	first.finish(t)
	f.checkLedger(openCodeWorkerRows, true)
	f.appendMessage(openCodeWorkerRows + 1)
	next := f.start("after-page")
	request := f.request("s4-archive", ScopeBoth)
	f.wait(next, "after-page")
	f.crash(next)
	request.cancel()
	const current = "SELECT json_array(current_generation,current_observed_at,current_verified_at) FROM opencode_session_state"
	cached := f.scalar(current)
	keyCount := f.scalar("SELECT count(*) FROM usage_events")
	old := f.cold()
	if old.HistoryObservedAt == "" || f.scalar("SELECT count(*) FROM opencode_session_state WHERE history_sweep_id<>'' AND history_after<>'' AND history_done=0") != "1" {
		t.Fatalf("backup source has no interrupted history and previous observation: %+v", old)
	}
	ctx := t.Context()
	core, err := store.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(f.base, "portable")
	svc := backup.Service{Core: core, StateRoot: f.root, Version: "test", Vault: credentialvault.New(f.root, func(context.Context) (string, error) { return "source-machine", nil })}
	_, err = svc.Create(ctx, archive, "test-only", false)
	if err := errors.Join(err, core.Close()); err != nil {
		t.Fatal(err)
	}
	f.root = filepath.Join(f.base, "restored")
	if _, err := backup.Restore(ctx, archive, f.root, "test-only", func(context.Context) (string, error) { return "target-machine", nil }); err != nil {
		t.Fatal(err)
	}
	f.root, f.state, err = prepareStateRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.endpoint = openCodeFixtureSocket(t, f.root, f.state)
	history := f.coldHistory()
	if history.State != store.ContainerUnconfirmed || history.History != store.OpenCodeHistoryUnproven || history.HistoryObservedAt != old.HistoryObservedAt ||
		f.scalar(current) != cached || f.scalar("SELECT count(*) FROM usage_events") != keyCount ||
		f.scalar("SELECT count(*) FROM logical_container_registrations WHERE history_sweep_id IS NULL AND history_source_object IS NULL AND length(object_proof)=0") != "1" ||
		f.scalar("SELECT count(*) FROM opencode_session_state WHERE history_after='' AND history_upper='' AND history_sweep_id='' AND history_done=0") != "1" {
		t.Fatalf("portable restore lost history or attributed old coverage: %+v", history)
	}
	f.checkLedger(openCodeWorkerRows, false)
	f.native.setAside(f.wal, "old-opencode.db")
	f.wal = f.native.create(true)
	f.native.session(f.wal, "worker-session", 1)
	for i := 1; i <= openCodeWorkerRows+1; i++ {
		f.appendMessage(i)
	}
	target := f.start("restored")
	reply := f.request("s4-restored", ScopeBoth).await(t)
	if reply.err != nil || reply.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("restored worker: %+v", reply)
	}
	target.finish(t)
	f.checkLedger(openCodeWorkerRows+1, true)
	if got := f.cold(); got.History != store.OpenCodeHistoryComplete || got.HistoryObservedAt == old.HistoryObservedAt {
		t.Fatalf("new object did not establish coverage: %+v", got)
	}
}

func TestOpenCodeScanWorkerMigratesBeforeCapturing(t *testing.T) {
	f := newOpenCodeWorkerFixture(t)
	ctx := t.Context()
	core, err := store.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = core.DB.ExecContext(ctx, storetest.CoreSchema42); err != nil {
		core.Close()
		t.Fatal(err)
	}
	for i, client := range []string{"codex", "claude", "antigravity"} {
		if _, err = core.DB.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
			VALUES(?,?,'old','e','2026-12-01T12:00:00Z','model',?,'otel:legacy',2)`, "old:"+client, client, i+37); err != nil {
			core.Close()
			t.Fatal(err)
		}
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	intent, err := tryIntent(f.root, unix.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	client := f.client("s4-migration")
	_, blocked := client.Request(ctx, ScopeBoth)
	const schema = "SELECT version FROM schema_metadata"
	version := f.scalar(schema)
	if err := intent.Close(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(blocked, errMaintenance) || version != "42" {
		t.Fatalf("maintenance allowed migration: schema=%s, error=%v", version, blocked)
	}
	worker := f.start("resume")
	reply := f.request("s4-migration", ScopeBoth).await(t)
	if reply.err != nil || reply.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("scan after migration: %+v", reply)
	}
	worker.finish(t)
	if got := f.scalar(schema); got != fmt.Sprint(store.CurrentSchemaVersion) {
		t.Fatalf("schema after migration: %s", got)
	}
	if got := f.scalar("SELECT group_concat(input_tokens,',') FROM (SELECT input_tokens FROM usage_events WHERE event_key LIKE 'old:%' ORDER BY input_tokens)"); got != "37,38,39" {
		t.Fatalf("legacy tokens after migration: %s", got)
	}
	f.checkLedger(openCodeWorkerRows, true)
}
