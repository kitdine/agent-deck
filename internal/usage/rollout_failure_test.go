package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

const claudeUsageLine = `{"type":"assistant","timestamp":"2026-10-01T00:00:00Z","sessionId":"s1","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":10,"output_tokens":1}}}` + "\n"

func TestTransientReadFailureRetriesEveryScan(t *testing.T) {
	body := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "x")
	for name, row := range map[string]struct {
		path string
		data func(*testing.T) []byte
	}{
		"codex":      {".codex/sessions/a.jsonl", func(*testing.T) []byte { return []byte(body) }},
		"compressed": {".codex/sessions/a.jsonl.zst", func(t *testing.T) []byte { return rolloutEncoder(t).EncodeAll([]byte(body), nil) }},
		"claude":     {".claude/projects/p/a.jsonl", func(*testing.T) []byte { return []byte(claudeUsageLine) }},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := identityService(t)
			writeRolloutBytes(t, filepath.Join(s.Home, row.path), row.data(t))
			opens := 0
			s.Open = func(path string) (SourceFile, error) {
				opens++
				return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
			}
			for pass := 1; pass <= 2; pass++ {
				if _, err := s.Scan(ctx); !ingest.IsSourceReadError(err) || !ingest.NeedsRetry(err) || opens != pass {
					t.Fatalf("pass=%d opens=%d err=%v", pass, opens, err)
				}
			}
			issues, err := s.Store.SourceIssues(ctx)
			if err != nil || len(issues) != 1 || issues[0].Reason != "source_unreadable" {
				t.Fatalf("issues=%+v err=%v", issues, err)
			}
			if fingerprint, found, err := s.Store.Setting(ctx, "watch.fingerprint.usage"); err != nil || found {
				t.Fatalf("transient failure settled the inventory %q err=%v", fingerprint, err)
			}
			s.Open = nil
			if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 {
				t.Fatalf("recovery=%v err=%v", result, err)
			}
			if issues, err := s.Store.SourceIssues(ctx); err != nil || len(issues) != 0 {
				t.Fatalf("recovered issues=%+v err=%v", issues, err)
			}
		})
	}
}

func TestUsageRebuildReadsRememberedGenerationAgain(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "bad.jsonl.zst")
	writeRolloutBytes(t, path, []byte("invalid synthetic frame"))
	opens := 0
	s.Open = func(path string) (SourceFile, error) { opens++; return os.Open(path) }
	for range 2 {
		if _, err := s.Scan(ctx); !ingest.IsSourceReadError(err) || ingest.NeedsRetry(err) {
			t.Fatalf("scan err=%v", err)
		}
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint, _, err := s.Store.Setting(ctx, "watch.fingerprint.usage"); err != nil || fingerprint != inventory.Fingerprint {
		t.Fatalf("remembered failure left watch rescanning: %q err=%v", fingerprint, err)
	}
	if opens != 1 {
		t.Fatalf("routine scans decoded the remembered generation %d times", opens)
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 || opens != 2 {
		t.Fatalf("rebuild opens=%d warnings=%v err=%v", opens, warnings, err)
	}
}

func TestFinalizedInventorySettlesOnlyWithoutRetries(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	for _, row := range []struct {
		err     error
		settled bool
	}{{&ingest.SourceReadError{Err: syscall.EIO}, false}, {&ingest.SourceReadError{Reason: "rollout_invalid", Remembered: true}, true}} {
		r, err := s.BeginGuardianRound(ctx, Inventory{Fingerprint: "next"})
		if err != nil {
			t.Fatal(err)
		}
		r.issue(row.err)
		if _, err := r.FinalizeInventory(ctx); !errors.Is(err, row.err) {
			t.Fatal(err)
		}
		if _, found, err := s.Store.Setting(ctx, "watch.fingerprint.usage"); err != nil || found != row.settled {
			t.Fatalf("settled=%t want=%t err=%v", found, row.settled, err)
		}
	}
}

func TestDamagedFailureMemoryIsRebuilt(t *testing.T) {
	ctx := context.Background()
	for _, value := range []string{"", "[]", `{"p":{"generation":1}}`, `{"p":{}}`, "null", "not json"} {
		s := identityService(t)
		writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "a.jsonl"), []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
		for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
			if err := s.Store.SetSetting(ctx, "scan.source_failures."+consumer, value); err != nil {
				t.Fatal(err)
			}
		}
		if issues, err := s.Store.SourceIssues(ctx); err != nil || len(issues) != 0 {
			t.Fatalf("%q issues=%+v err=%v", value, issues, err)
		}
		if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 {
			t.Fatalf("%q scan=%v err=%v", value, result, err)
		}
		if _, found, err := s.Store.Setting(ctx, "scan.source_failures."+ingest.ConsumerUsage); err != nil || found {
			t.Fatalf("%q stayed after a clean scan: %v", value, err)
		}
	}
}

// An owner transfer that failed stays pending over later failures, including
// an explicit rebuild, until its copy can be read.
func TestFailedOwnerTransferSurvivesFailedRebuild(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "copy"))
	owner := filepath.Join(s.Home, ".codex", "sessions", "copy.jsonl")
	archive := filepath.Join(s.Home, ".codex", "archived_sessions", "copy.jsonl")
	writeRolloutBytes(t, owner, body)
	writeRolloutBytes(t, archive, body)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, owner)
	s.Open = func(path string) (SourceFile, error) {
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
	}
	if _, err := s.Scan(ctx); !ingest.IsSourceReadError(err) {
		t.Fatalf("scan err=%v", err)
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 {
		t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
	}
	s.Open = nil
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, archive); n != 1 {
		t.Fatalf("copy owns %d events after it became readable", n)
	}
}

// A round that marked a source missing but ended before its copies were
// visited leaves the transfer to the next round.
func TestInterruptedMissingSourceTransfersOwnership(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "copy"))
	owner := filepath.Join(s.Home, ".codex", "sessions", "copy.jsonl")
	archive := filepath.Join(s.Home, ".codex", "archived_sessions", "copy.jsonl")
	writeRolloutBytes(t, owner, body)
	writeRolloutBytes(t, archive, body)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, owner)
	if err := s.retainMissingSource(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT (SELECT count(*) FROM usage_events WHERE source_path=?)+(SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-2)`, archive, owner); n != 2 {
		t.Fatalf("transfer incomplete: %d", n)
	}
}

// A compressed source publishes only after its whole generation validated, so
// a replacement during a large first import leaves no partial facts.
func TestLargeCompressedImportIsNeverPublishedInParts(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	body := rolloutMeta(childThread)
	for i := range 2 * writeTxRows {
		body += rolloutUsage(fmt.Sprintf("%s-%d", childThread, i), i%60, 10+i, "row")
	}
	writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "large.jsonl.zst"), rolloutEncoder(t).EncodeAll([]byte(body), nil))
	identityExec(t, s, `CREATE TRIGGER reject_checkpoint BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
	if _, err := s.Scan(ctx); err == nil {
		t.Fatal("scan succeeded without its checkpoint")
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events`); n != 0 {
		t.Fatalf("%d events published before the generation validated", n)
	}
	identityExec(t, s, `DROP TRIGGER reject_checkpoint`)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events`); n <= writeTxRows {
		t.Fatalf("fixture fits one block: %d", n)
	}
}

func TestRunStartSkipsSourceThatVanishedBetweenScans(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	s.Now = func() time.Time { return time.Date(2026, 10, 1, 0, 10, 0, 0, time.UTC) }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	identityExec(t, s, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES(1,'fixture','https://fixture.invalid','ref','2','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES(1,'codex','fixture','https://fixture.invalid','2','2026-10-01T00:00:00Z')`)
	path := filepath.Join(s.Home, ".codex", "sessions", "vanished.jsonl")
	body := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "old")
	writeRolloutBytes(t, path, []byte(body))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(t.TempDir(), "away.jsonl")
	if err := os.Rename(path, away); err != nil {
		t.Fatal(err)
	}
	run, start, err := s.StartRun(ctx, "codex", 1)
	if err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_sources`); n != 0 {
		t.Fatalf("run observed %d absent sources at its start", n)
	}
	// The same file returns during the run with a tail recorded before it.
	if err := os.Rename(away, path); err != nil {
		t.Fatal(err)
	}
	writeRolloutBytes(t, path, []byte(body+rolloutUsage(childThread, 9, 90, "before")+rolloutUsage(childThread, 11, 20, "during")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(ctx, run, "codex", start); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT COALESCE(sum(e.input_tokens),0) FROM usage_run_bindings b JOIN usage_events e USING(event_key) WHERE b.run_id=?`, run); n != 20 {
		t.Fatalf("run bound %d tokens, want the 20 recorded after its start", n)
	}
}

func TestSourceIdentityWaitsForSwitchedRepresentation(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
	writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(rolloutMeta(otherThread)), nil))
	if thread, assessed := s.assessSourceIdentity(store.UnassessedSource{Path: path, Identity: "1:1"}); assessed {
		t.Fatalf("a source that switched names was assessed by its name: %q", thread)
	}
	removeRollout(t, path+".zst")
	if thread, assessed := s.assessSourceIdentity(store.UnassessedSource{Path: path, Identity: "1:1"}); !assessed || thread != childThread {
		t.Fatalf("a removed source kept waiting: %q %t", thread, assessed)
	}
}

// Discovery can miss a source that switches names while its directory is read.
func TestInventoryRechecksSourceMissedByDiscovery(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "missed.jsonl")
	writeRolloutBytes(t, path, []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, path)
	writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")), nil))
	s.PreparedSources = []ingest.Source{}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at>=0`); n != 1 {
		t.Fatal("a compressed source was marked missing")
	}
	removeRollout(t, path+".zst")
	// Its directory could not be listed: the scope reports and removes nothing.
	s.PreparedSources = []ingest.Source{{Client: "codex", Path: filepath.Dir(path), Identity: "unreadable", ReadError: os.ErrPermission}}
	if _, err := s.Scan(ctx); !ingest.NeedsRetry(err) {
		t.Fatalf("enumeration failure was not reported: %v", err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at>=0`); n != 1 {
		t.Fatal("an unlisted directory marked its source missing")
	}
	s.PreparedSources = []ingest.Source{}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-2`); n != 1 {
		t.Fatal("a removed source stayed active")
	}
}

func TestRetainedFactsWithoutSourceDoNotBlockOwnership(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "o", otherThread)
	path := filepath.Join(s.Home, ".codex", "sessions", "custom.jsonl")
	identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','parent','e','2026-10-01T00:00:00Z','gpt-5',10,1,?,0)`, path)
	for _, present := range []bool{true, false} {
		if present {
			writeRolloutBytes(t, path+".zst", []byte("unfinished import"))
		} else {
			removeRollout(t, path+".zst")
		}
		if ready, err := s.Store.TelemetrySourceIdentityReady(ctx); err != nil || ready == present {
			t.Fatalf("present=%t ready=%t err=%v", present, ready, err)
		}
	}
	if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
		t.Fatalf("settled=%+v err=%v", settled, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key='e'`); n != 1 {
		t.Fatal("retained fact was lost")
	}
}

// failedInventory records one finite inventory whose sources have the given
// checkpoint states.
func failedInventory(t *testing.T, s *Service, states map[string]string) {
	t.Helper()
	identityExec(t, s, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('failed',2,'2026-10-02T00:00:00Z',?,'partial') ON CONFLICT DO NOTHING`, len(states))
	identityExec(t, s, `INSERT OR REPLACE INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'failed')`)
	for path, state := range states {
		identityExec(t, s, `INSERT OR REPLACE INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('failed',?,'',0,?)`, path, state)
	}
}

func TestUnreadableRolloutBlocksOnlyNewOTelOwnership(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "owned", childThread)
	if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
		t.Fatalf("seed=%+v err=%v", settled, err)
	}
	failed := filepath.Join(s.Home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
	failedInventory(t, s, map[string]string{failed: "failed"})
	identityObservation(t, s, "pending", childThread)
	identityExec(t, s, `UPDATE telemetry_observations SET record_at='2026-10-01T00:05:00Z' WHERE observation_key='pending'`)
	for range 2 {
		if settled, err := identitySettle(s); err != nil || settled.Changed {
			t.Fatalf("settled=%+v err=%v", settled, err)
		}
		if n := identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE (observation_key='owned' AND state='otel_owned') OR (observation_key='pending' AND state='pending')`); n != 2 {
			t.Fatal("an unreadable rollout changed ownership")
		}
		if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE substr(source_path,1,5)='otel:'`); n != 1 {
			t.Fatalf("otel events=%d", n)
		}
	}
	// Its facts take the thread in the transaction that publishes them.
	writeRolloutBytes(t, failed, []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE state='jsonl_owned'`); n != 2 {
		t.Fatal("published facts did not take the thread")
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE substr(source_path,1,5)='otel:'`); n != 0 {
		t.Fatal("thread counted from both")
	}
}

func TestUnfinishedInventoryWithFailuresSettlesNothing(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	identityObservation(t, s, "o", otherThread)
	for _, row := range []struct {
		peer    string
		settled bool
	}{{"pending", false}, {"complete", true}} {
		failedInventory(t, s, map[string]string{"/fixture/failed.jsonl": "failed", "/fixture/peer.jsonl": row.peer})
		needed, err := s.Store.TelemetryNeedsInventory(ctx)
		if err != nil || needed == row.settled {
			t.Fatalf("peer=%s needs inventory=%t err=%v", row.peer, needed, err)
		}
		if settled, err := identitySettle(s); err != nil || (settled.Owned == 1) != row.settled {
			t.Fatalf("peer=%s settled=%+v err=%v", row.peer, settled, err)
		}
	}
}

func TestClaudeSourceWithForeignSiblingIsMissing(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "p", "a.jsonl")
	writeRolloutBytes(t, path, []byte(claudeUsageLine))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".zst"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-2`); n != 1 {
		t.Fatal("a file that is no transcript kept the source")
	}
}

// A rebuild that could not read a copy leaves the transfer to the next scan.
func TestFailedRebuildKeepsOwnerTransferPending(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "copy"))
	owner := filepath.Join(s.Home, ".codex", "sessions", "copy.jsonl")
	archive := filepath.Join(s.Home, ".codex", "archived_sessions", "copy.jsonl")
	writeRolloutBytes(t, owner, body)
	writeRolloutBytes(t, archive, body)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, owner)
	s.Open = func(path string) (SourceFile, error) {
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 {
		t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
	}
	if issues, err := s.Store.SourceIssues(ctx); err != nil || len(issues) != 1 || issues[0].Reason != "source_unreadable" {
		t.Fatalf("rebuild issues=%+v err=%v", issues, err)
	}
	s.Open = nil
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT (SELECT count(*) FROM usage_events WHERE source_path=?)+(SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-2)`, archive, owner); n != 2 {
		t.Fatalf("transfer incomplete: %d", n)
	}
	removeRollout(t, archive)
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-1`); n != 0 {
		t.Fatal("a complete rebuild left a transfer pending")
	}
}

// A rebuild that could not open an unchanged source leaves it to the next scan,
// which reads it in full instead of reusing the checkpoint.
func TestScanReadsUnchangedSourceRebuildCouldNotOpen(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"a.jsonl", "a.jsonl.zst"} {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t", name, shared), func(t *testing.T) {
				s := identityService(t)
				path := filepath.Join(s.Home, ".codex", "sessions", name)
				body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "x"))
				if strings.HasSuffix(name, ".zst") {
					body = rolloutEncoder(t).EncodeAll(body, nil)
				}
				writeRolloutBytes(t, path, body)
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				s.Open = func(path string) (SourceFile, error) {
					return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
				}
				for range 2 {
					if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 {
						t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
					}
				}
				if _, err := s.Scan(ctx); !ingest.NeedsRetry(err) {
					t.Fatalf("scan did not open the source: %v", err)
				}
				opens := 0
				s.Open = func(path string) (SourceFile, error) { opens++; return os.Open(path) }
				scan := func() {
					t.Helper()
					if !shared {
						if _, err := s.Scan(ctx); err != nil {
							t.Fatal(err)
						}
						return
					}
					sources, err := ingest.Discover(s.Home)
					if err != nil {
						t.Fatal(err)
					}
					coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
					defer coordinator.Close()
					round := New(s.Store, s.Home)
					round.PreparedSources, round.Coordinator = sources, coordinator
					if round.Failures, err = s.Store.LoadSourceFailures(ctx, ingest.ConsumerUsage); err != nil {
						t.Fatal(err)
					}
					inventory, err := round.Inventory(ctx)
					if err != nil {
						t.Fatal(err)
					}
					observation, err := round.BeginGuardianRound(ctx, inventory)
					if err != nil {
						t.Fatal(err)
					}
					err = observation.PlanForCoordinator(ctx, round, inventory)
					if err != nil {
						t.Fatal(err)
					}
					for _, src := range sources {
						coordinator.Skip(src.Path, ingest.ConsumerSession)
					}
					if err := coordinator.Seal(ingest.ConsumerSession); err != nil {
						t.Fatal(err)
					}
					coordinator.Start(ctx)
					if err := observation.ScanBatch(ctx, round, inventory); err != nil {
						t.Fatal(err)
					}
					coordinator.ConsumerDone(ingest.ConsumerUsage)
					if _, err := observation.FinalizeInventory(ctx); err != nil {
						t.Fatal(err)
					}
					if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, round.Failures, sources); err != nil {
						t.Fatal(err)
					}
				}
				scan()
				if issues, err := s.Store.SourceIssues(ctx); err != nil || len(issues) != 0 {
					t.Fatalf("recovered issues=%+v err=%v", issues, err)
				}
				if n := identityCount(t, s, `SELECT count(*) FROM usage_events`); n != 1 {
					t.Fatalf("events=%d", n)
				}
				before := opens
				scan()
				if opens != before || !shared && opens == 0 {
					t.Fatalf("opens after recovery=%d then %d", before, opens)
				}
			})
		}
	}
}

// Every unpublished state of a canonical rollout in the accepted inventory
// blocks new OTel ownership of its thread, and only of its thread.
func TestUnpublishedRolloutOfAcceptedInventoryBlocksItsThread(t *testing.T) {
	path := func(s *Service) string {
		return filepath.Join(s.Home, ".codex", "sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
	}
	for _, row := range []struct{ run, checkpoint string }{{"pending", "pending"}, {"paused", "pending"}, {"failed", "pending"}, {"partial", "failed"}, {"update_pending", "failed"}} {
		s := identityService(t)
		identityInventory(t, s)
		identityObservation(t, s, "child", childThread)
		identityObservation(t, s, "other", otherThread)
		failedInventory(t, s, map[string]string{path(s): row.checkpoint})
		identityExec(t, s, `UPDATE inventory_runs SET state=? WHERE inventory_id='failed'`, row.run)
		if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
			t.Fatalf("%+v settled=%+v err=%v", row, settled, err)
		}
		if n := identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE observation_key='child' AND state='pending'`); n != 1 {
			t.Fatalf("%+v: thread of an unpublished rollout was owned", row)
		}
		// The next accepted inventory no longer holds the file.
		identityExec(t, s, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('next',3,'2026-10-02T01:00:00Z',0,'complete')`)
		identityExec(t, s, `UPDATE domain_coverage_heads SET inventory_id='next'`)
		if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
			t.Fatalf("%+v released settled=%+v err=%v", row, settled, err)
		}
	}
}

// Retained facts of a source whose thread was never assessed block readiness
// while the source exists and cannot be read, in either checkpoint form.
func TestUnreadableUnassessedSourceBlocksReadinessUntilGone(t *testing.T) {
	ctx := context.Background()
	for name, missing := range map[string]int{"active": 0, "reappeared": -2} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			identityInventory(t, s)
			path := filepath.Join(s.Home, ".codex", "sessions", "day", "custom.jsonl")
			oldIdentitySource(t, s, path, childThread)
			identityExec(t, s, `UPDATE usage_source_files SET changed_at=?`, missing)
			removeRollout(t, path)
			writeRolloutBytes(t, path+".zst", []byte("invalid synthetic frame"))
			failedInventory(t, s, map[string]string{path: "failed"})
			identityObservation(t, s, "o", childThread)
			if _, err := s.PrepareSourceIdentities(ctx); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
				t.Fatalf("prepare err=%v", err)
			}
			if settled, err := identitySettle(s); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || settled.Owned != 0 {
				t.Fatalf("settled=%+v err=%v", settled, err)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events`); n != 1 {
				t.Fatalf("events=%d", n)
			}
			// Its directory became a file, so neither representation exists.
			if err := os.RemoveAll(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
			writeRolloutBytes(t, filepath.Dir(path), nil)
			if _, err := s.PrepareSourceIdentities(ctx); err != nil {
				t.Fatal(err)
			}
			if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
				t.Fatalf("a removed source blocked settlement: %+v err=%v", settled, err)
			}
		})
	}
}

// A copy that a scan, a rebuild or a finalized round could not see takes over
// once it is seen again.
func TestHiddenCopyTakesOverWhenSeenAgain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	ctx := context.Background()
	for _, steps := range [][]string{{"scan"}, {"scan", "scan"}, {"rebuild"}, {"rebuild", "scan"}, {"finalize"}, {"rebuild", "finalize"}, {"linked", "scan"}, {"linked", "rebuild"}, {"linked", "finalize"},
		{"dangling", "scan"}, {"dangling", "scan", "scan"}, {"dangling", "rebuild"}, {"dangling", "rebuild", "finalize"}} {
		s := identityService(t)
		body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "copy"))
		owner := filepath.Join(s.Home, ".codex", "sessions", "copy.jsonl")
		archive := filepath.Join(s.Home, ".codex", "archived_sessions", "day", "copy.jsonl")
		writeRolloutBytes(t, owner, body)
		writeRolloutBytes(t, archive, body)
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		removeRollout(t, owner)
		// A link below a root is not followed. Only one that leads nowhere is
		// reported.
		linked := steps[0] == "linked"
		if err := os.Rename(filepath.Dir(archive), filepath.Join(s.Home, "away")); err != nil {
			t.Fatal(err)
		}
		if target, link := map[string]string{"linked": "away", "dangling": "none"}[steps[0]]; link {
			if err := os.Symlink(filepath.Join(s.Home, target), filepath.Dir(archive)); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Mkdir(filepath.Dir(archive), 0); err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			switch step {
			case "scan":
				if _, err := s.Scan(ctx); ingest.NeedsRetry(err) == linked {
					t.Fatalf("%v scan err=%v", steps, err)
				}
			case "rebuild":
				if _, warnings, err := s.Rebuild(ctx); err != nil || (len(warnings) == 0) != linked {
					t.Fatalf("%v rebuild=%v err=%v", steps, warnings, err)
				}
			case "finalize":
				inventory, err := s.Inventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.ScanInventory(ctx, inventory); ingest.NeedsRetry(err) == linked || err != nil && !ingest.IsSourceReadError(err) {
					t.Fatalf("%v finalize err=%v", steps, err)
				}
			}
		}
		if err := errors.Join(os.Remove(filepath.Dir(archive)), os.Rename(filepath.Join(s.Home, "away"), filepath.Dir(archive))); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		if n := identityCount(t, s, `SELECT (SELECT count(*) FROM usage_events WHERE source_path=?)+(SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-2)`, archive, owner); n != 2 {
			t.Fatalf("%v transfer incomplete: %d", steps, n)
		}
	}
}

// A directory that stays unlisted holds back only its own sessions, and their
// visible copies are read once.
func TestUnlistedDirectoryDoesNotReopenCopies(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	ctx := context.Background()
	s := identityService(t)
	sessions := filepath.Join(s.Home, ".codex", "sessions")
	own := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "own"))
	other := []byte(rolloutMeta(otherThread) + rolloutUsage(otherThread, 1, 10, "other"))
	hidden, visible := filepath.Join(sessions, "hidden", "own.jsonl"), filepath.Join(sessions, "visible.jsonl")
	owner := filepath.Join(sessions, "zowner.jsonl")
	otherOwner, otherCopy := filepath.Join(sessions, "zother.jsonl"), filepath.Join(sessions, "other.jsonl")
	bystander := filepath.Join(sessions, "hidden", "bystander.jsonl")
	const bystanderThread = "019a1234-abcd-7000-8000-000000000003"
	for path, body := range map[string][]byte{
		hidden: append(slices.Clone(own), rolloutUsage(childThread, 2, 10, "tail")...), owner: append(slices.Clone(own), rolloutUsage(childThread, 2, 10, "tail")...), visible: own,
		otherOwner: other, otherCopy: other,
		bystander: []byte(rolloutMeta(bystanderThread) + rolloutUsage(bystanderThread, 1, 10, "by")),
	} {
		writeRolloutBytes(t, path, body)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, owner)
	removeRollout(t, otherOwner)
	if err := os.Chmod(filepath.Dir(hidden), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(hidden), 0700) })
	var mu sync.Mutex
	var opened []string
	s.Open = func(path string) (SourceFile, error) {
		mu.Lock()
		defer mu.Unlock()
		opened = append(opened, filepath.Base(path))
		return os.Open(path)
	}
	for _, want := range []string{"[other.jsonl visible.jsonl]", "[]", "[]"} {
		opened = []string{}
		if _, err := s.Scan(ctx); !ingest.NeedsRetry(err) {
			t.Fatal(err)
		}
		slices.Sort(opened)
		if got := fmt.Sprint(slices.Compact(opened)); got != want {
			t.Fatalf("opened %s, want %s", got, want)
		}
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-1`); n != 0 {
		t.Fatalf("%d transfers stayed pending", n)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path IN (?,?)`, visible, otherCopy); n != 2 {
		t.Fatalf("visible copies own %d events", n)
	}
	if err := os.Chmod(filepath.Dir(hidden), 0700); err != nil {
		t.Fatal(err)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || fmt.Sprint(inventory.Mutated) != "["+hidden+"]" || inventory.ParserVersionReread {
		t.Fatalf("inventory=%+v err=%v", inventory, err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path IN (SELECT path FROM usage_source_files WHERE changed_at>=0)`); n != 4 {
		t.Fatalf("present sources own %d of 4 events", n)
	}
	opened = []string{}
	if result, err := s.Scan(ctx); err != nil || len(opened) != 0 || result["imported"] != 0 {
		t.Fatalf("settled scan=%v opened=%v err=%v", result, opened, err)
	}
}

// A session ID belongs to its client: a hidden source of the other client with
// the same ID is not read again.
func TestHiddenCopyMatchesClientAndSession(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	ctx := context.Background()
	codexBody := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "codex"))
	claudeBody := []byte(strings.ReplaceAll(claudeUsageLine, `"s1"`, `"`+childThread+`"`))
	for _, missing := range []string{"codex", "claude"} {
		s := identityService(t)
		root := map[string]string{"codex": filepath.Join(s.Home, ".codex", "sessions"), "claude": filepath.Join(s.Home, ".claude", "projects")}
		for client, body := range map[string][]byte{"codex": codexBody, "claude": claudeBody} {
			writeRolloutBytes(t, filepath.Join(root[client], "hidden", "copy.jsonl"), body)
			writeRolloutBytes(t, filepath.Join(root[client], "zowner.jsonl"), body)
		}
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		removeRollout(t, filepath.Join(root[missing], "zowner.jsonl"))
		for client := range root {
			hidden := filepath.Join(root[client], "hidden")
			if err := os.Chmod(hidden, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(hidden, 0700) })
		}
		if _, err := s.Scan(ctx); !ingest.NeedsRetry(err) {
			t.Fatal(err)
		}
		for client := range root {
			if err := os.Chmod(filepath.Join(root[client], "hidden"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		inventory, err := s.Inventory(ctx)
		if want := filepath.Join(root[missing], "hidden", "copy.jsonl"); err != nil || fmt.Sprint(inventory.Mutated) != "["+want+"]" {
			t.Fatalf("%s: mutated=%v err=%v", missing, inventory.Mutated, err)
		}
	}
}

// A source that was proven gone stays gone when a link that leads nowhere takes
// the place of its directory.
func TestRemovedSourceIsNotHiddenByLaterLink(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "day", "a.jsonl")
	writeRolloutBytes(t, path, []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// An index that cannot be read adds nothing and blocks nothing.
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.Home), "state", "sessions.sqlite3"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
}

// Coverage accepts exactly the checkpoints the inventory reuses.
func TestUnchangedCoverageAcceptsOnlyTheCurrentParserVersion(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		client  string
		version int
		current bool
	}{
		"current codex": {"codex", ParserVersion, true}, "current claude": {"claude", ParserVersion, true},
		"codex without facts": {"codex", 8, false}, "claude without facts": {"claude", 8, false}, "old codex": {"codex", 7, false}, "old claude": {"claude", 7, false},
		"replayed codex": {"codex", replayParserVersion, false}, "replayed claude": {"claude", replayParserVersion, false},
	} {
		s := identityService(t)
		path := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
		body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "x"))
		if row.client == "claude" {
			path, body = filepath.Join(s.Home, ".claude", "projects", "a.jsonl"), []byte(claudeUsageLine)
		}
		writeRolloutBytes(t, path, body)
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		identityExec(t, s, `UPDATE usage_source_files SET parser_version=?`, row.version)
		inventory, err := s.Inventory(ctx)
		if err != nil || (len(inventory.Mutated) == 0) != row.current {
			t.Fatalf("%s: inventory=%+v err=%v", name, inventory, err)
		}
		entry := inventory.Entries[0]
		if err := s.Store.AcceptInventory(ctx, "coverage", 1, []store.InventorySource{{Path: path, Identity: entry.Identity, End: entry.Size}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		s.CoverageInventoryID = "coverage"
		if err := s.commitUnchangedSourcesCoverage(ctx, inventory.Entries); (err == nil) != row.current || err != nil && !errors.Is(err, errUsageSourceChanged) {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.commitUnchangedSourceCoverage(ctx, entry); (err == nil) != row.current || err != nil && !errors.Is(err, errUsageSourceChanged) {
			t.Fatalf("%s single: %v", name, err)
		}
	}
}

func TestMissingSourcesFinishWithoutHiddenSources(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "gone.jsonl")
	good := filepath.Join(s.Home, ".codex", "sessions", "good.jsonl")
	writeRolloutBytes(t, path, []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
	writeRolloutBytes(t, good, []byte(rolloutMeta(otherThread)+rolloutUsage(otherThread, 1, 10, "y")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, path)
	s.Open = func(path string) (SourceFile, error) { return nil, ingest.ErrSourceChanged }
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 || warnings[0] != "usage_source_unstable" {
		t.Fatalf("rebuild=%v err=%v", warnings, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-1`); n != 1 {
		t.Fatal("an unstable source ended the transfer")
	}
	r, err := s.BeginGuardianRound(ctx, Inventory{Removed: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.FinalizeInventory(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-2`); n != 1 {
		t.Fatal("a removed source stayed pending")
	}
}

// A root that is a link is scanned in its own spelling, keeps its facts while
// the link leads nowhere, and is not assessed meanwhile.
func TestUsageScanFollowsSourceRootLink(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	identityInventory(t, s)
	target := filepath.Join(t.TempDir(), "real")
	root := filepath.Join(s.Home, ".codex", "sessions")
	path := filepath.Join(root, "custom.jsonl")
	writeRolloutBytes(t, filepath.Join(target, "custom.jsonl"), []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 {
		t.Fatalf("scan=%v err=%v", result, err)
	}
	if result, err := s.Scan(ctx); err != nil || result["imported"] != 0 {
		t.Fatalf("repeat=%v err=%v", result, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, path); n != 1 {
		t.Fatal("source lost the spelling of its root")
	}
	identityExec(t, s, `UPDATE usage_source_files SET thread_id=NULL`)
	if err := os.Rename(target, target+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); !ingest.NeedsRetry(err) {
		t.Fatalf("a root that leads nowhere was not reported: %v", err)
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 {
		t.Fatalf("rebuild=%v err=%v", warnings, err)
	}
	if _, err := s.PrepareSourceIdentities(ctx); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		t.Fatalf("prepare err=%v", err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at>=0 AND thread_id IS NULL`); n != 1 {
		t.Fatal("a root that leads nowhere removed its source")
	}
	if err := os.Rename(target+".away", target); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, filepath.Join(target, "custom.jsonl"))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE changed_at=-2`); n != 1 {
		t.Fatal("a source removed below a linked root stayed active")
	}
}

// Facts without a checkpoint wait while a link on their path leads nowhere, and
// release ownership once the link is gone.
func TestDanglingLinkKeepsOwnershipUnready(t *testing.T) {
	ctx := context.Background()
	for _, level := range []string{"file", "directory", "root", "client"} {
		t.Run(level, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".codex", "sessions", "day", "custom.jsonl")
			at := map[string]string{"file": path, "directory": filepath.Dir(path), "root": filepath.Join(s.Home, ".codex", "sessions"), "client": filepath.Join(s.Home, ".codex")}[level]
			if err := os.MkdirAll(filepath.Dir(at), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "none"), at); err != nil {
				t.Fatal(err)
			}
			identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','parent','e','2026-10-01T00:00:00Z','gpt-5',10,1,?,0)`, path)
			if ready, err := s.Store.TelemetrySourceIdentityReady(ctx); err != nil || ready {
				t.Fatalf("ready=%t err=%v", ready, err)
			}
			identityExec(t, s, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES(?,'1:1',1,0,'')`, path)
			if _, err := s.PrepareSourceIdentities(ctx); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
				t.Fatalf("prepare err=%v", err)
			}
			if err := os.Remove(at); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PrepareSourceIdentities(ctx); err != nil {
				t.Fatal(err)
			}
			identityExec(t, s, `DELETE FROM usage_source_files`)
			if ready, err := s.Store.TelemetrySourceIdentityReady(ctx); err != nil || !ready {
				t.Fatalf("ready=%t err=%v", ready, err)
			}
		})
	}
}

// A directory in place of a file leaves no source to assess.
func TestDirectoryInPlaceOfSourceReleasesOwnership(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "custom.jsonl")
	oldIdentitySource(t, s, path, childThread)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareSourceIdentities(ctx); err != nil {
		t.Fatal(err)
	}
}
