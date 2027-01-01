package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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

func TestAntigravityProvenKeyResetWithdrawal(t *testing.T) {
	frames := map[string]SubscriptionSnapshot{}
	t.Run("active reference", func(t *testing.T) {
		r := newKeyResetReplay(t)
		replacement := newKeyResetReplay(t)
		frames["warm"] = r.read()
		warm := r.card(frames["warm"], "antigravity")
		if len(warm.Windows) != 1 || !warm.AttributionConfirmed || warm.Identity == nil || warm.PlanDisplay == nil {
			t.Fatalf("warm Antigravity: %+v", warm)
		}
		codex := r.card(frames["warm"], "codex")
		claude := r.card(frames["warm"], "claude")
		if len(codex.Windows) != 1 || len(claude.Windows) != 2 || claude.AttributionConfirmed ||
			!claude.Windows[0].Display.Attributed || claude.Windows[1].Display.Attributed {
			t.Fatalf("expected a Codex window and mixed direct/anonymous Claude windows: %+v / %+v", codex, claude)
		}
		r.route(`{"modelProvider":`)
		frames["unknown"] = r.read()
		assertKeyResetRead(t, r.card(frames["unknown"], "antigravity"), warm, false)

		key := r.key("antigravity")
		original := key + ".saved"
		r.rename(key, original)
		r.copyKey(replacement.key("antigravity"), key)
		frames["reset"] = r.read()
		r.assertReadTimeReset(frames["reset"], warm.Delivery.Generation)
		for _, route := range []string{`{"modelProvider":"gemini"}`, `{}`} {
			r.route(route)
			r.assertReadTimeReset(r.read(), warm.Delivery.Generation)
		}
		if !reflect.DeepEqual(r.card(frames["reset"], "codex"), codex) ||
			!reflect.DeepEqual(r.card(frames["reset"], "claude"), claude) ||
			frames["reset"].Presentation.Transaction.Revision != frames["warm"].Presentation.Transaction.Revision {
			t.Fatal("read-time reset changed a peer or wrote the core")
		}

		r.remove(key)
		frames["missing"] = r.read()
		assertKeyResetRead(t, r.card(frames["missing"], "antigravity"), warm, true)
		r.write(key, "invalid key")
		assertKeyResetRead(t, r.card(r.read(), "antigravity"), warm, true)
		r.rename(original, key)
		frames["reverified"] = r.read()
		reverified := r.card(frames["reverified"], "antigravity")
		if reverified.Delivery.Generation != warm.Delivery.Generation || !reverified.AttributionConfirmed ||
			!reflect.DeepEqual(warm.Windows, reverified.Windows) {
			t.Fatalf("same-generation revalidation: %+v", reverified)
		}

		r.copyKey(key, key+".first")
		r.copyKey(replacement.key("antigravity"), key)
		r.refresh(quota.TriggerLocalOnly, 0)
		frames["committed"] = r.read()
		r.assertCommittedKeyReset(frames["committed"], warm.Delivery.Generation+1)
		r.probe.reading.Email = "other-agy@example.test"
		r.probe.reading.Windows[0].UsedPercent = 73
		r.refresh(quota.TriggerManual, 1)
		frames["successor"] = r.read()
		successor := r.card(frames["successor"], "antigravity")
		if successor.Delivery.Generation != warm.Delivery.Generation+1 || successor.Delivery.Sequence != 0 ||
			len(successor.Windows) != 1 || *successor.Windows[0].UsedPercent != 73 {
			t.Fatalf("successor: %+v", successor)
		}

		claudeKey := r.key("claude")
		r.rename(claudeKey, claudeKey+".saved")
		r.copyKey(replacement.key("claude"), claudeKey)
		claudeReset := r.read()
		r.assertReset(claudeReset, claude.Delivery.Generation, "claude")
		if !reflect.DeepEqual(r.card(claudeReset, "codex"), r.card(frames["successor"], "codex")) ||
			!reflect.DeepEqual(r.card(claudeReset, "antigravity"), successor) {
			t.Fatal("Claude key reset affected a peer")
		}
		r.rename(claudeKey+".saved", claudeKey)

		r.rename(key, key+".current")
		frames["successor missing"] = r.read()
		assertKeyResetRead(t, r.card(frames["successor missing"], "antigravity"), successor, true)
		r.write(key, "invalid key")
		frames["successor invalid"] = r.read()
		assertKeyResetRead(t, r.card(frames["successor invalid"], "antigravity"), successor, true)
		for _, frame := range []string{"successor missing", "successor invalid"} {
			for _, peer := range []string{"claude", "codex"} {
				if !reflect.DeepEqual(r.card(frames[frame], peer), r.card(frames["successor"], peer)) {
					t.Fatalf("%s: Antigravity key loss changed %s", frame, peer)
				}
			}
		}
		r.rename(key+".current", key)
		r.probe.reading.Windows[0].UsedPercent = 81
		r.refresh(quota.TriggerManual, 1)
		frames["successor recovered"] = r.read()
		recovered := r.card(frames["successor recovered"], "antigravity")
		if recovered.Delivery.Generation != successor.Delivery.Generation || !recovered.AttributionConfirmed ||
			len(recovered.Windows) != 1 || *recovered.Windows[0].UsedPercent != 81 || *recovered.ObservedAt == *successor.ObservedAt {
			t.Fatalf("expected a new attributable reading after key recovery: %+v", recovered)
		}
		r.rename(key, key+".current")
		r.copyKey(key+".first", key)
		frames["successor second reset"] = r.read()
		r.assertReadTimeReset(frames["successor second reset"], recovered.Delivery.Generation)
		r.rename(key+".current", key)
		frames["successor second return"] = r.read()
		returned := r.card(frames["successor second return"], "antigravity")
		if returned.Delivery.Generation != recovered.Delivery.Generation ||
			!reflect.DeepEqual(returned.Windows, recovered.Windows) {
			t.Fatalf("expected the same reading when the second reset's previous key returns: %+v", returned)
		}
	})
	t.Run("suspended reference", func(t *testing.T) {
		r := newKeyResetReplay(t)
		replacement := newKeyResetReplay(t)
		frames["before pause"] = r.read()
		warm := r.card(frames["before pause"], "antigravity")
		r.route(`{"modelProvider":"gemini"}`)
		r.refresh(quota.TriggerLocalOnly, 0)
		frames["paused"] = r.read()
		paused := r.card(frames["paused"], "antigravity")
		if paused.Delivery.Kind != DeliveryWithdrawal || paused.Delivery.Permanent || len(paused.Windows) != 0 ||
			paused.Delivery.Generation != warm.Delivery.Generation+1 {
			t.Fatalf("expected reversible suspension: %+v", paused)
		}
		var identities int
		if err := r.core.Core().DB.QueryRowContext(t.Context(), "SELECT count(*) FROM quota_identities WHERE client='antigravity' AND baseline_key_id<>''").Scan(&identities); err != nil || identities != 0 {
			t.Fatalf("the original key reference should be present only in the suspension: count=%d, error=%v", identities, err)
		}
		r.copyKey(replacement.key("antigravity"), r.key("antigravity"))
		r.assertReadTimeReset(r.read(), paused.Delivery.Generation)
		r.route(`{}`)
		frames["reset on return"] = r.read()
		r.assertReadTimeReset(frames["reset on return"], paused.Delivery.Generation)
		r.refresh(quota.TriggerLocalOnly, 0)
		r.assertReset(r.read(), paused.Delivery.Generation+1, "antigravity")
	})
	t.Run("incomparable then first different account", func(t *testing.T) {
		r := newKeyResetReplay(t)
		warm := r.card(r.read(), "antigravity")
		r.route(`{"modelProvider":"gemini"}`)
		r.refresh(quota.TriggerLocalOnly, 0)
		r.route(`{}`)
		key := r.key("antigravity")
		r.rename(key, key+".saved")
		r.refresh(quota.TriggerLocalOnly, 0)
		assertKeyResetRead(t, r.card(r.read(), "antigravity"), warm, true)
		r.rename(key+".saved", key)
		r.probe.reading.Email = "other-agy@example.test"
		r.probe.reading.Windows = nil
		r.refresh(quota.TriggerManual, 1)
		card := r.card(r.read(), "antigravity")
		if card.Delivery.Kind != DeliveryWithdrawal || !card.Delivery.Permanent ||
			!reasonIs(card.Delivery.Reason, quota.Reason(quota.InvalidatedContextChanged)) || len(card.Windows) != 0 {
			t.Fatalf("expected first different account to clear suspended readings: %+v", card)
		}
	})
	t.Run("missing key across route pause", func(t *testing.T) {
		r := newKeyResetReplay(t)
		replacement := newKeyResetReplay(t)
		frames["carry warm"] = r.read()
		warm := r.card(frames["carry warm"], "antigravity")
		key := r.key("antigravity")
		r.copyKey(replacement.key("antigravity"), key)
		frames["carry reset"] = r.read()
		r.assertReadTimeReset(frames["carry reset"], warm.Delivery.Generation)

		// The replacement disappears before the writer sees it. The
		// original key was overwritten and never comes back.
		r.remove(key)
		r.route(`{"modelProvider":"gemini"}`)
		r.refresh(quota.TriggerLocalOnly, 0)
		frames["carry pause"] = r.read()
		paused := r.card(frames["carry pause"], "antigravity")
		r.route(`{}`)
		r.refresh(quota.TriggerLocalOnly, 0)
		frames["carry resumed"] = r.read()
		resumed := r.card(frames["carry resumed"], "antigravity")
		assertKeyResetRead(t, resumed, warm, true)
		if paused.Delivery.Kind != DeliveryWithdrawal || paused.Delivery.Permanent ||
			resumed.Delivery.Generation != warm.Delivery.Generation+1 ||
			resumed.Delivery.Generation != paused.Delivery.Generation || resumed.Delivery.Sequence != 0 {
			t.Fatal("route recovery did not carry the same observation into the pause successor")
		}

		r.copyKey(replacement.key("antigravity"), key)
		r.refresh(quota.TriggerLocalOnly, 0)
		frames["carry committed"] = r.read()
		r.assertCommittedKeyReset(frames["carry committed"], resumed.Delivery.Generation+1)
		r.probe.reading.Email = "other-agy@example.test"
		r.probe.reading.Windows[0].UsedPercent = 73
		r.refresh(quota.TriggerManual, 1)
		frames["carry successor"] = r.read()
		successor := r.card(frames["carry successor"], "antigravity")
		if successor.Delivery.Kind != DeliverySnapshot || successor.Delivery.Comparison != nil ||
			successor.Delivery.Generation <= resumed.Delivery.Generation || len(successor.Windows) != 1 ||
			*successor.Windows[0].UsedPercent != 73 || *successor.ObservedAt == *warm.ObservedAt {
			t.Fatalf("expected a qualified successor with a new reading: %+v", successor)
		}
		r.remove(key)
		frames["carry successor missing"] = r.read()
		assertKeyResetRead(t, r.card(frames["carry successor missing"], "antigravity"), successor, true)
	})
	t.Run("codex first identity rejection", func(t *testing.T) {
		r := newKeyResetReplay(t)
		frames["codex before fence"] = r.read()
		before := r.card(frames["codex before fence"], "codex")
		if len(before.Windows) != 1 || before.Delivery.RejectedThrough != nil || before.Delivery.Sequence == 0 {
			t.Fatalf("expected an allowed Codex reading without a previous fence: %+v", before)
		}
		r.commitCodexIdentityOnly()
		frames["codex first fence"] = r.read()
		first := r.card(frames["codex first fence"], "codex")
		if first.Delivery.Kind != DeliverySnapshot || first.Delivery.Generation != before.Delivery.Generation ||
			first.Delivery.Sequence != before.Delivery.Sequence || first.Delivery.RejectedThrough == nil ||
			*first.Delivery.RejectedThrough != before.Delivery.Sequence || len(first.Windows) != 0 {
			t.Fatalf("expected the first Codex fence on the unchanged usage sequence: %+v delivery=%+v", first, first.Delivery)
		}
	})
	t.Run("identical wire from carried and fresh windows", func(t *testing.T) {
		collectKeyResetObservationCollision(t, frames)
	})
	for _, unknownRoute := range []bool{false, true} {
		name, prefix := "missing key with partially updated windows", "partial key loss"
		if unknownRoute {
			name, prefix = "committed key reset while route is unknown", "unknown route reset"
		}
		t.Run(name, func(t *testing.T) {
			r := newKeyResetReplay(t)
			replacement := newKeyResetReplay(t)
			frames[prefix+" warm"] = r.read()
			key := r.key("antigravity")
			r.copyKey(replacement.key("antigravity"), key)
			frames[prefix+" read time"] = r.read()
			r.assertReadTimeReset(frames[prefix+" read time"], 0)
			r.refresh(quota.TriggerLocalOnly, 0)
			if unknownRoute {
				r.route(`{"modelProvider":`)
			}
			frames[prefix+" committed"] = r.read()
			r.assertCommittedKeyReset(frames[prefix+" committed"], 1)
			if unknownRoute {
				stamp := r.service.QuotaBootStamp
				r.service.QuotaBootStamp = func() *quota.BootStamp { return nil }
				frames[prefix+" unstamped"] = r.read()
				r.assertReset(frames[prefix+" unstamped"], 1, "antigravity")
				if frames[prefix+" unstamped"].Presentation.Projection != nil {
					t.Fatal("committed withdrawal must not invent a missing boot stamp")
				}
				r.service.QuotaBootStamp = stamp
				var selectedAt string
				if err := r.core.Core().DB.QueryRowContext(t.Context(), "SELECT selected_at FROM provider_selections WHERE client='claude'").Scan(&selectedAt); err != nil {
					t.Fatal(err)
				}
				projectionSQL(t, r.core.Core(), "UPDATE provider_selections SET selected_at='invalid' WHERE client='claude'")
				frames[prefix+" unknown peer"] = r.read()
				r.assertCommittedKeyReset(frames[prefix+" unknown peer"], 1)
				peer := r.card(frames[prefix+" unknown peer"], "claude")
				if len(peer.Windows) != 2 || peer.AttributionConfirmed || peer.Identity != nil {
					t.Fatalf("expected unchanged anonymous Claude figures under an unreadable selection: %+v", peer)
				}
				projectionSQL(t, r.core.Core(), "UPDATE provider_selections SET selected_at=? WHERE client='claude'", selectedAt)
			}
			r.route(`{}`)
			r.probe.reading.Email = "other-agy@example.test"
			r.probe.reading.Windows[0].UsedPercent = 73
			r.refresh(quota.TriggerManual, 1)
			frames[prefix+" successor"] = r.read()
			admitted := r.card(frames[prefix+" successor"], "antigravity")
			if admitted.Delivery.Generation != 1 || admitted.Delivery.Sequence != 0 ||
				len(admitted.Windows) != 1 || *admitted.Windows[0].UsedPercent != 73 || !admitted.AttributionConfirmed {
				t.Fatalf("expected a directly attributed same-generation successor: %+v", admitted)
			}
			if unknownRoute {
				return
			}
			r.probe.reading.Email = ""
			r.probe.reading.Windows = []quota.Observation{{WindowKey: "agy:review-second-bucket",
				UsedPercent: 21, UsedPercentKnown: true, WindowMinutesReason: quota.ReasonNotReported}}
			r.refresh(quota.TriggerManual, 1)
			r.rename(key, key+".current")
			frames[prefix+" new sibling"] = r.read()
			r.assertMixedMissingKey(frames[prefix+" new sibling"], admitted, 21)
			r.rename(key+".current", key)
			frames[prefix+" admitted sibling"] = r.read()
			r.probe.reading.Windows[0].UsedPercent = 91
			r.refresh(quota.TriggerManual, 1)
			r.write(key, "invalid key")
			frames[prefix+" changed sibling"] = r.read()
			r.assertMixedMissingKey(frames[prefix+" changed sibling"], admitted, 91)
		})
	}
	if !t.Failed() {
		compareKeyResetFixture(t, frames)
	}
}

func (r *keyResetReplay) assertMixedMissingKey(frame SubscriptionSnapshot, admitted SubscriptionClient, sibling float64) {
	r.t.Helper()
	card := r.card(frame, "antigravity")
	if card.Delivery.Generation != admitted.Delivery.Generation || card.Delivery.Sequence != 0 ||
		card.Delivery.Kind != DeliverySnapshot || !reasonIs(card.Delivery.Comparison, quota.Reason(quota.AccountIncomparable)) ||
		len(card.Windows) != 2 || *card.Windows[0].UsedPercent != 73 || *card.Windows[1].UsedPercent != sibling ||
		*card.Windows[0].ObservedAt != *admitted.Windows[0].ObservedAt || card.AttributionConfirmed || card.Identity != nil ||
		card.Windows[0].Key != admitted.Windows[0].Key || card.Windows[1].Key != "agy:review-second-bucket" {
		r.t.Fatalf("expected unchanged admitted window and a separate changed window: %+v", card)
	}
}

// Both producer histories show the same warm window and the same read-time
// reset. A client that missed the intervening committed reset cannot identify
// the fresh window from the final v1 frames alone.
func collectKeyResetObservationCollision(t *testing.T, frames map[string]SubscriptionSnapshot) {
	t.Helper()
	type history struct {
		name string
		r    *keyResetReplay
		key  string
	}
	produce := func(name string, fresh bool) history {
		r := newKeyResetReplay(t)
		replacement := newKeyResetReplay(t)
		r.settings.ProbeClients = []quota.Client{quota.ClientAntigravity}
		if err := quota.SaveSettings(t.Context(), r.core.Core(), r.settings); err != nil {
			t.Fatal(err)
		}
		frames[name+" warm"] = r.read()
		key := r.key("antigravity")
		original := key + ".saved"
		r.rename(key, original)
		r.copyKey(replacement.key("antigravity"), key)
		frames[name+" reset"] = r.read()
		r.assertReadTimeReset(frames[name+" reset"], 0)
		if fresh {
			observations := r.probe.reading.Windows
			// Rewind only the injected clock so both observations happen to
			// have the same wall time. The transaction stamps still advance.
			r.now = r.now.Add(-4 * time.Minute)
			r.refresh(quota.TriggerLocalOnly, 0)
			frames[name+" committed"] = r.read()
			r.assertCommittedKeyReset(frames[name+" committed"], 1)
			r.probe.reading.Windows = nil
			r.refresh(quota.TriggerManual, 1)
			r.probe.reading.Windows, r.probe.reading.Email = observations, ""
			r.refresh(quota.TriggerManual, 1)
		} else {
			r.remove(key)
			r.route(`{"modelProvider":"gemini"}`)
			r.refresh(quota.TriggerLocalOnly, 0)
			r.route(`{}`)
			r.refresh(quota.TriggerLocalOnly, 0)
			r.rename(original, key)
		}
		return history{name: name, r: r, key: key}
	}
	carried := produce("collision carried", false)
	fresh := produce("collision fresh", true)
	revisions := map[string]int64{}
	for _, h := range []history{carried, fresh} {
		revisions[h.name] = h.r.read().Presentation.Transaction.Revision
	}
	revision := max(revisions[carried.name], revisions[fresh.name])
	for _, h := range []history{carried, fresh} {
		// Real independent settings writes align section revisions without
		// supplying evidence about which observation was written.
		for n := revisions[h.name]; n < revision; n++ {
			if err := h.r.core.Core().SetSetting(t.Context(), "task11.fixture.unrelated", fmt.Sprint(n)); err != nil {
				t.Fatal(err)
			}
		}
		h.r.now = carried.r.now
		h.r.mono = int64(4 * time.Hour)
		frames[h.name+" comparable"] = h.r.read()
		h.r.remove(h.key)
		if err := h.r.core.Core().SetSetting(t.Context(), "task11.fixture.later", "completed"); err != nil {
			t.Fatal(err)
		}
		frames[h.name+" missing"] = h.r.read()
		warm := h.r.card(frames[h.name+" warm"], "antigravity")
		assertKeyResetRead(t, h.r.card(frames[h.name+" comparable"], "antigravity"), warm, false)
		assertKeyResetRead(t, h.r.card(frames[h.name+" missing"], "antigravity"), warm, true)
	}
	for _, phase := range []string{" warm", " reset", " comparable", " missing"} {
		wire := func(h history) []byte {
			f := frames[h.name+phase]
			p := *f.Presentation
			tx := *p.Transaction
			// Only the instance identifiers differ between the isolated
			// histories. Preserve both original outputs for Swift.
			p.Root, tx.CoreEpoch = optional("fixture-root"), 1
			p.Transaction = &tx
			if p.Projection != nil {
				projection := *p.Projection
				projection.CoreEpoch = 1
				p.Projection = &projection
			}
			f.Presentation = &p
			data, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		if !bytes.Equal(wire(carried), wire(fresh)) {
			t.Fatalf("%s: expected identical production wire after rebinding roots and epochs", phase)
		}
	}
}

func (r *keyResetReplay) commitCodexIdentityOnly() {
	r.t.Helper()
	bin := r.t.TempDir()
	r.t.Setenv("PATH", bin)
	// Exercise the real account/read adapter and writer. The fake app-server
	// answers only initialize and account/read, so the usage side stays untouched.
	path := filepath.Join(bin, "codex")
	script := `#!/bin/sh
IFS= read -r line || exit 1
case "$line" in *'"method":"initialize"'*) ;; *) exit 1;; esac
echo '{"id":1,"result":{}}'
IFS= read -r line || exit 1
case "$line" in *'"method":"initialized"'*) ;; *) exit 1;; esac
IFS= read -r line || exit 1
case "$line" in *'"method":"account/read"'*'"refreshToken":false'*) ;; *) exit 1;; esac
echo '{"id":3,"result":{"requiresOpenaiAuth":true,"account":{"type":"chatgpt","email":"successor-codex@example.test"},"workspaceRouting":{"chatgptAccountId":"fixture-other-codex"}}}'
if IFS= read -r line; then exit 1; fi
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		r.t.Fatal(err)
	}
	ctx := r.t.Context()
	r.now, r.mono = r.now.Add(time.Minute), r.mono+int64(time.Minute)
	result := quota.ProbeCodexCycle(ctx, r.now, true, false)
	if result.Identity == nil || result.Identity.State != quota.IdentityIdentified || result.Usage != nil || result.Failure != nil {
		r.t.Fatal("Codex identity-only adapter did not produce the expected side")
	}
	lock, err := store.AcquireQuotaRefreshLock(ctx, r.core.Root(), 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer lock.Release()
	q := r.core.Store()
	cycle, err := q.BeginRefreshCycle(ctx, lock, r.now)
	if err != nil {
		r.t.Fatal(err)
	}
	if outcome, err := q.CommitCodexCycle(ctx, cycle, result, time.Time{}, time.Time{}); err != nil || outcome != quota.WriteCommitted {
		r.t.Fatalf("Codex identity commit: %v, %v", outcome, err)
	}
}

type keyResetReplay struct {
	t        *testing.T
	core     *quota.RefreshCore
	settings quota.Settings
	service  Service
	probe    *replayAntigravityProbe
	now      time.Time
	mono     int64
}

func newKeyResetReplay(t *testing.T) *keyResetReplay {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	core, err := quota.OpenRefreshCore(t.Context(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	r := &keyResetReplay{t: t, core: core, settings: quota.DefaultSettings(),
		now: time.Date(2026, 10, 12, 11, 50, 0, 0, time.UTC), mono: int64(time.Hour),
		probe: &replayAntigravityProbe{reading: quota.AntigravityQuotaReading{
			Email: "fixture-agy@example.test", PlanTier: "Google AI Ultra",
			Windows: []quota.Observation{{WindowKey: "agy:fixture", UsedPercent: 38, UsedPercentKnown: true, WindowMinutesReason: quota.ReasonNotReported}},
		}}}
	r.service = Service{Home: home, StateRoot: core.Root(), Now: func() time.Time { return r.now },
		QuotaBootStamp:      func() *quota.BootStamp { return &quota.BootStamp{Boot: "key-reset-fixture", Mono: r.mono} },
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return r.probe, nil },
		QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
			return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
		},
		QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			return quota.ClaudeProseResult{Windows: []quota.Observation{
				{WindowKey: quota.ClaudeWindowSevenDay, UsedPercent: 27, WindowMinutes: 10080},
			}}, nil
		},
		QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
			return quota.CodexResult{AccountID: "fixture-codex", Windows: []quota.Observation{
				{WindowKey: "codex:fixture", UsedPercent: 26, WindowMinutes: 300},
			}}, nil
		},
	}
	r.settings.ProbeEnabled = true
	r.settings.ProbeClients = []quota.Client{quota.ClientAntigravity, quota.ClientClaude, quota.ClientCodex}
	recordOfficial(t, core.Core(), "claude", "codex")
	if err := quota.SaveSettings(t.Context(), core.Core(), r.settings); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	r.route(`{}`)
	claude := filepath.Join(home, ".claude.json")
	r.refresh(quota.TriggerManual, 1)
	config := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"fixture","emailAddress":"fixture-claude@example.test","organizationUuid":"fixture-org"},"cachedUsageUtilization":{"accountUuid":"fixture","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":46}}}}`, r.now.Add(time.Second).UnixMilli())
	r.write(claude, config)
	r.refresh(quota.TriggerLocalOnly, 0)
	return r
}

func (r *keyResetReplay) write(path, value string) {
	r.t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *keyResetReplay) remove(path string) {
	r.t.Helper()
	if err := os.Remove(path); err != nil {
		r.t.Fatal(err)
	}
}

func (r *keyResetReplay) rename(from, to string) {
	r.t.Helper()
	if err := os.Rename(from, to); err != nil {
		r.t.Fatal(err)
	}
}

func (r *keyResetReplay) key(client string) string {
	name := "quota-identity.key"
	if client == "antigravity" {
		name = "quota-identity-antigravity.key"
	}
	return filepath.Join(r.core.Root(), name)
}

func (r *keyResetReplay) copyKey(from, to string) {
	r.t.Helper()
	key, err := os.ReadFile(from)
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(to, string(key))
}

func (r *keyResetReplay) route(raw string) {
	r.t.Helper()
	r.write(filepath.Join(r.service.Home, ".gemini", "antigravity-cli", "settings.json"), raw)
}

func (r *keyResetReplay) refresh(trigger quota.Trigger, calls int) {
	r.t.Helper()
	r.now, r.mono = r.now.Add(time.Minute), r.mono+int64(time.Minute)
	r.probe.calls = 0
	lock, err := store.AcquireQuotaRefreshLock(r.t.Context(), r.core.Root(), 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer lock.Release()
	ctx, cancel := context.WithTimeout(r.t.Context(), quota.RefreshTimeout)
	defer cancel()
	if _, _, _, err := r.service.RefreshQuotaCycle(ctx, r.core, lock, r.service.Home, trigger, r.settings, time.Hour); err != nil || r.probe.calls != calls {
		r.t.Fatalf("Antigravity calls=%d, want %d: %v", r.probe.calls, calls, err)
	}
}

func (r *keyResetReplay) read() SubscriptionSnapshot {
	r.t.Helper()
	r.mono += int64(time.Second)
	root, err := quota.OpenReadRoot(r.core.Root())
	if err != nil {
		r.t.Fatal(err)
	}
	defer root.Close()
	core, err := store.OpenReadOnly(r.t.Context(), r.core.Root())
	if err != nil {
		r.t.Fatal(err)
	}
	defer core.Close()
	view, err := r.service.DesktopSubscription(r.t.Context(), root, core, "key-reset-fixture")
	if err != nil || view.Presentation == nil || view.Presentation.Root == nil || view.Presentation.Transaction == nil {
		r.t.Fatalf("unverified desktop projection: %v", err)
	}
	return view
}

func (r *keyResetReplay) card(frame SubscriptionSnapshot, client string) SubscriptionClient {
	r.t.Helper()
	return subscriptionFor(r.t, delivered(r.t, frame), client)
}

func (r *keyResetReplay) assertReset(frame SubscriptionSnapshot, generation quota.Generation, client string) {
	r.t.Helper()
	card := r.card(frame, client)
	if card.Delivery == nil || card.Delivery.Generation != generation || card.Delivery.Kind != DeliveryWithdrawal ||
		!card.Delivery.Permanent || !reasonIs(card.Delivery.Reason, quota.Reason(quota.InvalidatedIdentityKeyReset)) ||
		card.Identity != nil || card.PlanDisplay != nil || card.CreditsReported != nil || card.AttributionConfirmed ||
		card.QuotaContext == nil || card.QuotaContext.Reason != string(quota.InvalidatedIdentityKeyReset) || len(card.Windows) != 0 {
		r.t.Fatalf("expected a key-reset withdrawal for %s generation %d: %+v", client, generation, card)
	}
}

func (r *keyResetReplay) assertReadTimeReset(frame SubscriptionSnapshot, generation quota.Generation) {
	r.t.Helper()
	r.assertReset(frame, generation, "antigravity")
	if frame.Presentation.Projection != nil {
		r.t.Fatal("read-time reset was not delivered without a projection key")
	}
}

func (r *keyResetReplay) assertCommittedKeyReset(frame SubscriptionSnapshot, generation quota.Generation) {
	r.t.Helper()
	r.assertReset(frame, generation, "antigravity")
	projection, tx := frame.Presentation.Projection, frame.Presentation.Transaction
	if projection == nil || tx.Boot == nil || tx.Mono == nil ||
		projection.CoreEpoch != tx.CoreEpoch || projection.Revision != tx.Revision ||
		projection.Boot != *tx.Boot || projection.Mono != *tx.Mono {
		r.t.Fatal("expected a committed reset with a projection bound to its transaction")
	}
}

func assertKeyResetRead(t *testing.T, card, warm SubscriptionClient, incomparable bool) {
	t.Helper()
	if card.Delivery.Kind != DeliverySnapshot || card.Delivery.Permanent || len(card.Windows) != 1 ||
		card.Identity != nil || card.AttributionConfirmed || card.Windows[0].Display.Attributed ||
		*card.Windows[0].UsedPercent != *warm.Windows[0].UsedPercent || *card.ObservedAt != *warm.ObservedAt ||
		reasonIs(card.Delivery.Comparison, quota.Reason(quota.AccountIncomparable)) != incomparable {
		t.Fatalf("expected the old reading without account attribution: %+v", card)
	}
}

func compareKeyResetFixture(t *testing.T, frames map[string]SubscriptionSnapshot) {
	t.Helper()
	path := filepath.Join("..", "..", "desktop", "fixtures", "v1", "quota-key-reset.json")
	data, err := json.MarshalIndent(frames, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("AGENTDECK_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Root instance and epoch are issued by the real filesystem and database.
	// Normalize only their labels while comparing every other producer field.
	normalize := func(data []byte) map[string]any {
		t.Helper()
		var frames map[string]any
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&frames); err != nil {
			t.Fatal(err)
		}
		for _, section := range frames {
			p := section.(map[string]any)["presentation"].(map[string]any)
			delete(p, "root")
			for _, key := range []string{"transaction", "projection"} {
				if version, ok := p[key].(map[string]any); ok {
					delete(version, "core_epoch")
				}
			}
		}
		return frames
	}
	if !reflect.DeepEqual(normalize(data), normalize(want)) {
		t.Fatal("quota-key-reset.json is stale")
	}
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
