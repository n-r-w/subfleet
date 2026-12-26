//go:build integration

package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// managedDiscoveryTransport supplies the injected bridge identity to the SDK HTTP client.
type managedDiscoveryTransport struct {
	// proof binds discovery to the fixture's managed handle.
	proof string
}

// RoundTrip adds the bridge headers to a copy of the request.
func (t managedDiscoveryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	r.Header.Set(mcpwire.ManagedProofHeader, t.proof)
	return http.DefaultTransport.RoundTrip(r)
}

// discoverGenericManaged lists tools on the real daemon without requiring the test binary to run as a CLI.
func discoverGenericManaged(t *testing.T, raw jsontext.Value) {
	t.Helper()
	var params struct {
		Servers []handshake.MCPServer `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal(raw, &params))
	require.Len(t, params.Servers, 1)
	spec := params.Servers[0]
	require.Len(t, spec.Args, 3)
	var proof string
	for _, v := range spec.Env {
		if v.Name == configenv.ManagedProofEnv {
			proof = v.Value
		}
	}
	require.NotEmpty(t, proof)
	client := mcp.NewClient(&mcp.Implementation{
		Name: "generic-acp-fixture", Version: "1", Title: "", WebsiteURL: "", Icons: nil, Description: "",
	}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: spec.Args[2] + mcpwire.Path,
		HTTPClient: &http.Client{
			Transport:     managedDiscoveryTransport{proof: proof},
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
	_, err = session.ListTools(t.Context(), nil)
	require.NoError(t, err)
}
