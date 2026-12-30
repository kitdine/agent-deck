package adaptertest

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	native "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/klauspost/compress/zstd"
)

var builtinFixtures = map[sourceid.Client]Fixture{
	sourceid.Codex: {
		Name: "Codex", Client: sourceid.Codex, OtherClient: sourceid.Claude, Install: codexFixture,
		ForcedUsageReplacements: 1,
		Correction: func(r Record) (Record, Record, int64, int64) {
			// A changed vector with the same response ID does not by itself
			// prove a correction of a previously measured Codex response.
			later := amended(r)
			return r, later, r.Input, r.Output
		},
	},
	sourceid.Claude: {
		Name: "Claude", Client: sourceid.Claude, OtherClient: sourceid.Antigravity, Install: claudeFixture,
		ForcedUsageReplacements: 1,
		IndexReplica:            true,
		Correction:              outputCorrection,
	},
	sourceid.Antigravity: {
		Name: "Antigravity", Client: sourceid.Antigravity, OtherClient: sourceid.Codex, Install: antigravityFixture,
		Correction: func(r Record) (Record, Record, int64, int64) {
			later := amended(r)
			// An unobserved output component can be filled under the same
			// step key. A contradictory observed count is not a correction.
			r.Output = 0
			return r, later, later.Input, later.Output
		},
	},
}

func fixtureFor(client sourceid.Client) Fixture {
	return builtinFixtures[client]
}

func amended(r Record) Record {
	r.Revision++
	r.Text += "amended"
	r.Output += 2
	return r
}

func outputCorrection(r Record) (Record, Record, int64, int64) {
	later := amended(r)
	return r, later, later.Input, later.Output
}

func fileCopy(path, header string, encode func(Record) string) Copy {
	return Copy{
		Key: path,
		Write: func(t *testing.T, records ...Record) {
			t.Helper()
			write(t, path, header+joinRecords(records, encode))
		},
		Append: func(t *testing.T, records ...Record) {
			t.Helper()
			native.Append(t, path, joinRecords(records, encode))
		},
		Unknown: func(t *testing.T) { write(t, path, "{}\n") },
		Remove:  func(t *testing.T) { remove(t, path) },
	}
}

func codexFixture(t *testing.T, home, id string) (Copy, Copy) {
	t.Helper()
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cli_version":"0.165.0"}}`+"\n", id, id)
	encode := func(r Record) string {
		at := timestamp(r)
		turn, response := fmt.Sprintf("turn-%d", r.Number), fmt.Sprintf("response-%d", r.Number)
		message := fmt.Sprintf(`{"id":%q,"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}`, response, r.Text)
		return fmt.Sprintf(`{"type":"turn_context","timestamp":%q,"payload":{"turn_id":%q,"root_turn_id":%q,"model":"gpt-5"}}
{"type":"event_msg","timestamp":%q,"payload":{"type":"item_completed","item":%s}}
{"type":"response_item","timestamp":%q,"payload":%s}
{"type":"token_usage_record","timestamp":%q,"payload":{"thread_id":%q,"session_id":%q,"turn_id":%q,"root_turn_id":%q,"response_id":%q,"model":"gpt-5","usage":{"input_tokens":%d,"output_tokens":%d}}}
{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"output_tokens":%d}}}}
`, at, turn, turn, at, message, at, message, at, id, id, turn, turn, response, r.Input, r.Output, at, r.Input, r.Output)
	}
	return fileCopy(filepath.Join(home, ".codex", "sessions", id+".jsonl"), header, encode),
		fileCopy(filepath.Join(home, ".codex", "archived_sessions", id+".jsonl"), header, encode)
}

func claudeFixture(t *testing.T, home, id string) (Copy, Copy) {
	t.Helper()
	encode := func(r Record) string {
		request := ""
		if r.Number%2 == 1 {
			request = fmt.Sprintf(`"requestId":"request-%d",`, r.Number)
		}
		return fmt.Sprintf(`{"type":"assistant","sessionId":%q,"timestamp":%q,%s"message":{"id":"message-%d","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":%q}],"usage":{"input_tokens":%d,"output_tokens":%d}}}`+"\n",
			id, timestamp(r), request, r.Number, r.Text, r.Input, r.Output)
	}
	return fileCopy(filepath.Join(home, ".claude", "projects", "z-active", id+".jsonl"), "", encode),
		fileCopy(filepath.Join(home, ".claude", "projects", "a-copy", id+".jsonl"), "", encode)
}

func antigravityFixture(t *testing.T, home, id string) (Copy, Copy) {
	t.Helper()
	root := native.Roots(t, home)[0]
	path := platform.AntigravityLogPath(root, id, platform.AntigravityPrimaryLog)
	makeCopy := func(root string) Copy {
		physical := platform.AntigravityLogPath(root, id, platform.AntigravityPrimaryLog)
		var summary *sql.DB
		admitted := false
		encode := func(r Record) string {
			output := ""
			if r.Output != 0 {
				output = fmt.Sprintf(`,"output_tokens":%d`, r.Output)
			}
			return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":%q,"model":"gemini-4-carbon-high","input_tokens":%d,"text":%q%s}`+"\n",
				r.Number, native.At, r.Input, r.Text, output)
		}
		copy := fileCopy(physical, "", encode)
		return Copy{
			Key: path,
			Write: func(t *testing.T, records ...Record) {
				t.Helper()
				if summary == nil {
					summary = native.Summary(t, root, false)
				}
				if !admitted {
					native.Row(t, summary, id, "", "")
					admitted = true
				}
				copy.Write(t, records...)
			},
			Append:  copy.Append,
			Unknown: copy.Unknown,
			Remove: func(t *testing.T) {
				t.Helper()
				if _, err := summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id=?", id); err != nil {
					t.Fatal(err)
				}
				admitted = false
				copy.Remove(t)
			},
		}
	}
	return makeCopy(root), makeCopy(native.ACPRoot(t, home, "conformance-fixture"))
}

func timestamp(r Record) string {
	return Clock().Add(time.Duration(10*r.Number+r.Revision) * time.Second).Format(time.RFC3339)
}

func writeCompressed(t *testing.T, path string, content []byte) {
	t.Helper()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	write(t, path, string(encoder.EncodeAll(content, nil)))
}

// UsageOnlyFixtures are sources without a session index. Their synthetic
// storage is independent of any installed client.
func UsageOnlyFixtures() []Fixture {
	return []Fixture{
		{Name: "DBSession", Client: sourceid.OpenCode, OtherClient: sourceid.Codex,
			Install: databaseFixture, Correction: outputCorrection},
		{Name: "Sidecar", Client: sourceid.Claude, OtherClient: sourceid.Codex, Install: sidecarFixture, ForcedUsageReplacements: 1,
			Correction: func(r Record) (Record, Record, int64, int64) {
				// A rewritten return does not prove that the counted one was wrong.
				return r, amended(r), r.Input, r.Output
			}},
	}
}

// sidecarFixture writes the model calls Claude Code records beside a session.
func sidecarFixture(t *testing.T, home, id string) (Copy, Copy) {
	t.Helper()
	encode := func(r Record) string {
		sent := fmt.Sprintf("sent-%d-%d", r.Number, r.Revision)
		return fmt.Sprintf(`{"type":"attachment","uuid":%q,"parentUuid":null,"sessionId":%q,"timestamp":%q,"version":"2.1.0","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}`+"\n",
			sent, id, timestamp(r)) +
			fmt.Sprintf(`{"type":"attachment","uuid":"came-%d-%d","parentUuid":%q,"sessionId":%q,"timestamp":%q,"version":"2.1.0","attachment":{"type":"model_call","source":"compact","came":{"requestId":"request-%d","isAnswered":true,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}}`+"\n",
				r.Number, r.Revision, sent, id, timestamp(r), r.Number, r.Input, r.Output)
	}
	path := func(project string) string {
		return filepath.Join(home, ".claude", "projects", project, id, "subagents", "model-calls", "calls.jsonl.record")
	}
	return fileCopy(path("z-active"), "", encode), fileCopy(path("a-copy"), "", encode)
}

func databaseFixture(t *testing.T, home, id string) (Copy, Copy) {
	t.Helper()
	key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, "fixture-lineage", id)
	if err != nil {
		t.Fatal(err)
	}
	makeCopy := func(representation string) Copy {
		path := filepath.Join(home, "synthetic-"+representation+".db")
		put := func(t *testing.T, reset bool, records ...Record) {
			t.Helper()
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("CREATE TABLE IF NOT EXISTS fixture_records (id INTEGER PRIMARY KEY, session TEXT, revision INTEGER, input INTEGER, output INTEGER)")
			if reset {
				exec("DELETE FROM fixture_records")
			}
			for _, r := range records {
				exec("INSERT INTO fixture_records VALUES (?,?,?,?,?)", r.Number, id, r.Revision, r.Input, r.Output)
			}
		}
		return Copy{Key: key.Stored, Write: func(t *testing.T, records ...Record) { put(t, true, records...) },
			Append: func(t *testing.T, records ...Record) { put(t, false, records...) },
			Unknown: func(t *testing.T) {
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.ExecContext(t.Context(), "DROP TABLE fixture_records"); err != nil {
					t.Fatal(err)
				}
			}, Remove: func(t *testing.T) { remove(t, path) }}
	}
	return makeCopy("active"), makeCopy("archive")
}
