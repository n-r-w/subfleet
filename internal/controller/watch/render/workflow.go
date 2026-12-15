package render

import (
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

const (
	workflowIcon         = "◆  "
	workflowTimeLayout   = "15:04:05"
	workflowStageSep     = " · "
	workflowReplaceArrow = " → "
)

// workflowEventTone maps a workflow lifecycle kind to a palette tone.
func workflowEventTone(kind operator.WorkflowEventKind) theme.Tone {
	switch kind {
	case operator.Exit:
		return theme.ToneSuccess
	case operator.InitialWorkflow, operator.Activate, operator.Transition, operator.Replace:
		return theme.ToneAccent
	default:
		return theme.ToneAccent
	}
}

// formatStageRef formats a stage ID with its description or goal when available.
func formatStageRef(stage *operator.WorkflowStage) string {
	if stage == nil {
		return ""
	}
	id := history.SingleLine(stage.Id)
	summary := history.SingleLine(stage.Summary)
	if summary == "" {
		return id
	}
	return id + workflowStageSep + summary
}

// workflowEventHeading builds the card title for one workflow lifecycle event.
func workflowEventHeading(ev *operator.WorkflowEvent, withMeta bool) string {
	const (
		initialLabel    = "initial_workflow"
		activateLabel   = "workflow_activate"
		transitionLabel = "workflow_transition"
		replaceLabel    = "workflow_replace"
		exitLabel       = "workflow_exit"
		metaFormat      = " · r%d · %s"
	)
	wfID := history.SingleLine(ev.WorkflowId)
	var label string
	switch ev.Kind {
	case operator.InitialWorkflow:
		label = initialLabel + workflowStageSep + wfID
	case operator.Activate:
		label = activateLabel + workflowStageSep + wfID
	case operator.Transition:
		label = transitionLabel + workflowStageSep + wfID
	case operator.Replace:
		label = replaceLabel + workflowStageSep + wfID
		if ev.SuccessorWorkflowId != nil && *ev.SuccessorWorkflowId != "" {
			label += workflowReplaceArrow + history.SingleLine(*ev.SuccessorWorkflowId)
		}
	case operator.Exit:
		label = exitLabel + workflowStageSep + wfID
	default:
		label = history.SingleLine(string(ev.Kind)) + workflowStageSep + wfID
	}
	if withMeta {
		label += fmt.Sprintf(metaFormat, ev.Revision, ev.CreatedAt.Local().Format(workflowTimeLayout))
	}
	return workflowIcon + label
}

// workflowEvent renders one workflow lifecycle card for either the session journal or the runs chronology.
func workflowEvent(
	p *theme.Theme,
	ev *operator.WorkflowEvent,
	width int,
	expand, showRationale, withMeta bool,
) []string {
	if ev == nil {
		return nil
	}
	color := workflowEventTone(ev.Kind)
	stageLines := renderWorkflowStageLines(p, ev, width, expand || showRationale)
	extraLines := renderWorkflowExtraLines(p, ev, width, expand, showRationale)
	rows := make([]string, 0, 1+len(stageLines)+len(extraLines))
	rows = append(rows, " "+theme.Bold(p.Tint(workflowEventHeading(ev, withMeta), color)))
	rows = append(rows, stageLines...)
	rows = append(rows, extraLines...)
	for i, line := range rows {
		rows[i] = p.Fill(line, width, theme.ToneToolBackground)
	}
	return rows
}

func renderWorkflowStageLines(p *theme.Theme, ev *operator.WorkflowEvent, width int, showRationale bool) []string {
	const (
		stagePrefix  = "Stage: "
		fromPrefix   = "From: "
		toPrefix     = "To: "
		reasonPrefix = "Reason: "
	)
	var rows []string
	switch ev.Kind {
	case operator.InitialWorkflow, operator.Activate:
		if text := formatStageRef(ev.To); text != "" {
			rows = append(rows, p.DetailRows(stagePrefix+text, width, theme.ToneText)...)
		}
	case operator.Transition:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.DetailRows(fromPrefix+text, width, theme.ToneMuted)...)
		}
		if text := formatStageRef(ev.To); text != "" {
			rows = append(rows, p.DetailRows(toPrefix+text, width, theme.ToneText)...)
		}
	case operator.Replace:
		rows = append(rows, renderReplaceLines(p, ev, width)...)
	case operator.Exit:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.DetailRows(stagePrefix+text, width, theme.ToneText)...)
		}
		if !showRationale && ev.Reason != nil && strings.TrimSpace(*ev.Reason) != "" {
			rows = append(rows, p.DetailRows(reasonPrefix+history.SingleLine(*ev.Reason), width, theme.ToneMuted)...)
		}
	}
	return rows
}

func renderReplaceLines(p *theme.Theme, ev *operator.WorkflowEvent, width int) []string {
	const (
		fromPrefix = "From: "
		toPrefix   = "To: "
	)
	fromText := history.SingleLine(ev.WorkflowId)
	if stage := formatStageRef(ev.From); stage != "" {
		fromText += " / " + stage
	}
	rows := p.DetailRows(fromPrefix+fromText, width, theme.ToneMuted)
	toText := ""
	if ev.SuccessorWorkflowId != nil {
		toText = history.SingleLine(*ev.SuccessorWorkflowId)
	}
	if stage := formatStageRef(ev.SuccessorStage); stage != "" {
		if toText != "" {
			toText += " / "
		}
		toText += stage
	}
	if toText != "" {
		rows = append(rows, p.DetailRows(toPrefix+toText, width, theme.ToneText)...)
	}
	return rows
}

func renderWorkflowExtraLines(
	p *theme.Theme,
	ev *operator.WorkflowEvent,
	width int,
	expand, showRationale bool,
) []string {
	const (
		groundPrefix    = "Ground: "
		basisPrefix     = "Basis: "
		reasonPrefix    = "Reason: "
		runMetaFormat   = "Run: %s · r%d"
		successorPrefix = "Successor: "
	)
	var rows []string
	if expand || showRationale {
		if ev.Ground != nil && strings.TrimSpace(*ev.Ground) != "" {
			rows = append(rows, p.DetailRows(groundPrefix+history.SingleLine(*ev.Ground), width, theme.ToneMuted)...)
		}
		if ev.Basis != nil && strings.TrimSpace(*ev.Basis) != "" {
			rows = append(rows, p.DetailRows(basisPrefix+history.Clean(*ev.Basis), width, theme.ToneText)...)
		}
		if ev.Reason != nil && strings.TrimSpace(*ev.Reason) != "" {
			rows = append(rows, p.DetailRows(reasonPrefix+history.Clean(*ev.Reason), width, theme.ToneText)...)
		}
	}
	if expand {
		rows = append(
			rows,
			p.DetailRows(
				fmt.Sprintf(runMetaFormat, history.SingleLine(ev.RunId), ev.Revision),
				width,
				theme.ToneMuted,
			)...,
		)
		if ev.SuccessorId != nil && strings.TrimSpace(*ev.SuccessorId) != "" {
			rows = append(
				rows,
				p.DetailRows(successorPrefix+history.SingleLine(*ev.SuccessorId), width, theme.ToneMuted)...,
			)
		}
	}
	return rows
}
