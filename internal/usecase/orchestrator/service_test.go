//go:build !integration

package orchestrator

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestIdentifyReservation distinguishes retryable startup from a failed write and a committed acceptance.
func TestIdentifyReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation with no committed input.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	faults := NewMockObservations(ctrl)
	svc := New(repo, nil, faults, time.Now)
	const id = "sf-7"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "worker", mo.Some(id), 1
	failure := execution.FailureError{
		Code:           "",
		Cause:          errors.New("acceptance write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            id,
		Status:        "",
		Version: execution.Version{
			Revision:  1,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      0,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.Some(failure),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	fault := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "",
		Agent:       "",
		Description: "",
	}
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, turnState.Version, nil),
		faults.EXPECT().WriteFault(id).Return(delegation.View{}, false),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, turnState.Version, nil),
		faults.EXPECT().WriteFault(id).Return(fault, true),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, true, turnState.Version, nil),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-8").Return(delegation.Identity{}, false, turnState.Version, nil),
	)
	// Act before acceptance.
	_, pending := svc.Identify(t.Context(), actor.SessionID)
	// Assert the caller can retry while startup is pending.
	require.Error(t, pending)
	require.Equal(t, delegation.PendingSession.WithDiagnostic(pending.Error()), pending)
	// Act after the write fault.
	_, failed := svc.Identify(t.Context(), actor.SessionID)
	// Assert the refusal is permanent and operators retain the write cause.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, delegation.InvalidSession.WithCause(failure), failed)
	// Act and assert: a later write fault does not invalidate an accepted identity.
	actual, err := svc.Identify(t.Context(), actor.SessionID)
	require.NoError(t, err)
	require.Equal(t, actor, actual)
	// Act and assert: an unknown ID cannot become an external caller.
	_, err = svc.Identify(t.Context(), mo.Some("sf-8"))
	require.Error(t, err)
	require.Equal(t, delegation.InvalidSession.WithDiagnostic(err.Error()), err)
}

// TestIdentifyForDiscoveryReservation verifies that discovery resolves a starting delegated session before acceptance.
func TestIdentifyForDiscoveryReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation that has not accepted its first prompt yet.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	faults := NewMockObservations(ctrl)
	svc := New(repo, nil, faults, time.Now)
	const id = "sf-9"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "analyst", mo.Some(id), 1
	failure := execution.FailureError{
		Code:           "",
		Cause:          errors.New("acceptance write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            id,
		Status:        "",
		Version: execution.Version{
			Revision:  1,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      0,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.Some(failure),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	fault := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "",
		Agent:       "",
		Description: "",
	}
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, turnState.Version, nil),
		faults.EXPECT().WriteFault(id).Return(delegation.View{}, false),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, turnState.Version, nil),
		faults.EXPECT().WriteFault(id).Return(fault, true),
		repo.EXPECT().
			ReadIdentity(gomock.Any(), "sf-missing").
			Return(delegation.Identity{}, false, turnState.Version, nil),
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

	// Act after the write fault and with an unknown session ID.
	_, failed := svc.IdentifyForDiscovery(t.Context(), actor.SessionID)
	_, unknown := svc.IdentifyForDiscovery(t.Context(), mo.Some("sf-missing"))
	// Assert both are rejected as invalid sessions.
	require.ErrorIs(t, failed, failure)
	require.Equal(t, delegation.InvalidSession.WithCause(failure), failed)
	require.Error(t, unknown)
	require.Equal(t, delegation.InvalidSession.WithDiagnostic(unknown.Error()), unknown)
}

// TestShortOrchestratorToken verifies compact 20-character token generation and SHA-256 verification.
func TestShortOrchestratorToken(t *testing.T) {
	t.Parallel()
	// Arrange an orchestrator repository that stores only the token hash.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	observations := NewMockObservations(ctrl)
	svc := New(repo, nil, observations, time.Now)
	var savedHash string
	repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, record NewOrchestrator) error {
			savedHash = record.TokenHash
			return nil
		},
	)
	// Act by initializing an orchestrator.
	token, initializedActor, err := svc.Initialize(t.Context(), mo.None[string](), mo.None[string]())
	// Assert the issued token uses the compact sfo_ + 16 hex character format and returns the resolved actor.
	require.NoError(t, err)
	require.Equal(t, testActor(), initializedActor)
	require.True(t, strings.HasPrefix(token, ownerPrefix))
	suffix := strings.TrimPrefix(token, ownerPrefix)
	require.Len(t, suffix, 2*bearerBytes)
	require.Len(t, token, len(ownerPrefix)+2*bearerBytes)
	raw, err := hex.DecodeString(suffix)
	require.NoError(t, err)
	require.Len(t, raw, bearerBytes)
	require.Equal(t, tokenVerifier(token), savedHash)
	require.NotEqual(t, token, newBearer())

	// Act by verifying the issued token, an invalid token, and an empty token.
	repo.EXPECT().VerifyRegistration(t.Context(), savedHash, mo.None[string]()).Return(Registration{
		Owner:        "orch-1",
		RestoredRoot: mo.Some("orch-1"),
	}, nil)
	observations.EXPECT().NotifyTasksChanged([]string{"orch-1"})
	repo.EXPECT().
		VerifyRegistration(gomock.Any(), tokenVerifier("sfo_0000000000000000"), mo.None[string]()).
		Return(Registration{}, nil)
	actor, err := svc.VerifyOrchestrator(t.Context(), testCredentials(token))
	// Assert the valid short token authorizes the caller and attaches its orchestrator ID.
	require.NoError(t, err)
	expected := testActor()
	expected.OrchestratorID = mo.Some("orch-1")
	require.Equal(t, expected, actor)
	_, rejected := svc.VerifyOrchestrator(t.Context(), testCredentials("sfo_0000000000000000"))
	require.Error(t, rejected)
	require.Equal(t, delegation.InvalidOrchestratorToken.WithDiagnostic(rejected.Error()), rejected)
	_, emptyErr := svc.VerifyOrchestrator(t.Context(), testCredentials(""))
	require.Error(t, emptyErr)
	require.Equal(t, delegation.InvalidOrchestratorToken.WithDiagnostic(emptyErr.Error()), emptyErr)
}

// TestRetiredDiscovery checks a late successful list cannot qualify a replacement or a retired handle.
func TestRetiredDiscovery(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated listing still in progress at release.
	repo := NewMockRepository(gomock.NewController(t))
	service := New(repo, nil, nil, time.Now)
	issued := service.IssueBinding()
	repo.EXPECT().LookupBinding(gomock.Any(), issued.Verifier).Return(BoundOwner{
		Binding: delegation.ManagedBinding{
			Owner:             "orch-1",
			Epoch:             1,
			AutomaticDelivery: false,
		},
		HasSessions: false,
		HasRuns:     false,
	}, nil).Times(2)
	// Act by setting the ceiling on the initial live listing before any retry.
	limit := mo.Some(150 * time.Second)
	issued.SetWaitLimit(limit)
	abandoned, err := service.VerifyBinding(t.Context(), issued.Proof)
	// Assert the authenticated attempt receives its ceiling.
	require.NoError(t, err)
	require.Equal(t, limit, abandoned.MaxWait)
	// Act by replacing the bridge while its authenticated listing is in flight.
	replacement, ok := issued.RetryProof()
	require.True(t, ok)
	abandoned.ToolsListed([]string{"init"})
	// Assert neither the old callback nor a new request with that proof can qualify the replacement.
	select {
	case <-issued.Ready:
		t.Fatal("abandoned discovery qualified replacement")
	default:
	}
	_, err = service.VerifyBinding(t.Context(), issued.Proof)
	require.Error(t, err)
	caller, err := service.VerifyBinding(t.Context(), replacement)
	require.NoError(t, err)
	require.Equal(t, limit, caller.MaxWait)
	// Act by releasing before the SDK has finished listing and sending late updates.
	issued.Retire()
	issued.SetWaitLimit(mo.Some(time.Minute))
	caller.ToolsListed([]string{"init"})
	// Assert neither readiness nor verification survives release.
	select {
	case <-issued.Ready:
		t.Fatal("retired handle became ready")
	default:
	}
	_, err = service.VerifyBinding(t.Context(), replacement)
	require.Error(t, err)
}

// TestRetryProofAfterDiscoveryRotatesAttempt verifies startup retries can rotate the proof
// after an earlier attempt already discovered tools, without reusing stale inventory or panicking.
func TestRetryProofAfterDiscoveryRotatesAttempt(t *testing.T) {
	t.Parallel()

	// Arrange an issued binding whose first attempt verifies and completes discovery.
	repo := NewMockRepository(gomock.NewController(t))
	service := New(repo, nil, nil, time.Now)
	issued := service.IssueBinding()
	repo.EXPECT().LookupBinding(gomock.Any(), issued.Verifier).Return(BoundOwner{
		Binding: delegation.ManagedBinding{
			Owner:             "orch-1",
			Epoch:             1,
			AutomaticDelivery: false,
		},
		HasSessions: false,
		HasRuns:     false,
	}, nil).Times(2)

	firstCaller, err := service.VerifyBinding(t.Context(), issued.Proof)
	require.NoError(t, err)
	firstCaller.ToolsListed([]string{"init"})
	// Set a ceiling after discovery has already cleared the one-shot callback.
	limit := mo.Some(150 * time.Second)
	issued.SetWaitLimit(limit)
	issued.SetAutomaticDelivery(true)
	select {
	case <-issued.Ready:
	default:
		t.Fatal("first discovery did not close handle readiness")
	}
	firstTools, err := issued.ListedTools(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"init"}, firstTools)

	// Act by rotating the proof for a startup retry after attempt #1 already listed tools.
	replacement, ok := issued.RetryProof()
	require.True(t, ok)

	// Assert the old proof is revoked and ListedTools waits for the new attempt's inventory.
	_, err = service.VerifyBinding(t.Context(), issued.Proof)
	require.Error(t, err)
	waitCtx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = issued.ListedTools(waitCtx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Act by completing discovery on attempt #2 with the rotated proof.
	secondCaller, err := service.VerifyBinding(t.Context(), replacement)
	require.NoError(t, err)
	require.Equal(t, limit, secondCaller.MaxWait)
	require.True(t, secondCaller.Binding.AutomaticDelivery)
	secondCaller.ToolsListed([]string{"init", "workflow_find"})

	// Assert attempt #2 inventory is returned without panicking on the already-closed Ready channel.
	secondTools, err := issued.ListedTools(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"init", "workflow_find"}, secondTools)

	// Act & Assert: retiring the binding blocks further proof rotation.
	issued.Retire()
	retiredProof, ok := issued.RetryProof()
	require.False(t, ok)
	require.Empty(t, retiredProof)
}

// TestInitializeRecordsRootOrchestratorOrigin verifies root cwd resolution, non-fatal failures, and delegated omission.
func TestInitializeRecordsRootOrchestratorOrigin(t *testing.T) {
	t.Parallel()

	t.Run("root orchestrator records resolved physical_cwd and git_common_dir", func(t *testing.T) {
		t.Parallel()

		// Arrange a root orchestrator initialization with a valid workspace cwd.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, time.Now)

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
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, time.Now)

		dirs.EXPECT().ResolveWorkingDirectory("/missing").Return("", errors.New("not found"))
		var firstSaved NewOrchestrator
		repo.EXPECT().CreateOrchestrator(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, record NewOrchestrator) error {
				firstSaved = record
				return nil
			},
		)

		// Act with unreadable cwd.
		_, _, err := svc.Initialize(t.Context(), mo.None[string](), mo.Some("/missing"))

		// Assert initialization succeeds without recording physical cwd or git dir.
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
		_, _, err = svc.Initialize(t.Context(), mo.None[string](), mo.Some("/non-git"))

		// Assert initialization succeeds with physical cwd and absent git dir.
		require.NoError(t, err)
		require.Equal(t, mo.Some("/non-git"), secondSaved.PhysicalCWD)
		require.True(t, secondSaved.GitCommonDir.IsNone())
	})

	t.Run("delegated session ignores cwd and relies on parent_session_id", func(t *testing.T) {
		t.Parallel()

		// Arrange a delegated caller identity.
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		dirs := NewMockProjectDirResolver(ctrl)
		svc := New(repo, dirs, nil, time.Now)

		sid := mo.Some("sf-parent")
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-parent").Return(delegation.Identity{
			ManagedRootID:       mo.None[string](),
			RootProjectKey:      "",
			RootProjectExcluded: false,
			Agent:               "analyst",
			Origin:              delegation.Origin{},
			SessionID:           sid,
			OrchestratorID:      mo.None[string](),
			Depth:               1,
		}, true, execution.Version{
			Revision:  1,
			AttemptID: 1,
		}, nil)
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

// testCredentials pairs an owner token with the external connection used in orchestrator tests.
func testCredentials(token string) delegation.Credentials {
	return delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	}
}

// testActor is the external initiator.
func testActor() delegation.Identity {
	return delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Origin:              delegation.Origin{},
		Agent:               "orchestrator",
		Depth:               0,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.None[string](),
	}
}
