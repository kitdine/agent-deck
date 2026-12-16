package quota

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultClaudeProseTimeout bounds the `claude -p "/usage"` probe.
const DefaultClaudeProseTimeout = 25 * time.Second

// claudeProseCommandArgs names the executable and arguments ProbeClaudeProse
// runs. Package-level so tests can substitute a fake process (CLA-R1-F4) —
// no test in this package points it at the real "claude" binary.
var claudeProseCommandArgs = []string{"claude", "-p", "/usage"}

// ClaudeProseResult is `claude -p "/usage"` mapped onto the domain (C4).
type ClaudeProseResult struct {
	Windows []Observation
	// A reported model with an unreadable value must not be pruned as absent.
	unparsedModelKeys []string
}

func (r ClaudeProseResult) reportedWindowKeys() []string {
	return append(observedWindowKeys(r.Windows), r.unparsedModelKeys...)
}

// ClaudeFailureKind distinguishes why a Claude prose probe did not produce a
// result, mirroring CodexFailureKind's classification for C2/C4/C6's closed
// reason set: spawn failure, non-zero exit, and deadline are all
// probe_failed; a shape change ParseClaudeProse rejects is parse_failed —
// distinct outcomes a caller must be able to tell apart (C6), not one
// generic wrapped error a caller can only classify by matching text.
type ClaudeFailureKind int

const (
	ClaudeFailureSpawn ClaudeFailureKind = iota + 1
	ClaudeFailureExit
	ClaudeFailureDeadline
	ClaudeFailureParse
)

func (k ClaudeFailureKind) String() string {
	switch k {
	case ClaudeFailureSpawn:
		return "spawn"
	case ClaudeFailureExit:
		return "exit"
	case ClaudeFailureDeadline:
		return "deadline"
	case ClaudeFailureParse:
		return "parse"
	default:
		return "unknown"
	}
}

// Reason maps a failure kind to C6's closed reason set. A parse failure
// (C4's all-or-nothing shape check) is parse_failed; every other kind — the
// process never started, exited before producing output, or the deadline
// expired — is probe_failed.
func (k ClaudeFailureKind) Reason() Reason {
	if k == ClaudeFailureParse {
		return ReasonParseFailed
	}
	return ReasonProbeFailed
}

// ClaudeFailureError reports a classified Claude prose probe failure. Err is
// the underlying cause and remains matchable via errors.Unwrap.
type ClaudeFailureError struct {
	Kind ClaudeFailureKind
	Err  error
}

func (e *ClaudeFailureError) Error() string {
	return "claude prose probe failed (" + e.Kind.String() + ")"
}

func (e *ClaudeFailureError) Unwrap() error { return e.Err }

// ProseParseError is the redacted detail for an unsupported usage response.
type ProseParseError struct {
	Detail FailureDetail
}

func (e *ProseParseError) Error() string {
	switch e.Detail {
	case DetailMissingLine, DetailShapeInvalid, DetailTimezoneUnresolved:
		return string(e.Detail)
	default:
		return "claude prose parse failed"
	}
}

// ProbeClaudeProse is the compatibility entry point for the existing scheduler.
func ProbeClaudeProse(ctx context.Context, observedAt time.Time, timeout time.Duration) (ClaudeProseResult, error) {
	probe, err := NewClaudeProbe()
	if err != nil {
		return ClaudeProseResult{}, err
	}
	return probe.probeUsage(ctx, observedAt, timeout)
}

// Only the explicit login prompt establishes authentication failure. The
// stderr capture is bounded and longer output cannot match the prompt.
type claudeLoginOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (o *claudeLoginOutput) Write(p []byte) (int, error) {
	const maxBytes = 256
	if !o.truncated {
		remaining := maxBytes - o.buffer.Len()
		o.truncated = len(p) > remaining
		_, _ = o.buffer.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

func (o *claudeLoginOutput) loginRequired() bool {
	return !o.truncated && claudeLoginRequired(o.buffer.String())
}

func claudeLoginRequired(output string) bool {
	text := strings.ToLower(strings.TrimSpace(output))
	switch strings.TrimPrefix(text, "error: ") {
	case "not logged in", "not logged in. please run /login", "not logged in · please run /login":
		return true
	default:
		return false
	}
}

// claudeProseLinePattern matches shared and per-model usage lines, e.g.:
//
//	Current session: 22% used · resets Sep 9 at 1:50am (America/Los_Angeles)
//	Current week (all models): 3% used · resets Sep 15 at 8pm (America/Los_Angeles)
//	Current session: 32% used · 1h 3m of 5h · resets Dec 9 at 11:40am (America/Los_Angeles)
//	Current week (all models): 44% used · day 4 of 7 · resets Dec 12 at 7pm (America/Los_Angeles)
//
// The parser is strict (C4): a shape change is a reported parse failure,
// never degraded to a looser pattern that would match future copy by
// accident with no signal that the source changed.
var claudeProseLinePattern = regexp.MustCompile(
	`^(Current session|Current week \((.*)\)): (\d+(?:\.\d+)?)% used · ` +
		`(?:(?:((?:[0-4]h [1-5]?[0-9]m|5h 0m) of 5h)|(day [1-7] of 7)) · )?` +
		`resets ([A-Za-z]+ \d{1,2}) at (\d{1,2}(?::\d{2})?(?:am|pm)) \(([^)]+)\)$`,
)

const claudeProseModelPrefix = "Current week ("

// Recognize a reported model even when its usage text cannot be parsed.
func claudeProseReportedModelKey(line string) string {
	label := strings.TrimPrefix(line, claudeProseModelPrefix)
	depth := 1
	for i, c := range label {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return claudeModelWindowKey(label[:i])
			}
		}
	}
	return ""
}

// ParseClaudeProse requires both shared windows and accepts additional weekly
// model windows in the order Claude reports them.
func ParseClaudeProse(output string, observedAt time.Time) (ClaudeProseResult, error) {
	var sessionLine, weekLine string
	var modelLines []string
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "Current session:"):
			sessionLine = line
		case strings.HasPrefix(line, "Current week (all models):"):
			weekLine = line
		case strings.HasPrefix(line, claudeProseModelPrefix):
			modelLines = append(modelLines, line)
		}
	}
	if sessionLine == "" || weekLine == "" {
		return ClaudeProseResult{}, &ProseParseError{Detail: DetailMissingLine}
	}

	session, err := parseClaudeProseLine(sessionLine, observedAt)
	if err != nil {
		return ClaudeProseResult{}, err
	}
	week, err := parseClaudeProseLine(weekLine, observedAt)
	if err != nil {
		return ClaudeProseResult{}, err
	}

	windows := []Observation{
		mapClaudeProseWindow(session, observedAt, 0),
		mapClaudeProseWindow(week, observedAt, 1),
	}
	seen := make(map[string]bool)
	var unparsedModelKeys []string
	for _, line := range modelLines {
		model, err := parseClaudeProseLine(line, observedAt)
		if err != nil {
			if key := claudeProseReportedModelKey(line); key != "" {
				unparsedModelKeys = append(unparsedModelKeys, key)
			}
			continue
		}
		if model.windowKey == "" || seen[model.windowKey] {
			continue
		}
		seen[model.windowKey] = true
		windows = append(windows, mapClaudeProseWindow(model, observedAt, len(windows)))
	}
	return ClaudeProseResult{Windows: windows, unparsedModelKeys: unparsedModelKeys}, nil
}

type claudeProseLine struct {
	windowKey   string
	model       string
	usedPercent float64
	resetsAt    time.Time
}

func parseClaudeProseLine(line string, now time.Time) (claudeProseLine, error) {
	matches := claudeProseLinePattern.FindStringSubmatch(line)
	if matches == nil {
		return claudeProseLine{}, &ProseParseError{Detail: DetailShapeInvalid}
	}
	label, model := matches[1], strings.TrimSpace(matches[2])
	percentText, sessionProgress, weekProgress := matches[3], matches[4], matches[5]
	dateText, timeText, zoneName := matches[6], matches[7], matches[8]

	var windowKey string
	switch label {
	case "Current session":
		windowKey = ClaudeWindowFiveHour
	case "Current week (all models)":
		windowKey = ClaudeWindowSevenDay
		model = ""
	default:
		windowKey = claudeModelWindowKey(model)
	}
	// Only the two shared windows report progress, each in its own units.
	if (sessionProgress != "" && windowKey != ClaudeWindowFiveHour) ||
		(weekProgress != "" && windowKey != ClaudeWindowSevenDay) {
		return claudeProseLine{}, &ProseParseError{Detail: DetailShapeInvalid}
	}

	percent, err := strconv.ParseFloat(percentText, 64)
	if err != nil {
		return claudeProseLine{}, &ProseParseError{Detail: DetailShapeInvalid}
	}

	location, err := time.LoadLocation(zoneName)
	if err != nil {
		return claudeProseLine{}, &ProseParseError{Detail: DetailTimezoneUnresolved}
	}
	resetsAt, err := resolveClaudeProseInstant(dateText, timeText, location, now)
	if err != nil {
		return claudeProseLine{}, err
	}

	return claudeProseLine{windowKey: windowKey, model: model, usedPercent: percent, resetsAt: resetsAt}, nil
}

// resolveClaudeProseInstant resolves a year-less "Sep 9 at 1:50am" against
// the named zone (never the local one — the two differ for any user whose
// machine zone is not their account zone, per C4). The prose carries no
// year, so one is inferred from now, in that zone; an instant that would
// otherwise land more than a day in the past is rolled forward a year,
// handling the case where the reset date is observed just before a
// year boundary (e.g. "resets Jan 2" seen in late December).
// claudeProseTimeLayouts covers both observed shapes: minutes present
// ("1:50am") and the on-the-hour form with no minutes ("8pm").
var claudeProseTimeLayouts = []string{"Jan 2 3:04pm 2006", "Jan 2 3pm 2006"}

func resolveClaudeProseInstant(dateText, timeText string, location *time.Location, now time.Time) (time.Time, error) {
	nowInZone := now.In(location)
	candidate := dateText + " " + timeText + " " + strconv.Itoa(nowInZone.Year())
	var parsed time.Time
	var err error
	for _, layout := range claudeProseTimeLayouts {
		parsed, err = time.ParseInLocation(layout, candidate, location)
		if err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, &ProseParseError{Detail: DetailTimezoneUnresolved}
	}
	if parsed.Before(nowInZone.Add(-24 * time.Hour)) {
		parsed = parsed.AddDate(1, 0, 0)
	}
	return parsed.UTC(), nil
}

// vendorOrder is a stable, assigned order (0=session/five_hour,
// 1=week/seven_day), not vendor data: the prose route has no vendor order of
// its own, but Store.Windows sorts by vendor_order, and both Claude routes
// must agree on that order so a mixed-source client never shows week before
// session merely because of insertion order (QD-R1-F3's sibling gap on the
// status-line route).
func mapClaudeProseWindow(line claudeProseLine, observedAt time.Time, vendorOrder int) Observation {
	minutes, reason := ClaudeWindowMinutes(line.windowKey)
	return Observation{
		Client: ClientClaude, WindowKey: line.windowKey, Pool: "claude", Slot: line.windowKey, Source: SourceClaudeProse,
		ObservedAt: observedAt, WindowMinutes: minutes, WindowMinutesReason: reason,
		VendorOrder: vendorOrder, UsedPercent: line.usedPercent, ResetsAt: line.resetsAt, Label: line.model,
	}
}
