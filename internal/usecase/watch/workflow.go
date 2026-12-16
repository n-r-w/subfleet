package watch

import (
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

const (
	// workflowOpList identifies the workflow_list MCP tool.
	workflowOpList = "workflow_list"
	// workflowOpActivate identifies the workflow_activate MCP tool.
	workflowOpActivate = "workflow_activate"
	// workflowOpFind identifies the workflow_find MCP tool.
	workflowOpFind = "workflow_find"
	// workflowOpInspect identifies the workflow_inspect MCP tool.
	workflowOpInspect = "workflow_inspect"
	// workflowOpTransition identifies the workflow_transition MCP tool.
	workflowOpTransition = "workflow_transition"
	// workflowOpExit identifies the workflow_exit MCP tool.
	workflowOpExit = "workflow_exit"

	workflowMCPTitlePrefix  = "MCP Tool "
	workflowRunTitlePrefix  = "Run "
	workflowExecuteToolName = "execute"
)

// workflowEventOp maps a server workflow event kind to the MCP tool that triggered it, if any.
func workflowEventOp(kind WorkflowEventKind) string {
	switch kind {
	case WorkflowActivate, WorkflowReplace:
		return workflowOpActivate
	case WorkflowTransition:
		return workflowOpTransition
	case WorkflowExit:
		return workflowOpExit
	case WorkflowInitial:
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
func (h *history) workflowEvent(prompt int64, ev *WorkflowEvent) {
	if ev == nil {
		return
	}
	op := workflowEventOp(ev.Kind)
	mapped := mapWorkflowEvent(ev)
	matched := false
	if op != "" {
		for i := len(h.entries) - 1; i >= 0; i-- {
			candidate := &h.entries[i]
			meta := &h.meta[i]
			if meta.prompt != prompt {
				continue
			}
			if candidate.Kind == viewdata.ToolEntry && meta.workflowOp == op &&
				candidate.Status != viewdata.StatusFailure && !meta.matched {
				candidate.Hidden = true
				meta.matched = true
				matched = true
				h.markMutated()
				break
			}
		}
	}
	h.appendEntry(viewdata.Entry{
		Kind:       viewdata.WorkflowEntry,
		Title:      "",
		Settlement: "",
		Detail:     "",
		Result:     "",
		Args:       nil,
		Workflow:   mo.Some(mapped),
		Subagent:   mo.None[viewdata.SubagentCall](),
		Hidden:     false,
		Status:     workflowEntryStatus(ev.Kind),
	}, entryMeta{
		prompt:     prompt,
		workflowOp: op,
		hideToken:  false,
		matched:    matched,
	})
}

// suppressMatchingTool hides a completed workflow MCP tool call when an unmatched workflow card already exists.
func (h *history) suppressMatchingTool(index int) {
	call := &h.entries[index]
	callMeta := &h.meta[index]
	if callMeta.workflowOp == "" || call.Hidden || callMeta.matched {
		return
	}
	for i := len(h.entries) - 1; i >= 0; i-- {
		candidate := &h.entries[i]
		meta := &h.meta[i]
		if meta.prompt != callMeta.prompt {
			continue
		}
		if candidate.Kind == viewdata.WorkflowEntry && meta.workflowOp == callMeta.workflowOp && !meta.matched {
			call.Hidden = true
			callMeta.matched = true
			meta.matched = true
			h.markMutated()
			return
		}
	}
}

func workflowEntryStatus(kind WorkflowEventKind) viewdata.EntryStatus {
	if kind == WorkflowExit {
		return viewdata.StatusSuccess
	}
	return viewdata.StatusInfo
}
