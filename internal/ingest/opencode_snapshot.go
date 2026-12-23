package ingest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

const (
	FormatOpenCodeSQLite = "opencode-sqlite/v1"
	OpenCodeDatabaseSlot = "local-db"

	openCodeRevision     = 1
	openCodeViewTimeout  = 15 * time.Second
	openCodeMaxRows      = 200_000
	openCodeMaxProof     = 4 << 20
	openCodeMaxProjected = 64 << 20
	openCodeMaxWALFrames = 250_000
)

var (
	ErrOpenCodeMissing           = errors.New("OpenCode database not found")
	ErrOpenCodeUnavailable       = errors.New("OpenCode database unavailable")
	ErrOpenCodeUnsupportedSchema = errors.New("opencode_unsupported_schema")
	ErrOpenCodeUnprovenLineage   = errors.New("OpenCode database lineage unproven")
	ErrOpenCodeRegistration      = errors.New("OpenCode registration is incomplete or conflicting")
)

// RegisterOpenCodeFormat extends a caller's immutable registry. The shared
// default registry and the transcript discovery entry point are independent.
func RegisterOpenCodeFormat(registry *Registry) (*Registry, error) {
	if registry == nil {
		return nil, ErrPlanMismatch
	}
	format := Format{
		ID: FormatOpenCodeSQLite, Client: sourceid.OpenCode, Kind: sourceid.DBSession,
		Domains: []Domain{DomainUsage}, FullOnChange: true,
		Revisions: map[Domain]Revision{DomainUsage: {Current: openCodeRevision, CompatibleSince: openCodeRevision}},
		Category:  func(sourceid.Key) string { return "opencode_db" },
		Display:   func(string, sourceid.Key) string { return ".local/share/opencode/opencode.db" },
	}
	return NewRegistry(append(registry.Formats(), format)...)
}

// DiscoverOpenCode looks for the single standard slot beneath the supplied
// HOME. It does not open SQLite or consult the process environment.
func DiscoverOpenCode(home string, registry *Registry) (*OpenCodeAdapter, Container, bool, error) {
	slot := Container{Client: sourceid.OpenCode, Slot: OpenCodeDatabaseSlot}
	if registry == nil {
		return nil, slot, false, ErrPlanMismatch
	}
	format, ok := registry.Resolve(slot.Client, FormatOpenCodeSQLite)
	if !ok || format.Kind != sourceid.DBSession || !format.Serves(DomainUsage) || format.Serves(DomainSession) ||
		format.Revisions[DomainUsage].Current != openCodeRevision || !filepath.IsAbs(home) {
		return nil, slot, false, ErrOpenCodeUnavailable
	}
	adapter := &OpenCodeAdapter{path: filepath.Join(home, ".local", "share", "opencode", "opencode.db")}
	info, err := os.Stat(adapter.path)
	if Absent(err) {
		// Keep the slot handle so a caller with history can distinguish an
		// unavailable source from a never-discovered one at capture time.
		return adapter, slot, false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, slot, false, ErrOpenCodeUnavailable
	}
	return adapter, slot, true, nil
}

// OpenCodeObjectProof is the file identity, independent of the slot's path.
type OpenCodeObjectProof struct {
	Volume, Object uint64
	BirthSeconds   int64
	BirthNanos     int64
}

// OpenCodeLineageHistory carries accepted evidence, including detached facts.
// ExecutionAnchors must come from independently confirmed executions only.
type OpenCodeLineageHistory struct {
	Lineage          string
	Objects          []OpenCodeObjectProof
	LatestDigest     string
	AcceptedDigests  []string
	ExecutionAnchors []string
	SessionAnchors   []string
}

// OpenCodeHistory is the slot's full history, not just its current lineage.
// Complete must be set even for an authoritative no-history baseline.
type OpenCodeHistory struct {
	Complete, PendingRecovery, Conflict bool
	EmptyObservation                    *OpenCodeObjectProof
	Lineages                            []OpenCodeLineageHistory
}

// OpenCodeRegistration encodes the typed history into T1's opaque proof.
// The caller still owns the conditional commit and registration version.
func OpenCodeRegistration(version uint64, active string, history OpenCodeHistory) (CommittedRegistration, error) {
	data, err := json.Marshal(history)
	if err != nil || len(data) > openCodeMaxProof {
		return CommittedRegistration{}, ErrOpenCodeRegistration
	}
	registration := CommittedRegistration{Version: version, Lineage: active, Proof: data}
	_, err = openCodeHistory(registration)
	return registration, err
}

func openCodeHistory(reg CommittedRegistration) (OpenCodeHistory, error) {
	var history OpenCodeHistory
	if len(reg.Proof) > openCodeMaxProof || json.Unmarshal(reg.Proof, &history) != nil ||
		!history.Complete || history.PendingRecovery || history.Conflict {
		return history, ErrOpenCodeRegistration
	}
	if (len(history.Lineages) != 0 || history.EmptyObservation != nil) && reg.Version == 0 ||
		history.EmptyObservation != nil && (len(history.Lineages) != 0 || !history.EmptyObservation.valid()) {
		return history, ErrOpenCodeRegistration
	}
	seen := make(map[string]bool, len(history.Lineages))
	for _, item := range history.Lineages {
		if !openCodeHex(item.Lineage, 16) || seen[item.Lineage] || len(item.Objects) == 0 ||
			!openCodeHex(item.LatestDigest, sha256.Size) {
			return history, ErrOpenCodeRegistration
		}
		seen[item.Lineage] = true
		for _, object := range item.Objects {
			if !object.valid() {
				return history, ErrOpenCodeRegistration
			}
		}
		for _, group := range [][]string{item.AcceptedDigests, item.ExecutionAnchors, item.SessionAnchors} {
			for _, digest := range group {
				if !openCodeHex(digest, sha256.Size) {
					return history, ErrOpenCodeRegistration
				}
			}
		}
	}
	if reg.Lineage == "" && len(seen) != 0 || reg.Lineage != "" && !seen[reg.Lineage] {
		return history, ErrOpenCodeRegistration
	}
	return history, nil
}

func (p OpenCodeObjectProof) valid() bool {
	return p.Object != 0 && p.BirthSeconds > 0 && p.BirthNanos >= 0 && p.BirthNanos < 1e9
}

// The first supported source is macOS. Read the Darwin birth time without
// referencing OS-specific Stat_t fields in this package's portable build.
// On a filesystem/host without birth time, do not mint a weaker object proof.
func openCodeObject(info os.FileInfo) (OpenCodeObjectProof, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return OpenCodeObjectProof{}, ErrOpenCodeUnavailable
	}
	proof := OpenCodeObjectProof{Volume: platform.SourceDevice(uint64(stat.Dev)), Object: uint64(stat.Ino)}
	value := reflect.ValueOf(stat).Elem().FieldByName("Birthtimespec")
	if value.IsValid() {
		birth := value.Interface().(syscall.Timespec)
		proof.BirthSeconds, proof.BirthNanos = int64(birth.Sec), int64(birth.Nsec)
	}
	if !proof.valid() {
		return OpenCodeObjectProof{}, ErrOpenCodeUnavailable
	}
	return proof, nil
}

func openCodeHex(value string, size int) bool {
	if len(value) != size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// OpenCodeCaptureProof distinguishes a historical restoration from evidence
// that can authorize changes to existing facts. Candidates are not accepted
// execution anchors until the record layer proves them and the caller commits.
type OpenCodeCaptureProof struct {
	Method                              string
	Historical                          bool
	PreviousDigest                      string
	PreviousWALEnd, CapturedWALEnd      string
	SessionAnchors, ExecutionCandidates []string
}

type OpenCodeAdapter struct {
	path     string
	previous *OpenCodeContinuity
}

var _ DatabaseAdapter = (*OpenCodeAdapter)(nil)

// OpenCodeContinuity owns a still-open read view used to prove a subsequent
// capture. It is ephemeral, time-limited, and must never be persisted.
type OpenCodeContinuity struct {
	view    *openCodeView
	capture ContainerCapture
	fresh   bool
}

func (p *OpenCodeContinuity) Close() error { return p.view.Close() }

// OpenCodeContinuation obtains a live witness from a prior capture. Its
// lifetime is shared with that snapshot.
func OpenCodeContinuation(snapshot LogicalSnapshot) *OpenCodeContinuity {
	if s, ok := snapshot.(*openCodeSnapshot); ok {
		return &OpenCodeContinuity{view: s.view, capture: s.capture}
	}
	return nil
}

func (a *OpenCodeAdapter) WithContinuity(previous *OpenCodeContinuity) *OpenCodeAdapter {
	return &OpenCodeAdapter{path: a.path, previous: previous}
}

// ObserveNewDatabase observes an empty initialized WAL database without
// issuing a registration or manifest. This can witness a replacement's
// creation even when a historical lineage prevents ObservedEmpty.
func (a *OpenCodeAdapter) ObserveNewDatabase(ctx context.Context) (*OpenCodeContinuity, error) {
	view, err := a.open(ctx)
	if err != nil {
		return nil, err
	}
	if !view.exactWAL || len(view.projection.projects) != 0 || len(view.projection.sessions) != 0 ||
		len(view.projection.messages) != 0 || view.wal.frames == 0 || view.info.Size() != view.wal.pageSize {
		view.Close()
		return nil, ErrOpenCodeUnprovenLineage
	}
	if err := view.proveEmptyCreation(ctx); err != nil {
		view.Close()
		return nil, err
	}
	return &OpenCodeContinuity{view: view, fresh: true}, nil
}

func (a *OpenCodeAdapter) Capture(ctx context.Context, slot Container, registration CommittedRegistration) (LogicalSnapshot, ContainerCapture, error) {
	if err := ctx.Err(); err != nil {
		return nil, ContainerCapture{}, err
	}
	if slot != (Container{Client: sourceid.OpenCode, Slot: OpenCodeDatabaseSlot}) {
		return nil, ContainerCapture{}, ErrPlanMismatch
	}
	history, err := openCodeHistory(registration)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	view, err := a.open(ctx)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	keep := false
	defer func() {
		if !keep {
			view.Close()
		}
	}()
	lineage, state, proof, err := a.prove(view, history)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	if err := view.validate(ctx); err != nil {
		return nil, ContainerCapture{}, err
	}
	objectProof, _ := json.Marshal(view.object)
	adapterProof, err := json.Marshal(proof)
	if err != nil || len(adapterProof) > openCodeMaxProof {
		return nil, ContainerCapture{}, ErrOpenCodeUnavailable
	}
	generation := openCodeDigest(openCodeNonce(), view.projection.digest)
	capture := ContainerCapture{
		Client: slot.Client, ContainerKey: slot.Slot, FormatID: FormatOpenCodeSQLite, FormatRevision: openCodeRevision,
		Generation: generation, ProjectionDigest: view.projection.digest, State: state, Lineage: lineage,
		RegistrationVersion: registration.Version, ObjectProof: objectProof, AdapterProof: adapterProof,
	}
	snapshot, err := newOpenCodeSnapshot(view, capture)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	keep = true
	return snapshot, cloneOpenCodeCapture(capture), nil
}

func (a *OpenCodeAdapter) prove(view *openCodeView, history OpenCodeHistory) (string, LineageState, OpenCodeCaptureProof, error) {
	p := view.projection
	proof := OpenCodeCaptureProof{SessionAnchors: p.sessionAnchors, ExecutionCandidates: p.executionAnchors}
	if len(history.Lineages) == 0 {
		if len(p.sessions) == 0 {
			proof.Method = "empty"
			return "", ObservedEmpty, proof, nil
		}
		proof.Method = "first"
		if history.EmptyObservation != nil && *history.EmptyObservation == view.object {
			proof.Method = "first-after-empty"
		}
		return openCodeNonce(), FirstAdmission, proof, nil
	}

	// Track contradictions across ALL known lineages before accepting a
	// match. An object association alone is not continuity evidence.
	var matched *OpenCodeLineageHistory
	contested := false
	sessionOverlap := false
	continuous := a.continues(view)
	for i := range history.Lineages {
		h := &history.Lineages[i]
		objectMatch := slices.Contains(h.Objects, view.object)
		digestMatch := p.digest == h.LatestDigest || slices.Contains(h.AcceptedDigests, p.digest)
		executionMatch := openCodeOverlap(h.ExecutionAnchors, p.executionSet)
		sameSession := openCodeOverlap(h.SessionAnchors, p.sessionSet)
		sessionOverlap = sessionOverlap || sameSession
		sessionMatch := len(history.Lineages) == 1 && len(h.ExecutionAnchors) == 0 && sameSession
		witness := objectMatch && continuous && !a.previous.fresh &&
			a.previous.capture.Lineage == h.Lineage && a.previous.capture.ProjectionDigest == h.LatestDigest
		matches := executionMatch && (objectMatch || digestMatch) || objectMatch && sessionMatch || witness
		switch {
		case matches && matched != nil:
			return "", 0, proof, ErrOpenCodeUnprovenLineage
		case matches:
			matched = h
			switch {
			case digestMatch && p.digest != h.LatestDigest:
				proof.Method, proof.Historical = "historical", true
			case !objectMatch:
				proof.Method = "restored"
			case witness:
				proof.Method = "wal"
			case executionMatch:
				proof.Method = "execution-anchor"
			default:
				proof.Method = "unsettled-session-anchor"
			}
		case objectMatch || executionMatch || digestMatch && len(p.sessions) != 0:
			contested = true
		}
	}
	if matched != nil && !contested {
		proof.PreviousDigest = matched.LatestDigest
		if proof.Method == "wal" {
			proof.PreviousWALEnd, proof.CapturedWALEnd = a.previous.view.wal.digest, view.wal.digest
		}
		return matched.Lineage, KnownLineage, proof, nil
	}
	if matched == nil && !contested && !sessionOverlap && p.independent && len(p.executionAnchors) != 0 &&
		continuous && a.previous.fresh {
		proof.Method = "independent-wal"
		proof.PreviousDigest = a.previous.view.projection.digest
		proof.PreviousWALEnd, proof.CapturedWALEnd = a.previous.view.wal.digest, view.wal.digest
		return openCodeNonce(), FirstAdmission, proof, nil
	}
	return "", 0, proof, ErrOpenCodeUnprovenLineage
}

func (a *OpenCodeAdapter) continues(view *openCodeView) bool {
	prior := a.previous
	if prior == nil || prior.view.object != view.object ||
		!prior.view.exactWAL || !view.exactWAL ||
		prior.view.wal.frames == 0 || view.wal.frames < prior.view.wal.frames ||
		prior.fresh && view.wal.frames == prior.view.wal.frames {
		return false
	}
	return view.wal.identity == prior.view.wal.identity && view.priorWALDigest == prior.view.wal.digest &&
		prior.view.validate(view.ctx) == nil
}

func openCodeOverlap(anchors []string, current map[string]bool) bool {
	for _, anchor := range anchors {
		if current[anchor] {
			return true
		}
	}
	return false
}

func openCodeNonce() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

type openCodeView struct {
	path, resolved string
	db             *sql.DB
	conn           *sql.Conn
	tx             *sql.Tx
	ctx            context.Context
	cancel         context.CancelFunc
	closeOnce      sync.Once
	closeErr       error
	info           os.FileInfo
	object         OpenCodeObjectProof
	directory      os.FileInfo
	sidecars       [2]os.FileInfo // -wal and -shm of an active database
	quiet          bool
	beforeRead     func() // test seam: after the last check, before SQLite reads
	beforePin      func() // test seam: after the index sample, before the pin
	index          openCodeIndex
	unattended     bool // pinned with sidecars left behind, but no writer
	wal            openCodeWAL
	priorWALDigest string
	exactWAL       bool
	projection     openCodeProjection
}

func (a *OpenCodeAdapter) open(ctx context.Context) (*openCodeView, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(a.path)
	if Absent(err) {
		return nil, ErrOpenCodeMissing
	}
	if err != nil {
		return nil, ErrOpenCodeUnavailable
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, ErrSourceChanged
	}
	object, err := openCodeObject(info)
	if err != nil {
		return nil, err
	}
	view := &openCodeView{path: a.path, resolved: resolved, object: object, info: info}
	view.ctx, view.cancel = context.WithTimeout(ctx, openCodeViewTimeout)
	ok := false
	defer func() {
		if !ok {
			view.Close()
		}
	}()
	if err := view.chooseReadMode(); err != nil {
		return nil, err
	}
	if err := view.openAndPin(a.previous); err != nil {
		if view.ctx.Err() != nil {
			return nil, view.ctx.Err()
		}
		return nil, err
	}
	ok = true
	context.AfterFunc(view.ctx, func() { view.Close() })
	return view, nil
}

func (v *openCodeView) chooseReadMode() error {
	parent := filepath.Dir(v.resolved)
	var err error
	v.directory, err = os.Stat(parent)
	if err != nil {
		return ErrSourceChanged
	}
	for i, suffix := range openCodeSidecars {
		if v.sidecars[i], err = statOpenCodeWAL(v.resolved + suffix); err != nil {
			return err
		}
	}
	wal, shm := v.sidecars[0], v.sidecars[1]
	if (wal == nil) != (shm == nil) || v.noRollbackJournal() != nil {
		return ErrOpenCodeUnavailable
	}
	v.quiet = wal == nil
	if !v.quiet && shm.Size() < openCodeWALIndexRegion {
		return ErrOpenCodeUnavailable
	}
	return nil
}

func (v *openCodeView) openAndPin(previous *OpenCodeContinuity) error {
	if err := registerOpenCodeReadVFS(); err != nil {
		return err
	}
	params := url.Values{
		"vfs": {openCodeReadVFS}, "mode": {"ro"}, "readonly_shm": {"1"},
		"_pragma": {"query_only(1)", "trusted_schema(OFF)", "temp_store(MEMORY)", "busy_timeout(100)"},
	}
	if v.quiet {
		params.Set("immutable", "1")
	}
	dsn := (&url.URL{Scheme: "file", Path: v.resolved, RawQuery: params.Encode()}).String()
	var err error
	v.db, err = sql.Open("sqlite", dsn)
	if err != nil {
		return ErrOpenCodeUnavailable
	}
	v.db.SetMaxOpenConns(1)
	// Open SQLite between directory generation checks, so replacing the
	// slot and putting the original back during open cannot bind a
	// different file to the observed identity.
	v.conn, err = v.db.Conn(v.ctx)
	if err != nil {
		return ErrOpenCodeUnavailable
	}
	after, err := os.Stat(filepath.Dir(v.resolved))
	if err != nil || !openCodeSameGeneration(v.directory, after) || v.checkObject() != nil {
		return ErrSourceChanged
	}
	if v.quiet {
		if err := v.verifyQuiet(); err != nil {
			return err
		}
	} else if err := v.checkSidecars(); err != nil {
		return err
	}
	if v.beforeRead != nil {
		v.beforeRead()
	}
	var scan openCodeWALScan
	if !v.quiet {
		if scan, err = v.scanActive(); err != nil {
			return err
		}
	}
	if v.beforePin != nil {
		v.beforePin()
	}
	var mode string
	v.tx, err = v.conn.BeginTx(v.ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil || v.tx.QueryRowContext(v.ctx, "PRAGMA main.journal_mode").Scan(&mode) != nil {
		return ErrOpenCodeUnavailable
	}
	var schema int
	if err := v.tx.QueryRowContext(v.ctx, "PRAGMA main.schema_version").Scan(&schema); err != nil {
		return ErrOpenCodeUnavailable
	}
	if !v.quiet {
		if mode != "wal" {
			return ErrSourceChanged
		}
		if err := v.pinWAL(scan, previous); err != nil {
			return err
		}
	}
	if err := validateOpenCodeSchema(v.ctx, v.tx); err != nil {
		return err
	}
	v.projection, err = readOpenCodeProjection(v.ctx, v.tx)
	if err != nil {
		return err
	}
	if v.quiet {
		return v.verifyQuiet()
	}
	return v.checkSidecars()
}

// openCodeWALScan is what the WAL file held shortly before the view was
// pinned. known is false when a writer restarted the log during the scan.
type openCodeWALScan struct {
	wal   openCodeWAL
	known bool
}

// scanActive runs one read before the pinned transaction. From that read on,
// this connection holds SQLite's shared lock on the database file, so no
// writer can remove the sidecars. The index is sampled last, and before the
// pin: every commit it covers is in the view, and every commit missing from
// the view changes it.
func (v *openCodeView) scanActive() (openCodeWALScan, error) {
	var scan openCodeWALScan
	var schema int
	if err := v.conn.QueryRowContext(v.ctx, "PRAGMA main.schema_version").Scan(&schema); err != nil {
		return scan, ErrOpenCodeUnavailable
	}
	if err := v.checkSidecars(); err != nil {
		return scan, err
	}
	var err error
	scan.wal, _, err = readOpenCodeWAL(v.ctx, v.resolved+"-wal", 0, nil)
	if err != nil && !errors.Is(err, ErrSourceChanged) {
		return scan, err
	}
	scan.known = err == nil
	v.index, err = v.sampleIndex(v.ctx, v.conn)
	if err != nil || v.index.needsRecovery() {
		return scan, ErrOpenCodeUnavailable
	}
	return scan, nil
}

// pinWAL records where the pinned view ends, for lineage evidence only. If a
// writer crossed the pin, or a commit was in the file but not yet published,
// the view stays readable but cannot bridge lineage across captures.
func (v *openCodeView) pinWAL(scan openCodeWALScan, previous *OpenCodeContinuity) error {
	priorFrames := 0
	if previous != nil && previous.view.object == v.object {
		priorFrames = previous.view.wal.frames
	}
	pinned, prior, err := readOpenCodeWAL(v.ctx, v.resolved+"-wal", priorFrames, nil)
	if err != nil && !errors.Is(err, ErrSourceChanged) {
		return err
	}
	// Still unattended after the pin: the view was read from the main file
	// alone. A writer that came and crashed in between left a log to recover.
	index, err2 := v.sampleIndex(v.ctx, v.tx)
	if err2 != nil || index.needsRecovery() {
		return ErrOpenCodeUnavailable
	}
	v.unattended = !index.attached
	v.wal, v.priorWALDigest = scan.wal, prior
	v.exactWAL = scan.known && err == nil && scan.wal == pinned && v.index.endsAt(scan.wal)
	return nil
}

func openCodeSameGeneration(first, second os.FileInfo) bool {
	return SameGeneration(ObserveSource("", "", 0, first), second)
}

func (v *openCodeView) noRollbackJournal() error {
	if _, err := os.Lstat(v.resolved + "-journal"); !os.IsNotExist(err) {
		return ErrSourceChanged
	}
	return nil
}

func (v *openCodeView) verifyQuiet() error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(v.resolved + suffix); !os.IsNotExist(err) {
			return ErrSourceChanged
		}
	}
	dir, err := os.Stat(filepath.Dir(v.resolved))
	if err != nil || !openCodeSameGeneration(v.directory, dir) {
		return ErrSourceChanged
	}
	info, err := os.Stat(v.resolved)
	if err != nil || !openCodeSameGeneration(v.info, info) {
		return ErrSourceChanged
	}
	return v.checkObject()
}

// checkSidecars proves the files SQLite coordinates through are the ones seen
// before the open. SQLite holds them open, so their inodes cannot be reused.
func (v *openCodeView) checkSidecars() error {
	for i, suffix := range openCodeSidecars {
		info, err := statOpenCodeWAL(v.resolved + suffix)
		if err != nil || info == nil || !os.SameFile(info, v.sidecars[i]) {
			return ErrSourceChanged
		}
	}
	return v.noRollbackJournal()
}

func (v *openCodeView) checkObject() error {
	path, err := filepath.EvalSymlinks(v.path)
	if err != nil || path != v.resolved {
		return ErrSourceChanged
	}
	info, err := os.Stat(path)
	if err != nil || !os.SameFile(v.info, info) {
		return ErrSourceChanged
	}
	object, err := openCodeObject(info)
	if err != nil || object != v.object {
		return ErrSourceChanged
	}
	return nil
}

// validate proves the captured view is still the one SQLite is protecting.
//
// For an active database SQLite's read lock is the whole argument: while the
// transaction is open, commits, checkpoints and WAL restarts by any writer
// leave the view intact. So only the transaction and the identity of the open
// files are checked; nothing is inferred from the bytes a writer may change.
//
// The same holds when the sidecars are there but no writer is, as after a
// normal exit on macOS. SQLite then reads the main file under WAL_READ_LOCK(0),
// which every checkpoint needs exclusively: a writer starting now can append to
// the log but cannot touch the main file until the view closes. If the main
// file changed anyway, something other than SQLite wrote it.
//
// A quiet database is read without locks and must not have changed at all.
func (v *openCodeView) validate(ctx context.Context) error {
	if err := errors.Join(ctx.Err(), v.ctx.Err()); err != nil {
		return err
	}
	if err := v.checkFiles(); err != nil {
		return err
	}
	var schema int
	if err := v.tx.QueryRowContext(ctx, "PRAGMA main.schema_version").Scan(&schema); err != nil {
		return errors.Join(ErrSourceChanged, ctx.Err())
	}
	return v.checkFiles()
}

func (v *openCodeView) checkFiles() error {
	if v.quiet {
		return v.verifyQuiet()
	}
	if err := v.checkSidecars(); err != nil {
		return err
	}
	if v.unattended {
		info, err := os.Stat(v.resolved)
		if err != nil || !openCodeSameGeneration(v.info, info) {
			return ErrSourceChanged
		}
	}
	return v.checkObject()
}

// pending reports whether a commit was published after the view was pinned. It
// may report one that the view already includes, never miss one. File sizes and
// times cannot do this: SQLite writes and syncs WAL frames before publishing
// them, so a capture in between omits a commit that touches no file later.
func (v *openCodeView) pending(ctx context.Context) (bool, error) {
	if err := v.validate(ctx); err != nil || v.quiet {
		return false, err
	}
	index, err := v.sampleIndex(ctx, v.tx)
	if err != nil {
		return false, errors.Join(ErrSourceChanged, ctx.Err())
	}
	return index != v.index, nil
}

// openCodeIndex samples what writers have published.
type openCodeIndex struct {
	// attached reports a connection that vouches for the shared index: every
	// WAL connection holds a shared lock on SQLite's "dead man switch" byte of
	// -shm while it is open, and the first one to arrive resets the file.
	attached bool
	// header is the index header, both copies, compared as opaque bytes; a
	// sample torn by a writer simply differs. Set only when attached.
	header [openCodeIndexHeaderSize]byte
	// logSize is the size of -wal. Set only when unattended, where the index is
	// stale. No writer can shrink the log while a view is open, so one that
	// commits and leaves still shows here.
	logSize int64
}

// needsRecovery reports a log abandoned by a crash. Only a writer may recover
// it, so nothing vouches for what it holds.
func (i openCodeIndex) needsRecovery() bool { return !i.attached && i.logSize != 0 }

func (v *openCodeView) sampleIndex(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (openCodeIndex, error) {
	var index openCodeIndex
	var text string
	if err := db.QueryRowContext(ctx, "PRAGMA main."+openCodeIndexPragma).Scan(&text); err != nil {
		return index, err
	}
	if text == openCodeIndexUnattended {
		info, err := statOpenCodeWAL(v.resolved + "-wal")
		if err != nil || info == nil {
			return index, ErrSourceChanged
		}
		index.logSize = info.Size()
		return index, nil
	}
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != len(index.header) {
		return index, ErrOpenCodeUnavailable
	}
	index.attached = true
	copy(index.header[:], raw)
	return index, nil
}

// endsAt reports whether the published log ends at the last commit in the
// file. mxFrame is native-endian; the salt keeps the WAL file's byte order.
func (i openCodeIndex) endsAt(wal openCodeWAL) bool {
	return i.attached && int(binary.NativeEndian.Uint32(i.header[16:20])) == wal.frames &&
		(wal.frames == 0 || hex.EncodeToString(i.header[32:40]) == wal.salt)
}

func (v *openCodeView) proveEmptyCreation(ctx context.Context) error {
	// The main file is still the one-page SQLite bootstrap. Each source
	// table must have an allocated root in the captured WAL and that root
	// must have been written exactly once. A table already used and then
	// emptied writes its initial root again. Reject migrated/rebuilt roots
	// we cannot prove by this conservative witness.
	pageWrites := make(map[uint32]int, len(openCodeTables))
	for _, table := range openCodeTables {
		var root uint32
		err := v.tx.QueryRowContext(ctx, `SELECT rootpage FROM main.sqlite_schema WHERE type='table' AND name=?`, table.name).Scan(&root)
		if err != nil || root <= 1 {
			return errors.Join(ErrOpenCodeUnprovenLineage, ctx.Err())
		}
		pageWrites[root] = 0
	}
	wal, prior, err := readOpenCodeWAL(ctx, v.resolved+"-wal", v.wal.frames, pageWrites)
	if err != nil {
		return err
	}
	if wal.identity != v.wal.identity || prior != v.wal.digest {
		return ErrSourceChanged
	}
	for _, count := range pageWrites {
		if count != 1 {
			return ErrOpenCodeUnprovenLineage
		}
	}
	return v.validate(ctx)
}

func (v *openCodeView) Close() error {
	v.closeOnce.Do(func() {
		if v.tx != nil {
			if err := v.tx.Rollback(); !errors.Is(err, sql.ErrTxDone) {
				v.closeErr = err
			}
		}
		v.cancel()
		if v.conn != nil {
			if err := v.conn.Close(); !errors.Is(err, sql.ErrConnDone) {
				v.closeErr = errors.Join(v.closeErr, err)
			}
		}
		if v.db != nil {
			v.closeErr = errors.Join(v.closeErr, v.db.Close())
		}
	})
	return v.closeErr
}

type openCodeWAL struct {
	identity, digest string
	salt             string
	pageSize         int64
	frames           int
}

func statOpenCodeWAL(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if Absent(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrOpenCodeUnavailable
	}
	return info, nil
}

// SQLite owns WAL locking and page validation. This observer only reads the
// header and frame headers (page number, commit boundary, salt, checksum).
// A rolling digest proves the old committed prefix was not reset/reused.
func readOpenCodeWAL(ctx context.Context, path string, prefix int, pageWrites map[uint32]int) (openCodeWAL, string, error) {
	var wal openCodeWAL
	var prior string
	info, err := statOpenCodeWAL(path)
	if err != nil || info == nil {
		return wal, prior, err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return wal, prior, ErrOpenCodeUnavailable
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return wal, prior, ErrSourceChanged
	}
	object, err := openCodeObject(opened)
	if err != nil {
		return wal, prior, err
	}
	identity, _ := json.Marshal(object)
	wal.identity = string(identity)
	if opened.Size() == 0 {
		return wal, prior, nil
	}
	var header [32]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return wal, prior, ErrSourceChanged
	}
	magic := binary.BigEndian.Uint32(header[:4])
	wal.pageSize = int64(binary.BigEndian.Uint32(header[8:12]))
	if magic != 0x377f0682 && magic != 0x377f0683 || binary.BigEndian.Uint32(header[4:8]) != 3007000 ||
		wal.pageSize < 512 || wal.pageSize > 65536 || wal.pageSize&(wal.pageSize-1) != 0 {
		return wal, prior, ErrOpenCodeUnavailable
	}
	wal.salt = hex.EncodeToString(header[16:24])
	count := (opened.Size() - int64(len(header))) / (wal.pageSize + 24)
	if count > openCodeMaxWALFrames {
		return wal, prior, ErrOpenCodeUnavailable
	}
	sum := sha256.New()
	sum.Write(header[:])
	var frame [24]byte
	var committed [sha256.Size]byte
	for i := 1; i <= int(count); i++ {
		if err := ctx.Err(); err != nil {
			return wal, prior, err
		}
		pos := int64(len(header)) + int64(i-1)*(wal.pageSize+24)
		if _, err := file.ReadAt(frame[:], pos); err != nil {
			return wal, prior, ErrSourceChanged
		}
		page := binary.BigEndian.Uint32(frame[:4])
		if !bytes.Equal(frame[8:16], header[16:24]) || page == 0 {
			break // stale bytes beyond the current WAL generation
		}
		if count, tracked := pageWrites[page]; tracked && i <= prefix {
			pageWrites[page] = count + 1
		}
		sum.Write(frame[:])
		if binary.BigEndian.Uint32(frame[4:8]) != 0 {
			wal.frames = i
			sum.Sum(committed[:0])
			if i == prefix {
				prior = hex.EncodeToString(committed[:])
			}
		}
	}
	if wal.frames > 0 {
		wal.digest = hex.EncodeToString(committed[:])
	}
	var check [32]byte
	if _, err := file.ReadAt(check[:], 0); err != nil || check != header {
		return wal, prior, ErrSourceChanged
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, current) {
		return wal, prior, ErrSourceChanged
	}
	return wal, prior, nil
}

const (
	openCodeReadVFS        = "agentdeck-opencode-ro"
	openCodeWALIndexRegion = 32 * 1024

	openCodeIndexPragma     = "agentdeck_opencode_index"
	openCodeIndexUnattended = "unattended"
	openCodeIndexHeaderSize = 2 * 48
)

var openCodeSidecars = [2]string{"-wal", "-shm"}

var (
	openCodeVFSOnce     sync.Once
	openCodeVFSError    error
	openCodeUnixVFS     uintptr
	openCodeReadonlySHM uintptr
	openCodeVFSMethods  sync.Map // original sqlite3_io_methods address -> wrapper
)

// SQLite's pager opens WAL files with READWRITE|CREATE even for mode=ro.
// Wrap only this adapter's VFS and constrain those flags at the actual open,
// so a writer removing a sidecar after our stat cannot make us recreate it.
// readonly_shm prevents the Unix VFS from creating or initializing SHM.
func registerOpenCodeReadVFS() error {
	openCodeVFSOnce.Do(func() {
		openCodeVFSError = ErrOpenCodeUnavailable
		// The Unix implementation may try fchown on a SHM descriptor as root.
		if os.Geteuid() == 0 {
			return
		}
		tls := libc.NewTLS()
		defer tls.Close()
		unix, err := libc.CString("unix")
		if err != nil {
			return
		}
		defer libc.Xfree(tls, unix)
		openCodeUnixVFS = sqlite3.Xsqlite3_vfs_find(tls, unix)
		if openCodeUnixVFS == 0 {
			return
		}
		name, err := libc.CString(openCodeReadVFS)
		if err != nil {
			return
		}
		defer func() {
			if openCodeVFSError != nil {
				libc.Xfree(tls, name)
			}
		}()
		openCodeReadonlySHM, err = libc.CString("readonly_shm")
		if err != nil {
			return
		}
		defer func() {
			if openCodeVFSError != nil {
				libc.Xfree(tls, openCodeReadonlySHM)
			}
		}()
		size := int32(unsafe.Sizeof(sqlite3.Tsqlite3_vfs{}))
		raw := sqlite3.Xsqlite3_malloc(tls, size)
		if raw == 0 {
			return
		}
		vfs := (*sqlite3.Tsqlite3_vfs)(unsafe.Pointer(raw))
		*vfs = *(*sqlite3.Tsqlite3_vfs)(unsafe.Pointer(openCodeUnixVFS))
		vfs.FzName, vfs.FpNext = name, 0
		// Reserve one word after the ordinary Unix sqlite3_file for the
		// original VFS methods. The underlying opener still sees its own size.
		vfs.FszOsFile += int32(unsafe.Sizeof(uintptr(0)))
		vfs.FxOpen = openCodeCFunction(openCodeVFSOpen)
		vfs.FxDelete = openCodeCFunction(openCodeVFSDelete)
		if sqlite3.Xsqlite3_vfs_register(tls, raw, 0) != sqlite3.SQLITE_OK {
			sqlite3.Xsqlite3_free(tls, raw)
			return
		}
		openCodeVFSError = nil
	})
	return openCodeVFSError
}

// Same callback representation as the vendored modernc driver; only use on
// top-level functions (no closures).
func openCodeCFunction[T any](f T) uintptr {
	return *(*uintptr)(unsafe.Pointer(&struct{ f T }{f}))
}

func openCodeOriginalMethodsSlot(file uintptr) *uintptr {
	unix := (*sqlite3.Tsqlite3_vfs)(unsafe.Pointer(openCodeUnixVFS))
	return (*uintptr)(unsafe.Add(unsafe.Pointer(file), unix.FszOsFile))
}

func openCodeOriginalMethods(file uintptr) *sqlite3.Tsqlite3_io_methods {
	return (*sqlite3.Tsqlite3_io_methods)(unsafe.Pointer(*openCodeOriginalMethodsSlot(file)))
}

func openCodeVFSOpen(tls *libc.TLS, _, name, file uintptr, flags int32, out uintptr) int32 {
	if flags&(sqlite3.SQLITE_OPEN_MAIN_DB|sqlite3.SQLITE_OPEN_WAL) == 0 {
		return sqlite3.SQLITE_CANTOPEN
	}
	if flags&sqlite3.SQLITE_OPEN_MAIN_DB != 0 && sqlite3.Xsqlite3_uri_boolean(tls, name, openCodeReadonlySHM, 0) == 0 {
		return sqlite3.SQLITE_CANTOPEN
	}
	flags &^= sqlite3.SQLITE_OPEN_READWRITE | sqlite3.SQLITE_OPEN_CREATE | sqlite3.SQLITE_OPEN_DELETEONCLOSE | sqlite3.SQLITE_OPEN_AUTOPROXY
	flags |= sqlite3.SQLITE_OPEN_READONLY | sqlite3.SQLITE_OPEN_NOFOLLOW
	unix := (*sqlite3.Tsqlite3_vfs)(unsafe.Pointer(openCodeUnixVFS))
	open := *(*func(*libc.TLS, uintptr, uintptr, uintptr, int32, uintptr) int32)(unsafe.Pointer(&struct{ p uintptr }{unix.FxOpen}))
	rc := open(tls, openCodeUnixVFS, name, file, flags, out)
	if rc != sqlite3.SQLITE_OK || flags&sqlite3.SQLITE_OPEN_MAIN_DB == 0 {
		return rc
	}
	db := (*sqlite3.Tsqlite3_file)(unsafe.Pointer(file))
	original := db.FpMethods
	*openCodeOriginalMethodsSlot(file) = original
	wrapped, ok := openCodeVFSMethods.Load(original)
	if !ok {
		raw := sqlite3.Xsqlite3_malloc(tls, int32(unsafe.Sizeof(sqlite3.Tsqlite3_io_methods{})))
		if raw == 0 {
			close := *(*func(*libc.TLS, uintptr) int32)(unsafe.Pointer(&struct{ p uintptr }{openCodeOriginalMethods(file).FxClose}))
			close(tls, file)
			return sqlite3.SQLITE_NOMEM
		}
		methods := (*sqlite3.Tsqlite3_io_methods)(unsafe.Pointer(raw))
		*methods = *openCodeOriginalMethods(file)
		methods.FxFileControl = openCodeCFunction(openCodeVFSFileControl)
		if methods.FxShmMap != 0 {
			methods.FxShmMap = openCodeCFunction(openCodeVFSShmMap)
		}
		var loaded bool
		wrapped, loaded = openCodeVFSMethods.LoadOrStore(original, raw)
		if loaded {
			sqlite3.Xsqlite3_free(tls, raw)
		}
	}
	db.FpMethods = wrapped.(uintptr)
	return rc
}

func openCodeVFSDelete(*libc.TLS, uintptr, uintptr, int32) int32 { return sqlite3.SQLITE_READONLY }

func openCodeVFSShmMap(tls *libc.TLS, file uintptr, region, size, _ int32, out uintptr) int32 {
	raw := openCodeOriginalMethods(file).FxShmMap
	call := *(*func(*libc.TLS, uintptr, int32, int32, int32, uintptr) int32)(unsafe.Pointer(&struct{ p uintptr }{raw}))
	rc := call(tls, file, region, size, 0, out)
	if rc == sqlite3.SQLITE_OK {
		// Even if this process also owns a writable connection, the
		// snapshot must not allocate or update shared read marks.
		return sqlite3.SQLITE_READONLY
	}
	return rc
}

func openCodeVFSFileControl(tls *libc.TLS, file uintptr, op int32, arg uintptr) int32 {
	if op == sqlite3.SQLITE_FCNTL_PRAGMA && arg != 0 {
		args := (*[3]uintptr)(unsafe.Pointer(arg))
		if libc.GoString(args[1]) == openCodeIndexPragma {
			return openCodeVFSIndexHeader(tls, file, &args[0])
		}
	}
	raw := openCodeOriginalMethods(file).FxFileControl
	call := *(*func(*libc.TLS, uintptr, int32, uintptr) int32)(unsafe.Pointer(&struct{ p uintptr }{raw}))
	return call(tls, file, op, arg)
}

// openCodeVFSIndexHeader samples the published WAL-index header through the
// mapping this connection already holds. Opening and closing another descriptor
// on that inode would release the process's POSIX reader locks.
func openCodeVFSIndexHeader(tls *libc.TLS, file uintptr, out *uintptr) int32 {
	if openCodeOriginalMethods(file).FxShmMap == 0 {
		return sqlite3.SQLITE_IOERR
	}
	mapped := tls.Alloc(8)
	defer tls.Free(8)
	*(*uintptr)(unsafe.Pointer(mapped)) = 0
	rc := openCodeVFSShmMap(tls, file, 0, openCodeWALIndexRegion, 0, mapped)
	shm := *(*uintptr)(unsafe.Pointer(mapped))
	var value string
	switch {
	case rc == sqlite3.SQLITE_READONLY_CANTINIT:
		// No connection holds the dead man switch, so nobody vouches for the
		// index. SQLite does not map it and reads without it.
		value = openCodeIndexUnattended
	case rc != sqlite3.SQLITE_READONLY || shm == 0:
		return sqlite3.SQLITE_IOERR
	default:
		var header [openCodeIndexHeaderSize]byte
		words := (*[openCodeIndexHeaderSize / 4]uint32)(unsafe.Pointer(shm))
		for i := range words {
			binary.NativeEndian.PutUint32(header[4*i:], atomic.LoadUint32(&words[i]))
		}
		value = hex.EncodeToString(header[:])
	}
	buf := sqlite3.Xsqlite3_malloc(tls, int32(len(value)+1))
	if buf == 0 {
		return sqlite3.SQLITE_NOMEM
	}
	result := unsafe.Slice((*byte)(unsafe.Pointer(buf)), len(value)+1)
	copy(result, value)
	result[len(value)] = 0
	*out = buf
	return sqlite3.SQLITE_OK
}

type openCodeColumn struct {
	name, affinity string
}

var openCodeTables = []struct {
	name    string
	columns []openCodeColumn
}{
	{"project", []openCodeColumn{{"id", "TEXT"}, {"name", "TEXT"}}},
	{"session_v2", []openCodeColumn{{"id", "TEXT"}, {"project_id", "TEXT"}, {"time_created", "INTEGER"},
		{"fork_session_id", "TEXT"}, {"fork_boundary", "TEXT"}, {"tokens_input", "INTEGER"}, {"tokens_output", "INTEGER"},
		{"tokens_reasoning", "INTEGER"}, {"tokens_cache_read", "INTEGER"}, {"tokens_cache_write", "INTEGER"}}},
	{"session_message", []openCodeColumn{{"id", "TEXT"}, {"session_id", "TEXT"}, {"time_created", "INTEGER"},
		{"seq", "INTEGER"}, {"type", "TEXT"}, {"data", "TEXT"}}},
}

func validateOpenCodeSchema(ctx context.Context, tx *sql.Tx) error {
	for _, table := range openCodeTables {
		var kind string
		err := tx.QueryRowContext(ctx, `SELECT type FROM pragma_table_list WHERE schema='main' AND name=?`, table.name).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) || err == nil && kind != "table" {
			return ErrOpenCodeUnsupportedSchema
		}
		if err != nil {
			return ErrOpenCodeUnavailable
		}
		rows, err := tx.QueryContext(ctx, `SELECT name, upper(type), pk, hidden FROM pragma_table_xinfo(?, 'main')`, table.name)
		if err != nil {
			return ErrOpenCodeUnavailable
		}
		found, keys := 0, 0
		for rows.Next() {
			var name, affinity string
			var pk, hidden int
			if err := rows.Scan(&name, &affinity, &pk, &hidden); err != nil {
				rows.Close()
				return ErrOpenCodeUnavailable
			}
			if pk != 0 {
				keys++
			}
			if hidden == 0 && (name == "id") == (pk == 1) && slices.Contains(table.columns, openCodeColumn{name, affinity}) {
				found++
			}
		}
		if err := rows.Err(); err != nil {
			return ErrOpenCodeUnavailable
		}
		if keys != 1 || found != len(table.columns) {
			return ErrOpenCodeUnsupportedSchema
		}
	}
	for _, relation := range [][3]string{{"session_v2", "project", "project_id"}, {"session_message", "session_v2", "session_id"}} {
		var found int
		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_list(?, 'main')
			WHERE "table"=? AND "from"=? AND "to"='id' AND on_delete='CASCADE'`,
			relation[0], relation[1], relation[2]).Scan(&found)
		if err != nil {
			return ErrOpenCodeUnavailable
		}
		if found != 1 {
			return ErrOpenCodeUnsupportedSchema
		}
	}
	var sequenceIndex bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM pragma_index_list('session_message', 'main') AS i
		WHERE i."unique"=1 AND i.partial=0
		  AND (SELECT count(*) FROM pragma_index_info(i.name, 'main'))=2
		  AND EXISTS(SELECT 1 FROM pragma_index_info(i.name, 'main') WHERE seqno=0 AND name='session_id')
		  AND EXISTS(SELECT 1 FROM pragma_index_info(i.name, 'main') WHERE seqno=1 AND name='seq')
	)`).Scan(&sequenceIndex)
	if err != nil {
		return ErrOpenCodeUnavailable
	}
	if !sequenceIndex {
		return ErrOpenCodeUnsupportedSchema
	}
	return nil
}

type openCodeField struct {
	kind  string
	value string
}

type openCodeRow struct {
	fields []openCodeField
}

func (r openCodeRow) get(index int) string { return r.fields[index].value }

type openCodeProjection struct {
	digest                       string
	projects, sessions, messages []openCodeRow
	sessionAnchors               []string
	executionAnchors             []string
	sessionSet, executionSet     map[string]bool
	independent                  bool
}

const (
	ocSessionID = iota
	ocProjectID
	ocSessionCreated
	ocForkSessionID
	ocForkBoundaryType
	ocForkBoundaryID
)

const (
	ocMessageID = iota
	ocMessageSessionID
	ocMessageCreated
	ocMessageSequence
	ocMessageType
	ocMessageNativeCreated
	ocMessageCompleted
	ocMessageStatus
	ocMessageFinish
	ocMessageError
	ocMessageProvider
	ocMessageModel
	ocMessageFirstToken
)

func openCodeJSON(column, path, kind string) string {
	// Only return scalar whitelist values. Missing, null, invalid shape and
	// real zero remain distinct; invalid nested objects never leave SQLite.
	typ := "json_type(" + column + ", '" + path + "')"
	value := "json_extract(" + column + ", '" + path + "')"
	valid := "length(CAST(" + column + " AS BLOB)) <= 1048576 AND json_valid(" + column + ")"
	parents := "WHEN json_type(" + column + ") != 'object' THEN 'invalid' "
	for i := 1; i < len(path); i++ {
		if path[i] == '.' && i > 1 {
			parents += "WHEN json_type(" + column + ", '" + path[:i] + "') NOT IN ('object','null') THEN 'invalid' "
		}
	}
	return "CASE WHEN " + valid + " THEN " +
		"CASE " + parents + "WHEN " + typ + " IS NULL THEN 'missing' WHEN " + typ + " = 'null' THEN 'null' " +
		"WHEN " + typ + " = '" + kind + "' THEN '" + kind + "' ELSE 'invalid' END " +
		"WHEN " + column + " IS NULL THEN 'missing' ELSE 'invalid' END, " +
		"CASE WHEN " + valid + " THEN " +
		"CASE WHEN " + typ + " = '" + kind + "' AND length(CAST(" + value + " AS BLOB)) <= 512 THEN " + value + " END END"
}

func openCodeColumnSQL(name string) string {
	return "typeof(" + name + "), CASE WHEN length(CAST(" + name + " AS BLOB)) <= 512 THEN " + name + " END"
}

func readOpenCodeProjection(ctx context.Context, tx *sql.Tx) (openCodeProjection, error) {
	p := openCodeProjection{sessionSet: map[string]bool{}, executionSet: map[string]bool{}, independent: true}
	project := []string{openCodeColumnSQL("id"), openCodeColumnSQL("name")}
	session := []string{openCodeColumnSQL("id"), openCodeColumnSQL("project_id"), openCodeColumnSQL("time_created"), openCodeColumnSQL("fork_session_id"),
		openCodeJSON("fork_boundary", "$.type", "text"), openCodeJSON("fork_boundary", "$.messageID", "text")}
	for _, col := range openCodeTables[1].columns[5:] {
		session = append(session, openCodeColumnSQL(col.name))
	}
	message := []string{openCodeColumnSQL("id"), openCodeColumnSQL("session_id"), openCodeColumnSQL("time_created"), openCodeColumnSQL("seq"), openCodeColumnSQL("type"),
		openCodeJSON("data", "$.time.created", "integer"), openCodeJSON("data", "$.time.completed", "integer"),
		openCodeJSON("data", "$.status", "text"), openCodeJSON("data", "$.finish", "text"),
		openCodeJSON("data", "$.error.type", "text"), openCodeJSON("data", "$.model.providerID", "text"), openCodeJSON("data", "$.model.id", "text")}
	for _, path := range []string{"input", "output", "reasoning", "cache.read", "cache.write"} {
		message = append(message, openCodeJSON("data", "$.tokens."+path, "integer"))
	}
	budget := openCodeMaxProjected
	for i, selectList := range [][]string{project, session, message} {
		rows, err := readOpenCodeRows(ctx, tx, openCodeTables[i].name, selectList, &budget)
		if err != nil {
			return p, err
		}
		switch i {
		case 0:
			p.projects = rows
		case 1:
			p.sessions = rows
		case 2:
			p.messages = rows
		}
	}
	for _, project := range p.projects {
		label := &project.fields[1]
		if label.kind == "text" && (len(label.value) > 256 || strings.ContainsAny(label.value, `/\`) ||
			strings.IndexFunc(label.value, unicode.IsControl) >= 0) {
			*label = openCodeField{kind: "invalid"}
		}
	}
	digest := sha256.New()
	writeOpenCodeTable(digest, "project", p.projects)
	writeOpenCodeTable(digest, "session_v2", p.sessions)
	writeOpenCodeTable(digest, "session_message", p.messages)
	p.digest = hex.EncodeToString(digest.Sum(nil))
	const placeholderLineage = "00000000000000000000000000000000"
	for _, row := range p.messages {
		if _, err := OpenCodeRecordKey(placeholderLineage, row.get(ocMessageID)); err != nil {
			return p, ErrOpenCodeUnavailable
		}
	}
	for _, row := range p.sessions {
		if _, err := OpenCodeSessionKey(placeholderLineage, row.get(ocSessionID)); err != nil {
			return p, ErrOpenCodeUnavailable
		}
	}
	p.anchors()
	return p, nil
}

func readOpenCodeRows(ctx context.Context, tx *sql.Tx, table string, columns []string, budget *int) ([]openCodeRow, error) {
	query := "SELECT " + strings.Join(columns, ", ") + " FROM main." + table + " ORDER BY id COLLATE BINARY LIMIT ?"
	rows, err := tx.QueryContext(ctx, query, openCodeMaxRows+1)
	if err != nil {
		return nil, ErrOpenCodeUnavailable
	}
	defer rows.Close()
	kinds, values, args := make([]string, len(columns)), make([]any, len(columns)), make([]any, len(columns)*2)
	for i := range columns {
		args[2*i], args[2*i+1] = &kinds[i], &values[i]
	}
	var result []openCodeRow
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(result) == openCodeMaxRows || rows.Scan(args...) != nil {
			return nil, ErrOpenCodeUnavailable
		}
		row := openCodeRow{fields: make([]openCodeField, len(columns))}
		for i, kind := range kinds {
			row.fields[i] = openCodeScalar(kind, values[i])
			*budget -= 48 + len(row.get(i))
		}
		if *budget < 0 {
			return nil, ErrOpenCodeUnavailable
		}
		if row.fields[0].kind != "text" || row.get(0) == "" {
			return nil, ErrOpenCodeUnavailable
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, ErrOpenCodeUnavailable
	}
	return result, nil
}

func openCodeScalar(kind string, value any) openCodeField {
	switch v := value.(type) {
	case string:
		if kind == "text" && utf8.ValidString(v) {
			return openCodeField{kind, v}
		}
	case int64:
		if kind == "integer" && v >= 0 {
			return openCodeField{kind, strconv.FormatInt(v, 10)}
		}
	case nil:
		if kind == "null" || kind == "missing" {
			return openCodeField{kind: kind}
		}
	}
	return openCodeField{kind: "invalid"}
}

func (p *openCodeProjection) anchors() {
	unforked := make(map[string]bool, len(p.sessions))
	for _, row := range p.sessions {
		isUnforked := row.fields[ocForkSessionID].kind == "null" &&
			row.fields[ocForkBoundaryID].kind == "missing" && row.fields[ocForkBoundaryType].kind == "missing"
		unforked[row.get(ocSessionID)] = isUnforked
		p.independent = p.independent && isUnforked && row.fields[ocSessionCreated].kind == "integer"
		if row.fields[ocSessionCreated].kind == "integer" {
			digest := openCodeDigest("session-anchor", row.get(ocSessionID), row.get(ocSessionCreated))
			p.sessionAnchors = append(p.sessionAnchors, digest)
			p.sessionSet[digest] = true
		}
	}
	for _, row := range p.messages {
		// The unpublished candidate set is intentionally conservative for
		// forks. A committed anchor may be matched by an unfinished or
		// corrected row, since usage values do not define its identity.
		isUnforked, found := unforked[row.get(ocMessageSessionID)]
		p.independent = p.independent && found
		if !found || row.fields[ocMessageCreated].kind != "integer" {
			continue
		}
		timeCreated, _ := strconv.ParseInt(row.get(ocMessageCreated), 10, 64)
		digest := OpenCodeExecutionAnchor(row.get(ocMessageSessionID), row.get(ocMessageID), timeCreated)
		p.executionSet[digest] = true
		if !isUnforked || row.get(ocMessageType) != "assistant" || row.fields[ocMessageCompleted].kind != "integer" ||
			row.get(ocMessageProvider) == "" || row.get(ocMessageModel) == "" {
			continue
		}
		complete := true
		for _, field := range row.fields[ocMessageFirstToken:] {
			complete = complete && field.kind == "integer"
		}
		if complete {
			p.executionAnchors = append(p.executionAnchors, digest)
		}
	}
}

// OpenCodeExecutionAnchor encodes identity only. Callers must independently
// prove execution before persisting the digest as accepted lineage history.
func OpenCodeExecutionAnchor(sessionID, messageID string, timeCreated int64) string {
	return openCodeDigest("execution-anchor", sessionID, messageID, strconv.FormatInt(timeCreated, 10))
}

func writeOpenCodeTable(h hash.Hash, table string, rows []openCodeRow) {
	writeOpenCodeFields(h, table, strconv.Itoa(len(rows)))
	for _, row := range rows {
		writeOpenCodeFields(h, strconv.Itoa(len(row.fields)))
		for _, field := range row.fields {
			writeOpenCodeFields(h, field.kind, field.value)
		}
	}
}

func writeOpenCodeFields(h hash.Hash, fields ...string) {
	var length [4]byte
	for _, field := range fields {
		binary.BigEndian.PutUint32(length[:], uint32(len(field)))
		h.Write(length[:])
		io.WriteString(h, field)
	}
}

func openCodeDigest(fields ...string) string {
	h := sha256.New()
	writeOpenCodeFields(h, fields...)
	return hex.EncodeToString(h.Sum(nil))
}

type openCodeMember struct {
	mark    LogicalMark
	session openCodeRow
	project openCodeRow
	data    []openCodeRow
}

type openCodeSnapshot struct {
	view       *openCodeView
	capture    ContainerCapture
	members    map[string]openCodeMember
	marks      []LogicalMark
	manifest   DomainManifest
	enumerated atomic.Bool
}

var _ LogicalSnapshot = (*openCodeSnapshot)(nil)

func newOpenCodeSnapshot(view *openCodeView, capture ContainerCapture) (*openCodeSnapshot, error) {
	s := &openCodeSnapshot{view: view, capture: capture, members: map[string]openCodeMember{}}
	p := view.projection
	projects, sessions := map[string]openCodeRow{}, map[string]openCodeRow{}
	messages := map[string][]openCodeRow{}
	for _, row := range p.projects {
		projects[row.get(0)] = row
	}
	for _, row := range p.sessions {
		sessions[row.get(ocSessionID)] = row
	}
	for _, row := range p.messages {
		messages[row.get(ocMessageSessionID)] = append(messages[row.get(ocMessageSessionID)], row)
	}
	digests := map[string]string{}
	for _, row := range p.sessions {
		id := row.get(ocSessionID)
		digests[id] = openCodeMemberDigest(row, projects[row.get(ocProjectID)], messages[id])
	}
	for _, row := range p.sessions {
		if err := view.ctx.Err(); err != nil {
			return nil, err
		}
		id := row.get(ocSessionID)
		key, err := OpenCodeSessionKey(capture.Lineage, id)
		if err != nil {
			return nil, ErrOpenCodeUnavailable
		}
		h := sha256.New()
		writeOpenCodeFields(h, digests[id])
		seen := map[string]bool{id: true}
		for parent := row.get(ocForkSessionID); parent != ""; parent = sessions[parent].get(ocForkSessionID) {
			if len(seen) > 128 {
				return nil, ErrOpenCodeUnavailable
			}
			if seen[parent] || digests[parent] == "" {
				writeOpenCodeFields(h, "unresolved-fork", parent)
				break
			}
			seen[parent] = true
			writeOpenCodeFields(h, digests[parent])
		}
		revision := hex.EncodeToString(h.Sum(nil))
		mark := LogicalMark{Key: key, Domain: DomainUsage, Lineage: capture.Lineage, Generation: capture.Generation, Revision: revision}
		mark.CapturedToken = "v1:" + openCodeDigest(string(key.Client), capture.Lineage, capture.Generation, string(mark.Domain),
			key.Stored, capture.FormatID, strconv.Itoa(capture.FormatRevision), revision, digests[id])
		s.marks = append(s.marks, mark)
		s.members[key.Stored] = openCodeMember{mark: mark, session: row, project: projects[row.get(ocProjectID)], data: messages[id]}
	}
	slices.SortFunc(s.marks, func(a, b LogicalMark) int { return strings.Compare(a.Key.Stored, b.Key.Stored) })
	s.manifest = NewDomainManifest(DomainUsage, s.marks)
	return s, nil
}

// OpenCodeSessionKey qualifies a native session with its proven lineage.
func OpenCodeSessionKey(lineage, id string) (sourceid.Key, error) {
	if id == "" || !utf8.ValidString(id) || !openCodeHex(lineage, 16) {
		return sourceid.Key{}, ErrPlanMismatch
	}
	return sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, lineage, base64.RawURLEncoding.EncodeToString([]byte(id)))
}

// OpenCodeRecordKey qualifies a native message independently of its owning
// session, so moving it cannot mint another identity.
func OpenCodeRecordKey(lineage, id string) (string, error) {
	if id == "" || !utf8.ValidString(id) || !openCodeHex(lineage, 16) {
		return "", ErrPlanMismatch
	}
	key := "opencode:" + lineage + ":" + base64.RawURLEncoding.EncodeToString([]byte(id))
	if len(key) > 512 {
		return "", ErrPlanMismatch
	}
	return key, nil
}

func openCodeMemberDigest(session, project openCodeRow, messages []openCodeRow) string {
	h := sha256.New()
	projects := []openCodeRow(nil)
	if project.fields != nil {
		projects = append(projects, project)
	}
	writeOpenCodeTable(h, "project", projects)
	writeOpenCodeTable(h, "session_v2", []openCodeRow{session})
	writeOpenCodeTable(h, "session_message", messages)
	return hex.EncodeToString(h.Sum(nil))
}

func (s *openCodeSnapshot) Enumerate(ctx context.Context, domain Domain, yield func(LogicalMark) error) (DomainManifest, error) {
	if err := s.active(ctx); err != nil {
		return DomainManifest{}, err
	}
	if domain == DomainSession {
		return NewDomainManifest(domain, nil), nil
	}
	if domain != DomainUsage {
		return DomainManifest{}, s.reject(ErrPlanMismatch)
	}
	for _, mark := range s.marks {
		if err := s.active(ctx); err != nil {
			return DomainManifest{}, err
		}
		if err := yield(mark); err != nil {
			return DomainManifest{}, s.reject(err)
		}
	}
	if err := s.active(ctx); err != nil {
		return DomainManifest{}, err
	}
	s.enumerated.Store(true)
	return s.manifest, nil
}

func (s *openCodeSnapshot) Read(ctx context.Context, mark LogicalMark, _ Cursor) (Prepared, error) {
	if err := s.active(ctx); err != nil {
		return Prepared{}, err
	}
	member, ok := s.members[mark.Key.Stored]
	if !ok || member.mark != mark {
		return Prepared{}, s.reject(ErrPlanMismatch)
	}
	state, _ := json.Marshal(struct {
		Version int    `json:"version"`
		Source  string `json:"source"`
		Digest  string `json:"digest"`
	}{1, mark.Key.Stored, mark.Revision})
	prepared := Prepared{Mark: mark, VerifiedToken: mark.CapturedToken, Next: Cursor{Key: mark.Revision, State: state}}
	// These are raw, whitelisted projections. Task 2 owns interpreting them
	// into usage facts; none of these rows imply a contribution or removal.
	if member.project.fields != nil {
		prepared.Records = append(prepared.Records, openCodeRecord("project", member.project,
			[]string{"id", "name"}))
	}
	prepared.Records = append(prepared.Records, openCodeRecord("session", member.session,
		[]string{"id", "project_id", "time_created", "fork_session_id", "fork_boundary_type", "fork_boundary_id",
			"input", "output", "reasoning", "cache_read", "cache_write"}))
	for _, row := range member.data {
		if err := s.active(ctx); err != nil {
			return Prepared{}, err
		}
		prepared.Records = append(prepared.Records, openCodeRecord("message", row,
			[]string{"id", "session_id", "time_created", "seq", "type", "native_time_created", "time_completed", "status", "finish", "error_type",
				"provider_id", "model_id", "input", "output", "reasoning", "cache_read", "cache_write"}))
	}
	if err := s.active(ctx); err != nil {
		return Prepared{}, err
	}
	return prepared, nil
}

func openCodeRecord(kind string, row openCodeRow, names []string) Record {
	values := make(map[string]any, len(names)+1)
	values["row"] = kind
	for i, name := range names {
		field := row.fields[i]
		switch field.kind {
		case "text":
			values[name] = field.value
		case "integer":
			values[name], _ = strconv.ParseInt(field.value, 10, 64)
		case "invalid", "null":
			values[name+"_"+field.kind] = true
		}
	}
	return Record{Offset: -1, End: -1, Kind: EventOther, Value: values}
}

func (s *openCodeSnapshot) Revalidate(ctx context.Context, mark LogicalMark, prepared Prepared) error {
	expected, err := s.Read(ctx, mark, Cursor{})
	if err != nil {
		return err
	}
	if prepared.VerifiedToken != mark.CapturedToken || !reflect.DeepEqual(prepared, expected) {
		return s.reject(ErrPlanMismatch)
	}
	if err := s.view.validate(ctx); err != nil {
		return s.reject(err)
	}
	return nil
}

func (s *openCodeSnapshot) RevalidateContainer(ctx context.Context, capture ContainerCapture, manifest DomainManifest) error {
	if err := s.active(ctx); err != nil {
		return err
	}
	if !s.enumerated.Load() || manifest != s.manifest || !reflect.DeepEqual(capture, s.capture) {
		return s.reject(ErrPlanMismatch)
	}
	if err := s.view.validate(ctx); err != nil {
		return s.reject(err)
	}
	return nil
}

// OpenCodePending reports WAL commits beyond the original view. Call after
// container revalidation to arrange another capture, never to extend a bound.
func OpenCodePending(ctx context.Context, snapshot LogicalSnapshot) (bool, error) {
	s, ok := snapshot.(*openCodeSnapshot)
	if !ok {
		return false, ErrPlanMismatch
	}
	pending, err := s.view.pending(ctx)
	if err != nil {
		return false, s.reject(err)
	}
	return pending, nil
}

func (s *openCodeSnapshot) active(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return s.reject(err)
	}
	if err := s.view.ctx.Err(); err != nil {
		return s.reject(err)
	}
	return nil
}

func (s *openCodeSnapshot) reject(err error) error {
	s.Close()
	return err
}

func (s *openCodeSnapshot) Close() error { return s.view.Close() }

func cloneOpenCodeCapture(capture ContainerCapture) ContainerCapture {
	capture.ObjectProof = bytes.Clone(capture.ObjectProof)
	capture.AdapterProof = bytes.Clone(capture.AdapterProof)
	return capture
}
