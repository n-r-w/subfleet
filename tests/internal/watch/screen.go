//go:build integration

package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

const (
	watchCommand = "watch"            // watchCommand launches the monitor.
	urlFlag      = "--url"            // urlFlag selects the isolated daemon.
	agentFlag    = "--agent"          // agentFlag selects the case's initiating agent.
	configEnv    = "SUBFLEET_CONFIG=" // configEnv selects a private watch configuration.
	screenTarget = "watch-test"       // screenTarget identifies the session on the private tmux server.
)

// Screen captures the current frame of a real watch process in a private terminal.
type Screen struct {
	// bin is the resolved tmux executable path used for this screen.
	bin string
	// dir is the private temporary directory containing the tmux socket.
	dir string
}

// Active reports whether the screen has a private socket directory to clean up.
func (w *Screen) Active() bool { return w.dir != "" }

// Open starts watch in its own detached tmux session.
func (w *Screen) Open(
	ctx context.Context,
	bin string,
	client harness.ClientExecutable,
	endpoint, cwd, agent, configPath string,
	launcher bool,
) error {
	const socketDirPrefix = "subfleet-watch-"
	var err error
	w.dir, err = os.MkdirTemp("", socketDirPrefix)
	if err != nil {
		return err
	}
	w.bin = bin
	const start, width, height = "new-session", "138", "42"
	args := []string{
		start, "-d", "-s", screenTarget, "-x", width, "-y", height, "-c", cwd,
		"-e", configEnv + configPath, "-e", "NO_COLOR=", "-e", "GORACE=atexit_sleep_ms=0",
	}
	for _, setting := range client.Env {
		args = append(args, "-e", setting)
	}
	const option, status, remain = "set-option", "status", "remain-on-exit"
	args = append(args, "--", client.Path)
	if !launcher {
		args = append(args, watchCommand)
	}
	if agent != "" {
		args = append(args, agentFlag, agent)
	}
	args = append(args, urlFlag, endpoint, ";", option, status, "off", ";", option, remain, "on")
	_, err = w.command(ctx, args...)
	return err
}

// command uses only the socket created for this frame test.
func (w *Screen) command(ctx context.Context, args ...string) (string, error) {
	if w.dir == "" {
		return "", errors.New("no open watch screen")
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	const socket, noConfig = "pty.sock", "/dev/null"
	options := []string{"-S", filepath.Join(w.dir, socket), "-f", noConfig}
	cmd := exec.CommandContext(ctx, w.bin, append(options, args...)...)
	cmd.Env = watchGitEnvironment(cmd.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("private watch terminal %q: %w: %s", args, err, out)
	}
	return string(out), nil
}

// Capture reads one current pane frame from the private tmux server, including its cell styles.
func (w *Screen) Capture(ctx context.Context) (string, error) {
	const capture = "capture-pane"
	return w.command(ctx, capture, "-p", "-e", "-t", screenTarget)
}

// Resize sends a terminal size change to the client.
func (w *Screen) Resize(ctx context.Context, width, height int) error {
	const resize, target, columns, rows = "resize-window", "-t", "-x", "-y"
	_, err := w.command(
		ctx,
		resize,
		target,
		screenTarget,
		columns,
		strconv.Itoa(width),
		rows,
		strconv.Itoa(height),
	)
	return err
}

// Send types literal input into the pane.
func (w *Screen) Send(ctx context.Context, key string) error {
	const send = "send-keys"
	_, err := w.command(ctx, send, "-t", screenTarget, "-l", "--", key)
	return err
}

// Close stops only the monitor's private terminal server and removes its socket directory.
func (w *Screen) Close(ctx context.Context) error {
	if w.dir == "" {
		return nil
	}
	const kill = "kill-server"
	_, err := w.command(ctx, kill)
	dir := w.dir
	w.dir = ""
	return errors.Join(err, os.RemoveAll(dir))
}

// PaneExit describes whether the pane process exited and, if so, its exit status.
type PaneExit struct {
	// Exited reports whether tmux marked the pane as dead.
	Exited bool
	// Status is the process exit code recorded by tmux when Exited is true.
	Status int
}

// ExitState reads the current exit state of the pane process.
func (w *Screen) ExitState(ctx context.Context) (PaneExit, error) {
	const display, format = "display-message", "#{pane_dead}:#{pane_dead_status}"
	raw, err := w.command(ctx, display, "-pt", screenTarget, format)
	if err != nil {
		return PaneExit{}, err
	}
	const running, dead = "0:", "1"
	state := strings.TrimSpace(raw)
	if state == running {
		return PaneExit{}, nil
	}
	flag, status, found := strings.Cut(state, ":")
	if !found || flag != dead {
		return PaneExit{}, fmt.Errorf("unexpected watch terminal exit state: %q", raw)
	}
	code, err := strconv.Atoi(status)
	if err != nil {
		return PaneExit{}, fmt.Errorf("unexpected watch terminal exit state %q: %w", raw, err)
	}
	return PaneExit{
		Exited: true,
		Status: code,
	}, nil
}
