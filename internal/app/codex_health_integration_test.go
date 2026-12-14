//go:build integration

package app

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/codex"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
)

// TestCodexForwardingHealth checks which user settings produce an operator warning without disabling Codex.
func TestCodexForwardingHealth(t *testing.T) {
	// Arrange private Codex homes and a version-only executable shared by the installations.
	const (
		stdio  = "[mcp_servers.\"subfleet\"]\ncommand = 'subfleet'\n"
		id     = "SUBFLEET_SESSION_ID"
		secret = "private-config-value"
	)
	dir := t.TempDir()
	for name, contents := range map[string]string{
		"inherited": stdio + "# env_vars = ['SUBFLEET_SESSION_ID']\n",
		"other":     "[mcp_servers.Subfleet]\ncommand = 'subfleet'",
		"disabled":  stdio + "enabled = false",
		"http":      "[mcp_servers.subfleet]\nurl = 'https://example.test'",
		"allowed":   stdio + "env_vars = [\n 'OTHER',\n 'SUBFLEET_SESSION_ID',\n]",
		"named":     stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID'}]",
		"local":     stdio + "env_vars = ['OTHER', {name = 'SUBFLEET_SESSION_ID', source = 'local'}]",
		"remote":    stdio + "enabled = true\nenv_vars = [{name = 'SUBFLEET_SESSION_ID', source = 'remote'}]",
		"missing":   stdio + "env_vars = ['" + secret + "']",
		"malformed": stdio + secret + " = [",
	} {
		home := filepath.Join(dir, name)
		require.NoError(t, os.Mkdir(home, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(contents), 0o600))
	}
	t.Setenv("CODEX_HOME", filepath.Join(dir, "inherited"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "unreadable", "config.toml"), 0o700))
	t.Setenv("RELEASE", "0.172.0")
	const script = "#!/bin/sh\necho codex-cli \"$RELEASE\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "probe"), []byte(script), 0o700))
	const yaml = `backends:
  inherited: {type: codex, bin: ./probe}
  absent: {type: codex, bin: ./probe, env: {CODEX_HOME: %q}}
  other: {type: codex, bin: ./probe, codex_home: other}
  disabled: {type: codex, bin: ./probe, codex_home: disabled}
  http: {type: codex, bin: ./probe, codex_home: http}
  allowed: {type: codex, bin: ./probe, codex_home: allowed}
  named: {type: codex, bin: ./probe, codex_home: named}
  local: {type: codex, bin: ./probe, codex_home: local}
  remote: {type: codex, bin: ./probe, codex_home: remote}
  missing: {type: codex, bin: ./probe, codex_home: missing, env: {CODEX_HOME: %q, RELEASE: '0.177.4'}}
  malformed: {type: codex, bin: ./probe, codex_home: malformed}
  unreadable: {type: codex, bin: ./probe, codex_home: unreadable}
`
	path := filepath.Join(dir, "catalog.yaml")
	data := fmt.Sprintf(yaml, t.TempDir(), filepath.Join(dir, "allowed"))
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	agents := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{driver.CodexAppServer: codex.New("test")})
	handler := httpcontroller.New("80", "/mcp", http.NotFoundHandler(), agents, nil, nil)

	// Act through the operator HTTP handler and generated response contract.
	reply := httptest.NewRecorder()
	handler.ServeHTTP(
		reply,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/health", nil),
	)

	// Assert availability and diagnostic isolation across all installations.
	require.Equal(t, http.StatusOK, reply.Code)
	require.NotContains(t, reply.Body.String(), secret)
	require.NotContains(t, reply.Body.String(), dir)
	var health operator.Health
	require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &health))
	require.True(t, health.Ok)
	require.Len(t, health.Backends, len(cfg.Backends))
	for name := range cfg.Backends {
		status := health.Backends[name]
		require.True(t, status.Available, name)
		require.Nil(t, status.Reason, name)
		switch name {
		case "missing", "remote", "inherited":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, id, name)
			require.Contains(t, *status.Warning, "env_vars", name)
		case "unreadable", "malformed":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, "config.toml", name)
			require.NotContains(t, *status.Warning, id, name)
		default:
			require.Nil(t, status.Warning, name)
		}
	}
	require.Contains(t, *health.Backends["missing"].Warning, "0.177.4")
}
