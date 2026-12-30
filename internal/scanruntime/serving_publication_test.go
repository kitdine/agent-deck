package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// publications runs a round and returns its publication attempts and commits.
func (f *batchRounds) publications(serving bool, configure ...func(*round)) (r *round, attempts, commits []traceRecord) {
	f.t.Helper()
	records := traced(f.t, func() { r = f.complete(serving, configure...) })
	return r, stageRecords(records, string(perftrace.PublicationAttempt)), stageRecords(records, string(perftrace.PublicationCommit))
}

// Today is published as soon as its first batch commits, and again only when a
// later batch of today counted something. History waits for the final one.
func TestServingPublishesWhatTodayGained(t *testing.T) {
	f := newBatchRounds(t)
	for i := range servingBatchSize + 1 {
		f.file(fmt.Sprintf("today%03d", i), 1, true)
		f.file(fmt.Sprintf("older%03d", i), 1, false)
	}
	published := []bool{}
	r, attempts, commits := f.publications(true, func(r *round) {
		r.beforeServingBatch = func(int) {
			r.mu.RLock()
			defer r.mu.RUnlock()
			published = append(published, r.publication != nil)
		}
	})
	if !slices.Equal(published, []bool{false, true, true, true}) {
		t.Fatalf("published before each batch: %v", published)
	}
	var today []int64
	for _, attempt := range attempts {
		today = append(today, attempt.N["today_only"])
	}
	if !slices.Equal(today, []int64{1, 1, 0}) || len(commits) != 3 || commits[0].N["coverage_complete"] != 0 || commits[2].N["coverage_complete"] != 1 {
		t.Fatalf("attempts %v commits %v", today, commits)
	}
	if r.publication.Header.PublicationID != f.published().Header.PublicationID || f.input() != 2*(servingBatchSize+1) {
		t.Fatalf("input %d", f.input())
	}
}

// A publication that failed is tried again after the next batch, although that
// batch adds nothing to today. What was committed and the last valid
// publication are not touched by the failure.
func TestServingRetriesAFailedPublication(t *testing.T) {
	f := newBatchRounds(t)
	f.file("today", 10, true)
	f.file("older", 100, false)
	path := filepath.Join(f.root, "desktop-serving-snapshot.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	var published []bool
	_, attempts, commits := f.publications(true, func(r *round) {
		r.beforeServingBatch = func(index int) {
			r.mu.RLock()
			published = append(published, r.publication != nil)
			r.mu.RUnlock()
			if index == 1 {
				if f.input() != 10 {
					t.Errorf("input %d after the failed publication", f.input())
				}
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
			}
		}
	})
	if !slices.Equal(published, []bool{false, false}) || len(attempts) != 3 || len(commits) != 2 || attempts[1].N["today_only"] != 1 {
		t.Fatalf("published %v attempts %v commits %v", published, attempts, commits)
	}
	last := f.published().Header.PublicationID
	f.now = f.now.AddDate(0, 0, -1)
	f.file("later", 1000, true)
	f.complete(true, func(r *round) {
		r.publishFullServing = func(context.Context, string) (desktop.ServingSnapshot, error) {
			return desktop.ServingSnapshot{}, errors.New("injected publication failure")
		}
	})
	if got := f.published().Header; got.PublicationID != last || got.Freshness != "stale" || f.input() != 1110 {
		t.Fatalf("publication %+v, want %s, input %d", got, last, f.input())
	}
}

// Today's source depends on history that cannot be read. Neither the
// publications of the round nor its last one call that complete, and what is
// missing is not shown as a measured zero.
func TestServingNeverCompletesWithoutTheEvidence(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		if err := os.Chmod(d.evidence, 0); err != nil {
			t.Fatal(err)
		}
		_, attempts, commits := f.publications(serving)
		if len(attempts) == 0 || len(commits) == 0 {
			t.Fatal("nothing was published")
		}
		for _, commit := range commits {
			if commit.N["coverage_complete"] != 0 {
				t.Fatalf("a publication claims complete coverage: %v", commit.N)
			}
		}
		snapshot := f.published()
		if f.input() != 0 || f.coverage(f.core) == "complete" || snapshot.Payload.Data.Usage.Available || !snapshot.Payload.Partial {
			t.Fatalf("input %d coverage %s, published %+v", f.input(), f.coverage(f.core), snapshot.Payload.Data.Usage.Available)
		}
		if err := os.Chmod(d.evidence, 0o600); err != nil {
			t.Fatal(err)
		}
		f.touch(d.evidence, false)
		f.complete(serving)
		if snapshot := f.published(); f.input() != 11 || snapshot.Header.UsageCoverage.State != "complete" {
			t.Fatalf("input %d, published %+v", f.input(), snapshot.Header.UsageCoverage)
		}
	})
}

// containerState is the head inventory's state and its container's.
func (f *batchRounds) containerState() (state string) {
	f.t.Helper()
	err := f.core.DB.QueryRow(`SELECT i.state||'/'||c.state FROM domain_coverage_heads h JOIN inventory_runs i USING(inventory_id) JOIN inventory_containers c USING(inventory_id)`).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		f.t.Error(err)
	}
	return state
}

// The container is proven again before the inventory ends and before every
// publication. An object that changed, a registration that moved, or a proof
// that is gone turns a complete empty coverage into a partial one, without a
// zero. A readable replacement is an ordinary next round.
func TestServingProvesContainersBeforePublishing(t *testing.T) {
	for _, tc := range []struct {
		name, at string
		change   func(f *batchRounds, d *batchDatabase) error
	}{
		{"unchanged", "", nil},
		{"replaced before the inventory ended", "pending/complete", func(_ *batchRounds, d *batchDatabase) error { d.object = "object-2"; return nil }},
		{"replaced after the inventory ended", "complete/complete", func(_ *batchRounds, d *batchDatabase) error { d.object = "object-2"; return nil }},
		{"registration moved", "complete/complete", func(f *batchRounds, _ *batchDatabase) error {
			_, err := f.core.DB.Exec(`UPDATE logical_container_registrations SET version=version+1`)
			return err
		}},
		{"proof gone", "complete/complete", func(*batchRounds, *batchDatabase) error { return errors.New("no evidence") }},
	} {
		for _, client := range []sourceid.Client{sourceid.OpenCode, sourceid.Claude} {
			t.Run(tc.name+"/"+string(client), func(t *testing.T) {
				bothPaths(t, func(t *testing.T, serving bool) {
					f := newBatchRounds(t)
					d, source := newBatchDatabase(t, client)
					f.databases = []*databaseSource{source}
					changed := false
					d.at = func(_ context.Context, point, _ string) error {
						if point != "container" || changed || tc.change == nil || f.containerState() != tc.at {
							return nil
						}
						changed = true
						return tc.change(f, d)
					}
					_, attempts, commits := f.publications(serving)
					if changed != (tc.change != nil) || len(attempts) == 0 {
						t.Fatalf("changed %t, %d attempts", changed, len(attempts))
					}
					snapshot, last := f.published(), commits[len(commits)-1]
					complete := tc.change == nil
					if (snapshot.Header.UsageCoverage.State == "complete") != complete || snapshot.Payload.Data.Usage.Available != complete || (last.N["coverage_complete"] == 1) != complete {
						t.Fatalf("published %+v, usage available %t, commit %v", snapshot.Header.UsageCoverage, snapshot.Payload.Data.Usage.Available, last.N)
					}
					if tc.name == "registration moved" {
						return
					}
					// The slot is readable, so the next round proves it.
					f.complete(serving)
					coverage, err := budgeted(func() (store.ContainerCoverage, error) {
						return store.ReadContainerCoverage(t.Context(), f.root, source.container)
					})
					if snapshot := f.published(); err != nil || coverage.State != store.ContainerCovered || snapshot.Header.UsageCoverage.State != "complete" || !snapshot.Payload.Data.Usage.Available {
						t.Fatalf("coverage %+v err %v, published %+v", coverage, err, snapshot.Header.UsageCoverage)
					}
				})
			})
		}
	}
}

// Usage of a container alone is published at the generation that has it, with
// the healthy files beside a container that failed.
func TestServingPublishesTheDatabaseGeneration(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, _ := slicedRounds(t)
		f.file("file", 1000, true)
		d.sessions["a"] = values(3, 1)
		f.complete(serving)
		generation, err := budgeted(func() (store.ServingGeneration, error) { return store.ReadServingGeneration(t.Context(), f.root) })
		if err != nil {
			t.Fatal(err)
		}
		if header := f.published().Header; header.Generation != generation || header.Freshness != "current" || header.UsageCoverage.State != "complete" {
			t.Fatalf("published %+v at %+v", header, generation)
		}
		f.file("healthy", 500, true)
		d.err = fmt.Errorf("fixture: %w", fs.ErrNotExist)
		f.complete(serving)
		if header := f.published().Header; f.input() != 1503 || header.UsageCoverage.State != "partial" || header.Freshness != "current" {
			t.Fatalf("input %d, published %+v", f.input(), header)
		}
	})
}

// stagedCurrent is a current axis on the real write entries. It finalizes
// every session of the list from what the database holds.
type stagedCurrent struct {
	f      *batchRounds
	d      *batchDatabase
	reads  map[string]int
	order  []string
	before func(ctx context.Context, name string) error                                                  // before the view
	middle func(ctx context.Context, round usage.LogicalCurrentRound, member usage.LogicalCurrentMember) // before the commit
}

func (c *stagedCurrent) key(name string) sourceid.Key {
	key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, "lineage", name)
	if err != nil {
		c.f.t.Fatal(err)
	}
	return key
}

func (c *stagedCurrent) Pending(context.Context, usage.LogicalRound) (keys []string, err error) {
	c.order = append(c.order, "pending")
	for _, name := range c.d.staged {
		keys = append(keys, c.key(name).Stored)
	}
	return keys, nil
}

func (c *stagedCurrent) Read(ctx context.Context, accepted usage.LogicalRound, key string) (func(context.Context) error, error) {
	name := key[strings.LastIndex(key, ":")+1:]
	c.reads[name]++
	c.order = append(c.order, "read "+name)
	if c.before != nil {
		if err := c.before(ctx, name); err != nil {
			return nil, err
		}
	}
	counted := usage.NewLogicalUsage(c.f.core, batchRegistry())
	round := usage.LogicalCurrentRound{LogicalRound: accepted, Object: accepted.Container.Capture.ObjectProof}
	mark := ingest.LogicalMark{Key: c.key(name), Domain: ingest.DomainUsage, Lineage: "lineage", Generation: accepted.Container.Capture.Generation,
		CapturedToken: fmt.Sprintf("sweep-%d/%s", c.d.sweeps, name)}
	member := usage.LogicalCurrentMember{Mark: mark, FormatID: pagedFormat, FormatRevision: 1, Session: name, ResumeDigest: "resume"}
	stage, err := counted.BeginCurrentProjection(ctx, round, member)
	if err != nil {
		return nil, err
	}
	var records []usage.LogicalCurrentRecord
	total := int64(0)
	for i, record := range c.d.records(name, 0, len(c.d.sessions[name])) {
		input := c.d.sessions[name][i]
		total += input
		records = append(records, usage.LogicalCurrentRecord{Key: record.Key, Classification: usage.LogicalCurrentAttributed, At: record.At, Provider: "fixture-provider", Model: record.Model,
			Native: usage.NativeTokens{Input: &input}, Source: usage.LogicalSourceRevision{UpdatedAt: record.At, Digest: "r1"}})
	}
	if err := counted.StageCurrentRecords(ctx, round, mark, stage, "view", records); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		if c.middle != nil {
			c.middle(ctx, round, member)
		}
		_, err := counted.PublishCurrentProjection(ctx, round, usage.LogicalCurrentProjection{Mark: mark, Stage: stage, View: "view", Records: len(records),
			Cumulative: usage.NativeTokens{Input: &total}, ObservedAt: time.Now().UTC(), Head: "head"})
		return err
	}, nil
}

func stagedRounds(t *testing.T) (*batchRounds, *batchDatabase, *stagedCurrent) {
	f, d, _, _ := slicedRounds(t)
	current := &stagedCurrent{f: f, d: d, reads: map[string]int{}}
	f.databases[0].current = current
	slow := d.at
	d.at = func(ctx context.Context, point, name string) error {
		if point == "page" {
			current.order = append(current.order, "page "+name[:strings.Index(name, "/")])
		}
		return slow(ctx, point, name)
	}
	return f, d, current
}

func (f *batchRounds) sessionsNow() map[string]usage.LogicalCurrentSession {
	f.t.Helper()
	tx, err := f.core.DB.BeginTx(f.t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	view, err := usage.ReadLogicalCurrent(f.t.Context(), tx, f.databases[0].container)
	if err != nil {
		f.t.Fatal(err)
	}
	sessions := map[string]usage.LogicalCurrentSession{}
	for _, session := range view.Sessions {
		sessions[session.Key[strings.LastIndex(session.Key, ":")+1:]] = session
	}
	return sessions
}

// Another writer takes a session's stage before every commit of it. The
// session is read once more and then waits; the others, the history and the
// container are not affected.
func TestDatabaseCurrentConflictStaysWithItsSession(t *testing.T) {
	for _, conflicts := range []int{1, 100} {
		t.Run(fmt.Sprint(conflicts), func(t *testing.T) {
			f, d, current := stagedRounds(t)
			d.sessions = map[string][]int64{"a": values(3, 1), "b": {5}}
			left := conflicts
			current.middle = func(ctx context.Context, round usage.LogicalCurrentRound, member usage.LogicalCurrentMember) {
				if left > 0 && member.Session == "a" {
					left--
					if _, err := usage.NewLogicalUsage(f.core, batchRegistry()).BeginCurrentProjection(ctx, round, member); err != nil {
						t.Error(err)
					}
				}
			}
			r := f.complete(false)
			sessions := f.sessionsNow()
			if current.reads["a"] != 2 || f.input() != 8 || f.coverage(f.core) != "complete" || sessions["b"].Status != usage.LogicalCurrentReady || len(f.databases[0].schedule.retries) != conflicts/100 {
				t.Fatalf("reads %v input %d coverage %s sessions %+v retries %v", current.reads, f.input(), f.coverage(f.core), sessions, f.databases[0].schedule.retries)
			}
			if want := map[int]usage.LogicalCurrentStatus{1: usage.LogicalCurrentReady, 100: usage.LogicalCurrentPending}[conflicts]; sessions["a"].Status != want || r.databaseOutcome.More != (conflicts > 1) {
				t.Fatalf("session a %+v, outcome %+v", sessions["a"], r.databaseOutcome)
			}
		})
	}
}

// The complete list confirms absences before the round's first history write,
// also a list without sessions. A new slot commits its first history page
// before anything is finalized.
func TestDatabaseRosterPrecedesHistory(t *testing.T) {
	f, d, current := stagedRounds(t)
	d.sessions = map[string][]int64{"a": {1}, "gone": {5}}
	f.complete(false)
	if first := slices.IndexFunc(current.order, func(step string) bool { return strings.HasPrefix(step, "read") }); first < 0 || !strings.HasPrefix(current.order[first-1], "page") {
		t.Fatalf("order %v", current.order)
	}
	for _, step := range []struct {
		sessions map[string][]int64
		absent   []string
		input    int64
	}{{map[string][]int64{"a": {1, 2}}, []string{"gone"}, 8}, {map[string][]int64{}, []string{"a", "gone"}, 8}} {
		d.sessions, d.staged = step.sessions, nil
		r := f.complete(false)
		var absent []string
		sessions := f.sessionsNow()
		for name := range sessions {
			if sessions[name].Status == usage.LogicalCurrentAbsent {
				absent = append(absent, name)
			}
		}
		slices.Sort(absent)
		if !slices.Equal(absent, step.absent) || f.input() != step.input || f.coverage(f.core) != "complete" || r.databaseOutcome.More {
			t.Fatalf("absent %v input %d coverage %s outcome %+v", absent, f.input(), f.coverage(f.core), r.databaseOutcome)
		}
	}
	if retained := f.sessionsNow()["gone"].Retained; retained == nil || *retained.Input != 5 {
		t.Fatalf("retained %+v", retained)
	}
}

// Each axis has its own observation time. One that fails does not hold back
// the other, and does not claim its success.
func TestDatabaseAxesAdvanceSeparately(t *testing.T) {
	f, d, current := stagedRounds(t)
	d.sessions["a"] = []int64{1}
	f.complete(false)
	times := func() (history, now string) {
		t.Helper()
		read, err := budgeted(func() (store.OpenCodeHistory, error) {
			return store.ReadOpenCodeHistory(t.Context(), f.root, f.databases[0].container)
		})
		if err != nil {
			t.Fatal(err)
		}
		session := f.sessionsNow()["a"]
		if session.Status != usage.LogicalCurrentReady && session.Last != nil {
			return read.HistoryObservedAt, session.Last.ObservedAt
		}
		return read.HistoryObservedAt, session.ObservedAt
	}
	history, now := times()
	current.before = func(context.Context, string) error { return context.DeadlineExceeded }
	d.sessions["a"], d.staged = []int64{1, 2}, nil
	f.complete(false)
	nextHistory, sameNow := times()
	if history == "" || now == "" || nextHistory <= history || sameNow != now {
		t.Fatalf("history %s then %s, current %s then %s", history, nextHistory, now, sameNow)
	}
	current.before = nil
	maps.DeleteFunc(f.databases[0].schedule.retries, func(string, databaseRetry) bool { return true })
	slow := d.at
	d.at = func(ctx context.Context, point, name string) error {
		if point == "page" {
			return errors.New("unreadable page")
		}
		return slow(ctx, point, name)
	}
	d.sessions["a"], d.staged = []int64{1, 2, 3}, nil
	f.complete(false)
	if sameHistory, nextNow := times(); sameHistory != nextHistory || nextNow <= now {
		t.Fatalf("history %s then %s, current %s then %s", nextHistory, sameHistory, now, nextNow)
	}
	if f.input() != 3 {
		t.Fatalf("input %d", f.input())
	}
}

// A head that takes too long is no head: the session is read again, and its
// receipt keeps no earlier head that a later sweep could reuse it by.
func TestDatabaseTimedOutHeadIsNoHead(t *testing.T) {
	f, d, _, _ := slicedRounds(t)
	d.sessions["a"] = values(3, 1)
	f.complete(false)
	receipt := func() (head, state string) {
		t.Helper()
		if err := f.core.DB.QueryRow(`SELECT coalesce(json_extract(head_evidence,'$.history.head'),''),json_extract(head_evidence,'$.history.state') FROM opencode_session_state`).Scan(&head, &state); err != nil {
			t.Fatal(err)
		}
		return head, state
	}
	if head, state := receipt(); head == "" || state != "reusable" {
		t.Fatalf("receipt %q %s", head, state)
	}
	slow, pages := d.at, len(d.pages)
	d.at = func(ctx context.Context, point, name string) error {
		if point == "head" {
			return context.DeadlineExceeded
		}
		return slow(ctx, point, name)
	}
	d.staged = nil
	f.complete(false)
	if head, state := receipt(); head != "" || state == "reusable" || len(d.pages) != 2*pages || f.input() != 3 {
		t.Fatalf("receipt %q %s after pages %v, input %d", head, state, d.pages, f.input())
	}
}

// The container is not the one any more that the round just completed: found
// out when the inventories have ended, or right before. What the round had
// recorded about it is taken back, so that its last observation is the one
// that was published before. The publication says neither more nor that it is
// current, and the next round reads what is there now.
func TestServingWithdrawsAReplacedContainer(t *testing.T) {
	for _, at := range []string{"pending/complete", "complete/complete"} {
		for _, tc := range []struct {
			name  string
			err   error
			state store.ContainerCoverageState
		}{{"replaced", nil, store.ContainerCovered}, {"unproven", store.ErrContainerEvidence, store.ContainerUnconfirmed}, {"missing", fs.ErrNotExist, store.ContainerUnavailable}} {
			for _, client := range []sourceid.Client{sourceid.OpenCode, sourceid.Claude} {
				for _, members := range []map[string][]int64{{}, {"a": {3}}} {
					if len(members) == 0 && tc.err != nil {
						continue
					}
					t.Run(fmt.Sprintf("%s/%s/%s/%d", at, tc.name, client, len(members)), func(t *testing.T) {
						bothPaths(t, func(t *testing.T, serving bool) {
							f := newBatchRounds(t)
							d, source := newBatchDatabase(t, client)
							d.sessions = members
							f.databases = []*databaseSource{source}
							asked := 0
							f.complete(serving)
							read := func() (coverage store.ContainerCoverage, history string) {
								t.Helper()
								coverage, err := budgeted(func() (store.ContainerCoverage, error) {
									return store.ReadContainerCoverage(t.Context(), f.root, source.container)
								})
								if err != nil {
									t.Fatal(err)
								}
								if client == sourceid.OpenCode {
									slot, err := budgeted(func() (store.OpenCodeHistory, error) {
										return store.ReadOpenCodeHistory(t.Context(), f.root, source.container)
									})
									if err != nil {
										t.Fatal(err)
									}
									history = slot.HistoryObservedAt
								}
								return coverage, history
							}
							before, history := read()
							first := f.published().Header
							if before.State != store.ContainerCovered || first.DataObservedThrough != before.ObservedAt {
								t.Fatalf("coverage %+v published %+v", before, first)
							}
							d.staged = nil
							d.at = func(_ context.Context, point, _ string) error {
								if point != "container" || asked > 0 || f.containerState() != at {
									return nil
								}
								asked++
								d.object = "object-2"
								return tc.err
							}
							r := f.complete(serving, func(r *round) { r.requests = &recordedRequests{} })
							after, sameHistory := read()
							header := f.published().Header
							if asked != 1 || after.State != tc.state || after.ObservedAt != before.ObservedAt || sameHistory != history || f.input() != int64(3*len(members)) {
								t.Fatalf("asked %d times, coverage %+v, was %+v, input %d", asked, after, before, f.input())
							}
							if tc.state == store.ContainerCovered && (after.Revision != before.Revision || after.Members != before.Members) {
								t.Fatalf("the earlier observation came back as %+v, was %+v", after, before)
							}
							if f.coverage(f.core) != "partial" || client == sourceid.Claude && f.coverage(f.sessions) != "partial" {
								t.Fatalf("coverage %s/%s", f.coverage(f.core), f.coverage(f.sessions))
							}
							if header.PublicationID == first.PublicationID || header.UsageCoverage.State != "partial" {
								t.Fatalf("published %+v", header)
							}
							ended := at == "complete/complete"
							if ended && (header.Freshness != "stale" || header.DataObservedThrough != before.ObservedAt) {
								t.Fatalf("published as %s through %s, observed %s", header.Freshness, header.DataObservedThrough, before.ObservedAt)
							}
							if len(r.result.Usage.Issues) != 1 {
								t.Fatalf("result %+v", r.result.Usage)
							}
							// A missing database comes back with an event of its own.
							if again := slices.Contains(r.requests.(*recordedRequests).duties, sweepDuty{again: true}); ended && again != (tc.err == nil) {
								t.Fatalf("duties %+v", r.requests.(*recordedRequests).duties)
							}
							// The new database needs another list before it is read.
							for rounds := 0; f.coverage(f.core) != "complete" && rounds < 3; rounds++ {
								f.complete(serving)
							}
							if again, _ := read(); again.State != store.ContainerCovered || again.ObservedAt <= before.ObservedAt || f.published().Header.UsageCoverage.State != "complete" {
								t.Fatalf("the next round: %+v, published %+v", again, f.published().Header)
							}
						})
					})
				}
			}
		}
	}
}

// recordedRequests asks for nothing and keeps what the rounds left.
type recordedRequests struct{ duties []sweepDuty }

func (*recordedRequests) waiting() bool         { return false }
func (*recordedRequests) refresh(string) string { return "" }
func (*recordedRequests) freeze(string) error   { return nil }
func (r *recordedRequests) handOver(duty sweepDuty) []string {
	r.duties = append(r.duties, duty)
	return nil
}

// The first observation of a slot is taken back as well: nothing was proven.
func TestServingWithdrawsAFirstObservation(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.OpenCode)
		d.sessions["a"] = []int64{3}
		f.databases = []*databaseSource{source}
		replaced := false
		d.at = func(_ context.Context, point, _ string) error {
			if point == "container" && !replaced && f.containerState() == "complete/complete" {
				replaced, d.object = true, "object-2"
			}
			return nil
		}
		f.complete(serving)
		slot, err := budgeted(func() (store.OpenCodeHistory, error) {
			return store.ReadOpenCodeHistory(t.Context(), f.root, source.container)
		})
		if header := f.published().Header; err != nil || !replaced || slot.State != store.ContainerUnconfirmed || slot.ObservedAt != "" || slot.HistoryObservedAt != "" ||
			slot.History != store.OpenCodeHistoryPartial || header.DataObservedThrough != "" || header.Freshness != "stale" || f.input() != 3 {
			t.Fatalf("slot %+v err %v, published %+v, input %d", slot, err, header, f.input())
		}
	})
}

// A round that is cancelled while it proves a container again learned nothing
// about the container. What it completed stays, and only the publication is
// missing.
func TestServingEvidenceOfACancelledRound(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.OpenCode)
		d.sessions["a"] = []int64{3}
		f.databases = []*databaseSource{source}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d.at = func(_ context.Context, point, _ string) error {
			if point == "container" && f.containerState() == "complete/complete" {
				cancel()
			}
			return ctx.Err()
		}
		r := f.run(ctx, serving)
		if retry, ok := source.schedule.retries[containerUnit]; ok {
			t.Fatalf("a cancelled proof postponed the container: %+v", retry)
		}
		slot, err := budgeted(func() (store.ContainerCoverage, error) {
			return store.ReadContainerCoverage(t.Context(), f.root, source.container)
		})
		if err != nil || ctx.Err() == nil || slot.State != store.ContainerCovered || slot.ObservedAt == "" || f.coverage(f.core) != "complete" || r.publication != nil && r.publication.Header.UsageCoverage.State == "complete" || len(r.result.Usage.Issues) != 0 {
			t.Fatalf("slot %+v err %v, coverage %s, result %+v", slot, err, f.coverage(f.core), r.result.Usage)
		}
	})
}

// The second inventory can observe only one database. When both subsequently
// change after completion, the publication must respect both prior bounds.
func TestServingWithdrawsTwoContainers(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		ctx := t.Context()
		f := newBatchRounds(t)
		member, a := newBatchDatabase(t, sourceid.Claude)
		paged, b := newBatchDatabase(t, sourceid.OpenCode)
		f.databases = []*databaseSource{a, b}
		if serving {
			slices.Reverse(f.databases)
		}

		// Supply the inventory clock at acceptance, without editing stored times.
		observe := func(at time.Time) {
			t.Helper()
			r := newRound(f.home)
			r.registry, r.databases, r.inventoryID = batchRegistry(), f.databases, r.id
			dbs, err := r.captureDatabases(ctx, f.core, f.sessions)
			if err != nil {
				t.Fatal(err)
			}
			defer dbs.close()
			for _, db := range []*store.Store{f.core, f.sessions} {
				if err := r.acceptDomainInventory(ctx, db, nil, dbs, db == f.sessions, at); err != nil {
					t.Fatal(err)
				}
			}
			if err := dbs.scan(ctx, f.core, f.sessions, false); err != nil {
				t.Fatal(err)
			}
			for _, db := range []*store.Store{f.core, f.sessions} {
				if err := finishAcceptedInventory(ctx, db, r.inventoryID, dbs.partial(roundDomain(db == f.sessions))); err != nil {
					t.Fatal(err)
				}
			}
		}
		prior := time.Unix(1700000000, 0).UTC()
		later := prior.Add(500 * time.Millisecond)
		observe(prior)
		member.err = fs.ErrNotExist
		paged.staged = nil
		observe(later)
		member.err, paged.staged = nil, nil

		check := func() {
			t.Helper()
			for source, want := range map[*databaseSource]time.Time{a: prior, b: later} {
				reg, err := f.core.ReadContainerRegistration(ctx, source.container)
				if err != nil || reg.ObservedAt() != want.Format(time.RFC3339Nano) {
					t.Fatalf("%v observation %q, want %v, err %v", source.container, reg.ObservedAt(), want, err)
				}
			}
		}
		check()
		replaced := false
		replace := func(_ context.Context, point, _ string) error {
			if point == "container" && !replaced && f.containerState() == "complete/complete" {
				replaced = true
				member.object, paged.object = "new-member", "new-paged"
			}
			return nil
		}
		member.at, paged.at = replace, replace
		r := f.complete(serving)
		check()
		var withdrawn int
		if err := f.core.DB.QueryRow(`SELECT count(*) FROM inventory_containers WHERE inventory_id=? AND state='admitted'`, r.inventoryID).Scan(&withdrawn); err != nil || !replaced || withdrawn != 2 {
			t.Fatalf("replaced=%t withdrawn=%d err=%v", replaced, withdrawn, err)
		}
		header := f.published().Header
		if header.UsageCoverage.InventoryID != r.inventoryID || header.UsageCoverage.State != "partial" ||
			header.Freshness != "stale" || header.DataObservedThrough != prior.Format(time.RFC3339Nano) {
			t.Fatalf("withdrawn %d, prior %v and %v, published %+v", withdrawn, prior, later, header)
		}
	})
}

func TestWithdrawalBound(t *testing.T) {
	const (
		first = "2026-10-12T11:00:00.1Z"
		later = "2026-10-12T11:00:00.15Z"
		equal = "2026-10-12T12:00:00.100+01:00"
	)
	for _, tc := range []struct {
		times []string
		want  string
	}{
		{[]string{first, later}, first},
		{[]string{later, first}, first},
		{[]string{first, equal}, first},
		{[]string{equal, first}, equal},
		{[]string{"", later}, ""},
		{[]string{first, ""}, ""},
		{[]string{"invalid", first}, ""},
		{[]string{first, "invalid", later}, ""},
	} {
		var bound *desktop.WithdrawnObservation
		for _, at := range tc.times {
			bound = includeWithdrawal(bound, at)
		}
		if bound == nil || bound.ObservedAt != tc.want {
			t.Errorf("withdrawals %q: got %+v, want %q", tc.times, bound, tc.want)
		}
	}
}
