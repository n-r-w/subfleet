//go:build integration

package mcp

import (
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// HTTPBinding carries the test-owned identity of a legitimate streamable HTTP connection.
type HTTPBinding struct {
	// Proof is the native launch's managed binding, not an orchestrator token.
	Proof string
	// Delegated is the session identifier supplied to the launched native worker.
	Delegated string
}

// RoundTrip forwards the request with its fixed connection identity.
func (x HTTPBinding) RoundTrip(req *http.Request) (*http.Response, error) {
	wire := req.Clone(req.Context())
	wire.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	if x.Proof != "" {
		wire.Header.Set(mcpwire.ManagedProofHeader, x.Proof)
	}
	if x.Delegated != "" {
		wire.Header.Set(mcpwire.DelegatedSessionHeader, x.Delegated)
	}
	return http.DefaultTransport.RoundTrip(wire)
}

// ConnectHTTP opens the public daemon route without starting an extra CLI bridge process.
func ConnectHTTP(t *testing.T, endpoint string, binding HTTPBinding) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{
		Name: "subfleet-http-fixture", Version: "1", Title: "", WebsiteURL: "", Icons: nil, Description: "",
	}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint + mcpwire.Path,
		HTTPClient: &http.Client{
			Transport:     binding,
			CheckRedirect: nil,
			Jar:           nil,
			Timeout:       0,
		},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
		OAuthHandler:         nil,
		MaxEventSize:         0,
	}
	session, err := client.Connect(t.Context(), transport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}
