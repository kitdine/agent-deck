package scanruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/klauspost/compress/zstd"
)

func TestCompressedRolloutRoundCoverageAndRetry(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "serving"}[serving], func(t *testing.T) {
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			now := time.Now()
			encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false), zstd.WithEncoderConcurrency(1))
			if err != nil {
				t.Fatal(err)
			}
			defer encoder.Close()
			today := writeServingSource(t, home, "a", now, 19)
			history := writeServingSource(t, home, "z", now.AddDate(0, 0, -20), 27)
			archive := func(path string, invalid bool, mtime time.Time) []byte {
				t.Helper()
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				frame := encoder.EncodeAll(body, nil)
				out := frame
				if invalid {
					out = frame[:len(frame)-1]
				}
				if err := os.WriteFile(path+".zst", out, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path+".zst", mtime, mtime); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				return frame
			}
			repaired := archive(today, true, now)
			archive(history, false, now.AddDate(0, 0, -20))
			run := func() Result {
				t.Helper()
				r := newRound(home)
				r.serving = serving
				r.cacheNow = func() time.Time { return now }
				r.execute(ctx, root, false)
				result, err := r.wait(ctx, ScopeBoth)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			failed := run()
			if failed.Usage.State != "completed" || failed.Session.State != "completed" ||
				len(failed.Usage.Issues) != 1 || len(failed.Session.Issues) != 1 {
				t.Fatalf("bad compressed source prevented a diagnostic partial round: %+v", failed)
			}
			snapshot, err := (desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }}).ReadServingSnapshot(ctx)
			if err != nil || snapshot.Header.UsageCoverage.State != "partial" || snapshot.Header.SessionCoverage.State != "partial" {
				t.Fatalf("partial result was not published: coverage=%+v error=%v", snapshot.Header, err)
			}
			var warning bool
			for _, row := range snapshot.Payload.Data.Health.Checks {
				warning = warning || (row.Code == "source_unreadable" && row.Resource != nil && *row.Resource == "codex_active" && row.Reason != nil)
			}
			if !warning {
				t.Fatalf("desktop did not show source category and reason: %+v", snapshot.Payload.Data.Health)
			}
			core, err := store.OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			var inventoryState string
			if err := core.DB.QueryRow(`SELECT i.state FROM inventory_runs i JOIN domain_coverage_heads h USING(inventory_id)`).Scan(&inventoryState); err != nil || inventoryState != "partial" {
				t.Fatalf("recoverable inventory state=%q error=%v", inventoryState, err)
			}
			var input int
			if err := core.DB.QueryRow(`SELECT COALESCE(sum(input_tokens),0) FROM usage_events`).Scan(&input); err != nil || input != 27 {
				t.Fatalf("bad rollout blocked valid history: tokens=%d err=%v", input, err)
			}
			if err := core.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(today+".zst", repaired, 0600); err != nil {
				t.Fatal(err)
			}
			for pass := 0; pass < 2; pass++ {
				result := run()
				if result.Usage.State != "completed" || result.Session.State != "completed" {
					t.Fatalf("successful retry state=%+v", result)
				}
				if serving {
					snap, err := (desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }}).ReadServingSnapshot(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if snap.Header.UsageCoverage.State != "complete" || snap.Header.UsageCoverage.Committed != 2 ||
						snap.Header.SessionCoverage.State != "complete" || snap.Header.SessionCoverage.Committed != 2 {
						t.Fatalf("compressed coverage did not commit: usage=%+v session=%+v", snap.Header.UsageCoverage, snap.Header.SessionCoverage)
					}
				}
			}
		})
	}
}

func TestCompressedRolloutPartialBatchFinalizesMoveRemovalAndOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.AddDate(0, 0, -10)
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	visible := []byte("{\"type\":\"visible_user_prompt\",\"payload\":{\"text\":\"searchablefixture\"}}\n")
	convert := func(path string, stamp time.Time, corrupt bool) string {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		frame := encoder.EncodeAll(append(body, visible...), nil)
		if corrupt {
			frame = frame[:len(frame)-1]
		}
		compressed := path + ".zst"
		if err := os.WriteFile(compressed, frame, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(compressed, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return compressed
	}
	moved := convert(writeServingSource(t, home, "moved", old, 27), old, false)
	gone := convert(writeServingSource(t, home, "gone", old, 8), old, false)
	primary := writeServingSource(t, home, "owner", now, 13)
	oldDuplicate := filepath.Join(home, ".codex", "archived_sessions", "owner.jsonl")
	if err := os.MkdirAll(filepath.Dir(oldDuplicate), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldDuplicate, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldDuplicate, old, old); err != nil {
		t.Fatal(err)
	}
	run := func() *round {
		t.Helper()
		r := newRound(home)
		r.serving = true
		r.cacheNow = func() time.Time { return now }
		r.execute(ctx, root, false)
		result, err := r.wait(ctx, ScopeBoth)
		if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" || r.publication == nil {
			t.Fatalf("fixture round failed: %+v %v", result, err)
		}
		return r
	}
	run()
	coreWriter, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	at := now.Add(-2 * telemetry.SettleAfter)
	if _, err := coreWriter.DB.Exec(`UPDATE inventory_runs SET captured_at='2000-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	input, output := int64(5), int64(1)
	_, err = telemetry.Import(ctx, coreWriter, []telemetry.Record{{
		Producer: "codex-app-server", ProducerVersion: "0.169.0", Originator: "T3_Code",
		Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed",
		ThreadID: "ephemeral-fixture", Model: "gpt-5", RecordAt: at.UTC().Format(time.RFC3339Nano),
		InputTokens: &input, OutputTokens: &output,
	}}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err = coreWriter.Close(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, ".codex", "archived_sessions", filepath.Base(moved))
	if err := os.Rename(moved, target); err != nil {
		t.Fatal(err)
	}
	for _, removed := range []string{gone, primary, filepath.Join(root, "desktop-serving-snapshot.json")} {
		if err := os.Remove(removed); err != nil {
			t.Fatal(err)
		}
	}
	convert(writeServingSource(t, home, "bad", now, 99), now, true)
	convert(writeServingSource(t, home, "new", old, 23), old, false)
	r := run()
	if r.publication.Header.SessionCoverage.State != "partial" || r.publication.Header.UsageCoverage.State != "partial" {
		t.Fatalf("partial coverage lost: %+v", r.publication.Header)
	}
	index, err := store.OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	for id, want := range map[string]int{"gone": 0, "moved": 1, "new": 1} {
		var count int
		if err := index.DB.QueryRow(`SELECT count(*) FROM session_documents WHERE session_id=?`, id).Scan(&count); err != nil || count != want {
			t.Fatalf("session %s count=%d want=%d error=%v", id, count, want, err)
		}
	}
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var owner string
	if err := core.DB.QueryRow(`SELECT source_path FROM usage_events WHERE session_id='owner'`).Scan(&owner); err != nil || owner != oldDuplicate {
		t.Fatalf("the history batch did not recover a detached owner: %q %v", owner, err)
	}
	var settled string
	if err := core.DB.QueryRow(`SELECT state FROM telemetry_observations WHERE thread_id='ephemeral-fixture'`).Scan(&settled); err != nil || settled != "otel_owned" {
		t.Fatalf("unreadable rollout blocked unrelated OTel ownership: %q %v", settled, err)
	}
	var origin int
	if err := core.DB.QueryRow(`SELECT count(*) FROM session_origins WHERE session_id='new'`).Scan(&origin); err != nil || origin != 1 {
		t.Fatalf("partial round skipped classification: %d %v", origin, err)
	}
}

func TestCompressedRolloutTailCoverageDiffersFromPlain(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		ctx := context.Background()
		home := t.TempDir()
		root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		path := writeServingSource(t, home, "tail", now, 17)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, []byte(`{"type":"event_msg","pay`)...)
		if compressed {
			encoder, err := zstd.NewWriter(nil)
			if err != nil {
				t.Fatal(err)
			}
			data = encoder.EncodeAll(data, nil)
			_ = encoder.Close()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			path += ".zst"
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		r := newRound(home)
		r.serving = true
		r.execute(ctx, root, false)
		result, err := r.wait(ctx, ScopeBoth)
		if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" || r.publication == nil {
			t.Fatalf("rollout scan did not publish: %+v %v", result, err)
		}
		want := "partial"
		if compressed {
			want = "complete"
		}
		if r.publication.Header.UsageCoverage.State != want || r.publication.Header.SessionCoverage.State != want ||
			result.Usage.Changes["imported"] != 1 {
			t.Fatalf("compressed=%t expected %s, got %+v", compressed, want, r.publication.Header)
		}
	}
}

func TestCompressedRolloutSwitchAfterInventoryRetriesOneSource(t *testing.T) {
	for _, serving := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		home := t.TempDir()
		root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		first := writeServingSource(t, home, "a", now, 11)
		second := writeServingSource(t, home, "z", now, 21)
		writePrompt := func(file, prompt string) {
			t.Helper()
			handle, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = handle.WriteString("{\"type\":\"visible_user_prompt\",\"payload\":{\"text\":\"" + prompt + "\"}}\n")
			if closeErr := handle.Close(); err != nil || closeErr != nil {
				t.Fatalf("fixture append error=%v close=%v", err, closeErr)
			}
		}
		writePrompt(first, "laterprompt")
		writePrompt(second, "peerprompt")
		run := func(convert bool) Result {
			t.Helper()
			r := newRound(home)
			r.serving = serving
			if convert {
				r.afterDiscovery = func(_ []ingest.Source) {
					encoder, err := zstd.NewWriter(nil)
					if err != nil {
						t.Fatal(err)
					}
					defer encoder.Close()
					raw, err := os.ReadFile(first)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(first+".zst", encoder.EncodeAll(raw, nil), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Remove(first); err != nil {
						t.Fatal(err)
					}
				}
			}
			r.execute(ctx, root, false)
			result, err := r.wait(ctx, ScopeBoth)
			if err != nil || result.Session.State != "completed" || result.Usage.State != "completed" {
				t.Fatalf("serving=%t convert=%t blocked peer: %+v %v", serving, convert, result, err)
			}
			return result
		}
		initial := run(true)
		if initial.Usage.Changes["imported"] != 1 || len(initial.Usage.Issues) != 1 || len(initial.Session.Issues) != 1 {
			t.Fatalf("serving=%t switch not isolated: %+v", serving, initial)
		}
		resumed := run(false)
		if resumed.Usage.Changes["imported"] != 1 || len(resumed.Usage.Issues)+len(resumed.Session.Issues) != 0 {
			t.Fatalf("serving=%t switched path did not resume: %+v", serving, resumed)
		}
		idx, err := store.OpenSessionsReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{"peerprompt", "laterprompt"} {
			if docs, err := session.Search(ctx, idx.DB, query); err != nil || len(docs) != 1 {
				t.Fatalf("serving=%t missing %s after switch: %v %v", serving, query, docs, err)
			}
		}
		_ = idx.Close()
	}
}
