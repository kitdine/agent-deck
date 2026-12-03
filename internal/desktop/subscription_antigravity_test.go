package desktop

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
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
	if len(agy.Windows) != 2 || !agy.Stale || agy.ObservedAt == nil || *agy.ObservedAt != now.Add(-time.Minute).Format(time.RFC3339Nano) ||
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
