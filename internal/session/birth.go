package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

// BirthAliases decodes the bounded history of one source copy. Old indexes
// used a single timestamp or a replacement marker ("!").
func BirthAliases(stored string) []string {
	if stored == "" || stored == "!" {
		return nil
	}
	if stored[0] != '[' {
		return []string{stored}
	}
	var aliases []string
	if json.Unmarshal([]byte(stored), &aliases) != nil {
		return nil
	}
	return aliases
}

func correctedAliases(stored, old, current string) string {
	if old == current {
		return stored
	}
	aliases := BirthAliases(stored)
	if previous := slices.Index(aliases, old); previous >= 0 {
		aliases = slices.Delete(aliases, previous, previous+1)
	}
	aliases = append(aliases, old)
	encoded, _ := json.Marshal(aliases[max(0, len(aliases)-8):])
	return string(encoded)
}

type replacedBirth struct {
	path, client, sessionID, firstAt, aliases string
}

func replacedBirths(ctx context.Context, executor sessionExecutor, path string) ([]replacedBirth, error) {
	rows, err := executor.QueryContext(ctx, `SELECT source_path,client,session_id,first_at,previous_first_at FROM session_metadata WHERE source_path=?`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []replacedBirth
	for rows.Next() {
		var item replacedBirth
		if err := rows.Scan(&item.path, &item.client, &item.sessionID, &item.firstAt, &item.aliases); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func markCorrectedBirths(ctx context.Context, executor sessionExecutor, replaced []replacedBirth) error {
	for _, item := range replaced {
		var current, stored string
		err := executor.QueryRowContext(ctx, `SELECT first_at,previous_first_at FROM session_metadata WHERE source_path=? AND client=? AND session_id=?`,
			item.path, item.client, item.sessionID).Scan(&current, &stored)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if aliases := correctedAliases(item.aliases, item.firstAt, current); aliases != stored {
			if _, err := executor.ExecContext(ctx, `UPDATE session_metadata SET previous_first_at=? WHERE source_path=? AND client=? AND session_id=?`,
				aliases, item.path, item.client, item.sessionID); err != nil {
				return err
			}
		}
	}
	return nil
}

// keepRebuiltBirths copies the history only from sources that still contain
// the previously indexed head and tail at their original decoded offsets.
func keepRebuiltBirths(ctx context.Context, db *sql.DB, tx *sql.Tx, rebuilt map[string]bool) error {
	rows, err := db.QueryContext(ctx, `SELECT m.source_path,m.client,m.session_id,m.first_at,m.previous_first_at,s.identity,s.prefix_hash,s.cursor,s.tail_hash,s.size FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var out []replacedBirth
	same := map[string]bool{}
	for rows.Next() {
		var item replacedBirth
		var old sourceState
		if err := rows.Scan(&item.path, &item.client, &item.sessionID, &item.firstAt, &item.aliases, &old.identity, &old.prefixHash, &old.cursor, &old.tailHash, &old.size); err != nil {
			return err
		}
		if !rebuilt[item.path] {
			continue
		}
		if _, known := same[item.path]; !known {
			current, found, err := loadSource(ctx, tx, item.path)
			if err != nil {
				return err
			}
			same[item.path] = found && continues(ctx, item.path, old, current)
		}
		if same[item.path] {
			out = append(out, item)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	return markCorrectedBirths(ctx, tx, out)
}

func continues(ctx context.Context, path string, old, current sourceState) bool {
	if old.identity != current.identity || current.cursor < old.cursor || current.size < old.size {
		return false
	}
	if ingest.IsAntigravitySourceIdentity(current.identity) {
		return old.cursor == current.cursor && old.prefixHash == current.prefixHash
	}
	anchor, _, _ := ingest.UnpackPrefix(old.prefixHash)
	oldTail := tailAt(old.cursor, old.tailHash)
	if ingest.CompressedIdentity(current.identity) {
		head, _, _ := ingest.UnpackPrefix(current.prefixHash)
		if old.cursor <= 4096 && old.cursor != current.cursor {
			return compressedAnchorsMatch(ctx, path, old)
		}
		return head == anchor && (oldTail == "" ||
			(old.cursor == current.cursor && old.tailHash == current.tailHash) ||
			(old.cursor != current.cursor && compressedAnchorsMatch(ctx, path, old)))
	}
	prefix, err := prefixHash(path, old.cursor)
	return err == nil && prefix == anchor && tailMatches(path, old)
}

// Store the offset with the digest: older writers update the cursor but
// leave this column untouched.
func packTail(cursor int64, digest string) string {
	return strconv.FormatInt(cursor, 10) + ":" + digest
}

func tailAt(cursor int64, stored string) string {
	offset, digest, ok := strings.Cut(stored, ":")
	if !ok || offset != strconv.FormatInt(cursor, 10) || len(digest) != 2*sha256.Size {
		return ""
	}
	return digest
}

func fileTailHash(path string, cursor int64) (string, error) {
	return fileTailHashWithMetrics(path, cursor, nil)
}

// fileTailHashWithMetrics counts the tail anchor read as verification I/O.
func fileTailHashWithMetrics(path string, cursor int64, metrics *ingest.Metrics) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return tailHashWithMetrics(readset.At(file, "session", path, "tail_anchor"), cursor, metrics)
}

func tailHashWithMetrics(file io.ReaderAt, cursor int64, metrics *ingest.Metrics) (string, error) {
	length := min(cursor, 4096)
	if length < 0 {
		return "", ingest.ErrSourceChanged
	}
	return anchorHash(metrics.MeasureRead(io.NewSectionReader(file, cursor-length, length), ingest.ReadVerification), length)
}

func tailHash(file io.ReaderAt, cursor int64) (string, error) {
	return tailHashWithMetrics(file, cursor, nil)
}

func anchorHash(input io.Reader, length int64) (string, error) {
	var buf [4096]byte
	if _, err := io.ReadFull(input, buf[:length]); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf[:length])
	return hex.EncodeToString(sum[:]), nil
}

func tailMatches(path string, old sourceState) bool {
	return tailMatchesWithMetrics(path, old, nil)
}

// tailMatchesWithMetrics counts the old tail read as verification I/O.
func tailMatchesWithMetrics(path string, old sourceState, metrics *ingest.Metrics) bool {
	expected := tailAt(old.cursor, old.tailHash)
	if expected == "" {
		return true
	}
	tail, err := fileTailHashWithMetrics(path, old.cursor, metrics)
	return err == nil && tail == expected
}

func compressedAnchorsMatch(ctx context.Context, path string, old sourceState) bool {
	input, _, closeInput, err := ingest.OpenRolloutContentFile("codex", ingest.RolloutPhysicalPath(path, old.identity))
	if err != nil {
		return false
	}
	defer closeInput()
	input = readset.Reader(input, "session", path, "prefix_verify", "compressed_anchor")
	length := min(old.cursor, 4096)
	var head [4096]byte
	if _, err := io.ReadFull(input, head[:length]); err != nil {
		return false
	}
	wantHead, _, _ := ingest.UnpackPrefix(old.prefixHash)
	hash, _ := anchorHash(bytes.NewReader(head[:length]), length)
	expected := tailAt(old.cursor, old.tailHash)
	if hash != wantHead || expected == "" {
		return hash == wantHead
	}
	// Reuse the head bytes when both anchors cover part of the same range.
	input = io.MultiReader(bytes.NewReader(head[:length]), input)
	if err := discard(ctx, input, old.cursor-length); err != nil {
		return false
	}
	hash, err = anchorHash(input, length)
	return err == nil && hash == expected
}

// SetBackground names a telemetry-only session's project by its
// classification.
func (m *Metadata) SetBackground(background bool) {
	if IsTelemetrySource(m.SourcePath) {
		if m.facts &^= FactBackground; background {
			m.facts |= FactBackground
		}
	}
}

// MarkBackground stores the classification of telemetry-only Codex sessions
// that differ.
func MarkBackground(ctx context.Context, db *sql.DB, sessions map[string]bool) error {
	changed := map[string]bool{}
	for id, background := range sessions {
		var facts RecordFacts
		err := db.QueryRowContext(ctx, `SELECT record_facts FROM session_metadata WHERE source_path=? AND client='codex' AND session_id=?`, TelemetrySourcePath("codex", id), id).Scan(&facts)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if (facts&FactBackground != 0) != background {
			changed[id] = background
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return updateRows(ctx, db, func(tx *sql.Tx) error {
		for id, background := range changed {
			query := `UPDATE session_metadata SET record_facts=record_facts&~? WHERE source_path=?`
			if background {
				query = `UPDATE session_metadata SET record_facts=record_facts|? WHERE source_path=?`
			}
			if _, err := tx.ExecContext(ctx, query, int64(FactBackground), TelemetrySourcePath("codex", id)); err != nil {
				return err
			}
		}
		return nil
	})
}

// updateRows runs a write that does not change what the sources cover.
func updateRows(ctx context.Context, db *sql.DB, write func(*sql.Tx) error) error {
	tx, err := beginSessionTx(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	restoreCoverage, err := store.PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	if err := write(tx); err != nil {
		return err
	}
	if err := restoreCoverage(); err != nil {
		return err
	}
	return tx.Commit()
}
