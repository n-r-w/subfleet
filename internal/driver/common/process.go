package common

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const (
	terminateGrace = 500 * time.Millisecond // terminateGrace bounds graceful group exit.
	exitDrain      = time.Second            // exitDrain bounds pipe drain and exit diagnostics.
)

// Process owns an independent POSIX process group and its stdio pipes.
type Process struct {
	Input      *os.File
	Output     *os.File
	LaunchedAt time.Time
	process    *os.Process
	name       string
	protocol   string
	exited     chan struct{}
	done       chan struct{}
	exitErr    error
	cleanupErr error
}

// ProcessExitError wraps the diagnostics of a reaped leader.
type ProcessExitError struct{ cause error }

// Error returns the native exit diagnostic.
func (e ProcessExitError) Error() string { return e.cause.Error() }

// Unwrap exposes the original exit cause.
func (e ProcessExitError) Unwrap() error { return e.cause }

// AgentEnv gives a child the daemon's nested caller, global session ID and launch depth.
func AgentEnv(agent, id string, depth uint64) []string {
	const (
		caller    = "SUBFLEET_CALLER="
		sessionID = "SUBFLEET_SESSION_ID="
		level     = "SUBFLEET_DEPTH="
	)
	return []string{caller + agent, sessionID + id, level + strconv.FormatUint(depth, 10)}
}

// StartProcess launches the configured CLI with pipes owned independently of os/exec's wait.
func StartProcess(
	ctx context.Context,
	name, protocol, executable, cwd string,
	args []string,
	overrides map[string]string,
	env []string,
) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tail, err := NewDiagnosticTail()
	if err != nil {
		return nil, fmt.Errorf("prepare %s stderr: %w", name, err)
	}
	stdin, send, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("open %s stdin: %w", name, err)
	}
	read, stdout, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open %s stdout: %w", name, err), stdin.Close(), send.Close())
	}
	diagnostics, stderr, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open %s stderr: %w", name, err),
			stdin.Close(), send.Close(), read.Close(), stdout.Close())
	}
	// Close signals the group instead of letting os/exec kill only its leader on cancellation.
	//nolint:gosec // The executable and extra arguments come from the operator's local configuration.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), executable, args...)
	cmd.Dir = cwd
	cmd.Env = cmd.Environ()
	for key, value := range overrides {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Env = append(cmd.Env, env...)
	//nolint:exhaustruct_v5 // The process inherits all OS attributes except its process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	launchedAt := time.Now()
	startErr := cmd.Start()
	pipeErr := errors.Join(stdin.Close(), stdout.Close(), stderr.Close())
	if startErr != nil {
		return nil, errors.Join(fmt.Errorf("spawn %s %s: %w", name, protocol, startErr), pipeErr,
			send.Close(), read.Close(), diagnostics.Close())
	}
	p := &Process{
		Input:      send,
		Output:     read,
		LaunchedAt: launchedAt,
		process:    cmd.Process,
		name:       name,
		protocol:   protocol,
		exited:     make(chan struct{}),
		done:       make(chan struct{}),
		exitErr:    nil,
		cleanupErr: nil,
	}
	stderrDone := make(chan stderrResult, 1)
	go func() {
		_, readErr := io.Copy(tail, diagnostics)
		stderrDone <- stderrResult{
			text: StderrText(tail),
			err:  readErr,
		}
	}()
	go p.reap(cmd, diagnostics, stderrDone)
	return p, pipeErr
}

// stderrResult holds diagnostics separately from the native process exit status.
type stderrResult struct {
	text string
	err  error
}

// reap observes the leader independently of descendants that retain its diagnostics pipe.
func (p *Process) reap(cmd *exec.Cmd, diagnostics *os.File, stderrDone <-chan stderrResult) {
	defer close(p.done)
	err := cmd.Wait()
	close(p.exited)
	if err == nil {
		err = fmt.Errorf("exit status %d", cmd.ProcessState.ExitCode())
	}
	groupErr := p.signalGroup(syscall.SIGKILL)
	deadlineErr := diagnostics.SetReadDeadline(time.Now().Add(exitDrain))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, diagnostics.Close())
	}
	stderr := <-stderrDone
	var closeErr error
	if deadlineErr == nil {
		closeErr = diagnostics.Close()
	}
	p.cleanupErr = errors.Join(groupErr, deadlineErr, closeErr)
	p.exitErr = fmt.Errorf("backend %s %s process exited: %w", p.name, p.protocol, errors.Join(err, p.cleanupErr))
	if stderr.text != "" {
		p.exitErr = fmt.Errorf("%w\n%s", p.exitErr, stderr.text)
	}
	if stderr.err != nil {
		p.exitErr = errors.Join(p.exitErr, fmt.Errorf("read %s stderr: %w", p.name, stderr.err))
	}
}

// ExitCause distinguishes a pipe read error from the diagnostics of a reaped leader.
func (p *Process) ExitCause(ctx context.Context, readErr error) error {
	if readErr == nil {
		return p.WaitForExit(ctx)
	}
	cause := fmt.Errorf("read %s %s output: %w", p.name, p.protocol, readErr)
	select {
	case <-p.exited:
		return errors.Join(p.WaitForExit(ctx), cause)
	default:
		return cause
	}
}

// WaitForExit collects the exit status, or reports a closed pipe without proof of process exit.
func (p *Process) WaitForExit(ctx context.Context) error {
	timer := time.NewTimer(exitDrain)
	defer timer.Stop()
	select {
	case <-p.exited:
	case <-timer.C:
		return fmt.Errorf("RPC pipe closed without a %s exit status", p.name)
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-p.done:
		return ProcessExitError{cause: p.exitErr}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close terminates and reaps this exact group, and closes the parent's pipes.
func (p *Process) Close() error {
	stdinErr := p.Input.Close()
	var killErr error
	select {
	case <-p.exited:
		<-p.done
	default:
		killErr = p.signalGroup(syscall.SIGTERM)
		timer := time.NewTimer(terminateGrace)
		defer timer.Stop()
		select {
		case <-p.exited:
		case <-timer.C:
			killErr = errors.Join(killErr, p.signalGroup(syscall.SIGKILL))
		}
		<-p.done
	}
	return errors.Join(stdinErr, killErr, p.cleanupErr, p.Output.Close())
}

// signalGroup signals only the launched POSIX group and tolerates a group already gone.
func (p *Process) signalGroup(signal syscall.Signal) error {
	if err := syscall.Kill(-p.process.Pid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signal %s group %d with %s: %w", p.name, p.process.Pid, signal, err)
	}
	return nil
}
