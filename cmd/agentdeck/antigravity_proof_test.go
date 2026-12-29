package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
)

func proofWatch(t *testing.T, state, domains string, count int, afterFirst func()) []watch.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var lines int
	out := &cancelAfterLineWriter{cancel: func() {
		lines++
		if lines == count {
			cancel()
		} else if lines == 1 && afterFirst != nil {
			// Run emits events only after the poll releases scan.lock.
			afterFirst()
		}
	}}
	cmd := newRootCommand(bytes.NewReader(nil), out)
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", domains, "--interval", "10ms"})
	if count == 0 {
		timer := time.AfterFunc(time.Second, cancel)
		defer timer.Stop()
	}
	if err := cmd.Execute(); err != nil || lines != count {
		t.Fatalf("watch %s: %q, %v", domains, out.String(), err)
	}
	var events []watch.Event
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var event watch.Event
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

// Go's test action log includes the Stat/Lstat that every managed read pool
// and physical SQLite open performs, even on a missing or inaccessible file.
// Keep the real command, its polling loop and the driver in the child process.
func TestAntigravityProofWatchUsageIsolation(t *testing.T) {
	const marker = "AGENTDECK_TEST_WATCH_ACCESS"
	if os.Getenv(marker) == "" {
		logPath := filepath.Join(t.TempDir(), "access.log")
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), bin, "-test.run=^TestAntigravityProofWatchUsageIsolation$", "-test.testlogfile="+logPath)
		cmd.Env = append(os.Environ(), marker+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		var inside, control bool
		var windows, core, idle int
		for _, line := range strings.Split(string(data), "\n") {
			switch {
			case strings.HasSuffix(line, "/watch-begin"):
				inside = true
				windows++
			case strings.HasSuffix(line, "/watch-end"):
				inside = false
			case strings.Contains(line, "/sessions.sqlite3"):
				// The first window starts without a core. Only then does the
				// watch look whether an older session index is there alone.
				if inside && (windows != 1 || !strings.HasPrefix(line, "stat ")) {
					t.Fatalf("usage watch touched session storage: %s", line)
				}
				control = control || !inside
			case inside && strings.Contains(line, "/agentdeck.sqlite3"):
				core++
			case inside && windows == 2 && strings.Contains(line, "/.codex/sessions"):
				idle++
			}
		}
		if !control || inside || windows != 7 || core == 0 || idle < 2 {
			t.Fatalf("incomplete access trace: control=%t windows=%d core=%d unchanged probes=%d", control, windows, core, idle)
		}
		t.Logf("%d usage-only windows, %d core file observations, %d unchanged discovery observations, session storage never opened", windows, core, idle)
		return
	}

	home, state := t.TempDir(), t.TempDir()
	withTestHome(t, home)
	watchUsage := func(events int, next func()) []watch.Event {
		t.Helper()
		_, _ = os.Stat(filepath.Join(state, "watch-begin"))
		got := proofWatch(t, state, "usage", events, next)
		_, _ = os.Stat(filepath.Join(state, "watch-end"))
		return got
	}
	// An empty discovery must stay explicit, including on unchanged polls.
	watchUsage(1, nil)
	watchUsage(0, nil)
	native := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
	a, b := fixture.Planner(1, 11, `,"text":"Alpha"`), fixture.Planner(2, 12, `,"text":"Beta"`)
	path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, a)
	for _, e := range watchUsage(2, func() { fixture.Append(t, path, b) }) {
		if e.Type != "scan_completed" || e.Reason != "" || e.Changes != 1 {
			t.Fatalf("legal local append: %+v", e)
		}
	}
	sessionPath := filepath.Join(state, "sessions.sqlite3")
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, err := os.Stat(sessionPath + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected session file %q: %v", suffix, err)
		}
	}
	// Let session watch alone witness a clean rewrite. Usage-only watch
	// cannot consult its proof, even on an unchanged retry.
	runOneSessionWatchEvent(t, state)
	appendix := fixture.Planner(3, 13, `,"text":"Gamma"`)
	fixture.Append(t, path, appendix)
	if e := watchUsage(1, nil)[0]; e.Type != "scan_completed" || e.Reason != "" || e.Changes != 1 {
		t.Fatalf("local append with existing session store: %+v", e)
	}
	published := a + b + appendix
	prior := checkProofUsage(t, state, len(published), 3)
	const k = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"
	if err := os.WriteFile(path, []byte(k+published), 0600); err != nil {
		t.Fatal(err)
	}
	runOneSessionWatchEvent(t, state)
	d := fixture.Planner(4, 14, `,"text":"Delta"`)
	fixture.Append(t, path, d[len(d)/2:])
	for _, denied := range []bool{false, true} {
		if denied {
			if err := store.CloseReadPools(); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(sessionPath, 0); err != nil {
				t.Fatal(err)
			}
			if f, err := os.Open(sessionPath); err == nil {
				_ = f.Close()
				if os.Geteuid() != 0 {
					t.Fatal("session access was not denied")
				}
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
		}
		for _, e := range watchUsage(2, nil) {
			if e.Type != "scan_pending" || e.Reason != "source_unreadable" || e.Changes != 0 {
				t.Fatalf("unproven rewrite: %+v", e)
			}
		}
		if got := checkProofUsage(t, state, len(published), 3); !bytes.Equal(got, prior) {
			t.Fatal("rejection replaced the protected publication")
		}
	}
	if err := os.Chmod(sessionPath, 0600); err != nil {
		t.Fatal(err)
	}
	scanMixedAntigravitySessions(t, state)
	recovered := checkProofUsage(t, state, len(k+published)+len(d)-len(d)/2, 3)
	// Both stores now have a committed prefix. A clean rewrite seen only
	// by the isolated usage watcher can publish P but cannot issue E.
	if err := os.WriteFile(path, []byte(k+published+d), 0600); err != nil {
		t.Fatal(err)
	}
	if e := watchUsage(1, nil)[0]; e.Type != "scan_completed" || e.Reason != "" {
		t.Fatalf("local rewrite: %+v", e)
	}
	if got := checkProofUsage(t, state, len(k+published+d), 4); len(got) != len(recovered) || bytes.Equal(got, recovered) {
		t.Fatal("local rewrite must create a new publication without a replacement")
	}
}

func checkProofUsage(t *testing.T, state string, cursor, facts int) []byte {
	t.Helper()
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var got, count int
	var proof []byte
	if err := core.DB.QueryRow("SELECT cursor,antigravity_proof,(SELECT count(*) FROM usage_events) FROM usage_source_files WHERE session_id='proof'").Scan(&got, &proof, &count); err != nil || got != cursor || count != facts || len(proof) == 0 {
		t.Fatalf("usage cursor=%d proof=%d facts=%d: %v", got, len(proof), count, err)
	}
	return proof
}

func proofRebuild(t *testing.T, state, domain string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if code := execute([]string{"--state-dir", state, "--format", "json", domain, "rebuild"}, nil, &out, &stderr); code != 0 {
		t.Fatalf("%s rebuild: %d: %s %s", domain, code, &out, &stderr)
	}
	return out.String()
}

func TestAntigravityProofWatchDualAndRebuild(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	withTestHome(t, home)
	native := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
	a, b := fixture.Planner(1, 11, `,"text":"Alpha"`), fixture.Planner(2, 12, `,"text":"Beta"`)
	const k = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"
	path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, a)
	for _, e := range proofWatch(t, state, "usage,session", 2, nil) {
		if e.Type != "scan_completed" || e.Reason != "" {
			t.Fatalf("initial watch: %+v", e)
		}
	}
	if err := os.WriteFile(path, []byte(k+a), 0600); err != nil {
		t.Fatal(err)
	}
	proofRebuild(t, state, "usage")
	fixture.Append(t, path, b[len(b)/2:])
	for _, e := range proofWatch(t, state, "usage,session", 2, nil) {
		if e.Type != "scan_completed" || e.Reason != "" {
			t.Fatalf("dual watch: %+v", e)
		}
	}
	checkProofUsage(t, state, 311, 1)
	index, err := store.OpenSessionsReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	var cursor int
	if err := index.DB.QueryRow("SELECT cursor FROM session_sources WHERE source_path=?", path).Scan(&cursor); err != nil || cursor != 311 {
		t.Fatalf("session cursor=%d: %v", cursor, err)
	}
	// Explicit session rebuild accepts a recognizable torn rewrite as a
	// first read, without granting usage permission to discard its prefix.
	if err := os.WriteFile(path, []byte(b+a[len(a)/2:]), 0600); err != nil {
		t.Fatal(err)
	}
	proofRebuild(t, state, "session")
	if docs, err := session.Search(t.Context(), index.DB, "Beta"); err != nil || len(docs) != 1 {
		t.Fatalf("rebuilt documents: %v %v", docs, err)
	}
	if out := proofRebuild(t, state, "usage"); !strings.Contains(out, "usage_source_rebuild_failed") {
		t.Fatalf("usage rebuild relaxed by session rebuild: %s", out)
	}
	checkProofUsage(t, state, 311, 1)
}

// A session-only watch can be ahead without being due for another scan.
// Neither usage rebuild nor a new dual watcher needs a session mutation.
func TestAntigravityProofWatchCommittedSession(t *testing.T) {
	for _, command := range []string{"rebuild", "watch"} {
		t.Run(command, func(t *testing.T) {
			home, state := t.TempDir(), t.TempDir()
			withTestHome(t, home)
			native := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
			a, b := fixture.Planner(1, 11, `,"text":"Alpha"`), fixture.Planner(2, 12, `,"text":"Beta"`)
			const k = "{\"type\":\"CHECKPOINT\",\"step_index\":0}\n"
			path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, a)
			proofRebuild(t, state, "usage")
			checkProofUsage(t, state, 183, 1)
			if _, err := os.Stat(filepath.Join(state, "sessions.sqlite3")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("usage rebuild created its peer: %v", err)
			}
			runOneSessionWatchEvent(t, state)
			if err := os.WriteFile(path, []byte(k+a), 0600); err != nil {
				t.Fatal(err)
			}
			runOneSessionWatchEvent(t, state)
			fixture.Append(t, path, b[len(b)/2:])
			runOneSessionWatchEvent(t, state)
			if command == "rebuild" {
				if out := proofRebuild(t, state, "usage"); strings.Contains(out, "usage_source_rebuild_failed") {
					t.Fatal(out)
				}
			} else {
				if e := proofWatch(t, state, "usage,session", 1, nil)[0]; e.Domain != "usage" || e.Type != "scan_completed" || e.Reason != "" {
					t.Fatalf("watch: %+v", e)
				}
			}
			checkProofUsage(t, state, 311, 1)
		})
	}
}

func TestAntigravityProofExcludeWaitsForBorrow(t *testing.T) {
	const childState = "AGENTDECK_TEST_PROOF_EXCLUDE_STATE"
	excludeArgs := func(state string) []string {
		return []string{"--state-dir", state, "--format", "json", "session", "exclude", "--kind", "client", "--value", "antigravity"}
	}
	if state := os.Getenv(childState); state != "" {
		start := time.Now()
		err := run(excludeArgs(state), nil, &bytes.Buffer{})
		var busy *store.ErrLockContention
		if !errors.Is(err, store.ErrStateBusy) || !errors.As(err, &busy) || busy.Resource != "scan" || busy.Reason != expectedHeldLockReason() {
			t.Fatalf("exclude must time out on the borrower's scan lock, got %v", err)
		}
		if time.Since(start) < 5*time.Second {
			t.Fatal("exclude failed without waiting for the scan lock")
		}
		cmd := newRootCommand(nil, &bytes.Buffer{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cmd.SetContext(ctx)
		cmd.SetArgs(excludeArgs(state))
		if err := cmd.Execute(); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled exclude did not return context cancellation: %v", err)
		}
		return
	}

	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	withTestHome(t, home)
	state, err := filepath.EvalSymlinks(state)
	if err != nil {
		t.Fatal(err)
	}
	native := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
	fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, `,"text":"Lender"`))
	proofWatch(t, state, "usage,session", 2, nil)
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != 1 {
		t.Fatalf("discover lending source: count=%d err=%v", len(sources), err)
	}
	lock, err := store.AcquireScanLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	round := store.NewAntigravityProofRound(ctx, state, store.AntigravityProofAccess{
		Usage: core, Session: index, AllWriters: true,
		UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil),
	})
	if round == nil {
		t.Fatal("borrower's proof round refused")
	}
	defer round.Close()
	lenderProof := func() []byte {
		t.Helper()
		var proof []byte
		if err := index.DB.QueryRowContext(ctx, "SELECT antigravity_proof FROM session_sources WHERE source_path=?", sources[0].Path).Scan(&proof); err != nil {
			t.Fatal(err)
		}
		return proof
	}
	before := lenderProof()
	candidate := round.Prepare(ctx, ingest.AntigravityProofUsage, sources[0])
	if len(before) == 0 || candidate.Lender() == nil {
		t.Fatal("session proof is not eligible to lend")
	}
	publication, err := candidate.BeginBorrow(ctx, core.DB, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		conn, err := db.Conn(ctx)
		if err != nil {
			return nil, nil, err
		}
		tx, err := conn.BeginTx(ctx, nil)
		return tx, func() { _ = conn.Close() }, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer publication.Rollback()
	if _, err := publication.Tx.ExecContext(ctx, "UPDATE usage_source_files SET modified_at=71 WHERE path=?", sources[0].Path); err != nil {
		t.Fatal(err)
	}

	// BeginBorrow has finished its final lender SELECT. Hold this real usage
	// transaction and scan lock open until the competing CLI process returns.
	childCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	child := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestAntigravityProofExcludeWaitsForBorrow$")
	child.Env = append(os.Environ(), childState+"="+state)
	out, childErr := child.CombinedOutput()
	if !bytes.Equal(lenderProof(), before) {
		t.Error("exclude revoked the lender while its borrower was paused before commit")
	}
	if childErr != nil {
		t.Fatalf("competing exclude: %v: %s", childErr, out)
	}
	if err := publication.Commit(); err != nil {
		t.Fatal(err)
	}
	var modified int
	if err := core.DB.QueryRowContext(ctx, "SELECT modified_at FROM usage_source_files WHERE path=?", sources[0].Path).Scan(&modified); err != nil || modified != 71 {
		t.Fatalf("borrowed usage transaction did not commit: %d, %v", modified, err)
	}
	round.Close()
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := run(excludeArgs(state), nil, &bytes.Buffer{}); err != nil {
		t.Fatalf("exclude after borrowing finished: %v", err)
	}
	if len(lenderProof()) != 0 {
		t.Fatal("successful exclude did not revoke the session proof")
	}
}

func TestAntigravityProofRebuildRefusalSkipsCLIFinalization(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	withTestHome(t, home)
	native := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, native, true), "proof", "", "")
	path := fixture.Log(t, native, "proof", platform.AntigravityPrimaryLog, fixture.Planner(1, 11, `,"text":"Native"`))

	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()

	const checkpointKey = "watch.fingerprint.session"
	const failureKey = "scan.source_failures.session"
	const checkpoint = "prior-session-checkpoint"
	if err := core.SetSetting(ctx, checkpointKey, checkpoint); err != nil {
		t.Fatal(err)
	}
	// Normal finalization would drop a failure for a source absent from this inventory.
	missing := ingest.Source{Client: ingest.Antigravity, Path: filepath.Join(home, "removed", platform.AntigravityPrimaryLog), Identity: "prior-generation"}
	failures := ingest.NewFailureCache(nil)
	failures.Remember(missing, ingest.SourceFailure(missing, ingest.ErrSourceChanged), home, true)
	if err := core.SaveSourceFailures(ctx, ingest.ConsumerSession, failures, []ingest.Source{missing}); err != nil {
		t.Fatal(err)
	}
	expectedFailure, found, err := core.Setting(ctx, failureKey)
	if err != nil || !found || expectedFailure == "" {
		t.Fatalf("seed failure setting: found=%t err=%v", found, err)
	}

	// Normal projection would remove this stale OTel row. Normal classification
	// would add a derived origin for the unrelated, still indexed session.
	const retained = "retained-codex"
	if err := session.ReplaceDocuments(ctx, index.DB, "codex", retained, []session.Document{
		{Client: "codex", SessionID: retained, EventAt: fixture.At, Kind: "user_prompt", Text: "Retained"},
	}); err != nil {
		t.Fatal(err)
	}
	const stale = "stale-otel"
	if err := session.ProjectTelemetrySessions(ctx, index.DB, []session.TelemetrySession{
		{Client: "codex", SessionID: stale, FirstAt: fixture.At, LastAt: fixture.At},
	}); err != nil {
		t.Fatal(err)
	}

	rebuild := rebuildSessionIndex
	t.Cleanup(func() { rebuildSessionIndex = rebuild })
	rebuildSessionIndex = func(_ context.Context, _ *sql.DB, _ string, options session.ScanOptions) (session.ScanResult, error) {
		for _, source := range options.PreparedSources {
			if source.Path == path && source.Client == ingest.Antigravity {
				return session.ScanResult{}, fmt.Errorf("%w: %w", session.ErrRebuildUnverified,
					ingest.SourceProofFailure(source, store.ErrAntigravityProofUnavailable))
			}
		}
		t.Fatalf("CLI did not discover the synthetic Antigravity source")
		return session.ScanResult{}, nil
	}

	var out, stderr bytes.Buffer
	if code := execute([]string{"--state-dir", state, "--format", "json", "session", "rebuild"}, nil, &out, &stderr); code != 0 {
		t.Fatalf("session rebuild: exit=%d stdout=%q stderr=%q", code, &out, &stderr)
	}
	var envelope output.Envelope
	const warning = `transcript "transcript.jsonl": source_proof_unverifiable`
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || !envelope.Partial || envelope.Error != nil ||
		len(envelope.Warnings) != 1 || envelope.Warnings[0] != warning {
		t.Fatalf("session rebuild refusal: %s (%v)", &out, err)
	}
	for key, expected := range map[string]string{checkpointKey: checkpoint, failureKey: expectedFailure} {
		got, found, err := core.Setting(ctx, key)
		if err != nil || !found || got != expected {
			t.Errorf("refused rebuild changed %s: found=%t value=%q err=%v", key, found, got, err)
		}
	}
	var projected, classified bool
	if err := index.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM session_sources WHERE source_path=?)",
		session.TelemetrySourcePath("codex", stale)).Scan(&projected); err != nil || !projected {
		t.Errorf("refused rebuild ran telemetry projection: stale row retained=%t err=%v", projected, err)
	}
	if err := core.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM session_origins WHERE client='codex' AND session_id=?)",
		retained).Scan(&classified); err != nil || classified {
		t.Errorf("refused rebuild ran source classification: derived row present=%t err=%v", classified, err)
	}
}
