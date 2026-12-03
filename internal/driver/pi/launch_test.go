//go:build !integration

package pi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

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
