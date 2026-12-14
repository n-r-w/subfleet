package client

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	sessionStartHeader      = "Subfleet session initialized."
	restoreHeader           = "Subfleet state restored after context compaction."
	tokenLineFormat         = "orchestrator_token: %s"
	workflowsSectionHeader  = "Available workflows:"
	subagentsSectionHeader  = "Available subagents:"
	activeWorkflowHeader    = "Active workflow run (workflow_inspect):"
	restoredSubagentsHeader = "Subagents:"
	catalogItemFormat       = "- %s: %s"
	subagentStatusFormat    = "- %s (%s): %s"
	mainStartGuidance       = "Do not call init, subagent_list, or workflow_list again. " +
		"Pass orchestrator_token to workflow_* and subagent_* tools. " +
		"Close any active workflow with workflow_exit when finished."
	delegatedSubagentGuidance = "Do not call init or subagent_list again. " +
		"Pass orchestrator_token to subagent_* tools (omit it for delegated workflow_* tools)."
	delegatedWorkflowGuidance = "Do not call workflow_list again. Omit orchestrator_token for delegated workflow_* tools."
)

// FormatSessionStart builds a compact system message for SessionStart hooks.
func FormatSessionStart(isDelegated bool, resp operator.HookSessionStartResponse) string {
	token := derefString(resp.OrchestratorToken)
	subagents := derefSlice(resp.Subagents)
	workflows := derefSlice(resp.Workflows)
	if token == "" && len(subagents) == 0 && len(workflows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(sessionStartHeader)
	if token != "" {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenLineFormat, token)
	}
	if len(workflows) > 0 {
		b.WriteString("\n\n")
		b.WriteString(workflowsSectionHeader)
		for _, wf := range workflows {
			b.WriteByte('\n')
			fmt.Fprintf(&b, catalogItemFormat, wf.Id, wf.Description)
		}
	}
	if len(subagents) > 0 {
		b.WriteString("\n\n")
		b.WriteString(subagentsSectionHeader)
		for _, a := range subagents {
			b.WriteByte('\n')
			fmt.Fprintf(&b, catalogItemFormat, a.Name, a.Description)
		}
	}
	b.WriteString("\n\n")
	switch {
	case !isDelegated:
		b.WriteString(mainStartGuidance)
	case token != "":
		b.WriteString(delegatedSubagentGuidance)
	default:
		b.WriteString(delegatedWorkflowGuidance)
	}
	return b.String()
}

// FormatRestore builds a structured system message to restore Subfleet state after compaction.
func FormatRestore(resp operator.HookRestoreResponse) string {
	token := derefString(resp.OrchestratorToken)
	subagents := derefSlice(resp.Subagents)
	if token == "" && resp.WorkflowRun == nil && len(subagents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(restoreHeader)
	if token != "" {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenLineFormat, token)
	}
	if resp.WorkflowRun != nil {
		if encoded, err := json.Marshal(resp.WorkflowRun); err == nil {
			b.WriteString("\n\n")
			b.WriteString(activeWorkflowHeader)
			b.WriteByte('\n')
			b.Write(encoded)
		}
	}
	if len(subagents) > 0 {
		b.WriteString("\n\n")
		b.WriteString(restoredSubagentsHeader)
		for _, sub := range subagents {
			b.WriteByte('\n')
			fmt.Fprintf(&b, subagentStatusFormat, sub.SessionId, sub.Agent, sub.Status)
		}
	}
	return b.String()
}

// derefString returns the pointed string or empty string when nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// derefSlice returns the pointed slice or nil when absent.
func derefSlice[T any](s *[]T) []T {
	if s == nil {
		return nil
	}
	return *s
}
