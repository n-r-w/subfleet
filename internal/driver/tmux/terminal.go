package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	commandTimeout = 2 * time.Second        // commandTimeout bounds each tmux client.
	groupGrace     = 100 * time.Millisecond // groupGrace gives the pane process time to exit once signaled.
	pasteGrace     = 80 * time.Millisecond  // pasteGrace lets the editor consume bracketed paste before Enter.
)

// terminal addresses one owned pane on a specifically selected tmux server.
type terminal struct {
	bin, socket, name, path string
	label                   string
	endpoint                string
	owned                   paneIdentity
	group                   int
}

// run executes a socket-scoped tmux command without loading user configuration.
func (t *terminal) run(ctx context.Context, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	const configPath = "/dev/null"
	address, target := "-L", t.socket
	if t.endpoint != "" {
		address, target = "-S", t.endpoint
	}
	//nolint:gosec // The binary is the resolved tmux executable, and arguments are passed directly without a shell.
	cmd := exec.CommandContext(ctx, t.bin, append([]string{address, target, "-f", configPath}, args...)...)
	cmd.Env = append(cmd.Environ(), pathEnv+"="+t.path)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	cmd.WaitDelay = commandTimeout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return string(
				output,
			), fmt.Errorf(
				"tmux %s: %w: %s",
				args[0],
				errors.Join(err, ctx.Err()),
				strings.TrimSpace(stderr.String()),
			)
	}
	return string(output), nil
}

// create obtains the launch identity from creation itself, never from a later selection.
func (t *terminal) create(
	ctx context.Context,
	snapshot launchSnapshot,
	req session.LaunchRequest,
	argv []string,
) error {
	const launchWindow, spawn, options, retain = "subfleet-launch", "new-session", "set-option", "remain-on-exit"
	prefix := []string{
		spawn,
		"-d",
		"-P",
		"-F",
		paneIdentityFormat + "|#{socket_path}",
		"-s",
		t.name,
		"-n",
		launchWindow,
		"-c",
		snapshot.CWD,
		"-x",
		strconv.Itoa(snapshot.Backend.Columns),
		"-y",
		strconv.Itoa(snapshot.Backend.Rows),
	}
	metadata := common.AgentEnv(req.Agent, req.ID, req.Depth)
	end := []string{";", options, "-w", "-t", "=" + t.name + ":=" + launchWindow, retain, "on"}
	cli := []string{"--", snapshot.Executable}
	const envArgs = 2
	count := len(prefix) + envArgs*(len(snapshot.Env)+len(metadata)) + len(cli) + len(argv) + len(end)
	args := make([]string, 0, count)
	args = append(args, prefix...)
	for key, value := range snapshot.Env {
		args = append(args, "-e", key+"="+value)
	}
	for _, assignment := range metadata {
		args = append(args, "-e", assignment)
	}
	args = append(args, cli...)
	args = append(args, argv...)
	for i, arg := range args {
		if head, separator := strings.CutSuffix(arg, ";"); separator {
			// The tmux argv parser interprets a trailing semicolon even without a shell.
			args[i] = head + `\;`
		}
	}
	args = append(args, end...)
	raw, err := t.run(ctx, "", args...)
	first, _, _ := strings.Cut(raw, "\n")
	fields := strings.SplitN(first, "|", paneIdentityFields+1)
	var endpoint string
	if len(fields) > paneIdentityFields {
		endpoint, fields = fields[paneIdentityFields], fields[:paneIdentityFields]
	}
	identity, parseErr := parsePaneIdentity(strings.Join(fields, "|"), t.name)
	parseErr = errors.Join(parseErr, validateEndpoint(endpoint, t.socket))
	if parseErr == nil {
		t.owned, t.endpoint = identity, endpoint
	}
	if err != nil {
		return err
	}
	return parseErr
}

// validateEndpoint accepts only an absolute socket path for the configured label.
func validateEndpoint(endpoint, label string) error {
	if !filepath.IsAbs(endpoint) || filepath.Base(endpoint) != label {
		return fmt.Errorf("invalid tmux socket endpoint for label %q: %q", label, endpoint)
	}
	return nil
}

// capture reads visible evidence from the original pane rather than scrollback.
func (t *terminal) capture(ctx context.Context) (string, error) {
	const command = "capture-pane -p"
	screen, err := t.guardPane(ctx, false, command, "")
	if err != nil {
		return "", err
	}
	return screen, nil
}

// key sends one control key to the original live pane.
func (t *terminal) key(ctx context.Context, key string) error {
	const command = "send-keys"
	_, err := t.guardPane(ctx, true, command, key)
	return err
}

// submit pastes literal input and then sends Enter; neither operation proves acceptance.
func (t *terminal) submit(ctx context.Context, prompt string) error {
	const load, paste, enter = "load-buffer", "paste-buffer -p -r -d -b ", "Enter"
	if _, err := t.run(ctx, prompt, load, "-b", t.name, "-"); err != nil {
		return session.InputNotSentError{Cause: err}
	}
	if _, err := t.guardPane(ctx, true, paste+t.name, ""); err != nil {
		return err
	}
	if err := pause(ctx, pasteGrace); err != nil {
		return err
	}
	return t.key(ctx, enter)
}

// close releases the original pane and buffer, leaving any later panes alone.
func (t *terminal) close(ctx context.Context) error {
	if t.owned.id == "" {
		return fmt.Errorf("cannot release terminal launch %q: %w", t.name, errOwnedPaneChanged)
	}
	if _, err := t.readPane(ctx); err != nil {
		if missingTarget(err) || errors.Is(err, errOwnedPaneChanged) {
			return nil
		}
		return err
	}
	const deleteBuffer, killPane = "delete-buffer", "kill-pane"
	groupErr := t.releaseGroup(ctx)
	_, bufferErr := t.run(ctx, "", deleteBuffer, "-b", t.name)
	if bufferErr != nil && (missingTarget(bufferErr) || strings.Contains(bufferErr.Error(), "no buffer ") ||
		strings.Contains(bufferErr.Error(), "unknown buffer: ")) {
		bufferErr = nil
	}
	_, killErr := t.guardPane(ctx, false, killPane, "")
	if killErr != nil && (missingTarget(killErr) || errors.Is(killErr, errOwnedPaneChanged)) {
		killErr = nil
	}
	return errors.Join(groupErr, bufferErr, killErr)
}

// missingTarget distinguishes an already released resource from a failed tmux invocation.
func missingTarget(err error) bool {
	text := err.Error()
	return strings.Contains(text, "no server running on ") || strings.Contains(text, "can't find session:") ||
		strings.Contains(text, "can't find pane:") ||
		(strings.Contains(text, "error connecting to ") && strings.Contains(text, "(No such file or directory)"))
}

// releaseGroup verifies the original pane before signaling the process group bound to it.
func (t *terminal) releaseGroup(ctx context.Context) error {
	p, err := t.readPane(ctx)
	if err != nil {
		if errors.Is(err, errOwnedPaneChanged) || missingTarget(err) {
			return nil
		}
		return err
	}
	// A retained dead pane records an old PID; it no longer proves ownership of that numeric process group.
	if p.dead || t.group == 0 {
		return nil
	}
	group, groupErr := syscall.Getpgid(p.pid)
	if errors.Is(groupErr, syscall.ESRCH) {
		return nil
	}
	if groupErr != nil {
		return fmt.Errorf("verify terminal process group %d: %w", t.group, groupErr)
	}
	if group != t.group {
		return fmt.Errorf("terminal process %d changed groups from %d to %d", p.pid, t.group, group)
	}
	return reapGroup(ctx, group)
}

// reapGroup terminates the confirmed pane group and its descendants while tmux can still reap its leader.
func reapGroup(ctx context.Context, group int) error {
	if err := syscall.Kill(-group, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return fmt.Errorf("terminate terminal process group %d: %w", group, err)
	}
	if err := awaitGroupExit(ctx, group); !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if err := syscall.Kill(-group, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("kill terminal process group %d: %w", group, err)
	}
	if err := awaitGroupExit(ctx, group); err != nil {
		return fmt.Errorf("terminal process group %d did not exit: %w", group, err)
	}
	return nil
}

// awaitGroupExit lets the terminal server reap an exited leader before the next signal or cleanup.
func awaitGroupExit(ctx context.Context, group int) error {
	ctx, cancel := context.WithTimeout(ctx, groupGrace)
	defer cancel()
	const interval = 10 * time.Millisecond
	for {
		switch err := syscall.Kill(-group, 0); {
		case errors.Is(err, syscall.ESRCH):
			return nil
		case err != nil:
			return fmt.Errorf("inspect terminal process group %d: %w", group, err)
		}
		if err := pause(ctx, interval); err != nil {
			return err
		}
	}
}
