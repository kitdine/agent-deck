// Package scanruntime owns one finite, detached scan round per state root.
//
// The public clients in cmd/agentdeck use it instead of creating independent
// usage and session scanners.  Ingest remains an implementation detail of a
// round: it can share a source body between the two domain consumers, but it
// cannot decide client lifetime, election, or what a foreground request waits
// for.
package scanruntime

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/watch"
	"golang.org/x/sys/unix"
)

const (
	// ProtocolVersion prevents a client from treating an incompatible worker as
	// an accepted scan.  It is intentionally small and private to this runtime.
	ProtocolVersion = 4

	defaultStartupTimeout = 5 * time.Second
	defaultIdleTimeout    = time.Second
	runtimeParentLocator  = ".scan-runtime-parent"
)

// Scope selects the terminal outcome a caller waits for.  It never changes the
// round's obligation to scan both domains.
type Scope string

const (
	ScopeBoth    Scope = "both"
	ScopeUsage   Scope = "usage"
	ScopeSession Scope = "session"
)

var ErrInvalidScope = errors.New("invalid scan scope")

func (s Scope) valid() bool {
	return s == ScopeBoth || s == ScopeUsage || s == ScopeSession
}

// UsageResult and SessionResult keep each domain's durable result independent.
// A failure in one must not erase the committed outcome of the other.
type UsageResult struct {
	OwnershipRefusal *platform.ErrStateOwnershipRefused `json:"ownership_refusal,omitempty"`
	State            string                             `json:"state"`
	Issues           []ingest.SourceIssue               `json:"source_issues,omitempty"`
	Changes          map[string]int                     `json:"changes,omitempty"`
	ErrorCode        string                             `json:"error_code,omitempty"`
	Error            string                             `json:"-"`
	DurationMS       int64                              `json:"duration_ms"`
}

type SessionResult struct {
	OwnershipRefusal *platform.ErrStateOwnershipRefused `json:"ownership_refusal,omitempty"`
	State            string                             `json:"state"`
	Issues           []ingest.SourceIssue               `json:"source_issues,omitempty"`
	Scan             session.ScanResult                 `json:"scan,omitempty"`
	ErrorCode        string                             `json:"error_code,omitempty"`
	Error            string                             `json:"-"`
	DurationMS       int64                              `json:"duration_ms"`
}

// StageProfile records the work actually performed by this round.  It is a
// compact diagnostic record for the Task 1 baseline; it is not a user-facing
// progress stream.
type StageProfile struct {
	DiscoveryMS        int64 `json:"discovery_ms"`
	UsageMS            int64 `json:"usage_ms"`
	SessionMS          int64 `json:"session_ms"`
	DerivedCacheMS     int64 `json:"derived_cache_ms"`
	TotalMS            int64 `json:"total_ms"`
	WorkerCPUTimeMS    int64 `json:"worker_cpu_time_ms"`
	WorkerPeakRSSBytes int64 `json:"worker_peak_rss_bytes"`
}

type processResources struct {
	cpuTime time.Duration
	peakRSS int64
}

// DomainProgress reports aggregate source outcomes without paths or content.
// Committed excludes Skipped. Serving rounds include recoverable read failures
// among the skipped outcomes, with their details reported in the result.
// Total is nil until discovery/planning establishes the domain's inventory
// size, so an unknown total is never encoded as a guessed zero.
type DomainProgress struct {
	State     string `json:"state"`
	Committed int    `json:"committed"`
	Total     *int   `json:"total,omitempty"`
	Skipped   int    `json:"skipped"`
}

// Progress is the versioned, bounded subscriber view of one scan round.
type Progress struct {
	Sequence uint64         `json:"sequence"`
	Stage    string         `json:"stage"`
	Usage    DomainProgress `json:"usage"`
	Session  DomainProgress `json:"session"`
}

// Result is the finite observation returned by a round.
type Result struct {
	RoundID     string        `json:"round_id"`
	StartedAt   time.Time     `json:"started_at"`
	CompletedAt time.Time     `json:"completed_at"`
	Usage       UsageResult   `json:"usage"`
	Session     SessionResult `json:"session"`
	Stages      StageProfile  `json:"stages"`
}

// DomainError reports the domain selected by a legacy adapter or a scoped
// request without pretending that the other domain has the same outcome.
type DomainError struct {
	Domain string
	Code   string
	Cause  string
}

func (e *DomainError) Error() string {
	if e.Cause == "" {
		return e.Domain + " scan failed"
	}
	return e.Domain + " scan failed: " + e.Cause
}

// ErrorFor translates the scope's terminal result back into the legacy command
// contract.  An unscoped caller observes both failures; a scoped caller does
// not retroactively fail when the other domain finishes later with an error.
func (r Result) ErrorFor(scope Scope) error {
	if !scope.valid() {
		return ErrInvalidScope
	}
	switch scope {
	case ScopeUsage:
		if r.Usage.State != "completed" {
			return resultDomainError("usage", r.Usage.ErrorCode, r.Usage.OwnershipRefusal)
		}
	case ScopeSession:
		if r.Session.State != "completed" {
			return resultDomainError("session", r.Session.ErrorCode, r.Session.OwnershipRefusal)
		}
	default:
		if r.Usage.State != "completed" {
			return resultDomainError("usage", r.Usage.ErrorCode, r.Usage.OwnershipRefusal)
		}
		if r.Session.State != "completed" {
			return resultDomainError("session", r.Session.ErrorCode, r.Session.OwnershipRefusal)
		}
	}
	return nil
}

func resultDomainError(domain, code string, refused *platform.ErrStateOwnershipRefused) error {
	if code == "state_ownership_refused" && refused != nil {
		return refused
	}
	return &DomainError{Domain: domain, Code: code}
}

// Client requests a round from an existing worker or elects one by launching
// the hidden scan-worker command.  Launch is injectable for subprocess tests.
type Client struct {
	StateRoot string
	Home      string
	// RequestID is stable across a client retry. An empty value asks the client
	// to allocate a new local request identity.
	RequestID  string
	Executable string
	Launch     func(context.Context, string) error

	// ForceLocal is intended only for tests and controlled in-process callers.
	// The normal CLI path always uses the detached worker when it is executable.
	ForceLocal bool
	// Now is carried only by ForceLocal test callers so a test's scan and
	// snapshot observe one business clock. Detached workers use their own clock.
	Now func() time.Time
	// AppOwned work pauses when its final owner disconnects, unless a CLI has
	// durably accepted the same round. Ordinary requests remain subscriber-only.
	AppOwned      bool
	OnPublication func(desktop.ServingSnapshot)
	// Background launches a missing worker at lowered scheduling priority, for
	// an App startup that already shows valid data: its scan must not compete
	// with the menu-bar surface (architecture, startup contention).
	Background bool
	// Refresh marks a rescan that the user asked for. Its request ID is the
	// replay generation of OpenCode: units that wait for a retry get one
	// attempt at once for each such request. Reports never set it.
	Refresh bool
}

// workerBackgroundEnv asks a launched worker to lower its own priority.
const workerBackgroundEnv = "AGENTDECK_SCAN_WORKER_BACKGROUND"

type wireRequest struct {
	Protocol int    `json:"protocol"`
	Request  string `json:"request"`
	StateID  string `json:"state_id"`
	Home     string `json:"home"`
	Scope    Scope  `json:"scope"`
	Events   bool   `json:"events,omitempty"`
	CacheNow string `json:"cache_now,omitempty"`
	AppOwned bool   `json:"app_owned,omitempty"`
	Serving  bool   `json:"serving,omitempty"`
	Refresh  bool   `json:"refresh,omitempty"`
}

type wireResponse struct {
	Type             string                             `json:"type"`
	WorkerID         string                             `json:"worker_id,omitempty"`
	RoundID          string                             `json:"round_id,omitempty"`
	Result           *Result                            `json:"result,omitempty"`
	Progress         *Progress                          `json:"progress,omitempty"`
	Error            string                             `json:"error,omitempty"`
	OwnershipRefusal *platform.ErrStateOwnershipRefused `json:"ownership_refusal,omitempty"`
	Publication      *desktop.ServingSnapshot           `json:"publication,omitempty"`
}

// Request joins a covered running round or starts one finite follow-up round.
// Client cancellation only stops this wait; it never cancels the worker's
// globally accepted scan.
func (c Client) Request(ctx context.Context, scope Scope) (Result, error) {
	return c.request(ctx, scope, nil)
}

// RequestWithProgress delivers coalesced aggregate progress while preserving
// Request's final result and subscriber-only cancellation semantics.
func (c Client) RequestWithProgress(ctx context.Context, scope Scope, onProgress func(Progress)) (Result, error) {
	return c.request(ctx, scope, onProgress)
}

func (c Client) request(ctx context.Context, scope Scope, onProgress func(Progress)) (Result, error) {
	if !scope.valid() {
		return Result{}, ErrInvalidScope
	}
	stateRoot, stateID, err := admitStateRoot(ctx, c.StateRoot)
	if err != nil {
		return Result{}, err
	}
	if c.ForceLocal {
		return localServingRequest(ctx, stateRoot, c.Home, scope, c.Now, onProgress, c.AppOwned, c.OnPublication, c.Refresh)
	}
	endpoint, err := socketPath(stateRoot, stateID)
	if err != nil {
		return Result{}, err
	}
	requestID := c.RequestID
	if requestID == "" {
		requestID = newID()
	}
	request := wireRequest{Protocol: ProtocolVersion, Request: requestID, StateID: stateID, Home: c.Home, Scope: scope, Events: onProgress != nil || c.OnPublication != nil, AppOwned: c.AppOwned, Serving: c.OnPublication != nil, Refresh: c.Refresh}
	if c.Executable != "" && c.Now != nil {
		request.CacheNow = c.Now().UTC().Format(time.RFC3339Nano)
	}
	conn, err := c.connectOrLaunch(ctx, endpoint, stateRoot)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close()
	if err = json.NewEncoder(conn).Encode(request); err != nil {
		return Result{}, err
	}
	decoder := json.NewDecoder(io.LimitReader(conn, 8<<20))
	var servingReader *bufio.Reader
	if c.OnPublication != nil {
		servingReader = bufio.NewReader(conn)
	}
	decode := func() (wireResponse, error) {
		if servingReader != nil {
			return decodeServingResponse(ctx, conn, servingReader)
		}
		return decodeResponse(ctx, conn, decoder)
	}
	first, err := decode()
	if err != nil {
		return Result{}, err
	}
	if first.Type != "accepted" || first.WorkerID == "" {
		if first.OwnershipRefusal != nil {
			return Result{}, first.OwnershipRefusal
		}
		if first.Error != "" {
			return Result{}, errors.New(first.Error)
		}
		return Result{}, errors.New("scan worker did not acknowledge request")
	}
	for {
		response, decodeErr := decode()
		if decodeErr != nil {
			return Result{}, decodeErr
		}
		if response.WorkerID != first.WorkerID {
			return Result{}, errors.New("scan worker response changed identity")
		}
		switch response.Type {
		case "progress":
			if response.Progress == nil || (onProgress == nil && c.OnPublication == nil) {
				return Result{}, errors.New("scan worker returned an invalid progress response")
			}
			if onProgress != nil {
				onProgress(*response.Progress)
			}
		case "publication":
			if response.Publication == nil || c.OnPublication == nil {
				return Result{}, errors.New("scan worker returned an invalid publication")
			}
			c.OnPublication(*response.Publication)
		case "terminal":
			if response.Result == nil {
				return Result{}, errors.New("scan worker returned an invalid terminal response")
			}
			return *response.Result, nil
		default:
			if response.Error != "" {
				return Result{}, errors.New(response.Error)
			}
			return Result{}, errors.New("scan worker returned an unknown response")
		}
	}
}

func (c Client) connectOrLaunch(ctx context.Context, endpoint, stateRoot string) (net.Conn, error) {
	if conn, err := dial(endpoint); err == nil {
		return conn, nil
	}
	intent, err := tryIntent(stateRoot, unix.LOCK_SH)
	if err != nil {
		return nil, err
	}
	_ = intent.Close()
	if c.Launch != nil {
		if err := c.Launch(ctx, stateRoot); err != nil {
			return nil, err
		}
	} else if err := launchWorker(ctx, c.Executable, stateRoot, c.Background); err != nil {
		return nil, err
	}
	startupCtx, cancel := context.WithTimeout(ctx, defaultStartupTimeout)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if conn, err := dial(endpoint); err == nil {
			return conn, nil
		}
		select {
		case <-startupCtx.Done():
			if ctx.Err() == nil {
				if contention := store.InspectScanLockContention(stateRoot); contention != nil {
					return nil, contention
				}
			}
			return nil, fmt.Errorf("scan worker did not become ready: %w", startupCtx.Err())
		case <-ticker.C:
		}
	}
}

func dial(endpoint string) (net.Conn, error) {
	return net.DialTimeout("unix", endpoint, 150*time.Millisecond)
}

// workerCommand is the detached worker's command; a background worker gets
// the environment flag that makes it lower its own priority.
func workerCommand(executable, stateRoot string, background bool) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), executable, "--state-dir", stateRoot, "scan-worker")
	if background {
		cmd.Env = append(os.Environ(), workerBackgroundEnv+"=1")
	}
	return cmd
}

func launchWorker(ctx context.Context, executable, stateRoot string, background bool) error {
	if executable == "" {
		var err error
		executable, err = os.Executable()
		if err != nil {
			return err
		}
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	cmd := workerCommand(executable, stateRoot, background)
	cmd.Stdin = devNull
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	detachWorkerProcess(cmd)
	if err = cmd.Start(); err != nil {
		_ = devNull.Close()
		return err
	}
	_ = devNull.Close()
	// Reap only the detached helper process.  This goroutine does not own the
	// round and cannot cancel it when the client context ends.
	go func() { _ = cmd.Wait() }()
	return nil
}

func decodeResponse(ctx context.Context, conn net.Conn, decoder *json.Decoder) (wireResponse, error) {
	type decoded struct {
		response wireResponse
		err      error
	}
	result := make(chan decoded, 1)
	go func() {
		var response wireResponse
		result <- decoded{response: response, err: decoder.Decode(&response)}
	}()
	select {
	case <-ctx.Done():
		_ = conn.Close()
		return wireResponse{}, ctx.Err()
	case value := <-result:
		return value.response, value.err
	}
}

// decodeServingResponse bounds each private Unix-socket message independently;
// a long finite job cannot exhaust one cumulative stream-size allowance.
func decodeServingResponse(ctx context.Context, conn net.Conn, reader *bufio.Reader) (wireResponse, error) {
	type decoded struct {
		value wireResponse
		err   error
	}
	ready := make(chan decoded, 1)
	go func() {
		var line []byte
		for {
			part, err := reader.ReadSlice('\n')
			if len(line)+len(part) > 8<<20 {
				ready <- decoded{err: errors.New("serving response exceeds size limit")}
				return
			}
			line = append(line, part...)
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = io.ErrUnexpectedEOF
				}
				ready <- decoded{err: err}
				return
			}
			var value wireResponse
			err = json.Unmarshal(line, &value)
			ready <- decoded{value: value, err: err}
			return
		}
	}()
	select {
	case <-ctx.Done():
		_ = conn.Close()
		return wireResponse{}, ctx.Err()
	case result := <-ready:
		return result.value, result.err
	}
}

// Serve runs the hidden detached worker.  It holds the scan lock for its whole
// lifetime, which makes socket cleanup and election authority inseparable.
func Serve(ctx context.Context, stateRoot string) error {
	return serve(ctx, stateRoot, nil)
}

func serve(ctx context.Context, stateRoot string, registry *ingest.Registry) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if os.Getenv(workerBackgroundEnv) == "1" {
		lowerProcessPriority()
	}
	stateRoot, stateID, err := admitStateRoot(ctx, stateRoot)
	if err != nil {
		return err
	}
	lock, err := electScanner(ctx, stateRoot, 0)
	if err != nil {
		return err
	}
	defer lock.Release()
	journal, err := openReceiptJournal(stateRoot)
	if err != nil {
		return err
	}
	endpoint, err := socketPath(stateRoot, stateID)
	if err != nil {
		return err
	}
	if err = removeSocket(endpoint); err != nil {
		return err
	}
	nonce := newID()
	metadataPath := filepath.Join(filepath.Dir(endpoint), "owner.json")
	if err = writeOwnerMetadata(metadataPath, stateID, nonce); err != nil {
		return err
	}
	defer os.Remove(metadataPath)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		return err
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(endpoint)
	}()
	if err = os.Chmod(endpoint, 0o600); err != nil {
		return err
	}
	worker := &server{
		registry:     registry,
		ctx:          ctx,
		stateRoot:    stateRoot,
		stateID:      stateID,
		nonce:        nonce,
		journal:      journal,
		diagnostics:  newDiagnosticLog(stateRoot),
		rounds:       map[string]*round{},
		startedAt:    time.Now(),
		lastActivity: time.Now(),
	}
	// A ready subscriber may still be writing its terminal frame when
	// maintenance skips the idle second. Give it a bounded drain, then
	// close blocked connections before releasing the election lock.
	var handlers sync.WaitGroup
	defer func() {
		_ = listener.Close()
		worker.mu.Lock()
		graceful := worker.closing
		worker.closing = true
		worker.mu.Unlock()
		if graceful {
			stop := time.AfterFunc(75*time.Millisecond, cancel)
			handlers.Wait()
			stop.Stop()
		}
		cancel()
		worker.waitForLaunchedRounds()
		handlers.Wait()
	}()
	if err = worker.recoverReceipts(); err != nil {
		return err
	}
	for {
		if ctx.Err() != nil || worker.idle() {
			return nil
		}
		if err = listener.SetDeadline(time.Now().Add(75 * time.Millisecond)); err != nil {
			return err
		}
		if err := platform.RevalidateOwnership(stateRoot); err != nil {
			return err
		}
		conn, acceptErr := listener.AcceptUnix()
		if acceptErr != nil {
			if errors.Is(acceptErr, net.ErrClosed) {
				return nil
			}
			if netErr, ok := acceptErr.(net.Error); ok && netErr.Timeout() {
				continue
			}
			return acceptErr
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stop()
			worker.handle(conn)
		}()
	}
}

type server struct {
	ctx         context.Context
	stateRoot   string
	stateID     string
	nonce       string
	run         roundRunner
	journal     *receiptJournal
	diagnostics *diagnosticLog

	mu              sync.Mutex
	round           *round
	pending         *round
	rounds          map[string]*round
	nextObservation uint64
	startedAt       time.Time
	lastActivity    time.Time

	// databases keeps the container slots of each home. Their schedules go on
	// from round to round.
	databases map[string][]*databaseSource
	// registry is given to every round; nil is the default one.
	registry *ingest.Registry
	closing  bool
	// Tests may announce maintenance at an exact execution boundary.
	maintenance func() bool
}

// clientDatabases opens the container slots of the clients under a home. The
// OpenCode slot needs the file identity that only macOS gives, and elsewhere a
// database would be a source that no scan can ever read.
var clientDatabases = func(stateRoot, home string) []*databaseSource {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []*databaseSource{newOpenCodeDatabase(home, stateRoot)}
}

// Recovery registers candidates before it can launch them. An error in a
// later receipt leaves those candidates without a goroutine to close done.
// Only launched work must finish before Serve releases its resources.
func (s *server) waitForLaunchedRounds() {
	s.mu.Lock()
	s.closing = true
	pending := make([]*round, 0, len(s.rounds))
	for _, round := range s.rounds {
		if round.launched {
			pending = append(pending, round)
		}
	}
	s.mu.Unlock()
	for _, round := range pending {
		<-round.done
	}
}

func (s *server) handle(conn *net.UnixConn) {
	defer conn.Close()
	decoder := json.NewDecoder(io.LimitReader(conn, 64<<10))
	var request wireRequest
	if err := decoder.Decode(&request); err != nil {
		return
	}
	encoder := json.NewEncoder(conn)
	if request.Protocol != ProtocolVersion || request.Request == "" || request.StateID != s.stateID || !request.Scope.valid() || request.Home == "" {
		_ = encoder.Encode(wireResponse{Type: "rejected", Error: "incompatible scan worker request"})
		return
	}
	round, terminal, err := s.accept(request)
	accepted := round
	if err != nil {
		response := wireResponse{Type: "rejected", Error: err.Error()}
		_ = errors.As(err, &response.OwnershipRefusal)
		_ = encoder.Encode(response)
		return
	}
	var releaseOnce sync.Once
	releaseOwner := func() {
		releaseOnce.Do(func() { s.mu.Lock(); defer s.mu.Unlock(); accepted.releaseHandedOver(request.Request) })
	}
	defer releaseOwner()
	if err := encoder.Encode(wireResponse{Type: "accepted", WorkerID: s.nonce, RoundID: round.id}); err != nil {
		return
	}
	if terminal != nil {
		_ = encoder.Encode(wireResponse{Type: "terminal", WorkerID: s.nonce, RoundID: round.id, Result: terminal})
		return
	}
	subscriberCtx, cancelSubscriber := context.WithCancel(s.ctx)
	defer cancelSubscriber()
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		releaseOwner()
		cancelSubscriber()
	}()
	round, result, err := s.await(subscriberCtx, round, request, encoder.Encode)
	if err != nil {
		// An uncertain transfer must disconnect. For a failed terminal
		// save return an explicit error, without exposing filesystem paths.
		round.mu.RLock()
		terminalFailed := round.terminalErr != nil
		round.mu.RUnlock()
		if !terminalFailed || errors.Is(err, errHandOverUncertain) {
			return
		}
	} else {
		err = s.terminalReceipt(request.Request, result)
	}
	if err != nil {
		_ = encoder.Encode(wireResponse{Type: "rejected", WorkerID: s.nonce, Error: "scan worker could not persist the terminal receipt"})
		return
	}
	_ = encoder.Encode(wireResponse{Type: "terminal", WorkerID: s.nonce, RoundID: round.id, Result: &result})
}

// errHandOverUncertain ends a subscription whose request was handed over
// without proof that the journal is durable. The client reconnects.
var errHandOverUncertain = errors.New("scan request hand-over is not confirmed")

// await follows a request to the round that ends it. A round that handed the
// request over is still followed to its own end, but neither its outcome nor
// its last stage is the request's. The sequence goes on over the rounds.
func (s *server) await(ctx context.Context, r *round, request wireRequest, send func(any) error) (*round, Result, error) {
	var base, last uint64
	sent, lastPublication := false, ""
	for first := true; ; first = false {
		subscribe := func(scope Scope) (Result, error) {
			if !request.Events {
				return r.wait(ctx, scope)
			}
			return r.waitWithProgress(ctx, scope, func(progress Progress) error {
				if request.Serving {
					r.mu.RLock()
					publication := r.publication
					r.mu.RUnlock()
					if publication != nil && publication.Header.PublicationID != lastPublication {
						if err := send(wireResponse{Type: "publication", WorkerID: s.nonce, RoundID: r.id, Publication: publication}); err != nil {
							return err
						}
						lastPublication = publication.Header.PublicationID
					}
				}
				if s.handedOver(r, request.Request) != nil {
					if progress.Stage == "completed" {
						return nil
					}
					progress.Usage.State = "processing"
				}
				if progress.Sequence += base; sent && progress.Sequence <= last || !first && progress.Stage == "waiting" {
					return nil
				}
				if err := send(wireResponse{Type: "progress", WorkerID: s.nonce, RoundID: r.id, Progress: &progress}); err != nil {
					return err
				}
				sent, last = true, progress.Sequence
				return nil
			})
		}
		// The hand-over is decided before a round wakes any of its waiters.
		result, err := subscribe(request.Scope)
		next := s.handedOver(r, request.Request)
		switch {
		case next == nil || ctx.Err() != nil:
			return r, r.receiptResult(request.Request, result), err
		case next.uncertain:
			return r, Result{}, errHandOverUncertain
		}
		if _, err = subscribe(ScopeBoth); ctx.Err() != nil {
			return r, Result{}, err
		}
		r, base = next.to, last
	}
}

func (s *server) handedOver(r *round, id string) *handOver {
	s.mu.Lock()
	defer s.mu.Unlock()
	if next, ok := r.handed[id]; ok {
		return &next
	}
	return nil
}

// handOver is a request's next round. An uncertain one is installed in the
// journal, but its directory could not be synchronized.
type handOver struct {
	to        *round
	uncertain bool
}

// releaseHandedOver releases a disconnected App from its round and from those
// it was handed over to. One it never heard of keeps its owner.
func (r *round) releaseHandedOver(id string) {
	for {
		r.releaseAppOwner(id)
		next, ok := r.handed[id]
		if !ok || next.uncertain {
			return
		}
		r = next.to
	}
}

// roundRequests are a worker's requests as one of its rounds sees them.
type roundRequests struct {
	server *server
	round  *round
}

func (q roundRequests) awaitsSweep(sweep string) bool {
	s := q.server
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.journal != nil {
		for _, receipt := range s.journal.entries {
			if receipt.RoundID == q.round.id && receipt.Sweep == sweep && receipt.awaitsSweep() {
				return true
			}
		}
	}
	return false
}

func (q roundRequests) waiting() bool {
	q.server.mu.Lock()
	defer q.server.mu.Unlock()
	if q.server.journal != nil {
		for _, receipt := range q.server.journal.entries {
			if receipt.awaitsSweep() && receipt.Home == q.round.home && receipt.Sweep == "" {
				return true
			}
		}
	}
	return false
}

func (q roundRequests) refresh(sweep string) string {
	q.server.mu.Lock()
	defer q.server.mu.Unlock()
	var latest scanReceipt
	if q.server.journal != nil {
		for _, receipt := range q.server.journal.entries {
			if !receipt.Refresh || !receipt.awaitsSweep() || receipt.Home != q.round.home || receipt.Sweep != sweep {
				continue
			}
			if order := receipt.AcceptedAt.Compare(latest.AcceptedAt); latest.ID == "" || order > 0 || order == 0 && receipt.ID > latest.ID {
				latest = receipt
			}
		}
	}
	return latest.ID
}

func (q roundRequests) freeze(sweep string) error {
	s := q.server
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.journal == nil {
		return nil
	}
	for _, receipt := range s.journal.entries {
		if receipt.awaitsSweep() && receipt.Home == q.round.home && receipt.Sweep == sweep {
			// Frozen by a worker that stopped before the first page.
			return s.journal.confirm()
		}
	}
	if err := platform.RevalidateOwnership(s.stateRoot); err != nil {
		return err
	}
	_, err := s.journal.amend(func(receipt *scanReceipt) bool {
		if !receipt.awaitsSweep() || receipt.Home != q.round.home || receipt.Sweep != "" {
			return false
		}
		receipt.Sweep = sweep
		return true
	})
	if receiptWasInstalled(err) {
		// Live readers already see the binding, but a crash could still lose
		// it. No page may be read before it is durable.
		return s.journal.confirm()
	}
	return err
}

// handOver moves what still waits for OpenCode to at most one queued round,
// and asks for that round if there is work without a request. The round's
// other requests stay. It runs before any domain outcome of the round is
// visible, so that no waiter takes the round's usage for its own. unmet
// lists requests that end with the round although no sweep it could wait
// for was completed.
func (q roundRequests) handOver(duty sweepDuty) (unmet []string) {
	s, from := q.server, q.round
	s.mu.Lock()
	defer s.mu.Unlock()
	from.mu.RLock()
	pausing, owners := from.pausing, maps.Clone(from.appOwners)
	from.mu.RUnlock()
	if pausing || s.ctx.Err() != nil {
		return nil
	}
	// Nobody waits for the request of an App that left.
	stays := func(receipt scanReceipt) bool {
		return receipt.RoundID == from.id && receipt.awaitsSweep() && (!receipt.AppOwned || owners[receipt.ID] > 0)
	}
	defer func() {
		if s.journal != nil {
			for _, receipt := range s.journal.entries {
				if stays(receipt) && (receipt.Sweep == "" || receipt.Sweep != duty.done) {
					unmet = append(unmet, receipt.ID)
				}
			}
		}
	}()
	release, err := s.admitLocked()
	if err != nil {
		return
	}
	defer release()
	moves := func(receipt scanReceipt) bool { return stays(receipt) && duty.keeps(receipt) }
	waits := false
	if s.journal != nil {
		for _, receipt := range s.journal.entries {
			waits = waits || moves(receipt)
		}
	}
	if !waits && !duty.again {
		return
	}
	next, created := s.followUpLocked(from)
	if next == nil {
		return
	}
	if waits {
		var ids []string
		err := platform.RevalidateOwnership(s.stateRoot)
		if err == nil {
			ids, err = s.journal.amend(func(receipt *scanReceipt) bool {
				if !moves(*receipt) {
					return false
				}
				receipt.RoundID, receipt.Observation = next.id, next.observation
				return true
			})
		}
		if err != nil {
			from.recordFailure("usage", withStage("hand_over", err))
			if !receiptWasInstalled(err) {
				s.rollbackSelectedRoundLocked(next, created)
				return
			}
		}
		if from.handed == nil {
			from.handed = map[string]handOver{}
		}
		for _, id := range ids {
			from.handed[id] = handOver{to: next, uncertain: err != nil}
			receipt, _ := s.journal.get(id)
			for range max(owners[id], 1) {
				next.registerOwner(id, receipt.AppOwned)
			}
		}
		next.unclaimed = false
	}
	if created {
		s.launchRoundLocked(next)
	}
	s.lastActivity = time.Now()
	return
}

// sameBusinessDay reports two round clocks whose scans describe the same local
// day. A round without a clock uses the real one.
func sameBusinessDay(a, b func() time.Time) bool {
	day := func(clock func() time.Time) string {
		now := time.Now()
		if clock != nil {
			now = clock()
		}
		return now.In(time.Local).Format(time.DateOnly)
	}
	return day(a) == day(b)
}

// followUpLocked returns the queued round that can take over from a running
// one, or queues one. It returns nil if the queued one cannot.
func (s *server) followUpLocked(from *round) (next *round, created bool) {
	if pending := s.pending; pending != nil {
		pending.mu.Lock()
		defer pending.mu.Unlock()
		if !pending.pausing {
			if pending.home != from.home || !sameBusinessDay(pending.cacheNow, from.cacheNow) {
				return nil, false
			}
			pending.serving = pending.serving || from.serving
			return pending, false
		}
	}
	next = s.newRoundLocked(from.home, from)
	next.serving, next.cacheNow, next.unclaimed = from.serving, from.cacheNow, true
	s.pending = next
	return next, true
}

// errMaintenance refuses new work while a maintenance waits for the worker.
// What was accepted before still runs to its end.
var errMaintenance = errors.New("scan worker is waiting for maintenance")

func (s *server) startOrJoin(home string) (*round, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.admitLocked()
	if err != nil {
		return nil, err
	}
	defer release()
	round, start, err := s.selectRoundLocked(home, ScopeBoth)
	if err != nil {
		return nil, err
	}
	round.unclaimed = false
	if start {
		s.launchRoundLocked(round)
	}
	s.lastActivity = time.Now()
	return round, nil
}

// accept persists a request receipt before the caller sees accepted. A replay
// returns the original terminal result or attaches to the same recovered round.
func (s *server) accept(request wireRequest) (*round, *Result, error) {
	if s.stateRoot != "" {
		if err := platform.RevalidateOwnership(s.stateRoot); err != nil {
			return nil, nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, nil, errMaintenance
	}
	if s.journal != nil {
		if err := s.journal.prune(time.Now().UTC()); err != nil {
			return nil, nil, err
		}
		if receipt, found := s.journal.get(request.Request); found {
			if receipt.StateID != request.StateID || receipt.Home != request.Home || receipt.Scope != request.Scope || receipt.AppOwned != request.AppOwned || receipt.Refresh != request.Refresh {
				return nil, nil, errors.New("scan request id conflicts with a different requirement")
			}
			if receipt.State == receiptTerminal && receipt.Result != nil {
				if err := s.journal.confirm(); err != nil {
					return nil, nil, err
				}
				result := *receipt.Result
				return newRoundWithID(receipt.Home, receipt.RoundID, receipt.Observation), &result, nil
			}
			if receipt.State != receiptAccepted {
				return nil, nil, errors.New("scan request receipt expired; re-evaluate required")
			}
			if round := s.rounds[receipt.RoundID]; round != nil {
				// A recovered binding belongs to freeze: failure there
				// terminates the obligation with an issue, not a rejected retry.
				if receipt.Sweep == "" {
					if err := s.journal.confirm(); err != nil {
						return nil, nil, err
					}
				}
				round.registerOwner(request.Request, request.AppOwned)
				return round, nil, nil
			}
			return nil, nil, errors.New("accepted scan request has no recoverable round")
		}
	}
	release, err := s.admitLocked()
	if err != nil {
		return nil, nil, err
	}
	defer release()
	round, start, err := s.selectRoundLocked(request.Home, request.Scope, request.Serving)
	if err != nil {
		return nil, nil, err
	}
	if request.CacheNow != "" {
		cacheNow, parseErr := time.Parse(time.RFC3339Nano, request.CacheNow)
		if parseErr != nil {
			s.rollbackSelectedRoundLocked(round, start)
			return nil, nil, errors.New("invalid scan worker cache clock")
		}
		// A queued round without a request takes the clock of its first one.
		start := start || round.unclaimed && round == s.pending
		if !start && round.cacheNow == nil {
			return nil, nil, errors.New("incompatible scan worker cache clock")
		}
		if !start && !round.cacheNow().Equal(cacheNow) {
			return nil, nil, errors.New("incompatible scan worker cache clock")
		}
		round.cacheNow = func() time.Time { return cacheNow }
	}
	if s.journal != nil {
		receipt := scanReceipt{
			ID: request.Request, StateID: request.StateID, Home: request.Home, Scope: request.Scope,
			RoundID: round.id, Observation: round.observation,
			AppOwned: request.AppOwned, Refresh: request.Refresh,
		}
		receipts := []scanReceipt{receipt}
		if rescan, ok := receipt.usageRescan(); ok {
			receipts = append(receipts, rescan)
		}
		if err = s.journal.accept(receipts...); err != nil {
			if receiptWasInstalled(err) {
				round.unclaimed = false
				round.registerOwner(request.Request, request.AppOwned)
				if start {
					s.launchRoundLocked(round)
				}
				if request.AppOwned {
					// Installation failed after rename. No acknowledged
					// subscription will release this App owner.
					round.releaseAppOwner(request.Request)
				}
				s.lastActivity = time.Now()
			} else {
				s.rollbackSelectedRoundLocked(round, start)
			}
			return nil, nil, err
		}
	}
	round.unclaimed = false
	round.registerOwner(request.Request, request.AppOwned)
	if start {
		s.launchRoundLocked(round)
	}
	s.lastActivity = time.Now()
	return round, nil, nil
}

func (s *server) selectRoundLocked(home string, scope Scope, servingRequest ...bool) (*round, bool, error) {
	serving := len(servingRequest) > 0 && servingRequest[0]
	if s.round == nil {
		round := s.newRoundLocked(home, nil)
		round.serving = serving
		s.round = round
		return round, true, nil
	}
	if !s.round.completed() && s.round.home != home {
		return nil, false, errors.New("incompatible scan worker configuration")
	}
	s.round.mu.Lock()
	if !s.round.pausing && !s.round.observedInventory() && s.round.covers(scope) {
		s.round.serving = s.round.serving || serving
		s.round.mu.Unlock()
		return s.round, false, nil
	}
	s.round.mu.Unlock()
	if s.pending != nil {
		s.pending.mu.Lock()
		if !s.pending.pausing {
			if s.pending.home != home {
				s.pending.mu.Unlock()
				return nil, false, errors.New("incompatible scan worker configuration")
			}
			s.pending.serving = s.pending.serving || serving
			s.pending.mu.Unlock()
			return s.pending, false, nil
		}
		s.pending.mu.Unlock()
	}
	if s.round.completed() {
		round := s.newRoundLocked(home, nil)
		round.serving = serving
		s.round = round
		return round, true, nil
	}
	followUp := s.newRoundLocked(home, s.round)
	followUp.serving = serving
	s.pending = followUp
	return followUp, true, nil
}

func (s *server) newRoundLocked(home string, predecessor *round) *round {
	s.nextObservation++
	candidate := newRoundWithID(home, newID(), s.nextObservation)
	candidate.predecessor = predecessor
	if s.rounds == nil {
		s.rounds = map[string]*round{}
	}
	s.rounds[candidate.id] = candidate
	return candidate
}

func (s *server) rollbackSelectedRoundLocked(round *round, started bool) {
	if !started {
		return
	}
	delete(s.rounds, round.id)
	if s.pending == round {
		s.pending = nil
		return
	}
	if s.round == round {
		s.round = nil
	}
}

func (s *server) launchRoundLocked(round *round) {
	round.launched = true
	round.diagnostics = s.diagnostics
	round.registry = s.registry
	round.requests = roundRequests{server: s, round: round}
	round.databases = keptDatabases(&s.databases, s.stateRoot, round.home)
	round.onTerminal = func(result Result) error { return s.completeRound(round, result) }
	round.waiting = func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pending != nil
	}
	workCtx, cancel := context.WithCancel(s.ctx)
	round.mu.Lock()
	round.cancelWork = cancel
	round.mu.Unlock()
	go func() {
		defer cancel()
		if round.predecessor != nil {
			<-round.predecessor.done
			// Admission can claim automatic work while its predecessor publishes.
			// Close admission atomically with cancelling an unclaimed successor.
			s.mu.Lock()
			if round.unclaimed && s.maintenanceLocked() {
				round.mu.Lock()
				round.pausing = true
				round.mu.Unlock()
				cancel()
			}
			s.mu.Unlock()
		}
		if err := workCtx.Err(); err != nil {
			round.setResult(Result{RoundID: round.id})
			round.setUsage(failedUsage(err, 0))
			round.setSession(failedSession(err, 0))
			round.complete()
			return
		}
		round.executeWith(workCtx, s.stateRoot, true, s.run)
	}()
}

// The worker or local map already scopes kept to the admitted physical root.
// Resolve home separately so retargeting an alias cannot reuse the old roster.
func keptDatabases(kept *map[string][]*databaseSource, stateRoot, home string) []*databaseSource {
	key, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(key) {
		// Preserve the adapter's missing/error handling without caching an
		// unresolved home or borrowing a previously resolved slot.
		return clientDatabases(stateRoot, home)
	}
	databases, ok := (*kept)[key]
	if !ok {
		if *kept == nil {
			*kept = map[string][]*databaseSource{}
		}
		databases = clientDatabases(stateRoot, key)
		(*kept)[key] = databases
	}
	return databases
}

func (s *server) completeRound(round *round, result Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var journalErr error
	if s.journal != nil {
		if journalErr = platform.RevalidateOwnership(s.stateRoot); journalErr == nil {
			journalErr = s.journal.terminalResults(round.id, func(id string) Result { return round.receiptResult(id, result) })
		}
	}
	delete(s.rounds, round.id)
	if s.round == round && s.pending != nil {
		next := s.pending
		s.pending = nil
		s.round = next
	}
	s.lastActivity = time.Now()
	round.finishDone(journalErr)
	return journalErr
}

func (s *server) terminalReceipt(id string, result Result) error {
	if s.journal == nil {
		return nil
	}
	if err := platform.RevalidateOwnership(s.stateRoot); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		if receipt, ok := s.journal.get(id); ok && receipt.RoundID == result.RoundID && receipt.State == receiptTerminal && !s.journal.unconfirmed {
			return nil
		}
		return errMaintenance
	}
	return s.journal.terminalReceipt(id, result)
}

func (s *server) recoverReceipts() error {
	if s.journal == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rounds == nil {
		s.rounds = map[string]*round{}
	}
	if err := s.journal.prune(time.Now().UTC()); err != nil {
		return err
	}
	var previous *round
	seen := map[string]bool{}
	recoverable := s.journal.recoverable()
	cliRounds := map[string]bool{}
	for _, receipt := range recoverable {
		if !receipt.AppOwned {
			cliRounds[receipt.RoundID] = true
		}
	}
	for _, receipt := range recoverable {
		if receipt.StateID != s.stateID {
			return errors.New("scan receipt journal belongs to another state root")
		}
		if !cliRounds[receipt.RoundID] {
			if err := s.journal.terminal(receipt.RoundID, Result{RoundID: receipt.RoundID, Usage: failedUsage(context.Canceled, 0), Session: failedSession(context.Canceled, 0)}); err != nil {
				return err
			}
			continue
		}
		if seen[receipt.RoundID] {
			continue
		}
		seen[receipt.RoundID] = true
		if previous != nil && receipt.Home != previous.home {
			return errors.New("incompatible unfinished scan receipt configurations")
		}
		if previous != nil && s.pending != nil {
			return errors.New("too many unfinished scan receipt rounds")
		}
		round := newRoundWithID(receipt.Home, receipt.RoundID, receipt.Observation)
		round.cliObligation = true
		round.predecessor = previous
		s.rounds[round.id] = round
		if previous == nil {
			s.round = round
		} else {
			s.pending = round
		}
		if receipt.Observation > s.nextObservation {
			s.nextObservation = receipt.Observation
		}
		previous = round
	}
	if s.round != nil {
		s.launchRoundLocked(s.round)
	}
	if s.pending != nil {
		s.launchRoundLocked(s.pending)
	}
	return nil
}

// The listener polls independently of the scanner. Also check at each
// batch boundary, so even a short automatic successor yields promptly.
// A maintenance waiter cannot displace an owner or a durable CLI request.
func (r *round) batchBoundary(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if q, ok := r.requests.(roundRequests); ok {
		s := q.server
		s.mu.Lock()
		if s.maintenance == nil && s.maintenanceLocked() && r.unclaimed {
			r.mu.Lock()
			r.pauseIfUnowned()
			r.mu.Unlock()
		}
		s.mu.Unlock()
	}
	return ctx.Err()
}

func (s *server) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	maintenance := s.maintenanceLocked()
	if (s.round != nil && !s.round.completed()) || s.pending != nil {
		if maintenance && s.round != nil && s.round.unclaimed {
			s.round.mu.Lock()
			s.round.pauseIfUnowned()
			s.round.mu.Unlock()
		}
		return false
	}
	// Paused App work has already consumed its cancellation budget. Do
	// not spend another idle second before giving the scan lock back.
	paused := false
	if s.round != nil {
		s.round.mu.RLock()
		paused = s.round.pausing
		s.round.mu.RUnlock()
	}
	s.closing = maintenance || paused || time.Since(s.lastActivity) >= defaultIdleTimeout
	return s.closing
}

type round struct {
	id      string
	home    string
	metrics *ingest.Metrics // set only while measurement recording is on
	// transactions samples the driver transactions since the round started.
	transactions func() []perftrace.Count
	observation  uint64
	predecessor  *round
	onTerminal   func(Result) error
	launched     bool // protected by server.mu; registration alone is not launch
	// handed are the requests that this round gave to a later one, and
	// unclaimed marks a queued round that no request asked for. Both are
	// protected by server.mu.
	handed    map[string]handOver
	unclaimed bool
	// Written before usageDone, read only by terminal receipt projections.
	unmetIssues map[string][]ingest.SourceIssue
	// diagnostics is the worker's private failure log; in-process rounds
	// have none.
	diagnostics *diagnosticLog

	// classified is the origin pass of the current execution.
	classified sessionorigin.ReconcileSummary

	// inventoryID is the source coverage acceptance of the current execution:
	// the round id, or a new attempt id when a replay finds an earlier
	// acceptance of the round (see roundInventoryID).
	inventoryID string

	// One scan-lock lifetime, including superseded inventories and every
	// serving batch. The lenders must see the caches the writers update.
	proofs                         *store.AntigravityProofRound
	usageFailures, sessionFailures *ingest.FailureCache

	// registry decides which formats serve a domain; nil is the default one.
	registry *ingest.Registry
	// companions is nil while no client has sources that depend on others.
	companions *companionSource
	// databases are the container slots to read.
	databases       []*databaseSource
	databaseOutcome databaseOutcome
	// databaseChanges counts the usage events that the databases' history
	// added or corrected.
	databaseChanges map[string]int
	// coreOnly keeps the round away from the session database, including what
	// is derived from both. The caller then takes the outcome from usageErr and
	// databaseFailures. withheld keeps the watch checkpoint.
	coreOnly                             bool
	usageErr, databaseFailures, withheld error
	// requests are the ones that wait for a history sweep, duty is what this
	// round leaves of that, and evidence proves the completed containers again
	// for a publication.
	requests sweepRequests
	// refreshID is the latest rescan that joined an in-process round.
	refreshID string
	// work is what the round does beside a database view.
	work     workload
	duty     sweepDuty
	evidence func(context.Context) error
	// memberProgress counts the containers' members in each domain, beside the
	// files that the domain's scan counts.
	memberProgress map[ingest.Domain]*servingDomainProgress
	// native is the watch fingerprint of the Antigravity roots from before the
	// discovery. Without one the watch checkpoint keeps the earlier one.
	native *string
	// discovered fingerprints the captured discovery for a database slice.
	discovered      string
	nextSourceCheck time.Time
	// waiting reports a round queued behind this one.
	waiting func() bool

	done               chan struct{}
	usageDone          chan struct{}
	sessionDone        chan struct{}
	once               sync.Once
	doneOnce           sync.Once
	usageOnce          sync.Once
	sessionOnce        sync.Once
	mu                 sync.RWMutex
	result             Result
	progress           Progress
	progressSeq        uint64
	terminalErr        error
	cacheNow           func() time.Time
	servingVault       provider.CredentialVault
	openCore           func(context.Context, string) (*store.Store, error)
	openSessions       func(context.Context, string) (*store.Store, error)
	beforeDiscovery    func()
	afterDiscovery     func([]ingest.Source)
	beforeImport       func()
	beforeServingBatch func(int)
	afterTerminal      func()
	publishFullServing func(context.Context, string) (desktop.ServingSnapshot, error)
	inventoryObserved  chan struct{}
	inventoryOnce      sync.Once
	serving            bool
	publication        *desktop.ServingSnapshot
	appOwners          map[string]int
	cliObligation      bool
	pausing            bool
	cancelWork         context.CancelFunc
}

type roundRunner func(context.Context, string, string, string, bool) Result

func newRound(home string) *round {
	return newRoundWithID(home, newID(), 0)
}

func newRoundWithID(home, id string, observation uint64) *round {
	return &round{
		id:                id,
		home:              home,
		observation:       observation,
		done:              make(chan struct{}),
		usageDone:         make(chan struct{}),
		sessionDone:       make(chan struct{}),
		inventoryObserved: make(chan struct{}),
		progress: Progress{
			Stage:   "waiting",
			Usage:   DomainProgress{State: "pending"},
			Session: DomainProgress{State: "pending"},
		},
	}
}

func (r *round) observedInventory() bool {
	select {
	case <-r.inventoryObserved:
		return true
	default:
		return false
	}
}

func (r *round) completed() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *round) execute(ctx context.Context, stateRoot string, lockHeld bool) {
	r.executeWith(ctx, stateRoot, lockHeld, nil)
}

func (r *round) executeWith(ctx context.Context, stateRoot string, lockHeld bool, run roundRunner) {
	r.once.Do(func() {
		var releaseLock func() error
		defer func() {
			if releaseLock != nil {
				_ = releaseLock()
			}
		}()
		perftrace.Mark(perftrace.JobStart)
		if perftrace.Enabled() {
			r.metrics = &ingest.Metrics{}
			r.transactions = perftrace.MeasureTransactions()
		}
		resourcesBefore := currentProcessResources()
		if run == nil {
			r.executeProductionWithLock(ctx, stateRoot, lockHeld, &releaseLock)
		} else {
			r.setResult(run(ctx, stateRoot, r.home, r.id, lockHeld))
		}
		r.setProcessResources(resourcesBefore, currentProcessResources())
		// scan.end is recorded before the result is published: a caller that
		// stops tracing as soon as its request returns must still see it.
		r.markEnd()
		r.complete()
	})
}

func (r *round) executeProduction(ctx context.Context, stateRoot string, lockHeld bool) {
	var releaseLock func() error
	defer func() {
		if releaseLock != nil {
			_ = releaseLock()
		}
	}()
	r.executeProductionWithLock(ctx, stateRoot, lockHeld, &releaseLock)
}

func (r *round) executeProductionWithLock(ctx context.Context, stateRoot string, lockHeld bool, releaseLock *func() error) {
	ctx = store.WithScanWrites(ctx)
	cancelledAt := sync.OnceValue(time.Now)
	stop := context.AfterFunc(ctx, func() { cancelledAt() })
	defer stop()
	started := time.Now().UTC()
	r.setResult(Result{
		RoundID: r.id, StartedAt: started,
		Usage:   UsageResult{State: "pending"},
		Session: SessionResult{State: "pending"},
	})
	r.setProgressStage("checking")
	if err := platform.RevalidateOwnership(stateRoot); err != nil {
		r.setUsage(failedUsage(err, 0))
		r.setSession(failedSession(err, 0))
		return
	}
	if !lockHeld {
		lock, err := electScanner(ctx, stateRoot, 5*time.Second)
		if err != nil {
			r.recordFailure("usage,session", withStage("scan_lock", err))
			r.setUsage(failedUsage(err, 0))
			r.setSession(failedSession(err, 0))
			return
		}
		*releaseLock = lock.Release
	}
	discoverStarted := time.Now()
	if r.beforeDiscovery != nil {
		r.beforeDiscovery()
	}
	finishDiscovery := perftrace.Span(perftrace.ScanDiscovery)
	if native, err := watch.AntigravityFingerprint(ctx, r.home); err == nil {
		r.native = &native
	}
	sources, discoverErr := ingest.DiscoverWithMetrics(ctx, r.home, r.metrics)
	finishDiscovery(perftrace.Count{Key: "sources", Value: int64(len(sources))})
	r.setDiscovery(time.Since(discoverStarted).Milliseconds())
	// Admission and capability selection share this boundary. A serving request
	// accepted during discovery upgrades this round before any consumer starts.
	r.mu.Lock()
	serving := r.serving
	r.inventoryOnce.Do(func() { close(r.inventoryObserved) })
	r.mu.Unlock()
	if discoverErr != nil {
		r.recordFailure("usage,session", withStage("discovery", discoverErr))
		r.setUsage(failedUsage(discoverErr, 0))
		r.setSession(failedSession(discoverErr, 0))
		return
	}
	if len(r.databases) > 0 {
		r.discovered = ingest.FingerprintSources(sources)
	}
	if r.afterDiscovery != nil {
		r.afterDiscovery(sources)
	}
	serving = serving && !servingSettled(ctx, stateRoot, r.home, r.cacheNow)

	openCore := r.openCore
	if openCore == nil {
		openCore = store.Open
	}
	openSessions := r.openSessions
	if openSessions == nil {
		openSessions = store.OpenSessions
	}
	// Checked again under the scan lock. Neither domain may start on a pair
	// with only one upgraded database, not even a round for the other domain.
	if err := finishPendingMigration(ctx, stateRoot); err != nil {
		r.recordFailure("usage,session", withStage("migrate_state", err))
		r.setUsage(failedUsage(err, 0))
		r.setSession(failedSession(err, 0))
		return
	}
	core, coreErr := openCore(ctx, stateRoot)
	if coreErr == nil {
		defer core.Close()
	}
	coreErr = withStage("open_core", coreErr)
	sessions, sessionsErr := openSessions(ctx, stateRoot)
	if sessionsErr == nil {
		defer sessions.Close()
	}
	defer func() {
		if ctx.Err() != nil && r.inventoryID != "" {
			pauseCancelledInventories(cancelledAt(), r.inventoryID, core, sessions)
		}
	}()
	sessionsErr = withStage("open_sessions", sessionsErr)
	if coreErr == nil {
		r.sessionFailures, coreErr = core.LoadSourceFailures(ctx, ingest.ConsumerSession)
		coreErr = withStage("load_session_failures", coreErr)
	}
	if coreErr == nil {
		r.usageFailures, coreErr = core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
		coreErr = withStage("load_usage_failures", coreErr)
	}
	access := store.AntigravityProofAccess{
		UsageFailures: r.usageFailures, SessionFailures: r.sessionFailures, AllWriters: true,
	}
	if coreErr == nil {
		access.Usage = core
	}
	if sessionsErr == nil {
		access.Session = sessions
	}
	var usageBind, sessionBind error
	r.proofs, usageBind, sessionBind = bindScanPublications(ctx, stateRoot, access)
	defer r.proofs.Close()
	if coreErr == nil && r.proofs.Store(ingest.AntigravityProofUsage) == nil {
		coreErr = withStage("bind_usage", usageBind)
	}
	if sessionsErr == nil && r.proofs.Store(ingest.AntigravityProofSession) == nil {
		sessionsErr = withStage("bind_session", sessionBind)
	}
	// Keep provisional native deletions separate from the frozen source list.
	// A stale proof supersedes this acceptance before either consumer starts.
	sources, missing := ingest.PlanHidden(r.home, sources, store.KnownSources(ctx, stateRoot))
	cleanup := nativeCleanup{
		paths: missing, usageFailures: r.usageFailures, sessionFailures: r.sessionFailures,
	}
	if coreErr != nil || sessionsErr != nil {
		cleanup.withhold()
		sources = ingest.WithPendingAntigravityRemovals(sources, cleanup.retry)
		cleanup.retry = nil
	}
	for {
		if serving && coreErr == nil && sessionsErr == nil {
			r.executeServingDiscovered(ctx, stateRoot, started, sources, core, sessions, &cleanup)
		} else {
			r.executeDiscovered(ctx, stateRoot, started, sources, core, sessions, coreErr, sessionsErr, &cleanup)
		}
		if len(cleanup.retry) == 0 {
			return
		}
		sources = ingest.WithPendingAntigravityRemovals(sources, cleanup.retry)
		cleanup.retry = nil
		cleanup.superseded = true
	}
}

func (r *round) executeDiscovered(ctx context.Context, stateRoot string, started time.Time, sources []ingest.Source, core, sessions *store.Store, coreErr, sessionsErr error, cleanup *nativeCleanup) {
	inventoryFingerprint := session.InventoryFingerprint(r.home, sources)
	var coreAccepted, sessionsAccepted bool
	if coreErr == nil {
		coreAccepted, coreErr = core.AbandonScanInventories(ctx, r.id)
		coreErr = withStage(domainStage("abandon_round_inventories", false), coreErr)
	}
	if sessionsErr == nil {
		sessionsAccepted, sessionsErr = sessions.AbandonScanInventories(ctx, r.id)
		sessionsErr = withStage(domainStage("abandon_round_inventories", true), sessionsErr)
	}
	r.inventoryID = roundInventoryID(r.id, coreAccepted || sessionsAccepted)
	databases := (*roundDatabases)(nil)
	if coreErr == nil {
		databases, coreErr = r.captureDatabases(ctx, core, sessions)
		coreErr = withStage("capture_databases", coreErr)
	}
	defer databases.close()
	r.evidence = databases.evidence(core, sessions)
	if coreErr == nil {
		coreErr = withStage(domainStage("accept_inventory", false), r.acceptDomainInventory(ctx, core, sources, databases, false, started))
	}
	if sessionsErr == nil {
		sessionsErr = withStage(domainStage("accept_inventory", true), r.acceptDomainInventory(ctx, sessions, sources, databases, true, started))
	}

	var usageService *usage.Service
	var planUsage, planSessions *store.Store
	usageProgress, sessionProgress := r.domainProgress(sources, databases)
	r.memberProgress = map[ingest.Domain]*servingDomainProgress{ingest.DomainUsage: &usageProgress, ingest.DomainSession: &sessionProgress}
	if coreErr == nil {
		planUsage = core
		usageService = r.usageService(core, &usageProgress)
	}
	if sessionsErr == nil {
		planSessions = sessions
	}
	plan, usagePlanErr, sessionPlanErr := r.planRound(ctx, sources, planUsage, planSessions, usageService)
	kind := ingest.BatchConfirmation
	if len(plan.bodies()) > 0 {
		kind = ingest.BatchBody
	}
	r.metrics.RecordBatch(kind)
	coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true, Metrics: r.metrics})
	defer coordinator.Close()
	var usageInventory usage.Inventory
	queue := newServingQueue(plan, started)
	switch {
	case coreErr != nil:
		usagePlanErr = withStage("seal_skipped_usage", sealSkippedSources(coordinator, sources, ingest.ConsumerUsage))
		if usagePlanErr == nil {
			usagePlanErr = coreErr
		}
	case usagePlanErr == nil:
		usageService.Coordinator = coordinator
		members := r.usagePaths(queue.take(servingStep{sources: sources}).usage)
		skipUsageExcept(coordinator, sources, members)
		usageInventory, usagePlanErr = plan.usage.PlanForCoordinator(ctx, coordinator, members, true)
		if usagePlanErr == nil {
			usagePlanErr = withStage("register_claude_history", usageService.RegisterClaudeHistory(ctx, plan.usage.Inventory))
		}
	}
	if coreErr == nil {
		usagePlanErr = withStage("plan_usage", usagePlanErr)
	}
	indexed := r.formats().SourcesFor(ingest.DomainSession, sources)
	var sessionCurrent bool
	if sessionsErr == nil {
		if sessionPlanErr == nil {
			sessionCurrent, sessionPlanErr = planSessionScan(ctx, plan, sessions, r.home, indexed, coordinator)
		}
		sessionPlanErr = withStage("plan_session", sessionPlanErr)
	} else {
		sessionPlanErr = withStage("seal_skipped_session", sealSkippedSources(coordinator, sources, ingest.ConsumerSession))
		if sessionPlanErr == nil {
			sessionPlanErr = sessionsErr
		}
	}
	if len(cleanup.paths) != 0 && (usagePlanErr != nil || sessionPlanErr != nil) {
		cleanup.withhold()
		return
	}
	if usagePlanErr != nil && sessionPlanErr != nil {
		r.failUsage(usagePlanErr, 0)
		r.failSession(sessionPlanErr, 0)
		return
	}
	if usagePlanErr != nil {
		if err := coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
			r.failUsage(usagePlanErr, 0)
			r.failSession(withStage("abandon_plan_usage", err), 0)
			return
		}
		r.failUsage(usagePlanErr, 0)
		coordinator.ConsumerDone(ingest.ConsumerUsage)
	}
	if sessionPlanErr != nil {
		if err := coordinator.AbandonPlan(ingest.ConsumerSession); err != nil {
			r.failUsage(withStage("abandon_plan_session", err), 0)
			r.failSession(sessionPlanErr, 0)
			return
		}
		r.failSession(sessionPlanErr, 0)
		coordinator.ConsumerDone(ingest.ConsumerSession)
	}
	r.setProgressStage("importing")
	finishIngest := perftrace.Span(perftrace.IngestRead)
	if r.beforeImport != nil && !cleanup.superseded {
		r.beforeImport()
	}
	if err := r.batchBoundary(ctx); err != nil {
		r.failUsage(err, 0)
		r.failSession(err, 0)
		return
	}
	removals := &usage.Inventory{}
	if plan.usage != nil {
		removals = &plan.usage.Inventory
	}
	if err := cleanup.resolve(ctx, r.home, core, sessions, r.proofs, removals, r.metrics); err != nil {
		r.failUsage(withStage("native_cleanup", err), 0)
		r.failSession(withStage("native_cleanup", err), 0)
		return
	}
	// The usage batch was cut from the plan before the cleanup settled removals.
	usageInventory.Removed = removals.Removed
	if len(cleanup.retry) != 0 {
		return
	}
	coordinator.Start(ctx)
	nativePaths := acceptedNativePaths(sources)
	var usageNative, sessionNative chan error
	var catchup nativeCatchup
	if len(nativePaths) > 0 && usagePlanErr == nil && sessionPlanErr == nil {
		usageNative, sessionNative = make(chan error, 1), make(chan error, 1)
		catchup = r.planNativeCatchup(sources, usageInventory, sessionCurrent)
	}
	// A reducer must release its streams before waiting for its peer. Only
	// native sources need this exchange; caches and public issues stay local.
	coverageIssues := func(scanErr error, send, receive chan error) (error, bool) {
		nativeErr := nativePaths.failures(scanErr)
		if send == nil {
			return scanErr, nativeErr != nil
		}
		send <- nativeErr
		select {
		case <-ctx.Done():
			return ctx.Err(), true
		case peerErr := <-receive:
			return errors.Join(scanErr, peerErr), nativeErr != nil || peerErr != nil
		}
	}
	// Databases follow the file work of both domains, and the session
	// inventory ends after they have committed.
	filesIndexed, databasesDone := make(chan struct{}), make(chan struct{})
	finishFiles, finishDatabases := sync.OnceFunc(func() { close(filesIndexed) }), sync.OnceFunc(func() { close(databasesDone) })
	if databases.empty() || usagePlanErr != nil {
		finishDatabases()
	}
	if sessionPlanErr != nil {
		finishFiles()
	}
	var wait sync.WaitGroup
	wait.Add(1)
	if usagePlanErr == nil {
		wait.Add(1)
		files := r.work.begin()
		go func() {
			defer wait.Done()
			defer finishDatabases()
			defer files()
			defer perftrace.Span(perftrace.ScanUsage)()
			started := time.Now()
			changes, scanErr := catchup.scanUsage(ctx, usageService, usageInventory)
			coordinator.ConsumerDone(ingest.ConsumerUsage)
			usageService.Coordinator = nil
			scanErr = r.scanReleasedUsage(ctx, core, queue, usageService, &usageProgress, changes, scanErr)
			duration := time.Since(started).Milliseconds()
			issues, nativePartial := coverageIssues(scanErr, usageNative, sessionNative)
			if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
				finishFailedInventory(ctx, core, r.inventoryID, scanErr)
				r.failUsage(withStage("scan_usage", scanErr), duration)
				return
			}
			nativePartial = nativePartial || len(usageService.HeldSources()) > 0
			if err := usageService.FinalizeInventory(ctx, plan.usage.Inventory, errors.Join(scanErr, queue.withheldFailure(), r.withheld)); err != nil {
				finishFailedInventory(ctx, core, r.inventoryID, err)
				r.failUsage(withStage("finalize_usage", err), duration)
				return
			}
			if err := core.SaveSourceFailures(ctx, ingest.ConsumerUsage, usageService.Failures, sources); err != nil {
				r.failUsage(withStage("save_usage_failures", err), duration)
				return
			}
			if err := core.MarkInventorySourceFailures(ctx, r.inventoryID, issues); err != nil {
				r.failUsage(withStage("mark_usage_failures", err), duration)
				return
			}
			if !databases.empty() {
				select {
				case <-ctx.Done():
					r.failUsage(ctx.Err(), duration)
					return
				case <-filesIndexed:
				}
				if !r.coreOnly && len(plan.bodies())+len(plan.usage.Inventory.Removed) > 0 {
					// The files' results are not held back by a time slice.
					r.publishFinalServing(ctx, stateRoot)
				}
				files()
				if err := databases.scan(ctx, core, planSessions, false); err != nil {
					finishFailedInventory(ctx, core, r.inventoryID, err)
					r.failUsage(withStage("scan_databases", err), duration)
					return
				}
				finishDatabases()
			}
			if err := databases.record(ctx, core); err != nil {
				finishFailedInventory(ctx, core, r.inventoryID, err)
				r.failUsage(withStage("record_databases", err), duration)
				return
			}
			if err := finishUsageInventory(ctx, core, usageService, r.inventoryID, nativePartial || !plan.companions.complete() || databases.partial(ingest.DomainUsage), plan.usage.Inventory); err != nil {
				r.failUsage(withStage("finish_usage_inventory", err), duration)
				return
			}
			if _, err := core.SettleTelemetry(ctx, time.Now(), telemetry.SettleAfter); err != nil {
				finishFailedInventory(ctx, core, r.inventoryID, err)
				r.failUsage(withStage("settle_telemetry", err), duration)
				return
			}
			r.handOver(databases)
			r.databaseFailures = databases.failures(ingest.DomainUsage)
			scanErr = errors.Join(scanErr, r.databaseFailures)
			addDatabaseChanges(changes, r.databaseChanges)
			r.setUsage(UsageResult{State: "completed", Changes: changes, Issues: ingest.SourceIssues(scanErr, r.home), DurationMS: duration})
		}()
	}
	go func() {
		defer wait.Done()
		<-r.usageDone
		<-r.sessionDone
		r.mu.Lock()
		usageResult := r.result.Usage
		r.mu.Unlock()
		if ctx.Err() != nil || usageResult.State != "completed" || r.coreOnly {
			return
		}
		// Cache publication is best effort and remains independent from the
		// durable usage outcome. Scope-specific callers have already observed
		// their terminal domain result before this derived work completes.
		defer perftrace.Span(perftrace.ScanDerive)()
		started := time.Now()
		r.setProgressStage("statistics")
		// A successful session result includes projection and classification.
		// A session failure still permits publishing the durable usage result.

		_ = r.desktopService(stateRoot).PublishDerivedSnapshotCache(ctx, desktop.WireVersion)
		r.publishFinalServing(ctx, stateRoot)
		r.setDerivedCache(time.Since(started).Milliseconds())
	}()
	if sessionPlanErr == nil {
		wait.Add(1)
		files := r.work.begin()
		finishFiles := func() { files(); finishFiles() }
		go func() {
			defer wait.Done()
			defer finishFiles()
			// Ends when the scan returns, before the wait for usage below.
			finishSession := perftrace.Span(perftrace.ScanSession)
			started := time.Now()
			options := r.sessionOptions(plan, indexed, coordinator)
			options.Progress = sessionRoundProgress{round: r, serving: &sessionProgress}
			scan, scanErr := session.ScanWithOptions(ctx, sessions.DB, r.home, options)
			scan.Documents += cleanup.documents
			scan.Removed += cleanup.removed
			finishSession()
			coordinator.ConsumerDone(ingest.ConsumerSession)
			catchup.sessionFinished()
			issues, nativePartial := coverageIssues(scanErr, sessionNative, usageNative)
			if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
				finishFailedInventory(ctx, sessions, r.inventoryID, scanErr)
				r.failSession(withStage("scan_session", scanErr), time.Since(started).Milliseconds())
				return
			}
			finishFiles()
			select {
			case <-ctx.Done():
				r.failSession(ctx.Err(), time.Since(started).Milliseconds())
				return
			case <-databasesDone:
			}
			if err := sessions.MarkInventorySourceFailures(ctx, r.inventoryID, issues); err != nil {
				r.failSession(withStage("mark_session_failures", err), time.Since(started).Milliseconds())
				return
			}
			if err := finishAcceptedInventory(ctx, sessions, r.inventoryID, nativePartial || databases.partial(ingest.DomainSession)); err != nil {
				r.failSession(withStage("finish_session_inventory", err), time.Since(started).Milliseconds())
				return
			}
			epoch, err := sessions.SessionIndexEpoch(ctx)
			if err != nil {
				r.failSession(withStage("session_index_epoch", err), time.Since(started).Milliseconds())
				return
			}
			if coreErr == nil {
				// The core database has one writer per round. Usage publishes
				// through deferred transactions that read before writing, so a
				// concurrent checkpoint commit fails them with SQLITE_BUSY_SNAPSHOT
				// instead of waiting.
				select {
				case <-ctx.Done():
					r.failSession(ctx.Err(), time.Since(started).Milliseconds())
					return
				case <-r.usageDone:
				}
				if err := core.SaveSourceFailures(ctx, ingest.ConsumerSession, r.sessionFailures, sources); err != nil {
					r.failSession(withStage("save_session_failures", err), time.Since(started).Milliseconds())
					return
				}
				if err := r.settleAndClassify(ctx, stateRoot, core, sessions, usageService); err != nil {
					r.failSession(withStage("settle_and_classify", err), time.Since(started).Milliseconds())
					return
				}
				checkpoint := r.classified.Checkpoint(sessionorigin.WatchFingerprint(epoch, inventoryFingerprint))
				if !ingest.NeedsRetry(scanErr) {
					settled := map[string]string{"watch.fingerprint.session": checkpoint}
					if r.native != nil {
						settled[sessionorigin.AntigravityWatchFingerprint] = *r.native
					}
					if err := core.SettleCheckpoint(ctx, settled); err != nil {
						r.failSession(withStage("watch_fingerprint", err), time.Since(started).Milliseconds())
						return
					}
				}
			}
			duration := time.Since(started).Milliseconds()
			scanErr = errors.Join(scanErr, databases.failures(ingest.DomainSession))
			r.setSession(SessionResult{State: "completed", Scan: scan, Issues: ingest.SourceIssues(scanErr, r.home), DurationMS: duration})
		}()
	}
	wait.Wait()
	if r.metrics != nil {
		coordinator.Close()
		finishIngest(append(r.metrics.Counts(), perftrace.Count{Key: "claude_dependency_body_bytes", Value: usageInventory.ClaudeDependencyBodyBytes()})...)
	}
}

// scanReleasedUsage reads the dependent sources that the evidence committed so
// far releases, until no further one is, and confirms what is left. issues are
// the recoverable failures of the scans before it.
func (r *round) scanReleasedUsage(ctx context.Context, core *store.Store, queue *servingQueue, service *usage.Service, progress *servingDomainProgress, changes map[string]int, issues error) error {
	if r.companions == nil {
		return issues
	}
	for issues == nil || ingest.IsSourceReadError(issues) {
		if err := r.batchBoundary(ctx); err != nil {
			return err
		}
		if err := r.planCompanions(ctx, queue.plan, core); err != nil {
			return err
		}
		step, ok := queue.next()
		if !ok {
			progress.base = progress.current
			progress.finishBatch(queue.waiting())
			break
		}
		kind := ingest.BatchConfirmation
		if len(step.body) > 0 {
			kind = ingest.BatchBody
		}
		r.metrics.RecordBatch(kind)
		inventory, err := queue.plan.usage.Batch(r.usagePaths(step.usage), false)
		if err != nil {
			return err
		}
		progress.base = progress.current
		more, err := service.ScanInventory(ctx, inventory)
		if err != nil && !ingest.IsSourceReadError(err) {
			return err
		}
		issues = errors.Join(issues, err)
		for key, value := range more {
			if key != "files" {
				changes[key] += value
			}
		}
	}
	return issues
}

// A native reader skips the shared stream even when it has work. Preserve
// the session plan's unchanged result for native sources instead of
// inferring it from a sealed skip. Mixed plans still use the shared reader.
func planSessionScan(ctx context.Context, plan *changeSet, sessions *store.Store, home string, sources []ingest.Source, coordinator *ingest.Coordinator) (bool, error) {
	current := true
	for _, src := range sources {
		if src.Native == nil {
			return false, session.PlanForCoordinatorWithReplays(ctx, sessions.DB, home, sources, coordinator, plan.sessions.UnreadablePaths, plan.sessionsPending)
		}
		current = current && plan.sessions.Reusable[src.Path]
	}
	return current, sealSkippedSources(coordinator, sources, ingest.ConsumerSession)
}

// Schedule a lagging usage source after the session domain has finished its
// work, so that its peer lookup and reservation meet no session writer. This
// applies when the session checkpoint is already current, and to a previously
// refused generation that can be retried once session has consumed its tail.
// It only saves a wait or a refusal: a writer waits briefly for a holder, and
// the reducer still has to prove the replacement.
type nativeCatchup struct {
	paths map[string]bool
	done  chan struct{}
}

func (r *round) planNativeCatchup(sources []ingest.Source, inventory usage.Inventory, sessionCurrent bool) nativeCatchup {
	var plan nativeCatchup
	if len(inventory.Appended)+len(inventory.Mutated) == 0 {
		return plan
	}
	var failed map[string]ingest.FailedGeneration
	if r.usageFailures.NeedsRetry() {
		failed = r.usageFailures.Snapshot(sources)
	}
	if !sessionCurrent && len(failed) == 0 {
		return plan
	}
	changed := make(map[string]bool, len(inventory.Appended)+len(inventory.Mutated))
	for _, paths := range [][]string{inventory.Appended, inventory.Mutated} {
		for _, path := range paths {
			changed[path] = true
		}
	}
	for _, src := range sources {
		if _, ok := src.AntigravityProofSource(); !ok || !changed[src.Path] || !r.sessionFailures.CanLendAntigravity(src.Path) {
			continue
		}
		f := failed[src.Path]
		retry := f.Retry && (f.Issue.Reason == "source_unreadable" || f.Issue.Reason == ingest.ReasonSourceProofUnverifiable)
		if !sessionCurrent && !retry {
			continue
		}
		if plan.done == nil {
			plan = nativeCatchup{paths: make(map[string]bool), done: make(chan struct{})}
		}
		plan.paths[src.Path] = true
	}
	return plan
}

func (p nativeCatchup) sessionFinished() {
	if p.done != nil {
		close(p.done)
	}
}

// Both portions report progress against one accepted inventory.
type catchupProgress struct {
	usage.ScanProgressReporter
	total, offset, skipped     int
	lastProcessed, lastSkipped int
}

func (p *catchupProgress) Update(v usage.ScanProgress) {
	p.lastProcessed, p.lastSkipped = v.Processed, v.Skipped
	v.Total = p.total
	v.Processed += p.offset
	v.Skipped += p.skipped
	p.ScanProgressReporter.Update(v)
}

func (p nativeCatchup) scanUsage(ctx context.Context, service *usage.Service, inventory usage.Inventory) (map[string]int, error) {
	if p.done == nil {
		return service.ScanInventory(ctx, inventory)
	}
	if len(p.paths) == len(inventory.Entries) {
		service.Coordinator.ConsumerDone(ingest.ConsumerUsage)
		<-p.done
		return service.ScanInventory(ctx, inventory)
	}
	// Only the selected native entries move to the end. Drain independent
	// work (including any shared streams) concurrently with the session scan.
	first, last := inventory, inventory
	first.Entries, last.Entries = nil, nil
	for _, entry := range inventory.Entries {
		if p.paths[entry.Path] {
			last.Entries = append(last.Entries, entry)
		} else {
			first.Entries = append(first.Entries, entry)
		}
	}
	last.PendingMissing = last.PendingMissing || len(last.Removed) != 0
	last.Removed = nil
	batch, reporter := service.CoverageBatch, service.Progress
	progress := catchupProgress{ScanProgressReporter: reporter, total: len(inventory.Entries)}
	if reporter != nil {
		service.Progress = &progress
	}
	service.CoverageBatch = true
	defer func() { service.CoverageBatch, service.Progress = batch, reporter }()
	changes, err := service.ScanInventory(ctx, first)
	if changes == nil || err != nil && !ingest.IsSourceReadError(err) {
		return changes, err
	}
	// A recoverable read failure counts toward Total but not Processed.
	progress.offset, progress.skipped = progress.lastProcessed, progress.lastSkipped
	service.Coordinator.ConsumerDone(ingest.ConsumerUsage)
	<-p.done
	more, lastErr := service.ScanInventory(ctx, last)
	if lastErr != nil && !ingest.IsSourceReadError(lastErr) {
		return changes, lastErr
	}
	for key, value := range more {
		changes[key] += value
	}
	err = errors.Join(err, lastErr)
	if !batch {
		if finishErr := service.FinalizeInventory(ctx, inventory, err); finishErr != nil {
			return changes, finishErr
		}
	}
	return changes, err
}

func sealSkippedSources(coordinator *ingest.Coordinator, sources []ingest.Source, consumer string) error {
	for _, source := range sources {
		coordinator.Skip(source.Path, consumer)
	}
	return coordinator.Seal(consumer)
}

func (r *round) setResult(result Result) {
	r.mu.Lock()
	r.result = result
	r.mu.Unlock()
}

type usageRoundProgress struct {
	round   *round
	serving *servingDomainProgress
}

func (p usageRoundProgress) Start() {}
func (p usageRoundProgress) Stop()  {}
func (p usageRoundProgress) Update(value usage.ScanProgress) {
	if p.serving != nil {
		p.serving.update(value.Processed, value.Skipped)
		return
	}
	total := value.Total
	p.round.setDomainProgress(true, DomainProgress{State: "processing", Committed: value.Processed - value.Skipped, Total: &total, Skipped: value.Skipped})
}

type sessionRoundProgress struct {
	round   *round
	serving *servingDomainProgress
}

func (p sessionRoundProgress) Start() {}
func (p sessionRoundProgress) Stop()  {}
func (p sessionRoundProgress) Update(value session.ScanProgress) {
	if p.serving != nil {
		p.serving.update(value.Processed, value.Skipped)
		return
	}
	total := value.Total
	p.round.setDomainProgress(false, DomainProgress{State: "processing", Committed: value.Processed - value.Skipped, Total: &total, Skipped: value.Skipped})
}

func (r *round) setProgressStage(stage string) {
	r.mu.Lock()
	if r.progress.Stage != stage {
		r.progress.Stage = stage
		r.progressSeq++
		r.progress.Sequence = r.progressSeq
	}
	r.mu.Unlock()
}

func (r *round) setDomainProgress(usageDomain bool, progress DomainProgress) {
	r.mu.Lock()
	if usageDomain {
		r.progress.Usage = progress
	} else {
		r.progress.Session = progress
	}
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
	r.mu.Unlock()
}

func (r *round) setDiscovery(duration int64) {
	r.mu.Lock()
	r.result.Stages.DiscoveryMS = duration
	r.mu.Unlock()
}

func (r *round) setUsage(result UsageResult) {
	r.mu.Lock()
	r.result.Usage = result
	r.result.Stages.UsageMS = result.DurationMS
	r.progress.Usage.State = result.State
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
	r.mu.Unlock()
	r.usageOnce.Do(func() { close(r.usageDone) })
}

func (r *round) setSession(result SessionResult) {
	r.mu.Lock()
	r.result.Session = result
	r.result.Stages.SessionMS = result.DurationMS
	r.progress.Session.State = result.State
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
	r.mu.Unlock()
	r.sessionOnce.Do(func() { close(r.sessionDone) })
}

func (r *round) setDerivedCache(duration int64) {
	perftrace.Mark(perftrace.ProjectionDone)
	r.mu.Lock()
	r.result.Stages.DerivedCacheMS = duration
	r.mu.Unlock()
}

func (r *round) setProcessResources(before, after processResources) {
	r.mu.Lock()
	if after.cpuTime >= before.cpuTime {
		r.result.Stages.WorkerCPUTimeMS = (after.cpuTime - before.cpuTime).Milliseconds()
	}
	r.result.Stages.WorkerPeakRSSBytes = after.peakRSS
	r.mu.Unlock()
}

// markEnd records the round outcome counters used by P08: ingest work plus
// the usage events and session documents the round imported.
func (r *round) markEnd() {
	if !perftrace.Enabled() {
		return
	}
	r.mu.Lock()
	counts := []perftrace.Count{
		{Key: "usage_imported", Value: int64(r.result.Usage.Changes["imported"])},
		{Key: "session_documents", Value: int64(r.result.Session.Scan.Documents)},
		{Key: "session_sources", Value: int64(r.result.Session.Scan.Sources)},
	}
	r.mu.Unlock()
	if r.metrics != nil {
		counts = append(counts, r.metrics.Counts()...)
		counts = append(counts, r.metrics.ClassifiedCounts()...)
	}
	if r.transactions != nil {
		counts = append(counts, r.transactions()...)
	}
	perftrace.Mark(perftrace.ScanEnd, counts...)
}

func (r *round) finishDone(err error) {
	r.doneOnce.Do(func() {
		if err != nil {
			r.mu.Lock()
			r.terminalErr = err
			r.mu.Unlock()
		}
		close(r.done)
	})
}

func (r *round) complete() {
	r.usageOnce.Do(func() { close(r.usageDone) })
	r.sessionOnce.Do(func() { close(r.sessionDone) })
	r.mu.Lock()
	r.result.CompletedAt = time.Now().UTC()
	if !r.result.StartedAt.IsZero() {
		r.result.Stages.TotalMS = r.result.CompletedAt.Sub(r.result.StartedAt).Milliseconds()
	}
	result := r.result
	r.progress.Stage = "completed"
	r.progressSeq++
	r.progress.Sequence = r.progressSeq
	r.mu.Unlock()
	var terminalErr error
	if r.onTerminal != nil {
		terminalErr = r.onTerminal(result)
	}
	if r.afterTerminal != nil {
		r.afterTerminal()
	}
	r.finishDone(terminalErr)
}

func (r *round) snapshot() Result {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.result
}

func (r *round) progressSnapshot() Progress {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.progress
}

func (r *round) scopeDone(scope Scope) (<-chan struct{}, error) {
	switch scope {
	case ScopeUsage:
		return r.usageDone, nil
	case ScopeSession:
		return r.sessionDone, nil
	case ScopeBoth:
		return r.done, nil
	default:
		return nil, ErrInvalidScope
	}
}

func (r *round) wait(ctx context.Context, scope Scope) (Result, error) {
	done, err := r.scopeDone(scope)
	if err != nil {
		return Result{}, err
	}
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-done:
		result := r.snapshot()
		if scope == ScopeBoth {
			r.mu.RLock()
			err := r.terminalErr
			r.mu.RUnlock()
			if err != nil {
				return Result{}, err
			}
		}
		return result, nil
	}
}

func (r *round) waitWithProgress(ctx context.Context, scope Scope, emit func(Progress) error) (Result, error) {
	done, err := r.scopeDone(scope)
	if err != nil {
		return Result{}, err
	}
	// No more than five coalesced updates per second per subscriber; the
	// terminal state on <-done is always emitted immediately below regardless
	// of ticker cadence.
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var lastSequence uint64
	hasEmitted := false
	emitLatest := func() error {
		progress := r.progressSnapshot()
		if hasEmitted && progress.Sequence == lastSequence {
			return nil
		}
		if err := emit(progress); err != nil {
			return err
		}
		lastSequence = progress.Sequence
		hasEmitted = true
		return nil
	}
	if err := emitLatest(); err != nil {
		return Result{}, err
	}
	for {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-ticker.C:
			if err := emitLatest(); err != nil {
				return Result{}, err
			}
		case <-done:
			if err := emitLatest(); err != nil {
				return Result{}, err
			}
			return r.wait(ctx, scope)
		}
	}
}

func (r *round) covers(scope Scope) bool {
	switch scope {
	case ScopeUsage:
		select {
		case <-r.usageDone:
			return false
		default:
			return true
		}
	case ScopeSession:
		select {
		case <-r.sessionDone:
			return false
		default:
			return true
		}
	case ScopeBoth:
		select {
		case <-r.usageDone:
			return false
		default:
		}
		select {
		case <-r.sessionDone:
			return false
		default:
			return true
		}
	default:
		return false
	}
}

func failedUsage(err error, duration int64) UsageResult {
	return UsageResult{State: "failed", ErrorCode: failureCode(err), OwnershipRefusal: ownershipFailure(err), DurationMS: duration}
}

func failedSession(err error, duration int64) SessionResult {
	return SessionResult{State: "failed", ErrorCode: failureCode(err), OwnershipRefusal: ownershipFailure(err), DurationMS: duration}
}

func ownershipFailure(err error) *platform.ErrStateOwnershipRefused {
	var refused *platform.ErrStateOwnershipRefused
	if !errors.As(err, &refused) {
		return nil
	}
	copy := *refused
	return &copy
}

func failureCode(err error) string {
	var refused *platform.ErrStateOwnershipRefused
	if errors.As(err, &refused) {
		return "state_ownership_refused"
	}
	var stateErr *store.Error
	if errors.As(err, &stateErr) && stateErr.Code != "" {
		return stateErr.Code
	}
	switch {
	case errors.Is(err, store.ErrTelemetrySourceIdentityPending):
		return "source_identity_pending"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "scan_failed"
	}
}

// BindScanPublications uses only stores already authorized by the caller.
// Call under scan.lock, outside state.lock. A missing or unusable peer leaves
// at most one local writer. Each caller must check its own domain before
// scanning and close the round before releasing scan.lock.
func BindScanPublications(ctx context.Context, root string, access store.AntigravityProofAccess) *store.AntigravityProofRound {
	r, _, _ := bindScanPublications(ctx, root, access)
	return r
}

func bindScanPublications(ctx context.Context, root string, access store.AntigravityProofAccess) (*store.AntigravityProofRound, error, error) {
	proofs, usageErr, sessionErr := store.TryAntigravityProofRound(ctx, root, access)
	if proofs != nil {
		return proofs, nil, nil
	}
	if usageErr == nil {
		usageErr = store.ErrAntigravityProofUnavailable
	}
	if sessionErr == nil {
		sessionErr = store.ErrAntigravityProofUnavailable
	}
	for _, local := range []struct {
		domain ingest.AntigravityProofDomain
		db     *store.Store
	}{{ingest.AntigravityProofUsage, access.Usage}, {ingest.AntigravityProofSession, access.Session}} {
		if local.db == nil {
			continue
		}
		proofs := store.ReserveLocalAntigravityProofRound(ctx, root, local.domain)
		if proofs == nil {
			return nil, usageErr, sessionErr
		}
		if proofs.BindLocal(ctx, local.db) {
			return proofs, usageErr, sessionErr
		}
		proofs.Close()
	}
	return nil, usageErr, sessionErr
}

// The intent file stays in place. Each attempt owns a fresh descriptor, so
// closing it (including on process death) releases only that attempt's flock.
const maintenanceFile = "scan-maintenance.lock"

func tryIntent(root string, mode int) (*os.File, error) {
	path := filepath.Join(root, maintenanceFile)
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 || st.Nlink != 1 || int(st.Uid) != os.Geteuid()) {
		err = errors.New("invalid scan maintenance lock")
	}
	if err == nil {
		err = unix.Flock(fd, mode|unix.LOCK_NB)
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = errMaintenance
		}
	}
	if err == nil {
		var current unix.Stat_t
		if err = unix.Lstat(path, &current); err == nil && (current.Dev != st.Dev || current.Ino != st.Ino) {
			err = store.ErrLockLost
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// Hold shared intent through admission (including durable installation), never
// while waiting behind another scanner. Called with the admission mutex held.
func (s *server) admitLocked() (func(), error) {
	if s.closing || s.maintenance != nil && s.maintenance() {
		return nil, errMaintenance
	}
	if s.stateRoot == "" {
		return func() {}, nil
	}
	f, err := tryIntent(s.stateRoot, unix.LOCK_SH)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

func (s *server) maintenanceLocked() bool {
	release, err := s.admitLocked()
	if err != nil {
		return true
	}
	release()
	return false
}

func electScanner(ctx context.Context, root string, timeout time.Duration) (*store.Lock, error) {
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		intent, err := tryIntent(root, unix.LOCK_SH)
		if err != nil {
			return nil, err
		}
		lock, err := store.AcquireScanLock(ctx, root, 0)
		_ = intent.Close()
		if !errors.Is(err, store.ErrStateBusy) || time.Until(deadline) <= 0 {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(25*time.Millisecond, time.Until(deadline))):
		}
	}
}

func acquireMaintenance(ctx context.Context, root string, timeout time.Duration, migrate bool) (func() error, error) {
	deadline := time.Now().Add(timeout)
	held := platform.StateOwnershipHeld()
	root, _, err := prepareStateRoot(root)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		intent, err := tryIntent(root, unix.LOCK_EX)
		if errors.Is(err, errMaintenance) {
			if time.Until(deadline) <= 0 {
				return nil, store.ErrStateBusy
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(min(10*time.Millisecond, time.Until(deadline))):
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if migrate {
			if err := installation.FinishStateMigrationBefore(ctx, root, held, deadline); err != nil {
				_ = intent.Close()
				return nil, err
			}
		}
		lock, err := store.AcquireScanLock(ctx, root, max(0, time.Until(deadline)))
		if err != nil {
			_ = intent.Close()
			return nil, err
		}
		return func() error { return errors.Join(lock.Release(), intent.Close()) }, nil
	}
}

// WithMaintenance waits behind the same worker election lock before a rebuild
// or watcher mutation.  It deliberately does not join a running round because
// maintenance has different source semantics; it only prevents a second live
// scanner from racing the worker.
func WithMaintenance(ctx context.Context, stateRoot string, timeout time.Duration, run func(context.Context) error) error {
	release, err := AcquireMaintenance(ctx, stateRoot, timeout)
	if err != nil {
		return err
	}
	defer release()
	return run(ctx)
}

// AcquireMaintenance returns the documented barrier used by rebuild and watch
// paths.  Callers acquire it before their own state lock so a worker holding
// scan.lock can finish rather than deadlocking behind a waiting maintenance
// command that already owns state.lock.
func AcquireMaintenance(ctx context.Context, stateRoot string, timeout time.Duration) (func() error, error) {
	return acquireMaintenance(ctx, stateRoot, timeout, true)
}

// AcquireCoreMaintenance is AcquireMaintenance for a watcher without the
// session domain. It has upgraded older state before its first round, and none
// of its rounds opens the session database, not even to look at its version.
func AcquireCoreMaintenance(ctx context.Context, stateRoot string, timeout time.Duration) (func() error, error) {
	return acquireMaintenance(ctx, stateRoot, timeout, false)
}

var localRounds = struct {
	sync.Mutex
	byState map[string]*round
	pending map[string]*round
	// databases are kept per state root and home, as a worker keeps them.
	databases map[string]map[string][]*databaseSource
	registry  *ingest.Registry
}{
	byState: map[string]*round{},
	pending: map[string]*round{},
}

func selectLocalRoundLocked(stateRoot, home string, scope Scope, now func() time.Time, serving bool) (*round, bool, error) {
	intent, err := tryIntent(stateRoot, unix.LOCK_SH)
	if err != nil {
		return nil, false, err
	}
	defer intent.Close()
	current := localRounds.byState[stateRoot]
	if current == nil {
		r := newRound(home)
		r.serving = serving
		r.cacheNow = now
		localRounds.byState[stateRoot] = r
		return r, true, nil
	}
	if !current.completed() && current.home != home {
		return nil, false, errors.New("incompatible scan worker configuration")
	}
	current.mu.Lock()
	if !current.pausing && !current.observedInventory() && current.covers(scope) {
		current.serving = current.serving || serving
		current.mu.Unlock()
		return current, false, nil
	}
	current.mu.Unlock()
	if pending := localRounds.pending[stateRoot]; pending != nil {
		pending.mu.Lock()
		if !pending.pausing {
			if pending.home != home {
				pending.mu.Unlock()
				return nil, false, errors.New("incompatible scan worker configuration")
			}
			pending.serving = pending.serving || serving
			pending.mu.Unlock()
			return pending, false, nil
		}
		pending.mu.Unlock()
	}
	if current.completed() {
		r := newRound(home)
		r.serving = serving
		r.cacheNow = now
		localRounds.byState[stateRoot] = r
		return r, true, nil
	}
	followUp := newRound(home)
	followUp.predecessor = current
	followUp.serving = serving
	followUp.cacheNow = now
	localRounds.pending[stateRoot] = followUp
	return followUp, true, nil
}

// localRequests stands for the callers of an in-process round. They have no
// receipt to bind or to hand over: a round goes on with the list that an
// earlier one left open, reads a new list once that one ended, and returns
// what it reached.
type localRequests struct{ round *round }

func (localRequests) waiting() bool { return true }
func (q localRequests) refresh(string) string {
	if q.round == nil {
		return ""
	}
	q.round.mu.RLock()
	defer q.round.mu.RUnlock()
	return q.round.refreshID
}
func (localRequests) freeze(string) error         { return nil }
func (localRequests) handOver(sweepDuty) []string { return nil }

func launchLocalRoundLocked(stateRoot string, r *round) {
	r.launched = true
	if localRounds.databases == nil {
		localRounds.databases = map[string]map[string][]*databaseSource{}
	}
	kept := localRounds.databases[stateRoot]
	r.registry = localRounds.registry
	r.requests, r.databases = localRequests{round: r}, keptDatabases(&kept, stateRoot, r.home)
	localRounds.databases[stateRoot] = kept
	r.onTerminal = func(Result) error { return completeLocalRound(stateRoot, r) }
	r.waiting = func() bool {
		localRounds.Lock()
		defer localRounds.Unlock()
		return localRounds.pending[stateRoot] != nil
	}
	workCtx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancelWork = cancel
	r.mu.Unlock()
	go func() {
		defer cancel()
		if r.predecessor != nil {
			<-r.predecessor.done
		}
		if err := workCtx.Err(); err != nil {
			r.setResult(Result{RoundID: r.id})
			r.setUsage(failedUsage(err, 0))
			r.setSession(failedSession(err, 0))
			r.complete()
			return
		}
		r.execute(workCtx, stateRoot, false)
	}()
}

func completeLocalRound(stateRoot string, r *round) error {
	localRounds.Lock()
	defer localRounds.Unlock()
	if localRounds.byState[stateRoot] == r {
		if next := localRounds.pending[stateRoot]; next != nil {
			delete(localRounds.pending, stateRoot)
			localRounds.byState[stateRoot] = next
		} else {
			delete(localRounds.byState, stateRoot)
		}
	}
	r.finishDone(nil)
	return nil
}

func localRequest(ctx context.Context, stateRoot, home string, scope Scope, now func() time.Time, onProgress func(Progress), refresh ...bool) (Result, error) {
	localRounds.Lock()
	r, start, err := selectLocalRoundLocked(stateRoot, home, scope, now, false)
	if err != nil {
		localRounds.Unlock()
		return Result{}, err
	}
	id := newID()
	r.registerOwner(id, false)
	if slices.Contains(refresh, true) {
		r.refreshed(id)
	}
	if start {
		launchLocalRoundLocked(stateRoot, r)
	}
	localRounds.Unlock()
	if onProgress != nil {
		return r.waitWithProgress(ctx, scope, func(progress Progress) error {
			onProgress(progress)
			return nil
		})
	}
	return r.wait(ctx, scope)
}

func finishPendingMigration(ctx context.Context, stateRoot string) error {
	pending, err := store.StateMigrationPending(ctx, stateRoot)
	if err != nil || !pending {
		return err
	}
	return store.MigrateStateLocked(ctx, stateRoot)
}

// WithScanMigration applies the worker's maintenance-aware election to
// migrations performed before a scan, including the CLI's earlier preflight.
// It takes no lock itself, so current roots can still reconnect or replay.
func WithScanMigration(ctx context.Context) context.Context {
	return store.WithScanMigrationElection(ctx, electScanner)
}

// Only an actual upgrade needs election here. A current root must still
// allow reconnecting to an accepted request while maintenance waits.
func admitStateRoot(ctx context.Context, stateRoot string) (string, string, error) {
	if stateRoot != "" {
		if err := installation.EnsureStateMigrated(WithScanMigration(ctx), stateRoot); err != nil {
			return "", "", err
		}
	}
	return prepareStateRoot(stateRoot)
}

func prepareStateRoot(stateRoot string) (string, string, error) {
	if stateRoot == "" {
		return "", "", errors.New("scan state root is required")
	}
	resolved, err := platform.GuardStateRoot(stateRoot)
	if err != nil {
		return "", "", err
	}
	if err = platform.EnsureStateRoot(resolved); err != nil {
		return "", "", err
	}
	digest := sha256.Sum256([]byte(resolved))
	return resolved, hex.EncodeToString(digest[:]), nil
}

func socketPath(stateRoot, stateID string) (string, error) {
	parent, err := scanRuntimeParent(stateRoot)
	if err != nil {
		return "", err
	}
	if err := secureRuntimeDirectory(parent); err != nil {
		return "", err
	}
	shortID := stateID
	if len(shortID) > 24 {
		shortID = shortID[:24]
	}
	directory := filepath.Join(parent, shortID)
	if err := secureRuntimeDirectory(directory); err != nil {
		return "", err
	}
	return filepath.Join(directory, "w"), nil
}

func scanRuntimeParent(stateRoot string) (string, error) {
	if runtime.GOOS == "darwin" {
		// launchd supplies each macOS account a protected per-user temporary
		// directory. A compact child keeps the Unix socket below sockaddr_un's
		// path limit without exposing a predictable /tmp directory to other users.
		parent := filepath.Join(os.TempDir(), "ad-s")
		if len(filepath.Join(parent, strings.Repeat("f", 24), "w")) < 104 {
			return parent, nil
		}
		return compactDarwinRuntimeParent(stateRoot)
	}
	return filepath.Join(scanRuntimeBase(), fmt.Sprintf("agentdeck-scan-%d", os.Geteuid())), nil
}

// compactDarwinRuntimeParent stores only a random basename in the private
// state root. The corresponding /tmp directory is established atomically, so
// another account cannot predict and pre-create the fallback while independent
// client and worker processes still resolve the same short path.
func compactDarwinRuntimeParent(stateRoot string) (string, error) {
	locator := filepath.Join(stateRoot, runtimeParentLocator)
	for attempt := 0; attempt < 8; attempt++ {
		if parent, found, err := readRuntimeParentLocator(locator); err != nil {
			return "", err
		} else if found {
			if err = secureRuntimeDirectory(parent); err == nil {
				return parent, nil
			}
			if removeErr := os.Remove(locator); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				return "", removeErr
			}
		}

		bytes := make([]byte, 16)
		if _, err := rand.Read(bytes); err != nil {
			return "", err
		}
		name := fmt.Sprintf("ad-s-%d-%s", os.Geteuid(), hex.EncodeToString(bytes))
		parent := filepath.Join("/tmp", name)
		if err := os.Mkdir(parent, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		installed, err := installRuntimeParentLocator(stateRoot, locator, name)
		if err != nil {
			_ = os.Remove(parent)
			return "", err
		}
		if installed {
			return parent, nil
		}
		_ = os.Remove(parent)
	}
	return "", errors.New("could not establish private scan runtime directory")
}

func readRuntimeParentLocator(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 128 {
		return "", false, errors.New("scan runtime parent locator is invalid")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	name := strings.TrimSpace(string(contents))
	prefix := fmt.Sprintf("ad-s-%d-", os.Geteuid())
	if filepath.Base(name) != name || !strings.HasPrefix(name, prefix) || len(name) != len(prefix)+32 {
		return "", false, errors.New("scan runtime parent locator is invalid")
	}
	if _, err = hex.DecodeString(strings.TrimPrefix(name, prefix)); err != nil {
		return "", false, errors.New("scan runtime parent locator is invalid")
	}
	return filepath.Join("/tmp", name), true, nil
}

func installRuntimeParentLocator(stateRoot, locator, name string) (bool, error) {
	temporary, err := os.CreateTemp(stateRoot, ".scan-runtime-parent-*")
	if err != nil {
		return false, err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err = temporary.Chmod(platform.FileMode); err == nil {
		_, err = temporary.WriteString(name + "\n")
	}
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Link(temporaryPath, locator); errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func scanRuntimeBase() string {
	if runtime.GOOS != "windows" {
		return "/tmp"
	}
	return os.TempDir()
}

func secureRuntimeDirectory(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("scan runtime path is not an owned directory: %s", path)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && uint32(stat.Uid) != uint32(os.Geteuid()) {
		return fmt.Errorf("scan runtime path is not owned by the current user: %s", path)
	}
	return os.Chmod(path, 0o700)
}

func removeSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("scan runtime path is not a socket: %s", path)
	}
	return os.Remove(path)
}

type ownerMetadata struct {
	StateID  string `json:"state_id"`
	Nonce    string `json:"nonce"`
	Protocol int    `json:"protocol"`
	PID      int    `json:"pid"`
}

func writeOwnerMetadata(path, stateID, nonce string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("scan runtime owner metadata is not a regular file: %s", path)
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	contents, err := json.Marshal(ownerMetadata{StateID: stateID, Nonce: nonce, Protocol: ProtocolVersion, PID: os.Getpid()})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.Write(append(contents, '\n')); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return nil
}

// roundInventoryID names one execution's coverage acceptance. A round's first
// execution accepts under its own id. A replay of a round whose earlier worker
// stopped after accepting needs a new attempt id: inventory ids are unique and
// the earlier acceptance stays until reclaimed. The receipt keeps the round id.
func roundInventoryID(roundID string, accepted bool) string {
	if !accepted {
		return roundID
	}
	return roundID + "." + newID()
}

func newID() string {
	bytes := make([]byte, 12)
	if _, err := rand.Read(bytes); err == nil {
		return hex.EncodeToString(bytes)
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
