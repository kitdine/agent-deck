//go:build agentdeck_acceptance

// Package readset writes private, opt-in acceptance evidence independently of perftrace.
package readset

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

const Enabled = true
const output = "AGENTDECK_ACCEPTANCE_READSET_OUT"

type Reason string

func Why(found, revision, replay, late bool, offset int64) Reason {
	switch {
	case late:
		return "late_evidence"
	case replay:
		return "pending_replay"
	case !found:
		return "new_source"
	case revision:
		return "parser_revision"
	case offset > 0:
		return "append"
	default:
		return "rewrite"
	}
}

type scope struct {
	domain, path string
	reason       Reason
}
type key struct{}

func With(ctx context.Context, domain, path string, reason Reason) context.Context {
	if os.Getenv(output) == "" {
		return ctx
	}
	return context.WithValue(ctx, key{}, scope{domain, path, reason})
}

type event struct {
	Domain      string `json:"domain"`
	Source      string `json:"source"`
	Phase       string `json:"phase"`
	Reason      string `json:"reason"`
	Bytes       int64  `json:"bytes"`
	Calls       int    `json:"calls"`
	MetricBytes int64  `json:"metric_bytes"`
	MetricCalls int    `json:"metric_calls"`
}

var mu sync.Mutex
var outputs = map[string]os.FileInfo{}

// Keep even project names, session identifiers and foreign roots out of evidence.
func source(path string) string {
	path = filepath.Clean(path)
	if os.Getenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE") != "0" {
		for _, name := range []string{"AGENTDECK_ACCEPTANCE_READSET_ROOT", "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", "HOME"} {
			if root := os.Getenv(name); root != "" && strings.HasPrefix(path, filepath.Clean(root)+"/") {
				path = "<root>" + strings.TrimPrefix(path, filepath.Clean(root))
				break
			}
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}

// One append per event, including EOF calls. Never silently accept incomplete evidence.
func emit(e event) {
	out := os.Getenv(output)
	if out == "" {
		return
	}
	e.Source = source(e.Source)
	mu.Lock()
	defer mu.Unlock()
	flags := os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	previous := outputs[out]
	if previous == nil {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(out, flags, 0600)
	if err != nil {
		panic("readset: cannot open output")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || previous != nil && !os.SameFile(previous, info) {
		f.Close()
		panic("readset: output must be a private regular file")
	}
	outputs[out] = info
	err = json.NewEncoder(f).Encode(e)
	if f.Close() != nil || err != nil {
		panic("readset: output incomplete")
	}
}

type reader struct {
	io.Reader
	event    event
	prefix   int64
	pending  event
	measured bool
}

type atReader struct {
	io.ReaderAt
	event event
}

func (r *atReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	e := r.event
	e.Bytes = int64(n)
	emit(e)
	return n, err
}

func (r *reader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	e := r.event
	e.Bytes = int64(n)
	if r.measured {
		e.MetricBytes = e.Bytes
		e.MetricCalls = 1
	}
	// Buffered decoded input can cross the proof boundary in one call.
	if r.prefix > 0 {
		proof := e
		proof.Phase = "prefix_verify"
		proof.Reason = "rollout_prefix"
		proof.Bytes = min(e.Bytes, r.prefix)
		r.prefix -= proof.Bytes
		emit(proof)
		e.Bytes -= proof.Bytes
		if e.Bytes == 0 {
			return n, err
		}
		// The metrics of the call belong to the prefix as well.
		e.Calls, e.MetricBytes, e.MetricCalls = 0, 0, 0
		// Only the read crossing prior can be pending. CopyN stops here.
		r.pending = e
		return n, err
	}
	emit(e)
	return n, err
}

func Reader(r io.Reader, domain, path, phase, reason string) io.Reader {
	if os.Getenv(output) == "" {
		return r
	}
	return &reader{Reader: r, event: event{Domain: domain, Source: path, Phase: phase, Reason: reason, Calls: 1}}
}

func At(r io.ReaderAt, domain, path, reason string) io.ReaderAt {
	if os.Getenv(output) == "" {
		return r
	}
	return &atReader{ReaderAt: r, event: event{Domain: domain, Source: path, Phase: "prefix_verify", Reason: reason, Calls: 1}}
}

func Proof(ctx context.Context, r io.Reader, path string, measured bool, reason string) io.Reader {
	s, _ := ctx.Value(key{}).(scope)
	if s.path != "" {
		path = s.path
	}
	if s.domain == "" {
		s.domain = "usage"
	}
	proof := Reader(r, s.domain, path, "prefix_verify", reason)
	if recorder, ok := proof.(*reader); ok {
		recorder.measured = measured
	}
	return proof
}

func Body(ctx context.Context, r io.Reader, path string, prior int64, verify, measured bool, reason string) io.Reader {
	if os.Getenv(output) == "" {
		return r
	}
	s, _ := ctx.Value(key{}).(scope)
	if s.domain == "" {
		s.domain = "usage"
	}
	if s.path != "" && reason == "" {
		path = s.path
	}
	if reason == "" {
		reason = string(s.reason)
	}
	if reason == "" {
		reason = "record_stream"
	}

	if !verify && prior == 0 && reason == "append" {
		reason = "rewrite"
	}
	if !verify {
		prior = 0
	}
	return &reader{Reader: r, event: event{Domain: s.domain, Source: path, Phase: "parse", Reason: reason, Calls: 1}, prefix: prior, measured: measured}
}

// Shared attributes the intersection to each consumer. Charge the physical
// call to one domain only, even if both intervals cover the entire buffer.
type Plan struct {
	Domain     string
	Reason     Reason
	Start, End int64
}

func Shared(r io.Reader, path string, start int64, measured bool, plans []Plan) io.Reader {
	if os.Getenv(output) == "" {
		return r
	}
	return &shared{r, path, start, measured, plans}
}

type shared struct {
	io.Reader
	path     string
	offset   int64
	measured bool
	plans    []Plan
}

func (r *shared) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	end := r.offset + int64(n)
	charged := false
	for _, plan := range r.plans {
		size := max(int64(0), min(end, plan.End)-max(r.offset, plan.Start))
		if size == 0 && n > 0 {
			continue
		}
		reason := plan.Reason
		if reason == "" {
			reason = "record_stream"
		}
		e := event{Domain: plan.Domain, Source: r.path, Phase: "parse", Reason: string(reason), Bytes: size, Calls: 1}
		if r.measured && !charged {
			e.MetricBytes = int64(n)
			e.MetricCalls = 1
		}
		emit(e)
		charged = true
	}
	r.offset = end
	return n, err
}

func Domain(ctx context.Context) string {
	s, _ := ctx.Value(key{}).(scope)
	if s.domain == "" {
		return "usage"
	}
	return s.domain
}

func Replica(ctx context.Context, path string) context.Context {
	return With(ctx, Domain(ctx), path, "replica_evidence")
}

// Journal segment names are stable across clones of the same state directory.
func Journal(r io.Reader, path string) io.Reader {
	if os.Getenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE") != "0" {
		path = filepath.Base(path)
	}
	return Reader(r, "usage", path, "parse", "journal_drain")
}

// ResolvePrefix accounts for buffered bytes only once verification has decided
// whether they can enter the parser. The prefix already owns the Read call.
func ResolvePrefix(input io.Reader, accepted bool) {
	r, ok := input.(*reader)
	if !ok || r.pending.Bytes == 0 {
		return
	}
	e := r.pending
	r.pending = event{}
	if !accepted {
		e.Phase = "prefix_verify"
		e.Reason = "rejected_prefetch"
	}
	emit(e)
}

func SessionReason(rebuild, found, revision bool, offset int64) Reason {
	if rebuild {
		return "session_rebuild"
	}
	return Why(found, revision, false, false, offset)
}
