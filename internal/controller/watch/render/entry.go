// Package render formats Subfleet sessions, history entries, subagent cards, workflow events, and runs.
package render

import (
	"fmt"
	"strings"

	"charm.land/glamour/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// entryTone maps a semantic history status to its palette tone.
func entryTone(status viewdata.EntryStatus) theme.Tone {
	switch status {
	case viewdata.StatusNeutral:
		return theme.ToneMuted
	case viewdata.StatusInfo:
		return theme.ToneAccent
	case viewdata.StatusAssistant:
		return theme.ToneAssistant
	case viewdata.StatusSuccess:
		return theme.ToneSuccess
	case viewdata.StatusWarning:
		return theme.ToneActivity
	case viewdata.StatusFailure:
		return theme.ToneFailure
	default:
		return theme.ToneMuted
	}
}

// Entry produces one formatted history entry at the available pane width.
func Entry(
	e *viewdata.Entry,
	width int,
	expand bool,
	markdown *glamour.TermRenderer,
	p *theme.Theme,
	roles map[string]string,
) []string {
	tone := entryTone(e.Status)
	heading := theme.Bold(p.Tint(strings.ReplaceAll(theme.Clean(e.Title), "\n", " "), tone))
	switch e.Kind {
	case viewdata.PromptEntry, viewdata.AnswerEntry:
		return renderCard(e, width, expand, markdown, heading, tone, p)
	case viewdata.ToolEntry:
		rows := renderTool(e, width, expand, heading, tone, p)
		for i, line := range rows {
			rows[i] = p.Fill(line, width, theme.ToneToolBackground)
		}
		return rows
	case viewdata.WorkflowEntry:
		if call, ok := e.WorkflowCall.Get(); ok {
			return workflowCall(p, &call, width, expand)
		}
		ev, ok := e.Workflow.Get()
		if !ok {
			return nil
		}
		return workflowEvent(p, &ev, width, expand, false, false)
	case viewdata.SubagentEntry:
		call, ok := e.Subagent.Get()
		if !ok {
			return nil
		}
		return subagentCall(p, &call, roles, width, expand)
	case viewdata.PlainEntry:
		return append([]string{heading}, p.DetailRows(e.Detail, width, tone)...)
	}
	return nil
}

// toolArgs keeps multiline values indented under their argument names.
func toolArgs(p *theme.Theme, args []viewdata.ToolArgument, width int) []string {
	var rows []string
	for _, arg := range args {
		key := theme.SingleLine(arg.Key)
		val := theme.Clean(arg.Value)
		if strings.Contains(val, "\n") {
			rows = append(rows, p.DetailRows(key+":", width, theme.ToneMuted)...)
			rows = append(
				rows,
				p.DetailRows("  "+strings.ReplaceAll(val, "\n", "\n  "), width, theme.ToneText)...)
		} else {
			rows = append(rows, p.DetailRows(key+": "+val, width, theme.ToneText)...)
		}
	}
	return rows
}

// renderCard formats Markdown before folding the message to a short preview.
func renderCard(
	e *viewdata.Entry,
	width int,
	expand bool,
	markdown *glamour.TermRenderer,
	heading string,
	tone theme.Tone,
	p *theme.Theme,
) []string {
	color := theme.ToneAnswerBackground
	if e.Kind == viewdata.PromptEntry {
		color = theme.TonePromptBackground
	}
	rows := renderCardHeading(e, heading, width, color, tone, p)
	detail := theme.Clean(e.Detail)
	if detail == "" {
		return rows
	}
	body := p.RenderMarkdown(markdown, detail)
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
	e *viewdata.Entry,
	width int,
	expand bool,
	heading string,
	tone theme.Tone,
	p *theme.Theme,
) []string {
	detail := theme.Clean(e.Detail)
	if !expand {
		line, _, _ := strings.Cut(detail, "\n")
		if line != "" {
			heading += p.Tint(" · "+theme.SingleLine(line), theme.ToneMuted)
		}
		if e.Status != viewdata.StatusFailure || theme.Clean(e.Result) == "" {
			return []string{heading}
		}
		return append([]string{heading}, p.DetailRows(e.Result, width, theme.ToneFailure)...)
	}
	rows := []string{heading}
	if len(e.Args) != 0 {
		rows = append(rows, toolArgs(p, e.Args, width)...)
	} else {
		rows = append(rows, p.DetailRows(detail, width, theme.ToneText)...)
	}
	return append(rows, p.DetailRows(e.Result, width, tone)...)
}

// renderCardHeading moves the settlement label to its own row if it does not fit beside the heading.
func renderCardHeading(
	e *viewdata.Entry,
	heading string,
	width int,
	background theme.Tone,
	tone theme.Tone,
	p *theme.Theme,
) []string {
	const indent, separator = " ", " · "
	heading = indent + heading
	settlement := theme.SingleLine(e.Settlement)
	if settlement == "" {
		return []string{p.Fill(heading, width, background)}
	}
	if ansi.StringWidth(heading+separator+settlement) <= width {
		return []string{p.Fill(heading+theme.Bold(p.Tint(separator+settlement, tone)), width, background)}
	}
	return []string{
		p.Fill(heading, width, background),
		p.Fill(indent+theme.Bold(p.Tint(settlement, tone)), width, background),
	}
}
