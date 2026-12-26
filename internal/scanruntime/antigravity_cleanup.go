package scanruntime

import (
	"context"
	"database/sql"
	"slices"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Resolve provisional removals before either consumer starts. Each domain
// rechecks the same absence proof before its own guarded commit.
type nativeCleanup struct {
	superseded         bool
	paths              []string
	retry              []string
	documents, removed int
	usageFailures      *ingest.FailureCache
	sessionFailures    *ingest.FailureCache
}

func (c *nativeCleanup) withhold() {
	c.retry = c.paths
	c.paths = nil
}

func (c *nativeCleanup) resolve(ctx context.Context, home string, core, sessions *store.Store, round *store.AntigravityProofRound, inventory *usage.Inventory, metrics *ingest.Metrics) error {
	if len(c.paths) == 0 {
		return nil
	}
	proof := ingest.CaptureAntigravityDeletionWithMetrics(ctx, home, metrics)
	resolved := make(map[string]bool, len(c.paths))
	var retry []string
	for _, path := range c.paths {
		gone, err := retireNativeUsage(ctx, core.DB, path, proof, round)
		if err != nil {
			return err
		}
		if gone {
			c.usageFailures.Clear(path)
			var documents, removed int
			documents, removed, gone, err = session.DeleteAntigravitySourceWithRound(ctx, sessions.DB, path, proof, round)
			if err != nil {
				return err
			}
			c.documents += documents
			c.removed += removed
		}
		if !gone {
			retry = append(retry, path)
		} else {
			c.sessionFailures.Clear(path)
			resolved[path] = true
		}
	}
	inventory.Removed = slices.DeleteFunc(inventory.Removed, func(path string) bool { return resolved[path] })
	c.paths, c.retry = nil, retry
	return nil
}

// unverifiedBatch reports a batch that may not touch Antigravity sources.
var unverifiedBatch = (*store.AntigravityPublication).Unverified

// All copies share one logical key. Settle the tombstone without transferring
// historical usage to another copy, and revoke the proof in the same write.
func retireNativeUsage(ctx context.Context, db *sql.DB, path string, proof *ingest.AntigravityDeletionProof, round *store.AntigravityProofRound) (bool, error) {
	if !proof.Gone(path) {
		return false, ctx.Err()
	}
	p, err := round.Begin(ctx, ingest.AntigravityProofUsage, db, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		conn, err := db.Conn(ctx)
		if err != nil {
			return nil, nil, err
		}
		tx, err := conn.BeginTx(ctx, nil)
		return tx, func() { _ = conn.Close() }, err
	})
	if err != nil {
		return false, err
	}
	defer p.Rollback()
	if unverifiedBatch(p) {
		return false, nil
	}
	if err := p.Mark(path); err != nil {
		return false, err
	}
	if _, err := p.Tx.ExecContext(ctx, "UPDATE usage_source_files SET changed_at=-2,antigravity_proof=NULL WHERE path=? AND changed_at>=0", path); err != nil {
		return false, err
	}
	if !proof.Gone(path) {
		return false, ctx.Err()
	}
	err = p.Commit()
	return err == nil, err
}
