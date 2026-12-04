//go:build integration

package tests

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
)

// watchTerminal keeps one process attached to a test-owned pseudoterminal.
type watchTerminal struct {
	cmd    *exec.Cmd
	pty    *os.File
	mu     sync.Mutex
	output strings.Builder
	change chan struct{}
	done   chan error
}

// watchLauncher executes watch against the same isolated daemon as the case's MCP client.
func watchLauncher(
	binary func() (clientExecutable, error),
) func(context.Context, *runtimeCase, watchRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in watchRequest) (any, error) {
		if h.watch != nil || h.daemon.Endpoint() == "" {
			return nil, errors.New("watch case requires one active private daemon and no previous monitor")
		}
		client, err := binary()
		if err != nil {
			return nil, err
		}
		const watch, urlFlag, callerFlag = "watch", "--url", "--caller"
		cmd := exec.CommandContext(ctx, client.path, watch, urlFlag, h.daemon.Endpoint(), callerFlag, in.Caller)
		cmd.Dir = in.CWD
		const raceEnv = "GORACE"
		cmd.Env = append(cmd.Environ(), "TERM=xterm-256color", raceEnv+"="+os.Getenv(raceEnv)+" atexit_sleep_ms=0")
		cmd.Env = append(cmd.Env, client.env...)
		terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 27, Cols: 130, X: 0, Y: 0})
		if err != nil {
			return nil, err
		}
		h.watch = &watchTerminal{
			cmd: cmd, pty: terminal, mu: sync.Mutex{}, output: strings.Builder{},
			change: make(chan struct{}, 1), done: make(chan error, 1),
		}
		go h.watch.capture()
		return struct{}{}, nil
	}
}

// watchRequest chooses the checkout and caller for a PTY launch.
type watchRequest struct {
	CWD    string `json:"cwd"`
	Caller string `json:"caller"`
}

// capture records all bytes until the monitor exits and signals on new output.
func (w *watchTerminal) capture() {
	_, _ = io.Copy(w, w.pty)
	w.done <- w.cmd.Wait()
	close(w.change)
}

// Write records a PTY chunk, waking a case waiting for rendered output.
func (w *watchTerminal) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.output.Write(p)
	select {
	case w.change <- struct{}{}:
	default:
	}
	return n, err
}

// transcript returns visible terminal text for matching short markers across writes.
func (w *watchTerminal) transcript() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ansi.Strip(w.output.String())
}

// readWatch waits for a new observable marker and reports which named markers have appeared.
func readWatch(ctx context.Context, h *runtimeCase, in struct {
	Until   string   `json:"until"`
	Observe []string `json:"observe"`
},
) (any, error) {
	if h.watch == nil {
		return nil, errors.New("no open watch terminal")
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	for {
		text := h.watch.transcript()
		if strings.Contains(text, in.Until) {
			seen := make([]string, 0, len(in.Observe))
			for _, marker := range in.Observe {
				if strings.Contains(text, marker) {
					seen = append(seen, marker)
				}
			}
			return map[string]any{"seen": seen}, nil
		}
		select {
		case _, ok := <-h.watch.change:
			if !ok {
				return nil, fmt.Errorf("watch exited before %q: %s", in.Until, h.watch.transcript())
			}
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for watch marker %q: %w\n%s", in.Until, ctx.Err(), text)
		}
	}
}

// closeWatch quits through the terminal, then checks the watch process's exit status.
func closeWatch(ctx context.Context, h *runtimeCase, _ struct{}) (any, error) {
	if h.watch == nil {
		return nil, errors.New("no open watch terminal")
	}
	const quit = "q"
	if _, err := io.WriteString(h.watch.pty, quit); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	select {
	case err := <-h.watch.done:
		closeErr := h.watch.pty.Close()
		h.watch = nil
		return map[string]any{"clean_exit": err == nil}, errors.Join(err, closeErr)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close reaps a test-owned watch process after an unsuccessful or incomplete case.
func (w *watchTerminal) Close() error {
	if w == nil {
		return nil
	}
	if err := w.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	closeErr := w.pty.Close()
	<-w.done
	return closeErr
}
