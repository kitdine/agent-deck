package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// Check both the persistent effects and the work attempted. Unchanged database
// bytes alone would miss a scan of an empty source or a redundant memory build.
func checkResidentReadEffects(t *testing.T, root string, presentations int, read func()) {
	t.Helper()
	before := treeDigest(t, root)
	trace := t.TempDir()
	t.Setenv(perftrace.EnvOut, trace)
	if !perftrace.Start(perftrace.RoleHelper) {
		t.Fatal("could not start isolated trace")
	}
	t.Cleanup(func() { _ = perftrace.Close() })
	read()
	if err := perftrace.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(trace, "helper-000001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	count := 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var row struct{ Stage string }
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if row.Stage == string(perftrace.UsagePresentation) {
			count++
		}
		for _, prefix := range []string{"scan.", "publication.", "ingest.", "tx.", "source.written", "usage.source"} {
			if strings.HasPrefix(row.Stage, prefix) {
				t.Errorf("read attempted %s", row.Stage)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count != presentations {
		t.Errorf("read performed %d usage presentations, want %d", count, presentations)
	}
	for path, after := range treeDigest(t, root) {
		old, existed := before[path]
		// Existing SHM files hold the WAL index and volatile SQLite reader
		// marks. Both databases, their WALs, and the rest of the files must
		// still be byte-for-byte identical, and no new file may appear.
		sharedMemory := filepath.Base(path) == "agentdeck.sqlite3-shm" || filepath.Base(path) == "sessions.sqlite3-shm"
		if !existed || (old != after && !sharedMemory) {
			t.Errorf("read changed %s", filepath.Base(path))
		}
		delete(before, path)
	}
	for path := range before {
		t.Errorf("read removed %s", filepath.Base(path))
	}
}

func requireResidentServingMiss(t *testing.T, s Service, request Request) {
	t.Helper()
	got, hit, err := s.ReadResidentServingSnapshot(t.Context(), request)
	if hit || err != nil || !reflect.DeepEqual(got, ServingSnapshot{}) {
		t.Fatalf("want explicit miss, got hit=%v header=%+v err=%v", hit, got.Header, err)
	}
}

func TestResidentReadServingHitProjection(t *testing.T) {
	root := scopeFixture(t)
	s := scopeService(t, root)
	ctx := t.Context()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	projectionSeed(t, core, s.now())
	published := publishWithHealth(t, s, HealthSnapshot{Available: true, Status: "ok", Healthy: true})
	if len(published.Payload.Data.Sessions.Items) <= 1 || published.Payload.Data.SessionScopeView == nil || len(published.Payload.Data.SessionScopeView.Recent) <= 1 ||
		len(subscriptionFor(t, delivered(t, published.Payload.Data.Subscription), "claude").Windows) != 1 {
		t.Fatal("fixture needs multiple session rows and a cached quota window")
	}
	projectionSQL(t, core, `DELETE FROM quota_windows_v2 WHERE client='claude'`)
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason,capture_gate)
		VALUES('claude',2,?,'context_changed','blocked')`, s.now().Format(time.RFC3339))
	request := Request{WireVersion: WireVersion, RecentLimit: 1, RequestID: "resident-hit-1"}
	checkResidentReadEffects(t, root, 0, func() {
		got, hit, err := s.ReadResidentServingSnapshot(ctx, request)
		if err != nil || !hit || got.Header.PublicationID != published.Header.PublicationID || got.Header.Freshness != "stale" {
			t.Fatalf("verified stale hit = %v, header %+v, err %v", hit, got.Header, err)
		}
		data := got.Payload.Data
		if data.Health.Checks == nil || len(data.Health.Checks) != 0 || !data.Health.Available || data.Health.Status != "ok" ||
			!reflect.DeepEqual(data.Sessions.Items, published.Payload.Data.Sessions.Items[:1]) ||
			data.SessionScopeView == nil || !reflect.DeepEqual(data.SessionScopeView.Recent, published.Payload.Data.SessionScopeView.Recent[:1]) {
			t.Fatal("hit did not normalize health and limit both recent lists")
		}
		client := subscriptionFor(t, delivered(t, data.Subscription), "claude")
		if client.QuotaContext == nil || client.QuotaContext.Reason != "context_changed" || len(client.Windows) != 0 {
			t.Fatalf("hit exposed the cached quota window: %+v", client)
		}
		finite, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		residentPres, finitePres := data.Subscription.Presentation, finite.Payload.Data.Subscription.Presentation
		if residentPres == nil || finitePres == nil || residentPres.RequestID == nil || *residentPres.RequestID != request.RequestID ||
			finitePres.RequestID == nil || *finitePres.RequestID != request.RequestID {
			t.Fatalf("invalid subscription presentation request_id: %+v and %+v", residentPres, finitePres)
		}
		residentStamp, finiteStamp := residentPres.Projection, finitePres.Projection
		if residentStamp == nil || finiteStamp == nil || residentStamp.CoreEpoch != got.Header.Generation.CoreEpoch ||
			residentStamp.Mono <= 0 || finiteStamp.Mono < residentStamp.Mono {
			t.Fatalf("invalid independent subscription capture times: %+v and %+v", residentStamp, finiteStamp)
		}
		if residentPres.Transaction == nil || finitePres.Transaction == nil ||
			residentPres.Transaction.Mono == nil || finitePres.Transaction.Mono == nil ||
			*residentPres.Transaction.Mono <= 0 || *finitePres.Transaction.Mono < *residentPres.Transaction.Mono {
			t.Fatalf("invalid independent subscription transaction times: %+v and %+v", residentPres.Transaction, finitePres.Transaction)
		}
		// The two reads independently sample the monotonic capture time; all
		// other fields, including the rest of the subscription stamp, match.
		residentStamp.Mono, finiteStamp.Mono = 0, 0
		*residentPres.Transaction.Mono, *finitePres.Transaction.Mono = 0, 0
		if !reflect.DeepEqual(got, finite) {
			t.Fatal("resident and finite hits differ field by field")
		}
	})
}

func TestResidentReadServingMissAndFiniteBootstrap(t *testing.T) {
	for _, cause := range []string{"no_file", "bad_checksum", "expired_business_day", "other_state_identity", "changed_epoch"} {
		t.Run(cause, func(t *testing.T) {
			s, core, sessions := newServingFixture(t)
			seedServingUsage(t, s, core)
			request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
			published, err := s.PublishServingSnapshot(t.Context(), request, false)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.StateRoot, servingFilename)
			switch cause {
			case "no_file":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "bad_checksum":
				var document servingDocument
				contents, err := os.ReadFile(path)
				if err == nil {
					err = json.Unmarshal(contents, &document)
				}
				if err != nil {
					t.Fatal(err)
				}
				document.Checksum = "bad"
				contents, err = json.Marshal(document)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, contents, 0600); err != nil {
					t.Fatal(err)
				}
			case "expired_business_day":
				tomorrow := s.now().AddDate(0, 0, 1)
				s.Now = func() time.Time { return tomorrow }
			case "other_state_identity":
				foreign := published
				foreign.Header.Generation.StateIdentity = strings.Repeat("a", 64)
				contents, err := encodeServingSnapshot(foreign)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, contents, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed_epoch":
				if _, err := store.MintSessionIndexEpoch(t.Context(), sessions.DB); err != nil {
					t.Fatal(err)
				}
			}
			checkResidentReadEffects(t, s.StateRoot, 0, func() { requireResidentServingMiss(t, s, request) })
			checkResidentReadEffects(t, s.StateRoot, 1, func() {
				got, err := s.ReadOrBootstrapServingSnapshot(t.Context(), request)
				if err != nil || got.Header.PublicationID == "" || got.Header.PublicationID == published.Header.PublicationID ||
					got.Header.SessionPrepared || got.Payload.Data.Sessions.Available || !got.Payload.Partial {
					t.Fatalf("finite today fallback = %+v, %v", got.Header, err)
				}
			})
		})
	}
	// An entirely absent state root also leaves no files or directories behind.
	s := Service{StateRoot: filepath.Join(t.TempDir(), "absent")}
	request := Request{WireVersion: WireVersion, RecentLimit: 1}
	requireResidentServingMiss(t, s, request)
	if _, err := s.ReadOrBootstrapServingSnapshot(t.Context(), request); err == nil {
		t.Fatal("finite fallback built a snapshot with no committed identity")
	}
	if _, err := os.Stat(s.StateRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created an absent state root: %v", err)
	}
}

func TestResidentReadServingMissAndFiniteSessionFill(t *testing.T) {
	s := scopeService(t, scopeFixture(t))
	published, err := s.PublishServingSnapshot(t.Context(), Request{WireVersion: WireVersion, RecentLimit: 1}, false)
	if err != nil || len(published.Payload.Data.Sessions.Items) != 1 || published.Payload.Data.Sessions.Total <= 1 {
		t.Fatalf("fixture needs an undersized publication, got %+v, %v", published.Header, err)
	}
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	checkResidentReadEffects(t, s.StateRoot, 0, func() { requireResidentServingMiss(t, s, request) })
	checkResidentReadEffects(t, s.StateRoot, 1, func() {
		got, err := s.ReadOrBootstrapServingSnapshot(t.Context(), request)
		if err != nil || got.Header.PublicationID == published.Header.PublicationID || !got.Header.SessionPrepared ||
			len(got.Payload.Data.Sessions.Items) != published.Payload.Data.Sessions.Total ||
			got.Payload.Data.SessionScopeView == nil || len(got.Payload.Data.SessionScopeView.Recent) <= 1 {
			t.Fatalf("finite full fallback = %+v, %v", got.Header, err)
		}
	})
}

func TestResidentReadServingStateAndSchemaChecks(t *testing.T) {
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	for _, kind := range []string{"core_ahead", "sessions_ahead", "mixed_storage"} {
		t.Run(kind, func(t *testing.T) {
			s, core, sessions := newServingFixture(t)
			if _, err := s.PublishServingSnapshot(t.Context(), request, true); err != nil {
				t.Fatal(err)
			}
			var want error = store.ErrSchemaAhead
			switch kind {
			case "core_ahead":
				projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion+1)
			case "sessions_ahead":
				projectionSQL(t, sessions, `UPDATE serving_generation SET schema_version=?`, store.ServingStorageVersion+1)
			case "mixed_storage":
				projectionSQL(t, sessions, `UPDATE serving_generation SET schema_version=1`)
				want = store.ErrMigrationRequired
			}
			checkResidentReadEffects(t, s.StateRoot, 0, func() {
				if kind == "mixed_storage" {
					requireResidentServingMiss(t, s, request)
				} else if got, hit, err := s.ReadResidentServingSnapshot(t.Context(), request); hit || got.Header.PublicationID != "" || !errors.Is(err, want) {
					t.Fatalf("resident read hit=%v, header=%+v, err=%v, want %v", hit, got.Header, err, want)
				}
				if _, err := s.ReadOrBootstrapServingSnapshot(t.Context(), request); !errors.Is(err, want) {
					t.Fatalf("finite read err=%v, want %v", err, want)
				}
			})
		})
	}
	s, _, _ := newServingFixture(t)
	checkResidentReadEffects(t, s.StateRoot, 0, func() {
		for _, invalid := range []struct {
			request Request
			want    error
		}{
			{Request{WireVersion: ServingWireVersion, RecentLimit: 1}, ErrUnsupportedWireVersion},
			{Request{WireVersion: WireVersion, RecentLimit: 0}, ErrInvalidRecentLimit},
		} {
			if _, hit, err := s.ReadResidentServingSnapshot(t.Context(), invalid.request); hit || !errors.Is(err, invalid.want) {
				t.Fatalf("invalid request hit=%v, err=%v, want %v", hit, err, invalid.want)
			}
		}
	})
}

func TestResidentReadServingIdentityChangesDuringVerification(t *testing.T) {
	s, core, _ := newServingFixture(t)
	request := Request{WireVersion: WireVersion, RecentLimit: 1}
	if _, err := s.PublishServingSnapshot(t.Context(), request, true); err != nil {
		t.Fatal(err)
	}
	now := s.now()
	s.Now = func() time.Time {
		// The file and first identity have been read. The second identity must
		// reject the publication even though the file itself is unchanged.
		if err := core.MintDerivedSnapshotEpoch(t.Context()); err != nil {
			t.Fatal(err)
		}
		return now
	}
	requireResidentServingMiss(t, s, request)
}

func TestResidentReadServingCallerDeadline(t *testing.T) {
	s, _, _ := newServingFixture(t)
	request := Request{WireVersion: WireVersion, RecentLimit: 1}
	if _, err := s.PublishServingSnapshot(t.Context(), request, true); err != nil {
		t.Fatal(err)
	}
	now := s.now()
	checkResidentReadEffects(t, s.StateRoot, 0, func() {
		ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer cancel()
		s.Now = func() time.Time {
			<-ctx.Done()
			return now
		}
		if _, hit, err := s.ReadResidentServingSnapshot(ctx, request); hit || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired caller hit=%v, err=%v", hit, err)
		}
	})
}

func TestResidentReadServingExpiredPricingRetainsThePublication(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	now := time.Date(2026, 10, 12, 23, 59, 30, 0, time.UTC)
	s.Location = time.FixedZone("fixture", -4*60*60)
	s.Now = func() time.Time { return now }
	request := Request{WireVersion: WireVersion, RecentLimit: 1}
	published, err := s.PublishServingSnapshot(t.Context(), request, true)
	if err != nil || published.Payload.Data.Pricing == nil {
		t.Fatalf("fixture price projection missing: %v", err)
	}
	now = now.Add(time.Minute)
	checkResidentReadEffects(t, s.StateRoot, 0, func() {
		got, hit, err := s.ReadResidentServingSnapshot(t.Context(), request)
		if err != nil || !hit || got.Header.PublicationID != published.Header.PublicationID || got.Header.Freshness != "stale" ||
			!reflect.DeepEqual(got.Payload.Data.Pricing, published.Payload.Data.Pricing) {
			t.Fatalf("expired pricing changed availability or price history: header=%+v, hit=%v, err=%v", got.Header, hit, err)
		}
	})
}

func TestResidentReadServingRegisteredCoverage(t *testing.T) {
	for _, test := range []struct {
		name, coverage string
		slot           store.ContainerCoverageState
		available      bool
	}{
		{"unregistered", "complete", store.ContainerUnregistered, true},
		{"covered", "complete", store.ContainerCovered, true},
		{string(store.ContainerMissing), "partial", store.ContainerUnavailable, false},
		{string(store.ContainerUnreadable), "partial", store.ContainerUnavailable, false},
		{"unconfirmed", "unknown", store.ContainerUnconfirmed, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := openContainerFixture(t, t.TempDir())
			prior := f.service.now().Add(-time.Hour)
			if test.name == "unregistered" {
				f.withoutSlot(prior)
				f.publish()
			} else {
				f.process("publish-proven-empty")
			}
			s := f.service
			publication := publishedID(t, s)
			if test.slot == store.ContainerUnavailable {
				// The writer exits after committing the failure and before its
				// publication. This request has never read the old file before.
				f.process(test.name)
			} else if test.name == "unconfirmed" {
				projectionSQL(t, f.core, `UPDATE logical_container_registrations SET coverage_digest='other'`)
			}
			projectionSQL(t, f.core, `UPDATE serving_generation SET revision=revision+1`)
			live, err := store.ReadServingGeneration(t.Context(), s.StateRoot)
			if err != nil {
				t.Fatal(err)
			}
			slot, err := store.ReadContainerCoverage(t.Context(), s.StateRoot, containerSlot)
			if err != nil || slot.State != test.slot {
				t.Fatalf("fixture slot=%+v, want %v: %v", slot, test.slot, err)
			}
			if slot.Epoch != live.CoreEpoch || slot.Revision > live.UsageRevision {
				t.Fatalf("slot %+v does not belong to generation %+v", slot, live)
			}
			checkResidentReadEffects(t, s.StateRoot, 0, func() {
				got, hit, err := s.ReadResidentServingSnapshot(t.Context(), Request{WireVersion: WireVersion, RecentLimit: 1})
				h := got.Header
				if err != nil || !hit || h.PublicationID != publication || h.Freshness != "stale" || h.UsageCoverage.State != test.coverage ||
					h.SessionCoverage.State != "complete" || h.Generation.UsageRevision >= live.UsageRevision || got.Payload.Data.Usage.Available != test.available {
					t.Fatalf("read hit=%t, header=%+v, availability=%t, err=%v", hit, h, got.Payload.Data.Usage.Available, err)
				}
				if test.slot == store.ContainerUnconfirmed {
					checkUnknownCoverage(t, got)
				} else if h.DataObservedThrough != prior.Format(time.RFC3339Nano) {
					t.Fatalf("observation bound=%q, want %s", h.DataObservedThrough, prior)
				}
				if test.coverage == "partial" && (!got.Payload.Partial || !slices.Contains(got.Payload.Warnings, "source_coverage_partial")) {
					t.Fatalf("withdrawal lost its partial warning: %v", got.Payload.Warnings)
				}
			})
		})
	}
}

func TestResidentReadServingKeepsOtherDomainWarning(t *testing.T) {
	for _, session := range []string{"complete", "update_pending"} {
		t.Run(session, func(t *testing.T) {
			f := openContainerFixture(t, t.TempDir())
			prior := f.service.now().Add(-time.Hour)
			f.complete(prior, "a")
			f.accept(prior.Add(time.Millisecond), []string{"a"})
			if session == "update_pending" {
				f.startSessionInventory("pending-session")
			}
			published := f.publish()
			if published.Header.UsageCoverage.State != "update_pending" || published.Header.SessionCoverage.State != session ||
				!slices.Contains(published.Payload.Warnings, "source_update_pending") {
				t.Fatalf("fixture not pending: %+v, %v", published.Header, published.Payload.Warnings)
			}
			f.process(string(store.ContainerUnreadable))
			checkResidentReadEffects(t, f.service.StateRoot, 0, func() {
				got, hit, err := f.service.ReadResidentServingSnapshot(t.Context(), Request{WireVersion: WireVersion, RecentLimit: 1})
				if err != nil || !hit || got.Header.PublicationID != published.Header.PublicationID ||
					got.Header.UsageCoverage.State != "partial" || got.Header.SessionCoverage != published.Header.SessionCoverage ||
					!slices.Contains(got.Payload.Warnings, "source_coverage_partial") ||
					slices.Contains(got.Payload.Warnings, "source_update_pending") != (session == "update_pending") {
					t.Fatalf("wrong coverage or warnings: hit=%v header=%+v warnings=%v err=%v", hit, got.Header, got.Payload.Warnings, err)
				}
			})
		})
	}
}

type residentReadInstallation struct {
	isolatedStateTestResolver
	checks, refuseAt int
	changeAt         int // The check that runs change first.
	change           func()
}

func (r *residentReadInstallation) Resolve() platform.InstallationIdentity {
	r.checks++
	if r.checks == r.changeAt {
		r.change()
	}
	if r.refuseAt > 0 && r.checks >= r.refuseAt {
		return platform.InstallationIdentity{Reason: "receipt_missing"}
	}
	return platform.InstallationIdentity{Installed: true}
}

// newInstalledServingFixture moves the state to the isolated account's own
// root, where every root check asks the returned installation.
func newInstalledServingFixture(t *testing.T) (Service, *residentReadInstallation) {
	t.Helper()
	base, ok := platform.CurrentInstallationResolver().(isolatedStateTestResolver)
	if !ok {
		t.Fatal("test requires the isolated installation resolver")
	}
	s, core, sessions := newServingFixture(t)
	if err := errors.Join(core.Close(), sessions.Close()); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base.account, ".agentdeck")
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture account already has state: %v", err)
	}
	if err := os.Rename(s.StateRoot, root); err != nil {
		t.Fatal(err)
	}
	s.StateRoot = root
	resolver := &residentReadInstallation{isolatedStateTestResolver: base}
	platform.SetInstallationResolver(resolver)
	t.Cleanup(func() {
		if err := errors.Join(store.CloseReadPools(), platform.ReleaseStateOwnership(), os.RemoveAll(root)); err != nil {
			t.Error(err)
		}
		platform.SetInstallationResolver(base)
	})
	return s, resolver
}

func TestResidentReadServingOwnershipRefusal(t *testing.T) {
	s, resolver := newInstalledServingFixture(t)
	ctx := proofServingContext(t)
	request := Request{WireVersion: WireVersion, RecentLimit: 1}
	if _, err := s.PublishServingSnapshot(ctx, request, true); err != nil {
		t.Fatal(err)
	}
	// The root is guarded by the request, the file reader, the identity
	// reader, and finally the core store used for subscription reprojection.
	for _, check := range []int{1, 2, 3, 4} {
		resolver.checks, resolver.refuseAt = 0, check
		got, hit, err := s.ReadResidentServingSnapshot(ctx, request)
		var refused *platform.ErrStateOwnershipRefused
		if hit || got.Header.PublicationID != "" || !errors.As(err, &refused) || refused.Reason != "receipt_missing" || resolver.checks != check {
			t.Fatalf("refusal at guard %d: hit=%v header=%+v checks=%d err=%v", check, hit, got.Header, resolver.checks, err)
		}
		resolver.checks = 0
		if _, err := s.ReadOrBootstrapServingSnapshot(ctx, request); !errors.As(err, &refused) || resolver.checks != check {
			t.Fatalf("finite path retried refusal at guard %d: checks=%d err=%v", check, resolver.checks, err)
		}
	}
}

// Another process can upgrade the core database, or the installation can
// change, after the file and both identities were read. Whichever later open
// of the core meets the change must refuse the read, not serve the rest.
func TestResidentReadServingRefusesAChangeAfterVerification(t *testing.T) {
	s, resolver := newInstalledServingFixture(t)
	ctx := proofServingContext(t)
	request := Request{WireVersion: WireVersion, RecentLimit: 1, RequestID: "late-1"}
	if _, err := s.PublishServingSnapshot(ctx, request, true); err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	now, verified := s.now(), false
	s.Now = func() time.Time {
		// The file and the first identity have been read. The second identity
		// read makes no root check, so counting restarts at the later opens.
		if !verified {
			verified, resolver.checks = true, 0
		}
		return now
	}
	reads := map[string]func() (ServingSnapshot, error){
		"resident": func() (ServingSnapshot, error) {
			got, hit, err := s.ReadResidentServingSnapshot(ctx, request)
			if hit != (err == nil) {
				t.Errorf("hit=%v with err=%v", hit, err)
			}
			return got, err
		},
		"finite": func() (ServingSnapshot, error) { return s.ReadOrBootstrapServingSnapshot(ctx, request) },
	}
	for _, reader := range []string{"subscription", "price_freshness"} {
		at := 1
		if reader == "price_freshness" {
			// A newer usage revision opens the core once more, at the last check.
			projectionSQL(t, core, `UPDATE serving_generation SET revision=revision+1`)
			verified, resolver.changeAt = false, 0
			if _, err := reads["resident"](); err != nil {
				t.Fatalf("unchanged database: %v", err)
			}
			at = resolver.checks
		}
		for _, change := range []string{"upgraded", "revoked"} {
			for name, read := range reads {
				t.Run(reader+"/"+change+"/"+name, func(t *testing.T) {
					verified, resolver.changeAt = false, at
					resolver.change = func() {
						if change == "revoked" {
							resolver.refuseAt = at
						} else {
							projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion+1)
						}
					}
					got, err := read()
					resolver.refuseAt = 0
					projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion)
					var refused *platform.ErrStateOwnershipRefused
					if want := errors.As(err, &refused) == (change == "revoked"); !want || !servingReadRefused(err) || got.Header.PublicationID != "" {
						t.Fatalf("change at check %d of the later opens: header=%+v checks=%d err=%v", at, got.Header, resolver.checks, err)
					}
				})
			}
		}
	}
}
