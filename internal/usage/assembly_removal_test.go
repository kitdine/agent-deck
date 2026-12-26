package usage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// i3aColumns sums the eight token columns of one client session.
func i3aColumns(t *testing.T, db *store.Store, client, session string) (int, [8]int) {
	t.Helper()
	var rows int
	var v [8]int
	if err := db.DB.QueryRow(`SELECT count(*),COALESCE(sum(input_tokens),0),COALESCE(sum(cached_input_tokens),0),COALESCE(sum(output_tokens),0),
	  COALESCE(sum(cache_read_tokens),0),COALESCE(sum(cache_creation_tokens),0),COALESCE(sum(cache_write_tokens),0),
	  COALESCE(sum(cache_write_5m_tokens),0),COALESCE(sum(cache_write_1h_tokens),0)
	  FROM usage_events WHERE client=? AND session_id=?`, client, session).Scan(&rows, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); err != nil {
		t.Fatal(err)
	}
	return rows, v
}

// TestI3AssemblyRemovalRetainsUsage removes counted input from a source in
// every way a client can, with no replacement fact, and rescans. Counted usage
// is never withdrawn: the session keeps one fact of 10 input tokens.
func TestI3AssemblyRemovalRetainsUsage(t *testing.T) {
	const (
		meta  = `{"type":"session_meta","payload":{"session_id":"i3-removal"}}` + "\n"
		turn  = `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n"
		usage = `{"type":"event_msg","timestamp":"2026-07-15T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10}}}}` + "\n"
	)
	ten := [8]int{10}
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, db *store.Store, home, path string)
	}{
		{"wholeSourceMissing", func(t *testing.T, db *store.Store, home, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"moved", func(t *testing.T, db *store.Store, home, path string) {
			moved := filepath.Join(home, ".codex", "sessions", "2026", "07", "15", "moved.jsonl")
			if err := os.MkdirAll(filepath.Dir(moved), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
		}},
		{"archived", func(t *testing.T, db *store.Store, home, path string) {
			archived := filepath.Join(home, ".codex", "archived_sessions", "i3-removal.jsonl")
			if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, archived); err != nil {
				t.Fatal(err)
			}
		}},
		{"lineErased", func(t *testing.T, db *store.Store, home, path string) {
			if err := os.WriteFile(path, []byte(meta+turn), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"truncated", func(t *testing.T, db *store.Store, home, path string) {
			if err := os.WriteFile(path, []byte(meta+turn+usage[:len(usage)/2]), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"erasedThenRestored", func(t *testing.T, db *store.Store, home, path string) {
			if err := os.WriteFile(path, []byte(meta+turn), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(db, home).Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(meta+turn+usage), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			t.Setenv("HOME", home)
			path := filepath.Join(home, ".codex", "sessions", "i3-removal.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(meta+turn+usage), 0o600); err != nil {
				t.Fatal(err)
			}
			db := i3aStore(t, home)
			service := New(db, home)
			if _, err := service.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			if rows, got := i3aColumns(t, db, "codex", "i3-removal"); rows != 1 || got != ten {
				t.Fatalf("initial rows=%d columns=%v", rows, got)
			}
			tc.change(t, db, home, path)
			for pass := range 2 {
				if _, err := New(db, home).Scan(context.Background()); err != nil {
					t.Fatal(err)
				}
				if rows, got := i3aColumns(t, db, "codex", "i3-removal"); rows != 1 || got != ten {
					t.Fatalf("pass %d: rows=%d columns=%v, want 1 row of %v", pass, rows, got, ten)
				}
				if n := identityCount(t, &Service{Store: db}, `SELECT count(*) FROM usage_events`); n != 1 {
					t.Fatalf("pass %d: %d events in the ledger", pass, n)
				}
			}
		})
	}

	// The Antigravity summary row leaves first, then the whole step log. This
	// is a summary deletion followed by a missing source, not the deletion of
	// one metered record from a readable database: see generationRecordDeleted.
	t.Run("summaryRowThenLogRemoved", func(t *testing.T) {
		home, state := t.TempDir(), t.TempDir()
		t.Setenv("HOME", home)
		roots := fixture.Roots(t, home)
		summary := fixture.Summary(t, roots[0], false)
		fixture.Row(t, summary, "i3-db", "", "")
		path := fixture.Log(t, roots[0], "i3-db", platform.AntigravityPrimaryLog, fixture.Planner(1, 12, ""))
		db, err := store.Open(t.Context(), state)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		scan := func(readFailure bool) {
			t.Helper()
			service := New(db, home)
			service.MachineIdentity = func(context.Context) (string, error) { return "fixture-machine-salt", nil }
			if _, err := service.Scan(t.Context()); err != nil && !(readFailure && ingest.IsSourceReadError(err)) {
				t.Fatal(err)
			}
		}
		check := func(step string) {
			t.Helper()
			var rows, input, read, output int
			if err := db.DB.QueryRow(`SELECT count(*),COALESCE(sum(input_tokens),0),COALESCE(sum(cache_read_tokens),0),COALESCE(sum(output_tokens),0)
			  FROM usage_events WHERE client='antigravity'`).Scan(&rows, &input, &read, &output); err != nil {
				t.Fatal(err)
			}
			// fixture.Planner(1, 12, "") reports 12 input, 7 cache read, 3 output.
			if rows != 1 || input != 12 || read != 7 || output != 3 {
				t.Fatalf("%s: rows=%d input=%d read=%d output=%d", step, rows, input, read, output)
			}
		}
		scan(false)
		check("initial")
		if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='i3-db'"); err != nil {
			t.Fatal(err)
		}
		// A log without its summary row is an unreadable source, not a removal.
		scan(true)
		check("summary deleted")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		scan(false)
		check("log deleted")
		scan(false)
		check("rescan")
	})
}

// TestI3AssemblyRemovalDatabaseRecordDeleted deletes one of two metered
// generation records from a still readable Antigravity conversation database.
// The transcript names the two planner responses without counts; each count
// and model was read from its generation record. Both counted requests stay,
// by key and columns, and restoring the record changes nothing.
func TestI3AssemblyRemovalDatabaseRecordDeleted(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	const id, model = "i3-generations", "claude-opus-4-6-thinking"
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), id, "", "")
	log := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":%q,"tool_calls":[{"name":"read_file","id":"first-tool"}]}`+"\n"+
		`{"type":"PLANNER_RESPONSE","step_index":2,"created_at":%q,"model":"MODEL_UNKNOWN","tool_calls":[{"name":"read_file","id":"second-tool"}]}`+"\n", fixture.At, fixture.At)
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, log)
	conversation := fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3), fixture.Generation(2, model, 22, 8, 4))
	db, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scan := func() {
		t.Helper()
		if _, err := New(db, home).Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	// event_id -> model and input, cached_input, output, cache_read,
	// cache_creation, cache_write, cache_write_5m, cache_write_1h.
	want := map[string]string{
		"1": model + " 11,0,3,7,0,0,0,0",
		"2": model + " 22,0,4,8,0,0,0,0",
	}
	check := func(step string) {
		t.Helper()
		rows, err := db.DB.Query(`SELECT event_id, model||' '||printf('%d,%d,%d,%d,%d,%d,%d,%d',input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,
		  cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens) FROM usage_events WHERE client='antigravity' AND session_id=?`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]string{}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			got[k] = v
		}
		if len(got) != len(want) || got["1"] != want["1"] || got["2"] != want["2"] {
			t.Fatalf("%s: events %v want %v", step, got, want)
		}
		if n := identityCount(t, &Service{Store: db}, `SELECT count(*) FROM usage_events`); n != 2 {
			t.Fatalf("%s: %d events in the ledger", step, n)
		}
	}
	scan()
	check("initial")
	conn, err := sql.Open("sqlite", conversation)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`DELETE FROM gen_metadata WHERE idx=(SELECT max(idx) FROM gen_metadata)`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := conn.QueryRow(`SELECT count(*) FROM gen_metadata`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("readable database keeps %d records: %v", left, err)
	}
	scan()
	check("record deleted")
	// A transcript rewrite replays the source against the remaining record.
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, "\n"+log)
	scan()
	check("replayed without the record")
	if _, err := conn.Exec(`INSERT INTO gen_metadata(data) VALUES (?)`, fixture.Generation(2, model, 22, 8, 4)); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, root, id, platform.AntigravityPrimaryLog, log)
	scan()
	check("record restored")
}

func i3aStore(t *testing.T, home string) *store.Store {
	t.Helper()
	root := filepath.Join(filepath.Dir(home), "state")
	db, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
