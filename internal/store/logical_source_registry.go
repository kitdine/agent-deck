package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// maxContainerProofBytes bounds the opaque proofs an adapter may persist, as
// the cursor limit bounds adapter state.
const maxContainerProofBytes = 64 << 10

var (
	// ErrCoverageConflict reports a write whose round, generation or captured
	// token no longer matches what the inventory accepted.
	ErrCoverageConflict = errors.New("source coverage does not match accepted inventory")
	// ErrContainerEvidence reports container evidence that contradicts itself
	// or the committed lineage history.
	ErrContainerEvidence = errors.New("logical container evidence is not valid")
)

// containerRegistryStatements exist only in the core database. The
// registration and the coverage evidence are separate columns: admitting the
// first batch of a new round must not present that round as covered, and an
// unavailable container keeps the evidence of its last complete observation.
// Lineage rows are never removed; they stop a restored database or a strange
// empty one from being admitted and counted as a new source.
var containerRegistryStatements = []string{
	`CREATE TABLE logical_container_registrations (
		client TEXT NOT NULL CHECK(client<>''),
		container_slot TEXT NOT NULL CHECK(container_slot<>''),
		version INTEGER NOT NULL CHECK(version>0),
		inventory_id TEXT NOT NULL,
		epoch INTEGER NOT NULL,
		format_id TEXT NOT NULL DEFAULT '',
		format_revision INTEGER NOT NULL DEFAULT 0,
		lineage TEXT NOT NULL DEFAULT '',
		generation TEXT NOT NULL,
		object_proof BLOB NOT NULL DEFAULT X'',
		adapter_proof BLOB NOT NULL DEFAULT X'',
		availability TEXT NOT NULL CHECK(availability IN ('available','missing','unreadable','unproven')),
		availability_revision INTEGER NOT NULL DEFAULT 0,
		coverage_version INTEGER NOT NULL DEFAULT 0,
		coverage_inventory_id TEXT NOT NULL DEFAULT '',
		coverage_epoch INTEGER NOT NULL DEFAULT 0,
		coverage_lineage TEXT NOT NULL DEFAULT '',
		coverage_generation TEXT NOT NULL DEFAULT '',
		coverage_members INTEGER NOT NULL DEFAULT 0 CHECK(coverage_members>=0),
		coverage_digest TEXT NOT NULL DEFAULT '',
		observed_at TEXT NOT NULL DEFAULT '',
		PRIMARY KEY(client,container_slot))`,
	`CREATE TABLE logical_container_lineages (
		client TEXT NOT NULL CHECK(client<>''),
		lineage TEXT NOT NULL CHECK(lineage<>''),
		container_slot TEXT NOT NULL CHECK(container_slot<>''),
		admitted_inventory_id TEXT NOT NULL,
		object_proof BLOB NOT NULL DEFAULT X'',
		adapter_proof BLOB NOT NULL DEFAULT X'',
		PRIMARY KEY(client,lineage))`,
}

// logicalRecordPagesStatements are core migration 45. A history page adapter
// keeps its sweep on the slot: history_sweep_id is the fixed manifest a sweep
// reads across rounds, history_source_object the object it reads from, so that
// a replaced database is never continued, and history_observed_at the capture
// time of the last complete sweep. Other clients leave them NULL.
//
// opencode_session_state is one row per database session that a history page
// or a current projection has seen. The history columns are the sweep's resume
// position, its frozen upper bound and its completion receipt; head_evidence
// keeps the two axes' head receipts apart under "history" and "current", and
// names the current projection being staged under "stage". The current columns
// belong to the current projection and stay pending here.
//
// opencode_record_state holds the published current and retained record sets,
// and history records without a date. An undated record is unique by key and
// moves into usage_events, in one transaction, once a dated revision arrives.
var logicalRecordPagesStatements = []string{
	`ALTER TABLE logical_container_registrations ADD COLUMN history_sweep_id TEXT`,
	`ALTER TABLE logical_container_registrations ADD COLUMN history_source_object BLOB`,
	`ALTER TABLE logical_container_registrations ADD COLUMN history_observed_at TEXT`,
	`CREATE TABLE opencode_session_state (
		source_key TEXT NOT NULL PRIMARY KEY CHECK(substr(source_key,1,20)='opencode:db-session:'),
		container_slot TEXT NOT NULL CHECK(container_slot<>''),
		history_sweep_id TEXT NOT NULL DEFAULT '',
		history_after TEXT NOT NULL DEFAULT '',
		history_upper TEXT NOT NULL DEFAULT '',
		history_done INTEGER NOT NULL DEFAULT 0 CHECK(history_done IN (0,1)),
		history_resume_digest TEXT NOT NULL DEFAULT '',
		history_project_id TEXT,
		history_project_label TEXT,
		history_project_updated_at TEXT,
		current_generation INTEGER NOT NULL DEFAULT 0 CHECK(current_generation>=0),
		current_observed_at TEXT,
		current_verified_at TEXT,
		current_status TEXT NOT NULL DEFAULT 'pending' CHECK(current_status IN ('pending','finalized','unavailable','absent')),
		current_reason TEXT NOT NULL DEFAULT '',
		head_evidence TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(head_evidence) AND json_type(head_evidence)='object'),
		current_retry TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(current_retry) AND json_type(current_retry)='object'),
		current_project_id TEXT,
		current_project_label TEXT,
		cumulative_input INTEGER CHECK(cumulative_input>=0),
		cumulative_output INTEGER CHECK(cumulative_output>=0),
		cumulative_reasoning INTEGER CHECK(cumulative_reasoning>=0),
		cumulative_cache_read INTEGER CHECK(cumulative_cache_read>=0),
		cumulative_cache_write INTEGER CHECK(cumulative_cache_write>=0),
		CHECK(history_done=0 OR (history_sweep_id<>'' AND history_upper<>'' AND history_after=history_upper)))`,
	`CREATE INDEX opencode_session_state_sweep ON opencode_session_state(container_slot,history_sweep_id,history_done)`,
	`CREATE TABLE opencode_record_state (
		source_key TEXT NOT NULL CHECK(substr(source_key,1,20)='opencode:db-session:'),
		generation INTEGER NOT NULL CHECK(generation>=0),
		record_key TEXT NOT NULL CHECK(substr(record_key,1,9)='opencode:'),
		record_kind TEXT NOT NULL CHECK(record_kind IN ('current','retained','undated_history')),
		classification TEXT NOT NULL DEFAULT '',
		event_at TEXT,
		revision_at TEXT,
		revision_digest TEXT NOT NULL DEFAULT '',
		provider_id TEXT,
		model_id TEXT,
		tokens_input INTEGER CHECK(tokens_input>=0),
		tokens_output INTEGER CHECK(tokens_output>=0),
		tokens_reasoning INTEGER CHECK(tokens_reasoning>=0),
		tokens_cache_read INTEGER CHECK(tokens_cache_read>=0),
		tokens_cache_write INTEGER CHECK(tokens_cache_write>=0),
		CHECK(record_kind<>'current' OR generation>0),
		CHECK(record_kind<>'undated_history' OR (generation=0 AND event_at IS NULL)),
		PRIMARY KEY(record_kind,source_key,generation,record_key))`,
	`CREATE UNIQUE INDEX opencode_record_state_undated ON opencode_record_state(record_key) WHERE record_kind='undated_history'`,
	`DROP TRIGGER serving_revision_usage_request_facts_UPDATE`,
	`CREATE TRIGGER serving_revision_usage_request_facts_UPDATE AFTER UPDATE ON usage_request_facts WHEN ` + requestFactsChanged + ` BEGIN UPDATE serving_generation SET revision=revision+1 WHERE singleton=1; END`,
}

// requestFactsChanged leaves out an update that only moves the time a history
// page last compared an OpenCode record at. No reader sees that time. The key
// comes first, so that other clients' updates parse no JSON.
const requestFactsChanged = `NEW.event_key NOT GLOB 'opencode:*' OR NEW.event_key<>OLD.event_key
 OR json_remove(NEW.facts_json,'$.opencode.revision_at')<>json_remove(OLD.facts_json,'$.opencode.revision_at')`

// migrateLogicalRecordPages rebuilds the trigger that invalidates partitions
// for a changed fact, with the same exception.
func migrateLogicalRecordPages(ctx context.Context, tx *sql.Tx) error {
	return installUsagePartitionTrigger(ctx, tx, "usage_request_facts", "UPDATE", "WHEN "+requestFactsChanged, requestFactsPartitions("NEW"))
}

// MarkOpenCodeHistoryChanged publishes a change of the history state that is
// no fact row: a session's project, or a record without a date. It belongs in
// the transaction that commits the change. The state tables have no trigger,
// because positions, receipts and staged rows must publish nothing.
func MarkOpenCodeHistoryChanged(ctx context.Context, tx *sql.Tx, session string) error {
	for _, statement := range []string{
		`UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`,
		`UPDATE derived_snapshot_generation SET revision=revision+1,dirty=1 WHERE singleton=1 AND dirty=0`,
		`UPDATE usage_derived_metadata SET revision=revision+1 WHERE singleton=1`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO usage_derived_invalidations(kind,client,key) VALUES('session',?,?) ON CONFLICT(kind,client,key) DO NOTHING`, sourceid.OpenCode, session)
	return err
}

// InventoryContainer is the container evidence one domain accepts with its
// inventory. The manifest comes from a complete enumeration of that domain.
type InventoryContainer struct {
	Capture  ingest.ContainerCapture
	Manifest ingest.DomainManifest
}

// ContainerRevalidator is the part of a snapshot that proves the captured
// container is still the one in its slot.
type ContainerRevalidator interface {
	RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error
}

// ContainerLineage is one lineage the client was ever admitted with.
type ContainerLineage struct {
	Lineage, Slot             string
	ObjectProof, AdapterProof []byte
}

// ContainerRegistration is what a capture needs before it opens a container:
// the slot's committed version and every lineage of the client. Version 0
// means that the slot has no committed registration.
type ContainerRegistration struct {
	ingest.CommittedRegistration
	ObjectProof []byte
	History     []ContainerLineage
	// observed is the slot's last complete observation at this version, for a
	// round that has to withdraw its own.
	observed containerObservation
}

// ObservedAt is when the slot was last observed completely, empty if never.
func (r ContainerRegistration) ObservedAt() string { return r.observed.at }

func lineageStateName(state ingest.LineageState) string {
	switch state {
	case ingest.ObservedEmpty:
		return "observed_empty"
	case ingest.FirstAdmission:
		return "first_admission"
	case ingest.KnownLineage:
		return "known_lineage"
	}
	return ""
}

func (s *Store) isSessionIndex() bool { return filepath.Base(s.path) == "sessions.sqlite3" }

func (s *Store) coverageDomain() ingest.Domain {
	if s.isSessionIndex() {
		return ingest.DomainSession
	}
	return ingest.DomainUsage
}

func (s *Store) epochTable() string {
	if s.isSessionIndex() {
		return "session_index_generation"
	}
	return "derived_snapshot_generation"
}

// validateContainer checks the evidence itself, before any row is compared.
func validateContainer(domain ingest.Domain, item InventoryContainer) error {
	capture, manifest := item.Capture, item.Manifest
	if _, known := sourceid.LookupClient(string(capture.Client)); !known || capture.ContainerKey == "" ||
		strings.ContainsAny(capture.ContainerKey, "/\x00") || capture.Generation == "" ||
		manifest.Domain != domain || manifest.MemberCount < 0 || manifest.MembersDigest == "" ||
		len(capture.ObjectProof) > maxContainerProofBytes || len(capture.AdapterProof) > maxContainerProofBytes {
		return ErrContainerEvidence
	}
	if manifest.MemberCount == 0 && manifest.MembersDigest != ingest.NewDomainManifest(domain, nil).MembersDigest {
		return ErrContainerEvidence
	}
	switch capture.State {
	case ingest.ObservedEmpty:
		if capture.Lineage != "" || manifest.MemberCount != 0 {
			return ErrContainerEvidence
		}
	case ingest.FirstAdmission:
		if capture.Lineage == "" || manifest.MemberCount == 0 {
			return ErrContainerEvidence
		}
	case ingest.KnownLineage:
		if capture.Lineage == "" {
			return ErrContainerEvidence
		}
	default:
		return ErrContainerEvidence
	}
	return nil
}

type containerSlot struct {
	client sourceid.Client
	slot   string
}

// validateLogicalInventory checks that every logical member belongs to exactly
// one accepted container and that each manifest describes exactly its members.
func validateLogicalInventory(domain ingest.Domain, sources []InventorySource, containers []InventoryContainer) error {
	accepted := make(map[containerSlot]InventoryContainer, len(containers))
	members := make(map[containerSlot][]ingest.LogicalMark, len(containers))
	for _, item := range containers {
		if err := validateContainer(domain, item); err != nil {
			return err
		}
		slot := containerSlot{item.Capture.Client, item.Capture.ContainerKey}
		if _, duplicate := accepted[slot]; duplicate {
			return ErrContainerEvidence
		}
		accepted[slot] = item
	}
	for _, source := range sources {
		if !source.logical() {
			continue
		}
		slot := containerSlot{source.Client, source.Container}
		container, found := accepted[slot]
		key, ok := sourceid.ParseStored(source.Path, sourceid.RowIdentity{Client: source.Client, Kind: sourceid.DBSession})
		if !found || !ok || source.Token == "" || source.End != 0 || source.Identity != container.Capture.Lineage {
			return errors.New("invalid logical inventory source")
		}
		members[slot] = append(members[slot], ingest.LogicalMark{Key: key, CapturedToken: source.Token})
	}
	for slot, item := range accepted {
		if ingest.NewDomainManifest(domain, members[slot]) != item.Manifest {
			return ErrContainerEvidence
		}
	}
	return nil
}

// ReadContainerRegistration reads a slot's committed registration and the
// client's whole lineage history from one view of the core database.
func (s *Store) ReadContainerRegistration(ctx context.Context, container ingest.Container) (ContainerRegistration, error) {
	var result ContainerRegistration
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	observed := &result.observed
	observed.availability = string(ContainerUnproven)
	err = tx.QueryRowContext(ctx, `SELECT version,lineage,object_proof,adapter_proof,availability,availability_revision,coverage_version,coverage_inventory_id,
	  coverage_epoch,coverage_lineage,coverage_generation,coverage_members,coverage_digest,observed_at,history_observed_at
	  FROM logical_container_registrations WHERE client=? AND container_slot=?`,
		container.Client, container.Slot).Scan(&result.Version, &result.Lineage, &result.ObjectProof, &result.Proof, &observed.availability, &observed.revision, &observed.version, &observed.inventoryID,
		&observed.epoch, &observed.lineage, &observed.generation, &observed.members, &observed.digest, &observed.at, &observed.historyAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ContainerRegistration{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT lineage,container_slot,object_proof,adapter_proof FROM logical_container_lineages WHERE client=? ORDER BY lineage`, container.Client)
	if err != nil {
		return ContainerRegistration{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ContainerLineage
		if err := rows.Scan(&item.Lineage, &item.Slot, &item.ObjectProof, &item.AdapterProof); err != nil {
			return ContainerRegistration{}, err
		}
		result.History = append(result.History, item)
	}
	return result, rows.Err()
}

// currentRound limits a write to the pending inventory that holds the coverage
// head in the database's current epoch.
func (s *Store) currentRound(alias string) string {
	return `EXISTS(SELECT 1 FROM inventory_runs r JOIN domain_coverage_heads h ON h.singleton=1 AND h.inventory_id=r.inventory_id
	  JOIN ` + s.epochTable() + ` g ON g.singleton=1 AND g.epoch=r.epoch WHERE r.inventory_id=` + alias + `.inventory_id AND r.state='pending')`
}

// AdmitContainer commits the evidence of an accepted container in the
// transaction that writes its first members. The snapshot revalidates the
// container first, so evidence can never be committed without it. In the core
// database the slot's registration must still be at the accepted version;
// anything else fails without a change. The round stays incomplete until
// CompleteContainer.
func (s *Store) AdmitContainer(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator) error {
	if err := s.revalidateContainer(ctx, item, snapshot); err != nil {
		return err
	}
	return s.admitContainer(ctx, tx, inventoryID, item)
}

func (s *Store) revalidateContainer(ctx context.Context, item InventoryContainer, snapshot ContainerRevalidator) error {
	if s.readOnly || snapshot == nil {
		return errors.New("invalid container commit")
	}
	if err := validateContainer(s.coverageDomain(), item); err != nil {
		return err
	}
	if err := snapshot.RevalidateContainer(ctx, item.Capture, item.Manifest); err != nil {
		return err
	}
	return ctx.Err()
}

func (s *Store) admitContainer(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer) error {
	capture, manifest := item.Capture, item.Manifest
	// SQLite integers are signed.
	version := int64(capture.RegistrationVersion)
	committed := int64(0)
	if !s.isSessionIndex() {
		committed = version + 1
	}
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE inventory_containers AS c SET state='admitted',committed_version=?
	  WHERE c.inventory_id=? AND c.client=? AND c.container_slot=? AND c.state='pending' AND c.registration_version=?
	    AND c.format_id=? AND c.format_revision=? AND c.lineage_state=? AND c.lineage=? AND c.generation=?
	    AND c.projection_digest=? AND c.member_count=? AND c.members_digest=? AND `+s.currentRound("c"),
		committed, inventoryID, capture.Client, capture.ContainerKey, version, capture.FormatID, capture.FormatRevision,
		lineageStateName(capture.State), capture.Lineage, capture.Generation, capture.ProjectionDigest,
		manifest.MemberCount, manifest.MembersDigest)); err != nil {
		return err
	}
	if s.isSessionIndex() {
		return nil
	}
	if err := admitLineage(ctx, tx, inventoryID, capture); err != nil {
		return err
	}
	object, adapter := blob(capture.ObjectProof), blob(capture.AdapterProof)
	if version == 0 {
		return requireOneRow(tx.ExecContext(ctx, `INSERT INTO logical_container_registrations(client,container_slot,version,inventory_id,epoch,format_id,format_revision,lineage,generation,object_proof,adapter_proof,availability)
		  SELECT ?,?,1,inventory_id,epoch,?,?,?,?,?,?,'unproven' FROM inventory_runs WHERE inventory_id=?
		  ON CONFLICT(client,container_slot) DO NOTHING`,
			capture.Client, capture.ContainerKey, capture.FormatID, capture.FormatRevision, capture.Lineage, capture.Generation, object, adapter, inventoryID))
	}
	return requireOneRow(tx.ExecContext(ctx, `UPDATE logical_container_registrations SET version=version+1,inventory_id=?,
	  epoch=(SELECT epoch FROM inventory_runs WHERE inventory_id=?),format_id=?,format_revision=?,lineage=?,generation=?,object_proof=?,adapter_proof=?
	  WHERE client=? AND container_slot=? AND version=?`,
		inventoryID, inventoryID, capture.FormatID, capture.FormatRevision, capture.Lineage, capture.Generation, object, adapter,
		capture.Client, capture.ContainerKey, version))
}

// admitLineage checks the claimed lineage against the client's history.
func admitLineage(ctx context.Context, tx *sql.Tx, inventoryID string, capture ingest.ContainerCapture) error {
	if singleSlotLineage(capture.Client) {
		if err := admitSlotLineage(ctx, tx, capture); err != nil {
			return err
		}
	}
	var allowed bool
	switch capture.State {
	case ingest.ObservedEmpty:
		// A slot that ever had a lineage, or a database session no recorded
		// lineage explains, means that this empty database is not the first.
		err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM logical_container_lineages WHERE client=?1 AND container_slot=?2)
		  AND NOT EXISTS(SELECT 1 FROM logical_container_registrations WHERE client=?1 AND container_slot=?2 AND lineage<>'')
		  AND NOT EXISTS(SELECT 1 FROM usage_source_files s WHERE s.client=?1 AND s.source_kind='db-session' AND NOT EXISTS(
		    SELECT 1 FROM logical_container_lineages l WHERE l.client=?1
		      AND substr(s.path,1,length(?1)+length(l.lineage)+13)=?1||':db-session:'||l.lineage||':'))`,
			capture.Client, capture.ContainerKey).Scan(&allowed)
		if err != nil {
			return err
		}
	case ingest.FirstAdmission:
		return requireOneRow(tx.ExecContext(ctx, `INSERT INTO logical_container_lineages(client,lineage,container_slot,admitted_inventory_id,object_proof,adapter_proof)
		  VALUES(?,?,?,?,?,?) ON CONFLICT(client,lineage) DO NOTHING`,
			capture.Client, capture.Lineage, capture.ContainerKey, inventoryID, blob(capture.ObjectProof), blob(capture.AdapterProof)))
	default:
		// The slot is where the lineage was last proven. A moved or restored
		// database keeps its lineage.
		result, err := tx.ExecContext(ctx, `UPDATE logical_container_lineages SET container_slot=?,object_proof=?,adapter_proof=? WHERE client=? AND lineage=?`,
			capture.ContainerKey, blob(capture.ObjectProof), blob(capture.AdapterProof), capture.Client, capture.Lineage)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		allowed = changed == 1
	}
	if !allowed {
		return ErrContainerEvidence
	}
	return nil
}

// singleSlotLineage reports a client whose slot keeps one accounting lineage
// for good. OpenCode's lineage names the slot's accounts, not a database file:
// a replaced, restored or emptied database continues it, and no other slot may
// book into it.
func singleSlotLineage(client sourceid.Client) bool { return client == sourceid.OpenCode }

// admitSlotLineage runs in the transaction that commits the registration at
// the version the round read. A slot with a lineage only admits that lineage,
// with or without members. A slot without one admits a first lineage that no
// slot has yet; a true empty observation keeps its own branch in admitLineage.
func admitSlotLineage(ctx context.Context, tx *sql.Tx, capture ingest.ContainerCapture) error {
	var version int64
	var registered, owner string
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT version FROM logical_container_registrations WHERE client=?1 AND container_slot=?2),0),
	  coalesce((SELECT lineage FROM logical_container_registrations WHERE client=?1 AND container_slot=?2),''),
	  coalesce((SELECT container_slot FROM logical_container_lineages WHERE client=?1 AND lineage=?3),'')`,
		capture.Client, capture.ContainerKey, capture.Lineage).Scan(&version, &registered, &owner)
	if err != nil {
		return err
	}
	// A concurrent admission invalidates the read, not the proposed lineage.
	if version != int64(capture.RegistrationVersion) {
		return ErrCoverageConflict
	}
	switch capture.State {
	case ingest.FirstAdmission:
		if registered != "" || owner != "" {
			return ErrContainerEvidence
		}
	case ingest.KnownLineage:
		if registered != capture.Lineage || owner != capture.ContainerKey {
			return ErrContainerEvidence
		}
	}
	return nil
}

// blob keeps an absent proof distinct from SQL NULL.
func blob(value []byte) []byte {
	if value == nil {
		return []byte{}
	}
	return value
}

// CommitLogicalCoverage records one logical member in the transaction that
// writes its facts and cursor. It hits exactly the accepted row of the current
// round, epoch, container generation and captured token, or fails.
func (s *Store) CommitLogicalCoverage(ctx context.Context, tx *sql.Tx, inventoryID, slot string, mark ingest.LogicalMark, verifiedToken string) error {
	return s.commitLogicalCoverage(ctx, tx, inventoryID, slot, mark, verifiedToken, true)
}

// CommitHistoryCoverage keeps a finished range confirmable across rounds, but
// only a stable, settled receipt can advance the member to complete.
func (s *Store) CommitHistoryCoverage(ctx context.Context, tx *sql.Tx, inventoryID, slot string, mark ingest.LogicalMark, verifiedToken string, reusable bool) error {
	if s.isSessionIndex() || mark.Key.Client != sourceid.OpenCode {
		return ErrHistoryConflict
	}
	return s.commitLogicalCoverage(ctx, tx, inventoryID, slot, mark, verifiedToken, reusable)
}

func (s *Store) commitLogicalCoverage(ctx context.Context, tx *sql.Tx, inventoryID, slot string, mark ingest.LogicalMark, verifiedToken string, eligible bool) error {
	if mark.Domain != s.coverageDomain() || mark.CapturedToken == "" || verifiedToken != mark.CapturedToken {
		return ErrCoverageConflict
	}
	state := `'complete'`
	if !eligible {
		state = `'failed'`
	} else if !s.isSessionIndex() {
		// As for files, unresolved accounting evidence ends the read without
		// completing its coverage.
		state = `CASE WHEN EXISTS(SELECT 1 FROM usage_correction_evidence p WHERE p.client=c.container_client AND p.kind='pending' AND p.source_path=c.source_path)
		  THEN 'failed' ELSE 'complete' END`
	}
	return requireOneRow(tx.ExecContext(ctx, `UPDATE source_domain_checkpoints AS c SET committed_token=captured_token,state=`+state+`
	  WHERE c.inventory_id=? AND c.source_path=? AND c.bound_kind='logical' AND c.identity=? AND c.captured_token=?
	    AND c.container_client=? AND c.container_slot=?
	    AND EXISTS(SELECT 1 FROM inventory_containers k WHERE k.inventory_id=c.inventory_id AND k.client=c.container_client
	      AND k.container_slot=c.container_slot AND k.state='admitted' AND k.lineage=c.identity AND k.generation=?) AND `+s.currentRound("c"),
		inventoryID, mark.Key.Stored, mark.Lineage, mark.CapturedToken, mark.Key.Client, slot, mark.Generation))
}

// CompleteContainer ends a container once every accepted member is committed.
// It revalidates again, admits a container without members in the same
// transaction, and only then renews the slot's availability and observation.
func (s *Store) CompleteContainer(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator) error {
	if err := s.revalidateContainer(ctx, item, snapshot); err != nil {
		return err
	}
	capture, manifest := item.Capture, item.Manifest
	if manifest.MemberCount == 0 {
		if err := s.admitContainer(ctx, tx, inventoryID, item); err != nil {
			return err
		}
	}
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE inventory_containers AS c SET state='complete'
	  WHERE c.inventory_id=? AND c.client=? AND c.container_slot=? AND c.state='admitted' AND c.registration_version=?
	    AND c.lineage=? AND c.generation=? AND c.member_count=? AND c.members_digest=? AND `+s.currentRound("c"),
		inventoryID, capture.Client, capture.ContainerKey, int64(capture.RegistrationVersion), capture.Lineage, capture.Generation,
		manifest.MemberCount, manifest.MembersDigest)); err != nil {
		return err
	}
	if err := s.verifyContainers(ctx, tx, inventoryID, &containerSlot{capture.Client, capture.ContainerKey}); err != nil {
		return err
	}
	if s.isSessionIndex() {
		return nil
	}
	return s.recordAvailability(ctx, tx, `UPDATE logical_container_registrations SET availability='available',availability_revision=(SELECT revision FROM serving_generation WHERE singleton=1),
	  coverage_version=version,coverage_inventory_id=inventory_id,coverage_epoch=epoch,coverage_lineage=lineage,coverage_generation=generation,
	  coverage_members=?,coverage_digest=?,observed_at=(SELECT captured_at FROM inventory_runs r WHERE r.inventory_id=logical_container_registrations.inventory_id)
	  WHERE client=? AND container_slot=? AND version=? AND inventory_id=? AND lineage=? AND generation=?`,
		manifest.MemberCount, manifest.MembersDigest, capture.Client, capture.ContainerKey, int64(capture.RegistrationVersion)+1, inventoryID, capture.Lineage, capture.Generation)
}

// ContainerHeld reports a container whose members were all read to their
// captured token in the current round while insufficient history or accounting evidence
// holds at least one of them. Its enumeration may still settle absences, but
// CompleteContainer would refuse it.
func (s *Store) ContainerHeld(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer) (bool, error) {
	var held bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_containers k WHERE k.inventory_id=?1 AND k.client=?2 AND k.container_slot=?3
	    AND k.state='admitted' AND k.registration_version=?4 AND k.lineage=?5 AND k.generation=?6 AND k.member_count=?7 AND k.members_digest=?8 AND `+s.currentRound("k")+`)
	  AND EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=?1 AND c.container_client=?2 AND c.container_slot=?3 AND c.state='failed')
	  AND NOT EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=?1 AND c.container_client=?2 AND c.container_slot=?3
	    AND (c.state NOT IN ('complete','failed') OR c.committed_token IS NOT c.captured_token))`,
		inventoryID, item.Capture.Client, item.Capture.ContainerKey, int64(item.Capture.RegistrationVersion), item.Capture.Lineage, item.Capture.Generation,
		item.Manifest.MemberCount, item.Manifest.MembersDigest).Scan(&held)
	return held, err
}

// recordAvailability runs update as the last write of its transaction, after
// advancing the revision, so the slot records the revision it became visible in.
func (s *Store) recordAvailability(ctx context.Context, tx *sql.Tx, update string, args ...any) error {
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`)); err != nil {
		return err
	}
	return requireOneRow(tx.ExecContext(ctx, update, args...))
}

// verifyContainers recomputes the manifests of an inventory's containers from
// their member rows and, in the core database, matches the committed
// registration. A nil slot checks every container and requires completion.
func (s *Store) verifyContainers(ctx context.Context, tx *sql.Tx, inventoryID string, only *containerSlot) error {
	rows, err := tx.QueryContext(ctx, `SELECT client,container_slot,registration_version,committed_version,lineage_state,lineage,generation,member_count,members_digest,state FROM inventory_containers WHERE inventory_id=?`, inventoryID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type committedContainer struct {
		containerSlot
		registration, committed                  int64
		lineageState, lineage, generation, state string
		manifest                                 ingest.DomainManifest
	}
	var containers []committedContainer
	for rows.Next() {
		item := committedContainer{manifest: ingest.DomainManifest{Domain: s.coverageDomain()}}
		if err := rows.Scan(&item.client, &item.slot, &item.registration, &item.committed, &item.lineageState, &item.lineage, &item.generation, &item.manifest.MemberCount, &item.manifest.MembersDigest, &item.state); err != nil {
			return err
		}
		if only == nil || *only == item.containerSlot {
			containers = append(containers, item)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if only == nil && len(containers) > 0 {
		var current bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_runs r JOIN domain_coverage_heads h ON h.singleton=1 AND h.inventory_id=r.inventory_id
		  JOIN `+s.epochTable()+` g ON g.singleton=1 AND g.epoch=r.epoch WHERE r.inventory_id=?)`, inventoryID).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrCoverageIncomplete
		}
	}
	for _, item := range containers {
		if item.state != "complete" || item.lineageState == "" || (item.lineageState != "observed_empty") != (item.lineage != "") {
			return ErrCoverageIncomplete
		}
		marks, err := completeMembers(ctx, tx, inventoryID, item.containerSlot, item.lineage)
		if err != nil {
			return err
		}
		if ingest.NewDomainManifest(item.manifest.Domain, marks) != item.manifest {
			return ErrCoverageIncomplete
		}
		if s.isSessionIndex() {
			continue
		}
		var registered bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM logical_container_registrations WHERE client=? AND container_slot=?
		  AND version=? AND inventory_id=? AND lineage=? AND generation=?)`, item.client, item.slot, item.registration+1, inventoryID, item.lineage, item.generation).Scan(&registered); err != nil {
			return err
		}
		if !registered || item.committed != item.registration+1 {
			return ErrCoverageIncomplete
		}
	}
	return nil
}

// verifyCompleteRun checks the containers of a finished run in one view.
func (s *Store) verifyCompleteRun(ctx context.Context, inventoryID string) error {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return s.verifyContainers(ctx, tx, inventoryID, nil)
}

func completeMembers(ctx context.Context, tx *sql.Tx, inventoryID string, slot containerSlot, lineage string) ([]ingest.LogicalMark, error) {
	rows, err := tx.QueryContext(ctx, `SELECT source_path,captured_token,state='complete' AND committed_token IS captured_token AND identity=?
	  FROM source_domain_checkpoints WHERE inventory_id=? AND container_client=? AND container_slot=?`, lineage, inventoryID, slot.client, slot.slot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var marks []ingest.LogicalMark
	for rows.Next() {
		var mark ingest.LogicalMark
		var complete bool
		if err := rows.Scan(&mark.Key.Stored, &mark.CapturedToken, &complete); err != nil {
			return nil, err
		}
		if !complete {
			return nil, ErrCoverageIncomplete
		}
		marks = append(marks, mark)
	}
	return marks, rows.Err()
}

// ContainerFailureKind is why a round could not observe a container.
type ContainerFailureKind string

const (
	ContainerMissing    ContainerFailureKind = "missing"
	ContainerUnreadable ContainerFailureKind = "unreadable"
	// ContainerUnproven is a readable container whose continuity with the
	// registered lineage could not be proven.
	ContainerUnproven ContainerFailureKind = "unproven"
)

// ContainerFailure ends one slot of the current round without coverage.
type ContainerFailure struct {
	Container ingest.Container
	// RegistrationVersion is the version the round read before its capture.
	RegistrationVersion uint64
	Kind                ContainerFailureKind
}

// InvalidateContainer commits, in one transaction, that the current round
// could not observe a container: the slot's coverage row and unfinished
// members end, and a registered slot becomes unavailable. The registration,
// lineage history, counted usage and last successful observation stay. A slot
// that was never registered stays unregistered.
func (s *Store) InvalidateContainer(ctx context.Context, inventoryID string, failure ContainerFailure) error {
	client, slot, version := failure.Container.Client, failure.Container.Slot, int64(failure.RegistrationVersion)
	if _, known := sourceid.LookupClient(string(client)); s.readOnly || !known || slot == "" ||
		(failure.Kind != ContainerMissing && failure.Kind != ContainerUnreadable && failure.Kind != ContainerUnproven) {
		return errors.New("invalid container failure")
	}
	tx, release, err := beginReservedWrite(ctx, s.DB, "UPDATE inventory_runs SET state=state WHERE 0")
	if err != nil {
		return err
	}
	defer release()
	if err := requireOneRow(tx.ExecContext(ctx, `INSERT INTO inventory_containers(inventory_id,client,container_slot,registration_version,state)
	  SELECT run.inventory_id,?,?,?,? FROM inventory_runs run WHERE run.inventory_id=? AND `+s.currentRound("run")+`
	  ON CONFLICT(inventory_id,client,container_slot) DO UPDATE SET state=excluded.state WHERE inventory_containers.registration_version=excluded.registration_version`,
		client, slot, version, failure.Kind, inventoryID)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE source_domain_checkpoints SET state='failed' WHERE inventory_id=? AND container_client=? AND container_slot=? AND state='pending'`, inventoryID, client, slot); err != nil {
		return err
	}
	if !s.isSessionIndex() {
		// The round may already have admitted this slot itself.
		var expected int64
		var registered bool
		if err := tx.QueryRowContext(ctx, `SELECT max(registration_version,committed_version),EXISTS(SELECT 1 FROM logical_container_registrations WHERE client=?1 AND container_slot=?2)
		  FROM inventory_containers WHERE inventory_id=?3 AND client=?1 AND container_slot=?2`, client, slot, inventoryID).Scan(&expected, &registered); err != nil {
			return err
		}
		if registered != (expected != 0) {
			return ErrCoverageConflict
		}
		if registered {
			if singleSlotLineage(client) {
				if err := demoteOpenCodeCurrent(ctx, tx, slot); err != nil {
					return err
				}
			}
			// A history sweep never continues on an object that a round could
			// not observe; its committed pages and receipts stay.
			if err := s.recordAvailability(ctx, tx, `UPDATE logical_container_registrations SET version=version+1,availability=?,availability_revision=(SELECT revision FROM serving_generation WHERE singleton=1),
			  inventory_id=?,epoch=(SELECT epoch FROM inventory_runs WHERE inventory_id=?),history_source_object=NULL WHERE client=? AND container_slot=? AND version=?`,
				failure.Kind, inventoryID, inventoryID, client, slot, expected); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE inventory_containers SET committed_version=? WHERE inventory_id=? AND client=? AND container_slot=?`, expected+1, inventoryID, client, slot); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// containerObservation is what CompleteContainer and CompleteHistorySweep
// record about a slot. Its zero value is that of a slot nothing completed yet.
type containerObservation struct {
	availability                                 string
	revision, version, epoch, members            int64
	inventoryID, lineage, generation, digest, at string
	historyAt                                    sql.NullString
}

// WithdrawContainer takes back that the current round completed a container,
// for a round that finds afterwards, but before anything was published from
// it, that the container is not the one it read. The slot's earlier
// observation is its last again, as if the round had stopped before the
// completion: the registration, lineage, counted usage and committed pages
// stay. The inventory is pending again, and the caller ends it.
//
// before is the registration the round read before its capture. A slot that
// another round has registered since is refused with ErrCoverageConflict.
func (s *Store) WithdrawContainer(ctx context.Context, inventoryID string, container ingest.Container, before ContainerRegistration) error {
	if s.readOnly {
		return errors.New("invalid container withdrawal")
	}
	tx, release, err := beginReservedWrite(ctx, s.DB, "UPDATE inventory_runs SET state=state WHERE 0")
	if err != nil {
		return err
	}
	defer release()
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE inventory_runs SET state='pending' WHERE inventory_id=? AND state IN ('pending','partial','update_pending','complete')
	  AND inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1) AND epoch=(SELECT epoch FROM `+s.epochTable()+` WHERE singleton=1)`, inventoryID)); err != nil {
		return err
	}
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE inventory_containers SET state='admitted' WHERE inventory_id=? AND client=? AND container_slot=? AND state='complete' AND registration_version=?`,
		inventoryID, container.Client, container.Slot, int64(before.Version))); err != nil {
		return err
	}
	if s.isSessionIndex() {
		if err := requireOneRow(tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`)); err != nil {
			return err
		}
		return tx.Commit()
	}
	observed := before.observed
	if err := s.recordAvailability(ctx, tx, `UPDATE logical_container_registrations SET availability=?,availability_revision=?,coverage_version=?,coverage_inventory_id=?,
	  coverage_epoch=?,coverage_lineage=?,coverage_generation=?,coverage_members=?,coverage_digest=?,observed_at=?,history_observed_at=?
	  WHERE client=? AND container_slot=? AND version=? AND coverage_version=version AND coverage_inventory_id=?`,
		observed.availability, observed.revision, observed.version, observed.inventoryID, observed.epoch, observed.lineage, observed.generation, observed.members, observed.digest, observed.at, observed.historyAt,
		container.Client, container.Slot, int64(before.Version)+1, inventoryID); err != nil {
		return err
	}
	return tx.Commit()
}

// ContainerCoverageState answers whether the last committed observation of a
// container still proves its usage. The zero value never proves anything.
type ContainerCoverageState int

const (
	// ContainerUnconfirmed means no conclusion is possible: the committed
	// evidence is incomplete or contradictory, or, with an error, the query
	// itself failed. It must not be read as unregistered or as proven empty.
	ContainerUnconfirmed ContainerCoverageState = iota
	// ContainerUnregistered proves that the slot has no committed registration.
	ContainerUnregistered
	// ContainerCovered has complete committed evidence, possibly for zero members.
	ContainerCovered
	// ContainerUnavailable is a registered container that a later round found
	// missing or unreadable.
	ContainerUnavailable
)

// ContainerCoverage is the committed state of one container slot.
type ContainerCoverage struct {
	State ContainerCoverageState
	// Failure is set for ContainerUnavailable, and for ContainerUnconfirmed
	// when a round committed that it could not prove continuity.
	Failure ContainerFailureKind
	Lineage string
	Members int
	Version uint64
	// Epoch and Revision identify the commit that set this availability.
	Epoch, Revision int64
	// ObservedAt is the last successful observation. It survives failures.
	ObservedAt string
}

// ReadContainerCoverage answers a cold read for one container slot from
// committed core metadata, bounded by the serving identity budget. It opens no
// source and waits for no round. An error always comes with
// ContainerUnconfirmed.
func ReadContainerCoverage(ctx context.Context, stateRoot string, container ingest.Container) (ContainerCoverage, error) {
	return readContainerCoverageWithin(ctx, stateRoot, container, servingIdentityBudget)
}

func readContainerCoverageWithin(ctx context.Context, stateRoot string, container ingest.Container, budget time.Duration) (ContainerCoverage, error) {
	coverage, err := readContainerCoverage(ctx, stateRoot, container, budget)
	if err != nil {
		return ContainerCoverage{}, err
	}
	return coverage, nil
}

// containerCoverageRead runs between the two views. Tests replace it.
var containerCoverageRead = func() {}

func readContainerCoverage(ctx context.Context, stateRoot string, container ingest.Container, budget time.Duration) (ContainerCoverage, error) {
	return readContainerView(ctx, stateRoot, container, budget, queryContainerCoverage)
}

// readContainerView runs one bounded query about a slot in two views of the
// core database, which must agree.
func readContainerView[T comparable](ctx context.Context, stateRoot string, container ingest.Container, budget time.Duration, query func(context.Context, *sql.Tx, ingest.Container) (T, error)) (T, error) {
	var none T
	if _, known := sourceid.LookupClient(string(container.Client)); !known || container.Slot == "" {
		return none, errors.New("invalid container slot")
	}
	root, err := platform.GuardStateRoot(stateRoot)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	path := filepath.Join(root, "agentdeck.sqlite3")
	before := make(map[string]*syscall.Stat_t, 2)
	for _, item := range []string{root, path} {
		if before[item], err = privateServingPath(item, item == root); err != nil {
			return none, err
		}
	}
	db, release, err := acquireReadOnlySQL(ctx, path, "identity")
	if err != nil {
		return none, err
	}
	defer release()
	view := func() (result T, err error) {
		err = inReadTransaction(ctx, db, func(tx *sql.Tx) (err error) {
			result, err = query(ctx, tx, container)
			return err
		})
		return result, err
	}
	first, err := view()
	if err != nil {
		return none, err
	}
	containerCoverageRead()
	// A second view must agree about this slot. Other slots, clients and the
	// global revision may move without changing the answer.
	second, err := view()
	if err != nil {
		return none, err
	}
	if first != second {
		return none, errors.New("container coverage changed during the read")
	}
	for item, original := range before {
		current, err := privateServingPath(item, item == root)
		if err != nil || current.Dev != original.Dev || current.Ino != original.Ino {
			return none, errors.New("state changed during the container coverage read")
		}
	}
	return second, nil
}

// coverageContradicted compares a registration r with the inventory that
// proved its slot, which is reclaimed after later rounds.
const coverageContradicted = `EXISTS(SELECT 1 FROM inventory_runs i WHERE i.inventory_id=r.coverage_inventory_id) AND NOT EXISTS(
	    SELECT 1 FROM inventory_containers c JOIN inventory_runs i USING(inventory_id) WHERE c.inventory_id=r.coverage_inventory_id AND c.client=r.client
	      AND c.container_slot=r.container_slot AND c.state='complete' AND c.committed_version=r.coverage_version AND c.lineage=r.coverage_lineage
	      AND c.generation=r.coverage_generation AND c.member_count=r.coverage_members AND c.members_digest=r.coverage_digest AND i.epoch=r.coverage_epoch)`

func queryContainerCoverage(ctx context.Context, tx *sql.Tx, container ingest.Container) (ContainerCoverage, error) {
	var schema, storage int
	var epoch, revision int64
	if err := tx.QueryRowContext(ctx, `SELECT m.version,g.schema_version,g.revision,d.epoch FROM schema_metadata m JOIN serving_generation g ON g.singleton=1 JOIN derived_snapshot_generation d ON d.singleton=1`).Scan(&schema, &storage, &revision, &epoch); err != nil {
		return ContainerCoverage{}, err
	}
	if err := errors.Join(checkSchemaAhead(schema, CurrentSchemaVersion), checkSchemaAhead(storage, ServingStorageVersion)); err != nil {
		return ContainerCoverage{}, err
	}
	if schema < IncrementalIngestSchemaVersion || storage != ServingStorageVersion || epoch <= 0 {
		return ContainerCoverage{}, fmt.Errorf("%w: container registry", ErrMigrationRequired)
	}
	var result ContainerCoverage
	var availability string
	var evidence struct {
		epoch, coverageEpoch, version            int64
		inventoryID, lineage, generation, digest string
		contradicted                             bool
	}
	// The inventory that proved the slot is reclaimed after later rounds. While
	// it is still there it must agree with the copy kept in the registration.
	err := tx.QueryRowContext(ctx, `SELECT version,availability,availability_revision,epoch,lineage,observed_at,
	  coverage_version,coverage_inventory_id,coverage_epoch,coverage_lineage,coverage_generation,coverage_members,coverage_digest,`+coverageContradicted+`
	  FROM logical_container_registrations r WHERE client=? AND container_slot=?`, container.Client, container.Slot).Scan(
		&result.Version, &availability, &result.Revision, &evidence.epoch, &result.Lineage, &result.ObservedAt,
		&evidence.version, &evidence.inventoryID, &evidence.coverageEpoch, &evidence.lineage, &evidence.generation, &result.Members, &evidence.digest, &evidence.contradicted)
	if errors.Is(err, sql.ErrNoRows) {
		return ContainerCoverage{State: ContainerUnregistered, Epoch: epoch}, nil
	}
	if err != nil {
		return ContainerCoverage{}, err
	}
	result.Epoch = evidence.epoch
	switch {
	case evidence.epoch != epoch || result.Revision > revision:
		// Restored or replaced state: nothing here was proven on this root.
	case availability == string(ContainerMissing) || availability == string(ContainerUnreadable):
		result.State, result.Failure = ContainerUnavailable, ContainerFailureKind(availability)
	case availability == string(ContainerUnproven):
		if result.Revision > 0 {
			result.Failure = ContainerUnproven
		}
	case evidence.coverageEpoch != epoch || evidence.version <= 0 || uint64(evidence.version) > result.Version || evidence.inventoryID == "" ||
		evidence.generation == "" || evidence.lineage != result.Lineage || result.ObservedAt == "" || evidence.contradicted:
	case result.Members == 0 && evidence.digest != ingest.NewDomainManifest(ingest.DomainUsage, nil).MembersDigest,
		evidence.digest == "", result.Lineage == "" && result.Members != 0:
	default:
		result.State = ContainerCovered
	}
	return result, nil
}

// OpenCodeHistoryState is what committed evidence proves about the usage
// history of an OpenCode slot, beside the four coverage states.
type OpenCodeHistoryState int

const (
	// OpenCodeHistoryUnproven means that nothing beyond the coverage state is
	// proven. Counted usage may still exist.
	OpenCodeHistoryUnproven OpenCodeHistoryState = iota
	// OpenCodeHistoryPartial is an import, or a recovery scan after a failure
	// that the coverage state still names, with committed pages: a part of the
	// history is counted, and what is current still waits. No scan has to be
	// running.
	OpenCodeHistoryPartial
	// OpenCodeHistoryComplete is a covered slot whose last complete
	// observation was a history sweep.
	OpenCodeHistoryComplete
)

// OpenCodeHistory is the cold answer for an OpenCode slot. The coverage is
// what ReadContainerCoverage returns.
type OpenCodeHistory struct {
	ContainerCoverage
	History OpenCodeHistoryState
	// HistoryObservedAt is when the last complete history sweep was captured.
	// It survives failures and restores.
	HistoryObservedAt string
}

// ReadOpenCodeHistory answers a cold read for one OpenCode slot like
// ReadContainerCoverage, with its budget and rules, and explains in the same
// view whether an unconfirmed or unavailable slot has a history that is being
// read. The four coverage states do not change.
func ReadOpenCodeHistory(ctx context.Context, stateRoot string, container ingest.Container) (OpenCodeHistory, error) {
	return readOpenCodeHistoryWithin(ctx, stateRoot, container, servingIdentityBudget)
}

func readOpenCodeHistoryWithin(ctx context.Context, stateRoot string, container ingest.Container, budget time.Duration) (OpenCodeHistory, error) {
	if !singleSlotLineage(container.Client) {
		return OpenCodeHistory{}, errors.New("invalid container slot")
	}
	return readContainerView(ctx, stateRoot, container, budget, queryOpenCodeHistory)
}

func queryOpenCodeHistory(ctx context.Context, tx *sql.Tx, container ingest.Container) (OpenCodeHistory, error) {
	coverage, err := queryContainerCoverage(ctx, tx, container)
	if err != nil {
		return OpenCodeHistory{}, err
	}
	var schema int
	if err := tx.QueryRowContext(ctx, `SELECT version FROM schema_metadata`).Scan(&schema); err != nil {
		return OpenCodeHistory{}, err
	}
	if schema < LogicalRecordPagesSchemaVersion {
		return OpenCodeHistory{}, fmt.Errorf("%w: history pages", ErrMigrationRequired)
	}
	result := OpenCodeHistory{ContainerCoverage: coverage}
	if coverage.State == ContainerUnregistered {
		return result, nil
	}
	// A failure clears the sweep's object in the commit that records it, so a
	// slot with an object has a sweep admitted after its last failure. The
	// receipt must be one that a page or confirmation of that sweep committed
	// under this lineage and object. A slot whose last round completed is not
	// being read for the first time: if its coverage is no proof, the evidence
	// is in conflict. Only a proven empty slot without a lineage can gain its
	// first history and still be available: that proof stays valid for its own
	// time and says nothing about the pages since. As for coverage, the round's
	// inventory may be reclaimed, and must agree while it is there.
	var reading bool
	err = tx.QueryRowContext(ctx, `SELECT coalesce(r.history_observed_at,''),
	  (r.availability<>'available' OR r.coverage_members=0 AND r.coverage_lineage='' AND r.coverage_digest=?3 AND r.coverage_epoch=d.epoch
	    AND r.coverage_version>0 AND r.coverage_version<r.version AND r.coverage_inventory_id<>'' AND r.coverage_generation<>'' AND r.observed_at<>'' AND NOT (`+coverageContradicted+`))
	  AND r.epoch=d.epoch AND r.availability_revision<=g.revision AND r.lineage<>''
	  AND r.history_sweep_id IS NOT NULL AND r.history_sweep_id<>'' AND r.history_source_object IS NOT NULL
	  AND EXISTS(SELECT 1 FROM opencode_session_state s WHERE s.container_slot=r.container_slot AND s.history_sweep_id=r.history_sweep_id
	    AND substr(s.source_key,1,length(r.lineage)+21)='opencode:db-session:'||r.lineage||':'
	    AND json_extract(s.head_evidence,'$.history.sweep')=r.history_sweep_id
	    AND json_extract(s.head_evidence,'$.history.object')=lower(hex(r.history_source_object)))
	  AND (NOT EXISTS(SELECT 1 FROM inventory_runs i WHERE i.inventory_id=r.inventory_id) OR EXISTS(
	    SELECT 1 FROM inventory_containers c JOIN inventory_runs i USING(inventory_id) WHERE c.inventory_id=r.inventory_id AND c.client=r.client
	      AND c.container_slot=r.container_slot AND c.state='admitted' AND c.committed_version=r.version AND c.lineage=r.lineage
	      AND c.generation=r.generation AND i.epoch=r.epoch))
	  FROM logical_container_registrations r JOIN derived_snapshot_generation d ON d.singleton=1 JOIN serving_generation g ON g.singleton=1
	  WHERE r.client=?1 AND r.container_slot=?2`, container.Client, container.Slot, ingest.NewDomainManifest(ingest.DomainUsage, nil).MembersDigest).Scan(&result.HistoryObservedAt, &reading)
	if err != nil {
		return OpenCodeHistory{}, err
	}
	switch {
	case coverage.State == ContainerCovered && result.HistoryObservedAt == coverage.ObservedAt:
		result.History = OpenCodeHistoryComplete
	case coverage.State != ContainerCovered && reading:
		result.History = OpenCodeHistoryPartial
	}
	return result, nil
}

// RegisteredCoverage is the cold answer for every registered slot of an open
// core database, each as ReadContainerCoverage or, for OpenCode, as
// ReadOpenCodeHistory gives it. All of them come from one read view, whose
// epoch and revision are returned with them.
type RegisteredCoverage struct {
	Epoch, Revision int64
	Slots           []OpenCodeHistory
}

// ReadRegisteredCoverage shares the reader's original deadline and identity
// connection profile with the two generation checks.
func (r *ServingGenerationReader) ReadRegisteredCoverage() (RegisteredCoverage, error) {
	return readRegisteredCoverage(r.ctx, r.core)
}

// ReadRegisteredCoverage uses the same short SQLite busy timeout as file
// verification. One deadline covers pool acquisition and the entire snapshot.
func ReadRegisteredCoverage(ctx context.Context, stateRoot string) (RegisteredCoverage, error) {
	reader, err := OpenServingGenerationReader(ctx, stateRoot)
	if err != nil {
		return RegisteredCoverage{}, err
	}
	defer reader.Close()
	return reader.ReadRegisteredCoverage()
}

func readRegisteredCoverage(ctx context.Context, db *sql.DB) (result RegisteredCoverage, err error) {
	err = inReadTransaction(ctx, db, func(tx *sql.Tx) error {
		var registry bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='logical_container_registrations')`).Scan(&registry); err != nil || !registry {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT d.epoch,g.revision FROM derived_snapshot_generation d JOIN serving_generation g ON g.singleton=1 WHERE d.singleton=1`).Scan(&result.Epoch, &result.Revision); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT client,container_slot FROM logical_container_registrations ORDER BY client,container_slot`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var slots []ingest.Container
		for rows.Next() {
			var slot ingest.Container
			if err := rows.Scan(&slot.Client, &slot.Slot); err != nil {
				return err
			}
			slots = append(slots, slot)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, slot := range slots {
			var item OpenCodeHistory
			if singleSlotLineage(slot.Client) {
				item, err = queryOpenCodeHistory(ctx, tx, slot)
			} else {
				item.ContainerCoverage, err = queryContainerCoverage(ctx, tx, slot)
			}
			if err != nil {
				return err
			}
			result.Slots = append(result.Slots, item)
		}
		return nil
	})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return RegisteredCoverage{}, err
	}
	return result, nil
}

// SessionLogicalCursor is the committed position of one logical source in the
// session index.
type SessionLogicalCursor struct {
	Key                 sourceid.Key
	FormatID            string
	Revision            int
	Lineage, Generation string
	AdapterCursor       string
}

// SaveSessionLogicalCursor belongs in the transaction that writes the source's
// search projection and coverage. Another client or lineage never takes over
// an existing key.
func (s *Store) SaveSessionLogicalCursor(ctx context.Context, tx *sql.Tx, cursor SessionLogicalCursor) error {
	if !s.isSessionIndex() {
		return errors.New("logical session cursors belong to the session index")
	}
	if key, ok := sourceid.ParseStored(cursor.Key.Stored, sourceid.RowIdentity{Client: cursor.Key.Client, Kind: cursor.Key.Kind}); !ok || key != cursor.Key || key.Kind != sourceid.DBSession {
		return errors.New("invalid logical session cursor")
	}
	return requireOneRow(tx.ExecContext(ctx, `INSERT INTO session_logical_cursors(source_key,client,source_kind,format_id,revision,lineage,committed_generation,adapter_cursor)
	  VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(source_key) DO UPDATE SET format_id=excluded.format_id,revision=excluded.revision,
	  committed_generation=excluded.committed_generation,adapter_cursor=excluded.adapter_cursor
	  WHERE session_logical_cursors.client=excluded.client AND session_logical_cursors.source_kind=excluded.source_kind AND session_logical_cursors.lineage=excluded.lineage`,
		cursor.Key.Stored, cursor.Key.Client, cursor.Key.Kind, cursor.FormatID, cursor.Revision, cursor.Lineage, cursor.Generation, cursor.AdapterCursor))
}

// SessionLogicalCursor reads a committed cursor. found is false for a source
// that never committed one.
func (s *Store) SessionLogicalCursor(ctx context.Context, key sourceid.Key) (cursor SessionLogicalCursor, found bool, err error) {
	cursor.Key = key
	err = s.DB.QueryRowContext(ctx, `SELECT format_id,revision,lineage,committed_generation,adapter_cursor FROM session_logical_cursors WHERE source_key=? AND client=? AND source_kind=?`,
		key.Stored, key.Client, key.Kind).Scan(&cursor.FormatID, &cursor.Revision, &cursor.Lineage, &cursor.Generation, &cursor.AdapterCursor)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionLogicalCursor{}, false, nil
	}
	return cursor, err == nil, err
}

// ErrHistoryConflict reports a history page or member confirmation whose
// round, sweep, object, position or receipt is no longer the committed one.
// Nothing of the refused transaction is kept.
var ErrHistoryConflict = fmt.Errorf("%w: history sweep", ErrCoverageConflict)

// HistorySweep is the slot sweep a history write belongs to. ID is a fixed
// manifest that rounds read in pages; Prior is the sweep it replaces, empty
// for a slot's first and after a sweep without members, which leaves the slot
// bound to none. Object identifies the database the sweep reads. A sweep
// continues only on the same object; another one, or a slot a round could not
// observe since, needs a new sweep.
type HistorySweep struct {
	ID, Prior string
	Object    []byte
}

// AdmitHistoryRound runs first in every history page or confirmation
// transaction. It revalidates the container, admits it with the round's first
// history write, so that a first page commits the registration and lineage
// with its facts, and binds the slot to the sweep. Later writes of the round
// must name the same sweep and object. The registration must still be the one
// this round committed.
func (s *Store) AdmitHistoryRound(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator, sweep HistorySweep) error {
	if err := s.revalidateContainer(ctx, item, snapshot); err != nil {
		return err
	}
	capture, manifest := item.Capture, item.Manifest
	if !singleSlotLineage(capture.Client) || s.isSessionIndex() || sweep.ID == "" || len(sweep.Object) == 0 ||
		len(sweep.Object) > maxContainerProofBytes || capture.Lineage == "" || manifest.MemberCount == 0 {
		return errors.New("invalid history round")
	}
	var state string
	err := tx.QueryRowContext(ctx, `SELECT c.state FROM inventory_containers c WHERE c.inventory_id=? AND c.client=? AND c.container_slot=?
	  AND c.registration_version=? AND c.lineage=? AND c.generation=? AND c.member_count=? AND c.members_digest=? AND `+s.currentRound("c"),
		inventoryID, capture.Client, capture.ContainerKey, int64(capture.RegistrationVersion), capture.Lineage, capture.Generation,
		manifest.MemberCount, manifest.MembersDigest).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHistoryConflict
	}
	if err != nil {
		return err
	}
	switch state {
	case "pending":
		if err := s.admitContainer(ctx, tx, inventoryID, item); err != nil {
			return err
		}
	case "admitted":
	default:
		return ErrHistoryConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE logical_container_registrations SET history_sweep_id=?1,history_source_object=?2
	  WHERE client=?3 AND container_slot=?4 AND version=?5 AND inventory_id=?6 AND lineage=?7
	    AND ((coalesce(history_sweep_id,'')=?1 AND history_source_object IS NOT NULL AND history_source_object=?2
	      AND (?8='' OR EXISTS(SELECT 1 FROM opencode_session_state s WHERE s.container_slot=?4 AND s.history_sweep_id=?1
	        AND json_extract(s.head_evidence,'$.history.sweep')=?1 AND json_extract(s.head_evidence,'$.history.object')=lower(hex(?2))
	        AND json_extract(s.head_evidence,'$.history.prior')=?8)))
	      OR (?9 AND ?1<>?8 AND coalesce(history_sweep_id,'')=?8))`,
		sweep.ID, sweep.Object, capture.Client, capture.ContainerKey, int64(capture.RegistrationVersion)+1, inventoryID, capture.Lineage, sweep.Prior, state == "pending")
	if err := requireOneRow(result, err); err != nil {
		return ErrHistoryConflict
	}
	return nil
}

// CarryHistoryCoverage is the set form of a same-sweep member confirmation.
// The current inventory supplies the tokens. A prior history receipt is never
// itself a token, and a receipt of another range or object cannot be carried.
func (s *Store) CarryHistoryCoverage(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator, sweep HistorySweep, marks []ingest.LogicalMark) error {
	if err := s.AdmitHistoryRound(ctx, tx, inventoryID, item, snapshot, sweep); err != nil {
		return err
	}
	capture := item.Capture
	members := make([][2]string, 0, len(marks))
	for _, mark := range marks {
		if mark.Key.Client != capture.Client || mark.Lineage != capture.Lineage || mark.Domain != item.Manifest.Domain ||
			mark.Generation != capture.Generation || mark.CapturedToken == "" {
			return ErrHistoryConflict
		}
		members = append(members, [2]string{mark.Key.Stored, mark.CapturedToken})
	}
	encoded, err := json.Marshal(members)
	if err != nil {
		return err
	}
	// Drive the joins from the accepted marks. Otherwise SQLite can start
	// with the receipt index and walk the entire JSON array for each receipt.
	changed, err := tx.ExecContext(ctx, `WITH verified AS MATERIALIZED (
	  SELECT c.rowid AS checkpoint,
	    CASE WHEN json_extract(s.head_evidence,'$.history.state') IS NOT 'reusable'
	      OR c.source_path IN (SELECT p.source_path FROM usage_correction_evidence p WHERE p.client=?3 AND p.kind='pending')
	      THEN 'failed' ELSE 'complete' END AS state
	  FROM json_each(?1) m
	  CROSS JOIN source_domain_checkpoints c ON c.inventory_id=?2 AND c.source_path=json_extract(m.value,'$[0]')
	  CROSS JOIN opencode_session_state s ON s.source_key=c.source_path
	  WHERE c.container_client=?3 AND c.container_slot=?4 AND c.identity=?5
	    AND c.bound_kind='logical' AND c.state='pending' AND c.committed_token IS NULL
	    AND c.captured_token=json_extract(m.value,'$[1]')
	    AND s.container_slot=?4 AND s.history_sweep_id=?6 AND s.history_done=1 AND s.history_after=s.history_upper
	    AND s.history_upper<>'' AND s.history_resume_digest<>''
	    AND json_extract(s.head_evidence,'$.history.sweep')=?6 AND json_extract(s.head_evidence,'$.history.object')=lower(hex(?7))
	    AND json_extract(s.head_evidence,'$.history.upper')=s.history_upper
	    AND json_extract(s.head_evidence,'$.history.resume')=s.history_resume_digest AND `+s.currentRound("c")+`
	  )
	  UPDATE source_domain_checkpoints AS c SET committed_token=c.captured_token,state=verified.state
	  FROM verified WHERE c.rowid=verified.checkpoint`,
		string(encoded), inventoryID, capture.Client, capture.ContainerKey, capture.Lineage, sweep.ID, sweep.Object)
	if err != nil {
		return err
	}
	count, err := changed.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(len(marks)) {
		return ErrHistoryConflict
	}
	return nil
}

// RequireHistoryMember checks that the round accepted the member with this
// captured token. committed reports that the round already committed it;
// otherwise the round still waits for it.
func (s *Store) RequireHistoryMember(ctx context.Context, tx *sql.Tx, inventoryID, slot string, mark ingest.LogicalMark) (committed bool, err error) {
	var state string
	var token sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT c.state,c.committed_token FROM source_domain_checkpoints c WHERE c.inventory_id=? AND c.source_path=? AND c.bound_kind='logical'
	  AND c.identity=? AND c.captured_token=? AND c.container_client=? AND c.container_slot=? AND `+s.currentRound("c"),
		inventoryID, mark.Key.Stored, mark.Lineage, mark.CapturedToken, mark.Key.Client, slot).Scan(&state, &token)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, ErrHistoryConflict
	case err != nil:
		return false, err
	case state == "pending" && !token.Valid:
		return false, nil
	case state != "pending" && token.String == mark.CapturedToken:
		return true, nil
	}
	return false, ErrHistoryConflict
}

// CompleteHistorySweep ends a history sweep's round once every member is
// confirmed: CompleteContainer, and the slot records when its last complete
// history sweep was captured. A sweep without members ends the slot's earlier
// one: none of its receipts may be reused, and the next sweep has no prior. It
// hides no source; only a complete current list may confirm an absence.
func (s *Store) CompleteHistorySweep(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator) error {
	if !singleSlotLineage(item.Capture.Client) || s.isSessionIndex() {
		return errors.New("invalid history round")
	}
	if err := s.CompleteContainer(ctx, tx, inventoryID, item, snapshot); err != nil {
		return err
	}
	// CompleteContainer advanced the revision; this is the same visible change.
	return requireOneRow(tx.ExecContext(ctx, `UPDATE logical_container_registrations SET history_observed_at=observed_at,
	  history_sweep_id=CASE WHEN coverage_members>0 THEN history_sweep_id END,
	  history_source_object=CASE WHEN coverage_members>0 THEN history_source_object END
	  WHERE client=? AND container_slot=? AND version=? AND inventory_id=?`,
		item.Capture.Client, item.Capture.ContainerKey, int64(item.Capture.RegistrationVersion)+1, inventoryID))
}
