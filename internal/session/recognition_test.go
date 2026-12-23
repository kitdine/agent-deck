package session

import (
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionRecognitionCoverage(t *testing.T) {
	ctx := t.Context()
	for name, body := range map[string]string{"zero": "", "whitespace": " \t\r\n  ", "partial": "{\"type\":"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			index := openRolloutIndex(t)
			path := filepath.Join(home, ".codex/sessions/x.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"initial", "unchanged"} {
				sources, err := ingest.Discover(home)
				if err != nil || len(sources) != 1 {
					t.Fatal(err)
				}
				var epoch int64
				if err = index.DB.QueryRow("SELECT epoch FROM session_index_generation WHERE singleton=1").Scan(&epoch); err != nil {
					t.Fatal(err)
				}
				if err = index.AcceptInventory(ctx, id, epoch, []store.InventorySource{{Path: path, Identity: sources[0].Identity, End: sources[0].Size}}, time.Now()); err != nil {
					t.Fatal(err)
				}
				if _, err = ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, CoverageInventoryID: id}); err != nil {
					t.Fatal(err)
				}
				cov, err := index.ReadSourceCoverage(ctx)
				if err != nil || (cov.Committed == 1) != (name != "partial") {
					t.Fatalf("%s %+v %v", id, cov, err)
				}
			}
			if name == "partial" {
				return
			}
			if err := os.WriteFile(path, []byte(body+promptRollout("grown", "laterprompt")), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Scan(ctx, index.DB, home); err != nil || len(indexedPrompts(t, index.DB, "laterprompt")) != 1 {
				t.Fatal("growth", err)
			}
		})
	}
}

func TestSessionUnrecognizedRetainsDocuments(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	index := openRolloutIndex(t)
	path := filepath.Join(home, ".codex/sessions/x.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	options := ScanOptions{Failures: ingest.NewFailureCache(nil)}
	write(promptRollout("prior", "priorprompt"))
	if _, err := ScanWithOptions(ctx, index.DB, home, options); err != nil {
		t.Fatal(err)
	}
	before, found, err := loadSource(ctx, index.DB, path)
	if err != nil || !found {
		t.Fatal(err)
	}
	write("{}\n")
	for _, scan := range []func() (ScanResult, error){
		func() (ScanResult, error) { return ScanWithOptions(ctx, index.DB, home, options) },
		func() (ScanResult, error) { return RebuildWithOptions(ctx, index.DB, home, options) },
	} {
		_, err := scan()
		issues := ingest.SourceIssues(err, home)
		if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
			t.Fatal(issues, err)
		}
		after, found, err := loadSource(ctx, index.DB, path)
		if err != nil || !found || after.cursor != before.cursor || after.prefixHash != before.prefixHash || len(indexedPrompts(t, index.DB, "priorprompt")) != 1 {
			t.Fatal("lost prior session", err)
		}
	}
	write(promptRollout("next", "nextprompt"))
	if _, err := ScanWithOptions(ctx, index.DB, home, options); err != nil || len(indexedPrompts(t, index.DB, "nextprompt")) != 1 {
		t.Fatal(err)
	}
}

func TestSessionRecognitionUnrecognizedCompressedAndPlain(t *testing.T) {
	ctx := t.Context()
	for _, compressed := range []bool{false, true} {
		home := t.TempDir()
		index := openRolloutIndex(t)
		path := filepath.Join(home, ".codex/sessions/x.jsonl")
		if compressed {
			writeSessionRollout(t, path+".zst", "{}\n")
		} else {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		cache := ingest.NewFailureCache(nil)
		for range 2 {
			_, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{Failures: cache})
			issues := ingest.SourceIssues(err, home)
			if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
				t.Fatal(compressed, issues, err)
			}
			var n int
			if err := index.DB.QueryRow("SELECT count(*) FROM session_sources").Scan(&n); err != nil || n != 0 {
				t.Fatalf("published %d sources: %v", n, err)
			}
		}
	}
}

func TestRecognitionSessionMetadataAppend(t *testing.T) {
	for _, tc := range []struct{ name, path, body, suffix, format string }{
		{"claude", ".claude/projects/p/x.jsonl", `{"type":"user","sessionId":"s1","message":{"role":"user","content":"first"}}` + "\n", `{"type":"last-prompt","lastPrompt":"hi"}` + "\n" + `{"type":"cost-state","sessionId":"s1"}` + "\n", ingest.FormatClaudeProjectJSONL},
		{"codex", ".codex/sessions/x.jsonl", promptRollout("s1", "first"), `{"type":"event_msg","payload":{"type":"item_completed"}}` + "\n", ingest.FormatCodexRollout},
	} {
		for _, mode := range []string{"legacy", "identified", "blank"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				home := t.TempDir()
				ctx := t.Context()
				index := openRolloutIndex(t)
				path := filepath.Join(home, tc.path)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				body := tc.body
				if mode == "blank" {
					body = " \n\t "
				}
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := Scan(ctx, index.DB, home); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" {
					if _, err := index.DB.Exec("UPDATE session_sources SET parser_context=json_remove(parser_context,'$.format_id')"); err != nil {
						t.Fatal(err)
					}
				}
				f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString(tc.suffix); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
				_, err = Scan(ctx, index.DB, home)
				if mode == "blank" {
					issues := ingest.SourceIssues(err, home)
					if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
						t.Fatal("blank prefix accepted", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				state, found, err := loadSource(ctx, index.DB, path)
				if err != nil || !found || state.cursor != int64(len(body+tc.suffix)) || sessionFormat(state.parserContext) != tc.format {
					t.Fatal("format or cursor", err)
				}
			})
		}
	}
}

func TestSessionUnrecognizedNativeCache(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	ctx := t.Context()
	before, found, err := loadSource(ctx, f.index.DB, f.path)
	if err != nil || !found {
		t.Fatal("seed", err)
	}
	if err := os.WriteFile(f.path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"reject", "cached", "rebuild"} {
		t.Run(phase, func(t *testing.T) {
			src := f.source(t)
			options := f.options
			var metrics ingest.Metrics
			options.Coordinator = ingest.NewCoordinator([]ingest.Source{src}, ingest.Options{Metrics: &metrics})
			defer options.Coordinator.Close()
			scan := ScanWithOptions
			if phase == "rebuild" {
				scan = RebuildWithOptions
			}
			_, err := scan(ctx, f.index.DB, f.home, options)
			issues := ingest.SourceIssues(err, f.home)
			if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
				t.Fatal(issues, err)
			}
			var read int64
			for _, n := range metrics.Counts() {
				if n.Key == "read_bytes" {
					read = n.Value
				}
			}
			if (phase == "reject") != (read > 0) {
				t.Fatalf("read %d bytes", read)
			}
			after, found, err := loadSource(ctx, f.index.DB, f.path)
			if err != nil || !found || after.cursor != before.cursor || after.prefixHash != before.prefixHash || options.Failures.KnownFor(src, ingest.DomainSession) == nil {
				t.Fatal("changed checkpoint or lost failure", err)
			}
			f.search(t, "Alpha", 1)
		})
	}
}

func TestRecognitionSessionUnknownThenPartial(t *testing.T) {
	const prefix = `{"type":"future"}` + "\n"
	for _, tc := range []struct{ client, path, record, format string }{
		{"codex", ".codex/sessions/tail.jsonl", `{"type":"visible_user_prompt","session_id":"tail","payload":{"text":"tailprompt"}}` + "\n", ingest.FormatCodexRollout},
		{"claude", ".claude/projects/p/tail.jsonl", `{"type":"user","sessionId":"tail","message":{"role":"user","content":"tailprompt"}}` + "\n", ingest.FormatClaudeProjectJSONL},
	} {
		t.Run(tc.client, func(t *testing.T) {
			ctx, home := t.Context(), t.TempDir()
			index := openRolloutIndex(t)
			path := filepath.Join(home, tc.path)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			split := len(tc.record) / 2
			if err := os.WriteFile(path, []byte(prefix+tc.record[:split]), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Scan(ctx, index.DB, home); err != nil {
				t.Fatal("unfinished source", err)
			}
			prior, found, err := loadSource(ctx, index.DB, path)
			if err != nil || !found || string(prior.partial) != tc.record[:split] || sessionFormat(prior.parserContext) != "" || len(indexedPrompts(t, index.DB, "tailprompt")) != 0 {
				t.Fatal("consumed unfinished record", err)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, writeErr := f.WriteString(tc.record[split:])
			if err := f.Close(); err != nil || writeErr != nil {
				t.Fatal(writeErr, err)
			}
			if _, err = Scan(ctx, index.DB, home); err != nil {
				t.Fatal("completed source", err)
			}
			after, found, err := loadSource(ctx, index.DB, path)
			if err != nil || !found || sessionFormat(after.parserContext) != tc.format || after.cursor != int64(len(prefix+tc.record)) || len(after.partial) != 0 || len(indexedPrompts(t, index.DB, "tailprompt")) != 1 {
				t.Fatal("completed record not indexed exactly once", err)
			}
		})
	}
}
