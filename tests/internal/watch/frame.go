//go:build integration

package watch

import (
	"strconv"
	"strings"
)

// Frame holds the visible contents of a watch pane at the time of capture.
type Frame string

// badgeRow locates a badge flush with the right edge of the selected history pane.
func (f Frame) badgeRow() int {
	for i, line := range strings.Split(string(f), "\n") {
		if strings.HasSuffix(line, "]│") && (strings.Contains(line, "[FOLLOW]") || strings.Contains(line, "[SCROLL")) {
			return i
		}
	}
	return -1
}

// Heading identifies the rightmost pane's heading and its separate task description.
func (f Frame) Heading() (heading, description string, ok bool) {
	lines := strings.Split(string(f), "\n")
	row := f.badgeRow()
	if row >= 0 && row+1 < len(lines) {
		top := paneText(lines[row])
		if heading, _, found := strings.CutLast(top, "["); found {
			return strings.TrimSpace(heading), paneText(lines[row+1]), true
		}
	}
	return "", "", false
}

// HistoryStart returns the rows immediately below the task description.
func (f Frame) HistoryStart() (row int, first, second string) {
	lines := strings.Split(string(f), "\n")
	if badge := f.badgeRow(); badge >= 0 && badge+3 < len(lines) {
		return badge + 2, paneText(lines[badge+2]), paneText(lines[badge+3])
	}
	return -1, "", ""
}

// paneText extracts the content of the rightmost pane cell.
func paneText(line string) string {
	line = strings.TrimRight(line, "│┃")
	if i := strings.LastIndex(line, "│"); i >= 0 {
		return strings.TrimSpace(line[i+len("│"):])
	}
	return ""
}

// PaneRows locates the list heading and the history badge in the frame.
func (f Frame) PaneRows() (list, history int) {
	const listHeading = "Sessions ("
	return f.Row(listHeading), f.badgeRow()
}

// UnseenRows reads the count shown in the scroll badge.
func (f Frame) UnseenRows() (int, error) {
	const scrollBadge = "[SCROLL +"
	_, badge, _ := strings.Cut(string(f), scrollBadge)
	digits, _, _ := strings.Cut(badge, "]")
	return strconv.Atoi(digits)
}

// Row finds the display row of a visible marker without depending on its column.
func (f Frame) Row(marker string) int {
	before, _, found := strings.Cut(string(f), marker)
	if !found {
		return -1
	}
	return strings.Count(before, "\n")
}
