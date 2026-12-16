package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every verdict in this file is made at a fixed instant, never at the wall
// clock: the service clock is injected, and nothing here reads SQL's `now`.
var freshnessNow = pricingTime("2027-01-07T12:00:00Z")

func TestJudgeFreshnessBoundaries(t *testing.T) {
	exact := func(basis string) PriceFreshnessInputs {
		return PriceFreshnessInputs{BasisAt: pricingTime(basis), AgeBasis: FreshnessBasisOnlineConfirmation}
	}
	lower := func(basis string) PriceFreshnessInputs {
		return PriceFreshnessInputs{BasisAt: pricingTime(basis), AgeBasis: FreshnessBasisContentLowerBound}
	}
	for _, test := range []struct {
		name  string
		now   string
		in    PriceFreshnessInputs
		state FreshnessState
		days  int
		known bool
	}{
		{"confirmed at the same instant", "2027-01-07T12:00:00Z", exact("2027-01-07T12:00:00Z"), FreshnessCurrent, 0, true},
		{"one nanosecond short of a day", "2027-01-07T12:00:00Z", exact("2027-01-06T12:00:00.000000001Z"), FreshnessCurrent, 0, true},
		{"exactly one day", "2027-01-07T12:00:00Z", exact("2027-01-06T12:00:00Z"), FreshnessCurrent, 1, true},
		{"one day and a second", "2027-01-07T12:00:01Z", exact("2027-01-06T12:00:00Z"), FreshnessCurrent, 1, true},
		{"exactly 720 hours is not stale", "2027-01-07T12:00:00Z", exact("2026-12-08T12:00:00Z"), FreshnessCurrent, 30, true},
		{"720 hours and a nanosecond is stale", "2027-01-07T12:00:00.000000001Z", exact("2026-12-08T12:00:00Z"), FreshnessStale, 30, true},
		{"lower bound within the window", "2027-01-07T12:00:00Z", lower("2027-01-04T18:00:41Z"), FreshnessUnverified, 2, true},
		{"lower bound at 720 hours", "2027-01-07T12:00:00Z", lower("2026-12-08T12:00:00Z"), FreshnessUnverified, 30, true},
		{"lower bound past 720 hours", "2027-01-07T12:00:01Z", lower("2026-12-08T12:00:00Z"), FreshnessStale, 30, true},
		{"basis one nanosecond ahead", "2027-01-07T12:00:00Z", exact("2027-01-07T12:00:00.000000001Z"), FreshnessUnknown, 0, false},
		{"no basis", "2027-01-07T12:00:00Z", PriceFreshnessInputs{}, FreshnessUnknown, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := JudgeFreshness(pricingTime(test.now), test.in)
			if got.State != test.state || got.AgeKnown != test.known || got.AgeKnown && got.AgeDays != test.days {
				t.Fatalf("judgement = %+v, want %s days=%d known=%t", got, test.state, test.days, test.known)
			}
			if got.AgeKnown && !got.StaleAt.Equal(test.in.BasisAt.Add(720*time.Hour)) {
				t.Fatalf("stale_at = %s, want basis + 720h", got.StaleAt)
			}
			if !got.AgeKnown && !got.StaleAt.IsZero() {
				t.Fatalf("an unknown age has stale_at %s", got.StaleAt)
			}
		})
	}
	if got := JudgeFreshness(freshnessNow, PriceFreshnessInputs{}); got.UnknownReason != FreshnessUnknownTimeMissing {
		t.Fatalf("missing basis reason = %q", got.UnknownReason)
	}
	if got := JudgeFreshness(freshnessNow, exact("2027-02-01T00:00:00Z")); got.UnknownReason != FreshnessUnknownTimeInFuture {
		t.Fatalf("future basis reason = %q", got.UnknownReason)
	}
}

// Elapsed time, not calendar days: the same instants give the same verdict in
// any zone, including across a daylight-saving change that makes a local day 23
// or 25 hours long.
func TestJudgeFreshnessIgnoresZoneAndDaylightSaving(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("zone database unavailable: %v", err)
	}
	// New York springs forward at 2027-03-14 02:00 local (07:00 UTC).
	basis := time.Date(2027, 3, 13, 12, 0, 0, 0, zone)
	for _, test := range []struct {
		now  time.Time
		days int
	}{
		{time.Date(2027, 3, 14, 12, 0, 0, 0, zone), 0},  // 23 elapsed hours on the wall calendar's next day
		{time.Date(2027, 3, 14, 13, 0, 0, 0, zone), 1},  // exactly 24 elapsed hours
		{time.Date(2027, 3, 15, 12, 0, 0, 0, zone), 1},  // 47 elapsed hours
		{time.Date(2027, 3, 15, 13, 0, 0, 0, zone), 2},  // 48 elapsed hours
		{time.Date(2027, 4, 12, 13, 0, 0, 0, zone), 30}, // exactly 720 elapsed hours, ending an hour later locally
	} {
		in := PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation}
		local := JudgeFreshness(test.now, in)
		utc := JudgeFreshness(test.now.UTC(), PriceFreshnessInputs{BasisAt: basis.UTC(), AgeBasis: FreshnessBasisOnlineConfirmation})
		want := int(test.now.Sub(basis) / (24 * time.Hour))
		sameVerdict := local.State == utc.State && local.AgeDays == utc.AgeDays && local.AgeKnown == utc.AgeKnown &&
			local.StaleAt.Equal(utc.StaleAt) && local.FailureShown == utc.FailureShown
		if local.AgeDays != want || !sameVerdict {
			t.Fatalf("now=%s: local=%+v utc=%+v want %d days", test.now, local, utc, want)
		}
		if local.AgeDays != test.days {
			t.Fatalf("now=%s: age_days=%d, want %d (elapsed %s)", test.now, local.AgeDays, test.days, test.now.Sub(basis))
		}
	}
}

func TestJudgeFreshnessAcrossLosAngelesFallBack(t *testing.T) {
	zone, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	basis := time.Date(2026, 10, 31, 12, 0, 0, 0, zone)
	staleAt := time.Date(2026, 11, 30, 11, 0, 0, 0, zone)
	in := PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation}
	for _, tc := range []struct {
		name    string
		now     time.Time
		elapsed time.Duration
		days    int
		state   FreshnessState
	}{
		{"same wall time the next day", time.Date(2026, 11, 1, 12, 0, 0, 0, zone), 25 * time.Hour, 1, FreshnessCurrent},
		{"two wall dates apart under 48 hours", time.Date(2026, 11, 2, 10, 0, 0, 0, zone), 47 * time.Hour, 1, FreshnessCurrent},
		{"exactly 720 hours", staleAt, 720 * time.Hour, 30, FreshnessCurrent},
		{"one nanosecond past 720 hours", staleAt.Add(time.Nanosecond), 720*time.Hour + time.Nanosecond, 30, FreshnessStale},
		{"same wall time 30 dates later", time.Date(2026, 11, 30, 12, 0, 0, 0, zone), 721 * time.Hour, 30, FreshnessStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if elapsed := tc.now.Sub(basis); elapsed != tc.elapsed {
				t.Fatalf("fixture elapsed %s, want %s", elapsed, tc.elapsed)
			}
			got := JudgeFreshness(tc.now, in)
			if !got.AgeKnown || got.AgeDays != tc.days || got.State != tc.state || !got.StaleAt.Equal(staleAt) {
				t.Fatalf("after %s: judgement = %+v, want %s at %d days with stale_at=%s", tc.elapsed, got, tc.state, tc.days, staleAt)
			}
		})
	}
}

// Requirements R10: the same rule decides whether the last failure is written
// out in `price status`, `doctor` and the health page.
func TestJudgeFreshnessFailureRule(t *testing.T) {
	basis := pricingTime("2026-12-20T09:10:02Z")
	now := freshnessNow
	for _, test := range []struct {
		name   string
		in     PriceFreshnessInputs
		counts bool
	}{
		{"later failure", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation, LastUpdateOutcome: UpdateOutcomeFailed, LastUpdateAt: basis.Add(time.Nanosecond)}, true},
		{"failure at the basis instant was superseded", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation, LastUpdateOutcome: UpdateOutcomeFailed, LastUpdateAt: basis}, false},
		{"older failure was superseded", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation, LastUpdateOutcome: UpdateOutcomeFailed, LastUpdateAt: basis.Add(-time.Hour)}, false},
		{"failure without a usable time", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation, LastUpdateOutcome: UpdateOutcomeFailed}, true},
		{"success", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation, LastUpdateOutcome: UpdateOutcomeSucceeded, LastUpdateAt: basis.Add(time.Hour)}, false},
		{"nothing recorded", PriceFreshnessInputs{BasisAt: basis, AgeBasis: FreshnessBasisOnlineConfirmation}, false},
		{"missing basis counts any failure", PriceFreshnessInputs{LastUpdateOutcome: UpdateOutcomeFailed, LastUpdateAt: basis.Add(-time.Hour)}, true},
		{"missing basis without a failure", PriceFreshnessInputs{LastUpdateOutcome: UpdateOutcomeSucceeded}, false},
		{"future basis counts an older failure", PriceFreshnessInputs{BasisAt: now.Add(time.Hour), AgeBasis: FreshnessBasisContentLowerBound, LastUpdateOutcome: UpdateOutcomeFailed, LastUpdateAt: now.Add(-time.Hour)}, true},
		{"future basis without a failure", PriceFreshnessInputs{BasisAt: now.Add(time.Hour), AgeBasis: FreshnessBasisContentLowerBound}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := JudgeFreshness(now, test.in).FailureShown; got != test.counts {
				t.Fatalf("FailureShown = %t, want %t", got, test.counts)
			}
		})
	}
}

// The renderer unit samples of ux/cli.md (architecture B2, case 1): there is no
// command that can produce them, so the pure functions are fed the inputs.
func TestCatalogFreshnessWithoutAnAgeBasisIsUnknown(t *testing.T) {
	facts := PriceFreshnessFacts{Present: true, Recognizable: true, ContentSHA256: strings.Repeat("a", 64),
		LastUpdate: PriceUpdateAttempt{Outcome: UpdateOutcomeNone}}
	got := CatalogFreshness(freshnessNow, facts)
	if got.State != FreshnessUnknown || got.UnknownReason != FreshnessUnknownTimeMissing || got.Basis != FreshnessBasisNone ||
		got.AgeKnown || got.FailureShown || got.AgeIsLowerBound {
		t.Fatalf("no basis = %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"state":"unknown","unknown_reason":"time_missing","basis":"none","basis_at":null,"confirmed_online_at":null,` +
		`"confirmation_source":null,"first_seen_at":null,"stale_after_days":30,"age_days":null,"age_is_lower_bound":false,` +
		`"stale_at":null,"last_update":{"outcome":"none"}}`
	if string(encoded) != want {
		t.Fatalf("json = %s\nwant   %s", encoded, want)
	}
	// With a failure: the sample of ux/cli.md "time-missing-failed".
	facts.LastUpdate = PriceUpdateAttempt{Outcome: UpdateOutcomeFailed, At: pricingTime("2026-12-31T23:30:00Z"), Acquisition: "download", ErrorClass: "network"}
	got = CatalogFreshness(freshnessNow, facts)
	if got.State != FreshnessUnknown || !got.FailureShown {
		t.Fatalf("failed no-basis sample = %+v", got)
	}
	encoded, err = json.Marshal(got)
	if err != nil || !strings.HasSuffix(string(encoded), `"last_update":{"outcome":"failed","at":"2026-12-31T23:30:00Z","acquisition":"download","error_class":"network"}}`) {
		t.Fatalf("json = %s, %v", encoded, err)
	}
}

func TestCatalogFreshnessUnavailableOnlyKeepsStateThresholdAndLastUpdate(t *testing.T) {
	got := CatalogFreshness(freshnessNow, PriceFreshnessFacts{LastUpdate: PriceUpdateAttempt{Outcome: UpdateOutcomeNone}})
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"state":"unavailable","basis":null,"basis_at":null,"confirmed_online_at":null,"confirmation_source":null,` +
		`"first_seen_at":null,"stale_after_days":30,"age_days":null,"age_is_lower_bound":null,"stale_at":null,"last_update":{"outcome":"none"}}`
	if string(encoded) != want {
		t.Fatalf("json = %s\nwant   %s", encoded, want)
	}
}

func TestFreshnessJSONMatchesTheDocumentedSpecimens(t *testing.T) {
	bundled := CatalogFreshness(freshnessNow, PriceFreshnessFacts{Present: true, Recognizable: true,
		ConfirmedAt: pricingTime("2026-11-30T14:26:17Z"), ConfirmationSource: ConfirmationBundledSnapshot,
		FirstSeenAt: pricingTime("2026-11-30T14:26:17Z"),
		LastUpdate: PriceUpdateAttempt{Outcome: UpdateOutcomeFailed, At: pricingTime("2027-01-07T11:30:05Z"),
			Acquisition: "download", ErrorClass: "network"}})
	encoded, err := json.Marshal(bundled)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"state":"stale","basis":"online_confirmation","basis_at":"2026-11-30T14:26:17Z",` +
		`"confirmed_online_at":"2026-11-30T14:26:17Z","confirmation_source":"bundled_snapshot","first_seen_at":"2026-11-30T14:26:17Z",` +
		`"stale_after_days":30,"age_days":37,"age_is_lower_bound":false,"stale_at":"2026-12-30T14:26:17Z",` +
		`"last_update":{"outcome":"failed","at":"2027-01-07T11:30:05Z","acquisition":"download","error_class":"network"}}`
	if string(encoded) != want {
		t.Fatalf("json = %s\nwant   %s", encoded, want)
	}
	// A failure with no usable time is `at: null`, never omitted.
	noTime, err := json.Marshal(PriceUpdateAttempt{Outcome: UpdateOutcomeFailed, Acquisition: "download", ErrorClass: "http_status"})
	if err != nil || string(noTime) != `{"outcome":"failed","at":null,"acquisition":"download","error_class":"http_status"}` {
		t.Fatalf("last_update without a time = %s, %v", noTime, err)
	}
}

// ---------------------------------------------------------------- scenarios

// freshnessRig drives a real service on an isolated state directory with an
// injected clock and an injected HTTP transport. No test here reaches the
// network or the wall clock.
type freshnessRig struct {
	t        *testing.T
	service  *Service
	now      time.Time
	requests int
}

func newFreshnessRig(t *testing.T) *freshnessRig {
	t.Helper()
	rig := &freshnessRig{t: t, now: freshnessNow}
	rig.service = New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	rig.service.Now = func() time.Time { return rig.now }
	return rig
}

func (r *freshnessRig) at(raw string) *freshnessRig {
	r.now = pricingTime(raw)
	return r
}

func freshnessBody(t *testing.T, model string) string {
	t.Helper()
	return validModelsDevFixture(t, fmt.Sprintf(`{"openai":{"models":{%q:{"cost":{"input":2,"output":10}}}}}`, model))
}

func (r *freshnessRig) client(respond func() (*http.Response, error)) *http.Client {
	return &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		r.requests++
		return respond()
	})}
}

func (r *freshnessRig) download(body string) {
	r.t.Helper()
	client := r.client(func() (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err != nil {
		r.t.Fatalf("download at %s: %v", r.now, err)
	}
}

func (r *freshnessRig) failDownload(status int) {
	r.t.Helper()
	client := r.client(func() (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d failure", status), Body: io.NopCloser(strings.NewReader("no")), Header: make(http.Header)}, nil
	})
	if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err == nil {
		r.t.Fatal("download unexpectedly succeeded")
	}
}

func (r *freshnessRig) failNetwork() {
	r.t.Helper()
	client := r.client(func() (*http.Response, error) { return nil, errors.New("dial tcp: no route to host") })
	if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err == nil {
		r.t.Fatal("download unexpectedly succeeded")
	}
}

// importFile imports a local snapshot. The client would fail loudly if the
// import ever tried to download.
func (r *freshnessRig) importFile(body string) {
	r.t.Helper()
	path := filepath.Join(r.t.TempDir(), "models.dev.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		r.t.Fatal(err)
	}
	before := r.requests
	client := r.client(func() (*http.Response, error) { return nil, errors.New("a file import must not download") })
	if _, err := r.service.UpdateModelsDev(context.Background(), path, client); err != nil {
		r.t.Fatalf("file import at %s: %v", r.now, err)
	}
	if r.requests != before {
		r.t.Fatalf("file import made %d HTTP calls", r.requests-before)
	}
}

func (r *freshnessRig) exec(query string, args ...any) {
	r.t.Helper()
	if _, err := r.service.Store.DB.ExecContext(context.Background(), query, args...); err != nil {
		r.t.Fatalf("%s: %v", query, err)
	}
}

func (r *freshnessRig) setting(key string) (string, bool) {
	r.t.Helper()
	value, found, err := readSetting(context.Background(), r.service.Store.DB, key)
	if err != nil {
		r.t.Fatal(err)
	}
	return value, found
}

func (r *freshnessRig) servingRevision() int64 {
	r.t.Helper()
	var revision int64
	if err := r.service.Store.DB.QueryRow("SELECT revision FROM serving_generation WHERE singleton=1").Scan(&revision); err != nil {
		r.t.Fatal(err)
	}
	return revision
}

func (r *freshnessRig) facts() PriceFreshnessFacts {
	r.t.Helper()
	facts, err := ReadPriceFreshnessFacts(context.Background(), r.service.Store.DB)
	if err != nil {
		r.t.Fatal(err)
	}
	return facts
}

type freshnessWant struct {
	state       FreshnessState
	reason      string
	days        int
	ageUnknown  bool
	lowerBound  bool
	basis       FreshnessBasis
	basisAt     string
	confirmedAt string
	source      string
	firstSeen   string
	staleAt     string
	last        PriceUpdateAttempt
	failure     bool
}

func requireFreshness(t *testing.T, got Freshness, want freshnessWant) {
	t.Helper()
	instant := func(raw string) time.Time {
		if raw == "" {
			return time.Time{}
		}
		return pricingTime(raw)
	}
	problems := []string{}
	check := func(name string, ok bool, got, want any) {
		if !ok {
			problems = append(problems, fmt.Sprintf("%s = %v, want %v", name, got, want))
		}
	}
	check("state", got.State == want.state, got.State, want.state)
	check("unknown_reason", got.UnknownReason == want.reason, got.UnknownReason, want.reason)
	check("basis", got.Basis == want.basis, got.Basis, want.basis)
	check("age known", got.AgeKnown == !want.ageUnknown, got.AgeKnown, !want.ageUnknown)
	check("age_days", want.ageUnknown || got.AgeDays == want.days, got.AgeDays, want.days)
	check("age_is_lower_bound", got.AgeIsLowerBound == want.lowerBound, got.AgeIsLowerBound, want.lowerBound)
	check("basis_at", got.BasisAt.Equal(instant(want.basisAt)), got.BasisAt, want.basisAt)
	check("confirmed_online_at", got.ConfirmedOnlineAt.Equal(instant(want.confirmedAt)), got.ConfirmedOnlineAt, want.confirmedAt)
	check("confirmation_source", got.ConfirmationSource == want.source, got.ConfirmationSource, want.source)
	check("first_seen_at", got.FirstSeenAt.Equal(instant(want.firstSeen)), got.FirstSeenAt, want.firstSeen)
	check("stale_at", got.StaleAt.Equal(instant(want.staleAt)), got.StaleAt, want.staleAt)
	check("last_update", got.LastUpdate == want.last, got.LastUpdate, want.last)
	check("failure shown", got.FailureShown == want.failure, got.FailureShown, want.failure)
	check("stale_after_days", got.StaleAfterDays == 30, got.StaleAfterDays, 30)
	if len(problems) > 0 {
		t.Fatalf("freshness mismatch:\n  %s\ngot %+v", strings.Join(problems, "\n  "), got)
	}
}

func none() PriceUpdateAttempt { return PriceUpdateAttempt{Outcome: UpdateOutcomeNone} }

func attempt(outcome, at, acquisition, class string) PriceUpdateAttempt {
	result := PriceUpdateAttempt{Outcome: outcome, Acquisition: acquisition, ErrorClass: class}
	if at != "" {
		result.At = pricingTime(at)
	}
	return result
}

// F-PRICING-2 (requirements): every source scenario at 2027-01-07T12:00:00Z,
// driven through the real update path on a fresh state, so a scenario's records
// are what `price update` writes and not hand-made rows. Each also checks that
// the freshness reader and the baseline pricing read pick the same catalog.
func TestPriceFreshnessScenarios(t *testing.T) {
	const bundledAt = "2026-11-30T14:26:17Z"
	for _, test := range []struct {
		name string
		seed func(t *testing.T, r *freshnessRig)
		want freshnessWant
	}{
		{"bundled snapshot", func(t *testing.T, r *freshnessRig) {
			r.at(bundledAt).importBundled()
		}, freshnessWant{state: FreshnessStale, days: 37, basis: FreshnessBasisOnlineConfirmation, basisAt: bundledAt,
			confirmedAt: bundledAt, source: ConfirmationBundledSnapshot, firstSeen: bundledAt, staleAt: "2026-12-30T14:26:17Z", last: none()}},
		{"bundled snapshot never imported into the state", func(t *testing.T, r *freshnessRig) {},
			freshnessWant{state: FreshnessStale, days: 37, basis: FreshnessBasisOnlineConfirmation, basisAt: bundledAt,
				confirmedAt: bundledAt, source: ConfirmationBundledSnapshot, firstSeen: bundledAt, staleAt: "2026-12-30T14:26:17Z", last: none()}},
		{"download", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessCurrent, days: 18, basis: FreshnessBasisOnlineConfirmation, basisAt: "2026-12-20T09:10:02Z",
			confirmedAt: "2026-12-20T09:10:02Z", source: ConfirmationDownload, firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-01-19T09:10:02Z",
			last: attempt("succeeded", "2026-12-20T09:10:02Z", "download", "")}},
		{"same content downloaded again", func(t *testing.T, r *freshnessRig) {
			r.at("2026-11-01T08:00:00Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-07T11:00:00Z").download(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessCurrent, days: 0, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-07T11:00:00Z",
			confirmedAt: "2027-01-07T11:00:00Z", source: ConfirmationDownload, firstSeen: "2026-11-01T08:00:00Z", staleAt: "2027-02-06T11:00:00Z",
			last: attempt("succeeded", "2027-01-07T11:00:00Z", "download", "")}},
		{"file import", func(t *testing.T, r *freshnessRig) {
			r.at("2027-01-04T18:00:41Z").importFile(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessUnverified, days: 2, lowerBound: true, basis: FreshnessBasisContentLowerBound, basisAt: "2027-01-04T18:00:41Z",
			firstSeen: "2027-01-04T18:00:41Z", staleAt: "2027-02-03T18:00:41Z", last: attempt("succeeded", "2027-01-04T18:00:41Z", "file", "")}},
		{"file import of confirmed content", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-06T10:00:00Z").importFile(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessCurrent, days: 18, basis: FreshnessBasisOnlineConfirmation, basisAt: "2026-12-20T09:10:02Z",
			confirmedAt: "2026-12-20T09:10:02Z", source: ConfirmationDownload, firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-01-19T09:10:02Z",
			last: attempt("succeeded", "2027-01-06T10:00:00Z", "file", "")}},
		{"repeated file import", func(t *testing.T, r *freshnessRig) {
			r.at("2026-11-20T07:00:00Z").importFile(freshnessBody(t, "alpha"))
			r.at("2027-01-07T08:00:00Z").importFile(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessStale, days: 48, lowerBound: true, basis: FreshnessBasisContentLowerBound, basisAt: "2026-11-20T07:00:00Z",
			firstSeen: "2026-11-20T07:00:00Z", staleAt: "2026-12-20T07:00:00Z", last: attempt("succeeded", "2027-01-07T08:00:00Z", "file", "")}},
		{"failed update of the bundled snapshot", func(t *testing.T, r *freshnessRig) {
			r.at("2027-01-07T11:30:05Z").failNetwork()
		}, freshnessWant{state: FreshnessStale, days: 37, basis: FreshnessBasisOnlineConfirmation, basisAt: bundledAt,
			confirmedAt: bundledAt, source: ConfirmationBundledSnapshot, firstSeen: bundledAt, staleAt: "2026-12-30T14:26:17Z",
			last: attempt("failed", "2027-01-07T11:30:05Z", "download", "network"), failure: true}},
		{"failed update within the window", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-07T11:30:05Z").failNetwork()
		}, freshnessWant{state: FreshnessCurrent, days: 18, basis: FreshnessBasisOnlineConfirmation, basisAt: "2026-12-20T09:10:02Z",
			confirmedAt: "2026-12-20T09:10:02Z", source: ConfirmationDownload, firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-01-19T09:10:02Z",
			last: attempt("failed", "2027-01-07T11:30:05Z", "download", "network"), failure: true}},
		{"failed update over a lower bound", func(t *testing.T, r *freshnessRig) {
			r.at("2027-01-04T18:00:41Z").importFile(freshnessBody(t, "alpha"))
			r.at("2027-01-07T11:30:05Z").failNetwork()
		}, freshnessWant{state: FreshnessUnverified, days: 2, lowerBound: true, basis: FreshnessBasisContentLowerBound, basisAt: "2027-01-04T18:00:41Z",
			firstSeen: "2027-01-04T18:00:41Z", staleAt: "2027-02-03T18:00:41Z", last: attempt("failed", "2027-01-07T11:30:05Z", "download", "network"), failure: true}},
		{"exactly one day", func(t *testing.T, r *freshnessRig) {
			r.at("2027-01-06T10:00:00Z").download(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessCurrent, days: 1, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-06T10:00:00Z",
			confirmedAt: "2027-01-06T10:00:00Z", source: ConfirmationDownload, firstSeen: "2027-01-06T10:00:00Z", staleAt: "2027-02-05T10:00:00Z",
			last: attempt("succeeded", "2027-01-06T10:00:00Z", "download", "")}},
		{"exactly one day with a failed update", func(t *testing.T, r *freshnessRig) {
			r.at("2027-01-06T10:00:00Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-07T11:30:05Z").failNetwork()
		}, freshnessWant{state: FreshnessCurrent, days: 1, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-06T10:00:00Z",
			confirmedAt: "2027-01-06T10:00:00Z", source: ConfirmationDownload, firstSeen: "2027-01-06T10:00:00Z", staleAt: "2027-02-05T10:00:00Z",
			last: attempt("failed", "2027-01-07T11:30:05Z", "download", "network"), failure: true}},
		{"failure record without a time", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-07T02:00:00Z").download(freshnessBody(t, "alpha"))
			r.exec(`UPDATE settings SET value=? WHERE key=?`, `{"acquisition":"download","outcome":"failed","error_class":"http_status"}`, priceUpdateLastAttemptKey)
		}, freshnessWant{state: FreshnessCurrent, days: 0, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-07T02:00:00Z",
			confirmedAt: "2027-01-07T02:00:00Z", source: ConfirmationDownload, firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-02-06T02:00:00Z",
			last: attempt("failed", "", "download", "http_status"), failure: true}},
		{"data from before AgentDeck kept confirmations", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-30T16:00:00Z").importFile(freshnessBody(t, "alpha"))
			r.exec(`DELETE FROM settings WHERE key=? OR key LIKE ?`, priceUpdateLastAttemptKey, priceConfirmedOnlineKeyPrefix+"%")
		}, freshnessWant{state: FreshnessUnverified, days: 7, lowerBound: true, basis: FreshnessBasisContentLowerBound, basisAt: "2026-12-30T16:00:00Z",
			firstSeen: "2026-12-30T16:00:00Z", staleAt: "2027-01-29T16:00:00Z", last: none()}},
		{"confirmation later than this Mac's clock", func(t *testing.T, r *freshnessRig) {
			r.at("2027-02-01T00:00:00Z").download(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessUnknown, reason: FreshnessUnknownTimeInFuture, ageUnknown: true, basis: FreshnessBasisOnlineConfirmation,
			basisAt: "2027-02-01T00:00:00Z", confirmedAt: "2027-02-01T00:00:00Z", source: ConfirmationDownload, firstSeen: "2027-02-01T00:00:00Z",
			last: attempt("succeeded", "2027-02-01T00:00:00Z", "download", "")}},
		{"first seen later than this Mac's clock with a failed update", func(t *testing.T, r *freshnessRig) {
			r.at("2027-02-01T00:00:00Z").importFile(freshnessBody(t, "alpha"))
			r.at("2027-01-07T11:30:05Z").failNetwork()
		}, freshnessWant{state: FreshnessUnknown, reason: FreshnessUnknownTimeInFuture, ageUnknown: true, lowerBound: true, basis: FreshnessBasisContentLowerBound,
			basisAt: "2027-02-01T00:00:00Z", firstSeen: "2027-02-01T00:00:00Z", last: attempt("failed", "2027-01-07T11:30:05Z", "download", "network"), failure: true}},
		{"alternating sources, file B downloaded again as A", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-05T12:00:00Z").importFile(freshnessBody(t, "beta"))
			r.at("2027-01-07T09:00:00Z").download(freshnessBody(t, "alpha"))
		}, freshnessWant{state: FreshnessCurrent, days: 0, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-07T09:00:00Z",
			confirmedAt: "2027-01-07T09:00:00Z", source: ConfirmationDownload, firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-02-06T09:00:00Z",
			last: attempt("succeeded", "2027-01-07T09:00:00Z", "download", "")}},
		{"alternating sources while file B is current", func(t *testing.T, r *freshnessRig) {
			r.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
			r.at("2027-01-05T12:00:00Z").importFile(freshnessBody(t, "beta"))
		}, freshnessWant{state: FreshnessUnverified, days: 2, lowerBound: true, basis: FreshnessBasisContentLowerBound, basisAt: "2027-01-05T12:00:00Z",
			firstSeen: "2027-01-05T12:00:00Z", staleAt: "2027-02-04T12:00:00Z", last: attempt("succeeded", "2027-01-05T12:00:00Z", "file", "")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newFreshnessRig(t)
			test.seed(t, rig)
			rig.at("2027-01-07T12:00:00Z")
			got, recognizable, err := rig.service.PriceFreshness(context.Background())
			if err != nil || !recognizable {
				t.Fatalf("PriceFreshness = %v, %t, %v", got, recognizable, err)
			}
			requireFreshness(t, got, test.want)
			rig.requireSelectionAgrees()
		})
	}
}

func (r *freshnessRig) importBundled() {
	r.t.Helper()
	if err := r.service.ImportBundledCatalog(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// requireSelectionAgrees asserts the two current-catalog selections choose the
// same content: the freshness reader (catalog-level fields only) and the
// baseline pricing read behind `price status`.
func (r *freshnessRig) requireSelectionAgrees() {
	r.t.Helper()
	facts := r.facts()
	status, err := r.service.PriceStatus(context.Background())
	if err != nil {
		r.t.Fatalf("price status: %v", err)
	}
	if !facts.Recognizable || status["content_sha256"] != facts.ContentSHA256 {
		r.t.Fatalf("selections disagree: freshness %q (recognizable=%t), price status %q", facts.ContentSHA256, facts.Recognizable, status["content_sha256"])
	}
	fromStatus, ok := status["freshness"].(Freshness)
	if !ok {
		r.t.Fatalf("price status carries no freshness: %#v", status["freshness"])
	}
	if fromFacts := CatalogFreshness(r.now, facts); fromStatus != fromFacts {
		r.t.Fatalf("price status freshness %+v differs from the facts' %+v", fromStatus, fromFacts)
	}
}

// A same-content download writes its records after the activation function has
// restored the serving revision, so the revision moves and a running App sees
// the new confirmation (architecture B1, "写入位置").
func TestSameContentDownloadAdvancesTheServingRevision(t *testing.T) {
	rig := newFreshnessRig(t)
	body := freshnessBody(t, "alpha")
	rig.at("2026-12-20T09:10:02Z").download(body)
	published := rig.servingRevision()
	rig.at("2027-01-07T11:00:00Z").download(body)
	if got := rig.servingRevision(); got <= published {
		t.Fatalf("serving revision after the same-content download = %d, want more than %d", got, published)
	}
	if value, _ := rig.setting(priceConfirmedOnlineKeyPrefix + hash([]byte(body))); value != "2027-01-07T11:00:00Z" {
		t.Fatalf("confirmation = %q", value)
	}
	// The activation time still moved to the new download, so the selection path
	// under test really was the same-selection one.
	if value, _ := rig.setting(activePriceCatalogTimeKey); value != "2027-01-07T11:00:00Z" {
		t.Fatalf("activation time = %q", value)
	}
}

func TestPriceUpdateRecordsWhatItDid(t *testing.T) {
	body := freshnessBody(t, "alpha")
	digest := hash([]byte(body))
	t.Run("a download records the confirmation and the attempt together", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.at("2026-12-20T09:10:02Z").download(body)
		if value, _ := rig.setting(priceConfirmedOnlineKeyPrefix + digest); value != "2026-12-20T09:10:02Z" {
			t.Fatalf("confirmation = %q", value)
		}
		raw, _ := rig.setting(priceUpdateLastAttemptKey)
		if raw != `{"at":"2026-12-20T09:10:02Z","acquisition":"download","outcome":"succeeded"}` {
			t.Fatalf("attempt = %s", raw)
		}
	})
	t.Run("a file import records the attempt and never a confirmation", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.at("2026-12-20T09:10:02Z").download(body)
		rig.at("2027-01-06T10:00:00Z").importFile(body)
		if value, _ := rig.setting(priceConfirmedOnlineKeyPrefix + digest); value != "2026-12-20T09:10:02Z" {
			t.Fatalf("a file import changed the confirmation to %q", value)
		}
		if raw, _ := rig.setting(priceUpdateLastAttemptKey); raw != `{"at":"2027-01-06T10:00:00Z","acquisition":"file","outcome":"succeeded"}` {
			t.Fatalf("attempt = %s", raw)
		}
		other := newFreshnessRig(t)
		other.at("2027-01-04T18:00:41Z").importFile(body)
		var keys int
		if err := other.service.Store.DB.QueryRow(`SELECT COUNT(*) FROM settings WHERE key LIKE ?`, priceConfirmedOnlineKeyPrefix+"%").Scan(&keys); err != nil || keys != 0 {
			t.Fatalf("file import left %d confirmation keys, err %v", keys, err)
		}
	})
	t.Run("a failure keeps the catalog and records its class, never its text", func(t *testing.T) {
		for _, test := range []struct {
			name  string
			fail  func(r *freshnessRig)
			class string
		}{
			{"network", func(r *freshnessRig) { r.failNetwork() }, "network"},
			{"server status", func(r *freshnessRig) { r.failDownload(http.StatusNotFound) }, "http_status"},
			{"malformed catalog", func(r *freshnessRig) {
				client := r.client(func() (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`[]`)), Header: make(http.Header)}, nil
				})
				if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err == nil {
					t.Fatal("malformed catalog accepted")
				}
			}, "invalid_catalog"},
			{"oversized response", func(r *freshnessRig) {
				client := r.client(func() (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(&repeatedByteReader{remaining: priceCatalogMaxBytes + 1}), Header: make(http.Header)}, nil
				})
				if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err == nil || err.Error() != fmt.Sprintf("price update: response exceeds %d bytes", priceCatalogMaxBytes) {
					t.Fatalf("oversized response error = %v", err)
				}
			}, "invalid_catalog"},
			{"storage", func(r *freshnessRig) {
				r.exec(`CREATE TRIGGER refuse_catalogs BEFORE INSERT ON price_catalogs BEGIN SELECT RAISE(ABORT,'refused'); END`)
				client := r.client(func() (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
				})
				if _, err := r.service.UpdateModelsDev(context.Background(), "", client); err == nil {
					t.Fatal("import unexpectedly succeeded")
				}
			}, "storage"},
		} {
			t.Run(test.name, func(t *testing.T) {
				rig := newFreshnessRig(t)
				rig.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "beta"))
				before, err := rig.service.PriceHistory(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				rig.at("2027-01-07T11:30:05Z")
				test.fail(rig)
				after, err := rig.service.PriceHistory(context.Background())
				if err != nil || fmt.Sprint(after) != fmt.Sprint(before) {
					t.Fatalf("a failed update changed the catalogs: %v -> %v, %v", before, after, err)
				}
				raw, _ := rig.setting(priceUpdateLastAttemptKey)
				want := fmt.Sprintf(`{"at":"2027-01-07T11:30:05Z","acquisition":"download","outcome":"failed","error_class":%q}`, test.class)
				if raw != want {
					t.Fatalf("attempt = %s, want %s", raw, want)
				}
				if value, _ := rig.setting(priceConfirmedOnlineKeyPrefix + hash([]byte(freshnessBody(t, "beta")))); value != "2026-12-20T09:10:02Z" {
					t.Fatalf("a failure moved the earlier confirmation to %q", value)
				}
			})
		}
	})
	t.Run("an unreadable file is a failed file attempt", func(t *testing.T) {
		rig := newFreshnessRig(t).at("2027-01-07T11:30:05Z")
		if _, err := rig.service.UpdateModelsDev(context.Background(), filepath.Join(t.TempDir(), "missing.json"), nil); err == nil {
			t.Fatal("a missing file was imported")
		}
		if raw, _ := rig.setting(priceUpdateLastAttemptKey); raw != `{"at":"2027-01-07T11:30:05Z","acquisition":"file","outcome":"failed","error_class":"storage"}` {
			t.Fatalf("attempt = %s", raw)
		}
	})
}

func TestPriceUpdateRecordsInvalidCatalogForBadFiles(t *testing.T) {
	for _, tc := range []struct {
		name, filename, contents, wantError string
		size                                int64
	}{
		{"corrupt gzip", "snapshot.json.gz", "not a gzip snapshot", "gzip: invalid header", 0},
		{"malformed JSON", "snapshot.json", "{", "unexpected end of JSON input", 0},
		{"oversized snapshot", "snapshot.json", "", "models.dev snapshot exceeds size limit", priceCatalogMaxBytes + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newFreshnessRig(t).at("2027-01-07T11:30:05Z")
			file := filepath.Join(t.TempDir(), tc.filename)
			if err := os.WriteFile(file, []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.size != 0 {
				if err := os.Truncate(file, tc.size); err != nil {
					t.Fatal(err)
				}
			}
			client := rig.client(func() (*http.Response, error) {
				t.Fatal("file import attempted a download")
				return nil, nil
			})
			if _, err := rig.service.UpdateModelsDev(context.Background(), file, client); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("file import error = %v, want %q", err, tc.wantError)
			}
			const want = `{"at":"2027-01-07T11:30:05Z","acquisition":"file","outcome":"failed","error_class":"invalid_catalog"}`
			if raw, _ := rig.setting(priceUpdateLastAttemptKey); raw != want {
				t.Fatalf("attempt = %s, want %s", raw, want)
			}
		})
	}
}

func TestPriceUpdateRecordsFailureAfterCancellation(t *testing.T) {
	rig := newFreshnessRig(t)
	body := freshnessBody(t, "alpha")
	rig.at("2026-12-20T09:10:02Z").download(body)
	rig.at("2027-01-07T11:30:05Z")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})}
	if _, err := rig.service.UpdateModelsDev(ctx, "", client); !errors.Is(err, context.Canceled) {
		t.Fatalf("update error = %v, want context.Canceled", err)
	}
	const want = `{"at":"2027-01-07T11:30:05Z","acquisition":"download","outcome":"failed","error_class":"network"}`
	if raw, _ := rig.setting(priceUpdateLastAttemptKey); raw != want {
		t.Fatalf("attempt after cancellation = %s, want %s", raw, want)
	}
	if value, _ := rig.setting(priceConfirmedOnlineKeyPrefix + hash([]byte(body))); value != "2026-12-20T09:10:02Z" {
		t.Fatalf("cancellation moved the earlier confirmation to %q", value)
	}
}

// The original error is what the caller sees even when the failure record
// itself cannot be written.
func TestPriceUpdateFailureStillReturnsTheOriginalErrorWhenTheRecordCannotBeWritten(t *testing.T) {
	rig := newFreshnessRig(t).at("2027-01-07T11:30:05Z")
	rig.exec(`CREATE TRIGGER refuse_settings BEFORE INSERT ON settings WHEN NEW.key='price_update_last_attempt' BEGIN SELECT RAISE(ABORT,'refused'); END`)
	rig.failDownload(http.StatusNotFound)
	if _, found := rig.setting(priceUpdateLastAttemptKey); found {
		t.Fatal("the failure record was written despite the refusing trigger")
	}
}

// Importing a file whose bytes are the bundled snapshot's own keeps the
// snapshot's confirmation instead of falling back to a lower bound (B2).
func TestFileImportOfTheBundledSnapshotBytesKeepsTheBundledConfirmation(t *testing.T) {
	rig := newFreshnessRig(t)
	body := freshnessBody(t, "alpha")
	original := bundledModelsDev
	changed, err := original()
	if err != nil {
		t.Fatal(err)
	}
	changed.origin.ContentSHA256 = hash([]byte(body))
	bundledModelsDev = func() (compiledBillingCatalog, error) { return changed, nil }
	t.Cleanup(func() { bundledModelsDev = original })
	const bundledAt = "2026-11-30T14:26:17Z"

	rig.at("2027-01-05T08:00:00Z").importFile(body)
	rig.at("2027-01-07T12:00:00Z")
	got, recognizable, err := rig.service.PriceFreshness(context.Background())
	if err != nil || !recognizable {
		t.Fatal(got, recognizable, err)
	}
	requireFreshness(t, got, freshnessWant{state: FreshnessStale, days: 37, basis: FreshnessBasisOnlineConfirmation, basisAt: bundledAt,
		confirmedAt: bundledAt, source: ConfirmationBundledSnapshot, firstSeen: bundledAt, staleAt: "2026-12-30T14:26:17Z",
		last: attempt("succeeded", "2027-01-05T08:00:00Z", "file", "")})
	if _, found := rig.setting(priceConfirmedOnlineKeyPrefix + hash([]byte(body))); found {
		t.Fatal("the file import wrote a confirmation key")
	}
	rig.requireSelectionAgrees()

	// An earlier download of these same bytes cannot replace the bundled
	// confirmation, even though the attempt is recorded.
	rig.at("2026-11-29T08:00:00Z").download(body)
	rig.at("2027-01-07T12:00:00Z")
	got, recognizable, err = rig.service.PriceFreshness(context.Background())
	if err != nil || !recognizable {
		t.Fatal(got, recognizable, err)
	}
	requireFreshness(t, got, freshnessWant{state: FreshnessStale, days: 37, basis: FreshnessBasisOnlineConfirmation, basisAt: bundledAt,
		confirmedAt: bundledAt, source: ConfirmationBundledSnapshot, firstSeen: bundledAt, staleAt: "2026-12-30T14:26:17Z",
		last: attempt("succeeded", "2026-11-29T08:00:00Z", "download", "")})

	// A download of the same bytes confirms later than the snapshot, and wins.
	rig.at("2027-01-07T09:00:00Z").download(body)
	rig.at("2027-01-07T12:00:00Z")
	got, _, err = rig.service.PriceFreshness(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireFreshness(t, got, freshnessWant{state: FreshnessCurrent, days: 0, basis: FreshnessBasisOnlineConfirmation, basisAt: "2027-01-07T09:00:00Z",
		confirmedAt: "2027-01-07T09:00:00Z", source: ConfirmationDownload, firstSeen: bundledAt, staleAt: "2027-02-06T09:00:00Z",
		last: attempt("succeeded", "2027-01-07T09:00:00Z", "download", "")})

	// Different bytes are not the snapshot: a lower bound, until a download
	// confirms them.
	other := newFreshnessRig(t)
	other.at("2027-01-05T08:00:00Z").importFile(freshnessBody(t, "beta"))
	other.at("2027-01-07T12:00:00Z")
	got, _, err = other.service.PriceFreshness(context.Background())
	if err != nil || got.State != FreshnessUnverified || !got.AgeIsLowerBound || got.ConfirmationSource != "" {
		t.Fatalf("different bytes = %+v, %v", got, err)
	}
	other.at("2027-01-07T10:00:00Z").download(freshnessBody(t, "beta"))
	other.at("2027-01-07T12:00:00Z")
	got, _, err = other.service.PriceFreshness(context.Background())
	if err != nil || got.State != FreshnessCurrent || got.ConfirmationSource != ConfirmationDownload || !got.BasisAt.Equal(pricingTime("2027-01-07T10:00:00Z")) {
		t.Fatalf("after the download = %+v, %v", got, err)
	}
}

func TestFreshnessIgnoresAConfirmationItCannotParse(t *testing.T) {
	rig := newFreshnessRig(t)
	body := freshnessBody(t, "alpha")
	rig.at("2026-12-20T09:10:02Z").download(body)
	rig.exec(`UPDATE settings SET value='not-a-time' WHERE key=?`, priceConfirmedOnlineKeyPrefix+hash([]byte(body)))
	rig.at("2027-01-07T12:00:00Z")
	got, recognizable, err := rig.service.PriceFreshness(context.Background())
	if err != nil || !recognizable {
		t.Fatal(got, recognizable, err)
	}
	requireFreshness(t, got, freshnessWant{state: FreshnessUnverified, days: 18, lowerBound: true, basis: FreshnessBasisContentLowerBound,
		basisAt: "2026-12-20T09:10:02Z", firstSeen: "2026-12-20T09:10:02Z", staleAt: "2027-01-19T09:10:02Z",
		last: attempt("succeeded", "2026-12-20T09:10:02Z", "download", "")})
	// price status still succeeds: the confirmation is outside the pricing read.
	if _, err := rig.service.PriceStatus(context.Background()); err != nil {
		t.Fatalf("price status with an unparsable confirmation: %v", err)
	}
}

func TestFreshnessTreatsUnreadableAttemptRecordsAsAbsentOrTimeless(t *testing.T) {
	rig := newFreshnessRig(t)
	rig.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
	for _, test := range []struct {
		name  string
		value string
		want  PriceUpdateAttempt
	}{
		{"not JSON", `{{`, none()},
		{"unknown outcome", `{"at":"2027-01-07T11:30:05Z","acquisition":"download","outcome":"maybe"}`, none()},
		{"unparsable time", `{"at":"yesterday","acquisition":"download","outcome":"failed","error_class":"network"}`, attempt("failed", "", "download", "network")},
		{"missing time", `{"acquisition":"file","outcome":"succeeded"}`, attempt("succeeded", "", "file", "")},
	} {
		rig.exec(`UPDATE settings SET value=? WHERE key=?`, test.value, priceUpdateLastAttemptKey)
		got := rig.facts().LastUpdate
		if got != test.want {
			t.Fatalf("%s: last update = %+v, want %+v", test.name, got, test.want)
		}
	}
}

// ---------------------------------------------------------------- selection

func (r *freshnessRig) catalog(version, digest, effective, imported string, models ...string) {
	r.t.Helper()
	r.exec(`INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version)
VALUES(?,?,?,?,?,?,?,?,1)`, version, modelsDevKind, ModelsDevURL, "", digest, imported, effective, pricingCurrency)
	for _, model := range models {
		r.exec(`INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES(?,?,?,?,?,?)`,
			version, model, "openai", "2026-12-01T00:00:00Z", `{"input":"1","output":"2"}`, `[]`)
	}
}

func (r *freshnessRig) set(key, value string) {
	r.t.Helper()
	r.exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
}

func (r *freshnessRig) activate(version, at string) {
	r.t.Helper()
	r.set(activePriceCatalogKey, version)
	if at != "-" {
		r.set(activePriceCatalogTimeKey, at)
	}
}

func digestOf(label string) string { return hash([]byte(label)) }

func (r *freshnessRig) statusError() error {
	_, err := r.service.PriceStatus(context.Background())
	return err
}

const timeParseNotATime = `parsing time "not-a-time" as "2006-01-02T15:04:05.999999999Z07:00": cannot parse "not-a-time" as "2006"`

// Architecture B2, "三项分开判断": the freshness reader reads catalog-level
// fields only, parses each time on its own, and chooses the same catalog as
// the baseline whenever the baseline can read at all.
func TestFreshnessFactsSelectTheSameCatalogAsThePricingRead(t *testing.T) {
	const modernAt = "2026-12-05T00:00:00Z" // after the bundled snapshot's retrieval
	const olderAt = "2026-11-01T00:00:00Z"  // before it
	agree := func(t *testing.T, r *freshnessRig, wantDigest string) {
		t.Helper()
		r.requireSelectionAgrees()
		if got := r.facts().ContentSHA256; got != wantDigest {
			t.Fatalf("selected %q, want %q", got, wantDigest)
		}
	}
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	bundled := compiled.origin.ContentSHA256

	t.Run("an orphan activation selects nothing", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), modernAt, modernAt) // no model rows
		rig.catalog("models-dev-b", digestOf("b"), modernAt, modernAt, "m")
		rig.activate("models-dev-a", "garbage") // never read: the catalog has no rows
		rig.set(priceConfirmedOnlineKeyPrefix+digestOf("a"), "2026-12-30T00:00:00Z")
		rig.set(priceConfirmedOnlineKeyPrefix+digestOf("b"), "2027-01-01T00:00:00Z")
		agree(t, rig, digestOf("b"))
		if got := rig.facts().ConfirmedAt; !got.Equal(pricingTime("2027-01-01T00:00:00Z")) {
			t.Fatalf("the orphan's confirmation took part: %s", got)
		}
	})
	t.Run("a missing, empty or zero activation time falls back to imported_at", func(t *testing.T) {
		for _, stamp := range []string{"-", "", "0001-01-01T00:00:00Z"} {
			rig := newFreshnessRig(t)
			rig.catalog("models-dev-a", digestOf("a"), modernAt, modernAt, "m")
			rig.activate("models-dev-a", stamp)
			agree(t, rig, digestOf("a"))
			if err := rig.statusError(); err != nil {
				t.Fatalf("activation %q: price status: %v", stamp, err)
			}
			// With an unusable confirmation the first-seen time is the lower bound.
			rig.set(priceConfirmedOnlineKeyPrefix+digestOf("a"), "not-a-time")
			rig.at("2027-01-07T12:00:00Z")
			got, _, err := rig.service.PriceFreshness(context.Background())
			if err != nil || got.Basis != FreshnessBasisContentLowerBound || !got.BasisAt.Equal(pricingTime(modernAt)) {
				t.Fatalf("activation %q: freshness = %+v, %v", stamp, got, err)
			}
		}
	})
	t.Run("an imported_at older than the snapshot leaves the bundled snapshot current", func(t *testing.T) {
		for _, stamp := range []string{"-", "", "0001-01-01T00:00:00Z"} {
			rig := newFreshnessRig(t)
			rig.catalog("models-dev-a", digestOf("a"), olderAt, olderAt, "m")
			rig.activate("models-dev-a", stamp)
			agree(t, rig, bundled)
		}
	})
	t.Run("an activation time decides the ranking, not imported_at", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), olderAt, olderAt, "m")
		rig.activate("models-dev-a", modernAt)
		agree(t, rig, digestOf("a"))
	})
	t.Run("without an activation the newer catalog wins", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), "2026-12-02T00:00:00Z", "2026-12-02T00:00:00Z", "m")
		rig.catalog("models-dev-b", digestOf("b"), "2026-12-03T00:00:00Z", "2026-12-03T00:00:00Z", "m")
		agree(t, rig, digestOf("b"))
		rig.catalog("models-dev-c", digestOf("c"), "2026-12-03T00:00:00Z", "2026-12-04T00:00:00Z", "m")
		agree(t, rig, digestOf("c"))
	})
	t.Run("a non-empty unparsable activation time on a joinable catalog is not recognizable", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), modernAt, modernAt, "m")
		rig.activate("models-dev-a", "not-a-time")
		facts := rig.facts()
		if facts.Recognizable || !facts.Present {
			t.Fatalf("facts = %+v", facts)
		}
		if err := rig.statusError(); err == nil || err.Error() != timeParseNotATime {
			t.Fatalf("price status error = %v", err)
		}
		if _, recognizable, err := rig.service.PriceFreshness(context.Background()); err != nil || recognizable {
			t.Fatalf("PriceFreshness recognizable=%t err=%v", recognizable, err)
		}
	})
	t.Run("two candidates with an unparsable time the ranking needs are not recognizable", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), modernAt, modernAt, "m")
		rig.catalog("models-dev-b", digestOf("b"), modernAt, "not-a-time", "m")
		if rig.facts().Recognizable {
			t.Fatal("a ranking over an unparsable imported_at was recognized")
		}
		if err := rig.statusError(); err == nil {
			t.Fatal("price status read an unparsable imported_at")
		}
	})
	t.Run("a single candidate needs no ranking, so its imported_at is not read when it is active", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), modernAt, "not-a-time", "m")
		rig.activate("models-dev-a", modernAt)
		facts := rig.facts()
		if !facts.Recognizable || facts.ContentSHA256 != digestOf("a") {
			t.Fatalf("facts = %+v", facts)
		}
	})
}

// Architecture B2, the four situations and their exits (tasks 6, "缺年龄依据与硬错误分开断言").
func TestPriceStatusAndFreshnessUnderDamagedCatalogs(t *testing.T) {
	const downloaded = "2026-12-20T09:10:02Z"
	seed := func(t *testing.T) (*freshnessRig, string) {
		t.Helper()
		rig := newFreshnessRig(t)
		body := freshnessBody(t, "alpha")
		rig.at(downloaded).download(body)
		rig.at("2027-01-07T12:00:00Z")
		return rig, hash([]byte(body))
	}
	version := func(digest string) string { return "models-dev-" + digest }
	freshness := func(t *testing.T, r *freshnessRig) Freshness {
		t.Helper()
		got, recognizable, err := r.service.PriceFreshness(context.Background())
		if err != nil || !recognizable {
			t.Fatalf("PriceFreshness = %+v, %t, %v", got, recognizable, err)
		}
		return got
	}
	requireStatusError := func(t *testing.T, r *freshnessRig, want string) {
		t.Helper()
		err := r.statusError()
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("price status error = %v, want prefix %q", err, want)
		}
	}

	t.Run("case 2: a damaged confirmation falls back to the first-seen lower bound", func(t *testing.T) {
		rig, digest := seed(t)
		rig.exec(`UPDATE settings SET value='not-a-time' WHERE key=?`, priceConfirmedOnlineKeyPrefix+digest)
		got := freshness(t, rig)
		if got.Basis != FreshnessBasisContentLowerBound || got.State != FreshnessUnverified {
			t.Fatalf("freshness = %+v", got)
		}
		if err := rig.statusError(); err != nil {
			t.Fatalf("price status: %v", err)
		}
	})
	t.Run("case 3: the current catalog's own time, without and with a confirmation", func(t *testing.T) {
		for _, failed := range []bool{false, true} {
			rig, digest := seed(t)
			rig.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE version=?`, version(digest))
			rig.exec(`DELETE FROM settings WHERE key=?`, priceConfirmedOnlineKeyPrefix+digest)
			if failed {
				rig.at("2026-12-31T23:30:00Z").failNetwork()
				rig.at("2027-01-07T12:00:00Z")
			} else {
				rig.exec(`DELETE FROM settings WHERE key=?`, priceUpdateLastAttemptKey)
			}
			got := freshness(t, rig)
			if got.State != FreshnessUnknown || got.UnknownReason != FreshnessUnknownTimeMissing || got.Basis != FreshnessBasisNone ||
				got.AgeKnown || got.FailureShown != failed {
				t.Fatalf("failed=%t: freshness = %+v", failed, got)
			}
			if err := rig.statusError(); err == nil || err.Error() != timeParseNotATime {
				t.Fatalf("failed=%t: price status error = %v", failed, err)
			}
			if _, err := rig.service.PriceList(context.Background(), "", ""); err == nil || err.Error() != timeParseNotATime {
				t.Fatalf("failed=%t: price list error = %v", failed, err)
			}
			// A single catalog row: sorting compares nothing, so price history reads on.
			if _, err := rig.service.PriceHistory(context.Background()); err != nil {
				t.Fatalf("failed=%t: price history with a single catalog row: %v", failed, err)
			}
		}
		rig, digest := seed(t)
		rig.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE version=?`, version(digest))
		got := freshness(t, rig)
		if got.State != FreshnessCurrent || got.Basis != FreshnessBasisOnlineConfirmation || got.AgeDays != 18 {
			t.Fatalf("with a confirmation the damaged catalog time is irrelevant: %+v", got)
		}
	})
	t.Run("case 3: a damaged rate JSON keeps the real age", func(t *testing.T) {
		rig, _ := seed(t)
		rig.exec(`UPDATE model_prices SET prices_json='{'`)
		got := freshness(t, rig)
		if got.State != FreshnessCurrent || got.AgeDays != 18 || got.UnknownReason != "" {
			t.Fatalf("freshness = %+v", got)
		}
		requireStatusError(t, rig, "unexpected end of JSON input")
		if _, err := rig.service.PriceHistory(context.Background()); err == nil {
			t.Fatal("price history read a damaged rate JSON")
		}
	})
	t.Run("a damaged alias JSON or model time fails price status but not price history", func(t *testing.T) {
		for name, damage := range map[string]string{
			"alias":      `UPDATE model_prices SET aliases_json='{'`,
			"model time": `UPDATE model_prices SET effective_from='not-a-time'`,
		} {
			rig, _ := seed(t)
			rig.exec(damage)
			if err := rig.statusError(); err == nil {
				t.Fatalf("%s: price status read the damage", name)
			}
			if _, err := rig.service.PriceHistory(context.Background()); err != nil {
				t.Fatalf("%s: price history: %v", name, err)
			}
			if got := freshness(t, rig); got.State != FreshnessCurrent || got.AgeDays != 18 {
				t.Fatalf("%s: freshness = %+v", name, got)
			}
		}
	})
	t.Run("case 3: two catalog rows make price history read the damaged time too", func(t *testing.T) {
		rig, digest := seed(t)
		rig.catalog("models-dev-other", digestOf("other"), "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z", "m")
		rig.exec(`UPDATE price_catalogs SET effective_from='not-a-time' WHERE version=?`, version(digest))
		if _, err := rig.service.PriceHistory(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "invalid price catalog time: ") {
			t.Fatalf("price history error = %v", err)
		}
		if err := rig.statusError(); err == nil {
			t.Fatal("price status succeeded")
		}
	})
	t.Run("case 3: an unparsable activation time makes the content unrecognizable", func(t *testing.T) {
		rig, _ := seed(t)
		rig.set(activePriceCatalogTimeKey, "not-a-time")
		if rig.facts().Recognizable {
			t.Fatal("facts recognized the content")
		}
		if err := rig.statusError(); err == nil || err.Error() != timeParseNotATime {
			t.Fatalf("price status error = %v", err)
		}
	})
	t.Run("orphan catalog B damaged: the selected catalog still resolves to B", func(t *testing.T) {
		rig := newFreshnessRig(t)
		// A is active but has no model rows; B has rows, a confirmation, and a
		// damaged time. B is the catalog the baseline prices from.
		rig.catalog("models-dev-a", digestOf("a"), "2026-12-02T00:00:00Z", "2026-12-02T00:00:00Z")
		rig.catalog("models-dev-b", digestOf("b"), "not-a-time", "2026-12-03T00:00:00Z", "m")
		rig.activate("models-dev-a", "2026-12-03T00:00:00Z")
		rig.set(priceConfirmedOnlineKeyPrefix+digestOf("a"), "2026-12-30T00:00:00Z")
		rig.at("2027-01-07T12:00:00Z")
		got := freshness(t, rig)
		if got.State != FreshnessUnknown || got.UnknownReason != FreshnessUnknownTimeMissing {
			t.Fatalf("A's confirmation was used for B: %+v", got)
		}
		rig.set(priceConfirmedOnlineKeyPrefix+digestOf("b"), "2026-12-30T00:00:00Z")
		if got = freshness(t, rig); got.State != FreshnessCurrent || got.AgeDays != 8 {
			t.Fatalf("B's confirmation = %+v", got)
		}
	})
	t.Run("orphan catalog A damaged: price status fails in the history step, price list and freshness succeed", func(t *testing.T) {
		rig := newFreshnessRig(t)
		rig.catalog("models-dev-a", digestOf("a"), "not-a-time", "2026-12-02T00:00:00Z")
		rig.catalog("models-dev-b", digestOf("b"), "2026-12-03T00:00:00Z", "2026-12-03T00:00:00Z", "m")
		rig.activate("models-dev-a", "2026-12-03T00:00:00Z")
		rig.set(priceConfirmedOnlineKeyPrefix+digestOf("b"), "2026-12-30T00:00:00Z")
		rig.at("2027-01-07T12:00:00Z")
		if got := freshness(t, rig); got.State != FreshnessCurrent || got.AgeDays != 8 {
			t.Fatalf("freshness = %+v", got)
		}
		if _, err := rig.service.PriceList(context.Background(), "", ""); err != nil {
			t.Fatalf("price list: %v", err)
		}
		requireStatusError(t, rig, "invalid price catalog time: ")
		if _, err := rig.service.PriceHistory(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "invalid price catalog time: ") {
			t.Fatalf("price history error = %v", err)
		}
	})
	t.Run("case 4: a damaged history catalog is not the current catalog's problem", func(t *testing.T) {
		for name, damage := range map[string]func(r *freshnessRig){
			"catalog time": func(r *freshnessRig) {
				r.catalog("models-dev-b", digestOf("b"), "not-a-time", "2026-12-01T00:00:00Z", "m")
			},
			"model row time": func(r *freshnessRig) {
				r.catalog("models-dev-b", digestOf("b"), "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z", "m")
				r.exec(`UPDATE model_prices SET effective_from='not-a-time' WHERE catalog_version='models-dev-b'`)
			},
		} {
			rig, digest := seed(t)
			// The current catalog A is the active one, so the damaged B never ranks.
			damage(rig)
			facts := rig.facts()
			if !facts.Recognizable || facts.ContentSHA256 != digest {
				t.Fatalf("%s: facts = %+v", name, facts)
			}
			if got := freshness(t, rig); got.State != FreshnessCurrent || got.AgeDays != 18 {
				t.Fatalf("%s: freshness = %+v", name, got)
			}
			if err := rig.statusError(); err == nil {
				t.Fatalf("%s: price status read the damaged history", name)
			}
		}
	})
}

func TestUsagePriceCatalogWithoutAgeBasis(t *testing.T) {
	facts := PriceFreshnessFacts{Present: true, Recognizable: true,
		LastUpdate: PriceUpdateAttempt{Outcome: UpdateOutcomeFailed, At: freshnessNow, Acquisition: "download", ErrorClass: "network"}}
	catalog := usagePriceCatalog(CatalogFreshness(freshnessNow, facts))
	encoded, err := json.Marshal(catalog)
	const want = `{"state":"unknown","unknown_reason":"time_missing","basis":"none","basis_at":null,"confirmed_online_at":null,` +
		`"confirmation_source":null,"age_days":null,"age_is_lower_bound":false,"stale_after_days":30,"stale_at":null}`
	if err != nil || string(encoded) != want {
		t.Fatalf("report catalog = %s (%v), want %s", encoded, err, want)
	}
}

func TestUsageReportCatalogFollowsItsPricingSnapshot(t *testing.T) {
	rig := newFreshnessRig(t)
	rig.at("2026-12-20T09:10:02Z").download(freshnessBody(t, "alpha"))
	ctx := context.Background()
	read, err := rig.service.openPricingRead(ctx, freshnessNow)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	// Publish a different catalog on the writer while the pricing snapshot
	// remains open. A freshness read outside that snapshot would select beta.
	rig.at("2027-01-04T18:00:41Z").importFile(freshnessBody(t, "beta"))
	var old UsagePriceCatalog
	if err := read.commitUsageReport(ctx, freshnessNow, &old); err != nil {
		t.Fatal(err)
	}
	if old.State != FreshnessCurrent || old.BasisAt == nil || *old.BasisAt != "2026-12-20T09:10:02Z" ||
		old.ConfirmationSource == nil || *old.ConfirmationSource != ConfirmationDownload {
		t.Fatalf("the earlier pricing read carried different catalog facts: %+v", old)
	}
	rig.now = freshnessNow
	_, latest, err := rig.service.SummaryRangeWithPriceCatalog(ctx, time.Time{}, time.Time{})
	if err != nil || latest.State != FreshnessUnverified || latest.BasisAt == nil || *latest.BasisAt != "2027-01-04T18:00:41Z" {
		t.Fatalf("new pricing read did not see the later catalog: %+v, %v", latest, err)
	}
	if rig.requests != 1 {
		t.Fatalf("only the seeded download should use the injected HTTP transport: %d calls", rig.requests)
	}
}
