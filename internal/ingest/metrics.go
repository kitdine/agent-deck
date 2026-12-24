package ingest

import (
	"io"
	"sync/atomic"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
)

// Metrics is enabled with measurement recording. Worker durations overlap
// and are not elapsed wall time.
type Metrics struct {
	active, peak, sourceNS, readNS, decodeNS, budgetNS, usageNS, sessionNS, bytes, reads, records atomic.Int64
	readBytes                                                                                     [readKindCount]atomic.Int64
	batches                                                                                       [batchKindCount]atomic.Int64
}

// ReadKind identifies what a counted stream delivers. ReadDecompressed is
// decoder output, so it is excluded when summing physical reads.
type ReadKind uint8

const (
	readLegacy ReadKind = iota
	ReadPlain
	ReadCompressed
	ReadDecompressed
	ReadVerification
	ReadSnapshot
	ReadLog
	readKindCount
)

// MeasureRead counts bytes returned by a stream, including bytes returned
// with an error. Pass the reader at the boundary to be measured. If it is
// already measured, its first meter keeps ownership. With no meter or an
// invalid kind the reader is returned unchanged.
func (m *Metrics) MeasureRead(reader io.Reader, kind ReadKind) io.Reader {
	if m == nil || kind == readLegacy || kind >= readKindCount {
		return reader
	}
	if _, wrapped := reader.(measuredInput); wrapped {
		return reader
	}
	return measuredInput{Reader: reader, metrics: m, kind: kind}
}

// BatchKind identifies a scan batch or one domain's coverage write batch.
type BatchKind uint8

const (
	BatchBody BatchKind = iota
	BatchPriorityBody
	BatchConfirmation
	BatchUsageCoverage
	BatchSessionCoverage
	batchKindCount
)

// RecordBatch counts work at admission. Use BatchPriorityBody for a priority
// body batch, which Counts also includes in the body total.
func (m *Metrics) RecordBatch(kind BatchKind) {
	if m != nil && kind < batchKindCount {
		m.batches[kind].Add(1)
	}
}

// Counts returns the existing ingest counters for scan.end, or nil when
// disabled. The read_bytes, read_calls and read_ns counters cover ordinary
// and log streams.
func (m *Metrics) Counts() []perftrace.Count {
	if m == nil {
		return nil
	}
	return []perftrace.Count{
		{Key: "read_bytes", Value: m.bytes.Load()},
		{Key: "read_calls", Value: m.reads.Load()},
		{Key: "decoded_records", Value: m.records.Load()},
		{Key: "peak_open_readers", Value: m.peak.Load()},
		{Key: "source_ns", Value: m.sourceNS.Load()},
		{Key: "read_ns", Value: m.readNS.Load()},
		{Key: "decode_ns", Value: m.decodeNS.Load()},
		{Key: "budget_wait_ns", Value: m.budgetNS.Load()},
		{Key: "usage_send_ns", Value: m.usageNS.Load()},
		{Key: "session_send_ns", Value: m.sessionNS.Load()},
	}
}

// ClassifiedCounts returns the additional scan counters, or nil when
// disabled. Include these only after wiring the relevant observation points:
// an unwired category cannot distinguish an unobserved read from zero bytes.
func (m *Metrics) ClassifiedCounts() []perftrace.Count {
	if m == nil {
		return nil
	}
	priority := m.batches[BatchPriorityBody].Load()
	return []perftrace.Count{
		{Key: "plain_read_bytes", Value: m.readBytes[ReadPlain].Load()},
		{Key: "compressed_read_bytes", Value: m.readBytes[ReadCompressed].Load()},
		{Key: "decompressed_bytes", Value: m.readBytes[ReadDecompressed].Load()},
		{Key: "verification_read_bytes", Value: m.readBytes[ReadVerification].Load()},
		{Key: "snapshot_read_bytes", Value: m.readBytes[ReadSnapshot].Load()},
		{Key: "log_read_bytes", Value: m.readBytes[ReadLog].Load()},
		{Key: "body_batches", Value: m.batches[BatchBody].Load() + priority},
		{Key: "priority_body_batches", Value: priority},
		{Key: "confirmation_batches", Value: m.batches[BatchConfirmation].Load()},
		{Key: "usage_coverage_batches", Value: m.batches[BatchUsageCoverage].Load()},
		{Key: "session_coverage_batches", Value: m.batches[BatchSessionCoverage].Load()},
	}
}

type measuredInput struct {
	io.Reader
	metrics *Metrics
	kind    ReadKind
}

func (r measuredInput) Read(p []byte) (int, error) {
	legacy := r.kind == readLegacy || r.kind == ReadPlain || r.kind == ReadLog
	var start time.Time
	if legacy {
		start = time.Now()
	}
	n, err := r.Reader.Read(p)
	if legacy {
		r.metrics.readNS.Add(time.Since(start).Nanoseconds())
		r.metrics.reads.Add(1)
		r.metrics.bytes.Add(int64(n))
	}
	if r.kind != readLegacy && n > 0 {
		r.metrics.readBytes[r.kind].Add(int64(n))
	}
	return n, err
}
