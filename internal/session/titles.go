package session

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/store"
)

// claudeTitles returns the titles a Claude record sets. The user's own title
// is kept apart from the generated one, which never replaces it.
func claudeTitles(v map[string]any) (custom, generated string) {
	switch str(v["type"]) {
	case "custom-title":
		custom = cleanTitle(str(v["customTitle"]))
	case "ai-title":
		generated = cleanTitle(str(v["aiTitle"]))
	}
	return custom, generated
}

// readTailTitles merges the titles of a Claude source's last bytes, where
// Claude Code writes the current ones again.
func readTailTitles(file io.ReaderAt, size int64, rows map[string]*FactRepair) {
	if size <= repairHead {
		return
	}
	reader := bufio.NewReader(io.NewSectionReader(file, size-repairHead, repairHead))
	if _, err := reader.ReadBytes('\n'); err != nil {
		return
	}
	for {
		line, err := reader.ReadBytes('\n')
		var v map[string]any
		if err == nil && json.Unmarshal(line, &v) == nil {
			if row := rows[str(v["sessionId"])]; row != nil {
				row.mergeTitles(claudeTitles(v))
			}
		}
		if err != nil {
			return
		}
	}
}

// codexTitles reads the last thread name of every session from Codex's
// session index. A damaged line is skipped; a missing or unreadable file has
// no titles.
func codexTitles(home string) map[string]string {
	titles := map[string]string{}
	file, err := os.Open(filepath.Join(home, ".codex", "session_index.jsonl"))
	if err != nil {
		return titles
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return titles
	}
	skip := false
	if info.Size() > titleIndexBytes {
		// The newest entries are at the end.
		if _, err := file.Seek(-titleIndexBytes, io.SeekEnd); err != nil {
			return titles
		}
		skip = true
	}
	content, err := io.ReadAll(readset.Reader(io.LimitReader(file, titleIndexBytes), "session", ".codex/session_index.jsonl", "discovery", "title_index"))
	if err != nil {
		return map[string]string{}
	}
	if skip {
		if _, content, skip = bytes.Cut(content, []byte{'\n'}); !skip {
			return titles
		}
	}
	for _, line := range bytes.Split(content, []byte{'\n'}) {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.ID != "" {
			titles[entry.ID] = cleanTitle(entry.Name)
		}
	}
	return titles
}

// InventoryFingerprint is the fingerprint of everything a session pass reads:
// the sources and the Codex title index, which changes on its own.
func InventoryFingerprint(home string, sources []ingest.Source) string {
	fingerprint := ingest.FingerprintSources(ingest.SourcesFor(ingest.DomainSession, sources))
	if info, err := os.Stat(filepath.Join(home, ".codex", "session_index.jsonl")); err == nil && info.Mode().IsRegular() {
		fingerprint += ":" + fileSignature(info)
	}
	return fingerprint
}

// planCodexTitles returns the Codex titles that differ from the stored ones.
func planCodexTitles(ctx context.Context, db *sql.DB, home string) (map[string]string, error) {
	titles := codexTitles(home)
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT session_id,custom_title FROM session_metadata WHERE client='codex'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changed := map[string]string{}
	for rows.Next() {
		var id, stored string
		if err := rows.Scan(&id, &stored); err != nil {
			return nil, err
		}
		if titles[id] != stored {
			changed[id] = titles[id]
		}
	}
	return changed, rows.Err()
}

// DropLocalFacts clears what stays on this machine from a copy of the index
// that leaves it, and the bytes it occupied: session titles, resolved
// repository paths and unfinished reads. The restored index resolves them
// again from the sources it finds.
func DropLocalFacts(ctx context.Context, db *sql.DB) error {
	// An index an earlier version wrote holds none of it.
	var columns, tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('session_metadata') WHERE name IN ('record_facts','custom_title','ai_title','project_root')`).Scan(&columns); err != nil || columns < 4 {
		return err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='session_fact_progress'`).Scan(&tables); err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	restoreCoverage, err := store.PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	statements := []string{
		`UPDATE session_metadata SET record_facts=record_facts|` + strconv.Itoa(int(FactTitlesDropped)) + ` WHERE client='claude' AND (custom_title<>'' OR ai_title<>'')`,
		`UPDATE session_metadata SET custom_title='',ai_title='',project_root='',record_facts=record_facts&~` + strconv.Itoa(int(FactProjectWorktree)) + ` WHERE custom_title<>'' OR ai_title<>'' OR project_root<>'' OR record_facts&` + strconv.Itoa(int(FactProjectWorktree)) + `<>0`,
	}
	if tables != 0 {
		statements = append(statements, `DELETE FROM session_fact_progress`)
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := restoreCoverage(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `VACUUM`)
	return err
}
