package render

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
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
	subagentZeroSessions   = "0 sessions"
)

// subagentCall renders one subagent_* or init MCP tool call card in collapsed or expanded form.
func subagentCall(
	p *theme.Theme,
	call *history.SubagentCall,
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
		body = renderSubagentExpandedBody(p, call, roles, width)
	} else {
		body = renderSubagentCollapsedBody(p, call, width)
	}
	rows := make([]string, 0, 1+len(body))
	rows = append(rows, " "+theme.Bold(p.Tint(heading, color)))
	rows = append(rows, body...)
	for i, line := range rows {
		rows[i] = p.Fill(line, width, theme.ToneToolBackground)
	}
	return rows
}

// subagentCallTone maps a subagent MCP tool call state to its palette tone.
func subagentCallTone(call *history.SubagentCall) theme.Tone {
	switch call.State {
	case history.SubagentFailed:
		return theme.ToneFailure
	case history.SubagentSucceeded:
		if call.Op == history.SubagentOpWait && call.WaitTimeout {
			return theme.ToneActivity
		}
		return theme.ToneSuccess
	case history.SubagentPending:
		return theme.ToneAccent
	default:
		return theme.ToneAccent
	}
}

func subagentHeading(call *history.SubagentCall, roles map[string]string) string {
	heading := workflowIcon + call.Op
	if summary := subagentSummary(call, roles); summary != "" {
		heading += workflowStageSep + summary
	}
	if call.State == history.SubagentFailed {
		heading += workflowStageSep + subagentFailedSuffix
	}
	return heading
}

func subagentSummary(call *history.SubagentCall, roles map[string]string) string {
	switch call.Op {
	case history.SubagentOpInit:
		return subagentInitSummary(call)
	case history.SubagentOpList:
		return subagentListSummary(call)
	case history.SubagentOpStart:
		return subagentStartSummary(call)
	case history.SubagentOpSend, history.SubagentOpStop:
		return formatSessionRef(call.SessionID, roles)
	case history.SubagentOpWait:
		return subagentWaitSummary(call, roles)
	case history.SubagentOpStatus:
		return subagentStatusSummary(call, roles)
	default:
		return ""
	}
}

func subagentInitSummary(call *history.SubagentCall) string {
	switch call.State {
	case history.SubagentPending:
		return subagentInitPending
	case history.SubagentSucceeded:
		return subagentInitReady
	case history.SubagentFailed:
		return ""
	default:
		return ""
	}
}

func subagentListSummary(call *history.SubagentCall) string {
	if call.State != history.SubagentSucceeded || !call.ListParsed {
		return ""
	}
	if len(call.ListItems) == 0 {
		return subagentListEmpty
	}
	names := make([]string, 0, len(call.ListItems))
	for _, item := range call.ListItems {
		if name := history.SingleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return subagentListEmpty
	}
	return strings.Join(names, ", ")
}

func subagentStartSummary(call *history.SubagentCall) string {
	switch {
	case call.Subagent != "" && call.StartedID != "":
		return fmt.Sprintf("%s (%s)", call.Subagent, call.StartedID)
	case call.Subagent != "":
		return call.Subagent
	case call.StartedID != "":
		return call.StartedID
	default:
		return ""
	}
}

func subagentWaitSummary(call *history.SubagentCall, roles map[string]string) string {
	if call.State == history.SubagentPending {
		if len(call.SessionIDs) == 0 {
			return subagentWaitPending
		}
		list, hasRole := formatSessionListWithFlag(call.SessionIDs, roles)
		if hasRole {
			return list + workflowStageSep + subagentWaitPending
		}
		return fmt.Sprintf("%s (%s)", list, subagentWaitPending)
	}
	if call.State == history.SubagentFailed || !call.WaitParsed {
		return formatSessionList(call.SessionIDs, roles)
	}
	parts := make([]string, 0, len(call.WaitResults))
	for _, item := range call.WaitResults {
		ref := formatSessionRef(history.SingleLine(item.ID), roles)
		outcome := cmp.Or(history.SingleLine(item.Outcome), subagentOutcomeDone)
		if ref != "" {
			parts = append(parts, ref+": "+outcome)
		} else {
			parts = append(parts, outcome)
		}
	}
	if call.WaitTimeout {
		if len(parts) > 0 {
			return subagentWaitTimedOut + workflowStageSep + strings.Join(parts, ", ")
		}
		if list := formatSessionList(call.SessionIDs, roles); list != "" {
			return list + workflowStageSep + subagentWaitTimedOut
		}
		return subagentWaitTimedOut
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	return formatSessionList(call.SessionIDs, roles)
}

func subagentStatusSummary(call *history.SubagentCall, roles map[string]string) string {
	if call.State != history.SubagentSucceeded || !call.StatusParsed {
		return formatSessionRef(call.SessionID, roles)
	}
	switch len(call.Sessions) {
	case 0:
		return subagentZeroSessions
	case 1:
		s := call.Sessions[0]
		ref := formatSessionRefWithRole(history.SingleLine(s.ID), history.SingleLine(s.Subagent), roles)
		return ref + ": " + effectiveSessionStatus(s)
	default:
		return fmt.Sprintf("%d sessions (%s)", len(call.Sessions), summarizeSessionCounts(call.Sessions))
	}
}

func renderSubagentCollapsedBody(p *theme.Theme, call *history.SubagentCall, width int) []string {
	var rows []string
	switch call.Op {
	case history.SubagentOpStart:
		if preview := cmp.Or(history.SingleLine(call.Description), firstNonEmptyLine(call.Prompt)); preview != "" {
			rows = append(rows, p.DetailRows(preview, width, theme.ToneText)...)
		}
	case history.SubagentOpSend:
		if preview := firstNonEmptyLine(call.Message); preview != "" {
			rows = append(rows, p.DetailRows(preview, width, theme.ToneText)...)
		}
	}
	if call.State == history.SubagentFailed && call.ErrorText != "" {
		rows = append(rows, p.DetailRows(call.ErrorText, width, theme.ToneFailure)...)
	}
	return rows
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

func effectiveSessionStatus(s history.SubagentStatusSession) string {
	status := history.SingleLine(s.Status)
	outcome := history.SingleLine(s.Outcome)
	if status == subagentOutcomeRunning {
		return subagentOutcomeRunning
	}
	return cmp.Or(outcome, status, subagentOutcomeDone)
}

func summarizeSessionCounts(sessions []history.SubagentStatusSession) string {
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

func subagentOutcomeTone(outcome string) theme.Tone {
	switch outcome {
	case subagentOutcomeOK:
		return theme.ToneSuccess
	case subagentOutcomeFailed:
		return theme.ToneFailure
	case subagentOutcomeRunning:
		return theme.ToneActivity
	default:
		return theme.ToneMuted
	}
}

func firstNonEmptyLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if s := history.SingleLine(line); s != "" {
			return s
		}
	}
	return ""
}
