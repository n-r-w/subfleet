//go:build !integration

package main

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// newBuildInfo constructs a fully initialized BuildInfo for version resolution tests.
func newBuildInfo(moduleVersion, revision string) *debug.BuildInfo {
	var settings []debug.BuildSetting
	if revision != "" {
		settings = []debug.BuildSetting{{Key: vcsRevisionKey, Value: revision}}
	}
	return &debug.BuildInfo{
		GoVersion: "",
		Path:      "",
		Main: debug.Module{
			Path:    "",
			Version: moduleVersion,
			Sum:     "",
			Replace: nil,
		},
		Deps:     nil,
		Settings: settings,
	}
}

// TestResolveVersion checks version resolution across ldflags, module tags, pseudo-versions, VCS hashes, and fallback.
func TestResolveVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		injected string
		info     *debug.BuildInfo
		want     string
	}{
		{
			name:     "injected git tag takes precedence",
			injected: "v1.2.3",
			info:     newBuildInfo("v0.9.0", "55eb2a6e5ca27aaffba7afd8821988e73ac7e902"),
			want:     "v1.2.3",
		},
		{
			name:     "injected dev hash is trimmed and preserved",
			injected: "  dev-55eb2a6  ",
			info:     nil,
			want:     "dev-55eb2a6",
		},
		{
			name:     "module version is used when built via go install with a tag",
			injected: "",
			info:     newBuildInfo("v0.4.0", ""),
			want:     "v0.4.0",
		},
		{
			name:     "vcs revision forms dev-hash for local untagged builds",
			injected: "",
			info:     newBuildInfo("(devel)", "55eb2a6e5ca27aaffba7afd8821988e73ac7e902"),
			want:     "dev-55eb2a6",
		},
		{
			name:     "go 1.24+ pseudo-version with dirty suffix falls back to dev-hash",
			injected: "",
			info: newBuildInfo(
				"v0.0.0-20261211161320-55eb2a6e5ca2+dirty",
				"55eb2a6e5ca27aaffba7afd8821988e73ac7e902",
			),
			want: "dev-55eb2a6",
		},
		{
			name:     "pseudo-version without vcs settings extracts revision as dev-hash",
			injected: "",
			info:     newBuildInfo("v0.1.1-0.20261211161320-55eb2a6e5ca2", ""),
			want:     "dev-55eb2a6",
		},
		{
			name:     "short vcs revision is kept without truncation",
			injected: "",
			info:     newBuildInfo("(devel)", "abc12"),
			want:     "dev-abc12",
		},
		{
			name:     "missing build info falls back to dev",
			injected: "",
			info:     nil,
			want:     "dev",
		},
		{
			name:     "devel build without vcs revision falls back to dev",
			injected: "",
			info:     newBuildInfo("(devel)", ""),
			want:     "dev",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by resolving the build version from the given inputs.
			got := resolveVersion(tc.injected, tc.info)

			// Assert the resolved version matches the expected source priority.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestVersionFlag verifies that -v and --version print the current version to stdout and reject extra arguments.
func TestVersionFlag(t *testing.T) {
	t.Parallel()

	for _, flagArg := range []string{"-v", "--version"} {
		t.Run(flagArg, func(t *testing.T) {
			t.Parallel()

			// Arrange separate stdout and stderr buffers for the CLI invocation.
			var stdout, stderr bytes.Buffer

			// Act by invoking the CLI entry point with the version flag.
			err := run(t.Context(), []string{flagArg}, &stdout, &stderr)

			// Assert the current version is written to stdout with no error or stderr output.
			require.NoError(t, err)
			require.Equal(t, currentVersion()+"\n", stdout.String())
			require.Empty(t, stderr.String())
		})
	}

	for _, extraArgs := range [][]string{
		{"--version", "extra"},
		{"-v", "extra"},
	} {
		t.Run("unexpected arguments/"+strings.Join(extraArgs, " "), func(t *testing.T) {
			t.Parallel()

			// Arrange separate stdout and stderr buffers for an invalid version invocation.
			var stdout, stderr bytes.Buffer

			// Act by passing extra arguments alongside the version flag.
			err := run(t.Context(), extraArgs, &stdout, &stderr)

			// Assert the command rejects the extra arguments without writing to stdout.
			require.Error(t, err)
			require.Empty(t, stdout.String())
		})
	}
}
