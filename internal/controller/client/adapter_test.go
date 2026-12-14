//go:build !integration

package client

import (
	"bytes"
	"context"
	"errors"
	"io"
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

// TestFormatSessionStartAndRestore verifies structured values emitted for startup and compaction recovery.
func TestFormatSessionStartAndRestore(t *testing.T) {
	t.Parallel()

	// Arrange empty responses.
	require.Empty(t, FormatSessionStart(false, operator.HookSessionStartResponse{}))
	require.Empty(t, FormatRestore(operator.HookRestoreResponse{}))

	// Arrange populated startup response.
	tok := "sfo_test_token"
	subs := []operator.HookSubagent{{Name: "extractor", Description: "Extract facts"}}
	wfs := []operator.HookWorkflow{{Id: "feature", Description: "Feature flow"}}
	startResp := operator.HookSessionStartResponse{
		OrchestratorToken: &tok,
		Subagents:         &subs,
		Workflows:         &wfs,
	}

	// Act & Assert startup formatting includes token, workflow ID, and subagent name.
	mainMsg := FormatSessionStart(false, startResp)
	require.Contains(t, mainMsg, tok)
	require.Contains(t, mainMsg, "feature")
	require.Contains(t, mainMsg, "extractor")

	delegatedMsg := FormatSessionStart(true, startResp)
	require.Contains(t, delegatedMsg, tok)
	require.Contains(t, delegatedMsg, "extractor")

	wfOnlyMsg := FormatSessionStart(true, operator.HookSessionStartResponse{
		OrchestratorToken: nil,
		Subagents:         nil,
		Workflows:         &wfs,
	})
	require.Contains(t, wfOnlyMsg, "feature")

	// Arrange populated restore response.
	sp := "shared instructions"
	goal := "implement"
	prompt := "write code"
	run := &operator.HookWorkflowRun{
		RunId:        "run-1",
		WorkflowId:   "feature",
		Revision:     3,
		Status:       "active",
		SharedPrompt: &sp,
		Guidance:     nil,
		Stage: operator.HookWorkflowStage{
			Id:     "build",
			Goal:   &goal,
			Prompt: &prompt,
			Final:  false,
			Transitions: []operator.HookWorkflowEdge{
				{
					To:   "verify",
					Type: "advance",
					Grounds: []operator.HookWorkflowGround{
						{Id: "done", When: "code compiles"},
					},
				},
			},
		},
	}
	activeSubs := []operator.HookSubagentStatus{
		{
			SessionId:   "s-1",
			Agent:       "coder",
			Status:      "running",
			Description: nil,
		},
	}
	restoreMsg := FormatRestore(operator.HookRestoreResponse{
		OrchestratorToken: &tok,
		WorkflowRun:       run,
		Subagents:         &activeSubs,
	})

	// Assert restored message includes token, workflow inspect fields, and subagent status.
	require.Contains(t, restoreMsg, tok)
	require.Contains(t, restoreMsg, "run-1")
	require.Contains(t, restoreMsg, "shared instructions")
	require.Contains(t, restoreMsg, "write code")
	require.Contains(t, restoreMsg, "s-1")
	require.Contains(t, restoreMsg, "coder")
	require.Contains(t, restoreMsg, "running")
}
