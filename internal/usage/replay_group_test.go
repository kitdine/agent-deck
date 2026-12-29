package usage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// replayGroupFixture holds Claude archives with several sessions each. The
// checkpoint of an archive names only its last session.
type replayGroupFixture struct {
	t     *testing.T
	s     *Service
	facts []string
}

func newReplayGroupFixture(t *testing.T, archives map[string][]string) *replayGroupFixture {
	t.Helper()
	f := &replayGroupFixture{t: t, s: identityService(t)}
	for name, sessions := range archives {
		f.write(name, sessions...)
	}
	scanFacts(t, f.s)
	f.s.Failures = ingest.NewFailureCache(nil)
	f.s.CoverageBatch = true
	f.facts = f.counted()
	return f
}

func (f *replayGroupFixture) key(name string) sourceid.Key {
	return sourceid.PathKey(sourceid.Claude, sourceid.Transcript, filepath.Join(f.s.Home, ".claude", "projects", "fixture", name+".jsonl"))
}

func (f *replayGroupFixture) write(name string, sessions ...string) {
	f.t.Helper()
	var lines []string
	for _, session := range sessions {
		lines = append(lines, claudeAssistant(session, name+"-"+session, "2026-11-01T00:00:00Z", ""))
	}
	writeSource(f.t, f.key(name).Stored, lines...)
}

func (f *replayGroupFixture) counted() []string {
	f.t.Helper()
	return tableRows(f.t, f.s, `SELECT * FROM usage_events ORDER BY event_key`)
}

// mark commits what the closure of one session registers: its own request and
// one for every source it depends on.
func (f *replayGroupFixture) mark(reason ingest.ReplayReason, session string, names ...string) {
	f.t.Helper()
	ctx := f.t.Context()
	tx, err := f.s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	err = ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, session, ingest.DomainUsage, reason)
	for _, name := range names {
		err = errors.Join(err, ingest.MarkReplay(ctx, tx, f.key(name), ingest.DomainUsage, reason))
	}
	if err = errors.Join(err, tx.Commit()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *replayGroupFixture) capture(name, session string) ingest.UsageReplayCapture {
	f.t.Helper()
	capture, err := ingest.CaptureUsageReplay(f.t.Context(), f.s.Store.DB, f.key(name), session)
	if err != nil {
		f.t.Fatal(err)
	}
	return capture
}

func (f *replayGroupFixture) member(name, session string, names ...string) UsageReplayMember {
	f.t.Helper()
	member := UsageReplayMember{Capture: f.capture(name, session)}
	for _, name := range names {
		member.Members = append(member.Members, f.key(name))
	}
	return member
}

// pending lists the open requests: sessions by name, sources by file name.
func (f *replayGroupFixture) pending() []string {
	f.t.Helper()
	rows, err := f.s.Store.DB.QueryContext(f.t.Context(), `SELECT target_kind,target_key FROM usage_replay_pending`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	pending := []string{}
	for rows.Next() {
		var kind, key string
		if err := rows.Scan(&kind, &key); err != nil {
			f.t.Fatal(err)
		}
		pending = append(pending, kind+" "+strings.TrimSuffix(filepath.Base(key), ".jsonl"))
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	slices.Sort(pending)
	return pending
}

func (f *replayGroupFixture) wantPending(want ...string) {
	f.t.Helper()
	if got := f.pending(); !slices.Equal(got, want) {
		f.t.Fatalf("open requests %v, want %v", got, want)
	}
	if got := f.counted(); !slices.Equal(got, f.facts) {
		f.t.Fatalf("replay changed usage: %v -> %v", f.facts, got)
	}
}

func (f *replayGroupFixture) plan(id string) *SourcePlan {
	f.t.Helper()
	f.s.CoverageInventoryID = ""
	p, err := f.s.PlanSources(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	acceptUsageCoverage(f.t, f.s, id, p.Inventory)
	return p
}

func (f *replayGroupFixture) promote(p *SourcePlan, name string, members ...UsageReplayMember) {
	f.t.Helper()
	if err := p.PromoteReplayGroup(f.t.Context(), UsageReplayGroup{Key: f.key(name), Sessions: members}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *replayGroupFixture) scan(ctx context.Context, p *SourcePlan, first bool, names ...string) error {
	f.t.Helper()
	var paths []string
	for _, name := range names {
		paths = append(paths, f.key(name).Stored)
	}
	batch, err := p.Batch(paths, first)
	if err != nil {
		f.t.Fatal(err)
	}
	stats, err := f.s.ScanInventory(ctx, batch)
	if err == nil && stats["imported"]+stats["updated"] != 0 {
		f.t.Fatalf("replay imported usage: %v", stats)
	}
	return err
}

func (f *replayGroupFixture) finish(id string, want error) {
	f.t.Helper()
	if err := f.s.Store.FinishInventory(f.t.Context(), id, "complete"); !errors.Is(err, want) {
		f.t.Fatalf("finish %s: %v, want %v", id, err, want)
	}
}

// Both sessions of an archive are answered by one read from its start.
func TestUsagePlanPromoteReplayGroup(t *testing.T) {
	f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}})
	f.mark(ingest.ReasonEvidence, "first", "archive")
	f.mark(ingest.ReasonEvidence, "second", "archive")
	metrics := new(ingest.Metrics)
	coordinator := usagePlanCoordinator(t, f.s, metrics)
	p := f.plan("group")
	path := f.key("archive").Stored
	first, second := f.member("archive", "first", "archive"), f.member("archive", "second", "archive")
	for range 2 {
		f.promote(p, "archive", first, second)
	}
	entry := p.Inventory.Entries[0]
	if !p.NeedsBody(path) || len(entry.replayGroup) != 2 || entry.replayGroup[0].Capture != first.Capture || entry.replayGroup[1].Capture != second.Capture {
		t.Fatalf("repeated promotion %+v", entry.replayGroup)
	}
	batch, err := p.PlanForCoordinator(t.Context(), coordinator, []string{path}, true)
	if err != nil {
		t.Fatal(err)
	}
	coordinator.Start(t.Context())
	if stats, err := f.s.ScanInventory(t.Context(), batch); err != nil || stats["imported"]+stats["updated"] != 0 {
		t.Fatalf("replay: %v, %v", stats, err)
	}
	for _, count := range metrics.Counts() {
		if count.Key == "read_bytes" && count.Value != entry.Size {
			t.Fatalf("read %d of %d bytes", count.Value, entry.Size)
		}
	}
	f.wantPending()
	f.finish("group", nil)
	// The next round has nothing left to do.
	f.s.Coordinator, f.s.PreparedSources = nil, nil
	p = f.plan("next")
	if p.NeedsBody(path) {
		t.Fatal("the archive is still due")
	}
	if err := f.scan(t.Context(), p, true, "archive"); err != nil {
		t.Fatal(err)
	}
	f.finish("next", nil)
	f.wantPending()
}

// A request renewed after its capture keeps every request of the read open.
func TestUsagePlanReplayGroupKeepsNewerRequests(t *testing.T) {
	for _, session := range []string{"first", "second"} {
		for _, moment := range []string{"before promotion", "before read", "before commit"} {
			t.Run(session+" "+moment, func(t *testing.T) {
				f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}})
				f.mark(ingest.ReasonEvidence, "first", "archive")
				f.mark(ingest.ReasonEvidence, "second", "archive")
				p := f.plan("stale")
				members := []UsageReplayMember{f.member("archive", "first", "archive"), f.member("archive", "second", "archive")}
				renew := func() {
					// Only the session's own request changes, not the source's.
					identityExec(t, f.s, `INSERT OR REPLACE INTO usage_replay_pending(client,domain,target_kind,target_key,reasons,evidence_digest)
					  VALUES('claude','usage','session',?,'["takeover"]','')`, session)
				}
				if moment == "before promotion" {
					renew()
					if err := p.PromoteReplayGroup(t.Context(), UsageReplayGroup{Key: f.key("archive"), Sessions: members}); !errors.Is(err, ingest.ErrSourceChanged) {
						t.Fatalf("promoted a stale capture: %v", err)
					}
				} else {
					f.promote(p, "archive", members...)
				}
				switch moment {
				case "before read":
					renew()
				case "before commit":
					f.s.afterSourceReduced = func(string) { renew() }
				}
				before := tableRows(t, f.s, `SELECT * FROM usage_source_files`)
				// Without its group the source is still read, but ends nothing.
				if err := f.scan(t.Context(), p, true, "archive"); !ingest.NeedsRetry(err) || errors.Is(err, ErrReplayUnbound) != (moment == "before promotion") {
					t.Fatalf("stale group: %v", err)
				}
				f.s.afterSourceReduced = nil
				f.wantPending("session first", "session second", "source archive")
				if after := tableRows(t, f.s, `SELECT * FROM usage_source_files`); !slices.Equal(after, before) {
					t.Fatalf("a refused read moved the checkpoint: %v -> %v", before, after)
				}
				f.finish("stale", store.ErrCoverageIncomplete)

				p = f.plan("retry")
				f.promote(p, "archive", f.member("archive", "first", "archive"), f.member("archive", "second", "archive"))
				if err := f.scan(t.Context(), p, true, "archive"); err != nil {
					t.Fatal(err)
				}
				f.wantPending()
				f.finish("retry", nil)
			})
		}
	}
}

// Facts, checkpoint, coverage and every request are one transaction.
func TestUsagePlanReplayGroupIsAtomic(t *testing.T) {
	f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}})
	f.mark(ingest.ReasonEvidence, "first", "archive")
	f.mark(ingest.ReasonEvidence, "second", "archive")
	p := f.plan("atomic")
	f.promote(p, "archive", f.member("archive", "first", "archive"), f.member("archive", "second", "archive"))
	ledger := func() string {
		var state []string
		for _, table := range []string{"usage_events", "usage_request_facts", "usage_source_files", "usage_sessions", "usage_replay_pending", "source_domain_checkpoints"} {
			state = append(append(state, table), tableRows(t, f.s, "SELECT * FROM "+table)...)
		}
		return strings.Join(state, "\n")
	}
	before := ledger()
	for _, event := range []string{"DELETE ON usage_replay_pending WHEN OLD.target_kind='source'", "UPDATE ON usage_replay_pending WHEN OLD.target_key='second'",
		"DELETE ON usage_replay_pending WHEN OLD.target_key='second'", "UPDATE ON source_domain_checkpoints"} {
		identityExec(t, f.s, `CREATE TRIGGER synthetic_crash BEFORE `+event+` BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
		if err := f.scan(t.Context(), p, true, "archive"); err == nil || !strings.Contains(err.Error(), "synthetic crash") {
			t.Fatalf("%s: %v", event, err)
		}
		identityExec(t, f.s, `DROP TRIGGER synthetic_crash`)
		if ledger() != before {
			t.Fatalf("%s: a failed replay left rows behind", event)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	f.s.afterSourceReduced = func(string) { cancel() }
	if err := f.scan(canceled, p, true, "archive"); !errors.Is(err, context.Canceled) || ledger() != before {
		t.Fatalf("canceled replay: %v", err)
	}
	f.s.afterSourceReduced = nil
	f.finish("atomic", store.ErrCoverageIncomplete)
	if err := f.scan(t.Context(), p, true, "archive"); err != nil {
		t.Fatal(err)
	}
	f.wantPending()
	f.finish("atomic", nil)
}

// A group that cannot name every dependency is refused, and a plan that goes
// on without it does not cover the source.
func TestUsagePlanReplayGroupRefusesIncompleteClosure(t *testing.T) {
	f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}, "other": {"other"}})
	p := f.plan("incomplete")
	f.mark(ingest.ReasonEvidence, "first", "archive")
	f.mark(ingest.ReasonEvidence, "second", "archive")
	first, second := f.member("archive", "first", "archive"), f.member("archive", "second", "archive")
	unnamed, unrelated := first, first
	unnamed.Members, unrelated.Members = nil, []sourceid.Key{f.key("other")}
	absent := UsageReplayMember{Capture: f.capture("other", "other"), Members: []sourceid.Key{f.key("other")}}
	kind := f.key("archive")
	kind.Kind = sourceid.Sidecar
	for name, group := range map[string]UsageReplayGroup{
		"no sessions":                {Key: f.key("archive")},
		"no dependencies":            {Key: f.key("archive"), Sessions: []UsageReplayMember{unnamed, second}},
		"source not a dependency":    {Key: f.key("archive"), Sessions: []UsageReplayMember{unrelated, second}},
		"checkpoint session missing": {Key: f.key("archive"), Sessions: []UsageReplayMember{first}},
		"earlier session missing":    {Key: f.key("archive"), Sessions: []UsageReplayMember{second}},
		"repeated session":           {Key: f.key("archive"), Sessions: []UsageReplayMember{first, second, second}},
		"nothing requested":          {Key: f.key("other"), Sessions: []UsageReplayMember{absent}},
		"unknown source":             {Key: f.key("absent"), Sessions: []UsageReplayMember{first, second}},
		"another kind":               {Key: kind, Sessions: []UsageReplayMember{first, second}},
	} {
		if err := p.PromoteReplayGroup(t.Context(), group); err == nil {
			t.Errorf("%s: promoted", name)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.PromoteReplayGroup(canceled, UsageReplayGroup{Key: f.key("archive"), Sessions: []UsageReplayMember{first, second}}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled promotion: %v", err)
	}
	for _, entry := range p.Inventory.Entries {
		if entry.forceReplay || entry.replayGroup != nil || entry.replayClosure != nil || p.NeedsBody(entry.Path) {
			t.Fatalf("a refused group changed the plan: %+v", entry)
		}
	}
	if err := f.scan(t.Context(), p, true, "archive", "other"); err == nil {
		t.Fatal("covered a source with open requests")
	}
	f.wantPending("session first", "session second", "source archive")
	f.finish("incomplete", store.ErrCoverageIncomplete)
}

// After an interrupted round the source is due again, but the plan does not
// know its group yet. New usage is still counted, and nothing ends until the
// group is promoted.
func TestUsagePlanReplayWithoutGroupEndsNothing(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "scan", true: "single promotion"}[own], func(t *testing.T) {
			f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}})
			f.mark(ingest.ReasonEvidence, "first", "archive")
			f.mark(ingest.ReasonEvidence, "second", "archive")
			f.write("archive", "first", "second", "third")
			p := f.plan("alone")
			if own {
				if _, err := p.PromoteReplay(t.Context(), f.key("archive").Stored); err != nil {
					t.Fatal(err)
				}
			}
			batch, err := p.Batch([]string{f.key("archive").Stored}, true)
			if err != nil {
				t.Fatal(err)
			}
			if stats, err := f.s.ScanInventory(t.Context(), batch); !errors.Is(err, ErrReplayUnbound) || !ingest.NeedsRetry(err) || stats["imported"] != 1 {
				t.Fatalf("scan: %v, %v", stats, err)
			}
			f.facts = f.counted()
			if len(f.facts) != 3 {
				t.Fatalf("counted %v", f.facts)
			}
			f.wantPending("session first", "session second", "source archive")
			f.finish("alone", store.ErrCoverageIncomplete)
			// Every other read says so too, and a rebuild leaves the next
			// scan due.
			p = f.plan("again")
			if own {
				if _, err := p.PromoteReplay(t.Context(), f.key("archive").Stored); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.scan(t.Context(), p, true, "archive"); !errors.Is(err, ErrReplayUnbound) {
				t.Fatalf("a repeated read reported %v", err)
			}
			f.s.CoverageInventoryID, f.s.CoverageBatch = "", false
			identityExec(t, f.s, `DELETE FROM settings WHERE key='watch.fingerprint.usage'`)
			if _, warnings, err := f.s.Rebuild(t.Context()); err != nil || !slices.Equal(warnings, []string{"usage_source_unstable"}) {
				t.Fatalf("rebuild: %v, %v", warnings, err)
			}
			if n := identityCount(t, f.s, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`); n != 0 {
				t.Fatal("a rebuild settled a source with unbound requests")
			}
			f.s.CoverageBatch = true
			f.wantPending("session first", "session second", "source archive")

			p = f.plan("group")
			f.promote(p, "archive", f.member("archive", "first", "archive"), f.member("archive", "second", "archive"))
			if err := f.scan(t.Context(), p, true, "archive"); err != nil {
				t.Fatal(err)
			}
			f.wantPending()
			f.finish("group", nil)
		})
	}
}

// The only session of an archive was requested, and another one is appended
// before the interrupted read runs again. The read still answers the request
// it was bound to, whichever way the plan knew it.
func TestUsagePlanReplaySurvivesAppendedSession(t *testing.T) {
	bind := map[string]func(*testing.T, *replayGroupFixture, *SourcePlan){
		"captured": func(*testing.T, *replayGroupFixture, *SourcePlan) {},
		"single promotion": func(t *testing.T, f *replayGroupFixture, p *SourcePlan) {
			if _, err := p.PromoteReplay(t.Context(), f.key("archive").Stored); err != nil {
				t.Fatal(err)
			}
		},
		"group": func(t *testing.T, f *replayGroupFixture, p *SourcePlan) {
			f.promote(p, "archive", f.member("archive", "first", "archive"))
		},
	}
	settled := func(t *testing.T, f *replayGroupFixture) {
		t.Helper()
		f.wantPending()
		p := f.plan("next")
		if p.NeedsBody(f.key("archive").Stored) {
			t.Fatal("the archive is still due")
		}
		if err := f.scan(t.Context(), p, true, "archive"); err != nil {
			t.Fatal(err)
		}
		f.finish("next", nil)
	}
	start := func(t *testing.T) *replayGroupFixture {
		f := newReplayGroupFixture(t, map[string][]string{"archive": {"first"}})
		f.mark(ingest.ReasonEvidence, "first", "archive")
		f.write("archive", "first", "second")
		return f
	}
	for name, promote := range bind {
		t.Run(name, func(t *testing.T) {
			f := start(t)
			p := f.plan("round")
			promote(t, f, p)
			batch, err := p.Batch([]string{f.key("archive").Stored}, true)
			if err != nil {
				t.Fatal(err)
			}
			if stats, err := f.s.ScanInventory(t.Context(), batch); err != nil || stats["imported"] != 1 {
				t.Fatalf("scan: %v, %v", stats, err)
			}
			if f.facts = f.counted(); len(f.facts) != 2 {
				t.Fatalf("counted %v", f.facts)
			}
			f.finish("round", nil)
			settled(t, f)
		})
	}
	// The checkpoint already names the appended session. A single promotion
	// cannot reach the earlier one and says so. Its own group ends it.
	t.Run("after an unbound read", func(t *testing.T) {
		f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second"}})
		f.mark(ingest.ReasonEvidence, "first", "archive")
		p := f.plan("single")
		if _, err := p.PromoteReplay(t.Context(), f.key("archive").Stored); err != nil {
			t.Fatal(err)
		}
		if err := f.scan(t.Context(), p, true, "archive"); !errors.Is(err, ErrReplayUnbound) {
			t.Fatalf("an unbound request was not reported: %v", err)
		}
		f.wantPending("session first", "source archive")
		p = f.plan("group")
		f.promote(p, "archive", f.member("archive", "first", "archive"))
		if err := f.scan(t.Context(), p, true, "archive"); err != nil {
			t.Fatal(err)
		}
		f.finish("group", nil)
		settled(t, f)
	})
	// The request is renewed, or needs another source as well.
	t.Run("renewed before commit", func(t *testing.T) {
		f := start(t)
		p := f.plan("round")
		f.s.afterSourceReduced = func(string) { f.mark(ingest.ReasonTakeover, "first", "archive") }
		if err := f.scan(t.Context(), p, true, "archive"); !errors.Is(err, ingest.ErrSourceChanged) || errors.Is(err, ErrReplayUnbound) {
			t.Fatalf("a renewed request: %v", err)
		}
		f.s.afterSourceReduced = nil
		f.wantPending("session first", "source archive")
	})
	t.Run("another holder", func(t *testing.T) {
		f := newReplayGroupFixture(t, map[string][]string{"archive": {"first"}, "other": {"first", "last"}})
		f.mark(ingest.ReasonEvidence, "first", "archive", "other")
		f.write("archive", "first", "second")
		p := f.plan("round")
		batch, err := p.Batch([]string{f.key("archive").Stored}, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.ScanInventory(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
		f.facts = f.counted()
		f.wantPending("session first", "source other")
	})
}

// A session's request ends with the last of its sources, in whichever order
// they commit. The checkpoint of the archive does not show that it holds
// "second", so the session's own file must not end the request by itself.
func TestUsagePlanReplayGroupWaitsForEveryDependency(t *testing.T) {
	for _, order := range [][2]string{{"archive", "own"}, {"own", "archive"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			f := newReplayGroupFixture(t, map[string][]string{"archive": {"second", "first"}, "own": {"second"}})
			f.mark(ingest.ReasonEvidence, "first", "archive")
			f.mark(ingest.ReasonEvidence, "second", "archive", "own")
			p := f.plan("order")
			if _, err := p.PromoteReplay(t.Context(), f.key("own").Stored); err != nil {
				t.Fatal(err)
			}
			f.promote(p, "archive", f.member("archive", "first", "archive"), f.member("archive", "second", "archive", "own"))
			if err := f.scan(t.Context(), p, true, order[0]); err != nil {
				t.Fatal(err)
			}
			if order[0] == "archive" {
				f.wantPending("session second", "source own")
			} else {
				f.wantPending("session first", "session second", "source archive")
			}
			f.finish("order", store.ErrCoverageIncomplete)
			if err := f.scan(t.Context(), p, false, order[1]); err != nil {
				t.Fatal(err)
			}
			f.wantPending()
			f.finish("order", nil)
		})
	}
	// A dependency outside the discovery, and one that appeared later, keep
	// the request of their session only.
	t.Run("missing and late", func(t *testing.T) {
		f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second", "third"}})
		for _, session := range []string{"first", "second", "third"} {
			f.mark(ingest.ReasonEvidence, session, "archive")
		}
		p := f.plan("missing")
		f.promote(p, "archive", f.member("archive", "first", "archive", "gone"), f.member("archive", "second", "archive"), f.member("archive", "third", "archive"))
		identityExec(t, f.s, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind) VALUES('/late.jsonl','late',0,0,'','second','claude','transcript')`)
		if err := f.scan(t.Context(), p, true, "archive"); err != nil {
			t.Fatal(err)
		}
		f.wantPending("session first", "session second")
		if n := identityCount(t, f.s, `SELECT count(*) FROM usage_replay_pending WHERE json_array_length(completed_sources)=1`); n != 2 {
			t.Fatal("the read archive is not recorded as completed")
		}
	})
}

// Two requests of one round can name different sessions of an archive.
func TestUsagePlanReplayGroupExtends(t *testing.T) {
	f := newReplayGroupFixture(t, map[string][]string{"archive": {"first", "second", "third"}})
	f.mark(ingest.ReasonEvidence, "first", "archive")
	f.mark(ingest.ReasonEvidence, "third", "archive")
	p := f.plan("extend")
	f.promote(p, "archive", f.member("archive", "first", "archive"), f.member("archive", "third", "archive"))
	sealed, err := p.Batch([]string{f.key("archive").Stored}, true)
	if err != nil {
		t.Fatal(err)
	}
	// The second request renews the one of the source.
	f.mark(ingest.ReasonTakeover, "second", "archive")
	f.promote(p, "archive", f.member("archive", "second", "archive"))
	if len(sealed.Entries[0].replayGroup) != 2 || len(sealed.Entries[0].replayClosure) != 2 {
		t.Fatalf("a returned batch changed: %+v", sealed.Entries[0].replayGroup)
	}
	if err := f.scan(t.Context(), p, true, "archive"); err != nil {
		t.Fatal(err)
	}
	f.wantPending()
	f.finish("extend", nil)
}
