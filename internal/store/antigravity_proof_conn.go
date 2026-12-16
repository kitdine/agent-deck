package store

import (
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"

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

// holds reports whether dev and ino are those of the observed database file.
func (m sqliteMain) holds(dev, ino uint64) bool {
	d, i, ok := fileNumbers(m.file)
	return ok && d == dev && i == ino
}

// errProofUnverifiable is a connection nothing can be said about: the driver
// did not tell which file it opened. It is not a connection to another file,
// which keeps being refused outright.
var errProofUnverifiable = fmt.Errorf("%w: connection identity unknown", ErrAntigravityProofUnavailable)

var mainOpened = openedMain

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
	main         sqliteMain
	unverifiable bool
	discard      bool
}

// A connection gets a proof identity only for the file it really holds open:
// that file must be the one at path before and after the Open, in the same
// root. Devices and inodes alone decide, so writes to the root or to the
// database, which move change times all through an import, never matter.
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
	c := &proofConn{sqliteDriverConn: conn}
	dev, ino, known := mainOpened(conn)
	if !known {
		c.unverifiable = true
		return c, nil
	}
	if before.same(observeSQLiteMain(path)) && before.holds(dev, ino) {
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
	if c.unverifiable {
		c.discard = true
		return errProofUnverifiable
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
