package adaptertest

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	databaseFormat = "opencode-fixture-db/v1"
	sidecarFormat  = "claude-fixture-sidecar/v1"
)

func TestMain(m *testing.M) {
	os.Exit(RunIsolated(m))
}

func logicalKey(t *testing.T, lineage, id string) sourceid.Key {
	t.Helper()
	key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, lineage, id)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestDBSessionInterfaceConformance(t *testing.T) {
	first := ingest.LogicalMark{Key: logicalKey(t, "alpha", "S"), Domain: ingest.DomainUsage, CapturedToken: "bound-01"}
	second := ingest.LogicalMark{Key: logicalKey(t, "alpha", "T"), Domain: ingest.DomainUsage, CapturedToken: "bound-02"}
	t.Run("EmptyManifest", func(t *testing.T) {
		for _, domain := range []ingest.Domain{ingest.DomainUsage, ingest.DomainSession} {
			want := ingest.DomainManifest{Domain: domain, MemberCount: 0,
				MembersDigest: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}
			if got := ingest.NewDomainManifest(domain, nil); got != want {
				t.Fatalf("empty manifest = %+v, want %+v", got, want)
			}
		}
	})
	t.Run("ManifestUsesSortedLengthPrefixedKeysAndTokens", func(t *testing.T) {
		want := ingest.DomainManifest{Domain: ingest.DomainUsage, MemberCount: 2,
			MembersDigest: "9a7c28284f217c820f85e64bc5d33c3336b81bdcf6706314bda38137270f973b"}
		for _, marks := range [][]ingest.LogicalMark{{first, second}, {second, first}} {
			if got := ingest.NewDomainManifest(ingest.DomainUsage, marks); got != want {
				t.Fatalf("manifest = %+v, want %+v", got, want)
			}
		}
	})
	t.Run("DistinctBoundsAndMemberSetsHaveDistinctManifests", func(t *testing.T) {
		both := ingest.NewDomainManifest(ingest.DomainUsage, []ingest.LogicalMark{first, second})
		changed := second
		changed.CapturedToken = "bound-03" // Same length, different captured bound.
		different := ingest.NewDomainManifest(ingest.DomainUsage, []ingest.LogicalMark{first, changed})
		if different.MemberCount != both.MemberCount || different.MembersDigest == both.MembersDigest {
			t.Fatalf("manifest did not bind the changed token: %+v -> %+v", both, different)
		}
		session := first
		session.Domain, session.CapturedToken = ingest.DomainSession, "bound-04"
		sessionOnly := ingest.NewDomainManifest(ingest.DomainSession, []ingest.LogicalMark{session})
		usageOnly := ingest.NewDomainManifest(ingest.DomainUsage, []ingest.LogicalMark{second})
		if sessionOnly.Domain != ingest.DomainSession || sessionOnly.MemberCount != 1 ||
			usageOnly.Domain != ingest.DomainUsage || usageOnly.MemberCount != 1 ||
			sessionOnly.MembersDigest == usageOnly.MembersDigest || sessionOnly.MembersDigest == both.MembersDigest {
			t.Fatalf("domain manifests lost their member identities: %+v / %+v / %+v", both, sessionOnly, usageOnly)
		}
	})
	// This checks generic segment encoding only. OpenCode keeps the same
	// locator across replacements (see TestOpenCodeContractSlot).
	t.Run("SameNativeIDWithDistinctVerifiedLineages", func(t *testing.T) {
		replacement := logicalKey(t, "beta", "S")
		if first.Key.Stored != "opencode:db-session:alpha:S" || replacement.Stored != "opencode:db-session:beta:S" ||
			replacement.Client != sourceid.OpenCode || replacement.Kind != sourceid.DBSession {
			t.Fatalf("lineage qualified keys = %+v / %+v", first.Key, replacement)
		}
	})
}

func TestDBSessionRegistryConformance(t *testing.T) {
	usageOnly := fixtureFormat(sourceid.OpenCode, sourceid.DBSession, databaseFormat)
	dualDomain := fixtureFormat(sourceid.OpenCode, sourceid.DBSession, "opencode-fixture-db-dual/v1")
	dualDomain.Domains = append(dualDomain.Domains, ingest.DomainSession)
	dualDomain.Revisions[ingest.DomainSession] = ingest.Revision{Current: 1, CompatibleSince: 1}
	registry := ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), usageOnly, dualDomain)...)
	single := ingest.SourceRow{Key: logicalKey(t, "alpha", "S"), Session: "S", FormatID: usageOnly.ID, Revision: 1}
	dual := ingest.SourceRow{Key: logicalKey(t, "alpha", "T"), Session: "T", FormatID: dualDomain.ID, Revision: 1}
	foreign := ingest.SourceRow{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/synthetic/conformance/T.jsonl"),
		Session: dual.Session, FormatID: ingest.FormatCodexRollout, Revision: 16}
	all := []ingest.SourceRow{single, dual, foreign}

	t.Run("DiscoveryAndDependencyClosure", func(t *testing.T) {
		for _, test := range []struct {
			domain     ingest.Domain
			discovered []ingest.SourceRow
			single     []sourceid.Key
		}{
			{ingest.DomainUsage, all, []sourceid.Key{single.Key}},
			{ingest.DomainSession, []ingest.SourceRow{dual, foreign}, nil},
		} {
			if got := registry.Discover(test.domain, all); !slices.Equal(got, test.discovered) {
				t.Errorf("%s discovery = %+v, want %+v", test.domain, got, test.discovered)
			}
			for _, closure := range []struct {
				session string
				keys    []sourceid.Key
			}{
				{single.Session, test.single},
				{dual.Session, []sourceid.Key{dual.Key}},
			} {
				got := registry.Dependencies(sourceid.OpenCode, closure.session, test.domain, all)
				if !got.Complete || !slices.Equal(got.Members, closure.keys) {
					t.Errorf("%s dependencies for %s = %+v, want complete closure with %v", test.domain, closure.session, got, closure.keys)
				}
			}
		}
	})

	pending := &ingest.PendingReplay{Epoch: 31, Reasons: []ingest.ReplayReason{ingest.ReasonEvidence}}
	for _, test := range []struct {
		name  string
		input ingest.ReplayInputs
		want  ingest.ReplayPlan
	}{
		{"Unchanged", ingest.ReplayInputs{Content: ingest.ContentUnchanged}, ingest.ReplayPlan{SkipBody: true}},
		{"ContentMutated", ingest.ReplayInputs{Content: ingest.ContentMutated},
			ingest.ReplayPlan{Class: ingest.ReplayFull, Reasons: []ingest.ReplayReason{ingest.ReasonMutation}}},
		{"Pending", ingest.ReplayInputs{Content: ingest.ContentUnchanged, Pending: pending},
			ingest.ReplayPlan{Class: ingest.ReplayFull, Reasons: []ingest.ReplayReason{ingest.ReasonRecovery}, Epoch: 31}},
		{"LateEvidence", ingest.ReplayInputs{Content: ingest.ContentUnchanged, Evidence: true},
			ingest.ReplayPlan{Class: ingest.ReplayFull, Reasons: []ingest.ReplayReason{ingest.ReasonEvidence}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, target := range []struct {
				row    ingest.SourceRow
				domain ingest.Domain
				want   ingest.ReplayPlan
			}{
				{single, ingest.DomainUsage, test.want},
				{single, ingest.DomainSession, ingest.ReplayPlan{}},
				{dual, ingest.DomainUsage, test.want},
				{dual, ingest.DomainSession, test.want},
			} {
				got := registry.ReplayFor(target.row, target.domain, test.input)
				want := target.want
				if got.Class != want.Class || !slices.Equal(got.Reasons, want.Reasons) ||
					got.Epoch != want.Epoch || got.SkipBody != want.SkipBody || got.MigrateRevision {
					t.Errorf("%s %s replay = %+v, want %+v", target.row.FormatID, target.domain, got, want)
				}
			}
		})
	}
}

func fixtureFormat(client sourceid.Client, kind sourceid.Kind, id string) ingest.Format {
	return ingest.Format{ID: id, Client: client, Kind: kind, Domains: []ingest.Domain{ingest.DomainUsage},
		FullOnChange: true, Revisions: map[ingest.Domain]ingest.Revision{
			ingest.DomainUsage: {Current: 1, CompatibleSince: 1},
		}}
}

func TestAdapterRecordProofConformance(t *testing.T) {
	for _, sample := range []struct {
		name      string
		format    ingest.Format
		stability ingest.KeyStability
	}{
		{"DBSession", fixtureFormat(sourceid.OpenCode, sourceid.DBSession, databaseFormat), ingest.StableKey},
		{"Sidecar", fixtureFormat(sourceid.Claude, sourceid.Sidecar, sidecarFormat), ingest.DriftingKey},
	} {
		t.Run(sample.name, func(t *testing.T) {
			format := sample.format
			old := ingest.FactIdentity{Client: format.Client, FormatID: format.ID, EventKey: string(format.Client) + ":r1",
				Thread: "execution-S", Session: "S", NativeID: "native-1", Range: "first"}
			next := old
			next.EventKey = string(format.Client) + ":r2"
			format.UsageFamily = func(fact ingest.FactIdentity) ingest.RecordFamily {
				return ingest.RecordFamily{Name: "fixture-family", Stability: sample.stability,
					Locator: ingest.ExecutionLocator{Client: fact.Client, Thread: fact.Thread, Session: fact.Session,
						NativeID: fact.NativeID, Range: fact.Range}}
			}
			var calls int
			var comparedPrior, comparedNext ingest.FactIdentity
			format.CompareUsage = func(gotOld, gotNext ingest.FactIdentity, proof ingest.UsageEvidence) ingest.UsageRelation {
				calls++
				comparedPrior, comparedNext = gotOld, gotNext
				if len(proof.Refs) != 1 {
					return ingest.UsageRelation{Kind: ingest.Unproven}
				}
				ref := proof.Refs[0]
				// The fixture supplies already-verified evidence; dispatch
				// and fallback are the registry's behavior under test.
				relation := map[string]ingest.RelationKind{"pair": ingest.SameExecution, "disjoint": ingest.Independent,
					"invalid": ingest.RelationKind(99)}[ref.Kind]
				return ingest.UsageRelation{Kind: relation, EvidenceRef: ref.Digest}
			}
			formats := append(ingest.DefaultRegistry().Formats(), format)
			registry := ingest.MustRegistry(formats...)
			wantFamily := ingest.RecordFamily{Name: "fixture-family", Stability: sample.stability,
				Locator: ingest.ExecutionLocator{Client: old.Client, Thread: old.Thread, Session: old.Session,
					NativeID: old.NativeID, Range: old.Range}}
			if got := registry.UsageFamily(old); got != wantFamily {
				t.Fatalf("registered family = %+v, want %+v", got, wantFamily)
			}
			for _, test := range []struct {
				name, kind string
				want       ingest.UsageRelation
			}{
				{"SameExecution", "pair", ingest.UsageRelation{Kind: ingest.SameExecution, EvidenceRef: "bounded"}},
				{"Independent", "disjoint", ingest.UsageRelation{Kind: ingest.Independent, EvidenceRef: "bounded"}},
				{"Unproven", "", ingest.UsageRelation{Kind: ingest.Unproven}},
				{"InvalidProofResult", "invalid", ingest.UsageRelation{Kind: ingest.Unproven}},
			} {
				t.Run(test.name, func(t *testing.T) {
					var proof ingest.UsageEvidence
					if test.kind != "" {
						proof.Refs = []ingest.EvidenceRef{{Kind: test.kind, Digest: "bounded"}}
					}
					before := calls
					if got := registry.CompareUsage(old, next, proof); got != test.want {
						t.Fatalf("registry comparison = %+v, want %+v", got, test.want)
					}
					if calls != before+1 || comparedPrior != old || comparedNext != next {
						t.Fatalf("registry must forward the original inputs once: calls=%d, prior=%+v, next=%+v",
							calls-before, comparedPrior, comparedNext)
					}
				})
			}
			t.Run("NamespaceAndSameKeyPrecedence", func(t *testing.T) {
				before := calls
				other := old
				other.Client = sourceid.Codex
				if got := registry.CompareUsage(old, other, ingest.UsageEvidence{}); got.Kind != ingest.Independent {
					t.Fatalf("cross-client comparison = %+v", got)
				}
				if got := registry.CompareUsage(old, old, ingest.UsageEvidence{}); got.Kind != ingest.SameExecution {
					t.Fatalf("same-key comparison = %+v", got)
				}
				if calls != before {
					t.Fatal("same-key and cross-client comparisons must not consult the format hook")
				}
			})
		})
	}
}

func TestSidecarReplayInterfaceConformance(t *testing.T) {
	for _, formatID := range []string{sidecarFormat, ingest.FormatClaudeModelCalls} {
		t.Run(formatID, func(t *testing.T) { sidecarReplayConformance(t, formatID) })
	}
}

func sidecarReplayConformance(t *testing.T, formatID string) {
	registry := ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(),
		fixtureFormat(sourceid.Claude, sourceid.Sidecar, sidecarFormat))...)
	main := ingest.SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/synthetic/conformance/A.jsonl"),
		FormatID: ingest.FormatClaudeProjectJSONL, Session: "A", Revision: 16}
	sidecar := ingest.SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/synthetic/conformance/A/calls.jsonl"),
		FormatID: formatID, Session: "A", Revision: 1}
	t.Run("OnlyUsageAndLateEvidenceClosure", func(t *testing.T) {
		unrelated := main
		unrelated.Key.Stored, unrelated.Session = "/synthetic/conformance/B.jsonl", "B"
		otherClient := ingest.SourceRow{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/synthetic/conformance/codex.jsonl"),
			FormatID: ingest.FormatCodexRollout, Session: "A", Revision: 16}
		all := []ingest.SourceRow{main, sidecar, unrelated, otherClient}
		usage := registry.Dependencies(sourceid.Claude, "A", ingest.DomainUsage, all)
		session := registry.Dependencies(sourceid.Claude, "A", ingest.DomainSession, all)
		if !usage.Complete || !slices.Equal(usage.Members, []sourceid.Key{main.Key, sidecar.Key}) ||
			!session.Complete || !slices.Equal(session.Members, []sourceid.Key{main.Key}) {
			t.Fatalf("late evidence dependencies: usage=%+v session=%+v", usage, session)
		}
		wantSession := []ingest.SourceRow{main, unrelated, otherClient}
		if got := registry.Discover(ingest.DomainSession, all); !slices.Equal(got, wantSession) {
			t.Fatalf("session discovery = %+v, want %+v", got, wantSession)
		}
		discovered := registry.Discover(ingest.DomainUsage, all)
		if !slices.Equal(discovered, all) {
			t.Fatalf("usage discovery = %+v, want %+v", discovered, all)
		}
		var reread []sourceid.Key
		for _, row := range discovered {
			plan := registry.ReplayFor(row, ingest.DomainUsage, ingest.ReplayInputs{
				Content: ingest.ContentUnchanged, Evidence: usage.Contains(row.Key),
			})
			if !plan.SkipBody {
				reread = append(reread, row.Key)
				if plan.Class != ingest.ReplayFull || !slices.Equal(plan.Reasons, []ingest.ReplayReason{ingest.ReasonEvidence}) {
					t.Errorf("usage reread for %s = %+v, want full replay for late evidence", row.Key.Stored, plan)
				}
			}
		}
		if want := []sourceid.Key{main.Key, sidecar.Key}; !slices.Equal(reread, want) {
			t.Errorf("usage bodies to reread = %v, want %v", reread, want)
		}
		for _, row := range wantSession {
			row.Revision = registry.ClientRevision(string(row.Key.Client), ingest.DomainSession).Current
			plan := registry.ReplayFor(row, ingest.DomainSession, ingest.ReplayInputs{Content: ingest.ContentUnchanged})
			if !plan.SkipBody || plan.Class != ingest.ReplayNone || len(plan.Reasons) != 0 {
				t.Errorf("session replay for %s = %+v, want unchanged skip", row.Key.Stored, plan)
			}
		}
	})
	t.Run("ChangedSidecarReadsFromStart", func(t *testing.T) {
		inputs := ingest.ReplayInputs{Content: ingest.ContentAppended}
		if got := registry.ReplayFor(sidecar, ingest.DomainUsage, inputs); got.Class != ingest.ReplayFull ||
			!slices.Equal(got.Reasons, []ingest.ReplayReason{ingest.ReasonMutation}) {
			t.Fatalf("changed sidecar plan = %+v", got)
		}
		if got := registry.ReplayFor(main, ingest.DomainUsage, inputs); got.Class != ingest.ReplayNone || got.SkipBody {
			t.Fatalf("ordinary transcript append plan = %+v", got)
		}
	})
	t.Run("PersistedLateEvidenceMarksAndClearsOnlySelectedClosure", func(t *testing.T) {
		_, state := isolated(t)
		open := func() *store.Store {
			t.Helper()
			db, err := store.Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			return db
		}
		db := open()
		defer func() { _ = db.Close() }()
		unrelated := main
		unrelated.Key.Stored, unrelated.Session = "/synthetic/conformance/B.jsonl", "B"
		foreign := ingest.SourceRow{Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/synthetic/conformance/codex.jsonl"),
			FormatID: ingest.FormatCodexRollout, Session: "A", Revision: 16}
		late := sidecar
		late.Key = sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/synthetic/conformance/A/late.jsonl")
		insert := func(row ingest.SourceRow) {
			t.Helper()
			_, err := db.DB.ExecContext(t.Context(), `INSERT INTO usage_source_files
			  (path,identity,size,cursor,prefix_hash,session_id,client,source_kind,format_id,parser_version)
			  VALUES (?,'fixture',0,0,'',?,?,?,?,?)`,
				row.Key.Stored, row.Session, row.Key.Client, row.Key.Kind, row.FormatID, row.Revision)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, row := range []ingest.SourceRow{main, sidecar, unrelated, foreign} {
			insert(row)
		}
		mark := func(proof string) {
			t.Helper()
			inTx(t, db.DB, true, func(tx *sql.Tx) error {
				return registry.MarkSessionReplayWithEvidence(t.Context(), tx, sourceid.Claude, "A", ingest.DomainUsage,
					ingest.ReasonEvidence, proof)
			})
		}
		capture := func(row ingest.SourceRow) ingest.UsageReplayCapture {
			t.Helper()
			got, err := ingest.CaptureUsageReplay(t.Context(), db.DB, row.Key, row.Session)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		wantCapture := func(row ingest.SourceRow, want ingest.UsageReplayCapture) {
			t.Helper()
			if got := capture(row); got != want {
				t.Fatalf("pending replay for %s = %+v, want %+v", row.Key.Stored, got, want)
			}
		}
		complete := func(row ingest.SourceRow, captured ingest.UsageReplayCapture) {
			t.Helper()
			inTx(t, db.DB, true, func(tx *sql.Tx) error {
				return registry.CompleteUsageReplay(t.Context(), tx, row.Key, captured)
			})
		}
		clearA := ingest.UsageReplayCapture{Session: "A"}

		mark("proof-v1")
		mainV1, sidecarV1 := capture(main), capture(sidecar)
		if mainV1.SourceGeneration == 0 || sidecarV1.SourceGeneration == 0 ||
			mainV1.SessionGeneration == 0 || mainV1.SessionGeneration != sidecarV1.SessionGeneration {
			t.Fatalf("first proof did not mark the closure: main=%+v sidecar=%+v", mainV1, sidecarV1)
		}
		wantCapture(unrelated, ingest.UsageReplayCapture{Session: "B"})
		wantCapture(foreign, clearA)

		complete(main, mainV1)
		wantCapture(main, clearA)
		wantCapture(sidecar, sidecarV1)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db = open()
		wantCapture(main, clearA)
		wantCapture(sidecar, sidecarV1)
		mark("proof-v1")
		complete(main, mainV1)
		wantCapture(main, clearA)
		wantCapture(sidecar, sidecarV1)

		mark("proof-v2")
		mainV2, sidecarV2 := capture(main), capture(sidecar)
		if mainV2.SessionGeneration <= mainV1.SessionGeneration || mainV2.SessionGeneration != sidecarV2.SessionGeneration ||
			mainV2.SourceGeneration <= mainV1.SourceGeneration || sidecarV2.SourceGeneration <= sidecarV1.SourceGeneration {
			t.Fatalf("new proof did not advance the closure: main=%+v sidecar=%+v", mainV2, sidecarV2)
		}
		complete(main, mainV1)
		complete(sidecar, sidecarV1)
		wantCapture(main, mainV2)
		wantCapture(sidecar, sidecarV2)
		complete(sidecar, sidecarV2)
		wantCapture(sidecar, clearA)
		wantCapture(main, mainV2)
		complete(main, mainV2)
		complete(main, mainV2)
		complete(sidecar, sidecarV2)
		wantCapture(main, clearA)
		wantCapture(sidecar, clearA)
		// A member discovered after completion must see no session marker.
		insert(late)
		wantCapture(late, clearA)
	})
	t.Run("PendingGenerationSurvivesRestartAndClearsIdempotently", func(t *testing.T) {
		_, state := isolated(t)
		open := func() *store.Store {
			t.Helper()
			db, err := store.Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			return db
		}
		db := open()
		key := sidecar.Key
		capture := func() ingest.UsageReplayCapture {
			t.Helper()
			got, err := ingest.CaptureUsageReplay(t.Context(), db.DB, key, "A")
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		mark := func(proof string) func(*sql.Tx) error {
			return func(tx *sql.Tx) error {
				return ingest.MarkReplayWithEvidence(t.Context(), tx, key, ingest.DomainUsage, ingest.ReasonEvidence, proof)
			}
		}
		complete := func(captured ingest.UsageReplayCapture) func(*sql.Tx) error {
			return func(tx *sql.Tx) error { return ingest.CompleteUsageReplay(t.Context(), tx, key, captured) }
		}
		inTx(t, db.DB, true, mark("proof-v1"))
		prior := capture()
		if !prior.Pending() || prior.SourceGeneration == 0 {
			t.Fatalf("first proof not persisted: %+v", prior)
		}
		inTx(t, db.DB, true, mark("proof-v1"))
		if got := capture(); got != prior {
			t.Fatalf("same proof allocated another generation: %+v -> %+v", prior, got)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db = open()
		if got := capture(); got != prior {
			t.Fatalf("restart lost pending source: %+v -> %+v", prior, got)
		}
		inTx(t, db.DB, false, complete(prior))
		if got := capture(); got != prior {
			t.Fatalf("rolled back completion lost pending source: %+v", got)
		}
		inTx(t, db.DB, true, mark("proof-v2"))
		later := capture()
		if later.SourceGeneration <= prior.SourceGeneration {
			t.Fatalf("new evidence did not advance generation: %+v -> %+v", prior, later)
		}
		inTx(t, db.DB, true, complete(prior))
		if got := capture(); got != later {
			t.Fatalf("stale replay cleared newer evidence: %+v", got)
		}
		for range 2 {
			inTx(t, db.DB, true, complete(later))
			if got := capture(); got.Pending() {
				t.Fatalf("repeat completion left pending replay: %+v", got)
			}
		}
	})
	t.Run("CanceledAndWrongDomainMarkersLeaveNoState", func(t *testing.T) {
		_, state := isolated(t)
		db, err := store.Open(t.Context(), state)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		inTx(t, db.DB, true, func(tx *sql.Tx) error {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := ingest.MarkReplay(ctx, tx, sidecar.Key, ingest.DomainUsage, ingest.ReasonEvidence); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled marker error = %v", err)
			}
			if err := ingest.MarkReplay(t.Context(), tx, sidecar.Key, ingest.DomainSession, ingest.ReasonEvidence); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
				t.Fatalf("session marker error = %v", err)
			}
			return nil
		})
		got, err := ingest.CaptureUsageReplay(t.Context(), db.DB, sidecar.Key, "A")
		if err != nil || got.Pending() {
			t.Fatalf("failed marks left pending state: %+v, %v", got, err)
		}
	})
}

// A session replay is completed by the registry that scheduled it: a client
// only that registry knows has its whole closure cleared, member by member.
func TestSessionReplayCompletesThroughItsRegistry(t *testing.T) {
	format := fixtureFormat(sourceid.OpenCode, sourceid.DBSession, databaseFormat)
	format.Domains = append(format.Domains, ingest.DomainSession)
	format.Revisions[ingest.DomainSession] = ingest.Revision{Current: 1, CompatibleSince: 1}
	// The rows name no format, so the client's first registered one serves them.
	registry := ingest.MustRegistry(append([]ingest.Format{format}, ingest.DefaultRegistry().Formats()...)...)
	_, state := isolated(t)
	db, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keys := []sourceid.Key{logicalKey(t, "alpha", "S"), logicalKey(t, "beta", "S")}
	for _, key := range keys {
		for _, insert := range []string{
			`INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at)
			  VALUES(?,'fixture',0,0,0,'',0,1,'2026-12-23T00:00:00Z')`,
			`INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES(?,'opencode','S',1,'','')`,
		} {
			if _, err := db.DB.ExecContext(t.Context(), insert, key.Stored); err != nil {
				t.Fatal(err)
			}
		}
	}
	pending := func(want int) {
		t.Helper()
		var got int
		if err := db.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM session_replay_pending`).Scan(&got); err != nil || got != want {
			t.Fatalf("%d pending session requests, want %d: %v", got, want, err)
		}
	}
	inTx(t, db.DB, true, func(tx *sql.Tx) error {
		return registry.MarkSessionReplayWithEvidence(t.Context(), tx, sourceid.OpenCode, "S", ingest.DomainSession, ingest.ReasonEvidence, "proof")
	})
	pending(3) // The session and its two members.
	for i, key := range keys {
		captured, err := ingest.CaptureReplay(t.Context(), db.DB, key, "S", ingest.DomainSession)
		if err != nil {
			t.Fatal(err)
		}
		inTx(t, db.DB, true, func(tx *sql.Tx) error {
			return registry.CompleteReplay(t.Context(), tx, key, captured, ingest.DomainSession)
		})
		pending([]int{2, 0}[i])
	}
}

func inTx(t *testing.T, db *sql.DB, commit bool, act func(*sql.Tx) error) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := act(tx); err != nil {
		t.Fatal(err)
	}
	if commit {
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}
