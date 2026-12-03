//go:build integration

package runtime

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/api/operator"
	"github.com/n-r-w/subfleet-go/internal/app"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

// TestDiscovery checks both public surfaces with named instances and a persisted credential.
func TestDiscovery(t *testing.T) {
	t.Parallel()

	// Arrange an isolated catalog with successful, incompatible, absent, and failing prerequisites.
	dir := t.TempDir()
	cfg := discoveryConfig(t, dir)
	endpoint, stop := start(t, cfg)

	// Act on both public surfaces, with and without a credential.
	operatorEndpoint := strings.TrimSuffix(endpoint, "/mcp")
	checkMalformedOperatorQuery(t, operatorEndpoint, dir)
	client := connectDiscovery(t, endpoint)
	token := initialize(t, client)
	checkRejectedDiscovery(t, client)
	require.NoFileExists(t, filepath.Join(dir, "1.8.0"), "an unauthorized request must not probe")
	checkDiscovery(t, client, token)
	require.FileExists(t, filepath.Join(dir, probeMarker))
	require.FileExists(t, filepath.Join(dir, "1.8.0"))
	require.NoFileExists(t, filepath.Join(dir, "1.7.0"), "a hidden backend must not be probed")
	checkOperatorDiscovery(t, operatorEndpoint)
	require.NoError(t, client.Close())
	stop()

	// Assert that a new connection can use the persisted credential after restart.
	endpoint, _ = start(t, cfg)
	checkDiscovery(t, connectDiscovery(t, endpoint), token)
}

// probeMarker records that at least one test-owned probe executable ran.
const probeMarker = "probe-started"

// discoveryConfig writes fixture executables and loads YAML through the daemon loader.
func discoveryConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	cli := filepath.Join(dir, "cli")
	require.NoError(t, os.Mkdir(cli, 0o700))
	for name, script := range map[string]string{
		"pi":        `test "$#:$1" = '1:--version' || exit 99; : > "$MARKERS/$RELEASE"; printf '%s\n' "$RELEASE"`,
		"codex":     `test "$CODEX_HOME" = "$EXPECTED_HOME" || exit 99; printf 'codex-cli %s\n' "$RELEASE"`,
		"agy":       `printf 'Antigravity CLI version 1.5.22\n'`,
		"agy-colon": `printf 'Antigravity CLI version: 1.5.22\n'`,
		"tmux":      `exit 99`,
		"broken":    `printf 'original failure: (detail)!\nsecond line\n' >&2; exit 23`,
		"malformed": `printf 'no version here\n'; printf 'diagnostic!\n' >&2`,
	} {
		const prelude = "#!/bin/sh\n" + `: > "${0%/*}/` + probeMarker + `"` + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(prelude+script+"\n"), 0o700))
	}
	path := filepath.Join(dir, "subfleet.yaml")
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf(discoveryYAML, dir, cli)), 0o600))
	cfg, err := app.LoadConfig(path)
	require.NoError(t, err)
	return cfg
}

// discoveryYAML gives named installations their own probe settings and configures caller policies.
const discoveryYAML = `server: {port: 0, state_dir: state, strict_callers: true, max_depth: 1}
backends:
  good: {type: pi, bin: ./pi, extra_args: [not-for-probe], env: {RELEASE: '1.7.0', MARKERS: %[1]q}}
  other: {type: pi, bin: pi, env: {PATH: %[1]q, RELEASE: '1.8.0', MARKERS: %[1]q}}
  old: {type: codex, bin: ./codex, codex_home: cli, env: {CODEX_HOME: wrong, EXPECTED_HOME: %[2]q, RELEASE: '0.135.0'}}
  current: {type: codex, bin: ./codex, env: {CODEX_HOME: %[2]q, EXPECTED_HOME: %[2]q, RELEASE: '0.172.0'}}
  terminal: {type: antigravity, bin: ./agy, data_dir: cli, agents_dir: cli, env: {PATH: %[1]q}}
  terminal-colon: {type: antigravity, bin: ./agy-colon, data_dir: cli, agents_dir: cli, env: {PATH: %[1]q}}
  no-tmux: {type: antigravity, bin: ./agy, data_dir: cli, agents_dir: cli, env: {PATH: %[2]q}}
  absent: {type: pi, bin: ./absent}
  broken: {type: pi, bin: ./broken}
  malformed: {type: antigravity, bin: ./malformed, data_dir: cli, agents_dir: cli, env: {PATH: %[1]q}}
agents:
  private: {backend: good, description: Private}
  reviewer: {backend: other, description: Review}
  too-old: {backend: old, description: Old Codex}
  term: {backend: terminal, description: Terminal}
  term-colon: {backend: terminal-colon, description: Terminal with colon}
  unknown-version: {backend: malformed, description: Malformed version}
  unavailable: {backend: absent, description: Missing executable}
  failed: {backend: broken, description: Failed version probe}
callers:
  default: {allowed_agents: '*'}
  limited: {allowed_agents: [reviewer, too-old, term, term-colon, unknown-version, unavailable, failed]}
`

// connectDiscovery sends different caller and depth headers after the handshake.
func connectDiscovery(t *testing.T, endpoint string) *mcp.ClientSession {
	t.Helper()
	//nolint:exhaustruct_v5 // The SDK defaults the optional client settings.
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	//nolint:exhaustruct_v5 // The SDK uses its standard retry and streaming settings.
	session, err := client.Connect(
		t.Context(),
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{
			Transport: discoveryTransport{}, CheckRedirect: nil, Jar: nil, Timeout: 0,
		}},
		nil,
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// discoveryTransport attempts to change the caller and depth on established requests.
type discoveryTransport struct{}

// RoundTrip supplies initial settings or an invalid replacement depth.
func (discoveryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if req.Header.Get("Mcp-Session-Id") == "" {
		req.Header.Set("X-Subfleet-Caller", "limited")
		req.Header.Set("X-Subfleet-Depth", "30")
	} else {
		req.Header.Set("X-Subfleet-Caller", "default")
		req.Header.Set("X-Subfleet-Depth", "invalid")
	}
	return http.DefaultTransport.RoundTrip(req)
}

// discoveryParams builds one discovery request using the public MCP arguments.
func discoveryParams(args map[string]string) *mcp.CallToolParams {
	//nolint:exhaustruct_v5 // No optional tool-call metadata is needed.
	return &mcp.CallToolParams{Name: "list_subagents", Arguments: args}
}

// checkDiscovery asserts that only available roles permitted for the initial caller are returned.
func checkDiscovery(t *testing.T, client *mcp.ClientSession, token string) {
	t.Helper()
	result, err := client.CallTool(t.Context(), discoveryParams(map[string]string{"orchestrator_token": token}))
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	assert.JSONEq(t, `{"subagents":[
		{"name":"reviewer","description":"Review"},
		{"name":"term","description":"Terminal"},
		{"name":"term-colon","description":"Terminal with colon"}
	]}`, string(data))
}

// checkRejectedDiscovery asserts that missing, empty, and unissued credentials return no catalog.
func checkRejectedDiscovery(t *testing.T, client *mcp.ClientSession) {
	t.Helper()
	missing, err := client.CallTool(t.Context(), discoveryParams(map[string]string{}))
	require.NoError(t, err)
	require.True(t, missing.IsError)
	require.Empty(t, missing.StructuredContent)
	for _, token := range []string{"", "unissued-token"} {
		result, callErr := client.CallTool(t.Context(), discoveryParams(map[string]string{"orchestrator_token": token}))
		require.NoError(t, callErr)
		require.True(t, result.IsError)
		require.Equal(t, map[string]any{"error": "invalid orchestrator token"}, result.StructuredContent)
		require.Contains(t, result.Content[0].(*mcp.TextContent).Text, "invalid orchestrator token")
	}
}

// checkMalformedOperatorQuery checks the typed syntax error before any catalog probes can run.
func checkMalformedOperatorQuery(t *testing.T, endpoint, dir string) {
	t.Helper()

	// Arrange raw queries that a normal generated request would encode before sending.
	client, err := operator.NewClientWithResponses(endpoint)
	require.NoError(t, err)
	for _, tc := range []struct{ query, cause string }{
		{"caller=limited;unused=1", "invalid semicolon separator in query"},
		{"caller=limited%2", `invalid URL escape "%2"`},
	} {
		// Act without re-encoding the query.
		invalid, err := client.GetAgentsWithResponse(
			t.Context(),
			nil,
			func(_ context.Context, req *http.Request) error {
				req.URL.RawQuery = tc.query
				return nil
			},
		)

		// Assert that the parser diagnostic replaces the catalog and no executable starts.
		require.NoError(t, err, tc.query)
		require.NoFileExists(t, filepath.Join(dir, probeMarker), tc.query)
		require.Equal(t, http.StatusBadRequest, invalid.StatusCode(), tc.query)
		require.Equal(t, "application/json", invalid.HTTPResponse.Header.Get("Content-Type"), tc.query)
		require.NotNil(t, invalid.JSON400, tc.query)
		require.Nil(t, invalid.JSON200, tc.query)
		require.Contains(t, invalid.JSON400.Error, tc.cause, tc.query)
	}
}

// checkOperatorDiscovery uses the generated client to compare health and catalog results.
func checkOperatorDiscovery(t *testing.T, endpoint string) {
	t.Helper()
	client, err := operator.NewClientWithResponses(endpoint)
	require.NoError(t, err)
	health, err := client.GetHealthWithResponse(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, health.StatusCode())
	require.NotNil(t, health.JSON200)
	require.True(t, health.JSON200.Ok)
	checkBackendHealth(t, health.JSON200.Backends)

	agents, err := client.GetAgentsWithResponse(t.Context(), &operator.GetAgentsParams{Caller: new("limited")})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, agents.StatusCode())
	require.NotNil(t, agents.JSON200)
	require.Equal(t, new("limited"), agents.JSON200.Caller)
	var names []string
	for index := range agents.JSON200.Agents {
		agent := &agents.JSON200.Agents[index]
		names = append(names, agent.Name)
		status := health.JSON200.Backends[agent.Backend]
		require.Equal(t, status.Available, agent.Available, agent.Name)
		require.Equal(t, status.Reason, agent.Reason, agent.Name)
		require.Equal(t, status.InstalledVersion, agent.InstalledVersion, agent.Name)
		require.Equal(t, status.HandlerId, agent.HandlerId, agent.Name)
		require.Equal(t, status.Warning, agent.Warning, agent.Name)
		if agent.Name == "term" || agent.Name == "term-colon" {
			assert.True(t, agent.Available, "Operator catalog role %s", agent.Name)
		}
	}
	require.Equal(
		t,
		[]string{"failed", "reviewer", "term", "term-colon", "too-old", "unavailable", "unknown-version"},
		names,
	)
	all, err := client.GetAgentsWithResponse(t.Context(), &operator.GetAgentsParams{Caller: nil})
	require.NoError(t, err)
	require.NotNil(t, all.JSON200)
	require.Nil(t, all.JSON200.Caller)
	require.Len(t, all.JSON200.Agents, 8)
	denied, err := client.GetAgentsWithResponse(t.Context(), &operator.GetAgentsParams{Caller: new("nope")})
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, denied.StatusCode())
	require.NotNil(t, denied.JSON403)
	require.Contains(t, denied.JSON403.Error, "nope")
	checkOperatorQueryError(t, client)
}

// checkOperatorQueryError verifies that the generated client receives the scalar binding error as JSON.
func checkOperatorQueryError(t *testing.T, client *operator.ClientWithResponses) {
	t.Helper()

	// Arrange a request editor that adds a second value to the generated caller query.
	duplicateCaller := func(_ context.Context, req *http.Request) error {
		query := req.URL.Query()
		query.Add("caller", "default")
		req.URL.RawQuery = query.Encode()
		return nil
	}

	// Act through the generated client against the daemon.
	invalid, err := client.GetAgentsWithResponse(
		t.Context(), &operator.GetAgentsParams{Caller: new("limited")}, duplicateCaller,
	)

	// Assert the binding status and media type, not a catalog or caller-policy response.
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, invalid.StatusCode())
	require.Equal(t, "application/json", invalid.HTTPResponse.Header.Get("Content-Type"))
	require.NotNil(t, invalid.JSON400)
	require.Contains(t, invalid.JSON400.Error, "parameter 'caller' is not exploded, but is specified multiple times")
}

// checkBackendHealth verifies the probe outcomes, including errors with multiline detail.
func checkBackendHealth(t *testing.T, backends map[string]operator.Availability) {
	t.Helper()
	const (
		verifiedAntigravityRelease = "1.5.22"
		antigravityHandler         = "interactive-transcript-sqlite"
	)
	for _, name := range []string{"terminal", "terminal-colon"} {
		assert.Equal(t, operator.Availability{
			Available: true, HandlerId: new(antigravityHandler), InstalledVersion: new(verifiedAntigravityRelease),
			Reason: nil, Warning: nil,
		}, backends[name], "Operator health backend %s", name)
	}
	versions := map[string]string{"good": "1.7.0", "other": "1.8.0", "current": "0.172.0"}
	for name, version := range versions {
		status := backends[name]
		require.True(t, status.Available, name)
		require.Equal(t, new(version), status.InstalledVersion, name)
		require.NotNil(t, status.HandlerId, name)
		require.Nil(t, status.Reason, name)
	}
	require.Nil(t, backends["good"].Warning)
	require.NotNil(t, backends["other"].Warning)
	require.Equal(t, new("0.135.0"), backends["old"].InstalledVersion)
	for name, detail := range map[string]string{
		"old": "minimum supported version 0.136.0", "absent": "no such file or directory",
		"no-tmux": "executable \"tmux\"", "broken": "original failure: (detail)!\nsecond line\n",
		"malformed": "expected a semantic release version\nno version here\ndiagnostic!\n",
	} {
		status := backends[name]
		require.False(t, status.Available, name)
		require.NotNil(t, status.Reason, name)
		require.Contains(t, *status.Reason, detail, name)
	}
}
