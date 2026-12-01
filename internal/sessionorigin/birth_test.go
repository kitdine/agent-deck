package sessionorigin

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/session"
)

const birthSession = "dddddddd-0000-4000-8000-000000000001"

func birthPath(home string) string {
	return filepath.Join(home, ".claude", "projects", "x", birthSession+".jsonl")
}

// effective is the class readers see, and whether the override applies.
func (s stores) effective(t *testing.T, id string) (string, bool) {
	t.Helper()
	for _, item := range s.selectScope(t, Selection{Scope: ScopeAll}).Sessions {
		if item.SessionID == id {
			return item.Origin.Effective, item.Origin.Override != nil && item.Origin.Override.Applied
		}
	}
	t.Fatalf("%s is not indexed", id)
	return "", false
}

// wrongBirth indexes a session, sets its start time as an earlier release
// would have, and gives it an override in effect.
func wrongBirth(t *testing.T, firstAt string, body string) (stores, string) {
	t.Helper()
	s, home := openStores(t), t.TempDir()
	writeLog(t, birthPath(home), strings.Split(body, "\n")...)
	s.scan(t, home)
	s.reconcile(t, ReconcileOptions{Home: home})
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET first_at=?,record_facts=0`, firstAt); err != nil {
		t.Fatal(err)
	}
	s.reconcileWithoutRepair(t, home)
	s.override(t, "claude", birthSession, ClassAuxiliary)
	if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
		t.Fatalf("fixture %s %t", class, applied)
	}
	return s, home
}

// Every way a start time is corrected from the same source keeps the override:
// throughout, and after the pass that moves it.
func TestOverrideFollowsACorrectedStartTime(t *testing.T) {
	record := claudeUser(birthSession, "2026-11-20T08:00:00Z", "/work", "x")
	reparse := func(t *testing.T, s stores, home string) {
		t.Helper()
		if _, err := s.sessions.DB.Exec(`UPDATE session_sources SET parser_context=''`); err != nil {
			t.Fatal(err)
		}
		writeLog(t, birthPath(home), claudeAnswer(birthSession, "2026-11-22T08:00:00Z", "/work"))
		s.scan(t, home)
	}
	for _, tc := range []struct {
		name    string
		correct func(t *testing.T, s stores, home string)
	}{
		{"short source read again in full", reparse},
		{"source of another parser read again in full", func(t *testing.T, s stores, home string) {
			if _, err := s.sessions.DB.Exec(`UPDATE session_sources SET parser_version=-1`); err != nil {
				t.Fatal(err)
			}
			s.scan(t, home)
		}},
		{"rebuild", func(t *testing.T, s stores, home string) {
			if _, err := session.Rebuild(context.Background(), s.sessions.DB, home); err != nil {
				t.Fatal(err)
			}
		}},
		{"earlier record appended", func(t *testing.T, s stores, home string) {
			writeLog(t, birthPath(home), claudeAnswer(birthSession, "2026-11-19T08:00:00Z", "/work"))
			s.scan(t, home)
		}},
		{"old row completed", func(*testing.T, stores, string) {}},
		{"corrected twice before a pass", func(t *testing.T, s stores, home string) {
			reparse(t, s, home)
			writeLog(t, birthPath(home), claudeAnswer(birthSession, "2026-11-18T08:00:00Z", "/work"))
			reparse(t, s, home)
		}},
	} {
		for _, wrong := range []string{"2026-11-21T08:00:00Z", ""} {
			t.Run(tc.name+" "+wrong, func(t *testing.T) {
				s, home := wrongBirth(t, wrong, record)
				tc.correct(t, s, home)
				if wrong != "" {
					if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
						t.Fatalf("before the pass: %s %t", class, applied)
					}
				}
				for range 2 {
					s.reconcile(t, ReconcileOptions{Home: home})
					if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
						t.Fatalf("after the pass: %s %t", class, applied)
					}
				}
				firstAt, stored, _ := readIndexedBirth(t, s)
				if firstAt == wrong || !slices.Contains(session.BirthAliases(stored), wrong) {
					t.Fatalf("birth %q did not retain %q in %q", firstAt, wrong, stored)
				}
			})
		}
	}
}

// The same session ID over other content is not shown to be the same session.
func TestOverrideDoesNotMoveToReplacedContent(t *testing.T) {
	record := claudeUser(birthSession, "2026-11-20T08:00:00Z", "/work", "x")
	other := claudeUser(birthSession, "2026-11-19T08:00:00Z", "/work", "something else")
	for _, wrong := range []string{"2026-11-21T08:00:00Z", ""} {
		for name, replace := range map[string]func(t *testing.T, s stores, home string){
			"rewritten in place": func(t *testing.T, s stores, home string) {
				if err := os.WriteFile(birthPath(home), []byte(other+"\n"+other+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				s.scan(t, home)
			},
			"another file": func(t *testing.T, s stores, home string) {
				if err := os.Rename(birthPath(home), filepath.Join(home, "old")); err != nil {
					t.Fatal(err)
				}
				writeLog(t, birthPath(home), record, record)
				s.scan(t, home)
			},
			"rebuilt over other content": func(t *testing.T, s stores, home string) {
				if err := os.WriteFile(birthPath(home), []byte(other+"\n"+other+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := session.Rebuild(context.Background(), s.sessions.DB, home); err != nil {
					t.Fatal(err)
				}
			},
		} {
			t.Run(name+" "+wrong, func(t *testing.T) {
				s, home := wrongBirth(t, wrong, record)
				replace(t, s, home)
				for range 2 {
					s.reconcile(t, ReconcileOptions{Home: home})
					if class, applied := s.effective(t, birthSession); class != ClassWork || applied {
						t.Fatalf("%s %t", class, applied)
					}
				}
			})
		}
	}
}

// Only a session the SDK started at the root is background work; the same
// commands typed by a person are not.
func TestLocalCommandsByHandStayWork(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	usage := func(entry, cwd string) string {
		id := "by-hand-" + entry + strings.ReplaceAll(cwd, "/", "-")
		lines := localUsage(id, "2026-11-20T08:00:00Z")
		for i, line := range lines {
			line = strings.ReplaceAll(line, `"cwd":"/"`, `"cwd":"`+cwd+`"`)
			if entry == "cli" || entry == "mixed" && i == len(lines)-1 {
				line = strings.ReplaceAll(line, `"entrypoint":"sdk-cli"`, `"entrypoint":"cli"`)
			}
			lines[i] = line
		}
		writeLog(t, filepath.Join(home, ".claude", "projects", id, id+".jsonl"), lines...)
		return id
	}
	work := []string{usage("cli", "/"), usage("cli", "/work"), usage("sdk-cli", "/work"), usage("mixed", "/")}
	background := usage("sdk-cli", "/")
	s.scan(t, home)
	for _, repaired := range []bool{false, true} {
		if repaired {
			if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=0`); err != nil {
				t.Fatal(err)
			}
		}
		s.reconcile(t, ReconcileOptions{Home: home})
		for _, id := range work {
			s.wantOrigin(t, "claude", id, ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
		}
		s.wantOrigin(t, "claude", background, ClassAuxiliary, ReasonMaintenanceOrigin, RuleClaudeLocalCommandV2)
	}
}

// A telemetry-only session is named after its class, for every reader.
func TestTelemetryOnlySessionsAreNamedAfterTheirClass(t *testing.T) {
	s := mixedFixture(t)
	label := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, item := range s.selectScope(t, Selection{Scope: ScopeAll}).Sessions {
			out[item.Client+"/"+item.SessionID] = item.ProjectLabel
		}
		return out
	}
	if got := label(); got["codex/bg-1"] != session.LabelCodexBackground || got["codex/bg-2"] != session.LabelCodexChats {
		t.Fatalf("%v", got)
	}
	s.reconcile(t, ReconcileOptions{})
	listed, err := session.List(context.Background(), s.sessions.DB)
	if err != nil {
		t.Fatal(err)
	}
	whole := []*session.Metadata{}
	for i := range listed {
		whole = append(whole, &listed[i])
	}
	session.ResolveProjects("", "", whole)
	selected := label()
	for _, item := range listed {
		if got := selected[item.Client+"/"+item.SessionID]; got != item.ProjectLabel {
			t.Fatalf("%s: selection %q, list %q", item.SessionID, got, item.ProjectLabel)
		}
	}
	revision := func() string { return dump(t, s.sessions.DB, `SELECT revision FROM serving_generation`) }
	before := revision()
	s.reconcile(t, ReconcileOptions{})
	if revision() != before {
		t.Fatal("an unchanged pass wrote")
	}
}

// A pass that leaves rows to complete is not a finished one.
func TestPendingPassIsNotACheckpoint(t *testing.T) {
	if got := (ReconcileSummary{}).Checkpoint("f"); got != "f" {
		t.Fatal(got)
	}
	if got := (ReconcileSummary{Pending: true}).Checkpoint("f"); got == "f" || got == "" {
		t.Fatal(got)
	}
	s, home := openStores(t), t.TempDir()
	writeLog(t, birthPath(home), claudeUser(birthSession, "2026-11-20T08:00:00Z", "/work", "x"))
	s.scan(t, home)
	if summary := s.reconcile(t, ReconcileOptions{Home: home}); summary.Pending {
		t.Fatal("nothing is left to read")
	}
}

func readIndexedBirth(t *testing.T, s stores) (at, aliases, tail string) {
	t.Helper()
	if err := s.sessions.DB.QueryRow(`SELECT first_at,previous_first_at,tail_hash FROM session_metadata JOIN session_sources USING(source_path) WHERE session_id=?`, birthSession).Scan(&at, &aliases, &tail); err != nil {
		t.Fatal(err)
	}
	return
}

func TestOverrideSurvivesRepeatedCorrectionAfterCoreCommit(t *testing.T) {
	const original = "2026-11-21T08:00:00Z"
	const intermediate = "2026-11-20T08:00:00Z"
	const final = "2026-11-19T08:00:00Z"
	s, home := wrongBirth(t, original, claudeUser(birthSession, intermediate, "/work", "first"))
	ctx := context.Background()
	// Any old post-commit attempt to clear the marker must fail.
	if _, err := s.sessions.DB.Exec(`CREATE TRIGGER forbid_alias_clear BEFORE UPDATE OF previous_first_at ON session_metadata
WHEN NEW.previous_first_at='' AND OLD.previous_first_at<>'' BEGIN SELECT RAISE(ABORT,'cannot clear aliases'); END`); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	assertBinding := func(at string) {
		t.Helper()
		got, found, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession)
		if err != nil || !found || got.BindingDigest != BindingFor("claude", birthSession, Birth{StartedAt: at}).Digest || got.Revision != 1 {
			t.Fatalf("core binding after %s: %+v, %v", at, got, err)
		}
	}
	assertBinding(intermediate)
	writeLog(t, birthPath(home), claudeAnswer(birthSession, final, "/work"))
	s.scan(t, home)
	if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
		t.Fatalf("second correction before core update: %s %t", class, applied)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	assertBinding(final)
	if firstAt, stored, _ := readIndexedBirth(t, s); firstAt != final || !slices.Equal(session.BirthAliases(stored), []string{original, intermediate}) {
		t.Fatalf("start %s, alias history %s", firstAt, stored)
	}
}

func TestFreshLimitedOverrideSurvivesLegacyReplacementMarker(t *testing.T) {
	path := birthPath(t.TempDir())
	s := openStores(t)
	s.indexSession(t, "claude", birthSession, path, "one", "prefix", "")
	// Another copy still has the legacy replacement marker.
	s.indexSession(t, "claude", birthSession, path+".other", "two", "prefix", "")
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET previous_first_at='!' WHERE source_path=?`, path+".other"); err != nil {
		t.Fatal(err)
	}
	s.override(t, "claude", birthSession, ClassAuxiliary)
	s.reconcile(t, ReconcileOptions{})
	got, found, err := s.core.OriginOverrideRecord(context.Background(), "claude", birthSession)
	if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied || err != nil || !found ||
		!got.BindingLimited || got.BindingState != BindingMatched || got.Revision != 1 {
		t.Fatalf("fresh limited override: %s %t, %+v, %v", class, applied, got, err)
	}
}

func TestOverrideRejectsSameHeadWithReplacedIndexedTail(t *testing.T) {
	const old = "2026-11-21T08:00:00Z"
	const newAt = "2026-11-19T08:00:00Z"
	for _, rebuild := range []bool{false, true} {
		t.Run(map[bool]string{true: "rebuild", false: "scan"}[rebuild], func(t *testing.T) {
			head := claudeUser(birthSession, "2026-11-20T08:00:00Z", "/old", strings.Repeat("x", 5<<10))
			s, home := wrongBirth(t, old, head+"\n"+claudeUser(birthSession, old, "/old", "tail"))
			_, _, tail := readIndexedBirth(t, s)
			if tail == "" {
				t.Fatal("indexed tail has no anchor")
			}
			path := birthPath(home)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			replacement := head + "\n" + claudeUser(birthSession, newAt, "/other", strings.Repeat("y", 6<<10)) + "\n"
			if err := os.WriteFile(path, []byte(replacement), 0o600); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) || after.Size() <= before.Size() {
				t.Fatalf("fixture did not rewrite in place: %v", err)
			}
			if rebuild {
				if _, err := session.Rebuild(context.Background(), s.sessions.DB, home); err != nil {
					t.Fatal(err)
				}
			} else {
				s.scan(t, home)
			}
			s.reconcile(t, ReconcileOptions{Home: home})
			firstAt, aliases, newTail := readIndexedBirth(t, s)
			if class, applied := s.effective(t, birthSession); firstAt != newAt || aliases != "" || tail == newTail || class != ClassWork || applied {
				t.Fatalf("%s %t; %s aliases %q tail unchanged=%t", class, applied, firstAt, aliases, tail == newTail)
			}
		})
	}
}

func TestOverrideMatchesAnAliasFromAnySourceCopy(t *testing.T) {
	ctx := context.Background()
	s := openStores(t)
	home := t.TempDir()
	path := birthPath(home)
	const original = "2026-11-21T08:00:00Z"
	const final = "2026-11-19T08:00:00Z"
	s.indexSession(t, "claude", birthSession, path, "one", "prefix", original)
	s.override(t, "claude", birthSession, ClassAuxiliary)
	s.indexSession(t, "claude", birthSession, path+".other", "two", "prefix", final)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET first_at='2026-11-20T08:00:00Z',previous_first_at=? WHERE source_path=?`, original, path); err != nil {
		t.Fatal(err)
	}
	if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
		t.Fatalf("alias on noncanonical copy: %s %t", class, applied)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	got, found, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession)
	if err != nil || !found || got.BindingDigest != BindingFor("claude", birthSession, Birth{StartedAt: final}).Digest {
		t.Fatalf("alias did not normalize to the canonical binding: %+v, %v", got, err)
	}
}

func TestOverrideFollowsBirthAcrossMainAndSubagentCopies(t *testing.T) {
	const current = "2026-11-20T08:00:00Z"
	const bound = "2026-11-22T08:00:00Z"
	for _, method := range []string{"repair", "append", "rebuild"} {
		for _, old := range []string{"", "2026-11-23T08:00:00Z"} {
			t.Run(method+"/"+old, func(t *testing.T) {
				ctx, home := context.Background(), t.TempDir()
				s := openStores(t)
				main := birthPath(home)
				sub := filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents", "agent-1.jsonl")
				writeLog(t, main, claudeUser(birthSession, current, "/work", "main"), `{"type":"last-prompt","sessionId":"`+birthSession+`"}`)
				writeLog(t, sub, claudeUser(birthSession, bound, "/work", "subagent"))
				s.scan(t, home)
				if _, err := s.sessions.DB.Exec("UPDATE session_metadata SET first_at=? WHERE source_path=?", old, main); err != nil {
					t.Fatal(err)
				}
				s.override(t, "claude", birthSession, ClassAuxiliary)
				switch method {
				case "repair":
					if _, err := s.sessions.DB.Exec("UPDATE session_metadata SET record_facts=0 WHERE source_path=?", main); err != nil {
						t.Fatal(err)
					}
					plan, err := session.PlanFactRepairs(ctx, s.sessions.DB)
					if err != nil {
						t.Fatal(err)
					}
					if err := session.ApplyFactRepairs(ctx, s.sessions.DB, &plan); err != nil {
						t.Fatal(err)
					}
				case "append":
					writeLog(t, main, claudeAnswer(birthSession, current, "/work"))
					s.scan(t, home)
				case "rebuild":
					if _, err := session.Rebuild(ctx, s.sessions.DB, home); err != nil {
						t.Fatal(err)
					}
				}
				if class, applied := s.effective(t, birthSession); class != ClassAuxiliary || !applied {
					t.Fatalf("binding lost before reconciliation: %s %t", class, applied)
				}
				s.reconcile(t, ReconcileOptions{Home: home})
				override, found, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession)
				if err != nil || !found || override.BindingDigest != BindingFor("claude", birthSession, Birth{StartedAt: current}).Digest || override.Revision != 1 {
					t.Fatalf("binding failed to normalize: %+v %v", override, err)
				}
			})
		}
	}
}

func TestOverrideFollowsIndependentRepairPassesAndPortableRestore(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	s := openStores(t)
	main := birthPath(home)
	sub := filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents", "agent-1.jsonl")
	const early = "2026-11-20T08:00:00Z"
	const late = "2026-11-22T08:00:00Z"
	writeLog(t, main, claudeUser(birthSession, early, "/work", "main"))
	writeLog(t, sub, claudeUser(birthSession, late, "/work", "subagent"))
	s.scan(t, home)
	if _, err := s.sessions.DB.Exec("UPDATE session_metadata SET first_at='',record_facts=0"); err != nil {
		t.Fatal(err)
	}
	s.override(t, "claude", birthSession, ClassAuxiliary)
	if err := os.Rename(main, main+".off"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	lateDigest := BindingFor("claude", birthSession, Birth{StartedAt: late}).Digest
	if override, _, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession); err != nil || override.BindingDigest != lateDigest {
		t.Fatalf("subagent-only pass: %+v %v", override, err)
	}
	if err := os.Rename(main+".off", main); err != nil {
		t.Fatal(err)
	}
	// Portable restore stages an override unmatched. Move the subagent's
	// current birth into history to exercise reactivation through an alias.
	if _, err := s.sessions.DB.Exec("UPDATE session_metadata SET previous_first_at=?,first_at=? WHERE source_path=?", late, early, sub); err != nil {
		t.Fatal(err)
	}
	if _, err := s.core.DB.Exec("UPDATE origin_overrides SET binding_state='unmatched'"); err != nil {
		t.Fatal(err)
	}
	summary := s.reconcile(t, ReconcileOptions{Home: home})
	if class, applied := s.effective(t, birthSession); summary.Reactivated != 1 || class != ClassAuxiliary || !applied {
		t.Fatalf("restored alias did not activate: %+v %s %t", summary, class, applied)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	if override, _, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession); err != nil ||
		override.BindingDigest != BindingFor("claude", birthSession, Birth{StartedAt: early}).Digest || override.Revision != 1 {
		t.Fatalf("restored binding: %+v %v", override, err)
	}
}

func TestLegacyWriterThenCandidateAppendPreservesOverrideAndAliases(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	s := openStores(t)
	main := birthPath(home)
	const first = "2026-11-20T08:00:00Z"
	const history = "2026-11-18T08:00:00Z"
	writeLog(t, main, claudeUser(birthSession, first, "/work", strings.Repeat("x", 8<<10)))
	s.scan(t, home)
	s.override(t, "claude", birthSession, ClassAuxiliary)
	_, _, staleTail := readIndexedBirth(t, s)
	writeLog(t, main, `{"type":"last-prompt","sessionId":"`+birthSession+`","lastPrompt":"fixture"}`)
	s.scan(t, home)
	// This is the shape rc.1 leaves when an untimed append updates the cursor
	// but clears first_at and its parser seed without touching the new columns.
	if _, err := s.sessions.DB.Exec(`UPDATE session_sources SET tail_hash=?,parser_context=json_set(parser_context,'$.first_at','')`, staleTail); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET first_at='',record_facts=1,previous_first_at=?`, history); err != nil {
		t.Fatal(err)
	}
	writeLog(t, main, claudeAnswer(birthSession, "2026-11-22T08:00:00Z", "/work"))
	s.scan(t, home)
	s.reconcile(t, ReconcileOptions{Home: home})
	s.reconcile(t, ReconcileOptions{Home: home})
	at, aliases, _ := readIndexedBirth(t, s)
	if at != first || !slices.Contains(session.BirthAliases(aliases), history) {
		t.Fatalf("append lost the original time or a same-generation alias: %q %q", at, aliases)
	}
	override, found, err := s.core.OriginOverrideRecord(ctx, "claude", birthSession)
	if class, applied := s.effective(t, birthSession); err != nil || !found || override.Revision != 1 || class != ClassAuxiliary || !applied {
		t.Fatalf("legacy append lost the explicit override: %s %t %+v %v", class, applied, override, err)
	}
}
