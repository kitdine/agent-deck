package scanruntime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// agentRoundReadBytes runs one traced round and returns scan.end's read_bytes.
func agentRoundReadBytes(t *testing.T, home, stateRoot string) int64 {
	t.Helper()
	records := traced(t, func() { acpRound(t, home, stateRoot) })
	return scanEnd(t, records)["read_bytes"]
}

// read_bytes counts what a scan streams from the sources. Antigravity has no
// shared stream: the usage and the session consumer each stream the selected
// log, so one changed log counts twice. Prefix proofs are not counted.
func TestAntigravityReadBytesCountEachConsumerStream(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "solo", "", "")
	log := fixture.Planner(1, 5, "") + fixture.Planner(2, 6, "")
	path := fixture.Log(t, cli, "solo", platform.AntigravityPrimaryLog, log)

	if got, want := agentRoundReadBytes(t, home, stateRoot), int64(2*len(log)); got != want {
		t.Fatalf("first scan read_bytes = %d, want %d (usage and session each stream %d)", got, want, len(log))
	}
	if got := agentRoundReadBytes(t, home, stateRoot); got != 0 {
		t.Fatalf("unchanged scan read_bytes = %d, want 0", got)
	}
	delta := fixture.Planner(3, 7, "")
	fixture.Append(t, path, delta)
	if got, want := agentRoundReadBytes(t, home, stateRoot), int64(2*len(delta)); got != want {
		t.Fatalf("append scan read_bytes = %d, want only the new bytes of both consumers %d", got, want)
	}
}

// A source whose replicas disagree is never recorded as unchanged, so the usage
// consumer reads it again every round: each replica not selected, the selected
// log for the evidence check, and the selected log for the records. The session
// consumer keeps its checkpoint and reads nothing. A source whose replicas agree
// is read that way once and then recorded as unchanged.
func TestAntigravityReadBytesOfConflictingReplicasEveryRound(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	// The first root in name order is selected; the logs differ in size so the
	// equation cannot hold with the roles exchanged.
	selected := fixture.Planner(1, 30, `,"pad":"aaaaaaaaaaaaaaaaaaaa"`)
	replica := fixture.Planner(1, 99, "")
	agreed := fixture.Planner(1, 5, "") + fixture.Planner(2, 6, "")
	for instance, logs := range map[string]map[string]string{
		acpAlpha: {"pair": selected, "agree": agreed},
		acpBravo: {"pair": replica, "agree": agreed},
	} {
		root := fixture.ACPRoot(t, home, instance)
		db := fixture.Summary(t, root, false)
		for id, log := range logs {
			fixture.Row(t, db, id, "", "")
			fixture.Log(t, root, id, platform.AntigravityPrimaryLog, log)
		}
	}
	conflicting := int64(len(replica) + 2*len(selected))
	agreeing := int64(3 * len(agreed))

	if got, want := agentRoundReadBytes(t, home, stateRoot), 2*(conflicting+agreeing); got != want {
		t.Fatalf("first scan read_bytes = %d, want %d", got, want)
	}
	for round := 2; round <= 3; round++ {
		if got := agentRoundReadBytes(t, home, stateRoot); got != conflicting {
			t.Fatalf("round %d read_bytes = %d, want replica + 2*selected of the conflicting source = %d", round, got, conflicting)
		}
	}
}

func TestAntigravityReadBytesAppendWithAgreeingReplica(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	prefix := fixture.Planner(1, 5, "")
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	bravo := fixture.ACPRoot(t, home, acpBravo)
	const id = "agreeing-append"
	fixture.Row(t, fixture.Summary(t, alpha, false), id, "", "")
	fixture.Row(t, fixture.Summary(t, bravo, false), id, "", "")
	selected := fixture.Log(t, alpha, id, platform.AntigravityPrimaryLog, prefix)
	fixture.Log(t, bravo, id, platform.AntigravityPrimaryLog, prefix)
	acpRound(t, home, stateRoot)

	delta := fixture.Planner(2, 6, "")
	fixture.Append(t, selected, delta)
	// The old replica and the full selected evidence are read in addition to
	// the selected suffix, by each consumer.
	want := int64(2 * (len(prefix) + len(prefix+delta) + len(delta)))
	if got := agentRoundReadBytes(t, home, stateRoot); got != want {
		t.Fatalf("append with replica read_bytes = %d, want %d", got, want)
	}
}

func TestAntigravityReadBytesCountRecoveryAndEvidenceStreams(t *testing.T) {
	home := t.TempDir()
	stateRoot := acpStateRoot(t)
	first, middle, last := fixture.Planner(1, 5, ""), fixture.Planner(2, 6, ""), fixture.Planner(3, 7, "")
	primary, full := first+"torn\n"+last, first+middle+last
	alpha := fixture.ACPRoot(t, home, acpAlpha)
	bravo := fixture.ACPRoot(t, home, acpBravo)
	const id = "recovered"
	fixture.Row(t, fixture.Summary(t, alpha, false), id, "", "")
	fixture.Row(t, fixture.Summary(t, bravo, false), id, "", "")
	fixture.Log(t, alpha, id, platform.AntigravityPrimaryLog, primary)
	fixture.Log(t, alpha, id, platform.AntigravityFullLog, full)
	fixture.Log(t, bravo, id, platform.AntigravityPrimaryLog, full)

	records := traced(t, func() {
		if got := acpRound(t, home, stateRoot).Usage.Changes["imported"]; got != 3 {
			t.Fatalf("imported %d events, want 3 including the repaired step", got)
		}
	})
	counts := scanEnd(t, records)
	// Each consumer streams the replica once, the selected primary for
	// evidence and delivery, and the full log to recover in both reads
	// plus once as evidence. These fixtures each fit in one buffered read
	// followed by the EOF read.
	wantBytes := int64(2 * (len(full) + 2*len(primary) + 3*len(full)))
	wantCalls := int64(2 * (1 + 2 + 3) * 2)
	if counts["read_bytes"] != wantBytes || counts["read_calls"] != wantCalls {
		t.Fatalf("recovery read_bytes/read_calls = %d/%d, want %d/%d",
			counts["read_bytes"], counts["read_calls"], wantBytes, wantCalls)
	}
}

func TestAntigravityReadBytesIncludeServingClosingRetry(t *testing.T) {
	home := t.TempDir()
	cli := fixture.Roots(t, home)[0]
	const id = "serving-copy-retry"
	fixture.Row(t, fixture.Summary(t, cli, false), id, "", "")
	log := strings.Replace(fixture.Planner(1, 7, ""), `,"model":"gemini-4-carbon-high"`, "", 1)
	logPath := fixture.Log(t, cli, id, platform.AntigravityPrimaryLog, log)
	fixture.Conversation(t, cli, id)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		trace bool
	}{
		{name: "traced", trace: true},
		{name: "untraced"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateRoot := acpStateRoot(t)
			ctx := t.Context()
			r := newRound(home)
			r.serving = true
			r.afterDiscovery = func([]ingest.Source) {
				// Summary discovery has finished. Fail private conversation
				// copies through the closing scan with the source unchanged.
				t.Setenv("TMPDIR", blocked)
			}
			run := func() { r.execute(ctx, stateRoot, false) }
			var traces []traceRecord
			if tc.trace {
				traces = traced(t, run)
			} else {
				t.Setenv(perftrace.EnvOut, "")
				run()
				if r.metrics != nil {
					t.Fatal("untraced round allocated ingest metrics")
				}
			}
			result, err := r.wait(ctx, ScopeBoth)
			if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" || result.Usage.Changes["imported"] != 1 {
				t.Fatalf("serving round: %+v, err = %v, want both domains complete and one event imported", result, err)
			}

			sessions, err := store.OpenSessionsReadOnly(ctx, stateRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer sessions.Close()
			var cursor int64
			var key string
			err = sessions.DB.QueryRowContext(ctx, `SELECT cursor, json_extract(parser_context, '$.cursor_key') FROM session_sources WHERE source_path=?`, logPath).Scan(&cursor, &key)
			// The failed copy leaves a fingerprint after the dot. The closing
			// retry consumes the first pass's "!" even if copying still fails.
			_, failure, _ := strings.Cut(key, ".")
			if err != nil || cursor != int64(len(log)) || failure == "" || strings.HasSuffix(failure, "!") {
				t.Fatalf("closing retry cursor=%d, key=%q, err=%v, want cursor %d and a settled copy failure", cursor, key, err, len(log))
			}
			if !tc.trace {
				return
			}
			batches := stageRecords(traces, string(perftrace.IngestRead))
			if len(batches) != 1 || batches[0].N["read_bytes"] != int64(2*len(log)) || batches[0].N["read_calls"] != 4 {
				t.Fatalf("batch measurements = %+v, want two %d-byte streams and 4 reads", batches, len(log))
			}
			counts := scanEnd(t, traces)
			if bytes, calls := counts["read_bytes"], counts["read_calls"]; bytes != int64(3*len(log)) || calls != 6 {
				t.Fatalf("serving scan.end read_bytes/read_calls = %d/%d, want %d/6 including closing retry", bytes, calls, 3*len(log))
			}
		})
	}
}

func TestServingClosingScanKeepsSharedReadsOutsideTrace(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	log := writeServingSource(t, home, "shared-closing", time.Now(), 7)
	info, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := store.OpenSessions(ctx, acpStateRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	r := newRound(home)
	r.metrics = &ingest.Metrics{}
	if err = r.closingSessionScan(ctx, sessions, sources, nil); err != nil {
		t.Fatal(err)
	}
	var cursor int64
	err = sessions.DB.QueryRowContext(ctx, "SELECT cursor FROM session_sources WHERE source_path=?", log).Scan(&cursor)
	if err != nil || cursor != info.Size() {
		t.Fatalf("closing Codex scan cursor=%d, err=%v, want %d", cursor, err, info.Size())
	}
	for _, count := range r.metrics.Counts() {
		if count.Value != 0 {
			t.Errorf("closing Codex scan counted %s = %d, want 0", count.Key, count.Value)
		}
	}
}
