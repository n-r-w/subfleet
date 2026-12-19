package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Tmux command verbs, timing bounds, launch marker env, and debug log text.
const (
	spawn           = "new-session"          // spawn is the tmux subcommand that creates an owned pane.
	commandTimeout  = 2 * time.Second        // commandTimeout bounds each tmux client.
	groupGrace      = 100 * time.Millisecond // groupGrace gives the pane process time to exit once signaled.
	pasteGrace      = 80 * time.Millisecond  // pasteGrace lets the editor consume bracketed paste before Enter.
	launchMarkerEnv = "SUBFLEET_TMUX_LAUNCH" // launchMarkerEnv tags every spawned terminal process tree.
	tmuxPaneStarted = "tmux pane started"    // tmuxPaneStarted logs owned tmux pane creation at debug level.
)

// terminal addresses one owned pane on a specifically selected tmux server.
type terminal struct {
	bin             string       // bin is the resolved tmux executable path.
	socket          string       // socket is the named tmux server socket.
	name            string       // name is the unique tmux session and buffer target name.
	path            string       // path is the PATH value passed to tmux client invocations.
	label           string       // label names the profile in pane exit and timeout diagnostics.
	endpoint        string       // endpoint is the absolute server socket path reported at creation.
	owned           paneIdentity // owned binds the exact original pane returned by tmux new-session.
	reservationOnly bool         // reservationOnly records that the creation client is known not to have started.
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
	cmd.Env = proc.LaunchEnvironment(cmd.Environ(), nil, []string{pathEnv + "=" + t.path})
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	cmd.WaitDelay = commandTimeout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if args[0] == spawn {
		t.reservationOnly = cmd.Process == nil
	}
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
	req executionuc.LaunchRequest,
	argv []string,
) error {
	const launchWindow, options, retain = "subfleet-launch", "set-option", "remain-on-exit"
	const setEnv, targetFlag = "set-environment", "-t"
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
	metadata := append(proc.AgentEnv(req.Agent, req.ID, req.Depth), launchMarkerEnv+"="+t.name)
	// Remove the launch marker from the tmux session environment after spawn so unrelated later panes do not inherit it.
	end := []string{
		";", options, "-w", targetFlag, "=" + t.name + ":=" + launchWindow, retain, "on",
		";", setEnv, targetFlag, "=" + t.name, "-u", launchMarkerEnv,
	}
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
	if err := ctx.Err(); err != nil {
		return err
	}
	// Killing the client cannot undo server-side creation. Collect its only
	// ownership receipt under commandTimeout, even if Stop cancels the launch.
	raw, err := t.run(context.WithoutCancel(ctx), "", args...)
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
		slog.DebugContext(
			ctx,
			tmuxPaneStarted,
			"session_id", req.ID,
			"agent", req.Agent,
			"tmux_session", t.name,
			"pane_id", identity.id,
			"pid", identity.pid,
			"executable", snapshot.Executable,
			"cwd", snapshot.CWD,
		)
	}
	if err != nil {
		return errors.Join(err, ctx.Err())
	}
	return errors.Join(parseErr, ctx.Err())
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

// dispatchInput pastes literal input and then sends Enter; neither operation proves acceptance.
func (h *handle) dispatchInput(ctx context.Context, attemptID int64, prompt string) error {
	t := &h.terminal
	const load, paste, enter = "load-buffer", "paste-buffer -p -r -d -b ", "Enter"
	if _, err := t.run(ctx, prompt, load, "-b", t.name, "-"); err != nil {
		return executionuc.InputNotSentError{Cause: err}
	}
	if err := h.authorizeEffect(ctx, executionuc.DispatchEffect, attemptID); err != nil {
		return executionuc.InputNotSentError{Cause: err}
	}
	if _, err := t.guardPane(ctx, true, paste+t.name, ""); err != nil {
		return err
	}
	if err := pause(ctx, pasteGrace); err != nil {
		return err
	}
	if err := h.authorizeEffect(ctx, executionuc.DispatchEffect, attemptID); err != nil {
		return err
	}
	return t.key(ctx, enter)
}

// close releases the original pane, buffer, and all session-owned descendants, leaving any later panes alone.
func (t *terminal) close(ctx context.Context) error {
	if t.reservationOnly {
		return nil
	}
	if t.owned.id == "" {
		return fmt.Errorf("cannot release terminal launch %q: %w", t.name, errOwnedPaneChanged)
	}
	p, paneErr := t.readPane(ctx)
	if paneErr != nil {
		if missingTarget(paneErr) || errors.Is(paneErr, errOwnedPaneChanged) {
			return t.reapDescendants(ctx, 0)
		}
		return paneErr
	}
	var liveLeader int
	if !p.dead {
		liveLeader = p.pid
	}
	const deleteBuffer, killPane = "delete-buffer", "kill-pane"
	reapErr := t.reapDescendants(ctx, liveLeader)
	_, bufferErr := t.run(ctx, "", deleteBuffer, "-b", t.name)
	if bufferErr != nil && (missingTarget(bufferErr) || strings.Contains(bufferErr.Error(), "no buffer ") ||
		strings.Contains(bufferErr.Error(), "unknown buffer: ")) {
		bufferErr = nil
	}
	_, killErr := t.guardPane(ctx, false, killPane, "")
	if killErr != nil && (missingTarget(killErr) || errors.Is(killErr, errOwnedPaneChanged)) {
		killErr = nil
	}
	return errors.Join(reapErr, bufferErr, killErr)
}

// reapDescendants delegates terminal process-tree teardown to the shared common reaper.
func (t *terminal) reapDescendants(ctx context.Context, liveLeader int) error {
	var envValue string
	if savedTarget.MatchString(t.name) {
		envValue = t.name
	}
	return proc.ReapLaunchDescendants(ctx, proc.ReapOptions{
		EnvName:      launchMarkerEnv,
		EnvValue:     envValue,
		LiveLeader:   liveLeader,
		ExcludedPIDs: []int{t.owned.server},
		Grace:        groupGrace,
	})
}

// missingTarget distinguishes an already released resource from a failed tmux invocation.
func missingTarget(err error) bool {
	text := err.Error()
	return strings.Contains(text, "no server running on ") || strings.Contains(text, "can't find session:") ||
		strings.Contains(text, "can't find pane:") ||
		(strings.Contains(text, "error connecting to ") && strings.Contains(text, "(No such file or directory)"))
}
