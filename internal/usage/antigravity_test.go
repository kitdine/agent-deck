package usage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityReadBytesStayWithCoordinator(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "coordinator-metrics", "", "")
	log := fixture.Planner(1, 7, "")
	fixture.Log(t, root, "coordinator-metrics", platform.AntigravityPrimaryLog, log)
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != 1 {
		t.Fatalf("discover sources: got %d, err = %v", len(sources), err)
	}
	service := acpUsageService(t, home)
	entry := inventoryEntry(sources[0])
	read := func(t *testing.T, coordinator *ingest.Coordinator) {
		t.Helper()
		p, err := service.prepareSourceForPlan(t.Context(), entry, false, coordinator, codexReplayEvidence{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		if len(p.events) != 1 {
			t.Fatalf("decoded %d usage events, want 1", len(p.events))
		}
	}
	bytesRead := func(metrics *ingest.Metrics) int64 {
		for _, count := range metrics.Counts() {
			if count.Key == "read_bytes" {
				return count.Value
			}
		}
		return 0
	}
	want := int64(len(log))
	for _, tc := range []struct {
		name    string
		measure bool
	}{
		{name: "unmeasured second coordinator"},
		{name: "measured second coordinator", measure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var first, second ingest.Metrics
			a := ingest.NewCoordinator(sources, ingest.Options{Metrics: &first})
			defer a.Close()
			options := ingest.Options{}
			if tc.measure {
				options.Metrics = &second
			}
			b := ingest.NewCoordinator(sources, options)
			defer b.Close()

			read(t, a)
			if gotA, gotB := bytesRead(&first), bytesRead(&second); gotA != want || gotB != 0 {
				t.Fatalf("after first read, bytes (A, B) = (%d, %d), want (%d, 0)", gotA, gotB, want)
			}
			read(t, b)
			wantB := int64(0)
			if tc.measure {
				wantB = want
			}
			if gotA, gotB := bytesRead(&first), bytesRead(&second); gotA != want || gotB != wantB {
				t.Fatalf("after second read, bytes (A, B) = (%d, %d), want (%d, %d)", gotA, gotB, want, wantB)
			}
		})
	}
	t.Run("construct while reading", func(t *testing.T) {
		var first, second ingest.Metrics
		a := ingest.NewCoordinator(sources, ingest.Options{Metrics: &first})
		defer a.Close()
		start, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			<-start
			ingest.NewCoordinator(sources, ingest.Options{Metrics: &second}).Close()
		}()
		t.Cleanup(func() { <-done })
		close(start)
		read(t, a)
		<-done
		if gotA, gotB := bytesRead(&first), bytesRead(&second); gotA != want || gotB != 0 {
			t.Fatalf("after concurrent construction, bytes (A, B) = (%d, %d), want (%d, 0)", gotA, gotB, want)
		}
	})
}

func TestAntigravityUsageSessionBoundsWithinASecond(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "times", "", "")
	const whole = "2026-11-20T12:00:00Z"
	const fraction = "2026-11-20T12:00:00.000000001Z"
	fixture.Log(t, root, "times", platform.AntigravityPrimaryLog,
		strings.Replace(fixture.Planner(1, 3, ""), fixture.At, fraction, 1)+
			strings.Replace(fixture.Planner(2, 5, ""), fixture.At, whole, 1))
	db, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := New(db, home).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var first, last, started string
	err = db.DB.QueryRow("SELECT first_at,last_at,started_at FROM usage_sessions WHERE client='antigravity' AND session_id='times'").Scan(&first, &last, &started)
	if err != nil || first != whole || last != fraction || started != whole {
		t.Fatalf("usage times = (%q, %q, %q), want (%q, %q, %q): %v", first, last, started, whole, fraction, whole, err)
	}
}

func TestAntigravityToolCompletionSurvivesReplay(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "tool-replay", "", "")
	db, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := New(db, home)
	const completed = "2026-11-20T08:00:00.000000001Z"
	for _, stage := range []struct {
		name, status, completedAt, wantStatus, wantCompletedAt string
	}{
		{"start", "started", "", "started", ""},
		{"terminal without valid time", "completed", "2026-11-20T07:59:59Z", "completed", ""},
		{"terminal time arrives", "completed", completed, "completed", completed},
		{"older started replay", "started", "", "completed", completed},
		{"conflicting terminal replay", "failed", "2026-11-20T08:00:01Z", "completed", completed},
	} {
		tool := fmt.Sprintf(`,"tool_calls":[{"name":"run_command","id":"stable-call","status":%q,"completed_at":%q}]`, stage.status, stage.completedAt)
		fixture.Log(t, root, "tool-replay", platform.AntigravityPrimaryLog, fixture.Planner(1, 3, tool))
		if _, err := service.Scan(ctx); err != nil {
			t.Fatalf("%s: %v", stage.name, err)
		}
		var count int
		var status, completedAt string
		err := db.DB.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(status),''),COALESCE(min(completed_at),'')
			FROM usage_tool_calls WHERE client='antigravity' AND session_id='tool-replay'`).Scan(&count, &status, &completedAt)
		if err != nil || count != 1 || status != stage.wantStatus || completedAt != stage.wantCompletedAt {
			t.Fatalf("%s: got (%d, %q, %q), want (1, %q, %q): %v", stage.name, count, status, completedAt, stage.wantStatus, stage.wantCompletedAt, err)
		}
	}
}

func TestAntigravityToolCompletionPreservesMessageClassification(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "signal-replay", "", "")
	const completedAt = "2026-11-20T08:00:01Z"
	first := `{"type":"USER_INPUT","step_index":3,"text":"fix the crash"}` + "\n" +
		fixture.Planner(4, 12, `,"tool_calls":[{"name":"read_file","id":"tool-a","status":"started"}]`)
	terminal := fixture.Planner(4, 12, `,"tool_calls":[{"name":"read_file","id":"tool-a","status":"completed","completed_at":"`+completedAt+`"}]`)
	for _, incremental := range []bool{true, false} {
		name := "fresh"
		if incremental {
			name = "incremental"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			db, err := store.Open(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			service := New(db, home)
			scan := func() {
				t.Helper()
				if _, err := service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			check := func(wantStatus, wantCompletedAt string) {
				t.Helper()
				var signals, calls int
				var started, class, activityKind, activitySub, status, at string
				err := db.DB.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(started_at),''),
					COALESCE(min(message_class),''),COALESCE(min(activity_kind),''),COALESCE(min(activity_sub),'')
					FROM usage_work_signals WHERE client='antigravity' AND session_id='signal-replay'`).
					Scan(&signals, &started, &class, &activityKind, &activitySub)
				if err != nil || signals != 1 || started != fixture.At || class != "fault" || activityKind != "debugging" || activitySub != "investigation" {
					t.Fatalf("want one original fault/debugging/investigation signal, got %d %q %s/%s/%s: %v", signals, started, class, activityKind, activitySub, err)
				}
				err = db.DB.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(status),''),COALESCE(min(completed_at),'')
					FROM usage_tool_calls WHERE client='antigravity' AND session_id='signal-replay'`).Scan(&calls, &status, &at)
				if err != nil || calls != 1 || status != wantStatus || at != wantCompletedAt {
					t.Fatalf("want one %q tool at %q, got %d %q at %q: %v", wantStatus, wantCompletedAt, calls, status, at, err)
				}
			}
			if incremental {
				path := fixture.Log(t, root, "signal-replay", platform.AntigravityPrimaryLog, first)
				scan()
				check("started", "")
				fixture.Append(t, path, terminal)
			} else {
				fixture.Log(t, root, "signal-replay", platform.AntigravityPrimaryLog, first+terminal)
			}
			scan()
			check("completed", completedAt)
		})
	}
}

func TestAntigravityToolFactsKeptOnStepConflict(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, true), "tool-conflict", "", "")
	const user = `{"type":"USER_INPUT","step_index":3,"text":"fix the crash"}` + "\n"
	accepted := user + fixture.Planner(4, 12, `,"tool_calls":[{"name":"run_command","id":"first-call"}]`)
	rejected := strings.Replace(fixture.Planner(4, 91, `,"tool_calls":[{"name":"manage_task","id":"conflicting-call"}]`), fixture.At, "2026-11-21T08:00:00Z", 1)

	for _, incremental := range []bool{true, false} {
		name := "fresh"
		if incremental {
			name = "incremental"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			db, err := store.Open(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			service := New(db, home)
			if incremental {
				log := fixture.Log(t, root, "tool-conflict", platform.AntigravityPrimaryLog, accepted)
				if _, err := service.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				fixture.Append(t, log, rejected)
			} else {
				fixture.Log(t, root, "tool-conflict", platform.AntigravityPrimaryLog, accepted+rejected)
			}
			if _, err := service.Scan(ctx); !ingest.NeedsRetry(err) {
				t.Fatalf("scan should report partial coverage for conflicting step: %v", err)
			}
			var events, input, tools, offset int
			var toolName string
			err = db.DB.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(input_tokens),-1),min(source_offset)
				FROM usage_events WHERE client='antigravity' AND session_id='tool-conflict'`).Scan(&events, &input, &offset)
			if err != nil || events != 1 || input != 12 || offset != len(user) {
				t.Fatalf("want one accepted event with 12 input tokens, got %d event(s), %d input at %d: %v", events, input, offset, err)
			}
			err = db.DB.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(tool_name),'')
				FROM usage_tool_calls WHERE client='antigravity' AND session_id='tool-conflict'`).Scan(&tools, &toolName)
			if err != nil || tools != 1 || toolName != "run_command" {
				t.Fatalf("want only the accepted run_command, got %d tool(s) and %q: %v", tools, toolName, err)
			}
			var started, class string
			err = db.DB.QueryRowContext(ctx, `SELECT started_at,message_class FROM usage_work_signals
				WHERE client='antigravity' AND session_id='tool-conflict' AND turn_index=5`).Scan(&started, &class)
			if err != nil || started != fixture.At || class != "fault" {
				t.Errorf("accepted signal = (%q, %q), want (%q, fault): %v", started, class, fixture.At, err)
			}
			var cursor int
			wantCursor := 0
			if incremental {
				wantCursor = len(accepted)
			}
			err = db.DB.QueryRowContext(ctx, `SELECT COALESCE(max(cursor),0) FROM usage_source_files`).Scan(&cursor)
			if err != nil || cursor != wantCursor {
				t.Errorf("cursor after conflict = %d, want %d: %v", cursor, wantCursor, err)
			}
		})
	}
}

func TestAntigravityUsageReplayConflictAndPrivacy(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	roots := fixture.Roots(t, home)
	summary := fixture.Summary(t, roots[0], false)
	fixture.Row(t, summary, "scan", "", "FauxSummaryPrivate")
	response := fixture.Planner(1, 12, `,"text":"FauxVisibleAnswer","thinking":"FauxThinkingPrivate","tool_calls":[{"name":"write_file","id":"FauxToolID","status":"completed","arguments":{"file_path":"/synthetic/project/FauxPrivateFile","content":"FauxToolPrivate"}},{"name":"update_steps"},{"name":"invoke_subagent"},{"name":"run_command","arguments":{"command":"FauxCommandPrivate"}}]`)
	path := fixture.Log(t, roots[0], "scan", platform.AntigravityPrimaryLog,
		response+`{"type":"CHECKPOINT","step_index":2,"input_tokens":9000}`+"\n")
	db, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scan := func(expectPartial bool) {
		t.Helper()
		service := New(db, home)
		service.MachineIdentity = func(context.Context) (string, error) { return "fixture-machine-salt", nil }
		stats, err := service.Scan(ctx)
		if expectPartial && !ingest.NeedsRetry(err) || !expectPartial && err != nil {
			t.Fatalf("partial %v: %+v %v", expectPartial, stats, err)
		}
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := db.DB.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	scan(false)
	if n := count("SELECT count(*) FROM usage_events"); n != 1 {
		t.Fatalf("got %d calls including checkpoint", n)
	}
	var input, cacheRead, output int
	var key, model string
	if err := db.DB.QueryRow("SELECT event_key,model,input_tokens,cache_read_tokens,output_tokens FROM usage_events").Scan(&key, &model, &input, &cacheRead, &output); err != nil {
		t.Fatal(err)
	}
	if key != ingest.AntigravityEventKey("scan", "1") || model != "gemini-4-carbon-high" || input != 12 || cacheRead != 7 || output != 3 {
		t.Fatalf("wrong request %s %s %d %d %d", key, model, input, cacheRead, output)
	}
	if n := count(`SELECT CAST(json_extract(facts_json,'$.context_input_tokens') AS INTEGER) FROM usage_request_facts`); n != 19 {
		t.Fatalf("logical context was %d", n)
	}
	if n := count("SELECT count(*) FROM usage_work_signals WHERE activity_kind='delegation' AND activity_sub='subagent'"); n != 1 {
		t.Fatalf("missing delegation: %d", n)
	}
	if n := count("SELECT count(*) FROM usage_tool_files WHERE length(path_digest)=64 AND base_name='' AND wrote=1"); n != 1 {
		t.Fatalf("missing anonymized file: %d", n)
	}
	partial := fixture.Planner(3, 4, "")
	fixture.Append(t, path, strings.TrimSuffix(partial, "\n"))
	scan(false)
	if n := count("SELECT count(*) FROM usage_events"); n != 1 {
		t.Fatalf("committed a partial line: %d", n)
	}
	fixture.Append(t, path, "\n")
	scan(false)
	if n := count("SELECT count(*) FROM usage_events"); n != 2 {
		t.Fatalf("append did not converge: %d", n)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, roots[0], "scan", platform.AntigravityPrimaryLog, fixture.Planner(1, 91, "")+partial)
	scan(true)
	if n := count("SELECT input_tokens FROM usage_events WHERE event_id='1'"); n != 12 {
		t.Fatalf("conflicting replacement overwrote historical input: %d", n)
	}
	fixture.Log(t, roots[0], "scan", platform.AntigravityPrimaryLog, partial)
	scan(false)
	if n := count("SELECT count(*) FROM usage_events"); n != 2 {
		t.Fatalf("compact dropped or duplicated history: %d", n)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	scan(false)
	if n := count("SELECT count(*) FROM usage_events"); n != 2 {
		t.Fatalf("confirmed cleanup erased %d historical calls", 2-n)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(filepath.Join(state, "agentdeck.sqlite3"+suffix))
		if os.IsNotExist(err) && suffix != "" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, sentinel := range []string{"FauxVisibleAnswer", "FauxThinkingPrivate", "FauxToolPrivate", "FauxCommandPrivate", "FauxSummaryPrivate", "FauxToolID", "FauxPrivateFile"} {
			if bytes.Contains(data, []byte(sentinel)) {
				t.Fatalf("raw native field entered the core database: %s", sentinel)
			}
		}
	}
}

type antigravityUsageLog struct {
	s       *Service
	summary *sql.DB
	root    string
	path    string // logical primary path, including after a fallback switch
}

func newAntigravityUsageLog(t *testing.T, data string) antigravityUsageLog {
	t.Helper()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, true)
	fixture.Row(t, summary, "cursor", "", "")
	path := fixture.Log(t, root, "cursor", platform.AntigravityPrimaryLog, data)
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := antigravityUsageLog{New(db, home), summary, root, path}
	log.scan(t)
	if c := log.checkpoint(t); c.cursor != int64(len(data)) {
		t.Fatalf("initial cursor = %d, want %d", c.cursor, len(data))
	}
	// Count real publications of a committed first step, including identical
	// replays that could not be detected by looking at final token totals.
	if _, err := db.DB.Exec(`CREATE TABLE prefix_writes (session_id TEXT);
		CREATE TRIGGER prefix_signal AFTER UPDATE OF started_at ON usage_work_signals
		WHEN OLD.turn_index=2 BEGIN INSERT INTO prefix_writes VALUES (OLD.session_id); END`); err != nil {
		t.Fatal(err)
	}
	return log
}

func (log antigravityUsageLog) scan(t *testing.T) {
	t.Helper()
	if _, err := log.s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (log antigravityUsageLog) checkpoint(t *testing.T) usageCheckpoint {
	t.Helper()
	c, err := loadUsageCheckpoint(t.Context(), log.s.Store.DB, log.path)
	if err != nil || !c.found {
		t.Fatalf("missing checkpoint: %v", err)
	}
	return c
}

func (log antigravityUsageLog) append(t *testing.T, physicalPath, suffix string) {
	t.Helper()
	fixture.Append(t, physicalPath, suffix)
	if _, err := log.summary.Exec(`UPDATE conversation_summaries SET step_count=5,last_modified_time='2026-11-21T08:00:00Z' WHERE conversation_id='cursor'`); err != nil {
		t.Fatal(err)
	}
}

func (log antigravityUsageLog) inventory(t *testing.T) Inventory {
	t.Helper()
	inv, err := log.s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func (log antigravityUsageLog) prepare(t *testing.T, wantBytes int, offsets ...int) *preparedSource {
	t.Helper()
	return log.prepareFrom(t, log.inventory(t), nil, wantBytes, offsets...)
}

// Freeze the observation before the fixture changes, and prepare the
// publication against the same inventory and proof plan as the writer.
func (log antigravityUsageLog) preparePublication(t *testing.T, wantBytes int, offsets ...int) (*preparedSource, *usageWriter) {
	t.Helper()
	inv := log.inventory(t)
	round, err := log.s.BeginGuardianRound(t.Context(), inv)
	if err != nil {
		t.Fatal(err)
	}
	p := log.prepareFrom(t, inv, round.plan, wantBytes, offsets...)
	if err := p.validate(); err != nil {
		t.Fatalf("source invalid before fixture change: %v", err)
	}
	return p, &usageWriter{ctx: t.Context(), s: log.s, round: round}
}

func (log antigravityUsageLog) prepareFrom(t *testing.T, inv Inventory, plan *codexProofPlan, wantBytes int, offsets ...int) *preparedSource {
	t.Helper()
	for _, entry := range inv.Entries {
		if entry.Path != log.path {
			continue
		}
		p, err := log.s.prepareSourceForPlan(t.Context(), entry, false, nil, codexReplayEvidence{}, plan)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.close)
		if p.readBytes != int64(wantBytes) || len(p.events) != len(offsets) {
			t.Fatalf("decoded %d bytes and prepared %d events, want %d bytes and %d events", p.readBytes, len(p.events), wantBytes, len(offsets))
		}
		for i, offset := range offsets {
			if p.events[i].SourceOffset != int64(offset) {
				t.Fatalf("event %d offset = %d, want %d", i, p.events[i].SourceOffset, offset)
			}
		}
		return p
	}
	t.Fatalf("inventory omitted %s", log.path)
	return nil
}

func (log antigravityUsageLog) checkRejectedPublication(t *testing.T, w *usageWriter, p *preparedSource) {
	t.Helper()
	committed, err := w.write(p, false)
	failures := ingest.SourceFailures(err)
	if committed || len(w.pending) != 0 || !ingest.IsSourceReadError(err) || !ingest.NeedsRetry(err) ||
		len(failures) != 1 || failures[0].Client != ingest.Antigravity || failures[0].Path != log.path ||
		!errors.Is(failures[0], ingest.ErrSourceChanged) {
		t.Fatalf("expected retryable source change, got committed=%t pending=%d err=%v", committed, len(w.pending), err)
	}
}

func TestAntigravityUsageRechecksLogAbsenceAtPublication(t *testing.T) {
	data := fixture.Planner(1, 12, "")
	log := newAntigravityUsageLog(t, data)
	before := log.checkpoint(t)
	if err := os.Remove(log.path); err != nil {
		t.Fatal(err)
	}
	prepared, writer := log.preparePublication(t, 0)
	defer writer.abort()
	app := fixture.Roots(t, log.s.Home)[1]
	orphan := fixture.Log(t, app, "cursor", platform.AntigravityPrimaryLog, fixture.Planner(2, 40, ""))
	log.checkRejectedPublication(t, writer, prepared)
	if err := writer.commit(); err != nil {
		t.Fatal(err)
	}
	if after := log.checkpoint(t); before != after {
		t.Fatalf("rejected publication changed the checkpoint: %+v to %+v", before, after)
	}
	if err := os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	log.scan(t)
	if after := log.checkpoint(t); after.cursor != 0 || after.identity == before.identity {
		t.Fatalf("confirmed deletion did not publish the summary: %+v", after)
	}
	var events, input int
	err := log.s.Store.DB.QueryRow("SELECT count(*),sum(input_tokens) FROM usage_events WHERE session_id='cursor'").Scan(&events, &input)
	if err != nil || events != 1 || input != 12 {
		t.Fatalf("usage history = %d events and %d input, want 1 and 12: %v", events, input, err)
	}
}

func TestAntigravityUsageCursor(t *testing.T) {
	const pending = `{"type":"USER_INPUT","step_index":2,"text":"fix the crash"}` + "\n"
	const ignored = `{"type":"unknown"}` + "\n"
	planner := func(step, input int) string {
		return fmt.Sprintf("%-167s\n", strings.TrimSpace(fixture.Planner(step, input, "")))
	}
	first, suffix := planner(1, 12), planner(3, 15)
	withPending := first + pending
	// Keep the same prefix length and inode, but remove the old pending
	// message. The first complete line is invisible to the record consumer.
	newPrefix := ignored + first + strings.Repeat(" ", len(pending)-len(ignored)-1) + "\n"
	for _, tc := range []struct {
		name, initial, replacement, wantClass string
		switchOwner, changeProject            bool
		wantBytes, wantWrites                 int
		offsets                               []int
	}{
		{name: "healthy append", initial: first, wantClass: "none", wantBytes: 168, offsets: []int{168}},
		{name: "pending message", initial: withPending, wantClass: "fault", wantBytes: 168, offsets: []int{len(withPending)}},
		{name: "changed prefix", initial: withPending, replacement: newPrefix, wantClass: "none", wantBytes: len(newPrefix) + 168, wantWrites: 1, offsets: []int{len(ignored), len(newPrefix)}},
		{name: "physical owner", initial: withPending, switchOwner: true, wantClass: "fault", wantBytes: len(withPending) + 168, wantWrites: 1, offsets: []int{0, len(withPending)}},
		{name: "summary provenance", initial: first, changeProject: true, wantClass: "none", wantBytes: 336, wantWrites: 1, offsets: []int{0, 168}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := newAntigravityUsageLog(t, tc.initial)
			path := log.path
			switch {
			case tc.switchOwner:
				// Rename preserves the inode and all the prefix bytes.
				path = filepath.Join(filepath.Dir(path), platform.AntigravityFullLog)
				if err := os.Rename(log.path, path); err != nil {
					t.Fatal(err)
				}
			case tc.replacement != "":
				fixture.Log(t, log.root, "cursor", platform.AntigravityPrimaryLog, tc.replacement)
			case tc.changeProject:
				if _, err := log.summary.Exec("UPDATE conversation_summaries SET project_id='other-project'"); err != nil {
					t.Fatal(err)
				}
			}
			log.append(t, path, suffix)
			p := log.prepare(t, tc.wantBytes, tc.offsets...)
			log.scan(t)
			c := log.checkpoint(t)
			if c.identity != p.entry.Identity || c.cursor != int64(len(tc.initial)+len(suffix)) {
				t.Fatalf("checkpoint does not cover the published inventory: %+v", c)
			}
			var writes, events, tokens, facts int
			db := log.s.Store.DB
			err := db.QueryRow(`SELECT (SELECT count(*) FROM prefix_writes),count(*),sum(input_tokens),
				(SELECT count(*) FROM usage_request_facts) FROM usage_events`).Scan(&writes, &events, &tokens, &facts)
			if err != nil || writes != tc.wantWrites || events != 2 || tokens != 27 || facts != 2 {
				t.Errorf("prefix writes=%d events=%d tokens=%d request facts=%d, want %d/2/27/2: %v", writes, events, tokens, facts, tc.wantWrites, err)
			}
			var firstClass, lastClass string
			err = db.QueryRow(`SELECT min(CASE WHEN turn_index=2 THEN message_class END),
				min(CASE WHEN turn_index=4 THEN message_class END) FROM usage_work_signals`).Scan(&firstClass, &lastClass)
			if err != nil || firstClass != "none" || lastClass != tc.wantClass {
				t.Errorf("message classes = (%q, %q), want (none, %s): %v", firstClass, lastClass, tc.wantClass, err)
			}
		})
	}

	t.Run("legacy checkpoint", func(t *testing.T) {
		log := newAntigravityUsageLog(t, first)
		fixture.Row(t, log.summary, "peer", "", "")
		fixture.Log(t, log.root, "peer", platform.AntigravityPrimaryLog, first)
		log.scan(t)
		db := log.s.Store.DB
		if _, err := db.Exec("UPDATE usage_source_files SET turn_id='none:' WHERE path=?", log.path); err != nil {
			t.Fatal(err)
		}
		log.scan(t)
		log.scan(t)
		log.append(t, log.path, suffix)
		log.prepare(t, len(suffix), len(first))
		log.scan(t)
		var writes int
		var session string
		if err := db.QueryRow("SELECT count(*),COALESCE(min(session_id),'') FROM prefix_writes").Scan(&writes, &session); err != nil || writes != 1 || session != "cursor" {
			t.Fatalf("want one legacy prefix replay, got %d writes for %q: %v", writes, session, err)
		}
	})

	t.Run("change before publication", func(t *testing.T) {
		log := newAntigravityUsageLog(t, first)
		before := log.checkpoint(t)
		log.append(t, log.path, suffix)
		p, w := log.preparePublication(t, len(suffix), len(first))
		defer w.abort()
		if _, err := log.summary.Exec("UPDATE conversation_summaries SET step_count=6"); err != nil {
			t.Fatal(err)
		}
		log.checkRejectedPublication(t, w, p)
		w.abort()
		if log.checkpoint(t) != before {
			t.Fatal("stale publication changed the committed checkpoint")
		}
		var events, original int
		if err := log.s.Store.DB.QueryRow(`SELECT count(*), count(CASE WHEN session_id='cursor' AND event_id='1' AND input_tokens=12 THEN 1 END) FROM usage_events`).Scan(&events, &original); err != nil || events != 1 || original != 1 {
			t.Fatalf("stale publication left %d events, %d original: %v", events, original, err)
		}
	})
}

func TestAntigravityScanInventoryRechecksPlannedDeletion(t *testing.T) {
	ctx := t.Context()
	data := fixture.Planner(1, 12, "")
	log := newAntigravityUsageLog(t, data)
	if _, err := log.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(t.TempDir(), "held")
	if err := os.Rename(log.path, held); err != nil {
		t.Fatal(err)
	}
	inventory, err := log.s.Inventory(ctx)
	if err != nil || len(inventory.Removed) != 1 || inventory.Removed[0] != log.path {
		t.Fatalf("missing removal plan: %v, %v", inventory.Removed, err)
	}
	if err := os.Rename(held, log.path); err != nil {
		t.Fatal(err)
	}
	if _, err := log.s.ScanInventory(ctx, inventory); !ingest.NeedsRetry(err) {
		t.Fatalf("restored source should be retried: %v", err)
	}
	var cursor int
	if err := log.s.Store.DB.QueryRow("SELECT cursor FROM usage_source_files WHERE path=? AND changed_at>=0", log.path).Scan(&cursor); err != nil || cursor != len(data) {
		t.Fatalf("active cursor=%d, want %d: %v", cursor, len(data), err)
	}
}

func TestAntigravityUsageKeepsStepsAroundATornLine(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "torn", "", "")
	fixture.Log(t, root, "torn", platform.AntigravityPrimaryLog,
		fixture.Planner(1, 3, "")+`tion":"\"Read file\""}}]}`+"\n"+fixture.Planner(3, 5, ""))
	db, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := New(db, home).Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var turns string
	err = db.DB.QueryRow("SELECT group_concat(turn_index) FROM (SELECT turn_index FROM usage_events WHERE client='antigravity' AND session_id='torn' ORDER BY turn_index)").Scan(&turns)
	if err != nil || turns != "2,4" || result["malformed"] != 1 {
		t.Fatalf("turns = %q, malformed = %d, want 2,4 and 1: %v", turns, result["malformed"], err)
	}
}

func TestAntigravityUsageReadsATornMainLogAfterFallback(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "hand", "", "")
	fixture.Log(t, root, "hand", platform.AntigravityFullLog, fixture.Planner(1, 3, ""))
	db, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := New(db, home).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, root, "hand", platform.AntigravityPrimaryLog,
		`{"type":"CHECKPOINT"}`+"\n"+fixture.Planner(1, 3, "")+`tion":"\"Read file\""}}]}`+"\n"+fixture.Planner(3, 5, ""))
	if _, err := New(db, home).Scan(ctx); err != nil {
		t.Fatalf("handover to a main log with a torn line: %v", err)
	}
	var turns string
	err = db.DB.QueryRow("SELECT group_concat(turn_index) FROM (SELECT turn_index FROM usage_events WHERE client='antigravity' AND session_id='hand' ORDER BY turn_index)").Scan(&turns)
	if err != nil || turns != "2,4" {
		t.Fatalf("turns = %q, want 2,4: %v", turns, err)
	}
}

func TestAntigravityMergeGenerationModelIdentity(t *testing.T) {
	for _, tt := range []struct {
		name, stored, incoming, want string
		conflict                     bool
	}{
		{"unknown enum names on replay", "MODEL_UNKNOWN", "gemini-known", "gemini-known", false},
		{"known enum agrees", "MODEL_PLACEHOLDER_M26", "claude-opus-4-6-thinking", "claude-opus-4-6-thinking", false},
		{"known enum conflicts", "MODEL_PLACEHOLDER_M26", "gemini-other", "gemini-other", true},
		{"two names conflict", "claude-original", "gemini-other", "gemini-other", true},
		{"incoming unknown enum keeps stored name", "claude-original", "MODEL_UNKNOWN", "claude-original", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := Event{Model: tt.incoming, EventAt: fixture.At}
			err := mergeAntigravityRequest(&event, fixture.At, tt.stored, sql.NullString{})
			if (err == errAntigravityEventConflict) != tt.conflict || err != nil && err != errAntigravityEventConflict || event.Model != tt.want {
				t.Fatalf("merged model = %q with %v, want %q conflict=%t", event.Model, err, tt.want, tt.conflict)
			}
		})
	}
}

func TestAntigravityUsageGenerationReplay(t *testing.T) {
	for _, mode := range []string{"database added after first scan", "transient snapshot retried"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			const id = "generation-replay"
			const model = "claude-opus-4-6-thinking"
			root := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, root, false), id, "", "")
			log := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q,"tool_calls":[{"name":"read_file","id":"unnamed-tool"}]}`+"\n"+
				`{"type":"PLANNER_RESPONSE","step_index":2,"created_at":%q,"model":"MODEL_UNKNOWN","tool_calls":[{"name":"read_file","id":"enum-tool"}]}`+"\n", fixture.At, fixture.At)
			path := fixture.Log(t, root, id, platform.AntigravityPrimaryLog, log)
			create := func() string {
				return fixture.Conversation(t, root, id,
					fixture.Generation(1, model, 11, 7, 3), fixture.Generation(2, model, 22, 8, 4))
			}
			var journal string
			if mode == "transient snapshot retried" {
				journal = create() + "-journal"
				if err := os.WriteFile(journal, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			db, err := store.Open(t.Context(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			service := New(db, home)
			scan := func() {
				t.Helper()
				if _, err := service.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			check := func(names string, input, cache, output int) {
				t.Helper()
				var n, gotInput, gotCache, gotOutput int
				var models, tools string
				err := db.DB.QueryRow(`SELECT count(*),group_concat(model,'|'),sum(input_tokens),sum(cache_read_tokens),sum(output_tokens)
					FROM (SELECT * FROM usage_events WHERE session_id=? ORDER BY event_id)`, id).Scan(&n, &models, &gotInput, &gotCache, &gotOutput)
				if err != nil || n != 2 || models != names || gotInput != input || gotCache != cache || gotOutput != output {
					t.Fatalf("events = (%d, %q, %d, %d, %d) err=%v, want (2, %q, %d, %d, %d)",
						n, models, gotInput, gotCache, gotOutput, err, names, input, cache, output)
				}
				err = db.DB.QueryRow(`SELECT count(*),group_concat(model,'|')
					FROM (SELECT model FROM usage_tool_calls WHERE session_id=? ORDER BY turn_index)`, id).Scan(&n, &tools)
				if err != nil || n != 2 || tools != names {
					t.Fatalf("tools = (%d, %q) err=%v, want (2, %q)", n, tools, err, names)
				}
			}
			scan()
			check("|MODEL_UNKNOWN", 0, 0, 0)
			prior, err := loadUsageCheckpoint(t.Context(), db.DB, path)
			if err != nil || !prior.found {
				t.Fatalf("checkpoint missing: %v", err)
			}
			key, _, _ := decodeAntigravityCursor(prior.turn)
			if journal != "" {
				if err := os.Remove(journal); err != nil {
					t.Fatal(err)
				}
				// The transcript bytes and mtime are identical to the first scan.
				scan()
			} else {
				if key == "" {
					t.Fatal("missing database should persist a reusable checkpoint")
				}
				create()
				scan()
				check("|MODEL_UNKNOWN", 0, 0, 0)
				// An ordinary transcript rewrite replays stored events and tools.
				fixture.Log(t, root, id, platform.AntigravityPrimaryLog, "\n"+log)
				scan()
			}
			check(model+"|"+model, 33, 15, 7)
			current, err := loadUsageCheckpoint(t.Context(), db.DB, path)
			if key, _, _ := decodeAntigravityCursor(current.turn); err != nil || key == "" {
				t.Fatalf("completed replay left an unusable checkpoint: %v", err)
			}
		})
	}
}

func TestAntigravityRound10ReplayPreservesPricingEvidence(t *testing.T) {
	const id = "pricing-replay"
	service, root := antigravityRound10Usage(t, id)
	line := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q}`+"\n", fixture.At)
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, line)
	scanAntigravityRound10Usage(t, service)
	eventKey := ingest.AntigravityEventKey(id, "1")
	if _, err := service.Store.DB.Exec(`UPDATE usage_request_facts SET facts_json =
		json_set(facts_json, '$.pricing_evidence', json('{"channel":"api_key","requested_tier":"standard"}'))
		WHERE event_key=?`, eventKey); err != nil {
		t.Fatal(err)
	}
	const model = "claude-opus-4-6-thinking"
	fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3))
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, "\n"+line)
	scanAntigravityRound10Usage(t, service)
	var encoded, gotModel string
	var gotInput int
	err := service.Store.DB.QueryRow(`SELECT e.model, e.input_tokens, p.facts_json
		FROM usage_events e JOIN usage_request_facts p USING(event_key) WHERE e.event_key=?`, eventKey).
		Scan(&gotModel, &gotInput, &encoded)
	if err != nil || gotModel != model || gotInput != 11 {
		t.Fatalf("completion stored (%q, %d), err=%v", gotModel, gotInput, err)
	}
	var facts RequestFacts
	if err := json.Unmarshal([]byte(encoded), &facts); err != nil {
		t.Fatal(err)
	}
	event := storedEvent{Event: Event{EventAt: fixture.At, Facts: &facts}}
	if antigravityPricingEvidence(event).Channel != "api_key" || facts.Pricing.RequestedTier != "standard" {
		t.Fatalf("replay changed invocation pricing selectors: %+v", facts.Pricing)
	}
}

func TestAntigravityRound10ReplicaCorrectionReplaysUsage(t *testing.T) {
	const id = "replica-replays-usage"
	service, root := antigravityRound10Usage(t, id)
	app := fixture.Roots(t, service.Home)[1]
	fixture.Row(t, fixture.Summary(t, app, false), id, "", "")
	line := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q,"input_tokens":11,"cache_read_tokens":7,"output_tokens":3}`+"\n", fixture.At)
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, line)
	fixture.Log(t, app, id, platform.AntigravityPrimaryLog, fixture.Planner(1, 11, ""))
	const model = "claude-opus-4-6-thinking"
	fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3))
	if _, err := service.Scan(t.Context()); !ingest.NeedsRetry(err) {
		t.Fatalf("replica conflict was not reported: %v", err)
	}
	requireAntigravityRound10UsageModel(t, service, id, "")
	fixture.Log(t, app, id, platform.AntigravityPrimaryLog, line)
	scanAntigravityRound10Usage(t, service)
	requireAntigravityRound10UsageModel(t, service, id, model)
}

func TestAntigravityRound10PersistentSnapshotUsage(t *testing.T) {
	const id = "snapshot-replays-usage"
	service, root := antigravityRound10Usage(t, id)
	line := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q}`+"\n", fixture.At)
	path := fixture.Log(t, root, id, platform.AntigravityPrimaryLog, line)
	const model = "claude-opus-4-6-thinking"
	journal := fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3)) + "-journal"
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	scanAntigravityRound10Usage(t, service)
	requireAntigravityRound10UsageModel(t, service, id, "")
	checkMutation := func(want bool) {
		t.Helper()
		inventory, err := service.Inventory(t.Context())
		if err != nil || slices.Contains(inventory.Mutated, path) != want {
			t.Fatalf("mutated paths = %v (want path present=%t), err=%v", inventory.Mutated, want, err)
		}
	}
	checkMutation(false)
	scanAntigravityRound10Usage(t, service)
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	checkMutation(true)
	scanAntigravityRound10Usage(t, service)
	requireAntigravityRound10UsageModel(t, service, id, model)
	checkMutation(false)
}

func TestAntigravityRound10SparseReplayNamesStoredTools(t *testing.T) {
	const id = "sparse-tool-replay"
	service, root := antigravityRound10Usage(t, id)
	line := func(step int, fields string) string {
		return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":%q%s}`+"\n", step, fixture.At, fields)
	}
	tool := `,"tool_calls":[{"name":"read_file","id":"same-tool","status":"completed"}]`
	log := fixture.Log(t, root, id, platform.AntigravityPrimaryLog, line(1, tool)+line(2, tool))
	scanAntigravityRound10Usage(t, service)
	fixture.Append(t, log, line(1, `,"model":"gemini-explicit"`))
	scanAntigravityRound10Usage(t, service)
	requireAntigravityRound10UsageModel(t, service, id, "gemini-explicit")
	rows, err := service.Store.DB.Query(`SELECT turn_index, model, status
		FROM usage_tool_calls WHERE client='antigravity' AND session_id=? ORDER BY turn_index`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for step, want := range []string{"gemini-explicit", ""} {
		var turn int
		var model, status string
		if !rows.Next() {
			t.Fatalf("missing stored tool for step %d: %v", step+1, rows.Err())
		}
		if err := rows.Scan(&turn, &model, &status); err != nil || turn != step+2 || model != want || status != "completed" {
			t.Fatalf("tool = (%d, %q, %q), want (%d, %q, completed): %v", turn, model, status, step+2, want, err)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected additional tool rows: %v", rows.Err())
	}
}

func TestAntigravityRound11UsedRecoverySiblingReplaysBothDomains(t *testing.T) {
	const id, unusedID = "used-recovery", "unused-recovery"
	const model = "claude-opus-4-6-thinking"
	service, root := antigravityRound10Usage(t, id, unusedID)
	unnamed := round11AntigravityPlanner(1, "")
	checkpoint := `{"type":"CHECKPOINT","step_index":3}` + "\n"
	prompt := `{"type":"USER_INPUT","step_index":2,"text":"Recovered prompt"}` + "\n"
	primary := fixture.Log(t, root, id, platform.AntigravityPrimaryLog, unnamed+"torn}\n"+checkpoint)
	unused := fixture.Log(t, root, unusedID, platform.AntigravityPrimaryLog, unnamed)
	fixture.Log(t, root, id, platform.AntigravityFullLog, prompt+round11AntigravityPlanner(1, `,"model":"gemini-other"`))
	fixture.Log(t, root, unusedID, platform.AntigravityFullLog, prompt)
	fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3))
	index := openRound11AntigravitySessions(t)
	scan := func(wantProcessed int, wantModel string) {
		t.Helper()
		scanAntigravityRound10Usage(t, service)
		result, err := session.Scan(t.Context(), index, service.Home)
		if err != nil || result.Sources != wantProcessed {
			t.Fatalf("session processed %d sources, want %d: %v", result.Sources, wantProcessed, err)
		}
		requireAntigravityRound10UsageModel(t, service, id, wantModel)
		requireRound11AntigravitySessionModel(t, index, id, wantModel)
	}
	scan(2, "")

	// An append which consumes no recovery record must keep the earlier key.
	fixture.Append(t, primary, `{"type":"CHECKPOINT","step_index":4}`+"\n")
	scan(1, "")
	fixture.Log(t, root, id, platform.AntigravityFullLog, prompt)
	fixture.Log(t, root, unusedID, platform.AntigravityFullLog, prompt+"\n")
	inventory, err := service.Inventory(t.Context())
	if err != nil || !slices.Contains(inventory.Mutated, primary) || slices.Contains(inventory.Mutated, unused) {
		t.Fatalf("usage mutations = %v, want only the source with a used sibling: %v", inventory.Mutated, err)
	}
	scan(1, model)
	inventory, err = service.Inventory(t.Context())
	if err != nil || slices.Contains(inventory.Mutated, primary) || slices.Contains(inventory.Mutated, unused) {
		t.Fatalf("usage mutations = %v after replay, want neither source: %v", inventory.Mutated, err)
	}
	scan(0, model)
}

func TestAntigravityRound11MissingDatabasePreservesReplayedSessionModel(t *testing.T) {
	const id, model = "missing-db-replay", "claude-opus-4-6-thinking"
	service, root := antigravityRound10Usage(t, id)
	line := round11AntigravityPlanner(1, `,"model":"gemini-earlier"`) + round11AntigravityPlanner(2, "")
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, line)
	database := fixture.Conversation(t, root, id, fixture.Generation(2, model, 11, 7, 3))
	index := openRound11AntigravitySessions(t)
	scan := func() {
		t.Helper()
		scanAntigravityRound10Usage(t, service)
		result, err := session.Scan(t.Context(), index, service.Home)
		if err != nil || result.Sources != 1 {
			t.Fatalf("session processed %d sources, want one: %v", result.Sources, err)
		}
		var got string
		key := ingest.AntigravityEventKey(id, "2")
		if err := service.Store.DB.QueryRow("SELECT model FROM usage_events WHERE event_key=?", key).Scan(&got); err != nil || got != model {
			t.Fatalf("usage model = %q, want %q: %v", got, model, err)
		}
		requireRound11AntigravitySessionModel(t, index, id, got)
	}
	scan()
	if err := os.Remove(database); err != nil {
		t.Fatal(err)
	}
	app := fixture.Roots(t, service.Home)[1]
	fixture.Row(t, fixture.Summary(t, app, false), id, "", "")
	fixture.Log(t, app, id, platform.AntigravityPrimaryLog, line)
	scan()
}

func TestAntigravityRound11SameScanNamesSparseTool(t *testing.T) {
	const id, model = "same-scan-tool", "gemini-explicit"
	service, root := antigravityRound10Usage(t, id)
	tool := `,"tool_calls":[{"name":"read_file","id":"same-tool","status":"completed"}]`
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog,
		round11AntigravityPlanner(1, tool)+round11AntigravityPlanner(2, tool)+round11AntigravityPlanner(1, `,"model":"`+model+`"`))
	scanAntigravityRound10Usage(t, service)
	requireAntigravityRound10UsageModel(t, service, id, model)
	for step, want := range []string{model, ""} {
		var got, status string
		err := service.Store.DB.QueryRow(`SELECT model, status FROM usage_tool_calls
WHERE client='antigravity' AND session_id=? AND turn_index=?`, id, step+2).Scan(&got, &status)
		if err != nil || got != want || status != "completed" {
			t.Errorf("step %d tool = (%q, %q), want (%q, completed): %v", step+1, got, status, want, err)
		}
	}
}

func round11AntigravityPlanner(step int, fields string) string {
	return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":%q,"input_tokens":11,"cache_read_tokens":7,"output_tokens":3%s}`+"\n", step, fixture.At, fields)
}

func openRound11AntigravitySessions(t *testing.T) *sql.DB {
	t.Helper()
	index, err := store.OpenSessions(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	return index.DB
}

func requireRound11AntigravitySessionModel(t *testing.T, index *sql.DB, id, want string) {
	t.Helper()
	var model string
	err := index.QueryRow("SELECT model FROM session_metadata WHERE session_id=?", id).Scan(&model)
	if err != nil || model != want {
		t.Fatalf("session model = %q, want %q: %v", model, want, err)
	}
}

func antigravityRound10Usage(t *testing.T, ids ...string) (*Service, string) {
	t.Helper()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	for _, id := range ids {
		fixture.Row(t, summary, id, "", "")
	}
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db, home), root
}

func scanAntigravityRound10Usage(t *testing.T, service *Service) {
	t.Helper()
	if _, err := service.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func requireAntigravityRound10UsageModel(t *testing.T, service *Service, id, want string) {
	t.Helper()
	var model string
	key := ingest.AntigravityEventKey(id, "1")
	if err := service.Store.DB.QueryRow("SELECT model FROM usage_events WHERE event_key=?", key).Scan(&model); err != nil || model != want {
		t.Fatalf("request model = %q, want %q: %v", model, want, err)
	}
}
