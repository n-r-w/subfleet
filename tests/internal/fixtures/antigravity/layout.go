//go:build integration

package antigravity

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"

	"github.com/stretchr/testify/require"
)

// Layout adds or replaces a pane on the current fixture's private server.
func (h *Fixture) Layout(ctx context.Context, in struct {
	CWD    string `json:"cwd"`
	Action string `json:"action"`
},
) (any, error) {
	socket, err := os.ReadFile(filepath.Join(h.dir, agySocketFile))
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return nil, err
	}
	invoke := func(args ...string) (string, error) { return fixtureTmux(ctx, bin, string(socket), args...) }
	const paneFields = "#{session_name} #{session_id} #{window_id} #{pane_id} #{pane_pid}"
	if strings.HasPrefix(in.Action, "verify") {
		return nil, verifyAgyDecoys(invoke, in.CWD, in.Action)
	}
	list, err := invoke("list-panes", "-a", "-F", paneFields)
	if err != nil {
		return nil, err
	}
	pids, err := os.ReadFile(filepath.Join(in.CWD, "pids"))
	if err != nil {
		return nil, err
	}
	leader := strings.Fields(string(pids))[0]
	var owned []string
	for line := range strings.SplitSeq(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 5 && strings.HasPrefix(fields[0], "sf-") && fields[4] == leader {
			owned = fields
			break
		}
	}
	if len(owned) == 0 {
		return nil, fmt.Errorf("fixture launch pane not found for PID %s", leader)
	}
	if in.Action == "identity" {
		return map[string]any{"pane": owned}, nil
	}
	if in.Action == "terminate" {
		pid, err := strconv.Atoi(owned[4])
		if err != nil || pid <= 1 {
			return nil, fmt.Errorf("invalid fixture pane leader %q", owned[4])
		}
		return nil, syscall.Kill(pid, syscall.SIGTERM)
	}
	if in.Action == "dead" {
		dead, err := invoke("display-message", "-p", "-t", owned[3], "#{pane_dead}")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(dead) != "1" {
			return nil, errors.New("fixture pane has not exited")
		}
		return struct{}{}, nil
	}
	if in.Action == "remove" {
		_, err := invoke("kill-pane", "-t", owned[3])
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	argv := []string{"--", exe, "-test.run=^TestAntigravityFixtureDecoy$", "--", in.Action}
	common := []string{"-c", in.CWD, "-e", "AGY_FIXTURE_DECOY=1", "-e", "GORACE=atexit_sleep_ms=0"}
	var command, selectCommand string
	var args []string
	switch in.Action {
	case "split":
		command, selectCommand = "split-window", "select-pane"
		args = []string{"-d", "-P", "-F", "#{pane_id}", "-t", owned[3]}
	case "window":
		command, selectCommand = "new-window", "select-window"
		args = []string{"-d", "-P", "-F", "#{window_id}", "-t", owned[1] + ":"}
	case "replace":
		command = "respawn-pane"
		args = []string{"-k", "-t", owned[3]}
	default:
		return nil, fmt.Errorf("unknown fixture pane action %q", in.Action)
	}
	args = append(args, common...)
	args = append(args, argv...)
	created, err := invoke(append([]string{command}, args...)...)
	if err != nil {
		return nil, err
	}
	if selectCommand != "" {
		if _, err := invoke(selectCommand, "-t", strings.TrimSpace(created)); err != nil {
			return nil, err
		}
	}
	return struct{}{}, nil
}

// verifyAgyDecoys confirms the neighboring panes survived and received no input.
func verifyAgyDecoys(invoke func(...string) (string, error), cwd, action string) error {
	layout, err := invoke("list-panes", "-a", "-F", "#{pane_pid}")
	if err != nil {
		return err
	}
	var modes []string
	switch action {
	case "verify":
		modes = []string{"split", "window"}
		if _, err := os.Stat(filepath.Join(cwd, agyChildSignal)); err != nil {
			return err
		}
	case "verify-replacement":
		modes = []string{"replace"}
	case "verify-missing":
		modes = []string{"split"}
	default:
		return fmt.Errorf("unknown fixture pane verification %q", action)
	}
	for _, mode := range modes {
		pid, err := os.ReadFile(filepath.Join(cwd, "decoy-"+mode+"-pid"))
		if err != nil {
			return err
		}
		if !strings.Contains("\n"+layout, "\n"+string(pid)+"\n") {
			return fmt.Errorf("fixture %s decoy was removed", mode)
		}
		data, err := os.ReadFile(filepath.Join(cwd, "decoy-"+mode+"-input"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(data) != 0 {
			return fmt.Errorf("fixture %s decoy received input %q", mode, data)
		}
	}
	pids, err := os.ReadFile(filepath.Join(cwd, "pids"))
	if err != nil {
		return err
	}
	gone, err := harness.ProcessesGone(string(pids))
	if err == nil && !gone {
		err = errors.New("fixture launch process still alive")
	}
	return err
}

// RunDecoy records every byte sent to a different pane on the private server.
func RunDecoy(t *testing.T) {
	// Arrange a stable PTY and a process marker for the fixture's layout check.
	mode := os.Args[len(os.Args)-1]
	cmd := exec.CommandContext(t.Context(), "/bin/stty", "-icanon", "-echo", "min", "1", "time", "0", "-icrnl")
	cmd.Stdin = os.Stdin
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	file, err := os.Create("decoy-" + mode + "-input")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	require.NoError(t, os.WriteFile("decoy-"+mode+"-pid", []byte(strconv.Itoa(os.Getpid())), 0o600))
	// Act and record any terminal input for the public fixture's later assertion.
	_, _ = io.Copy(file, os.Stdin)
}
