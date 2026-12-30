package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// SessionTreeUsage represents one disjoint subtotal of a committed tree.
type SessionTreeUsage struct {
	EventCount           int64            `json:"event_count"`
	Tokens               map[string]int64 `json:"tokens"`
	Pricing              *PricingReport   `json:"pricing"`
	CatalogBaseCost      *string          `json:"catalog_base_cost"`
	ProviderCost         *string          `json:"provider_cost"`
	KnownCatalogBaseCost *string          `json:"known_catalog_base_cost"`
	KnownProviderCost    *string          `json:"known_provider_cost"`
	Unpriced             []string         `json:"unpriced_components"`
	Coverage             string           `json:"coverage"`
	Warnings             []string         `json:"warnings"`
}

type SessionTreeProjection struct {
	Role            string                  `json:"role"`
	ParentSessionID *string                 `json:"parent_session_id"`
	RootSessionID   *string                 `json:"root_session_id"`
	Depth           *int                    `json:"depth"`
	ChildCount      *int                    `json:"child_count"`
	DescendantCount *int                    `json:"descendant_count"`
	Scope           string                  `json:"scope"`
	Coverage        string                  `json:"coverage"`
	Warnings        []string                `json:"warnings"`
	Self            *SessionTreeUsage       `json:"self"`
	Descendants     *SessionTreeUsage       `json:"descendants"`
	Guardian        *SessionTreeUsage       `json:"-"`
	HasGuardian     bool                    `json:"-"` // true also for an unmeasured Guardian occurrence
	Total           *SessionTreeUsage       `json:"total"`
	Generation      store.ServingGeneration `json:"-"`
}

// SessionRowsOptions describes a pre-pagination selection of the ledger.
// A validated origin selection can supply its root-based filter and scopes.
type SessionRowsOptions struct {
	Client, Model string
	From, To      time.Time
	Filter        *SessionFilter
	Scopes        map[session.TreeKey]string
	Generation    *store.ServingGeneration
}

type SessionRows struct {
	Sessions   []SessionSummary
	Warnings   []string
	Partial    bool
	Unlinked   int
	Generation store.ServingGeneration
}

type usageTreeRead struct {
	tree       session.Tree
	core       session.CoreTreeSnapshot
	vector     store.ServingGeneration
	stateRoot  string
	hasIndex   bool
	indexError bool
}

func (s *Service) readTree(ctx context.Context, pricing *pricingRead) (usageTreeRead, error) {
	core, err := session.ReadCoreTree(ctx, pricing.tx, s.Home)
	if err != nil {
		return usageTreeRead{}, err
	}
	view := usageTreeRead{core: core, vector: store.ServingGeneration{CoreEpoch: core.Epoch, UsageRevision: core.Revision}}
	var index session.IndexSnapshot
	if core.Database != "" && core.Epoch != 0 {
		view.stateRoot = filepath.Dir(core.Database)
		db, openErr := store.OpenSessionsReadOnly(ctx, view.stateRoot)
		if openErr == nil {
			index, err = session.ReadIndexSnapshot(ctx, db.DB, "")
			db.Close()
			if err == nil {
				view.hasIndex = true
				view.vector.SessionEpoch, view.vector.SessionRevision = index.Epoch, index.Revision
			} else {
				view.indexError = true
				index = session.IndexSnapshot{}
			}
		} else {
			_, statErr := os.Lstat(filepath.Join(view.stateRoot, "sessions.sqlite3"))
			view.indexError = !errors.Is(statErr, os.ErrNotExist)
		}
	}
	view.tree = session.BuildTree(index, core, s.Home)
	return view, nil
}

// MaxTreeReadRetries bounds how often a usage read is repeated when the
// two-database serving vector moves between its tree capture and its
// verification. sessionorigin.MaxSelectionRetries is this same bound.
const MaxTreeReadRetries = 2

// errTreeMoved marks one attempt whose vector moved. It never leaves the
// package: rereadTree either repeats the read or reports the existing
// retryable error.
var errTreeMoved = errors.New("session tree generation moved during the read")

// rereadTree runs one read per attempt. An attempt whose vector moved fails
// at its tree capture, before it reads anything else; the next attempt opens
// its own pricing snapshot and tree, so an accepted result never combines
// two generations.
func rereadTree(read func(attempt int) error) error {
	for attempt := 0; ; attempt++ {
		err := read(attempt)
		if !errors.Is(err, errTreeMoved) {
			return err
		}
		if attempt == MaxTreeReadRetries {
			return store.ErrUsagePartitionChanged
		}
	}
}

// readVerifiedTree captures the tree of a pricing snapshot and verifies its
// two-database vector before the attempt reads anything else. read.tx is a
// deferred read transaction whose first statement in openPricingRead fixed
// its core snapshot, and the tree's core half was read from that snapshot.
// Every later read of the attempt goes through read.tx alone, so a commit
// after this verification cannot reach the result: the event scan, pricing
// and sorting stay outside the conflict window, and a moved vector costs only
// this capture.
//
// A pinned generation is answered for itself or not at all. A moved vector
// never matches it again, so such a read fails here and is not repeated.
func (s *Service) readVerifiedTree(ctx context.Context, read *pricingRead, attempt int, pinned *store.ServingGeneration) (usageTreeRead, error) {
	view, err := s.readTree(ctx, read)
	if err != nil {
		return usageTreeRead{}, err
	}
	if err := s.verifyTree(ctx, view, attempt, pinned); err != nil {
		return usageTreeRead{}, err
	}
	if s.afterTreeVerify != nil {
		s.afterTreeVerify(attempt)
	}
	return view, nil
}

// verifyTree checks one capture. beforeTreeVerify lets tests interleave
// writes between the capture and this verification; it runs once for every
// captured attempt, pinned or not.
func (s *Service) verifyTree(ctx context.Context, view usageTreeRead, attempt int, pinned *store.ServingGeneration) error {
	if s.beforeTreeVerify != nil {
		s.beforeTreeVerify(attempt)
	}
	if pinned == nil {
		return view.verify(ctx)
	}
	if !sameTreeGeneration(*pinned, view.vector) {
		return store.ErrUsagePartitionChanged
	}
	if err := view.verify(ctx); !errors.Is(err, errTreeMoved) {
		return err
	}
	return store.ErrUsagePartitionChanged
}

// verify reports only a moved vector as errTreeMoved. A caller that cancelled
// or timed out gets its own error back, and a vector that cannot be read is
// that failure: neither is a partition change, and neither is retried.
func (v usageTreeRead) verify(ctx context.Context) error {
	if !v.hasIndex {
		return nil
	}
	actual, err := store.VerifyServingGeneration(ctx, v.stateRoot)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("verify usage serving generation: %w", err)
	}
	if !sameTreeGeneration(v.vector, actual) {
		return errTreeMoved
	}
	return nil
}

func sameTreeGeneration(a, b store.ServingGeneration) bool {
	return a.CoreEpoch == b.CoreEpoch && a.UsageRevision == b.UsageRevision &&
		a.SessionEpoch == b.SessionEpoch && a.SessionRevision == b.SessionRevision
}

func codexEventScope(event storedEvent) (string, bool, string) {
	if event.treeScope != "" {
		return event.treeScope, true, event.treeWarning
	}
	if event.Client == "codex" && event.Facts != nil && event.Facts.codexResponse != nil {
		proof := event.Facts.codexResponse
		return proof.Scope, proof.Measured, proof.Warning
	}
	return codexExecution, true, ""
}

func (v usageTreeRead) countRoot(event *storedEvent, warnings map[string]bool) {
	if event.Client != "codex" {
		return
	}
	event.treeCounted = true
	scope, _, warning := codexEventScope(*event)
	if warning != "" {
		warnings[warning] = true
	}
	if scope != codexExecution {
		return
	}
	key := session.TreeKey{Client: event.Client, ID: event.SessionID}
	node := v.tree.Node(key)
	event.treeRoot = node.Root
	for _, warning := range node.Warnings {
		warnings[warning] = true
	}
	if v.core.OpeningGaps[key] {
		warnings[session.TreeOpeningUnresolved] = true
	}
	if warning := v.core.UsageGaps[key]; warning != "" {
		warnings[warning] = true
	}
	if v.indexError {
		warnings[session.TreeSourceUnreadable] = true
	}
}

type treeSubtotal struct {
	usage *usageSummaryBuilder
	price pricingReportFold
	gaps  map[string]bool
}

func (b *treeSubtotal) add(event storedEvent, a eventAttribution, p InvocationPricing) {
	if b.usage == nil {
		b.usage = newUsageSummaryBuilder()
	}
	b.usage.add(event, a, p.Legacy)
	b.price.add(pricingContribution(p))
}

func (b *treeSubtotal) gap(reason string) {
	if b.gaps == nil {
		b.gaps = map[string]bool{}
	}
	b.gaps[reason] = true
}

func (b *treeSubtotal) merge(other *treeSubtotal) {
	for reason := range other.gaps {
		b.gap(reason)
	}
	if other.usage == nil {
		return
	}
	if b.usage == nil {
		b.usage = newUsageSummaryBuilder()
	}
	a, c := b.usage, other.usage
	for k, v := range c.summary.Tokens {
		a.summary.Tokens[k] += v
	}
	a.summary.Counts["events"] += c.summary.Counts["events"]
	a.base.Add(a.base, c.base)
	a.provider.Add(a.provider, c.provider)
	a.complete = a.complete && c.complete
	a.providerComplete = a.providerComplete && c.providerComplete
	for name := range c.unpriced {
		a.unpriced[name] = true
	}
	b.price.merge(&other.price)
}

func treeReasons(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for reason := range values {
		out = append(out, reason)
	}
	sort.Strings(out)
	return out
}

func partialTreePrice(p *PricingReport) {
	p.APIEquivalent.Amount = nil
	p.APIEquivalent.Status = pricingUnavailable
	if p.APIEquivalent.KnownAmount != nil {
		p.APIEquivalent.Status = pricingPartial
	}
	p.Cost = &p.APIEquivalent
}

func degradeSessionSelf(s *SessionSummary, gaps map[string]bool, measured int) {
	for _, reason := range treeReasons(gaps) {
		if !slices.Contains(s.Warnings, reason) {
			s.Warnings = append(s.Warnings, reason)
		}
	}
	s.CatalogBaseCost, s.ProviderCost = nil, nil
	if measured == 0 {
		s.KnownCatalogBaseCost, s.KnownProviderCost = nil, nil
		s.Pricing.APIEquivalent.KnownAmount = nil
	}
	partialTreePrice(s.Pricing)
}

func (b *treeSubtotal) result(ruleSet string) *SessionTreeUsage {
	if b.usage == nil && len(b.gaps) != 0 {
		return nil
	}
	var total Summary
	if b.usage == nil {
		total = newUsageSummaryBuilder().finish()
	} else {
		total = b.usage.finish()
	}
	tokens := sessionUsageTokens()
	for k, v := range total.Tokens {
		tokens[k] = v
	}
	out := &SessionTreeUsage{
		EventCount: total.Counts["events"], Tokens: tokens, Pricing: b.price.result(ruleSet),
		CatalogBaseCost: total.CatalogBaseCost, ProviderCost: total.ProviderCost,
		KnownCatalogBaseCost: total.KnownCatalogBaseCost, KnownProviderCost: total.KnownProviderCost,
		Unpriced: total.Unpriced, Coverage: "complete", Warnings: treeReasons(b.gaps),
	}
	if len(b.gaps) != 0 {
		out.Coverage = "partial"
		out.CatalogBaseCost, out.ProviderCost = nil, nil
		partialTreePrice(out.Pricing)
	}
	return out
}

type treeAmounts struct {
	self, descendants, guardian treeSubtotal
	relationWarnings            map[string]bool
}

func (a *treeAmounts) relationshipWarning(reason string) {
	if a.relationWarnings == nil {
		a.relationWarnings = map[string]bool{}
	}
	a.relationWarnings[reason] = true
}

type treeLedgerRead struct {
	view    usageTreeRead
	amounts map[session.TreeKey]*treeAmounts
	reasons map[string]bool
}

func newTreeLedgerRead(view usageTreeRead) *treeLedgerRead {
	return &treeLedgerRead{view: view, amounts: map[session.TreeKey]*treeAmounts{}, reasons: map[string]bool{}}
}

func (l *treeLedgerRead) at(key session.TreeKey) *treeAmounts {
	row := l.amounts[key]
	if row == nil {
		row = &treeAmounts{}
		l.amounts[key] = row
	}
	return row
}

func (l *treeLedgerRead) add(key session.TreeKey, event storedEvent, a eventAttribution, priced InvocationPricing) {
	scope, measured, warning := codexEventScope(event)
	if scope == "unplaced" {
		if warning != "" {
			l.reasons[warning] = true
		}
		return
	}
	subtotal := &l.at(key).self
	if scope == codexGuardian {
		subtotal = &l.at(key).guardian
	}
	if warning != "" {
		subtotal.gap(warning)
		l.reasons[warning] = true
	}
	if measured {
		subtotal.add(event, a, priced)
	}
}

func (l *treeLedgerRead) fold(allows func(session.TreeKey) bool) {
	for key := range l.view.core.OpeningGaps {
		if allows(key) {
			l.at(key).self.gap(session.TreeOpeningUnresolved)
			l.reasons[session.TreeOpeningUnresolved] = true
		}
	}
	for key, warning := range l.view.core.UsageGaps {
		if allows(key) {
			l.at(key).self.gap(warning)
			l.reasons[warning] = true
		}
	}
	for _, key := range l.view.tree.Postorder() {
		if !allows(key) {
			continue
		}
		node := l.view.tree.Node(key)
		for _, warning := range node.Warnings {
			l.at(key).relationshipWarning(warning)
		}
		row := l.amounts[key]
		if node.Parent == "" || row == nil {
			continue
		}
		parentKey := session.TreeKey{Client: key.Client, ID: node.Parent}
		if allows(parentKey) {
			parent := l.at(parentKey)
			parent.descendants.merge(&row.self)
			parent.descendants.merge(&row.descendants)
			parent.guardian.merge(&row.guardian)
			for warning := range row.relationWarnings {
				parent.relationshipWarning(warning)
			}
		}
	}
}

func (l *treeLedgerRead) projection(key session.TreeKey, rules, scope string) *SessionTreeProjection {
	n := l.view.tree.Node(key)
	b := l.at(key)
	if scope == "" {
		scope = "unknown"
	}
	out := &SessionTreeProjection{Role: n.Role, Scope: scope, Coverage: "complete", Generation: l.view.vector}
	for _, warning := range n.Warnings {
		b.relationshipWarning(warning)
		if warning == session.TreeReindexRequired || warning == session.TreeUnresolved {
			b.descendants.gap(warning)
		}
	}
	if l.view.indexError {
		b.descendants.gap(session.TreeSourceUnreadable)
	}
	if n.Parent != "" {
		out.ParentSessionID = &n.Parent
	}
	if n.Root != "" {
		count := len(n.Children)
		out.RootSessionID, out.Depth = &n.Root, &n.Depth
		out.ChildCount, out.DescendantCount = &count, &n.Descendants
	}
	var total treeSubtotal
	total.merge(&b.self)
	total.merge(&b.descendants)
	total.merge(&b.guardian)
	out.Self, out.Descendants = b.self.result(rules), b.descendants.result(rules)
	out.HasGuardian = b.guardian.usage != nil || len(b.guardian.gaps) > 0
	if out.HasGuardian {
		out.Guardian = b.guardian.result(rules)
	}
	warnings := make(map[string]bool, len(total.gaps)+len(b.relationWarnings))
	for reason := range total.gaps {
		warnings[reason] = true
	}
	for reason := range b.relationWarnings {
		warnings[reason] = true
	}
	out.Warnings = treeReasons(warnings)
	if len(out.Warnings) != 0 {
		out.Coverage = "partial"
	}
	if n.Role == "unknown" && n.Root == "" {
		out.Coverage = "unavailable"
	} else {
		out.Total = total.result(rules)
	}
	return out
}

// ReadSessionRows returns the flat row order and the occurrence coverage of the
// whole selection. A caller can paginate rows without dropping its warnings.
// The read follows a moved vector at most MaxTreeReadRetries times. A caller
// generation pins it instead: a capture on any other vector, or one whose
// vector moves before it is verified, fails at once, so a pinned read is
// answered for that generation or not at all.
func (s *Service) ReadSessionRows(ctx context.Context, options SessionRowsOptions) (SessionRows, error) {
	return s.sessionRows(ctx, options, nil)
}

// ReadSessionRowsWithPriceCatalog includes freshness from the pricing snapshot
// that supplied the flat session rows and their tree projections.
func (s *Service) ReadSessionRowsWithPriceCatalog(ctx context.Context, options SessionRowsOptions) (SessionRows, UsagePriceCatalog, error) {
	var catalog UsagePriceCatalog
	rows, err := s.sessionRows(ctx, options, &catalog)
	return rows, catalog, err
}

func (s *Service) sessionRows(ctx context.Context, options SessionRowsOptions, catalog *UsagePriceCatalog) (SessionRows, error) {
	var rows SessionRows
	err := rereadTree(func(attempt int) (err error) {
		rows, err = s.readSessionRows(ctx, options, attempt, catalog)
		return err
	})
	return rows, err
}

func (s *Service) readSessionRows(ctx context.Context, options SessionRowsOptions, attempt int, catalog *UsagePriceCatalog) (SessionRows, error) {
	now := s.now()
	read, err := s.openPricingRead(ctx, now)
	if err != nil {
		return SessionRows{}, err
	}
	defer read.tx.Rollback()
	var view usageTreeRead
	hasCodex := options.Client == "" || options.Client == "codex"
	if hasCodex {
		view, err = s.readVerifiedTree(ctx, read, attempt, options.Generation)
		if err != nil {
			return SessionRows{}, err
		}
	}
	ledger := newTreeLedgerRead(view)
	allows := func(key session.TreeKey) bool {
		return (options.Client == "" || key.Client == options.Client) && options.Filter.Allows(key.Client, key.ID)
	}
	type dimensions struct {
		row     SessionSummary
		sum     *usageSummaryBuilder
		prices  pricingReportFold
		firstAt time.Time
	}
	owned := map[session.TreeKey]*dimensions{}
	err = read.visit(ctx, InvocationPricingFilter{Client: options.Client, From: options.From, To: options.To, occurrences: true}, func(event storedEvent, at time.Time) error {
		key := session.TreeKey{Client: event.Client, ID: event.SessionID}
		if !allows(key) {
			return nil
		}
		scope, measured, _ := codexEventScope(event)
		if !measured {
			ledger.add(key, event, eventAttribution{}, InvocationPricing{})
			return nil
		}
		if options.Model != "" && event.Model != options.Model {
			return nil
		}
		a, priced, err := read.price(event, at)
		if err != nil {
			return err
		}
		if err := legacyPricingError(priced); err != nil {
			return err
		}
		if event.Client == "codex" {
			ledger.add(key, event, a, priced)
		}
		if scope != codexExecution {
			return nil
		}
		row := owned[key]
		if row == nil {
			row = &dimensions{row: SessionSummary{Client: key.Client, SessionID: key.ID, FirstAt: event.EventAt}, sum: newUsageSummaryBuilder(), firstAt: at}
			owned[key] = row
		}
		row.row.LastAt = event.EventAt
		row.sum.add(event, a, priced.Legacy)
		row.prices.add(pricingContribution(priced))
		return nil
	})
	if err != nil {
		return SessionRows{}, err
	}
	ledger.fold(allows)
	for key, row := range ledger.amounts {
		if !allows(key) || owned[key] != nil ||
			row.self.usage == nil && row.descendants.usage == nil && row.guardian.usage == nil {
			continue
		}
		owned[key] = &dimensions{row: SessionSummary{Client: key.Client, SessionID: key.ID}, sum: newUsageSummaryBuilder()}
	}
	report := SessionRows{Sessions: make([]SessionSummary, 0, len(owned)), Generation: view.vector}
	for key, data := range owned {
		row := data.row
		row.applyUsage(data.sum.finish())
		row.Pricing = data.prices.result(read.rules.digest)
		if key.Client == "codex" {
			row.SessionTree = ledger.projection(key, read.rules.digest, options.Scopes[key])
			for _, warning := range row.SessionTree.Warnings {
				ledger.reasons[warning] = true
			}
			if row.SessionTree.RootSessionID == nil {
				report.Unlinked++
			}
			if gaps := ledger.at(key).self.gaps; len(gaps) != 0 {
				degradeSessionSelf(&row, gaps, data.prices.events)
			}
		}
		report.Sessions = append(report.Sessions, row)
	}
	sort.Slice(report.Sessions, func(i, j int) bool {
		a, b := report.Sessions[i], report.Sessions[j]
		aStart := owned[session.TreeKey{Client: a.Client, ID: a.SessionID}].firstAt
		bStart := owned[session.TreeKey{Client: b.Client, ID: b.SessionID}].firstAt
		if order := aStart.Compare(bStart); order != 0 {
			return order > 0
		}
		if a.Client != b.Client {
			return a.Client < b.Client
		}
		return a.SessionID < b.SessionID
	})
	report.Warnings = treeReasons(ledger.reasons)
	report.Partial = len(report.Warnings) != 0
	return report, read.commitUsageReport(ctx, now, catalog)
}
