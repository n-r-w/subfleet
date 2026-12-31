package antigravity

import (
	"errors"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// CLI subcommand, flags, and slice capacity used when launching agy acp.
const (
	acpSubcommand      = "acp"
	skipPermsFlag      = "--dangerously-skip-permissions"
	disableTelemFlag   = "--disable-telemetry"
	logFileFlag        = "--log-file"
	agentSelectionFlag = "--agent"
	baseArgCapacity    = 7
)

// buildLaunchArgs constructs the CLI argument list for launching an Antigravity ACP subprocess.
func buildLaunchArgs(ctx acp.LaunchContext, selectedAgent, logPath string) ([]string, error) {
	if logPath == "" {
		return nil, errors.New("antigravity ACP launch requires a private diagnostic log path")
	}
	args := make([]string, 0, baseArgCapacity+len(ctx.Snapshot.ExtraArgs))
	args = append(args,
		acpSubcommand,
		skipPermsFlag,
		disableTelemFlag,
		logFileFlag,
		logPath,
	)
	if selectedAgent != "" {
		args = append(args, agentSelectionFlag, selectedAgent)
	}
	args = append(args, ctx.Snapshot.ExtraArgs...)
	return args, nil
}

// buildTextGenLaunchArgs constructs isolated one-shot agy acp CLI arguments without skipping permissions.
func buildTextGenLaunchArgs(ctx acp.LaunchContext, selectedAgent, logPath string) ([]string, error) {
	if logPath == "" {
		return nil, errors.New("antigravity ACP one-shot launch requires a private diagnostic log path")
	}
	if selectedAgent == "" {
		return nil, errors.New("antigravity ACP one-shot launch requires an ephemeral agent name")
	}
	args := make([]string, 0, baseArgCapacity+len(ctx.Snapshot.ExtraArgs))
	args = append(args,
		acpSubcommand,
		disableTelemFlag,
		logFileFlag,
		logPath,
		agentSelectionFlag,
		selectedAgent,
	)
	args = append(args, ctx.Snapshot.ExtraArgs...)
	return args, nil
}
