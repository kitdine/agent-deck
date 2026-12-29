// Package ingest discovers and decodes transcript inputs once for all index consumers.
package ingest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

const (
	DefaultBudget       = int64(64 << 20)
	decodedWeightFactor = int64(64)
	ConsumerUsage       = "usage"
	ConsumerSession     = "session"
)

var ErrSourceChanged = errors.New("shared ingestion source changed")
var ErrPlanIncomplete = errors.New("shared ingestion plan is incomplete")
var ErrPlanMismatch = errors.New("shared ingestion plan does not cover requested source")

type Source struct {
	Client     string
	Path       string
	Priority   int
	Identity   string
	Size       int64
	ModifiedAt int64
	ChangedAt  int64
	Stable     bool
	ReadError  error              `json:"-"`
	Native     *AntigravitySource `json:"-"`
	// Link is the generation of the symbolic links that keep an unreadable
	// source from being resolved.
	Link string `json:"-"`
	// Format is the registered format discovery chose, or "" for the client's
	// default format. A directory that could not be listed has none.
	Format string `json:",omitempty"`
}

// Serves reports whether the source's format derives facts in domain.
func (s Source) Serves(domain Domain) bool {
	format, ok := defaultRegistry.Format(s.Format)
	return !ok || format.Serves(domain)
}

// SourcesFor keeps the sources whose format serves domain. The result is nil
// only for a nil inventory, which asks a scan to discover its own.
func SourcesFor(domain Domain, sources []Source) []Source {
	if !slices.ContainsFunc(sources, func(s Source) bool { return !s.Serves(domain) }) {
		return sources
	}
	served := make([]Source, 0, len(sources))
	for _, source := range sources {
		if source.Serves(domain) {
			served = append(served, source)
		}
	}
	return served
}

type EventKind string

const (
	EventContext  EventKind = "context"
	EventUsage    EventKind = "usage"
	EventTool     EventKind = "tool"
	EventDocument EventKind = "document"
	EventOther    EventKind = "other"
)

type Record struct {
	Offset, End int64
	Sequence    uint64
	Kind        EventKind
	Value       map[string]any
	Malformed   bool
}

type Batch struct {
	Records []Record
}

type Stream struct {
	Start   int64 // start of this consumer’s requested byte range
	Source  Source
	Batches <-chan Batch
	entry   *streamEntry
}

func (s Stream) Wait(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.entry.finished:
		return append([]byte(nil), s.entry.tail...), s.entry.err
	}
}

// ValidateCapturedRange revalidates the exact finite byte range decoded by
// the coordinator. Append-only growth beyond that range remains valid, while
// any rewrite of captured bytes is rejected before domain publication.
func (s Stream) ValidateCapturedRange() error {
	_, err := s.CapturedRangeProof(context.Background())
	return err
}

// CapturedRangeProof revalidates the captured byte range like
// ValidateCapturedRange and returns the proof bound to the file generation
// that held it, so a later check needs only a stat while that generation lasts.
func (s Stream) CapturedRangeProof(ctx context.Context) (RangeProof, error) {
	<-s.entry.finished
	if s.entry.err != nil {
		return RangeProof{}, s.entry.err
	}
	if !s.entry.capturedReady {
		return RangeProof{}, ErrSourceChanged
	}
	proof := RangeProof{Generation: s.Source, Start: s.entry.capturedStart, End: s.entry.capturedEnd, Digest: s.entry.capturedDigest}
	// The same strong metadata tuple already proves the captured bytes. Avoid
	// opening another descriptor merely to obtain the same stat result.
	if info, err := os.Stat(s.Source.Path); err != nil {
		return RangeProof{}, err
	} else if SameGeneration(s.Source, info) {
		return proof, nil
	}
	return proof.Reprove(ctx)
}

// RangeProof binds the digest of the bytes [Start,End) to a file generation
// known to hold them.
type RangeProof struct {
	Generation Source
	Start, End int64
	Digest     [sha256.Size]byte
}

// Current reports, with one stat, whether the file is still Generation. Any
// write changes the change time, so the range is then still proven.
func (p RangeProof) Current() bool {
	return p.Generation.Path != "" && Validate(p.Generation) == nil
}

// Reprove reads the range again and returns the proof bound to the file's
// generation observed before that read. Same-identity growth after End
// remains valid; any other change is ErrSourceChanged.
func (p RangeProof) Reprove(ctx context.Context) (RangeProof, error) {
	file, err := os.Open(p.Generation.Path)
	if err != nil {
		return RangeProof{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return RangeProof{}, err
	}
	identity, changedAt, stable := fileGeneration(info)
	if !p.Generation.Stable || !stable || identity != p.Generation.Identity || p.Start < 0 || p.End < p.Start || info.Size() < p.End {
		return RangeProof{}, ErrSourceChanged
	}
	next := p
	next.Generation.Size, next.Generation.ModifiedAt, next.Generation.ChangedAt = info.Size(), info.ModTime().UnixNano(), changedAt
	// Any write updates the change time, so an identical generation proves the
	// range without reading it again.
	if SameGeneration(p.Generation, info) {
		return next, nil
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, contextReader{ctx: ctx, reader: readset.Reader(io.NewSectionReader(file, p.Start, p.End-p.Start), "session", p.Generation.Path, "prefix_verify", "range_reproof")}); err != nil {
		return RangeProof{}, err
	}
	if !bytes.Equal(hash.Sum(nil), p.Digest[:]) {
		return RangeProof{}, ErrSourceChanged
	}
	return next, nil
}

// contextReader stops a long range read once ctx is done.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

type sourceFile interface {
	io.Reader
	io.Closer
	Stat() (os.FileInfo, error)
}

type Options struct {
	Metrics      *Metrics
	Workers      int
	Budget       int64
	Open         func(string) (sourceFile, error)
	RequirePlans bool

	// AntigravityMetrics overrides Metrics for Antigravity record streams when set.
	AntigravityMetrics *Metrics
}

// ReadRange is a validated byte interval needed by one domain. The coordinator
// reads the union only after both domains seal their finite source plans.
type ReadRange struct {
	Trace       readset.Reason `json:"-"`
	Start       int64
	End         int64
	AnchorStart int64
	AnchorHash  string
}

type discoveryRoot struct {
	client   string
	path     string
	priority int
}

func discoveryRoots(home string) []discoveryRoot {
	return []discoveryRoot{
		{client: "codex", path: filepath.Join(home, ".codex", "archived_sessions"), priority: 0},
		{client: "claude", path: filepath.Join(home, ".claude", "projects"), priority: 0},
		{client: "codex", path: filepath.Join(home, ".codex", "sessions"), priority: 1},
	}
}

// fileFormat reports whether the root lists a file of this name, and the
// format of its source. Claude keeps a session's model call records at
// <project>/<session>/subagents/model-calls/<name>.jsonl.record; a record
// anywhere else is not a source.
func (r discoveryRoot) fileFormat(path string) (format string, ok bool) {
	if strings.HasSuffix(path, ".jsonl") || r.client == "codex" && strings.HasSuffix(path, ".jsonl.zst") {
		return "", true
	}
	if r.client != "claude" || !strings.HasSuffix(path, ".jsonl.record") {
		return "", false
	}
	relative, err := filepath.Rel(r.path, path)
	if err != nil {
		return "", false
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != 5 || parts[2] != "subagents" || parts[3] != "model-calls" {
		return "", false
	}
	return FormatClaudeModelCalls, true
}

func sourceRoot(home, path string) discoveryRoot {
	for _, root := range discoveryRoots(home) {
		if strings.HasPrefix(filepath.Clean(path), root.path+string(filepath.Separator)) {
			return root
		}
	}
	return discoveryRoot{}
}

// SourceClient names the client whose discovery root holds path, or "" when
// no root holds it or its client has no registered format.
func SourceClient(home, path string) string {
	client := sourceRoot(home, path).client
	if AntigravitySourceClient(home, path) {
		client = Antigravity
	}
	if _, ok := defaultRegistry.DefaultFormat(sourceid.Client(client)); !ok {
		return ""
	}
	return client
}

// DiscoveredSourceGone rechecks absence with the Gone hook of the client's
// default format. A path no root holds keeps the generic file policy.
func DiscoveredSourceGone(home, path string, observed map[string]bool, stat func(string) (os.FileInfo, error)) bool {
	client := SourceClient(home, path)
	if format, ok := defaultRegistry.DefaultFormat(sourceid.Client(client)); ok && format.Gone != nil {
		return format.Gone(Probe{Home: home, Observed: observed, Stat: stat}, sourceid.Key{Client: format.Client, Kind: format.Kind, Stored: path})
	}
	return SourceGone(client, path, observed, stat)
}

// WithHidden restores previously indexed paths that discovery could not resolve:
// a hidden directory link, or a native conversation awaiting a summary or deletion.
func WithHidden(home string, sources []Source, known []string) []Source {
	sources, _ = PlanHidden(home, sources, known)
	return sources
}

// PlanHidden also returns provisional native removals. Coordinated scans must
// resolve these before either consumer can retire its committed checkpoint.
func PlanHidden(home string, sources []Source, known []string) ([]Source, []string) {
	var removals []string
	observed := make(map[string]bool, len(sources))
	for _, source := range sources {
		observed[source.Path] = source.ReadError != nil
	}
	var agPaths platform.AntigravityPaths
	var agOK, agRootRecorded bool
	if len(known) > 0 {
		if paths, err := platform.NewAntigravityPaths(home); err == nil {
			agPaths, agOK = paths, true
			agRootRecorded = antigravityRootRecorded(paths, observed)
		}
	}
	for _, path := range known {
		if _, seen := observed[path]; seen {
			continue
		}
		if agOK {
			if id, ok := antigravityLogicalPath(agPaths, path); ok {
				gone := antigravitySourceGone(agPaths, id, agRootRecorded)
				if gone {
					removals = append(removals, path)
				} else {
					sources = append(sources, antigravityHeld(agPaths, path, id, agRootRecorded))
				}
				observed[path] = !gone
				continue
			}
		}
		root := sourceRoot(home, path)
		if root.client == "" || unlisted(root.client, path, observed) {
			continue
		}
		if link := linkGeneration(root.client, path); link != "" {
			format, _ := root.fileFormat(filepath.Clean(path))
			sources = append(sources, Source{Client: root.client, Path: path, Priority: root.priority, Identity: "unreadable", ReadError: errLeadsNowhere, Link: link, Format: format})
			observed[path] = true
		}
	}
	sortSources(sources)
	return sources, removals
}

// Discover lists the sources below the three client roots. A root may itself be
// a symbolic link; its sources keep the root's own spelling. Links below a root
// to directories are not followed.
func Discover(home string) ([]Source, error) {
	return DiscoverWithMetrics(context.Background(), home, nil)
}

// DiscoverWithMetrics is Discover for a scan round. It counts the snapshots of
// native databases it copies and stops when ctx is done, also inside a copy. A
// stopped discovery returns no sources.
func DiscoverWithMetrics(ctx context.Context, home string, metrics *Metrics) ([]Source, error) {
	roots := discoveryRoots(home)
	jobs, results := make(chan discoveryRoot), make(chan Source)
	var wait sync.WaitGroup
	for worker := 0; worker < DynamicWorkers(len(roots)); worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for root := range jobs {
				// The trailing separator resolves a root that is a link.
				_ = filepath.WalkDir(root.path+string(filepath.Separator), func(path string, entry fs.DirEntry, walkErr error) error {
					if err := ctx.Err(); err != nil {
						return err
					}
					path = filepath.Clean(path)
					if path == root.path && walkErr == nil && !entry.IsDir() {
						// A looping root may be observed as the link itself.
						_, walkErr = os.Stat(path)
					}
					if Absent(walkErr) {
						if !leadsNowhere(path) {
							return nil
						}
						walkErr = errLeadsNowhere
					}
					if walkErr != nil {
						// The directory stands for its sources: it is reported as
						// unreadable, and SourceGone keeps everything below it.
						results <- Source{Client: root.client, Path: unlistedPath(root.client, path), Priority: root.priority, Identity: "unreadable", ReadError: walkErr}
						return nil
					}
					format, listed := root.fileFormat(path)
					if entry.IsDir() || !listed {
						return nil
					}
					path, info, err := statSource(sourceNames(root.client, path), os.Stat)
					var source Source
					switch {
					case err == nil:
						source = ObserveSource(root.client, path, root.priority, info)
						if !info.Mode().IsRegular() {
							source.ReadError = errors.New("source is not a regular file")
						}
					case Absent(err):
						return nil
					default:
						source = Source{Client: root.client, Path: filepath.Clean(path), Priority: root.priority, Identity: "unreadable"}
						if root.client == "codex" {
							source = codexSource(path, root.priority, "unreadable")
						}
						source.ReadError = err
					}
					source.Format = format
					results <- source
					return nil
				})
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, root := range roots {
			jobs <- root
		}
	}()
	go func() { wait.Wait(); close(results) }()
	byPath := make(map[string]Source)
	for source := range results {
		if previous, exists := byPath[source.Path]; !exists || previous.Compressed() {
			byPath[source.Path] = source
		}
	}
	sources := make([]Source, 0, len(byPath))
	for _, source := range byPath {
		if source.ReadError == errLeadsNowhere || errors.Is(source.ReadError, syscall.ELOOP) {
			source.Link = linkGeneration(source.Client, source.Path)
		}
		sources = append(sources, source)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sources = append(sources, discoverAntigravity(ctx, home, metrics)...)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortSources(sources)
	return sources, nil
}

func sortSources(sources []Source) {
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].Priority != sources[j].Priority {
			return sources[i].Priority < sources[j].Priority
		}
		return sources[i].Path < sources[j].Path
	})
}

// FingerprintSources binds a checkpoint to the finite metadata inventory used
// by a shared scan round. It intentionally does not restat paths: growth after
// discovery must produce a different fingerprint on the next observation, not
// advance the checkpoint for the current round.
func FingerprintSources(sources []Source) string {
	ordered := append([]Source(nil), sources...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].Path < ordered[j].Path
	})
	hash := sha256.New()
	for _, source := range ordered {
		_, _ = fmt.Fprintf(hash, "%s\x00%s\x00%d\x00%s\x00%d\x00%d\x00%d\x00%t\n",
			source.Client, source.Path, source.Priority, source.Identity, source.Size,
			source.ModifiedAt, source.ChangedAt, source.Stable)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func DynamicWorkers(tasks int) int {
	if tasks <= 0 {
		return 0
	}
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 32 {
		workers = 32
	}
	if workers > tasks {
		workers = tasks
	}
	return workers
}

func FileIdentity(info os.FileInfo) string {
	identity, _, _ := fileGeneration(info)
	return identity
}

// FileGeneration returns the strongest portable metadata tuple available to
// the shared planner. Stable is false when the platform cannot expose the
// change-time component required to skip a content anchor read safely.
func FileGeneration(info os.FileInfo) (identity string, changedAt int64, stable bool) {
	return fileGeneration(info)
}

type streamEntry struct {
	source           Source
	channels         map[string]chan Batch
	skipCh           map[string]chan struct{}
	skipped          map[string]bool
	allSkipped       chan struct{}
	allSkippedClosed bool
	finished         chan struct{}
	tail             []byte
	err              error
	weight           int64
	released         bool
	planned          map[string]ReadRange
	planningComplete map[string]bool
	planErr          error
	capturedStart    int64
	capturedEnd      int64
	capturedDigest   [sha256.Size]byte
	capturedReady    bool
}

type Coordinator struct {
	metrics            *Metrics
	antigravityMetrics *Metrics

	mu      sync.RWMutex
	sources []Source
	entries map[string]*streamEntry
	active  map[string]bool
	doneCh  map[string]chan struct{}
	used    int64
	// reading counts the admitted source reads not finished yet.
	reading   int
	budget    int64
	workers   int
	open      func(string) (sourceFile, error)
	wake      chan struct{}
	startOnce sync.Once
	cancel    context.CancelFunc
	done      chan struct{}
	planning  bool
	sealed    map[string]bool
	planReady chan struct{}
	planOnce  sync.Once
	// released is closed and replaced whenever budget is returned.
	released chan struct{}
}

func NewCoordinator(sources []Source, options Options) *Coordinator {
	workers := options.Workers
	if workers <= 0 {
		workers = DynamicWorkers(len(sources))
	}
	budget := options.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	open := options.Open
	if open == nil {
		open = func(path string) (sourceFile, error) { return os.Open(path) }
	}
	ordered := append([]Source(nil), sources...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].Path < ordered[j].Path
	})
	entries := make(map[string]*streamEntry, len(ordered))
	for _, source := range ordered {
		entries[filepath.Clean(source.Path)] = &streamEntry{
			source:   source,
			channels: map[string]chan Batch{ConsumerUsage: make(chan Batch), ConsumerSession: make(chan Batch)},
			skipCh:   map[string]chan struct{}{ConsumerUsage: make(chan struct{}), ConsumerSession: make(chan struct{})},
			skipped:  map[string]bool{}, planned: map[string]ReadRange{}, planningComplete: map[string]bool{}, allSkipped: make(chan struct{}), finished: make(chan struct{}),
		}
	}
	antigravityMetrics := options.AntigravityMetrics
	if antigravityMetrics == nil {
		antigravityMetrics = options.Metrics
	}
	c := &Coordinator{
		metrics: options.Metrics, antigravityMetrics: antigravityMetrics,
		sources: ordered, entries: entries,
		active: map[string]bool{ConsumerUsage: true, ConsumerSession: true},
		doneCh: map[string]chan struct{}{ConsumerUsage: make(chan struct{}), ConsumerSession: make(chan struct{})},
		budget: budget, workers: workers, open: open, wake: make(chan struct{}, 1), done: make(chan struct{}),
		planning: options.RequirePlans, sealed: map[string]bool{}, planReady: make(chan struct{}), released: make(chan struct{}),
	}
	// A domain plans only the sources it is served, so the others must not
	// hold its seal or their own reads.
	for _, source := range ordered {
		for _, domain := range []Domain{DomainUsage, DomainSession} {
			if !source.Serves(domain) {
				c.Skip(source.Path, string(domain))
			}
		}
	}
	return c
}

func (c *Coordinator) Start(parent context.Context) {
	c.startOnce.Do(func() {
		ctx, cancel := context.WithCancel(parent)
		c.cancel = cancel
		jobs := make(chan admission)
		var wait sync.WaitGroup
		for worker := 0; worker < c.workers; worker++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				for item := range jobs {
					tail, err := c.read(ctx, item.source, item.read)
					c.finish(item.source.Path, tail, err)
				}
			}()
		}
		go c.schedule(ctx, jobs)
		go func() { wait.Wait(); close(c.done) }()
	})
}

type admission struct {
	source Source
	read   ReadRange
}

func (c *Coordinator) schedule(ctx context.Context, jobs chan<- admission) {
	defer close(jobs)
	if c.planning {
		select {
		case <-ctx.Done():
			c.finishRemaining(0, ctx.Err())
			return
		case <-c.planReady:
		}
	}
	for index, source := range c.sources {
		entry, read, need, planErr := c.admissionFor(source.Path)
		if planErr != nil {
			c.finish(source.Path, nil, planErr)
			continue
		}
		allSkipped := entry.allSkipped
		select {
		case <-allSkipped:
			c.finish(source.Path, nil, nil)
			continue
		default:
		}
		if !need || !source.Stable {
			c.finish(source.Path, nil, nil)
			continue
		}
		weight := (read.End - read.Start) * decodedWeightFactor
		if weight <= 0 {
			weight = 1
		}
		if err := c.acquire(ctx, source.Path, weight); err != nil {
			c.finish(source.Path, nil, err)
			c.finishRemaining(index+1, err)
			return
		}
		select {
		case jobs <- admission{source: source, read: read}:
		case <-ctx.Done():
			c.finish(source.Path, nil, ctx.Err())
			c.finishRemaining(index+1, ctx.Err())
			return
		}
	}
}

// Plan records one domain's validated range before source body admission. Both
// domains must either Plan or Skip every discovered source before Seal releases
// the scheduler when RequirePlans is enabled.
func (c *Coordinator) Plan(path, consumer string, read ReadRange) error {
	if consumer != ConsumerUsage && consumer != ConsumerSession {
		return ErrPlanMismatch
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.planning {
		return nil
	}
	if c.sealed[consumer] {
		return ErrPlanIncomplete
	}
	entry := c.entries[filepath.Clean(path)]
	if entry == nil || entry.skipped[consumer] || read.Start < 0 || read.End < read.Start || read.End > entry.source.Size {
		return ErrPlanMismatch
	}
	if IsSourceReadError(entry.planErr) {
		entry.planningComplete[consumer] = true
		return nil
	}
	if read.Start > 0 && read.AnchorHash == "" {
		// The anchor can disappear or become unreadable after the planner
		// chose a range. Deliver that failure with this source's stream.
		anchorFailure := func(err error) error {
			if !IsFileReadFailure(err) {
				return err
			}
			failure := SourceFailure(entry.source, err)
			if !IsSourceReadError(failure) {
				return failure
			}
			entry.planErr = failure
			entry.planningComplete[consumer] = true
			return nil
		}
		read.AnchorStart = max(int64(0), read.Start-4096)
		file, err := c.open(entry.source.Path)
		if err != nil {
			return anchorFailure(err)
		}
		readerAt, ok := file.(io.ReaderAt)
		if !ok {
			file.Close()
			return ErrPlanMismatch
		}
		anchor := make([]byte, read.Start-read.AnchorStart)
		anchorReader := readset.Reader(io.NewSectionReader(readerAt, read.AnchorStart, int64(len(anchor))), consumer, entry.source.Path, "prefix_verify", "plan_anchor")
		_, err = io.ReadFull(c.metrics.MeasureRead(anchorReader, ReadVerification), anchor)
		closeErr := file.Close()
		if err != nil {
			return anchorFailure(err)
		}
		if closeErr != nil {
			return anchorFailure(closeErr)
		}
		digest := sha256.Sum256(anchor)
		read.AnchorHash = hex.EncodeToString(digest[:])
	}
	if existing, found := entry.planned[consumer]; found && existing != read {
		return ErrPlanMismatch
	}
	entry.planned[consumer] = read
	entry.planningComplete[consumer] = true
	return nil
}

// Seal makes one domain's finite source plan immutable. A source read cannot
// begin until both domain seals are present.
func (c *Coordinator) Seal(consumer string) error {
	if consumer != ConsumerUsage && consumer != ConsumerSession {
		return ErrPlanMismatch
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.planning {
		return nil
	}
	if c.sealed[consumer] {
		return nil
	}
	for _, entry := range c.entries {
		if (entry.planErr != nil && !IsSourceReadError(entry.planErr)) || (!entry.skipped[consumer] && !entry.planningComplete[consumer]) {
			return ErrPlanIncomplete
		}
	}
	c.sealed[consumer] = true
	if c.sealed[ConsumerUsage] && c.sealed[ConsumerSession] {
		c.planOnce.Do(func() { close(c.planReady) })
	}
	return nil
}

// AbandonPlan removes one failed consumer's partial plan and seals that domain
// as skipped. The other consumer can still read and publish its independent
// result instead of inheriting the planning failure.
func (c *Coordinator) AbandonPlan(consumer string) error {
	if consumer != ConsumerUsage && consumer != ConsumerSession {
		return ErrPlanMismatch
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.planning || c.sealed[consumer] {
		return nil
	}
	for _, entry := range c.entries {
		delete(entry.planned, consumer)
		entry.planningComplete[consumer] = true
		if !entry.skipped[consumer] {
			entry.skipped[consumer] = true
			close(entry.skipCh[consumer])
		}
		if !entry.allSkippedClosed && entry.skipped[ConsumerUsage] && entry.skipped[ConsumerSession] {
			entry.allSkippedClosed = true
			close(entry.allSkipped)
		}
	}
	c.sealed[consumer] = true
	if c.sealed[ConsumerUsage] && c.sealed[ConsumerSession] {
		c.planOnce.Do(func() { close(c.planReady) })
	}
	return nil
}

func (c *Coordinator) admissionFor(path string) (*streamEntry, ReadRange, bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.entries[filepath.Clean(path)]
	if entry == nil {
		return nil, ReadRange{}, false, ErrPlanMismatch
	}
	if entry.planErr != nil {
		return entry, ReadRange{}, false, entry.planErr
	}
	if !c.planning {
		return entry, ReadRange{Start: 0, End: entry.source.Size}, true, nil
	}
	if !c.sealed[ConsumerUsage] || !c.sealed[ConsumerSession] {
		return entry, ReadRange{}, false, ErrPlanIncomplete
	}
	need := false
	read := ReadRange{Start: entry.source.Size, End: 0}
	for _, consumer := range []string{ConsumerUsage, ConsumerSession} {
		if entry.skipped[consumer] {
			continue
		}
		planned, found := entry.planned[consumer]
		if !found {
			return entry, ReadRange{}, false, ErrPlanIncomplete
		}
		if !need || planned.Start < read.Start {
			read.Start = planned.Start
		}
		if planned.End > read.End {
			read.End = planned.End
		}
		need = true
	}
	return entry, read, need, nil
}

func (c *Coordinator) acquire(ctx context.Context, path string, weight int64) error {
	for {
		c.mu.Lock()
		entry := c.entries[filepath.Clean(path)]
		// Reduced results may hold the whole budget until the writer reaches a
		// source not read yet, so one read is always admitted.
		reserved := min(weight, c.budget)
		if c.used+weight <= c.budget || c.reading == 0 {
			entry.weight = reserved
			c.used += reserved
			c.reading++
			c.mu.Unlock()
			return nil
		}
		c.mu.Unlock()
		var waitStart time.Time
		if c.metrics != nil {
			waitStart = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.wake:
		}
		if c.metrics != nil {
			c.metrics.budgetNS.Add(time.Since(waitStart).Nanoseconds())
		}
	}
}

func (c *Coordinator) Stream(ctx context.Context, path, consumer string) (Stream, bool, error) {
	c.mu.RLock()
	entry := c.entries[filepath.Clean(path)]
	active := c.active[consumer]
	planning := c.planning
	sealed := c.sealed[consumer]
	planned := entry != nil && entry.planningComplete[consumer]
	skipped := entry != nil && entry.skipped[consumer]
	planErr := error(nil)
	var start int64
	if entry != nil {
		start = entry.planned[consumer].Start
		planErr = entry.planErr
	}
	c.mu.RUnlock()
	if planErr != nil {
		return Stream{}, false, planErr
	}
	if planning && (!sealed || !planned || skipped) {
		return Stream{}, false, ErrPlanMismatch
	}
	if !planning {
		c.Start(ctx)
	}
	if entry == nil || !active || !entry.source.Stable {
		return Stream{}, false, nil
	}
	return Stream{Start: start, Source: entry.source, Batches: entry.channels[consumer], entry: entry}, true, nil
}

// SkippedSource reports whether consumer's sealed plan skipped path. A
// source-local planning failure is returned instead; an absent, unsealed or
// non-planning coordinator never proves a skip.
func (c *Coordinator) SkippedSource(path, consumer string) (bool, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.entries[filepath.Clean(path)]
	if entry == nil || !c.planning || !c.sealed[consumer] {
		return false, nil
	}
	if IsSourceReadError(entry.planErr) {
		return false, entry.planErr
	}
	return entry.planErr == nil && entry.skipped[consumer], nil
}

func (c *Coordinator) Skip(path, consumer string) {
	c.skip(path, consumer, false)
}

func (c *Coordinator) Discard(path, consumer string) {
	c.skip(path, consumer, true)
}

func (c *Coordinator) skip(path, consumer string, failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[filepath.Clean(path)]
	if entry == nil || entry.skipped[consumer] {
		return
	}
	if !failed && c.planning && entry.planningComplete[consumer] && !entry.skipped[consumer] {
		if entry.planErr == nil {
			entry.planErr = ErrPlanMismatch
		}
		return
	}
	entry.skipped[consumer] = true
	if c.planning {
		entry.planningComplete[consumer] = true
	}
	close(entry.skipCh[consumer])
	if !entry.allSkippedClosed && entry.skipped[ConsumerUsage] && entry.skipped[ConsumerSession] {
		entry.allSkippedClosed = true
		close(entry.allSkipped)
	}
}

func (c *Coordinator) Snapshot(ctx context.Context, path, consumer string) (Snapshot, bool, error) {
	stream, shared, err := c.Stream(ctx, path, consumer)
	if err != nil || !shared {
		return Snapshot{}, shared, err
	}
	records := make([]Record, 0)
	for batch := range stream.Batches {
		records = append(records, batch.Records...)
	}
	tail, err := stream.Wait(ctx)
	return Snapshot{Source: stream.Source, Records: records, Tail: tail}, true, err
}

type Snapshot struct {
	Source  Source
	Records []Record
	Tail    []byte
}

func (c *Coordinator) read(ctx context.Context, source Source, readRange ReadRange) ([]byte, error) {
	file, err := c.open(source.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if readRange.Start < 0 || readRange.End < readRange.Start || readRange.End > source.Size {
		return nil, ErrPlanMismatch
	}
	readerAt, ok := file.(io.ReaderAt)
	if !ok {
		return nil, ErrPlanMismatch
	}
	captured := sha256.New()
	input := io.Reader(io.TeeReader(io.NewSectionReader(readerAt, readRange.Start, readRange.End-readRange.Start), captured))
	if c.metrics != nil {
		start := time.Now()
		active := c.metrics.active.Add(1)
		for peak := c.metrics.peak.Load(); active > peak && !c.metrics.peak.CompareAndSwap(peak, active); peak = c.metrics.peak.Load() {
		}
		defer func() { c.metrics.sourceNS.Add(time.Since(start).Nanoseconds()); c.metrics.active.Add(-1) }()
		input = c.metrics.MeasureRead(input, ReadPlain)
	}
	if readset.Enabled {
		input = c.traceInput(input, source.Path, readRange)
	}
	// Large transcripts otherwise issue tens of thousands of small reads.
	// Bound each active reader to 1 MiB; small files use only their own size.
	reader := bufio.NewReaderSize(input, int(min(int64(1<<20), max(int64(4096), readRange.End-readRange.Start))))
	c.mu.RLock()
	allSkipped := c.entries[filepath.Clean(source.Path)].allSkipped
	c.mu.RUnlock()
	var tail []byte
	offset := readRange.Start
	var sequence uint64
	batch := Batch{Records: make([]Record, 0, 256)}
	batchBytes := 0
	flush := func() error {
		if len(batch.Records) == 0 {
			return nil
		}
		if err := c.publish(ctx, batch, source.Path); err != nil {
			return err
		}
		batch = Batch{Records: make([]Record, 0, 256)}
		batchBytes = 0
		return nil
	}
	var decoder *orderedDecoder
	var pending *pendingBatch
	if readRange.End-readRange.Start >= parallelDecodeMinBytes {
		decoder = c.newOrderedDecoder(ctx, source.Path)
		defer decoder.close()
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select {
		case <-allSkipped:
			return nil, nil
		default:
		}
		line, readErr := readRecordLine(reader)
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				tail = append([]byte(nil), line...)
			} else if decoder != nil {
				// Same batch boundaries as below; lines are copied because
				// decoding outlives the reader's buffer.
				sequence++
				if pending == nil {
					pending = &pendingBatch{first: sequence, lines: make([][]byte, 0, 256), offsets: make([]int64, 0, 256)}
				}
				pending.lines = append(pending.lines, append([]byte(nil), line...))
				pending.offsets = append(pending.offsets, offset)
				pending.bytes += len(line)
				offset += int64(len(line))
				if len(pending.lines) >= 256 || pending.bytes >= 1<<20 {
					if err := decoder.submit(pending); err != nil {
						return nil, err
					}
					pending = nil
				}
			} else {
				sequence++
				end := offset + int64(len(line))
				var value map[string]any
				var decodeStart time.Time
				if c.metrics != nil {
					decodeStart = time.Now()
				}
				decodeErr := json.Unmarshal(line[:len(line)-1], &value)
				if c.metrics != nil {
					c.metrics.decodeNS.Add(time.Since(decodeStart).Nanoseconds())
					c.metrics.records.Add(1)
				}
				batch.Records = append(batch.Records, Record{Offset: offset, End: end, Sequence: sequence, Kind: classify(value), Value: value, Malformed: decodeErr != nil})
				batchBytes += len(line)
				if len(batch.Records) >= 256 || batchBytes >= 1<<20 {
					if err := flush(); err != nil {
						return nil, err
					}
				}
				offset = end
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	if decoder != nil {
		if pending != nil {
			if err := decoder.submit(pending); err != nil {
				return nil, err
			}
		}
		if err := decoder.drain(); err != nil {
			return nil, err
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	latest, err := file.Stat()
	if err != nil {
		return nil, err
	}
	identity, _, stable := fileGeneration(latest)
	unchanged := latest.Size() == source.Size && SameGeneration(source, latest)
	appendOnlyGrowth := latest.Size() > source.Size && source.Stable && stable && identity == source.Identity && latest.Size() >= readRange.End
	if !unchanged && !appendOnlyGrowth {
		return nil, ErrSourceChanged
	}
	// An unchanged generation already proves the bytes just read; only growth
	// with a new change time needs the captured range hashed a second time.
	if !unchanged {
		observed := sha256.New()
		if _, err = io.Copy(observed, readset.Reader(io.NewSectionReader(readerAt, readRange.Start, readRange.End-readRange.Start), c.growthDomain(source.Path), source.Path, "prefix_verify", "shared_growth")); err != nil || !bytes.Equal(observed.Sum(nil), captured.Sum(nil)) {
			return nil, ErrSourceChanged
		}
	}
	for consumer, planned := range c.entries[filepath.Clean(source.Path)].planned {
		if planned.AnchorHash == "" {
			continue
		}
		anchor := make([]byte, planned.Start-planned.AnchorStart)
		if _, err = io.ReadFull(readset.Reader(io.NewSectionReader(readerAt, planned.AnchorStart, int64(len(anchor))), consumer, source.Path, "prefix_verify", "commit_anchor"), anchor); err != nil {
			return nil, ErrSourceChanged
		}
		digest := sha256.Sum256(anchor)
		if hex.EncodeToString(digest[:]) != planned.AnchorHash {
			return nil, ErrSourceChanged
		}
	}
	c.mu.Lock()
	entry := c.entries[filepath.Clean(source.Path)]
	entry.capturedStart = readRange.Start
	entry.capturedEnd = readRange.End
	copy(entry.capturedDigest[:], captured.Sum(nil))
	entry.capturedReady = true
	c.mu.Unlock()
	return tail, nil
}

func (c *Coordinator) publish(ctx context.Context, batch Batch, path string) error {
	c.mu.RLock()
	entry := c.entries[filepath.Clean(path)]
	active := make(map[string]bool, len(c.active))
	for consumer := range c.active {
		active[consumer] = true
	}
	doneChannels := c.doneCh
	c.mu.RUnlock()
	for _, consumer := range []string{ConsumerUsage, ConsumerSession} {
		if !active[consumer] {
			continue
		}
		var sendStart time.Time
		if c.metrics != nil {
			sendStart = time.Now()
		}
		select {
		case entry.channels[consumer] <- batch:
		case <-entry.skipCh[consumer]:
		case <-doneChannels[consumer]:
		case <-ctx.Done():
			return ctx.Err()
		}
		if c.metrics != nil {
			elapsed := time.Since(sendStart).Nanoseconds()
			if consumer == ConsumerUsage {
				c.metrics.usageNS.Add(elapsed)
			} else {
				c.metrics.sessionNS.Add(elapsed)
			}
		}
	}
	return nil
}

func (c *Coordinator) finish(path string, tail []byte, err error) {
	c.mu.Lock()
	entry := c.entries[filepath.Clean(path)]
	if entry != nil {
		select {
		case <-entry.finished:
			entry = nil
		default:
			entry.tail, entry.err = tail, err
			for _, channel := range entry.channels {
				close(channel)
			}
			close(entry.finished)
			if entry.weight > 0 {
				c.used -= entry.weight
				entry.weight = 0
				c.reading--
			}
			c.broadcastLocked()
		}
	}
	c.mu.Unlock()
	if entry == nil {
		return
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Coordinator) finishRemaining(start int, err error) {
	for _, source := range c.sources[start:] {
		c.finish(source.Path, nil, err)
	}
}

func (c *Coordinator) ConsumerDone(consumer string) {
	c.mu.Lock()
	if c.active[consumer] {
		delete(c.active, consumer)
		close(c.doneCh[consumer])
	}
	last := len(c.active) == 0
	cancel := c.cancel
	c.mu.Unlock()
	if last && cancel != nil {
		cancel()
	}
}

func classify(value map[string]any) EventKind {
	if value == nil {
		return EventOther
	}
	typeName, _ := value["type"].(string)
	switch typeName {
	case "session_meta", "turn_context":
		return EventContext
	case "visible_user_prompt", "visible_assistant_final", "user", "assistant":
		return EventDocument
	case "event_msg":
		return EventUsage
	case "response_item":
		return EventTool
	default:
		return EventOther
	}
}

func SameGeneration(source Source, info os.FileInfo) bool {
	identity, changedAt, stable := fileGeneration(info)
	if source.Compressed() {
		identity = compressedIdentity + identity
	}
	return source.Stable && stable && identity == source.Identity && info.Size() == source.Size && info.ModTime().UnixNano() == source.ModifiedAt && changedAt == source.ChangedAt
}

func Validate(source Source) error {
	if source.Native != nil {
		return source.Native.validate()
	}
	info, err := os.Stat(source.PhysicalPath())
	if err != nil {
		return err
	}
	if !SameGeneration(source, info) {
		return ErrSourceChanged
	}
	if source.Compressed() {
		// The uncompressed file wins while both representations exist.
		if name, _, err := statSource(sourceNames(source.Client, source.Path), os.Stat); err != nil || name != source.PhysicalPath() {
			return ErrSourceChanged
		}
	}
	return nil
}

// ValidateCapturedRange permits same-identity growth after discovery while
// requiring the complete captured byte interval to remain present.
func ValidateCapturedRange(source Source, end int64) error {
	info, err := os.Stat(source.Path)
	if err != nil {
		return err
	}
	identity, _, stable := fileGeneration(info)
	if !source.Stable || !stable || identity != source.Identity || end < 0 || end > source.Size || info.Size() < end {
		return ErrSourceChanged
	}
	return nil
}

func fileGeneration(info os.FileInfo) (string, int64, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.Name(), 0, false
	}
	// The device number is the one recorded for the state root's volume,
	// which stays the same when the volume reports another after a restart.
	// It is printed signed, as the platform's own type printed it before.
	return fmt.Sprintf("%d:%d", int64(platform.SourceDevice(uint64(stat.Dev))), stat.Ino), statChangeTime(stat), true
}

func (c *Coordinator) Close() {
	if c.cancel != nil {
		c.cancel()
		<-c.done
	}
}

// SourcesFor filters an explicit capture. Even a nil capture means no
// sources here, never permission to perform a second discovery.
func (r *Registry) SourcesFor(domain Domain, sources []Source) []Source {
	out := make([]Source, 0, len(sources))
	for _, s := range sources {
		if format, ok := r.Format(s.Format); !ok || format.Serves(domain) {
			out = append(out, s)
		}
	}
	return out
}

// UsageReplayGroup binds one full archive read to every affected session.
// The writer must revalidate all generations before clearing any of them.
// Members includes logical dependencies absent from the last-session-only
// checkpoint. An empty or incomplete closure cannot certify completion.
type UsageReplayGroup struct {
	Key      sourceid.Key
	Sessions []UsageReplayMember
}

type UsageReplayMember struct {
	Capture UsageReplayCapture
	Members []sourceid.Key
}

const usageReplayMembersPrefix = "scan.replay-members."
const sessionReplayMembersPrefix = "agentdeck:replay-members:v1:"

// The core settings row is keyed by the pending row's unique generation.
// The session index has no settings table, so its members travel with the
// owning row's evidence. Both domains keep completed_sources as []string.
type sessionReplayEvidence struct {
	Digest  string
	Members []sourceid.Key
}

func readSessionReplayEvidence(value string) (sessionReplayEvidence, error) {
	if data, ok := strings.CutPrefix(value, sessionReplayMembersPrefix); ok {
		var evidence sessionReplayEvidence
		err := json.Unmarshal([]byte(data), &evidence)
		return evidence, err
	}
	return sessionReplayEvidence{Digest: value}, nil
}

func usageReplayMembersKey(generation uint64) string {
	return fmt.Sprintf("%s%d", usageReplayMembersPrefix, generation)
}

func readReplayMembers(ctx context.Context, tx *sql.Tx, deps DependencySet, generation uint64) ([]sourceid.Key, error) {
	switch deps.Domain {
	case DomainUsage:
		var data string
		err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", usageReplayMembersKey(generation)).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var members []sourceid.Key
		err = json.Unmarshal([]byte(data), &members)
		return members, err
	case DomainSession:
		var data string
		err := tx.QueryRowContext(ctx, `SELECT evidence_digest FROM session_replay_pending
  WHERE generation=? AND client=? AND target_kind='session' AND target_key=?`, generation, deps.Client, deps.Session).Scan(&data)
		if err != nil {
			return nil, err
		}
		evidence, err := readSessionReplayEvidence(data)
		return evidence.Members, err
	default:
		return nil, ErrReplayDomainUnsupported
	}
}

func unionReplayMembers(deps *DependencySet, members []sourceid.Key) error {
	for _, key := range members {
		if key.Stored == "" || key.Client != deps.Client {
			return errors.New("invalid explicit replay member")
		}
	}
	deps.Members = slices.Concat(deps.Members, members)
	slices.SortFunc(deps.Members, func(a, b sourceid.Key) int { return strings.Compare(a.Stored, b.Stored) })
	deps.Members = slices.CompactFunc(deps.Members, func(a, b sourceid.Key) bool { return a.Stored == b.Stored })
	return nil
}

// BindReplayMembers records the complete expected set on a pending session
// generation. Rebinding that generation preserves previously bound members.
func BindReplayMembers(ctx context.Context, tx *sql.Tx, deps DependencySet, generation uint64) error {
	target, ok := replayStoreFor(deps.Domain)
	if !ok {
		return ErrReplayDomainUnsupported
	}
	var evidenceDigest string
	if err := tx.QueryRowContext(ctx, `SELECT evidence_digest FROM `+target.table+`
 WHERE generation=? AND client=? AND target_kind='session' AND target_key=?`, generation, deps.Client, deps.Session).Scan(&evidenceDigest); err != nil {
		return err
	}
	prior, err := readReplayMembers(ctx, tx, deps, generation)
	if err != nil {
		return err
	}
	if err = unionReplayMembers(&deps, prior); err != nil {
		return err
	}
	if slices.Equal(prior, deps.Members) {
		return nil
	}
	if deps.Domain == DomainUsage {
		encoded, err := json.Marshal(deps.Members)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
  ON CONFLICT(key) DO UPDATE SET value=excluded.value`, usageReplayMembersKey(generation), string(encoded))
		return err
	}
	evidence, err := readSessionReplayEvidence(evidenceDigest)
	if err != nil {
		return err
	}
	evidence.Members = deps.Members
	encoded, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE session_replay_pending SET evidence_digest=? WHERE generation=?", sessionReplayMembersPrefix+string(encoded), generation)
	return err
}

// ReplayCompletionDependencies returns the authoritative closure for a
// captured session generation in the writer's transaction. It unions
// committed rows, the writer's explicit members and any durably bound
// members. Complete=false, an empty set or an error forbids deleting the
// session row. The caller must separately compare capture and completion.
func (r *Registry) ReplayCompletionDependencies(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture ReplayCapture, domain Domain, members []sourceid.Key) (DependencySet, error) {
	target, ok := replayStoreFor(domain)
	if !ok {
		return DependencySet{}, ErrReplayDomainUnsupported
	}
	var current bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+target.table+`
  WHERE generation=? AND client=? AND target_kind='session' AND target_key=?)`, capture.SessionGeneration, key.Client, capture.Session).Scan(&current); err != nil {
		return DependencySet{}, err
	}
	if !current {
		return DependencySet{}, nil
	}
	rows, err := target.rows(ctx, tx, capture.Session)
	if err != nil {
		return DependencySet{}, err
	}
	deps := r.Dependencies(key.Client, capture.Session, domain, rows)
	prior, err := readReplayMembers(ctx, tx, deps, capture.SessionGeneration)
	if err != nil {
		return DependencySet{}, err
	}
	err = unionReplayMembers(&deps, slices.Concat(prior, members))
	return deps, err
}

func clearUsageReplayMembers(ctx context.Context, tx *sql.Tx, generation uint64) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", usageReplayMembersKey(generation))
	return err
}

// An unambiguous explicit assignment lets a new file capture its session
// before its first checkpoint. The writer still verifies the parsed session.
func bindFirstUsageSession(ctx context.Context, q replayQueryer, key sourceid.Key, capture *ReplayCapture) error {
	return q.QueryRowContext(ctx, `SELECT CASE WHEN count(*)=1 THEN max(p.target_key) ELSE '' END,
 CASE WHEN count(*)=1 THEN max(p.generation) ELSE 0 END FROM usage_replay_pending p
 JOIN settings s ON s.key=?||p.generation
 WHERE p.client=? AND p.target_kind='session'
 AND EXISTS(SELECT 1 FROM json_each(s.value) m WHERE json_extract(m.value,'$.Stored')=?)
 AND NOT EXISTS(SELECT 1 FROM json_each(p.completed_sources) WHERE value=?)`, usageReplayMembersPrefix, key.Client, key.Stored, key.Stored).Scan(&capture.Session, &capture.SessionGeneration)
}

// PendingReplaySets returns explicit memberships independently of checkpoint
// rows. The caller captures each member's current pending generations.
func PendingReplaySets(ctx context.Context, db *sql.DB, domain Domain) ([]DependencySet, error) {
	var query, arg string
	switch domain {
	case DomainUsage:
		query = `SELECT p.client,p.target_key,s.value FROM usage_replay_pending p
   JOIN settings s ON s.key=?||p.generation WHERE p.target_kind='session' ORDER BY p.client,p.target_key`
		arg = usageReplayMembersPrefix
	case DomainSession:
		query = `SELECT client,target_key,evidence_digest FROM session_replay_pending
   WHERE target_kind='session' AND evidence_digest GLOB ? ORDER BY client,target_key`
		arg = sessionReplayMembersPrefix + "*"
	default:
		return nil, ErrReplayDomainUnsupported
	}
	rows, err := db.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sets []DependencySet
	for rows.Next() {
		deps := DependencySet{Domain: domain, Complete: true}
		var data string
		if err := rows.Scan(&deps.Client, &deps.Session, &data); err != nil {
			return nil, err
		}
		var members []sourceid.Key
		if domain == DomainUsage {
			if err := json.Unmarshal([]byte(data), &members); err != nil {
				return nil, err
			}
		} else {
			evidence, err := readSessionReplayEvidence(data)
			if err != nil {
				return nil, err
			}
			members = evidence.Members
		}
		if err := unionReplayMembers(&deps, members); err != nil {
			return nil, err
		}
		sets = append(sets, deps)
	}
	return sets, rows.Err()
}
