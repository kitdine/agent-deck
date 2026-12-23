package ingest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unsafe"

	"modernc.org/libc"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

const openCodeFixtureSchema = `
CREATE TABLE project (id TEXT PRIMARY KEY, name TEXT, worktree TEXT);
CREATE TABLE session_v2 (
	id TEXT PRIMARY KEY, project_id TEXT REFERENCES project(id) ON DELETE CASCADE,
	time_created INTEGER, fork_session_id TEXT, fork_boundary TEXT,
	tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER,
	tokens_cache_read INTEGER, tokens_cache_write INTEGER, title TEXT
);
CREATE TABLE session_message (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES session_v2(id) ON DELETE CASCADE,
	time_created INTEGER, seq INTEGER, type TEXT, data TEXT, UNIQUE(session_id,seq)
);`

const openCodeEmptyManifestDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

type openCodeTestConnections struct {
	standard, redirected string
	standardOpens        atomic.Int32
	redirectedOpens      atomic.Int32
}

var openCodeWatchedConnections atomic.Pointer[openCodeTestConnections]

// Set in a child copy of this test binary, which then acts as OpenCode: a
// separate process with its own SQLite locks on the synthetic database.
const openCodeWriterEnv = "AGENTDECK_TEST_OPENCODE_WRITER"

func init() {
	if path := os.Getenv(openCodeWriterEnv); path != "" {
		openCodeWriterMain(path)
		os.Exit(0)
	}
	// Install before any tests run; only the two fixture paths are counted.
	sqlite.RegisterConnectionHook(func(_ sqlite.ExecQuerierContext, dsn string) error {
		w := openCodeWatchedConnections.Load()
		if w == nil {
			return nil
		}
		u, err := url.Parse(dsn)
		if err != nil {
			return nil
		}
		switch u.Path {
		case w.standard:
			w.standardOpens.Add(1)
		case w.redirected:
			w.redirectedOpens.Add(1)
		}
		return nil
	})
}

func openCodeTestHome(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("OpenCode object continuity requires macOS birth times")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	return home
}

func openCodeTestPath(home string) string {
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

func openCodeTestDB(t *testing.T, path, schema string, wal bool) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=foreign_keys(ON)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if wal {
		openCodeExec(t, db, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0")
	}
	openCodeExec(t, db, schema)
	return db
}

func openCodeExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("fixture SQL: %v", err)
	}
}

func openCodePutSession(t *testing.T, db *sql.DB, id string, created int, token any) {
	t.Helper()
	openCodeExec(t, db, "INSERT OR IGNORE INTO project VALUES ('p', 'Project', '/private/source')")
	openCodeExec(t, db, `INSERT INTO session_v2
		(id,project_id,time_created,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write,title)
		VALUES (?,'p',?,?,0,0,0,0,'private session title')`, id, created, token)
}

func openCodePutMessage(t *testing.T, db *sql.DB, session, id string, seq, created, token int) {
	t.Helper()
	data := fmt.Sprintf(`{"content":["private prompt"],"credentialID":"private value","time":{"created":%d,"completed":%d},
		"model":{"providerID":"provider","id":"model"},"finish":"stop","tokens":{"input":%d,"output":2,"reasoning":0,"cache":{"read":0,"write":0}}}`,
		created, created+1, token)
	openCodeExec(t, db, "INSERT INTO session_message VALUES (?,?,?,?,'assistant',?)", id, session, created, seq, data)
}

func openCodeTestAdapter(t *testing.T, home string, found bool) (*OpenCodeAdapter, Container) {
	t.Helper()
	registry, err := RegisterOpenCodeFormat(DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	adapter, container, discovered, err := DiscoverOpenCode(home, registry)
	if err != nil || discovered != found || adapter == nil {
		t.Fatalf("discover: found=%v adapter=%v err=%v", discovered, adapter != nil, err)
	}
	return adapter, container
}

func openCodeTestRegistration(t *testing.T, version uint64, lineage string, history OpenCodeHistory) CommittedRegistration {
	t.Helper()
	reg, err := OpenCodeRegistration(version, lineage, history)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func openCodeNoHistory(t *testing.T) CommittedRegistration {
	t.Helper()
	return openCodeTestRegistration(t, 0, "", OpenCodeHistory{Complete: true})
}

func openCodeTestCapture(t *testing.T, ctx context.Context, adapter *OpenCodeAdapter, slot Container, reg CommittedRegistration) (LogicalSnapshot, ContainerCapture) {
	t.Helper()
	snapshot, capture, err := adapter.Capture(ctx, slot, reg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { snapshot.Close() })
	return snapshot, capture
}

func openCodeTestEnumerate(t *testing.T, s LogicalSnapshot, count int) ([]LogicalMark, DomainManifest) {
	t.Helper()
	var marks []LogicalMark
	manifest, err := s.Enumerate(context.Background(), DomainUsage, func(mark LogicalMark) error {
		marks = append(marks, mark)
		return nil
	})
	if err != nil || len(marks) != count || manifest.MemberCount != count || manifest.Domain != DomainUsage {
		t.Fatalf("enumerate %d marks: %v %+v", count, err, manifest)
	}
	if count == 0 && manifest.MembersDigest != openCodeEmptyManifestDigest {
		t.Fatalf("zero-member manifest: %+v", manifest)
	}
	return marks, manifest
}

func openCodeTestProof(t *testing.T, c ContainerCapture) (OpenCodeObjectProof, OpenCodeCaptureProof) {
	t.Helper()
	var object OpenCodeObjectProof
	var proof OpenCodeCaptureProof
	if err := json.Unmarshal(c.ObjectProof, &object); err != nil || !object.valid() {
		t.Fatalf("invalid object proof: %+v %v", object, err)
	}
	if err := json.Unmarshal(c.AdapterProof, &proof); err != nil {
		t.Fatal(err)
	}
	return object, proof
}

func openCodeTestHistory(t *testing.T, capture ContainerCapture) OpenCodeLineageHistory {
	t.Helper()
	object, proof := openCodeTestProof(t, capture)
	return OpenCodeLineageHistory{Lineage: capture.Lineage, Objects: []OpenCodeObjectProof{object},
		LatestDigest: capture.ProjectionDigest, ExecutionAnchors: proof.ExecutionCandidates, SessionAnchors: proof.SessionAnchors}
}

func TestOpenCodeSnapshotDiscoveryAndRegistration(t *testing.T) {
	home := openCodeTestHome(t)
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	redirect := openCodeTestDB(t, filepath.Join(xdg, "opencode", "opencode.db"), openCodeFixtureSchema, true)
	openCodePutSession(t, redirect, "redirected", 2, 17)
	standardPath, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	redirectPath, err := filepath.EvalSymlinks(filepath.Join(xdg, "opencode", "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	watched := &openCodeTestConnections{standard: openCodeTestPath(standardPath), redirected: redirectPath}
	openCodeWatchedConnections.Store(watched)
	t.Cleanup(func() { openCodeWatchedConnections.Store(nil) })

	reg, err := RegisterOpenCodeFormat(DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RegisterOpenCodeFormat(reg); err == nil {
		t.Fatal("duplicate format registration succeeded")
	}
	if _, found := DefaultRegistry().DefaultFormat(sourceid.OpenCode); found {
		t.Fatal("modified the shared registry")
	}
	format, found := reg.Resolve(sourceid.OpenCode, FormatOpenCodeSQLite)
	if !found || format.Kind != sourceid.DBSession || !format.Serves(DomainUsage) || format.Serves(DomainSession) {
		t.Fatalf("OpenCode format not dispatched: %+v", format)
	}
	adapter, slot := openCodeTestAdapter(t, home, false)
	if s, _, err := adapter.Capture(context.Background(), slot, openCodeNoHistory(t)); s != nil || !errors.Is(err, ErrOpenCodeMissing) {
		t.Fatalf("redirect-only discovery: snapshot=%v error=%v", s != nil, err)
	}
	healthy := filepath.Join(home, ".claude", "projects", "fixture", "healthy.jsonl")
	if err := os.MkdirAll(filepath.Dir(healthy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(healthy, []byte(`{"type":"user"}`), 0600); err != nil {
		t.Fatal(err)
	}
	sources, err := Discover(home)
	if err != nil || len(sources) != 1 || sources[0].Client != "claude" || sources[0].ReadError != nil {
		t.Fatalf("healthy source discovery: %+v %v", sources, err)
	}

	standard := openCodeTestDB(t, openCodeTestPath(home), openCodeFixtureSchema+"CREATE TABLE event (id TEXT PRIMARY KEY);", true)
	openCodePutSession(t, standard, "standard", 1, 10)
	watched.standardOpens.Store(0) // Exclude the synthetic writer.
	adapter, slot = openCodeTestAdapter(t, home, true)
	s, capture := openCodeTestCapture(t, context.Background(), adapter, slot, openCodeNoHistory(t))
	if capture.State != FirstAdmission || capture.Client != sourceid.OpenCode || capture.FormatID != format.ID ||
		capture.FormatRevision != 1 || capture.ContainerKey != slot.Slot || !openCodeHex(capture.Lineage, 16) {
		t.Fatalf("first admission: %+v", capture)
	}
	marks, manifest := openCodeTestEnumerate(t, s, 1)
	want, _ := OpenCodeSessionKey(capture.Lineage, "standard")
	if marks[0].Key != want {
		t.Fatalf("discovered %s, want standard HOME session", marks[0].Key.Stored)
	}
	rows := []SourceRow{{Key: marks[0].Key, FormatID: capture.FormatID}}
	if len(reg.Discover(DomainUsage, rows)) != 1 || len(reg.Discover(DomainSession, rows)) != 0 {
		t.Fatal("OpenCode format was not limited to usage discovery")
	}
	empty, err := s.Enumerate(context.Background(), DomainSession, func(LogicalMark) error {
		t.Fatal("session domain emitted a mark")
		return nil
	})
	if err != nil || empty.MemberCount != 0 || empty.MembersDigest != openCodeEmptyManifestDigest {
		t.Fatalf("session domain: %+v %v", empty, err)
	}
	if err := s.RevalidateContainer(context.Background(), capture, manifest); err != nil {
		t.Fatal(err)
	}
	if standard, redirected := watched.standardOpens.Load(), watched.redirectedOpens.Load(); standard != 1 || redirected != 0 {
		t.Fatalf("SQLite connections after discovery/capture: standard=%d redirected=%d", standard, redirected)
	}
}

func TestOpenCodeSnapshotUnsupportedAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, schema string
		want         error
	}{
		{"legacy", `CREATE TABLE session(id TEXT PRIMARY KEY);`, ErrOpenCodeUnsupportedSchema},
		{"compositePrimaryKey", strings.Replace(openCodeFixtureSchema, "id TEXT PRIMARY KEY, name TEXT", "id TEXT, name TEXT", 1) +
			`CREATE UNIQUE INDEX project_id ON project(id);`, ErrOpenCodeUnsupportedSchema},
		{"wrongAffinity", strings.Replace(openCodeFixtureSchema, "tokens_input INTEGER", "tokens_input TEXT", 1), ErrOpenCodeUnsupportedSchema},
		{"unknownJoin", strings.Replace(openCodeFixtureSchema, "REFERENCES project(id) ON DELETE CASCADE", "", 1), ErrOpenCodeUnsupportedSchema},
		{"noSequenceProof", strings.Replace(openCodeFixtureSchema, ", UNIQUE(session_id,seq)", "", 1), ErrOpenCodeUnsupportedSchema},
		{"missing", "", ErrOpenCodeMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := openCodeTestHome(t)
			if tc.schema != "" {
				openCodeTestDB(t, openCodeTestPath(home), tc.schema, false)
			}
			a, slot := openCodeTestAdapter(t, home, tc.schema != "")
			snapshot, capture, err := a.Capture(context.Background(), slot, openCodeNoHistory(t))
			if !errors.Is(err, tc.want) || snapshot != nil || capture.State != 0 {
				t.Fatalf("capture returned %v, %v, %v; want %v", snapshot, capture.State, err, tc.want)
			}
		})
	}
}

func TestOpenCodeSnapshotPinnedWAL(t *testing.T) {
	for _, change := range []string{"append", "update", "updateBoth"} {
		t.Run(change, func(t *testing.T) {
			home := openCodeTestHome(t)
			db := openCodeTestDB(t, openCodeTestPath(home), openCodeFixtureSchema+"CREATE TABLE ignored (x TEXT);", true)
			openCodePutSession(t, db, "s", 10, 18)
			openCodePutMessage(t, db, "s", "m", 1, 10, 9)
			a, slot := openCodeTestAdapter(t, home, true)
			ctx := context.Background()
			s, capture := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			wal := s.(*openCodeSnapshot).view.wal
			if wal.frames == 0 {
				t.Fatal("fixture had no uncheckpointed commit")
			}
			marks, inventory := openCodeTestEnumerate(t, s, 1)
			mark := marks[0]
			prepared, err := s.Read(ctx, mark, Cursor{})
			if err != nil || len(prepared.Records) != 3 || prepared.Records[2].Value["input"] != int64(9) {
				t.Fatalf("WAL snapshot did not see the committed message: %+v %v", prepared, err)
			}
			switch change {
			case "append":
				openCodePutMessage(t, db, "s", "m2", 2, 12, 3)
			case "update":
				openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',8)`)
			case "updateBoth":
				writer, err := db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer writer.Rollback()
				if _, err := writer.Exec(`UPDATE session_message SET data=json_set(data,'$.tokens.input',8);
					UPDATE session_v2 SET tokens_input=17`); err != nil {
					t.Fatal(err)
				}
				if err := writer.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			old, err := s.Read(ctx, mark, prepared.Next)
			if err != nil || len(old.Records) != 3 || old.Records[1].Value["input"] != int64(18) ||
				old.Records[2].Value["input"] != int64(9) || old.VerifiedToken != prepared.VerifiedToken {
				t.Fatalf("pinned bounds changed: %+v %v", old, err)
			}
			if err := s.Revalidate(ctx, mark, prepared); err != nil {
				t.Fatalf("member rejected later same-file WAL commit: %v", err)
			}
			if err := s.RevalidateContainer(ctx, capture, inventory); err != nil {
				t.Fatalf("container rejected later same-file WAL commit: %v", err)
			}
			if pending, err := OpenCodePending(ctx, s); !pending || err != nil {
				t.Fatalf("later WAL commit not pending: %v %v", pending, err)
			}
			history := OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, capture)}}
			next, nextCapture := openCodeTestCapture(t, ctx, a, slot, openCodeTestRegistration(t, 1, capture.Lineage, history))
			nextMarks, _ := openCodeTestEnumerate(t, next, 1)
			nextRows, err := next.Read(ctx, nextMarks[0], prepared.Next)
			if nextCapture.State != KnownLineage || nextCapture.Lineage != capture.Lineage ||
				nextMarks[0].CapturedToken == mark.CapturedToken || nextMarks[0].Revision == mark.Revision || err != nil {
				t.Fatalf("next capture did not see changed projection: %+v %v", nextMarks[0], err)
			}
			if change == "append" && len(nextRows.Records) != 4 ||
				change != "append" && nextRows.Records[2].Value["input"] != int64(8) ||
				change == "updateBoth" && nextRows.Records[1].Value["input"] != int64(17) {
				t.Fatalf("next capture WAL contents: %+v", nextRows)
			}
		})
	}
}

func TestOpenCodeSnapshotProjectionAndKeys(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	makeDB := func(path string, order []string) *sql.DB {
		db := openCodeTestDB(t, path, openCodeFixtureSchema, false)
		for _, id := range order {
			openCodePutSession(t, db, id, 1, nil)
			openCodePutMessage(t, db, id, "m-"+id, 1, 10, 0)
		}
		openCodeExec(t, db, `UPDATE session_message SET data=json_remove(data,'$.tokens.output')`)
		return db
	}
	db := makeDB(openCodeTestPath(home), []string{"雪:?", "z", "a"})
	a, slot := openCodeTestAdapter(t, home, true)
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	marks, manifest := openCodeTestEnumerate(t, s, 3)
	stored := []string{marks[0].Key.Stored, marks[1].Key.Stored, marks[2].Key.Stored}
	if !slices.IsSorted(stored) || !slices.ContainsFunc(stored, func(k string) bool {
		return strings.HasSuffix(k, ":6ZuqOj8")
	}) {
		t.Fatalf("wrong encoded keys or Stored byte order: %v", stored)
	}
	if manifest != NewDomainManifest(DomainUsage, []LogicalMark{marks[2], marks[0], marks[1]}) {
		t.Fatalf("order-dependent manifest: %+v", manifest)
	}
	fields, err := s.Read(ctx, marks[0], Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(fields)
	if bytes.Contains(payload, []byte("private")) || fields.Records[2].Value["input"] != int64(0) ||
		fields.Records[2].Value["output"] != nil || fields.Records[1].Value["input_null"] != true {
		t.Fatalf("projection lost missing/null/zero or exposed non-whitelisted fields: %s", payload)
	}
	secondHome := t.TempDir()
	makeDB(openCodeTestPath(secondHome), []string{"a", "z", "雪:?"})
	b, otherSlot := openCodeTestAdapter(t, secondHome, true)
	_, reordered := openCodeTestCapture(t, ctx, b, otherSlot, openCodeNoHistory(t))
	if reordered.ProjectionDigest != c.ProjectionDigest || reordered.Generation == c.Generation {
		t.Fatal("digest depends on row insertion order or generation aliases captures")
	}
	s.Close()

	openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,'$.tokens.output',0)`)
	different, zero := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	if zero.ProjectionDigest == c.ProjectionDigest {
		t.Fatal("missing and zero share a projection digest")
	}
	different.Close()
	openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,'$.tokens.cache','wrong-shape') WHERE id='m-a'`)
	different, zero = openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	differentMarks, _ := openCodeTestEnumerate(t, different, 3)
	aKey, _ := OpenCodeSessionKey(zero.Lineage, "a")
	for _, mark := range differentMarks {
		if mark.Key == aKey {
			prepared, err := different.Read(ctx, mark, Cursor{})
			if err != nil || prepared.Records[2].Value["output"] != int64(0) || prepared.Records[2].Value["cache_read_invalid"] != true {
				t.Fatalf("invalid nested JSON lost original shape: %+v %v", prepared, err)
			}
		}
	}
	different.Close()

	lineage := strings.Repeat("a", 32)
	for _, id := range []string{"", "\xff", strings.Repeat("x", 345)} {
		if _, err := OpenCodeSessionKey(lineage, id); err == nil {
			t.Fatalf("invalid session key of length %d accepted", len(id))
		}
	}
	key, err := OpenCodeSessionKey(lineage, strings.Repeat("x", 344))
	if err != nil || len(key.Stored) != 512 {
		t.Fatalf("512-byte key rejected: len=%d %v", len(key.Stored), err)
	}
	messageKey, err := OpenCodeRecordKey(lineage, "m:雪")
	if err != nil || messageKey != "opencode:"+lineage+":bTrpm6o" {
		t.Fatalf("record key: %q %v", messageKey, err)
	}
	openCodePutSession(t, db, strings.Repeat("x", 345), 11, 0)
	if s, _, err := a.Capture(ctx, slot, openCodeNoHistory(t)); s != nil || !errors.Is(err, ErrOpenCodeUnavailable) {
		t.Fatalf("invalid source key escaped capture isolation: %v", err)
	}
}

func TestOpenCodeSnapshotEmptyAdmission(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	db := openCodeTestDB(t, openCodeTestPath(home), openCodeFixtureSchema, true)
	a, slot := openCodeTestAdapter(t, home, true)
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	object, evidence := openCodeTestProof(t, c)
	if c.State != ObservedEmpty || c.Lineage != "" || evidence.Method != "empty" {
		t.Fatalf("first empty state: %+v %+v", c, evidence)
	}
	_, manifest := openCodeTestEnumerate(t, s, 0)
	if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
		t.Fatal(err)
	}
	reobserved, observedAgain := openCodeTestCapture(t, ctx, a, slot,
		openCodeTestRegistration(t, 1, "", OpenCodeHistory{Complete: true, EmptyObservation: &object}))
	if _, manifest := openCodeTestEnumerate(t, reobserved, 0); observedAgain.State != ObservedEmpty ||
		reobserved.RevalidateContainer(ctx, observedAgain, manifest) != nil {
		t.Fatalf("empty observation did not reopen: %+v", observedAgain)
	}
	reobserved.Close()
	openCodePutSession(t, db, "s", 1, nil)
	if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
		t.Fatalf("a later insertion invalidated captured empty state: %v", err)
	}
	s.Close()

	// Rediscover with fresh adapter instances; only the committed proof
	// carries across the reopen. A history-free registered baseline is
	// also sufficient when no empty observation was ever committed.
	for _, tc := range []struct {
		name   string
		prior  *OpenCodeObjectProof
		method string
	}{
		{"emptyObserved", &object, "first-after-empty"},
		{"completeNoHistory", nil, "first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reopened, slot := openCodeTestAdapter(t, home, true)
			reg := openCodeTestRegistration(t, 1, "", OpenCodeHistory{Complete: true, EmptyObservation: tc.prior})
			current, captured := openCodeTestCapture(t, ctx, reopened, slot, reg)
			_, proof := openCodeTestProof(t, captured)
			if captured.State != FirstAdmission || captured.Lineage == "" ||
				captured.RegistrationVersion != 1 || proof.Method != tc.method || len(proof.ExecutionCandidates) != 0 {
				t.Fatalf("admission from baseline: %+v %+v", captured, proof)
			}
			_, manifest := openCodeTestEnumerate(t, current, 1)
			if err := current.RevalidateContainer(ctx, captured, manifest); err != nil {
				t.Fatal(err)
			}
			current.Close()
		})
	}
	current, admitted := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	current.Close()
	openCodePutMessage(t, db, "s", "m", 1, 1, 9)
	prior := OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, admitted)}}
	_, completed := openCodeTestCapture(t, ctx, a, slot, openCodeTestRegistration(t, 2, admitted.Lineage, prior))
	_, completionProof := openCodeTestProof(t, completed)
	if completed.State != KnownLineage || completed.Lineage != admitted.Lineage ||
		completionProof.Method != "unsettled-session-anchor" || len(completionProof.ExecutionCandidates) != 1 {
		t.Fatalf("pending session did not continue across reopen: %+v %+v", completed, completionProof)
	}
	for _, reg := range []CommittedRegistration{{}, {Version: 2, Proof: []byte(`{"Complete":true,"PendingRecovery":true}`)},
		{Version: 2, Proof: []byte(`{"Complete":true,"Conflict":true}`)}} {
		if s, _, err := a.Capture(ctx, slot, reg); s != nil || !errors.Is(err, ErrOpenCodeRegistration) {
			t.Fatalf("incomplete/conflicting history admitted: %v", err)
		}
	}
}

func TestOpenCodeSnapshotLineageRestoresAndHistorical(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	path := openCodeTestPath(home)
	db := openCodeTestDB(t, path, openCodeFixtureSchema, false)
	openCodePutSession(t, db, "same", 1, 12)
	openCodePutMessage(t, db, "same", "same-message", 1, 2, 8)
	a, slot := openCodeTestAdapter(t, home, true)
	s, first := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	oldMarks, _ := openCodeTestEnumerate(t, s, 1)
	s.Close()
	oldBackup := filepath.Join(t.TempDir(), "old.db")
	oldBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldBackup, oldBytes, 0600); err != nil {
		t.Fatal(err)
	}
	openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9)`)
	h := openCodeTestHistory(t, first)
	updated, latest := openCodeTestCapture(t, ctx, a, slot, openCodeTestRegistration(t, 1, h.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{h}}))
	updated.Close()
	h.AcceptedDigests, h.LatestDigest = []string{h.LatestDigest}, latest.ProjectionDigest
	reg := openCodeTestRegistration(t, 2, h.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{h}})
	db.Close()

	moved := filepath.Join(t.TempDir(), "moved.db")
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, path); err != nil {
		t.Fatal(err)
	}
	movedSnapshot, movedCapture := openCodeTestCapture(t, ctx, a, slot, reg)
	movedMarks, _ := openCodeTestEnumerate(t, movedSnapshot, 1)
	if movedCapture.State != KnownLineage || movedMarks[0].Key != oldMarks[0].Key {
		t.Fatal("moving the same file changed the logical key")
	}
	movedSnapshot.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldBackup, path); err != nil {
		t.Fatal(err)
	}
	restored, restoredCapture := openCodeTestCapture(t, ctx, a, slot, reg)
	restoredMarks, manifest := openCodeTestEnumerate(t, restored, 1)
	_, proof := openCodeTestProof(t, restoredCapture)
	if restoredCapture.State != KnownLineage || restoredMarks[0].Key != oldMarks[0].Key ||
		!proof.Historical || proof.PreviousDigest != latest.ProjectionDigest {
		t.Fatalf("old copy would authorize rolling back a correction: %+v %+v", restoredCapture, proof)
	}
	if err := restored.RevalidateContainer(ctx, restoredCapture, manifest); err != nil {
		t.Fatal(err)
	}
	restored.Close()

	// Same physical object, but logically rolled back to a previously
	// accepted version: it also cannot authorize a reverse correction.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, oldBytes, 0600); err != nil {
		t.Fatal(err)
	}
	_, sameObjectRollback := openCodeTestCapture(t, ctx, a, slot, reg)
	object, rollbackProof := openCodeTestProof(t, sameObjectRollback)
	if !rollbackProof.Historical || object != h.Objects[0] || sameObjectRollback.Lineage != first.Lineage {
		t.Fatalf("in-place historical rollback: %+v %+v", sameObjectRollback, rollbackProof)
	}
}

func TestOpenCodeSnapshotIndependentReplacementAndReturn(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	path := openCodeTestPath(home)
	dbA := openCodeTestDB(t, path, openCodeFixtureSchema, false)
	openCodePutSession(t, dbA, "same", 1, 2)
	openCodePutMessage(t, dbA, "same", "same-message", 1, 2, 2)
	a, slot := openCodeTestAdapter(t, home, true)
	sA, captureA := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	marksA, _ := openCodeTestEnumerate(t, sA, 1)
	sA.Close()
	hA := openCodeTestHistory(t, captureA)
	regA := openCodeTestRegistration(t, 1, hA.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{hA}})
	dbA.Close()
	saved := filepath.Join(t.TempDir(), "a.db")
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	dbB := openCodeTestDB(t, path, openCodeFixtureSchema, true)
	if s, _, err := a.Capture(ctx, slot, regA); s != nil || !errors.Is(err, ErrOpenCodeUnprovenLineage) {
		t.Fatalf("historical empty replacement was admitted: %v", err)
	}
	witness, err := a.ObserveNewDatabase(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { witness.Close() })
	openCodePutSession(t, dbB, "same", 21, 22)
	openCodePutMessage(t, dbB, "same", "same-message", 1, 22, 22)
	if s, _, err := a.Capture(ctx, slot, regA); s != nil || !errors.Is(err, ErrOpenCodeUnprovenLineage) {
		t.Fatalf("unproven nonempty replacement was admitted: %v", err)
	}
	sB, captureB := openCodeTestCapture(t, ctx, a.WithContinuity(witness), slot, regA)
	_, proof := openCodeTestProof(t, captureB)
	marksB, manifestB := openCodeTestEnumerate(t, sB, 1)
	if captureB.State != FirstAdmission || proof.Method != "independent-wal" ||
		!openCodeHex(proof.PreviousWALEnd, 32) || !openCodeHex(proof.CapturedWALEnd, 32) ||
		captureB.Lineage == captureA.Lineage || marksB[0].Key == marksA[0].Key {
		t.Fatalf("independent same-ID replacement did not get a new key: %+v %+v", captureB, proof)
	}
	if err := sB.RevalidateContainer(ctx, captureB, manifestB); err != nil {
		t.Fatal(err)
	}
	hB := openCodeTestHistory(t, captureB)
	regB := openCodeTestRegistration(t, 2, hB.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{hA, hB}})
	sB.Close()
	witness.Close()
	dbB.Close()
	if err := os.Rename(path, filepath.Join(t.TempDir(), "b.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	again, returned := openCodeTestCapture(t, ctx, a, slot, regB)
	returnedMarks, _ := openCodeTestEnumerate(t, again, 1)
	if returned.State != KnownLineage || returned.Lineage != captureA.Lineage || returnedMarks[0].Key != marksA[0].Key {
		t.Fatalf("A -> B -> A did not recover the first key: %+v", returned)
	}
}

func TestOpenCodeSnapshotPartialReplacementAndReproof(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	path := openCodeTestPath(home)
	db := openCodeTestDB(t, path, openCodeFixtureSchema, false)
	openCodePutSession(t, db, "s", 1, 1)
	openCodePutMessage(t, db, "s", "known-message", 1, 3, 5)
	openCodePutMessage(t, db, "s", "other-message", 2, 4, 6)
	a, slot := openCodeTestAdapter(t, home, true)
	s, capture := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	s.Close()
	db.Close()
	h := openCodeTestHistory(t, capture)
	reg := openCodeTestRegistration(t, 1, h.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{h}})
	saved := filepath.Join(t.TempDir(), "original.db")
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	partial := openCodeTestDB(t, path, openCodeFixtureSchema, true)
	openCodePutSession(t, partial, "s", 1, 1)
	openCodePutMessage(t, partial, "s", "known-message", 1, 3, 5)
	if s, _, err := a.Capture(ctx, slot, reg); s != nil || !errors.Is(err, ErrOpenCodeUnprovenLineage) {
		t.Fatalf("partial copy accepted with only an anchor: %v", err)
	}
	openCodeExec(t, partial, "DELETE FROM project")
	if witness, err := a.ObserveNewDatabase(ctx); witness != nil || !errors.Is(err, ErrOpenCodeUnprovenLineage) {
		t.Fatalf("an emptied in-use database passed the creation witness: %v", err)
	}
	partial.Close()
	if err := os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	restored, same := openCodeTestCapture(t, ctx, a, slot, reg)
	_, manifest := openCodeTestEnumerate(t, restored, 1)
	if same.Lineage != capture.Lineage || same.ProjectionDigest != capture.ProjectionDigest ||
		restored.RevalidateContainer(ctx, same, manifest) != nil {
		t.Fatalf("reproof of original after unknown replacement failed: %+v", same)
	}
}

func TestOpenCodeSnapshotKnownEmptyAndNoAbsentKeys(t *testing.T) {
	home := openCodeTestHome(t)
	ctx := context.Background()
	db := openCodeTestDB(t, openCodeTestPath(home), openCodeFixtureSchema, true)
	openCodePutSession(t, db, "keep", 1, 11)
	openCodePutSession(t, db, "delete", 2, 22)
	openCodePutMessage(t, db, "keep", "keeptime", 1, 3, 4)
	openCodePutMessage(t, db, "delete", "deletetime", 1, 4, 5)
	a, slot := openCodeTestAdapter(t, home, true)
	old, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	h := openCodeTestHistory(t, c)
	reg := openCodeTestRegistration(t, 1, h.Lineage, OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{h}})
	openCodeExec(t, db, "DELETE FROM session_v2 WHERE id='delete'")
	partial, next := openCodeTestCapture(t, ctx, a, slot, reg)
	marks, _ := openCodeTestEnumerate(t, partial, 1)
	key, _ := OpenCodeSessionKey(c.Lineage, "keep")
	if marks[0].Key != key {
		t.Fatal("enumeration included the absent key")
	}
	partial.Close()
	openCodeExec(t, db, "DELETE FROM session_v2")
	if s, _, err := a.Capture(ctx, slot, reg); s != nil || !errors.Is(err, ErrOpenCodeUnprovenLineage) {
		t.Fatalf("bare object matched without anchors or continuity: %v", err)
	}
	empty, final := openCodeTestCapture(t, ctx, a.WithContinuity(OpenCodeContinuation(old)), slot, reg)
	_, proof := openCodeTestProof(t, final)
	_, manifest := openCodeTestEnumerate(t, empty, 0) // No member calls can be made.
	if final.State != KnownLineage || final.Lineage != c.Lineage || proof.Method != "wal" ||
		!openCodeHex(next.ProjectionDigest, 32) || final.ProjectionDigest == next.ProjectionDigest {
		t.Fatalf("known lineage lost at zero members: %+v %+v", final, proof)
	}
	if err := empty.RevalidateContainer(ctx, final, manifest); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeSnapshotRevalidationRejectsAndReleases(t *testing.T) {
	for _, fault := range []string{"token", "prepared", "object", "emptyObject", "replacedWAL", "cancelCapture", "cancelOperation", "view", "emptyView",
		"noEnumeration", "manifest", "proof", "registration"} {
		t.Run(fault, func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			empty := slices.Contains([]string{"emptyObject", "emptyView", "noEnumeration", "manifest", "proof", "registration"}, fault)
			if !empty {
				openCodePutSession(t, db, "s", 1, 1)
				openCodePutMessage(t, db, "s", "m", 1, 2, 3)
			}
			a, slot := openCodeTestAdapter(t, home, true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			var err error
			switch fault {
			case "token", "prepared":
				marks, _ := openCodeTestEnumerate(t, s, 1)
				prepared, readErr := s.Read(ctx, marks[0], Cursor{})
				if readErr != nil {
					t.Fatal(readErr)
				}
				if fault == "token" {
					prepared.VerifiedToken = "wrong"
				} else {
					prepared.Records[2].Value["input"] = int64(4)
				}
				err = s.Revalidate(ctx, marks[0], prepared)
			case "noEnumeration":
				err = s.RevalidateContainer(ctx, c, NewDomainManifest(DomainUsage, nil))
			default:
				count := 1
				if empty {
					count = 0
				}
				_, manifest := openCodeTestEnumerate(t, s, count)
				opCtx := context.Background()
				switch fault {
				case "object", "emptyObject":
					if err := os.Rename(path, filepath.Join(t.TempDir(), "original.db")); err != nil {
						t.Fatal(err)
					}
					openCodeTestDB(t, path, openCodeFixtureSchema, false)
				case "replacedWAL":
					wal := path + "-wal"
					data, readErr := os.ReadFile(wal)
					if readErr != nil {
						t.Fatal(readErr)
					}
					if err := os.Rename(wal, filepath.Join(t.TempDir(), "original.wal")); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(wal, data, 0600); err != nil {
						t.Fatal(err)
					}
				case "cancelCapture":
					cancel()
				case "cancelOperation":
					var stop context.CancelFunc
					opCtx, stop = context.WithCancel(opCtx)
					stop()
				case "view", "emptyView":
					if err := s.(*openCodeSnapshot).view.tx.Rollback(); err != nil {
						t.Fatal(err)
					}
				case "manifest":
					manifest.MembersDigest = strings.Repeat("0", 64)
				case "proof":
					c.AdapterProof[0] = 'X'
				case "registration":
					c.RegistrationVersion++
				}
				err = s.RevalidateContainer(opCtx, c, manifest)
			}
			if err == nil {
				t.Fatalf("revalidation accepted %s", fault)
			}
			if _, err := s.Enumerate(context.Background(), DomainUsage, nil); err == nil ||
				s.(*openCodeSnapshot).view.db.Stats().OpenConnections != 0 {
				t.Fatalf("rejected %s kept the snapshot open", fault)
			}
		})
	}
}

type openCodeTestFileStamp struct {
	name  string
	size  int64
	mtime int64
}

func openCodeFixtureFiles(t *testing.T, path string) []openCodeTestFileStamp {
	t.Helper()
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var stamps []openCodeTestFileStamp
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		stamps = append(stamps, openCodeTestFileStamp{info.Name(), info.Size(), info.ModTime().UnixNano()})
	}
	return stamps
}

func TestOpenCodeSnapshotSourceFilesUntouched(t *testing.T) {
	for _, state := range []string{"quiet", "active"} {
		t.Run(state, func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			openCodePutSession(t, db, "s", 1, 7)
			openCodePutMessage(t, db, "s", "m", 1, 2, 7)
			if state == "quiet" {
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			before := openCodeFixtureFiles(t, path)
			if state == "quiet" && len(before) != 1 || state == "active" && len(before) != 3 {
				t.Fatalf("fixture source state: %+v", before)
			}
			assertUnchanged := func(stage string) {
				t.Helper()
				if after := openCodeFixtureFiles(t, path); !slices.Equal(before, after) {
					t.Errorf("%s: capture changed the source directory: before=%+v after=%+v", stage, before, after)
				}
			}
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c, err := a.Capture(ctx, slot, openCodeNoHistory(t))
			assertUnchanged("capture")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			marks, manifest := openCodeTestEnumerate(t, s, 1)
			prepared, err := s.Read(ctx, marks[0], Cursor{})
			if err != nil || prepared.Records[2].Value["input"] != int64(7) {
				t.Fatalf("missing committed usage: %+v %v", prepared, err)
			}
			if err := s.Revalidate(ctx, marks[0], prepared); err != nil {
				t.Fatal(err)
			}
			if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
				t.Fatal(err)
			}
			assertUnchanged("before close")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			assertUnchanged("after close")
		})
	}
}

func TestOpenCodeSnapshotWriterCrossesQuietOpen(t *testing.T) {
	for _, writerExited := range []bool{false, true} {
		t.Run(fmt.Sprintf("writerExited=%t", writerExited), func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			openCodePutSession(t, db, "s", 1, 7)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			a, slot := openCodeTestAdapter(t, home, true)
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(resolved)
			if err != nil {
				t.Fatal(err)
			}
			object, err := openCodeObject(info)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			view := &openCodeView{path: a.path, resolved: resolved, info: info, object: object, ctx: ctx, cancel: cancel}
			defer view.Close()
			if err := view.chooseReadMode(); err != nil || !view.quiet {
				t.Fatalf("quiet mode not selected before writer: %v", err)
			}
			writer := openCodeTestDB(t, path, "", true)
			openCodeExec(t, writer, `UPDATE session_v2 SET tokens_input=8`)
			if writerExited {
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
			}
			beforeOpen := openCodeFixtureFiles(t, path)
			if err := view.openAndPin(nil); !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("quiet read survived a writer crossing the preflight: %v", err)
			}
			view.Close()
			if files := openCodeFixtureFiles(t, path); !slices.Equal(beforeOpen, files) {
				t.Fatalf("raced opener modified source files: %+v", files)
			}
			fresh, _ := openCodeTestCapture(t, context.Background(), a, slot, openCodeNoHistory(t))
			marks, _ := openCodeTestEnumerate(t, fresh, 1)
			prepared, err := fresh.Read(context.Background(), marks[0], Cursor{})
			if err != nil || prepared.Records[1].Value["input"] != int64(8) {
				t.Fatalf("fresh capture did not see the writer: %+v %v", prepared, err)
			}
		})
	}
}

func TestOpenCodeSnapshotCheckpointWithPinnedReader(t *testing.T) {
	for _, mode := range []string{"PASSIVE", "RESTART", "TRUNCATE"} {
		t.Run(mode, func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			openCodePutSession(t, db, "s", 1, 7)
			openCodePutMessage(t, db, "s", "m", 1, 2, 7)
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			marks, manifest := openCodeTestEnumerate(t, s, 1)
			prepared, err := s.Read(ctx, marks[0], Cursor{})
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			openCodeExec(t, db, `UPDATE session_v2 SET tokens_input=8`)
			var busy, frames, backfill int
			if err := db.QueryRow(`PRAGMA wal_checkpoint(`+mode+`)`).Scan(&busy, &frames, &backfill); err != nil ||
				backfill <= 0 || backfill >= frames || (mode == "PASSIVE" && busy != 0) || (mode != "PASSIVE" && busy != 1) {
				t.Fatalf("%s fixture: busy=%d backfill=%d/%d err=%v", mode, busy, backfill, frames, err)
			}
			main, err := os.Stat(path)
			if err != nil || openCodeSameGeneration(before, main) {
				t.Fatalf("checkpoint failed to change the main-file generation: %v", err)
			}
			var held int
			if err := s.(*openCodeSnapshot).view.tx.QueryRow(`SELECT tokens_input FROM session_v2`).Scan(&held); err != nil || held != 7 {
				t.Fatalf("SQLite did not preserve the original view: %d %v", held, err)
			}
			if err := s.Revalidate(ctx, marks[0], prepared); err != nil {
				t.Fatalf("member refused a valid checkpoint: %v", err)
			}
			if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
				t.Fatalf("container refused a valid checkpoint: %v", err)
			}
			openCodeExec(t, db, `UPDATE session_v2 SET tokens_input=9`)
			if pending, err := OpenCodePending(ctx, s); err != nil || !pending {
				t.Fatalf("post-checkpoint commit not pending: %v %v", pending, err)
			}
			fresh, next := openCodeTestCapture(t, ctx, a, slot, openCodeTestRegistration(t, 1, c.Lineage,
				OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, c)}}))
			newMarks, _ := openCodeTestEnumerate(t, fresh, 1)
			newPrepared, err := fresh.Read(ctx, newMarks[0], Cursor{})
			if err != nil || next.Lineage != c.Lineage || newPrepared.Records[1].Value["input"] != int64(9) ||
				prepared.VerifiedToken == newPrepared.VerifiedToken {
				t.Fatalf("next capture did not see post-checkpoint commit: %+v %v", newPrepared, err)
			}
			fresh.Close()
			s.Close()
			if err := db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &backfill); err != nil ||
				busy != 0 || frames != 0 || backfill != 0 {
				t.Fatalf("TRUNCATE after reader release: busy=%d backfill=%d/%d err=%v", busy, backfill, frames, err)
			}
			if mode == "TRUNCATE" {
				// The writer is still open and both sidecars exist, but
				// the main file now holds all the committed data.
				truncated, capture := openCodeTestCapture(t, ctx, a, slot, openCodeTestRegistration(t, 1, c.Lineage,
					OpenCodeHistory{Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, c)}}))
				marks, manifest := openCodeTestEnumerate(t, truncated, 1)
				got, err := truncated.Read(ctx, marks[0], Cursor{})
				if err != nil || got.Records[1].Value["input"] != int64(9) {
					t.Fatalf("committed main file unreadable after TRUNCATE: %+v %v", got, err)
				}
				if err := truncated.RevalidateContainer(ctx, capture, manifest); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestOpenCodeSnapshotRejectsDiscontinuousRestore(t *testing.T) {
	for _, fault := range []string{"mainRestored", "SHMReplaced", "sidecarsRemoved"} {
		t.Run(fault, func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			openCodePutSession(t, db, "s", 1, 7)
			openCodePutMessage(t, db, "s", "m", 1, 2, 7)
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			_, manifest := openCodeTestEnumerate(t, s, 1)
			// Swap whole files, as a restore does. The originals are moved
			// aside: closing a descriptor on them would drop SQLite's locks.
			replace := func(name string, data []byte) {
				if err := os.Rename(name, filepath.Join(t.TempDir(), "original")); err != nil {
					t.Fatal(err)
				}
				if data != nil {
					if err := os.WriteFile(name, data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			switch fault {
			case "mainRestored":
				replace(path, []byte("restored"))
			case "SHMReplaced":
				replace(path+"-shm", make([]byte, openCodeWALIndexRegion))
			case "sidecarsRemoved":
				replace(path+"-wal", nil)
				replace(path+"-shm", nil)
			}
			if err := s.RevalidateContainer(ctx, c, manifest); !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("accepted %s: %v", fault, err)
			}
		})
	}
}

func TestOpenCodeSnapshotKnownLineageEmptyRejection(t *testing.T) {
	for _, fault := range []string{"object", "view", "canceled", "manifest", "registration", "lineageProof"} {
		t.Run(fault, func(t *testing.T) {
			home := openCodeTestHome(t)
			path := openCodeTestPath(home)
			db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
			openCodePutSession(t, db, "s", 1, 1)
			openCodePutMessage(t, db, "s", "m", 1, 2, 3)
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			old, first := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			reg := openCodeTestRegistration(t, 1, first.Lineage, OpenCodeHistory{
				Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, first)},
			})
			openCodeExec(t, db, `DELETE FROM session_v2`)
			s, c := openCodeTestCapture(t, ctx, a.WithContinuity(OpenCodeContinuation(old)), slot, reg)
			_, proof := openCodeTestProof(t, c)
			if c.State != KnownLineage || c.Lineage != first.Lineage || proof.Method != "wal" {
				t.Fatalf("fixture did not prove same-lineage deletion: %+v %+v", c, proof)
			}
			marks, manifest := openCodeTestEnumerate(t, s, 0)
			memberCalls := 0
			for _, mark := range marks {
				memberCalls++
				_ = s.Revalidate(ctx, mark, Prepared{})
			}
			if memberCalls != 0 {
				t.Fatalf("member revalidations on empty inventory: %d", memberCalls)
			}
			want := ErrPlanMismatch
			switch fault {
			case "object":
				want = ErrSourceChanged
				if err := os.Rename(path, filepath.Join(t.TempDir(), "original.db")); err != nil {
					t.Fatal(err)
				}
				openCodeTestDB(t, path, openCodeFixtureSchema, false)
			case "view":
				want = ErrSourceChanged
				if err := s.(*openCodeSnapshot).view.tx.Rollback(); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				want = context.Canceled
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "manifest":
				manifest.MembersDigest = strings.Repeat("a", 64)
			case "registration":
				c.RegistrationVersion++
			case "lineageProof":
				proof.PreviousWALEnd = strings.Repeat("a", 64)
				c.AdapterProof, _ = json.Marshal(proof)
			}
			if err := s.RevalidateContainer(ctx, c, manifest); !errors.Is(err, want) {
				t.Fatalf("known zero-member container accepted %s: got %v, want %v", fault, err, want)
			}
			if _, err := s.Enumerate(context.Background(), DomainUsage, nil); err == nil ||
				s.(*openCodeSnapshot).view.db.Stats().OpenConnections != 0 {
				t.Fatalf("rejected known zero-member container kept its view open: %s", fault)
			}
		})
	}
}

// openCodeWriterMain executes one JSON-encoded statement per input line.
func openCodeWriterMain(path string) {
	reply := func(row []int, err error) {
		var text string
		if err != nil {
			text = err.Error()
		}
		json.NewEncoder(os.Stdout).Encode(openCodeWriterReply{row, text})
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path}).String())
	if err == nil {
		db.SetMaxOpenConns(1)
		_, err = db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; SELECT count(*) FROM sqlite_schema")
	}
	reply(nil, err)
	input := json.NewDecoder(os.Stdin)
	for {
		var query string
		if input.Decode(&query) != nil {
			return
		}
		switch {
		case query == "close":
			reply(nil, db.Close())
		case query == "persist":
			// Apple's SQLite, which Bun uses, defaults to both settings.
			conn, err := db.Conn(context.Background())
			if err == nil {
				err = conn.Raw(func(driver any) error {
					mode, err := driver.(sqlite.FileControl).FileControlPersistWAL("main", 1)
					if err == nil && mode != 1 {
						err = errors.New("persistent WAL not set")
					}
					return err
				})
				err = errors.Join(err, conn.Close())
			}
			if err == nil {
				_, err = db.Exec("PRAGMA journal_size_limit=32768")
			}
			reply(nil, err)
		case strings.HasPrefix(query, "PRAGMA wal_checkpoint"):
			row := make([]int, 3)
			err := db.QueryRow(query).Scan(&row[0], &row[1], &row[2])
			reply(row, err)
		default:
			_, err := db.Exec(query)
			reply(nil, err)
		}
	}
}

type openCodeWriterReply struct {
	Row []int
	Err string
}

type openCodeTestWriter struct {
	process *exec.Cmd
	stdin   interface{ Close() error }
	input   *json.Encoder
	output  *json.Decoder
}

func openCodeStartWriter(t *testing.T, path string) *openCodeTestWriter {
	t.Helper()
	process := exec.Command(os.Args[0])
	process.Env = append(os.Environ(), openCodeWriterEnv+"="+path)
	process.Stderr = os.Stderr
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	w := &openCodeTestWriter{process, stdin, json.NewEncoder(stdin), json.NewDecoder(bufio.NewReader(stdout))}
	t.Cleanup(w.kill)
	w.reply(t, "open")
	return w
}

// kill ends the process without letting SQLite clean up, like a crash.
func (w *openCodeTestWriter) kill() {
	if w.process.ProcessState == nil {
		w.process.Process.Kill()
		w.process.Wait()
	}
}

// exit closes the database and waits for the process to end normally.
func (w *openCodeTestWriter) exit(t *testing.T) {
	t.Helper()
	w.do(t, "close")
	w.stdin.Close()
	if err := w.process.Wait(); err != nil {
		t.Fatalf("writer process: %v", err)
	}
}

func (w *openCodeTestWriter) reply(t *testing.T, query string) []int {
	t.Helper()
	var reply openCodeWriterReply
	if err := w.output.Decode(&reply); err != nil || reply.Err != "" {
		t.Fatalf("writer process: %s: %v %s", query, err, reply.Err)
	}
	return reply.Row
}

func (w *openCodeTestWriter) do(t *testing.T, query string) []int {
	t.Helper()
	if err := w.input.Encode(query); err != nil {
		t.Fatal(err)
	}
	return w.reply(t, query)
}

// openCodeProcessFixture seeds one session worth 7 input tokens, leaves the
// database quiet, and opens it in a writer process whose first commit is also
// worth 7 but grows the file, so the log holds a version of page 1.
func openCodeProcessFixture(t *testing.T) (string, string, *openCodeTestWriter) {
	t.Helper()
	home := openCodeTestHome(t)
	path := openCodeTestPath(home)
	db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
	openCodePutSession(t, db, "s", 1, 7)
	openCodePutMessage(t, db, "s", "m", 1, 2, 7)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	w := openCodeStartWriter(t, path)
	w.do(t, openCodeGrow("m2", 2))
	// Move a shared read mark to this commit. A read-only connection cannot,
	// and a checkpoint may only backfill up to the mark its reader holds.
	w.do(t, `SELECT count(*) FROM session_v2`)
	return home, path, w
}

func openCodeGrow(id string, seq int) string {
	return fmt.Sprintf(`INSERT INTO session_message VALUES ('%s','s',3,%d,'user',json_object('text',hex(zeroblob(9000))))`, id, seq)
}

func openCodeTestInput(t *testing.T, s LogicalSnapshot, mark LogicalMark) (int64, Prepared) {
	t.Helper()
	prepared, err := s.Read(context.Background(), mark, Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	return prepared.Records[1].Value["input"].(int64), prepared
}

func TestOpenCodeSnapshotAcceptsConcurrentWriter(t *testing.T) {
	const update = `UPDATE session_v2 SET tokens_input=8`
	for _, tc := range []struct {
		name          string
		before, after []string
		pending       bool
	}{
		{"idle", nil, nil, false},
		// SQLite skips a page whose newest version lies past the reader, so
		// page 1 of the main file legitimately keeps its older header.
		{"growthThenPassive", nil, []string{update, openCodeGrow("m3", 3), "PRAGMA wal_checkpoint(PASSIVE)"}, true},
		// A fully backfilled log lets the next commit restart it.
		{"restartAfterFullBackfill", []string{"PRAGMA wal_checkpoint(PASSIVE)"}, []string{update}, true},
		{"truncateAfterFullBackfill", []string{"PRAGMA wal_checkpoint(PASSIVE)"}, []string{"PRAGMA wal_checkpoint(TRUNCATE)", update}, true},
		{"autocheckpoint", []string{"PRAGMA wal_autocheckpoint=1"}, []string{update, openCodeGrow("m3", 3), openCodeGrow("m4", 4)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path, w := openCodeProcessFixture(t)
			for _, query := range tc.before {
				if row := w.do(t, query); row != nil && (row[0] != 0 || row[1] == 0 || row[1] != row[2]) {
					t.Fatalf("log not fully backfilled: %v", row)
				}
			}
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			marks, manifest := openCodeTestEnumerate(t, s, 1)
			_, prepared := openCodeTestInput(t, s, marks[0])
			salt := openCodeTestSalt(t, path)
			for _, query := range tc.after {
				if row := w.do(t, query); tc.name == "growthThenPassive" && row != nil && (row[2] == 0 || row[1] == row[2]) {
					t.Fatalf("checkpoint did not stop at the reader: %v", row)
				}
			}
			if strings.HasSuffix(tc.name, "FullBackfill") && salt == openCodeTestSalt(t, path) {
				t.Fatal("the commit did not restart the log")
			}
			var held int
			if err := s.(*openCodeSnapshot).view.tx.QueryRow(`SELECT tokens_input FROM session_v2`).Scan(&held); err != nil || held != 7 {
				t.Fatalf("SQLite did not preserve the pinned view: %d %v", held, err)
			}
			if err := s.Revalidate(ctx, marks[0], prepared); err != nil {
				t.Fatalf("member refused a protected view: %v", err)
			}
			if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
				t.Fatalf("container refused a protected view: %v", err)
			}
			if pending, err := OpenCodePending(ctx, s); err != nil || pending != tc.pending {
				t.Fatalf("pending=%v %v, want %v", pending, err, tc.pending)
			}
			s.Close()
			fresh, _ := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			marks, _ = openCodeTestEnumerate(t, fresh, 1)
			want := int64(7)
			if tc.pending {
				want = 8
			}
			if got, _ := openCodeTestInput(t, fresh, marks[0]); got != want {
				t.Fatalf("next capture read %d, want %d", got, want)
			}
		})
	}
}

func openCodeTestSalt(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 24 {
		return ""
	}
	return string(data[16:24])
}

// A checkpointer writes main-file pages before it publishes any progress.
func TestOpenCodeSnapshotAcceptsCheckpointInProgress(t *testing.T) {
	home, path, _ := openCodeProcessFixture(t)
	main, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { main.Close() }) // After the snapshot: closing drops its locks.
	ctx := context.Background()
	a, slot := openCodeTestAdapter(t, home, true)
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	_, manifest := openCodeTestEnumerate(t, s, 1)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	size := int(binary.BigEndian.Uint32(log[8:12]))
	for at := 32; at+24+size <= len(log); at += 24 + size {
		page := int64(binary.BigEndian.Uint32(log[at : at+4]))
		if _, err := main.WriteAt(log[at+24:at+24+size], (page-1)*int64(size)); err != nil {
			t.Fatal(err)
		}
	}
	if after, err := os.Stat(path); err != nil || openCodeSameGeneration(before, after) {
		t.Fatalf("backfill did not touch the main file: %v", err)
	}
	if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
		t.Fatalf("container refused a checkpoint in progress: %v", err)
	}
	if pending, err := OpenCodePending(ctx, s); err != nil || pending {
		t.Fatalf("a checkpoint is not a later commit: %v %v", pending, err)
	}
}

// SQLite writes and syncs a commit's WAL frames, then publishes them in SHM.
// A view pinned in between omits the commit, and no file changes afterwards.
func TestOpenCodeSnapshotPendingSeesUnpublishedCommit(t *testing.T) {
	home, path, w := openCodeProcessFixture(t)
	shm, err := os.OpenFile(path+"-shm", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shm.Close() }) // After the snapshots: closing drops their locks.
	var unpublished, published [openCodeIndexHeaderSize]byte
	swap := func(from, to *[openCodeIndexHeaderSize]byte) {
		t.Helper()
		if _, err := shm.ReadAt(from[:], 0); err != nil {
			t.Fatal(err)
		}
		if to != nil {
			if _, err := shm.WriteAt(to[:], 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	swap(&unpublished, nil)
	w.do(t, `UPDATE session_v2 SET tokens_input=8`)
	swap(&published, &unpublished)

	ctx := context.Background()
	a, slot := openCodeTestAdapter(t, home, true)
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	marks, manifest := openCodeTestEnumerate(t, s, 1)
	if got, _ := openCodeTestInput(t, s, marks[0]); got != 7 {
		t.Fatalf("captured an unpublished commit: %d", got)
	}
	if s.(*openCodeSnapshot).view.exactWAL {
		t.Fatal("claimed a log end the view does not include as lineage evidence")
	}
	files := openCodeFixtureFiles(t, path)[:1]
	log, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	swap(&unpublished, &published)
	if after, err := os.Stat(path + "-wal"); err != nil || !openCodeSameGeneration(log, after) ||
		!slices.Equal(files, openCodeFixtureFiles(t, path)[:1]) {
		t.Fatalf("publishing changed the data files: %v", err)
	}
	if err := s.RevalidateContainer(ctx, c, manifest); err != nil {
		t.Fatal(err)
	}
	if pending, err := OpenCodePending(ctx, s); err != nil || !pending {
		t.Fatalf("missed a commit published after the pin: %v %v", pending, err)
	}
	s.Close()
	fresh, _ := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	marks, _ = openCodeTestEnumerate(t, fresh, 1)
	if got, _ := openCodeTestInput(t, fresh, marks[0]); got != 8 {
		t.Fatalf("next capture read %d, want 8", got)
	}
}

func TestOpenCodeSnapshotWriterExitsBeforeWALOpen(t *testing.T) {
	home, path, w := openCodeProcessFixture(t)
	a, _ := openCodeTestAdapter(t, home, true)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	object, err := openCodeObject(info)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	view := &openCodeView{path: a.path, resolved: resolved, info: info, object: object, ctx: ctx, cancel: cancel}
	defer view.Close()
	if err := view.chooseReadMode(); err != nil || view.quiet {
		t.Fatalf("active mode not selected: %v", err)
	}
	var before []openCodeTestFileStamp
	view.beforeRead = func() {
		w.do(t, "close")
		if before = openCodeFixtureFiles(t, path); len(before) != 1 {
			t.Fatalf("the writer left its sidecars: %+v", before)
		}
	}
	if err := view.openAndPin(nil); !errors.Is(err, ErrOpenCodeUnavailable) {
		t.Fatalf("read a database whose log vanished: %v", err)
	}
	view.Close()
	if after := openCodeFixtureFiles(t, path); before == nil || !slices.Equal(before, after) {
		t.Fatalf("recreated source files: before=%+v after=%+v", before, after)
	}
}

func TestOpenCodeSnapshotQuietRejectsLaterWriter(t *testing.T) {
	for _, writerExited := range []bool{false, true} {
		t.Run(fmt.Sprintf("writerExited=%t", writerExited), func(t *testing.T) {
			home, path, w := openCodeProcessFixture(t)
			w.do(t, "close")
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			if !s.(*openCodeSnapshot).view.quiet {
				t.Fatal("fixture is not quiet")
			}
			_, manifest := openCodeTestEnumerate(t, s, 1)
			w = openCodeStartWriter(t, path)
			w.do(t, `UPDATE session_v2 SET tokens_input=8`)
			if writerExited {
				w.do(t, "close")
			}
			if err := s.RevalidateContainer(ctx, c, manifest); !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("accepted an unlocked view after a write: %v", err)
			}
		})
	}
}

func TestOpenCodeSnapshotAbandonedSidecars(t *testing.T) {
	for _, state := range []string{"crash", "onlyWAL", "onlySHM"} {
		t.Run(state, func(t *testing.T) {
			home, path, w := openCodeProcessFixture(t)
			w.do(t, `UPDATE session_v2 SET tokens_input=8`)
			w.kill()
			if state == "onlyWAL" {
				os.Remove(path + "-shm")
			} else if state == "onlySHM" {
				os.Remove(path + "-wal")
			}
			before := openCodeFixtureFiles(t, path)
			if state == "crash" && len(before) != 3 {
				t.Fatalf("crash fixture: %+v", before)
			}
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, _, err := a.Capture(ctx, slot, openCodeNoHistory(t))
			if s != nil || !errors.Is(err, ErrOpenCodeUnavailable) {
				t.Fatalf("read a log nobody recovered: %v", err)
			}
			if after := openCodeFixtureFiles(t, path); !slices.Equal(before, after) {
				t.Fatalf("changed abandoned files: before=%+v after=%+v", before, after)
			}
			if state != "crash" {
				return
			}
			openCodeStartWriter(t, path) // OpenCode's next start recovers the log.
			fresh, _ := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			marks, _ := openCodeTestEnumerate(t, fresh, 1)
			if got, _ := openCodeTestInput(t, fresh, marks[0]); got != 8 {
				t.Fatalf("read %d after recovery, want 8", got)
			}
		})
	}
}

// The compiler cannot check the VFS callbacks. Ask the VFS for the writes it
// must refuse, so a driver upgrade that breaks it fails here.
func TestOpenCodeSnapshotVFSRefusesWrites(t *testing.T) {
	home := openCodeTestHome(t)
	path := openCodeTestPath(home)
	db := openCodeTestDB(t, path, openCodeFixtureSchema, true)
	if err := db.Close(); err != nil { // A WAL database without sidecars.
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerOpenCodeReadVFS(); err != nil {
		t.Fatal(err)
	}
	run := func(vfs, path, query string) error {
		params := url.Values{"mode": {"rwc"}, "readonly_shm": {"1"}}
		if vfs != "" {
			params.Set("vfs", vfs)
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: params.Encode()}).String())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		_, err = db.Exec(query)
		return err
	}
	before := openCodeFixtureFiles(t, path)
	for name, target := range map[string]string{"missing database": path + ".new", "missing log": path} {
		for _, query := range []string{"SELECT count(*) FROM sqlite_schema", "CREATE TABLE x (y)", "PRAGMA journal_mode=DELETE; CREATE TABLE x (y)"} {
			if err := run(openCodeReadVFS, target, query); err == nil {
				t.Errorf("%s: %q succeeded", name, query)
			}
			if after := openCodeFixtureFiles(t, path); !slices.Equal(before, after) {
				t.Fatalf("%s: %q changed files: before=%+v after=%+v", name, query, before, after)
			}
		}
	}

	tls := libc.NewTLS()
	defer tls.Close()
	name, err := libc.CString(openCodeReadVFS)
	if err != nil {
		t.Fatal(err)
	}
	defer libc.Xfree(tls, name)
	target, err := libc.CString(path)
	if err != nil {
		t.Fatal(err)
	}
	defer libc.Xfree(tls, target)
	vfs := sqlite3.Xsqlite3_vfs_find(tls, name)
	if vfs == 0 || sqlite3.Xsqlite3_vfs_find(tls, 0) == vfs {
		t.Fatal("the read VFS is missing or became the process default")
	}
	remove := (*sqlite3.Tsqlite3_vfs)(unsafe.Pointer(vfs)).FxDelete
	call := *(*func(*libc.TLS, uintptr, uintptr, int32) int32)(unsafe.Pointer(&struct{ p uintptr }{remove}))
	if rc := call(tls, vfs, target, 0); rc == sqlite3.SQLITE_OK {
		t.Error("the read VFS deleted a file")
	}
	if after := openCodeFixtureFiles(t, path); !slices.Equal(before, after) {
		t.Fatalf("delete changed files: before=%+v after=%+v", before, after)
	}

	// Control: the same open through the default VFS does create a file.
	_ = run("", path, "SELECT count(*) FROM sqlite_schema")
	if after := openCodeFixtureFiles(t, path); slices.Equal(before, after) {
		t.Fatal("the default VFS created nothing; this test no longer proves the guard")
	}
}

// openCodeUnattendedFixture is a database after a normal OpenCode exit on
// macOS: all data in the main file, an empty -wal, and a stale -shm.
func openCodeUnattendedFixture(t *testing.T, before ...string) (string, string) {
	t.Helper()
	home, path, w := openCodeProcessFixture(t)
	w.do(t, "persist")
	for _, query := range before {
		w.do(t, query)
	}
	w.exit(t)
	openCodeCheckUnattended(t, path)
	return home, path
}

func openCodeCheckUnattended(t *testing.T, path string) {
	t.Helper()
	files := openCodeFixtureFiles(t, path)
	if len(files) != 3 || files[1].name != "opencode.db-shm" || files[1].size != openCodeWALIndexRegion ||
		files[2].name != "opencode.db-wal" || files[2].size != 0 {
		t.Fatalf("not the state a persistent WAL leaves: %+v", files)
	}
}

// openCodeFixtureHashes must not run while a snapshot is open: closing a
// descriptor on the database or -shm would drop the process's SQLite locks.
func openCodeFixtureHashes(t *testing.T, path string) [3][sha256.Size]byte {
	t.Helper()
	var hashes [3][sha256.Size]byte
	for i, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		hashes[i] = sha256.Sum256(data)
	}
	return hashes
}

func openCodeCheckCapture(t *testing.T, a *OpenCodeAdapter, slot Container, want int64) {
	t.Helper()
	ctx := context.Background()
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	defer s.Close()
	marks, manifest := openCodeTestEnumerate(t, s, 1)
	got, prepared := openCodeTestInput(t, s, marks[0])
	if got != want {
		t.Fatalf("captured %d, want %d", got, want)
	}
	if err := errors.Join(s.Revalidate(ctx, marks[0], prepared), s.RevalidateContainer(ctx, c, manifest)); err != nil {
		t.Fatal(err)
	}
	if pending, err := OpenCodePending(ctx, s); err != nil || pending {
		t.Fatalf("idle database reported pending: %v %v", pending, err)
	}
}

func TestOpenCodeSnapshotUnattendedSidecars(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before []string
	}{
		{"closed", nil},
		{"truncatedThenClosed", []string{"PRAGMA wal_checkpoint(TRUNCATE)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path := openCodeUnattendedFixture(t, tc.before...)
			files, hashes := openCodeFixtureFiles(t, path), openCodeFixtureHashes(t, path)
			a, slot := openCodeTestAdapter(t, home, true)
			openCodeCheckCapture(t, a, slot, 7)
			openCodeCheckCapture(t, a, slot, 7)
			if after := openCodeFixtureFiles(t, path); !slices.Equal(files, after) || hashes != openCodeFixtureHashes(t, path) {
				t.Fatalf("capture changed source files: before=%+v after=%+v", files, after)
			}

			// OpenCode starts again, then exits again.
			w := openCodeStartWriter(t, path)
			w.do(t, "persist")
			openCodeCheckCapture(t, a, slot, 7)
			w.do(t, `UPDATE session_v2 SET tokens_input=8`)
			openCodeCheckCapture(t, a, slot, 8)
			w.exit(t)
			openCodeCheckUnattended(t, path)
			openCodeCheckCapture(t, a, slot, 8)
		})
	}
}

// A writer that starts under an unattended view may commit but cannot move
// anything into the main file until the view closes.
func TestOpenCodeSnapshotWriterStartsUnderUnattendedView(t *testing.T) {
	for _, exits := range []bool{false, true} {
		t.Run(fmt.Sprintf("writerExited=%t", exits), func(t *testing.T) {
			home, path := openCodeUnattendedFixture(t)
			ctx := context.Background()
			a, slot := openCodeTestAdapter(t, home, true)
			s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
			view := s.(*openCodeSnapshot).view
			if !view.unattended {
				t.Fatal("fixture was not read as unattended")
			}
			marks, manifest := openCodeTestEnumerate(t, s, 1)
			_, prepared := openCodeTestInput(t, s, marks[0])
			w := openCodeStartWriter(t, path)
			w.do(t, "persist")
			w.do(t, `UPDATE session_v2 SET tokens_input=8`)
			w.do(t, openCodeGrow("m3", 3))
			if row := w.do(t, "PRAGMA wal_checkpoint(PASSIVE)"); row[1] == 0 || row[2] != 0 {
				t.Fatalf("the view did not hold off the checkpoint: %v", row)
			}
			if exits {
				w.exit(t)
			}
			var held int
			if err := view.tx.QueryRow(`SELECT tokens_input FROM session_v2`).Scan(&held); err != nil || held != 7 {
				t.Fatalf("SQLite did not preserve the pinned view: %d %v", held, err)
			}
			if err := errors.Join(s.Revalidate(ctx, marks[0], prepared), s.RevalidateContainer(ctx, c, manifest)); err != nil {
				t.Fatalf("refused a protected view: %v", err)
			}
			if pending, err := OpenCodePending(ctx, s); err != nil || !pending {
				t.Fatalf("missed the new writer's commit: %v %v", pending, err)
			}
			s.Close()
			if exits {
				// The view kept the exiting writer from emptying its log.
				if s, _, err := a.Capture(ctx, slot, openCodeNoHistory(t)); s != nil || !errors.Is(err, ErrOpenCodeUnavailable) {
					t.Fatalf("read a log nobody vouches for: %v", err)
				}
				w = openCodeStartWriter(t, path)
			}
			openCodeCheckCapture(t, a, slot, 8)
			w.kill()
		})
	}
}

// Writers that arrive while the capture is deciding how to read.
func TestOpenCodeSnapshotWriterCrossesUnattendedOpen(t *testing.T) {
	const update = `UPDATE session_v2 SET tokens_input=8`
	for _, tc := range []struct {
		name   string
		seam   string
		writer func(*testing.T, *openCodeTestWriter)
		want   error
		input  int
	}{
		// Came and went before SQLite held any lock: only the main file shows it.
		{"exitsBeforeRead", "read", func(t *testing.T, w *openCodeTestWriter) { w.do(t, update); w.exit(t) }, ErrSourceChanged, 0},
		{"staysBeforeRead", "read", func(t *testing.T, w *openCodeTestWriter) { w.do(t, update) }, nil, 8},
		{"staysBeforePin", "pin", func(t *testing.T, w *openCodeTestWriter) { w.do(t, update) }, nil, 8},
		{"crashesBeforePin", "pin", func(t *testing.T, w *openCodeTestWriter) { w.do(t, update); w.kill() }, ErrOpenCodeUnavailable, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path := openCodeUnattendedFixture(t)
			a, _ := openCodeTestAdapter(t, home, true)
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(resolved)
			if err != nil {
				t.Fatal(err)
			}
			object, err := openCodeObject(info)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			view := &openCodeView{path: a.path, resolved: resolved, info: info, object: object, ctx: ctx, cancel: cancel}
			defer view.Close()
			if err := view.chooseReadMode(); err != nil || view.quiet {
				t.Fatalf("sidecars not noticed: %v", err)
			}
			crossed := false
			cross := func() {
				crossed = true
				w := openCodeStartWriter(t, path)
				w.do(t, "persist")
				tc.writer(t, w)
			}
			if tc.seam == "read" {
				view.beforeRead = cross
			} else {
				view.beforePin = cross
			}
			err = view.openAndPin(nil)
			if err == nil {
				err = view.validate(ctx)
			}
			if !crossed || !errors.Is(err, tc.want) {
				t.Fatalf("crossed=%v err=%v, want %v", crossed, err, tc.want)
			}
			if tc.want != nil {
				return
			}
			var input int
			if err := view.tx.QueryRow(`SELECT tokens_input FROM session_v2`).Scan(&input); err != nil || input != tc.input {
				t.Fatalf("read %d %v, want %d", input, err, tc.input)
			}
			if projected := view.projection.sessions[0].get(ocForkBoundaryID + 1); projected != fmt.Sprint(input) {
				t.Fatalf("projected %s from a view holding %d", projected, input)
			}
		})
	}
}

// With no writer around, restoring a backup in place is legitimate, and no
// SQLite lock stops it.
func TestOpenCodeSnapshotUnattendedRejectsRestore(t *testing.T) {
	home, path := openCodeUnattendedFixture(t)
	main, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { main.Close() }) // After the snapshot: closing drops its locks.
	header := make([]byte, 100)
	if _, err := main.ReadAt(header, 0); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, slot := openCodeTestAdapter(t, home, true)
	s, c := openCodeTestCapture(t, ctx, a, slot, openCodeNoHistory(t))
	_, manifest := openCodeTestEnumerate(t, s, 1)
	if _, err := main.WriteAt(header, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.RevalidateContainer(ctx, c, manifest); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("accepted a main file rewritten in place: %v", err)
	}
}
