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
