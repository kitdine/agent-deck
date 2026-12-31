//go:build darwin || linux

// Package storetest provides helpers used only by SQLite integration tests.
package storetest

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite "modernc.org/sqlite/lib"
)

type FileKind string

const (
	Main    FileKind = "main"
	WAL     FileKind = "wal"
	SHM     FileKind = "shm"
	Journal FileKind = "journal"
)

type Rule struct {
	Kind       FileKind
	Op         string
	Nth        int
	AfterSyncs int   // successful WAL xSync calls since Arm
	Amount     int32 // optional xWrite size filter
	Code       int32
	ShortBytes int32
}

type Event struct {
	Kind       FileKind
	Op         string
	Offset     int64
	Amount     int32
	Flags      int32
	Code       int32
	ShortBytes int32
	Injected   bool
}

type VFS struct {
	tls       *libc.TLS
	name      string
	cname     uintptr
	ptr, base uintptr
	open      uintptr
	path      string
	canonical string

	mu      sync.Mutex
	rule    Rule
	matches int
	syncs   int
	events  []Event
	methods map[uintptr]uintptr
}

type openFile struct {
	vfs  *VFS
	kind FileKind
	orig sqlite.Tsqlite3_io_methods
}

var seq atomic.Uint64
var registrations sync.Mutex
var registry = struct {
	sync.RWMutex
	vfs   map[uintptr]*VFS
	files map[uintptr]*openFile
}{vfs: make(map[uintptr]*VFS), files: make(map[uintptr]*openFile)}

// These generated ABI records contain only integer fields (including
// uintptr callbacks). Copy exactly one record while its libc allocation
// is live. No pointer into a SQLite file or method table escapes the copy.
type sqliteRecord interface {
	sqlite.Tsqlite3_vfs | sqlite.Tsqlite3_file | sqlite.Tsqlite3_io_methods
}

func loadRecord[T sqliteRecord](address uintptr) (value T) {
	dst := unsafe.Slice((*byte)(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	copy(dst, libc.GoBytes(address, len(dst)))
	return value
}

func storeRecord[T sqliteRecord](address uintptr, value T) {
	src := unsafe.Slice((*byte)(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	copy(libc.GoBytes(address, len(src)), src)
}

// RegisterFaultVFS creates exactly one database path in a test-owned directory.
// Close every connection using the returned DSN before test cleanup.
func RegisterFaultVFS(t *testing.T, dir, name string) *VFS {
	t.Helper()
	root, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsAbs(root) || filepath.Base(name) != name || name == "." || name == ".." {
		t.Fatalf("invalid fault VFS path %q / %q: %v", dir, name, err)
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(tmp, root)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		t.Fatalf("fault VFS requires a dedicated test directory below %q, got %q: %v", tmp, root, err)
	}
	registrations.Lock()
	defer registrations.Unlock()
	v := &VFS{
		tls: libc.NewTLS(), name: fmt.Sprintf("agentdeck_fault_%d", seq.Add(1)),
		path: filepath.Join(dir, name), canonical: filepath.Join(root, name),
		methods: make(map[uintptr]uintptr),
	}
	if rc := sqlite.Xsqlite3_initialize(v.tls); rc != sqlite.SQLITE_OK {
		v.tls.Close()
		t.Fatalf("sqlite3_initialize: %d", rc)
	}
	v.base = sqlite.Xsqlite3_vfs_find(v.tls, 0)
	if v.base == 0 {
		v.tls.Close()
		t.Fatal("SQLite default VFS missing")
	}
	base := loadRecord[sqlite.Tsqlite3_vfs](v.base)
	if name := libc.GoString(base.FzName); name != "unix" {
		v.tls.Close()
		t.Fatalf("expected default unix VFS, got %q", name)
	}
	v.cname, err = libc.CString(v.name)
	if err != nil {
		v.tls.Close()
		t.Fatal(err)
	}
	v.ptr = libc.Xmalloc(v.tls, types.Size_t(unsafe.Sizeof(base)))
	if v.ptr == 0 {
		libc.Xfree(v.tls, v.cname)
		v.tls.Close()
		t.Fatal("allocating SQLite VFS")
	}

	base.FpNext = 0
	base.FzName = v.cname
	v.open = base.FxOpen
	base.FxOpen = callback(wrapOpen)
	storeRecord(v.ptr, base)
	registry.Lock()
	registry.vfs[v.ptr] = v
	registry.Unlock()
	rc := sqlite.Xsqlite3_vfs_register(v.tls, v.ptr, 0)
	t.Cleanup(func() { v.unregister(t) })
	if rc != sqlite.SQLITE_OK {
		t.Fatalf("sqlite3_vfs_register: %d", rc)
	}
	return v
}

func (v *VFS) unregister(t *testing.T) {
	t.Helper()
	registry.Lock()
	for _, f := range registry.files {
		if f.vfs == v {
			registry.Unlock()
			t.Error("fault VFS still has open SQLite files at cleanup")
			return
		}
	}
	delete(registry.vfs, v.ptr)
	registry.Unlock()
	registrations.Lock()
	defer registrations.Unlock()
	if rc := sqlite.Xsqlite3_vfs_unregister(v.tls, v.ptr); rc != sqlite.SQLITE_OK {
		t.Errorf("sqlite3_vfs_unregister: %d", rc)
		return
	}
	for _, ptr := range v.methods {
		libc.Xfree(v.tls, ptr)
	}
	libc.Xfree(v.tls, v.ptr)
	libc.Xfree(v.tls, v.cname)
	v.tls.Close()
}

func (v *VFS) DSN(options url.Values) string {
	options.Set("vfs", v.name)
	dsn := url.URL{Scheme: "file", Path: v.path, RawQuery: options.Encode()}
	return dsn.String()
}

func (v *VFS) Arm(rule Rule) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rule, v.matches, v.syncs, v.events = rule, 0, 0, nil
}

func (v *VFS) Events() []Event {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]Event(nil), v.events...)
}

func (v *VFS) match(event Event) Rule {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := v.rule
	if v.syncs >= r.AfterSyncs && r.Kind == event.Kind && r.Op == event.Op && (r.Amount == 0 || r.Amount == event.Amount) {
		v.matches++
		if v.matches == r.Nth {
			return r
		}
	}
	return Rule{}
}

func (v *VFS) record(event Event) int32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	if event.Kind == WAL && event.Op == "xSync" && event.Code == sqlite.SQLITE_OK {
		v.syncs++
	}
	v.events = append(v.events, event)
	return event.Code
}

// modernc's generated code stores Go callback values using this convention.
func callback[F any](fn F) uintptr {
	return *(*uintptr)(unsafe.Pointer(&struct{ f F }{fn}))
}

func method[F any](ptr uintptr) F {
	return *(*F)(unsafe.Pointer(&struct{ ptr uintptr }{ptr}))
}

func wrapOpen(tls *libc.TLS, vfs, name, ptr uintptr, flags int32, outFlags uintptr) int32 {
	registry.RLock()
	v := registry.vfs[vfs]
	registry.RUnlock()
	if v == nil || name == 0 {
		return sqlite.SQLITE_CANTOPEN
	}
	path := libc.GoString(name)
	var kind FileKind
	switch path {
	case v.path, v.canonical:
		kind = Main
	case v.path + "-wal", v.canonical + "-wal":
		kind = WAL
	case v.path + "-journal", v.canonical + "-journal":
		kind = Journal
	default:
		return sqlite.SQLITE_CANTOPEN
	}
	rc := method[func(*libc.TLS, uintptr, uintptr, uintptr, int32, uintptr) int32](v.open)(tls, v.base, name, ptr, flags, outFlags)
	if rc != sqlite.SQLITE_OK {
		return rc
	}
	file := loadRecord[sqlite.Tsqlite3_file](ptr)
	orig := loadRecord[sqlite.Tsqlite3_io_methods](file.FpMethods)
	file.FpMethods = v.wrapMethods(tls, file.FpMethods, orig)
	if file.FpMethods == 0 {
		method[func(*libc.TLS, uintptr) int32](orig.FxClose)(tls, ptr)
		storeRecord(ptr, file)
		return sqlite.SQLITE_NOMEM
	}
	registry.Lock()
	registry.files[ptr] = &openFile{vfs: v, kind: kind, orig: orig}
	registry.Unlock()
	storeRecord(ptr, file)
	return rc
}

func (v *VFS) wrapMethods(tls *libc.TLS, orig uintptr, m sqlite.Tsqlite3_io_methods) uintptr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if ptr, ok := v.methods[orig]; ok {
		return ptr
	}
	m.FxClose = callback(wrapClose)
	m.FxWrite = callback(wrapWrite)
	m.FxSync = callback(wrapSync)
	m.FxTruncate = callback(wrapTruncate)
	m.FxFileSize = callback(wrapFileSize)
	m.FxLock = callback(wrapLock)
	if m.FiVersion >= 2 && m.FxShmMap != 0 {
		m.FxShmMap = callback(wrapShmMap)
	}
	ptr := libc.Xmalloc(tls, types.Size_t(unsafe.Sizeof(m)))
	if ptr != 0 {
		storeRecord(ptr, m)
		v.methods[orig] = ptr
	}
	return ptr
}

func lookup(ptr uintptr) *openFile {
	registry.RLock()
	defer registry.RUnlock()
	return registry.files[ptr]
}

func wrapClose(tls *libc.TLS, ptr uintptr) int32 {
	f := lookup(ptr)
	rc := method[func(*libc.TLS, uintptr) int32](f.orig.FxClose)(tls, ptr)
	registry.Lock()
	delete(registry.files, ptr)
	registry.Unlock()
	return rc
}

func wrapWrite(tls *libc.TLS, ptr, buf uintptr, n int32, offset int64) int32 {
	f := lookup(ptr)
	event := Event{Kind: f.kind, Op: "xWrite", Offset: offset, Amount: n}
	write := method[func(*libc.TLS, uintptr, uintptr, int32, int64) int32](f.orig.FxWrite)
	rule := f.vfs.match(event)
	event.Injected = rule.Code != 0
	event.Code = rule.Code
	switch {
	case !event.Injected:
		event.Code = write(tls, ptr, buf, n, offset)
	case rule.ShortBytes > 0 && rule.ShortBytes < n:
		if rc := write(tls, ptr, buf, rule.ShortBytes, offset); rc != sqlite.SQLITE_OK {
			event.Code = rc
		} else {
			event.ShortBytes = rule.ShortBytes
		}
	}
	return f.vfs.record(event)
}

func (f *openFile) intercept(event Event, operation func() int32) int32 {
	event.Code = f.vfs.match(event).Code
	event.Injected = event.Code != 0
	if !event.Injected {
		event.Code = operation()
	}
	return f.vfs.record(event)
}

func wrapSync(tls *libc.TLS, ptr uintptr, flags int32) int32 {
	f := lookup(ptr)
	return f.intercept(Event{Kind: f.kind, Op: "xSync", Flags: flags}, func() int32 {
		return method[func(*libc.TLS, uintptr, int32) int32](f.orig.FxSync)(tls, ptr, flags)
	})
}

func wrapTruncate(tls *libc.TLS, ptr uintptr, size int64) int32 {
	f := lookup(ptr)
	return f.intercept(Event{Kind: f.kind, Op: "xTruncate", Offset: size}, func() int32 {
		return method[func(*libc.TLS, uintptr, int64) int32](f.orig.FxTruncate)(tls, ptr, size)
	})
}

func wrapFileSize(tls *libc.TLS, ptr, size uintptr) int32 {
	f := lookup(ptr)
	return f.intercept(Event{Kind: f.kind, Op: "xFileSize"}, func() int32 {
		return method[func(*libc.TLS, uintptr, uintptr) int32](f.orig.FxFileSize)(tls, ptr, size)
	})
}

func wrapLock(tls *libc.TLS, ptr uintptr, level int32) int32 {
	f := lookup(ptr)
	return f.intercept(Event{Kind: f.kind, Op: "xLock", Flags: level}, func() int32 {
		return method[func(*libc.TLS, uintptr, int32) int32](f.orig.FxLock)(tls, ptr, level)
	})
}

func wrapShmMap(tls *libc.TLS, ptr uintptr, page, size, extend int32, out uintptr) int32 {
	f := lookup(ptr)
	return f.intercept(Event{Kind: SHM, Op: "xShmMap", Offset: int64(page), Amount: size, Flags: extend}, func() int32 {
		return method[func(*libc.TLS, uintptr, int32, int32, int32, uintptr) int32](f.orig.FxShmMap)(tls, ptr, page, size, extend, out)
	})
}
