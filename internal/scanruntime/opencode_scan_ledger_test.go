package scanruntime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Bound only the source read. The scheduler still supplies the cursor and
// commits through the real history writer.
type ledgerRollbackPages struct {
	historyPages
	beforeTail func()
}

func (p ledgerRollbackPages) Page(ctx context.Context, m ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error) {
	if after == "3" {
		p.beforeTail()
	}
	return p.historyPages.Page(ctx, m, after, upper, min(3, rows))
}

type ledgerRollbackFact struct {
	ms     int
	counts [5]int
}

func (v ledgerRollbackFact) digest() string {
	// Fixed fixture fields, 42 ms completion and five known counts. The
	// comparison watermark is deliberately absent from the value digest.
	var b []byte
	for _, s := range []string{"s000001", "assistant", "provider", "model", "1970-01-01T00:00:00.042Z"} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	for _, n := range v.counts {
		b = binary.BigEndian.AppendUint64(b, 3)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func TestOpenCodeScanLedgerRollback(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	s.seed(1, 5)
	f.exec(s.db, "UPDATE session_message SET time_updated=10")
	s.done()
	const slot = " FROM logical_container_registrations WHERE container_slot='local-db'"
	lineage := f.query("SELECT lineage" + slot)
	if len(lineage) != 32 {
		t.Fatal(lineage)
	}
	base := ledgerRollbackFact{10, [5]int{1, 2, 3, 4, 5}}
	history := []ledgerRollbackFact{base, base, base, base, base}
	check := func(label string, want []ledgerRollbackFact, current bool) {
		t.Helper()
		n := fmt.Sprint(len(want))
		if current {
			if f.query(`SELECT count(*) FROM opencode_record_state JOIN opencode_session_state USING(source_key)
 WHERE record_kind='current' AND generation=current_generation`) != n {
				t.Fatal(label, "current set")
			}
		} else if f.query("SELECT count(*) FROM usage_events") != n || f.query("SELECT count(*) FROM usage_request_facts") != n {
			t.Fatal(label, "history set")
		}
		for i, v := range want {
			id := fmt.Sprintf("m%09d", i+1)
			key := "opencode:" + lineage + ":" + base64.RawURLEncoding.EncodeToString([]byte(id))
			x := v.counts
			at := time.UnixMilli(int64(v.ms)).UTC().Format("2006-01-02T15:04:05.000000000Z")
			digest := v.digest()
			expected := fmt.Sprintf("[%d,%d,%d,%d,%d,%q,%q", x[0], x[1], x[2], x[3], x[4], at, digest)
			var got string
			if current {
				got = f.query(`SELECT json_array(tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write,revision_at,revision_digest)
 FROM opencode_record_state JOIN opencode_session_state USING(source_key)
 WHERE generation=current_generation AND record_kind='current' AND record_key=?`, key)
				expected += "]"
			} else {
				got = f.query(`SELECT json_array(json_extract(facts_json,'$.opencode.input'),json_extract(facts_json,'$.opencode.output'),
 json_extract(facts_json,'$.opencode.reasoning'),json_extract(facts_json,'$.opencode.cache_read'),json_extract(facts_json,'$.opencode.cache_write'),
 json_extract(facts_json,'$.opencode.revision_at'),json_extract(facts_json,'$.opencode.digest'),json_extract(facts_json,'$.logical_revision'),
 coalesce(json_extract(facts_json,'$.logical_superseded'),json('[]')),input_tokens,output_tokens,cache_read_tokens,cache_write_tokens)
 FROM usage_events JOIN usage_request_facts USING(event_key) WHERE event_key=? AND event_id=?`, key, id)
				prior := "[]"
				if i < 5 && x != base.counts {
					prior = fmt.Sprintf("[%q]", base.digest())
				}
				expected += fmt.Sprintf(",%q,%s,%d,%d,%d,%d]", digest, prior, x[0], x[1]+x[2], x[3], x[4])
			}
			if got != expected {
				t.Fatalf("%s %s got %s want %s", label, key, got, expected)
			}
		}
	}
	version := func() string { return f.query("SELECT version" + slot) }
	if version() != "1" || f.query("SELECT coverage_version"+slot) != "1" {
		t.Fatal("first admission")
	}
	check("initial", history, false)
	check("initial current", history, true)
	// A readable replacement has older and equal-time conflicting values.
	original := f.setAside(s.db, "original-ledger")
	f.copyFile(original)
	s.db = f.connect(true)
	f.exec(s.db, `UPDATE session_message SET time_updated=CASE seq WHEN 2 THEN 9 ELSE 10 END,
 data=json_set(data,'$.tokens.output',20+seq) WHERE seq IN (2,3)`)
	s.execute()
	check("held", history, false)
	visible := append([]ledgerRollbackFact(nil), history...)
	visible[1] = ledgerRollbackFact{9, [5]int{1, 22, 3, 4, 5}}
	visible[2] = ledgerRollbackFact{10, [5]int{1, 23, 3, 4, 5}}
	check("conflicting current", visible, true)
	pointer := func() string {
		return f.query("SELECT json_array(current_generation,current_observed_at,current_verified_at) FROM opencode_session_state")
	}
	old := pointer()
	if version() != "2" || s.coverage(s.core) != "partial" || f.query("SELECT current_status FROM opencode_session_state") != "finalized" {
		t.Fatal("equal-time dispute")
	}
	priorVersion := version()
	receipt := func() string {
		return f.query("SELECT json_array(coverage_version,coverage_inventory_id,coverage_digest,history_observed_at)" + slot)
	}
	priorReceipt := receipt()
	s.appendRow(6)
	f.exec(s.db, `UPDATE session_message SET time_updated=30, data=CASE seq
 WHEN 1 THEN json_set(data,'$.tokens.reasoning',13)
 WHEN 5 THEN json_set(data,'$.tokens.cache.write',15)
 ELSE data END WHERE seq IN (1,4,5)`)
	// Hold current in its normal retry window: it could otherwise independently
	// publish a new projection before the history fault.
	key := f.query("SELECT source_key FROM opencode_session_state")
	source := s.databases[0]
	clock := &batchClock{now: time.Now()}
	source.schedule.now = clock.read
	source.schedule.postpone(currentUnit+key, fmt.Errorf("defer current"))
	position := func() string {
		return f.query(`SELECT json_array(history_sweep_id,history_after,history_upper,history_done,history_resume_digest,
 json_extract(head_evidence,'$.history')) FROM opencode_session_state`)
	}
	checkpoint := func() string {
		return f.query("SELECT committed_token=captured_token FROM source_domain_checkpoints WHERE source_path=? AND inventory_id=(SELECT inventory_id"+slot+")", key)
	}
	var first, partial, firstVersion string
	history[0] = ledgerRollbackFact{30, [5]int{1, 2, 13, 4, 5}}
	source.pages = ledgerRollbackPages{source.pages, func() {
		first, partial, firstVersion = position(), receipt(), version()
		if firstVersion != "3" || partial != priorReceipt || pointer() != old || checkpoint() == "1" {
			t.Fatal("premature publication")
		}
		check("first page", history, false)
	}}
	f.exec(s.core.DB, `CREATE TRIGGER ledger_tail AFTER UPDATE OF committed_token ON source_domain_checkpoints
 WHEN NEW.committed_token=NEW.captured_token AND NEW.container_slot='local-db'
 AND EXISTS(SELECT 1 FROM opencode_session_state WHERE history_after='6' AND history_done=1)
 AND EXISTS(SELECT 1 FROM usage_events WHERE event_id='m000000006')
 AND EXISTS(SELECT 1 FROM usage_events WHERE event_id='m000000005' AND cache_write_tokens=15)
 BEGIN SELECT RAISE(FAIL,'ledger tail rollback'); END`)
	r := s.execute()
	retry := source.schedule.retries[historyUnit+key]
	t.Logf("versions %s -> %s -> %s, receipts %s -> %s -> %s, position %s, outcome %+v retry %v coverage %s", priorVersion, firstVersion, version(), priorReceipt, partial, receipt(), position(), r.databaseOutcome, retry.err, s.coverage(s.core))
	if !strings.Contains(fmt.Sprint(retry.err), "ledger tail rollback") || !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() {
		t.Fatal("missing tail failure")
	}
	if first == "" || position() != first || receipt() != partial || version() != firstVersion || pointer() != old || s.coverage(s.core) != "partial" || checkpoint() == "1" ||
		f.query("SELECT history_after='3' AND history_upper='6' AND history_done=0 AND history_resume_digest<>'' AND json_extract(head_evidence,'$.history.state')='pending' FROM opencode_session_state") != "1" {
		t.Fatal("partial publication", old, pointer())
	}
	check("rollback", history, false)
	check("old pointer", visible, true)
	sweep := s.adapter.sweep
	resume := f.query("SELECT history_resume_digest FROM opencode_session_state")
	generation := f.query("SELECT current_generation FROM opencode_session_state")
	f.exec(s.core.DB, "DROP TRIGGER ledger_tail")
	if err := s.core.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s.core, f.core = db, db
	s.attach()
	check("durable", history, false)
	if position() != first || pointer() != old || receipt() != partial {
		t.Fatal("lost durable position")
	}
	s.execute()
	t.Logf("resumed rows %d, sweep match %v, position %s, coverage %s, version %s, receipt %s", s.rows("page"), s.adapter.sweep == sweep, position(), s.coverage(s.core), version(), receipt())
	if version() != "4" || receipt() != priorReceipt || s.coverage(s.core) != "partial" || checkpoint() != "1" ||
		f.query("SELECT current_generation>? AND history_resume_digest=? AND history_sweep_id=? AND json_extract(head_evidence,'$.history.state')='sweep' FROM opencode_session_state", generation, resume, sweep) != "1" || s.rows("page") != 3 || s.adapter.sweep != sweep || pointer() == old || f.query("SELECT history_after='6' AND history_upper='6' AND history_done=1 AND current_status='finalized' FROM opencode_session_state") != "1" {
		t.Fatal("resume boundary")
	}
	history[3].ms = 30
	history[4] = ledgerRollbackFact{30, [5]int{1, 2, 3, 4, 15}}
	history = append(history, ledgerRollbackFact{6, base.counts})
	visible[0] = history[0]
	visible = append(visible[:3], history[3:]...)
	check("resume", history, false)
	check("published", visible, true)
	// Returning the original clears the dispute but cannot withdraw key 6
	// or undo either correction. A forced reread must also be idempotent.
	f.setAside(s.db, "replacement-ledger")
	f.move(original, f.path())
	s.db = f.connect(true)
	for _, v := range []string{"5", "6"} {
		if v == "6" {
			s.adapter.replayFromStart("ledger-replay", false)
		}
		s.done()
		if version() != v || f.query("SELECT coverage_version"+slot) != v || receipt() == priorReceipt || s.rows("page") != 5 || checkpoint() != "1" {
			t.Fatal("complete coverage", v, version(), receipt(), s.rows("page"))
		}
		check("restored "+v, history, false)
		check("source "+v, []ledgerRollbackFact{base, base, base, base, base}, true)
	}
}
