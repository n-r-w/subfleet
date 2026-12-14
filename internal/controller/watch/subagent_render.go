package watch

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	subagentFailedSuffix   = "failed"
	subagentInitPending    = "initializing…"
	subagentInitReady      = "ready"
	subagentListEmpty      = "none"
	subagentWaitPending    = "waiting…"
	subagentWaitTimedOut   = "timed out"
	subagentOutcomeRunning = "running"
	subagentOutcomeDone    = "done"
	subagentOutcomeOK      = "completed"
	subagentOutcomeFailed  = "failed"
	subagentOutcomeStopped = "stopped"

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
	subagentZeroSessions     = "0 sessions"
	subagentInitPendingState = "initializing"
)

// renderSubagentCall renders one subagent_* MCP tool call card in collapsed or expanded form.
func (p *Theme) renderSubagentCall(
	call *subagentCall,
	roles map[string]string,
	width int,
	expand bool,
) []string {
	if call == nil {
		return nil
	}
	color := subagentCallTone(call)
	heading := subagentHeading(call, roles)
	var body []string
	if expand {
		body = p.renderSubagentExpandedBody(call, roles, width)
	} else {
		body = p.renderSubagentCollapsedBody(call, width)
	}
	rows := make([]string, 0, 1+len(body))
	rows = append(rows, " "+bold(p.tint(heading, color)))
	rows = append(rows, body...)
	for i, line := range rows {
		rows[i] = p.fill(line, width, toolBackground)
	}
	return rows
}

func subagentCallTone(call *subagentCall) tone {
	switch call.state {
	case subagentFailed:
		return failure
	case subagentSucceeded:
		if call.op == subagentOpWait && call.waitTimeout {
			return activity
		}
		return success
	case subagentPending:
		return accent
	default:
		return accent
	}
}

func subagentHeading(call *subagentCall, roles map[string]string) string {
	heading := workflowIcon + call.op
	if summary := subagentSummary(call, roles); summary != "" {
		heading += workflowStageSep + summary
	}
	if call.state == subagentFailed {
		heading += workflowStageSep + subagentFailedSuffix
	}
	return heading
}

func subagentSummary(call *subagentCall, roles map[string]string) string {
	switch call.op {
	case subagentOpInit:
		return subagentInitSummary(call)
	case subagentOpList:
		return subagentListSummary(call)
	case subagentOpStart:
		return subagentStartSummary(call)
	case subagentOpSend, subagentOpStop:
		return formatSessionRef(call.sessionID, roles)
	case subagentOpWait:
		return subagentWaitSummary(call, roles)
	case subagentOpStatus:
		return subagentStatusSummary(call, roles)
	default:
		return ""
	}
}

func subagentInitSummary(call *subagentCall) string {
	switch call.state {
	case subagentPending:
		return subagentInitPending
	case subagentSucceeded:
		return subagentInitReady
	case subagentFailed:
		return ""
	default:
		return ""
	}
}

func subagentListSummary(call *subagentCall) string {
	if call.state != subagentSucceeded || !call.listParsed {
		return ""
	}
	if len(call.listItems) == 0 {
		return subagentListEmpty
	}
	names := make([]string, 0, len(call.listItems))
	for _, item := range call.listItems {
		if name := singleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return subagentListEmpty
	}
	return strings.Join(names, ", ")
}

func subagentStartSummary(call *subagentCall) string {
	switch {
	case call.subagent != "" && call.startedID != "":
		return fmt.Sprintf("%s (%s)", call.subagent, call.startedID)
	case call.subagent != "":
		return call.subagent
	case call.startedID != "":
		return call.startedID
	default:
		return ""
	}
}

func subagentWaitSummary(call *subagentCall, roles map[string]string) string {
	if call.state == subagentPending {
		if len(call.sessionIDs) == 0 {
			return subagentWaitPending
		}
		list, hasRole := formatSessionListWithFlag(call.sessionIDs, roles)
		if hasRole {
			return list + workflowStageSep + subagentWaitPending
		}
		return fmt.Sprintf("%s (%s)", list, subagentWaitPending)
	}
	if call.state == subagentFailed || !call.waitParsed {
		return formatSessionList(call.sessionIDs, roles)
	}
	parts := make([]string, 0, len(call.waitResults))
	for _, item := range call.waitResults {
		ref := formatSessionRef(singleLine(item.ID), roles)
		outcome := cmp.Or(singleLine(item.Outcome), subagentOutcomeDone)
		if ref != "" {
			parts = append(parts, ref+": "+outcome)
		} else {
			parts = append(parts, outcome)
		}
	}
	if call.waitTimeout {
		if len(parts) > 0 {
			return subagentWaitTimedOut + workflowStageSep + strings.Join(parts, ", ")
		}
		if list := formatSessionList(call.sessionIDs, roles); list != "" {
			return list + workflowStageSep + subagentWaitTimedOut
		}
		return subagentWaitTimedOut
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	return formatSessionList(call.sessionIDs, roles)
}

func subagentStatusSummary(call *subagentCall, roles map[string]string) string {
	if call.state != subagentSucceeded || !call.statusParsed {
		return formatSessionRef(call.sessionID, roles)
	}
	switch len(call.sessions) {
	case 0:
		return subagentZeroSessions
	case 1:
		s := call.sessions[0]
		ref := formatSessionRefWithRole(singleLine(s.ID), singleLine(s.Subagent), roles)
		return ref + ": " + effectiveSessionStatus(s)
	default:
		return fmt.Sprintf("%d sessions (%s)", len(call.sessions), summarizeSessionCounts(call.sessions))
	}
}

func (p *Theme) renderSubagentCollapsedBody(call *subagentCall, width int) []string {
	var rows []string
	switch call.op {
	case subagentOpStart:
		if preview := cmp.Or(singleLine(call.description), firstNonEmptyLine(call.prompt)); preview != "" {
			rows = append(rows, p.detailRows(preview, width, textTone)...)
		}
	case subagentOpSend:
		if preview := firstNonEmptyLine(call.message); preview != "" {
			rows = append(rows, p.detailRows(preview, width, textTone)...)
		}
	}
	if call.state == subagentFailed && call.errorText != "" {
		rows = append(rows, p.detailRows(call.errorText, width, failure)...)
	}
	return rows
}

func (p *Theme) renderSubagentExpandedBody(
	call *subagentCall,
	roles map[string]string,
	width int,
) []string {
	var rows []string
	switch call.op {
	case subagentOpInit:
		rows = append(rows, p.renderSubagentInitExpanded(call, width)...)
	case subagentOpList:
		rows = append(rows, p.renderSubagentListExpanded(call, width)...)
	case subagentOpStart:
		rows = append(rows, p.renderSubagentStartExpanded(call, width)...)
	case subagentOpSend:
		rows = append(rows, p.renderSubagentSendExpanded(call, roles, width)...)
	case subagentOpWait:
		rows = append(rows, p.renderSubagentWaitExpanded(call, roles, width)...)
	case subagentOpStatus:
		rows = append(rows, p.renderSubagentStatusExpanded(call, roles, width)...)
	case subagentOpStop:
		rows = append(rows, p.renderSubagentStopExpanded(call, roles, width)...)
	}
	if call.state == subagentFailed && call.errorText != "" {
		rows = append(rows, p.renderSubagentField(subagentLabelError, call.errorText, width, failure)...)
	}
	return rows
}

func (p *Theme) renderSubagentInitExpanded(call *subagentCall, width int) []string {
	switch call.state {
	case subagentPending:
		return p.renderSubagentField(subagentLabelStatus, subagentInitPendingState, width, muted)
	case subagentSucceeded:
		rows := p.renderSubagentField(subagentLabelStatus, subagentInitReady, width, muted)
		rows = append(
			rows,
			p.renderSubagentField(subagentLabelSubagents, formatInitSubagents(call.initSubagents), width, textTone)...,
		)
		rows = append(
			rows,
			p.renderSubagentField(subagentLabelWorkflows, formatInitWorkflows(call.initWorkflows), width, textTone)...,
		)
		return rows
	case subagentFailed:
		return nil
	default:
		return nil
	}
}

func formatInitSubagents(items []subagentListItem) string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name := singleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func formatInitWorkflows(items []subagentWorkflowItem) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id := singleLine(item.ID); id != "" {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ", ")
}

func (p *Theme) renderSubagentListExpanded(call *subagentCall, width int) []string {
	if call.listParsed {
		if len(call.listItems) == 0 {
			return p.detailRows(subagentNoRolesText, width, muted)
		}
		rows := make([]string, 0, len(call.listItems))
		for _, item := range call.listItems {
			name := singleLine(item.Name)
			desc := singleLine(item.Description)
			line := name
			if desc != "" {
				line = name + ": " + desc
			}
			if line != "" {
				rows = append(rows, p.detailRows(line, width, textTone)...)
			}
		}
		return rows
	}
	if call.state == subagentSucceeded && call.rawResult != "" {
		return p.detailRows(call.rawResult, width, textTone)
	}
	return nil
}

func (p *Theme) renderSubagentStartExpanded(call *subagentCall, width int) []string {
	rows := p.renderSubagentField(subagentLabelSubagent, call.subagent, width, textTone)
	rows = append(rows, p.renderSubagentField(subagentLabelSession, call.startedID, width, textTone)...)
	rows = append(
		rows,
		p.renderSubagentField(subagentLabelDescription, singleLine(call.description), width, textTone)...)
	rows = append(rows, p.renderSubagentField(subagentLabelCWD, call.cwd, width, muted)...)
	rows = append(rows, p.renderSubagentField(subagentLabelPrompt, call.prompt, width, textTone)...)
	return rows
}

func (p *Theme) renderSubagentSendExpanded(
	call *subagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := p.renderSubagentField(subagentLabelSession, formatSessionRef(call.sessionID, roles), width, textTone)
	rows = append(rows, p.renderSubagentField(subagentLabelMessage, call.message, width, textTone)...)
	return rows
}

func (p *Theme) renderSubagentWaitExpanded(
	call *subagentCall,
	roles map[string]string,
	width int,
) []string {
	var rows []string
	rows = append(
		rows,
		p.renderSubagentField(subagentLabelSessions, formatSessionList(call.sessionIDs, roles), width, muted)...)
	rows = append(rows, p.renderSubagentField(subagentLabelMode, call.mode, width, muted)...)
	if seconds, ok := call.timeoutSeconds.Get(); ok {
		rows = append(
			rows,
			p.renderSubagentField(subagentLabelTimeout, strconv.FormatFloat(seconds, 'f', -1, 64)+"s", width, muted)...,
		)
	}
	if call.waitTimeout {
		rows = append(rows, p.renderSubagentField(subagentLabelTimedOut, subagentYes, width, activity)...)
	}
	if !call.waitParsed {
		if call.state == subagentSucceeded && call.rawResult != "" {
			rows = append(rows, p.detailRows(call.rawResult, width, textTone)...)
		}
		return rows
	}
	for _, item := range call.waitResults {
		rows = append(rows, p.renderSubagentWaitResult(item, roles, width)...)
	}
	return rows
}

func (p *Theme) renderSubagentWaitResult(
	item subagentWaitResult,
	roles map[string]string,
	width int,
) []string {
	ref := formatSessionRef(singleLine(item.ID), roles)
	outcome := cmp.Or(singleLine(item.Outcome), subagentOutcomeDone)
	label := outcome
	if ref != "" {
		label = ref + ": " + outcome
	}
	rows := p.detailRows(label, width, subagentOutcomeTone(outcome))
	if item.Response == nil {
		return rows
	}
	if resp := clean(*item.Response); resp != "" {
		rows = append(rows, p.detailRows("  "+strings.ReplaceAll(resp, "\n", "\n  "), width, textTone)...)
	}
	return rows
}

func (p *Theme) renderSubagentStatusExpanded(
	call *subagentCall,
	roles map[string]string,
	width int,
) []string {
	if call.statusParsed {
		if len(call.sessions) == 0 {
			return p.detailRows(subagentNoSessionsText, width, muted)
		}
		rows := make([]string, 0, len(call.sessions))
		for _, item := range call.sessions {
			ref := formatSessionRefWithRole(singleLine(item.ID), singleLine(item.Subagent), roles)
			status := effectiveSessionStatus(item)
			line := ref + ": " + status
			if desc := singleLine(item.Description); desc != "" {
				line += workflowStageSep + desc
			}
			rows = append(rows, p.detailRows(line, width, subagentOutcomeTone(status))...)
		}
		return rows
	}
	var rows []string
	rows = append(
		rows,
		p.renderSubagentField(subagentLabelSession, formatSessionRef(call.sessionID, roles), width, muted)...)
	if call.state == subagentSucceeded && call.rawResult != "" {
		rows = append(rows, p.detailRows(call.rawResult, width, textTone)...)
	}
	return rows
}

func (p *Theme) renderSubagentStopExpanded(
	call *subagentCall,
	roles map[string]string,
	width int,
) []string {
	rows := p.renderSubagentField(subagentLabelSession, formatSessionRef(call.sessionID, roles), width, textTone)
	rows = append(rows, p.renderSubagentField(subagentLabelOutcome, call.stopOutcome, width, muted)...)
	return rows
}

func (p *Theme) renderSubagentField(label, value string, width int, valueTone tone) []string {
	if value == "" {
		return nil
	}
	if strings.Contains(value, "\n") {
		rows := p.detailRows(label+":", width, muted)
		return append(rows, p.detailRows("  "+strings.ReplaceAll(value, "\n", "\n  "), width, valueTone)...)
	}
	return p.detailRows(label+": "+value, width, valueTone)
}

func formatSessionRef(id string, roles map[string]string) string {
	return formatSessionRefWithRole(id, "", roles)
}

func formatSessionRefWithRole(id, explicitRole string, roles map[string]string) string {
	if id == "" {
		return ""
	}
	role := cmp.Or(explicitRole, roles[id])
	if role == "" {
		return id
	}
	return fmt.Sprintf("%s (%s)", id, role)
}

func formatSessionList(ids []string, roles map[string]string) string {
	list, _ := formatSessionListWithFlag(ids, roles)
	return list
}

func formatSessionListWithFlag(ids []string, roles map[string]string) (string, bool) {
	if len(ids) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(ids))
	hasRole := false
	for _, id := range ids {
		if id == "" {
			continue
		}
		if roles[id] != "" {
			hasRole = true
		}
		parts = append(parts, formatSessionRef(id, roles))
	}
	return strings.Join(parts, ", "), hasRole
}

func effectiveSessionStatus(s subagentStatusSession) string {
	status := singleLine(s.Status)
	outcome := singleLine(s.Outcome)
	if status == subagentOutcomeRunning {
		return subagentOutcomeRunning
	}
	return cmp.Or(outcome, status, subagentOutcomeDone)
}

func summarizeSessionCounts(sessions []subagentStatusSession) string {
	counts := make(map[string]int, len(sessions))
	for _, s := range sessions {
		counts[effectiveSessionStatus(s)]++
	}
	priority := []string{subagentOutcomeRunning, subagentOutcomeOK, subagentOutcomeFailed, subagentOutcomeStopped}
	parts := make([]string, 0, len(counts))
	seen := make(map[string]bool, len(priority))
	for _, key := range priority {
		if n := counts[key]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, key))
			seen[key] = true
		}
	}
	var extra []string
	for key := range counts {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	slices.Sort(extra)
	for _, key := range extra {
		parts = append(parts, fmt.Sprintf("%d %s", counts[key], key))
	}
	return strings.Join(parts, ", ")
}

func subagentOutcomeTone(outcome string) tone {
	switch outcome {
	case subagentOutcomeOK:
		return success
	case subagentOutcomeFailed:
		return failure
	case subagentOutcomeRunning:
		return activity
	default:
		return muted
	}
}

func firstNonEmptyLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if s := singleLine(line); s != "" {
			return s
		}
	}
	return ""
}
