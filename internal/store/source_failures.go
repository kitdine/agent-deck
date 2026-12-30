package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"

	"github.com/kitdine/agent-deck/internal/ingest"
)

const scanFailureSetting = "scan.source_failures."

// DatabaseFailures has the failures of database containers, by slot. They are
// no failures of a source file, which its generation can clear: every scan
// reads a container again.
const DatabaseFailures = "database"

func (s *Store) LoadSourceFailures(ctx context.Context, consumer string) (*ingest.FailureCache, error) {
	failures, err := s.sourceFailures(ctx, consumer)
	if err != nil {
		return nil, err
	}
	return ingest.NewFailureCache(failures), nil
}

func (s *Store) sourceFailures(ctx context.Context, consumer string) (map[string]ingest.FailedGeneration, error) {
	raw, found, err := s.Setting(ctx, scanFailureSetting+consumer)
	if err != nil || !found {
		return nil, err
	}
	// The memory only avoids repeated decoding. Damaged content is dropped, and
	// the next scan records the failures it finds again.
	var failures map[string]ingest.FailedGeneration
	if json.Unmarshal([]byte(raw), &failures) != nil {
		return nil, nil
	}
	for path, failure := range failures {
		if failure.Generation == "" || failure.Issue.Reason == "" {
			delete(failures, path)
		}
	}
	return failures, nil
}

func (s *Store) SaveSourceFailures(ctx context.Context, consumer string, cache *ingest.FailureCache, sources []ingest.Source) (err error) {
	failures := cache.SnapshotForSave(sources)
	defer func() {
		if err == nil {
			cache.SourceFailuresSaved()
		}
	}()
	key := scanFailureSetting + consumer
	if len(failures) == 0 {
		return s.DeleteSetting(ctx, key)
	}
	raw, err := json.Marshal(failures)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, key, string(raw))
}

// SaveDatabaseFailure records why the latest scan could not read a database
// container, or with a nil failure that it could.
func (s *Store) SaveDatabaseFailure(ctx context.Context, container ingest.Container, failure error, home string) error {
	failures, err := s.sourceFailures(ctx, DatabaseFailures)
	if err != nil {
		return err
	}
	previous, found := failures[container.Slot]
	key := scanFailureSetting + DatabaseFailures
	if issues := ingest.SourceIssues(failure, home); len(issues) == 0 {
		if !found {
			return nil
		}
		if delete(failures, container.Slot); len(failures) == 0 {
			return s.DeleteSetting(ctx, key)
		}
	} else {
		next := ingest.FailedGeneration{Generation: "container", Issue: issues[0], Retry: ingest.NeedsRetry(failure)}
		if found && previous == next {
			return nil
		}
		if failures == nil {
			failures = map[string]ingest.FailedGeneration{}
		}
		failures[container.Slot] = next
	}
	raw, err := json.Marshal(failures)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, key, string(raw))
}

func (s *Store) SourceIssues(ctx context.Context) ([]ingest.SourceIssue, error) {
	seen := make(map[ingest.SourceIssue]bool)
	var issues []ingest.SourceIssue
	for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession, DatabaseFailures} {
		failures, err := s.sourceFailures(ctx, consumer)
		if err != nil {
			return nil, err
		}
		for _, failure := range failures {
			if !seen[failure.Issue] {
				issues = append(issues, failure.Issue)
				seen[failure.Issue] = true
			}
		}
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].String() < issues[j].String() })
	return issues, nil
}

// MarkInventorySourceFailures records which known sources could not publish.
// The inventory's committed count keeps excluding them.
func (s *Store) MarkInventorySourceFailures(ctx context.Context, id string, scanErr error) error {
	for _, failure := range ingest.SourceFailures(scanErr) {
		if _, err := s.DB.ExecContext(ctx, `UPDATE source_domain_checkpoints SET state='failed' WHERE inventory_id=? AND source_path=? AND state='pending'`, id, failure.Path); err != nil {
			return err
		}
	}
	return nil
}

// KnownSources lists the sources that either index of a state root knows. An
// index that cannot be read adds nothing.
func KnownSources(ctx context.Context, stateRoot string) []string {
	var known []string
	for _, index := range []struct {
		open  func(context.Context, string) (*Store, error)
		paths string
	}{
		{OpenReadOnly, `SELECT path FROM usage_source_files WHERE changed_at>=0`},
		{OpenSessionsReadOnly, `SELECT source_path FROM session_sources`},
	} {
		if db, err := index.open(ctx, stateRoot); err == nil {
			paths, _ := queryStrings(ctx, db.DB, index.paths)
			known = append(known, paths...)
			_ = db.Close()
		}
	}
	return known
}

// KnownSources lists the known sources of the state root of s.
func (s *Store) KnownSources(ctx context.Context) []string {
	return KnownSources(ctx, filepath.Dir(s.path))
}
