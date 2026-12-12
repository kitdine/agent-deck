package store

import (
	"database/sql/driver"
	"os"
	"path/filepath"

	"github.com/kitdine/agent-deck/internal/ingest"
	"modernc.org/sqlite"
)

// sqliteMain is captured at physical driver.Open, never at pool checkout.
// SQLite owns the file descriptors. Opening and closing another descriptor
// here could release the process's POSIX locks on the database.
type sqliteMain struct {
	path      string
	dir, file os.FileInfo
}

func observeSQLiteMain(path string) sqliteMain {
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() {
		return sqliteMain{}
	}
	file, err := os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() {
		return sqliteMain{}
	}
	return sqliteMain{path, dir, file}
}

func (m sqliteMain) same(other sqliteMain) bool {
	return m.path != "" && m.path == other.path && os.SameFile(m.dir, other.dir) && os.SameFile(m.file, other.file)
}

// Also reject observed changes during Open itself, including a rename back
// to the original name. Later writes to the same file are expected.
func unchangedDuringOpen(before, after os.FileInfo) bool {
	_, a, ok := ingest.FileGeneration(before)
	_, b, stable := ingest.FileGeneration(after)
	return ok && stable && a != 0 && a == b
}

// Preserve the driver's database/sql interfaces and the raw connection
// methods used by hooks and online backup. An unknown driver gets no proof.
type sqliteDriverConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
	sqlite.HookRegisterer
	sqlite.FileControl
	sqlite.DBStatus
	NewBackup(string) (*sqlite.Backup, error)
}

type proofConn struct {
	sqliteDriverConn
	main    sqliteMain
	discard bool
}

func openProofConn(base driver.Driver, dsn, path string) (driver.Conn, error) {
	before := observeSQLiteMain(path)
	raw, err := base.Open(dsn)
	if err != nil {
		return nil, err
	}
	conn, ok := raw.(sqliteDriverConn)
	if !ok {
		return raw, nil
	}
	after := observeSQLiteMain(path)
	c := &proofConn{sqliteDriverConn: conn}
	if before.same(after) && unchangedDuringOpen(before.dir, after.dir) && unchangedDuringOpen(before.file, after.file) {
		c.main = before
	}
	return c, nil
}

// database/sql checks this option on the very connection executing the
// statement, including inside *sql.Tx (which has no Raw method). No SQL
// parameter, TEMP object or second checkout carries the identity.
func (c *proofConn) CheckNamedValue(v *driver.NamedValue) error {
	want, ok := v.Value.(sqliteMain)
	if !ok {
		return driver.ErrSkip
	}
	if !c.main.same(want) {
		// Retire a displaced connection on release, after rollback. Do not
		// poison another store's healthy connection on a wrong callback.
		if c.main.path == "" || c.main.path == want.path {
			c.discard = true
		}
		return ErrAntigravityProofUnavailable
	}
	return driver.ErrRemoveArgument
}

func (c *proofConn) IsValid() bool {
	return !c.discard && c.sqliteDriverConn.IsValid()
}
