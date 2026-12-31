//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// TestStartupServerYAML checks which effective server values the startup loader accepts.
func TestStartupServerYAML(t *testing.T) {
	t.Parallel()

	// Arrange startup documents with isolated paths, omitted settings, and malformed values.
	cases := []struct {
		name, yaml, wantError string
		port                  int
	}{
		{"misspelled state path", "server: {state_dr: state}", "state_dr", 0},
		{"misspelled strict policy", "server: {strict_caller: true}", "strict_caller", 0},
		{"unknown key via alias", "<<: {server: &s {state_dr: state}}\nserver: *s", "state_dr", 0},
		{"unknown key via merge", "server: {<<: {strict_caller: true}}", "strict_caller", 0},
		{"negative fraction", "server: {port: -0.5}", "server.port", 0},
		{"positive fraction", "server: {port: 0.9}", "server.port", 0},
		{"integer-like float", "server: {port: 1234.0}", "server.port", 0},
		{"quoted integer", `server: {port: "0"}`, "server.port", 0},
		{"explicit null", "server: {port: null}", "server.port", 0},
		{"fraction alias", "server: {max_depth: &p 0.9, port: *p}", "server.port", 0},
		{"fraction merge", "server: {<<: {port: 0.9}}", "server.port", 0},
		{"overridden fraction", "server: {<<: {port: 0.9}, port: 0}", "", 0},
		{"integer alias", "server: {max_depth: &p 0, port: *p}", "", 0},
		{"unknown anchored root", "settings: &s {port: 7337}\nserver: {<<: *s}", "settings", 0},
		{"misspelled section", "sever: {port: 8181}", "sever", 0},
		{"omitted port", "server: {state_dir: state}", "", 7337},
		{"omitted server", "orchestrator: {agents: [], workflows: '*'}", "", 7337},
		{"top-level strict", "strict_callers: true", "strict_callers", 0},
		{"top-level default", "default_caller: host", "default_caller", 0},
		{"legacy callers", "callers: {default: {}}", "callers", 0},
		{"legacy null callers", "callers: null", "callers", 0},
		{"legacy strict", "server: {strict_callers: false}", "strict_callers", 0},
		{"legacy default", "server: {default_caller: default}", "default_caller", 0},
		{"missing description", "agents: {host: {backend: example}}", "description", 0},
		{"blank description", "agents: {host: {backend: example, description: ' '}}", "description", 0},
		{"obsolete type", "agents: {host: {type: main}}", "type", 0},
		{"obsolete null type", "agents: {host: {type: null}}", "type", 0},
		{"wildcard name", "agents: {'*': {}}", "agent name", 0},
		{"reserved name", "agents: {orchestrator: {}}", "agent name", 0},
		{"unknown grant", "orchestrator: {agents: [missing]}", "missing", 0},
		{"null grant", "orchestrator: {agents: null}", "agents", 0},
		{"invalid section", "orchestrator: null", "orchestrator", 0},
		{"top-level launch field", "orchestrator: {backend: example}", "backend", 0},
		{"orchestrator agent fields", "orchestrator: {agent_name: main, instructions: Follow rules}", "", 7337},
		{"orchestrator invalid agent name", "orchestrator: {agent_name: '../bad'}", "agent_name", 0},
		{"orchestrator legacy top-level description", "orchestrator: {description: Custom}", "description", 0},
		{"orchestrator legacy top-level tools", "orchestrator: {tools: [read_file]}", "tools", 0},
		{"orchestrator unknown client", "orchestrator: {clients: {unknown: {}}}", "unknown", 0},
		{"orchestrator unknown key", "orchestrator: {unknown_field: subfleet}", "unknown_field", 0},
		{"missing backend", "agents: {worker: {description: Test}}", "backend", 0},
		{"top-level assignment", "orchestrator: {initial_workflow: test}", "initial_workflow", 0},
		{"null catalog", "workflows_dir: null", "workflows_dir", 0},
		{"empty catalog path", "workflows_dir: ' '", "workflows_dir", 0},
		{"wrong path type", "workflows_dir: 42", "workflows_dir", 0},
		{"no catalog", "orchestrator: {workflows: [test]}", "test", 0},
		{"unresolved assignment", "agents: {worker: {initial_workflow: test}}", "initial_workflow", 0},
		{"zero", "server: {port: 0}", "", 0},
		{"fixed", "server: {port: 41571}", "", 41571},
		{"outside range", "server: {port: 65536}", "server.port", 0},
		{"runtime settings", "server: {idle_ttl_seconds: 30, max_depth: 3, log_level: info, " +
			"log_max_size_mib: 4, log_max_archives: 2}", "", 7337},
		{"old log size key", "server: {log_max_bytes: 4096}", "unknown server key", 0},
		{"zero log size", "server: {log_max_size_mib: 0}", "log_max_size_mib", 0},
		{"zero archive limit", "server: {log_max_archives: 0}", "log_max_archives", 0},
		{"fractional log size", "server: {log_max_size_mib: 1.5}", "log_max_size_mib", 0},
		{"fractional archive limit", "server: {log_max_archives: 1.5}", "log_max_archives", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act through the startup YAML decoder and validation used by Load.
			doc := defaultDocument()
			err := fields.Decode(strings.NewReader(tc.yaml), &doc)
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config", decoders{})
			}

			// Assert the resolved port or a diagnostic identifying the invalid server setting.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.port, cfg.Port)
			if tc.name == "runtime settings" {
				require.Equal(t, 4, cfg.LogMaxSizeMiB)
				require.Equal(t, 2, cfg.LogMaxArchives)
			} else {
				require.Equal(t, 10, cfg.LogMaxSizeMiB)
				require.Equal(t, 3, cfg.LogMaxArchives)
			}
		})
	}
}

// TestLaunchLimitsYAML checks effective integer values without scalar coercion.
func TestLaunchLimitsYAML(t *testing.T) {
	t.Parallel()
	// Arrange omissions, boundary values and a merged configuration with an aliased depth.
	for _, tc := range []struct {
		name, yaml, wantError string
		depth                 uint64
		ttl                   int
	}{
		{"defaults", "server: {}", "", 3, 1800},
		{"zero depth", "server: {max_depth: 0, idle_ttl_seconds: 1}", "", 0, 1},
		{"merged settings", "server: {port: &d 4, <<: {max_depth: *d, idle_ttl_seconds: 90}}", "", 4, 90},
		{"fractional depth", "server: {max_depth: 0.9}", "server.max_depth", 0, 0},
		{"negative depth", "server: {max_depth: -1}", "server.max_depth", 0, 0},
		{"fractional TTL", "server: {idle_ttl_seconds: 1.5}", "server.idle_ttl_seconds", 0, 0},
		{"zero TTL", "server: {idle_ttl_seconds: 0}", "server.idle_ttl_seconds", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act through YAML decode and startup validation.
			doc := defaultDocument()
			err := fields.Decode(strings.NewReader(tc.yaml), &doc)
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config", decoders{})
			}
			// Assert that the effective values or the original setting name are visible.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.depth, cfg.MaxDepth)
			require.Equal(t, tc.ttl, cfg.IdleTTLSeconds)
		})
	}
}

// TestAutoArchiveAfterDaysYAML checks defaulting, disabling, and validation of server.auto_archive_after_days.
func TestAutoArchiveAfterDaysYAML(t *testing.T) {
	t.Parallel()
	// Arrange omitted, disabled, positive, and invalid YAML values.
	for _, tc := range []struct {
		name, yaml, wantError string
		days                  int
	}{
		{"default", "server: {}", "", 30},
		{"disabled", "server: {auto_archive_after_days: 0}", "", 0},
		{"positive", "server: {auto_archive_after_days: 14}", "", 14},
		{"negative", "server: {auto_archive_after_days: -1}", "server.auto_archive_after_days", 0},
		{"quoted", `server: {auto_archive_after_days: "30"}`, "server.auto_archive_after_days", 0},
		{"null", "server: {auto_archive_after_days: null}", "server.auto_archive_after_days", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act through YAML decode and startup validation.
			doc := defaultDocument()
			err := fields.Decode(strings.NewReader(tc.yaml), &doc)
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config", decoders{})
			}
			// Assert the resolved day threshold or validation error naming the key.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.days, cfg.AutoArchiveAfterDays)
		})
	}
}
