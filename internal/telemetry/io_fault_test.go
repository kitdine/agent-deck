//go:build darwin || linux

package telemetry

import (
	"context"
	"database/sql"
	"encoding/binary"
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

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const faultCoreName = "agentdeck.sqlite3"

type walFault struct {
	name string
	rule storetest.Rule
}

var walWriteFaults = []walFault{
	{"write", storetest.Rule{Kind: storetest.WAL, Op: "xWrite", Nth: 1, Code: sqlite3.SQLITE_IOERR_WRITE}},
	{"short_write", storetest.Rule{Kind: storetest.WAL, Op: "xWrite", Nth: 1, Amount: 4096, ShortBytes: 100, Code: sqlite3.SQLITE_IOERR_WRITE}},
	{"full", storetest.Rule{Kind: storetest.WAL, Op: "xWrite", Nth: 1, Code: sqlite3.SQLITE_FULL}},
}

var walSyncFault = walFault{"sync", storetest.Rule{Kind: storetest.WAL, Op: "xSync", Nth: 1, Code: sqlite3.SQLITE_IOERR_FSYNC}}

func connectFaultCore(t *testing.T, core *store.Store, root string) *storetest.VFS {
	t.Helper()
	v := storetest.RegisterFaultVFS(t, root, faultCoreName)
	saved := core.DB
	db, err := sql.Open("sqlite", v.DSN(url.Values{"mode": {"rw"}, "_pragma": {
		"busy_timeout(5000)", "foreign_keys(1)", "temp_store(2)", "synchronous(FULL)",
	}}))
	if err != nil {
		t.Fatal(err)
	}
	core.DB = db
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		core.DB = saved
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	for pragma, want := range map[string]string{
		"journal_mode": "wal", "synchronous": "2", "fullfsync": "0", "page_size": "4096", "wal_autocheckpoint": "1000",
	} {
		requireFaultValue(t, db, want, "PRAGMA "+pragma)
	}
	return v
}

func requireFaultCode(t *testing.T, err error, want int32) {
	t.Helper()
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code() != int(want) {
		t.Fatalf("want SQLite error %d, got %v", want, err)
	}
}

func requireFaultHit(t *testing.T, v *storetest.VFS, rule storetest.Rule) []storetest.Event {
	t.Helper()
	events := v.Events()
	var hit []storetest.Event
	var matches, syncs int
	for _, e := range events {
		if syncs >= rule.AfterSyncs && e.Kind == rule.Kind && e.Op == rule.Op && (rule.Amount == 0 || e.Amount == rule.Amount) {
			matches++
		}
		if e.Injected {
			hit = append(hit, e)
			if matches != rule.Nth || syncs < rule.AfterSyncs {
				t.Errorf("fault fired at matching call %d (after %d WAL syncs), want %+v", matches, syncs, rule)
			}
		}
		if e.Kind == storetest.WAL && e.Op == "xSync" && e.Code == sqlite3.SQLITE_OK {
			syncs++
		}
	}
	if len(hit) != 1 || hit[0].Kind != rule.Kind || hit[0].Op != rule.Op || hit[0].Code != rule.Code || hit[0].ShortBytes != rule.ShortBytes {
		t.Fatalf("expected exactly one injected %+v, got %+v (trace %+v)", rule, hit, events)
	}
	t.Logf("injected %+v", hit[0])
	return events
}

func requireFaultValue(t *testing.T, db *sql.DB, want string, query string, args ...any) {
	t.Helper()
	var got string
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %q, want %q: %v", query, got, want, err)
	}
}

func readFaultCore(t *testing.T, root string) *sql.DB {
	t.Helper()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(root, faultCoreName), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func reopenFaultCore(t *testing.T, root string) *store.Store {
	t.Helper()
	core, err := store.OpenExisting(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	return core
}

func faultExec(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func faultWALSize(t *testing.T, root string) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, faultCoreName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// Copy the bytes while the writer is idle, before a clean close can checkpoint
// or overwrite an unindexed frame. Absence of -shm forces WAL-index recovery.
func crashFaultCopy(t *testing.T, root string) string {
	t.Helper()
	copyRoot := t.TempDir()
	for _, suffix := range []string{"", "-wal"} {
		name := faultCoreName + suffix
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(copyRoot, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return copyRoot
}

func requireWALCommitFrame(t *testing.T, root string, before int64, events []storetest.Event) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, faultCoreName+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	after := int64(len(raw))
	var frames int
	var expected int64
	for _, e := range events {
		if e.Kind == storetest.WAL && e.Op == "xWrite" && e.Code == sqlite3.SQLITE_OK {
			expected = max(expected, e.Offset+int64(e.Amount))
			if e.Amount == 4096 {
				frames++
			}
		}
		if e.Injected {
			break
		}
	}
	if frames == 0 || after <= before || after != expected {
		t.Fatalf("WAL frames before failed sync=%d size=%d->%d, expected end %d", frames, before, after, expected)
	}
	const header, frame = 32, 24 + 4096
	if (len(raw)-header)%frame != 0 || len(raw) < header+frame || binary.BigEndian.Uint32(raw[len(raw)-frame+4:]) == 0 {
		t.Fatalf("no complete commit-marked frame at the end of the WAL, size=%d", len(raw))
	}
	t.Logf("WAL grew %d bytes across %d frame writes before failed sync; final frame has a commit marker", after-before, frames)
}

func faultTableState(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	tables, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_schema
		WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := tables.Err(); err != nil {
		t.Fatal(err)
	}
	tables.Close()
	snapshot := make(map[string][]string)
	for _, name := range names {
		rows, err := db.QueryContext(t.Context(), `SELECT * FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		values := make([]any, len(cols))
		args := make([]any, len(cols))
		for i := range args {
			args[i] = &values[i]
		}
		var lines []string
		for rows.Next() {
			if err := rows.Scan(args...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%#v", values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		slices.Sort(lines)
		snapshot[name] = lines
	}
	return snapshot
}

func requireFaultSnapshot(t *testing.T, db *sql.DB, want map[string][]string) {
	t.Helper()
	got := faultTableState(t, db)
	if !reflect.DeepEqual(got, want) {
		for name, rows := range want {
			if !slices.Equal(got[name], rows) {
				t.Errorf("table %s mismatch: got %v, want %v", name, got[name], rows)
			}
		}
		t.Fatalf("core table state changed unexpectedly (%d vs %d tables)", len(got), len(want))
	}
}

func openFaultJournal(t *testing.T, core *store.Store, dir string) *Journal {
	t.Helper()
	return &Journal{
		Dir: dir, SegmentBytes: DefaultSegmentBytes, Cap: DefaultJournalCap, Now: func() time.Time { return receivedAt },
		Processed: func() (store.TelemetryCursor, error) {
			return core.TelemetryCursorPosition(context.Background())
		},
	}
}

func faultSettle(t *testing.T, core *store.Store, now time.Time) *Reconciler {
	t.Helper()
	return &Reconciler{Store: core, Journal: &Journal{}, Now: func() time.Time { return now }}
}

const ioOrdinaryThread = "io-fault-ordinary"

func stageFaultOrdinary(t *testing.T, core *store.Store) {
	t.Helper()
	importRecords(t, core, exportBody(codexResource, completed(ioOrdinaryThread, "10", "2")))
	recordInventory(t, core, "io-fault-ordinary-after", receivedAt.Add(time.Second))
}

func requireFaultOrdinary(t *testing.T, db *sql.DB, paid bool) {
	t.Helper()
	want := "[0,0,0,0]"
	if paid {
		want = "[1,10,2,1]"
	}
	requireFaultValue(t, db, want, `SELECT json_array(count(*),coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0),
		(SELECT count(*) FROM telemetry_contributions JOIN telemetry_observations USING(observation_key) WHERE thread_id=?1))
		FROM usage_events WHERE session_id=?1`, ioOrdinaryThread)
}
