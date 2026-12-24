package scanruntime

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

const openCodeScanSchema = `
CREATE TABLE project (id TEXT PRIMARY KEY, name TEXT, worktree TEXT);
CREATE TABLE session_v2 (
	id TEXT PRIMARY KEY, project_id TEXT REFERENCES project(id) ON DELETE CASCADE,
	time_created INTEGER, fork_session_id TEXT, fork_boundary TEXT,
	tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER,
	tokens_cache_read INTEGER, tokens_cache_write INTEGER, title TEXT, time_updated INTEGER
);
CREATE TABLE session_message (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES session_v2(id) ON DELETE CASCADE,
	time_created INTEGER, seq INTEGER, type TEXT, data TEXT, time_updated INTEGER, UNIQUE(session_id,seq)
);`

// openCodeLedgerDouble stands in for the usage domain's database-source writer.
// It uses the core database, so its rows live and die with the transaction and
// survive a restart. Cursors use the real source rows.
type openCodeLedgerDouble struct {
	core *store.Store
	// before runs ahead of each write; an error fails it.
	before func(operation, key string) error
	writes int
	facts  int
}

const openCodeLedgerSchema = `CREATE TABLE IF NOT EXISTS test_opencode_facts(
	key TEXT PRIMARY KEY, source TEXT NOT NULL, revision TEXT NOT NULL, provider TEXT, model TEXT, at INTEGER,
	input INTEGER, output INTEGER, reasoning INTEGER, cache_read INTEGER, cache_write INTEGER);
	CREATE TABLE IF NOT EXISTS test_opencode_sessions(
	source TEXT PRIMARY KEY, project TEXT, label TEXT, at INTEGER, current TEXT)`

func (l *openCodeLedgerDouble) hook(operation, key string) error {
	if l.before == nil {
		return nil
	}
	return l.before(operation, key)
}

func (l *openCodeLedgerDouble) Members(ctx context.Context, lineage string) (map[string]openCodeCommittedMember, error) {
	rows, err := l.core.DB.QueryContext(ctx, `SELECT path,adapter_cursor,changed_at<0 FROM usage_source_files WHERE client='opencode' AND identity=?`, lineage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := map[string]openCodeCommittedMember{}
	for rows.Next() {
		var key string
		var member openCodeCommittedMember
		if err := rows.Scan(&key, &member.Cursor, &member.Absent); err != nil {
			return nil, err
		}
		members[key] = member
	}
	return members, rows.Err()
}

func (l *openCodeLedgerDouble) FactRevision(ctx context.Context, tx *sql.Tx, key string) (counted string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM test_opencode_facts WHERE key=?),'')`, key).Scan(&counted)
	return counted, err
}

func (l *openCodeLedgerDouble) SessionOwner(ctx context.Context, tx *sql.Tx, key string) (owner openCodeOwner, err error) {
	err = tx.QueryRowContext(ctx, `SELECT coalesce(max(project),''),coalesce(max(label),''),coalesce(max(at),0) FROM test_opencode_sessions WHERE source=?`, key).
		Scan(&owner.ProjectID, &owner.ProjectLabel, &owner.At)
	return owner, err
}

func (l *openCodeLedgerDouble) WriteMember(ctx context.Context, tx *sql.Tx, write openCodeMemberWrite) error {
	if err := l.hook("write", write.Mark.Key.Stored); err != nil {
		return err
	}
	l.writes++
	for _, fact := range write.Facts {
		l.facts++
		message, tokens := fact.Message, fact.Message.Tokens
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO test_opencode_facts VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			fact.Key, write.Mark.Key.Stored, fact.Revision.String(), message.Model.ProviderID, message.Model.ModelID, message.At.UnixMilli(),
			tokens.Input.Value, tokens.Output.Value, tokens.Reasoning.Value, tokens.CacheRead.Value, tokens.CacheWrite.Value); err != nil {
			return err
		}
	}
	for _, fact := range write.Confirmed {
		if _, err := tx.ExecContext(ctx, `UPDATE test_opencode_facts SET revision=? WHERE key=?`, fact.Revision.String(), fact.Key); err != nil {
			return err
		}
	}
	if owner := write.Owner; owner != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO test_opencode_sessions VALUES(?,?,?,?,'')
			ON CONFLICT(source) DO UPDATE SET project=excluded.project,label=excluded.label,at=excluded.at`,
			write.Mark.Key.Stored, owner.ProjectID, owner.ProjectLabel, owner.At); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE test_opencode_sessions SET current=? WHERE source=?`, write.Records.ProjectID, write.Mark.Key.Stored); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind,format_id,parser_version,adapter_cursor)
		VALUES(?,?,-1,-1,'',?,'opencode','db-session',?,?,?)
		ON CONFLICT(path) DO UPDATE SET adapter_cursor=excluded.adapter_cursor,changed_at=0`,
		write.Mark.Key.Stored, write.Mark.Lineage, write.Records.SessionID, write.FormatID, write.FormatRevision, write.Cursor)
	return err
}

func (l *openCodeLedgerDouble) MarkAbsent(ctx context.Context, tx *sql.Tx, keys []string) error {
	for _, key := range keys {
		if err := l.hook("absent", key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_source_files SET changed_at=-1 WHERE path=?`, key); err != nil {
			return err
		}
	}
	return nil
}

// openCodeScanFixture is one synthetic HOME with its state root.
type openCodeScanFixture struct {
	t          *testing.T
	home, root string
	core       *store.Store
	ledger     *openCodeLedgerDouble
	scanner    *openCodeScanner
	rounds     int
	clock      int
}

func newOpenCodeScanFixture(t *testing.T) *openCodeScanFixture {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("OpenCode object continuity requires macOS birth times")
	}
	f := &openCodeScanFixture{t: t, home: t.TempDir(), root: filepath.Join(t.TempDir(), "state"), clock: 10_000}
	t.Setenv("HOME", f.home)
	f.open()
	t.Cleanup(func() { f.scanner.Close(); f.core.Close() })
	return f
}

func (f *openCodeScanFixture) open() {
	f.t.Helper()
	core, err := store.Open(f.t.Context(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	f.core, f.ledger = core, &openCodeLedgerDouble{core: core}
	f.exec(core.DB, openCodeLedgerSchema)
	if f.scanner, err = newOpenCodeScanner(core, f.ledger, f.root, f.home); err != nil {
		f.t.Fatal(err)
	}
}

// restart opens everything again. Nothing but the state root survives.
func (f *openCodeScanFixture) restart() {
	f.t.Helper()
	f.scanner.Close()
	if err := f.core.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
}

func (f *openCodeScanFixture) exec(db *sql.DB, query string, args ...any) {
	f.t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *openCodeScanFixture) path() string {
	return filepath.Join(f.home, ".local", "share", "opencode", "opencode.db")
}

func (f *openCodeScanFixture) connect(wal bool) *sql.DB {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.path()), 0o700); err != nil {
		f.t.Fatal(err)
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: f.path(), RawQuery: "_pragma=foreign_keys(ON)"}).String())
	if err != nil {
		f.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	f.t.Cleanup(func() { db.Close() })
	if wal {
		f.exec(db, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0")
	}
	return db
}

func (f *openCodeScanFixture) create(wal bool) *sql.DB {
	f.t.Helper()
	db := f.connect(wal)
	f.exec(db, openCodeScanSchema)
	return db
}

func (f *openCodeScanFixture) session(db *sql.DB, id string, created int) {
	f.t.Helper()
	f.exec(db, "INSERT OR IGNORE INTO project VALUES ('p', 'Project', '/private/source')")
	f.exec(db, `INSERT INTO session_v2(id,project_id,time_created,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write,title,time_updated)
		VALUES (?,'p',?,0,0,0,0,0,'private title',?)`, id, created, created)
}

func (f *openCodeScanFixture) message(db *sql.DB, session, id string, seq, created, tokens int) {
	f.t.Helper()
	f.exec(db, "INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data) VALUES (?,?,?,?,?,'assistant',?)", id, session, created, created, seq,
		fmt.Sprintf(`{"time":{"created":%d,"completed":%d},"model":{"providerID":"provider","id":"model"},"finish":"stop",
		"tokens":{"input":%d,"output":2,"reasoning":0,"cache":{"read":0,"write":0}}}`, created, created+1, tokens))
}

// setTokens corrects a message now, later than everything written before.
func (f *openCodeScanFixture) setTokens(db *sql.DB, id string, tokens int) {
	f.t.Helper()
	f.clock++
	f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',?),time_updated=? WHERE id=?`, tokens, f.clock, id)
}

func (f *openCodeScanFixture) prepare() *openCodeRound {
	f.t.Helper()
	round, err := f.scanner.prepare(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(round.Close)
	return round
}

func (f *openCodeScanFixture) accept(round *openCodeRound, extra ...store.InventorySource) string {
	f.t.Helper()
	f.rounds++
	id := fmt.Sprintf("round-%d-%s", f.rounds, strings.TrimPrefix(filepath.Base(f.home), "0"))
	generation, err := f.core.DerivedSnapshotGeneration(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	if err := round.accept(f.t.Context(), id, generation.Epoch, extra, time.Now()); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// scan runs a round that must commit, and finishes its inventory as state.
func (f *openCodeScanFixture) scan(state string) openCodeResult {
	f.t.Helper()
	round := f.prepare()
	id := f.accept(round)
	result, err := round.commit(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.finish(id, state)
	return result
}

func (f *openCodeScanFixture) finish(id, state string) {
	f.t.Helper()
	err := f.core.FinishInventory(f.t.Context(), id, "complete")
	if state == "complete" && err != nil || state != "complete" && !errors.Is(err, store.ErrCoverageIncomplete) {
		f.t.Fatalf("finish as %s: %v", state, err)
	}
	if state != "complete" {
		if err := f.core.FinishInventory(f.t.Context(), id, "partial"); err != nil {
			f.t.Fatal(err)
		}
	}
	coverage, err := f.core.ReadSourceCoverage(f.t.Context())
	if err != nil || coverage.State != state {
		f.t.Fatalf("coverage read back as %+v, %v, want %s", coverage, err, state)
	}
}

// wantResult compares everything but the reason of a failure.
func (f *openCodeScanFixture) wantResult(got, want openCodeResult) {
	f.t.Helper()
	got.Reason = nil
	if got != want {
		f.t.Fatalf("round result %+v, want %+v", got, want)
	}
}

func (f *openCodeScanFixture) query(query string, args ...any) string {
	f.t.Helper()
	var value sql.NullString
	if err := f.core.DB.QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return value.String
}

// wantLedger checks the number of facts and their total input.
func (f *openCodeScanFixture) wantLedger(facts, tokens int) {
	f.t.Helper()
	if got, want := f.query(`SELECT count(*)||'/'||total(input) FROM test_opencode_facts`), fmt.Sprintf("%d/%d.0", facts, tokens); got != want {
		f.t.Fatalf("ledger holds %s, want %s", got, want)
	}
}

// ledgerState is everything a rejected round must leave alone.
func (f *openCodeScanFixture) ledgerState() string {
	f.t.Helper()
	return f.query(`SELECT coalesce((SELECT group_concat(key||source||revision||provider||model||at||concat_ws('/',input,output,reasoning,cache_read,cache_write))
			FROM (SELECT * FROM test_opencode_facts ORDER BY key)),'')||'|'||
		coalesce((SELECT group_concat(source||project||at||current) FROM (SELECT * FROM test_opencode_sessions ORDER BY source)),'')||'|'||
		coalesce((SELECT group_concat(path||adapter_cursor||changed_at) FROM (SELECT * FROM usage_source_files ORDER BY path)),'')||'|'||
		coalesce((SELECT group_concat(lineage||hex(object_proof)||hex(adapter_proof)) FROM (SELECT * FROM logical_container_lineages ORDER BY lineage)),'')`)
}

func (f *openCodeScanFixture) availability() string {
	f.t.Helper()
	return f.query(`SELECT coalesce((SELECT availability||'/'||coverage_members||'/'||(observed_at<>'') FROM logical_container_registrations),'unregistered')`)
}

func (f *openCodeScanFixture) absentKeys() string {
	f.t.Helper()
	return f.query(`SELECT coalesce(group_concat(session_id),'') FROM (SELECT session_id FROM usage_source_files WHERE changed_at<0 ORDER BY session_id)`)
}

func (f *openCodeScanFixture) move(from, to string) {
	f.t.Helper()
	if err := os.Rename(from, to); err != nil {
		f.t.Fatal(err)
	}
}

func (f *openCodeScanFixture) copyDatabase() []byte {
	f.t.Helper()
	data, err := os.ReadFile(f.path())
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

// copyFile puts a copy of a saved database at the standard location, as a new
// file.
func (f *openCodeScanFixture) copyFile(saved string) {
	f.t.Helper()
	data, err := os.ReadFile(saved)
	if err != nil {
		f.t.Fatal(err)
	}
	f.writeDatabase(data)
}

func (f *openCodeScanFixture) writeDatabase(data []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.path(), data, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestOpenCodeScanMissingSourceIsNotRegistered(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	f.wantResult(f.scan("complete"), openCodeResult{})
	if got := f.availability(); got != "unregistered" {
		t.Fatalf("a home without OpenCode was registered: %s", got)
	}
}

func TestOpenCodeScanUnavailableSourceKeepsCommittedGeneration(t *testing.T) {
	for _, test := range []struct {
		name    string
		failure store.ContainerFailureKind
		reason  error
		damage  func(f *openCodeScanFixture)
	}{
		{"missing", store.ContainerMissing, ingest.ErrOpenCodeMissing, func(*openCodeScanFixture) {}},
		{"garbage", store.ContainerUnreadable, ingest.ErrOpenCodeUnavailable, func(f *openCodeScanFixture) {
			f.writeDatabase([]byte(strings.Repeat("not a database ", 1000)))
		}},
		{"oldLayout", store.ContainerUnreadable, ingest.ErrOpenCodeUnsupportedSchema, func(f *openCodeScanFixture) {
			db := f.connect(false)
			f.exec(db, "CREATE TABLE session (id TEXT PRIMARY KEY)")
			db.Close()
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			f.session(db, "s", 1)
			f.message(db, "s", "m", 1, 2, 10)
			db.Close()
			f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1})
			before := f.ledgerState()

			saved := filepath.Join(t.TempDir(), "saved.db")
			f.move(f.path(), saved)
			test.damage(f)
			result := f.scan("partial")
			if !errors.Is(result.Reason, test.reason) {
				t.Fatalf("reason %v, want %v", result.Reason, test.reason)
			}
			f.wantResult(result, openCodeResult{Failure: test.failure})
			if got := f.ledgerState(); got != before {
				t.Fatalf("an unavailable source changed the ledger:\n%s\n%s", before, got)
			}
			if got, want := f.availability(), string(test.failure)+"/1/1"; got != want {
				t.Fatalf("availability %s, want %s", got, want)
			}
			f.restart()
			_ = os.Remove(f.path())
			f.move(saved, f.path())
			f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
			f.wantLedger(1, 10)
			if got := f.availability(); got != "available/1/1" {
				t.Fatalf("availability after the source returned: %s", got)
			}
		})
	}
}

func TestOpenCodeScanUnreadableSourceIsNotRegistered(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	db.Close()
	f.writeDatabase([]byte(strings.Repeat("not a database ", 1000)))
	// It is there and could not be read, so the round is not complete either.
	f.wantResult(f.scan("partial"), openCodeResult{Failure: store.ContainerUnreadable})
	if got := f.availability(); got != "unregistered" {
		t.Fatalf("an unreadable file was registered: %s", got)
	}
}

func TestOpenCodeScanAdmitsUnfinishedFirstSession(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	f.exec(db, `UPDATE session_message SET data=json_remove(data,'$.time.completed')`)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1})
	f.wantLedger(0, 0)
	f.restart()
	f.exec(db, `UPDATE session_message SET data=json_set(data,'$.time.completed',3)`)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1})
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
	f.wantLedger(1, 10)
	if got := f.query(`SELECT count(*) FROM logical_container_lineages`); got != "1" {
		t.Fatalf("one database has %s lineages", got)
	}
}

func TestOpenCodeScanForkKeepsFactsWithoutItsParent(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "parent", 1)
	f.message(db, "parent", "boundary", 1, 2, 10)
	f.session(db, "child", 5)
	f.exec(db, `UPDATE session_v2 SET fork_session_id='parent',fork_boundary='{"type":"through","messageID":"boundary"}' WHERE id='child'`)
	f.message(db, "child", "boundary_1", 1, 2, 10)
	f.message(db, "child", "new", 2, 6, 3)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 2, Written: 2, New: 2})
	f.wantLedger(2, 13)
	// The boundary can no longer be resolved. What was counted stays, and the
	// child's later message waits instead of being guessed.
	f.exec(db, "DELETE FROM session_v2 WHERE id='parent'")
	f.message(db, "child", "later", 3, 7, 4)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, Absent: 1})
	f.wantLedger(2, 13)
}

func TestOpenCodeScanAbsentSessionKeepsItsFacts(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	for i, id := range []string{"gone", "keep"} {
		f.session(db, id, i+1)
		f.message(db, id, "m-"+id, 1, i+3, 10*(i+1))
	}
	f.wantResult(f.scan("complete"), openCodeResult{Members: 2, Written: 2, New: 2})
	f.exec(db, "DELETE FROM session_v2 WHERE id='gone'")
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1, Absent: 1})
	f.wantLedger(2, 30)
	if got := f.absentKeys(); got != "gone" {
		t.Fatalf("absent sessions %q", got)
	}
	// The absent session is no member of the round that found it gone.
	if got := f.query(`SELECT count(*) FROM source_domain_checkpoints c JOIN domain_coverage_heads h USING(inventory_id)`); got != "1" {
		t.Fatalf("%s checkpoints in the round without the session", got)
	}
	// Later rounds do not report it again.
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})

	f.restart()
	f.session(db, "gone", 1)
	f.message(db, "gone", "m-gone", 1, 3, 10)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 2, Unchanged: 1, Written: 1})
	f.wantLedger(2, 30)
	if f.ledger.facts != 0 || f.absentKeys() != "" {
		t.Fatalf("restored session wrote %d facts, absent %q", f.ledger.facts, f.absentKeys())
	}
}

func TestOpenCodeScanDeletedOrBrokenMessageKeepsItsFact(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	for i, id := range []string{"deleted", "broken", "kept"} {
		f.message(db, "s", id, i+1, i+2, 10)
	}
	f.scan("complete")
	f.exec(db, "DELETE FROM session_message WHERE id='deleted'")
	f.exec(db, `UPDATE session_message SET data=json_remove(data,'$.tokens') WHERE id='broken'`)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1})
	f.wantLedger(3, 30)
}

func TestOpenCodeScanCorrectionReplacesOneContribution(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 100)
	f.message(db, "s", "other", 2, 3, 7)
	f.scan("complete")
	f.setTokens(db, "m", 90)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, Corrected: 1})
	f.wantLedger(2, 97)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
}

func TestOpenCodeScanCancelledOrFailedCommitKeepsCursor(t *testing.T) {
	failed := errors.New("injected write failure")
	for _, test := range []struct {
		name, operation string
		cancel          bool
	}{{"failMember", "write", false}, {"cancelMember", "write", true}, {"failAbsence", "absent", false}, {"cancelAbsence", "absent", true}} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			for i, id := range []string{"a", "b", "gone"} {
				f.session(db, id, i+1)
				f.message(db, id, "m-"+id, 1, i+4, 10)
			}
			f.scan("complete")
			f.setTokens(db, "m-a", 20)
			f.setTokens(db, "m-b", 30)
			f.exec(db, "DELETE FROM session_v2 WHERE id='gone'")
			before := f.ledgerState()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			round := f.prepare()
			id := f.accept(round)
			calls := 0
			f.ledger.before = func(operation, _ string) error {
				if operation != test.operation {
					return nil
				}
				// The second member fails after the first one was written.
				if calls++; operation == "write" && calls < 2 {
					return nil
				}
				if test.cancel {
					cancel()
					return nil
				}
				return failed
			}
			result, err := round.commit(ctx, id)
			if want := map[bool]error{false: failed, true: context.Canceled}[test.cancel]; !errors.Is(err, want) || result.Pending {
				t.Fatalf("commit returned %+v, %v, want %v", result, err, want)
			}
			f.finish(id, "partial")
			f.ledger.before = nil
			if test.operation == "write" {
				if got := f.ledgerState(); got != before {
					t.Fatalf("a rejected batch advanced the ledger:\n%s\n%s", before, got)
				}
			} else if got := f.absentKeys(); got != "" {
				t.Fatalf("a rejected completion marked %q absent", got)
			}
			f.restart()
			want := openCodeResult{Members: 2, Written: 2, Corrected: 2, Absent: 1}
			if test.operation == "absent" {
				want = openCodeResult{Members: 2, Unchanged: 2, Absent: 1}
			}
			f.wantResult(f.scan("complete"), want)
			f.wantLedger(3, 60)
		})
	}
}

func TestOpenCodeScanCancelledCaptureDecidesNothing(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	f.scan("complete")
	for _, captured := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if captured {
			f.scanner.ledger = openCodeCancellingLedger{f.ledger, cancel}
		} else {
			cancel()
		}
		if round, err := f.scanner.prepare(ctx); round != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("captured=%v: cancelled capture: %+v, %v", captured, round, err)
		}
		if got := f.availability(); got != "available/1/1" {
			t.Fatalf("cancellation changed the availability to %s", got)
		}
	}
}

// openCodeCancellingLedger cancels a round that has its source view.
type openCodeCancellingLedger struct {
	openCodeLedger
	cancel context.CancelFunc
}

func (l openCodeCancellingLedger) Members(ctx context.Context, lineage string) (map[string]openCodeCommittedMember, error) {
	defer l.cancel()
	return l.openCodeLedger.Members(ctx, lineage)
}

func TestOpenCodeScanWritesOnlyWhatChanged(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	for i := range 5 {
		id := fmt.Sprintf("s%d", i)
		f.session(db, id, i+1)
		f.message(db, id, "m"+id, 1, i+10, 10)
	}
	f.scan("complete")
	for _, test := range []struct {
		name          string
		change        func()
		want          openCodeResult
		writes, facts int
	}{
		{"unchanged", func() {}, openCodeResult{Members: 5, Unchanged: 5}, 0, 0},
		{"one session", func() { f.message(db, "s3", "new", 2, 20, 4) }, openCodeResult{Members: 5, Unchanged: 4, Written: 1, New: 1}, 1, 1},
		{"other format revision", func() {
			f.exec(f.core.DB, "UPDATE usage_source_files SET adapter_cursor=json_set(adapter_cursor,'$.format_revision',0) WHERE session_id='s2'")
		}, openCodeResult{Members: 5, Unchanged: 4, Written: 1}, 1, 0},
		{"replay", func() { f.scanner.replay = true }, openCodeResult{Members: 5, Written: 5}, 5, 0},
	} {
		test.change()
		f.ledger.writes, f.ledger.facts = 0, 0
		f.wantResult(f.scan("complete"), test.want)
		if f.ledger.writes != test.writes || f.ledger.facts != test.facts {
			t.Fatalf("%s: wrote %d members and %d facts, want %d and %d", test.name, f.ledger.writes, f.ledger.facts, test.writes, test.facts)
		}
		t.Logf("%s: members=%d unchanged=%d written=%d facts=%d", test.name, test.want.Members, test.want.Unchanged, f.ledger.writes, f.ledger.facts)
	}
	f.wantLedger(6, 54)
}

func TestOpenCodeScanSharesNativeIDsWithAnotherClient(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "same", 1)
	f.message(db, "same", "same-message", 1, 2, 10)
	f.exec(f.core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind) VALUES('/codex/same.jsonl','codex-identity',9,9,'hash','same','codex','transcript')`)
	f.exec(f.core.DB, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('same-message','codex','same','same-message','2026-12-01T00:00:00Z','model',5,'/codex/same.jsonl',0)`)
	const codex = `SELECT (SELECT group_concat(path||identity||size||cursor||session_id||adapter_cursor||changed_at) FROM usage_source_files WHERE client='codex')||
		(SELECT group_concat(event_key||session_id||input_tokens||source_path) FROM usage_events)`
	before := f.query(codex)

	file := store.InventorySource{Path: "/codex/same.jsonl", Identity: "codex-identity", End: 9}
	for i, want := range []openCodeResult{{Members: 1, Written: 1, New: 1}, {Members: 1, Written: 1, Corrected: 1}} {
		f.setTokens(db, "same-message", 10*(i+1))
		round := f.prepare()
		id := f.accept(round, file)
		result, err := round.commit(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		f.wantResult(result, want)
		// The other client's own coverage is still open.
		if err := f.core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
			t.Fatalf("round %d completed another client's source: %v", i, err)
		}
		tx, err := f.core.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CommitSourceCoverage(t.Context(), tx, id, file.Path, file.Identity, 9, 9); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		f.finish(id, "complete")
		if got := f.query(codex); got != before {
			t.Fatalf("OpenCode changed another client's rows:\n%s\n%s", before, got)
		}
	}
	f.wantLedger(1, 20)
}

// openCodeOwners lists each session with the project that owns its counted
// usage and the project its database shows.
func (f *openCodeScanFixture) owners() string {
	f.t.Helper()
	return f.query(`SELECT coalesce(group_concat(session_id||':'||coalesce(o.project,'-')||'/'||coalesce(o.current,'-'),' '),'') FROM
		(SELECT * FROM usage_source_files ORDER BY session_id) LEFT JOIN test_opencode_sessions o ON o.source=path`)
}

// assign moves a session to a project at a time of the session.
func (f *openCodeScanFixture) assign(db *sql.DB, session, project string, at int) {
	f.t.Helper()
	f.exec(db, "INSERT OR IGNORE INTO project VALUES (?,?,'/private/source')", project, "Project "+project)
	f.exec(db, "UPDATE session_v2 SET project_id=?,time_updated=? WHERE id=?", project, at, session)
}

// setAside closes the database and moves it out of the standard location.
func (f *openCodeScanFixture) setAside(db *sql.DB, name string) string {
	f.t.Helper()
	if err := db.Close(); err != nil {
		f.t.Fatal(err)
	}
	saved := filepath.Join(filepath.Dir(f.path()), name)
	f.move(f.path(), saved)
	return saved
}

// check scans, and requires a complete round and this ledger.
func (f *openCodeScanFixture) check(facts, tokens int, absent string) openCodeResult {
	f.t.Helper()
	result := f.scan("complete")
	if result.Failure != "" || result.Pending {
		f.t.Fatalf("the database was not read: %+v", result)
	}
	f.wantLedger(facts, tokens)
	if got := f.absentKeys(); got != absent {
		f.t.Fatalf("absent sessions %q, want %q", got, absent)
	}
	if got := f.availability(); !strings.HasPrefix(got, "available/") {
		f.t.Fatalf("availability %s", got)
	}
	if f.query(`SELECT count(*) FROM logical_container_lineages`) != "1" {
		f.t.Fatal("the slot got a second lineage")
	}
	return result
}

// checkSettled repeats the last round after a restart, and then by replay.
func (f *openCodeScanFixture) checkSettled(facts, tokens int, absent string) {
	f.t.Helper()
	for _, replay := range []bool{false, true} {
		f.restart()
		f.scanner.replay = replay
		before := f.ledgerState()
		if got := f.check(facts, tokens, absent); got.New != 0 || got.Corrected != 0 || got.Absent != 0 || !replay && got.Written != 0 {
			f.t.Fatalf("replay=%v changed the ledger: %+v", replay, got)
		}
		if after := f.ledgerState(); after != before {
			f.t.Fatalf("replay=%v:\n%s\n%s", replay, before, after)
		}
	}
}

// A second test process goes on with this fixture. TestMain gives every
// process a HOME of its own.
const (
	openCodeScanProcessHome = "AGENTDECK_TEST_OPENCODE_SCAN_HOME"
	openCodeScanProcessRoot = "AGENTDECK_TEST_OPENCODE_SCAN_ROOT"
)

// Whatever readable database is at the standard location counts, and every
// record once. A holds one fact of 10; 300 and 7 are used afterwards.
func TestOpenCodeScanSourceChanges(t *testing.T) {
	if root := os.Getenv(openCodeScanProcessRoot); root != "" {
		f := &openCodeScanFixture{t: t, home: os.Getenv(openCodeScanProcessHome), root: root, rounds: 100}
		f.open()
		defer func() { f.scanner.Close(); f.core.Close() }()
		b := f.connect(false)
		f.session(b, "b", 21)
		f.message(b, "b", "next", 5, 22, 300)
		f.check(2, 310, "a")
		f.message(b, "b", "last", 6, 23, 7)
		f.check(3, 317, "a")
		return
	}
	for _, test := range []struct {
		name string
		// change replaces A and returns the database in use, with the session
		// that goes on.
		change func(f *openCodeScanFixture, a *sql.DB) (db *sql.DB, session string)
		absent string
	}{
		{name: "emptied between scans", absent: "a", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.exec(a, "DELETE FROM session_v2")
			f.session(a, "b", 21)
			return a, "b"
		}},
		{name: "migrated in place", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.exec(a, "ALTER TABLE session_message ADD COLUMN cost REAL; CREATE TABLE event (id TEXT PRIMARY KEY); VACUUM")
			return a, "a"
		}},
		{name: "new empty", absent: "a", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(true)
			f.check(1, 10, "a")
			if f.availability() != "available/0/1" {
				t.Fatalf("a replacement without content is not known to be empty: %s", f.availability())
			}
			f.session(b, "b", 21)
			return b, "b"
		}},
		{name: "new with only a project", absent: "a", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(false)
			f.exec(b, "INSERT INTO project VALUES ('p','Project','/private/source')")
			f.check(1, 10, "a")
			f.session(b, "b", 21)
			return b, "b"
		}},
		{name: "new and used before the first scan", absent: "a", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(false)
			f.session(b, "b", 21)
			return b, "b"
		}},
		{name: "complete copy", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			saved := f.setAside(a, "a.db")
			f.copyFile(saved)
			if got := f.check(1, 10, ""); got.New != 0 || got.Unchanged != 1 {
				t.Fatalf("a complete copy counted again: %+v", got)
			}
			return f.connect(false), "a"
		}},
		{name: "copy used before the first scan", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.copyFile(f.setAside(a, "a.db"))
			return f.connect(false), "a"
		}},
		{name: "copy written into the same file", change: func(f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			old := f.copyDatabase()
			return f.restore(a, old), "a"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			a := f.create(false)
			f.session(a, "a", 1)
			f.message(a, "a", "m", 1, 2, 10)
			f.check(1, 10, "")
			db, session := test.change(f, a)
			f.message(db, session, "next", 5, 22, 300)
			f.check(2, 310, test.absent)
			f.message(db, session, "last", 6, 23, 7)
			f.check(3, 317, test.absent)
			f.checkSettled(3, 317, test.absent)
		})
	}

	// Nothing about the new database lives in the process that saw it empty,
	// or for a limited time. The wait is longer than any source view.
	t.Run("new empty, used in another process after a wait", func(t *testing.T) {
		f := newOpenCodeScanFixture(t)
		a := f.create(false)
		f.session(a, "a", 1)
		f.message(a, "a", "m", 1, 2, 10)
		f.check(1, 10, "")
		f.setAside(a, "a.db")
		f.create(false).Close()
		f.check(1, 10, "a")
		f.scanner.Close()
		if err := f.core.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(16 * time.Second)
		process := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenCodeScanSourceChanges$")
		process.Env = append(os.Environ(), openCodeScanProcessHome+"="+f.home, openCodeScanProcessRoot+"="+f.root)
		if output, err := process.CombinedOutput(); err != nil {
			t.Fatalf("the other process: %v\n%s", err, output)
		}
		f.open()
		f.checkSettled(3, 317, "a")
	})

	// A comes back after B was counted, also when both go on growing.
	t.Run("back and forth", func(t *testing.T) {
		f := newOpenCodeScanFixture(t)
		a := f.create(false)
		f.session(a, "a", 1)
		f.message(a, "a", "m", 1, 2, 10)
		f.check(1, 10, "")
		savedA := f.setAside(a, "a.db")
		b := f.create(false)
		f.session(b, "b", 21)
		f.message(b, "b", "next", 1, 22, 300)
		f.message(b, "b", "last", 2, 23, 7)
		f.check(3, 317, "a")
		savedB := f.setAside(b, "b.db")
		f.restart()
		f.move(savedA, f.path())
		if got := f.check(3, 317, "b"); got.New != 0 || got.Written != 1 || got.Absent != 1 {
			t.Fatalf("A came back as %+v", got)
		}
		f.checkSettled(3, 317, "b")
		facts, tokens := 3, 317
		for i := range 2 {
			for _, side := range []struct{ here, there, session, other string }{{savedA, savedB, "a", "b"}, {savedB, savedA, "b", "a"}} {
				db := f.connect(false)
				f.message(db, side.session, fmt.Sprintf("%s-%d", side.session, i), 10+i, 100+i, 5)
				facts, tokens = facts+1, tokens+5
				f.check(facts, tokens, side.other)
				f.setAside(db, filepath.Base(side.here))
				f.move(side.there, f.path())
				if got := f.check(facts, tokens, side.session); got.New != 0 {
					t.Fatalf("the other database counted again: %+v", got)
				}
			}
		}
		f.checkSettled(facts, tokens, "b")
	})

	// One key is one record, whichever database is read first.
	for _, newerFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("same IDs with other content, newerFirst=%v", newerFirst), func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			for i, created := range map[bool][]int{false: {2, 22}, true: {22, 2}}[newerFirst] {
				db := f.create(false)
				f.session(db, "same", created)
				f.message(db, "same", "same-message", 1, created, created*10)
				got := f.check(1, []int{created * 10, 220}[i], "")
				if want := (openCodeResult{Members: 1, Written: 1, New: 1 - i}); i == 0 && got != want ||
					i == 1 && (got.Corrected == 1) == newerFirst || got.Kept+got.Corrected != i {
					t.Fatalf("database %d: %+v", i, got)
				}
				if i == 0 {
					f.setAside(db, "first.db")
				}
			}
			f.checkSettled(1, 220, "")
		})
	}
}

// Two versions of one record are ordered by when OpenCode wrote them, and the
// owner of a session by when the session changed. Without newer evidence
// nothing that was counted changes.
func TestOpenCodeScanNewerRecordWins(t *testing.T) {
	start := func(t *testing.T, project string) (*openCodeScanFixture, *sql.DB) {
		f := newOpenCodeScanFixture(t)
		db := f.create(false)
		f.session(db, "s", 100)
		f.assign(db, "s", project, 100)
		f.message(db, "s", "m", 1, 101, 10)
		return f, db
	}
	owners := func(t *testing.T, f *openCodeScanFixture, want string) {
		t.Helper()
		if got := f.owners(); got != want {
			t.Fatalf("sessions %q, want %q", got, want)
		}
	}
	t.Run("first counted after a move", func(t *testing.T) {
		f, db := start(t, "P")
		backup := f.copyDatabase()
		f.assign(db, "s", "Q", 200)
		f.message(db, "s", "second", 2, 201, 5)
		f.check(2, 15, "")
		owners(t, f, "s:Q/Q")
		latest := f.setAside(db, "latest.db")
		f.writeDatabase(backup)
		if got := f.check(2, 15, ""); got.KeptOwner != 1 {
			t.Fatalf("the backup is not reported: %+v", got)
		}
		owners(t, f, "s:Q/P")
		f.checkSettled(2, 15, "")
		f.move(latest, f.path())
		f.check(2, 15, "")
		owners(t, f, "s:Q/Q")
		db = f.connect(false)
		f.assign(db, "s", "P", 300)
		if got := f.check(2, 15, ""); got.New+got.Corrected+got.Kept != 0 {
			t.Fatalf("a move changed usage: %+v", got)
		}
		owners(t, f, "s:P/P")
	})
	t.Run("moved away and back unseen", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.assign(db, "s", "Q", 200)
		between := f.copyDatabase()
		f.assign(db, "s", "P", 300)
		writes := f.ledger.facts
		f.check(1, 10, "")
		owners(t, f, "s:P/P")
		f.setAside(db, "latest.db")
		f.writeDatabase(between)
		f.check(1, 10, "")
		owners(t, f, "s:P/Q")
		if f.ledger.facts != writes {
			t.Fatal("a later look at the same value was written as usage")
		}
	})
	t.Run("adopted at the same time", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.assign(db, "s", "Q", 100)
		if got := f.check(1, 10, ""); got.KeptOwner != 1 {
			t.Fatalf("the undecided owner is not reported: %+v", got)
		}
		owners(t, f, "s:P/Q")
		f.checkSettled(1, 10, "")
		f.message(db, "s", "second", 2, 201, 5)
		f.assign(db, "s", "Q", 201)
		f.check(2, 15, "")
		owners(t, f, "s:Q/Q")
	})
	t.Run("clock set back", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.assign(db, "s", "Q", 50)
		f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9),time_updated=50`)
		if got := f.check(1, 10, ""); got.Kept != 1 || got.KeptOwner != 1 {
			t.Fatalf("got %+v", got)
		}
		owners(t, f, "s:P/Q")
		f.message(db, "s", "second", 2, 51, 5) // New usage counts whatever the clock says.
		f.check(2, 15, "")
	})
	t.Run("older look at the same project", func(t *testing.T) {
		f, db := start(t, "P")
		f.assign(db, "s", "P", 200)
		f.check(1, 10, "")
		f.assign(db, "s", "P", 100)
		f.check(1, 10, "")
		f.assign(db, "s", "Q", 150)
		if got := f.check(1, 10, ""); got.KeptOwner != 1 {
			t.Fatalf("got %+v", got)
		}
		owners(t, f, "s:P/Q")
	})
	t.Run("later without a proven project", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.exec(db, "UPDATE session_v2 SET project_id=NULL,time_updated=200")
		if got := f.check(1, 10, ""); got.KeptOwner != 0 {
			t.Fatalf("got %+v", got)
		}
		owners(t, f, "s:P/")
	})
	t.Run("moved to another session unchanged", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.session(db, "other", 200)
		f.exec(db, "UPDATE session_message SET session_id='other',time_updated=201")
		if got := f.check(1, 10, ""); got.Corrected != 1 {
			t.Fatalf("got %+v", got)
		}
		if got := f.query(`SELECT session_id FROM usage_source_files JOIN test_opencode_facts ON source=path`); got != "other" {
			t.Fatalf("the message belongs to %q", got)
		}
	})
	t.Run("renamed project", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.exec(db, "UPDATE project SET name='Renamed' WHERE id='P'")
		f.check(1, 10, "")
		if got := f.query(`SELECT label||at FROM test_opencode_sessions`); got != "Renamed100" {
			t.Fatalf("owner %q", got)
		}
	})
	// The counted version has time 101 and value 10.
	for _, test := range []struct {
		name          string
		at            any
		value, tokens int
		revision      string
		want          openCodeResult
	}{
		{"older value", 100, 9, 10, "101", openCodeResult{Kept: 1}},
		{"other value at the same time", 101, 9, 10, "101", openCodeResult{Kept: 1}},
		{"other value without a time", nil, 9, 10, "101", openCodeResult{Kept: 1}},
		{"newer value", 102, 9, 9, "102", openCodeResult{Corrected: 1}},
		{"same value later", 102, 10, 10, "102", openCodeResult{}},
		{"same value earlier", 100, 10, 10, "101", openCodeResult{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, db := start(t, "P")
			f.check(1, 10, "")
			f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',?),time_updated=?`, test.value, test.at)
			f.ledger.facts = 0
			got := f.check(1, test.tokens, "")
			test.want.Members, test.want.Written = 1, 1
			f.wantResult(got, test.want)
			if at := f.query(`SELECT substr(revision,1,instr(revision,':')-1) FROM test_opencode_facts`); at != test.revision {
				t.Fatalf("counted version %s, want %s", at, test.revision)
			}
			if f.ledger.facts != test.want.Corrected {
				t.Fatalf("wrote %d facts", f.ledger.facts)
			}
			f.checkSettled(1, test.tokens, "")
		})
	}
	// Everything that a fact counts makes another version of it. The counted
	// one is dated 102.
	for _, test := range []struct {
		field string
		value any
		want  string
	}{
		{"tokens.output", 7, "provider/model/102/10/7/0/0/0"},
		{"tokens.reasoning", 7, "provider/model/102/10/2/7/0/0"},
		{"tokens.cache.read", 7, "provider/model/102/10/2/0/7/0"},
		{"tokens.cache.write", 7, "provider/model/102/10/2/0/0/7"},
		{"time.completed", 150, "provider/model/150/10/2/0/0/0"},
		{"model.id", "other", "provider/other/102/10/2/0/0/0"},
		{"model.providerID", "other", "other/model/102/10/2/0/0/0"},
	} {
		t.Run("newer "+test.field, func(t *testing.T) {
			f, db := start(t, "P")
			f.check(1, 10, "")
			f.exec(db, `UPDATE session_message SET data=json_set(data,?,?),time_updated=200`, "$."+test.field, test.value)
			f.wantResult(f.check(1, 10, ""), openCodeResult{Members: 1, Written: 1, Corrected: 1})
			if got := f.query(`SELECT concat_ws('/',provider,model,at,input,output,reasoning,cache_read,cache_write) FROM test_opencode_facts`); got != test.want {
				t.Fatalf("counts %s, want %s", got, test.want)
			}
			f.checkSettled(1, 10, "")
		})
	}
	t.Run("same value later blocks what lies between", func(t *testing.T) {
		f, db := start(t, "P")
		f.check(1, 10, "")
		f.exec(db, `UPDATE session_message SET time_updated=300`)
		f.check(1, 10, "")
		f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9),time_updated=200`)
		f.check(1, 10, "")
	})
	t.Run("counted without a time", func(t *testing.T) {
		f, db := start(t, "P")
		f.exec(db, "UPDATE session_message SET time_updated=NULL")
		f.check(1, 10, "") // The first look at usage needs no order.
		f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9),time_updated=200`)
		if got := f.check(1, 10, ""); got.Kept != 1 {
			t.Fatalf("got %+v", got)
		}
	})
	// Neither the message nor the session was dated when first counted. What
	// is counted, seen again with a time, can be replaced from then on.
	t.Run("times arrive later", func(t *testing.T) {
		f, db := start(t, "P")
		watermarks := func(want string) {
			t.Helper()
			if got := f.query(`SELECT substr(f.revision,1,instr(f.revision,':')-1)||'/'||s.at FROM test_opencode_facts f JOIN test_opencode_sessions s USING(source)`); got != want {
				t.Fatalf("message and session times %s, want %s", got, want)
			}
		}
		write := func(project string, at any, tokens int) {
			f.assign(db, "s", project, 0)
			f.exec(db, `UPDATE session_v2 SET time_updated=?`, at)
			f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',?),time_updated=?`, tokens, at)
		}
		write("P", nil, 10)
		f.check(1, 10, "")
		watermarks("0/0")
		write("Q", 150, 9)
		f.wantResult(f.check(1, 10, ""), openCodeResult{Members: 1, Written: 1, Kept: 1, KeptOwner: 1})
		watermarks("0/0")
		owners(t, f, "s:P/Q")
		write("P", 200, 10)
		f.wantResult(f.check(1, 10, ""), openCodeResult{Members: 1, Written: 1})
		watermarks("200/200")
		write("Q", 300, 15)
		f.wantResult(f.check(1, 15, ""), openCodeResult{Members: 1, Written: 1, Corrected: 1})
		watermarks("300/300")
		owners(t, f, "s:Q/Q")
		f.checkSettled(1, 15, "")
	})
	t.Run("imported again elsewhere", func(t *testing.T) {
		f, db := start(t, "P")
		f.message(db, "s", "second", 2, 102, 5)
		f.check(2, 15, "")
		// OpenCode's import keeps the IDs, numbers the messages again and
		// stamps the session with the time of the import.
		f.exec(db, "DELETE FROM session_v2")
		f.session(db, "s", 100)
		f.assign(db, "s", "Q", 500)
		f.message(db, "s", "second", 1, 102, 5)
		f.message(db, "s", "m", 2, 101, 10)
		f.exec(db, "UPDATE session_message SET time_updated=500")
		if got := f.check(2, 15, ""); got.New+got.Corrected != 0 {
			t.Fatalf("the import counted again: %+v", got)
		}
		owners(t, f, "s:Q/Q")
	})
}

// Another program writes to the core database when the first batch of a
// replacement is due. The next round counts it, whatever happened in between.
func TestOpenCodeScanFirstBatchBusyThenCounts(t *testing.T) {
	for _, known := range []bool{false, true} {
		for _, restarted := range []bool{false, true} {
			t.Run(fmt.Sprintf("known=%v/restarted=%v", known, restarted), func(t *testing.T) {
				f := newOpenCodeScanFixture(t)
				facts, tokens, absent := 0, 0, ""
				if known {
					a := f.create(false)
					f.session(a, "a", 1)
					f.message(a, "a", "m", 1, 2, 10)
					f.check(1, 10, "")
					f.setAside(a, "a.db")
					facts, tokens, absent = 1, 10, "a"
				}
				b := f.create(true)
				f.session(b, "b", 21)
				f.message(b, "b", "next", 1, 22, 300)
				before := f.ledgerState()
				round, other := f.prepare(), &openCodeOtherWriter{f: f}
				id := f.accept(round)
				other.start()
				var result openCodeResult
				if err := other.during(func() (err error) {
					result, err = round.commit(t.Context(), id)
					return err
				}); !errors.Is(err, errOpenCodeWriterBusy) || !result.Pending {
					t.Fatalf("commit beside another writer: %+v, %v", result, err)
				}
				// OpenCode can move its whole log while the writer goes on.
				f.message(b, "b", "last", 2, 23, 7)
				var busy, frames, moved int
				if err := b.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &moved); err != nil || busy != 0 || frames == 0 || moved != frames {
					t.Fatalf("a source view still pins the log: %d of %d frames, %v", moved, frames, err)
				}
				other.stop()
				f.finish(id, "partial")
				if got := f.ledgerState(); got != before {
					t.Fatalf("the stopped round changed the ledger:\n%s\n%s", before, got)
				}
				if restarted {
					f.restart()
				}
				if got := f.check(facts+2, tokens+307, absent); got.New != 2 {
					t.Fatalf("the next round: %+v", got)
				}
				f.checkSettled(facts+2, tokens+307, absent)
			})
		}
	}
}

// A registration that lost its lineage, or a lineage that lost its history, is
// not a slot that never counted anything.
func TestOpenCodeScanDamagedRegistrationIsNoFirstAdmission(t *testing.T) {
	for _, test := range []struct {
		name, damage string
		// missing is the failure without a database. A slot that lost its
		// registration has none: it is a home without OpenCode.
		missing store.ContainerFailureKind
	}{
		{"registration", "DELETE FROM logical_container_registrations", ""},
		{"lineage", "UPDATE logical_container_registrations SET lineage=''", store.ContainerMissing},
		{"history", "DELETE FROM logical_container_lineages", store.ContainerMissing},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			f.session(db, "s", 1)
			f.message(db, "s", "m", 1, 2, 10)
			f.check(1, 10, "")
			f.message(db, "s", "next", 2, 3, 5)
			f.exec(f.core.DB, test.damage)
			// The damage is found before the database is opened.
			unreadable := func(database string) {
				t.Helper()
				round := f.prepare()
				if round.failure != store.ContainerUnreadable || !errors.Is(round.reason, ingest.ErrOpenCodeRegistration) || round.snapshot != nil {
					t.Fatalf("%s database: read as %q, %v", database, round.failure, round.reason)
				}
			}
			unreadable("used")
			f.setAside(db, "a.db")
			if round := f.prepare(); round.failure != test.missing || round.snapshot != nil {
				t.Fatalf("no database: read as %q, %v", round.failure, round.reason)
			}
			f.create(false).Close()
			unreadable("empty")
			f.writeDatabase([]byte(strings.Repeat("not a database ", 1000)))
			unreadable("broken")
			f.wantLedger(1, 10)
		})
	}
}

func TestOpenCodeScanCommitsOnlyTheCapturedBound(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(true)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 100)
	f.scan("complete")
	f.message(db, "s", "second", 2, 3, 20)

	// OpenCode corrects one message and finishes another while this round
	// commits, before the members and the container are checked again.
	f.ledger.before = func(string, string) error {
		f.ledger.before = nil
		f.setTokens(db, "m", 90)
		f.message(db, "s", "third", 3, 4, 7)
		return nil
	}
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1, Pending: true})
	f.wantLedger(2, 120)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1, Corrected: 1})
	f.wantLedger(3, 117)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
	f.wantLedger(3, 117)
}

func TestOpenCodeScanReplacedSourceRollsBack(t *testing.T) {
	for _, test := range []struct {
		name    string
		members bool
		fault   func(f *openCodeScanFixture, round *openCodeRound)
		pending bool
	}{
		{"object", true, func(f *openCodeScanFixture, _ *openCodeRound) {
			f.move(f.path(), f.path()+".old")
			f.create(false).Close()
		}, true},
		{"emptyObject", false, func(f *openCodeScanFixture, _ *openCodeRound) {
			f.move(f.path(), f.path()+".old")
			f.create(false).Close()
		}, true},
		{"closedView", true, func(_ *openCodeScanFixture, round *openCodeRound) { _ = round.snapshot.Close() }, true},
		{"emptyClosedView", false, func(_ *openCodeScanFixture, round *openCodeRound) { _ = round.snapshot.Close() }, true},
		{"evidence", true, func(_ *openCodeScanFixture, round *openCodeRound) { round.container.Capture.Generation = "other" }, false},
		// After the container was admitted, before its first member commits.
		{"objectDuringBatch", true, func(f *openCodeScanFixture, _ *openCodeRound) {
			f.ledger.before = func(string, string) error {
				f.move(f.path(), f.path()+".old")
				f.create(false).Close()
				return nil
			}
		}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			if test.members {
				f.session(db, "s", 1)
				f.message(db, "s", "m", 1, 2, 10)
			}
			db.Close()
			round := f.prepare()
			id := f.accept(round)
			test.fault(f, round)
			result, err := round.commit(t.Context(), id)
			if err == nil || result.Pending != test.pending {
				t.Fatalf("commit after %s: %+v, %v", test.name, result, err)
			}
			f.finish(id, "partial")
			f.wantLedger(0, 0)
			if got := f.availability() + f.query(`SELECT count(*) FROM logical_container_lineages`); got != "unregistered0" {
				t.Fatalf("rejected capture left %s", got)
			}
		})
	}
}

func TestOpenCodeScanEmptyObservationSurvivesRestart(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	for range 2 {
		f.wantResult(f.scan("complete"), openCodeResult{})
		if got := f.availability(); got != "available/0/1" {
			t.Fatalf("empty observation %s", got)
		}
		if got := f.query(`SELECT (SELECT count(*) FROM logical_container_lineages)+(SELECT count(*) FROM usage_source_files)+
			(SELECT count(*) FROM source_domain_checkpoints)`); got != "0" {
			t.Fatalf("an empty database left %s lineages, sources or checkpoints", got)
		}
		f.restart()
	}
	empty := f.setAside(db, "empty.db")
	f.wantResult(f.scan("partial"), openCodeResult{Failure: store.ContainerMissing})
	f.writeDatabase([]byte(strings.Repeat("not a database ", 1000)))
	f.wantResult(f.scan("partial"), openCodeResult{Failure: store.ContainerUnreadable})
	if err := os.Remove(f.path()); err != nil {
		t.Fatal(err)
	}
	f.move(empty, f.path())
	f.wantResult(f.scan("complete"), openCodeResult{})
	// The first usage may arrive in another file than the one seen empty.
	f.move(f.path(), empty)
	db = f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1})
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
	f.wantLedger(1, 10)
}

func TestOpenCodeScanFirstBatchCommitsWithItsLineage(t *testing.T) {
	const sessions = openCodeBatchMembers + 3
	for _, test := range []struct {
		name            string
		failAt          int
		committed, left int
	}{{"beforeFirstCommit", 2, 0, sessions}, {"afterFirstCommit", openCodeBatchMembers + 1, openCodeBatchMembers, 3}} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			for i := range sessions {
				id := fmt.Sprintf("s%03d", i)
				f.session(db, id, i+1)
				f.message(db, id, "m"+id, 1, i+100, 1)
			}
			round := f.prepare()
			id := f.accept(round)
			calls, crashed := 0, errors.New("crash")
			f.ledger.before = func(string, string) error {
				if calls++; calls == test.failAt {
					return crashed
				}
				return nil
			}
			if _, err := round.commit(t.Context(), id); !errors.Is(err, crashed) {
				t.Fatal(err)
			}
			// The process ends here, with its inventory still pending.
			f.restart()
			f.wantLedger(test.committed, test.committed)
			if got, want := f.query(`SELECT (SELECT count(*) FROM logical_container_lineages)||'/'||(SELECT count(*) FROM logical_container_registrations)||'/'||(SELECT count(*) FROM usage_source_files)`),
				fmt.Sprintf("%d/%[1]d/%d", min(test.committed, 1), test.committed); got != want {
				t.Fatalf("lineages, registrations and cursors %s, want %s", got, want)
			}
			if err := f.core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
				t.Fatalf("an unfinished first round completed: %v", err)
			}
			if test.committed > 0 && f.availability() != "unproven/0/0" {
				t.Fatalf("the first batch reads as an observation: %s", f.availability())
			}
			f.wantResult(f.scan("complete"), openCodeResult{Members: sessions, Unchanged: test.committed, Written: test.left, New: test.left})
			f.wantLedger(sessions, sessions)
			if got := f.query(`SELECT count(*) FROM logical_container_lineages`); got != "1" {
				t.Fatalf("recovery assigned %s lineages", got)
			}
		})
	}
}

func TestOpenCodeScanConflictingRoundsCountOnce(t *testing.T) {
	t.Run("registration version", func(t *testing.T) {
		f := newOpenCodeScanFixture(t)
		db := f.create(false)
		f.session(db, "s", 1)
		f.message(db, "s", "m", 1, 2, 10)
		// Both rounds found no registration and chose a lineage of their own.
		first, second := f.prepare(), f.prepare()
		if first.container.Capture.Lineage == second.container.Capture.Lineage {
			t.Fatal("the rounds do not compete")
		}
		id := f.accept(first)
		if _, err := first.commit(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		f.finish(id, "complete")
		before := f.ledgerState()
		id = f.accept(second)
		if _, err := second.commit(t.Context(), id); !errors.Is(err, store.ErrCoverageConflict) {
			t.Fatalf("the second registration: %v", err)
		}
		f.finish(id, "partial")
		if got := f.ledgerState(); got != before {
			t.Fatalf("the losing round changed the ledger:\n%s\n%s", before, got)
		}
		f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Unchanged: 1})
		f.wantLedger(1, 10)
	})
	for _, name := range []string{"later round", "epoch", "token"} {
		t.Run(name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			f.session(db, "s", 1)
			f.message(db, "s", "m", 1, 2, 10)
			f.scan("complete")
			f.setTokens(db, "m", 20)
			before := f.ledgerState()
			round := f.prepare()
			id := f.accept(round)
			switch name {
			case "later round":
				f.accept(f.prepare())
			case "epoch":
				f.exec(f.core.DB, `UPDATE derived_snapshot_generation SET epoch=epoch+1`)
			case "token":
				f.exec(f.core.DB, `UPDATE source_domain_checkpoints SET captured_token='v1:other' WHERE inventory_id=?`, id)
			}
			if _, err := round.commit(t.Context(), id); !errors.Is(err, store.ErrCoverageConflict) {
				t.Fatalf("commit of a stale round: %v", err)
			}
			if got := f.ledgerState(); got != before {
				t.Fatalf("a stale round changed the ledger:\n%s\n%s", before, got)
			}
			if err := f.core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
				t.Fatalf("a stale round completed: %v", err)
			}
		})
	}
}

func TestOpenCodeScanAnotherRoundCannotFinish(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	db.Close()
	round := f.prepare()
	f.accept(round)
	other := f.accept(f.prepare())
	// The first round's evidence does not admit or complete the second one.
	for name, run := range map[string]func(*sql.Tx) error{
		"admit": func(tx *sql.Tx) error {
			return f.core.AdmitContainer(t.Context(), tx, other, round.container, round.snapshot)
		},
		"complete": func(tx *sql.Tx) error {
			return f.core.CompleteContainer(t.Context(), tx, other, round.container, round.snapshot)
		},
	} {
		if err := round.transaction(t.Context(), run); !errors.Is(err, store.ErrCoverageConflict) {
			t.Fatalf("%s with another round's evidence: %v", name, err)
		}
	}
	f.finish(other, "partial")
	f.wantLedger(0, 0)
}

func TestOpenCodeScanCountsOnAfterDeletingEverySession(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(true)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	// The deletion lands after the capture; the next process finds it.
	f.ledger.before = func(string, string) error {
		f.ledger.before = nil
		f.exec(db, "DELETE FROM session_v2")
		return nil
	}
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1, Pending: true})

	f.restart()
	lineage := f.query(`SELECT lineage FROM logical_container_registrations`)
	round := f.prepare()
	if round.failure != "" || round.container.Capture.State != ingest.KnownLineage || round.container.Manifest != ingest.NewDomainManifest(ingest.DomainUsage, nil) {
		t.Fatalf("emptied database: %+v, %v", round.container, round.reason)
	}
	id := f.accept(round)
	// Zero members alone complete nothing.
	if err := f.core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
		t.Fatalf("finished without container evidence: %v", err)
	}
	result, err := round.commit(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	f.wantResult(result, openCodeResult{Absent: 1})
	f.wantLedger(1, 10)
	if f.absentKeys() != "s" || f.availability() != "available/0/1" {
		t.Fatalf("absent %q, availability %s", f.absentKeys(), f.availability())
	}
	digest := f.query(`SELECT members_digest FROM inventory_containers WHERE inventory_id=?`, id)
	f.exec(f.core.DB, `UPDATE inventory_containers SET members_digest='other' WHERE inventory_id=?`, id)
	if err := f.core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
		t.Fatalf("finished with a wrong empty digest: %v", err)
	}
	f.exec(f.core.DB, `UPDATE inventory_containers SET members_digest=? WHERE inventory_id=?`, digest, id)
	f.finish(id, "complete")
	f.exec(f.core.DB, `UPDATE inventory_containers SET members_digest='other' WHERE inventory_id=?`, id)
	if coverage, err := f.core.ReadSourceCoverage(t.Context()); err != nil || coverage.State == "complete" {
		t.Fatalf("read back a wrong empty digest as %+v, %v", coverage, err)
	}

	// The file is still the same one, so what is used from now on counts.
	f.restart()
	f.session(db, "later", 30)
	f.message(db, "later", "m-later", 1, 31, 5)
	f.wantResult(f.scan("complete"), openCodeResult{Members: 1, Written: 1, New: 1})
	f.wantLedger(2, 15)
	if f.absentKeys() != "s" || f.availability() != "available/1/1" || f.query(`SELECT group_concat(lineage) FROM logical_container_lineages`) != lineage {
		t.Fatalf("absent %q, availability %s", f.absentKeys(), f.availability())
	}
}

func TestOpenCodeScanLeavesSessionDomainAlone(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	f.session(db, "s", 1)
	f.message(db, "s", "m", 1, 2, 10)
	sessions, err := store.OpenSessions(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	round := f.prepare()
	file := store.InventorySource{Path: "/codex/other.jsonl", Identity: "identity", End: 3}
	id := f.accept(round, file)
	epoch, err := sessions.SessionIndexEpoch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.AcceptInventory(t.Context(), id, epoch, []store.InventorySource{file}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if manifest, err := round.snapshot.Enumerate(t.Context(), ingest.DomainSession, nil); err != nil || manifest.MemberCount != 0 {
		t.Fatalf("session domain manifest %+v, %v", manifest, err)
	}
	if _, err := round.commit(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if got := f.query(`SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=?`, id); got != "2" {
		t.Fatalf("usage domain has %s members, want 2", got)
	}
	var got string
	if err := sessions.DB.QueryRow(`SELECT (SELECT group_concat(source_path) FROM source_domain_checkpoints WHERE inventory_id=?)||'/'||
		(SELECT count(*) FROM inventory_containers)||(SELECT count(*) FROM session_logical_cursors)||(SELECT count(*) FROM session_sources)`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "/codex/other.jsonl/000" {
		t.Fatalf("session domain holds %s", got)
	}
}

// restore puts an old copy of the database back into the same file. Nobody has
// scanned it before it is used again.
func (f *openCodeScanFixture) restore(db *sql.DB, old []byte) *sql.DB {
	f.t.Helper()
	db.Close()
	f.restart()
	f.writeDatabase(old)
	return f.connect(false)
}

// openCodeWriteOrder names sessions in the order a round writes them, which is
// that of their stored keys and not of their IDs.
func openCodeWriteOrder(count int) []string {
	var ids []string
	for i := range count {
		ids = append(ids, fmt.Sprintf("s%02d", i))
	}
	slices.SortFunc(ids, func(a, b string) int {
		return strings.Compare(base64.RawURLEncoding.EncodeToString([]byte(a)), base64.RawURLEncoding.EncodeToString([]byte(b)))
	})
	return ids
}

// A correction can also move a message to another session. What it replaced
// stays known by the message, whatever happens to either session.
func TestOpenCodeScanCorrectionOutlivesItsSession(t *testing.T) {
	// The two sessions are written in different batches.
	ids := openCodeWriteOrder(openCodeBatchMembers + 2)
	first, last := ids[0], ids[len(ids)-1]
	const holder = `SELECT session_id FROM usage_source_files JOIN test_opencode_facts ON source=path WHERE key LIKE '%:'||?`
	for _, test := range []struct {
		name string
		// between runs after the correction was committed.
		between func(f *openCodeScanFixture, db *sql.DB)
	}{
		{"restored", func(*openCodeScanFixture, *sql.DB) {}},
		{"old session deleted", func(f *openCodeScanFixture, db *sql.DB) {
			f.exec(db, "DELETE FROM session_v2 WHERE id=?", first)
			f.wantResult(f.scan("complete"), openCodeResult{Members: openCodeBatchMembers + 1, Unchanged: openCodeBatchMembers + 1, Absent: 1})
		}},
		{"replayed", func(f *openCodeScanFixture, _ *sql.DB) {
			f.scanner.replay = true
			f.wantResult(f.scan("complete"), openCodeResult{Members: openCodeBatchMembers + 2, Written: openCodeBatchMembers + 2})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(false)
			f.exec(db, "BEGIN")
			for i, id := range ids {
				f.session(db, id, i+1)
			}
			f.exec(db, "COMMIT")
			f.message(db, first, "m", 1, 100, 100)
			f.scan("complete")
			old := f.copyDatabase()
			f.exec(db, "UPDATE session_message SET session_id=? WHERE id='m'", last)
			f.setTokens(db, "m", 90)
			f.wantResult(f.scan("complete"), openCodeResult{Members: 66, Unchanged: 64, Written: 2, Corrected: 1})
			f.wantLedger(1, 90)
			test.between(f, db)

			native := base64.RawURLEncoding.EncodeToString([]byte("m"))
			db = f.restore(db, old)
			f.message(db, first, "later", 2, 200, 5)
			f.wantResult(f.scan("complete"), openCodeResult{Members: 66, Unchanged: 64, Written: 2, New: 1, Kept: 1})
			f.wantLedger(2, 95)
			if got := f.query(holder, native); got != last {
				t.Fatalf("the old copy moved the message back to %q", got)
			}
			// The copy that is in use now can still correct it.
			f.setTokens(db, "m", 80)
			f.wantResult(f.scan("complete"), openCodeResult{Members: 66, Unchanged: 65, Written: 1, Corrected: 1})
			f.wantLedger(2, 85)
			if got := f.query(holder, native); got != first {
				t.Fatalf("the corrected message belongs to %q", got)
			}
		})
	}
}

// An old state can hold values that were never counted: its round ended before
// their batch. They are old values all the same, also once the copy moved on.
func TestOpenCodeScanRestoreKeepsWhatAnUnfinishedRoundMissed(t *testing.T) {
	f := newOpenCodeScanFixture(t)
	db := f.create(false)
	const sessions = openCodeBatchMembers + 1
	ids := openCodeWriteOrder(sessions)
	missed := ids[openCodeBatchMembers]
	f.exec(db, "BEGIN")
	for i, id := range ids {
		f.session(db, id, i+1)
		f.message(db, id, "m"+id, 1, i+100, 100)
	}
	f.exec(db, "COMMIT")
	round := f.prepare()
	id := f.accept(round)
	failed := errors.New("injected write failure")
	f.ledger.before = func(string, string) error {
		if f.ledger.writes == openCodeBatchMembers {
			return failed
		}
		return nil
	}
	if _, err := round.commit(t.Context(), id); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	f.finish(id, "partial")
	f.ledger.before = nil
	f.wantLedger(64, 6400)
	old := f.copyDatabase()
	f.setTokens(db, "m"+missed, 90)
	f.wantResult(f.scan("complete"), openCodeResult{Members: sessions, Unchanged: 64, Written: 1, New: 1})
	f.wantLedger(65, 6490)

	db = f.restore(db, old)
	f.wantResult(f.scan("complete"), openCodeResult{Members: sessions, Unchanged: 64, Written: 1, Kept: 1})
	f.message(db, missed, "later", 2, 900, 5)
	f.wantResult(f.scan("complete"), openCodeResult{Members: sessions, Unchanged: 64, Written: 1, New: 1, Kept: 1})
	f.wantLedger(66, 6495)
}

// openCodeReadHook runs before a member is read, between two transactions.
type openCodeReadHook struct {
	ingest.LogicalSnapshot
	read func(ingest.LogicalMark)
}

func (s openCodeReadHook) Read(ctx context.Context, mark ingest.LogicalMark, cursor ingest.Cursor) (ingest.Prepared, error) {
	s.read(mark)
	return s.LogicalSnapshot.Read(ctx, mark, cursor)
}

// openCodeOtherWriter is another program that writes to the core database. It
// also takes the only connection of the core pool, so that a step which would
// wait for the writer has to ask that pool first and is noticed there.
type openCodeOtherWriter struct {
	f  *openCodeScanFixture
	tx atomic.Pointer[sql.Tx]
}

func (o *openCodeOtherWriter) start() {
	o.f.t.Helper()
	o.f.core.DB.SetMaxOpenConns(1)
	tx, err := o.f.core.DB.Begin()
	if err != nil {
		o.f.t.Fatal(err)
	}
	o.f.t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.Exec(`UPDATE inventory_runs SET state=state WHERE 0`); err != nil {
		o.f.t.Fatal(err)
	}
	o.tx.Store(tx)
}

// during runs a step of the round and fails if it waited for the core pool.
func (o *openCodeOtherWriter) during(step func() error) error {
	o.f.t.Helper()
	before, done, waited := o.f.core.DB.Stats().WaitCount, make(chan struct{}), make(chan bool, 1)
	go func() {
		for {
			select {
			case <-done:
				waited <- false
				return
			case <-time.After(time.Millisecond):
			}
			if o.f.core.DB.Stats().WaitCount > before {
				waited <- true
				_ = o.tx.Load().Rollback() // Let the step end.
				return
			}
		}
	}()
	err := step()
	close(done)
	if <-waited {
		o.f.t.Fatal("the round waited for another writer with a source view open")
	}
	return err
}

func (o *openCodeOtherWriter) stop() {
	o.f.t.Helper()
	if err := o.tx.Load().Rollback(); err != nil {
		o.f.t.Fatal(err)
	}
	o.f.core.DB.SetMaxOpenConns(0)
}

// Another program writes to the core database until after the round returned.
// The round gives up its view at once instead of waiting for it.
func TestOpenCodeScanNeverWaitsWithOpenView(t *testing.T) {
	const sessions = openCodeBatchMembers + 3
	for _, test := range []struct {
		name string
		// empty has no members, so that only the completion writes.
		empty, cancel bool
		// at is the member before whose read the writer starts; 0 is before
		// the inventory is accepted, -1 after it.
		at, committed int
	}{
		{name: "accept"},
		{name: "first batch", at: -1},
		{name: "second batch", at: openCodeBatchMembers + 1, committed: openCodeBatchMembers},
		{name: "completion", at: -1, empty: true},
		{name: "cancelled", at: openCodeBatchMembers + 1, committed: openCodeBatchMembers, cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeScanFixture(t)
			db := f.create(true)
			if !test.empty {
				f.exec(db, "BEGIN")
				for i := range sessions {
					id := fmt.Sprintf("s%02d", i)
					f.session(db, id, i+1)
					f.message(db, id, "m"+id, 1, i+100, 1)
				}
				f.exec(db, "COMMIT")
			}
			round := f.prepare()
			view, other := round.snapshot, &openCodeOtherWriter{f: f}
			generation, err := f.core.DerivedSnapshotGeneration(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			accept := func() error { return round.accept(t.Context(), "busy", generation.Epoch, nil, time.Now()) }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if test.at == 0 {
				other.start()
				if err = other.during(accept); !openCodeCaptureLost(ctx, err) {
					t.Fatalf("the round is not to be repeated: %v", err)
				}
			} else {
				if err := accept(); err != nil {
					t.Fatal(err)
				}
				reads := 0
				round.snapshot = openCodeReadHook{view, func(ingest.LogicalMark) {
					if reads++; reads != test.at {
						return
					}
					other.start()
					if test.cancel {
						cancel()
					}
				}}
				if test.at < 0 {
					other.start()
				}
				var result openCodeResult
				err = other.during(func() (err error) {
					result, err = round.commit(ctx, "busy")
					return err
				})
				if result.Pending == test.cancel {
					t.Fatalf("a round that gave up returned %+v, %v", result, err)
				}
			}
			if want := map[bool]error{false: errOpenCodeWriterBusy, true: context.Canceled}[test.cancel]; !errors.Is(err, want) {
				t.Fatalf("returned %v, want %v", err, want)
			}
			// The other program is still at it, and the round holds nothing.
			if _, err := ingest.OpenCodePending(t.Context(), view); err == nil || round.snapshot != nil {
				t.Fatal("the source view is still open")
			}
			if own, all := f.scanner.writer.DB.Stats().InUse, f.core.DB.Stats().InUse; own != 0 || all != 1 {
				t.Fatalf("%d and %d core connections in use", own, all)
			}
			other.stop()
			// The handle that never waits is not one of the pool's connections.
			for name, want := range map[string]int{"writer": 0, "core": 5000} {
				var timeout int
				if err := map[string]*sql.DB{"writer": f.scanner.writer.DB, "core": f.core.DB}[name].QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != want {
					t.Fatalf("%s waits %d ms, %v", name, timeout, err)
				}
			}
			f.wantLedger(test.committed, test.committed)
			if got, want := f.query(`SELECT count(*) FROM usage_source_files`), fmt.Sprint(test.committed); got != want {
				t.Fatalf("%s cursors, want %s", got, want)
			}
			if test.at == 0 {
				if got := f.query(`SELECT count(*) FROM domain_coverage_heads`); got != "0" {
					t.Fatal("the rejected inventory was accepted")
				}
			} else {
				f.finish("busy", "partial")
			}
			// The next round continues where this one stopped.
			want := openCodeResult{}
			if !test.empty {
				want = openCodeResult{Members: sessions, Unchanged: test.committed, Written: sessions - test.committed, New: sessions - test.committed}
			}
			f.wantResult(f.scan("complete"), want)
			f.wantLedger(want.Members, want.Members)
		})
	}
}
