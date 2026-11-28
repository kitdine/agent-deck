package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestDesktopQuotaLocalIdentityPrivacy(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled = true
		s.ProbeClients = []quota.Client{quota.ClientClaude}
	}, "claude")
	const email = "privacy-test-mailbox-x@example.test"
	const name = "Private Display Sentinel"
	const accountUUID = "2a505873-0000-4000-8000-000000000123"
	const orgUUID = "2a505873-0000-4000-8000-000000000345"
	const masked = "p***x@example.test"
	const ignored = "private-unrecognized-value-sentinel"
	sentinels := []string{email, name, accountUUID, orgUUID, ignored}
	assertClean := func(where string, data []byte, extra ...string) {
		t.Helper()
		for i, sentinel := range append(sentinels, extra...) {
			if bytes.Contains(data, []byte(sentinel)) {
				t.Fatalf("%s contains private sentinel %d", where, i)
			}
		}
	}
	payload := fmt.Appendf(nil, `{
		"oauthAccount":{"accountUuid":%q,"emailAddress":%q,"displayName":%q,"organizationUuid":%q,
			"organizationName":%q,"organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_5x"},
		"unrecognized":{"raw":%q}
	}`, accountUUID, email, name, orgUUID, name+" "+orgUUID+" "+accountUUID+" "+email, ignored)
	path := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}

	previous := quotaRefreshService
	t.Cleanup(func() { quotaRefreshService = previous })
	authCalls := 0
	quotaRefreshService = func(_, _ string) desktop.Service {
		return desktop.Service{
			QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
				authCalls++
				return quota.IdentityObservation{Failure: quota.IdentityParseFailed}
			},
			QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
				return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureParse}
			},
		}
	}
	refresh := func() {
		t.Helper()
		stdout, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")
		assertClean("refresh output", []byte(stdout))
		assertClean("refresh logs and errors", []byte(stderr))
		if exit != 0 {
			t.Fatalf("refresh exit=%d", exit)
		}
	}
	refresh()
	if authCalls != 0 {
		t.Fatal("readable local identity invoked auth status")
	}
	// A malformed version of the same input must fall back without emitting
	// any private text. The prior positive local observation remains stored.
	if err := os.WriteFile(path, append(payload, []byte(` {`)...), 0600); err != nil {
		t.Fatal(err)
	}
	refresh()
	if authCalls != 1 {
		t.Fatal("malformed config did not invoke fallback")
	}

	ctx := t.Context()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var source, mailbox, observed string
	if err := core.DB.QueryRowContext(ctx, `SELECT identity_source,email_masked,success_observed_at
		FROM quota_identities WHERE client='claude' AND success_state='identified'`).Scan(&source, &mailbox, &observed); err != nil {
		t.Fatal(err)
	}
	if mailbox != masked || source != "claude_local_config" || observed == "" {
		t.Fatal("the local comparison did not produce a stored masked identity")
	}
	var busy, walPages, checkpointed int
	if err := core.DB.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &walPages, &checkpointed); err != nil || busy != 0 {
		t.Fatal("could not checkpoint test database", err)
	}
	database, err := os.ReadFile(filepath.Join(state, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(database, []byte(masked)) {
		t.Fatal("raw-byte assertion has no persisted identity to check")
	}
	assertClean("core database bytes", database)

	const passphrase = "synthetic backup passphrase"
	archive := filepath.Join(t.TempDir(), "portable.adb")
	// No providers in this fixture require the vault. A nil embedded delegate
	// makes any attempt to access a credential fail the test.
	vault := struct{ backup.CredentialVault }{}
	if _, err := (backup.Service{Core: core, StateRoot: state, Vault: vault}).Create(ctx, archive, passphrase, false); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := age.Decrypt(file, identity)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := io.ReadAll(decrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(contents, []byte("SQLite format 3")) {
		t.Fatal("decrypted archive is missing the core database")
	}
	assertClean("unencrypted portable archive bytes", contents, masked, source)
}
