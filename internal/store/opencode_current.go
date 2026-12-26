package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrCurrentConflict reports a current projection write whose round, member,
// stage or pointer is no longer the committed one. Nothing of the refused
// transaction is kept.
var ErrCurrentConflict = fmt.Errorf("%w: current projection", ErrCoverageConflict)

// RequireCurrentRound checks that a current projection write belongs to the
// pending round that holds the coverage head, and that the slot is registered
// with the round's lineage, by an earlier round or by this one's first history
// page. It admits nothing: the current projection advances no registration and
// no history coverage. A nil snapshot skips the container's revalidation, for
// a write that publishes nothing the container proves.
//
// untouched reports that no history write has admitted the container in this
// round, so that the accepted manifest still describes everything the round
// knows.
func (s *Store) RequireCurrentRound(ctx context.Context, tx *sql.Tx, inventoryID string, item InventoryContainer, snapshot ContainerRevalidator) (untouched bool, err error) {
	if !singleSlotLineage(item.Capture.Client) || s.isSessionIndex() || s.readOnly {
		return false, errors.New("invalid current round")
	}
	if snapshot != nil {
		err = s.revalidateContainer(ctx, item, snapshot)
	} else {
		err = validateContainer(s.coverageDomain(), item)
	}
	if err != nil {
		return false, err
	}
	capture, manifest := item.Capture, item.Manifest
	err = tx.QueryRowContext(ctx, `SELECT c.state='pending' FROM inventory_containers c
	  JOIN logical_container_registrations r ON r.client=c.client AND r.container_slot=c.container_slot AND r.lineage=c.lineage
	  WHERE c.inventory_id=? AND c.client=? AND c.container_slot=? AND c.registration_version=? AND c.lineage=? AND c.lineage<>'' AND c.generation=?
	    AND c.member_count=? AND c.members_digest=?
	    AND (c.state='pending' AND r.version=c.registration_version
	      OR c.state IN ('admitted','complete') AND r.version=c.committed_version AND r.inventory_id=c.inventory_id) AND `+s.currentRound("c"),
		inventoryID, capture.Client, capture.ContainerKey, int64(capture.RegistrationVersion), capture.Lineage, capture.Generation,
		manifest.MemberCount, manifest.MembersDigest).Scan(&untouched)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrCurrentConflict
	}
	return untouched, err
}

// SwitchOpenCodeCurrent moves a session's current pointer to the generation
// staged after the given one, removes every other generation's current and
// retained records, and publishes the change. It belongs in the transaction
// that writes the generation's cumulative counts and receipt.
func SwitchOpenCodeCurrent(ctx context.Context, tx *sql.Tx, key string, from int64) error {
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_generation=current_generation+1
	  WHERE source_key=? AND current_generation=?`, key, from)); err != nil {
		if errors.Is(err, ErrCoverageConflict) {
			return ErrCurrentConflict
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM opencode_record_state WHERE record_kind IN ('current','retained') AND source_key=? AND generation<>?`, key, from+1); err != nil {
		return err
	}
	return MarkOpenCodeCurrentChanged(ctx, tx)
}

// MarkOpenCodeCurrentChanged publishes a visible change of the current
// projection: a finalization, an absence, or another status or reason. The
// state tables have no trigger, because staged records, retry counts and the
// time of an unchanged check must publish nothing. Counted usage does not
// change, so no usage partition is invalidated.
func MarkOpenCodeCurrentChanged(ctx context.Context, tx *sql.Tx) error {
	if err := requireOneRow(tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE derived_snapshot_generation SET revision=revision+1,dirty=1 WHERE singleton=1 AND dirty=0`)
	return err
}

// demoteOpenCodeCurrent ends what a slot's finalized sessions prove, in the
// transaction that commits that a round could not observe the slot. Their last
// finalization stays readable as such, and an unchanged head proves it again.
func demoteOpenCodeCurrent(ctx context.Context, tx *sql.Tx, slot string) error {
	result, err := tx.ExecContext(ctx, `UPDATE opencode_session_state SET current_status='pending',current_reason='source_unavailable'
	  WHERE container_slot=? AND current_status='finalized'`, slot)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	return MarkOpenCodeCurrentChanged(ctx, tx)
}
