package watch

import (
	"strings"

	"charm.land/glamour/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// historyRow ties a wrapped row to its entry and line for viewport restoration after reflow.
type historyRow struct {
	entry  int
	offset int
	text   string
}

// historyViewport caches rendered transcript rows and bookmarks the top visible row when following is off.
type historyViewport struct {
	rows           []historyRow
	width          int
	formatted      int
	revision       uint64
	reflowRevision uint64
	expanded       bool
	top            int
	paused         bool
}

// format updates the transcript layout and preserves an explicitly scrolled anchor.
func (v *historyViewport) format(
	snap viewdata.HistorySnapshot,
	width, height int,
	expanded bool,
	colors *theme.Theme,
) {
	switch {
	case v.width != width || v.expanded != expanded || v.reflowRevision != snap.ReflowRevision:
		v.reflow(snap, width, expanded, colors)
		v.revision = snap.Revision
		v.reflowRevision = snap.ReflowRevision
	case v.revision != snap.Revision || v.formatted < len(snap.Entries):
		v.addRows(snap, expanded, colors)
		v.revision = snap.Revision
	}
	bottom := max(0, len(v.rows)-height)
	if !v.paused || v.top >= bottom {
		v.top, v.paused = bottom, false
	}
}

// reflow rebuilds the lines and finds the closest position within the same entry.
func (v *historyViewport) reflow(
	snap viewdata.HistorySnapshot,
	width int,
	expanded bool,
	colors *theme.Theme,
) {
	var anchor historyRow
	anchored := v.paused && v.top < len(v.rows)
	if anchored {
		anchor = v.rows[v.top]
	}
	v.rows, v.formatted, v.width, v.expanded = v.rows[:0], 0, width, expanded
	v.addRows(snap, expanded, colors)
	if !anchored {
		return
	}
	for i, row := range v.rows {
		if row.entry == anchor.entry {
			v.top = i
			if row.offset >= anchor.offset {
				break
			}
		}
	}
}

// addRows renders only newly appended entries at the current width.
func (v *historyViewport) addRows(snap viewdata.HistorySnapshot, expanded bool, colors *theme.Theme) {
	var renderer *glamour.TermRenderer
	entries := snap.Entries
	roles := snap.SubagentRoles
	for i := v.formatted; i < len(entries); i++ {
		item := &entries[i]
		if item.Hidden {
			continue
		}
		if renderer == nil && (item.Kind == viewdata.PromptEntry || item.Kind == viewdata.AnswerEntry) {
			renderer = colors.MakeMarkdown(v.width)
		}
		for offset, line := range render.Entry(item, v.width, expanded, renderer, colors, roles) {
			v.rows = append(v.rows, historyRow{
				entry:  i,
				offset: offset,
				text:   line,
			})
		}
	}
	v.formatted = len(entries)
}

// move scrolls by display rows and resumes following when the viewport reaches the bottom.
func (v *historyViewport) move(delta, height int) {
	bottom := max(0, len(v.rows)-height)
	v.top = min(max(0, v.top+delta), bottom)
	v.paused = v.top < bottom
}

// viewRange describes the visible part of a collection of items or rendered rows.
type viewRange struct {
	top      int
	capacity int
	total    int
}

// detailRange clamps the page to the last full set of detail rows after a resize.
func detailRange(top, height, total int) viewRange {
	return viewRange{
		top:      min(top, max(0, total-height)),
		capacity: height,
		total:    total,
	}
}

// page returns the top row after moving by whole pages in either direction.
func (v viewRange) page(delta int) int {
	return min(max(0, v.total-v.capacity), max(0, v.top+delta*v.capacity))
}

// below returns the count after the last visible item.
func (v viewRange) below() int { return max(0, v.total-v.top-v.capacity) }

// pane identifies which viewport receives keyboard navigation.
type pane uint8

const (
	listPane    pane = iota // listPane selects sessions.
	historyPane             // historyPane scrolls the selected transcript.
)

// bounds describes one pane including its border and header rows.
type bounds struct {
	x       int
	y       int
	width   int
	height  int
	headers int
}

// borderCells reserves one cell on each side of a pane.
const borderCells = 2

// innerWidth reserves a border on each side.
func (b bounds) innerWidth() int { return b.width - borderCells }

// innerHeight reserves the top and bottom borders.
func (b bounds) innerHeight() int { return b.height - borderCells }

// bodyHeight leaves space for borders and headings.
func (b bounds) bodyHeight() int { return b.innerHeight() - b.headers }

// contains reports whether input coordinates fall inside the pane.
func (b bounds) contains(x, y int) bool {
	return x >= b.x && x < b.x+b.width && y >= b.y && y < b.y+b.height
}

// layout describes one screen for both drawing and input hit testing.
type layout struct {
	list      bounds
	history   bounds
	itemRows  int
	faultRows []string
	faultPage viewRange
}

// showFault reserves a bounded part of the journal heading for the live storage cause.
func (l *layout) showFault(message string, top int) {
	const maxRows = 3
	l.faultRows = theme.WrapDetails([]string{message}, l.history.innerWidth())
	height := min(maxRows, len(l.faultRows), max(1, l.history.bodyHeight()-1))
	l.faultPage = detailRange(top, height, len(l.faultRows))
	l.history.headers += height
}

// measure chooses side-by-side panes in wide terminals and stacks them otherwise.
func measure(width, height, pairWidth int) (layout, bool) {
	const minWidth, minHeight, wideWidth = 24, 12, 130
	if width < minWidth || height < minHeight {
		return layout{}, false
	}
	const topAndFooter = 2
	const maxListWidth, wideListDivisor = 58, 3
	paneHeight := height - topAndFooter
	list := bounds{
		x:       0,
		y:       1,
		width:   width,
		height:  paneHeight,
		headers: 1,
	}
	transcript := bounds{
		x:       0,
		y:       1,
		width:   width,
		height:  paneHeight,
		headers: historyHeaderRows,
	}
	if width >= wideWidth {
		list.width = min(maxListWidth, width/wideListDivisor)
		transcript.x = list.width + 1
		transcript.width = width - transcript.x
	}
	itemRows := listItemRows(list.innerWidth(), pairWidth)
	if transcript.x == 0 {
		if paneHeight < itemRows+8 {
			list.headers = 0
		}
		const desiredItems, minHistoryHeight, maxStackedList, stackedListDivisor = 2, 9, 12, 4
		overhead := borderCells + list.headers
		items := 1
		if paneHeight-(overhead+desiredItems*itemRows) >= minHistoryHeight {
			items = desiredItems
		}
		list.height = min(maxStackedList, max(overhead+items*itemRows, paneHeight/stackedListDivisor))
		transcript.y += list.height
		transcript.height -= list.height
	}
	return layout{
		list:      list,
		history:   transcript,
		itemRows:  itemRows,
		faultRows: nil,
		faultPage: viewRange{},
	}, true
}

// listItemRows uses extra rows when identities leave too little room for state or description.
func listItemRows(width, pairWidth int) int {
	const identityPrefix, detailBudget = 20, 41
	identity := identityPrefix + pairWidth
	switch {
	case width >= identity+detailBudget:
		return render.OneLineItem
	case width >= identity:
		return render.TwoLineItem
	default:
		return render.ThreeLineItem
	}
}

// frame surrounds visible content and places a scrollbar on the right edge when needed.
func (b bounds) frame(
	content []string,
	focused bool,
	visible viewRange,
	colors *theme.Theme,
	caption string,
) []string {
	color := theme.ToneBorder
	if focused {
		color = theme.ToneAccent
	}
	width := b.innerWidth()
	caption = theme.Fit(caption, width)
	rule := caption + strings.Repeat("─", width-ansi.StringWidth(caption))
	lines := make([]string, 0, b.height)
	lines = append(lines, colors.Fill(colors.Tint("╭"+rule+"╮", color), b.width, theme.ToneCanvas))
	track := b.bodyHeight()
	overflow := visible.total - visible.capacity
	var thumb, start int
	if overflow > 0 && track > 0 {
		thumb = max(1, min(track-1, (track*visible.capacity+visible.total/2)/visible.total))
		start = b.headers + (visible.top*(track-thumb)+overflow/2)/overflow
	}
	for row := range b.innerHeight() {
		right := colors.Tint("│", color)
		if row >= start && row < start+thumb {
			right = colors.Tint("┃", theme.ToneText)
		}
		var line string
		if row < len(content) {
			line = content[row]
		}
		lines = append(
			lines,
			colors.Fill(
				colors.Tint("│", color)+theme.Pad(line, width)+ansi.ResetStyle+right,
				b.width,
				theme.ToneCanvas,
			),
		)
	}
	return append(
		lines,
		colors.Fill(colors.Tint("╰"+strings.Repeat("─", width)+"╯", color), b.width, theme.ToneCanvas),
	)
}
