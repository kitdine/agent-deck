package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravitySubscriptionSelectedClientsAndNullableWindows(t *testing.T) {
	core := openSubscriptionStore(t)
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	service := Service{Home: home}
	read := func() SubscriptionSnapshot {
		t.Helper()
		view, err := service.BuildSubscription(t.Context(), core, now)
		if err != nil || view.SelectedClients == nil {
			t.Fatalf("subscription missing selection: %+v %v", view, err)
		}
		return view
	}
	saveQuotaSettings(t, core, func(s *quota.Settings) {
		s.ProbeEnabled, s.ProbeClients = true, []quota.Client{quota.ClientCodex, quota.ClientAntigravity}
	})
	view := read()
	if !slices.Equal(*view.SelectedClients, []quota.Client{quota.ClientCodex, quota.ClientAntigravity}) ||
		len(view.Clients) != 2 || !reasonIs(subscriptionFor(t, view, "antigravity").Failure, quota.ReasonNeverProbed) {
		t.Fatalf("selected client without stored figures: %+v", view)
	}
	amount := int64(120)
	for _, w := range []quota.Observation{
		{Client: quota.ClientAntigravity, Source: quota.SourceAntigravityStatusLine, WindowKey: "oldest",
			ObservedAt: now.Add(-11 * time.Minute), WindowMinutesReason: quota.ReasonNotReported, RemainingAmount: &amount},
		{Client: quota.ClientAntigravity, Source: quota.SourceAntigravityStatusLine, WindowKey: "known-zero", VendorOrder: 1,
			ObservedAt: now.Add(-time.Minute), WindowMinutesReason: quota.ReasonNotReported, UsedPercentKnown: true},
		{Client: quota.ClientAntigravity, Source: quota.SourceAntigravityStatusLine, WindowKey: "disabled", VendorOrder: 2,
			ObservedAt: now, WindowMinutesReason: quota.ReasonNotReported, Disabled: true},
	} {
		recordQuotaWindow(t, core, w)
	}
	agy := subscriptionFor(t, read(), "antigravity")
	if len(agy.Windows) != 2 || agy.Stale || agy.ObservedAt == nil || *agy.ObservedAt != now.Add(-time.Minute).Format(time.RFC3339Nano) ||
		agy.TightestWindowKey == nil || *agy.TightestWindowKey != "known-zero" || agy.AttributionConfirmed ||
		agy.Source == nil || *agy.Source != string(quota.SourceAntigravityStatusLine) {
		t.Fatalf("window summary = %+v", agy)
	}
	a, b := agy.Windows[0], agy.Windows[1]
	if a.UsedPercent != nil || a.RemainingAmount == nil || *a.RemainingAmount != 120 ||
		a.ResetsAt != nil || !reasonIs(a.ResetsAtReason, quota.ReasonNotReported) ||
		b.UsedPercent == nil || *b.UsedPercent != 0 || b.RemainingAmount != nil || a.Shared || b.Shared {
		t.Fatalf("nullable windows = %+v, %+v", a, b)
	}
	data, err := json.Marshal(agy)
	if err != nil || !bytes.Contains(data, []byte(`"used_percent":null`)) ||
		!bytes.Contains(data, []byte(`"remaining_amount":120`)) || !bytes.Contains(data, []byte(`"remaining_amount":null`)) {
		t.Fatalf("nullable window wire: %s %v", data, err)
	}
	saveQuotaSettings(t, core, func(s *quota.Settings) {
		s.ProbeClients = []quota.Client{quota.ClientAntigravity}
	})
	view = read()
	if view.Reading || !slices.Equal(*view.SelectedClients, []quota.Client{quota.ClientAntigravity}) ||
		len(view.Clients) != 1 || len(view.Clients[0].Windows) != 0 {
		t.Fatalf("reading off lost selection or exposed figures: %+v", view)
	}
	empty := []quota.Client{}
	data, err = json.Marshal(SubscriptionSnapshot{SelectedClients: &empty})
	if err != nil || !bytes.Contains(data, []byte(`"selected_clients":[]`)) {
		t.Fatalf("known empty selection = %s, %v", data, err)
	}
	var old SubscriptionSnapshot
	if err := json.Unmarshal([]byte(`{"available":true,"reading":true,"clients":[]}`), &old); err != nil || old.SelectedClients != nil {
		t.Fatalf("old wire unexpectedly implies a selection: %+v %v", old, err)
	}
}

type replayAntigravityProbe struct {
	reading quota.AntigravityQuotaReading
	reason  quota.Reason
	calls   int
}

func (p *replayAntigravityProbe) Quota(context.Context, time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	p.calls++
	out := p.reading
	out.Windows = slices.Clone(out.Windows)
	return out, p.reason
}
func (p *replayAntigravityProbe) Credits(context.Context) quota.Reason {
	return quota.ReasonProbeFailed
}

// The card as the desktop builds it, over the production refresh cycle.
func TestAntigravityQuotaStabilityReplay(t *testing.T) {
	root, home := filepath.Join(t.TempDir(), "state"), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	core, err := quota.OpenRefreshCore(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	route := func(raw string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	route("{}")
	settings := quota.DefaultSettings()
	settings.ProbeEnabled, settings.ProbeClients = true, []quota.Client{quota.ClientAntigravity}
	if err := quota.SaveSettings(t.Context(), core.Core(), settings); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	mono := int64(time.Hour)
	const owner = "fixture-replay-owner@example.invalid"
	probe := &replayAntigravityProbe{reading: quota.AntigravityQuotaReading{Email: owner, PlanTier: "Fixture Tier", Windows: []quota.Observation{
		{WindowKey: "used", UsedPercentKnown: true, UsedPercent: 82, WindowMinutesReason: quota.ReasonNotReported},
		{WindowKey: "zero", UsedPercentKnown: true, WindowMinutesReason: quota.ReasonNotReported},
		{WindowKey: "unknown", WindowMinutesReason: quota.ReasonNotReported},
	}}}
	s := Service{
		StateRoot: core.Root(), Home: home, Now: func() time.Time { return now },
		QuotaBootStamp:      func() *quota.BootStamp { return &quota.BootStamp{Boot: "isolated", Mono: mono} },
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return probe, nil },
	}
	refresh := func(advance time.Duration, trigger quota.Trigger, calls int) {
		t.Helper()
		now, mono = now.Add(advance), mono+int64(advance)
		probe.calls = 0
		lock, err := store.AcquireQuotaRefreshLock(t.Context(), core.Root(), 0)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Release()
		ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
		defer cancel()
		if _, _, _, err := s.RefreshQuotaCycle(ctx, core, lock, home, trigger, settings, time.Hour); err != nil || probe.calls != calls {
			t.Fatalf("refresh made %d calls, want %d: %v", probe.calls, calls, err)
		}
	}
	check := func(label string, windows int, named bool, readAt time.Time) SubscriptionClient {
		t.Helper()
		view, err := s.BuildSubscription(t.Context(), core.Core(), now)
		if err != nil {
			t.Fatal(err)
		}
		card := subscriptionFor(t, view, "antigravity")
		wire, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		if len(card.Windows) != windows || card.AttributionConfirmed != named || (card.Identity != nil) != named ||
			(card.Plan != nil) != named || (card.PlanDisplay != nil) != named || bytes.Contains(wire, []byte("@example.invalid")) != named {
			t.Fatalf("%s: %s", label, wire)
		}
		if windows == 0 {
			return card
		}
		if card.ObservedAt == nil || *card.ObservedAt != readAt.Format(time.RFC3339Nano) {
			t.Fatalf("%s lost its reading time: %s", label, wire)
		}
		used, zero, unknown := card.Windows[0].UsedPercent, card.Windows[1].UsedPercent, card.Windows[2].UsedPercent
		if used == nil || *used != 82 || zero == nil || *zero != 0 || unknown != nil {
			t.Fatalf("%s changed its figures: %s", label, wire)
		}
		return card
	}

	refresh(0, quota.TriggerManual, 1)
	named := now
	check("named", 3, true, named)
	// The next reading names no account, so no earlier name or plan is shown.
	probe.reading.Email, probe.reading.PlanTier = "", ""
	refresh(time.Minute, quota.TriggerManual, 1)
	read := now
	check("no account", 3, false, read)

	probe.reason = quota.ReasonParseFailed
	refresh(time.Minute, quota.TriggerManual, 1)
	if card := check("failed", 3, false, read); !reasonIs(card.Failure, quota.ReasonParseFailed) {
		t.Fatalf("failure = %v", card.Failure)
	}
	probe.reason = ""

	route(`{"modelProvider":"unregistered"}`)
	refresh(time.Minute, quota.TriggerManual, 0)
	check("unknown route", 3, false, read)

	route(`{"modelProvider":"gemini"}`)
	refresh(time.Minute, quota.TriggerManual, 0)
	pausedAt := now
	if card := check("paused", 0, false, read); card.Applicable || !reasonIs(card.ApplicableReason, quota.ReasonNonSubscription) {
		t.Fatalf("paused = %+v", card)
	}
	route("{}")
	refresh(time.Minute, quota.TriggerLocalOnly, 0)
	if card := check("resumed", 3, false, read); !card.Applicable || card.QuotaContext != nil {
		t.Fatalf("resumed = %+v", card)
	}
	// The public command keeps reporting the pause until a new reading.
	reportsPause := func(label string) {
		t.Helper()
		view, err := s.BuildQuotaCommandSubscription(t.Context(), core.Core(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if cli := subscriptionFor(t, view, "antigravity"); len(cli.Windows) != 0 || !cli.Applicable || cli.Failure != nil || cli.QuotaContext == nil ||
			cli.QuotaContext.Reason != string(quota.InvalidatedNonSubscription) || cli.QuotaContext.InvalidatedAt != pausedAt.Format(time.RFC3339Nano) {
			t.Fatalf("quota command %s: %+v", label, cli)
		}
	}
	reportsPause("after the return")
	// A route that cannot be read after the return keeps the figures, both
	// before the writer has seen it and after.
	unknown := func(label string) {
		t.Helper()
		route(`{"modelProvider":`)
		for range 2 {
			if card := check(label, 3, false, read); !card.Applicable || card.QuotaContext != nil {
				t.Fatalf("%s = %+v", label, card)
			}
			refresh(time.Minute, quota.TriggerManual, 0)
		}
	}
	unknown("unreadable after the return")
	reportsPause("over an unreadable route")
	route("{}")
	check("readable before the writer", 3, false, read)
	all := probe.reading.Windows
	probe.reading.Windows = all[2:]
	refresh(time.Minute, quota.TriggerManual, 1)
	probe.reading.Windows = all
	read = now
	check("last window read", 3, false, read)
	unknown("unreadable after a partial reading")
	route("{}")
	refresh(time.Minute, quota.TriggerLocalOnly, 0)

	probe.reading.Email = "fixture-replay-other@example.invalid"
	probe.reading.Windows = nil
	refresh(time.Minute, quota.TriggerManual, 1)
	if card := check("another account", 0, false, read); card.QuotaContext == nil || card.QuotaContext.Reason != string(quota.InvalidatedContextChanged) {
		t.Fatalf("another account = %+v", card)
	}
}

// The builder alone decides on the public view. Its caller sets nothing.
func TestQuotaCommandBuilderReportsThePublicPause(t *testing.T) {
	core := openSubscriptionStore(t)
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	saveQuotaSettings(t, core, func(s *quota.Settings) {
		s.ProbeEnabled = true
		s.ProbeClients = []quota.Client{quota.ClientAntigravity}
	})
	// A confirmed return from a paused route, before any new reading.
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,applicable,context_generation,invalidated_at,invalidated_reason)
		VALUES('antigravity',1,1,?,'non_subscription')`, at.Format(time.RFC3339Nano))
	projectionSQL(t, core, `INSERT INTO quota_display_state(client,epoch,generation,successor_generation,baseline_correlation,baseline_key_id,suspended_windows)
		SELECT 'antigravity',epoch,0,1,'','',json_array(json_object('Window',json_object('WindowKey','prior-window','Source','antigravity_statusline',
		'ObservedAt',?,'UsedPercent',82,'UsedPercentKnown',json('true')))) FROM derived_snapshot_generation WHERE singleton=1`, at.Add(-time.Minute).Format(time.RFC3339Nano))
	s := Service{Home: home, Now: func() time.Time { return at }}
	command, err := s.BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card := subscriptionFor(t, command, "antigravity"); len(card.Windows) != 0 || card.Failure != nil || card.QuotaContext == nil ||
		card.QuotaContext.Reason != string(quota.InvalidatedNonSubscription) || card.QuotaContext.InvalidatedAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("quota command = %+v", card)
	}
	view, err := s.BuildSubscription(t.Context(), core, at)
	if err != nil {
		t.Fatal(err)
	}
	if card := subscriptionFor(t, view, "antigravity"); len(card.Windows) != 1 || card.QuotaContext != nil {
		t.Fatalf("desktop = %+v", card)
	}
}
