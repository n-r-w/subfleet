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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestServiceWorkflowsDisabled verifies that all six workflow tools reject calls when workflows are disabled.
func TestServiceWorkflowsDisabled(t *testing.T) {
	t.Parallel()

	// Arrange a disabled workflow catalog.
	m := newTestMocks(t)
	creds := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_tok",
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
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
	standaloneCreds := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: mo.None[string](),
			Token:     "sfo_tok",
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
	}
	delegatedCreds := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: delegated.SessionID,
			Token:     "",
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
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
		previous := cat.Definitions["review"].Start()
		previous.ID = "run-1"
		previous.Revision = 3
		previous.Definition.ID = "original"
		wantRun, replaceErr := previous.Replace(cat.Definitions["review"], mo.Some("desc"))
		require.NoError(t, replaceErr)

		m.catalog.EXPECT().WorkflowCatalog().Return(cat).Times(1)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), standaloneCreds.Credentials).Return(standalone, nil)
		m.workflows.EXPECT().Activate(t.Context(), WorkflowCaller{
			CallID:   mo.None[string](),
			Identity: standalone,
			Resident: false,
		}, Activation{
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

		// Assert the successor is returned without recording a session event.
		require.NoError(t, err)
		assert.Equal(t, wantRun, got)
	})

	t.Run("external activation still requires resolution when cwd is omitted", func(t *testing.T) {
		t.Parallel()
		// Arrange an external caller without a bound workspace.
		m := newTestMocks(t)
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)
		m.orchestrators.EXPECT().VerifyOrchestrator(t.Context(), standaloneCreds.Credentials).Return(standalone, nil)
		m.workflows.EXPECT().Activate(t.Context(), WorkflowCaller{
			CallID:   mo.None[string](),
			Identity: standalone,
			Resident: false,
		}, Activation{
			Catalog:     cat,
			WorkflowID:  "review",
			CWD:         mo.Some(""),
			Description: mo.None[string](),
			Replace:     mo.None[Selection](),
		}).Return(workflow.Run{}, workflow.ErrWorkflowDirectory)

		// Act without supplying a directory.
		_, err := m.service.ActivateWorkflow(t.Context(), standaloneCreds, mcpcontroller.Activation{
			WorkflowID:  "review",
			CWD:         mo.None[string](),
			Description: mo.None[string](),
			Replace:     mo.None[mcpcontroller.Selection](),
		})

		// Assert omission cannot select a bound workspace.
		require.ErrorIs(t, err, workflow.ErrWorkflowDirectory)
	})

	t.Run("delegated replacement returns its successor and refuses a stale retry", func(t *testing.T) {
		t.Parallel()
		// Arrange a successful replacement and a second request with the stale revision.
		m := newTestMocks(t)
		previous := cat.Definitions["review"].Start()
		previous.Definition.ID = "original"
		selected := Selection{
			ID:       previous.ID,
			Revision: previous.Revision,
		}
		next, replaceErr := previous.Replace(cat.Definitions["review"], mo.None[string]())
		require.NoError(t, replaceErr)

		req := Activation{
			Catalog:     cat,
			WorkflowID:  "review",
			CWD:         mo.None[string](),
			Description: mo.None[string](),
			Replace:     mo.Some(selected),
		}
		input := mcpcontroller.Activation{
			WorkflowID:  req.WorkflowID,
			CWD:         req.CWD,
			Description: req.Description,
			Replace:     mo.Some(mcpcontroller.Selection(selected)),
		}
		m.catalog.EXPECT().WorkflowCatalog().Return(cat).Times(2)
		m.orchestrators.EXPECT().Identify(t.Context(), delegated.SessionID).Return(delegated, nil).Times(2)
		caller := WorkflowCaller{
			CallID:   mo.None[string](),
			Identity: delegated,
			Resident: true,
		}
		m.sessions.EXPECT().Resident(delegated.SessionID.MustGet()).Return(true).Times(2)
		m.workflows.EXPECT().Activate(t.Context(), caller, req).Return(next, nil)

		m.workflows.EXPECT().Activate(t.Context(), caller, req).Return(workflow.Run{}, workflow.ErrRevisionChanged)

		// Act by replacing the delegated run.
		got, err := m.service.ActivateWorkflow(t.Context(), delegatedCreds, input)
		// Assert the response selects the successor, not the journaled predecessor.
		require.NoError(t, err)
		assert.Equal(t, next, got)

		// Act by retrying the same replacement.
		_, err = m.service.ActivateWorkflow(t.Context(), delegatedCreds, input)
		// Assert the refusal is propagated without a second event.
		require.ErrorIs(t, err, workflow.ErrRevisionChanged)
	})

	t.Run("delegated caller uses Identify instead of VerifyOrchestrator", func(t *testing.T) {
		t.Parallel()
		// Arrange a delegated caller inspecting, finding, transitioning, and exiting a run.
		m := newTestMocks(t)
		now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		wantRun := cat.Definitions["review"].Start()
		wantRun.ID = "run-1"
		wantRun.Revision = 2
		transition := WorkflowTransition{
			Run:        wantRun,
			FirstVisit: true,
		}
		closed := wantRun
		require.NoError(t, closed.Exit("finished"))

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
		caller := WorkflowCaller{
			CallID:   mo.None[string](),
			Identity: delegated,
			Resident: true,
		}
		m.sessions.EXPECT().Resident(delegated.SessionID.MustGet()).Return(true).Times(2)
		m.workflows.EXPECT().Transition(t.Context(), caller, Move{
			Run: Selection{
				ID:       "run-1",
				Revision: 1,
			},
			To:     "done",
			Basis:  "verified",
			Ground: mo.Some("ok"),
		}).Return(transition, nil)

		m.workflows.EXPECT().Exit(t.Context(), caller, Selection{
			ID:       "run-1",
			Revision: 2,
		}, "finished").Return(closed, nil)

		// Act by finding the delegated workflow.
		candidates, err := m.service.FindWorkflows(t.Context(), delegatedCreds, "")
		// Assert the caller sees the matching candidate.
		require.NoError(t, err)
		assert.Equal(t, []mcpcontroller.Candidate{{
			ID:          "run-1",
			WorkflowID:  "review",
			StageID:     "inspect",
			CWD:         "/workspace",
			Description: "desc",
			UpdatedAt:   now,
		}}, candidates)

		// Act by inspecting the selected run.
		inspected, err := m.service.InspectWorkflow(t.Context(), delegatedCreds, "run-1")
		// Assert the read returns the run without recording a change.
		require.NoError(t, err)
		assert.Equal(t, wantRun, inspected)

		// Act by moving to a new stage.
		moved, first, err := m.service.TransitionWorkflow(t.Context(), delegatedCreds, mcpcontroller.Move{
			Run: mcpcontroller.Selection{
				ID:       "run-1",
				Revision: 1,
			},
			To:     "done",
			Basis:  "verified",
			Ground: mo.Some("ok"),
		})
		// Assert the first visit flag and run survive event delivery.
		require.NoError(t, err)
		assert.True(t, first)
		assert.Equal(t, wantRun, moved)

		// Act by exiting the run.
		exited, err := m.service.ExitWorkflow(
			t.Context(),
			delegatedCreds,
			mcpcontroller.Selection{
				ID:       "run-1",
				Revision: 2,
			},
			"finished",
		)
		// Assert the closed run is returned after its exit.
		require.NoError(t, err)
		assert.Equal(t, closed, exited)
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
		m.orchestrators.EXPECT().
			VerifyOrchestrator(t.Context(), standaloneCreds.Credentials).
			Return(delegation.Identity{}, storageErr)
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
		rejected := delegation.InvalidOrchestratorToken.WithDiagnostic("bad token")
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)
		m.orchestrators.EXPECT().
			VerifyOrchestrator(t.Context(), standaloneCreds.Credentials).
			Return(delegation.Identity{}, rejected)

		// Act by inspecting a run.
		_, err := m.service.InspectWorkflow(t.Context(), standaloneCreds, "run-1")

		// Assert that the rejection is returned directly without calling ReportIdentityFailure.
		require.ErrorIs(t, err, rejected)
	})
}
