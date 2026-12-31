package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"modernc.org/sqlite"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/buildinfo"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/errdefs"
	"github.com/kitdine/agent-deck/internal/extension"
	"github.com/kitdine/agent-deck/internal/hookrefusal"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/shellconfig"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/usagehook"
	"github.com/kitdine/agent-deck/internal/watch"
)

var userHomeDir = os.UserHomeDir

// Nil in production; tests keep OS registration evidence separate from CLI contracts.
var doctorRegistrationProbe func(context.Context, bool) doctor.RegistrationDetails

var sleepForHookReconciliation = time.Sleep
var detectInvokingShell = shellconfig.DetectInvokingShell
var newShellConfigManager = shellconfig.New
var parentProcessID = os.Getppid

// displayLocation is the zone human-readable output uses. Usage reports also
// resolve their local dates and buckets in it. It is a seam for the same reason
// userHomeDir is: tests need a fixed frame, and the machine zone cannot be
// pinned any other way once the process is running, because TZ is read only on
// the first resolution of time.Local.
var displayLocation = func() *time.Location { return time.Local }
var machineIdentity credentialvault.MachineIdentity = platform.MachineIdentity
var newCredentialVault = func(stateRoot string) provider.CredentialVault {
	return credentialvault.New(stateRoot, machineIdentity)
}
var credentialIsTerminal = func(file *os.File) bool { return term.IsTerminal(int(file.Fd())) }
var credentialReadPassword = term.ReadPassword
var usageProgressIsTerminal = func(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}
var shellSetupIsTerminal = func(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}
var newUsageProgress = func(stderr io.Writer, quiet bool) usage.ScanProgressReporter {
	return newUsageProgressOutput(stderr, quiet, usageProgressIsTerminal(stderr))
}

var newSessionProgress = func(stderr io.Writer, quiet bool) session.ScanProgressReporter {
	return newSessionProgressOutput(stderr, quiet, usageProgressIsTerminal(stderr))
}

var newScanProgress = func(stderr io.Writer, quiet bool, scope scanruntime.Scope) *scanProgressOutput {
	return &scanProgressOutput{stderr: stderr, quiet: quiet, terminal: usageProgressIsTerminal(stderr), scope: scope, now: time.Now}
}

var rebuildSessionIndex = session.RebuildWithOptions

var scanRuntimeExecutable = func() string { return "" }
var scanRuntimeForceLocal = scanRuntimeLocalTestMode

type sessionUsageContextKey struct{}

// sessionIndexOpenErrorKey carries the session index open failure of the
// interactive browser, which reports it inside its terminal owner.
type sessionIndexOpenErrorKey struct{}

func sessionUsageFromContext(ctx context.Context) (*usage.Service, bool) {
	service, ok := ctx.Value(sessionUsageContextKey{}).(*usage.Service)
	return service, ok
}

type commandOptions struct {
	stateDir          string
	format            string
	quiet             bool
	verbose           bool
	noColor           bool
	stdin             io.Reader
	stdout            io.Writer
	stderr            io.Writer
	resolvedStateRoot string
	stateRootError    error
	stateRootResolved bool
	// ownershipPredates tells that this process had an ownership session
	// before stateRoot asked for one, so no upgrade may end it.
	ownershipPredates bool
	// readsOlderState tells that openQueryStore found an older core.
	readsOlderState bool
	// explicitScan is set by the commands whose purpose is a scan. Reports that
	// scan first must not go around a retry delay.
	explicitScan bool
}

type inputError struct {
	err error
}

const (
	usageProgressInitialDelay = time.Second
	usageProgressRefresh      = 250 * time.Millisecond
)

type usageProgressTimer interface {
	Chan() <-chan time.Time
	Stop()
}

type usageProgressTicker interface {
	Chan() <-chan time.Time
	Stop()
}

type usageProgressClock interface {
	NewTimer(time.Duration) usageProgressTimer
	NewTicker(time.Duration) usageProgressTicker
}

type realUsageProgressClock struct{}

type realUsageProgressTimer struct{ *time.Timer }

func (timer realUsageProgressTimer) Chan() <-chan time.Time { return timer.C }
func (timer realUsageProgressTimer) Stop()                  { timer.Timer.Stop() }

type realUsageProgressTicker struct{ *time.Ticker }

func (ticker realUsageProgressTicker) Chan() <-chan time.Time { return ticker.C }
func (ticker realUsageProgressTicker) Stop()                  { ticker.Ticker.Stop() }

func (realUsageProgressClock) NewTimer(delay time.Duration) usageProgressTimer {
	return realUsageProgressTimer{Timer: time.NewTimer(delay)}
}

func (realUsageProgressClock) NewTicker(interval time.Duration) usageProgressTicker {
	return realUsageProgressTicker{Ticker: time.NewTicker(interval)}
}

type usageProgressOutput struct {
	stderr   io.Writer
	quiet    bool
	terminal bool
	clock    usageProgressClock

	mu              sync.Mutex
	progress        usage.ScanProgress
	sessionProgress session.ScanProgress
	sessionMode     bool
	emitted         bool
	done            chan struct{}
	wg              sync.WaitGroup
}

type sessionProgressOutput struct{ *usageProgressOutput }

type scanProgressOutput struct {
	stderr    io.Writer
	quiet     bool
	terminal  bool
	scope     scanruntime.Scope
	now       func() time.Time
	mu        sync.Mutex
	lastStage string
	lastWrite time.Time
	emitted   bool
}

func (p *scanProgressOutput) Update(progress scanruntime.Progress) {
	if p == nil || p.quiet || progress.Stage == "completed" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if progress.Stage == p.lastStage && !p.lastWrite.IsZero() && now.Sub(p.lastWrite) < 200*time.Millisecond {
		return
	}
	message := scanProgressMessage(progress, p.scope)
	if message == "" {
		return
	}
	if p.terminal {
		_, _ = fmt.Fprintf(p.stderr, "\r\x1b[2K%s", message)
	} else {
		_, _ = fmt.Fprintln(p.stderr, message)
	}
	p.lastStage = progress.Stage
	p.lastWrite = now
	p.emitted = true
}

func (p *scanProgressOutput) Stop() {
	if p == nil || p.quiet || !p.terminal {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.emitted {
		_, _ = io.WriteString(p.stderr, "\n")
	}
}

func scanProgressMessage(progress scanruntime.Progress, scope scanruntime.Scope) string {
	switch progress.Stage {
	case "waiting":
		return "Waiting for current scan"
	case "checking":
		return "Checking source files"
	case "statistics":
		return "Calculating statistics"
	case "importing":
		parts := make([]string, 0, 2)
		if scope != scanruntime.ScopeSession {
			parts = append(parts, scanDomainProgressMessage("usage", progress.Usage))
		}
		if scope != scanruntime.ScopeUsage {
			parts = append(parts, scanDomainProgressMessage("session", progress.Session))
		}
		return "Importing: " + strings.Join(parts, "; ")
	default:
		return ""
	}
}

func scanDomainProgressMessage(name string, progress scanruntime.DomainProgress) string {
	if progress.Total != nil && *progress.Total > 0 {
		message := fmt.Sprintf("%s %d/%d committed", name, progress.Committed, *progress.Total)
		if progress.Skipped > 0 {
			message += fmt.Sprintf(", %d skipped", progress.Skipped)
		}
		return message
	}
	return name + " processing"
}

func newUsageProgressOutput(stderr io.Writer, quiet, terminal bool) *usageProgressOutput {
	return newUsageProgressOutputWithClock(stderr, quiet, terminal, realUsageProgressClock{})
}

func newUsageProgressOutputWithClock(stderr io.Writer, quiet, terminal bool, clock usageProgressClock) *usageProgressOutput {
	return &usageProgressOutput{stderr: stderr, quiet: quiet, terminal: terminal, clock: clock}
}

func newSessionProgressOutput(stderr io.Writer, quiet, terminal bool) *sessionProgressOutput {
	return newSessionProgressOutputWithClock(stderr, quiet, terminal, realUsageProgressClock{})
}

func newSessionProgressOutputWithClock(stderr io.Writer, quiet, terminal bool, clock usageProgressClock) *sessionProgressOutput {
	return &sessionProgressOutput{usageProgressOutput: newUsageProgressOutputWithClock(stderr, quiet, terminal, clock)}
}

func (p *usageProgressOutput) Start() {
	if p.quiet {
		return
	}
	p.mu.Lock()
	if p.done != nil {
		p.mu.Unlock()
		return
	}
	p.done = make(chan struct{})
	done := p.done
	timer := p.clock.NewTimer(usageProgressInitialDelay)
	p.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.wg.Done()
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.Chan():
		}
		p.writeProgress()
		ticker := p.clock.NewTicker(usageProgressRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.Chan():
				p.writeProgress()
			}
		}
	}()
}

func (p *usageProgressOutput) Update(progress usage.ScanProgress) {
	p.mu.Lock()
	p.progress = progress
	p.mu.Unlock()
}

func (p *sessionProgressOutput) Update(progress session.ScanProgress) {
	p.mu.Lock()
	p.sessionMode = true
	p.sessionProgress = progress
	p.mu.Unlock()
}

func (p *usageProgressOutput) Stop() {
	if p.quiet {
		return
	}
	p.mu.Lock()
	done := p.done
	if done == nil {
		p.mu.Unlock()
		return
	}
	p.done = nil
	close(done)
	p.mu.Unlock()
	p.wg.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.emitted {
		return
	}
	p.writeProgressLocked()
	if p.terminal {
		_, _ = io.WriteString(p.stderr, "\n")
	}
}

func (p *usageProgressOutput) writeProgress() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writeProgressLocked()
}

func (p *usageProgressOutput) writeProgressLocked() {
	if p.sessionMode {
		if p.sessionProgress.Total == 0 {
			return
		}
		progress := p.sessionProgress
		files := countNoun(int64(progress.Total), "source file", "source files")
		documents := countNoun(int64(progress.Documents), "document", "documents")
		message := fmt.Sprintf("session scan: %d/%d %s, %d %s, %d skipped", progress.Processed, progress.Total, files, progress.Documents, documents, progress.Skipped)
		p.writeProgressMessageLocked(message)
		return
	}
	if p.progress.Total == 0 {
		return
	}
	files := countNoun(int64(p.progress.Total), "source file", "source files")
	message := fmt.Sprintf("usage scan: %d/%d %s", p.progress.Processed, p.progress.Total, files)
	if p.progress.Reason != "" {
		message += " (" + p.progress.Reason + ")"
	}
	p.writeProgressMessageLocked(message)
}

func (p *usageProgressOutput) writeProgressMessageLocked(message string) {
	if p.terminal {
		_, _ = fmt.Fprintf(p.stderr, "\r\x1b[2K%s", message)
	} else {
		_, _ = fmt.Fprintf(p.stderr, "%s\n", message)
	}
	p.emitted = true
}

func (e *inputError) Error() string {
	return e.err.Error()
}

func (e *inputError) Unwrap() error {
	return e.err
}

var processInstallationResolver = func() (platform.InstallationResolver, error) {
	return installation.DefaultResolver(), nil
}

func main() {
	resolver, err := processInstallationResolver()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	platform.SetInstallationResolver(resolver)
	stdout, stderr := io.Writer(os.Stdout), io.Writer(os.Stderr)
	if os.Getenv(perftrace.EnvOut) != "" && !slices.Contains(os.Args[1:], "watch") {
		traceReady := make(chan struct{})
		flushTraceOnTermination(traceReady)
		stdout, stderr = tracePipeOutputs()
		perftrace.Start(perfRole(os.Args[1:]))
		close(traceReady)
	} else {
		perftrace.Start(perfRole(os.Args[1:]))
	}
	code := execute(os.Args[1:], os.Stdin, stdout, stderr)
	_ = store.CloseReadPools()
	_ = perftrace.Close()
	// Keep the process ownership session through kernel teardown, including
	// any final background callbacks. os.Exit releases its flock atomically
	// with process termination; no state access can outlive that release.
	os.Exit(code)
}

// Arm before creating the trace file. A startup SIGTERM waits for the recorder
// before flushing, then retains the original signal termination semantics.
func flushTraceOnTermination(traceReady <-chan struct{}) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM)
	go func() {
		received := <-signals
		<-traceReady
		_ = perftrace.Close()
		signal.Reset(received)
		_ = syscall.Kill(os.Getpid(), received.(syscall.Signal))
	}()
}

// Go normally exits immediately on EPIPE from stdout/stderr. During recording,
// let that write return its error so the recorder can close first. Retrying the
// failed write after Reset invokes Go's normal SIGPIPE exit (sending SIGPIPE via
// Kill alone is ignored by Go and cannot preserve the original exit signal).
func tracePipeOutputs() (io.Writer, io.Writer) {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return tracePipeWriter{os.Stdout}, tracePipeWriter{os.Stderr}
}

type tracePipeWriter struct{ file *os.File }

func (w tracePipeWriter) Write(data []byte) (int, error) {
	n, err := w.file.Write(data)
	if errors.Is(err, syscall.EPIPE) {
		_ = perftrace.Close()
		signal.Reset(syscall.SIGPIPE)
		return w.file.Write(data)
	}
	return n, err
}

// perfRole names this process in measurement traces: the scan worker is the
// collector, App helper invocations run under desktop, the rest is CLI.
func perfRole(args []string) perftrace.Role {
	for _, arg := range args {
		switch arg {
		case "scan-worker":
			return perftrace.RoleCollector
		case "desktop":
			return perftrace.RoleHelper
		}
	}
	return perftrace.RoleCLI
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	command, err := executeCommand(args, stdin, stdout, stderr)
	if err == nil {
		return 0
	}
	if jsonOutputRequested(args) {
		envelope := output.NewErrorWithDetails(automationCommandName(command), errorCode(err), errorMessage(err), errorDetails(err), commandNow())
		_ = json.NewEncoder(stderr).Encode(envelope)
	} else {
		renderCommandErrorText(stderr, err)
	}
	return errorExitCode(err)
}

type commandLockErrorDetails struct {
	Resource        string  `json:"resource"`
	Reason          string  `json:"reason"`
	ActionKind      *string `json:"action_kind"`
	RecoveryCommand *string `json:"recovery_command"`
}

type commandExtensionSyncErrorDetails struct {
	Resource           string  `json:"resource"`
	Reason             string  `json:"reason"`
	ActionKind         string  `json:"action_kind"`
	RecoveryCommand    *string `json:"recovery_command"`
	InventoryCommitted bool    `json:"inventory_committed"`
}

type commandExtensionInventoryErrorDetails struct {
	Resource           string  `json:"resource"`
	Reason             string  `json:"reason"`
	ActionKind         string  `json:"action_kind"`
	RecoveryCommand    *string `json:"recovery_command"`
	ManualPrerequisite *string `json:"manual_prerequisite"`
}

func errorDetails(err error) any {
	var refused *platform.ErrStateOwnershipRefused
	if errors.As(err, &refused) {
		return map[string]string{"resource": refused.Resource, "reason": refused.Reason}
	}
	var installRefused *installation.InstallError
	if errors.As(err, &installRefused) {
		return map[string]string{"reason": installRefused.Reason}
	}
	if _, _, details, _, ok := originErrorFields(err); ok {
		return details
	}
	var contention *store.ErrLockContention
	if errors.As(err, &contention) {
		return &commandLockErrorDetails{
			Resource:        contention.Resource,
			Reason:          contention.Reason,
			ActionKind:      contention.ActionKind,
			RecoveryCommand: contention.RecoveryCommand,
		}
	}
	var syncIncomplete *extension.ErrExtensionSyncIncomplete
	if errors.As(err, &syncIncomplete) {
		return &commandExtensionSyncErrorDetails{
			Resource:           "extension_inventory",
			Reason:             "extension_fingerprint_update_failed",
			ActionKind:         "diagnose",
			RecoveryCommand:    nil,
			InventoryCommitted: true,
		}
	}
	var inventoryUnreadable *extension.ErrExtensionInventoryUnreadable
	if errors.As(err, &inventoryUnreadable) {
		prereq := "prereq_extension_inventory_unreadable"
		return &commandExtensionInventoryErrorDetails{
			Resource:           "extension_inventory",
			Reason:             "extension_inventory_unreadable",
			ActionKind:         "manual_prerequisite",
			RecoveryCommand:    nil,
			ManualPrerequisite: &prereq,
		}
	}
	if errors.Is(err, store.ErrStateBusy) {
		return map[string]any{
			"resource": "unknown",
		}
	}
	return nil
}

func errorMessage(err error) string {
	var installRefused *installation.InstallError
	if errors.As(err, &installRefused) {
		return installRefusalMessage(installRefused.Reason)
	}
	if _, message, _, _, ok := originErrorFields(err); ok {
		return message
	}
	var codexConfig *telemetryCodexError
	if errors.As(err, &codexConfig) {
		return codexConfig.text
	}
	var contention *store.ErrLockContention
	if errors.As(err, &contention) {
		switch contention.Resource {
		case "state":
			return "AgentDeck state is busy."
		case "scan":
			return "AgentDeck scan is busy."
		}
	}
	var syncIncomplete *extension.ErrExtensionSyncIncomplete
	if errors.As(err, &syncIncomplete) {
		return "extension inventory changed but extension scan fingerprint update failed"
	}
	var inventoryUnreadable *extension.ErrExtensionInventoryUnreadable
	if errors.As(err, &inventoryUnreadable) {
		return "AgentDeck extension inventory database is unreadable or malformed."
	}
	if errors.Is(err, store.ErrStateBusy) {
		return "AgentDeck is busy."
	}
	return err.Error()
}

func renderCommandErrorText(w io.Writer, err error) {
	var refused *platform.ErrStateOwnershipRefused
	if errors.As(err, &refused) {
		renderStateOwnershipRefusal(w, refused)
		return
	}
	var installRefused *installation.InstallError
	if errors.As(err, &installRefused) {
		renderInstallRefusal(w, installRefused)
		return
	}
	var contention *store.ErrLockContention
	if errors.As(err, &contention) {
		switch contention.Resource {
		case "state":
			fmt.Fprintln(w, "state_busy: AgentDeck state is busy.")
			fmt.Fprintln(w, "  resource: state")
		case "scan":
			fmt.Fprintln(w, "state_busy: AgentDeck scan is busy.")
			fmt.Fprintln(w, "  resource: scan")
		}
		if contention.Resource == "state" || contention.Resource == "scan" {
			lockFile := contention.Resource + ".lock"
			switch contention.Reason {
			case "lock_legacy":
				fmt.Fprintln(w, "  next: Confirm that no AgentDeck process is using this state directory.")
				fmt.Fprintf(w, "  manual prerequisite: Remove %s only after that confirmation.\n", lockFile)
			case "lock_owner_unknown":
				fmt.Fprintf(w, "  next: Do not remove %s. Stop the owning AgentDeck process through its normal lifecycle or wait and diagnose again.\n", lockFile)
			default:
				if contention.Resource == "scan" {
					fmt.Fprintln(w, "  next: Wait for the current scan to finish, then retry this command.")
				} else {
					fmt.Fprintln(w, "  next: Wait for the current state operation to finish, then retry this command.")
				}
			}
			fmt.Fprintln(w, "  diagnose: agentdeck doctor")
			return
		}
	}
	var syncIncomplete *extension.ErrExtensionSyncIncomplete
	if errors.As(err, &syncIncomplete) {
		fmt.Fprintln(w, "extension_sync_incomplete: extension inventory changed but extension scan fingerprint update failed")
		fmt.Fprintln(w, "  resource: extension_inventory")
		fmt.Fprintln(w, "  next: Run read-only diagnostics before taking recovery action.")
		fmt.Fprintln(w, "  diagnose: agentdeck extension doctor")
		return
	}
	var inventoryUnreadable *extension.ErrExtensionInventoryUnreadable
	if errors.As(err, &inventoryUnreadable) {
		fmt.Fprintln(w, "extension_inventory_unreadable: AgentDeck extension inventory database is unreadable or malformed.")
		fmt.Fprintln(w, "  resource: extension_inventory")
		fmt.Fprintln(w, "  next: Resolve the unreadable or malformed AgentDeck database before extension diagnosis can run.")
		fmt.Fprintln(w, "  manual prerequisite: Check AgentDeck state permissions and database health before retrying extension diagnostics.")
		return
	}
	if errors.Is(err, store.ErrStateBusy) {
		fmt.Fprintln(w, "state_busy: AgentDeck is busy.")
		fmt.Fprintln(w, "  resource: unknown")
		fmt.Fprintln(w, "  next: Run read-only diagnostics before taking recovery action.")
		fmt.Fprintln(w, "  diagnose: agentdeck doctor")
		return
	}
	var coverage *usage.ModelsDevCoverageError
	if errors.As(err, &coverage) {
		if prefix, ok := strings.CutSuffix(err.Error(), coverage.Error()); ok {
			models := countNoun(int64(coverage.Models), "model", "models")
			rows := countNoun(int64(coverage.InvalidRows), "invalid row", "invalid rows")
			fmt.Fprintf(w, "%smodels.dev catalog has insufficient first-party coverage (%d %s, %d OpenAI, %d Anthropic, %d %s)\n",
				prefix, coverage.Models, models, coverage.OpenAI, coverage.Anthropic, coverage.InvalidRows, rows)
			return
		}
	}
	fmt.Fprintln(w, err)
}

func jsonOutputRequested(args []string) bool {
	for index, arg := range args {
		if arg == "--format=json" || arg == "--format=ndjson" {
			return true
		}
		if arg == "--format" && index+1 < len(args) && (args[index+1] == "json" || args[index+1] == "ndjson") {
			return true
		}
	}
	return false
}

func automationCommandName(command *cobra.Command) string {
	return commandOutputName(command)
}

func commandOutputName(command *cobra.Command) string {
	if command == nil {
		return "agentdeck"
	}
	path := strings.TrimPrefix(command.CommandPath(), "agentdeck")
	path = strings.TrimSpace(path)
	if path == "" {
		return "agentdeck"
	}
	name := strings.ReplaceAll(path, " ", ".")
	// The origin-source group's JSON command names are fixed by the session
	// classification contract as session.origin_source.<action>.
	if strings.HasPrefix(name, "session.origin-source") {
		name = "session.origin_source" + strings.TrimPrefix(name, "session.origin-source")
	}
	return name
}

func errorCode(err error) string {
	var refused *platform.ErrStateOwnershipRefused
	if errors.As(err, &refused) {
		return "state_ownership_refused"
	}
	var installRefused *installation.InstallError
	if errors.As(err, &installRefused) {
		return "install_claim_refused"
	}
	if code, _, _, _, ok := originErrorFields(err); ok {
		return code
	}
	if code := quotaSampleErrorCode(err); code != "" {
		return code
	}
	var notFound *errdefs.NotFound
	var scanDomain *scanruntime.DomainError
	var syncIncomplete *extension.ErrExtensionSyncIncomplete
	var inventoryUnreadable *extension.ErrExtensionInventoryUnreadable
	var codexConfig *telemetryCodexError
	switch {
	case errors.As(err, &codexConfig):
		return codexConfig.code
	case errors.Is(err, errTelemetryImportUnsupported):
		return errTelemetryImportUnsupported.Error()
	case errors.As(err, &syncIncomplete):
		return "extension_sync_incomplete"
	case errors.As(err, &inventoryUnreadable):
		return "extension_inventory_unreadable"
	case errors.Is(err, extension.ErrReadOnly):
		return extension.ErrReadOnly.Error()
	case errors.Is(err, store.ErrExtensionNotFound):
		return store.ErrExtensionNotFound.Error()
	case errors.Is(err, backup.ErrInvalidArchive):
		return backup.ErrInvalidArchive.Error()
	case errors.Is(err, backup.ErrTargetNotEmpty):
		return backup.ErrTargetNotEmpty.Error()
	case errors.Is(err, backup.ErrDestinationExists):
		return backup.ErrDestinationExists.Error()
	case errors.Is(err, credentialvault.ErrKeyMissing):
		return credentialvault.ErrKeyMissing.Error()
	case errors.Is(err, credentialvault.ErrKeyPermissions):
		return credentialvault.ErrKeyPermissions.Error()
	case errors.Is(err, credentialvault.ErrKeyMachineMismatch):
		return credentialvault.ErrKeyMachineMismatch.Error()
	case errors.Is(err, credentialvault.ErrKeyVersionUnsupported):
		return credentialvault.ErrKeyVersionUnsupported.Error()
	case errors.Is(err, credentialvault.ErrCiphertextInvalid):
		return credentialvault.ErrCiphertextInvalid.Error()
	case errors.Is(err, credentialvault.ErrMachineIdentityMissing):
		return credentialvault.ErrMachineIdentityMissing.Error()
	case errors.As(err, &notFound):
		return notFound.Code
	case errors.As(err, &scanDomain):
		switch scanDomain.Code {
		case store.ErrSchemaAhead.Code, store.ErrStateBusy.Code:
			return scanDomain.Code
		default:
			return "runtime_error"
		}
	case errors.Is(err, store.ErrSchemaAhead):
		return store.ErrSchemaAhead.Code
	case errors.Is(err, store.ErrStateBusy):
		return store.ErrStateBusy.Code
	case errors.Is(err, desktop.ErrUnsupportedWireVersion):
		return desktop.ErrUnsupportedWireVersion.Error()
	case errors.Is(err, desktop.ErrInvalidRecentLimit):
		return desktop.ErrInvalidRecentLimit.Error()
	case isInputError(err):
		return "invalid_argument"
	default:
		return "runtime_error"
	}
}

func errorExitCode(err error) int {
	if _, _, _, exit, ok := originErrorFields(err); ok {
		return exit
	}
	if isInputError(err) {
		return 2
	}
	return 1
}

func sessionShowNotFound(ctx context.Context, opts *commandOptions, client, sessionID string) error {
	message := fmt.Sprintf("no session %q is known", sessionID)
	stateRoot, stateErr := opts.stateRoot()
	if stateErr == nil {
		// Ordinary read-only mode must observe current WAL-backed usage rows. SQLite
		// may materialize owner-only WAL/SHM sidecars, but it does not create the
		// core database or change committed database contents.
		core, err := store.OpenReadOnly(ctx, stateRoot)
		if err != nil {
			return errdefs.NewNotFound(session.CodeSessionNotFound, message, sql.ErrNoRows)
		}
		defer core.Close()
		query := "SELECT EXISTS(SELECT 1 FROM usage_sessions WHERE session_id=?)"
		args := []any{sessionID}
		if client != "" {
			query = "SELECT EXISTS(SELECT 1 FROM usage_sessions WHERE client=? AND session_id=?)"
			args = []any{client, sessionID}
		}
		var exists bool
		if err = core.DB.QueryRowContext(ctx, query, args...).Scan(&exists); err == nil && exists {
			message = fmt.Sprintf("session %q is missing from the session index; run agentdeck session scan", sessionID)
		}
	}
	return errdefs.NewNotFound(session.CodeSessionNotFound, message, sql.ErrNoRows)
}

func isInputError(err error) bool {
	var target *inputError
	return errors.As(err, &target) || errors.Is(err, provider.ErrInvalidProvider) || errors.Is(err, provider.ErrInvalidMultiplier) || errors.Is(err, desktop.ErrUnsupportedWireVersion) || errors.Is(err, desktop.ErrInvalidRecentLimit)
}

func exactArgs(count int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != count {
			return &inputError{err: fmt.Errorf("accepts %d arg(s), received %d", count, len(args))}
		}
		return nil
	}
}

func rangeArgs(minimum, maximum int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) < minimum || len(args) > maximum {
			return &inputError{err: fmt.Errorf("accepts between %d and %d arg(s), received %d", minimum, maximum, len(args))}
		}
		return nil
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	_, err := executeCommand(args, stdin, stdout, io.Discard)
	return err
}

func executeCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) (*cobra.Command, error) {
	root := newRootCommandWithError(stdin, stdout, stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &inputError{err: err} })
	root.SetArgs(args)
	command, err := root.ExecuteC()
	if err != nil && !isInputError(err) && isCobraSyntaxError(err) {
		err = &inputError{err: err}
	}
	return command, err
}

func isCobraSyntaxError(err error) bool {
	message := err.Error()
	return strings.HasPrefix(message, "unknown command ") ||
		strings.HasPrefix(message, "required flag(s) ") ||
		strings.HasPrefix(message, "unknown flag ") ||
		strings.Contains(message, "flag needs an argument") ||
		strings.Contains(message, "if any flags in the group") ||
		strings.HasPrefix(message, "invalid argument ")
}

func newRootCommand(stdin io.Reader, stdout io.Writer) *cobra.Command {
	return newRootCommandWithError(stdin, stdout, io.Discard)
}

var registerAcceptanceCommands func(*cobra.Command, *commandOptions)

func newRootCommandWithError(stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	opts := &commandOptions{format: "text", stdin: stdin, stdout: stdout, stderr: stderr}
	showVersion := false
	root := &cobra.Command{
		Use:           "agentdeck",
		Short:         "Manage local AI provider, usage, and session data",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			if err := opts.validateFormat(); err != nil {
				return err
			}
			commandPath := command.CommandPath()
			if opts.format == "ndjson" && commandPath != "agentdeck watch" && commandPath != "agentdeck scan" && commandPath != "agentdeck desktop bootstrap" {
				return &inputError{err: fmt.Errorf("ndjson format is supported only by watch and scan")}
			}
			if command.CommandPath() == "agentdeck usage hook event" {
				return nil // Its event decides whether, and how long, it waits for the state.
			}
			return prepareOwnershipCommand(opts, command)
		},
		Args: exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			if showVersion {
				return writeBuildIdentity(opts)
			}
			return command.Help()
		},
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	flags := root.PersistentFlags()
	flags.StringVar(&opts.stateDir, "state-dir", "", "AgentDeck state directory")
	flags.StringVar(&opts.format, "format", "text", "Output format: text, json, or ndjson for watch/scan streams")
	flags.BoolVar(&opts.noColor, "no-color", false, "Disable color output")
	flags.BoolVar(&opts.quiet, "quiet", false, "Suppress non-essential output")
	flags.BoolVar(&opts.verbose, "verbose", false, "Include technical provenance in text output")
	root.Flags().BoolVar(&showVersion, "version", false, "Print build identity")
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(newProviderCommand(opts), newCredentialCommand(opts), newUsageCommand(opts), newQuotaCommand(opts), newPriceCommand(opts), newSessionCommand(opts), newExtensionCommand(opts), newWatchCommand(opts), newBackupCommand(opts), newDoctorCommand(opts), newDesktopCommand(opts), newScanCommand(opts), newScanWorkerCommand(opts), newStateCommand(opts), newRunCommand(opts), newVersionCommand(opts), newCompletionCommand(opts), newShellCommand(opts), newShellInitCommand(opts), newTelemetryCommand(opts), newInstallCommand(opts))
	if registerAcceptanceCommands != nil {
		registerAcceptanceCommands(root, opts)
	}
	applyHelpCatalog(root)
	wrapArgumentValidators(root)
	return root
}

type helpEntry struct {
	short   string
	long    string
	example string
}

func argumentHelp(summary, arguments string) string {
	return summary + "\n\nArguments:\n" + arguments
}

func applyHelpCatalog(root *cobra.Command) {
	entries := map[string]helpEntry{
		"provider list":    {short: "List provider definitions"},
		"provider current": {short: "Show current provider selections"},
		"provider status":  {short: "Show provider and credential readiness", long: argumentHelp("Show active selection and credential readiness.", "  name  Optional provider filter."), example: "  agentdeck provider status aigocode"},
		"provider recover": {short: "Inspect and recover interrupted provider switches"},
		"provider show": {
			short:   "Show one provider",
			long:    argumentHelp("Show one provider definition without accessing provider credentials.", "  name  Provider name returned by 'agentdeck provider list'."),
			example: "  agentdeck provider show aigocode",
		},
		"provider add": {
			short: "Create a provider or add one of its credentials",
			long:  argumentHelp("Create a provider or add a named credential when the provider already exists. --credential is the short name; AgentDeck generates <provider>-<credential>-ref. Codex-bound endpoints may include a final /v1, which is removed from the stored base and added back in Codex configuration.", "  name  Provider name. Credential endpoint, multiplier, and clients are flags."),
			example: "  agentdeck provider add aigocode --credential default --endpoint https://api.example.com --clients claude\n" +
				"  agentdeck provider add aigocode --credential codex --endpoint https://api.example.com/v1 --clients codex --multiplier 0.4",
		},
		"provider update": {
			short:   "Update provider credential metadata",
			long:    argumentHelp("Update endpoint, multiplier, or client bindings for one provider credential. A sole credential is inferred.", "  name  Existing provider name."),
			example: "  agentdeck provider update aigocode --credential codex --multiplier 1.2",
		},
		"provider remove": {
			short:   "Remove a provider and its credential",
			long:    argumentHelp("Remove a provider definition, credential metadata, and encrypted credential ciphertext in one SQLite transaction.", "  name  Existing provider name."),
			example: "  agentdeck provider remove aigocode",
		},
		"provider use": {
			short: "Switch a client to a provider",
			long:  argumentHelp("Switch a client to a provider and named credential, inferring unique choices. Codex official sets [model_providers.custom].name to official and removes the custom base URL and bearer token. --via writes the provider's configured wrapper URL as the endpoint for this switch only; the credential written is unchanged either way, and the effective route is reported on stderr. A Codex switch advises starting a new or restarting the running session so the file change is applied. A Claude switch advises restarting running sessions because it reads settings live, and, when selecting official, reports any credential source AgentDeck does not own that overrides the selection.", "  name  Existing provider name, or official for the built-in provider."),
			example: "  agentdeck provider use aigocode --client codex --credential work\n" +
				"  agentdeck provider use aigocode --client codex --via\n" +
				"  agentdeck provider use official --client claude",
		},
		"provider set-wrapper": {
			short: "Set or clear a provider's wrapper URL",
			long:  argumentHelp("Store one wrapper URL per provider, including official. The URL is normalized like a Codex-bound credential endpoint, so a final /v1 is removed; Codex adds it back and Claude uses the base unchanged. Storing a wrapper never routes a switch by itself: only 'provider use --via' writes it. Exactly one of --url and --clear is required. --kind declares which protocol the wrapper speaks; it describes the stored URL, so it cannot be combined with --clear.", "  name  Existing provider name, or official for the built-in provider."),
			example: "  agentdeck provider set-wrapper aigocode --url https://127.0.0.1:8788\n" +
				"  agentdeck provider set-wrapper aigocode --url https://127.0.0.1:8788 --kind headroom\n" +
				"  agentdeck provider set-wrapper aigocode --clear",
		},
		"credential list": {short: "List credential readiness without revealing values", long: argumentHelp("List named credential metadata and readiness.", "  provider  Optional provider filter."), example: "  agentdeck credential list aigocode --client codex"},
		"credential show": {short: "Show one named credential", long: argumentHelp("Show non-secret metadata and readiness for a named credential.", "  provider  Existing provider name."), example: "  agentdeck credential show aigocode --credential work"},
		"credential add": {
			short:   "Store a provider credential",
			long:    argumentHelp("Prompt without terminal echo and add credential-owned endpoint, multiplier, and client metadata through the shared provider-add service.", "  provider  Existing provider name."),
			example: "  agentdeck credential add aigocode --credential work --endpoint https://api.example.com --clients codex,claude",
		},
		"credential update": {
			short:   "Update or rotate a provider credential",
			long:    argumentHelp("Update endpoint, multiplier, bindings, or rotate a named credential without revealing its value.", "  provider  Existing provider name."),
			example: "  agentdeck credential update aigocode --credential work --rotate",
		},
		"credential remove": {
			short:   "Delete a provider credential",
			long:    argumentHelp("Delete named credential metadata and encrypted ciphertext in one SQLite transaction.", "  provider  Existing provider name."),
			example: "  agentdeck credential remove aigocode --credential work",
		},
		"session scan":        {short: "Incrementally scan local client sessions"},
		"scan":                {short: "Run one shared usage and session scan round"},
		"session list":        {short: "List indexed sessions"},
		"session rebuild":     {short: "Rebuild the purgeable session index"},
		"session purge-index": {short: "Delete only the rebuildable session index"},
		"session search": {
			short:   "Search indexed session text",
			long:    argumentHelp("Search the local, separately purgeable session index.", "  query  Search text; quote it when it contains spaces."),
			example: "  agentdeck session search \"provider timeout\"",
		},
		"session show": {
			short:   "Show one indexed session",
			long:    argumentHelp("Show indexed metadata and approved visible text; --activity reads only safe tool metadata from the selected source on demand.", "  session-id  Session identifier returned by session list or search."),
			example: "  agentdeck session show 019abc123 --client codex --activity",
		},
		"session exclude": {
			short:   "Exclude a session source from indexing",
			long:    "Persist an exclusion for future session scans and rebuilds. Both --kind and --value are required.",
			example: "  agentdeck session exclude --kind client --value claude\n  agentdeck session exclude --kind path --value /private/project",
		},
		"extension scan":   {short: "Scan native Codex and Claude extensions"},
		"state migrate":    {short: "Migrate the local AgentDeck state schema"},
		"extension list":   {short: "List discovered extensions"},
		"extension doctor": {short: "Diagnose extension drift and duplicates"},
		"extension show": {
			short:   "Show one extension",
			long:    argumentHelp("Show one discovered native extension and its diagnostics.", "  id  Extension ID returned by extension list."),
			example: "  agentdeck extension show codex:skill:example",
		},
		"extension adopt": {
			short:   "Mark an extension as managed",
			long:    argumentHelp("Adopt an existing native extension into AgentDeck management metadata.", "  id  Extension ID returned by extension list."),
			example: "  agentdeck extension adopt codex:skill:example",
		},
		"extension release": {
			short:   "Release an extension from management",
			long:    argumentHelp("Remove AgentDeck management metadata without deleting the native extension.", "  id  Managed extension ID."),
			example: "  agentdeck extension release codex:skill:example",
		},
		"extension enable": {
			short:   "Request extension enablement",
			long:    argumentHelp("Request enablement for an extension when its native contract supports mutation.", "  id  Extension ID returned by extension list."),
			example: "  agentdeck extension enable codex:skill:example",
		},
		"extension disable": {
			short:   "Request extension disablement",
			long:    argumentHelp("Request disablement for an extension when its native contract supports mutation.", "  id  Extension ID returned by extension list."),
			example: "  agentdeck extension disable codex:skill:example",
		},
		"backup list": {short: "List portable AgentDeck backups"},
		"backup create": {
			short:   "Create an encrypted portable backup",
			long:    argumentHelp("Create an encrypted .adb archive without overwriting an existing file.", "  path  Optional destination. Defaults to the AgentDeck backup directory."),
			example: "  agentdeck backup create\n  agentdeck backup create /secure/agentdeck.adb",
		},
		"backup inspect": {
			short:   "Inspect an encrypted backup manifest",
			long:    argumentHelp("Authenticate an archive and print its manifest without restoring it.", "  path  Existing .adb archive path."),
			example: "  agentdeck backup inspect /secure/agentdeck.adb",
		},
		"backup restore": {
			short:   "Restore an encrypted portable backup",
			long:    argumentHelp("Restore an authenticated archive into an empty AgentDeck state directory.", "  path  Existing .adb archive path."),
			example: "  agentdeck --state-dir /new/state backup restore /secure/agentdeck.adb",
		},
		"usage scan":        {short: "Incrementally import local usage events"},
		"usage summary":     {short: "Summarize local usage and cost", long: argumentHelp("Summarize all history or a local calendar period.", "  period  Optional daily, weekly, or monthly shortcut."), example: "  agentdeck usage summary weekly"},
		"usage stats":       {short: "Show usage, cache hits, models, and activity", long: "Show responsive usage analytics. Use --model with --activity for safe model-level tool summaries.", example: "  agentdeck usage stats --model gpt-5.4 --activity"},
		"usage reconcile":   {short: "Compare OpenCode totals with its attributed usage", long: "Compare the totals that the OpenCode database keeps for its projects and sessions with the usage of the messages it still has. Usage retained from deleted messages is listed apart. Providers, models and days list attributed usage only.", example: "  agentdeck usage reconcile --client opencode\n  agentdeck usage reconcile --client opencode --group-by session --project project-01\n  agentdeck usage reconcile --client opencode --group-by model --no-scan --format json"},
		"usage sessions":    {short: "List session-level usage and cost"},
		"usage diagnose":    {short: "Diagnose usage attribution and source coverage"},
		"usage rebuild":     {short: "Rebuild usage metadata from local sources"},
		"usage hook setup":  {short: "Install runtime attribution hooks", long: argumentHelp("Install only AgentDeck-owned command hooks into Codex and Claude configuration. Existing unrelated hooks are preserved; Codex may require a manual trust approval through /hooks.", " --client codex|claude|all Client configuration to update."), example: " agentdeck usage hook setup\n agentdeck usage hook setup --client codex"},
		"usage hook status": {short: "Inspect runtime attribution hooks", long: argumentHelp("Report managed hook configuration state and client-side activation or trust guidance without changing configuration.", " --client codex|claude|all Client configuration to inspect."), example: " agentdeck usage hook status"},
		"usage hook remove": {short: "Remove runtime attribution hooks", long: argumentHelp("Remove only byte-equivalent AgentDeck-owned command hooks and preserve unrelated configuration.", " --client codex|claude|all Client configuration to update."), example: " agentdeck usage hook remove --client claude"},
		"price history":     {short: "List price catalog provenance history"},
		"price list":        {short: "List current effective model prices", long: argumentHelp("List component-wise merged prices in USD per one million tokens.", "  model  Optional exact model filter."), example: "  agentdeck price list gpt-5.6-sol"},
		"price status":      {short: "Show active price catalog provenance"},
		"price update":      {short: "Update prices from models.dev or a local snapshot"},
		"price override":    {short: "Apply a local structured price override"},
		"run": {
			short:   "Run Codex or Claude with usage attribution",
			long:    argumentHelp("Run a supported client and attribute the resulting local usage events.", "  codex|claude       Client executable to launch.\n  client arguments   Arguments passed unchanged after the required -- separator."),
			example: "  agentdeck run codex -- --help\n  agentdeck run claude -- --version",
		},
		"completion": {short: "Generate shell completion", long: argumentHelp("Generate completion for a supported shell.", "  bash|fish|zsh  Supported shell."), example: "  agentdeck completion zsh"},
		"shell-init": {
			short: "Print shell wrapper functions to stdout; does not install or activate them",
			long: argumentHelp(
				"Print sourceable codex and claude wrapper functions to stdout. Running this command alone changes no shell state and writes no file. The wrappers inject attribution only for an eligible Headroom route; otherwise they invoke the real client unchanged. Use 'agentdeck shell setup' for persistent installation.",
				"  bash|fish|zsh  Supported shell.",
			),
			example: "  eval \"$(agentdeck shell-init bash)\"\n" +
				"  agentdeck shell-init fish | source\n" +
				"  eval \"$(agentdeck shell-init zsh)\"",
		},
		"shell env": {
			short:   "Resolve one client's project attribution environment",
			long:    argumentHelp("Print the current project attribution value for an eligible Headroom route. Ineligible or unreadable state produces no output so shell wrappers fail open.", "  codex|claude  Supported client."),
			example: "  agentdeck shell env codex\n  agentdeck shell env claude",
		},
		"shell setup": {
			short:   "Install project attribution shell integration",
			long:    argumentHelp("Configure project attribution wrappers persistently. With no shell selection, every shell in use is covered by default.", "  bash|fish|zsh  Optional shell; equivalent to --shell."),
			example: "  agentdeck shell setup\n  agentdeck shell setup zsh\n  agentdeck shell setup --shell fish",
		},
		"shell status": {
			short:   "Inspect project attribution shell integration",
			long:    argumentHelp("Inspect persistent configuration, current-session activation, and route eligibility. With no shell selection, every shell in use is covered by default.", "  bash|fish|zsh  Optional shell; equivalent to --shell."),
			example: "  agentdeck shell status\n  agentdeck shell status --shell zsh",
		},
		"shell remove": {
			short:   "Remove project attribution shell integration",
			long:    argumentHelp("Remove AgentDeck-owned project attribution blocks. With no shell selection, every configured shell is covered by default.", "  bash|fish|zsh  Optional shell; equivalent to --shell."),
			example: "  agentdeck shell remove\n  agentdeck shell remove fish",
		},
	}
	for path, entry := range entries {
		command, _, err := root.Find(strings.Fields(path))
		if err != nil {
			panic(fmt.Sprintf("help catalog command %q: %v", path, err))
		}
		command.Short = entry.short
		if entry.long != "" {
			command.Long = entry.long
		}
		if entry.example != "" {
			command.Example = entry.example
		}
	}
}

func newVersionCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print build identity",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			return writeBuildIdentity(opts)
		},
	}
}

func newCompletionCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{Use: "completion <bash|fish|zsh>", Short: "Generate shell completion", Args: exactArgs(1), RunE: func(command *cobra.Command, args []string) error {
		switch args[0] {
		case "bash":
			return command.Root().GenBashCompletion(opts.stdout)
		case "fish":
			return command.Root().GenFishCompletion(opts.stdout, true)
		case "zsh":
			return command.Root().GenZshCompletion(opts.stdout)
		default:
			return &inputError{err: fmt.Errorf("unsupported shell %q", args[0])}
		}
	}}
}

type shellTarget struct {
	shell string
	rc    string
}

const shellLifecycleSurfaceOnlyAnnotation = "agentdeck.shell-lifecycle-surface-only"
const humanInteractiveSurfaceOnlyAnnotation = "agentdeck.human-interactive-surface-only"
const internalRuntimeSurfaceOnlyAnnotation = "agentdeck.internal-runtime-surface-only"
const shellSetupDeclinedSetting = "shell.setup.declined"

func newShellCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{
		Use:   "shell",
		Short: "Manage project attribution shell integration",
		Long: "Set up, inspect, or remove project attribution shell integration. " +
			"Setup, status, and remove cover every shell in use by default.",
		Args: exactArgs(0),
	}
	command.AddCommand(
		newShellLifecycleCommand(opts, "setup"),
		newShellLifecycleCommand(opts, "status"),
		newShellLifecycleCommand(opts, "remove"),
		&cobra.Command{
			Use:  "env <codex|claude>",
			Args: exactArgs(1),
			RunE: func(command *cobra.Command, args []string) error {
				return writeProjectEnvironment(command.Context(), opts, provider.Client(args[0]))
			},
		},
	)
	return command
}

func newShellLifecycleCommand(opts *commandOptions, operation string) *cobra.Command {
	var shellFlag string
	var rc string
	var target shellTarget
	command := &cobra.Command{
		Use:         operation + " [bash|fish|zsh]",
		Args:        rangeArgs(0, 1),
		Annotations: map[string]string{shellLifecycleSurfaceOnlyAnnotation: "true"},
		PreRunE: func(_ *cobra.Command, args []string) error {
			resolved, err := resolveShellTarget(args, shellFlag, rc)
			if err != nil {
				return err
			}
			if opts.format != "text" && opts.format != "json" {
				return &inputError{err: fmt.Errorf("shell %s supports only text or json format", operation)}
			}
			target = resolved
			return err
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return runShellLifecycle(command.Context(), opts, operation, target)
		},
	}
	command.Flags().StringVar(&shellFlag, "shell", "", "Restrict the operation to one shell")
	command.Flags().StringVar(&rc, "rc", "", "Use a non-default startup file for one shell")
	return command
}

func runShellLifecycle(ctx context.Context, opts *commandOptions, operation string, target shellTarget) error {
	home, err := userHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	shellStateRoot := opts.shellStateRoot()
	invocation := shellconfig.Invocation{}
	needsInvocation := ((operation == "setup" || operation == "status") && target.shell == "") ||
		(target.shell == string(shellconfig.ShellBash) && target.rc == "")
	shouldDetectInvocation := operation == "status" || needsInvocation
	if shouldDetectInvocation {
		detected, detectErr := detectInvokingShell()
		if detectErr != nil {
			if needsInvocation {
				return detectErr
			}
		} else {
			invocation = detected
		}
	}
	manager := newShellConfigManager(shellconfig.Environment{
		Home:          home,
		ZDOTDir:       os.Getenv("ZDOTDIR"),
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		StateRoot:     shellStateRoot,
		Invocation:    invocation,
	})
	request := shellconfig.Request{Shell: shellconfig.Shell(target.shell), RC: target.rc}
	var summary shellconfig.Summary
	switch operation {
	case "setup":
		if err := setShellSetupDeclined(ctx, opts, false); err != nil {
			return err
		}
		summary, err = manager.Setup(request)
	case "status":
		return runShellStatus(ctx, opts, manager, request, invocation, target)
	case "remove":
		if err := setShellSetupDeclined(ctx, opts, true); err != nil {
			return err
		}
		summary, err = manager.Remove(request)
	default:
		return fmt.Errorf("shell %s is not available in this build", operation)
	}
	if err != nil {
		return err
	}
	if err := writeShellLifecycleSummary(opts, operation, summary); err != nil {
		return err
	}
	if summary.HasFailures() {
		return fmt.Errorf("shell %s failed for one or more startup files", operation)
	}
	return nil
}

func setShellSetupDeclined(ctx context.Context, opts *commandOptions, declined bool) error {
	stateDir, err := opts.stateRoot()
	if err != nil {
		return err
	}
	if stored, err := shellSetupDeclined(ctx, stateDir); err != nil || stored == declined {
		return err
	}
	database, _, err := opts.openStore(ctx)
	if err != nil {
		return err
	}
	var preferenceErr error
	if declined {
		preferenceErr = database.SetSetting(ctx, shellSetupDeclinedSetting, "1")
	} else {
		preferenceErr = database.DeleteSetting(ctx, shellSetupDeclinedSetting)
	}
	return errors.Join(preferenceErr, database.Close())
}

func shellSetupDeclined(ctx context.Context, stateDir string) (bool, error) {
	if stateDatabaseAbsent(stateDir, coreDatabaseName) {
		return false, nil
	}
	database, err := store.OpenReadOnly(ctx, stateDir)
	if err != nil {
		return false, err
	}
	defer database.Close()
	_, declined, err := database.Setting(ctx, shellSetupDeclinedSetting)
	return declined, err
}

type shellEligibilityStatus struct {
	Client provider.Client                  `json:"client"`
	Reason provider.ProjectRouteEligibility `json:"reason"`
	Error  string                           `json:"error,omitempty"`
}

type shellGateStatus struct {
	Required   bool   `json:"required"`
	Present    bool   `json:"present"`
	Consistent bool   `json:"consistent"`
	Error      string `json:"error,omitempty"`
}

type shellStatusOutput struct {
	Shells      []shellconfig.StatusResult `json:"shells"`
	Eligibility []shellEligibilityStatus   `json:"eligibility"`
	Gate        shellGateStatus            `json:"negative_gate"`
}

func runShellStatus(
	ctx context.Context,
	opts *commandOptions,
	manager *shellconfig.Manager,
	request shellconfig.Request,
	invocation shellconfig.Invocation,
	target shellTarget,
) error {
	markers := map[shellconfig.Shell]string{}
	for _, shell := range []shellconfig.Shell{
		shellconfig.ShellBash,
		shellconfig.ShellFish,
		shellconfig.ShellZsh,
	} {
		markers[shell] = os.Getenv(shellconfig.ActivationMarkerName(shell))
	}
	status, err := manager.Status(request, markers, parentProcessID())
	if err != nil {
		return err
	}
	output := shellStatusOutput{
		Shells:      status.Results,
		Eligibility: shellEligibility(ctx, opts),
		Gate:        shellAttributionGate(ctx, opts),
	}
	if opts.format == "json" {
		return writeResult(opts.stdout, opts.format, "shell.status", output)
	}
	return writeShellStatusText(opts, output, invocation, target)
}

func shellAttributionGate(ctx context.Context, opts *commandOptions) shellGateStatus {
	stateDir, err := opts.stateRoot()
	if err != nil {
		return shellGateStatus{Error: err.Error()}
	}
	database, err := store.OpenReadOnly(ctx, stateDir)
	if err != nil {
		return shellGateStatus{Error: err.Error()}
	}
	defer database.Close()

	status, err := (provider.Service{
		Store:     database,
		StateRoot: stateDir,
	}).ProjectAttributionGateStatus(ctx)
	result := shellGateStatus{
		Required:   status.Required,
		Present:    status.Present,
		Consistent: status.Consistent,
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}

func shellEligibility(ctx context.Context, opts *commandOptions) []shellEligibilityStatus {
	results := []shellEligibilityStatus{
		{Client: provider.ClientCodex},
		{Client: provider.ClientClaude},
	}
	stateDir, err := opts.stateRoot()
	if err != nil {
		return undeterminedShellEligibility(results, err)
	}
	database, err := store.OpenReadOnly(ctx, stateDir)
	if err != nil {
		return undeterminedShellEligibility(results, err)
	}
	defer database.Close()

	service := provider.Service{Store: database}
	for index := range results {
		reason, eligibilityErr := service.ProjectRouteEligibility(ctx, results[index].Client)
		results[index].Reason = reason
		if eligibilityErr != nil {
			results[index].Error = eligibilityErr.Error()
		}
	}
	return results
}

func undeterminedShellEligibility(results []shellEligibilityStatus, err error) []shellEligibilityStatus {
	for index := range results {
		results[index].Reason = provider.ProjectRouteUndetermined
		results[index].Error = err.Error()
	}
	return results
}

func writeShellStatusText(
	opts *commandOptions,
	status shellStatusOutput,
	invocation shellconfig.Invocation,
	target shellTarget,
) error {
	if opts.quiet {
		for _, result := range status.Shells {
			if result.Error != "" {
				if _, err := fmt.Fprintf(opts.stdout, "%s: %s\n", result.Shell, result.Error); err != nil {
					return err
				}
			}
		}
		for _, eligibility := range status.Eligibility {
			if eligibility.Error != "" {
				if _, err := fmt.Fprintf(opts.stdout, "%s: %s\n", eligibility.Client, eligibility.Error); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, result := range status.Shells {
		activation := string(result.Activation)
		if result.Activation == shellconfig.ActivationInherited {
			activation = "inactive (marker inherited from an ancestor shell)"
		}
		if _, err := fmt.Fprintf(
			opts.stdout,
			"%s  %s  %s  session: %s",
			result.Shell,
			result.Path,
			result.Configuration,
			activation,
		); err != nil {
			return err
		}
		if result.Error != "" {
			if _, err := fmt.Fprintf(opts.stdout, " (%s)", result.Error); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(opts.stdout); err != nil {
			return err
		}
	}

	if _, err := fmt.Fprint(opts.stdout, "Attribution: "); err != nil {
		return err
	}
	for index, eligibility := range status.Eligibility {
		if index > 0 {
			if _, err := fmt.Fprint(opts.stdout, "; "); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(
			opts.stdout,
			"%s %s",
			eligibility.Client,
			shellEligibilityDescription(eligibility),
		); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(opts.stdout); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(
		opts.stdout,
		"Attribution gate: %s\n",
		shellGateDescription(status.Gate),
	); err != nil {
		return err
	}

	nextShell := shellconfig.Shell(target.shell)
	if nextShell == "" {
		nextShell = invocation.Shell
	}
	for _, result := range status.Shells {
		if result.Shell == nextShell && result.Activation == shellconfig.ActivationActive {
			return nil
		}
	}
	if nextShell == shellconfig.ShellFish {
		_, err := fmt.Fprintln(opts.stdout, "Next action: agentdeck shell-init fish | source")
		return err
	}
	if nextShell == shellconfig.ShellBash || nextShell == shellconfig.ShellZsh {
		_, err := fmt.Fprintf(opts.stdout, "Next action: eval \"$(agentdeck shell-init %s)\"\n", nextShell)
		return err
	}
	return nil
}

func shellGateDescription(status shellGateStatus) string {
	if status.Error != "" {
		return "undetermined (" + status.Error + ")"
	}
	if status.Consistent {
		if status.Present {
			return "ready"
		}
		return "not required"
	}
	if status.Required {
		return "missing (eligible route exists; rerun the intended provider use command)"
	}
	return "stale (no eligible route remains; rerun the intended provider use command)"
}

func shellEligibilityDescription(status shellEligibilityStatus) string {
	switch status.Reason {
	case provider.ProjectRouteEligible:
		return "eligible"
	case provider.ProjectRouteNoWrapper:
		return "has no wrapper route"
	case provider.ProjectRouteWrapperNotHeadroom:
		return "wrapper is not declared headroom"
	case provider.ProjectRouteEndpointDrifted:
		return "wrapper endpoint has drifted"
	case provider.ProjectRouteUndetermined:
		if status.Error != "" {
			return "undetermined (" + status.Error + ")"
		}
		return "undetermined"
	default:
		return string(status.Reason)
	}
}

func writeShellLifecycleSummary(opts *commandOptions, operation string, summary shellconfig.Summary) error {
	if opts.format == "json" {
		return writeResult(opts.stdout, opts.format, "shell."+operation, summary)
	}
	deactivationPrinted := map[shellconfig.Shell]bool{}
	for _, result := range summary.Results {
		if opts.quiet && result.Outcome != shellconfig.OutcomeFailed {
			continue
		}
		switch result.Outcome {
		case shellconfig.OutcomeSkipped:
			if _, err := fmt.Fprintf(opts.stdout, "%s: skipped %s (no startup file and not the invoking shell)\n", result.Shell, result.Path); err != nil {
				return err
			}
		case shellconfig.OutcomeFailed:
			if _, err := fmt.Fprintf(opts.stdout, "%s: failed %s: %s\n", result.Shell, result.Path, result.Error); err != nil {
				return err
			}
		default:
			if _, err := fmt.Fprintf(opts.stdout, "%s: %s %s\n", result.Shell, result.Outcome, result.Path); err != nil {
				return err
			}
		}
		if operation == "remove" &&
			(result.Outcome == shellconfig.OutcomeRemoved ||
				result.Outcome == shellconfig.OutcomeAbsent) &&
			!deactivationPrinted[result.Shell] {
			command, ok := shellDeactivationCommand(result.Shell)
			if ok {
				if _, err := fmt.Fprintf(
					opts.stdout,
					"Current session deactivation for %s: %s\n",
					result.Shell,
					command,
				); err != nil {
					return err
				}
				deactivationPrinted[result.Shell] = true
			}
		}
	}
	return nil
}

func shellDeactivationCommand(shell shellconfig.Shell) (string, bool) {
	switch shell {
	case shellconfig.ShellBash:
		return "if declare -F codex >/dev/null; then unset -f codex; fi; " +
			"if declare -F claude >/dev/null; then unset -f claude; fi", true
	case shellconfig.ShellFish:
		return "if functions -q codex; functions --erase codex; end; " +
			"if functions -q claude; functions --erase claude; end", true
	case shellconfig.ShellZsh:
		return "if (( $+functions[codex] )); then unfunction codex; fi; " +
			"if (( $+functions[claude] )); then unfunction claude; fi", true
	default:
		return "", false
	}
}

func resolveShellTarget(args []string, shellFlag, rc string) (shellTarget, error) {
	if len(args) > 1 {
		return shellTarget{}, &inputError{err: fmt.Errorf("accepts between 0 and 1 arg(s), received %d", len(args))}
	}
	if len(args) == 1 && shellFlag != "" {
		return shellTarget{}, &inputError{err: fmt.Errorf("specify a shell either positionally or with --shell, not both")}
	}
	shell := shellFlag
	if len(args) == 1 {
		shell = args[0]
	}
	if shell != "" && shell != "bash" && shell != "fish" && shell != "zsh" {
		return shellTarget{}, &inputError{err: fmt.Errorf("unsupported shell %q", shell)}
	}
	if rc != "" && shell == "" {
		return shellTarget{}, &inputError{err: fmt.Errorf("--rc requires exactly one shell, specified positionally or with --shell")}
	}
	return shellTarget{shell: shell, rc: rc}, nil
}

func requireTextFormat(opts *commandOptions, command string) error {
	if opts.format != "text" {
		return &inputError{err: fmt.Errorf("%s requires text format", command)}
	}
	return nil
}

func newShellInitCommand(opts *commandOptions) *cobra.Command {
	var projectEnvironment string
	command := &cobra.Command{
		Use:    "shell-init <bash|fish|zsh>",
		Short:  "Print shell wrapper functions to stdout; does not install or activate them",
		Hidden: true,
		Args: func(command *cobra.Command, args []string) error {
			// The hidden resolver is shell-independent; only public script
			// generation takes a shell positional argument.
			if projectEnvironment != "" {
				return exactArgs(0)(command, args)
			}
			return exactArgs(1)(command, args)
		},
		RunE: func(command *cobra.Command, args []string) error {
			if projectEnvironment != "" {
				return writeProjectEnvironment(command.Context(), opts, provider.Client(projectEnvironment))
			}
			shell := args[0]
			if shell != "bash" && shell != "fish" && shell != "zsh" {
				return &inputError{err: fmt.Errorf("unsupported shell %q", shell)}
			}
			if err := requireTextFormat(opts, "shell-init"); err != nil {
				return err
			}
			stateDir, err := opts.stateRoot()
			if err != nil {
				return err
			}
			_, err = io.WriteString(
				opts.stdout,
				shellInitScript(
					shell,
					opts.shellStateRoot(),
					provider.ProjectAttributionGatePath(stateDir),
				),
			)
			return err
		},
	}
	command.Flags().StringVar(&projectEnvironment, "project-environment", "", "Resolve one client's project environment")
	_ = command.Flags().MarkHidden("project-environment")
	return command
}

func writeProjectEnvironment(ctx context.Context, opts *commandOptions, client provider.Client) error {
	if client != provider.ClientCodex && client != provider.ClientClaude {
		return &inputError{err: fmt.Errorf("unsupported client %q", client)}
	}
	if err := requireTextFormat(opts, "shell project environment resolver"); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	stateDir, err := opts.stateRoot()
	if err != nil {
		return nil
	}
	database, err := store.OpenReadOnly(ctx, stateDir)
	if err != nil {
		return nil
	}
	defer database.Close()
	service := provider.Service{Store: database}
	environment, changed := service.RunProjectEnvironment(ctx, client, cwd, os.Environ())
	if !changed {
		return nil
	}
	name := provider.HeadroomProjectEnvironment
	if client == provider.ClientClaude {
		name = provider.ClaudeCustomHeadersEnvironment
	}
	value, found := environmentVariableValue(environment, name)
	if !found {
		return nil
	}
	_, err = io.WriteString(opts.stdout, value)
	return err
}

func environmentVariableValue(environment []string, name string) (string, bool) {
	prefix := name + "="
	for i := len(environment) - 1; i >= 0; i-- {
		if strings.HasPrefix(environment[i], prefix) {
			return strings.TrimPrefix(environment[i], prefix), true
		}
	}
	return "", false
}

func shellInitScript(shell, stateRoot, gatePath string) string {
	marker := shellconfig.ActivationMarkerName(shellconfig.Shell(shell))
	quotedGatePath := shellQuote(gatePath)
	agentdeck := "command agentdeck"
	if stateRoot != "" {
		agentdeck += " --state-dir " + shellQuote(stateRoot)
	}
	if shell == "fish" {
		return fmt.Sprintf(`# Generated by agentdeck shell-init fish.
# Requires fish 3.4 or newer.
set -gx %s $fish_pid
function codex
    set -l _agentdeck_project_value
    set -l _agentdeck_project_status 1
    if type -q agentdeck; and test -f %s
        set _agentdeck_project_value "$(%s shell-init --project-environment codex 2>/dev/null)"
        set _agentdeck_project_status $status
    end
    if test $_agentdeck_project_status -eq 0; and test -n "$_agentdeck_project_value"
        env HEADROOM_PROJECT="$_agentdeck_project_value" codex $argv
    else
        command codex $argv
    end
end

function claude
    set -l _agentdeck_project_value
    set -l _agentdeck_project_status 1
    if type -q agentdeck; and test -f %s
        set _agentdeck_project_value "$(%s shell-init --project-environment claude 2>/dev/null)"
        set _agentdeck_project_status $status
    end
    if test $_agentdeck_project_status -eq 0; and test -n "$_agentdeck_project_value"
        env ANTHROPIC_CUSTOM_HEADERS="$_agentdeck_project_value" claude $argv
    else
        command claude $argv
    end
end
`, marker, quotedGatePath, agentdeck, quotedGatePath, agentdeck)
	}
	return fmt.Sprintf(`# Generated by agentdeck shell-init %s.
export %s="$$"
codex() {
    local _agentdeck_project_value
    if command -v agentdeck >/dev/null 2>&1 && [ -f %s ] && _agentdeck_project_value="$(%s shell-init --project-environment codex 2>/dev/null)" && [ -n "$_agentdeck_project_value" ]; then
        HEADROOM_PROJECT="$_agentdeck_project_value" command codex "$@"
    else
        command codex "$@"
    fi
}

claude() {
    local _agentdeck_project_value
    if command -v agentdeck >/dev/null 2>&1 && [ -f %s ] && _agentdeck_project_value="$(%s shell-init --project-environment claude 2>/dev/null)" && [ -n "$_agentdeck_project_value" ]; then
        ANTHROPIC_CUSTOM_HEADERS="$_agentdeck_project_value" command claude "$@"
    else
        command claude "$@"
    fi
}
`, shell, marker, quotedGatePath, agentdeck, quotedGatePath, agentdeck)
}

func writeBuildIdentity(opts *commandOptions) error {
	identity := buildinfo.Current()
	if opts.format == "json" {
		return writeResult(opts.stdout, opts.format, "version", identity)
	}
	_, err := fmt.Fprintf(opts.stdout, "Release Version: %s\nGit Commit Hash: %s\nGit Branch: %s\nGo Version: %s\nUTC Build Time: %s\n", identity.Version, identity.Commit, identity.Branch, identity.GoVersion, identity.BuildTime)
	return err
}

func wrapArgumentValidators(command *cobra.Command) {
	if command.Args != nil {
		validate := command.Args
		command.Args = func(cmd *cobra.Command, args []string) error {
			err := validate(cmd, args)
			if err != nil && !isInputError(err) {
				return &inputError{err: err}
			}
			return err
		}
	}
	for _, child := range command.Commands() {
		wrapArgumentValidators(child)
	}
}

// upgradedStateRoot is the root for a command that is about to write: its input
// has been accepted, and it holds no database or lock yet. An older pair is
// upgraded first, with the ownership session this command took in stateRoot
// ended for that time. Commands that only read, or that write nothing after
// all, use stateRoot instead and leave older state as it is.
func (o *commandOptions) upgradedStateRoot(ctx context.Context) (string, error) {
	return o.upgradeState(ctx, store.StateMigrationPending)
}

// scanStateRoot keeps the command's ownership session and physical-root
// checks while giving only a scan-triggered upgrade the scanner's lock order.
func (o *commandOptions) scanStateRoot(ctx context.Context) (string, error) {
	return o.upgradedStateRoot(scanruntime.WithScanMigration(ctx))
}

func (o *commandOptions) upgradeState(ctx context.Context, migrationPending func(context.Context, string) (bool, error)) (string, error) {
	root, err := o.stateRoot()
	if err != nil {
		return "", err
	}
	pending, err := migrationPending(ctx, root)
	if err != nil || !pending {
		return root, err
	}
	if err := installation.FinishStateMigration(ctx, root, o.ownershipPredates); err != nil {
		return "", err
	}
	o.stateRootResolved = false
	resolved, err := o.stateRoot()
	if err != nil {
		return "", err
	}
	if resolved != root {
		return "", installation.ErrStateMoved
	}
	if pending, err = store.StateMigrationPending(ctx, root); err == nil && pending {
		err = store.ErrMigrationRequired
	}
	return root, err
}

// checkStored runs the part of a write's validation that needs stored rows
// while the state still has its older version, so that a refused request
// upgrades nothing. On current state the write itself does the same checks. A
// question the older layout cannot answer is left to the write.
func (o *commandOptions) checkStored(ctx context.Context, check func(*store.Store) error) error {
	root, err := o.stateRoot()
	if err != nil {
		return err
	}
	pending, err := store.StateMigrationPending(ctx, root)
	if err != nil || !pending || stateDatabaseAbsent(root, coreDatabaseName) {
		return err
	}
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		return err
	}
	defer core.Close()
	err = check(core)
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return nil
	}
	return err
}

func (o *commandOptions) stateRoot() (string, error) {
	if err := o.validateFormat(); err != nil {
		return "", err
	}
	if o.stateRootResolved {
		return o.resolvedStateRoot, o.stateRootError
	}
	o.stateRootResolved = true
	o.ownershipPredates = platform.StateOwnershipHeld()
	if o.stateDir != "" {
		o.resolvedStateRoot, o.stateRootError = installation.StateRoot(o.stateDir)
	} else {
		home, err := userHomeDir()
		if err != nil {
			o.stateRootError = err
		} else {
			o.resolvedStateRoot, o.stateRootError = installation.StateRootWithHome("", home)
		}
	}
	return o.resolvedStateRoot, o.stateRootError
}

func requestScanRound(ctx context.Context, opts *commandOptions, scope scanruntime.Scope) (scanruntime.Result, error) {
	return requestScanRoundWithProgress(ctx, opts, scope, nil)
}

func requestScanRoundWithProgress(ctx context.Context, opts *commandOptions, scope scanruntime.Scope, onProgress func(scanruntime.Progress)) (scanruntime.Result, error) {
	stateRoot, err := opts.scanStateRoot(ctx)
	if err != nil {
		return scanruntime.Result{}, err
	}
	home, err := userHomeDir()
	if err != nil {
		return scanruntime.Result{}, err
	}
	client := scanruntime.Client{
		StateRoot:  stateRoot,
		Home:       home,
		Executable: scanRuntimeExecutable(),
		ForceLocal: scanRuntimeForceLocal(),
		Now:        commandNow,
		Refresh:    opts.explicitScan,
	}
	var result scanruntime.Result
	if onProgress != nil {
		result, err = client.RequestWithProgress(ctx, scope, onProgress)
	} else {
		result, err = client.Request(ctx, scope)
	}
	return result, err
}

func scanRuntimeLocalTestMode() bool {
	name := filepath.Base(os.Args[0])
	return strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe")
}

func runUsageScanRound(ctx context.Context, opts *commandOptions, progress usage.ScanProgressReporter, issues ...*[]ingest.SourceIssue) (map[string]int, error) {
	if progress != nil {
		progress.Start()
		progress.Update(usage.ScanProgress{})
		defer progress.Stop()
	}
	result, err := requestScanRoundWithProgress(ctx, opts, scanruntime.ScopeUsage, func(value scanruntime.Progress) {
		if progress != nil {
			total := 0
			if value.Usage.Total != nil {
				total = *value.Usage.Total
			}
			progress.Update(usage.ScanProgress{Processed: value.Usage.Committed, Skipped: value.Usage.Skipped, Total: total})
		}
	})
	if err != nil {
		return nil, err
	}
	if err = result.ErrorFor(scanruntime.ScopeUsage); err != nil {
		return nil, err
	}
	if len(issues) != 0 {
		*issues[0] = result.Usage.Issues
	} else if len(result.Usage.Issues) != 0 {
		return result.Usage.Changes, errors.New("usage scan incomplete")
	}
	return result.Usage.Changes, nil
}

// sourceIssueWarnings lists the sources a partial scan could not read.
func sourceIssueWarnings(groups ...[]ingest.SourceIssue) []string {
	var warnings []string
	for _, issue := range slices.Concat(groups...) {
		if warning := issue.Category + " " + issue.String(); !slices.Contains(warnings, warning) {
			warnings = append(warnings, warning)
		}
	}
	return warnings
}

func runSessionScanRound(ctx context.Context, opts *commandOptions, progress session.ScanProgressReporter) (session.ScanResult, []ingest.SourceIssue, error) {
	if progress != nil {
		progress.Start()
		progress.Update(session.ScanProgress{})
		defer progress.Stop()
	}
	result, err := requestScanRoundWithProgress(ctx, opts, scanruntime.ScopeSession, func(value scanruntime.Progress) {
		if progress != nil {
			total := 0
			if value.Session.Total != nil {
				total = *value.Session.Total
			}
			progress.Update(session.ScanProgress{Processed: value.Session.Committed, Total: total, Skipped: value.Session.Skipped})
		}
	})
	if err != nil {
		return session.ScanResult{}, nil, err
	}
	if err = result.ErrorFor(scanruntime.ScopeSession); err != nil {
		return session.ScanResult{}, nil, err
	}
	return result.Session.Scan, result.Session.Issues, nil
}

func sessionCheckpointFingerprint(ctx context.Context, sessions *store.Store, home string) (string, error) {
	fingerprint, err := sessionInventoryFingerprint(home)
	if err != nil {
		return "", err
	}
	return sessionCheckpointFingerprintFromRaw(ctx, sessions, fingerprint)
}

func sessionCheckpointFingerprintFromRaw(ctx context.Context, sessions *store.Store, fingerprint string) (string, error) {
	epoch, err := sessions.SessionIndexEpoch(ctx)
	if err != nil {
		return "", err
	}
	after, err := sessions.SessionIndexEpoch(ctx)
	if err != nil {
		return "", err
	}
	if after != epoch {
		return "", errors.New("session index changed while recording checkpoint")
	}
	return sessionorigin.WatchFingerprint(epoch, fingerprint), nil
}

var discoverSessionInventory = ingest.Discover

func sessionInventoryFingerprint(home string) (string, error) {
	sources, err := discoverSessionInventory(home)
	if err != nil {
		return "", err
	}
	return session.InventoryFingerprint(home, sources), nil
}

func sessionWatchFingerprint(ctx context.Context, stateRoot, home string) (string, error) {
	fingerprint, err := sessionInventoryFingerprint(home)
	if err != nil {
		return "", err
	}
	return sessionWatchFingerprintFromRaw(ctx, stateRoot, fingerprint)
}

func persistedSessionWatchFingerprint(ctx context.Context, stateRoot string) (string, error) {
	core, err := store.OpenReadOnly(ctx, stateRoot)
	if err != nil {
		return "", err
	}
	defer core.Close()
	fingerprint, found, err := storedWatchFingerprint(ctx, core, "session")
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("session scan checkpoint is missing")
	}
	return fingerprint, nil
}

func sessionWatchFingerprintFromRaw(ctx context.Context, stateRoot, fingerprint string) (string, error) {
	if _, err := os.Stat(filepath.Join(stateRoot, "sessions.sqlite3")); errors.Is(err, os.ErrNotExist) {
		return "v1:0:" + fingerprint, nil
	} else if err != nil {
		return "", err
	}
	sessions, err := store.OpenSessionsReadOnly(ctx, stateRoot)
	if err != nil {
		return "", err
	}
	defer sessions.Close()
	checkpoint, err := sessionCheckpointFingerprintFromRaw(ctx, sessions, fingerprint)
	if errors.Is(err, store.ErrSessionIndexGenerationMissing) {
		return "v1:0:" + fingerprint, nil
	}
	return checkpoint, err
}

func parseScanScope(value string) (scanruntime.Scope, error) {
	if value == "" || value == string(scanruntime.ScopeBoth) {
		return scanruntime.ScopeBoth, nil
	}
	scope := scanruntime.Scope(value)
	if scope != scanruntime.ScopeUsage && scope != scanruntime.ScopeSession {
		return "", &inputError{err: fmt.Errorf("invalid scan scope %q", value)}
	}
	return scope, nil
}

func newScanCommand(opts *commandOptions) *cobra.Command {
	var scopeValue string
	command := &cobra.Command{
		Use:   "scan",
		Short: "Run one shared usage and session scan round",
		Args:  exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			scope, err := parseScanScope(scopeValue)
			if err != nil {
				return err
			}
			opts.explicitScan = true
			progress := newScanProgress(opts.stderr, opts.quiet || opts.format == "ndjson", scope)
			var streamErr error
			result, err := requestScanRoundWithProgress(command.Context(), opts, scope, func(value scanruntime.Progress) {
				if opts.format == "ndjson" {
					if streamErr == nil {
						streamErr = writeScanEvent(opts.stdout, "progress", scope, value, false)
					}
					return
				}
				progress.Update(value)
			})
			progress.Stop()
			if err != nil {
				return err
			}
			if streamErr != nil {
				return streamErr
			}
			resultErr := result.ErrorFor(scope)
			var usageIssues, sessionIssues []ingest.SourceIssue
			if scope != scanruntime.ScopeSession {
				usageIssues = result.Usage.Issues
			}
			if scope != scanruntime.ScopeUsage {
				sessionIssues = result.Session.Issues
			}
			if err = writeScanResult(opts.stdout, opts.format, scope, result, resultErr != nil, sourceIssueWarnings(usageIssues, sessionIssues)); err != nil {
				return err
			}
			return resultErr
		},
	}
	command.Flags().StringVar(&scopeValue, "scope", "", "Wait for usage or session; omit to wait for both")
	return command
}

type scanCommandData struct {
	Scope   scanruntime.Scope         `json:"scope"`
	Usage   scanruntime.UsageResult   `json:"usage"`
	Session scanruntime.SessionResult `json:"session"`
}

type scanEventEnvelope struct {
	SchemaVersion int               `json:"schema_version"`
	Command       string            `json:"command"`
	GeneratedAt   time.Time         `json:"generated_at"`
	Type          string            `json:"type"`
	Scope         scanruntime.Scope `json:"scope"`
	Data          any               `json:"data"`
	Partial       bool              `json:"partial"`
}

func writeScanEvent(w io.Writer, eventType string, scope scanruntime.Scope, data any, partial bool) error {
	return json.NewEncoder(w).Encode(scanEventEnvelope{SchemaVersion: 1, Command: "scan", GeneratedAt: time.Now().UTC(), Type: eventType, Scope: scope, Data: data, Partial: partial})
}

func writeScanResult(w io.Writer, format string, scope scanruntime.Scope, result scanruntime.Result, failed bool, warnings []string) error {
	data := scanCommandData{Scope: scope, Usage: result.Usage, Session: result.Session}
	partial := failed || len(warnings) != 0
	switch format {
	case "json":
		envelope := output.New("scan", data, time.Now())
		envelope.Partial = partial
		envelope.Warnings = append(envelope.Warnings, warnings...)
		return json.NewEncoder(w).Encode(envelope)
	case "ndjson":
		return writeScanEvent(w, "result", scope, data, partial)
	case "text":
		label := "usage and sessions"
		if scope == scanruntime.ScopeUsage {
			label = "usage"
		} else if scope == scanruntime.ScopeSession {
			label = "session"
		}
		if failed {
			failed := make([]string, 0, 2)
			if scope != scanruntime.ScopeSession && result.Usage.State != "completed" {
				failed = append(failed, "usage")
			}
			if scope != scanruntime.ScopeUsage && result.Session.State != "completed" {
				failed = append(failed, "sessions")
			}
			if len(failed) > 0 {
				label = strings.Join(failed, " and ")
			}
			if _, err := fmt.Fprintf(w, "Scan incomplete: %s failed.\n", label); err != nil {
				return err
			}
			return renderSourceWarnings(w, "scan", warnings)
		}
		if partial {
			if _, err := fmt.Fprintf(w, "Scan partial: %s. Some sources could not be read.\n", label); err != nil {
				return err
			}
			return renderSourceWarnings(w, "scan", warnings)
		}
		_, err := fmt.Fprintf(w, "Scan complete: %s.\n", label)
		return err
	default:
		return &inputError{err: fmt.Errorf("invalid format %q", format)}
	}
}

func renderSourceWarnings(w io.Writer, command string, warnings []string) error {
	if len(warnings) == 0 {
		return nil
	}
	if _, err := fmt.Fprintf(w, "warnings: %s\n", textList(warnings)); err != nil {
		return err
	}
	if slices.ContainsFunc(warnings, func(warning string) bool {
		return strings.HasSuffix(warning, ": "+ingest.ReasonSourceProofUnverifiable)
	}) {
		if command == "session.rebuild" {
			_, err := fmt.Fprintln(w, "AgentDeck could not verify the database connection. The session index was preserved. Retry session rebuild.")
			return err
		}
		_, err := fmt.Fprintln(w, "AgentDeck could not verify the database connection. Affected Antigravity sources were skipped this scan and will be retried automatically.")
		return err
	}
	return nil
}

func newScanWorkerCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:         "scan-worker",
		Short:       "Run the internal shared scan worker",
		Hidden:      true,
		Annotations: map[string]string{internalRuntimeSurfaceOnlyAnnotation: "true"},
		Args:        exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			stateRoot, err := opts.scanStateRoot(command.Context())
			if err != nil {
				return err
			}
			return scanruntime.Serve(command.Context(), stateRoot)
		},
	}
}

func (o *commandOptions) shellStateRoot() string {
	// An omitted override stays omitted in generated shell commands, so the
	// invoked installation selects its own default. Explicit paths were guarded
	// by the common pre-run and must use the same physical spelling.
	if o.stateDir == "" {
		return ""
	}
	root, _ := o.stateRoot()
	return root
}

// settleStored is checkStored for a request that may need no write at all.
// settled reports that check has answered it, so nothing is upgraded for it.
func (o *commandOptions) settleStored(ctx context.Context, check func(*store.Store) (bool, error)) (settled bool, err error) {
	err = o.checkStored(ctx, func(core *store.Store) error {
		done, err := check(core)
		settled = done && err == nil
		return err
	})
	return settled, err
}

func (o *commandOptions) storedService(core *store.Store) provider.Service {
	return provider.Service{Store: core, Vault: newCredentialVault(o.resolvedStateRoot), StateRoot: o.resolvedStateRoot}
}

func (o *commandOptions) validateFormat() error {
	if o.format != "text" && o.format != "json" && o.format != "ndjson" {
		return &inputError{err: fmt.Errorf("invalid format %q", o.format)}
	}
	return nil
}

type storeOpener func(context.Context) (*store.Store, string, error)

// openStore opens the core for a write; see upgradedStateRoot.
func (o *commandOptions) openStore(ctx context.Context) (*store.Store, string, error) {
	stateDir, err := o.upgradedStateRoot(ctx)
	if err != nil {
		return nil, stateDir, err
	}
	database, err := store.Open(ctx, stateDir)
	return database, stateDir, err
}

// openQueryStore opens the core for a command that only reads. An older core
// is read as it is. Without one, an empty core is created as ever. That is a
// write, which upgrades an older session index that is there alone.
func (o *commandOptions) openQueryStore(ctx context.Context) (*store.Store, string, error) {
	stateDir, err := o.stateRoot()
	if err != nil {
		return nil, "", err
	}
	if stateDatabaseAbsent(stateDir, coreDatabaseName) {
		return o.openStore(ctx)
	}
	open := store.Open
	if o.readsOlderState, err = store.CoreIsOlder(ctx, stateDir); err != nil {
		return nil, stateDir, err
	}
	if o.readsOlderState {
		open = store.OpenReadOnly
	}
	database, err := open(ctx, stateDir)
	return database, stateDir, err
}

// olderStateError explains a query that an older layout cannot answer.
func (o *commandOptions) olderStateError(err error) error {
	var sqliteErr *sqlite.Error
	if o.readsOlderState && errors.As(err, &sqliteErr) {
		return fmt.Errorf("%w: %w", store.ErrMigrationRequired, err)
	}
	return err
}

func newProviderCommand(opts *commandOptions) *cobra.Command {
	providerCmd := &cobra.Command{Use: "provider", Short: "Manage providers"}
	withService := func(open storeOpener, run func(context.Context, provider.Service, []string) (any, error)) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			database, stateDir, err := open(cmd.Context())
			if err != nil {
				return err
			}
			defer database.Close()
			data, err := run(cmd.Context(), provider.Service{Store: database, Vault: newCredentialVault(stateDir), StateRoot: stateDir}, args)
			if err != nil {
				return opts.olderStateError(err)
			}
			return writeResult(opts.stdout, opts.format, commandOutputName(cmd), data, opts.quiet)
		}
	}
	var configPath, useClient, useCredential string
	var useVia, noShellSetup bool
	resolveUse := func(ctx context.Context, s provider.Service, name string) (provider.Client, error) {
		client := provider.Client(useClient)
		if client != "" && client != provider.ClientCodex && client != provider.ClientClaude {
			return "", fmt.Errorf("%w: client", provider.ErrInvalidProvider)
		}
		if name == provider.OfficialProviderName {
			if useCredential != "" {
				return "", &inputError{err: fmt.Errorf("official does not accept credentials")}
			}
			return cmp.Or(client, provider.ClientCodex), nil
		}
		result, err := s.Show(ctx, name)
		if err != nil {
			return "", err
		}
		clients := map[string]bool{}
		for _, mapping := range result.Definition.Clients {
			clients[mapping.Client] = true
		}
		if client != "" {
			return client, nil
		}
		if len(clients) != 1 {
			return "", &inputError{err: fmt.Errorf("--client is required when provider supports multiple clients")}
		}
		for value := range clients {
			client = provider.Client(value)
		}
		return client, nil
	}
	use := &cobra.Command{Use: "use <name>", Args: cobra.ExactArgs(1), RunE: checked(opts, func(ctx context.Context, core *store.Store, args []string) error {
		service := opts.storedService(core)
		client, err := resolveUse(ctx, service, args[0])
		if err == nil && configPath == "" {
			service.Home, err = userHomeDir()
		}
		if err != nil {
			return err
		}
		return service.CheckUse(ctx, args[0], client, useCredential, configPath, useVia)
	}, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		client, err := resolveUse(ctx, s, args[0])
		if err != nil {
			return nil, err
		}
		if configPath == "" {
			home, err := userHomeDir()
			if err != nil {
				return nil, err
			}
			s.Home = home
		}
		previousEligibility, _ := s.ProjectRouteEligibility(ctx, client)
		if err := s.UseCredential(ctx, args[0], client, useCredential, configPath, "", useVia); err != nil {
			return nil, err
		}
		reportEffectiveRoute(ctx, s, opts, client)
		reportSwitchAdvisories(ctx, s, opts, client, args[0], configPath)
		configured := maybeSetupShellIntegration(ctx, opts, s, useVia, noShellSetup)
		if !configured {
			reportRouteChangeAttributionGuidance(ctx, opts, s, client, previousEligibility)
		}
		return withTextResource(nil, args[0]), nil
	}))}
	use.Flags().StringVar(&configPath, "config-path", "", "Override the automatically resolved client configuration path")
	use.Flags().StringVar(&useClient, "client", "", "Client to switch: codex or claude")
	use.Flags().StringVar(&useCredential, "credential", "", "Credential shorthand, not the generated reference")
	use.Flags().BoolVar(&useVia, "via", false, "Route this switch through the provider's configured wrapper URL")
	use.Flags().BoolVar(&noShellSetup, "no-shell-setup", false, "Do not configure shell integration for this switch")
	var wrapperURL, wrapperKind string
	var clearWrapper bool
	var setWrapper *cobra.Command
	runSetWrapper := func(ctx context.Context, s provider.Service, args []string) (any, error) {
		result, dropped, err := s.SetWrapper(ctx, args[0], wrapperURL, wrapperKind, clearWrapper)
		if err != nil {
			return nil, err
		}
		reportDroppedWrapperKind(opts, dropped)
		if result.Definition.WrapperKind == provider.WrapperKindHeadroom {
			reportProjectAttributionGuidance(opts, provider.ProjectAttributionAdvisory)
		}
		return withTextResource(result.Definition, args[0]), nil
	}
	setWrapper = &cobra.Command{Use: "set-wrapper <name>", Args: cobra.ExactArgs(1), RunE: validated(func(*cobra.Command, []string) error {
		urlGiven := setWrapper.Flags().Changed("url")
		if urlGiven == clearWrapper {
			if clearWrapper {
				return &inputError{err: fmt.Errorf("--url and --clear are mutually exclusive")}
			}
			return &inputError{err: fmt.Errorf("--url or --clear is required")}
		}
		// --kind describes the URL being stored, so it has nothing to describe
		// while clearing. Rejecting the combination is clearer than silently
		// dropping a flag the user typed.
		if clearWrapper {
			if setWrapper.Flags().Changed("kind") {
				return &inputError{err: fmt.Errorf("--kind cannot be combined with --clear")}
			}
			return nil
		}
		if _, err := provider.NormalizeWrapperURL(wrapperURL); err != nil {
			return err
		}
		_, err := provider.NormalizeWrapperKind(wrapperKind)
		return err
	}, checked(opts, storedProvider, settled(opts, tryStored(opts, runSetWrapper), withService(opts.openStore, runSetWrapper))))}
	setWrapper.Flags().StringVar(&wrapperURL, "url", "", "Wrapper base URL; a final /v1 is removed like a Codex-bound endpoint")
	setWrapper.Flags().BoolVar(&clearWrapper, "clear", false, "Remove the provider's wrapper URL")
	setWrapper.Flags().StringVar(&wrapperKind, "kind", "", "Protocol the wrapper speaks: plain (default) or headroom")
	var endpoint, clientsValue, multiplierValue, credentialName string
	newProvider := newCredentialRequest{opts: opts}
	add := &cobra.Command{Use: "add <name>", Args: cobra.ExactArgs(1), RunE: validated(func(_ *cobra.Command, args []string) error {
		if err := validateNewCredential(args[0], endpoint, multiplierValue, clientsValue, credentialName); err != nil {
			return err
		}
		return newProvider.set(args[0], endpoint, multiplierValue, clientsValue, credentialName)
	}, settled(opts, func(ctx context.Context, core *store.Store, args []string) (any, bool, error) {
		s := opts.storedService(core)
		plan, err := newProvider.prepare(ctx, s)
		if err != nil || !plan.Noop {
			return nil, false, err
		}
		shown, err := s.Show(ctx, args[0])
		return shown.Definition, true, err
	}, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		plan, err := newProvider.prepare(ctx, s)
		if err != nil {
			return nil, err
		}
		if !plan.Noop {
			if _, err = s.AddProviderWithCredential(ctx, newProvider.definition, newProvider.name, newProvider.value); err != nil {
				return nil, err
			}
		}
		shown, err := s.Show(ctx, args[0])
		return shown.Definition, err
	})))}
	add.Flags().StringVar(&endpoint, "endpoint", "", "Credential base endpoint without userinfo, query, or fragment; Codex-bound final /v1 is normalized")
	add.Flags().StringVar(&clientsValue, "clients", "", "Comma-separated credential client bindings")
	add.Flags().StringVar(&multiplierValue, "multiplier", "1", "Credential cost multiplier")
	add.Flags().StringVar(&credentialName, "credential", "default", "Credential shorthand, not a reference")
	_ = add.MarkFlagRequired("endpoint")
	_ = add.MarkFlagRequired("clients")
	var updateEndpoint, updateClients, updateMultiplier, updateCredential string
	var update *cobra.Command
	runUpdate := func(ctx context.Context, s provider.Service, args []string) (any, error) {
		var ep, mult *string
		var clients []provider.Client
		if update.Flags().Changed("endpoint") {
			ep = &updateEndpoint
		}
		if update.Flags().Changed("multiplier") {
			mult = &updateMultiplier
		}
		if update.Flags().Changed("clients") {
			var err error
			clients, err = parseClients(updateClients)
			if err != nil {
				return nil, err
			}
		}
		if _, err := s.UpdateDefinition(ctx, args[0], updateCredential, ep, clients, mult); err != nil {
			return nil, err
		}
		shown, err := s.Show(ctx, args[0])
		return shown.Definition, err
	}
	update = &cobra.Command{Use: "update <name>", Args: cobra.ExactArgs(1), RunE: validated(func(command *cobra.Command, args []string) error {
		if args[0] == provider.OfficialProviderName {
			return fmt.Errorf("%w: %q is a built-in provider", provider.ErrInvalidProvider, args[0])
		}
		if !command.Flags().Changed("endpoint") && !command.Flags().Changed("multiplier") && !command.Flags().Changed("clients") {
			return &inputError{err: fmt.Errorf("at least one update flag is required")}
		}
		return validateCredentialUpdate(command, updateEndpoint, updateMultiplier, updateClients)
	}, checked(opts, storedProvider, settled(opts, tryStored(opts, runUpdate), withService(opts.openStore, runUpdate))))}
	update.Flags().StringVar(&updateEndpoint, "endpoint", "", "Replacement endpoint without userinfo, query, or fragment")
	update.Flags().StringVar(&updateClients, "clients", "", "Replacement clients")
	update.Flags().StringVar(&updateMultiplier, "multiplier", "", "Replacement multiplier")
	update.Flags().StringVar(&updateCredential, "credential", "", "Credential shorthand, not a reference; inferred when unique")
	remove := &cobra.Command{Use: "remove <name>", Args: cobra.ExactArgs(1), RunE: validated(func(_ *cobra.Command, args []string) error {
		if args[0] == provider.OfficialProviderName {
			return fmt.Errorf("%w: %q is a built-in provider", provider.ErrInvalidProvider, args[0])
		}
		return nil
	}, checked(opts, storedProvider, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		return withTextResource(nil, args[0]), s.RemoveProvider(ctx, args[0])
	})))}
	recoverOperations := func(ctx context.Context, s provider.Service, _ []string) (any, error) { return s.Recover(ctx) }
	providerCmd.AddCommand(
		&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, _ []string) (any, error) { return s.List(ctx) })},
		&cobra.Command{Use: "current", Args: cobra.NoArgs, RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, _ []string) (any, error) { return s.Current(ctx) })},
		&cobra.Command{Use: "status [name]", Args: cobra.MaximumNArgs(1), RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
			values, err := s.Status(ctx)
			if err != nil || len(args) == 0 {
				return values, err
			}
			for _, v := range values {
				if v.Definition.Name == args[0] {
					return v, nil
				}
			}
			return nil, sql.ErrNoRows
		})},
		&cobra.Command{Use: "show <name>", Args: cobra.ExactArgs(1), RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
			return s.Show(ctx, args[0])
		})},
		add, update, remove,
		use, setWrapper,
		&cobra.Command{Use: "recover", Args: cobra.NoArgs, RunE: settled(opts, tryStored(opts, recoverOperations), withService(opts.openStore, recoverOperations))},
	)
	return providerCmd
}

// reportEffectiveRoute prints the route a completed switch actually wrote to
// stderr, because --via and a direct switch are indistinguishable in the
// client file once written. It reads the recorded selection rather than the
// requested flag so the line describes what was written, not what was asked
// for. The line is informational: it never changes the exit status, never
// enters the JSON envelope on stdout, and a read-back failure drops the line
// instead of failing a switch that already succeeded.
func reportEffectiveRoute(ctx context.Context, s provider.Service, opts *commandOptions, client provider.Client) {
	if opts.quiet || opts.stderr == nil {
		return
	}
	selections, err := s.Current(ctx)
	if err != nil {
		return
	}
	for _, selection := range selections {
		if selection.Client != string(client) {
			continue
		}
		route := "direct"
		if selection.ViaWrapper {
			route = "via wrapper"
		}
		if selection.Endpoint == "" {
			_, _ = fmt.Fprintf(opts.stderr, "effective route: %s %s, no endpoint written\n", selection.Client, route)
			return
		}
		_, _ = fmt.Fprintf(opts.stderr, "effective route: %s %s, endpoint %s\n", selection.Client, route, selection.Endpoint)
		return
	}
}

// currentSelectionsForAdvisories is a test seam over provider.Service.Current,
// so a read-back failure after a successful switch can be injected without a
// fault-injecting store.
var currentSelectionsForAdvisories = func(ctx context.Context, s provider.Service) ([]provider.CurrentSelection, error) {
	return s.Current(ctx)
}

// claudeCredentialPresence reports whether the completed selection for client
// carries a credential, and whether that selection was found at all. A
// missing selection is distinguished from "no credential" so the caller can
// tell "known credential-free" from "unknown" and never conflate the two.
func claudeCredentialPresence(selections []provider.CurrentSelection, client provider.Client) (hasCredential, found bool) {
	for _, selection := range selections {
		if selection.Client == string(client) {
			return selection.Credential != "", true
		}
	}
	return false, false
}

// reportSwitchAdvisories prints the informational notes a completed switch
// carries to stderr, under the same rules as the effective-route line: never
// on stdout, never in the JSON envelope, never affecting the exit status, and
// suppressed by --quiet. The credential-presence input selects between
// SwitchAdvisories' two Claude restart texts; AgentDeck has no per-session
// authentication state, so this is a fact about the completed selection, not
// a claim about which running session adopted it.
//
// A Claude switch whose read-back fails or finds no matching selection drops
// the advisory entirely rather than guessing a direction: defaulting to the
// credential-free text would tell the operator the opposite of what a
// credential-writing switch actually did. Codex's advisory does not depend on
// credential presence, so a Codex switch is unaffected by a read-back failure.
func reportSwitchAdvisories(ctx context.Context, s provider.Service, opts *commandOptions, client provider.Client, name, configPath string) {
	if opts.quiet || opts.stderr == nil {
		return
	}
	hasCredential := false
	if client == provider.ClientClaude {
		selections, err := currentSelectionsForAdvisories(ctx, s)
		var found bool
		hasCredential, found = claudeCredentialPresence(selections, client)
		if err != nil || !found {
			return
		}
	}
	for _, advisory := range s.SwitchAdvisories(client, name, configPath, hasCredential) {
		_, _ = fmt.Fprintf(opts.stderr, "advisory: %s\n", advisory)
	}
}

func reportProjectAttributionGuidance(opts *commandOptions, advisory string) {
	if advisory == "" || opts.quiet || opts.stderr == nil {
		return
	}
	_, _ = fmt.Fprintf(opts.stderr, "advisory: %s\n", advisory)
}

func maybeSetupShellIntegration(
	ctx context.Context,
	opts *commandOptions,
	s provider.Service,
	via, suppressed bool,
) bool {
	if !via ||
		suppressed ||
		opts.quiet ||
		opts.format != "text" ||
		opts.stderr == nil ||
		!shellSetupIsTerminal(opts.stderr) {
		return false
	}
	if _, found, err := s.Store.Setting(ctx, shellSetupDeclinedSetting); err != nil || found {
		return false
	}
	eligible := false
	for _, client := range []provider.Client{provider.ClientCodex, provider.ClientClaude} {
		status, err := s.ProjectRouteEligibility(ctx, client)
		if err == nil && status == provider.ProjectRouteEligible {
			eligible = true
			break
		}
	}
	if !eligible {
		return false
	}

	home, err := userHomeDir()
	if err != nil {
		return false
	}
	shellStateRoot := opts.shellStateRoot()
	invocation, err := detectInvokingShell()
	if err != nil {
		return false
	}
	manager := newShellConfigManager(shellconfig.Environment{
		Home:          home,
		ZDOTDir:       os.Getenv("ZDOTDIR"),
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		StateRoot:     shellStateRoot,
		Invocation:    invocation,
	})
	summary, err := manager.SetupIfUnconfigured(shellconfig.Request{})
	if err != nil || summary.HasFailures() {
		return false
	}
	if !summaryHasOutcome(summary, shellconfig.OutcomeConfigured) {
		return false
	}

	automatic := *opts
	automatic.format = "text"
	automatic.quiet = false
	automatic.stdout = opts.stderr
	configured := shellconfig.Summary{Results: make([]shellconfig.Result, 0, len(summary.Results))}
	for _, result := range summary.Results {
		if result.Outcome == shellconfig.OutcomeConfigured {
			configured.Results = append(configured.Results, result)
		}
	}
	_ = writeShellLifecycleSummary(&automatic, "setup", configured)
	_, _ = fmt.Fprintf(
		opts.stderr,
		"new shell sessions are covered; activate current %s session: %s\n",
		invocation.Shell,
		shellActivationCommand(invocation.Shell, shellStateRoot),
	)
	return true
}

func summaryHasOutcome(summary shellconfig.Summary, outcome shellconfig.Outcome) bool {
	for _, result := range summary.Results {
		if result.Outcome == outcome {
			return true
		}
	}
	return false
}

func reportRouteChangeAttributionGuidance(
	ctx context.Context,
	opts *commandOptions,
	s provider.Service,
	client provider.Client,
	previous provider.ProjectRouteEligibility,
) {
	if opts.quiet || opts.stderr == nil {
		return
	}
	current, err := s.ProjectRouteEligibility(ctx, client)
	if err != nil {
		return
	}
	configured, invocation, shellStateRoot := shellIntegrationConfigured(opts)
	advisory := ""
	switch {
	case current == provider.ProjectRouteEligible && configured:
		advisory = fmt.Sprintf(
			"project attribution is in effect; configured shell startup files carry it in new sessions; activate this %s session: %s; see %s",
			invocation.Shell,
			shellActivationCommand(invocation.Shell, shellStateRoot),
			provider.ProjectAttributionGuideURL,
		)
	case current == provider.ProjectRouteEligible:
		advisory = "project attribution needs one-time shell integration setup: agentdeck shell setup; see " +
			provider.ProjectAttributionGuideURL
	case previous == provider.ProjectRouteEligible && configured:
		advisory = "managed shell wrappers remain installed but stop injecting project attribution now; see " +
			provider.ProjectAttributionGuideURL
	}
	if advisory == "" {
		return
	}
	_, _ = fmt.Fprintf(opts.stderr, "advisory: %s\n", advisory)
}

func shellIntegrationConfigured(opts *commandOptions) (bool, shellconfig.Invocation, string) {
	home, err := userHomeDir()
	if err != nil {
		return false, shellconfig.Invocation{}, ""
	}
	shellStateRoot := opts.shellStateRoot()
	invocation, err := detectInvokingShell()
	if err != nil {
		return false, shellconfig.Invocation{}, shellStateRoot
	}
	manager := newShellConfigManager(shellconfig.Environment{
		Home:          home,
		ZDOTDir:       os.Getenv("ZDOTDIR"),
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		StateRoot:     shellStateRoot,
		Invocation:    invocation,
	})
	status, err := manager.Status(shellconfig.Request{}, nil, parentProcessID())
	if err != nil {
		return false, invocation, shellStateRoot
	}
	configured := false
	for _, result := range status.Results {
		if result.Error != "" {
			return false, invocation, shellStateRoot
		}
		configured = configured || result.Configuration == shellconfig.ConfigurationConfigured
	}
	return configured, invocation, shellStateRoot
}

func shellActivationCommand(shell shellconfig.Shell, stateRoot string) string {
	agentdeck := "agentdeck"
	if stateRoot != "" {
		agentdeck += " --state-dir " + shellQuote(stateRoot)
	}
	if shell == shellconfig.ShellFish {
		return agentdeck + " shell-init fish | source"
	}
	return fmt.Sprintf(`eval "$(%s shell-init %s)"`, agentdeck, shell)
}

// reportDroppedWrapperKind names a non-default wrapper declaration that a
// set-wrapper call replaced. set-wrapper sets the whole wrapper rather than
// patching it, so omitting --kind legitimately returns the declaration to the
// default — but a user who only meant to move a proxy to a new address would
// otherwise get no sign that attribution stopped. It follows the same rules as
// every other advisory: stderr only, never in the JSON envelope, no effect on
// the exit status, and suppressed by --quiet.
func reportDroppedWrapperKind(opts *commandOptions, dropped string) {
	if dropped == "" || opts.quiet || opts.stderr == nil {
		return
	}
	_, _ = fmt.Fprintf(opts.stderr, "advisory: wrapper kind reset to %s (was %s); pass --kind %s to keep it\n", provider.WrapperKindPlain, dropped, dropped)
}

// validated runs a check that needs no state before run opens any. Unlike a
// PreRunE it leaves missing required flags to the parser.
func validated(check, run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, args []string) error {
		if err := check(command, args); err != nil {
			return err
		}
		return run(command, args)
	}
}

// checked runs check on older state before run upgrades it.
func checked(opts *commandOptions, check func(context.Context, *store.Store, []string) error, run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, args []string) error {
		if err := opts.checkStored(command.Context(), func(core *store.Store) error { return check(command.Context(), core, args) }); err != nil {
			return err
		}
		return run(command, args)
	}
}

// settled runs check on older state first. When check answers the request,
// nothing has to be written and the state stays as it is.
func settled(opts *commandOptions, check func(context.Context, *store.Store, []string) (any, bool, error), run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, args []string) error {
		var data any
		done, err := opts.settleStored(command.Context(), func(core *store.Store) (done bool, err error) {
			data, done, err = check(command.Context(), core, args)
			return done, err
		})
		if err != nil {
			return err
		}
		if done {
			return writeResult(opts.stdout, opts.format, commandOutputName(command), data, opts.quiet)
		}
		return run(command, args)
	}
}

// tryStored makes the write itself the check. On an older core, which is open
// for reading, it ends in its own refusal, in success without a write, or at
// its first write statement. Before that statement it must have no effect
// outside the database.
func tryStored(opts *commandOptions, run func(context.Context, provider.Service, []string) (any, error)) func(context.Context, *store.Store, []string) (any, bool, error) {
	return func(ctx context.Context, core *store.Store, args []string) (any, bool, error) {
		data, err := run(ctx, opts.storedService(core), args)
		return data, err == nil, err
	}
}

// newCredentialRequest is one "provider add" or "credential add". It may be
// prepared twice, on older state and again for the write, but asks for the
// value once.
type newCredentialRequest struct {
	opts       *commandOptions
	definition provider.Definition
	name       string
	value      string
	// existing refuses a credential for a provider that does not exist.
	existing bool
}

func (r *newCredentialRequest) set(name, endpoint, multiplier, clients, credentialName string) (err error) {
	r.definition = provider.Definition{Name: name, Endpoint: endpoint, Multiplier: multiplier}
	if r.definition.Clients, err = parseClients(clients); err != nil {
		return err
	}
	r.name, err = provider.NormalizeCredentialName(credentialName)
	return err
}

func (r *newCredentialRequest) prepare(ctx context.Context, s provider.Service) (provider.CredentialAddPlan, error) {
	plan, err := s.PlanProviderCredential(ctx, r.definition, r.name)
	if err != nil {
		return plan, err
	}
	if r.existing && !plan.ProviderExists {
		return plan, fmt.Errorf("%w: provider does not exist", provider.ErrInvalidProvider)
	}
	if plan.Noop {
		return plan, nil
	}
	if r.value == "" {
		if r.value, err = readCredential(r.opts.stdin, r.opts.stderr, plan.Reference); err != nil {
			return plan, err
		}
	}
	return plan, s.CheckCredentialStorage(ctx)
}

func storedProvider(ctx context.Context, core *store.Store, args []string) error {
	_, err := (provider.Service{Store: core}).Show(ctx, args[0])
	return err
}

func validateNewCredential(name, endpoint, multiplier, clientsValue, credentialName string) error {
	clients, err := parseClients(clientsValue)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(name), provider.OfficialProviderName) {
		return fmt.Errorf("%w: %q is a built-in provider", provider.ErrInvalidProvider, provider.OfficialProviderName)
	}
	if credentialName, err = provider.NormalizeCredentialName(credentialName); err != nil {
		return err
	}
	reference, err := provider.CredentialReference(name, credentialName)
	if err != nil {
		return err
	}
	_, err = provider.Validate(provider.Definition{Name: name, Endpoint: endpoint, CredentialRef: reference, Multiplier: multiplier, Clients: clients})
	return err
}

func validateCredentialUpdate(command *cobra.Command, endpoint, multiplier, clients string) error {
	if command.Flags().Changed("clients") {
		if _, err := parseClients(clients); err != nil {
			return err
		}
	}
	if command.Flags().Changed("endpoint") {
		if _, err := provider.NormalizeCredentialEndpoint(endpoint, false); err != nil {
			return err
		}
	}
	if command.Flags().Changed("multiplier") {
		if _, err := provider.NormalizeMultiplier(multiplier); err != nil {
			return err
		}
	}
	return nil
}

func parseClients(value string) ([]provider.Client, error) {
	parts := strings.Split(value, ",")
	if strings.TrimSpace(value) == "" {
		return nil, &inputError{err: fmt.Errorf("clients are required")}
	}
	out := make([]provider.Client, 0, len(parts))
	seen := map[provider.Client]bool{}
	for _, part := range parts {
		client := provider.Client(strings.TrimSpace(part))
		if client != provider.ClientCodex && client != provider.ClientClaude || seen[client] {
			return nil, &inputError{err: fmt.Errorf("invalid client %q", part)}
		}
		seen[client] = true
		out = append(out, client)
	}
	return out, nil
}
func newCredentialCommand(opts *commandOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "credential", Short: "Manage named provider credentials"}
	withService := func(open storeOpener, run func(context.Context, provider.Service, []string) (any, error)) func(*cobra.Command, []string) error {
		return func(command *cobra.Command, args []string) error {
			database, stateDir, err := open(command.Context())
			if err != nil {
				return err
			}
			defer database.Close()
			data, err := run(command.Context(), provider.Service{Store: database, Vault: newCredentialVault(stateDir), StateRoot: stateDir}, args)
			if err != nil {
				return opts.olderStateError(err)
			}
			return writeResult(opts.stdout, opts.format, commandOutputName(command), data, opts.quiet)
		}
	}
	var listClient string
	list := &cobra.Command{Use: "list [provider]", Args: cobra.MaximumNArgs(1), RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		if err := validateOptionalClient(listClient); err != nil {
			return nil, err
		}
		name := ""
		if len(args) > 0 {
			name = args[0]
		}
		return s.ListCredentials(ctx, name, listClient)
	})}
	list.Flags().StringVar(&listClient, "client", "", "Filter by client")
	var showName string
	show := &cobra.Command{Use: "show <provider>", Args: cobra.ExactArgs(1), RunE: withService(opts.openQueryStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		return s.ShowCredential(ctx, args[0], showName)
	})}
	show.Flags().StringVar(&showName, "credential", "default", "Credential shorthand, not the generated reference")
	var addName, addClients, addEndpoint, addMultiplier string
	newCredential := newCredentialRequest{opts: opts, existing: true}
	add := &cobra.Command{Use: "add <provider>", Args: cobra.ExactArgs(1), RunE: validated(func(_ *cobra.Command, args []string) error {
		if err := validateNewCredential(args[0], addEndpoint, addMultiplier, addClients, addName); err != nil {
			return err
		}
		return newCredential.set(args[0], addEndpoint, addMultiplier, addClients, addName)
	}, settled(opts, func(ctx context.Context, core *store.Store, args []string) (any, bool, error) {
		s := opts.storedService(core)
		plan, err := newCredential.prepare(ctx, s)
		if err != nil || !plan.Noop {
			return nil, false, err
		}
		shown, err := s.ShowCredential(ctx, args[0], newCredential.name)
		return shown, true, err
	}, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		plan, err := newCredential.prepare(ctx, s)
		if err != nil {
			return nil, err
		}
		if plan.Noop {
			return s.ShowCredential(ctx, args[0], newCredential.name)
		}
		return s.AddCredential(ctx, args[0], newCredential.name, addEndpoint, addMultiplier, newCredential.definition.Clients, newCredential.value)
	})))}
	add.Flags().StringVar(&addName, "credential", "default", "Credential shorthand, not a reference")
	add.Flags().StringVar(&addEndpoint, "endpoint", "", "Credential base endpoint without userinfo, query, or fragment; Codex-bound final /v1 is normalized")
	add.Flags().StringVar(&addClients, "clients", "", "Comma-separated credential client bindings")
	add.Flags().StringVar(&addMultiplier, "multiplier", "1", "Credential cost multiplier")
	_ = add.MarkFlagRequired("endpoint")
	_ = add.MarkFlagRequired("clients")
	var updateName, updateClients, updateEndpoint, updateMultiplier string
	var rotate bool
	var rotated string
	var update *cobra.Command
	updateFields := func() (endpoint *string, clients []provider.Client, multiplier *string, err error) {
		if update.Flags().Changed("clients") {
			if clients, err = parseClients(updateClients); err != nil {
				return nil, nil, nil, err
			}
		}
		if update.Flags().Changed("endpoint") {
			endpoint = &updateEndpoint
		}
		if update.Flags().Changed("multiplier") {
			multiplier = &updateMultiplier
		}
		return endpoint, clients, multiplier, nil
	}
	readRotated := func(ctx context.Context, s provider.Service, args []string) error {
		item, err := s.ShowCredential(ctx, args[0], updateName)
		if err == nil && rotate && rotated == "" {
			rotated, err = readCredential(opts.stdin, opts.stderr, item.Reference)
		}
		return err
	}
	update = &cobra.Command{Use: "update <provider>", Args: cobra.ExactArgs(1), RunE: validated(func(command *cobra.Command, _ []string) error {
		if !command.Flags().Changed("clients") && !rotate && !command.Flags().Changed("endpoint") && !command.Flags().Changed("multiplier") {
			return &inputError{err: fmt.Errorf("--endpoint, --multiplier, --clients, or --rotate is required")}
		}
		return validateCredentialUpdate(command, updateEndpoint, updateMultiplier, updateClients)
	}, checked(opts, func(ctx context.Context, core *store.Store, args []string) error {
		s := opts.storedService(core)
		ep, clients, multiplier, err := updateFields()
		if err != nil {
			return err
		}
		if err := readRotated(ctx, s, args); err != nil {
			return err
		}
		if rotate {
			if err := s.CheckCredentialStorage(ctx); err != nil {
				return err
			}
		}
		// Without the value it refuses invalid metadata before it writes.
		_, err = s.UpdateNamedCredential(ctx, args[0], updateName, ep, clients, multiplier, nil)
		return err
	}, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		ep, clients, multiplier, err := updateFields()
		if err != nil {
			return nil, err
		}
		var value *string
		if rotate {
			if err := readRotated(ctx, s, args); err != nil {
				return nil, err
			}
			value = &rotated
		}
		result, err := s.UpdateNamedCredential(ctx, args[0], updateName, ep, clients, multiplier, value)
		return withTextResource(result, args[0]+"/"+updateName), err
	})))}
	update.Flags().StringVar(&updateName, "credential", "default", "Credential shorthand, not the generated reference")
	update.Flags().StringVar(&updateEndpoint, "endpoint", "", "Replacement credential base endpoint without userinfo, query, or fragment")
	update.Flags().StringVar(&updateClients, "clients", "", "Replacement client bindings")
	update.Flags().StringVar(&updateMultiplier, "multiplier", "", "Replacement credential multiplier")
	update.Flags().BoolVar(&rotate, "rotate", false, "Securely prompt for a replacement credential value")
	var removeName string
	remove := &cobra.Command{Use: "remove <provider>", Args: cobra.ExactArgs(1), RunE: checked(opts, func(ctx context.Context, core *store.Store, args []string) error {
		_, err := (provider.Service{Store: core}).ShowCredential(ctx, args[0], removeName)
		return err
	}, withService(opts.openStore, func(ctx context.Context, s provider.Service, args []string) (any, error) {
		return withTextResource(nil, args[0]+"/"+removeName), s.RemoveNamedCredential(ctx, args[0], removeName)
	}))}
	remove.Flags().StringVar(&removeName, "credential", "default", "Credential shorthand, not the generated reference")
	cmd.AddCommand(list, show, add, update, remove)
	return cmd
}

type sessionListPage struct {
	Sessions    []session.Metadata            `json:"sessions"`
	Pagination  map[string]session.Pagination `json:"pagination,omitempty"`
	NextCommand string                        `json:"-"`
}
type sessionSearchPage struct {
	Documents   []session.Document            `json:"documents"`
	Pagination  map[string]session.Pagination `json:"pagination"`
	NextCommand string                        `json:"-"`
}

// sessionShowResult adds the fields session.Result leaves out because they
// stay on this machine.
type sessionShowResult struct {
	session.Result
	Title        string `json:"title,omitempty"`
	ProjectLabel string `json:"project_label,omitempty"`
}

func newSessionShowResult(value session.Result) sessionShowResult {
	return sessionShowResult{Result: value, Title: value.Title, ProjectLabel: value.ProjectLabel}
}

type sessionShowPage struct {
	sessionShowResult
	Usage             *usage.SessionSummary         `json:"usage,omitempty"`
	Invocations       []usage.SessionInvocation     `json:"invocations,omitempty"`
	SessionTree       *sessionTreeDTO               `json:"session_tree,omitempty"`
	Pagination        map[string]session.Pagination `json:"pagination,omitempty"`
	NextCommand       string                        `json:"-"`
	ActivityRequested bool                          `json:"-"`
	ActivityWarning   string                        `json:"activity_warning,omitempty"`
	SourceStale       bool                          `json:"stale,omitempty"`
}

type sessionViewerCompleted struct{}

func newSessionCommand(opts *commandOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:         "session",
		Short:       "Search local sessions",
		Annotations: map[string]string{humanInteractiveSurfaceOnlyAnnotation: "true"},
	}
	var showTokens, showActivity, showInteractive, sessionInteractive bool
	var interactiveScope sessionScopeFlag
	withSessions := func(run func(context.Context, *store.Store, string, []string) (any, error)) func(*cobra.Command, []string) error {
		return func(command *cobra.Command, args []string) error {
			stateDir, err := opts.stateRoot()
			if err != nil {
				return err
			}
			interactive := command.Name() == "show" && showInteractive || command == cmd && sessionInteractive
			readOnly := command.Name() == "show" && showTokens || interactive
			needsCore := command.Name() == "show" && showActivity || readOnly
			// A query answers from an older index as it is. Only exclude
			// writes, and its caller has upgraded the state before.
			var stored bool
			if !readOnly && command.Name() != "exclude" {
				if stored, err = store.StateMigrationPending(command.Context(), stateDir); err != nil {
					return err
				}
				readOnly = stored
			}
			var lock *store.Lock
			if !readOnly {
				if err = platform.EnsureStateRoot(stateDir); err != nil {
					return err
				}
				lock, err = store.AcquireLock(command.Context(), stateDir, 5*time.Second)
				if err != nil {
					return err
				}
			}
			lockReleased := false
			defer func() {
				if lock != nil && !lockReleased {
					_ = lock.Release()
				}
			}()
			openSessions := store.OpenSessions
			if readOnly {
				openSessions = store.OpenSessionsReadOnly
			}
			sessions, err := openSessions(command.Context(), stateDir)
			switch {
			case err == nil:
				defer sessions.Close()
			case command == cmd && sessionInteractive:
				// The browser has no previous result yet: it reports the
				// unreadable index on its exitable error page instead of the
				// command failing before the terminal owner starts.
				sessions = nil
				command.SetContext(context.WithValue(command.Context(), sessionIndexOpenErrorKey{}, err))
			case readOnly && command.Name() == "show" && errors.Is(err, os.ErrNotExist):
				client, _ := command.Flags().GetString("client")
				return sessionShowNotFound(command.Context(), opts, client, args[0])
			case stored && errors.Is(err, os.ErrNotExist):
				sessions = nil // List and search report an empty index.
			default:
				return err
			}
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			if needsCore {
				openCore := store.OpenWithLockHeld
				if readOnly {
					openCore = store.OpenReadOnly
				}
				core, err := openCore(command.Context(), stateDir)
				switch {
				case err == nil:
					defer core.Close()
					command.SetContext(context.WithValue(command.Context(), sessionUsageContextKey{}, usage.New(core, home)))
				case command == cmd && sessionInteractive:
					// The browser reports an unreadable core on its error page;
					// without it the detail viewer shows usage as unavailable.
				default:
					return err
				}
			}
			data, err := run(command.Context(), sessions, home, args)
			if err != nil {
				if stored && isSelectionUnavailable(err) {
					// Classification needs both databases on one version.
					return errors.Join(err, store.ErrMigrationRequired)
				}
				return err
			}
			if _, ok := data.(sessionViewerCompleted); ok {
				return nil
			}
			if command.Name() == "scan" || command.Name() == "rebuild" {
				fingerprint, fingerprintErr := sessionCheckpointFingerprint(command.Context(), sessions, home)
				if fingerprintErr != nil {
					return fingerprintErr
				}
				if releaseErr := lock.Release(); releaseErr != nil {
					return releaseErr
				}
				lockReleased = true
				core, _, openErr := opts.openStore(command.Context())
				if openErr != nil {
					return openErr
				}
				if setErr := core.SetSetting(command.Context(), "watch.fingerprint.session", fingerprint); setErr != nil {
					core.Close()
					return setErr
				}
				if closeErr := core.Close(); closeErr != nil {
					return closeErr
				}
			}
			return writeResult(opts.stdout, opts.format, commandOutputName(command), data, opts.quiet)
		}
	}
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(command *cobra.Command, args []string) error {
		if !sessionInteractive {
			return command.Help()
		}
		return withSessions(func(ctx context.Context, s *store.Store, _ string, _ []string) (any, error) {
			if opts.format != "text" {
				return nil, errors.New("session --interactive requires text format")
			}
			input, inputOK := opts.stdin.(*os.File)
			output, outputOK := opts.stdout.(*os.File)
			if !inputOK || !outputOK {
				return nil, errors.New("session --interactive requires TTY stdin and stdout")
			}
			stateRoot, err := opts.stateRoot()
			if err != nil {
				return nil, err
			}
			reader := openSessionSelectionReader(ctx, stateRoot, s)
			if s == nil {
				reader.sessionsErr, _ = ctx.Value(sessionIndexOpenErrorKey{}).(error)
			}
			defer reader.Close()
			initialScope, _, _ := interactiveScope.resolve("text")
			loadScope := func(ctx context.Context, scope string) (sessionBrowserPage, error) {
				snapshot, err := reader.selectSessions(ctx, sessionorigin.Selection{Scope: scope}, nil)
				if err != nil {
					return sessionBrowserPage{}, &errSessionSelectionUnavailable{scope: scope, err: err}
				}
				page := newSessionBrowserPage(scope, snapshot)
				page.indexEmpty = len(page.items) == 0 && sessionIndexEmpty(ctx, s)
				return page, nil
			}
			// The first read happens inside the browser: it stays cancellable,
			// and its failure is an exitable error page rather than an error
			// returned before the terminal owner starts.
			service, _ := sessionUsageFromContext(ctx)
			err = runSessionBrowserLoadingFirst(ctx, input, output, initialScope, loadScope, func(metadata session.Metadata) sessionViewerLoad {
				return newSessionViewerLoad(ctx, s, metadata, service)
			}, opts.noColor)
			if err != nil {
				return nil, err
			}
			return sessionViewerCompleted{}, nil
		})(command, args)
	}
	cmd.Flags().BoolVar(&sessionInteractive, "interactive", false, "Browse indexed sessions in the read-only viewer")
	addSessionScopeFlag(cmd, &interactiveScope)
	var listClient, searchClient, showClient, excludeKind, excludeValue string
	var listPage, listLimit, searchPage, searchLimit, showPage, showLimit int
	var listAll, searchAll, showAll bool
	var list, search *cobra.Command
	var listScope, searchScope sessionScopeFlag
	list = &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: withSessions(func(ctx context.Context, s *store.Store, _ string, _ []string) (any, error) {
		if err := validateOptionalSessionClient(listClient); err != nil {
			return nil, err
		}
		scope, source, requested := listScope.resolve(opts.format)
		meta := newSessionSelectionMeta(scope, source, requested)
		out, indexEmpty, err := scopedSessionList(ctx, opts, s, scope, listClient, meta)
		if err != nil {
			return nil, err
		}
		explicit := list.Flags().Changed("page") || list.Flags().Changed("limit") || list.Flags().Changed("all")
		if opts.format == "json" && !explicit {
			return withSessionSelection{data: out, meta: meta}, nil
		}
		paged, pagination, pageErr := session.Paginate(out, listPage, listLimit, listAll)
		if pageErr != nil {
			return nil, &inputError{err: pageErr}
		}
		next := scopedNextCommand(sessionNextCommand(opts.stateDir, "list", listClient, "", false, false, pagination), scope, listScope.set)
		page := sessionScopedListPage{Sessions: paged, Pagination: map[string]session.Pagination{"sessions": pagination}, NextCommand: next,
			hint: sessionListHint{meta: meta, indexEmpty: indexEmpty}}
		return withSessionSelection{data: page, meta: meta}, nil
	})}
	addSessionScopeFlag(list, &listScope)
	list.Flags().StringVar(&listClient, "client", "", "Filter by client")
	list.Flags().IntVar(&listPage, "page", 1, "Page number")
	list.Flags().IntVar(&listLimit, "limit", 20, "Rows per page")
	list.Flags().BoolVar(&listAll, "all", false, "Show all rows")
	list.MarkFlagsMutuallyExclusive("all", "page")
	list.MarkFlagsMutuallyExclusive("all", "limit")
	search = &cobra.Command{Use: "search <query>", Args: cobra.ExactArgs(1), RunE: withSessions(func(ctx context.Context, s *store.Store, _ string, args []string) (any, error) {
		if err := validateOptionalSessionClient(searchClient); err != nil {
			return nil, err
		}
		if strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("search query is required")
		}
		scope, source, requested := searchScope.resolve(opts.format)
		meta := newSessionSelectionMeta(scope, source, requested)
		out, err := scopedSessionSearch(ctx, opts, s, scope, searchClient, args[0], meta)
		if err != nil {
			return nil, err
		}
		explicit := search.Flags().Changed("page") || search.Flags().Changed("limit") || search.Flags().Changed("all")
		if opts.format == "json" && !explicit {
			return withSessionSelection{data: out, meta: meta}, nil
		}
		paged, pagination, pageErr := session.Paginate(out, searchPage, searchLimit, searchAll)
		if pageErr != nil {
			return nil, &inputError{err: pageErr}
		}
		next := scopedNextCommand(sessionNextCommand(opts.stateDir, "search", searchClient, args[0], false, false, pagination), scope, searchScope.set)
		page := sessionScopedSearchPage{Documents: paged, Pagination: map[string]session.Pagination{"search": pagination}, NextCommand: next, hint: sessionListHint{meta: meta}}
		return withSessionSelection{data: page, meta: meta}, nil
	})}
	addSessionScopeFlag(search, &searchScope)
	search.Flags().StringVar(&searchClient, "client", "", "Filter by client")
	search.Flags().IntVar(&searchPage, "page", 1, "Page number")
	search.Flags().IntVar(&searchLimit, "limit", 20, "Rows per page")
	search.Flags().BoolVar(&searchAll, "all", false, "Show all rows")
	search.MarkFlagsMutuallyExclusive("all", "page")
	search.MarkFlagsMutuallyExclusive("all", "limit")
	var show *cobra.Command
	show = &cobra.Command{Use: "show <session-id>", Args: cobra.ExactArgs(1), RunE: withSessions(func(ctx context.Context, s *store.Store, _ string, args []string) (any, error) {
		if showInteractive {
			if opts.format != "text" {
				return nil, &inputError{err: errors.New("--interactive requires text output")}
			}
			if _, ok := opts.stdin.(*os.File); !ok {
				return nil, &inputError{err: errors.New("--interactive requires TTY stdin and stdout")}
			}
			if _, ok := opts.stdout.(*os.File); !ok {
				return nil, &inputError{err: errors.New("--interactive requires TTY stdin and stdout")}
			}
		}
		if err := validateOptionalSessionClient(showClient); err != nil {
			return nil, err
		}
		client := showClient
		items, err := session.List(ctx, s.DB)
		if err != nil {
			return nil, err
		}
		if client == "" {
			for _, item := range items {
				if item.SessionID == args[0] {
					if client != "" && client != item.Client {
						return nil, &inputError{err: fmt.Errorf("session id is ambiguous; use --client")}
					}
					client = item.Client
				}
			}
			if client == "" {
				return nil, sessionShowNotFound(ctx, opts, "", args[0])
			}
		}
		metadata, err := session.ShowMetadata(ctx, s.DB, client, args[0])
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, sessionShowNotFound(ctx, opts, client, args[0])
			}
			return nil, err
		}
		stateRoot, err := opts.stateRoot()
		if err != nil {
			return nil, err
		}
		resolveSessionProjects(stateRoot, items)
		for _, item := range items {
			if item.Client == metadata.Client && item.SessionID == metadata.SessionID {
				metadata = item
			}
		}
		if showInteractive {
			input := opts.stdin.(*os.File)
			output := opts.stdout.(*os.File)
			service, _ := sessionUsageFromContext(ctx)
			load := newSessionViewerLoad(ctx, s, metadata, service)
			if metadata.Client == "codex" {
				// The overview adds the node's role and relations from the
				// same read-only selection the browser uses. When it cannot
				// be read the overview simply omits them.
				reader := openSessionSelectionReader(ctx, stateRoot, s)
				snapshot, selectErr := reader.selectSessions(ctx, sessionorigin.Selection{Scope: sessionorigin.ScopeAll}, nil)
				reader.Close()
				if selectErr == nil {
					load = withSessionTreeOverview(load, newSessionTreeFacts(snapshot.Tree, session.TreeKey{Client: metadata.Client, ID: metadata.SessionID}, snapshot.TreeScope(metadata.Client, metadata.SessionID)))
				}
			}
			if err := runSessionViewer(ctx, input, output, load, opts.noColor); err != nil {
				return nil, err
			}
			return sessionViewerCompleted{}, nil
		}
		pagingExplicit := show.Flags().Changed("page") || show.Flags().Changed("limit") || show.Flags().Changed("all")
		documents, documentsPagination, pageErr := session.DocumentsPage(ctx, s.DB, metadata, showPage, showLimit, showAll || (opts.format == "json" && !pagingExplicit))
		if pageErr != nil {
			return nil, &inputError{err: pageErr}
		}
		result := session.Result{Metadata: metadata, Documents: documents}
		// Antigravity stores a logical source path across native roots. A direct
		// stat or activity read at that path cannot verify the indexed source.
		var sourceErr error
		if sessionHasDirectSource(metadata) {
			_, sourceErr = os.Stat(ingest.RolloutPath(metadata.Client, metadata.SourcePath))
		}
		sourceStale := errors.Is(sourceErr, os.ErrNotExist)
		activityWarning := ""
		var activityPagination session.Pagination
		if showActivity && !session.IsTelemetrySource(metadata.SourcePath) {
			if !sessionHasDirectSource(metadata) {
				activityWarning = "Activity source is unavailable."
			} else {
				activityPage, activityErr := activity.ReadDetailsPage(metadata.SourcePath, client, args[0], showPage, showLimit, showAll || (opts.format == "json" && !pagingExplicit))
				if activityErr != nil {
					activityWarning = "Activity source is unavailable."
					if sourceStale {
						activityWarning = "Activity source is stale."
					}
				} else {
					result.Activity = activityPage.Details
					result.ActivitySummary = session.ActivitySummaryFromSourceSummary(activityPage.Summary)
					activityPagination = session.Pagination{Page: activityPage.Page, Limit: activityPage.Limit, Total: activityPage.Total, Shown: activityPage.Shown, HasMore: activityPage.HasMore, NextPage: activityPage.NextPage}
				}
			}
			service, ok := sessionUsageFromContext(ctx)
			if !ok {
				return nil, errors.New("session signal service unavailable")
			}
			signals, found, signalErr := service.SessionSignals(ctx, client, args[0])
			if signalErr != nil {
				return nil, signalErr
			}
			if found {
				result.Signals = &session.WorkSignals{
					CostBasis:        signals.CostBasis,
					Kind:             signals.Kind,
					ToolCalls:        signals.ToolCalls,
					FilesTouched:     signals.FilesTouched,
					FirstEditSeconds: signals.FirstEditSeconds,
				}
			}
		}
		var sessionUsage *usage.SessionSummary
		var invocations []usage.SessionInvocation
		var invocationPagination session.Pagination
		if showTokens {
			service, ok := sessionUsageFromContext(ctx)
			if !ok {
				return nil, errors.New("session usage service unavailable")
			}
			pagingExplicit := show.Flags().Changed("page") || show.Flags().Changed("limit") || show.Flags().Changed("all")
			summary, pageInvocations, page, usageErr := service.SessionUsagePage(ctx, client, args[0], showPage, showLimit, showAll || (opts.format == "json" && !pagingExplicit))
			if usageErr != nil {
				return nil, usageErr
			}
			invocations = pageInvocations
			fillSessionTreeScope(summary.SessionTree, sessionTreeScopeOf(ctx, opts), client, args[0])
			sessionUsage = &summary
			invocationPagination = session.Pagination{Page: page.Page, Limit: page.Limit, Total: page.Total, Shown: page.Shown, HasMore: page.HasMore, NextPage: page.NextPage}
		}
		if opts.format == "json" && !pagingExplicit {
			if showTokens || (showActivity && activityWarning != "") || sourceStale {
				return withSessionTreeCoverage(sessionShowPage{sessionShowResult: newSessionShowResult(result), Usage: sessionUsage, Invocations: invocations, ActivityRequested: showActivity, ActivityWarning: activityWarning, SourceStale: sourceStale}), nil
			}
			return newSessionShowResult(result), nil
		}
		pagination := map[string]session.Pagination{"documents": documentsPagination}
		nextPagination := documentsPagination
		if showActivity {
			pagination["activity"] = activityPagination
			if activityPagination.HasMore {
				nextPagination = activityPagination
			}
		}
		if showTokens {
			pagination["invocations"] = invocationPagination
			if invocationPagination.HasMore {
				nextPagination = invocationPagination
			}
		}
		return withSessionTreeCoverage(sessionShowPage{sessionShowResult: newSessionShowResult(result), Usage: sessionUsage, Invocations: invocations, Pagination: pagination, NextCommand: sessionNextCommand(opts.stateDir, "show", client, args[0], showActivity, showTokens, nextPagination), ActivityRequested: showActivity, ActivityWarning: activityWarning, SourceStale: sourceStale}), nil
	})}
	show.Flags().StringVar(&showClient, "client", "", "Session client")
	show.Flags().BoolVar(&showActivity, "activity", false, "Show safe tool activity metadata from the source log")
	show.Flags().BoolVar(&showTokens, "tokens", false, "Show normalized usage events and pricing")
	show.Flags().BoolVar(&showInteractive, "interactive", false, "Open the read-only interactive session viewer")
	show.Flags().IntVar(&showPage, "page", 1, "Page number")
	show.Flags().IntVar(&showLimit, "limit", 20, "Rows per page")
	show.Flags().BoolVar(&showAll, "all", false, "Show all rows")
	show.MarkFlagsMutuallyExclusive("all", "page")
	show.MarkFlagsMutuallyExclusive("all", "limit")
	show.MarkFlagsMutuallyExclusive("interactive", "page")
	show.MarkFlagsMutuallyExclusive("interactive", "limit")
	show.MarkFlagsMutuallyExclusive("interactive", "all")
	show.MarkFlagsMutuallyExclusive("interactive", "activity")
	show.MarkFlagsMutuallyExclusive("interactive", "tokens")
	excluded := func() any {
		return withTextResource(map[string]any{"excluded": true}, excludeKind+":"+excludeValue)
	}
	excludeSessions := withSessions(func(ctx context.Context, s *store.Store, _ string, _ []string) (any, error) {
		return excluded(), session.Exclude(ctx, s.DB, excludeKind, excludeValue)
	})
	excludeSettled := func(ctx context.Context) (bool, error) {
		stateRoot, err := opts.stateRoot()
		if err != nil {
			return false, err
		}
		if pending, err := store.StateMigrationPending(ctx, stateRoot); err != nil || !pending || stateDatabaseAbsent(stateRoot, "sessions.sqlite3") {
			return false, err
		}
		index, err := store.OpenSessionsReadOnly(ctx, stateRoot)
		if err != nil {
			return false, nil // The upgrade reports what is wrong with it.
		}
		defer index.Close()
		settled, err := session.ExclusionSettled(ctx, index.DB, excludeKind, excludeValue)
		return settled && err == nil, ctx.Err()
	}
	exclude := &cobra.Command{Use: "exclude", Args: cobra.NoArgs, RunE: func(command *cobra.Command, args []string) error {
		if !slices.Contains([]string{"project", "path", "session", "client"}, excludeKind) {
			return errors.New("exclusion kind must be project, path, session, or client")
		}
		if strings.TrimSpace(excludeValue) == "" {
			return errors.New("exclusion value is required")
		}
		if settled, err := excludeSettled(command.Context()); err != nil {
			return err
		} else if settled {
			return writeResult(opts.stdout, opts.format, commandOutputName(command), excluded(), opts.quiet)
		}
		stateRoot, err := opts.upgradedStateRoot(command.Context())
		if err != nil {
			return err
		}
		// Exclusion can revoke a proof in use by a scan in another process.
		return scanruntime.WithMaintenance(command.Context(), stateRoot, 5*time.Second, func(context.Context) error {
			return excludeSessions(command, args)
		})
	}}
	exclude.Flags().StringVar(&excludeKind, "kind", "", "Exclusion kind")
	exclude.Flags().StringVar(&excludeValue, "value", "", "Exact exclusion value")
	_ = exclude.MarkFlagRequired("kind")
	_ = exclude.MarkFlagRequired("value")
	cmd.AddCommand(
		&cobra.Command{Use: "scan", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
			data, issues, err := runSessionScanRound(command.Context(), opts, newSessionProgress(opts.stderr, opts.quiet))
			if err != nil {
				return err
			}
			return writeEnvelope(opts.stdout, opts.format, commandOutputName(command), data, len(issues) != 0, sourceIssueWarnings(issues), opts.quiet)
		}},
		list, search, show, exclude,
		newSessionClassifyCommand(opts), newSessionScopeCommand(opts), newSessionOriginSourceCommand(opts),
		&cobra.Command{Use: "rebuild", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
			stateRoot, err := opts.upgradedStateRoot(command.Context())
			if err != nil {
				return err
			}
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			var data session.ScanResult
			var issues []ingest.SourceIssue
			err = scanruntime.WithMaintenance(command.Context(), stateRoot, 5*time.Second, func(ctx context.Context) error {
				proofs := store.ReserveLocalAntigravityProofRound(ctx, stateRoot, ingest.AntigravityProofSession)
				if proofs == nil {
					return store.ErrAntigravityProofUnavailable
				}
				defer proofs.Close()
				lock, err := store.AcquireLock(ctx, stateRoot, 5*time.Second)
				if err != nil {
					return err
				}
				defer lock.Release()
				sessions, err := store.OpenSessions(ctx, stateRoot)
				if err != nil {
					return err
				}
				defer sessions.Close()
				if !proofs.BindLocal(ctx, sessions) {
					return store.ErrAntigravityProofUnavailable
				}
				native, nativeErr := watch.AntigravityFingerprint(ctx, home)
				sources, err := discoverSessionInventory(home)
				if err != nil {
					return err
				}
				sources = ingest.WithHidden(home, sources, store.KnownSources(ctx, stateRoot))
				inventory := session.InventoryFingerprint(home, sources)
				core, err := store.OpenWithLockHeld(ctx, stateRoot)
				if err != nil {
					return err
				}
				defer core.Close()
				failures, err := core.LoadSourceFailures(ctx, ingest.ConsumerSession)
				if err != nil {
					return err
				}
				var scanErr error
				data, scanErr = rebuildSessionIndex(ctx, sessions.DB, home, session.ScanOptions{
					PreparedSources: sources, Failures: failures, ProofRound: proofs, Progress: newSessionProgress(opts.stderr, opts.quiet),
				})
				if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
					return scanErr
				}
				issues = ingest.SourceIssues(scanErr, home)
				if errors.Is(scanErr, session.ErrRebuildUnverified) {
					return nil
				}
				fingerprint, err := sessionCheckpointFingerprintFromRaw(ctx, sessions, inventory)
				if err != nil {
					return err
				}
				// The rebuild cleared the index; regenerate the OTel projection.
				if err := telemetry.ProjectSessionIndex(ctx, core, sessions); err != nil {
					return err
				}
				classified, err := sessionorigin.Reconcile(ctx, core, sessions, sessionorigin.ReconcileOptions{StateRoot: stateRoot, Home: home})
				if err != nil {
					return err
				}
				if err := core.SaveSourceFailures(ctx, ingest.ConsumerSession, failures, sources); err != nil {
					return err
				}
				if ingest.NeedsRetry(scanErr) {
					return nil
				}
				settled := map[string]string{"watch.fingerprint.session": classified.Checkpoint(fingerprint)}
				if nativeErr == nil {
					settled[sessionorigin.AntigravityWatchFingerprint] = native
				}
				return core.SettleCheckpoint(ctx, settled)
			})
			if err != nil {
				return err
			}
			return writeEnvelope(opts.stdout, opts.format, commandOutputName(command), data, len(issues) != 0, sourceIssueWarnings(issues), opts.quiet)
		}},
		newSessionPurgeCommand(opts),
	)
	return cmd
}

func sessionNextCommand(stateDir, action, client, id string, activity, tokens bool, p session.Pagination) string {
	if !p.HasMore {
		return ""
	}
	parts := []string{"agentdeck"}
	if stateDir != "" {
		parts = append(parts, "--state-dir", shellQuote(stateDir))
	}
	parts = append(parts, "session", action)
	if id != "" {
		parts = append(parts, shellQuote(id))
	}
	if client != "" {
		parts = append(parts, "--client", shellQuote(client))
	}
	if activity {
		parts = append(parts, "--activity")
	}
	if tokens {
		parts = append(parts, "--tokens")
	}
	parts = append(parts, "--page", strconv.Itoa(p.NextPage), "--limit", strconv.Itoa(p.Limit))
	return strings.Join(parts, " ")
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func newSessionPurgeCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{Use: "purge-index", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		stateDir, err := opts.stateRoot()
		if err != nil {
			return err
		}
		if err = platform.EnsureStateRoot(stateDir); err != nil {
			return err
		}
		if err = discardBlockingSessionIndex(cmd.Context(), stateDir); err != nil {
			return err
		}
		if stateDir, err = opts.upgradedStateRoot(cmd.Context()); err != nil {
			return err
		}
		err = scanruntime.WithMaintenance(cmd.Context(), stateDir, 5*time.Second, func(ctx context.Context) error {
			lock, lockErr := store.AcquireLock(ctx, stateDir, 5*time.Second)
			if lockErr != nil {
				return lockErr
			}
			defer lock.Release()
			return purgeSessionIndex(ctx, stateDir, store.OpenWithLockHeld, os.Remove)
		})
		if err != nil {
			return err
		}
		return writeResult(opts.stdout, opts.format, "session.purge-index", map[string]any{"purged": true}, opts.quiet)
	}}
}

// discardBlockingSessionIndex removes a damaged or newer session index that
// keeps an older core from being upgraded. Purging it is the way out, so the
// purge cannot wait for the upgrade.
func discardBlockingSessionIndex(ctx context.Context, stateDir string) error {
	older, err := store.CoreIsOlder(ctx, stateDir)
	if err != nil || !older {
		return err
	}
	if err = store.CheckStatePair(ctx, stateDir); !errors.Is(err, store.ErrSessionStorageRefused) {
		return nil // The upgrade reports anything else.
	}
	scan, err := store.AcquireScanLock(ctx, stateDir, 5*time.Second)
	if err != nil {
		return err
	}
	defer scan.Release()
	lock, err := store.AcquireLock(ctx, stateDir, 5*time.Second)
	if err != nil {
		return err
	}
	return errors.Join(removeSessionIndex(stateDir, os.Remove), lock.Release())
}

func removeSessionIndex(stateDir string, remove func(string) error) error {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := remove(filepath.Join(stateDir, "sessions.sqlite3") + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func newStateCommand(opts *commandOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "state", Short: "Maintain AgentDeck state"}
	cmd.AddCommand(&cobra.Command{Use: "migrate", Args: exactArgs(0), RunE: func(command *cobra.Command, _ []string) error {
		stateDir, err := opts.upgradedStateRoot(command.Context())
		if err != nil {
			return err
		}
		// Success must mean a usable pair, also when nothing was pending.
		if err := store.CheckStatePair(command.Context(), stateDir); err != nil {
			return err
		}
		database, err := store.Open(command.Context(), stateDir)
		if err != nil {
			return err
		}
		defer database.Close()
		return writeResult(opts.stdout, opts.format, "state.migrate", map[string]any{"migrated": true}, opts.quiet)
	}})
	return cmd
}

func purgeSessionIndex(ctx context.Context, stateDir string, openCore func(context.Context, string) (*store.Store, error), remove func(string) error) error {
	core, err := openCore(ctx, stateDir)
	if err != nil {
		return err
	}
	if err = core.DeleteSetting(ctx, "watch.fingerprint.session"); err != nil {
		return errors.Join(err, core.Close())
	}
	if err = core.Close(); err != nil {
		return err
	}
	return removeSessionIndex(stateDir, remove)
}

func validateOptionalClient(client string) error {
	if client == "" || client == string(provider.ClientCodex) || client == string(provider.ClientClaude) {
		return nil
	}
	return &inputError{err: fmt.Errorf("invalid client %q", client)}
}

func validateOptionalSessionClient(client string) error {
	if client == "" || sessionorigin.KnownClient(client) {
		return nil
	}
	return &inputError{err: fmt.Errorf("invalid client %q", client)}
}

var extensionScanFingerprintPersist = func(ctx context.Context, database *store.Store, fingerprint string) error {
	return database.SettleCheckpoint(ctx, map[string]string{
		"watch.fingerprint.extension": fingerprint,
		"extension.sync_incomplete":   "",
	})
}

func extensionScanFingerprintWriter(ctx context.Context, database *store.Store, home, workdir string) error {
	fingerprint, fingerprintErr := watch.FingerprintRoots(extensionWatchRoots(home, workdir)...)
	if fingerprintErr != nil {
		_ = database.SetSetting(ctx, "extension.sync_incomplete", "true")
		return &extension.ErrExtensionSyncIncomplete{}
	}
	if setErr := extensionScanFingerprintPersist(ctx, database, fingerprint); setErr != nil {
		if errors.Is(setErr, store.ErrSettingsSecureFilesFailed) {
			return setErr
		}
		_ = database.SetSetting(ctx, "extension.sync_incomplete", "true")
		return &extension.ErrExtensionSyncIncomplete{}
	}
	return nil
}

func storedExtension(ctx context.Context, core *store.Store, args []string) error {
	if strings.HasPrefix(args[0], platform.AntigravityClient+":") {
		return extension.ErrReadOnly
	}
	_, err := extension.Show(ctx, core, args[0])
	return err
}

// adoptableExtension is the check of "extension adopt": on a core that is open
// for reading, the adoption ends in its refusal or at its write.
func adoptableExtension(ctx context.Context, core *store.Store, args []string) error {
	_, err := extension.Adopt(ctx, core, args[0])
	return err
}

func adoptedExtension(ctx context.Context, core *store.Store, args []string) error {
	if err := storedExtension(ctx, core, args); err != nil {
		return err
	}
	value, err := core.ExtensionByID(ctx, args[0])
	if err == nil && !value.Managed {
		err = fmt.Errorf("%w: %s", store.ErrExtensionNotFound, args[0])
	}
	return err
}

func newExtensionCommand(opts *commandOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "extension", Short: "Inspect native extensions"}
	withExtensions := func(open storeOpener, run func(context.Context, *store.Store, string, string, []string) (any, error)) func(*cobra.Command, []string) error {
		return func(command *cobra.Command, args []string) error {
			database, _, err := open(command.Context())
			if err != nil {
				return err
			}
			defer database.Close()
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			workdir, err := os.Getwd()
			if err != nil {
				return err
			}
			data, err := run(command.Context(), database, home, workdir, args)
			if err != nil {
				return opts.olderStateError(err)
			}
			if command.Name() == "scan" {
				if err := extensionScanFingerprintWriter(command.Context(), database, home, workdir); err != nil {
					return err
				}
			}
			return writeResult(opts.stdout, opts.format, commandOutputName(command), data, opts.quiet)
		}
	}
	var listClient, listKind string
	var list *cobra.Command
	scan := &cobra.Command{Use: "scan", Args: exactArgs(0), RunE: withExtensions(opts.openStore, func(ctx context.Context, s *store.Store, home, workdir string, _ []string) (any, error) {
		result, err := extension.Scan(ctx, s, home, workdir)
		if err == nil && opts.verbose {
			result.Roots, result.Workdir = extensionWatchRoots(home, workdir), workdir
		}
		return result, err
	})}
	list = &cobra.Command{Use: "list", Args: exactArgs(0), RunE: withExtensions(opts.openQueryStore, func(ctx context.Context, s *store.Store, _, _ string, _ []string) (any, error) {
		if listClient != "" && !sessionorigin.KnownClient(listClient) {
			return nil, &inputError{err: fmt.Errorf("invalid extension client %q", listClient)}
		}
		if listKind != "" && listKind != "plugin" && listKind != "mcp" && listKind != "skill" {
			return nil, &inputError{err: fmt.Errorf("invalid extension kind %q", listKind)}
		}
		values, err := extension.List(ctx, s)
		if err != nil {
			return nil, err
		}
		filtered := values[:0]
		for _, value := range values {
			if (listClient == "" || value.Client == listClient) && (listKind == "" || value.Kind == listKind) {
				filtered = append(filtered, value)
			}
		}
		return filtered, nil
	})}
	list.Flags().StringVar(&listClient, "client", "", "Filter inventory by client")
	list.Flags().StringVar(&listKind, "kind", "", "Filter inventory by kind")
	cmd.AddCommand(scan, list,
		&cobra.Command{Use: "show <id>", Args: exactArgs(1), RunE: withExtensions(opts.openQueryStore, func(ctx context.Context, s *store.Store, _, _ string, args []string) (any, error) {
			return extension.Show(ctx, s, args[0])
		})},
		&cobra.Command{Use: "doctor", Args: exactArgs(0), RunE: func(command *cobra.Command, _ []string) error {
			stateRoot, err := opts.stateRoot()
			if err != nil {
				return err
			}
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			workdir, err := os.Getwd()
			if err != nil {
				return err
			}
			report, err := extension.DoctorFromStateRoot(command.Context(), stateRoot, home, workdir)
			if err != nil {
				return err
			}
			return writeResult(opts.stdout, opts.format, commandOutputName(command), report, opts.quiet)
		}},
		&cobra.Command{Use: "adopt <id>", Args: exactArgs(1), RunE: checked(opts, adoptableExtension, withExtensions(opts.openStore, func(ctx context.Context, s *store.Store, _, _ string, args []string) (any, error) {
			return extension.Adopt(ctx, s, args[0])
		}))},
		&cobra.Command{Use: "release <id>", Args: exactArgs(1), RunE: checked(opts, adoptedExtension, withExtensions(opts.openStore, func(ctx context.Context, s *store.Store, _, _ string, args []string) (any, error) {
			return withTextResource(nil, args[0]), extension.Release(ctx, s, args[0])
		}))},
		&cobra.Command{Use: "enable <id>", Args: exactArgs(1), RunE: withExtensions(opts.openQueryStore, func(ctx context.Context, s *store.Store, _, _ string, args []string) (any, error) {
			return withTextResource(nil, args[0]), extension.SetEnabled(ctx, s, args[0], true)
		})},
		&cobra.Command{Use: "disable <id>", Args: exactArgs(1), RunE: withExtensions(opts.openQueryStore, func(ctx context.Context, s *store.Store, _, _ string, args []string) (any, error) {
			return withTextResource(nil, args[0]), extension.SetEnabled(ctx, s, args[0], false)
		})},
	)
	return cmd
}

// The ordinary discovery fallback merges the known paths from both indexes.
// An isolated usage watcher may consult only the live usage checkpoints.
func usageWatchSources(ctx context.Context, database *store.Store, home string, includeSessions bool) ([]ingest.Source, error) {
	sources, err := ingest.Discover(home)
	if err != nil {
		return nil, err
	}
	var known []string
	if includeSessions {
		known = database.KnownSources(ctx)
	} else {
		rows, err := database.DB.QueryContext(ctx, "SELECT path FROM usage_source_files WHERE changed_at>=0")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				return nil, err
			}
			known = append(known, path)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// A nil PreparedSources asks Service.Inventory to discover again.
	if sources == nil {
		sources = []ingest.Source{}
	}
	return ingest.WithHidden(home, sources, known), nil
}

// Only a dual round needs both caches in advance. With a single usage
// writer the service continues to load and persist its own failure cache.
func maintenanceAccess(ctx context.Context, core, sessions *store.Store) (store.AntigravityProofAccess, error) {
	access := store.AntigravityProofAccess{Usage: core, Session: sessions, AllWriters: true}
	if sessions == nil {
		return access, nil
	}
	var err error
	access.UsageFailures, err = core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err == nil {
		access.SessionFailures, err = core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	}
	return access, err
}

func newWatchCommand(opts *commandOptions) *cobra.Command {
	var interval time.Duration
	var domainsValue string
	command := &cobra.Command{Use: "watch", Short: "Watch local sources in the foreground", Args: exactArgs(0), RunE: func(command *cobra.Command, _ []string) error {
		if opts.format == "json" {
			return &inputError{err: fmt.Errorf("watch requires text or ndjson format")}
		}
		requested := map[string]bool{}
		for _, domain := range strings.Split(domainsValue, ",") {
			domain = strings.TrimSpace(domain)
			if domain != "usage" && domain != "session" && domain != "extension" {
				return &inputError{err: fmt.Errorf("invalid watch domain %q", domain)}
			}
			requested[domain] = true
		}
		// Older state is upgraded once, before the first round. That, and
		// looking whether an interrupted upgrade was finished, is the only
		// time a watcher without the session domain touches the session
		// database.
		migrationPending := store.StateMigrationPending
		if !requested["session"] {
			migrationPending = store.CoreMigrationPending
		}
		stateDir, err := opts.upgradeState(command.Context(), migrationPending)
		if err != nil {
			return err
		}
		if !requested["session"] {
			// The upgrade is finished. A note that is left behind only makes
			// the next start look again.
			_ = store.ClearSessionUpgrade(command.Context(), stateDir)
		}
		home, err := userHomeDir()
		if err != nil {
			return err
		}
		workdir, err := os.Getwd()
		if err != nil {
			return err
		}
		extensionRoots := extensionWatchRoots(home, workdir)
		fingerprint := func(roots []string) func(context.Context) (string, error) {
			return func(context.Context) (string, error) { return watch.FingerprintRoots(roots...) }
		}
		initial, err := loadWatchFingerprints(command.Context(), stateDir)
		if err != nil {
			return err
		}
		var database *store.Store
		openCore := func(ctx context.Context) error {
			if database != nil {
				return nil
			}
			database, err = store.Open(ctx, stateDir)
			return err
		}
		defer func() {
			if database != nil {
				_ = database.Close()
			}
		}()
		filtered := watch.SourceSet{}
		// Snapshots precede the lock. Only a changed session fingerprint
		// authorizes opening a new writable index for this poll.
		sessionCheckpoint := initial["session"]
		var sessionChanged bool
		var proofs *store.AntigravityProofRound
		var access store.AntigravityProofAccess
		var sessions *store.Store
		var sessionOpenErr error
		bind := func(ctx context.Context, domain ingest.AntigravityProofDomain) error {
			if proofs == nil {
				if err := openCore(ctx); err != nil {
					return err
				}
				if sessionChanged {
					sessions, sessionOpenErr = store.OpenSessions(ctx, stateDir)
				} else if requested["session"] {
					// The session snapshot already permits this read. Never
					// create or migrate a peer just to catch usage up.
					sessions, _ = store.OpenSessionsReadOnly(ctx, stateDir)
				}
				var err error
				access, err = maintenanceAccess(ctx, database, sessions)
				if err != nil {
					return err
				}
				proofs = scanruntime.BindScanPublications(ctx, stateDir, access)
			}
			if domain == ingest.AntigravityProofSession && sessionOpenErr != nil {
				return sessionOpenErr
			}
			if proofs.Store(domain) == nil {
				return store.ErrAntigravityProofUnavailable
			}
			return nil
		}
		var usageInventory usage.Inventory
		var usageSources []ingest.Source
		var usageCheckpoint map[string]string
		var databases *scanruntime.HeldDatabases
		if requested["usage"] {
			databases = scanruntime.NewHeldDatabases(stateDir, home)
			filtered = append(filtered, watch.Source{Domain: "usage", Snapshot: func(ctx context.Context) (string, error) {
				if err := openCore(ctx); err != nil {
					return "", err
				}
				observed := databases.Observe()
				files, native, err := observeStableInventory(ctx, home, func() (string, error) {
					var inventoryErr error
					usageSources, inventoryErr = usageWatchSources(ctx, database, home, requested["session"])
					if inventoryErr != nil {
						return "", inventoryErr
					}
					service := usage.New(database, home)
					service.PreparedSources = usageSources
					usageInventory, inventoryErr = service.Inventory(ctx)
					return usageInventory.Fingerprint, inventoryErr
				})
				usageCheckpoint = map[string]string{usage.WatchFingerprint: files, usage.AntigravityWatchFingerprint: native, usage.OpenCodeWatchFingerprint: observed}
				return files + native + observed, err
			}, Scan: func(ctx context.Context) (int, error) {
				if err := bind(ctx, ingest.AntigravityProofUsage); err != nil {
					return 0, err
				}
				service := usage.New(database, home)
				service.PreparedSources, service.Failures, service.ProofRound = usageSources, access.UsageFailures, proofs
				result, scanErr := service.ScanInventory(ctx, usageInventory)
				if service.Failures != nil && (scanErr == nil || ingest.IsSourceReadError(scanErr)) {
					if err := database.SaveSourceFailures(ctx, ingest.ConsumerUsage, service.Failures, usageSources); err != nil {
						return 0, err
					}
				}
				if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
					return 0, scanErr
				}
				more, databaseErr := databases.Scan(ctx, scanruntime.HeldScan{Core: database, Sources: usageSources, Failures: access.UsageFailures, Proofs: proofs})
				if databaseErr != nil && !ingest.IsSourceReadError(databaseErr) {
					return 0, databaseErr
				}
				changes := 0
				for _, key := range []string{"imported", "updated", "removed"} {
					changes += result[key] + more[key]
				}
				return changes, errors.Join(scanErr, databaseErr)
			}})
		}
		if requested["session"] {
			var sessionInventory []ingest.Source
			var inventoryFingerprint, native string
			filtered = append(filtered, watch.Source{Domain: "session", Snapshot: func(ctx context.Context) (string, error) {
				var observeErr error
				inventoryFingerprint, native, observeErr = observeStableInventory(ctx, home, func() (string, error) {
					var discoverErr error
					sessionInventory, discoverErr = discoverSessionInventory(home)
					if discoverErr != nil {
						return "", discoverErr
					}
					sessionInventory = ingest.WithHidden(home, sessionInventory, store.KnownSources(ctx, stateDir))
					return session.InventoryFingerprint(home, sessionInventory), nil
				})
				if observeErr != nil {
					return "", observeErr
				}
				current, err := sessionWatchFingerprintFromRaw(ctx, stateDir, inventoryFingerprint+native)
				sessionChanged = current != sessionCheckpoint
				return current, err
			}, Scan: func(ctx context.Context) (int, error) {
				// Pending work is never acknowledged, even if the next
				// observation returns to an earlier fingerprint.
				sessionCheckpoint = ""
				if err := bind(ctx, ingest.AntigravityProofSession); err != nil {
					return 0, err
				}
				failures := access.SessionFailures
				result, scanErr := session.ScanWithOptions(ctx, sessions.DB, home, session.ScanOptions{
					PreparedSources: sessionInventory, Failures: failures, ProofRound: proofs,
				})
				if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
					return 0, scanErr
				}
				if err := database.SaveSourceFailures(ctx, ingest.ConsumerSession, failures, sessionInventory); err != nil {
					return 0, err
				}
				// Numerical ownership may remain pending while readable sessions
				// are classified. The watcher retries without acknowledging it.
				_, settleErr := telemetry.SettleAndProject(ctx, database, sessions, time.Now(), usage.New(database, home).PrepareSourceIdentities)
				if settleErr != nil && !errors.Is(settleErr, store.ErrTelemetrySourceIdentityPending) {
					return 0, settleErr
				}
				classified, err := sessionorigin.Reconcile(ctx, database, sessions, sessionorigin.ReconcileOptions{StateRoot: stateDir, Home: home})
				if err != nil {
					return 0, err
				}
				if settleErr != nil {
					return result.Documents + result.Removed, settleErr
				}
				if ingest.NeedsRetry(scanErr) {
					return result.Documents + result.Removed, scanErr
				}
				checkpoint, checkpointErr := sessionCheckpointFingerprintFromRaw(ctx, sessions, inventoryFingerprint)
				if checkpointErr == nil {
					checkpointErr = database.SettleCheckpoint(ctx, map[string]string{"watch.fingerprint.session": classified.Checkpoint(checkpoint), sessionorigin.AntigravityWatchFingerprint: native})
				}
				if checkpointErr != nil {
					return 0, checkpointErr
				}
				return result.Documents + result.Removed, scanErr
			}, PostScanFingerprint: func(ctx context.Context, _ string) (string, error) {
				checkpoint, err := persistedSessionWatchFingerprint(ctx, stateDir)
				sessionCheckpoint = checkpoint
				return checkpoint, err
			}})
		}
		if requested["extension"] {
			filtered = append(filtered, watch.Source{Domain: "extension", Snapshot: fingerprint(extensionRoots), Scan: func(ctx context.Context) (int, error) {
				if err := openCore(ctx); err != nil {
					return 0, err
				}
				result, scanErr := extension.Scan(ctx, database, home, workdir)
				return result.Added + result.Updated + result.Removed, scanErr
			}})
		}
		service := watch.Service{
			StateRoot:           stateDir,
			InitialFingerprints: initial,
			Sources:             filtered,
			Lock: func(ctx context.Context) (func() error, error) {
				acquire := scanruntime.AcquireCoreMaintenance
				if requested["session"] {
					acquire = scanruntime.AcquireMaintenance
				}
				release, err := acquire(ctx, stateDir, 0)
				if err != nil {
					return nil, err
				}
				return func() error {
					proofs.Close()
					proofs = nil
					access = store.AntigravityProofAccess{}
					if sessions != nil {
						_ = sessions.Close()
						sessions = nil
					}
					sessionOpenErr = nil
					return release()
				}, nil
			},
			PersistFingerprint: func(ctx context.Context, domain, value string) error {
				if err := openCore(ctx); err != nil {
					return err
				}
				switch domain {
				case "usage":
					if databases.Gone() {
						return database.SettleCheckpoint(ctx, usageCheckpoint, usage.OpenCodeWatchFingerprint)
					}
					return database.SettleCheckpoint(ctx, usageCheckpoint)
				case "session":
					// Its scan kept the parts of the checkpoint already.
					return nil
				}
				return persistWatchFingerprint(ctx, database, domain, value)
			},
		}
		ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		encoder := json.NewEncoder(opts.stdout)
		return service.Run(ctx, interval, func(event watch.Event) error {
			if opts.format == "ndjson" {
				return encoder.Encode(event)
			}
			return renderWatchText(opts.stdout, event)
		})
	}}
	command.Flags().DurationVar(&interval, "interval", time.Minute, "Polling interval")
	command.Flags().StringVar(&domainsValue, "domains", "usage,session,extension", "Comma-separated domains to watch")
	return command
}

// watchSnapshotAttempts bounds how often one poll re-observes its inventory
// while the native sources keep changing underneath it.
const watchSnapshotAttempts = 3

// observeStableInventory returns the inventory fingerprint and the native
// Antigravity fingerprint, both describing the sources as they were for
// the inventory that observe left in the caller's variables. The native
// fingerprint brackets observe: when it differs before and after, a source
// changed during the observation, so the inventory is observed again rather
// than scanned together with a fingerprint it does not match. After the last
// attempt the last inventory is returned with the native fingerprint taken
// before it was observed: that value no longer matches the sources, so the next
// poll detects a difference and scans again instead of acknowledging native
// state the inventory may not have seen.
func observeStableInventory(ctx context.Context, home string, observe func() (string, error)) (inventory, before string, err error) {
	for attempt := 0; attempt < watchSnapshotAttempts; attempt++ {
		if before, err = watch.AntigravityFingerprint(ctx, home); err != nil {
			return "", "", err
		}
		if inventory, err = observe(); err != nil {
			return "", "", err
		}
		after, err := watch.AntigravityFingerprint(ctx, home)
		if err != nil {
			return "", "", err
		}
		if after == before {
			break
		}
	}
	return inventory, before, nil
}

func persistWatchFingerprint(ctx context.Context, database *store.Store, domain, value string) error {
	if domain == "extension" {
		err := extensionScanFingerprintPersist(ctx, database, value)
		if err != nil && !errors.Is(err, store.ErrSettingsSecureFilesFailed) {
			_ = database.SetSetting(ctx, "extension.sync_incomplete", "true")
		}
		return err
	}
	return database.SetSetting(ctx, "watch.fingerprint."+domain, value)
}

func renderWatchText(w io.Writer, event watch.Event) error {
	at := renderDisplayTimeWithZone(event.GeneratedAt)
	if event.Type == "scan_pending" {
		_, err := fmt.Fprintf(w, "%s %s scan pending (%s). Retrying automatically.\n", at, strings.Title(event.Domain), strings.ReplaceAll(event.Reason, "_", " "))
		return err
	}
	if event.Skipped {
		_, err := fmt.Fprintf(w, "%s Watch scan skipped: %s.\n", at, strings.ReplaceAll(event.Reason, "_", " "))
		return err
	}
	count := int64(event.Changes)
	labels := map[string]string{
		"usage":     countNoun(count, "usage record", "usage records"),
		"session":   countNoun(count, "session document", "session documents"),
		"extension": countNoun(count, "extension inventory entry", "extension inventory entries"),
	}
	label := labels[event.Domain]
	if label == "" {
		label = event.Domain
	}
	unread := ""
	if event.Reason == "source_unreadable" {
		unread = " Some sources could not be read."
	}
	_, err := fmt.Fprintf(w, "%s %s scan completed: %d %s changed.%s\n", at, strings.Title(event.Domain), event.Changes, label, unread)
	return err
}

func extensionWatchRoots(home, workdir string) []string {
	return []string{filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".codex", "plugins", "cache"), filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), filepath.Join(workdir, ".codex", "config.toml"), filepath.Join(workdir, ".codex", "skills"), filepath.Join(workdir, ".codex", "plugins"), filepath.Join(workdir, ".claude", "skills"), filepath.Join(workdir, ".mcp.json")}
}

// storedWatchFingerprint joins the parts of a domain's checkpoint as its watch
// compares them. Before they were apart, the first one held the Antigravity
// part as well, which gives the same value.
func storedWatchFingerprint(ctx context.Context, database *store.Store, domain string) (string, bool, error) {
	value, found, err := database.Setting(ctx, "watch.fingerprint."+domain)
	if err != nil || !found {
		return "", false, err
	}
	part := func(key string) string {
		var stored string
		if err == nil {
			stored, _, err = database.Setting(ctx, key)
		}
		return stored
	}
	switch domain {
	case "usage":
		value += part(usage.AntigravityWatchFingerprint) + part(usage.OpenCodeWatchFingerprint)
	case "session":
		value = sessionorigin.JoinWatchFingerprint(value, part(sessionorigin.AntigravityWatchFingerprint))
	}
	return value, err == nil, err
}

func loadWatchFingerprints(ctx context.Context, stateDir string) (map[string]string, error) {
	path := filepath.Join(stateDir, "agentdeck.sqlite3")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	} else if err != nil {
		return nil, err
	}
	database, err := store.OpenReadOnly(ctx, stateDir)
	if err != nil {
		return nil, err
	}
	defer database.Close()
	fingerprints := make(map[string]string)
	for _, domain := range []string{"usage", "session", "extension"} {
		// A read failure recorded since then is cleared by scanning again.
		if failures, err := database.LoadSourceFailures(ctx, domain); err != nil {
			return nil, err
		} else if failures.NeedsRetry() {
			continue
		}
		if domain == "usage" {
			if failures, err := database.LoadSourceFailures(ctx, store.DatabaseFailures); err != nil {
				return nil, err
			} else if failures.NeedsRetry() {
				continue
			}
		}
		if value, found, settingErr := storedWatchFingerprint(ctx, database, domain); settingErr != nil {
			return nil, settingErr
		} else if found {
			fingerprints[domain] = value
		}
	}
	return fingerprints, nil
}

func newBackupCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{Use: "backup", Short: "Manage encrypted portable backups"}
	var includeSessions bool
	create := &cobra.Command{Use: "create [path]", Args: rangeArgs(0, 1), RunE: func(command *cobra.Command, args []string) error {
		passphrase, err := readPassphrase(opts.stdin)
		if err != nil {
			return err
		}
		stateDir, err := opts.stateRoot()
		if err != nil {
			return err
		}
		// The archive holds the state in the version it has. Without a core,
		// it holds an empty new one, and an older session index follows it.
		open := store.OpenReadOnly
		if stateDatabaseAbsent(stateDir, coreDatabaseName) {
			open = store.Open
			if stateDir, err = opts.upgradedStateRoot(command.Context()); err != nil {
				return err
			}
		}
		database, err := open(command.Context(), stateDir)
		if err != nil {
			return err
		}
		defer database.Close()
		destination := ""
		if len(args) == 1 {
			destination = args[0]
		} else {
			destination = filepath.Join(stateDir, "backups", "portable", time.Now().UTC().Format("20060102T150405Z")+".adb")
		}
		manifest, err := (backup.Service{Core: database, StateRoot: stateDir, Vault: newCredentialVault(stateDir), Version: buildinfo.Version}).Create(command.Context(), destination, passphrase, includeSessions)
		if err != nil {
			return err
		}
		return writeResult(opts.stdout, opts.format, "backup.create", map[string]any{"path": destination, "manifest": manifest}, opts.quiet)
	}}
	create.Flags().BoolVar(&includeSessions, "include-sessions", false, "Include the rebuildable session index")
	list := &cobra.Command{Use: "list", Args: exactArgs(0), RunE: func(command *cobra.Command, _ []string) error {
		stateDir, err := opts.stateRoot()
		if err != nil {
			return err
		}
		values, err := backup.List(filepath.Join(stateDir, "backups", "portable"))
		if err != nil {
			return err
		}
		return writeResult(opts.stdout, opts.format, "backup.list", values)
	}}
	inspect := &cobra.Command{Use: "inspect <path>", Args: exactArgs(1), RunE: func(command *cobra.Command, args []string) error {
		passphrase, err := readPassphrase(opts.stdin)
		if err != nil {
			return err
		}
		manifest, err := (backup.Service{}).Inspect(args[0], passphrase)
		if err != nil {
			return err
		}
		return writeResult(opts.stdout, opts.format, "backup.inspect", manifest)
	}}
	restore := &cobra.Command{Use: "restore <path>", Args: exactArgs(1), RunE: func(command *cobra.Command, args []string) error {
		target, err := opts.stateRoot()
		if err != nil {
			return err
		}
		passphrase, err := readPassphrase(opts.stdin)
		if err != nil {
			return err
		}
		manifest, err := backup.Restore(command.Context(), args[0], target, passphrase, machineIdentity)
		if err != nil {
			return err
		}
		return writeResult(opts.stdout, opts.format, "backup.restore", withTextResource(manifest, args[0]), opts.quiet)
	}}
	command.AddCommand(create, list, inspect, restore)
	return command
}

func newDoctorCommand(opts *commandOptions) *cobra.Command {
	var full bool
	command := &cobra.Command{Use: "doctor", Short: "Run read-only diagnostics", Args: exactArgs(0), RunE: func(command *cobra.Command, _ []string) error {
		stateDir, err := opts.stateRoot()
		if err != nil {
			var refused *platform.ErrStateOwnershipRefused
			if errors.As(err, &refused) {
				report := doctor.RefusedStateReport(full, refused.Reason)
				if command.Flags().Changed("state-dir") {
					report.ScopeRecoveryCommands("")
				}
				return writeDoctorResult(opts.stdout, opts.format, report)
			}
			return err
		}
		home, err := userHomeDir()
		if err != nil {
			return err
		}
		workdir, err := os.Getwd()
		if err != nil {
			return err
		}
		report, err := (doctor.Service{StateRoot: stateDir, Home: home, Workdir: workdir, Vault: newCredentialVault(stateDir), RegistrationProbe: doctorRegistrationProbe, Now: commandNow}).Check(command.Context(), full)
		if err != nil {
			return err
		}
		if command.Flags().Changed("state-dir") {
			report.ScopeRecoveryCommands(stateDir)
		}
		return writeDoctorResult(opts.stdout, opts.format, report)
	}}
	command.Flags().BoolVar(&full, "full", false, "Run full integrity and source checks")
	return command
}

func newUsageHookCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{Use: "hook", Short: "Manage runtime attribution hooks", Args: exactArgs(0)}
	command.AddCommand(
		newUsageHookLifecycleCommand(opts, "setup"),
		newUsageHookLifecycleCommand(opts, "status"),
		newUsageHookLifecycleCommand(opts, "remove"),
		newUsageHookEventCommand(opts),
	)
	return command
}

func newUsageHookLifecycleCommand(opts *commandOptions, operation string) *cobra.Command {
	var clientValue string
	var client usagehook.Client
	command := &cobra.Command{
		Use:  operation,
		Args: cobra.NoArgs,
		PreRunE: func(_ *cobra.Command, _ []string) error {
			if opts.format != "text" && opts.format != "json" {
				return &inputError{err: fmt.Errorf("usage hook %s supports only text or json format", operation)}
			}
			parsed, err := usagehook.ParseClient(clientValue)
			if err != nil {
				return &inputError{err: err}
			}
			client = parsed
			return nil
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return runUsageHookLifecycle(command.Context(), opts, operation, client)
		},
	}
	command.Flags().StringVar(&clientValue, "client", "all", "Client configuration: codex, claude, or all")
	return command
}

func newUsageHookEventCommand(opts *commandOptions) *cobra.Command {
	var client usagehook.Client
	return &cobra.Command{
		Use:   "event <codex|claude>",
		Short: "Handle one runtime attribution hook event",
		Long: argumentHelp(
			"Read one bounded Codex or Claude hook event from stdin, remain silent, and fail open for the client.",
			" codex|claude Client that invoked the hook.",
		),
		Example: " agentdeck usage hook event codex\n agentdeck usage hook event claude",
		Hidden:  true,
		Args:    exactArgs(1),
		PreRunE: func(_ *cobra.Command, args []string) error {
			if opts.format != "text" {
				return &inputError{err: errors.New("usage hook event requires text format")}
			}
			parsed, err := usagehook.ParseClient(args[0])
			if err != nil || parsed == usagehook.ClientAll {
				if err == nil {
					err = errors.New("usage hook event requires codex or claude client")
				}
				return &inputError{err: err}
			}
			client = parsed
			return nil
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return runUsageHookEvent(command.Context(), opts, client)
		},
	}
}

func runUsageHookLifecycle(ctx context.Context, opts *commandOptions, operation string, client usagehook.Client) error {
	home, err := userHomeDir()
	if err != nil {
		return err
	}
	command := "agentdeck"
	if opts.stateDir != "" {
		command += " --state-dir " + shellQuote(opts.stateDir)
	}
	manager := usagehook.New(usagehook.Environment{Home: home, AgentDeckCommand: command})
	request := usagehook.Request{Client: client}
	var summary usagehook.Summary
	switch operation {
	case "setup":
		summary, err = manager.Setup(request)
	case "status":
		summary, err = manager.Status(request)
	case "remove":
		summary, err = manager.Remove(request)
	default:
		return fmt.Errorf("usage hook %s not available in build", operation)
	}
	if err != nil {
		return err
	}
	if opts.format == "json" {
		if err := writeResult(opts.stdout, opts.format, "usage.hook."+operation, summary); err != nil {
			return err
		}
	} else if err := writeUsageHookText(opts, operation, summary); err != nil {
		return err
	}
	if summary.HasFailures() {
		return fmt.Errorf("usage hook %s failed for one or more clients", operation)
	}
	return nil
}

func writeUsageHookText(opts *commandOptions, operation string, summary usagehook.Summary) error {
	for _, result := range summary.Results {
		if opts.quiet && operation != "status" && result.Outcome != usagehook.OutcomeFailed {
			continue
		}
		if operation == "status" {
			if _, err := fmt.Fprintf(opts.stdout, "%s %s: %s", result.Client, result.Path, result.Configuration); err != nil {
				return err
			}
		} else if _, err := fmt.Fprintf(opts.stdout, "%s %s: %s", result.Client, result.Path, result.Outcome); err != nil {
			return err
		}
		if result.Error != "" {
			if _, err := fmt.Fprintf(opts.stdout, " (%s)", result.Error); err != nil {
				return err
			}
		}
		if result.Guidance != "" && (!opts.quiet || operation == "status") {
			if _, err := fmt.Fprintf(opts.stdout, "\n  guidance: %s", result.Guidance); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(opts.stdout); err != nil {
			return err
		}
	}
	return nil
}

// A Hook that finds older state upgrades it while the client waits. These
// bound how long it waits for another program first, well below what the
// clients allow a Hook without its own timeout: 600 seconds in Codex and
// Claude, but only 1.5 seconds for Claude's SessionEnd. The upgrade itself is
// not cut short, and one that the client ends is finished by the next writer.
var (
	hookUpgradeWait    = 2 * time.Minute
	hookSessionEndWait = time.Second
)

// upgradeForHook upgrades older state, waiting for other programs until
// deadline, and returns the root when the event may be stored below it: there
// was nothing to upgrade, the upgrade completed, or it failed here because
// another program completed it. After any other failure the event is lost, and
// the pair is left as the failure left it for the next writer.
func (o *commandOptions) upgradeForHook(ctx context.Context, deadline time.Time) (root string, ok bool) {
	root, err := o.stateRoot()
	if err != nil {
		return "", false
	}
	pending, err := store.StateMigrationPending(ctx, root)
	var ahead *store.SchemaAhead
	if errors.As(err, &ahead) {
		// Opening a newer core records the refusal; an older one is kept from
		// the write by its version.
		older, err := store.CoreIsOlder(ctx, root)
		return root, err == nil && !older
	}
	if err != nil || !pending {
		return root, err == nil
	}
	upgradeErr := installation.FinishStateMigrationBefore(ctx, root, o.ownershipPredates, deadline)
	o.stateRootResolved = false
	if resolved, err := o.stateRoot(); err != nil || resolved != root {
		return "", false
	}
	if upgradeErr == nil {
		return root, true
	}
	pending, err = store.StateMigrationPending(ctx, root)
	return root, err == nil && !pending && store.CheckStatePair(ctx, root) == nil
}

// recordsHookEvent reports whether an accepted event is one that is stored.
func recordsHookEvent(home string, client usagehook.Client, event usagehook.Event) bool {
	switch event.Name {
	case "ConfigChange":
		return managedClaudeConfigChange(home, event)
	case "SessionStart":
		return validHookTranscript(home, client, event)
	}
	return true
}

func runUsageHookEvent(ctx context.Context, opts *commandOptions, client usagehook.Client) error {
	started := time.Now()
	contents, err := io.ReadAll(io.LimitReader(opts.stdin, usagehook.MaxEventBytes+1))
	if err != nil || len(contents) > usagehook.MaxEventBytes {
		// Hook delivery is fail-open: malformed or oversized client input must
		// never prevent the client from starting, resuming, or exiting.
		return nil
	}
	if !usagehook.AdmitsHost(client, os.Getenv, contents) {
		return nil
	}
	event, parseErr := usagehook.ParseEvent(client, contents)
	if parseErr != nil {
		return nil
	}
	home, homeErr := userHomeDir()
	if homeErr != nil || !recordsHookEvent(home, client, event) {
		return nil
	}
	wait := hookUpgradeWait
	if event.Name == "SessionEnd" {
		wait = hookSessionEndWait
	}
	deadline := started.Add(wait)
	defer platform.LimitOwnershipWait(deadline)()
	stateRoot, ok := opts.upgradeForHook(ctx, deadline)
	if !ok {
		return nil
	}
	database, openErr := store.OpenBefore(ctx, stateRoot, deadline)
	if openErr != nil {
		var ahead *store.SchemaAhead
		if errors.As(openErr, &ahead) {
			_ = hookrefusal.Write(stateRoot, ahead.Stored, ahead.Supported)
		}
		return nil
	}
	defer database.Close()
	if event.Name == "ConfigChange" {
		deliveryID, idErr := newHookDeliveryID()
		if idErr != nil {
			return nil
		}
		_ = reconcileClaudeConfigChange(ctx, database, home, event.SessionID, deliveryID)
		return nil
	}
	deliveryID, idErr := newHookDeliveryID()
	if idErr != nil {
		return nil
	}
	delivery := usage.HookDelivery{Client: string(client), SessionID: event.SessionID, HookEvent: event.Name, Source: event.Source, DeliveryID: deliveryID}
	if event.Name == "SessionStart" && event.Source != "compact" {
		snapshot, snapErr := database.CurrentProviderSnapshot(ctx, string(client))
		if snapErr == nil {
			delivery.HasSelection = true
			delivery.Selection = snapshot
		} else if !errors.Is(snapErr, sql.ErrNoRows) {
			return nil
		}
	}
	_ = usage.New(database, home).RecordHookDelivery(ctx, delivery)
	return nil
}

func newHookDeliveryID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func managedClaudeConfigChange(home string, event usagehook.Event) bool {
	return event.Source == "user_settings" && filepath.Clean(event.ConfigPath) == filepath.Join(home, ".claude", "settings.json")
}

// reconcileClaudeConfigChange checks whether the managed settings file
// matches the completed provider selection. A match is a fact about the file
// on disk, not about which credential the running Claude session that
// triggered this Hook is currently presenting: after key replacement or
// removal, the two can differ indefinitely, because a match proves the write
// completed, not that any running session re-authenticated.
func reconcileClaudeConfigChange(ctx context.Context, database *store.Store, home, sessionID, deliveryID string) error {
	const attempts = 3
	const delay = 25 * time.Millisecond
	configPath := filepath.Join(home, ".claude", "settings.json")
	service := usage.New(database, home)
	var lastConfigErr error
	inspectedConfig := false
	// The completed selection is a separate observation from the settings
	// document. When the provider snapshot read succeeds and only the
	// settings read fails, the selection is still a fact this reconcile
	// observed, so it is kept for the indeterminate delivery below rather
	// than discarded with the unreadable settings.
	var observedSelection store.ProviderSnapshot
	hasObservedSelection := false
	for attempt := 0; attempt < attempts; attempt++ {
		snapshot, err := database.CurrentProviderSnapshot(ctx, "claude")
		if err == nil {
			observedSelection = snapshot
			hasObservedSelection = true
			// One parsed settings snapshot per attempt: the match evaluation
			// and the conflict scan both read this same in-memory document,
			// so a file change between them cannot pair a match from one
			// state with a clean conflict scan from another.
			settings, settingsErr := provider.ReadClaudeSettingsSnapshot(configPath)
			if settingsErr != nil {
				lastConfigErr = settingsErr
			} else {
				inspectedConfig = true
				lastConfigErr = nil
				if settings.Matches(snapshot) {
					matched := true
					settingsChangedAt := ""
					if mtime := settings.Mtime(); !mtime.IsZero() {
						settingsChangedAt = mtime.Format(time.RFC3339Nano)
					}
					return service.RecordHookDelivery(ctx, usage.HookDelivery{
						Client: "claude", SessionID: sessionID, HookEvent: "ConfigChange", Source: "user_settings",
						DeliveryID: deliveryID, ConfigMatched: &matched, HasSelection: true, Selection: snapshot,
						ConflictSources: settings.Conflicts(), SettingsChangedAt: settingsChangedAt,
					})
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if attempt+1 < attempts {
			sleepForHookReconciliation(delay)
		}
	}
	if lastConfigErr != nil && !inspectedConfig {
		// Every attempt failed to read or parse the settings snapshot. The
		// accepted delivery is still observed, not silently dropped: it
		// classifies indeterminate and writes no route, while still carrying
		// the completed selection this reconcile did read, so the observation
		// records what was observed as well as what stayed undetermined. This
		// does not propagate lastConfigErr, keeping the Hook fail-open exactly
		// as a confirmed mismatch does.
		return service.RecordHookDelivery(ctx, usage.HookDelivery{
			Client: "claude", SessionID: sessionID, HookEvent: "ConfigChange", Source: "user_settings",
			DeliveryID: deliveryID, SettingsUnreadable: true,
			HasSelection: hasObservedSelection, Selection: observedSelection,
		})
	}
	mismatched := false
	return service.RecordHookDelivery(ctx, usage.HookDelivery{
		Client: "claude", SessionID: sessionID, HookEvent: "ConfigChange", Source: "user_settings",
		DeliveryID: deliveryID, ConfigMatched: &mismatched,
	})
}

func validHookTranscript(home string, client usagehook.Client, event usagehook.Event) bool {
	if event.TranscriptPath == "" || !strings.Contains(filepath.Base(event.TranscriptPath), event.SessionID) {
		return false
	}
	root := filepath.Join(home, ".codex", "sessions")
	if client == usagehook.ClientClaude {
		root = filepath.Join(home, ".claude", "projects")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	info, err := os.Lstat(event.TranscriptPath)
	var resolvedPath string
	switch {
	case err == nil:
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		resolvedPath, err = filepath.EvalSymlinks(event.TranscriptPath)
	case client == usagehook.ClientClaude && claudeSourceStartsTranscript(event.Source) && errors.Is(err, os.ErrNotExist):
		resolvedPath, err = resolveWithinExistingAncestor(event.TranscriptPath)
	default:
		return false
	}
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(resolvedRoot, resolvedPath)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// claudeSourceStartsTranscript reports whether a Claude SessionStart source
// begins a session with a new id and a transcript Claude has not written yet.
// The hook fires before that file exists, so these sources are admitted by
// resolved path instead of by stat. resume names an already written
// transcript, and compact continues the current session without a route, so
// neither belongs here: for them a missing file is a mismatch, not timing.
func claudeSourceStartsTranscript(source string) bool {
	switch source {
	case "startup", "clear", "fork":
		return true
	default:
		return false
	}
}

// resolveWithinExistingAncestor resolves a path whose leaf, and possibly whose
// directories, do not exist yet. A brand-new project has its
// ~/.claude/projects/<project>/ directory created together with the first
// transcript rather than before it, so resolving only the immediate parent
// fails on that session. Walking up to the nearest existing ancestor and
// rejoining the remainder keeps the symlink containment check meaningful --
// every component that does exist is still resolved -- without requiring the
// leaf to be there.
//
// Whether a component is absent is decided by Lstat, never by EvalSymlinks:
// a dangling symlink is a component that does exist, yet EvalSymlinks reports
// ErrNotExist for it too. Stepping over one would rejoin its name lexically
// and let the containment check pass on a path that resolves outside the root
// the moment its target appears. So an existing component must resolve or the
// path is rejected; only a component Lstat itself cannot find is treated as
// not created yet.
func resolveWithinExistingAncestor(path string) (string, error) {
	remainder := make([]string, 0, 4)
	current := path
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return "", os.ErrNotExist
		}
		remainder = append([]string{filepath.Base(current)}, remainder...)
		if _, err := os.Lstat(parent); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			current = parent
			continue
		}
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return "", err
		}
		return filepath.Join(append([]string{resolved}, remainder...)...), nil
	}
}

func openUsageReportStore(ctx context.Context, opts *commandOptions, storedOnly bool) (*store.Store, error) {
	root, err := opts.stateRoot()
	if err != nil {
		return nil, err
	}
	database, err := store.OpenReadOnly(ctx, root)
	if storedOnly || errors.Is(err, store.ErrSchemaAhead) || ctx.Err() != nil {
		return database, err
	}
	if err == nil {
		version, versionErr := database.SchemaVersion(ctx)
		if versionErr != nil {
			return nil, errors.Join(versionErr, database.Close())
		}
		opts.readsOlderState = version < store.CurrentSchemaVersion
		return database, nil
	}
	// An ordinary report still initializes a fresh root.
	database, _, err = opts.openQueryStore(ctx)
	return database, err
}

func newUsageCommand(opts *commandOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "usage", Short: "Inspect usage and pricing"}
	var statsInteractive bool
	// A report that scans first upgrades older state, once check has accepted
	// its input. One without a check only reads what is stored.
	withUsage := func(check func([]string) error, run func(context.Context, *usage.Service, *store.Store, []string) (any, bool, []string, error)) func(*cobra.Command, []string) error {
		return func(command *cobra.Command, args []string) error {
			if command.Name() == "stats" && statsInteractive && opts.format != "text" {
				return &inputError{err: errors.New("usage stats --interactive requires text output")}
			}
			if command.Name() == "stats" && statsInteractive {
				if _, _, err := usageStatsInteractiveTerminal(opts.stdin, opts.stdout); err != nil {
					return &inputError{err: err}
				}
			}
			storedOnly, _ := command.Flags().GetBool("no-scan")
			scanning := check != nil && !storedOnly
			var scanErr error
			if check != nil {
				if err := check(args); err != nil {
					return err
				}
			}
			progress := newUsageProgress(opts.stderr, opts.quiet)
			if scanning {
				if _, err := opts.scanStateRoot(command.Context()); err != nil {
					return err
				}
				// Only the admitted scan may initialize a missing core. On
				// failure an existing report may still show committed data.
				_, scanErr = runUsageScanRound(command.Context(), opts, progress)
			}
			database, err := openUsageReportStore(command.Context(), opts, storedOnly || scanning)
			if err != nil {
				if scanErr != nil && errors.Is(err, os.ErrNotExist) {
					return scanErr
				}
				return err
			}
			defer database.Close()
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			service := newUsageService(database, home)
			service.Progress = progress
			data, partial, warnings, err := run(command.Context(), service, database, args)
			if err != nil {
				return opts.olderStateError(err)
			}
			if scanErr != nil {
				partial = true
				warnings = append([]string{"scan_incomplete"}, warnings...)
			}
			if opts.format == "text" && !statsInteractive && usageScanIncomplete(commandOutputName(command), partial, warnings) {
				if _, err = fmt.Fprintln(opts.stderr, "Warning: "+usageWarningScanIncomplete); err != nil {
					return err
				}
			}
			if storedOnly {
				coverage, err := database.ReadSourceCoverage(command.Context())
				if err != nil {
					return err
				}
				if code := sourceCoverageWarning(coverage.State); code != "" {
					partial = true
					warnings = append(warnings, code)
					if opts.format == "text" {
						if _, err = fmt.Fprintf(opts.stderr, "%s: committed source coverage %s; observed through %s\n", code, coverage.State, coverage.ObservedAt); err != nil {
							return err
						}
					}
				}
			}
			renderOptions := newUsageTextRenderOptions(opts.stdout, opts.noColor)
			if command.Name() == "stats" && command.Flags().Changed("top") {
				if top, err := command.Flags().GetInt("top"); err == nil {
					renderOptions.top = &top
				}
			}
			if command.Name() == "stats" && statsInteractive {
				report, ok := data.(usage.StatsReport)
				if !ok {
					return errors.New("usage stats interactive report is unavailable")
				}
				input, output, err := usageStatsInteractiveTerminal(opts.stdin, opts.stdout)
				if err != nil {
					return &inputError{err: err}
				}
				return runUsageStatsViewer(command.Context(), input, output, report, warnings, opts.noColor, renderOptions.top)
			}
			return writeUsageEnvelope(opts.stdout, opts.format, commandOutputName(command), data, partial, warnings, opts.quiet, renderOptions)
		}
	}
	summaryPeriods := map[string]string{"daily": "today", "weekly": "week", "monthly": "month"}
	summary := &cobra.Command{Use: "summary [daily|weekly|monthly]", Args: cobra.MaximumNArgs(1), RunE: withUsage(func(args []string) error {
		if len(args) > 0 && summaryPeriods[args[0]] == "" {
			return &inputError{err: fmt.Errorf("usage summary period must be daily, weekly, or monthly")}
		}
		return nil
	}, func(ctx context.Context, s *usage.Service, _ *store.Store, args []string) (any, bool, []string, error) {
		var from, to time.Time
		if len(args) > 0 {
			var err error
			from, to, err = resolveUsageRange(ctx, s, summaryPeriods[args[0]], "", "", commandNow(), displayLocation())
			if err != nil {
				return nil, false, nil, err
			}
		}
		data, catalog, err := s.SummaryRangeWithPriceCatalog(ctx, from, to)
		return usageReportWithPriceCatalog{data: data, catalog: catalog}, false, nil, err
	})}
	summary.Flags().Bool("no-scan", false, "Use stored aggregate without scanning sources")
	var statsPeriod, statsFrom, statsTo, statsGroup, statsMetric, statsClient, statsModel, statsProvider string
	var statsActivity bool
	var statsTop int
	var statsScope sessionScopeFlag
	stats := &cobra.Command{Use: "stats", Args: cobra.NoArgs, RunE: withUsage(func([]string) error {
		if statsClient != "" && !usage.KnownUsageClient(statsClient) {
			return &inputError{err: fmt.Errorf("usage stats client must be codex, claude, antigravity or opencode")}
		}
		if statsMetric != "tokens" && statsMetric != "cost" && statsMetric != "sessions" {
			return &inputError{err: fmt.Errorf("usage stats metric must be tokens, cost, or sessions")}
		}
		if statsActivity && statsModel == "" {
			return &inputError{err: fmt.Errorf("usage stats --activity requires --model")}
		}
		if statsTop < 0 {
			return &inputError{err: fmt.Errorf("usage stats --top must be zero or positive")}
		}
		if err := validateUsageRange(statsPeriod, statsFrom, statsTo); err != nil {
			return err
		}
		if !slices.Contains([]string{"auto", "hour", "day", "week", "month"}, statsGroup) {
			return &inputError{err: fmt.Errorf("usage stats group-by must be auto, hour, day, week, or month")}
		}
		return nil
	}, func(ctx context.Context, s *usage.Service, database *store.Store, _ []string) (any, bool, []string, error) {
		now := commandNow()
		location := displayLocation()
		from, to, err := resolveUsageRange(ctx, s, statsPeriod, statsFrom, statsTo, now, location)
		if err != nil {
			return nil, false, nil, err
		}
		group := statsGroup
		if group == "auto" {
			group = automaticUsageGroup(from, to)
		}
		options := usage.StatsOptions{From: from, To: to, GroupBy: group, Metric: statsMetric, Client: statsClient, Model: statsModel, Provider: statsProvider, Timezone: displayTimezoneName(location, now), Location: location, Activity: statsActivity}
		if statsInteractive {
			data, err := s.Stats(ctx, options)
			if err == nil && statsClient == openCodeClient {
				data.Warnings = append(data.Warnings, usageWarningWorkSignals)
			}
			return data, false, data.Warnings, err
		}
		data, catalog, err := s.StatsWithPriceCatalog(ctx, options)
		if err != nil {
			return nil, false, nil, err
		}
		if statsClient == openCodeClient {
			// No session of OpenCode is classified, so there is no selection to
			// make and no signal to query.
			data.Warnings = append(data.Warnings, usageWarningWorkSignals)
			return usageReportWithPriceCatalog{data: data, catalog: catalog}, false, data.Warnings, nil
		}
		// The scope selects only the work-analysis signals; totals,
		// tokens and costs stay all and are labeled separately.
		scope, source, requested := statsScope.resolve(opts.format)
		meta := newSessionSelectionMeta(scope, source, requested)
		meta.usageScope = sessionorigin.ScopeAll
		signals, err := scopedSignals(ctx, opts, database, scope, statsClient, usageSelectionWindow(statsPeriod, statsFrom, from, to), meta, func(ctx context.Context, sessions *usage.SessionFilter) (usage.SignalReport, error) {
			return s.Signals(ctx, usage.SignalOptions{Period: statsPeriod, From: from, To: to, Client: statsClient, Sessions: sessions})
		})
		if err != nil {
			return nil, false, nil, err
		}
		data.Signals = &signals
		result := usageReportWithPriceCatalog{data: withSessionSelection{data: data, meta: meta}, catalog: catalog}
		return result, false, data.Warnings, nil
	})}
	addSessionScopeFlag(stats, &statsScope)
	stats.Flags().StringVar(&statsPeriod, "period", "7d", "Range: today, 7d, 30d, week, month, 6m, or all")
	stats.Flags().StringVar(&statsFrom, "from", "", "Local start date in YYYY-MM-DD")
	stats.Flags().StringVar(&statsTo, "to", "", "Inclusive local end date in YYYY-MM-DD")
	stats.Flags().StringVar(&statsGroup, "group-by", "auto", "Buckets: auto, hour, day, week, or month")
	stats.Flags().StringVar(&statsMetric, "metric", "tokens", "Trend metric: tokens, cost, or sessions")
	stats.Flags().StringVar(&statsClient, "client", "", "Filter by codex, claude, antigravity or opencode")
	stats.Flags().StringVar(&statsModel, "model", "", "Filter by exact model name")
	stats.Flags().StringVar(&statsProvider, "provider", "", "Open-set exact runtime provider; values are not enumerated; unknown selects unattributed events; with --client opencode, the exact native provider ID")
	stats.Flags().BoolVar(&statsActivity, "activity", false, "Show safe activity and tool summaries for the selected model")
	stats.Flags().Bool("no-scan", false, "Use stored aggregate without scanning sources")
	stats.Flags().BoolVar(&statsInteractive, "interactive", false, "Open a read-only terminal usage viewer")
	stats.Flags().IntVar(&statsTop, "top", 0, "Text-list cap for MODELS/PROVIDERS/UNPRICED MODELS/per-model CACHE/cache sessions: unset keeps each section's default cap, 0 shows every row, N overrides the cap to N. TREND, CLIENTS and the UNPRICED line are unaffected; --format json always has every row.")
	var signalsPeriod, signalsClient, signalsActivity string
	var signalsKinds []string
	var signalsSub bool
	var signalsScope sessionScopeFlag
	signals := &cobra.Command{Use: "signals", Short: "Show activity, workflow, and tooling signals", Args: cobra.NoArgs, RunE: withUsage(func([]string) error {
		if signalsClient != "" && !sessionorigin.KnownClient(signalsClient) {
			return &inputError{err: fmt.Errorf("usage signals client must be codex, claude or antigravity")}
		}
		if signalsActivity != "" && !usage.ValidActivityFilter(signalsActivity) {
			return &inputError{err: fmt.Errorf("usage signals activity must be a documented category or subcategory")}
		}
		for _, kind := range signalsKinds {
			if kind != "activity" && kind != "workflow" && kind != "tooling" {
				return errors.New("usage signals kind must be activity, workflow, or tooling")
			}
		}
		return validateUsageRange(signalsPeriod, "", "")
	}, func(ctx context.Context, s *usage.Service, database *store.Store, _ []string) (any, bool, []string, error) {
		now := time.Now()
		from, to, err := resolveUsageRange(ctx, s, signalsPeriod, "", "", now, displayLocation())
		if err != nil {
			return nil, false, nil, err
		}
		scope, source, requested := signalsScope.resolve(opts.format)
		meta := newSessionSelectionMeta(scope, source, requested)
		data, err := scopedSignals(ctx, opts, database, scope, signalsClient, usageSelectionWindow(signalsPeriod, "", from, to), meta, func(ctx context.Context, sessions *usage.SessionFilter) (usage.SignalReport, error) {
			return s.Signals(ctx, usage.SignalOptions{
				Period: signalsPeriod, From: from, To: to, Client: signalsClient,
				Kinds: signalsKinds, Activity: signalsActivity, IncludeSub: signalsSub || signalsActivity != "", Sessions: sessions,
			})
		})
		if err != nil {
			return nil, false, nil, err
		}
		return withSessionSelection{data: data, meta: meta}, false, nil, nil
	})}
	addSessionScopeFlag(signals, &signalsScope)
	signals.Flags().StringVar(&signalsPeriod, "period", "7d", "Range: today, 7d, 30d, week, month, 6m, or all")
	signals.Flags().StringVar(&signalsClient, "client", "", "Filter by codex, claude or antigravity")
	signals.Flags().StringSliceVar(&signalsKinds, "kind", nil, "Section: activity, workflow, or tooling; repeat to select more than one")
	signals.Flags().BoolVar(&signalsSub, "sub", false, "Expand activity categories into subcategories")
	signals.Flags().StringVar(&signalsActivity, "activity", "", "Filter turns by an activity category or subcategory")
	cmd.AddCommand(
		newUsageHookCommand(opts),
		&cobra.Command{Use: "scan", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
			var issues []ingest.SourceIssue
			opts.explicitScan = true
			data, err := runUsageScanRound(command.Context(), opts, newUsageProgress(opts.stderr, opts.quiet), &issues)
			if err != nil {
				return err
			}
			return writeUsageEnvelope(opts.stdout, opts.format, commandOutputName(command), data, len(issues) != 0, sourceIssueWarnings(issues), opts.quiet, newUsageTextRenderOptions(opts.stdout, opts.noColor))
		}},
		summary,
		stats,
		signals,
		newUsageReconcileCommand(opts),
		&cobra.Command{Use: "sessions", Args: cobra.NoArgs, RunE: withUsage(nil, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
			rows, catalog, err := s.ReadSessionRowsWithPriceCatalog(ctx, usage.SessionRowsOptions{})
			if err != nil {
				return nil, false, nil, err
			}
			scope := sessionTreeScopeOf(ctx, opts)
			for index := range rows.Sessions {
				fillSessionTreeScope(rows.Sessions[index].SessionTree, scope, rows.Sessions[index].Client, rows.Sessions[index].SessionID)
			}
			return usageReportWithPriceCatalog{data: newUsageSessionsReport(rows), catalog: catalog}, rows.Partial, rows.Warnings, nil
		})},
		&cobra.Command{Use: "diagnose", Args: cobra.NoArgs, RunE: withUsage(nil, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
			data, err := s.Diagnose(ctx)
			if err != nil {
				return nil, false, nil, err
			}
			if _, pending := data["usage_evidence_conflict"]; pending {
				return data, true, []string{"source_coverage_partial"}, nil
			}
			return data, false, nil, nil
		})},
		&cobra.Command{Use: "rebuild", Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
			stateRoot, err := opts.upgradedStateRoot(command.Context())
			if err != nil {
				return err
			}
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			var data map[string]int
			var warnings []string
			err = scanruntime.WithMaintenance(command.Context(), stateRoot, 5*time.Second, func(ctx context.Context) error {
				core, err := store.Open(ctx, stateRoot)
				if err != nil {
					return err
				}
				defer core.Close()
				service := usage.New(core, home)
				sessions, _ := store.OpenSessionsReadOnly(ctx, stateRoot)
				if sessions != nil {
					defer sessions.Close()
				}
				access, err := maintenanceAccess(ctx, core, sessions)
				if err != nil {
					return err
				}
				service.ProofRound = scanruntime.BindScanPublications(ctx, stateRoot, access)
				defer service.ProofRound.Close()
				if service.ProofRound.Store(ingest.AntigravityProofUsage) == nil {
					return store.ErrAntigravityProofUnavailable
				}
				service.Failures = access.UsageFailures
				service.Progress = newUsageProgress(opts.stderr, opts.quiet)
				databases := scanruntime.NewHeldDatabases(stateRoot, home)
				service.WatchParts = map[string]string{}
				if native, err := watch.AntigravityFingerprint(ctx, home); err == nil {
					service.WatchParts[usage.AntigravityWatchFingerprint] = native
				}
				if observed := databases.Observe(); observed != "" {
					service.WatchParts[usage.OpenCodeWatchFingerprint] = observed
				}
				service.RebuildDatabases = func(ctx context.Context, sources []ingest.Source) (map[string]int, error) {
					return databases.Rebuild(ctx, scanruntime.HeldScan{Core: core, Sources: sources, Failures: access.UsageFailures, Proofs: service.ProofRound})
				}
				data, warnings, err = service.Rebuild(ctx)
				return err
			})
			if err != nil {
				return err
			}
			return writeUsageEnvelope(opts.stdout, opts.format, commandOutputName(command), data, len(warnings) > 0, warnings, opts.quiet, newUsageTextRenderOptions(opts.stdout, opts.noColor))
		}},
	)
	return cmd
}

// usageSelectionWindow is the session-selection time window of a usage
// report: the already resolved [from, to) range, labeled with its period
// unless explicit dates replaced it.
func usageSelectionWindow(period, explicitFrom string, from, to time.Time) sessionorigin.Selection {
	if explicitFrom != "" {
		period = ""
	}
	return sessionorigin.Selection{Period: period, From: from, To: to}
}

// validateUsageRange refuses what resolveUsageRange would refuse. Only the
// period "all", which is always valid, needs stored data.
func validateUsageRange(period, fromText, toText string) error {
	if period == "all" && fromText == "" && toText == "" {
		return nil
	}
	_, _, err := resolveUsageRange(context.Background(), nil, period, fromText, toText, commandNow(), nil)
	return err
}

func resolveUsageRange(ctx context.Context, service *usage.Service, period, fromText, toText string, now time.Time, location *time.Location) (time.Time, time.Time, error) {
	if location == nil {
		location = displayLocation()
	}
	now = now.In(location)
	if fromText != "" || toText != "" {
		if fromText == "" || toText == "" {
			return time.Time{}, time.Time{}, &inputError{err: fmt.Errorf("usage stats --from and --to must be provided together")}
		}
		from, err := time.ParseInLocation("2006-01-02", fromText, location)
		if err != nil {
			return time.Time{}, time.Time{}, &inputError{err: fmt.Errorf("invalid --from date %q", fromText)}
		}
		to, err := time.ParseInLocation("2006-01-02", toText, location)
		if err != nil {
			return time.Time{}, time.Time{}, &inputError{err: fmt.Errorf("invalid --to date %q", toText)}
		}
		to = to.AddDate(0, 0, 1)
		if !from.Before(to) {
			return time.Time{}, time.Time{}, &inputError{err: errors.New("usage stats --from must not be after --to")}
		}
		return from, to, nil
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	var from time.Time
	switch period {
	case "today":
		from = today
	case "7d":
		from = today.AddDate(0, 0, -6)
	case "30d":
		from = today.AddDate(0, 0, -29)
	case "week":
		from = today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	case "month":
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, location)
	case "6m":
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, location).AddDate(0, -5, 0)
	case "all":
		earliest, err := service.EarliestEventAt(ctx)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		earliestSignal, err := service.EarliestSignalAt(ctx)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if earliestSignal != nil && (earliest == nil || earliestSignal.Before(*earliest)) {
			earliest = earliestSignal
		}
		if earliest == nil {
			from = today
		} else {
			from = earliest.In(location)
		}
	default:
		return time.Time{}, time.Time{}, &inputError{err: fmt.Errorf("usage stats period must be today, 7d, 30d, week, month, 6m, or all")}
	}
	to := now
	if !from.Before(to) {
		to = from.AddDate(0, 0, 1)
	}
	return from, to, nil
}

func automaticUsageGroup(from, to time.Time) string {
	days := to.Sub(from).Hours() / 24
	switch {
	case days <= 2:
		return "hour"
	case days <= 90:
		return "day"
	case days <= 366:
		return "week"
	default:
		return "month"
	}
}

type displayTimeValue interface {
	string | time.Time
}

// renderDisplayTime localizes stored instants for human-readable output.
// Unparseable strings stay unchanged so presentation cannot fail a command.
func renderDisplayTime[T displayTimeValue](value T) string {
	var instant time.Time
	switch value := any(value).(type) {
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return value
		}
		instant = parsed
	case time.Time:
		instant = value
	}
	return instant.In(displayLocation()).Format("2006-01-02 15:04:05")
}

func renderDisplayTimeWithZone[T displayTimeValue](value T) string {
	if text, ok := any(value).(string); ok {
		if _, err := time.Parse(time.RFC3339Nano, text); err != nil {
			return text
		}
	}
	return renderDisplayTime(value) + " " + displayZoneName()
}

func displayTimezoneName(location *time.Location, now time.Time) string {
	if location == nil {
		location = displayLocation()
	}
	if name := location.String(); name != "" && name != "Local" {
		return name
	}
	if value, exists := os.LookupEnv("TZ"); exists {
		value = strings.TrimPrefix(value, ":")
		if value == "" {
			return "UTC"
		}
		if name := timezoneNameFromPath(value); name != "" {
			return name
		}
		if !filepath.IsAbs(value) {
			if _, err := time.LoadLocation(value); err == nil {
				return value
			}
		}
	}
	if resolved, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if name := timezoneNameFromPath(resolved); name != "" {
			return name
		}
	}
	_, offset := now.In(location).Zone()
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	return fmt.Sprintf("UTC%c%02d:%02d", sign, offset/3600, offset%3600/60)
}

func displayZoneName() string {
	location := displayLocation()
	return displayTimezoneName(location, time.Now())
}

func timezoneNameFromPath(path string) string {
	path = filepath.ToSlash(path)
	marker := "/zoneinfo/"
	index := strings.LastIndex(path, marker)
	if index < 0 || index+len(marker) == len(path) {
		return ""
	}
	return path[index+len(marker):]
}

func newPriceCommand(opts *commandOptions) *cobra.Command {
	withUsage := func(open storeOpener, run func(context.Context, *usage.Service, *store.Store, []string) (any, bool, []string, error)) func(*cobra.Command, []string) error {
		return func(command *cobra.Command, args []string) error {
			database, _, err := open(command.Context())
			if err != nil {
				return err
			}
			defer database.Close()
			home, err := userHomeDir()
			if err != nil {
				return err
			}
			data, partial, warnings, err := run(command.Context(), newUsageService(database, home), database, args)
			if err != nil {
				return opts.olderStateError(err)
			}
			return writePriceEnvelope(opts.stdout, opts.format, commandOutputName(command), data, partial, warnings, opts.quiet, opts.verbose)
		}
	}
	price := &cobra.Command{Use: "price", Short: "Manage price catalogs"}
	var listProvider, listAt string
	list := &cobra.Command{Use: "list [model]", Args: cobra.MaximumNArgs(1), RunE: withUsage(opts.openQueryStore, func(ctx context.Context, s *usage.Service, _ *store.Store, args []string) (any, bool, []string, error) {
		if listProvider != "" && !usage.ValidModelProvider(listProvider) {
			return nil, false, nil, &inputError{err: fmt.Errorf("unknown first-party price provider %q", listProvider)}
		}

		model := ""
		if len(args) == 1 {
			model = args[0]
		}
		var at *time.Time
		if listAt != "" {
			parsed, parseErr := time.Parse(time.RFC3339Nano, listAt)
			if parseErr != nil {
				parsed, parseErr = time.Parse(time.DateOnly, listAt)
			}
			if parseErr != nil {
				return nil, false, nil, &inputError{err: fmt.Errorf("price --at must be a UTC date or RFC 3339 timestamp")}
			}
			at = &parsed
		}
		prices, identities, err := s.PriceListWithIdentities(ctx, listProvider, model, at)
		return priceListResult{prices: prices, identities: identities}, false, nil, err
	})}
	list.Flags().StringVar(&listProvider, "provider", "", "Filter by first-party model provider")
	list.Flags().StringVar(&listAt, "at", "", "Tariff query date (UTC) or RFC 3339 timestamp")
	price.AddCommand(
		&cobra.Command{Use: "history", Args: cobra.NoArgs, RunE: withUsage(opts.openQueryStore, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
			data, err := s.PriceHistory(ctx)
			return data, false, nil, err
		})},
		&cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: withUsage(opts.openQueryStore, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
			data, err := s.PriceStatus(ctx)
			return data, false, nil, err
		})},
		list,
	)
	var snapshotPath string
	update := &cobra.Command{Use: "update", Args: cobra.NoArgs, RunE: withUsage(opts.openStore, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
		data, err := s.UpdateModelsDev(ctx, snapshotPath, usage.PriceHTTPClient())
		return data, false, nil, err
	})}
	update.Flags().StringVar(&snapshotPath, "file", "", "Import a local models.dev JSON or gzip snapshot")
	price.AddCommand(update)
	var override *cobra.Command
	// Everything the import refuses, it refuses before its first statement. Run
	// on an older core that is open for reading, it is therefore the check.
	importOverride := func(ctx context.Context, s *usage.Service) (any, error) {
		file, _ := override.Flags().GetString("file")
		contents, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if bytes.HasPrefix(bytes.TrimSpace(contents), []byte("{")) {
			var catalog struct {
				Version string                     `json:"catalog_version"`
				Models  map[string]json.RawMessage `json:"models"`
				Sources []struct {
					URL string `json:"url"`
				} `json:"sources"`
			}
			if err := json.Unmarshal(contents, &catalog); err != nil {
				return nil, err
			}
			var sourceURL string
			if len(catalog.Sources) > 0 {
				sourceURL = strings.TrimSpace(catalog.Sources[0].URL)
			}
			err := s.ImportOfficialCatalog(ctx, contents, sourceURL)
			return map[string]any{"version": catalog.Version, "models": len(catalog.Models)}, err
		}
		var values []usage.OfficialOverride
		if err = json.Unmarshal(contents, &values); err != nil {
			return nil, err
		}
		err = s.ImportOfficialOverrides(ctx, values)
		return map[string]any{"overrides": len(values)}, err
	}
	override = &cobra.Command{Use: "override", Args: cobra.NoArgs, RunE: checked(opts, func(ctx context.Context, core *store.Store, _ []string) error {
		_, err := importOverride(ctx, newUsageService(core, ""))
		return err
	}, withUsage(opts.openStore, func(ctx context.Context, s *usage.Service, _ *store.Store, _ []string) (any, bool, []string, error) {
		data, err := importOverride(ctx, s)
		return data, false, nil, err
	}))}
	override.Flags().String("file", "", "Official component override array or price catalog JSON")
	_ = override.MarkFlagRequired("file")
	price.AddCommand(override)
	return price
}

var runClientProcesses func(string) ([]int, error)

// commandNow is the process clock of every command that reports or records time
// through the usage service. Production reads the wall clock; tests and the
// acceptance build replace this one variable so the clock reaches the command
// instead of the machine's date (architecture B6). desktopNow and runClientNow
// follow it unless a test replaces them separately.
var commandNow = time.Now

// newUsageService builds a usage service on the process clock.
func newUsageService(database *store.Store, home string) *usage.Service {
	service := usage.New(database, home)
	service.Now = func() time.Time { return commandNow() }
	return service
}

var runClientNow = func() time.Time { return commandNow() }

func newRunCommand(opts *commandOptions) *cobra.Command {
	return &cobra.Command{Use: "run <codex|claude> -- <client arguments>", Args: func(cmd *cobra.Command, args []string) error {
		if len(args) < 1 || cmd.ArgsLenAtDash() != 1 {
			return &inputError{err: fmt.Errorf("usage: agentdeck run <codex|claude> -- <client arguments>")}
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if args[0] != "codex" && args[0] != "claude" {
			return &inputError{err: fmt.Errorf("usage: agentdeck run <codex|claude> -- <client arguments>")}
		}
		if err := opts.checkStored(cmd.Context(), func(core *store.Store) error {
			if _, err := core.CurrentProviderSnapshot(cmd.Context(), args[0]); errors.Is(err, sql.ErrNoRows) {
				return errors.New("no provider selection for client")
			}
			return nil
		}); err != nil {
			return err
		}
		database, stateRoot, err := opts.openStore(cmd.Context())
		if err != nil {
			return err
		}
		defer database.Close()
		var before []ingest.Source
		homeAtStart, homeErr := userHomeDir()
		service := usage.New(database, homeAtStart)
		if homeErr == nil {
			// The generations that prove a source unchanged when it cannot be
			// read after the run. Without them nothing is proven.
			before, _ = service.Sources(cmd.Context())
		}
		service.ClientProcesses = runClientProcesses
		service.Now = runClientNow
		runID, start, err := service.StartRun(cmd.Context(), args[0], 0)
		if err != nil {
			return err
		}
		child := exec.CommandContext(cmd.Context(), args[0], args[1:]...)
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, opts.stdout, os.Stderr
		if cwd, cwdErr := os.Getwd(); cwdErr == nil {
			projectService := provider.Service{Store: database}
			if environment, changed := projectService.RunProjectEnvironment(cmd.Context(), provider.Client(args[0]), cwd, os.Environ()); changed {
				child.Env = environment
			}
		}
		if err = child.Start(); err != nil {
			finishErr := service.FailRun(context.WithoutCancel(cmd.Context()), runID, "client_start_failed")
			return errors.Join(err, finishErr)
		}
		pidErr := service.SetRunPID(cmd.Context(), runID, child.Process.Pid)
		waitErr := child.Wait()
		cleanupCtx := context.WithoutCancel(cmd.Context())
		if lifecycleErr := errors.Join(pidErr, cmd.Context().Err()); lifecycleErr != nil {
			finishErr := service.FailRun(cleanupCtx, runID, "wrapper_cleanup_failed")
			return errors.Join(lifecycleErr, waitErr, finishErr)
		}
		home, homeErr := userHomeDir()
		if homeErr != nil {
			finishErr := service.FailRun(cleanupCtx, runID, "wrapper_cleanup_failed")
			return errors.Join(homeErr, waitErr, finishErr)
		}
		service.Home = home
		err = scanruntime.WithMaintenance(cleanupCtx, stateRoot, 5*time.Second, func(ctx context.Context) error {
			proofs := store.ReserveLocalAntigravityProofRound(ctx, stateRoot, ingest.AntigravityProofUsage)
			defer proofs.Close()
			if !proofs.BindLocal(ctx, database) {
				return store.ErrAntigravityProofUnavailable
			}
			service.ProofRound = proofs
			_, scanErr := service.Scan(ctx)
			return scanErr
		})
		if err == nil || ingest.IsSourceReadError(err) {
			err = ingest.UnprovenFailures(err, args[0], before)
		}
		if err != nil {
			finishErr := service.FailRun(cleanupCtx, runID, "wrapper_cleanup_failed")
			return errors.Join(err, waitErr, finishErr)
		}
		if err = service.EndRun(cleanupCtx, runID, args[0], start); err != nil {
			finishErr := service.FailRun(cleanupCtx, runID, "wrapper_cleanup_failed")
			return errors.Join(err, waitErr, finishErr)
		}
		if waitErr != nil {
			return fmt.Errorf("%s exited: %w", args[0], waitErr)
		}
		exact, reason, err := service.RunStatus(cmd.Context(), runID)
		if err != nil {
			return err
		}
		if opts.format == "json" {
			return writeResult(opts.stdout, opts.format, "run."+args[0], map[string]any{"run_id": runID, "exact": exact, "attribution": map[bool]string{true: "exact", false: "estimated"}[exact], "reason": reason})
		}
		return nil
	}}
}

func writeResult(w io.Writer, format, command string, data any, quiet ...bool) error {
	data, coverage := unwrapEnvelopeCoverage(data)
	data, selection := unwrapSessionSelection(data)
	data, resource := unwrapTextResource(data)
	if format == "json" {
		envelope := output.New(command, data, commandNow())
		coverage.apply(&envelope)
		if selection != nil {
			envelope.SessionSelection = selection
			envelope.Partial, envelope.Warnings = selection.withCoverage(envelope.Partial, envelope.Warnings)
		}
		return json.NewEncoder(w).Encode(envelope)
	}
	if format == "ndjson" {
		return &inputError{err: fmt.Errorf("ndjson format is supported only by watch")}
	}
	if command == "backup.create" {
		if len(quiet) > 0 && quiet[0] {
			return nil
		}
		return renderBackupCreateText(w, data, mutationResource(data, resource))
	}
	if isMutationCommand(command) {
		if len(quiet) > 0 && quiet[0] {
			return nil
		}
		return renderMutationText(w, command, mutationResource(data, resource))
	}
	if data != nil {
		return renderCommandText(w, command, data)
	}
	return nil
}
func writeDoctorResult(w io.Writer, format string, report doctor.Report) error {
	if format == "json" {
		envelope := output.New("doctor", report, commandNow())
		envelope.Partial = report.Partial
		if report.Partial {
			envelope.Warnings = []string{"checks_skipped"}
		}
		return json.NewEncoder(w).Encode(envelope)
	}
	if format == "ndjson" {
		return &inputError{err: fmt.Errorf("ndjson format is supported only by watch")}
	}
	if err := renderDoctorText(w, report); err != nil {
		return err
	}
	if report.Partial {
		for _, check := range report.Checks {
			if check.Name == "state" && check.Code == "state_ownership_refused" {
				_, err := fmt.Fprintln(w, "checks_skipped: the requested state directory was refused; no other diagnostics ran")
				return err
			}
		}
		_, err := fmt.Fprintln(w, "checks_skipped: remaining diagnostics require a readable core database")
		return err
	}
	return nil
}

func writeEnvelope(w io.Writer, format, command string, data any, partial bool, warnings []string, quiet ...bool) error {
	quietOutput := len(quiet) > 0 && quiet[0]
	return writeUsageEnvelope(w, format, command, data, partial, warnings, quietOutput, usageTextRenderOptions{})
}

const usageWarningScanIncomplete = "scan_incomplete"

// usageScanIncomplete reports a usage signals or stats result whose
// pre-report scan failed: the result is partial and holds the last committed
// data, which text output must say as plainly as the JSON envelope does.
func usageScanIncomplete(command string, partial bool, warnings []string) bool {
	return partial && (command == "usage.signals" || command == "usage.stats") && slices.Contains(warnings, usageWarningScanIncomplete)
}

const usageWarningPriceCatalogStale = "price_catalog_stale"

type usageReportWithPriceCatalog struct {
	data    any
	catalog usage.UsagePriceCatalog
}

func writeUsageEnvelope(w io.Writer, format, command string, data any, partial bool, warnings []string, quiet bool, renderOptions usageTextRenderOptions) error {
	var catalog *usage.UsagePriceCatalog
	if report, ok := data.(usageReportWithPriceCatalog); ok {
		data, catalog = report.data, &report.catalog
	}
	data, selection := unwrapSessionSelection(data)
	data, resource := unwrapTextResource(data)
	partial, warnings = selection.withCoverage(partial, warnings)
	if catalog != nil && catalog.State == usage.FreshnessStale {
		warnings = append(warnings, usageWarningPriceCatalogStale)
		renderOptions.priceCatalogNotice = usagePriceCatalogNotice(*catalog)
	}
	if format == "json" {
		if warnings == nil {
			warnings = []string{}
		}
		envelope := output.New(command, data, commandNow())
		envelope.Partial, envelope.Warnings = partial, warnings
		if catalog != nil {
			envelope.PriceCatalog = catalog
		}
		if selection != nil {
			envelope.SessionSelection = selection
		}
		return json.NewEncoder(w).Encode(envelope)
	}
	if selection != nil {
		if err := renderUsageSelectionScope(w, selection); err != nil {
			return err
		}
	}
	if usageScanIncomplete(command, partial, warnings) {
		// The report below is the last committed state, not this scan's.
		if _, err := fmt.Fprintln(w, "PARTIAL: "+usageWarningScanIncomplete+"\nShowing last committed data."); err != nil {
			return err
		}
	}
	if isMutationCommand(command) && quiet && !partial && len(warnings) == 0 {
		return nil
	}
	if isMutationCommand(command) && command != "usage.scan" && command != "usage.rebuild" {
		if partial {
			if _, err := fmt.Fprintf(w, "Partial %s. Some sources could not be read.\n", command); err != nil {
				return err
			}
		} else if err := renderMutationText(w, command, mutationResource(data, resource)); err != nil {
			return err
		}
	} else if err := renderUsageTextWithOptions(w, command, data, renderOptions); err != nil {
		return err
	}
	if partial && isMutationCommand(command) {
		return renderSourceWarnings(w, command, warnings)
	}
	return nil
}

type priceListResult struct {
	prices     []usage.EffectivePrice
	identities []usage.IdentityNotes
}

func writePriceEnvelope(w io.Writer, format, command string, data any, partial bool, warnings []string, quiet, verbose bool) error {
	if format == "json" {
		if warnings == nil {
			warnings = []string{}
		}
		var identities []usage.IdentityNotes
		if list, ok := data.(priceListResult); ok {
			data, identities = list.prices, list.identities
		}
		envelope := output.New(command, data, commandNow())
		if len(identities) > 0 {
			envelope.Identities = identities
		}
		envelope.Partial, envelope.Warnings = partial, warnings
		return json.NewEncoder(w).Encode(envelope)
	}
	if format == "ndjson" {
		return &inputError{err: fmt.Errorf("ndjson format is supported only by watch")}
	}
	if quiet && (command == "price.update" || command == "price.override") && !partial && len(warnings) == 0 {
		return nil
	}
	if err := renderPriceText(w, command, data, verbose); err != nil {
		return err
	}
	if len(warnings) > 0 {
		_, err := fmt.Fprintf(w, "warnings: %s\n", textList(warnings))
		return err
	}
	return nil
}

func renderPriceText(w io.Writer, command string, data any, verbose bool) error {
	switch command {
	case "price.history":
		values, ok := data.([]usage.PriceCatalog)
		if !ok {
			return fmt.Errorf("unexpected price.history result %T", data)
		}
		return renderPriceHistory(w, values, verbose)
	case "price.status":
		value, ok := data.(map[string]any)
		if !ok {
			return fmt.Errorf("unexpected price.status result %T", data)
		}
		return renderPriceStatus(w, value, verbose)
	case "price.list":
		if list, ok := data.(priceListResult); ok {
			if len(list.prices) > 0 || len(list.identities) == 0 {
				if err := renderPriceList(w, list.prices, verbose); err != nil {
					return err
				}
			}
			return renderIdentityNotes(w, list.identities, list.prices)
		}
		values, ok := data.([]usage.EffectivePrice)
		if !ok {
			return fmt.Errorf("unexpected price.list result %T", data)
		}
		return renderPriceList(w, values, verbose)
	case "price.update", "price.override":
		value, ok := data.(map[string]any)
		if !ok {
			return fmt.Errorf("unexpected %s result %T", command, data)
		}
		keys := []string{"version", "models", "overrides", "skipped", "source_url", "retrieved_at", "content_sha256"}
		rows := make([][]string, 0, len(keys))
		for _, key := range keys {
			raw, exists := value[key]
			if !exists {
				continue
			}
			textValue := fmt.Sprint(raw)
			if !verbose && (key == "commit_sha" || key == "content_sha256") {
				textValue = shortDigest(textValue)
			}
			rows = append(rows, []string{strings.ReplaceAll(key, "_", " "), textValue})
		}
		return output.WriteASCIITable(w, []string{"RESULT", "VALUE"}, rows)
	default:
		return fmt.Errorf("no price text renderer for %s (%T)", command, data)
	}
}

func shortDigest(value string) string {
	if len(value) <= 12 {
		return value
	}
	return value[:12]
}

type textResource struct {
	data     any
	resource string
}

func withTextResource(data any, resource string) textResource {
	return textResource{data: data, resource: resource}
}

func unwrapTextResource(data any) (any, string) {
	if result, ok := data.(textResource); ok {
		return result.data, result.resource
	}
	return data, ""
}

func mutationResource(data any, explicit string) string {
	if explicit != "" {
		return explicit
	}
	switch value := data.(type) {
	case store.Provider:
		return value.Name
	case store.ProviderCredential:
		return strings.Trim(value.ProviderName+"/"+value.Name, "/")
	case provider.Credential:
		return value.Name
	case extension.DTO:
		return value.ID
	case map[string]any:
		if path, ok := value["path"].(string); ok {
			return path
		}
	}
	return ""
}

func renderMutationText(w io.Writer, command, resource string) error {
	if resource == "" {
		_, err := fmt.Fprintf(w, "Completed %s.\n", command)
		return err
	}
	_, err := fmt.Fprintf(w, "Completed %s for %q.\n", command, resource)
	return err
}

func isMutationCommand(command string) bool {
	switch command {
	case "provider.add", "provider.update", "provider.remove", "provider.use", "provider.set-wrapper",
		"credential.add", "credential.update", "credential.remove",
		"usage.scan", "usage.rebuild", "price.update", "price.override",
		"session.scan", "session.exclude", "session.rebuild", "session.purge-index",
		"extension.adopt", "extension.release", "extension.enable", "extension.disable",
		"backup.create", "backup.restore", "state.migrate":
		return true
	default:
		return false
	}
}

func renderCommandText(w io.Writer, command string, data any) error {
	switch command {
	case "provider.list":
		value, ok := data.([]provider.DefinitionResult)
		if !ok {
			return fmt.Errorf("unexpected provider.list result %T", data)
		}
		// The virtual official definition does not make an empty isolated
		// development state a configured provider inventory. JSON retains the
		// existing definition contract; installed text output is unchanged.
		if !platform.CurrentInstallation().Installed && len(value) == 1 && value[0].Definition.BuiltIn && value[0].Definition.CredentialCount == 0 {
			value = nil
		}
		if len(value) == 0 {
			_, err := fmt.Fprintln(w, "No providers.")
			return err
		}
		rows := make([][]string, 0, len(value))
		for _, item := range value {
			definition := item.Definition
			kind := "custom"
			if definition.BuiltIn {
				kind = "built-in"
			}
			clients := make([]string, 0, len(definition.Clients))
			for _, client := range definition.Clients {
				clients = append(clients, client.Client)
			}
			rows = append(rows, []string{definition.Name, kind, strings.Join(clients, ","), strconv.Itoa(definition.CredentialCount), textOrDash(wrapperCell(definition))})
		}
		return output.WriteASCIITable(w, []string{"NAME", "TYPE", "CLIENTS", "CREDENTIALS", "WRAPPER"}, rows)
	case "provider.show":
		value, ok := data.(provider.DefinitionResult)
		if !ok {
			return fmt.Errorf("unexpected provider.show result %T", data)
		}
		return renderProviderDetail(w, value.Definition)
	case "provider.status":
		switch value := data.(type) {
		case []provider.Status:
			return renderProviderStatuses(w, value)
		case provider.Status:
			return renderProviderStatus(w, value)
		default:
			return fmt.Errorf("unexpected provider.status result %T", data)
		}
	case "provider.current":
		value, ok := data.([]provider.CurrentSelection)
		if !ok {
			return fmt.Errorf("unexpected provider.current result %T", data)
		}
		if len(value) == 0 {
			_, err := fmt.Fprintln(w, "No current provider selections.")
			return err
		}
		rows := make([][]string, 0, len(value))
		for _, item := range value {
			credential := item.Credential
			if credential == "" {
				credential = "-"
			}
			rows = append(rows, []string{item.Client, item.Provider, credential, renderDisplayTime(item.SelectedAt), routeLabel(item.ViaWrapper), textOrDash(item.Endpoint)})
		}
		return output.WriteASCIITable(w, []string{"CLIENT", "PROVIDER", "CREDENTIAL", fmt.Sprintf("SELECTED AT (%s)", displayZoneName()), "ROUTE", "ENDPOINT"}, rows)
	case "provider.recover":
		value, ok := data.([]store.Operation)
		if !ok {
			return fmt.Errorf("unexpected provider.recover result %T", data)
		}
		if len(value) == 0 {
			_, err := fmt.Fprintln(w, "No pending provider operations.")
			return err
		}
		rows := make([][]string, 0, len(value))
		for _, item := range value {
			rows = append(rows, []string{item.ID, item.Kind, item.State, item.ResourceName, item.Client, item.ErrorCode})
		}
		return output.WriteASCIITable(w, []string{"ID", "KIND", "STATE", "RESOURCE", "CLIENT", "ERROR"}, rows)
	case "credential.list":
		value, ok := data.([]provider.Credential)
		if !ok {
			return fmt.Errorf("unexpected credential.list result %T", data)
		}
		if len(value) == 0 {
			_, err := fmt.Fprintln(w, "No credentials.")
			return err
		}
		rows := make([][]string, 0, len(value))
		for _, item := range value {
			rows = append(rows, []string{item.Provider, item.Name, item.Reference, item.Endpoint, item.Multiplier, strings.Join(item.Clients, ","), strconv.FormatBool(item.Present)})
		}
		return output.WriteASCIITable(w, []string{"PROVIDER", "NAME", "REFERENCE", "ENDPOINT", "MULTIPLIER", "CLIENTS", "READY"}, rows)
	case "credential.show":
		value, ok := data.(provider.Credential)
		if !ok {
			return fmt.Errorf("unexpected credential.show result %T", data)
		}
		_, err := fmt.Fprintf(w, "provider: %s\nname: %s\nreference: %s\nendpoint: %s\nmultiplier: %s\nclients: %s\nready: %t\n", value.Provider, value.Name, value.Reference, value.Endpoint, value.Multiplier, textList(value.Clients), value.Present)
		return err
	case "session.list":
		switch value := data.(type) {
		case []session.Metadata:
			return renderSessionMetadata(w, value)
		case sessionListPage:
			if err := renderSessionMetadata(w, value.Sessions); err != nil {
				return err
			}
			return renderPagination(w, value.Pagination["sessions"], value.NextCommand)
		case sessionScopedListPage:
			return renderScopedSessionList(w, value)
		default:
			return fmt.Errorf("unexpected session.list result %T", data)
		}
	case "session.search":
		switch value := data.(type) {
		case []session.Document:
			return renderSessionDocuments(w, value)
		case sessionSearchPage:
			if err := renderSessionDocuments(w, value.Documents); err != nil {
				return err
			}
			return renderPagination(w, value.Pagination["search"], value.NextCommand)
		case sessionScopedSearchPage:
			return renderScopedSessionSearch(w, value)
		default:
			return fmt.Errorf("unexpected session.search result %T", data)
		}
	case "session.show":
		value, pagination, nextCommand, ok := session.Result{}, map[string]session.Pagination(nil), "", false
		usageSummary, invocations := (*usage.SessionSummary)(nil), []usage.SessionInvocation(nil)
		activityRequested, activityWarning, sourceStale := false, "", false
		switch typed := data.(type) {
		case session.Result:
			value, ok = typed, true
		case sessionShowPage:
			value, pagination, nextCommand, usageSummary, invocations, activityRequested, activityWarning, sourceStale, ok = typed.Result, typed.Pagination, typed.NextCommand, typed.Usage, typed.Invocations, typed.ActivityRequested, typed.ActivityWarning, typed.SourceStale, true
		}
		if !ok {
			return fmt.Errorf("unexpected session.show result %T", data)
		}
		return renderSessionShowText(w, value, pagination, nextCommand, usageSummary, invocations, activityRequested, activityWarning, sourceStale)
	case "extension.list":
		value, ok := data.([]extension.DTO)
		if !ok {
			return fmt.Errorf("unexpected extension.list result %T", data)
		}
		if _, err := fmt.Fprintln(w, "Inventory from the most recent extension scan (not a live scan). "); err != nil {
			return err
		}
		return renderExtensions(w, value)
	case "extension.scan":
		value, ok := data.(extension.Result)
		if !ok {
			return fmt.Errorf("unexpected extension.scan result %T", data)
		}
		if _, err := fmt.Fprintf(w, "found: %d\nadded: %d\nupdated: %d\nremoved: %d\nunchanged: %d\n", value.Found, value.Added, value.Updated, value.Removed, value.Unchanged); err != nil {
			return err
		}
		keys := make([]string, 0, len(value.Summary))
		for key := range value.Summary {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		rows := make([][]string, 0, len(keys))
		for _, key := range keys {
			rows = append(rows, []string{key, strconv.Itoa(value.Summary[key])})
		}
		if err := output.WriteASCIITable(w, []string{"CLIENT:KIND:SCOPE", "FOUND"}, rows); err != nil {
			return err
		}
		if len(value.Roots) > 0 {
			if _, err := fmt.Fprintf(w, "scan roots: %s\nproject cwd: %s\n", strings.Join(value.Roots, ", "), value.Workdir); err != nil {
				return err
			}
		}
		return nil
	case "extension.show":
		value, ok := data.(extension.DTO)
		if !ok {
			return fmt.Errorf("unexpected extension.show result %T", data)
		}
		return renderExtensionDetail(w, value)
	case "extension.doctor":
		value, ok := data.(extension.DoctorReport)
		if !ok {
			return fmt.Errorf("unexpected extension.doctor result %T", data)
		}
		return renderExtensionDoctor(w, value)
	case "backup.list":
		value, ok := data.([]backup.FileInfo)
		if !ok {
			return fmt.Errorf("unexpected backup.list result %T", data)
		}
		if len(value) == 0 {
			_, err := fmt.Fprintln(w, "No portable backups.")
			return err
		}
		rows := make([][]string, 0, len(value))
		for _, item := range value {
			rows = append(rows, []string{item.Path, strconv.FormatInt(item.Size, 10), renderDisplayTime(item.ModifiedAt)})
		}
		return output.WriteASCIITable(w, []string{"PATH", "SIZE", fmt.Sprintf("MODIFIED (%s)", displayZoneName())}, rows)
	case "backup.inspect":
		value, ok := data.(backup.Manifest)
		if !ok {
			return fmt.Errorf("unexpected backup.inspect result %T", data)
		}
		return renderBackupManifest(w, value)
	case "doctor":
		value, ok := data.(doctor.Report)
		if !ok {
			return fmt.Errorf("unexpected doctor result %T", data)
		}
		return renderDoctorText(w, value)
	case "price.history":
		value, ok := data.([]usage.PriceCatalog)
		if !ok {
			return fmt.Errorf("unexpected price.history result %T", data)
		}
		return renderPriceHistory(w, value, false)
	case "price.status":
		value, ok := data.(map[string]any)
		if !ok {
			return fmt.Errorf("unexpected price.status result %T", data)
		}
		return renderPriceStatus(w, value, false)
	default:
		return fmt.Errorf("no text renderer for %s (%T)", command, data)
	}
}

// wrapperCell renders a wrapper URL with its declared protocol appended, and
// the bare URL when none is declared. The protocol is an annotation rather than
// its own column or line so that a wrapper with no declaration — every wrapper
// that predates the field — renders exactly as it did before.
func wrapperCell(value provider.Provider) string {
	if value.WrapperURL == "" || value.WrapperKind == "" {
		return value.WrapperURL
	}
	return value.WrapperURL + " (" + value.WrapperKind + ")"
}

func renderProviderDetail(w io.Writer, value provider.Provider) error {
	kind := "custom"
	if value.BuiltIn {
		kind = "built-in"
	}
	clients := make([]string, 0, len(value.Clients))
	for _, mapping := range value.Clients {
		clients = append(clients, mapping.Client)
	}
	if _, err := fmt.Fprintf(w, "name: %s\ntype: %s\nclients: %s\ncredentials: %d\n", value.Name, kind, textList(clients), value.CredentialCount); err != nil {
		return err
	}
	if value.WrapperURL != "" {
		if _, err := fmt.Fprintf(w, "wrapper: %s\n", wrapperCell(value)); err != nil {
			return err
		}
	}
	if value.Authentication != "" {
		_, err := fmt.Fprintf(w, "authentication: %s\n", value.Authentication)
		return err
	}
	return nil
}

// routeLabel names the route a recorded selection took. The two labels are
// the same words the effective-route line uses on a switch.
func routeLabel(viaWrapper bool) string {
	if viaWrapper {
		return "via wrapper"
	}
	return "direct"
}

func textOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func renderProviderStatuses(w io.Writer, values []provider.Status) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No providers.")
		return err
	}
	rows := make([][]string, 0, len(values))
	for _, value := range values {
		kind, ready := "custom", value.Ready
		if value.Definition.BuiltIn {
			kind, ready = "built-in", true
		}
		codexActive, claudeActive := "-", "-"
		for _, selection := range value.Active {
			credential := selection.Credential
			if credential == "" {
				credential = "-"
			}
			switch selection.Client {
			case string(provider.ClientCodex):
				codexActive = credential
			case string(provider.ClientClaude):
				claudeActive = credential
			}
		}
		rows = append(rows, []string{
			value.Definition.Name,
			kind,
			strconv.Itoa(len(value.Credentials)),
			strconv.FormatBool(ready),
			codexActive,
			claudeActive,
		})
	}
	return output.WriteASCIITable(w, []string{"NAME", "TYPE", "CREDENTIALS", "READY", "CODEX ACTIVE", "CLAUDE ACTIVE"}, rows)
}

func renderProviderStatus(w io.Writer, value provider.Status) error {
	if err := renderProviderDetail(w, value.Definition); err != nil {
		return err
	}
	if value.Definition.BuiltIn {
		if _, err := fmt.Fprintln(w, "credential readiness: not applicable"); err != nil {
			return err
		}
	} else if len(value.Credentials) == 0 {
		if _, err := fmt.Fprintln(w, "credentials: none\nready: false"); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(w, "credentials: %d\nready: %t\n", len(value.Credentials), value.Ready); err != nil {
		return err
	}
	rows := make([][]string, 0, 2)
	for _, client := range []provider.Client{provider.ClientCodex, provider.ClientClaude} {
		active, credential, selectedAt := "false", "-", "-"
		route, endpoint := "-", "-"
		for _, selection := range value.Active {
			if selection.Client != string(client) {
				continue
			}
			active, selectedAt = "true", renderDisplayTime(selection.SelectedAt)
			route, endpoint = routeLabel(selection.ViaWrapper), textOrDash(selection.Endpoint)
			if selection.Credential != "" {
				credential = selection.Credential
			}
		}
		rows = append(rows, []string{string(client), active, credential, selectedAt, route, endpoint})
	}
	return output.WriteASCIITable(w, []string{"CLIENT", "ACTIVE", "CREDENTIAL", fmt.Sprintf("SELECTED AT (%s)", displayZoneName()), "ROUTE", "ENDPOINT"}, rows)
}

func renderSessionMetadata(w io.Writer, values []session.Metadata) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No sessions.")
		return err
	}
	rows := make([][]string, 0, len(values))
	for _, value := range values {
		rows = append(rows, []string{value.Client, value.SessionID, sessionProjectLabel(value), value.Model, renderDisplayTime(value.FirstAt), renderDisplayTime(value.LastAt)})
	}
	zone := displayZoneName()
	return output.WriteASCIITable(w, []string{"CLIENT", "SESSION", "PROJECT", "MODEL", fmt.Sprintf("FIRST (%s)", zone), fmt.Sprintf("LAST (%s)", zone)}, rows)
}

func renderSessionDocuments(w io.Writer, values []session.Document) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No session documents.")
		return err
	}
	rows := make([][]string, 0, len(values))
	for _, value := range values {
		rows = append(rows, []string{value.Client, value.SessionID, renderSessionDocumentTime(value.EventAt), value.Kind, oneLine(value.Text)})
	}
	zone := displayZoneName()
	return output.WriteASCIITable(w, []string{"CLIENT", "SESSION", fmt.Sprintf("EVENT AT (%s)", zone), "KIND", "TEXT"}, rows)
}

func renderSessionDocumentTime(value string) string {
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return "—"
	}
	return renderDisplayTime(value)
}

func renderPagination(w io.Writer, p session.Pagination, nextCommand string) error {
	first, last := 0, 0
	if p.Shown > 0 {
		first = (p.Page-1)*p.Limit + 1
		last = first + p.Shown - 1
	}
	if _, err := fmt.Fprintf(w, "Showing %d-%d of %d\n", first, last, p.Total); err != nil {
		return err
	}
	if p.HasMore && nextCommand != "" {
		_, err := fmt.Fprintf(w, "Next page: %s\n", nextCommand)
		return err
	}
	return nil
}

func renderExtensions(w io.Writer, values []extension.DTO) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No extensions.")
		return err
	}
	rows := make([][]string, 0, len(values))
	for _, value := range values {
		rows = append(rows, []string{value.ID, value.Client, value.Kind, value.Scope, value.Version, value.Enabled, strconv.FormatBool(value.Managed), strconv.FormatBool(value.Drift)})
	}
	return output.WriteASCIITable(w, []string{"ID", "CLIENT", "KIND", "SCOPE", "VERSION", "ENABLED", "MANAGED", "DRIFT"}, rows)
}

func renderExtensionDetail(w io.Writer, value extension.DTO) error {
	_, err := fmt.Fprintf(w, "id: %s\nclient: %s\nkind: %s\nscope: %s\nnative id: %s\nsource path: %s\nversion: %s\nenabled: %s\ncapabilities: %s\ndiagnostics: %s\nmanaged: %t\ndrift: %t\n", value.ID, value.Client, value.Kind, value.Scope, value.NativeID, value.SourcePath, value.Version, value.Enabled, textList(value.Capabilities), textList(value.Diagnostics), value.Managed, value.Drift)
	return err
}

func renderBackupManifest(w io.Writer, value backup.Manifest) error {
	_, err := fmt.Fprintf(w, "schema version: %d\nagentdeck version: %s\ncreated: %s\nsource platform: %s\nincluded: %s\nentries: %d\n", value.SchemaVersion, value.AgentDeckVersion, renderDisplayTimeWithZone(value.CreatedAt), value.SourcePlatform, textList(value.Included), len(value.Entries))
	return err
}

func renderBackupCreateText(w io.Writer, data any, resource string) error {
	value, ok := data.(map[string]any)
	if !ok {
		return fmt.Errorf("unexpected backup.create result %T", data)
	}
	manifest, ok := value["manifest"].(backup.Manifest)
	if !ok {
		return fmt.Errorf("unexpected backup.create manifest %T", value["manifest"])
	}
	if err := renderMutationText(w, "backup.create", resource); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "created: %s\n", renderDisplayTimeWithZone(manifest.CreatedAt))
	return err
}

func renderPriceHistory(w io.Writer, values []usage.PriceCatalog, verbose bool) error {
	return renderPriceHistoryWithIdentities(w, values, verbose, nil)
}

func renderPriceHistoryWithIdentities(w io.Writer, values []usage.PriceCatalog, verbose bool, identities *usage.ModelIdentitySummary) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No price catalogs.")
		return err
	}
	rows := make([][]string, 0, len(values))
	for _, value := range values {
		row := []string{value.Version, value.SourceKind, renderDisplayTime(value.EffectiveFrom), strconv.FormatInt(value.Models, 10), strconv.FormatInt(value.Components, 10)}
		if verbose {
			row = append(row, value.CommitSHA, value.ContentSHA256, value.SourceURL)
		}
		rows = append(rows, row)
	}
	headers := []string{"VERSION", "SOURCE", fmt.Sprintf("EFFECTIVE (%s)", displayZoneName()), "MODELS", "COMPONENTS"}
	if verbose {
		headers = append(headers, "COMMIT", "SHA256", "URL")
	}
	for _, value := range values {
		if value.TariffDigest == "" {
			continue
		}
		label := countNoun(int64(value.TariffRules), "tariff rule", "tariff rules")
		if _, err := fmt.Fprintf(w, "%s · %d %s · %s\n", value.Version, value.TariffRules, label, value.TariffDigest); err != nil {
			return err
		}
	}
	if identities != nil {
		if err := renderPriceIdentitySummary(w, *identities); err != nil {
			return err
		}
	}
	return output.WriteASCIITable(w, headers, rows)
}

func renderPriceStatus(w io.Writer, value map[string]any, verbose bool) error {
	available, _ := value["available"].(bool)
	if !available {
		_, err := fmt.Fprintln(w, "No price catalog is available.")
		return err
	}
	if err := output.WriteASCIITable(w, []string{"STATUS", "MODELS", "COMPONENTS"}, [][]string{{"available", fmt.Sprint(value["models"]), fmt.Sprint(value["components"])}}); err != nil {
		return err
	}
	if freshness, ok := value["freshness"].(usage.Freshness); ok {
		if err := renderPriceFreshness(w, freshness); err != nil {
			return err
		}
	}
	catalogs, _ := value["catalogs"].([]usage.PriceCatalog)
	identities, hasIdentities := value["model_identities"].(usage.ModelIdentitySummary)
	if len(catalogs) == 0 {
		if hasIdentities {
			return renderPriceIdentitySummary(w, identities)
		}
		return nil
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	if hasIdentities {
		return renderPriceHistoryWithIdentities(w, catalogs, verbose, &identities)
	}
	return renderPriceHistory(w, catalogs, verbose)
}

func renderPriceIdentitySummary(w io.Writer, summary usage.ModelIdentitySummary) error {
	_, err := fmt.Fprintf(w, "model identities · %s · %s · %s · %s\n",
		pricingCount(int64(summary.Entries), "entry", "entries"),
		pricingCount(int64(summary.Intervals), "confirmed interval", "confirmed intervals"),
		pricingCount(int64(summary.UnpricedTargets), "target without a price", "targets without a price"), summary.Digest)
	return err
}

func renderIdentityNotes(w io.Writer, notes []usage.IdentityNotes, prices []usage.EffectivePrice) error {
	for _, note := range notes {
		label := output.SanitizeTerminalCell(note.Label)
		state := "Display name"
		if note.State == usage.ModelIdentityStateExperimental {
			state = "Experimental ID"
		}
		detail := "no confirmed model, not priced"
		switch {
		case len(note.Intervals) > 0:
			detail = pricingCount(int64(len(note.Intervals)), "confirmed interval", "confirmed intervals")
		case len(prices) > 0:
			detail = "no confirmed mapping; rates listed for the label"
		}
		if _, err := fmt.Fprintf(w, "%s · %s · %s\n", label, state, detail); err != nil {
			return err
		}
		for _, interval := range note.Intervals {
			line := "  → " + interval.ResolvesTo + " · " + mappingScopeText(&interval.Scope) + " · " +
				mappingUTC(interval.EffectiveFrom, interval.EffectiveUntil) + " · " + mappingEvidenceText(interval.ID, interval.Sources)
			if !interval.TargetPriced {
				line += " · no price for " + interval.ResolvesTo
			}
			if _, err := fmt.Fprintln(w, output.SanitizeTerminalCell(line)); err != nil {
				return err
			}
		}
		if len(note.PublicStatements) > 0 {
			if _, err := fmt.Fprintln(w, "  Public statements (not used for pricing):"); err != nil {
				return err
			}
			for _, statement := range note.PublicStatements {
				line := fmt.Sprintf("    %s %s · \"%s\" · %s", statement.Publisher, statement.PublishedOn, statement.Quote, statement.URL)
				if _, err := fmt.Fprintln(w, output.SanitizeTerminalCell(line)); err != nil {
					return err
				}
			}
		}
		if len(prices) == 0 {
			if _, err := fmt.Fprintf(w, "  No price rows match %s.\n", label); err != nil {
				return err
			}
		}
	}
	return nil
}

// renderPriceFreshness writes the catalog-age rows of `price status` and, when
// the state calls for it, one hint. Everything comes from the freshness object
// that the JSON carries, so the text and the JSON cannot disagree.
func renderPriceFreshness(w io.Writer, f usage.Freshness) error {
	if f.State == usage.FreshnessUnavailable {
		return nil
	}
	// One blank line separates the rows from the STATUS table, as in the
	// prototype's specimens; the blank line before the catalog table stays.
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	const labelFormat = "%-18s%s\n"
	rows := [][2]string{{"CATALOG AGE", priceAgeText(f)}, {"CONFIRMED ONLINE", priceConfirmedText(f)}}
	if !f.FirstSeenAt.IsZero() {
		rows = append(rows, [2]string{"FIRST SEEN", priceInstantText(f.FirstSeenAt)})
	}
	rows = append(rows, [2]string{"LAST UPDATE", priceLastUpdateText(f.LastUpdate)})
	for _, row := range rows {
		if _, err := fmt.Fprintf(w, labelFormat, row[0], row[1]); err != nil {
			return err
		}
	}
	if hint := priceFreshnessHint(f); hint != "" {
		_, err := fmt.Fprintln(w, hint)
		return err
	}
	return nil
}

func priceInstantText(at time.Time) string {
	return at.In(displayLocation()).Format("2006-01-02 15:04:05 MST")
}

func priceDaysText(days int) string {
	if days == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

func priceAgeText(f usage.Freshness) string {
	if f.State == usage.FreshnessUnknown {
		if f.UnknownReason == usage.FreshnessUnknownTimeMissing {
			return "unknown · the catalog has no usable recorded time"
		}
		which := "the last online confirmation"
		if f.Basis == usage.FreshnessBasisContentLowerBound {
			which = "the first-seen time"
		}
		return fmt.Sprintf("unknown · %s (%s) is later than this Mac's clock", which, priceInstantText(f.BasisAt))
	}
	stale := f.State == usage.FreshnessStale
	if f.AgeIsLowerBound {
		age := "less than a day on this Mac"
		if f.AgeDays > 0 {
			age = "at least " + priceDaysText(f.AgeDays)
		}
		if stale {
			return age + " · STALE (over 30 days) · NO ONLINE CONFIRMATION ON RECORD"
		}
		return age + " · NO ONLINE CONFIRMATION ON RECORD (file import, or recorded before AgentDeck kept confirmations)"
	}
	age := "less than a day"
	if f.AgeDays > 0 {
		age = priceDaysText(f.AgeDays)
	}
	if stale {
		return age + " since last online confirmation · STALE (over 30 days)"
	}
	return age + " since last online confirmation · stale after 30 days"
}

func priceConfirmedText(f usage.Freshness) string {
	if f.ConfirmedOnlineAt.IsZero() {
		return "none on record for this content"
	}
	source := "price update download"
	switch {
	case f.ConfirmationSource == usage.ConfirmationBundledSnapshot:
		source = "bundled snapshot"
	case !f.FirstSeenAt.IsZero() && f.FirstSeenAt.Before(f.ConfirmedOnlineAt):
		source += " (content unchanged)"
	}
	return priceInstantText(f.ConfirmedOnlineAt) + " · " + source
}

func priceLastUpdateText(u usage.PriceUpdateAttempt) string {
	if u.Outcome == "" || u.Outcome == usage.UpdateOutcomeNone {
		return "none recorded"
	}
	how := "download"
	if u.Acquisition == "file" {
		how = "file import (does not confirm)"
	}
	when := "(time not recorded)"
	if !u.At.IsZero() {
		when = priceInstantText(u.At)
	}
	if u.Outcome != usage.UpdateOutcomeFailed {
		return "succeeded " + when + " · " + how
	}
	reason := map[string]string{"network": "network unavailable", "http_status": "server returned an error",
		"invalid_catalog": "invalid catalog", "storage": "could not save"}[u.ErrorClass]
	if reason == "" {
		reason = "update failed"
	}
	return "failed " + when + " · " + how + " · " + reason + " · catalog unchanged"
}

func priceFreshnessHint(f usage.Freshness) string {
	const update = "`agentdeck price update`"
	confirmAll := update + " to download and confirm the current models.dev catalog"
	if f.FailureShown && f.LastUpdate.ErrorClass == "network" {
		confirmAll += " when the network is available"
	}
	confirmAll += "."
	switch f.State {
	case usage.FreshnessUnknown:
		if f.UnknownReason == usage.FreshnessUnknownTimeInFuture {
			if f.FailureShown {
				return "Check the system clock, then run " + confirmAll
			}
			return "Check the system clock, then run `agentdeck price update`."
		}
		return "Run " + confirmAll
	case usage.FreshnessStale:
		return "New models may be unpriced and recent price changes are not reflected. Run " + confirmAll
	case usage.FreshnessUnverified:
		const lead = "No online confirmation is on record for this content. "
		if f.FailureShown {
			return lead + "Run " + confirmAll
		}
		return lead + "Run " + update + " to confirm it online."
	case usage.FreshnessCurrent:
		if f.FailureShown {
			return "The catalog is still within 30 days. Run " + confirmAll
		}
	}
	return ""
}

func renderPriceList(w io.Writer, values []usage.EffectivePrice, verbose bool) error {
	if len(values) == 0 {
		_, err := fmt.Fprintln(w, "No effective prices.")
		return err
	}
	if _, err := fmt.Fprintln(w, "USD / 1M tokens"); err != nil {
		return err
	}
	var rows [][]string
	for _, value := range values {
		for _, row := range priceListRateRows(value) {
			rows = append(rows, row)
		}
	}
	headers := []string{"PROVIDER", "MODEL", "MODE", "CONTEXT", "INPUT", "OUTPUT", "CACHE READ", "CACHE WRITE", "WRITE 1H"}
	if err := output.WriteASCIITable(w, headers, rows); err != nil {
		return err
	}
	for _, value := range values {
		aliases := make([]string, 0, len(value.UserAliases))
		for alias := range value.UserAliases {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			if _, err := fmt.Fprintf(w, "%s → %s · User-specified gateway mapping, not vendor-published\n", alias, value.UserAliases[alias]); err != nil {
				return err
			}
		}
		if value.Provenance["input"].SourceURL == "bundled://agentdeck/legacy-spark-gapfill" {
			if _, err := fmt.Fprintln(w, value.Model+" · Bundled rate from gpt-5.3-codex"); err != nil {
				return err
			}
		}
		for _, tariff := range value.Tariffs {
			text := value.Provider + " / " + value.Model + " · " + priceTariffText(tariff)
			if _, err := fmt.Fprintln(w, strings.Join(statsWrap(text, min(96, sessionShowTextWidth(w))), "\n")); err != nil {
				return err
			}
		}
	}
	if !verbose {
		return nil
	}
	if _, err := fmt.Fprintln(w, "\nPROVENANCE"); err != nil {
		return err
	}
	var provenanceRows [][]string
	for _, value := range values {
		keys := make([]string, 0, len(value.Provenance))
		for component := range value.Provenance {
			keys = append(keys, component)
		}
		sort.Strings(keys)
		for _, component := range keys {
			provenance := value.Provenance[component]
			provenanceRows = append(provenanceRows, []string{value.Provider, value.Model, component, provenance.SourceKind, provenance.CatalogVersion, renderDisplayTime(provenance.EffectiveFrom), provenance.CommitSHA, provenance.ContentSHA256, provenance.SourceURL})
		}
	}
	return output.WriteASCIITable(w, []string{"PROVIDER", "MODEL", "COMPONENT", "SOURCE", "VERSION", fmt.Sprintf("EFFECTIVE (%s)", displayZoneName()), "COMMIT", "SHA256", "URL"}, provenanceRows)
}

func priceListRateRows(value usage.EffectivePrice) [][]string {
	type band struct{ mode, context string }
	base := band{"standard", "-"}
	rates := map[band]map[string]string{base: {}}
	for key, rate := range value.Prices {
		parts := strings.Split(key, ".")
		b := base
		switch {
		case len(parts) == 3 && parts[0] == "mode":
			b, key = band{parts[1], "-"}, parts[2]
		case len(parts) == 4 && parts[0] == "tier":
			b, key = band{parts[1], ">" + parts[2]}, parts[3]
		}
		if key == "cached_input" {
			key = "cache_read"
		} else if key == "cache_write_5m" {
			key = "cache_write"
		}
		if rates[b] == nil {
			rates[b] = map[string]string{}
		}
		rates[b][key] = rate
	}
	bands := make([]band, 0, len(rates))
	for b := range rates {
		bands = append(bands, b)
	}
	sort.Slice(bands, func(i, j int) bool {
		a, b := bands[i], bands[j]
		if a.mode != b.mode {
			return a.mode == "standard" || b.mode != "standard" && a.mode < b.mode
		}
		if len(a.context) != len(b.context) {
			return len(a.context) < len(b.context)
		}
		return a.context < b.context
	})
	rows := make([][]string, 0, len(bands))
	for _, b := range bands {
		prices := rates[b]
		if len(prices) == 0 {
			continue
		}
		row := []string{value.Provider, value.Model, b.mode, b.context}
		for _, component := range []string{"input", "output", "cache_read", "cache_write", "cache_write_1h"} {
			price := prices[component]
			if value.Provenance[component].SourceKind == "official" {
				price = rates[base][component]
			}
			if component == "cache_write_1h" && price == "" && value.Provider == "anthropic" {
				if input, ok := new(big.Rat).SetString(prices["input"]); ok {
					input.Mul(input, big.NewRat(2, 1))
					precision, _ := input.FloatPrec()
					price = input.FloatString(precision)
				}
			}
			if price == "" {
				price = "-"
			}
			row = append(row, price)
		}
		rows = append(rows, row)
	}
	return rows
}

func renderDoctorText(w io.Writer, report doctor.Report) error {
	if _, err := fmt.Fprintf(w, "status: %s\nmode: %s\nwarnings: %d\nerrors: %d\n", report.Status, report.Mode, report.Warnings, report.Errors); err != nil {
		return err
	}
	for _, check := range report.Checks {
		if _, err := fmt.Fprintf(w, "%s: %s", check.Name, check.Status); err != nil {
			return err
		}
		details := make([]string, 0, 3)
		if check.Code != "" {
			details = append(details, check.Code)
		}
		if check.Count != 0 {
			details = append(details, "count="+strconv.Itoa(check.Count))
		}
		if check.SupportedCount != 0 {
			details = append(details, "supported_count="+strconv.Itoa(check.SupportedCount))
		}
		if check.Code == "source_unreadable" {
			details = append(details, check.Resource, check.Reason)
		}
		if len(details) > 0 {
			if _, err := fmt.Fprintf(w, " (%s)", strings.Join(details, "; ")); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		if check.RegistrationDetails != nil {
			if err := report.WriteRegistrationText(w, check.RegistrationDetails, check.Code); err != nil {
				return err
			}
		}
		if err := renderOwnershipCheck(w, check, report.ExplicitStateDir); err != nil {
			return err
		}
		if check.Code == store.ErrSchemaAhead.Code {
			if _, err := fmt.Fprintln(w, "  recovery: upgrade AgentDeck to open it"); err != nil {
				return err
			}
		} else if check.Name == "state_lock" || check.Name == "scan_lock" {
			switch check.Reason {
			case "lock_live":
				if check.Resource == "scan" {
					if _, err := fmt.Fprintln(w, "  next: Let the current scan finish, then retry the failed command."); err != nil {
						return err
					}
				} else {
					if _, err := fmt.Fprintln(w, "  next: Let the current state operation finish, then retry the failed command."); err != nil {
						return err
					}
				}
			case "lock_legacy":
				if _, err := fmt.Fprintln(w, "  next: Confirm that no AgentDeck process is using this state directory."); err != nil {
					return err
				}
				lockFile := "state.lock"
				if check.Resource == "scan" || check.Name == "scan_lock" {
					lockFile = "scan.lock"
				}
				if _, err := fmt.Fprintf(w, "  manual prerequisite: Remove %s only after that confirmation.\n", lockFile); err != nil {
					return err
				}
			case "lock_owner_unknown":
				if check.Resource == "scan" {
					if _, err := fmt.Fprintln(w, "  next: Do not remove scan.lock. Stop the owning AgentDeck process through its normal lifecycle or wait and diagnose again."); err != nil {
						return err
					}
				} else {
					if _, err := fmt.Fprintln(w, "  next: Do not remove state.lock. Stop the owning AgentDeck process through its normal lifecycle or wait and diagnose again."); err != nil {
						return err
					}
				}
			}
		} else if check.Name == "price_freshness" {
			if err := renderDoctorPriceFreshness(w, check); err != nil {
				return err
			}
		} else if check.Name == "extensions" {
			if check.Recovery != "" {
				if _, err := fmt.Fprintf(w, "  recovery: %s\n", check.Recovery); err != nil {
					return err
				}
				if check.Reason == "extension_stale_inventory" {
					if _, err := fmt.Fprintln(w, "  effect: Updates AgentDeck's derived extension inventory and extension scan fingerprint only; does not modify native client configuration."); err != nil {
						return err
					}
				}
			}
			if check.DiagnosticCommand != "" {
				if _, err := fmt.Fprintf(w, "  diagnose: %s\n", check.DiagnosticCommand); err != nil {
					return err
				}
			}
		} else if check.Recovery != "" {
			if _, err := fmt.Fprintf(w, "  recovery: %s\n", check.Recovery); err != nil {
				return err
			}
		} else if next := report.NextStep(check.Code); next != "" && check.RecoveryNote() == "" {
			if _, err := fmt.Fprintf(w, "  next: %s\n", next); err != nil {
				return err
			}
		}
		if note := check.RecoveryNote(); note != "" && check.Name != "price_freshness" {
			if _, err := fmt.Fprintf(w, "  manual prerequisite: %s\n", note); err != nil {
				return err
			}
		}
	}
	return nil
}

func renderDoctorPriceFreshness(w io.Writer, check doctor.Check) error {
	if check.Reason == "" {
		return nil
	}
	clear := "this check clears after it succeeds."
	if check.Status == "ok" {
		clear = "this failure note goes away after it succeeds."
	}
	download := check.Recovery + " to download and confirm the current models.dev catalog; "
	next := "Run " + download
	showFailure := check.Reason == "price_update_failed" ||
		(check.Code == "price_catalog_age_unknown" && check.LastUpdateOutcome == usage.UpdateOutcomeFailed)
	var cause string
	switch check.Reason {
	case "price_catalog_time_missing":
		cause = "The price catalog has no usable recorded time, so its age cannot be computed."
	case "price_catalog_time_in_future":
		if showFailure {
			next = "Check the system clock, then run " + download
		} else {
			next = "Check the system clock, then run " + check.Recovery + " to confirm the catalog again; "
		}
		cause = "The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed."
		if check.AgeBasis == usage.FreshnessBasisContentLowerBound {
			cause = "The time this catalog was first seen on this Mac is later than this Mac's clock, so its age cannot be computed."
		}
	default:
		cause = doctorPriceAgeCause(check)
	}
	if _, err := fmt.Fprintf(w, "  reason: %s\n  cause: %s\n", check.Reason, cause); err != nil {
		return err
	}
	if showFailure {
		failure := "The last update failed, and the record has no time for it; the current catalog is unchanged."
		if at, err := time.Parse(time.RFC3339Nano, check.LastUpdateAt); err == nil && !at.IsZero() {
			local := displayLocation()
			at = at.In(local)
			layout := "Jan 2, 15:04 MST"
			if at.Year() != commandNow().In(local).Year() {
				layout = "Jan 2, 2006, 15:04 MST"
			}
			failure = "The last update failed on " + at.Format(layout) + "; the current catalog is unchanged."
		}
		if _, err := fmt.Fprintf(w, "  failure: %s\n", failure); err != nil {
			return err
		}
	}
	if check.Recovery == "" {
		next = "Run an online price update to download and confirm the current models.dev catalog; "
		if check.Reason == "price_catalog_time_in_future" {
			next = "Check the system clock, then run an online price update to download and confirm the current models.dev catalog; "
		}
		_, err := fmt.Fprintf(w, "  next: %s%s\n  manual prerequisite: %s\n  effect: Only the online price update contacts the network; doctor and the menu bar read local records only.\n",
			next, clear, check.RecoveryNote())
		return err
	}
	_, err := fmt.Fprintf(w, "  next: %s%s\n  recovery: %s\n  effect: Only that command contacts the network; doctor and the menu bar read local records only.\n",
		next, clear, check.Recovery)
	return err
}

func doctorPriceAgeCause(check doctor.Check) string {
	threshold := ", still within 30 days."
	if check.Code == "price_catalog_stale" {
		threshold = ", which is over 30 days."
	}
	if check.AgeBasis == usage.FreshnessBasisContentLowerBound {
		const unconfirmed = "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and "
		if check.Count == 0 {
			return unconfirmed + "was first seen here less than a day ago" + threshold
		}
		return unconfirmed + "is at least " + priceDaysText(check.Count) + " old" + threshold
	}
	if check.Count == 0 {
		return "The price catalog was confirmed online within the last 24 hours" + threshold
	}
	return "The price catalog was last confirmed online " + priceDaysText(check.Count) + " ago" + threshold
}

func renderExtensionDoctor(w io.Writer, value extension.DoctorReport) error {
	status := "ok"
	if value.Reason == "extension_inventory_unreadable" {
		status = "error"
	} else if value.Reason != "" {
		status = "warning"
	}
	if _, err := fmt.Fprintf(w, "status: %s\n", status); err != nil {
		return err
	}

	renderSection := func(name string, items []string) error {
		if items == nil {
			_, err := fmt.Fprintf(w, "%s: unavailable\n", name)
			return err
		}
		if len(items) == 0 {
			_, err := fmt.Fprintf(w, "%s: none\n", name)
			return err
		}
		if _, err := fmt.Fprintf(w, "%s (%d):\n", name, len(items)); err != nil {
			return err
		}
		for _, item := range items {
			if _, err := fmt.Fprintf(w, "  - %s\n", item); err != nil {
				return err
			}
		}
		return nil
	}

	if err := renderSection("diagnostics", value.Diagnostics); err != nil {
		return err
	}
	if err := renderSection("stale inventory", value.StaleInventory); err != nil {
		return err
	}
	if err := renderSection("duplicate ids", value.DuplicateIDs); err != nil {
		return err
	}
	if err := renderSection("drifted ids", value.DriftedIDs); err != nil {
		return err
	}
	if err := renderSection("management anomalies", value.ManagementAnomalies); err != nil {
		return err
	}
	if len(value.NativeUnavailable) > 0 {
		if err := renderSection("native unavailable", value.NativeUnavailable); err != nil {
			return err
		}
	}
	if value.FingerprintSyncIncomplete {
		if _, err := fmt.Fprintln(w, "fingerprint sync: incomplete"); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w, "cause: A prior extension scan committed inventory but could not persist its scan fingerprint."); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w, "effect: Extension health may be stale until a later successful scan updates the fingerprint."); err != nil {
			return err
		}
	}

	next := extensionDoctorNextProse(value)
	if next != "" {
		if _, err := fmt.Fprintf(w, "next: %s\n", next); err != nil {
			return err
		}
	}

	hasStaleScan := len(value.StaleInventory) > 0 && value.DiscoveryStatus == "ok"
	if hasStaleScan || (value.RecoveryCommand != nil && *value.RecoveryCommand != "") {
		recCmd := "agentdeck extension scan"
		if !hasStaleScan && value.RecoveryCommand != nil {
			recCmd = *value.RecoveryCommand
		}
		if _, err := fmt.Fprintf(w, "recovery: %s\n", recCmd); err != nil {
			return err
		}
		if recCmd == "agentdeck extension scan" {
			if _, err := fmt.Fprintln(w, "effect: Updates AgentDeck's derived extension inventory and extension scan fingerprint only; does not modify Codex or Claude configuration or installed extensions."); err != nil {
				return err
			}
		}
	}

	return nil
}

func extensionDoctorNextProse(value extension.DoctorReport) string {
	switch value.Reason {
	case "extension_state_missing":
		if value.DiscoveryStatus == "ok" {
			return "Synchronize AgentDeck's extension inventory with current native discovery."
		}
		return "Resolve the discovery error, then run agentdeck extension doctor again."
	case "extension_discovery_failed":
		return "Resolve the discovery error, then run agentdeck extension doctor again."
	case "extension_stale_inventory":
		return "Synchronize AgentDeck's extension inventory with current native discovery."
	case "extension_native_unavailable":
		return "Restore the native path or capability outside AgentDeck; synchronization cannot repair an unavailable native resource."
	case "extension_duplicate_id":
		return "Resolve the duplicate native definitions that produce the same canonical identity before synchronizing."
	case "extension_management_anomaly":
		return "Re-adopt or release the extension to repair inconsistent management metadata."
	case "extension_managed_drift":
		return "Use the existing agentdeck extension adopt/release ownership commands to reconcile the drifted fingerprint."
	case "extension_fingerprint_update_failed":
		return "Check AgentDeck state permissions, then retry agentdeck extension scan and run this diagnosis again."
	case "extension_inventory_unreadable":
		return "Resolve the unreadable or malformed AgentDeck database before extension diagnosis can run."
	default:
		return ""
	}
}
func renderUsageText(w io.Writer, command string, data any) error {
	return renderUsageTextWithOptions(w, command, data, usageTextRenderOptions{})
}

func renderUsageTextWithOptions(w io.Writer, command string, data any, renderOptions usageTextRenderOptions) error {
	if values, ok := data.(map[string]int); ok && (command == "usage.scan" || command == "usage.rebuild") {
		return renderUsageMetricTable(w, "📥 USAGE "+strings.ToUpper(strings.TrimPrefix(command, "usage.")), [][]string{
			{"files", strconv.Itoa(values["files"])},
			{"imported", strconv.Itoa(values["imported"])},
			{"updated", strconv.Itoa(values["updated"])},
			{"ignored non-usage", strconv.Itoa(values["ignored_non_usage"])},
			{"unsupported usage", strconv.Itoa(values["unsupported_usage"])},
			{"malformed", strconv.Itoa(values["malformed"])},
			{"source resets", strconv.Itoa(values["source_resets"])},
		})
	}
	if values, ok := data.(map[string]any); ok && command == "usage.diagnose" {
		rows := make([][]string, 0, 4)
		for _, key := range []string{"files", "events", "sessions", "exact_runs"} {
			rows = append(rows, []string{key, fmt.Sprint(values[key])})
		}
		return renderUsageFamilyMetricTable(w, "🩺 USAGE DIAGNOSTICS", rows, renderOptions)
	}
	switch v := data.(type) {
	case usage.StatsReport:
		return renderUsageStatsWithOptions(w, v, renderOptions)
	case usage.SignalReport:
		return renderUsageSignalsWithOptions(w, v, renderOptions)
	case usage.Summary:
		return renderUsageFamilySummary(w, v, renderOptions)
	case []usage.SessionSummary:
		return renderUsageFamilySessions(w, v, renderOptions)
	case usageSessionsReport:
		return renderUsageSessionsReport(w, v, renderOptions)
	case reconcileReport:
		return renderUsageReconcile(w, v, renderOptions)
	default:
		return fmt.Errorf("no usage text renderer for %s (%T)", command, data)
	}
}

var usageTokenNames = []struct {
	key   string
	label string
}{
	{key: "input_tokens", label: "input"},
	{key: "cached_input_tokens", label: "cached input"},
	{key: "output_tokens", label: "output"},
	{key: "cache_read_tokens", label: "cache read"},
	{key: "cache_creation_tokens", label: "cache create"},
	{key: "cache_write_5m_tokens", label: "write 5m"},
	{key: "cache_write_1h_tokens", label: "write 1h"},
	{key: "cache_write_tokens", label: "cache write"},
}

func renderUsageMetricTable(w io.Writer, title string, rows [][]string) error {
	if _, err := fmt.Fprintln(w, title); err != nil {
		return err
	}
	return output.WriteASCIITable(w, []string{"METRIC", "VALUE"}, rows)
}

func modelCoverageStatus(model usage.ModelCoverage) string {
	switch {
	case model.UnpricedEvents == 0:
		return "priced"
	case model.PricedEvents == 0:
		return "unpriced"
	default:
		return "partial"
	}
}

func sessionCostText(total, known *string) string {
	if total != nil {
		return *total
	}
	if known != nil {
		return *known + " (partial)"
	}
	return "unavailable"
}

func statsValueText(complete *string, known string) string {
	if complete != nil {
		return *complete
	}
	if known != "" {
		return known + " (partial)"
	}
	return "unavailable"
}

func statsPercentText(complete *string, known string) string {
	if complete != nil {
		return *complete + "%"
	}
	if known != "" {
		return known + "% (partial)"
	}
	return "unavailable"
}

func usageSessionStatus(value usage.SessionSummary) string {
	parts := append([]string{}, value.Warnings...)
	if value.Pricing == nil && len(value.Unpriced) > 0 {
		parts = append(parts, "partial cost: "+textList(value.Unpriced))
	}
	return textList(parts)
}

func optionalCost(value *string) string {
	if value == nil {
		return "unavailable"
	}
	return *value
}

func textList(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ",")
}

func textValue(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
func readCredential(reader io.Reader, prompt io.Writer, reference string) (string, error) {
	if strings.TrimSpace(reference) == "" || strings.ContainsAny(reference, "\r\n") {
		return "", &inputError{err: fmt.Errorf("invalid credential reference")}
	}
	var value string
	if file, ok := reader.(*os.File); ok && credentialIsTerminal(file) {
		if _, err := fmt.Fprintf(prompt, "Credential for %s: ", reference); err != nil {
			return "", err
		}
		contents, err := credentialReadPassword(int(file.Fd()))
		if _, promptErr := fmt.Fprintln(prompt); err == nil && promptErr != nil {
			err = promptErr
		}
		if err != nil {
			return "", err
		}
		value = strings.TrimRight(string(contents), "\r\n")
	} else {
		line, err := bufio.NewReader(reader).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		value = strings.TrimRight(line, "\r\n")
	}
	if strings.TrimSpace(value) == "" {
		return "", &inputError{err: fmt.Errorf("credential is empty")}
	}
	return value, nil
}

func readPassphrase(reader io.Reader) (string, error) {
	if file, ok := reader.(*os.File); ok {
		info, err := file.Stat()
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			value, err := term.ReadPassword(int(file.Fd()))
			if err != nil {
				return "", err
			}
			passphrase := strings.TrimRight(string(value), "\r\n")
			if passphrase == "" {
				return "", &inputError{err: fmt.Errorf("passphrase is empty")}
			}
			return passphrase, nil
		}
	}
	value, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	passphrase := strings.TrimRight(value, "\r\n")
	if passphrase == "" {
		return "", &inputError{err: fmt.Errorf("passphrase is empty")}
	}
	return passphrase, nil
}
