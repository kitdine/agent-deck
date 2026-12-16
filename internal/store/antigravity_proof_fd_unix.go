//go:build unix

package store

import (
	"database/sql/driver"
	"encoding/binary"
	"os"
	"reflect"
	"syscall"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// openedMain reports the file a physical connection really holds open as its
// main database. SQLite hands out its file object and fstat on the descriptor
// names that file, whatever has happened to its path since. fstat opens and
// closes nothing, so SQLite's POSIX locks are untouched.
//
// The driver publishes no such call, so its two handles are read by name; ok
// is false when they are not there, and the connection then proves nothing.
func openedMain(conn driver.Conn) (dev, ino uint64, ok bool) {
	v := reflect.ValueOf(conn)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return 0, 0, false
	}
	db, tls := v.Elem().FieldByName("db"), v.Elem().FieldByName("tls")
	if db.Kind() != reflect.Uintptr || db.Uint() == 0 || !tls.IsValid() || tls.Type() != reflect.TypeFor[*libc.TLS]() || tls.IsNil() {
		return 0, 0, false
	}
	thread := (*libc.TLS)(tls.UnsafePointer())
	name, err := libc.CString("main")
	if err != nil {
		return 0, 0, false
	}
	defer libc.Xfree(thread, name)
	const size = int(unsafe.Sizeof(uint64(0)))
	out := thread.Alloc(size)
	defer thread.Free(size)
	if sqlite3.Xsqlite3_file_control(thread, uintptr(db.Uint()), name, sqlite3.SQLITE_FCNTL_FILE_POINTER, out) != sqlite3.SQLITE_OK {
		return 0, 0, false
	}
	file := uintptr(binary.NativeEndian.Uint64(libc.GoBytes(out, size)))
	if file == 0 {
		return 0, 0, false
	}
	offset := unsafe.Offsetof(sqlite3.TunixFile{}.Fh)
	fd := int(int32(binary.NativeEndian.Uint32(libc.GoBytes(file+offset, 4))))
	var st syscall.Stat_t
	if fd <= 2 || syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}

// fileNumbers is the device and inode an observation saw.
func fileNumbers(info os.FileInfo) (dev, ino uint64, ok bool) {
	if info == nil {
		return 0, 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), true
}
