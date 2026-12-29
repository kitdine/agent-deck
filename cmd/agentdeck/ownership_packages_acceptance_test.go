//go:build agentdeck_acceptance && darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/extension"
	"github.com/kitdine/agent-deck/internal/hookrefusal"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/ownershiptest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
	"github.com/kitdine/agent-deck/internal/watch"
)

var ownershipPackageCases = []string{
	"platform.GuardStateRoot", "platform.RevalidateOwnership", "platform.EnsureStateRoot", "platform.EnsureStateRootWithFS",
	"installation.StateRoot", "installation.StateRootWithHome",
	"platform.AcquireStateMigration", "installation.EnsureStateMigrated", "installation.FinishStateMigration", "installation.FinishStateMigrationBefore", "installation.MigrateState",
	"store.MigrateState", "store.MigrateStateBefore", "store.MigrateStateLocked", "store.StateMigrationPending", "store.CoreMigrationPending", "store.CheckStatePair", "store.CoreIsOlder", "store.ClearSessionUpgrade",
	"store.ReadContainerCoverage", "store.ReadOpenCodeHistory", "store.ReadRegisteredCoverage",
	"store.Open", "store.OpenBefore", "store.OpenExisting", "store.OpenExistingCurrent", "store.OpenReadOnly", "store.OpenWithLockHeld", "store.OpenSessions", "store.OpenSessionsReadOnly", "store.KnownSources",
	"store.AcquireLock", "store.AcquireScanLock", "store.AcquireQuotaRefreshLock", "store.AcquireQuotaRefreshLockBefore", "store.AcquireDerivedSnapshotCacheLock", "store.AcquireServingSnapshotLock", "store.InspectScanLockContention", "store.ReserveLocalAntigravityProofRound", "store.OpenServingGenerationReader", "store.ReadServingGeneration",
	"store.VerifyServingGeneration",
	"credentialvault.Vault.Seal", "credentialvault.Vault.SealExisting", "credentialvault.Vault.Open", "credentialvault.Vault.InspectKey", "credentialvault.Vault.InspectKeyIDs", "credentialvault.Vault.InitializeNew",
	"hookrefusal.Read", "hookrefusal.Live", "hookrefusal.Write", "hookrefusal.Clear",
	"telemetry.LoadConfig", "telemetry.SaveConfig", "telemetry.EnsureToken", "telemetry.ReadToken", "telemetry.ReadListenerState", "telemetry.ReadStatus", "telemetry.WriteManagedBlock", "telemetry.RemoveManagedBlock", "telemetry.Serve", "telemetry.Receiver.ServeHTTP",
	"scanruntime.Client.Request", "scanruntime.Client.RequestWithProgress", "scanruntime.Serve", "scanruntime.WithMaintenance", "scanruntime.AcquireMaintenance", "scanruntime.BindScanPublications", "scanruntime.AcquireCoreMaintenance",
	"doctor.Service.Check", "doctor.Service.LockCheck", "session.CheckHealth", "extension.DoctorFromStateRoot", "extension.DoctorFromStateRootWithDiscoverer",
	"backup.Service.Create", "backup.Restore",
	"sessionorigin.LoadSourceConfig", "sessionorigin.ObserverDataDir", "sessionorigin.SaveSourceConfig",
	"desktop.Service.SessionScopeView", "desktop.Service.SessionScopeBatch", "desktop.Service.SessionScopeDefaultBatch",
	"desktop.Service.Build", "desktop.Service.BuildToday", "desktop.Service.PublishDerivedSnapshotCache", "desktop.Service.PublishServingSnapshot", "desktop.Service.ReadServingSnapshot", "desktop.Service.ReadOrBootstrapServingSnapshot", "desktop.Service.SampleQuota",
	"desktop.Service.ServingSubscription",
	"provider.Service.Use", "provider.Service.UseCredential", "provider.Service.ProjectAttributionGateStatus", "provider.Service.RefreshProjectAttributionGate", "watch.Service.Poll",
}

func ownershipPackageProbe(name, root string) int {
	if strings.HasPrefix(name, "hold-") || strings.HasPrefix(name, "rounds-") {
		return ownershipSessionProbe(name, root)
	}
	if strings.HasPrefix(name, "migration-") {
		return migrationProbe(name, root)
	}
	ctx := context.Background()
	var err error
	var database *store.Store
	var lock *store.Lock
	var release func() error
	home := os.Getenv("HOME")
	vault := credentialvault.New(root, machineIdentity)
	service := desktop.Service{StateRoot: root, Home: home, Workdir: home}
	request := desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: 5}
	switch name {
	case "sessionorigin.LoadSourceConfig":
		_, err = sessionorigin.LoadSourceConfig(root)
	case "sessionorigin.ObserverDataDir":
		if sessionorigin.ObserverDataDir(root) != "" {
			return 9
		}
		fmt.Println("absent")
		return 0
	case "sessionorigin.SaveSourceConfig":
		err = sessionorigin.SaveSourceConfig(root, sessionorigin.SourceConfig{})
	case "desktop.Service.SessionScopeView":
		_, err = service.SessionScopeView(ctx, desktop.SessionScopeRequest{Scope: "all", Client: "all", Period: "today", RecentLimit: 5})
	case "desktop.Service.SessionScopeBatch":
		_, err = service.SessionScopeBatch(ctx, desktop.SessionScopeRequest{Scope: "all", RecentLimit: 5})
	case "desktop.Service.SessionScopeDefaultBatch":
		batch := service.SessionScopeDefaultBatch(ctx, 5)
		if batch.Default.Confirmed || len(batch.Views) != 0 || batch.Default.Reason == nil {
			return 9
		}
		return 0
	case "platform.GuardStateRoot":
		_, err = platform.GuardStateRoot(root)
	case "platform.RevalidateOwnership":
		err = platform.RevalidateOwnership(root)
	case "platform.EnsureStateRoot":
		err = platform.EnsureStateRoot(root)
	case "platform.EnsureStateRootWithFS":
		err = platform.EnsureStateRootWithFS(platform.OSFileSystem{}, root)
	case "installation.StateRoot":
		_, err = installation.StateRoot(root)
	case "installation.StateRootWithHome":
		_, err = installation.StateRootWithHome(root, home)
	case "platform.AcquireStateMigration":
		release, err = platform.AcquireStateMigration(ctx, root)
	case "installation.EnsureStateMigrated":
		err = installation.EnsureStateMigrated(ctx, root)
	case "installation.FinishStateMigration":
		err = installation.FinishStateMigration(ctx, root, false)
	case "installation.FinishStateMigrationBefore":
		err = installation.FinishStateMigrationBefore(ctx, root, false, time.Now())
	case "installation.MigrateState":
		err = installation.MigrateState(ctx, root)
	case "store.MigrateState":
		err = store.MigrateState(ctx, root)
	case "store.MigrateStateBefore":
		err = store.MigrateStateBefore(ctx, root, time.Now())
	case "store.MigrateStateLocked":
		err = store.MigrateStateLocked(ctx, root)
	case "store.StateMigrationPending":
		_, err = store.StateMigrationPending(ctx, root)
	case "store.CoreMigrationPending":
		_, err = store.CoreMigrationPending(ctx, root)
	case "store.CheckStatePair":
		err = store.CheckStatePair(ctx, root)
	case "store.CoreIsOlder":
		_, err = store.CoreIsOlder(ctx, root)
	case "store.ClearSessionUpgrade":
		err = store.ClearSessionUpgrade(ctx, root)
	case "store.ReadContainerCoverage":
		_, err = store.ReadContainerCoverage(ctx, root, ingest.Container{Client: sourceid.OpenCode, Slot: "opencode"})
	case "store.ReadOpenCodeHistory":
		_, err = store.ReadOpenCodeHistory(ctx, root, ingest.Container{Client: sourceid.OpenCode, Slot: "opencode"})
	case "store.ReadRegisteredCoverage":
		_, err = store.ReadRegisteredCoverage(ctx, root)
	case "store.Open":
		database, err = store.Open(ctx, root)
	case "store.OpenBefore":
		database, err = store.OpenBefore(ctx, root, time.Now())
	case "store.OpenExisting":
		database, err = store.OpenExisting(ctx, root)
	case "store.OpenExistingCurrent":
		dctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		database, err = store.OpenExistingCurrent(dctx, root)
	case "store.OpenReadOnly":
		database, err = store.OpenReadOnly(ctx, root)
	case "store.OpenWithLockHeld":
		database, err = store.OpenWithLockHeld(ctx, root)
	case "store.OpenSessions":
		database, err = store.OpenSessions(ctx, root)
	case "store.OpenSessionsReadOnly":
		database, err = store.OpenSessionsReadOnly(ctx, root)
	case "store.KnownSources":
		if len(store.KnownSources(ctx, root)) != 0 {
			return 9
		}
		fmt.Println("absent")
		return 0
	case "store.AcquireLock":
		lock, err = store.AcquireLock(ctx, root, time.Second)
	case "store.AcquireScanLock":
		lock, err = store.AcquireScanLock(ctx, root, time.Second)
	case "store.AcquireQuotaRefreshLock":
		lock, err = store.AcquireQuotaRefreshLock(ctx, root, time.Second)
	case "store.AcquireQuotaRefreshLockBefore":
		lock, err = store.AcquireQuotaRefreshLockBefore(ctx, root, time.Now().Add(time.Second))
	case "store.AcquireDerivedSnapshotCacheLock":
		lock, err = store.AcquireDerivedSnapshotCacheLock(ctx, root, time.Second)
	case "store.AcquireServingSnapshotLock":
		lock, err = store.AcquireServingSnapshotLock(ctx, root, time.Second)
	case "store.InspectScanLockContention":
		if store.InspectScanLockContention(root) != nil {
			return 9
		}
		fmt.Println("absent")
		return 0
	case "store.ReserveLocalAntigravityProofRound":
		if r := store.ReserveLocalAntigravityProofRound(ctx, root, ingest.AntigravityProofUsage); r != nil {
			r.Close()
			return 9
		}
		fmt.Println("absent")
		return 0
	case "store.OpenServingGenerationReader":
		var reader *store.ServingGenerationReader
		reader, err = store.OpenServingGenerationReader(ctx, root)
		if reader != nil {
			reader.Close()
		}
	case "store.ReadServingGeneration":
		_, err = store.ReadServingGeneration(ctx, root)
	case "store.VerifyServingGeneration":
		_, err = store.VerifyServingGeneration(ctx, root)
	case "credentialvault.Vault.Seal":
		_, err = vault.Seal(ctx, "fixture", "synthetic-secret")
	case "credentialvault.Vault.SealExisting":
		_, err = vault.SealExisting(ctx, "fixture", "synthetic-secret")
	case "credentialvault.Vault.Open":
		_, err = vault.Open(ctx, "fixture", credentialvault.Sealed{Algorithm: credentialvault.AlgorithmAES256GCM, KeyVersion: credentialvault.KeyVersion, KeyID: "synthetic", Nonce: make([]byte, 12), Ciphertext: make([]byte, 16)})
	case "credentialvault.Vault.InspectKey":
		_, err = vault.InspectKey(ctx)
	case "credentialvault.Vault.InspectKeyIDs":
		_, err = vault.InspectKeyIDs(ctx)
	case "credentialvault.Vault.InitializeNew":
		_, err = vault.InitializeNew(ctx)
	case "hookrefusal.Read":
		if _, ok := hookrefusal.Read(root); ok {
			return 9
		}
		fmt.Println("absent")
		return 0
	case "hookrefusal.Live":
		if _, ok := hookrefusal.Live(root, 1); ok {
			return 9
		}
		fmt.Println("absent")
		return 0
	case "hookrefusal.Write":
		err = hookrefusal.Write(root, 2, 1)
	case "hookrefusal.Clear":
		err = hookrefusal.Clear(root)
	case "telemetry.LoadConfig":
		_, err = telemetry.LoadConfig(root)
	case "telemetry.SaveConfig":
		err = telemetry.SaveConfig(root, telemetry.Config{Port: 4318, RetentionDays: 7})
	case "telemetry.EnsureToken":
		_, err = telemetry.EnsureToken(root)
	case "telemetry.ReadToken":
		_, err = telemetry.ReadToken(root)
	case "telemetry.ReadListenerState":
		_, err = telemetry.ReadListenerState(root)
	case "telemetry.ReadStatus":
		_, err = telemetry.ReadStatus(ctx, root, home, func() (*store.Store, error) { return store.OpenReadOnly(ctx, root) })
	case "telemetry.WriteManagedBlock":
		err = telemetry.WriteManagedBlock(home, root, 4318, strings.Repeat("a", 64), time.Now())
	case "telemetry.RemoveManagedBlock":
		_, err = telemetry.RemoveManagedBlock(home, root)
	case "telemetry.Serve":
		err = telemetry.Serve(ctx, telemetry.ServeOptions{StateRoot: root, Home: home})
	case "telemetry.Receiver.ServeHTTP":
		token := strings.Repeat("a", 64)
		receiver := &telemetry.Receiver{StateRoot: root, Token: token, Journal: &telemetry.Journal{Dir: telemetry.JournalDir(root)}, OwnershipLost: func(cause error) { err = cause }}
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, telemetry.LogsPath, strings.NewReader(`{"resourceLogs":[]}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(telemetry.TokenHeader, token)
		receiver.ServeHTTP(response, request)
		if response.Code != http.StatusServiceUnavailable {
			fmt.Fprintln(os.Stderr, "receiver did not refuse before journal access")
			return 9
		}
	case "scanruntime.Client.Request":
		_, err = (scanruntime.Client{StateRoot: root, Home: home, ForceLocal: true}).Request(ctx, scanruntime.ScopeBoth)
	case "scanruntime.Client.RequestWithProgress":
		_, err = (scanruntime.Client{StateRoot: root, Home: home, ForceLocal: true}).RequestWithProgress(ctx, scanruntime.ScopeBoth, func(scanruntime.Progress) {})
	case "scanruntime.Serve":
		err = scanruntime.Serve(ctx, root)
	case "scanruntime.WithMaintenance":
		err = scanruntime.WithMaintenance(ctx, root, time.Second, func(context.Context) error { return nil })
	case "scanruntime.AcquireMaintenance":
		release, err = scanruntime.AcquireMaintenance(ctx, root, time.Second)
	case "scanruntime.BindScanPublications":
		if r := scanruntime.BindScanPublications(ctx, root, store.AntigravityProofAccess{Usage: &store.Store{}}); r != nil {
			r.Close()
			return 9
		}
		fmt.Println("absent")
		return 0
	case "scanruntime.AcquireCoreMaintenance":
		release, err = scanruntime.AcquireCoreMaintenance(ctx, root, time.Second)
	case "doctor.Service.Check":
		var report doctor.Report
		report, err = (doctor.Service{StateRoot: root, Home: home, Workdir: home}).Check(ctx, false)
		if err == nil && report.Partial && len(report.Checks) == 2 && report.Checks[1].Code == "state_ownership_refused" {
			fmt.Println("partial refusal")
			return 0
		}
	case "doctor.Service.LockCheck":
		if _, checked := (doctor.Service{StateRoot: root}).LockCheck("scan_lock"); !checked {
			fmt.Println("lock check refused")
			return 0
		}
		return 7
	case "session.CheckHealth":
		_, err = session.CheckHealth(ctx, root, false)
	case "extension.DoctorFromStateRoot":
		_, err = extension.DoctorFromStateRoot(ctx, root, home, home)
	case "extension.DoctorFromStateRootWithDiscoverer":
		_, err = extension.DoctorFromStateRootWithDiscoverer(ctx, root, home, home, nil)
	case "backup.Service.Create":
		var core *store.Store
		core, err = store.Open(ctx, filepath.Join(filepath.Dir(home), "backup-source"))
		if err == nil {
			defer core.Close()
			_, err = (backup.Service{StateRoot: root, Core: core, Vault: newCredentialVault(filepath.Join(filepath.Dir(home), "backup-source"))}).Create(ctx, filepath.Join(filepath.Dir(home), "new.adb"), "passphrase", false)
		}
	case "backup.Restore":
		_, err = backup.Restore(ctx, filepath.Join(filepath.Dir(home), "input.adb"), root, "passphrase", machineIdentity)
	case "desktop.Service.Build":
		_, err = service.Build(ctx, request)
	case "desktop.Service.BuildToday":
		_, err = service.BuildToday(ctx)
	case "desktop.Service.PublishDerivedSnapshotCache":
		err = service.PublishDerivedSnapshotCache(ctx, desktop.WireVersion)
	case "desktop.Service.PublishServingSnapshot":
		_, err = service.PublishServingSnapshot(ctx, request, true)
	case "desktop.Service.ReadServingSnapshot":
		_, err = service.ReadServingSnapshot(ctx)
	case "desktop.Service.ReadOrBootstrapServingSnapshot":
		_, err = service.ReadOrBootstrapServingSnapshot(ctx, request)
	case "desktop.Service.SampleQuota":
		_, err = service.SampleQuota(ctx, nil, time.Second, quota.SampleStart, quota.ClientAntigravity, "ownership-session")
	case "desktop.Service.ServingSubscription":
		_, err = service.ServingSubscription(ctx, 1, "")
	case "provider.Service.Use":
		err = (provider.Service{StateRoot: root}).Use(ctx, "p", provider.ClientCodex, filepath.Join(home, ".codex", "config.toml"), "")
	case "provider.Service.UseCredential":
		err = (provider.Service{StateRoot: root}).UseCredential(ctx, "p", provider.ClientCodex, "default", filepath.Join(home, ".codex", "config.toml"), "", false)
	case "provider.Service.ProjectAttributionGateStatus":
		_, err = (provider.Service{StateRoot: root}).ProjectAttributionGateStatus(ctx)
	case "provider.Service.RefreshProjectAttributionGate":
		err = (provider.Service{StateRoot: root}).RefreshProjectAttributionGate(ctx)
	case "watch.Service.Poll":
		w := watch.Service{StateRoot: root}
		_, err = w.Poll(ctx)
	default:
		fmt.Fprintln(os.Stderr, "unknown package probe", name)
		return 8
	}
	if database != nil {
		database.Close()
	}
	if lock != nil {
		lock.Release()
	}
	if release != nil {
		release()
	}
	var refused *platform.ErrStateOwnershipRefused
	if !errors.As(err, &refused) {
		fmt.Fprintf(os.Stderr, "probe %s returned %v\n", name, err)
		return 9
	}
	renderStateOwnershipRefusal(os.Stderr, refused)
	return 1
}

func ownershipProbeChild(f ownershiptest.Fixture, name, root string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^$")
	command.Env = f.Environment("AGENTDECK_OWNERSHIP_PROBE="+name, "AGENTDECK_OWNERSHIP_ROOT="+root)
	command.Dir = f.Home
	return command
}

func TestOwnershipPackageEntrypointsBehindBarrier(t *testing.T) {
	for _, name := range ownershipPackageCases {
		t.Run(name, func(t *testing.T) {
			f := ownershiptest.New(t)
			if strings.HasPrefix(name, "sessionorigin.") {
				dir := filepath.Join(f.Real, "session-origin")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "sources.json"), []byte(`{"claude_mem":{}}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if name == "backup.Restore" {
				seedOwnershipCommand(t, f, filepath.Join(f.Base, "unused"), ownershipCommandCase{name: "backup.restore"})
			}
			f.Controls(t, ownershipChild(f, []string{"--state-dir", f.Real, "version"}, false))
			command := ownershipProbeChild(f, name, f.Real)
			f.Sandbox(command)
			out, err := command.CombinedOutput()
			want := 1
			if name == "hookrefusal.Read" || name == "hookrefusal.Live" || name == "store.InspectScanLockContention" || name == "store.KnownSources" || name == "store.ReserveLocalAntigravityProofRound" || name == "scanruntime.BindScanPublications" || name == "sessionorigin.ObserverDataDir" || name == "doctor.Service.Check" || name == "doctor.Service.LockCheck" || name == "desktop.Service.SessionScopeDefaultBatch" {
				want = 0
			}
			if command.ProcessState == nil || command.ProcessState.ExitCode() != want {
				t.Fatalf("%s: expected exit %d, got %v, %s", name, want, err, out)
			}
			if want == 1 && !bytes.Contains(out, []byte("state_ownership_refused")) {
				t.Fatalf("wrong refusal: %s", out)
			}
			t.Logf("direct %s: denied before protected access; both controls passed", name)
		})
	}
}

// Structural enumeration is separate from the CLI command inventory. Pure
// constructors/path functions and APIs that consume an already guarded Store
// are explained explicitly rather than silently omitted from the matrix.
func TestOwnershipPackageEntrypointInventory(t *testing.T) {
	pure := map[string]string{
		"platform.StateRoot":                    "pure legacy path constructor; no filesystem access",
		"platform.StateMigrationAdmitted":       "answers from this process's own session; no filesystem access",
		"platform.AntigravityLogPath":           "pure client log path constructor; root is an Antigravity client root, no filesystem access",
		"platform.AntigravityConversationDB":    "pure client conversation DB path constructor; root is an Antigravity client root, no filesystem access",
		"credentialvault.New":                   "lazy constructor; all six I/O methods are exercised",
		"credentialvault.Vault.KeyPath":         "pure path constructor; key I/O is guarded",
		"provider.ProjectAttributionGatePath":   "pure path constructor",
		"telemetry.Dir":                         "pure path constructor",
		"telemetry.JournalDir":                  "pure path constructor",
		"doctor.Report.ScopeRecoveryCommands":   "pure in-memory recovery command string rewriter; no filesystem access",
		"sessionorigin.SourceConfigDir":         "pure path constructor; config I/O is guarded",
		"sessionorigin.Reader.Select":           "supplied guarded Core/Sessions handles; fresh vector reads use guarded store.VerifyServingGeneration",
		"sessionorigin.Reader.SelectAbsentCore": "supplied guarded Sessions handle; observer data dir read delegates to guarded sessionorigin.ObserverDataDir",
		"store.Store.BindAntigravityProof":      "method on an already guarded Store handle with an unexported proof lease; re-checks platform.GuardStateRoot before file inspection",
		"store.TryAntigravityProofRound":        "requires two already guarded Store handles rooted at root (Store.path is unexported); delegates to guarded reserveProofRound and bindAntigravityProof",
		"store.NewAntigravityProofRound":        "wrapper over store.TryAntigravityProofRound requiring two already guarded Store handles rooted at root",
		"desktop.Service.RefreshQuota":          "AcquireQuotaRefreshLock guards before quota work; supplied Store owns its handle",
		"desktop.Service.RefreshQuotaCycle":     "caller supplies a guarded RefreshCore and holds the quota refresh lock",
		"desktop.Service.BuildSubscription":     "supplied guarded Store; quota APIs own their lock",
		"desktop.Service.CheckQuotaSample":      "supplied Store is open for reading and guarded; it writes nothing",
		"desktop.Service.DesktopSubscription":   "supplied ReadRoot from guarded quota.OpenReadRoot and supplied guarded Store; reads only",
	}
	covered := map[string]bool{}
	for _, name := range ownershipPackageCases {
		if covered[name] {
			t.Fatalf("duplicate probe %s", name)
		}
		covered[name] = true
	}
	var missing []string
	for _, pkg := range []string{"platform", "installation", "store", "credentialvault", "scanruntime", "hookrefusal", "telemetry", "doctor", "desktop", "backup", "session", "sessionorigin", "extension", "provider", "watch"} {
		files, err := filepath.Glob(filepath.Join("..", "..", "internal", pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range tree.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !fn.Name.IsExported() {
					continue
				}
				name := pkg + "." + fn.Name.Name
				receiver := ""
				if fn.Recv != nil {
					field := fn.Recv.List[0]
					typ := field.Type
					if ptr, ok := typ.(*ast.StarExpr); ok {
						typ = ptr.X
					}
					if id, ok := typ.(*ast.Ident); ok {
						name = pkg + "." + id.Name + "." + fn.Name.Name
					}
					if len(field.Names) > 0 {
						receiver = field.Names[0].Name
					}
				}
				usesRoot := false
				for _, field := range fn.Type.Params.List {
					for _, param := range field.Names {
						if param.Name == "stateRoot" || param.Name == "stateDir" || param.Name == "root" || param.Name == "targetRoot" {
							usesRoot = true
						}
					}
				}
				if receiver != "" {
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if s, ok := n.(*ast.SelectorExpr); ok && (s.Sel.Name == "StateRoot" || s.Sel.Name == "stateRoot") {
							if id, ok := s.X.(*ast.Ident); ok && id.Name == receiver {
								usesRoot = true
							}
						}
						return true
					})
				}
				if usesRoot && !covered[name] && pure[name] == "" {
					missing = append(missing, name)
				}
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("uncovered exported state-root consumers: %q", missing)
	}
}
