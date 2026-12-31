package telemetry

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

var errJournalDirectorySync = errors.New("test: directory sync failed")

// A complete, visible record does not demonstrate that its name was synced.
// Exercise a second handle and a restarted writer as well as a local retry.
func TestJournalRetriesUnconfirmedSegment(t *testing.T) {
	const childEnv = "AGENTDECK_TEST_JOURNAL_SYNC_CHILD"
	records := sampleRecords(t, 1)
	fail := func(string) error { return errJournalDirectorySync }
	if os.Getenv(childEnv) == "yes" {
		j := &Journal{Dir: os.TempDir(), Cap: DefaultJournalCap, SegmentBytes: DefaultSegmentBytes}
		if err := j.appendWithSync(records, fail); !errors.Is(err, errJournalDirectorySync) {
			t.Fatalf("child append: %v", err)
		}
		return
	}
	for _, mode := range []string{"retry", "restart", "rotated_by_peer"} {
		t.Run(mode, func(t *testing.T) {
			j := newJournal(t, DefaultSegmentBytes, DefaultJournalCap, &cursorHolder{}, receivedAt)
			wantSegments := 1
			switch mode {
			case "restart":
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestJournalRetriesUnconfirmedSegment$", "-test.timeout=3m")
				cmd.Env = append(os.Environ(), "TMPDIR="+j.Dir, "TEMP="+j.Dir, "TMP="+j.Dir, childEnv+"=yes")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("child: %v\n%s", err, out)
				}
			case "rotated_by_peer":
				if err := j.Append(records); err != nil {
					t.Fatal(err)
				}
				peer := &Journal{Dir: j.Dir, Cap: j.Cap, SegmentBytes: 1}
				if err := peer.appendWithSync(records, fail); !errors.Is(err, errJournalDirectorySync) {
					t.Fatalf("peer rotation: %v", err)
				}
				wantSegments = 2
			default:
				if err := j.appendWithSync(records, fail); !errors.Is(err, errJournalDirectorySync) {
					t.Fatalf("first append: %v", err)
				}
			}
			segments, err := j.segments()
			if err != nil || len(segments) != wantSegments || segments[len(segments)-1].size == 0 {
				t.Fatalf("missing unconfirmed segment: %+v err=%v", segments, err)
			}
			if err := j.appendWithSync(records, fail); !errors.Is(err, errJournalDirectorySync) {
				t.Fatalf("acknowledged an unconfirmed segment: %v", err)
			}
			calls := 0
			confirm := func(dir string) error {
				if dir != j.Dir {
					t.Fatalf("sync of %q, want %q", dir, j.Dir)
				}
				calls++
				return syncDir(dir)
			}
			for range 2 {
				if err := j.appendWithSync(records, confirm); err != nil {
					t.Fatal(err)
				}
				if calls != 1 {
					t.Fatalf("directory syncs=%d, want one successful retry and none for a stable tail", calls)
				}
			}
		})
	}
}

func TestJournalRetriesUnconfirmedRemoval(t *testing.T) {
	for _, mode := range []string{"cleanup", "new_handle", "cap_then_append", "peer_then_append"} {
		t.Run(mode, func(t *testing.T) {
			holder := &cursorHolder{}
			j := newJournal(t, 1, DefaultJournalCap, holder, time.Now().Add(8*24*time.Hour))
			records := sampleRecords(t, 2)
			for i := range records {
				if err := j.Append(records[i : i+1]); err != nil {
					t.Fatal(err)
				}
			}
			j.SegmentBytes = DefaultSegmentBytes
			segments, err := j.segments()
			if err != nil || len(segments) != 2 {
				t.Fatalf("fixture segments=%v: %v", segments, err)
			}
			holder.cursor = store.TelemetryCursor{Segment: 2}
			peer := &Journal{Dir: j.Dir, SegmentBytes: j.SegmentBytes, Cap: j.Cap, Retention: j.Retention, Now: j.Now, Processed: j.Processed}
			fail := func(string) error { return errJournalDirectorySync }
			switch mode {
			case "cap_then_append":
				j.Cap = total(segments)
				err = j.appendWithSync(records[:1], fail)
			case "peer_then_append":
				err = peer.cleanupWithSync(fail)
			default:
				err = j.cleanupWithSync(fail)
			}
			if !errors.Is(err, errJournalDirectorySync) {
				t.Fatalf("unconfirmed removal returned %v", err)
			}
			remaining, err := j.segments()
			if err != nil || len(remaining) != 1 || remaining[0].index != 2 || remaining[0].size != segments[1].size {
				t.Fatalf("unexpected removal: %+v %v", remaining, err)
			}
			if mode == "new_handle" {
				j = peer
			}
			calls := 0
			confirm := func(dir string) error {
				if dir != j.Dir {
					t.Fatalf("wrong removal directory %q", dir)
				}
				calls++
				return syncDir(dir)
			}
			if mode == "cap_then_append" || mode == "peer_then_append" {
				err = j.appendWithSync(records[:1], confirm)
			} else {
				err = j.cleanupWithSync(confirm)
			}
			if err != nil || calls != 1 {
				t.Fatalf("retry skipped directory sync after deletion: calls=%d err=%v", calls, err)
			}
			if err := j.cleanupWithSync(confirm); err != nil || calls != 1 {
				t.Fatalf("stable cleanup: calls=%d err=%v", calls, err)
			}
			got, _, err := j.ReadFrom(holder.cursor, 10)
			if err != nil || len(got) == 0 || got[0].Key() != records[1].Key() {
				t.Fatalf("lost unprocessed tail: %+v %v", got, err)
			}
		})
	}
}

func TestEnsureTelemetryDirRetriesParentSync(t *testing.T) {
	for _, mode := range []string{"telemetry", "journal"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			parent, child := root, Dir(root)
			if mode == "journal" {
				parent, child = Dir(root), JournalDir(root)
			}
			for range 2 {
				err := ensureDirWithSync(root, func(dir string) error {
					if dir == parent {
						return errJournalDirectorySync
					}
					return syncDir(dir)
				})
				if !errors.Is(err, errJournalDirectorySync) {
					t.Fatalf("accepted unsynced %s directory: %v", mode, err)
				}
				if info, err := os.Stat(child); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
					t.Fatalf("missing private directory %q: %v", filepath.Base(child), err)
				}
			}
			var dirs []string
			err := ensureDirWithSync(root, func(dir string) error {
				dirs = append(dirs, dir)
				return syncDir(dir)
			})
			if err != nil || !slices.Equal(dirs, []string{root, Dir(root)}) {
				t.Fatalf("parent sync order %v: %v", dirs, err)
			}
		})
	}
}
