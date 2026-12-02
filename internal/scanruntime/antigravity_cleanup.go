package scanruntime

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"path/filepath"
	"slices"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Both stores are open under the scan lock. Stage the index deletion and the
// usage tombstone on one SQLite connection, then validate the native evidence
// immediately before commit. A restored file rolls both writes back.
type nativeCleanup struct {
	superseded         bool
	paths              []string
	retry              []string
	documents, removed int
}

func (c *nativeCleanup) withhold() {
	c.retry = c.paths
	c.paths = nil
}

func (c *nativeCleanup) resolve(ctx context.Context, home, stateRoot string, sessions *store.Store, inventory *usage.Inventory) (err error) {
	if len(c.paths) == 0 {
		return nil
	}
	proof := ingest.CaptureAntigravityDeletion(home)
	conn, err := sessions.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	core := url.URL{Scheme: "file", Path: filepath.Join(stateRoot, "agentdeck.sqlite3"), RawQuery: "mode=rw"}
	if _, err = conn.ExecContext(ctx, "ATTACH DATABASE ? AS removal_core", core.String()); err != nil {
		return err
	}
	defer func() {
		if _, detachErr := conn.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE removal_core"); detachErr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, detachErr)
		}
		if err != nil {
			c.retry = nil
		}
	}()
	resolved := make(map[string]bool, len(c.paths))
	for _, path := range c.paths {
		var documents, removed int
		gone, err := proof.Commit(ctx, conn, path, func(tx *sql.Tx) error {
			var err error
			documents, removed, err = session.DeleteAntigravitySource(ctx, tx, path)
			if err == nil {
				// All native copies share this logical key. Retain its usage
				// history as a settled tombstone, with no transfer to a peer.
				_, err = tx.ExecContext(ctx, "UPDATE removal_core.usage_source_files SET changed_at=-2 WHERE path=? AND changed_at>=0", path)
			}
			return err
		})
		if err != nil {
			return err
		}
		if !gone {
			c.retry = append(c.retry, path)
		} else {
			resolved[path] = true
			c.documents += documents
			c.removed += removed
		}
	}
	inventory.Removed = slices.DeleteFunc(inventory.Removed, func(path string) bool { return resolved[path] })
	c.paths = nil
	return nil
}
