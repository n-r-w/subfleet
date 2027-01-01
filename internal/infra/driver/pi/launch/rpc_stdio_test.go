//go:build !integration

package launch

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestResolveSessionID checks fresh allocation and saved identity validation.
func TestResolveSessionID(t *testing.T) {
	t.Parallel()
	// Act and assert a fresh launch allocates a session ID.
	fresh, created, err := resolveSessionID("")
	require.NoError(t, err)
	require.True(t, created)
	require.NotEmpty(t, fresh)
	// Act and assert reopening preserves identity and malformed selectors fail.
	saved, created, err := resolveSessionID(fresh)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, fresh, saved)
	_, _, err = resolveSessionID("invalid")
	require.Error(t, err)
}

// TestApplySessionSelector verifies a cold launch replaces only native fork selectors and leaves the snapshot intact.
func TestApplySessionSelector(t *testing.T) {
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
			// Act by building the child invocation for this launch.
			argv := applySessionSelector(tc.args, id, tc.cold)
			// Assert exact argument boundaries and immutable saved settings.
			require.Equal(t, tc.want, argv)
			require.Equal(t, original, tc.args)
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
		{[]string{"--append-system-prompt", "--mode", "-n", "--session-id"}, ""},
		{[]string{"--append-system-prompt=attached", "--mode", "print"}, "--mode"},
		{[]string{"--agent-dir", "/fixture/native"}, ""},
	} {
		snapshot := Snapshot{
			Executable:          "/usr/bin/pi",
			ExtraArgs:           tc.args,
			ManagedExtensions:   nil,
			Env:                 nil,
			SessionDir:          "",
			Model:               "",
			Thinking:            "",
			HasTools:            false,
			Tools:               nil,
			ExcludeTools:        nil,
			UseAgent:            "",
			Instructions:        "",
			InstructionsFile:    "",
			ReplaceSystemPrompt: false,
		}
		// Act by validating extra arguments and building the native argument list.
		err := ValidateExtraArgs(snapshot.ExtraArgs)
		// Assert only options compatible with the driver's identity are passed through.
		if tc.flag != "" {
			require.ErrorContains(t, err, tc.flag)
			continue
		}
		require.NoError(t, err)
		args := BuildArgs(snapshot, "conv-1", false)
		require.Equal(t, tc.args, args[len(args)-len(tc.args):])
	}
}
