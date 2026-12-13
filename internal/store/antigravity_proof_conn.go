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
	a, ok := changeTime(before)
	b, stable := changeTime(after)
	return ok && stable && a == b
}

func changeTime(info os.FileInfo) (int64, bool) {
	_, at, ok := ingest.FileGeneration(info)
	return at, ok && at != 0
}

// changedDuringOpen reports an Open that kept the same root and file but whose
// change times moved, so it cannot be verified. Any create, rename or delete in
// the root and any checkpoint of the file does that; so would a rename away and
// back. None of these makes the database itself unusable.
func changedDuringOpen(before, after sqliteMain) bool {
	if !before.same(after) {
		return false
	}
	for _, info := range []os.FileInfo{before.dir, after.dir, before.file, after.file} {
		if _, ok := changeTime(info); !ok {
			return false
		}
	}
	return !unchangedDuringOpen(before.dir, after.dir) || !unchangedDuringOpen(before.file, after.file)
}

// proofOpenAttempts bounds the physical opens one Connect may spend on Opens
// that cannot be verified. The last such connection is still returned, without
// a proof identity, exactly as before.
const proofOpenAttempts = 4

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

// A change time only says whether this Open can be verified. Normal writes in
// the root and checkpoints move it, so close an unverifiable connection before
// any use and open a fresh one, which must pass the same check on its own. An
// observed replacement, a missing or unknown identity, or the last attempt
// yields a connection without proof identity, never a retried pass.
func openProofConn(base driver.Driver, dsn, path string) (driver.Conn, error) {
	for attempt := 1; ; attempt++ {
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
			return c, nil
		}
		if attempt >= proofOpenAttempts || !changedDuringOpen(before, after) {
			return c, nil
		}
		if err := conn.Close(); err != nil {
			return nil, err
		}
	}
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
