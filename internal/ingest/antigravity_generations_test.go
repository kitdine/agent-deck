package ingest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func generationPair(key, value string) []byte {
	return fixture.ProtoBytes(20, append(fixture.ProtoBytes(1, []byte(key)), fixture.ProtoBytes(2, []byte(value))...))
}

func TestDecodeAntigravityGeneration(t *testing.T) {
	usage := fixture.ProtoBytes(4, []byte{2 << 3, 11, 5 << 3, 7, 3 << 3, 3})
	step := generationPair("last_step_index", "41")
	body := slices.Concat(usage, step, generationPair("model_enum", "MODEL_PLACEHOLDER_M26"),
		fixture.ProtoBytes(19, []byte("gemini-gateway")), fixture.ProtoBytes(21, []byte("Gemini 3.8 Flash (High)")))
	full := fixture.ProtoBytes(1, body)
	unknown := []byte{
		7 << 3, 123,
		7<<3 | 1, 1, 2, 3, 4, 5, 6, 7, 8,
		7<<3 | 2, 2, 'x', 'y',
		7<<3 | 5, 1, 2, 3, 4,
	}
	with := func(extra ...byte) []byte { return fixture.ProtoBytes(1, slices.Concat(body, extra)) }
	overflow := fixture.Generation(42, "", 1<<62-1, 1<<62-1, 2)
	want := antigravityGeneration{"claude-opus-4-6-thinking", 11, 7, 3, false}
	for _, tt := range []struct {
		name string
		data []byte
		want antigravityGeneration
		ok   bool
	}{
		{"full", full, want, true},
		{"unknown wire fields", with(unknown...), want, true},
		{"omitted counts are zero", fixture.ProtoBytes(1, slices.Concat(step, fixture.ProtoBytes(4, nil))), antigravityGeneration{}, true},
		{"max total", fixture.Generation(42, "", math.MaxInt64-2, 1, 1), antigravityGeneration{"", math.MaxInt64 - 2, 1, 1, false}, true},
		{"no usage", fixture.ProtoBytes(1, step), antigravityGeneration{}, false},
		{"no step", fixture.ProtoBytes(1, usage), antigravityGeneration{}, false},
		{"negative step", with(generationPair("last_step_index", "-1")...), antigravityGeneration{}, false},
		{"non-numeric step", with(generationPair("last_step_index", "foo")...), antigravityGeneration{}, false},
		{"truncated", full[:len(full)-1], antigravityGeneration{}, false},
		{"unknown wire type", with(7<<3 | 6), antigravityGeneration{}, false},
		{"start group", with(7<<3 | 3), antigravityGeneration{}, false},
		{"end group", with(7<<3 | 4), antigravityGeneration{}, false},
		{"oversized varint", with(append([]byte{7 << 3}, bytes.Repeat([]byte{0x80}, 10)...)...), antigravityGeneration{}, false},
		{"wrong body wire", slices.Concat(full, fixture.ProtoUint(1, 0)), antigravityGeneration{}, false},
		{"malformed repeated body", slices.Concat(full, fixture.ProtoBytes(1, []byte{0})), antigravityGeneration{}, false},
		{"wrong usage wire", with(fixture.ProtoUint(4, 1)...), antigravityGeneration{}, false},
		{"wrong gateway wire", with(fixture.ProtoUint(19, 1)...), antigravityGeneration{}, false},
		{"wrong display wire", with(fixture.ProtoUint(21, 1)...), antigravityGeneration{}, false},
		{"wrong pair wire", with(fixture.ProtoUint(20, 1)...), antigravityGeneration{}, false},
		{"wrong pair key wire", with(fixture.ProtoBytes(20, fixture.ProtoUint(1, 1))...), antigravityGeneration{}, false},
		{"wrong pair value wire", with(fixture.ProtoBytes(20, fixture.ProtoUint(2, 1))...), antigravityGeneration{}, false},
		{"malformed metadata", with(fixture.ProtoBytes(20, []byte{2<<3 | 2, 5, 'x'})...), antigravityGeneration{}, false},
		{"malformed repeated usage", with(fixture.ProtoBytes(4, []byte{2 << 3, 0x80})...), antigravityGeneration{}, false},
		{"wrong count wire", fixture.ProtoBytes(1, slices.Concat(step, fixture.ProtoBytes(4, fixture.ProtoBytes(2, nil)))), antigravityGeneration{}, false},
		{"wrong fixed count wire", fixture.ProtoBytes(1, slices.Concat(step, fixture.ProtoBytes(4, []byte{5<<3 | 5, 0, 0, 0, 0}))), antigravityGeneration{}, false},
		{"total overflow", overflow, antigravityGeneration{}, false},
		{"single overflow", fixture.Generation(42, "", 1<<63, 0, 0), antigravityGeneration{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			step, got, ok := decodeAntigravityGeneration(tt.data)
			if ok != tt.ok || ok && (step != 42 || got != tt.want) {
				t.Fatalf("decoded (%d, %+v, %t), want step 42 and (%+v, %t) when valid", step, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestAntigravityGenerationModel(t *testing.T) {
	for _, tt := range []struct{ label, enum, gateway, display, want string }{
		{"known enum", "MODEL_PLACEHOLDER_M26", "gemini-gateway", "Gemini 3.8 Flash (High)", "claude-opus-4-6-thinking"},
		{"Gemini display", "MODEL_UNKNOWN", "gateway", "Gemini 3.8 Flash (High)", "gemini-3.8-flash-high"},
		{"Claude display", "", "gateway", "Claude Opus 4.6 (Thinking)", "claude-opus-4-6-thinking"},
		{"GPT display", "", "gateway", "GPT-OSS 120B (Medium)", "gpt-oss-120b-medium"},
		{"Orchestrator role", "", "gateway", "Orchestrator (Argon)", "gateway"},
		{"Flash role", "", "gateway", "Gemini Flash", "gateway"},
		{"enum gateway", "", "MODEL_PLACEHOLDER_M26", "", ""},
		{"invalid gateway", "", "bad model!", "", ""},
	} {
		t.Run(tt.label, func(t *testing.T) {
			if got := antigravityGenerationModel(tt.enum, tt.gateway, tt.display); got != tt.want {
				t.Fatalf("generation model = %q, want %q", got, tt.want)
			}
		})
	}
}

func generationPaths(t *testing.T) (platform.AntigravityPaths, string, string) {
	t.Helper()
	home := t.TempDir()
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	return paths, paths.Roots()[0], home
}

func TestAntigravityGenerationDatabase(t *testing.T) {
	paths, root, _ := generationPaths(t)
	id := "generation"
	agree := fixture.Generation(2, "claude-gateway", 11, 7, 3)
	disagree := fixture.Generation(2, "gemini-gateway", 11, 7, 3)
	kept := fixture.Generation(3, "claude-gateway", 11, 7, 3)
	oversized := append(fixture.Generation(4, "claude-gateway", 11, 7, 3), fixture.ProtoBytes(7, make([]byte, antigravityGenerationLimit))...)
	file := fixture.Conversation(t, root, id, agree, agree, disagree, agree, kept, kept, oversized)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, status, _ := antigravityGenerations(t.Context(), paths, root, id, nil)
	if len(got) != 2 || !got[2].disputed || got[3] != (antigravityGeneration{"claude-gateway", 11, 7, 3, false}) || status.retry() {
		t.Fatalf("generations = %v retry=%t, want disputed step 2 and usable step 3", got, status.retry())
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("source database changed: %v", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(file + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("native sidecar %s appeared: %v", suffix, err)
		}
	}
	for _, bad := range []string{"missing", "oversized", "non-SQLite", "no-table", "wrong-column", "view", "virtual-column", "stored-generated-column"} {
		t.Run(bad, func(t *testing.T) {
			dbPath := platform.AntigravityConversationDB(root, bad, "")
			switch bad {
			case "missing":
			case "oversized":
				generationWrite(t, dbPath, nil)
				if err := os.Truncate(dbPath, antigravityConversationLimit+1); err != nil {
					t.Fatal(err)
				}
			case "non-SQLite":
				generationWrite(t, dbPath, []byte("not SQLite"))
			default:
				schema := map[string]string{
					"no-table":                "CREATE TABLE other (raw BLOB)",
					"wrong-column":            "CREATE TABLE gen_metadata (raw BLOB)",
					"view":                    "CREATE TABLE other (raw BLOB); CREATE VIEW gen_metadata AS SELECT raw AS data FROM other",
					"virtual-column":          "CREATE TABLE gen_metadata (raw BLOB, data BLOB AS (raw) VIRTUAL)",
					"stored-generated-column": "CREATE TABLE gen_metadata (raw BLOB, data BLOB AS (raw) STORED)",
				}[bad]
				db, err := sql.Open("sqlite", dbPath)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(schema); err != nil {
					t.Fatal(err)
				}
				if bad == "view" || bad == "virtual-column" || bad == "stored-generated-column" {
					table := "gen_metadata"
					if bad == "view" {
						table = "other"
					}
					if _, err := db.Exec("INSERT INTO "+table+"(raw) VALUES (?)", agree); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, status, validate := antigravityGenerations(t.Context(), paths, root, bad, nil)
			if len(got) != 0 || status.retry() || validate != nil || (status == antigravityGenerationMissing) != (bad == "missing") {
				t.Fatalf("%s: got %v status=%d validator=%t, want a permanent miss", bad, got, status, validate != nil)
			}
		})
	}
}

func generationWALWriter(t *testing.T, path string) *sql.DB {
	t.Helper()
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	writer.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0"} {
		if _, err := writer.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return writer
}

func TestAntigravityGenerationCommittedWAL(t *testing.T) {
	paths, root, _ := generationPaths(t)
	path := fixture.Conversation(t, root, "wal")
	writer := generationWALWriter(t, path)
	record := fixture.Generation(1, "gemini-gateway", 11, 7, 3)
	if _, err := writer.Exec("INSERT INTO gen_metadata(data) VALUES (?)", record); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		before[suffix] = data
	}
	got, status, _ := antigravityGenerations(t.Context(), paths, root, "wal", nil)
	if len(got) != 1 || got[1] != (antigravityGeneration{"gemini-gateway", 11, 7, 3, false}) || status.retry() {
		t.Fatalf("committed WAL generations = %v retry=%t", got, status.retry())
	}
	for suffix, want := range before {
		got, err := os.ReadFile(path + suffix)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("native file %q changed: %v", suffix, err)
		}
	}
}

func TestAntigravityGenerationSnapshot(t *testing.T) {
	for _, mode := range []string{"journal present", "sidecar appears", "journal appears", "sidecar replaced", "sidecar removed", "database replaced", "cancelled", "copy error"} {
		t.Run(mode, func(t *testing.T) {
			paths, root, _ := generationPaths(t)
			path := fixture.Conversation(t, root, "snapshot", fixture.Generation(1, "gemini-gateway", 11, 7, 3))
			if mode == "journal present" {
				generationWrite(t, path+"-journal", nil)
				got, status, validate := antigravityGenerations(t.Context(), paths, root, "snapshot", nil)
				if len(got) != 0 || !status.retry() || validate != nil {
					t.Fatalf("with rollback journal: %v retry=%t validator=%t, want transient miss", got, status.retry(), validate != nil)
				}
				return
			}
			if mode == "sidecar replaced" || mode == "sidecar removed" {
				generationWrite(t, path+"-wal", []byte("old"))
			}
			before, err := observeAntigravityConversation(paths, path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			target := filepath.Join(t.TempDir(), "private.db")
			switch mode {
			case "sidecar appears":
				generationWrite(t, path+"-wal", nil)
			case "journal appears":
				generationWrite(t, path+"-journal", nil)
			case "sidecar replaced":
				generationWrite(t, path+"-replacement", []byte("new"))
				if err := os.Chtimes(path+"-replacement", before[1].ModTime(), before[1].ModTime()); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+"-replacement", path+"-wal"); err != nil {
					t.Fatal(err)
				}
			case "sidecar removed":
				if err := os.Remove(path + "-wal"); err != nil {
					t.Fatal(err)
				}
			case "database replaced":
				replacement := fixture.Conversation(t, root, "replacement")
				if err := os.Rename(replacement, path); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
				if got, status, _ := antigravityGenerations(ctx, paths, root, "snapshot", nil); len(got) != 0 || !status.retry() {
					t.Fatalf("cancelled snapshot: %v retry=%t", got, status.retry())
				}
			case "copy error":
				generationWrite(t, target, nil)
			}
			if err := copyAntigravityConversationSnapshot(ctx, paths, path, target, before, nil); err == nil {
				t.Fatalf("copied an unproven snapshot after %s", mode)
			}
		})
	}
}

func generationWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

const generationLogID = "generation"

func generationLog(t *testing.T, root, data string) string {
	t.Helper()
	fixture.Row(t, fixture.Summary(t, root, false), generationLogID, "", "")
	return fixture.Log(t, root, generationLogID, platform.AntigravityPrimaryLog, data)
}

func generationSource(t *testing.T, home string) Source {
	t.Helper()
	for _, source := range nativeSources(t, home) {
		if source.Native != nil && source.Native.Summary.ID == generationLogID {
			return source
		}
	}
	t.Fatal("generation source missing")
	return Source{}
}

func generationPlanner(step int, fields string) string {
	return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":%q%s}`+"\n", step, fixture.At, fields)
}

func generationRead(t *testing.T, source Source, checkpoint AntigravityCheckpoint) ([]AntigravityRecord, AntigravityCapture) {
	t.Helper()
	var records []AntigravityRecord
	capture, err := ResumeAntigravity(t.Context(), source, checkpoint, nil, func(r AntigravityRecord) {
		records = append(records, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	return records, capture
}

func requireGenerationRecord(t *testing.T, r AntigravityRecord, model string, counts ...int64) {
	t.Helper()
	if r.Model != model {
		t.Errorf("step %d model = %q, want %q", *r.Step, r.Model, model)
	}
	parts := []*int64{r.Input, r.CacheRead, r.Output, r.LogicalInput}
	for i, got := range parts {
		if i < len(counts) {
			if got == nil || *got != counts[i] {
				t.Errorf("step %d component %d = %v, want %d", *r.Step, i, got, counts[i])
			}
		} else if got != nil {
			t.Errorf("step %d unexpected component %d: %d", *r.Step, i, *got)
		}
	}
}

const generationCounted = `,"input_tokens":11,"cache_read_tokens":7,"output_tokens":3`
const generationName = "claude-gateway"

func TestAntigravityGenerationPublication(t *testing.T) {
	const named = `,"model":"claude-gateway"`
	const other = "gemini-gateway"
	counts := []int64{11, 7, 3, 18}
	for _, tt := range []struct {
		name, fields, replica     string
		recover, conflict, unused bool
		model                     string
		counts                    []int64
	}{
		{name: "model", fields: generationCounted, model: generationName, counts: counts},
		{name: "counts", fields: named, model: generationName, counts: counts},
		{name: "recovered", recover: true, model: generationName, counts: counts},
		{name: "disagreement", fields: `,"model":"gemini-gateway"`, model: other},
		{name: "replica conflict", replica: `,"model":"gemini-gateway"` + generationCounted, conflict: true},
		{name: "self sufficient", fields: named + generationCounted, unused: true, model: generationName, counts: counts},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths, root, home := generationPaths(t)
			line := generationPlanner(1, tt.fields)
			index := 0
			if tt.recover {
				fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, line)
				line = generationPlanner(0, named+generationCounted) + "torn}\n" + generationPlanner(2, named+generationCounted)
				index = 1
			}
			generationLog(t, root, line)
			if tt.replica != "" {
				generationLog(t, paths.Roots()[1], generationPlanner(1, tt.replica))
			}
			path := fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
			if len(records) <= index || *records[index].Step != 1 || (capture.Recovered == 1) != tt.recover ||
				capture.Conflict != tt.conflict || capture.RetryGenerations || capture.MissingGenerations {
				t.Fatalf("unexpected capture: %+v, records: %+v", capture, records)
			}
			requireGenerationRecord(t, records[index], tt.model, tt.counts...)
			// A different conversation in this root cannot invalidate the capture.
			fixture.Conversation(t, root, "other", fixture.Generation(1, other, 11, 7, 3))
			if err := capture.Validate(); err != nil {
				t.Fatalf("unrelated write: %v", err)
			}
			writer, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if _, err := writer.Exec("UPDATE gen_metadata SET data = ?", fixture.Generation(1, other, 11, 7, 3)); err != nil {
				t.Fatal(err)
			}
			err = capture.Validate()
			if tt.unused {
				if err != nil {
					t.Fatalf("unused database affected a self-sufficient log: %v", err)
				}
			} else if !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("changed generation before publication: got %v, want ErrSourceChanged", err)
			}
		})
	}
}

func TestAntigravityGenerationPublicationDuringDelivery(t *testing.T) {
	_, root, home := generationPaths(t)
	generationLog(t, root, generationPlanner(1, generationCounted))
	path := fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	// The observation must come from the copy, before the consumer runs.
	delivered := false
	_, err = ReadAntigravity(t.Context(), generationSource(t, home), AntigravityCheckpoint{}, func(r AntigravityRecord) {
		requireGenerationRecord(t, r, generationName, 11, 7, 3, 18)
		if _, err := writer.Exec("UPDATE gen_metadata SET data = ?", fixture.Generation(1, "gemini-gateway", 11, 7, 3)); err != nil {
			t.Fatal(err)
		}
		delivered = true
	})
	if !delivered || !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("delivered=%t, read error=%v, want source change after delivery", delivered, err)
	}
}

func TestAntigravityGenerationPublicationWAL(t *testing.T) {
	_, root, home := generationPaths(t)
	generationLog(t, root, generationPlanner(1, `,"model":"claude-gateway"`))
	path := fixture.Conversation(t, root, generationLogID)
	writer := generationWALWriter(t, path)
	if _, err := writer.Exec("INSERT INTO gen_metadata(data) VALUES (?)", fixture.Generation(1, generationName, 11, 7, 3)); err != nil {
		t.Fatal(err)
	}
	stat := func(suffix string) os.FileInfo {
		t.Helper()
		info, err := os.Stat(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
	requireGenerationRecord(t, records[0], generationName, 11, 7, 3, 18)
	main, wal := stat(""), stat("-wal")
	if _, err := writer.Exec("UPDATE gen_metadata SET data = ?", fixture.Generation(1, generationName, 19, 7, 3)); err != nil {
		t.Fatal(err)
	}
	if !sameAntigravityConversationFile(main, stat("")) || stat("-wal").Size() <= wal.Size() {
		t.Fatal("expected a committed WAL append without a main database change")
	}
	if err := capture.Validate(); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("changed WAL before publication: got %v, want ErrSourceChanged", err)
	}
}

func TestAntigravityGenerationCompletion(t *testing.T) {
	for _, tt := range []struct {
		label, input, model string
		withDB              bool
		counts              []int64
	}{
		{"counted match", generationCounted, generationName, true, []int64{11, 7, 3, 18}},
		{"input mismatch", `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`, "", true, []int64{12, 7, 3, 19}},
		{"cache mismatch", `,"input_tokens":11,"cache_read_tokens":8,"output_tokens":3`, "", true, []int64{11, 8, 3, 19}},
		{"output mismatch", `,"input_tokens":11,"cache_read_tokens":7,"output_tokens":4`, "", true, []int64{11, 7, 4, 18}},
		{"named and counted", `,"model":"gemini-transcript"` + generationCounted, "gemini-transcript", true, []int64{11, 7, 3, 18}},
		{"known enum", `,"model":"MODEL_PLACEHOLDER_M26"` + generationCounted, "claude-opus-4-6-thinking", false, []int64{11, 7, 3, 18}},
		{"unknown enum without generation", `,"model":"MODEL_UNKNOWN"` + generationCounted, "MODEL_UNKNOWN", false, []int64{11, 7, 3, 18}},
		{"unknown enum with matching generation", `,"model":"MODEL_UNKNOWN"` + generationCounted, generationName, true, []int64{11, 7, 3, 18}},
		{"unknown enum with mismatched generation", `,"model":"MODEL_UNKNOWN","input_tokens":9,"cache_read_tokens":7,"output_tokens":3`, "MODEL_UNKNOWN", true, []int64{9, 7, 3, 16}},
		{"partial counts", `,"input_tokens":9`, "", true, []int64{9}},
		{"zero counted responses", "", generationName, true, []int64{11, 7, 3, 18}},
		{"consistent named and uncounted", `,"model":"claude-gateway"`, generationName, true, []int64{11, 7, 3, 18}},
		{"conflicting named and uncounted", `,"model":"gemini-transcript"`, "gemini-transcript", true, nil},
		{"conflicting known enum and uncounted", `,"model":"MODEL_PLACEHOLDER_M26"`, "claude-opus-4-6-thinking", true, nil},
	} {
		t.Run(tt.label, func(t *testing.T) {
			_, root, home := generationPaths(t)
			generationLog(t, root, generationPlanner(1, tt.input))
			if tt.withDB {
				fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			}
			records, _ := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
			if len(records) != 1 {
				t.Fatalf("got %d records, want one", len(records))
			}
			requireGenerationRecord(t, records[0], tt.model, tt.counts...)
		})
	}
}

func TestAntigravityGenerationVerifiesAllCountedOccurrences(t *testing.T) {
	for _, tt := range []struct {
		name, primary, full string
		want                bool
	}{
		{"agrees", generationPlanner(1, generationCounted), "", true},
		{"counted step without a generation", generationPlanner(2, generationCounted), "", true},
		{"contradiction", generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`), "", false},
		{"later occurrence before checkpoint", generationPlanner(1, generationCounted) + generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`), "", false},
		{"exact field names", generationPlanner(1, `,"input_tokens":12,"Input_tokens":11,"cache_read_tokens":7,"output_tokens":3,"Type":"IGNORED"`), "", false},
		{"recovered agrees", generationPlanner(0, generationCounted) + "torn}\n" + generationPlanner(2, generationCounted), generationPlanner(1, generationCounted), true},
		{"recovered disagrees", generationPlanner(0, generationCounted) + "torn}\n" + generationPlanner(2, generationCounted), generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`), false},
		{"later occurrence in recovery log", generationPlanner(0, generationCounted) + "torn}\n" + generationPlanner(2, generationCounted), generationPlanner(1, generationCounted) + generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`), false},
		{"unused sibling", generationPlanner(1, generationCounted), generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, root, home := generationPaths(t)
			log := generationLog(t, root, tt.primary)
			if tt.full != "" {
				fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, tt.full)
			}
			fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3), fixture.Generation(3, generationName, 11, 7, 3))
			source := generationSource(t, home)
			_, first := generationRead(t, source, AntigravityCheckpoint{})
			fixture.Append(t, log, generationPlanner(3, ""))
			records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{
				Identity: source.Identity, Cursor: first.Cursor, Prefix: first.Prefix,
				CommittedCursor: first.Cursor, CommittedPrefix: first.Prefix,
			})
			if !capture.Append || len(records) != 1 || *records[0].Step != 3 {
				t.Fatalf("expected only appended step: %+v %+v", capture, records)
			}
			if tt.want {
				requireGenerationRecord(t, records[0], generationName, 11, 7, 3, 18)
			} else {
				requireGenerationRecord(t, records[0], "")
			}
		})
	}
}

func TestAntigravityGenerationVerificationFailsClosed(t *testing.T) {
	for _, mode := range []string{"unreadable", "oversized", "changed during lookup", "changing during verification", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			_, root, home := generationPaths(t)
			log := generationLog(t, root, generationPlanner(1, ""))
			if mode == "oversized" {
				if err := os.Truncate(log, antigravityFullLogLimit+1); err != nil {
					t.Fatal(err)
				}
			}
			fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			source := generationSource(t, home)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := antigravityCompletion{ctx: ctx, source: source.Native}
			switch mode {
			case "unreadable":
				if err := os.Remove(log); err != nil {
					t.Fatal(err)
				}
			case "changed during lookup":
				fixture.Append(t, log, generationPlanner(2, generationCounted))
			case "changing during verification":
				_, err := c.readEvidence(source.Native.observation, false, nil, func(AntigravityRecord) {
					fixture.Append(t, log, generationPlanner(2, generationCounted))
				})
				if !errors.Is(err, ErrSourceChanged) {
					t.Fatalf("changing evidence scan returned %v, want source change", err)
				}
				return
			case "cancelled":
				c.loaded = true
				c.generations = map[int64]antigravityGeneration{1: {generationName, 11, 7, 3, false}}
				cancel()
			}
			r := c.complete(antigravityRecord([]byte(generationPlanner(1, "")), 0))
			requireGenerationRecord(t, r, "")
			if !c.checked || c.verified {
				t.Fatalf("incomplete verification treated as success: checked=%t verified=%t", c.checked, c.verified)
			}
		})
	}
}

func TestAntigravityGenerationModelLookupIsLazy(t *testing.T) {
	_, root, home := generationPaths(t)
	generationLog(t, root, generationPlanner(1, generationCounted))
	source := generationSource(t, home)
	db := fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
	// A blocked database would set a retry flag if a fully known response read it.
	generationWrite(t, db+"-journal", nil)
	known, capture := generationRead(t, source, AntigravityCheckpoint{})
	if len(known) != 1 || capture.Conflict || !capture.RetryGenerations {
		t.Fatalf("missing model should try the database: %+v, %+v", known, capture)
	}
	c := antigravityCompletion{ctx: t.Context(), source: source.Native}
	r := antigravityRecord([]byte(generationPlanner(1, `,"model":"gemini-transcript"`+generationCounted)), 0)
	requireGenerationRecord(t, c.complete(r), "gemini-transcript", 11, 7, 3, 18)
	if c.loaded || c.status.retry() {
		t.Fatal("fully named and counted response opened the database")
	}
	if err := os.Remove(db + "-journal"); err != nil {
		t.Fatal(err)
	}
	// A model-only lookup also establishes whole-log model agreement.
	r.Model = ""
	requireGenerationRecord(t, c.complete(r), generationName, 11, 7, 3, 18)
	if !c.loaded || !c.checked {
		t.Fatalf("model-only lookup skipped the whole-log evidence check: loaded=%t checked=%t", c.loaded, c.checked)
	}
}

func TestAntigravityGenerationReplicaModelConflict(t *testing.T) {
	for _, tt := range []struct {
		name, primary, replica, wantModel string
		wantConflict                      bool
		counts                            []int64
	}{
		{"counted conflict", generationCounted, `,"model":"gemini-other"` + generationCounted, "", true, []int64{11, 7, 3, 18}},
		{"uncounted conflict", "", `,"model":"gemini-other"` + generationCounted, "", true, nil},
		{"agreeing replica", "", `,"model":"claude-gateway"` + generationCounted, generationName, false, []int64{11, 7, 3, 18}},
		{"count conflict after completion", "", `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`, "", true, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths, cli, home := generationPaths(t)
			app := paths.Roots()[1]
			log := generationLog(t, cli, generationPlanner(1, tt.primary))
			generationLog(t, app, generationPlanner(1, tt.replica))
			fixture.Conversation(t, cli, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			src := generationSource(t, home)
			records, captured := generationRead(t, src, AntigravityCheckpoint{})
			if len(records) != 1 || captured.Conflict != tt.wantConflict {
				t.Fatalf("read %d records with conflict=%t, want one with conflict=%t", len(records), captured.Conflict, tt.wantConflict)
			}
			requireGenerationRecord(t, records[0], tt.wantModel, tt.counts...)
			fixture.Append(t, log, generationPlanner(2, `,"model":"gemini-transcript"`+generationCounted))
			records, resumed := generationRead(t, generationSource(t, home), AntigravityCheckpoint{
				Identity: src.Identity, Cursor: captured.Cursor, Prefix: captured.Prefix,
			})
			if len(records) != 1 || !resumed.Append || resumed.Conflict != tt.wantConflict {
				t.Fatalf("resumed %d records with append=%t conflict=%t, want one from suffix with conflict=%t",
					len(records), resumed.Append, resumed.Conflict, tt.wantConflict)
			}
		})
	}
}

func TestAntigravityRound10ExplicitModelAcrossOccurrences(t *testing.T) {
	const explicitModel = "gemini-transcript"
	unnamed := generationPlanner(1, generationCounted)
	explicit := generationPlanner(1, `,"model":"gemini-transcript"`+generationCounted)
	for _, tc := range []struct {
		name, first, second, firstModel, secondModel string
	}{
		{"unnamed first", unnamed, explicit, "", explicitModel},
		{"explicit first", explicit, unnamed, explicitModel, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root, home := generationPaths(t)
			log := generationLog(t, root, tc.first)
			before := generationSource(t, home)
			_, prior := generationRead(t, before, AntigravityCheckpoint{})
			fixture.Append(t, log, tc.second)
			fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			src := generationSource(t, home)
			records, _ := generationRead(t, src, AntigravityCheckpoint{})
			if len(records) != 2 {
				t.Fatalf("full read delivered %d records, want two", len(records))
			}
			requireGenerationRecord(t, records[0], tc.firstModel, 11, 7, 3, 18)
			requireGenerationRecord(t, records[1], tc.secondModel, 11, 7, 3, 18)
			records, capture := generationRead(t, src, AntigravityCheckpoint{
				Identity: before.Identity, Cursor: prior.Cursor, Prefix: prior.Prefix,
				CommittedCursor: prior.Cursor, CommittedPrefix: prior.Prefix,
			})
			if !capture.Append || len(records) != 1 {
				t.Fatalf("resumed read delivered %d records with append=%t", len(records), capture.Append)
			}
			requireGenerationRecord(t, records[0], tc.secondModel, 11, 7, 3, 18)
		})
	}
	t.Run("conflicting occurrence in recovery sibling", func(t *testing.T) {
		_, root, home := generationPaths(t)
		generationLog(t, root, unnamed+"torn}\n"+generationPlanner(3, generationCounted))
		fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, generationPlanner(2, generationCounted)+explicit)
		fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
		records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
		if len(records) != 3 || capture.Recovered != 1 {
			t.Fatalf("expected a recovered step: %+v (%d records)", capture, len(records))
		}
		requireGenerationRecord(t, records[0], "", 11, 7, 3, 18)
	})
}

func TestAntigravityRound10DisputedOrUnusableCountedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, counted string
		generations   [][]byte
		wantModel     string
	}{
		{"absent generation", generationCounted, nil, generationName},
		{"disputed generation", generationCounted, [][]byte{
			fixture.Generation(1, generationName, 99, 7, 3),
			fixture.Generation(1, generationName, 98, 7, 3),
		}, ""},
		{"overflowed input", `,"input_tokens":9223372036854775807,"cache_read_tokens":1,"output_tokens":0`, nil, ""},
		{"overflowed total", `,"input_tokens":9223372036854775807,"cache_read_tokens":0,"output_tokens":1`, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root, home := generationPaths(t)
			generationLog(t, root, generationPlanner(1, tc.counted)+generationPlanner(2, ""))
			fixture.Conversation(t, root, generationLogID, append(tc.generations, fixture.Generation(2, generationName, 11, 7, 3))...)
			records, _ := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
			if len(records) != 2 {
				t.Fatalf("got %d records, want two", len(records))
			}
			if tc.wantModel == "" {
				requireGenerationRecord(t, records[1], "")
			} else {
				requireGenerationRecord(t, records[1], tc.wantModel, 11, 7, 3, 18)
			}
		})
	}
}

func TestAntigravityRound10CountFieldPresence(t *testing.T) {
	for _, fields := range []string{
		`,"input_tokens":9223372036854775807,"cache_read_tokens":1`,
		`,"input_tokens":9223372036854775808`,
		`,"cache_read_tokens":null`,
		`,"output_tokens":"3"`,
	} {
		t.Run(fields, func(t *testing.T) {
			_, root, home := generationPaths(t)
			generationLog(t, root, generationPlanner(1, fields)+generationPlanner(2, ""))
			fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3),
				fixture.Generation(2, generationName, 11, 7, 3))
			records, _ := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
			if len(records) != 2 {
				t.Fatalf("got %d records, want two", len(records))
			}
			requireGenerationRecord(t, records[0], "")
			requireGenerationRecord(t, records[1], "")
		})
	}
}

func TestAntigravityRound10ReplicaUsesLaterPrimaryOccurrence(t *testing.T) {
	paths, root, home := generationPaths(t)
	log := generationLog(t, root, generationPlanner(1, `,"input_tokens":11`))
	generationLog(t, paths.Roots()[1], generationPlanner(1, `,"model":"gemini-other"`+generationCounted))
	src := generationSource(t, home)
	_, prior := generationRead(t, src, AntigravityCheckpoint{})
	fixture.Append(t, log, generationPlanner(1, `,"model":"claude-gateway"`+generationCounted))
	records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{
		Identity: src.Identity, Cursor: prior.Cursor, Prefix: prior.Prefix,
	})
	if !capture.Append || !capture.Conflict || len(records) != 1 {
		t.Fatalf("later primary occurrence should report the replica conflict: %+v (%d records)", capture, len(records))
	}
	requireGenerationRecord(t, records[0], generationName, 11, 7, 3, 18)
}

func TestAntigravityRound10UnusedRecoverySiblingDoesNotVeto(t *testing.T) {
	_, root, home := generationPaths(t)
	generationLog(t, root, generationPlanner(1, generationCounted)+"torn}\n"+generationPlanner(3, ""))
	fixture.Log(t, root, generationLogID, platform.AntigravityFullLog,
		generationPlanner(1, `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3"`))
	fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3),
		fixture.Generation(3, generationName, 11, 7, 3))
	records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
	if capture.Torn != 1 || capture.Recovered != 0 || len(records) != 2 {
		t.Fatalf("expected a torn step without recovery: %+v (%d records)", capture, len(records))
	}
	requireGenerationRecord(t, records[1], generationName, 11, 7, 3, 18)
}

func TestAntigravityRound11PrivateCopyRetriesOnce(t *testing.T) {
	for _, recoverHost := range []bool{true, false} {
		t.Run(fmt.Sprintf("host_recovers_%t", recoverHost), func(t *testing.T) {
			_, root, home := generationPaths(t)
			generationLog(t, root, generationPlanner(1, generationCounted))
			db := fixture.Conversation(t, root, generationLogID, fixture.Generation(1, generationName, 11, 7, 3))
			src := generationSource(t, home)
			temp := t.TempDir()
			blocked := filepath.Join(temp, "file-instead-of-directory")
			generationWrite(t, blocked, nil)
			// Fail the private conversation copy after summary discovery,
			// without changing the native database or transcript.
			t.Setenv("TMPDIR", blocked)
			records, first := generationRead(t, src, AntigravityCheckpoint{})
			requireGenerationRecord(t, records[0], "", 11, 7, 3, 18)
			if src.Native.SessionCursorKey(first.CursorKey) == first.CursorKey {
				t.Fatal("private copy failure did not schedule the following scan")
			}
			if recoverHost {
				t.Setenv("TMPDIR", temp)
			}
			records, retry := generationRead(t, src, AntigravityCheckpoint{
				Identity: src.Identity, CursorKey: first.CursorKey, CommittedCursor: first.Cursor, CommittedPrefix: first.Prefix,
			})
			want := ""
			if recoverHost {
				want = generationName
			}
			requireGenerationRecord(t, records[0], want, 11, 7, 3, 18)
			if src.Native.SessionCursorKey(retry.CursorKey) != retry.CursorKey {
				t.Fatal("retry did not settle the unchanged database observation")
			}
			if !recoverHost {
				stamp := time.Unix(1, 0)
				if err := os.Chtimes(db, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				if src.Native.SessionCursorKey(retry.CursorKey) == retry.CursorKey {
					t.Fatal("changed database did not become eligible for a new attempt")
				}
			}
		})
	}
}

func TestAntigravityRound11OversizedPrimaryReportsUnverifiedReplica(t *testing.T) {
	paths, root, home := generationPaths(t)
	log := generationLog(t, root, generationPlanner(1, `,"model":"gemini-primary"`+generationCounted)+generationPlanner(2, ""))
	generationLog(t, paths.Roots()[1], generationPlanner(1, `,"model":"gemini-replica"`+generationCounted))
	fixture.Conversation(t, root, generationLogID, fixture.Generation(2, generationName, 11, 7, 3))
	file, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	line := []byte(`{"type":"CHECKPOINT","step_index":3}`)
	line = append(line, bytes.Repeat([]byte(" "), (64<<10)-1-len(line))...)
	line = append(line, '\n')
	for written := 0; written <= antigravityFullLogLimit; written += len(line) {
		if _, err = file.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	records, capture := generationRead(t, generationSource(t, home), AntigravityCheckpoint{})
	if !capture.Conflict {
		t.Fatal("oversized primary silently reported replica agreement")
	}
	requireGenerationRecord(t, records[0], "gemini-primary", 11, 7, 3, 18)
	requireGenerationRecord(t, records[1], "")
}

func TestAntigravityRound10SQLiteMetadataCannotBeShadowed(t *testing.T) {
	paths, root, _ := generationPaths(t)
	const table = "CREATE TABLE gen_metadata (data BLOB)"
	const view = "CREATE TABLE other (data BLOB); CREATE VIEW gen_metadata AS SELECT data FROM other"
	const forgedList = "CREATE VIEW pragma_table_list AS SELECT 'main' AS schema, 'gen_metadata' AS name, 'table' AS type"
	for i, tc := range []struct {
		name, schema, destination string
		want                      int
	}{
		{"ordinary table", table + "; CREATE TABLE pragma_table_list (irrelevant); CREATE TABLE pragma_table_xinfo (irrelevant)", "gen_metadata", 1},
		{"view with forged kind", view + "; " + forgedList, "other", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprintf("schema-%d", i)
			path := platform.AntigravityConversationDB(root, id, "")
			fixture.Conversation(t, root, id)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("DROP TABLE gen_metadata; " + tc.schema); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO "+tc.destination+" VALUES (?)", fixture.Generation(1, generationName, 11, 7, 3)); err != nil {
				t.Fatal(err)
			}
			got, status, _ := antigravityGenerations(t.Context(), paths, root, id, nil)
			if len(got) != tc.want || status.retry() {
				t.Fatalf("got %v retry=%t, want %d generations", got, status.retry(), tc.want)
			}
		})
	}
}

func TestAntigravityRound10ConflictingRepeatedProtobuf(t *testing.T) {
	step := generationPair("last_step_index", "4")
	model := generationPair("model_enum", "MODEL_PLACEHOLDER_M26")
	usage := fixture.ProtoBytes(4, fixture.ProtoUint(2, 11))
	body := slices.Concat(step, model, usage)
	wrap := func(data []byte) []byte { return fixture.ProtoBytes(1, data) }
	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"equal duplicate body", slices.Concat(wrap(body), wrap(body)), true},
		{"equal duplicate fields", wrap(slices.Concat(body, step, model, usage)), true},
		{"different body", slices.Concat(wrap(body), wrap(slices.Concat(generationPair("last_step_index", "5"), model, usage))), false},
		{"different usage", wrap(slices.Concat(body, fixture.ProtoBytes(4, fixture.ProtoUint(2, 12)))), false},
		{"different last step", wrap(slices.Concat(body, generationPair("last_step_index", "5"))), false},
		{"different enum", wrap(slices.Concat(body, generationPair("model_enum", "MODEL_PLACEHOLDER_M35"))), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step, g, ok := decodeAntigravityGeneration(tc.data)
			if ok != tc.ok || ok && (step != 5 || g.model != "claude-opus-4-6-thinking" || g.input != 11) {
				t.Fatalf("decoded step %d generation %+v with ok=%t, want ok=%t", step, g, ok, tc.ok)
			}
		})
	}
}

func TestAntigravityRound10ReplicaSummaryHasBoundedStorage(t *testing.T) {
	record := antigravityRecord([]byte(generationPlanner(1, `,"model":"claude-gateway"`)), 0)
	other := record
	other.Model = "gemini-other"
	allocations := testing.AllocsPerRun(10, func() {
		steps := make(map[int64]antigravityStepEvidence)
		for range 128 {
			addAntigravityEvidence(steps, record)
		}
		addAntigravityEvidence(steps, other)
		if len(steps) != 1 || !steps[1].fields[1].disputed {
			t.Fatalf("repeated replica observations did not yield one disputed step: %+v", steps)
		}
	})
	if allocations > 2 {
		t.Fatalf("129 observations of one step allocated %.1f times, want at most two", allocations)
	}
}
