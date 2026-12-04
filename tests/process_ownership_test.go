//go:build integration

package tests

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
)

// startUnowned keeps a test-owned child alive in a process group that the daemon does not own.
func startUnowned(_ context.Context, h *harness, _ struct{}) (any, error) {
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

// checkUnowned verifies that daemon cleanup did not signal the independent child.
func checkUnowned(_ context.Context, h *harness, _ struct{}) (any, error) {
	if h.unowned == nil {
		return nil, fmt.Errorf("no independent fixture process was started")
	}
	if err := h.unowned.Signal(syscall.Signal(0)); err != nil {
		return nil, fmt.Errorf("independent fixture process is no longer alive: %w", err)
	}
	return map[string]any{"alive": true}, nil
}
