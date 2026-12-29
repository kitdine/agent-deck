package ingest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/klauspost/compress/zstd"
)

const (
	compressedIdentity = "zstd:"
	rolloutWindow      = 64 << 20
	rolloutLimit       = int64(4) << 30
	rolloutAnchor      = 4096
	// rolloutDecoder names the decoder and limits a remembered content failure
	// depends on. The library version must match go.mod.
	rolloutDecoderVersion = "v1.18.4"
)

var rolloutDecoder = fmt.Sprintf("zstd %s window=%d output=%d", rolloutDecoderVersion, rolloutWindow, rolloutLimit)

var ErrRolloutPrefix = errors.New("Codex rollout does not match the committed prefix")

// SourceReadError marks a source-local failure. Its observed generation did
// not commit, so a later scan can retry it without discarding other results.
type SourceReadError struct {
	Client string
	Path   string
	Err    error
	Reason string
	// Remembered marks a content failure that this generation always repeats.
	Remembered bool
}

func (e *SourceReadError) Error() string {
	path := displayPath(e.Client, e.Path)
	if e.Reason != "" {
		return fmt.Sprintf("read source %s: %s", path, e.Reason)
	}
	return fmt.Sprintf("read source %s: %v", path, e.Err)
}
func (e *SourceReadError) Unwrap() error { return e.Err }

func IsSourceReadError(err error) bool {
	var sourceError *SourceReadError
	return errors.As(err, &sourceError)
}

func ObserveSource(client, path string, priority int, info os.FileInfo) Source {
	identity, changed, stable := FileGeneration(info)
	source := Source{Client: client, Path: filepath.Clean(path), Priority: priority, Identity: identity}
	if client == "codex" {
		source = codexSource(path, priority, identity)
	}
	source.Size, source.ModifiedAt, source.ChangedAt, source.Stable = info.Size(), info.ModTime().UnixNano(), changed, stable
	return source
}

func codexSource(path string, priority int, identity string) Source {
	if strings.HasSuffix(path, ".jsonl.zst") {
		path, identity = strings.TrimSuffix(path, ".zst"), compressedIdentity+identity
	}
	return Source{Client: "codex", Path: filepath.Clean(path), Priority: priority, Identity: identity}
}

func CompressedIdentity(identity string) bool { return strings.HasPrefix(identity, compressedIdentity) }
func (s Source) Compressed() bool             { return CompressedIdentity(s.Identity) }

func (s Source) PhysicalPath() string {
	if s.Compressed() {
		return s.Path + ".zst"
	}
	return s.Path
}

// CoverageOffset maps an atomically validated compressed generation to the
// physical extent accepted by inventory. Domain cursors stay decoded offsets.
func CoverageOffset(identity string, size, cursor int64) int64 {
	if !CompressedIdentity(identity) {
		return cursor
	}
	// An immutable frame cannot grow to finish its trailing record.
	return size
}

// PrefixProof carries both legacy anchors so existing checkpoints can be
// compared. Newly written checkpoints also carry the full prefix SHA-256.
type PrefixProof struct {
	Head, Anchor, Digest string
}

type RolloutCapture struct {
	Complete, Whole PrefixProof
	Cursor          int64
	// Incomplete reports a trailing record without its newline. Its bytes are
	// kept only for a plain file, which can still grow.
	Incomplete bool
	Partial    []byte
	Validate   func() error
}

func PackPrefix(anchor, digest string, partial bool) string {
	if partial {
		return anchor + ":" + digest + ":partial"
	}
	return anchor + ":" + digest
}

func UnpackPrefix(checkpoint string) (anchor, digest string, partial bool) {
	checkpoint, _, _ = strings.Cut(checkpoint, "|")
	anchor, rest, _ := strings.Cut(checkpoint, ":")
	digest, flag, _ := strings.Cut(rest, ":")
	return anchor, digest, flag == "partial"
}

// PackSessionPrefix keeps the immutable origin generation beside the
// advancing parser proof. It stores only identities and digests.
func PackSessionPrefix(current, identity, previous, previousIdentity string, carry bool) string {
	var origin string
	if carry {
		identity, origin = SessionOriginGeneration(previousIdentity, previous)
	} else {
		anchor, encoded, _ := UnpackPrefix(current)
		digest, _, _ := strings.Cut(encoded, ".")
		origin = anchor + "/" + digest
	}
	return current + "|" + identity + "|" + origin
}

func SessionOriginGeneration(identity, checkpoint string) (string, string) {
	_, origin, found := strings.Cut(checkpoint, "|")
	if found {
		if stableIdentity, stableDigest, ok := strings.Cut(origin, "|"); ok {
			return stableIdentity, stableDigest
		}
	}
	return identity, checkpoint
}

func MatchPrefix(checkpoint string, proof PrefixProof, head bool) bool {
	anchor, encoded, _ := UnpackPrefix(checkpoint)
	if digest, _, _ := strings.Cut(encoded, "."); digest != "" {
		observed, _, _ := strings.Cut(proof.Digest, ".")
		return digest == observed
	}
	if head {
		return anchor == proof.Head
	}
	return anchor == proof.Anchor
}

// ExtendPrefix reads only new bytes and the remaining bytes of the last SHA
// block. Each saved state is at a block boundary, so the serialized SHA buffer
// never contains transcript text. Legacy checkpoints can upgrade when first
// read in full, or when their committed prefix fits inside the existing anchor.
func ExtendPrefix(ctx context.Context, src io.ReaderAt, previous, end int64, checkpoint string) (string, error) {
	return ExtendPrefixWithMetrics(ctx, src, previous, end, checkpoint, nil)
}

// ExtendPrefixWithMetrics counts the separate prefix read as verification I/O.
func ExtendPrefixWithMetrics(ctx context.Context, src io.ReaderAt, previous, end int64, checkpoint string, metrics *Metrics) (string, error) {
	h, start, err := resumePrefix(previous, checkpoint)
	if err != nil || h == nil {
		return "", err
	}
	input := metrics.MeasureRead(io.NewSectionReader(src, start, end-start), ReadVerification)
	_, err = io.CopyN(h, &rolloutInput{ctx: ctx, src: input, left: end - start}, end-start)
	return h.proof().Digest, err
}

// ExtendPrefixFromSuffix uses bytes already captured by the plain scanner.
func ExtendPrefixFromSuffix(previous int64, checkpoint string, anchor, suffix []byte) (string, error) {
	h, start, err := resumePrefix(previous, checkpoint)
	if err != nil || h == nil {
		return "", err
	}
	overlap := previous - start
	if overlap > int64(len(anchor)) {
		return "", ErrSourceChanged
	}
	_, _ = h.Write(anchor[int64(len(anchor))-overlap:])
	_, _ = h.Write(suffix)
	return h.proof().Digest, nil
}

func resumePrefix(previous int64, checkpoint string) (*prefixDigest, int64, error) {
	h := newPrefixDigest()
	_, encoded, _ := UnpackPrefix(checkpoint)
	_, state, hasState := strings.Cut(encoded, ".")
	if previous == 0 {
		return h, 0, nil
	}
	if hasState {
		raw, err := hex.DecodeString(state)
		if err != nil {
			return nil, 0, err
		}
		if err := h.hash.(encoding.BinaryUnmarshaler).UnmarshalBinary(raw); err != nil {
			return nil, 0, err
		}
		return h, previous - previous%sha256.BlockSize, nil
	}
	if previous > rolloutAnchor {
		return nil, 0, nil
	}
	return h, 0, nil
}

type prefixDigest struct {
	hash       hash.Hash
	head, last []byte
	pending    [sha256.BlockSize]byte
	used       int
}

func newPrefixDigest() *prefixDigest {
	return &prefixDigest{hash: sha256.New()}
}

func (d *prefixDigest) Write(p []byte) (int, error) {
	d.head = append(d.head, p[:min(len(p), rolloutAnchor-len(d.head))]...)
	if len(p) >= rolloutAnchor {
		d.last = append(d.last[:0], p[len(p)-rolloutAnchor:]...)
	} else {
		old := min(len(d.last), rolloutAnchor-len(p))
		d.last = append(d.last[:0], d.last[len(d.last)-old:]...)
		d.last = append(d.last, p...)
	}
	n := len(p)
	if d.used != 0 {
		copied := copy(d.pending[d.used:], p)
		p = p[copied:]
		d.used += copied
		if d.used == len(d.pending) {
			_, _ = d.hash.Write(d.pending[:])
			d.used = 0
		}
	}
	if len(p) != 0 {
		aligned := len(p) - len(p)%sha256.BlockSize
		_, _ = d.hash.Write(p[:aligned])
		d.used = copy(d.pending[:], p[aligned:])
	}
	return n, nil
}

func digestHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *prefixDigest) proof() PrefixProof {
	state, _ := d.hash.(encoding.BinaryMarshaler).MarshalBinary()
	complete := sha256.New()
	_ = complete.(encoding.BinaryUnmarshaler).UnmarshalBinary(state)
	_, _ = complete.Write(d.pending[:d.used])
	encoded := hex.EncodeToString(complete.Sum(nil)) + "." + hex.EncodeToString(state)
	return PrefixProof{Head: digestHex(d.head), Anchor: digestHex(d.last), Digest: encoded}
}

type rolloutInput struct {
	ctx  context.Context
	src  io.Reader
	left int64
	err  error
}

func (r *rolloutInput) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.left == 0 {
		var extra [1]byte
		n, err := r.src.Read(extra[:])
		if n != 0 {
			return 0, ErrDecodedRolloutLimit
		}
		return 0, r.note(err)
	}
	n, err := r.src.Read(p[:min(int64(len(p)), r.left, 64<<10)])
	r.left -= int64(n)
	return n, r.note(err)
}

func (r *rolloutInput) note(err error) error {
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return err
}

// rolloutContentError is a failure the bytes of one compressed generation
// decide alone: reading the same generation again cannot change it.
type rolloutContentError struct{ err error }

func (e *rolloutContentError) Error() string { return e.err.Error() }
func (e *rolloutContentError) Unwrap() error { return e.err }

// failure separates what the bytes of a compressed generation decide from a
// failure to read that generation.
func (r *rolloutInput) failure(src Source, err error) error {
	if !src.Compressed() || r.ctx.Err() != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if changed := Validate(src); changed != nil {
		return changed
	}
	return &rolloutContentError{err}
}

// ReadRollout streams one immutable generation. On a matching prior prefix it
// hashes those bytes without decoding their JSON records. Initial or reset
// scans pass a nil verifier. Reducers must publish only after a successful EOF.
func ReadRollout(ctx context.Context, src Source, open func(string) (io.ReadCloser, error), prior int64,
	partial []byte, verify func(PrefixProof) bool, consume func(Record)) (RolloutCapture, error) {
	return ReadRolloutWithMetrics(ctx, src, open, prior, partial, verify, consume, nil)
}

// ReadRolloutWithMetrics measures a plain stream once, or the physical and
// decoded sides of a compressed stream separately. Prefix checks served by
// that same stream add no I/O. A separate validation read is counted when
// performed, including on subsequent calls to the returned Validate.
func ReadRolloutWithMetrics(ctx context.Context, src Source, open func(string) (io.ReadCloser, error), prior int64,
	partial []byte, verify func(PrefixProof) bool, consume func(Record), metrics *Metrics) (RolloutCapture, error) {
	return readRollout(ctx, src, open, prior, partial, verify, consume, rolloutLimit, metrics)
}

func readRollout(ctx context.Context, src Source, open func(string) (io.ReadCloser, error), prior int64,
	partial []byte, verify func(PrefixProof) bool, consume func(Record), decodedLimit int64, metrics *Metrics) (RolloutCapture, error) {
	if err := validateRolloutObservation(src); err != nil {
		return RolloutCapture{}, err
	}
	file, err := open(src.PhysicalPath())
	if err != nil {
		return RolloutCapture{}, err
	}
	defer file.Close()
	// Check the opened descriptor before reading, when the opener provides
	// stat. Test and instrumentation wrappers can expose just Read and Close.
	if handle, ok := file.(interface{ Stat() (os.FileInfo, error) }); ok {
		info, err := handle.Stat()
		if err != nil {
			return RolloutCapture{}, err
		}
		if !rolloutRangeAvailable(src, info) {
			return RolloutCapture{}, ErrSourceChanged
		}
	}
	var input io.Reader = file
	kind, limit := ReadPlain, src.Size
	physical := &rolloutInput{ctx: ctx, src: file, left: src.Size}
	if src.Compressed() {
		if src.Size == 0 {
			return RolloutCapture{}, physical.failure(src, io.ErrUnexpectedEOF)
		}
		var compressed io.Reader = file
		if readset.Enabled {
			compressed = readset.Reader(file, readset.Domain(ctx), src.Path, "compressed_input", "zstd_frame")
		}
		physical.src = metrics.MeasureRead(compressed, ReadCompressed)
		decoder, err := newRolloutDecoder(physical)
		if err != nil {
			return RolloutCapture{}, physical.failure(src, err)
		}
		defer decoder.Close()
		input, kind, limit = decoder, ReadDecompressed, decodedLimit
	} else if readerAt, ok := file.(io.ReaderAt); ok {
		input = io.NewSectionReader(readerAt, 0, src.Size)
	}
	if readset.Enabled {
		// The trace mirrors read_bytes and read_calls, which leave out decoder
		// output.
		measured := metrics != nil && kind == ReadPlain
		if consume == nil {
			input = readset.Proof(ctx, input, src.Path, measured, "rollout_probe")
		} else {
			input = readset.Body(ctx, input, src.Path, prior, verify != nil, measured, "")
		}
	}
	reader := bufio.NewReaderSize(&rolloutInput{ctx: ctx, src: metrics.MeasureRead(input, kind), left: limit}, 64<<10)
	digest := newPrefixDigest()
	if verify != nil {
		if _, err := io.CopyN(digest, reader, prior); err != nil {
			readset.ResolvePrefix(input, false)
			if errors.Is(err, io.EOF) {
				return RolloutCapture{}, ErrRolloutPrefix
			}
			return RolloutCapture{}, physical.failure(src, err)
		}
		accepted := verify(digest.proof())
		readset.ResolvePrefix(input, accepted)
		if !accepted {
			return RolloutCapture{}, ErrRolloutPrefix
		}
	}
	offset := prior - int64(len(partial))
	for {
		line, err := readRecordLine(reader)
		if canceled := ctx.Err(); canceled != nil {
			return RolloutCapture{}, canceled
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return RolloutCapture{}, physical.failure(src, err)
		}
		if len(line) != 0 && line[len(line)-1] == '\n' {
			_, _ = digest.Write(line)
			if len(partial) != 0 {
				line = append(append([]byte(nil), partial...), line...)
				partial = nil
			}
			end := offset + int64(len(line))
			if consume != nil {
				if err := ctx.Err(); err != nil {
					return RolloutCapture{}, err
				}
				var value map[string]any
				malformed := json.Unmarshal(line[:len(line)-1], &value) != nil
				if err := ctx.Err(); err != nil {
					return RolloutCapture{}, err
				}
				consume(Record{Offset: offset, End: end, Kind: classify(value), Value: value, Malformed: malformed})
			}
			offset = end
		}
		if errors.Is(err, io.EOF) {
			complete := digest.proof()
			_, _ = digest.Write(line)
			whole := digest.proof()
			end := offset + int64(len(partial)+len(line))
			if src.Compressed() && end == 0 {
				return RolloutCapture{}, physical.failure(src, io.ErrUnexpectedEOF)
			}
			if !src.Compressed() && end != src.Size {
				return RolloutCapture{}, ErrSourceChanged
			}
			validate := func() error { return validateRolloutCapture(ctx, src, whole.Digest, metrics) }
			if err = validate(); err != nil {
				return RolloutCapture{}, err
			}
			capture := RolloutCapture{Complete: complete, Whole: whole, Cursor: offset, Incomplete: end != offset, Validate: validate}
			if !src.Compressed() && capture.Incomplete {
				capture.Partial = append(append([]byte(nil), partial...), line...)
			}
			return capture, nil
		}
	}
}

func rolloutRangeAvailable(src Source, info os.FileInfo) bool {
	if SameGeneration(src, info) {
		return true
	}
	return !src.Compressed() && src.Stable && FileIdentity(info) == src.Identity && info.Size() > src.Size
}

func validateRolloutObservation(src Source) error {
	if src.Compressed() {
		return Validate(src)
	}
	info, err := os.Stat(src.Path)
	if err != nil {
		return err
	}
	if !rolloutRangeAvailable(src, info) {
		return ErrSourceChanged
	}
	return nil
}

func validateRolloutCapture(ctx context.Context, src Source, digest string, metrics *Metrics) error {
	if src.Compressed() {
		return Validate(src)
	}
	file, err := os.Open(src.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if SameGeneration(src, info) {
		return nil
	}
	if !rolloutRangeAvailable(src, info) {
		return ErrSourceChanged
	}
	// A restored active rollout may grow after discovery. Publish only the
	// frozen prefix if its decoded bytes remained unchanged.
	current, err := ExtendPrefixWithMetrics(ctx, readset.At(file, readset.Domain(ctx), src.Path, "rollout_growth"), 0, src.Size, "", metrics)
	if err != nil {
		return err
	}
	if current != digest {
		return ErrSourceChanged
	}
	return validateRolloutObservation(src)
}

// Absent reports that a path does not exist, including one whose parent is
// not a directory.
func Absent(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

var errLeadsNowhere = errors.New("symbolic link leads nowhere")

// leadsNowhere reports that an absent path, or the nearest ancestor that
// exists, is a symbolic link that cannot be resolved or examined. What it
// names may return, so it is not proven gone.
func leadsNowhere(path string) bool {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSymlink == 0 {
				return false
			}
			_, err = os.Stat(path)
			return err != nil
		}
		parent := filepath.Dir(path)
		if !Absent(err) || parent == path {
			return !Absent(err)
		}
		path = parent
	}
}

// linkGeneration describes the links that keep a source from being resolved,
// with their targets. It is empty when statSource finds the source or a failure
// with another cause, and when a name cannot be examined.
func linkGeneration(client, path string) string {
	names := sourceNames(client, path)
	if _, _, err := statSource(names, os.Stat); err != errLeadsNowhere && !errors.Is(err, syscall.ELOOP) {
		return ""
	}
	var generation strings.Builder
	for _, name := range names {
		switch _, err := os.Stat(name); {
		case err == nil:
			continue // Nothing that statSource selects.
		case !Absent(err) && !errors.Is(err, syscall.ELOOP):
			return ""
		}
		for hops := 0; hops < 40; {
			info, err := os.Lstat(name)
			if err == nil {
				_, resolved := os.Stat(name)
				target, linkErr := os.Readlink(name)
				identity, changed, stable := FileGeneration(info)
				if resolved == nil || linkErr != nil || !stable {
					break
				}
				fmt.Fprintf(&generation, "%q %s %d %q\n", name, identity, changed, target)
				if hops++; !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(name), target)
				}
				name = target
				continue
			}
			parent := filepath.Dir(name)
			if parent == name || !Absent(err) && !errors.Is(err, syscall.ELOOP) {
				break
			}
			name = parent
		}
	}
	return generation.String()
}

// statSource finds the name a source has among names, in their order. A name
// that is no regular file never hides one that is. The error satisfies Absent
// only when every name is proven gone: nothing is there, or a directory is.
func statSource(names []string, stat func(string) (os.FileInfo, error)) (string, os.FileInfo, error) {
	var found string
	var info os.FileInfo
	var result error
	for _, name := range names {
		observed, err := stat(name)
		if err == nil && observed.Mode().IsRegular() {
			return name, observed, nil
		}
		if err == nil {
			if entry, entryErr := os.Lstat(name); observed.IsDir() && entryErr == nil && entry.IsDir() {
				err = os.ErrNotExist
			}
		} else if Absent(err) && leadsNowhere(name) {
			err = errLeadsNowhere
		}
		if found == "" || Absent(result) && !Absent(err) {
			found, info, result = name, observed, err
		}
		if err != nil && !Absent(err) && err != errLeadsNowhere && !errors.Is(err, syscall.ELOOP) {
			break
		}
	}
	return found, info, result
}

// sourceNames lists the names a source can have. A logical Codex path has two
// representations; the first name is read again so that a switch in either
// direction cannot hide the source. A Claude source or a directory has just one.
func sourceNames(client, path string) []string {
	plain := strings.TrimSuffix(path, ".zst")
	if client == "claude" || client == Antigravity || !strings.HasSuffix(plain, ".jsonl") {
		return []string{path}
	}
	return []string{plain, plain + ".zst", plain}
}

// SourceGone reports whether a stored source the inventory did not see may be
// treated as removed. An observed ancestor is a directory that could not be
// listed; nothing below it is removed, unless the path proves that an ancestor
// is no directory.
func SourceGone(client, path string, observed map[string]bool, stat func(string) (os.FileInfo, error)) bool {
	_, _, err := statSource(sourceNames(client, path), stat)
	if !Absent(err) || errors.Is(err, syscall.ENOTDIR) {
		return Absent(err)
	}
	return !unlisted(client, path, observed)
}

// unlistedPath is the source path of a directory that could not be listed. A
// source may have the logical name of a Codex directory, so such a directory is
// recorded by the pattern of its entries, which is no source.
func unlistedPath(client, directory string) string {
	if client == "codex" && strings.HasSuffix(strings.TrimSuffix(directory, ".zst"), ".jsonl") {
		return filepath.Join(directory, "*")
	}
	return directory
}

// displayPath is the path that names a source to the user.
func displayPath(client, path string) string {
	if directory := filepath.Dir(path); path != directory && unlistedPath(client, directory) == path {
		return directory + string(filepath.Separator)
	}
	return path
}

func unlisted(client, path string, observed map[string]bool) bool {
	for directory := filepath.Dir(path); directory != filepath.Dir(directory); directory = filepath.Dir(directory) {
		if observed[unlistedPath(client, directory)] {
			return true
		}
	}
	return false
}

// RolloutPath resolves a stored logical path for source-specific readers.
func RolloutPath(client, path string) string {
	if client == "codex" && strings.HasSuffix(path, ".jsonl") {
		if physical, _, err := statSource(sourceNames(client, path), os.Stat); err == nil {
			return physical
		}
	}
	return path
}

func newRolloutDecoder(file io.Reader) (*zstd.Decoder, error) {
	return zstd.NewReader(file, zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxWindow(rolloutWindow), zstd.WithDecoderMaxMemory(rolloutWindow),
		zstd.WithDecodeBuffersBelow(0))
}

// OpenRolloutContent allows read-only inspectors to read the physical
// representation while retaining the logical path in their output.
func OpenRolloutContent(client, path string) (io.Reader, func(), error) {
	input, _, closeInput, err := openRolloutContentFile(client, RolloutPath(client, path), ConsumerUsage)
	return input, closeInput, err
}

// OpenRolloutContentFile exposes the descriptor holding the decoded input's
// physical generation. The caller chooses the representation before opening.
func OpenRolloutContentFile(client, physical string) (io.Reader, *os.File, func(), error) {
	return openRolloutContentFile(client, physical, ConsumerSession)
}

func openRolloutContentFile(client, physical, domain string) (io.Reader, *os.File, func(), error) {
	if client == Antigravity {
		return nil, nil, nil, errors.New("Antigravity source requires native path admission")
	}
	file, err := os.Open(physical)
	if err != nil {
		return nil, nil, nil, err
	}
	if client != "codex" || !strings.HasSuffix(physical, ".jsonl.zst") {
		return file, file, func() { _ = file.Close() }, nil
	}
	var input io.Reader = file
	if readset.Enabled {
		input = readset.Reader(file, domain, strings.TrimSuffix(physical, ".zst"), "compressed_input", "zstd_frame")
	}
	decoder, err := newRolloutDecoder(input)
	if err != nil {
		_ = file.Close()
		return nil, nil, nil, err
	}
	return &rolloutInput{ctx: context.Background(), src: decoder, left: rolloutLimit}, file,
		func() { decoder.Close(); _ = file.Close() }, nil
}

func RolloutPhysicalPath(path, identity string) string {
	return (Source{Path: path, Identity: identity}).PhysicalPath()
}
