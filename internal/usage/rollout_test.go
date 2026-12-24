package usage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/sys/unix"
)

func rolloutUsage(id string, minute, tokens int, message string) string {
	return fmt.Sprintf(`{"type":"turn_context","payload":{"turn_id":"turn-%d","model":"gpt-5"}}
{"type":"response_item","timestamp":"2026-10-01T00:%02d:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":%q}]}}
{"type":"response_item","timestamp":"2026-10-01T00:%02d:02Z","payload":{"type":"function_call","name":"shell_command","call_id":%q,"arguments":"{}"}}
{"type":"event_msg","timestamp":"2026-10-01T00:%02d:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"output_tokens":1}}}}
`, minute, minute, message, minute, fmt.Sprintf("%s-call-%d", id, minute), minute, tokens)
}

func rolloutMeta(id string) string {
	return fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"session_id\":%q,\"cwd\":\"/synthetic\"}}\n", id, id)
}

func rolloutEncoder(t testing.TB) *zstd.Encoder {
	t.Helper()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = encoder.Close() })
	return encoder
}

func writeRolloutBytes(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func removeRollout(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestCompressedRolloutContinuityAndMissingSourceRetention(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(s.Home, ".codex", "sessions", "2026", "10", "01", "fixture.jsonl")
	archive := filepath.Join(s.Home, ".codex", "archived_sessions", "fixture.jsonl")
	encoder := rolloutEncoder(t)
	id := childThread
	padding := strings.Repeat("{\"type\":\"world_state\"}\n", 480)
	first := rolloutMeta(id) + padding + rolloutUsage(id, 1, 10, "firstrolloutprompt") + padding
	second := rolloutUsage(id, 2, 20, "secondrolloutprompt")
	third := rolloutUsage(id, 3, 30, "thirdrolloutprompt")
	scan := func() (map[string]int, session.ScanResult) {
		t.Helper()
		usage, err := s.Scan(ctx)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := session.Scan(ctx, index.DB, s.Home)
		if err != nil {
			t.Fatal(err)
		}
		return usage, docs
	}
	assertFacts := func(path string, count, input int) {
		t.Helper()
		for query, want := range map[string]int{
			"SELECT count(*) FROM usage_events":                           count,
			"SELECT COALESCE(sum(input_tokens),0) FROM usage_events":      input,
			"SELECT count(*) FROM usage_events WHERE source_path=?":       count,
			"SELECT count(*) FROM usage_tool_calls WHERE source_path=?":   count,
			"SELECT count(*) FROM usage_work_signals WHERE source_path=?": count,
			"SELECT count(*) FROM usage_sessions":                         1,
		} {
			args := []any{}
			if strings.Contains(query, "?") {
				args = append(args, path)
			}
			if got := identityCount(t, s, query, args...); got != want {
				t.Fatalf("%s: got %d want %d", query, got, want)
			}
		}
	}
	assertSearch := func(query string, want int) {
		t.Helper()
		docs, err := session.Search(ctx, index.DB, query)
		if err != nil || len(docs) != want {
			t.Fatalf("search %s got %d want %d: %v", query, len(docs), want, err)
		}
	}
	writeRolloutBytes(t, path, []byte(first))
	scan()
	assertFacts(path, 1, 10)
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(80,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,80 FROM usage_events`)
	identityExec(t, s, `CREATE TRIGGER forbid_replay BEFORE DELETE ON usage_events BEGIN SELECT RAISE(ABORT,'equal rollout rewrote an event'); END`)
	var beforeRow int
	if err := index.DB.QueryRow(`SELECT rowid FROM session_documents WHERE source_path=?`, path).Scan(&beforeRow); err != nil {
		t.Fatal(err)
	}
	var opens atomic.Int64
	s.Open = func(name string) (SourceFile, error) {
		if strings.HasSuffix(name, ".zst") {
			opens.Add(1)
		}
		return os.Open(name)
	}
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(first), nil))
	scan()
	if got := opens.Load(); got != 0 {
		t.Fatalf("compressed sibling opened while plain file existed: %d", got)
	}
	removeRollout(t, path)
	changes, docs := scan()
	if changes["ignored_non_usage"] != 0 || changes["source_resets"] != 0 || docs.Documents+docs.Removed != 0 || opens.Load() != 1 {
		t.Fatalf("equal compression replayed source: usage=%v documents=%+v opens=%d", changes, docs, opens.Load())
	}
	var afterRow int
	if err := index.DB.QueryRow(`SELECT rowid FROM session_documents WHERE source_path=?`, path).Scan(&afterRow); err != nil || afterRow != beforeRow {
		t.Fatalf("same document row changed: before=%d after=%d err=%v", beforeRow, afterRow, err)
	}
	scan()
	if got := opens.Load(); got != 1 {
		t.Fatalf("unchanged compressed source opened again: %d", got)
	}
	assertSearch("firstrolloutprompt", 1)
	// Replace a compressed generation with a new one that has a decoded tail.
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(first+second), nil))
	changes, _ = scan()
	if changes["imported"] != 1 || changes["source_resets"] != 0 {
		t.Fatalf("compressed tail: %v", changes)
	}
	assertFacts(path, 2, 30)
	if got := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_offset>=?`, len(first)); got != 1 {
		t.Fatalf("compressed event did not use decoded offset: %d", got)
	}
	assertSearch("secondrolloutprompt", 1)
	// Restoring a plain file takes priority and must resume at the decoded
	// cursor even though the previous physical file was far smaller.
	writeRolloutBytes(t, path, []byte(first+second+third))
	changes, _ = scan()
	if changes["imported"] != 1 || changes["source_resets"] != 0 || changes["ignored_non_usage"] > 4 {
		t.Fatalf("plain restoration replayed history: %v", changes)
	}
	assertFacts(path, 3, 60)
	assertSearch("thirdrolloutprompt", 1)
	// Archive with compression, delete the final file, then exercise both
	// incremental and explicit rebuild paths. A later copy may take ownership.
	writeRolloutBytes(t, archive+".zst", encoder.EncodeAll([]byte(first+second+third), nil))
	removeRollout(t, path)
	removeRollout(t, path+".zst")
	scan()
	assertFacts(archive, 3, 60)
	assertSearch("thirdrolloutprompt", 1)
	removeRollout(t, archive+".zst")
	scan()
	assertFacts(archive, 3, 60)
	assertSearch("firstrolloutprompt", 0)
	opened := opens.Load()
	for i := 0; i < 3; i++ {
		scan()
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 || opens.Load() != opened {
		t.Fatalf("rebuild or repeats revisited retained history: %v %v opens=%d", warnings, err, opens.Load())
	}
	assertFacts(archive, 3, 60)
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(first+second+third), nil))
	scan()
	assertFacts(path, 3, 60)
	assertSearch("thirdrolloutprompt", 1)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_bindings WHERE run_id=80`); n != 1 {
		t.Fatalf("run binding was not preserved across representations and paths: %d", n)
	}
}

func TestCompressedRolloutDifferentPrefixResetsFactsAndDocuments(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(s.Home, ".codex", "sessions", "mutated.jsonl")
	encoder := rolloutEncoder(t)
	padding := strings.Repeat("{\"type\":\"ignore\"}\n", 500)
	first := rolloutMeta(childThread) + padding + rolloutUsage(childThread, 1, 10, "obsoleteprompt") + padding
	second := rolloutMeta(childThread) + padding + rolloutUsage(childThread, 1, 25, "currentpromptx") + padding
	if len(first) != len(second) {
		t.Fatal("the replacement must keep the old initial and final anchors")
	}
	writeRolloutBytes(t, path, []byte(first))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Scan(ctx, index.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(second), nil))
	removeRollout(t, path)
	changes, err := s.Scan(ctx)
	if err != nil || changes["source_resets"] != 1 {
		t.Fatalf("interior rewrite passed prefix validation: %v %v", changes, err)
	}
	if n := identityCount(t, s, `SELECT COALESCE(sum(input_tokens),0) FROM usage_events`); n != 10 {
		t.Fatalf("replacement changed confirmed usage to %d tokens", n)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`); n != 1 {
		t.Fatalf("replacement recorded %d unresolved candidates", n)
	}
	if _, err := session.Scan(ctx, index.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	for query, expected := range map[string]int{"obsoleteprompt": 0, "currentpromptx": 1} {
		docs, err := session.Search(ctx, index.DB, query)
		if err != nil || len(docs) != expected {
			t.Fatalf("search %s: %v %v", query, docs, err)
		}
	}
}

func TestCompressedRolloutFailuresLeaveCheckpointAndCommitOtherSources(t *testing.T) {
	for _, kind := range []string{"truncated", "corrupt", "unreadable", "replacement"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s := identityService(t)
			encoder := rolloutEncoder(t)
			bad := filepath.Join(s.Home, ".codex", "archived_sessions", "a.jsonl")
			good := filepath.Join(s.Home, ".codex", "archived_sessions", "z.jsonl")
			original := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "old")
			changed := original + rolloutUsage(childThread, 2, 20, "append")
			writeRolloutBytes(t, bad+".zst", encoder.EncodeAll([]byte(original), nil))
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			fingerprint, _, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
			if err != nil {
				t.Fatal(err)
			}
			frame := encoder.EncodeAll([]byte(changed), nil)
			switch kind {
			case "truncated":
				frame = frame[:len(frame)-1]
			case "corrupt":
				frame[0] = 0
			case "unreadable":
				s.Open = func(path string) (SourceFile, error) {
					if path == bad+".zst" {
						return nil, fs.ErrPermission
					}
					return os.Open(path)
				}
			case "replacement":
				var once sync.Once
				s.Open = func(path string) (SourceFile, error) {
					file, err := os.Open(path)
					if err == nil && path == bad+".zst" {
						once.Do(func() {
							err = os.Rename(bad+".replacement", path)
						})
					}
					return file, err
				}
				writeRolloutBytes(t, bad+".replacement", frame)
			}
			writeRolloutBytes(t, bad+".zst", frame)
			writeRolloutBytes(t, good+".zst", encoder.EncodeAll([]byte(rolloutMeta(otherThread)+rolloutUsage(otherThread, 3, 30, "independent")), nil))
			changes, err := s.Scan(ctx)
			if !ingest.IsSourceReadError(err) || changes["imported"] != 1 {
				t.Fatalf("failed source stopped the rest of the inventory: %v %v", changes, err)
			}
			for path, want := range map[string]int{bad: 10, good: 30} {
				if n := identityCount(t, s, `SELECT COALESCE(sum(input_tokens),0) FROM usage_events WHERE source_path=?`, path); n != want {
					t.Fatalf("%s tokens=%d want=%d", path, n, want)
				}
			}
			if n := identityCount(t, s, `SELECT cursor FROM usage_source_files WHERE path=?`, bad); n != len(original) {
				t.Fatalf("bad source advanced checkpoint: %d", n)
			}
			// A content failure repeats until the generation changes, so the
			// inventory is settled; any other failure leaves it to a retry.
			current, _, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
			if settled := kind == "truncated" || kind == "corrupt"; err != nil || (current != fingerprint) != settled {
				t.Fatalf("failed scan advanced fingerprint=%t want=%t: %v", current != fingerprint, settled, err)
			}
			s.Open = nil
			writeRolloutBytes(t, bad+".zst", encoder.EncodeAll([]byte(changed), nil))
			changes, err = s.Scan(ctx)
			if err != nil || changes["imported"] != 1 || changes["source_resets"] != 0 {
				t.Fatalf("failed source could not resume: %v %v", changes, err)
			}
		})
	}
}

type cancelRolloutProgress struct {
	cancel context.CancelFunc
}

func (p cancelRolloutProgress) Start() {}
func (p cancelRolloutProgress) Stop()  {}
func (p cancelRolloutProgress) Update(progress ScanProgress) {
	if progress.Processed == 700 {
		p.cancel()
	}
}

func createCompressedHistory(t testing.TB, home string, count, entropy int) (compressed, decoded int64) {
	t.Helper()
	encoder := rolloutEncoder(t)
	random := rand.New(rand.NewSource(463))
	blob := make([]byte, entropy)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("019a1234-abcd-7000-8000-%012d", i+1)
		_, _ = random.Read(blob)
		junk := base64.StdEncoding.EncodeToString(blob)
		source := rolloutMeta(id) + rolloutUsage(id, 1, i+1, "synthetic") + "{\"type\":\"world_state\",\"payload\":\"" +
			strings.Repeat(junk, 3) + "\"}\n"
		frame := encoder.EncodeAll([]byte(source), nil)
		path := filepath.Join(home, ".codex", "archived_sessions", fmt.Sprintf("rollout-2026-10-01T00-00-00-%s.jsonl.zst", id))
		writeRolloutBytes(t, path, frame)
		compressed += int64(len(frame))
		decoded += int64(len(source))
	}
	return compressed, decoded
}

func TestCompressedHistoryCancellationResumesWithoutOpeningCommittedFiles(t *testing.T) {
	s := identityService(t)
	createCompressedHistory(t, s.Home, 1700, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Progress = cancelRolloutProgress{cancel: cancel}
	if _, err := s.Scan(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("import did not stop: %v", err)
	}
	s.Progress = nil
	committed := identityCount(t, s, `SELECT count(*) FROM usage_source_files`)
	if committed == 0 || committed >= 1700 {
		t.Fatalf("unexpected committed count after cancellation: %d", committed)
	}
	var opens atomic.Int64
	s.Open = func(path string) (SourceFile, error) {
		opens.Add(1)
		return os.Open(path)
	}
	changes, err := s.Scan(context.Background())
	if err != nil || changes["imported"] != 1700-committed || opens.Load() != int64(1700-committed) {
		t.Fatalf("resume changes=%v opened=%d committed=%d err=%v", changes, opens.Load(), committed, err)
	}
	if count := identityCount(t, s, `SELECT count(*) FROM usage_events`); count != 1700 {
		t.Fatalf("resumed import has %d events", count)
	}
	if _, err := s.Scan(context.Background()); err != nil || opens.Load() != int64(1700-committed) {
		t.Fatalf("unchanged compressed history was reopened: %d %v", opens.Load(), err)
	}
}

func BenchmarkCompressedHistoryImport(b *testing.B) {
	ctx := context.Background()
	home := filepath.Join(b.TempDir(), "home")
	compressed, decoded := createCompressedHistory(b, home, 1700, 48<<10)
	b.ResetTimer()
	b.SetBytes(decoded)
	for i := 0; i < b.N; i++ {
		db, err := store.Open(ctx, filepath.Join(b.TempDir(), "state"))
		if err != nil {
			b.Fatal(err)
		}
		s := New(db, home)
		s.MachineIdentity = func(context.Context) (string, error) { return "benchmark", nil }
		changes, err := s.Scan(ctx)
		closeErr := db.Close()
		if err != nil || closeErr != nil || changes["imported"] != 1700 {
			b.Fatalf("history changes=%v scan=%v close=%v", changes, err, closeErr)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(compressed), "compressed-B")
	b.ReportMetric(float64(decoded), "decoded-B")
	var resource unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &resource); err == nil {
		b.ReportMetric(float64(resource.Maxrss), "maxrss-native")
	}
}

func TestT3TelemetryIgnoresRolloutFilenameAsOwnershipEvidence(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "history", childThread)
	identityObservation(t, s, "ephemeral", otherThread)
	identityExec(t, s, `UPDATE telemetry_observations SET producer='codex-app-server',originator='T3_Code',
support_entry='',state='capture_only',reason='producer_unsupported'`)
	if settled, err := identitySettle(s); err != nil || settled.Owned != 2 {
		t.Fatalf("T3_Code observations were not admitted: %+v %v", settled, err)
	}
	path := filepath.Join(s.Home, ".codex", "archived_sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
	encoder := rolloutEncoder(t)
	// The name looks like the OTel child, but the metadata has no matching
	// execution identity. Both already counted contributions survive.
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(rolloutMeta("synthetic-parent")+rolloutUsage("synthetic-parent", 1, 25, "restored")), nil))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`:  2,
		`SELECT count(*) FROM telemetry_observations WHERE state='jsonl_owned'`: 0,
		`SELECT COALESCE(sum(input_tokens),0) FROM usage_events`:                225,
	} {
		if got := identityCount(t, s, query); got != want {
			t.Fatalf("%s = %d, want %d", query, got, want)
		}
	}
	removeRollout(t, path+".zst")
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := identitySettle(s); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT COALESCE(sum(input_tokens),0) FROM usage_events`); n != 225 {
		t.Fatalf("source disappearance changed total to %d", n)
	}
}

func TestCompressedRolloutCommitsOnlyCompleteDecodedRecords(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(s.Home, ".codex", "sessions", "cut.jsonl")
	encoder := rolloutEncoder(t)
	first := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "oldprompt")
	second := rolloutUsage(childThread, 2, 20, "nextprompt")
	cut := strings.Index(second, "\n") + 5
	writeRolloutBytes(t, path, []byte(first+second[:cut]))
	for pass := 0; pass < 2; pass++ {
		if pass == 1 {
			writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(first+second), nil))
			removeRollout(t, path)
		}
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := session.Scan(ctx, index.DB, s.Home); err != nil {
			t.Fatal(err)
		}
		if got := identityCount(t, s, `SELECT count(*) FROM usage_events`); got != pass+1 {
			t.Fatalf("incomplete suffix affected events: pass=%d count=%d", pass, got)
		}
		if docs, err := session.Search(ctx, index.DB, "nextprompt"); err != nil || len(docs) != pass {
			t.Fatalf("incomplete suffix affected text: pass=%d docs=%v err=%v", pass, docs, err)
		}
	}
}
