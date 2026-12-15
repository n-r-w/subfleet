// Package render formats Subfleet sessions, history entries, subagent cards, workflow events, and runs.
package render

import (
	"fmt"
	"strings"

	"charm.land/glamour/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// entryTone maps a semantic history status to its palette tone.
func entryTone(status history.EntryStatus) theme.Tone {
	switch status {
	case history.StatusNeutral:
		return theme.ToneMuted
	case history.StatusInfo:
		return theme.ToneAccent
	case history.StatusAssistant:
		return theme.ToneAssistant
	case history.StatusSuccess:
		return theme.ToneSuccess
	case history.StatusWarning:
		return theme.ToneActivity
	case history.StatusFailure:
		return theme.ToneFailure
	default:
		return theme.ToneMuted
	}
}

// Entry produces one formatted history entry at the available pane width.
func Entry(
	e *history.Entry,
	width int,
	expand bool,
	markdown *glamour.TermRenderer,
	p *theme.Theme,
	roles map[string]string,
) []string {
	entryTone := entryTone(e.Status)
	heading := theme.Bold(p.Tint(e.Title, entryTone))
	switch e.Kind {
	case history.PromptEntry, history.AnswerEntry:
		return renderCard(e, width, expand, markdown, heading, entryTone, p)
	case history.ToolEntry:
		rows := renderTool(e, width, expand, heading, entryTone, p)
		for i, line := range rows {
			rows[i] = p.Fill(line, width, theme.ToneToolBackground)
		}
		return rows
	case history.WorkflowEntry:
		return workflowEvent(p, e.Workflow, width, expand, false, false)
	case history.SubagentEntry:
		return subagentCall(p, e.Subagent, roles, width, expand)
	case history.PlainEntry:
		return append([]string{heading}, p.DetailRows(e.Detail, width, entryTone)...)
	}
	return nil
}

// toolArgs keeps multiline values indented under their argument names.
func toolArgs(p *theme.Theme, args []history.ToolArgument, width int) []string {
	var rows []string
	for _, arg := range args {
		if strings.Contains(arg.Value, "\n") {
			rows = append(rows, p.DetailRows(arg.Key+":", width, theme.ToneMuted)...)
			rows = append(
				rows,
				p.DetailRows("  "+strings.ReplaceAll(arg.Value, "\n", "\n  "), width, theme.ToneText)...)
		} else {
			rows = append(rows, p.DetailRows(arg.Key+": "+arg.Value, width, theme.ToneText)...)
		}
	}
	return rows
}

// renderCard formats Markdown before folding the message to a short preview.
func renderCard(
	e *history.Entry,
	width int,
	expand bool,
	markdown *glamour.TermRenderer,
	heading string,
	entryTone theme.Tone,
	p *theme.Theme,
) []string {
	color := theme.ToneAnswerBackground
	if e.Kind == history.PromptEntry {
		color = theme.TonePromptBackground
	}
	rows := renderCardHeading(e, heading, width, color, entryTone, p)
	if e.Detail == "" {
		return rows
	}
	body := p.RenderMarkdown(markdown, e.Detail)
	lines := strings.Split(strings.Trim(body, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	const preview, foldAfter = 3, 5
	shown := len(lines)
	if !expand && shown > foldAfter {
		shown = preview
	}
	for _, line := range lines[:shown] {
		rows = append(rows, p.Fill(line, width, color))
	}
	if shown < len(lines) {
		const foldedLabel = " (+%d lines, press p)"
		rows = append(rows, p.Fill(p.Tint(fmt.Sprintf(foldedLabel, len(lines)-shown), theme.ToneMuted), width, color))
	}
	return rows
}

// renderTool shows the call subject by default and the recorded arguments and result on expansion.
func renderTool(
	e *history.Entry,
	width int,
	expand bool,
	heading string,
	entryTone theme.Tone,
	p *theme.Theme,
) []string {
	if !expand {
		line, _, _ := strings.Cut(e.Detail, "\n")
		if line != "" {
			heading += p.Tint(" · "+history.SingleLine(line), theme.ToneMuted)
		}
		if e.Status != history.StatusFailure || e.Result == "" {
			return []string{heading}
		}
		return append([]string{heading}, p.DetailRows(e.Result, width, theme.ToneFailure)...)
	}
	rows := []string{heading}
	if len(e.Args) != 0 {
		rows = append(rows, toolArgs(p, e.Args, width)...)
	} else {
		rows = append(rows, p.DetailRows(e.Detail, width, theme.ToneText)...)
	}
	return append(rows, p.DetailRows(e.Result, width, entryTone)...)
}

// renderCardHeading moves the settlement label to its own row if it does not fit beside the heading.
func renderCardHeading(
	e *history.Entry,
	heading string,
	width int,
	background theme.Tone,
	entryTone theme.Tone,
	p *theme.Theme,
) []string {
	const indent, separator = " ", " · "
	heading = indent + heading
	if e.Settlement == "" {
		return []string{p.Fill(heading, width, background)}
	}
	if ansi.StringWidth(heading+separator+e.Settlement) <= width {
		return []string{p.Fill(heading+theme.Bold(p.Tint(separator+e.Settlement, entryTone)), width, background)}
	}
	return []string{
		p.Fill(heading, width, background),
		p.Fill(indent+theme.Bold(p.Tint(e.Settlement, entryTone)), width, background),
	}
}
