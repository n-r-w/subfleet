//go:build integration

package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestShutdownDrainsAdmittedCall checks closed admission while initialization and a wait are canceled and drained.
func TestShutdownDrainsAdmittedCall(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		// Arrange a real Streamable HTTP session and two delegates held until the test releases them.
		const (
			protocol      = "2025-11-25"
			acceptHeader  = "Accept"
			contentType   = "Content-Type"
			jsonType      = "application/json"
			acceptedTypes = jsonType + ", text/event-stream"
			handshake     = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
				`{"protocolVersion":%q,"capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
			initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
			call        = `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"init"}}`
			waitCall    = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"subagent_wait",` +
				`"arguments":{"orchestrator_token":"token","session_ids":["sf-1"],"timeout_seconds":60}}}`
		)
		mocks := gomock.NewController(t)
		usecase := NewMockUsecase(mocks)
		initializing := make(chan context.Context, 1)
		waiting := make(chan context.Context, 1)
		release := make(chan struct{}, 2)
		usecase.EXPECT().
			Initialize(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(ctx context.Context, _ Caller, _ mo.Option[string]) (Initialization, error) {
				initializing <- ctx
				<-release
				return Initialization{}, ctx.Err()
			})
		usecase.EXPECT().
			WaitSubagents(
				gomock.Any(),
				Caller{
					Credentials: delegation.Credentials{
						SessionID: mo.None[string](),
						Token:     "token",
					},
					Binding:    mo.None[delegation.ManagedBinding](),
					WaitPolicy: delegation.WaitPolicy{},
				},
				gomock.Any(),
				gomock.Any(),
			).
			DoAndReturn(
				func(
					ctx context.Context,
					_ Caller,
					_ WaitRequest,
					_ func(context.Context, WaitProgress),
				) (WaitResult, error) {
					waiting <- ctx
					<-release
					return WaitResult{}, ctx.Err()
				},
			)
		service := New(usecase, "test")
		defer func() { require.NoError(t, service.CloseSessions()) }()
		defer close(release)

		// In-memory HTTP requests let synctest observe quiescence without waiting on sockets.
		post := func(session, payload string) *httptest.ResponseRecorder {
			request := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				mcpwire.Path,
				strings.NewReader(payload),
			)
			request.Header.Set("Authorization", "Bearer subfleet-bridge")
			request.Header.Set(acceptHeader, acceptedTypes)
			request.Header.Set(contentType, jsonType)

			if session != "" {
				request.Header.Set(sessionHeader, session)
				request.Header.Set(protocolHeader, protocol)
			}
			response := httptest.NewRecorder()
			service.ServeHTTP(response, request)
			return response
		}
		response := post("", fmt.Sprintf(handshake, protocol))
		require.Equal(t, http.StatusOK, response.Code, "%s", response.Body)
		session := response.Header().Get(sessionHeader)
		require.NotEmpty(t, session)
		response = post(session, initialized)
		require.Equal(t, http.StatusAccepted, response.Code, "%s", response.Body)
		go post(session, fmt.Sprintf(call, 2))
		go post(session, waitCall)
		synctest.Wait()
		require.Len(t, initializing, 1, "init did not reach the delegate")
		require.Len(t, waiting, 1, "wait did not reach the delegate")
		initCtx, waitCtx := <-initializing, <-waiting

		// Act while both admitted calls are still held by their delegates.
		service.BeginShutdown()
		drained := make(chan struct{})
		go func() {
			service.Drain()
			close(drained)
		}()

		// Assert cancellation and rejection, and that drain cannot finish while the delegate is held.
		require.ErrorIs(t, initCtx.Err(), context.Canceled)
		require.ErrorIs(t, waitCtx.Err(), context.Canceled)
		require.NotErrorIs(t, context.Cause(waitCtx), context.Canceled)
		response = post(session, fmt.Sprintf(call, 4))
		require.Equal(t, http.StatusServiceUnavailable, response.Code, "%s", response.Body)
		synctest.Wait()
		select {
		case <-drained:
			t.Fatal("drain returned before the delegate was released")
		default:
		}

		// Release both delegates and assert drain finishes without constraining the interrupted HTTP replies.
		release <- struct{}{}
		release <- struct{}{}
		synctest.Wait()
		select {
		case <-drained:
		default:
			t.Fatal("drain did not finish after the delegate exited")
		}
	})
}
