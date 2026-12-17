package session

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"

	"github.com/kitdine/agent-deck/internal/perftrace"
)

const (
	maxRereadPaths      = 32_768
	maxRereadPathBytes  = 8 << 20
	maxRereadRowIDs     = 1_000_000
	maxRereadSourceRows = 16_384
)

// sessionRereadPlan belongs to the ordered writer for one scan. SQLite's
// data_version compares observations on the same physical connection and
// ignores that connection's own commits. The writer discards every path it
// touches before making changes, including both ends of a move.
type sessionRereadPlan struct {
	conn       *sql.Conn
	version    int64
	rows       map[string][]int64
	committing bool
}

func captureSessionRereads(ctx context.Context, db *sql.DB, paths []source, rowLimit int) *sessionRereadPlan {
	plan := &sessionRereadPlan{rows: make(map[string][]int64, len(paths))}
	var pathBytes int
	for _, src := range paths {
		if _, found := plan.rows[src.path]; found {
			continue
		}
		pathBytes += len(src.path)
		if len(plan.rows) == maxRereadPaths || pathBytes > maxRereadPathBytes {
			return nil
		}
		// A known empty source can also avoid the full-table delete.
		plan.rows[src.path] = []int64{}
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil
	}
	plan.conn = conn
	finish := perftrace.Tx("session", "reread_plan")
	valid, err := plan.collect(ctx, rowLimit)
	finish(err)
	if err != nil || !valid {
		plan.close()
		return nil
	}
	return plan
}

func (p *sessionRereadPlan) collect(ctx context.Context, limit int) (bool, error) {
	if err := p.conn.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&p.version); err != nil {
		return false, err
	}
	rows, err := p.conn.QueryContext(ctx, "SELECT rowid,source_path FROM session_documents")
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
		if count == limit {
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
	err = p.conn.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&version)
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
		if !p.committing || ctx.Err() != nil || p.rows == nil {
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
		p.conn, p.rows = nil, nil
	}
}
