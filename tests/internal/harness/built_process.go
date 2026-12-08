//go:build integration

package harness

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// BuiltDaemon selects the optional executable used by the integration test harness.
var BuiltDaemon = flag.String("subfleet-binary", "", "absolute path to a built subfleet executable")

// startBinary starts and observes the real executable using the validated private fixture configuration.
func (h *Daemon) startBinary(ctx context.Context, binary string) error {
	if !filepath.IsAbs(binary) {
		return errors.New("subfleet-binary must be an absolute path")
	}
	run, force := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(run, binary, "serve", "--config", filepath.Join(h.dir, configFile))
	cmd.Dir = h.dir
	if h.tmuxDir != "" {
		cmd.Env = append(cmd.Environ(), "TMUX_TMPDIR="+h.tmuxDir)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		force()
		return err
	}
	if startErr := cmd.Start(); startErr != nil {
		force()
		return startErr
	}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go observeBinary(cmd, stderr, ready, done, force)
	limit, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	select {
	case addr := <-ready:
		endpoint, parseErr := netip.ParseAddrPort(addr)
		if parseErr != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 || endpoint.Port() == 7337 {
			force()
			<-done
			return fmt.Errorf("built daemon did not report an isolated loopback address: %q", addr)
		}
		h.baseURL = "http://" + addr
		h.cancel = sync.OnceFunc(func() {
			if signalErr := cmd.Process.Signal(syscall.SIGTERM); signalErr != nil {
				force()
			}
		})
		h.force = force
		h.served = done
		return nil
	case exitErr := <-done:
		return startupExit(ready, exitErr)
	case <-limit.Done():
		force()
		return errors.Join(fmt.Errorf("wait for built daemon readiness: %w", limit.Err()), <-done)
	}
}

// errExitedBeforeReadiness identifies an exit without a readiness report.
var errExitedBeforeReadiness = errors.New("built daemon exited before readiness")

// startupExit classifies the observer's terminal result.
func startupExit(ready <-chan string, exitErr error) error {
	// The observer sends readiness before exit, so an earlier report is already queued.
	select {
	case addr := <-ready:
		return errors.Join(fmt.Errorf("built daemon exited after reporting readiness at %s", addr), exitErr)
	default:
		return errors.Join(errExitedBeforeReadiness, exitErr)
	}
}

// observeBinary reads the CLI readiness diagnostic and reaps the process after its diagnostic stream closes.
func observeBinary(cmd *exec.Cmd, stderr io.Reader, ready chan<- string, done chan<- error, force context.CancelFunc) {
	defer force()
	// A foreground diagnostic can exceed Scanner's token limit when it includes captured backend stderr.
	reader := bufio.NewReader(stderr)
	var diagnostics strings.Builder
	reported := false
	var readErr error
	for readErr == nil {
		var line string
		line, readErr = reader.ReadString('\n')
		diagnostics.WriteString(line)
		if !reported {
			if _, rest, ok := strings.Cut(line, "msg=\"subfleet listening\" address="); ok {
				if addr, _, _ := strings.Cut(strings.TrimSpace(rest), " "); addr != "" {
					ready <- addr
					reported = true
				}
			}
		}
	}
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	} else {
		force()
	}
	if err := errors.Join(readErr, cmd.Wait()); err != nil {
		done <- fmt.Errorf("built daemon: %w\n%s", err, diagnostics.String())
		return
	}
	done <- nil
}

// RequireBuilt reserves abrupt-exit cases for an externally built daemon.
func (h *Daemon) RequireBuilt(_ context.Context, _ struct{}) (any, error) {
	if h.binary == "" {
		h.t.Skip("abrupt restart requires -subfleet-binary")
	}
	return struct{}{}, nil
}

// SetTerminalDirectory selects the next private daemon process's inherited tmux directory.
func (h *Daemon) SetTerminalDirectory(dir string) { h.tmuxDir = dir }

// ExpectStartFailure verifies the built process exits before reporting readiness.
func (h *Daemon) ExpectStartFailure(ctx context.Context, in struct {
	Cause string `json:"cause"`
},
) (any, error) {
	if h.Active() || h.binary == "" {
		return nil, errors.New("expected an inactive built daemon")
	}
	_, err := h.Start(ctx)
	if err == nil {
		return nil, errors.New("built daemon reported readiness despite the expected startup failure")
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.Exited() &&
		errors.Is(err, errExitedBeforeReadiness) && strings.Contains(err.Error(), in.Cause) {
		return struct{}{}, nil
	}
	return nil, fmt.Errorf("unexpected startup failure: %w", err)
}

// Crash kills only the built daemon and waits for SIGKILL before the fixture can restart it.
func (h *Daemon) Crash(ctx context.Context, _ struct{}) (any, error) {
	if !h.Active() || h.force == nil {
		return nil, errors.New("no built daemon to interrupt")
	}
	h.shutdownAt = time.Now()
	h.force()
	limit, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	select {
	case err := <-h.served:
		h.served, h.force = nil, nil
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			return nil, fmt.Errorf("expected built daemon SIGKILL: %w", err)
		}
		return struct{}{}, nil
	case <-limit.Done():
		return nil, fmt.Errorf("wait for built daemon SIGKILL: %w", limit.Err())
	}
}
