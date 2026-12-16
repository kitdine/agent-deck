package usage

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

const budgetProofK = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"

func budgetProofReads(t *testing.T, m *ingest.Metrics, label string, size, calls int) {
	t.Helper()
	counts := make(map[string]int64)
	for _, c := range m.Counts() {
		counts[c.Key] = c.Value
	}
	ns, ok := counts["read_ns"]
	t.Logf("%s read_bytes=%d read_calls=%d read_ns=%d", label, counts["read_bytes"], counts["read_calls"], ns)
	if counts["read_bytes"] != int64(size) || counts["read_calls"] != int64(calls) ||
		!ok || ns < 0 || (calls == 0 && ns != 0) {
		t.Fatalf("%s: want %d bytes in %d reads, got %v", label, size, calls, counts)
	}
}

// Use each consumer's real scanner and the same two-store access as the
// publisher. Do not call Prepare to inspect the outcome: that is a peer read.
func budgetProofScan(t *testing.T, l usageProofLog, domain string, size int, reject bool) {
	t.Helper()
	var m ingest.Metrics
	c := ingest.NewCoordinator([]ingest.Source{l.source(t)}, ingest.Options{Metrics: &m})
	defer c.Close()
	var err error
	if domain == "usage" {
		l.s.Coordinator = c
		defer func() { l.s.Coordinator = nil }()
		_, err = l.s.Scan(t.Context())
	} else {
		_, err = session.ScanWithOptions(t.Context(), l.peer.DB, l.s.Home, session.ScanOptions{
			ProofRound: l.round, Failures: l.peerFailures, Coordinator: c,
		})
	}
	if (err != nil) != reject || (reject && !ingest.IsSourceReadError(err)) {
		t.Fatalf("%s scan: reject=%t err=%v", domain, reject, err)
	}
	// These short streams fit in one buffer followed by the EOF read.
	calls := 0
	if size != 0 {
		calls = 2
	}
	budgetProofReads(t, &m, domain, size, calls)
}

func budgetProofRow(t *testing.T, l usageProofLog, domain string, cursor, proofSize int) string {
	t.Helper()
	var at, parser int
	var proof []byte
	db, query := l.peer.DB, "SELECT cursor,parser_version,antigravity_proof FROM session_sources WHERE source_path=?"
	if domain == "usage" {
		db, query = l.s.Store.DB, "SELECT cursor,parser_version,antigravity_proof FROM usage_source_files WHERE path=?"
	}
	if err := db.QueryRowContext(t.Context(), query, l.path).Scan(&at, &parser, &proof); err != nil {
		t.Fatal(err)
	}
	// Format 1 places the shared reader after three tags and three bindings.
	if at != cursor || len(proof) != proofSize || proof[0] != 1 || binary.BigEndian.Uint32(proof[99:103]) != 6 ||
		(domain == "session" && parser != 6) {
		t.Fatalf("%s cursor=%d parser=%d proof bytes=%d, want %d/%d with reader 6", domain, at, parser, len(proof), cursor, proofSize)
	}
	return string(proof)
}

func TestAntigravityProofAcceptanceOrdinaryBudget(t *testing.T) {
	a, b := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
	l := newUsageProofLog(t, a)
	for _, domain := range []string{"usage", "session"} {
		budgetProofScan(t, l, domain, len(a), false)
		first := budgetProofRow(t, l, domain, len(a), 159)
		budgetProofScan(t, l, domain, 0, false)
		if budgetProofRow(t, l, domain, len(a), 159) != first {
			t.Fatalf("%s republished an unchanged source", domain)
		}
	}
	fixture.Append(t, l.path, b)
	for _, domain := range []string{"usage", "session"} {
		budgetProofScan(t, l, domain, len(b), false)
		budgetProofRow(t, l, domain, len(a+b), 159)
	}
}

func TestAntigravityProofAcceptanceBorrowBudget(t *testing.T) {
	for _, first := range []string{"usage", "session"} {
		t.Run(first, func(t *testing.T) {
			second := "usage"
			if first == "usage" {
				second = "session"
			}
			a := fixture.Planner(1, 11, `,"text":"Alpha"`)
			b := fixture.Planner(2, 12, `,"text":"Beta"`)
			tail := b[len(b)/2:]
			l := newUsageProofLog(t, a)
			budgetProofScan(t, l, "usage", len(a), false)
			budgetProofScan(t, l, "session", len(a), false)
			l.rewrite(t, budgetProofK+a)
			budgetProofScan(t, l, first, 220, false)
			clean := budgetProofRow(t, l, first, 220, 288)
			fixture.Append(t, l.path, tail)
			budgetProofScan(t, l, first, len(tail), false)
			tip := budgetProofRow(t, l, first, 311, 288)
			if tip[159:] != clean[159:] {
				t.Fatal("append moved the clean boundary or the replacement target")
			}
			// Checking both the 220 and 311 boundaries must take one stream.
			budgetProofScan(t, l, second, 311, false)
			budgetProofRow(t, l, second, 311, 159)
			budgetProofScan(t, l, second, 0, false)
		})
	}
}

func TestAntigravityProofAcceptanceRefusedBudget(t *testing.T) {
	a, b := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
	l := newUsageProofLog(t, a)
	budgetProofScan(t, l, "usage", len(a), false)
	budgetProofScan(t, l, "session", len(a), false)
	// Neither consumer observed the clean rewrite. Refusal still accounts
	// for bytes delivered before the reader rejected the changed prefix.
	body := budgetProofK + a + b[len(b)/2:]
	l.rewrite(t, body)
	for _, domain := range []string{"usage", "session"} {
		before := budgetProofRow(t, l, domain, len(a), 159)
		budgetProofScan(t, l, domain, len(body), true)
		if budgetProofRow(t, l, domain, len(a), 159) != before {
			t.Fatalf("%s changed the rejected checkpoint", domain)
		}
	}
}

func TestAntigravityProofAcceptanceCanceledBudget(t *testing.T) {
	// Cancel after the first delivered record. Read-ahead has already
	// returned one native buffer, but not the rest of the file.
	var log strings.Builder
	for i := 1; log.Len() < 2*(64<<10); i++ {
		log.WriteString(fixture.Planner(i, 11, ""))
	}
	l := newUsageProofLog(t, log.String())
	src := l.source(t)
	var m ingest.Metrics
	c := ingest.NewCoordinator([]ingest.Source{src}, ingest.Options{Metrics: &m})
	defer c.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	_, err := c.ResumeAntigravity(ctx, src, ingest.AntigravityCheckpoint{}, nil, func(ingest.AntigravityRecord) {
		n++
		cancel()
	})
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatalf("canceled read: records=%d err=%v", n, err)
	}
	budgetProofReads(t, &m, "canceled", 64<<10, 1)
}

func TestAntigravityProofAcceptanceRecordLimitBudget(t *testing.T) {
	// Exercise the reader's existing 4 MiB record limit, not a reported
	// client incident. A failed read counts the buffer crossing the limit.
	const block = 64 << 10
	body := fixture.Planner(1, 11, `,"text":"`+strings.Repeat("x", (4<<20)+2*block)+`"`)
	l := newUsageProofLog(t, body)
	src := l.source(t)
	var m ingest.Metrics
	c := ingest.NewCoordinator([]ingest.Source{src}, ingest.Options{Metrics: &m})
	defer c.Close()
	_, err := c.ResumeAntigravity(t.Context(), src, ingest.AntigravityCheckpoint{}, nil, func(ingest.AntigravityRecord) {
		t.Fatal("oversized record was delivered")
	})
	if err == nil {
		t.Fatal("oversized record was accepted")
	}
	budgetProofReads(t, &m, "record limit", (4<<20)+block, 65)
}

// For the cross-build check run this test first on parser 15, then on 16,
// with the same empty private TMPDIR and -args -antigravity-v15-fixture.
// Keep the files in place: copying a database would break the proof bindings.
// Ordinary test runs use a fresh temporary directory and the current parser.
var budgetProofV15 = flag.Bool("antigravity-v15-fixture", false, "exchange synthetic checkpoints under a private TMPDIR")

func budgetProofService(t *testing.T, format string, upgrade bool) usageProofLog {
	t.Helper()
	dir := filepath.Join(physicalTempDir(t), "fixture")
	if *budgetProofV15 {
		tmp := os.TempDir()
		if info, err := os.Stat(tmp); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatal("cross-build run needs a private TMPDIR")
		}
		dir = filepath.Join(tmp, "antigravity-v15-"+format)
	}
	ctx, state := t.Context(), filepath.Join(dir, "state")
	for _, p := range []string{dir, state, filepath.Join(dir, "home")} {
		if upgrade {
			if info, err := os.Lstat(p); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
				t.Fatalf("missing private fixture directory %s", filepath.Base(p))
			}
		} else if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := store.AcquireScanLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	s, core, home := newSignalService(t, dir)
	peer, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	s.Failures = ingest.NewFailureCache(nil)
	sf := ingest.NewFailureCache(nil)
	s.ProofRound = store.NewAntigravityProofRound(ctx, state, store.AntigravityProofAccess{
		Usage: core, Session: peer, UsageFailures: s.Failures, SessionFailures: sf, AllWriters: true,
	})
	if s.ProofRound == nil {
		t.Fatal("no dual-store access")
	}
	t.Cleanup(s.ProofRound.Close)
	root := fixture.Roots(t, home)[0]
	path := platform.AntigravityLogPath(root, "cursor", platform.AntigravityPrimaryLog)
	return usageProofLog{antigravityUsageLog{s: s, root: root, path: path}, s.ProofRound, peer, sf}
}

// The Guardian reconsideration loop records both native responses before
// its one cumulative token_count. Use the same sequence on both builds,
// including the one predating the Codex chunk fixtures.
func budgetProofInterval(t *testing.T) []string {
	t.Helper()
	tokens := func(n int64) map[string]any {
		v := treeTokens(n, n/10, n/5)
		v["reasoning_output_tokens"], v["cache_write_input_tokens"] = n/20, n/25
		return v
	}
	at, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	return []string{
		treeMeta(t, treeChild, treeParent, map[string]any{"parent_thread_id": treeParent, "thread_source": "guardian_review",
			"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}),
		treeStart(t, treeAt, "execution-turn", at.Unix()),
		treeContext(t, "execution-turn", "root", "gpt-5.4"),
		treeLegacy(t, tokens(100), tokens(100)),
		treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", tokens(200), tokens(300)),
		treeUsage(t, treeChild, treeParent, "execution-turn", "root", "retry", "gpt-5.4", tokens(300), tokens(600)),
		treeLegacy(t, tokens(300), tokens(600)),
	}
}

func TestAntigravityProofAcceptanceParserReplay(t *testing.T) {
	for _, format := range []string{"plain", "zstd"} {
		t.Run(format, func(t *testing.T) {
			upgrade := *budgetProofV15 && ParserVersion != 15
			l := budgetProofService(t, format, upgrade)
			control := l
			control.path = platform.AntigravityLogPath(l.root, "control", platform.AntigravityPrimaryLog)
			ctx := t.Context()
			path := treePath(l.s, "reconsider")
			scanSession := func() {
				t.Helper()
				if _, err := session.ScanWithOptions(ctx, l.peer.DB, l.s.Home, session.ScanOptions{
					ProofRound: l.round, Failures: l.peerFailures,
				}); err != nil {
					t.Fatal(err)
				}
			}
			if !upgrade {
				a := fixture.Planner(1, 11, `,"text":"Alpha"`)
				b := fixture.Planner(2, 12, `,"text":"Beta"`)
				summary := fixture.Summary(t, l.root, false)
				fixture.Row(t, summary, "cursor", "", "")
				fixture.Row(t, summary, "control", "", "")
				fixture.Log(t, l.root, "control", platform.AntigravityPrimaryLog, a)
				l.rewrite(t, a)
				l.scan(t)
				scanSession()
				l.rewrite(t, budgetProofK+a)
				l.scan(t)
				fixture.Append(t, l.path, b[len(b)/2:])
				l.scan(t)

				lines := budgetProofInterval(t)
				// Split at the last legacy snapshot, including for compressed
				// history. Re-encode the complete readable file at each step.
				for _, n := range []int{len(lines) - 1, len(lines)} {
					if format == "zstd" {
						data := []byte(strings.Join(lines[:n], "\n") + "\n")
						writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll(data, nil))
					} else if n < len(lines) {
						writeSource(t, path, lines[:n]...)
					} else {
						appendSource(t, path, lines[n-1])
					}
					l.scan(t)
				}
			}
			codexVersion := func() int {
				t.Helper()
				c, err := loadUsageCheckpoint(ctx, l.s.Store.DB, path)
				if err != nil || !c.found {
					t.Fatalf("missing Codex checkpoint: %v", err)
				}
				return c.parserVersion
			}
			before := l.checkpoint(t)
			unchanged := control.checkpoint(t)
			evidence := budgetProofRow(t, l, "usage", 311, 288)
			target := budgetProofRow(t, l, "session", 183, 159)
			budgetProofRow(t, control, "usage", 183, 159)
			other := budgetProofRow(t, control, "session", 183, 159)
			inputs := treeInputs(treeLedger(t, l.s))
			t.Logf("initial parser=%d inputs=%v native parser=%d", codexVersion(), inputs, before.parserVersion)
			if *budgetProofV15 {
				if before.parserVersion != 15 || unchanged.parserVersion != 15 || codexVersion() != 15 ||
					!slices.Equal(inputs, []int64{100, 200, 300, 500}) {
					t.Fatal("expected actual parser 15 checkpoints and the original overlapping interval")
				}
				if !upgrade {
					return
				}
			}
			inv, err := l.s.Inventory(ctx)
			if err != nil || inv.ParserVersionReread != upgrade || (upgrade && !slices.Equal(inv.Mutated, []string{path})) {
				t.Fatalf("parser replay=%t mutated=%v err=%v", inv.ParserVersionReread, inv.Mutated, err)
			}
			changes := scanFacts(t, l.s)
			got := treeInputs(treeLedger(t, l.s))
			if ParserVersion >= 16 && !slices.Equal(got, []int64{100, 200, 300}) {
				t.Fatalf("corrected inputs=%v", got)
			}
			if changes["source_resets"] != 0 || (upgrade && changes["replaced"] == 0) ||
				codexVersion() != ParserVersion || l.checkpoint(t) != before || control.checkpoint(t) != unchanged {
				t.Fatalf("Codex replay reset a source or changed the native checkpoint: %v", changes)
			}
			t.Logf("post-scan parser=%d inputs=%v native parser=%d", codexVersion(), got, before.parserVersion)
			assertStableUsageScan(t, l.s)

			// An unchanged native log is skipped at upgrade. An incomplete
			// append schedules a normal scan without advancing its LF boundary.
			// A stale local parser then reads the whole prefix, not just the tail.
			replay := func(log usageProofLog, prior usageCheckpoint, peer string) {
				t.Helper()
				partial := fixture.Planner(3, 13, "")[:20]
				fixture.Append(t, log.path, partial)
				var m ingest.Metrics
				l.s.Coordinator = ingest.NewCoordinator(nil, ingest.Options{AntigravityMetrics: &m})
				defer l.s.Coordinator.Close()
				defer func() { l.s.Coordinator = nil }()
				l.scan(t)
				want := len(partial)
				if upgrade {
					want += int(prior.cursor)
				}
				budgetProofReads(t, &m, "native replay", want, 2)
				c := log.checkpoint(t)
				if c.parserVersion != ParserVersion || c.hash != prior.hash || c.cursor != prior.cursor ||
					c.proofBytes != prior.proofBytes || budgetProofRow(t, log, "session", 183, 159) != peer {
					t.Fatal("replay changed the published prefix, ID, replacement or peer")
				}
			}
			replay(l, before, target)
			replay(control, unchanged, other)
			rebuildTreeLedger(t, l.s)
			if budgetProofRow(t, l, "usage", 311, 288) != evidence {
				t.Fatal("rebuild changed native evidence")
			}
			scanSession()
			budgetProofRow(t, l, "session", 311, 159)
		})
	}
}
