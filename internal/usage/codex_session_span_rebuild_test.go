package usage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// rebuildSessions scans every event of a session. One aggregate per ledger
// swap made one rollout quadratic in its native responses, in the source
// transaction and in each final settlement transaction. These tests count
// the aggregates themselves, not time.

const sessionAggregateFunction = "agentdeck_test_session_aggregate"

// sessionAggregates counts the session aggregates the writer connections of
// one state root execute. A TEMP trigger fires before every row an
// INSERT ... ON CONFLICT DO UPDATE of usage_sessions offers, unchanged ones
// included, so each rebuild of a session with events counts once.
type sessionAggregates struct {
	roots     []string
	mu        sync.Mutex
	conns     int
	commits   int
	open      map[int64]map[string]int
	committed []map[string]int
	total     map[string]int
}

var (
	sessionAggregateOnce  sync.Once
	sessionAggregateErr   error
	sessionAggregateNext  atomic.Int64
	sessionAggregateConns sync.Map // connection id -> *sessionAggregates
	sessionAggregateRoot  atomic.Pointer[sessionAggregates]
)

func countSessionAggregates(t *testing.T) *sessionAggregates {
	t.Helper()
	sessionAggregateOnce.Do(func() {
		sessionAggregateErr = sqlite.RegisterScalarFunction(sessionAggregateFunction, 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			id, _ := args[0].(int64)
			client, _ := args[1].(string)
			session, _ := args[2].(string)
			if c, ok := sessionAggregateConns.Load(id); ok {
				c.(*sessionAggregates).observe(id, client+"\x00"+session)
			}
			return nil, nil
		})
		if sessionAggregateErr != nil {
			return
		}
		sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
			c := sessionAggregateRoot.Load()
			if c == nil {
				return nil
			}
			path, query, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
			if !slices.ContainsFunc(c.roots, func(root string) bool { return strings.HasPrefix(path, root+string(filepath.Separator)) }) ||
				filepath.Base(path) != "agentdeck.sqlite3" || strings.Contains(query, "mode=ro") {
				return nil
			}
			hooks, ok := conn.(sqlite.HookRegisterer)
			if !ok {
				return nil
			}
			id := sessionAggregateNext.Add(1)
			if _, err := conn.ExecContext(context.Background(), fmt.Sprintf(
				`CREATE TEMP TRIGGER %s BEFORE INSERT ON main.usage_sessions BEGIN SELECT %s(%d,NEW.client,NEW.session_id); END`,
				sessionAggregateFunction, sessionAggregateFunction, id), nil); err != nil {
				return err
			}
			sessionAggregateConns.Store(id, c)
			hooks.RegisterCommitHook(func() int32 {
				c.finish(id, true)
				return 0
			})
			hooks.RegisterRollbackHook(func() { c.finish(id, false) })
			c.mu.Lock()
			c.conns++
			c.mu.Unlock()
			return nil
		})
	})
	if sessionAggregateErr != nil {
		t.Fatal(sessionAggregateErr)
	}
	// Every t.TempDir of one test shares this parent, the service's included.
	// The store opens the physical path, which differs under a linked TMPDIR.
	root := filepath.Dir(t.TempDir())
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	c := &sessionAggregates{roots: []string{root, physical}, open: map[int64]map[string]int{}, total: map[string]int{}}
	sessionAggregateRoot.Store(c)
	t.Cleanup(func() {
		sessionAggregateRoot.CompareAndSwap(c, nil)
		sessionAggregateConns.Range(func(id, owner any) bool {
			if owner == c {
				sessionAggregateConns.Delete(id)
			}
			return true
		})
	})
	return c
}

func (c *sessionAggregates) observe(id int64, session string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[id] == nil {
		c.open[id] = map[string]int{}
	}
	c.open[id][session]++
	c.total[session]++
}

func (c *sessionAggregates) finish(id int64, committed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if committed {
		c.commits++
	}
	if committed && len(c.open[id]) > 0 {
		c.committed = append(c.committed, c.open[id])
	}
	delete(c.open, id)
}

// take returns and clears the counts since the previous take.
func (c *sessionAggregates) take() (committed []map[string]int, total map[string]int, conns, commits int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	committed, total, conns, commits = c.committed, c.total, c.conns, c.commits
	c.committed, c.total, c.commits = nil, map[string]int{}, 0
	return committed, total, conns, commits
}

// assertSessionSpansMatchInputs rebuilds every session from its inputs in a
// rolled-back transaction: a skipped or deferred aggregate must leave the
// same stored row a rebuild from scratch would.
func assertSessionSpansMatchInputs(t *testing.T, s *Service) {
	t.Helper()
	ctx := t.Context()
	read := func(tx *sql.Tx) map[string][3]string {
		rows, err := tx.QueryContext(ctx, `SELECT client,session_id,first_at,last_at,started_at FROM usage_sessions`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string][3]string{}
		for rows.Next() {
			var client, session string
			var v [3]string
			if err := rows.Scan(&client, &session, &v[0], &v[1], &v[2]); err != nil {
				t.Fatal(err)
			}
			out[client+"/"+session] = v
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stored := read(tx)
	all := map[string][2]string{}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT client,session_id FROM usage_events UNION SELECT client,session_id FROM usage_sessions`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			t.Fatal(err)
		}
		all[pair[0]+"\x00"+pair[1]] = pair
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rebuildSessions(ctx, tx, all); err != nil {
		t.Fatal(err)
	}
	if rebuilt := read(tx); !maps.Equal(stored, rebuilt) {
		t.Fatalf("stored session spans %v, rebuilt from their inputs %v", stored, rebuilt)
	}
}

// withFinishTxRows lowers the row target of the final settlement for one
// test, so that its split into transactions does not depend on the clock.
// The target is package state: a test that sets it must not call
// t.Parallel, and no test running beside it may scan. A target below one
// would never consume a digest, so the settlement loop would not end.
func withFinishTxRows(t testing.TB, rows int) {
	t.Helper()
	if rows <= 0 {
		t.Fatalf("finishTxRows must be positive, got %d", rows)
	}
	prior := finishTxRows
	finishTxRows = rows
	t.Cleanup(func() { finishTxRows = prior })
}

// fatalRecorder stands in for a test whose helper must stop it. Fatalf
// records the message and ends only the goroutine running the helper.
type fatalRecorder struct {
	testing.TB
	fatal string
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// A target below one would never consume a digest. The helper refuses it
// before it changes the package target.
func TestWithFinishTxRowsRejectsNonPositiveTargets(t *testing.T) {
	prior := finishTxRows
	for _, rows := range []int{0, -1} {
		recorder := &fatalRecorder{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			withFinishTxRows(recorder, rows)
		}()
		<-done
		if recorder.fatal == "" || finishTxRows != prior {
			t.Errorf("target %d: fatal %q, finishTxRows %d (was %d)", rows, recorder.fatal, finishTxRows, prior)
		}
	}
	finishTxRows = prior
}

// historyRollout writes one rollout of a session with the given owner and
// that many native responses, each with its own response ID.
func historyRollout(t *testing.T, s *Service, name, owner string, responses int) {
	t.Helper()
	lines := []string{treeMeta(t, owner, owner, nil), treeContext(t, "own", "own", "gpt-5.4")}
	for i := range responses {
		lines = append(lines, treeUsage(t, owner, owner, "own", "own", fmt.Sprintf("%s-%05d", name, i), "gpt-5.4", treeTokens(1, 0, 1), nil))
	}
	writeSource(t, treePath(s, name), lines...)
}

// TestGuardianSessionAggregatePerTransaction pins how often one round
// aggregates the session of a rollout with many native responses: once in
// its source transaction (after the source's swaps, with its checkpoint) and
// once in the final settlement, however many responses and settlement
// transactions there are, and never twice in one transaction. One aggregate
// per response would count at least as many as the rollout has responses.
func TestGuardianSessionAggregatePerTransaction(t *testing.T) {
	type round struct {
		perTx          []int
		total, commits int
	}
	run := func(t *testing.T, responses, rows int) (scan, rebuild round) {
		ctx := t.Context()
		withFinishTxRows(t, rows)
		counter := countSessionAggregates(t)
		s := codexTreeService(t)
		s.Now = func() time.Time { return pricingTime(treeAt) }
		s.ClientProcesses = nil
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		historyRollout(t, s, "history", treeOther, responses)
		session := "codex\x00" + treeOther
		measure := func(name string, op func() error) round {
			t.Helper()
			counter.take()
			if err := op(); err != nil {
				t.Fatal(err)
			}
			committed, total, conns, commits := counter.take()
			if conns == 0 {
				t.Fatal("no writer connection carries the aggregate counter")
			}
			r := round{total: total[session], commits: commits}
			for _, tx := range committed {
				for key, n := range tx {
					if key != session {
						t.Fatalf("%s aggregated an unrelated session %q", name, key)
					}
					r.perTx = append(r.perTx, n)
				}
			}
			var events, input int
			if err := s.Store.DB.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(input_tokens),0) FROM usage_events`).Scan(&events, &input); err != nil {
				t.Fatal(err)
			}
			if events != responses || input != responses {
				t.Fatalf("%s: events %d input %d, want %d each", name, events, input, responses)
			}
			assertSessionSpansMatchInputs(t, s)
			t.Logf("responses=%d %s: session aggregates %d, per committed transaction %v, commits %d", responses, name, r.total, r.perTx, r.commits)
			return r
		}
		scan = measure("scan", func() error { _, err := s.Scan(ctx); return err })
		rebuild = measure("rebuild", func() error { _, _, err := s.Rebuild(ctx); return err })
		return scan, rebuild
	}
	// Eight rows split the final settlement of 48 responses into several
	// transactions whatever the clock does. Only then does one aggregate per
	// settlement transaction differ from one per round.
	sizes := []struct{ responses, rows int }{{4, 8}, {48, 8}}
	// The scale run splits at the real target.
	if os.Getenv("AGENTDECK_GUARDIAN_SCALE") == "1" {
		sizes = append(sizes, struct{ responses, rows int }{writeTxRows + 8, writeTxRows})
	}
	results := make([][2]round, len(sizes))
	for i, size := range sizes {
		t.Run(fmt.Sprintf("responses_%d", size.responses), func(t *testing.T) {
			results[i][0], results[i][1] = run(t, size.responses, size.rows)
		})
	}
	if t.Failed() {
		return
	}
	for i, size := range sizes {
		n := size.responses
		for j, name := range []string{"scan", "rebuild"} {
			r := results[i][j]
			if r.total == 0 || len(r.perTx) == 0 {
				t.Fatalf("%d responses: %s never committed an aggregate of the session", n, name)
			}
			// The source transaction commits its own aggregate, before its
			// checkpoint; the final settlement adds one more.
			if r.total != 2 || len(r.perTx) != 2 {
				t.Errorf("%d responses: %s aggregated the session %d times in %v transactions, want once in the source transaction and once in the settlement", n, name, r.total, r.perTx)
			}
			if slices.Max(r.perTx) > 1 {
				t.Errorf("%d responses: %s aggregated the session %v times per transaction, want at most 1", n, name, r.perTx)
			}
			if r.total != results[0][j].total {
				t.Errorf("%s aggregates grow with the responses: %d for %d, %d for %d", name, results[0][j].total, sizes[0].responses, r.total, n)
			}
		}
		if n > size.rows && results[i][0].commits <= results[0][0].commits {
			t.Errorf("the scan of %d responses committed %d transactions, of %d responses %d: no split final settlement", n, results[i][0].commits, sizes[0].responses, results[0][0].commits)
		}
	}
}

// TestGuardianSessionRebuildCountsAgainstTransactionRows pins that the one
// aggregate a settlement transaction runs before its commit counts against
// the transaction's row target. Several sessions of 20 events each, a target
// of 30 rows: the first session a transaction settles is priced at 20 rows,
// the second at 40, so no transaction carries a third one. Left unpriced,
// the transaction would take up to 30 digests, from any of the sessions.
func TestGuardianSessionRebuildCountsAgainstTransactionRows(t *testing.T) {
	const sessions, responses, rows = 6, 20, 30
	ctx := t.Context()
	withFinishTxRows(t, rows)
	counter := countSessionAggregates(t)
	s := codexTreeService(t)
	s.Now = func() time.Time { return pricingTime(treeAt) }
	s.ClientProcesses = nil
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	owners := make([]string, sessions)
	for i := range owners {
		owners[i] = fmt.Sprintf("8199b283-4635-4e6a-acb0-be35e3af%04x", 0x3000+i)
		historyRollout(t, s, fmt.Sprintf("history-%d", i), owners[i], responses)
	}
	for _, name := range []string{"scan", "rebuild"} {
		counter.take()
		var err error
		if name == "scan" {
			_, err = s.Scan(ctx)
		} else {
			_, _, err = s.Rebuild(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		committed, total, conns, _ := counter.take()
		if conns == 0 {
			t.Fatal("no writer connection carries the aggregate counter")
		}
		var events int
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM usage_events`).Scan(&events); err != nil {
			t.Fatal(err)
		}
		if events != sessions*responses {
			t.Fatalf("%s: %d events, want %d", name, events, sessions*responses)
		}
		assertSessionSpansMatchInputs(t, s)
		widest := 0
		for _, tx := range committed {
			widest = max(widest, len(tx))
			for key, n := range tx {
				if n != 1 {
					t.Errorf("%s: a transaction aggregated %q %d times, want once", name, key, n)
				}
			}
		}
		for _, owner := range owners {
			if n := total["codex\x00"+owner]; n != 2 {
				t.Errorf("%s: %s aggregated %d times in all, want 2 (source transaction and settlement)", name, owner, n)
			}
		}
		t.Logf("%s: %d committed transactions with aggregates, at most %d sessions in one", name, len(committed), widest)
		if widest > 2 {
			t.Errorf("%s: a transaction aggregated %d sessions of %d events at a target of %d rows", name, widest, responses, rows)
		}
	}
}
