package ingest

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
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

// decodeAntigravityGeneration reads the step, the token counts and the model
// of one generation record. It reports false for a record that states no
// step or no usage, or that is not the expected message.
func decodeAntigravityGeneration(data []byte) (step int64, g antigravityGeneration, ok bool) {
	type generationBody struct {
		enum, gateway, display, lastStep string
		hasStep, hasUsage                bool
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
			if !protoFields(bytes, func(field, wire int, number uint64, _ []byte) bool {
				switch field {
				case 2, 3, 5:
					if wire != 0 {
						return false
					}
					parsed[field] = number
				}
				return true
			}) {
				return false
			}
			if !body.hasUsage {
				body.counts, body.hasUsage = parsed, true
			}
		case 19:
			body.gateway = string(bytes)
		case 21:
			body.display = string(bytes)
		case 20:
			var key, value string
			if !protoFields(bytes, func(field, wire int, _ uint64, bytes []byte) bool {
				switch field {
				case 1, 2:
					if wire != 2 {
						return false
					}
					if field == 1 {
						key = string(bytes)
					} else {
						value = string(bytes)
					}
				}
				return true
			}) {
				return false
			}
			switch key {
			case "model_enum":
				body.enum = value
			case "last_step_index":
				body.lastStep, body.hasStep = value, true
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
		// Validate repeated bodies while keeping the first body's facts.
		if body == nil {
			body = parsed
		}
		return true
	})
	if !valid || body == nil || !body.hasUsage || !body.hasStep {
		return 0, g, false
	}
	last, err := strconv.ParseInt(body.lastStep, 10, 64)
	if err != nil || last < 0 || last >= 1<<62 {
		return 0, g, false
	}
	input, cache, output := body.counts[2], body.counts[5], body.counts[3]
	if input > math.MaxInt64 || cache > math.MaxInt64-input || output > math.MaxInt64-input-cache {
		return 0, g, false
	}
	g = antigravityGeneration{
		model: antigravityGenerationModel(body.enum, body.gateway, body.display),
		input: int64(input), cacheRead: int64(cache), output: int64(output),
	}
	return last + 1, g, true
}

// antigravityGenerations returns the usable generations and whether a transient
// database failure warrants reading the same transcript again.
func antigravityGenerations(ctx context.Context, paths platform.AntigravityPaths, root, id string) (map[int64]antigravityGeneration, bool) {
	if !platform.AntigravityConversationID(id) {
		return nil, false
	}
	file := platform.AntigravityConversationDB(root, id, "")
	before, err := observeAntigravityConversation(paths, file)
	if err != nil {
		return nil, true
	}
	if before[0] == nil {
		return nil, false
	}
	if before[antigravityJournal] != nil || ctx.Err() != nil {
		return nil, true
	}
	for _, info := range before {
		if info != nil && info.Size() > antigravityConversationLimit {
			return nil, false
		}
	}
	temp, err := os.MkdirTemp("", "agentdeck-agy-conversation-")
	if err != nil {
		return nil, true
	}
	defer os.RemoveAll(temp)
	// SQLite opens only a private copy, as for the summary database.
	private := filepath.Join(temp, "conversation.db")
	if err := copyAntigravityConversationSnapshot(ctx, paths, file, private, before); err != nil {
		return nil, true
	}
	dsn := (&url.URL{Scheme: "file", Path: private, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	defer db.Close()
	var kind string
	var hasData bool
	err = db.QueryRowContext(ctx, `SELECT type, EXISTS (
SELECT 1 FROM pragma_table_xinfo('gen_metadata', 'main')
WHERE name='data' AND upper(type)='BLOB' AND hidden=0
) FROM pragma_table_list WHERE schema='main' AND name='gen_metadata'`).Scan(&kind, &hasData)
	if err != nil || kind != "table" || !hasData {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	rows, err := db.QueryContext(ctx, `SELECT data FROM main.gen_metadata
WHERE typeof(data)='blob' AND length(data) BETWEEN 1 AND `+strconv.Itoa(antigravityGenerationLimit))
	if err != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	defer rows.Close()
	generations := map[int64]antigravityGeneration{}
	disputed := map[int64]bool{}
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
			disputed[step] = true
		}
		generations[step] = generation
	}
	if err := rows.Err(); err != nil || ctx.Err() != nil {
		return nil, transientAntigravitySQLite(ctx, err)
	}
	for step := range disputed {
		delete(generations, step)
	}
	return generations, false
}

func transientAntigravitySQLite(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() & 0xff {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_INTERRUPT:
			return true
		}
	}
	return false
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

func copyAntigravityConversationSnapshot(ctx context.Context, paths platform.AntigravityPaths, file, private string, before antigravityConversationFiles) error {
	for i, suffix := range antigravityConversationSuffixes[:antigravityJournal] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if before[i] != nil {
			if err := copyAntigravityConversation(paths, file+suffix, private+suffix, before[i]); err != nil {
				return err
			}
		}
	}
	// A checkpoint can change the main file between sidecar copies, and
	// creating a rollback journal may expose uncommitted pages in the main file.
	after, err := observeAntigravityConversation(paths, file)
	if err != nil {
		return err
	}
	for i := range before {
		if !sameAntigravityConversationFile(before[i], after[i]) {
			return ErrSourceChanged
		}
	}
	return ctx.Err()
}

func copyAntigravityConversation(paths platform.AntigravityPaths, path, target string, expected os.FileInfo) error {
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
		return err
	}
	_, err = io.CopyN(out, f, before.Size())
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// antigravityCompletion shares the database snapshot and verification result
// between duplicate comparison and delivery for one read.
type antigravityCompletion struct {
	ctx                       context.Context
	source                    *AntigravitySource
	recovery                  *antigravityRecovery
	loaded, checked, verified bool
	retry, conflict           bool
	generations               map[int64]antigravityGeneration
	replicas                  map[int64][]antigravityStepEvidence
}

func (c *antigravityCompletion) complete(r AntigravityRecord) AntigravityRecord {
	if r.Kind != "PLANNER_RESPONSE" || r.Step == nil {
		return r
	}
	name := AntigravityModelName(r.Model)
	if name != "" {
		r.Model = name
	}
	counted := r.Input != nil && r.CacheRead != nil && r.Output != nil
	uncounted := r.Input == nil && r.CacheRead == nil && r.Output == nil
	if !uncounted && (!counted || name != "") {
		return r
	}
	if !c.loaded {
		c.loaded = true
		c.generations, c.retry = c.source.loadGenerations(c.ctx)
	}
	g, found := c.generations[*r.Step]
	if !found || name != "" && g.model != "" && name != g.model {
		return r
	}
	if counted && (g.model == "" || !g.matches(r.Input, r.CacheRead, r.Output)) {
		return r
	}
	if uncounted {
		if !c.checked {
			c.checked = true
			c.verified = c.verifyCounts()
		}
		if !c.verified {
			return r
		}
	}
	if name == "" && g.model != "" {
		for _, replica := range c.replicas[*r.Step] {
			if replica.model != "" && replica.model != g.model {
				c.conflict = true
				return r
			}
		}
		r.Model = g.model
	}
	if uncounted {
		logicalInput := g.input + g.cacheRead
		r.Input, r.CacheRead, r.Output, r.LogicalInput = &g.input, &g.cacheRead, &g.output, &logicalInput
	}
	return r
}

func (g antigravityGeneration) matches(input, cache, output *int64) bool {
	return *input == g.input && *cache == g.cacheRead && *output == g.output
}

func (a *AntigravitySource) loadGenerations(ctx context.Context) (map[int64]antigravityGeneration, bool) {
	logs := filepath.Dir(a.observation.Path)
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(logs))))
	id := filepath.Base(filepath.Dir(filepath.Dir(logs)))
	if platform.AntigravityLogPath(root, id, filepath.Base(a.observation.Path)) != a.observation.Path {
		return nil, false
	}
	return antigravityGenerations(ctx, a.paths, root, id)
}

// verifyCounts checks every counted occurrence with a generation, including
// the prefix before a resumed cursor. A missing generation is a coverage gap.
func (c *antigravityCompletion) verifyCounts() bool {
	agrees := func(r antigravityCountRecord) bool {
		if r.kind != "PLANNER_RESPONSE" || r.step == nil || r.input == nil || r.cache == nil || r.output == nil ||
			*r.input > math.MaxInt64-*r.cache {
			return true
		}
		g, found := c.generations[*r.step]
		return !found || g.matches(r.input, r.cache, r.output)
	}
	var usedFull bool
	var torn int64
	last := int64(-1)
	verified := verifyAntigravityCountLog(c.ctx, c.source.paths, c.source.observation, func(r antigravityCountRecord, malformed bool) bool {
		if malformed {
			torn++
		}
		if r.step != nil {
			if !usedFull && c.recovery != nil && torn > 0 && *r.step-last-1 == torn {
				usedFull = true
				full, err := c.recovery.observe()
				if err != nil || full.Path != "" && !verifyAntigravityCountLog(c.ctx, c.source.paths, full, func(r antigravityCountRecord, _ bool) bool {
					return agrees(r)
				}) {
					return false
				}
			}
			last, torn = *r.step, 0
		}
		return agrees(r)
	})
	if verified && usedFull {
		verified = c.recovery.validate() == nil
		c.recovery.verified = verified
	}
	return verified
}

func verifyAntigravityCountLog(ctx context.Context, paths platform.AntigravityPaths, source Source, compare func(antigravityCountRecord, bool) bool) bool {
	if source.Size > antigravityFullLogLimit || ctx.Err() != nil {
		return false
	}
	f, err := paths.Open(source.Path)
	if err != nil {
		return false
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !SameGeneration(source, before) {
		return false
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, 0, source.Size), 64<<10)
	for {
		if ctx.Err() != nil {
			return false
		}
		line, err := readAntigravityLine(reader)
		if len(line) > 0 && line[len(line)-1] == '\n' {
			r, valid := readAntigravityCountRecord(line)
			if !compare(r, !valid) {
				return false
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false
		}
	}
	after, err := observeAntigravity(paths, source.Path)
	return err == nil && after == source && ctx.Err() == nil
}

type antigravityCountRecord struct {
	kind                       string
	step, input, cache, output *int64
}

type discardAntigravityJSON struct{}

func (discardAntigravityJSON) UnmarshalJSON([]byte) error { return nil }

// Use exact field names, as in the native reader, and discard payloads while
// traversing each line. The only retained values are the kind and counts.
func readAntigravityCountRecord(line []byte) (r antigravityCountRecord, valid bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return r, true
	}
	if !json.Valid(line) {
		return r, false
	}
	if trimmed[0] != '{' {
		return r, true
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	_, _ = decoder.Token()
	for decoder.More() {
		key, _ := decoder.Token()
		var target **int64
		switch key {
		case "type":
			var raw json.RawMessage
			_ = decoder.Decode(&raw)
			r.kind = ""
			_ = json.Unmarshal(raw, &r.kind)
			continue
		case "step_index":
			target = &r.step
		case "input_tokens":
			target = &r.input
		case "cache_read_tokens":
			target = &r.cache
		case "output_tokens":
			target = &r.output
		default:
			_ = decoder.Decode(&discardAntigravityJSON{})
			continue
		}
		var raw json.RawMessage
		_ = decoder.Decode(&raw)
		*target = nil
		if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil && n >= 0 {
			*target = &n
		}
	}
	if r.step == nil || r.kind != "PLANNER_RESPONSE" {
		switch r.kind {
		case "CHECKPOINT", "SYSTEM_MESSAGE", "EPHEMERAL_MESSAGE":
		default:
			if r.step == nil || r.kind != "USER_INPUT" {
				r.step = antigravityLineStep(line)
			}
		}
		// Step-only fallback can bound torn recovery, but cannot make a
		// planner response with an invalid step eligible for count comparison.
		r.kind = ""
	}
	return r, true
}
