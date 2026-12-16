package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestDoctorPriceFreshnessSpecimens(t *testing.T) {
	useUTCDisplayClock(t)
	isolatedPriceHealthHome(t)
	calls := refusePriceHealthNetwork(t)
	originalNow := commandNow
	t.Cleanup(func() { commandNow = originalNow })
	const (
		confirmed   = usage.FreshnessBasisOnlineConfirmation
		firstSeen   = usage.FreshnessBasisContentLowerBound
		stale       = "price_catalog_stale"
		unknown     = "price_catalog_age_unknown"
		future      = "price_catalog_time_in_future"
		missing     = "price_catalog_time_missing"
		failed      = "price_update_failed"
		failAt      = "2027-01-07T11:30:05Z"
		failText    = "The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged."
		lower       = "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least "
		missingText = "The price catalog has no usable recorded time, so its age cannot be computed."
	)
	for _, tc := range []struct {
		name, basisAt        string
		basis                usage.FreshnessBasis
		outcome, at          string
		status, code, reason string
		days                 int
		head, cause, failure string
	}{
		{"stale", "2026-11-30T14:26:17Z", confirmed, "none", "", "warning", stale, stale, 37, "warning (price_catalog_stale; count=37)",
			"The price catalog was last confirmed online 37 days ago, which is over 30 days.", ""},
		{"stale and failed", "2026-11-30T14:26:17Z", confirmed, "failed", failAt, "warning", stale, failed, 37, "warning (price_catalog_stale; count=37)",
			"The price catalog was last confirmed online 37 days ago, which is over 30 days.", failText},
		{"stale unconfirmed", "2026-11-20T07:00:00Z", firstSeen, "succeeded", "2027-01-07T08:00:00Z", "warning", stale, "price_catalog_unconfirmed", 48, "warning (price_catalog_stale; count=48)",
			lower + "48 days old, which is over 30 days.", ""},
		{"crossed", "2026-12-10T08:00:00Z", confirmed, "failed", "2027-01-06T09:00:00Z", "warning", stale, failed, 31, "warning (price_catalog_stale; count=31)",
			"The price catalog was last confirmed online 31 days ago, which is over 30 days.", "The last update failed on Jan 6, 09:00 UTC; the current catalog is unchanged."},
		{"current and failed", "2026-12-20T09:10:02Z", confirmed, "failed", failAt, "ok", "", failed, 18, "ok (count=18)",
			"The price catalog was last confirmed online 18 days ago, still within 30 days.", failText},
		{"unverified and failed", "2027-01-04T18:00:41Z", firstSeen, "failed", failAt, "ok", "", failed, 2, "ok (count=2)",
			lower + "2 days old, still within 30 days.", failText},
		{"missing", "", "", "none", "", "warning", unknown, missing, 0, "warning (price_catalog_age_unknown)", missingText, ""},
		{"future", "2027-02-01T00:00:00Z", confirmed, "succeeded", "2027-02-01T00:00:00Z", "warning", unknown, future, 0, "warning (price_catalog_age_unknown)",
			"The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed.", ""},
		{"current", "2027-01-07T11:00:00Z", confirmed, "succeeded", "2027-01-07T11:00:00Z", "ok", "", "", 0, "ok", "", ""},
		{"missing and failed across year", "", "", "failed", "2026-12-31T23:30:00Z", "warning", unknown, missing, 0, "warning (price_catalog_age_unknown)", missingText,
			"The last update failed on Dec 31, 2026, 23:30 UTC; the current catalog is unchanged."},
		{"future lower bound and failed", "2027-02-01T00:00:00Z", firstSeen, "failed", failAt, "warning", unknown, future, 0, "warning (price_catalog_age_unknown)",
			"The time this catalog was first seen on this Mac is later than this Mac's clock, so its age cannot be computed.", failText},
		{"failed without time", "2027-01-07T02:00:00Z", confirmed, "failed", "", "ok", "", failed, 0, "ok",
			"The price catalog was confirmed online within the last 24 hours, still within 30 days.", "The last update failed, and the record has no time for it; the current catalog is unchanged."},
		{"one day and failed", "2027-01-06T10:00:00Z", confirmed, "failed", failAt, "ok", "", failed, 1, "ok (count=1)",
			"The price catalog was last confirmed online 1 day ago, still within 30 days.", failText},
		{"superseded failure", "2026-12-20T09:10:02Z", confirmed, "failed", "2026-12-20T09:10:02Z", "ok", "", "", 18, "ok (count=18)", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := freshnessInstant(t, "2027-01-07T12:00:00Z")
			if tc.name == "crossed" {
				now = freshnessInstant(t, "2027-01-10T12:00:00Z")
			}
			commandNow = func() time.Time { return now }
			check := doctor.PriceFreshnessCheck(usage.PriceFreshnessInputs{
				BasisAt: freshnessInstant(t, tc.basisAt), AgeBasis: tc.basis,
				LastUpdateOutcome: tc.outcome, LastUpdateAt: freshnessInstant(t, tc.at),
			}, now)
			want := doctor.Check{Name: "price_freshness", Status: tc.status, Code: tc.code, Reason: tc.reason, Count: tc.days,
				BasisAt: tc.basisAt, AgeBasis: tc.basis, LastUpdateOutcome: tc.outcome, LastUpdateAt: tc.at}
			if tc.reason != "" {
				want.Resource, want.ActionKind, want.Recovery = "price_catalog", "update_prices", "agentdeck price update"
			}
			if check != want {
				t.Fatalf("check = %+v, want %+v", check, want)
			}
			wire, err := json.Marshal(check)
			if err != nil || bytes.Contains(wire, []byte(`"count":`)) != (tc.days != 0) {
				t.Fatalf("count presence in %s: %v", wire, err)
			}
			var stdout bytes.Buffer
			if err := renderDoctorText(&stdout, doctor.Report{Checks: []doctor.Check{check}}); err != nil {
				t.Fatal(err)
			}
			_, row, _ := strings.Cut(stdout.String(), "price_freshness: ")
			lines := []string{tc.head}
			if tc.cause != "" {
				lines = append(lines, "  reason: "+tc.reason, "  cause: "+tc.cause)
				if tc.failure != "" {
					lines = append(lines, "  failure: "+tc.failure)
				}
				var next string
				switch {
				case tc.status == "ok":
					next = "Run agentdeck price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds."
				case tc.reason == future && tc.failure != "":
					next = "Check the system clock, then run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds."
				case tc.reason == future:
					next = "Check the system clock, then run agentdeck price update to confirm the catalog again; this check clears after it succeeds."
				default:
					next = "Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds."
				}
				lines = append(lines, "  next: "+next, "  recovery: agentdeck price update",
					"  effect: Only that command contacts the network; doctor and the menu bar read local records only.")
			}
			if expected := strings.Join(lines, "\n") + "\n"; row != expected {
				t.Errorf("row:\n%s\nwant:\n%s", row, expected)
			}
			seed := newPriceSeed(t)
			seedDoctorSpecimen(seed, tc.name)
			report := priceHealthJSON[doctor.Report](t, seed, "doctor")
			i := slices.IndexFunc(report.Checks, func(row doctor.Check) bool { return row.Name == "price_freshness" })
			if want.Recovery != "" {
				root, err := filepath.EvalSymlinks(seed.state)
				if err != nil {
					t.Fatal(err)
				}
				want.Recovery = "agentdeck --state-dir '" + root + "' price update"
				for i, line := range lines {
					lines[i] = strings.ReplaceAll(line, "agentdeck price update", want.Recovery)
				}
			}
			if i < 0 || report.Checks[i] != want {
				t.Fatalf("doctor did not produce %+v from the isolated price records: %+v", want, report.Checks)
			}
			text, stderr, exit := executePriceHealth(t, seed, "", "doctor")
			if exit != 0 || stderr != "" || !bytes.Contains(text, []byte("price_freshness: "+strings.Join(lines, "\n")+"\n")) {
				t.Fatalf("doctor text exit=%d stderr=%q text=%s", exit, stderr, text)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("doctor specimens made %d HTTP calls", *calls)
	}
}

func TestDoctorAndPriceStatusExplainOnlineUpdateAfterFailedImport(t *testing.T) {
	useUTCDisplayClock(t)
	isolatedPriceHealthHome(t)
	seed := newPriceSeed(t)
	seed.at("2027-01-07T01:00:00Z").download("alpha")
	useCommandClock(t, "2027-01-07T12:00:00Z")
	importCalls := refuseNetwork(t)
	path := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, exit := seed.runPrice("", "update", "--file", path); exit == 0 {
		t.Fatal("invalid import succeeded")
	}
	calls := refusePriceHealthNetwork(t)
	status, stderr, exit := seed.runPriceStatus("")
	if exit != 0 || stderr != "" ||
		!strings.Contains(status, "file import (does not confirm) · invalid catalog · catalog unchanged") ||
		!strings.Contains(status, "Run `agentdeck price update` to download and confirm the current models.dev catalog.") {
		t.Fatalf("price status exit=%d stderr=%q: %s", exit, stderr, status)
	}
	text, stderr, exit := executePriceHealth(t, seed, "", "doctor")
	if exit != 0 || stderr != "" ||
		!bytes.Contains(text, []byte("price_update_failed")) ||
		!bytes.Contains(text, []byte("price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.")) {
		t.Fatalf("doctor exit=%d stderr=%q: %s", exit, stderr, text)
	}
	if *importCalls != 0 || *calls != 0 {
		t.Fatalf("file import and read-only commands made %d HTTP requests", *importCalls+*calls)
	}
}

func seedDoctorSpecimen(seed *priceSeed, name string) {
	seed.t.Helper()
	for _, existing := range []struct{ name, id string }{
		{"stale and failed", "update-failed"},
		{"stale unconfirmed", "file-reimported-stale"},
		{"current and failed", "current-failed"},
		{"unverified and failed", "lower-bound-then-failed"},
		{"future", "unknown"},
		{"current", "redownload-same"},
		{"future lower bound and failed", "future-first-seen-failed"},
		{"failed without time", "failed-no-time"},
	} {
		if existing.name == name {
			for _, specimen := range priceFreshnessSpecimens {
				if specimen.id == existing.id {
					specimen.seed(seed)
					return
				}
			}
			seed.t.Fatalf("missing price status specimen %s", existing.id)
		}
	}
	switch name {
	case "stale":
	case "crossed":
		seed.at("2026-12-10T08:00:00Z").download("alpha")
		seed.at("2027-01-06T09:00:00Z").failNetwork()
	case "missing", "missing and failed across year":
		seed.at("2026-12-20T09:10:02Z").download("alpha")
		seed.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE source_kind='models_dev'`)
		seed.exec(`DELETE FROM settings WHERE key LIKE 'price_catalog_confirmed_online:%' OR key='price_update_last_attempt'`)
		if name != "missing" {
			seed.at("2026-12-31T23:30:00Z").failNetwork()
		}
	case "one day and failed":
		seed.at("2027-01-06T10:00:00Z").download("alpha")
		seed.at("2027-01-07T11:30:05Z").failNetwork()
	case "superseded failure":
		seed.at("2026-12-20T09:10:02Z").download("alpha")
		seed.failNetwork()
	default:
		seed.t.Fatalf("unknown doctor specimen %q", name)
	}
}

func freshnessInstant(t *testing.T, value string) time.Time {
	t.Helper()
	if value == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func executePriceHealth(t *testing.T, seed *priceSeed, format string, args ...string) ([]byte, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	command := []string{"--state-dir", seed.state}
	if format != "" {
		command = append(command, "--format", format)
	}
	exit := execute(append(command, args...), bytes.NewReader(nil), &out, &errOut)
	return out.Bytes(), errOut.String(), exit
}

func priceHealthJSON[T any](t *testing.T, seed *priceSeed, args ...string) T {
	t.Helper()
	out, stderr, exit := executePriceHealth(t, seed, "json", args...)
	var envelope struct {
		Data T `json:"data"`
	}
	if exit != 0 || stderr != "" || json.Unmarshal(out, &envelope) != nil {
		t.Fatalf("%v: exit=%d stderr=%q stdout=%s", args, exit, stderr, out)
	}
	return envelope.Data
}

func wirePriceHealthRow(t *testing.T, checks []desktop.HealthCheck) desktop.HealthCheck {
	t.Helper()
	for _, check := range checks {
		if check.Name == "price_freshness" {
			return check
		}
	}
	t.Fatal("missing price_freshness")
	return desktop.HealthCheck{}
}

func isolatedPriceHealthHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldHome := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = oldHome })
	return home
}

func refusePriceHealthNetwork(t *testing.T) *int {
	t.Helper()
	calls := refuseNetwork(t)
	factory := usage.PriceHTTPClient
	usage.PriceHTTPClient = func() *http.Client {
		t.Error("local price health constructed a price update client")
		return factory()
	}
	return calls
}

func priceHealthSessions(t *testing.T, seed *priceSeed) *store.Store {
	t.Helper()
	sessions, err := store.OpenSessions(context.Background(), seed.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sessions.Close() })
	return sessions
}

func TestDoctorAndDesktopPriceFreshnessProcessClock(t *testing.T) {
	useUTCDisplayClock(t)
	home := isolatedPriceHealthHome(t)
	calls := refusePriceHealthNetwork(t)
	seed := newPriceSeed(t)
	priceHealthSessions(t, seed)
	const basis = "2026-12-09T12:00:00Z"
	seed.at(basis).download("alpha")
	useCommandClock(t, "2027-01-07T12:00:00Z")
	report := priceHealthJSON[doctor.Report](t, seed, "doctor")
	idx := slices.IndexFunc(report.Checks, func(row doctor.Check) bool { return row.Name == "price_freshness" })
	if idx < 1 || report.Checks[idx-1].Name != "prices" ||
		report.Checks[idx].Status != "ok" || report.Checks[idx].Count != 29 || report.Checks[idx].BasisAt != basis {
		t.Fatalf("quick price age and order: %+v", report.Checks)
	}
	v1 := priceHealthJSON[desktop.Snapshot](t, seed, "desktop", "snapshot", "--wire-version", "1")
	if row := wirePriceHealthRow(t, v1.Health.Checks); row.Status != "ok" || row.Count != 29 || row.BasisAt != basis {
		t.Fatalf("v1 clock = %+v", row)
	}
	useCommandClock(t, "2027-01-08T11:50:00Z")
	builder := desktop.Service{Home: home, StateRoot: seed.state, Now: commandNow, Location: time.UTC}
	req := desktop.Request{WireVersion: 1, RecentLimit: desktop.DefaultRecentLimit}
	published, err := builder.PublishServingSnapshot(context.Background(), req, false)
	if err != nil {
		t.Fatal(err)
	}
	useCommandClock(t, "2027-01-08T12:02:00Z")
	v2 := priceHealthJSON[desktop.ServingSnapshot](t, seed, "desktop", "snapshot", "--wire-version", "2")
	if row := wirePriceHealthRow(t, v2.Payload.Data.Health.Checks); v2.Header.PublicationID != published.Header.PublicationID ||
		row.Code != "price_catalog_stale" || row.Status != "warning" || row.Count != 30 || row.BasisAt != basis {
		t.Fatalf("v2 clock = %+v, header = %+v", row, v2.Header)
	}
	if *calls != 0 {
		t.Fatalf("local health made %d HTTP calls", *calls)
	}
}

func TestDoctorPriceFreshnessDistinguishesCatalogDamage(t *testing.T) {
	useUTCDisplayClock(t)
	isolatedPriceHealthHome(t)
	useCommandClock(t, "2027-01-07T12:00:00Z")
	calls := refusePriceHealthNetwork(t)
	const confirmed = "2026-12-20T09:10:02Z"
	currentTime := func(s *priceSeed) {
		s.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE source_kind='models_dev'`)
	}
	dropConfirmation := func(s *priceSeed) {
		s.exec(`DELETE FROM settings WHERE key LIKE 'price_catalog_confirmed_online:%'`)
	}
	catalog := func(s *priceSeed, version, digest, at string, withModel bool) {
		s.exec(`INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version)
VALUES(?,'models_dev','https://models.dev/api.json','',?,'2026-12-01T00:00:00Z',?,'USD',1)`, version, strings.Repeat(digest, 64), at)
		if withModel {
			s.exec(`INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES(?,'m','openai','2026-12-01T00:00:00Z','{}','[]')`, version)
		}
	}
	for _, tc := range []struct {
		name                     string
		change                   func(*priceSeed)
		reason, basis, failureAt string
		days                     int
		doctorError, usageError  bool
		omit                     bool
	}{
		{"unconfirmed damaged current clock", func(s *priceSeed) {
			currentTime(s)
			dropConfirmation(s)
			s.exec(`DELETE FROM settings WHERE key='price_update_last_attempt'`)
		}, "price_catalog_time_missing", "", "", 0, true, true, false},
		{"current clock with failure", func(s *priceSeed) {
			currentTime(s)
			dropConfirmation(s)
			s.at("2026-12-31T23:30:00Z").failNetwork()
		}, "price_catalog_time_missing", "", "2026-12-31T23:30:00Z", 0, true, true, false},
		{"current clock with confirmation", currentTime, "", confirmed, "", 18, true, true, false},
		{"rate JSON", func(s *priceSeed) { s.exec(`UPDATE model_prices SET prices_json='{'`) }, "", confirmed, "", 18, true, true, false},
		{"alias JSON", func(s *priceSeed) { s.exec(`UPDATE model_prices SET aliases_json='{'`) }, "", confirmed, "", 18, true, true, false},
		{"history catalog time", func(s *priceSeed) { catalog(s, "models-dev-other", "c", "not-a-time", true) }, "", confirmed, "", 18, true, true, false},
		{"historical model time", func(s *priceSeed) {
			catalog(s, "models-dev-other", "c", "2026-12-01T00:00:00Z", true)
			s.exec(`UPDATE model_prices SET effective_from='not-a-time' WHERE catalog_version='models-dev-other'`)
		}, "", confirmed, "", 18, true, true, false},
		{"orphan's time only damages history", func(s *priceSeed) { catalog(s, "models-dev-orphan", "d", "not-a-time", false) }, "", confirmed, "", 18, true, false, false},
		{"activation clock falls back to catalog", func(s *priceSeed) {
			s.exec(`DELETE FROM settings WHERE key='active_models_dev_activated_at'`)
		}, "", confirmed, "", 18, false, false, false},
		{"fallback with unusable confirmation", func(s *priceSeed) {
			s.exec(`DELETE FROM settings WHERE key='active_models_dev_activated_at'`)
			s.exec(`UPDATE settings SET value='not-a-time' WHERE key LIKE 'price_catalog_confirmed_online:%'`)
		}, "", confirmed, "", 18, false, false, false},
		{"active orphan selects the damaged joinable catalog", func(s *priceSeed) {
			catalog(s, "models-dev-orphan", "d", "2026-12-01T00:00:00Z", false)
			s.exec(`UPDATE settings SET value='models-dev-orphan' WHERE key='active_models_dev_catalog'`)
			currentTime(s)
			s.exec(`UPDATE price_catalogs SET effective_from='2026-12-01T00:00:00Z' WHERE version='models-dev-orphan'`)
			dropConfirmation(s)
		}, "price_catalog_time_missing", "", "", 0, true, true, false},
		{"unrecognizable activation", func(s *priceSeed) {
			s.exec(`UPDATE settings SET value='not-a-time' WHERE key='active_models_dev_activated_at'`)
		}, "", "", "", 0, true, true, true},
		{"unrecognizable comparison", func(s *priceSeed) {
			catalog(s, "models-dev-other", "c", "not-a-time", true)
			s.exec(`DELETE FROM settings WHERE key LIKE 'active_models_dev_%'`)
		}, "", "", "", 0, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := newPriceSeed(t)
			seed.at(confirmed).download("alpha")
			tc.change(seed)
			for _, full := range []bool{false, true} {
				args := []string{"doctor"}
				if full {
					args = append(args, "--full")
				}
				report := priceHealthJSON[doctor.Report](t, seed, args...)
				index := slices.IndexFunc(report.Checks, func(check doctor.Check) bool { return check.Name == "price_freshness" })
				errIndex := slices.IndexFunc(report.Checks, func(check doctor.Check) bool {
					return check.Name == "usage" && check.Status == "error" && check.Code == "schema_incompatible"
				})
				if (index < 0) != tc.omit || (errIndex >= 0) != tc.doctorError {
					t.Fatalf("full=%t row=%d error=%d: %+v", full, index, errIndex, report.Checks)
				}
				if index >= 0 {
					row := report.Checks[index]
					if row.Count != tc.days || row.Reason != tc.reason || row.BasisAt != tc.basis ||
						(tc.failureAt != "" && (row.LastUpdateAt != tc.failureAt || row.LastUpdateOutcome != "failed")) {
						t.Fatalf("full=%t row=%+v", full, row)
					}
					if tc.doctorError && index+1 != errIndex {
						t.Fatal("price freshness did not precede the original error")
					}
					if tc.name == "fallback with unusable confirmation" && row.AgeBasis != usage.FreshnessBasisContentLowerBound {
						t.Fatalf("invalid confirmation did not fall back: %+v", row)
					}
				}
				if tc.doctorError {
					for _, check := range report.Checks {
						switch check.Name {
						case "prices", "price_provenance", "unpriced_models", "model_not_recorded":
							t.Fatalf("pricing error fabricated %s", check.Name)
						}
					}
					text, stderr, exit := executePriceHealth(t, seed, "", args...)
					if exit != 0 || stderr != "" || !bytes.Contains(text, []byte("usage: error (schema_incompatible)\n")) ||
						(tc.failureAt != "" && !bytes.Contains(text, []byte("failure: The last update failed on Dec 31, 2026, 23:30 UTC"))) {
						t.Fatalf("doctor error exit=%d stderr=%q text=%s", exit, stderr, text)
					}
				}
			}
			out, stderr, exit := executePriceHealth(t, seed, "json", "desktop", "snapshot", "--wire-version", "1")
			var envelope struct {
				Data     desktop.Snapshot `json:"data"`
				Warnings []string         `json:"warnings"`
				Partial  bool             `json:"partial"`
			}
			if exit != 0 || stderr != "" || json.Unmarshal(out, &envelope) != nil {
				t.Fatalf("v1 exit=%d stderr=%q", exit, stderr)
			}
			v1 := envelope.Data
			if slices.Contains(envelope.Warnings, "usage_unavailable") != tc.usageError || (!v1.Usage.Available) != tc.usageError ||
				(tc.usageError && !envelope.Partial) || !v1.Health.Available {
				t.Fatalf("v1 affected the wrong section: usage=%t health=%t warnings=%v", v1.Usage.Available, v1.Health.Available, envelope.Warnings)
			}
			if !tc.omit {
				row := wirePriceHealthRow(t, v1.Health.Checks)
				if row.BasisAt != tc.basis || row.Count != tc.days || (row.Reason != nil && *row.Reason != tc.reason) ||
					(tc.reason != "" && row.Reason == nil) {
					t.Fatalf("v1 health = %+v", row)
				}
			}
			if slices.ContainsFunc(v1.Health.Checks, func(row desktop.HealthCheck) bool {
				return row.Name == "price_freshness"
			}) == tc.omit || slices.ContainsFunc(v1.Health.Checks, func(row desktop.HealthCheck) bool {
				return row.Name == "usage" && row.Status == "error" && row.Code == "schema_incompatible"
			}) != tc.doctorError {
				t.Fatalf("v1 did not preserve the quick doctor outcome: %+v", v1.Health.Checks)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("doctor or v1 sent %d HTTP calls", *calls)
	}
}

func TestDesktopV2PriceFreshnessKeepsCorruptCatalogRecovery(t *testing.T) {
	useUTCDisplayClock(t)
	home := isolatedPriceHealthHome(t)
	calls := refusePriceHealthNetwork(t)
	ctx := context.Background()
	useCommandClock(t, "2027-01-07T12:00:00Z")
	request := desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}
	const wrapped = "prepare desktop usage and pricing: "
	const parseError = `parsing time "not-a-time" as "2006-01-02T15:04:05.999999999Z07:00": cannot parse "not-a-time" as "2006"`
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("has publication=%t", existing), func(t *testing.T) {
			seed := newPriceSeed(t)
			seed.at("2026-12-20T09:10:02Z").download("alpha")
			builder := desktop.Service{StateRoot: seed.state, Home: home, Now: commandNow, Location: time.UTC}
			var baseline desktop.ServingSnapshot
			sessions := priceHealthSessions(t, seed)
			if existing {
				seed.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at)
VALUES('codex','freshness-cost','2027-01-07T10:00:00Z','2027-01-07T10:00:00Z');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,source_path,source_offset)
VALUES('freshness-cost','codex','freshness-cost','fixture','2027-01-07T10:00:00Z','alpha',100000,0,'fixture',0)`)
				var rows []session.TelemetrySession
				for i := range 7 {
					id := fmt.Sprintf("freshness-fixture-%d", i)
					at := fmt.Sprintf("2027-01-07T10:0%d:00Z", i)
					seed.exec(`INSERT INTO telemetry_sessions(client,session_id,source_kind,model,first_at,last_at,support_entry,settled_at)
VALUES('codex',?,?,'',?,?,'fixture',?)`, id, store.TelemetrySessionSourceKind, at, at, at)
					rows = append(rows, session.TelemetrySession{Client: "codex", SessionID: id, FirstAt: at, LastAt: at})
				}
				if err := session.ProjectTelemetrySessions(ctx, sessions.DB, rows); err != nil {
					t.Fatal(err)
				}
				var err error
				baseline, err = builder.PublishServingSnapshot(ctx, request, false)
				if err != nil || baseline.Payload.Data.Sessions.Total != 7 || len(baseline.Payload.Data.Sessions.Items) != desktop.DefaultRecentLimit {
					t.Fatalf("initial publication and sessions: %+v / %v", baseline.Payload.Data.Sessions, err)
				}
				cost := baseline.Payload.Data.Usage.KnownCatalogBaseCost
				if cost == nil {
					t.Fatal("active fixture catalog price was unavailable")
				}
				if *cost != "0.200000000" {
					t.Fatalf("fixture cost = %s, want 0.200000000", *cost)
				}
				// Compare only the published contract; Build also keeps private
				// pricing intermediates that aren't serialized into a read.
				fromWire := priceHealthJSON[desktop.ServingSnapshot](t, seed, "desktop", "snapshot", "--wire-version", "2")
				if fromWire.Header.PublicationID != baseline.Header.PublicationID {
					t.Fatal("the original publication could not be read")
				}
				baseline = fromWire
			}
			seed.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE source_kind='models_dev'`)
			seed.exec(`DELETE FROM settings WHERE key LIKE 'price_catalog_confirmed_online:%'`)
			seed.at("2026-12-31T23:30:00Z").failNetwork()
			requireRuntimeError := func(wanted string, args ...string) {
				t.Helper()
				out, stderr, exit := executePriceHealth(t, seed, "json", append([]string{"desktop", "snapshot", "--wire-version", "2"}, args...)...)
				var envelope struct {
					Command string        `json:"command"`
					Error   *output.Error `json:"error"`
				}
				if exit != 1 || len(out) != 0 || strings.Count(stderr, "\n") != 1 || json.Unmarshal([]byte(stderr), &envelope) != nil ||
					envelope.Command != "desktop.snapshot" || envelope.Error == nil || envelope.Error.Code != "runtime_error" || envelope.Error.Message != wanted {
					t.Fatalf("exit=%d stdout=%s stderr=%s, want %q", exit, out, stderr, wanted)
				}
			}
			if !existing {
				if _, err := builder.ReadOrBootstrapServingSnapshot(ctx, request); err == nil || err.Error() != parseError {
					t.Fatalf("cold bootstrap: %v", err)
				}
				requireRuntimeError(parseError)
				return
			}
			file := filepath.Join(seed.state, "desktop-serving-snapshot.json")
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			checkRestored := func(got desktop.ServingSnapshot, missing bool) {
				t.Helper()
				if got.Header.PublicationID != baseline.Header.PublicationID || got.Header.Freshness != "stale" ||
					!reflect.DeepEqual(got.Payload.Data.Usage, baseline.Payload.Data.Usage) ||
					!reflect.DeepEqual(got.Payload.Data.Pricing, baseline.Payload.Data.Pricing) {
					t.Fatalf("changed publication or amounts: %+v", got.Header)
				}
				row := wirePriceHealthRow(t, got.Payload.Data.Health.Checks)
				if missing {
					if row.Reason == nil || *row.Reason != "price_catalog_time_missing" || row.Code != "price_catalog_age_unknown" ||
						row.Status != "warning" || row.Count != 0 || row.LastUpdateAt != "2026-12-31T23:30:00Z" {
						t.Fatalf("reprojected damage = %+v", row)
					}
				} else if row.Status != "ok" || row.Reason != nil || row.BasisAt != "2027-01-07T11:59:00Z" {
					t.Fatalf("reprojected confirmation = %+v", row)
				}
			}
			got, err := builder.ReadOrBootstrapServingSnapshot(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			checkRestored(got, true)
			checkRestored(priceHealthJSON[desktop.ServingSnapshot](t, seed, "desktop", "snapshot", "--wire-version", "2"), true)
			requireRuntimeError(wrapped+parseError, "--recent-limit", "7")
			if _, err := builder.PublishServingSnapshot(ctx, request, false); err == nil || err.Error() != wrapped+parseError {
				t.Fatalf("full publish error: %v", err)
			}
			priceHealthJSON[json.RawMessage](t, seed, "desktop", "refresh-indexes")
			checkRestored(priceHealthJSON[desktop.ServingSnapshot](t, seed, "desktop", "snapshot", "--wire-version", "2"), true)
			seed.at("2027-01-07T11:59:00Z").download("alpha")
			checkRestored(priceHealthJSON[desktop.ServingSnapshot](t, seed, "desktop", "snapshot", "--wire-version", "2"), false)
			if _, err := builder.PublishServingSnapshot(ctx, request, false); err == nil || err.Error() != wrapped+parseError {
				t.Fatalf("confirmation changed pricing failure: %v", err)
			}
			if after, err := os.ReadFile(file); err != nil || !bytes.Equal(after, before) {
				t.Fatalf("refresh replaced the existing publication: %v", err)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("desktop recovery made %d HTTP calls", *calls)
	}
}
