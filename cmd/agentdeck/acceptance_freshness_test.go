//go:build pricingacceptance

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func newPricingAcceptanceTestHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("/private/tmp", filepath.Base(acceptanceHomePrefix))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	return home
}

func TestPricingAcceptanceHomeBoundaries(t *testing.T) {
	home := newPricingAcceptanceTestHome(t)
	outside := t.TempDir()
	link := filepath.Join(home, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(home, "public")
	if err := os.Mkdir(public, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(public, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", outside, link, public, home + "/../" + filepath.Base(home), home + "/"} {
		t.Setenv("HOME", path)
		if root, err := openAcceptanceHome(); err == nil {
			root.Close()
			t.Fatalf("accepted unsafe HOME %q", path)
		}
	}
	t.Setenv("HOME", home)
	root, err := openAcceptanceHome()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	if !privateAcceptanceHome(info, uid) || privateAcceptanceHome(info, uid+1) {
		t.Fatal("private HOME ownership check accepted the wrong owner")
	}
	if err := os.WriteFile(filepath.Join(outside, "synthetic.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readAcceptanceFile(root, "escape/synthetic.json", 4096); err == nil {
		t.Fatal("acceptance file read escaped through a directory symlink")
	}
}

func TestPricingAcceptanceClockValidation(t *testing.T) {
	newPricingAcceptanceTestHome(t)
	root, err := openAcceptanceHome()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if clock, _, err := readAcceptanceClock(root); clock != nil || err != nil {
		t.Fatalf("absent clock = %+v, %v", clock, err)
	}
	if err := root.Mkdir(acceptanceDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{
		`{`, `{"schema_version":2,"now":"2027-01-07T12:00:00Z"}`, `{"schema_version":1}`,
		`{"schema_version":1,"now":"incorrect"}`, `{"schema_version":1,"now":"2027-01-07T12:00:00Z","time_zone":"Mars/Olympus"}`,
	} {
		if err := root.WriteFile(acceptanceClockPath, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readAcceptanceClock(root); err == nil {
			t.Fatalf("accepted invalid clock %s", payload)
		}
	}
	instant := time.Date(2027, 1, 7, 12, 0, 0, 123, time.UTC)
	zone := "UTC"
	if err := writeAcceptanceClock(root, acceptanceClock{SchemaVersion: 1, Now: instant, TimeZone: &zone}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := execute([]string{"acceptance", "set-clock", "--at", "2027-01-08T12:02:00Z"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "CLOCK 2027-01-08T12:02:00Z\n" {
		t.Fatalf("set-clock exit %d, stdout %q, stderr %q", code, &stdout, &stderr)
	}
	clock, location, err := readAcceptanceClock(root)
	if err != nil || clock.Now.Format(time.RFC3339Nano) != "2027-01-08T12:02:00Z" || location != time.UTC {
		t.Fatalf("clock after set-clock = %+v, %v, %v", clock, location, err)
	}
}

func priceAcceptanceCLI(t *testing.T, exit int, args ...string) map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := execute(append([]string{"--format", "json"}, args...), strings.NewReader(""), &stdout, &stderr); code != exit {
		t.Fatalf("%v exit = %d, want %d\nstdout: %s\nstderr: %s", args, code, exit, &stdout, &stderr)
	}
	if stdout.Len() == 0 {
		return nil
	}
	var envelope struct{ Data map[string]any }
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("%v JSON: %v\n%s", args, err, &stdout)
	}
	return envelope.Data
}

func prohibitAcceptanceNetwork(t *testing.T) {
	t.Helper()
	factory, transport, resolver := usage.PriceHTTPClient, http.DefaultTransport, platform.CurrentInstallationResolver()
	platform.SetInstallationResolver(acceptanceInstallation(os.Getenv("HOME")))
	usage.PriceHTTPClient = func() *http.Client {
		t.Error("acceptance called the regular price client factory")
		return &http.Client{}
	}
	http.DefaultTransport = freshnessTransport(func(request *http.Request) (*http.Response, error) {
		t.Error("acceptance used the default HTTP transport")
		return nil, fmt.Errorf("unexpected network request to %s", request.URL.Host)
	})
	t.Cleanup(func() {
		usage.PriceHTTPClient, http.DefaultTransport = factory, transport
		platform.SetInstallationResolver(resolver)
	})
}

func TestPricingAcceptanceUpdatesThroughRealService(t *testing.T) {
	home := newPricingAcceptanceTestHome(t)
	prohibitAcceptanceNetwork(t)
	seed := priceAcceptanceCLI(t, 0, "acceptance", "seed-freshness", "--scenario", "29-day")
	if seed["requests"] != float64(1) || seed["expected_amount_usd"] != "0.040000" {
		t.Fatalf("seed result = %+v", seed)
	}
	before, countBefore, firstBefore := acceptanceCatalogState(t, home)
	response := seed["catalog_path"].(string)
	for _, attempt := range []struct {
		at, respond, outcome, errorClass string
		exit, requests                   int
	}{
		{"2027-01-07T12:00:00Z", response, "succeeded", "", 0, 1},
		{"2027-01-07T12:01:00Z", httpNotFound, "failed", "http_status", 1, 1},
		{"2027-01-07T12:02:00Z", networkFail, "failed", "network", 1, 3},
	} {
		priceAcceptanceCLI(t, 0, "acceptance", "set-clock", "--at", attempt.at)
		updated := priceAcceptanceCLI(t, attempt.exit, "acceptance", "price-update", "--respond", attempt.respond)
		if updated["requests"] != float64(attempt.requests) || updated["updated"] != (attempt.exit == 0) {
			t.Fatalf("%s response = %+v", attempt.respond, updated)
		}
		revision, count, first := acceptanceCatalogState(t, home)
		if revision <= before || count != countBefore || first != firstBefore {
			t.Fatalf("%s revision/catalogs/first seen = %d/%d/%s, before %d/%d/%s", attempt.respond, revision, count, first, before, countBefore, firstBefore)
		}
		before = revision
		status := priceAcceptanceCLI(t, 0, "price", "status")
		freshness := status["freshness"].(map[string]any)
		last := freshness["last_update"].(map[string]any)
		if freshness["confirmed_online_at"] != "2027-01-07T12:00:00Z" || last["at"] != attempt.at || last["outcome"] != attempt.outcome ||
			(attempt.errorClass != "" && last["error_class"] != attempt.errorClass) {
			t.Fatalf("%s freshness = %+v", attempt.respond, freshness)
		}
	}
}

func acceptanceCatalogState(t *testing.T, home string) (revision, count int64, firstSeen string) {
	t.Helper()
	database, err := store.Open(t.Context(), filepath.Join(home, ".agentdeck-dev"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.DB.QueryRowContext(t.Context(), `SELECT revision FROM serving_generation WHERE singleton=1`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	if err := database.DB.QueryRowContext(t.Context(), `SELECT count(*),min(effective_from) FROM price_catalogs WHERE source_kind='models_dev'`).Scan(&count, &firstSeen); err != nil {
		t.Fatal(err)
	}
	return revision, count, firstSeen
}

func TestPricingAcceptanceDamageTargetsOneFixtureRow(t *testing.T) {
	for _, scenario := range []string{"time-missing", "time-missing-failed", freshnessHistoryDamage, freshnessModelDamage} {
		t.Run(scenario, func(t *testing.T) {
			home := newPricingAcceptanceTestHome(t)
			prohibitAcceptanceNetwork(t)
			priceAcceptanceCLI(t, 0, "acceptance", "seed-freshness", "--scenario", scenario)
			before, _, _ := acceptanceCatalogState(t, home)
			damage := freshnessScenarios[scenario].damage
			priceAcceptanceCLI(t, 2, "acceptance", "seed-freshness", "--scenario", scenario, "--damage", "all")
			priceAcceptanceCLI(t, 0, "acceptance", "seed-freshness", "--scenario", scenario, "--damage", damage)
			after, _, _ := acceptanceCatalogState(t, home)
			if after != before+1 {
				t.Fatalf("damage advanced revision %d -> %d, want one row write", before, after)
			}
			priceAcceptanceCLI(t, 1, "price", "status")
			priceAcceptanceCLI(t, 1, "acceptance", "seed-freshness", "--scenario", scenario, "--damage", damage)
			retried, _, _ := acceptanceCatalogState(t, home)
			if retried != after {
				t.Fatalf("retry changed revision %d -> %d", after, retried)
			}
		})
	}
}
