package main

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

const (
	usageColorBrand   = "1;96"
	usageColorToken   = "1;96"
	usageColorCost    = "1;92"
	usageColorSession = "1;95"
	usageColorSuccess = "1;92"
	usageColorWarning = "1;93"
	usageColorError   = "1;91"
	usageColorInfo    = "1;94"
)

// usageTextPrimitives is the shared terminal presentation base for usage
// report commands. It keeps terminal detection and ANSI decisions separate
// from report-specific data layout.
type usageTextPrimitives struct {
	width int
	color bool
}

type usageAlignedColumn struct {
	label string
	value string
	width int
}

// usageAlignColumnRows gives every visible row in one section the same value
// width per column. Values stay intact; usageAlignedColumns moves a complete
// field onto the next line when that shared profile no longer fits.
func usageAlignColumnRows(rows [][]usageAlignedColumn) {
	widths := make([]int, 0)
	for _, row := range rows {
		for index, column := range row {
			if index == len(widths) {
				widths = append(widths, column.width)
			}
			widths[index] = max(widths[index], column.width, statsVisibleWidth(column.value))
		}
	}
	for _, row := range rows {
		for index := range row {
			row[index].width = widths[index]
		}
	}
}

func newUsageTextPrimitives(w io.Writer, noColor bool) usageTextPrimitives {
	file, ok := w.(*os.File)
	terminal := ok && term.IsTerminal(int(file.Fd()))
	width := min(max(usageTerminalWidth(w), statsMinWidth), statsMaxWidth)
	color := terminal && !noColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	return usageTextPrimitives{width: width, color: color}
}

// usageTerminalWidth is the real width, however narrow the terminal is.
func usageTerminalWidth(w io.Writer) int {
	if columns, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && columns > 0 {
		return columns
	}
	if file, ok := w.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		if columns, _, err := term.GetSize(int(file.Fd())); err == nil && columns > 0 {
			return columns
		}
	}
	return statsDefaultWidth
}

func (p usageTextPrimitives) sectionTitle(label string, width int, color string) string {
	plain := label + " "
	return p.style(label, color) + " " + strings.Repeat("─", max(0, width-runewidth.StringWidth(plain)))
}

func (p usageTextPrimitives) style(value, code string) string {
	if !p.color || value == "" {
		return value
	}
	return "\x1b[" + code + "m" + value + "\x1b[0m"
}

func (p usageTextPrimitives) barTrack(filled, width int, color string) string {
	width = max(0, width)
	filled = min(max(0, filled), width)
	return p.style(strings.Repeat("█", filled), color) + strings.Repeat("·", width-filled)
}

func (p usageTextPrimitives) heatmapCell(level int) string {
	level = min(max(0, level), 4)
	glyphs := [...]string{"·", "░", "▒", "▓", "█"}
	colors := [...]string{"", usageColorInfo, usageColorBrand, usageColorSuccess, usageColorWarning}
	if level == 0 {
		return glyphs[level]
	}
	return p.style(glyphs[level], colors[level])
}

func usageMetricColor(metric string) string {
	switch strings.ToLower(metric) {
	case "cost":
		return usageColorCost
	case "sessions":
		return usageColorSession
	default:
		return usageColorToken
	}
}

func usageClientColor(client string) string {
	switch strings.ToLower(client) {
	case "claude":
		return usageColorSession
	case "codex":
		return usageColorToken
	default:
		return usageColorInfo
	}
}

func usageCostColor(complete *string, knownAvailable bool) string {
	if complete == nil || !knownAvailable {
		return usageColorWarning
	}
	return usageColorCost
}

func usageCoverageColor(percent string) string {
	value, err := strconv.ParseFloat(percent, 64)
	if err != nil || value < 100 {
		return usageColorWarning
	}
	return usageColorSuccess
}

func usageJoinColumns(left []string, leftWidth int, right []string, rightWidth, gap int) []string {
	count := max(len(left), len(right))
	lines := make([]string, 0, count)
	for index := 0; index < count; index++ {
		leftLine, rightLine := "", ""
		if index < len(left) {
			leftLine = left[index]
		}
		if index < len(right) {
			rightLine = right[index]
		}
		lines = append(lines, strings.TrimRight(statsPad(leftLine, leftWidth)+strings.Repeat(" ", gap)+statsFit(rightLine, rightWidth), " "))
	}
	return lines
}

// usageAlignedColumns keeps values in fixed-width fields and moves whole
// columns to a continuation line when the terminal cannot fit them together.
// A field wider than the terminal is hard-wrapped without losing its value.
func usageAlignedColumns(width int, columns ...usageAlignedColumn) []string {
	lines := make([]string, 0, len(columns))
	line := ""
	for _, column := range columns {
		valueWidth := max(column.width, statsVisibleWidth(column.value))
		field := column.label + " " + statsPadLeft(column.value, valueWidth)
		if statsVisibleWidth(field) > width {
			if line != "" {
				lines = append(lines, line)
				line = ""
			}
			lines = append(lines, usageWrappedAlignedColumn(width, column)...)
			continue
		}
		candidate := field
		if line != "" {
			candidate = line + "  " + field
		}
		if line != "" && statsVisibleWidth(candidate) > width {
			lines = append(lines, line)
			line = field
			continue
		}
		line = candidate
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// usageWrappedAlignedColumn preserves an over-wide value as a labeled first
// segment followed by indented continuation segments. It intentionally avoids
// the shared alignment padding because that padding is what made the field
// impossible to fit in the first place.
func usageWrappedAlignedColumn(width int, column usageAlignedColumn) []string {
	width = max(1, width)
	prefix := column.label + " "
	if statsVisibleWidth(prefix) >= width {
		return usageHardWrap(prefix+column.value, width)
	}
	segments := usageHardWrap(column.value, width-statsVisibleWidth(prefix))
	lines := make([]string, 0, len(segments))
	for index, segment := range segments {
		if index == 0 {
			lines = append(lines, prefix+segment)
			continue
		}
		lines = append(lines, "  "+segment)
	}
	return lines
}

func usageHardWrap(value string, width int) []string {
	width = max(1, width)
	if value == "" {
		return []string{""}
	}
	lines := make([]string, 0, 1)
	var line strings.Builder
	lineWidth := 0
	for _, runeValue := range value {
		runeWidth := max(0, runewidth.RuneWidth(runeValue))
		if line.Len() > 0 && lineWidth+runeWidth > width {
			lines = append(lines, line.String())
			line.Reset()
			lineWidth = 0
		}
		line.WriteRune(runeValue)
		lineWidth += runeWidth
	}
	if line.Len() > 0 {
		lines = append(lines, line.String())
	}
	return lines
}
