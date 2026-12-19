//go:build integration

package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Terminal keeps one process attached to a test-owned pseudoterminal.
type Terminal struct {
	// cmd is the running watch subprocess attached to the PTY slave.
	cmd *exec.Cmd
	// pty is the PTY master file descriptor read and written by the test.
	pty *os.File
	// initial stores the termios state captured before watch entered raw mode.
	initial *term.State
	// mu guards concurrent reads and writes to output.
	mu sync.Mutex
	// output accumulates raw bytes emitted by the PTY master.
	output strings.Builder
	// change signals waiting assertions when new output arrives or the stream closes.
	change chan struct{}
	// done receives the subprocess Wait result once output capture ends.
	done chan error
}

// StartTerminal launches a monitor with a private PTY.
func StartTerminal(
	ctx context.Context,
	client harness.ClientExecutable,
	endpoint, cwd, agent, configPath string,
) (*Terminal, error) {
	cmd := exec.CommandContext(ctx, client.Path, watchCommand, urlFlag, endpoint, agentFlag, agent)
	cmd.Dir = cwd
	const raceEnv, termEnv, raceExit = "GORACE", "TERM=xterm-256color", " atexit_sleep_ms=0"
	cmd.Env = append(watchGitEnvironment(cmd.Environ()), termEnv, "COLORTERM=truecolor", "NO_COLOR=", "TMUX=",
		raceEnv+"="+os.Getenv(raceEnv)+raceExit)
	cmd.Env = append(cmd.Env, client.Env...)
	cmd.Env = append(cmd.Env, configEnv+configPath)
	return startTerminal(cmd)
}

// startTerminal saves the terminal state before the client can switch it to raw mode.
func startTerminal(cmd *exec.Cmd) (*Terminal, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = slave.Close() }()
	initial, err := term.GetState(master.Fd())
	if err != nil {
		return nil, errors.Join(err, master.Close())
	}
	if err = pty.Setsize(master, &pty.Winsize{Rows: 27, Cols: 130, X: 0, Y: 0}); err != nil {
		return nil, errors.Join(err, master.Close())
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	//nolint:exhaustruct_v5 // Keep platform defaults except for the private session and its controlling terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		return nil, errors.Join(err, master.Close())
	}
	w := &Terminal{
		cmd:     cmd,
		pty:     master,
		initial: initial,
		mu:      sync.Mutex{},
		output:  strings.Builder{},
		change:  make(chan struct{}, 1),
		done:    make(chan error, 1),
	}
	go w.capture()
	return w, nil
}

// capture records all bytes until the monitor exits and signals on new output.
func (w *Terminal) capture() {
	_, _ = io.Copy(w, w.pty)
	w.done <- w.cmd.Wait()
	close(w.change)
}

// Write records a PTY chunk, waking a case waiting for rendered output.
func (w *Terminal) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.output.Write(p)
	select {
	case w.change <- struct{}{}:
	default:
	}
	return n, err
}

// terminalOutput snapshots the bytes received by the still-open PTY master.
func (w *Terminal) terminalOutput() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.output.String()
}

// Modes observes the latest alternate-screen, mouse tracking and SGR switches.
func (w *Terminal) Modes() (alternate, tracking, sgr bool) {
	output := w.terminalOutput()
	enabled := func(set, reset string) bool { return strings.LastIndex(output, set) > strings.LastIndex(output, reset) }
	alternate = enabled(ansi.SetModeAltScreenSaveCursor, ansi.ResetModeAltScreenSaveCursor)
	tracking = enabled(ansi.SetModeMouseButtonEvent, ansi.ResetModeMouseButtonEvent) ||
		enabled(ansi.SetModeMouseAnyEvent, ansi.ResetModeMouseAnyEvent) ||
		enabled(ansi.SetModeMouseNormal, ansi.ResetModeMouseNormal)
	sgr = enabled(ansi.SetModeMouseExtSgr, ansi.ResetModeMouseExtSgr)
	return alternate, tracking, sgr
}

// Settings returns snapshots of the original and current termios states while the master is open.
func (w *Terminal) Settings() (initial, current *term.State, err error) {
	saved := *w.initial
	current, err = term.GetState(w.pty.Fd())
	return &saved, current, err
}

// Send types literal input into the pseudoterminal.
func (w *Terminal) Send(input string) error {
	_, err := io.WriteString(w.pty, input)
	return err
}

// WaitForText returns the ANSI-stripped transcript when the supplied marker appears.
func (w *Terminal) WaitForText(ctx context.Context, marker string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	for {
		text := ansi.Strip(w.terminalOutput())
		if strings.Contains(text, marker) {
			return text, nil
		}
		select {
		case _, ok := <-w.change:
			if !ok {
				return "", fmt.Errorf("watch exited before %q: %s", marker, ansi.Strip(w.terminalOutput()))
			}
		case <-ctx.Done():
			return "", fmt.Errorf("wait for watch marker %q: %w\n%s", marker, ctx.Err(), text)
		}
	}
}

// WaitForExit separates the child result from a failed wait.
func (w *Terminal) WaitForExit(ctx context.Context) (processErr, waitErr error) {
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	select {
	case err := <-w.done:
		return err, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Release closes the PTY master after the child has been reaped and the test has read the final terminal state.
func (w *Terminal) Release() error {
	return w.pty.Close()
}

// Signal sends a signal to the client without closing its PTY.
func (w *Terminal) Signal(signal os.Signal) error {
	return w.cmd.Process.Signal(signal)
}

// Close reaps a test-owned watch process after an unsuccessful or incomplete case.
func (w *Terminal) Close() error {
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
