//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// TestBuildArgs verifies Antigravity ACP CLI argument construction with optional agent selection and extra_args.
func TestBuildArgs(t *testing.T) {
	t.Parallel()

	// Arrange a launch context with private log path and validated extra arguments.
	ctx := acp.LaunchContext{
		Snapshot: acp.LaunchSnapshot{
			Profile:         "antigravity",
			Executable:      "agy",
			ExtraArgs:       []string{"--add-dir", "/extra"},
			Env:             nil,
			Model:           "",
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: nil,
			RoleSettings:    nil,
		},
		SessionID: "sf-1",
		CWD:       "/workspace",
	}

	// Act with no selected agent.
	args, err := buildLaunchArgs(ctx, "", "/state/acp-logs/antigravity-sf-1.log")

	// Assert standard ACP flags and extra_args without --agent.
	require.NoError(t, err)
	require.Equal(t, []string{
		"acp",
		"--dangerously-skip-permissions",
		"--disable-telemetry",
		"--log-file",
		"/state/acp-logs/antigravity-sf-1.log",
		"--add-dir",
		"/extra",
	}, args)

	// Act with a selected agent name.
	argsWithAgent, err := buildLaunchArgs(ctx, "subfleet-acp-worker-12345678", "/state/acp-logs/antigravity-sf-1.log")

	// Assert --agent precedes extra_args.
	require.NoError(t, err)
	require.Equal(t, []string{
		"acp",
		"--dangerously-skip-permissions",
		"--disable-telemetry",
		"--log-file",
		"/state/acp-logs/antigravity-sf-1.log",
		"--agent",
		"subfleet-acp-worker-12345678",
		"--add-dir",
		"/extra",
	}, argsWithAgent)

	// Act with an empty log path.
	_, err = buildLaunchArgs(ctx, "", "")

	// Assert missing private log path is rejected.
	require.Error(t, err)
	require.Contains(t, err.Error(), "log path")
}

// TestManagedLaunchArgs verifies ManagedLaunchArgs emits --agent only when Snapshot.ManagedAgent is populated.
func TestManagedLaunchArgs(t *testing.T) {
	t.Parallel()

	// Arrange two managed launch sessions: one without a managed definition and one with one.
	plain := &launchSession{
		ctx: acp.LaunchContext{
			Snapshot: acp.LaunchSnapshot{
				Profile:         "antigravity",
				Executable:      "agy",
				ExtraArgs:       nil,
				Env:             nil,
				Model:           "",
				Thinking:        "",
				Mode:            "",
				Instructions:    "",
				ManagedAgent:    "",
				BackendSettings: nil,
				RoleSettings:    nil,
			},
			SessionID: "chat-1",
			CWD:       "/workspace",
		},
		logPath:       "/state/acp-logs/antigravity-chat-1.log",
		logCleanup:    nil,
		logOffset:     0,
		openLogOffset: 0,
		rawTexts:      nil,
		keptTexts:     nil,
		blockFences: fenceTracker{
			char:   0,
			length: 0,
		},
		verificationRetry:         verificationRetrySettings{},
		lastTransientVerification: false,
	}
	filtered := *plain
	filtered.ctx.Snapshot.ManagedAgent = "subfleet-acp-orch-daily-1234abcd"

	// Act by constructing managed CLI arguments for both sessions.
	plainArgs, err := plain.ManagedLaunchArgs()
	require.NoError(t, err)
	filteredArgs, err := filtered.ManagedLaunchArgs()
	require.NoError(t, err)

	// Assert --agent is omitted when unfiltered and included when ManagedAgent is set.
	require.NotContains(t, plainArgs, agentSelectionFlag)
	require.Equal(t, []string{
		"acp",
		"--dangerously-skip-permissions",
		"--disable-telemetry",
		"--log-file",
		"/state/acp-logs/antigravity-chat-1.log",
		"--agent",
		"subfleet-acp-orch-daily-1234abcd",
	}, filteredArgs)
}
