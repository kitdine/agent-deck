//go:build agentdeck_acceptance

package ingest

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"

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

// The trace assigns every read of a measured rollout to one event, in the
// terms of read_bytes and read_calls.
func TestAcceptanceReadsetMatchesRolloutMetrics(t *testing.T) {
	const line = "{\"x\":1}\n"
	body := []byte(line + line)
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	size := int64(len(body))
	for _, tc := range []struct {
		name                                    string
		prior                                   int64
		reject, compressed, verifyOnly, noMeter bool
		bytes, calls, parsed                    int64
	}{
		{name: "plain", bytes: size, calls: 2, parsed: size},
		{name: "prefix accepted", prior: size / 2, bytes: size, calls: 2, parsed: size / 2},
		{name: "prefix rejected", prior: size / 2, reject: true, bytes: size, calls: 1},
		{name: "compressed", compressed: true, parsed: size},
		{name: "compressed prefix accepted", prior: size / 2, compressed: true, parsed: size / 2},
		{name: "plain verification only", verifyOnly: true, bytes: size, calls: 2},
		{name: "no meter", prior: size / 2, noMeter: true, parsed: size / 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path, out, data := filepath.Join(dir, "rollout.jsonl"), filepath.Join(dir, "reads"), body
			t.Setenv("AGENTDECK_ACCEPTANCE_READSET_OUT", out)
			if tc.compressed {
				path, data = path+".zst", encoder.EncodeAll(body, nil)
			}
			src := observeRollout(t, path, data)
			ctx := readset.With(t.Context(), "usage", src.Path, readset.Why(tc.prior > 0, false, false, false, tc.prior))
			var verify func(PrefixProof) bool
			if tc.prior > 0 {
				verify = func(PrefixProof) bool { return !tc.reject }
			}
			consume := func(Record) {}
			if tc.verifyOnly {
				consume = nil
			}
			metrics := &Metrics{}
			if tc.noMeter {
				metrics = nil
			}
			_, err := ReadRolloutWithMetrics(ctx, src, func(path string) (io.ReadCloser, error) { return os.Open(path) }, tc.prior, nil, verify, consume, metrics)
			if tc.reject && !errors.Is(err, ErrRolloutPrefix) || !tc.reject && err != nil {
				t.Fatal(err)
			}
			counts := map[string]int64{}
			for _, count := range append(metrics.Counts(), metrics.ClassifiedCounts()...) {
				counts[count.Key] = count.Value
			}
			file, err := os.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			var traced, parsed, bytes, calls int64
			for decoder := json.NewDecoder(file); decoder.More(); {
				var event struct {
					Phase       string
					Bytes       int64
					MetricBytes int64 `json:"metric_bytes"`
					MetricCalls int64 `json:"metric_calls"`
				}
				if err := decoder.Decode(&event); err != nil {
					t.Fatal(err)
				}
				if event.Phase != "compressed_input" {
					traced += event.Bytes
				}
				if event.Phase == "parse" {
					parsed += event.Bytes
				}
				bytes += event.MetricBytes
				calls += event.MetricCalls
			}
			if bytes != counts["read_bytes"] || calls != counts["read_calls"] {
				t.Errorf("trace metrics %d/%d, counters %d/%d", bytes, calls, counts["read_bytes"], counts["read_calls"])
			}
			if bytes != tc.bytes || calls != tc.calls || traced != size || parsed != tc.parsed {
				t.Errorf("trace metrics %d/%d, traced %d, parsed %d; want %d/%d, %d, %d", bytes, calls, traced, parsed, tc.bytes, tc.calls, size, tc.parsed)
			}
			if tc.compressed && counts["decompressed_bytes"] != size {
				t.Errorf("decompressed bytes %d, want %d", counts["decompressed_bytes"], size)
			}
		})
	}
}
