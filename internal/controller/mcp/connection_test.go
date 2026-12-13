//go:build integration

package mcp

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestConnectionBinding checks that later queries do not replace the registration in the SDK tool context.
func TestConnectionBinding(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"2025-11-25", "2025-06-18"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()

			// Arrange the real SDK controller with a test-only observation at tool entry.
			const (
				originalAgent  = "reviewer"
				token          = "test-token"
				appVersion     = "v0.2.0"
				callToolMethod = "tools/call"
			)
			mocks := gomock.NewController(t)
			catalog := NewMockCatalogUsecase(mocks)
			reg := state.Registration{
				Name:      originalAgent,
				Delegated: false,
			}
			delegation := NewMockDelegationUsecase(mocks)
			delegation.EXPECT().AdmitRegistration(gomock.Any(), reg).Return(true, nil)
			delegation.EXPECT().Initialize(gomock.Any(), gomock.Any()).Return(Initialization{Token: token}, nil)
			catalog.EXPECT().WorkflowCatalog().Return(config.WorkflowCatalog{})
			service := New(catalog, delegation, nil, appVersion)
			bindings := make(chan any, 1)
			service.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if method == callToolMethod {
						bindings <- ctx.Value(connectionKey{})
					}
					return next(ctx, method, req)
				}
			})
			server := httptest.NewServer(service)
			t.Cleanup(server.Close)
			t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			headers := make(http.Header)

			const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
				`{"protocolVersion":%q,"capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
			status, reply, body := sendMCPRequest(
				t, ctx, server, http.MethodPost, headers, fmt.Sprintf(handshake, version),
			)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var negotiated struct {
				Result mcp.InitializeResult `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &negotiated))
			require.Equal(t, version, negotiated.Result.ProtocolVersion)
			require.Equal(t, appVersion, negotiated.Result.ServerInfo.Version)
			session := reply.Get(sessionHeader)
			require.NotEmpty(t, session)

			require.NotNil(t, negotiated.Result.Capabilities.Tools)
			require.False(t, negotiated.Result.Capabilities.Tools.ListChanged)
			require.NotNil(t, negotiated.Result.Capabilities.Prompts)
			require.False(t, negotiated.Result.Capabilities.Prompts.ListChanged)

			// Act on the established session with a different selector.
			headers.Set(sessionHeader, session)

			const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
			status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, initialized)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			const newerVersion = "2026-07-28"
			headers.Set(protocolHeader, newerVersion)
			status, _, body = sendMCPRequest(t, ctx, server, http.MethodDelete, headers, "")
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			headers.Set(protocolHeader, version)
			// Act and assert: prompt support is advertised but the catalog is empty.
			const prompts = `{"jsonrpc":"2.0","id":3,"method":"prompts/list","params":{}}`
			status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, prompts)
			require.Equal(t, http.StatusOK, status)
			var listed struct {
				Result struct {
					Prompts []any `json:"prompts"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(body, &listed))
			require.Equal(t, []any{}, listed.Result.Prompts)

			// Act through the bound main registration.
			const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"subagent_init"}}`
			status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

			// Assert the tool sees the original registration and the session still accepts calls.
			select {
			case bound := <-bindings:
				require.Equal(t, reg, bound)
			default:
				t.Fatal("tool call did not reach SDK middleware")
			}
			require.Equal(t, http.StatusOK, status, "%s", body)
			require.Contains(t, string(body), token)
		})
	}
}

// sendMCPRequest sends one Streamable HTTP request and reads its full response.
func sendMCPRequest(
	t *testing.T, ctx context.Context, server *httptest.Server, method string, headers http.Header, payload string,
) (int, http.Header, []byte) {
	t.Helper()
	query := "?agent=reviewer"
	if headers.Get(sessionHeader) != "" {
		query = "?delegated=*"
	}
	req, err := http.NewRequestWithContext(ctx, method, server.URL+Path+query, strings.NewReader(payload))
	require.NoError(t, err)
	req.Header = headers.Clone()
	const (
		acceptHeader      = "Accept"
		contentTypeHeader = "Content-Type"
		jsonType          = "application/json"
		streamableTypes   = jsonType + ", text/event-stream"
	)
	req.Header.Set(acceptHeader, streamableTypes)
	req.Header.Set(contentTypeHeader, jsonType)
	resp, err := server.Client().Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, body
}
