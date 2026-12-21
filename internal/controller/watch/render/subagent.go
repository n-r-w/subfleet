package render

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// Display labels used across collapsed and expanded subagent tool call cards.
const (
	subagentUnverified     = "Unverified "
	subagentFailedSuffix   = "failed"
	subagentInitPending    = "initializing…"
	subagentInitReady      = "ready"
	subagentListEmpty      = "none"
	subagentWaitPending    = "waiting…"
	subagentWaitTimedOut   = "timed out"
	subagentWaitInactive   = "inactive"
	subagentWaitLabel      = "%s: %s"
	subagentWaitStoppedBy  = "stopped by %s"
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
	call *viewdata.SubagentCall,
	roles map[string]string,
	width int,
	expand bool,
) []string {
	if call == nil {
		return nil
	}
	color := subagentCallTone(call)
	heading := subagentHeading(call, roles, expand)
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
func subagentCallTone(call *viewdata.SubagentCall) theme.Tone {
	switch call.State {
	case viewdata.SubagentFailed:
		return theme.ToneFailure
	case viewdata.SubagentSucceeded:
		if call.Op == viewdata.SubagentOpWait {
			if call.WaitTimeout || slices.ContainsFunc(call.WaitResults, isStoppedWaitResult) {
				return theme.ToneActivity
			}
			if len(call.WaitResults) == 0 && len(call.WaitInactiveSessionIDs) > 0 {
				return theme.ToneMuted
			}
		}
		return theme.ToneSuccess
	case viewdata.SubagentPending:
		return theme.ToneAccent
	default:
		return theme.ToneAccent
	}
}

// isStoppedWaitResult identifies a wait result that warrants stop highlighting.
func isStoppedWaitResult(item viewdata.SubagentWaitResult) bool {
	return item.Outcome == subagentOutcomeStopped
}

// subagentHeading marks native tool observations as unverified and keeps expanded wait headers compact.
func subagentHeading(call *viewdata.SubagentCall, roles map[string]string, expand bool) string {
	// Watch sees native tool observations, not the daemon's verified action records.
	heading := subagentUnverified + workflowIcon + string(call.Op)
	if expand && call.Op == viewdata.SubagentOpWait {
		return heading
	}
	if summary := subagentSummary(call, roles); summary != "" {
		heading += workflowStageSep + summary
	}
	if call.State == viewdata.SubagentFailed {
		heading += workflowStageSep + subagentFailedSuffix
	}
	return heading
}

// subagentSummary returns the compact operation-specific summary appended to a card heading.
func subagentSummary(call *viewdata.SubagentCall, roles map[string]string) string {
	switch call.Op {
	case viewdata.SubagentOpInit:
		return subagentInitSummary(call)
	case viewdata.SubagentOpList:
		return subagentListSummary(call)
	case viewdata.SubagentOpStart:
		return subagentStartSummary(call)
	case viewdata.SubagentOpSend, viewdata.SubagentOpStop:
		return formatSessionRef(theme.SingleLine(call.SessionID), roles)
	case viewdata.SubagentOpWait:
		return subagentWaitSummary(call, roles)
	case viewdata.SubagentOpStatus:
		return subagentStatusSummary(call, roles)
	default:
		return ""
	}
}

// subagentInitSummary summarizes an init MCP call's pending or ready state.
func subagentInitSummary(call *viewdata.SubagentCall) string {
	switch call.State {
	case viewdata.SubagentPending:
		return subagentInitPending
	case viewdata.SubagentSucceeded:
		return subagentInitReady
	case viewdata.SubagentFailed:
		return ""
	default:
		return ""
	}
}

// subagentListSummary summarizes the role names returned by a parsed subagent_list call.
func subagentListSummary(call *viewdata.SubagentCall) string {
	if call.State != viewdata.SubagentSucceeded || !call.ListParsed {
		return ""
	}
	if len(call.ListItems) == 0 {
		return subagentListEmpty
	}
	names := make([]string, 0, len(call.ListItems))
	for _, item := range call.ListItems {
		if name := theme.SingleLine(item.Name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return subagentListEmpty
	}
	return strings.Join(names, ", ")
}

// subagentStartSummary formats the started subagent role and session ID when known.
func subagentStartSummary(call *viewdata.SubagentCall) string {
	subagent := theme.SingleLine(call.Subagent)
	startedID := theme.SingleLine(call.StartedID)
	switch {
	case subagent != "" && startedID != "":
		return fmt.Sprintf("%s (%s)", subagent, startedID)
	case subagent != "":
		return subagent
	case startedID != "":
		return startedID
	default:
		return ""
	}
}

// subagentWaitSummary summarizes waited sessions, timeout status, and settled outcomes.
func subagentWaitSummary(call *viewdata.SubagentCall, roles map[string]string) string {
	if call.State == viewdata.SubagentPending {
		if len(call.SessionIDs) == 0 {
			return subagentWaitPending
		}
		list, hasRole := formatSessionListWithFlag(call.SessionIDs, roles)
		if hasRole {
			return list + workflowStageSep + subagentWaitPending
		}
		return fmt.Sprintf("%s (%s)", list, subagentWaitPending)
	}
	if call.State == viewdata.SubagentFailed || !call.WaitParsed {
		return formatSessionList(call.SessionIDs, roles)
	}
	sessionName := waitSessionNamer(call, roles)
	inactive := waitSessionNames(call.WaitInactiveSessionIDs, sessionName)
	var parts []string
	if call.WaitTimeout {
		if inactive == "" && len(call.WaitResults) == 0 {
			if list := formatSessionList(call.SessionIDs, roles); list != "" {
				return list + workflowStageSep + subagentWaitTimedOut
			}
		}
		parts = append(parts, subagentWaitTimedOut)
	}
	if len(call.WaitResults) > 0 {
		results := make([]string, 0, len(call.WaitResults))
		for _, item := range call.WaitResults {
			results = append(results, waitResultLabel(item, sessionName))
		}
		parts = append(parts, strings.Join(results, ", "))
	}
	if inactive != "" {
		if len(parts) == 0 {
			return fmt.Sprintf(subagentWaitLabel, inactive, subagentWaitInactive)
		}
		parts = append(parts, fmt.Sprintf(subagentWaitLabel, subagentWaitInactive, inactive))
	}
	if len(parts) > 0 {
		return strings.Join(parts, workflowStageSep)
	}
	return formatSessionList(call.SessionIDs, roles)
}

// waitResultLabel presents the settled target and attributes stops without changing their outcome.
func waitResultLabel(item viewdata.SubagentWaitResult, sessionName func(string) string) string {
	outcome := cmp.Or(theme.SingleLine(item.Outcome), subagentOutcomeDone)
	if by := theme.SingleLine(item.StoppedBy.OrEmpty()); outcome == subagentOutcomeStopped && by != "" {
		outcome = fmt.Sprintf(subagentWaitStoppedBy, by)
	}
	if name := sessionName(item.ID); name != "" {
		return fmt.Sprintf(subagentWaitLabel, name, outcome)
	}
	return outcome
}

// waitSessionNames joins the nonempty labels for a list of wait targets.
func waitSessionNames(ids []string, sessionName func(string) string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if name := sessionName(id); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// waitSessionNamer uses a learned role alone only if it identifies one target in this wait.
func waitSessionNamer(call *viewdata.SubagentCall, roles map[string]string) func(string) string {
	uniqueIDByRole := make(map[string]string)
	record := func(rawID string) {
		id := theme.SingleLine(rawID)
		role := theme.SingleLine(roles[id])
		if id == "" || role == "" {
			return
		}
		// An empty stored ID marks a shared role; repeated observations of one ID do not.
		if previous, found := uniqueIDByRole[role]; !found {
			uniqueIDByRole[role] = id
		} else if previous != id {
			uniqueIDByRole[role] = ""
		}
	}
	for _, id := range call.SessionIDs {
		record(id)
	}
	// Native history can contain the result without the original tool call.
	for _, item := range call.WaitResults {
		record(item.ID)
	}
	for _, id := range call.WaitInactiveSessionIDs {
		record(id)
	}
	return func(rawID string) string {
		id := theme.SingleLine(rawID)
		role := theme.SingleLine(roles[id])
		if id != "" && uniqueIDByRole[role] == id {
			return role
		}
		return formatSessionRef(id, roles)
	}
}

// subagentStatusSummary summarizes a single session status or aggregate counts across sessions.
func subagentStatusSummary(call *viewdata.SubagentCall, roles map[string]string) string {
	if call.State != viewdata.SubagentSucceeded || !call.StatusParsed {
		return formatSessionRef(theme.SingleLine(call.SessionID), roles)
	}
	switch len(call.Sessions) {
	case 0:
		return subagentZeroSessions
	case 1:
		s := call.Sessions[0]
		ref := formatSessionRefWithRole(theme.SingleLine(s.ID), theme.SingleLine(s.Subagent), roles)
		return ref + ": " + effectiveSessionStatus(s)
	default:
		return fmt.Sprintf("%d sessions (%s)", len(call.Sessions), summarizeSessionCounts(call.Sessions))
	}
}

// renderSubagentCollapsedBody returns the single-line preview and any failure text for a collapsed card.
func renderSubagentCollapsedBody(p *theme.Theme, call *viewdata.SubagentCall, width int) []string {
	var rows []string
	switch call.Op {
	case viewdata.SubagentOpStart:
		if preview := cmp.Or(theme.SingleLine(call.Description), firstNonEmptyLine(call.Prompt)); preview != "" {
			rows = append(rows, p.DetailRows(preview, width, theme.ToneText)...)
		}
	case viewdata.SubagentOpSend:
		if preview := firstNonEmptyLine(call.Message); preview != "" {
			rows = append(rows, p.DetailRows(preview, width, theme.ToneText)...)
		}
	case viewdata.SubagentOpInit,
		viewdata.SubagentOpList,
		viewdata.SubagentOpWait,
		viewdata.SubagentOpStatus,
		viewdata.SubagentOpStop:
	}
	if call.State == viewdata.SubagentFailed && call.ErrorText != "" {
		rows = append(rows, p.DetailRows(call.ErrorText, width, theme.ToneFailure)...)
	}
	return rows
}

// formatSessionRef formats a session ID annotated with its learned role when available.
func formatSessionRef(id string, roles map[string]string) string {
	return formatSessionRefWithRole(id, "", roles)
}

// formatSessionRefWithRole formats a session ID using explicitRole before falling back to roles.
func formatSessionRefWithRole(id, explicitRole string, roles map[string]string) string {
	if id == "" {
		return ""
	}
	role := cmp.Or(explicitRole, theme.SingleLine(roles[id]))
	if role == "" {
		return id
	}
	return fmt.Sprintf("%s (%s)", id, role)
}

// formatSessionList formats multiple session IDs with learned role annotations.
func formatSessionList(ids []string, roles map[string]string) string {
	list, _ := formatSessionListWithFlag(ids, roles)
	return list
}

// formatSessionListWithFlag formats session IDs and reports whether any ID matched a learned role.
func formatSessionListWithFlag(ids []string, roles map[string]string) (string, bool) {
	if len(ids) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(ids))
	hasRole := false
	for _, rawID := range ids {
		id := theme.SingleLine(rawID)
		if id == "" {
			continue
		}
		if theme.SingleLine(roles[id]) != "" {
			hasRole = true
		}
		parts = append(parts, formatSessionRef(id, roles))
	}
	return strings.Join(parts, ", "), hasRole
}

// effectiveSessionStatus prefers running, then outcome, status, or done for display summaries.
func effectiveSessionStatus(s viewdata.SubagentStatusSession) string {
	status := theme.SingleLine(s.Status)
	outcome := theme.SingleLine(s.Outcome)
	if status == subagentOutcomeRunning {
		return subagentOutcomeRunning
	}
	return cmp.Or(outcome, status, subagentOutcomeDone)
}

// summarizeSessionCounts groups sessions by effective status in priority then alphabetical order.
func summarizeSessionCounts(sessions []viewdata.SubagentStatusSession) string {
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

// subagentOutcomeTone maps a settled or active subagent outcome string to its palette tone.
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

// firstNonEmptyLine returns the first non-blank sanitized line from text.
func firstNonEmptyLine(text string) string {
	for line := range strings.SplitSeq(theme.Clean(text), "\n") {
		if s := theme.SingleLine(line); s != "" {
			return s
		}
	}
	return ""
}
