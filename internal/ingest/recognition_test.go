package ingest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRecognitionStructures(t *testing.T) {
	for _, tc := range []struct{ id, valid, invalid string }{
		{FormatCodexRollout, `{"type":"response_item","payload":{"type":"message"}}`, `{"type":"event_msg","payload":{"type":"unrelated"}}`},
		{FormatCodexRollout, `{"type":"response_item","session_id":"s","payload":{"item":{"type":"message"}}}`, `{"type":"response_item","session_id":"s","payload":{"item":{"type":"unrelated"}}}`},
		{FormatCodexRollout, `{"type":"session_meta","payload":{"id":"x"}}`, `{"type":"session_meta","payload":{"id":5}}`},
		{FormatCodexRollout, `{"type":"session_meta","payload":{"session_id":"x"}}`, `{"type":"event_msg","payload":"old"}`},
		{FormatClaudeProjectJSONL, `{"type":"assistant","message":{"usage":{"input_tokens":1}}}`, `{"type":"assistant","message":{"usage":"old"}}`},
		{FormatClaudeProjectJSONL, `{"type":"custom-title","customTitle":"ok"}`, `{"type":"custom-title","title":"other"}`},
		{FormatClaudeModelCalls, `{"type":"attachment","attachment":{"type":"model_call","source":"other"}}`, `{"type":"attachment","attachment":{"type":"file"}}`},
		{FormatAntigravityTranscript, `{"type":"PLANNER_RESPONSE","step_index":1}`, `{"type":"UNKNOWN"}`},
	} {
		f, _ := DefaultRegistry().Format(tc.id)
		evidence := func(line string) StructuralEvidence {
			var v map[string]any
			if err := json.Unmarshal([]byte(line), &v); err != nil {
				t.Fatal(err)
			}
			return StructuralEvidence{Value: v, Complete: true, NativeRecord: tc.id == FormatAntigravityTranscript && antigravityRecord([]byte(line), 0).Kind != ""}
		}
		e := evidence(tc.invalid)
		if f.Recognize(e) != Undecided {
			t.Fatal(tc.id, "premature verdict")
		}
		e.EOF = true
		e.Pending = true
		if f.Recognize(e) != Undecided {
			t.Fatal(tc.id, "unfinished")
		}
		e.Pending = false
		if f.Recognize(e) != Unrecognized || f.Recognize(evidence(tc.valid)) != Recognized || f.Recognize(StructuralEvidence{EOF: true}) != Empty {
			t.Fatal(tc)
		}
	}
}

// Discovery tells a file of model calls from a transcript. Neither is accepted
// as the other, and a failure of one kind outlives a change of the other.
func TestRecognitionKeepsSourceKindsApart(t *testing.T) {
	transcript, record := Source{Client: "claude", Path: "s.jsonl"}, Source{Client: "claude", Path: "s.jsonl.record", Format: FormatClaudeModelCalls}
	message := map[string]any{"type": "assistant", "message": map[string]any{"usage": map[string]any{"input_tokens": 1.0}}}
	call := map[string]any{"type": "attachment", "attachment": map[string]any{"type": "model_call"}}
	for _, tc := range []struct {
		src   Source
		value map[string]any
		want  string
	}{{transcript, message, FormatClaudeProjectJSONL}, {transcript, call, ""}, {record, call, FormatClaudeModelCalls}, {record, message, ""}} {
		r := NewSourceRecognition(tc.src, DomainUsage)
		r.Observe(tc.value)
		if format, err := r.Finish(tc.src, false, nil); format != tc.want || (err == nil) != (tc.want != "") {
			t.Fatalf("%s holding %v = %q, %v", tc.src.Path, tc.value["type"], format, err)
		}
	}
	if DefaultRegistry().recognitionKey(transcript, DomainUsage) == DefaultRegistry().recognitionKey(record, DomainUsage) {
		t.Fatal("two kinds share one verdict")
	}
}

func TestUnrecognizedCacheCandidates(t *testing.T) {
	src := Source{Client: "codex", Path: "x"}
	r := NewRecognition(src.Client, DomainUsage)
	r.Observe(map[string]any{})
	_, err := r.Finish(src, false, nil)
	c := NewFailureCache(nil)
	c.Remember(src, err, "", true)
	if c.KnownFor(src, DomainUsage) == nil || c.KnownFor(src, DomainSession) != nil || c.NeedsRetry() {
		t.Fatal("domain or retry")
	}
	old := defaultRegistry
	defer func() { defaultRegistry = old }()
	for _, change := range []string{"revision", "recognizer", "new", "priority"} {
		fs := old.Formats()
		extra := cloneFormat(fs[0])
		extra.ID = "additional"
		switch change {
		case "revision":
			rev := fs[0].Revisions[DomainUsage]
			rev.Current++
			fs[0].Revisions[DomainUsage] = rev
		case "recognizer":
			fs[0].RecognizerVersion++
		case "new":
			fs = append(fs, extra)
		case "priority":
			fs = append([]Format{extra}, fs...)
		}
		defaultRegistry = MustRegistry(fs...)
		if c.KnownFor(src, DomainUsage) != nil {
			t.Fatal(change, "did not invalidate cached verdict")
		}
	}
}

func TestRecognitionUnknownBeforePartial(t *testing.T) {
	src := Source{Client: "codex", Path: "pending.jsonl"}
	for _, domain := range []Domain{DomainUsage, DomainSession} {
		r := NewRecognition(src.Client, domain)
		r.Observe(map[string]any{"type": "unknown"})
		if id, err := r.Finish(src, false, []byte(`{"type":"session_me`)); err != nil || id != "" {
			t.Fatal(domain, id, err)
		}
		if _, err := r.Finish(src, false, []byte(" \r\t")); err == nil {
			t.Fatal("missing final refusal")
		}
	}
}

// A suffix without a verdict of its own takes the one of the whole source,
// unless its prefix is recognized or its last record is unfinished.
func TestRecognitionFinishAppendRereadsUndecidedPrefix(t *testing.T) {
	const unknown, known = `{"type":"future"}` + "\n", `{"type":"session_meta","payload":{"id":"x"}}` + "\n"
	for _, tc := range []struct {
		name, prefix, suffix, tail, prior, want string
		refused                                 bool
	}{
		{name: "damaged line", prefix: unknown, suffix: "{\"ty\n", refused: true},
		{name: "blank line", prefix: unknown, suffix: " \n", refused: true},
		{name: "blank tail", prefix: unknown, suffix: "  ", tail: "  ", refused: true},
		{name: "nothing", prefix: unknown, refused: true},
		{name: "unfinished", prefix: unknown, suffix: `{"ty`, tail: `{"ty`},
		// A source still being written is not read again as a whole.
		{name: "unfinished after a recognized record", prefix: known, suffix: `{"ty`, tail: `{"ty`},
		{name: "blank source", prefix: "\n", suffix: "\n"},
		{name: "recognized before formats were kept", prefix: known, suffix: "\n", want: FormatCodexRollout},
		{name: "recognized", prefix: known, suffix: "{\"ty\n", prior: FormatCodexRollout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.jsonl")
			if err := os.WriteFile(path, []byte(tc.prefix+tc.suffix), 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, domain := range []Domain{DomainUsage, DomainSession} {
				id, err := NewRecognition("codex", domain).FinishAppend(t.Context(), ObserveSource("codex", path, 0, info), int64(len(tc.prefix)), tc.prior, []byte(tc.tail))
				if refused := err != nil; refused != tc.refused || id != tc.want {
					t.Errorf("%s: format %q, %v", domain, id, err)
				}
			}
		})
	}
}

func TestRecognitionCacheKeyFields(t *testing.T) {
	fs := DefaultRegistry().Formats()
	a, b := fs[0], cloneFormat(fs[0])
	b.ID = "other"
	key := func(first, second Format) string {
		return MustRegistry(first, second).recognitionKey(Source{Client: "codex"}, DomainUsage)
	}
	want := key(a, b)
	t.Run("priority", func(t *testing.T) {
		if key(b, a) == want {
			t.Fatal("priority missing")
		}
	})
	t.Run("id", func(t *testing.T) {
		renamed := cloneFormat(b)
		renamed.ID = "renamed"
		if key(a, renamed) == want {
			t.Fatal("format ID missing")
		}
	})
}

func TestRecognitionPreRepairCacheExpires(t *testing.T) {
	for _, client := range []string{"codex", "claude"} {
		for _, domain := range []Domain{DomainUsage, DomainSession} {
			src := Source{Client: client, Path: "x.jsonl"}
			old := DefaultRegistry().Formats()
			for i := range old {
				old[i].RecognizerVersion = 1
				if old[i].ID == FormatCodexRollout {
					old[i].RecognizerVersion = 2
				}
			}
			key := failureGeneration(src) + "\x00" + MustRegistry(old...).recognitionKey(src, domain)
			cache := NewFailureCache(map[string]FailedGeneration{src.Path: {Generation: key, Issue: SourceIssue{Reason: ReasonSourceFormatUnrecognized}, Domain: domain}})
			if cache.KnownFor(src, domain) != nil {
				t.Fatal(client, domain, "old failure blocked recovery")
			}
		}
	}
}
