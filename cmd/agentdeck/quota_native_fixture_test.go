//go:build quotaacceptance && !pricingacceptance && !agentdeck_release

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
)

func TestQuotaNativeFixtureTimeline(t *testing.T) {
	for _, item := range []struct {
		scenario, index, action string
		minutes                 int
	}{{"codex", "1", "codex-identity", 5}, {"codex", "2", "codex-usage", 10},
		{"i1", "11", "observe", 60}, {"i2", "4", "agy-partial", 15}} {
		step, err := loadQuotaNativeStep(item.scenario, item.index)
		want := time.Date(2026, 10, 12, 10, 35, 0, 0, time.UTC).Add(time.Duration(item.minutes) * time.Minute)
		if err != nil || step.action != item.action || !step.at.Equal(want) {
			t.Fatalf("%s/%s = %+v, %v", item.scenario, item.index, step, err)
		}
	}
	if _, err := loadQuotaNativeStep("i1", "1 unwanted"); err == nil {
		t.Fatal("ambiguous step accepted")
	}
}

func TestQuotaNativeFixtureBinding(t *testing.T) {
	run := "abcdef123456"
	parent, err := os.MkdirTemp("/private/tmp", "quota-native-binding-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(parent)
	// Test the binding primitive independently of the system temp prefix.
	home := filepath.Join(parent, "home")
	state := filepath.Join(home, ".agentdeck-dev")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	identity := func(path string) quotaNativeFileID {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		return quotaNativeFileID{Device: uint64(st.Dev), Inode: uint64(st.Ino)}
	}
	binding := quotaNativeBinding{Run: run, Home: identity(home), State: identity(state)}
	raw, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "quota-native-binding.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var got quotaNativeBinding
	if err := readQuotaNativeJSON(path, &got); err != nil || got != binding || !quotaNativeDirectory(state, got.State) {
		t.Fatalf("registered binding rejected: %+v %v", got, err)
	}
	other := state + ".other"
	if err := os.Rename(state, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, state); err != nil {
		t.Fatal(err)
	}
	if quotaNativeDirectory(state, binding.State) {
		t.Fatal("linked registered directory accepted")
	}
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if quotaNativeDirectory(state, binding.State) {
		t.Fatal("replacement registered directory accepted")
	}
}

func quotaNativeProducerHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	physical, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	home = physical
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	for _, dir := range []string{".agentdeck-dev", ".gemini/antigravity-cli", "bin"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{
		".gemini/antigravity-cli/settings.json": []byte("{}"),
		"codex-mode.json":                       []byte("{\"action\":\"all\"}\n"),
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(home, file), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	reply, err := os.ReadFile("../../scripts/quota-fixture-codex.sh")
	if err != nil {
		t.Fatal(err)
	}
	// The test uses a temporary HOME beside the normal fixture prefix.
	reply = bytes.Replace(reply, []byte("$HOME == /private/tmp/agentdeck-menubar-acceptance.*/home"), []byte("$HOME == \""+home+"\""), 1)
	if err := os.WriteFile(filepath.Join(home, "bin", "codex"), reply, 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestQuotaNativeFixtureProducer(t *testing.T) {
	home := quotaNativeProducerHome(t)
	read := func(scenario, index string) desktop.SubscriptionSnapshot {
		t.Helper()
		step, err := loadQuotaNativeStep(scenario, index)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := writeQuotaNativeStep(t.Context(), home, step, &output); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Projection desktop.SubscriptionSnapshot `json:"production_projection"`
		}
		if err := json.Unmarshal(output.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		projection := result.Projection.Presentation
		if projection == nil || projection.Transaction == nil || projection.Root == nil {
			t.Fatalf("expected a verified production transaction: %+v", projection)
		}
		return result.Projection
	}
	counts := func(view desktop.SubscriptionSnapshot) map[string]int {
		out := map[string]int{}
		for _, client := range view.Presentation.Clients {
			out[client.Client] = len(client.Windows)
		}
		return out
	}
	warm := read("key-reset", "0")
	if got := counts(warm); got["codex"] != 2 || got["claude"] < 1 || got["antigravity"] != 4 {
		t.Fatalf("production writer window counts = %v", got)
	}
	for _, client := range warm.Presentation.Clients {
		for _, window := range client.Windows {
			if client.Client == "claude" && window.Key == "five_hour" &&
				(window.ResetsAt == nil || *window.ResetsAt != "2026-10-12T10:40:00Z") {
				t.Fatalf("Claude reset was not projected from the fixture's source: %+v", window)
			}
		}
	}
	reset := read("key-reset", "1")
	if got := counts(reset); got["antigravity"] != 0 || got["codex"] != 2 || got["claude"] < 1 {
		t.Fatalf("production key change did not withdraw Antigravity alone: %v", got)
	}
}

func TestQuotaNativeFixtureTransitions(t *testing.T) {
	read := func(t *testing.T, home, scenario, index string) struct {
		Projection desktop.SubscriptionSnapshot `json:"production_projection"`
		Calls      map[string]int               `json:"simulated_calls"`
	} {
		t.Helper()
		step, err := loadQuotaNativeStep(scenario, index)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := writeQuotaNativeStep(t.Context(), home, step, &output); err != nil {
			t.Fatalf("%s/%s: %v", scenario, step.name, err)
		}
		var result struct {
			Projection desktop.SubscriptionSnapshot `json:"production_projection"`
			Calls      map[string]int               `json:"simulated_calls"`
		}
		if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.Projection.Presentation == nil {
			t.Fatalf("missing verified production projection: %v", err)
		}
		return result
	}
	windows := func(t *testing.T, projection desktop.SubscriptionSnapshot, client string) desktop.SubscriptionClient {
		t.Helper()
		for _, record := range projection.Presentation.Clients {
			if record.Client == client {
				return record
			}
		}
		t.Fatalf("no record for %s", client)
		return desktop.SubscriptionClient{}
	}
	t.Run("cadence", func(t *testing.T) {
		home := quotaNativeProducerHome(t)
		for i := range 15 {
			result := read(t, home, "i1", fmt.Sprint(i))
			if i == 12 {
				claude := windows(t, result.Projection, "claude")
				if len(claude.Windows) != 2 || claude.Windows[1].Display == nil || !claude.Windows[1].Display.Expired {
					t.Fatalf("the missed cycle did not exceed the retained plan: %+v", claude)
				}
			}
			if (i >= 2 && i <= 7 || i == 9 || i == 10) && result.Calls["claude.usage"] != 1 {
				t.Fatalf("repeat %d did not use the production scheduler: %v", i, result.Calls)
			}
			expected, observe := map[int]int64{8: 2400, 11: 3600}[i]
			if !observe {
				continue
			}
			claude := windows(t, result.Projection, "claude")
			if len(claude.Windows) != 2 {
				t.Fatalf("cadence lost its figure: %+v", claude)
			}
			for _, window := range claude.Windows {
				if window.Display == nil || window.Display.EffectiveIntervalSeconds == nil ||
					*window.Display.EffectiveIntervalSeconds != expected {
					t.Fatalf("step %d expected %ds from production, got %+v", i, expected, window.Display)
				}
			}
		}
	})
	t.Run("reset replans the healthy weekly window", func(t *testing.T) {
		home := quotaNativeProducerHome(t)
		for i := range 19 {
			result := read(t, home, "healthy-cadence", fmt.Sprint(i))
			if want, configured := map[int]int64{1: 300, 12: 900, 13: 1800, 16: 3600}[i]; configured {
				client := windows(t, result.Projection, "claude")
				if len(client.Windows) != 2 || client.Windows[1].Display == nil ||
					client.Windows[1].Display.EffectiveIntervalSeconds == nil ||
					*client.Windows[1].Display.EffectiveIntervalSeconds != want {
					facts, _ := json.Marshal(client.Windows)
					t.Fatalf("step %d did not publish a %ds plan: %s", i, want, facts)
				}
			}
			if i == 17 || i == 18 {
				week := windows(t, result.Projection, "claude").Windows[1].Display
				if week == nil || week.ExpectedUpdateAt == nil || *week.ExpectedUpdateAt != "2026-10-12T12:08:00Z" ||
					week.Expired != (i == 18) {
					t.Fatalf("idle plan did not expire at D+E, step %d: %+v", i, week)
				}
			}
			if i != 10 && i != 11 {
				continue
			}
			claude := windows(t, result.Projection, "claude")
			if len(claude.Windows) != 2 {
				t.Fatalf("reset removed a window: %+v", claude)
			}
			for _, w := range claude.Windows {
				if w.Display == nil {
					t.Fatalf("window lacks production plan: %+v", w)
				}
				if w.Key == "five_hour" && !w.Display.PreviousPeriod {
					t.Fatal("reset did not rotate the short window to prior period")
				}
				if w.Key == "seven_day" && (w.Display.ExpectedUpdateAt == nil ||
					*w.Display.ExpectedUpdateAt != "2026-10-12T10:40:00Z" || w.Display.Expired != (i == 11)) {
					facts, _ := json.Marshal(w.Display)
					t.Fatalf("weekly expiry was not governed by the reset-replanned D+E at step %d: %s", i, facts)
				}
			}
		}
	})
	t.Run("stopped mixed cycles", func(t *testing.T) {
		home := quotaNativeProducerHome(t)
		read(t, home, "stopped", "0")
		for _, index := range []string{"8", "9"} {
			mixed := windows(t, read(t, home, "stopped", index).Projection, "claude")
			got := make(map[float64]bool)
			for _, window := range mixed.Windows {
				if window.UsedPercent == nil || window.Display == nil {
					t.Fatalf("missing stopped window: %+v", window)
				}
				got[*window.UsedPercent] = window.Display.PreviousPeriod
			}
			if value, ok := got[57]; !ok || value || !got[82] {
				t.Fatalf("step %s wanted 82 prior and 57 current, got %v", index, got)
			}
		}
	})
	t.Run("anonymous usage and named StatusLine", func(t *testing.T) {
		home := quotaNativeProducerHome(t)
		read(t, home, "i2", "0")
		anonymous := read(t, home, "i2", "1")
		agy := windows(t, anonymous.Projection, "antigravity")
		if agy.AttributionConfirmed || len(agy.Windows) != 4 || anonymous.Calls["agy.usage"] != 1 {
			t.Fatalf("unexpected anonymous usage: %+v, %v", agy, anonymous.Calls)
		}
		named := read(t, home, "i2", "2")
		agy = windows(t, named.Projection, "antigravity")
		if !agy.AttributionConfirmed || len(agy.Windows) != 4 || named.Calls["agy.statusline"] != 2 ||
			named.Calls["agy.usage"] != 0 {
			t.Fatalf("expected distinct named StatusLine capture: %+v, %v", agy, named.Calls)
		}
	})
}

func TestQuotaNativeFixtureRejectsSQLiteAliases(t *testing.T) {
	for _, name := range []string{"agentdeck.sqlite3", "agentdeck.sqlite3-wal", "agentdeck.sqlite3-shm", "agentdeck.sqlite3-journal"} {
		for _, link := range []struct {
			name   string
			create func(string, string) error
		}{{"symlink", os.Symlink}, {"hardlink", os.Link}} {
			t.Run(name+"/"+link.name, func(t *testing.T) {
				parent, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				state := filepath.Join(parent, ".agentdeck-dev")
				if err := os.Mkdir(state, 0700); err != nil {
					t.Fatal(err)
				}
				sentinel := filepath.Join(parent, "sentinel")
				if err := os.WriteFile(sentinel, []byte("fixture sentinel"), 0640); err != nil {
					t.Fatal(err)
				}
				initial, err := os.Stat(sentinel)
				if err != nil {
					t.Fatal(err)
				}
				if err := link.create(sentinel, filepath.Join(state, name)); err != nil {
					t.Fatal(err)
				}
				if err := writeQuotaNativeStep(t.Context(), parent, quotaNativeStep{}, &bytes.Buffer{}); err == nil ||
					!strings.Contains(err.Error(), "unsafe SQLite fixture leaf "+name) {
					t.Fatalf("unexpected admission: %v", err)
				}
				info, err := os.Stat(sentinel)
				if err != nil || info.Mode() != initial.Mode() {
					t.Fatalf("sentinel permission changed: %v, %v", info, err)
				}
				data, err := os.ReadFile(sentinel)
				if err != nil || string(data) != "fixture sentinel" {
					t.Fatalf("sentinel data changed: %q, %v", data, err)
				}
			})
		}
	}
}

func TestQuotaNativeFixtureComparisonHold(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "home")
	for _, dir := range []string{home, filepath.Join(parent, "events")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	control := filepath.Join(home, "host-request.json")
	if err := os.WriteFile(control, []byte(`{"version":1,"step":4,"action":"observe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := quotaNativeHoldComparison(ctx, home, "live-read"); err != nil {
		t.Fatalf("ordinary comparison unexpectedly stalled: %v", err)
	}
	if err := os.WriteFile(control, []byte(`{"version":1,"step":4,"action":"comparison-timeout"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := quotaNativeHoldComparison(ctx, home, "bounded-read"); !errors.Is(err, context.Canceled) {
		t.Fatalf("delayed comparison did not honor cancellation: %v", err)
	}
	path := filepath.Join(parent, "events", fmt.Sprintf("source-comparison-4-%d.json", os.Getpid()))
	var event map[string]any
	if err := readQuotaNativeJSON(path, &event); err != nil || event["comparison_helper_blocked"] != "bounded-read" {
		t.Fatalf("missing delayed helper identity: %v, %v", event, err)
	}
}

func TestQuotaNativeFixtureColdPublicationInputs(t *testing.T) {
	for _, scene := range []struct {
		name, client string
		first        int
	}{
		{"i1", "claude", 1},
		{"i2", "antigravity", 1},
		{"codex", "codex", 0},
	} {
		t.Run(scene.name, func(t *testing.T) {
			home := quotaNativeProducerHome(t)
			if _, err := os.Stat(filepath.Join(home, ".agentdeck-dev", "agentdeck.sqlite3")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected an empty application state: %v", err)
			}
			for index := 0; index <= scene.first; index++ {
				step, err := loadQuotaNativeStep(scene.name, fmt.Sprint(index))
				if err != nil {
					t.Fatal(err)
				}
				var output bytes.Buffer
				if err := writeQuotaNativeStep(t.Context(), home, step, &output); err != nil {
					t.Fatal(err)
				}
				var record struct {
					Projection desktop.SubscriptionSnapshot `json:"production_projection"`
				}
				if err := json.Unmarshal(output.Bytes(), &record); err != nil {
					t.Fatal(err)
				}
				actual := record.Projection.Presentation
				if actual == nil || actual.Transaction == nil || actual.Root == nil {
					t.Fatal("expected a real desktop transaction from the seed")
				}
				observation := 0
				for _, client := range actual.Clients {
					if client.Client == scene.client {
						observation = len(client.Windows)
					}
				}
				if (index == scene.first) != (observation > 0) {
					t.Fatalf("%s/%s: unexpected cold or initial window count %d", scene.name, step.name, observation)
				}
			}
		})
	}
}

func TestQuotaNativeFixtureCodexEmptySuccessClearsFailure(t *testing.T) {
	home := quotaNativeProducerHome(t)
	// No current Codex draft exists in the new run. Old Widget bytes are
	// imported separately and are never written by this seed.
	for index, action := range []string{"codex-fail", "codex-empty"} {
		step, err := loadQuotaNativeStep("upgrade", fmt.Sprint(5+index))
		if err != nil || step.action != action {
			t.Fatalf("upgrade step %d = %+v, %v", index, step, err)
		}
		if err := os.WriteFile(filepath.Join(home, "codex-mode.json"), []byte(action+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := writeQuotaNativeStep(t.Context(), home, step, &output); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Projection desktop.SubscriptionSnapshot `json:"production_projection"`
			Calls      map[string]int               `json:"simulated_calls"`
		}
		if err := json.Unmarshal(output.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		view := result.Projection.Presentation
		if view == nil || view.Root == nil || view.Transaction == nil || result.Calls["codex.usage"] != 1 {
			t.Fatalf("%s did not complete the real producer cycle: %s", action, &output)
		}
		found := false
		for _, client := range view.Clients {
			if client.Client != "codex" {
				continue
			}
			found = true
			if len(client.Windows) != 0 || (client.Failure != nil) != (index == 0) {
				t.Fatalf("%s: expected zero windows and failure=%t, got %+v", action, index == 0, client)
			}
		}
		if !found {
			t.Fatal("Codex was absent from the production projection")
		}
	}
}

func TestQuotaNativeFixtureSectionRouteProjection(t *testing.T) {
	home := quotaNativeProducerHome(t)
	var baseline map[string]desktop.SubscriptionClient
	for _, index := range []int{0, 2, 3, 5, 6, 7, 8, 9} {
		step, err := loadQuotaNativeStep("section-unavailable", fmt.Sprint(index))
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := writeQuotaNativeStep(t.Context(), home, step, &output); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		var result struct {
			Projection desktop.SubscriptionSnapshot `json:"production_projection"`
		}
		if err := json.Unmarshal(output.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		view := result.Projection.Presentation
		if view == nil || view.Root == nil || view.Available == (index == 2 || index == 3) {
			t.Fatalf("%s: unexpected availability or root: %+v", step.name, view)
		}
		clients := make(map[string]desktop.SubscriptionClient)
		for _, client := range view.Clients {
			clients[client.Client] = client
		}
		if index == 6 {
			baseline = clients
		}
		if index < 7 {
			continue
		}
		for _, peer := range []string{"claude", "codex"} {
			expected, actual := baseline[peer].Windows, clients[peer].Windows
			if len(expected) == 0 || len(actual) != len(expected) {
				t.Fatalf("%s lost unrelated %s windows: %d", step.name, peer, len(actual))
			}
			for n, window := range actual {
				if window.Key != expected[n].Key || !reflect.DeepEqual(window.ObservedAt, expected[n].ObservedAt) ||
					!reflect.DeepEqual(window.UsedPercent, expected[n].UsedPercent) {
					t.Fatalf("%s changed unrelated %s observation: %+v", step.name, peer, window)
				}
			}
		}
		agy := clients["antigravity"]
		if agy.AttributionConfirmed || agy.Identity != nil && agy.Identity.EmailMasked != nil {
			t.Fatalf("%s showed unverified identity: %+v", step.name, agy.Identity)
		}
		switch step.action {
		case "unknown-route":
			if !agy.Applicable || agy.ApplicableReason == nil || *agy.ApplicableReason != "route_unknown" ||
				agy.QuotaContext != nil || len(agy.Windows) != 4 {
				t.Fatalf("unknown AGY route: %+v", agy)
			}
		case "third-party":
			if agy.Applicable || agy.ApplicableReason == nil || *agy.ApplicableReason != "non_subscription" ||
				agy.QuotaContext == nil || agy.QuotaContext.Reason != "non_subscription" || len(agy.Windows) != 0 {
				t.Fatalf("third-party AGY route: %+v", agy)
			}
		case "official-route":
			if !agy.Applicable || agy.ApplicableReason != nil || agy.QuotaContext != nil || len(agy.Windows) != 4 {
				t.Fatalf("official AGY route: %+v", agy)
			}
		}
	}
}
