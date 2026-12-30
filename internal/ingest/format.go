package ingest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

// Domain is an index that derives facts from a source independently.
type Domain string

const (
	DomainUsage   Domain = ConsumerUsage
	DomainSession Domain = ConsumerSession
)

// Format is one registered source format. A client may register several; its
// first registered format is the default that legacy rows without a stored
// format ID keep using. Structural recognition is registered separately.
type Format struct {
	Recognize         func(StructuralEvidence) Verdict
	RecognizerVersion int
	ID                string
	Client            sourceid.Client
	Kind              sourceid.Kind
	Domains           []Domain
	// FullOnChange makes any content change, including an append, a full read.
	FullOnChange bool
	// UsageFamily classifies one committed usage record. Nil leaves the family
	// unknown, so no comparison can prove an execution relation for it.
	UsageFamily func(FactIdentity) RecordFamily
	// CompareUsage proves a relation between two keys of this format from
	// verified bounded evidence. Nil leaves different keys Unproven.
	CompareUsage func(prior, next FactIdentity, proof UsageEvidence) UsageRelation
	Revisions    map[Domain]Revision
	Category     func(sourceid.Key) string
	Display      func(home string, key sourceid.Key) string
	// Gone rechecks whether a stored source the inventory did not see is gone.
	Gone func(Probe, sourceid.Key) bool
}

// Revision is the derivation revision of a format in one domain.
type Revision struct {
	Current int
	// CompatibleSince is the oldest stored revision that needs no replay.
	CompatibleSince int
	// Steps upgrade obsolete revisions and can select compatible revisions
	// for a contextual replay. An obsolete revision without a matching step
	// is replayed in full.
	Steps []ReplayStep
}

// Outdated reports whether a stored revision needs a replay or migration.
func (r Revision) Outdated(stored int) bool {
	return stored < r.CompatibleSince || stored > r.Current
}

// Step returns the upgrade step covering an outdated stored revision, or a
// compatible selective-replay step for a stored revision below Current.
func (r Revision) Step(stored int) (ReplayStep, bool) {
	if stored >= r.Current || stored == ReplayMarker {
		return ReplayStep{}, false
	}
	for _, step := range r.Steps {
		if step.FromMin <= stored && stored <= step.FromMax {
			return step, true
		}
	}
	return ReplayStep{}, false
}

// FactsOnly reports whether the step for a stored revision only adds facts to
// the events the source already holds.
func (r Revision) FactsOnly(stored int) bool {
	step, ok := r.Step(stored)
	return ok && step.Class == ReplayFactsOnly
}

// Probe carries the discovery evidence a Gone hook may consult.
type Probe struct {
	Home     string
	Observed map[string]bool
	Stat     func(string) (os.FileInfo, error)
}

// Registry is an immutable set of formats with their lookup rules.
type Registry struct {
	formats  []Format
	byID     map[string]int
	defaults map[sourceid.Client]int
}

// Unregistered clients, including legacy rows without a client, keep the
// revision rule that applied to every non-Codex source before the registry.
var (
	unregisteredUsageRevision = Revision{Current: 16, CompatibleSince: 9, Steps: []ReplayStep{
		{FromMin: 8, FromMax: 8, Class: ReplayFactsOnly},
	}}
	unregisteredSessionRevision = Revision{Current: 6, CompatibleSince: 6}
)

// NewRegistry validates formats in priority order.
func NewRegistry(formats ...Format) (*Registry, error) {
	r := &Registry{formats: make([]Format, len(formats)), byID: map[string]int{}, defaults: map[sourceid.Client]int{}}
	for i, format := range formats {
		if format.ID == "" {
			return nil, errors.New("format registry: empty format ID")
		}
		if _, duplicate := r.byID[format.ID]; duplicate {
			return nil, fmt.Errorf("format registry: duplicate format %q", format.ID)
		}
		if _, ok := sourceid.LookupClient(string(format.Client)); !ok {
			return nil, fmt.Errorf("format registry: format %q has unknown client %q", format.ID, format.Client)
		}
		switch format.Kind {
		case sourceid.Transcript, sourceid.Conversation, sourceid.Telemetry, sourceid.DBSession, sourceid.Sidecar:
		default:
			return nil, fmt.Errorf("format registry: format %q has unknown kind %q", format.ID, format.Kind)
		}
		if len(format.Domains) == 0 {
			return nil, fmt.Errorf("format registry: format %q serves no domain", format.ID)
		}
		seen := map[Domain]bool{}
		for _, domain := range format.Domains {
			if domain != DomainUsage && domain != DomainSession || seen[domain] {
				return nil, fmt.Errorf("format registry: format %q has invalid domain %q", format.ID, domain)
			}
			seen[domain] = true
			revision, ok := format.Revisions[domain]
			if !ok || revision.CompatibleSince > revision.Current || revision.CompatibleSince < 0 {
				return nil, fmt.Errorf("format registry: format %q has no valid %s revision", format.ID, domain)
			}
			for _, step := range revision.Steps {
				if step.FromMin > step.FromMax || (step.FromMax >= revision.CompatibleSince && step.Select == nil || step.FromMax >= revision.Current) || step.FromMin <= ReplayMarker ||
					step.Class != ReplayFactsOnly && step.Class != ReplayFull {
					return nil, fmt.Errorf("format registry: format %q has invalid %s step", format.ID, domain)
				}
			}
		}
		for domain := range format.Revisions {
			if !seen[domain] {
				return nil, fmt.Errorf("format registry: format %q has a revision for undeclared domain %q", format.ID, domain)
			}
		}
		r.formats[i] = cloneFormat(format)
		r.byID[format.ID] = i
		if _, ok := r.defaults[format.Client]; !ok {
			r.defaults[format.Client] = i
		}
	}
	return r, nil
}

func cloneFormat(format Format) Format {
	format.Domains = slices.Clone(format.Domains)
	revisions := make(map[Domain]Revision, len(format.Revisions))
	for domain, revision := range format.Revisions {
		revision.Steps = slices.Clone(revision.Steps)
		revisions[domain] = revision
	}
	format.Revisions = revisions
	return format
}

// MustRegistry is NewRegistry for static registrations.
func MustRegistry(formats ...Format) *Registry {
	r, err := NewRegistry(formats...)
	if err != nil {
		panic(err)
	}
	return r
}

// Formats returns the registered formats in priority order.
func (r *Registry) Formats() []Format {
	var formats []Format
	for _, format := range r.formats {
		formats = append(formats, cloneFormat(format))
	}
	return formats
}

// Format looks up a format by ID.
func (r *Registry) Format(id string) (Format, bool) {
	i, ok := r.byID[id]
	if !ok {
		return Format{}, false
	}
	return cloneFormat(r.formats[i]), true
}

// DefaultFormat is the first registered format of a client. A client counts
// as enabled only when it has one.
func (r *Registry) DefaultFormat(client sourceid.Client) (Format, bool) {
	i, ok := r.defaults[client]
	if !ok {
		return Format{}, false
	}
	return cloneFormat(r.formats[i]), true
}

// Resolve returns the format a row names, or the client's default for a
// legacy row without a format ID.
func (r *Registry) Resolve(client sourceid.Client, formatID string) (Format, bool) {
	if formatID == "" {
		return r.DefaultFormat(client)
	}
	format, ok := r.Format(formatID)
	if !ok || format.Client != client {
		return Format{}, false
	}
	return format, true
}

// Serves reports whether a format derives facts in a domain.
func (f Format) Serves(domain Domain) bool {
	for _, served := range f.Domains {
		if served == domain {
			return true
		}
	}
	return false
}

// ClientRevision answers the version comparisons that key only on a client
// name: the client's default format revision in a domain, or the rule for
// unregistered clients.
func (r *Registry) ClientRevision(client string, domain Domain) Revision {
	if i, ok := r.defaults[sourceid.Client(client)]; ok {
		if revision, served := r.formats[i].Revisions[domain]; served {
			revision.Steps = slices.Clone(revision.Steps)
			return revision
		}
	}
	if domain == DomainSession {
		return unregisteredSessionRevision
	}
	revision := unregisteredUsageRevision
	revision.Steps = slices.Clone(revision.Steps)
	return revision
}

const (
	FormatCodexRollout          = "codex-rollout/v1"
	FormatClaudeProjectJSONL    = "claude-project-jsonl/v1"
	FormatClaudeModelCalls      = "claude_model_calls"
	FormatAntigravityTranscript = "antigravity-transcript/v1"
	FormatCodexOTel             = "codex-otel/v1"
)

func formatIssueCategory(key sourceid.Key) string {
	if !filepath.IsAbs(key.Stored) {
		return "transcript"
	}
	for dir := filepath.Clean(key.Stored); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		parent := filepath.Dir(dir)
		for _, root := range transcriptIssueRoots {
			if filepath.Join(filepath.Base(parent), filepath.Base(dir)) == root.root {
				return root.category
			}
		}
	}
	return "transcript"
}

func formatIssueDisplay(home string, key sourceid.Key) string {
	return transcriptIssuePath(home, string(key.Client), key.Stored, transcriptIssueCategory(home, key.Stored))
}

// The initial revisions are the effective versions before the registry, so
// adopting it rereads nothing. Codex accepts only its current usage revision;
// Claude and Antigravity accept 9 through 16, and their version 8 (and Claude
// version 7) only gains request facts.
//
// Claude usage revision 17 also records the request of each message. Revisions
// 9 through 16 stay compatible, so raising it rereads nothing by itself. The
// revision proves nothing about requests either: an append records it after
// reading only the new part. usage_claude_request_sources lists the sources
// that were read from their start.
func builtinFormats() []Format {
	transcriptGone := func(client string) func(Probe, sourceid.Key) bool {
		return func(p Probe, key sourceid.Key) bool {
			return SourceGone(client, key.Stored, p.Observed, p.Stat)
		}
	}
	return []Format{
		{
			ID: FormatCodexRollout, Client: sourceid.Codex, Kind: sourceid.Transcript,
			Recognize: recognizeCodex, RecognizerVersion: 3,
			Domains: []Domain{DomainUsage, DomainSession}, UsageFamily: codexUsageFamily,
			Revisions: map[Domain]Revision{
				DomainUsage:   {Current: 16, CompatibleSince: 16},
				DomainSession: {Current: 7, CompatibleSince: 7},
			},
			Category: formatIssueCategory, Display: formatIssueDisplay,
			Gone: transcriptGone(string(sourceid.Codex)),
		},
		{
			ID: FormatClaudeProjectJSONL, Client: sourceid.Claude, Kind: sourceid.Transcript,
			Recognize: recognizeClaude, RecognizerVersion: 2,
			Domains: []Domain{DomainUsage, DomainSession}, UsageFamily: claudeUsageFamily,
			Revisions: map[Domain]Revision{
				DomainUsage: {Current: 17, CompatibleSince: 9, Steps: []ReplayStep{
					{FromMin: 7, FromMax: 8, Class: ReplayFactsOnly},
					{FromMin: 9, FromMax: 16, Class: ReplayFull, Select: func(row SourceRow, deps DependencySet) bool {
						return deps.Client == sourceid.Claude && deps.Domain == DomainUsage && deps.Contains(row.Key)
					}},
				}},
				DomainSession: {Current: 6, CompatibleSince: 6},
			},
			Category: formatIssueCategory, Display: formatIssueDisplay,
			Gone: transcriptGone(string(sourceid.Claude)),
		},
		{
			// A sent record and its return can span two reads, so any change
			// reads the file from the start.
			ID: FormatClaudeModelCalls, Client: sourceid.Claude, Kind: sourceid.Sidecar,
			Recognize: recognizeClaudeModelCalls, RecognizerVersion: 1,
			Domains: []Domain{DomainUsage}, FullOnChange: true,
			Revisions: map[Domain]Revision{DomainUsage: {Current: 1, CompatibleSince: 1}},
			Category:  formatIssueCategory, Display: formatIssueDisplay,
			Gone: transcriptGone(string(sourceid.Claude)),
		},
		{
			ID: FormatAntigravityTranscript, Client: sourceid.Antigravity, Kind: sourceid.Conversation,
			Recognize: recognizeAntigravity, RecognizerVersion: 1,
			Domains: []Domain{DomainUsage, DomainSession}, UsageFamily: antigravityUsageFamily,
			Revisions: map[Domain]Revision{
				DomainUsage: {Current: 16, CompatibleSince: 9, Steps: []ReplayStep{
					{FromMin: 8, FromMax: 8, Class: ReplayFactsOnly},
				}},
				DomainSession: {Current: 6, CompatibleSince: 6},
			},
			Category: formatIssueCategory, Display: formatIssueDisplay,
			Gone: func(p Probe, key sourceid.Key) bool {
				return AntigravityGone(p.Home, key.Stored, p.Observed)
			},
		},
		{
			ID: FormatCodexOTel, Client: sourceid.Codex, Kind: sourceid.Telemetry,
			Domains:   []Domain{DomainSession},
			Revisions: map[Domain]Revision{DomainSession: {Current: 6, CompatibleSince: 6}},
			Category:  formatIssueCategory, Display: formatIssueDisplay,
		},
		openCodeFormat(),
	}
}

var defaultRegistry = MustRegistry(builtinFormats()...)

// DefaultRegistry returns the formats this build reads.
func DefaultRegistry() *Registry { return defaultRegistry }

// ClientRevision consults the default registry.
func ClientRevision(client string, domain Domain) Revision {
	return defaultRegistry.ClientRevision(client, domain)
}
