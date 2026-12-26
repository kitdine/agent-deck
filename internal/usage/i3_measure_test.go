package usage

// The isolated A6 measurement of the real source publication, reported next to
// the 500 row statements of internal/store. It runs the production Scan of the
// control commit and of this tree on the same state and the same files. See
// internal/store/i3_measure_test.go for the manifest and the snapshot rules.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

const (
	i3pFormat = "agentdeck-i3-a6/1"
	i3pBatch  = 500
	i3pMoved  = 10 // see TestI3MeasurePublicationWorker
	i3pEvents = 2  // responses per source, each written in both rollout forms
	i3pHold   = 5 * time.Minute
)

type i3pOp struct {
	Name     string  `json:"name"`
	MS       float64 `json:"ms"`      // Scan, from call to return
	HoldMS   float64 `json:"hold_ms"` // writer lock of the source publications
	Commits  int     `json:"commits"`
	WALBytes int64   `json:"wal_bytes"`
	Sources  int     `json:"sources"`
	Events   int     `json:"events"`
	Input    int64   `json:"input_tokens"`
	Ledger   string  `json:"ledger"`
}

type i3pResult struct {
	Sources int     `json:"base_sources"`
	Side    string  `json:"side"`
	Round   int     `json:"round"`
	Order   int     `json:"order"`
	Hold    int     `json:"hold"`
	Ops     []i3pOp `json:"ops"`
	Idle    float64 `json:"idle_percent"` // see i3mHost of internal/store
}

func i3pCheck(err error) {
	if err != nil {
		panic(err)
	}
}

// i3pDriver times the writer lock from each successful reservation to its commit.
type i3pDriver struct {
	mu      sync.Mutex
	hold    time.Duration
	commits int
}

func (d *i3pDriver) Open(name string) (driver.Conn, error) {
	c, err := (&sqlite.Driver{}).Open(name)
	if err != nil {
		return nil, err
	}
	return &i3pConn{Conn: c, d: d}, nil
}

type i3pConn struct {
	driver.Conn
	d    *i3pDriver
	held time.Time
}

func (c *i3pConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	c.held = time.Time{}
	return i3pTx{tx, c}, err
}

type i3pTx struct {
	driver.Tx
	c *i3pConn
}

func (t i3pTx) Commit() error {
	err := t.Tx.Commit()
	if err == nil && !t.c.held.IsZero() {
		t.c.d.mu.Lock()
		t.c.d.hold += time.Since(t.c.held)
		t.c.d.commits++
		t.c.d.mu.Unlock()
	}
	return err
}

func (c *i3pConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

func (c *i3pConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	if err == nil && q == "UPDATE usage_source_files SET cursor=cursor WHERE 0" {
		c.held = time.Now()
	}
	return result, err
}

func i3pLine(kind string, payload map[string]any) string {
	raw, err := json.Marshal(map[string]any{"timestamp": "2026-11-12T03:00:00Z", "type": kind, "payload": payload})
	i3pCheck(err)
	return string(raw) + "\n"
}

func i3pContext(turn string) string {
	return i3pLine("turn_context", map[string]any{"turn_id": turn, "root_turn_id": turn, "model": "gpt-5.4"})
}

// i3pRollout is one Codex session with i3pEvents responses of 100+k tokens.
func i3pRollout(dir string, i int) {
	thread := fmt.Sprintf("019b1234-0000-7000-8000-%012d", i)
	body := i3pLine("session_meta", map[string]any{"id": thread, "session_id": thread, "cli_version": "0.220.0", "timestamp": "2026-11-12T03:00:00Z"}) + i3pContext("turn")
	for k := range i3pEvents {
		tokens := func(n int) map[string]any {
			return map[string]any{"input_tokens": n, "cached_input_tokens": 0, "output_tokens": 1, "cache_write_input_tokens": 0, "reasoning_output_tokens": 0, "total_tokens": n + 1}
		}
		last, total := tokens(100+k), tokens(100*(k+1)+k*(k+1)/2)
		total["output_tokens"], total["total_tokens"] = k+1, 100*(k+1)+k*(k+1)/2+k+1
		body += i3pLine("token_usage_record", map[string]any{"thread_id": thread, "session_id": thread, "turn_id": "turn", "root_turn_id": "turn",
			"response_id": fmt.Sprintf("%s-%d", thread, k), "model": "gpt-5.4", "usage": last, "thread_token_usage": total}) +
			i3pLine("event_msg", map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": last, "total_token_usage": total}})
	}
	i3pCheck(os.WriteFile(filepath.Join(dir, fmt.Sprintf("rollout-2026-11-12T03-00-00-%s.jsonl", thread)), []byte(body), 0o600))
}

func i3pService(path, home string, d *i3pDriver, extra string) *Service {
	name := "sqlite"
	if d != nil {
		name = fmt.Sprintf("i3p-%p", d)
		sql.Register(name, d)
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=temp_store(2)" + extra}
	db, err := sql.Open(name, uri.String())
	i3pCheck(err)
	s := New(&store.Store{DB: db}, home)
	s.MachineIdentity = func(context.Context) (string, error) { return "i3", nil }
	return s
}

func i3pLedger(db *sql.DB, op *i3pOp) {
	i3pCheck(db.QueryRow(`SELECT (SELECT count(*) FROM usage_source_files),count(*),sum(input_tokens) FROM usage_events`).Scan(&op.Sources, &op.Events, &op.Input))
	h := sha256.New()
	for _, q := range []string{
		`SELECT event_key,session_id,model,event_at,input_tokens,output_tokens,cached_input_tokens,source_path,source_offset FROM usage_events ORDER BY 1`,
		`SELECT path,cursor,size,client,source_kind,thread_id,session_id,model,parser_version FROM usage_source_files ORDER BY 1`,
		`SELECT kind,evidence_key,canonical_key,source_path,range_start,range_end,'','','' FROM usage_correction_evidence ORDER BY 1,2`,
	} {
		rows, err := db.Query(q)
		i3pCheck(err)
		var row [9]sql.NullString
		into := make([]any, len(row))
		for i := range row {
			into[i] = &row[i]
		}
		for rows.Next() {
			i3pCheck(rows.Scan(into...))
			fmt.Fprintf(h, "%v\n", row)
		}
		i3pCheck(rows.Err())
		rows.Close()
	}
	op.Ledger = hex.EncodeToString(h.Sum(nil))
}

// TestI3MeasurePublicationWorker applies four small batches to the files of one
// round, each followed by one production scan: 500 new files, 500 grown ones,
// 10 moved and the same 10 deleted. A missing Codex source costs one read of
// every stored request fact, in v0.10.0 as well as in both sides here, so 500
// of them would take minutes and say nothing more about I3.
func TestI3MeasurePublicationWorker(t *testing.T) {
	db, home := os.Getenv("I3_DB"), os.Getenv("I3_HOME")
	if db == "" {
		t.Skip("runs only as a child of the measurement")
	}
	live, archive := filepath.Join(home, ".codex", "sessions", "batch"), filepath.Join(home, ".codex", "archived_sessions")
	first, err := strconv.Atoi(os.Getenv("I3_FIRST"))
	i3pCheck(err)
	names := func(dir string) []string {
		out, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		i3pCheck(err)
		return out
	}
	d := &i3pDriver{}
	s := i3pService(db, home, d, "&_pragma=wal_autocheckpoint(0)")
	var ops []i3pOp
	var wal int64
	for _, step := range []struct {
		name  string
		apply func()
	}{
		{"unchanged", func() {}},
		{"insert", func() {
			i3pCheck(os.Mkdir(live, 0o700))
			for i := range i3pBatch {
				i3pRollout(live, first+i)
			}
		}},
		{"update_cursor", func() {
			for _, path := range names(live) {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				i3pCheck(err)
				_, err = f.WriteString(i3pContext("idle"))
				i3pCheck(errors.Join(err, f.Close()))
			}
		}},
		{"update_key", func() {
			for _, path := range names(live)[:i3pMoved] {
				i3pCheck(os.Rename(path, filepath.Join(archive, filepath.Base(path))))
			}
		}},
		{"delete", func() {
			for _, path := range names(archive) {
				i3pCheck(os.Remove(path))
			}
		}},
	} {
		step.apply()
		d.hold, d.commits = 0, 0
		op := i3pOp{Name: step.name}
		start := time.Now()
		_, err := s.Scan(context.Background())
		op.MS = float64(time.Since(start)) / 1e6
		i3pCheck(err)
		op.HoldMS, op.Commits = float64(d.hold)/1e6, d.commits
		if info, err := os.Stat(db + "-wal"); err == nil {
			op.WALBytes, wal = info.Size()-wal, info.Size()
		}
		i3pLedger(s.Store.DB, &op)
		ops = append(ops, op)
	}
	raw, err := json.Marshal(ops)
	i3pCheck(err)
	i3pCheck(os.WriteFile(os.Getenv("I3_RESULT"), raw, 0o600))
	os.Exit(0) // closing the last connection would checkpoint the snapshot
}

type i3pStat struct {
	N           int
	Median, P90 float64
}

func i3pStats(values []float64) i3pStat {
	v := slices.Sorted(slices.Values(values))
	n := len(v)
	return i3pStat{n, (v[(n-1)/2] + v[n/2]) / 2, v[int(math.Ceil(0.9*float64(n)))-1]}
}

func i3pCommand(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// i3pWatch is i3mWatch of internal/store: the mean idle share of the
// processors from three seconds before start until now.
func i3pWatch(t *testing.T) func(start time.Time) float64 {
	t.Helper()
	cmd := exec.Command("/usr/sbin/iostat", "-n", "0", "-w", "1")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var at []time.Time
	var idle []float64
	done := make(chan struct{})
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done; _ = cmd.Wait() })
	go func() {
		defer close(done)
		first := true // it covers the time since boot
		for lines := bufio.NewScanner(out); lines.Scan(); {
			var user, system, free float64
			if n, _ := fmt.Sscan(lines.Text(), &user, &system, &free); n != 3 {
				continue
			}
			if !first {
				mu.Lock()
				at, idle = append(at, time.Now()), append(idle, free)
				mu.Unlock()
			}
			first = false
		}
	}()
	return func(start time.Time) float64 {
		mu.Lock()
		defer mu.Unlock()
		sum, n := 0.0, 0
		for i := len(at) - 1; i >= 0 && at[i].After(start.Add(-3*time.Second)); i-- {
			sum, n = sum+idle[i], n+1
		}
		return sum / float64(max(n, 1))
	}
}

// i3pTake is i3mTake of internal/store.
func i3pTake(t *testing.T, name string) (release func()) {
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

// i3pSources must stay equal to i3mSources, which wrote the manifest.
func i3pSources(t *testing.T, repo string) string {
	t.Helper()
	h := sha256.New()
	for _, top := range []string{"cmd", "internal", "go.mod", "go.sum"} {
		if err := filepath.WalkDir(filepath.Join(repo, top), func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !e.Type().IsRegular() || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			name, _ := filepath.Rel(repo, path)
			fmt.Fprintf(h, "%x  %s\n", sha256.Sum256(raw), name)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

type i3pManifest struct {
	Format        string  `json:"format"`
	ControlCommit string  `json:"control_commit"`
	ControlTree   string  `json:"control_tree"`
	Candidate     string  `json:"candidate_sources_sha256"`
	Schema        int     `json:"schema"`
	Go            string  `json:"go"`
	SQLite        string  `json:"sqlite"`
	MinIdle       float64 `json:"min_idle_percent"`
	Cases         []struct {
		Name    string `json:"name"`
		Sources int    `json:"sources"`
	} `json:"cases"`
}

func i3pSQLite(t *testing.T) (version string) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

// i3pInputs checks what i3mStart checks: that the manifest was written for
// this toolchain and schema, and that both counts are usable.
func i3pInputs(raw []byte, sqliteVersion, pairs, warmup string) (m i3pManifest, nPairs, nWarmup int, err error) {
	if err = json.Unmarshal(raw, &m); err != nil || m.Format != i3pFormat {
		return m, 0, 0, fmt.Errorf("I3_MANIFEST: format %q, err %v", m.Format, err)
	}
	if m.Go != runtime.Version() || m.SQLite != sqliteVersion || m.Schema != store.CurrentSchemaVersion {
		return m, 0, 0, fmt.Errorf("manifest is for %s, SQLite %q, schema %d; this is %s, %q, %d", m.Go, m.SQLite, m.Schema, runtime.Version(), sqliteVersion, store.CurrentSchemaVersion)
	}
	count := func(name, value string) (int, error) {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s must be a count, not %q", name, value)
		}
		return n, nil
	}
	if nPairs, err = count("I3_PAIRS", pairs); err != nil {
		return m, 0, 0, err
	}
	nWarmup, err = count("I3_WARMUP", warmup)
	return m, nPairs, nWarmup, err
}

func TestI3MeasurePublicationInputs(t *testing.T) {
	version := i3pSQLite(t)
	manifest := func(sqliteField string) string {
		return fmt.Sprintf(`{"format":%q,"go":%q,"schema":%d%s}`, i3pFormat, runtime.Version(), store.CurrentSchemaVersion, sqliteField)
	}
	valid := manifest(fmt.Sprintf(`,"sqlite":%q`, version))
	for _, tc := range []struct{ name, manifest, pairs, warmup, want string }{
		{"valid", valid, "11", "1", ""},
		{"no warm-up", valid, "11", "0", ""},
		{"other SQLite", manifest(`,"sqlite":"3.0.0"`), "11", "1", `SQLite "3.0.0"`},
		{"no SQLite", manifest(""), "11", "1", `SQLite ""`},
		{"negative warm-up", valid, "11", "-1", `I3_WARMUP must be a count, not "-1"`},
		{"missing warm-up", valid, "11", "", `I3_WARMUP must be a count, not ""`},
		{"negative pairs", valid, "-11", "1", `I3_PAIRS must be a count, not "-11"`},
	} {
		_, pairs, warmup, err := i3pInputs([]byte(tc.manifest), version, tc.pairs, tc.warmup)
		if tc.want == "" {
			if err != nil || strconv.Itoa(pairs) != tc.pairs || strconv.Itoa(warmup) != tc.warmup {
				t.Errorf("%s: %d pairs, %d warm-up, %v", tc.name, pairs, warmup, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %s", tc.name, err, tc.want)
		}
	}
}

func i3pMeasure(t *testing.T) {
	if os.Getenv("I3_MEASURE") != "1" {
		t.Skip("set I3_MEASURE=1, I3_MANIFEST and I3_OUT")
	}
	raw, err := os.ReadFile(os.Getenv("I3_MANIFEST"))
	if err != nil {
		t.Fatalf("I3_MANIFEST: %v", err)
	}
	m, pairs, warmup, err := i3pInputs(raw, i3pSQLite(t), os.Getenv("I3_PAIRS"), os.Getenv("I3_WARMUP"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if got := i3pSources(t, repo); got != m.Candidate {
		t.Fatalf("the production sources are %s, the manifest names %s: write a new manifest", got, m.Candidate)
	}
	info, err := os.Stat(os.Getenv("I3_OUT"))
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !filepath.IsAbs(os.Getenv("I3_OUT")) {
		t.Fatalf("I3_OUT must be an existing absolute directory with mode 0700: %v", err)
	}
	out := filepath.Join(os.Getenv("I3_OUT"), "publication")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatalf("I3_OUT already holds a run: %v", err)
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || strings.HasPrefix(root, account.HomeDir+"/") {
		t.Fatalf("the work directory must be outside the account: %s %v", root, err)
	}
	if tree := i3pCommand(t, repo, "git", "rev-parse", m.ControlCommit+"^{tree}"); tree != m.ControlTree {
		t.Fatalf("control tree %s, manifest %s", tree, m.ControlTree)
	}
	control := filepath.Join(root, "control")
	for _, dir := range []string{control, filepath.Join(root, "tmp")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	slot := i3pTake(t, "I3_SLOT")
	i3pCommand(t, repo, "git", "archive", "--format=tar", "-o", control+".tar", m.ControlCommit)
	i3pCommand(t, root, "/usr/bin/tar", "-xf", control+".tar", "-C", control)
	self, err := os.ReadFile("i3_measure_test.go")
	if err == nil {
		err = os.WriteFile(filepath.Join(control, "internal", "usage", "i3_measure_test.go"), self, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	for side, dir := range map[string]string{"control": control, "candidate": repo} {
		i3pCommand(t, dir, "go", "test", "-mod=vendor", "-buildvcs=false", "-c", "-o", filepath.Join(root, side+".test"), "./internal/usage")
	}
	slot()
	log, err := os.OpenFile(filepath.Join(out, "raw.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()

	host := i3pWatch(t)
	var report []map[string]any
	done, holds := map[int]bool{}, 0
	for name := range strings.SplitSeq(os.Getenv("I3_CASES"), ",") {
		sources := 0
		for _, c := range m.Cases {
			if c.Name == name {
				sources = c.Sources
			}
		}
		if sources == 0 {
			t.Fatalf("I3_CASES: the manifest has no case %q", name)
		}
		if name == "frozen" || done[sources] {
			continue // its sources belong to other paths; the same count is covered by a synthetic load
		}
		done[sources] = true
		slot := i3pTake(t, "I3_SLOT")
		base := filepath.Join(root, strconv.Itoa(sources))
		home := filepath.Join(base, "home")
		live, archive := filepath.Join(home, ".codex", "sessions", "batch"), filepath.Join(home, ".codex", "archived_sessions")
		for i := range sources {
			dir := filepath.Join(home, ".codex", "sessions", fmt.Sprintf("%03d", i/100))
			if i%100 == 0 {
				i3pCheck(os.MkdirAll(dir, 0o700))
			}
			i3pRollout(dir, i)
		}
		i3pCheck(os.MkdirAll(archive, 0o700))
		state, err := store.Open(t.Context(), filepath.Join(base, "state"))
		if err != nil {
			t.Fatal(err)
		}
		if err := state.Close(); err != nil {
			t.Fatal(err)
		}
		db := filepath.Join(base, "state", "agentdeck.sqlite3")
		s := i3pService(db, home, nil, "")
		start := time.Now()
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d sources scanned into the snapshot in %s", sources, time.Since(start))
		var busy, a, b int
		if err := s.Store.DB.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &a, &b); err != nil || busy != 0 {
			t.Fatalf("checkpoint: %d %v", busy, err)
		}
		if err := s.Store.DB.Close(); err != nil {
			t.Fatal(err)
		}
		stamp := func() string {
			info, err := os.Stat(db)
			i3pCheck(err)
			return fmt.Sprint(info.Size(), info.ModTime().UnixNano())
		}
		sealed := stamp()

		samples := map[string]map[string][]float64{}
		note := func(side, key string, v float64) {
			if samples[key] == nil {
				samples[key] = map[string][]float64{}
			}
			samples[key][side] = append(samples[key][side], v)
		}
		perSource := int64(i3pEvents*100 + i3pEvents*(i3pEvents-1)/2)
		var problems []string
		slot()
		var release func()
		var since time.Time
		take := func() {
			release = i3pTake(t, "I3_EXCLUSIVE")
			holds, since = holds+1, time.Now()
			t.Logf("hold %d starts %s", holds, since.UTC().Format(time.RFC3339))
		}
		give := func() {
			release()
			t.Logf("hold %d ends after %s", holds, time.Since(since).Round(time.Second))
		}
		take()
		for round := 1 - warmup; round <= pairs; round++ {
			if os.Getenv("I3_EXCLUSIVE") != "" && time.Since(since) >= i3pHold {
				// Others may work between two pairs. Only the file cache
				// outlives a sample, so everything is read again.
				give()
				take()
				for _, top := range []string{filepath.Join(root, "control.test"), filepath.Join(root, "candidate.test"), base} {
					i3pCheck(filepath.WalkDir(top, func(path string, e fs.DirEntry, err error) error {
						if err == nil && e.Type().IsRegular() {
							_, err = os.ReadFile(path)
						}
						return err
					}))
				}
			}
			for start := time.Now(); ; {
				time.Sleep(time.Second)
				if host(time.Now()) >= m.MinIdle {
					break
				}
				if time.Since(start) > 30*time.Minute {
					t.Fatalf("less than %.0f%% of the processors idle for half an hour; nothing was measured from here", m.MinIdle)
				}
			}
			sides := []string{"control", "candidate"}
			if round%2 == 1 {
				slices.Reverse(sides)
			}
			got := map[string]i3pResult{}
			for order, side := range sides {
				i3pCheck(errors.Join(os.RemoveAll(live), os.RemoveAll(archive), os.RemoveAll(db+"-wal"), os.RemoveAll(db+"-shm"), os.Mkdir(archive, 0o700)))
				if now := stamp(); now != sealed {
					t.Fatalf("the snapshot changed from %s to %s", sealed, now)
				}
				r := i3pResult{Sources: sources, Side: side, Round: round, Order: order, Hold: holds}
				start := time.Now()
				result := filepath.Join(root, "result.json")
				cmd := exec.Command("/usr/bin/sandbox-exec", "-p", fmt.Sprintf(`(version 1)(allow default)(deny network*)(deny file-read* file-write* (subpath %q))`, account.HomeDir),
					filepath.Join(root, side+".test"), "-test.run", "^TestI3MeasurePublicationWorker$", "-test.timeout", "30m")
				cmd.Dir = filepath.Join(root, "tmp")
				cmd.Env = []string{"PATH=/usr/bin:/bin", "TZ=UTC", "LC_ALL=C", "HOME=" + home, "TMPDIR=" + cmd.Dir,
					"I3_DB=" + db, "I3_HOME=" + home, "I3_FIRST=" + strconv.Itoa(sources), "I3_RESULT=" + result}
				text, err := cmd.CombinedOutput()
				raw, readErr := os.ReadFile(result)
				if err != nil || readErr != nil || json.Unmarshal(raw, &r.Ops) != nil {
					t.Fatalf("%s: %v %v\n%s", side, err, readErr, text)
				}
				i3pCheck(os.Remove(result))
				r.Idle = host(start)
				line, err := json.Marshal(r)
				i3pCheck(err)
				_, err = log.Write(append(line, '\n'))
				i3pCheck(err)
				got[side] = r
				if round > 0 && r.Idle < m.MinIdle {
					problems = append(problems, fmt.Sprintf("round %d %s ran with %.0f%% of the processors idle", round, side, r.Idle))
				}
			}
			for i, op := range got["candidate"].Ops {
				// Usage once counted stays, also after the files are gone.
				files := sources
				if op.Name != "unchanged" {
					files += i3pBatch
				}
				if op.Events != files*i3pEvents || op.Input != int64(files)*perSource {
					problems = append(problems, fmt.Sprintf("round %d %s: %d events, %d tokens for %d sources", round, op.Name, op.Events, op.Input, files))
				}
				if other := got["control"].Ops[i]; other.Ledger != op.Ledger {
					problems = append(problems, fmt.Sprintf("round %d %s: control and candidate differ: %+v %+v", round, op.Name, other, op))
				}
			}
			if round <= 0 {
				continue
			}
			for side, r := range got {
				for _, op := range r.Ops {
					note(side, op.Name+" scan", op.MS)
					note(side, op.Name+" lock", op.HoldMS)
					note(side, op.Name+" WAL KiB", float64(op.WALBytes)/1024)
				}
			}
		}
		give()
		for _, op := range []string{"unchanged", "insert", "update_cursor", "update_key", "delete"} {
			for _, kind := range []string{"scan", "lock", "WAL KiB"} {
				key := op + " " + kind
				if len(samples[key]) == 0 {
					continue
				}
				a, b := i3pStats(samples[key]["control"]), i3pStats(samples[key]["candidate"])
				t.Logf("%6d sources, %-24s control %9.1f / %9.1f  candidate %9.1f / %9.1f (n=%d, median / p90)", sources, key, a.Median, a.P90, b.Median, b.P90, b.N)
				report = append(report, map[string]any{"sources": sources, "metric": key, "control": a, "candidate": b})
			}
		}
		if pairs < 11 {
			problems = append(problems, fmt.Sprintf("%d pairs, at least 11 are needed", pairs))
		}
		if len(problems) != 0 {
			t.Errorf("%d sources: no conclusion: %s", sources, strings.Join(problems, "; "))
		}
	}
	text, err := json.MarshalIndent(report, "", " ")
	if err == nil {
		err = os.WriteFile(filepath.Join(out, "publication.json"), append(text, '\n'), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
