package scanruntime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestOpenCodeScanRestoreBoundary(t *testing.T) {
	ctx := t.Context()
	source := scheduledFixture(t)
	source.seed(1, 1001)
	source.done()
	cold := func(s *scheduledOpenCode) store.OpenCodeHistory {
		t.Helper()
		h, err := budgeted(func() (store.OpenCodeHistory, error) {
			return store.ReadOpenCodeHistory(ctx, s.root, s.databases[0].container)
		})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	first := cold(source)
	if first.History != store.OpenCodeHistoryComplete || first.HistoryObservedAt == "" {
		t.Fatalf("initial %+v", first)
	}
	const identity = "SELECT json_array(lineage,source_key) FROM logical_container_registrations JOIN opencode_session_state USING(container_slot)"
	const observation = "SELECT json_array(current_generation,current_observed_at,current_verified_at) FROM opencode_session_state"
	f := source.fixture
	stable := f.query(identity)
	initial := f.query(observation)
	if f.query("SELECT count(*) FROM opencode_session_state WHERE current_generation>0 AND current_observed_at<>'' AND current_verified_at<>''") != "1" {
		t.Fatal("missing baseline current")
	}
	source.checkKeys(1001)
	// Capture a committed prefix with a real object receipt and a prior successful observation.
	source.adapter.replayFromStart("restore-prefix", false)
	clock := &batchClock{now: time.Now()}
	source.databases[0].schedule.now = clock.read
	source.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" {
			clock.advance(databaseSlice)
		}
	}
	r := source.execute(waitingRound)
	partial := cold(source)
	if !r.databaseOutcome.More || r.databaseOutcome.Yielded != "waiting" || partial.HistoryObservedAt != first.HistoryObservedAt ||
		f.query(`SELECT count(*) FROM logical_container_registrations r JOIN opencode_session_state s USING(container_slot)
 WHERE r.history_sweep_id=s.history_sweep_id AND s.history_sweep_id<>'' AND length(r.history_source_object)>0
 AND s.history_done=0 AND s.history_after<>'' AND s.history_upper<>'' AND s.history_resume_digest<>'' AND s.head_evidence<>'{}'`) != "1" {
		t.Fatalf("missing partial sweep %+v %+v cursor=%s", partial, r.databaseOutcome, f.query("SELECT json_array(history_after,history_upper,history_done,length(history_resume_digest)) FROM opencode_session_state"))
	}
	t.Logf("backup after page %s of %s", f.query("SELECT history_after FROM opencode_session_state"), f.query("SELECT history_upper FROM opencode_session_state"))
	// Current verification can advance independently before the history yield.
	cached := f.query(observation)
	t.Logf("current before replay %s, at backup %s", initial, cached)
	source.checkKeys(1001)
	archive := filepath.Join(t.TempDir(), "portable")
	svc := backup.Service{Core: source.core, StateRoot: source.root, Version: "test", Vault: credentialvault.New(source.root, func(context.Context) (string, error) { return "source-machine", nil })}
	if _, err := svc.Create(ctx, archive, "test-only", false); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".agentdeck")
	if _, err := backup.Restore(ctx, archive, root, "test-only", func(context.Context) (string, error) { return "target-machine", nil }); err != nil {
		t.Fatal(err)
	}
	rounds := openBatchRounds(t, home)
	rounds.now = source.now
	g := &openCodeScanFixture{t: t, home: home, root: rounds.root, core: rounds.core}
	target := &scheduledOpenCode{batchRounds: rounds, fixture: g}
	target.attach()
	restored := cold(target)
	if restored.State != store.ContainerUnconfirmed || restored.History != store.OpenCodeHistoryUnproven || restored.HistoryObservedAt != first.HistoryObservedAt || target.coverage(target.core) == "complete" {
		t.Fatalf("restored coverage %+v", restored)
	}
	if g.query("SELECT count(*) FROM logical_container_registrations WHERE history_sweep_id IS NULL AND history_source_object IS NULL AND availability='unproven' AND length(object_proof)=0") != "1" ||
		g.query("SELECT count(*) FROM logical_container_lineages WHERE length(object_proof)=0") != "1" {
		t.Fatal("restored local object or sweep")
	}
	if g.query(`SELECT count(*) FROM opencode_session_state WHERE history_sweep_id='' AND history_after='' AND history_upper='' AND history_done=0 AND history_resume_digest='' AND head_evidence='{}'`) != "1" {
		t.Fatal("restored member progress")
	}
	if g.query(identity) != stable || g.query(observation) != cached {
		t.Fatalf("identity %s want %s, cache %s want %s", g.query(identity), stable, g.query(observation), cached)
	}
	if g.query("SELECT count(*) FROM opencode_record_state JOIN opencode_session_state USING(source_key) WHERE record_kind='current' AND generation=current_generation") != "1001" {
		t.Fatal("cached projection missing")
	}
	target.checkKeys(1001)
	// Identical contents at a new location must still be observed on both axes.
	target.db = g.create(true)
	target.seed(1, 1001)
	target.done()
	after := cold(target)
	if target.rows("page") != 1001 || target.rows("view") != 1001 || target.rows("publish") != 1001 || after.History != store.OpenCodeHistoryComplete || after.HistoryObservedAt == "" || after.HistoryObservedAt == first.HistoryObservedAt || g.query(identity) != stable {
		t.Fatalf("new observation %+v page=%d view=%d publish=%d", after, target.rows("page"), target.rows("view"), target.rows("publish"))
	}
	t.Logf("reobserved page=%d view=%d publish=%d", target.rows("page"), target.rows("view"), target.rows("publish"))
	target.checkKeys(1001)
	target.done()
	target.checkKeys(1001)
}
