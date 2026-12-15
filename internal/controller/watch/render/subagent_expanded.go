package render

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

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

func renderSubagentExpandedBody(
	p *theme.Theme,
	call *history.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	var rows []string
	switch call.Op {
	case history.SubagentOpInit:
		rows = append(rows, renderSubagentInitExpanded(p, call, width)...)
	case history.SubagentOpList:
		rows = append(rows, renderSubagentListExpanded(p, call, width)...)
	case history.SubagentOpStart:
		rows = append(rows, renderSubagentStartExpanded(p, call, width)...)
	case history.SubagentOpSend:
		rows = append(rows, renderSubagentSendExpanded(p, call, roles, width)...)
	case history.SubagentOpWait:
		rows = append(rows, renderSubagentWaitExpanded(p, call, roles, width)...)
	case history.SubagentOpStatus:
		rows = append(rows, renderSubagentStatusExpanded(p, call, roles, width)...)
	case history.SubagentOpStop:
		rows = append(rows, renderSubagentStopExpanded(p, call, roles, width)...)
	}
	if call.State == history.SubagentFailed && call.ErrorText != "" {
		rows = append(rows, renderSubagentField(p, subagentLabelError, call.ErrorText, width, theme.ToneFailure)...)
	}
	return rows
}

func renderSubagentInitExpanded(p *theme.Theme, call *history.SubagentCall, width int) []string {
	switch call.State {
	case history.SubagentPending:
		return renderSubagentField(p, subagentLabelStatus, subagentInitPendingState, width, theme.ToneMuted)
	case history.SubagentSucceeded:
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
	case history.SubagentFailed:
		return nil
	default:
		return nil
	}
}

func formatInitSubagents(items []history.SubagentListItem) string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name := history.SingleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func formatInitWorkflows(items []history.SubagentWorkflowItem) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id := history.SingleLine(item.ID); id != "" {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ", ")
}

func renderSubagentListExpanded(p *theme.Theme, call *history.SubagentCall, width int) []string {
	if call.ListParsed {
		if len(call.ListItems) == 0 {
			return p.DetailRows(subagentNoRolesText, width, theme.ToneMuted)
		}
		rows := make([]string, 0, len(call.ListItems))
		for _, item := range call.ListItems {
			name := history.SingleLine(item.Name)
			desc := history.SingleLine(item.Description)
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
	if call.State == history.SubagentSucceeded && call.RawResult != "" {
		return p.DetailRows(call.RawResult, width, theme.ToneText)
	}
	return nil
}

func renderSubagentStartExpanded(p *theme.Theme, call *history.SubagentCall, width int) []string {
	rows := renderSubagentField(p, subagentLabelSubagent, call.Subagent, width, theme.ToneText)
	rows = append(rows, renderSubagentField(p, subagentLabelSession, call.StartedID, width, theme.ToneText)...)
	rows = append(
		rows,
		renderSubagentField(
			p,
			subagentLabelDescription,
			history.SingleLine(call.Description),
			width,
			theme.ToneText,
		)...,
	)
	rows = append(rows, renderSubagentField(p, subagentLabelCWD, call.CWD, width, theme.ToneMuted)...)
	rows = append(rows, renderSubagentField(p, subagentLabelPrompt, call.Prompt, width, theme.ToneText)...)
	return rows
}

func renderSubagentSendExpanded(
	p *theme.Theme,
	call *history.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := renderSubagentField(
		p,
		subagentLabelSession,
		formatSessionRef(call.SessionID, roles),
		width,
		theme.ToneText,
	)
	rows = append(rows, renderSubagentField(p, subagentLabelMessage, call.Message, width, theme.ToneText)...)
	return rows
}

func renderSubagentWaitExpanded(
	p *theme.Theme,
	call *history.SubagentCall,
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
	rows = append(rows, renderSubagentField(p, subagentLabelMode, call.Mode, width, theme.ToneMuted)...)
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
		if call.State == history.SubagentSucceeded && call.RawResult != "" {
			rows = append(rows, p.DetailRows(call.RawResult, width, theme.ToneText)...)
		}
		return rows
	}
	for _, item := range call.WaitResults {
		rows = append(rows, renderSubagentWaitResult(p, item, roles, width)...)
	}
	return rows
}

func renderSubagentWaitResult(
	p *theme.Theme,
	item history.SubagentWaitResult,
	roles map[string]string,
	width int,
) []string {
	ref := formatSessionRef(history.SingleLine(item.ID), roles)
	outcome := cmp.Or(history.SingleLine(item.Outcome), subagentOutcomeDone)
	label := outcome
	if ref != "" {
		label = ref + ": " + outcome
	}
	rows := p.DetailRows(label, width, subagentOutcomeTone(outcome))
	if item.Response == nil {
		return rows
	}
	if resp := history.Clean(*item.Response); resp != "" {
		rows = append(rows, p.DetailRows("  "+strings.ReplaceAll(resp, "\n", "\n  "), width, theme.ToneText)...)
	}
	return rows
}

func renderSubagentStatusExpanded(
	p *theme.Theme,
	call *history.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	if call.StatusParsed {
		if len(call.Sessions) == 0 {
			return p.DetailRows(subagentNoSessionsText, width, theme.ToneMuted)
		}
		rows := make([]string, 0, len(call.Sessions))
		for _, item := range call.Sessions {
			ref := formatSessionRefWithRole(history.SingleLine(item.ID), history.SingleLine(item.Subagent), roles)
			status := effectiveSessionStatus(item)
			line := ref + ": " + status
			if desc := history.SingleLine(item.Description); desc != "" {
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
			formatSessionRef(call.SessionID, roles),
			width,
			theme.ToneMuted,
		)...,
	)
	if call.State == history.SubagentSucceeded && call.RawResult != "" {
		rows = append(rows, p.DetailRows(call.RawResult, width, theme.ToneText)...)
	}
	return rows
}

func renderSubagentStopExpanded(
	p *theme.Theme,
	call *history.SubagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := renderSubagentField(
		p,
		subagentLabelSession,
		formatSessionRef(call.SessionID, roles),
		width,
		theme.ToneText,
	)
	rows = append(rows, renderSubagentField(p, subagentLabelOutcome, call.StopOutcome, width, theme.ToneMuted)...)
	return rows
}

func renderSubagentField(
	p *theme.Theme,
	label, value string,
	width int,
	valueTone theme.Tone,
) []string {
	if value == "" {
		return nil
	}
	if strings.Contains(value, "\n") {
		rows := p.DetailRows(label+":", width, theme.ToneMuted)
		return append(rows, p.DetailRows("  "+strings.ReplaceAll(value, "\n", "\n  "), width, valueTone)...)
	}
	return p.DetailRows(label+": "+value, width, valueTone)
}
