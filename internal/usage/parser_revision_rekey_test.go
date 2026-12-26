package usage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/watch"
)

// An older Codex parser revision charged a fork or subagent child's own
// records to the inherited root session, and the session is part of the
// legacy key. The current revision derives the same records under the child
// thread. rekeyFixture holds one such child and the row the older revision
// stored for its only token_count record.
type rekeyFixture struct {
	s                *Service
	path             string
	lines            []string
	offset           int64
	at               string // the time of the token_count record
	current, old     string // the key now derived, and the one stored before
	currentLegacyKey string // same as current unless a native response won
}

func newRekeyFixture(t *testing.T, double bool) *rekeyFixture {
	t.Helper()
	return newRekeyFixtureAt(t, double, treeAt)
}

func newRekeyFixtureAt(t *testing.T, double bool, at string, more ...string) *rekeyFixture {
	t.Helper()
	f := &rekeyFixture{s: openIdentityService(t, t.TempDir()), at: at}
	f.path = treePath(f.s, "child")
	tokens := treeTokens(4000, 2000, 40)
	if double {
		// A subagent child whose response is written in both forms.
		f.lines = []string{
			treeMeta(t, treeChild, treeParent, map[string]any{"parent_thread_id": treeParent,
				"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent, "depth": 1}}}}),
			treeJSON(t, treeLater, "event_msg", map[string]any{"type": "task_started", "turn_id": "own-turn"}),
			treeContext(t, "own-turn", "parent-turn", "gpt-5.4"),
			treeUsage(t, treeChild, treeParent, "own-turn", "parent-turn", "own-response", "gpt-5.4", tokens, tokens),
		}
	} else {
		// A fork child that copied the parent's session_meta, then ran its
		// own turn after a fresh startup. The older revision took the copied
		// meta as the session of everything after it.
		startedAt, err := time.Parse(time.RFC3339, treeLater)
		if err != nil {
			t.Fatal(err)
		}
		f.lines = []string{
			treeMeta(t, treeChild, treeChild, map[string]any{"forked_from_id": treeParent}),
			treeMeta(t, treeParent, treeParent, nil),
			treeJSON(t, treeLater, "event_msg", map[string]any{"type": "task_started", "turn_id": "own-turn", "started_at": startedAt.Unix()}),
			treeContext(t, "own-turn", "own-turn", "gpt-5.4"),
		}
	}
	for _, line := range f.lines {
		f.offset += int64(len(line)) + 1
	}
	f.lines = append(append(f.lines, treeLegacyAt(t, at, tokens, tokens)), more...)
	writeSource(t, f.path, f.lines...)
	scanFacts(t, f.s)
	rows := tableRows(t, f.s, "SELECT event_key FROM usage_events WHERE client='codex'")
	if len(rows) != 1 {
		t.Fatalf("current revision events = %v", rows)
	}
	f.current = rows[0]
	f.currentLegacyKey = f.current
	if double {
		f.currentLegacyKey = tableRows(t, f.s, "SELECT evidence_key FROM usage_correction_evidence WHERE client='codex' AND kind='alias'")[0]
	}
	f.old = strings.Replace(f.currentLegacyKey, treeChild, treeParent, 1)
	if f.old == f.currentLegacyKey {
		t.Fatal("the key does not name the child session")
	}
	return f
}

// seed recreates what the older revision left behind.
func (f *rekeyFixture) seed(t *testing.T, key string, input int64) {
	t.Helper()
	identityExec(t, f.s, `DELETE FROM usage_events WHERE client='codex'; DELETE FROM usage_correction_evidence WHERE client='codex'`)
	f.store(t, key, input)
	identityExec(t, f.s, "UPDATE usage_source_files SET parser_version=10 WHERE path=?", f.path)
	identityExec(t, f.s, "UPDATE usage_sessions SET session_id=? WHERE client='codex' AND session_id=?", treeParent, treeChild)
	if f.total(t, treeParent) != 1 || f.total(t, treeChild) != 0 {
		t.Fatal("the stored total does not belong to the root session")
	}
}

func (f *rekeyFixture) total(t *testing.T, session string) int {
	t.Helper()
	return identityCount(t, f.s, "SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id=?", session)
}

func (f *rekeyFixture) store(t *testing.T, key string, input int64) {
	t.Helper()
	identityExec(t, f.s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,
	  output_tokens,source_path,source_offset) VALUES(?,'codex',?,'own-turn',?,'gpt-5.4',?,2000,40,?,?)`,
		key, treeParent, f.at, input, f.path, f.offset)
}

func (f *rekeyFixture) keys(t *testing.T) []string {
	t.Helper()
	return tableRows(t, f.s, "SELECT event_key FROM usage_events WHERE client='codex' ORDER BY event_key")
}

func (f *rekeyFixture) aliased(t *testing.T, key string) bool {
	t.Helper()
	return identityCount(t, f.s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key=?", key) != 0
}

// charged checks that the record is counted once, under its current key.
func (f *rekeyFixture) charged(t *testing.T, stage string) {
	t.Helper()
	if keys := f.keys(t); !slices.Equal(keys, []string{f.current}) {
		t.Fatalf("%s kept %v, want only %s", stage, keys, f.current)
	}
	if identityCount(t, f.s, `SELECT count(*) FROM usage_events WHERE event_key=? AND session_id=? AND input_tokens=4000 AND source_path=?`,
		f.current, treeChild, f.path) != 1 {
		t.Fatalf("%s changed the counted record", stage)
	}
	if n := identityCount(t, f.s, `SELECT count(*) FROM usage_correction_evidence a WHERE a.kind='alias'
	  AND NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=a.canonical_key)`); n != 0 || !f.aliased(t, f.old) {
		t.Fatalf("%s: old key is an alias=%t, aliases of uncounted events=%d", stage, f.aliased(t, f.old), n)
	}
	// Restoring a backup rejects evidence that names no event.
	if rows := tableRows(t, f.s, `SELECT evidence_key FROM usage_correction_evidence d WHERE d.kind='detached'
	  AND NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=d.evidence_key)`); len(rows) != 0 {
		t.Fatalf("%s: detached evidence without an event: %v", stage, rows)
	}
}

func (f *rekeyFixture) pending(t *testing.T) []string {
	t.Helper()
	return tableRows(t, f.s, "SELECT candidate_key FROM usage_correction_evidence WHERE kind='pending'")
}

// anchorOnly leaves the checkpoint a release before full digests wrote.
func (f *rekeyFixture) anchorOnly(t *testing.T) {
	t.Helper()
	identityExec(t, f.s, `UPDATE usage_source_files SET parser_version=8,prefix_hash=substr(prefix_hash,1,instr(prefix_hash||':',':')-1) WHERE path=?`, f.path)
}

// rekeyPadding is longer than the trailing anchor of a checkpoint.
func rekeyPadding(t *testing.T) []string {
	line := treeJSON(t, treeLater, "response_item", map[string]any{"type": "reasoning", "text": strings.Repeat("x", 192)})
	return slices.Repeat([]string{line}, 36)
}

func eachRekeyForm(t *testing.T, run func(*testing.T, *rekeyFixture)) {
	for name, double := range map[string]bool{"legacy": false, "double write": true} {
		t.Run(name, func(t *testing.T) { run(t, newRekeyFixture(t, double)) })
	}
}

// A reread across the revision keeps one charge per record: the old key
// becomes an alias of the new one instead of a detached second charge.
func TestCodexParserRevisionRekeysSameRecordOnce(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
		f.seed(t, f.old, 4000)
		identityExec(t, f.s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
		  VALUES(82,'codex','official','1','2026-11-12T02:59:00Z','2026-11-12T03:01:00Z',1,'')`)
		identityExec(t, f.s, "INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,82)", f.old)
		scanFacts(t, f.s)
		f.charged(t, "upgrade")
		if got := tableRows(t, f.s, "SELECT event_key,run_id FROM usage_run_bindings"); len(got) != 1 ||
			identityCount(t, f.s, "SELECT count(*) FROM usage_run_bindings WHERE event_key=? AND run_id=82", f.current) != 1 {
			t.Fatalf("run bindings = %v", got)
		}
		if f.total(t, treeParent) != 0 || f.total(t, treeChild) != 1 {
			t.Fatal("the total did not move to the child session")
		}
		if result := scanFacts(t, f.s); result["imported"]+result["updated"]+result["replaced"] != 0 {
			t.Fatalf("second scan changed %v", result)
		}
		if _, _, err := f.s.Rebuild(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.charged(t, "rebuild")
	})
}

// A renamed record can still fail the double-write match, here because the
// response and its token_count fall on different days. It stays counted once,
// under the child, while the response waits.
func TestCodexParserRevisionRekeyKeepsUnmatchedResponsePending(t *testing.T) {
	f := newRekeyFixtureAt(t, true, "2026-11-13T00:00:01Z")
	f.seed(t, f.old, 4000)
	scanFacts(t, f.s)
	if keys := f.keys(t); !slices.Equal(keys, []string{f.currentLegacyKey}) || !f.aliased(t, f.old) {
		t.Fatalf("counted %v, want only %s", keys, f.currentLegacyKey)
	}
	if n := identityCount(t, f.s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND candidate_key=?", f.current); n != 1 {
		t.Fatalf("pending responses = %d", n)
	}
	if f.total(t, treeParent) != 0 || f.total(t, treeChild) != 1 {
		t.Fatal("the total did not move to the child session")
	}
}

// The old key can be derived again from the root thread's own copy of the
// record. It names a counted execution.
func TestCodexParserRevisionOldKeyIsNotCountedAgain(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
		f.seed(t, f.old, 4000)
		scanFacts(t, f.s)
		tokens := treeTokens(4000, 2000, 40)
		root := treePath(f.s, "root")
		writeSource(t, root, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "own-turn", "own-turn", "gpt-5.4"), treeLegacy(t, tokens, tokens))
		scanFacts(t, f.s)
		f.charged(t, "restored copy")
	})
}

// An interrupted write or a damaged line elsewhere in the source does not
// weaken the match, and the checkpoint moves to the current revision with it.
func TestCodexParserRevisionRekeysBesideUnreadableLines(t *testing.T) {
	for _, tail := range []string{`{"type":"event_`, "{damaged}\n"} {
		eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			appendRaw(t, f.path, tail)
			scanFacts(t, f.s)
			f.charged(t, "upgrade")
			if !strings.HasSuffix(tail, "\n") {
				appendRaw(t, f.path, `msg","payload":{"type":"task_complete","turn_id":"own-turn"}}`+"\n")
			}
			scanFacts(t, f.s)
			f.charged(t, "later scan")
		})
	}
}

func appendRaw(t *testing.T, path, text string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path, append(body, text...), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Without the same proved record on both sides nothing is renamed and no
// counted usage is withdrawn.
func TestCodexParserRevisionKeepsUnprovedRecords(t *testing.T) {
	other := func(f *rekeyFixture) string { return f.old + "0" }
	for name, tc := range map[string]struct {
		change func(*testing.T, *rekeyFixture)
		input  int
	}{
		"rewritten source": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			lines := slices.Clone(f.lines)
			lines[0] = strings.Replace(lines[0], "0.220.0", "0.221.0", 1)
			if lines[0] == f.lines[0] {
				t.Fatal("the source was not rewritten")
			}
			writeSource(t, f.path, lines...)
		}, 4000},
		"two stored records": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			f.store(t, other(f), 4000)
		}, 8000},
		"another measurement": {func(t *testing.T, f *rekeyFixture) { f.seed(t, f.old, 4001) }, 4001},
		"another model": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			identityExec(t, f.s, "UPDATE usage_events SET model='gpt-5'")
		}, 4000},
		"another time": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			identityExec(t, f.s, "UPDATE usage_events SET event_at=?", treeLater)
		}, 4000},
		"cache columns": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			identityExec(t, f.s, "UPDATE usage_events SET cache_read_tokens=1")
		}, 4000},
		"another offset": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			identityExec(t, f.s, "UPDATE usage_events SET source_offset=source_offset-1")
		}, 4000},
		"current revision": {func(t *testing.T, f *rekeyFixture) {
			f.seed(t, f.old, 4000)
			identityExec(t, f.s, "UPDATE usage_source_files SET parser_version=?", currentUsageRevision("codex"))
		}, 4000},
	} {
		t.Run(name, func(t *testing.T) {
			eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
				tc.change(t, f)
				if name == "current revision" {
					if _, _, err := f.s.Rebuild(t.Context()); err != nil {
						t.Fatal(err)
					}
				} else {
					scanFacts(t, f.s)
				}
				if f.aliased(t, f.old) || f.aliased(t, other(f)) {
					t.Fatal("renamed a record without proof")
				}
				if got := identityCount(t, f.s, "SELECT sum(input_tokens) FROM usage_events WHERE event_key IN (?,?)", f.old, other(f)); got != tc.input {
					t.Fatalf("stored usage = %d, want %d", got, tc.input)
				}
			})
		})
	}
}

// A record that agrees with a stored one but lacks the byte proof is neither
// merged with it nor added to it: the stored usage stays and the new half
// waits, also after later reads.
func TestCodexParserRevisionHoldsUnprovedPair(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *rekeyFixture){
		"anchor only": func(t *testing.T, f *rekeyFixture) { f.anchorOnly(t) },
		"replay marker": func(t *testing.T, f *rekeyFixture) {
			identityExec(t, f.s, "UPDATE usage_source_files SET parser_version=?", replayParserVersion)
		},
		"rewritten": func(t *testing.T, f *rekeyFixture) {
			rewritten := strings.Replace(f.lines[0], "0.220.0", "0.221.0", 1)
			if rewritten == f.lines[0] {
				t.Fatal("the source was not rewritten")
			}
			f.lines[0] = rewritten
			writeSource(t, f.path, f.lines...)
		},
		"compressed anchor only": func(t *testing.T, f *rekeyFixture) { f.compress(t); f.anchorOnly(t) },
	} {
		t.Run(name, func(t *testing.T) {
			for form, double := range map[string]bool{"legacy": false, "double write": true} {
				t.Run(form, func(t *testing.T) {
					f := newRekeyFixtureAt(t, double, treeAt, rekeyPadding(t)...)
					f.seed(t, f.old, 4000)
					change(t, f)
					for _, stage := range []string{"upgrade", "rebuild", "growth", "second rebuild"} {
						switch stage {
						case "growth":
							if strings.HasPrefix(name, "compressed") {
								continue
							}
							appendSource(t, f.path, rekeyPadding(t)[0])
							fallthrough
						case "upgrade":
							scanFacts(t, f.s)
						default:
							if _, _, err := f.s.Rebuild(t.Context()); err != nil {
								t.Fatal(err)
							}
						}
						if keys := f.keys(t); !slices.Equal(keys, []string{f.old}) || f.aliased(t, f.old) {
							t.Fatalf("%s: counted %v, want only %s", stage, keys, f.old)
						}
						if got := f.pending(t); !slices.Equal(got, []string{f.current}) {
							t.Fatalf("%s: pending %v, want %s", stage, got, f.current)
						}
					}
				})
			}
		})
	}
}

// The proof reaches as far as the checkpoint's bytes were compared: a full
// digest, or an anchor that covers a short prefix completely.
func TestCodexParserRevisionRekeysProvedPrefix(t *testing.T) {
	for name, tc := range map[string]struct {
		long   bool
		change func(*testing.T, *rekeyFixture)
	}{
		"long with digest":       {true, func(*testing.T, *rekeyFixture) {}},
		"short with anchor":      {false, func(t *testing.T, f *rekeyFixture) { f.anchorOnly(t) }},
		"compressed with digest": {true, func(t *testing.T, f *rekeyFixture) { f.compress(t) }},
		"unchanged compressed": {true, func(t *testing.T, f *rekeyFixture) {
			f.compress(t)
			scanFacts(t, f.s)
			f.seed(t, f.old, 4000)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for form, double := range map[string]bool{"legacy": false, "double write": true} {
				t.Run(form, func(t *testing.T) {
					var more []string
					if tc.long {
						more = rekeyPadding(t)
					}
					f := newRekeyFixtureAt(t, double, treeAt, more...)
					f.seed(t, f.old, 4000)
					tc.change(t, f)
					scanFacts(t, f.s)
					f.charged(t, "upgrade")
				})
			}
		})
	}
}

// A preserved tail can hide another execution at the same offset. Its time
// tells it apart, so both stay counted and neither is an alias.
func TestCodexParserRevisionKeepsReplacedExecution(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, short *rekeyFixture) {
		f := newRekeyFixtureAt(t, short.current != short.currentLegacyKey, treeAt, rekeyPadding(t)...)
		f.seed(t, f.old, 4000)
		f.anchorOnly(t)
		head := len(f.lines) - 36
		for i := range f.lines[:head] {
			f.lines[i] = strings.NewReplacer("own-turn", "new-turn", "own-response", "new-response").Replace(f.lines[i])
			if i > 1 {
				f.lines[i] = strings.Replace(f.lines[i], treeAt, treeLater, 1)
			}
		}
		writeSource(t, f.path, append(f.lines, f.lines[len(f.lines)-1])...)
		scanFacts(t, f.s)
		if f.aliased(t, f.old) || len(f.pending(t)) != 0 {
			t.Fatal("another execution was taken for the stored one")
		}
		if keys := f.keys(t); len(keys) != 2 || !slices.Contains(keys, f.old) {
			t.Fatalf("counted %v, want %s and the new execution", keys, f.old)
		}
	})
}

// The response of a renamed record can arrive in a later scan. The first old
// key then follows the event to the response and is still never counted again.
func TestCodexParserRevisionLateResponseKeepsOldKey(t *testing.T) {
	for name, native := range map[string]bool{"appended after": false, "restored before": true} {
		t.Run(name, func(t *testing.T) {
			f := newRekeyFixture(t, false)
			f.seed(t, f.old, 4000)
			scanFacts(t, f.s)
			f.charged(t, "upgrade")
			tokens := treeTokens(4000, 2000, 40)
			late := treeUsage(t, treeChild, treeChild, "own-turn", "own-turn", "late-response", "gpt-5.4", tokens, tokens)
			if native {
				writeSource(t, f.path, slices.Insert(slices.Clone(f.lines), len(f.lines)-1, late)...)
			} else {
				appendSource(t, f.path, late)
			}
			scanFacts(t, f.s)
			renamed := f.current
			f.current = codexLedgerKey(codexDigest("late-response"), codexExecution, treeChild)
			f.charged(t, "late response")
			if !f.aliased(t, renamed) {
				t.Fatal("the renamed key is not an alias")
			}
			writeSource(t, treePath(f.s, "root"), treeMeta(t, treeParent, treeParent, nil), treeContext(t, "own-turn", "own-turn", "gpt-5.4"), treeLegacy(t, tokens, tokens))
			scanFacts(t, f.s)
			f.charged(t, "restored copy")
			if n := identityCount(t, f.s, "SELECT count(*) FROM usage_correction_evidence WHERE evidence_key GLOB ?", renamedKeyPrefix+"*"); n != 0 {
				t.Fatalf("%d lists of renamed keys outlived their event", n)
			}
		})
	}
}

// Later revisions can rename a renamed record again.
func TestCodexParserRevisionRenamesRepeatedly(t *testing.T) {
	f := newRekeyFixture(t, false)
	f.seed(t, f.old, 4000)
	scanFacts(t, f.s)
	tx, err := f.s.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	first := f.current
	for range 2 {
		next := f.current + "0"
		if err := renameLegacyFact(t.Context(), tx, f.current, next, treeChild, "own-turn", f.path, f.offset, treeChild); err != nil {
			t.Fatal(err)
		}
		f.current = next
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if !f.aliased(t, first) || !f.aliased(t, first+"0") {
		t.Fatal("a renamed key is not an alias")
	}
	f.charged(t, "third rename")
}

func (f *rekeyFixture) compress(t *testing.T) {
	t.Helper()
	body, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	writeRolloutBytes(t, f.path+".zst", rolloutEncoder(t).EncodeAll(body, nil))
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
}

// The previous release already reread every source, so an upgrade from it and
// a new index hold no record to rename.
func TestCodexParserRevisionLeavesCurrentStateAlone(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
		dump := func() []string {
			t.Helper()
			return slices.Concat(
				tableRows(t, f.s, "SELECT event_key,session_id,event_id,event_at,source_path,source_offset,input_tokens FROM usage_events ORDER BY event_key"),
				tableRows(t, f.s, "SELECT kind,evidence_key,canonical_key,source_path FROM usage_correction_evidence ORDER BY kind,evidence_key"))
		}
		legacyAliases := func() int {
			t.Helper()
			return identityCount(t, f.s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND record_family='codex-legacy'")
		}
		before := dump()
		if legacyAliases() != 0 {
			t.Fatal("an empty index renamed a record")
		}
		for _, stage := range []string{"scan", "rebuild"} {
			if stage == "scan" {
				scanFacts(t, f.s)
			} else if _, _, err := f.s.Rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if after := dump(); !slices.Equal(after, before) {
				t.Fatalf("%s changed\n%v\nto\n%v", stage, before, after)
			}
		}
	})
}

// These states have no known producer. The rule must neither choose between
// two derivations nor take a key that already names other usage.
func TestCodexParserRevisionNeedsOneFreeKey(t *testing.T) {
	const alias = `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family)
	  VALUES('codex','alias',?,'x',0,1,'elsewhere','codex:x:y:z','codex-legacy')`
	for name, tc := range map[string]struct {
		change func(*testing.T, *rekeyFixture)
		double bool
		rename bool
	}{
		"free":            {change: func(*testing.T, *rekeyFixture) {}, rename: true},
		"two derivations": {change: func(*testing.T, *rekeyFixture) {}, double: true},
		"new key counted": {change: func(t *testing.T, f *rekeyFixture) {
			f.store(t, f.current, 4000)
			identityExec(t, f.s, "UPDATE usage_events SET source_path='elsewhere' WHERE event_key=?", f.current)
		}},
		"new key aliased": {change: func(t *testing.T, f *rekeyFixture) { identityExec(t, f.s, alias, f.current) }},
		"old key aliased": {change: func(t *testing.T, f *rekeyFixture) { identityExec(t, f.s, alias, f.old) }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRekeyFixture(t, false)
			f.seed(t, f.old, 4000)
			tc.change(t, f)
			tx, err := f.s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			event := Event{Client: "codex", Key: f.current, SessionID: treeChild, EventID: "own-turn", EventAt: treeAt, Model: "gpt-5.4",
				SourcePath: f.path, SourceOffset: f.offset, Tokens: map[string]int64{"input_tokens": 4000, "cached_input_tokens": 2000, "output_tokens": 40}}
			p := &preparedSource{entry: InventoryEntry{Client: "codex", Path: f.path}, found: true, reset: true, provedPrefix: f.offset + 1, events: []Event{event}}
			if tc.double {
				event.Key += "0"
				p.events = append(p.events, event)
			}
			p.checkpoint.parserVersion = 10
			prior, err := replayFactsForSource(t.Context(), tx, p.entry)
			if err != nil {
				t.Fatal(err)
			}
			want := f.old
			if tc.rename {
				want = f.current
			}
			if prior, err = p.renameRederivedLegacy(t.Context(), tx, prior, map[string][2]string{}); err != nil || len(prior) != 1 || prior[0].key != want {
				t.Fatalf("got %v, %v, want %s", prior, err, want)
			}
		})
	}
}

// net checks what the whole index counts, over every key.
func (f *rekeyFixture) net(t *testing.T, stage string, want int, keys ...string) {
	t.Helper()
	if n := identityCount(t, f.s, "SELECT coalesce(sum(input_tokens),0) FROM usage_events"); n != want {
		t.Errorf("%s: whole index counts %d input tokens, want %d (%v)", stage, n, want, f.keys(t))
	}
	if got := f.keys(t); len(keys) != 0 && !slices.Equal(got, keys) {
		t.Errorf("%s: counted %v, want %v", stage, got, keys)
	}
}

func (f *rekeyFixture) rebuild(t *testing.T) {
	t.Helper()
	if _, _, err := f.s.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// An exact copy yields the same new key as the source that holds the old one.
// Whichever is published first, the whole index counts the record once and
// both sources end up settled.
func TestCodexParserRevisionCopyOrderCountsOnce(t *testing.T) {
	for _, name := range []string{"a-copy", "z-copy"} {
		for state, known := range map[string]bool{"new copy": false, "copy known before": true} {
			t.Run(name+"/"+state, func(t *testing.T) {
				eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
					copied := treePath(f.s, name)
					if known {
						writeSource(t, copied, f.lines...)
						scanFacts(t, f.s)
					}
					f.seed(t, f.old, 4000)
					if known {
						identityExec(t, f.s, "UPDATE usage_source_files SET parser_version=10 WHERE path=?", copied)
					} else {
						writeSource(t, copied, f.lines...)
					}
					scanFacts(t, f.s)
					f.net(t, "upgrade", 4000, f.current)
					for _, stage := range []string{"second scan", "third scan"} {
						scanFacts(t, f.s)
						f.net(t, stage, 4000, f.current)
						if got := f.pending(t); len(got) != 0 {
							t.Errorf("%s left %v waiting", stage, got)
						}
					}
					if !f.aliased(t, f.old) || f.replays(t) != 0 {
						t.Error("the old key is not settled")
					}
					f.rebuild(t)
					f.net(t, "rebuild", 4000, f.current)
				})
			})
		}
	}
}

// Codex archives a rollout by renaming it. Between the last scan of the old
// release and the upgrade that leaves the old key without its source, and the
// archived file yields the new one.
func TestCodexParserRevisionArchivedRolloutCountsOnce(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
		f.seed(t, f.old, 4000)
		archived := filepath.Join(f.s.Home, ".codex", "archived_sessions", "child.jsonl")
		if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
			t.Fatal(err)
		}
		move := func(from, to string) {
			t.Helper()
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
		}
		move(f.path, archived)
		for _, stage := range []string{"upgrade", "second scan", "rebuild"} {
			if stage == "rebuild" {
				f.rebuild(t)
			} else {
				scanFacts(t, f.s)
			}
			f.net(t, stage, 4000, f.old)
			if got := f.pending(t); !slices.Equal(got, []string{f.current}) {
				t.Errorf("%s: pending %v, want %s", stage, got, f.current)
			}
		}
		// Later work in the archived file is not held back.
		appendSource(t, archived, treeJSON(t, "2026-11-12T04:00:00Z", "event_msg", map[string]any{"type": "task_started", "turn_id": "next-turn"}),
			treeContext(t, "next-turn", "next-turn", "gpt-5.4"),
			treeLegacyAt(t, "2026-11-12T04:00:05Z", treeTokens(300, 0, 5), treeTokens(4300, 2000, 45)))
		scanFacts(t, f.s)
		f.net(t, "later work", 4300)
		// Back at its old path the file proves the rename.
		move(archived, f.path)
		scanFacts(t, f.s)
		f.net(t, "restored", 4300)
		if keys := f.keys(t); slices.Contains(keys, f.old) || !slices.Contains(keys, f.current) || !f.aliased(t, f.old) {
			t.Errorf("restored: counted %v, want %s", keys, f.current)
		}
		scanFacts(t, f.s)
		f.net(t, "after restore", 4300)
		if n := f.replays(t); n != 0 || len(f.pending(t)) != 0 {
			t.Errorf("the archived path keeps %d requests, waiting %v", n, f.pending(t))
		}
	})
}

// A record that waits in its own source waits in every copy of it too.
func TestCodexParserRevisionCopyOfWaitingRecordWaits(t *testing.T) {
	for _, name := range []string{"a-copy", "z-copy"} {
		t.Run(name, func(t *testing.T) {
			eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
				f.seed(t, f.old, 4000)
				f.lines[0] = strings.Replace(f.lines[0], "0.220.0", "0.221.0", 1)
				writeSource(t, f.path, f.lines...)
				scanFacts(t, f.s)
				f.net(t, "upgrade", 4000, f.old)
				writeSource(t, treePath(f.s, name), f.lines...)
				scanFacts(t, f.s)
				f.net(t, "copy", 4000, f.old)
				f.rebuild(t)
				f.net(t, "rebuild", 4000, f.old)
			})
		})
	}
}

// The same tokens in another turn, or at another time, are other work.
func TestCodexParserRevisionOtherSourceKeepsIndependentWork(t *testing.T) {
	for name, change := range map[string]string{
		"another turn":    "UPDATE usage_events SET event_id='other-turn'",
		"another time":    "UPDATE usage_events SET event_at='" + treeLater + "'",
		"another model":   "UPDATE usage_events SET model='gpt-5'",
		"another count":   "UPDATE usage_events SET output_tokens=41",
		"another session": "UPDATE usage_events SET session_id='unrelated'",
	} {
		t.Run(name, func(t *testing.T) {
			eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
				f.seed(t, f.old, 4000)
				identityExec(t, f.s, change)
				if err := os.Rename(f.path, treePath(f.s, "moved")); err != nil {
					t.Fatal(err)
				}
				scanFacts(t, f.s)
				f.net(t, "upgrade", 8000)
				if got := f.pending(t); len(got) != 0 {
					t.Errorf("independent work waits: %v", got)
				}
			})
		})
	}
}

// A large new source is otherwise published in blocks ahead of its last one.
func TestCodexParserRevisionLargeMovedRolloutCountsOnce(t *testing.T) {
	f := newRekeyFixture(t, false)
	f.seed(t, f.old, 4000)
	const more = writeTxRows + 8
	at, err := time.Parse(time.RFC3339, treeLater)
	if err != nil {
		t.Fatal(err)
	}
	lines := slices.Clone(f.lines)
	for i := range int64(more) {
		lines = append(lines, treeLegacyAt(t, at.Add(time.Duration(i+1)*time.Minute).Format(time.RFC3339), treeTokens(10, 0, 1), treeTokens(4000+10*(i+1), 2000, 40+i+1)))
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	writeSource(t, treePath(f.s, "moved"), lines...)
	scanFacts(t, f.s)
	f.net(t, "upgrade", 4000+10*more)
	if keys, pending := f.keys(t), f.pending(t); len(keys) != more+1 || !slices.Contains(keys, f.old) || !slices.Equal(pending, []string{f.current}) {
		t.Errorf("counted %d events, pending %v", len(keys), pending)
	}
}

func (f *rekeyFixture) replays(t *testing.T) int {
	t.Helper()
	return identityCount(t, f.s, "SELECT count(*) FROM usage_replay_pending")
}

// The scan that renames the key also schedules the reread of the copy that
// waited for it. An idle watcher has to notice that work with no file changed.
func TestCodexParserRevisionWatchFinishesWaitingCopy(t *testing.T) {
	eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
		f.seed(t, f.old, 4000)
		writeSource(t, treePath(f.s, "a-copy"), f.lines...)
		var inventory Inventory
		watcher := func(known map[string]string) *watch.Service {
			return &watch.Service{
				InitialFingerprints: known,
				Lock:                func(context.Context) (func() error, error) { return func() error { return nil }, nil },
				Sources: []watch.Source{{Domain: "usage", Snapshot: func(ctx context.Context) (_ string, err error) {
					inventory, err = f.s.Inventory(ctx)
					return inventory.Fingerprint, err
				}, Scan: func(ctx context.Context) (int, error) {
					_, err := f.s.ScanInventory(ctx, inventory)
					return 0, err
				}}},
			}
		}
		poll := func(w *watch.Service) int {
			t.Helper()
			events, err := w.Poll(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return len(events)
		}
		running := watcher(nil)
		if poll(running) != 1 || len(f.pending(t)) != 1 || f.replays(t) != 1 {
			t.Fatalf("the copy does not wait: %v, %d requests", f.pending(t), f.replays(t))
		}
		// A watcher started now compares with the stored fingerprint.
		stored, found, err := f.s.Store.Setting(t.Context(), "watch.fingerprint.usage")
		if err != nil || !found {
			t.Fatal("no stored fingerprint", err)
		}
		if next, err := f.s.Inventory(t.Context()); err != nil || next.Fingerprint == stored {
			t.Errorf("the stored fingerprint hides the waiting reread: %v", err)
		}
		if poll(running) != 1 || len(f.pending(t)) != 0 || f.replays(t) != 0 {
			t.Errorf("idle watcher left %v waiting, %d requests", f.pending(t), f.replays(t))
		}
		f.net(t, "watched", 4000, f.current)
		poll(running)
		if n := poll(running); n != 0 {
			t.Errorf("settled watcher still scans: %d", n)
		}
	})
}

// A waiting copy that is deleted takes its own request along. A request for
// another reason stays for the return of the source.
func TestCodexParserRevisionDeletedCopyLeavesNoRequest(t *testing.T) {
	for name, want := range map[string]int{"alone": 0, "with a recovery": 1} {
		t.Run(name, func(t *testing.T) {
			eachRekeyForm(t, func(t *testing.T, f *rekeyFixture) {
				f.seed(t, f.old, 4000)
				copied := treePath(f.s, "a-copy")
				writeSource(t, copied, f.lines...)
				scanFacts(t, f.s)
				if f.replays(t) != 1 {
					t.Fatal("the copy was not scheduled")
				}
				if want != 0 {
					tx, err := f.s.Store.DB.BeginTx(t.Context(), nil)
					if err != nil {
						t.Fatal(err)
					}
					defer tx.Rollback()
					if err := ingest.MarkReplay(t.Context(), tx, sourceid.PathKey(sourceid.Codex, sourceid.Transcript, copied), ingest.DomainUsage, ingest.ReasonRecovery); err != nil {
						t.Fatal(err)
					}
					if err := tx.Commit(); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Remove(copied); err != nil {
					t.Fatal(err)
				}
				scanFacts(t, f.s)
				f.net(t, "deleted", 4000, f.current)
				if n := f.replays(t); n != want || len(f.pending(t)) != 0 {
					t.Errorf("%d requests, want %d, waiting %v", n, want, f.pending(t))
				}
			})
		})
	}
}
