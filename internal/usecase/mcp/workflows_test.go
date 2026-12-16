//go:build !integration

package mcp

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestServiceWorkflowsDisabled verifies that all six workflow tools reject calls when workflows are disabled.
func TestServiceWorkflowsDisabled(t *testing.T) {
	t.Parallel()

	// Arrange a disabled workflow catalog.
	m := newTestMocks(t)
	creds := session.Credentials{
		SessionID: mo.None[string](),
		Token:     "sfo_tok",
	}
	m.catalog.EXPECT().WorkflowCatalog().Return(testWorkflowCatalog(false)).Times(6)

	// Act across all six workflow operations.
	_, errList := m.service.ListWorkflows(t.Context(), mo.None[string]())
	_, errActivate := m.service.ActivateWorkflow(t.Context(), creds, mcpcontroller.Activation{
		WorkflowID:  "review",
		CWD:         mo.None[string](),
		Description: mo.None[string](),
		Replace:     mo.None[mcpcontroller.Selection](),
	})
	_, errFind := m.service.FindWorkflows(t.Context(), creds, "/workspace")
	_, errInspect := m.service.InspectWorkflow(t.Context(), creds, "run-1")
	_, _, errTransition := m.service.TransitionWorkflow(t.Context(), creds, mcpcontroller.Move{})
	_, errExit := m.service.ExitWorkflow(t.Context(), creds, mcpcontroller.Selection{
		ID:       "run-1",
		Revision: 1,
	}, "done")

	// Assert that every operation returns workflow.ErrWorkflowsUnavailable without calling auth or workflows.
	require.ErrorIs(t, errList, workflow.ErrWorkflowsUnavailable)
	require.ErrorIs(t, errActivate, workflow.ErrWorkflowsUnavailable)
	require.ErrorIs(t, errFind, workflow.ErrWorkflowsUnavailable)
	require.ErrorIs(t, errInspect, workflow.ErrWorkflowsUnavailable)
	require.ErrorIs(t, errTransition, workflow.ErrWorkflowsUnavailable)
	require.ErrorIs(t, errExit, workflow.ErrWorkflowsUnavailable)
}

// TestServiceWorkflowOperations verifies single-snapshot catalog use, auth branching, and delegation.
func TestServiceWorkflowOperations(t *testing.T) {
	t.Parallel()

	cat := testWorkflowCatalog(true)
	standalone := testStandaloneActor()
	delegated := testDelegatedActor()
	standaloneCreds := session.Credentials{
		SessionID: mo.None[string](),
		Token:     "sfo_tok",
	}
	delegatedCreds := session.Credentials{
		SessionID: delegated.SessionID,
		Token:     "",
	}

	t.Run("list workflows uses single catalog snapshot", func(t *testing.T) {
		t.Parallel()
		// Arrange one enabled catalog snapshot and caller identity.
		m := newTestMocks(t)
		m.catalog.EXPECT().WorkflowCatalog().Return(cat).Times(1)
		m.orchestrators.EXPECT().Identify(t.Context(), mo.None[string]()).Return(standalone, nil)

		// Act by listing workflows.
		defs, err := m.service.ListWorkflows(t.Context(), mo.None[string]())

		// Assert permitted definitions are returned from the single snapshot.
		require.NoError(t, err)
		assert.Equal(t, cat.List(standalone.Agent), defs)
	})

	t.Run("activate workflow passes same catalog snapshot and maps replacement", func(t *testing.T) {
		t.Parallel()
		// Arrange standalone verification and workflow activation expectation.
		m := newTestMocks(t)
		wantRun := workflow.Run{
			ID:         "run-2",
			Definition: workflow.Definition{},
			Status:     workflow.Active,
			Revision:   1,
			Route:      nil,
			Visited:    nil,
			LastGround: mo.None[string](),
			LastBasis:  mo.None[string](),
			Reason:     mo.None[string](),
			Successor:  mo.None[string](),
			UpdatedAt:  time.Time{},
		}
		m.catalog.EXPECT().WorkflowCatalog().Return(cat).Times(1)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), standaloneCreds).Return(standalone, nil)
		m.workflows.EXPECT().Activate(t.Context(), standalone, Activation{
			Catalog:     cat,
			WorkflowID:  "review",
			CWD:         mo.Some("/workspace"),
			Description: mo.Some("desc"),
			Replace: mo.Some(Selection{
				ID:       "run-1",
				Revision: 3,
			}),
		}).Return(wantRun, nil)

		// Act by activating a replacement run.
		got, err := m.service.ActivateWorkflow(t.Context(), standaloneCreds, mcpcontroller.Activation{
			WorkflowID:  "review",
			CWD:         mo.Some("/workspace"),
			Description: mo.Some("desc"),
			Replace: mo.Some(mcpcontroller.Selection{
				ID:       "run-1",
				Revision: 3,
			}),
		})

		// Assert the activated run is returned.
		require.NoError(t, err)
		assert.Equal(t, wantRun, got)
	})

	t.Run("delegated caller uses Identify instead of VerifyOrchestrator", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated caller inspecting, finding, transitioning, and exiting a run.
		m := newTestMocks(t)
		now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		wantRun := workflow.Run{
			ID:         "run-1",
			Definition: workflow.Definition{},
			Status:     workflow.Active,
			Revision:   2,
			Route:      nil,
			Visited:    nil,
			LastGround: mo.None[string](),
			LastBasis:  mo.None[string](),
			Reason:     mo.None[string](),
			Successor:  mo.None[string](),
			UpdatedAt:  time.Time{},
		}
		m.catalog.EXPECT().WorkflowCatalog().Return(cat).Times(4)
		m.orchestrators.EXPECT().Identify(t.Context(), delegated.SessionID).Return(delegated, nil).Times(4)
		m.workflows.EXPECT().Find(t.Context(), delegated, "").Return([]Candidate{{
			ID:          "run-1",
			WorkflowID:  "review",
			StageID:     "inspect",
			CWD:         "/workspace",
			Description: "desc",
			UpdatedAt:   now,
		}}, nil)
		m.workflows.EXPECT().Inspect(t.Context(), delegated, "run-1").Return(wantRun, nil)
		m.workflows.EXPECT().Transition(t.Context(), delegated, Move{
			Run: Selection{
				ID:       "run-1",
				Revision: 1,
			},
			To:     "done",
			Basis:  "verified",
			Ground: mo.Some("ok"),
		}).Return(wantRun, true, nil)
		m.workflows.EXPECT().Exit(t.Context(), delegated, Selection{
			ID:       "run-1",
			Revision: 2,
		}, "finished").
			Return(wantRun, nil)

		// Act across delegated workflow operations.
		candidates, err := m.service.FindWorkflows(t.Context(), delegatedCreds, "")
		require.NoError(t, err)
		assert.Equal(t, []mcpcontroller.Candidate{{
			ID:          "run-1",
			WorkflowID:  "review",
			StageID:     "inspect",
			CWD:         "/workspace",
			Description: "desc",
			UpdatedAt:   now,
		}}, candidates)

		inspected, err := m.service.InspectWorkflow(t.Context(), delegatedCreds, "run-1")
		require.NoError(t, err)
		assert.Equal(t, wantRun, inspected)

		moved, first, err := m.service.TransitionWorkflow(t.Context(), delegatedCreds, mcpcontroller.Move{
			Run: mcpcontroller.Selection{
				ID:       "run-1",
				Revision: 1,
			},
			To:     "done",
			Basis:  "verified",
			Ground: mo.Some("ok"),
		})
		require.NoError(t, err)
		assert.True(t, first)
		assert.Equal(t, wantRun, moved)

		exited, err := m.service.ExitWorkflow(
			t.Context(),
			delegatedCreds,
			mcpcontroller.Selection{
				ID:       "run-1",
				Revision: 2,
			},
			"finished",
		)
		require.NoError(t, err)
		assert.Equal(t, wantRun, exited)
	})

	t.Run("standalone verification failure reports non-rejection errors via workflows", func(t *testing.T) {
		t.Parallel()
		// Arrange a storage failure during VerifyOrchestrator.
		m := newTestMocks(t)
		storageErr := errors.New("db closed")
		reported := workflow.OperationError{
			Reason:  workflow.ErrWorkflowAccess,
			Cause:   storageErr,
			Current: mo.None[workflow.Run](),
		}
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), standaloneCreds).Return(session.Identity{}, storageErr)
		m.workflows.EXPECT().ReportIdentityFailure(t.Context(), storageErr).Return(reported)

		// Act by inspecting a run.
		_, err := m.service.InspectWorkflow(t.Context(), standaloneCreds, "run-1")

		// Assert that the reported workflow error is returned.
		require.ErrorIs(t, err, workflow.ErrWorkflowAccess)
		require.ErrorIs(t, err, storageErr)
	})

	t.Run("standalone verification rejection bypasses ReportIdentityFailure", func(t *testing.T) {
		t.Parallel()
		// Arrange an invalid token rejection during VerifyOrchestrator.
		m := newTestMocks(t)
		rejected := session.InvalidOrchestratorToken.WithDiagnostic("bad token")
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), standaloneCreds).Return(session.Identity{}, rejected)

		// Act by inspecting a run.
		_, err := m.service.InspectWorkflow(t.Context(), standaloneCreds, "run-1")

		// Assert that the rejection is returned directly without calling ReportIdentityFailure.
		require.ErrorIs(t, err, rejected)
	})
}
