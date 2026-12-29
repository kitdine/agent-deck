package store

// The isolated A6 measurement of telemetry settlement. The entries are
// TestI3MeasureSettlement and TestI3MeasureMigration; without I3_MEASURE=1 they
// are skipped and nothing here reads an external input.
//
// Control and candidate are the same worker below, compiled once against the
// control commit and once against this tree. Every sample is a fresh process
// on the same snapshot file: a worker never checkpoints and never closes its
// connections, so dropping the WAL restores the snapshot exactly.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"modernc.org/sqlite"
)

const (
	i3mFormat        = "agentdeck-i3-a6/1"
	i3mMinPairs      = 11
	i3mFrozen        = "frozen"
	i3mSettleReserve = "UPDATE telemetry_observations SET state=state WHERE 0"
	i3mSourceReserve = "UPDATE usage_source_files SET cursor=cursor WHERE 0"
	i3mSettleAfter   = 10 * time.Minute // telemetry.SettleAfter
	i3mPeerBudget    = 5000             // the wait budget of every production writer, ms
	i3mHold          = 5 * time.Minute  // the machine is given back before the next pair after this long
)

// i3mCase is one load. A synthetic load has one waiting observation per active
// thread, no rollout evidence for any of them, and the client mix and events
// per source of the frozen corpus (i3mMix).
type i3mCase struct {
	Name         string `json:"name"`
	Sources      int    `json:"sources"`
	Active       int    `json:"active"`        // threads before the first settlement
	RepeatActive int    `json:"repeat_active"` // threads before every repeated one
	Now          string `json:"now"`
	Unsettled    string `json:"unsettled_ledger"`
	Converged    string `json:"converged_ledger"`
}

type i3mManifest struct {
	Format        string `json:"format"`
	ControlCommit string `json:"control_commit"`
	ControlTree   string `json:"control_tree"`
	Candidate     string `json:"candidate_sources_sha256"`
	Schema        int    `json:"schema"`
	Go            string `json:"go"`
	SQLite        string `json:"sqlite"`
	Corpus        struct {
		Core           string `json:"core"`
		CoreSHA256     string `json:"core_sha256"`
		WAL            string `json:"wal"`
		WALSHA256      string `json:"wal_sha256"`
		ManifestSHA256 string `json:"corpus_manifest_sha256"`
	} `json:"corpus"`
	Cases     []i3mCase `json:"cases"`
	SoloPairs int       `json:"first_solo_pairs"` // reported only
	WaitMS    int       `json:"measured_wait_budget_ms"`
	MinIdle   float64   `json:"min_idle_percent"` // of all processors, around and during every run
}

// i3mMix is the corpus: sources and events of each client.
var i3mMix = []struct {
	client          string
	sources, events int
}{{"codex", 2501, 146314}, {"claude", 6035, 44960}, {"antigravity", 120, 10274}}

const i3mCorpusSources = 8656

type i3mAttempt struct {
	Start int64 `json:"start_ns"`
	End   int64 `json:"end_ns"`
	Code  int   `json:"code"`
}

type i3mJob struct {
	Kind   string `json:"kind"`
	DB     string `json:"db"`
	Out    string `json:"out"`
	Now    string `json:"now,omitempty"`
	WaitMS int    `json:"wait_ms,omitempty"`
	Trace  bool   `json:"trace,omitempty"`
}

type i3mResult struct {
	Case  string `json:"case"`
	Kind  string `json:"kind"`
	Phase string `json:"phase,omitempty"`
	Side  string `json:"side"`
	Round int    `json:"round"` // 0 is the warm-up, below 0 the run after a break; neither is judged
	Order int    `json:"order"`
	Hold  int    `json:"hold"` // counts how often this entry had taken the machine

	Err        string                `json:"err,omitempty"`
	Settle     TelemetrySettleResult `json:"settle"`
	ActivePre  int                   `json:"active_before"`
	ActivePost int                   `json:"active_after"`
	Ledger     string                `json:"ledger,omitempty"`
	MS         float64               `json:"ms"`      // the measured call
	HoldMS     float64               `json:"hold_ms"` // its writer lock, reservation to commit
	CPUMS      float64               `json:"cpu_ms"`

	Probe        int          `json:"probe_code"`
	Attempts     []i3mAttempt `json:"attempts,omitempty"`
	WaitMS       float64      `json:"wait_ms"` // t1-t0 of the waiting connection, only when it acquired
	Acquired     bool         `json:"acquired"`
	WaitErr      string       `json:"wait_err,omitempty"`
	ReturnMS     float64      `json:"return_ms,omitempty"` // timeout or cancellation to return
	Committed    bool         `json:"committed"`
	Markers      int          `json:"markers"`
	TimeoutAfter int          `json:"timeout_after"`
	Recovered    bool         `json:"recovered,omitempty"` // a refused writer succeeded on its next try

	Ops       map[string]float64 `json:"ops,omitempty"`
	WALBytes  int64              `json:"wal_bytes"`
	PageSize  int                `json:"page_size,omitempty"`
	Pages     [2]int             `json:"pages"`
	FreePages [2]int             `json:"free_pages"`
	Schema    string             `json:"schema,omitempty"`
	Version   int                `json:"version,omitempty"`
	Plans     []i3mStatement     `json:"statements,omitempty"`

	Idle  float64 `json:"idle_percent"`
	Load1 float64 `json:"load1"`
	At    string  `json:"at"`
}

type i3mStatement struct {
	SQL  string   `json:"sql"`
	N    int      `json:"n"`
	MS   float64  `json:"ms"`
	Plan []string `json:"plan,omitempty"`
	args []driver.NamedValue
}

// ---- worker ----

// i3mDriver records the reservations of one connection in the driver, and
// reports the first read of the inventory and the first refused reservation.
type i3mDriver struct {
	base     time.Time
	reserve  string
	onRead   func()
	onBusy   func()
	readOnce sync.Once
	busyOnce sync.Once
	mu       sync.Mutex
	attempts []i3mAttempt
	commit   int64
	trace    map[string]*i3mStatement
}

func (d *i3mDriver) Open(name string) (driver.Conn, error) {
	c, err := (&sqlite.Driver{}).Open(name)
	if err != nil {
		return nil, err
	}
	return &i3mConn{c, d}, nil
}

func (d *i3mDriver) note(q string, spent time.Duration, calls int, args []driver.NamedValue) {
	if d.trace == nil {
		return
	}
	s := d.trace[q]
	if s == nil {
		s = &i3mStatement{SQL: strings.Join(strings.Fields(q), " ")}
		d.trace[q] = s
	}
	s.N, s.MS = s.N+calls, s.MS+i3mMS(spent)
	if calls > 0 {
		s.args = args
	}
}

type i3mConn struct {
	driver.Conn
	d *i3mDriver
}

func (c *i3mConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	return i3mTx{tx, c.d}, err
}

type i3mTx struct {
	driver.Tx
	d *i3mDriver
}

func (t i3mTx) Commit() error {
	err := t.Tx.Commit()
	t.d.mu.Lock()
	t.d.commit = int64(time.Since(t.d.base))
	t.d.mu.Unlock()
	return err
}

func (c *i3mConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.d.onRead != nil && strings.Contains(q, "SELECT max(i.captured_at) FROM inventory_runs") {
		c.d.readOnce.Do(c.d.onRead)
	}
	start := time.Now()
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	c.d.note(q, time.Since(start), 1, args)
	if err != nil || c.d.trace == nil {
		return rows, err
	}
	return i3mRows{rows, c.d, q}, nil
}

type i3mRows struct {
	driver.Rows
	d *i3mDriver
	q string
}

func (r i3mRows) Next(v []driver.Value) error {
	start := time.Now()
	err := r.Rows.Next(v)
	r.d.note(r.q, time.Since(start), 0, nil)
	return err
}

func (c *i3mConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	from := int64(start.Sub(c.d.base))
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	if q != c.d.reserve {
		c.d.note(q, time.Since(start), 1, args)
		return result, err
	}
	a := i3mAttempt{Start: from, End: int64(time.Since(c.d.base)), Code: i3mCode(err)}
	c.d.mu.Lock()
	c.d.attempts = append(c.d.attempts, a)
	c.d.mu.Unlock()
	if a.Code == 5 && c.d.onBusy != nil {
		c.d.busyOnce.Do(c.d.onBusy)
	}
	return result, err
}

// i3mCode is the extended SQLite code: 0 for success, -1 for any other error.
func i3mCode(err error) int {
	var coded *sqlite.Error
	if errors.As(err, &coded) {
		return coded.Code()
	}
	if err != nil {
		return -1
	}
	return 0
}

func i3mMS(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func i3mCPU() time.Duration {
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func i3mCheck(err error) {
	if err != nil {
		panic(err)
	}
}

// i3mDB opens one warmed connection with the production pragmas and the given
// busy timeout. Checkpoints are off, so the snapshot file never changes.
func i3mDB(path string, timeout int, d *i3mDriver) *sql.DB {
	name := "sqlite"
	if d != nil {
		name = fmt.Sprintf("i3m-%p", d)
		sql.Register(name, d)
	}
	pragmas := strings.Replace(writablePragmas, "busy_timeout(5000)", fmt.Sprintf("busy_timeout(%d)", timeout), 1)
	db, err := sql.Open(name, sqliteFileURI(path, "mode=rw&"+pragmas+"&_pragma=wal_autocheckpoint(0)"))
	i3mCheck(err)
	db.SetMaxOpenConns(1)
	i3mInt(db, "SELECT count(*) FROM usage_source_files")
	return db
}

func i3mInt(db *sql.DB, q string, args ...any) (n int) {
	i3mCheck(db.QueryRow(q, args...).Scan(&n))
	return n
}

func i3mActive(db *sql.DB) int {
	return i3mInt(db, `SELECT count(DISTINCT thread_id) FROM telemetry_observations WHERE thread_id<>'' AND state IN ('pending','otel_owned')`)
}

// i3mLedger digests everything a settlement may change, with the net usage of
// every client, and none of the millions of rows without usage.
func i3mLedger(db *sql.DB) string {
	h := sha256.New()
	for _, q := range []string{
		`SELECT observation_key,thread_id,state,reason FROM telemetry_observations WHERE state IN ('pending','otel_owned','conflict') ORDER BY 1`,
		`SELECT observation_key,event_key FROM telemetry_contributions ORDER BY 1`,
		`SELECT client,session_id,source_kind,model,first_at,last_at,support_entry FROM telemetry_sessions ORDER BY 1,2`,
		`SELECT client,session_id,first_at,last_at FROM usage_sessions ORDER BY 1,2`,
		`SELECT event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens FROM usage_events WHERE source_path>='otel:' AND source_path<'otel;' ORDER BY 1`,
		`SELECT client,count(*),sum(input_tokens),sum(cached_input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_creation_tokens),sum(cache_write_tokens),sum(cache_write_5m_tokens),sum(cache_write_1h_tokens) FROM usage_events GROUP BY 1 ORDER BY 1`,
		`SELECT state,source_count FROM inventory_runs ORDER BY inventory_id`,
	} {
		rows, err := db.Query(q)
		i3mCheck(err)
		columns, _ := rows.Columns()
		values, into := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		for rows.Next() {
			i3mCheck(rows.Scan(into...))
			fmt.Fprintf(h, "%q\n", values)
		}
		i3mCheck(rows.Err())
		rows.Close()
		fmt.Fprintln(h, "--")
	}
	return hex.EncodeToString(h.Sum(nil))
}

func i3mSpace(db *sql.DB, r *i3mResult, at int) {
	r.PageSize = i3mInt(db, "PRAGMA page_size")
	r.Pages[at], r.FreePages[at] = i3mInt(db, "PRAGMA page_count"), i3mInt(db, "PRAGMA freelist_count")
}

func i3mSchema(db *sql.DB) string {
	rows, err := db.Query(`SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema WHERE name<>'i3_writer' ORDER BY 1,2`)
	i3mCheck(err)
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var row [4]string
		i3mCheck(rows.Scan(&row[0], &row[1], &row[2], &row[3]))
		fmt.Fprintf(h, "%q\n", row)
	}
	i3mCheck(rows.Err())
	return hex.EncodeToString(h.Sum(nil))
}

func TestI3MeasureWorker(t *testing.T) {
	spec := os.Getenv("I3_JOB")
	if spec == "" {
		t.Skip("runs only as a child of the measurement")
	}
	var job i3mJob
	i3mCheck(json.Unmarshal([]byte(spec), &job))
	r := i3mWork(job)
	if info, err := os.Stat(job.DB + "-wal"); err == nil {
		r.WALBytes = info.Size()
	}
	raw, err := json.Marshal(r)
	i3mCheck(err)
	i3mCheck(os.WriteFile(job.Out, raw, 0o600))
	os.Exit(0) // closing the last connection would checkpoint the snapshot
}

func i3mWork(job i3mJob) (r i3mResult) {
	ctx := context.Background()
	switch job.Kind {
	case "contended", "solo", "over_budget", "cancel", "reverse_commit":
		i3mSettle(ctx, job, &r)
	case "deferred_517":
		s := i3mDB(job.DB, i3mPeerBudget, nil)
		other := i3mDB(job.DB, 0, nil)
		tx, err := s.Begin()
		i3mCheck(err)
		var n int
		i3mCheck(tx.QueryRow("SELECT count(*) FROM i3_writer").Scan(&n))
		_, err = other.Exec("INSERT INTO i3_writer(note) VALUES('other')")
		i3mCheck(err)
		start := time.Now()
		_, err = tx.Exec("INSERT INTO i3_writer(note) VALUES('stale')")
		r.MS, r.Probe = i3mMS(time.Since(start)), i3mCode(err)
		i3mCheck(tx.Rollback())
		r.TimeoutAfter = i3mInt(s, "PRAGMA busy_timeout")
		r.Markers = i3mInt(other, "SELECT count(*) FROM i3_writer WHERE note='stale'")
	case "crud":
		db := i3mDB(job.DB, i3mPeerBudget, nil)
		r.Ops = map[string]float64{}
		for _, op := range [][2]string{
			{"insert", `WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<500)
 INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
 SELECT printf('i3-crud-%04d',x),'i3',0,0,'',printf('old-%04d',x),printf('019d1234-abcd-7000-8000-%012d',x),'codex','transcript' FROM n`},
			{"update_key", `UPDATE usage_source_files SET session_id='new-'||session_id,thread_id='019e'||substr(thread_id,5) WHERE path>='i3-crud-' AND path<'i3-crud.'`},
			{"update_cursor", `UPDATE usage_source_files SET cursor=cursor+1 WHERE path>='i3-crud-' AND path<'i3-crud.'`},
			{"delete", `DELETE FROM usage_source_files WHERE path>='i3-crud-' AND path<'i3-crud.'`},
		} {
			start := time.Now()
			tx, err := db.Begin()
			i3mCheck(err)
			done, err := tx.Exec(op[1])
			i3mCheck(err)
			i3mCheck(tx.Commit())
			r.Ops[op[0]] = i3mMS(time.Since(start))
			if n, _ := done.RowsAffected(); n != 500 {
				panic(fmt.Sprintf("%s changed %d rows", op[0], n))
			}
		}
	case "schema": // a new state, as this side's binary creates it
		dir := filepath.Dir(job.DB)
		start := time.Now()
		s, err := Open(ctx, dir)
		i3mCheck(err)
		r.MS = i3mMS(time.Since(start))
		r.Schema, r.Version = i3mSchema(s.DB), CurrentSchemaVersion
		i3mCheck(s.Close())
		start = time.Now()
		s, err = Open(ctx, dir)
		i3mCheck(err)
		r.Ops = map[string]float64{"reopen": i3mMS(time.Since(start))}
		i3mCheck(s.Close())
	case "migrate", "upgrade", "rollback":
		db := i3mDB(job.DB, i3mPeerBudget, nil)
		i3mSpace(db, &r, 0)
		steps := migrations
		if job.Kind == "rollback" {
			steps = append(slices.Clone(migrations), migration{version: CurrentSchemaVersion + 1,
				statements: []string{"CREATE INDEX i3_failed ON usage_source_files(session_id)", "SELECT * FROM i3_missing"}})
		}
		start := time.Now()
		err := migrate(ctx, db, steps)
		r.MS = i3mMS(time.Since(start))
		if err != nil {
			r.Err = err.Error()
		}
		i3mSpace(db, &r, 1)
		r.Version, r.Schema = i3mInt(db, "SELECT version FROM schema_metadata"), i3mSchema(db)
	case "checkpoint": // the only job that may change its snapshot
		db := i3mDB(job.DB, i3mPeerBudget, nil)
		i3mCheck(migrate(ctx, db, migrations))
		if info, err := os.Stat(job.DB + "-wal"); err == nil {
			r.Ops = map[string]float64{"wal_bytes_before": float64(info.Size())}
		}
		start := time.Now()
		var state [3]int
		i3mCheck(db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&state[0], &state[1], &state[2]))
		r.MS, r.Probe = i3mMS(time.Since(start)), state[0]
	default:
		panic("unknown job " + job.Kind)
	}
	return r
}

// i3mSettle runs one SettleTelemetry, and in every kind but solo one second
// writer that enters through the production reservation. The probe finds the
// lock held at the first inventory read and only then wakes that writer, so its
// own first attempt must be refused as well.
func i3mSettle(ctx context.Context, job i3mJob, r *i3mResult) {
	now, err := time.Parse(time.RFC3339, job.Now)
	i3mCheck(err)
	base := time.Now()
	d := &i3mDriver{base: base, reserve: i3mSettleReserve}
	w := &i3mDriver{base: base, reserve: i3mSourceReserve}
	if job.Trace {
		d.trace = map[string]*i3mStatement{}
	}
	s := &Store{DB: i3mDB(job.DB, i3mPeerBudget, d)}
	waiter, probe, reader := i3mDB(job.DB, job.WaitMS, w), i3mDB(job.DB, 0, nil), i3mDB(job.DB, i3mPeerBudget, nil)
	r.ActivePre = i3mActive(reader)
	marker := func() (int64, error) { // the second writer
		tx, release, err := beginReservedWrite(ctx, waiter, i3mSourceReserve)
		returned := int64(time.Since(base))
		if err != nil {
			return returned, err
		}
		r.Acquired = true
		defer release()
		if _, err = tx.Exec("INSERT INTO i3_writer(note) VALUES('waited')"); err != nil {
			return returned, err
		}
		err = tx.Commit()
		r.Committed = err == nil
		return returned, err
	}
	wake, done := make(chan struct{}), make(chan struct{})
	var stopped int64 // when the wait was canceled
	switch job.Kind {
	case "solo":
		close(done)
	case "reverse_commit": // the other writer holds the lock first
		held, release, err := beginReservedWrite(ctx, waiter, i3mSourceReserve)
		i3mCheck(err)
		_, err = held.Exec("INSERT INTO i3_writer(note) VALUES('waited')")
		i3mCheck(err)
		d.onBusy = func() {
			r.Committed = held.Commit() == nil
			release()
		}
		close(done)
	default:
		if job.Kind == "cancel" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			w.onBusy = func() {
				time.AfterFunc(20*time.Millisecond, func() { stopped = int64(time.Since(base)); cancel() })
			}
		}
		go func() {
			defer close(done)
			<-wake
			returned, err := marker()
			if err != nil {
				r.WaitErr = err.Error()
				if stopped == 0 && len(w.attempts) > 0 {
					stopped = w.attempts[0].Start + int64(job.WaitMS)*int64(time.Millisecond)
				}
				r.ReturnMS = float64(returned-stopped) / 1e6
			}
		}()
		d.onRead = func() {
			_, err := probe.Exec(i3mSourceReserve)
			r.Probe = i3mCode(err)
			close(wake)
			if job.Kind != "contended" { // hold the lock past the wait
				<-done
			}
		}
	}
	cpu, start := i3mCPU(), time.Now()
	r.Settle, err = s.SettleTelemetry(context.Background(), now, i3mSettleAfter)
	r.MS, r.CPUMS = i3mMS(time.Since(start)), i3mMS(i3mCPU()-cpu)
	if err != nil {
		r.Err = err.Error()
	}
	select {
	case <-done:
	case <-time.After(20 * time.Minute):
		panic("the second writer never returned")
	}
	if n := len(d.attempts); n > 0 && d.attempts[n-1].Code == 0 {
		r.HoldMS = float64(d.commit-d.attempts[n-1].End) / 1e6
	}
	r.Attempts = w.attempts
	if job.Kind == "reverse_commit" {
		r.Attempts = d.attempts
	}
	if n := len(r.Attempts); n > 0 && r.Attempts[n-1].Code == 0 {
		r.WaitMS = float64(r.Attempts[n-1].End-r.Attempts[0].Start) / 1e6
	}
	r.TimeoutAfter = i3mInt(waiter, "PRAGMA busy_timeout")
	r.Markers = i3mInt(reader, "SELECT count(*) FROM i3_writer WHERE note='waited'")
	if job.Kind == "over_budget" || job.Kind == "cancel" { // the pool still works afterwards
		if r.Markers != 0 || r.Acquired {
			panic("a refused writer changed the database")
		}
		ctx = context.Background()
		_, err := marker()
		i3mCheck(err)
		r.Acquired, r.Committed, r.Recovered = false, false, i3mInt(reader, "SELECT count(*) FROM i3_writer WHERE note='waited'") == 1
	}
	r.ActivePost, r.Ledger = i3mActive(reader), i3mLedger(reader)
	for q, st := range d.trace {
		if !strings.Contains(q, "TEMP") && !strings.HasPrefix(strings.TrimSpace(q), "PRAGMA") {
			args := make([]any, len(st.args))
			for i, a := range st.args {
				args[i] = a.Value
			}
			rows, err := reader.Query("EXPLAIN QUERY PLAN "+q, args...)
			i3mCheck(err)
			for rows.Next() {
				var id, parent, unused int
				var detail string
				i3mCheck(rows.Scan(&id, &parent, &unused, &detail))
				st.Plan = append(st.Plan, detail)
			}
			rows.Close()
		}
		r.Plans = append(r.Plans, *st)
	}
	slices.SortFunc(r.Plans, func(a, b i3mStatement) int { return cmp.Compare(b.MS, a.MS) })
}

// ---- driver ----

type i3mRun struct {
	t        *testing.T
	m        i3mManifest
	out      string
	root     string
	repo     string
	profile  string
	pairs    int
	warmup   int
	raw      *os.File
	stamps   map[string]string
	polluted map[string][]string // case -> runs without spare processors
	host     *i3mHost
	rows     []i3mResult
	holds    int
	since    time.Time
	release  func() // gives the machine back, nil while others have it
	resumed  bool   // nothing of this process has warmed the file cache yet
}

func i3mEnvInt(t *testing.T, name string) int {
	t.Helper()
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n < 0 {
		t.Fatalf("%s must be a count", name)
	}
	return n
}

func i3mSHA(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("input: %v", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// i3mSources digests every production input of the build.
func i3mSources(t *testing.T, repo string) string {
	t.Helper()
	h := sha256.New()
	for _, top := range []string{"cmd", "internal", "go.mod", "go.sum"} {
		err := filepath.WalkDir(filepath.Join(repo, top), func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !e.Type().IsRegular() || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			name, _ := filepath.Rel(repo, path)
			fmt.Fprintf(h, "%s  %s\n", i3mSHA(t, path), name)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *i3mRun) command(dir, name string, args ...string) string {
	m.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		m.t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// i3mStart validates the environment and builds both workers. part names the
// private output directory of one entry, which must not exist yet.
func i3mStart(t *testing.T, part string) *i3mRun {
	t.Helper()
	if os.Getenv("I3_MEASURE") != "1" {
		t.Skip("set I3_MEASURE=1, I3_MANIFEST and I3_OUT")
	}
	if runtime.GOOS != "darwin" {
		t.Fatal("the measurement needs the macOS sandbox and file clones")
	}
	m := &i3mRun{t: t, out: os.Getenv("I3_OUT"), stamps: map[string]string{}, polluted: map[string][]string{}}
	raw, err := os.ReadFile(os.Getenv("I3_MANIFEST"))
	if err != nil {
		t.Fatalf("I3_MANIFEST: %v", err)
	}
	if err := json.Unmarshal(raw, &m.m); err != nil || m.m.Format != i3mFormat {
		t.Fatalf("I3_MANIFEST: format %q, err %v", m.m.Format, err)
	}
	m.pairs, m.warmup = i3mEnvInt(t, "I3_PAIRS"), i3mEnvInt(t, "I3_WARMUP")
	m.prepare(part)
	if m.m.Go != runtime.Version() || m.m.SQLite != i3mSQLite(t) || m.m.Schema != CurrentSchemaVersion {
		t.Fatalf("manifest is for %s, SQLite %s, schema %d; this is %s, %s, %d", m.m.Go, m.m.SQLite, m.m.Schema, runtime.Version(), i3mSQLite(t), CurrentSchemaVersion)
	}
	if got := i3mSources(t, m.repo); got != m.m.Candidate {
		t.Fatalf("the production sources are %s, the manifest names %s: write a new manifest", got, m.m.Candidate)
	}
	slot := i3mTake(t, "I3_SLOT")
	m.build()
	slot()
	file, err := os.OpenFile(filepath.Join(m.out, "raw.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	m.raw, m.host = file, i3mWatch(t)
	m.write("environment.json", map[string]any{
		"manifest_sha256": i3mSHA(t, os.Getenv("I3_MANIFEST")), "manifest": m.m, "pairs": m.pairs, "warmup": m.warmup, "exclusive": os.Getenv("I3_EXCLUSIVE"), "cases": os.Getenv("I3_CASES"),
		"head": m.command(m.repo, "git", "rev-parse", "HEAD"), "go": runtime.Version(), "cpus": runtime.NumCPU(),
		"os":      m.command("/", "/usr/bin/sw_vers", "-productVersion"),
		"model":   m.command("/", "/usr/sbin/sysctl", "-n", "hw.model", "machdep.cpu.brand_string", "hw.memsize"),
		"power":   m.command("/", "/usr/bin/pmset", "-g", "batt"),
		"pragmas": writablePragmas + "&wal_autocheckpoint(0), WAL, snapshot checkpointed before every sample",
		"workers": map[string]string{"control": i3mSHA(t, m.binary("control")), "candidate": i3mSHA(t, m.binary("candidate"))},
	})
	return m
}

func i3mSQLite(t *testing.T) string {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version string
	if err := db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func (m *i3mRun) prepare(part string) {
	m.t.Helper()
	if !filepath.IsAbs(m.out) {
		m.t.Fatal("I3_OUT must be an absolute private directory")
	}
	info, err := os.Stat(m.out)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		m.t.Fatalf("I3_OUT must be an existing directory with mode 0700: %v", err)
	}
	m.out = filepath.Join(m.out, part)
	if err := os.Mkdir(m.out, 0o700); err != nil {
		m.t.Fatalf("I3_OUT already holds a run: %v", err)
	}
	m.repo, err = filepath.Abs("../..")
	if err != nil {
		m.t.Fatal(err)
	}
	account, err := user.Current()
	if err != nil {
		m.t.Fatal(err)
	}
	m.root, err = filepath.EvalSymlinks(m.t.TempDir())
	if err != nil || strings.HasPrefix(m.root, account.HomeDir+"/") {
		m.t.Fatalf("the work directory must be outside the account: %s %v", m.root, err)
	}
	for _, dir := range []string{"home", "tmp", "bin"} {
		if err := os.Mkdir(filepath.Join(m.root, dir), 0o700); err != nil {
			m.t.Fatal(err)
		}
	}
	m.profile = fmt.Sprintf(`(version 1)(allow default)(deny network*)(deny file-read* file-write* (subpath %q))`, account.HomeDir)
}

func (m *i3mRun) binary(side string) string { return filepath.Join(m.root, "bin", side+".test") }

// build compiles this file against the control commit and against this tree.
func (m *i3mRun) build() {
	t := m.t
	t.Helper()
	if tree := m.command(m.repo, "git", "rev-parse", m.m.ControlCommit+"^{tree}"); tree != m.m.ControlTree {
		t.Fatalf("control tree %s, manifest %s", tree, m.m.ControlTree)
	}
	control := filepath.Join(m.root, "control")
	if err := os.Mkdir(control, 0o700); err != nil {
		t.Fatal(err)
	}
	m.command(m.repo, "git", "archive", "--format=tar", "-o", control+".tar", m.m.ControlCommit)
	m.command(m.root, "/usr/bin/tar", "-xf", control+".tar", "-C", control)
	file := filepath.Join("internal", "store", "i3_measure_test.go")
	source, err := os.ReadFile(filepath.Join(m.repo, file))
	if err == nil {
		err = os.WriteFile(filepath.Join(control, file), source, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	for side, dir := range map[string]string{"control": control, "candidate": m.repo} {
		m.command(dir, "go", "test", "-mod=vendor", "-buildvcs=false", "-c", "-o", m.binary(side), "./internal/store")
	}
}

func (m *i3mRun) write(name string, value any) {
	m.t.Helper()
	raw, err := json.MarshalIndent(value, "", " ")
	if err == nil {
		err = os.WriteFile(filepath.Join(m.out, name), append(raw, '\n'), 0o600)
	}
	if err != nil {
		m.t.Fatal(err)
	}
}

// cases returns the loads I3_CASES names, all of which the manifest must have.
func (m *i3mRun) cases() []i3mCase {
	m.t.Helper()
	var out []i3mCase
	for name := range strings.SplitSeq(os.Getenv("I3_CASES"), ",") {
		i := slices.IndexFunc(m.m.Cases, func(c i3mCase) bool { return c.Name == name })
		if i < 0 {
			m.t.Fatalf("I3_CASES: the manifest has no case %q", name)
		}
		out = append(out, m.m.Cases[i])
	}
	return out
}

func (m *i3mRun) stamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		m.t.Fatal(err)
	}
	return fmt.Sprint(info.Size(), info.ModTime().UnixNano())
}

// i3mHost samples the processors once a second. The worker needs one of them;
// the load average of a desktop says little about whether it gets one.
type i3mHost struct {
	mu   sync.Mutex
	at   []time.Time
	idle []float64
	load float64
}

func i3mWatch(t *testing.T) *i3mHost {
	t.Helper()
	h := &i3mHost{}
	cmd := exec.Command("/usr/sbin/iostat", "-n", "0", "-w", "1")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done; _ = cmd.Wait() })
	go func() {
		defer close(done)
		first := true // it covers the time since boot
		for lines := bufio.NewScanner(out); lines.Scan(); {
			var user, system, idle, load float64
			if n, _ := fmt.Sscan(lines.Text(), &user, &system, &idle, &load); n != 4 {
				continue
			}
			h.mu.Lock()
			if h.load = load; !first {
				h.at, h.idle = append(h.at, time.Now()), append(h.idle, idle)
			}
			first = false
			h.mu.Unlock()
		}
	}()
	return h
}

// since is the mean idle share from three seconds before start until now, or
// zero when nothing was sampled.
func (h *i3mHost) since(start time.Time) (idle, load float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for i := len(h.at) - 1; i >= 0 && h.at[i].After(start.Add(-3*time.Second)); i-- {
		idle, n = idle+h.idle[i], n+1
	}
	return idle / float64(max(n, 1)), h.load
}

// i3mTake runs the command prefix in the variable name, which takes a slot of
// the machine or all of it for its arguments, and returns once it has.
func i3mTake(t *testing.T, name string) (release func()) {
	t.Helper()
	prefix := strings.Fields(os.Getenv(name))
	if len(prefix) == 0 {
		return func() {}
	}
	cmd := exec.Command(prefix[0], append(prefix[1:], "/bin/sh", "-c", "echo held; exec cat >/dev/null")...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() { once.Do(func() { in.Close(); _ = cmd.Wait() }) }
	t.Cleanup(release)
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("%s: %q %v", name, line, err)
	}
	return release
}

// take gets the whole machine (I3_EXCLUSIVE) and give returns it.
func (m *i3mRun) take() {
	m.t.Helper()
	m.release = i3mTake(m.t, "I3_EXCLUSIVE")
	m.holds, m.since = m.holds+1, time.Now()
	m.t.Logf("hold %d starts %s", m.holds, m.since.UTC().Format(time.RFC3339))
}

func (m *i3mRun) give() {
	m.release()
	m.release = nil
	m.t.Logf("hold %d ends after %s", m.holds, time.Since(m.since).Round(time.Second))
}

// turn lets others work between two pairs. All that outlives a sample is the
// file cache, so what the next pair reads is read again, followed by one run
// that is recorded and not judged.
func (m *i3mRun) turn(caseName, phase string, job i3mJob) {
	m.t.Helper()
	switch {
	case m.release == nil:
		return
	case m.resumed:
		m.resumed = false
	case os.Getenv("I3_EXCLUSIVE") == "" || time.Since(m.since) < i3mHold:
		return
	default:
		m.give()
		m.take()
	}
	for _, path := range []string{job.DB, m.binary("control"), m.binary("candidate")} {
		f, err := os.Open(path)
		if err == nil {
			_, err = io.Copy(io.Discard, f)
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			m.t.Fatal(err)
		}
	}
	m.quiet()
	m.run("candidate", caseName, phase, 1-m.holds, 0, job)
}

// quiet waits for the machine, never for a result: a round starts only with
// spare processors, and one that ran without them pollutes its whole case.
func (m *i3mRun) quiet() {
	for start := time.Now(); time.Since(start) < 30*time.Minute; {
		time.Sleep(time.Second)
		if idle, _ := m.host.since(time.Now()); idle >= m.m.MinIdle {
			return
		}
	}
	m.t.Fatalf("less than %.0f%% of the processors idle for half an hour; nothing was measured from here", m.m.MinIdle)
}

// run executes one job in a fresh process on a restored snapshot.
func (m *i3mRun) run(side, caseName, phase string, round, order int, job i3mJob) i3mResult {
	m.t.Helper()
	if want, ok := m.stamps[job.DB]; ok {
		for _, suffix := range []string{"-wal", "-shm"} {
			if err := os.Remove(job.DB + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				m.t.Fatal(err)
			}
		}
		if got := m.stamp(job.DB); got != want {
			m.t.Fatalf("snapshot %s changed from %s to %s", job.DB, want, got)
		}
	}
	job.Out = filepath.Join(m.root, "result.json")
	_ = os.Remove(job.Out)
	spec, err := json.Marshal(job)
	if err != nil {
		m.t.Fatal(err)
	}
	at := time.Now()
	cmd := exec.Command("/usr/bin/sandbox-exec", "-p", m.profile, m.binary(side), "-test.run", "^TestI3MeasureWorker$", "-test.timeout", "30m")
	cmd.Dir = filepath.Join(m.root, "tmp")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "TZ=UTC", "LC_ALL=C", "HOME=" + filepath.Join(m.root, "home"), "TMPDIR=" + cmd.Dir, "I3_JOB=" + string(spec)}
	log, err := cmd.CombinedOutput()
	raw, readErr := os.ReadFile(job.Out)
	var r i3mResult
	if err != nil || readErr != nil || json.Unmarshal(raw, &r) != nil {
		m.t.Fatalf("%s %s %s: %v %v\n%s", side, caseName, job.Kind, err, readErr, log)
	}
	r.Case, r.Kind, r.Phase, r.Side, r.Round, r.Order = caseName, job.Kind, phase, side, round, order
	r.At = at.UTC().Format(time.RFC3339)
	r.Idle, r.Load1 = m.host.since(at)
	r.Hold = m.holds
	m.keep(r)
	line, err := json.Marshal(r)
	if err == nil {
		_, err = m.raw.Write(append(line, '\n'))
	}
	if err != nil {
		m.t.Fatal(err)
	}
	return r
}

// keep records a sample and whether the machine was busy during it.
func (m *i3mRun) keep(r i3mResult) {
	m.rows = append(m.rows, r)
	if r.Round > 0 && r.Idle < m.m.MinIdle {
		m.polluted[r.Case] = append(m.polluted[r.Case], fmt.Sprintf("%s round %d %s %.0f%% idle", r.Phase, r.Round, r.Side, r.Idle))
	}
}

// sides counts the samples of one round.
func (m *i3mRun) sides(caseName, phase, kind string, round int) (n int) {
	for _, r := range m.rows {
		if r.Case == caseName && r.Phase == phase && r.Kind == kind && r.Round == round {
			n++
		}
	}
	return n
}

// read keeps the samples of a raw.jsonl whose environment.json names this
// manifest.
func (m *i3mRun) read(path string) {
	m.t.Helper()
	var made struct {
		Manifest string `json:"manifest_sha256"`
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "environment.json"))
	if err == nil {
		err = json.Unmarshal(raw, &made)
	}
	if sum := i3mSHA(m.t, os.Getenv("I3_MANIFEST")); err != nil || made.Manifest != sum {
		m.t.Fatalf("the samples belong to manifest %q, not %s; err %v", made.Manifest, sum, err)
	}
	f, err := os.Open(path)
	if err != nil {
		m.t.Fatal(err)
	}
	defer f.Close()
	for in := json.NewDecoder(f); ; {
		var r i3mResult
		if err := in.Decode(&r); errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			m.t.Fatal(err)
		}
		m.keep(r)
	}
}

// resume continues an interrupted settlement run: I3_RESUME is its raw.jsonl.
// A round that lacks a side is measured again, whatever its one sample said;
// every complete round stays.
func (m *i3mRun) resume(path string) {
	m.t.Helper()
	m.read(path)
	var rows []i3mResult
	for _, r := range m.rows {
		if (r.Kind == "contended" || r.Kind == "solo") && (r.Round < 0 || m.sides(r.Case, r.Phase, r.Kind, r.Round) == 2) {
			rows = append(rows, r)
		}
	}
	m.rows, m.polluted, m.resumed = nil, map[string][]string{}, len(rows) != 0
	for _, r := range rows {
		m.keep(r)
		m.holds = max(m.holds, r.Hold)
		line, err := json.Marshal(r)
		if err == nil {
			_, err = m.raw.Write(append(line, '\n'))
		}
		if err != nil {
			m.t.Fatal(err)
		}
	}
	m.t.Logf("resumed with %d samples of %s", len(rows), path)
}

// pair runs both sides of one round, alternating which one goes first.
func (m *i3mRun) pair(caseName, phase string, round int, job i3mJob) map[string]i3mResult {
	m.t.Helper()
	if m.sides(caseName, phase, job.Kind, round) == 2 {
		return nil // measured before an interruption
	}
	m.turn(caseName, phase, job)
	m.quiet()
	sides := []string{"control", "candidate"}
	if round%2 == 1 {
		slices.Reverse(sides)
	}
	out := map[string]i3mResult{}
	for i, side := range sides {
		r := m.run(side, caseName, phase, round, i, job)
		out[side] = r
	}
	return out
}

// ---- snapshots ----

func (m *i3mRun) clone(from, to string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		m.t.Fatal(err)
	}
	m.command("/", "/bin/cp", "-c", from, to)
	m.command("/", "/usr/bin/chflags", "nouchg", to)
	if err := os.Chmod(to, 0o600); err != nil {
		m.t.Fatal(err)
	}
}

// seal checkpoints a snapshot completely and records its file.
func (m *i3mRun) seal(db *sql.DB, path string) string {
	m.t.Helper()
	var busy, log, moved int
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &moved); err != nil || busy != 0 {
		m.t.Fatalf("checkpoint %s: busy=%d err=%v", path, busy, err)
	}
	if err := db.Close(); err != nil {
		m.t.Fatal(err)
	}
	m.stamps[path] = m.stamp(path)
	return path
}

// i3mRewind returns the counted observations of the corpus to the state before
// their first settlement. It removes only what a settlement writes.
const i3mRewind = `DELETE FROM usage_events WHERE event_key IN (SELECT event_key FROM telemetry_contributions);
DELETE FROM usage_sessions WHERE client='codex' AND session_id IN (SELECT session_id FROM telemetry_sessions)
 AND NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.client='codex' AND e.session_id=usage_sessions.session_id);
DELETE FROM telemetry_contributions;
DELETE FROM telemetry_sessions;
UPDATE telemetry_observations SET state='pending',reason='ownership_not_settled' WHERE state='otel_owned';
UPDATE inventory_runs SET state='complete' WHERE state='update_pending'`

func (m *i3mRun) open(path string) *sql.DB {
	m.t.Helper()
	db, err := sql.Open("sqlite", sqliteFileURI(path, "mode=rw&"+writablePragmas))
	if err != nil {
		m.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func (m *i3mRun) exec(db *sql.DB, q string, args ...any) {
	m.t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		m.t.Fatalf("%v\n%s", err, q)
	}
}

// published clones the sealed corpus and folds its WAL in, still in the schema
// it was published with.
func (m *i3mRun) published() string {
	m.t.Helper()
	path := filepath.Join(m.root, "published", "agentdeck.sqlite3")
	for _, input := range [][2]string{{m.m.Corpus.Core, m.m.Corpus.CoreSHA256}, {m.m.Corpus.WAL, m.m.Corpus.WALSHA256}} {
		if got := i3mSHA(m.t, input[0]); got != input[1] {
			m.t.Fatalf("%s is %s, the manifest names %s", input[0], got, input[1])
		}
	}
	m.clone(m.m.Corpus.Core, path)
	m.clone(m.m.Corpus.WAL, path+"-wal")
	return m.seal(m.open(path), path)
}

// unsettled builds the state before the first settlement of one case.
func (m *i3mRun) unsettled(c i3mCase) string {
	m.t.Helper()
	dir := filepath.Join(m.root, c.Name, "unsettled")
	path := filepath.Join(dir, "agentdeck.sqlite3")
	var db *sql.DB
	if c.Name == i3mFrozen {
		m.clone(m.published(), path)
		db = m.open(path)
		if err := migrate(m.t.Context(), db, migrations); err != nil {
			m.t.Fatal(err)
		}
		m.exec(db, i3mRewind)
		// Settlement looks at the file system only for a fact path without a
		// source row. The corpus has none; refuse to touch anything otherwise.
		if n := i3mInt(db, "SELECT count(*) FROM ("+orphanCodexFactPathsSQL+")"); n != 0 {
			m.t.Fatalf("%d fact paths have no source; a settlement would look for their files", n)
		}
	} else {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			m.t.Fatal(err)
		}
		s, err := Open(m.t.Context(), dir)
		if err != nil {
			m.t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			m.t.Fatal(err)
		}
		db = m.open(path)
		m.fill(db, c)
	}
	m.exec(db, "CREATE TABLE i3_writer(id INTEGER PRIMARY KEY, note TEXT NOT NULL)")
	if active, ledger := i3mActive(db), i3mLedger(db); c.Unsettled != "" && (active != c.Active || ledger != c.Unsettled) {
		m.t.Fatalf("%s: %d active threads, ledger %s; the manifest names %d, %s", c.Name, active, ledger, c.Active, c.Unsettled)
	}
	return m.seal(db, path)
}

// fill writes the synthetic load in one transaction.
func (m *i3mRun) fill(db *sql.DB, c i3mCase) {
	m.t.Helper()
	tx, err := db.Begin()
	if err != nil {
		m.t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		m.t.Helper()
		if _, err := tx.Exec(q, args...); err != nil {
			m.t.Fatalf("%v\n%s", err, q)
		}
	}
	const count = `WITH RECURSIVE n(i) AS (SELECT 0 WHERE ?1>0 UNION ALL SELECT i+1 FROM n WHERE i+1<?1) `
	left := c.Sources
	for k, mix := range i3mMix {
		sources := left
		if k < len(i3mMix)-1 {
			sources = (c.Sources*mix.sources + i3mCorpusSources/2) / i3mCorpusSources
		}
		left -= sources
		events := (c.Sources*mix.events + i3mCorpusSources/2) / i3mCorpusSources
		// Two Codex threads share a billing session; every other client has a
		// session of its own and no thread.
		exec(count+`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
 SELECT printf('/i3/%s/%08d.jsonl',?2,i),printf('i3-%s-%08d',?2,i),65536,65536,'',
  CASE WHEN ?2='codex' THEN printf('019b1234-0000-7000-8000-%012d',i/2*2) ELSE printf('019c%04d-0000-7000-8000-%012d',?3,i) END,
  CASE WHEN ?2='codex' THEN printf('019b1234-0000-7000-8000-%012d',i) ELSE '' END,?2,'transcript' FROM n`, sources, mix.client, k)
		// A little over half of the Codex events are native responses.
		exec(count+`, e(i,s,h,r) AS (SELECT i,i*?2/?1,printf('%08x%08x%08x%08x',i*2654435761%4294967296,i*40503%4294967296,i,i*69069%4294967296),?3='codex' AND i%100<53 FROM n)
 INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,source_path,source_offset)
 SELECT CASE WHEN r THEN 'codex:response:'||h||h||':execution:'||f.thread_id ELSE ?3||':'||f.session_id||':'||h||h END,
  ?3,f.session_id,'turn-'||h,strftime('%Y-%m-%dT%H:%M:%SZ',1785000000+i*20,'unixepoch'),'i3-model',1000+i%9000,900,100+i%700,0,f.path,i*997
 FROM e JOIN usage_source_files f ON f.path=printf('/i3/%s/%08d.jsonl',?3,s)`, events, sources, mix.client)
	}
	exec(`INSERT INTO usage_request_facts(event_key,facts_json) SELECT event_key,CASE WHEN event_key GLOB 'codex:response:*'
 THEN json_object('source','codex_jsonl','producer_version','0.169.0','codex_rollout',json_object('scope','execution','measured',json('true'),'representations',
  json_array(json_object('Source',source_path,'Offset',source_offset,'Kind','execution','Thread',substr(event_key,-36)))))
 ELSE json_object('source',client||'_jsonl','producer_version','0.169.0','observed_at',event_at,'association','last_usage_matches_admitted_counts',
  'input_tokens',input_tokens,'cached_read_tokens',cached_input_tokens,'cache_write_tokens',0,'output_tokens',output_tokens) END FROM usage_events`)
	exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at) SELECT client,session_id,min(event_at),max(event_at) FROM usage_events GROUP BY 1,2`)
	exec(count+`INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 SELECT printf('i3-observation-%06d',i),'receiver','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','2026-10-01T12:00:00Z','','2026-10-01T12:00:00Z','i3-model','','','',
  printf('019a1234-abcd-7000-8000-%012d',i),'',13,3,7,0,1,'codex_exec/0.169.0/codex_exec/sse','pending','ownership_not_settled' FROM n`, c.Active)
	exec(`INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('i3',1,'2026-10-02T00:00:00Z',?,'complete')`, c.Sources)
	exec(`INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,committed_end,state) SELECT 'i3',path,identity,size,size,'complete' FROM usage_source_files`)
	exec(`INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'i3')`)
	if err := tx.Commit(); err != nil {
		m.t.Fatal(err)
	}
}

// converged settles a copy once; every repeated settlement starts from it.
func (m *i3mRun) converged(c *i3mCase, unsettled string) string {
	m.t.Helper()
	path := filepath.Join(m.root, c.Name, "converged", "agentdeck.sqlite3")
	m.clone(unsettled, path)
	db := m.open(path)
	now, err := time.Parse(time.RFC3339, c.Now)
	if err != nil {
		m.t.Fatal(err)
	}
	got, err := (&Store{DB: db}).SettleTelemetry(m.t.Context(), now, i3mSettleAfter)
	if err != nil || got.Owned == 0 || got.Owned != got.Restored || got.Retracted != 0 {
		m.t.Fatalf("%s: first settlement %+v, %v", c.Name, got, err)
	}
	active, ledger := i3mActive(db), i3mLedger(db)
	if c.Converged != "" && (active != c.RepeatActive || ledger != c.Converged) {
		m.t.Fatalf("%s: settled to %d threads, ledger %s; the manifest names %d, %s", c.Name, active, ledger, c.RepeatActive, c.Converged)
	}
	c.RepeatActive, c.Converged = active, ledger
	return m.seal(db, path)
}

// ---- statistics and gates ----

type i3mStat struct {
	N      int     `json:"n"`
	Median float64 `json:"median"`
	P90    float64 `json:"p90"` // nearest rank
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

func i3mStats(values []float64) (s i3mStat) {
	if len(values) == 0 {
		return s
	}
	v := slices.Sorted(slices.Values(values))
	n := len(v)
	return i3mStat{n, (v[(n-1)/2] + v[n/2]) / 2, v[int(math.Ceil(0.9*float64(n)))-1], v[0], v[n-1]}
}

type i3mGate struct {
	Case      string  `json:"case"`
	Metric    string  `json:"metric"`
	Rule      string  `json:"rule"`
	Control   i3mStat `json:"control"`
	Candidate i3mStat `json:"candidate"`
	Verdict   string  `json:"verdict"` // met, not met, no conclusion
	Why       string  `json:"why,omitempty"`
}

// i3mPolluted withdraws every verdict of a case that ran on a busy machine.
func i3mPolluted(gates []i3mGate, polluted map[string][]string) {
	for i := range gates {
		if bad := polluted[gates[i].Case]; len(bad) != 0 {
			gates[i].Verdict, gates[i].Why = "no conclusion", "the machine was busy: "+strings.Join(bad, "; ")
		}
	}
}

// conclude writes the gates and fails the entry for every one that is not met.
func (m *i3mRun) conclude(gates []i3mGate) {
	m.t.Helper()
	i3mPolluted(gates, m.polluted)
	for _, g := range gates {
		line := fmt.Sprintf("%-10s %-22s control %8.1f / %8.1f  candidate %8.1f / %8.1f (n=%d, median / p90)  %s: %s %s",
			g.Case, g.Metric, g.Control.Median, g.Control.P90, g.Candidate.Median, g.Candidate.P90, g.Candidate.N, g.Rule, g.Verdict, g.Why)
		if g.Verdict == "met" {
			m.t.Log(line)
		} else {
			m.t.Error(line)
		}
	}
	m.write("gates.json", gates)
}

// i3mJudge applies one approved gate to paired samples in milliseconds.
func i3mJudge(caseName, metric, rule string, control, candidate []float64, errs []string) i3mGate {
	g := i3mGate{Case: caseName, Metric: metric, Rule: rule, Control: i3mStats(control), Candidate: i3mStats(candidate), Verdict: "not met"}
	c, n := g.Control, g.Candidate
	within := func(limit float64, share float64, a, b float64) bool { return b-a <= max(limit, share*a) }
	ok := false
	switch rule {
	case "median -20%, p90 guard":
		ok = n.Median <= 0.8*c.Median && within(10, 0.1, c.P90, n.P90)
	case "median and p90 guard":
		ok = within(10, 0.1, c.Median, n.Median) && within(10, 0.1, c.P90, n.P90)
	case "median +max(5 ms, 25%)":
		ok = within(5, 0.25, c.Median, n.Median)
	case "median 500 ms, p90 1000 ms":
		ok = n.Median <= 500 && n.P90 <= 1000
	}
	if ok {
		g.Verdict = "met"
	}
	if len(errs) != 0 {
		g.Verdict, g.Why = "not met", strings.Join(errs, "; ")
	}
	if len(control) < i3mMinPairs || len(candidate) != len(control) {
		g.Verdict, g.Why = "no conclusion", fmt.Sprintf("%d of %d pairs are valid; %s", len(control), i3mMinPairs, strings.Join(errs, "; "))
	}
	return g
}

// ---- entries ----

func i3mMeasureSettlement(t *testing.T) {
	m := i3mStart(t, "settlement")
	if path := os.Getenv("I3_RESUME"); path != "" {
		m.resume(path)
	}
	var gates []i3mGate
	cases := m.cases()
	for i := range cases {
		c := &cases[i]
		slot := i3mTake(t, "I3_SLOT")
		first := m.unsettled(*c)
		snapshots := map[string]string{"first": first, "repeat": m.converged(c, first)}
		slot()
		m.take()
		for _, phase := range []string{"first", "repeat"} {
			job := i3mJob{Kind: "contended", DB: snapshots[phase], Now: c.Now, WaitMS: m.m.WaitMS}
			for round := 1 - m.warmup; round <= m.pairs; round++ {
				job.Trace = round <= 0
				m.pair(c.Name, phase, round, job)
			}
			job.Kind, job.Trace = "solo", false
			for round := 1; round <= m.solo(phase); round++ {
				m.pair(c.Name, phase, round, job)
			}
		}
		m.give()
		gates = append(gates, m.settled(*c)...)
	}
	m.controls(cases)
	m.conclude(gates)
}

// solo is how many pairs run without a second writer. They are only reported,
// and the first settlement of the control can take minutes.
func (m *i3mRun) solo(phase string) int {
	if phase == "first" {
		return m.m.SoloPairs
	}
	return m.pairs
}

// settled judges the recorded samples of one load.
func (m *i3mRun) settled(c i3mCase) (gates []i3mGate) {
	m.t.Helper()
	rule := "median -20%, p90 guard"
	if c.Active == 3 {
		rule = "median and p90 guard"
	}
	for _, phase := range []string{"first", "repeat"} {
		settle, wait, errs := map[string][]float64{}, map[string][]float64{}, []string(nil)
		rounds, solo := map[int]map[string]i3mResult{}, 0
		for _, r := range m.rows {
			switch {
			case r.Case != c.Name || r.Phase != phase:
			case r.Kind == "solo":
				if r.Err != "" || r.Ledger != c.Converged {
					m.t.Errorf("%s %s without a second writer, %s: %q ledger %s", c.Name, phase, r.Side, r.Err, r.Ledger)
				}
				if r.Round > 0 {
					solo++
				}
			case r.Kind == "contended":
				if bad := m.invalid(c, phase, r); bad != "" {
					errs = append(errs, fmt.Sprintf("round %d %s: %s", r.Round, r.Side, bad))
				} else if r.Round > 0 {
					if _, twice := rounds[r.Round][r.Side]; twice {
						errs = append(errs, fmt.Sprintf("round %d %s ran twice", r.Round, r.Side))
					}
					if rounds[r.Round] == nil {
						rounds[r.Round] = map[string]i3mResult{}
					}
					rounds[r.Round][r.Side] = r
				}
			}
		}
		if solo != 2*m.solo(phase) {
			m.t.Errorf("%s %s: %d samples without a second writer, want %d", c.Name, phase, solo, 2*m.solo(phase))
		}
		for _, got := range rounds {
			if len(got) != 2 {
				continue // the pair is not valid
			}
			for side, r := range got {
				settle[side], wait[side] = append(settle[side], r.MS), append(wait[side], r.WaitMS)
			}
		}
		gates = append(gates, i3mJudge(c.Name, phase+" settlement", rule, settle["control"], settle["candidate"], errs),
			i3mJudge(c.Name, phase+" writer wait", rule, wait["control"], wait["candidate"], errs))
	}
	return gates
}

// controls proves what the samples rely on. They need one small load, the
// smallest of the manifest, and are judged by behavior, not time.
func (m *i3mRun) controls(cases []i3mCase) {
	t := m.t
	t.Helper()
	c := slices.MinFunc(m.m.Cases, func(a, b i3mCase) int { return cmp.Compare(a.Active, b.Active) })
	if !slices.ContainsFunc(cases, func(other i3mCase) bool { return other.Name == c.Name }) {
		t.Logf("the controls did not run: they belong to %s", c.Name)
		return
	}
	db := filepath.Join(m.root, c.Name, "unsettled", "agentdeck.sqlite3")
	m.take()
	defer m.give()
	for _, side := range []string{"control", "candidate"} {
		for _, want := range []struct {
			kind, wait              string
			waitMS, markers, probed int
		}{
			{"over_budget", "database is locked (5) (SQLITE_BUSY)", 50, 0, 5}, {"cancel", context.Canceled.Error(), i3mPeerBudget, 0, 5},
			{"reverse_commit", "", i3mPeerBudget, 1, 0}, {"deferred_517", "", i3mPeerBudget, 0, 517},
		} {
			r := m.run(side, c.Name, "control", 0, 0, i3mJob{Kind: want.kind, DB: db, Now: c.Now, WaitMS: want.waitMS})
			ledger := want.kind == "deferred_517" || r.Ledger == c.Converged && r.Err == ""
			if !ledger || r.WaitErr != want.wait || r.Markers != want.markers || r.Probe != want.probed || r.TimeoutAfter != want.waitMS || r.ReturnMS < 0 || r.ReturnMS > 1000 ||
				r.Recovered != (want.kind == "over_budget" || want.kind == "cancel") {
				t.Errorf("%s %s: %+v", side, want.kind, r)
			}
		}
	}
}

// TestI3MeasureVerdict judges recorded settlement samples again. I3_RAW is a
// raw.jsonl next to its environment.json; I3_MANIFEST, I3_PAIRS and I3_CASES
// are those of the run.
func TestI3MeasureVerdict(t *testing.T) {
	path := os.Getenv("I3_RAW")
	if path == "" {
		t.Skip("set I3_RAW, I3_MANIFEST, I3_PAIRS and I3_CASES")
	}
	m := &i3mRun{t: t, out: t.TempDir(), polluted: map[string][]string{}, pairs: i3mEnvInt(t, "I3_PAIRS")}
	raw, err := os.ReadFile(os.Getenv("I3_MANIFEST"))
	if err == nil {
		err = json.Unmarshal(raw, &m.m)
	}
	if err != nil || m.m.Format != i3mFormat {
		t.Fatalf("I3_MANIFEST: format %q, err %v", m.m.Format, err)
	}
	m.read(path)
	var gates []i3mGate
	for _, c := range m.cases() {
		gates = append(gates, m.settled(c)...)
	}
	m.conclude(gates)
}

// invalid explains why a sample proves nothing, or is empty.
func (m *i3mRun) invalid(c i3mCase, phase string, r i3mResult) string {
	active, changed := c.Active, true
	if phase == "repeat" {
		active, changed = c.RepeatActive, false
	}
	switch {
	case r.Err != "" || r.WaitErr != "":
		return fmt.Sprintf("settlement %q, second writer %q", r.Err, r.WaitErr)
	case r.Probe != 5 || len(r.Attempts) < 2 || r.Attempts[0].Code != 5:
		return fmt.Sprintf("the second writer did not meet the lock: probe %d, attempts %v", r.Probe, r.Attempts)
	case !r.Acquired || !r.Committed || r.Markers != 1 || r.TimeoutAfter != m.m.WaitMS:
		return fmt.Sprintf("second writer acquired=%t committed=%t markers=%d timeout=%d", r.Acquired, r.Committed, r.Markers, r.TimeoutAfter)
	case r.ActivePre != active || r.ActivePost != c.RepeatActive || r.Settle.Changed != changed || r.Ledger != c.Converged:
		return fmt.Sprintf("active %d to %d, result %+v, ledger %s", r.ActivePre, r.ActivePost, r.Settle, r.Ledger)
	}
	return ""
}

func i3mMeasureMigration(t *testing.T) {
	m := i3mStart(t, "migration")
	var gates []i3mGate
	schema := map[string]i3mResult{}
	slot := i3mTake(t, "I3_SLOT")
	for _, side := range []string{"control", "candidate"} {
		for round := 1; round <= m.pairs; round++ {
			dir := filepath.Join(m.root, fmt.Sprintf("new-%s-%d", side, round))
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			schema[side] = m.run(side, "empty", "new", round, 0, i3mJob{Kind: "schema", DB: filepath.Join(dir, "agentdeck.sqlite3")})
		}
	}
	slot()
	if a, b := schema["control"], schema["candidate"]; a.Version != b.Version || a.Schema != b.Schema {
		t.Fatalf("I3 changes the schema from %d %s to %d %s: this entry measures a candidate without DDL and needs a control-head snapshot", a.Version, a.Schema, b.Version, b.Schema)
	}
	limits := map[int]int{8656: 1 << 20, 12510: 2 << 20}
	seen := map[int]bool{}
	for _, c := range m.cases() {
		if c.Name != i3mFrozen && seen[c.Sources] {
			continue
		}
		seen[c.Sources] = true
		slot := i3mTake(t, "I3_SLOT")
		db := m.unsettled(c)
		slot()
		var spent []float64
		var errs []string
		limit := cmp.Or(limits[c.Sources], 1<<20)
		m.take()
		for round := 1; round <= m.pairs; round++ {
			job := i3mJob{Kind: "migrate", DB: db}
			m.turn(c.Name, "increment", job)
			m.quiet()
			r := m.run("candidate", c.Name, "increment", round, 0, job)
			spent = append(spent, r.MS)
			extra := ((r.Pages[1] - r.FreePages[1]) - (r.Pages[0] - r.FreePages[0])) * r.PageSize
			if r.Err != "" || r.Version != CurrentSchemaVersion || extra > limit {
				errs = append(errs, fmt.Sprintf("round %d: %q schema %d, %d more bytes, limit %d", round, r.Err, r.Version, extra, limit))
			}
		}
		gate := i3mJudge(c.Name, "migration and space", "median 500 ms, p90 1000 ms", spent, spent, errs)
		gate.Control = i3mStat{} // an absolute limit
		gates = append(gates, gate)
		before := m.run("candidate", c.Name, "increment", 0, 0, i3mJob{Kind: "migrate", DB: db})
		if r := m.run("candidate", c.Name, "rollback", 0, 0, i3mJob{Kind: "rollback", DB: db}); r.Err == "" || r.Version != CurrentSchemaVersion || r.Schema != before.Schema {
			t.Errorf("%s: a failed step left schema %d %s, err %q", c.Name, r.Version, r.Schema, r.Err)
		}
		samples := map[string]map[string][]float64{"control": {}, "candidate": {}}
		for round := 1 - m.warmup; round <= m.pairs; round++ {
			for side, r := range m.pair(c.Name, "source rows", round, i3mJob{Kind: "crud", DB: db}) {
				for op, ms := range r.Ops {
					if round > 0 {
						samples[side][op] = append(samples[side][op], ms)
					}
				}
			}
		}
		for _, op := range []string{"insert", "update_key", "update_cursor", "delete"} {
			gates = append(gates, i3mJudge(c.Name, "500 rows "+op, "median +max(5 ms, 25%)", samples["control"][op], samples["candidate"][op], nil))
		}
		if c.Name != i3mFrozen {
			m.give()
			continue
		}
		// Reported, not judged: the upgrade the version makes without I3.
		old := filepath.Join(m.root, "published", "agentdeck.sqlite3")
		var upgrade []float64
		var wal int64
		for round := 1; round <= m.pairs; round++ {
			job := i3mJob{Kind: "upgrade", DB: old}
			m.turn(c.Name, "upgrade", job)
			m.quiet()
			r := m.run("candidate", c.Name, "upgrade", round, 0, job)
			if r.Err != "" || r.Version != CurrentSchemaVersion {
				t.Fatalf("upgrade: %+v", r)
			}
			upgrade, wal = append(upgrade, r.MS), max(wal, r.WALBytes)
		}
		r := m.run("candidate", c.Name, "checkpoint", 1, 0, i3mJob{Kind: "checkpoint", DB: old})
		m.give()
		m.write("upgrade.json", map[string]any{"from_published_ms": i3mStats(upgrade), "wal_peak_bytes": wal, "checkpoint_ms": r.MS, "checkpoint_busy": r.Probe})
		t.Logf("upgrade of the published corpus %+v ms, WAL peak %d bytes, checkpoint %.1f ms", i3mStats(upgrade), wal, r.MS)
	}
	m.conclude(gates)
}

// The gates themselves, which the ordinary suite checks without measuring.
func TestI3MeasureGates(t *testing.T) {
	flat := func(n int, tail ...float64) []float64 { // n samples of 100 ms, the last ones replaced
		v := slices.Repeat([]float64{100}, n)
		copy(v[n-len(tail):], tail)
		return v
	}
	scaled := func(v []float64, by float64) []float64 {
		out := slices.Clone(v)
		for i := range out {
			out[i] *= by
		}
		return out
	}
	// Samples are judged the same whether they were just made or read back.
	run := func(change func(*i3mResult)) string {
		c := i3mCase{Name: "load", Active: 9, RepeatActive: 9, Converged: "ledger"}
		m := &i3mRun{t: t, pairs: 11, polluted: map[string][]string{}, m: i3mManifest{WaitMS: 1, SoloPairs: 11, MinIdle: 25}}
		for _, phase := range []string{"first", "repeat"} {
			for round := range 12 {
				for side, ms := range map[string]float64{"control": 100, "candidate": 50} {
					r := i3mResult{Case: c.Name, Kind: "contended", Phase: phase, Side: side, Round: round, MS: ms, WaitMS: ms, Idle: 90, Probe: 5, Attempts: []i3mAttempt{{Code: 5}, {}},
						Acquired: true, Committed: true, Markers: 1, TimeoutAfter: 1, ActivePre: 9, ActivePost: 9, Ledger: "ledger", Settle: TelemetrySettleResult{Changed: phase == "first"}}
					if phase == "first" && round == 3 && side == "candidate" {
						change(&r)
					}
					m.keep(r)
					if round > 0 {
						r.Kind, r.Round, r.Ledger = "solo", round, "ledger"
						m.rows = append(m.rows, r)
					}
				}
			}
		}
		gates := m.settled(c)
		i3mPolluted(gates, m.polluted)
		return gates[0].Verdict
	}
	for _, tc := range []struct {
		name   string
		change func(*i3mResult)
		want   string
	}{
		{"complete", func(*i3mResult) {}, "met"},
		{"a run after a break is not judged", func(r *i3mResult) { r.Round, r.MS = -3, 1e6 }, "no conclusion"}, // it leaves ten pairs
		{"wrong ledger", func(r *i3mResult) { r.Ledger = "other" }, "no conclusion"},
		{"no contention", func(r *i3mResult) { r.Probe = 0 }, "no conclusion"},
		{"repeated round", func(r *i3mResult) { r.Round = 4 }, "no conclusion"},
		{"busy machine", func(r *i3mResult) { r.Idle = 24 }, "no conclusion"},
	} {
		if got := run(tc.change); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	// An interrupted run keeps its complete rounds and nothing else.
	dir := t.TempDir()
	manifest, old := filepath.Join(dir, "manifest.json"), filepath.Join(dir, "raw.jsonl")
	var lines []byte
	for _, r := range []i3mResult{{Round: 0, Side: "control"}, {Round: 0, Side: "candidate"}, {Round: 1, Side: "control", MS: 7}, {Round: 1, Side: "candidate", Hold: 4},
		{Round: -3, Side: "candidate"}, {Round: 2, Side: "control"}, {Round: 1, Side: "control", Kind: "cancel"}} {
		r.Case, r.Phase, r.Kind = "load", "first", cmp.Or(r.Kind, "contended")
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(append(lines, line...), '\n')
	}
	if err := os.WriteFile(manifest, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	made := fmt.Sprintf(`{"manifest_sha256":%q}`, i3mSHA(t, manifest))
	if err := errors.Join(os.WriteFile(old, lines, 0o600), os.WriteFile(filepath.Join(dir, "environment.json"), []byte(made), 0o600)); err != nil {
		t.Fatal(err)
	}
	next, err := os.Create(filepath.Join(dir, "next.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	t.Setenv("I3_MANIFEST", manifest)
	m := &i3mRun{t: t, raw: next, m: i3mManifest{MinIdle: 25}, polluted: map[string][]string{}}
	m.resume(old)
	if len(m.rows) != 5 || m.sides("load", "first", "contended", 0) != 2 || m.sides("load", "first", "contended", 1) != 2 || m.sides("load", "first", "contended", 2) != 0 ||
		m.holds != 4 || !m.resumed || len(m.polluted["load"]) != 2 {
		t.Errorf("resumed %+v, holds %d, resumed %t, polluted %v", m.rows, m.holds, m.resumed, m.polluted)
	}
	if raw, err := os.ReadFile(next.Name()); err != nil || bytes.Count(raw, []byte("\n")) != 5 {
		t.Errorf("the new raw file: %v\n%s", err, raw)
	}
	if got := i3mStats([]float64{11, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}); got != (i3mStat{11, 6, 10, 1, 11}) {
		t.Errorf("statistics of 1 to 11: %+v", got)
	}
	const reduce, hold, rows, step = "median -20%, p90 guard", "median and p90 guard", "median +max(5 ms, 25%)", "median 500 ms, p90 1000 ms"
	for _, tc := range []struct {
		name, rule         string
		control, candidate []float64
		errs               []string
		want               string
	}{
		{"20% less", reduce, flat(11), scaled(flat(11), 0.8), nil, "met"},
		{"19% less", reduce, flat(11), scaled(flat(11), 0.81), nil, "not met"},
		{"tail within 10 ms", reduce, flat(11), append(scaled(flat(9), 0.5), 110, 500), nil, "met"},
		{"tail above it", reduce, flat(11), append(scaled(flat(9), 0.5), 111, 111), nil, "not met"},
		{"tail within 10%", reduce, scaled(flat(11), 10), append(scaled(flat(9), 5), 1100, 1100), nil, "met"},
		{"small load held", hold, flat(11), slices.Repeat([]float64{110}, 11), nil, "met"},
		{"small load slower", hold, flat(11), scaled(flat(11), 1.11), nil, "not met"},
		{"rows within 5 ms", rows, scaled(flat(11), 0.1), scaled(flat(11), 0.15), nil, "met"},
		{"rows above it", rows, scaled(flat(11), 0.1), scaled(flat(11), 0.151), nil, "not met"},
		{"rows within 25%", rows, flat(11), scaled(flat(11), 1.25), nil, "met"},
		{"step", step, flat(11), scaled(flat(11), 5), nil, "met"},
		{"slow step", step, flat(11), scaled(flat(11), 5.01), nil, "not met"},
		{"step tail", step, flat(11), flat(11, 1001, 1001), nil, "not met"},
		{"an error is not dropped", reduce, flat(11), scaled(flat(11), 0.1), []string{"round 3"}, "not met"},
		{"ten pairs", reduce, flat(10), scaled(flat(10), 0.1), nil, "no conclusion"},
		{"unpaired", reduce, flat(12), scaled(flat(11), 0.1), nil, "no conclusion"},
		{"nothing measured", step, nil, nil, nil, "no conclusion"},
	} {
		if got := i3mJudge("load", "ms", tc.rule, tc.control, tc.candidate, tc.errs); got.Verdict != tc.want {
			t.Errorf("%s: %+v, want %s", tc.name, got, tc.want)
		}
	}
	gates := []i3mGate{{Case: "busy", Verdict: "met"}, {Case: "quiet", Verdict: "met"}}
	i3mPolluted(gates, map[string][]string{"busy": {"round 1"}})
	if gates[0].Verdict != "no conclusion" || gates[1].Verdict != "met" {
		t.Errorf("a busy machine: %+v", gates)
	}
}

// TestI3MeasureManifest writes the read-only input list for this tree. It needs
// I3_NEW_MANIFEST (the file to create), I3_CONTROL (the commit to compare with)
// and I3_CORPUS (the sealed corpus directory). I3_CASES limits the loads.
func TestI3MeasureManifest(t *testing.T) {
	target := os.Getenv("I3_NEW_MANIFEST")
	if target == "" {
		t.Skip("set I3_NEW_MANIFEST, I3_CONTROL and I3_CORPUS")
	}
	defer i3mTake(t, "I3_SLOT")()
	m := &i3mRun{t: t, out: t.TempDir(), stamps: map[string]string{}}
	if err := os.Chmod(m.out, 0o700); err != nil {
		t.Fatal(err)
	}
	m.prepare("manifest")
	m.m = i3mManifest{Format: i3mFormat, Candidate: i3mSources(t, m.repo), Schema: CurrentSchemaVersion, Go: runtime.Version(), SQLite: i3mSQLite(t),
		SoloPairs: 1, WaitMS: 900000, MinIdle: 25}
	m.m.ControlCommit = m.command(m.repo, "git", "rev-parse", os.Getenv("I3_CONTROL")+"^{commit}")
	m.m.ControlTree = m.command(m.repo, "git", "rev-parse", m.m.ControlCommit+"^{tree}")
	corpus := os.Getenv("I3_CORPUS")
	m.m.Corpus.ManifestSHA256 = i3mSHA(t, filepath.Join(corpus, "MANIFEST.sha256"))
	m.m.Corpus.Core = filepath.Join(corpus, "state", ".agentdeck", "agentdeck.sqlite3")
	m.m.Corpus.WAL = m.m.Corpus.Core + "-wal"
	m.m.Corpus.CoreSHA256, m.m.Corpus.WALSHA256 = i3mSHA(t, m.m.Corpus.Core), i3mSHA(t, m.m.Corpus.WAL)
	for _, c := range []i3mCase{
		{Name: "8656x124", Sources: 8656, Active: 124, Now: "2026-10-03T00:00:00Z"},
		{Name: "12510x3", Sources: 12510, Active: 3, Now: "2026-10-03T00:00:00Z"},
		{Name: "12510x141", Sources: 12510, Active: 141, Now: "2026-10-03T00:00:00Z"},
		{Name: i3mFrozen, Now: "2026-12-11T00:00:00Z"},
	} {
		if only := os.Getenv("I3_CASES"); only != "" && !slices.Contains(strings.Split(only, ","), c.Name) {
			continue
		}
		path := m.unsettled(c)
		db := m.open(path)
		c.Sources, c.Active, c.Unsettled = i3mInt(db, "SELECT count(*) FROM usage_source_files"), i3mActive(db), i3mLedger(db)
		m.seal(db, path)
		m.converged(&c, path)
		m.m.Cases = append(m.m.Cases, c)
		if err := os.RemoveAll(filepath.Join(m.root, c.Name)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.MarshalIndent(m.m, "", " ")
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400); err == nil {
			_, err = f.Write(append(raw, '\n'))
			err = errors.Join(err, f.Close())
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", raw)
}
