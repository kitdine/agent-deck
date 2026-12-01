package session

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

func TestBirthAliasesKeepEightMostRecentCorrections(t *testing.T) {
	const legacy = "2026-11-01T08:00:00Z"
	if got := BirthAliases(legacy); !slices.Equal(got, []string{legacy}) {
		t.Fatalf("legacy value decoded as %v", got)
	}
	if got := BirthAliases("!"); len(got) != 0 {
		t.Fatalf("legacy replacement marker decoded as %v", got)
	}
	stored := correctedAliases(legacy, "", "new")
	if got := BirthAliases(stored); !slices.Equal(got, []string{legacy, ""}) {
		t.Fatalf("missing time was not kept: %v", got)
	}
	if got := BirthAliases(correctedAliases(stored, legacy, "new")); !slices.Equal(got, []string{"", legacy}) {
		t.Fatalf("repeated alias did not move to the end: %v", got)
	}
	for _, previous := range []string{"a", "b", "c", "d", "e", "f", legacy, "g"} {
		stored = correctedAliases(stored, previous, "new")
	}
	if got := BirthAliases(stored); !slices.Equal(got, []string{"a", "b", "c", "d", "e", "f", legacy, "g"}) {
		t.Fatalf("bounded history = %v", got)
	}
}

func TestTailAnchorKeepsSuccessiveAppendsIncremental(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	path := claudeSource(home)
	writeProjectSource(t, path, timedRecord, untimed(8<<10))
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	for round := range 4 {
		old, found, err := loadSource(ctx, db.DB, path)
		if err != nil || !found || old.tailHash == "" {
			t.Fatalf("round %d has no tail checkpoint: %+v, %v", round, old, err)
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.WriteString(untimed(2<<10+round) + "\n")
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			t.Fatalf("append fixture: %v, %v", writeErr, closeErr)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		current := ingest.ObserveSource("claude", path, 1, info)
		src := source{client: current.Client, path: current.Path, identity: current.Identity, size: current.Size}
		window, needed, err := plannedReadRange(ctx, db.DB, src)
		if err != nil || !needed || window.Start != old.cursor || window.End != current.Size {
			t.Fatalf("round %d planned read %+v, cursor %d, needed=%t, %v", round, window, old.cursor, needed, err)
		}
		if _, err := Scan(ctx, db.DB, home); err != nil {
			t.Fatal(err)
		}
		indexed, _, err := loadSource(ctx, db.DB, path)
		if err != nil || indexed.cursor != current.Size || strings.TrimSpace(indexed.tailHash) == "" || indexed.tailHash == old.tailHash {
			t.Fatalf("round %d unchanged or invalid tail checkpoint: %+v, %v", round, indexed, err)
		}
	}
}

func TestSourceMoveCopiesTheTailAnchor(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	path := claudeSource(home)
	db := openProjectIndex(t)
	writeProjectSource(t, path, timedRecord, untimed(8<<10))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	old, found, err := loadSource(ctx, db.DB, path)
	if err != nil || !found || tailAt(old.cursor, old.tailHash) == "" {
		t.Fatalf("fixture lacks an anchor: %+v %v", old, err)
	}
	if err := updateRows(ctx, db.DB, func(tx *sql.Tx) error { return moveSource(ctx, tx, path, path+".moved") }); err != nil {
		t.Fatal(err)
	}
	moved, found, err := loadSource(ctx, db.DB, path+".moved")
	if err != nil || !found || moved.tailHash != old.tailHash {
		t.Fatalf("moved checkpoint lost its tail: %+v %v", moved, err)
	}
}

func TestRebuildDropsAliasesFromAnotherInodeWithIdenticalAnchors(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	path := claudeSource(home)
	db := openProjectIndex(t)
	writeProjectSource(t, path, timedRecord, untimed(8<<10))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE session_metadata SET previous_first_at='2026-11-18T08:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	writeProjectSource(t, path, timedRecord, untimed(8<<10))
	if _, err := Rebuild(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	var aliases string
	if err := db.DB.QueryRow("SELECT previous_first_at FROM session_metadata").Scan(&aliases); err != nil || aliases != "" {
		t.Fatalf("new inode kept prior aliases: %q %v", aliases, err)
	}
}
