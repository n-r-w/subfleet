//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestWaitDiscoveryAndOmission verifies private wait discovery, raw calls and structured error scope.
func TestWaitDiscoveryAndOmission(t *testing.T) {
	t.Parallel()
	// Arrange one SDK registry shared by concurrent clients with distinct policies.
	const proof = "bounded-test-proof"
	binding := delegation.ManagedBinding{
		Owner:             "orch-1",
		Epoch:             1,
		AutomaticDelivery: true,
	}
	policy := delegation.NewWaitPolicy(mo.Some(150 * time.Second))
	var continues atomic.Bool
	usecase := NewMockUsecase(gomock.NewController(t))
	usecase.EXPECT().VerifyBinding(gomock.Any(), proof).DoAndReturn(
		func(_ context.Context, _ string) (ManagedPrincipal, error) {
			return ManagedPrincipal{
				Binding:     binding,
				HasSessions: continues.Load(),
				HasRuns:     false,
				ToolsListed: func([]string) {},
				WaitPolicy:  policy,
			}, nil
		},
	).AnyTimes()
	usecase.EXPECT().ToolAccess(gomock.Any(), mo.None[string](), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ mo.Option[string], _ mo.Option[delegation.ManagedBinding]) (ToolAccess, error) {
			_, managed := ctx.Value(managedKey{}).(ManagedPrincipal)
			return ToolAccess{
				MemoryScope: 0,
				WaitPolicy:  delegation.WaitPolicy{},
				Subagents:   !managed || !continues.Load(),
				Workflows:   false,
				Init:        false,
			}, nil
		},
	).AnyTimes()
	service := New(usecase, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })
	for _, tc := range []struct {
		name    string
		managed bool
		caller  Caller
		seconds int
		ceiling *int
	}{
		{
			name: "bounded", managed: true, seconds: 150, ceiling: new(150),
			caller: Caller{
				Credentials: delegation.Credentials{
					SessionID: mo.None[string](),
					Token:     "managed",
				},
				Binding:    mo.Some(binding),
				WaitPolicy: policy,
			},
		},
		{
			name: "unbounded", managed: false, seconds: 1800, ceiling: nil,
			caller: Caller{
				Credentials: delegation.Credentials{
					SessionID: mo.None[string](),
					Token:     "external",
				},
				Binding:    mo.None[delegation.ManagedBinding](),
				WaitPolicy: delegation.WaitPolicy{},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a real streamable HTTP session and a settled target at the use case boundary.
			const target = "sf-1"
			usecase.EXPECT().WaitSubagents(gomock.Any(), tc.caller, WaitRequest{
				LocalIDs: []string{target},
				Timeout:  mo.None[time.Duration](),
			}, gomock.Any()).Return(WaitResult{
				TimedOut:         false,
				Results:          nil,
				InactiveLocalIDs: []string{target},
			}, nil)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
				if tc.managed {
					r.Header.Set(mcpwire.ManagedProofHeader, proof)
				}
				service.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			//nolint:exhaustruct_v5 // The SDK defaults optional client metadata and transport settings.
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			//nolint:exhaustruct_v5 // Only the endpoint is needed for this transport.
			session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: server.URL}, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = session.Close() })

			// Act and assert: both discovery paths advertise the caller's policy.
			assertWaitSchema(t, session, tc.seconds, tc.ceiling)
			if tc.managed {
				continues.Store(true)
				assertWaitSchema(t, session, tc.seconds, tc.ceiling)
			}
			// Act by omitting the advertised timeout from the real SDK call.
			//nolint:exhaustruct_v5 // Optional SDK request metadata is not used.
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: toolWait, Arguments: map[string]any{
				"orchestrator_token": tc.caller.Credentials.Token, "session_ids": []string{target},
			}})
			// Assert the SDK passed absence to the use case rather than injecting the discovery default.
			require.NoError(t, err)
			require.False(t, result.IsError)

			var reply waitOutput
			raw, err := json.Marshal(result.StructuredContent)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &reply))
			require.NotNil(t, reply.Results)
			require.Empty(t, reply.Results)
			require.Equal(t, []string{target}, reply.InactiveSessionIDs)
			require.NotEmpty(t, reply.Notice)

			// Act by attempting a follow-up that the service rejects as unread.
			const message = "Follow up"
			usecase.EXPECT().SendSubagent(gomock.Any(), tc.caller, target, message).
				Return(delegation.UnreadResult.WithDiagnostic("unread test result"))
			//nolint:exhaustruct_v5 // The SDK defaults optional request metadata.
			result, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: toolSend, Arguments: map[string]any{
				"orchestrator_token": tc.caller.Credentials.Token, "session_id": target, "message": message,
			}})
			// Assert the adapter-only field travels in structured content, not text or metadata.
			require.NoError(t, err)
			require.True(t, result.IsError)
			require.Empty(t, result.Meta)
			require.NotContains(t, result.Content[0].(*mcp.TextContent).Text, `"disposition"`)
			if tc.managed {
				require.Equal(t, "unread", result.StructuredContent.(map[string]any)["disposition"])
			} else {
				require.NotContains(t, result.StructuredContent, "disposition")
			}
		})
	}
}

// assertWaitSchema reads the effective default and optional ceiling from public discovery.
func assertWaitSchema(t *testing.T, session *mcp.ClientSession, seconds int, ceiling *int) {
	t.Helper()
	for tool, err := range session.Tools(t.Context(), nil) {
		require.NoError(t, err)
		if tool.Name == toolWait {
			schema, err := json.Marshal(tool.InputSchema)
			require.NoError(t, err)
			var shape struct {
				Properties struct {
					Timeout struct {
						Default int  `json:"default"`
						Maximum *int `json:"maximum"`
					} `json:"timeout_seconds"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(schema, &shape))
			timeout := shape.Properties.Timeout
			require.Equal(t, seconds, timeout.Default)
			require.Equal(t, ceiling, timeout.Maximum)
			return
		}
	}
	t.Fatal("wait tool not discovered")
}
