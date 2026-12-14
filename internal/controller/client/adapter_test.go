//go:build !integration

package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestRegistrySetupAndHookFailOpen verifies adapter lookup, setup dispatch, and fail-open hook behavior.
func TestRegistrySetupAndHookFailOpen(t *testing.T) {
	t.Parallel()

	// Arrange mockgen adapters covering success, error, and unknown client paths.
	ctrl := gomock.NewController(t)
	okAdapter := NewMockAdapter(ctrl)
	okAdapter.EXPECT().Name().Return("alpha").AnyTimes()
	okAdapter.EXPECT().
		Setup(gomock.Any(), SetupOptions{}, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ SetupOptions, out io.Writer) error {
			_, _ = io.WriteString(out, "ok\n")
			return nil
		})
	okAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", HookEnv{}).
		Return([]byte(`{"ok":true}`), nil)

	errAdapter := NewMockAdapter(ctrl)
	errAdapter.EXPECT().Name().Return("beta").AnyTimes()
	errAdapter.EXPECT().
		Setup(gomock.Any(), SetupOptions{}, gomock.Any()).
		Return(errors.New("boom"))
	errAdapter.EXPECT().
		Hook(gomock.Any(), "session-start", HookEnv{}).
		Return(nil, errors.New("daemon down"))

	reg := NewRegistry(errAdapter, okAdapter)

	// Assert sorted adapter names and case-insensitive lookup.
	require.Equal(t, []string{"alpha", "beta"}, reg.Names())
	_, found := reg.Lookup("ALPHA")
	require.True(t, found)

	// Act & Assert setup dispatch succeeds for registered adapter and fails for unknown client.
	var setupOut bytes.Buffer
	require.NoError(t, reg.RunSetup(t.Context(), "alpha", SetupOptions{}, &setupOut))
	require.Equal(t, "ok\n", setupOut.String())
	require.Error(t, reg.RunSetup(t.Context(), "unknown", SetupOptions{}, &setupOut))
	require.Error(t, reg.RunSetup(t.Context(), "beta", SetupOptions{}, &setupOut))

	// Act & Assert RunHook appends newline for valid reply and fails open to "{}\n" on error or unknown client.
	var hookOut bytes.Buffer
	require.NoError(t, reg.RunHook(t.Context(), "alpha", "session-start", HookEnv{}, &hookOut))
	require.Equal(t, "{\"ok\":true}\n", hookOut.String())

	hookOut.Reset()
	require.NoError(t, reg.RunHook(t.Context(), "beta", "session-start", HookEnv{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())

	hookOut.Reset()
	require.NoError(t, reg.RunHook(t.Context(), "unknown", "session-start", HookEnv{}, &hookOut))
	require.Equal(t, EmptyHookReply, hookOut.String())
}

// TestFormatSessionStartAndRestore verifies pseudo-XML formatting for startup and compaction recovery.
func TestFormatSessionStartAndRestore(t *testing.T) {
	t.Parallel()

	// Arrange empty responses.
	require.Empty(t, FormatSessionStart(false, operator.HookSessionStartResponse{}))
	require.Empty(t, FormatRestore(operator.HookRestoreResponse{}))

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

	// Act: format startup messages for main, delegated-with-token, and delegated-workflows-only roles.
	mainMsg := FormatSessionStart(false, startResp)
	delegatedMsg := FormatSessionStart(true, operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         nil,
	})
	wfOnlyMsg := FormatSessionStart(true, operator.HookSessionStartResponse{
		OrchestratorToken: nil,
		Subagents:         nil,
		Workflows:         &wfs,
	})

	// Assert main startup message emits <subfleet> with escaped workflow/subagent attributes and <rules>.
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
	require.True(t, strings.HasPrefix(mainMsg, expectedMainPrefix+"\n"), mainMsg)
	require.True(t, strings.HasSuffix(mainMsg, "\n</rules>\n</subfleet>"), mainMsg)

	// Assert delegated startup message omits empty <workflows> section.
	expectedDelegatedPrefix := strings.Join([]string{
		`<subfleet>`,
		`<orchestrator_token>sfo_test_token</orchestrator_token>`,
		`<subagents>`,
		`<subagent name="extractor" description="Extract &#34;facts&#34; &amp; &lt;details&gt; quickly" />`,
		`</subagents>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(delegatedMsg, expectedDelegatedPrefix+"\n"), delegatedMsg)
	require.True(t, strings.HasSuffix(delegatedMsg, "\n</rules>\n</subfleet>"), delegatedMsg)
	require.NotContains(t, delegatedMsg, "<workflows>")

	// Assert workflow-only delegated startup message omits empty token and subagents sections.
	expectedWfOnlyPrefix := strings.Join([]string{
		`<subfleet>`,
		`<workflows>`,
		`<workflow id="feature" description="Feature flow &gt; baseline" />`,
		`</workflows>`,
		`<rules>`,
	}, "\n")
	require.True(t, strings.HasPrefix(wfOnlyMsg, expectedWfOnlyPrefix+"\n"), wfOnlyMsg)
	require.True(t, strings.HasSuffix(wfOnlyMsg, "\n</rules>\n</subfleet>"), wfOnlyMsg)
	require.NotContains(t, wfOnlyMsg, "<orchestrator_token>")
	require.NotContains(t, wfOnlyMsg, "<subagents>")

	// Assert each startup branch emits a distinct, non-empty <rules> block.
	mainRules := extractRulesBlock(t, mainMsg)
	delegatedRules := extractRulesBlock(t, delegatedMsg)
	wfOnlyRules := extractRulesBlock(t, wfOnlyMsg)
	require.NotEmpty(t, mainRules)
	require.NotEmpty(t, delegatedRules)
	require.NotEmpty(t, wfOnlyRules)
	require.NotEqual(t, mainRules, delegatedRules)
	require.NotEqual(t, delegatedRules, wfOnlyRules)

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

	// Act: format populated compaction restore message.
	restoreMsg := FormatRestore(operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		WorkflowRun:       run,
		Subagents:         &activeSubs,
	})

	// Assert restored message matches structured pseudo-XML without raw JSON.
	expectedRestore := strings.Join([]string{
		`<subfleet_restored reason="compaction">`,
		`<orchestrator_token>sfo_test_token</orchestrator_token>`,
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
		`<subagents>`,
		`<subagent session_id="sf-1" agent="analyst" status="running" ` +
			`description="Read-only &#34;overview&#34; &amp; layout &lt;check&gt;" />`,
		`<subagent session_id="sf-2" agent="coder" status="suspended" />`,
		`</subagents>`,
		`</subfleet_restored>`,
	}, "\n")
	require.Equal(t, expectedRestore, restoreMsg)

	// Arrange minimal restore response omitting all optional sections.
	minimalRestore := FormatRestore(operator.HookRestoreResponse{
		OrchestratorToken: nil,
		Subagents:         nil,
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

	// Assert minimal restore omits optional tags cleanly.
	expectedMinimal := strings.Join([]string{
		`<subfleet_restored reason="compaction">`,
		`<active_workflow run_id="run-min" workflow_id="task" revision="1" status="active">`,
		`<stage id="scope" final="false">`,
		`</stage>`,
		`</active_workflow>`,
		`</subfleet_restored>`,
	}, "\n")
	require.Equal(t, expectedMinimal, minimalRestore)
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
