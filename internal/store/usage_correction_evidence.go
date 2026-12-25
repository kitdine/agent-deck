package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

var ErrUsageEvidenceChanged = errors.New("committed usage evidence changed")

// UsageEvidenceScope bounds pending corrections to one execution thread and
// the affected interval in the same adapter coordinate system.
type UsageEvidenceScope struct {
	Client               sourceid.Client
	Thread               string
	RangeStart, RangeEnd int64
}

type PendingUsageEvidence struct {
	UsageEvidenceScope
	Key, CandidateKey, SourcePath, RecordFamily string
	SourceEvidence, ReadGeneration              string
	Candidate                                   UsageEvidenceVector
	OldKeys                                     []string
	Version                                     int64
	ProofRevision                               int
}

// UsageEvidenceVector is the metered vector and its accounting context.
type UsageEvidenceVector struct {
	Session, Model, EventAt                    string
	Input, CachedInput, Output, Read, Creation int64
	Write5m, Write1h, Write                    int64
	ClaudeCacheSplit                           uint8 `json:"claude_cache_split,omitempty"`
}

// pendingUsageKey is independent of the old keys and source generation.
func pendingUsageKey(p PendingUsageEvidence) string {
	h := sha256.New()
	var size [8]byte
	for _, component := range []string{p.SourcePath, p.CandidateKey, p.RecordFamily} {
		binary.BigEndian.PutUint64(size[:], uint64(len(component)))
		h.Write(size[:])
		h.Write([]byte(component))
	}
	for _, point := range []int64{p.RangeStart, p.RangeEnd} {
		binary.BigEndian.PutUint64(size[:], uint64(point))
		h.Write(size[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s UsageEvidenceScope) valid() bool {
	_, known := sourceid.LookupClient(string(s.Client))
	return known && s.Thread != "" && s.RangeStart >= 0 && s.RangeStart < s.RangeEnd
}

func validatePendingUsageEvidence(p PendingUsageEvidence) error {
	if !p.UsageEvidenceScope.valid() || p.SourcePath == "" || p.CandidateKey == "" || p.RecordFamily == "" {
		return errors.New("incomplete pending usage evidence")
	}
	if slices.Contains(p.OldKeys, "") {
		return errors.New("empty old usage event key")
	}
	return nil
}

// PutPendingUsageEvidence retains individually addressable candidates, even
// when they all might correspond to the same already counted event.
func PutPendingUsageEvidence(ctx context.Context, tx *sql.Tx, p PendingUsageEvidence) error {
	if err := validatePendingUsageEvidence(p); err != nil {
		return err
	}
	p.Key = pendingUsageKey(p)
	old := append([]string{}, p.OldKeys...)
	slices.Sort(old)
	old = slices.Compact(old)
	oldJSON, err := json.Marshal(old)
	if err != nil {
		return err
	}
	vector, err := json.Marshal(p.Candidate)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,candidate_key,record_family,
	  candidate_json,old_keys,source_evidence,read_generation,proof_revision)
	VALUES(?,'pending',?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(client,kind,evidence_key) DO UPDATE SET
	  evidence_version=usage_correction_evidence.evidence_version+
	    ((thread_id,candidate_json,old_keys,source_evidence,proof_revision)
	    IS NOT (excluded.thread_id,excluded.candidate_json,excluded.old_keys,excluded.source_evidence,excluded.proof_revision)),
	  thread_id=excluded.thread_id,candidate_json=excluded.candidate_json,old_keys=excluded.old_keys,
	  source_evidence=excluded.source_evidence,read_generation=excluded.read_generation,proof_revision=excluded.proof_revision
	WHERE (thread_id,candidate_json,old_keys,source_evidence,proof_revision,read_generation)
	  IS NOT (excluded.thread_id,excluded.candidate_json,excluded.old_keys,excluded.source_evidence,excluded.proof_revision,excluded.read_generation)`,
		p.Client, p.Key, p.Thread, p.RangeStart, p.RangeEnd, p.SourcePath, p.CandidateKey,
		p.RecordFamily, string(vector), string(oldJSON), p.SourceEvidence, p.ReadGeneration, p.ProofRevision)
	return err
}

// FindPendingUsageEvidence returns every candidate overlapping scope. An
// optional oldKey limits the result within that scope.
func FindPendingUsageEvidence(ctx context.Context, tx *sql.Tx, scope UsageEvidenceScope, oldKey string) ([]PendingUsageEvidence, error) {
	if !scope.valid() {
		return nil, errors.New("invalid pending usage scope")
	}
	rows, err := tx.QueryContext(ctx, `SELECT evidence_key,evidence_version,range_start,range_end,source_path,candidate_key,
	  record_family,candidate_json,old_keys,source_evidence,read_generation,proof_revision
	FROM usage_correction_evidence
	WHERE client=? AND kind='pending' AND thread_id=? AND range_start<? AND range_end>?
	  AND (?='' OR EXISTS(SELECT 1 FROM json_each(old_keys) WHERE value=?))
	ORDER BY range_start,evidence_key`, scope.Client, scope.Thread, scope.RangeEnd, scope.RangeStart, oldKey, oldKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingUsageEvidence
	for rows.Next() {
		p := PendingUsageEvidence{UsageEvidenceScope: scope}
		var candidate, oldKeys string
		if err := rows.Scan(&p.Key, &p.Version, &p.RangeStart, &p.RangeEnd, &p.SourcePath, &p.CandidateKey,
			&p.RecordFamily, &candidate, &oldKeys, &p.SourceEvidence, &p.ReadGeneration, &p.ProofRevision); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(candidate), &p.Candidate); err != nil {
			return nil, fmt.Errorf("decode pending usage vector: %w", err)
		}
		if err := json.Unmarshal([]byte(oldKeys), &p.OldKeys); err != nil {
			return nil, fmt.Errorf("decode pending usage old keys: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func ClearPendingUsageEvidence(ctx context.Context, tx *sql.Tx, client sourceid.Client, key string, expectedVersion int64) error {
	result, err := tx.ExecContext(ctx, `DELETE FROM usage_correction_evidence
		WHERE client=? AND kind='pending' AND evidence_key=? AND evidence_version=?`, client, key, expectedVersion)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrUsageEvidenceChanged
	}
	return err
}

// ReplacePendingUsageEvidence makes a newly bounded candidate replace its
// prior scope, conditional on the evidence version the caller read.
func ReplacePendingUsageEvidence(ctx context.Context, tx *sql.Tx, prior PendingUsageEvidence, next PendingUsageEvidence) error {
	if prior.Client != next.Client || prior.Key == "" || prior.Version <= 0 {
		return errors.New("incompatible pending usage replacement")
	}
	if prior.Key != pendingUsageKey(next) {
		if err := validatePendingUsageEvidence(next); err != nil {
			return err
		}
		if err := ClearPendingUsageEvidence(ctx, tx, prior.Client, prior.Key, prior.Version); err != nil {
			return err
		}
		return PutPendingUsageEvidence(ctx, tx, next)
	}
	var current int64
	err := tx.QueryRowContext(ctx, `SELECT evidence_version FROM usage_correction_evidence
	  WHERE client=? AND kind='pending' AND evidence_key=?`, prior.Client, prior.Key).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) || err == nil && current != prior.Version {
		return ErrUsageEvidenceChanged
	}
	if err != nil {
		return err
	}
	return PutPendingUsageEvidence(ctx, tx, next)
}
