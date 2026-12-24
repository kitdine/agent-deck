package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// The log sequences are contract controls. Only the scanners write checkpoints
// and proofs, including those used as inputs to the portable archive tests.
const (
	persistUsage   = ingest.AntigravityProofUsage
	persistSession = ingest.AntigravityProofSession
	persistK       = `{"type":"CHECKPOINT","step_index":0}` + "\n"
)

var (
	persistA = fixture.Planner(1, 11, `,"text":"Alpha"`)
	persistB = fixture.Planner(2, 12, `,"text":"Beta"`)
)

type persistenceFixture struct {
	home, root, path string
	core, index      *store.Store
	round            *store.AntigravityProofRound
	uf, sf           *ingest.FailureCache
}

// For historical acceptance, supply private offline CLI builds via
// AGENTDECK_TEST_SCHEMA40_CLI (2c78cfb3) and AGENTDECK_TEST_READER5_CLI
// (2a5e98b1). Ordinary tests exercise both missing-P outcomes on the current core schema.
func newPersistenceFixture(t *testing.T, oldCLI string) *persistenceFixture {
	t.Helper()
	ctx := t.Context()
	f := &persistenceFixture{home: t.TempDir(), root: physicalTempDir(t)}
	native := fixture.Roots(t, f.home)[0]
	fixture.Row(t, fixture.Summary(t, native, true), "persist", "", "")
	f.path = fixture.Log(t, native, "persist", platform.AntigravityPrimaryLog, persistA)

	var prior [2]persistenceRow
	if oldCLI != "" {
		if !filepath.IsAbs(oldCLI) {
			t.Fatal("expected an absolute path to the schema 40 CLI")
		}
		cmd := exec.CommandContext(ctx, oldCLI, "--state-dir", f.root, "scan")
		cmd.Dir = f.home
		cmd.Env = []string{"HOME=" + f.home, "CFFIXED_USER_HOME=" + f.home, "TMPDIR=" + t.TempDir(), "PATH=/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("schema 40 scan: %v\n%s", err, out)
		}
	}
	// The old CLI returns before its worker retires. Take the maintenance
	// lock before reading the old rows and hold it across the upgrade.
	lock, err := store.AcquireScanLock(ctx, f.root, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	if oldCLI != "" {
		core, index := persistenceOpenReadOnly(t, f.root, true)
		if v, err := core.SchemaVersion(ctx); err != nil || v != 40 {
			t.Fatalf("producer schema %d, want 40: %v", v, err)
		}
		for table, db := range map[string]*store.Store{"usage_source_files": core, "session_sources": index} {
			if scalar[int](t, db.DB, "SELECT count(*) FROM pragma_table_xinfo(?) WHERE name='antigravity_proof'", table) != 0 {
				t.Fatalf("unexpected proof column in legacy %s", table)
			}
		}
		prior[0] = persistenceRead(t, core, persistUsage, f.path)
		prior[1] = persistenceRead(t, index, persistSession, f.path)
		persistenceFacts(t, core, index, false)
		if err := errors.Join(index.Close(), core.Close()); err != nil {
			t.Fatal(err)
		}
	}
	f.core, err = store.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.core.Close() })
	f.index, err = store.OpenSessions(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.index.Close() })
	if v, err := f.core.SchemaVersion(ctx); err != nil || v != store.CurrentSchemaVersion {
		t.Fatalf("core schema %d, want %d: %v", v, store.CurrentSchemaVersion, err)
	}
	if oldCLI != "" {
		if prior[0] != f.row(t, persistUsage) || prior[1] != f.row(t, persistSession) {
			t.Fatal("upgrade backfilled a proof or changed a checkpoint or epoch")
		}
		persistenceFacts(t, f.core, f.index, false)
	}
	f.uf, err = f.core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	f.sf, err = f.core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.round.Close() })
	return f
}

func (f *persistenceFixture) enable(t *testing.T) {
	t.Helper()
	f.round = store.NewAntigravityProofRound(t.Context(), f.root, store.AntigravityProofAccess{
		Usage: f.core, Session: f.index, UsageFailures: f.uf, SessionFailures: f.sf, AllWriters: true,
	})
	if f.round == nil {
		t.Fatal("missing proof round")
	}
}

func (f *persistenceFixture) rewrite(t *testing.T, data string) {
	t.Helper()
	if err := os.WriteFile(f.path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

type persistenceAction int

const (
	persistScan persistenceAction = iota
	persistRebuild
	persistRefuse
)

func (f *persistenceFixture) scan(t *testing.T, side ingest.AntigravityProofDomain, action persistenceAction, malformed int) {
	t.Helper()
	rebuild := action == persistRebuild
	var err error
	if side == persistUsage {
		s := usage.New(f.core, f.home)
		s.MachineIdentity = syntheticMachineIdentity("persist")
		s.ProofRound, s.Failures = f.round, f.uf
		var changes map[string]int
		if rebuild {
			var warnings []string
			changes, warnings, err = s.Rebuild(t.Context())
			if len(warnings) != 0 {
				t.Fatalf("rebuild warnings: %v", warnings)
			}
		} else {
			changes, err = s.Scan(t.Context())
		}
		if changes["malformed"] != malformed {
			t.Fatalf("usage changes %v, want malformed=%d: %v", changes, malformed, err)
		}
	} else {
		scan := session.ScanWithOptions
		if rebuild {
			scan = session.RebuildWithOptions
		}
		_, err = scan(t.Context(), f.index.DB, f.home, session.ScanOptions{ProofRound: f.round, Failures: f.sf})
	}
	if action == persistRefuse {
		issues := ingest.SourceIssues(err, f.home)
		if !ingest.NeedsRetry(err) || len(issues) != 1 || issues[0].Reason != "source_unreadable" {
			t.Fatalf("domain %d should protect its prefix: %v", side, err)
		}
	} else if err != nil {
		t.Fatalf("domain %d rebuild=%t: %v", side, rebuild, err)
	}
}

type persistenceRow struct {
	identity, prefix, parser, proof string
	size, cursor, epoch             int64
}

// Format 1 stores the publication ID just after the reader version.
func (r persistenceRow) id() string {
	if r.proof == "" {
		return ""
	}
	return r.proof[103:119]
}

func persistenceRead(t *testing.T, db *store.Store, side ingest.AntigravityProofDomain, path string) persistenceRow {
	t.Helper()
	table, key, parser, generation := "usage_source_files", "path", "turn_id", "derived_snapshot_generation"
	if side == persistSession {
		table, key, parser, generation = "session_sources", "source_path", "parser_context", "session_index_generation"
	}
	q := "SELECT identity,size,cursor,prefix_hash," + parser + "," + db.AntigravityProofProjection() +
		",(SELECT epoch FROM " + generation + " WHERE singleton=1) FROM " + table + " WHERE " + key + "=?"
	var r persistenceRow
	var value any
	if err := db.DB.QueryRowContext(t.Context(), q, path).Scan(&r.identity, &r.size, &r.cursor, &r.prefix, &r.parser, &value, &r.epoch); err != nil {
		t.Fatalf("%s: %v", table, err)
	}
	if value != nil {
		raw, ok := value.([]byte)
		if !ok || len(raw) != 159 && len(raw) != 288 || binary.BigEndian.Uint32(raw[99:103]) != 6 {
			t.Fatalf("%s: expected NULL or a reader-6 P or P+E", table)
		}
		r.proof = string(raw)
	}
	return r
}

func (f *persistenceFixture) row(t *testing.T, side ingest.AntigravityProofDomain) persistenceRow {
	t.Helper()
	db := f.core
	if side == persistSession {
		db = f.index
	}
	return persistenceRead(t, db, side, f.path)
}

func (f *persistenceFixture) check(t *testing.T, side ingest.AntigravityProofDomain, content string, proofBytes int) persistenceRow {
	t.Helper()
	r := f.row(t, side)
	if r.cursor != int64(len(content)) || !strings.HasPrefix(r.prefix, fmt.Sprintf("%x.", sha256.Sum256([]byte(content)))) || len(r.proof) != proofBytes {
		t.Fatalf("domain %d: cursor=%d proof=%d, want cursor=%d with matching digest and proof=%d", side, r.cursor, len(r.proof), len(content), proofBytes)
	}
	return r
}

func (f *persistenceFixture) source(t *testing.T) ingest.Source {
	t.Helper()
	src, err := ingest.Discover(f.home)
	if err != nil || len(src) != 1 || src[0].Native == nil {
		t.Fatalf("expected one source: %d, %v", len(src), err)
	}
	return src[0]
}

func (f *persistenceFixture) replacement(t *testing.T, leader, follower ingest.AntigravityProofDomain, clean string) {
	t.Helper()
	src := f.source(t)
	lender := f.round.Prepare(t.Context(), follower, src).Lender()
	target := f.round.Prepare(t.Context(), leader, src).Target()
	got, ok := lender.Replaces(target)
	if !ok || got.Cursor != int64(len(clean)) || got.Digest != sha256.Sum256([]byte(clean)) {
		t.Fatalf("domain %d did not supersede %d at %d", leader, follower, len(clean))
	}
}

func persistenceFacts(t *testing.T, core, index *store.Store, beta bool) {
	t.Helper()
	persistenceUsage(t, core, beta)
	if index != nil {
		persistenceDocuments(t, index, beta)
	}
}

func persistenceUsage(t *testing.T, core *store.Store, beta bool) {
	t.Helper()
	want := "2:11:none"
	if beta {
		want = "2:11:none,3:12:none"
	}
	got := scalar[string](t, core.DB, `SELECT group_concat(item) FROM (
		SELECT e.turn_index || ':' || e.input_tokens || ':' || coalesce(s.message_class,'?') AS item
		FROM usage_events e LEFT JOIN usage_work_signals s USING(client,session_id,turn_index)
		WHERE e.client='antigravity' AND e.session_id='persist' ORDER BY e.turn_index)`)
	if got != want {
		t.Fatalf("usage turns: got %q, want %q", got, want)
	}
}

func persistenceDocuments(t *testing.T, index *store.Store, beta bool) {
	t.Helper()
	wantBeta := 0
	if beta {
		wantBeta = 1
	}
	for word, count := range map[string]int{"Alpha": 1, "Beta": wantBeta} {
		docs, err := session.Search(t.Context(), index.DB, word)
		if err != nil || len(docs) != count {
			t.Fatalf("search %s: %d, want %d: %v", word, len(docs), count, err)
		}
	}
}

func persistenceOpenReadOnly(t *testing.T, root string, both bool) (*store.Store, *store.Store) {
	t.Helper()
	core, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	var index *store.Store
	if both {
		index, err = store.OpenSessionsReadOnly(t.Context(), root)
		if err != nil {
			core.Close()
			t.Fatal(err)
		}
	}
	return core, index
}

func persistenceDirections(t *testing.T, run func(*testing.T, ingest.AntigravityProofDomain, ingest.AntigravityProofDomain)) {
	t.Helper()
	t.Run("usage_leads", func(t *testing.T) { run(t, persistUsage, persistSession) })
	t.Run("session_leads", func(t *testing.T) { run(t, persistSession, persistUsage) })
}

func TestAntigravityProofAcceptancePersistenceUpgrade(t *testing.T) {
	persistenceDirections(t, func(t *testing.T, leader, follower ingest.AntigravityProofDomain) {
		run := func(t *testing.T, oldCLI string, initialProof bool) {
			f := newPersistenceFixture(t, oldCLI)
			initial, issued := 0, 159
			if initialProof || oldCLI != "" {
				f.enable(t)
			}
			if initialProof {
				initial, issued = 159, 288
			}
			for _, side := range []ingest.AntigravityProofDomain{persistUsage, persistSession} {
				f.scan(t, side, persistScan, 0)
				f.check(t, side, persistA, initial)
			}
			persistenceFacts(t, f.core, f.index, false)
			if f.round == nil {
				f.enable(t)
			}
			before := f.row(t, follower)
			clean, torn := persistK+persistA, persistB[len(persistB)/2:]
			f.rewrite(t, clean)
			f.scan(t, leader, persistScan, 0)
			f.check(t, leader, clean, issued)
			fixture.Append(t, f.path, torn)
			f.scan(t, leader, persistScan, 1)
			extended := f.check(t, leader, clean+torn, issued)
			if initialProof {
				f.replacement(t, leader, follower, clean)
				f.scan(t, follower, persistScan, 1)
				f.check(t, follower, clean+torn, 159)
				persistenceFacts(t, f.core, f.index, false)
				return
			}
			// The first independent read without prior P cannot be upgraded to
			// an endorsement on a subsequent append or unchanged retry.
			for range 2 {
				f.scan(t, follower, persistRefuse, 0)
				f.scan(t, leader, persistScan, 0)
				if before != f.row(t, follower) || extended != f.row(t, leader) {
					t.Fatal("missing prior proof: retry moved a checkpoint or retroactively issued E")
				}
				persistenceFacts(t, f.core, f.index, false)
			}
			f.rewrite(t, persistA+persistB)
			for _, side := range []ingest.AntigravityProofDomain{leader, follower} {
				f.scan(t, side, persistScan, 0)
				f.check(t, side, persistA+persistB, 159)
			}
			persistenceFacts(t, f.core, f.index, true)
			f.rewrite(t, clean+persistB)
			f.scan(t, leader, persistScan, 0)
			f.check(t, leader, clean+persistB, 288)
			f.replacement(t, leader, follower, clean+persistB)
		}
		t.Run("fresh_41", func(t *testing.T) { run(t, "", true) })
		t.Run("no_prior_proof_41", func(t *testing.T) { run(t, "", false) })
		if cli, ok := os.LookupEnv("AGENTDECK_TEST_SCHEMA40_CLI"); ok {
			if cli == "" {
				t.Fatal("empty schema 40 CLI path")
			}
			t.Run("upgrade_40_to_41", func(t *testing.T) { run(t, cli, false) })
		}
		if cli, ok := os.LookupEnv("AGENTDECK_TEST_READER5_CLI"); ok {
			t.Run("reader_5_to_6", func(t *testing.T) {
				if cli == "" {
					t.Fatal("empty reader 5 CLI path")
				}
				// Reader 5 predates proofs. Its real checkpoints can show
				// prefix protection across the change, not a prior P or E.
				f := newPersistenceFixture(t, cli)
				f.enable(t)
				currentKey := f.source(t).Native.SessionCursorKey("")
				clean := persistK + persistA
				f.rewrite(t, clean+persistB[len(persistB)/2:])
				for _, side := range []ingest.AntigravityProofDomain{leader, follower} {
					old := f.check(t, side, persistA, 0)
					if strings.Contains(old.parser, currentKey) {
						t.Fatalf("domain %d already uses the current reader key", side)
					}
					f.scan(t, side, persistRefuse, 0)
					if old != f.row(t, side) {
						t.Fatalf("domain %d discarded its old prefix on a reader change", side)
					}
				}
				persistenceFacts(t, f.core, f.index, false)
				f.rewrite(t, clean)
				for _, side := range []ingest.AntigravityProofDomain{leader, follower} {
					f.scan(t, side, persistScan, 0)
					if !strings.Contains(f.check(t, side, clean, 159).parser, currentKey) {
						t.Fatalf("domain %d did not adopt the current reader key", side)
					}
				}
				persistenceFacts(t, f.core, f.index, false)
			})
		}
	})
}

func persistenceIssue(t *testing.T, leader, follower ingest.AntigravityProofDomain) (*persistenceFixture, persistenceRow) {
	t.Helper()
	f := newPersistenceFixture(t, "")
	f.enable(t)
	for _, side := range []ingest.AntigravityProofDomain{persistUsage, persistSession} {
		f.scan(t, side, persistScan, 0)
		f.check(t, side, persistA, 159)
	}
	first := f.row(t, leader)
	f.rewrite(t, persistK+persistA)
	f.scan(t, leader, persistScan, 0)
	issued := f.check(t, leader, persistK+persistA, 288)
	if first.id() == issued.id() {
		t.Fatal("clean replacement reused the previous publication ID")
	}
	f.replacement(t, leader, follower, persistK+persistA)
	return f, first
}

func TestAntigravityProofAcceptancePersistenceLifecycle(t *testing.T) {
	persistenceDirections(t, func(t *testing.T, leader, follower ingest.AntigravityProofDomain) {
		f, first := persistenceIssue(t, leader, follower)
		clean := persistK + persistA
		issued := f.row(t, leader)
		fixture.Append(t, f.path, strings.TrimSuffix(persistB, "\n"))
		f.scan(t, leader, persistScan, 0)
		if f.check(t, leader, clean, 288).proof != issued.proof {
			t.Fatal("an unfinished line changed P/E")
		}
		persistenceFacts(t, f.core, f.index, false)
		fixture.Append(t, f.path, "\n")
		f.scan(t, leader, persistScan, 0)
		extended := f.check(t, leader, clean+persistB, 288)
		if issued.id() == extended.id() || issued.proof[159:] != extended.proof[159:] {
			t.Fatal("append must rotate the ID and keep the original E")
		}
		f.replacement(t, leader, follower, clean)
		persistenceUsage(t, f.core, leader == persistUsage)
		persistenceDocuments(t, f.index, leader == persistSession)
		f.scan(t, leader, persistRebuild, 0)
		if leader == persistUsage {
			if f.check(t, leader, clean+persistB, 288).proof != extended.proof {
				t.Fatal("same-content usage rebuild rotated P/E")
			}
			f.replacement(t, leader, follower, clean)
		} else if f.check(t, leader, clean+persistB, 159).id() == extended.id() {
			t.Fatal("same-content session rebuild retained the old ID")
		}
		persistenceUsage(t, f.core, leader == persistUsage)
		persistenceDocuments(t, f.index, leader == persistSession)
		// The peer still has A. Returning to those bytes is a new local
		// publication and cannot supersede the unchanged peer.
		f.rewrite(t, persistA)
		f.scan(t, leader, persistScan, 0)
		back := f.check(t, leader, persistA, 159)
		if back.id() == first.id() || back.id() == extended.id() {
			t.Fatal("returning to the initial bytes revived a previous ID")
		}
		persistenceUsage(t, f.core, leader == persistUsage)
		persistenceDocuments(t, f.index, false)
	})
}

func TestAntigravityProofAcceptancePersistenceRevocation(t *testing.T) {
	persistenceDirections(t, func(t *testing.T, leader, follower ingest.AntigravityProofDomain) {
		f, _ := persistenceIssue(t, leader, follower)
		old := f.row(t, follower)
		loan := f.row(t, leader)
		// The recipient independently reads both clean versions. Its new A
		// has the original prefix, but the provider still targets the old ID.
		f.scan(t, follower, persistScan, 0)
		f.check(t, follower, persistK+persistA, 159)
		f.rewrite(t, persistA)
		f.scan(t, follower, persistScan, 0)
		current := f.check(t, follower, persistA, 288)
		if current.prefix != old.prefix || current.id() == old.id() || f.row(t, leader) != loan {
			t.Fatal("expected a new recipient publication with the old prefix and an unchanged lender")
		}
		f.rewrite(t, persistK+persistA+persistB[len(persistB)/2:])
		f.scan(t, follower, persistRefuse, 0)
		if f.row(t, follower) != current {
			t.Fatal("the old endorsement displaced the new recipient")
		}
		persistenceFacts(t, f.core, f.index, false)
	})
}

func TestAntigravityProofAcceptancePersistenceDisabled(t *testing.T) {
	persistenceDirections(t, func(t *testing.T, leader, follower ingest.AntigravityProofDomain) {
		f, _ := persistenceIssue(t, leader, follower)
		before := f.row(t, follower)
		f.round.Close()
		f.round = nil
		torn := persistB[len(persistB)/2:]
		fixture.Append(t, f.path, torn)
		f.scan(t, follower, persistRefuse, 0)
		if before != f.row(t, follower) {
			t.Fatal("disabled borrowing changed the protected checkpoint")
		}
		f.scan(t, leader, persistScan, 1)
		f.check(t, leader, persistK+persistA+torn, 0)
		persistenceFacts(t, f.core, f.index, false)
		f.rewrite(t, persistK+persistA+persistB)
		for _, side := range []ingest.AntigravityProofDomain{leader, follower} {
			f.scan(t, side, persistScan, 0)
			f.check(t, side, persistK+persistA+persistB, 0)
		}
		persistenceFacts(t, f.core, f.index, true)
	})
}

// Check the archive before opening it and the restored files before any scan.
// Format 1's random publication IDs also detect old bytes outside live rows.
func (f *persistenceFixture) checkPortable(t *testing.T, root string, both, restored bool) {
	t.Helper()
	usageRow, sessionRow := f.row(t, persistUsage), f.row(t, persistSession)
	for _, name := range []string{coreName, sessionsName} {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			data, err := os.ReadFile(filepath.Join(root, name+suffix))
			if !both && name == sessionsName {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("core-only archive produced %s%s: %v", name, suffix, err)
				}
				continue
			}
			if suffix != "" && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte(usageRow.id())) || bytes.Contains(data, []byte(sessionRow.id())) {
				t.Fatalf("%s%s contains a publication ID", name, suffix)
			}
		}
	}
	core, index := persistenceOpenReadOnly(t, root, both)
	defer core.Close()
	if index != nil {
		defer index.Close()
	}
	for side, db := range map[ingest.AntigravityProofDomain]*store.Store{persistUsage: core, persistSession: index} {
		if db == nil {
			continue
		}
		got := persistenceRead(t, db, side, f.path)
		want := usageRow
		table := "usage_source_files"
		if side == persistSession {
			want = sessionRow
			table = "session_sources"
		}
		if scalar[int](t, db.DB, "SELECT count(*) FROM "+table+" WHERE antigravity_proof IS NULL") != 1 {
			t.Fatalf("expected a single NULL proof in %s", table)
		}
		if (got.epoch != want.epoch) != restored {
			t.Fatalf("domain %d epoch change, restored=%t", side, restored)
		}
		want.proof, want.epoch = "", got.epoch
		if got != want || scalar[int](t, db.DB, "PRAGMA freelist_count") != 0 {
			t.Fatalf("domain %d changed checkpoint, retained proof or left free pages", side)
		}
	}
	persistenceFacts(t, core, index, false)
}

func TestAntigravityProofAcceptancePersistenceBackup(t *testing.T) {
	for _, tc := range []struct {
		name             string
		both             bool
		leader, follower ingest.AntigravityProofDomain
	}{
		{"core_only", false, persistUsage, persistSession},
		{"both_usage_leads", true, persistUsage, persistSession},
		{"both_session_leads", true, persistSession, persistUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := persistenceIssue(t, tc.leader, tc.follower)
			f.check(t, tc.follower, persistA, 159)
			f.round.Close()
			f.round = nil
			service := Service{Core: f.core, StateRoot: f.root, Vault: testBackupVault(t, "persist")}
			archive := filepath.Join(t.TempDir(), "persist.adb")
			before := make(map[string][]byte)
			for _, name := range []string{coreName, sessionsName} {
				for _, suffix := range []string{"", "-wal"} {
					path := filepath.Join(f.root, name+suffix)
					before[path] = proofFile(t, path)
				}
			}
			if _, err := service.Create(t.Context(), archive, "passphrase", tc.both); err != nil {
				t.Fatal(err)
			}
			manifest, entries, err := readEncrypted(archive, "passphrase")
			if err != nil {
				t.Fatal(err)
			}
			if manifest.DatabaseSchemas[coreName] != store.CurrentSchemaVersion || tc.both && manifest.DatabaseSchemas[sessionsName] != store.ServingStorageVersion {
				t.Fatalf("unexpected schemas: %v", manifest.DatabaseSchemas)
			}
			export := t.TempDir()
			for _, name := range []string{coreName, sessionsName} {
				if data, ok := entries[name]; ok {
					if err := os.WriteFile(filepath.Join(export, name), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			f.checkPortable(t, export, tc.both, false)
			f.checkPortable(t, restoreInto(t, archive), tc.both, true)

			// Restore has a separate cleanup obligation. No supported Create
			// emits this input: wrap the unmodified online snapshots solely
			// to check the decoder's contract, never to simulate a field case.
			unscrubbed := map[string][]byte{credentialsName: entries[credentialsName]}
			for name, db := range map[string]*store.Store{coreName: f.core, sessionsName: f.index} {
				if name == sessionsName && !tc.both {
					continue
				}
				path := filepath.Join(t.TempDir(), name)
				if err := db.Backup(t.Context(), path); err != nil {
					t.Fatal(err)
				}
				unscrubbed[name] = proofFile(t, path)
				side := persistUsage
				if name == sessionsName {
					side = persistSession
				}
				if !bytes.Contains(unscrubbed[name], []byte(f.row(t, side).proof)) {
					t.Fatalf("missing scanned proof in independent %s input", name)
				}
			}
			f.checkPortable(t, restoreInto(t, proofArchive(t, unscrubbed, store.CurrentSchemaVersion)), tc.both, true)
			for path, original := range before {
				if !bytes.Equal(original, proofFile(t, path)) {
					t.Fatalf("changed live %s", filepath.Base(path))
				}
			}
		})
	}
}
