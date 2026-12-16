package theme

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// WrapDetails preserves multiline diagnostics and breaks long identifiers at terminal cell boundaries.
func WrapDetails(fields []string, width int) []string {
	return strings.Split(ansi.Hardwrap(Clean(strings.Join(fields, "\n")), width, true), "\n")
}

// Tint adds a foreground tone without resetting a containing row's background.
func (p *Theme) Tint(s string, color Tone) string {
	return ansi.NewStyle().
		ForegroundColor(p.colors[color]).
		String() +
		s + ansi.NewStyle().
		ForegroundColor(nil).
		String()
}

// Bold highlights a heading without changing any containing styles.
func Bold(s string) string {
	return ansi.NewStyle().Bold().String() + s + ansi.NewStyle().Normal().String()
}

// Fit clips a styled line by visible terminal cells.
func Fit(s string, width int) string { return ansi.Truncate(s, max(0, width), "…") }

// Pad fills a clipped line to the requested width without counting escape sequences.
func Pad(s string, width int) string {
	s = Fit(s, width)
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

// Fill keeps a readable foreground and surface under nested styles, including uncolored syntax tokens.
func (p *Theme) Fill(s string, width int, color Tone) string {
	fg := ansi.NewStyle().ForegroundColor(p.colors[ToneText]).String()
	bg := ansi.NewStyle().BackgroundColor(p.colors[color]).String()
	base := fg + bg
	const fullReset = "\x1b[0m"
	line := strings.ReplaceAll(Pad(s, width), ansi.ResetStyle, ansi.ResetStyle+base)
	line = strings.ReplaceAll(line, fullReset, fullReset+base)
	line = strings.ReplaceAll(line, ansi.NewStyle().BackgroundColor(nil).String(), bg)
	line = strings.ReplaceAll(line, ansi.NewStyle().ForegroundColor(nil).String(), fg)
	return base + line + ansi.ResetStyle
}

// DetailRows wraps plain journal details without interpreting them as Markdown.
func (p *Theme) DetailRows(s string, width int, color Tone) []string {
	s = Clean(s)
	if s == "" {
		return nil
	}
	const indent = "   "
	lines := strings.Split(ansi.Hardwrap(s, max(1, width-len(indent)), true), "\n")
	for i, line := range lines {
		lines[i] = indent + p.Tint(line, color)
	}
	return lines
}

// Clean removes terminal escape sequences and control characters while keeping newlines and tab indentation.
func Clean(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// SingleLine renders arbitrary metadata as one safe summary line.
func SingleLine(s string) string { return strings.Join(strings.Fields(Clean(s)), " ") }
