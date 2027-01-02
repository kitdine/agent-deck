package ingest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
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
	// OpenCodeIssueCategory names the database among the issues of a scan.
	OpenCodeIssueCategory   = "opencode_db"
	openCodeDatabaseDisplay = ".local/share/opencode/opencode.db"

	openCodeRevision    = 2
	openCodeViewTimeout = 15 * time.Second
)

var (
	ErrOpenCodeMemberGone        = errors.New("OpenCode member no longer listed")
	ErrOpenCodeMissing           = errors.New("OpenCode database not found")
	ErrOpenCodeUnavailable       = errors.New("OpenCode database unavailable")
	ErrOpenCodeUnsupportedSchema = errors.New("opencode_unsupported_schema")
	ErrOpenCodeRegistration      = errors.New("OpenCode registration is incomplete or conflicting")
)

// openCodeFormat serves one database. Transcript discovery never yields it.
func openCodeFormat() Format {
	return Format{
		ID: FormatOpenCodeSQLite, Client: sourceid.OpenCode, Kind: sourceid.DBSession,
		Domains: []Domain{DomainUsage}, FullOnChange: true,
		Revisions: map[Domain]Revision{DomainUsage: {Current: openCodeRevision, CompatibleSince: openCodeRevision}},
		Category:  func(sourceid.Key) string { return OpenCodeIssueCategory },
		Display:   func(string, sourceid.Key) string { return openCodeDatabaseDisplay },
	}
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

// OpenCodeFingerprint tells whether the database beneath a home may have
// changed, from the metadata of its file and its write-ahead log. It is empty
// without a database. The shared memory file changes with every reader.
func OpenCodeFingerprint(home string) string {
	path := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	// SQLite keeps the log beside the file that links lead to. The reader
	// (OpenCodeAdapter.open) looks for it there as well.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := os.Stat(path)
	if Absent(err) {
		return ""
	}
	digest := sha256.New()
	for _, suffix := range []string{"", "-wal"} {
		if suffix != "" {
			info, err = os.Stat(path + suffix)
		}
		if err != nil {
			fmt.Fprintf(digest, "%s\x00%t\n", suffix, Absent(err))
			continue
		}
		identity, changedAt, _ := FileGeneration(info)
		fmt.Fprintf(digest, "%s\x00%s\x00%d\x00%d\x00%d\n", suffix, identity, changedAt, info.ModTime().UnixNano(), info.Size())
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// OpenCodeObjectProof is the file identity, independent of the slot's path. It
// ties one round to one file. Rounds never compare it with an earlier one.
type OpenCodeObjectProof struct {
	Volume, Object uint64
	BirthSeconds   int64
	BirthNanos     int64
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

type OpenCodeAdapter struct{ path string }

var _ DatabaseAdapter = (*OpenCodeAdapter)(nil)

// Capture admits any readable database of a supported layout. The registered
// lineage only qualifies keys, so that a record counts once in whichever file
// it appears. It says nothing about which file this is.
func (a *OpenCodeAdapter) Capture(ctx context.Context, slot Container, registration CommittedRegistration) (LogicalSnapshot, ContainerCapture, error) {
	if err := ctx.Err(); err != nil {
		return nil, ContainerCapture{}, err
	}
	if slot != (Container{Client: sourceid.OpenCode, Slot: OpenCodeDatabaseSlot}) {
		return nil, ContainerCapture{}, ErrPlanMismatch
	}
	if registration.Lineage != "" && (registration.Version == 0 || !openCodeHex(registration.Lineage, 16)) {
		return nil, ContainerCapture{}, ErrOpenCodeRegistration
	}
	view, err := a.open(ctx, false)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	keep := false
	defer func() {
		if !keep {
			view.Close()
		}
	}()
	lineage, state := registration.Lineage, KnownLineage
	if lineage == "" {
		state = ObservedEmpty
		if len(view.projection.sessions) != 0 {
			lineage, state = openCodeNonce(), FirstAdmission
		}
	}
	if err := view.validate(ctx); err != nil {
		return nil, ContainerCapture{}, err
	}
	objectProof, _ := json.Marshal(view.object)
	generation := openCodeDigest(openCodeNonce(), view.projection.digest)
	capture := ContainerCapture{
		Client: slot.Client, ContainerKey: slot.Slot, FormatID: FormatOpenCodeSQLite, FormatRevision: openCodeRevision,
		Generation: generation, ProjectionDigest: view.projection.digest, State: state, Lineage: lineage,
		RegistrationVersion: registration.Version, ObjectProof: objectProof,
	}
	snapshot, err := newOpenCodeSnapshot(view, capture)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	keep = true
	return snapshot, cloneOpenCodeCapture(capture), nil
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
	segmented      bool
	projection     openCodeProjection
}

func (a *OpenCodeAdapter) open(ctx context.Context, segmented bool) (*openCodeView, error) {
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
	view := &openCodeView{segmented: segmented, path: a.path, resolved: resolved, object: object, info: info}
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
	if err := view.openAndPin(); err != nil {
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

func (v *openCodeView) openAndPin() error {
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
	if !v.quiet {
		if err := v.attach(); err != nil {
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
		// Still unattended after the pin: the view was read from the main file
		// alone. A writer that came and crashed in between left a log to recover.
		index, err := v.sampleIndex(v.ctx, v.tx)
		if err != nil || index.needsRecovery() {
			return ErrOpenCodeUnavailable
		}
		v.unattended = !index.attached
	}
	if err := validateOpenCodeSchema(v.ctx, v.tx); err != nil {
		return err
	}
	if !v.segmented {
		v.projection, err = readOpenCodeProjection(v.ctx, v.tx)
	}
	if err != nil {
		return err
	}
	if v.quiet {
		return v.verifyQuiet()
	}
	return v.checkSidecars()
}

// attach runs one read before the pinned transaction. From that read on,
// this connection holds SQLite's shared lock on the database file, so no
// writer can remove the sidecars. The index is sampled last, and before the
// pin: every commit it covers is in the view, and every commit missing from
// the view changes it.
func (v *openCodeView) attach() error {
	var schema int
	if err := v.conn.QueryRowContext(v.ctx, "PRAGMA main.schema_version").Scan(&schema); err != nil {
		return ErrOpenCodeUnavailable
	}
	if err := v.checkSidecars(); err != nil {
		return err
	}
	var err error
	v.index, err = v.sampleIndex(v.ctx, v.conn)
	if err != nil || v.index.needsRecovery() {
		return ErrOpenCodeUnavailable
	}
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
		vfs := openCodeCMemory[sqlite3.Tsqlite3_vfs](raw)
		*vfs = *openCodeCMemory[sqlite3.Tsqlite3_vfs](openCodeUnixVFS)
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

// openCodeCMemory views C memory: SQLite's allocations, its callback arguments
// and the mapped WAL index. The Go heap never holds any of it, so no Go pointer
// exists to derive these addresses from and the collector has nothing to track.
// Never pass the address of a Go value; race builds reject one from the heap.
func openCodeCMemory[T any](address uintptr) *T {
	return (*T)(unsafe.Add(unsafe.Pointer(nil), address))
}

func openCodeOriginalMethodsSlot(file uintptr) *uintptr {
	unix := openCodeCMemory[sqlite3.Tsqlite3_vfs](openCodeUnixVFS)
	return (*uintptr)(unsafe.Add(unsafe.Pointer(openCodeCMemory[byte](file)), unix.FszOsFile))
}

func openCodeOriginalMethods(file uintptr) *sqlite3.Tsqlite3_io_methods {
	return openCodeCMemory[sqlite3.Tsqlite3_io_methods](*openCodeOriginalMethodsSlot(file))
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
	unix := openCodeCMemory[sqlite3.Tsqlite3_vfs](openCodeUnixVFS)
	open := *(*func(*libc.TLS, uintptr, uintptr, uintptr, int32, uintptr) int32)(unsafe.Pointer(&struct{ p uintptr }{unix.FxOpen}))
	rc := open(tls, openCodeUnixVFS, name, file, flags, out)
	if rc != sqlite3.SQLITE_OK || flags&sqlite3.SQLITE_OPEN_MAIN_DB == 0 {
		return rc
	}
	db := openCodeCMemory[sqlite3.Tsqlite3_file](file)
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
		methods := openCodeCMemory[sqlite3.Tsqlite3_io_methods](raw)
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
		args := openCodeCMemory[[3]uintptr](arg)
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
	*openCodeCMemory[uintptr](mapped) = 0
	rc := openCodeVFSShmMap(tls, file, 0, openCodeWALIndexRegion, 0, mapped)
	shm := *openCodeCMemory[uintptr](mapped)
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
		words := openCodeCMemory[[openCodeIndexHeaderSize / 4]uint32](shm)
		for i := range words {
			binary.NativeEndian.PutUint32(header[4*i:], atomic.LoadUint32(&words[i]))
		}
		value = hex.EncodeToString(header[:])
	}
	buf := sqlite3.Xsqlite3_malloc(tls, int32(len(value)+1))
	if buf == 0 {
		return sqlite3.SQLITE_NOMEM
	}
	result := unsafe.Slice(openCodeCMemory[byte](buf), len(value)+1)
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
		{"tokens_reasoning", "INTEGER"}, {"tokens_cache_read", "INTEGER"}, {"tokens_cache_write", "INTEGER"}, {"time_updated", "INTEGER"}}},
	{"session_message", []openCodeColumn{{"id", "TEXT"}, {"session_id", "TEXT"}, {"time_created", "INTEGER"},
		{"seq", "INTEGER"}, {"type", "TEXT"}, {"data", "TEXT"}, {"time_updated", "INTEGER"}}},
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
	digest             string
	projects, sessions []openCodeRow
	revisions          map[string]string
}

const (
	ocSessionID = iota
	ocProjectID
	ocSessionCreated
	ocForkSessionID
)

const (
	ocMessageID = iota
	ocMessageSessionID
)

func openCodeJSON(column, path, kind string) string {
	// Only return scalar whitelist values. Missing, null, invalid shape and
	// real zero remain distinct; invalid nested objects never leave SQLite.
	typ := "json_type(" + column + ", '" + path + "')"
	value := "json_extract(" + column + ", '" + path + "')"
	valid := "length(CAST(" + column + " AS BLOB)) <= 1048576 AND json_valid(" + column + ")"
	// Return one scalar per path. SQL NULL means missing. The markers
	// for invalid and explicit null have the opposite storage class to the
	// requested scalar, so they cannot collide with an admitted value.
	null, invalid := "'null'", "'invalid'"
	if kind == "text" {
		null, invalid = "-1", "-2"
		value = "CASE WHEN octet_length(" + value + ")<=512 THEN " + value + " ELSE -2 END"
	}
	parents := "WHEN json_type(" + column + ") != 'object' THEN " + invalid + " "
	for i := 1; i < len(path); i++ {
		if path[i] == '.' && i > 1 {
			parents += "WHEN json_type(" + column + ", '" + path[:i] + "') NOT IN ('object','null') THEN " + invalid + " "
		}
	}
	return "'json-" + kind + "', CASE WHEN " + valid + " THEN CASE coalesce(" + typ + ",'missing') " +
		"WHEN '" + kind + "' THEN " + value + " WHEN 'null' THEN " + null + " WHEN 'missing' THEN CASE " + parents + " ELSE NULL END " +
		"ELSE " + invalid + " END WHEN " + column + " IS NULL THEN NULL ELSE " + invalid + " END"
}

func openCodeColumnSQL(name string) string {
	return "typeof(" + name + "), CASE WHEN length(CAST(" + name + " AS BLOB)) <= 512 THEN " + name + " END"
}

func openCodeColumns() ([]string, []string, []string) {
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
	message = append(message, openCodeColumnSQL("time_updated"))
	return project, session, message
}

// The pinned LogicalSnapshot contract still supports one-member reads.
// Keep only revisions between reads, never the database's message payloads.
func readOpenCodeProjection(ctx context.Context, tx *sql.Tx) (openCodeProjection, error) {
	var p openCodeProjection
	project, session, message := openCodeColumns()
	var err error
	p.projects, err = readOpenCodeRows(ctx, tx, "project ORDER BY id", project)
	if err != nil {
		return p, err
	}
	p.sessions, err = readOpenCodeRows(ctx, tx, "session_v2 ORDER BY id", session)
	if err != nil {
		return p, err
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
	p.revisions = map[string]string{}
	for _, row := range p.sessions {
		id := row.get(0)
		if _, err := OpenCodeSessionKey("00000000000000000000000000000000", id); err != nil {
			return p, ErrOpenCodeUnavailable
		}
		h := sha256.New()
		err := streamOpenCodeRows(ctx, tx, "session_message WHERE session_id=? ORDER BY id", message, func(r openCodeRow) error {
			if _, err := OpenCodeRecordKey("00000000000000000000000000000000", r.get(0)); err != nil {
				return ErrOpenCodeUnavailable
			}
			writeOpenCodeTable(h, "message", []openCodeRow{r})
			return nil
		}, id)
		if err != nil {
			return p, err
		}
		p.revisions[id] = hex.EncodeToString(h.Sum(nil))
		writeOpenCodeFields(digest, id, p.revisions[id])
	}
	p.digest = hex.EncodeToString(digest.Sum(nil))
	return p, nil
}

func readOpenCodeRows(ctx context.Context, tx *sql.Tx, table string, columns []string, params ...any) ([]openCodeRow, error) {
	var result []openCodeRow
	err := streamOpenCodeRows(ctx, tx, table, columns, func(row openCodeRow) error { result = append(result, row); return nil }, params...)
	return result, err
}
func streamOpenCodeRows(ctx context.Context, tx *sql.Tx, table string, columns []string, yield func(openCodeRow) error, params ...any) error {
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(columns, ", ")+" FROM main."+table, params...)
	if err != nil {
		return ErrOpenCodeUnavailable
	}
	defer rows.Close()
	kinds, values, args := make([]string, len(columns)), make([]any, len(columns)), make([]any, len(columns)*2)
	for i := range columns {
		args[2*i], args[2*i+1] = &kinds[i], &values[i]
	}

	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if rows.Scan(args...) != nil {
			return ErrOpenCodeUnavailable
		}
		row := openCodeRow{fields: make([]openCodeField, len(columns))}
		for i, kind := range kinds {
			row.fields[i] = openCodeScalar(kind, values[i])

		}

		if row.fields[0].kind != "text" || row.get(0) == "" {
			return ErrOpenCodeUnavailable
		}
		if err := yield(row); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return ErrOpenCodeUnavailable
	}
	return nil
}

func openCodeScalar(kind string, value any) openCodeField {
	if kind == "json-integer" || kind == "json-text" {
		if value == nil {
			return openCodeField{kind: "missing"}
		}
		if kind == "json-integer" && value == "null" || kind == "json-text" && value == int64(-1) {
			return openCodeField{kind: "null"}
		}
		kind = strings.TrimPrefix(kind, "json-")
	}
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

	for _, row := range p.projects {
		projects[row.get(0)] = row
	}
	for _, row := range p.sessions {
		sessions[row.get(ocSessionID)] = row
	}
	digests := map[string]string{}
	for _, row := range p.sessions {
		id := row.get(ocSessionID)
		digests[id] = openCodeDigest(openCodeMemberDigest(row, projects[row.get(ocProjectID)], nil), p.revisions[id])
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
		s.members[key.Stored] = openCodeMember{mark: mark, session: row, project: projects[row.get(ocProjectID)]}
	}
	slices.SortFunc(s.marks, func(a, b LogicalMark) int { return strings.Compare(a.Key.Stored, b.Key.Stored) })
	s.manifest = NewDomainManifest(DomainUsage, s.marks)
	return s, nil
}

// OpenCodeUpdated returns when OpenCode last changed the session of a member
// read, and each of its messages by native ID. These times order two versions
// of the same row. They never date usage. A time that is not a positive number
// orders nothing and reads as zero.
func OpenCodeUpdated(prepared Prepared) (session int64, messages map[string]int64) {
	messages = make(map[string]int64, len(prepared.Records))
	for _, record := range prepared.Records {
		at := openCodeCount(record.Value, "time_updated").Value
		switch openCodeText(record.Value, "row") {
		case "session":
			session = at
		case "message":
			messages[openCodeText(record.Value, "id")] = at
		}
	}
	return session, messages
}

// OpenCodeSessionKey qualifies a native session with its lineage.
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
			"input", "output", "reasoning", "cache_read", "cache_write", "time_updated"}))
	_, _, columns := openCodeColumns()
	data, err := readOpenCodeRows(s.view.ctx, s.view.tx, "session_message WHERE session_id=? ORDER BY id", columns, member.session.get(0))
	if err != nil {
		return Prepared{}, s.reject(err)
	}
	for _, row := range data {
		if err := s.active(ctx); err != nil {
			return Prepared{}, err
		}
		prepared.Records = append(prepared.Records, openCodeRecord("message", row,
			[]string{"id", "session_id", "time_created", "seq", "type", "native_time_created", "time_completed", "status", "finish", "error_type",
				"provider_id", "model_id", "input", "output", "reasoning", "cache_read", "cache_write", "time_updated"}))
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

// OpenCodeSegments binds a roster to an object, without retaining a SQLite
// transaction. Its marks authorize page reads only.
type OpenCodeSegments struct {
	work               *os.Root
	adapter            *OpenCodeAdapter
	identity           *openCodeView
	capture            ContainerCapture
	manifest           DomainManifest
	marks              []LogicalMark
	ids                map[LogicalMark]string
	enumerated, closed bool
}

const openCodeWorkPrefix = ".agentdeck-oc-"

// The single slot writer reclaims only empty shells left before unlink.
// Holding the directory descriptor also binds later views to this root.
func openCodeWorkRoot(stateRoot string) (*os.Root, error) {
	if !filepath.IsAbs(stateRoot) {
		return nil, ErrPlanMismatch
	}
	path, err := platform.GuardStateRoot(stateRoot)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			root.Close()
		}
	}()
	info, err := root.Stat(".")
	if err != nil || info.Mode().Perm() != platform.DirectoryMode {
		return nil, ErrOpenCodeUnavailable
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		suffix, match := strings.CutPrefix(name, openCodeWorkPrefix)
		if !match || !openCodeHex(suffix, 16) {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() && info.Size() == 0 && info.Mode().Perm() == 0600 {
			if err = root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	ok = true
	return root, nil
}

func privateOpenCodeFile(root *os.Root) (*os.File, error) {
	name := openCodeWorkPrefix + openCodeNonce()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	// The supported platform permits unlinking the open descriptor. A crash
	// therefore cannot leave a named projection behind.
	if err = root.Remove(name); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// CheckSegments checks availability and format without enumerating any
// session. T2 schedules the roster itself after serving the files.
func (a *OpenCodeAdapter) CheckSegments(ctx context.Context) error {
	v, err := a.open(ctx, true)
	if err != nil {
		return err
	}
	defer v.Close()
	return v.validate(ctx)
}

func (a *OpenCodeAdapter) Segments(ctx context.Context, reg CommittedRegistration, stateRoot string) (*OpenCodeSegments, ContainerCapture, error) {
	if reg.Lineage != "" && (reg.Version == 0 || !openCodeHex(reg.Lineage, 16)) {
		return nil, ContainerCapture{}, ErrOpenCodeRegistration
	}
	work, err := openCodeWorkRoot(stateRoot)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	keep := false
	defer func() {
		if !keep {
			work.Close()
		}
	}()
	v, err := a.open(ctx, true)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	defer v.Close()
	file, err := privateOpenCodeFile(work)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	defer file.Close()
	out := bufio.NewWriter(file)
	enc := gob.NewEncoder(out)
	h := sha256.New()
	n := 0
	err = streamOpenCodeRows(v.ctx, v.tx, "session_v2 ORDER BY id COLLATE BINARY", []string{openCodeColumnSQL("id")}, func(row openCodeRow) error {
		id := row.get(0)
		writeOpenCodeFields(h, id)
		n++
		return enc.Encode(id)
	})
	if err == nil {
		err = out.Flush()
	}
	if err == nil {
		err = v.validate(ctx)
	}
	if err == nil {
		err = v.Close()
	}
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	if _, err = file.Seek(0, 0); err != nil {
		return nil, ContainerCapture{}, err
	}
	obj, _ := json.Marshal(v.object)
	c := ContainerCapture{Client: sourceid.OpenCode, ContainerKey: OpenCodeDatabaseSlot, FormatID: FormatOpenCodeSQLite, FormatRevision: openCodeRevision, Generation: openCodeDigest(openCodeNonce()), ProjectionDigest: hex.EncodeToString(h.Sum(nil)), ObjectProof: obj, RegistrationVersion: reg.Version, State: KnownLineage, Lineage: reg.Lineage}
	if c.Lineage == "" {
		c.State = ObservedEmpty
		if n > 0 {
			c.State, c.Lineage = FirstAdmission, openCodeNonce()
		}
	}
	s := &OpenCodeSegments{work: work, adapter: a, identity: v, capture: c, ids: make(map[LogicalMark]string, n)}
	dec := gob.NewDecoder(bufio.NewReader(file))
	for range n {
		if err = ctx.Err(); err != nil {
			return nil, ContainerCapture{}, err
		}
		var id string
		if err = dec.Decode(&id); err != nil {
			return nil, ContainerCapture{}, err
		}
		key, err := OpenCodeSessionKey(c.Lineage, id)
		if err != nil {
			return nil, ContainerCapture{}, err
		}
		mark := LogicalMark{Key: key, Lineage: c.Lineage, Domain: DomainUsage, Generation: c.Generation, Revision: openCodeDigest(id, c.Generation), CapturedToken: "v1:" + openCodeDigest(c.Generation, key.Stored, c.ProjectionDigest)}
		s.ids[mark] = id
		s.marks = append(s.marks, mark)
	}
	slices.SortFunc(s.marks, func(a, b LogicalMark) int { return strings.Compare(a.Key.Stored, b.Key.Stored) })
	s.manifest = NewDomainManifest(DomainUsage, s.marks)
	keep = true
	return s, cloneOpenCodeCapture(c), nil
}

// MatchesRoster proves the staged membership again in a fresh, bounded
// view. No message data or core lock is involved. A normal WAL commit
// need not change the roster, and file metadata cannot prove it unchanged.
func (s *OpenCodeSegments) MatchesRoster(ctx context.Context) (bool, error) {
	v, err := s.adapter.open(ctx, true)
	if err != nil {
		return false, err
	}
	defer v.Close()
	if v.object != s.identity.object || v.resolved != s.identity.resolved {
		return false, ErrSourceChanged
	}
	h := sha256.New()
	err = streamOpenCodeRows(v.ctx, v.tx, "session_v2 ORDER BY id COLLATE BINARY", []string{openCodeColumnSQL("id")}, func(row openCodeRow) error {
		writeOpenCodeFields(h, row.get(0))
		return nil
	})
	if err != nil {
		return false, err
	}
	if err = v.validate(ctx); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == s.capture.ProjectionDigest, v.Close()
}

// Rebind keeps the frozen membership, but gives every inventory its own
// tokens and directory handle. The previous snapshot need not still be open.
func (s *OpenCodeSegments) Rebind(ctx context.Context, reg CommittedRegistration, stateRoot string) (*OpenCodeSegments, ContainerCapture, error) {
	if err := s.identity.checkObject(); err != nil {
		return nil, ContainerCapture{}, err
	}
	c := cloneOpenCodeCapture(s.capture)
	if reg.Lineage != "" && reg.Lineage != c.Lineage || reg.Lineage == "" && c.State == KnownLineage {
		return nil, ContainerCapture{}, ErrOpenCodeRegistration
	}
	c.RegistrationVersion = reg.Version
	if reg.Lineage != "" {
		c.State = KnownLineage
	}
	c.Generation = openCodeDigest(openCodeNonce())
	work, err := openCodeWorkRoot(stateRoot)
	if err != nil {
		return nil, ContainerCapture{}, err
	}
	next := &OpenCodeSegments{work: work, adapter: s.adapter, identity: s.identity, capture: c, ids: make(map[LogicalMark]string, len(s.marks))}
	for _, old := range s.marks {
		if err := ctx.Err(); err != nil {
			next.Close()
			return nil, ContainerCapture{}, err
		}
		id := s.ids[old]
		m := old
		m.Generation = c.Generation
		m.Revision = openCodeDigest(id, c.Generation)
		m.CapturedToken = "v1:" + openCodeDigest(c.Generation, m.Key.Stored, c.ProjectionDigest)
		next.ids[m] = id
		next.marks = append(next.marks, m)
	}
	next.manifest = NewDomainManifest(DomainUsage, next.marks)
	return next, cloneOpenCodeCapture(c), nil
}

// Grown compares the published WAL index as well as the main file. Merely
// checking a WAL's length misses commits which reuse already allocated frames.
func (s *OpenCodeSegments) Grown(ctx context.Context) (bool, error) {
	v, err := s.adapter.open(ctx, true)
	if err != nil {
		return false, err
	}
	defer v.Close()
	old := s.identity
	if old.object != v.object || old.resolved != v.resolved || old.quiet != v.quiet || old.index != v.index || !openCodeSameGeneration(old.info, v.info) {
		return true, nil
	}
	return v.pending(ctx)
}

// AccountOpenCode records logical input returned by SQLite, not physical I/O.
func (m *Metrics) AccountOpenCode(rows, bytes int64) {
	if m == nil {
		return
	}
	m.records.Add(rows)
	m.readBytes[ReadSnapshot].Add(bytes)
}

func (s *OpenCodeSegments) Enumerate(ctx context.Context, d Domain, yield func(LogicalMark) error) (DomainManifest, error) {
	if s.closed || d != DomainUsage {
		return DomainManifest{}, ErrPlanMismatch
	}
	for _, m := range s.marks {
		if err := ctx.Err(); err != nil {
			return DomainManifest{}, err
		}
		if err := yield(m); err != nil {
			s.Close()
			return DomainManifest{}, err
		}
	}
	s.enumerated = true
	return s.manifest, ctx.Err()
}
func (s *OpenCodeSegments) Read(context.Context, LogicalMark, Cursor) (Prepared, error) {
	return Prepared{}, ErrPlanMismatch
}
func (s *OpenCodeSegments) Revalidate(context.Context, LogicalMark, Prepared) error {
	return ErrPlanMismatch
}
func (s *OpenCodeSegments) RevalidateContainer(ctx context.Context, c ContainerCapture, m DomainManifest) error {
	if s.closed || !s.enumerated || !reflect.DeepEqual(c, s.capture) || m != s.manifest {
		return ErrPlanMismatch
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.identity.checkObject()
}
func (s *OpenCodeSegments) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.work.Close()
}

type OpenCodeHead struct {
	Session          OpenCodeSessionRecords
	Started, Updated time.Time
	Digest, Resume   string
	Count, Upper     int64
	fork             openCodeForkProof
}
type OpenCodeEntry struct {
	Message    OpenCodeMessage
	Updated    time.Time
	Seq, Bytes int64
}
type OpenCodePage struct {
	OpenCodeHead
	Entries []OpenCodeEntry
	Through int64
	Done    bool
}

func openCodeTime(value string) time.Time {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n <= 0 || n > 253402300799999 {
		return time.Time{}
	}
	return time.UnixMilli(n).UTC()
}

func (s *OpenCodeSegments) read(ctx context.Context, m LogicalMark, replay string, full bool, run func(*openCodeView, OpenCodeHead) error) error {
	id, ok := s.ids[m]
	if !ok || s.closed || !s.enumerated {
		return ErrPlanMismatch
	}
	v, err := s.adapter.open(ctx, true)
	if err != nil {
		return err
	}
	defer v.Close()
	if v.object != s.identity.object || v.resolved != s.identity.resolved {
		return ErrSourceChanged
	}
	head, err := s.head(v, id, replay, full)
	if err == nil {
		err = run(v, head)
	}
	if v.ctx.Err() != nil {
		return v.ctx.Err()
	}
	if verify := v.validate(ctx); verify != nil {
		return verify
	}
	if err != nil {
		return err
	}
	return v.Close()
}

func (s *OpenCodeSegments) head(v *openCodeView, id, replay string, full bool) (OpenCodeHead, error) {
	var h OpenCodeHead
	project, session, _ := openCodeColumns()
	rows, err := readOpenCodeRows(v.ctx, v.tx, "session_v2 WHERE id=?", session, id)
	if err != nil {
		return h, err
	}
	if len(rows) == 0 {
		return h, ErrOpenCodeMemberGone
	}
	if len(rows) != 1 || rows[0].get(0) != id {
		return h, ErrSourceChanged
	}
	r := rows[0]
	h.Started, h.Updated = openCodeTime(r.get(2)), openCodeTime(r.get(11))
	data := openCodeRecord("session", r, []string{"id", "project_id", "time_created", "fork_session_id", "fork_boundary_type", "fork_boundary_id", "input", "output", "reasoning", "cache_read", "cache_write", "time_updated"}).Value
	h.Session = OpenCodeSessionRecords{SessionID: id, Cumulative: decodeOpenCodeTokens(data)}
	projects, err := readOpenCodeRows(v.ctx, v.tx, "project WHERE id=?", project, r.get(1))
	if err != nil {
		return h, err
	}
	if len(projects) == 1 && projects[0].get(0) == r.get(1) {
		label := projects[0].get(1)
		if len(label) > 256 || strings.ContainsAny(label, "/\\") || strings.IndexFunc(label, unicode.IsControl) >= 0 || strings.TrimSpace(label) == "" {
			label = r.get(1)
		}
		h.Session.ProjectID, h.Session.ProjectLabel = r.get(1), label
	}
	h.fork, err = readForkProof(v.ctx, v.tx, data, s.capture)
	if err != nil {
		return h, err
	}
	proof := sha256.New()
	writeOpenCodeFields(proof, FormatOpenCodeSQLite, strconv.Itoa(openCodeRevision), replay)
	for _, f := range r.fields[3:6] {
		writeOpenCodeFields(proof, f.kind, f.value)
	}
	writeOpenCodeFields(proof, strconv.FormatBool(h.fork.parentPresent), strconv.FormatBool(h.fork.known), strconv.FormatInt(h.fork.boundary, 10), strconv.FormatInt(h.fork.copied, 10))
	h.Resume = hex.EncodeToString(proof.Sum(nil))
	if !full {
		return h, nil
	}
	digest := sha256.New()
	writeOpenCodeFields(digest, h.Resume, h.Session.ProjectLabel)
	writeOpenCodeTable(digest, "session", rows)
	h.Upper = -1
	var columns []string
	for _, col := range []string{"id", "seq", "type", "time_created", "time_updated", "octet_length(data)"} {
		columns = append(columns, openCodeColumnSQL(col))
	}
	err = streamOpenCodeRows(v.ctx, v.tx, "session_message WHERE session_id=? ORDER BY seq", columns, func(row openCodeRow) error {
		seq, e := strconv.ParseInt(row.get(1), 10, 64)
		if e != nil || seq <= h.Upper {
			return ErrOpenCodeUnsupportedSchema
		}
		h.Upper = seq
		h.Count++
		writeOpenCodeTable(digest, "message", []openCodeRow{row})
		return nil
	}, id)
	if err == nil {
		h.Digest = hex.EncodeToString(digest.Sum(nil))
	}
	return h, err
}

func (s *OpenCodeSegments) Head(ctx context.Context, m LogicalMark, replay string) (head OpenCodeHead, err error) {
	err = s.read(ctx, m, replay, true, func(_ *openCodeView, h OpenCodeHead) error { head = h; return nil })
	if err != nil {
		return OpenCodeHead{}, err
	}
	return head, nil
}

func streamOpenCodeEntries(v *openCodeView, h OpenCodeHead, after, upper, limit int64, yield func(OpenCodeEntry) error) error {
	_, _, cols := openCodeColumns()
	cols = append(cols, openCodeColumnSQL("coalesce(octet_length(data),0)"))
	return streamOpenCodeRows(v.ctx, v.tx, "session_message WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?", cols, func(row openCodeRow) error {
		data := openCodeRecord("message", row, []string{"id", "session_id", "time_created", "seq", "type", "native_time_created", "time_completed", "status", "finish", "error_type", "provider_id", "model_id", "input", "output", "reasoning", "cache_read", "cache_write", "time_updated", "bytes"}).Value
		seq, size := openCodeCount(data, "seq"), openCodeCount(data, "bytes")
		if seq.State != OpenCodeCountKnown || seq.Value <= after || size.State != OpenCodeCountKnown || row.get(1) != h.Session.SessionID {
			return ErrOpenCodeUnsupportedSchema
		}
		after = seq.Value
		msg, include := decodeOpenCodeMessage(data, h.fork)
		if !include || size.Value > 1<<20 {
			msg = OpenCodeMessage{ID: row.get(0), State: OpenCodeUnsupportedMessage}
		}
		return yield(OpenCodeEntry{Message: msg, Updated: openCodeTime(row.get(17)), Seq: seq.Value, Bytes: size.Value})
	}, h.Session.SessionID, after, upper, limit)
}

// RangeProof rechecks the dependencies of a position without scanning a
// potentially very long message head. It never returns a reusable receipt.
func (s *OpenCodeSegments) RangeProof(ctx context.Context, m LogicalMark, replay string) (head OpenCodeHead, err error) {
	err = s.read(ctx, m, replay, false, func(_ *openCodeView, h OpenCodeHead) error { head = h; return nil })
	return head, err
}

// Page freezes the upper bound with the first body read. A deleted tail
// completes the original range even if no rows remain.
func (s *OpenCodeSegments) Page(ctx context.Context, m LogicalMark, replay string, after, upper int64, limit int) (OpenCodePage, error) {
	return s.page(ctx, m, replay, after, upper, limit, after < 0, after >= 0)
}

// HistoryPage is the scheduler's body-only read. Head already ran as its
// own bounded unit. Even when that timed out, an indexed maximum and the
// first body page share a single view and can still advance history.
func (s *OpenCodeSegments) HistoryPage(ctx context.Context, m LogicalMark, replay string, after int64, upper *int64, limit int) (OpenCodePage, error) {
	if upper == nil {
		if after >= 0 {
			return OpenCodePage{}, ErrPlanMismatch
		}
		return s.page(ctx, m, replay, after, -1, limit, false, false)
	}
	return s.page(ctx, m, replay, after, *upper, limit, false, true)
}

func (s *OpenCodeSegments) page(ctx context.Context, m LogicalMark, replay string, after, upper int64, limit int, full, bounded bool) (OpenCodePage, error) {
	if limit < 1 || limit > 1000 || after < -1 || after >= 0 && upper <= after {
		return OpenCodePage{}, ErrPlanMismatch
	}
	var page OpenCodePage
	read := func(v *openCodeView, h OpenCodeHead) error {
		if !bounded && h.Digest == "" {
			// A slow head cannot prevent a bounded range from making progress.
			// Without it this range can never grant a reusable receipt.
			if err := v.tx.QueryRowContext(v.ctx, "SELECT coalesce(max(seq),-1) FROM session_message WHERE session_id=?", h.Session.SessionID).Scan(&h.Upper); err != nil {
				return err
			}
		}
		if bounded {
			h.Upper = upper
		}
		page.OpenCodeHead = h
		var used int64
		stop := errors.New("page full")
		err := streamOpenCodeEntries(v, h, after, h.Upper, int64(limit), func(e OpenCodeEntry) error {
			if used+e.Bytes > 16<<20 && len(page.Entries) > 0 {
				return stop
			}
			used += e.Bytes
			page.Through = e.Seq
			page.Entries = append(page.Entries, e)
			return nil
		})
		if err == stop {
			return nil
		}
		if err != nil {
			return err
		}
		page.Done = len(page.Entries) < limit || page.Through == h.Upper
		if page.Done {
			page.Through = h.Upper
		}
		return nil
	}
	err := s.read(ctx, m, replay, full, read)
	if full && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		page = OpenCodePage{}
		err = s.read(ctx, m, replay, false, read)
	}
	if err != nil {
		return OpenCodePage{}, err
	}
	return page, nil
}

// OpenCodeProjection owns an anonymous file containing only classified rows.
type OpenCodeProjection struct {
	RawBytes, SpoolBytes int64
	OpenCodeHead
	file      *os.File
	decoder   *gob.Decoder
	remaining int64
}

func (p *OpenCodeProjection) Close() error { return p.file.Close() }
func (p *OpenCodeProjection) Next() (OpenCodeEntry, error) {
	var e OpenCodeEntry
	if p.remaining == 0 {
		return e, io.EOF
	}
	err := p.decoder.Decode(&e)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		p.remaining--
	}
	return e, err
}
func (s *OpenCodeSegments) Current(ctx context.Context, m LogicalMark, replay string) (*OpenCodeProjection, error) {
	if s.closed {
		return nil, ErrPlanMismatch
	}
	file, err := privateOpenCodeFile(s.work)
	if err != nil {
		return nil, err
	}
	p := &OpenCodeProjection{file: file}
	keep := false
	defer func() {
		if !keep {
			file.Close()
		}
	}()
	out := bufio.NewWriterSize(file, 128<<10)
	enc := gob.NewEncoder(out)
	err = s.read(ctx, m, replay, true, func(v *openCodeView, h OpenCodeHead) error {
		p.OpenCodeHead = h
		err := streamOpenCodeEntries(v, h, -1, h.Upper, -1, func(e OpenCodeEntry) error { p.RawBytes += e.Bytes; p.remaining++; return enc.Encode(e) })
		if err != nil {
			return err
		}
		if p.remaining != h.Count {
			return ErrSourceChanged
		}
		return out.Flush()
	})
	if err != nil {
		return nil, err
	}
	if _, err = file.Seek(0, 0); err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	p.SpoolBytes = info.Size()
	p.decoder = gob.NewDecoder(bufio.NewReaderSize(file, 128<<10))
	keep = true
	return p, nil
}
