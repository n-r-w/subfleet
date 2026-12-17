//go:build !integration

package clienthook

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestFormatSessionStartAndRestore verifies pseudo-XML formatting and <rules> generation across modes and sections.
func TestFormatSessionStartAndRestore(t *testing.T) {
	t.Parallel()

	// Arrange empty responses.
	require.Empty(t, formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, SessionStartResponse{}))
	require.Empty(t, formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, RestoreResponse{}))

	// Arrange populated startup response with special XML characters and newlines in attributes.
	tok := "sfo_test_token"
	subs := []Subagent{
		{Name: "extractor", Description: "Extract \"facts\" & <details>\nquickly"},
	}
	wfs := []Workflow{
		{ID: "feature", Description: "Feature flow > baseline"},
	}
	startResp := SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                subs,
		Workflows:                wfs,
	}

	// Act: format startup messages for top-level and delegated token modes with managed-by-hooks enabled.
	managedTopFull := formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, startResp)
	managedTopSubsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                subs,
		Workflows:                nil,
	})
	managedTopWfsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                nil,
		Workflows:                wfs,
	})
	managedTopTokenOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                nil,
		Workflows:                nil,
	})
	managedNoWfTokenFull := formatSessionStart(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, startResp)
	managedNoWfTokenSubsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                subs,
		Workflows:                nil,
	})
	managedNoWfTokenWfsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        "",
		Subagents:                nil,
		Workflows:                wfs,
	})

	// Assert XML structure and escaping for full startup response.
	expectedMainPrefix := strings.Join([]string{
		`<subfleet>`,
		`<orchestrator_token>sfo_test_token</orchestrator_token>`,
		`<workflows>`,
		`<workflow id="feature" description="Feature flow &gt; baseline" />`,
		`</workflows>`,
		`<subagents>`,
		`<subagent name="extractor" description="Extract &#34;facts&#34; &amp; &lt;details&gt; quickly" />`,
		`</subagents>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(managedTopFull, expectedMainPrefix+"\n"), managedTopFull)
	require.True(t, strings.HasSuffix(managedTopFull, "\n</rules>\n</subfleet>"), managedTopFull)

	// Assert empty sections are omitted from XML.
	require.NotContains(t, managedNoWfTokenSubsOnly, "<workflows>")
	require.NotContains(t, managedNoWfTokenWfsOnly, "<orchestrator_token>")
	require.NotContains(t, managedNoWfTokenWfsOnly, "<subagents>")

	// Assert managed-by-hooks=true rules: numbered when >1, unnumbered when 1, no jargon, no discovery tools.
	for _, msg := range []string{
		managedTopFull,
		managedTopSubsOnly,
		managedTopWfsOnly,
		managedTopTokenOnly,
		managedNoWfTokenFull,
		managedNoWfTokenSubsOnly,
		managedNoWfTokenWfsOnly,
	} {
		rules := extractRulesBlock(t, msg)
		assertNoInternalJargon(t, rules)
		assertNoDiscoveryTools(t, rules)
	}

	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedTopFull), 3)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedTopSubsOnly), 2)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedTopWfsOnly), 2)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedTopTokenOnly), 1)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedNoWfTokenFull), 3)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedNoWfTokenSubsOnly), 2)
	assertRuleCountAndNumbering(t, extractRulesBlock(t, managedNoWfTokenWfsOnly), 2)

	// Assert section-specific references in rules match present sections and token behavior differs.
	topFullRules := extractRulesBlock(t, managedTopFull)
	noWfTokenFullRules := extractRulesBlock(t, managedNoWfTokenFull)
	require.NotEqual(t, topFullRules, noWfTokenFullRules)
	require.NotContains(t, extractRulesBlock(t, managedTopSubsOnly), "<workflows>")
	require.NotContains(t, extractRulesBlock(t, managedTopSubsOnly), "workflow_")
	require.NotContains(t, extractRulesBlock(t, managedTopWfsOnly), "<subagents>")
	require.NotContains(t, extractRulesBlock(t, managedTopWfsOnly), "subagent_")
	require.NotContains(t, extractRulesBlock(t, managedNoWfTokenWfsOnly), "<orchestrator_token>")
	require.NotContains(t, extractRulesBlock(t, managedNoWfTokenWfsOnly), "subagent_")
	require.NotContains(t, extractRulesBlock(t, managedNoWfTokenSubsOnly), "workflow_")

	// Act: format startup messages with managed-by-hooks=false for different section subsets.
	unmanagedFull := formatSessionStart(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, startResp)
	unmanagedSubsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     false,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Subagents:                subs,
		Workflows:                nil,
	})
	unmanagedWfsOnly := formatSessionStart(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     false,
	}, SessionStartResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        "",
		Subagents:                nil,
		Workflows:                wfs,
	})

	// Assert unmanaged startup rules mention only discovery tools for non-empty sections and never use jargon.
	unmanagedFullRules := extractRulesBlock(t, unmanagedFull)
	assertNoInternalJargon(t, unmanagedFullRules)
	assertRuleCountAndNumbering(t, unmanagedFullRules, 4)
	require.Contains(t, unmanagedFullRules, "init")
	require.Contains(t, unmanagedFullRules, "subagent_list")
	require.Contains(t, unmanagedFullRules, "workflow_list")

	unmanagedSubsRules := extractRulesBlock(t, unmanagedSubsOnly)
	assertNoInternalJargon(t, unmanagedSubsRules)
	assertRuleCountAndNumbering(t, unmanagedSubsRules, 3)
	require.Contains(t, unmanagedSubsRules, "init")
	require.Contains(t, unmanagedSubsRules, "subagent_list")
	require.NotContains(t, unmanagedSubsRules, "workflow_list")

	unmanagedWfsRules := extractRulesBlock(t, unmanagedWfsOnly)
	assertNoInternalJargon(t, unmanagedWfsRules)
	assertRuleCountAndNumbering(t, unmanagedWfsRules, 3)
	require.NotContains(t, unmanagedWfsRules, "init")
	require.NotContains(t, unmanagedWfsRules, "subagent_list")
	require.Contains(t, unmanagedWfsRules, "workflow_list")

	// Arrange populated restore response with multiline prompts, both transition forms, and optional description.
	run := WorkflowRun{
		RunID:        "run-1",
		WorkflowID:   "feature",
		Revision:     3,
		Status:       "active",
		SharedPrompt: "\nshared instructions\n",
		Guidance:     "Exit when ready.",
		Stage: WorkflowStage{
			ID:     "build",
			Goal:   "implement",
			Prompt: "\nwrite code\nrun tests\n",
			Final:  true,
			Transitions: []WorkflowEdge{
				{
					To:   "verify",
					Type: "advance",
					Grounds: []WorkflowGround{
						{ID: "done", When: "code compiles"},
					},
				},
				{
					To:      "plan",
					Type:    "rework",
					Grounds: nil,
				},
			},
		},
	}
	activeSubs := []SubagentStatus{
		{
			SessionID:   "sf-1",
			Agent:       "analyst",
			Status:      "running",
			Description: "Read-only \"overview\" &\nlayout <check>",
		},
		{
			SessionID:   "sf-2",
			Agent:       "coder",
			Status:      "suspended",
			Description: "",
		},
	}
	fullRestoreResp := RestoreResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Workflows:                wfs,
		Subagents:                subs,
		WorkflowRun:              mo.Some(run),
		Sessions:                 activeSubs,
	}

	// Act: format populated compaction restore message with managed-by-hooks=true.
	restoreManagedTop := formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, fullRestoreResp)

	// Assert restored message has structured pseudo-XML prefix and <rules> block at the end.
	expectedRestorePrefix := strings.Join([]string{
		`<subfleet_restored reason="compaction">`,
		`<orchestrator_token>sfo_test_token</orchestrator_token>`,
		`<workflows>`,
		`<workflow id="feature" description="Feature flow &gt; baseline" />`,
		`</workflows>`,
		`<subagents>`,
		`<subagent name="extractor" description="Extract &#34;facts&#34; &amp; &lt;details&gt; quickly" />`,
		`</subagents>`,
		`<active_workflow run_id="run-1" workflow_id="feature" revision="3" status="active">`,
		`<shared_prompt>`,
		`shared instructions`,
		`</shared_prompt>`,
		`<stage id="build" final="true">`,
		`<goal>implement</goal>`,
		`<prompt>`,
		`write code`,
		`run tests`,
		`</prompt>`,
		`<transitions>`,
		`<transition to="verify" type="advance">`,
		`<ground id="done">code compiles</ground>`,
		`</transition>`,
		`<transition to="plan" type="rework" />`,
		`</transitions>`,
		`</stage>`,
		`<guidance>Exit when ready.</guidance>`,
		`</active_workflow>`,
		`<sessions>`,
		`<session id="sf-1" agent="analyst" status="running" ` +
			`description="Read-only &#34;overview&#34; &amp; layout &lt;check&gt;" />`,
		`<session id="sf-2" agent="coder" status="suspended" />`,
		`</sessions>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(restoreManagedTop, expectedRestorePrefix+"\n"), restoreManagedTop)
	require.True(t, strings.HasSuffix(restoreManagedTop, "\n</rules>\n</subfleet_restored>"), restoreManagedTop)

	restoreManagedTopRules := extractRulesBlock(t, restoreManagedTop)
	assertNoInternalJargon(t, restoreManagedTopRules)
	assertNoDiscoveryTools(t, restoreManagedTopRules)
	assertRuleCountAndNumbering(t, restoreManagedTopRules, 6)

	// Act: format restore without active workflow or sessions (catalogs + token only).
	restoreCatalogsOnly := formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, RestoreResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Workflows:                wfs,
		Subagents:                subs,
		WorkflowRun:              mo.None[WorkflowRun](),
		Sessions:                 nil,
	})
	expectedCatalogsOnlyPrefix := strings.Join([]string{
		`<subfleet_restored reason="compaction">`,
		`<orchestrator_token>sfo_test_token</orchestrator_token>`,
		`<workflows>`,
		`<workflow id="feature" description="Feature flow &gt; baseline" />`,
		`</workflows>`,
		`<subagents>`,
		`<subagent name="extractor" description="Extract &#34;facts&#34; &amp; &lt;details&gt; quickly" />`,
		`</subagents>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(restoreCatalogsOnly, expectedCatalogsOnlyPrefix+"\n"), restoreCatalogsOnly)
	require.True(t, strings.HasSuffix(restoreCatalogsOnly, "\n</rules>\n</subfleet_restored>"), restoreCatalogsOnly)
	require.NotContains(t, restoreCatalogsOnly, "<active_workflow")
	require.NotContains(t, restoreCatalogsOnly, "<sessions>")
	restoreCatalogsOnlyRules := extractRulesBlock(t, restoreCatalogsOnly)
	assertNoInternalJargon(t, restoreCatalogsOnlyRules)
	assertNoDiscoveryTools(t, restoreCatalogsOnlyRules)
	assertRuleCountAndNumbering(t, restoreCatalogsOnlyRules, 4)

	// Act: format restore for non-token workflow mode and partial sections, plus unmanaged mode.
	restoreManagedNoWfToken := formatRestore(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, fullRestoreResp)
	restoreManagedSessionsOnly := formatRestore(formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, RestoreResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Workflows:                nil,
		Subagents:                nil,
		WorkflowRun:              mo.None[WorkflowRun](),
		Sessions:                 activeSubs,
	})
	restoreUnmanagedFull := formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, fullRestoreResp)
	restoreUnmanagedTokenAndSessions := formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, RestoreResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        tok,
		Workflows:                nil,
		Subagents:                nil,
		WorkflowRun:              mo.None[WorkflowRun](),
		Sessions:                 activeSubs,
	})
	minimalRestore := formatRestore(formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, RestoreResponse{
		OrchestratorInstructions: "",
		OrchestratorToken:        "",
		Workflows:                nil,
		Subagents:                nil,
		Sessions:                 nil,
		WorkflowRun: mo.Some(WorkflowRun{
			RunID:        "run-min",
			WorkflowID:   "task",
			Revision:     1,
			Status:       "active",
			SharedPrompt: "",
			Guidance:     "",
			Stage: WorkflowStage{
				ID:          "scope",
				Goal:        "",
				Prompt:      "",
				Final:       false,
				Transitions: nil,
			},
		}),
	})

	// Assert restore rules adapt to token mode, present sections, and managed-by-hooks flag.
	restoreNoWfTokenRules := extractRulesBlock(t, restoreManagedNoWfToken)
	assertNoInternalJargon(t, restoreNoWfTokenRules)
	assertNoDiscoveryTools(t, restoreNoWfTokenRules)
	assertRuleCountAndNumbering(t, restoreNoWfTokenRules, 6)
	require.NotEqual(t, restoreManagedTopRules, restoreNoWfTokenRules)

	restoreSessionsOnlyRules := extractRulesBlock(t, restoreManagedSessionsOnly)
	assertNoInternalJargon(t, restoreSessionsOnlyRules)
	assertNoDiscoveryTools(t, restoreSessionsOnlyRules)
	assertRuleCountAndNumbering(t, restoreSessionsOnlyRules, 3)
	require.NotContains(t, restoreSessionsOnlyRules, "<active_workflow>")
	require.NotContains(t, restoreSessionsOnlyRules, "<workflows>")
	require.NotContains(t, restoreSessionsOnlyRules, "<subagents>")
	require.NotContains(t, restoreSessionsOnlyRules, "workflow_")

	restoreUnmanagedFullRules := extractRulesBlock(t, restoreUnmanagedFull)
	assertNoInternalJargon(t, restoreUnmanagedFullRules)
	assertRuleCountAndNumbering(t, restoreUnmanagedFullRules, 7)
	require.Contains(t, restoreUnmanagedFullRules, "init")
	require.Contains(t, restoreUnmanagedFullRules, "subagent_list")
	require.Contains(t, restoreUnmanagedFullRules, "workflow_list")

	restoreUnmanagedTokenAndSessionsRules := extractRulesBlock(t, restoreUnmanagedTokenAndSessions)
	assertNoInternalJargon(t, restoreUnmanagedTokenAndSessionsRules)
	assertRuleCountAndNumbering(t, restoreUnmanagedTokenAndSessionsRules, 4)
	require.Contains(t, restoreUnmanagedTokenAndSessionsRules, "init")
	require.NotContains(t, restoreUnmanagedTokenAndSessionsRules, "subagent_list")
	require.NotContains(t, restoreUnmanagedTokenAndSessionsRules, "workflow_list")

	expectedMinimalPrefix := strings.Join([]string{
		`<subfleet_restored reason="compaction">`,
		`<active_workflow run_id="run-min" workflow_id="task" revision="1" status="active">`,
		`<stage id="scope" final="false">`,
		`</stage>`,
		`</active_workflow>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(minimalRestore, expectedMinimalPrefix+"\n"), minimalRestore)
	require.True(t, strings.HasSuffix(minimalRestore, "\n</rules>\n</subfleet_restored>"), minimalRestore)
	minimalRules := extractRulesBlock(t, minimalRestore)
	assertNoInternalJargon(t, minimalRules)
	assertNoDiscoveryTools(t, minimalRules)
	assertRuleCountAndNumbering(t, minimalRules, 2)
	require.NotContains(t, minimalRules, "<workflows>")
	require.NotContains(t, minimalRules, "<subagents>")
	require.NotContains(t, minimalRules, "<sessions>")
	require.NotContains(t, minimalRules, "<orchestrator_token>")
}

// TestBuildRestoreRulesWorkflowTokenMode verifies restore workflow rules respect WorkflowTakesToken
// when workflows are available without an active workflow run.
func TestBuildRestoreRulesWorkflowTokenMode(t *testing.T) {
	t.Parallel()

	// Arrange restore options for top-level (WorkflowTakesToken=true) and delegated (WorkflowTakesToken=false) callers.
	topOpts := formatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}
	delegatedOpts := formatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}

	// Act: build restore rules with available workflows and no active workflow run.
	topRules := buildRestoreRules(topOpts, true, true, false, false, false)
	delegatedRules := buildRestoreRules(delegatedOpts, false, true, false, false, false)

	// Assert top-level restore uses the token workflow rule while delegated restore uses the no-token workflow rule.
	require.Contains(t, topRules, ruleStartWorkflowsWithToken)
	require.NotContains(t, topRules, ruleStartWorkflowsNoToken)
	require.Contains(t, delegatedRules, ruleStartWorkflowsNoToken)
	require.NotContains(t, delegatedRules, ruleStartWorkflowsWithToken)

	// Act: build restore rules when a workflow run is already active.
	delegatedActiveRules := buildRestoreRules(delegatedOpts, false, true, false, true, false)

	// Assert active workflow restore keeps the new-workflow rule instead of start rules.
	require.Contains(t, delegatedActiveRules, ruleRestoreNewWorkflow)
	require.NotContains(t, delegatedActiveRules, ruleStartWorkflowsWithToken)
	require.NotContains(t, delegatedActiveRules, ruleStartWorkflowsNoToken)
}

// extractRulesBlock returns the trimmed content inside <rules>...</rules>.
func extractRulesBlock(t *testing.T, msg string) string {
	t.Helper()
	_, after, ok := strings.Cut(msg, "<rules>\n")
	require.True(t, ok, "missing <rules> open tag")
	body, _, ok := strings.Cut(after, "\n</rules>")
	require.True(t, ok, "missing </rules> close tag")
	return body
}

// assertNoInternalJargon checks that rules contain no internal Subfleet mode terms.
func assertNoInternalJargon(t *testing.T, rules string) {
	t.Helper()
	lower := strings.ToLower(rules)
	for _, term := range []string{"delegated", "standalone", "main agent", "initial_workflow"} {
		require.NotContains(t, lower, term)
	}
}

// assertNoDiscoveryTools checks that managed-by-hooks rules omit hidden discovery tool names.
func assertNoDiscoveryTools(t *testing.T, rules string) {
	t.Helper()
	lower := strings.ToLower(rules)
	for _, tool := range []string{"init", "subagent_list", "workflow_list"} {
		require.NotContains(t, lower, tool)
	}
}

// assertRuleCountAndNumbering verifies that multi-rule blocks are numbered 1..N and single-rule blocks are unnumbered.
func assertRuleCountAndNumbering(t *testing.T, rules string, wantCount int) {
	t.Helper()
	lines := strings.Split(rules, "\n")
	require.Len(t, lines, wantCount, rules)
	if wantCount == 1 {
		require.False(t, strings.HasPrefix(lines[0], "1. "), rules)
		return
	}
	for i, line := range lines {
		require.True(t, strings.HasPrefix(line, string(rune('1'+i))+". "), "line %d: %s", i+1, line)
	}
}
