package watch

import (
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	workflowIcon            = "◆  "
	workflowTimeLayout      = "15:04:05"
	workflowStageSep        = " · "
	workflowReplaceArrow    = " → "
	workflowOpList          = "workflow_list"
	workflowOpActivate      = "workflow_activate"
	workflowOpFind          = "workflow_find"
	workflowOpInspect       = "workflow_inspect"
	workflowOpTransition    = "workflow_transition"
	workflowOpExit          = "workflow_exit"
	workflowMCPTitlePrefix  = "MCP Tool "
	workflowRunTitlePrefix  = "Run "
	workflowExecuteToolName = "execute"
)

// workflowEventTone maps a workflow lifecycle kind to a palette tone.
func workflowEventTone(kind operator.WorkflowEventKind) tone {
	switch kind {
	case operator.Exit:
		return success
	case operator.InitialWorkflow, operator.Activate, operator.Transition, operator.Replace:
		return accent
	default:
		return accent
	}
}

// workflowEventOp maps a server workflow event kind to the MCP tool that triggered it, if any.
func workflowEventOp(kind operator.WorkflowEventKind) string {
	switch kind {
	case operator.Activate, operator.Replace:
		return workflowOpActivate
	case operator.Transition:
		return workflowOpTransition
	case operator.Exit:
		return workflowOpExit
	case operator.InitialWorkflow:
		return ""
	default:
		return ""
	}
}

// workflowToolOp identifies mutating subfleet workflow MCP tool calls across backends and MCP modes.
func workflowToolOp(tool, subject string) string {
	return matchMCPToolOp(tool, subject, []string{workflowOpActivate, workflowOpTransition, workflowOpExit})
}

// isWorkflowMCPTool reports whether a tool call targets any Subfleet workflow_* MCP tool.
func isWorkflowMCPTool(tool, subject string, args map[string]any) bool {
	ops := []string{
		workflowOpList,
		workflowOpActivate,
		workflowOpFind,
		workflowOpInspect,
		workflowOpTransition,
		workflowOpExit,
	}
	if matchMCPToolOp(tool, subject, ops) != "" {
		return true
	}
	if name := stringArg(args, subagentArgToolName); name != "" {
		return matchMCPToolOp(name, "", ops) != ""
	}
	return false
}

// canonicalMCPToolName strips backend execution prefixes from a recorded MCP tool name.
func canonicalMCPToolName(tool, subject string) string {
	candidate := strings.TrimSpace(strings.TrimPrefix(singleLine(tool), workflowRunTitlePrefix))
	if candidate == workflowExecuteToolName {
		trimmed := strings.TrimSpace(singleLine(subject))
		if after, ok := strings.CutPrefix(trimmed, workflowMCPTitlePrefix); ok {
			candidate = strings.TrimSpace(after)
		}
	}
	return candidate
}

// matchMCPToolOp resolves a canonical Subfleet MCP tool name across backend naming conventions and MCP modes.
func matchMCPToolOp(tool, subject string, ops []string) string {
	candidate := canonicalMCPToolName(tool, subject)
	for _, op := range ops {
		if matchesToolOp(candidate, op) {
			return op
		}
	}
	return ""
}

func matchesToolOp(name, op string) bool {
	if name == op {
		return true
	}
	if !strings.HasSuffix(name, op) || len(name) <= len(op) {
		return false
	}
	sep := name[len(name)-len(op)-1]
	return sep == '_' || sep == ':' || sep == '/' || sep == '.'
}

// formatStageRef formats a stage ID with its description or goal when available.
func formatStageRef(stage *operator.WorkflowStage) string {
	if stage == nil {
		return ""
	}
	id := singleLine(stage.Id)
	summary := singleLine(stage.Summary)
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
	wfID := singleLine(ev.WorkflowId)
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
			label += workflowReplaceArrow + singleLine(*ev.SuccessorWorkflowId)
		}
	case operator.Exit:
		label = exitLabel + workflowStageSep + wfID
	default:
		label = singleLine(string(ev.Kind)) + workflowStageSep + wfID
	}
	if withMeta {
		label += fmt.Sprintf(metaFormat, ev.Revision, ev.CreatedAt.Local().Format(workflowTimeLayout))
	}
	return workflowIcon + label
}

// renderWorkflowEvent renders one workflow lifecycle card for either the session journal or the runs chronology.
func (p *Theme) renderWorkflowEvent(
	ev *operator.WorkflowEvent,
	width int,
	expand, showRationale, withMeta bool,
) []string {
	if ev == nil {
		return nil
	}
	color := workflowEventTone(ev.Kind)
	stageLines := p.renderWorkflowStageLines(ev, width, expand || showRationale)
	extraLines := p.renderWorkflowExtraLines(ev, width, expand, showRationale)
	rows := make([]string, 0, 1+len(stageLines)+len(extraLines))
	rows = append(rows, " "+bold(p.tint(workflowEventHeading(ev, withMeta), color)))
	rows = append(rows, stageLines...)
	rows = append(rows, extraLines...)
	for i, line := range rows {
		rows[i] = p.fill(line, width, toolBackground)
	}
	return rows
}

func (p *Theme) renderWorkflowStageLines(ev *operator.WorkflowEvent, width int, showRationale bool) []string {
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
			rows = append(rows, p.detailRows(stagePrefix+text, width, textTone)...)
		}
	case operator.Transition:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.detailRows(fromPrefix+text, width, muted)...)
		}
		if text := formatStageRef(ev.To); text != "" {
			rows = append(rows, p.detailRows(toPrefix+text, width, textTone)...)
		}
	case operator.Replace:
		rows = append(rows, p.renderReplaceLines(ev, width)...)
	case operator.Exit:
		if text := formatStageRef(ev.From); text != "" {
			rows = append(rows, p.detailRows(stagePrefix+text, width, textTone)...)
		}
		if !showRationale && ev.Reason != nil && strings.TrimSpace(*ev.Reason) != "" {
			rows = append(rows, p.detailRows(reasonPrefix+singleLine(*ev.Reason), width, muted)...)
		}
	}
	return rows
}

func (p *Theme) renderReplaceLines(ev *operator.WorkflowEvent, width int) []string {
	const (
		fromPrefix = "From: "
		toPrefix   = "To: "
	)
	fromText := singleLine(ev.WorkflowId)
	if stage := formatStageRef(ev.From); stage != "" {
		fromText += " / " + stage
	}
	rows := p.detailRows(fromPrefix+fromText, width, muted)
	toText := ""
	if ev.SuccessorWorkflowId != nil {
		toText = singleLine(*ev.SuccessorWorkflowId)
	}
	if stage := formatStageRef(ev.SuccessorStage); stage != "" {
		if toText != "" {
			toText += " / "
		}
		toText += stage
	}
	if toText != "" {
		rows = append(rows, p.detailRows(toPrefix+toText, width, textTone)...)
	}
	return rows
}

func (p *Theme) renderWorkflowExtraLines(ev *operator.WorkflowEvent, width int, expand, showRationale bool) []string {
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
			rows = append(rows, p.detailRows(groundPrefix+singleLine(*ev.Ground), width, muted)...)
		}
		if ev.Basis != nil && strings.TrimSpace(*ev.Basis) != "" {
			rows = append(rows, p.detailRows(basisPrefix+clean(*ev.Basis), width, textTone)...)
		}
		if ev.Reason != nil && strings.TrimSpace(*ev.Reason) != "" {
			rows = append(rows, p.detailRows(reasonPrefix+clean(*ev.Reason), width, textTone)...)
		}
	}
	if expand {
		rows = append(
			rows,
			p.detailRows(fmt.Sprintf(runMetaFormat, singleLine(ev.RunId), ev.Revision), width, muted)...)
		if ev.SuccessorId != nil && strings.TrimSpace(*ev.SuccessorId) != "" {
			rows = append(rows, p.detailRows(successorPrefix+singleLine(*ev.SuccessorId), width, muted)...)
		}
	}
	return rows
}
