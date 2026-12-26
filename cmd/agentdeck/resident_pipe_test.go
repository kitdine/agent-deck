package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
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
	"github.com/kitdine/agent-deck/internal/usage"
	"golang.org/x/sys/unix"
)

const residentCLITestSession = "0123456789abcdef0123456789abcdef"

var residentPipeRaceEnabled bool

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
	if os.Getenv("AGENTDECK_RESIDENT_TEST_PRIME_READ") == "1" {
		// Warm the catalog and SQLite runtime under instrumentation without
		// touching the paired databases or acquiring any process read pools.
		if _, err := usage.CompiledPricingVersion(); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(db.PingContext(t.Context()), db.Close()); err != nil {
			t.Fatal(err)
		}
	}
	os.Args = []string{os.Args[0], residentCommand}
	if mode == "extra-arg" {
		os.Args = append(os.Args, "--state-dir", account)
	}
	main()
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
	return append(os.Environ(), "TZ=UTC", "AGENTDECK_RESIDENT_TEST_CHILD="+a.mode,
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

func (a residentCLIApp) launch(t *testing.T, primeRead bool, extra ...*os.File) *residentCLIChild {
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
	if primeRead {
		cmd.Env = append(cmd.Env, "AGENTDECK_RESIDENT_TEST_PRIME_READ=1")
	}
	child := &residentCLIChild{cmd: cmd, input: input, output: outputPipe, done: make(chan struct{})}
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = requestPipe, responsePipe, &child.stderr, extra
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
	ctx := t.Context()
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
	child := a.launch(t, true)
	a.hello(t, child)
	start := time.Now()
	got := child.request(t, 1, "serving", map[string]any{"recent_limit": 1})
	elapsed := time.Since(start)
	if got.Miss && residentPipeRaceEnabled && elapsed >= 200*time.Millisecond {
		// The production identity deadline also applies to instrumented,
		// genuinely cold state. It can yield a miss on a loaded machine.
		if got.Type != "result" || got.Error != nil || len(got.Data) != 0 {
			t.Fatalf("instrumented serving miss included data or an error: %+v", got)
		}
		t.Logf("instrumented cold serving read returned an explicit miss after %s", elapsed)
	} else {
		var serving struct {
			Command string                  `json:"command"`
			Data    desktop.ServingSnapshot `json:"data"`
		}
		if err := json.Unmarshal(got.Data, &serving); err != nil || got.Type != "result" || got.Miss || got.Error != nil || serving.Command != "desktop.serving" ||
			serving.Data.Header.PublicationID != published.Header.PublicationID || serving.Data.Payload.Data.Health.Checks == nil {
			t.Fatalf("serving result=%+v, elapsed=%s, decode=%v", got, elapsed, err)
		}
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
	if after, err := os.ReadFile(publication); err != nil || !bytes.Equal(initial, after) {
		t.Fatalf("resident altered the publication: %v", err)
	}
	if after, err := store.ReadServingGeneration(ctx, a.root); err != nil || after != published.Header.Generation {
		t.Fatalf("resident changed the database generation: %+v, %v", after, err)
	}
	if err := os.Remove(publication); err != nil {
		t.Fatal(err)
	}
	if got := child.request(t, 5, "serving", map[string]any{}); got.Type != "result" || !got.Miss || len(got.Data) != 0 {
		t.Fatalf("cache miss: %+v", got)
	}
	if _, err := os.Stat(publication); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resident rebuilt a file: %v", err)
	}
	if _, err := core.Exec(ctx, "UPDATE schema_metadata SET version=?", store.CurrentSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if got := child.request(t, 6, "serving", map[string]any{}); got.Type != "error" || got.Error == nil || got.Error.Code != store.ErrSchemaAhead.Code {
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
	child := a.launch(t, false)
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
	child := a.launch(t, false)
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
	t.Run("inherited_writer", func(t *testing.T) {
		a := newResidentCLIApp(t, "isolated")
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close()
		c := a.launch(t, false, writer)
		if err := c.wait(t); err == nil || c.stderr.String() != desktop.ErrResidentProtocol.Error()+"\n" {
			t.Fatalf("inherited writer admitted: exit=%v, stderr=%q", err, c.stderr.String())
		}
	})
	t.Run("path_override", func(t *testing.T) {
		a := newResidentCLIApp(t, "extra-arg")
		c := a.launch(t, false)
		if err := c.wait(t); err == nil || c.stderr.String() != desktop.ErrResidentProtocol.Error()+"\n" {
			t.Fatalf("unapproved CLI argument admitted: exit=%v, stderr=%q", err, c.stderr.String())
		}
	})
}

func TestResidentPipeCLIEOFWithLivingSibling(t *testing.T) {
	a := newResidentCLIApp(t, "isolated")
	child := a.launch(t, false)
	a.hello(t, child)
	siblingApp := a
	siblingApp.mode = "sibling"
	sibling := siblingApp.launch(t, false)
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
