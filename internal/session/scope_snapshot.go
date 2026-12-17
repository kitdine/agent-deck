package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// SourceCopy is one indexed copy of a canonical session as the origin
// classifier sees it: the source's stable identity and generation, never its
// path or content.
type SourceCopy struct {
	Identity      string
	PrefixHash    string
	ParserVersion int64
	FirstAt       string
	BirthAliases  string
}

// IndexedSession is one visible canonical session with every indexed copy.
// Metadata is the copy List selects (highest priority, then source path).
type IndexedSession struct {
	Metadata
	Copies []SourceCopy
}

// IndexSnapshot is the visible session index read in one read transaction,
// together with the session side of the serving generation vector captured in
// that same transaction.
//
// Its read dependencies are session_index_generation, serving_generation,
// session_metadata, session_sources and, for a search, session_documents.
// session_metadata and session_sources advance serving_generation.revision on
// every INSERT/UPDATE/DELETE through their triggers; exclusions are applied
// by deleting rows, so session_exclusions changes reach the same triggers.
// session_documents is an FTS5 table and carries no trigger, nor does its
// content shadow table (see the store's serving storage). Every statement of
// this package that inserts, rewrites or deletes documents advances the same
// revision itself in the writing transaction; direct SQL that bypasses the
// package does not, and is not a supported way to write searchable text.
type IndexSnapshot struct {
	Epoch    int64
	Revision int64
	Sessions []IndexedSession
	// Documents are the search matches of every visible session, in Search
	// order. It is nil when no query was given.
	Documents   []Document
	treeSources []treeEvidence
}

// ErrIndexGenerationMissing reports an index without serving generation state.
var ErrIndexGenerationMissing = errors.New("session index generation is missing")

// ReadIndexSnapshot reads the visible index, with the same canonical
// selection and order as List, in one read-only transaction. A non-empty
// query also returns Search's matches from the same transaction.
func ReadIndexSnapshot(ctx context.Context, db *sql.DB, query string) (IndexSnapshot, error) {
	var snapshot IndexSnapshot
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot, err
	}
	defer tx.Rollback()
	// The first statement fixes the WAL snapshot every later read sees.
	err = tx.QueryRowContext(ctx, `SELECT e.epoch,g.revision FROM session_index_generation e JOIN serving_generation g ON g.singleton=e.singleton WHERE e.singleton=1`).Scan(&snapshot.Epoch, &snapshot.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, ErrIndexGenerationMissing
	}
	if err != nil {
		return snapshot, err
	}
	values, err := metadataRows(ctx, tx, "")
	if err != nil {
		return snapshot, err
	}
	index := make(map[[2]string]int, len(values))
	for _, m := range values {
		index[[2]string{m.Client, m.SessionID}] = len(snapshot.Sessions)
		snapshot.Sessions = append(snapshot.Sessions, IndexedSession{Metadata: m})
	}
	previous, err := optionalColumns(ctx, tx, "previous_first_at", "record_facts", "parent_id")
	if err != nil {
		return snapshot, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(m.client,''),COALESCE(m.session_id,''),s.source_path,s.identity,s.prefix_hash,
COALESCE(m.parser_version,0),COALESCE(m.first_at,''),s.parser_version,s.size,s.modified_at,s.changed_at,`+previous+`
FROM session_sources s LEFT JOIN session_metadata m ON s.source_path=m.source_path
ORDER BY m.client,m.session_id,s.identity,s.prefix_hash,m.parser_version,m.first_at`)
	if err != nil {
		return snapshot, err
	}
	for rows.Next() {
		var client, id, path string
		var aliases, parent sql.NullString
		var facts sql.NullInt64
		var copy SourceCopy
		var evidence treeEvidence
		var sourceVersion int64
		if err = rows.Scan(&client, &id, &path, &copy.Identity, &copy.PrefixHash, &copy.ParserVersion, &copy.FirstAt,
			&sourceVersion, &evidence.size, &evidence.modified, &evidence.changed, &aliases, &facts, &parent); err != nil {
			rows.Close()
			return snapshot, err
		}
		if client == "codex" || client == "" && sourceVersion >= CodexTreeParserVersion {
			evidence.key = TreeKey{client, id}
			evidence.path, evidence.identity, evidence.prefix = path, copy.Identity, copy.PrefixHash
			evidence.indexRole(sourceVersion, RecordFacts(facts.Int64), parent.String)
			snapshot.treeSources = append(snapshot.treeSources, evidence)
		}
		copy.BirthAliases = aliases.String
		copy.Identity, copy.PrefixHash = ingest.SessionOriginGeneration(copy.Identity, copy.PrefixHash)
		if position, ok := index[[2]string{client, id}]; ok {
			snapshot.Sessions[position].Copies = append(snapshot.Sessions[position].Copies, copy)
		}
	}
	if err = rows.Close(); err != nil {
		return snapshot, err
	}
	if query == "" {
		return snapshot, tx.Commit()
	}
	if strings.TrimSpace(query) == "" {
		return snapshot, errors.New("search query is required")
	}
	snapshot.Documents, err = searchDocuments(ctx, tx, query)
	if err != nil {
		return snapshot, err
	}
	return snapshot, tx.Commit()
}

type documentQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func searchDocuments(ctx context.Context, q documentQueryer, query string) ([]Document, error) {
	rows, err := q.QueryContext(ctx, searchSQL, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Document, 0)
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.Client, &d.SessionID, &d.EventAt, &d.Kind, &d.Text); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ResolveProjects sets the project of every session in the snapshot.
func (s IndexSnapshot) ResolveProjects(home, observerDir string) {
	values := make([]*Metadata, 0, len(s.Sessions))
	for i := range s.Sessions {
		values = append(values, &s.Sessions[i].Metadata)
	}
	ResolveProjects(home, observerDir, values)
}
