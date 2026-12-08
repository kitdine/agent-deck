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
	want := antigravityGeneration{"claude-opus-4-6-thinking", 11, 7, 3}
	for _, tt := range []struct {
		name string
		data []byte
		want antigravityGeneration
		ok   bool
	}{
		{"full", full, want, true},
		{"unknown wire fields", with(unknown...), want, true},
		{"omitted counts are zero", fixture.ProtoBytes(1, slices.Concat(step, fixture.ProtoBytes(4, nil))), antigravityGeneration{}, true},
		{"max total", fixture.Generation(42, "", math.MaxInt64-2, 1, 1), antigravityGeneration{"", math.MaxInt64 - 2, 1, 1}, true},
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
	got, retry := antigravityGenerations(t.Context(), paths, root, id)
	if len(got) != 1 || got[3] != (antigravityGeneration{"claude-gateway", 11, 7, 3}) || retry {
		t.Fatalf("generations = %v retry=%t, want only undisputed step 3", got, retry)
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
	for _, bad := range []string{"missing", "non-SQLite", "no-table", "wrong-column", "view", "virtual-column", "stored-generated-column"} {
		t.Run(bad, func(t *testing.T) {
			dbPath := platform.AntigravityConversationDB(root, bad, "")
			switch bad {
			case "missing":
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
			if got, retry := antigravityGenerations(t.Context(), paths, root, bad); len(got) != 0 || retry {
				t.Fatalf("%s: got %v retry=%t, want a permanent miss", bad, got, retry)
			}
		})
	}
}

func TestAntigravityGenerationCommittedWAL(t *testing.T) {
	paths, root, _ := generationPaths(t)
	path := fixture.Conversation(t, root, "wal")
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0"} {
		if _, err := writer.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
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
	got, retry := antigravityGenerations(t.Context(), paths, root, "wal")
	if len(got) != 1 || got[1] != (antigravityGeneration{"gemini-gateway", 11, 7, 3}) || retry {
		t.Fatalf("committed WAL generations = %v retry=%t", got, retry)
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
				if got, retry := antigravityGenerations(t.Context(), paths, root, "snapshot"); len(got) != 0 || !retry {
					t.Fatalf("with rollback journal: %v retry=%t, want transient miss", got, retry)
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
				if got, retry := antigravityGenerations(ctx, paths, root, "snapshot"); len(got) != 0 || !retry {
					t.Fatalf("cancelled snapshot: %v retry=%t", got, retry)
				}
			case "copy error":
				generationWrite(t, target, nil)
			}
			if err := copyAntigravityConversationSnapshot(ctx, paths, path, target, before); err == nil {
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
	for _, mode := range []string{"unreadable", "oversized", "changed during lookup", "cancelled", "changing during verification", "unreadable full recovery log", "oversized full recovery log"} {
		t.Run(mode, func(t *testing.T) {
			paths, root, home := generationPaths(t)
			logData := generationPlanner(1, "")
			recoveryLog := mode == "unreadable full recovery log" || mode == "oversized full recovery log"
			if recoveryLog {
				logData += "torn}\n" + generationPlanner(3, generationCounted)
			}
			log := generationLog(t, root, logData)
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
			case "cancelled":
				c.loaded = true
				c.generations = map[int64]antigravityGeneration{1: {generationName, 11, 7, 3}}
				cancel()
			case "changing during verification":
				if verifyAntigravityCountLog(ctx, paths, source.Native.observation, func(antigravityCountRecord, bool) bool {
					fixture.Append(t, log, generationPlanner(2, generationCounted))
					return true
				}) {
					t.Fatal("verified a log changed during verification")
				}
				return
			case "unreadable full recovery log", "oversized full recovery log":
				full := platform.AntigravityLogPath(root, generationLogID, platform.AntigravityFullLog)
				if mode == "unreadable full recovery log" {
					other := filepath.Join(t.TempDir(), "recovery.jsonl")
					generationWrite(t, other, []byte(generationPlanner(2, generationCounted)))
					if err := os.Symlink(other, full); err != nil {
						t.Fatal(err)
					}
				} else {
					fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, generationPlanner(2, generationCounted))
					if err := os.Truncate(full, antigravityFullLogLimit+1); err != nil {
						t.Fatal(err)
					}
				}
				c.recovery = &antigravityRecovery{paths: paths, path: full}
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
	log := generationLog(t, root, generationPlanner(1, generationCounted))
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
	if c.loaded || c.retry {
		t.Fatal("fully named and counted response opened the database")
	}
	if err := os.Remove(db + "-journal"); err != nil {
		t.Fatal(err)
	}
	// A model-only lookup needs no count evidence from the rest of the file.
	fixture.Append(t, log, generationPlanner(2, generationCounted))
	r.Model = ""
	requireGenerationRecord(t, c.complete(r), generationName, 11, 7, 3, 18)
	if !c.loaded || c.checked {
		t.Fatalf("model-only lookup used the whole-log count check: loaded=%t checked=%t", c.loaded, c.checked)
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
		{"count conflict after completion", "", `,"input_tokens":12,"cache_read_tokens":7,"output_tokens":3`, generationName, true, []int64{11, 7, 3, 18}},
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
