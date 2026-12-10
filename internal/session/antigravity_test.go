package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityReadBytesMeasureNativePublicationRetry(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	const retryID = "a-retry"
	fixture.Row(t, summary, retryID, "", "")
	log := strings.Replace(fixture.Planner(1, 7, ""), `,"model":"gemini-4-carbon-high"`, "", 1)
	path := fixture.Log(t, root, retryID, platform.AntigravityPrimaryLog, log)
	journal := fixture.Conversation(t, root, retryID) + "-journal"
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err = Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}

	// The new source sends the scan through per-source publication while the
	// first source still has an unchanged checkpoint from the blocked copy.
	fixture.Row(t, summary, "z-new", "", "")
	newLog := fixture.Planner(1, 8, "")
	fixture.Log(t, root, "z-new", platform.AntigravityPrimaryLog, newLog)
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != 2 || sources[0].Path != path {
		t.Fatalf("discover retry and new source in order: %v", err)
	}
	const inventoryID = "native-publication-retry"
	var epoch int64
	if err = index.DB.QueryRowContext(ctx, "SELECT epoch FROM session_index_generation WHERE singleton=1").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	inventory := make([]store.InventorySource, 0, len(sources))
	for _, src := range sources {
		inventory = append(inventory, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	if err = index.AcceptInventory(ctx, inventoryID, epoch, inventory, time.Now()); err != nil {
		t.Fatal(err)
	}

	metrics := &ingest.Metrics{}
	coordinator := ingest.NewCoordinator(sources, ingest.Options{Metrics: metrics, RequirePlans: true})
	defer coordinator.Close()
	if err = coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
		t.Fatal(err)
	}
	coordinator.ConsumerDone(ingest.ConsumerUsage)
	if err = PlanForCoordinator(ctx, index.DB, home, sources, coordinator); err != nil {
		t.Fatal(err)
	}
	coordinator.Start(ctx)
	defer coordinator.ConsumerDone(ingest.ConsumerSession)

	// The selected log disappears during the publication check, then returns
	// unchanged before the bounded rebuild. Ending the journal changes the
	// generation key, so preparing again now reads the log.
	visible := filepath.Dir(path)
	hidden := visible + "-hidden"
	original := beginSessionPublication
	t.Cleanup(func() { beginSessionPublication = original })
	displaced := false
	beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		tx, release, err := original(ctx, db)
		if err != nil || displaced {
			return tx, release, err
		}
		if err = os.Rename(visible, hidden); err != nil {
			_ = tx.Rollback()
			release()
			return nil, nil, err
		}
		displaced = true
		return tx, func() {
			release()
			if err := os.Rename(hidden, visible); err != nil {
				t.Error(err)
				return
			}
			if err := os.Remove(journal); err != nil {
				t.Error(err)
			}
		}, nil
	}
	if _, err = ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Coordinator: coordinator, CoverageInventoryID: inventoryID}); err != nil {
		t.Fatal(err)
	}
	for _, count := range metrics.Counts() {
		if count.Key == "read_bytes" && count.Value != int64(len(log)+len(newLog)) {
			t.Fatalf("publication retry read_bytes = %d, want %d including %d rebuilt bytes", count.Value, len(log)+len(newLog), len(log))
		}
		if count.Key == "read_calls" && count.Value != 4 {
			t.Fatalf("publication retry read_calls = %d, want 4", count.Value)
		}
	}
}

func TestLaterAntigravityTime(t *testing.T) {
	const whole = "2026-11-20T12:00:00Z"
	const fraction = "2026-11-20T12:00:00.1Z"
	for _, tc := range []struct{ a, b, want string }{
		{whole, fraction, fraction},
		{fraction, whole, fraction},
		{"", whole, whole},
		{whole, "", whole},
		{"invalid", fraction, fraction},
		{fraction, "invalid", fraction},
		{"", "", ""},
		{"invalid", "", ""},
		{"", "invalid", ""},
		{"invalid", "also invalid", ""},
	} {
		if got := laterAntigravityTime(tc.a, tc.b); got != tc.want {
			t.Errorf("laterAntigravityTime(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAntigravityIndexMergesTimesAcrossAppend(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "times", "", "")
	record := func(step int, at string) string {
		return strings.Replace(fixture.Planner(step, 1, ""), fixture.At, at, 1)
	}
	const earlierWhole = "2026-11-20T12:00:00Z"
	const earlierFraction = "2026-11-20T12:00:00.000000001Z"
	const laterWhole = "2026-11-20T12:00:01Z"
	const laterFraction = "2026-11-20T12:00:01.000000001Z"
	path := fixture.Log(t, root, "times", platform.AntigravityPrimaryLog, record(1, earlierFraction)+record(2, laterWhole))
	sessions, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	check := func(wantFirst, wantLast string) {
		t.Helper()
		if _, err := Scan(ctx, sessions.DB, home); err != nil {
			t.Fatal(err)
		}
		var first, last string
		err := sessions.DB.QueryRow("SELECT first_at,last_at FROM session_metadata WHERE client='antigravity' AND session_id='times'").Scan(&first, &last)
		if err != nil || first != wantFirst || last != wantLast {
			t.Fatalf("session bounds (%q, %q), want (%q, %q): %v", first, last, wantFirst, wantLast, err)
		}
	}
	check(earlierFraction, laterWhole)
	fixture.Append(t, path, record(3, earlierWhole)+record(4, laterFraction))
	check(earlierWhole, laterFraction)
}

func TestAntigravityIndexVisibleTextAndCleanup(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	roots := fixture.Roots(t, home)
	summary := fixture.Summary(t, roots[0], false)
	fixture.Row(t, summary, "search", "", "FauxVisiblePrompt")
	path := fixture.Log(t, roots[0], "search", platform.AntigravityPrimaryLog,
		`{"type":"USER_INPUT","step_index":0,"text":"FauxVisiblePrompt content","created_at":"2026-11-20T08:00:00Z"}`+"\n"+
			fixture.Planner(1, 12, `,"text":"FauxVisibleReply","thinking":"FauxThinkingPrivate","tool_calls":[{"name":"read_file","result":"FauxResultPrivate"}]`)+
			`{"type":"SYSTEM_MESSAGE","step_index":2,"text":"FauxSystemPrivate"}`+"\n"+
			`{"type":"EPHEMERAL_MESSAGE","step_index":3,"text":"FauxTemporaryPrivate"}`+"\n")
	sessions, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	verify := func(query string, want int) {
		t.Helper()
		documents, err := Search(ctx, sessions.DB, query)
		if err != nil || len(documents) != want {
			t.Fatalf("search %s: %+v %v", query, documents, err)
		}
	}
	if _, err := Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	verify("FauxVisiblePrompt", 1)
	verify("FauxVisibleReply", 1)
	for _, private := range []string{"FauxThinkingPrivate", "FauxResultPrivate", "FauxSystemPrivate", "FauxTemporaryPrivate", "FauxPreviewPrivate"} {
		verify(private, 0)
	}
	var title, project string
	if err := sessions.DB.QueryRow("SELECT ai_title,project FROM session_metadata WHERE session_id='search'").Scan(&title, &project); err != nil {
		t.Fatal(err)
	}
	if title != "FauxVisiblePrompt" || project != "/synthetic/project" {
		t.Fatalf("title/project: %q %q", title, project)
	}
	line := fixture.Planner(4, 2, `,"text":"FauxVisibleAppend"`)
	fixture.Append(t, path, strings.TrimSuffix(line, "\n"))
	if _, err := Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	verify("FauxVisibleAppend", 0)
	fixture.Append(t, path, "\n")
	if _, err := Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	verify("FauxVisibleAppend", 1)
	verify("FauxVisiblePrompt", 1)
	if err := os.Rename(path, path+".fixture"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".fixture", path); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, sessions.DB, home); !ingest.NeedsRetry(err) {
		t.Fatalf("wanted temporary failure, got %v", err)
	}
	verify("FauxVisibleReply", 1)
	repairs, err := PlanFactRepairs(ctx, sessions.DB)
	if err != nil || !repairs.Empty() || repairs.Pending {
		t.Fatalf("native rows entered legacy rollout repair: %+v %v", repairs, err)
	}
	if result, err := ShowWithActivity(ctx, sessions.DB, ingest.Antigravity, "search", true); err != nil || len(result.Documents) != 3 {
		t.Fatalf("indexed native detail depended on opening the source: %+v %v", result, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	verify("FauxVisibleReply", 0)
}

func TestAntigravitySearchOrdersByEventInstant(t *testing.T) {
	ctx := t.Context()
	home, state := t.TempDir(), t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "search-times", "", "")

	var log strings.Builder
	for step, item := range []struct{ at, text string }{
		{fixture.At, "Chronology whole"},
		{"2026-11-20T08:00:00.1Z", "Chronology equal first"},
		{"", "Chronology unknown"},
		{"2026-11-20T08:00:00.100000001Z", "Chronology nanosecond later"},
		{"2026-11-20T03:00:00.1-05:00", "Chronology equal second"},
	} {
		line := fixture.Planner(step, 1, `,"text":"`+item.text+`"`)
		log.WriteString(strings.Replace(line, fixture.At, item.at, 1))
	}
	fixture.Log(t, root, "search-times", platform.AntigravityPrimaryLog, log.String())
	sessions, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	if _, err = Scan(ctx, sessions.DB, home); err != nil {
		t.Fatal(err)
	}
	hits, err := Search(ctx, sessions.DB, "Chronology")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Chronology nanosecond later", "Chronology equal first", "Chronology equal second", "Chronology whole", "Chronology unknown"}
	if len(hits) != len(want) {
		t.Fatalf("search returned %d hits, want %d: %+v", len(hits), len(want), hits)
	}
	for i, text := range want {
		if hits[i].Text != text {
			t.Errorf("hit %d = %q, want %q", i, hits[i].Text, text)
		}
	}
}

func TestAntigravityAppendSearchMatchesFreshScan(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "replay", "", "")
	start := fixture.Planner(4, 1, `,"text":"MatchedReplay first","tool_calls":[{"id":"tool","name":"read_file","status":"started"}]`)
	path := fixture.Log(t, root, "replay", platform.AntigravityPrimaryLog, start)
	index := openAntigravityTestIndex(t)
	scanHits := func(db *sql.DB) []Document {
		t.Helper()
		if _, err := Scan(ctx, db, home); err != nil {
			t.Fatal(err)
		}
		hits, err := Search(ctx, db, "MatchedReplay")
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	initial := scanHits(index)
	if len(initial) != 1 {
		t.Fatalf("initial hits = %+v", initial)
	}
	check := func(name, line string, wantHits int) {
		t.Helper()
		fixture.Append(t, path, line)
		got := scanHits(index)
		fresh := scanHits(openAntigravityTestIndex(t))
		if len(fresh) != wantHits || !slices.Equal(got, fresh) {
			t.Fatalf("%s: initial=%d incremental=%d fresh=%d, incremental hits %+v, fresh hits %+v", name, len(initial), len(got), len(fresh), got, fresh)
		}
	}
	check("same step terminal replay", strings.Replace(start, "started", "completed", 1), 1)
	check("new lower step", fixture.Planner(2, 1, `,"text":"MatchedReplay lower"`), 2)
	requireAntigravityAppendOnly(t, index)
	check("first forward append", fixture.Planner(5, 1, `,"text":"MatchedReplay later"`), 3)
	check("second forward append", fixture.Planner(6, 1, `,"text":"MatchedReplay latest"`), 4)
}

func requireAntigravityAppendOnly(t *testing.T, index *sql.DB) {
	t.Helper()
	_, err := index.Exec(`CREATE TRIGGER forbid_source_rebuild BEFORE DELETE ON session_metadata
		BEGIN SELECT RAISE(ABORT, 'unexpected source rebuild'); END`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAntigravitySummaryAdvancesAcrossAppends(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, true)
	fixture.Row(t, summary, "active", "", "AppendTrace")
	setProgress := func(count int, at string) {
		t.Helper()
		if _, err := summary.Exec("UPDATE conversation_summaries SET step_count=?,last_modified_time=?", count, at); err != nil {
			t.Fatal(err)
		}
	}
	setProgress(1, fixture.At)
	path := fixture.Log(t, root, "active", platform.AntigravityPrimaryLog, fixture.Planner(0, 1, `,"text":"AppendTrace first"`))
	index := openAntigravityTestIndex(t)
	check := func(want []string, lastAt string) {
		t.Helper()
		scan, err := Scan(ctx, index, home)
		if err != nil || scan.Documents != 1 {
			t.Fatalf("scan = %+v, err = %v, want one new document", scan, err)
		}
		hits, err := Search(ctx, index, "AppendTrace")
		if err != nil || len(hits) != len(want) {
			t.Fatalf("hits = %+v, err = %v, want %v", hits, err, want)
		}
		for i, text := range want {
			if hits[i].Text != text {
				t.Errorf("hit %d = %q, want %q", i, hits[i].Text, text)
			}
		}
		var gotLast, title string
		if err := index.QueryRow("SELECT last_at,ai_title FROM session_metadata WHERE session_id='active'").Scan(&gotLast, &title); err != nil {
			t.Fatal(err)
		}
		if gotLast != lastAt || title != "AppendTrace" {
			t.Fatalf("last_at = %q, title = %q, want %q and AppendTrace", gotLast, title, lastAt)
		}
	}
	want := []string{"AppendTrace first"}
	check(want, fixture.At)
	requireAntigravityAppendOnly(t, index)
	for i, at := range []string{"2026-11-21T08:00:00Z", "2026-11-22T08:00:00Z"} {
		// The suffix proves the summary preview. The prefix already proved its title.
		text := "FauxPreviewPrivate AppendTrace " + at
		fixture.Append(t, path, fixture.Planner(i+1, 1, `,"text":"`+text+`"`))
		setProgress(i+2, at)
		want = append(want, text)
		check(want, at)
	}
}

func TestAntigravitySessionReplaysChangedSummary(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	fixture.Row(t, summary, "corrected", "", "Original")
	const later = "2026-11-21T08:00:00Z"
	if _, err := summary.Exec("UPDATE conversation_summaries SET parent_conversation_id='former-parent',last_modified_time=?", later); err != nil {
		t.Fatal(err)
	}
	path := fixture.Log(t, root, "corrected", platform.AntigravityPrimaryLog,
		fixture.Planner(0, 1, `,"text":"Original message"`)+fixture.Planner(1, 1, `,"text":"Corrected title in the prefix"`))
	index := openAntigravityTestIndex(t)
	check := func(wantTitle, wantParent, wantProject, wantAt string) {
		t.Helper()
		if _, err := Scan(ctx, index, home); err != nil {
			t.Fatal(err)
		}
		var title, parent, project, at string
		err := index.QueryRow("SELECT ai_title,parent_id,project,last_at FROM session_metadata WHERE session_id='corrected'").Scan(&title, &parent, &project, &at)
		if err != nil || title != wantTitle || parent != wantParent || project != wantProject || at != wantAt {
			t.Fatalf("metadata = (%q, %q, %q, %q), want (%q, %q, %q, %q), err = %v",
				title, parent, project, at, wantTitle, wantParent, wantProject, wantAt, err)
		}
	}
	check("Original", "former-parent", "/synthetic/project", later)
	if _, err := summary.Exec("UPDATE conversation_summaries SET title='Corrected title',parent_conversation_id=NULL,workspace_uris=NULL,project_id=NULL"); err != nil {
		t.Fatal(err)
	}
	fixture.Append(t, path, fixture.Planner(2, 1, `,"text":"Suffix proves neither title"`))
	check("Corrected title", "", "", later)
	// A withdrawn summary time must leave just the time supported by the log.
	if _, err := summary.Exec("UPDATE conversation_summaries SET last_modified_time=NULL,last_user_input_time=NULL"); err != nil {
		t.Fatal(err)
	}
	check("Corrected title", "", "", fixture.At)
}

func TestAntigravitySessionCursorFollowsPhysicalOwner(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	summary := fixture.Summary(t, roots[0], false)
	fixture.Row(t, summary, "owner", "", "")
	first := fixture.Planner(0, 1, `,"text":"Same visible prefix"`)
	path := fixture.Log(t, roots[0], "owner", platform.AntigravityPrimaryLog, first)
	index := openAntigravityTestIndex(t)
	if _, err := index.Exec(`CREATE TABLE rebuild_audit(session_id TEXT);
		CREATE TRIGGER record_rebuild AFTER DELETE ON session_metadata
		BEGIN INSERT INTO rebuild_audit VALUES(old.session_id); END`); err != nil {
		t.Fatal(err)
	}
	check := func(wantRebuilds int) {
		t.Helper()
		if _, err := Scan(t.Context(), index, home); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := index.QueryRow("SELECT count(*) FROM rebuild_audit WHERE session_id='owner'").Scan(&count); err != nil || count != wantRebuilds {
			t.Fatalf("rebuilds = %d, want %d, err = %v", count, wantRebuilds, err)
		}
	}
	check(0)
	// Rotation preserves the parsed prefix but changes the inode at this path.
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, roots[0], "owner", platform.AntigravityPrimaryLog, first+fixture.Planner(1, 1, `,"text":"Rotated log"`))
	check(1)
	// The same inode and prefix are insufficient when the preferred root changes.
	newPath := fixture.Log(t, roots[1], "owner", platform.AntigravityPrimaryLog, "")
	if err := os.Rename(path, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := summary.Exec("UPDATE conversation_summaries SET app_data_dir=?", roots[1]); err != nil {
		t.Fatal(err)
	}
	fixture.Append(t, newPath, fixture.Planner(2, 1, `,"text":"Changed owner"`))
	check(2)
}

func openAntigravityTestIndex(t *testing.T) *sql.DB {
	t.Helper()
	index, err := store.OpenSessions(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return index.DB
}

func TestAntigravityIndexRechecksLogAbsenceAtPublicationAndRebuild(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[0], false), "handoff", "", "")
	data := fixture.Planner(1, 12, `,"text":"VerifiedDocument"`)
	log := fixture.Log(t, roots[0], "handoff", platform.AntigravityPrimaryLog, data)
	index := openAntigravityTestIndex(t)
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	sources, err := sessionSources(home, nil)
	if err != nil || len(sources) != 1 {
		t.Fatalf("expected the summary source: %+v, %v", sources, err)
	}
	update, changed, err := prepareSourceUpdate(ctx, index, sources[0], nil)
	if err != nil || !changed || update.state.cursor != 0 {
		t.Fatalf("expected an empty snapshot to be ready for publication: %+v, %v", update, err)
	}
	orphan := fixture.Log(t, roots[2], "handoff", platform.AntigravityFullLog, fixture.Planner(2, 40, ""))
	writer := sessionWriter{ctx: ctx, db: index}
	defer writer.abort()
	prepared := preparedUpdate{src: sources[0], update: update, changed: changed}
	if _, err := writer.write(&prepared, false); !ingest.NeedsRetry(err) {
		t.Fatalf("publication should retry after an IDE fallback appears: %v", err)
	}
	if err := writer.commit(); err != nil {
		t.Fatal(err)
	}
	check := func(cursor int64, documents int) {
		t.Helper()
		state, found, err := loadSource(ctx, index, log)
		if err != nil || !found || state.cursor != cursor {
			t.Errorf("index cursor = %d, want %d (found=%t): %v", state.cursor, cursor, found, err)
		}
		docs, err := Search(ctx, index, "VerifiedDocument")
		if err != nil || len(docs) != documents {
			t.Errorf("verified document matches = %d, want %d: %v", len(docs), documents, err)
		}
	}
	check(int64(len(data)), 1)
	if _, err := Rebuild(ctx, index, home); !ingest.NeedsRetry(err) {
		t.Fatalf("rebuild should preserve the verified index and retry: %v", err)
	}
	check(int64(len(data)), 1)
	if err := os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	if _, err := Rebuild(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
}

func TestAntigravityUnchangedLogRepairsCursorContext(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	fixture.Row(t, summary, "legacy", "", "")
	fixture.Row(t, summary, "unaffected", "", "")
	line := fixture.Planner(0, 1, `,"text":"LegacyReplay"`)
	fixture.Log(t, root, "legacy", platform.AntigravityPrimaryLog, line+line)
	fixture.Log(t, root, "unaffected", platform.AntigravityPrimaryLog, fixture.Planner(0, 1, `,"text":"Other source"`))
	index := openAntigravityTestIndex(t)
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Exec(`CREATE TRIGGER preserve_neighbor BEFORE DELETE ON session_metadata
		WHEN old.session_id='unaffected' BEGIN SELECT RAISE(ABORT, 'rebuilt unrelated source'); END`); err != nil {
		t.Fatal(err)
	}
	observed, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, encoded := range []string{"{}", "", "malformed", `{"antigravity_max_step":-2}`, `{"antigravity_max_step":0}`} {
		if _, err := index.Exec("UPDATE session_sources SET parser_context=? WHERE source_path=(SELECT source_path FROM session_metadata WHERE session_id='legacy')", encoded); err != nil {
			t.Fatal(err)
		}
		// Model the extra visible row from the old incremental publisher.
		if _, err := index.Exec("INSERT INTO session_documents SELECT * FROM session_documents WHERE session_id='legacy'"); err != nil {
			t.Fatal(err)
		}
		unchanged, err := PreparedSourcesUnchanged(ctx, index, home, observed)
		if err != nil || unchanged {
			t.Fatalf("cursor %q accepted by inventory: unchanged=%t err=%v", encoded, unchanged, err)
		}
		if _, err := Scan(ctx, index, home); err != nil {
			t.Fatal(err)
		}
		hits, err := Search(ctx, index, "LegacyReplay")
		if err != nil || len(hits) != 1 {
			t.Fatalf("cursor %q after repair: hits=%+v err=%v", encoded, hits, err)
		}
		if unchanged, err = PreparedSourcesUnchanged(ctx, index, home, observed); err != nil || !unchanged {
			t.Fatalf("repaired cursor %q: unchanged=%t err=%v", encoded, unchanged, err)
		}
	}
}

func TestAntigravityPrefixFallbackResetsMaxStep(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "reset", "", "")
	path := fixture.Log(t, root, "reset", platform.AntigravityPrimaryLog, fixture.Planner(100, 1, `,"text":"BeforeRewrite"`))
	index := openAntigravityTestIndex(t)
	scan := func(wantPublished int) {
		t.Helper()
		got, err := Scan(ctx, index, home)
		if err != nil || got.Documents != wantPublished {
			t.Fatalf("scan = %+v, err = %v, want %d published", got, err, wantPublished)
		}
	}
	scan(1)
	// Rewrite in place and grow so the old cursor is in bounds but its prefix differs.
	line := fixture.Planner(1, 1, `,"text":"AfterRewrite this source has a new prefix"`)
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	scan(1)
	if hits, err := Search(ctx, index, "BeforeRewrite"); err != nil || len(hits) != 0 {
		t.Fatalf("obsolete prefix hits = %+v, err = %v", hits, err)
	}
	requireAntigravityAppendOnly(t, index)
	fixture.Append(t, path, fixture.Planner(2, 1, `,"text":"AfterRewrite second"`))
	scan(1)
	if hits, err := Search(ctx, index, "AfterRewrite"); err != nil || len(hits) != 2 {
		t.Fatalf("replacement hits = %+v, err = %v", hits, err)
	}
}

func TestAntigravityKnownEmptyCursorSkipsUnchangedLog(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "empty", "", "")
	path := fixture.Log(t, root, "empty", platform.AntigravityPrimaryLog, "{\"type\":\"CHECKPOINT\",\"step_index\":8}\n")
	index := openAntigravityTestIndex(t)
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	if scan, err := Scan(ctx, index, home); err != nil || scan.Skipped != 1 {
		t.Fatalf("unchanged scan = %+v, err = %v", scan, err)
	}
	requireAntigravityAppendOnly(t, index)
	fixture.Append(t, path, fixture.Planner(0, 1, `,"text":"FirstVisible"`))
	if scan, err := Scan(ctx, index, home); err != nil || scan.Documents != 1 {
		t.Fatalf("first visible step scan = %+v, err = %v", scan, err)
	}
}

func TestAntigravitySessionRetriesGenerationSnapshot(t *testing.T) {
	home := t.TempDir()
	ctx := t.Context()
	root := fixture.Roots(t, home)[0]
	const id = "transient-generation"
	const model = "claude-opus-4-6-thinking"
	fixture.Row(t, fixture.Summary(t, root, false), id, "", "")
	path := fixture.Log(t, root, id, platform.AntigravityPrimaryLog,
		`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":"2026-11-20T08:00:00Z","text":"Stable assistant reply"}`+"\n")
	journal := fixture.Conversation(t, root, id, fixture.Generation(1, model, 11, 7, 3)) + "-journal"
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	index := openAntigravityTestIndex(t)
	check := func(want string) {
		t.Helper()
		var got string
		if err := index.QueryRow("SELECT model FROM session_metadata WHERE session_id=?", id).Scan(&got); err != nil || got != want {
			t.Fatalf("session model = %q with %v, want %q", got, err, want)
		}
		hits, err := Search(ctx, index, "Stable assistant reply")
		if err != nil || len(hits) != 1 {
			t.Fatalf("session search returned %d hits with %v, want one", len(hits), err)
		}
	}
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index, home); err != nil {
		t.Fatal(err)
	}
	check(model)
	state, found, err := loadSource(ctx, index, path)
	if err != nil || !found {
		t.Fatalf("session checkpoint absent after replay: %v", err)
	}
	var context antigravityParserContext
	if err := json.Unmarshal([]byte(state.parserContext), &context); err != nil || context.CursorKey == "" {
		t.Fatalf("session replay left an unusable checkpoint: %v", err)
	}
}

func TestAntigravityRound10ReplicaCorrectionReplaysSession(t *testing.T) {
	home := t.TempDir()
	const id = "replica-replays-session"
	const model = "claude-opus-4-6-thinking"
	roots := fixture.Roots(t, home)
	for _, root := range roots[:2] {
		fixture.Row(t, fixture.Summary(t, root, false), id, "", "")
	}
	line := `{"type":"PLANNER_RESPONSE","step_index":1,"created_at":"2026-11-20T08:00:00Z","input_tokens":11,"cache_read_tokens":7,"output_tokens":3,"text":"Stable assistant reply"}` + "\n"
	fixture.Log(t, roots[0], id, platform.AntigravityPrimaryLog, line)
	fixture.Log(t, roots[1], id, platform.AntigravityPrimaryLog, fixture.Planner(1, 11, ""))
	fixture.Conversation(t, roots[0], id, fixture.Generation(1, model, 11, 7, 3))
	index := openAntigravityTestIndex(t)
	scan := func(want string) {
		t.Helper()
		if _, err := Scan(t.Context(), index, home); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := index.QueryRow("SELECT model FROM session_metadata WHERE session_id=?", id).Scan(&got); err != nil || got != want {
			t.Fatalf("session model = %q, want %q: %v", got, want, err)
		}
	}
	scan("")
	fixture.Log(t, roots[1], id, platform.AntigravityPrimaryLog, line)
	scan(model)
}

func TestAntigravityRound10PersistentSnapshotSession(t *testing.T) {
	home := t.TempDir()
	const id = "snapshot-replays-session"
	const model = "claude-opus-4-6-thinking"
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[0], false), id, "", "")
	line := `{"type":"PLANNER_RESPONSE","step_index":1,"created_at":"2026-11-20T08:00:00Z","model":"gemini-explicit","input_tokens":11,"cache_read_tokens":7,"output_tokens":3}` + "\n" +
		`{"type":"PLANNER_RESPONSE","step_index":2,"created_at":"2026-11-20T08:00:01Z","text":"Stable assistant reply"}` + "\n"
	path := fixture.Log(t, roots[0], id, platform.AntigravityPrimaryLog, line)
	journal := fixture.Conversation(t, roots[0], id, fixture.Generation(2, model, 11, 7, 3)) + "-journal"
	index := openAntigravityTestIndex(t)
	scan := func(wantModel string, wantSources int) {
		t.Helper()
		result, err := Scan(t.Context(), index, home)
		if err != nil || result.Sources != wantSources {
			t.Fatalf("processed %d sources, want %d: %v", result.Sources, wantSources, err)
		}
		var got string
		if err := index.QueryRow("SELECT model FROM session_metadata WHERE session_id=?", id).Scan(&got); err != nil || got != wantModel {
			t.Fatalf("session model = %q, want %q: %v", got, wantModel, err)
		}
	}
	scan(model, 1)
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// A newly admitted replica forces a replay with the same primary prefix.
	fixture.Row(t, fixture.Summary(t, roots[1], false), id, "", "")
	fixture.Log(t, roots[1], id, platform.AntigravityPrimaryLog, line)
	scan(model, 1)
	scan(model, 0)
	state, found, err := loadSource(t.Context(), index, path)
	if err != nil || !found || state.cursor != int64(len(line)) {
		t.Fatalf("checkpoint missing under an unchanged blocker: %+v, %v", state, err)
	}
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	scan(model, 1)
	scan(model, 0)
}
