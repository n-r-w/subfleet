// Package launch assembles Antigravity ACP command-line arguments and private diagnostic log files.
package launch

import (
	"errors"

	"github.com/n-r-w/subfleet/internal/driver/acp"
)

const (
	acpSubcommand      = "acp"
	skipPermsFlag      = "--dangerously-skip-permissions"
	disableTelemFlag   = "--disable-telemetry"
	logFileFlag        = "--log-file"
	agentSelectionFlag = "--agent"
	baseArgCapacity    = 7
)

// BuildArgs constructs the CLI argument list for launching an Antigravity ACP subprocess.
func BuildArgs(ctx acp.LaunchContext, selectedAgent, logPath string) ([]string, error) {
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
