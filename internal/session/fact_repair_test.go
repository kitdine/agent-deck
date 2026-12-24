package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func repairLimits(t *testing.T, visit int64, record int, pass time.Duration) {
	t.Helper()
	oldVisit, oldRecord, oldPass := repairVisitBytes, repairRecordBytes, repairTimeLimit
	repairVisitBytes, repairRecordBytes, repairTimeLimit = visit, record, pass
	t.Cleanup(func() { repairVisitBytes, repairRecordBytes, repairTimeLimit = oldVisit, oldRecord, oldPass })
}

func repairPass(t *testing.T, db *store.Store) FactRepairs {
	t.Helper()
	repairs, err := PlanFactRepairs(context.Background(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyFactRepairs(context.Background(), db.DB, &repairs); err != nil {
		t.Fatal(err)
	}
	return repairs
}

func rowFacts(t *testing.T, db *store.Store, id string) (firstAt string, facts RecordFacts, cursors int64) {
	t.Helper()
	if err := db.DB.QueryRow(`SELECT first_at,record_facts,(SELECT sum(cursor) FROM session_sources) FROM session_metadata WHERE session_id=?`, id).Scan(&firstAt, &facts, &cursors); err != nil {
		t.Fatal(err)
	}
	return firstAt, facts, cursors
}

func age(t *testing.T, db *store.Store) {
	t.Helper()
	if _, err := db.DB.Exec(`UPDATE session_metadata SET first_at='',record_facts=0`); err != nil {
		t.Fatal(err)
	}
}

func untimed(size int) string {
	return `{"type":"x","sessionId":"s","pad":"` + strings.Repeat("x", size) + `"}`
}

const timedRecord = `{"type":"user","sessionId":"s","cwd":"/w/a","timestamp":"2026-11-20T08:00:00Z","message":{"content":"hi"}}`

func claudeSource(home string) string {
	return filepath.Join(home, ".claude", "projects", "-w-a", "s.jsonl")
}

// A start time far into a source is found by later visits, in one pass while
// it lasts and over several when it does not, without any change to the source.
func TestOldRowIsReadToItsStartTime(t *testing.T) {
	for _, pass := range []time.Duration{time.Minute, -1} {
		repairLimits(t, 2<<20, 8<<20, pass)
		ctx, home := context.Background(), t.TempDir()
		lines := []string{}
		for range 5 {
			lines = append(lines, untimed(1<<20))
		}
		writeProjectSource(t, claudeSource(home), append(lines, timedRecord)...)
		db := openProjectIndex(t)
		if _, err := Scan(ctx, db.DB, home); err != nil {
			t.Fatal(err)
		}
		age(t, db)
		_, _, cursors := rowFacts(t, db, "s")
		passes := 0
		var previous int64
		for pending := true; pending; passes++ {
			pending = repairPass(t, db).Pending
			if pending {
				var offset int64
				if err := db.DB.QueryRow("SELECT offset FROM session_fact_progress").Scan(&offset); err != nil || offset <= previous {
					t.Fatalf("no progress: offset %d after %d, %v", offset, previous, err)
				}
				previous = offset
			}
			if _, facts, _ := rowFacts(t, db, "s"); pending == (facts&FactsComplete != 0) {
				t.Fatalf("pending %t with facts %b", pending, facts)
			}
		}
		firstAt, facts, after := rowFacts(t, db, "s")
		if firstAt != "2026-11-20T08:00:00Z" || facts&FactPrompt == 0 || after != cursors {
			t.Fatalf("%q %b, cursors %d -> %d", firstAt, facts, cursors, after)
		}
		if (passes > 1) != (pass < 0) {
			t.Fatalf("%d passes", passes)
		}
		var left int
		if err := db.DB.QueryRow(`SELECT count(*) FROM session_fact_progress`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("%d progress rows %v", left, err)
		}
		if repairs := repairPass(t, db); !repairs.Empty() || repairs.Pending {
			t.Fatal("a finished row was read again")
		}
	}
}

// A record too long to hold is passed over, across visits too, and keeps a
// session with nothing else from being local commands alone.
func TestOldRowPassesOverAnOversizedRecord(t *testing.T) {
	repairLimits(t, 64<<10, 96<<10, -1)
	ctx, home := context.Background(), t.TempDir()
	// What follows the part read at first is not a record of its own.
	hidden := strings.Repeat("x", 128<<10) + strings.Replace(timedRecord, "2026-11-20", "2026-01-01", 1)
	writeProjectSource(t, claudeSource(home), hidden, `{"type":"system","subtype":"local_command","sessionId":"s"}`, untimed(1<<20), strings.Replace(timedRecord, `"user"`, `"x"`, 1))
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	for at := 0; repairPass(t, db).Pending; at++ {
		if at > 40 {
			t.Fatal("no progress")
		}
	}
	firstAt, facts, _ := rowFacts(t, db, "s")
	if firstAt != "2026-11-20T08:00:00Z" || facts&(FactsComplete|FactLocalCommand|FactPrompt) != FactsComplete|FactLocalCommand|FactPrompt {
		t.Fatalf("%q %b", firstAt, facts)
	}
}

// A Claude session without a response may still hold a prompt far into it.
func TestOldRowWithoutAResponseIsReadToItsEnd(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	command := `{"type":"system","subtype":"local_command","sessionId":"s","entrypoint":"sdk-cli","cwd":"/","timestamp":"2026-11-20T07:00:00Z","pad":"` + strings.Repeat("x", 1000) + `"}`
	lines := []string{}
	for range 200 {
		lines = append(lines, command)
	}
	writeProjectSource(t, claudeSource(home), append(lines, timedRecord)...)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	repairPass(t, db)
	if _, facts, _ := rowFacts(t, db, "s"); facts&(FactsComplete|FactPrompt) != FactsComplete|FactPrompt || facts.BackgroundCommands("/") {
		t.Fatalf("%b", facts)
	}
}

// The unfinished read of a source that is written again starts over, and one
// the index does not describe is left to the scan.
func TestOldRowIsNotMixedWithAnotherGeneration(t *testing.T) {
	repairLimits(t, 64<<10, 8<<20, -1)
	ctx, home := context.Background(), t.TempDir()
	path := claudeSource(home)
	writeProjectSource(t, path, strings.Replace(timedRecord, "2026-11-20", "2026-11-19", 1), untimed(200<<10), timedRecord)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE session_metadata SET first_at='',record_facts=0`); err != nil {
		t.Fatal(err)
	}
	if !repairPass(t, db).Pending {
		t.Fatal("read in one visit")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeProjectSource(t, path, untimed(200<<10), timedRecord)
	if repairPass(t, db).Pending {
		t.Fatal("a source the scan has not seen is pending")
	}
	if firstAt, facts, _ := rowFacts(t, db, "s"); firstAt != "" || facts&FactsComplete != 0 {
		t.Fatalf("%q %b", firstAt, facts)
	}
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if firstAt, facts, _ := rowFacts(t, db, "s"); firstAt != "2026-11-20T08:00:00Z" || facts&FactsComplete == 0 {
		t.Fatalf("%q %b", firstAt, facts)
	}
}

// A source that cannot be decoded is tried a bounded number of times until it
// changes. Each retry keeps the watch checkpoint pending until the cap.
func TestUndecodableSourceIsTriedAgainOnlyWhenItChanges(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "2026", "11", "05", "rollout-s.jsonl")
	writeProjectSource(t, path, `{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s","cwd":"/w/a"}}`)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write := func(content []byte) {
		t.Helper()
		compressed := path + ".zst"
		if err := os.WriteFile(compressed, content, 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(compressed)
		if err != nil {
			t.Fatal(err)
		}
		source := ingest.ObserveSource("codex", compressed, 0, info)
		if _, err := db.DB.Exec("UPDATE session_sources SET identity=?,size=?,modified_at=?,changed_at=?", source.Identity, source.Size, source.ModifiedAt, source.ChangedAt); err != nil {
			t.Fatal(err)
		}
	}
	write([]byte("not a frame"))
	failures := func() (value int) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT failures FROM session_fact_progress`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	for attempt := 1; attempt <= repairAttempts+2; attempt++ {
		if pending := repairPass(t, db).Pending; pending != (attempt < repairAttempts) {
			t.Fatalf("attempt %d: pending=%t", attempt, pending)
		}
	}
	if got := failures(); got != repairAttempts {
		t.Fatalf("%d attempts", got)
	}
	write([]byte("another broken one"))
	repairPass(t, db)
	if got := failures(); got != 1 {
		t.Fatalf("%d attempts after a change", got)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	write(encoder.EncodeAll([]byte(`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s","cwd":"/w/a"}}`+"\n"), nil))
	repairPass(t, db)
	if firstAt, facts, _ := rowFacts(t, db, "s"); firstAt != "2026-11-05T01:00:00Z" || facts&FactsComplete == 0 {
		t.Fatalf("%q %b", firstAt, facts)
	}
}

// Titles and repository paths dropped from a copy are resolved again.
func TestDroppedLocalFactsAreResolvedAgain(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	repository := filepath.Join(home, "src", "app")
	if err := os.MkdirAll(filepath.Join(repository, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeProjectSource(t, claudeSource(home), strings.Replace(timedRecord, "/w/a", repository, 1), `{"type":"custom-title","customTitle":"mine","sessionId":"s"}`)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	read := func() (title, root string, facts RecordFacts) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT custom_title,project_root,record_facts FROM session_metadata`).Scan(&title, &root, &facts); err != nil {
			t.Fatal(err)
		}
		return
	}
	title, root, facts := read()
	if title != "mine" || root != repository {
		t.Fatalf("%q %q", title, root)
	}
	if err := DropLocalFacts(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if title, root, dropped := read(); title != "" || root != "" || dropped&^FactTitlesDropped != facts {
		t.Fatalf("%q %q %b", title, root, dropped)
	}
	repairPass(t, db)
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if title, root, after := read(); title != "mine" || root != repository || after != facts {
		t.Fatalf("%q %q %b want %b", title, root, after, facts)
	}
}

// A path that reaches a guarded folder or another volume under another name
// is grouped by the path alone.
func TestProjectsBehindAliasesAreNotProbed(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plant := func(directory string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(directory, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	guarded, plain := filepath.Join(home, "Downloads", "repo"), filepath.Join(home, "src", "repo")
	plant(guarded)
	plant(plain)
	link := func(target, name string) string {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	file := filepath.Join(home, "file-repo")
	if err := os.MkdirAll(file, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(guarded, ".git"), filepath.Join(file, ".git")); err != nil {
		t.Fatal(err)
	}
	mounts := []string{filepath.Join(home, "Mount")}
	plant(filepath.Join(home, "mount", "repo"))
	directories := projectDirectoryCheck(func() bool { return true }, os.Lstat)
	probe := func(project string) string {
		local, ok := readableProject(home, project, mounts, directories)
		if !ok {
			return ""
		}
		root, err := repositoryRoot(project, local)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	for _, project := range []string{
		guarded, link(guarded, "alias"), filepath.Join(link(filepath.Join(home, "Downloads"), "dl"), "repo"),
		filepath.Join(home, "downloads", "repo"), filepath.Join(home, "DOWNLOAD\u017f", "repo"), file,
		link(plain, "plain-alias"), filepath.Join(home, "mount", "repo"), filepath.Join(link("/Volumes", "vol"), "x"),
		"/volumes/x/repo", "/System/Volumes/Data" + plain, "/.vol/1/2", "/users/someone/documents/repo", home, filepath.Dir(home), "/", "relative", filepath.Join(home, "gone"),
	} {
		if root := probe(project); root != "" {
			t.Errorf("%s was read as %q", project, root)
		}
		if _, ok := readableProject(home, project, mounts, directories); ok && project != file {
			t.Errorf("%s may be read", project)
		}
	}
	for project, want := range map[string]bool{
		"/Users/other/Downloads/repo": true, "/users/other/DOCUMENTS/repo": true, "/Users/other/src/repo": false,
		"/volumes/x": true, "/System/Volumes/Data/Users/other/src": true, "/.vol/1/2": true, "/net/host": true, "/home/x": true, "/homes/x": false,
	} {
		if got := guardedPath("/Users/me", project, nil); got != want {
			t.Errorf("guardedPath(%s) = %t", project, got)
		}
	}
	if root := probe(plain); root != plain {
		t.Fatalf("root = %q", root)
	}
	// macOS's own links at the root are not aliases of anything else.
	if rest, ok := strings.CutPrefix(plain, "/private/var/"); ok {
		if root := probe("/var/" + rest); root != "/var/"+rest {
			t.Fatalf("root = %q", root)
		}
	}
}

func TestOversizedRecordKeepsItsOnlyTimestamp(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"nine MiB", 9 << 20},
		{"resumed record", 192 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "resumed record" {
				repairLimits(t, 64<<10, 32<<10, -1)
			}
			ctx, home := context.Background(), t.TempDir()
			gb := strings.Repeat("x", tc.size)
			line := `{"payload":[{"timestamp":"2000-01-01T00:00:00Z","escape":"\""}],"pad":"` + gb +
				`","type":"user","entrypoint":"sdk-cli","sessionId":"s","cwd":"/w/a","timestamp":"2026-11-20T08:00:00Z","message":{"content":"hi"}}`
			writeProjectSource(t, claudeSource(home), untimed(1), line)
			db := openProjectIndex(t)
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			if at, _, _ := rowFacts(t, db, "s"); at != "2026-11-20T08:00:00Z" {
				t.Fatalf("fixture first_at=%q", at)
			}
			age(t, db)
			passes := 1
			for repairPass(t, db).Pending {
				passes++
				if passes > 12 {
					t.Fatal("oversized record never completed")
				}
			}
			if tc.name == "resumed record" && passes < 3 {
				t.Fatalf("expected persisted partial record, took %d passes", passes)
			}
			at, facts, _ := rowFacts(t, db, "s")
			if at != "2026-11-20T08:00:00Z" || facts&(FactsComplete|FactSDKEntry|FactPrompt) != FactsComplete|FactSDKEntry|FactPrompt {
				t.Fatalf("completed with first_at=%q, facts=%b", at, facts)
			}
		})
	}
}

func TestFactRepairDiscardsAPlanForAnObsoleteSource(t *testing.T) {
	for name, mutate := range map[string]func(*testing.T, *store.Store, string){
		"physical inode": func(t *testing.T, _ *store.Store, path string) {
			t.Helper()
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			writeProjectSource(t, path, strings.Replace(timedRecord, "2026-11-20", "2026-11-21", 1))
		},
		"physical metadata": func(t *testing.T, _ *store.Store, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(strings.Replace(timedRecord, "2026-11-20", "2026-11-21", 1)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			now := time.Now().Add(time.Second)
			if err := os.Chtimes(path, now, now); err != nil {
				t.Fatal(err)
			}
		},
		"indexed cursor": func(t *testing.T, db *store.Store, _ string) {
			t.Helper()
			if _, err := db.DB.Exec("UPDATE session_sources SET cursor=cursor+1"); err != nil {
				t.Fatal(err)
			}
		},
		"indexed prefix": func(t *testing.T, db *store.Store, _ string) {
			t.Helper()
			if _, err := db.DB.Exec("UPDATE session_sources SET prefix_hash='different'"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, home := context.Background(), t.TempDir()
			path := claudeSource(home)
			writeProjectSource(t, path, timedRecord)
			db := openProjectIndex(t)
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			age(t, db)
			repairs, err := PlanFactRepairs(ctx, db.DB)
			if err != nil || repairs.Empty() || repairs.Pending {
				t.Fatalf("expected a finished plan: %+v, %v", repairs, err)
			}
			mutate(t, db, path)
			if err := ApplyFactRepairs(ctx, db.DB, &repairs); err != nil {
				t.Fatal(err)
			}
			if at, facts, _ := rowFacts(t, db, "s"); !repairs.Pending || at != "" || facts&FactsComplete != 0 {
				t.Fatalf("obsolete plan published: pending=%t at=%q facts=%b", repairs.Pending, at, facts)
			}
			if name == "physical inode" {
				if _, err := Scan(ctx, db.DB, home); err != nil {
					t.Fatal(err)
				}
				if at, facts, _ := rowFacts(t, db, "s"); at != "2026-11-21T08:00:00Z" || facts&FactsComplete == 0 {
					t.Fatalf("replacement was not read: at=%q facts=%b", at, facts)
				}
			}
		})
	}
}

func TestFactRepairReadsLateCodexWorkingDirectory(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	directory := filepath.Join(home, ".codex", "sessions", "2026", "11", "20")
	path := filepath.Join(directory, "rollout-s.jsonl")
	writeProjectSource(t, path,
		`{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"s"}}`,
		`{"type":"event_msg","payload":{"data":"`+strings.Repeat("x", 96<<10)+`"}}`,
		`{"type":"turn_context","payload":{"cwd":"/work/actually-used"}}`)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET project=?,record_facts=0", directory); err != nil {
		t.Fatal(err)
	}
	if repairs := repairPass(t, db); repairs.Pending {
		t.Fatal("expected fact repair to finish on this small source")
	}
	var project string
	var facts RecordFacts
	if err := db.DB.QueryRow("SELECT project,record_facts FROM session_metadata WHERE session_id='s'").Scan(&project, &facts); err != nil ||
		project != "/work/actually-used" || facts&FactsComplete == 0 {
		t.Fatalf("working directory=%q, facts=%b, err=%v", project, facts, err)
	}
}

func TestFactRepairProgressDoesNotStoreMessageText(t *testing.T) {
	p := &repairProjection{}
	p.feed([]byte(`{"type":"user","message":{"content":"must-not-be-persisted`))
	p.prepareCheckpoint()
	progress, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var state repairProjection
	if err = json.Unmarshal(progress, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Token) != 0 {
		t.Fatalf("repair saved %d bytes of an unfinished prompt", len(state.Token))
	}
	state.feed([]byte(`"},"timestamp":"2026-11-20T08:00:00Z"}`))
	record := state.record()
	if record == nil || str(record["timestamp"]) != "2026-11-20T08:00:00Z" || claudeFacts("user", record)&FactPrompt == 0 {
		t.Fatalf("lost facts when an unsaved prompt ended: %+v", record)
	}
}

func TestCompressedFactRepairReplayChecksInternalDeadline(t *testing.T) {
	source := repairSource{offset: 7}
	input := strings.NewReader("decoded bytes\n")
	_, err := source.read(context.Background(), time.Now().Add(-time.Second), input, nil, 0, false)
	if !errors.Is(err, context.DeadlineExceeded) || input.Len() != len("decoded bytes\n") {
		t.Fatalf("compressed replay read past the deadline: unread=%d, err=%v", input.Len(), err)
	}
}

func TestDecodedPrefixDoesNotResetTheRetryBudget(t *testing.T) {
	repairLimits(t, 64<<10, 8<<20, time.Minute)
	ctx, home := context.Background(), t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "2026", "11", "05", "rollout-s.jsonl")
	record := `{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s"}}`
	chunk := `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 8<<10) + `"}}`
	valid := []byte(record + "\n" + strings.Repeat(chunk+"\n", 32))
	writeProjectSource(t, path, record)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	physical := path + ".zst"
	encoded := append(encoder.EncodeAll(valid, nil), []byte("corrupt next frame")...)
	if err := os.WriteFile(physical, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(physical)
	if err != nil {
		t.Fatal(err)
	}
	source := ingest.ObserveSource("codex", physical, 0, info)
	if _, err := db.DB.Exec("UPDATE session_sources SET identity=?,size=?,modified_at=?,changed_at=?", source.Identity, source.Size, source.ModifiedAt, source.ChangedAt); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= repairAttempts+1; attempt++ {
		if pending := repairPass(t, db).Pending; pending != (attempt < repairAttempts) {
			t.Fatalf("late decode failure attempt %d: pending=%t", attempt, pending)
		}
		var failures int
		if err := db.DB.QueryRow("SELECT failures FROM session_fact_progress").Scan(&failures); err != nil || failures != min(attempt, repairAttempts) {
			t.Fatalf("successful chunks reset attempt %d: stored=%d, %v", attempt, failures, err)
		}
	}
	if at, facts, _ := rowFacts(t, db, "s"); at != "" || facts&FactsComplete != 0 {
		t.Fatalf("decode failure published at=%q facts=%b", at, facts)
	}
}

func TestFactRepairRecoversAfterLegacyWriter(t *testing.T) {
	for _, legacy := range []string{"rewrite", "equal-length rewrite", "untimed append", "pure hash"} {
		t.Run(legacy, func(t *testing.T) {
			ctx, home := context.Background(), t.TempDir()
			path := claudeSource(home)
			db := openProjectIndex(t)
			writeProjectSource(t, path, timedRecord, untimed(8<<10))
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			var stale string
			if err := db.DB.QueryRow("SELECT tail_hash FROM session_sources").Scan(&stale); err != nil {
				t.Fatal(err)
			}
			base := []string{timedRecord, untimed(8 << 10)}
			facts := FactsComplete
			switch legacy {
			case "rewrite":
				base[1] = strings.ReplaceAll(untimed(10<<10), "x", "z")
				facts = 0
			case "equal-length rewrite":
				base[1] = strings.Replace(untimed(8<<10), `"pad":"x`, `"pad":"y`, 1)
				base[1] = strings.Replace(base[1], `x"}`, `z"}`, 1)
				facts = 0
			case "untimed append":
				base = append(base, untimed(64))
			case "pure hash":
				_, stale, _ = strings.Cut(stale, ":")
			}
			writeProjectSource(t, path, base...)
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			// The old writer updates the indexed cursor, but does not know
			// the tail column. Its untimed merge can also retain FactsComplete.
			if _, err := db.DB.Exec("UPDATE session_sources SET tail_hash=?", stale); err != nil {
				t.Fatal(err)
			}
			if _, err := db.DB.Exec("UPDATE session_metadata SET first_at='',record_facts=?", facts); err != nil {
				t.Fatal(err)
			}
			if result, err := Scan(ctx, db.DB, home); err != nil || result.Skipped != 1 {
				t.Fatalf("legacy facts unexpectedly required a text rescan: %+v %v", result, err)
			}
			if rein := repairPass(t, db); rein.Pending {
				t.Fatal("small legacy fixture was deferred")
			}
			at, repaired, cursor := rowFacts(t, db, "s")
			var tail string
			if err := db.DB.QueryRow("SELECT tail_hash FROM session_sources").Scan(&tail); err != nil || tailAt(cursor, tail) == "" || tail == stale {
				t.Fatalf("tail was not upgraded: %q %v", tail, err)
			}
			if want, err := fileTailHash(path, cursor); err != nil || tailAt(cursor, tail) != want {
				t.Fatalf("wrong recovered tail %q, want %q: %v", tail, want, err)
			}
			if at != "2026-11-20T08:00:00Z" || repaired&FactsComplete == 0 {
				t.Fatalf("legacy facts not recovered: %q %b", at, repaired)
			}
			if next := repairPass(t, db); !next.Empty() || next.Pending {
				t.Fatal("repaired legacy checkpoint was visited again")
			}
		})
	}
}

func TestFactRepairMatchesNormalProjectSelectionAcrossSessions(t *testing.T) {
	for _, mode := range []string{"source fallback", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, home := context.Background(), t.TempDir()
			db := openProjectIndex(t)
			path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl")
			bRecord := `{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"b"}}`
			wantB := "/work/own"
			if mode == "explicit" {
				bRecord = strings.Replace(bRecord, `"id":"b"`, `"id":"b","cwd":"/work/explicit"`, 1)
				wantB = "/work/explicit"
			}
			writeProjectSource(t, path,
				`{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"z","cwd":"/work/other"}}`,
				`{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"a","cwd":"/work/own"}}`,
				`{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"m","project":"/work/weak"}}`,
				bRecord,
				`{"type":"event_msg","payload":{"data":"`+strings.Repeat("x", 96<<10)+`"}}`,
				`{"type":"turn_context","session_id":"z","payload":{"cwd":"/work/other"}}`,
				`{"type":"turn_context","session_id":"m","payload":{"cwd":"/work/late"}}`)
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			if _, err := db.DB.Exec("UPDATE session_metadata SET project='',record_facts=0"); err != nil {
				t.Fatal(err)
			}
			repairPass(t, db)
			for id, want := range map[string]string{"a": "/work/own", "b": wantB, "m": "/work/late", "z": "/work/other"} {
				var got string
				if err := db.DB.QueryRow("SELECT project FROM session_metadata WHERE session_id=?", id).Scan(&got); err != nil || got != want {
					t.Fatalf("%s: project %q want %q (%v)", id, got, want, err)
				}
			}
		})
	}
}

func TestFactRepairRejectsAnIndexedPrefixWithChangedTail(t *testing.T) {
	for _, shape := range []string{"unindexed", "indexed without change time"} {
		t.Run(shape, func(t *testing.T) {
			ctx, home := context.Background(), t.TempDir()
			path, db := claudeSource(home), openProjectIndex(t)
			head := untimed(8 << 10)
			writeProjectSource(t, path, head, timedRecord, untimed(1))
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			age(t, db)
			writeProjectSource(t, path, head, strings.Replace(timedRecord, "2026-11-20", "2026-11-25", 1), untimed(1))
			if shape == "indexed without change time" {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.DB.Exec("UPDATE session_sources SET modified_at=?,changed_at=0", info.ModTime().UnixNano()); err != nil {
					t.Fatal(err)
				}
			}
			if plan := repairPass(t, db); !plan.Empty() || plan.Pending {
				t.Fatalf("obsolete tail produced a repair: %+v", plan)
			}
			if at, facts, _ := rowFacts(t, db, "s"); at != "" || facts&FactsComplete != 0 {
				t.Fatalf("obsolete tail published %q %b", at, facts)
			}
		})
	}
}

func TestFactRepairRestartsAfterUnindexedSuffixChanges(t *testing.T) {
	repairLimits(t, 64<<10, 8<<20, -time.Second)
	ctx, home := context.Background(), t.TempDir()
	path, db := claudeSource(home), openProjectIndex(t)
	head := `{"type":"user","sessionId":"s","message":{"role":"user"}}`
	writeProjectSource(t, path, head)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	last := untimed(96 << 10)
	writeProjectSource(t, path, head, strings.Replace(timedRecord, "2026-11-20", "2026-11-12", 1), last)
	for range 2 {
		if !repairPass(t, db).Pending {
			t.Fatal("initial suffix did not leave a pending checkpoint")
		}
	}
	writeProjectSource(t, path, head, timedRecord, last)
	for i := 0; repairPass(t, db).Pending; i++ {
		if i > 10 {
			t.Fatal("replacement did not finish")
		}
	}
	if at, _, _ := rowFacts(t, db, "s"); at != "2026-11-20T08:00:00Z" {
		t.Fatalf("resumed facts from obsolete suffix: %q", at)
	}
}

func TestCompressedFactRepairKeepsProgressSeparateFromReadFailures(t *testing.T) {
	repairLimits(t, 64<<10, 8<<20, -time.Second)
	ctx, home := context.Background(), t.TempDir()
	db := openProjectIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	head := `{"type":"session_meta","payload":{"id":"fixture"}}` + "\n"
	line := `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 8<<10) + `"}}` + "\n"
	writeSessionRollout(t, path, head+strings.Repeat(line, 36)+`{"type":"turn_context","timestamp":"2026-11-20T08:00:00Z","payload":{"cwd":"/work/ready"}}`+"\n")
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET first_at='',project='',record_facts=0"); err != nil {
		t.Fatal(err)
	}
	// First pass advances one record. The exhausted replay on the second
	// pass cannot revisit that offset, but must not count as failed I/O.
	for attempt := 0; attempt <= repairAttempts; attempt++ {
		if pending := repairPass(t, db).Pending; pending != (attempt != repairAttempts) {
			t.Fatalf("unexpected pending at attempt %d: %t", attempt, pending)
		}
		var failed, stalled int
		if err := db.DB.QueryRow("SELECT failures,json_extract(state,'$.stalled') FROM session_fact_progress").Scan(&failed, &stalled); attempt != 0 && (err != nil || failed != 0 || stalled != attempt) {
			t.Fatalf("deadline consumed read error budget: failures=%d stalled=%d %v", failed, stalled, err)
		}
	}
	if _, err := db.DB.Exec("DELETE FROM session_fact_progress"); err != nil {
		t.Fatal(err)
	}
	repairTimeLimit = time.Minute
	// Call visit directly to observe that it does not reopen at every 64 KiB.
	sources, err := repairSources(ctx, db.DB)
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources: %v %v", sources, err)
	}
	more, err := sources[0].visit(ctx, time.Now().Add(repairTimeLimit))
	if err != nil || more || !sources[0].done || sources[0].offset <= 128<<10 {
		t.Fatalf("compressed visit reopened early: more=%t offset=%d err=%v", more, sources[0].offset, err)
	}
}

func TestLegacyFactsStayPendingAcrossVisits(t *testing.T) {
	repairLimits(t, 64<<10, 8<<20, -time.Second)
	ctx, home := context.Background(), t.TempDir()
	path, db := claudeSource(home), openProjectIndex(t)
	writeProjectSource(t, path, untimed(2<<20), timedRecord)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET first_at='',record_facts=3; UPDATE session_sources SET tail_hash=''"); err != nil {
		t.Fatal(err)
	}
	var previous int64
	for pass := 0; ; pass++ {
		plan := repairPass(t, db)
		if !plan.Pending {
			if pass < 2 {
				t.Fatal("fixture did not exercise persisted progress")
			}
			break
		}
		var offset int64
		if err := db.DB.QueryRow("SELECT offset FROM session_fact_progress").Scan(&offset); err != nil || offset <= previous {
			t.Fatalf("legacy complete bit discarded pending progress: %d after %d (%v)", offset, previous, err)
		}
		previous = offset
		if pass >= 50 {
			t.Fatal("legacy repair did not converge")
		}
	}
	if at, facts, _ := rowFacts(t, db, "s"); at != "2026-11-20T08:00:00Z" || facts&FactsComplete == 0 || facts&FactModelCall != 0 {
		t.Fatalf("legacy repair finished with %q %b", at, facts)
	}
}

func TestLegacyCompressedFactsRecoverTheExactTail(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	db := openProjectIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	head := `{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"fixture","cwd":"/work/ready"}}` + "\n"
	line := `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 8<<10) + `"}}` + "\n"
	writeSessionRollout(t, path, head+strings.Repeat(line, 24)+strings.ReplaceAll(line, "x", "q"))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	var expected string
	if err := db.DB.QueryRow("SELECT tail_hash FROM session_sources").Scan(&expected); err != nil || expected == "" {
		t.Fatalf("missing scanned tail: %q %v", expected, err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET record_facts=0,first_at=''; UPDATE session_sources SET tail_hash=''"); err != nil {
		t.Fatal(err)
	}
	if result := repairPass(t, db); result.Pending || result.Empty() {
		t.Fatalf("legacy compressed tail repair did not finish: %+v", result)
	}
	var actual string
	if err := db.DB.QueryRow("SELECT tail_hash FROM session_sources").Scan(&actual); err != nil || actual != expected {
		t.Fatalf("legacy compressed repair tail=%q, want scanned %q (%v)", actual, expected, err)
	}
	if at, facts, _ := rowFacts(t, db, "fixture"); at != "2026-11-20T08:00:00Z" || facts&FactsComplete == 0 {
		t.Fatalf("legacy compressed facts=%q %b", at, facts)
	}
	// A corrupted index cannot certify a repaired anchor beyond decoder EOF.
	if _, err := db.DB.Exec("UPDATE session_metadata SET record_facts=0,first_at=''; UPDATE session_sources SET cursor=cursor+65536,tail_hash=''"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= repairAttempts; i++ {
		if result := repairPass(t, db); result.Pending != (i < repairAttempts) {
			t.Fatalf("short decoded prefix attempt %d: pending=%t", i, result.Pending)
		}
	}
	if at, facts, _ := rowFacts(t, db, "fixture"); at != "" || facts&FactsComplete != 0 {
		t.Fatalf("certified an unreachable compressed cursor: %q %b", at, facts)
	}
}

func TestCompressedReplayProgressClearsConsecutiveStalls(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	db := openProjectIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	// The actual visit checks whether to resume a source or leave it stalled.
	head := `{"type":"session_meta","payload":{"id":"fixture"}}` + "\n"
	line := `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 8<<10) + `"}}` + "\n"
	writeSessionRollout(t, path, head+strings.Repeat(line, 24))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET record_facts=0"); err != nil {
		t.Fatal(err)
	}
	sources, err := repairSources(ctx, db.DB)
	if err != nil || len(sources) != 1 {
		t.Fatalf("source=%v %v", sources, err)
	}
	source := sources[0]
	if more, err := source.visit(ctx, time.Now().Add(-time.Second)); !more || err != nil {
		t.Fatalf("first visit: more=%t %v", more, err)
	}
	expired := time.Now().Add(-time.Second)
	for cycle := 0; cycle < repairAttempts+2; cycle++ {
		for range 2 {
			if more, err := source.visit(ctx, expired); more || err != nil || !source.retry {
				t.Fatalf("cycle %d: stopped on nonconsecutive replay timeouts: %+v %v", cycle, source.state, err)
			}
		}
		// Feed a successful, necessarily bounded read result without relying
		// on host scheduling to expire immediately after one decoded record.
		before := source.offset
		source.offset += int64(len(line))
		if !source.recordRead(before, true, nil) || source.state.Stalled != 0 || source.failures != 0 {
			t.Fatalf("cycle %d: progress retained a stall: %+v", cycle, source.state)
		}
	}
	for range repairAttempts + 1 {
		if more, err := source.visit(ctx, expired); more || err != nil {
			t.Fatalf("consecutive stalls: more=%t err=%v", more, err)
		}
	}
	if source.state.Stalled != repairAttempts || source.retry || source.failures != 0 {
		t.Fatalf("stall limit must stop replay attempts: %+v", source.state)
	}
}

func TestReadFailureRestartsFactRepairFromTheSameGeneration(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	db, path := openProjectIndex(t), claudeSource(home)
	later := strings.Replace(timedRecord, "2026-11-20", "2026-11-22", 1)
	writeProjectSource(t, path, timedRecord, later)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)

	sources, err := repairSources(ctx, db.DB)
	if err != nil || len(sources) != 1 {
		t.Fatalf("repair sources=%v err=%v", sources, err)
	}
	source := sources[0]
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	source.physical = path
	source.generation = fileSignature(info)
	source.head = source.generation

	failed := errors.New("transient decoder read error")
	input := io.MultiReader(strings.NewReader(timedRecord+"\n"), iotest.ErrReader(failed))
	more, err := source.read(ctx, time.Now().Add(time.Minute), input, nil, 0, false)
	if !errors.Is(err, failed) || more || source.offset == 0 || source.rows["s"].partialFacts.FirstAt == "" {
		t.Fatalf("fixture must read the first timestamp before failing: offset=%d more=%t err=%v", source.offset, more, err)
	}
	if source.recordRead(0, more, err) || !source.retry {
		t.Fatalf("read failure did not request another repair: %+v", source)
	}
	plan := FactRepairs{sources: sources, Pending: true}
	if err := ApplyFactRepairs(ctx, db.DB, &plan); err != nil {
		t.Fatal(err)
	}
	var offset, failures int
	if err := db.DB.QueryRow("SELECT offset,failures FROM session_fact_progress").Scan(&offset, &failures); err != nil || offset != 0 || failures != 1 {
		t.Fatalf("failed visit checkpointed offset=%d failures=%d (%v)", offset, failures, err)
	}

	if retried := repairPass(t, db); retried.Pending || retried.Empty() {
		t.Fatalf("retry did not finish the unchanged source: %+v", retried)
	}
	if first, facts, _ := rowFacts(t, db, "s"); first != "2026-11-20T08:00:00Z" || facts&FactsComplete == 0 {
		t.Fatalf("retry lost the first observed time: first=%q facts=%b", first, facts)
	}
}

func TestFactRepairClearsAnOldProjectRootAfterADeferredCWD(t *testing.T) {
	for _, fixed := range []bool{false, true} {
		name := "inherited"
		if fixed {
			name = "explicit worktree"
		}
		t.Run(name, func(t *testing.T) {
			repairLimits(t, 64<<10, 8<<20, -time.Second)
			ctx, home := context.Background(), t.TempDir()
			codex := filepath.Join(home, ".codex")
			rollouts := filepath.Join(codex, "sessions", "2026", "11", "20")
			app := filepath.Join(home, "src", "app")
			oldRoot := codex
			if fixed {
				oldRoot = filepath.Join(home, "old")
				writeProjectGitdir(t, codex, oldRoot)
			} else {
				makeProjectDirectories(t, filepath.Join(codex, ".git"))
			}
			makeProjectDirectories(t, filepath.Join(app, ".git"))
			writeProjectSource(t, filepath.Join(rollouts, "rollout-s.jsonl"),
				`{"type":"session_meta","timestamp":"2026-11-20T08:00:00Z","payload":{"id":"s"}}`,
				`{"type":"event_msg","payload":{"data":"`+strings.Repeat("x", 192<<10)+`"}}`,
				fmt.Sprintf(`{"type":"turn_context","payload":{"cwd":%q}}`, app))
			db := openProjectIndex(t)
			if _, err := Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			if _, err := db.DB.Exec("UPDATE session_metadata SET project=?,record_facts=0", rollouts); err != nil {
				t.Fatal(err)
			}
			if !repairPass(t, db).Pending {
				t.Fatal("fixture needs an unfinished first repair pass")
			}
			if err := CompleteIndex(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			if root, facts := indexedProjectRoot(t, db, "s"); root != oldRoot || (facts&FactProjectWorktree != 0) != fixed {
				t.Fatalf("pending pass did not index the legacy directory root: %q %b", root, facts)
			}
			for pass := 0; repairPass(t, db).Pending; pass++ {
				if pass >= 10 {
					t.Fatal("working directory repair did not converge")
				}
			}
			if root, facts := indexedProjectRoot(t, db, "s"); root != "" || facts&FactProjectWorktree != 0 {
				t.Fatalf("new cwd retained the old root or fixed bit: %q %b", root, facts)
			}
			if err := CompleteIndex(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			if m, err := ShowMetadata(ctx, db.DB, "codex", "s"); err != nil || m.Project != app || m.projectRoot != app ||
				labels(t, db, home)["s"] != "app" {
				t.Fatalf("real project was not indexed after repair: %+v %v", m, err)
			}
		})
	}
}

func TestLegacyFactRepairRetainsFixedBitForAnUnchangedCWD(t *testing.T) {
	home, db := t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(home, "tree")
	writeProjectGitdir(t, worktree, main)
	indexProjectSessions(t, db, home, map[string]string{"s": worktree})
	if root, facts := indexedProjectRoot(t, db, "s"); root != main || facts&FactProjectWorktree == 0 {
		t.Fatalf("fixture did not record the pointer: %q %b", root, facts)
	}
	if _, err := db.DB.Exec("UPDATE session_sources SET tail_hash=''"); err != nil {
		t.Fatal(err)
	}
	if result := repairPass(t, db); result.Pending || result.Empty() {
		t.Fatalf("legacy facts did not finish: %+v", result)
	}
	if root, facts := indexedProjectRoot(t, db, "s"); root != main || facts&FactProjectWorktree == 0 || facts&FactsComplete == 0 {
		t.Fatalf("unchanged project lost its fixed pointer during fact repair: %q %b", root, facts)
	}
}
