//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestRemovedCheckoutCommands blocks execution and projects the chat as read-only.
func TestRemovedCheckoutCommands(t *testing.T) {
	t.Parallel()
	// Arrange an idle chat and a command rejected by the use-case checkout gate.
	wb := NewMockWorkbenchUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, wb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ready := chat.State{
		ContextUsage:        mo.None[execution.ContextUsage](),
		Stopping:            false,
		ID:                  "history",
		Epoch:               1,
		Version:             execution.Version{},
		Status:              chat.Ready,
		Delivery:            "",
		Outcome:             mo.None[execution.Outcome](),
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Compaction:          mo.None[string](),
		Active:              mo.None[chat.Action](),
	}
	wb.EXPECT().
		Execute(gomock.Any(), taskCommand(chat.Open, "reopen", "history", "")).
		Return(chat.Receipt{}, workspace.ErrWorktreeRemoved)

	ready.Controls.Capabilities.Compact = true
	compact := taskCommand(chat.Compact, "compact", "history", "")
	compact.Epoch, compact.CapabilityRevision = 1, 2
	wb.EXPECT().Execute(gomock.Any(), compact).Return(chat.Receipt{}, workspace.ErrWorktreeRemoved)

	// Act and assert normal readiness does not carry execution permissions into removed checkout history.
	require.True(t, mapChat(mo.Some(ready), false).CanSend)
	require.True(t, mapChat(mo.Some(ready), false).Controls.CanCompact)
	view := mapChat(mo.Some(ready), true)
	require.False(t, view.CanSend)
	require.False(t, view.CanOpen)
	require.False(t, view.Controls.CanQueue)
	require.False(t, view.Controls.CanSteer)
	require.False(t, view.Controls.CanCompact)
	require.False(t, view.Controls.CanSelectWorkflow)

	// Act and assert the live route classifies the rejected command as a structured checkout conflict.
	rejected := workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks/history/open", `{"operation_id":"reopen"}`)
	require.Equal(t, 409, rejected.Code)
	require.JSONEq(t, `{"code":"worktree_removed","error":"worktree was removed"}`, rejected.Body.String())

	// Act and assert the dedicated compact route preserves the same checkout error.
	rejected = workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks/history/compact",
		`{"operation_id":"compact","epoch":1,"capability_revision":2}`)
	require.Equal(t, http.StatusConflict, rejected.Code)
	var body webapi.WebWorkspaceError
	require.NoError(t, json.Unmarshal(rejected.Body.Bytes(), &body))
	require.Equal(t, "worktree_removed", body.Code)
	require.Equal(t, workspace.ErrWorktreeRemoved.Error(), body.Error)
}

// TestCommandError verifies that only errors with actionable recovery include it.
func TestCommandError(t *testing.T) {
	t.Parallel()

	// Arrange failures with and without a specific recovery action.
	const recovery = "Choose another path."
	for _, tc := range []struct {
		name             string
		err              error
		status           int
		recovery         string
		nonEmptyRecovery bool
	}{
		{
			name:             "generic",
			err:              errors.New("device fault"),
			status:           http.StatusInternalServerError,
			recovery:         "",
			nonEmptyRecovery: false,
		},
		{
			name:             "fenced",
			err:              branch.ErrFenced,
			status:           http.StatusConflict,
			recovery:         "",
			nonEmptyRecovery: false,
		},
		{
			name:             "archived",
			err:              chat.ErrArchived,
			status:           http.StatusConflict,
			recovery:         "",
			nonEmptyRecovery: true,
		},
		{
			name: "actionable",
			err: CommandError{
				Cause:    errors.New("permission denied"),
				Field:    "path",
				Recovery: recovery,
				Conflict: false,
				Current:  mo.None[chat.State](),
			},
			status:           http.StatusBadRequest,
			recovery:         recovery,
			nonEmptyRecovery: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by mapping the error to the Operator API response.
			detail, status := commandError(tc.err)

			// Assert the original diagnostic, HTTP status, and recovery guidance.
			require.Equal(t, tc.err.Error(), detail.Error)
			require.Equal(t, tc.status, status)
			if tc.nonEmptyRecovery {
				require.NotEmpty(t, detail.Recovery)
			} else {
				require.Equal(t, tc.recovery, detail.Recovery)
			}
		})
	}
}

// TestMapChatContextUsageSerialization distinguishes absent, zero, and post-compaction cleared usage.
func TestMapChatContextUsageSerialization(t *testing.T) {
	t.Parallel()
	// Arrange three chat states: absent usage, known zero usage, and cleared post-compaction usage.
	var absent, zero, cleared chat.State
	zero.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100000,
	})
	cleared.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: 100000,
	})

	// Act by mapping and marshaling each projection.
	absentJSON, err := json.Marshal(mapChat(mo.Some(absent), false))
	require.NoError(t, err)
	zeroJSON, err := json.Marshal(mapChat(mo.Some(zero), false))
	require.NoError(t, err)
	clearedJSON, err := json.Marshal(mapChat(mo.Some(cleared), false))
	require.NoError(t, err)

	// Assert absent omits context_usage, zero keeps used_tokens:0, and cleared omits only used_tokens.
	require.NotContains(t, string(absentJSON), `"context_usage"`)
	require.Contains(t, string(zeroJSON), `"context_usage":{"limit_tokens":100000,"used_tokens":0}`)
	require.Contains(t, string(clearedJSON), `"context_usage":{"limit_tokens":100000}`)
	require.NotContains(t, string(clearedJSON), `"used_tokens"`)
}

// TestMapSessionContextUsageSerialization distinguishes absent, zero, and positive usage on delegated views.
func TestMapSessionContextUsageSerialization(t *testing.T) {
	t.Parallel()
	// Arrange delegated session summaries and details for absent, zero, and positive usage snapshots.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	absent := makeSessionSummary("sf-absent", now)
	zero := makeSessionSummary("sf-zero", now)
	zero.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100000,
	})
	known := makeSessionSummary("sf-known", now)
	known.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(42000)),
		LimitTokens: 100000,
	})
	detailOf := func(s SessionSummary) *SessionDetail {
		return &SessionDetail{
			Summary:       s,
			Backend:       "pi",
			Driver:        "pi_rpc",
			Model:         mo.None[string](),
			Thinking:      mo.None[string](),
			LastEventSeq:  1,
			HasRuntime:    false,
			Response:      mo.None[string](),
			TurnStartedAt: mo.None[time.Time](),
		}
	}

	// Act by mapping and marshaling summary and detail projections.
	absentSummaryJSON, err := json.Marshal(mapWebSessionSummary(&absent, false))
	require.NoError(t, err)
	zeroSummaryJSON, err := json.Marshal(mapWebSessionSummary(&zero, false))
	require.NoError(t, err)
	knownSummaryJSON, err := json.Marshal(mapWebSessionSummary(&known, false))
	require.NoError(t, err)
	absentDetailJSON, err := json.Marshal(mapWebSessionDetail(detailOf(absent), false))
	require.NoError(t, err)
	zeroDetailJSON, err := json.Marshal(mapWebSessionDetail(detailOf(zero), false))
	require.NoError(t, err)
	knownDetailJSON, err := json.Marshal(mapWebSessionDetail(detailOf(known), false))
	require.NoError(t, err)

	// Assert absent omits context_usage, zero keeps used_tokens:0, and positive usage serializes both fields.
	for _, raw := range []string{string(absentSummaryJSON), string(absentDetailJSON)} {
		require.NotContains(t, raw, `"context_usage"`)
	}
	for _, raw := range []string{string(zeroSummaryJSON), string(zeroDetailJSON)} {
		require.Contains(t, raw, `"context_usage":{"limit_tokens":100000,"used_tokens":0}`)
	}
	for _, raw := range []string{string(knownSummaryJSON), string(knownDetailJSON)} {
		require.Contains(t, raw, `"context_usage":{"limit_tokens":100000,"used_tokens":42000}`)
	}
}

// TestMapTaskChatStartupStatus verifies ephemeral startup_status maps only when present on TaskSnapshot.
func TestMapTaskChatStartupStatus(t *testing.T) {
	t.Parallel()

	// Arrange starting managed task snapshots with and without ephemeral startup status.
	const retrying = "Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout"
	var state chat.State
	state.ID = "orch-1"
	state.Status = chat.Starting
	state.Epoch = 3
	withStatus := TaskSnapshot{
		PendingOrigins:       nil,
		Steering:             SteeringPage{},
		ReturnedAttemptID:    mo.None[int64](),
		MetadataDigest:       "digest",
		ResolvedAnchorCursor: mo.None[int64](),
		Chat:                 mo.Some(state),
		StartupStatus:        mo.Some(retrying),
		Task:                 Task{},
		Cursor:               0,
		Sessions:             nil,
		Workflows:            nil,
		Timeline:             nil,
		Position:             HistoryPosition{},
		HasBefore:            false,
		HasAfter:             false,
	}
	withoutStatus := withStatus
	withoutStatus.StartupStatus = mo.None[string]()

	// Act by mapping and marshaling both snapshots.
	presentWire, err := json.Marshal(mapTaskChat(&withStatus))
	require.NoError(t, err)
	absentWire, err := json.Marshal(mapTaskChat(&withoutStatus))
	require.NoError(t, err)

	// Assert startup_status appears when present and is omitted when absent.
	require.Contains(t, string(presentWire), `"startup_status":"`+retrying+`"`)
	require.NotContains(t, string(absentWire), `"startup_status"`)
}
