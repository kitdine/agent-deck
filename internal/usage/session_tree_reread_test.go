package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

const rereadOld = "old"

// The fixture holds a root with usage, its verified child, and an older
// session with one stored event whose index row carries no role yet.
func newRereadFixture(t *testing.T) treeFixture {
	t.Helper()
	f := newTreeFixture(t, true)
	s := f.service
	writeTreeUsageOwner(t, s, "p", treeParent, "", "p", 100)
	writeTreeUsageOwner(t, s, "c", treeChild, treeParent, "c", 50)
	f.scan(t)
	if err := session.ReplaceDocuments(context.Background(), f.index.DB, "codex", rereadOld, nil); err != nil {
		t.Fatal(err)
	}
	rereadCoreCommit(t, f, 0)
	return f
}

// One more stored event of the older session: a core commit that moves the
// usage revision and every figure that counts that session's usage.
func rereadCoreCommit(t *testing.T, f treeFixture, n int) {
	t.Helper()
	key := fmt.Sprintf("older-%d", n)
	identityExec(t, f.service, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES(?,'codex',?,?,?,'gpt-5.4',30,?,0)`, key, rereadOld, key, treeAt, treePath(f.service, "unread-old"))
}

// The role of the older session: an index commit that moves the session
// revision and turns the unlinked node into a verified root.
func rereadIndexCommit(t *testing.T, f treeFixture, _ int) {
	t.Helper()
	if _, err := f.index.DB.Exec(`UPDATE session_metadata SET record_facts=? WHERE client='codex' AND session_id=?`,
		session.FactCodexTreeRoot, rereadOld); err != nil {
		t.Fatal(err)
	}
}

var rereadCommits = []struct {
	name  string
	apply func(*testing.T, treeFixture, int)
}{
	{"core", rereadCoreCommit},
	{"index", rereadIndexCommit},
}

type rereadPage struct {
	Summary     SessionSummary
	Invocations []SessionInvocation
	Page        InvocationPagination
}

type rereadEntry struct {
	name string
	read func(*Service) (any, error)
}

// Every usage entry that verifies the two-database vector without a caller
// generation.
func rereadEntries() []rereadEntry {
	return rereadEntriesWith(context.Background())
}

// rereadEntriesWith is rereadEntries under the caller's context, in the same
// order.
func rereadEntriesWith(ctx context.Context) []rereadEntry {
	at := pricingTime(treeAt)
	now := at.Add(time.Minute)
	stats := StatsOptions{Metric: "sessions", GroupBy: "day", From: at, To: at.Add(time.Hour), Location: time.UTC}
	return []rereadEntry{
		{"Stats", func(s *Service) (any, error) { return s.Stats(ctx, stats) }},
		{"ReadSessionRows", func(s *Service) (any, error) { return s.ReadSessionRows(ctx, SessionRowsOptions{}) }},
		{"Sessions", func(s *Service) (any, error) { return s.Sessions(ctx) }},
		{"SessionUsagePage", func(s *Service) (any, error) {
			summary, invocations, page, err := s.SessionUsagePage(ctx, "codex", rereadOld, 1, 10, false)
			return rereadPage{summary, invocations, page}, err
		}},
		{"SessionUsageSummary", func(s *Service) (any, error) { return s.SessionUsageSummary(ctx, "codex", rereadOld) }},
		{"Presentation", func(s *Service) (any, error) { return s.Presentation(ctx, now, time.UTC) }},
		{"ProjectedPresentation", func(s *Service) (any, error) { return s.ProjectedPresentation(ctx, now, time.UTC) }},
		{"TodayPresentation", func(s *Service) (any, error) { return s.TodayPresentation(ctx, now, time.UTC) }},
	}
}

// readCounted runs one entry and reports how many attempts it verified.
// commit, when set, is applied before the first verification only.
func readCounted(t *testing.T, f treeFixture, entry rereadEntry, commit func(*testing.T, treeFixture, int)) (any, int, error) {
	t.Helper()
	attempts := 0
	f.service.beforeTreeVerify = func(attempt int) {
		attempts++
		if commit != nil && attempt == 0 {
			commit(t, f, 1)
		}
	}
	defer func() { f.service.beforeTreeVerify = nil }()
	value, err := entry.read(f.service)
	return value, attempts, err
}

// A commit to either database between a read's tree capture and its
// verification repeats the whole read once. The commit changes the report, so
// equality with a later quiet read shows that no part of the discarded
// attempt reached the result.
func TestCodexSessionTreeUsageReadsFollowOneCommit(t *testing.T) {
	for _, entry := range rereadEntries() {
		for _, commit := range rereadCommits {
			t.Run(entry.name+"/"+commit.name, func(t *testing.T) {
				f := newRereadFixture(t)
				before, attempts, err := readCounted(t, f, entry, nil)
				if err != nil || attempts != 1 {
					t.Fatalf("quiet read: attempts=%d err=%v", attempts, err)
				}
				got, attempts, err := readCounted(t, f, entry, commit.apply)
				if err != nil || attempts != 2 {
					t.Fatalf("read across one %s commit: attempts=%d err=%v", commit.name, attempts, err)
				}
				after, attempts, err := readCounted(t, f, entry, nil)
				if err != nil || attempts != 1 {
					t.Fatalf("quiet read after the commit: attempts=%d err=%v", attempts, err)
				}
				if !reflect.DeepEqual(got, after) {
					t.Fatalf("read across one %s commit differs from the quiet read:\n got  %+v\n want %+v", commit.name, got, after)
				}
				if reflect.DeepEqual(before, after) {
					t.Fatalf("the %s commit left the report unchanged, so the comparison proves nothing: %+v", commit.name, after)
				}
			})
		}
	}
}

// A commit after a read's verification, while the read still has its events
// to scan, price and sort, no longer reaches that read: its pricing snapshot
// already holds the verified generation. The read is not repeated, and its
// report is the verified generation's although the commit changes the report.
func TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration(t *testing.T) {
	for _, entry := range rereadEntries() {
		for _, commit := range rereadCommits {
			t.Run(entry.name+"/"+commit.name, func(t *testing.T) {
				f := newRereadFixture(t)
				before, attempts, err := readCounted(t, f, entry, nil)
				if err != nil || attempts != 1 {
					t.Fatalf("quiet read: attempts=%d err=%v", attempts, err)
				}
				commits := 0
				f.service.afterTreeVerify = func(attempt int) {
					if attempt == 0 {
						commit.apply(t, f, 1)
						commits++
					}
				}
				got, attempts, err := readCounted(t, f, entry, nil)
				f.service.afterTreeVerify = nil
				if err != nil || attempts != 1 || commits != 1 {
					t.Fatalf("read with a %s commit after its verification: attempts=%d commits=%d err=%v", commit.name, attempts, commits, err)
				}
				if !reflect.DeepEqual(got, before) {
					t.Fatalf("a %s commit after the verification reached the read:\n got  %+v\n want %+v", commit.name, got, before)
				}
				after, attempts, err := readCounted(t, f, entry, nil)
				if err != nil || attempts != 1 {
					t.Fatalf("quiet read after the commit: attempts=%d err=%v", attempts, err)
				}
				if reflect.DeepEqual(before, after) {
					t.Fatalf("the %s commit left the report unchanged, so the comparison proves nothing: %+v", commit.name, after)
				}
			})
		}
	}
}

// A caller that cancels before a read is verified gets its own cancellation
// back, once: it is not a partition change and does not repeat the read.
func TestCodexSessionTreeUsageReadsReturnTheCallerCancellation(t *testing.T) {
	for i, entry := range rereadEntries() {
		t.Run(entry.name, func(t *testing.T) {
			f := newRereadFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts := 0
			f.service.beforeTreeVerify = func(int) {
				attempts++
				cancel()
			}
			got, err := rereadEntriesWith(ctx)[i].read(f.service)
			if !errors.Is(err, context.Canceled) || errors.Is(err, store.ErrUsagePartitionChanged) || attempts != 1 {
				t.Fatalf("read cancelled before its verification: attempts=%d err=%v", attempts, err)
			}
			if !reflect.ValueOf(got).IsZero() {
				t.Fatalf("a cancelled read escaped with a result: %+v", got)
			}
		})
	}
}

// A vector that cannot be read is reported as that failure, once. It is not
// a partition change, it does not repeat the read, and no result escapes.
func TestCodexSessionTreeUsageReadsReportAnUnreadableVectorAsItself(t *testing.T) {
	for _, entry := range rereadEntries() {
		t.Run(entry.name, func(t *testing.T) {
			f := newRereadFixture(t)
			index := filepath.Join(filepath.Dir(f.service.Home), "state", "sessions.sqlite3")
			attempts := 0
			f.service.beforeTreeVerify = func(int) {
				attempts++
				// The vector reader refuses an index that is no longer private.
				if err := os.Chmod(index, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := entry.read(f.service)
			if chmodErr := os.Chmod(index, 0o600); chmodErr != nil {
				t.Fatal(chmodErr)
			}
			if err == nil || !strings.Contains(err.Error(), "invalid private serving path") ||
				errors.Is(err, store.ErrUsagePartitionChanged) || attempts != 1 {
				t.Fatalf("read with an unreadable vector: attempts=%d err=%v", attempts, err)
			}
			if !reflect.ValueOf(got).IsZero() {
				t.Fatalf("a failed read escaped with a result: %+v", got)
			}
			f.service.beforeTreeVerify = nil
			if _, err := entry.read(f.service); err != nil {
				t.Fatalf("the restored index did not read: %v", err)
			}
		})
	}
}

// A vector that moves under every attempt ends the read after the bound with
// the existing retryable error and no partial result.
func TestCodexSessionTreeUsageReadsBoundAVectorThatKeepsMoving(t *testing.T) {
	for _, entry := range rereadEntries() {
		for _, commit := range rereadCommits {
			t.Run(entry.name+"/"+commit.name, func(t *testing.T) {
				f := newRereadFixture(t)
				attempts := 0
				f.service.beforeTreeVerify = func(int) {
					attempts++
					commit.apply(t, f, attempts)
				}
				got, err := entry.read(f.service)
				if !errors.Is(err, store.ErrUsagePartitionChanged) || attempts != MaxTreeReadRetries+1 {
					t.Fatalf("moving %s vector: attempts=%d err=%v", commit.name, attempts, err)
				}
				if !reflect.ValueOf(got).IsZero() {
					t.Fatalf("a discarded attempt escaped with the error: %+v", got)
				}
				f.service.beforeTreeVerify = nil
				if _, err := entry.read(f.service); err != nil {
					t.Fatalf("the settled vector did not read: %v", err)
				}
			})
		}
	}
}

// A caller that pinned a generation is answered for that generation or not
// at all: a vector that moves under its read is never followed to a later one.
// beforeTreeVerify runs once for every captured attempt, before the pinned
// comparison, so the attempts it sees are the read attempts.
func TestCodexSessionTreePinnedReadNeverFollowsAMovedVector(t *testing.T) {
	ctx := context.Background()
	f := newRereadFixture(t)
	s := f.service
	rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	s.beforeTreeVerify = func(int) { attempts++ }
	pinned, err := s.ReadSessionRows(ctx, SessionRowsOptions{Generation: &rows.Generation})
	if err != nil || attempts != 1 || !reflect.DeepEqual(pinned, rows) {
		t.Fatalf("pinned read of a still vector: attempts=%d err=%v rows=%+v", attempts, err, pinned)
	}
	for _, commit := range rereadCommits {
		attempts = 0
		current, err := s.ReadSessionRows(ctx, SessionRowsOptions{})
		if err != nil || attempts != 1 {
			t.Fatalf("unpinned read: attempts=%d err=%v", attempts, err)
		}
		attempts = 0
		var reads []int
		s.beforeTreeVerify = func(attempt int) {
			attempts++
			reads = append(reads, attempt)
			if attempt == 0 {
				commit.apply(t, f, 1)
			}
		}
		moved, err := s.ReadSessionRows(ctx, SessionRowsOptions{Generation: &current.Generation})
		if !errors.Is(err, store.ErrUsagePartitionChanged) || attempts != 1 || !reflect.ValueOf(moved).IsZero() {
			t.Fatalf("pinned read across one %s commit: attempts=%d err=%v rows=%+v", commit.name, attempts, err, moved)
		}
		if !reflect.DeepEqual(reads, []int{0}) {
			t.Fatalf("pinned read across one %s commit made read attempts %v; only the first may run", commit.name, reads)
		}
		s.beforeTreeVerify = func(int) { attempts++ }
	}
}
