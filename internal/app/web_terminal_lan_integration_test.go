//go:build integration

package app

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestWebTerminalLANAdmission verifies the real LAN and upgrade handlers without binding a LAN address.
func TestWebTerminalLANAdmission(t *testing.T) {
	t.Parallel()
	const (
		tab           = "tab"
		foreignOrigin = "http://foreign.example"
		originHeader  = "Origin"
		fetchSite     = "Sec-Fetch-Site"
	)
	// Arrange the real Web router behind LAN admission, with no permitted attachment yet.
	uc := NewMockTerminalUsecase(gomock.NewController(t))
	router := webcontroller.New(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		uc,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	server := httptest.NewServer(httpcontroller.ProtectWebHandler(config.WebModeLAN, "", router))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	address := terminalSocketURL(server.URL, tab)
	options := websocket.DialOptions{
		HTTPClient: server.Client(),
		HTTPHeader: http.Header{originHeader: {foreignOrigin}, fetchSite: {"cross-site"}},
		Host:       "", Subprotocols: nil, CompressionMode: websocket.CompressionDisabled, CompressionThreshold: 0,
		OnPingReceived: nil, OnPongReceived: nil,
	}

	// Act by attempting a cross-site GET upgrade.
	conn, response, err := websocket.Dial(ctx, address, &options)
	if conn != nil {
		_ = conn.CloseNow()
	}

	// Assert the Web router received the request, but the library rejected it before any attach call.
	require.Error(t, err)
	require.Nil(t, conn)
	require.NotNil(t, response)
	defer closeBody(t, response)
	require.Equal(t, http.StatusForbidden, response.StatusCode)
	require.NotEmpty(t, response.Header.Get("Content-Security-Policy"))

	// Arrange a matching Origin and expect exactly one attachment attempt for this tab.
	uc.EXPECT().AttachTerminal(gomock.Any(), tab, mo.None[webcontroller.TerminalSize]()).
		Return(nil, webcontroller.ErrUnknownTerminal)
	options.HTTPHeader = http.Header{originHeader: {server.URL}, fetchSite: {"same-origin"}}

	// Act by upgrading from the same origin.
	accepted, response, err := websocket.Dial(ctx, address, &options)
	if response != nil && response.Body != nil {
		defer closeBody(t, response)
	}
	require.NoError(t, err)
	defer func() { _ = accepted.CloseNow() }()

	// Assert protocol switching and the control response from the attachment attempt.
	require.Equal(t, http.StatusSwitchingProtocols, response.StatusCode)
	var control map[string]any
	require.NoError(t, json.Unmarshal(readTerminalControl(t, ctx, accepted), &control))
	require.Equal(t, terminalErrorType, control["type"])
}
