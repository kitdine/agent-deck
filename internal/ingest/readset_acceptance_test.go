//go:build agentdeck_acceptance

package ingest

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/readset"
)

func TestAcceptanceReadsetRollout(t *testing.T) {
	for _, bad := range []bool{true, false} {
		name, body := "rejected", "{}\n{\"type\":\"example\"}\n{}\n"
		prior := int64(3)
		file := "a.jsonl"
		if bad {
			name, body, file, prior = "bad_frame", "BAD!", file+".zst", 0
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path, out := filepath.Join(dir, file), filepath.Join(dir, "reads")
			t.Setenv("AGENTDECK_ACCEPTANCE_READSET_OUT", out)
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			src := ObserveSource("codex", path, 0, info)
			ctx := readset.With(t.Context(), "usage", src.Path, readset.Why(!bad, false, false, false, prior))
			var verify func(PrefixProof) bool
			if !bad {
				verify = func(PrefixProof) bool { return false }
			}
			consumed := 0
			_, err = ReadRollout(ctx, src, func(path string) (io.ReadCloser, error) { return os.Open(path) }, prior, nil, verify, func(Record) { consumed++ })
			if err == nil || !bad && !errors.Is(err, ErrRolloutPrefix) || consumed != 0 {
				t.Fatalf("error %v, callbacks %d", err, consumed)
			}
			f, err := os.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			dec := json.NewDecoder(f)
			sums := map[string]int{}
			calls := 0
			for dec.More() {
				var e struct {
					Phase, Reason string
					Bytes, Calls  int
				}
				if err := dec.Decode(&e); err != nil {
					t.Fatal(err)
				}
				sums[e.Reason] += e.Bytes
				if e.Phase == "parse" && e.Bytes > 0 {
					t.Errorf("unparsed bytes billed to parse: %d", e.Bytes)
				}
				if e.Phase != "compressed_input" {
					calls += e.Calls
				}
			}
			if bad {
				if sums["zstd_frame"] != len(body) {
					t.Errorf("physical input %d want %d", sums["zstd_frame"], len(body))
				}
			} else if sums["rollout_prefix"] != 3 || sums["rejected_prefetch"] != len(body)-3 || calls != 1 {
				t.Errorf("proof %v calls %d", sums, calls)
			}
		})
	}
}
