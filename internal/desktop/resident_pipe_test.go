package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/buildinfo"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

var residentFixtureBuild = buildinfo.Identity{
	Version: "fixture", Commit: "commit", Branch: "branch", BuildTime: "build-time", GoVersion: "go-test",
}

const residentFixtureSession = "0123456789abcdef0123456789abcdef"

var residentFixtureRoot = strings.Repeat("a", 64)

func residentFixtureServer() ResidentServer {
	return ResidentServer{
		Build: residentFixtureBuild,
		Resolve: func(context.Context) (ResidentBinding, error) {
			return ResidentBinding{RootIdentity: residentFixtureRoot, InstallationIdentity: "fixture owner"}, nil
		},
		CheckDescriptors: func() error { return nil },
		ReleaseOwnership: func() error { return nil },
		read: func(context.Context, Service, residentFrame) (*output.Envelope, bool, error) {
			return nil, true, nil
		},
	}
}

type residentPipeFixture struct {
	input  *io.PipeWriter
	output *io.PipeReader
	done   chan struct{}
	err    error
}

func newResidentPipeFixture(t *testing.T, server ResidentServer, wrapWriter func(io.WriteCloser) io.WriteCloser) *residentPipeFixture {
	t.Helper()
	readEnd, testWriter := io.Pipe()
	testReader, writeEnd := io.Pipe()
	var output io.WriteCloser = writeEnd
	if wrapWriter != nil {
		output = wrapWriter(output)
	}
	p := &residentPipeFixture{input: testWriter, output: testReader, done: make(chan struct{})}
	go func() {
		p.err = server.Serve(t.Context(), readEnd, output)
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = p.input.Close()
		_ = p.output.Close()
		p.wait(t)
	})
	return p
}

func awaitResident[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(8 * time.Second):
		t.Fatal("resident pipe fixture did not make progress")
		var zero T
		return zero
	}
}

func (p *residentPipeFixture) wait(t *testing.T) error {
	t.Helper()
	awaitResident(t, p.done)
	return p.err
}

func (p *residentPipeFixture) send(t *testing.T, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	p.sendRaw(t, body)
}

func (p *residentPipeFixture) sendRaw(t *testing.T, body []byte) {
	t.Helper()
	framed := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	framed = append(framed, body...)
	written := make(chan error, 1)
	go func() {
		_, err := p.input.Write(framed)
		written <- err
	}()
	if err := awaitResident(t, written); err != nil {
		t.Fatal(err)
	}
}

type residentTestResponse struct {
	reply residentReply
	err   error
}

func (p *residentPipeFixture) readAsync() <-chan residentTestResponse {
	response := make(chan residentTestResponse, 1)
	go func() {
		var received residentTestResponse
		var length [4]byte
		if _, received.err = io.ReadFull(p.output, length[:]); received.err == nil {
			n := binary.BigEndian.Uint32(length[:])
			if n == 0 || n > residentServingBytes {
				received.err = errors.New("invalid reply length")
			} else {
				body := make([]byte, n)
				if _, received.err = io.ReadFull(p.output, body); received.err == nil {
					received.err = json.Unmarshal(body, &received.reply)
				}
			}
		}
		response <- received
	}()
	return response
}

func (p *residentPipeFixture) read(t *testing.T) residentReply {
	t.Helper()
	got := awaitResident(t, p.readAsync())
	if got.err != nil {
		t.Fatal(got.err)
	}
	return got.reply
}

func residentHello() map[string]any {
	return map[string]any{"type": "hello", "session": residentFixtureSession, "protocol": ResidentProtocolVersion,
		"build": residentFixtureBuild, "root_identity": residentFixtureRoot}
}

func (p *residentPipeFixture) hello(t *testing.T) {
	t.Helper()
	p.send(t, residentHello())
	reply := p.read(t)
	if reply.Type != "ack" || reply.Session != residentFixtureSession || reply.RootIdentity != residentFixtureRoot ||
		reply.Build == nil || *reply.Build != residentFixtureBuild || reply.Protocol != ResidentProtocolVersion || reply.ID != 0 {
		t.Fatalf("unexpected acknowledgement: %+v", reply)
	}
}

func residentTestRequest(id uint64) map[string]any {
	return map[string]any{"type": "request", "session": residentFixtureSession, "id": id, "remaining_ms": 20000,
		"op": "serving", "params": map[string]any{"recent_limit": 1}}
}

func TestResidentPipeFrameBounds(t *testing.T) {
	for _, test := range []struct {
		name string
		wire []byte
		want error
	}{
		{"eof", nil, io.EOF},
		{"short_header", []byte{0, 0, 0}, ErrResidentProtocol},
		{"short_payload", []byte{0, 0, 0, 3, '{', '}'}, ErrResidentProtocol},
		{"empty_payload", []byte{0, 0, 0, 0}, ErrResidentProtocol},
		{"invalid_utf8", []byte{0, 0, 0, 1, 0xff}, ErrResidentProtocol},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := readResidentFrame(bytes.NewReader(test.wire)); !errors.Is(err, test.want) {
				t.Fatalf("read error %v, want %v", err, test.want)
			}
		})
	}
	tooLong := bytes.NewReader(append(binary.BigEndian.AppendUint32(nil, residentRequestBytes+1), 'x'))
	if _, err := readResidentFrame(tooLong); !errors.Is(err, ErrResidentProtocol) || tooLong.Len() != 1 {
		t.Fatalf("oversized frame consumed its body: remaining=%d, err=%v", tooLong.Len(), err)
	}
	b := new(bytes.Buffer)
	if err := writeResidentFrame(b, residentOutgoing{reply: residentReply{Type: "result", ID: 1, Session: residentFixtureSession},
		limit: 4, deadline: time.Now().Add(time.Second)}); !errors.Is(err, ErrResidentProtocol) || b.Len() != 0 {
		t.Fatalf("oversized result emitted %d bytes, err=%v", b.Len(), err)
	}
}

func TestResidentPipeRejectsBadPairingAndFrames(t *testing.T) {
	for _, bad := range []string{"version", "build", "root", "request_before_hello"} {
		t.Run(bad, func(t *testing.T) {
			p := newResidentPipeFixture(t, residentFixtureServer(), nil)
			frame := residentHello()
			want := ErrResidentProtocol
			switch bad {
			case "version":
				frame["protocol"] = ResidentProtocolVersion + 1
			case "build":
				other := residentFixtureBuild
				other.Commit = "other"
				frame["build"] = other
			case "root":
				frame["root_identity"] = strings.Repeat("b", 64)
				want = ErrResidentIdentity
			case "request_before_hello":
				frame = residentTestRequest(1)
			}
			p.send(t, frame)
			if err := p.wait(t); !errors.Is(err, want) || awaitResident(t, p.readAsync()).err != io.EOF {
				t.Fatalf("bad pairing completed: %v", err)
			}
		})
	}
	const request = `{"type":"request","session":"` + residentFixtureSession + `","id":1,"remaining_ms":20000,"op":"serving","params":{}}`
	badFrames := map[string]string{
		"second_hello":     "",
		"wrong_session":    strings.Replace(request, residentFixtureSession, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 1),
		"disallowed_op":    strings.Replace(request, "serving", "refresh-indexes", 1),
		"unexpected_field": strings.Replace(request, `"id":1`, `"id":1,"state_root":"/fixture"`, 1),
		"duplicate_id":     strings.Replace(request, `"id":1`, `"id":1,"id":2`, 1),
		"case_variant":     strings.Replace(request, `"id"`, `"ID"`, 1),
		"wrong_timeout":    strings.Replace(request, "20000", "30001", 1),
		"trailing_json":    request + `{}`,
		"unknown_param":    strings.Replace(request, `"params":{}`, `"params":{"recent_limit":2,"file":"/fixture"}`, 1),
		"duplicate_param":  strings.Replace(request, `"params":{}`, `"params":{"recent_limit":2,"recent_limit":3}`, 1),
		"null_param":       strings.Replace(request, `"params":{}`, `"params":{"recent_limit":null}`, 1),
		"null_request_id":  strings.Replace(request, `"params":{}`, `"params":{"request_id":null}`, 1),
		"typed_request_id": strings.Replace(request, `"params":{}`, `"params":{"request_id":7}`, 1),
		"scope_request_id": strings.Replace(strings.Replace(request, "serving", "session-scope", 1), `"params":{}`, `"params":{"scope":"work","request_id":"scope-1"}`, 1),
		"cancel_future":    `{"type":"cancel","session":"` + residentFixtureSession + `","id":99}`,
	}
	for name, body := range badFrames {
		t.Run(name, func(t *testing.T) {
			server := residentFixtureServer()
			var reads atomic.Int64
			server.read = func(context.Context, Service, residentFrame) (*output.Envelope, bool, error) {
				reads.Add(1)
				return nil, true, nil
			}
			p := newResidentPipeFixture(t, server, nil)
			p.hello(t)
			if name == "second_hello" {
				p.send(t, residentHello())
			} else {
				p.sendRaw(t, []byte(body))
			}
			if err := p.wait(t); !errors.Is(err, ErrResidentProtocol) || reads.Load() != 0 {
				t.Fatalf("invalid request reached a read: calls=%d, err=%v", reads.Load(), err)
			}
		})
	}
}

func TestResidentPipeRequestOrdering(t *testing.T) {
	t.Run("duplicate_id", func(t *testing.T) {
		p := newResidentPipeFixture(t, residentFixtureServer(), nil)
		p.hello(t)
		p.send(t, residentTestRequest(3))
		if reply := p.read(t); reply.Type != "result" || reply.ID != 3 || !reply.Miss || reply.Data != nil {
			t.Fatalf("unexpected miss: %+v", reply)
		}
		p.send(t, residentTestRequest(3))
		if err := p.wait(t); !errors.Is(err, ErrResidentProtocol) {
			t.Fatalf("duplicate sequence: %v", err)
		}
	})
	t.Run("overlapping", func(t *testing.T) {
		server := residentFixtureServer()
		entered, returned := make(chan struct{}), make(chan struct{})
		server.read = func(ctx context.Context, _ Service, _ residentFrame) (*output.Envelope, bool, error) {
			close(entered)
			<-ctx.Done()
			close(returned)
			return nil, false, ctx.Err()
		}
		p := newResidentPipeFixture(t, server, nil)
		p.hello(t)
		p.send(t, residentTestRequest(1))
		awaitResident(t, entered)
		p.send(t, residentTestRequest(2))
		if err := p.wait(t); !errors.Is(err, ErrResidentProtocol) {
			t.Fatalf("overlapping read: %v", err)
		}
		awaitResident(t, returned)
	})
}

func TestResidentPipeCancelsAndDrainsBeforeReply(t *testing.T) {
	s, _, _ := newServingFixture(t)
	server := residentFixtureServer()
	server.Resolve = func(context.Context) (ResidentBinding, error) {
		return ResidentBinding{Service: s, RootIdentity: residentFixtureRoot}, nil
	}
	entered, closedDB, checking, resumeCheck := make(chan error, 1), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var checks, released atomic.Int64
	server.read = func(ctx context.Context, s Service, frame residentFrame) (*output.Envelope, bool, error) {
		if frame.id != 1 {
			return nil, true, nil
		}
		defer close(closedDB)
		core, err := store.OpenReadOnly(ctx, s.StateRoot)
		if err != nil {
			entered <- err
			return nil, false, err
		}
		defer core.Close()
		sessions, err := store.OpenSessionsReadOnly(ctx, s.StateRoot)
		if err != nil {
			entered <- err
			return nil, false, err
		}
		defer sessions.Close()
		entered <- nil
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	server.CheckDescriptors = func() error {
		if checks.Add(1) == 2 {
			select {
			case <-closedDB:
			default:
				return errors.New("verified descriptors before closing the stores")
			}
			close(checking)
			select {
			case <-resumeCheck:
			case <-t.Context().Done():
			}
		}
		return nil
	}
	server.ReleaseOwnership = func() error { released.Store(checks.Load()); return nil }
	p := newResidentPipeFixture(t, server, nil)
	var resumeOnce atomic.Bool
	resume := func() {
		if !resumeOnce.Swap(true) {
			close(resumeCheck)
		}
	}
	t.Cleanup(resume)
	p.hello(t)
	p.send(t, residentTestRequest(1))
	if err := awaitResident(t, entered); err != nil {
		t.Fatal(err)
	}
	p.send(t, map[string]any{"type": "cancel", "session": residentFixtureSession, "id": 1})
	response := p.readAsync()
	awaitResident(t, checking)
	select {
	case early := <-response:
		t.Fatalf("reply before descriptor check: %+v", early)
	default:
	}
	resume()
	cancelled := awaitResident(t, response)
	if cancelled.err != nil || cancelled.reply.Type != "cancelled" || cancelled.reply.ID != 1 || cancelled.reply.Data != nil {
		t.Fatalf("cancellation terminal: %+v", cancelled)
	}
	p.send(t, map[string]any{"type": "cancel", "session": residentFixtureSession, "id": 1})
	p.send(t, residentTestRequest(2))
	if next := p.read(t); next.Type != "result" || next.ID != 2 || !next.Miss {
		t.Fatalf("late cancel generated an extra terminal: %+v", next)
	}
	p.send(t, map[string]any{"type": "stop", "session": residentFixtureSession})
	if err := p.wait(t); err != nil || released.Load() != 4 {
		t.Fatalf("final drain checks=%d, release observed checks=%d, err=%v", checks.Load(), released.Load(), err)
	}
}

func TestResidentPipeFailedCleanupDoesNotReplyOrUnlock(t *testing.T) {
	server := residentFixtureServer()
	var checked, released atomic.Int64
	server.CheckDescriptors = func() error {
		if checked.Add(1) == 1 {
			return nil
		}
		return errors.New("fixture retained a descriptor")
	}
	server.ReleaseOwnership = func() error { released.Add(1); return nil }
	p := newResidentPipeFixture(t, server, nil)
	p.hello(t)
	p.send(t, residentTestRequest(1))
	if err := p.wait(t); !errors.Is(err, ErrResidentCleanup) || released.Load() != 0 || awaitResident(t, p.readAsync()).err != io.EOF {
		t.Fatalf("cleanup failure escaped the drain boundary: releases=%d, err=%v", released.Load(), err)
	}
}

func TestResidentPipeRechecksBeforeAndAfterRead(t *testing.T) {
	for _, mode := range []string{"before", "during", "refused"} {
		t.Run(mode, func(t *testing.T) {
			server := residentFixtureServer()
			var moved atomic.Bool
			var reads atomic.Int64
			server.Resolve = func(context.Context) (ResidentBinding, error) {
				if !moved.Load() {
					return ResidentBinding{RootIdentity: residentFixtureRoot}, nil
				}
				if mode == "refused" {
					return ResidentBinding{}, &platform.ErrStateOwnershipRefused{Resource: "state_root", Reason: "receipt_missing"}
				}
				return ResidentBinding{RootIdentity: strings.Repeat("b", 64)}, nil
			}
			server.read = func(context.Context, Service, residentFrame) (*output.Envelope, bool, error) {
				reads.Add(1)
				moved.Store(true)
				return nil, true, nil
			}
			p := newResidentPipeFixture(t, server, nil)
			p.hello(t)
			wantCode, wantReads := ErrResidentIdentity.Error(), int64(0)
			if mode == "during" {
				wantReads = 1
			} else {
				moved.Store(true)
			}
			if mode == "refused" {
				wantCode = "state_ownership_refused"
			}
			p.send(t, residentTestRequest(1))
			reply := p.read(t)
			if reply.Type != "error" || reply.ID != 1 || reply.Error == nil || reply.Error.Code != wantCode || reply.Miss || reply.Data != nil {
				t.Fatalf("changed binding exposed a result: %+v", reply)
			}
			if err := p.wait(t); err == nil || reads.Load() != wantReads {
				t.Fatalf("changed binding reused the session: reads=%d, err=%v", reads.Load(), err)
			}
		})
	}
}

type residentSlowWriter struct {
	io.WriteCloser
	writes  int
	blocked chan struct{}
}

func (w *residentSlowWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 3 { // The first result follows the ack header and body.
		close(w.blocked)
	}
	return w.WriteCloser.Write(p)
}

func TestResidentPipeEOFUnblocksReadingAndWriting(t *testing.T) {
	for _, mode := range []string{"query", "output", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			server := residentFixtureServer()
			entered, blocked := make(chan struct{}), make(chan struct{})
			var readReturned, released atomic.Bool
			server.read = func(ctx context.Context, _ Service, _ residentFrame) (*output.Envelope, bool, error) {
				defer readReturned.Store(true)
				close(entered)
				if mode == "query" {
					<-ctx.Done()
					return nil, false, ctx.Err()
				}
				return nil, true, nil
			}
			server.ReleaseOwnership = func() error {
				if mode != "truncated" && !readReturned.Load() {
					return errors.New("released while query was in flight")
				}
				released.Store(true)
				return nil
			}
			p := newResidentPipeFixture(t, server, func(w io.WriteCloser) io.WriteCloser {
				return &residentSlowWriter{WriteCloser: w, blocked: blocked}
			})
			p.hello(t)
			var want error
			if mode == "truncated" {
				if _, err := p.input.Write([]byte{0, 0, 0, 16, '{'}); err != nil {
					t.Fatal(err)
				}
				want = ErrResidentProtocol
			} else {
				p.send(t, residentTestRequest(1))
				awaitResident(t, entered)
				if mode == "output" {
					awaitResident(t, blocked)
				}
			}
			if err := p.input.Close(); err != nil {
				t.Fatal(err)
			}
			if err := p.wait(t); !errors.Is(err, want) || !released.Load() {
				t.Fatalf("EOF cleanup: released=%v, err=%v, want %v", released.Load(), err, want)
			}
		})
	}
}

func TestResidentPipeEOFWhilePairing(t *testing.T) {
	server := residentFixtureServer()
	checking := make(chan struct{})
	server.Resolve = func(ctx context.Context) (ResidentBinding, error) {
		close(checking)
		<-ctx.Done()
		return ResidentBinding{}, ctx.Err()
	}
	p := newResidentPipeFixture(t, server, nil)
	p.send(t, residentHello())
	awaitResident(t, checking)
	if err := p.input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.wait(t); err != nil || awaitResident(t, p.readAsync()).err != io.EOF {
		t.Fatalf("parent loss did not stop pairing: %v", err)
	}
}

func TestResidentPipeCallerDeadline(t *testing.T) {
	server := residentFixtureServer()
	server.read = func(ctx context.Context, _ Service, _ residentFrame) (*output.Envelope, bool, error) {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	p := newResidentPipeFixture(t, server, nil)
	p.hello(t)
	request := residentTestRequest(1)
	request["remaining_ms"] = 30
	p.send(t, request)
	if reply := p.read(t); reply.ID != 1 || reply.Type != "error" || reply.Error == nil || reply.Error.Code != "deadline_exceeded" {
		t.Fatalf("deadline terminal: %+v", reply)
	}
}

type residentBudgetWriter struct {
	bytes.Buffer
	deadline time.Time
	tried    []byte
	tryErr   error
}

func (w *residentBudgetWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func (w *residentBudgetWriter) TryWriteResidentFrame(frame []byte) error {
	w.tried = frame
	return w.tryErr
}

func TestResidentPipeResponseWriteBudget(t *testing.T) {
	now := time.Now()
	deadline := now.Add(2 * time.Second)
	message := residentOutgoing{reply: residentReply{Type: "cancelled", Session: residentFixtureSession, ID: 1},
		limit: residentRequestBytes, deadline: deadline}
	w := new(residentBudgetWriter)
	if err := writeResidentFrame(w, message); err != nil || w.deadline != deadline || len(w.tried) != 0 || w.Len() == 0 {
		t.Fatalf("cancel acknowledgement changed its write budget: deadline=%v, try=%d, err=%v", w.deadline, len(w.tried), err)
	}
	message.reply.Type = "result"
	message.reply.Miss = true
	message.deadline = now.Add(-time.Second)
	w = new(residentBudgetWriter)
	if err := writeResidentFrame(w, message); err != nil || !w.deadline.IsZero() || w.Len() != 0 || len(w.tried) <= 4 {
		t.Fatalf("an expired result attempted a blocking write: %+v, %v", w, err)
	}
	reply := residentReply{}
	if err := json.Unmarshal(w.tried[4:], &reply); err != nil || uint32(len(w.tried)-4) != binary.BigEndian.Uint32(w.tried[:4]) ||
		reply.Type != "error" || reply.Miss || reply.ID != 1 || reply.Error == nil || reply.Error.Code != "deadline_exceeded" {
		t.Fatalf("wrong terminal for an expired result: %+v, %v", reply, err)
	}
	w = &residentBudgetWriter{tryErr: errors.New("fixture pipe full")}
	if err := writeResidentFrame(w, message); !errors.Is(err, ErrResidentIO) || w.Len() != 0 {
		t.Fatalf("full expired pipe did not stop transport immediately: %v", err)
	}
}
