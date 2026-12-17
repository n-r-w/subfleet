//go:build !integration

package clienthook

import (
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// TestServiceSessionStart verifies startup daemon call, token persistence, optional initial checkpoint, and formatting.
func TestServiceSessionStart(t *testing.T) {
	t.Parallel()

	// Arrange mocks for daemon, state store, and checkpoint reader.
	ctrl := gomock.NewController(t)
	daemon := NewMockDaemonClient(ctrl)
	store := NewMockStateStore(ctrl)
	checkpoints := NewMockCheckpointReader(ctrl)

	daemon.EXPECT().
		SessionStart(gomock.Any(), SessionStartRequest{
			SessionID: mo.None[string](),
			CWD:       "/workspace/project",
		}).
		Return(SessionStartResponse{
			OrchestratorInstructions: "",
			OrchestratorToken:        "sfo_start_tok",
			Subagents:                []Subagent{{Name: "extractor", Description: "Fast collector"}},
			Workflows:                nil,
		}, nil)
	store.EXPECT().SaveSessionStart("conv-1", "sfo_start_tok", "").Return(nil)
	checkpoints.EXPECT().LatestCheckpointStep("/tmp/transcript.jsonl").Return(int64(7), true, nil)
	store.EXPECT().SetCheckpoint("conv-1", int64(7)).Return(nil)

	svc := New(daemon, store, checkpoints)

	// Act: invoke SessionStart with a checkpoint source.
	msg, err := svc.SessionStart(t.Context(), hook.SessionStartInput{
		InheritsInstructions: false,
		IncludeInstructions:  false,
		ConversationID:       "conv-1",
		CWD:                  "  /workspace/project  ",
		BoundSession:         mo.None[string](),
		ManagedByHooks:       true,
		CheckpointSource:     "/tmp/transcript.jsonl",
	})

	// Assert formatted startup XML contains the orchestrator token and subagent catalog.
	require.NoError(t, err)
	require.Contains(t, msg, "<orchestrator_token>sfo_start_tok</orchestrator_token>")
	require.Contains(t, msg, `<subagent name="extractor" description="Fast collector" />`)
}

// TestServiceRecordToken verifies token validation and StateStore.UpdateToken delegation.
func TestServiceRecordToken(t *testing.T) {
	t.Parallel()

	// Arrange mock state store expecting a single non-empty token update.
	ctrl := gomock.NewController(t)
	store := NewMockStateStore(ctrl)
	store.EXPECT().UpdateToken("conv-1", "sfo_recorded").Return(nil)

	svc := New(nil, store, nil)

	// Act & Assert: non-empty token is trimmed and persisted; blank token or empty conversationID is a no-op.
	require.NoError(t, svc.RecordToken("conv-1", "  sfo_recorded  "))
	require.NoError(t, svc.RecordToken("conv-1", "   "))
	require.NoError(t, svc.RecordToken("", "sfo_ignored"))
}

// TestServiceRestoreCheckpointBranches verifies branches (a), (b), and (c) of checkpoint-gated restore.
func TestServiceRestoreCheckpointBranches(t *testing.T) {
	t.Parallel()

	t.Run("branch_a_empty_checkpoint_source_skips_daemon", func(t *testing.T) {
		t.Parallel()

		// Arrange strict mocks expecting zero calls when CheckpointSource is empty.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)
		checkpoints := NewMockCheckpointReader(ctrl)
		svc := New(daemon, store, checkpoints)

		// Act: restore with RequireCheckpoint=true and empty CheckpointSource.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "conv-a",
			CWD:                    "",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      true,
			CheckpointSource:       "",
			FallbackToSessionStart: false,
		})

		// Assert empty reply and no error without touching daemon or checkpoint reader.
		require.NoError(t, err)
		require.Empty(t, msg)
	})

	t.Run("branch_b_no_checkpoint_or_stale_step_skips_daemon", func(t *testing.T) {
		t.Parallel()

		// Arrange mocks for both !found and latestStep <= state.LastCheckpointStep cases.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)
		checkpoints := NewMockCheckpointReader(ctrl)

		checkpoints.EXPECT().LatestCheckpointStep("/tmp/no-cp.jsonl").Return(int64(0), false, nil)
		checkpoints.EXPECT().LatestCheckpointStep("/tmp/stale-cp.jsonl").Return(int64(5), true, nil)
		store.EXPECT().Load("conv-b").Return(ConversationState{
			OrchestratorToken:  "sfo_tok",
			InstructionDigest:  "",
			LastCheckpointStep: 5,
			UpdatedAt:          time.Time{},
		}, nil)

		svc := New(daemon, store, checkpoints)

		// Act & Assert !found skips daemon restore.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "conv-b",
			CWD:                    "",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      true,
			CheckpointSource:       "/tmp/no-cp.jsonl",
			FallbackToSessionStart: false,
		})
		require.NoError(t, err)
		require.Empty(t, msg)

		// Act & Assert stale step skips daemon restore.
		msg, err = svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "conv-b",
			CWD:                    "",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      true,
			CheckpointSource:       "/tmp/stale-cp.jsonl",
			FallbackToSessionStart: false,
		})
		require.NoError(t, err)
		require.Empty(t, msg)
	})

	t.Run("branch_c_set_checkpoint_executes_even_when_formatted_reply_is_empty", func(t *testing.T) {
		t.Parallel()

		// Arrange mocks where DaemonClient.Restore returns an empty RestoreResponse.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)
		checkpoints := NewMockCheckpointReader(ctrl)

		checkpoints.EXPECT().LatestCheckpointStep("/tmp/new-cp.jsonl").Return(int64(12), true, nil)
		store.EXPECT().Load("conv-c").Return(ConversationState{
			OrchestratorToken:  "sfo_empty_restore",
			InstructionDigest:  "",
			LastCheckpointStep: 5,
			UpdatedAt:          time.Time{},
		}, nil)
		daemon.EXPECT().
			Restore(gomock.Any(), RestoreRequest{
				SessionID:         mo.None[string](),
				OrchestratorToken: "sfo_empty_restore",
			}).
			Return(RestoreResponse{}, nil)
		store.EXPECT().SetCheckpoint("conv-c", int64(12)).Return(nil)

		svc := New(daemon, store, checkpoints)

		// Act: restore with a newer checkpoint whose daemon reply formats to "".
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "conv-c",
			CWD:                    "",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      true,
			CheckpointSource:       "/tmp/new-cp.jsonl",
			FallbackToSessionStart: false,
		})

		// Assert reply is empty and SetCheckpoint was still invoked.
		require.NoError(t, err)
		require.Empty(t, msg)
	})

	t.Run("checkpoint_read_error_propagates_without_daemon_call", func(t *testing.T) {
		t.Parallel()

		// Arrange checkpoint reader returning an error.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)
		checkpoints := NewMockCheckpointReader(ctrl)
		checkpoints.EXPECT().
			LatestCheckpointStep("/tmp/missing.jsonl").
			Return(int64(0), false, errors.New("open failed"))

		svc := New(daemon, store, checkpoints)

		// Act & Assert error is propagated.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "conv-err",
			CWD:                    "",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      true,
			CheckpointSource:       "/tmp/missing.jsonl",
			FallbackToSessionStart: false,
		})
		require.Error(t, err)
		require.Empty(t, msg)
	})
}

// TestServiceRestoreFallbackBranch verifies branch (d) for non-checkpoint-gated restore with fallback to SessionStart.
func TestServiceRestoreFallbackBranch(t *testing.T) {
	t.Parallel()

	t.Run("no_bound_session_and_no_token_skips_restore_and_falls_back_to_session_start", func(t *testing.T) {
		t.Parallel()

		// Arrange store with empty token; expect SessionStart directly without Restore.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)

		store.EXPECT().Load("sess-1").Return(ConversationState{
			OrchestratorToken:  "",
			InstructionDigest:  "",
			LastCheckpointStep: NoCheckpoint,
			UpdatedAt:          time.Time{},
		}, nil)
		daemon.EXPECT().
			SessionStart(gomock.Any(), SessionStartRequest{
				SessionID: mo.None[string](),
				CWD:       "/repo",
			}).
			Return(SessionStartResponse{
				OrchestratorInstructions: "",
				OrchestratorToken:        "sfo_fallback_new",
				Subagents:                nil,
				Workflows:                nil,
			}, nil)
		store.EXPECT().SaveSessionStart("sess-1", "sfo_fallback_new", "").Return(nil)

		svc := New(daemon, store, nil)

		// Act: restore without bound session or stored token.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "sess-1",
			CWD:                    "/repo",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      false,
			CheckpointSource:       "",
			FallbackToSessionStart: true,
		})

		// Assert startup block is returned from SessionStart fallback.
		require.NoError(t, err)
		require.Contains(t, msg, "<subfleet>")
		require.Contains(t, msg, "<orchestrator_token>sfo_fallback_new</orchestrator_token>")
	})

	t.Run("top_level_empty_restore_falls_back_to_session_start", func(t *testing.T) {
		t.Parallel()

		// Arrange stored stale token whose daemon Restore returns empty; expect fallback to SessionStart.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)

		store.EXPECT().Load("sess-2").Return(ConversationState{
			OrchestratorToken:  "sfo_stale",
			InstructionDigest:  "",
			LastCheckpointStep: NoCheckpoint,
			UpdatedAt:          time.Time{},
		}, nil)
		daemon.EXPECT().
			Restore(gomock.Any(), RestoreRequest{
				SessionID:         mo.None[string](),
				OrchestratorToken: "sfo_stale",
			}).
			Return(RestoreResponse{}, nil)
		daemon.EXPECT().
			SessionStart(gomock.Any(), SessionStartRequest{
				SessionID: mo.None[string](),
				CWD:       "/repo",
			}).
			Return(SessionStartResponse{
				OrchestratorInstructions: "",
				OrchestratorToken:        "sfo_restarted",
				Subagents:                nil,
				Workflows:                nil,
			}, nil)
		store.EXPECT().SaveSessionStart("sess-2", "sfo_restarted", "").Return(nil)

		svc := New(daemon, store, nil)

		// Act: restore with stale token and no bound session.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "sess-2",
			CWD:                    "/repo",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      false,
			CheckpointSource:       "",
			FallbackToSessionStart: true,
		})

		// Assert fallback SessionStart message is returned.
		require.NoError(t, err)
		require.Contains(t, msg, "<orchestrator_token>sfo_restarted</orchestrator_token>")
	})

	t.Run("bound_session_empty_restore_does_not_fall_back_to_session_start", func(t *testing.T) {
		t.Parallel()

		// Arrange bound session whose daemon Restore returns empty; SessionStart MUST NOT be called.
		ctrl := gomock.NewController(t)
		daemon := NewMockDaemonClient(ctrl)
		store := NewMockStateStore(ctrl)

		store.EXPECT().Load("sess-bound").Return(ConversationState{
			OrchestratorToken:  "",
			InstructionDigest:  "",
			LastCheckpointStep: NoCheckpoint,
			UpdatedAt:          time.Time{},
		}, nil)
		daemon.EXPECT().
			Restore(gomock.Any(), RestoreRequest{
				SessionID:         mo.Some("sf-bound-1"),
				OrchestratorToken: "",
			}).
			Return(RestoreResponse{}, nil)

		svc := New(daemon, store, nil)

		// Act: restore for a bound delegated session.
		msg, err := svc.Restore(t.Context(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "sess-bound",
			CWD:                    "/repo",
			BoundSession:           mo.Some("sf-bound-1"),
			ManagedByHooks:         true,
			RequireCheckpoint:      false,
			CheckpointSource:       "",
			FallbackToSessionStart: true,
		})

		// Assert empty reply and no SessionStart fallback.
		require.NoError(t, err)
		require.Empty(t, msg)
	})
}
