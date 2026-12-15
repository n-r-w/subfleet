//go:build !integration

package session

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestUnacceptedRelease checks a bound native ID cannot make an interrupted first submission resumable.
func TestUnacceptedRelease(t *testing.T) {
	t.Parallel()
	for _, reason := range []releaseReason{releaseStop, releaseShutdown} {
		t.Run(string(reason), func(t *testing.T) {
			t.Parallel()
			// Arrange an attempted submission with a native ID but no accepted input.
			a, repo, _ := newFaultActor(t, state.View{
				ID:          "sf-1",
				LocalID:     "sf-1",
				Agent:       "a",
				Description: "task",
				Status:      state.Starting,
				LastSeq:     3,
				HasRuntime:  false,
				Outcome:     mo.None[state.Outcome](),
				Response:    mo.None[string](),
				Failure:     mo.None[state.FailureError](),
			})
			a.saved.Request.BackendID = "native"
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(nil)
			// Act by releasing before acceptance.
			err := a.commitRelease(t.Context(), reason, nil, workerResult{})
			// Assert the actual terminal outcome survives without allowing continuation.
			require.NoError(t, err)
			require.Equal(t, state.Error, a.view.Status)
			if reason == releaseStop {
				require.Equal(t, state.Stopped, a.view.Outcome.OrEmpty())
			} else {
				require.Equal(t, state.Failed, a.view.Outcome.OrEmpty())
			}
		})
	}
}

// TestIdentifyReservation distinguishes retryable startup from a failed write and a committed acceptance.
func TestIdentifyReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation with no committed input.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	const id = "sf-7"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "worker", mo.Some(id), 1
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil).Times(2),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, true, nil),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-8").Return(state.Identity{}, false, nil),
	)
	// Act before acceptance.
	_, pending := svc.Identify(t.Context(), actor.SessionID)
	// Assert the caller can retry while startup is pending.
	require.Error(t, pending)
	require.Equal(t, mcp.PendingSession.WithDiagnostic(pending.Error()), pending)
	// Arrange a failed write with the same persisted state.
	var fault state.View
	fault.ID = id
	var failure state.FailureError
	failure.Cause = errors.New("acceptance write failed")
	fault.Failure = mo.Some(failure)
	svc.publishFault(fault)
	// Act after the write fault.
	_, failed := svc.Identify(t.Context(), actor.SessionID)
	// Assert the refusal is permanent and operators retain the write cause.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, mcp.InvalidSession.WithCause(failure), failed)
	// Act and assert: a later write fault does not invalidate an accepted identity.
	actual, err := svc.Identify(t.Context(), actor.SessionID)
	require.NoError(t, err)
	require.Equal(t, actor, actual)
	// Act and assert: an unknown ID cannot become an external caller.
	_, err = svc.Identify(t.Context(), mo.Some("sf-8"))
	require.Error(t, err)
	require.Equal(t, mcp.InvalidSession.WithDiagnostic(err.Error()), err)
}

// TestToolObservations checks that the entire recovered batch reaches storage unchanged.
func TestToolObservations(t *testing.T) {
	t.Parallel()
	// Arrange a structured observation with nested secrets and a tool result echoing credentials.
	a, repo, _ := newFaultActor(t, state.View{})
	a.view.Status = state.Running
	credential := "sfo_" + strings.Repeat("a", 64)
	owner := "sfo_" + strings.Repeat("b", 64)
	progress := state.Progress{
		Kind:    state.ToolCall,
		Text:    owner,
		Tool:    "subagent_start-" + owner,
		ToolID:  "t-" + credential,
		Subject: credential,
		Args: map[string]any{
			"orchestrator_token": credential,
			credential:           owner,
			"nested":             []any{map[string]any{"orchestrator_token": owner, "task": "keep"}},
		},
		Failed: false,
	}
	var saved []TurnUpdate
	repo.EXPECT().
		CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, first TurnUpdate, rest ...TurnUpdate) error {
			saved = append(saved, first)
			saved = append(saved, rest...)
			return nil
		})
	// Act through the batch path shared with recovery.
	result := progress
	result.Kind = state.ToolResult
	err := a.commitObservation(t.Context(), []state.Progress{progress, result}, a.update(state.CheckpointSaved))
	// Assert both updates retain labels, nested fields, values and original result text.
	require.NoError(t, err)
	require.Len(t, saved, 2)
	require.Equal(t, progress, saved[0].Progress)
	require.Equal(t, result, saved[1].Progress)
	require.Equal(t, credential, saved[0].Progress.Args["orchestrator_token"])
	require.Equal(t, owner, saved[0].Progress.Args[credential])
	nested := []any{map[string]any{"orchestrator_token": owner, "task": "keep"}}
	require.Equal(t, nested, saved[0].Progress.Args["nested"])
}

// TestMisplacedOwnerToken checks the lookup uses the original ID and preserves it in the diagnostic.
func TestMisplacedOwnerToken(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner that confuses its owner token with an ID.
	credential := "sfo_" + strings.Repeat("a", 64)
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", credential).Return(nil, nil)

	// Act by looking up the misplaced credential.
	_, err := svc.Status(t.Context(), testCredentials("token"), credential)

	// Assert the rejection retains the complete identifier for the operator.
	require.ErrorContains(t, err, credential)
}

// TestIdentifyForDiscoveryReservation verifies that discovery resolves a starting delegated session before acceptance.
func TestIdentifyForDiscoveryReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation that has not accepted its first prompt yet.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	const id = "sf-9"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "analyst", mo.Some(id), 1
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil).Times(2),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-missing").Return(state.Identity{}, false, nil),
	)
	// Act by identifying an external caller.
	external, err := svc.IdentifyForDiscovery(t.Context(), mo.None[string]())
	// Assert external callers resolve to orchestrator without storage access.
	require.NoError(t, err)
	require.Equal(t, testActor(), external)

	// Act by identifying the starting delegated session before first-turn acceptance.
	resolved, err := svc.IdentifyForDiscovery(t.Context(), actor.SessionID)
	// Assert discovery succeeds with the role and depth instead of returning PendingSession.
	require.NoError(t, err)
	require.Equal(t, actor, resolved)

	// Arrange a failed acceptance write for the same session.
	var fault state.View
	fault.ID = id
	var failure state.FailureError
	failure.Cause = errors.New("acceptance write failed")
	fault.Failure = mo.Some(failure)
	svc.publishFault(fault)

	// Act after the write fault and with an unknown session ID.
	_, failed := svc.IdentifyForDiscovery(t.Context(), actor.SessionID)
	_, unknown := svc.IdentifyForDiscovery(t.Context(), mo.Some("sf-missing"))
	// Assert both are rejected as invalid sessions.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, mcp.InvalidSession.WithCause(failure), failed)
	require.Error(t, unknown)
	require.Equal(t, mcp.InvalidSession.WithDiagnostic(unknown.Error()), unknown)
}

// TestShortOrchestratorToken verifies compact 20-character token generation and SHA-256 verification.
func TestShortOrchestratorToken(t *testing.T) {
	t.Parallel()
	// Arrange an orchestrator repository that stores only the token hash.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	var savedHash string
	repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, record NewOrchestrator) error {
			savedHash = record.TokenHash
			return nil
		},
	)
	// Act by initializing an orchestrator.
	init, err := svc.Initialize(t.Context(), mo.None[string](), mo.None[string]())
	// Assert the issued token uses the compact sfo_ + 16 hex character format.
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(init.Token, ownerPrefix))
	suffix := strings.TrimPrefix(init.Token, ownerPrefix)
	require.Len(t, suffix, 2*bearerBytes)
	require.Len(t, init.Token, len(ownerPrefix)+2*bearerBytes)
	raw, err := hex.DecodeString(suffix)
	require.NoError(t, err)
	require.Len(t, raw, bearerBytes)
	require.Equal(t, tokenVerifier(init.Token), savedHash)
	require.NotEqual(t, init.Token, newBearer())

	// Act by verifying the issued token and an invalid token.
	repo.EXPECT().OrchestratorID(gomock.Any(), savedHash, mo.None[string]()).Return("orch-1", nil)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("sfo_0000000000000000"), mo.None[string]()).Return("", nil)
	actor, err := svc.VerifyOrchestrator(t.Context(), testCredentials(init.Token))
	// Assert the valid short token authorizes the caller and attaches its orchestrator ID.
	require.NoError(t, err)
	expected := testActor()
	expected.OrchestratorID = mo.Some("orch-1")
	require.Equal(t, expected, actor)
	_, rejected := svc.VerifyOrchestrator(t.Context(), testCredentials("sfo_0000000000000000"))
	require.Error(t, rejected)
}

// TestInitializeRecordsRootOrchestratorOrigin verifies root cwd resolution, non-fatal failures, and delegated omission.
func TestInitializeRecordsRootOrchestratorOrigin(t *testing.T) {
	t.Parallel()

	t.Run("root orchestrator records resolved physical_cwd and git_common_dir", func(t *testing.T) {
		t.Parallel()

		// Arrange a root orchestrator initialization with a valid workspace cwd.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, nil, nil)

		dirs.EXPECT().ResolveWorkingDirectory("/alias/repo-a").Return("/real/repo-a", nil)
		dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), "/real/repo-a").Return(mo.Some("/real/repo-a/.git"), nil)
		var saved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				saved = record
				return nil
			},
		)

		// Act by initializing with cwd.
		_, err := svc.InitializeForStartup(t.Context(), mo.None[string](), mo.Some("/alias/repo-a"))

		// Assert raw cwd, physical cwd, and git_common_dir are persisted on the orchestrator record.
		require.NoError(t, err)
		require.Equal(t, mo.Some("/alias/repo-a"), saved.CWD)
		require.Equal(t, mo.Some("/real/repo-a"), saved.PhysicalCWD)
		require.Equal(t, mo.Some("/real/repo-a/.git"), saved.GitCommonDir)
	})

	t.Run("invalid cwd and git errors do not fail initialization", func(t *testing.T) {
		t.Parallel()

		// Arrange a failing ResolveWorkingDirectory and a failing ResolveGitCommonDir.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, nil, nil)

		dirs.EXPECT().ResolveWorkingDirectory("/missing").Return("", errors.New("not found"))
		var firstSaved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				firstSaved = record
				return nil
			},
		)

		// Act with unreadable cwd.
		_, err := svc.Initialize(t.Context(), mo.None[string](), mo.Some("/missing"))
		require.NoError(t, err)
		require.True(t, firstSaved.PhysicalCWD.IsNone())
		require.True(t, firstSaved.GitCommonDir.IsNone())

		// Arrange valid cwd with non-fatal git error.
		dirs.EXPECT().ResolveWorkingDirectory("/non-git").Return("/non-git", nil)
		dirs.EXPECT().
			ResolveGitCommonDir(gomock.Any(), "/non-git").
			Return(mo.None[string](), errors.New("git unavailable"))
		var secondSaved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				secondSaved = record
				return nil
			},
		)

		// Act with valid cwd and failing git probe.
		_, err = svc.Initialize(t.Context(), mo.None[string](), mo.Some("/non-git"))
		require.NoError(t, err)
		require.Equal(t, mo.Some("/non-git"), secondSaved.PhysicalCWD)
		require.True(t, secondSaved.GitCommonDir.IsNone())
	})

	t.Run("delegated session ignores cwd and relies on parent_session_id", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated caller identity.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, nil, nil)

		sid := mo.Some("sf-parent")
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-parent").Return(state.Identity{
			Agent:          "analyst",
			Origin:         state.Origin{},
			SessionID:      sid,
			OrchestratorID: mo.None[string](),
			Depth:          1,
		}, true, nil)
		var saved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				saved = record
				return nil
			},
		)

		// Act by initializing for the delegated session with a cwd value.
		_, err := svc.InitializeForStartup(t.Context(), sid, mo.Some("/repo-b"))

		// Assert dirs is not called and orchestrator origin columns remain None.
		require.NoError(t, err)
		require.Equal(t, sid, saved.ParentSessionID)
		require.True(t, saved.CWD.IsNone())
		require.True(t, saved.PhysicalCWD.IsNone())
		require.True(t, saved.GitCommonDir.IsNone())
	})
}

// testCredentials pairs an owner token with the external connection used in session tests.
func testCredentials(token string) mcp.Credentials {
	return mcp.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	}
}

// testActor is the external initiator.
func testActor() state.Identity {
	return state.Identity{
		Origin:         state.Origin{},
		Agent:          "orchestrator",
		Depth:          0,
		SessionID:      mo.None[string](),
		OrchestratorID: mo.None[string](),
	}
}
