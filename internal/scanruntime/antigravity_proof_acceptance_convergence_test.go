package scanruntime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// These are the controlled sequences in proof-acceptance. The archived
// transcripts establish the shape of a torn line, not the rewrite schedule.
const (
	convergenceUsage   = ingest.AntigravityProofUsage
	convergenceSession = ingest.AntigravityProofSession
	convergenceK       = `{"type":"CHECKPOINT","step_index":0}` + "\n"
)

func convergenceStep(step int, word string) string {
	return fixture.Planner(step, step+10, `,"text":"`+word+`"`)
}

func convergenceLog(t *testing.T, name string) (home, native, path string) {
	t.Helper()
	home = t.TempDir()
	native = fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, false), "proof", "", "")
	return home, native, fixture.Log(t, native, "proof", name, convergenceStep(1, "Alpha"))
}

type convergenceIndexes struct {
	acpStores
	home, state                    string
	usageFailures, sessionFailures *ingest.FailureCache
}

func convergenceOpen(t *testing.T, home, state string) *convergenceIndexes {
	t.Helper()
	ctx := t.Context()
	lock, err := store.AcquireScanLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	uf, err := core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	sf, err := core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	return &convergenceIndexes{acpStores{core, index}, home, state, uf, sf}
}

type convergenceWant struct {
	published       string
	read            int // native record bytes for this scan, zero for a skip
	malformed       int // usage only
	rebuild, reject bool
}

type convergenceProgress struct{ usage.ScanProgress }

func (*convergenceProgress) Start()                        {}
func (*convergenceProgress) Stop()                         {}
func (p *convergenceProgress) Update(v usage.ScanProgress) { p.ScanProgress = v }

// Run exactly one consumer with a fresh capability. The coordinator measures
// only its native record stream, so a skip, an append and a full replay are
// distinguishable even when the resulting documents are identical.
func (p *convergenceIndexes) run(t *testing.T, domain ingest.AntigravityProofDomain, want convergenceWant) *ingest.AntigravityProofRecord {
	t.Helper()
	ctx := t.Context()
	sources, err := ingest.Discover(p.home)
	if err != nil || len(sources) != 1 {
		t.Fatalf("discovered %d sources: %v", len(sources), err)
	}
	src := sources[0]
	proofs := store.NewAntigravityProofRound(ctx, p.state, store.AntigravityProofAccess{
		Usage: p.core, Session: p.sessions, AllWriters: true,
		UsageFailures: p.usageFailures, SessionFailures: p.sessionFailures,
	})
	if proofs == nil {
		t.Fatal("dual publication unavailable")
	}
	defer proofs.Close()
	var metrics ingest.Metrics
	c := ingest.NewCoordinator(sources, ingest.Options{AntigravityMetrics: &metrics})
	defer c.Close()
	var before string
	if want.reject {
		before = p.checkpointRows(t, src.Path)
	}
	db, query, failures := p.core, "SELECT identity,size,cursor,prefix_hash,antigravity_proof FROM usage_source_files WHERE path=?", p.usageFailures
	if domain == convergenceUsage {
		s := usage.New(p.core, p.home)
		s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
		s.ProofRound, s.Failures, s.Coordinator = proofs, failures, c
		var changes map[string]int
		if want.rebuild {
			var warnings, expected []string
			changes, warnings, err = s.Rebuild(ctx)
			if want.reject {
				expected = []string{"usage_source_rebuild_failed"}
			}
			if err != nil || !slices.Equal(warnings, expected) {
				t.Fatalf("usage rebuild warnings %v, want %v: %v", warnings, expected, err)
			}
		} else {
			progress := &convergenceProgress{}
			s.Progress = progress
			changes, err = s.Scan(ctx)
			if !want.reject && (progress.Processed != 1 || (progress.Skipped == 1) != (want.read == 0)) {
				t.Fatalf("unexpected usage progress %+v: %v", progress.ScanProgress, err)
			}
		}
		if n, ok := changes["malformed"]; !ok || n != want.malformed || changes["native_conflicts"] != 0 || changes["files"] != 1 {
			t.Fatalf("usage changes %v, want malformed=%d: %v", changes, want.malformed, err)
		}
	} else {
		db, query, failures = p.sessions, "SELECT identity,size,cursor,prefix_hash,antigravity_proof FROM session_sources WHERE source_path=?", p.sessionFailures
		scan := session.ScanWithOptions
		if want.rebuild {
			scan = session.RebuildWithOptions
		}
		var result session.ScanResult
		result, err = scan(ctx, db.DB, p.home, session.ScanOptions{ProofRound: proofs, Failures: failures, Coordinator: c})
		if !want.reject && (result.Sources+result.Skipped != 1 || (result.Skipped == 1) != (!want.rebuild && want.read == 0)) {
			t.Fatalf("unexpected session result %+v: %v", result, err)
		}
	}
	if want.reject {
		if !want.rebuild {
			issues := ingest.SourceIssues(err, p.home)
			if len(issues) != 1 || issues[0].Reason != "source_unreadable" || !ingest.NeedsRetry(err) || !failures.NeedsRetry() || failures.CanLendAntigravity(src.Path) {
				t.Fatalf("domain %d: want one retryable source_unreadable, got %+v: %v", domain, issues, err)
			}
		}
		if before != p.checkpointRows(t, src.Path) {
			t.Fatalf("domain %d rejection changed a protected checkpoint", domain)
		}
		return nil
	}
	if err != nil || !failures.CanLendAntigravity(src.Path) {
		t.Fatalf("domain %d failed or retained a failure: %v", domain, err)
	}
	if !want.rebuild {
		var read int64 = -1
		for _, n := range metrics.Counts() {
			if n.Key == "read_bytes" {
				read = n.Value
			}
		}
		if read != int64(want.read) {
			t.Fatalf("domain %d read %d bytes, want %d", domain, read, want.read)
		}
	}
	var identity, prefix string
	var size, cursor int64
	var raw []byte
	if err := db.DB.QueryRowContext(ctx, query, src.Path).Scan(&identity, &size, &cursor, &prefix, &raw); err != nil {
		t.Fatal(err)
	}
	row, ok := proofs.Store(domain).Row(src, identity, size, cursor, prefix)
	record, err := ingest.DecodeAntigravityProofRecord(raw, row)
	if !ok || err != nil || record == nil || cursor != int64(len(want.published)) || record.Current().Digest != sha256.Sum256([]byte(want.published)) {
		t.Fatalf("domain %d: invalid publication at %d, want %d, bound=%v: %v", domain, cursor, len(want.published), ok, err)
	}
	return record
}

func (p *convergenceIndexes) both(t *testing.T, data string, read int) (usageP, sessionP *ingest.AntigravityProofRecord) {
	t.Helper()
	want := convergenceWant{published: data, read: read}
	usageP = p.run(t, convergenceUsage, want)
	sessionP = p.run(t, convergenceSession, want)
	if acpRow(t, p.core.DB, "SELECT prefix_hash FROM usage_source_files") != acpRow(t, p.sessions.DB, "SELECT prefix_hash FROM session_sources") {
		t.Fatal("stored prefix states differ")
	}
	return usageP, sessionP
}

func convergenceClean(t *testing.T, lender, target *ingest.AntigravityProofRecord, data string) {
	t.Helper()
	clean, ok := lender.Replaces(target)
	if !ok || clean.Cursor != int64(len(data)) || clean.Digest != sha256.Sum256([]byte(data)) {
		t.Fatalf("replacement=%t clean=%d, want exact clean prefix of %d bytes", ok, clean.Cursor, len(data))
	}
}

func convergenceOnlyP(t *testing.T, record *ingest.AntigravityProofRecord) {
	t.Helper()
	b, err := record.MarshalBinary()
	if err != nil || len(b) != 159 { // Format 1 without a replacement.
		t.Fatalf("wanted P only, got %d bytes: %v", len(b), err)
	}
}

func convergenceState(t *testing.T, db acpStores, events, visible string) {
	t.Helper()
	got := acpRow(t, db.core.DB, `SELECT printf('%d:%d:%s',e.turn_index,e.input_tokens,
			CASE WHEN w.state='classified' AND w.activity_kind='conversation' THEN w.message_class ELSE 'unexpected' END)
		FROM usage_events e LEFT JOIN usage_work_signals w USING(client,session_id,turn_index)
		WHERE e.client='antigravity' AND e.session_id='proof' ORDER BY e.turn_index`)
	if strings.ReplaceAll(got, "\n", " ") != events {
		t.Fatalf("turn:input:class = %q, want %q", got, events)
	}
	expected := strings.Fields(visible)
	for _, word := range []string{"Alpha", "Beta", "Fourth", "Fifth", "Sixth", "BackupOnly", "Gamma", "crash", "Alphx"} {
		hits, err := session.Search(t.Context(), db.sessions.DB, word)
		want := 0
		if slices.Contains(expected, word) {
			want = 1
		}
		if err != nil || len(hits) != want {
			t.Fatalf("search %s returned %d, want %d: %v", word, len(hits), want, err)
		}
	}
}

func TestAntigravityProofAcceptanceConvergence(t *testing.T) {
	a, b := convergenceStep(1, "Alpha"), convergenceStep(2, "Beta")
	clean := convergenceK + a
	torn, full := clean+b[len(b)/2:], clean+b
	if len(a) != 183 || len(clean) != 220 || len(torn) != 311 || len(full) != 402 {
		t.Fatal("A/K/B fixture drift")
	}
	for _, tc := range []struct {
		name                             string
		usageLeads, sessionLeads, direct bool
	}{
		{"usage", true, false, false}, {"session", false, true, false}, {"both", true, true, false},
		{"direct_usage", true, false, true}, {"direct_session", false, true, true}, {"direct_both", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, native, path := convergenceLog(t, platform.AntigravityPrimaryLog)
			p := convergenceOpen(t, home, acpStateRoot(t))
			u, s := p.both(t, a, 183)
			convergenceOnlyP(t, u)
			convergenceOnlyP(t, s)
			convergenceState(t, p.acpStores, "2:11:none", "Alpha")
			fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, clean)
			if tc.usageLeads {
				convergenceClean(t, p.run(t, convergenceUsage, convergenceWant{published: clean, read: 220}), s, clean)
			}
			if tc.sessionLeads {
				current := p.run(t, convergenceSession, convergenceWant{published: clean, read: 220})
				if !tc.usageLeads {
					convergenceClean(t, current, u, clean)
				} else {
					convergenceOnlyP(t, current)
				}
			}
			convergenceState(t, p.acpStores, "2:11:none", "Alpha")
			fixture.Append(t, path, b[len(b)/2:])
			var up, sp *ingest.AntigravityProofRecord
			if tc.usageLeads {
				up = p.run(t, convergenceUsage, convergenceWant{published: torn, read: 91, malformed: 1})
				convergenceClean(t, up, s, clean)
			} else if tc.direct {
				// Baseline order: usage reads all 311 before session reads the suffix.
				up = p.run(t, convergenceUsage, convergenceWant{published: torn, read: 311, malformed: 1})
				convergenceOnlyP(t, up)
			}
			if tc.sessionLeads {
				sp = p.run(t, convergenceSession, convergenceWant{published: torn, read: 91})
				if !tc.usageLeads {
					convergenceClean(t, sp, u, clean)
				}
			} else if tc.direct {
				sp = p.run(t, convergenceSession, convergenceWant{published: torn, read: 311})
				convergenceOnlyP(t, sp)
			}
			if !tc.direct {
				convergenceState(t, p.acpStores, "2:11:none", "Alpha")
				if tc.usageLeads {
					if got := p.run(t, convergenceUsage, convergenceWant{published: torn}); *got != *up {
						t.Fatal("usage skip changed the publication")
					}
				} else {
					up = p.run(t, convergenceUsage, convergenceWant{published: torn, read: 311, malformed: 1})
					convergenceOnlyP(t, up)
				}
				if tc.sessionLeads {
					if got := p.run(t, convergenceSession, convergenceWant{published: torn}); *got != *sp {
						t.Fatal("session skip changed the publication")
					}
				} else {
					sp = p.run(t, convergenceSession, convergenceWant{published: torn, read: 311})
					convergenceOnlyP(t, sp)
				}
			}
			convergenceState(t, p.acpStores, "2:11:none", "Alpha")
			againU, againS := p.both(t, torn, 0)
			if *againU != *up || *againS != *sp || up.Current() != sp.Current() {
				t.Fatal("rescan changed proofs or the two prefixes differ")
			}
			convergenceState(t, p.acpStores, "2:11:none", "Alpha")
			fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, full)
			p.both(t, full, 402)
			convergenceState(t, p.acpStores, "2:11:none 3:12:none", "Alpha Beta")
		})
	}
}

func TestAntigravityProofAcceptanceNewSteps(t *testing.T) {
	a := convergenceStep(1, "Alpha")
	// The user message is the classification fixture from TestAntigravityUsageCursor.
	clean := `{"type":"USER_INPUT","step_index":3,"text":"fix the crash"}` + "\n" + convergenceStep(4, "Fourth")
	fifth := convergenceStep(5, "Fifth")
	suffix := fifth[len(fifth)/2:] + convergenceStep(6, "Sixth")
	for _, tc := range []struct {
		name             string
		leader, follower ingest.AntigravityProofDomain
	}{
		{"usage", convergenceUsage, convergenceSession},
		{"session", convergenceSession, convergenceUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, native, path := convergenceLog(t, platform.AntigravityPrimaryLog)
			p := convergenceOpen(t, home, acpStateRoot(t))
			u, s := p.both(t, a, len(a))
			target := s
			if tc.follower == convergenceUsage {
				target = u
			}
			fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, clean)
			convergenceClean(t, p.run(t, tc.leader, convergenceWant{published: clean, read: len(clean)}), target, clean)
			if tc.leader == convergenceUsage {
				convergenceState(t, p.acpStores, "2:11:none 5:14:fault", "Alpha")
			} else {
				convergenceState(t, p.acpStores, "2:11:none", "crash Fourth")
			}
			fixture.Append(t, path, suffix)
			leader := p.run(t, tc.leader, convergenceWant{published: clean + suffix, read: len(suffix), malformed: 1})
			convergenceClean(t, leader, target, clean)
			const events = "2:11:none 5:14:fault 7:16:none"
			if tc.leader == convergenceUsage {
				convergenceState(t, p.acpStores, events, "Alpha")
			} else {
				convergenceState(t, p.acpStores, "2:11:none", "crash Fourth Sixth")
			}
			borrower := p.run(t, tc.follower, convergenceWant{published: clean + suffix, read: len(clean + suffix), malformed: 1})
			convergenceOnlyP(t, borrower)
			convergenceState(t, p.acpStores, events, "crash Fourth Sixth")
			p.both(t, clean+suffix, 0)
			convergenceState(t, p.acpStores, events, "crash Fourth Sixth")
		})
	}
}

func TestAntigravityProofAcceptanceProtectedPrefix(t *testing.T) {
	a, b := convergenceStep(1, "Alpha"), convergenceStep(2, "Beta")
	half := b[len(b)/2:]
	clean := convergenceK + a
	for _, tc := range []struct {
		name            string
		protected, peer ingest.AntigravityProofDomain
	}{
		{"shorter_session", convergenceUsage, convergenceSession},
		{"shorter_usage", convergenceSession, convergenceUsage},
		{"first_session", convergenceUsage, convergenceSession},
		{"first_usage", convergenceSession, convergenceUsage},
		{"rebuilt_session", convergenceUsage, convergenceSession},
		{"republished_target", convergenceSession, convergenceUsage},
		{"borrower_cannot_endorse", convergenceUsage, convergenceSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, native, path := convergenceLog(t, platform.AntigravityPrimaryLog)
			p := convergenceOpen(t, home, acpStateRoot(t))
			original := p.run(t, tc.protected, convergenceWant{published: a, read: len(a)})
			var other, fresh *ingest.AntigravityProofRecord
			if !strings.HasPrefix(tc.name, "first_") {
				other = p.run(t, tc.peer, convergenceWant{published: a, read: len(a)})
			}
			rewrite := func(data string) { fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, data) }
			tip := clean + half
			events, visible := "2:11:none", "Alpha"
			switch tc.name {
			case "shorter_session", "shorter_usage":
				fixture.Append(t, path, b)
				p.run(t, tc.protected, convergenceWant{published: a + b, read: len(b)})
				if tc.protected == convergenceUsage {
					events += " 3:12:none"
				} else {
					visible += " Beta"
				}
				tip = a + half
				rewrite(tip)
				// The shorter publication does not cover the lost B even
				// before its owner reads the new suffix.
				p.run(t, tc.protected, convergenceWant{reject: true})
			case "first_session", "first_usage", "rebuilt_session":
				rewrite(clean)
				convergenceOnlyP(t, p.run(t, tc.peer, convergenceWant{published: clean, read: len(clean), rebuild: tc.name == "rebuilt_session"}))
				fixture.Append(t, path, half)
			case "republished_target":
				rewrite(clean)
				lender := p.run(t, tc.peer, convergenceWant{published: clean, read: len(clean)})
				convergenceClean(t, lender, original, clean)
				rewrite(a)
				fresh = p.run(t, tc.protected, convergenceWant{published: a, rebuild: true})
				convergenceOnlyP(t, fresh)
				if _, ok := lender.Replaces(fresh); ok || *fresh == *original {
					t.Fatal("session rebuild retained the old target for identical bytes")
				}
				rewrite(tip)
			case "borrower_cannot_endorse":
				rewrite(clean)
				convergenceClean(t, p.run(t, tc.protected, convergenceWant{published: clean, read: len(clean)}), other, clean)
				fixture.Append(t, path, half)
				convergenceOnlyP(t, p.run(t, tc.peer, convergenceWant{published: tip, read: len(tip)}))
				fixture.Append(t, path, b)
				p.run(t, tc.protected, convergenceWant{published: tip + b, read: len(half + b), malformed: 1})
				events += " 3:12:none"
				if err := os.Truncate(path, int64(len(tip))); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name != "borrower_cannot_endorse" {
				appended := p.run(t, tc.peer, convergenceWant{published: tip, read: len(half), malformed: 1})
				if fresh != nil {
					convergenceClean(t, appended, original, clean)
					if _, ok := appended.Replaces(fresh); ok {
						t.Fatal("append retargeted the replacement to the new publication ID")
					}
				} else {
					convergenceOnlyP(t, appended)
				}
			}
			for attempt := 0; attempt < 3; attempt++ {
				if attempt == 2 {
					fixture.Append(t, path, convergenceStep(3, "Gamma"))
				}
				p.run(t, tc.protected, convergenceWant{reject: true})
				convergenceState(t, p.acpStores, events, visible)
			}
			rewrite(clean + b)
			p.both(t, clean+b, len(clean+b))
			convergenceState(t, p.acpStores, "2:11:none 3:12:none", "Alpha Beta")
		})
	}
}

func TestAntigravityProofAcceptanceDamagedRewrite(t *testing.T) {
	a, b := convergenceStep(1, "Alpha"), convergenceStep(2, "Beta")
	clean := convergenceK + a
	half := b[len(b)/2:]
	fifth := convergenceStep(5, "Fifth")
	for _, name := range []string{"unseen", "renamed", "changed_byte", "lost_tail", "other_root"} {
		t.Run(name, func(t *testing.T) {
			home, native, path := convergenceLog(t, platform.AntigravityPrimaryLog)
			p := convergenceOpen(t, home, acpStateRoot(t))
			_, s := p.both(t, a, len(a))
			events := "2:11:none"
			logName := platform.AntigravityPrimaryLog
			damaged := convergenceStep(4, "Fourth") + fifth[len(fifth)/2:]
			switch name {
			case "renamed":
				logName = platform.AntigravityFullLog
				next := platform.AntigravityLogPath(native, "proof", logName)
				old := convergenceStat(t, path)
				if err := os.Rename(path, next); err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(old, convergenceStat(t, next)) {
					t.Fatal("rename changed physical log")
				}
				path = next
			case "changed_byte", "lost_tail":
				fixture.Log(t, native, "proof", logName, clean)
				convergenceClean(t, p.run(t, convergenceUsage, convergenceWant{published: clean, read: len(clean)}), s, clean)
				if name == "changed_byte" {
					damaged = strings.Replace(clean, "Alpha", "Alphx", 1) + half
				} else {
					suffix := half + convergenceStep(3, "Gamma")
					fixture.Append(t, path, suffix)
					convergenceClean(t, p.run(t, convergenceUsage, convergenceWant{published: clean + suffix, read: len(suffix), malformed: 1}), s, clean)
					events += " 4:13:none"
					damaged = clean + half
				}
			case "other_root":
				other := convergenceOpen(t, home, acpStateRoot(t))
				_, target := other.both(t, a, len(a))
				fixture.Log(t, native, "proof", logName, clean)
				lender := other.run(t, convergenceUsage, convergenceWant{published: clean, read: len(clean)})
				convergenceClean(t, lender, target, clean)
				if _, ok := lender.Replaces(s); ok {
					t.Fatal("other state root endorsed local session")
				}
				damaged = clean + half
			}
			fixture.Log(t, native, "proof", logName, damaged)
			for attempt := 0; attempt < 3; attempt++ {
				if attempt == 2 {
					sixth := convergenceStep(6, "Sixth")
					fixture.Append(t, path, sixth)
					damaged += sixth
				}
				// Check the receiver while any provider is still healthy.
				p.run(t, convergenceSession, convergenceWant{reject: true})
				p.run(t, convergenceUsage, convergenceWant{reject: true})
				convergenceState(t, p.acpStores, events, "Alpha")
			}
			p.run(t, convergenceUsage, convergenceWant{rebuild: true, reject: true})
			if name == "unseen" {
				convergenceOnlyP(t, p.run(t, convergenceSession, convergenceWant{published: damaged, rebuild: true}))
				p.run(t, convergenceUsage, convergenceWant{reject: true})
				p.run(t, convergenceUsage, convergenceWant{rebuild: true, reject: true})
				convergenceState(t, p.acpStores, events, "Fourth Sixth")
			}
			fixture.Log(t, native, "proof", logName, clean+b)
			p.both(t, clean+b, len(clean+b))
			recovered := "2:11:none 3:12:none"
			if name == "lost_tail" {
				recovered += " 4:13:none"
			}
			convergenceState(t, p.acpStores, recovered, "Alpha Beta")
		})
	}
}

func convergenceStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// Exercise the real dual-domain scheduler without imposing a timing order.
// TestAntigravityProofRoundAppendScheduling checks the independent plans.
func convergenceRound(t *testing.T, home, state string, malformed, skipped int) {
	t.Helper()
	r := newRound(home)
	r.execute(t.Context(), state, false)
	v, err := r.wait(t.Context(), ScopeBoth)
	if err != nil || v.ErrorFor(ScopeBoth) != nil || len(v.Usage.Issues)+len(v.Session.Issues) != 0 ||
		v.Usage.Changes["files"] != 1 || v.Usage.Changes["malformed"] != malformed ||
		r.progress.Usage.Skipped != skipped || v.Session.Scan.Skipped != skipped {
		t.Fatalf("dual scan %+v, progress %+v: %v", v, r.progress, err)
	}
}

func convergencePhysical(t *testing.T, db acpStores, info os.FileInfo, data string) {
	t.Helper()
	for index, table := range map[*store.Store]string{db.core: "usage_source_files", db.sessions: "session_sources"} {
		var identity, prefix string
		var cursor, proofBytes int
		err := index.DB.QueryRowContext(t.Context(), "SELECT identity,cursor,prefix_hash,length(antigravity_proof) FROM "+table).Scan(&identity, &cursor, &prefix, &proofBytes)
		if err != nil || !strings.HasPrefix(identity, "agy:"+ingest.FileIdentity(info)+":") ||
			cursor != len(data) || !strings.HasPrefix(prefix, fmt.Sprintf("%x.", sha256.Sum256([]byte(data)))) || proofBytes != 159 {
			t.Fatalf("%s: physical log or publication mismatch at %d, proof bytes=%d: %v", table, cursor, proofBytes, err)
		}
	}
}

func TestAntigravityProofAcceptanceOrdinaryAppend(t *testing.T) {
	home, _, path := convergenceLog(t, platform.AntigravityPrimaryLog)
	state := acpStateRoot(t)
	convergenceRound(t, home, state, 0, 0)
	db := acpOpen(t, state)
	convergenceState(t, db, "2:11:none", "Alpha")
	a, b := convergenceStep(1, "Alpha"), convergenceStep(2, "Beta")
	fixture.Append(t, path, b)
	convergenceRound(t, home, state, 0, 0)
	convergencePhysical(t, db, convergenceStat(t, path), a+b)
	convergenceState(t, db, "2:11:none 3:12:none", "Alpha Beta")
	convergenceRound(t, home, state, 0, 1)
	convergenceState(t, db, "2:11:none 3:12:none", "Alpha Beta")
}

func TestAntigravityProofAcceptanceHandoff(t *testing.T) {
	const primary, full = platform.AntigravityPrimaryLog, platform.AntigravityFullLog
	fourth, fifth, sixth := convergenceStep(4, "Fourth"), convergenceStep(5, "Fifth"), convergenceStep(6, "Sixth")
	next := fourth + fifth[len(fifth)/2:] + sixth
	for _, tc := range []struct {
		name, from, to string
		recover        bool
	}{
		{"replacement", primary, primary, false},
		{"fallback_to_primary", full, primary, false},
		{"primary_to_fallback", primary, full, false},
		{"recovered", primary, primary, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, native, path := convergenceLog(t, tc.from)
			state := acpStateRoot(t)
			convergenceRound(t, home, state, 0, 0)
			db := acpOpen(t, state)
			old := convergenceStat(t, path)
			convergencePhysical(t, db, old, convergenceStep(1, "Alpha"))
			convergenceState(t, db, "2:11:none", "Alpha")
			// Keep the first file alive to rule out reuse of its identity.
			if tc.from == primary {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
			}
			malformed, events, visible := 1, "2:11:none 5:14:none 7:16:none", "Fourth Sixth"
			if tc.recover {
				fixture.Log(t, native, "proof", full, convergenceStep(1, "BackupOnly")+fourth+fifth+sixth)
				malformed, events, visible = 0, "2:11:none 5:14:none 6:15:none 7:16:none", "Fourth Fifth Sixth"
			}
			current := convergenceStat(t, fixture.Log(t, native, "proof", tc.to, next))
			if os.SameFile(old, current) {
				t.Fatal("handoff did not select a distinct file")
			}
			t.Logf("physical identity=%s -> %s", ingest.FileIdentity(old), ingest.FileIdentity(current))
			convergenceRound(t, home, state, malformed, 0)
			convergencePhysical(t, db, current, next)
			convergenceState(t, db, events, visible)
			convergenceRound(t, home, state, 0, 1)
			convergenceState(t, db, events, visible)
			p := convergenceOpen(t, home, state)
			convergenceOnlyP(t, p.run(t, convergenceUsage, convergenceWant{published: next, rebuild: true, malformed: malformed}))
			convergenceOnlyP(t, p.run(t, convergenceSession, convergenceWant{published: next, rebuild: true}))
			convergenceState(t, p.acpStores, events, visible)
		})
	}
}
