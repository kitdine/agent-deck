package backup

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
)

func requestLine(message, request string, output int) string {
	number := ""
	if request != "" {
		number = fmt.Sprintf(`"requestId":%q,`, request)
	}
	return fmt.Sprintf(`{"type":"assistant",%s"timestamp":"2026-12-20T12:00:00Z","sessionId":"s","version":"2.1.340","message":{"role":"assistant","id":%q,"model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":%d}}}`+"\n",
		number, message, output)
}

type requestFixture struct {
	core       *store.Store
	root, home string
}

func newRequestFixture(t *testing.T) requestFixture {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	return requestFixture{core, state, filepath.Join(root, "home")}
}

// scan writes one transcript, or removes it when body is empty, and scans.
func (f requestFixture) scan(t *testing.T, name, body string) map[string]int {
	t.Helper()
	path := filepath.Join(f.home, ".claude", "projects", "p", name)
	if body == "" {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	changes, err := usage.New(f.core, f.home).Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

func (f requestFixture) archive(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "requests.adb")
	service := Service{StateRoot: f.root, Core: f.core, Vault: testBackupVault(t, "source"), Now: func() time.Time { return fixtureNow }}
	if _, err := service.Create(t.Context(), path, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	return path
}

func requestState(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, query := range []string{
		`SELECT 'request '||session_id||' '||request_digest||' '||owner||' '||event_key||' '||corrections_json FROM usage_claude_requests ORDER BY 1`,
		`SELECT 'source '||path FROM usage_claude_request_sources ORDER BY 1`,
		`SELECT 'evidence '||kind||' '||evidence_key||' '||proof_revision||' '||old_keys||' '||candidate_json||' '||thread_id||' '||source_path||' '||canonical_key
		   FROM usage_correction_evidence ORDER BY 1`,
		`SELECT 'event '||event_key||' '||input_tokens||' '||output_tokens||' '||source_path FROM usage_events ORDER BY 1`,
	} {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			out = append(out, row)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// A restored state still knows which event counts a request, which sources
// were read in full, what each detached event of mixed generations proved, and
// which candidate waits. Sources that return resolve only their own events.
func TestClaudeRequestIndexBackupKeepsOwnershipAndProof(t *testing.T) {
	source := newRequestFixture(t)
	source.scan(t, "s.jsonl", requestLine("old", "", 1))
	// The first generation is one counted before requests were recorded.
	execAll(t, source.core.DB, `DELETE FROM usage_claude_request_sources; UPDATE usage_source_files SET parser_version=16`)
	source.scan(t, "s.jsonl", requestLine("bare", "", 2)+requestLine("numbered", "r1", 3))
	source.scan(t, "s.jsonl", requestLine("m2", "r2", 4))
	source.scan(t, "disputed.jsonl", requestLine("m3", "r2", 9)) // r2 with other counts.
	callKey, ok := ingest.ClaudeCallKey("s", "rc")
	if !ok {
		t.Fatal("no call key")
	}
	execAll(t, source.core.DB, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
	  VALUES('`+callKey+`','claude','s','rc','2026-12-20T12:00:00Z','m',100,'/calls',0);
	  INSERT INTO usage_claude_requests(session_id,request_digest,owner,event_key,corrections_json)
	  VALUES('s',printf('%064d',1),'compact','`+callKey+`','[{"event_key":"`+callKey+`","from_revision":0,"to_revision":1,"delta":{"input_tokens":10}}]')`)
	want := requestState(t, source.core.DB)
	for query, n := range map[string]int{
		`SELECT count(*) FROM usage_claude_requests`:        3,
		`SELECT count(*) FROM usage_claude_request_sources`: 2,
		`SELECT count(*) FROM usage_correction_evidence WHERE kind='detached' AND evidence_key='claude:s:old' AND proof_revision=0`:        1,
		`SELECT count(*) FROM usage_correction_evidence WHERE kind='detached' AND evidence_key<>'claude:s:old' AND proof_revision>0`:       2,
		`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND old_keys='["claude:s:m2"]'`:                               1,
		`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key='claude:s:m3' AND canonical_key='claude:s:m2'`: 1,
		`SELECT count(*) FROM usage_events`: 5,
	} {
		if got := scalar[int](t, source.core.DB, query); got != n {
			t.Fatalf("fixture: %s = %d, want %d", query, got, n)
		}
	}

	root := restoreInto(t, source.archive(t))
	restoredCore, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restoredCore.Close() })
	if got := requestState(t, restoredCore.DB); !slices.Equal(got, want) {
		t.Fatalf("restored\n%q\nwant\n%q", got, want)
	}

	restored := requestFixture{restoredCore, root, source.home}
	total := scalar[int](t, restoredCore.DB, `SELECT sum(input_tokens+output_tokens) FROM usage_events`)
	expect := func(changes map[string]int, detached, pending int) {
		t.Helper()
		if changes["imported"] != 0 {
			t.Fatalf("counted usage again: %v", changes)
		}
		for query, n := range map[string]int{
			`SELECT sum(input_tokens+output_tokens) FROM usage_events`:                     total,
			`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`:          pending,
			`SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`: detached,
		} {
			if got := scalar[int](t, restoredCore.DB, query); got != n {
				t.Fatalf("%s = %d, want %d", query, got, n)
			}
		}
	}
	// Only one detached event comes back.
	expect(restored.scan(t, "copy.jsonl", requestLine("bare", "", 2)), 2, 1)
	if scalar[int](t, restoredCore.DB, `SELECT proof_revision FROM usage_correction_evidence WHERE evidence_key='claude:s:old'`) != 0 {
		t.Fatal("another event's recovery proved the older one")
	}
	expect(restored.scan(t, "copy.jsonl", requestLine("bare", "", 2)+requestLine("old", "", 1)), 1, 1)
	// The candidate resolves when its own message is complete and agrees.
	expect(restored.scan(t, "disputed.jsonl", requestLine("m3", "r2", 9)+requestLine("m3", "r2", 4)), 1, 0)
	// A copied message of a counted request, or of a counted call, adds nothing.
	expect(restored.scan(t, "again.jsonl", requestLine("m4", "r1", 3)), 1, 0)
	// The restored alias still tells m3 from a message that never had a request.
	expect(restored.scan(t, "disputed.jsonl", requestLine("m3", "r2", 9)+requestLine("m3", "", 4)), 1, 0)
	if _, warnings, err := usage.New(restoredCore, source.home).Rebuild(t.Context()); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v, %v", warnings, err)
	}
	expect(nil, 1, 0)
}

// Archives of the two schemas in use before the index migrate with their
// usage, claim no proof, and are not read or counted again by a scan.
func TestClaudeRequestIndexBackupUpgradesEarlierSchemas(t *testing.T) {
	for version, downgrade := range map[int]func(*testing.T, *sql.DB){
		41: func(t *testing.T, db *sql.DB) {
			removeSourceRowIdentityFixture(t, db)
			execAll(t, db, `UPDATE schema_metadata SET version=41`)
		},
		43: func(t *testing.T, db *sql.DB) { execAll(t, db, storetest.CoreSchema43) },
	} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			source := newRequestFixture(t)
			body := requestLine("m1", "r1", 3) + requestLine("bare", "", 2)
			source.scan(t, "s.jsonl", body)
			execAll(t, source.core.DB, `UPDATE usage_source_files SET parser_version=16`)
			downgrade(t, source.core.DB)
			execAll(t, source.core.DB, "PRAGMA wal_checkpoint(TRUNCATE)")
			data, err := os.ReadFile(filepath.Join(source.root, coreName))
			if err != nil {
				t.Fatal(err)
			}
			root := restoreInto(t, proofArchive(t, map[string][]byte{coreName: data, credentialsName: []byte("[]")}, version))
			core, err := store.Open(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { core.Close() })
			if v, err := core.SchemaVersion(t.Context()); err != nil || v != store.CurrentSchemaVersion {
				t.Fatalf("schema=%d: %v", v, err)
			}
			expect := func(requests, sources int) {
				t.Helper()
				for query, n := range map[string]int{
					`SELECT count(*) FROM usage_claude_requests`:               requests,
					`SELECT count(*) FROM usage_claude_request_sources`:        sources,
					`SELECT sum(input_tokens+output_tokens) FROM usage_events`: 25,
					`SELECT count(*) FROM usage_correction_evidence`:           0,
				} {
					if got := scalar[int](t, core.DB, query); got != n {
						t.Fatalf("%s = %d, want %d", query, got, n)
					}
				}
			}
			expect(0, 0)
			restored := requestFixture{core, root, source.home}
			if changes := restored.scan(t, "s.jsonl", body); changes["imported"] != 0 {
				t.Fatalf("counted usage again: %v", changes)
			}
			if _, warnings, err := usage.New(core, source.home).Rebuild(t.Context()); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: %v, %v", warnings, err)
			}
			expect(1, 1)
		})
	}
}

// An archive of schema 41 names no format and carries the paths of the
// machine that wrote it. A restored state reads only the transcripts of its
// own home, and reads an old one once, also after a restart.
func TestClaudeRequestIndexBackupReadsOnlyItsOwnHome(t *testing.T) {
	for name, tc := range map[string]struct {
		elsewhere bool
		request   string // The request of the old message.
		opens     int    // The reads of the old transcript in the home in use.
	}{
		"the same home":           {false, "", 1},
		"another home, a number":  {true, "r1", 0},
		"another home, no number": {true, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			source := newRequestFixture(t)
			old := requestLine("old", tc.request, 4)
			source.scan(t, "old.jsonl", old)
			execAll(t, source.core.DB, `UPDATE usage_source_files SET parser_version=16`)
			removeSourceRowIdentityFixture(t, source.core.DB)
			execAll(t, source.core.DB, `UPDATE schema_metadata SET version=41`, "PRAGMA wal_checkpoint(TRUNCATE)")
			data, err := os.ReadFile(filepath.Join(source.root, coreName))
			if err != nil {
				t.Fatal(err)
			}
			root := restoreInto(t, proofArchive(t, map[string][]byte{coreName: data, credentialsName: []byte("[]")}, 41))
			home := source.home
			if tc.elsewhere {
				home = t.TempDir()
			}
			projects := filepath.Join(home, ".claude", "projects", "p")
			if err := os.MkdirAll(projects, 0o700); err != nil {
				t.Fatal(err)
			}
			// It comes before the old transcript, which moved with the home.
			body := requestLine("again", "r1", 4)
			if tc.elsewhere {
				if err := os.WriteFile(filepath.Join(projects, "old.jsonl"), []byte(old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var foreign, own atomic.Int64
			for round := range 3 {
				body += requestLine(fmt.Sprint("new", round), fmt.Sprint("n", round), 7+round)
				if err := os.WriteFile(filepath.Join(projects, "main.jsonl"), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				core, err := store.Open(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				service := usage.New(core, home)
				service.Open = func(path string) (usage.SourceFile, error) {
					switch {
					case !strings.HasPrefix(path, home+string(filepath.Separator)):
						foreign.Add(1)
					case filepath.Base(path) == "old.jsonl":
						own.Add(1)
					}
					return os.Open(path)
				}
				if _, err := service.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				events := 3 + round // The old message, "again" and the new ones.
				if tc.request == "r1" {
					events--
				}
				if got := scalar[int](t, core.DB, `SELECT count(*) FROM usage_events`); got != events {
					t.Fatalf("round %d: %d events, want %d", round, got, events)
				}
				if err := core.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if foreign.Load() != 0 {
				t.Fatalf("opened files of another home %d times", foreign.Load())
			}
			if tc.opens != 0 && int(own.Load()) != tc.opens {
				t.Fatalf("read the old transcript %d times, want %d", own.Load(), tc.opens)
			}
			t.Log("reads of the old transcript", own.Load())
		})
	}
}
