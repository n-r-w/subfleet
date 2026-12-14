package watch

import (
	"strings"

	"charm.land/glamour/v2"
	"github.com/charmbracelet/x/ansi"
)

// historyRow ties a wrapped row to its entry and line for viewport restoration after reflow.
type historyRow struct {
	entry  int
	offset int
	text   string
}

// format updates the transcript layout and preserves an explicitly scrolled anchor.
func (h *history) format(width, height int, expanded bool, colors *Theme) {
	if h.width != width {
		h.reflow(width, expanded, colors)
	} else if h.formatted < len(h.entries) {
		h.addRows(expanded, colors)
	}
	bottom := max(0, len(h.rows)-height)
	if !h.paused || h.top >= bottom {
		h.top, h.paused = bottom, false
	}
}

// reflow rebuilds the lines and finds the closest position within the same entry.
func (h *history) reflow(width int, expanded bool, colors *Theme) {
	var anchor historyRow
	anchored := h.paused && h.top < len(h.rows)
	if anchored {
		anchor = h.rows[h.top]
	}
	h.rows, h.formatted, h.width = h.rows[:0], 0, width
	h.addRows(expanded, colors)
	if !anchored {
		return
	}
	for i, row := range h.rows {
		if row.entry == anchor.entry {
			h.top = i
			if row.offset >= anchor.offset {
				break
			}
		}
	}
}

// addRows renders only newly appended entries at the current width.
func (h *history) addRows(expanded bool, colors *Theme) {
	var renderer *glamour.TermRenderer
	for i := h.formatted; i < len(h.entries); i++ {
		item := h.entries[i]
		if item.hidden {
			continue
		}
		if renderer == nil && (item.kind == promptEntry || item.kind == answerEntry) {
			renderer = colors.makeMarkdown(h.width)
		}
		for offset, line := range item.render(h.width, expanded, renderer, colors, h.subagentRoles) {
			h.rows = append(h.rows, historyRow{
				entry:  i,
				offset: offset,
				text:   line,
			})
		}
	}
	h.formatted = len(h.entries)
}

// move scrolls by display rows and resumes following when the viewport reaches the bottom.
func (h *history) move(delta, height int) {
	bottom := max(0, len(h.rows)-height)
	h.top = min(max(0, h.top+delta), bottom)
	h.paused = h.top < bottom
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

const (
	borderCells   = 2 // borderCells reserves one cell on each side of a pane.
	oneLineItem   = 1 // oneLineItem puts identity, state and details on one row.
	twoLineItem   = 2 // twoLineItem puts state and details below the identity.
	threeLineItem = 3 // threeLineItem puts the timestamp on its own row.
)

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
	l.faultRows = wrapDetails([]string{message}, l.history.innerWidth())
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
		return oneLineItem
	case width >= identity:
		return twoLineItem
	default:
		return threeLineItem
	}
}

// frame surrounds visible content and places a scrollbar on the right edge when needed.
func (b bounds) frame(content []string, focused bool, visible viewRange, colors *Theme, caption string) []string {
	color := border
	if focused {
		color = accent
	}
	width := b.innerWidth()
	caption = fit(caption, width)
	rule := caption + strings.Repeat("─", width-ansi.StringWidth(caption))
	lines := make([]string, 0, b.height)
	lines = append(lines, colors.fill(colors.tint("╭"+rule+"╮", color), b.width, canvas))
	track := b.bodyHeight()
	overflow := visible.total - visible.capacity
	var thumb, start int
	if overflow > 0 && track > 0 {
		thumb = max(1, min(track-1, (track*visible.capacity+visible.total/2)/visible.total))
		start = b.headers + (visible.top*(track-thumb)+overflow/2)/overflow
	}
	for row := range b.innerHeight() {
		right := colors.tint("│", color)
		if row >= start && row < start+thumb {
			right = colors.tint("┃", textTone)
		}
		var line string
		if row < len(content) {
			line = content[row]
		}
		lines = append(
			lines,
			colors.fill(colors.tint("│", color)+pad(line, width)+ansi.ResetStyle+right, b.width, canvas),
		)
	}
	return append(lines, colors.fill(colors.tint("╰"+strings.Repeat("─", width)+"╯", color), b.width, canvas))
}
