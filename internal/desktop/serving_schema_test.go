package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestServingCoreSchemaCompatibility(t *testing.T) {
	for current := 0; current <= store.CurrentSchemaVersion+1; current++ {
		for stored := 0; stored <= store.CurrentSchemaVersion+1; stored++ {
			want := (stored == current && current > 0 && current <= store.CurrentSchemaVersion) ||
				(current >= 32 && current <= 36 && stored >= 31 && stored < current) ||
				(stored == 37 && current == 38) ||
				((stored == 37 || stored == 38) && current == 39) ||
				(stored == 40 && current == 41) ||
				(stored == store.SourceRowIdentitySchemaVersion && current == store.QuotaRetentionSchemaVersion)
			if got := compatibleServingCoreSchema(stored, current); got != want {
				t.Errorf("stored %d, current %d: compatible=%v, want %v", stored, current, got, want)
			}
		}
	}
}

func TestServingClaudeLocalQuotaSchemaRetainsCompatiblePredecessors(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.ExecContext(ctx, `ALTER TABLE usage_source_files DROP COLUMN antigravity_proof;
		UPDATE schema_metadata SET version=?`, store.ClaudeLocalQuotaSchemaVersion); err != nil {
		t.Fatal(err)
	}
	unsafePlan := "legacy-unsafe@example.test"
	full.Payload.Data.Subscription = SubscriptionSnapshot{
		Available: true, Reading: true, Clients: []SubscriptionClient{{Client: "codex", Plan: &unsafePlan}},
	}
	for _, schema := range []int{37, 38} {
		full.Header.Generation.CoreSchema = schema
		retained, err := encodeServingSnapshot(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, retained); err != nil {
			t.Fatal(err)
		}
		old, err := s.ReadServingSnapshot(ctx)
		if err != nil || old.Header.PublicationID != full.Header.PublicationID || old.Header.Freshness != "stale" {
			t.Fatalf("schema %d publication should remain readable and stale: %v", schema, err)
		}
		for _, client := range old.Payload.Data.Subscription.Clients {
			if client.Plan != nil && *client.Plan == unsafePlan {
				t.Fatalf("schema %d retained cached plan instead of reprojecting subscription", schema)
			}
		}
	}
	// End at 36 so the bootstrap below must rebuild that publication.
	for _, schema := range []int{40, 30, 31, 32, 33, 34, 35, 36} {
		full.Header.Generation.CoreSchema = schema
		data, err := encodeServingSnapshot(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, data); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("stored schema %d, live schema %d: %v", schema, store.ClaudeLocalQuotaSchemaVersion, err)
		}
	}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || bootstrap.Header.Generation.CoreSchema != 39 || bootstrap.Header.PublicationID == full.Header.PublicationID {
		t.Fatalf("existing bootstrap used old publication: %v", err)
	}
	rebuilt, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header.Generation.CoreSchema != 39 || read.Header.PublicationID != rebuilt.Header.PublicationID {
		t.Fatalf("rebuilt current publication was not readable: schema %d, err %v", read.Header.Generation.CoreSchema, err)
	}
}

func TestServingAntigravitySchemaRequiresSameVersionPublication(t *testing.T) {
	s, core, _ := servingSchema40Fixture(t)
	ctx := context.Background()
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header.Generation.CoreSchema != 40 || read.Header.Generation.SessionSchema != 1 ||
		read.Header.PublicationID != full.Header.PublicationID || !read.Header.SessionPrepared ||
		!read.Payload.Data.Usage.Available || !read.Payload.Data.Sessions.Available {
		t.Fatalf("schema 40 publication did not serve both domains: %+v, %v", read.Header, err)
	}
	for _, schema := range []int{store.CurrentSchemaVersion + 1, store.CurrentSchemaVersion, 42, 41, 37, 38, 39} {
		full.Header.Generation.CoreSchema = schema
		data, err := encodeServingSnapshot(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, data); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("stored schema %d was accepted by core 40: %v", schema, err)
		}
	}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || bootstrap.Header.Generation.CoreSchema != 40 || bootstrap.Header.PublicationID == full.Header.PublicationID {
		t.Fatalf("bootstrap kept the schema 39 publication: %+v, %v", bootstrap.Header, err)
	}
	if _, err := core.DB.ExecContext(ctx, `UPDATE schema_metadata SET version=?`, store.CurrentSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, store.ErrSchemaAhead) {
		t.Fatalf("live schema ahead: %v", err)
	}
	if _, err := s.ReadOrBootstrapServingSnapshot(ctx, request); !errors.Is(err, store.ErrSchemaAhead) {
		t.Fatalf("bootstrap masked schema ahead: %v", err)
	}
}

func TestServingSourceRowIdentitySchemaRejectsPriorPublication(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := t.Context()
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil || full.Header.Generation.CoreSchema != store.CurrentSchemaVersion {
		t.Fatalf("current publication: %+v, %v", full.Header, err)
	}
	previous := full
	previous.Header.Generation.CoreSchema = 41
	previous.Header.PublicationID = "previous-core"
	data, err := encodeServingSnapshot(previous)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeServingSnapshot(s.StateRoot, data); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("current schema served a stored schema 41 publication: %v", err)
	}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || bootstrap.Header.Generation.CoreSchema != store.CurrentSchemaVersion || bootstrap.Header.PublicationID == previous.Header.PublicationID ||
		!bootstrap.Payload.Data.Usage.Available {
		t.Fatalf("current schema bootstrap: %+v, %v", bootstrap.Header, err)
	}
}
