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

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
)

// TestCodexForwardingHealth checks which user settings produce an operator warning without disabling Codex.
func TestCodexForwardingHealth(t *testing.T) {
	// Arrange private Codex homes and a version-only executable shared by the installations.
	const (
		server    = "[mcp_servers.\"subfleet\"]\n"
		stdio     = server + "command = 'subfleet'\n"
		id        = "SUBFLEET_SESSION_ID"
		secret    = "private-config-value"
		remote    = "{name = 'OTHER', source = 'remote'}"
		malformed = stdio + secret + " = ["
	)
	dir := t.TempDir()
	t.Chdir(dir)
	for name, contents := range map[string]string{
		"nonlocal":     stdio + "environment_id = 'dev-container'\nenv_vars = [" + remote + "]",
		"explicit":     stdio + "environment_id = 'local'",
		"mixed":        stdio + "url = 'https://example.test'",
		"badcommand":   server + "command = 34",
		"badserver":    "mcp_servers.subfleet = '" + secret + "'",
		"badentry":     stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID', bad = true}]",
		"badenv":       stdio + "environment_id = 34",
		"inherited":    stdio + "# env_vars = ['SUBFLEET_SESSION_ID']\n",
		"other":        "[mcp_servers.Subfleet]\ncommand = 'subfleet'",
		"disabled":     stdio + "enabled = false",
		"http":         "[mcp_servers.subfleet]\nurl = 'https://example.test'",
		"allowed":      stdio + "env_vars = [\n 'OTHER',\n 'SUBFLEET_SESSION_ID',\n]",
		"named":        stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID'}]",
		"local":        stdio + "env_vars = ['OTHER', {name = 'SUBFLEET_SESSION_ID', source = 'local'}]",
		"remote":       stdio + "enabled = true\nenv_vars = [{name = 'SUBFLEET_SESSION_ID', source = 'remote'}]",
		"missing":      stdio + "env_vars = ['" + secret + "']",
		"malformed":    malformed,
		"mixedSources": stdio + "env_vars = ['SUBFLEET_SESSION_ID', " + remote + "]",
	} {
		home := filepath.Join(dir, name)
		require.NoError(t, os.Mkdir(home, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(contents), 0o600))
	}
	// The physical parent of each symlink target has the opposite forwarding setting.
	for from, to := range map[string]string{"allowed": "missing", "missing": "allowed"} {
		target := filepath.Join(dir, to, "child")
		require.NoError(t, os.Mkdir(target, 0o700))
		require.NoError(t, os.Symlink(target, filepath.Join(dir, from, "jump")))
	}
	t.Setenv("CODEX_HOME", filepath.Join(dir, "inherited"))
	notDir := filepath.Join(dir, "allowed", "config.toml")
	_, statErr := os.Stat(filepath.Join(notDir, "config.toml"))
	require.Error(t, statErr)
	var settings map[string]any
	parseErr := toml.Unmarshal([]byte(malformed), &settings)
	require.Error(t, parseErr)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "unreadable", "config.toml"), 0o700))
	t.Setenv("RELEASE", "0.172.0")
	const script = "#!/bin/sh\necho codex-cli \"$RELEASE\"\n"
	require.NoError(t, testfs.WriteExecutable(filepath.Join(dir, "probe"), []byte(script)))
	const yaml = `backends:
  inherited: {type: codex, bin: ./probe}
  physicalMissing: {type: codex, bin: ./probe, env: {CODEX_HOME: %q}}
  physicalAllowed: {type: codex, bin: ./probe, env: {CODEX_HOME: %q}}
  notDir: {type: codex, bin: ./probe, env: {CODEX_HOME: %q}}
  mixedSources: {type: codex, bin: ./probe, codex_home: mixedSources, env: {RELEASE: '0.177.4'}}
  relative: {type: codex, bin: ./probe, env: {CODEX_HOME: allowed}}
  relativeMissing: {type: codex, bin: ./probe, env: {CODEX_HOME: missing}}
  override: {type: codex, bin: ./probe, codex_home: allowed, env: {CODEX_HOME: missing}}
  nonlocal: {type: codex, bin: ./probe, codex_home: nonlocal}
  explicit: {type: codex, bin: ./probe, codex_home: explicit}
  mixed: {type: codex, bin: ./probe, codex_home: mixed}
  badcommand: {type: codex, bin: ./probe, codex_home: badcommand}
  badserver: {type: codex, bin: ./probe, codex_home: badserver}
  badentry: {type: codex, bin: ./probe, codex_home: badentry}
  badenv: {type: codex, bin: ./probe, codex_home: badenv}
  failed: {type: codex, bin: ./probe, codex_home: missing, env: {RELEASE: '0.135.0'}}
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
	data := fmt.Sprintf(yaml, filepath.Join(dir, "allowed", "jump")+"/..",
		filepath.Join(dir, "missing", "jump")+"/..", notDir, t.TempDir(), filepath.Join(dir, "allowed")) + "agents:\n"
	for _, name := range []string{
		"relative", "relativeMissing", "override", "nonlocal", "explicit", "mixed",
		"remote", "mixedSources", "physicalMissing", "physicalAllowed", "notDir", "malformed",
		"badcommand", "badserver", "badentry", "badenv", "failed", "inherited",
	} {
		data += fmt.Sprintf("  %s: {backend: %s, description: Test role}\n", name, name)
	}
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	agents := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{driver.CodexAppServer: codex.New("test")})
	handler := httpcontroller.New("80", "/mcp", http.NotFoundHandler(), agents, nil, nil, nil, nil)

	// Act through the operator HTTP handler and generated response contract.
	reply := httptest.NewRecorder()
	handler.ServeHTTP(
		reply,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/health", nil),
	)

	// Assert availability and diagnostic isolation across all installations.
	require.Equal(t, http.StatusOK, reply.Code)
	require.NotContains(t, reply.Body.String(), secret)
	var health operator.Health
	require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &health))
	require.True(t, health.Ok)
	require.Len(t, health.Backends, len(cfg.Backends))
	for name := range cfg.Backends {
		status := health.Backends[name]
		if name == "failed" {
			require.False(t, status.Available)
			require.NotNil(t, status.Reason)
			require.Contains(t, *status.Reason, "0.135.0")
		} else {
			require.True(t, status.Available, name)
			require.Nil(t, status.Reason, name)
		}
		switch name {
		case "relative", "relativeMissing":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, "CODEX_HOME", name)
			require.Contains(t, *status.Warning, "codex_home", name)
			require.NotContains(t, *status.Warning, id, name)
		case "remote", "mixedSources":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, "env_vars", name)
			require.Contains(t, *status.Warning, "remote", name)
			require.NotContains(t, *status.Warning, id, name)
		case "missing", "physicalMissing", "inherited", "explicit", "failed":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, id, name)
			require.Contains(t, *status.Warning, "env_vars", name)
		case "unreadable", "notDir", "malformed", "mixed", "badcommand", "badserver", "badentry", "badenv":
			require.NotNil(t, status.Warning, name)
			require.Contains(t, *status.Warning, "config.toml", name)
			require.NotContains(t, *status.Warning, id, name)
		default:
			require.Nil(t, status.Warning, name)
		}
	}
	// Assert an unverified release retains version evidence but adds nothing to either forwarding warning.
	for name, verified := range map[string]string{"missing": "explicit", "mixedSources": "remote"} {
		status := health.Backends[name]
		require.Equal(t, new("0.177.4"), status.InstalledVersion)
		require.Equal(t, health.Backends[verified].Warning, status.Warning)
	}
	require.Contains(t, *health.Backends["notDir"].Warning, statErr.Error())
	require.Contains(t, *health.Backends["malformed"].Warning, parseErr.Error())

	// Arrange a relative inherited home for the same catalog.
	t.Setenv("CODEX_HOME", "missing")

	// Act through the role view.
	reply = httptest.NewRecorder()
	handler.ServeHTTP(
		reply,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/api/v1/agents", nil),
	)

	// Assert the same diagnostics and failures except for the changed inherited home.
	require.Equal(t, http.StatusOK, reply.Code)
	var roles operator.Agents
	require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &roles))
	require.Len(t, roles.Agents, len(cfg.Agents))
	for _, role := range roles.Agents {
		status := health.Backends[role.Backend]
		if role.Backend == "inherited" {
			status = health.Backends["relativeMissing"]
		}
		require.Equal(t, status.Available, role.Available, role.Name)
		require.Equal(t, status.Reason, role.Reason, role.Name)
		require.Equal(t, status.Warning, role.Warning, role.Name)
	}
}
