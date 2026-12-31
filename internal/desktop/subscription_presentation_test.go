package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

// delivered returns the section a current desktop reader sees, after checking
// that the v1 slots beside it disclose nothing while reading is on.
func delivered(t *testing.T, s SubscriptionSnapshot) SubscriptionSnapshot {
	t.Helper()
	p := s.Presentation
	if p == nil {
		t.Fatal("subscription has no presentation")
	}
	legacy := s
	legacy.Presentation, legacy.transaction = nil, nil
	if p.Reading && !reflect.DeepEqual(legacy, unavailableSubscription()) {
		t.Fatalf("v1 slots disclose quota: %+v", legacy)
	}
	return SubscriptionSnapshot{Projection: p.Projection, Available: p.Available, Reading: p.Reading, SelectedClients: p.SelectedClients, Clients: p.Clients}
}

// withheld reports a section that could not be read under a verified root.
func withheld(t *testing.T, s SubscriptionSnapshot) bool {
	t.Helper()
	got := delivered(t, s)
	return s.Presentation.Root != nil && !got.Available && got.Projection == nil && len(got.Clients) == 0
}

// Every desktop path must describe one committed state the same way.
func TestDesktopQuotaProjectionParity(t *testing.T) {
	s, core, _ := newServingFixture(t)
	ctx, now := t.Context(), s.now()
	at := now.Format(time.RFC3339Nano)
	projectionSeed(t, core, now)
	saveQuotaSettings(t, core, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity}
	})
	projectionSQL(t, core, `INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,cycle_seq,expected_update_at,effective_interval_seconds) VALUES
		('codex','private-account-sentinel','codex','codex_app_server',?,0,300,'','',0,'','',4,?,300),
		('codex','private-account-sentinel','codex_secondary','codex_app_server',?,1,10080,'','',79,'','',4,NULL,NULL)`, at, now.Add(5*time.Minute).Format(time.RFC3339Nano), at)
	hour := now.Add(-time.Hour).Format(time.RFC3339Nano)
	projectionSQL(t, core, `UPDATE quota_windows_v2 SET observed_at=?,expected_update_at=?,effective_interval_seconds=300 WHERE client='claude'`, hour, now.Add(-55*time.Minute).Format(time.RFC3339Nano))
	projectionSQL(t, core, `INSERT INTO quota_windows_v2(client,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at)
		VALUES('claude','seven_day','claude_status_line',?,1,10080,'','',64,?,'')`, hour, now.Add(-time.Minute).Format(time.RFC3339Nano))
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,source,observed_at,failure,failure_at,failure_observed_at) VALUES('antigravity','antigravity_statusline',?,'probe_failed',?,?)`, at, at, at)
	projectionSQL(t, core, `INSERT INTO quota_windows_v2(client,window_key,source,observed_at,vendor_order,window_minutes_reason,label,used_percent,resets_at,used_percent_known,remaining_amount)
		VALUES('antigravity','agy:one','antigravity_statusline',?,0,'not_reported','Quota window',0,'',0,10)`, at)
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	if _, err := s.PublishServingSnapshot(ctx, request, true); err != nil {
		t.Fatal(err)
	}

	stable := func(section SubscriptionSnapshot) SubscriptionPresentation {
		t.Helper()
		delivered(t, section)
		p := *section.Presentation
		if p.Transaction != nil {
			tx := *p.Transaction
			tx.Mono = nil
			p.Transaction = &tx
		}
		if p.Projection != nil {
			projection := *p.Projection
			projection.Mono = 0
			p.Projection = &projection
		}
		return p
	}
	fixture := map[string]SubscriptionSnapshot{}
	read := func(label string) SubscriptionPresentation {
		t.Helper()
		root, err := quota.OpenReadRoot(s.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		reader, err := store.OpenReadOnly(ctx, s.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		section, _ := s.DesktopSubscription(ctx, root, reader, "")
		want := stable(section)
		fixture[label] = fixtureSubscription(section)
		if want.Root == nil {
			t.Fatalf("%s: root is not verified", label)
		}
		full, err := s.Build(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		today, err := s.BuildToday(ctx)
		if err != nil {
			t.Fatal(err)
		}
		serving, err := s.ReadServingSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for path, got := range map[string]SubscriptionSnapshot{
			"full": full.Snapshot.Subscription, "today": today.Snapshot.Subscription, "serving": serving.Payload.Data.Subscription,
		} {
			if !reflect.DeepEqual(stable(got), want) {
				a, _ := json.Marshal(stable(got))
				b, _ := json.Marshal(want)
				t.Fatalf("%s: %s path\n%s\nindependent\n%s", label, path, a, b)
			}
		}
		return want
	}
	client := func(p SubscriptionPresentation, name string) SubscriptionClient {
		t.Helper()
		return subscriptionFor(t, SubscriptionSnapshot{Clients: p.Clients}, name)
	}

	p := read("readings")
	for _, name := range []string{"codex", "claude", "antigravity"} {
		c := client(p, name)
		if c.Delivery == nil || c.Delivery.Kind != DeliverySnapshot || c.Delivery.RejectedThrough != nil || len(c.Windows) == 0 || c.Windows[0].Display == nil {
			t.Fatalf("%s = %+v", name, c)
		}
	}
	codexWindows, claudeWindows := client(p, "codex").Windows, client(p, "claude").Windows
	if d := codexWindows[0].Display; d.Expired || d.ExpectedUpdateAt == nil || *d.EffectiveIntervalSeconds != 300 {
		t.Fatalf("planned window = %+v", d)
	}
	if d := codexWindows[1].Display; d.Expired || d.ExpectedUpdateAt != nil || d.EffectiveIntervalSeconds != nil {
		t.Fatalf("window without a plan = %+v", d)
	}
	if d := claudeWindows[0].Display; !d.Expired || d.PreviousPeriod || d.Attributed {
		t.Fatalf("expired window = %+v", d)
	}
	if d := claudeWindows[1].Display; d.Expired || !d.PreviousPeriod {
		t.Fatalf("window past its reset = %+v", d)
	}
	if d := client(p, "antigravity").Delivery; d.FailureAt == nil || *d.FailureAt != at {
		t.Fatalf("failure = %+v", d)
	}
	// Zero is a reading; an unreported percentage is not zero.
	if codex, agy := client(p, "codex").Windows[0], client(p, "antigravity").Windows[0]; codex.UsedPercent == nil || *codex.UsedPercent != 0 || agy.UsedPercent != nil || agy.RemainingAmount == nil {
		t.Fatalf("zero %+v unreported %+v", codex, agy)
	}

	projectionSQL(t, core, `UPDATE quota_envelopes_v2 SET rejected_through_seq=-1 WHERE client='codex'`)
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason) VALUES('claude',3,?,'identity_key_reset')`, at)
	projectionSQL(t, core, `UPDATE quota_windows_v2 SET context_generation=3 WHERE client='claude'`)
	projectionSQL(t, core, `UPDATE quota_envelopes_v2 SET invalidated_at=?,invalidated_reason='non_subscription' WHERE client='antigravity'`, at)
	p = read("rejections")
	if d := client(p, "codex").Delivery; d.RejectedThrough == nil || *d.RejectedThrough != 0 {
		t.Fatalf("legacy rejection = %+v", d)
	}
	if c := client(p, "claude"); c.Delivery.Kind != DeliveryWithdrawal || !c.Delivery.Permanent || c.Delivery.Generation != 3 || !reasonIs(c.Delivery.Reason, "identity_key_reset") || len(c.Windows) != 0 {
		t.Fatalf("permanent withdrawal = %+v", c.Delivery)
	}
	if c := client(p, "antigravity"); c.Delivery.Kind != DeliveryWithdrawal || c.Delivery.Permanent || !reasonIs(c.Delivery.Reason, "non_subscription") || len(c.Windows) != 0 {
		t.Fatalf("pause = %+v", c)
	}

	projectionSQL(t, core, `UPDATE settings SET value='broken' WHERE key='quota.probe'`)
	if p = read("unreadable settings"); p.Available || p.Transaction == nil || len(p.Clients) != 0 {
		t.Fatalf("unreadable settings = %+v", p)
	}

	projectionSQL(t, core, `UPDATE settings SET value='off' WHERE key='quota.probe'`)
	if p = read("reading off"); !p.Available || p.Reading || !reasonIs(client(p, "claude").Delivery.Reason, "probe_disabled") || client(p, "claude").Delivery.Permanent {
		t.Fatalf("reading off = %+v", p)
	}

	// A root swapped under the read is not the root the caller asked about.
	projectionSQL(t, core, `UPDATE settings SET value='on' WHERE key='quota.probe'`)
	root, err := quota.OpenReadRoot(s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	reader, err := store.OpenReadOnly(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	moved := s.StateRoot + ".moved"
	if err := os.Rename(s.StateRoot, moved); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(moved, s.StateRoot)
	section, err := s.DesktopSubscription(ctx, root, reader, "late")
	if got := delivered(t, section); !errors.Is(err, ErrSubscriptionRootUnverified) || section.Presentation.Root != nil || got.Available || len(got.Clients) != 0 ||
		section.Presentation.RequestID == nil || *section.Presentation.RequestID != "late" {
		t.Fatalf("replaced root = %+v, %v", section.Presentation, err)
	}
	fixture["unverified root"] = fixtureSubscription(section)
	compareQuotaPresentationFixture(t, fixture)
}

// The macOS decoder tests read these same producer payloads.
func compareQuotaPresentationFixture(t *testing.T, sections map[string]SubscriptionSnapshot) {
	t.Helper()
	path := filepath.Join("..", "..", "desktop", "fixtures", "v1", "quota-presentation.json")
	got, err := json.MarshalIndent(sections, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("AGENTDECK_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("quota-presentation.json is stale; got:\n%s", got)
	}
}

// Each delivery's quota section answers the request of that call alone. A
// stored or shared publication answers none, so no later read replays it.
func TestDesktopQuotaRequestCorrelation(t *testing.T) {
	s, core, _ := newServingFixture(t)
	ctx := t.Context()
	projectionSeed(t, core, s.now())
	answers := func(label string, section SubscriptionSnapshot, id string) {
		t.Helper()
		p := section.Presentation
		if p == nil || id == "" && p.RequestID != nil || id != "" && (p.RequestID == nil || *p.RequestID != id) {
			t.Fatalf("%s answers %+v, want %q", label, p, id)
		}
	}
	request := func(id string) Request {
		return Request{WireVersion: 1, RecentLimit: DefaultRecentLimit, RequestID: id}
	}
	published, err := s.PublishServingSnapshot(ctx, request("publisher"), true)
	if err != nil {
		t.Fatal(err)
	}
	answers("stored publication", published.Payload.Data.Subscription, "")
	stored, err := os.ReadFile(filepath.Join(s.StateRoot, servingFilename))
	if err != nil || strings.Contains(string(stored), "publisher") {
		t.Fatalf("the stored publication keeps a request id: %v", err)
	}
	for _, id := range []string{"r-2", "r-1", ""} {
		full, err := s.Build(ctx, request(id))
		if err != nil {
			t.Fatal(err)
		}
		answers("full "+id, full.Snapshot.Subscription, id)
		today, err := s.buildToday(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		answers("today "+id, today.Snapshot.Subscription, id)
		cached, err := s.ReadOrBootstrapServingSnapshot(ctx, request(id))
		if err != nil {
			t.Fatal(err)
		}
		answers("cached "+id, cached.Payload.Data.Subscription, id)
		if delivered(t, cached.Payload.Data.Subscription); !cached.Payload.Data.Subscription.Presentation.Available {
			t.Fatalf("cached %s has no section", id)
		}
	}
	if err := request("a b").Validate(); !errors.Is(err, ErrInvalidRequestID) {
		t.Fatalf("an invalid id passed: %v", err)
	}

	// A runtime publication delivered by bootstrap is read again under the
	// bootstrap's own request; a publication of another epoch shows nothing.
	generation, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.ServingSubscription(ctx, generation.CoreEpoch, "boot-1")
	if err != nil || !delivered(t, current).Available {
		t.Fatalf("current epoch: %+v %v", current.Presentation, err)
	}
	answers("current epoch", current, "boot-1")
	other, err := s.ServingSubscription(ctx, generation.CoreEpoch+1, "boot-2")
	if err != nil || !withheld(t, other) {
		t.Fatalf("another epoch: %+v %v", other.Presentation, err)
	}
	answers("another epoch", other, "boot-2")
	// The ownership refusal itself is covered by the ownership probe.
	missing, _ := (Service{StateRoot: filepath.Join(t.TempDir(), "missing"), Now: s.Now}).ServingSubscription(ctx, generation.CoreEpoch, "boot-3")
	if missing.Presentation == nil || missing.Presentation.Root != nil || delivered(t, missing).Available {
		t.Fatalf("a root that cannot be verified: %+v", missing.Presentation)
	}
	answers("unverified root", missing, "boot-3")
	// A newer core database is refused; the section still names its root.
	projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion+1)
	ahead, err := s.ServingSubscription(ctx, generation.CoreEpoch, "boot-4")
	if !errors.Is(err, store.ErrSchemaAhead) || !withheld(t, ahead) || ahead.Presentation.Root == nil {
		t.Fatalf("a newer core database: %+v %v", ahead.Presentation, err)
	}
	answers("newer core database", ahead, "boot-4")
	projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion)

	// A section that cannot be read still answers.
	projectionSQL(t, core, `UPDATE settings SET value='broken' WHERE key='quota.probe'`)
	unread, err := s.Build(ctx, request("unread"))
	if err != nil || !withheld(t, unread.Snapshot.Subscription) {
		t.Fatalf("unreadable section: %+v %v", unread.Snapshot.Subscription.Presentation, err)
	}
	answers("unreadable section", unread.Snapshot.Subscription, "unread")
}
