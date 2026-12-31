//go:build darwin || linux

package store

import (
	"database/sql"
	"database/sql/driver"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store/storetest"
)

func TestFaultVFSPreservesMainFileProof(t *testing.T) {
	dir := t.TempDir()
	name := "proof.sqlite3"
	vfs := storetest.RegisterFaultVFS(t, dir, name)
	db, err := sql.Open("sqlite", vfs.DSN(url.Values{"mode": {"rwc"}}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := fileNumbers(info)
	if !ok {
		t.Fatal("stat did not identify the fixture")
	}
	if err := conn.Raw(func(raw any) error {
		gotDev, gotIno, ok := openedMain(raw.(driver.Conn))
		if !ok || gotDev != dev || gotIno != ino {
			t.Errorf("wrapped VFS proof (%d,%d, ok=%t), want (%d,%d)", gotDev, gotIno, ok, dev, ino)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
