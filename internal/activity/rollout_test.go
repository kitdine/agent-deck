package activity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestRolloutActivitySummaryAndPageReadCompressedLogicalPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.jsonl")
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	body := `{"type":"session_meta","payload":{"id":"fixture"}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}
{"type":"response_item","timestamp":"2026-10-01T00:00:01Z","payload":{"type":"function_call","name":"shell_command","call_id":"fixture-call","arguments":"{}"}}
{"type":"response_item","timestamp":"2026-10-01T00:00:02Z","payload":{"type":"function_call_output","call_id":"fixture-call","output":"synthetic"}}
`
	if err := os.WriteFile(path+".zst", encoder.EncodeAll([]byte(body), nil), 0600); err != nil {
		t.Fatal(err)
	}
	details, err := ReadDetails(path, "codex", "fixture")
	if err != nil || len(details) != 1 || details[0].Status != "completed" {
		t.Fatalf("compressed activity detail: %+v %v", details, err)
	}
	page, err := ReadDetailsPage(path, "codex", "fixture", 1, 10, false)
	if err != nil || page.Summary.Completed != 1 {
		t.Fatalf("compressed activity page: %+v %v", page, err)
	}
}
