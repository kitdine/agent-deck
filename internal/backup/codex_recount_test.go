package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
)

const recountThread = "019a1234-abcd-7000-8000-000000000001"

var recountNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// recountRoot is one state root with a home of real transcripts.
type recountRoot struct {
	t    *testing.T
	core *store.Store
	home string
}

func openRecountRoot(t *testing.T, root, home string) recountRoot {
	t.Helper()
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	return recountRoot{t, core, home}
}

func (r recountRoot) observe(keys ...string) {
	r.t.Helper()
	var batch []store.TelemetryObservation
	for i, key := range keys {
		input, output, zero := int64(1000), int64(10), int64(0)
		at := recountNow.Add(-time.Hour + time.Duration(len(key)*10+i)*time.Second).Format(time.RFC3339Nano)
		batch = append(batch, store.TelemetryObservation{Key: key, Source: "receiver", Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec",
			EventName: store.TelemetryAdmittedEventName, EventKind: store.TelemetryAdmittedEventKind, Transport: store.TelemetryAdmittedTransport,
			RecordAt: at, ObservedAt: at, ReceivedAt: at, Model: "gpt-5", RequestID: key, ThreadID: recountThread, InputTokens: &input, OutputTokens: &output,
			CachedTokens: &zero, CacheWriteTokens: &zero, Metered: true, SupportEntry: "s", State: "pending", Reason: "ownership_not_settled"})
	}
	if _, err := r.core.ApplyTelemetryObservations(r.t.Context(), batch, nil, nil); err != nil {
		r.t.Fatal(err)
	}
}

func (r recountRoot) scan() {
	r.t.Helper()
	service := usage.New(r.core, r.home)
	service.Now = func() time.Time { return recountNow }
	if _, err := service.Scan(r.t.Context()); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.core.SettleTelemetry(r.t.Context(), recountNow, 10*time.Minute); err != nil {
		r.t.Fatal(err)
	}
}

// transcript writes the responses, all with the counts of the telemetry and
// each with its own cached tokens.
func (r recountRoot) transcript(names ...string) {
	r.t.Helper()
	lines := []string{`{"timestamp":"2026-12-01T07:00:00Z","type":"session_meta","payload":{"id":"` + recountThread + `","session_id":"` + recountThread + `","cwd":"/fixture"}}`,
		`{"timestamp":"2026-12-01T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}`}
	for i, name := range names {
		lines = append(lines, fmt.Sprintf(`{"timestamp":"2026-12-01T08:30:%02dZ","type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":%q,"model":"gpt-5","usage":{"input_tokens":1000,"cached_input_tokens":%d,"output_tokens":10,"total_tokens":1010}}}`,
			i, recountThread, recountThread, name, i+1))
	}
	path := filepath.Join(r.home, ".codex", "sessions", "rollout-2026-12-01T07-00-00-"+recountThread+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// ledger leaves out the schedule, which a restore starts again.
func (r recountRoot) ledger() string {
	r.t.Helper()
	return strings.Join([]string{
		scalar[string](r.t, r.core.DB, `SELECT group_concat(v,char(10)) FROM (SELECT event_key||' '||input_tokens||' '||cached_input_tokens||' '||COALESCE(facts_json,'') v FROM usage_events LEFT JOIN usage_request_facts USING(event_key) ORDER BY 1)`),
		scalar[string](r.t, r.core.DB, `SELECT COALESCE(group_concat(v,char(10)),'') FROM (SELECT digest||' '||thread||counted_by||held v FROM codex_recount_seats ORDER BY 1)`),
		scalar[string](r.t, r.core.DB, `SELECT COALESCE(group_concat(v,char(10)),'') FROM (SELECT observation_key||' '||state||reason v FROM telemetry_observations ORDER BY 1)`),
		scalar[string](r.t, r.core.DB, `SELECT COALESCE(group_concat(v,char(10)),'') FROM (SELECT scope||input_tokens||' '||shortfall v FROM codex_recount_shortfalls ORDER BY 1)`)}, "\n--\n")
}

// newRecountRoot has one counted record of telemetry that stands for the
// first of two responses, and the second one held.
func newRecountRoot(t *testing.T, root string) recountRoot {
	t.Helper()
	r := openRecountRoot(t, root, t.TempDir())
	execAll(t, r.core.DB, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('fixture',1,'2026-12-01T08:50:00Z',0,'complete')`)
	r.observe("a")
	r.scan()
	r.transcript("covered", "held")
	r.scan()
	if n := scalar[string](t, r.core.DB, `SELECT (SELECT count(*) FROM codex_recount_seats WHERE counted_by='a')||' '||(SELECT count(*) FROM codex_recount_seats WHERE held=1)||' '||sum(input_tokens) FROM usage_events`); n != "1 1 1000" {
		t.Fatalf("fixture %s\n%s", n, r.ledger())
	}
	return r
}

func (r recountRoot) archive(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recount.adb")
	service := Service{Core: r.core, StateRoot: filepath.Dir(databasePath(t, r.core)), Vault: testBackupVault(t, "source-machine")}
	if _, err := service.Create(t.Context(), path, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	return path
}

func databasePath(t *testing.T, core *store.Store) string {
	t.Helper()
	return scalar[string](t, core.DB, `SELECT file FROM pragma_database_list WHERE name='main'`)
}

func TestCodexRecountBackup(t *testing.T) {
	t.Run("continues", func(t *testing.T) {
		live := newRecountRoot(t, filepath.Join(t.TempDir(), "live"))
		execAll(t, live.core.DB, `INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('0.1.0','repeated_mismatch',1,'2026-12-01T08:00:00Z','["x"]')`)
		execAll(t, live.core.DB, `INSERT INTO codex_recount_suspects(observation_key,thread,version,observed_at) VALUES('x','019a1234-abcd-7000-8000-000000000009','0.1.0','2026-12-01T08:00:00Z')`)
		execAll(t, live.core.DB, `UPDATE codex_recount_state SET seed_cursor=99`)
		root := restoreInto(t, live.archive(t))
		restored := openRecountRoot(t, root, live.home)
		if before, after := live.ledger(), restored.ledger(); before != after {
			t.Fatalf("restored\n%s\nwant\n%s", after, before)
		}
		for query, want := range map[string]int{
			`SELECT count(*) FROM codex_recount_stops WHERE scope='0.1.0' AND evidence='["x"]'`:     1,
			`SELECT count(*) FROM codex_recount_suspects WHERE recorded_at IS NULL`:                 1,
			`SELECT count(*) FROM codex_recount_state WHERE seeded=0 AND seed_cursor=0 AND added=0`: 1,
			`SELECT count(*) FROM codex_recount_threads WHERE due_ms=0 AND wanted>done AND tries=0`: 1,
			`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NULL`:                       0,
		} {
			if got := scalar[int](t, restored.core.DB, query); got != want {
				t.Errorf("%s = %d, want %d", query, got, want)
			}
		}
		execAll(t, live.core.DB, `DELETE FROM codex_recount_suspects`)
		execAll(t, restored.core.DB, `DELETE FROM codex_recount_suspects`)
		// The same telemetry, read again and followed by more, ends the same.
		for _, step := range []func(recountRoot){
			recountRoot.scan,
			func(r recountRoot) { r.observe("a", "late"); r.scan() },
			func(r recountRoot) { r.transcript("covered", "held", "third") },
			recountRoot.scan,
		} {
			step(live)
			step(restored)
		}
		if before, after := live.ledger(), restored.ledger(); before != after || scalar[int](t, restored.core.DB, `SELECT sum(input_tokens) FROM usage_events`) != 2000 {
			t.Fatalf("restored\n%s\nwant\n%s", after, before)
		}
	})
	t.Run("before the recount", func(t *testing.T) {
		r := openRecountRoot(t, filepath.Join(t.TempDir(), "old"), t.TempDir())
		execAll(t, r.core.DB, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('fixture',1,'2026-12-01T08:50:00Z',0,'complete')`)
		r.transcript("logged")
		r.scan()
		r.observe("one", "second")
		// The earlier version settled both because of the transcript.
		execAll(t, r.core.DB, `UPDATE telemetry_observations SET state='jsonl_owned',reason='jsonl_overlap_suppressed',input_tokens=input_tokens+(observation_key='second')`)
		execAll(t, r.core.DB, storetest.CoreSchema44)
		execAll(t, r.core.DB, "PRAGMA wal_checkpoint(TRUNCATE)")
		data, err := os.ReadFile(databasePath(t, r.core))
		if err != nil {
			t.Fatal(err)
		}
		archive := proofArchive(t, map[string][]byte{credentialsName: []byte("[]"), coreName: data}, 44)
		restored := openRecountRoot(t, restoreInto(t, archive), r.home)
		restored.scan()
		if got := scalar[string](t, restored.core.DB, `SELECT group_concat(observation_key||' '||reason) FROM (SELECT * FROM telemetry_observations ORDER BY 1)`); got != "one jsonl_count_matched,second jsonl_request_missing" {
			t.Fatalf("reviewed as %s", got)
		}
	})
	// Damage that would lose or repeat a request is refused on both sides.
	for name, statement := range map[string]string{
		"unknown observation": `UPDATE codex_recount_seats SET counted_by='missing' WHERE counted_by<>''; UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.counted_by','missing') WHERE json_extract(facts_json,'$.codex_rollout.counted_by')<>''`,
		"uncounted":           `UPDATE telemetry_observations SET state='pending'`,
		"no usage":            `DELETE FROM usage_events WHERE event_key='otel:a'`,
		"shared":              `DROP INDEX codex_recount_seats_counted_by; UPDATE codex_recount_seats SET counted_by='a',held=0`,
		"tokens":              `UPDATE usage_events SET input_tokens=1000 WHERE event_key GLOB 'codex:response:*'`,
		"measured":            `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.measured',json('true')) WHERE json_extract(facts_json,'$.codex_rollout.held')=1`,
		"no representations":  `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.representations',json('[]')) WHERE json_extract(facts_json,'$.codex_rollout.held')=1`,
		"no warning":          `UPDATE usage_request_facts SET facts_json=json_remove(facts_json,'$.codex_rollout.warning') WHERE json_extract(facts_json,'$.codex_rollout.held')=1`,
		"no row":              `DELETE FROM usage_events WHERE event_key GLOB 'codex:response:*'; DELETE FROM usage_request_facts`,
		"no registration":     `DELETE FROM codex_recount_seats WHERE held=1`,
		"other registration":  `UPDATE codex_recount_seats SET held=0,projected=1 WHERE held=1`,
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "live")
			r := newRecountRoot(t, root)
			execAll(t, r.core.DB, statement, "PRAGMA wal_checkpoint(TRUNCATE)")
			service := Service{Core: r.core, StateRoot: root, Vault: testBackupVault(t, "source-machine")}
			archive := filepath.Join(t.TempDir(), "damaged.adb")
			if _, err := service.Create(t.Context(), archive, "passphrase", false); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("created: %v", err)
			}
			data, err := os.ReadFile(databasePath(t, r.core))
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "target")
			if _, err := Restore(t.Context(), proofArchive(t, map[string][]byte{credentialsName: []byte("[]"), coreName: data}, store.CurrentSchemaVersion), target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restored: %v", err)
			}
			if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a refused archive changed the target: %v", err)
			}
		})
	}
}
