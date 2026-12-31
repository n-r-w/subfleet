//go:build !integration

package workbench

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestWorkflowOptionsProbeFree checks WorkflowOptions reads only catalog publication without directory scans or probes.
func TestWorkflowOptionsProbeFree(t *testing.T) {
	t.Parallel()

	// Arrange a workbench service with strict mocks that forbid directory, inspection, or execution calls.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalog(ctrl)
	dirs := NewMockDirectories(ctrl)
	reads := NewMockInspection(ctrl)
	exec := NewMockExecution(ctrl)
	catalog.EXPECT().LaunchOptions().Return(LaunchOptions{
		Names:     []string{"codex"},
		Workflows: []string{"coding", "review"},
		WorkflowOptions: []WorkflowOption{
			{ID: "coding", Description: "Implement assigned changes"},
			{ID: "review", Description: "Assess pull requests"},
		},
		Revision: "rev-wf",
	})
	svc := New(catalog, dirs, reads, exec, nil, nil)

	// Act by reading workflow options.
	got, err := svc.WorkflowOptions(t.Context())

	// Assert descriptions and revision are returned with zero probes or directory scans.
	require.NoError(t, err)
	require.Equal(t, web.WorkflowOptions{
		Revision: "rev-wf",
		Workflows: []web.WorkflowOption{
			{ID: "coding", Description: "Implement assigned changes"},
			{ID: "review", Description: "Assess pull requests"},
		},
	}, got)
}

// TestLaunchOptionsAndResolveWorkspaceProjectDescriptions checks orchestrator catalogs and workflow options mapping.
func TestLaunchOptionsAndResolveWorkspaceProjectDescriptions(t *testing.T) {
	t.Parallel()

	// Arrange catalog, directory, inspection, and execution mocks.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalog(ctrl)
	dirs := NewMockDirectories(ctrl)
	reads := NewMockInspection(ctrl)
	exec := NewMockExecution(ctrl)
	updatedAt := time.UnixMilli(123456).UTC()
	reads.EXPECT().KnownDirectories(gomock.Any()).Return([]string{"/repo"}, nil)
	dirs.EXPECT().FilterExistingDirectories(gomock.Any(), []string{"/repo"}).Return([]string{"/repo"})
	exec.EXPECT().LaunchCatalog(gomock.Any()).Return(LaunchCatalog{
		Revision:        "rev-1",
		Workflows:       []string{"coding"},
		WorkflowOptions: []WorkflowOption{{ID: "coding", Description: "Write code"}},
		Orchestrators: []LaunchOrchestrator{
			{
				Name: "codex",
				Catalog: chat.CatalogSnapshot{
					Models:     []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
					Images:     nil,
					ImageKnown: true,
				},
				DefaultSelection: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				ConfiguredSelection: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				CanRefreshModels: true,
				CatalogUpdatedAt: mo.Some(updatedAt),
			},
		},
	}, nil)
	catalog.EXPECT().LaunchOptions().Return(LaunchOptions{
		Names:           []string{"codex"},
		Workflows:       []string{"coding"},
		WorkflowOptions: []WorkflowOption{{ID: "coding", Description: "Write code"}},
		Revision:        "rev-1",
	})
	dirs.EXPECT().ResolveWorkingDirectory("/repo").Return("/repo", nil)
	svc := New(catalog, dirs, reads, exec, nil, nil)

	// Act by loading launch options and resolving a workspace.
	opts, err := svc.LaunchOptions(t.Context())
	require.NoError(t, err)
	res, err := svc.ResolveWorkspace(t.Context(), web.Workspace{
		CWD:           "/repo",
		Configuration: "codex",
		Revision:      "rev-1",
		WorktreeID:    mo.None[string](),
	})

	// Assert both responses carry structured workflow descriptions and orchestrator metadata.
	require.NoError(t, err)
	require.Equal(t, []string{"codex"}, opts.Configurations)
	require.Len(t, opts.Orchestrators, 1)
	require.Equal(t, "codex", opts.Orchestrators[0].Name)
	require.Equal(t, []web.WorkflowOption{{ID: "coding", Description: "Write code"}}, opts.WorkflowOptions)
	require.Equal(t, []web.WorkflowOption{{ID: "coding", Description: "Write code"}}, res.WorkflowOptions)
}

// TestCreateTaskLaunchOverrideAndIntentDigest checks override forwarding and intent digesting.
func TestCreateTaskLaunchOverrideAndIntentDigest(t *testing.T) {
	t.Parallel()

	// Arrange identical Create commands with no override vs explicit model/thinking overrides.
	baseCmd := web.Command{
		ID:     "op-1",
		Kind:   chat.Create,
		Target: "",
		Workspace: web.Workspace{
			CWD:           "/repo",
			Configuration: "codex",
			Revision:      "rev-1",
			WorktreeID:    mo.None[string](),
		},
		PhysicalCWD: "/repo",
		Request:     chat.Request{},
	}
	overrideA := baseCmd
	overrideA.Choice = chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}
	overrideB := baseCmd
	overrideB.Choice = chat.Selection{
		Model:    "gpt-5.4-mini",
		Thinking: "medium",
	}

	// Assert explicit override changes intent digest while no-override stays distinct and deterministic.
	baseIntent := intent(baseCmd)
	intentA := intent(overrideA)
	intentB := intent(overrideB)
	require.NotEqual(t, baseIntent.Digest, intentA.Digest)
	require.NotEqual(t, intentA.Digest, intentB.Digest)

	// Arrange workbench mocks for executing a valid Create with LaunchOverride.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalog(ctrl)
	dirs := NewMockDirectories(ctrl)
	reads := NewMockInspection(ctrl)
	exec := NewMockExecution(ctrl)
	workspaces := NewMockWorkspaces(ctrl)
	svc := New(catalog, dirs, reads, exec, nil, workspaces)

	// Act by executing a valid Create with LaunchOverride.
	reads.EXPECT().ReadReceipt(gomock.Any(), "op-1").Return(chat.Intent{}, chat.Receipt{}, nil)
	catalog.EXPECT().LaunchOptions().Return(LaunchOptions{
		Names:           []string{"codex"},
		Workflows:       nil,
		WorkflowOptions: nil,
		Revision:        "rev-1",
	})
	dirs.EXPECT().ResolveWorkingDirectory("/repo").Return("/repo", nil)
	var project workspace.Project
	project.Key, project.Name, project.RootPath = "/repo", "repo", "/repo"
	workspaces.EXPECT().LaunchProject(gomock.Any(), "/repo").Return(project, nil)
	exec.EXPECT().CreateChat(gomock.Any(), intentA, gomock.Any()).DoAndReturn(
		func(_ any, _ chat.Intent, in Create) (chat.Receipt, error) {
			require.Equal(t, mo.Some(chat.Selection{
				Model:    "gpt-5.4",
				Thinking: "high",
			}), in.LaunchOverride)
			var receipt chat.Receipt
			receipt.OperationID, receipt.TaskID = "op-1", "orch-1"
			return receipt, nil
		},
	)
	receipt, err := svc.Execute(t.Context(), overrideA)

	// Assert LaunchOverride reached execution with the override-aware intent digest.
	require.NoError(t, err)
	require.Equal(t, "orch-1", receipt.TaskID)
}

// TestRefreshErrorTranslation maps execution refresh errors onto web controller contract errors.
func TestRefreshErrorTranslation(t *testing.T) {
	t.Parallel()

	// Arrange mock execution returning each refresh error category.
	ctrl := gomock.NewController(t)
	exec := NewMockExecution(ctrl)
	svc := New(nil, nil, nil, exec, nil, nil)

	exec.EXPECT().
		RefreshOrchestrator(gomock.Any(), "missing", "rev").
		Return(LaunchOrchestrator{}, ErrUnknownOrchestrator)
	exec.EXPECT().RefreshOrchestrator(gomock.Any(), "gen", "rev").Return(LaunchOrchestrator{}, InvalidError{
		Cause: errors.New("unsupported"),
		Field: "configuration",
	})
	exec.EXPECT().RefreshOrchestrator(gomock.Any(), "codex", "stale").Return(LaunchOrchestrator{}, ConflictError{
		Cause:   errors.New("stale"),
		Field:   "revision",
		Current: mo.None[chat.State](),
	})
	exec.EXPECT().RefreshOrchestrator(gomock.Any(), "codex", "rev").Return(LaunchOrchestrator{}, UpstreamError{
		Cause: errors.New("cli failed"),
	})
	exec.EXPECT().RefreshChatModels(gomock.Any(), "absent").Return(chat.State{}, false, chat.ErrUnknown)

	// Act and assert each translated error matches the web controller contract.
	_, err := svc.RefreshOrchestrator(t.Context(), "missing", "rev")
	require.ErrorIs(t, err, web.ErrUnknownOrchestrator)

	_, err = svc.RefreshOrchestrator(t.Context(), "gen", "rev")
	cmdErr, ok := errors.AsType[web.CommandError](err)
	require.True(t, ok)
	require.False(t, cmdErr.Conflict)

	_, err = svc.RefreshOrchestrator(t.Context(), "codex", "stale")
	cmdErr, ok = errors.AsType[web.CommandError](err)
	require.True(t, ok)
	require.True(t, cmdErr.Conflict)

	_, err = svc.RefreshOrchestrator(t.Context(), "codex", "rev")
	upErr, ok := errors.AsType[web.UpstreamError](err)
	require.True(t, ok)
	require.EqualError(t, upErr, "cli failed")

	_, _, err = svc.RefreshChatModels(t.Context(), "absent")
	require.ErrorIs(t, err, web.ErrUnknownTask)
}
