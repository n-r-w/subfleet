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
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestServiceToolAccess verifies discovery caller resolution and tool access mapping.
func TestServiceToolAccess(t *testing.T) {
	t.Parallel()

	t.Run("maps catalog tool access", func(t *testing.T) {
		t.Parallel()
		// Arrange a verified role with discovery grants and a configured ceiling.
		m := newTestMocks(t)
		actor := testStandaloneActor()
		actor.Agent = "coder"
		actor.SessionID = mo.Some("sf-1")
		policy := delegation.NewWaitPolicy(mo.Some(300 * time.Second))
		m.orchestrators.EXPECT().IdentifyForDiscovery(t.Context(), actor.SessionID).Return(actor, nil)
		m.catalog.EXPECT().ToolAccess(actor).Return(ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  policy,
			Subagents:   true,
			Workflows:   true,
			Init:        true,
		})

		// Act by requesting MCP tool access for the caller.
		got, err := m.service.ToolAccess(t.Context(), actor.SessionID, mo.None[delegation.ManagedBinding]())

		// Assert that the grants and wait policy are preserved.
		require.NoError(t, err)
		assert.Equal(t, mcpcontroller.ToolAccess{
			MemoryScope: 0,
			WaitPolicy:  policy,
			Subagents:   true,
			Workflows:   true,
			Init:        true,
		}, got)
	})

	t.Run("preserves discovery for a binding with no history", func(t *testing.T) {
		t.Parallel()
		// Arrange a verified binding with no durable managed history root.
		m := newTestMocks(t)
		binding := delegation.ManagedBinding{
			Owner:             "orch-1",
			Epoch:             1,
			AutomaticDelivery: false,
		}
		m.orchestrators.EXPECT().
			ResolveManagedRoot(t.Context(), binding.Owner).
			Return("", false, memory.ErrTargetNotFound)
		m.catalog.EXPECT().ToolAccess(managedActor(binding)).Return(ToolAccess{
			MemoryScope: memory.ScopeNone,
			WaitPolicy:  delegation.WaitPolicy{},
			Subagents:   true,
			Workflows:   true,
			Init:        true,
		})

		// Act and assert only memory access is unavailable.
		got, err := m.service.ToolAccess(t.Context(), mo.None[string](), mo.Some(binding))
		require.NoError(t, err)
		require.True(t, got.Subagents)
		require.True(t, got.Workflows)
		require.Equal(t, memory.ScopeNone, got.MemoryScope)
	})

	t.Run("propagates discovery identification error", func(t *testing.T) {
		t.Parallel()
		// Arrange a discovery identification rejection.
		m := newTestMocks(t)
		wantErr := delegation.InvalidSession.WithDiagnostic("bad session")
		m.orchestrators.EXPECT().
			IdentifyForDiscovery(t.Context(), mo.Some("bad")).
			Return(delegation.Identity{}, wantErr)

		// Act by requesting MCP tool access.
		_, err := m.service.ToolAccess(t.Context(), mo.Some("bad"), mo.None[delegation.ManagedBinding]())

		// Assert that the error is returned without touching the catalog.
		require.ErrorIs(t, err, wantErr)
	})
}

// TestServiceInitialize verifies single-snapshot init catalog composition across permission combinations.
func TestServiceInitialize(t *testing.T) {
	t.Parallel()

	enabledCatalog := testWorkflowCatalog(true)
	actor := testStandaloneActor()
	subagents := []Subagent{{Name: "worker", Description: "Worker role"}}
	expectedWorkflows := enabledCatalog.List(actor.Agent)

	cases := []struct {
		name          string
		access        ToolAccess
		wantSubagents []mcpcontroller.Subagent
		wantWorkflows []workflow.Definition
	}{
		{
			name: "both subagents and workflows enabled",
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   true,
				Init:        true,
			},
			wantSubagents: []mcpcontroller.Subagent{{Name: "worker", Description: "Worker role"}},
			wantWorkflows: expectedWorkflows,
		},
		{
			name: "only subagents enabled",
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   true,
				Workflows:   false,
				Init:        true,
			},
			wantSubagents: []mcpcontroller.Subagent{{Name: "worker", Description: "Worker role"}},
			wantWorkflows: nil,
		},
		{
			name: "only workflows enabled",
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   true,
				Init:        true,
			},
			wantSubagents: nil,
			wantWorkflows: expectedWorkflows,
		},
		{
			name: "neither enabled",
			access: ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   false,
				Workflows:   false,
				Init:        false,
			},
			wantSubagents: nil,
			wantWorkflows: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange orchestrator initialization and a single atomic InitCatalog snapshot.
			m := newTestMocks(t)
			cwd := mo.Some("/workspace")
			m.orchestrators.EXPECT().Initialize(t.Context(), mo.None[string](), cwd).Return("sfo_tok", actor, nil)
			m.catalog.EXPECT().InitCatalog(t.Context(), actor).Return(CatalogSnapshot{
				Access:    tc.access,
				Workflows: enabledCatalog,
				Subagents: subagents,
			}, nil)

			// Act by initializing through the MCP usecase.
			got, err := m.service.Initialize(t.Context(), mcpcontroller.Caller{}, cwd)

			// Assert that only permitted catalogs from the snapshot are embedded.
			require.NoError(t, err)
			assert.Equal(t, mcpcontroller.Initialization{
				Token:     "sfo_tok",
				Subagents: tc.wantSubagents,
				Workflows: tc.wantWorkflows,
			}, got)
		})
	}

	t.Run("propagates orchestrator error before reading catalog", func(t *testing.T) {
		t.Parallel()
		// Arrange an orchestrator initialization error.
		m := newTestMocks(t)
		wantErr := errors.New("init failed")
		m.orchestrators.EXPECT().Initialize(t.Context(), mo.None[string](), mo.None[string]()).
			Return("", delegation.Identity{}, wantErr)

		// Act by initializing.
		_, err := m.service.Initialize(t.Context(), mcpcontroller.Caller{}, mo.None[string]())

		// Assert that the error is returned without calling InitCatalog.
		require.ErrorIs(t, err, wantErr)
	})

	t.Run("propagates catalog snapshot error", func(t *testing.T) {
		t.Parallel()
		// Arrange a catalog probe failure after orchestrator initialization.
		m := newTestMocks(t)
		wantErr := errors.New("probe failed")
		m.orchestrators.EXPECT().Initialize(t.Context(), mo.None[string](), mo.None[string]()).
			Return("sfo_tok", actor, nil)
		m.catalog.EXPECT().InitCatalog(t.Context(), actor).Return(CatalogSnapshot{}, wantErr)

		// Act by initializing.
		_, err := m.service.Initialize(t.Context(), mcpcontroller.Caller{}, mo.None[string]())

		// Assert that the catalog error is returned.
		require.ErrorIs(t, err, wantErr)
	})
}

// TestServiceWorkflowPreviews verifies prompts/list and prompts/get behavior across catalog and identity states.
func TestServiceWorkflowPreviews(t *testing.T) {
	t.Parallel()

	t.Run("list previews returns permitted workflows when enabled", func(t *testing.T) {
		t.Parallel()
		// Arrange an enabled workflow catalog and standalone caller.
		m := newTestMocks(t)
		actor := testStandaloneActor()
		cat := testWorkflowCatalog(true)
		m.orchestrators.EXPECT().Identify(t.Context(), mo.None[string]()).Return(actor, nil)
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)

		// Act by listing workflow previews.
		defs, err := m.service.ListWorkflowPreviews(t.Context(), mo.None[string]())

		// Assert that the permitted definitions are returned.
		require.NoError(t, err)
		assert.Equal(t, cat.List(actor.Agent), defs)
	})

	t.Run("list previews does not gate on disabled catalog", func(t *testing.T) {
		t.Parallel()
		// Arrange a disabled workflow catalog.
		m := newTestMocks(t)
		actor := testStandaloneActor()
		m.orchestrators.EXPECT().Identify(t.Context(), mo.None[string]()).Return(actor, nil)
		m.catalog.EXPECT().WorkflowCatalog().Return(testWorkflowCatalog(false))

		// Act by listing workflow previews.
		defs, err := m.service.ListWorkflowPreviews(t.Context(), mo.None[string]())

		// Assert that an empty list is returned with no error instead of ErrWorkflowsUnavailable.
		require.NoError(t, err)
		assert.Empty(t, defs)
	})

	t.Run("get preview distinguishes standalone and delegated callers", func(t *testing.T) {
		t.Parallel()
		// Arrange an enabled catalog with a known workflow.
		m := newTestMocks(t)
		standalone := testStandaloneActor()
		delegated := testDelegatedActor()
		cat := testWorkflowCatalog(true)

		m.orchestrators.EXPECT().Identify(t.Context(), mo.None[string]()).Return(standalone, nil)
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)

		// Act for standalone caller.
		gotStandalone, err := m.service.GetWorkflowPreview(t.Context(), mo.None[string](), "review")

		// Assert standalone preview.
		require.NoError(t, err)
		require.True(t, gotStandalone.IsSome())
		assert.False(t, gotStandalone.MustGet().Delegated)
		assert.Equal(t, "review", gotStandalone.MustGet().Definition.ID)

		// Arrange delegated lookup.
		m.orchestrators.EXPECT().Identify(t.Context(), delegated.SessionID).Return(delegated, nil)
		m.catalog.EXPECT().WorkflowCatalog().Return(cat)

		// Act for delegated caller.
		gotDelegated, err := m.service.GetWorkflowPreview(t.Context(), delegated.SessionID, "review")

		// Assert delegated preview.
		require.NoError(t, err)
		require.True(t, gotDelegated.IsSome())
		assert.True(t, gotDelegated.MustGet().Delegated)
		assert.Equal(t, "review", gotDelegated.MustGet().Definition.ID)
	})

	t.Run("get preview returns None when workflow is missing or catalog is disabled", func(t *testing.T) {
		t.Parallel()
		// Arrange a disabled catalog.
		m := newTestMocks(t)
		actor := testStandaloneActor()
		m.orchestrators.EXPECT().Identify(t.Context(), mo.None[string]()).Return(actor, nil)
		m.catalog.EXPECT().WorkflowCatalog().Return(testWorkflowCatalog(false))

		// Act by looking up a workflow preview.
		got, err := m.service.GetWorkflowPreview(t.Context(), mo.None[string](), "review")

		// Assert None without error.
		require.NoError(t, err)
		assert.True(t, got.IsNone())
	})

	t.Run("get preview preserves rejection error without reporting identity failure", func(t *testing.T) {
		t.Parallel()
		// Arrange a caller rejection during Identify.
		m := newTestMocks(t)
		rejected := delegation.PendingSession.WithDiagnostic("starting")
		m.orchestrators.EXPECT().Identify(t.Context(), mo.Some("sess-1")).Return(delegation.Identity{}, rejected)

		// Act by requesting a workflow preview.
		got, err := m.service.GetWorkflowPreview(t.Context(), mo.Some("sess-1"), "review")

		// Assert rejection is returned directly and ReportIdentityFailure is not called.
		require.ErrorIs(t, err, rejected)
		assert.True(t, got.IsNone())
	})

	t.Run("get preview reports non-rejection identity failure", func(t *testing.T) {
		t.Parallel()
		// Arrange a storage error during Identify.
		m := newTestMocks(t)
		storageErr := errors.New("sqlite busy")
		reportedErr := workflow.OperationError{
			Reason:  workflow.ErrWorkflowAccess,
			Cause:   storageErr,
			Current: mo.None[workflow.Run](),
		}
		m.orchestrators.EXPECT().Identify(t.Context(), mo.Some("sess-1")).Return(delegation.Identity{}, storageErr)
		m.workflows.EXPECT().ReportIdentityFailure(t.Context(), storageErr).Return(reportedErr)

		// Act by requesting a workflow preview.
		got, err := m.service.GetWorkflowPreview(t.Context(), mo.Some("sess-1"), "review")

		// Assert reported error is returned.
		require.ErrorIs(t, err, workflow.ErrWorkflowAccess)
		require.ErrorIs(t, err, storageErr)
		assert.True(t, got.IsNone())
	})
}
