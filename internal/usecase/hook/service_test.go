//go:build !integration

package hook

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

func testWorkflowCatalog() config.WorkflowCatalog {
	return config.WorkflowCatalog{
		Definitions: map[string]workflow.Definition{
			"analysis": {
				ID:          "analysis",
				Description: "Analyst initial workflow",
				Prompt:      mo.None[string](),
				Initial:     "",
				Stages:      nil,
				Order:       nil,
				Transitions: nil,
			},
			"extra": {
				ID:          "extra",
				Description: "Extra workflow",
				Prompt:      mo.None[string](),
				Initial:     "",
				Stages:      nil,
				Order:       nil,
				Transitions: nil,
			},
			"feature": {
				ID:          "feature",
				Description: "Feature workflow",
				Prompt:      mo.None[string](),
				Initial:     "",
				Stages:      nil,
				Order:       nil,
				Transitions: nil,
			},
		},
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: config.Grants{
				All:   true,
				Names: nil,
			},
		},
		Agents: map[string]config.Agent{
			"analyst": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: map[string]struct{}{"extractor": {}},
					},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"analysis": {}, "extra": {}},
					},
				},
				InitialWorkflow:  mo.Some("analysis"),
				Backend:          "pi",
				Description:      "Analyst role",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
			"wf-only": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents: config.Grants{},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"analysis": {}, "extra": {}},
					},
				},
				InitialWorkflow:  mo.Some("analysis"),
				Backend:          "pi",
				Description:      "Workflow-only role",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
			"initial-only": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents: config.Grants{},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"analysis": {}},
					},
				},
				InitialWorkflow:  mo.Some("analysis"),
				Backend:          "pi",
				Description:      "Initial-workflow-only role",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
	}
}

// TestSessionStartPermissionsAndErrors verifies startup initialization across main, delegated, and error cases.
func TestSessionStartPermissionsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("main chat initializes orchestrator and returns permitted catalogs", func(t *testing.T) {
		t.Parallel()

		// Arrange top-level orchestrator with both subagents and workflows allowed.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.None[string]()).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: true,
				Workflows: true,
				Init:      true,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: []Subagent{
				{Name: "analyst", Description: "Analyst role"},
			},
		}, nil)
		orchs.EXPECT().
			InitializeForStartup(gomock.Any(), mo.None[string](), mo.None[string]()).
			Return(Initialization{
				Token: "sfo_main",
				Actor: actor,
			}, nil)

		// Act: run SessionStart for main chat.
		got, err := svc.SessionStart(t.Context(), mo.None[string](), mo.None[string]())

		// Assert token, subagents, and all workflows are returned.
		require.NoError(t, err)
		require.Equal(t, "sfo_main", got.OrchestratorToken)
		require.Equal(t, []httpcontroller.HookSubagent{{Name: "analyst", Description: "Analyst role"}}, got.Subagents)
		require.Len(t, got.Workflows, 3)
	})

	t.Run("main chat without permissions skips initialization", func(t *testing.T) {
		t.Parallel()

		// Arrange top-level orchestrator with neither subagents nor workflows allowed.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.None[string]()).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "opaque",
			Access: ToolAccess{
				Subagents: false,
				Workflows: false,
				Init:      false,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: nil,
		}, nil)

		// Act request startup context without any tool permissions.
		got, err := svc.SessionStart(t.Context(), mo.None[string](), mo.None[string]())
		require.NoError(t, err)

		// Assert the operator still receives instructions without a token or catalogs.
		require.Equal(t, "opaque", got.OrchestratorInstructions)
		require.Empty(t, got.OrchestratorToken)
		require.Empty(t, got.Workflows)
		require.Empty(t, got.Subagents)
	})

	t.Run("delegated analyst omits initial_workflow and initializes orchestrator", func(t *testing.T) {
		t.Parallel()

		// Arrange delegated analyst with subagents, initial_workflow "analysis", and extra workflow "extra".
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		sid := mo.Some("sf-aaaaaaaaaaaaaaaaaaaaaaaaaa")
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               "analyst",
			Origin:              delegation.Origin{},
			SessionID:           sid,
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: true,
				Workflows: true,
				Init:      true,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: []Subagent{
				{Name: "extractor", Description: "Extractor role"},
			},
		}, nil)
		orchs.EXPECT().InitializeForStartup(gomock.Any(), sid, mo.None[string]()).Return(Initialization{
			Token: "sfo_analyst",
			Actor: actor,
		}, nil)

		// Act: run SessionStart for delegated analyst.
		got, err := svc.SessionStart(t.Context(), sid, mo.None[string]())

		// Assert initial_workflow is excluded while extra workflow and subagent are returned.
		require.NoError(t, err)
		require.Equal(t, "sfo_analyst", got.OrchestratorToken)
		require.Equal(
			t,
			[]httpcontroller.HookSubagent{{Name: "extractor", Description: "Extractor role"}},
			got.Subagents,
		)
		require.Equal(t, []httpcontroller.HookWorkflow{{ID: "extra", Description: "Extra workflow"}}, got.Workflows)
	})

	t.Run("delegated workflow-only role skips orchestrator init", func(t *testing.T) {
		t.Parallel()

		// Arrange delegated role with an extra workflow but no subagents.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		sid := mo.Some("sf-bbbbbbbbbbbbbbbbbbbbbbbbbb")
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               "wf-only",
			Origin:              delegation.Origin{},
			SessionID:           sid,
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: false,
				Workflows: true,
				Init:      false,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: nil,
		}, nil)

		// Act & Assert extra workflow is returned without issuing an orchestrator token.
		got, err := svc.SessionStart(t.Context(), sid, mo.None[string]())
		require.NoError(t, err)
		require.Empty(t, got.OrchestratorToken)
		require.Equal(t, []httpcontroller.HookWorkflow{{ID: "extra", Description: "Extra workflow"}}, got.Workflows)
	})

	t.Run("delegated role with only initial_workflow returns empty", func(t *testing.T) {
		t.Parallel()

		// Arrange delegated role whose only granted workflow is its initial_workflow.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		sid := mo.Some("sf-cccccccccccccccccccccccccc")
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               "initial-only",
			Origin:              delegation.Origin{},
			SessionID:           sid,
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: false,
				Workflows: true,
				Init:      false,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: nil,
		}, nil)

		// Act & Assert empty result with no orchestrator initialization.
		got, err := svc.SessionStart(t.Context(), sid, mo.None[string]())
		require.NoError(t, err)
		require.Equal(t, httpcontroller.HookSessionStartResult{}, got)
	})

	t.Run("identity and downstream errors propagate with classification", func(t *testing.T) {
		t.Parallel()

		// Arrange failing IdentifyForDiscovery.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		sid := mo.Some("sf-dddddddddddddddddddddddddd")
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(delegation.Identity{}, errors.New("unknown"))

		// Act & Assert forbidden error classification.
		_, err := svc.SessionStart(t.Context(), sid, mo.None[string]())
		require.ErrorIs(t, err, httpcontroller.ErrHookForbidden)

		// Arrange failing ListSubagents.
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.None[string](),
			Depth:               0,
		}
		listErr := errors.New("list failed")
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.None[string]()).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{}, listErr)

		_, err = svc.SessionStart(t.Context(), mo.None[string](), mo.None[string]())
		require.ErrorIs(t, err, listErr)

		// Arrange failing InitializeForStartup.
		initErr := errors.New("db write failed")
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.None[string]()).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: false,
				Workflows: true,
				Init:      true,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: nil,
		}, nil)
		orchs.EXPECT().
			InitializeForStartup(gomock.Any(), mo.None[string](), mo.None[string]()).
			Return(Initialization{}, initErr)

		_, err = svc.SessionStart(t.Context(), mo.None[string](), mo.None[string]())
		require.ErrorIs(t, err, initErr)
	})
}

// TestRestoreMainAndDelegated verifies compaction recovery for main chats and delegated sessions.
func TestRestoreMainAndDelegated(t *testing.T) {
	t.Parallel()

	activeRun := workflow.Run{
		ID:              "run-active",
		TaskDescription: "",
		Definition:      workflow.Definition{},
		Revision:        2,
		Status:          workflow.Active,
		Route:           []string{"plan"},
		Visited:         map[string]bool{"plan": true},
		LastGround:      mo.None[string](),
		LastBasis:       mo.None[string](),
		Reason:          mo.None[string](),
		Successor:       mo.None[string](),
		UpdatedAt:       time.Time{},
	}

	t.Run("main chat empty and invalid tokens return empty without error", func(t *testing.T) {
		t.Parallel()

		// Arrange mocks expecting only VerifyOrchestrator on non-empty invalid token.
		ctrl := gomock.NewController(t)
		svc := New(NewMockCatalog(ctrl), NewMockOrchestrators(ctrl), NewMockSessionStatus(ctrl), NewMockWorkflows(ctrl))

		// Act & Assert empty token short-circuits.
		got, err := svc.Restore(t.Context(), mo.None[string](), "")
		require.NoError(t, err)
		require.Equal(t, httpcontroller.HookRestoreResult{}, got)

		// Arrange invalid token rejection.
		orchs := NewMockOrchestrators(ctrl)
		svc2 := New(NewMockCatalog(ctrl), orchs, NewMockSessionStatus(ctrl), NewMockWorkflows(ctrl))
		orchs.EXPECT().VerifyOrchestrator(gomock.Any(), delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_stale",
		}).Return(delegation.Identity{}, delegation.InvalidOrchestratorToken.WithDiagnostic("invalid token"))

		// Act & Assert stale token returns empty without error.
		got, err = svc2.Restore(t.Context(), mo.None[string](), "sfo_stale")
		require.NoError(t, err)
		require.Equal(t, httpcontroller.HookRestoreResult{}, got)

		// Arrange a storage error during verification.
		storageErr := errors.New("restore write failed")
		orchs.EXPECT().VerifyOrchestrator(t.Context(), delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_valid",
		}).Return(delegation.Identity{}, storageErr)
		// Act
		_, err = svc2.Restore(t.Context(), mo.None[string](), "sfo_valid")
		// Assert the write error is not silently treated as a stale credential.
		require.ErrorIs(t, err, storageErr)
	})

	t.Run("main chat restores active run, catalogs, and filters error subagents", func(t *testing.T) {
		t.Parallel()

		// Arrange verified main orchestrator with one active run, catalogs, and mixed-status child sessions.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		creds := delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_valid",
		}
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.Some("orch-1"),
			Depth:               0,
		}
		orchs.EXPECT().VerifyOrchestrator(gomock.Any(), creds).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: true,
				Workflows: true,
				Init:      true,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: []Subagent{
				{Name: "analyst", Description: "Analyst role"},
				{Name: "coder", Description: "Coder role"},
			},
		}, nil)
		wfs.EXPECT().FindActiveRuns(gomock.Any(), actor, "").Return([]Candidate{
			{
				ID:          "run-active",
				WorkflowID:  "feature",
				StageID:     "plan",
				CWD:         "",
				Description: "",
				UpdatedAt:   time.Time{},
			},
		}, nil)
		wfs.EXPECT().Inspect(gomock.Any(), actor, "run-active").Return(activeRun, nil)
		runningState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-1",
			Status:        execution.Running,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   true,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		suspendedState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-2",
			Status:        execution.Suspended,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   false,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		failedState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-3",
			Status:        execution.Error,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   false,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		statusSvc.EXPECT().Status(gomock.Any(), "orch-1", "").Return([]delegation.View{
			{
				Delivered: false, CandidateDelivered: false,
				ResultAttempt: mo.None[int64](),

				State:       runningState,
				LocalID:     "s1",
				Agent:       "analyst",
				Description: "running task",
			},
			{
				Delivered: false, CandidateDelivered: false,
				ResultAttempt: mo.None[int64](),

				State:       suspendedState,
				LocalID:     "s2",
				Agent:       "coder",
				Description: "suspended task",
			},
			{
				Delivered: false, CandidateDelivered: false,
				ResultAttempt: mo.None[int64](),

				State:       failedState,
				LocalID:     "s3",
				Agent:       "extractor",
				Description: "failed task",
			},
		}, nil)

		// Act: restore main chat state.
		got, err := svc.Restore(t.Context(), mo.None[string](), "sfo_valid")

		// Assert token, catalogs, active run, and only non-error sessions are restored.
		require.NoError(t, err)
		require.Equal(t, "sfo_valid", got.OrchestratorToken)
		require.Len(t, got.Workflows, 3)
		require.Equal(t, []httpcontroller.HookSubagent{
			{Name: "analyst", Description: "Analyst role"},
			{Name: "coder", Description: "Coder role"},
		}, got.Subagents)
		require.True(t, got.WorkflowRun.IsPresent())
		require.Equal(t, "run-active", got.WorkflowRun.MustGet().ID)
		require.Equal(t, []httpcontroller.HookSubagentStatus{
			{SessionID: "s1", Agent: "analyst", Status: "running", Description: "running task"},
			{SessionID: "s2", Agent: "coder", Status: "suspended", Description: "suspended task"},
		}, got.Sessions)
	})

	t.Run("main chat restores catalogs when no active run or sessions exist", func(t *testing.T) {
		t.Parallel()

		// Arrange verified main orchestrator with no active run and no child sessions.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		creds := delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_idle",
		}
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.Some("orch-idle"),
			Depth:               0,
		}
		orchs.EXPECT().VerifyOrchestrator(gomock.Any(), creds).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: true,
				Workflows: true,
				Init:      true,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: []Subagent{
				{Name: "analyst", Description: "Analyst role"},
			},
		}, nil)
		wfs.EXPECT().FindActiveRuns(gomock.Any(), actor, "").Return(nil, nil)
		statusSvc.EXPECT().Status(gomock.Any(), "orch-idle", "").Return(nil, nil)

		// Act: restore idle main chat state.
		got, err := svc.Restore(t.Context(), mo.None[string](), "sfo_idle")

		// Assert token and catalogs are restored without active workflow or sessions.
		require.NoError(t, err)
		require.Equal(t, "sfo_idle", got.OrchestratorToken)
		require.Len(t, got.Workflows, 3)
		require.Equal(t, []httpcontroller.HookSubagent{{Name: "analyst", Description: "Analyst role"}}, got.Subagents)
		require.False(t, got.WorkflowRun.IsPresent())
		require.Empty(t, got.Sessions)
	})

	t.Run(
		"delegated restore returns catalogs excluding initial_workflow, workflow, and optional token",
		func(t *testing.T) {
			t.Parallel()

			// Arrange delegated analyst with an active workflow run and an invalid saved token.
			ctrl := gomock.NewController(t)
			cat := NewMockCatalog(ctrl)
			orchs := NewMockOrchestrators(ctrl)
			statusSvc := NewMockSessionStatus(ctrl)
			wfs := NewMockWorkflows(ctrl)
			svc := New(cat, orchs, statusSvc, wfs)

			sid := mo.Some("sf-eeeeeeeeeeeeeeeeeeeeeeeeee")
			actor := delegation.Identity{
				ManagedRootID:       mo.None[string](),
				RootProjectKey:      "",
				RootProjectExcluded: false,
				Agent:               "analyst",
				Origin:              delegation.Origin{},
				SessionID:           sid,
				OrchestratorID:      mo.None[string](),
				Depth:               1,
			}
			orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
			cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
				OrchestratorInstructions: "",
				Access: ToolAccess{
					Subagents: true,
					Workflows: true,
					Init:      true,
				},
				Workflows: testWorkflowCatalog(),
				Subagents: []Subagent{
					{Name: "extractor", Description: "Extractor role"},
				},
			}, nil)
			wfs.EXPECT().FindActiveRuns(gomock.Any(), actor, "").Return([]Candidate{
				{
					ID:          "run-active",
					WorkflowID:  "analysis",
					StageID:     "plan",
					CWD:         "",
					Description: "",
					UpdatedAt:   time.Time{},
				},
			}, nil)
			wfs.EXPECT().Inspect(gomock.Any(), actor, "run-active").Return(activeRun, nil)
			orchs.EXPECT().VerifyOrchestrator(gomock.Any(), delegation.Credentials{
				SessionID: sid,
				Token:     "sfo_bad",
			}).Return(delegation.Identity{}, delegation.InvalidOrchestratorToken.WithDiagnostic("stale"))

			// Act: restore delegated state.
			got, err := svc.Restore(t.Context(), sid, "sfo_bad")

			// Assert catalogs (omitting initial_workflow) and active workflow are restored while invalid token is omitted.
			require.NoError(t, err)
			require.Empty(t, got.OrchestratorToken)
			require.Equal(t, []httpcontroller.HookWorkflow{{ID: "extra", Description: "Extra workflow"}}, got.Workflows)
			require.Equal(
				t,
				[]httpcontroller.HookSubagent{{Name: "extractor", Description: "Extractor role"}},
				got.Subagents,
			)
			require.True(t, got.WorkflowRun.IsPresent())
			require.Empty(t, got.Sessions)

			// Arrange delegated restore with a valid token so owner-scoped child sessions are restored.
			verified := actor
			verified.OrchestratorID = mo.Some("orch-del")
			orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
			cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
				OrchestratorInstructions: "",
				Access: ToolAccess{
					Subagents: true,
					Workflows: true,
					Init:      true,
				},
				Workflows: testWorkflowCatalog(),
				Subagents: []Subagent{
					{Name: "extractor", Description: "Extractor role"},
				},
			}, nil)
			wfs.EXPECT().FindActiveRuns(gomock.Any(), actor, "").Return(nil, nil)
			orchs.EXPECT().VerifyOrchestrator(gomock.Any(), delegation.Credentials{
				SessionID: sid,
				Token:     "sfo_del",
			}).Return(verified, nil)
			childState := execution.State{
				StoppedBy:     mo.None[string](),
				CandidateStop: mo.None[string](),
				ID:            "sf-child",
				Status:        execution.Running,
				Version: execution.Version{
					Revision:  1,
					AttemptID: 1,
				},
				Attempt:      execution.Acknowledged,
				LastSeq:      1,
				HasRuntime:   true,
				Outcome:      mo.None[execution.Outcome](),
				Response:     mo.None[string](),
				Failure:      mo.None[execution.FailureError](),
				ContextUsage: mo.None[execution.ContextUsage](),
				SessionUsage: mo.None[execution.SessionUsage](),
			}
			statusSvc.EXPECT().Status(gomock.Any(), "orch-del", "").Return([]delegation.View{
				{
					Delivered: false, CandidateDelivered: false,
					ResultAttempt: mo.None[int64](),

					State:       childState,
					LocalID:     "c1",
					Agent:       "extractor",
					Description: "child task",
				},
			}, nil)
			got, err = svc.Restore(t.Context(), sid, "sfo_del")
			require.NoError(t, err)
			require.Equal(t, "sfo_del", got.OrchestratorToken)
			require.Equal(t, []httpcontroller.HookSubagentStatus{
				{SessionID: "c1", Agent: "extractor", Status: "running", Description: "child task"},
			}, got.Sessions)

			// Arrange unknown delegated session returning ErrHookForbidden.
			orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(delegation.Identity{}, errors.New("missing"))
			_, err = svc.Restore(t.Context(), sid, "")
			require.ErrorIs(t, err, httpcontroller.ErrHookForbidden)
		},
	)

	t.Run("delegated role without permissions returns empty restore", func(t *testing.T) {
		t.Parallel()

		// Arrange leaf extractor role with no workflow/subagent permissions, no active run, and no token.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		sid := mo.Some("sf-ffffffffffffffffffffffffff")
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               "extractor",
			Origin:              delegation.Origin{},
			SessionID:           sid,
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}
		orchs.EXPECT().IdentifyForDiscovery(gomock.Any(), sid).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{
			OrchestratorInstructions: "",
			Access: ToolAccess{
				Subagents: false,
				Workflows: false,
				Init:      false,
			},
			Workflows: testWorkflowCatalog(),
			Subagents: nil,
		}, nil)
		wfs.EXPECT().FindActiveRuns(gomock.Any(), actor, "").Return(nil, nil)

		// Act: restore leaf role state.
		got, err := svc.Restore(t.Context(), sid, "")

		// Assert completely empty restore result so the hook emits {}.
		require.NoError(t, err)
		require.Equal(t, httpcontroller.HookRestoreResult{}, got)
	})

	t.Run("restore propagates ListSubagents error", func(t *testing.T) {
		t.Parallel()

		// Arrange failing ListSubagents on main chat restore.
		ctrl := gomock.NewController(t)
		cat := NewMockCatalog(ctrl)
		orchs := NewMockOrchestrators(ctrl)
		statusSvc := NewMockSessionStatus(ctrl)
		wfs := NewMockWorkflows(ctrl)
		svc := New(cat, orchs, statusSvc, wfs)

		creds := delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_err",
		}
		actor := delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.Some("orch-err"),
			Depth:               0,
		}
		listErr := errors.New("subagent catalog failed")
		orchs.EXPECT().VerifyOrchestrator(gomock.Any(), creds).Return(actor, nil)
		cat.EXPECT().StartupCatalog(gomock.Any(), actor).Return(CatalogSnapshot{}, listErr)

		// Act & Assert error propagation.
		_, err := svc.Restore(t.Context(), mo.None[string](), "sfo_err")
		require.ErrorIs(t, err, listErr)
	})
}
