package render

import (
	"fmt"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// RunHeaderRows reserves identity and attribution above the chronology divider.
const RunHeaderRows = 2

// ChronologyRows formats the selected run's transition events and optional expanded metadata.
func ChronologyRows(p *theme.Theme, r *operator.WorkflowRun, width int, expand bool) []string {
	const noEvents = " No transition history recorded"
	var rows []string
	if expand {
		for _, line := range theme.WrapDetails(runExpandedMeta(r), width) {
			rows = append(rows, p.Tint(" "+line, theme.ToneMuted))
		}
		rows = append(rows, "")
	}
	if len(r.Events) == 0 {
		return append(rows, p.Tint(noEvents, theme.ToneMuted))
	}
	for i := range r.Events {
		if i > 0 {
			rows = append(rows, "")
		}
		rows = append(rows, workflowEvent(p, &r.Events[i], width, expand, true, true)...)
	}
	return rows
}

// RunListItem formats one compact two-line run entry in the left runs list.
func RunListItem(p *theme.Theme, r *operator.WorkflowRun, selected, focused bool, width int) []string {
	const (
		selectedMarker = " ▸ "
		plainMarker    = "   "
		revTimeLayout  = "15:04"
	)
	marker := plainMarker
	if selected {
		marker = p.Tint(selectedMarker, identifierTone(focused))
	}
	icon, color := runStatusIndicator(r.Status)
	line1 := marker + p.Tint(icon, color) + " " +
		p.Tint(history.SingleLine(r.WorkflowId), identifierTone(focused)) +
		p.Tint(workflowStageSep+history.SingleLine(r.StageId), theme.ToneText)
	meta := runAttribution(r)
	if desc := runDescription(r); desc != "" {
		meta += headerSeparator + desc
	}
	meta += fmt.Sprintf(" · r%d · %s", r.Revision, r.UpdatedAt.Local().Format(revTimeLayout))
	line2 := plainMarker + p.Tint(meta, theme.ToneMuted)
	lines := []string{theme.Fit(line1, width), theme.Fit(line2, width)}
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

// RunHeader formats the two-line header above the selected run's chronology.
func RunHeader(
	p *theme.Theme,
	r *operator.WorkflowRun,
	width, headerRows int,
	focused bool,
	below int,
) []string {
	const (
		belowFormat = " ↓ %d"
		sessionHint = " · Enter: session"
		revFormat   = " · r%d"
	)
	_, statusColor := runStatusIndicator(r.Status)
	statusText := p.Tint(history.SingleLine(string(r.Status)), statusColor)
	revText := p.Tint(fmt.Sprintf(revFormat, r.Revision), theme.ToneMuted)
	belowText := ""
	if below > 0 {
		belowText = p.Tint(fmt.Sprintf(belowFormat, below), theme.ToneMuted)
	}
	stage := history.SingleLine(r.StageId)
	title := " " + theme.Bold(p.Tint(history.SingleLine(r.WorkflowId), FocusTone(focused))) +
		p.Tint(headerSeparator, theme.ToneMuted) + p.Tint(stage, theme.ToneText) +
		p.Tint(headerSeparator, theme.ToneMuted) + statusText + revText + belowText

	second := " " + p.Tint(runAttribution(r), theme.ToneText)
	if desc := runDescription(r); desc != "" {
		second += p.Tint(headerSeparator+desc, theme.ToneMuted)
	}
	second += p.Tint(headerSeparator+r.UpdatedAt.Local().Format(workflowTimeLayout), theme.ToneMuted)
	if r.SessionId != nil && *r.SessionId != "" && ansi.StringWidth(second+sessionHint) <= width {
		second += p.Tint(sessionHint, theme.ToneAccent)
	}
	rows := []string{theme.Fit(title, width)}
	if headerRows >= RunHeaderRows {
		rows = append(rows, theme.Fit(second, width))
	}
	return rows
}

// RunOwner returns the concise owner label shown for a workflow run in summaries.
func RunOwner(r *operator.WorkflowRun) string {
	const standaloneOwner = "standalone"
	if r.Agent != nil {
		if agent := history.SingleLine(*r.Agent); agent != "" {
			return agent
		}
	}
	if r.SessionId != nil {
		if session := history.SingleLine(*r.SessionId); session != "" {
			return session
		}
	}
	if r.OrchestratorId != nil {
		if orch := history.SingleLine(*r.OrchestratorId); orch != "" {
			return orch
		}
	}
	return standaloneOwner
}

// runDescription returns a single-line task description for a workflow run.
func runDescription(r *operator.WorkflowRun) string {
	if r.Description == nil {
		return ""
	}
	return history.SingleLine(*r.Description)
}

// runAttribution formats the initiator/agent/session or standalone attribution line for a run.
func runAttribution(r *operator.WorkflowRun) string {
	const (
		delegatedFormat  = "%s → %s · %s"
		agentOnlyFormat  = "%s → %s"
		standaloneFormat = "%s · standalone"
	)
	initiator := history.SingleLine(r.Initiator)
	if r.Agent != nil && *r.Agent != "" {
		agent := history.SingleLine(*r.Agent)
		if r.SessionId != nil && *r.SessionId != "" {
			return fmt.Sprintf(delegatedFormat, initiator, agent, history.SingleLine(*r.SessionId))
		}
		return fmt.Sprintf(agentOnlyFormat, initiator, agent)
	}
	if r.SessionId != nil && *r.SessionId != "" {
		return initiator + headerSeparator + history.SingleLine(*r.SessionId)
	}
	if r.OrchestratorId != nil && *r.OrchestratorId != "" {
		return fmt.Sprintf(standaloneFormat, history.SingleLine(*r.OrchestratorId))
	}
	return fmt.Sprintf(standaloneFormat, initiator)
}

// runStatusIndicator maps a workflow run status to its display glyph and tone.
func runStatusIndicator(status operator.WorkflowRunStatus) (icon string, color theme.Tone) {
	switch status {
	case operator.WorkflowRunStatusActive:
		return "●", theme.ToneActivity
	case operator.WorkflowRunStatusExited:
		return "✓", theme.ToneSuccess
	case operator.WorkflowRunStatusReplaced:
		return "↻", theme.ToneMuted
	case operator.WorkflowRunStatusFailed:
		return "×", theme.ToneFailure
	default:
		return "•", theme.ToneMuted
	}
}

func runExpandedMeta(r *operator.WorkflowRun) []string {
	const (
		runLabel          = "Run: "
		orchestratorLabel = "Orchestrator: "
		descriptionLabel  = "Description: "
		sessionLabel      = "Session: "
		successorLabel    = "Successor: "
		dirLabel          = "Directory: "
		physicalLabel     = "Physical: "
		gitLabel          = "Git: "
		createdLabel      = "Created: "
		updatedLabel      = "Updated: "
		timeLayout        = time.RFC3339
	)
	meta := []string{runLabel + history.SingleLine(r.RunId)}
	if r.OrchestratorId != nil && *r.OrchestratorId != "" {
		meta = append(meta, orchestratorLabel+history.SingleLine(*r.OrchestratorId))
	}
	if desc := runDescription(r); desc != "" {
		meta = append(meta, descriptionLabel+desc)
	}
	if r.SessionId != nil && *r.SessionId != "" {
		meta = append(meta, sessionLabel+history.SingleLine(*r.SessionId))
	}
	if r.SuccessorId != nil && *r.SuccessorId != "" {
		meta = append(meta, successorLabel+history.SingleLine(*r.SuccessorId))
	}
	meta = append(meta, dirLabel+history.SingleLine(r.Cwd))
	if r.PhysicalCwd != r.Cwd {
		meta = append(meta, physicalLabel+history.SingleLine(r.PhysicalCwd))
	}
	if r.GitCommonDir != nil && *r.GitCommonDir != "" {
		meta = append(meta, gitLabel+history.SingleLine(*r.GitCommonDir))
	}
	return append(
		meta,
		createdLabel+r.CreatedAt.UTC().Format(timeLayout),
		updatedLabel+r.UpdatedAt.UTC().Format(timeLayout),
	)
}
