package scanruntime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestUsagePublicationSurvivesSessionFailure(t *testing.T) {
	root := physicalTempDir(t)
	index, err := store.OpenSessions(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	index.Close()
	r := newRound(t.TempDir())
	r.openSessions = func(context.Context, string) (*store.Store, error) {
		return nil, errors.New("session index unavailable")
	}
	publications := 0
	r.publishFullServing = func(ctx context.Context, stateRoot string) (desktop.ServingSnapshot, bool, error) {
		publications++
		return r.desktopService(stateRoot).PublishObservedSnapshotWithCommit(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}, false, nil)
	}
	r.executeProduction(context.Background(), root, false)
	if r.result.Usage.State != "completed" || r.result.Session.State != "failed" {
		t.Fatalf("domain results: usage=%+v session=%+v", r.result.Usage, r.result.Session)
	}
	if publications != 1 {
		t.Fatalf("successful usage publications=%d", publications)
	}
	if r.publication == nil || !r.publication.Payload.Data.Usage.Available {
		t.Fatal("successful usage has no available serving publication")
	}
}

func TestIdentityPendingStillClassifiesReadableSessions(t *testing.T) {
	ctx := context.Background()
	home, root := t.TempDir(), t.TempDir()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	missing := filepath.Join(home, ".codex", "sessions", "unreadable-copy.jsonl")
	writeUnassessedSource(t, missing)
	if _, err := core.DB.Exec(`INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash) VALUES('codex','transcript',?,'old',0,0,'')`, missing); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('pending','codex','parent','pending','2026-11-15T12:00:00Z','m',10,1,?,0)`, missing); err != nil {
		t.Fatal(err)
	}
	if _, err := index.DB.Exec(`INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at)
 VALUES('readable.jsonl','current',0,0,0,'prefix',1,1,'2026-11-15T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := index.DB.Exec(`INSERT INTO session_metadata(source_path,client,session_id,project,model,parser_version,first_at,last_at)
 VALUES('readable.jsonl','claude','work-new','project','m',1,'2026-11-15T12:00:00Z','2026-11-15T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	r := newRound(home)
	r.inventoryID = r.id
	g, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = core.AcceptInventory(ctx, r.id, g.Epoch, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = r.finishUsage(ctx, core, usage.New(core, home), false, usage.Inventory{}); err != nil {
		t.Fatal(err)
	}
	r.settleUsage(ctx, core)
	if err = r.settlement.err; !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		t.Fatalf("settlement: %v", err)
	}
	if err := r.projectAndClassify(ctx, root, core, index); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		t.Fatalf("lost numerical pending result: %v", err)
	}
	var automatic, reason string
	if err := core.DB.QueryRow(`SELECT automatic,reason_code FROM session_origins WHERE client='claude' AND session_id='work-new'`).Scan(&automatic, &reason); err != nil || automatic != "work" || reason != "default_work" {
		t.Fatalf("readable session not classified: %s %s %v", automatic, reason, err)
	}
}

func TestIdentityIncompleteInventoryCannotReportCompleted(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	path := filepath.Join(home, ".codex", "sessions", "unreadable-copy.jsonl")
	writeUnassessedSource(t, path)
	for _, q := range []string{
		`INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash) VALUES('codex','transcript','` + path + `','missing',0,0,'')`,
		`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','parent','e','2026-10-01T00:00:00Z','gpt-5',10,1,'` + path + `',0)`,
	} {
		if _, err = db.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	g, err := db.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AcceptInventory(ctx, "identity", g.Epoch, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, seal, err := finishUsageInventory(ctx, db, usage.New(db, home), "identity", false)
	if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		t.Fatalf("inventory %v", err)
	}
	if _, settleErr, coverageErr := db.SettleUsageInventory(ctx, seal, time.Now(), time.Minute); coverageErr != nil || (settleErr != nil && settleErr != store.ErrTelemetrySourceIdentityPending) {
		t.Fatalf("settle=%v coverage=%v", settleErr, coverageErr)
	}
	finishDomainInventory(db, "identity", err)
	var state string
	if err = db.DB.QueryRow(`SELECT state FROM inventory_runs WHERE inventory_id='identity'`).Scan(&state); err != nil || state != "partial" {
		t.Fatalf("inventory state %q %v", state, err)
	}
	if got := failedUsage(store.ErrTelemetrySourceIdentityPending, 0); got.State == "completed" || got.ErrorCode != "source_identity_pending" {
		t.Fatalf("result %+v", got)
	}
	// Normal source cleanup permits the next inventory without a user setting.
	if _, err = db.DB.Exec(`DELETE FROM usage_events; DELETE FROM usage_source_files`); err != nil {
		t.Fatal(err)
	}
	if err = db.AcceptInventory(ctx, "recovery", g.Epoch, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, seal, err = finishUsageInventory(ctx, db, usage.New(db, home), "recovery", false); err != nil {
		t.Fatal(err)
	}
	if _, settleErr, coverageErr := db.SettleUsageInventory(ctx, seal, time.Now(), time.Minute); coverageErr != nil || settleErr != nil {
		t.Fatalf("settle=%v coverage=%v", settleErr, coverageErr)
	}
	if err = db.DB.QueryRow(`SELECT state FROM inventory_runs WHERE inventory_id='recovery'`).Scan(&state); err != nil || state != "complete" {
		t.Fatalf("recovery %q %v", state, err)
	}
}

// These tests exercise a still-present legacy source with an unproved
// generation. A truly missing source releases the ownership gate.
func writeUnassessedSource(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

// The TestI3Writer and TestI3Entry fixtures drive the real core, session index,
// usage inventory finish, identity preparation, settlement, projection and
// classification through an isolated round that follows the T2 assembly of the
// call table in the telemetry-settlement-contention architecture. It is not
// the production round or its scan scheduling, which T2 settlement-integration
// rewires and verifies.
const (
	i3aCounted    = "019a1234-abcd-7000-8000-0000000000c1"
	i3aSuppressed = "019a1234-abcd-7000-8000-0000000000c2"
	i3aUncertain  = "019a1234-abcd-7000-8000-0000000000c3"
	i3aLate       = "019a1234-abcd-7000-8000-0000000000c4"
	i3aRetained   = "019a1234-abcd-7000-8000-0000000000c5"
)

var i3aNow = time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)

type i3aFixture struct {
	root, home  string
	core, index *store.Store
}

func i3aExec(t *testing.T, db *store.Store, q string, args ...any) {
	t.Helper()
	if _, err := db.DB.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func i3aObservation(t *testing.T, db *store.Store, key, thread, response string) {
	t.Helper()
	i3aExec(t, db, `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES(?,'import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','2026-10-01T01:02:03Z','','2026-10-01T01:02:03Z','gpt-5',?,'','',?,'',13,3,7,2,1,'s','pending','ownership_not_settled')`, key, response, thread)
}

func i3aNativeKey(response, thread string) string {
	return fmt.Sprintf("codex:response:%x:execution:%s", sha256.Sum256([]byte(response)), thread)
}

func i3aRollout(home, thread string) string {
	return filepath.Join(home, ".codex", "sessions", "rollout-2026-10-01T01-02-03-"+thread+".jsonl")
}

// newI3aFixture holds one counted OTel contribution (K1), an observation whose
// equal rollout execution an older writer committed without settling it (K2),
// and an observation that a rollout fact without a response ID may repeat (K3).
// counted names further threads whose observations are counted beforehand.
func newI3aFixture(t *testing.T, counted ...string) *i3aFixture {
	t.Helper()
	ctx := context.Background()
	f := &i3aFixture{home: t.TempDir(), root: physicalTempDir(t)}
	t.Setenv("HOME", f.home)
	var err error
	if f.core, err = store.Open(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.core.Close() })
	if f.index, err = store.OpenSessions(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.index.Close() })
	i3aExec(t, f.core, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('inv0',1,'2026-10-02T00:00:00Z',0,'complete')`)
	i3aObservation(t, f.core, "K1", i3aCounted, "r1")
	for i, thread := range counted {
		i3aObservation(t, f.core, fmt.Sprintf("K%d", 5+i), thread, fmt.Sprintf("r%d", 5+i))
	}
	if got, err := f.core.SettleTelemetry(ctx, i3aNow, time.Minute); err != nil || got.Owned != 1+len(counted) {
		t.Fatalf("fixture settlement %+v %v", got, err)
	}
	i3aObservation(t, f.core, "K2", i3aSuppressed, "r2")
	path2 := i3aRollout(f.home, i3aSuppressed)
	key2 := i3aNativeKey("r2", i3aSuppressed)
	i3aExec(t, f.core, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind) VALUES(?,'i',0,0,'',?,?,'codex','transcript')`, path2, i3aSuppressed, i3aSuppressed)
	i3aExec(t, f.core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,'codex',?,'r2','2026-10-01T01:02:03Z','gpt-5',13,3,7,2,?,5)`, key2, i3aSuppressed, path2)
	i3aExec(t, f.core, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')`, key2)
	i3aObservation(t, f.core, "K3", i3aUncertain, "r3")
	path3 := i3aRollout(f.home, i3aUncertain)
	i3aExec(t, f.core, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind) VALUES(?,'i',0,0,'',?,?,'codex','transcript')`, path3, i3aUncertain, i3aUncertain)
	i3aExec(t, f.core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES('legacy3','codex',?,'legacy3','2026-10-01T01:02:03Z','gpt-5',13,3,7,2,?,5)`, i3aUncertain, path3)
	return f
}

// publishRollout publishes one rollout execution of thread through the real
// source settlement: begin, admit, write only an admitted fact, finalize and
// commit. It reports whether the fact was admitted.
func (f *i3aFixture) publishRollout(t *testing.T, thread, response string, input int) bool {
	t.Helper()
	ctx := context.Background()
	tx, err := f.core.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	batch, err := store.BeginRolloutSettlement(ctx, tx, thread)
	if err != nil {
		t.Fatal(err)
	}
	path, key := i3aRollout(f.home, thread), i3aNativeKey(response, thread)
	if _, err := tx.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
	  VALUES(?,'i',1,1,'',?,?,'codex','transcript') ON CONFLICT(path) DO NOTHING`, path, thread, thread); err != nil {
		t.Fatal(err)
	}
	admit, _, err := batch.Admit(ctx, tx, store.RolloutExecution{Thread: thread, ResponseDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(response))),
		Source: path, EventKey: key, Family: "codex_response",
		UsageEvidenceVector: store.UsageEvidenceVector{Session: thread, Model: "gpt-5", EventAt: "2026-10-01T01:02:03Z", Input: int64(input), CachedInput: 3, Output: 7, Write: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if admit {
		if _, err := tx.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
		  VALUES(?,'codex',?,?,'2026-10-01T01:02:03Z','gpt-5',?,3,7,2,?,0)`, key, thread, response, input, path); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')`, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Finalize(ctx, tx, i3aNow); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return admit
}

type i3aOptions struct {
	usageOnly, batched bool
	usageErr           error        // the usage scan fails before settlement
	sessionErr         error        // the session scan fails
	publication        func()       // publishes sources during the usage scan
	beforeFinish       func()       // runs after the usage scan, before the inventory finish
	beforePrepare      func()       // runs between the inventory finish and preparation
	beforeSettle       func()       // runs between preparation and settlement
	afterUsage         func()       // runs after usageDone, before the session domain resumes
	publish            func() error // nil publishes successfully
}

// i3aSaved is what the usage domain keeps before it wakes the session domain.
type i3aSaved struct {
	state                  string
	finishErr, prepareErr  error
	prepared               bool
	settleErr              error
	settled                store.TelemetrySettleResult
	coreState, sessionKept string // both inventories' terminal states, read before settlement
}

type i3aOutcome struct {
	trace                        []string
	settles, attempts, published int
	saved                        i3aSaved
	usageState, sessionState     string
	usageErr, sessionErr         error
}

func (f *i3aFixture) inventoryState(t *testing.T, db *store.Store, id string) string {
	t.Helper()
	var state string
	if err := db.DB.QueryRow(`SELECT state FROM inventory_runs WHERE inventory_id=?`, id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

// runI3aRound is one isolated round in the T2 order: the usage domain finishes
// coverage, prepares identities, settles once, keeps its result and then wakes
// the session domain, which projects committed attribution and classifies
// without settling again. A batched round commits two checkpoint batches in
// both domains, finishes both inventories, reads their terminal states and
// then settles once.
func runI3aRound(t *testing.T, f *i3aFixture, inventory string, o i3aOptions) i3aOutcome {
	t.Helper()
	ctx := context.Background()
	var out i3aOutcome
	step := func(s string) { out.trace = append(out.trace, s) }
	var sources []store.InventorySource
	if o.batched {
		for _, name := range []string{"batch-a.jsonl", "batch-b.jsonl"} {
			sources = append(sources, store.InventorySource{Path: filepath.Join(f.home, ".codex", "sessions", name), Identity: "id-" + name, End: 10})
		}
		if err := f.index.AcceptInventory(ctx, inventory, 1, sources, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	g, err := f.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.core.AcceptInventory(ctx, inventory, g.Epoch, sources, time.Now()); err != nil {
		t.Fatal(err)
	}
	service := usage.New(f.core, f.home)
	pending := func(err error) bool { return errors.Is(err, store.ErrTelemetrySourceIdentityPending) }
	project := func() error {
		step("project")
		if err := telemetry.ProjectSessionIndex(ctx, f.core, f.index); err != nil {
			return err
		}
		step("classify")
		_, err := sessionorigin.Reconcile(ctx, f.core, f.index, sessionorigin.ReconcileOptions{StateRoot: f.root, Home: f.home, Now: func() time.Time { return i3aNow }})
		return err
	}
	// Usage domain.
	step("usage.scan")
	if o.batched {
		step("session.scan")
		for i, source := range sources {
			for _, domain := range []*store.Store{f.core, f.index} {
				tx, err := domain.DB.Begin()
				if err != nil {
					t.Fatal(err)
				}
				if domain == f.core {
					err = store.CommitUsageSourceCoverage(ctx, tx, inventory, source.Path, source.Identity, "codex", source.End, source.End)
				} else {
					err = store.CommitSourceCoverage(ctx, tx, inventory, source.Path, source.Identity, source.End, source.End)
				}
				if err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			step(fmt.Sprintf("batch:%d", i+1))
		}
	}
	if o.publication != nil {
		step("usage.publish")
		o.publication()
	}
	switch {
	case o.usageErr != nil:
		out.usageState, out.usageErr = "failed", o.usageErr
		finishDomainInventory(f.core, inventory, o.usageErr)
	default:
		if o.beforeFinish != nil {
			o.beforeFinish()
		}
		step("usage.finish")
		var seal *store.UsageSettlement
		_, seal, out.saved.finishErr = finishUsageInventory(ctx, f.core, service, inventory, false)
		if out.saved.finishErr != nil && !pending(out.saved.finishErr) {
			out.usageState, out.usageErr = "failed", out.saved.finishErr
			break
		}
		if o.batched {
			step("session.finish")
			if err := finishAcceptedInventory(ctx, f.index, inventory, false); err != nil {
				t.Fatal(err)
			}
			out.saved.coreState = f.inventoryState(t, f.core, inventory)
			out.saved.sessionKept = f.inventoryState(t, f.index, inventory)
			step("inventories:" + out.saved.coreState + "/" + out.saved.sessionKept)
		}
		if o.beforePrepare != nil {
			o.beforePrepare()
		}
		step("prepare")
		out.saved.prepared, out.saved.prepareErr = service.PrepareSourceIdentities(ctx)
		if o.beforeSettle != nil {
			o.beforeSettle()
		}
		step("settle")
		out.settles++
		var coverageErr error
		out.saved.settled, out.saved.settleErr, coverageErr = f.core.SettleUsageInventory(ctx, seal, i3aNow, time.Minute)
		if err := out.saved.settleErr; err != nil && !pending(err) {
			out.usageState, out.usageErr = "failed", err
			finishDomainInventory(f.core, inventory, err)
			break
		}
		out.usageErr = errors.Join(out.saved.finishErr, out.saved.prepareErr, out.saved.settleErr)
		out.usageErr = errors.Join(out.usageErr, coverageErr)
		out.usageState = "completed"
		if out.usageErr != nil {
			out.usageState = "failed"
		}
	}
	out.saved.state = out.usageState
	step("usageDone")
	if o.afterUsage != nil {
		o.afterUsage()
	}
	// Session domain.
	if !o.usageOnly {
		if !o.batched {
			step("session.scan")
		}
		switch {
		case o.sessionErr != nil:
			out.sessionState, out.sessionErr = "failed", o.sessionErr
		default:
			err := project()
			if pending(out.usageErr) {
				err = errors.Join(err, store.ErrTelemetrySourceIdentityPending)
			}
			out.sessionErr = err
			out.sessionState = "completed"
			if err != nil {
				out.sessionState = "failed"
			} else {
				step("fingerprint")
				if err := f.core.SetSetting(ctx, "watch.fingerprint.session", inventory); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// Derived publication follows a completed usage result only. The retry is
	// local to this driver; the real publication retry and deduplication are
	// verified by T2 settlement-integration.
	if out.usageState == "completed" {
		for range 2 {
			step("publish.attempt")
			out.attempts++
			var err error
			if o.publish != nil {
				err = o.publish()
			}
			if err == nil {
				step("publish.ok")
				out.published++
				break
			}
		}
	}
	return out
}

func (f *i3aFixture) dump(t *testing.T, db *store.Store, q string, args ...any) map[string]string {
	t.Helper()
	rows, err := db.DB.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *i3aFixture) count(t *testing.T, db *store.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func i3aSame(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v want %v", what, got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v want %v", what, got, want)
		}
	}
}

// check compares the ledger with the fixture's own values: every listed
// thread keeps exactly one counted fact of 13/3/7/2, the contributions and
// markers are exactly the listed ones, and the projected OTel sessions are
// exactly the counted ones.
func (f *i3aFixture) check(t *testing.T, states, links map[string]string, projected []string, fingerprint bool) {
	t.Helper()
	i3aSame(t, "states", f.dump(t, f.core, `SELECT observation_key,state||'/'||reason FROM telemetry_observations`), states)
	threads := []string{i3aCounted, i3aSuppressed, i3aUncertain}
	if _, ok := states["K5"]; ok {
		threads = append(threads, i3aRetained)
	}
	for _, thread := range threads {
		if n := f.count(t, f.core, `SELECT count(*) FROM usage_events WHERE client='codex' AND session_id=? AND model='gpt-5' AND substr(event_at,1,10)='2026-10-01'
		  AND input_tokens=13 AND cached_input_tokens=3 AND output_tokens=7 AND cache_read_tokens=0 AND cache_creation_tokens=0 AND cache_write_tokens=2
		  AND cache_write_5m_tokens=0 AND cache_write_1h_tokens=0`, thread); n != 1 {
			t.Fatalf("thread %s has %d counted facts of 13/3/7/2", thread, n)
		}
	}
	i3aSame(t, "links", f.dump(t, f.core, `SELECT observation_key,event_key FROM telemetry_contributions`), links)
	markers := map[string]string{}
	for key := range links {
		markers[map[string]string{"K1": i3aCounted, "K4": i3aLate, "K5": i3aRetained}[key]] = "codex-otel-background"
	}
	i3aSame(t, "markers", f.dump(t, f.core, `SELECT session_id,source_kind FROM telemetry_sessions WHERE client='codex'`), markers)
	wantProjected := map[string]string{}
	for _, thread := range projected {
		wantProjected[thread] = "codex"
	}
	i3aSame(t, "projection", f.dump(t, f.index, `SELECT session_id,client FROM session_metadata WHERE substr(source_path,1,5)='otel:'`), wantProjected)
	if _, ok, err := f.core.Setting(context.Background(), "watch.fingerprint.session"); err != nil || ok != fingerprint {
		t.Fatalf("session fingerprint present=%t want %t err=%v", ok, fingerprint, err)
	}
}

func (f *i3aFixture) coverage(t *testing.T, inventory, want string) {
	t.Helper()
	if got := f.inventoryState(t, f.core, inventory); got != want {
		t.Fatalf("inventory %s state=%q want %q", inventory, got, want)
	}
}

func i3aTrace(t *testing.T, got i3aOutcome, want ...string) {
	t.Helper()
	if strings.Join(got.trace, " ") != strings.Join(want, " ") {
		t.Fatalf("trace\n%s\nwant\n%s", strings.Join(got.trace, " "), strings.Join(want, " "))
	}
}

const (
	i3aStateOwned    = "otel_owned/no_jsonl_evidence"
	i3aStateReplaced = "jsonl_owned/jsonl_equivalent_execution"
	i3aStateWaiting  = "pending/ownership_not_settled"
)

var (
	i3aSettled  = map[string]string{"K1": i3aStateOwned, "K2": i3aStateReplaced, "K3": i3aStateWaiting}
	i3aK1Linked = map[string]string{"K1": "otel:K1"}
)

// TestI3Writer checks order and count of each round shape.
func TestI3Writer(t *testing.T) {
	ordinary := []string{"usage.scan", "usage.finish", "prepare", "settle", "usageDone", "session.scan", "project", "classify", "fingerprint", "publish.attempt", "publish.ok"}
	t.Run("ordinaryDualSuccess", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{})
		i3aTrace(t, out, ordinary...)
		if out.settles != 1 || out.attempts != 1 || out.published != 1 || out.usageState != "completed" || out.sessionState != "completed" ||
			out.saved.finishErr != nil || out.saved.prepareErr != nil || out.saved.settleErr != nil {
			t.Fatalf("outcome %+v", out)
		}
		f.check(t, i3aSettled, i3aK1Linked, []string{i3aCounted}, true)
		f.coverage(t, "round", "complete")
	})
	t.Run("batchedRound", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{batched: true})
		i3aTrace(t, out, "usage.scan", "session.scan", "batch:1", "batch:2", "usage.finish", "session.finish", "inventories:pending/complete",
			"prepare", "settle", "usageDone", "project", "classify", "fingerprint", "publish.attempt", "publish.ok")
		if out.settles != 1 || out.published != 1 || out.saved.coreState != "pending" || out.saved.sessionKept != "complete" {
			t.Fatalf("outcome %+v", out)
		}
		if n := f.count(t, f.index, `SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id='round' AND state='complete' AND committed_end=captured_end`); n != 2 {
			t.Fatalf("session checkpoints committed: %d", n)
		}
		f.check(t, i3aSettled, i3aK1Linked, []string{i3aCounted}, true)
		f.coverage(t, "round", "complete")
	})
	t.Run("scopeUsage", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{usageOnly: true})
		i3aTrace(t, out, "usage.scan", "usage.finish", "prepare", "settle", "usageDone", "publish.attempt", "publish.ok")
		if out.settles != 1 || out.published != 1 || out.usageState != "completed" {
			t.Fatalf("outcome %+v", out)
		}
		f.check(t, i3aSettled, i3aK1Linked, nil, false)
		f.coverage(t, "round", "complete")
	})
	t.Run("sessionFailure", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{sessionErr: errors.New("session index unavailable")})
		i3aTrace(t, out, "usage.scan", "usage.finish", "prepare", "settle", "usageDone", "session.scan", "publish.attempt", "publish.ok")
		if out.settles != 1 || out.published != 1 || out.usageState != "completed" || out.sessionState != "failed" {
			t.Fatalf("outcome %+v", out)
		}
		f.check(t, i3aSettled, i3aK1Linked, nil, false)
		f.coverage(t, "round", "complete")
	})
	t.Run("usageFailsBeforeSettlement", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{usageErr: errors.New("usage scan failed")})
		// The session domain projects confirmed results only and never settles.
		i3aTrace(t, out, "usage.scan", "usageDone", "session.scan", "project", "classify", "fingerprint")
		if out.settles != 0 || out.attempts != 0 || out.usageState != "failed" || out.sessionState != "completed" {
			t.Fatalf("outcome %+v", out)
		}
		f.check(t, map[string]string{"K1": i3aStateOwned, "K2": i3aStateWaiting, "K3": i3aStateWaiting}, i3aK1Linked, []string{i3aCounted}, true)
		f.coverage(t, "round", "failed")
	})
	t.Run("projectionFailure", func(t *testing.T) {
		f := newI3aFixture(t)
		i3aExec(t, f.index, `CREATE TRIGGER i3a_fail_projection BEFORE INSERT ON session_sources BEGIN SELECT RAISE(ABORT,'projection unavailable'); END`)
		out := runI3aRound(t, f, "round", i3aOptions{})
		i3aTrace(t, out, "usage.scan", "usage.finish", "prepare", "settle", "usageDone", "session.scan", "project", "publish.attempt", "publish.ok")
		if out.settles != 1 || out.published != 1 || out.usageState != "completed" || out.sessionState != "failed" || out.sessionErr == nil {
			t.Fatalf("outcome %+v", out)
		}
		f.check(t, i3aSettled, i3aK1Linked, nil, false)
		// The next round projects; it settles once more and changes nothing.
		i3aExec(t, f.index, `DROP TRIGGER i3a_fail_projection`)
		again := runI3aRound(t, f, "round2", i3aOptions{})
		i3aTrace(t, again, ordinary...)
		f.check(t, i3aSettled, i3aK1Linked, []string{i3aCounted}, true)
	})
	t.Run("lateEvidence", func(t *testing.T) {
		f := newI3aFixture(t)
		out := runI3aRound(t, f, "round", i3aOptions{afterUsage: func() { i3aObservation(t, f.core, "K4", i3aLate, "r4") }})
		i3aTrace(t, out, ordinary...)
		late := map[string]string{"K1": i3aStateOwned, "K2": i3aStateReplaced, "K3": i3aStateWaiting, "K4": i3aStateWaiting}
		f.check(t, late, i3aK1Linked, []string{i3aCounted}, true)
		// Late evidence waits for the next round, which settles it once.
		next := runI3aRound(t, f, "round2", i3aOptions{})
		i3aTrace(t, next, ordinary...)
		late["K4"] = i3aStateOwned
		f.check(t, late, map[string]string{"K1": "otel:K1", "K4": "otel:K4"}, []string{i3aCounted, i3aLate}, true)
	})
	t.Run("publicationAttemptsCountedLocally", func(t *testing.T) {
		f := newI3aFixture(t)
		calls := 0
		out := runI3aRound(t, f, "round", i3aOptions{publish: func() error {
			calls++
			if calls == 1 {
				return errors.New("raced by an unrelated commit")
			}
			return nil
		}})
		if out.attempts != 2 || out.published != 1 || out.settles != 1 {
			t.Fatalf("outcome %+v", out)
		}
		failed := runI3aRound(t, f, "round2", i3aOptions{publish: func() error { return errors.New("unavailable") }})
		if failed.attempts != 2 || failed.published != 0 || failed.settles != 1 {
			t.Fatalf("failing publication %+v", failed)
		}
		f.check(t, i3aSettled, i3aK1Linked, []string{i3aCounted}, true)
	})
}

// orphanReappears stores a Codex fact whose source row is gone and whose file
// is absent, then returns the step that writes the file back. Between the
// inventory finish and settlement this is the real way the store's readiness
// can change without another core write: a missing orphan path no longer
// releases the identity gate once it exists again.
func (f *i3aFixture) orphanReappears(t *testing.T) func() {
	t.Helper()
	path := filepath.Join(f.home, ".codex", "sessions", "copy-reappears.jsonl")
	i3aExec(t, f.core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('orphan','codex','other','orphan','2026-10-01T00:00:00Z','gpt-5',10,1,?,0)`, path)
	return func() { writeUnassessedSource(t, path) }
}

// unassess makes one stored Codex source with facts lose its identity, as a
// concurrent publication of an unassessed copy does.
func (f *i3aFixture) unassess(t *testing.T) {
	t.Helper()
	path := filepath.Join(f.home, ".codex", "sessions", "unreadable-copy.jsonl")
	writeUnassessedSource(t, path)
	i3aExec(t, f.core, `INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash) VALUES('codex','transcript',?,'missing',0,0,'')`, path)
	i3aExec(t, f.core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('unassessed','codex','other','unassessed','2026-10-01T00:00:00Z','gpt-5',10,1,?,0)`, path)
}

func (f *i3aFixture) reassess(t *testing.T) {
	t.Helper()
	i3aExec(t, f.core, `UPDATE usage_source_files SET thread_id='' WHERE path=?`, filepath.Join(f.home, ".codex", "sessions", "unreadable-copy.jsonl"))
}

type i3aEntryCase struct {
	name   string
	opts   func(t *testing.T, f *i3aFixture) i3aOptions
	states map[string]string
	// finishPending and settlePending name the step that reports pending.
	finishPending, settlePending bool
}

func i3aEntryCases() []i3aEntryCase {
	return []i3aEntryCase{
		// The inventory finish finds an unassessed source; a concurrent
		// preparation assesses it before this round prepares and settles once.
		{"finishPendingSettlementSucceeds", func(t *testing.T, f *i3aFixture) i3aOptions {
			return i3aOptions{beforeFinish: func() { f.unassess(t) }, beforePrepare: func() { f.reassess(t) }}
		}, map[string]string{"K1": i3aStateReplaced, "K2": i3aStateReplaced, "K3": i3aStateWaiting, "K5": i3aStateOwned}, true, false},
		// The inventory finish succeeds; an orphan Codex fact file reappears
		// before the single settlement, which commits and reports pending.
		{"settlementPending", func(t *testing.T, f *i3aFixture) i3aOptions {
			return i3aOptions{beforeSettle: f.orphanReappears(t)}
		}, map[string]string{"K1": i3aStateReplaced, "K2": i3aStateWaiting, "K3": i3aStateWaiting, "K5": i3aStateOwned}, false, true},
	}
}

// runI3aEntry runs one identity-pending round on a ledger with two counted
// OTel contributions and a projection made before the round. During the
// round's usage scan the real source settlement publishes an equal rollout
// execution of K1, which replaces K1 in that transaction, and an unequal one
// of K5, which is held for proof while K5 stays counted.
func runI3aEntry(t *testing.T, c i3aEntryCase) (*i3aFixture, i3aOutcome) {
	t.Helper()
	f := newI3aFixture(t, i3aRetained)
	if err := telemetry.ProjectSessionIndex(context.Background(), f.core, f.index); err != nil {
		t.Fatal(err)
	}
	i3aSame(t, "projection before the round", f.dump(t, f.index, `SELECT session_id,client FROM session_metadata WHERE substr(source_path,1,5)='otel:'`),
		map[string]string{i3aCounted: "codex", i3aRetained: "codex"})
	opts := c.opts(t, f)
	opts.publication = func() {
		if !f.publishRollout(t, i3aCounted, "r1", 13) {
			t.Fatal("the equal execution of K1 was not admitted")
		}
		if f.publishRollout(t, i3aRetained, "r5", 12) {
			t.Fatal("an unproved count of K5 was admitted")
		}
	}
	return f, runI3aRound(t, f, "round", opts)
}

// TestI3Entry injects the two identity-pending branches of an ordinary round.
func TestI3Entry(t *testing.T) {
	pendingTrace := []string{"usage.scan", "usage.publish", "usage.finish", "prepare", "settle", "usageDone", "session.scan", "project", "classify"}
	for _, c := range i3aEntryCases() {
		t.Run(c.name, func(t *testing.T) {
			f, out := runI3aEntry(t, c)
			i3aTrace(t, out, pendingTrace...)
			saved := out.saved
			// Each step's own result: only the named step reports pending.
			if errors.Is(saved.finishErr, store.ErrTelemetrySourceIdentityPending) != c.finishPending || (!c.finishPending && saved.finishErr != nil) ||
				saved.prepareErr != nil ||
				errors.Is(saved.settleErr, store.ErrTelemetrySourceIdentityPending) != c.settlePending || (!c.settlePending && saved.settleErr != nil) {
				t.Fatalf("finish=%v prepare=%v settle=%v", saved.finishErr, saved.prepareErr, saved.settleErr)
			}
			// A ready settlement suppresses K2 and changes no counted usage; a
			// pending one leaves every thread untouched.
			if saved.settled != (store.TelemetrySettleResult{}) {
				t.Fatalf("settlement result %+v", saved.settled)
			}
			// The usage domain saved its pending failure before waking the
			// session domain, which reports the same error after projecting.
			if out.settles != 1 || out.attempts != 0 || saved.state != "failed" || out.usageState != "failed" || out.sessionState != "failed" ||
				!errors.Is(out.usageErr, store.ErrTelemetrySourceIdentityPending) || !errors.Is(out.sessionErr, store.ErrTelemetrySourceIdentityPending) {
				t.Fatalf("outcome %+v", out)
			}
			// K1's replacement committed in the round: its OTel event, link and
			// marker are gone, its execution counts once with the alias, and the
			// projection made before the round no longer lists it. K5 keeps its
			// counted contribution beside the held candidate.
			f.check(t, c.states, map[string]string{"K5": "otel:K5"}, []string{i3aRetained}, false)
			if n := f.count(t, f.core, `SELECT count(*) FROM usage_events WHERE event_key IN ('otel:K1',?)`, i3aNativeKey("r1", i3aCounted)); n != 1 ||
				f.count(t, f.core, `SELECT count(*) FROM usage_events WHERE event_key=?`, i3aNativeKey("r1", i3aCounted)) != 1 {
				t.Fatal("K1 is not counted exactly once by its rollout execution")
			}
			i3aSame(t, "aliases", f.dump(t, f.core, `SELECT evidence_key,canonical_key FROM usage_correction_evidence WHERE kind='alias'`),
				map[string]string{"otel:K1": i3aNativeKey("r1", i3aCounted)})
			i3aSame(t, "held candidates", f.dump(t, f.core, `SELECT candidate_key,old_keys||'|'||json_extract(candidate_json,'$.Input') FROM usage_correction_evidence
			  WHERE kind='pending' AND thread_id=?`, i3aRetained), map[string]string{i3aNativeKey("r5", i3aRetained): `["otel:K5"]|12`})
			if n := f.count(t, f.core, `SELECT count(*) FROM session_origins WHERE client='codex' AND session_id=?`, i3aRetained); n != 1 {
				t.Fatalf("readable session classified %d times", n)
			}
			// Coverage of the first branch is partial. The second branch's
			// coverage is judged by settlementPendingCoverageIsPartial.
			if c.finishPending {
				f.coverage(t, "round", "partial")
			}
		})
	}
	// This gate is unconditional, including when no acceptance flags are set.
	t.Run("settlementPendingCoverageIsPartial", func(t *testing.T) {
		for _, c := range i3aEntryCases() {
			f, _ := runI3aEntry(t, c)
			f.coverage(t, "round", "partial")
		}
	})
}
