package session

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFactProjectionValueAndDepthBounds(t *testing.T) {
	for _, n := range []int{4096, 4097} {
		p := &repairProjection{}
		p.feed([]byte(fmt.Sprintf(`{"cwd":%q,"type":"user"}`, strings.Repeat("a", n))))
		got := p.record()
		if got == nil || (len(str(got["cwd"])) == n) != (n == 4096) || str(got["type"]) != "user" {
			t.Fatalf("incorrect field bounds at %d bytes", n)
		}
	}
	for _, n := range []int{10000, 10001} {
		p := &repairProjection{}
		p.feed([]byte(`{"unknown":` + strings.Repeat("[", n-1) + "0" + strings.Repeat("]", n-1) + "}"))
		if (p.record() != nil) != (n == 10000) {
			t.Fatalf("incorrect nesting limit at depth %d", n)
		}
	}
}

func TestFactProjectionIsolatesArraysAndNestedObjects(t *testing.T) {
	for _, line := range []string{
		`{"payload":[{"cwd":"/wrong"}],"cwd":"/real"}`,
		`{"payload":{"data":{"cwd":"/wrong"}},"unknown":{"timestamp":"1999-01-01T00:00:00Z"},"cwd":"/real"}`,
		`{"payload.cwd":"/wrong","cwd":"/real"}`,
	} {
		p := &repairProjection{}
		p.feed([]byte(line))
		record := p.record()
		if str(record["cwd"]) != "/real" || record["payload"] != nil || record["timestamp"] != nil {
			t.Fatalf("unrelated object leaked into the projection: %+v", record)
		}
	}
}

func TestFactProjectionUsesLastKeyAndRecognizesCommandMarkers(t *testing.T) {
	p := &repairProjection{}
	p.feed([]byte(`{"payload":{"id":"obsolete","cwd":"/obsolete"},"payload":{"cwd":"/actual"},"type":"user","entrypoint":"sdk-cli","message":{"content":"  <local-command-stdout>secret value"}}`))
	record := p.record()
	payload, _ := record["payload"].(map[string]any)
	message, _ := record["message"].(map[string]any)
	if str(payload["id"]) != "" || str(payload["cwd"]) != "/actual" ||
		claudeFacts("user", record)&FactLocalCommand == 0 || str(message["content"]) != "<local-command-stdout>" {
		t.Fatalf("duplicate key or command marker mishandled: %+v", record)
	}
}

func TestFactProjectionContinuesPastAnEscapedKeyBeforeCheckpoint(t *testing.T) {
	repairLimits(t, 64<<10, 1<<10, -time.Second)
	// The first read ends inside a JSON escape in the timestamp key.
	prefix := `{"type":"user","sessionId":"fixture","pad":"`
	escape := `","t\u00`
	line := prefix + strings.Repeat("x", int(repairHead)-len(prefix)-len(escape)) + escape +
		`69mestamp":"2026-11-20T08:00:00Z"}` + "\n"
	row := &FactRepair{Client: "claude"}
	s := repairSource{client: "claude", rows: map[string]*FactRepair{"fixture": row}}
	_, err := s.read(context.Background(), time.Now().Add(-time.Second), bytes.NewReader([]byte(line)), nil, 0, true)
	if err != nil || row.partialFacts.FirstAt != "2026-11-20T08:00:00Z" || s.offset != int64(len(line)) {
		t.Fatalf("partial key was checkpointed at %d: %q (%v)", s.offset, row.partialFacts.FirstAt, err)
	}
}
