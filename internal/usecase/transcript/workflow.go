package transcript

import (
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

const (
	// workflowOpActivate identifies the workflow_activate MCP tool.
	workflowOpActivate = "workflow_activate"
	// workflowOpTransition identifies the workflow_transition MCP tool.
	workflowOpTransition = "workflow_transition"
	// workflowOpExit identifies the workflow_exit MCP tool.
	workflowOpExit = "workflow_exit"

	// Backend title prefixes stripped when canonicalizing recorded MCP tool names.
	workflowMCPTitlePrefix  = "MCP Tool "
	workflowRunTitlePrefix  = "Run "
	workflowExecuteToolName = "execute"
)

// workflowEventOp maps a server workflow event kind to the MCP tool that triggered it, if any.
func workflowEventOp(kind workflow.EventKind) string {
	switch kind {
	case workflow.EventActivate, workflow.EventReplace:
		return workflowOpActivate
	case workflow.EventTransition:
		return workflowOpTransition
	case workflow.EventExit:
		return workflowOpExit
	case workflow.EventInitialWorkflow:
		return ""
	default:
		return ""
	}
}

// workflowToolOp identifies mutating subfleet workflow MCP tool calls across backends and MCP modes.
func workflowToolOp(tool, subject string) string {
	return matchMCPToolOp(tool, subject, []string{workflowOpActivate, workflowOpTransition, workflowOpExit})
}

// canonicalMCPToolName strips backend execution prefixes from a recorded MCP tool name.
func canonicalMCPToolName(tool, subject string) string {
	candidate := strings.TrimSpace(strings.TrimPrefix(collapseWhitespace(tool), workflowRunTitlePrefix))
	if candidate == workflowExecuteToolName {
		trimmed := strings.TrimSpace(collapseWhitespace(subject))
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

// matchesToolOp reports whether name equals op or ends with a separator followed by op.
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

// workflowEvent appends a structured workflow lifecycle entry and hides any matching raw MCP workflow tool call.
func (p *Projector) workflowEvent(ev *execution.HistoryEvent, wf *workflow.Event) ApplyResult {
	if wf == nil {
		return ApplyResult{}
	}
	prompt := ev.PromptNumber
	op := workflowEventOp(wf.Kind)
	var patches []Patch
	matched := false
	if op != "" {
		for i := len(p.entries) - 1; i >= 0; i-- {
			candidate := &p.entries[i]
			meta := &p.meta[i]
			if meta.prompt != prompt {
				continue
			}
			if candidate.Kind == Tool && meta.workflowOp == op &&
				candidate.Status != StatusFailure && !meta.matched {
				candidate.Hidden = true
				meta.matched = true
				matched = true
				p.markMutated()
				patches = append(patches, Patch{
					Op:    PatchUpdate,
					Entry: *candidate,
				})
				break
			}
		}
	}
	patches = append(patches, p.appendEntry(Entry{
		Index:      0,
		Kind:       Workflow,
		Hidden:     false,
		TurnNumber: prompt,
		CreatedAt:  ev.CreatedAt,
		Settlement: "",
		EventKind:  ev.Kind,
		Outcome:    "",
		ToolName:   "",
		ToolState:  "",
		Text:       "",
		Detail:     "",
		Result:     "",
		ToolArgs:   nil,
		Workflow:   mo.Some(*wf),
		Subagent:   mo.None[SubagentCall](),
		Status:     workflowEntryStatus(wf.Kind),
	}, entryMeta{
		prompt:     prompt,
		workflowOp: op,
		matched:    matched,
	}))
	return ApplyResult{
		Patches:      patches,
		RolesChanged: false,
	}
}

// suppressMatchingTool hides a completed workflow MCP tool call when an unmatched workflow card already exists.
func (p *Projector) suppressMatchingTool(index int) {
	call := &p.entries[index]
	callMeta := &p.meta[index]
	if callMeta.workflowOp == "" || call.Hidden || callMeta.matched {
		return
	}
	for i := len(p.entries) - 1; i >= 0; i-- {
		candidate := &p.entries[i]
		meta := &p.meta[i]
		if meta.prompt != callMeta.prompt {
			continue
		}
		if candidate.Kind == Workflow && meta.workflowOp == callMeta.workflowOp && !meta.matched {
			call.Hidden = true
			callMeta.matched = true
			meta.matched = true
			p.markMutated()
			return
		}
	}
}

// workflowEntryStatus maps workflow exits to StatusSuccess and all other transitions to StatusInfo.
func workflowEntryStatus(kind workflow.EventKind) EntryStatus {
	if kind == workflow.EventExit {
		return StatusSuccess
	}
	return StatusInfo
}
