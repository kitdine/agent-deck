package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func assertIngestCounts(t *testing.T, metrics *Metrics, want map[string]int64) {
	t.Helper()
	got := make(map[string]int64)
	for _, count := range append(metrics.Counts(), metrics.ClassifiedCounts()...) {
		if _, exists := got[count.Key]; exists {
			t.Fatalf("duplicate counter %q", count.Key)
		}
		got[count.Key] = count.Value
	}
	for key, value := range want {
		if actual, exists := got[key]; !exists || actual != value {
			t.Errorf("%s = %d (present=%t), want %d", key, actual, exists, value)
		}
	}
}

func TestScanMetricsClassifiesWork(t *testing.T) {
	var metrics Metrics
	for _, tc := range []struct {
		kind ReadKind
		size int
	}{
		{ReadPlain, 3}, {ReadCompressed, 5}, {ReadDecompressed, 7},
		{ReadVerification, 9}, {ReadSnapshot, 11}, {ReadLog, 13},
	} {
		data := strings.Repeat("x", tc.size)
		got, err := io.ReadAll(metrics.MeasureRead(strings.NewReader(data), tc.kind))
		if err != nil || string(got) != data {
			t.Fatalf("read kind %d = %q, %v", tc.kind, got, err)
		}
	}
	for _, kind := range []BatchKind{
		BatchBody, BatchPriorityBody, BatchPriorityBody, BatchConfirmation,
		BatchUsageCoverage, BatchUsageCoverage, BatchSessionCoverage, BatchKind(255),
	} {
		metrics.RecordBatch(kind)
	}
	assertIngestCounts(t, &metrics, map[string]int64{
		"read_bytes": 16, "read_calls": 4, "plain_read_bytes": 3, "compressed_read_bytes": 5,
		"decompressed_bytes": 7, "verification_read_bytes": 9, "snapshot_read_bytes": 11, "log_read_bytes": 13,
		"body_batches": 3, "priority_body_batches": 2, "confirmation_batches": 1,
		"usage_coverage_batches": 2, "session_coverage_batches": 1,
	})
	for _, count := range metrics.Counts() {
		switch count.Key {
		case "read_bytes", "read_calls", "decoded_records", "peak_open_readers", "source_ns", "read_ns",
			"decode_ns", "budget_wait_ns", "usage_send_ns", "session_send_ns":
		default:
			t.Errorf("existing scan.end counts include the opt-in counter %q", count.Key)
		}
	}
}

func TestScanMetricsNilsAndDuplicateWraps(t *testing.T) {
	var disabled *Metrics
	var first, second Metrics
	raw := strings.NewReader("12345")
	if got := disabled.MeasureRead(raw, ReadPlain); got != raw {
		t.Fatalf("disabled meter wrapped the reader: %T", got)
	}
	if got := first.MeasureRead(raw, ReadKind(255)); got != raw {
		t.Fatalf("unknown category wrapped the reader: %T", got)
	}
	disabled.RecordBatch(BatchBody)
	if got := disabled.Counts(); got != nil {
		t.Fatalf("disabled counts = %v, want nil", got)
	}
	if got := disabled.ClassifiedCounts(); got != nil {
		t.Fatalf("disabled classified counts = %v, want nil", got)
	}
	stream := first.MeasureRead(raw, ReadPlain)
	wrapped := second.MeasureRead(first.MeasureRead(stream, ReadPlain), ReadSnapshot)
	if got, err := io.ReadAll(wrapped); err != nil || string(got) != "12345" {
		t.Fatalf("read = %q, %v", got, err)
	}
	assertIngestCounts(t, &first, map[string]int64{"plain_read_bytes": 5, "read_bytes": 5})
	assertIngestCounts(t, &second, map[string]int64{"snapshot_read_bytes": 0})
}

func TestRolloutMetricsCalibratesPlainAndCompressed(t *testing.T) {
	ctx := context.Background()
	line := []byte("{\"x\":1}\n")
	const records = 10000
	body := bytes.Repeat(line, records)
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	frame := encoder.EncodeAll(body, nil)
	for _, tc := range []struct {
		name string
		file string
		data []byte
		want map[string]int64
	}{
		{"plain", "rollout.jsonl", body, map[string]int64{
			"plain_read_bytes": int64(len(body)), "read_bytes": int64(len(body)), "compressed_read_bytes": 0, "decompressed_bytes": 0,
		}},
		{"compressed", "rollout.jsonl.zst", frame, map[string]int64{
			"plain_read_bytes": 0, "read_bytes": 0, "compressed_read_bytes": int64(len(frame)), "decompressed_bytes": int64(len(body)),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := observeRollout(t, filepath.Join(t.TempDir(), tc.file), tc.data)
			open := func(path string) (io.ReadCloser, error) { return os.Open(path) }
			prior := int64(len(line))
			verify := func(p PrefixProof) bool { return p.Head == digestHex(line) }
			without, err := ReadRollout(ctx, source, open, prior, nil, verify, nil)
			if err != nil {
				t.Fatal(err)
			}
			var metrics Metrics
			decoded := 0
			with, err := ReadRolloutWithMetrics(ctx, source, open, prior, nil, verify, func(r Record) {
				decoded++
				if r.Malformed {
					t.Errorf("record at %d is malformed", r.Offset)
				}
			}, &metrics)
			if err != nil {
				t.Fatal(err)
			}
			if decoded != records-1 || with.Cursor != int64(len(body)) ||
				with.Cursor != without.Cursor || with.Complete != without.Complete || with.Whole != without.Whole {
				t.Fatalf("measurement changed capture, cursor=%d disabled=%d, decoded=%d", with.Cursor, without.Cursor, decoded)
			}
			assertIngestCounts(t, &metrics, tc.want)
			assertIngestCounts(t, &metrics, map[string]int64{"verification_read_bytes": 0})
		})
	}
}

func TestRolloutMetricsCountsSeparateVerificationReads(t *testing.T) {
	var metrics Metrics
	path := filepath.Join(t.TempDir(), "growing.jsonl")
	body := []byte("{\"x\":1}\n")
	source := observeRollout(t, path, body)
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteAt(body, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	capture, err := ReadRolloutWithMetrics(ctx, source, func(p string) (io.ReadCloser, error) { return os.Open(p) },
		0, nil, nil, nil, &metrics)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(body))
	assertIngestCounts(t, &metrics, map[string]int64{"plain_read_bytes": size, "verification_read_bytes": size})
	if err := capture.Validate(); err != nil {
		t.Fatal(err)
	}
	assertIngestCounts(t, &metrics, map[string]int64{"plain_read_bytes": size, "verification_read_bytes": 2 * size})
	if _, err := file.WriteAt([]byte("!"), 0); err != nil {
		t.Fatal(err)
	}
	if err := capture.Validate(); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("validation after rewrite = %v, want %v", err, ErrSourceChanged)
	}
	assertIngestCounts(t, &metrics, map[string]int64{"plain_read_bytes": size, "verification_read_bytes": 3 * size})
}

type rolloutMetricsFailingReader struct {
	err  error
	sent bool
}

func (r *rolloutMetricsFailingReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, r.err
	}
	r.sent = true
	p[0] = '{'
	return 1, r.err
}

func TestRolloutMetricsCountsBytesReturnedWithFailure(t *testing.T) {
	readErr := errors.New("injected read error")
	for _, tc := range []struct {
		name, key string
	}{
		{"rollout.jsonl", "plain_read_bytes"},
		{"rollout.jsonl.zst", "compressed_read_bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var metrics Metrics
			source := observeRollout(t, filepath.Join(t.TempDir(), tc.name), []byte("{}\n"))
			open := func(string) (io.ReadCloser, error) {
				return io.NopCloser(&rolloutMetricsFailingReader{err: readErr}), nil
			}
			_, err := ReadRolloutWithMetrics(context.Background(), source, open, 0, nil, nil, nil, &metrics)
			if !errors.Is(err, readErr) {
				t.Fatalf("rollout error = %v, want %v", err, readErr)
			}
			assertIngestCounts(t, &metrics, map[string]int64{tc.key: 1, "decompressed_bytes": 0, "verification_read_bytes": 0})
		})
	}
}

func TestRolloutMetricsCancellation(t *testing.T) {
	for _, name := range []string{"rollout.jsonl", "rollout.jsonl.zst"} {
		t.Run(name, func(t *testing.T) {
			var metrics Metrics
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			source := observeRollout(t, filepath.Join(t.TempDir(), name), []byte("{}\n"))
			open := func(path string) (io.ReadCloser, error) { return os.Open(path) }
			_, err := ReadRolloutWithMetrics(ctx, source, open, 0, nil, nil, nil, &metrics)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("rollout error = %v, want canceled", err)
			}
			assertIngestCounts(t, &metrics, map[string]int64{
				"plain_read_bytes": 0, "compressed_read_bytes": 0, "decompressed_bytes": 0, "read_calls": 0,
			})
		})
	}
	t.Run("after_first_read", func(t *testing.T) {
		var metrics Metrics
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := strings.Repeat(" ", (64<<10)-3) + "{}\n"
		source := observeRollout(t, filepath.Join(t.TempDir(), "rollout.jsonl"), []byte(first+"{}\n"))
		open := func(path string) (io.ReadCloser, error) { return os.Open(path) }
		records := 0
		_, err := ReadRolloutWithMetrics(ctx, source, open, 0, nil, nil, func(Record) {
			records++
			cancel()
		}, &metrics)
		if !errors.Is(err, context.Canceled) || records != 1 {
			t.Fatalf("partial rollout returned %d records, %v, want one record then cancellation", records, err)
		}
		assertIngestCounts(t, &metrics, map[string]int64{"plain_read_bytes": int64(len(first)), "read_calls": 1})
	})
}
