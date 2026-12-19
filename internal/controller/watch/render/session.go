package render

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

const (
	// OneLineItem puts identity, state and details on one row.
	OneLineItem = 1
	// TwoLineItem puts state and details below the identity.
	TwoLineItem = 2
	// ThreeLineItem puts the timestamp on its own row.
	ThreeLineItem = 3

	// dateLayout distinguishes same-numbered sessions by start time.
	dateLayout = "02.01.2006 15:04"
	// headerSeparator distinguishes fields without competing with their content.
	headerSeparator = " · "
)

// ListColumns aligns public identifiers, role names, status and descriptions across visible rows.
type ListColumns struct {
	// pair is the width allocated for orchestrator/local session identifiers.
	pair int
	// agent is the width allocated for the role name.
	agent int
	// status is the width allocated for the session status label.
	status int
	// description is the remaining width allocated for the task description.
	description int
}

// MeasureColumns budgets room for the complete state label before allocating detail space.
func MeasureColumns(sessions []viewdata.Session, width, rows int) ListColumns {
	c := ListColumns{
		pair:        MaxPairWidth(sessions),
		agent:       0,
		status:      0,
		description: 0,
	}
	for i := range sessions {
		s := &sessions[i]
		c.agent = max(c.agent, ansi.StringWidth(theme.SingleLine(s.Agent)))
		c.status = max(c.status, ansi.StringWidth(theme.SingleLine(string(s.Status))))
		c.description = max(c.description, ansi.StringWidth(theme.SingleLine(s.Description)))
	}
	const markerWidth, pairPrefix, columnGap, maxPreview, previewSpaceDivisor = 3, 22, 2, 14, 2
	prefix := markerWidth
	if rows == OneLineItem {
		prefix = pairPrefix + c.pair
	}
	space := max(0, width-prefix-columnGap-c.status)
	descriptionSpace := min(c.description+columnGap, maxPreview, space/previewSpaceDivisor)
	if c.description == 0 {
		descriptionSpace = 0
	}
	c.agent = min(c.agent, space-descriptionSpace)
	c.description = max(0, space-c.agent-columnGap)
	return c
}

// SessionListItem formats one session, marking its selection across all of its rows.
func SessionListItem(
	p *theme.Theme,
	s *viewdata.Session,
	selected, focused bool,
	width, count int,
	c ListColumns,
) []string {
	const (
		plainMarker    = "   "
		selectedMarker = " ▸ "
		pairSeparator  = " / "
		columnGap      = "  "
	)
	marker := plainMarker
	if selected {
		marker = p.Tint(selectedMarker, identifierTone(focused))
	}
	date := marker + p.Tint(s.CreatedAt.Local().Format(dateLayout), theme.ToneMuted)
	pair := p.Tint(publicPair(s, pairSeparator), identifierTone(focused))
	status := theme.Pad(theme.SingleLine(string(s.Status)), c.status)
	details := p.Tint(theme.Pad(theme.SingleLine(s.Agent), c.agent), theme.ToneText) +
		columnGap + p.Tint(status, stateTone(s.Status))
	if description := theme.SingleLine(s.Description); description != "" && c.description > 0 {
		details += columnGap + p.Tint(theme.Fit(description, c.description), theme.ToneText)
	}
	var lines []string
	switch count {
	case OneLineItem:
		lines = []string{date + " " + theme.Pad(pair, c.pair) + columnGap + details}
	case TwoLineItem:
		lines = []string{date + " " + pair, plainMarker + details}
	default:
		pair = plainMarker + pair
		if ansi.StringWidth(pair) > width {
			pair = p.Tint(publicPair(s, "/"), identifierTone(focused))
		}
		lines = []string{date, pair, plainMarker + details}
	}
	last := len(lines) - 1
	if label := backendLabel(s); ansi.StringWidth(lines[last]+label) <= width {
		lines[last] += p.Tint(label, theme.ToneMuted)
	}
	if selected {
		background := theme.ToneSelectedBackground
		if focused {
			background = theme.ToneFocusedBackground
		}
		for i, line := range lines {
			lines[i] = p.Fill(line, width, background)
		}
	}
	return lines
}

// HistoryHeader reserves room for the badge and status before laying out identity and launch details.
func HistoryHeader(p *theme.Theme, s *viewdata.Session, width int, focused bool, below int) []string {
	const follow, scrolled, compactScroll = "[FOLLOW]", "[SCROLL +%d]", "[SCROLL]"
	status := theme.SingleLine(string(s.Status))
	compact := compactPublicPair(s)
	badge, badgeTone := follow, theme.ToneSuccess
	if below > 0 {
		badge, badgeTone = fmt.Sprintf(scrolled, below), theme.ToneActivity
		if ansi.StringWidth(compact+" "+status+badge) > width {
			badge = compactScroll
		}
	}
	badgeGap := " "
	if ansi.StringWidth(compact+" "+status+badgeGap+badge) > width {
		badgeGap = ""
	}
	beforeBadge := width - ansi.StringWidth(badgeGap+badge)
	pair := publicPair(s, ": ")
	separator := headerSeparator
	if ansi.StringWidth(pair+separator+status) > beforeBadge {
		separator = " "
		if ansi.StringWidth(pair+separator+status) > beforeBadge {
			pair = compact
			const minStateWidth = 3
			status = theme.Fit(status, max(minStateWidth, beforeBadge-ansi.StringWidth(pair+separator)))
		}
	}
	budget := beforeBadge - ansi.StringWidth(separator+status)
	name := p.Tint(theme.Fit(pair, budget), identifierTone(focused))
	launch := headerLaunch(p, s, budget-ansi.StringWidth(name))
	line := name + launch + p.Tint(separator, theme.ToneMuted) + p.Tint(status, stateTone(s.Status))
	return []string{
		theme.Pad(line, beforeBadge) + badgeGap + p.Tint(badge, badgeTone),
		p.Tint(theme.SingleLine(s.Description), theme.ToneText),
	}
}

// headerLaunch adds complete labels in priority order and omits selections that cannot fit in full.
func headerLaunch(p *theme.Theme, s *viewdata.Session, budget int) string {
	backend := theme.SingleLine(s.Backend)
	var visible string
	for _, field := range []struct {
		label string
		color theme.Tone
	}{
		{label: theme.SingleLine(s.Agent), color: theme.ToneText},
		{label: backend, color: theme.ToneMuted},
	} {
		if field.label == "" {
			continue
		}
		if ansi.StringWidth(visible+headerSeparator+field.label) > budget {
			return visible
		}
		visible += p.Tint(headerSeparator, theme.ToneMuted) + p.Tint(field.label, field.color)
	}
	if backend == "" {
		return visible
	}
	var selections []string
	if agent := theme.SingleLine(s.BackendAgent.OrEmpty()); agent != "" {
		selections = append(selections, agent)
	}
	if model := modelSelectionLabel(
		theme.SingleLine(s.Model.OrEmpty()),
		theme.SingleLine(s.Thinking.OrEmpty()),
	); model != "" {
		selections = append(selections, model)
	}
	if len(selections) == 0 {
		return visible
	}
	const format, separator = " [%s]", ", "
	suffix := fmt.Sprintf(format, strings.Join(selections, separator))
	if ansi.StringWidth(visible+suffix) <= budget {
		return visible + p.Tint(suffix, theme.ToneMuted)
	}
	return visible
}

// modelSelectionLabel joins model and thinking with "-" unless model already names that level as a token sequence.
func modelSelectionLabel(model, thinking string) string {
	if model == "" {
		return thinking
	}
	if thinking == "" || modelIncludesThinking(model, thinking) {
		return model
	}
	const separator = "-"
	return model + separator + thinking
}

// modelIncludesThinking reports whether thinking already appears as contiguous alphanumeric tokens in model.
func modelIncludesThinking(model, thinking string) bool {
	isSeparator := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	needle := strings.FieldsFunc(thinking, isSeparator)
	if len(needle) == 0 {
		return false
	}
	haystack := strings.FieldsFunc(model, isSeparator)
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if slices.EqualFunc(haystack[i:i+len(needle)], needle, strings.EqualFold) {
			return true
		}
	}
	return false
}

// MaxPairWidth measures public identity labels without using the global history key as display text.
func MaxPairWidth(sessions []viewdata.Session) int {
	width := 13
	for i := range sessions {
		width = max(width, ansi.StringWidth(publicPair(&sessions[i], " / ")))
	}
	return width
}

// publicPair identifies the orchestrator and its owner-local session number.
func publicPair(s *viewdata.Session, sep string) string {
	return theme.SingleLine(s.OrchestratorID) + sep + theme.SingleLine(s.LocalSessionID)
}

// backendLabel differentiates the role from its backend when they have different labels.
func backendLabel(s *viewdata.Session) string {
	if label := theme.SingleLine(s.Backend); label != "" && label != theme.SingleLine(s.Agent) {
		const labelFormat = " [%s]"
		return fmt.Sprintf(labelFormat, label)
	}
	return ""
}

// stateTone colors the current session status independently of historical turn outcomes.
func stateTone(status viewdata.SessionStatus) theme.Tone {
	switch status {
	case viewdata.SessionStarting, viewdata.SessionRunning:
		return theme.ToneActivity
	case viewdata.SessionIdle:
		return theme.ToneSuccess
	case viewdata.SessionError:
		return theme.ToneFailure
	case viewdata.SessionSuspended:
		return theme.ToneMuted
	}
	return theme.ToneMuted
}

// identifierTone keeps identity readable when pane focus moves elsewhere.
func identifierTone(focused bool) theme.Tone {
	if focused {
		return theme.ToneAccent
	}
	return theme.ToneText
}

// FocusTone distinguishes the active heading from the other pane.
func FocusTone(focused bool) theme.Tone {
	if focused {
		return theme.ToneAccent
	}
	return theme.ToneMuted
}

// compactPublicPair retains both owner-local numbers without their prefixes at minimum width.
func compactPublicPair(s *viewdata.Session) string {
	owner := strings.TrimPrefix(theme.SingleLine(s.OrchestratorID), "orch-")
	local := strings.TrimPrefix(theme.SingleLine(s.LocalSessionID), "sf-")
	return owner + ":" + local
}
