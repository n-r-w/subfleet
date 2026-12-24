//go:build integration

package hookclient

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
)

// TestClientSessionStartAndRestoreRoundTrip verifies HTTP requests, DTO mapping, and non-200 error handling.
func TestClientSessionStartAndRestoreRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange a loopback test server implementing hook session-start and restore endpoints.
	tok := "sfo_roundtrip"
	subDesc := "Active helper"
	sharedPrompt := "shared"
	goal := "verify"
	prompt := "run checks"
	guidance := "Call workflow_exit."
	var (
		gotStartReq   operator.HookSessionStartRequest
		gotRestoreReq operator.HookRestoreRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/hooks/session-start":
			if err := json.UnmarshalRead(r.Body, &gotStartReq); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			subs := []operator.HookSubagent{{Name: "extractor", Description: "Collect facts"}}
			wfs := []operator.HookWorkflow{{Id: "coding", Description: "Coding workflow"}}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, operator.HookSessionStartResponse{
				OrchestratorInstructions: nil,
				OrchestratorToken:        &tok,
				Subagents:                &subs,
				Workflows:                &wfs,
			})
		case "/api/v1/hooks/restore":
			if err := json.UnmarshalRead(r.Body, &gotRestoreReq); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sessions := []operator.HookSubagentStatus{{
				SessionId:   "sf-child",
				Agent:       "extractor",
				Status:      "running",
				Description: &subDesc,
			}}
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, operator.HookRestoreResponse{
				OrchestratorInstructions: nil,
				OrchestratorToken:        &tok,
				Sessions:                 &sessions,
				Subagents:                nil,
				Workflows:                nil,
				WorkflowRun: &operator.HookWorkflowRun{
					RunId:        "run-1",
					WorkflowId:   "coding",
					Revision:     2,
					Status:       "active",
					SharedPrompt: &sharedPrompt,
					Guidance:     &guidance,
					Stage: operator.HookWorkflowStage{
						Id:     "verify",
						Final:  true,
						Goal:   &goal,
						Prompt: &prompt,
						Transitions: []operator.HookWorkflowEdge{{
							To:      "implement",
							Type:    "rework",
							Grounds: []operator.HookWorkflowGround{{Id: "defect", When: "failed"}},
						}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL, 10*time.Second)

	// Act & Assert SessionStart round-trips and maps all fields.
	startResp, err := client.SessionStart(t.Context(), clienthook.SessionStartRequest{
		SessionID: mo.None[string](),
		CWD:       " /repo ",
	})
	require.NoError(t, err)
	require.NotNil(t, gotStartReq.Cwd)
	require.Equal(t, "/repo", *gotStartReq.Cwd)
	require.Nil(t, gotStartReq.SessionId)
	require.Equal(t, tok, startResp.OrchestratorToken)
	require.Equal(t, []clienthook.Subagent{{Name: "extractor", Description: "Collect facts"}}, startResp.Subagents)
	require.Equal(t, []clienthook.Workflow{{ID: "coding", Description: "Coding workflow"}}, startResp.Workflows)

	// Act & Assert Restore round-trips and maps active workflow run and child sessions.
	restoreResp, err := client.Restore(t.Context(), clienthook.RestoreRequest{
		SessionID:         mo.Some("sf-bound"),
		OrchestratorToken: tok,
	})
	require.NoError(t, err)
	require.NotNil(t, gotRestoreReq.OrchestratorToken)
	require.Equal(t, tok, *gotRestoreReq.OrchestratorToken)
	require.NotNil(t, gotRestoreReq.SessionId)
	require.Equal(t, "sf-bound", *gotRestoreReq.SessionId)
	require.Equal(t, tok, restoreResp.OrchestratorToken)
	require.Len(t, restoreResp.Sessions, 1)
	require.Equal(t, "sf-child", restoreResp.Sessions[0].SessionID)
	require.Equal(t, subDesc, restoreResp.Sessions[0].Description)
	run, ok := restoreResp.WorkflowRun.Get()
	require.True(t, ok)
	require.Equal(t, "run-1", run.RunID)
	require.Equal(t, "verify", run.Stage.ID)
	require.True(t, run.Stage.Final)
	require.Equal(t, guidance, run.Guidance)
	require.Len(t, run.Stage.Transitions, 1)
	require.Equal(t, "defect", run.Stage.Transitions[0].Grounds[0].ID)

	// Arrange server returning HTTP 500 and verify error handling.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errSrv.Close)

	errClient := New(errSrv.URL, 10*time.Second)
	_, err = errClient.SessionStart(t.Context(), clienthook.SessionStartRequest{})
	require.Error(t, err)
	_, err = errClient.Restore(t.Context(), clienthook.RestoreRequest{})
	require.Error(t, err)
}
