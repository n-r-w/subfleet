//go:build integration

package tests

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
)

// builtDaemon opts the same JSONC suite into running a prebuilt executable.
var builtDaemon = flag.String("subfleet-binary", "", "absolute path to a built subfleet executable")

// startBinary starts and observes the real executable using the validated private fixture configuration.
func (h *harness) startBinary(ctx context.Context, binary string) error {
	if !filepath.IsAbs(binary) {
		return errors.New("subfleet-binary must be an absolute path")
	}
	run, force := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(run, binary, "serve", "--config", filepath.Join(h.dir, configFile))
	cmd.Dir = h.dir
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
	limit, cancel := context.WithTimeout(ctx, fixtureTimeout)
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
		return errors.Join(errors.New("built daemon exited before readiness"), exitErr)
	case <-limit.Done():
		force()
		return errors.Join(fmt.Errorf("wait for built daemon readiness: %w", limit.Err()), <-done)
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
			if _, addr, ok := strings.Cut(line, "msg=\"subfleet listening\" address="); ok {
				ready <- strings.TrimSpace(addr)
				reported = true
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
