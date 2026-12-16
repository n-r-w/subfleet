//go:build !integration

package hook

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestRegistryHookFailOpen verifies adapter lookup and fail-open hook behavior.
func TestRegistryHookFailOpen(t *testing.T) {
	t.Parallel()

	// Arrange mockgen adapters covering success, error, and unknown client paths.
	ctrl := gomock.NewController(t)
	okAdapter := NewMockAdapter(ctrl)
	okAdapter.EXPECT().Name().Return("alpha").AnyTimes()
	okAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", Env{}).
		Return([]byte(`{"ok":true}`), nil)

	errAdapter := NewMockAdapter(ctrl)
	errAdapter.EXPECT().Name().Return("beta").AnyTimes()
	errAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", Env{}).
		Return(nil, errors.New("daemon down"))

	reg := NewRegistry(errAdapter, okAdapter)

	// Assert sorted adapter names and case-insensitive lookup.
	require.Equal(t, []string{"alpha", "beta"}, reg.Names())
	_, found := reg.Lookup("ALPHA")
	require.True(t, found)

	// Act & Assert RunHook appends newline for valid reply and fails open to "{}\n" on error or unknown client.
	var hookOut bytes.Buffer
	require.NoError(t, reg.RunHook(t.Context(), "alpha", "session-start", Env{}, &hookOut))
	require.Equal(t, "{\"ok\":true}\n", hookOut.String())

	hookOut.Reset()
	require.NoError(t, reg.RunHook(t.Context(), "beta", "session-start", Env{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())

	hookOut.Reset()
	require.NoError(t, reg.RunHook(t.Context(), "unknown", "session-start", Env{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())
}

// TestFormatSessionStartAndRestore verifies pseudo-XML formatting for startup and compaction recovery.
// TestFormatSessionStartAndRestore verifies pseudo-XML formatting and <rules> generation across modes and sections.
func TestFormatSessionStartAndRestore(t *testing.T) {
	t.Parallel()

	// Arrange empty responses.
	require.Empty(t, FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{}))
	require.Empty(t, FormatRestore(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookRestoreResponse{}))

	// Arrange populated startup response with special XML characters and newlines in attributes.
	tok := "sfo_test_token"
	subs := []operator.HookSubagent{
		{Name: "extractor", Description: "Extract \"facts\" & <details>\nquickly"},
	}
	wfs := []operator.HookWorkflow{
		{Id: "feature", Description: "Feature flow > baseline"},
	}
	startResp := operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         &wfs,
	}

	// Act: format startup messages for top-level and delegated token modes with managed-by-hooks enabled.
	managedTopFull := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, startResp)
	managedTopSubsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         nil,
	})
	managedTopWfsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         nil,
		Workflows:         &wfs,
	})
	managedTopTokenOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         nil,
		Workflows:         nil,
	})
	managedNoWfTokenFull := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, startResp)
	managedNoWfTokenSubsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         nil,
	})
	managedNoWfTokenWfsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: nil,
		Subagents:         nil,
		Workflows:         &wfs,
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
	unmanagedFull := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, startResp)
	unmanagedSubsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     false,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         nil,
	})
	unmanagedWfsOnly := FormatSessionStart(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     false,
	}, operator.HookSessionStartResponse{
		OrchestratorToken: nil,
		Subagents:         nil,
		Workflows:         &wfs,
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
	sp := "\nshared instructions\n"
	goal := "implement"
	prompt := "\nwrite code\nrun tests\n"
	guidance := "Exit when ready."
	subDesc := "Read-only \"overview\" &\nlayout <check>"
	run := &operator.HookWorkflowRun{
		RunId:        "run-1",
		WorkflowId:   "feature",
		Revision:     3,
		Status:       "active",
		SharedPrompt: &sp,
		Guidance:     &guidance,
		Stage: operator.HookWorkflowStage{
			Id:     "build",
			Goal:   &goal,
			Prompt: &prompt,
			Final:  true,
			Transitions: []operator.HookWorkflowEdge{
				{
					To:   "verify",
					Type: "advance",
					Grounds: []operator.HookWorkflowGround{
						{Id: "done", When: "code compiles"},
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
	activeSubs := []operator.HookSubagentStatus{
		{
			SessionId:   "sf-1",
			Agent:       "analyst",
			Status:      "running",
			Description: &subDesc,
		},
		{
			SessionId:   "sf-2",
			Agent:       "coder",
			Status:      "suspended",
			Description: nil,
		},
	}
	fullRestoreResp := operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		Workflows:         &wfs,
		Subagents:         &subs,
		WorkflowRun:       run,
		Sessions:          &activeSubs,
	}

	// Act: format populated compaction restore message with managed-by-hooks=true.
	restoreManagedTop := FormatRestore(FormatOptions{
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
	restoreCatalogsOnly := FormatRestore(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		Workflows:         &wfs,
		Subagents:         &subs,
		WorkflowRun:       nil,
		Sessions:          nil,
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
	restoreManagedNoWfToken := FormatRestore(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, fullRestoreResp)
	restoreManagedSessionsOnly := FormatRestore(FormatOptions{
		WorkflowTakesToken: false,
		ManagedByHooks:     true,
	}, operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		Workflows:         nil,
		Subagents:         nil,
		WorkflowRun:       nil,
		Sessions:          &activeSubs,
	})
	restoreUnmanagedFull := FormatRestore(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, fullRestoreResp)
	restoreUnmanagedTokenAndSessions := FormatRestore(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     false,
	}, operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		Workflows:         nil,
		Subagents:         nil,
		WorkflowRun:       nil,
		Sessions:          &activeSubs,
	})
	minimalRestore := FormatRestore(FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}, operator.HookRestoreResponse{
		OrchestratorToken: nil,
		Workflows:         nil,
		Subagents:         nil,
		Sessions:          nil,
		WorkflowRun: &operator.HookWorkflowRun{
			RunId:        "run-min",
			WorkflowId:   "task",
			Revision:     1,
			Status:       "active",
			SharedPrompt: nil,
			Guidance:     nil,
			Stage: operator.HookWorkflowStage{
				Id:          "scope",
				Goal:        nil,
				Prompt:      nil,
				Final:       false,
				Transitions: nil,
			},
		},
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
	topOpts := FormatOptions{
		WorkflowTakesToken: true,
		ManagedByHooks:     true,
	}
	delegatedOpts := FormatOptions{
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
