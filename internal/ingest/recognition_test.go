package ingest

import (
	"encoding/json"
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

func TestRecognitionCacheKeyFields(t *testing.T) {
	fs := DefaultRegistry().Formats()
	a, b := fs[0], cloneFormat(fs[0])
	b.ID = "other"
	key := func(first, second Format) string {
		return MustRegistry(first, second).recognitionKey("codex", DomainUsage)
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
			key := failureGeneration(src) + "\x00" + MustRegistry(old...).recognitionKey(client, domain)
			cache := NewFailureCache(map[string]FailedGeneration{src.Path: {Generation: key, Issue: SourceIssue{Reason: ReasonSourceFormatUnrecognized}, Domain: domain}})
			if cache.KnownFor(src, domain) != nil {
				t.Fatal(client, domain, "old failure blocked recovery")
			}
		}
	}
}
