package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/errdefs"
	"github.com/kitdine/agent-deck/internal/hookrefusal"
	"github.com/kitdine/agent-deck/internal/platform"
	providerpkg "github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func syntheticMachineIdentity(value string) credentialvault.MachineIdentity {
	return func(context.Context) (string, error) { return value, nil }
}

func testBackupVault(t *testing.T, machine string) *credentialvault.Vault {
	t.Helper()
	return credentialvault.New(filepath.Join(t.TempDir(), "vault"), syntheticMachineIdentity(machine))
}

func assertRestoredCredential(t *testing.T, ctx context.Context, target, machine, providerName, name, want string) {
	t.Helper()
	database, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	credential, err := database.ProviderCredential(ctx, providerName, name)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := database.CredentialSecret(ctx, credential.ID)
	if err != nil {
		t.Fatal(err)
	}
	vault := credentialvault.New(target, syntheticMachineIdentity(machine))
	value, err := vault.Open(ctx, credential.CredentialRef, credentialvault.Sealed{Algorithm: secret.Algorithm, KeyVersion: secret.KeyVersion, KeyID: secret.KeyID, Nonce: secret.Nonce, Ciphertext: secret.Ciphertext})
	if err != nil || value != want {
		t.Fatalf("restored %s/%s = %q, %v", providerName, name, value, err)
	}
}

func TestPortableBackupRestoreIncludesAllNamedCredentials(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	vault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "multi", Endpoint: "https://example.invalid", CredentialRef: "multi-ref", Multiplier: "1", Clients: []providerpkg.Client{providerpkg.ClientCodex, providerpkg.ClientClaude}}, "default-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err = providers.AddCredential(ctx, "multi", "work", "https://example.invalid", "1", []providerpkg.Client{providerpkg.ClientCodex}, "work-secret"); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "multi.adb")
	if _, err = (Service{Core: database, StateRoot: state, Vault: vault, Version: "test"}).Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}
	assertRestoredCredential(t, ctx, target, "target-machine", "multi", "default", "default-secret")
	assertRestoredCredential(t, ctx, target, "target-machine", "multi", "work", "work-secret")
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := restored.ProviderCredential(ctx, "multi", "default")
	if err != nil {
		restored.Close()
		t.Fatal(err)
	}
	secret, err := restored.CredentialSecret(ctx, credential.ID)
	if closeErr := restored.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = credentialvault.New(target, syntheticMachineIdentity("source-machine")).Open(ctx, credential.CredentialRef, credentialvault.Sealed{Algorithm: secret.Algorithm, KeyVersion: secret.KeyVersion, KeyID: secret.KeyID, Nonce: secret.Nonce, Ciphertext: secret.Ciphertext})
	if !errors.Is(err, credentialvault.ErrKeyMachineMismatch) {
		t.Fatalf("source machine opened restored credential: %v", err)
	}
}

func TestPortableBackupUsesOneCoreSnapshotAcrossCredentialMutations(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(context.Context, providerpkg.Service) error
	}{
		{
			name: "add",
			mutate: func(ctx context.Context, service providerpkg.Service) error {
				_, err := service.AddCredential(ctx, "snapshot", "work", "https://example.invalid", "1", []providerpkg.Client{providerpkg.ClientCodex}, "work-secret")
				return err
			},
		},
		{
			name: "delete",
			mutate: func(ctx context.Context, service providerpkg.Service) error {
				return service.RemoveNamedCredential(ctx, "snapshot", "default")
			},
		},
		{
			name: "rotate",
			mutate: func(ctx context.Context, service providerpkg.Service) error {
				value := "rotated-secret"
				_, err := service.UpdateNamedCredential(ctx, "snapshot", "default", nil, nil, nil, &value)
				return err
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			state := filepath.Join(t.TempDir(), "state")
			database, err := store.Open(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			vault := credentialvault.New(state, syntheticMachineIdentity("source-machine"))
			providers := providerpkg.Service{Store: database, Vault: vault}
			if _, err = providers.Add(ctx, providerpkg.Definition{Name: "snapshot", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, "snapshot-secret"); err != nil {
				t.Fatal(err)
			}

			var mutationErr error
			archive := filepath.Join(t.TempDir(), test.name+".adb")
			service := Service{
				Core:      database,
				StateRoot: state,
				Vault:     vault,
				Version:   "test",
				AfterCoreSnapshot: func() {
					mutationErr = test.mutate(ctx, providers)
				},
			}
			if _, err = service.Create(ctx, archive, "passphrase", false); err != nil {
				t.Fatal(err)
			}
			if mutationErr != nil {
				t.Fatal(mutationErr)
			}

			target := filepath.Join(t.TempDir(), "restored")
			if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err != nil {
				t.Fatal(err)
			}
			assertRestoredCredential(t, ctx, target, "target-machine", "snapshot", "default", "snapshot-secret")
			restored, err := store.OpenReadOnly(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			_, workErr := restored.ProviderCredential(ctx, "snapshot", "work")
			if closeErr := restored.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if !errors.Is(workErr, sql.ErrNoRows) {
				t.Fatalf("snapshot unexpectedly contains post-snapshot credential: %v", workErr)
			}
		})
	}
}

func TestPortableBackupIgnoresRemovedLastCredential(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	vault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "empty", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, "synthetic-secret"); err != nil {
		t.Fatal(err)
	}
	if err = providers.RemoveNamedCredential(ctx, "empty", "default"); err != nil {
		t.Fatal(err)
	}

	service := Service{Core: database, StateRoot: state, Vault: vault, Version: "test"}
	encoded, err := service.credentials(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	var credentials []Credential
	if err = json.Unmarshal(encoded, &credentials); err != nil || len(credentials) != 0 {
		t.Fatalf("backup credentials = %#v, %v", credentials, err)
	}
	archive := filepath.Join(t.TempDir(), "empty.adb")
	if _, err = service.Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	items, err := restored.ListProviders(ctx)
	if err != nil || len(items) != 1 || len(items[0].Credentials) != 0 {
		t.Fatalf("restored providers = %#v, %v", items, err)
	}
}

func TestEncryptedBackupInspectAndEmptyRootRestore(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	vault := credentialvault.New(stateRoot, syntheticMachineIdentity("source-machine"))
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "synthetic", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, "synthetic-secret-value"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(providerpkg.ProjectAttributionGatePath(stateRoot), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(stateRoot, "backups", "portable", "sample.adb")
	if err := hookrefusal.Write(stateRoot, 99, store.CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	service := Service{Core: database, StateRoot: stateRoot, Vault: vault, Version: "test", Now: func() time.Time { return time.Unix(1, 0) }}
	manifest, err := service.Create(ctx, archive, "correct horse battery staple", false)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte("synthetic-secret-value")) || bytes.Contains(ciphertext, []byte("agentdeck.sqlite3")) {
		t.Fatal("encrypted archive exposes plaintext")
	}
	if contains(manifest.Included, sessionsName) {
		t.Fatalf("default backup included sessions: %#v", manifest.Included)
	}
	inspected, err := service.Inspect(archive, "correct horse battery staple")
	if err != nil || inspected.SchemaVersion != 1 || inspected.AgentDeckVersion != "test" {
		t.Fatalf("Inspect = %#v, %v", inspected, err)
	}
	if _, err = service.Inspect(archive, "wrong passphrase"); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("wrong passphrase error = %v", err)
	}
	_, archiveEntries, err := readEncrypted(archive, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := hookrefusal.Read(stateRoot); !ok {
		t.Fatal("backup unexpectedly removed source refusal fixture")
	}
	if _, included := archiveEntries["credential.key"]; included {
		t.Fatal("portable backup included credential.key")
	}
	if _, included := archiveEntries[hookrefusal.Filename]; included || contains(manifest.Included, hookrefusal.Filename) {
		t.Fatal("portable backup included Hook refusal diagnostic")
	}
	if _, included := archiveEntries[providerpkg.ProjectAttributionGateFilename]; included {
		t.Fatal("portable backup included project-attribution eligibility marker")
	}
	tampered := filepath.Join(t.TempDir(), "tampered.adb")
	corrupted := append([]byte(nil), ciphertext...)
	corrupted[len(corrupted)-1] ^= 0xff
	if err = os.WriteFile(tampered, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Inspect(tampered, "correct horse battery staple"); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("tampered archive error = %v", err)
	}

	target := filepath.Join(t.TempDir(), "restored")
	if err = os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ctx, archive, target, "correct horse battery staple", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}
	assertRestoredCredential(t, ctx, target, "target-machine", "synthetic", "default", "synthetic-secret-value")
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	items, err := restored.ListProviders(ctx)
	if err != nil || len(items) != 1 || items[0].Name != "synthetic" {
		t.Fatalf("restored providers = %#v, %v", items, err)
	}
	if info, err := os.Stat(filepath.Join(target, coreName)); err != nil || info.Mode().Perm() != platform.FileMode {
		t.Fatalf("restored database mode = %v, %v", info, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != platform.DirectoryMode {
		t.Fatalf("restored state root mode = %v, %v", info.Mode(), err)
	}
	if _, err := os.Stat(filepath.Join(target, "credential.key")); err != nil {
		t.Fatalf("restored credential key: %v", err)
	}
}

func TestReadEncryptedClassifiesOpenFailuresWithoutLeakingPaths(t *testing.T) {
	assertOpenError := func(err error, code, message, path string) {
		t.Helper()
		var notFound *errdefs.NotFound
		if !errors.As(err, &notFound) || notFound.Code != code {
			t.Fatalf("open error = %#v, %v", notFound, err)
		}
		if err.Error() != message || strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("open message = %q", err.Error())
		}
	}

	missing := filepath.Join(t.TempDir(), "missing-secret-name.adb")
	_, _, err := readEncrypted(missing, "passphrase")
	assertOpenError(err, CodeArchiveNotFound, "backup archive not found", missing)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing archive does not preserve fs.ErrNotExist: %v", err)
	}

	unreadable := filepath.Join(t.TempDir(), "unreadable-secret-name.adb")
	if err = os.WriteFile(unreadable, []byte("not an archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
	_, _, err = readEncrypted(unreadable, "passphrase")
	assertOpenError(err, CodeArchiveUnreadable, "backup archive is unreadable", unreadable)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable archive does not preserve fs.ErrPermission: %v", err)
	}
}

func TestBackupIncludesSessionsOnlyWhenRequested(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	sessions, err := store.OpenSessions(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	sourceCoreGeneration, err := database.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sourceSessionEpoch, err := sessions.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = session.ReplaceDocuments(ctx, sessions.DB, "claude", "titled", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.DB.ExecContext(ctx, `UPDATE session_metadata SET custom_title='private session title',project_root='/private-machine/repository'`); err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.DB.ExecContext(ctx, `INSERT INTO session_fact_progress VALUES('x','i',1,'h',0,'','{"rows":{"s":{"project":"/private-machine/partial"}}}')`); err != nil {
		t.Fatal(err)
	}
	if err = sessions.Close(); err != nil {
		t.Fatal(err)
	}
	service := Service{Core: database, StateRoot: stateRoot, Vault: testBackupVault(t, "source-machine"), Version: "test"}
	archive := filepath.Join(t.TempDir(), "with-sessions.adb")
	manifest, err := service.Create(ctx, archive, "passphrase", true)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(manifest.Included, sessionsName) {
		t.Fatalf("included = %#v", manifest.Included)
	}
	if manifest.DatabaseSchemas[sessionsName] != sessionSnapshotSchemaVersion {
		t.Fatalf("session schema = %#v", manifest.DatabaseSchemas)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}
	restoredBytes, err := os.ReadFile(filepath.Join(target, sessionsName))
	if err != nil || strings.Contains(string(restoredBytes), "private session title") || strings.Contains(string(restoredBytes), "/private-machine/") || !strings.Contains(string(restoredBytes), "titled") {
		t.Fatalf("titles and resolved paths must stay on this machine: %v", err)
	}
	restoredCore, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	restoredCoreGeneration, err := restoredCore.DerivedSnapshotGeneration(ctx)
	if closeErr := restoredCore.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	if restoredCoreGeneration.Epoch == sourceCoreGeneration.Epoch || !restoredCoreGeneration.Dirty {
		t.Fatalf("restored core generation=%#v source=%#v", restoredCoreGeneration, sourceCoreGeneration)
	}
	restoredSessions, err := store.OpenSessionsReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	restoredSessionEpoch, err := restoredSessions.SessionIndexEpoch(ctx)
	if closeErr := restoredSessions.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	if restoredSessionEpoch == sourceSessionEpoch {
		t.Fatalf("restored session epoch=%d source=%d", restoredSessionEpoch, sourceSessionEpoch)
	}
}

func TestBackupSessionSnapshotUsesLiteralStateRoot(t *testing.T) {
	const selected, neighbor = "selected-session-marker", "neighbor-session-marker"
	for _, tc := range []struct {
		name                              string
		hasSelected, hasNeighbor, include bool
	}{
		{"two-roots", true, true, true},
		{"single-root", true, false, true},
		{"sessions-excluded", true, true, false},
		{"sessions-absent", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			parent := t.TempDir()
			root := filepath.Join(parent, "run%41")
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			seed := func(dir, marker string) {
				t.Helper()
				sessions, err := store.OpenSessions(ctx, dir)
				if err != nil {
					t.Fatal(err)
				}
				defer sessions.Close()
				if err := session.ReplaceDocuments(ctx, sessions.DB, "claude", marker, nil); err != nil {
					t.Fatal(err)
				}
			}
			if tc.hasSelected {
				seed(root, selected)
			}
			if tc.hasNeighbor {
				seed(filepath.Join(parent, "runA"), neighbor)
			}

			service := Service{Core: core, StateRoot: root, Vault: testBackupVault(t, "source-machine")}
			archive := filepath.Join(t.TempDir(), "backup.adb")
			if _, err := service.Create(ctx, archive, "passphrase", tc.include); err != nil {
				t.Fatal(err)
			}
			manifest, entries, err := readEncrypted(archive, "passphrase")
			if err != nil {
				t.Fatal(err)
			}
			data, included := entries[sessionsName]
			want := tc.hasSelected && tc.include
			if included != want || contains(manifest.Included, sessionsName) != want {
				t.Fatalf("session entry = %v, manifest = %v, want included = %v", included, manifest.Included, want)
			}
			if !tc.hasSelected {
				if _, err := os.Stat(filepath.Join(root, sessionsName)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("missing session database was created: %v", err)
				}
			}
			if want {
				gotSelected := bytes.Contains(data, []byte(selected))
				gotNeighbor := bytes.Contains(data, []byte(neighbor))
				if !gotSelected || gotNeighbor {
					t.Fatalf("decrypted session markers: run%%41 = %v, runA = %v", gotSelected, gotNeighbor)
				}
			}
		})
	}
}

func TestBackupDoesNotChangeExistingDestinationParentMode(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	parent := filepath.Join(t.TempDir(), "exports")
	if err = os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err = (Service{Core: database, StateRoot: stateRoot, Vault: testBackupVault(t, "source-machine")}).Create(ctx, filepath.Join(parent, "portable.adb"), "passphrase", false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(parent)
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("destination parent mode = %v, %v", info.Mode(), err)
	}
}

func TestBackupDoesNotOverwriteExistingDestination(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	destination := filepath.Join(t.TempDir(), "existing.adb")
	original := []byte("existing backup")
	if err = os.WriteFile(destination, original, platform.FileMode); err != nil {
		t.Fatal(err)
	}
	service := Service{Core: database, StateRoot: stateRoot, Vault: testBackupVault(t, "source-machine")}
	if _, err = service.Create(ctx, destination, "passphrase", false); !errors.Is(err, ErrDestinationExists) {
		t.Fatalf("backup existing destination error = %v", err)
	}
	contents, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contents, original) {
		t.Fatalf("existing destination changed: %q", contents)
	}
}

// Codex PR #5 twelfth review, P2: quota.statusline asserts a capture route
// the restore never installs -- ~/.claude/settings.json and the
// prior-command sidecar are both machine-local and neither travels in the
// archive. Restoring consent verbatim from the source state would report
// capture enabled on the target with no route actually present.
func TestRestoreClearsStatusLineConsentAsMachineLocal(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := quota.SaveSettings(ctx, database, quota.Settings{
		ProbeEnabled: true, ProbeClients: []quota.Client{quota.ClientCodex, quota.ClientClaude},
		ProbeInterval: 5 * time.Minute, AlertThresholds: []float64{75, 90}, ResetNotice: true,
		StatusLineConsent: true,
	}); err != nil {
		t.Fatal(err)
	}
	execAll(t, database.DB, `INSERT INTO settings(key,value) VALUES('quota.statusline.antigravity','true')`)

	vault := credentialvault.New(stateRoot, syntheticMachineIdentity("source-machine"))
	service := Service{Core: database, StateRoot: stateRoot, Vault: vault, Version: "test", Now: func() time.Time { return time.Unix(1, 0) }}
	archive := filepath.Join(stateRoot, "backups", "portable", "sample.adb")
	if _, err = service.Create(ctx, archive, "correct horse battery staple", false); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "restored")
	if err = os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ctx, archive, target, "correct horse battery staple", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}

	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	settings, err := quota.LoadSettings(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	if settings.StatusLineConsent {
		t.Fatal("StatusLineConsent = true after restore, want it cleared since no route was actually installed on the target")
	}
	if count := scalar[int](t, restored.DB, `SELECT count(*) FROM settings WHERE key IN ('quota.statusline','quota.statusline.antigravity')`); count != 0 {
		t.Fatalf("restored capture consent settings = %d, want 0", count)
	}
	if !settings.ProbeEnabled {
		t.Fatal("ProbeEnabled = false after restore, want the unrelated reading switch preserved")
	}
}

func TestRestoreDiscardsAccountBoundQuotaState(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 2, 6, 0, 0, 0, time.UTC)
	state := filepath.Join(t.TempDir(), "source")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	vault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "synthetic", Endpoint: "https://example.invalid", CredentialRef: "synthetic-ref", Multiplier: "1", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, "synthetic-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('fixture','codex','session','event',?,'model',123,'synthetic.jsonl',0)`, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	settings := quota.Settings{ProbeEnabled: true, ProbeClients: []quota.Client{quota.ClientCodex, quota.ClientClaude}, ProbeInterval: 5 * time.Minute, AlertThresholds: []float64{75, 90}, ResetNotice: true, StatusLineConsent: true}
	if err = quota.SaveSettings(ctx, database, settings); err != nil {
		t.Fatal(err)
	}
	sourceQuota := quota.NewStore(database.DB)
	for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
		src := quota.SourceCodex
		if client == quota.ClientClaude {
			src = quota.SourceClaudeStatusLine
		}
		obs := quota.Observation{Client: client, AccountID: "account-A", WindowKey: "five_hour", Source: src, ObservedAt: now, WindowMinutes: 300, UsedPercent: 91, ResetsAt: now.Add(time.Hour)}
		if _, _, _, err = sourceQuota.Record(ctx, obs); err != nil {
			t.Fatal(err)
		}
		if err = sourceQuota.PutEnvelope(ctx, quota.EnvelopeRecord{Client: client, AccountID: "account-A", Applicable: true, Source: src, ObservedAt: now, Plan: "source-plan", ResetAllowance: quota.ResetAllowance{Remaining: 3, HasRemaining: true}, Billing: quota.Billing{Balance: 42, HasBalance: true}}); err != nil {
			t.Fatal(err)
		}
		if err = sourceQuota.PutEnvelopeFailure(ctx, client, quota.ReasonProbeFailed, now, now.Add(time.Hour), now); err != nil {
			t.Fatal(err)
		}
		if _, err = database.DB.ExecContext(ctx, `INSERT INTO quota_alert_notices_v2(client,window_key,kind,threshold,instance_unix,notified_at) VALUES(?,'five_hour','threshold',90,?,?)`, string(client), obs.ResetsAt.Unix(), now.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), "portable.adb")
	if _, err = (Service{Core: database, StateRoot: state, Vault: vault}).Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for _, table := range []string{"quota_windows_v2", "quota_envelopes_v2", "quota_alert_notices_v2"} {
		var count int
		if err = restored.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("restored %s has %d source-account rows, want none", table, count)
		}
		if err = database.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 2 {
			t.Errorf("source %s count = %d, want 2 unchanged", table, count)
		}
	}
	gotSettings, err := quota.LoadSettings(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	settings.StatusLineConsent = false
	if !reflect.DeepEqual(gotSettings, settings) {
		t.Errorf("settings = %#v, want %#v", gotSettings, settings)
	}
	assertRestoredCredential(t, ctx, target, "target-machine", "synthetic", "default", "synthetic-secret")
	var tokens int
	if err = restored.DB.QueryRowContext(ctx, "SELECT input_tokens FROM usage_events WHERE event_key='fixture'").Scan(&tokens); err != nil || tokens != 123 {
		t.Fatalf("usage tokens = %d, %v", tokens, err)
	}
	targetQuota := quota.NewStore(restored.DB)
	assertNoSource := func(stage string) {
		t.Helper()
		for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
			windows, e := targetQuota.Windows(ctx, client)
			if e != nil {
				t.Fatal(e)
			}
			if len(windows) != 0 {
				t.Errorf("%s: %s exposes source windows: %#v", stage, client, windows)
			}
			rec, _, e := targetQuota.Envelope(ctx, client)
			if e != nil {
				t.Fatal(e)
			}
			if rec.Plan != "" || rec.ResetAllowance.HasRemaining || rec.Billing.HasBalance {
				t.Errorf("%s: %s exposes source envelope: %#v", stage, client, rec)
			}
		}
	}
	assertNoSource("before probe")
	scheduler := quota.Scheduler{Store: targetQuota, Interval: 5 * time.Minute, Now: func() time.Time { return now.Add(time.Minute) }, ProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
		return quota.CodexResult{}, errors.New("synthetic offline")
	}}
	scheduler.Run(ctx, quota.ClientCodex, quota.TriggerManual, true)
	assertNoSource("failed target probe")
	scheduler.ProbeCodex = func(_ context.Context, at time.Time, _ time.Duration) (quota.CodexResult, error) {
		return quota.CodexResult{AccountID: "account-B", Plan: "target-plan", Windows: []quota.Observation{{Client: quota.ClientCodex, AccountID: "account-B", WindowKey: "five_hour", Source: quota.SourceCodex, ObservedAt: at, WindowMinutes: 300, UsedPercent: 17, ResetsAt: now.Add(time.Hour)}}}, nil
	}
	scheduler.Run(ctx, quota.ClientCodex, quota.TriggerManual, true)
	windows, err := targetQuota.Windows(ctx, quota.ClientCodex)
	if err != nil || len(windows) != 1 || windows[0].UsedPercent != 17 || windows[0].HasObservedResetAt {
		t.Fatalf("target B windows = %#v, %v", windows, err)
	}
	rec, ok, err := targetQuota.Envelope(ctx, quota.ClientCodex)
	if err != nil || !ok || rec.Plan != "target-plan" || rec.Failure != "" || rec.ResetAllowance.HasRemaining || rec.Billing.HasBalance {
		t.Fatalf("target B envelope = %#v, %v", rec, err)
	}
}

func TestRestoreRollsBackQuotaCleanupFailure(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "source")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := Service{Core: database, StateRoot: state, Vault: testBackupVault(t, "source-machine")}
	clean := filepath.Join(t.TempDir(), "portable.adb")
	if _, err = service.Create(ctx, clean, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	const refuse = `INSERT INTO quota_envelopes_v2(client) VALUES('codex');
		CREATE TRIGGER reject_quota_cleanup BEFORE DELETE ON quota_envelopes_v2 BEGIN SELECT RAISE(ABORT, 'synthetic cleanup failure'); END;`
	execAll(t, database.DB, refuse)
	destination := filepath.Join(t.TempDir(), "blocked.adb")
	if _, err = service.Create(ctx, destination, "passphrase", false); err == nil || !strings.Contains(err.Error(), "synthetic cleanup failure") {
		t.Fatalf("Create error = %v, want synthetic cleanup failure", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed export left an archive: %v", err)
	}
	archive := tamperCore(t, clean, func(db *sql.DB) { execAll(t, db, refuse) })
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%t", existing), func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "target")
			if existing {
				if err := os.Mkdir(target, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(target, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); err == nil || !strings.Contains(err.Error(), "synthetic cleanup failure") {
				t.Fatalf("Restore error = %v", err)
			}
			if existing {
				entries, err := os.ReadDir(target)
				if err != nil || len(entries) != 0 {
					t.Fatalf("target rollback: %v, %v", entries, err)
				}
				info, err := os.Stat(target)
				if err != nil || info.Mode().Perm() != 0755 {
					t.Fatalf("target mode rollback: %v, %v", info, err)
				}
			} else if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("new target remains: %v", err)
			}
		})
	}
	var count int
	if err = database.DB.QueryRowContext(ctx, "SELECT count(*) FROM quota_envelopes_v2").Scan(&count); err != nil || count != 1 {
		t.Fatalf("source changed: %d, %v", count, err)
	}
}

func TestRestoreRejectsUnsupportedSessionSchema(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	sessions, err := store.OpenSessions(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err = sessions.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "with-sessions.adb")
	if _, err = (Service{Core: database, StateRoot: stateRoot, Vault: testBackupVault(t, "source-machine")}).Create(ctx, archive, "passphrase", true); err != nil {
		t.Fatal(err)
	}
	manifest, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	manifest.DatabaseSchemas[sessionsName]++
	entries[manifestName], err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	tampered := filepath.Join(t.TempDir(), "unsupported-session.adb")
	if err = writeEncrypted(tampered, "passphrase", entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ctx, tampered, filepath.Join(t.TempDir(), "target"), "passphrase", syntheticMachineIdentity("target-machine")); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("Restore error = %v", err)
	}
}

func TestRestoreRejectsNonEmptyTargetWithoutChangingIt(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	vault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "synthetic", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientClaude}}, "archive-secret"); err != nil {
		t.Fatal(err)
	}
	service := Service{Core: database, StateRoot: stateRoot, Vault: vault, Version: "test"}
	archive := filepath.Join(t.TempDir(), "sample.adb")
	if _, err = service.Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err = os.Mkdir(target, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "keep")
	if err = os.WriteFile(marker, []byte("unchanged"), platform.FileMode); err != nil {
		t.Fatal(err)
	}
	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("Restore error = %v", err)
	}
	if contents, readErr := os.ReadFile(marker); readErr != nil || string(contents) != "unchanged" {
		t.Fatalf("target changed after rejection: %q, %v", contents, readErr)
	}
}

func TestRestoreRejectsInvalidArchivesBeforeTouchingTarget(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	const sourceCredential = "synthetic-restore-boundary-value"
	const archivePassphrase = "synthetic-archive-passphrase"
	vault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: vault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "restore-boundary", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, sourceCredential); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "valid.adb")
	if _, err = (Service{Core: database, StateRoot: stateRoot, Vault: vault, Version: "test"}).Create(ctx, archive, archivePassphrase, false); err != nil {
		t.Fatal(err)
	}

	writeMalformedArchive := func(t *testing.T, name string, mutate func(*Manifest, map[string][]byte)) string {
		t.Helper()
		manifest, entries, readErr := readEncrypted(archive, archivePassphrase)
		if readErr != nil {
			t.Fatal(readErr)
		}
		mutate(&manifest, entries)
		manifestBytes, marshalErr := json.Marshal(manifest)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		entries[manifestName] = manifestBytes
		path := filepath.Join(t.TempDir(), name+".adb")
		if writeErr := writeEncrypted(path, archivePassphrase, entries, time.Unix(1, 0)); writeErr != nil {
			t.Fatal(writeErr)
		}
		return path
	}

	cases := []struct {
		name           string
		existingTarget bool
		unusableTarget bool
		prepare        func(*testing.T) (string, string)
	}{
		{
			name: "wrong passphrase leaves nonexistent target absent",
			prepare: func(t *testing.T) (string, string) {
				return archive, "wrong-passphrase"
			},
		},
		{
			name:           "truncated archive preserves empty target mode",
			existingTarget: true,
			prepare: func(t *testing.T) (string, string) {
				ciphertext, readErr := os.ReadFile(archive)
				if readErr != nil {
					t.Fatal(readErr)
				}
				path := filepath.Join(t.TempDir(), "truncated.adb")
				if writeErr := os.WriteFile(path, ciphertext[:len(ciphertext)/2], platform.FileMode); writeErr != nil {
					t.Fatal(writeErr)
				}
				return path, archivePassphrase
			},
		},
		{
			name: "missing required entry leaves target absent",
			prepare: func(t *testing.T) (string, string) {
				return writeMalformedArchive(t, "missing-core", func(_ *Manifest, entries map[string][]byte) {
					delete(entries, coreName)
				}), archivePassphrase
			},
		},
		{
			name: "hash mismatch leaves target absent without exposing sensitive input",
			prepare: func(t *testing.T) (string, string) {
				return writeMalformedArchive(t, "hash-mismatch", func(manifest *Manifest, _ map[string][]byte) {
					manifest.Entries[0].SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
				}), archivePassphrase
			},
		},
		{
			name: "unexpected path leaves target absent",
			prepare: func(t *testing.T) (string, string) {
				return writeMalformedArchive(t, "unexpected-entry", func(_ *Manifest, entries map[string][]byte) {
					entries["unexpected"] = []byte("synthetic")
				}), archivePassphrase
			},
		},
		{
			name: "duplicate entry leaves target absent",
			prepare: func(t *testing.T) (string, string) {
				manifest, entries, readErr := readEncrypted(archive, archivePassphrase)
				if readErr != nil {
					t.Fatal(readErr)
				}
				path := filepath.Join(t.TempDir(), "duplicate.adb")
				writeEncryptedArchiveWithDuplicate(t, path, archivePassphrase, entries, manifest.CreatedAt, coreName)
				return path, archivePassphrase
			},
		},
		{
			name:           "invalid archive is rejected before unusable target",
			unusableTarget: true,
			prepare: func(t *testing.T) (string, string) {
				return writeMalformedArchive(t, "ordering-probe", func(_ *Manifest, entries map[string][]byte) {
					delete(entries, coreName)
				}), archivePassphrase
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			archivePath, passphrase := test.prepare(t)
			target := filepath.Join(t.TempDir(), "target")
			if test.unusableTarget {
				parent := filepath.Join(t.TempDir(), "regular-file")
				if writeErr := os.WriteFile(parent, []byte("unchanged"), platform.FileMode); writeErr != nil {
					t.Fatal(writeErr)
				}
				target = filepath.Join(parent, "target")
			} else if test.existingTarget {
				if mkdirErr := os.Mkdir(target, 0o755); mkdirErr != nil {
					t.Fatal(mkdirErr)
				}
				if chmodErr := os.Chmod(target, 0o755); chmodErr != nil {
					t.Fatal(chmodErr)
				}
			}

			_, restoreErr := Restore(ctx, archivePath, target, passphrase, syntheticMachineIdentity("target-machine"))
			if restoreErr == nil {
				t.Fatal("Restore succeeded, want invalid archive")
			}
			if strings.Contains(restoreErr.Error(), sourceCredential) || strings.Contains(restoreErr.Error(), archivePassphrase) || strings.Contains(restoreErr.Error(), passphrase) {
				t.Fatal("restore error exposed sensitive test input")
			}
			if !errors.Is(restoreErr, ErrInvalidArchive) {
				t.Fatal("Restore returned a non-invalid-archive error")
			}
			if test.unusableTarget {
				contents, readErr := os.ReadFile(filepath.Dir(target))
				if readErr != nil || string(contents) != "unchanged" {
					t.Fatalf("unusable target parent changed: %v", readErr)
				}
				return
			}
			assertRestoreTargetUnchanged(t, target, test.existingTarget)
		})
	}
}

func writeEncryptedArchiveWithDuplicate(t *testing.T, destination, passphrase string, entries map[string][]byte, createdAt time.Time, duplicate string) {
	t.Helper()
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, platform.FileMode)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := age.Encrypt(file, recipient)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(encrypted)
	for _, name := range sortedKeys(entries) {
		data := entries[name]
		header := &tar.Header{Name: name, Mode: int64(platform.FileMode), Size: int64(len(data)), ModTime: createdAt}
		if err = archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err = archive.Write(data); err != nil {
			t.Fatal(err)
		}
		if name == duplicate {
			if err = archive.WriteHeader(header); err != nil {
				t.Fatal(err)
			}
			if _, err = archive.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err = encrypted.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertRestoreTargetUnchanged(t *testing.T, target string, existed bool) {
	t.Helper()
	info, err := os.Stat(target)
	if !existed {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("target exists after invalid archive: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("target mode = %v, want 0755", info.Mode())
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("target entries = %v, want none", entries)
	}
}

func TestRestoreHoldsLockAndPreservesUnownedFilesDuringRollback(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	sourceVault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: sourceVault}
	for index, name := range []string{"first", "second"} {
		client := []providerpkg.Client{providerpkg.ClientCodex, providerpkg.ClientClaude}[index]
		if _, err = providers.Add(ctx, providerpkg.Definition{Name: name, Endpoint: "https://example.invalid", Clients: []providerpkg.Client{client}}, []string{"first-secret", "second-secret"}[index]); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), "sample.adb")
	if _, err = (Service{Core: database, StateRoot: stateRoot, Vault: sourceVault, Version: "test"}).Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err = os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "concurrent-marker")
	lockObserved := false
	failingIdentity := func(ctx context.Context) (string, error) {
		lock, lockErr := store.AcquireLock(ctx, target, 0)
		if errors.Is(lockErr, store.ErrStateBusy) {
			lockObserved = true
		} else if lockErr == nil {
			_ = lock.Release()
		} else {
			return "", lockErr
		}
		if writeErr := os.WriteFile(marker, []byte("keep"), platform.FileMode); writeErr != nil {
			return "", writeErr
		}
		return "", errors.New("synthetic machine identity failure")
	}
	if _, err = Restore(ctx, archive, target, "passphrase", failingIdentity); err == nil {
		t.Fatal("Restore succeeded")
	}
	if !lockObserved {
		t.Fatal("restore did not hold the state lock while sealing credentials")
	}
	if info, statErr := os.Stat(target); statErr != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("failed restore target mode = %v, %v", info.Mode(), statErr)
	}
	if contents, readErr := os.ReadFile(marker); readErr != nil || string(contents) != "keep" {
		t.Fatalf("failed restore removed unowned marker: %q, %v", contents, readErr)
	}
	entries, readErr := os.ReadDir(target)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(marker) {
		t.Fatalf("failed restore retained files: %v, %v", entries, readErr)
	}
}

func TestRestoreDoesNotOwnCredentialKeyCreatedByConcurrentProcess(t *testing.T) {
	ctx := context.Background()
	stateRoot := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	sourceVault := testBackupVault(t, "source-machine")
	providers := providerpkg.Service{Store: database, Vault: sourceVault}
	if _, err = providers.Add(ctx, providerpkg.Definition{Name: "concurrent", Endpoint: "https://example.invalid", Clients: []providerpkg.Client{providerpkg.ClientCodex}}, "synthetic-secret"); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "sample.adb")
	if _, err = (Service{Core: database, StateRoot: stateRoot, Vault: sourceVault, Version: "test"}).Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "target")
	if err = os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	originalInitializer := initializeRestoreCredentialKey
	t.Cleanup(func() { initializeRestoreCredentialKey = originalInitializer })
	var externalKey []byte
	initializeRestoreCredentialKey = func(ctx context.Context, vault *credentialvault.Vault) (bool, error) {
		contender := credentialvault.New(target, syntheticMachineIdentity("target-machine"))
		created, createErr := contender.InitializeNew(ctx)
		if createErr != nil || !created {
			return false, errors.Join(createErr, errors.New("concurrent credential key was not created"))
		}
		externalKey, createErr = os.ReadFile(contender.KeyPath())
		if createErr != nil {
			return false, createErr
		}
		return originalInitializer(ctx, vault)
	}

	if _, err = Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target-machine")); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("Restore error = %v, want target conflict", err)
	}
	keyPath := filepath.Join(target, "credential.key")
	contents, readErr := os.ReadFile(keyPath)
	if readErr != nil || !bytes.Equal(contents, externalKey) {
		t.Fatalf("restore removed or replaced concurrent key: %x, %v", contents, readErr)
	}
	entries, readErr := os.ReadDir(target)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(keyPath) {
		t.Fatalf("failed restore retained unexpected files: %v, %v", entries, readErr)
	}
}

func TestWriteNewPrivateFileNeverOverwritesExistingState(t *testing.T) {
	path := filepath.Join(t.TempDir(), coreName)
	if err := os.WriteFile(path, []byte("existing"), platform.FileMode); err != nil {
		t.Fatal(err)
	}
	if _, err := writeNewPrivateFile(path, []byte("replacement")); err == nil {
		t.Fatal("writeNewPrivateFile overwrote existing file")
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "existing" {
		t.Fatalf("existing file = %q, %v", contents, err)
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestPortableQuotaIdentityScrubsCoreBytes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	const old = "former-displayed-mailbox-identity-sentinel"
	const current = "current-display-and-comparison-sentinel"
	const source = "portable-identity-source-sentinel"
	const attempted = "portable-usage-attempted-at-sentinel"
	const window = "portable-quota-window-sentinel"
	const display = "portable-private-display-sentinel"
	const notice = "portable-quota-notice-sentinel"
	const sample = "portable-legacy-sample-sentinel"
	const agySample = "portable-antigravity-sample-sentinel"
	const claudeConsent = "portable-claude-consent-sentinel"
	const agyConsent = "portable-antigravity-consent-sentinel"
	const agySampleChangeKey = "quota.statusline.antigravity.sample_account_change"
	const agySampleChangeDigest = "915f676435214a3308c8d0719fed9ff6c5d8cb1caf25c7cd21358f98c8408840"
	const agySampleIDDigest = "4760311b993dc4790a82feabd6f3ed7655e43c5ad664eb7bcc7b2b3a74728eff"
	const agySampleChange = `{"generation":7,"samples":[{"session_digest":"` + agySampleChangeDigest + `","sample_digest":"` + agySampleIDDigest + `"}]}`
	markers := []string{old, current, source, attempted, display, window, notice, sample, agySample, claudeConsent, agyConsent, agySampleChangeKey, agySampleChangeDigest, agySampleIDDigest}
	tables := []string{"quota_windows_v2", "quota_envelopes_v2", "quota_identities", "quota_alert_notices_v2", "quota_session_samples", "quota_antigravity_samples", "quota_display_state"}
	seed := func(db *sql.DB) {
		t.Helper()
		execAll(t, db, "PRAGMA secure_delete=OFF")
		if _, err := db.Exec(`
			INSERT OR REPLACE INTO quota_display_state(client,epoch,generation,successor_generation,baseline_correlation,baseline_key_id,suspended_windows,rejected_caches)
 VALUES('claude',1,7,8,:display,:display,'[{"observed_at":"2034-03-02T10:00:00Z"}]','[{"at":"2034-03-01T10:00:00Z"}]');
 INSERT INTO quota_identities(client,email_masked,org_name,baseline_correlation,identity_source)
				VALUES('claude',:old,:old,:old,:source);
			UPDATE quota_identities SET email_masked=:current,org_name=:current,baseline_correlation=:current;
			INSERT INTO quota_envelopes_v2(client,plan_unsafe,usage_attempted_at,usage_unchanged_runs,usage_interval_seconds)
				VALUES('claude',1,:attempted,3,300);
			INSERT INTO quota_windows_v2(client,window_key,source,observed_at,used_percent,resets_at,account_evidence,label)
				VALUES('claude','five_hour','claude_status_line','2026-11-27T00:00:00Z',25,'2026-11-27T05:00:00Z',1,:window);
			INSERT INTO quota_alert_notices_v2(client,window_key,kind,instance_unix,notified_at)
				VALUES('claude',:notice,'threshold',1,'2026-11-27T00:00:00Z');
			INSERT INTO quota_session_samples(client,slot,generation,session_id,started_at,start_json)
				VALUES('claude','active',:sample,'session','2026-11-27T00:00:00Z','{}');
			INSERT INTO quota_antigravity_samples(slot,sample_id,session_id,status,context_generation,endpoint_token,registered_at,registered_mono)
				VALUES('active',:agy_sample,'session','pending_start',7,'portable-token','2026-11-27T00:00:00Z',0);
			INSERT INTO settings(key,value) VALUES('quota.statusline',:claude_consent),('quota.statusline.antigravity',:agy_consent),
				(:agy_change_key,:agy_change);
			UPDATE quota_cycle SET seq=7,revalidate_seq=4;`,
			sql.Named("old", old), sql.Named("current", current), sql.Named("source", source), sql.Named("attempted", attempted),
			sql.Named("display", display), sql.Named("window", window), sql.Named("notice", notice), sql.Named("sample", sample), sql.Named("agy_sample", agySample),
			sql.Named("claude_consent", claudeConsent), sql.Named("agy_consent", agyConsent),
			sql.Named("agy_change_key", agySampleChangeKey), sql.Named("agy_change", agySampleChange)); err != nil {
			t.Fatal(err)
		}
	}
	assertScrubbed := func(db *sql.DB, data []byte) {
		t.Helper()
		for _, sentinel := range markers {
			if bytes.Contains(data, []byte(sentinel)) {
				t.Errorf("core contains non-portable sentinel %q", sentinel)
			}
		}
		for _, table := range tables {
			if count := rowCount(t, db, table); count != 0 {
				t.Errorf("core %s has %d local rows, want none", table, count)
			}
		}
		if count := scalar[int](t, db, `SELECT count(*) FROM settings WHERE key GLOB 'quota.statusline*'`); count != 0 {
			t.Errorf("core has %d local StatusLine settings, want none", count)
		}
		if count := scalar[int](t, db, `SELECT count(*) FROM quota_cycle WHERE singleton=1 AND seq=0 AND revalidate_seq=0`); count != 1 {
			t.Errorf("quota cycle was not reset: %d", count)
		}
	}
	seed(core.DB)
	archive := filepath.Join(t.TempDir(), "portable.adb")
	if _, err := (Service{Core: core, StateRoot: root, Vault: testBackupVault(t, "source")}).Create(ctx, archive, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	_, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	assertScrubbed(openCoreBytes(t, entries[coreName]).DB, entries[coreName])
	for _, table := range tables {
		if count := rowCount(t, core.DB, table); count != 1 {
			t.Errorf("export changed source %s: found %d rows, want 1", table, count)
		}
	}
	var unchanged bool
	if err := core.DB.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM quota_identities WHERE identity_source=?) AND
		EXISTS(SELECT 1 FROM quota_windows_v2 WHERE account_evidence=1) AND
		EXISTS(SELECT 1 FROM quota_envelopes_v2 WHERE usage_attempted_at=? AND usage_unchanged_runs=3 AND usage_interval_seconds=300) AND
		(SELECT count(*) FROM settings WHERE (key='quota.statusline' AND value=?) OR (key='quota.statusline.antigravity' AND value=?))=2`,
		source, attempted, claudeConsent, agyConsent).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("backup changed the source quota state: %v", err)
	}
	if value, ok, err := core.Setting(ctx, agySampleChangeKey); err != nil || !ok || value != agySampleChange {
		t.Fatalf("backup changed source sampling attribution: present=%t, %v", ok, err)
	}
	// Simulate an incoming archive from a writer that included local rows.
	dirtyArchive := tamperCore(t, archive, seed)
	target := restoreInto(t, dirtyArchive)
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	data, err := os.ReadFile(filepath.Join(target, coreName))
	if err != nil {
		t.Fatal(err)
	}
	assertScrubbed(restored.DB, data)
}

func TestAntigravityBackupRoundTripPreservesPortableOriginsAndHistory(t *testing.T) {
	ctx := context.Background()
	source := newOriginSource(t, true)
	const clients = "codex,claude,antigravity"
	if err := source.core.SetSetting(ctx, "quota.probe.clients", clients); err != nil {
		t.Fatal(err)
	}
	binding := originBinding("antigravity", "s-ok", birthOK)
	if _, err := source.core.DB.ExecContext(ctx, `INSERT INTO origin_overrides
		(client,session_id,binding_digest,binding_limited,binding_state,value,revision,updated_at)
		VALUES('antigravity','s-ok',?,0,'matched','work',7,?)`, binding.Digest, fixtureNow.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	const pricingFact = `{"version":1,"billing_channel":"subscription"}`
	if _, err := source.core.DB.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('agy-history','antigravity','s-ok','history','2026-10-29T10:00:00Z','gemini-fixture',42,'synthetic.jsonl',0);
		INSERT INTO usage_request_facts(event_key,facts_json) VALUES('agy-history',?)`, pricingFact); err != nil {
		t.Fatal(err)
	}
	sessions, err := store.OpenSessions(ctx, source.root)
	if err != nil {
		t.Fatal(err)
	}
	indexOn(t, sessions, "codex", "s-ok", birthOK)
	if err := sessions.Close(); err != nil {
		t.Fatal(err)
	}
	before := captureSource(t, source.core.DB)
	archive := source.archive(t, true)
	manifest, entries, err := readEncrypted(archive, "passphrase")
	if err != nil || manifest.DatabaseSchemas[coreName] != store.CurrentSchemaVersion || manifest.DatabaseSchemas[sessionsName] != 1 {
		t.Fatalf("backup schema manifest = %v: %v", manifest.DatabaseSchemas, err)
	}
	exported := openCoreBytes(t, entries[coreName])
	if got := readOverrides(t, exported.DB); !reflect.DeepEqual(got, before.overrides) {
		t.Fatalf("archive changed portable overrides: got %+v, want %+v", got, before.overrides)
	}
	target := restoreInto(t, archive)
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	after := captureSource(t, restored.DB)
	wantOverrides := append([]overrideRow(nil), before.overrides...)
	for i := range wantOverrides {
		wantOverrides[i].state = "unmatched"
	}
	if !reflect.DeepEqual(after.overrides, wantOverrides) || after.preference != before.preference {
		t.Fatalf("restored overrides or scope preference changed: %+v", after)
	}
	if after.epoch == before.epoch {
		t.Fatal("restored core reused the source epoch")
	}
	for _, table := range []string{"origin_mutations", "session_origins", "origin_evidence", "origin_adapter_runs"} {
		if got := rowCount(t, restored.DB, table); got != 0 {
			t.Errorf("restored %s has %d derived rows", table, got)
		}
	}
	if value, ok, err := restored.Setting(ctx, "quota.probe.clients"); err != nil || !ok || value != clients {
		t.Fatalf("restored client selection = %q, present=%t: %v", value, ok, err)
	}
	if tokens := scalar[int](t, restored.DB, `SELECT input_tokens FROM usage_events WHERE event_key='agy-history' AND client='antigravity'`); tokens != 42 {
		t.Errorf("restored historical tokens = %d, want 42", tokens)
	}
	if fact := scalar[string](t, restored.DB, `SELECT facts_json FROM usage_request_facts WHERE event_key='agy-history'`); fact != pricingFact {
		t.Errorf("restored pricing fact = %q, want %q", fact, pricingFact)
	}
	index, err := store.OpenSessionsReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	snapshot, err := session.ReadIndexSnapshot(ctx, index.DB, "")
	if err != nil || len(snapshot.Sessions) != 1 || snapshot.Sessions[0].Client != "codex" || snapshot.Sessions[0].SessionID != "s-ok" {
		t.Fatalf("restored explicit index = %+v: %v", snapshot.Sessions, err)
	}

	for _, test := range []struct {
		name, update string
		ahead        bool
	}{
		{"unknown_client", `UPDATE origin_overrides SET client='unsupported' WHERE client='antigravity'`, false},
		{"schema_ahead", fmt.Sprintf(`UPDATE schema_metadata SET version=%d`, store.CurrentSchemaVersion+1), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := tamperCore(t, archive, func(db *sql.DB) { execAll(t, db, test.update) })
			target := filepath.Join(t.TempDir(), "target")
			if _, err := Restore(ctx, invalid, target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restore returned %v, want invalid archive", err)
			} else if test.ahead {
				var ahead *store.SchemaAhead
				if !errors.As(err, &ahead) || ahead.Stored != store.CurrentSchemaVersion+1 || ahead.Supported != store.CurrentSchemaVersion {
					t.Fatalf("restore returned %v, want schema_ahead (%d > %d)", err, store.CurrentSchemaVersion+1, store.CurrentSchemaVersion)
				}
			}
			if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("rejected archive touched the target: %v", err)
			}
		})
	}
}

func removeSourceRowIdentityFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	execAll(t, db, `ALTER TABLE quota_windows_v2 DROP COLUMN presentation_evidence;
		ALTER TABLE quota_windows_v2 DROP COLUMN effective_interval_seconds;
        ALTER TABLE quota_windows_v2 DROP COLUMN expected_update_at;
        ALTER TABLE quota_envelopes_v2 DROP COLUMN rejected_through_seq;
        DROP TABLE quota_display_state;
		DROP TABLE usage_correction_evidence;
		DROP TABLE usage_replay_pending;
		ALTER TABLE usage_source_files DROP COLUMN client;
		ALTER TABLE usage_source_files DROP COLUMN source_kind;
		ALTER TABLE usage_source_files DROP COLUMN format_id;
		ALTER TABLE usage_source_files DROP COLUMN adapter_cursor`)
}

func makeBackupSchema39Fixture(t *testing.T, db *sql.DB) {
	t.Helper()
	removeSourceRowIdentityFixture(t, db)
	execAll(t, db, `ALTER TABLE usage_source_files DROP COLUMN antigravity_proof;
		DROP TRIGGER quota_antigravity_samples_on_session_delete;
		DROP TABLE quota_antigravity_samples;
		ALTER TABLE quota_windows_v2 DROP COLUMN used_percent_known;
		ALTER TABLE quota_windows_v2 DROP COLUMN remaining_amount;
		ALTER TABLE quota_windows_v2 DROP COLUMN pool_key;
		ALTER TABLE quota_windows_v2 DROP COLUMN precision_pp;
		ALTER TABLE quota_windows_v2 DROP COLUMN disabled;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN credits_account_evidence;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN credits_observed_at;
		UPDATE schema_metadata SET version=39`)
}

func TestAntigravityBackupScrubsAndRestoresSchema39(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	makeBackupSchema39Fixture(t, core.DB)
	const sentinel = "archived-local-schema39-window"
	seed := func(db *sql.DB) {
		execAll(t, db, `INSERT INTO quota_windows_v2(client,window_key,source,observed_at,label,used_percent,resets_at)
			VALUES('claude','five_hour','claude_status_line','2026-11-27T00:00:00Z','`+sentinel+`',25,'2026-11-27T05:00:00Z');
			INSERT INTO settings VALUES('quota.statusline','on')`)
	}
	seed(core.DB)
	archive := filepath.Join(t.TempDir(), "schema39.adb")
	manifest, err := (Service{Core: core, StateRoot: root, Vault: testBackupVault(t, "source")}).Create(ctx, archive, "passphrase", false)
	if err != nil || manifest.DatabaseSchemas[coreName] != 39 {
		t.Fatalf("exported core schema = %v: %v", manifest.DatabaseSchemas, err)
	}
	_, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	exported := openCoreBytes(t, entries[coreName])
	if rowCount(t, exported.DB, "quota_windows_v2") != 0 || rowCount(t, exported.DB, "settings") != 0 || bytes.Contains(entries[coreName], []byte(sentinel)) {
		t.Fatal("schema 39 export retained local quota data")
	}
	target := restoreInto(t, tamperCore(t, archive, seed))
	restored, err := store.OpenReadOnly(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if version, err := restored.SchemaVersion(ctx); err != nil || version != store.CurrentSchemaVersion {
		t.Fatalf("restored schema %d, want %d: %v", version, store.CurrentSchemaVersion, err)
	}
	if rowCount(t, restored.DB, "quota_windows_v2") != 0 || rowCount(t, restored.DB, "quota_antigravity_samples") != 0 || rowCount(t, restored.DB, "settings") != 0 {
		t.Fatal("schema 39 restore retained local quota data")
	}
	data, err := os.ReadFile(filepath.Join(target, coreName))
	if err != nil || bytes.Contains(data, []byte(sentinel)) {
		t.Fatalf("restored core did not remove old window bytes: %v", err)
	}
}

func TestRestoreQuotaIdentityCompactsExternalEmptyTable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	// Model an archive from the published identity schema.
	// Restore must migrate it as well as compact it.
	makeBackupSchema39Fixture(t, core.DB)
	if _, err := core.DB.Exec(`DROP TRIGGER quota_samples_on_session_delete;
		DROP TRIGGER quota_samples_on_provider_selection;
		DROP TRIGGER quota_samples_on_observed_provider;
		DROP TABLE quota_session_samples;
		DROP TABLE usage_request_facts;
		DROP TABLE price_rule_sets;
		ALTER TABLE quota_windows_v2 DROP COLUMN account_evidence;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN usage_attempted_at;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN usage_unchanged_runs;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN usage_interval_seconds;
		ALTER TABLE quota_identities DROP COLUMN identity_source;
		UPDATE schema_metadata SET version=?`, store.QuotaIdentitySchemaVersion); err != nil {
		t.Fatal(err)
	}
	sentinel := strings.Repeat("externally-deleted-quota-sentinel-", 800)
	if _, err := core.DB.Exec(`PRAGMA secure_delete=OFF;
		INSERT INTO quota_identities(client,org_name) VALUES('claude',?);
		DELETE FROM quota_identities`, sentinel); err != nil {
		t.Fatal(err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, coreName))
	if err != nil {
		t.Fatal(err)
	}
	fragment := []byte("externally-deleted-quota-sentinel-")
	if !bytes.Contains(data, fragment) {
		t.Fatal("fixture did not leave obsolete identity bytes")
	}
	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion, DatabaseSchemas: map[string]int{coreName: store.QuotaIdentitySchemaVersion},
		Included: []string{coreName, credentialsName},
	}
	entries := map[string][]byte{coreName: data, credentialsName: []byte("[]")}
	for _, name := range manifest.Included {
		entry := entries[name]
		manifest.Entries = append(manifest.Entries, Entry{Name: name, Size: int64(len(entry)), SHA256: fmt.Sprintf("%x", sha256.Sum256(entry))})
	}
	manifestJSON, err := EncodeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "external.adb")
	entries[manifestName] = manifestJSON
	if err := writeEncrypted(archive, "passphrase", entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(ctx, archive, target, "passphrase", syntheticMachineIdentity("target")); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(target, coreName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(after, fragment) {
		t.Fatal("restored core still contains externally deleted identity bytes")
	}
}
