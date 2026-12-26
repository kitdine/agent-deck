package ingest

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/readset"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Older Antigravity clients wrote a planner response to the transcript
// without its model, and the oldest without its token counts either. The
// conversation database beside the transcripts keeps one generation record
// per planner response that names both, so a response the transcript leaves
// incomplete is completed from the generation that ended one step before it.

const (
	antigravityConversationLimit = 256 << 20
	antigravityGenerationLimit   = 4 << 20
)

// antigravityGeneration is what one generation record states about the
// planner response that follows it.
type antigravityGeneration struct {
	model                    string
	input, cacheRead, output int64
	disputed                 bool
}

// The client names a model by an internal enum, a gateway name and a display
// name. The enum is the only one of the three that is stable: one model was
// observed under several gateway names and, for the agent roles, several
// display names. A known enum therefore decides the name. The names are the
// ones current clients write to the transcript for the same enum, or, for a
// model retired before they did, the display name in the same form.
var antigravityEnumModels = map[string]string{
	"MODEL_PLACEHOLDER_M16":  "gemini-3.1-pro-high",
	"MODEL_PLACEHOLDER_M20":  "gemini-3.5-flash-medium",
	"MODEL_PLACEHOLDER_M26":  "claude-opus-4-6-thinking",
	"MODEL_PLACEHOLDER_M35":  "claude-sonnet-4-6-thinking",
	"MODEL_PLACEHOLDER_M132": "gemini-3.5-flash-high",
	"MODEL_PLACEHOLDER_M318": "gemini-3.8-flash-high",
	"MODEL_PLACEHOLDER_M400": "claude-opus-5-5-low",
	"MODEL_PLACEHOLDER_M401": "claude-opus-5-5-medium",
	"MODEL_PLACEHOLDER_M403": "claude-sonnet-5-5-low",
	"MODEL_PLACEHOLDER_M404": "claude-sonnet-5-5-medium",
	"MODEL_PLACEHOLDER_M417": "gemini-4-argon-high",
	"MODEL_PLACEHOLDER_M418": "gemini-4-argon-medium",
	"MODEL_PLACEHOLDER_M526": "gemini-4-hydrogen-medium",
	"MODEL_PLACEHOLDER_M533": "gemini-4-neon-medium",
	"MODEL_PLACEHOLDER_M668": "gemini-pro-orchestrator-g1-pro",
	"MODEL_PLACEHOLDER_M669": "gemini-flash-worker-agy",
}

// antigravityEnum reports whether a transcript model is the internal enum a
// client wrote in place of a name.
func antigravityEnum(model string) bool { return strings.HasPrefix(model, "MODEL_") }

// AntigravityModelName resolves a recorded model. An unknown enum supplies no name.
func AntigravityModelName(model string) string {
	if antigravityEnum(model) {
		return antigravityEnumModels[model]
	}
	return model
}

// antigravityDisplayModel turns a display name such as "Gemini 3.8 Flash
// (High)" into the form the transcript uses, "gemini-3.8-flash-high". Only a
// name that starts with a model family and carries a version is taken: the
// agent roles are displayed as "Orchestrator (Argon)" or "Gemini Flash",
// which name no model. Claude versions are written with a hyphen.
func antigravityDisplayModel(display string) string {
	family, _, _ := strings.Cut(display, " ")
	switch family {
	case "Gemini", "Claude", "GPT", "GPT-OSS":
	default:
		return ""
	}
	if !strings.ContainsAny(display, "0123456789") {
		return ""
	}
	name := strings.ToLower(strings.NewReplacer("(", "", ")", "").Replace(display))
	name = strings.Join(strings.Fields(name), "-")
	if family == "Claude" {
		name = strings.ReplaceAll(name, ".", "-")
	}
	if !antigravityModel.MatchString(name) {
		return ""
	}
	return name
}

func antigravityGenerationModel(enum, gateway, display string) string {
	if model := antigravityEnumModels[enum]; model != "" {
		return model
	}
	if model := antigravityDisplayModel(display); model != "" {
		return model
	}
	if antigravityModel.MatchString(gateway) && !antigravityEnum(gateway) {
		return gateway
	}
	return ""
}

// protoFields walks one protobuf message without a schema. It reports false
// for bytes that are not a well-formed message. The deprecated group wire
// types are treated as malformed: no observed record uses them, and a record
// that cannot be read completes nothing.
func protoFields(data []byte, visit func(field int, wire int, number uint64, bytes []byte) bool) bool {
	for len(data) > 0 {
		key, n := protoVarint(data)
		if n == 0 || key>>3 == 0 || key>>3 > 1<<29-1 {
			return false
		}
		data = data[n:]
		field, wire := int(key>>3), int(key&7)
		switch wire {
		case 0:
			value, n := protoVarint(data)
			if n == 0 || !visit(field, wire, value, nil) {
				return false
			}
			data = data[n:]
		case 1, 5:
			size := 8
			if wire == 5 {
				size = 4
			}
			if len(data) < size || !visit(field, wire, 0, nil) {
				return false
			}
			data = data[size:]
		case 2:
			size, n := protoVarint(data)
			if n == 0 || size > uint64(len(data)-n) || !visit(field, wire, 0, data[n:n+int(size)]) {
				return false
			}
			data = data[n+int(size):]
		default:
			return false
		}
	}
	return true
}

func protoVarint(data []byte) (uint64, int) {
	var value uint64
	for i := 0; i < len(data) && i < 10; i++ {
		b := data[i]
		if i == 9 && b > 1 {
			return 0, 0
		}
		value |= uint64(b&0x7f) << (7 * i)
		if b < 0x80 {
			return value, i + 1
		}
	}
	return 0, 0
}

type antigravityProtoString struct {
	value   string
	present bool
}

func (field *antigravityProtoString) add(data []byte) bool {
	value := string(data)
	if field.present && field.value != value {
		return false
	}
	*field = antigravityProtoString{value, true}
	return true
}

// decodeAntigravityGeneration reads the step, the token counts and the model
// of one generation record. It reports false for a record that states no
// step or no usage, or that is not the expected message.
func decodeAntigravityGeneration(data []byte) (step int64, g antigravityGeneration, ok bool) {
	type generationBody struct {
		enum, gateway, display, lastStep antigravityProtoString
		hasUsage                         bool
		counts                           [6]uint64
	}
	parseBody := func(body *generationBody, field, wire int, bytes []byte) bool {
		switch field {
		case 4, 19, 20, 21:
			if wire != 2 {
				return false
			}
		default:
			return true
		}
		switch field {
		case 4:
			var parsed [6]uint64
			var seen [6]bool
			if !protoFields(bytes, func(field, wire int, number uint64, _ []byte) bool {
				switch field {
				case 2, 3, 5:
					if wire != 0 || seen[field] && parsed[field] != number {
						return false
					}
					parsed[field], seen[field] = number, true
				}
				return true
			}) {
				return false
			}
			if body.hasUsage && body.counts != parsed {
				return false
			}
			body.counts, body.hasUsage = parsed, true
		case 19:
			return body.gateway.add(bytes)
		case 21:
			return body.display.add(bytes)
		case 20:
			var key, value antigravityProtoString
			if !protoFields(bytes, func(field, wire int, _ uint64, bytes []byte) bool {
				switch field {
				case 1, 2:
					if wire != 2 {
						return false
					}
					if field == 1 {
						return key.add(bytes)
					}
					return value.add(bytes)
				}
				return true
			}) {
				return false
			}
			switch key.value {
			case "model_enum":
				return body.enum.add([]byte(value.value))
			case "last_step_index":
				return body.lastStep.add([]byte(value.value))
			}
		}
		return true
	}
	var body *generationBody
	valid := protoFields(data, func(field, wire int, _ uint64, bytes []byte) bool {
		if field != 1 {
			return true
		}
		if wire != 2 {
			return false
		}
		parsed := new(generationBody)
		if !protoFields(bytes, func(field, wire int, _ uint64, bytes []byte) bool {
			return parseBody(parsed, field, wire, bytes)
		}) {
			return false
		}
		if body != nil && *body != *parsed {
			return false
		}
		body = parsed
		return true
	})
	if !valid || body == nil || !body.hasUsage || !body.lastStep.present {
		return 0, g, false
	}
	last, err := strconv.ParseInt(body.lastStep.value, 10, 64)
	if err != nil || last < 0 || last >= 1<<62 {
		return 0, g, false
	}
	input, cache, output := body.counts[2], body.counts[5], body.counts[3]
	if input > math.MaxInt64 || cache > math.MaxInt64-input || output > math.MaxInt64-input-cache {
		return 0, g, false
	}
	g = antigravityGeneration{
		model: antigravityGenerationModel(body.enum.value, body.gateway.value, body.display.value),
		input: int64(input), cacheRead: int64(cache), output: int64(output),
	}
	return last + 1, g, true
}

type antigravityGenerationStatus uint8

const (
	antigravityGenerationDone antigravityGenerationStatus = iota
	antigravityGenerationMissing
	antigravityGenerationBlocked
	antigravityGenerationCopyFailed
)

func (s antigravityGenerationStatus) retry() bool {
	return s == antigravityGenerationBlocked || s == antigravityGenerationCopyFailed
}

var errAntigravityPrivateCopy = errors.New("Antigravity private copy failed")

// A successful lookup also returns a check against the exact files copied.
// A generation can affect agreement even when no field is filled in.
func antigravityGenerations(ctx context.Context, paths platform.AntigravityPaths, root, id string, metrics *Metrics) (map[int64]antigravityGeneration, antigravityGenerationStatus, func() error) {
	if !platform.AntigravityConversationID(id) {
		return nil, antigravityGenerationDone, nil
	}
	file := platform.AntigravityConversationDB(root, id, "")
	before, err := observeAntigravityConversation(paths, file)
	if err != nil {
		return nil, antigravityGenerationBlocked, nil
	}
	if before[0] == nil {
		return nil, antigravityGenerationMissing, nil
	}
	if before[antigravityJournal] != nil || ctx.Err() != nil {
		return nil, antigravityGenerationBlocked, nil
	}
	for _, info := range before {
		if info != nil && info.Size() > antigravityConversationLimit {
			return nil, antigravityGenerationDone, nil
		}
	}
	temp, err := os.MkdirTemp("", "agentdeck-agy-conversation-")
	if err != nil {
		return nil, antigravityGenerationCopyFailed, nil
	}
	defer os.RemoveAll(temp)
	// SQLite opens only a private copy, as for the summary database.
	private := filepath.Join(temp, "conversation.db")
	if err := copyAntigravityConversationSnapshot(ctx, paths, file, private, before, metrics); err != nil {
		if errors.Is(err, errAntigravityPrivateCopy) {
			return nil, antigravityGenerationCopyFailed, nil
		}
		return nil, antigravityGenerationBlocked, nil
	}
	generations, status := readAntigravityGenerations(ctx, private)
	if generations == nil {
		return nil, status, nil
	}
	return generations, status, func() error { return before.validate(paths, file) }
}

func readAntigravityGenerations(ctx context.Context, private string) (map[int64]antigravityGeneration, antigravityGenerationStatus) {
	dsn := (&url.URL{Scheme: "file", Path: private, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	defer db.Close()
	var ordinary bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM main.sqlite_schema WHERE name='gen_metadata' AND type='table'
AND upper(ltrim(sql)) NOT LIKE 'CREATE VIRTUAL%')`).Scan(&ordinary)
	if err != nil || !ordinary {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	hasData, err := antigravityGenerationDataColumn(ctx, db)
	if err != nil || !hasData {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	rows, err := db.QueryContext(ctx, `SELECT data FROM main.gen_metadata
WHERE typeof(data)='blob' AND length(data) BETWEEN 1 AND `+strconv.Itoa(antigravityGenerationLimit))
	if err != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	defer rows.Close()
	generations := map[int64]antigravityGeneration{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, transientAntigravitySQLite(ctx, err)
		}
		step, generation, ok := decodeAntigravityGeneration(data)
		if !ok {
			continue
		}
		if prior, seen := generations[step]; seen && prior != generation {
			generation = antigravityGeneration{disputed: true}
		}
		generations[step] = generation
	}
	if err := rows.Err(); err != nil || ctx.Err() != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	return generations, antigravityGenerationDone
}

// The PRAGMA statement cannot be shadowed by a native schema object.
func antigravityGenerationDataColumn(ctx context.Context, db *sql.DB) (bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA main.table_xinfo('gen_metadata')`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, primaryKey, hidden int
		var name, kind string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey, &hidden); err != nil {
			return false, err
		}
		if name == "data" && strings.EqualFold(kind, "BLOB") && hidden == 0 {
			return true, nil
		}
	}
	return false, rows.Err()
}

func transientAntigravitySQLite(ctx context.Context, err error) antigravityGenerationStatus {
	if ctx.Err() != nil {
		return antigravityGenerationBlocked
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() & 0xff {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_INTERRUPT:
			return antigravityGenerationBlocked
		}
	}
	return antigravityGenerationDone
}

const antigravityJournal = 3

var antigravityConversationSuffixes = [...]string{"", "-wal", "-shm", "-journal"}

type antigravityConversationFiles [len(antigravityConversationSuffixes)]os.FileInfo

func observeAntigravityConversation(paths platform.AntigravityPaths, file string) (antigravityConversationFiles, error) {
	var files antigravityConversationFiles
	for i, suffix := range antigravityConversationSuffixes {
		f, err := paths.OpenConversationDB(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return files, err
		}
		info, err := f.Stat()
		_ = f.Close()
		if err != nil {
			return files, err
		}
		files[i] = info
	}
	return files, nil
}

func sameAntigravityConversationFile(before, after os.FileInfo) bool {
	if before == nil || after == nil {
		return before == nil && after == nil
	}
	_, beforeChange, _ := FileGeneration(before)
	_, afterChange, _ := FileGeneration(after)
	return os.SameFile(before, after) && before.Size() == after.Size() &&
		before.ModTime().Equal(after.ModTime()) && beforeChange == afterChange
}

func copyAntigravityConversationSnapshot(ctx context.Context, paths platform.AntigravityPaths, file, private string, before antigravityConversationFiles, metrics *Metrics) error {
	for i, suffix := range antigravityConversationSuffixes[:antigravityJournal] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if before[i] != nil {
			if err := copyAntigravityConversation(ctx, paths, file+suffix, private+suffix, before[i], metrics); err != nil {
				return err
			}
		}
	}
	// A checkpoint can change the main file between sidecar copies, and
	// creating a rollback journal may expose uncommitted pages in the main file.
	if err := before.validate(paths, file); err != nil {
		return err
	}
	return ctx.Err()
}

func (before antigravityConversationFiles) validate(paths platform.AntigravityPaths, file string) error {
	after, err := observeAntigravityConversation(paths, file)
	if err != nil {
		return ErrSourceChanged
	}
	for i := range before {
		if !sameAntigravityConversationFile(before[i], after[i]) {
			return ErrSourceChanged
		}
	}
	return nil
}

func copyAntigravityConversation(ctx context.Context, paths platform.AntigravityPaths, path, target string, expected os.FileInfo, metrics *Metrics) error {
	f, err := paths.OpenConversationDB(path)
	if err != nil {
		return err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !sameAntigravityConversationFile(expected, before) {
		return ErrSourceChanged
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Join(errAntigravityPrivateCopy, err)
	}
	snapshot := contextReader{ctx, metrics.MeasureRead(readset.Reader(f, readset.Domain(ctx), path, "discovery", "generation_snapshot"), ReadSnapshot)}
	_, err = io.CopyN(out, snapshot, before.Size())
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.Join(errAntigravityPrivateCopy, err)
	}
	return nil
}

// antigravityCompletion shares one evidence pass and one database lookup per read.
type antigravityCompletion struct {
	ctx                       context.Context
	source                    *AntigravitySource
	recovery                  *antigravityRecovery
	metrics                   *Metrics
	loaded, checked, verified bool
	conflict                  bool
	status                    antigravityGenerationStatus
	failureKey                string
	generations               map[int64]antigravityGeneration
	validateGenerations       func() error
	primary, replicas         map[int64]antigravityStepEvidence
}

func (c *antigravityCompletion) load() {
	if !c.loaded {
		c.loaded = true
		snapshot := c.source.generationSnapshotKey()
		c.generations, c.status, c.validateGenerations = c.source.loadGenerations(c.ctx, c.metrics)
		if c.status.retry() {
			c.failureKey = snapshot
		}
	}
}

func (r AntigravityRecord) needsGeneration() bool {
	return r.Kind == "PLANNER_RESPONSE" && (!r.hasCounts ||
		r.counted() && AntigravityModelName(r.Model) == "")
}

func (r AntigravityRecord) counted() bool {
	return r.LogicalInput != nil && r.Output != nil && *r.LogicalInput <= math.MaxInt64-*r.Output
}

func (c *antigravityCompletion) complete(r AntigravityRecord) AntigravityRecord {
	needsGeneration := r.needsGeneration()
	if name := AntigravityModelName(r.Model); name != "" {
		r.Model = name
	}
	if !needsGeneration {
		return r
	}
	c.load()
	g, found := c.generations[*r.Step]
	if !found || g.disputed || r.hasCounts && (g.model == "" || !g.matches(r.Input, r.CacheRead, r.Output)) {
		return r
	}
	if !c.checked {
		_ = c.checkEvidence()
	}
	if c.primary == nil || c.primary[*r.Step].withheld || !r.hasCounts && !c.verified {
		return r
	}
	if AntigravityModelName(r.Model) == "" && g.model != "" {
		r.Model = g.model
	}
	if !r.hasCounts {
		logicalInput := g.input + g.cacheRead
		r.Input, r.CacheRead, r.Output, r.LogicalInput = &g.input, &g.cacheRead, &g.output, &logicalInput
	}
	return r
}

func (g antigravityGeneration) matches(input, cache, output *int64) bool {
	return *input == g.input && *cache == g.cacheRead && *output == g.output
}

func (g antigravityGeneration) evidence() antigravityStepEvidence {
	return antigravityStepEvidence{fields: [5]antigravityFieldEvidence{
		{}, {value: g.model}, {value: strconv.FormatInt(g.input, 10)},
		{value: strconv.FormatInt(g.cacheRead, 10)}, {value: strconv.FormatInt(g.output, 10)},
	}}
}

func (a *AntigravitySource) conversationDB() (root, id string, ok bool) {
	logs := filepath.Dir(a.observation.Path)
	root = filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(logs))))
	id = filepath.Base(filepath.Dir(filepath.Dir(logs)))
	return root, id, platform.AntigravityConversationID(id) &&
		platform.AntigravityLogPath(root, id, filepath.Base(a.observation.Path)) == a.observation.Path
}

func (a *AntigravitySource) loadGenerations(ctx context.Context, metrics *Metrics) (map[int64]antigravityGeneration, antigravityGenerationStatus, func() error) {
	root, id, ok := a.conversationDB()
	if !ok {
		return nil, antigravityGenerationDone, nil
	}
	return antigravityGenerations(ctx, a.paths, root, id, metrics)
}

// This fingerprint only schedules a retry. The no-follow snapshot reader
// independently verifies admission and compares the identities it actually opens.
func (a *AntigravitySource) generationSnapshotKey() string {
	root, id, ok := a.conversationDB()
	if !ok {
		return ""
	}
	file := platform.AntigravityConversationDB(root, id, "")
	var files [len(antigravityConversationSuffixes)]Source
	for i, suffix := range antigravityConversationSuffixes {
		path := file + suffix
		info, err := os.Lstat(path)
		if err != nil {
			files[i] = Source{Path: path, Identity: err.Error()}
			continue
		}
		files[i] = ObserveSource(Antigravity, path, 0, info)
	}
	return FingerprintSources(files[:])
}

// checkEvidence uses the same recovery decision as delivery. Only a sibling
// that supplies a recovered record can add evidence to the selected log.
func (c *antigravityCompletion) checkEvidence() error {
	c.checked = true
	a := c.source
	if a.observation.Size > antigravityFullLogLimit {
		return nil
	}
	primary := make(map[int64]antigravityStepEvidence)
	record := func(r AntigravityRecord) {
		if r.Kind == "PLANNER_RESPONSE" {
			if r.needsGeneration() {
				c.load()
			}
			addAntigravityEvidence(primary, r)
		}
	}
	capture, err := c.readEvidence(a.observation, a.fallback, c.recovery, record)
	if err != nil {
		return err
	}
	if capture.Recovered > 0 {
		if _, err := c.readEvidence(c.recovery.source, false, nil, record); err != nil {
			return err
		}
	}
	c.primary, c.verified = primary, true
	for step, evidence := range primary {
		replica, replicated := c.replicas[step]
		g, found := c.generations[step]
		model := evidence.fields[antigravityModelEvidence]
		explicitConflict := model.disputed || model.differs(g.model)
		replicaConflict := evidence.conflictsWith(replica)
		if found && !g.disputed {
			generation := g.evidence()
			if evidence.counted && evidence.countsConflict(generation) {
				c.verified = false
			}
			replicaConflict = replicaConflict || replicated && evidence.candidate && !explicitConflict && replica.conflictsWith(generation)
		}
		if evidence.invalidCounts || evidence.counted && g.disputed {
			c.verified = false
		}
		c.conflict = c.conflict || replicaConflict
		evidence.withheld = explicitConflict || replicaConflict
		primary[step] = evidence
	}
	return nil
}

func (c *antigravityCompletion) readEvidence(source Source, fallback bool, recovery *antigravityRecovery, consume func(AntigravityRecord)) (AntigravityCapture, error) {
	paths := c.source.paths
	capture, err := readAntigravityLog(readset.Replica(c.ctx, source.Path), paths, source, AntigravityCheckpoint{}, fallback, nil, consume, recovery, c.metrics)
	if err != nil {
		return capture, err
	}
	if current, err := observeAntigravity(paths, source.Path); err != nil || current != source {
		return capture, ErrSourceChanged
	}
	return capture, c.ctx.Err()
}
