package tmux

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
)

const (
	paneIdentityFormat = "#{pid}|#{session_name}|#{session_id}|#{window_id}|#{pane_id}|#{pane_pid}|#{pane_tty}"
	paneIdentityFields = 7
	paneGuardRejected  = "subfleet original pane unavailable"
)

// errOwnedPaneChanged indicates that the originally created pane cannot be verified.
var errOwnedPaneChanged = errors.New("owned tmux pane is missing or has changed")

// paneIdentity binds the original tmux server, session, window, pane and process returned at launch.
type paneIdentity struct {
	match string
	id    string
	pid   int
}

// parsePaneIdentity validates creation-time format expansion before it can address or signal a resource.
func parsePaneIdentity(raw, name string) (paneIdentity, error) {
	fields := strings.Split(raw, "|")
	if len(fields) != paneIdentityFields || fields[1] != name || !strings.HasPrefix(fields[6], "/dev/") ||
		!validTmuxID(fields[2], '$') || !validTmuxID(fields[3], '@') || !validTmuxID(fields[4], '%') {
		return paneIdentity{}, fmt.Errorf("invalid tmux creation identity for %q: %q", name, raw)
	}
	pid, err := strconv.Atoi(fields[5])
	server, serverErr := strconv.Atoi(fields[0])
	if err != nil || pid <= 1 || serverErr != nil || server <= 1 {
		return paneIdentity{}, fmt.Errorf("invalid tmux creation process IDs for %q: %q", name, raw)
	}
	return paneIdentity{
		match: raw,
		id:    fields[4],
		pid:   pid,
	}, nil
}

// validTmuxID checks the ID of an explicitly identified tmux object.
func validTmuxID(id string, prefix byte) bool {
	if id == "" || id[0] != prefix {
		return false
	}
	number, err := strconv.Atoi(id[1:])
	return err == nil && number >= 0
}

// pane is the checked exit state of one original launch pane.
type pane struct {
	pid    int
	dead   bool
	status string
	signal string
}

// paneExitError preserves a confirmed exit independently of an observation failure.
type paneExitError struct {
	label string
	pane  pane
}

// Error returns the native pane's exit status and signal where available.
func (e paneExitError) Error() string {
	label := e.label
	if label == "" {
		label = defaultProfileLabel
	}
	const format = "%s pane exited (status %s, signal %s)"
	return fmt.Sprintf(format, label, e.pane.status, e.pane.signal)
}

// readPane verifies the original identity before looking up its own process group.
func (t *terminal) readPane(ctx context.Context) (pane, error) {
	if t.owned.id == "" {
		return pane{}, errOwnedPaneChanged
	}
	const display, status = "display-message", "|#{pane_dead}|#{pane_dead_status}|#{pane_dead_signal}"
	raw, err := t.run(ctx, "", display, "-p", "-t", t.owned.id, paneIdentityFormat+status)
	if err != nil {
		return pane{}, err
	}
	prefix := t.owned.match + "|"
	rest, matched := strings.CutPrefix(strings.TrimRight(raw, "\n"), prefix)
	fields := strings.Split(rest, "|")
	const statusFields = 3
	if !matched || len(fields) != statusFields || (fields[0] != "0" && fields[0] != "1") {
		return pane{}, fmt.Errorf("%w: %s", errOwnedPaneChanged, t.owned.id)
	}
	p := pane{
		pid:    t.owned.pid,
		dead:   fields[0] == "1",
		status: fields[1],
		signal: fields[2],
	}
	if !p.dead && t.group == 0 {
		if group, groupErr := syscall.Getpgid(p.pid); groupErr == nil && group == p.pid {
			t.group = group
		}
	}
	return p, nil
}

// livePane rejects a dead pane before accepting terminal input.
func (t *terminal) livePane(ctx context.Context) (pane, error) {
	p, err := t.readPane(ctx)
	if err == nil && p.dead {
		err = t.exitCause(ctx, p)
	}
	return p, err
}

// exitCause waits for tmux to collect the native wait status after the PTY closes.
func (t *terminal) exitCause(ctx context.Context, dead pane) error {
	limit, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	for dead.status == "" && dead.signal == "" {
		if err := pause(limit, pollInterval); err != nil {
			return errors.Join(paneExitError{
				label: t.label,
				pane:  dead,
			}, fmt.Errorf("wait for tmux pane exit status: %w", err))
		}
		p, err := t.readPane(limit)
		if err != nil {
			return errors.Join(paneExitError{
				label: t.label,
				pane:  dead,
			}, err)
		}
		if !p.dead {
			return errors.Join(paneExitError{
				label: t.label,
				pane:  dead,
			}, errOwnedPaneChanged)
		}
		dead = p
	}
	return paneExitError{
		label: t.label,
		pane:  dead,
	}
}

// guardPane checks identity in the server command queue immediately before using the explicit pane ID.
func (t *terminal) guardPane(ctx context.Context, live bool, command, argument string) (string, error) {
	const conditional, reject = "if-shell", "display-message -p '" + paneGuardRejected + "'"
	if t.owned.id == "" {
		return "", errOwnedPaneChanged
	}
	format := "#{==:" + paneIdentityFormat + "," + t.owned.match + "}"
	if live {
		format = "#{&&:" + format + ",#{==:#{pane_dead},0}}"
	}
	command += " -t " + t.owned.id
	if argument != "" {
		command += " " + argument
	}
	output, err := t.run(ctx, "", conditional, "-F", "-t", t.owned.id, format, command, reject)
	if err == nil && strings.TrimSpace(output) == paneGuardRejected {
		if live {
			// The pane can exit between the readiness check and this guarded input command.
			if _, paneErr := t.livePane(ctx); paneErr != nil {
				return "", paneErr
			}
		}
		return "", fmt.Errorf("%w: %s", errOwnedPaneChanged, t.owned.id)
	}
	return output, err
}
