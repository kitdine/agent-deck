package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestDiscoverCodexRolloutRepresentations(t *testing.T) {
	home := t.TempDir()
	for _, path := range []string{
		".codex/sessions/2026/07/01/plain.jsonl",
		".codex/sessions/2026/07/01/active.jsonl.zst",
		".codex/archived_sessions/both.jsonl.zst",
		".codex/archived_sessions/both.jsonl",
		".codex/archived_sessions/history.jsonl.zst",
		".claude/projects/c/ignore.jsonl.zst",
		".claude/projects/c/plain.jsonl",
	} {
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"both.jsonl": false, "active.jsonl": true, "history.jsonl": true}
	if len(sources) != 5 {
		t.Fatalf("discovered %v", sources)
	}
	for _, src := range sources {
		if compressed, ok := want[filepath.Base(src.Path)]; ok {
			if src.Client != "codex" || src.Compressed() != compressed || (src.PhysicalPath() != src.Path) != compressed {
				t.Fatalf("wrong representation: %+v physical=%s", src, src.PhysicalPath())
			}
			delete(want, filepath.Base(src.Path))
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing %v", want)
	}
}

func TestRolloutPrefixDigestResumeKeepsPlainAppendBounded(t *testing.T) {
	ctx := context.Background()
	data := []byte(strings.Repeat("synthetic-fragment", 256) + "delta bytes")
	previous := int64(len(data) - 11)
	prefix, err := ExtendPrefix(ctx, bytes.NewReader(data), 0, previous, "")
	if err != nil {
		t.Fatal(err)
	}
	recording := &prefixReaderAt{data: bytes.NewReader(data), t: t, earliest: previous - previous%sha256.BlockSize}
	extended, err := ExtendPrefix(ctx, recording, previous, int64(len(data)), PackPrefix("", prefix, false))
	if err != nil {
		t.Fatal(err)
	}
	digest, state, _ := strings.Cut(extended, ".")
	sum := sha256.Sum256(data)
	if digest != hex.EncodeToString(sum[:]) || state == "" {
		t.Fatalf("invalid resume digest %q", extended)
	}
	serialized, err := hex.DecodeString(state)
	if err != nil || bytes.Contains(serialized, []byte("synthetic")) {
		t.Fatalf("resume state contains record bytes: %x %v", serialized, err)
	}
}

type prefixReaderAt struct {
	data     *bytes.Reader
	t        *testing.T
	earliest int64
}

func (r *prefixReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.t.Helper()
	if off < r.earliest {
		r.t.Fatalf("plain append reread committed data at %d, boundary %d", off, r.earliest)
	}
	return r.data.ReadAt(p, off)
}

func TestRolloutDecoderRejectsTruncatedCorruptAndOversizedFrames(t *testing.T) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	line := []byte("{\"type\":\"synthetic\"}\n")
	frame := encoder.EncodeAll(line, nil)
	// A tiny RLE block preceded by a Zstandard header advertising a 128 MiB
	// window. The decoder must reject the advertised window before allocation.
	largeWindow := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x88, 0x0b, 0x00, 0x00, '\n'}
	for _, row := range []struct {
		name string
		data []byte
	}{
		{"truncated", frame[:len(frame)-1]},
		{"corrupt", append([]byte{0}, frame[1:]...)},
		{"oversized-window", largeWindow},
		{"empty-frame", nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "r.jsonl.zst")
			if err := os.WriteFile(path, row.data, 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			source := ObserveSource("codex", path, 0, info)
			if _, err := ReadRollout(context.Background(), source, func(path string) (io.ReadCloser, error) {
				return os.Open(path)
			}, 0, nil, nil, func(Record) {}); err == nil {
				t.Fatal("invalid rollout reached a successful EOF")
			}
		})
	}
	t.Run("total-output-limit", func(t *testing.T) {
		input := &rolloutInput{ctx: context.Background(), src: bytes.NewReader(make([]byte, 65)), left: 64}
		result, err := io.ReadAll(input)
		if err == nil || len(result) != 64 {
			t.Fatalf("decoded limit output=%d err=%v", len(result), err)
		}
	})
	t.Run("valid-prefix-cannot-hide-bad-frame-tail", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "r.jsonl.zst")
		bad := append(append([]byte(nil), frame...), frame[:len(frame)-1]...)
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(path)
		_, err := ReadRollout(context.Background(), ObserveSource("codex", path, 0, info), func(path string) (io.ReadCloser, error) {
			return os.Open(path)
		}, int64(len(line)), nil, func(PrefixProof) bool { return true }, func(Record) {})
		if err == nil || errors.Is(err, ErrRolloutPrefix) {
			t.Fatalf("bad trailing frame was accepted or classified as a prefix mismatch: %v", err)
		}
	})
}

func TestRolloutDiscoveryRechecksBothNamesDuringSwitch(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.jsonl")
	for _, old := range []string{path, path + ".zst"} {
		t.Run(filepath.Ext(old), func(t *testing.T) {
			newPath := path
			if old == path {
				newPath += ".zst"
			}
			if err := os.WriteFile(old, []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			switched := false
			physical, info, err := statSource(sourceNames("codex", old), func(candidate string) (os.FileInfo, error) {
				if !switched && candidate == old {
					switched = true
					if err := os.Rename(old, newPath); err != nil {
						t.Fatal(err)
					}
				}
				return os.Stat(candidate)
			})
			if err != nil || physical != newPath || info.Size() != 3 {
				t.Fatalf("logical source lost at switch: physical=%q error=%v", physical, err)
			}
			if err := os.Remove(newPath); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRolloutCompressedCaptureRejectsNewPlainSibling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.jsonl")
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	if err := os.WriteFile(path+".zst", encoder.EncodeAll([]byte("{}\n"), nil), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path + ".zst")
	if err != nil {
		t.Fatal(err)
	}
	src := ObserveSource("codex", path+".zst", 0, info)
	_, err = ReadRollout(context.Background(), src, func(name string) (io.ReadCloser, error) {
		return os.Open(name)
	}, 0, nil, nil, func(Record) {
		if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("plain sibling must invalidate the captured compressed generation: %v", err)
	}
}

func TestRolloutLongRecordAndDecodedBudget(t *testing.T) {
	if rolloutLimit != int64(4)<<30 {
		t.Fatalf("decoded limit is %d", rolloutLimit)
	}
	path := filepath.Join(t.TempDir(), "large.jsonl.zst")
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	body := []byte("{\"v\":\"" + strings.Repeat("x", 33<<20) + "\"}\n")
	if err := os.WriteFile(path, encoder.EncodeAll(body, nil), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	source := ObserveSource("codex", path, 0, info)
	open := func(path string) (io.ReadCloser, error) { return os.Open(path) }
	parsed := 0
	capture, err := ReadRollout(context.Background(), source, open, 0, nil, nil, func(record Record) {
		if !record.Malformed && record.End == int64(len(body)) {
			parsed++
		}
	})
	if err != nil || parsed != 1 || capture.Cursor != int64(len(body)) {
		t.Fatalf("single long record did not import: parsed=%d capture=%d error=%v", parsed, capture.Cursor, err)
	}
	const decodedLimit = 64 << 10
	var metrics Metrics
	if _, err := readRollout(context.Background(), source, open, 0, nil, nil, nil, decodedLimit, &metrics); !errors.Is(err, ErrDecodedRolloutLimit) {
		t.Fatalf("valid frame bypassed decoded stream budget: %v", err)
	}
	// The decoder read one more byte to decide whether the limit was exceeded.
	assertIngestCounts(t, &metrics, map[string]int64{
		"decompressed_bytes": decodedLimit + 1, "plain_read_bytes": 0, "verification_read_bytes": 0,
	})
}

func TestRolloutCancellationStopsBufferedRecords(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "source.jsonl")
		body := bytes.Repeat([]byte("{\"type\":\"synthetic\"}\n"), 300)
		if compressed {
			encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
			if err != nil {
				t.Fatal(err)
			}
			body = encoder.EncodeAll(body, nil)
			encoder.Close()
			path += ".zst"
		}
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		src := ObserveSource("codex", path, 0, info)
		ctx, cancel := context.WithCancel(t.Context())
		n := 0
		_, err = ReadRollout(ctx, src, func(path string) (io.ReadCloser, error) { return os.Open(path) }, 0, nil, nil, func(Record) { n++; cancel() })
		cancel()
		if !errors.Is(err, context.Canceled) || n != 1 {
			t.Fatalf("compressed=%t consumed=%d err=%v", compressed, n, err)
		}
	}
}

type cancelCompressedRead struct {
	io.ReadCloser
	cancel context.CancelFunc
	reads  int
}

func (r *cancelCompressedRead) Read(b []byte) (int, error) {
	r.reads++
	n, err := r.ReadCloser.Read(b)
	r.cancel()
	return n, err
}

func TestRolloutCancellationAtCompressedInput(t *testing.T) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	frame := encoder.EncodeAll([]byte("{\"type\":\"synthetic\"}\n"), nil)
	path := filepath.Join(t.TempDir(), "compressed.jsonl.zst")
	if err = os.WriteFile(path, bytes.Repeat(frame, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := &cancelCompressedRead{cancel: cancel}
	src := ObserveSource("codex", path, 0, info)
	_, err = ReadRollout(ctx, src, func(path string) (io.ReadCloser, error) {
		f, err := os.Open(path)
		input.ReadCloser = f
		return input, err
	}, 0, nil, nil, func(Record) { t.Error("decoded a record after input cancellation") })
	if !errors.Is(err, context.Canceled) || input.reads != 1 {
		t.Fatalf("reads=%d err=%v", input.reads, err)
	}
}
