package client

import (
	"fmt"
	"html"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	subfleetOpenTag              = "<subfleet>"
	subfleetCloseTag             = "</subfleet>"
	subfleetRestoredOpenTag      = `<subfleet_restored reason="compaction">`
	subfleetRestoredCloseTag     = "</subfleet_restored>"
	tokenTagFormat               = "<orchestrator_token>%s</orchestrator_token>"
	workflowsOpenTag             = "<workflows>"
	workflowsCloseTag            = "</workflows>"
	workflowItemFormat           = `<workflow id="%s" description="%s" />`
	subagentsOpenTag             = "<subagents>"
	subagentsCloseTag            = "</subagents>"
	subagentCatalogItemFormat    = `<subagent name="%s" description="%s" />`
	rulesOpenTag                 = "<rules>"
	rulesCloseTag                = "</rules>"
	activeWorkflowOpenFormat     = `<active_workflow run_id="%s" workflow_id="%s" revision="%d" status="%s">`
	activeWorkflowCloseTag       = "</active_workflow>"
	sharedPromptOpenTag          = "<shared_prompt>"
	sharedPromptCloseTag         = "</shared_prompt>"
	stageOpenFormat              = `<stage id="%s" final="%t">`
	stageCloseTag                = "</stage>"
	goalTagFormat                = "<goal>%s</goal>"
	promptOpenTag                = "<prompt>"
	promptCloseTag               = "</prompt>"
	transitionsOpenTag           = "<transitions>"
	transitionsCloseTag          = "</transitions>"
	transitionSelfCloseFormat    = `<transition to="%s" type="%s" />`
	transitionOpenFormat         = `<transition to="%s" type="%s">`
	transitionCloseTag           = "</transition>"
	groundTagFormat              = `<ground id="%s">%s</ground>`
	guidanceTagFormat            = "<guidance>%s</guidance>"
	subagentStatusFormat         = `<subagent session_id="%s" agent="%s" status="%s" />`
	subagentStatusWithDescFormat = `<subagent session_id="%s" agent="%s" status="%s" description="%s" />`

	mainStartGuidance = "Do not call init, subagent_list, or workflow_list again.\n" +
		"Pass orchestrator_token to workflow_* and subagent_* tools.\n" +
		"Close any active workflow with workflow_exit when finished."
	delegatedSubagentGuidance = "Do not call init or subagent_list again.\n" +
		"Pass orchestrator_token to subagent_* tools (omit it for delegated workflow_* tools)."
	delegatedWorkflowGuidance = "Do not call workflow_list again.\n" +
		"Omit orchestrator_token for delegated workflow_* tools."
)

// FormatSessionStart builds a structured pseudo-XML system message for SessionStart hooks.
func FormatSessionStart(isDelegated bool, resp operator.HookSessionStartResponse) string {
	token := lo.FromPtr(resp.OrchestratorToken)
	subagents := lo.FromPtr(resp.Subagents)
	workflows := lo.FromPtr(resp.Workflows)
	if token == "" && len(subagents) == 0 && len(workflows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetOpenTag)
	if token != "" {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, token)
	}
	if len(workflows) > 0 {
		b.WriteByte('\n')
		b.WriteString(workflowsOpenTag)
		for _, wf := range workflows {
			b.WriteByte('\n')
			fmt.Fprintf(&b, workflowItemFormat, escapeAttr(wf.Id), escapeAttr(wf.Description))
		}
		b.WriteByte('\n')
		b.WriteString(workflowsCloseTag)
	}
	if len(subagents) > 0 {
		b.WriteByte('\n')
		b.WriteString(subagentsOpenTag)
		for _, a := range subagents {
			b.WriteByte('\n')
			fmt.Fprintf(&b, subagentCatalogItemFormat, escapeAttr(a.Name), escapeAttr(a.Description))
		}
		b.WriteByte('\n')
		b.WriteString(subagentsCloseTag)
	}
	b.WriteByte('\n')
	b.WriteString(rulesOpenTag)
	b.WriteByte('\n')
	switch {
	case !isDelegated:
		b.WriteString(mainStartGuidance)
	case token != "":
		b.WriteString(delegatedSubagentGuidance)
	default:
		b.WriteString(delegatedWorkflowGuidance)
	}
	b.WriteByte('\n')
	b.WriteString(rulesCloseTag)
	b.WriteByte('\n')
	b.WriteString(subfleetCloseTag)
	return b.String()
}

// FormatRestore builds a structured pseudo-XML system message to restore Subfleet state after compaction.
func FormatRestore(resp operator.HookRestoreResponse) string {
	token := lo.FromPtr(resp.OrchestratorToken)
	subagents := lo.FromPtr(resp.Subagents)
	if token == "" && resp.WorkflowRun == nil && len(subagents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetRestoredOpenTag)
	if token != "" {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, token)
	}
	if resp.WorkflowRun != nil {
		writeActiveWorkflow(&b, *resp.WorkflowRun)
	}
	if len(subagents) > 0 {
		b.WriteByte('\n')
		b.WriteString(subagentsOpenTag)
		for _, sub := range subagents {
			b.WriteByte('\n')
			desc := escapeAttr(lo.FromPtr(sub.Description))
			if desc != "" {
				fmt.Fprintf(
					&b,
					subagentStatusWithDescFormat,
					escapeAttr(sub.SessionId),
					escapeAttr(sub.Agent),
					escapeAttr(sub.Status),
					desc,
				)
			} else {
				fmt.Fprintf(
					&b,
					subagentStatusFormat,
					escapeAttr(sub.SessionId),
					escapeAttr(sub.Agent),
					escapeAttr(sub.Status),
				)
			}
		}
		b.WriteByte('\n')
		b.WriteString(subagentsCloseTag)
	}
	b.WriteByte('\n')
	b.WriteString(subfleetRestoredCloseTag)
	return b.String()
}

// writeActiveWorkflow appends the structured <active_workflow> block for a restored run.
func writeActiveWorkflow(b *strings.Builder, run operator.HookWorkflowRun) {
	b.WriteByte('\n')
	fmt.Fprintf(
		b,
		activeWorkflowOpenFormat,
		escapeAttr(run.RunId),
		escapeAttr(run.WorkflowId),
		run.Revision,
		escapeAttr(run.Status),
	)
	if sharedPrompt := strings.TrimSpace(lo.FromPtr(run.SharedPrompt)); sharedPrompt != "" {
		b.WriteByte('\n')
		b.WriteString(sharedPromptOpenTag)
		b.WriteByte('\n')
		b.WriteString(sharedPrompt)
		b.WriteByte('\n')
		b.WriteString(sharedPromptCloseTag)
	}
	writeWorkflowStage(b, run.Stage)
	if guidance := strings.TrimSpace(lo.FromPtr(run.Guidance)); guidance != "" {
		b.WriteByte('\n')
		fmt.Fprintf(b, guidanceTagFormat, guidance)
	}
	b.WriteByte('\n')
	b.WriteString(activeWorkflowCloseTag)
}

// writeWorkflowStage appends the structured <stage> block for an active workflow run.
func writeWorkflowStage(b *strings.Builder, stage operator.HookWorkflowStage) {
	b.WriteByte('\n')
	fmt.Fprintf(b, stageOpenFormat, escapeAttr(stage.Id), stage.Final)
	if goal := strings.TrimSpace(lo.FromPtr(stage.Goal)); goal != "" {
		b.WriteByte('\n')
		fmt.Fprintf(b, goalTagFormat, goal)
	}
	if prompt := strings.TrimSpace(lo.FromPtr(stage.Prompt)); prompt != "" {
		b.WriteByte('\n')
		b.WriteString(promptOpenTag)
		b.WriteByte('\n')
		b.WriteString(prompt)
		b.WriteByte('\n')
		b.WriteString(promptCloseTag)
	}
	if len(stage.Transitions) > 0 {
		b.WriteByte('\n')
		b.WriteString(transitionsOpenTag)
		for _, tr := range stage.Transitions {
			b.WriteByte('\n')
			if len(tr.Grounds) == 0 {
				fmt.Fprintf(b, transitionSelfCloseFormat, escapeAttr(tr.To), escapeAttr(tr.Type))
				continue
			}
			fmt.Fprintf(b, transitionOpenFormat, escapeAttr(tr.To), escapeAttr(tr.Type))
			for _, g := range tr.Grounds {
				b.WriteByte('\n')
				fmt.Fprintf(b, groundTagFormat, escapeAttr(g.Id), strings.TrimSpace(g.When))
			}
			b.WriteByte('\n')
			b.WriteString(transitionCloseTag)
		}
		b.WriteByte('\n')
		b.WriteString(transitionsCloseTag)
	}
	b.WriteByte('\n')
	b.WriteString(stageCloseTag)
}

// escapeAttr collapses line breaks and surrounding whitespace into a single line
// and escapes XML attribute characters.
func escapeAttr(s string) string {
	return html.EscapeString(strings.Join(strings.Fields(s), " "))
}
