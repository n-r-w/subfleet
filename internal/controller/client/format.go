package client

import (
	"fmt"
	"html"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	subfleetOpenTag             = "<subfleet>"
	subfleetCloseTag            = "</subfleet>"
	subfleetRestoredOpenTag     = `<subfleet_restored reason="compaction">`
	subfleetRestoredCloseTag    = "</subfleet_restored>"
	tokenTagFormat              = "<orchestrator_token>%s</orchestrator_token>"
	workflowsOpenTag            = "<workflows>"
	workflowsCloseTag           = "</workflows>"
	workflowItemFormat          = `<workflow id="%s" description="%s" />`
	subagentsOpenTag            = "<subagents>"
	subagentsCloseTag           = "</subagents>"
	subagentCatalogItemFormat   = `<subagent name="%s" description="%s" />`
	rulesOpenTag                = "<rules>"
	rulesCloseTag               = "</rules>"
	activeWorkflowOpenFormat    = `<active_workflow run_id="%s" workflow_id="%s" revision="%d" status="%s">`
	activeWorkflowCloseTag      = "</active_workflow>"
	sharedPromptOpenTag         = "<shared_prompt>"
	sharedPromptCloseTag        = "</shared_prompt>"
	stageOpenFormat             = `<stage id="%s" final="%t">`
	stageCloseTag               = "</stage>"
	goalTagFormat               = "<goal>%s</goal>"
	promptOpenTag               = "<prompt>"
	promptCloseTag              = "</prompt>"
	transitionsOpenTag          = "<transitions>"
	transitionsCloseTag         = "</transitions>"
	transitionSelfCloseFormat   = `<transition to="%s" type="%s" />`
	transitionOpenFormat        = `<transition to="%s" type="%s">`
	transitionCloseTag          = "</transition>"
	groundTagFormat             = `<ground id="%s">%s</ground>`
	guidanceTagFormat           = "<guidance>%s</guidance>"
	sessionsOpenTag             = "<sessions>"
	sessionsCloseTag            = "</sessions>"
	sessionStatusFormat         = `<session id="%s" agent="%s" status="%s" />`
	sessionStatusWithDescFormat = `<session id="%s" agent="%s" status="%s" description="%s" />`

	ruleStartWorkflowsWithToken = "If the task matches a workflow in <workflows>, " +
		"activate it with workflow_activate before starting work, " +
		"advance stages with workflow_transition, and close it with workflow_exit when finished."
	ruleStartWorkflowsNoToken = "If a workflow is already active in your task, follow its stages; " +
		"otherwise, if the task matches a workflow in <workflows>, " +
		"activate it with workflow_activate before starting work."
	ruleStartSubagents = "If a subtask fits a role in <subagents>, " +
		"delegate it with subagent_start and wait with subagent_wait, " +
		"or continue an existing session with subagent_send."
	rulePassTokenBoth      = "Pass the value of <orchestrator_token> to workflow_* and subagent_* calls."
	rulePassTokenWf        = "Pass the value of <orchestrator_token> to workflow_* calls."
	rulePassTokenSub       = "Pass the value of <orchestrator_token> to subagent_* calls."
	rulePassTokenSubOmitWf = "Pass the value of <orchestrator_token> to subagent_* calls, " +
		"and omit orchestrator_token in workflow_* calls."
	ruleOmitTokenWf = "Omit orchestrator_token in workflow_* calls."

	ruleRestoreCompaction = "Context compaction occurred, " +
		"so treat this block as the current Subfleet state over any earlier summary."
	ruleRestoreWorkflow = "Continue <active_workflow> from its current <stage> " +
		"using the shown run_id and revision without calling workflow_activate again, " +
		"and close it with workflow_exit when finished."
	ruleRestoreNewWorkflow = "When starting a new task that matches a workflow in <workflows>, " +
		"activate it with workflow_activate, advance stages with workflow_transition, " +
		"and close it with workflow_exit when finished."
	ruleRestoreSubagents = "If a subtask fits a role in <subagents>, " +
		"delegate it with subagent_start and wait with subagent_wait."
	ruleRestoreSessions = "For existing sessions in <sessions>, " +
		"wait for running sessions with subagent_wait, " +
		"or continue suspended sessions with subagent_send if needed."

	discoveryToolInit      = "init"
	discoveryToolSubagents = "subagent_list"
	discoveryToolWorkflows = "workflow_list"
	doNotRepeatRuleFormat  = "Do not call %s again."

	maxStartRules     = 4
	maxRestoreRules   = 7
	maxDiscoveryTools = 3
	twoDiscoveryTools = 2
)

// FormatOptions controls how hook rules adapt to caller token semantics and tool visibility.
type FormatOptions struct {
	WorkflowTakesToken bool
	ManagedByHooks     bool
}

// FormatSessionStart builds a structured pseudo-XML system message for SessionStart hooks.
func FormatSessionStart(opts FormatOptions, resp operator.HookSessionStartResponse) string {
	token := lo.FromPtr(resp.OrchestratorToken)
	subagents := lo.FromPtr(resp.Subagents)
	workflows := lo.FromPtr(resp.Workflows)
	hasToken := token != ""
	hasWorkflows := len(workflows) > 0
	hasSubagents := len(subagents) > 0
	if !hasToken && !hasWorkflows && !hasSubagents {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetOpenTag)
	if hasToken {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, token)
	}
	if hasWorkflows {
		writeWorkflows(&b, workflows)
	}
	if hasSubagents {
		writeSubagents(&b, subagents)
	}
	writeRulesBlock(&b, buildSessionStartRules(opts, hasToken, hasWorkflows, hasSubagents))
	b.WriteByte('\n')
	b.WriteString(subfleetCloseTag)
	return b.String()
}

// FormatRestore builds a structured pseudo-XML system message to restore Subfleet state after compaction.
func FormatRestore(opts FormatOptions, resp operator.HookRestoreResponse) string {
	token := lo.FromPtr(resp.OrchestratorToken)
	workflows := lo.FromPtr(resp.Workflows)
	subagents := lo.FromPtr(resp.Subagents)
	sessions := lo.FromPtr(resp.Sessions)
	hasToken := token != ""
	hasWorkflows := len(workflows) > 0
	hasSubagents := len(subagents) > 0
	hasActiveWorkflow := resp.WorkflowRun != nil
	hasSessions := len(sessions) > 0
	if !hasToken && !hasWorkflows && !hasSubagents && !hasActiveWorkflow && !hasSessions {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetRestoredOpenTag)
	if hasToken {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, token)
	}
	if hasWorkflows {
		writeWorkflows(&b, workflows)
	}
	if hasSubagents {
		writeSubagents(&b, subagents)
	}
	if hasActiveWorkflow {
		writeActiveWorkflow(&b, *resp.WorkflowRun)
	}
	if hasSessions {
		writeSessions(&b, sessions)
	}
	writeRulesBlock(
		&b,
		buildRestoreRules(opts, hasToken, hasWorkflows, hasSubagents, hasActiveWorkflow, hasSessions),
	)
	b.WriteByte('\n')
	b.WriteString(subfleetRestoredCloseTag)
	return b.String()
}

// writeWorkflows appends the permitted <workflows> catalog block.
func writeWorkflows(b *strings.Builder, workflows []operator.HookWorkflow) {
	b.WriteByte('\n')
	b.WriteString(workflowsOpenTag)
	for _, wf := range workflows {
		b.WriteByte('\n')
		fmt.Fprintf(b, workflowItemFormat, escapeAttr(wf.Id), escapeAttr(wf.Description))
	}
	b.WriteByte('\n')
	b.WriteString(workflowsCloseTag)
}

// writeSubagents appends the permitted <subagents> role catalog block.
func writeSubagents(b *strings.Builder, subagents []operator.HookSubagent) {
	b.WriteByte('\n')
	b.WriteString(subagentsOpenTag)
	for _, a := range subagents {
		b.WriteByte('\n')
		fmt.Fprintf(b, subagentCatalogItemFormat, escapeAttr(a.Name), escapeAttr(a.Description))
	}
	b.WriteByte('\n')
	b.WriteString(subagentsCloseTag)
}

// writeSessions appends the existing child <sessions> status block.
func writeSessions(b *strings.Builder, sessions []operator.HookSubagentStatus) {
	b.WriteByte('\n')
	b.WriteString(sessionsOpenTag)
	for _, sub := range sessions {
		b.WriteByte('\n')
		desc := escapeAttr(lo.FromPtr(sub.Description))
		if desc != "" {
			fmt.Fprintf(
				b,
				sessionStatusWithDescFormat,
				escapeAttr(sub.SessionId),
				escapeAttr(sub.Agent),
				escapeAttr(sub.Status),
				desc,
			)
		} else {
			fmt.Fprintf(
				b,
				sessionStatusFormat,
				escapeAttr(sub.SessionId),
				escapeAttr(sub.Agent),
				escapeAttr(sub.Status),
			)
		}
	}
	b.WriteByte('\n')
	b.WriteString(sessionsCloseTag)
}

// buildSessionStartRules constructs the ordered rule lines for a <subfleet> block.
func buildSessionStartRules(opts FormatOptions, hasToken, hasWorkflows, hasSubagents bool) []string {
	rules := make([]string, 0, maxStartRules)
	if !opts.ManagedByHooks {
		if rule := buildDoNotRepeatRule(hasToken, hasSubagents, hasWorkflows); rule != "" {
			rules = append(rules, rule)
		}
	}
	if hasWorkflows {
		if opts.WorkflowTakesToken {
			rules = append(rules, ruleStartWorkflowsWithToken)
		} else {
			rules = append(rules, ruleStartWorkflowsNoToken)
		}
	}
	if hasSubagents {
		rules = append(rules, ruleStartSubagents)
	}
	if rule := buildTokenRule(opts.WorkflowTakesToken, hasToken, hasWorkflows, hasSubagents); rule != "" {
		rules = append(rules, rule)
	}
	return rules
}

// buildRestoreRules constructs the ordered rule lines for a <subfleet_restored> block.
func buildRestoreRules(
	opts FormatOptions,
	hasToken, hasWorkflows, hasSubagents, hasActiveWorkflow, hasSessions bool,
) []string {
	rules := make([]string, 0, maxRestoreRules)
	rules = append(rules, ruleRestoreCompaction)
	if !opts.ManagedByHooks {
		if rule := buildDoNotRepeatRule(hasToken, hasSubagents, hasWorkflows); rule != "" {
			rules = append(rules, rule)
		}
	}
	if hasActiveWorkflow {
		rules = append(rules, ruleRestoreWorkflow)
	}
	if hasWorkflows {
		if hasActiveWorkflow {
			rules = append(rules, ruleRestoreNewWorkflow)
		} else {
			rules = append(rules, ruleStartWorkflowsWithToken)
		}
	}
	if hasSubagents {
		rules = append(rules, ruleRestoreSubagents)
	}
	if hasSessions {
		rules = append(rules, ruleRestoreSessions)
	}
	if rule := buildTokenRule(
		opts.WorkflowTakesToken,
		hasToken,
		hasActiveWorkflow || hasWorkflows,
		hasSubagents || hasSessions,
	); rule != "" {
		rules = append(rules, rule)
	}
	return rules
}

// buildTokenRule returns the orchestrator_token usage rule for the present sections, or empty if none applies.
func buildTokenRule(workflowTakesToken, hasToken, hasWorkflows, hasSubagents bool) string {
	if workflowTakesToken {
		if !hasToken {
			return ""
		}
		switch {
		case hasWorkflows && !hasSubagents:
			return rulePassTokenWf
		case !hasWorkflows && hasSubagents:
			return rulePassTokenSub
		default:
			return rulePassTokenBoth
		}
	}
	switch {
	case hasToken && hasWorkflows:
		return rulePassTokenSubOmitWf
	case hasToken:
		return rulePassTokenSub
	case hasWorkflows:
		return ruleOmitTokenWf
	default:
		return ""
	}
}

// buildDoNotRepeatRule formats a "Do not call ... again." line for non-empty discovery sections.
func buildDoNotRepeatRule(hasToken, hasSubagents, hasWorkflows bool) string {
	tools := make([]string, 0, maxDiscoveryTools)
	if hasToken {
		tools = append(tools, discoveryToolInit)
	}
	if hasSubagents {
		tools = append(tools, discoveryToolSubagents)
	}
	if hasWorkflows {
		tools = append(tools, discoveryToolWorkflows)
	}
	switch len(tools) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf(doNotRepeatRuleFormat, tools[0])
	case twoDiscoveryTools:
		return fmt.Sprintf(doNotRepeatRuleFormat, tools[0]+" or "+tools[1])
	default:
		return fmt.Sprintf(doNotRepeatRuleFormat, tools[0]+", "+tools[1]+", or "+tools[2])
	}
}

// writeRulesBlock appends a <rules> block numbered when multiple rules are present and unnumbered when only one.
func writeRulesBlock(b *strings.Builder, rules []string) {
	if len(rules) == 0 {
		return
	}
	b.WriteByte('\n')
	b.WriteString(rulesOpenTag)
	if len(rules) == 1 {
		b.WriteByte('\n')
		b.WriteString(rules[0])
	} else {
		for i, rule := range rules {
			b.WriteByte('\n')
			fmt.Fprintf(b, "%d. %s", i+1, rule)
		}
	}
	b.WriteByte('\n')
	b.WriteString(rulesCloseTag)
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
