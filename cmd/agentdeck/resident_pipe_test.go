package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/buildinfo"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const residentCLITestSession = "0123456789abcdef0123456789abcdef"

const residentTestIdentityBudget = time.Minute

type residentCLIResolver struct {
	account   string
	installed bool
}

func (r residentCLIResolver) AccountHome() (string, error) { return r.account, nil }

func (r residentCLIResolver) Resolve() platform.InstallationIdentity {
	if r.installed {
		if _, err := os.Stat(filepath.Join(r.account, "revoked")); errors.Is(err, os.ErrNotExist) {
			return platform.InstallationIdentity{Installed: true, Channel: "local_app"}
		}
	}
	return platform.InstallationIdentity{Reason: "receipt_missing"}
}

// The synthetic subprocess invokes the actual main dispatch with TestMain's
// platform resolver replaced before the executable can resolve any user state.
func TestResidentPipeChild(t *testing.T) {
	mode := os.Getenv("AGENTDECK_RESIDENT_TEST_CHILD")
	if mode == "" {
		t.Skip("fixture subprocess")
	}
	if mode == "sibling" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	home, account := os.Getenv("AGENTDECK_RESIDENT_TEST_HOME"), os.Getenv("AGENTDECK_RESIDENT_TEST_ACCOUNT")
	for _, path := range []string{home, account} {
		physical, err := filepath.EvalSymlinks(path)
		if err != nil || !strings.HasPrefix(physical, os.TempDir()+string(os.PathSeparator)) {
			t.Fatalf("resident subprocess requires a temporary fixture: %v", err)
		}
	}
	t.Setenv("HOME", home)
	if mode == "installed" {
		_ = os.Unsetenv("AGENTDECK_TEST_HOME")
	} else {
		t.Setenv("AGENTDECK_TEST_HOME", home)
	}
	resolver := residentCLIResolver{account: account, installed: mode == "installed"}
	processInstallationResolver = func() (platform.InstallationResolver, error) { return resolver, nil }
	// Every request starts with cold pools. Keep real SQLite reads
	// independent of race overhead without extending request deadlines.
	residentCommandContext = func() context.Context {
		budget := residentTestIdentityBudget
		if mode == "expired-identity" {
			budget = 0
		}
		return store.WithServingIdentityBudget(t.Context(), budget)
	}
	os.Args = []string{os.Args[0], residentCommand}
	if mode == "extra-arg" {
		os.Args = append(os.Args, "--state-dir", account)
	}
	// Exercise admission with the Go poller already running, including
	// when this fixture is the only test in a shard.
	startResidentTestPoller(t)
	if mode == "runtime-isolated" && os.Getenv("GODEBUG") != "updatemaxprocs=0,containermaxprocs=0" {
		t.Fatal("fixture must override only containermaxprocs")
	}
	if mode == "check-files" {
		testResidentFileCleanup(t, account)
		os.Exit(0)
	}
	if mode == "runtime-file" {
		fd := residentTestRuntimeFile(t)
		checkResidentCloexecFD(t, fd, false)
		if err := checkResidentFiles(""); !errors.Is(err, desktop.ErrResidentCleanup) {
			t.Fatalf("runtime file escaped cleanup: %v", err)
		}
	}
	residentCommandSupported = true
	// The real entry below emits only a fixed public classification.
	// Keep the precise failure in the fixture, never logging argv or paths.
	if err := validateResidentPipes(os.Args[2:], os.Stdin, os.Stdout, os.Stderr); errors.Is(err, desktop.ErrResidentProtocol) {
		fmt.Fprintln(os.Stderr, err)
	}
	main()
}

func startResidentTestPoller(t *testing.T) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(r.SetReadDeadline(time.Time{}), r.Close(), w.Close()); err != nil {
		t.Fatal(err)
	}
}

type residentCLIApp struct {
	home, account, root, executable, mode string
}

func newResidentCLIApp(t *testing.T, mode string) residentCLIApp {
	t.Helper()
	base := t.TempDir()
	a := residentCLIApp{account: filepath.Join(base, "account"), home: filepath.Join(base, "home"), mode: mode,
		executable: filepath.Join(base, "Fixture.app", "Contents", "Helpers", "agentdeck")}
	for _, dir := range []string{a.account, a.home, filepath.Dir(a.executable)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "installed" {
		a.home = a.account
		a.root = filepath.Join(a.home, ".agentdeck")
	} else {
		a.root = filepath.Join(a.home, ".agentdeck-dev")
	}
	if err := os.Mkdir(a.root, 0700); err != nil {
		t.Fatal(err)
	}
	current, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(current, a.executable); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a residentCLIApp) environment() []string {
	// On Linux Go 1.25+ keeps the cgroup CPU limit files open even
	// with explicit GOMAXPROCS. Isolate the fixture before runtime init,
	// preserving unrelated GODEBUG options. The negative control runs
	// with the toolchain default, regardless of the parent's settings.
	var debug []string
	for _, option := range strings.Split(os.Getenv("GODEBUG"), ",") {
		if option != "" && !strings.HasPrefix(option, "containermaxprocs=") {
			debug = append(debug, option)
		}
	}
	if a.mode != "runtime-file" {
		debug = append(debug, "containermaxprocs=0")
	}
	return append(os.Environ(), "GODEBUG="+strings.Join(debug, ","), "TZ=UTC", "AGENTDECK_RESIDENT_TEST_CHILD="+a.mode,
		"AGENTDECK_RESIDENT_TEST_HOME="+a.home, "AGENTDECK_RESIDENT_TEST_ACCOUNT="+a.account)
}

type residentCLIChild struct {
	cmd    *exec.Cmd
	input  *os.File
	output *os.File
	stderr bytes.Buffer
	done   chan struct{}
	err    error
}

// Unlike the App's POSIX_SPAWN_CLOEXEC_DEFAULT, os/exec preserves
// non-CLOEXEC descriptors above the stdio and ExtraFiles range.
func residentInheritableFDs() (map[int]unix.Stat_t, error) {
	files := make(map[int]unix.Stat_t)
	err := visitResidentFDs(func(fd int, info unix.Stat_t) error {
		if fd > 2 {
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil {
				return err
			}
			if flags&unix.FD_CLOEXEC == 0 {
				files[fd] = info
			}
		}
		return nil
	})
	return files, err
}

// Distinguish descriptors present before TestMain from ones opened by
// tests. Match the object as well as the slot, which may have been reused.
var residentAtStartup, residentStartupErr = residentInheritableFDs()

func residentChildFiles(t *testing.T, extra []*os.File) []*os.File {
	t.Helper()
	files, err := residentInheritableFDs()
	if err != nil {
		t.Fatal(err)
	}
	for fd, info := range files {
		initial, ok := residentAtStartup[fd]
		origin := "after-init"
		if residentStartupErr != nil {
			origin = "unknown"
		} else if ok && initial.Dev == info.Dev && initial.Ino == info.Ino && initial.Mode == info.Mode {
			origin = "before-TestMain"
		}
		t.Logf("excluding ambient fd=%d type=%#o origin=%s", fd, info.Mode&unix.S_IFMT, origin)
		// A nil ProcAttr.Files slot closes that fd in the child only.
		// Explicit negative-test descriptors occupy the first slots.
		for len(extra)+3 <= fd {
			extra = append(extra, nil)
		}
	}
	return extra
}

func (a residentCLIApp) launch(t *testing.T, extra ...*os.File) *residentCLIChild {
	t.Helper()
	requestPipe, input, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = requestPipe.Close() })
	outputPipe, responsePipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = outputPipe.Close(); _ = responsePipe.Close() })
	cmd := exec.Command(a.executable, "-test.run=^TestResidentPipeChild$")
	cmd.Env = a.environment()
	child := &residentCLIChild{cmd: cmd, input: input, output: outputPipe, done: make(chan struct{})}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = requestPipe, responsePipe, &child.stderr
	cmd.ExtraFiles = residentChildFiles(t, extra)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = requestPipe.Close()
	_ = responsePipe.Close()
	go func() {
		child.err = cmd.Wait()
		close(child.done)
	}()
	t.Cleanup(func() {
		_ = child.input.Close()
		_ = child.output.Close()
		select {
		case <-child.done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-child.done
			t.Errorf("fixture helper did not exit on closed pipes: %v", child.err)
		}
	})
	return child
}

func (c *residentCLIChild) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-c.done:
		return c.err
	case <-time.After(12 * time.Second):
		t.Fatal("resident helper never exited")
		return nil
	}
}

func (c *residentCLIChild) send(t *testing.T, frame any) {
	t.Helper()
	encoded, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.input.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	data := append(binary.BigEndian.AppendUint32(nil, uint32(len(encoded))), encoded...)
	if _, err = c.input.Write(data); err != nil {
		if errors.Is(err, unix.EPIPE) {
			t.Fatalf("write: %v, exit=%v, stderr=%q", err, c.wait(t), c.stderr.String())
		}
		t.Fatal(err)
	}
}

type residentCLIReply struct {
	Type         string              `json:"type"`
	Session      string              `json:"session"`
	ID           uint64              `json:"id"`
	Protocol     int                 `json:"protocol"`
	Build        *buildinfo.Identity `json:"build"`
	RootIdentity string              `json:"root_identity"`
	Data         json.RawMessage     `json:"data"`
	Miss         bool                `json:"miss"`
	Error        *output.Error       `json:"error"`
}

func (c *residentCLIChild) read(t *testing.T) residentCLIReply {
	t.Helper()
	if err := c.output.SetReadDeadline(time.Now().Add(12 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var size [4]byte
	if _, err := io.ReadFull(c.output, size[:]); err != nil {
		if err == io.EOF {
			t.Fatalf("reply ended at EOF: exit=%v, stderr=%q", c.wait(t), c.stderr.String())
		}
		t.Fatal(err)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > 8<<20 {
		t.Fatalf("invalid reply frame size: %d", n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(c.output, data); err != nil {
		t.Fatal(err)
	}
	var got residentCLIReply
	if err := json.Unmarshal(data, &got); err != nil || got.Session != residentCLITestSession {
		t.Fatalf("unrelated or invalid reply: %+v, %v", got, err)
	}
	return got
}

func (a residentCLIApp) hello(t *testing.T, c *residentCLIChild) {
	t.Helper()
	var root unix.Stat_t
	if err := unix.Stat(a.root, &root); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("agentdeck-resident-root-v1\x00%s\x00%s\x00%d\x00%d", a.root, a.home, uint64(root.Dev), uint64(root.Ino))
	digest := sha256.Sum256([]byte(base))
	identity := hex.EncodeToString(digest[:])
	build := buildinfo.Current()
	c.send(t, map[string]any{"type": "hello", "session": residentCLITestSession, "protocol": 1, "build": build, "root_identity": identity})
	got := c.read(t)
	if got.Type != "ack" || got.Protocol != 1 || got.Build == nil || *got.Build != build || got.RootIdentity != identity {
		t.Fatalf("invalid acknowledgement: %+v", got)
	}
}

func (c *residentCLIChild) request(t *testing.T, id uint64, op string, params map[string]any) residentCLIReply {
	t.Helper()
	c.send(t, map[string]any{"type": "request", "session": residentCLITestSession, "id": id,
		"op": op, "remaining_ms": 20000, "params": params})
	got := c.read(t)
	if got.ID != id {
		t.Fatalf("response id=%d, want %d", got.ID, id)
	}
	return got
}

func residentCLIState(t *testing.T, root string, now time.Time) (*store.Store, *store.Store) {
	t.Helper()
	ctx := t.Context()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	sessions, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sessions.Close() })
	const source = "/fixture/resident-codex.jsonl"
	stamp := now.Format(time.RFC3339Nano)
	if _, err := sessions.DB.ExecContext(ctx, `INSERT INTO session_sources(source_path,identity,cursor,partial_line,size,modified_at,prefix_hash,priority,parser_version,scanned_at)
		VALUES(?,'resident-source',0,x'',0,0,'',1,?,?)`, source, session.ParserVersion, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.DB.ExecContext(ctx, `INSERT INTO session_metadata(source_path,client,session_id,project,model,parser_version,first_at,last_at,record_facts)
		VALUES(?,'codex','resident-session','/fixture/project','gpt-5',?,?,?,?)`, source, session.ParserVersion, stamp, stamp, session.FactCodexTreeRoot); err != nil {
		t.Fatal(err)
	}
	return core, sessions
}

func TestResidentPipeCLIReadsAndMiss(t *testing.T) {
	a := newResidentCLIApp(t, "isolated")
	now := time.Now().UTC().Truncate(time.Second)
	core, _ := residentCLIState(t, a.root, now)
	ctx := store.WithServingIdentityBudget(t.Context(), residentTestIdentityBudget)
	s := desktop.Service{StateRoot: a.root, Home: a.home, Location: time.UTC, Now: func() time.Time { return now }}
	published, err := s.PublishServingSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	publication := filepath.Join(a.root, "desktop-serving-snapshot.json")
	initial, err := os.ReadFile(publication)
	if err != nil {
		t.Fatal(err)
	}
	child := a.launch(t)
	a.hello(t, child)
	got := child.request(t, 1, "serving", map[string]any{"recent_limit": 1, "request_id": "resident-1"})
	var serving struct {
		Command string                  `json:"command"`
		Data    desktop.ServingSnapshot `json:"data"`
	}
	if err := json.Unmarshal(got.Data, &serving); err != nil || got.Type != "result" || got.Miss || got.Error != nil || serving.Command != "desktop.serving" ||
		serving.Data.Header.PublicationID != published.Header.PublicationID || serving.Data.Payload.Data.Health.Checks == nil {
		t.Fatalf("serving result=%+v, decode=%v", got, err)
	}
	if quota := serving.Data.Payload.Data.Subscription.Presentation; quota == nil || quota.RequestID == nil || *quota.RequestID != "resident-1" {
		t.Fatalf("quota section does not answer the request: %+v", quota)
	}
	scope := map[string]any{"scope": "work", "recent_limit": 1, "as_of": now.Format(time.RFC3339Nano)}
	got = child.request(t, 2, "session-scope", scope)
	var single struct {
		Command string                   `json:"command"`
		Data    desktop.SessionScopeView `json:"data"`
	}
	if err := json.Unmarshal(got.Data, &single); err != nil || single.Command != "desktop.session-scope" || got.Type != "result" ||
		!single.Data.Available || single.Data.Counts == nil || single.Data.Counts.Sessions != 1 || len(single.Data.Recent) != 1 ||
		single.Data.Recent[0].SessionID != "resident-session" || single.Data.GenerationID == nil {
		t.Fatalf("single view: %+v, decode=%v", single, err)
	}
	scope["generation_id"] = *single.Data.GenerationID
	got = child.request(t, 3, "session-scope-batch", scope)
	var batch struct {
		Command string                    `json:"command"`
		Data    desktop.SessionScopeBatch `json:"data"`
	}
	if err := json.Unmarshal(got.Data, &batch); err != nil || batch.Command != "desktop.session-scope-batch" || got.Type != "result" || len(batch.Data.Views) != 12 {
		t.Fatalf("batch answer: %s, count=%d, decode=%v", batch.Command, len(batch.Data.Views), err)
	}
	for i, view := range batch.Data.Views {
		if !view.Available || view.GenerationID == nil || *view.GenerationID != *single.Data.GenerationID {
			t.Fatalf("batch view %d escaped the pinned generation: %+v", i, view)
		}
	}
	if got := child.request(t, 4, "serving", map[string]any{"recent_limit": 0}); got.Type != "error" || got.Error == nil || got.Error.Code != desktop.ErrInvalidRecentLimit.Error() {
		t.Fatalf("invalid recent limit: %+v", got)
	}
	for i, id := range []string{"a b", ""} {
		if got := child.request(t, uint64(5+i), "serving", map[string]any{"request_id": id}); got.Type != "error" || got.Error == nil || got.Error.Code != "invalid_argument" {
			t.Fatalf("invalid request id %q: %+v", id, got)
		}
	}
	// Without an id the same publication is served and names no request.
	got = child.request(t, 7, "serving", map[string]any{"recent_limit": 1})
	serving.Data = desktop.ServingSnapshot{}
	if err := json.Unmarshal(got.Data, &serving); err != nil || got.Type != "result" || got.Miss || serving.Data.Header.PublicationID != published.Header.PublicationID {
		t.Fatalf("serving without a request id: %+v, decode=%v", got, err)
	}
	if quota := serving.Data.Payload.Data.Subscription.Presentation; quota == nil || quota.RequestID != nil {
		t.Fatalf("quota section names a request nobody sent: %+v", quota)
	}
	if after, err := os.ReadFile(publication); err != nil || !bytes.Equal(initial, after) {
		t.Fatalf("resident altered the publication: %v", err)
	}
	if after, err := store.ReadServingGeneration(ctx, a.root); err != nil || after != published.Header.Generation {
		t.Fatalf("resident changed the database generation: %+v, %v", after, err)
	}
	// The same valid publication must not be served if only the internal
	// identity budget expires. The outer request is still live.
	t.Run("identity_budget_exhausted", func(t *testing.T) {
		expired := a
		expired.mode = "expired-identity"
		c := expired.launch(t)
		expired.hello(t, c)
		reply := c.request(t, 1, "serving", map[string]any{"recent_limit": 1})
		if reply.Type != "result" || !reply.Miss || reply.Error != nil || len(reply.Data) != 0 {
			t.Fatalf("unverified publication: %+v", reply)
		}
		if err := c.input.Close(); err != nil {
			t.Fatal(err)
		}
		if err := c.wait(t); err != nil {
			t.Fatalf("identity timeout EOF: %v, stderr=%q", err, c.stderr.String())
		}
	})
	if err := os.Remove(publication); err != nil {
		t.Fatal(err)
	}
	if got := child.request(t, 8, "serving", map[string]any{}); got.Type != "result" || !got.Miss || len(got.Data) != 0 {
		t.Fatalf("cache miss: %+v", got)
	}
	if _, err := os.Stat(publication); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resident rebuilt a file: %v", err)
	}
	if _, err := core.Exec(ctx, "UPDATE schema_metadata SET version=?", store.CurrentSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if got := child.request(t, 9, "serving", map[string]any{}); got.Type != "error" || got.Error == nil || got.Error.Code != store.ErrSchemaAhead.Code {
		t.Fatalf("schema ahead became a miss: %+v", got)
	}
	if err := child.input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.wait(t); err != nil {
		t.Fatalf("EOF: %v, stderr=%s", err, &child.stderr)
	}
}

func TestResidentPipeCLIRejectsReplacedRoot(t *testing.T) {
	a := newResidentCLIApp(t, "isolated")
	child := a.launch(t)
	a.hello(t, child)
	if err := os.Rename(a.root, a.root+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(a.root, 0700); err != nil {
		t.Fatal(err)
	}
	reply := child.request(t, 1, "serving", map[string]any{})
	if reply.Type != "error" || reply.Error == nil || reply.Error.Code != desktop.ErrResidentIdentity.Error() || reply.Miss {
		t.Fatalf("replaced root answered: %+v", reply)
	}
	if err := child.wait(t); err == nil || child.stderr.String() != desktop.ErrResidentIdentity.Error()+"\n" {
		t.Fatalf("replaced root remained usable: exit=%v, stderr=%q", err, child.stderr.String())
	}
}

func TestResidentPipeCLIReleasesOwnershipAfterRevocation(t *testing.T) {
	a := newResidentCLIApp(t, "installed")
	child := a.launch(t)
	a.hello(t, child)
	if got := child.request(t, 1, "serving", map[string]any{}); got.Type != "result" || !got.Miss {
		t.Fatalf("empty installed fixture: %+v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	exclusive, err := platform.AcquireOwnershipLock(ctx, a.account, true)
	cancel()
	if exclusive != nil {
		_ = exclusive.Release()
		t.Fatal("resident released its shared ownership between requests")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wrong lock error during the session: %v", err)
	}
	if err := os.WriteFile(filepath.Join(a.account, "revoked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	reply := child.request(t, 2, "serving", map[string]any{})
	if reply.Type != "error" || reply.Error == nil || reply.Error.Code != "state_ownership_refused" || reply.Miss {
		t.Fatalf("revoked installation answered: %+v", reply)
	}
	if err := child.wait(t); err == nil || child.stderr.String() != "state_ownership_refused\n" {
		t.Fatalf("revoked installation remained usable: exit=%v, stderr=%q", err, child.stderr.String())
	}
	exclusive, err = platform.AcquireOwnershipLock(t.Context(), a.account, true)
	if err != nil {
		t.Fatalf("ownership still held after exit: %v", err)
	}
	if err := exclusive.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestResidentPipeCLIRejectsInheritedEndsAndArgs(t *testing.T) {
	rejected := func(t *testing.T, c *residentCLIChild, reason string) {
		t.Helper()
		code := desktop.ErrResidentProtocol.Error()
		want := code + ": " + reason + "\n" + code + "\n"
		if err := c.wait(t); err == nil || c.stderr.String() != want {
			t.Fatalf("want %q, got exit=%v, stderr=%q", want, err, c.stderr.String())
		}
	}
	t.Run("clean_launch", func(t *testing.T) {
		a := newResidentCLIApp(t, "isolated")
		// Model a runner descriptor that predates os/exec. Only the
		// synthetic App may keep it, just as with CLOEXEC_DEFAULT.
		fd, err := unix.Dup(int(os.Stdout.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		c := a.launch(t)
		a.hello(t, c)
		if err := c.input.Close(); err != nil {
			t.Fatal(err)
		}
		if err := c.wait(t); err != nil || c.stderr.Len() != 0 {
			t.Fatalf("clean launch: exit=%v, stderr=%q", err, c.stderr.String())
		}
	})
	t.Run("inherited_writer", func(t *testing.T) {
		a := newResidentCLIApp(t, "isolated")
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close()
		rejected(t, a.launch(t, writer), "unexpected fd=3 type=010000")
	})
	t.Run("inherited_socket", func(t *testing.T) {
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fds[1])
		unix.CloseOnExec(fds[1])
		socket := os.NewFile(uintptr(fds[0]), "socket")
		defer socket.Close()
		unix.CloseOnExec(fds[0])
		a := newResidentCLIApp(t, "isolated")
		rejected(t, a.launch(t, socket), "unexpected fd=3 type=0140000")
	})
	t.Run("path_override", func(t *testing.T) {
		a := newResidentCLIApp(t, "extra-arg")
		rejected(t, a.launch(t), "arguments")
	})
}

// ExtraFiles clears CLOEXEC during exec. Exercise the same admission
// callback on real descriptors opened in the process after exec instead.
func checkResidentCloexecFD(t *testing.T, fd int, wantPoller bool) {
	t.Helper()
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil || fd <= 2 || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("expected an extra CLOEXEC descriptor, fd=%d flags=%d err=%v", fd, flags, err)
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		t.Fatal(err)
	}
	err = validateResidentFD(fd, info)
	if wantPoller {
		if err != nil {
			t.Fatalf("poller fd=%d rejected: %v", fd, err)
		}
	} else if !errors.Is(err, desktop.ErrResidentProtocol) {
		t.Fatalf("expected protocol rejection of CLOEXEC fd=%d type=%#o, got %v", fd, info.Mode&unix.S_IFMT, err)
	}
}

func checkResidentInheritablePoller(t *testing.T, fd int) {
	t.Helper()
	var info unix.Stat_t
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC != 0 || unix.Fstat(fd, &info) != nil || !residentPollFD(fd, info) {
		t.Fatal("expected a poller without CLOEXEC")
	}
	if err := validateResidentFD(fd, info); !errors.Is(err, desktop.ErrResidentProtocol) {
		t.Fatalf("inheritable poller admitted: %v", err)
	}
}

func TestResidentPipeRejectsCloexecNonPollers(t *testing.T) {
	t.Run("pipe", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()
		checkResidentCloexecFD(t, int(r.Fd()), false)
		checkResidentCloexecFD(t, int(w.Fd()), false)
	})
	t.Run("socket", func(t *testing.T) {
		fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		unix.CloseOnExec(fd)
		checkResidentCloexecFD(t, fd, false)
	})
	t.Run("file", func(t *testing.T) {
		f, err := os.CreateTemp(t.TempDir(), "ordinary")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		checkResidentCloexecFD(t, int(f.Fd()), false)
	})
}

func TestResidentPipeRuntimeFile(t *testing.T) {
	t.Setenv("GODEBUG", "containermaxprocs=1,updatemaxprocs=0")
	t.Run("default", func(t *testing.T) {
		c := newResidentCLIApp(t, "runtime-file").launch(t)
		err := c.wait(t)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 77 && c.stderr.String() == "no CPU cgroup\n" {
			t.Skip("runtime did not retain a CPU cgroup descriptor on this host")
		}
		code := desktop.ErrResidentProtocol.Error()
		var fd int
		if _, scanErr := fmt.Sscanf(c.stderr.String(), code+": unexpected fd=%d", &fd); err == nil || scanErr != nil || fd <= 2 ||
			c.stderr.String() != fmt.Sprintf("%s: unexpected fd=%d type=0100000\n%s\n", code, fd, code) {
			t.Fatalf("expected regular file rejection, exit=%v stderr=%q", err, c.stderr.String())
		}
	})
	t.Run("isolated", func(t *testing.T) {
		a := newResidentCLIApp(t, "runtime-isolated")
		c := a.launch(t)
		a.hello(t, c)
		if err := c.input.Close(); err != nil {
			t.Fatal(err)
		}
		if err := c.wait(t); err != nil || c.stderr.Len() != 0 {
			t.Fatalf("isolated runtime: exit=%v stderr=%q", err, c.stderr.String())
		}
	})
}

func TestResidentPipeFileCleanup(t *testing.T) {
	// The parent test process may legitimately have other files open.
	c := newResidentCLIApp(t, "check-files").launch(t)
	if err := c.wait(t); err != nil {
		detail, _ := io.ReadAll(io.LimitReader(c.output, 2048))
		t.Fatalf("cleanup fixture: exit=%v stderr=%q output=%q", err, c.stderr.String(), detail)
	}
}

func testResidentFileCleanup(t *testing.T, dir string) {
	lock := filepath.Join(dir, "ownership.lock")
	check := func(name, path string, want error) {
		t.Helper()
		if err := checkResidentFiles(path); !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", name, err, want)
		}
	}
	check("drained", "", nil)
	check("missing lock path", lock, desktop.ErrResidentCleanup)
	check("directory", dir, desktop.ErrResidentCleanup)
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("missing lock descriptor", lock, desktop.ErrResidentCleanup)
	f, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	check("unique lock", lock, nil)
	check("unexpected file", "", desktop.ErrResidentCleanup)
	duplicate, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	check("second lock descriptor", lock, desktop.ErrResidentCleanup)
	if err := duplicate.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("replaced lock inode", lock, desktop.ErrResidentCleanup)
}

func TestResidentPipeInvalidStandardEnds(t *testing.T) {
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		return r, w
	}
	in, writer := pipe()
	reader, out := pipe()
	diagReader, diag := pipe()
	file, err := os.CreateTemp(t.TempDir(), "diagnostic")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	dup, err := unix.FcntlInt(out.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		t.Fatal(err)
	}
	copyOfOut := os.NewFile(uintptr(dup), "copy of stdout")
	defer copyOfOut.Close()
	closed, _ := pipe()
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                           string
		input, output, diagnostic, bad *os.File
		reason                         string
	}{
		{"stderr_file", in, out, file, file, "invalid"},
		{"duplicate_writer", in, out, copyOfOut, copyOfOut, "duplicate"},
		{"stdin_writer", writer, out, diag, writer, "invalid"},
		{"stdout_reader", in, reader, diag, reader, "invalid"},
		{"stderr_reader", in, out, diagReader, diagReader, "invalid"},
		{"closed_stdin", closed, out, diag, closed, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateResidentPipes(nil, tc.input, tc.output, tc.diagnostic)
			want := fmt.Sprintf("%s: %s fd=%d", desktop.ErrResidentProtocol, tc.reason, tc.bad.Fd())
			if tc.reason == "invalid" {
				var info unix.Stat_t
				_ = unix.Fstat(int(tc.bad.Fd()), &info)
				want += fmt.Sprintf(" type=%#o", info.Mode&unix.S_IFMT)
			}
			if !errors.Is(err, desktop.ErrResidentProtocol) || err.Error() != want {
				t.Fatalf("got %v, want %s", err, want)
			}
		})
	}
}

func TestResidentPipeRejectsNamedFIFO(t *testing.T) {
	name := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(name, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, unlink := range []bool{false, true} {
		if unlink {
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
		}
		err := validateResidentPipes(nil, r, os.Stdout, os.Stderr)
		if !errors.Is(err, desktop.ErrResidentProtocol) || !strings.HasSuffix(err.Error(), fmt.Sprintf(": invalid fd=%d type=010000", r.Fd())) {
			t.Fatalf("named FIFO (unlinked=%v): %v", unlink, err)
		}
	}
}

func TestResidentPipeCLIEOFWithLivingSibling(t *testing.T) {
	a := newResidentCLIApp(t, "isolated")
	child := a.launch(t)
	a.hello(t, child)
	siblingApp := a
	siblingApp.mode = "sibling"
	sibling := siblingApp.launch(t)
	if err := child.input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.wait(t); err != nil {
		t.Fatalf("fixture helper did not exit on EOF: %v, stderr=%q", err, child.stderr.String())
	}
	select {
	case <-sibling.done:
		t.Fatalf("sibling exited before its own pipe was closed: %v", sibling.err)
	default:
	}
	if err := sibling.input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sibling.wait(t); err != nil {
		t.Fatalf("sibling fixture: %v", err)
	}
}

func TestResidentPipeDescriptorEnumerationSeesRenamedFiles(t *testing.T) {
	startResidentTestPoller(t)
	name := filepath.Join(t.TempDir(), "agentdeck.sqlite3-shm")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	var seen bool
	if err := visitResidentFDs(func(candidate int, info unix.Stat_t) error {
		if candidate == fd && info.Mode&unix.S_IFMT == unix.S_IFREG {
			seen = true
		}
		return nil
	}); err != nil || !seen {
		t.Fatalf("descriptor scan missed an unlinked state file at FD %d: %v", fd, err)
	}
}
