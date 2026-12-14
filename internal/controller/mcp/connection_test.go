//go:build integration

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// sessionHeader addresses an established SDK session in transport checks.
const sessionHeader = "Mcp-Session-Id"

// TestConnectionBinding checks that later requests cannot switch the session ID in the SDK tool context.
func TestConnectionBinding(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"2025-11-25", "2025-06-18"} {
		for _, boundID := range []mo.Option[string]{mo.None[string](), mo.Some("sf-77")} {
			t.Run(version+"/"+boundID.OrElse("external"), func(t *testing.T) {
				t.Parallel()

				// Arrange the real SDK controller with a test-only observation at tool entry.
				const (
					token          = "test-token"
					appVersion     = "v0.2.0"
					callToolMethod = "tools/call"
				)
				mocks := gomock.NewController(t)
				catalog := NewMockCatalogUsecase(mocks)
				delegation := NewMockDelegationUsecase(mocks)
				var actor state.Identity
				actor.SessionID = boundID
				delegation.EXPECT().Identify(gomock.Any(), boundID).Return(actor, nil)
				delegation.EXPECT().Initialize(gomock.Any(), boundID).Return(Initialization{Token: token}, nil)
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
				headers.Set("Authorization", "Bearer subfleet-bridge")
				if id, present := boundID.Get(); present {
					headers.Set("X-Subfleet-Session-Id", id)
				}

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

				// Act on the established session with its original binding.
				headers.Set(sessionHeader, session)

				const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
				status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, initialized)
				require.Equal(t, http.StatusAccepted, status, "%s", body)
				const newerVersion = "2026-07-28"
				headers.Set(protocolHeader, newerVersion)
				status, _, body = sendMCPRequest(t, ctx, server, http.MethodDelete, headers, "")
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				headers.Set(protocolHeader, version)
				// Act and assert: changing or omitting the ID cannot use or close the session.
				for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
					for _, id := range []string{"sf-78", ""} {
						if id == boundID.OrEmpty() {
							continue
						}
						changed := headers.Clone()
						changed.Del("X-Subfleet-Session-Id")
						if id != "" {
							changed.Set("X-Subfleet-Session-Id", id)
						}
						status, _, body = sendMCPRequest(t, ctx, server, method, changed, initialized)
						require.Equal(t, http.StatusForbidden, status, "%s: %s", method, body)
					}
				}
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

				// Act through the original bridge.
				const call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"subagent_init"}}`
				status, _, body = sendMCPRequest(t, ctx, server, http.MethodPost, headers, call)

				// Assert the tool sees the original session ID and the session still accepts calls.
				select {
				case bound := <-bindings:
					require.Equal(t, boundID, bound)
				default:
					t.Fatal("tool call did not reach SDK middleware")
				}
				require.Equal(t, http.StatusOK, status, "%s", body)
				require.Contains(t, string(body), token)
			})
		}
	}
}

// TestSDKDiagnostics compares SDK failures on the daemon and agent channels.
//
//nolint:paralleltest // Capture the process log during SDK dispatch.
func TestSDKDiagnostics(t *testing.T) {
	// Arrange an initialized session that cannot dispatch the malformed calls to a use case.
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	mocks := gomock.NewController(t)
	catalog := NewMockCatalogUsecase(mocks)
	delegation := NewMockDelegationUsecase(mocks)
	delegation.EXPECT().Identify(gomock.Any(), mo.None[string]()).Return(state.Identity{}, nil)
	catalog.EXPECT().WorkflowCatalog().Return(config.WorkflowCatalog{})
	service := New(catalog, delegation, nil, "test")
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer subfleet-bridge")
	const handshake = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	status, reply, _ := sendMCPRequest(t, t.Context(), server, http.MethodPost, headers, handshake)
	require.Equal(t, http.StatusOK, status)
	headers.Set(sessionHeader, reply.Get(sessionHeader))
	headers.Set(protocolHeader, "2025-11-25")
	const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	status, _, _ = sendMCPRequest(t, t.Context(), server, http.MethodPost, headers, initialized)
	require.Equal(t, http.StatusAccepted, status)

	const (
		token   = "sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		extra   = "extra-" + token
		unknown = "unknown-" + token
	)
	for _, tc := range []struct{ name, arguments, original string }{
		{"subagent_init", `{"` + extra + `":true}`, extra},
		{unknown, "{}", unknown},
	} {
		// Act on an extra field or an unknown tool.
		log.Reset()
		const frame = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`
		request := fmt.Sprintf(frame, tc.name, tc.arguments)
		status, _, body := sendMCPRequest(t, t.Context(), server, http.MethodPost, headers, request)

		// Assert the operator can diagnose the original failure without the caller receiving its input back.
		require.Equal(t, http.StatusOK, status)
		require.NotContains(t, string(body), tc.original)
		require.Contains(t, log.String(), tc.original)
	}

	// Act by requesting a prompt page using a malformed cursor.
	log.Reset()
	const list = `{"jsonrpc":"2.0","id":3,"method":"prompts/list","params":{"cursor":"!` + token + `"}}`
	status, _, body := sendMCPRequest(t, t.Context(), server, http.MethodPost, headers, list)

	// Assert the operator retains the decoder cause, and the protocol error omits both it and the cursor.
	cause := base64.CorruptInputError(0).Error()
	require.Equal(t, http.StatusOK, status)
	require.NotContains(t, string(body), token)
	require.NotContains(t, string(body), cause)
	require.Contains(t, log.String(), cause)
}

// sendMCPRequest sends one Streamable HTTP request and reads its full response.
func sendMCPRequest(
	t *testing.T, ctx context.Context, server *httptest.Server, method string, headers http.Header, payload string,
) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, server.URL+Path, strings.NewReader(payload))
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
