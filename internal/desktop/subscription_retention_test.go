package desktop

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestQuotaSectionUnavailable(t *testing.T) {
	t.Run("direct", func(t *testing.T) { testLiveClaudeKey(t, "direct") })
	t.Run("legacy", func(t *testing.T) { testLiveClaudeKey(t, "") })
	t.Run("anonymous", func(t *testing.T) { testLiveClaudeKey(t, "anonymous") })
	core := openSubscriptionStore(t)
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	projectionSeed(t, core, at)
	s := Service{Now: func() time.Time { return at }}
	build := func(want bool) {
		t.Helper()
		got, err := s.BuildSubscription(t.Context(), core, at)
		if (err == nil) != want || got.Available != want || !want && len(got.Clients) > 0 {
			t.Fatalf("available=%v clients=%d err=%v", got.Available, len(got.Clients), err)
		}
		if want {
			c := subscriptionFor(t, got, "claude")
			if c.Presentation == nil || len(c.Presentation.Windows) != 1 || c.Presentation.Confirmed {
				t.Fatalf("legacy evidence %+v", c.Presentation)
			}
		}
	}
	build(true)
	tx, err := core.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE quota_windows_v2 SET presentation_evidence='bad' WHERE client='claude'"); err != nil {
		t.Fatal(err)
	}
	build(true)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	build(false)
	cli, err := s.BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil || !cli.Available || len(subscriptionFor(t, cli, "claude").Windows) != 1 {
		t.Fatalf("CLI lost legacy reading: %v", err)
	}
}

func testLiveClaudeKey(t *testing.T, kind string) {
	root := filepath.Join(t.TempDir(), "state")
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	path := filepath.Join(root, "quota-identity.key")
	install := func(b byte) string {
		key := bytes.Repeat([]byte{b}, 32)
		if err := os.WriteFile(path, append([]byte("AGENTDECK-QUOTA-IDENTITY-KEY\n\x01"), key...), 0600); err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("key-id/v1"))
		return hex.EncodeToString(mac.Sum(nil)[:8])
	}
	id := install(1)
	projectionSQL(t, core, "UPDATE quota_identities SET baseline_kind='subscription',baseline_key_id=?,baseline_correlation='A' WHERE client='claude'", id)
	var epoch int64
	if err := core.DB.QueryRow("SELECT epoch FROM derived_snapshot_generation").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	stamp := &quota.BootStamp{Boot: "isolated", Mono: 123}
	evidence, err := json.Marshal(map[string]any{"Epoch": epoch, "Client": "claude", "Key": "five_hour", "Source": "claude_status_line", "ObservedAt": at, "Minutes": 300, "Reset": at.Add(time.Hour), "Kind": kind, "Interval": 5 * time.Minute, "Receipt": quota.ObservationClock{Wall: at, Stamp: *stamp}, "Proof": map[string]any{"Ref": id + ":A", "Seq": 4, "At": at, "Until": at.Add(10 * time.Minute)}})
	if err != nil {
		t.Fatal(err)
	}
	projectionSQL(t, core, "UPDATE quota_windows_v2 SET account_evidence=1,presentation_evidence=? WHERE client='claude'", string(evidence))
	s := Service{StateRoot: root, QuotaBootStamp: func() *quota.BootStamp { return stamp }, Now: func() time.Time { return at }}
	if kind == "" {
		projectionSQL(t, core, "UPDATE quota_windows_v2 SET presentation_evidence=NULL WHERE client='claude'")
	}
	check := func(state quota.KeyComparison, count int, confirmed bool) {
		t.Helper()
		snap, err := s.BuildSubscription(t.Context(), core, at)
		if err != nil {
			t.Fatal(err)
		}
		card := subscriptionFor(t, snap, "claude")
		p := card.Presentation
		if p == nil || p.KeyState != state || len(p.Windows) != count || len(card.Windows) != count || p.Confirmed != confirmed || card.AttributionConfirmed != confirmed || (card.Identity != nil) != confirmed {
			t.Fatalf("card=%+v facts=%+v", card, p)
		}
		if count == 0 && (card.TightestWindowKey != nil || card.Source != nil || card.ObservedAt != nil || card.QuotaContext == nil || !p.Withdrawn) {
			t.Fatalf("withdrawal %+v", card)
		}
	}
	check(quota.KeyMatched, 1, kind == "direct")
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(quota.KeyUnknown, 1, false)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("reader created key")
	}
	install(1)
	check(quota.KeyMatched, 1, kind == "direct")
	if kind == "direct" {
		projectionSQL(t, core, "UPDATE settings SET value='15m' WHERE key='quota.interval'")
		read := func(d time.Duration, confirmed bool) {
			t.Helper()
			snap, err := s.BuildSubscription(t.Context(), core, at.Add(d))
			if err != nil {
				t.Fatal(err)
			}
			c := subscriptionFor(t, snap, "claude")
			if c.AttributionConfirmed != confirmed || (c.Identity != nil) != confirmed || c.Presentation == nil || c.Presentation.Confirmed != confirmed || len(c.Presentation.Windows) != 1 || c.Presentation.Windows[0].Confirmed != confirmed || len(c.Windows) != 1 || c.ObservedAt == nil || *c.ObservedAt != at.Format(time.RFC3339Nano) {
				t.Fatal(d, c)
			}
		}
		// Simulate an unreadable provider store without changing the account
		// revalidation floor. The same current identity is usable on recovery.
		read(time.Minute, true)
		projectionSQL(t, core, "ALTER TABLE operations RENAME TO unavailable_operations")
		read(time.Minute, false)
		projectionSQL(t, core, "ALTER TABLE unavailable_operations RENAME TO operations")
		read(time.Minute, true)
		read(14*time.Minute, true)
		projectionSQL(t, core, "UPDATE settings SET value='5m' WHERE key='quota.interval'")
		read(14*time.Minute, false)
		projectionSQL(t, core, "UPDATE quota_identities SET success_observed_at=?,success_cycle_seq=5,attempt_cycle_seq=5 WHERE client='claude'", at.Add(15*time.Minute).Format(time.RFC3339Nano))
		read(16*time.Minute, true)
	}
	install(2)
	check(quota.KeyReplaced, 0, false)
	cli, err := s.BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil || len(subscriptionFor(t, cli, "claude").Windows) != 1 {
		t.Fatalf("legacy CLI changed: %v", err)
	}
}

func TestQuotaRouteResume(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	projectionSeed(t, core, at)
	projectionSQL(t, core, `INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,cycle_seq) VALUES('codex','private-account-sentinel','primary','codex_app_server',?,0,300,'','',0,'','',4)`, at.Format(time.RFC3339Nano))
	read := func(count int) {
		t.Helper()
		view, err := (Service{}).BuildSubscription(t.Context(), core, at.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"codex", "claude"} {
			c := subscriptionFor(t, view, name)
			if len(c.Windows) != count || c.Identity != nil || c.PlanDisplay != nil || count > 0 && (c.ObservedAt == nil || *c.ObservedAt != at.Format(time.RFC3339Nano)) {
				t.Fatal(name, c)
			}
		}
	}
	read(1)
	projectionSQL(t, core, "UPDATE provider_selections SET selected_at='invalid'")
	read(1)
	projectionSQL(t, core, "UPDATE provider_selections SET selected_at=?,provider_name_snapshot='third-party'", at.Format(time.RFC3339Nano))
	read(0)
	projectionSQL(t, core, "UPDATE provider_selections SET provider_name_snapshot='official'")
	read(1)
	projectionSQL(t, core, "UPDATE provider_selections SET provider_name_snapshot='third-party'; UPDATE quota_envelopes_v2 SET rejected_through_seq=4 WHERE client='codex';UPDATE quota_windows_v2 SET context_generation=3 WHERE client='claude';UPDATE provider_selections SET provider_name_snapshot='official'")
	read(0)
}

func TestQuotaAntigravityPauseBeforeInvalidation(t *testing.T) {
	core := openSubscriptionStore(t)
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	saveQuotaSettings(t, core, func(s *quota.Settings) {
		s.ProbeEnabled = true
		s.ProbeClients = []quota.Client{quota.ClientAntigravity}
	})
	recordQuotaWindow(t, core, quota.Observation{Client: quota.ClientAntigravity, Source: quota.SourceAntigravityStatusLine, WindowKey: "prior-window", ObservedAt: at, UsedPercentKnown: true, UsedPercent: 82})
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,observed_at) VALUES('antigravity',?) ON CONFLICT(client) DO UPDATE SET observed_at=excluded.observed_at`, at.Format(time.RFC3339Nano))
	for _, tc := range []struct {
		config string
		paused bool
	}{
		{"{}", false}, {`{"modelProvider":"gemini"}`, true}, {`{"gcp":{"project":"test-project"}}`, true}, {"{}", false},
	} {
		if err := os.WriteFile(config, []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		view, err := (Service{Home: home}).BuildSubscription(t.Context(), core, at)
		if err != nil {
			t.Fatal(err)
		}
		card := subscriptionFor(t, view, "antigravity")
		data, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if tc.paused {
			want = 0
		}
		if card.Presentation == nil || card.Presentation.Paused != tc.paused || len(card.Presentation.Windows) != want || len(card.Windows) != want || bytes.Contains(data, []byte("prior-window")) == tc.paused {
			t.Fatalf("route %s: card=%+v presentation=%+v", tc.config, card, card.Presentation)
		}
	}
	// A key replaced during the pause is reported as the replaced key.
	var database string
	if err := core.DB.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&database); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(database)
	if err := os.WriteFile(filepath.Join(root, "quota-identity-antigravity.key"), append([]byte("AGENTDECK-QUOTA-IDENTITY-KEY\n\x01"), bytes.Repeat([]byte{2}, 32)...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"modelProvider":"gemini"}`), 0600); err != nil {
		t.Fatal(err)
	}
	projectionSQL(t, core, `INSERT INTO quota_identities(client,success_state,baseline_kind,baseline_key_id,baseline_correlation) VALUES('antigravity','identified','subscription','0123456789abcdef','A')`)
	view, err := (Service{Home: home, StateRoot: root}).BuildSubscription(t.Context(), core, at)
	if err != nil {
		t.Fatal(err)
	}
	card := subscriptionFor(t, view, "antigravity")
	if p := card.Presentation; p == nil || !p.Withdrawn || p.Paused || p.KeyState != quota.KeyReplaced || len(p.Windows) != 0 || len(card.Windows) != 0 ||
		!card.Applicable || card.ApplicableReason != nil || card.QuotaContext == nil || card.QuotaContext.Reason != string(quota.InvalidatedIdentityKeyReset) {
		t.Fatalf("key replaced while paused: card=%+v presentation=%+v", card, p)
	}
}
