package clienthook

import (
	"fmt"
	"html"
	"strings"
)

// Pseudo-XML tags, format templates, rule sentences, and capacity hints for client hook messages.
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

	ruleStartWorkflowsWithToken = "To run a workflow from <workflows>, " +
		"activate it with workflow_activate, " +
		"advance stages with workflow_transition, and close it with workflow_exit when finished."
	ruleStartWorkflowsNoToken = "If a workflow is already active in your task, follow its stages; " +
		"to run another workflow from <workflows>, activate it with workflow_activate."
	ruleStartSubagents = "To delegate to a role in <subagents>, " +
		"start it with subagent_start and wait with subagent_wait, " +
		"or continue an existing session with subagent_send."
	rulePassTokenBoth      = "Pass the value of <orchestrator_token> to subagent_* and workflow_* calls that accept it."
	rulePassTokenWf        = "Pass the value of <orchestrator_token> to workflow_* calls that accept it."
	rulePassTokenSub       = "Pass the value of <orchestrator_token> to subagent_* calls."
	rulePassTokenSubOmitWf = "Pass the value of <orchestrator_token> to subagent_* calls, " +
		"and omit orchestrator_token in workflow_* calls."
	ruleOmitTokenWf = "Omit orchestrator_token in workflow_* calls."

	ruleRestoreCompaction = "Context compaction occurred, " +
		"so treat this block as the current Subfleet state over any earlier summary."
	ruleRestoreWorkflow = "Continue <active_workflow> from its current <stage> " +
		"using the shown run_id and revision without calling workflow_activate again, " +
		"and close it with workflow_exit when finished."
	ruleRestoreNewWorkflow = "To run a new workflow from <workflows>, " +
		"activate it with workflow_activate, advance stages with workflow_transition, " +
		"and close it with workflow_exit when finished."
	ruleRestoreSubagents = "To delegate to a role in <subagents>, " +
		"start it with subagent_start and wait with subagent_wait."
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

// formatOptions controls how hook rules adapt to caller token semantics and tool visibility.
type formatOptions struct {
	// WorkflowTakesToken reports whether workflow_* calls accept orchestrator_token.
	WorkflowTakesToken bool
	// ManagedByHooks reports whether discovery tools are hidden because hooks supply catalogs.
	ManagedByHooks bool
}

// formatSessionStart builds a structured pseudo-XML system message for SessionStart hooks.
func formatSessionStart(opts formatOptions, resp SessionStartResponse) string {
	hasToken := resp.OrchestratorToken != ""
	hasWorkflows := len(resp.Workflows) > 0
	hasSubagents := len(resp.Subagents) > 0
	if !hasToken && !hasWorkflows && !hasSubagents {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetOpenTag)
	if hasToken {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, resp.OrchestratorToken)
	}
	if hasWorkflows {
		writeWorkflows(&b, resp.Workflows)
	}
	if hasSubagents {
		writeSubagents(&b, resp.Subagents)
	}
	writeRulesBlock(&b, buildSessionStartRules(opts, hasToken, hasWorkflows, hasSubagents))
	b.WriteByte('\n')
	b.WriteString(subfleetCloseTag)
	return b.String()
}

// formatRestore builds a structured pseudo-XML system message to restore Subfleet state after compaction.
func formatRestore(opts formatOptions, resp RestoreResponse) string {
	hasToken := resp.OrchestratorToken != ""
	hasWorkflows := len(resp.Workflows) > 0
	hasSubagents := len(resp.Subagents) > 0
	activeRun, hasActiveWorkflow := resp.WorkflowRun.Get()
	hasSessions := len(resp.Sessions) > 0
	if !hasToken && !hasWorkflows && !hasSubagents && !hasActiveWorkflow && !hasSessions {
		return ""
	}
	var b strings.Builder
	b.WriteString(subfleetRestoredOpenTag)
	if hasToken {
		b.WriteByte('\n')
		fmt.Fprintf(&b, tokenTagFormat, resp.OrchestratorToken)
	}
	if hasWorkflows {
		writeWorkflows(&b, resp.Workflows)
	}
	if hasSubagents {
		writeSubagents(&b, resp.Subagents)
	}
	if hasActiveWorkflow {
		writeActiveWorkflow(&b, activeRun)
	}
	if hasSessions {
		writeSessions(&b, resp.Sessions)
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
func writeWorkflows(b *strings.Builder, workflows []Workflow) {
	b.WriteByte('\n')
	b.WriteString(workflowsOpenTag)
	for _, wf := range workflows {
		b.WriteByte('\n')
		fmt.Fprintf(b, workflowItemFormat, escapeAttr(wf.ID), escapeAttr(wf.Description))
	}
	b.WriteByte('\n')
	b.WriteString(workflowsCloseTag)
}

// writeSubagents appends the permitted <subagents> role catalog block.
func writeSubagents(b *strings.Builder, subagents []Subagent) {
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
func writeSessions(b *strings.Builder, sessions []SubagentStatus) {
	b.WriteByte('\n')
	b.WriteString(sessionsOpenTag)
	for _, sub := range sessions {
		b.WriteByte('\n')
		desc := escapeAttr(sub.Description)
		if desc != "" {
			fmt.Fprintf(
				b,
				sessionStatusWithDescFormat,
				escapeAttr(sub.SessionID),
				escapeAttr(sub.Agent),
				escapeAttr(sub.Status),
				desc,
			)
		} else {
			fmt.Fprintf(
				b,
				sessionStatusFormat,
				escapeAttr(sub.SessionID),
				escapeAttr(sub.Agent),
				escapeAttr(sub.Status),
			)
		}
	}
	b.WriteByte('\n')
	b.WriteString(sessionsCloseTag)
}

// buildSessionStartRules constructs the ordered rule lines for a <subfleet> block.
func buildSessionStartRules(opts formatOptions, hasToken, hasWorkflows, hasSubagents bool) []string {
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
	opts formatOptions,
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
		switch {
		case hasActiveWorkflow:
			rules = append(rules, ruleRestoreNewWorkflow)
		case opts.WorkflowTakesToken:
			rules = append(rules, ruleStartWorkflowsWithToken)
		default:
			rules = append(rules, ruleStartWorkflowsNoToken)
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
func writeActiveWorkflow(b *strings.Builder, run WorkflowRun) {
	b.WriteByte('\n')
	fmt.Fprintf(
		b,
		activeWorkflowOpenFormat,
		escapeAttr(run.RunID),
		escapeAttr(run.WorkflowID),
		run.Revision,
		escapeAttr(run.Status),
	)
	if sharedPrompt := strings.TrimSpace(run.SharedPrompt); sharedPrompt != "" {
		b.WriteByte('\n')
		b.WriteString(sharedPromptOpenTag)
		b.WriteByte('\n')
		b.WriteString(sharedPrompt)
		b.WriteByte('\n')
		b.WriteString(sharedPromptCloseTag)
	}
	writeWorkflowStage(b, run.Stage)
	if guidance := strings.TrimSpace(run.Guidance); guidance != "" {
		b.WriteByte('\n')
		fmt.Fprintf(b, guidanceTagFormat, guidance)
	}
	b.WriteByte('\n')
	b.WriteString(activeWorkflowCloseTag)
}

// writeWorkflowStage appends the structured <stage> block for an active workflow run.
func writeWorkflowStage(b *strings.Builder, stage WorkflowStage) {
	b.WriteByte('\n')
	fmt.Fprintf(b, stageOpenFormat, escapeAttr(stage.ID), stage.Final)
	if goal := strings.TrimSpace(stage.Goal); goal != "" {
		b.WriteByte('\n')
		fmt.Fprintf(b, goalTagFormat, goal)
	}
	if prompt := strings.TrimSpace(stage.Prompt); prompt != "" {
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
				fmt.Fprintf(b, groundTagFormat, escapeAttr(g.ID), strings.TrimSpace(g.When))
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
