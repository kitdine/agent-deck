package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const codexCountResetUnix = 1_800_000_000

// TestDesktopQuotaActualCallCounts uses the internal desktop commands and real
// isolated child processes. TestClaudeQuotaActualCallCounts in internal/quota
// measures local reader calls. TestAntigravityQuotaActualCallCounts in that
// package exercises the private registry and real Antigravity command adapter.
func TestDesktopQuotaActualCallCounts(t *testing.T) {
	t.Run("codex", func(t *testing.T) {
		f := newDesktopQuotaCommandFixture(t, quota.ClientCodex)
		reset := time.Unix(codexCountResetUnix, 0).UTC()
		now := reset.Add(-time.Hour)
		setResidentQuotaService(t, desktop.Service{
			Home: f.home, StateRoot: f.state, Now: func() time.Time { return now },
		})
		joint := []string{"codex-start", "codex-initialize", "codex-ready", "codex-identity", "codex-usage"}
		f.refresh("joint", joint)
		identity, usage, association := f.codexCycles()
		if identity <= 0 || usage != identity || association != identity {
			t.Fatal("joint commands did not commit one shared cycle")
		}
		f.refresh("fresh-periodic", nil)
		now = now.Add(time.Second)
		f.refresh("fresh-legacy", joint, "--legacy-manual")
		now = now.Add(time.Second)
		f.refresh("fresh-explicit", joint, "--manual")
		manualIdentity, manualUsage, manualAssociation := f.codexCycles()
		if manualIdentity <= identity || manualUsage != manualIdentity || manualAssociation != manualIdentity {
			t.Fatal("fresh manual refreshes did not commit a joint cycle")
		}
		identity, usage = manualIdentity, manualUsage
		f.ageCodex("identity", now.Add(-time.Hour))
		f.refresh("identity-only", []string{"codex-start", "codex-initialize", "codex-ready", "codex-identity"})
		nextIdentity, sameUsage, association := f.codexCycles()
		if nextIdentity <= identity || sameUsage != usage || association != 0 {
			t.Fatal("identity-only action did not advance just identity")
		}
		now = now.Add(time.Second)
		f.ageCodex("usage", now.Add(-time.Hour))
		f.refresh("usage-only", []string{"codex-start", "codex-initialize", "codex-ready", "codex-usage"})
		sameIdentity, nextUsage, association := f.codexCycles()
		if sameIdentity != nextIdentity || nextUsage <= nextIdentity || association != 0 {
			t.Fatal("usage-only action did not advance just quota")
		}
		f.assertCodexReset("before-reset", reset, false)
		now = reset.Add(time.Second)
		f.assertCodexReset("clock-only-after-reset", reset, true)
		f.refresh("local-only", nil, "--local-only")
		f.snapshot("read-only")
	})

	t.Run("codex-non-official", func(t *testing.T) {
		f := newDesktopQuotaCommandFixture(t, quota.ClientCodex)
		db, err := store.Open(t.Context(), f.state)
		if err != nil {
			t.Fatal("cannot open isolated store")
		}
		err = db.RecordSelection(t.Context(), store.Selection{
			Client: "codex", ProviderName: "third-party-fixture", MultiplierSnapshot: "1", SelectedAt: time.Now(),
		})
		_ = db.Close()
		if err != nil {
			t.Fatal("cannot switch the isolated provider")
		}
		f.refresh("non-official-periodic", nil)
		f.refresh("non-official-legacy", nil, "--legacy-manual")
		f.refresh("non-official-explicit", nil, "--manual")
	})

	t.Run("swift-admission-replies", func(t *testing.T) {
		f := newDesktopQuotaCommandFixture(t, quota.ClientCodex)
		// This is the actual marker lock read by AcquireDesktopRefresh.
		// Hold just the synthetic client's marker, with no real child or PID.
		markerPath := filepath.Join(f.state, "quota-query-codex.lock")
		marker, err := os.OpenFile(markerPath, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal("cannot open isolated query marker")
		}
		defer marker.Close()
		if err := unix.Flock(int(marker.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal("cannot lock isolated query marker")
		}
		for _, tc := range []struct {
			label, codexGate string
			flags            []string
		}{
			{"swift-periodic-reply", "probe_disabled", nil},
			{"swift-manual-reply", "busy", []string{"--manual"}},
		} {
			data := f.command(append([]string{"quota-refresh"}, tc.flags...)...)
			f.assertCalls(tc.label, nil)
			f.assertAdmissionReply(tc.label, data, &tc.codexGate)
		}
		if err := unix.Flock(int(marker.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal("cannot release isolated query marker")
		}
		data := f.command("quota-refresh", "--manual")
		f.assertCalls("swift-admitted-reply", []string{"codex-start", "codex-initialize", "codex-ready", "codex-identity", "codex-usage"})
		f.assertAdmissionReply("swift-admitted-reply", data, nil)
	})

	t.Run("claude", func(t *testing.T) {
		f := newDesktopQuotaCommandFixture(t, quota.ClientClaude)
		setResidentQuotaService(t, desktop.Service{
			Home: f.home, StateRoot: f.state,
			Now: func() time.Time { return time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC) },
		})
		f.refresh("local-with-missing-file", nil, "--local-only")
		f.snapshot("read-only-with-missing-file")
		f.refresh("legacy-fallback", []string{"claude-auth", "claude-usage"}, "--legacy-manual")
		f.refresh("fresh-periodic", nil)
		f.refresh("explicit-fallback", []string{"claude-auth", "claude-usage"}, "--manual")
		if err := os.WriteFile(filepath.Join(f.home, ".claude.json"), []byte(
			`{"oauthAccount":{"accountUuid":"fixture","emailAddress":"local@example.test","organizationUuid":"org"}}`), 0600); err != nil {
			t.Fatal("cannot write comparable Claude configuration")
		}
		f.refresh("local-with-account", nil, "--local-only")
		f.snapshot("read-only-with-account")
		f.refresh("explicit-comparable", []string{"claude-usage"}, "--manual")
	})

	t.Run("disabled", func(t *testing.T) {
		f := newDesktopQuotaCommandFixture(t, quota.ClientCodex, quota.ClientClaude)
		f.command("quota-settings", "--reading", "off")
		f.refresh("disabled-periodic", nil)
		f.refresh("disabled-legacy", nil, "--legacy-manual")
		f.refresh("disabled-explicit", nil, "--manual")
		f.refresh("disabled-local", nil, "--local-only")
		f.snapshot("disabled-read-only")
	})
}

type desktopQuotaCommandFixture struct {
	t           *testing.T
	home, state string
}

func newDesktopQuotaCommandFixture(t *testing.T, clients ...quota.Client) *desktopQuotaCommandFixture {
	t.Helper()
	home, bin := t.TempDir(), t.TempDir()
	state := filepath.Join(home, "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal("cannot enable isolated default Claude directory")
	}
	const codex = `#!/bin/sh
call() { printf '%s\n' "$1" >> "$HOME/client-calls"; }
if [ "$#" -ne 1 ] || [ "$1" != app-server ]; then call unexpected; exit 98; fi
call codex-start
while IFS= read -r line; do
  case "$line" in
    *account/rateLimits/read*) call codex-usage; printf '%s\n' '{"id":2,"result":{"accountId":"synthetic-account","rateLimits":{"planType":"prolite","primary":{"usedPercent":37,"windowDurationMins":300,"resetsAt":__RESET_EPOCH__}}}}';;
    *account/read*'"refreshToken":false'*) call codex-identity; printf '%s\n' '{"id":3,"result":{"account":{"type":"chatgpt","email":"fixture@example.test","planType":"prolite"},"requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"synthetic-account"}}}';;
    *initialized*) call codex-ready;;
    *initialize*) call codex-initialize; printf '%s\n' '{"id":1,"result":{}}';;
    *) call unexpected; exit 98;;
  esac
done
`
	const claude = `#!/bin/sh
case "$*" in
  'auth status --json') printf '%s\n' claude-auth >> "$HOME/client-calls"; printf '%s\n' '{"loggedIn":false}';;
  '-p /usage') printf '%s\n' claude-usage >> "$HOME/client-calls"
    printf '%s\n' 'Current session: 80% used · resets Sep 9 at 1:50am (America/Los_Angeles)' 'Current week (all models): 3% used · resets Sep 15 at 8pm (America/Los_Angeles)';;
  *) printf '%s\n' unexpected >> "$HOME/client-calls"; exit 98;;
esac
`
	for name, contents := range map[string]string{"codex": strings.ReplaceAll(codex, "__RESET_EPOCH__", strconv.FormatInt(codexCountResetUnix, 10)), "claude": claude} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(contents), 0700); err != nil {
			t.Fatal("cannot install isolated quota executable")
		}
	}
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled = true
		s.ProbeClients = clients
	}, "claude", "codex")
	return &desktopQuotaCommandFixture{t: t, home: home, state: state}
}

func (f *desktopQuotaCommandFixture) command(args ...string) []byte {
	f.t.Helper()
	prefix := []string{"--state-dir", f.state, "--format", "json", "desktop"}
	var out bytes.Buffer
	if err := run(append(prefix, args...), bytes.NewReader(nil), &out); err != nil || out.Len() == 0 {
		f.t.Fatal("isolated desktop quota command failed")
	}
	return out.Bytes()
}

func (f *desktopQuotaCommandFixture) refresh(label string, want []string, args ...string) {
	f.t.Helper()
	f.command(append([]string{"quota-refresh"}, args...)...)
	f.assertCalls(label, want)
}

func (f *desktopQuotaCommandFixture) snapshot(label string) {
	f.t.Helper()
	f.command("quota-snapshot", "--request-id", label)
	f.assertCalls(label, nil)
}

func (f *desktopQuotaCommandFixture) assertCodexReset(label string, reset time.Time, previous bool) {
	f.t.Helper()
	raw := f.command("quota-snapshot", "--request-id", label)
	f.assertCalls(label, nil)
	var envelope struct {
		Data desktopQuotaSnapshotResult `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		f.t.Fatal("cannot decode isolated quota snapshot")
	}
	section := envelope.Data.Subscription.Presentation
	if section == nil {
		f.t.Fatal("missing desktop quota presentation")
	}
	for _, client := range section.Clients {
		if client.Client != "codex" {
			continue
		}
		if len(client.Windows) != 1 {
			f.t.Fatal("missing isolated Codex window")
		}
		window := client.Windows[0]
		if window.ResetsAt == nil || *window.ResetsAt != reset.Format(time.RFC3339) ||
			window.UsedPercent == nil || *window.UsedPercent != 37 ||
			window.Display == nil || window.Display.PreviousPeriod != previous {
			f.t.Fatalf("%s: reset, retained figure, or previous-period flag mismatch", label)
		}
		f.t.Logf("%s previous_period=%t", label, previous)
		return
	}
	f.t.Fatal("Codex missing from isolated snapshot")
}

func (f *desktopQuotaCommandFixture) assertAdmissionReply(label string, raw []byte, codex *string) {
	f.t.Helper()
	var envelope struct {
		Data desktopQuotaRefreshResult `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		f.t.Fatal("cannot decode isolated admission reply")
	}
	result := envelope.Data
	disabled := string(quota.ReasonProbeDisabled)
	for _, client := range []string{"codex", "claude", "antigravity"} {
		want := &disabled
		if client == "codex" {
			want = codex
		}
		got, present := result.GateReasons[client]
		if !present || (got == nil) != (want == nil) || got != nil && want != nil && *got != *want {
			f.t.Fatalf("%s: unexpected gate for %s", label, client)
		}
	}
	if len(result.GateReasons) != 3 || result.Alerts == nil || len(result.Alerts) != 0 {
		f.t.Fatalf("%s: unexpected admission reply shape", label)
	}
	// Only this closed, checked subset is used by the Swift fixture.
	shape, err := json.Marshal(struct {
		GateReasons map[string]*string  `json:"gate_reasons"`
		Alerts      []desktopQuotaAlert `json:"alerts"`
	}{result.GateReasons, result.Alerts})
	if err != nil {
		f.t.Fatal("cannot encode isolated admission shape")
	}
	f.t.Logf("%s %s", label, shape)
}

func (f *desktopQuotaCommandFixture) assertCalls(label string, want []string) {
	f.t.Helper()
	path := filepath.Join(f.home, "client-calls")
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("cannot read fixture calls")
	}
	got := strings.Fields(string(raw))
	if !slices.Equal(got, want) {
		f.t.Fatalf("%s: command calls = %v, want %v", label, got, want)
	}
	f.t.Logf("%s calls = %v", label, got)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("cannot reset fixture calls")
	}
}

func (f *desktopQuotaCommandFixture) codexCycles() (identity, usage, association int) {
	f.t.Helper()
	db, err := store.Open(f.t.Context(), f.state)
	if err != nil {
		f.t.Fatal("cannot open isolated quota store")
	}
	defer db.Close()
	if err := db.DB.QueryRow(`SELECT i.success_cycle_seq,e.cycle_seq,i.association_cycle_seq FROM quota_identities i
		JOIN quota_envelopes_v2 e USING(client) WHERE client='codex'`).Scan(&identity, &usage, &association); err != nil {
		f.t.Fatal("cannot read committed Codex cycles")
	}
	return identity, usage, association
}

func (f *desktopQuotaCommandFixture) ageCodex(side string, at time.Time) {
	f.t.Helper()
	db, err := store.Open(f.t.Context(), f.state)
	if err != nil {
		f.t.Fatal("cannot open isolated quota store")
	}
	defer db.Close()
	query := "UPDATE quota_identities SET attempted_at=? WHERE client='codex'"
	if side == "usage" {
		query = "UPDATE quota_envelopes_v2 SET observed_at=? WHERE client='codex'"
	}
	result, err := db.DB.Exec(query, at.Format(time.RFC3339Nano))
	if err != nil {
		f.t.Fatal("cannot age Codex side")
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		f.t.Fatal("missing Codex side to age")
	}
}
