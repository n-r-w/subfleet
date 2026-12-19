package render

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// Field labels and fallback messages used in expanded subagent tool call cards.
const (
	subagentLabelStatus      = "Status"
	subagentLabelSubagent    = "Subagent"
	subagentLabelSubagents   = "Subagents"
	subagentLabelWorkflows   = "Workflows"
	subagentLabelSession     = "Session"
	subagentLabelSessions    = "Sessions"
	subagentLabelDescription = "Description"
	subagentLabelCWD         = "CWD"
	subagentLabelPrompt      = "Prompt"
	subagentLabelMessage     = "Message"
	subagentLabelMode        = "Mode"
	subagentLabelTimeout     = "Timeout"
	subagentLabelTimedOut    = "Timed out"
	subagentLabelOutcome     = "Outcome"
	subagentLabelError       = "Error"
	subagentYes              = "yes"
	subagentNoRolesText      = "No subagents available"
	subagentNoSessionsText   = "No sessions"
	subagentInitPendingState = "initializing"
)

// renderSubagentExpandedBody formats operation-specific details and any error text for an expanded card.
func renderSubagentExpandedBody(
	p *theme.Theme,
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	var rows []string
	switch call.Op {
	case viewdata.SubagentOpInit:
		rows = append(rows, renderSubagentInitExpanded(p, call, width)...)
	case viewdata.SubagentOpList:
		rows = append(rows, renderSubagentListExpanded(p, call, width)...)
	case viewdata.SubagentOpStart:
		rows = append(rows, renderSubagentStartExpanded(p, call, width)...)
	case viewdata.SubagentOpSend:
		rows = append(rows, renderSubagentSendExpanded(p, call, roles, width)...)
	case viewdata.SubagentOpWait:
		rows = append(rows, renderSubagentWaitExpanded(p, call, roles, width)...)
	case viewdata.SubagentOpStatus:
		rows = append(rows, renderSubagentStatusExpanded(p, call, roles, width)...)
	case viewdata.SubagentOpStop:
		rows = append(rows, renderSubagentStopExpanded(p, call, roles, width)...)
	}
	if call.State == viewdata.SubagentFailed && call.ErrorText != "" {
		rows = append(rows, renderSubagentField(p, subagentLabelError, call.ErrorText, width, theme.ToneFailure)...)
	}
	return rows
}

// renderSubagentInitExpanded formats status, roles, and workflows for an expanded init call.
func renderSubagentInitExpanded(p *theme.Theme, call *viewdata.SubagentCall, width int) []string {
	switch call.State {
	case viewdata.SubagentPending:
		return renderSubagentField(p, subagentLabelStatus, subagentInitPendingState, width, theme.ToneMuted)
	case viewdata.SubagentSucceeded:
		rows := renderSubagentField(p, subagentLabelStatus, subagentInitReady, width, theme.ToneMuted)
		rows = append(
			rows,
			renderSubagentField(
				p,
				subagentLabelSubagents,
				formatInitSubagents(call.InitSubagents),
				width,
				theme.ToneText,
			)...,
		)
		rows = append(
			rows,
			renderSubagentField(
				p,
				subagentLabelWorkflows,
				formatInitWorkflows(call.InitWorkflows),
				width,
				theme.ToneText,
			)...,
		)
		return rows
	case viewdata.SubagentFailed:
		return nil
	default:
		return nil
	}
}

// formatInitSubagents joins non-empty role names returned by init.
func formatInitSubagents(items []viewdata.SubagentListItem) string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name := theme.SingleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// formatInitWorkflows joins non-empty workflow IDs returned by init.
func formatInitWorkflows(items []viewdata.SubagentWorkflowItem) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id := theme.SingleLine(item.ID); id != "" {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ", ")
}

// renderSubagentListExpanded formats parsed role descriptions or falls back to the raw result text.
func renderSubagentListExpanded(p *theme.Theme, call *viewdata.SubagentCall, width int) []string {
	if call.ListParsed {
		if len(call.ListItems) == 0 {
			return p.DetailRows(subagentNoRolesText, width, theme.ToneMuted)
		}
		rows := make([]string, 0, len(call.ListItems))
		for _, item := range call.ListItems {
			name := theme.SingleLine(item.Name)
			desc := theme.SingleLine(item.Description)
			line := name
			if desc != "" {
				line = name + ": " + desc
			}
			if line != "" {
				rows = append(rows, p.DetailRows(line, width, theme.ToneText)...)
			}
		}
		return rows
	}
	if call.State == viewdata.SubagentSucceeded && call.RawResult != "" {
		return p.DetailRows(call.RawResult, width, theme.ToneText)
	}
	return nil
}

// renderSubagentStartExpanded formats all arguments and the started session ID for subagent_start.
func renderSubagentStartExpanded(p *theme.Theme, call *viewdata.SubagentCall, width int) []string {
	rows := renderSubagentField(p, subagentLabelSubagent, theme.SingleLine(call.Subagent), width, theme.ToneText)
	rows = append(
		rows,
		renderSubagentField(p, subagentLabelSession, theme.SingleLine(call.StartedID), width, theme.ToneText)...,
	)
	rows = append(
		rows,
		renderSubagentField(
			p,
			subagentLabelDescription,
			theme.SingleLine(call.Description),
			width,
			theme.ToneText,
		)...,
	)
	rows = append(rows, renderSubagentField(p, subagentLabelCWD, theme.SingleLine(call.CWD), width, theme.ToneMuted)...)
	rows = append(rows, renderSubagentField(p, subagentLabelPrompt, call.Prompt, width, theme.ToneText)...)
	return rows
}

// renderSubagentSendExpanded formats the target session and message body for subagent_send.
func renderSubagentSendExpanded(
	p *theme.Theme,
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := renderSubagentField(
		p,
		subagentLabelSession,
		formatSessionRef(theme.SingleLine(call.SessionID), roles),
		width,
		theme.ToneText,
	)
	rows = append(rows, renderSubagentField(p, subagentLabelMessage, call.Message, width, theme.ToneText)...)
	return rows
}

// renderSubagentWaitExpanded formats wait parameters and per-session results or raw output.
func renderSubagentWaitExpanded(
	p *theme.Theme,
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	var rows []string
	rows = append(
		rows,
		renderSubagentField(
			p,
			subagentLabelSessions,
			formatSessionList(call.SessionIDs, roles),
			width,
			theme.ToneMuted,
		)...,
	)
	rows = append(
		rows,
		renderSubagentField(p, subagentLabelMode, theme.SingleLine(call.Mode), width, theme.ToneMuted)...,
	)
	if seconds, ok := call.TimeoutSeconds.Get(); ok {
		rows = append(
			rows,
			renderSubagentField(
				p,
				subagentLabelTimeout,
				strconv.FormatFloat(seconds, 'f', -1, 64)+"s",
				width,
				theme.ToneMuted,
			)...,
		)
	}
	if call.WaitTimeout {
		rows = append(rows, renderSubagentField(p, subagentLabelTimedOut, subagentYes, width, theme.ToneActivity)...)
	}
	if !call.WaitParsed {
		if call.State == viewdata.SubagentSucceeded && call.RawResult != "" {
			rows = append(rows, p.DetailRows(call.RawResult, width, theme.ToneText)...)
		}
		return rows
	}
	for _, item := range call.WaitResults {
		rows = append(rows, renderSubagentWaitResult(p, item, roles, width)...)
	}
	return rows
}

// renderSubagentWaitResult formats one settled session outcome and its indented response text.
func renderSubagentWaitResult(
	p *theme.Theme,
	item viewdata.SubagentWaitResult,
	roles map[string]string,
	width int,
) []string {
	ref := formatSessionRef(theme.SingleLine(item.ID), roles)
	outcome := cmp.Or(theme.SingleLine(item.Outcome), subagentOutcomeDone)
	label := outcome
	if ref != "" {
		label = ref + ": " + outcome
	}
	rows := p.DetailRows(label, width, subagentOutcomeTone(outcome))
	rawResp, ok := item.Response.Get()
	if !ok {
		return rows
	}
	if resp := theme.Clean(rawResp); resp != "" {
		rows = append(rows, p.DetailRows("  "+strings.ReplaceAll(resp, "\n", "\n  "), width, theme.ToneText)...)
	}
	return rows
}

// renderSubagentStatusExpanded formats parsed session statuses or falls back to the raw result text.
func renderSubagentStatusExpanded(
	p *theme.Theme,
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	if call.StatusParsed {
		if len(call.Sessions) == 0 {
			return p.DetailRows(subagentNoSessionsText, width, theme.ToneMuted)
		}
		rows := make([]string, 0, len(call.Sessions))
		for _, item := range call.Sessions {
			ref := formatSessionRefWithRole(theme.SingleLine(item.ID), theme.SingleLine(item.Subagent), roles)
			status := effectiveSessionStatus(item)
			line := ref + ": " + status
			if desc := theme.SingleLine(item.Description); desc != "" {
				line += workflowStageSep + desc
			}
			rows = append(rows, p.DetailRows(line, width, subagentOutcomeTone(status))...)
		}
		return rows
	}
	var rows []string
	rows = append(
		rows,
		renderSubagentField(
			p,
			subagentLabelSession,
			formatSessionRef(theme.SingleLine(call.SessionID), roles),
			width,
			theme.ToneMuted,
		)...,
	)
	if call.State == viewdata.SubagentSucceeded && call.RawResult != "" {
		rows = append(rows, p.DetailRows(call.RawResult, width, theme.ToneText)...)
	}
	return rows
}

// renderSubagentStopExpanded formats the target session and stop outcome for subagent_stop.
func renderSubagentStopExpanded(
	p *theme.Theme,
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := renderSubagentField(
		p,
		subagentLabelSession,
		formatSessionRef(theme.SingleLine(call.SessionID), roles),
		width,
		theme.ToneText,
	)
	rows = append(
		rows,
		renderSubagentField(p, subagentLabelOutcome, theme.SingleLine(call.StopOutcome), width, theme.ToneMuted)...,
	)
	return rows
}

// renderSubagentField formats a labeled single-line or indented multiline value, omitting empty values.
func renderSubagentField(
	p *theme.Theme,
	label, value string,
	width int,
	valueTone theme.Tone,
) []string {
	value = theme.Clean(value)
	if value == "" {
		return nil
	}
	if strings.Contains(value, "\n") {
		rows := p.DetailRows(label+":", width, theme.ToneMuted)
		return append(rows, p.DetailRows("  "+strings.ReplaceAll(value, "\n", "\n  "), width, valueTone)...)
	}
	return p.DetailRows(label+": "+value, width, valueTone)
}
