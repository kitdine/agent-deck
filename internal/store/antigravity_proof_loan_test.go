package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"modernc.org/sqlite"
)

// The peer rows come from the reader and codec. At this layer the domain
// declares its dependency; use a marker in the same transaction to observe
// rollback independently of parsing and proof construction.
func TestAntigravityProofCoordinationLoanFailure(t *testing.T) {
	const usage, session = ingest.AntigravityProofUsage, ingest.AntigravityProofSession
	for _, tc := range []struct {
		name, table      string
		borrower, lender ingest.AntigravityProofDomain
	}{
		{"usage", "usage_source_files", usage, session},
		{"session", "session_sources", session, usage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCoordinationFixture(t)
			f.seed(t, tc.borrower)
			f.seed(t, tc.lender)
			ctx := t.Context()
			db := f.round.Store(tc.borrower).db
			failures := f.access.UsageFailures
			if tc.lender == session {
				failures = f.access.SessionFailures
			}
			peer := f.round.Store(tc.lender)
			selectRow := peer.selectRow
			reads := 0
			peer.selectRow = func(ctx context.Context, conn *sql.Conn, key ingest.AntigravityProofSource) *sql.Row {
				reads++
				return selectRow(ctx, conn, key)
			}
			prepare := func() *AntigravityProofCandidate { return f.round.Prepare(ctx, tc.borrower, f.src) }
			candidate := prepare()
			if candidate.Lender() == nil {
				t.Fatal("missing healthy peer")
			}
			p, err := candidate.BeginBorrow(ctx, db, beginCoordinationTx)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Rollback()
			if _, err := p.Tx.Exec("UPDATE " + tc.table + " SET modified_at=71"); err != nil {
				t.Fatal(err)
			}
			other, err := f.round.Begin(ctx, tc.lender, peer.db, beginCoordinationTx)
			if err != nil {
				t.Fatal(err)
			}
			busy := other.Mark(f.src.Path)
			if err := other.Rollback(); err != nil || !errors.Is(busy, ErrAntigravityProofBusy) {
				t.Fatalf("peer mark=%v, rollback=%v", busy, err)
			}
			failure := ingest.SourceFailure(f.src, busy)
			f.round.RememberFailure(failures, f.src, failure, f.root, false)
			if candidate.Lender() != nil || candidate.Target() == nil {
				t.Error("failure after the second observation must revoke lending only")
			}
			if err := p.Commit(); !errors.Is(err, ErrAntigravityProofUnavailable) {
				t.Errorf("loan committed after peer failure: %v", err)
			}
			f.idle(t)
			var modified int
			if err := db.QueryRow("SELECT modified_at FROM " + tc.table).Scan(&modified); err != nil || modified != 0 {
				t.Fatalf("expected rollback, modified_at=%d, err=%v", modified, err)
			}
			if reads != 2 {
				t.Fatalf("borrow required %d peer reads", reads)
			}
			if bad, err := prepare().BeginBorrow(ctx, db, beginCoordinationTx); bad != nil || !errors.Is(err, ErrAntigravityProofUnavailable) {
				t.Fatalf("failed lender admitted: %v", err)
			}
			// The same failed P remains a replacement target. A fresh failure
			// in the same window must not veto the independent rewrite.
			target := prepare()
			if target.Target() == nil || target.Lender() != nil {
				t.Fatal("failed source must be usable only as a target")
			}
			independent, err := target.Begin(ctx, db, beginCoordinationTx)
			if err != nil {
				t.Fatal(err)
			}
			defer independent.Rollback()
			if _, err := independent.Tx.Exec("UPDATE " + tc.table + " SET modified_at=72"); err != nil {
				t.Fatal(err)
			}
			f.round.RememberFailure(failures, f.src, failure, f.root, true)
			if err := independent.Commit(); err != nil {
				t.Fatalf("independent replacement: %v", err)
			}
			f.idle(t)
			failures.Clear(f.src.Path)
			if target.Lender() != nil {
				t.Fatal("clear upgraded a previously ineligible observation")
			}
			retry := prepare()
			if retry.Lender() == nil {
				t.Fatal("fresh attempt did not recover")
			}
			before := reads
			testLoanCommitFirst(t, f, retry, failures, db, tc.table)
			if reads != before+1 {
				t.Fatal("loan commit reopened the peer database")
			}
			f.idle(t)
			if after := prepare(); after.Target() == nil || after.Lender() != nil {
				t.Fatal("later failure did not prevent the next loan")
			}
		})
	}
}

func testLoanCommitFirst(t *testing.T, f *coordinationFixture, candidate *AntigravityProofCandidate, failures *ingest.FailureCache, db *sql.DB, table string) {
	t.Helper()
	ctx := t.Context()
	entered, resume := make(chan struct{}), make(chan struct{})
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Raw(func(raw any) error {
		raw.(sqlite.HookRegisterer).RegisterCommitHook(func() int32 {
			close(entered)
			<-resume
			return 0
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := candidate.BeginBorrow(ctx, db, func(ctx context.Context, _ *sql.DB) (*sql.Tx, func(), error) {
		tx, err := conn.BeginTx(ctx, nil)
		return tx, func() {
			_ = conn.Raw(func(raw any) error {
				raw.(sqlite.HookRegisterer).RegisterCommitHook(nil)
				return nil
			})
			_ = conn.Close()
		}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	if _, err := p.Tx.Exec("UPDATE " + table + " SET modified_at=73 WHERE modified_at=72"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Commit() }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("missed SQLite commit barrier: %v", err)
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatalf("commit did not reach SQLite: %v", <-done)
	}
	// Observe the exact lock in the registry while inside SQLite; scheduling
	// the failure goroutine late must not hide a check-then-commit race.
	r := f.round
	r.mu.Lock()
	guard := r.failures[proofFailureKey{failures, f.src.Path}]
	r.mu.Unlock()
	if guard == nil {
		t.Error("unprotected loan commit")
	} else if guard.commit.TryLock() {
		guard.commit.Unlock()
		t.Error("registration could enter during SQLite commit")
	}
	remember := func(src ingest.Source) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			r.RememberFailure(failures, src, ingest.SourceFailure(src, ErrAntigravityProofBusy), f.root, true)
			close(done)
		}()
		return done
	}
	same := remember(f.src)
	other := f.src
	other.Path += ".other"
	unrelated := remember(other)
	select {
	case <-unrelated:
		if !failures.NeedsReplay(other.Path) || failures.NeedsReplay(f.src.Path) {
			t.Error("registration serialized the wrong source")
		}
	case <-time.After(5 * time.Second):
		t.Error("unrelated source blocked by loan")
	}
	close(resume)
	if err := <-done; err != nil {
		t.Error(err)
	}
	<-unrelated
	<-same
	var modified int
	if err := db.QueryRow("SELECT modified_at FROM " + table).Scan(&modified); err != nil || modified != 73 || !failures.NeedsReplay(f.src.Path) {
		t.Fatalf("first commit or subsequent failure missing: modified_at=%d err=%v", modified, err)
	}
}

type loanFailureBarrier struct {
	once            sync.Once
	entered, resume chan struct{}
}

func (*loanFailureBarrier) Error() string { return "pending registration" }

// FailureCache.Remember classifies the cause before taking its map lock.
func (e *loanFailureBarrier) As(any) bool {
	e.once.Do(func() { close(e.entered); <-e.resume })
	return false
}

func TestAntigravityProofCoordinationLoanRelease(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	ctx := t.Context()
	cache := f.access.SessionFailures
	begin := func(ctx context.Context, start AntigravityBegin) (*AntigravityPublication, error) {
		c := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
		return c.BeginBorrow(ctx, f.core.DB, start)
	}
	if _, err := begin(ctx, nil); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("nil transaction starter: %v", err)
	}
	f.idle(t)
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := begin(cancelled, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := p.Commit(); err == nil {
		t.Fatal("cancelled loan committed")
	}
	f.idle(t)
	p, err = begin(ctx, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.idle(t)
	p, err = begin(ctx, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	barrier := &loanFailureBarrier{entered: make(chan struct{}), resume: make(chan struct{})}
	registered := make(chan struct{})
	go func() {
		cause := &ingest.SourceReadError{Client: f.src.Client, Path: f.src.Path, Err: barrier}
		f.round.RememberFailure(cache, f.src, cause, f.root, true)
		close(registered)
	}()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		close(barrier.resume)
		t.Fatal("missing failure barrier")
	}
	done := make(chan error, 1)
	go func() { done <- p.Commit() }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrAntigravityProofUnavailable) {
			t.Errorf("commit during registration: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(barrier.resume)
		t.Fatalf("transaction waited for registration: %v", <-done)
	}
	close(barrier.resume)
	<-registered
	f.idle(t)
	if !cache.NeedsReplay(f.src.Path) {
		t.Fatal("lost pending failure")
	}
	cache.Clear(f.src.Path)
	p, err = begin(ctx, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	f.idle(t)
}
