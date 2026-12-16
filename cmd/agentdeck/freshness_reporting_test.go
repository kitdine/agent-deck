package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	freshnessReportClock = "2027-01-07T12:00:00Z"
	freshnessReportEvent = "2027-01-07T10:00:00Z"
	freshnessReportHint  = " New models may be unpriced. Run `agentdeck price update`."
)

var freshnessReports = []string{"summary", "stats", "sessions"}

type freshnessReportHarness struct {
	*priceSeed
	calls *int
}

func startFreshnessReportHarness(t *testing.T, seed *priceSeed) freshnessReportHarness {
	t.Helper()
	useCommandClock(t, freshnessReportClock)
	useUTCDisplayClock(t)
	t.Setenv("NO_COLOR", "1")
	t.Setenv("COLUMNS", "240")
	home := t.TempDir()
	previous := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = previous })
	waitForDetachedScanCleanup(t, seed.state)
	return freshnessReportHarness{priceSeed: seed, calls: refuseNetwork(t)}
}

func (h freshnessReportHarness) invoke(t *testing.T, format, command string, args ...string) (string, string, int) {
	t.Helper()
	before := *h.calls
	var stdout, stderr bytes.Buffer
	argv := append([]string{"--state-dir", h.state, "--format", format, "--quiet", "usage", command}, args...)
	exit := execute(argv, bytes.NewReader(nil), &stdout, &stderr)
	if *h.calls != before {
		t.Fatalf("%s %s %v made %d HTTP calls", command, format, args, *h.calls-before)
	}
	return stdout.String(), stderr.String(), exit
}

type freshnessReportEnvelope struct {
	Command          string          `json:"command"`
	GeneratedAt      time.Time       `json:"generated_at"`
	Data             json.RawMessage `json:"data"`
	PriceCatalog     json.RawMessage `json:"price_catalog"`
	SessionSelection json.RawMessage `json:"session_selection"`
	Warnings         []string        `json:"warnings"`
	Partial          bool            `json:"partial"`
}

func (h freshnessReportHarness) report(t *testing.T, command string, args ...string) freshnessReportEnvelope {
	t.Helper()
	out, stderr, exit := h.invoke(t, "json", command, args...)
	var report freshnessReportEnvelope
	if err := json.Unmarshal([]byte(out), &report); exit != 0 || err != nil {
		t.Fatalf("usage %s exit=%d stderr=%q stdout=%q decode=%v", command, exit, stderr, out, err)
	}
	if report.Command != "usage."+command || report.GeneratedAt.Format(time.RFC3339Nano) != freshnessReportClock || len(report.PriceCatalog) == 0 {
		t.Fatalf("usage %s incorrect report envelope: %s", command, out)
	}
	return report
}

func usageReportCaseArgs(command string, noScan bool) []string {
	var args []string
	if command == "stats" {
		args = append(args, "--period", "today")
	}
	if noScan && command != "sessions" {
		args = append(args, "--no-scan")
	}
	return args
}

func addFreshnessReportEvent(seed *priceSeed, id, at, model string, input int64) {
	seed.exec(`INSERT OR IGNORE INTO usage_sessions(client,session_id,first_at,last_at) VALUES('claude','freshness-session',?,?)`, at, at)
	seed.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES (?,'claude','freshness-session',?,?,?,?,'fixture',0)`, id, id, at, model, input)
}

func assertFreshnessReportCatalog(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var actual, expected map[string]any
	if err := json.Unmarshal(raw, &actual); err != nil {
		t.Fatalf("price_catalog decode: %v (%s)", err, raw)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("expected price_catalog decode: %v", err)
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("price_catalog = %s\nwant %s", raw, want)
	}
}

func assertFreshnessReportShape(t *testing.T, command string, report freshnessReportEnvelope) {
	t.Helper()
	switch command {
	case "sessions":
		var rows []map[string]any
		if err := json.Unmarshal(report.Data, &rows); err != nil || len(rows) != 1 {
			t.Fatalf("usage.sessions data must carry the fixture row in an array: %s / %v", report.Data, err)
		}
		if _, exists := rows[0]["price_catalog"]; exists || rows[0]["session_id"] != "freshness-session" {
			t.Fatalf("usage.sessions row changed shape: %s", report.Data)
		}
	case "summary", "stats":
		var data map[string]any
		if err := json.Unmarshal(report.Data, &data); err != nil {
			t.Fatalf("usage %s data must be an object: %v", command, err)
		}
		_, nested := data["price_catalog"]
		if nested || command == "summary" && data["counts"] == nil || command == "stats" && data["totals"] == nil {
			t.Fatalf("usage %s data changed shape: %s", command, report.Data)
		}
	}
	if command == "stats" && (len(report.SessionSelection) == 0 || string(report.SessionSelection) == "null") {
		t.Fatal("usage.stats lost its top-level session_selection")
	}
}

func assertFreshnessReportNotice(t *testing.T, command, text, want string) {
	t.Helper()
	if want == "" {
		if strings.Contains(text, "New models may be unpriced.") || strings.Contains(text, usageWarningPriceCatalogStale) {
			t.Fatalf("usage %s rendered a catalog warning for a non-stale catalog:\n%s", command, text)
		}
		return
	}
	if strings.Count(text, want) != 1 || strings.Contains(text, "\x1b[") || strings.Contains(text, usageWarningPriceCatalogStale) {
		t.Fatalf("usage %s did not print exactly the plain warning %q:\n%s", command, want, text)
	}
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		if !strings.Contains(line, want) {
			continue
		}
		switch command {
		case "summary":
			if !strings.HasPrefix(line, "WARNINGS ") {
				t.Fatalf("summary warning belongs on the WARNINGS row: %q", line)
			}
		case "stats":
			if index < 2 || !strings.HasPrefix(lines[index-2], "📊 USAGE STATS") || !strings.Contains(lines[index-1], " · tokens · ") || line != want {
				t.Fatalf("stats warning belongs immediately after the subtitle:\n%s", text)
			}
		case "sessions":
			if index == 0 || !strings.HasPrefix(lines[index-1], "📚 USAGE SESSIONS") || line != want {
				t.Fatalf("sessions warning belongs before the table:\n%s", text)
			}
		}
	}
}

func TestUsageReportFreshnessStatesAndOfflinePaths(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seed    func(*priceSeed)
		catalog string
		notice  string
	}{
		{
			name: "stale bundled confirmation",
			seed: func(*priceSeed) {},
			catalog: `{"state":"stale","basis":"online_confirmation","basis_at":"2026-11-30T14:26:17Z",
				"confirmed_online_at":"2026-11-30T14:26:17Z","confirmation_source":"bundled_snapshot",
				"age_days":37,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":"2026-12-30T14:26:17Z"}`,
			notice: "Price catalog was last confirmed online 37 days ago (bundled snapshot)." + freshnessReportHint,
		},
		{
			name: "stale downloaded confirmation",
			seed: func(s *priceSeed) { s.at("2026-12-01T12:00:00Z").download("alpha") },
			catalog: `{"state":"stale","basis":"online_confirmation","basis_at":"2026-12-01T12:00:00Z",
				"confirmed_online_at":"2026-12-01T12:00:00Z","confirmation_source":"download",
				"age_days":37,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":"2026-12-31T12:00:00Z"}`,
			notice: "Price catalog was last confirmed online 37 days ago (price update download)." + freshnessReportHint,
		},
		{
			name: "stale lower bound after file reimport",
			seed: func(s *priceSeed) {
				s.at("2026-11-20T07:00:00Z").importFile("alpha")
				s.at("2027-01-04T18:00:41Z").importFile("alpha")
			},
			catalog: `{"state":"stale","basis":"content_lower_bound","basis_at":"2026-11-20T07:00:00Z",
				"confirmed_online_at":null,"confirmation_source":null,"age_days":48,"age_is_lower_bound":true,
				"stale_after_days":30,"stale_at":"2026-12-20T07:00:00Z"}`,
			notice: "Price catalog has no online confirmation on record and is at least 48 days old." + freshnessReportHint,
		},
		{
			name: "current confirmation with a later failed attempt",
			seed: func(s *priceSeed) {
				s.at("2026-12-20T09:10:02Z").download("alpha")
				s.at("2027-01-06T12:00:00Z").failNetwork()
			},
			catalog: `{"state":"current","basis":"online_confirmation","basis_at":"2026-12-20T09:10:02Z",
				"confirmed_online_at":"2026-12-20T09:10:02Z","confirmation_source":"download",
				"age_days":18,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":"2027-01-19T09:10:02Z"}`,
		},
		{
			name: "unverified file",
			seed: func(s *priceSeed) { s.at("2027-01-04T18:00:41Z").importFile("alpha") },
			catalog: `{"state":"unverified","basis":"content_lower_bound","basis_at":"2027-01-04T18:00:41Z",
				"confirmed_online_at":null,"confirmation_source":null,"age_days":2,"age_is_lower_bound":true,
				"stale_after_days":30,"stale_at":"2027-02-03T18:00:41Z"}`,
		},
		{
			name: "unknown future confirmation",
			seed: func(s *priceSeed) { s.at("2027-02-01T00:00:00Z").download("alpha") },
			catalog: `{"state":"unknown","unknown_reason":"time_in_future","basis":"online_confirmation","basis_at":"2027-02-01T00:00:00Z",
				"confirmed_online_at":"2027-02-01T00:00:00Z","confirmation_source":"download",
				"age_days":null,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":null}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := newPriceSeed(t)
			tc.seed(seed)
			addFreshnessReportEvent(seed, "today", freshnessReportEvent, "alpha", 100_000)
			h := startFreshnessReportHarness(t, seed)
			for _, command := range freshnessReports {
				t.Run(command, func(t *testing.T) {
					args := usageReportCaseArgs(command, false)
					report := h.report(t, command, args...)
					assertFreshnessReportShape(t, command, report)
					assertFreshnessReportCatalog(t, report.PriceCatalog, tc.catalog)
					staleCodes := 0
					for _, warning := range report.Warnings {
						if warning == usageWarningPriceCatalogStale {
							staleCodes++
						}
					}
					if staleCodes > 1 || (staleCodes == 1) != (tc.notice != "") {
						t.Fatalf("usage %s warnings = %v", command, report.Warnings)
					}
					if command == "sessions" && report.Partial {
						t.Fatal("catalog age alone must not mark sessions partial")
					}
					out, stderr, exit := h.invoke(t, "text", command, args...)
					if exit != 0 {
						t.Fatalf("usage %s text exit=%d stderr=%q", command, exit, stderr)
					}
					assertFreshnessReportNotice(t, command, out, tc.notice)
					if command != "sessions" {
						stored := h.report(t, command, usageReportCaseArgs(command, true)...)
						assertFreshnessReportCatalog(t, stored.PriceCatalog, tc.catalog)
						if slices.Contains(stored.Warnings, usageWarningPriceCatalogStale) != (tc.notice != "") {
							t.Fatalf("usage %s --no-scan warnings = %v", command, stored.Warnings)
						}
					}
				})
			}
		})
	}
}

func TestUsageReportFreshnessPreservesAmountsPartialAndWarnings(t *testing.T) {
	seed := newPriceSeed(t)
	seed.at("2026-12-01T12:00:00Z").download("alpha")
	seed.at("2026-12-20T12:00:00Z").download("alpha")
	addFreshnessReportEvent(seed, "priced", freshnessReportEvent, "alpha", 100_000)
	addFreshnessReportEvent(seed, "unpriced", "2027-01-07T10:01:00Z", "fixture-unpriced-model", 50_000)
	h := startFreshnessReportHarness(t, seed)
	old := map[string]freshnessReportEnvelope{}
	for _, command := range freshnessReports {
		old[command] = h.report(t, command, usageReportCaseArgs(command, true)...)
		if slices.Contains(old[command].Warnings, usageWarningPriceCatalogStale) {
			t.Fatalf("%s started with a stale warning: %v", command, old[command].Warnings)
		}
		var data any
		if err := json.Unmarshal(old[command].Data, &data); err != nil {
			t.Fatal(err)
		}
		switch command {
		case "stats":
			data = jsonAt(t, data, "totals")
		case "sessions":
			data = jsonAt(t, data, "0")
		}
		value := jsonAt(t, data, "pricing", "api_equivalent")
		if jsonAt(t, value, "status") != "partial" || jsonAt(t, value, "known_amount") != "0.200000000" {
			t.Fatalf("fixture %s should have a priced subtotal and an unpriced call: %+v", command, value)
		}
	}
	if !old["summary"].Partial || !slices.Contains(old["summary"].Warnings, "source_coverage_unknown") {
		t.Fatalf("stored fixture should start with an independent partial warning: %+v", old["summary"])
	}

	seed.exec(`UPDATE settings SET value='not-a-time' WHERE key LIKE 'price_catalog_confirmed_online:%'`)
	const damagedConfirmation = `{"state":"stale","basis":"content_lower_bound","basis_at":"2026-12-01T12:00:00Z",
		"confirmed_online_at":null,"confirmation_source":null,"age_days":37,"age_is_lower_bound":true,
		"stale_after_days":30,"stale_at":"2026-12-31T12:00:00Z"}`
	for _, command := range freshnessReports {
		t.Run(command, func(t *testing.T) {
			current := h.report(t, command, usageReportCaseArgs(command, true)...)
			assertFreshnessReportCatalog(t, current.PriceCatalog, damagedConfirmation)
			if !bytes.Equal(current.Data, old[command].Data) || current.Partial != old[command].Partial ||
				!slices.Equal(current.Warnings, append(slices.Clone(old[command].Warnings), usageWarningPriceCatalogStale)) {
				t.Fatalf("usage %s changed its data, partial flag or prior warnings: before=%+v after=%+v", command, old[command], current)
			}
		})
	}
}

func TestUsageReportFreshnessKeepsCatalogReadErrors(t *testing.T) {
	const parseTime = `parsing time "not-a-time" as "2006-01-02T15:04:05.999999999Z07:00": cannot parse "not-a-time" as "2006"`
	const parseJSON = "unexpected end of JSON input"
	for _, tc := range []struct {
		name   string
		damage string
		want   string
	}{
		{"current directory time", "UPDATE price_catalogs SET effective_from='not-a-time' WHERE version=(SELECT value FROM settings WHERE key='active_models_dev_catalog')", parseTime},
		{"historical directory time", "UPDATE price_catalogs SET effective_from='not-a-time' WHERE version='models-dev-old'", parseTime},
		{"historical model row time", "UPDATE model_prices SET effective_from='not-a-time' WHERE catalog_version='models-dev-old'", parseTime},
		{"historical rate JSON", "UPDATE model_prices SET prices_json='{' WHERE catalog_version='models-dev-old'", parseJSON},
		{"historical alias JSON", "UPDATE model_prices SET aliases_json='[' WHERE catalog_version='models-dev-old'", parseJSON},
		{"active time", "UPDATE settings SET value='not-a-time' WHERE key='active_models_dev_activated_at'", parseTime},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := newPriceSeed(t)
			seed.at("2026-12-20T09:10:02Z").download("alpha")
			seed.exec(`INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version)
				VALUES('models-dev-old','models_dev','https://models.dev/api.json','',?,'2026-12-01T00:00:00Z','2026-12-01T00:00:00Z','USD',1)`, strings.Repeat("c", 64))
			seed.exec(`INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json)
				VALUES('models-dev-old','historical-fixture','openai','2026-12-01T00:00:00Z','{}','[]')`)
			addFreshnessReportEvent(seed, "priced", freshnessReportEvent, "alpha", 100_000)
			seed.exec(tc.damage)
			h := startFreshnessReportHarness(t, seed)
			for _, command := range freshnessReports {
				t.Run(command, func(t *testing.T) {
					args := usageReportCaseArgs(command, true)
					out, stderr, exit := h.invoke(t, "text", command, args...)
					if exit != 1 || out != "" || stderr != tc.want+"\n" {
						t.Fatalf("text exit=%d stdout=%q stderr=%q, want only %q on stderr", exit, out, stderr, tc.want)
					}
					out, stderr, exit = h.invoke(t, "json", command, args...)
					var wire map[string]any
					if err := json.Unmarshal([]byte(stderr), &wire); exit != 1 || out != "" || err != nil || strings.Count(stderr, "\n") != 1 {
						t.Fatalf("JSON exit=%d stdout=%q stderr=%q decode=%v", exit, out, stderr, err)
					}
					failure := map[string]any{"code": "runtime_error", "message": tc.want}
					if wire["command"] != "usage."+command || wire["data"] != nil || !reflect.DeepEqual(wire["error"], failure) || hasKey(wire, "price_catalog") {
						t.Fatalf("unexpected error envelope: %s", stderr)
					}
				})
			}
		})
	}
}

func TestUsageReportFreshnessCatalogSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, s *priceSeed)
	}{
		{"damaged orphan catalog and orphan activation", func(t *testing.T, s *priceSeed) {
			s.exec(`INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version)
				VALUES('orphan-fixture','models_dev','https://models.dev/api.json','',?,'2027-01-07T00:00:00Z','not-a-time','USD',1)`, strings.Repeat("d", 64))
			s.exec(`UPDATE settings SET value='orphan-fixture' WHERE key='active_models_dev_catalog'`)
			s.exec(`UPDATE settings SET value='not-a-time' WHERE key='active_models_dev_activated_at'`)
		}},
		{"activation falls back to the original import", func(t *testing.T, s *priceSeed) {
			var active string
			if err := s.db.DB.QueryRow(`SELECT value FROM settings WHERE key='active_models_dev_catalog'`).Scan(&active); err != nil {
				t.Fatal(err)
			}
			s.at("2027-01-04T18:00:41Z").importFile("other-fixture-model")
			s.exec(`UPDATE settings SET value=? WHERE key='active_models_dev_catalog'`, active)
			s.exec(`DELETE FROM settings WHERE key='active_models_dev_activated_at'`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := newPriceSeed(t)
			seed.at("2026-12-20T09:10:02Z").download("alpha")
			addFreshnessReportEvent(seed, "priced", freshnessReportEvent, "alpha", 100_000)
			h := startFreshnessReportHarness(t, seed)
			before := map[string]freshnessReportEnvelope{}
			for _, command := range freshnessReports {
				before[command] = h.report(t, command, usageReportCaseArgs(command, true)...)
			}
			tc.change(t, seed)
			const selected = `{"state":"current","basis":"online_confirmation","basis_at":"2026-12-20T09:10:02Z",
				"confirmed_online_at":"2026-12-20T09:10:02Z","confirmation_source":"download",
				"age_days":18,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":"2027-01-19T09:10:02Z"}`
			for _, command := range freshnessReports {
				t.Run(command, func(t *testing.T) {
					got := h.report(t, command, usageReportCaseArgs(command, true)...)
					assertFreshnessReportCatalog(t, got.PriceCatalog, selected)
					if !bytes.Equal(before[command].Data, got.Data) || before[command].Partial != got.Partial || !slices.Equal(before[command].Warnings, got.Warnings) {
						t.Fatalf("usage %s changed after catalog selection fixture: before=%+v after=%+v", command, before[command], got)
					}
				})
			}
		})
	}
}

func TestUsageReportFreshnessUsesCommandClockForWindowAndAge(t *testing.T) {
	seed := newPriceSeed(t)
	seed.at("2026-12-09T12:00:00Z").download("alpha")
	addFreshnessReportEvent(seed, "yesterday", "2027-01-06T12:00:00Z", "alpha", 123)
	addFreshnessReportEvent(seed, "today", freshnessReportEvent, "alpha", 456)
	h := startFreshnessReportHarness(t, seed)
	const want = `{"state":"current","basis":"online_confirmation","basis_at":"2026-12-09T12:00:00Z",
		"confirmed_online_at":"2026-12-09T12:00:00Z","confirmation_source":"download",
		"age_days":29,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":"2027-01-08T12:00:00Z"}`
	for _, tc := range []struct {
		command string
		args    []string
	}{
		{"summary", []string{"daily"}},
		{"stats", []string{"--period", "today"}},
	} {
		t.Run(tc.command, func(t *testing.T) {
			wire := h.report(t, tc.command, tc.args...)
			assertFreshnessReportCatalog(t, wire.PriceCatalog, want)
			var data map[string]any
			if err := json.Unmarshal(wire.Data, &data); err != nil {
				t.Fatal(err)
			}
			if tc.command == "summary" {
				if jsonAt(t, data, "counts", "events") != float64(1) || jsonAt(t, data, "tokens", "input_tokens") != float64(456) {
					t.Fatalf("summary used a different day: %s", wire.Data)
				}
				return
			}
			if jsonAt(t, data, "totals", "events") != float64(1) || jsonAt(t, data, "totals", "input_tokens") != float64(456) ||
				jsonAt(t, data, "range", "from") != "2027-01-07T00:00:00Z" || jsonAt(t, data, "range", "to") != freshnessReportClock ||
				jsonAt(t, data, "timezone") != "UTC" {
				t.Fatalf("stats used a different window or timezone: totals=%+v range=%+v timezone=%+v", data["totals"], data["range"], data["timezone"])
			}
		})
	}
}

func TestUsageReportFreshnessMissingAgeStaysSilent(t *testing.T) {
	const missing = `{"state":"unknown","unknown_reason":"time_missing","basis":"none","basis_at":null,
		"confirmed_online_at":null,"confirmation_source":null,"age_days":null,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":null}`
	var catalog usage.UsagePriceCatalog
	if err := json.Unmarshal([]byte(missing), &catalog); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data any
	}{
		{"usage.summary", usage.Summary{}},
		{"usage.stats", usageStatsTextFixture()},
		{"usage.sessions", []usage.SessionSummary{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after, wire bytes.Buffer
			options := usageTextRenderOptions{width: 100}
			result := usageReportWithPriceCatalog{data: tc.data, catalog: catalog}
			warnings := []string{"fixture_warning"}
			for _, output := range []struct {
				buf    *bytes.Buffer
				format string
				data   any
			}{
				{&before, "text", tc.data},
				{&after, "text", result},
				{&wire, "json", result},
			} {
				if err := writeUsageEnvelope(output.buf, output.format, tc.name, output.data, true, warnings, false, options); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(before.Bytes(), after.Bytes()) {
				t.Fatalf("%s text should be unchanged for unknown age", tc.name)
			}
			var envelope freshnessReportEnvelope
			if err := json.Unmarshal(wire.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			assertFreshnessReportCatalog(t, envelope.PriceCatalog, missing)
			if !envelope.Partial || !slices.Equal(envelope.Warnings, warnings) {
				t.Fatalf("unknown age changed warnings or partial: %s", wire.String())
			}
		})
	}
}

func TestUsageReportFreshnessNarrowNoticeKeepsTheFullText(t *testing.T) {
	basis, age, source := usage.FreshnessBasisOnlineConfirmation, 37, usage.ConfirmationBundledSnapshot
	catalog := usage.UsagePriceCatalog{State: usage.FreshnessStale, Basis: &basis, AgeDays: &age, ConfirmationSource: &source}
	const want = "Price catalog was last confirmed online 37 days ago (bundled snapshot)." + freshnessReportHint
	for _, tc := range []struct {
		name string
		data any
	}{
		{"usage.summary", usage.Summary{Warnings: []string{"unattributed attribution"}}},
		{"usage.stats", usageStatsTextFixture()},
		{"usage.sessions", newUsageSessionsReport(usage.SessionRows{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := writeUsageEnvelope(&out, "text", tc.name, usageReportWithPriceCatalog{data: tc.data, catalog: catalog},
				false, nil, false, usageTextRenderOptions{width: 48}); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			assertUsageStatsWidth(t, text, 48)
			if strings.Count(strings.Join(strings.Fields(text), " "), want) != 1 {
				t.Fatalf("narrow output lost or repeated the notice:\n%s", text)
			}
			if tc.name == "usage.summary" && !strings.Contains(text, "WARNINGS unattributed attribution · Price") {
				t.Fatalf("the prior warning no longer precedes the catalog notice:\n%s", text)
			}
		})
	}
}
