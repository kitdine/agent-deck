package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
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

// expiringContext is cancelled after a number of checks, so that a test can
// stop a copy at every point without a clock.
type expiringContext struct {
	context.Context
	checks atomic.Int64
}

func newExpiringContext(checks int) *expiringContext {
	c := &expiringContext{Context: context.Background()}
	c.checks.Store(int64(checks))
	return c
}

func (c *expiringContext) Err() error {
	if c.checks.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

func TestExpiringContextSharesCheckBudget(t *testing.T) {
	const budget = 7
	ctx := newExpiringContext(budget)
	results := make(chan error, 2*budget)
	for range cap(results) {
		go func() { results <- ctx.Err() }()
	}
	allowed := 0
	for range cap(results) {
		switch err := <-results; err {
		case nil:
			allowed++
		case context.Canceled:
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if allowed != budget || ctx.Err() != context.Canceled {
		t.Fatalf("allowed %d checks, want %d followed by cancellation", allowed, budget)
	}
}

func nativeMetricsHome(t *testing.T) (home string, summary int64) {
	t.Helper()
	home = t.TempDir()
	root := fixture.Roots(t, home)[0]
	db := fixture.Summary(t, root, false)
	fixture.Row(t, db, "native", "", "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, root, "native", platform.AntigravityPrimaryLog, fixture.Planner(1, 12, ""))
	info, err := os.Stat(filepath.Join(root, platform.AntigravitySummaryDB))
	if err != nil {
		t.Fatal(err)
	}
	return home, info.Size()
}

func TestDiscoveryCountsNativeSnapshots(t *testing.T) {
	home, summary := nativeMetricsHome(t)
	metrics := &Metrics{}
	sources, err := DiscoverWithMetrics(t.Context(), home, metrics)
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources %+v, %v", sources, err)
	}
	assertIngestCounts(t, metrics, map[string]int64{"snapshot_read_bytes": summary, "read_bytes": 0, "log_read_bytes": 0})
	if CaptureAntigravityDeletionWithMetrics(t.Context(), home, metrics) == nil {
		t.Fatal("no deletion proof")
	}
	assertIngestCounts(t, metrics, map[string]int64{"snapshot_read_bytes": 2 * summary, "read_bytes": 0})
}

// A cancelled discovery never returns what it had found, at whatever point of
// the native copies it stops, and a cancelled deletion proof proves nothing.
func TestDiscoveryStopsWithItsContext(t *testing.T) {
	home, _ := nativeMetricsHome(t)
	want, err := Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	for checks := 0; ; checks++ {
		sources, err := DiscoverWithMetrics(newExpiringContext(checks), home, nil)
		if err == nil {
			if checks < 4 || FingerprintSources(sources) != FingerprintSources(want) {
				t.Fatalf("after %d checks: %+v", checks, sources)
			}
			break
		}
		if !errors.Is(err, context.Canceled) || sources != nil {
			t.Fatalf("after %d checks: %+v, %v", checks, sources, err)
		}
	}
	for checks := 0; CaptureAntigravityDeletionWithMetrics(newExpiringContext(checks), home, nil) == nil; checks++ {
		if checks > 1000 {
			t.Fatal("the proof never completes")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if CaptureAntigravityDeletionWithMetrics(ctx, home, nil) != nil {
		t.Fatal("a cancelled capture proved a deletion")
	}
	// The copy itself stops, not only the work after it.
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	metrics := &Metrics{}
	stopped := 0
	for _, root := range paths.EnumerateRoots().Roots {
		if _, _, err := antigravitySummaries(ctx, paths, root, paths.Roots(), metrics); err != nil {
			stopped++
		}
	}
	if stopped != 1 {
		t.Fatalf("%d copies stopped, want the only one", stopped)
	}
	assertIngestCounts(t, metrics, map[string]int64{"snapshot_read_bytes": 0})
}

// A conversation with nothing but its full log is probed before it is taken.
// The probe is a verification read that stops with its context.
func TestFallbackProbeCountsAndStops(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	db := fixture.Summary(t, root, false)
	fixture.Row(t, db, "fallback", "", "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	log := fixture.Planner(1, 12, "")
	fixture.Log(t, root, "fallback", platform.AntigravityFullLog, log)
	metrics := &Metrics{}
	sources, err := DiscoverWithMetrics(t.Context(), home, metrics)
	if err != nil || len(sources) != 1 || sources[0].ReadError != nil {
		t.Fatalf("sources %+v, %v", sources, err)
	}
	assertIngestCounts(t, metrics, map[string]int64{"verification_read_bytes": int64(len(log)), "log_read_bytes": 0, "read_bytes": 0})

	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	for checks := range 2 {
		// Cancelled before the probe opens the log, and before its first read.
		stopped := &Metrics{}
		if recognized, err := checkAntigravityFallback(newExpiringContext(checks), paths, sources[0].Native.observation, stopped); recognized || !errors.Is(err, context.Canceled) {
			t.Fatalf("after %d checks: recognized %t, %v", checks, recognized, err)
		}
		assertIngestCounts(t, stopped, map[string]int64{"verification_read_bytes": 0})
	}
}

// A native read counts its record stream as a log, the copied generation
// database as a snapshot and every other pass over its prefix as verification.
func TestNativeReadClassifiesItsStreams(t *testing.T) {
	home, _ := nativeMetricsHome(t)
	root := fixture.Roots(t, home)[0]
	conversation := fixture.Conversation(t, root, "native", fixture.Generation(1, "gateway", 11, 7, 3))
	info, err := os.Stat(conversation)
	if err != nil {
		t.Fatal(err)
	}
	first := fixture.Planner(1, 12, "")
	source := nativeSources(t, home)[0]
	metrics := &Metrics{}
	coordinator := NewCoordinator([]Source{source}, Options{Metrics: metrics})
	defer coordinator.Close()
	capture, err := coordinator.ResumeAntigravity(t.Context(), source, AntigravityCheckpoint{}, nil, func(AntigravityRecord) {})
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(first))
	assertIngestCounts(t, metrics, map[string]int64{"log_read_bytes": size, "read_bytes": size, "plain_read_bytes": 0, "verification_read_bytes": 0})
	if generations, _, _ := source.Native.loadGenerations(t.Context(), metrics); len(generations) != 1 {
		t.Fatalf("generations %v", generations)
	}
	assertIngestCounts(t, metrics, map[string]int64{"snapshot_read_bytes": info.Size(), "read_bytes": size})

	second := fixture.Planner(2, 13, "")
	fixture.Append(t, source.Path, second)
	source = nativeSources(t, home)[0]
	checkpoint := AntigravityCheckpoint{Identity: source.Identity, Cursor: capture.Cursor, Prefix: capture.Prefix}
	if capture, err = coordinator.ResumeAntigravity(t.Context(), source, checkpoint, func() {}, func(AntigravityRecord) {}); err != nil || !capture.Append {
		t.Fatalf("append %+v, %v", capture, err)
	}
	size += int64(len(second))
	// The prefix is read twice: once for its proof, once to find the step that
	// precedes the append.
	assertIngestCounts(t, metrics, map[string]int64{"log_read_bytes": size, "read_bytes": size, "verification_read_bytes": 2 * int64(len(first))})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stopped := &Metrics{}
	checkpoint = AntigravityCheckpoint{Identity: source.Identity, Cursor: capture.Cursor, Prefix: capture.Prefix}
	coordinator = NewCoordinator([]Source{source}, Options{Metrics: stopped})
	defer coordinator.Close()
	if _, err := coordinator.ResumeAntigravity(ctx, source, checkpoint, nil, func(AntigravityRecord) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
	assertIngestCounts(t, stopped, map[string]int64{"verification_read_bytes": 0, "log_read_bytes": 0})
}

func TestAntigravityAppendVerificationBytes(t *testing.T) {
	cases := []struct {
		name string
		tail string
	}{
		{name: "recognized_step", tail: fixture.Planner(2, 4, "")},
		{name: "torn_line_only", tail: "tion\":\"\\\"Read file\\\"\"}}]}\n"},
		{name: "blank_line_only", tail: "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			root := fixture.Roots(t, home)[0]
			fixture.Row(t, fixture.Summary(t, root, false), "native-append", "", "")
			first := fixture.Planner(1, 12, "")
			path := fixture.Log(t, root, "native-append", platform.AntigravityPrimaryLog, first)
			source := nativeSources(t, home)[0]
			consume := func(AntigravityRecord) {}
			initial, err := ReadAntigravity(t.Context(), source, AntigravityCheckpoint{}, consume)
			if err != nil || initial.Cursor != int64(len(first)) || !initial.ProofChange.Recognized {
				t.Fatalf("initial read: cursor=%d recognized=%t err=%v", initial.Cursor, initial.ProofChange.Recognized, err)
			}

			fixture.Append(t, path, tc.tail)
			source = nativeSources(t, home)[0]
			metrics := &Metrics{}
			coordinator := NewCoordinator([]Source{source}, Options{Metrics: metrics})
			t.Cleanup(coordinator.Close)
			checkpoint := AntigravityCheckpoint{Identity: source.Identity, Cursor: initial.Cursor, Prefix: initial.Prefix}
			next, err := coordinator.ResumeAntigravity(t.Context(), source, checkpoint, nil, consume)
			if err != nil || !next.Append || !next.ProofChange.Recognized || next.Cursor != int64(len(first)+len(tc.tail)) {
				t.Fatalf("append read: cursor=%d append=%t recognized=%t err=%v", next.Cursor, next.Append, next.ProofChange.Recognized, err)
			}

			// The digest reads the prefix once. A numbered step needs a lookback,
			// while a blank or torn suffix needs format recognition instead.
			wantVerification := int64(2 * len(first))
			assertIngestCounts(t, metrics, map[string]int64{
				"verification_read_bytes": wantVerification,
				"log_read_bytes":          int64(len(tc.tail)),
			})
		})
	}
}

type prefixReadProbe struct {
	io.ReaderAt
	cancel context.CancelFunc
	bytes  int64
	calls  int
}

func (p *prefixReadProbe) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.ReaderAt.ReadAt(b, off)
	p.bytes += int64(n)
	p.calls++
	if p.cancel != nil {
		p.cancel()
	}
	return n, err
}

func TestAntigravityPrefixRecognitionReads(t *testing.T) {
	step := fixture.Planner(1, 12, "")
	for _, tc := range []struct {
		name, prefix string
		cancel       bool
	}{
		{"recognize early", "{}\n" + step + strings.Repeat("\n", 128<<10), false},
		{"cancel buffered lines", "\n" + step, true},
		{"cancel long line", strings.Repeat(" ", 128<<10) + "\n" + step, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "log")
			if err := os.WriteFile(path, []byte(tc.prefix), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			probe := &prefixReadProbe{ReaderAt: f}
			if tc.cancel {
				probe.cancel = cancel
			}
			metrics := &Metrics{}
			recognized, unknown, err := antigravityPrefixRecognition(ctx, probe, int64(len(tc.prefix)), metrics)
			if tc.cancel {
				if !errors.Is(err, context.Canceled) || recognized || unknown {
					t.Fatalf("canceled read returned recognized=%t unknown=%t err=%v", recognized, unknown, err)
				}
			} else if err != nil || !recognized || !unknown {
				t.Fatalf("prefix evidence recognized=%t unknown=%t err=%v", recognized, unknown, err)
			}
			if probe.calls != 1 || probe.bytes != min(int64(len(tc.prefix)), 64<<10) {
				t.Fatalf("prefix read %d calls, %d bytes", probe.calls, probe.bytes)
			}
			assertIngestCounts(t, metrics, map[string]int64{"verification_read_bytes": probe.bytes, "log_read_bytes": 0})
		})
	}
}
