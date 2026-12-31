//go:build darwin || linux

package storetest

import (
	"database/sql"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"modernc.org/libc"
	sqlite "modernc.org/sqlite/lib"
)

var traces sync.Map

type statementTrace struct {
	query string
	count atomic.Int32
}

func traceStatement(tls *libc.TLS, kind uint32, id, stmt, _ uintptr) int32 {
	if kind == sqlite.SQLITE_TRACE_STMT {
		if value, ok := traces.Load(id); ok {
			trace := value.(*statementTrace)
			if libc.GoString(sqlite.Xsqlite3_sql(tls, stmt)) == trace.query {
				trace.count.Add(1)
			}
		}
	}
	return 0
}

// CountStatements uses modernc's real statement trace on a fixture's single
// physical connection. It counts execution attempts even when a tx rolls back.
func CountStatements(t *testing.T, db *sql.DB, query string) *atomic.Int32 {
	t.Helper()
	if db.Stats().MaxOpenConnections != 1 {
		t.Fatal("SQLite trace fixture needs exactly one connection")
	}
	id := uintptr(seq.Add(1))
	trace := &statementTrace{query: query}
	traces.Store(id, trace)
	t.Cleanup(func() { traces.Delete(id) })
	withSQLiteHandle(t, db, func(tls *libc.TLS, ptr uintptr) {
		rc := sqlite.Xsqlite3_trace_v2(tls, ptr, sqlite.SQLITE_TRACE_STMT, callback(traceStatement), id)
		if rc != sqlite.SQLITE_OK {
			t.Fatalf("sqlite3_trace_v2: %d", rc)
		}
	})
	return &trace.count
}

// RequireAutocommit checks the pinned test pool after a failed statement or tx.
func RequireAutocommit(t *testing.T, db *sql.DB) {
	t.Helper()
	withSQLiteHandle(t, db, func(tls *libc.TLS, ptr uintptr) {
		if sqlite.Xsqlite3_get_autocommit(tls, ptr) != 1 {
			t.Error("SQLite connection remained in a transaction after I/O failure")
		}
	})
}

func withSQLiteHandle(t *testing.T, db *sql.DB, fn func(*libc.TLS, uintptr)) {
	t.Helper()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = conn.Raw(func(raw any) error {
		// The vendored driver does not expose the SQLite handle. Use the
		// same layout as Store's openedMain file proof.
		v := reflect.ValueOf(raw).Elem()
		ptr, tls := v.FieldByName("db"), v.FieldByName("tls")
		if ptr.Kind() != reflect.Uintptr || ptr.Uint() == 0 || !tls.IsValid() || tls.Type() != reflect.TypeFor[*libc.TLS]() || tls.IsNil() {
			t.Fatalf("unsupported SQLite connection layout: %T", raw)
		}
		fn((*libc.TLS)(tls.UnsafePointer()), uintptr(ptr.Uint()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
