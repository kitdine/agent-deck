package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func projectionSQL(t *testing.T, core *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := core.DB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func projectionSeed(t *testing.T, core *store.Store, at time.Time) {
	t.Helper()
	recordOfficial(t, core, "codex", "claude")
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	date := at.Format(time.RFC3339Nano)
	projectionSQL(t, core, `UPDATE quota_cycle SET seq=4,revalidate_seq=1`)
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,source,observed_at,plan,cycle_seq,account_id,reset_allowance_reason) VALUES('codex','codex',?,'prolite',4,'private-account-sentinel','not_reported')`, date)
	projectionSQL(t, core, `INSERT INTO quota_identities(client,attempt_cycle_seq,attempted_at,success_cycle_seq,success_state,success_observed_at,email_masked,org_kind,org_name,plan_sources_json,association,association_cycle_seq,baseline_key_id)
	VALUES('codex',4,?,4,'identified',?,'a***e@example.test','workspace','Test workspace','[{"value":"prolite"},{},{}]','confirmed',4,'private-key-sentinel')`, date, date)
	recordQuotaWindow(t, core, quota.Observation{Client: quota.ClientClaude, Source: quota.SourceClaudeStatusLine, WindowKey: "five_hour", WindowMinutes: 300, ObservedAt: at, UsedPercent: 32, ResetsAt: at.Add(time.Hour)})
}

func seedClaudeProjectionIdentity(t *testing.T, core *store.Store, at time.Time) {
	t.Helper()
	projectionSQL(t, core, `INSERT INTO quota_identities(client,attempt_cycle_seq,attempted_at,success_cycle_seq,success_state,success_observed_at,email_masked,org_kind,org_name,plan_sources_json)
	VALUES('claude',4,?,4,'identified',?,'a***e@example.test','organization','Fixture organization','[{},{"value":"pro"},{}]')`, at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano))
}

func TestSubscriptionIdentityProjectsStoredSource(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC()
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	read := func() *SubscriptionIdentity {
		t.Helper()
		projection, err := (Service{Now: func() time.Time { return at }}).BuildQuotaCommandSubscription(t.Context(), core, nil)
		if err != nil {
			t.Fatal(err)
		}
		i := subscriptionFor(t, projection, "claude").Identity
		if i == nil || i.PlanDisplay == nil {
			t.Fatal("missing identity or plan")
		}
		return i
	}
	assertPlan := func(i *SubscriptionIdentity, source quota.PlanSource, name, shortName string) {
		t.Helper()
		p := i.PlanDisplay
		if i.Source != source || p.Source != source || p.State != quota.PlanKnown ||
			p.Name == nil || *p.Name != name || p.ShortName == nil || *p.ShortName != shortName {
			t.Fatalf("identity source=%q, plan=%+v, wanted %q and %s", i.Source, p, source, name)
		}
	}
	assertPlan(read(), quota.PlanSourceClaudeAuthStatus, "Claude Pro", "Pro")
	projectionSQL(t, core, `UPDATE quota_identities SET identity_source='claude_auth_status' WHERE client='claude'`)
	assertPlan(read(), quota.PlanSourceClaudeAuthStatus, "Claude Pro", "Pro")

	// Object fields are deliberately out of display order.
	projectionSQL(t, core, `UPDATE quota_identities SET identity_source='claude_local_config',plan_sources_json=?
		WHERE client='claude'`, `{"v":2,"source":"claude_local_config","fields":[
			{"field":"organizationRateLimitTier","value":"default_claude_max_5x"},
			{"field":"organizationType","value":"claude_max"}]}`)
	local := read()
	assertPlan(local, quota.PlanSourceClaudeLocalConfig, "Claude Max 5x", "Max 5x")
	want := []SubscriptionPlanRaw{{"organizationType", "claude_max"}, {"organizationRateLimitTier", "default_claude_max_5x"}}
	if !reflect.DeepEqual(local.PlanDisplay.Raw, want) {
		t.Fatalf("wrong raw field order: %v", local.PlanDisplay.Raw)
	}
}

func TestSubscriptionIdentityReadsPre39Schema(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC()
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	projectionSQL(t, core, `ALTER TABLE quota_identities DROP COLUMN identity_source`)
	projectionSQL(t, core, `ALTER TABLE quota_windows_v2 DROP COLUMN account_evidence`)
	projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.QuotaSessionSamplesSchemaVersion)

	projection, err := (Service{Now: func() time.Time { return at }}).BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		client string
		source quota.PlanSource
	}{{"claude", quota.PlanSourceClaudeAuthStatus}, {"codex", quota.PlanSourceCodexAccountRead}} {
		i := subscriptionFor(t, projection, want.client).Identity
		if i == nil || i.Source != want.source || i.PlanDisplay == nil || i.PlanDisplay.Source != want.source {
			t.Fatalf("wrong legacy identity for %s: %+v", want.client, i)
		}
	}
	claude := subscriptionFor(t, projection, "claude")
	if claude.AttributionConfirmed || !reasonIs(claude.Identity.QuotaAssociation, "unconfirmed") || len(claude.Windows) != 1 {
		t.Fatalf("legacy window was lost or treated as proved: %+v", claude)
	}
}

func TestSubscriptionProjectionPinnedBeforeClock(t *testing.T) {
	core := openSubscriptionStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	// This clock runs after the transaction's first read. Commit invalidation
	// and a gate change before the projector reads either client's facts.
	s := Service{Now: func() time.Time {
		projectionSQL(t, core, `BEGIN IMMEDIATE;
			DELETE FROM quota_windows_v2 WHERE client='claude';
			INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason,capture_gate) VALUES('claude',1,'2026-11-18T12:00:00Z','context_changed','blocked');
			UPDATE quota_cycle SET revalidate_seq=seq;
			UPDATE settings SET value='off' WHERE key='quota.probe'; COMMIT`)
		return at
	}}
	before, err := s.BuildSubscription(ctx, core, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	c, x := subscriptionFor(t, before, "claude"), subscriptionFor(t, before, "codex")
	if !before.Reading || before.Projection == nil || c.QuotaContext != nil || len(c.Windows) != 1 || c.Identity != nil || c.AttributionConfirmed {
		t.Fatal("mixed snapshots", before)
	}
	if x.Identity == nil || x.Identity.QuotaAssociation == nil || *x.Identity.QuotaAssociation != "confirmed" {
		t.Fatal("mixed snapshots", before)
	}
	after, err := (Service{}).BuildSubscription(ctx, core, at)
	if err != nil || after.Reading || subscriptionFor(t, after, "codex").Identity != nil || after.Projection == nil || after.Projection.Revision <= before.Projection.Revision || after.Projection.CoreEpoch != before.Projection.CoreEpoch || after.Projection.Boot != before.Projection.Boot || after.Projection.Mono < before.Projection.Mono {
		t.Fatal("incorrect next projection", after, err)
	}
	// Only the ordering key is machine-specific. Freeze exact wire output
	// for the Swift consumer with a deterministic synthetic key.
	before.Projection = &SubscriptionProjection{CoreEpoch: 11, Revision: 12, Boot: "fixture-boot", Mono: 13}
	got, err := json.MarshalIndent(before, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "subscription-identity-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var legacy SubscriptionSnapshot
	if err := json.Unmarshal(want, &legacy); err != nil {
		t.Fatal(err)
	}
	for i := range legacy.Clients {
		if legacy.Clients[i].Client == "claude" {
			legacy.Clients[i].Identity = nil
		}
	}
	want, err = json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(want)) != string(got) {
		t.Fatalf("fixture differs:\n%s", got)
	}
	for _, forbidden := range []string{"private-account-sentinel", "private-key-sentinel", "context_generation", "association_cycle_seq", "baseline_"} {
		if strings.Contains(string(got), forbidden) {
			t.Fatal("private value or field", forbidden)
		}
	}
}

func TestSubscriptionProjectionExpiryAndFailure(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC().Truncate(time.Second)
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	read := func(now time.Time) SubscriptionClient {
		t.Helper()
		sub, err := (Service{Now: func() time.Time { return now }}).BuildQuotaCommandSubscription(context.Background(), core, nil)
		if err != nil {
			t.Fatal(err)
		}
		return subscriptionFor(t, sub, "claude")
	}
	until := at.Add(10 * time.Minute)
	for _, tc := range []struct {
		now     time.Time
		current bool
	}{{at.Add(-1), false}, {at, true}, {until, true}, {until.Add(1), false}} {
		i := read(tc.now).Identity
		if (i.Freshness == "current") != tc.current || (i.CurrentUntil != nil) != tc.current {
			t.Fatal(i)
		}
		if tc.current && *i.CurrentUntil != until.Format(time.RFC3339Nano) {
			t.Fatal("wrong expiry")
		}
	}
	projectionSQL(t, core, `UPDATE quota_cycle SET revalidate_seq=4`)
	if i := read(at).Identity; i.Freshness != "last_read" || i.CurrentUntil != nil {
		t.Fatal("revalidation floor accepted an old success", i)
	}
	projectionSQL(t, core, `UPDATE quota_cycle SET revalidate_seq=1`)
	projectionSQL(t, core, `UPDATE quota_identities SET attempt_cycle_seq=5,failure_cycle_seq=5,attempt_failure='probe_failed',attempted_at=?`, until.Format(time.RFC3339Nano))
	c := read(until)
	i := c.Identity
	if i.State != "unknown" || *i.UnknownReason != "probe_failed" || i.Freshness != "last_read" || i.CurrentUntil != nil || i.EmailMasked == nil || i.QuotaAssociation != nil || *i.FailureAt != until.Format(time.RFC3339Nano) {
		t.Fatal("wrong last-read state", i)
	}
}

func TestCodexProjectionExpiryFailureAndAssociation(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC().Truncate(time.Second)
	projectionSeed(t, core, at)
	read := func(now time.Time) SubscriptionClient {
		t.Helper()
		sub, err := (Service{}).BuildSubscription(context.Background(), core, now)
		if err != nil {
			t.Fatal(err)
		}
		return subscriptionFor(t, sub, "codex")
	}
	until := at.Add(10 * time.Minute)
	for _, tc := range []struct {
		now     time.Time
		current bool
	}{{at.Add(-1), false}, {at, true}, {until, true}, {until.Add(1), false}} {
		i := read(tc.now).Identity
		if (i.Freshness == "current") != tc.current || (i.CurrentUntil != nil) != tc.current || (*i.QuotaAssociation == "confirmed") != tc.current {
			t.Fatal(i)
		}
		if tc.current && *i.CurrentUntil != until.Format(time.RFC3339Nano) {
			t.Fatal("wrong expiry")
		}
	}
	projectionSQL(t, core, `UPDATE quota_cycle SET revalidate_seq=4`)
	if i := read(at).Identity; i.Freshness != "last_read" || i.CurrentUntil != nil || *i.QuotaAssociation != "unconfirmed" {
		t.Fatal("revalidation floor accepted an old success", i)
	}
	projectionSQL(t, core, `UPDATE quota_cycle SET revalidate_seq=1`)
	projectionSQL(t, core, `UPDATE quota_identities SET association='' WHERE client='codex'`)
	if *read(at).Identity.QuotaAssociation != "unconfirmed" {
		t.Fatal("sequence alone is not proof")
	}
	projectionSQL(t, core, `UPDATE quota_identities SET attempt_cycle_seq=5,failure_cycle_seq=5,attempt_failure='probe_failed',attempted_at=? WHERE client='codex'`, until.Format(time.RFC3339Nano))
	projectionSQL(t, core, `UPDATE quota_envelopes_v2 SET plan='',plan_unsafe=1,plan_reason='not_reported' WHERE client='codex'`)
	c := read(until)
	if c.Plan != nil || *c.PlanReason != "not_reported" || c.PlanDisplay.Reason == nil || *c.PlanDisplay.Reason != "unsafe_value" || len(c.PlanDisplay.Raw) != 0 {
		t.Fatal("unsafe plan projection", c.PlanDisplay)
	}
	i := c.Identity
	if i.State != "unknown" || *i.UnknownReason != "probe_failed" || i.Freshness != "last_read" || i.CurrentUntil != nil || i.EmailMasked == nil || i.QuotaAssociation != nil || *i.FailureAt != until.Format(time.RFC3339Nano) {
		t.Fatal("wrong last-read state", i)
	}
}

func TestSubscriptionServingOverlay(t *testing.T) {
	s, core, _ := newServingFixture(t)
	now := s.now()
	projectionSeed(t, core, now)
	ctx := context.Background()
	req := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
	if err != nil || !bootstrap.Payload.Data.Subscription.Available || bootstrap.Payload.Data.Subscription.Projection == nil {
		t.Fatal("missing bootstrap subscription", err)
	}
	pub, err := s.PublishServingSnapshot(ctx, req, true)
	if err != nil {
		t.Fatal(err)
	}
	projectionSQL(t, core, `DELETE FROM quota_windows_v2 WHERE client='claude';
	INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason,capture_gate,failure,failure_detail,failure_observed_at)
	VALUES('claude',2,'2026-10-12T12:00:00Z','context_changed','blocked','parse_failed','shape_invalid','2026-10-12T12:01:00Z')`)
	for _, read := range []func() (ServingSnapshot, error){func() (ServingSnapshot, error) { return s.ReadServingSnapshot(ctx) }, func() (ServingSnapshot, error) { return s.ReadOrBootstrapServingSnapshot(ctx, req) }} {
		recovered, err := read()
		if err != nil {
			t.Fatal(err)
		}
		c := subscriptionFor(t, recovered.Payload.Data.Subscription, "claude")
		if recovered.Header.PublicationID != pub.Header.PublicationID || recovered.Header.Freshness != "stale" ||
			c.QuotaContext == nil || c.QuotaContext.Reason != "context_changed" || c.Failure != nil || c.FailureDetail != nil ||
			!reasonIs(c.ResetAllowanceReason, quota.ReasonNotReported) || len(c.Windows) != 0 {
			t.Fatal("returned cached subscription", c)
		}
	}
	projectionSQL(t, core, `UPDATE quota_envelopes_v2 SET confirmed_generation=context_generation,invalidated_at='',invalidated_reason='',capture_gate='open',failure='',failure_detail='',source='claude_prose',observed_at='2026-10-12T12:03:00Z' WHERE client='claude';
	INSERT INTO quota_windows_v2(client,window_key,source,observed_at,used_percent,resets_at,context_generation) VALUES('claude','five_hour','claude_prose','2026-10-12T12:03:00Z',11,'2026-10-12T13:00:00Z',2)`)
	reconfirmed, err := s.ReadServingSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := subscriptionFor(t, reconfirmed.Payload.Data.Subscription, "claude")
	if c.QuotaContext != nil || c.FailureDetail != nil || len(c.Windows) != 1 || c.Windows[0].UsedPercent == nil ||
		*c.Windows[0].UsedPercent != 11 || c.AttributionConfirmed {
		t.Fatal(c)
	}
	projectionSQL(t, core, `UPDATE settings SET value='broken' WHERE key='quota.probe'`)
	invalid, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if invalid.Payload.Data.Subscription.Available || len(invalid.Payload.Data.Subscription.Clients) != 0 || invalid.Payload.Data.Subscription.Projection != nil {
		t.Fatal("reused cached proof on read failure")
	}
	// All other payload fields retain their cached values.
	invalid.Payload.Data.Subscription = pub.Payload.Data.Subscription
	a, _ := json.Marshal(invalid.Payload)
	b, _ := json.Marshal(pub.Payload)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("failed projection changed the rest of the envelope")
	}
}

func TestSubscriptionLegacyProjection(t *testing.T) {
	for _, version := range []int{27, 28, 29, 30, 35} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			s, core, _ := newServingFixture(t)
			at := s.now()
			projectionSeed(t, core, at)
			projectionSQL(t, core, `ALTER TABLE usage_source_files DROP COLUMN antigravity_proof`)
			projectionSQL(t, core, `ALTER TABLE quota_envelopes_v2 RENAME TO quota_envelopes;
				ALTER TABLE quota_windows_v2 RENAME TO quota_windows;
				INSERT INTO quota_envelopes(client,failure,failure_at) VALUES('claude','parse_failed','2026-10-12T10:00:00Z')`)
			if version < 30 {
				projectionSQL(t, core, "ALTER TABLE quota_envelopes DROP COLUMN failure_observed_at")
			}
			if version < 28 {
				projectionSQL(t, core, "ALTER TABLE quota_envelopes DROP COLUMN backoff_until")
			}
			projectionSQL(t, core, "UPDATE schema_metadata SET version=?", version)
			ro, err := store.OpenReadOnly(context.Background(), s.StateRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			sub, err := s.BuildSubscription(context.Background(), ro, at)
			if err != nil {
				t.Fatal(err)
			}
			c, x := subscriptionFor(t, sub, "claude"), subscriptionFor(t, sub, "codex")
			if c.ObservedAt == nil || *c.ObservedAt != "2026-10-12T10:00:00Z" {
				t.Fatalf("schema %d should display legacy failure_at, got %v", version, c.ObservedAt)
			}
			if c.Identity != nil || c.QuotaContext != nil || c.FailureDetail != nil || !reasonIs(c.Failure, quota.ReasonParseFailed) || len(c.Windows) != 0 || x.Plan == nil || *x.Plan != "prolite" || x.Identity != nil || x.PlanDisplay == nil || *x.PlanDisplay.Name != "ChatGPT Pro 100" {
				t.Fatal("legacy projection or unknown failure order", version, c, x)
			}
		})
	}
}
