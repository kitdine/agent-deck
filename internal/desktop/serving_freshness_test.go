package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

type priceHealthTransport func(*http.Request) (*http.Response, error)

func (f priceHealthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type servingPriceFixture struct {
	t        *testing.T
	service  Service
	core     *store.Store
	price    *usage.Service
	now      time.Time
	body     string
	requests int
}

var priceHealthRequest = Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}

func newServingPriceFixture(t *testing.T) *servingPriceFixture {
	t.Helper()
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	original := usage.PriceHTTPClient
	usage.PriceHTTPClient = func() *http.Client {
		t.Error("a local health entry point constructed an HTTP client")
		return &http.Client{Transport: priceHealthTransport(func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("unexpected price download")
		})}
	}
	t.Cleanup(func() { usage.PriceHTTPClient = original })
	providers := map[string]any{}
	for vendor, count := range map[string]int{"openai": 90, "anthropic": 12} {
		models := map[string]any{}
		for i := range count {
			models[fmt.Sprintf("%s-fixture-%02d", vendor, i)] = map[string]any{"cost": map[string]int{"input": 1, "output": 2}}
		}
		providers[vendor] = map[string]any{"models": models}
	}
	body, err := json.Marshal(providers)
	if err != nil {
		t.Fatal(err)
	}
	f := &servingPriceFixture{t: t, service: s, core: core, price: usage.New(core, s.Home), body: string(body)}
	f.service.Now = func() time.Time { return f.now }
	f.price.Now = f.service.Now
	return f
}

func (f *servingPriceFixture) at(raw string) {
	f.t.Helper()
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		f.t.Fatal(err)
	}
	f.now = at
}

func (f *servingPriceFixture) update(status int) {
	f.t.Helper()
	before := f.requests
	client := &http.Client{Transport: priceHealthTransport(func(req *http.Request) (*http.Response, error) {
		f.requests++
		if req.URL.String() != usage.ModelsDevURL {
			f.t.Errorf("price endpoint = %s", req.URL)
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(f.body))}, nil
	})}
	if _, err := f.price.UpdateModelsDev(context.Background(), "", client); (err != nil) != (status != http.StatusOK) || f.requests != before+1 {
		f.t.Fatalf("update status %d: %v, %d requests", status, err, f.requests-before)
	}
}

func (f *servingPriceFixture) publish() ServingSnapshot {
	f.t.Helper()
	out, err := f.service.PublishServingSnapshot(context.Background(), priceHealthRequest, false)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *servingPriceFixture) read() ServingSnapshot {
	f.t.Helper()
	out, err := f.service.ReadOrBootstrapServingSnapshot(context.Background(), priceHealthRequest)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func servingPriceAge(t *testing.T, health HealthSnapshot) HealthCheck {
	t.Helper()
	for _, check := range health.Checks {
		if check.Name == "price_freshness" {
			return check
		}
	}
	t.Fatalf("no price freshness row in %+v", health)
	return HealthCheck{}
}

func checkServingPriceAge(t *testing.T, row HealthCheck, status string, days int, reason, basis, attempt string) {
	t.Helper()
	if row.Status != status || row.Count != days || valueOrEmpty(row.Reason) != reason || row.BasisAt != basis || row.LastUpdateAt != attempt {
		t.Fatalf("freshness = %+v, reason %q; want %s/%d/%s/%s/%s", row, valueOrEmpty(row.Reason), status, days, reason, basis, attempt)
	}
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestServingPriceFreshnessReprojectsCommittedUpdatesAndFallsBack(t *testing.T) {
	const seedAt = "2026-12-09T12:00:00Z"
	const commitAt = "2027-01-08T11:59:00Z"
	for _, name := range []string{"same bytes", "failed", "read error", "no directory", "unrecognizable", "no row", "health unavailable", "wrong identity"} {
		t.Run(name, func(t *testing.T) {
			f := newServingPriceFixture(t)
			ctx := context.Background()
			f.at(seedAt)
			f.update(http.StatusOK)
			f.at("2027-01-08T11:50:00Z")
			published := f.publish()
			checkServingPriceAge(t, servingPriceAge(t, published.Payload.Data.Health), "ok", 29, "", seedAt, seedAt)
			if name == "no row" || name == "health unavailable" || name == "wrong identity" {
				health := &published.Payload.Data.Health
				switch name {
				case "no row":
					health.Checks = slices.DeleteFunc(health.Checks, func(row HealthCheck) bool { return row.Name == "price_freshness" })
				case "health unavailable":
					health.Available = false
				case "wrong identity":
					published.Header.Generation.StateIdentity = "not-the-current-state"
				}
				data, err := encodeServingSnapshot(published)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeServingSnapshot(f.service.StateRoot, data); err != nil {
					t.Fatal(err)
				}
			}
			f.at(commitAt)
			status := http.StatusOK
			if name == "failed" {
				status = http.StatusNotFound
			}
			f.update(status)
			if status == http.StatusOK {
				var activated string
				if err := f.core.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='active_models_dev_activated_at'`).Scan(&activated); err != nil || activated != commitAt {
					t.Fatalf("same-selection activation = %q, %v", activated, err)
				}
			}
			generation, err := store.ReadServingGeneration(ctx, f.service.StateRoot)
			if err != nil || generation.UsageRevision <= published.Header.Generation.UsageRevision {
				t.Fatalf("commit did not advance usage revision: %+v, %v", generation, err)
			}
			f.at("2027-01-08T12:02:00Z")
			var order []string
			f.service.Now = func() time.Time {
				order = append(order, "clock")
				return f.now
			}
			reads := 0
			f.service.readPriceFreshnessFacts = func(ctx context.Context, db *sql.DB) (usage.PriceFreshnessFacts, error) {
				if !reflect.DeepEqual(order, []string{"clock", "clock"}) {
					t.Errorf("facts read before the serving and Subscription clocks: %v", order)
				}
				reads++
				switch name {
				case "read error":
					return usage.PriceFreshnessFacts{}, fmt.Errorf("synthetic facts error")
				case "no directory":
					return usage.PriceFreshnessFacts{Recognizable: true}, nil
				case "unrecognizable":
					return usage.PriceFreshnessFacts{Present: true}, nil
				default:
					return usage.ReadPriceFreshnessFacts(ctx, db)
				}
			}
			got := f.read()
			if name == "wrong identity" {
				if reads != 0 || got.Header.PublicationID == published.Header.PublicationID || got.Payload.Data.Health.Available {
					t.Fatalf("invalid identity reached price reprojection: reads=%d, header=%+v", reads, got.Header)
				}
				return
			}
			if got.Header.PublicationID != published.Header.PublicationID || got.Header.Freshness != "stale" ||
				!reflect.DeepEqual(got.Payload.Data.Usage, published.Payload.Data.Usage) ||
				!reflect.DeepEqual(got.Payload.Data.Pricing, published.Payload.Data.Pricing) || !delivered(t, got.Payload.Data.Subscription).Available {
				t.Fatalf("read did not retain published price and usage with a live Subscription: %+v", got.Header)
			}
			health := got.Payload.Data.Health
			switch name {
			case "same bytes":
				checkServingPriceAge(t, servingPriceAge(t, health), "ok", 0, "", commitAt, commitAt)
			case "failed":
				row := servingPriceAge(t, health)
				checkServingPriceAge(t, row, "warning", 30, "price_update_failed", seedAt, commitAt)
				if row.LastUpdateOutcome != usage.UpdateOutcomeFailed || row.Code != "price_catalog_stale" ||
					health.Warnings != published.Payload.Data.Health.Warnings+1 || health.Problems != published.Payload.Data.Health.Problems+1 {
					t.Fatalf("reprojected failure or summary = %+v / %+v", row, health)
				}
			case "no row":
				if slices.ContainsFunc(health.Checks, func(row HealthCheck) bool { return row.Name == "price_freshness" }) {
					t.Fatal("read added a row to a publication without one")
				}
			case "health unavailable":
				if health.Available || !reflect.DeepEqual(health, published.Payload.Data.Health) {
					t.Fatal("read rewrote unavailable published health")
				}
			default:
				checkServingPriceAge(t, servingPriceAge(t, health), "warning", 30, "price_catalog_stale", seedAt, seedAt)
			}
			wantReads := 1
			if name == "no row" || name == "health unavailable" {
				wantReads = 0
			}
			if reads != wantReads {
				t.Fatalf("facts read %d times, want %d", reads, wantReads)
			}
			f.service.readPriceFreshnessFacts = nil
			f.at("2027-01-08T12:03:00Z")
			rebuild := f.publish()
			row := servingPriceAge(t, rebuild.Payload.Data.Health)
			if name == "failed" {
				checkServingPriceAge(t, row, "warning", 30, "price_update_failed", seedAt, commitAt)
				f.update(http.StatusOK)
				read := f.read()
				checkServingPriceAge(t, servingPriceAge(t, read.Payload.Data.Health), "ok", 0, "", "2027-01-08T12:03:00Z", "2027-01-08T12:03:00Z")
				if read.Payload.Data.Health.Warnings != rebuild.Payload.Data.Health.Warnings-1 ||
					read.Payload.Data.Health.Problems != rebuild.Payload.Data.Health.Problems-1 ||
					read.Payload.Data.Health.Errors != rebuild.Payload.Data.Health.Errors {
					t.Fatal("recovered read did not remove the catalog warning from the summary")
				}
				if after := f.publish(); !reflect.DeepEqual(servingPriceAge(t, after.Payload.Data.Health), servingPriceAge(t, read.Payload.Data.Health)) {
					t.Fatal("recovered publish and read disagree")
				}
			} else {
				checkServingPriceAge(t, row, "ok", 0, "", commitAt, commitAt)
			}
		})
	}
}

func TestServingPriceFreshnessClockBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, basis, publishAt, readAt string
		dayChanged                     bool
		before, after                  int
	}{
		{"same day", "2026-12-09T12:00:00Z", "2027-01-08T11:58:00Z", "2027-01-08T12:02:00Z", false, 29, 30},
		{"cross day", "2026-12-10T08:00:00Z", "2027-01-07T12:00:00Z", "2027-01-10T12:00:00Z", true, 28, 31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const fail = "2027-01-06T09:00:00Z"
			f := newServingPriceFixture(t)
			f.at(tc.basis)
			f.update(http.StatusOK)
			f.at(fail)
			f.update(http.StatusNotFound)
			f.at(tc.publishAt)
			published := f.publish()
			checkServingPriceAge(t, servingPriceAge(t, published.Payload.Data.Health), "ok", tc.before, "price_update_failed", tc.basis, fail)
			f.service.readPriceFreshnessFacts = func(context.Context, *sql.DB) (usage.PriceFreshnessFacts, error) {
				t.Error("clock-only change read fresh facts")
				return usage.PriceFreshnessFacts{}, fmt.Errorf("unexpected facts read")
			}
			f.at(tc.readAt)
			read := f.read()
			if tc.dayChanged {
				if read.Header.PublicationID == published.Header.PublicationID || read.Payload.Data.Health.Available || len(read.Payload.Data.Health.Checks) != 0 || !slices.Contains(read.Payload.Warnings, "health_unavailable") {
					t.Fatalf("cross-day read reused full prior publication: %+v", read.Header)
				}
			} else if read.Header.PublicationID != published.Header.PublicationID {
				t.Fatalf("same-day read did not reuse %s: %+v", published.Header.PublicationID, read.Header)
			}
			built, err := f.service.Build(context.Background(), priceHealthRequest)
			if err != nil {
				t.Fatal(err)
			}
			want := servingPriceAge(t, built.Snapshot.Health)
			checkServingPriceAge(t, want, "warning", tc.after, "price_update_failed", tc.basis, fail)
			if tc.dayChanged {
				read = f.publish()
			}
			if got := servingPriceAge(t, read.Payload.Data.Health); !reflect.DeepEqual(got, want) {
				t.Fatalf("read at %s differs from Build: got %+v, want %+v", tc.readAt, got, want)
			}
			// Only the published row and a clock are available here.
			withoutDatabase := Service{Now: func() time.Time { return f.now }, StateRoot: "/no-such-state"}
			row := servingPriceAge(t, published.Payload.Data.Health)
			onlyRow := healthSnapshot(doctor.Report{Healthy: true, Status: "healthy"})
			onlyRow.Checks = []HealthCheck{row}
			withoutDatabase.refreshLockHealth(&onlyRow)
			if got := servingPriceAge(t, onlyRow); !reflect.DeepEqual(got, want) {
				t.Fatalf("row-only rejudgement differs from Build: %+v vs %+v", got, want)
			}
		})
	}
}
