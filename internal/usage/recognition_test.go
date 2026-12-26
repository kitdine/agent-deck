package usage

import (
	"encoding/json"
	"fmt"
	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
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

// A rewrite is recognized from its own records, never from the format of the
// generation it replaced.
func TestRecognitionRewriteDropsPriorFormat(t *testing.T) {
	for _, tc := range []struct{ name, path, body, format string }{
		{"claude", ".claude/projects/p/x.jsonl", claudeUsageLine, ingest.FormatClaudeProjectJSONL},
		{"codex", ".codex/sessions/x.jsonl", rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "prior"), ingest.FormatCodexRollout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			ctx := t.Context()
			path := filepath.Join(s.Home, tc.path)
			writeRolloutBytes(t, path, []byte(tc.body))
			scanFacts(t, s)
			format := func() string {
				t.Helper()
				c, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
				if err != nil || !c.found {
					t.Fatal(c, err)
				}
				return c.formatID
			}
			counted := func() {
				t.Helper()
				if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 10 {
					t.Fatalf("counted input = %d, want 10", n)
				}
			}
			if format() != tc.format {
				t.Fatal("seed was not recognized")
			}
			unknown := func(body string) {
				t.Helper()
				writeRolloutBytes(t, path, []byte(body))
				_, err := s.Scan(ctx)
				issues := ingest.SourceIssues(err, s.Home)
				if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
					t.Fatalf("unknown rewrite was accepted: %v", err)
				}
				counted()
			}
			writeRolloutBytes(t, path, []byte("{}\n{"))
			scanFacts(t, s)
			counted()
			unknown("{}\n{}\n")
			// A blank rewrite is read to its end, with or without a final
			// newline. What follows it is recognized on its own.
			for _, blank := range []string{"\n   ", "\n \n"} {
				writeRolloutBytes(t, path, []byte(tc.body))
				scanFacts(t, s)
				writeRolloutBytes(t, path, []byte(blank))
				scanFacts(t, s)
				if c, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || c.cursor != int64(len(blank)) || c.formatID != "" {
					t.Fatalf("blank rewrite: cursor %d of %d, format %q, %v", c.cursor, len(blank), c.formatID, err)
				}
				counted()
				unknown(blank + "{}\n")
				writeRolloutBytes(t, path, []byte(blank))
				scanFacts(t, s)
				writeRolloutBytes(t, path, []byte(blank+tc.body))
				scanFacts(t, s)
				if format() != tc.format {
					t.Fatal("content after a blank rewrite was not recognized")
				}
				counted()
			}
			writeRolloutBytes(t, path, []byte(tc.body))
			scanFacts(t, s)
			if format() != tc.format {
				t.Fatal("restored source was not recognized")
			}
			counted()
			// The unchanged prefix of the same generation keeps its format.
			appendSource(t, path, `{"type":"future"}`)
			scanFacts(t, s)
			if format() != tc.format {
				t.Fatal("append lost the proved format")
			}
			counted()
		})
	}
}

func TestRecognitionAntigravityBlankPrefix(t *testing.T) {
	unknown := func(t *testing.T, err error, home string) {
		t.Helper()
		if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
			t.Fatalf("unknown transcript was accepted: %v", err)
		}
	}
	whole := newUsageProofLog(t, "\n{}\n")
	_, err := whole.s.Scan(t.Context())
	unknown(t, err, whole.s.Home)

	grown := newUsageProofLog(t, "\n")
	grown.scan(t)
	fixture.Log(t, grown.root, "cursor", platform.AntigravityPrimaryLog, "\n{}\n")
	_, err = grown.s.Scan(t.Context())
	unknown(t, err, grown.s.Home)
}

func TestRecognitionAntigravityUnknownPrefixColdParity(t *testing.T) {
	const unknown = "{}\n"
	native := fixture.Planner(1, 11, "")
	for _, tc := range []struct {
		name, prefix, tail, reason, coverage string
		append                               bool
		events                               int
		legacy                               bool
	}{
		{"append_blank_to_legacy_checkpoint", unknown, "\n", ingest.ReasonSourceFormatUnrecognized, "partial", true, 0, true},
		{"replace_with_blank_line", unknown, " \n", ingest.ReasonSourceFormatUnrecognized, "partial", false, 0, false},
		{"replace_with_whitespace_at_eof", unknown, "  ", ingest.ReasonSourceFormatUnrecognized, "partial", false, 0, false},
		{"unknown_followed_by_blank_prefix_line", unknown + "\n", " \n", ingest.ReasonSourceFormatUnrecognized, "partial", false, 0, false},
		{"remove_half_line", unknown, "", ingest.ReasonSourceFormatUnrecognized, "partial", false, 0, false},
		{"append_newline", unknown, "{\n", "source_unreadable", "partial", true, 0, false},
		{"append_newline_and_blank_line", unknown, "{\n\n", "source_unreadable", "partial", true, 0, false},
		{"append_to_unfinished_line", unknown, "{ ", "", "partial", true, 0, false},
		{"finish_as_unknown", unknown, "{}\n", ingest.ReasonSourceFormatUnrecognized, "partial", true, 0, false},
		{"finish_as_native", unknown, native, "", "complete", true, 1, false},
		{"blank_prefix_and_suffix", "\n", " \n", "", "complete", false, 0, false},
		{"native_prefix_and_torn_suffix", unknown + native, "{\n", "", "complete", true, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			grown := newUsageProofLog(t, tc.prefix+"{")
			grown.scan(t)
			if tc.legacy {
				// Older readers could checkpoint a complete unknown record.
				// Seed the same prefix proof and observation before appending.
				fixture.Log(t, grown.root, "cursor", platform.AntigravityPrimaryLog, tc.prefix)
				observation := grown.source(t)
				identityExec(t, grown.s, `UPDATE usage_source_files SET size=?, modified_at=?, changed_at=? WHERE path=?`,
					observation.Size, observation.ModifiedAt, observation.ChangedAt, grown.path)
			}
			seed := grown.checkpoint(t)
			if seed.cursor != int64(len(tc.prefix)) {
				t.Fatalf("initial checkpoint = %d, want %d", seed.cursor, len(tc.prefix))
			}
			if tc.append {
				fixture.Append(t, grown.path, strings.TrimPrefix(tc.tail, "{"))
			} else {
				fixture.Log(t, grown.root, "cursor", platform.AntigravityPrimaryLog, tc.prefix+tc.tail)
			}
			cold := identityService(t)
			cold.Home = grown.s.Home
			check := func(s *Service, stage string) {
				t.Helper()
				inv, err := s.Inventory(ctx)
				if err != nil || len(inv.Entries) != 1 || inv.Entries[0].Path != grown.path {
					t.Fatalf("%s inventory = %+v, %v", stage, inv.Entries, err)
				}
				acceptUsageCoverage(t, s, stage, inv)
				_, scanErr := s.ScanInventory(ctx, inv)
				issues := ingest.SourceIssues(scanErr, s.Home)
				if tc.reason == "" && scanErr != nil ||
					tc.reason != "" && (len(issues) != 1 || issues[0].Reason != tc.reason) {
					t.Errorf("%s issues = %v, want reason %q (scan error: %v)", stage, issues, tc.reason, scanErr)
				}
				cov, err := s.Store.ReadSourceCoverage(ctx)
				if err != nil {
					t.Fatal(err)
				}
				state := "partial"
				if cov.Committed == 1 {
					state = "complete"
				}
				if err := s.Store.FinishInventory(ctx, stage, state); err != nil {
					t.Fatal(err)
				}
				cov, err = s.Store.ReadSourceCoverage(ctx)
				if err != nil || cov.State != tc.coverage {
					t.Errorf("%s coverage = %q, want %q: %v", stage, cov.State, tc.coverage, err)
				}
				if events := identityCount(t, s, "SELECT count(*) FROM usage_events"); events != tc.events {
					t.Errorf("%s events = %d, want %d", stage, events, tc.events)
				}
			}
			check(grown.s, "incremental")
			check(cold, "cold")
			if tc.reason != "" {
				after := grown.checkpoint(t)
				if after.cursor != seed.cursor || after.hash != seed.hash || after.formatID != seed.formatID {
					t.Errorf("rejected source changed its cursor, prefix hash or format: cursor %d -> %d, format %q -> %q",
						seed.cursor, after.cursor, seed.formatID, after.formatID)
				}
			}
		})
	}
}

func TestRecognitionUsageNestedResponseItem(t *testing.T) {
	const line = `{"type":"response_item","session_id":"s","payload":{"item":{"type":"message","role":"user","content":"hello"}}}` + "\n"
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex/sessions/x.jsonl")
	writeRolloutBytes(t, path, []byte(line))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal("first scan", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteString(strings.Replace(line, "hello", "again", 1))
	if err := f.Close(); err != nil || werr != nil {
		t.Fatal(werr, err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal("append", err)
	}
	if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
		t.Fatal("rebuild", warnings, err)
	}
}

// Until a rewrite shows what it is, the tool calls and signals of the last
// recognized generation stay beside its checkpoint.
func TestRecognitionUndecidedRewriteKeepsToolsAndSignals(t *testing.T) {
	claude := func(session, prompt string) string {
		return claudeUser(session, "2026-08-27T00:00:00Z", prompt) + "\n" +
			claudeAssistant(session, "m-"+session, "2026-08-27T00:00:05Z", claudeBash("t-"+session, "go test ./...")) + "\n"
	}
	codex := func(session, prompt string) string {
		return `{"type":"session_meta","timestamp":"2026-08-27T00:00:00Z","payload":{"id":"` + session + `"}}` + "\n" +
			`{"type":"turn_context","timestamp":"2026-08-27T00:00:00Z","payload":{"turn_id":"t-` + session + `","model":"gpt-5"}}` + "\n" +
			`{"type":"response_item","timestamp":"2026-08-27T00:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"` + prompt + `"}]}}` + "\n" +
			codexPatch("c-"+session, "2026-08-27T00:00:01Z", "/tmp/"+session+".go") + "\n"
	}
	for _, tc := range []struct {
		name, path string
		body       func(string, string) string
	}{
		{"claude", ".claude/projects/p/x.jsonl", claude},
		{"codex", ".codex/sessions/x.jsonl", codex},
		{"decompressed", ".codex/sessions/x.jsonl", codex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			ctx := t.Context()
			path := filepath.Join(s.Home, tc.path)
			rows := func() string {
				t.Helper()
				return fmt.Sprint(tableRows(t, s, "SELECT * FROM usage_tool_calls ORDER BY 1"), tableRows(t, s, "SELECT * FROM usage_work_signals ORDER BY 1,2,3"),
					tableRows(t, s, "SELECT event_key,input_tokens FROM usage_events ORDER BY 1"))
			}
			prior, next := tc.body("prior", "fix the crash"), tc.body("next", "look at it")
			if tc.name == "decompressed" {
				writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(prior), nil))
				scanFacts(t, s)
				if err := os.Remove(path + ".zst"); err != nil {
					t.Fatal(err)
				}
			} else {
				writeRolloutBytes(t, path, []byte(prior))
				scanFacts(t, s)
			}
			seed := rows()
			if identityCount(t, s, "SELECT count(*) FROM usage_tool_calls") != 1 || identityCount(t, s, "SELECT count(*) FROM usage_work_signals") == 0 {
				t.Fatal("seed", seed)
			}
			const lead = `{"type":"future"}` + "\n"
			for _, tail := range []string{lead + `{"ty`, next[:20]} {
				writeRolloutBytes(t, path, []byte(tail))
				for _, step := range []string{"scan", "again", "rebuild", "after rebuild"} {
					if step == "rebuild" {
						if _, _, err := s.Rebuild(ctx); err != nil {
							t.Fatal(err)
						}
					} else {
						scanFacts(t, s)
					}
					if got := rows(); got != seed {
						t.Fatalf("%s of %q left\n%s\nwant\n%s", step, tail, got, seed)
					}
				}
			}
			// An unknown generation is refused and keeps them as well.
			writeRolloutBytes(t, path, []byte(lead+lead))
			if _, err := s.Scan(ctx); len(ingest.SourceIssues(err, s.Home)) != 1 || rows() != seed {
				t.Fatal("unknown generation", err, rows())
			}
			writeRolloutBytes(t, path, []byte(lead+next))
			scanFacts(t, s)
			for _, table := range []string{"usage_tool_calls", "usage_work_signals"} {
				if identityCount(t, s, "SELECT count(*) FROM "+table+" WHERE session_id='prior'") != 0 ||
					identityCount(t, s, "SELECT count(*) FROM "+table+" WHERE session_id='next'") == 0 {
					t.Fatalf("%s was not replaced: %s", table, rows())
				}
			}
		})
	}
}

func TestRecognitionCompressedToBlankPlain(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "restore")
	meta := treeMeta(t, treeParent, treeParent, nil)
	event := treeUsage(t, treeParent, treeParent, "turn", "turn", "first", "gpt-5.4", treeTokens(900, 90, 9), nil)
	writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(meta+"\n"+event+"\n"), nil))
	scan := func() usageCheckpoint {
		t.Helper()
		scanFacts(t, s)
		if rows := treeInputs(treeLedger(t, s)); len(rows) != 1 || rows[0] != 900 {
			t.Fatalf("counted inputs = %v", rows)
		}
		c, err := loadUsageCheckpoint(t.Context(), s.Store.DB, path)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	seed := scan()
	if seed.formatID == "" || !ingest.CompressedIdentity(seed.identity) {
		t.Fatal("expected recognized compressed checkpoint")
	}
	if err := os.Remove(path + ".zst"); err != nil {
		t.Fatal(err)
	}
	blank := []byte("\n   ")
	writeRolloutBytes(t, path, blank)
	c := scan()
	digest, err := ingest.ExtendPrefixFromSuffix(0, "", nil, blank)
	if err != nil {
		t.Fatal(err)
	}
	if c.cursor != int64(len(blank)) || c.size != c.cursor || c.formatID != "" || c.hash != ingest.PackPrefix(hash(blank), digest, false) {
		t.Fatalf("blank cursor %d of %d, format %q, proof %q", c.cursor, c.size, c.formatID, c.hash)
	}
	appendSource(t, path, meta)
	if c := scan(); c.formatID != seed.formatID || c.cursor != int64(len(blank)+len(meta)+1) {
		t.Fatalf("append cursor %d, format %q", c.cursor, c.formatID)
	}
}

// The same stable bytes get the same verdict from an increment and from a new
// index. A complete unknown prefix stays unknown when the unfinished record
// behind it ends without telling more: a client that reopens the file only
// adds the missing newline, which leaves a damaged line.
func TestRecognitionUsageUnknownPrefixIsNotSwallowed(t *testing.T) {
	const prefix, half = `{"type":"future_v2"}` + "\n", `{"type":"half`
	for client, tc := range map[string]struct{ path, record, format string }{
		"claude": {".claude/projects/p/x.jsonl", claudeUsageLine, ingest.FormatClaudeProjectJSONL},
		"codex":  {".codex/sessions/x.jsonl", rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "prompt"), ingest.FormatCodexRollout},
	} {
		for change, tail := range map[string]string{
			"newline appended": half + "\n", "blank line appended": half + "\n\n", "tail became blank": strings.Repeat(" ", len(half)) + "\n", "tail removed": "",
		} {
			t.Run(client+"/"+change, func(t *testing.T) {
				ctx := t.Context()
				unknown := func(s *Service, stage string) {
					t.Helper()
					_, err := s.Scan(ctx)
					if issues := ingest.SourceIssues(err, s.Home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
						t.Errorf("%s accepted unknown content: %v", stage, err)
					}
				}
				s := identityService(t)
				path := filepath.Join(s.Home, tc.path)
				writeRolloutBytes(t, path, []byte(prefix+half))
				scanFacts(t, s)
				seed, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
				if err != nil || seed.cursor != int64(len(prefix)) || seed.formatID != "" {
					t.Fatal("seed", seed.cursor, seed.formatID, err)
				}
				if added, ok := strings.CutPrefix(tail, half); ok {
					appendRawOnly(t, path, added)
				} else {
					writeRolloutBytes(t, path, []byte(prefix+tail))
				}
				unknown(s, "increment")
				if after, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || after != seed {
					t.Errorf("refused content moved the checkpoint to %d, %v", after.cursor, err)
				}
				unknown(s, "second increment")
				cold := identityService(t)
				writeRolloutBytes(t, filepath.Join(cold.Home, tc.path), []byte(prefix+tail))
				unknown(cold, "new index")
				// A record that names the format settles both alike.
				for _, s := range []*Service{s, cold} {
					path := filepath.Join(s.Home, tc.path)
					appendRawOnly(t, path, tc.record)
					scanFacts(t, s)
					c, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
					if err != nil || c.formatID != tc.format || c.cursor != int64(len(prefix+tail+tc.record)) ||
						identityCount(t, s, "SELECT coalesce(sum(input_tokens),0) FROM usage_events") != 10 {
						t.Errorf("recognized append: cursor %d, format %q, %v", c.cursor, c.formatID, err)
					}
				}
			})
		}
	}
}

// A checkpoint from before formats were recorded learns its format from the
// prefix when the append itself says nothing.
func TestRecognitionUsageLegacyCheckpointBlankAppend(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude/projects/p/x.jsonl")
	writeRolloutBytes(t, path, []byte(claudeUsageLine))
	scanFacts(t, s)
	identityExec(t, s, "UPDATE usage_source_files SET format_id=''")
	appendRawOnly(t, path, "\n")
	scanFacts(t, s)
	if n := identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE cursor=size AND format_id=?", ingest.FormatClaudeProjectJSONL); n != 1 {
		t.Fatal("the recognized prefix was not kept")
	}
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 10 {
		t.Fatalf("counted %d", n)
	}
}

func appendRawOnly(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteString(text)
	if err := f.Close(); err != nil || werr != nil {
		t.Fatal(werr, err)
	}
}
