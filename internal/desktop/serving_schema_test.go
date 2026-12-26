package desktop

import (
	"errors"
	"reflect"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

func TestServingCoreSchemaCompatibility(t *testing.T) {
	for current := 0; current <= 46; current++ {
		for stored := 0; stored <= 46; stored++ {
			want := (stored == current && current > 0 && current <= 45) ||
				(current >= 32 && current <= 36 && stored >= 31 && stored < current) ||
				(stored == 37 && current == 38) ||
				((stored == 37 || stored == 38) && current == 39) ||
				(stored == 40 && current == 41)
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

func TestServingIncrementalIngestSchemaRequiresSameVersionPublication(t *testing.T) {
	s, core, sessions := servingPredecessorFixture(t)
	ctx := t.Context()
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header.Generation.CoreSchema != 45 || read.Header.Generation.SessionSchema != 2 ||
		read.Header.PublicationID != full.Header.PublicationID || !read.Header.SessionPrepared ||
		!read.Payload.Data.Usage.Available || !read.Payload.Data.Sessions.Available {
		t.Fatalf("schema 45 publication did not serve both domains: %+v, %v", read.Header, err)
	}
	// Schema 45 adds history state that no older publication describes, and 44
	// is a reserved step that never publishes.
	for _, stored := range []struct{ core, session int }{{46, 2}, {44, 2}, {43, 2}, {42, 2}, {41, 2}, {40, 1}, {45, 1}, {45, 3}, {43, 1}, {42, 1}} {
		full.Header.Generation.CoreSchema, full.Header.Generation.SessionSchema = stored.core, stored.session
		data, err := encodeServingSnapshot(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeServingSnapshot(s.StateRoot, data); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("stored %+v was accepted by core 45: %v", stored, err)
		}
	}
	bootstrap, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
	if err != nil || bootstrap.Header.Generation.CoreSchema != 45 || bootstrap.Header.PublicationID == full.Header.PublicationID ||
		!bootstrap.Payload.Data.Usage.Available {
		t.Fatalf("bootstrap kept the rejected publication: %+v, %v", bootstrap.Header, err)
	}
	for _, ahead := range []struct {
		db              *store.Store
		newer, restored string
	}{
		{core, `UPDATE schema_metadata SET version=46`, `UPDATE schema_metadata SET version=45`},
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
