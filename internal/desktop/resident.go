package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/buildinfo"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	ResidentProtocolVersion = 1
	ResidentRequestTimeout  = 30 * time.Second
	residentRequestBytes    = 16 << 10
	residentServingBytes    = 8 << 20
	residentScopeBytes      = 512 << 10
)

var (
	ErrResidentProtocol = errors.New("resident_protocol_error")
	ErrResidentIdentity = errors.New("resident_identity_changed")
	ErrResidentCleanup  = errors.New("resident_cleanup_failed")
	ErrResidentIO       = errors.New("resident_pipe_failed")
	errResidentEOF      = errors.New("resident parent closed its input")
)

// ResidentBinding is resolved afresh against the process's ownership session.
// Only the root digest is sent to the parent. InstallationIdentity stays local.
type ResidentBinding struct {
	Service              Service
	RootIdentity         string
	InstallationIdentity string
}

func (b ResidentBinding) matches(other ResidentBinding) bool {
	return b.RootIdentity == other.RootIdentity && b.InstallationIdentity == other.InstallationIdentity
}

// ResidentServer owns one private pipe session. The descriptor check runs after
// process read pools have closed, including on cancellation and shutdown.
type ResidentServer struct {
	Build            buildinfo.Identity
	Resolve          func(context.Context) (ResidentBinding, error)
	CheckDescriptors func() error
	ReleaseOwnership func() error
	read             func(context.Context, Service, residentFrame) (*output.Envelope, bool, error)
}

type residentFrame struct {
	kind, session, root, op string
	protocol                int
	build                   buildinfo.Identity
	id                      uint64
	remainingMS             int64
	serving                 Request
	scope                   SessionScopeRequest
	parameterError          error
}

type residentReply struct {
	Type         string              `json:"type"`
	Session      string              `json:"session"`
	ID           uint64              `json:"id,omitempty"`
	Protocol     int                 `json:"protocol,omitempty"`
	Build        *buildinfo.Identity `json:"build,omitempty"`
	RootIdentity string              `json:"root_identity,omitempty"`
	Data         *output.Envelope    `json:"data,omitempty"`
	Miss         bool                `json:"miss,omitempty"`
	Error        *output.Error       `json:"error,omitempty"`
}

type residentIncoming struct {
	frame    residentFrame
	received time.Time
}

type residentOutgoing struct {
	reply      residentReply
	limit      int
	deadline   time.Time
	closeAfter error
}

type residentWork struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan residentResult
}

type residentResult struct {
	out     residentOutgoing
	cleanup error
}

// Serve uses one reader and one writer, so controls can arrive while a query
// runs or while the parent is slow to consume a response. At most one query
// runs and at most one reply can wait behind the writer's current frame. The
// pipe ends must be closable while a Read or Write is blocked.
func (s ResidentServer) Serve(ctx context.Context, input io.ReadCloser, output io.WriteCloser) (err error) {
	ctx, stop := context.WithCancelCause(ctx)
	closePipes := sync.OnceFunc(func() {
		_ = input.Close()
		_ = output.Close()
	})
	stopClosing := context.AfterFunc(ctx, closePipes)
	reads := make(chan residentIncoming)
	writes := make(chan residentOutgoing)
	writerDone := make(chan error, 1)
	var pumps sync.WaitGroup
	pumps.Go(func() { residentReadPump(ctx, input, reads, stop) })
	pumps.Go(func() { writerDone <- residentWritePump(ctx, output, writes) })

	var active *residentWork
	var cleanupErr error
	defer func() {
		stop(nil)
		closePipes()
		stopClosing()
		if active != nil {
			active.cancel()
			cleanupErr = (<-active.done).cleanup
		}
		pumps.Wait()
		if cleanupErr == nil {
			cleanupErr = s.closeReads()
		}
		if cleanupErr != nil {
			err = errors.Join(err, ErrResidentCleanup, cleanupErr)
			return
		}
		// A failure to prove drain leaves the flock to kernel process exit.
		if releaseErr := s.ReleaseOwnership(); releaseErr != nil {
			err = errors.Join(err, ErrResidentCleanup, releaseErr)
		}
	}()

	var bound ResidentBinding
	var session string
	var lastID uint64
	var queued *residentOutgoing
	closing := false
	for {
		var completions <-chan residentResult
		if active != nil {
			completions = active.done
		}
		var send chan<- residentOutgoing
		var outgoing residentOutgoing
		if queued != nil {
			send, outgoing = writes, *queued
		}
		select {
		case <-ctx.Done():
			return residentPipeCause(ctx)
		case writeErr := <-writerDone:
			if ctx.Err() != nil {
				return residentPipeCause(ctx)
			}
			return writeErr
		case send <- outgoing:
			queued = nil
		case done := <-completions:
			if done.cleanup != nil {
				cleanupErr = done.cleanup
				active.cancel()
				active = nil
				return ErrResidentCleanup
			}
			if done.out.closeAfter == nil && active.ctx.Err() != nil {
				done.out.reply.finishWithError(active.ctx.Err())
			}
			active.cancel()
			active = nil
			queued = &done.out
			closing = done.out.closeAfter != nil
		case next := <-reads:
			frame := next.frame
			if session == "" {
				if frame.kind != "hello" || frame.protocol != ResidentProtocolVersion || frame.build != s.Build {
					return ErrResidentProtocol
				}
				var err error
				bound, err = s.Resolve(ctx)
				if ctx.Err() != nil {
					return residentPipeCause(ctx)
				}
				if err != nil {
					return err
				}
				if frame.root != bound.RootIdentity {
					return ErrResidentIdentity
				}
				if err := s.CheckDescriptors(); err != nil {
					cleanupErr = err
					return ErrResidentCleanup
				}
				session = frame.session
				queued = &residentOutgoing{reply: residentReply{Type: "ack", Session: session,
					Protocol: ResidentProtocolVersion, Build: &s.Build, RootIdentity: bound.RootIdentity},
					limit: residentRequestBytes, deadline: next.received.Add(ResidentRequestTimeout)}
				continue
			}
			if frame.session != session {
				return ErrResidentProtocol
			}
			switch frame.kind {
			case "stop":
				return nil
			case "cancel":
				if frame.id != lastID {
					return ErrResidentProtocol
				}
				// A cancel can cross the last response in flight. Once that
				// response is committed, the cancel has no second terminal.
				if active != nil {
					active.cancel()
				}
			case "request":
				if closing || active != nil || queued != nil || frame.id <= lastID {
					return ErrResidentProtocol
				}
				lastID = frame.id
				deadline := next.received.Add(time.Duration(frame.remainingMS) * time.Millisecond)
				requestCtx, cancel := context.WithDeadline(ctx, deadline)
				work := &residentWork{ctx: requestCtx, cancel: cancel, done: make(chan residentResult, 1)}
				active = work
				go func() { work.done <- s.runRead(requestCtx, bound, frame, deadline) }()
			default:
				return ErrResidentProtocol
			}
		}
	}
}

func residentPipeCause(ctx context.Context) error {
	cause := context.Cause(ctx)
	if cause == errResidentEOF {
		return nil
	}
	return cause
}

func (s ResidentServer) closeReads() error {
	return errors.Join(store.CloseReadPools(), s.CheckDescriptors())
}

func (s ResidentServer) runRead(ctx context.Context, bound ResidentBinding, frame residentFrame, deadline time.Time) residentResult {
	limit := residentScopeBytes
	if frame.op == "serving" {
		limit = residentServingBytes
	}
	result := residentResult{out: residentOutgoing{
		reply: residentReply{Type: "result", Session: frame.session, ID: frame.id}, limit: limit, deadline: deadline,
	}}
	var readErr error
	current, bindingErr := s.recheck(ctx, bound)
	if bindingErr == nil {
		read := s.read
		if read == nil {
			read = readResidentData
		}
		result.out.reply.Data, result.out.reply.Miss, readErr = read(ctx, current.Service, frame)
	}
	result.cleanup = s.closeReads()
	if result.cleanup != nil {
		return result
	}
	if bindingErr == nil && ctx.Err() == nil {
		_, bindingErr = s.recheck(ctx, bound)
	}
	var refused *platform.ErrStateOwnershipRefused
	switch {
	case bindingErr != nil && !errors.Is(bindingErr, context.Canceled) && !errors.Is(bindingErr, context.DeadlineExceeded):
		result.out.closeAfter = bindingErr
		result.out.reply.finishWithError(bindingErr)
	case errors.As(readErr, &refused):
		result.out.closeAfter = readErr
		result.out.reply.finishWithError(readErr)
	case ctx.Err() != nil:
		result.out.reply.finishWithError(ctx.Err())
	case bindingErr != nil:
		result.out.reply.finishWithError(bindingErr)
	case readErr != nil:
		result.out.reply.finishWithError(readErr)
	}
	return result
}

func (s ResidentServer) recheck(ctx context.Context, bound ResidentBinding) (ResidentBinding, error) {
	if err := ctx.Err(); err != nil {
		return ResidentBinding{}, err
	}
	got, err := s.Resolve(ctx)
	if err != nil {
		return ResidentBinding{}, err
	}
	if !bound.matches(got) {
		return ResidentBinding{}, ErrResidentIdentity
	}
	return got, ctx.Err()
}

func readResidentData(ctx context.Context, s Service, frame residentFrame) (*output.Envelope, bool, error) {
	if frame.parameterError != nil {
		return nil, false, frame.parameterError
	}
	var envelope output.Envelope
	switch frame.op {
	case "serving":
		snapshot, hit, err := s.ReadResidentServingSnapshot(ctx, frame.serving)
		if err != nil || !hit {
			return nil, err == nil, err
		}
		envelope = output.New("desktop.serving", snapshot, s.now())
		envelope.Partial = snapshot.Payload.Partial
		envelope.Warnings = append(envelope.Warnings, snapshot.Payload.Warnings...)
	case "session-scope":
		view, err := s.SessionScopeView(ctx, frame.scope)
		if err != nil {
			return nil, false, err
		}
		envelope = output.New("desktop.session-scope", view, s.now())
		addResidentScopeStatus(&envelope, view)
	case "session-scope-batch":
		batch, err := s.SessionScopeBatch(ctx, frame.scope)
		if err != nil {
			return nil, false, err
		}
		envelope = output.New("desktop.session-scope-batch", batch, s.now())
		for _, view := range batch.Views {
			addResidentScopeStatus(&envelope, view)
		}
	default:
		return nil, false, ErrResidentProtocol
	}
	return &envelope, false, nil
}

func addResidentScopeStatus(envelope *output.Envelope, view SessionScopeView) {
	envelope.Partial = envelope.Partial || !view.Available
	if view.Reason != nil && !slices.Contains(envelope.Warnings, *view.Reason) {
		envelope.Warnings = append(envelope.Warnings, *view.Reason)
	}
}

func (r *residentReply) finishWithError(err error) {
	r.Data, r.Miss, r.Error = nil, false, nil
	if errors.Is(err, context.Canceled) {
		r.Type = "cancelled"
		return
	}
	r.Type = "error"
	var refused *platform.ErrStateOwnershipRefused
	var ahead *store.SchemaAhead
	switch {
	case errors.As(err, &refused):
		r.Error = &output.Error{Code: "state_ownership_refused", Message: refused.Error(),
			Details: map[string]string{"resource": refused.Resource, "reason": refused.Reason}}
	case errors.As(err, &ahead):
		r.Error = &output.Error{Code: store.ErrSchemaAhead.Code, Message: ahead.Error()}
	case errors.Is(err, store.ErrSchemaAhead):
		r.Error = &output.Error{Code: store.ErrSchemaAhead.Code, Message: store.ErrSchemaAhead.Error()}
	case errors.Is(err, ErrInvalidRecentLimit):
		r.Error = &output.Error{Code: ErrInvalidRecentLimit.Error(), Message: err.Error()}
	case errors.Is(err, ErrInvalidRequestID):
		r.Error = &output.Error{Code: "invalid_argument", Message: err.Error()}
	case errors.Is(err, ErrInvalidSessionScope):
		r.Error = &output.Error{Code: "invalid_argument", Message: err.Error()}
	case errors.Is(err, context.DeadlineExceeded):
		r.Error = &output.Error{Code: "deadline_exceeded", Message: "Desktop read deadline exceeded."}
	case errors.Is(err, ErrResidentIdentity):
		r.Error = &output.Error{Code: ErrResidentIdentity.Error(), Message: "Desktop state identity changed."}
	default:
		r.Error = &output.Error{Code: "runtime_error", Message: "Desktop read failed."}
	}
}

func residentReadPump(ctx context.Context, input io.Reader, events chan<- residentIncoming, stop context.CancelCauseFunc) {
	for {
		body, err := readResidentFrame(input)
		if err != nil {
			if err == io.EOF {
				err = errResidentEOF
			}
			stop(err)
			return
		}
		received := time.Now()
		frame, err := decodeResidentFrame(body)
		if err != nil {
			stop(err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case events <- residentIncoming{frame: frame, received: received}:
		}
	}
}

func readResidentFrame(input io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(input, header[:]); err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		return nil, ErrResidentProtocol
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 || length > residentRequestBytes {
		return nil, ErrResidentProtocol
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(input, body); err != nil || !utf8.Valid(body) {
		return nil, ErrResidentProtocol
	}
	return body, nil
}

func residentWritePump(ctx context.Context, writer io.Writer, messages <-chan residentOutgoing) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message := <-messages:
			if err := writeResidentFrame(writer, message); err != nil {
				return err
			}
			if message.closeAfter != nil {
				return message.closeAfter
			}
		}
	}
}

func writeResidentFrame(writer io.Writer, message residentOutgoing) error {
	reply := message.reply
	expired := !time.Now().Before(message.deadline)
	if expired {
		switch reply.Type {
		case "ack":
			return ErrResidentIO
		case "result":
			reply.finishWithError(context.DeadlineExceeded)
		}
	}
	encoded, err := json.Marshal(reply)
	if err != nil || len(encoded) > message.limit {
		return ErrResidentProtocol
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(encoded)))
	// After expiry an available pipe can still take the small terminal in
	// one write. A full pipe ends the session instead of extending the budget.
	if expired {
		if pipe, ok := writer.(interface{ TryWriteResidentFrame([]byte) error }); ok {
			if err := pipe.TryWriteResidentFrame(append(header[:], encoded...)); err != nil {
				return ErrResidentIO
			}
			return nil
		}
	}
	if pipe, ok := writer.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if err := pipe.SetWriteDeadline(message.deadline); err != nil {
			return ErrResidentIO
		}
	}
	for _, part := range [][]byte{header[:], encoded} {
		if n, err := writer.Write(part); err != nil || n != len(part) {
			return ErrResidentIO
		}
	}
	return nil
}

// Exact member names and duplicate rejection matter here because the members
// identify the operation and the request to which a terminal belongs.
type residentFields map[string]json.RawMessage

func decodeResidentObject(body []byte) (residentFields, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, ErrResidentProtocol
	}
	fields := residentFields{}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil, ErrResidentProtocol
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, ErrResidentProtocol
		}
		fields[name] = raw
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, ErrResidentProtocol
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, ErrResidentProtocol
	}
	return fields, nil
}

func (fields residentFields) take(key string, to any, required bool) bool {
	raw, present := fields[key]
	if !present {
		return !required
	}
	delete(fields, key)
	return !bytes.Equal(raw, []byte("null")) && json.Unmarshal(raw, to) == nil
}

func decodeResidentFrame(body []byte) (residentFrame, error) {
	fields, err := decodeResidentObject(body)
	var frame residentFrame
	if err != nil || !fields.take("type", &frame.kind, true) || !fields.take("session", &frame.session, true) || !validResidentSession(frame.session) {
		return frame, ErrResidentProtocol
	}
	switch frame.kind {
	case "hello":
		var raw json.RawMessage
		if !fields.take("protocol", &frame.protocol, true) || !fields.take("build", &raw, true) ||
			!fields.take("root_identity", &frame.root, true) || !isGenerationID(frame.root) {
			return frame, ErrResidentProtocol
		}
		build, err := decodeResidentObject(raw)
		if err != nil || !build.take("version", &frame.build.Version, true) || !build.take("commit", &frame.build.Commit, true) ||
			!build.take("branch", &frame.build.Branch, true) || !build.take("build_time", &frame.build.BuildTime, true) ||
			!build.take("go_version", &frame.build.GoVersion, true) || len(build) != 0 {
			return frame, ErrResidentProtocol
		}
	case "request":
		var raw json.RawMessage
		if !fields.take("id", &frame.id, true) || frame.id == 0 || !fields.take("op", &frame.op, true) ||
			!fields.take("remaining_ms", &frame.remainingMS, true) || frame.remainingMS < 1 ||
			frame.remainingMS > ResidentRequestTimeout.Milliseconds() || !fields.take("params", &raw, true) {
			return frame, ErrResidentProtocol
		}
		if err := frame.decodeParams(raw); err != nil {
			return frame, err
		}
	case "cancel":
		if !fields.take("id", &frame.id, true) || frame.id == 0 {
			return frame, ErrResidentProtocol
		}
	case "stop":
	default:
		return frame, ErrResidentProtocol
	}
	if len(fields) != 0 {
		return frame, ErrResidentProtocol
	}
	return frame, nil
}

func validResidentSession(session string) bool {
	if len(session) != 32 || session != strings.ToLower(session) {
		return false
	}
	_, err := hex.DecodeString(session)
	return err == nil
}

func (frame *residentFrame) decodeParams(raw json.RawMessage) error {
	fields, err := decodeResidentObject(raw)
	if err != nil {
		return err
	}
	limit := DefaultRecentLimit
	if !fields.take("recent_limit", &limit, false) {
		return ErrResidentProtocol
	}
	switch frame.op {
	case "serving":
		var requestID string
		_, hasRequestID := fields["request_id"]
		if !fields.take("request_id", &requestID, false) {
			return ErrResidentProtocol
		}
		if hasRequestID && !ValidRequestID(requestID) {
			frame.parameterError = ErrInvalidRequestID
		}
		frame.serving = Request{WireVersion: WireVersion, RecentLimit: limit, RequestID: requestID}
	case "session-scope", "session-scope-batch":
		request := SessionScopeRequest{Client: "all", Period: "today", RecentLimit: limit}
		var asOf string
		if !fields.take("scope", &request.Scope, true) || !fields.take("as_of", &asOf, false) ||
			!fields.take("generation_id", &request.GenerationID, false) {
			return ErrResidentProtocol
		}
		if frame.op == "session-scope" && (!fields.take("client", &request.Client, false) || !fields.take("period", &request.Period, false)) {
			return ErrResidentProtocol
		}
		if asOf != "" {
			request.AsOf, err = time.Parse(time.RFC3339Nano, asOf)
			if err != nil {
				frame.parameterError = fmt.Errorf("%w: as_of must be an RFC 3339 time", ErrInvalidSessionScope)
			}
		}
		frame.scope = request
	default:
		return ErrResidentProtocol
	}
	if len(fields) != 0 {
		return ErrResidentProtocol
	}
	return nil
}
