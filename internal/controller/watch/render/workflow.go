package render

import (
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// Formatting tokens shared across workflow lifecycle and run chronology cards.
const (
	workflowIcon         = "◆  "
	workflowTimeLayout   = "15:04:05"
	workflowStageSep     = " · "
	workflowReplaceArrow = " → "
)

// workflowCall renders a workflow read without exposing internal run identity or revision.
func workflowCall(p *theme.Theme, call *viewdata.WorkflowCall, width int, expand bool) []string {
	const (
		pending        = "pending"
		failed         = "failed"
		runCount       = "%d matching runs"
		singleRun      = "1 matching run"
		workflowCount  = "%d available workflows"
		singleWorkflow = "1 available workflow"
	)
	label := workflowIcon + theme.SingleLine(call.Op)
	tone := theme.ToneAccent
	switch call.State {
	case pending:
		label += workflowStageSep + pending
	case failed:
		label += workflowStageSep + failed
		tone = theme.ToneFailure
	default:
		switch {
		case len(call.Runs) == 1:
			label += workflowStageSep + singleRun
		case call.Runs != nil:
			label += workflowStageSep + fmt.Sprintf(runCount, len(call.Runs))
		case len(call.Workflows) == 1:
			label += workflowStageSep + singleWorkflow
		case call.Workflows != nil:
			label += workflowStageSep + fmt.Sprintf(workflowCount, len(call.Workflows))
		case call.WorkflowID != "":
			label += workflowStageSep + theme.SingleLine(call.WorkflowID)
		}
	}
	rows := []string{" " + theme.Bold(p.Tint(label, tone))}
	if expand {
		rows = append(rows, workflowCallDetails(p, call, width, tone)...)
	}
	for i, line := range rows {
		rows[i] = p.Fill(line, width, theme.ToneToolBackground)
	}
	return rows
}

// workflowCallDetails lists only actionable stage, directory, result and diagnostic information.
func workflowCallDetails(p *theme.Theme, call *viewdata.WorkflowCall, width int, tone theme.Tone) []string {
	const stagePrefix, directoryPrefix, reasonPrefix = "Stage: ", "Directory: ", "Reason: "
	rows := p.DetailRows(theme.Clean(call.ErrorText), width, tone)
	if call.StageID != "" {
		stage := theme.SingleLine(call.StageID)
		if call.StageSummary != "" {
			stage += workflowStageSep + theme.SingleLine(call.StageSummary)
		}
		rows = append(rows, p.DetailRows(stagePrefix+stage, width, theme.ToneText)...)
	}
	if call.RunStatus != "" {
		rows = append(rows, p.DetailRows(theme.SingleLine(call.RunStatus), width, theme.ToneMuted)...)
	}
	if call.Reason != "" {
		rows = append(rows, p.DetailRows(reasonPrefix+theme.Clean(call.Reason), width, theme.ToneText)...)
	}
	if call.CWD != "" {
		rows = append(rows, p.DetailRows(directoryPrefix+theme.SingleLine(call.CWD), width, theme.ToneMuted)...)
	}
	rows = append(rows, workflowReadItems(p, call.Runs, width)...)
	rows = append(rows, workflowReadItems(p, call.Workflows, width)...)
	if call.RawResult != "" {
		rows = append(rows, p.DetailRows(theme.Clean(call.RawResult), width, theme.ToneText)...)
	}
	return rows
}

// workflowReadItems presents candidates and definitions using their user-facing labels.
func workflowReadItems(p *theme.Theme, items []viewdata.WorkflowReadItem, width int) []string {
	rows := make([]string, 0, len(items))
	for _, item := range items {
		var line strings.Builder
		line.WriteString(theme.SingleLine(item.WorkflowID))
		for _, detail := range []string{item.StageID, item.Description, item.CWD} {
			if detail != "" {
				line.WriteString(workflowStageSep)
				line.WriteString(theme.SingleLine(detail))
			}
		}
		rows = append(rows, p.DetailRows(line.String(), width, theme.ToneText)...)
	}
	return rows
}

// workflowEventTone maps a workflow lifecycle kind to a palette tone.
func workflowEventTone(kind viewdata.WorkflowEventKind) theme.Tone {
	switch kind {
	case viewdata.WorkflowExit:
		return theme.ToneSuccess
	case viewdata.WorkflowInitial, viewdata.WorkflowActivate, viewdata.WorkflowTransition, viewdata.WorkflowReplace:
		return theme.ToneAccent
	default:
		return theme.ToneAccent
	}
}

// formatStageRef formats a stage ID with its description or goal when available.
func formatStageRef(stage mo.Option[viewdata.WorkflowStage]) string {
	st, ok := stage.Get()
	if !ok {
		return ""
	}
	id := theme.SingleLine(st.ID)
	summary := theme.SingleLine(st.Summary)
	if summary == "" {
		return id
	}
	return id + workflowStageSep + summary
}

// workflowEventHeading builds the card title for one workflow lifecycle event.
func workflowEventHeading(ev *viewdata.WorkflowEvent, withMeta bool) string {
	const (
		initialLabel    = "initial_workflow"
		activateLabel   = "workflow_activate"
		transitionLabel = "workflow_transition"
		replaceLabel    = "workflow_replace"
		exitLabel       = "workflow_exit"
		metaFormat      = " · r%d · %s"
	)
	wfID := theme.SingleLine(ev.WorkflowID)
	var label string
	switch ev.Kind {
	case viewdata.WorkflowInitial:
		label = initialLabel + workflowStageSep + wfID
	case viewdata.WorkflowActivate:
		label = activateLabel + workflowStageSep + wfID
	case viewdata.WorkflowTransition:
		label = transitionLabel + workflowStageSep + wfID
	case viewdata.WorkflowReplace:
		label = replaceLabel + workflowStageSep + wfID
		if succ := ev.SuccessorWorkflowID.OrEmpty(); succ != "" {
			label += workflowReplaceArrow + theme.SingleLine(succ)
		}
	case viewdata.WorkflowExit:
		label = exitLabel + workflowStageSep + wfID
	default:
		label = theme.SingleLine(string(ev.Kind)) + workflowStageSep + wfID
	}
	if withMeta {
		label += fmt.Sprintf(metaFormat, ev.Revision, ev.CreatedAt.Local().Format(workflowTimeLayout))
	}
	return workflowIcon + label
}

// workflowEvent renders one workflow lifecycle card for either the session journal or the runs chronology.
func workflowEvent(
	p *theme.Theme,
	ev *viewdata.WorkflowEvent,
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

// renderWorkflowStageLines formats the stage transition lines specific to ev.Kind.
func renderWorkflowStageLines(p *theme.Theme, ev *viewdata.WorkflowEvent, width int, showRationale bool) []string {
	const (
		stagePrefix  = "Stage: "
		fromPrefix   = "From: "
		toPrefix     = "To: "
		reasonPrefix = "Reason: "
	)
	var rows []string
	switch ev.Kind {
	case viewdata.WorkflowInitial, viewdata.WorkflowActivate:
		if text := formatStageRef(ev.To); text != "" {
			rows = append(rows, p.DetailRows(stagePrefix+text, width, theme.ToneText)...)
		}
	case viewdata.WorkflowTransition:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.DetailRows(fromPrefix+text, width, theme.ToneMuted)...)
		}
		if text := formatStageRef(ev.To); text != "" {
			rows = append(rows, p.DetailRows(toPrefix+text, width, theme.ToneText)...)
		}
	case viewdata.WorkflowReplace:
		rows = append(rows, renderReplaceLines(p, ev, width)...)
	case viewdata.WorkflowExit:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.DetailRows(stagePrefix+text, width, theme.ToneText)...)
		}
		if reason := ev.Reason.OrEmpty(); !showRationale && strings.TrimSpace(reason) != "" {
			rows = append(rows, p.DetailRows(reasonPrefix+theme.SingleLine(reason), width, theme.ToneMuted)...)
		}
	}
	return rows
}

// renderReplaceLines formats the source and successor workflow/stage pairs for a replace event.
func renderReplaceLines(p *theme.Theme, ev *viewdata.WorkflowEvent, width int) []string {
	const (
		fromPrefix = "From: "
		toPrefix   = "To: "
	)
	fromText := theme.SingleLine(ev.WorkflowID)
	if stage := formatStageRef(ev.From); stage != "" {
		fromText += " / " + stage
	}
	rows := p.DetailRows(fromPrefix+fromText, width, theme.ToneMuted)
	toText := theme.SingleLine(ev.SuccessorWorkflowID.OrEmpty())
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

// renderWorkflowExtraLines formats optional rationale, run metadata, and successor ID lines.
func renderWorkflowExtraLines(
	p *theme.Theme,
	ev *viewdata.WorkflowEvent,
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
		if ground := ev.Ground.OrEmpty(); strings.TrimSpace(ground) != "" {
			rows = append(rows, p.DetailRows(groundPrefix+theme.SingleLine(ground), width, theme.ToneMuted)...)
		}
		if basis := ev.Basis.OrEmpty(); strings.TrimSpace(basis) != "" {
			rows = append(rows, p.DetailRows(basisPrefix+theme.Clean(basis), width, theme.ToneText)...)
		}
		if reason := ev.Reason.OrEmpty(); strings.TrimSpace(reason) != "" {
			rows = append(rows, p.DetailRows(reasonPrefix+theme.Clean(reason), width, theme.ToneText)...)
		}
	}
	if expand {
		rows = append(
			rows,
			p.DetailRows(
				fmt.Sprintf(runMetaFormat, theme.SingleLine(ev.RunID), ev.Revision),
				width,
				theme.ToneMuted,
			)...,
		)
		if succ := ev.SuccessorID.OrEmpty(); strings.TrimSpace(succ) != "" {
			rows = append(
				rows,
				p.DetailRows(successorPrefix+theme.SingleLine(succ), width, theme.ToneMuted)...,
			)
		}
	}
	return rows
}
