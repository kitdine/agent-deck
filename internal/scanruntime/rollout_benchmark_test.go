package scanruntime

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/sys/unix"
)

// TestCompressedRolloutScale is opt-in. The fixture has the size and mix of a
// local compressed history and exercises both domains and serving publication.
func TestCompressedRolloutScale(t *testing.T) {
	home := os.Getenv("AGENTDECK_SYNTHETIC_ROLLOUT_HOME")
	if home == "" {
		t.Skip("set AGENTDECK_SYNTHETIC_ROLLOUT_HOME to an isolated fixture directory")
	}
	if os.Getenv("AGENTDECK_SYNTHETIC_ROLLOUT_GENERATE") == "1" {
		generateRolloutScale(t, home)
		return
	}
	ctx := context.Background()
	state, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	prior := ""
	for pass := 1; pass <= 2; pass++ {
		start := time.Now()
		r := newRound(home)
		r.serving = true
		r.execute(ctx, state, false)
		result, err := r.wait(ctx, ScopeBoth)
		if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" ||
			len(result.Usage.Issues)+len(result.Session.Issues) != 0 || r.publication == nil {
			t.Fatalf("pass=%d result=%+v error=%v", pass, result, err)
		}
		var rss unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &rss); err != nil {
			t.Fatal(err)
		}
		usage := r.publication.Header.UsageCoverage
		sessions := r.publication.Header.SessionCoverage
		if usage.Committed != 1700 || sessions.Committed != 1700 || r.publication.Header.PublicationID == prior {
			t.Fatalf("pass=%d inventory=%+v/%+v publication=%+v", pass, usage, sessions, r.publication.Header)
		}
		core, err := store.OpenReadOnly(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		var events int
		err = core.DB.QueryRowContext(ctx, `SELECT count(*) FROM usage_events`).Scan(&events)
		_ = core.Close()
		if err != nil || events <= 1700 {
			t.Fatalf("events=%d error=%v", events, err)
		}
		if pass == 2 && result.Usage.Changes["imported"]+result.Session.Scan.Documents != 0 {
			t.Fatalf("second scan reimported history: %+v", result)
		}
		prior = r.publication.Header.PublicationID
		t.Logf("pass=%d wall=%s peak_rss=%d bytes events=%d coverage=%d/%d", pass, time.Since(start), rss.Maxrss, events, usage.Committed, sessions.Committed)
	}
}

func generateRolloutScale(t *testing.T, home string) {
	t.Helper()
	random := rand.New(rand.NewSource(862))
	words := make([]string, 6000)
	for i := range words {
		word := make([]byte, 4+random.Intn(7))
		for j := range word {
			word[j] = byte('a' + random.Intn(26))
		}
		words[i] = string(word)
	}
	text := func(n int) string {
		var b strings.Builder
		for b.Len() < n {
			b.WriteString(words[int(random.ExpFloat64()*900)%len(words)])
			b.WriteByte(' ')
		}
		return b.String()
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	const files = 1700
	const targetCompressed = int64(1_000_000_000)
	var compressed, decoded int64
	for i := 0; i < files; i++ {
		id := fmt.Sprintf("019a1234-abcd-7000-8000-%012d", i+1)
		at := time.Date(2026, 10, 1+i%28, 0, 0, 0, 0, time.UTC)
		path := filepath.Join(home, ".codex", "archived_sessions", "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+id+".jsonl.zst")
		if i < 8 {
			at = time.Now()
			path = filepath.Join(home, ".codex", "sessions", at.Format("2006/01/02"), "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+id+".jsonl.zst")
		}
		var body strings.Builder
		fmt.Fprintf(&body, "{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":\"/fixture\"}}\n", id)
		// Each response contains long tool output plus genuine bounded visible
		// conversation and token records. Tune decoded size to the target corpus.
		goal := float64(targetCompressed/files) * 3
		if compressed != 0 {
			goal = float64(max(int64(1), (targetCompressed-compressed)/int64(files-i))) * float64(decoded) / float64(compressed)
		}
		goal *= 0.65 + random.Float64()*0.7
		for turn := 0; body.Len() < min(5<<20, int(goal)); turn++ {
			stamp := at.Add(time.Duration(turn) * time.Second).UTC().Format(time.RFC3339Nano)
			fmt.Fprintf(&body, "{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"t-%d\",\"model\":\"gpt-5\"}}\n", turn)
			fmt.Fprintf(&body, "{\"type\":\"response_item\",\"timestamp\":%q,\"payload\":{\"type\":\"message\",\"role\":\"user\",\"content\":[{\"type\":\"input_text\",\"text\":%q}]}}\n", stamp, text(250))
			fmt.Fprintf(&body, "{\"type\":\"response_item\",\"timestamp\":%q,\"payload\":{\"type\":\"function_call\",\"name\":\"shell_command\",\"call_id\":\"c-%d\",\"arguments\":\"{}\"}}\n", stamp, turn)
			fmt.Fprintf(&body, "{\"type\":\"response_item\",\"timestamp\":%q,\"payload\":{\"type\":\"function_call_output\",\"call_id\":\"c-%d\",\"output\":%q}}\n", stamp, turn, text(22_000+random.Intn(25_000)))
			fmt.Fprintf(&body, "{\"type\":\"event_msg\",\"timestamp\":%q,\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":%d,\"output_tokens\":32}}}}\n", stamp, 500+random.Intn(3500))
		}
		frame := encoder.EncodeAll([]byte(body.String()), nil)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, frame, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		compressed += int64(len(frame))
		decoded += int64(body.Len())
	}
	t.Logf("files=%d compressed=%d decoded=%d", files, compressed, decoded)
	if compressed < 900_000_000 || compressed > 1_100_000_000 {
		t.Fatal("fixture is outside the intended compressed size range")
	}
}
