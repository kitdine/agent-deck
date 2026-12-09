package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// The text and JSON surfaces of the Codex session tree. The projection itself
// is computed in internal/usage from one committed read snapshot; this file
// only names it for the terminal and the JSON envelope.
const (
	sessionTreeLinksCopy    = "PARTIAL: Some session links are unavailable."
	sessionTreeReindexCopy  = "PARTIAL: Session tree index needs a rescan."
	sessionTreeRescanCopy   = "Run: agentdeck session scan"
	sessionTreeConflictCopy = "PARTIAL: Conflicting response usage."
	sessionTreeUnavailable  = "Unavailable"

	// sessionTreeResponseConflict is the stable reason internal/usage reports
	// for a response whose usage contradicts itself.
	sessionTreeResponseConflict = "session_tree_response_conflict"
)

// sessionTreeDTO is the public `session_tree` object. Guardian is optional:
// the key is absent unless the subtree has an independent Guardian
// subtotal, and `null` when that subtotal has only a coverage gap.
type sessionTreeDTO struct {
	Role            string                  `json:"role"`
	ParentSessionID *string                 `json:"parent_session_id"`
	RootSessionID   *string                 `json:"root_session_id"`
	Depth           *int                    `json:"depth"`
	Scope           string                  `json:"scope"`
	ChildCount      *int                    `json:"child_count"`
	DescendantCount *int                    `json:"descendant_count"`
	Coverage        string                  `json:"coverage"`
	Warnings        []string                `json:"warnings"`
	Self            *usage.SessionTreeUsage `json:"self"`
	Descendants     *usage.SessionTreeUsage `json:"descendants"`
	Guardian        json.RawMessage         `json:"guardian,omitempty"`
	Total           *usage.SessionTreeUsage `json:"total"`
}

func newSessionTreeDTO(tree *usage.SessionTreeProjection) *sessionTreeDTO {
	if tree == nil {
		return nil
	}
	dto := &sessionTreeDTO{
		Role: tree.Role, ParentSessionID: tree.ParentSessionID, RootSessionID: tree.RootSessionID,
		Depth: tree.Depth, Scope: tree.Scope, ChildCount: tree.ChildCount, DescendantCount: tree.DescendantCount,
		Coverage: tree.Coverage, Warnings: tree.Warnings, Self: tree.Self, Descendants: tree.Descendants, Total: tree.Total,
	}
	if dto.Warnings == nil {
		dto.Warnings = []string{}
	}
	if tree.HasGuardian {
		dto.Guardian = json.RawMessage("null")
		if tree.Guardian != nil {
			if raw, err := json.Marshal(tree.Guardian); err == nil {
				dto.Guardian = raw
			}
		}
	}
	return dto
}

// usageSessionRow is one `usage sessions` element: the unchanged session
// summary plus, for Codex rows only, the tree projection.
type usageSessionRow struct {
	usage.SessionSummary
	SessionTree *sessionTreeDTO `json:"session_tree,omitempty"`
}

// usageSessionsReport is the whole `usage sessions` result. Its JSON stays the
// flat row array; the text renderer groups the same rows into the tree.
type usageSessionsReport struct {
	rows     []usageSessionRow
	warnings []string
}

func newUsageSessionsReport(rows usage.SessionRows) usageSessionsReport {
	report := usageSessionsReport{rows: make([]usageSessionRow, 0, len(rows.Sessions)), warnings: rows.Warnings}
	for _, summary := range rows.Sessions {
		if summary.SessionTree != nil {
			// A node with no own calls still reports zero measured events:
			// every token component, and empty rather than missing lists.
			tokens := make(map[string]int64, len(usageTokenNames))
			for _, name := range usageTokenNames {
				tokens[name.key] = summary.Tokens[name.key]
			}
			summary.Tokens = tokens
			if summary.Unpriced == nil {
				summary.Unpriced = []string{}
			}
			if summary.Warnings == nil {
				summary.Warnings = []string{}
			}
		}
		report.rows = append(report.rows, usageSessionRow{SessionSummary: summary, SessionTree: newSessionTreeDTO(summary.SessionTree)})
	}
	return report
}

func (r usageSessionsReport) MarshalJSON() ([]byte, error) {
	if r.rows == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(r.rows)
}

func (r usageSessionRow) tree() *usage.SessionTreeProjection { return r.SessionSummary.SessionTree }

// sessionTreeStatus merges a row's own warnings with its tree's, keeping the
// first spelling of each reason.
func sessionTreeStatus(value usage.SessionSummary) string {
	parts := []string{}
	for _, reason := range value.Warnings {
		if !slices.Contains(parts, reason) {
			parts = append(parts, reason)
		}
	}
	if value.SessionTree != nil {
		for _, reason := range value.SessionTree.Warnings {
			if !slices.Contains(parts, reason) {
				parts = append(parts, reason)
			}
		}
	}
	if value.Pricing == nil && len(value.Unpriced) > 0 {
		parts = append(parts, "partial cost: "+textList(value.Unpriced))
	}
	return textList(parts)
}

// sessionTreePartialLines are the report-level PARTIAL notices. Every reason
// has its own copy; a reason without one is still named, never dropped.
func sessionTreePartialLines(warnings []string) []string {
	var lines, others []string
	for _, reason := range warnings {
		switch reason {
		case session.TreeUnresolved, session.TreeSourceUnreadable:
		case session.TreeReindexRequired, sessionTreeResponseConflict:
		default:
			others = append(others, reason)
		}
	}
	if slices.Contains(warnings, session.TreeUnresolved) {
		lines = append(lines, sessionTreeLinksCopy)
	}
	if slices.Contains(warnings, session.TreeReindexRequired) {
		lines = append(lines, sessionTreeReindexCopy, sessionTreeRescanCopy)
	}
	if slices.Contains(warnings, sessionTreeResponseConflict) {
		lines = append(lines, sessionTreeConflictCopy)
	}
	if slices.Contains(warnings, session.TreeSourceUnreadable) {
		others = append([]string{session.TreeSourceUnreadable}, others...)
	}
	if len(others) > 0 {
		lines = append(lines, "PARTIAL: Session tree coverage is incomplete ("+strings.Join(others, ", ")+").")
	}
	return lines
}

func sessionTreeRoleLabel(role string) string {
	switch role {
	case "spawn":
		return "Spawn"
	case "guardian":
		return "Guardian"
	case "review":
		return "Review"
	}
	return ""
}

// sessionTreeBlock is one disjoint subtotal as its labeled field values.
type sessionTreeBlock struct {
	label string
	usage *usage.SessionTreeUsage
}

// sessionTreeBlocks lists SELF, DESCENDANTS, the optional GUARDIAN and TOTAL.
func sessionTreeBlocks(tree *usage.SessionTreeProjection) []sessionTreeBlock {
	blocks := []sessionTreeBlock{{"SELF", tree.Self}, {"DESCENDANTS", tree.Descendants}}
	if tree.HasGuardian {
		blocks = append(blocks, sessionTreeBlock{"GUARDIAN", tree.Guardian})
	}
	return append(blocks, sessionTreeBlock{"TOTAL", tree.Total})
}

// sessionTreeCost is the block's COST text. A missing block has no trustworthy
// amount.
func sessionTreeCost(block *usage.SessionTreeUsage) string {
	if block == nil || block.Pricing == nil {
		return sessionTreeUnavailable
	}
	text, _ := apiReportText(block.Pricing)
	return text
}

func sessionTreeTokenText(block *usage.SessionTreeUsage, key string) string {
	if block == nil {
		return "—"
	}
	return strconv.FormatInt(block.Tokens[key], 10)
}

func renderUsageSessionsReport(w io.Writer, report usageSessionsReport, options usageTextRenderOptions) error {
	renderer := newUsageFamilyRenderer(w, options)
	lines := []string{renderer.section("📚 USAGE SESSIONS", "1;36")}
	lines = append(lines, sessionTreePartialLines(report.warnings)...)
	if len(report.rows) == 0 {
		empty := "No usage sessions."
		if len(report.warnings) > 0 {
			empty = "No measurable usage sessions."
		}
		return writeUsageFamilyLines(w, append(lines, renderer.primitives.style(empty, "2")))
	}
	primary := make([][]usageAlignedColumn, len(report.rows))
	secondary := make([][]usageAlignedColumn, len(report.rows))
	for index, row := range report.rows {
		primary[index] = usageSessionPrimaryColumns(row.SessionSummary)
		secondary[index] = usageSessionSecondaryColumns(row.SessionSummary)
	}
	usageAlignColumnRows(primary)
	usageAlignColumnRows(secondary)

	position := map[session.TreeKey]int{}
	for index, row := range report.rows {
		if row.tree() != nil {
			position[session.TreeKey{Client: row.Client, ID: row.SessionID}] = index
		}
	}
	// Rows keep the JSON order. A connected child follows its parent; a row
	// without a connected parent in this report starts its own group.
	children := map[int][]int{}
	var top, unlinked []int
	for index, row := range report.rows {
		tree := row.tree()
		switch {
		case tree == nil:
			top = append(top, index)
		case tree.RootSessionID == nil:
			unlinked = append(unlinked, index)
		case tree.ParentSessionID != nil:
			if parent, found := position[session.TreeKey{Client: row.Client, ID: *tree.ParentSessionID}]; found && parent != index {
				children[parent] = append(children[parent], index)
				continue
			}
			top = append(top, index)
		default:
			top = append(top, index)
		}
	}
	rendered := map[int]bool{}
	var emit func(index, depth int)
	emit = func(index, depth int) {
		if rendered[index] {
			return
		}
		rendered[index] = true
		lines = append(lines, renderer.sessionRowLines(report.rows[index], primary[index], secondary[index], depth)...)
		for _, child := range children[index] {
			emit(child, depth+1)
		}
	}
	for _, index := range top {
		emit(index, 0)
	}
	if len(unlinked) > 0 {
		lines = append(lines, "UNLINKED SESSIONS · "+strconv.Itoa(len(unlinked)))
		for _, index := range unlinked {
			emit(index, 0)
		}
	}
	return writeUsageFamilyLines(w, lines)
}

// sessionRowLines renders one row at its tree depth: an optional role hint,
// the unchanged row fields, then the DESCENDANTS, GUARDIAN and TOTAL groups.
func (r usageFamilyRenderer) sessionRowLines(row usageSessionRow, primary, secondary []usageAlignedColumn, depth int) []string {
	indent := strings.Repeat("  ", depth)
	available := max(16, r.width-len(indent))
	var lines []string
	tree := row.tree()
	if tree != nil {
		if label := sessionTreeRoleLabel(tree.Role); label != "" {
			lines = append(lines, indent+label)
		}
	}
	primary = slices.Clone(primary)
	primary[len(primary)-1].value = sessionTreeStatus(row.SessionSummary)
	if available >= 140 {
		all := append(slices.Clone(primary), secondary...)
		for _, line := range usageAlignedColumns(available, all...) {
			lines = append(lines, indent+line)
		}
	} else {
		for _, line := range usageAlignedColumns(available, primary...) {
			lines = append(lines, indent+line)
		}
		for index, detail := range usageAlignedColumns(max(12, available-2), secondary...) {
			prefix := "  "
			if index == 0 {
				prefix = "↳ "
			}
			lines = append(lines, indent+r.primitives.style(prefix+detail, "2"))
		}
	}
	if tree == nil {
		return lines
	}
	for _, block := range sessionTreeBlocks(tree)[1:] {
		lines = append(lines, indent+"  "+block.label)
		fields := []usageAlignedColumn{
			{label: "INPUT", value: sessionTreeTokenText(block.usage, "input_tokens")},
			{label: "CACHED", value: sessionTreeTokenText(block.usage, "cached_input_tokens")},
			{label: "OUTPUT", value: sessionTreeTokenText(block.usage, "output_tokens")},
			{label: "COST", value: sessionTreeCost(block.usage)},
		}
		for _, line := range usageAlignedColumns(max(12, available-4), fields...) {
			lines = append(lines, indent+"    "+line)
		}
	}
	return lines
}

// withEnvelopeCoverage carries a read's coverage gap to the JSON envelope
// beside data whose own shape stays unchanged.
type withEnvelopeCoverage struct {
	data     any
	warnings []string
}

func unwrapEnvelopeCoverage(data any) (any, *withEnvelopeCoverage) {
	if value, ok := data.(withEnvelopeCoverage); ok {
		return value.data, &value
	}
	return data, nil
}

// apply marks the envelope partial and names each reason once.
func (c *withEnvelopeCoverage) apply(envelope *output.Envelope) {
	if c == nil || len(c.warnings) == 0 {
		return
	}
	envelope.Partial = true
	for _, reason := range c.warnings {
		if !slices.Contains(envelope.Warnings, reason) {
			envelope.Warnings = append(envelope.Warnings, reason)
		}
	}
}

// withSessionTreeCoverage names the tree of a `session show --tokens` result
// and marks its envelope partial when the requested tree has a coverage gap.
func withSessionTreeCoverage(page sessionShowPage) any {
	if page.Usage == nil || page.Usage.SessionTree == nil {
		return page
	}
	page.SessionTree = newSessionTreeDTO(page.Usage.SessionTree)
	if len(page.SessionTree.Warnings) == 0 {
		return page
	}
	return withEnvelopeCoverage{data: page, warnings: page.SessionTree.Warnings}
}

// sessionShowTreeUsageLines is the TOKENS body of a node in a session tree:
// the node's own usage, then the labeled DESCENDANTS, GUARDIAN and TOTAL
// groups, each as PRIMARY TOKENS, CACHE TOKENS and COST fields.
func sessionShowTreeUsageLines(value usage.SessionSummary, width int) []string {
	tree := value.SessionTree
	var lines []string
	for _, line := range sessionTreePartialLines(tree.Warnings) {
		lines = append(lines, sessionShowFit(line, width))
	}
	for index, block := range sessionTreeBlocks(tree) {
		lines = append(lines, sessionShowFit(block.label, width))
		lines = append(lines, sessionShowTreeBlockLines(block.usage, width)...)
		if index == 0 {
			warnings := value.Warnings
			if value.Pricing == nil && len(value.Unpriced) > 0 {
				warnings = append(slices.Clone(warnings), "partial cost: "+textList(value.Unpriced))
			}
			lines = append(lines, sessionShowFieldLines("WARNINGS", sessionShowList(warnings), width)...)
		}
	}
	return lines
}

func sessionShowTreeBlockLines(block *usage.SessionTreeUsage, width int) []string {
	primary := fmt.Sprintf("input %s · cached input %s · output %s",
		sessionTreeGrouped(block, "input_tokens"), sessionTreeGrouped(block, "cached_input_tokens"), sessionTreeGrouped(block, "output_tokens"))
	lines := sessionShowFieldLines("PRIMARY TOKENS", primary, width)
	if block != nil {
		lines = append(lines, sessionShowFieldLines("CACHE TOKENS", fmt.Sprintf("read %s · create %s · write 5m %s · write 1h %s · cache write %s",
			sessionTreeGrouped(block, "cache_read_tokens"), sessionTreeGrouped(block, "cache_creation_tokens"),
			sessionTreeGrouped(block, "cache_write_5m_tokens"), sessionTreeGrouped(block, "cache_write_1h_tokens"),
			sessionTreeGrouped(block, "cache_write_tokens")), width)...)
	}
	return append(lines, sessionShowFieldLines("COST", sessionTreeCost(block), width)...)
}

func sessionTreeGrouped(block *usage.SessionTreeUsage, key string) string {
	if block == nil {
		return "—"
	}
	return groupedInt(block.Tokens[key])
}

// sessionTreeScopeOf returns the lookup of a node's tree scope, read from the
// published session index and classification. The usage ledger knows no scope,
// so a state without a readable index leaves every scope `unknown`.
func sessionTreeScopeOf(ctx context.Context, opts *commandOptions) func(client, id string) string {
	stateRoot, err := opts.stateRoot()
	if err != nil {
		return func(string, string) string { return "" }
	}
	sessions, err := store.OpenSessionsReadOnly(ctx, stateRoot)
	if err != nil {
		return func(string, string) string { return "" }
	}
	defer sessions.Close()
	reader := openSessionSelectionReader(ctx, stateRoot, sessions)
	defer reader.Close()
	snapshot, err := reader.selectSessions(ctx, sessionorigin.Selection{Scope: sessionorigin.ScopeAll}, nil)
	if err != nil {
		return func(string, string) string { return "" }
	}
	return snapshot.TreeScope
}

func fillSessionTreeScope(tree *usage.SessionTreeProjection, scope func(client, id string) string, client, id string) {
	if tree == nil || scope == nil {
		return
	}
	if value := scope(client, id); value != "" {
		tree.Scope = value
	}
}
