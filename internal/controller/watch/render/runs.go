package render

import (
	"fmt"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// RunHeaderRows reserves identity and attribution above the chronology divider.
const RunHeaderRows = 2

// ChronologyRows formats the selected run's transition events and optional expanded metadata.
func ChronologyRows(p *theme.Theme, r *viewdata.WorkflowRun, width int, expand bool) []string {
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
func RunListItem(p *theme.Theme, r *viewdata.WorkflowRun, selected, focused bool, width int) []string {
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
		p.Tint(theme.SingleLine(r.WorkflowID), identifierTone(focused)) +
		p.Tint(workflowStageSep+theme.SingleLine(r.StageID), theme.ToneText)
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
	r *viewdata.WorkflowRun,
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
	statusText := p.Tint(theme.SingleLine(string(r.Status)), statusColor)
	revText := p.Tint(fmt.Sprintf(revFormat, r.Revision), theme.ToneMuted)
	belowText := ""
	if below > 0 {
		belowText = p.Tint(fmt.Sprintf(belowFormat, below), theme.ToneMuted)
	}
	stage := theme.SingleLine(r.StageID)
	title := " " + theme.Bold(p.Tint(theme.SingleLine(r.WorkflowID), FocusTone(focused))) +
		p.Tint(headerSeparator, theme.ToneMuted) + p.Tint(stage, theme.ToneText) +
		p.Tint(headerSeparator, theme.ToneMuted) + statusText + revText + belowText

	second := " " + p.Tint(runAttribution(r), theme.ToneText)
	if desc := runDescription(r); desc != "" {
		second += p.Tint(headerSeparator+desc, theme.ToneMuted)
	}
	second += p.Tint(headerSeparator+r.UpdatedAt.Local().Format(workflowTimeLayout), theme.ToneMuted)
	if r.SessionID.OrEmpty() != "" && ansi.StringWidth(second+sessionHint) <= width {
		second += p.Tint(sessionHint, theme.ToneAccent)
	}
	rows := []string{theme.Fit(title, width)}
	if headerRows >= RunHeaderRows {
		rows = append(rows, theme.Fit(second, width))
	}
	return rows
}

// RunOwner returns the concise owner label shown for a workflow run in summaries.
func RunOwner(r *viewdata.WorkflowRun) string {
	const standaloneOwner = "standalone"
	if agent := theme.SingleLine(r.Agent.OrEmpty()); agent != "" {
		return agent
	}
	if session := theme.SingleLine(r.SessionID.OrEmpty()); session != "" {
		return session
	}
	if orch := theme.SingleLine(r.OrchestratorID.OrEmpty()); orch != "" {
		return orch
	}
	return standaloneOwner
}

// runDescription returns a single-line task description for a workflow run.
func runDescription(r *viewdata.WorkflowRun) string {
	if desc, ok := r.Description.Get(); ok {
		return theme.SingleLine(desc)
	}
	return ""
}

// runAttribution formats the initiator/agent/session or standalone attribution line for a run.
func runAttribution(r *viewdata.WorkflowRun) string {
	const (
		delegatedFormat  = "%s → %s · %s"
		agentOnlyFormat  = "%s → %s"
		standaloneFormat = "%s · standalone"
	)
	initiator := theme.SingleLine(r.Initiator)
	if rawAgent := r.Agent.OrEmpty(); rawAgent != "" {
		agent := theme.SingleLine(rawAgent)
		if rawSession := r.SessionID.OrEmpty(); rawSession != "" {
			return fmt.Sprintf(delegatedFormat, initiator, agent, theme.SingleLine(rawSession))
		}
		return fmt.Sprintf(agentOnlyFormat, initiator, agent)
	}
	if rawSession := r.SessionID.OrEmpty(); rawSession != "" {
		return initiator + headerSeparator + theme.SingleLine(rawSession)
	}
	if rawOrch := r.OrchestratorID.OrEmpty(); rawOrch != "" {
		return fmt.Sprintf(standaloneFormat, theme.SingleLine(rawOrch))
	}
	return fmt.Sprintf(standaloneFormat, initiator)
}

// runStatusIndicator maps a workflow run status to its display glyph and tone.
func runStatusIndicator(status viewdata.WorkflowRunStatus) (icon string, color theme.Tone) {
	switch status {
	case viewdata.WorkflowRunActive:
		return "●", theme.ToneActivity
	case viewdata.WorkflowRunExited:
		return "✓", theme.ToneSuccess
	case viewdata.WorkflowRunReplaced:
		return "↻", theme.ToneMuted
	case viewdata.WorkflowRunFailed:
		return "×", theme.ToneFailure
	default:
		return "•", theme.ToneMuted
	}
}

// runExpandedMeta formats technical identifiers, paths, and UTC timestamps for expanded run details.
func runExpandedMeta(r *viewdata.WorkflowRun) []string {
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
	meta := []string{runLabel + theme.SingleLine(r.RunID)}
	if rawOrch := r.OrchestratorID.OrEmpty(); rawOrch != "" {
		meta = append(meta, orchestratorLabel+theme.SingleLine(rawOrch))
	}
	if desc := runDescription(r); desc != "" {
		meta = append(meta, descriptionLabel+desc)
	}
	if rawSession := r.SessionID.OrEmpty(); rawSession != "" {
		meta = append(meta, sessionLabel+theme.SingleLine(rawSession))
	}
	if rawSuccessor := r.SuccessorID.OrEmpty(); rawSuccessor != "" {
		meta = append(meta, successorLabel+theme.SingleLine(rawSuccessor))
	}
	meta = append(meta, dirLabel+theme.SingleLine(r.CWD))
	if r.PhysicalCWD != r.CWD {
		meta = append(meta, physicalLabel+theme.SingleLine(r.PhysicalCWD))
	}
	if rawGit := r.GitCommonDir.OrEmpty(); rawGit != "" {
		meta = append(meta, gitLabel+theme.SingleLine(rawGit))
	}
	return append(
		meta,
		createdLabel+r.CreatedAt.UTC().Format(timeLayout),
		updatedLabel+r.UpdatedAt.UTC().Format(timeLayout),
	)
}
