package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// executablePathEnv selects where to search for a bare backend executable.
const executablePathEnv = "PATH"

// LookPath resolves an explicit path or a command using the backend's effective PATH.
func LookPath(bin string, env map[string]string) (string, error) {
	path, overridden := env[executablePathEnv]
	if !overridden || strings.ContainsRune(bin, '/') {
		resolved, err := exec.LookPath(bin)
		if err != nil {
			return "", fmt.Errorf("find executable %q: %w", bin, err)
		}
		return resolved, nil
	}
	var denied error
	for _, dir := range filepath.SplitList(path) {
		candidate, err := filepath.Abs(filepath.Join(dir, bin))
		if err != nil {
			return "", fmt.Errorf("resolve executable %q: %w", bin, err)
		}
		if _, err = exec.LookPath(candidate); err == nil {
			return candidate, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			denied = err
		}
	}
	if denied == nil {
		denied = exec.ErrNotFound
	}
	return "", fmt.Errorf("find executable %q on configured PATH: %w", bin, denied)
}

// newCommand resolves the executable before os/exec can consult the daemon's PATH.
func newCommand(
	ctx context.Context,
	executable, cwd string,
	args []string,
	overrides map[string]string,
	binding []string,
) (*exec.Cmd, error) {
	lookup := executable
	if cwd != "" && !filepath.IsAbs(executable) && strings.ContainsRune(executable, filepath.Separator) {
		// Relative explicit paths are evaluated inside the child's working directory.
		lookup = cwd + string(filepath.Separator) + executable
	}
	resolved, err := LookPath(lookup, overrides)
	if err != nil {
		return nil, err
	}
	if lookup != executable {
		resolved = executable
	}
	//nolint:gosec // The executable and arguments come from the operator's local configuration.
	cmd := exec.CommandContext(ctx, resolved, args...)
	cmd.Dir = cwd
	cmd.Env = LaunchEnvironment(cmd.Environ(), overrides, binding)
	//nolint:exhaustruct_v5 // The process inherits all OS attributes except its process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}
