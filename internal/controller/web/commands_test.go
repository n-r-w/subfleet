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
	svc := New(nil, nil, nil, wb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ready := chat.State{
		ContextUsage:        mo.None[execution.ContextUsage](),
		SessionUsage:        mo.None[execution.SessionUsage](),
		Stopping:            false,
		ID:                  "history",
		Epoch:               1,
		Version:             execution.Version{},
		Status:              chat.Ready,
		Delivery:            "",
		Outcome:             mo.None[execution.Outcome](),
		StoppedBy:           mo.None[string](),
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls:            chat.Controls{},
		Queue:               nil,
		Compaction:          mo.None[string](),
		Active:              mo.None[chat.Action](),
		ConfiguredSelection: mo.None[chat.Selection](),
		LaunchFailed:        false,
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

// TestMapSessionContextUsageSerialization verifies absent and present context_usage on delegated views.
func TestMapSessionContextUsageSerialization(t *testing.T) {
	t.Parallel()
	// Arrange delegated session summaries and details for absent and zero-used context snapshots.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	absent := makeSessionSummary("sf-absent", now)
	zero := makeSessionSummary("sf-zero", now)
	zero.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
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

	// Act by marshaling summary and detail projections for absent and explicit-zero context snapshots.
	absentSummaryJSON, err := json.Marshal(mapWebSessionSummary(&absent, false))
	require.NoError(t, err)
	zeroSummaryJSON, err := json.Marshal(mapWebSessionSummary(&zero, false))
	require.NoError(t, err)
	absentDetailJSON, err := json.Marshal(mapWebSessionDetail(detailOf(absent), false))
	require.NoError(t, err)
	zeroDetailJSON, err := json.Marshal(mapWebSessionDetail(detailOf(zero), false))
	require.NoError(t, err)

	// Assert absent omits context_usage and explicit zero serializes used_tokens:0 on both projections.
	for _, raw := range []string{string(absentSummaryJSON), string(absentDetailJSON)} {
		require.NotContains(t, raw, `"context_usage"`)
	}
	for _, raw := range []string{string(zeroSummaryJSON), string(zeroDetailJSON)} {
		require.Contains(t, raw, `"context_usage":{"limit_tokens":100000,"used_tokens":0}`)
	}
}

// TestSessionUsageSerialization checks field variants in mapSessionUsage and per-surface JSON attachment.
func TestSessionUsageSerialization(t *testing.T) {
	t.Parallel()
	// Arrange representative SessionUsage variants covering absent, invalid, explicit zeros, partial tokens, and credits.
	zeroUsage := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(0)),
		InputTokens:       mo.Some(int64(0)),
		OutputTokens:      mo.Some(int64(0)),
		CachedInputTokens: mo.Some(int64(0)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0,
			Currency: "USD",
		}),
	})
	partialUsage := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(999)),
		InputTokens:       mo.Some(int64(800)),
		OutputTokens:      mo.Some(int64(199)),
		CachedInputTokens: mo.Some(int64(400)),
		Cost:              mo.None[execution.SessionCost](),
	})
	creditsUsage := mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost: mo.Some(execution.SessionCost{
			Amount:   1.5,
			Currency: "credits",
		}),
	})

	// Act and assert field-level serialization once through the common mapper.
	require.Nil(t, mapSessionUsage(mo.None[execution.SessionUsage]()))
	require.Nil(t, mapSessionUsage(mo.Some(execution.SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.None[execution.SessionCost](),
	})))

	zeroJSON, err := json.Marshal(mapSessionUsage(zeroUsage))
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"cached_input_tokens":0,"cost":{"amount":0,"currency":"USD"},`+
			`"input_tokens":0,"output_tokens":0,"total_tokens":0}`,
		string(zeroJSON),
	)

	partialJSON, err := json.Marshal(mapSessionUsage(partialUsage))
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"cached_input_tokens":400,"input_tokens":800,"output_tokens":199,"total_tokens":999}`,
		string(partialJSON),
	)

	creditsJSON, err := json.Marshal(mapSessionUsage(creditsUsage))
	require.NoError(t, err)
	require.JSONEq(t, `{"cost":{"amount":1.5,"currency":"credits"}}`, string(creditsJSON))

	// Act by marshaling absent vs explicit-zero usage across chat, session summary, and session detail surfaces.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	marshalSurfaces := func(id string, usage mo.Option[execution.SessionUsage]) []string {
		t.Helper()
		var c chat.State
		c.SessionUsage = usage
		chatBytes, marshalErr := json.Marshal(mapChat(mo.Some(c), false))
		require.NoError(t, marshalErr)
		sum := makeSessionSummary(id, now)
		sum.SessionUsage = usage
		sumBytes, marshalErr := json.Marshal(mapWebSessionSummary(&sum, false))
		require.NoError(t, marshalErr)
		det := &SessionDetail{
			Summary:       sum,
			Backend:       "codex",
			Driver:        "codex_app_server",
			Model:         mo.None[string](),
			Thinking:      mo.None[string](),
			LastEventSeq:  1,
			HasRuntime:    false,
			Response:      mo.None[string](),
			TurnStartedAt: mo.None[time.Time](),
		}
		detBytes, marshalErr := json.Marshal(mapWebSessionDetail(det, false))
		require.NoError(t, marshalErr)
		return []string{string(chatBytes), string(sumBytes), string(detBytes)}
	}

	// Assert absent omits usage while explicit zero attaches the mapped usage object on every surface.
	for _, raw := range marshalSurfaces("sf-absent", mo.None[execution.SessionUsage]()) {
		require.NotContains(t, raw, `"usage"`)
	}
	for _, raw := range marshalSurfaces("sf-zero", zeroUsage) {
		require.Contains(t, raw, `"usage":`+string(zeroJSON))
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
		CanRefreshModels:     false,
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

// TestLaunchControlsAndWorkflowOptionsRoutes checks launch and refresh routes and wire mappings.
func TestLaunchControlsAndWorkflowOptionsRoutes(t *testing.T) {
	t.Parallel()

	// Arrange a controller with mocked WorkbenchUsecase.
	ctrl := gomock.NewController(t)
	wb := NewMockWorkbenchUsecase(ctrl)
	svc := New(nil, nil, nil, wb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	updatedAt := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)

	wb.EXPECT().WorkflowOptions(gomock.Any()).Return(WorkflowOptions{
		Revision:  "rev-wf",
		Workflows: []WorkflowOption{{ID: "coding", Description: "Implement changes"}},
	}, nil)
	wb.EXPECT().LaunchOptions(gomock.Any()).Return(LaunchOptions{
		Configurations: []string{"codex"},
		Orchestrators: []LaunchOrchestrator{
			{
				Name: "codex",
				Catalog: chat.CatalogSnapshot{
					Models: []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
					Images: map[string]chat.ImageLimits{
						"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
					},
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
		Directories:     []string{"/repo"},
		Workflows:       []string{"coding"},
		WorkflowOptions: []WorkflowOption{{ID: "coding", Description: "Implement changes"}},
		Revision:        "rev-1",
	}, nil)
	wb.EXPECT().RefreshOrchestrator(gomock.Any(), "codex", "rev-1").Return(LaunchOrchestrator{
		Name: "codex",
		Catalog: chat.CatalogSnapshot{
			Models:     []chat.Model{{Name: "gpt-5.4", Thinking: nil, ModelOnly: true}},
			Images:     nil,
			ImageKnown: true,
		},
		DefaultSelection:    mo.None[chat.Selection](),
		ConfiguredSelection: mo.None[chat.Selection](),
		CanRefreshModels:    true,
		CatalogUpdatedAt:    mo.Some(updatedAt),
	}, nil)
	wb.EXPECT().RefreshOrchestrator(gomock.Any(), "missing", "rev-1").Return(
		LaunchOrchestrator{},
		ErrUnknownOrchestrator,
	)
	wb.EXPECT().RefreshOrchestrator(gomock.Any(), "codex", "stale").Return(LaunchOrchestrator{}, CommandError{
		Cause:    errors.New("revision changed"),
		Field:    "revision",
		Recovery: "Review.",
		Conflict: true,
		Current:  mo.None[chat.State](),
	})
	wb.EXPECT().RefreshOrchestrator(gomock.Any(), "codex", "boom").Return(LaunchOrchestrator{}, UpstreamError{
		Cause: errors.New("probe failed"),
	})

	refreshedState := chat.State{
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
		Stopping:     false,
		ID:           "task-1",
		Epoch:        1,
		Version: execution.Version{
			Revision:  2,
			AttemptID: 0,
		},
		Status:              chat.Starting,
		Delivery:            "",
		Outcome:             mo.None[execution.Outcome](),
		StoppedBy:           mo.None[string](),
		Diagnostic:          "",
		Blocked:             false,
		ClosedToCorrections: false,
		Controls: chat.Controls{
			LastID:               0,
			QueueRevision:        0,
			SteeringRevision:     0,
			EditItemID:           0,
			EditOwner:            "",
			EncodedOverflow:      "",
			EncodedOverflowModel: "",
			Paused:               false,
			Capabilities: chat.Capabilities{
				Images:          nil,
				SteerImages:     false,
				Revision:        0,
				Effective:       mo.None[chat.Selection](),
				Models:          []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     true,
				ImageKnown:      true,
			},
			SettingsRevision: 0,
			UsedRevision:     0,
			Desired:          mo.None[chat.Selection](),
			Hold: mo.Some(chat.HoldNotice{
				Kind:   chat.HoldSelection,
				Reason: "retired",
				Selection: mo.Some(chat.Selection{
					Model:    "old",
					Thinking: "high",
				}),
				ItemID: 7,
			}),
		},
		Queue:      nil,
		Compaction: mo.None[string](),
		Active:     mo.None[chat.Action](),
		ConfiguredSelection: mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}),
		LaunchFailed: true,
	}
	wb.EXPECT().RefreshChatModels(gomock.Any(), "task-1").Return(refreshedState, true, nil)
	wb.EXPECT().RefreshChatModels(gomock.Any(), "absent").Return(chat.State{}, false, ErrUnknownTask)
	wb.EXPECT().RefreshChatModels(gomock.Any(), "upstream").Return(chat.State{}, false, UpstreamError{
		Cause: errors.New("live refresh failed"),
	})

	// Act on workflow-options, launch-options, orchestrator refresh, task refresh, and CreateTask validation.
	wfRes := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/workflow-options", "")
	require.Equal(t, http.StatusOK, wfRes.Code)
	var wfBody webapi.WebWorkflowOptions
	require.NoError(t, json.Unmarshal(wfRes.Body.Bytes(), &wfBody))
	require.Equal(t, "rev-wf", wfBody.Revision)
	require.Equal(t, []webapi.WebWorkflowOption{{Id: "coding", Description: "Implement changes"}}, wfBody.Workflows)

	launchRes := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/launch-options", "")
	require.Equal(t, http.StatusOK, launchRes.Code)
	var launchBody webapi.WebLaunchOptions
	require.NoError(t, json.Unmarshal(launchRes.Body.Bytes(), &launchBody))
	require.NotNil(t, launchBody.Orchestrators)
	require.Len(t, *launchBody.Orchestrators, 1)
	require.Equal(t, "codex", (*launchBody.Orchestrators)[0].Name)
	require.NotNil(t, launchBody.WorkflowOptions)
	require.Len(t, *launchBody.WorkflowOptions, 1)

	orchPath := "/api/v1/web/orchestrators/codex/models/refresh"
	orchOK := workspaceHTTP(t, svc, http.MethodPost, orchPath, `{"revision":"rev-1"}`)
	require.Equal(t, http.StatusOK, orchOK.Code)
	var orchBody webapi.WebLaunchOrchestrator
	require.NoError(t, json.Unmarshal(orchOK.Body.Bytes(), &orchBody))
	require.Equal(t, new(true), orchBody.Models[0].ModelOnly)

	missingOrchPath := "/api/v1/web/orchestrators/missing/models/refresh"
	require.Equal(t, http.StatusNotFound,
		workspaceHTTP(t, svc, http.MethodPost, missingOrchPath, `{"revision":"rev-1"}`).Code)
	require.Equal(t, http.StatusConflict,
		workspaceHTTP(t, svc, http.MethodPost, orchPath, `{"revision":"stale"}`).Code)
	require.Equal(t, http.StatusBadGateway,
		workspaceHTTP(t, svc, http.MethodPost, orchPath, `{"revision":"boom"}`).Code)

	taskOK := workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks/task-1/models/refresh", "")
	require.Equal(t, http.StatusOK, taskOK.Code)
	var chatBody webapi.WebChat
	require.NoError(t, json.Unmarshal(taskOK.Body.Bytes(), &chatBody))
	require.Equal(t, new(true), chatBody.LaunchFailed)
	require.Equal(t, new(true), chatBody.Controls.CanRefreshModels)
	require.Equal(t, new(true), chatBody.Controls.CanEditSettings)
	require.Equal(t, new(true), chatBody.Controls.Provisional)
	require.NotNil(t, chatBody.Controls.ConfiguredSelection)
	require.NotNil(t, chatBody.Controls.Hold)
	require.Equal(t, webapi.WebHoldNoticeKind("selection"), chatBody.Controls.Hold.Kind)
	require.EqualValues(t, 7, chatBody.Controls.Hold.ItemId)

	require.Equal(t, http.StatusNotFound,
		workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks/absent/models/refresh", "").Code)
	require.Equal(t, http.StatusBadGateway,
		workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks/upstream/models/refresh", "").Code)

	// Assert CreateTask rejects whitespace-only model/thinking or thinking without model with 400.
	badModel := `{"operation_id":"op-1","configuration":"codex","cwd":"/repo",` +
		`"physical_cwd":"/repo","revision":"rev-1","model":"   "}`
	badThinking := `{"operation_id":"op-1","configuration":"codex","cwd":"/repo",` +
		`"physical_cwd":"/repo","revision":"rev-1","thinking":"high"}`
	require.Equal(t, http.StatusBadRequest, workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks", badModel).Code)
	require.Equal(
		t,
		http.StatusBadRequest,
		workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/tasks", badThinking).Code,
	)
}
