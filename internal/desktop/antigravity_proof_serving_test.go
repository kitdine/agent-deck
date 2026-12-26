package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const proofServingIdentityBudget = time.Minute

func proofServingContext(t *testing.T) context.Context {
	return store.WithServingIdentityBudget(t.Context(), proofServingIdentityBudget)
}

// Start with scanned facts, then restore the pre-proof table shapes in the
// disposable fixture. The producer must read a real 40, not a relabelled 41.
func servingSchema40Fixture(t *testing.T) (Service, *store.Store, *store.Store) {
	t.Helper()
	s, core, sessions := newServingFixture(t)
	seedServingUsage(t, s, core)
	if _, err := session.Scan(t.Context(), sessions.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.Exec(`DROP TABLE usage_correction_evidence;
		DROP TABLE usage_replay_pending;
		ALTER TABLE usage_source_files DROP COLUMN client;
		ALTER TABLE usage_source_files DROP COLUMN source_kind;
		ALTER TABLE usage_source_files DROP COLUMN format_id;
		ALTER TABLE usage_source_files DROP COLUMN adapter_cursor;
		ALTER TABLE usage_source_files DROP COLUMN antigravity_proof;
		UPDATE schema_metadata SET version=40`); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.DB.Exec(`ALTER TABLE session_sources DROP COLUMN antigravity_proof`); err != nil {
		t.Fatal(err)
	}
	return s, core, sessions
}

func publish40AndUpgrade(t *testing.T, s Service, core *store.Store) (ServingSnapshot, *store.Store) {
	t.Helper()
	ctx := proofServingContext(t)
	req := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	full, err := s.PublishServingSnapshot(ctx, req, false)
	if err != nil || full.Header.Generation.CoreSchema != 40 || !full.Header.SessionPrepared ||
		!full.Payload.Data.Usage.Available || !full.Payload.Data.Sessions.Available {
		t.Fatalf("full schema 40 publication: %+v, %v", full.Header, err)
	}
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header != full.Header || read.Header.Freshness != "current" {
		t.Fatalf("schema 40 read: %+v, %v", read.Header, err)
	}
	before := servingFileDigest(t, s.StateRoot)
	// Exercise the historical 40→41 serving exception independently of
	// today's migration, which proceeds from 41 to 42.
	projectionSQL(t, core, `ALTER TABLE usage_source_files ADD COLUMN antigravity_proof BLOB;
		UPDATE schema_metadata SET version=41`)
	want := full.Header.Generation
	want.CoreSchema = 41
	if got, err := store.ReadServingGeneration(ctx, s.StateRoot); err != nil || got != want || servingFileDigest(t, s.StateRoot) != before {
		t.Fatalf("upgrade changed more than the schema: got %+v, want %+v, %v", got, want, err)
	}
	wantHeader := full.Header
	wantHeader.Freshness = "stale"
	if got, err := s.ReadServingSnapshot(ctx); err != nil || got.Header != wantHeader || servingFileDigest(t, s.StateRoot) != before {
		t.Fatalf("schema 41 did not retain the schema 40 publication unchanged on disk: %+v, %v", got.Header, err)
	}
	return read, core
}

// Leave a second billable source on disk. It must not become a fact until
// an explicit scan, even if the helper has to bootstrap from scratch.
func leaveUnscannedSource(t *testing.T, s Service) {
	t.Helper()
	dir := filepath.Join(s.Home, ".codex", "sessions")
	raw, err := os.ReadFile(filepath.Join(dir, "fixture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.ReplaceAll(raw, []byte("serving-"), []byte("unscanned-"))
	if err := os.WriteFile(filepath.Join(dir, "unscanned.jsonl"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityProofServingRetainsFullPublication(t *testing.T) {
	ctx := proofServingContext(t)
	s, core, _ := servingSchema40Fixture(t)
	full, _ := publish40AndUpgrade(t, s, core)
	req := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	want := full.Header
	want.Freshness = "stale"
	before := servingFileDigest(t, s.StateRoot)
	later := s.now().Add(time.Hour)
	s.Now = func() time.Time { return later }
	leaveUnscannedSource(t, s)
	retained, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
	if err != nil || retained.Header != want || retained.Payload.GeneratedAt != full.Payload.GeneratedAt ||
		!reflect.DeepEqual(retained.Payload.Data.Usage, full.Payload.Data.Usage) || !reflect.DeepEqual(retained.Payload.Data.Sessions, full.Payload.Data.Sessions) {
		t.Fatalf("lost or redated 40 on 41: got %+v, want %+v, %v", retained.Header, want, err)
	}
	partial, err := s.PublishServingSnapshot(ctx, req, true)
	if err != nil || partial.Header.SessionPrepared || partial.Header.Generation.CoreSchema != 41 ||
		partial.Header.PublicationID == full.Header.PublicationID || servingFileDigest(t, s.StateRoot) != before {
		t.Fatalf("narrow publication displaced full 40: %+v, %v", partial.Header, err)
	}
	next, err := s.PublishServingSnapshot(ctx, req, false)
	if err != nil || next.Header.Generation != partial.Header.Generation || !next.Header.SessionPrepared ||
		next.Header.GeneratedAt == want.GeneratedAt || next.Header.PublicationID == want.PublicationID || next.Header.Freshness != "current" {
		t.Fatalf("expected new full schema 41: %+v, %v", next.Header, err)
	}
	generation := want.Generation
	generation.CoreSchema = 41
	if read, err := s.ReadServingSnapshot(ctx); err != nil || read.Header != next.Header || read.Header.Generation != generation {
		t.Fatalf("41 did not serve the same committed facts: %+v, %v", read.Header, err)
	}
}

// Hide one required list column on the fixture's pooled read-only connection.
// The main index, its generation and the coverage tables stay intact.
func withSessionProjectionFailure(t *testing.T, ctx context.Context, root string, publish func()) {
	t.Helper()
	index, err := store.OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err := index.DB.ExecContext(ctx, `CREATE TEMP TABLE session_metadata AS SELECT * FROM main.session_metadata`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := index.DB.ExecContext(ctx, `DROP TABLE temp.session_metadata`); err != nil {
			t.Fatal(err)
		}
		if rows, err := session.List(ctx, index.DB); err != nil || len(rows) != 1 {
			t.Fatalf("session query did not recover: count=%d, %v", len(rows), err)
		}
	}()
	if _, err := index.DB.ExecContext(ctx, `ALTER TABLE temp.session_metadata DROP COLUMN last_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := session.List(ctx, index.DB); err == nil || !strings.Contains(err.Error(), "no such column: m.last_at") {
		t.Fatalf("session query failure not exercised: %v", err)
	}
	if _, err := index.ReadSourceCoverage(ctx); err != nil {
		t.Fatalf("coverage should remain readable: %v", err)
	}
	publish()
}

func TestAntigravityProofServingSessionProjectionFailure(t *testing.T) {
	for _, prior := range []string{"full 40", "missing", "invalid 40", "full 41"} {
		t.Run(prior, func(t *testing.T) {
			ctx := proofServingContext(t)
			s, core, _ := servingSchema40Fixture(t)
			full, _ := publish40AndUpgrade(t, s, core)
			req := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
			path := filepath.Join(s.StateRoot, servingFilename)
			digest := servingFileDigest(t, s.StateRoot)
			switch prior {
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "invalid 40":
				treeWarninglessServing(t, path, treeWarninglessServingContent)
			case "full 41":
				current, err := s.PublishServingSnapshot(ctx, req, false)
				if err != nil || !current.Header.SessionPrepared || current.Header.Generation.CoreSchema != 41 {
					t.Fatalf("expected full 41 control: %+v, %v", current.Header, err)
				}
				full = current
			}

			later := s.now().Add(time.Minute)
			s.Now = func() time.Time { return later }
			var partial ServingSnapshot
			withSessionProjectionFailure(t, ctx, s.StateRoot, func() {
				var err error
				partial, err = s.PublishServingSnapshot(ctx, req, false)
				if err != nil || partial.Header.SessionPrepared || partial.Payload.Data.Sessions.Available ||
					!partial.Payload.Partial || !slices.Contains(partial.Payload.Warnings, "sessions_unavailable") ||
					partial.Header.Generation.CoreSchema != 41 || partial.Header.PublicationID == full.Header.PublicationID {
					t.Fatalf("expected honest partial result: %+v, %v, %v", partial.Header, partial.Payload.Warnings, err)
				}
				got, err := s.ReadOrBootstrapServingSnapshot(ctx, req)
				if prior == "full 40" {
					want := full.Header
					want.Freshness = "stale"
					if err != nil || got.Header != want || servingFileDigest(t, s.StateRoot) != digest ||
						!reflect.DeepEqual(got.Payload.Data.Sessions, full.Payload.Data.Sessions) {
						t.Fatalf("failed projection displaced full 40: schema=%d prepared=%t freshness=%s, %v",
							got.Header.Generation.CoreSchema, got.Header.SessionPrepared, got.Header.Freshness, err)
					}
				} else if err != nil || got.Header != partial.Header {
					t.Fatalf("unexpected change to partial publication for %s: %+v, %v", prior, got.Header, err)
				}
			})
			retry, err := s.PublishServingSnapshot(ctx, req, false)
			if err != nil || !retry.Header.SessionPrepared || !retry.Payload.Data.Sessions.Available ||
				retry.Header.Generation.CoreSchema != 41 || retry.Header.Freshness != "current" ||
				retry.Header.PublicationID == full.Header.PublicationID || retry.Header.PublicationID == partial.Header.PublicationID {
				t.Fatalf("successful retry failed to replace the publication: %+v, %v", retry.Header, err)
			}
			if got, err := s.ReadOrBootstrapServingSnapshot(ctx, req); err != nil || got.Header != retry.Header {
				t.Fatalf("retry did not persist: %+v, %v", got.Header, err)
			}
		})
	}
}

func TestAntigravityProofServingUncertainPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name      string
		todayOnly bool
	}{
		{"session failure", false},
		{"today only", true},
		{"caller canceled", true},
	} {
		test := func(t *testing.T) {
			// Close the process-owned SQLite pools before leaving the virtual clock.
			t.Cleanup(func() { _ = store.CloseReadPools() })
			s, core, _ := servingSchema40Fixture(t)
			full, _ := publish40AndUpgrade(t, s, core)
			digest := servingFileDigest(t, s.StateRoot)
			req := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
			ctx, cancel := context.WithCancel(proofServingContext(t))
			defer cancel()
			later := s.now().Add(time.Minute)
			s.Now = func() time.Time { return later }
			var partial ServingSnapshot
			publish := func() {
				// Measure the identical preparation without persistence. The next
				// clock read checks the cached day between its two identity reads.
				probe := s
				preparation := 0
				probe.Now = func() time.Time { preparation++; return later }
				if _, err := probe.prepareServingSnapshot(ctx, req, tc.todayOnly, false); err != nil {
					t.Fatal(err)
				}
				calls := 0
				probe.Now = func() time.Time {
					calls++
					if calls == preparation+1 {
						if tc.name == "caller canceled" {
							cancel()
						} else {
							// Advance virtual time until only the generation reader expires.
							<-time.After(proofServingIdentityBudget + time.Millisecond)
						}
					}
					return later
				}
				var err error
				partial, err = probe.PublishServingSnapshot(ctx, req, tc.todayOnly)
				if calls != preparation+1 {
					t.Fatalf("missed cached day check: preparation=%d calls=%d", preparation, calls)
				}
				if tc.name == "caller canceled" {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("caller cancellation lost: %v", err)
					}
					return
				}
				if err != nil || ctx.Err() != nil || partial.Header.Generation.CoreSchema != 41 ||
					partial.Header.PublicationID == "" || partial.Header.PublicationID == full.Header.PublicationID ||
					partial.Header.SessionPrepared || !partial.Payload.Partial || partial.Payload.Data.Sessions.Available ||
					!slices.Contains(partial.Payload.Warnings, "sessions_unavailable") {
					t.Fatalf("expected the real partial 41: %+v, %v", partial.Header, err)
				}
			}
			if tc.todayOnly {
				publish()
			} else {
				withSessionProjectionFailure(t, ctx, s.StateRoot, publish)
			}

			want := full.Header
			want.Freshness = "stale"
			retryCtx := proofServingContext(t)
			got, err := s.ReadOrBootstrapServingSnapshot(retryCtx, req)
			if err != nil || got.Header != want || servingFileDigest(t, s.StateRoot) != digest || got.Payload.Data.Sessions.Total != 1 ||
				!reflect.DeepEqual(got.Payload.Data.Sessions, full.Payload.Data.Sessions) {
				t.Fatalf("unverified full lost: schema=%d prepared=%t freshness=%s sessions=%d err=%v",
					got.Header.Generation.CoreSchema, got.Header.SessionPrepared, got.Header.Freshness, got.Payload.Data.Sessions.Total, err)
			}
			retry, err := s.PublishServingSnapshot(retryCtx, req, false)
			if err != nil || !retry.Header.SessionPrepared || retry.Header.Generation.CoreSchema != 41 ||
				retry.Header.Freshness != "current" || retry.Header.PublicationID == partial.Header.PublicationID {
				t.Fatalf("full retry: %+v, %v", retry.Header, err)
			}
			if got, err := s.ReadServingSnapshot(retryCtx); err != nil || got.Header != retry.Header {
				t.Fatalf("retry did not persist: %+v, %v", got.Header, err)
			}
		}
		t.Run(tc.name, func(t *testing.T) { synctest.Test(t, test) })
	}
}

func TestAntigravityProofServingReadDisposition(t *testing.T) {
	ctx := proofServingContext(t)
	s, core, _ := newServingFixture(t)
	check := func(reader Service, want servingReadState, cause error) {
		t.Helper()
		got, state, err := reader.readServingSnapshot(ctx, nil)
		if state != want || !errors.Is(err, cause) || got.Header.PublicationID != "" {
			t.Fatalf("read state=%d, error=%v, id=%q; want state=%d, error=%v", state, err, got.Header.PublicationID, want, cause)
		}
	}
	noDatabase := s
	noDatabase.StateRoot = filepath.Join(t.TempDir(), ".agentdeck")
	if err := os.Mkdir(noDatabase.StateRoot, 0700); err != nil {
		t.Fatal(err)
	}
	check(noDatabase, servingUnconfirmed, os.ErrNotExist)
	check(s, servingMissing, os.ErrNotExist)
	if err := writeServingSnapshot(s.StateRoot, []byte("{")); err != nil {
		t.Fatal(err)
	}
	check(s, servingRejected, ErrServingInvalid)

	if _, err := s.PublishServingSnapshot(ctx, Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}, false); err != nil {
		t.Fatal(err)
	}
	changed := s
	changed.Now = func() time.Time {
		if err := core.MintDerivedSnapshotEpoch(ctx); err != nil {
			t.Fatal(err)
		}
		return s.now()
	}
	// A moving identity is inconclusive. The same old file against the
	// settled new identity is a definite mismatch.
	check(changed, servingUnconfirmed, ErrServingInvalid)
	check(s, servingRejected, ErrServingInvalid)
}

func TestAntigravityProofServingRechecksGeneration(t *testing.T) {
	s, core, _ := servingSchema40Fixture(t)
	_, core = publish40AndUpgrade(t, s, core)
	reader := s
	reader.Now = func() time.Time {
		if err := core.MintDerivedSnapshotEpoch(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s.now()
	}
	if _, err := reader.ReadServingSnapshot(proofServingContext(t)); !errors.Is(err, ErrServingInvalid) {
		t.Fatalf("accepted identity change during read: %v", err)
	}
}

func TestAntigravityProofServingReprojectsSubscription(t *testing.T) {
	s, core, _ := servingSchema40Fixture(t)
	projectionSeed(t, core, s.now())
	full, current := publish40AndUpgrade(t, s, core)
	if len(subscriptionFor(t, full.Payload.Data.Subscription, "claude").Windows) == 0 {
		t.Fatal("no cached observation to invalidate")
	}
	projectionSQL(t, current, "DELETE FROM quota_windows_v2 WHERE client='claude'")
	want := full.Header
	want.Freshness = "stale"
	ctx := proofServingContext(t)
	read, err := s.ReadServingSnapshot(ctx)
	if err != nil || read.Header != want || !read.Payload.Data.Subscription.Available ||
		len(subscriptionFor(t, read.Payload.Data.Subscription, "claude").Windows) != 0 {
		t.Fatalf("retained old subscription: %+v, %v", read.Header, err)
	}
	projectionSQL(t, current, "UPDATE settings SET value='broken' WHERE key='quota.probe'")
	failed, err := s.ReadServingSnapshot(ctx)
	if err != nil || failed.Header != want || !reflect.DeepEqual(failed.Payload.Data.Subscription, unavailableSubscription()) {
		t.Fatalf("failed projection did not isolate subscription: %+v, %v", failed.Header, err)
	}
	failed.Payload.Data.Subscription = full.Payload.Data.Subscription
	if !reflect.DeepEqual(failed.Payload, full.Payload) {
		t.Fatal("failed projection changed non-subscription data")
	}
}

func TestAntigravityProofServingRevisionAndPricing(t *testing.T) {
	for _, reason := range []string{"usage", "session", "pricing"} {
		t.Run(reason, func(t *testing.T) {
			s, core, sessions := newServingFixture(t)
			ctx := proofServingContext(t)
			seedServingUsage(t, s, core)
			now := time.Date(2026, 10, 12, 23, 59, 30, 0, time.UTC)
			s.Location = time.FixedZone("fixture", -4*60*60)
			s.Now = func() time.Time { return now }
			full, err := s.PublishServingSnapshot(ctx, Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}, false)
			if err != nil || full.Header.Freshness != "current" || full.Header.Generation.CoreSchema != 42 || full.Payload.Data.Pricing == nil {
				t.Fatalf("initial publication: %+v, %v", full.Header, err)
			}
			if got, err := s.ReadServingSnapshot(ctx); err != nil || got.Header != full.Header {
				t.Fatalf("expected fresh 42 control before %s change: %+v, %v", reason, got.Header, err)
			}
			switch reason {
			case "usage":
				projectionSQL(t, core, "UPDATE serving_generation SET revision=revision+1")
			case "session":
				projectionSQL(t, sessions, "UPDATE serving_generation SET revision=revision+1")
			case "pricing":
				now = now.Add(time.Minute)
			}
			full.Header.Freshness = "stale"
			if got, err := s.ReadServingSnapshot(ctx); err != nil || got.Header != full.Header {
				t.Fatalf("changed %s: %+v, %v", reason, got.Header, err)
			}
		})
	}
}

func TestAntigravityProofServingFileMetadata(t *testing.T) {
	// Exercise another owner's metadata without changing any filesystem owner.
	valid := unix.Stat_t{Mode: unix.S_IFREG | 0600, Uid: uint32(os.Getuid()), Size: servingMaxBytes}
	if !validServingFile(valid) {
		t.Fatal("private file at the limit rejected")
	}
	foreign, pipe, public, large := valid, valid, valid, valid
	foreign.Uid++
	pipe.Mode = unix.S_IFIFO | 0600
	public.Mode |= 0040
	large.Size++
	if validServingFile(foreign) || validServingFile(pipe) || validServingFile(public) || validServingFile(large) {
		t.Fatal("accepted unsafe serving file metadata")
	}
}

func TestAntigravityProofServingDoesNotRelaxDerivedCache(t *testing.T) {
	s, root := derivedCacheFixtureService(t)
	ctx := t.Context()
	if err := s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
		t.Fatal(err)
	}
	doc, err := readDerivedSnapshotCache(s.derivedSnapshotCachePath())
	if err != nil || doc.Header.SchemaVersion != 42 {
		t.Fatalf("current derived cache: %v", err)
	}
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if _, hit := s.loadDerivedSnapshotCache(ctx, core, fixtureNow, WireVersion); !hit {
		t.Fatal("valid derived cache missed")
	}
	for _, tc := range []struct {
		name   string
		change func(*derivedSnapshotCacheHeader)
	}{
		{"schema", func(h *derivedSnapshotCacheHeader) { h.SchemaVersion = 40 }},
		{"algorithm", func(h *derivedSnapshotCacheHeader) { h.AlgorithmVersion-- }},
		{"usage parser", func(h *derivedSnapshotCacheHeader) { h.UsageParserVersion-- }},
		{"session parser", func(h *derivedSnapshotCacheHeader) { h.SessionParserVersion-- }},
		{"pricing", func(h *derivedSnapshotCacheHeader) { h.CompiledPricing += "-old" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := doc.Header
			tc.change(&header)
			raw, err := encodeDerivedSnapshotCache(header, doc.Payload)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeDerivedSnapshotCache(s.derivedSnapshotCachePath(), raw); err != nil {
				t.Fatal(err)
			}
			if _, hit := s.loadDerivedSnapshotCache(ctx, core, fixtureNow, WireVersion); hit {
				t.Fatal("accepted incompatible derived cache")
			}
		})
	}
}

func TestAntigravityProofServingRejectsInvalidPredecessors(t *testing.T) {
	ctx := proofServingContext(t)
	s, core, _ := servingSchema40Fixture(t)
	// A committed but unmeasured occurrence exercises the v0.9.0 omission.
	projectionSQL(t, core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
VALUES('codex:response:fixture','codex','conflict','turn','2026-10-12T09:00:00Z','','fixture',10);
INSERT INTO usage_request_facts(event_key,facts_json) VALUES('codex:response:fixture',
'{"source":"codex_jsonl","association":"rollout_response","codex_rollout":{"scope":"execution","measured":false,"warning":"session_tree_response_conflict"}}');`)
	full, _ := publish40AndUpgrade(t, s, core)
	if !slices.Contains(full.Payload.Data.Usage.Warnings, treeConflictWarning) {
		t.Fatal("missing schema 40 warning control")
	}
	leaveUnscannedSource(t, s)
	path := filepath.Join(s.StateRoot, servingFilename)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc servingDocument
	if err := json.Unmarshal(original, &doc); err != nil || doc.ContentVersion != 3 {
		t.Fatalf("expected content 3: %v", err)
	}
	want := full.Header.Generation
	want.CoreSchema = 41
	checkFallback := func(t *testing.T) {
		t.Helper()
		info, statErr := os.Lstat(path)
		var digest [32]byte
		if statErr == nil {
			digest = servingFileDigest(t, s.StateRoot)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal(statErr)
		}
		if _, err := s.ReadServingSnapshot(ctx); err == nil {
			t.Fatal("accepted invalid schema 40 publication")
		}
		got, err := s.ReadOrBootstrapServingSnapshot(ctx, Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit})
		if err != nil || got.Header.PublicationID == "" || got.Header.PublicationID == full.Header.PublicationID ||
			got.Header.Generation != want || got.Header.SessionPrepared || got.Payload.Data.Sessions.Available || !got.Payload.Partial {
			t.Fatalf("expected read-only bootstrap: %+v, %v", got.Header, err)
		}
		usage := got.Payload.Data.Usage
		if !usage.Available || usage.Tokens["input_tokens"] != 21 || !slices.Contains(usage.Warnings, treeConflictWarning) {
			t.Fatalf("lost committed facts or warnings: %v, %v", usage.Tokens, usage.Warnings)
		}
		for _, scope := range usage.Presentation.Scopes {
			if len(scope.Periods.Items) > 1 || scope.Rhythm.Available {
				t.Fatal("bootstrap returned historical periods")
			}
		}
		after, err := os.Lstat(path)
		if statErr == nil {
			if err != nil || !os.SameFile(info, after) || info.Mode() != after.Mode() || info.ModTime() != after.ModTime() ||
				digest != servingFileDigest(t, s.StateRoot) {
				t.Fatal("bootstrap rewrote the rejected publication")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("bootstrap persisted a missing publication")
		}
		if generation, err := store.ReadServingGeneration(ctx, s.StateRoot); err != nil || generation != want {
			t.Fatalf("bootstrap changed committed generation: %+v, %v", generation, err)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*ServingSnapshot)
	}{
		{"format", func(p *ServingSnapshot) { p.Header.FormatVersion++ }},
		{"wire", func(p *ServingSnapshot) { p.Header.WireVersion++ }},
		{"projection", func(p *ServingSnapshot) { p.Header.ProjectionVersion++ }},
		{"id", func(p *ServingSnapshot) { p.Header.PublicationID = "" }},
		{"root", func(p *ServingSnapshot) { p.Header.Generation.StateIdentity = "another-root" }},
		{"core epoch", func(p *ServingSnapshot) { p.Header.Generation.CoreEpoch++ }},
		{"session epoch", func(p *ServingSnapshot) { p.Header.Generation.SessionEpoch++ }},
		{"session schema", func(p *ServingSnapshot) { p.Header.Generation.SessionSchema++ }},
		{"skipped client scope", func(p *ServingSnapshot) { p.Header.Generation.CoreSchema = 39 }},
		{"future", func(p *ServingSnapshot) { p.Header.Generation.CoreSchema = 43 }},
		{"envelope schema", func(p *ServingSnapshot) { p.Payload.SchemaVersion++ }},
		{"command", func(p *ServingSnapshot) { p.Payload.Command = "desktop.bootstrap" }},
		{"payload wire", func(p *ServingSnapshot) { p.Payload.Data.WireVersion++ }},
		{"data date", func(p *ServingSnapshot) { p.Payload.Data.GeneratedAt = p.Header.WindowStart }},
		{"envelope date", func(p *ServingSnapshot) { p.Payload.GeneratedAt = p.Header.WindowStart }},
		{"freshness", func(p *ServingSnapshot) { p.Header.Freshness = "unknown" }},
		{"timezone", func(p *ServingSnapshot) { p.Header.Timezone = "Etc/UTC" }},
		{"start", func(p *ServingSnapshot) { p.Header.WindowStart = "2026-10-11T00:00:00Z" }},
		{"end", func(p *ServingSnapshot) { p.Header.WindowEnd = "2026-10-14T00:00:00Z" }},
		{"past day", func(p *ServingSnapshot) {
			p.Header.GeneratedAt = "2026-10-11T23:59:59Z"
			p.Payload.GeneratedAt, p.Payload.Data.GeneratedAt = p.Header.GeneratedAt, p.Header.GeneratedAt
		}},
		{"end exclusive", func(p *ServingSnapshot) {
			p.Header.GeneratedAt = p.Header.WindowEnd
			p.Payload.GeneratedAt, p.Payload.Data.GeneratedAt = p.Header.GeneratedAt, p.Header.GeneratedAt
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p ServingSnapshot
			if err := json.Unmarshal(doc.Body, &p); err != nil {
				t.Fatal(err)
			}
			tc.change(&p)
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			persistServingBody(t, s.StateRoot, body)
			checkFallback(t)
		})
	}
	for _, tc := range []struct {
		name   string
		change func(*servingDocument)
	}{
		{"document format", func(d *servingDocument) { d.FormatVersion++ }},
		{"content", func(d *servingDocument) { d.ContentVersion = 2 }},
		{"compiled pricing", func(d *servingDocument) { d.CompiledPricing += "-changed" }},
		{"checksum", func(d *servingDocument) { d.Checksum = strings.Repeat("0", len(d.Checksum)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := doc
			tc.change(&d)
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeServingSnapshot(s.StateRoot, raw); err != nil {
				t.Fatal(err)
			}
			checkFallback(t)
		})
	}
	for _, name := range []string{"v0.9.0", "permissions", "symlink", "oversize", "truncated", "missing"} {
		t.Run(name, func(t *testing.T) {
			if err := writeServingSnapshot(s.StateRoot, original); err != nil {
				t.Fatal(err)
			}
			var err error
			switch name {
			case "v0.9.0":
				treeWarninglessServing(t, path, treeWarninglessServingContent)
			case "permissions":
				err = os.Chmod(path, 0644)
			case "symlink":
				if err := os.Rename(path, path+".target"); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(path+".target", path)
			case "oversize":
				// Whitespace padding leaves a valid document if a reader ignores the size.
				err = os.WriteFile(path, append(original, bytes.Repeat([]byte(" "), servingMaxBytes+1-len(original))...), 0600)
			case "truncated":
				err = os.Truncate(path, int64(len(original)/2))
			case "missing":
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			checkFallback(t)
		})
	}
}
