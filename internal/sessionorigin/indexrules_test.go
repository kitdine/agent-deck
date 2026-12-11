package sessionorigin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Transcript shapes below follow the client logs; paths and text are synthetic.
func claudeUser(id, at, cwd, content string) string {
	return `{"type":"user","sessionId":"` + id + `","timestamp":"` + at + `","cwd":"` + cwd + `","entrypoint":"sdk-cli","promptSource":"sdk","message":{"role":"user","content":"` + content + `"}}`
}

func claudeAnswer(id, at, cwd string) string {
	return `{"type":"assistant","sessionId":"` + id + `","timestamp":"` + at + `","cwd":"` + cwd + `","entrypoint":"sdk-cli","message":{"role":"assistant","id":"m-` + id + `","model":"claude-sonnet-5-5","usage":{"input_tokens":5,"output_tokens":2},"content":[{"type":"text","text":"done"}]}}`
}

func localUsage(id, at string) []string {
	return []string{
		`{"type":"mode","sessionId":"` + id + `"}`,
		`{"type":"user","isMeta":true,"sessionId":"` + id + `","timestamp":"` + at + `","cwd":"/","entrypoint":"sdk-cli","message":{"role":"user","content":"<local-command-caveat>x</local-command-caveat>"}}`,
		claudeUser(id, at, "/", "<command-name>/usage</command-name>"),
		`{"type":"system","subtype":"local_command","sessionId":"` + id + `","timestamp":"` + at + `","cwd":"/","entrypoint":"sdk-cli","content":"<local-command-stdout>x</local-command-stdout>"}`,
	}
}

func codexMeta(id, extra string) string {
	return `{"timestamp":"2026-11-20T08:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work"` + extra + `}}`
}

func writeLog(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

func (s stores) scan(t *testing.T, home string) {
	t.Helper()
	if _, err := session.Scan(context.Background(), s.sessions.DB, home); err != nil {
		t.Fatal(err)
	}
}

const (
	autoObserver     = "aaaaaaaa-0000-4000-8000-000000000001"
	autoLogDir       = "aaaaaaaa-0000-4000-8000-000000000002"
	autoUsageCommand = "aaaaaaaa-0000-4000-8000-000000000003"
	autoSameName     = "bbbbbbbb-0000-4000-8000-000000000001"
	autoOtherMem     = "bbbbbbbb-0000-4000-8000-000000000002"
	autoSDKWork      = "bbbbbbbb-0000-4000-8000-000000000003"
	autoPrompt       = "bbbbbbbb-0000-4000-8000-000000000004"
	autoSkill        = "bbbbbbbb-0000-4000-8000-000000000005"
	autoPrefix       = "bbbbbbbb-0000-4000-8000-000000000006"
)

// autoCohort writes background sessions and their look-alikes, and returns
// the wanted rule of each; an empty rule is default Work.
func autoCohort(t *testing.T, home string) map[string]string {
	at := "2026-11-20T08:00:00.000Z"
	projects := filepath.Join(home, ".claude", "projects")
	observers := filepath.Join(home, ".claude-mem", "observer-sessions")
	claude := func(dir, id string, lines ...string) {
		writeLog(t, filepath.Join(projects, dir, id+".jsonl"), lines...)
	}
	chat := func(id, cwd string) []string {
		return []string{claudeUser(id, at, cwd, "hello"), claudeAnswer(id, at, cwd)}
	}
	claude("observer", autoObserver, chat(autoObserver, observers+"/-1442")...)
	logDir := session.EncodedProject(observers) + "--1442"
	claude(logDir, autoLogDir, `{"type":"user","sessionId":"`+autoLogDir+`","timestamp":"`+at+`","message":{"role":"user","content":"hi"}}`)
	claude("root", autoUsageCommand, localUsage(autoUsageCommand, at)...)
	claude("same-name", autoSameName, chat(autoSameName, "/work/.claude-mem/observer-sessions")...)
	claude("mem", autoOtherMem, chat(autoOtherMem, filepath.Join(home, ".claude-mem", "plugin"))...)
	claude("prefix", autoPrefix, chat(autoPrefix, observers+"-mine")...)
	claude("sdk", autoSDKWork, append(localUsage(autoSDKWork, at), chat(autoSDKWork, "/")...)...)
	claude("prompt", autoPrompt, append(localUsage(autoPrompt, at), claudeUser(autoPrompt, at, "/", "a question"))...)
	claude("skill", autoSkill, claudeUser(autoSkill, at, "/", "<command-name>/review</command-name>"))
	codex := func(id, extra string) {
		writeLog(t, filepath.Join(home, ".codex", "sessions", "2026", "11", "20", "rollout-2026-11-20T08-00-00-"+id+".jsonl"), codexMeta(id, extra),
			`{"timestamp":"2026-11-20T08:00:01Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-6.2-sol"}}`,
			`{"timestamp":"2026-11-20T08:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":70,"output_tokens":7}}}}`)
	}
	codex("cccccccc-0000-4000-8000-000000000001", `,"thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}}`)
	codex("cccccccc-0000-4000-8000-000000000002", `,"thread_source":"subagent","source":{"subagent":{"thread_spawn":{"depth":1}}}`)
	codex("cccccccc-0000-4000-8000-000000000003", `,"thread_source":"user","source":"cli"`)
	return map[string]string{
		"claude/" + autoObserver: RuleClaudeMemObserverPathV1, "claude/" + autoLogDir: RuleClaudeMemObserverPathV1,
		"claude/" + autoUsageCommand: RuleClaudeLocalCommandV2,
		"claude/" + autoSameName:     "", "claude/" + autoOtherMem: "", "claude/" + autoSDKWork: "", "claude/" + autoPrompt: "", "claude/" + autoSkill: "", "claude/" + autoPrefix: "",
		"codex/cccccccc-0000-4000-8000-000000000001": RuleCodexGuardianReviewV1,
		"codex/cccccccc-0000-4000-8000-000000000002": "", "codex/cccccccc-0000-4000-8000-000000000003": "",
	}
}

func (s stores) wantCohort(t *testing.T, want map[string]string) {
	t.Helper()
	auxiliary := 0
	var unlinkedGuardian string
	for key, rule := range want {
		client, id, _ := strings.Cut(key, "/")
		if rule == "" {
			s.wantOrigin(t, client, id, ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
			continue
		}
		s.wantOrigin(t, client, id, ClassAuxiliary, ReasonMaintenanceOrigin, rule)
		if rule == RuleCodexGuardianReviewV1 {
			unlinkedGuardian = id
		} else {
			auxiliary++
		}
	}
	work, aux, all := s.selectScope(t, Selection{Scope: ScopeWork}), s.selectScope(t, Selection{Scope: ScopeAuxiliary}), s.selectScope(t, Selection{Scope: ScopeAll})
	if aux.Counts.Sessions != auxiliary || all.Counts.Sessions != len(want) || work.Counts.Sessions+aux.Counts.Sessions != all.Counts.Sessions {
		t.Fatalf("work %d + auxiliary %d, all %d", work.Counts.Sessions, aux.Counts.Sessions, all.Counts.Sessions)
	}
	// The Guardian's own class is still Auxiliary. Without a verified
	// parent, its tree scope is unknown and it supplies no root count.
	guardian := all.Tree.Node(session.TreeKey{Client: "codex", ID: unlinkedGuardian})
	if guardian.Role != "guardian" || guardian.Root != "" ||
		all.TreeScope("codex", unlinkedGuardian) != ClassUnknown ||
		!work.SessionFilter().Allows("codex", unlinkedGuardian) ||
		aux.SessionFilter().Allows("codex", unlinkedGuardian) || all.RootCounts.Sessions != len(want)-2 {
		t.Fatalf("unlinked Guardian %+v and root counts %+v", guardian, all.RootCounts)
	}
	if len(all.CoverageGaps) != 0 {
		t.Fatalf("coverage gaps %v", all.CoverageGaps)
	}
}

func TestBackgroundSessionsAreAuxiliaryWithoutConfiguration(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	want := autoCohort(t, home)
	s.scan(t, home)
	if _, err := usage.New(s.core, home).Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	const events = `SELECT count(*)||'/'||total(input_tokens)||'/'||total(output_tokens) FROM usage_events`
	before := dump(t, s.core.DB, events)
	s.reconcile(t, ReconcileOptions{Home: home})
	s.wantCohort(t, want)
	if after := dump(t, s.core.DB, events); after != before || strings.HasPrefix(before, "0/") {
		t.Fatalf("usage %q -> %q", before, after)
	}
	if summary := s.reconcile(t, ReconcileOptions{Home: home}); summary.Changed != 0 {
		t.Fatalf("unchanged pass %+v", summary)
	}

	// A model call returns the session to Work, and an override still wins.
	writeLog(t, filepath.Join(home, ".claude", "projects", "root", autoUsageCommand+".jsonl"), claudeAnswer(autoUsageCommand, "2026-11-20T09:00:00.000Z", "/"))
	s.scan(t, home)
	s.reconcile(t, ReconcileOptions{Home: home})
	s.wantOrigin(t, "claude", autoUsageCommand, ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
	s.override(t, "claude", autoObserver, ClassWork)
	for _, item := range s.selectScope(t, Selection{Scope: ScopeAuxiliary}).Sessions {
		if item.SessionID == autoObserver {
			t.Fatal("override lost to the automatic class")
		}
	}
}

func TestConfiguredDataDirObserverSessionsAreAuxiliary(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	if err := SaveSourceConfig(s.root, SourceConfig{ClaudeMem: AdapterConfig{DataDir: "/elsewhere/mem", Disabled: true}}); err != nil {
		t.Fatal(err)
	}
	writeLog(t, filepath.Join(home, ".claude", "projects", "x", autoObserver+".jsonl"), claudeUser(autoObserver, "2026-11-20T08:00:00Z", "/elsewhere/mem/observer-sessions/-7", "x"), claudeAnswer(autoObserver, "2026-11-20T08:00:01Z", "/elsewhere/mem/observer-sessions/-7"))
	s.scan(t, home)
	s.reconcile(t, ReconcileOptions{Home: home})
	s.wantOrigin(t, "claude", autoObserver, ClassAuxiliary, ReasonMaintenanceOrigin, RuleClaudeMemObserverPathV1)
}

// An index written before this release has no facts and lost start times. The
// first pass completes it from the sources without scanning them again.
func TestUpgradedIndexIsCompletedOnTheFirstPass(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	want := autoCohort(t, home)
	s.scan(t, home)
	const births = `SELECT session_id||' '||first_at FROM session_metadata ORDER BY 1`
	correct := dump(t, s.sessions.DB, births)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=0,first_at=CASE WHEN client='claude' THEN '' ELSE first_at END`); err != nil {
		t.Fatal(err)
	}
	// One lost start was replaced by a later increment.
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET first_at='2026-11-28T00:00:00Z' WHERE session_id=?`, autoOtherMem); err != nil {
		t.Fatal(err)
	}
	s.reconcileWithoutRepair(t, home)
	s.override(t, "claude", autoObserver, ClassWork)
	s.override(t, "claude", autoOtherMem, ClassAuxiliary)
	sources := dump(t, s.sessions.DB, `SELECT source_path||cursor||scanned_at FROM session_sources ORDER BY 1`)

	s.reconcile(t, ReconcileOptions{Home: home})
	if got := dump(t, s.sessions.DB, births); got != correct {
		t.Fatalf("births\n%s\nwant\n%s", got, correct)
	}
	if got := dump(t, s.sessions.DB, `SELECT source_path||cursor||scanned_at FROM session_sources ORDER BY 1`); got != sources {
		t.Fatal("the upgrade scanned sources again")
	}
	for key, rule := range want {
		client, id, _ := strings.Cut(key, "/")
		if origin, _ := s.origin(t, client, id); rule != "" && origin.RuleVersion != rule {
			t.Fatalf("%s = %+v, want %s", key, origin, rule)
		}
	}
	classes := map[string]string{}
	for _, item := range s.selectScope(t, Selection{Scope: ScopeAll}).Sessions {
		classes[item.SessionID] = item.Origin.Effective
	}
	if classes[autoObserver] != ClassWork || classes[autoOtherMem] != ClassAuxiliary {
		t.Fatalf("overrides lost with the corrected births: %v", classes)
	}
	if missing := s.selectScope(t, Selection{Scope: ScopeAll}).Counts.MissingDurationCount; missing != 0 {
		t.Fatalf("%d sessions without a duration", missing)
	}
	if summary := s.reconcile(t, ReconcileOptions{Home: home}); summary.Changed != 0 {
		t.Fatalf("second pass %+v", summary)
	}
}

// reconcileWithoutRepair classifies as the previous release would have: with
// every row's facts unknown.
func (s stores) reconcileWithoutRepair(t *testing.T, home string) {
	t.Helper()
	readOnly := s
	opened, err := openReadOnlySessions(s.root)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	readOnly.sessions = opened
	readOnly.reconcile(t, ReconcileOptions{Home: home})
}

func TestUnreadableSourceStaysWorkAndIsRetried(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	path := filepath.Join(home, ".claude", "projects", "root", autoUsageCommand+".jsonl")
	writeLog(t, path, localUsage(autoUsageCommand, "2026-11-20T08:00:00Z")...)
	s.scan(t, home)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=0`); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	s.wantOrigin(t, "claude", autoUsageCommand, ClassWork, ReasonDefaultWork, RuleDefaultWorkV1)
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	s.wantOrigin(t, "claude", autoUsageCommand, ClassAuxiliary, ReasonMaintenanceOrigin, RuleClaudeLocalCommandV2)
}

func openReadOnlySessions(root string) (*store.Store, error) {
	return store.OpenSessionsReadOnly(context.Background(), root)
}

// A normal rewrite can restore a lost start time before the first pass.
func TestOverrideSetWithoutABirthSurvivesItsDiscovery(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	writeLog(t, filepath.Join(home, ".claude", "projects", "x", autoOtherMem+".jsonl"), claudeUser(autoOtherMem, "2026-11-20T08:00:00Z", "/work", "x"))
	s.scan(t, home)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET first_at=''`); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	s.override(t, "claude", autoOtherMem, ClassAuxiliary)
	if _, err := s.sessions.DB.Exec(`UPDATE session_metadata SET record_facts=0`); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	if selected := s.selectScope(t, Selection{Scope: ScopeAuxiliary}); len(selected.Sessions) != 1 {
		t.Fatal("override lost when the start time became known")
	}
}
