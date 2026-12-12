package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Observe the real SQLite statements on a single read-only connection.
// The second connection publishes through the normal scanner and inventory
// APIs. No production reader hook or manually seeded fact row is needed.
type guardianReadConnector struct {
	inner  driver.Driver
	uri    string
	before func(string)
}

func (c guardianReadConnector) Driver() driver.Driver { return c.inner }
func (c guardianReadConnector) Connect(context.Context) (driver.Conn, error) {
	db, err := c.inner.Open(c.uri)
	if err != nil {
		return nil, err
	}
	return guardianReadConn{Conn: db, before: c.before}, nil
}

type guardianReadConn struct {
	driver.Conn
	before func(string)
}

func (c guardianReadConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
}
func (c guardianReadConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.before != nil {
		c.before(q)
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

type guardianCommandFixture struct {
	home, root  string
	core, index *store.Store
	writer      *usage.Service
}

func newGuardianCommandFixture(t *testing.T, indexed bool) guardianCommandFixture {
	t.Helper()
	home := withUsageSignalsHome(t)
	useUTCDisplayClock(t)
	root := filepath.Join(t.TempDir(), "state")
	core, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	f := guardianCommandFixture{home: home, root: root, core: core, writer: usage.New(core, home)}
	f.writer.MachineIdentity = func(context.Context) (string, error) { return "fixture", nil }
	if indexed {
		f.index, err = store.OpenSessions(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.index.Close() })
	}
	old := commandNow
	commandNow = func() time.Time { return time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { commandNow = old })
	return f
}

func (f guardianCommandFixture) publish(t *testing.T, id string, finish bool) {
	t.Helper()
	ctx := context.Background()
	if f.index != nil {
		if _, err := session.Scan(ctx, f.index.DB, f.home); err != nil {
			t.Fatal(err)
		}
	}
	inventory, err := f.writer.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := f.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sources []store.InventorySource
	for _, e := range inventory.Entries {
		sources = append(sources, store.InventorySource{Path: e.Path, Identity: e.Identity, End: e.Size})
	}
	if err := f.core.AcceptInventory(ctx, id, generation.Epoch, sources, commandNow()); err != nil {
		t.Fatal(err)
	}
	f.writer.CoverageInventoryID = id
	if _, err := f.writer.ScanInventory(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	if finish {
		if err := f.core.FinishInventory(ctx, id, "complete"); err != nil {
			t.Fatal(err)
		}
	}
}

func (f guardianCommandFixture) command(t *testing.T, format string, before func(string), args ...string) (string, string, usageCommandReport, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var report usageCommandReport
	opts := &commandOptions{stateDir: f.root, format: format, stdin: bytes.NewReader(nil), stdout: &stdout, stderr: &stderr, noColor: true}
	cmd := newUsageCommandWithReports(opts, func(ctx context.Context, q usageReportQuery) (usageCommandReport, error) {
		if !q.storedOnly || !q.service.Store.ReadOnly() {
			t.Fatal("command left stored-only mode")
		}
		q.service.Open = func(string) (usage.SourceFile, error) {
			t.Error("opened source")
			return nil, errors.New("unexpected source")
		}
		original := q.service.Store.DB
		uri := url.URL{Scheme: "file", Path: filepath.Join(f.root, "agentdeck.sqlite3"), RawQuery: "mode=ro"}
		observed := sql.OpenDB(guardianReadConnector{inner: original.Driver(), uri: uri.String(), before: before})
		observed.SetMaxOpenConns(1)
		defer observed.Close()
		q.service.Store.DB = observed
		defer func() { q.service.Store.DB = original }()
		var err error
		report, err = readProjectedUsageReport(ctx, q)
		return report, err
	})
	cmd.SetArgs(append(args, "--no-scan"))
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := cmd.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), report, err
}

type guardianStatsOutput struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Signals are text-only. Inspect the command's actual pre-render
	// result and leave the public JSON envelope unchanged.
	signals   *usage.SignalReport
	coverage  store.SourceCoverage
	Data      usage.StatsReport
	Warnings  []string
	Partial   bool
	Selection sessionSelectionMeta `json:"session_selection"`
}

func (f guardianCommandFixture) stats(t *testing.T, scope string, before func(string)) guardianStatsOutput {
	t.Helper()
	text, stderr, report, err := f.command(t, "json", before, "stats", "--period", "all", "--session-scope", scope)
	if err != nil || stderr != "" {
		t.Fatalf("stats: %s %v", stderr, err)
	}
	var out guardianStatsOutput
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	out.signals = report.data.(usage.StatsReport).Signals
	out.coverage = report.coverage
	return out
}

func checkGuardianStats(t *testing.T, out guardianStatsOutput, n int, partial bool) {
	t.Helper()
	s := out.signals
	if !out.GeneratedAt.Equal(commandNow()) || out.Data.Totals.Events != int64(n) || out.Data.Totals.InputTokens != int64(100*n) || out.Partial != partial ||
		slices.Contains(out.Warnings, "source_coverage_partial") != partial || s == nil || s.Activity == nil || s.Workflow == nil || s.Tooling == nil ||
		s.Tooling.Calls != int64(n) || s.Workflow.TopFileEdits == nil || *s.Workflow.TopFileEdits != n ||
		s.Workflow.EditsPerSession == nil || *s.Workflow.EditsPerSession != 1 || s.Workflow.FirstEditSeconds == nil || *s.Workflow.FirstEditSeconds != 4 {
		t.Fatalf("stats mismatch: totals=%+v partial=%t warnings=%v signals=%+v", out.Data.Totals, out.Partial, out.Warnings, s)
	}
}

func TestGuardianNoScanSnapshot(t *testing.T) {
	t.Run("native activity window", testGuardianNativeActivityWindow)
	t.Run("conflict and coverage", testGuardianCommandCoverage)
	// A controlled commit at each documented cut. An index verifies the
	// generation after the report and therefore requires a full retry.
	for _, indexed := range []bool{false, true} {
		for _, cut := range []string{"after usage", "between workflow queries"} {
			t.Run(fmt.Sprintf("%s/index=%t", cut, indexed), func(t *testing.T) {
				f := newGuardianCommandFixture(t, indexed)
				writeScopedSignalSession(t, f.home, "initial")
				f.publish(t, "first", true)
				before := f.stats(t, "work", nil)
				checkGuardianStats(t, before, 1, false)
				reads, commits := 0, 0
				started := false
				during := f.stats(t, "work", func(q string) {
					if strings.Contains(q, "FROM usage_tool_calls t LEFT JOIN usage_sessions") {
						reads++
					}
					if strings.Contains(q, "FROM usage_work_signals WHERE state=") && strings.Contains(q, "GROUP BY client,session_id") {
						started = true
					}
					hit := cut == "after usage" && reads > 0 && strings.Contains(q, "FROM usage_events e") ||
						cut == "between workflow queries" && started && strings.Contains(q, "FROM usage_tool_calls c") && strings.Contains(q, "usage_tool_files")
					if commits == 0 && hit {
						commits++
						writeScopedSignalSession(t, f.home, "second")
						f.publish(t, "second", false)
					}
				})
				if commits != 1 {
					t.Fatal("did not reach the selected query boundary")
				}
				after := f.stats(t, "work", nil)
				checkGuardianStats(t, after, 2, true)
				text, stderr, _, err := f.command(t, "text", nil, "stats", "--period", "all", "--session-scope", "work")
				if err != nil || !strings.Contains(text, "a.go ×2") || !strings.Contains(text, "2 calls") || !strings.Contains(stderr, "source_coverage_partial") {
					t.Fatalf("rendered workflow or coverage missing: %v stderr=%q output=%s", err, stderr, text)
				}
				want, wantReads := before, 1
				if indexed {
					want, wantReads = after, 2
				}
				if reads != wantReads || !reflect.DeepEqual(during, want) {
					t.Fatalf("mixed generations: reads=%d want=%d totals=%+v workflow=%+v warnings=%v selection=%+v", reads, wantReads, during.Data.Totals, during.signals.Workflow, during.Warnings, during.Selection)
				}
				auxiliary := f.stats(t, "auxiliary", nil)
				if auxiliary.signals.Tooling.Calls != 0 || !reflect.DeepEqual(auxiliary.Data.Totals, after.Data.Totals) {
					t.Fatal("session scope changed totals or included unrelated tools")
				}
				if !indexed {
					if _, err := os.Stat(filepath.Join(f.root, "sessions.sqlite3")); !os.IsNotExist(err) {
						t.Fatal("stored-only command created an index")
					}
				}
			})
		}
	}
	t.Run("data dependent window", func(t *testing.T) {
		f := newGuardianCommandFixture(t, true)
		writeScopedSignalSession(t, f.home, "first")
		f.publish(t, "first", true)
		reads := 0
		got := f.stats(t, "work", func(q string) {
			if !strings.Contains(q, "FROM usage_tool_calls t LEFT JOIN usage_sessions") {
				return
			}
			reads++
			if reads == 1 {
				writeScopedSignalSession(t, f.home, "history")
				path := filepath.Join(f.home, ".claude", "projects", "history.jsonl")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte("2026-08-29"), []byte("2025-08-29")), 0600); err != nil {
					t.Fatal(err)
				}
				f.publish(t, "history", false)
			}
		})
		want := f.stats(t, "work", nil)
		checkGuardianStats(t, got, 2, true)
		if reads != 3 || got.Data.GroupBy != "month" || !strings.HasPrefix(got.Data.Range.From, "2025-08-29T08:00:00") || !reflect.DeepEqual(got, want) {
			t.Fatalf("stale report window: reads=%d range=%+v group=%s selection=%+v", reads, got.Data.Range, got.Data.GroupBy, got.Selection)
		}
	})
	for _, scope := range []string{"all", "work"} {
		t.Run("retry exhaustion/"+scope, func(t *testing.T) {
			f := newGuardianCommandFixture(t, true)
			writeScopedSignalSession(t, f.home, "initial")
			f.publish(t, "first", true)
			commits := 0
			stdout, _, report, err := f.command(t, "json", func(q string) {
				if strings.Contains(q, "FROM usage_tool_calls t LEFT JOIN usage_sessions") && commits <= sessionorigin.MaxSelectionRetries {
					commits++
					id := fmt.Sprintf("turn-%d", commits)
					writeScopedSignalSession(t, f.home, id)
					f.publish(t, id, false)
				}
			}, "stats", "--period", "all", "--session-scope", scope)
			if commits != sessionorigin.MaxSelectionRetries+1 {
				t.Fatalf("commits=%d", commits)
			}
			if scope == "work" {
				var unavailable *errSessionSelectionUnavailable
				if !errors.As(err, &unavailable) || !errors.Is(err, sessionorigin.ErrSelectionStale) || stdout != "" {
					t.Fatalf("unexpected fallback: %v %s", err, stdout)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got guardianStatsOutput
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatal(err)
			}
			if got.Selection.Availability != selectionUnavailable || got.Selection.ReadVector != nil {
				t.Fatalf("stale selection advertised: %+v", got.Selection)
			}
			got.signals = report.data.(usage.StatsReport).Signals
			got.coverage = report.coverage
			checkGuardianStats(t, got, commits+1, true)
		})
	}
}

// The same whole-second and fractional instants as
// TestAntigravityUsageSessionBoundsWithinASecond, with the read_file from
// the native observation fixture attached to either response.
func testGuardianNativeActivityWindow(t *testing.T) {
	const tool = `,"tool_calls":[{"id":"read","name":"read_file","status":"completed"}]`
	t.Run("whole", func(t *testing.T) { checkGuardianNativeActivityWindow(t, "", tool) })
	t.Run("fraction", func(t *testing.T) { checkGuardianNativeActivityWindow(t, tool, "") })
}

func checkGuardianNativeActivityWindow(t *testing.T, fractionTool, wholeTool string) {
	f := newGuardianCommandFixture(t, false)
	root := fixture.Roots(t, f.home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "times", "", "")
	const whole = "2026-11-20T12:00:00Z"
	const fraction = "2026-11-20T12:00:00.000000001Z"
	fixture.Log(t, root, "times", platform.AntigravityPrimaryLog,
		strings.Replace(fixture.Planner(1, 10, fractionTool), fixture.At, fraction, 1)+
			strings.Replace(fixture.Planner(2, 20, wholeTool), fixture.At, whole, 1))
	if _, err := f.writer.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	var classified int
	if err := f.core.DB.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM usage_work_signals WHERE client='antigravity' AND session_id='times' AND state='classified'`).Scan(&classified); err != nil || classified != 2 {
		t.Fatalf("classified turns=%d: %v", classified, err)
	}
	check := func(t *testing.T, command func(string, ...string) string) {
		var summary struct{ Data usage.Summary }
		if err := json.Unmarshal([]byte(command("json", "summary")), &summary); err != nil {
			t.Fatal(err)
		}
		if summary.Data.Counts["events"] != 2 || summary.Data.Tokens["input_tokens"] != 30 {
			t.Fatalf("summary counts=%v tokens=%v", summary.Data.Counts, summary.Data.Tokens)
		}
		for _, period := range [][]string{{"--from", "2026-11-20", "--to", "2026-11-20"}, {"--period", "all"}} {
			args := append([]string{"stats", "--client", "antigravity", "--model", "gemini-4-carbon-high", "--activity"}, period...)
			var result guardianStatsOutput
			if err := json.Unmarshal([]byte(command("json", args...)), &result); err != nil {
				t.Fatal(err)
			}
			stats := result.Data
			if period[0] == "--period" && stats.Range.From != whole {
				t.Errorf("all starts at %s, want %s", stats.Range.From, whole)
			}
			if stats.Totals.Events != 2 || stats.Totals.InputTokens != 30 || len(stats.Models) != 1 || stats.Models[0].Activity == nil {
				t.Errorf("%v: totals=%+v models=%+v", period, stats.Totals, stats.Models)
			} else if a := stats.Models[0].Activity; a.ToolCalls != 1 || a.FirstAt != whole || a.LastAt != fraction {
				t.Errorf("%v: activity=%+v", period, a)
			}
			if len(stats.CacheSessions) != 1 || stats.CacheSessions[0].FirstAt != whole || stats.CacheSessions[0].LastAt != fraction {
				t.Errorf("%v: cache sessions=%+v", period, stats.CacheSessions)
			}
			// Signals are text-only. Check the rendered tool row on both paths.
			_, tooling, found := strings.Cut(command("text", args...), "TOOLING")
			if !found || !strings.Contains(strings.Join(strings.Fields(tooling), " "), "Read 1 call") {
				t.Errorf("%v: tooling=%q", period, tooling)
			}
		}
	}
	t.Run("stored", func(t *testing.T) {
		// Use the real default command, including its choice of report reader.
		check(t, func(format string, args ...string) string {
			var out bytes.Buffer
			argv := append([]string{"--state-dir", f.root, "--format", format, "usage"}, args...)
			if err := run(append(argv, "--no-scan"), bytes.NewReader(nil), &out); err != nil {
				t.Fatal(err)
			}
			return out.String()
		})
	})
	t.Run("projected", func(t *testing.T) {
		check(t, func(format string, args ...string) string {
			out, stderr, report, err := f.command(t, format, nil, args...)
			if err != nil || format == "json" && stderr != "" {
				t.Fatalf("%v: %s %v", args, stderr, err)
			}
			if stats, ok := report.data.(usage.StatsReport); ok && (stats.Signals == nil || stats.Signals.Tooling == nil || stats.Signals.Tooling.Calls != 1) {
				t.Fatalf("%v: signals=%+v", args, stats.Signals)
			}
			return out
		})
	})
}

// Old JSONL publication has a measured 200. The same checked-in scanner
// stores no historical receipt proving that the requester met that execution.
func testGuardianCommandCoverage(t *testing.T) {
	f := newGuardianCommandFixture(t, false)
	requester, executor := guardianPair()
	requester.calls = requester.calls[1:]
	requester.calls[0].input = 200
	parent := filepath.Join(f.home, ".codex", "sessions", "requester.jsonl")
	child := filepath.Join(filepath.Dir(parent), "executor.jsonl")
	if err := os.MkdirAll(filepath.Dir(parent), 0700); err != nil {
		t.Fatal(err)
	}
	put := func(path string, lines []string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(parent, requester.lines(t))
	writeChild := func(values ...int64) {
		lines := executor.lines(t)[:1]
		turn := "turn-" + executor.parent
		lines = append(lines, treeLine(t, executor.started, "event_msg", map[string]any{"type": "task_started", "turn_id": "execution-turn"}),
			treeLine(t, executor.started, "turn_context", map[string]any{"turn_id": "execution-turn", "root_turn_id": turn, "model": "gpt-5.4"}))
		for _, n := range values {
			lines = append(lines, treeLine(t, "2026-11-12T03:02:10Z", "token_usage_record", map[string]any{"thread_id": executor.id, "session_id": executor.root,
				"turn_id": "execution-turn", "root_turn_id": turn, "response_id": "resp-guardian", "model": "gpt-5.4", "usage": treeUsageTokens(n, 10, 10)}))
		}
		put(child, lines)
	}
	ctx := context.Background()
	writeChild(100, 200)
	if _, err := f.writer.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	physical, err := f.writer.Summary(ctx)
	if err != nil || physical.Tokens["input_tokens"] != 200 {
		t.Fatalf("old writer: %+v %v", physical, err)
	}
	check := func(input int64, warning string, before func(string)) {
		t.Helper()
		text, stderr, report, err := f.command(t, "json", before, "summary")
		if err != nil || stderr != "" {
			t.Fatalf("summary: %s %v", stderr, err)
		}
		var got struct {
			Data     usage.Summary
			Warnings []string
			Partial  bool
		}
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatal(err)
		}
		gap := input == 0
		if got.Data.Tokens["input_tokens"] != input || got.Data.Counts["events"] != map[bool]int64{true: 1}[!gap] ||
			got.Partial != (gap || warning != "") || slices.Contains(got.Warnings, sessionTreeResponseConflict) != gap ||
			slices.Contains(got.Data.Warnings, sessionTreeResponseConflict) != gap || sourceCoverageWarning(report.coverage.State) != warning ||
			warning != "" && !slices.Contains(got.Warnings, warning) {
			t.Fatalf("input=%d coverage=%s summary=%+v warnings=%v partial=%v", input, warning, got.Data, got.Warnings, got.Partial)
		}
	}
	check(0, "source_coverage_unknown", nil)
	stats := f.stats(t, "all", nil)
	if stats.Data.Totals.Events != 0 || !stats.Partial || !slices.Contains(stats.Warnings, sessionTreeResponseConflict) || !slices.Contains(stats.Warnings, "source_coverage_unknown") {
		t.Fatalf("stats omitted gap: %+v %v", stats.Data.Totals, stats.Warnings)
	}
	_, stderr, _, err := f.command(t, "text", nil, "summary")
	if err != nil || !strings.Contains(stderr, "source_coverage_unknown") || !strings.Contains(stderr, sessionTreeConflictCopy) {
		t.Fatalf("text warnings: %q %v", stderr, err)
	}
	f.publish(t, "checked", false)
	finished := false
	check(0, "source_coverage_partial", func(q string) {
		if !finished && strings.Contains(q, "name='domain_coverage_heads'") {
			finished = true
			if err := f.core.FinishInventory(ctx, "checked", "complete"); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !finished {
		t.Fatal("missing coverage query")
	}
	check(0, "", nil)
	// An unscanned replacement cannot change the stored-only result.
	writeChild(200)
	check(0, "", nil)
	f.writer.CoverageInventoryID = ""
	if _, err := f.writer.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	check(200, "source_update_pending", nil)
	for _, path := range []string{parent, child} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	f.publish(t, "retained", true)
	check(200, "", nil)
	if _, err := os.Stat(filepath.Join(f.root, "scan.lock")); !os.IsNotExist(err) {
		t.Fatalf("unexpected scan lock: %v", err)
	}
}
