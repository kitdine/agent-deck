package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"golang.org/x/sys/unix"
)

// quotaSnapshotRig drives the real commands on a private root. The client
// executables on PATH are stubs that fail the test when called.
type quotaSnapshotRig struct {
	*testing.T
	home, state string
	now         time.Time
	core        *store.Store
	prose       func(context.Context) (quota.ClaudeProseResult, error)
	proseCalls  int
}

func newQuotaSnapshotRig(t *testing.T) *quotaSnapshotRig {
	t.Helper()
	home, state := quotaLocalCLIFixture(t, "14:30:00")
	r := &quotaSnapshotRig{T: t, home: home, state: state, now: quotaFixtureTime(t, "14:30:00")}
	old := quotaRefreshService
	t.Cleanup(func() { quotaRefreshService = old })
	quotaRefreshService = func(root, home string) desktop.Service {
		return desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return r.now },
			QuotaProbeClaudeProse: func(ctx context.Context, _ time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
				r.proseCalls++
				if r.prose == nil {
					return quota.ClaudeProseResult{}, errors.New("unexpected usage read")
				}
				return r.prose(ctx)
			}}
	}
	seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	r.core = core
	return r
}

// file writes login's own account and a cache fetched at the given instant.
func (r *quotaSnapshotRig) file(login string, at time.Time, used int) {
	r.Helper()
	reset := r.now.Add(3 * time.Hour).Format(time.RFC3339)
	writeQuotaCLIRawConfig(r.T, r.home, fmt.Sprintf(`{"oauthAccount":{"accountUuid":%[1]q,"emailAddress":"%[1]s@example.test","organizationUuid":"fixture-%[1]s",
		"organizationType":"claude_max"},"cachedUsageUtilization":{"accountUuid":%[1]q,"fetchedAtMs":%[2]d,"utilization":{
		"five_hour":{"utilization":%[3]d,"resets_at":%[4]q},"seven_day":{"utilization":%[5]d,"resets_at":%[4]q}}}}`,
		login, at.UnixMilli(), used, reset, used+1))
}

func (r *quotaSnapshotRig) refresh(flag string) map[string]any {
	r.Helper()
	return runJSON(r.T, "--state-dir", r.state, "--format", "json", "desktop", "quota-refresh", flag)
}

func (r *quotaSnapshotRig) commit(login string, at time.Time, used int) {
	r.Helper()
	r.file(login, at, used)
	r.refresh("--local-only")
}

func (r *quotaSnapshotRig) sql(query string, args ...any) {
	r.Helper()
	if _, err := r.core.DB.Exec(query, args...); err != nil {
		r.Fatal(err)
	}
}

type quotaSnapshotReply struct {
	Partial  bool     `json:"partial"`
	Warnings []string `json:"warnings"`
	Data     struct {
		WireVersion  int                          `json:"wire_version"`
		Subscription desktop.SubscriptionSnapshot `json:"subscription"`
	} `json:"data"`
}

func decodeQuotaSnapshot(t *testing.T, encoded string) (quotaSnapshotReply, *desktop.SubscriptionPresentation) {
	t.Helper()
	var reply quotaSnapshotReply
	if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
		t.Fatalf("decode %q: %v", encoded, err)
	}
	section := reply.Data.Subscription
	p := section.Presentation
	if p == nil || p.FormatVersion != 1 || reply.Data.WireVersion != 1 {
		t.Fatalf("no presentation: %s", encoded)
	}
	if p.Reading && (section.Available || !section.Reading || section.Projection != nil || section.SelectedClients != nil || len(section.Clients) != 0) {
		t.Fatalf("v1 slots disclose quota: %s", encoded)
	}
	return reply, p
}

func (r *quotaSnapshotRig) snapshot(args ...string) *desktop.SubscriptionPresentation {
	r.Helper()
	_, p := decodeQuotaSnapshot(r.T, r.raw(args...))
	return p
}

func (r *quotaSnapshotRig) raw(args ...string) string {
	r.Helper()
	out, stderr, exit := runRouteCommand(r.T, append([]string{"--state-dir", r.state, "--format", "json", "desktop", "quota-snapshot"}, args...)...)
	if exit != 0 || stderr != "" {
		r.Fatalf("quota-snapshot: exit=%d stderr=%q", exit, stderr)
	}
	return out
}

func (r *quotaSnapshotRig) claude() desktop.SubscriptionClient {
	r.Helper()
	p := r.snapshot()
	if !p.Available || len(p.Clients) != 1 || p.Clients[0].Client != "claude" || p.Clients[0].Delivery == nil {
		r.Fatalf("claude section = %+v", p)
	}
	return p.Clients[0]
}

// shows asserts one deliverable reading with the original time it was read.
func (r *quotaSnapshotRig) shows(label string, generation quota.Generation, at time.Time, used float64, attributed bool) desktop.SubscriptionClient {
	r.Helper()
	c := r.claude()
	if c.Delivery.Kind != desktop.DeliverySnapshot || c.Delivery.Generation != generation || c.Delivery.Permanent || len(c.Windows) != 2 {
		r.Fatalf("%s: delivery %+v windows %+v", label, c.Delivery, c.Windows)
	}
	for i, w := range c.Windows {
		if w.UsedPercent == nil || *w.UsedPercent != used+float64(i) || w.Display == nil || w.Display.Attributed != attributed ||
			w.ObservedAt == nil || *w.ObservedAt != at.UTC().Format(time.RFC3339Nano) {
			r.Fatalf("%s: window %+v display %+v, want %v read at %s", label, w, w.Display, used, at)
		}
	}
	if (c.Identity != nil) != attributed {
		r.Fatalf("%s: identity %+v, attributed %t", label, c.Identity, attributed)
	}
	return c
}

const quotaSnapshotChild = "AGENTDECK_TEST_QUOTA_SNAPSHOT_ARGS"

func TestDesktopQuotaSnapshotTransport(t *testing.T) {
	if raw := os.Getenv(quotaSnapshotChild); raw != "" {
		var args []string
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		now, err := time.Parse(time.RFC3339, args[0])
		if err != nil {
			t.Fatal(err)
		}
		withTestHome(t, args[1])
		quotaRefreshService = func(root, home string) desktop.Service {
			return desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }}
		}
		out, stderr, exit := runRouteCommand(t, args[3:]...)
		if exit != 0 || stderr != "" {
			t.Fatalf("exit=%d stderr=%q", exit, stderr)
		}
		if err := os.WriteFile(args[2], []byte(out), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Run("idle refresh before quota retention", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		if err := quota.SaveSettings(t.Context(), r.core, quota.DefaultSettings()); err != nil {
			t.Fatal(err)
		}
		r.sql(storetest.CoreSchema45)
		before := stateContents(t, r.state)
		result := r.refresh("--manual")
		gates, _ := result["gate_reasons"].(map[string]any)
		if gates["claude"] != "probe_disabled" || gates["codex"] != "probe_disabled" || r.proseCalls != 0 {
			t.Fatalf("idle refresh gates %v, calls=%d", gates, r.proseCalls)
		}
		if changed := changedTables(before, stateContents(t, r.state)); len(changed) != 0 {
			t.Fatalf("idle refresh changed schema 45: %v", changed)
		}
	})
	t.Run("read before quota retention", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.sql(storetest.CoreSchema45)
		before := stateContents(t, r.state)
		p := r.snapshot("--request-id", "before-retention")
		if p.RequestID == nil || *p.RequestID != "before-retention" || p.Root == nil || r.proseCalls != 0 {
			t.Fatalf("old-core read lost its request or probed: %+v, calls=%d", p, r.proseCalls)
		}
		if changed := changedTables(before, stateContents(t, r.state)); len(changed) != 0 {
			t.Fatalf("quota-snapshot changed schema 45: %v", changed)
		}
		r.commit("fixture", r.now.Add(-time.Minute), 40)
		if version, err := r.core.SchemaVersion(t.Context()); err != nil || version != store.QuotaRetentionSchemaVersion {
			t.Fatalf("local refresh left schema %d: %v", version, err)
		}
	})
	t.Run("read only", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		read := r.now.Add(-time.Minute)
		r.commit("fixture", read, 40)
		var physical unix.Stat_t
		if err := unix.Stat(r.state, &physical); err != nil {
			t.Fatal(err)
		}
		rootID := fmt.Sprintf("%d:%d", uint64(physical.Dev), physical.Ino)
		before := quotaCLIDatabaseHashes(t, r.state)
		listing := listQuotaState(t, r.state)
		encoded := r.raw("--request-id", "req-7f")
		reply, p := decodeQuotaSnapshot(t, encoded)
		if after := quotaCLIDatabaseHashes(t, r.state); after != before || !reflect.DeepEqual(listQuotaState(t, r.state), listing) {
			t.Fatal("quota-snapshot wrote to the state root")
		}
		if r.proseCalls != 0 {
			t.Fatal("quota-snapshot read usage")
		}
		if !strings.Contains(encoded, `"desktop.quota-snapshot"`) || reply.Partial || len(reply.Warnings) != 0 {
			t.Fatalf("envelope = %s", encoded)
		}
		if p.Root == nil || *p.Root != rootID || p.RequestID == nil || *p.RequestID != "req-7f" {
			t.Fatalf("root %v request %v, want %s", p.Root, p.RequestID, rootID)
		}
		tx := p.Transaction
		if tx == nil || tx.CoreEpoch <= 0 || tx.Revision <= 0 || tx.Boot == nil || tx.Mono == nil || p.Projection == nil ||
			p.Projection.CoreEpoch != tx.CoreEpoch || p.Projection.Revision != tx.Revision {
			t.Fatalf("transaction %+v projection %+v", tx, p.Projection)
		}
		c := r.shows("committed", 0, read, 40, true)
		if c.Delivery.Sequence <= 0 || c.Delivery.Comparison == nil || *c.Delivery.Comparison != "same" || c.Delivery.RejectedThrough != nil {
			t.Fatalf("delivery = %+v", c.Delivery)
		}
		for _, private := range []string{"fixture@example.test", "fixture-fixture", "correlation", "key_id"} {
			if strings.Contains(encoded, private) {
				t.Fatalf("payload discloses %q", private)
			}
		}
	})
	t.Run("same payload as the full snapshot", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.commit("fixture", r.now.Add(-time.Minute), 40)
		independent := r.snapshot()
		oldNow := desktopNow
		t.Cleanup(func() { desktopNow = oldNow })
		desktopNow = func() time.Time { return r.now }
		out, stderr, exit := runRouteCommand(t, "--state-dir", r.state, "--format", "json", "desktop", "snapshot", "--wire-version", "1")
		if exit != 0 || stderr != "" {
			t.Fatalf("snapshot: exit=%d stderr=%q", exit, stderr)
		}
		var full struct{ Data desktop.Snapshot }
		if err := json.Unmarshal([]byte(out), &full); err != nil {
			t.Fatal(err)
		}
		p := full.Data.Subscription.Presentation
		if p == nil {
			t.Fatal("full snapshot has no presentation")
		}
		// Only the monotonic read time may differ between two reads.
		p.Transaction.Mono, p.Projection.Mono = independent.Transaction.Mono, independent.Projection.Mono
		if !reflect.DeepEqual(p, independent) {
			t.Fatalf("full %+v\nindependent %+v", p, independent)
		}
	})
	t.Run("plan survives the process", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		read := r.now.Add(-time.Minute)
		r.commit("fixture", read, 40)
		due := read.Add(5 * time.Minute).UTC().Format(time.RFC3339Nano)
		for _, tc := range []struct {
			after   time.Duration
			expired bool
		}{{4 * time.Minute, false}, {11 * time.Minute, true}} {
			p := r.child(read.Add(tc.after))
			for _, w := range p.Clients[0].Windows {
				d := w.Display
				if d.ExpectedUpdateAt == nil || *d.ExpectedUpdateAt != due || d.EffectiveIntervalSeconds == nil || *d.EffectiveIntervalSeconds != 300 || d.Expired != tc.expired {
					t.Fatalf("%s later: %+v", tc.after, d)
				}
			}
		}
		// Without a plan an old reading is shown with its time, never as expired.
		r.sql(`UPDATE quota_windows_v2 SET presentation_evidence=NULL,expected_update_at=NULL,effective_interval_seconds=NULL`)
		for _, w := range r.child(read.Add(2 * time.Hour)).Clients[0].Windows {
			if d := w.Display; d.Expired || d.ExpectedUpdateAt != nil || d.EffectiveIntervalSeconds != nil || d.Attributed || w.UsedPercent == nil {
				t.Fatalf("window without a plan = %+v", d)
			}
		}
	})
	t.Run("root and section are separate failures", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.commit("fixture", r.now.Add(-time.Minute), 40)
		root := *r.snapshot().Root
		check := func(label, warning string, wantRoot, wantTransaction bool) {
			t.Helper()
			reply, p := decodeQuotaSnapshot(t, r.raw())
			if !reply.Partial || len(reply.Warnings) != 1 || reply.Warnings[0] != warning || p.Available || p.Projection != nil || len(p.Clients) != 0 ||
				(p.Root != nil) != wantRoot || wantRoot && *p.Root != root || (p.Transaction != nil) != wantTransaction {
				t.Fatalf("%s: %+v warnings %v", label, p, reply.Warnings)
			}
		}
		r.sql(`UPDATE settings SET value='broken' WHERE key='quota.probe'`)
		check("unreadable settings", "subscription_unavailable", true, true)
		r.sql(`UPDATE settings SET value='on' WHERE key='quota.probe'`)
		r.sql(`UPDATE schema_metadata SET version=version+1`)
		check("newer schema", "subscription_unavailable", true, false)
		r.sql(`UPDATE schema_metadata SET version=version-1`)
		if err := os.Chmod(r.state, 0755); err != nil {
			t.Fatal(err)
		}
		check("unverified root", "state_root_unverified", false, false)
		if err := os.Chmod(r.state, 0700); err != nil {
			t.Fatal(err)
		}
		// The settings write above asks for a new identity check.
		r.shows("root verified again", 0, r.now.Add(-time.Minute), 40, false)
		r.refresh("--local-only")
		r.shows("identity checked again", 0, r.now.Add(-time.Minute), 40, true)

		missing := filepath.Join(t.TempDir(), "missing")
		out, _, exit := runRouteCommand(t, "--state-dir", missing, "--format", "json", "desktop", "quota-snapshot")
		if reply, p := decodeQuotaSnapshot(t, out); exit != 0 || p.Root != nil || p.Available || reply.Warnings[0] != "state_root_unverified" {
			t.Fatalf("missing root = %s", out)
		}
		if _, err := os.Lstat(missing); !os.IsNotExist(err) {
			t.Fatalf("quota-snapshot created the state root: %v", err)
		}
	})
	t.Run("reading off", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.commit("fixture", r.now.Add(-time.Minute), 40)
		runJSON(t, "--state-dir", r.state, "--format", "json", "desktop", "quota-settings", "--reading", "off")
		encoded := r.raw()
		reply, p := decodeQuotaSnapshot(t, encoded)
		if p.Reading || !p.Available || len(p.Clients) != 1 || strings.Contains(encoded, `"used_percent"`) {
			t.Fatalf("reading off = %s", encoded)
		}
		for _, clients := range [][]desktop.SubscriptionClient{p.Clients, reply.Data.Subscription.Clients} {
			if c := clients[0]; len(c.Windows) != 0 || c.Identity != nil {
				t.Fatalf("reading off client = %+v", c)
			}
		}
		if d := p.Clients[0].Delivery; d.Kind != desktop.DeliveryWithdrawal || d.Permanent || d.Reason == nil || *d.Reason != string(quota.ReasonProbeDisabled) {
			t.Fatalf("reading off delivery = %+v", d)
		}
	})
	t.Run("every delivery answers its own request", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.commit("a", r.now.Add(-time.Minute), 40)
		sessions, err := store.OpenSessions(t.Context(), r.state)
		if err != nil {
			t.Fatal(err)
		}
		sessions.Close()
		oldNow := desktopNow
		t.Cleanup(func() { desktopNow = oldNow })
		desktopNow = func() time.Time { return r.now }
		// Each surface echoes the id of its own call and none of another.
		var full []*desktop.SubscriptionPresentation
		for _, id := range []string{"full-1", "full-2"} {
			p := r.full(id)
			if p.RequestID == nil || *p.RequestID != id || !p.Available || len(p.Clients) != 1 {
				t.Fatalf("full snapshot for %s = %+v", id, p)
			}
			full = append(full, p)
		}
		if p := r.full(""); p.RequestID != nil {
			t.Fatalf("a call without an id got %q", *p.RequestID)
		}
		for _, id := range []string{"serving-1", "serving-2"} {
			if p := r.serving(id); p.RequestID == nil || *p.RequestID != id || !p.Available {
				t.Fatalf("serving read for %s = %+v", id, p)
			}
		}
		if p := r.serving(""); p.RequestID != nil {
			t.Fatalf("a serving call without an id got %q", *p.RequestID)
		}

		// A stored publication answers no request: a later read never replays
		// the id of the call that built it.
		published, err := quotaRefreshService(r.state, r.home).PublishServingSnapshot(t.Context(),
			desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: 5, RequestID: "publisher"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if p := published.Payload.Data.Subscription.Presentation; p == nil || p.RequestID != nil {
			t.Fatalf("publication answers a request: %+v", p)
		}
		stored, err := os.ReadFile(filepath.Join(r.state, "desktop-serving-snapshot.json"))
		if err != nil || strings.Contains(string(stored), "publisher") {
			t.Fatalf("stored publication carries a request id: %v", err)
		}
		for _, id := range []string{"cached-2", "cached-1"} {
			if p := r.serving(id); p.RequestID == nil || *p.RequestID != id {
				t.Fatalf("cached read for %s = %+v", id, p.RequestID)
			}
		}

		// The file changes account while the database stays at one revision.
		// Only the request id tells the two comparisons apart.
		r.now = r.now.Add(time.Minute)
		r.file("b", r.now.Add(-time.Second), 70)
		after := r.full("compare-b")
		if after.Transaction.CoreEpoch != full[0].Transaction.CoreEpoch || after.Transaction.Revision != full[0].Transaction.Revision {
			t.Fatalf("the file change moved the revision: %+v then %+v", full[0].Transaction, after.Transaction)
		}
		for label, p := range map[string]*desktop.SubscriptionPresentation{"full": after, "serving": r.serving("compare-c")} {
			d := p.Clients[0].Delivery
			if d.Comparison == nil || *d.Comparison != "different" || d.Kind != desktop.DeliveryWithdrawal || p.RequestID == nil || !strings.HasPrefix(*p.RequestID, "compare-") {
				t.Fatalf("%s after the file change: %+v request %v", label, d, p.RequestID)
			}
		}
		if d := full[1].Clients[0].Delivery; d.Comparison == nil || *d.Comparison != "same" {
			t.Fatalf("the earlier answer changed: %+v", d)
		}

		// A section that cannot be read still answers the request.
		r.sql(`UPDATE settings SET value='broken' WHERE key='quota.probe'`)
		for label, p := range map[string]*desktop.SubscriptionPresentation{"full": r.full("unread-1"), "serving": r.serving("unread-2")} {
			if p.Available || len(p.Clients) != 0 || p.RequestID == nil || !strings.HasPrefix(*p.RequestID, "unread-") || p.Root == nil {
				t.Fatalf("%s unreadable section = %+v", label, p)
			}
		}
	})
	t.Run("input", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		for _, args := range [][]string{
			{"--format", "text", "desktop", "quota-snapshot"},
			{"--format", "json", "desktop", "quota-snapshot", "--wire-version", "2"},
			{"--format", "json", "desktop", "quota-snapshot", "--request-id", ""},
			{"--format", "json", "desktop", "quota-snapshot", "--request-id", "a b"},
			{"--format", "json", "desktop", "quota-snapshot", "--request-id", strings.Repeat("x", 129)},
			{"--format", "json", "desktop", "quota-snapshot", "extra"},
			{"--format", "json", "desktop", "snapshot", "--request-id", "a b"},
			{"--format", "json", "desktop", "snapshot", "--wire-version", "2", "--request-id", ""},
			{"--format", "ndjson", "desktop", "bootstrap", "--request-id", strings.Repeat("x", 129)},
		} {
			if out, _, exit := runRouteCommand(t, append([]string{"--state-dir", r.state}, args...)...); exit == 0 {
				t.Fatalf("%v accepted: %s", args, out)
			}
		}
	})
}

// full reads the quota section of the complete snapshot under id.
func (r *quotaSnapshotRig) full(id string) *desktop.SubscriptionPresentation {
	r.Helper()
	args := []string{"--state-dir", r.state, "--format", "json", "desktop", "snapshot", "--wire-version", "1"}
	if id != "" {
		args = append(args, "--request-id", id)
	}
	out, stderr, exit := runRouteCommand(r.T, args...)
	if exit != 0 || stderr != "" {
		r.Fatalf("snapshot: exit=%d stderr=%q", exit, stderr)
	}
	var reply struct{ Data desktop.Snapshot }
	if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.Data.Subscription.Presentation == nil {
		r.Fatalf("snapshot %s: %v", out, err)
	}
	return reply.Data.Subscription.Presentation
}

// serving reads the quota section of the serving snapshot under id.
func (r *quotaSnapshotRig) serving(id string) *desktop.SubscriptionPresentation {
	r.Helper()
	args := []string{"--state-dir", r.state, "--format", "json", "desktop", "snapshot", "--wire-version", "2"}
	if id != "" {
		args = append(args, "--request-id", id)
	}
	out, stderr, exit := runRouteCommand(r.T, args...)
	if exit != 0 || stderr != "" {
		r.Fatalf("serving: exit=%d stderr=%q", exit, stderr)
	}
	var reply struct{ Data desktop.ServingSnapshot }
	if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.Data.Payload.Data.Subscription.Presentation == nil {
		r.Fatalf("serving %s: %v", out, err)
	}
	return reply.Data.Payload.Data.Subscription.Presentation
}

func (r *quotaSnapshotRig) child(now time.Time) *desktop.SubscriptionPresentation {
	r.Helper()
	path := filepath.Join(r.TempDir(), "reply.json")
	args, err := json.Marshal([]string{now.Format(time.RFC3339), r.home, path, "--state-dir", r.state, "--format", "json", "desktop", "quota-snapshot"})
	if err != nil {
		r.Fatal(err)
	}
	cmd := exec.CommandContext(r.Context(), os.Args[0], "-test.run=^TestDesktopQuotaSnapshotTransport$")
	cmd.Env = append(os.Environ(), quotaSnapshotChild+"="+string(args))
	if out, err := cmd.CombinedOutput(); err != nil {
		r.Fatalf("child: %v\n%s", err, out)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		r.Fatal(err)
	}
	_, p := decodeQuotaSnapshot(r.T, string(body))
	if len(p.Clients) != 1 || len(p.Clients[0].Windows) != 2 {
		r.Fatalf("child section = %s", body)
	}
	return p
}

func listQuotaState(t *testing.T, state string) []string {
	t.Helper()
	var names []string
	entries, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestDesktopQuotaRefreshClaudeIsolationBinding(t *testing.T) {
	t.Run("same account", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		old := r.shows("first", 0, first, 40, true)
		r.now = r.now.Add(2 * time.Minute)
		r.refresh("--local-only")
		r.shows("same file version", 0, first, 40, true)
		second := r.now.Add(-time.Second)
		r.commit("a", second, 44)
		if c := r.shows("next version", 0, second, 44, true); c.Delivery.Sequence <= old.Delivery.Sequence {
			t.Fatalf("sequence %d did not pass %d", c.Delivery.Sequence, old.Delivery.Sequence)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		r.now = r.now.Add(time.Minute)
		r.prose = func(context.Context) (quota.ClaudeProseResult, error) {
			return quota.ClaudeProseResult{}, context.DeadlineExceeded
		}
		r.refresh("--manual")
		c := r.shows("timeout", 0, first, 40, true)
		if r.proseCalls != 1 || c.Delivery.FailureAt == nil {
			t.Fatalf("calls %d delivery %+v", r.proseCalls, c.Delivery)
		}
	})
	t.Run("residue", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		// A helper that died after opening its cycle committed nothing else.
		r.sql(`UPDATE quota_cycle SET seq=seq+1 WHERE singleton=1`)
		r.shows("abandoned cycle", 0, first, 40, true)
		if err := os.Remove(filepath.Join(r.state, "quota-delivery.lock")); err != nil {
			t.Fatal(err)
		}
		r.now = r.now.Add(time.Minute)
		r.file("b", r.now.Add(-time.Second), 70)
		r.refresh("--local-only")
		if c := r.claude(); c.Delivery.Kind != desktop.DeliveryWithdrawal || len(c.Windows) != 0 {
			t.Fatalf("damaged guard published another account: %+v", c)
		}
	})
	t.Run("damaged comparison", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		writeQuotaCLIRawConfig(t, r.home, `{"oauthAccount":`)
		c := r.shows("unreadable file", 0, first, 40, false)
		if c.Delivery.Comparison == nil || *c.Delivery.Comparison != "incomparable" {
			t.Fatalf("comparison = %v", c.Delivery.Comparison)
		}
		r.commit("a", first, 40)
		key := filepath.Join(r.state, "quota-identity.key")
		saved, err := os.ReadFile(key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(key); err != nil {
			t.Fatal(err)
		}
		r.shows("missing key", 0, first, 40, false)
		if _, err := os.Lstat(key); !os.IsNotExist(err) {
			t.Fatalf("a read recreated the key: %v", err)
		}
		if err := os.WriteFile(key, saved, 0600); err != nil {
			t.Fatal(err)
		}
		r.shows("comparable again", 0, first, 40, true)
	})
	t.Run("different account", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		stale := r.snapshot()
		r.now = r.now.Add(time.Minute)
		second := r.now.Add(-time.Second)
		r.file("b", second, 70)
		c := r.claude()
		if d := c.Delivery; d.Kind != desktop.DeliveryWithdrawal || !d.Permanent || d.Generation != 0 || d.Reason == nil || *d.Reason != "context_changed" ||
			d.Comparison == nil || *d.Comparison != "different" || len(c.Windows) != 0 || c.Identity != nil {
			t.Fatalf("uncommitted other account = %+v %+v", d, c)
		}
		r.refresh("--local-only")
		r.shows("first windows of the new account", 1, second, 70, true)
		fresh := r.snapshot()
		if fresh.Transaction.CoreEpoch != stale.Transaction.CoreEpoch || fresh.Transaction.Revision <= stale.Transaction.Revision ||
			stale.Clients[0].Delivery.Generation >= fresh.Clients[0].Delivery.Generation {
			t.Fatalf("a late reply cannot be ordered: %+v then %+v", stale.Transaction, fresh.Transaction)
		}
		// Returning to A does not return the version withdrawn with A.
		r.now = r.now.Add(time.Minute)
		r.commit("a", first, 40)
		if c := r.claude(); c.Delivery.Generation != 2 || len(c.Windows) != 0 {
			t.Fatalf("withdrawn version came back: %+v %+v", c.Delivery, c.Windows)
		}
		third := r.now.Add(-time.Second)
		r.commit("a", third, 41)
		r.shows("a newer version of A", 2, third, 41, true)
	})
	t.Run("new account after text", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		r.commit("a", r.now.Add(-time.Minute), 40)
		r.now = r.now.Add(time.Minute)
		r.file("b", r.now.Add(-2*time.Minute), 69)
		reread := r.now.Add(2 * time.Second)
		r.prose = func(context.Context) (quota.ClaudeProseResult, error) {
			r.now = r.now.Add(3 * time.Second)
			r.file("b", reread, 70)
			return quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 71, WindowMinutes: 300, ResetsAt: r.now.Add(time.Hour)}}}, nil
		}
		r.refresh("--manual")
		r.shows("reread after text", 1, reread, 70, true)
	})
	t.Run("independent writer", func(t *testing.T) {
		r := newQuotaSnapshotRig(t)
		first := r.now.Add(-time.Minute)
		r.commit("a", first, 40)
		r.now = r.now.Add(time.Minute)
		r.prose = func(context.Context) (quota.ClaudeProseResult, error) {
			// Another process moved the generation while this one was reading.
			r.sql(`UPDATE quota_envelopes_v2 SET context_generation=context_generation+1 WHERE client='claude'`)
			r.sql(`UPDATE quota_windows_v2 SET context_generation=context_generation+1 WHERE client='claude'`)
			r.sql(`UPDATE quota_windows_v2 SET presentation_evidence=NULL WHERE client='claude'`)
			return quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 99, WindowMinutes: 300, ResetsAt: r.now.Add(time.Hour)}}}, nil
		}
		r.refresh("--manual")
		r.shows("late usage", 1, first, 40, false)
	})
}
