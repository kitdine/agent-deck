package session

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func writeRereadFixture(t *testing.T, path, id string, texts ...string) {
	t.Helper()
	lines := []string{fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"source":"cli"}}`, id)}
	for _, text := range texts {
		lines = append(lines, fmt.Sprintf(`{"type":"visible_user_prompt","timestamp":"2026-11-12T03:00:00Z","payload":{"text":%q}}`, text))
	}
	writeSessionSource(t, path, lines...)
}

func openRereadFixture(t *testing.T, home, state string, count int) *store.Store {
	t.Helper()
	for i := range count {
		id := fmt.Sprintf("session-%02d", i)
		writeRereadFixture(t, filepath.Join(home, ".codex", "sessions", id+".jsonl"), id, "before "+id)
	}
	index, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	if _, err := Scan(t.Context(), index.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err = index.DB.Exec("UPDATE session_sources SET parser_version=?", CodexTreeParserVersion-1); err != nil {
		t.Fatal(err)
	}
	return index
}

type rereadStatements struct {
	mu                  sync.Mutex
	plans, byPath, byID int
	queries             []string
}

func (s *rereadStatements) observe(query string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, query)
	switch {
	case strings.Contains(query, "SELECT rowid") && strings.Contains(query, "FROM session_documents"):
		s.plans++
	case strings.Contains(query, "DELETE FROM session_documents WHERE rowid"):
		s.byID++
	case strings.Contains(query, "DELETE FROM session_documents"):
		s.byPath++
	}
}

type rereadStatementConnector struct {
	sessionBusyConnector
	statements *rereadStatements
}

func (c rereadStatementConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.sessionBusyConnector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return rereadStatementConn{conn.(sessionBusyConn), c.statements}, nil
}

type rereadStatementConn struct {
	sessionBusyConn
	statements *rereadStatements
}

func (c rereadStatementConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.statements.observe(query)
	return c.sessionBusyConn.QueryContext(ctx, query, args)
}

func (c rereadStatementConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.statements.observe(query)
	return c.sessionBusyConn.ExecContext(ctx, query, args)
}

func openRereadStatementProbe(t *testing.T, db *sql.DB, state string, statements *rereadStatements) *sql.DB {
	t.Helper()
	probe := sql.OpenDB(rereadStatementConnector{
		sessionBusyConnector: sessionBusyConnector{
			driver: db.Driver(),
			dsn:    filepath.Join(state, "sessions.sqlite3") + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)",
			onBusy: func() {},
		},
		statements: statements,
	})
	t.Cleanup(func() { probe.Close() })
	return probe
}

func assertRereadParity(t *testing.T, got, want *sql.DB) {
	t.Helper()
	for _, query := range []string{
		"SELECT * FROM session_documents ORDER BY source_path,client,session_id,rowid",
		"SELECT * FROM session_metadata ORDER BY source_path,client,session_id",
		`SELECT source_path,identity,cursor,partial_line,size,modified_at,changed_at,prefix_hash,tail_hash,
priority,parser_version,parser_context,antigravity_proof FROM session_sources ORDER BY source_path`,
		"SELECT revision FROM serving_generation",
	} {
		actual, expected := snapshotSessionRows(t, got, query), snapshotSessionRows(t, want, query)
		if !slices.Equal(actual, expected) {
			t.Fatalf("%s: %s", query, firstDifference(actual, expected))
		}
	}
}

func TestSessionRereadBoundsFullTableScans(t *testing.T) {
	for _, count := range []int{1, 2, 12, 48} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			fastState := filepath.Join(root, "fast")
			fast := openRereadFixture(t, home, fastState, count)
			// Populate the reference from the same physical source generation.
			slow := openRereadFixture(t, home, filepath.Join(root, "slow"), count)
			slow.DB.SetMaxOpenConns(1)
			var statements rereadStatements
			probe := openRereadStatementProbe(t, fast.DB, fastState, &statements)
			if _, err := Scan(t.Context(), probe, home); err != nil {
				t.Fatal(err)
			}
			plans, byPath, byID := 0, count, 0
			if count > 2 {
				plans, byPath, byID = 1, 2, count-2
			}
			if statements.plans != plans || statements.byPath != byPath || statements.byID != byID {
				t.Fatalf("SQL operations = %d plan traversals, %d path deletes, %d rowid deletes; want %d, %d, %d",
					statements.plans, statements.byPath, statements.byID, plans, byPath, byID)
			}
			if _, err := Scan(t.Context(), slow.DB, home); err != nil {
				t.Fatal(err)
			}
			assertRereadParity(t, fast.DB, slow.DB)
		})
	}
}

type rereadProgress func(ScanProgress)

func (rereadProgress) Start()                  {}
func (rereadProgress) Stop()                   {}
func (p rereadProgress) Update(s ScanProgress) { p(s) }

func TestSessionRereadResamplesAfterTelemetryWrites(t *testing.T) {
	batch := continueSessionBatch
	continueSessionBatch = func(time.Time, bool) bool { return false }
	t.Cleanup(func() { continueSessionBatch = batch })
	const count = 48
	for _, tc := range []struct {
		name          string
		commit        func(int) bool
		plans, byPath int
	}{
		{"once", func(n int) bool { return n == 4 }, 2, 4},
		{"every_four", func(n int) bool { return n%4 == 0 }, 12, 24},
		{"every_source", func(int) bool { return true }, 16, 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home, fastState := filepath.Join(root, "home"), filepath.Join(root, "fast")
			fast := openRereadFixture(t, home, fastState, count)
			slow := openRereadFixture(t, home, filepath.Join(root, "slow"), count)
			slow.DB.SetMaxOpenConns(1)
			var statements rereadStatements
			probe := openRereadStatementProbe(t, fast.DB, fastState, &statements)
			for _, pair := range [][2]*sql.DB{{probe, fast.DB}, {slow.DB, slow.DB}} {
				var last int
				progress := rereadProgress(func(p ScanProgress) {
					n := p.Processed
					if n == 0 || n == last || n == count || !tc.commit(n) {
						return
					}
					last = n
					err := ProjectTelemetrySessions(t.Context(), pair[1], []TelemetrySession{
						{Client: "codex", SessionID: "telemetry", Model: fmt.Sprint(n)},
					})
					if err != nil {
						t.Fatal(err)
					}
				})
				if _, err := ScanWithOptions(t.Context(), pair[0], home, ScanOptions{Progress: progress}); err != nil {
					t.Fatal(err)
				}
			}
			if traversals := statements.plans + statements.byPath; traversals > count {
				t.Fatalf("%d traversals for %d rewritten sources", traversals, count)
			}
			if statements.plans != tc.plans || statements.byPath != tc.byPath || statements.byID != count-tc.byPath {
				t.Fatalf("%d samples, %d path deletes and %d rowid deletes; want %d, %d and %d",
					statements.plans, statements.byPath, statements.byID, tc.plans, tc.byPath, count-tc.byPath)
			}
			assertRereadParity(t, fast.DB, slow.DB)
		})
	}
}

func prepareReread(t *testing.T, w *sessionWriter, path string) *preparedUpdate {
	t.Helper()
	sources, err := sessionSources(w.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range sources {
		if src.path != path {
			continue
		}
		update, changed, err := prepareSourceUpdate(w.ctx, w.db, src, nil)
		if err != nil || !changed {
			t.Fatalf("prepare changed=%v err=%v", changed, err)
		}
		return &preparedUpdate{src: src, update: update, changed: true}
	}
	t.Fatal("fixture source was not discovered")
	return nil
}

func newRereadWriter(t *testing.T, rowLimit int, additionalPaths ...string) (*sessionWriter, string, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	index := openRereadFixture(t, home, filepath.Join(root, "state"), 2)
	old := filepath.Join(home, ".codex", "sessions", "session-00.jsonl")
	other := filepath.Join(home, ".codex", "sessions", "session-01.jsonl")
	paths := []source{{path: old}, {path: other}}
	for _, path := range additionalPaths {
		paths = append(paths, source{path: filepath.Join(home, path)})
	}
	w := &sessionWriter{ctx: t.Context(), db: index.DB, home: home}
	w.rereads = capturedRereadFixture(w.ctx, w.db, paths, rowLimit)
	t.Cleanup(func() {
		w.abort()
		w.rereads.close()
	})
	return w, old, other
}

// Seed a plan before the writer starts so a test can invalidate it at a
// deterministic point, without depending on the ordered scan's thresholds.
func capturedRereadFixture(ctx context.Context, db *sql.DB, paths []source, limit int) *sessionRereadPlan {
	p := &sessionRereadPlan{rowLimit: limit}
	p.arm(ctx, db, paths)
	if p.conn != nil {
		p.sample(ctx, p.conn, sourceUpdate{path: paths[0].path, writeState: true})
	}
	return p
}

func (w *sessionWriter) testReread(t *testing.T, path string) {
	t.Helper()
	if _, err := w.write(prepareReread(t, w, path), false); err != nil {
		t.Fatal(err)
	}
}

func assertRereadDocuments(t *testing.T, db sessionExecutor, path string, want ...string) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT text FROM session_documents WHERE source_path=? ORDER BY rowid", path)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		got = append(got, text)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("documents = %q, want %q", got, want)
	}
}

func TestSessionRereadExternalWriteAndRowIDReuse(t *testing.T) {
	w, path, other := newRereadWriter(t, 100)
	if w.rereads == nil || len(w.rereads.rows[path]) != 1 {
		t.Fatal("expected a captured rowid")
	}
	// Another physical connection bypasses serving revisions. It takes the
	// captured rowid for a different source, then adds an unplanned document.
	tx, err := w.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	id := w.rereads.rows[path][0]
	if _, err = tx.Exec("DELETE FROM session_documents WHERE rowid=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO session_documents(rowid,source_path,client,session_id,event_at,kind,text)
VALUES(?,?,'codex','session-01','','user','reused rowid'),
(?,?, 'codex','session-00','','user','unplanned old document')`, id, other, id+100, path); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	writeRereadFixture(t, path, "session-00", "replacement")
	w.testReread(t, path)
	assertRereadDocuments(t, w.db, path, "replacement")
	assertRereadDocuments(t, w.db, other, "reused rowid", "before session-01")
}

func TestSessionRereadDeleteConstrainsSourcePath(t *testing.T) {
	w, path, other := newRereadWriter(t, 100)
	if w.rereads == nil || len(w.rereads.rows[other]) != 1 {
		t.Fatal("expected another source's rowid")
	}
	tx, err := w.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Exercise the last line of defense even with a misplaced candidate.
	if err := deleteSourceWithRows(t.Context(), tx, path, w.rereads.rows[other]); err != nil {
		t.Fatal(err)
	}
	assertRereadDocuments(t, tx, other, "before session-01")
}

func TestSessionRereadMoveAndRepeatedSource(t *testing.T) {
	const movedPath = ".codex/archived_sessions/moved.jsonl"
	w, path, other := newRereadWriter(t, 100, movedPath)
	if w.rereads == nil {
		t.Fatal("expected a live plan")
	}
	moved := filepath.Join(w.home, movedPath)
	if err := os.MkdirAll(filepath.Dir(moved), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	p := prepareReread(t, w, moved)
	if p.update.movedFrom != path {
		t.Fatal("fixture did not prepare a source move")
	}
	if _, err := w.write(p, false); err != nil {
		t.Fatal(err)
	}
	if _, found := w.rereads.rows[path]; found {
		t.Fatal("move left the old path in the plan")
	}
	if _, found := w.rereads.rows[moved]; found {
		t.Fatal("move left the new path in the plan")
	}
	if _, found := w.rereads.rows[other]; !found {
		t.Fatal("move invalidated an unrelated path")
	}
	assertRereadDocuments(t, w.db, path)
	assertRereadDocuments(t, w.db, moved, "before session-00")

	writeRereadFixture(t, moved, "session-00", "replacement has one", "replacement has two")
	w.testReread(t, moved)
	assertRereadDocuments(t, w.db, moved, "replacement has one", "replacement has two")
	writeRereadFixture(t, moved, "session-00", "final replacement")
	w.testReread(t, moved)
	assertRereadDocuments(t, w.db, moved, "final replacement")
	assertRereadDocuments(t, w.db, other, "before session-01")
}

func TestSessionRereadRepeatConsumesOrdinarySourceRows(t *testing.T) {
	w, path, other := newRereadWriter(t, 100)
	if len(w.rereads.rows[path]) != 1 {
		t.Fatal("fixture needs one planned document")
	}
	writeRereadFixture(t, path, "session-00", "replacement has one", "replacement has two")
	w.testReread(t, path)
	assertRereadDocuments(t, w.db, path, "replacement has one", "replacement has two")
	writeRereadFixture(t, path, "session-00", "final replacement")
	w.testReread(t, path)
	assertRereadDocuments(t, w.db, path, "final replacement")
	assertRereadDocuments(t, w.db, other, "before session-01")
}

func TestSessionRereadRollbackAndRetry(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run(fmt.Sprintf("abort=%t", abort), func(t *testing.T) {
			w, path, other := newRereadWriter(t, 100)
			// Re-capture after installing a trigger that fails the write
			// after the old FTS documents have already been deleted.
			w.rereads.close()
			if _, err := w.db.Exec(`CREATE TRIGGER reread_reject BEFORE INSERT ON session_metadata
WHEN NEW.session_id='rejected' BEGIN SELECT RAISE(ABORT,'fixture rejects metadata'); END`); err != nil {
				t.Fatal(err)
			}
			w.rereads = capturedRereadFixture(t.Context(), w.db, []source{{path: path}, {path: other}}, 100)
			if w.rereads.rows == nil {
				t.Fatal("expected a live plan")
			}
			writeRereadFixture(t, path, "rejected", "failed replacement")
			if _, err := w.write(prepareReread(t, w, path), false); err == nil || !strings.Contains(err.Error(), "fixture rejects metadata") {
				t.Fatalf("write returned %v", err)
			}
			assertRereadDocuments(t, w.tx, path, "before session-00")
			if abort {
				w.abort()
			} else if err := w.commit(); err != nil {
				t.Fatal(err)
			}
			writeRereadFixture(t, path, "session-00", "accepted replacement")
			w.testReread(t, path)
			assertRereadDocuments(t, w.db, path, "accepted replacement")
			assertRereadDocuments(t, w.db, other, "before session-01")
		})
	}
}

func TestSessionRereadMemoryLimitFallsBack(t *testing.T) {
	const count = 8
	root := t.TempDir()
	home, state := filepath.Join(root, "home"), filepath.Join(root, "state")
	index := openRereadFixture(t, home, state, count)
	var statements rereadStatements
	probe := openRereadStatementProbe(t, index.DB, state, &statements)
	w := &sessionWriter{ctx: t.Context(), db: probe, home: home, rereads: &sessionRereadPlan{rowLimit: 1}}
	defer w.rereads.close()
	defer w.abort()
	paths, err := sessionSources(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, src := range paths {
		p := prepareReread(t, w, src.path)
		if err := w.armRereads(p.update, paths[i:]); err != nil {
			t.Fatal(err)
		}
		if _, err := w.write(p, false); err != nil {
			t.Fatal(err)
		}
		id := strings.TrimSuffix(filepath.Base(src.path), ".jsonl")
		assertRereadDocuments(t, probe, src.path, "before "+id)
	}
	if !w.rereads.disabled || statements.plans != 1 || statements.byPath != count || statements.byID != 0 {
		t.Fatalf("capacity fallback: disabled=%t, %d samples, %d path deletes, %d rowid deletes",
			w.rereads.disabled, statements.plans, statements.byPath, statements.byID)
	}
}

func TestSessionRereadLostConnectionFallsBack(t *testing.T) {
	w, path, other := newRereadWriter(t, 100)
	if w.rereads == nil {
		t.Fatal("expected a live plan")
	}
	if err := w.rereads.conn.Close(); err != nil {
		t.Fatal(err)
	}
	writeRereadFixture(t, path, "session-00", "replacement on a new connection")
	w.testReread(t, path)
	assertRereadDocuments(t, w.db, path, "replacement on a new connection")
	assertRereadDocuments(t, w.db, other, "before session-01")
}

type interruptReread struct{ cancel context.CancelFunc }

func (interruptReread) Start() {}
func (interruptReread) Stop()  {}
func (p interruptReread) Update(progress ScanProgress) {
	if progress.Processed == 4 {
		p.cancel()
	}
}

func TestSessionRereadResumesAfterCommittedPrefix(t *testing.T) {
	root := t.TempDir()
	home, state := filepath.Join(root, "home"), filepath.Join(root, "resumed")
	continueBatch := continueSessionBatch
	continueSessionBatch = func(time.Time, bool) bool { return false }
	t.Cleanup(func() { continueSessionBatch = continueBatch })
	reference := openRereadFixture(t, home, filepath.Join(root, "reference"), 12)
	reference.DB.SetMaxOpenConns(1)
	index := openRereadFixture(t, home, state, 12)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{Progress: interruptReread{cancel}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted scan = %v, want context cancellation", err)
	}
	var current int
	err := index.DB.QueryRow("SELECT count(*) FROM session_sources WHERE parser_version=?", CodexTreeParserVersion).Scan(&current)
	if err != nil || current != 4 {
		t.Fatalf("committed current checkpoints = %d, want 4: %v", current, err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := Scan(t.Context(), reopened.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(t.Context(), reference.DB, home); err != nil {
		t.Fatal(err)
	}
	assertRereadParity(t, reopened.DB, reference.DB)
}
