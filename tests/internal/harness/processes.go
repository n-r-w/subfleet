//go:build integration

package harness

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// StartUnowned keeps a test-owned child alive in a process group that the daemon does not own.
func (h *Daemon) StartUnowned(_ context.Context, _ struct{}) (any, error) {
	cmd := exec.CommandContext(h.t.Context(), "/bin/cat")
	//nolint:exhaustruct_v5 // The test child only needs a separate process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if startErr := cmd.Start(); startErr != nil {
		_ = input.Close()
		return nil, startErr
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	h.t.Cleanup(func() {
		_ = input.Close()
		<-done
	})
	h.unowned = cmd.Process
	return struct{}{}, nil
}

// CheckUnowned verifies that daemon cleanup did not signal the independent child.
func (h *Daemon) CheckUnowned(_ context.Context, _ struct{}) (any, error) {
	if h.unowned == nil {
		return nil, fmt.Errorf("no independent fixture process was started")
	}
	if err := h.unowned.Signal(syscall.Signal(0)); err != nil {
		return nil, fmt.Errorf("independent fixture process is no longer alive: %w", err)
	}
	return map[string]any{"alive": true}, nil
}

// ProcessesGone checks every launch recorded in the working directory.
func ProcessesGone(record string) (bool, error) {
	pids := strings.Fields(record)
	if len(pids) == 0 {
		return false, errors.New("no fixture PID recorded")
	}
	gone := true
	for _, value := range pids {
		pid, err := strconv.Atoi(value)
		if err != nil {
			return false, err
		}
		if pid <= 0 {
			return false, errors.New("fixture PID is not positive")
		}
		switch probe := syscall.Kill(pid, 0); {
		case probe == nil:
			gone = false
		case !errors.Is(probe, syscall.ESRCH):
			return false, probe
		}
	}
	return gone, nil
}
