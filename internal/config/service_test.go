//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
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
		{"unknown key via alias", "settings: &s {state_dr: state}\nserver: *s", "state_dr", 0},
		{"unknown key via merge", "settings: &s {strict_caller: true}\nserver: {<<: *s}", "strict_caller", 0},
		{"negative fraction", "server: {port: -0.5}", "server.port", 0},
		{"positive fraction", "server: {port: 0.9}", "server.port", 0},
		{"integer-like float", "server: {port: 1234.0}", "server.port", 0},
		{"quoted integer", `server: {port: "0"}`, "server.port", 0},
		{"explicit null", "server: {port: null}", "server.port", 0},
		{"fraction alias", "value: &p 0.9\nserver: {port: *p}", "server.port", 0},
		{"fraction merge", "settings: &s {port: 0.9}\nserver: {<<: *s}", "server.port", 0},
		{"overridden fraction", "settings: &s {port: 0.9}\nserver: {<<: *s, port: 0}", "", 0},
		{"integer alias", "value: &p 0\nserver: {port: *p}", "", 0},
		{"omitted port", "server: {state_dir: state}", "", 7337},
		{"omitted server", "callers: {default: {}}", "", 7337},
		{"zero", "server: {port: 0}", "", 0},
		{"fixed", "server: {port: 41571}", "", 41571},
		{"outside range", "server: {port: 65536}", "server.port", 0},
		{"deferred settings", "server: {idle_ttl_seconds: 30, max_depth: 3, log_level: info, " +
			"log_max_bytes: 4096, log_max_archives: 2, tmux_socket: test}", "", 7337},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act through the startup YAML decoder and validation used by Load.
			doc, err := decode(strings.NewReader(tc.yaml))
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config")
			}

			// Assert the resolved port or a diagnostic identifying the invalid server setting.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.port, cfg.Port)
		})
	}
}
