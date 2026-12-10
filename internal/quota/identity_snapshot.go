package quota

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

type quotaSQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// SnapshotReader borrows the caller's read transaction. ReadVersion and quota
// queries use the same snapshot as other consumers of that transaction.
type SnapshotReader struct {
	tx      *sql.Tx
	version ReadVersion
}

func readQuotaSchemaVersion(ctx context.Context, q quotaSQL) (int, error) {
	var version int
	if err := q.QueryRowContext(ctx, "SELECT version FROM schema_metadata").Scan(&version); err != nil {
		return 0, err
	}
	if version > store.CurrentSchemaVersion {
		return 0, &store.SchemaAhead{Stored: version, Supported: store.CurrentSchemaVersion}
	}
	return version, nil
}

func NewSnapshotReader(ctx context.Context, tx *sql.Tx) (*SnapshotReader, error) {
	version, err := readQuotaSchemaVersion(ctx, tx)
	if err != nil {
		return nil, err
	}
	r := &SnapshotReader{tx: tx, version: ReadVersion{Schema: version}}
	if r.version.Schema >= MinSchemaVersion {
		if err := tx.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&r.version.CoreEpoch); err != nil {
			return nil, err
		}
	}
	if r.version.Schema >= identitySchemaVersion {
		if err := tx.QueryRowContext(ctx, `SELECT revision,revalidate_seq FROM quota_projection_revision
			JOIN quota_cycle USING(singleton) WHERE singleton=1`).Scan(&r.version.Revision, &r.version.RevalidateSeq); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *SnapshotReader) ReadVersion() ReadVersion { return r.version }

func readQuota[T any](db *sql.DB, ctx context.Context, read func(*SnapshotReader) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	reader, err := NewSnapshotReader(ctx, tx)
	if err != nil {
		return zero, err
	}
	return read(reader)
}

func (r *SnapshotReader) Identity(ctx context.Context, client Client) (rec IdentityRecord, present bool, err error) {
	if r.version.Schema < identitySchemaVersion {
		return rec, false, nil
	}
	var attempted, observed, base, until, plans string
	sourceColumn := "''"
	if r.version.Schema >= store.ClaudeLocalQuotaSchemaVersion {
		sourceColumn = "identity_source"
	}
	err = r.tx.QueryRowContext(ctx, `SELECT attempt_cycle_seq,attempted_at,attempt_failure,failure_cycle_seq,
		backoff_base_at,backoff_until,success_cycle_seq,success_state,success_observed_at,email_masked,
		org_kind,org_name,plan_sources_json,association_cycle_seq,`+sourceColumn+` FROM quota_identities WHERE client=?`,
		client).Scan(&rec.AttemptSeq, &attempted, &rec.Failure, &rec.FailureSeq, &base, &until, &rec.SuccessSeq,
		&rec.SuccessState, &observed, &rec.Display.EmailMasked, &rec.Display.OrganizationKind,
		&rec.Display.OrganizationName, &plans, &rec.AssociationSeq, &rec.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return IdentityRecord{}, false, nil
	}
	if err != nil {
		return IdentityRecord{}, false, err
	}
	for _, field := range []struct {
		text string
		dest *time.Time
	}{{attempted, &rec.AttemptedAt}, {observed, &rec.ObservedAt}, {base, &rec.BackoffBaseAt}, {until, &rec.BackoffUntil}} {
		if field.text != "" {
			if *field.dest, err = time.Parse(timeLayout, field.text); err != nil {
				return IdentityRecord{}, false, errors.New("invalid identity timestamp")
			}
		}
	}
	if rec.Display.Plan, err = decodePlanSources(plans); err != nil {
		return IdentityRecord{}, false, err
	}
	return rec, true, nil
}

// Encode classified values explicitly. Raw rejected values are discarded
// even if a caller accidentally supplies one alongside its rejection flag.
type persistedPlanField struct {
	Value    string `json:"value,omitempty"`
	Rejected bool   `json:"rejected,omitempty"`
}

func (f persistedPlanField) planField() planField {
	// Stored values pass the widest rule here. ProjectPlan applies the rule of
	// the source that wrote them before anything is shown.
	if f.Rejected || (f.Value != "" && !safePlanName(f.Value)) {
		return planField{rejected: true}
	}
	return planField{value: f.Value}
}

type namedPersistedPlanField struct {
	Field    string `json:"field"`
	Value    string `json:"value"`
	Rejected bool   `json:"rejected,omitempty"`
}

type persistedPlanSources struct {
	Version int                       `json:"v"`
	Source  PlanSource                `json:"source"`
	Fields  []namedPersistedPlanField `json:"fields"`
}

func decodePlanSources(text string) (PlanSources, error) {
	var sources PlanSources
	if text == "" {
		return sources, nil
	}
	errInvalid := errors.New("invalid identity plan fields")
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		var persisted persistedPlanSources
		if err := json.Unmarshal([]byte(text), &persisted); err != nil ||
			persisted.Version != 2 || persisted.Source != PlanSourceClaudeLocalConfig {
			return sources, errInvalid
		}
		for _, f := range persisted.Fields {
			field := (persistedPlanField{Value: f.Value, Rejected: f.Rejected}).planField()
			switch f.Field {
			case claudeOrganizationTypeField:
				sources.organizationType = field
			case claudeOrganizationRateLimitTierField:
				sources.organizationRateLimitTier = field
			}
		}
		return sources, nil
	}
	var fields [3]persistedPlanField
	if err := json.Unmarshal([]byte(text), &fields); err != nil {
		return sources, errInvalid
	}
	return PlanSources{
		planType: fields[0].planField(), planTier: fields[1].planField(), subscriptionType: fields[2].planField(),
	}, nil
}

func persistedPlan(f planField) persistedPlanField {
	clean := (persistedPlanField{Value: f.value, Rejected: f.rejected}).planField()
	return persistedPlanField{Value: clean.value, Rejected: clean.rejected}
}

func encodePlanSources(source PlanSource, sources PlanSources) (string, error) {
	if source == PlanSourceClaudeLocalConfig {
		persisted := persistedPlanSources{Version: 2, Source: source}
		for _, f := range sources.localClaudeFields() {
			clean := persistedPlan(f.planField)
			persisted.Fields = append(persisted.Fields, namedPersistedPlanField{Field: f.name, Value: clean.Value, Rejected: clean.Rejected})
		}
		data, err := json.Marshal(persisted)
		return string(data), err
	}
	var fields [3]persistedPlanField
	for i, f := range [...]planField{sources.planType, sources.planTier, sources.subscriptionType} {
		fields[i] = persistedPlan(f)
	}
	data, err := json.Marshal(fields)
	return string(data), err
}

// safePlanName also accepts single spaces between the parts of a token, as in
// the plan names Antigravity reports. Only Antigravity sources use it.
func safePlanName(s string) bool {
	if len(s) > 32 {
		return false
	}
	for _, part := range strings.Split(s, " ") {
		if !safePlanToken(part) {
			return false
		}
	}
	return true
}

func safePlanToken(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			continue
		}
		if i == 0 || (c != '.' && c != '_' && c != '-') {
			return false
		}
	}
	return true
}
