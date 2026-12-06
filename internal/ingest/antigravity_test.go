package ingest

import (
	"database/sql"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func nativeSources(t *testing.T, home string) []Source {
	t.Helper()
	sources, err := Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

func TestAntigravitySummaryHandoffUsesCapturedAbsence(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	summary := fixture.Summary(t, roots[1], false)
	fixture.Row(t, summary, "handoff", "", "")
	orphan := fixture.Log(t, roots[1], "handoff", platform.AntigravityPrimaryLog, fixture.Planner(1, 12, ""))
	verified := nativeSources(t, home)[0]
	fixture.Row(t, fixture.Summary(t, roots[0], false), "handoff", "", "")
	if _, err := summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	observed := nativeSources(t, home)[0]
	if !observed.Native.SummaryOnly() {
		t.Fatalf("an orphan log entered the new inventory: %+v", observed)
	}
	consume := func(AntigravityRecord) { t.Fatal("decoded an orphan log") }
	if capture, err := ReadAntigravity(t.Context(), observed, AntigravityCheckpoint{}, consume); err != nil || capture.Cursor != 0 {
		t.Fatalf("a first summary cannot be projected: %+v, %v", capture, err)
	}
	if err := os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	checkpoint := AntigravityCheckpoint{Identity: verified.Identity}
	if _, err := ReadAntigravity(t.Context(), observed, checkpoint, consume); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("superseded observation accepted deletion: %v", err)
	}
	retry := nativeSources(t, home)[0]
	if capture, err := ReadAntigravity(t.Context(), retry, checkpoint, consume); err != nil || capture.Cursor != 0 {
		t.Fatalf("current deletion proof failed: %+v, %v", capture, err)
	}
}

func TestAntigravityCommittedWALAndMissingSidecar(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	db := fixture.Summary(t, roots[0], true)
	fixture.Row(t, db, "wal-conversation", "", "")
	fixture.Log(t, roots[0], "wal-conversation", platform.AntigravityPrimaryLog, fixture.Planner(5, 4, ""))
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO conversation_summaries(conversation_id) VALUES('uncommitted')"); err != nil {
		t.Fatal(err)
	}
	sources := nativeSources(t, home)
	if len(sources) != 1 || sources[0].Native == nil || sources[0].Native.Summary.ID != "wal-conversation" {
		t.Fatalf("committed WAL discovery failed: %+v", sources)
	}
	fixture.Row(t, fixture.Summary(t, roots[1], false), "wal-conversation", "", "")
	fixture.Log(t, roots[1], "wal-conversation", platform.AntigravityPrimaryLog, fixture.Planner(6, 9, ""))
	shm := filepath.Join(roots[0], platform.AntigravitySummaryDB+"-shm")
	if err := os.Rename(shm, shm+".fixture"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(shm+".fixture", shm)
	sources = nativeSources(t, home)
	logicalPath := platform.AntigravityLogPath(roots[0], "wal-conversation", platform.AntigravityPrimaryLog)
	if len(sources) != 2 || sources[0].Path != roots[0] || sources[1].Path != logicalPath {
		t.Fatalf("missing summary did not report both root and conversation: %+v", sources)
	}
	if sources[0].ReadError == nil || sources[1].ReadError == nil || sources[1].Native != nil {
		t.Fatalf("missing sidecar was not declined: %+v", sources)
	}
	if _, err := os.Stat(shm); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scanner created a native sidecar: %v", err)
	}
}

func TestAntigravityPrimaryFallbackRequiresConfirmedAbsence(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[0], false), "fallback", "", "")
	full := fixture.Log(t, roots[0], "fallback", platform.AntigravityFullLog, fixture.Planner(1, 4, ""))
	primary := fixture.Log(t, roots[0], "fallback", platform.AntigravityPrimaryLog, fixture.Planner(1, 7, ""))
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(full, primary); err != nil {
		t.Fatal(err)
	}
	if sources := nativeSources(t, home); len(sources) != 1 || !errors.Is(sources[0].ReadError, platform.ErrAntigravityPath) || sources[0].Native != nil {
		t.Fatalf("fallback hid an unreadable primary: %+v", sources)
	}
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	if sources := nativeSources(t, home); len(sources) != 1 || sources[0].Native == nil || sources[0].Native.log != full {
		t.Fatalf("recognized fallback was skipped after confirmed absence: %+v", sources)
	}
}

func TestAntigravityTranscriptPrecedenceAndCursor(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	for _, root := range roots {
		fixture.Row(t, fixture.Summary(t, root, false), "shared", "", "")
	}
	fixture.Log(t, roots[0], "shared", platform.AntigravityFullLog, fixture.Planner(1, 99, ""))
	ide := fixture.Log(t, roots[2], "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 2, ""))
	app := fixture.Log(t, roots[1], "shared", platform.AntigravityPrimaryLog, fixture.Planner(1, 3, ""))
	selected := func() Source {
		t.Helper()
		sources := nativeSources(t, home)
		if len(sources) != 1 || sources[0].Native == nil {
			t.Fatalf("unexpected inventory: %+v", sources)
		}
		return sources[0]
	}
	if src := selected(); src.Native.log != app {
		t.Fatalf("preferred %q over %q", src.Native.log, app)
	} else if capture, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, func(AntigravityRecord) {}); err != nil || !capture.Conflict {
		t.Fatalf("competing native values not reported: %+v, %v", capture, err)
	}
	if err := os.Remove(app); err != nil {
		t.Fatal(err)
	}
	src := selected()
	if src.Native.log != ide {
		t.Fatalf("wanted IDE primary, found %q", src.Native.log)
	}
	capture, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, func(AntigravityRecord) {
		fixture.Append(t, ide, strings.TrimSuffix(fixture.Planner(2, 4, ""), "\n"))
	})
	if !errors.Is(err, ErrSourceChanged) || capture.Cursor != 0 {
		t.Fatalf("advanced a changing source: %+v, %v", capture, err)
	}
	src = selected()
	capture, err = ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, func(AntigravityRecord) {})
	if err != nil || capture.Cursor == src.Size {
		t.Fatalf("consumed an incomplete line: %+v, %v", capture, err)
	}
	fixture.Append(t, ide, "\n")
	var steps []int64
	checkpoint := AntigravityCheckpoint{Identity: src.Identity, Cursor: capture.Cursor, Prefix: capture.Prefix}
	next, err := ReadAntigravity(t.Context(), selected(), checkpoint, func(record AntigravityRecord) {
		steps = append(steps, *record.Step)
	})
	if err != nil || !next.Append || len(steps) != 1 || steps[0] != 2 {
		t.Fatalf("append decoded %v with %+v, %v", steps, next, err)
	}
	if err := os.Remove(ide); err != nil {
		t.Fatal(err)
	}
	if src = selected(); !src.Native.fallback {
		t.Fatal("CLI fallback did not take over")
	}
	fixture.Log(t, roots[0], "shared", platform.AntigravityFullLog, "{\"unrecognized\":true}\n")
	if sources := nativeSources(t, home); len(sources) != 1 || !errors.Is(sources[0].ReadError, errAntigravityTranscript) {
		t.Fatalf("unrecognized fallback was accepted: %+v", sources)
	}
	fixture.Log(t, roots[1], "shared", platform.AntigravityFullLog, fixture.Planner(3, 8, ""))
	if src = selected(); src.Native.log != platform.AntigravityLogPath(roots[1], "shared", platform.AntigravityFullLog) {
		t.Fatalf("invalid CLI fallback hid recognizable App fallback: %s", src.Native.log)
	}
}

func TestAntigravityNativeTokenAndTimeValidation(t *testing.T) {
	valid := antigravityRecord([]byte(fixture.Planner(9, 12, "")), 0)
	if valid.LogicalInput == nil || *valid.LogicalInput != 19 || valid.At != fixture.At || valid.Model != "gemini-4-carbon-high" {
		t.Fatalf("valid native step: %+v", valid)
	}
	overflow := antigravityRecord([]byte(fixture.Planner(9, math.MaxInt, "")), 0)
	if overflow.Input != nil || overflow.CacheRead != nil || overflow.LogicalInput != nil || overflow.Output == nil {
		t.Fatalf("overflow was admitted: %+v", overflow)
	}
	malformed := strings.Replace(fixture.Planner(3, 1, ""), fixture.At, "not-a-time", 1)
	malformed = strings.Replace(malformed, "\"input_tokens\":1", "\"input_tokens\":1.5", 1)
	unknown := antigravityRecord([]byte(malformed), 0)
	if unknown.At != "" || unknown.Input != nil || unknown.CacheRead == nil {
		t.Fatalf("invalid quantities were coerced: %+v", unknown)
	}
}

func TestAntigravitySummaryOwnsProjectAndSourceGeneration(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	summary := fixture.Summary(t, roots[0], false)
	fixture.Row(t, summary, "redirected", roots[2], "Sample title")
	fixture.Row(t, summary, "parent", "", "")
	fixture.Log(t, roots[2], "redirected", platform.AntigravityPrimaryLog, fixture.Planner(1, 8, ""))
	if _, err := summary.Exec(`UPDATE conversation_summaries SET
		parent_conversation_id='parent', nesting_depth=1, agent_name='fixture-child',
		workspace_uris='["file://user@localhost/private","file://other.invalid/private","file:///private?q=1","file:///private#fragment"]'
		WHERE conversation_id='redirected'`); err != nil {
		t.Fatal(err)
	}
	var chosen Source
	for _, source := range nativeSources(t, home) {
		if source.Native != nil && source.Native.Summary.ID == "redirected" {
			chosen = source
		}
	}
	if chosen.Native == nil || chosen.Native.Summary.Project != "/synthetic/project" ||
		chosen.Native.Summary.ParentID != "parent" || chosen.Native.Summary.NestingDepth == nil ||
		*chosen.Native.Summary.NestingDepth != 1 || !strings.HasPrefix(chosen.Native.log, roots[2]+"/") {
		t.Fatalf("unexpected summary projection: %+v", chosen.Native)
	}
	capture, err := ReadAntigravity(t.Context(), chosen, AntigravityCheckpoint{}, func(AntigravityRecord) {
		if _, err := summary.Exec("UPDATE conversation_summaries SET title='Changed during read'"); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, ErrSourceChanged) || capture.Cursor != 0 {
		t.Fatalf("advanced through a changed summary: %+v %v", capture, err)
	}
	for _, dir := range []string{t.TempDir(), "./antigravity-cli", "../antigravity-cli", "nested/antigravity-cli"} {
		if _, err = summary.Exec("UPDATE conversation_summaries SET app_data_dir=? WHERE conversation_id='redirected'", dir); err != nil {
			t.Fatal(err)
		}
		if sources := nativeSources(t, home); len(sources) != 1 || !errors.Is(sources[0].ReadError, errAntigravitySummary) {
			t.Fatalf("unadmitted app data directory %q: %+v", dir, sources)
		}
	}
}

func TestAntigravityDeletionProofRecheckedAfterStagedWrite(t *testing.T) {
	for _, change := range []string{"returned log", "returned summary", "still absent"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			roots := fixture.Roots(t, home)
			summary := fixture.Summary(t, roots[1], true)
			path := platform.AntigravityLogPath(roots[0], "deleted", platform.AntigravityPrimaryLog)
			proof := CaptureAntigravityDeletion(home)
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec("CREATE TABLE checkpoint(cursor INTEGER); INSERT INTO checkpoint VALUES(192)"); err != nil {
				t.Fatal(err)
			}
			staged := false
			gone, err := proof.Commit(ctx, db, path, func(tx *sql.Tx) error {
				if _, err := tx.Exec("DELETE FROM checkpoint"); err != nil {
					return err
				}
				staged = true
				switch change {
				case "returned log":
					fixture.Log(t, roots[2], "deleted", platform.AntigravityFullLog, "unadmitted")
				case "returned summary":
					fixture.Row(t, summary, "deleted", "", "")
				}
				return nil
			})
			if err != nil || !staged || gone != (change == "still absent") {
				t.Fatalf("staged=%v gone=%v err=%v", staged, gone, err)
			}
			var cursor int
			if err = db.QueryRow("SELECT coalesce(max(cursor),-1) FROM checkpoint").Scan(&cursor); err != nil || (gone && cursor != -1) || (!gone && cursor != 192) {
				t.Fatalf("cursor=%d, gone=%v: %v", cursor, gone, err)
			}
		})
	}
}

func TestAntigravityTornRecordKeepsCompleteRecords(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[0], false), "torn", "", "")
	// The fragment is the tail of a record whose head was lost.
	fragment := `tion":"\"Read file\""}}]}` + "\n"
	path := fixture.Log(t, roots[0], "torn", platform.AntigravityPrimaryLog,
		fixture.Planner(1, 12, "")+fragment+fixture.Planner(3, 8, ""))
	var steps []int64
	collect := func(record AntigravityRecord) { steps = append(steps, *record.Step) }
	src := nativeSources(t, home)[0]
	capture, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, collect)
	if err != nil || capture.Cursor != src.Size || capture.Torn != 1 || len(steps) != 2 || steps[0] != 1 || steps[1] != 3 {
		t.Fatalf("steps = %v, capture = %+v, err = %v", steps, capture, err)
	}
	// A torn line appended later does not discard the stored prefix.
	fixture.Append(t, path, fragment+fixture.Planner(5, 4, ""))
	steps = nil
	checkpoint := AntigravityCheckpoint{Identity: src.Identity, Cursor: capture.Cursor, Prefix: capture.Prefix}
	next, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], checkpoint, collect)
	if err != nil || !next.Append || len(steps) != 1 || steps[0] != 5 {
		t.Fatalf("append steps = %v, capture = %+v, err = %v", steps, next, err)
	}

	// The outcome of an append that holds only a torn line follows the stored prefix.
	fixture.Append(t, path, fragment)
	checkpoint = AntigravityCheckpoint{Identity: src.Identity, Cursor: next.Cursor, Prefix: next.Prefix}
	steps = nil
	if last, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], checkpoint, collect); err != nil || !last.Append || last.Torn != 1 || len(steps) != 0 {
		t.Fatalf("torn-only append: steps = %v, capture = %+v, err = %v", steps, last, err)
	}

	fixture.Row(t, fixture.Summary(t, roots[2], false), "headless", "", "")
	fixture.Log(t, roots[2], "headless", platform.AntigravityPrimaryLog, fragment+fixture.Planner(2, 6, ""))
	fixture.Row(t, fixture.Summary(t, roots[1], false), "noise", "", "")
	fixture.Log(t, roots[1], "noise", platform.AntigravityPrimaryLog, fragment+"{\"type\":\"UNKNOWN\"}\n")
	checked := 0
	for _, source := range nativeSources(t, home) {
		if source.Native == nil {
			continue
		}
		steps = nil
		_, err := ReadAntigravity(t.Context(), source, AntigravityCheckpoint{}, collect)
		switch source.Native.Summary.ID {
		case "headless":
			if err != nil || len(steps) != 1 || steps[0] != 2 {
				t.Fatalf("a torn first line hid the record after it: %v, %v", steps, err)
			}
		case "noise":
			if !errors.Is(err, errAntigravityTranscript) {
				t.Fatalf("a file with no recognized record was accepted: %v", err)
			}
		default:
			continue
		}
		checked++
	}
	if checked != 2 {
		t.Fatalf("checked %d of the headless and noise sources", checked)
	}
}

func TestAntigravityTornLineCannotReplacePublishedContent(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "kept", "", "")
	fragment := `tion":"\"Read file\""}}]}` + "\n"
	published := fixture.Planner(1, 12, "")
	fixture.Log(t, root, "kept", platform.AntigravityPrimaryLog, published)
	var steps []int64
	collect := func(record AntigravityRecord) { steps = append(steps, *record.Step) }
	src := nativeSources(t, home)[0]
	first, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, collect)
	if err != nil {
		t.Fatal(err)
	}
	// A full replay clears the cursor and keeps the proof of what was published.
	replay := AntigravityCheckpoint{Identity: src.Identity, CommittedCursor: first.Cursor, CommittedPrefix: first.Prefix}

	fixture.Log(t, root, "kept", platform.AntigravityPrimaryLog, fragment+fixture.Planner(9, 4, ""))
	if _, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], replay, collect); !errors.Is(err, errAntigravityTranscript) {
		t.Fatalf("a rewritten log with a torn line replaced published content: %v", err)
	}

	// A file shorter than the published content never extends it.
	fixture.Log(t, root, "kept", platform.AntigravityPrimaryLog, "x\n"+`{"type":"CHECKPOINT"}`+"\n")
	if _, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], replay, func(AntigravityRecord) {}); !errors.Is(err, errAntigravityTranscript) {
		t.Fatalf("a shorter rewritten log with a torn line was accepted: %v", err)
	}

	fixture.Log(t, root, "kept", platform.AntigravityPrimaryLog, published+fragment+fixture.Planner(3, 8, ""))
	steps = nil
	if _, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], replay, collect); err != nil || len(steps) != 2 || steps[1] != 3 {
		t.Fatalf("a replay that extends published content was rejected: %v, %v", steps, err)
	}
}

func TestAntigravityTornLineInANewlySelectedLogIsSkipped(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "moved", "", "")
	fixture.Log(t, root, "moved", platform.AntigravityFullLog, fixture.Planner(1, 12, ""))
	var steps []int64
	collect := func(record AntigravityRecord) {
		if record.Step != nil {
			steps = append(steps, *record.Step)
		}
	}
	src := nativeSources(t, home)[0]
	first, err := ReadAntigravity(t.Context(), src, AntigravityCheckpoint{}, collect)
	if err != nil || !src.Native.fallback {
		t.Fatalf("fallback read: %+v, %v", src.Native, err)
	}
	stored := AntigravityCheckpoint{Identity: src.Identity, CommittedCursor: first.Cursor, CommittedPrefix: first.Prefix}
	// The main log appears later. The stored proof describes the fallback file.
	fixture.Log(t, root, "moved", platform.AntigravityPrimaryLog,
		`{"type":"CHECKPOINT"}`+"\n"+fixture.Planner(1, 12, "")+`tion":"\"Read file\""}}]}`+"\n"+fixture.Planner(3, 8, ""))
	steps = nil
	capture, err := ReadAntigravity(t.Context(), nativeSources(t, home)[0], stored, collect)
	if err != nil || capture.Torn != 1 || len(steps) != 2 {
		t.Fatalf("a torn line in the newly selected log made it unreadable: %v, %+v, %v", steps, capture, err)
	}
}
