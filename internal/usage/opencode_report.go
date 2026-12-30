package usage

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

const openCodeUsageClient = string(sourceid.OpenCode)

// KnownUsageClient is the concrete-client vocabulary for combined usage.
func KnownUsageClient(client string) bool {
	_, ok := sourceid.LookupClient(client)
	return ok
}

// OpenCodeHistoryCoverage describes only the historical ledger. AsOf is the
// last complete history observation, even after coverage degrades.
type OpenCodeHistoryCoverage struct {
	State string  `json:"state"`
	AsOf  *string `json:"as_of"`
}

func (r *pricingRead) openCodeHistoryCoverage(ctx context.Context, client string) (*OpenCodeHistoryCoverage, error) {
	if !r.openCodeHistory || client != "" && client != openCodeUsageClient {
		return nil, nil
	}
	emptyDigest := ingest.NewDomainManifest(ingest.DomainUsage, nil).MembersDigest
	rows, err := r.tx.QueryContext(ctx, openCodeHistoryEvidenceSQL, openCodeUsageClient, emptyDigest, store.ServingStorageVersion)
	if err != nil {
		return openCodeHistoryReadFailure(ctx, err)
	}
	defer rows.Close()
	var slots []store.OpenCodeHistory
	for rows.Next() {
		var slot store.OpenCodeHistory
		var complete, partial bool
		if err := rows.Scan(&slot.HistoryObservedAt, &complete, &partial); err != nil {
			return openCodeHistoryReadFailure(ctx, err)
		}
		switch {
		case complete:
			slot.History = store.OpenCodeHistoryComplete
		case partial:
			slot.History = store.OpenCodeHistoryPartial
		}
		slots = append(slots, slot)
	}
	if err := rows.Err(); err != nil {
		return openCodeHistoryReadFailure(ctx, err)
	}
	if len(slots) == 0 {
		// Registration was present in this snapshot. Missing serving metadata
		// cannot prove that the registered range is empty.
		return &OpenCodeHistoryCoverage{State: "unavailable"}, nil
	}
	return foldOpenCodeHistoryCoverage(slots), nil
}

func openCodeHistoryReadFailure(ctx context.Context, err error) (*OpenCodeHistoryCoverage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() & 0xff {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return nil, errTreeMoved
		}
	}
	return &OpenCodeHistoryCoverage{State: "unavailable"}, nil
}

// Match store.queryContainerCoverage and store.queryOpenCodeHistory in the
// transaction that already holds the counted events and catalog. The cold
// store readers open their own snapshots.
const openCodeHistoryEvidenceSQL = `WITH evidence AS (
  SELECT r.*,d.epoch AS serving_epoch,
    (g.schema_version=?3 AND d.epoch>0 AND r.epoch=d.epoch AND r.availability_revision<=g.revision) AS current_vector,
    (NOT EXISTS(SELECT 1 FROM inventory_runs i WHERE i.inventory_id=r.coverage_inventory_id)
      OR EXISTS(SELECT 1 FROM inventory_containers c JOIN inventory_runs i USING(inventory_id)
        WHERE c.inventory_id=r.coverage_inventory_id AND c.client=r.client AND c.container_slot=r.container_slot
          AND c.state='complete' AND c.committed_version=r.coverage_version AND c.lineage=r.coverage_lineage
          AND c.generation=r.coverage_generation AND c.member_count=r.coverage_members AND c.members_digest=r.coverage_digest
          AND i.epoch=r.coverage_epoch)) AS coverage_agrees
  FROM logical_container_registrations r
  JOIN derived_snapshot_generation d ON d.singleton=1
  JOIN serving_generation g ON g.singleton=1
  WHERE r.client=?1
), coverage AS (
  SELECT r.*,
    (r.current_vector AND r.availability='available' AND r.coverage_epoch=r.serving_epoch
      AND r.coverage_version>0 AND r.coverage_version<=r.version AND r.coverage_inventory_id<>''
      AND r.coverage_generation<>'' AND r.coverage_lineage=r.lineage AND r.observed_at<>'' AND r.coverage_agrees
      AND (r.coverage_members=0 AND r.coverage_digest=?2
        OR r.coverage_members<>0 AND r.coverage_digest<>'' AND r.lineage<>'')) AS covered
  FROM evidence r
)
SELECT coalesce(r.history_observed_at,''), r.covered AND coalesce(r.history_observed_at,'')=r.observed_at,
  (NOT r.covered AND r.current_vector
    AND (r.availability<>'available' OR r.coverage_members=0 AND r.coverage_lineage=''
      AND r.coverage_digest=?2 AND r.coverage_epoch=r.serving_epoch AND r.coverage_version>0
      AND r.coverage_version<r.version AND r.coverage_inventory_id<>'' AND r.coverage_generation<>''
      AND r.observed_at<>'' AND r.coverage_agrees)
    AND r.lineage<>'' AND r.history_sweep_id IS NOT NULL AND r.history_sweep_id<>''
    AND r.history_source_object IS NOT NULL
    AND EXISTS(SELECT 1 FROM opencode_session_state s
      WHERE s.container_slot=r.container_slot AND s.history_sweep_id=r.history_sweep_id
        AND substr(s.source_key,1,length(r.lineage)+21)='opencode:db-session:'||r.lineage||':'
        AND json_extract(s.head_evidence,'$.history.sweep')=r.history_sweep_id
        AND json_extract(s.head_evidence,'$.history.object')=lower(hex(r.history_source_object)))
    AND (NOT EXISTS(SELECT 1 FROM inventory_runs i WHERE i.inventory_id=r.inventory_id)
      OR EXISTS(SELECT 1 FROM inventory_containers c JOIN inventory_runs i USING(inventory_id)
        WHERE c.inventory_id=r.inventory_id AND c.client=r.client AND c.container_slot=r.container_slot
          AND c.state='admitted' AND c.committed_version=r.version AND c.lineage=r.lineage
          AND c.generation=r.generation AND i.epoch=r.epoch)))
FROM coverage r`

func foldOpenCodeHistoryCoverage(slots []store.OpenCodeHistory) *OpenCodeHistoryCoverage {
	coverage := &OpenCodeHistoryCoverage{State: "unavailable"}
	var earliest time.Time
	var missing bool
	var complete, partial int
	for _, slot := range slots {
		at, err := time.Parse(time.RFC3339Nano, slot.HistoryObservedAt)
		if err != nil {
			missing = true
		} else if earliest.IsZero() || at.Before(earliest) {
			earliest = at
		}
		switch {
		case slot.History == store.OpenCodeHistoryComplete && err == nil:
			complete++
		case slot.History == store.OpenCodeHistoryPartial:
			partial++
		}
	}
	switch {
	case complete > 0 && complete == len(slots):
		coverage.State = "complete"
	case complete+partial > 0:
		coverage.State = "partial"
	}
	if !missing && !earliest.IsZero() {
		asOf := earliest.UTC().Format(time.RFC3339Nano)
		coverage.AsOf = &asOf
	}
	return coverage
}

type openCodeProject struct {
	Lineage string `json:"lineage"`
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"`
}

// UsageProjects contains the proved project count and a bounded set of safe
// labels. The count is unknown when some selected history cannot be assigned.
type UsageProjects struct {
	Count  *int     `json:"count"`
	Labels []string `json:"labels"`
}

type usageProjectFold struct {
	labels  map[[2]string]string
	unknown bool
}

func (f *usageProjectFold) add(project *openCodeProject) {
	if project == nil {
		f.unknown = true
		return
	}
	if f.labels == nil {
		f.labels = make(map[[2]string]string)
	}
	key := [2]string{project.Lineage, project.ID}
	if label := f.labels[key]; label == "" || project.Label != "" && project.Label < label {
		f.labels[key] = project.Label
	}
}

func (f usageProjectFold) result(coverage *OpenCodeHistoryCoverage) *UsageProjects {
	result := &UsageProjects{Labels: []string{}}
	if !f.unknown && coverage != nil && coverage.State == "complete" {
		count := len(f.labels)
		result.Count = &count
	}
	for _, label := range f.labels {
		if label != "" {
			result.Labels = append(result.Labels, label)
		}
	}
	slices.Sort(result.Labels)
	result.Labels = slices.Compact(result.Labels)
	const maxLabels = 32
	if len(result.Labels) > maxLabels {
		result.Labels = result.Labels[:maxLabels]
	}
	return result
}

func safeOpenCodeProjectLabel(label string) bool {
	const maxLabelBytes = 128
	return len(label) > 0 && len(label) <= maxLabelBytes && utf8.ValidString(label) &&
		label == strings.TrimSpace(label) && label != "." && label != ".." && !strings.ContainsAny(label, "/\\:") &&
		strings.IndexFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func reportOpenCodeProject(sourcePath, id, label string) *openCodeProject {
	lineage, _, qualified := strings.Cut(strings.TrimPrefix(sourcePath, "opencode:db-session:"), ":")
	if id == "" || !qualified || lineage == "" || !strings.HasPrefix(sourcePath, "opencode:db-session:") {
		return nil
	}
	if !safeOpenCodeProjectLabel(label) {
		label = ""
	}
	return &openCodeProject{Lineage: lineage, ID: id, Label: label}
}

// qualifiedOpenCodeModel is a display name. Structured consumers use the
// original client, provider and model fields directly.
func qualifiedOpenCodeModel(provider, model string) string {
	const hex = "0123456789ABCDEF"
	escape := func(value string) string {
		var out strings.Builder
		for i := range len(value) {
			c := value[i]
			if c < 32 || c >= 127 || c == '%' || c == '/' {
				out.WriteByte('%')
				out.WriteByte(hex[c>>4])
				out.WriteByte(hex[c&15])
			} else {
				out.WriteByte(c)
			}
		}
		return out.String()
	}
	return escape(provider) + "/" + escape(model)
}
