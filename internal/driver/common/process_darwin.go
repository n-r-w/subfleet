//go:build darwin

package common

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

// scanOwnedProcesses enumerates same-UID processes and environments on macOS via /bin/ps.
func scanOwnedProcesses(ctx context.Context, marker string) ([]processInfo, error) {
	const psBin = "/bin/ps"
	//nolint:gosec // The executable is fixed and receives only the current process's numeric UID.
	out, err := exec.CommandContext(
		ctx,
		psBin,
		"-ax",
		"-u", strconv.Itoa(os.Getuid()),
		"-eww",
		"-o", "pid=,ppid=,pgid=,command=",
	).CombinedOutput()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(out) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect user processes: %w: %s", err, out)
	}
	return parseDarwinPSOutput(string(out), marker), nil
}
