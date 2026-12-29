package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestServingCoreSchemaCompatibility(t *testing.T) {
	for current := 0; current <= 47; current++ {
		for stored := 0; stored <= 47; stored++ {
			want := (stored == current && current > 0 && current <= 46) ||
				(current >= 32 && current <= 36 && stored >= 31 && stored < current) ||
				(stored == 37 && current == 38) ||
				((stored == 37 || stored == 38) && current == 39) ||
				(stored == 40 && current == 41) ||
				(stored == 45 && current == 46)
			if got := compatibleServingCoreSchema(stored, current); got != want {
				t.Errorf("stored %d, current %d: compatible=%v, want %v", stored, current, got, want)
			}
		}
	}
}

func TestServingGenerationRequiresCurrentStorageOnBothSides(t *testing.T) {
	for stored := 0; stored <= 3; stored++ {
		for current := 0; current <= 3; current++ {
			got := compatibleServingGeneration(store.ServingGeneration{CoreSchema: store.CurrentSchemaVersion, SessionSchema: stored},
				store.ServingGeneration{CoreSchema: store.CurrentSchemaVersion, SessionSchema: current})
			if want := stored == 2 && current == 2; got != want {
				t.Errorf("stored storage %d, current storage %d: compatible=%v, want %v", stored, current, got, want)
			}
		}
	}
}

// A state root of an older release stays unchanged on disk: its publication is
// not served and no new one is made from it until both databases are upgraded.
func TestServingOldStoragePairIsNeitherReadNorPublished(t *testing.T) {
	s, core, sessions := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := t.Context()
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	projectionSQL(t, core, storetest.CoreSchema42)
	projectionSQL(t, sessions, storetest.SessionStorage1)
	for _, schema := range []int{store.AntigravityProofSchemaVersion, store.SourceRowIdentitySchemaVersion} {
		projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, schema)
		generation, err := store.ReadServingGeneration(ctx, s.StateRoot)
		if err != nil || generation.CoreSchema != schema || generation.SessionSchema != 1 {
			t.Fatalf("old pair is not readable for inspection: %+v, %v", generation, err)
		}
		old := full
		old.Header.Generation = generation
		data, err := encodeServingSnapshot(old)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, data); err != nil {
			t.Fatal(err)
		}
		before := servingFileDigest(t, s.StateRoot)
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("schema %d publication was served: %v", schema, err)
		}
		if _, err := s.ReadOrBootstrapServingSnapshot(ctx, request); !errors.Is(err, store.ErrMigrationRequired) {
			t.Fatalf("schema %d bootstrap: %v", schema, err)
		}
		if _, err := s.PublishServingSnapshot(ctx, request, false); !errors.Is(err, store.ErrMigrationRequired) {
			t.Fatalf("schema %d publication: %v", schema, err)
		}
		if after, err := store.ReadServingGeneration(ctx, s.StateRoot); err != nil || after != generation || servingFileDigest(t, s.StateRoot) != before {
			t.Fatalf("schema %d state changed: %+v, %v", schema, after, err)
		}
	}
	// Half an upgrade is not readable either.
	projectionSQL(t, core, `UPDATE schema_metadata SET version=?`, store.SourceRowIdentitySchemaVersion)
	upgraded, err := store.Open(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	upgraded.Close()
	before := servingFileDigest(t, s.StateRoot)
	if _, err := s.ReadServingSnapshot(ctx); err == nil {
		t.Fatal("served a publication from a mixed pair")
	}
	if _, err := s.PublishServingSnapshot(ctx, request, false); !errors.Is(err, store.ErrMigrationRequired) || servingFileDigest(t, s.StateRoot) != before {
		t.Fatalf("published from a mixed pair: %v", err)
	}
	index, err := store.OpenSessions(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	index.Close()
	rebuilt, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil || rebuilt.Header.Generation.CoreSchema != store.CurrentSchemaVersion || rebuilt.Header.Generation.SessionSchema != store.ServingStorageVersion ||
		rebuilt.Header.PublicationID == full.Header.PublicationID || !rebuilt.Payload.Data.Usage.Available {
		t.Fatalf("rebuilt publication: %+v, %v", rebuilt.Header, err)
	}
	if !reflect.DeepEqual(rebuilt.Payload.Data.Usage.Tokens, full.Payload.Data.Usage.Tokens) {
		t.Fatalf("upgrade changed committed usage: %v, want %v", rebuilt.Payload.Data.Usage.Tokens, full.Payload.Data.Usage.Tokens)
	}
}

func TestServingQuotaRetentionKeepsLogicalPagesAcrossMigration(t *testing.T) {
	s, core, _ := servingPredecessorFixture(t)
	ctx := proofServingContext(t)
	projectionSQL(t, core, storetest.CoreSchema45)
	req := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, req, false)
	if err != nil || full.Header.Generation.CoreSchema != 45 || !full.Header.SessionPrepared ||
		!full.Payload.Data.Usage.Available || !full.Payload.Data.Sessions.Available {
		t.Fatalf("publication before migration: %+v, %v", full.Header, err)
	}
	// Compare the same consumer view on both sides of the migration. The
	// producer also has in-memory fields that do not travel over JSON.
	prior, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
	if err != nil || prior.Header != full.Header || !prior.Payload.Data.Usage.Available || !prior.Payload.Data.Sessions.Available {
		t.Fatalf("read before migration: %+v, %v", prior.Header, err)
	}
	before := servingFileDigest(t, s.StateRoot)
	if err := store.MigrateState(ctx, s.StateRoot); err != nil {
		t.Fatal(err)
	}
	if generation, err := store.VerifyServingGeneration(ctx, s.StateRoot); err != nil || generation.CoreSchema != 46 || generation.SessionSchema != 2 {
		t.Fatalf("generation after migration: %+v, %v", generation, err)
	}
	want := full.Header
	want.Freshness = "stale"
	req.RequestID = "after-retention"
	got, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
	if err != nil || got.Header != want {
		t.Fatalf("publication after migration: %+v, want %+v, %v", got.Header, want, err)
	}
	if servingFileDigest(t, s.StateRoot) != before {
		t.Fatal("migration or read rewrote the publication")
	}
	if !reflect.DeepEqual(got.Payload.Data.Usage, prior.Payload.Data.Usage) {
		t.Fatal("migration changed the published usage")
	}
	if !reflect.DeepEqual(got.Payload.Data.Sessions, prior.Payload.Data.Sessions) {
		t.Fatal("migration changed the published sessions")
	}
	if p := got.Payload.Data.Subscription.Presentation; p == nil || p.RequestID == nil || *p.RequestID != req.RequestID {
		t.Fatalf("retained publication did not answer the new request: %+v", p)
	}
}

func TestServingQuotaRetentionRequiresCurrentOrLogicalPagesPublication(t *testing.T) {
	s, core, sessions := servingPredecessorFixture(t)
	ctx := t.Context()
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header.Generation.CoreSchema != 46 || read.Header.Generation.SessionSchema != 2 ||
		read.Header.PublicationID != full.Header.PublicationID || !read.Header.SessionPrepared ||
		!read.Payload.Data.Usage.Available || !read.Payload.Data.Sessions.Available {
		t.Fatalf("schema 46 publication did not serve both domains: %+v, %v", read.Header, err)
	}
	// Schema 45 adds history state that no older publication describes.
	for _, stored := range []struct{ core, session int }{{47, 2}, {46, 1}, {46, 3}, {44, 2}, {43, 2}, {42, 2}, {41, 2}, {40, 1}, {45, 1}, {45, 3}, {43, 1}, {42, 1}} {
		full.Header.Generation.CoreSchema, full.Header.Generation.SessionSchema = stored.core, stored.session
		data, err := encodeServingSnapshot(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, data); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("stored %+v was accepted by core 46: %v", stored, err)
		}
	}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || bootstrap.Header.Generation.CoreSchema != 46 || bootstrap.Header.PublicationID == full.Header.PublicationID ||
		!bootstrap.Payload.Data.Usage.Available {
		t.Fatalf("bootstrap kept the rejected publication: %+v, %v", bootstrap.Header, err)
	}
	for _, ahead := range []struct {
		db              *store.Store
		newer, restored string
	}{
		{core, `UPDATE schema_metadata SET version=47`, `UPDATE schema_metadata SET version=46`},
		{sessions, `UPDATE serving_generation SET schema_version=3`, `UPDATE serving_generation SET schema_version=2`},
	} {
		projectionSQL(t, ahead.db, ahead.newer)
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, store.ErrSchemaAhead) {
			t.Fatalf("%s: %v", ahead.newer, err)
		}
		if _, err := s.ReadOrBootstrapServingSnapshot(ctx, request); !errors.Is(err, store.ErrSchemaAhead) {
			t.Fatalf("bootstrap masked %s: %v", ahead.newer, err)
		}
		projectionSQL(t, ahead.db, ahead.restored)
	}
}

func TestServingPublicationVersions(t *testing.T) {
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	good, err := s.PublishServingSnapshot(t.Context(), request, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadServingSnapshot(t.Context()); err != nil || got.Header.PublicationID != good.Header.PublicationID || got.Header.UsageParserVersion != usage.ParserVersion {
		t.Fatalf("current snapshot: %+v %v", got.Header, err)
	}
	counted := func() [2]int64 {
		t.Helper()
		var totals [2]int64
		if err := core.DB.QueryRow("SELECT count(*),coalesce(sum(input_tokens),0) FROM usage_events").Scan(&totals[0], &totals[1]); err != nil || totals[0] == 0 {
			t.Fatalf("usage %v: %v", totals, err)
		}
		return totals
	}
	before := counted()
	for _, field := range []string{"format", "content", "parser"} {
		for _, delta := range []int{-1, 1} {
			t.Run(field+map[int]string{-1: "Older", 1: "Newer"}[delta], func(t *testing.T) {
				snapshot := good
				if field == "parser" {
					snapshot.Header.UsageParserVersion = usage.ParserVersion + delta
				}
				// Encode the changed body first, including its valid checksum.
				data, err := encodeServingSnapshot(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				var doc servingDocument
				if err = json.Unmarshal(data, &doc); err != nil {
					t.Fatal(err)
				}
				if field == "format" {
					doc.FormatVersion += delta
				}
				if field == "content" {
					doc.ContentVersion += delta
				}
				if data, err = json.Marshal(doc); err != nil {
					t.Fatal(err)
				}
				if err = writeServingSnapshot(s.StateRoot, data); err != nil {
					t.Fatal(err)
				}
				if got, err := s.ReadServingSnapshot(t.Context()); !errors.Is(err, ErrServingInvalid) {
					t.Fatalf("accepted %+v err=%v", got.Header, err)
				}
				rebuilt, err := s.ReadOrBootstrapServingSnapshot(t.Context(), request)
				if err != nil || rebuilt.Header.PublicationID == good.Header.PublicationID || rebuilt.Header.UsageParserVersion != usage.ParserVersion || rebuilt.Header.Generation != good.Header.Generation {
					t.Fatalf("fallback %+v %v", rebuilt.Header, err)
				}
				if after, err := os.ReadFile(filepath.Join(s.StateRoot, servingFilename)); err != nil || !bytes.Equal(after, data) || counted() != before {
					t.Fatalf("fallback modified file or usage: %v", err)
				}
			})
		}
	}
}
