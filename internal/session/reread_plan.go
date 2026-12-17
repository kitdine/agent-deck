package session

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
)

const (
	maxRereadPaths      = 32_768
	maxRereadPathBytes  = 8 << 20
	maxRereadRowIDs     = 1_000_000
	maxRereadSourceRows = 16_384
)

// RereadRound shares a plan across sequential session batches on one database.
// The caller closes it before running any end-of-round maintenance.
type RereadRound struct {
	db   *sql.DB
	plan sessionRereadPlan
}

func NewRereadRound(db *sql.DB, sources []ingest.Source) *RereadRound {
	r := &RereadRound{db: db}
	if len(sources) < 3 || len(sources) > maxRereadPaths || db.Stats().MaxOpenConnections == 1 {
		r.plan.disabled = true
		return r
	}
	r.plan.roundSources, r.plan.rowLimit = sources, maxRereadRowIDs
	return r
}

func (r *RereadRound) Close() {
	if r != nil {
		r.plan.close()
		r.plan.roundSources, r.db = nil, nil
	}
}

func (r *RereadRound) writerPlan(db *sql.DB) *sessionRereadPlan {
	if r == nil || r.db != db {
		return nil
	}
	return &r.plan
}

// sessionRereadPlan belongs to the ordered writer for one scan round. SQLite's
// data_version compares observations on the same physical connection and
// ignores that connection's own commits. The writer discards every path it
// touches before making changes, including both ends of a move.
type sessionRereadPlan struct {
	roundSources []ingest.Source
	conn         *sql.Conn
	pending      []source
	version      int64
	rows         map[string][]int64
	fallbacks    [2]string
	rowLimit     int
	disabled     bool
	committing   bool
}

func (update sourceUpdate) rereadsDocuments() bool {
	return update.writeState && !update.newSource && !update.appendOnly && update.movedFrom == ""
}

func (p *sessionRereadPlan) ready(update sourceUpdate) bool {
	return p != nil && !p.disabled && p.rows == nil && p.pending == nil && update.rereadsDocuments() &&
		p.fallbacks[1] != "" && update.path != p.fallbacks[0] && update.path != p.fallbacks[1]
}

// Count distinct ordinary path deletes only while waiting for a new plan.
// The source that discovered an invalid plan can itself be the first.
func (p *sessionRereadPlan) recordFallback(update sourceUpdate) {
	if p == nil || p.disabled || p.rows != nil || p.pending != nil || !update.rereadsDocuments() ||
		update.path == p.fallbacks[0] || update.path == p.fallbacks[1] {
		return
	}
	if p.fallbacks[0] == "" {
		p.fallbacks[0] = update.path
	} else if p.fallbacks[1] == "" {
		p.fallbacks[1] = update.path
	}
}

func (p *sessionRereadPlan) arm(ctx context.Context, db *sql.DB, paths []source) {
	p.close()
	conn, err := db.Conn(ctx)
	if err != nil {
		p.fallbacks = [2]string{}
		return
	}
	p.conn, p.pending = conn, paths
}

func (w *sessionWriter) armRereads(update sourceUpdate, remaining []source) error {
	if !w.rereads.ready(update) {
		return nil
	}
	if err := w.commit(); err != nil {
		return err
	}
	if w.rereads.ready(update) {
		w.rereads.arm(w.ctx, w.db, remaining)
	}
	return nil
}

// Sample at the first replacement with the writer already reserved. This
// traversal pays for that source's path delete: a competing commit cannot
// invalidate the result between collection and its first use.
func (p *sessionRereadPlan) sample(ctx context.Context, executor sessionExecutor, update sourceUpdate) {
	if p == nil || p.pending == nil || !update.rereadsDocuments() {
		return
	}
	paths := p.pending
	p.pending = nil
	pathCount := len(paths)
	if p.roundSources != nil {
		pathCount = len(p.roundSources)
	}
	p.rows = make(map[string][]int64, pathCount)
	var pathBytes int
	for i := range pathCount {
		var path string
		if p.roundSources != nil {
			path = p.roundSources[i].Path
		} else {
			path = paths[i].path
		}
		if _, found := p.rows[path]; found {
			continue
		}
		pathBytes += len(path)
		if len(p.rows) == maxRereadPaths || pathBytes > maxRereadPathBytes {
			p.rows, p.disabled = nil, true
			return
		}
		// A known empty source can also avoid the full-table delete.
		p.rows[path] = []int64{}
	}
	finish := perftrace.Tx("session", "reread_plan")
	valid, err := p.collect(ctx, executor)
	finish(err)
	if err != nil || !valid || p.rows[update.path] == nil {
		p.rows, p.disabled = nil, true
	}
}

func (p *sessionRereadPlan) collect(ctx context.Context, executor sessionExecutor) (bool, error) {
	if err := executor.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&p.version); err != nil {
		return false, err
	}
	rows, err := executor.QueryContext(ctx, "SELECT rowid,source_path FROM session_documents")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return false, err
		}
		ids, included := p.rows[path]
		if !included {
			continue
		}
		if len(ids) == maxRereadSourceRows {
			delete(p.rows, path)
			continue
		}
		if count == p.rowLimit {
			return false, nil
		}
		p.rows[path] = append(ids, id)
		count++
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	var version int64
	err = executor.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&version)
	return version == p.version, err
}

func (p *sessionRereadPlan) begin(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
	if p.conn == nil {
		// The proof guard may retry after releasing a rejected connection.
		return beginSessionPublication(ctx, db)
	}
	tx, err := beginSessionPublicationOnConn(ctx, p.conn)
	if err != nil {
		p.close()
		if errors.Is(err, sql.ErrConnDone) || errors.Is(err, driver.ErrBadConn) {
			return beginSessionPublication(ctx, db)
		}
		return nil, nil, err
	}
	// Keep the scan's private connection only across healthy commits. A
	// rejection, rollback, cancellation or invalidated plan releases it.
	return tx, func() {
		if !p.committing || ctx.Err() != nil || p.rows == nil && p.pending == nil {
			p.close()
		}
	}, nil
}

// Verify after reserving the SQLite writer. No other connection can change
// these rows before publication, even if it bypasses serving revisions.
func (p *sessionRereadPlan) verify(ctx context.Context, tx *sql.Tx) {
	if p == nil || p.rows == nil {
		return
	}
	var version int64
	if err := tx.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&version); err != nil || version != p.version {
		p.rows = nil
		p.fallbacks = [2]string{}
	}
}

func (p *sessionRereadPlan) take(update sourceUpdate) []int64 {
	if p == nil || !update.writeState && update.movedFrom == "" {
		return nil
	}
	ids := p.rows[update.path]
	delete(p.rows, update.path)
	if update.movedFrom != "" {
		delete(p.rows, update.movedFrom)
		return nil
	}
	return ids
}

func (p *sessionRereadPlan) close() {
	if p != nil && p.conn != nil {
		_ = p.conn.Close()
		if p.rows != nil || p.pending != nil {
			p.fallbacks = [2]string{}
		}
		p.conn, p.rows, p.pending = nil, nil, nil
	}
}
