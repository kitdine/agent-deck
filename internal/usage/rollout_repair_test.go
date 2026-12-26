package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestRolloutRenamePreservesBothDomains(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		for _, alongsideNew := range []bool{false, true} {
			t.Run(fmt.Sprintf("compressed=%t/new=%t", compressed, alongsideNew), func(t *testing.T) {
				ctx := context.Background()
				s := identityService(t)
				index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
				if err != nil {
					t.Fatal(err)
				}
				defer index.Close()
				active := filepath.Join(s.Home, ".codex", "sessions", "moved.jsonl")
				archive := filepath.Join(s.Home, ".codex", "archived_sessions", "moved.jsonl")
				body, extension := []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "movedprompt")), ""
				if compressed {
					body, extension = rolloutEncoder(t).EncodeAll(body, nil), ".zst"
				}
				writeRolloutBytes(t, active+extension, body)
				if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
					t.Fatal(err)
				}
				for step, path := range []string{active, archive, active} {
					if step != 0 {
						previous := active
						if path == active {
							previous = archive
						}
						if err := os.Rename(previous+extension, path+extension); err != nil {
							t.Fatal(err)
						}
					}
					if step == 1 && alongsideNew {
						writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "peer.jsonl"),
							[]byte(rolloutMeta(otherThread)+rolloutUsage(otherThread, 1, 20, "peerprompt")))
					}
					if _, err := s.Scan(ctx); err != nil {
						t.Fatal(err)
					}
					if _, err := session.Scan(ctx, index.DB, s.Home); err != nil {
						t.Fatal(err)
					}
					docs, err := session.Search(ctx, index.DB, "movedprompt")
					if err != nil || len(docs) != 1 {
						t.Fatalf("move to %s lost the document: %v %v", path, docs, err)
					}
					var indexedPath string
					if err := index.DB.QueryRow(`SELECT source_path FROM session_sources WHERE identity<>'otel'`).Scan(&indexedPath); !alongsideNew && (err != nil || indexedPath != path) {
						t.Fatalf("index source path=%q error=%v", indexedPath, err)
					}
					if got := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE session_id=? AND source_path=?`, childThread, path); got != 1 {
						t.Fatalf("move to %s lost or duplicated usage: %d", path, got)
					}
				}
			})
		}
	}
}

func TestRolloutUnreadableGenerationDoesNotReopenRecoveredCopy(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	enc := rolloutEncoder(t)
	body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "copy"))
	primary := filepath.Join(s.Home, ".codex", "sessions", "copy.jsonl")
	duplicate := filepath.Join(s.Home, ".codex", "archived_sessions", "copy.jsonl")
	bad := filepath.Join(s.Home, ".codex", "archived_sessions", "bad.jsonl.zst")
	frame := enc.EncodeAll([]byte(rolloutMeta(otherThread)+rolloutUsage(otherThread, 1, 30, "bad")), nil)
	writeRolloutBytes(t, primary, body)
	writeRolloutBytes(t, duplicate, body)
	writeRolloutBytes(t, bad, frame[:len(frame)-1])
	var badOpens, duplicateOpens atomic.Int64
	s.Open = func(path string) (SourceFile, error) {
		switch path {
		case bad:
			badOpens.Add(1)
		case duplicate:
			duplicateOpens.Add(1)
		}
		return os.Open(path)
	}
	if _, err := s.Scan(ctx); !ingest.IsSourceReadError(err) {
		t.Fatalf("corrupt source did not report a local error: %v", err)
	}
	removeRollout(t, primary)
	for pass := 0; pass < 4; pass++ {
		_, err := s.Scan(ctx)
		if !ingest.IsSourceReadError(err) {
			t.Fatalf("pass=%d missing persistent partial diagnostic: %v", pass, err)
		}
	}
	if badOpens.Load() != 1 || duplicateOpens.Load() != 2 ||
		identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, duplicate) != 1 {
		t.Fatalf("bad opened %d, duplicate opened %d", badOpens.Load(), duplicateOpens.Load())
	}
	writeRolloutBytes(t, bad, frame)
	if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 || badOpens.Load() != 2 {
		t.Fatalf("changed bad generation did not retry: %v %v opens=%d", result, err, badOpens.Load())
	}
}

func TestRolloutRestoredPlainCommitsFinitePrefixDuringAppend(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "restored.jsonl")
	original := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "old")
	writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(original), nil))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, path+".zst")
	firstTail := rolloutUsage(childThread, 2, 20, "tail")
	writeRolloutBytes(t, path, []byte(original+firstTail))
	var once sync.Once
	s.Open = func(name string) (SourceFile, error) {
		file, err := os.Open(name)
		if name == path && err == nil {
			once.Do(func() {
				var appendFile *os.File
				appendFile, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				if err == nil {
					_, err = appendFile.WriteString(rolloutUsage(childThread, 3, 30, "late"))
					_ = appendFile.Close()
				}
			})
		}
		return file, err
	}
	if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 || result["source_resets"] != 0 {
		t.Fatalf("captured plain prefix did not commit: %v %v", result, err)
	}
	if cursor := identityCount(t, s, `SELECT cursor FROM usage_source_files WHERE path=?`, path); cursor != len(original+firstTail) {
		t.Fatalf("cursor included concurrent append: %d", cursor)
	}
	if result, err := s.Scan(ctx); err != nil || result["imported"] != 1 {
		t.Fatalf("next pass lost the concurrent suffix: %v %v", result, err)
	}
}

func TestRolloutRunDoesNotBindRecoveredHistory(t *testing.T) {
	ctx := context.Background()
	s := identityService(t)
	encoder := rolloutEncoder(t)
	s.Now = func() time.Time { return time.Date(2026, 10, 1, 0, 10, 0, 0, time.UTC) }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	identityExec(t, s, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES(1,'fixture','https://fixture.invalid','ref','2','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES(1,'codex','fixture','https://fixture.invalid','2','2026-10-01T00:00:00Z')`)
	path := filepath.Join(s.Home, ".codex", "sessions", "reappeared.jsonl")
	archive := filepath.Join(s.Home, ".codex", "archived_sessions", "restored.jsonl")
	absent := filepath.Join(s.Home, ".codex", "sessions", "absent.jsonl")
	old := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "old")
	writeRolloutBytes(t, path, []byte(old))
	writeRolloutBytes(t, absent, []byte(rolloutMeta("absent")+rolloutUsage("absent", 1, 11, "absent")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, path)
	removeRollout(t, absent)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// The retained file is back on disk before the wrapper starts, but it has
	// not yet been discovered. Its uncommitted old tail still predates the run.
	old += rolloutUsage(childThread, 9, 90, "notmanaged")
	writeRolloutBytes(t, path, []byte(old))
	run, start, err := s.StartRun(ctx, "codex", 123456)
	if err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_sources WHERE run_id=?`, run); n != 0 {
		t.Fatalf("run snapshotted %d missing sources at start", n)
	}
	removeRollout(t, path)
	writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(old+rolloutUsage(childThread, 11, 20, "new")), nil))
	writeRolloutBytes(t, archive+".zst", encoder.EncodeAll([]byte(rolloutMeta(otherThread)+rolloutUsage(otherThread, 2, 30, "recovered")+rolloutUsage(otherThread, 12, 40, "new")), nil))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(ctx, run, "codex", start); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_sources WHERE run_id=?`, run); n != 2 {
		t.Fatalf("run included an absent source at end: %d", n)
	}
	checkBindings := func() {
		t.Helper()
		if n := identityCount(t, s, `SELECT COALESCE(sum(e.input_tokens),0) FROM usage_run_bindings b JOIN usage_events e USING(event_key) WHERE b.run_id=?`, run); n != 60 {
			t.Fatalf("run bound %d tokens, want the 60 tokens recorded after its start", n)
		}
	}
	checkBindings()
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v %v", warnings, err)
	}
	checkBindings()
}

func TestRolloutPlainReappearancePreservesExistingRunBinding(t *testing.T) {
	s := identityService(t)
	ctx := context.Background()
	path := filepath.Join(s.Home, ".codex", "sessions", "r.jsonl")
	body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "old"))
	writeRolloutBytes(t, path, body)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(92,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,92 FROM usage_events`)
	removeRollout(t, path)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	writeRolloutBytes(t, path, body)
	if result, err := s.Scan(ctx); err != nil || result["source_resets"] != 0 {
		t.Fatalf("same plain file resurrected as replacement: %v %v", result, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_bindings WHERE run_id=92`); n != 1 {
		t.Fatalf("retained run binding lost: %d", n)
	}
}

func TestRolloutSourceIdentityBackfillsCompressedHeadAndReleasesMissing(t *testing.T) {
	s := identityService(t)
	ctx := context.Background()
	identityInventory(t, s)
	compressed := filepath.Join(s.Home, ".codex", "sessions", "known.jsonl")
	missing := filepath.Join(s.Home, ".codex", "sessions", "missing.jsonl")
	writeRolloutBytes(t, compressed+".zst", rolloutEncoder(t).EncodeAll([]byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "head")), nil))
	writeRolloutBytes(t, missing, []byte(rolloutMeta("legacy")+rolloutUsage("legacy", 1, 20, "old")))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, `UPDATE usage_source_files SET thread_id=NULL`)
	removeRollout(t, missing)
	identityObservation(t, s, "owned-by-compressed-head", childThread)
	identityObservation(t, s, "unrelated", otherThread)
	if _, err := s.PrepareSourceIdentities(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE (path=? AND thread_id=?) OR (path=? AND thread_id='')`, compressed, childThread, missing); n != 2 {
		t.Fatalf("source identity backfill did not reach both source states: %d", n)
	}
	settled, err := identitySettle(s)
	if err != nil || settled.Owned != 1 {
		t.Fatalf("missing source blocked unrelated settlement: %+v %v", settled, err)
	}
	if got := identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE observation_key='owned-by-compressed-head' AND state='jsonl_owned'`); got != 1 {
		t.Fatal("compressed file head lost authority for its thread")
	}
}

func TestRolloutReadabilityIgnoresRetainedAndOpensPhysicalFile(t *testing.T) {
	s := identityService(t)
	ctx := context.Background()
	encoder := rolloutEncoder(t)
	old := filepath.Join(s.Home, ".codex", "sessions", "old.jsonl")
	fresh := filepath.Join(s.Home, ".codex", "archived_sessions", "fresh.jsonl.zst")
	writeRolloutBytes(t, old, []byte(rolloutMeta("old")+rolloutUsage("old", 1, 10, "old")))
	writeRolloutBytes(t, fresh, encoder.EncodeAll([]byte(rolloutMeta("fresh")+rolloutUsage("fresh", 1, 20, "fresh")), nil))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	removeRollout(t, old)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if unreadable, err := s.CheckSourceReadability(ctx); err != nil || unreadable != 0 {
		t.Fatalf("retained/physical source unreadable=%d error=%v", unreadable, err)
	}
}

func TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication(t *testing.T) {
	s := identityService(t)
	identityInventory(t, s)
	path := filepath.Join(s.Home, ".codex", "archived_sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl.zst")
	identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
VALUES('parent-call','codex','parent-session','a','2026-10-01T00:00:00Z','gpt-5',9,1,?,0)`, path)
	identityObservation(t, s, "same-child", childThread)
	identityObservation(t, s, "unrelated-thread", otherThread)
	settled, err := identitySettle(s)
	if err != nil || settled.Owned != 1 || settled.Retracted != 0 {
		t.Fatalf("unregistered filename evidence owned=%+v error=%v", settled, err)
	}
	if got := identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE observation_key='same-child' AND state='jsonl_owned'`); got != 1 {
		t.Fatal("canonical compressed path did not reserve its thread")
	}
	if got := identityCount(t, s, `SELECT count(*) FROM telemetry_contributions WHERE observation_key='same-child'`); got != 0 {
		t.Fatalf("legacy orphan guard allowed %d duplicate contributions", got)
	}
	if got := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key='parent-call' AND input_tokens=9 AND output_tokens=1`); got != 1 {
		t.Fatal("admission guard changed historical usage")
	}
}

func TestRolloutCanonicalOrphanOnlyGuardsNewTelemetryOwnership(t *testing.T) {
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "already-counted", childThread)
	if result, err := identitySettle(s); err != nil || result.Owned != 1 {
		t.Fatalf("seed ownership: %+v, %v", result, err)
	}
	path := filepath.Join(s.Home, ".codex", "archived_sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl.zst")
	identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
	  VALUES('parent-call','codex','parent-session','a','2026-10-01T00:00:00Z','gpt-5',9,1,?,0)`, path)
	identityObservation(t, s, "new-child", childThread)
	identityObservation(t, s, "new-unrelated", otherThread)
	result, err := identitySettle(s)
	if err != nil || result.Owned != 1 || result.Retracted != 0 {
		t.Fatalf("guard settlement: %+v, %v", result, err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM telemetry_contributions WHERE observation_key IN ('already-counted','new-unrelated')`: 2,
		`SELECT count(*) FROM telemetry_contributions WHERE observation_key='new-child'`:                            0,
		`SELECT count(*) FROM telemetry_observations WHERE observation_key='new-child' AND state='jsonl_owned'`:     1,
		`SELECT count(*) FROM usage_correction_evidence`:                                                            0,
	} {
		if got := identityCount(t, s, q); got != want {
			t.Fatalf("%s = %d, want %d", q, got, want)
		}
	}
}

func TestRolloutCanonicalOrphanRequiresPositiveLegacyFact(t *testing.T) {
	type fact struct {
		key   string
		input int
	}
	native := fact{codexLedgerKey(codexDigest("guardian-only"), codexGuardian, childThread), 9}
	zero := fact{"codex:parent:zero", 0}
	for _, tc := range []struct {
		name  string
		facts []fact
	}{
		{"native_only", []fact{native}},
		{"zero_legacy_only", []fact{zero}},
		{"positive_native_and_zero_legacy", []fact{native, zero}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			identityInventory(t, s)
			path := filepath.Join(s.Home, ".codex", "archived_sessions", "rollout-2026-10-01T00-00-00-"+childThread+".jsonl.zst")
			for _, event := range tc.facts {
				identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
					VALUES(?,'codex','parent-session','a','2026-10-01T00:00:00Z','gpt-5',?,?,0)`, event.key, event.input, path)
				if event.key == native.key {
					identityExec(t, s, `INSERT INTO usage_request_facts(event_key,facts_json)
						VALUES(?,'{"codex_rollout":{"scope":"guardian","measured":true}}')`, event.key)
				}
			}
			identityObservation(t, s, "new-child", childThread)
			result, err := identitySettle(s)
			if err != nil || result.Owned != 1 || result.Retracted != 0 {
				t.Fatalf("ineligible orphan changed admission: %+v, %v", result, err)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM telemetry_observations o
				JOIN telemetry_contributions c USING(observation_key) JOIN usage_events e ON e.event_key=c.event_key
				WHERE o.observation_key='new-child' AND o.state='otel_owned'`); n != 1 {
				t.Fatalf("new OTel observation has %d counted facts, want one", n)
			}
		})
	}
}
