//go:build !integration

package pi

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// TestLaunchSnapshotArgv verifies a cold launch replaces only native fork selectors and leaves the snapshot intact.
func TestLaunchSnapshotArgv(t *testing.T) {
	t.Parallel()
	const id = "saved-conversation"
	// Arrange native selectors, literal operands, and extension options whose values depend on argument boundaries.
	cases := []struct {
		name string
		args []string
		cold bool
		want []string
	}{
		{
			"initial uses fork",
			[]string{"--fork", "source"},
			false,
			[]string{"--session-id", id, "--fork", "source"},
		},
		{
			"literal values and positional tail",
			[]string{
				"--append-system-prompt", "--fork", "-n", "--",
				"--fork", "source", "--", "--fork",
			},
			true,
			[]string{"--append-system-prompt", "--fork", "-n", "--", "--session-id", id, "--", "--fork"},
		},
		{
			"extension boolean does not consume positional value",
			[]string{
				"--fixture-toggle", "--fork", "source", "text",
				"--fixture-arg", "an operand", "--fork=opaque",
			},
			true,
			[]string{"--fixture-toggle", "--session-id", id, "text", "--fixture-arg", "an operand", "--fork=opaque"},
		},
		{
			"literal only",
			[]string{"--system-prompt", "--fork", "--fork=opaque", "--fork"},
			true,
			[]string{"--session-id", id, "--system-prompt", "--fork", "--fork=opaque", "--fork"},
		},
		{
			"repeated selectors",
			[]string{"--fork", "old", "--fork", "last"},
			true,
			[]string{"--session-id", id, "--session-id", id},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			original := slices.Clone(tc.args)
			snapshot := launchSnapshot{
				Executable: "",
				Args:       tc.args,
				Env:        nil,
			}
			// Act by building the child invocation for this launch.
			argv := snapshot.argv(id, tc.cold)
			// Assert exact argument boundaries and immutable saved settings.
			require.Equal(t, tc.want, argv)
			require.Equal(t, original, snapshot.Args)
		})
	}
}

// TestLaunchArgsProtectNativeBinding checks that extra arguments cannot replace the launch identity or RPC mode.
func TestLaunchArgsProtectNativeBinding(t *testing.T) {
	t.Parallel()
	// Arrange valid opaque settings and executable options that conflict with the driver-owned flags.
	for _, tc := range []struct {
		args []string
		flag string
	}{
		{[]string{"--session-id", "another-session"}, "--session-id"},
		{[]string{"--mode=print"}, "--mode"},
		{[]string{"--agent-dir", "/fixture/native"}, ""},
	} {
		settings := session.LaunchSettings{
			Caller:         "default",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 1800,
			ServerSettings: nil,
			ManagedAgent:   "",
			Role: config.Agent{
				Backend:          "pi",
				Description:      "",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         []byte(`{}`),
			},
			Backend: config.Backend{
				Driver:    "",
				Profile:   "",
				Bin:       "pi",
				ExtraArgs: tc.args,
				Env:       nil,
				Settings:  []byte(`{}`),
			},
		}
		// Act by preparing the native argument list.
		args, err := launchArgs(settings)
		// Assert only options compatible with the driver's identity are passed through.
		if tc.flag != "" {
			require.ErrorContains(t, err, tc.flag)
			require.Nil(t, args)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, tc.args, args[len(args)-len(tc.args):])
	}
}
