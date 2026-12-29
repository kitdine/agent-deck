package session

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
)

type Health struct {
	Present           bool
	FTSAvailable      bool
	Integrity         string
	UnreadableSources int
}

// CheckHealth reads the rebuildable session index without migrating it or
// changing its committed contents. Opening its WAL-mode SQLite database
// read-only may create 0600 -wal and -shm sidecars inside the 0700 state root:
// immutable=1 assumes the file cannot change and can yield incorrect results or
// SQLITE_CORRUPT during concurrent watcher or scanner writes, while
// nolock=1 could return a stale snapshot. busy_timeout matters for the same
// reason: a concurrent watcher or detached scanner can still hold a brief
// write lock while this reads, and without it SQLite fails immediately with
// SQLITE_BUSY -- callers such as agentdeck doctor treat that as a hard
// error -- instead of retrying briefly.
func CheckHealth(ctx context.Context, stateRoot string, full bool) (Health, error) {
	stateRoot, err := platform.GuardStateRoot(stateRoot)
	if err != nil {
		return Health{}, err
	}
	path := filepath.Join(stateRoot, "sessions.sqlite3")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return Health{Integrity: "not_requested"}, nil
	} else if err != nil {
		return Health{}, err
	}
	database, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return Health{}, err
	}
	defer database.Close()
	health := Health{Present: true, Integrity: "not_requested"}
	var count int
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='session_documents'").Scan(&count); err != nil {
		return Health{}, err
	}
	health.FTSAvailable = count == 1
	if full {
		if err = database.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&health.Integrity); err != nil {
			return Health{}, err
		}
		owned, ownedErr := logicalSessionOwnedColumn(ctx, database, "s")
		if ownedErr != nil {
			return Health{}, ownedErr
		}
		// A database source names no file.
		rows, queryErr := database.QueryContext(ctx, "SELECT source_path, identity FROM session_sources s WHERE NOT "+owned+" ORDER BY source_path")
		if queryErr != nil {
			return Health{}, queryErr
		}
		for rows.Next() {
			var sourcePath, identity string
			if err = rows.Scan(&sourcePath, &identity); err != nil {
				rows.Close()
				return Health{}, err
			}
			// Telemetry sessions are projected from the Core database and name no file.
			if ingest.IsAntigravitySourceIdentity(identity) || strings.HasPrefix(sourcePath, TelemetrySourcePrefix) {
				continue
			}
			file, openErr := os.Open(ingest.RolloutPhysicalPath(sourcePath, identity))
			if openErr != nil {
				health.UnreadableSources++
				continue
			}
			if closeErr := file.Close(); closeErr != nil {
				health.UnreadableSources++
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return Health{}, err
		}
		rows.Close()
	} else if health.FTSAvailable {
		health.Integrity = "ok"
	}
	return health, nil
}
