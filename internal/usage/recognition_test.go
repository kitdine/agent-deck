package usage

import (
	"encoding/json"
	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecognitionEmptyCoverageAndGrowth(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "lines": " \r\n\t\n", "white-tail": "\t\n  \r"} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			ctx := t.Context()
			path := filepath.Join(s.Home, ".codex/sessions/x.jsonl")
			writeRolloutBytes(t, path, []byte(body))
			identityObservation(t, s, "unrelated", otherThread)
			for _, id := range []string{"first", "unchanged"} {
				inv, err := s.Inventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				acceptUsageCoverage(t, s, id, inv)
				if _, err = s.ScanInventory(ctx, inv); err != nil {
					t.Fatal(err)
				}
				if err = s.Store.FinishInventory(ctx, id, "complete"); err != nil {
					t.Fatal(err)
				}
			}
			if identityCount(t, s, "select count(*) from usage_events") != 0 || identityCount(t, s, "select count(*) from usage_source_files where format_id=''") != 1 {
				t.Fatal("empty generation published facts or format")
			}
			if got, err := identitySettle(s); err != nil || got.Owned != 1 {
				t.Fatalf("unrelated settlement %+v %v", got, err)
			}
			s.CoverageInventoryID = ""
			writeRolloutBytes(t, path, []byte(body+rolloutMeta(childThread)))
			if _, err := s.Scan(ctx); err != nil || identityCount(t, s, "select count(*) from usage_source_files where format_id=?", ingest.FormatCodexRollout) != 1 {
				t.Fatalf("growth: %v", err)
			}
		})
	}
}

func TestUnrecognizedRetainsUsageAndResumesOnce(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := filepath.Join(s.Home, ".claude/projects/p/x.jsonl")
	opens := 0
	s.Open = func(path string) (SourceFile, error) { opens++; return os.Open(path) }
	write := func(body string) { writeRolloutBytes(t, path, []byte(body)) }
	check := func() {
		_, err := s.Scan(ctx)
		issues := ingest.SourceIssues(err, s.Home)
		if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || issues[0].Category != "claude_project" || ingest.NeedsRetry(err) {
			t.Fatalf("issues=%v err=%v", issues, err)
		}
	}
	write("{}\n")
	check()
	if identityCount(t, s, "select count(*) from usage_source_files") != 0 {
		t.Fatal("unrecognized checkpoint")
	}
	n := opens
	check()
	if opens != n {
		t.Fatal("reread cached generation")
	}
	// Keep the physical generation intact and replace only the recognition
	// digest as if the previous binary had an older domain revision.
	raw, found, err := s.Store.Setting(ctx, "scan.source_failures.usage")
	var saved map[string]ingest.FailedGeneration
	if err != nil || !found || json.Unmarshal([]byte(raw), &saved) != nil {
		t.Fatal("missing cache", err)
	}
	row := saved[path]
	boundary := strings.LastIndexByte(row.Generation, 0)
	if boundary < 0 || len(row.Generation)-boundary != 65 {
		t.Fatal("missing candidate digest")
	}
	row.Generation = row.Generation[:boundary+1] + strings.Repeat("0", 64)
	saved[path] = row
	encoded, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.SetSetting(ctx, "scan.source_failures.usage", string(encoded)); err != nil {
		t.Fatal(err)
	}
	check()
	if opens == n {
		t.Fatal("obsolete cache blocked recognition")
	}
	valid := strings.Replace(claudeUsageLine, `"requestId":"r1",`, "", 1)
	write(valid)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
	if err != nil || before.formatID != ingest.FormatClaudeProjectJSONL {
		t.Fatal(before, err)
	}
	write(`{"type":"assistant","message":"not an object"}` + "\n")
	check()
	if after, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || before != after || identityCount(t, s, "select sum(input_tokens) from usage_events") != 10 {
		t.Fatal("failed generation changed published data")
	}
	write(strings.Repeat("{}\n", 65) + strings.Repeat(" ", 256<<10) + "{}\n" + valid + "{}\n")
	for range 2 {
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if identityCount(t, s, "select sum(input_tokens) from usage_events") != 10 {
		t.Fatal("counted recovery twice")
	}
}

func TestRecognitionCodexTailAndCompression(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := filepath.Join(s.Home, ".codex/sessions/x.jsonl")
	leading := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n"
	meta := rolloutMeta(childThread)
	writeRolloutBytes(t, path, []byte(leading+meta[:len(meta)/2]))
	if _, err := s.Scan(ctx); err != nil || identityCount(t, s, "select cursor from usage_source_files") != len(leading) {
		t.Fatal("consumed partial metadata", err)
	}
	writeRolloutBytes(t, path, []byte(leading+meta))
	if _, err := s.Scan(ctx); err != nil || identityCount(t, s, "select count(*) from usage_source_files where thread_id=?", childThread) != 1 {
		t.Fatal("lost identity", err)
	}
	for name, data := range map[string][]byte{"empty": nil, "corrupt": append(rolloutEncoder(t).EncodeAll([]byte("{}\n"), nil), []byte("corrupt")...)} {
		writeRolloutBytes(t, filepath.Join(s.Home, ".codex/sessions/"+name+".jsonl.zst"), data)
	}
	_, err := s.Scan(ctx)
	issues := ingest.SourceIssues(err, s.Home)
	if len(issues) != 2 {
		t.Fatal(issues)
	}
	for _, i := range issues {
		if !strings.HasPrefix(i.Reason, "rollout_") {
			t.Fatal(i)
		}
	}
}

func TestRecognitionAntigravityForcedRebuild(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	ctx := t.Context()
	measure := func() func() int64 {
		var metrics ingest.Metrics
		c := ingest.NewCoordinator([]ingest.Source{l.source(t)}, ingest.Options{Metrics: &metrics})
		l.s.Coordinator = c
		return func() int64 {
			c.Close()
			l.s.Coordinator = nil
			for _, n := range metrics.Counts() {
				if n.Key == "read_bytes" {
					return n.Value
				}
			}
			return 0
		}
	}
	read := measure()
	l.rebuild(t, 0)
	if read() == 0 {
		t.Fatal("skipped recognized log")
	}
	before := l.checkpoint(t)
	l.rewrite(t, fixture.Planner(2, 12, "")+"torn\n")
	if _, warnings, err := l.s.Rebuild(ctx); err != nil || len(warnings) == 0 || l.checkpoint(t) != before {
		t.Fatal("prefix protection", warnings, err)
	}
	l.rewrite(t, "{}\n")
	_, err := l.s.Scan(ctx)
	issues := ingest.SourceIssues(err, l.s.Home)
	if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
		t.Fatal(issues, err)
	}
	src := l.source(t)
	read = measure()
	_, warnings, err := l.s.Rebuild(ctx)
	if n := read(); err != nil || n != 0 || !strings.Contains(strings.Join(warnings, " "), ingest.ReasonSourceFormatUnrecognized) || !l.s.Failures.NeedsReplay(src.Path) || l.s.Failures.Known(src) == nil || l.checkpoint(t).cursor != before.cursor || l.checkpoint(t).hash != before.hash || len(l.raw(t)) != 0 {
		t.Fatalf("read=%d warnings=%v err=%v", n, warnings, err)
	}
	l.turns(t, "2")
}

func TestRecognitionUsageMetadataAppend(t *testing.T) {
	for _, tc := range []struct{ name, path, body, suffix, format string }{
		{"claude", ".claude/projects/p/x.jsonl", claudeUsageLine, `{"type":"last-prompt","lastPrompt":"hi"}` + "\n" + `{"type":"cost-state","sessionId":"s1"}` + "\n", ingest.FormatClaudeProjectJSONL},
		{"codex", ".codex/sessions/x.jsonl", rolloutMeta(childThread), `{"type":"event_msg","payload":{"type":"item_completed"}}` + "\n", ingest.FormatCodexRollout},
	} {
		for _, mode := range []string{"legacy", "identified", "blank", "tokens"} {
			if mode == "tokens" && tc.name != "codex" {
				continue
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				s := identityService(t)
				ctx := t.Context()
				path := filepath.Join(s.Home, tc.path)
				body := tc.body
				if mode == "blank" {
					body = " \n\t "
				}
				writeRolloutBytes(t, path, []byte(body))
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" || mode == "tokens" {
					identityExec(t, s, "UPDATE usage_source_files SET format_id=''")
				}
				suffix := tc.suffix
				if mode == "tokens" {
					suffix += rolloutUsage(childThread, 1, 17, "test")
				}
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString(suffix); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
				stats, err := s.Scan(ctx)
				if mode == "blank" {
					issues := ingest.SourceIssues(err, s.Home)
					if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
						t.Fatal("blank prefix accepted", err)
					}
					return
				}
				if err != nil || stats["source_resets"] != 0 {
					t.Fatalf("append %v %v", stats, err)
				}
				if n := identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE cursor=? AND format_id=?", len(body+suffix), tc.format); n != 1 {
					t.Fatal("missing format or cursor")
				}
				if mode == "tokens" && identityCount(t, s, "SELECT coalesce(sum(input_tokens),0) FROM usage_events") != 17 {
					t.Fatal("tokens not counted on first append")
				}
				if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
					t.Fatal(warnings, err)
				}
				if mode == "tokens" && identityCount(t, s, "SELECT coalesce(sum(input_tokens),0) FROM usage_events") != 17 {
					t.Fatal("rebuild duplicated tokens")
				}
			})
		}
	}
}

func TestRecognitionCompressedUsageRefusal(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := filepath.Join(s.Home, ".codex/sessions/x.jsonl")
	enc := rolloutEncoder(t)
	write := func(body string) { writeRolloutBytes(t, path+".zst", enc.EncodeAll([]byte(body), nil)) }
	write(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 12, "prior"))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
	if err != nil || !before.found {
		t.Fatal("seed", err)
	}
	write("{}\n")
	_, err = s.Scan(ctx)
	issues := ingest.SourceIssues(err, s.Home)
	if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
		t.Fatal(issues, err)
	}
	if after, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || after != before || identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events") != 12 {
		t.Fatal("published unknown compressed content", err)
	}
}

func TestRecognitionUsageUnknownThenPartial(t *testing.T) {
	const prefix = `{"type":"future"}` + "\n"
	for _, tc := range []struct {
		client, path, record, rest, format string
		tokens                             int
	}{
		{"codex", ".codex/sessions/tail.jsonl", rolloutMeta(childThread), rolloutUsage(childThread, 1, 17, "prompt"), ingest.FormatCodexRollout, 17},
		{"claude", ".claude/projects/p/tail.jsonl", claudeUsageLine, "", ingest.FormatClaudeProjectJSONL, 10},
	} {
		t.Run(tc.client, func(t *testing.T) {
			ctx := t.Context()
			s := identityService(t)
			path := filepath.Join(s.Home, tc.path)
			split := len(tc.record) / 2
			writeRolloutBytes(t, path, []byte(prefix+tc.record[:split]))
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal("unfinished source", err)
			}
			prior, foundErr := loadUsageCheckpoint(ctx, s.Store.DB, path)
			if foundErr != nil || !prior.found || prior.cursor != int64(len(prefix)) || prior.formatID != "" || identityCount(t, s, "SELECT count(*) FROM usage_events") != 0 {
				t.Fatal("consumed unfinished record", foundErr)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, writeErr := f.WriteString(tc.record[split:] + tc.rest)
			if err := f.Close(); err != nil || writeErr != nil {
				t.Fatal(writeErr, err)
			}
			if _, err = s.Scan(ctx); err != nil {
				t.Fatal("completed source", err)
			}
			after, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
			if err != nil || !after.found || after.formatID != tc.format || after.cursor != int64(len(prefix+tc.record+tc.rest)) || identityCount(t, s, "SELECT count(*) FROM usage_events") != 1 || identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events") != tc.tokens {
				t.Fatal("completed record not counted exactly once", err)
			}
		})
	}
}
