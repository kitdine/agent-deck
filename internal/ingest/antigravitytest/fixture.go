// Package antigravitytest creates synthetic native artifacts inside test homes.
package antigravitytest

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kitdine/agent-deck/internal/platform"
	_ "modernc.org/sqlite"
)

const At = "2026-11-20T08:00:00Z"

const Schema = `CREATE TABLE conversation_summaries (
conversation_id TEXT PRIMARY KEY, workspace_uris TEXT, project_id TEXT, app_data_dir TEXT,
last_modified_time TEXT, last_user_input_time TEXT, step_count INTEGER, status TEXT,
parent_conversation_id TEXT, nesting_depth INTEGER, agent_name TEXT, title TEXT, preview TEXT
)`

func Roots(t testing.TB, home string) [3]string {
	t.Helper()
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	return paths.Roots()
}

// ACPContainer returns the physical T3 Antigravity ACP container of home.
func ACPContainer(t testing.TB, home string) string {
	t.Helper()
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	return paths.ACPContainer()
}

// ACPRoot creates the data root of one synthetic ACP instance and returns its
// physical path. The instance name is fictional and appears only in the
// directory name; callers must never write it into synthetic content.
func ACPRoot(t testing.TB, home, instance string) string {
	t.Helper()
	root := filepath.Join(ACPContainer(t, home), instance, platform.AntigravityACPRootName)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

// RowAt inserts one summary row with explicit workspace and project fields.
// An empty workspace stores NULL, so the row has no project of its own.
func RowAt(t testing.TB, db *sql.DB, id, dataDir, workspace, projectID string) {
	t.Helper()
	var uris any
	if workspace != "" {
		uris = `["file://` + workspace + `"]`
	}
	_, err := db.Exec(`INSERT INTO conversation_summaries(conversation_id, workspace_uris, project_id, app_data_dir,
last_modified_time, last_user_input_time, step_count, status, title, preview) VALUES(?,?,?,?,?,?,?,?,?,?)`, id,
		uris, projectID, dataDir, At, At, 4, "idle", "", "FauxPreviewPrivate")
	if err != nil {
		t.Fatal(err)
	}
}

// MarkBrainUpdate stores the dedicated BRAIN_UPDATE trajectory descriptor for
// a root summary row, adding the raw_summary column when it is missing.
func MarkBrainUpdate(t testing.TB, db *sql.DB, id string) {
	t.Helper()
	var present int
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_xinfo('conversation_summaries') WHERE name='raw_summary'").Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present == 0 {
		if _, err := db.Exec("ALTER TABLE conversation_summaries ADD COLUMN raw_summary BLOB"); err != nil {
			t.Fatal(err)
		}
	}
	raw := append(ProtoBytes(17, ProtoBytes(6, []byte(id))), ProtoUint(22, 16)...)
	if _, err := db.Exec("UPDATE conversation_summaries SET raw_summary=? WHERE conversation_id=?", raw, id); err != nil {
		t.Fatal(err)
	}
}

func Summary(t testing.TB, root string, wal bool) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, platform.AntigravitySummaryDB))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if wal {
		if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func Row(t testing.TB, db *sql.DB, id, dataDir, title string) {
	t.Helper()
	_, err := db.Exec("INSERT INTO conversation_summaries VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)", id,
		`["file://localhost/synthetic/project"]`, "synthetic-project", dataDir, At, At, 4, "idle",
		nil, nil, nil, title, "FauxPreviewPrivate")
	if err != nil {
		t.Fatal(err)
	}
}

func Log(t testing.TB, root, id, name, data string) string {
	t.Helper()
	path := platform.AntigravityLogPath(root, id, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func Append(t testing.TB, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(data)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func Planner(step, input int, suffix string) string {
	return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":%q,"model":"gemini-4-carbon-high","input_tokens":%d,"cache_read_tokens":7,"output_tokens":3%s}`+"\n",
		step, At, input, suffix)
}

const GenerationSchema = `CREATE TABLE gen_metadata (
idx INTEGER PRIMARY KEY, data BLOB, size INTEGER NOT NULL DEFAULT 0
)`

func Conversation(t testing.TB, root, id string, blobs ...[]byte) string {
	t.Helper()
	path := platform.AntigravityConversationDB(root, id, "")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(GenerationSchema); err != nil {
		t.Fatal(err)
	}
	for _, blob := range blobs {
		if _, err := db.Exec("INSERT INTO gen_metadata(data) VALUES (?)", blob); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func ProtoBytes(field uint64, data []byte) []byte {
	buf := binary.AppendUvarint(nil, field<<3|2)
	buf = binary.AppendUvarint(buf, uint64(len(data)))
	return append(buf, data...)
}

func ProtoUint(field, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, field<<3), value)
}

func Generation(step int, model string, input, cache, output uint64) []byte {
	usage := append(ProtoUint(2, input), ProtoUint(5, cache)...)
	usage = append(usage, ProtoUint(3, output)...)
	body := ProtoBytes(4, usage)
	body = append(body, ProtoBytes(19, []byte(model))...)
	pair := append(ProtoBytes(1, []byte("last_step_index")), ProtoBytes(2, []byte(strconv.Itoa(step-1)))...)
	return ProtoBytes(1, append(body, ProtoBytes(20, pair)...))
}
