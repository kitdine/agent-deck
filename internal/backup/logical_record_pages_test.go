package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	pagesLineage = "source-lineage"
	pagesFormat  = "opencode-fixture"
)

var pagesContainer = ingest.Container{Client: sourceid.OpenCode, Slot: "opencode"}

// containerOnly is a snapshot a history sweep only revalidates.
type containerOnly struct{ ingest.LogicalSnapshot }

func (containerOnly) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	return nil
}

// historyMachine reads one OpenCode slot into one state root.
type historyMachine struct {
	t        *testing.T
	core     *store.Store
	usage    *usage.LogicalUsage
	name     string // of the state root, unlike the object it reads
	object   []byte
	sessions map[string][]usage.LogicalHistoryRecord
	rounds   int
}

func newHistoryMachine(t *testing.T, core *store.Store, name, object string, sessions map[string][]usage.LogicalHistoryRecord) *historyMachine {
	registry := ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), ingest.Format{
		ID: pagesFormat, Client: sourceid.OpenCode, Kind: sourceid.DBSession, Domains: []ingest.Domain{ingest.DomainUsage}, FullOnChange: true,
		Revisions: map[ingest.Domain]ingest.Revision{ingest.DomainUsage: {Current: 1, CompatibleSince: 1}},
		UsageFamily: func(ingest.FactIdentity) ingest.RecordFamily {
			return ingest.RecordFamily{Name: "fixture-record", Stability: ingest.StableKey}
		},
	})...)
	return &historyMachine{t: t, core: core, name: name, usage: usage.NewLogicalUsage(core, registry), object: []byte(object), sessions: maps.Clone(sessions)}
}

func pagesRecord(id string, input int64, digest string) usage.LogicalHistoryRecord {
	return usage.LogicalHistoryRecord{
		LogicalRecord: usage.LogicalRecord{Key: "opencode:" + id, NativeID: id, EventID: id, Model: "fixture-model", At: fixtureNow, Tokens: map[string]int64{"input_tokens": input}},
		Source:        usage.LogicalSourceRevision{UpdatedAt: fixtureNow, Digest: digest}, Provider: "fixture-provider", Native: usage.NativeTokens{Input: &input},
	}
}

func (m *historyMachine) mark(session, generation string) ingest.LogicalMark {
	m.t.Helper()
	key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, pagesLineage, session)
	if err != nil {
		m.t.Fatal(err)
	}
	return ingest.LogicalMark{Key: key, Domain: ingest.DomainUsage, Lineage: pagesLineage, Generation: generation, CapturedToken: fmt.Sprintf("%s#%d", session, len(m.sessions[session]))}
}

func (m *historyMachine) round(sweep, prior string) usage.LogicalHistoryRound {
	m.t.Helper()
	registration, err := m.core.ReadContainerRegistration(m.t.Context(), pagesContainer)
	if err != nil {
		m.t.Fatal(err)
	}
	m.rounds++
	state := ingest.FirstAdmission
	if registration.Lineage != "" {
		state = ingest.KnownLineage
	}
	capture := ingest.ContainerCapture{Client: pagesContainer.Client, ContainerKey: pagesContainer.Slot, FormatID: pagesFormat, FormatRevision: 1,
		Generation: fmt.Sprintf("%s-%d", m.name, m.rounds), ProjectionDigest: "projection", State: state, Lineage: pagesLineage,
		RegistrationVersion: registration.Version, ObjectProof: m.object, AdapterProof: []byte("adapter")}
	var marks []ingest.LogicalMark
	var sources []store.InventorySource
	for _, session := range slices.Sorted(maps.Keys(m.sessions)) {
		mark := m.mark(session, capture.Generation)
		marks = append(marks, mark)
		sources = append(sources, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken, Client: mark.Key.Client, Container: pagesContainer.Slot})
	}
	container := store.InventoryContainer{Capture: capture, Manifest: ingest.NewDomainManifest(ingest.DomainUsage, marks)}
	round := usage.LogicalHistoryRound{
		LogicalRound: usage.LogicalRound{InventoryID: "round-" + capture.Generation, Snapshot: containerOnly{}, Container: container},
		Sweep:        store.HistorySweep{ID: sweep, Prior: prior, Object: m.object},
	}
	if err := m.core.AcceptInventoryWithContainers(m.t.Context(), round.InventoryID, scalar[int64](m.t, m.core.DB, `SELECT epoch FROM derived_snapshot_generation`),
		sources, []store.InventoryContainer{container}, fixtureNow.Add(time.Duration(m.rounds)*time.Minute)); err != nil {
		m.t.Fatal(err)
	}
	return round
}

func (m *historyMachine) page(round usage.LogicalHistoryRound, session string, from, to int) usage.LogicalHistoryPage {
	records := m.sessions[session]
	page := usage.LogicalHistoryPage{Mark: m.mark(session, round.Container.Capture.Generation), FormatID: pagesFormat, FormatRevision: 1, Session: session,
		ResumeDigest: "resume", Upper: fmt.Sprint(len(records)), Through: fmt.Sprint(to), Records: records[from:to], Done: to == len(records)}
	if from > 0 {
		page.After = fmt.Sprint(from)
	} else {
		page.FirstHead = "head-" + page.Upper
	}
	if page.Done {
		page.VerifiedToken, page.LastHead = page.Mark.CapturedToken, "head-"+page.Upper
	}
	return page
}

func (m *historyMachine) commit(round usage.LogicalHistoryRound, page usage.LogicalHistoryPage) usage.LogicalHistoryResult {
	m.t.Helper()
	result, err := m.usage.CommitHistoryPage(m.t.Context(), round, page)
	if err != nil {
		m.t.Fatalf("page %s %q..%q: %v", page.Session, page.After, page.Through, err)
	}
	return result
}

// sweep reads every member in one-record pages and finishes the round.
func (m *historyMachine) sweep(id, prior string, held bool) (added int) {
	m.t.Helper()
	round := m.round(id, prior)
	for _, session := range slices.Sorted(maps.Keys(m.sessions)) {
		for from := range m.sessions[session] {
			result := m.commit(round, m.page(round, session, from, from+1))
			added += result.New + result.Corrected
		}
	}
	if got, err := m.usage.FinishHistorySweep(m.t.Context(), round.LogicalRound); err != nil || got != held {
		m.t.Fatalf("finish %s: held %t, %v", id, got, err)
	}
	state := "complete"
	if held {
		state = "partial"
	}
	if err := m.core.FinishInventory(m.t.Context(), round.InventoryID, state); err != nil {
		m.t.Fatal(err)
	}
	return added
}

func (m *historyMachine) partial(round usage.LogicalHistoryRound) {
	m.t.Helper()
	if err := m.core.FinishInventory(m.t.Context(), round.InventoryID, "partial"); err != nil {
		m.t.Fatal(err)
	}
}

func (m *historyMachine) refused(round usage.LogicalHistoryRound, run func() error) {
	m.t.Helper()
	if err := run(); !errors.Is(err, store.ErrHistoryConflict) {
		m.t.Fatalf("an archived position went on: %v", err)
	}
	m.partial(round)
}

// Compare every column, including nullable values and the full request JSON.
func historyLedgerRows(t *testing.T, db *sql.DB, query string) [][]any {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]any
	for rows.Next() {
		row := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range row {
			dest[i] = &row[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

// ledger is what was counted and how many records wait.
func (m *historyMachine) ledger(waits int) {
	m.t.Helper()
	if got, want := scalar[string](m.t, m.core.DB, `SELECT (SELECT group_concat(event_key||'='||input_tokens,' ') FROM (SELECT * FROM usage_events WHERE client='opencode' ORDER BY event_key))
		||'|'||(SELECT count(*) FROM usage_correction_evidence WHERE kind='pending')`), fmt.Sprintf("opencode:a1=3 opencode:a2=5 opencode:b1=7|%d", waits); got != want {
		m.t.Fatalf("counted and waiting %q, want %q", got, want)
	}
}

func readHistory(t *testing.T, root string) store.OpenCodeHistory {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; {
		got, err := store.ReadOpenCodeHistory(t.Context(), root, pagesContainer)
		if err == nil {
			return got
		}
		if !errors.Is(err, context.DeadlineExceeded) || time.Now().After(end) {
			t.Fatal(err)
		}
	}
}

func TestLogicalRecordPages(t *testing.T) {
	t.Run("Backup", testLogicalRecordPagesBackup)
}

func testLogicalRecordPagesBackup(t *testing.T) {
	const object = "source-machine-history-object"
	source := newProofSource(t)
	core := source.service.Core.DB
	m := newHistoryMachine(t, source.service.Core, "source", object, map[string][]usage.LogicalHistoryRecord{
		"a": {pagesRecord("a1", 3, "a1"), pagesRecord("a2", 5, "a2")}, "b": {pagesRecord("b1", 7, "b1")}, "c": {pagesRecord("c1", 9, "c1")}})
	m.sessions["c"][0].At = time.Time{}
	round := m.round("sweep-1", "")
	page := m.page(round, "a", 0, 1)
	page.Project = &usage.LogicalHistoryProject{ID: "p", Label: "project", UpdatedAt: fixtureNow}
	m.commit(round, page)
	m.partial(round)
	if added := m.sweep("sweep-1b", "sweep-1", false); added != 2 {
		t.Fatalf("the source's first sweep added %d records after the first page", added)
	}
	observed := readHistory(t, source.service.StateRoot)
	if observed.History != store.OpenCodeHistoryComplete {
		t.Fatalf("source history %+v", observed)
	}
	// The next sweep holds a1 and stops inside a. b also has a published
	// current projection, retained rows and a next one that is only staged.
	m.sessions["a"] = []usage.LogicalHistoryRecord{pagesRecord("a1", 4, "a1-same-time"), pagesRecord("a2", 5, "a2")}
	round = m.round("sweep-2", "sweep-1b")
	if result := m.commit(round, m.page(round, "a", 0, 1)); result.Pending != 1 {
		t.Fatalf("the source page: %+v", result)
	}
	m.partial(round)
	b := m.mark("b", "").Key.Stored
	execAll(t, core, `UPDATE opencode_session_state SET current_generation=2,current_status='finalized',current_observed_at='2026-12-23T01:00:00Z',cumulative_input=7 WHERE source_key='`+b+`';
		INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind) VALUES('`+b+`',2,'opencode:b1','current'),('`+b+`',2,'opencode:b0','retained'),
			('`+b+`',0,'opencode:b-1','retained'),('`+b+`',1,'opencode:b1','current'),('`+b+`',3,'opencode:b1','current'),('`+b+`',3,'opencode:b0','retained')`)
	m.ledger(1)

	execAll(t, core, `INSERT INTO usage_correction_evidence(
		client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family)
		SELECT client,'alias','opencode:old-b1',session_id,0,1,source_path,event_key,'fixture-record'
		FROM usage_events WHERE event_key='opencode:b1'`)
	wantRows := map[string][][]any{}
	for _, query := range []string{
		`SELECT * FROM usage_events ORDER BY event_key`,
		`SELECT * FROM usage_request_facts ORDER BY event_key`,
		`SELECT * FROM usage_correction_evidence WHERE kind='alias' ORDER BY client,evidence_key`,
	} {
		wantRows[query] = historyLedgerRows(t, core, query)
		if len(wantRows[query]) == 0 {
			t.Fatalf("empty fixture: %s", query)
		}
	}
	const pendingVersion = `SELECT evidence_version FROM usage_correction_evidence WHERE kind='pending'`
	version := scalar[int](t, core, pendingVersion)
	checkLedger := func(t *testing.T, db *sql.DB, generation string, wantVersion int) {
		t.Helper()
		for query, want := range wantRows {
			if got := historyLedgerRows(t, db, query); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s differs: got %v, want %v", query, got, want)
			}
		}
		if scalar[int](t, db, pendingVersion) != wantVersion ||
			scalar[string](t, db, `SELECT count(*)||group_concat(read_generation) FROM usage_correction_evidence WHERE kind='pending'`) != "1"+generation {
			t.Fatal("unexpected pending evidence generation or version")
		}
	}

	archive := filepath.Join(t.TempDir(), "history.adb")
	if _, err := source.service.Create(t.Context(), archive, "passphrase", true); err != nil {
		t.Fatal(err)
	}
	_, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	checkLedger(t, core, "sweep-2", version)
	checkLedger(t, openCoreBytes(t, entries[coreName]).DB, "", version+1)
	execAll(t, core, flushWAL)
	execAll(t, source.sessions.DB, flushWAL)
	raw := source.entries(t, true)
	markers := []string{object, hex.EncodeToString([]byte(object))}
	for _, marker := range markers {
		if !bytes.Contains(raw[coreName], []byte(marker)) || bytes.Contains(entries[coreName], []byte(marker)) {
			t.Fatalf("the source lacks %s or the archive carries it", marker)
		}
	}
	if scalar[int](t, core, `SELECT count(*) FROM logical_container_registrations WHERE history_sweep_id='sweep-2' AND CAST(history_source_object AS TEXT)=?`, object) != 1 {
		t.Fatal("the export changed the source's sweep")
	}

	// Restore scrubs on its own: the second archive still has it all.
	paths := map[string]string{"exported": archive, "unscrubbed": pairArchive(t, raw, store.CurrentSchemaVersion, 2)}
	restore := func(t *testing.T, path string) (*historyMachine, string) {
		target := restoreInto(t, path)
		restored, err := store.Open(t.Context(), target)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { restored.Close() })
		return newHistoryMachine(t, restored, filepath.Base(path), "target-machine-object", m.sessions), target
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			target := restoreInto(t, path)
			for _, marker := range markers {
				if bytes.Contains(proofFile(t, filepath.Join(target, coreName)), []byte(marker)) {
					t.Fatalf("restored %s", marker)
				}
			}
			reader, err := store.OpenReadOnly(t.Context(), target)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			checkLedger(t, reader.DB, "", version+1)
			for query, want := range map[string]string{
				`SELECT (history_sweep_id IS NULL)||(history_source_object IS NULL)||availability||history_observed_at FROM logical_container_registrations`:                                             "11unproven" + observed.HistoryObservedAt,
				`SELECT count(*)||sum(history_sweep_id='' AND history_after='' AND history_upper='' AND history_done=0 AND history_resume_digest='' AND head_evidence='{}') FROM opencode_session_state`: "33",
				`SELECT history_project_id||history_project_label||(history_project_updated_at<>'') FROM opencode_session_state WHERE history_project_id IS NOT NULL`:                                    "pproject1",
				`SELECT current_status||current_generation||current_observed_at||cumulative_input FROM opencode_session_state WHERE source_key='` + b + `'`:                                              "finalized22026-12-23T01:00:00Z7",
				`SELECT group_concat(x,' ') FROM (SELECT record_kind||generation||record_key x FROM opencode_record_state ORDER BY x)`:                                                                   "current2opencode:b1 retained0opencode:b-1 retained2opencode:b0 undated_history0opencode:c1",
				`SELECT count(*)||group_concat(read_generation) FROM usage_correction_evidence WHERE kind='pending'`:                                                                                     "1",
			} {
				if got := scalar[string](t, reader.DB, query); got != want {
					t.Errorf("%s\n got %q\nwant %q", query, got, want)
				}
			}
			if got := readHistory(t, target); got.State != store.ContainerUnconfirmed || got.History != store.OpenCodeHistoryUnproven || got.HistoryObservedAt != observed.HistoryObservedAt {
				t.Fatalf("restored history %+v", got)
			}
		})
	}
	t.Run("an archived position", func(t *testing.T) {
		m, _ := restore(t, archive)
		progress, err := m.usage.HistoryProgress(t.Context(), pagesContainer)
		if err != nil || progress.Sweep != "" || progress.Object != nil || len(progress.Members) != 0 {
			t.Fatalf("progress %+v, %v", progress, err)
		}
		// Neither the sweep, even on the same object, nor its receipts go on.
		m.object = []byte(object)
		for _, sweep := range [][2]string{{"sweep-2", ""}, {"sweep-2", "sweep-1b"}, {"sweep-3", "sweep-2"}} {
			round := m.round(sweep[0], sweep[1])
			m.refused(round, func() error {
				_, err := m.usage.CommitHistoryPage(t.Context(), round, m.page(round, "a", 1, 2))
				return err
			})
			round = m.round(sweep[0], sweep[1])
			m.refused(round, func() error {
				mark := m.mark("b", round.Container.Capture.Generation)
				return m.usage.ConfirmHistoryMember(t.Context(), round, usage.LogicalHistoryConfirm{Mark: mark, VerifiedToken: mark.CapturedToken, ResumeDigest: "resume", Upper: "1", Head: "head-1", Reuse: true})
			})
			m.ledger(1)
		}
	})
	for _, id := range []string{"sweep-2", "sweep-3"} {
		t.Run("a new "+id, func(t *testing.T) {
			m, target := restore(t, archive)
			progress, err := m.usage.HistoryProgress(t.Context(), pagesContainer)
			if err != nil {
				t.Fatal(err)
			}
			round := m.round(id, progress.Sweep)
			// A page that does not reach a1's dispute again leaves its wait.
			m.commit(round, m.page(round, "b", 0, 1))
			m.ledger(1)
			if got := readHistory(t, target); got.State != store.ContainerUnconfirmed || got.History != store.OpenCodeHistoryPartial {
				t.Fatalf("history after a restored slot's first page: %+v", got)
			}
			m.partial(round)
			// The whole member with the same dispute counts nothing and waits again.
			if added := m.sweep(id+"-whole", id, true); added != 0 {
				t.Fatalf("reading the same source again added %d records", added)
			}
			m.ledger(1)
			// Only a sweep that no longer finds the record ends its wait.
			m.sessions["a"] = m.sessions["a"][1:]
			if added := m.sweep(id+"-gone", id+"-whole", false); added != 0 {
				t.Fatalf("reading less added %d records", added)
			}
			m.ledger(0)
			if got := readHistory(t, target); got.History != store.OpenCodeHistoryComplete {
				t.Fatalf("history after a restored slot's sweep: %+v", got)
			}
			if scalar[string](t, m.core.DB, `SELECT (SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history')||history_project_id FROM opencode_session_state WHERE history_project_id IS NOT NULL`) != "1p" {
				t.Fatal("reading again lost or repeated the undated record or the project")
			}
			// An empty sweep leaves no prior, here and after the next restore.
			sessions := m.sessions
			m.sessions = nil
			m.sweep(id+"-empty", id+"-gone", false)
			m.sessions = sessions
			service := Service{Core: m.core, StateRoot: target, Vault: testBackupVault(t, "target-machine"), Version: "test"}
			second := filepath.Join(t.TempDir(), "second.adb")
			if _, err := service.Create(t.Context(), second, "passphrase", false); err != nil {
				t.Fatal(err)
			}
			again, _ := restore(t, second)
			again.sessions = sessions
			for _, m := range []*historyMachine{m, again} {
				if progress, err = m.usage.HistoryProgress(t.Context(), pagesContainer); err != nil || progress.Sweep != "" {
					t.Fatalf("prior after an empty sweep: %+v, %v", progress, err)
				}
				if added := m.sweep("after-empty", progress.Sweep, false); added != 0 {
					t.Fatalf("the sweep after an empty one added %d records", added)
				}
				m.ledger(0)
			}
		})
	}

	rejects := func(name, statement string, version int) {
		t.Run(name, func(t *testing.T) {
			invalid := tamperCore(t, archive, func(db *sql.DB) { execAll(t, db, statement) })
			if version != store.CurrentSchemaVersion {
				_, entries, err := readEncrypted(invalid, "passphrase")
				if err != nil {
					t.Fatal(err)
				}
				delete(entries, manifestName)
				invalid = pairArchive(t, entries, version, 2)
			}
			target := filepath.Join(filepath.Dir(invalid), "target")
			if _, err := Restore(t.Context(), invalid, target, "passphrase", syntheticMachineIdentity("target")); err == nil || version == store.CurrentSchemaVersion && !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restored: %v", err)
			}
			assertRestoreTargetUnchanged(t, target, false)
		})
	}
	rejects("a session of no lineage", `UPDATE opencode_session_state SET source_key='opencode:db-session:other:b' WHERE source_key='`+b+`'`, store.CurrentSchemaVersion)
	rejects("a record of no session", `UPDATE opencode_record_state SET source_key='opencode:db-session:`+pagesLineage+`:other' WHERE record_kind='undated_history'`, store.CurrentSchemaVersion)
	rejects("a later schema", fmt.Sprintf(`UPDATE schema_metadata SET version=%d`, store.CurrentSchemaVersion+1), store.CurrentSchemaVersion+1)

	t.Run("an earlier schema", func(t *testing.T) {
		old := tamperCore(t, archive, func(db *sql.DB) { execAll(t, db, storetest.CoreSchema43) })
		_, entries, err := readEncrypted(old, "passphrase")
		if err != nil {
			t.Fatal(err)
		}
		delete(entries, manifestName)
		m, _ := restore(t, pairArchive(t, entries, 43, 2))
		if got := scalar[string](t, m.core.DB, `SELECT (SELECT count(*) FROM opencode_session_state)||(SELECT count(*) FROM opencode_record_state)||(SELECT count(*) FROM logical_container_registrations WHERE history_sweep_id IS NULL AND history_observed_at IS NULL)`); got != "001" {
			t.Fatalf("history state from schema 43: %q", got)
		}
		m.sweep("sweep-1", "", true)
		m.ledger(1)
	})
}
