package ingest

import (
	"context"
	"database/sql"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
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
func protoFields(data []byte, visit func(field int, wire int, number uint64, bytes []byte)) bool {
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
			if n == 0 {
				return false
			}
			visit(field, wire, value, nil)
			data = data[n:]
		case 1, 5:
			size := 8
			if wire == 5 {
				size = 4
			}
			if len(data) < size {
				return false
			}
			data = data[size:]
		case 2:
			size, n := protoVarint(data)
			if n == 0 || size > uint64(len(data)-n) {
				return false
			}
			visit(field, wire, 0, data[n:n+int(size)])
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
	var body []byte
	if !protoFields(data, func(field, wire int, _ uint64, bytes []byte) {
		if field == 1 && wire == 2 && body == nil {
			body = bytes
		}
	}) || body == nil {
		return 0, g, false
	}
	var usage []byte
	var enum, gateway, display, lastStep string
	var hasStep bool
	valid := protoFields(body, func(field, wire int, _ uint64, bytes []byte) {
		if wire != 2 {
			return
		}
		switch field {
		case 4:
			if usage == nil {
				usage = bytes
			}
		case 19:
			gateway = string(bytes)
		case 21:
			display = string(bytes)
		case 20:
			var key, value string
			if !protoFields(bytes, func(field, wire int, _ uint64, bytes []byte) {
				if wire == 2 && field == 1 {
					key = string(bytes)
				} else if wire == 2 && field == 2 {
					value = string(bytes)
				}
			}) {
				return
			}
			switch key {
			case "model_enum":
				enum = value
			case "last_step_index":
				lastStep, hasStep = value, true
			}
		}
	})
	if !valid || usage == nil || !hasStep {
		return 0, g, false
	}
	last, err := strconv.ParseInt(lastStep, 10, 64)
	if err != nil || last < 0 || last >= 1<<62 {
		return 0, g, false
	}
	counts := map[int]uint64{}
	if !protoFields(usage, func(field, wire int, number uint64, _ []byte) {
		if wire == 0 {
			counts[field] = number
		}
	}) {
		return 0, g, false
	}
	for _, field := range []int{2, 3, 5} {
		if counts[field] >= 1<<62 {
			return 0, g, false
		}
	}
	g = antigravityGeneration{
		model: antigravityGenerationModel(enum, gateway, display),
		input: int64(counts[2]), cacheRead: int64(counts[5]), output: int64(counts[3]),
	}
	return last + 1, g, true
}

// antigravityGenerations reads the generation records of one conversation by
// the step of the planner response each describes. It is best effort: a
// database that is missing, too large, changing or of another shape yields
// nothing. A step that two records describe differently is left out.
func antigravityGenerations(ctx context.Context, paths platform.AntigravityPaths, root, id string) map[int64]antigravityGeneration {
	if !platform.AntigravityConversationID(id) {
		return nil
	}
	temp, err := os.MkdirTemp("", "agentdeck-agy-conversation-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(temp)
	// SQLite opens only a private copy, as for the summary database.
	private := filepath.Join(temp, "conversation.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		copied, err := copyAntigravityConversation(paths, platform.AntigravityConversationDB(root, id, suffix), private+suffix)
		if err != nil || suffix == "" && !copied {
			return nil
		}
	}
	dsn := (&url.URL{Scheme: "file", Path: private, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT data FROM main.gen_metadata
WHERE typeof(data)='blob' AND length(data) BETWEEN 1 AND `+strconv.Itoa(antigravityGenerationLimit))
	if err != nil {
		return nil
	}
	defer rows.Close()
	generations := map[int64]antigravityGeneration{}
	disputed := map[int64]bool{}
	for rows.Next() {
		var data []byte
		if rows.Scan(&data) != nil {
			return nil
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
	if rows.Err() != nil {
		return nil
	}
	for step := range disputed {
		delete(generations, step)
	}
	return generations
}

func copyAntigravityConversation(paths platform.AntigravityPaths, path, target string) (bool, error) {
	f, err := paths.OpenConversationDB(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || before.Size() > antigravityConversationLimit {
		return false, errAntigravitySummary
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	_, err = io.CopyN(out, f, before.Size())
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil && !(before.Size() == 0 && err == io.EOF) {
		return false, err
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return false, ErrSourceChanged
	}
	return true, nil
}

// completeFromGenerations returns a consumer that completes a planner
// response from the conversation database before passing it on. The database
// is read once, when the first incomplete response arrives.
//
// A response that carries its token counts takes a model only from a
// generation with the same three counts. A response without any count has
// nothing to compare, so it is completed only when every response of the log
// that carries counts and has a generation agrees with it. A counted response
// without a generation shows a gap in the database, not a misalignment.
func (a *AntigravitySource) completeFromGenerations(ctx context.Context, consume func(AntigravityRecord)) func(AntigravityRecord) {
	var loaded, countless bool
	var generations map[int64]antigravityGeneration
	return func(r AntigravityRecord) {
		if r.Kind != "PLANNER_RESPONSE" || r.Step == nil {
			consume(r)
			return
		}
		if antigravityEnum(r.Model) {
			if model := antigravityEnumModels[r.Model]; model != "" {
				r.Model = model
			}
		}
		named := r.Model != "" && !antigravityEnum(r.Model)
		counted := r.Input != nil && r.CacheRead != nil && r.Output != nil
		uncounted := r.Input == nil && r.CacheRead == nil && r.Output == nil
		if named && !uncounted {
			consume(r)
			return
		}
		if !loaded {
			loaded = true
			generations, countless = a.loadGenerations(ctx)
		}
		g, found := generations[*r.Step]
		switch {
		case !found:
		case counted:
			if !named && g.model != "" && *r.Input == g.input && *r.CacheRead == g.cacheRead && *r.Output == g.output {
				r.Model = g.model
			}
		case uncounted && countless:
			input, cacheRead, output, total := g.input, g.cacheRead, g.output, g.input+g.cacheRead
			r.Input, r.CacheRead, r.Output, r.LogicalInput = &input, &cacheRead, &output, &total
			if !named && g.model != "" {
				r.Model = g.model
			}
		}
		consume(r)
	}
}

// loadGenerations reads the generations of the conversation and reports
// whether they may complete a response that has no token counts.
func (a *AntigravitySource) loadGenerations(ctx context.Context) (map[int64]antigravityGeneration, bool) {
	logs := filepath.Dir(a.observation.Path)
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(logs))))
	id := filepath.Base(filepath.Dir(filepath.Dir(logs)))
	if platform.AntigravityLogPath(root, id, filepath.Base(a.observation.Path)) != a.observation.Path {
		return nil, false
	}
	generations := antigravityGenerations(ctx, a.paths, root, id)
	if len(generations) == 0 {
		return nil, false
	}
	for step, r := range antigravityFullSteps(ctx, a.paths, a.observation.Path) {
		if r.Kind != "PLANNER_RESPONSE" || r.Input == nil || r.CacheRead == nil || r.Output == nil {
			continue
		}
		if g, found := generations[step]; found && (*r.Input != g.input || *r.CacheRead != g.cacheRead || *r.Output != g.output) {
			return generations, false
		}
	}
	return generations, true
}
