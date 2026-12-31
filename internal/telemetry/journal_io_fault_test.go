//go:build darwin || linux

package telemetry

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// The receiver still runs ServeHTTP. Only this request's append operation
// changes, and the journal takes the same directory callback through cleanup
// and through final acknowledgement.
type faultAppend func([]Record) error

func (f faultAppend) Append(records []Record) error { return f(records) }

func faultPost(r *Receiver, thread string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, LogsPath, strings.NewReader(exportBody(codexResource, completed(thread, "10", "2"))))
	req.Header.Set(TokenHeader, r.Token)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}

func faultCursor(t *testing.T, core *store.Store) store.TelemetryCursor {
	t.Helper()
	cursor, err := core.TelemetryCursorPosition(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}

func faultRecords(t *testing.T, id string) []Record {
	t.Helper()
	records, err := Decode([]byte(exportBody(codexResource, completed(id, "10", "2"))))
	if err != nil || len(records) != 1 {
		t.Fatalf("fixture record: %d records: %v", len(records), err)
	}
	return records
}

func TestTelemetryIOM7Journal(t *testing.T) {
	for _, name := range []string{"write", "sync", "directory_sync"} {
		t.Run(name, func(t *testing.T) {
			core, root := openStore(t)
			j := openFaultJournal(t, core, t.TempDir())
			persisted := make(chan struct{}, 4)
			var refused []string
			r := &Receiver{Journal: j, Token: strings.Repeat("a", 64), Persisted: persisted, Now: j.Now,
				Refused: func(_ time.Time, reason string) { refused = append(refused, reason) }}
			const failed = "io-fault-unconfirmed"
			const next = "io-fault-next"
			before := faultCursor(t, core)
			hits := 0
			files := journalFileOps{write: (*os.File).Write, sync: (*os.File).Sync}
			syncDirectory := syncDir
			switch name {
			case "write":
				files.write = func(file *os.File, data []byte) (int, error) {
					hits++
					n, err := file.Write(data[:20])
					return n, errors.Join(err, syscall.EIO)
				}
			case "sync":
				files.sync = func(*os.File) error { hits++; return syscall.EIO }
			case "directory_sync":
				syncDirectory = func(string) error { hits++; return syscall.EIO }
			}
			r.Journal = faultAppend(func(records []Record) error {
				return j.appendWithFiles(records, syncDirectory, files)
			})
			res := faultPost(r, failed)
			if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "journal_write_failed") ||
				len(persisted) != 0 || len(refused) != 1 || refused[0] != "journal_write_failed" || hits != 1 {
				t.Fatalf("journal failure status=%d body=%s persisted=%d refused=%v hits=%d", res.Code, res.Body, len(persisted), refused, hits)
			}
			if cursor := faultCursor(t, core); cursor != before {
				t.Fatalf("failed HTTP request moved cursor: %+v -> %+v", before, cursor)
			}
			path := filepath.Join(j.Dir, segmentName(1))
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			records, _, err := j.ReadFrom(before, 10)
			if err != nil {
				t.Fatal(err)
			}
			if name == "write" {
				if len(b) != 20 || bytes.Contains(b, []byte{'\n'}) || len(records) != 0 {
					t.Fatalf("torn file bytes=%d records=%d: %q", len(b), len(records), b)
				}
			} else if len(records) != 1 || records[0].ThreadID != failed || !bytes.HasSuffix(b, []byte{'\n'}) {
				t.Fatalf("sync failure did not leave a complete unacknowledged record: %v", records)
			}

			r.Journal = j
			if name != "write" {
				// Replay the same delivery after a missing ACK. Both complete
				// copies can be read, but only one observation can be applied.
				if res := faultPost(r, failed); res.Code != http.StatusOK {
					t.Fatalf("HTTP replay failed: %d %s", res.Code, res.Body)
				}
			}
			ackBefore := len(persisted)
			if res := faultPost(r, next); res.Code != http.StatusOK || len(persisted) != ackBefore+1 {
				t.Fatalf("next HTTP ACK failed: %d %s persisted=%d", res.Code, res.Body, len(persisted))
			}
			records, after, err := j.ReadFrom(before, 10)
			if err != nil || len(records) == 0 || records[len(records)-1].ThreadID != next {
				t.Fatalf("cannot parse next acknowledged record: %v (%v)", records, err)
			}
			if name == "write" && (len(records) != 2 || records[0].Invalid != "journal_line_unreadable") {
				t.Fatalf("want exactly one isolated torn record: %v", records)
			}
			if err := core.Close(); err != nil {
				t.Fatal(err)
			}
			core = reopenFaultCore(t, root)
			j = openFaultJournal(t, core, j.Dir)
			rx := Reconciler{Store: core, Journal: j, Now: j.Now, Batch: 10}
			want := store.TelemetryApplyResult{Inserted: 2, Pending: 2, Duplicate: 1}
			if name == "write" {
				want = store.TelemetryApplyResult{Inserted: 2, Pending: 1, Invalid: 1}
			}
			got, err := rx.Drain(t.Context())
			if err != nil || got != want || faultCursor(t, core) != after {
				t.Fatalf("journal recovery %+v want %+v: %v cursor=%+v want %+v", got, want, err, faultCursor(t, core), after)
			}
			requireFaultValue(t, core.DB, "1", "SELECT count(*) FROM telemetry_observations WHERE thread_id=?", next)
			requireFaultValue(t, core.DB, "2", "SELECT count(DISTINCT observation_key) FROM telemetry_observations")
			if got, err = rx.Drain(t.Context()); err != nil || got != (store.TelemetryApplyResult{}) {
				t.Fatalf("drained again after recovery: %+v: %v", got, err)
			}
			recordInventory(t, core, "io-fault-journal-recovery", receivedAt.Add(time.Minute))
			rx.Now = func() time.Time { return receivedAt.Add(time.Hour) }
			paid := 2
			if name == "write" {
				paid = 1
			}
			result, err := rx.Settle(t.Context())
			if err != nil || result.Owned != paid || result.Restored != paid {
				t.Fatalf("recovered journal settlement %+v: %v, want %d unique payments", result, err, paid)
			}
			requireFaultValue(t, core.DB, "[1,10,2]", `SELECT json_array(count(*),sum(input_tokens),sum(output_tokens))
				FROM usage_events WHERE session_id=?`, next)
			if result, err = rx.Settle(t.Context()); err != nil || result != (store.TelemetrySettleResult{}) {
				t.Fatalf("recovered journal settled twice: %+v: %v", result, err)
			}
			requireFaultValue(t, core.DB, "ok", "PRAGMA integrity_check")
		})
	}
}

// A leftover name from a failed directory sync needs a successful directory
// sync before a later delivery can be acknowledged on the same segment.
func TestTelemetryIOM7RetrySyncsNewSegmentDirectory(t *testing.T) {
	core, _ := openStore(t)
	j := openFaultJournal(t, core, t.TempDir())
	persisted := make(chan struct{}, 2)
	r := &Receiver{Journal: j, Token: strings.Repeat("a", 64), Persisted: persisted, Now: j.Now}
	syncs := 0
	r.Journal = faultAppend(func(records []Record) error {
		return j.appendWithSync(records, func(dir string) error {
			syncs++
			if syncs == 1 {
				return syscall.EIO
			}
			return syncDir(dir)
		})
	})
	if status := faultPost(r, "io-fault-first").Code; status != http.StatusServiceUnavailable || syncs != 1 || len(persisted) != 0 {
		t.Fatalf("first HTTP status=%d, directory sync attempts=%d, persisted=%d", status, syncs, len(persisted))
	}
	if status := faultPost(r, "io-fault-retry").Code; status == http.StatusOK && syncs != 2 {
		t.Fatalf("retry ACK after unsynced segment creation: HTTP %d, directory sync attempts=%d, persisted=%d", status, syncs, len(persisted))
	} else if status != http.StatusOK || len(persisted) != 1 {
		t.Fatalf("retry did not ACK after successful sync: HTTP %d, attempts=%d, persisted=%d", status, syncs, len(persisted))
	}
}

// A full journal must confirm deletion before writing more data. The next
// attempt reuses the remaining tail and must confirm the same directory even
// though the first attempt already made enough space.
func TestTelemetryIOM7CleanupAndRetryUseSameSync(t *testing.T) {
	core, _ := openStore(t)
	j := openFaultJournal(t, core, t.TempDir())
	j.SegmentBytes = 1
	for _, id := range []string{"io-large-expired-prefix-segment", "io-tail"} {
		if err := j.Append(faultRecords(t, id)); err != nil {
			t.Fatal(err)
		}
	}
	rx := Reconciler{Store: core, Journal: j, Now: j.Now, Batch: 10}
	if got, err := rx.Drain(t.Context()); err != nil || got.Inserted != 2 || faultCursor(t, core).Segment != 2 {
		t.Fatalf("journal setup: %+v %v", got, err)
	}
	before, err := j.segments()
	if err != nil || len(before) != 2 {
		t.Fatalf("segments: %+v %v", before, err)
	}
	j.SegmentBytes = DefaultSegmentBytes
	j.Cap = total(before)
	persisted := make(chan struct{}, 2)
	calls := 0
	confirm := func(dir string) error {
		if dir != j.Dir {
			t.Fatalf("wrong directory %q", dir)
		}
		calls++
		if calls == 1 {
			return syscall.EIO
		}
		return syncDir(dir)
	}
	r := &Receiver{Token: strings.Repeat("a", 64), Now: j.Now, Persisted: persisted,
		Journal: faultAppend(func(records []Record) error { return j.appendWithSync(records, confirm) })}
	if res := faultPost(r, "io-next"); res.Code != http.StatusServiceUnavailable || calls != 1 || len(persisted) != 0 {
		t.Fatalf("cleanup must refuse the append: status=%d calls=%d persisted=%d", res.Code, calls, len(persisted))
	}
	left, err := j.segments()
	if err != nil || len(left) != 1 || left[0].index != 2 || left[0].size != before[1].size {
		t.Fatalf("failed cleanup wrote past the original tail: %+v %v", left, err)
	}
	if res := faultPost(r, "io-next"); res.Code != http.StatusOK || calls != 2 || len(persisted) != 1 {
		t.Fatalf("retry did not confirm the deletion: status=%d calls=%d persisted=%d", res.Code, calls, len(persisted))
	}
	if got, err := rx.Drain(t.Context()); err != nil || got != (store.TelemetryApplyResult{Inserted: 1, Pending: 1}) {
		t.Fatalf("retry drain: %+v %v", got, err)
	}
}
