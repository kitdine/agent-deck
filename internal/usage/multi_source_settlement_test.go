package usage

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"modernc.org/sqlite"
)

var registerNativeSettlementFixture sync.Once

func registerNativeSettlementFunctions() {
	registerNativeSettlementFixture.Do(func() {
		sqlite.MustRegisterScalarFunction("settlement_append", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			return nil, appendNativeSettlement(args[0].(string))
		})
		sqlite.MustRegisterScalarFunction("settlement_change_shared", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			f, err := os.OpenFile(args[0].(string), os.O_RDWR, 0)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			if offset := args[1].(int64); offset >= 0 {
				if _, err = f.WriteAt([]byte("s9"), offset); err != nil {
					return nil, err
				}
			}
			_, err = f.WriteAt([]byte("later\n"), args[2].(int64))
			return nil, err
		})
	})
}

func appendNativeSettlement(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(fixture.Planner(4, 14, ""))
	return err
}

func settlementInventory(t *testing.T, log usageProofLog, budget int64) (Inventory, []ingest.Source, *ingest.Coordinator) {
	t.Helper()
	sources, err := ingest.Discover(log.s.Home)
	if err != nil {
		t.Fatal(err)
	}
	c := ingest.NewCoordinator(sources, ingest.Options{Workers: 1, RequirePlans: true, Budget: budget})
	t.Cleanup(c.Close)
	for _, src := range sources {
		c.Skip(src.Path, ingest.ConsumerSession)
	}
	if err := c.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	log.s.Coordinator = c
	inv, err := log.s.PlanForCoordinator(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return inv, sources, c
}

func TestUsageMultiSourceSettlement(t *testing.T) {
	registerNativeSettlementFunctions()
	for _, tc := range []struct {
		name                string
		shared, secondFails bool
		hard, last          bool
	}{
		{name: "two_sources", secondFails: true},
		{name: "three_sources", shared: true, secondFails: true},
		{name: "only_first_changes"},
		{name: "last_source_changes", last: true},
		{name: "sqlite_error_wins", hard: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			first := fixture.Planner(1, 11, "")
			log := newUsageProofLog(t, first)
			fixture.Row(t, log.summary, "a", "", "")
			a := fixture.Log(t, log.root, "a", platform.AntigravityPrimaryLog, first)
			log.scan(t)
			checkpoint := func(path string) usageCheckpoint {
				t.Helper()
				got, err := loadUsageCheckpoint(ctx, log.s.Store.DB, path)
				if err != nil || !got.found || len(got.proofBytes) == 0 {
					t.Fatalf("checkpoint: %+v %v", got, err)
				}
				return got
			}
			b := log.path
			beforeA, beforeB := checkpoint(a), checkpoint(b)
			suffix := "torn\n" + fixture.Planner(3, 13, "")
			for _, path := range []string{a, b} {
				fixture.Append(t, path, suffix)
			}
			var healthy, cp, body string
			if !tc.last {
				fixture.Row(t, log.summary, "z", "", "")
				healthy = fixture.Log(t, log.root, "z", platform.AntigravityPrimaryLog, first)
			}
			if tc.shared {
				codex := churnSources[1]
				cp = codex.path(log.s.Home, 1)
				body = strings.Join(codex.lines(1, 1), "\n") + "\n"
				writeSource(t, cp, codex.lines(1, 1)...)
			}
			inv, sources, co := settlementInventory(t, log, 0)
			triggerSource := "a"
			if tc.last {
				triggerSource = "cursor"
			}
			trigger := fmt.Sprintf(`CREATE TRIGGER native_change AFTER UPDATE ON usage_source_files
				WHEN NEW.session_id='%s' BEGIN SELECT settlement_append(NEW.path); END`, triggerSource)
			if _, err := log.s.Store.DB.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			if tc.hard {
				if _, err := log.s.Store.DB.Exec(`CREATE TRIGGER native_hard BEFORE UPDATE ON usage_source_files
					WHEN NEW.session_id='cursor' BEGIN SELECT RAISE(ABORT, 'settlement sqlite failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			log.s.afterSourceReduced = func(path string) {
				switch {
				case tc.shared && path == cp:
					if err := os.Remove(path); err != nil {
						t.Error(err)
					}
				case tc.secondFails && path == b:
					fixture.Append(t, b, fixture.Planner(5, 15, ""))
				}
			}
			co.Start(ctx)
			changes, scanErr := log.s.ScanInventory(ctx, inv)
			if (checkpoint(a) == beforeA) != !tc.last || (checkpoint(b) == beforeB) != (tc.last || tc.secondFails || tc.hard) {
				t.Fatalf("wrong native checkpoint or proof after settlement: %v", scanErr)
			}
			if tc.hard {
				after, err := loadUsageCheckpoint(ctx, log.s.Store.DB, healthy)
				if scanErr == nil || ingest.IsSourceReadError(scanErr) || !strings.Contains(scanErr.Error(), "settlement sqlite failure") ||
					err != nil || after.found || changes["malformed"] != 0 || changes["imported"] != 0 {
					t.Fatalf("domain failure=%v changes=%v later checkpoint=%t (%v)", scanErr, changes, after.found, err)
				}
				return
			}
			want := map[string]string{a: "source_changed"}
			if tc.last {
				delete(want, a)
				want[b] = "source_changed"
			} else if tc.secondFails {
				want[b] = "source_changed"
			}
			wantIssues := 1
			if tc.shared {
				want[cp] = "source_unreadable"
				wantIssues++
			}
			cache, failures := log.s.Failures.Snapshot(sources), ingest.SourceFailures(scanErr)
			if len(cache) != len(want) || len(failures) != len(want) || len(ingest.SourceIssues(scanErr, log.s.Home)) != wantIssues {
				t.Fatalf("want %d unique paths and %d public issues: failures=%v cache=%v", len(want), wantIssues, failures, cache)
			}
			for _, fail := range failures {
				issue := fail.Issue(log.s.Home)
				if want[fail.Path] != issue.Reason || cache[fail.Path].Issue != issue || !cache[fail.Path].Retry {
					t.Fatalf("missing or duplicate attribution: %+v", issue)
				}
				delete(want, fail.Path)
			}
			wantImported, wantMalformed := 0, 0
			if healthy != "" {
				checkpoint(healthy)
				wantImported++
			}
			if !tc.secondFails {
				wantImported++
				wantMalformed++
			}
			if changes["malformed"] != wantMalformed || changes["imported"] != wantImported {
				t.Fatalf("committed counters = %v, want imported=%d malformed=%d", changes, wantImported, wantMalformed)
			}
			if _, err := log.s.Store.DB.Exec("DROP TRIGGER native_change"); err != nil {
				t.Fatal(err)
			}
			if tc.shared {
				if err := os.WriteFile(cp, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			co.Close()
			log.s.Coordinator, log.s.afterSourceReduced = nil, nil
			next, err := log.s.Scan(ctx)
			if err != nil || log.s.Failures.NeedsRetry() || log.s.Failures.NeedsReplay(a) || log.s.Failures.NeedsReplay(b) ||
				next["malformed"] != 2-wantMalformed || checkpoint(a) == beforeA || checkpoint(b) == beforeB {
				t.Fatalf("round did not converge: %v %v", next, err)
			}
		})
	}
}

func TestUsageNativeFailureKeepsSharedCapture(t *testing.T) {
	registerNativeSettlementFunctions()
	for _, rewrite := range []bool{false, true} {
		t.Run(fmt.Sprintf("rewrite=%t", rewrite), func(t *testing.T) {
			ctx := t.Context()
			// Antigravity discovery resolves HOME. Give Codex the same spelling
			// so path ordering still stages the ordinary source first.
			log := newUsageProofLogInHome(t, fixture.Planner(1, 11, ""), physicalTempDir(t))
			log.scan(t)
			before := log.checkpoint(t)
			fixture.Append(t, log.path, fixture.Planner(3, 13, ""))
			spec := churnSources[1]
			path := spec.path(log.s.Home, 1)
			lines := spec.lines(1, 1)
			// Valid low-fact input deliberately exceeds the original stream budget.
			for range 512 {
				lines = append(lines, strings.Repeat(" ", 4093)+"{}")
			}
			body := strings.Join(lines, "\n") + "\n"
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			const budget = 64 << 10
			inv, _, co := settlementInventory(t, log, budget)
			if len(inv.Entries) != 2 || inv.Entries[0].Path != path || inv.Entries[1].Path != log.path {
				t.Fatalf("unexpected publication order: %v", inv.Entries)
			}
			offset := -1
			if rewrite {
				offset = strings.Index(body, "s1")
				if offset < 0 {
					t.Fatal("missing synthetic session ID")
				}
			}
			quotedPath := "'" + strings.ReplaceAll(path, "'", "''") + "'"
			trigger := fmt.Sprintf(`CREATE TRIGGER mutate_sources AFTER UPDATE ON usage_source_files
				WHEN NEW.session_id='cursor' BEGIN
				SELECT settlement_append(NEW.path);
				SELECT settlement_change_shared(%s, %d, %d);
				END`, quotedPath, offset, len(body))
			if _, err := log.s.Store.DB.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			opens := 0
			log.s.Open = func(name string) (SourceFile, error) {
				if name == path {
					opens++
				}
				return os.Open(name)
			}
			co.Start(ctx)
			ordinary, err := log.s.prepareSource(ctx, inv.Entries[0], false, co)
			if err != nil {
				t.Fatal(err)
			}
			if ordinary.found || ordinary.cursor != int64(len(body)) {
				t.Fatalf("incomplete shared capture: cursor=%d", ordinary.cursor)
			}
			native, err := log.s.prepareSource(ctx, inv.Entries[1], false, co)
			if err != nil {
				t.Fatal(err)
			}
			defer native.close()
			applied := []string{}
			w := usageWriter{s: log.s, ctx: ctx, failures: log.s.Failures, applied: func(result usagePublication) {
				applied = append(applied, result.entry.Path)
			}}
			defer w.abort()
			if err := w.begin(); err != nil {
				t.Fatal(err)
			}
			// Model nextReady with an ordinary batch still inside the time window.
			w.started = w.started.Add(time.Hour)
			if done, err := w.writeReduced(0, ordinary, true); done || err != nil || len(applied) != 0 {
				t.Fatalf("ordinary source was not staged: %t %v", done, err)
			}
			originalOpens := opens
			done, err := w.writeReduced(1, native, true)
			problems := ingest.SourceFailures(err)
			state, readErr := loadUsageCheckpoint(ctx, log.s.Store.DB, path)
			if !done || len(problems) != 1 || problems[0].Path != log.path || !errors.Is(err, ingest.ErrSourceChanged) ||
				readErr != nil || state.session != "s1" || state.cursor != int64(len(body)) ||
				log.checkpoint(t) != before || opens != originalOpens || len(applied) != 1 || applied[0] != path {
				t.Fatalf("shared capture changed or was reread: done=%t err=%v state=%+v readErr=%v opens=%d/%d applied=%v", done, err, state, readErr, opens, originalOpens, applied)
			}
		})
	}
}

func TestUsageNativeCancellationWinsOverLateChange(t *testing.T) {
	log := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	log.scan(t)
	before := log.checkpoint(t)
	fixture.Append(t, log.path, fixture.Planner(3, 13, ""))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p, err := log.s.prepareSource(ctx, inventoryEntry(log.source(t)), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := usageWriter{s: log.s, ctx: ctx, failures: log.s.Failures}
	defer w.abort()
	validate := p.validateCaptured
	p.validateCaptured = func() error {
		if len(w.pending) == 1 {
			fixture.Append(t, log.path, fixture.Planner(4, 14, ""))
			observed := validate()
			if !errors.Is(observed, ingest.ErrSourceChanged) {
				t.Fatalf("fixture did not cause the source check to fail: %v", observed)
			}
			cancel()
			return observed
		}
		return validate()
	}
	_, err = w.writeReduced(0, p, false)
	if !errors.Is(err, context.Canceled) || ingest.IsSourceReadError(err) || w.tx != nil || log.checkpoint(t) != before ||
		!log.s.Failures.NeedsReplay(log.path) {
		t.Fatalf("cancellation lost or rollback incomplete: %v", err)
	}
}
