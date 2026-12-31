//go:build !integration

package execution

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// testChatActor constructs a minimal chatActor for guidance unit tests with all fields initialized.
func testChatActor(svc *Service, id string) *chatActor {
	return &chatActor{
		manager:                svc,
		id:                     id,
		epoch:                  0,
		proof:                  ManagedProof{},
		events:                 nil,
		deltas:                 chatDeltas{},
		thinking:               thinkingStream{},
		barriers:               nil,
		input:                  nil,
		done:                   nil,
		record:                 ManagedRecord{},
		handle:                 nil,
		fault:                  nil,
		jobs:                   nil,
		busy:                   false,
		steering:               steeringJob{},
		openBlocks:             nil,
		pendingCaps:            mo.None[chat.Capabilities](),
		skillDeadline:          nil,
		backgroundAttempt:      0,
		startupStatusPublished: false,
		openStartedAt:          time.Time{},
		appliedSettings:        0,
		stop:                   nil,
		refresh:                nil,
		refreshWaiter:          nil,
		forceClosing:           false,
		stopErr:                nil,
		cancelWork:             nil,
	}
}

// TestMemoryGuidanceTextByScope verifies empty output for ScopeNone and distinct non-empty output per granted scope.
func TestMemoryGuidanceTextByScope(t *testing.T) {
	t.Parallel()

	// Act by resolving guidance for every memory scope value.
	none := memoryGuidanceText(memory.ScopeNone)
	current := memoryGuidanceText(memory.ScopeCurrent)
	workspace := memoryGuidanceText(memory.ScopeWorkspace)
	all := memoryGuidanceText(memory.ScopeAll)

	// Assert ScopeNone omits guidance while each active scope produces distinct non-empty text.
	require.Empty(t, none)
	require.NotEmpty(t, current)
	require.NotEmpty(t, workspace)
	require.NotEmpty(t, all)
	require.NotEqual(t, current, workspace)
	require.NotEqual(t, workspace, all)
	require.NotEqual(t, current, all)
}

// TestManagedChatGuidanceReflectsMemoryPolicy checks that managed chats receive memory guidance only when granted.
func TestManagedChatGuidanceReflectsMemoryPolicy(t *testing.T) {
	t.Parallel()

	const (
		ownerID    = "managed-1"
		projectKey = "proj-1"
		wfGuidance = "wf-guidance"
	)

	t.Run("includes memory guidance when granted", func(t *testing.T) {
		t.Parallel()

		// Arrange managed services with an eligible root project and ScopeAll memory access.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		workflows := NewMockManagedWorkflow(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: workflows,
		})
		actor := testChatActor(svc, ownerID)
		wantIdentity := delegation.Identity{
			ManagedRootID:       mo.Some(ownerID),
			RootProjectKey:      projectKey,
			RootProjectExcluded: false,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.Some(ownerID),
			Depth:               0,
		}
		workflows.EXPECT().ManagedGuidance(gomock.Any(), ownerID).Return(wfGuidance, nil)
		bindings.EXPECT().ResolveManagedRoot(gomock.Any(), ownerID).Return(projectKey, false, nil)
		catalog.EXPECT().MemoryAccess(wantIdentity).Return(memory.ScopeAll)

		// Act by loading managed guidance.
		got, err := actor.guidance(t.Context())

		// Assert guidance includes both memory guidance and workflow guidance.
		require.NoError(t, err)
		require.Greater(t, len(got), len(managedInstructions+wfGuidance))
		require.True(t, strings.HasPrefix(got, managedInstructions))
		require.True(t, strings.HasSuffix(got, wfGuidance))
	})

	t.Run("omits memory guidance when project is excluded or disabled", func(t *testing.T) {
		t.Parallel()

		// Arrange managed services with an excluded project yielding ScopeNone.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		workflows := NewMockManagedWorkflow(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: workflows,
		})
		actor := testChatActor(svc, ownerID)
		wantIdentity := delegation.Identity{
			ManagedRootID:       mo.Some(ownerID),
			RootProjectKey:      projectKey,
			RootProjectExcluded: true,
			Agent:               config.Orchestrator,
			Origin:              delegation.Origin{},
			SessionID:           mo.None[string](),
			OrchestratorID:      mo.Some(ownerID),
			Depth:               0,
		}
		workflows.EXPECT().ManagedGuidance(gomock.Any(), ownerID).Return(wfGuidance, nil)
		bindings.EXPECT().ResolveManagedRoot(gomock.Any(), ownerID).Return(projectKey, true, nil)
		catalog.EXPECT().MemoryAccess(wantIdentity).Return(memory.ScopeNone)

		// Act by loading managed guidance.
		got, err := actor.guidance(t.Context())

		// Assert only baseline instructions and workflow guidance are returned.
		require.NoError(t, err)
		require.Equal(t, managedInstructions+wfGuidance, got)
	})

	t.Run("propagates root policy lookup errors", func(t *testing.T) {
		t.Parallel()

		// Arrange a root policy failure during managed guidance lookup.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		workflows := NewMockManagedWorkflow(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: workflows,
		})
		actor := testChatActor(svc, ownerID)
		wantErr := errors.New("root lookup failed")
		workflows.EXPECT().ManagedGuidance(gomock.Any(), ownerID).Return("", nil)
		bindings.EXPECT().ResolveManagedRoot(gomock.Any(), ownerID).Return("", false, wantErr)

		// Act by loading managed guidance.
		_, err := actor.guidance(t.Context())

		// Assert the policy error fails guidance loading instead of silently dropping policy.
		require.ErrorIs(t, err, wantErr)
	})
}

// TestSubmitWorkDelegatedMemoryGuidance verifies initial-turn memory guidance injection for delegated subagents.
func TestSubmitWorkDelegatedMemoryGuidance(t *testing.T) {
	t.Parallel()

	const (
		sessionID  = "sf-1"
		promptText = "inspect the change"
		wfGuidance = "wf-activation | "
	)
	saved := SavedLaunch{
		GitCommonDir: mo.None[string](),
		Accepted:     false,
		Request: LaunchRequest{
			ID:           sessionID,
			PhysicalCWD:  "/tmp/work",
			Agent:        "analyst",
			Depth:        1,
			Epoch:        1,
			AttemptID:    1,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Prepared:       PreparedLaunch{},
		Backend:        "pi",
		Initiator:      "orchestrator",
		Model:          "m",
		Thinking:       "medium",
		IdleTTLSeconds: 0,
		PromptNumber:   1,
		CleanupBlocked: false,
	}
	delegatedIdentity := delegation.Identity{
		ManagedRootID:       mo.Some("managed-1"),
		RootProjectKey:      "proj-1",
		RootProjectExcluded: false,
		Agent:               "analyst",
		Origin:              delegation.Origin{},
		SessionID:           mo.Some(sessionID),
		OrchestratorID:      mo.None[string](),
		Depth:               1,
	}

	t.Run("start without workflow injects memory guidance when granted", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated session with workspace memory access and no initial workflow.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		handle := NewMockAgentHandle(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		})
		bindings.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.Some(sessionID)).Return(delegatedIdentity, nil)
		catalog.EXPECT().MemoryAccess(delegatedIdentity).Return(memory.ScopeWorkspace)
		var captured Input
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), true).DoAndReturn(
			func(_ any, in Input, _ bool) error {
				captured = in
				return nil
			},
		)

		// Act by submitting the initial start command.
		res := submitWork(
			t.Context(),
			t.Context(),
			handle,
			nil,
			saved,
			newCommand(startCommand, promptText),
			1,
			nil,
			svc.delegatedMemoryGuidance,
			nil,
		)

		// Assert memory guidance is attached to Input.Context.
		require.NoError(t, res.err)
		require.Equal(t, promptText, captured.Text)
		require.NotEmpty(t, captured.Context)
	})

	t.Run("start with workflow prepends memory guidance ahead of workflow guidance", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated session with both an initial workflow and current-scope memory access.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		flows := NewMockWorkflowSupport(ctrl)
		handle := NewMockAgentHandle(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		})
		cmd := newCommand(startCommand, promptText)
		cmd.assignment = mo.Some(workflow.Run{})
		flows.EXPECT().Guidance(gomock.Any(), sessionID, saved.origin(), cmd.assignment).Return(wfGuidance, nil)
		bindings.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.Some(sessionID)).Return(delegatedIdentity, nil)
		catalog.EXPECT().MemoryAccess(delegatedIdentity).Return(memory.ScopeCurrent)
		var captured Input
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), true).DoAndReturn(
			func(_ any, in Input, _ bool) error {
				captured = in
				return nil
			},
		)

		// Act by submitting the initial start command with workflow assignment.
		res := submitWork(
			t.Context(),
			t.Context(),
			handle,
			nil,
			saved,
			cmd,
			1,
			flows,
			svc.delegatedMemoryGuidance,
			nil,
		)

		// Assert both memory guidance and workflow guidance are present in order.
		require.NoError(t, res.err)
		require.Greater(t, len(captured.Context), len(wfGuidance))
		require.True(t, strings.HasSuffix(captured.Context, wfGuidance))
	})

	t.Run("start with ScopeNone leaves Input.Context empty without workflow", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated session whose role has no memory grant.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		handle := NewMockAgentHandle(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		})
		bindings.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.Some(sessionID)).Return(delegatedIdentity, nil)
		catalog.EXPECT().MemoryAccess(delegatedIdentity).Return(memory.ScopeNone)
		var captured Input
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), true).DoAndReturn(
			func(_ any, in Input, _ bool) error {
				captured = in
				return nil
			},
		)

		// Act by submitting the initial start command.
		res := submitWork(
			t.Context(),
			t.Context(),
			handle,
			nil,
			saved,
			newCommand(startCommand, promptText),
			1,
			nil,
			svc.delegatedMemoryGuidance,
			nil,
		)

		// Assert Input.Context stays empty.
		require.NoError(t, res.err)
		require.Empty(t, captured.Context)
	})

	t.Run("follow-up send skips memory guidance lookup", func(t *testing.T) {
		t.Parallel()

		// Arrange a follow-up send command with no workflow guidance.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		flows := NewMockWorkflowSupport(ctrl)
		handle := NewMockAgentHandle(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		})
		flows.EXPECT().Guidance(gomock.Any(), sessionID, saved.origin(), mo.None[workflow.Run]()).Return("", nil)
		var captured Input
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), true).DoAndReturn(
			func(_ any, in Input, _ bool) error {
				captured = in
				return nil
			},
		)

		// Act by submitting a follow-up send command.
		res := submitWork(
			t.Context(),
			t.Context(),
			handle,
			nil,
			saved,
			newCommand(sendCommand, promptText),
			2,
			flows,
			svc.delegatedMemoryGuidance,
			nil,
		)

		// Assert no memory lookup occurred and Input.Context remains empty.
		require.NoError(t, res.err)
		require.Empty(t, captured.Context)
	})

	t.Run("start refuses submission when memory policy lookup fails", func(t *testing.T) {
		t.Parallel()

		// Arrange a failing identity lookup during delegated start.
		ctrl := gomock.NewController(t)
		bindings := NewMockBindingIssuer(ctrl)
		catalog := NewMockManagedCatalog(ctrl)
		handle := NewMockAgentHandle(ctrl)

		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "",
			Signals:   nil,
			Bindings:  bindings,
			Store:     nil,
			Catalog:   catalog,
			Workflows: nil,
		})
		wantErr := errors.New("identity lookup failed")
		bindings.EXPECT().IdentifyForDiscovery(gomock.Any(), mo.Some(sessionID)).Return(delegation.Identity{}, wantErr)

		// Act by submitting the initial start command.
		res := submitWork(
			t.Context(),
			t.Context(),
			handle,
			nil,
			saved,
			newCommand(startCommand, promptText),
			1,
			nil,
			svc.delegatedMemoryGuidance,
			nil,
		)

		// Assert submission fails with RefusalError wrapping the lookup failure.
		var refused RefusalError
		require.ErrorAs(t, res.err, &refused)
		require.ErrorIs(t, res.err, wantErr)
	})
}
