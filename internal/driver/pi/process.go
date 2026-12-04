package pi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	terminateGrace = 500 * time.Millisecond // terminateGrace bounds graceful group exit.
	exitDrain      = time.Second            // exitDrain bounds pipe drain and exit diagnostics.
)

// handle owns the native process and the ordered reader for one conversation.
type handle struct {
	process     *os.Process
	launchedAt  time.Time
	stdin       *os.File
	stdout      *os.File
	exited      chan struct{}
	processDone chan struct{}
	readerDone  chan struct{}
	exitErr     error
	reapedErr   error
	pending     atomic.Pointer[rpcCall]
	epoch       uint64
	events      chan<- session.DriverEvent
}

var _ session.AgentHandle = (*handle)(nil)

// processExitError identifies a reaped Pi process separately from timeout or RPC refusal.
type processExitError struct{ cause error }

// Error returns the native exit diagnostic.
func (e processExitError) Error() string { return e.cause.Error() }

// Unwrap exposes the original exit cause.
func (e processExitError) Unwrap() error { return e.cause }

// startProcess creates kernel pipes and launches the CLI in an independently owned process group.
func startProcess(
	ctx context.Context,
	snapshot launchSnapshot,
	req session.LaunchRequest,
	args, env []string,
	events chan<- session.DriverEvent,
) (*handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tail, err := common.NewDiagnosticTail()
	if err != nil {
		return nil, fmt.Errorf("prepare Pi stderr: %w", err)
	}
	stdin, send, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("open Pi stdin: %w", err)
	}
	read, stdout, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open Pi stdout: %w", err), stdin.Close(), send.Close())
	}
	diagnostics, stderr, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(
			fmt.Errorf("open Pi stderr: %w", err),
			stdin.Close(),
			send.Close(),
			read.Close(),
			stdout.Close(),
		)
	}
	// The worker closes the entire process group rather than letting os/exec kill only its leader.
	//nolint:gosec // The executable and extra arguments come from the operator's local configuration.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), snapshot.Executable, args...)
	cmd.Dir = req.CWD
	cmd.Env = cmd.Environ()
	for key, value := range snapshot.Env {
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
		return nil, errors.Join(
			fmt.Errorf("spawn Pi RPC: %w", startErr),
			pipeErr,
			send.Close(),
			read.Close(),
			diagnostics.Close(),
		)
	}
	h := &handle{
		process:     cmd.Process,
		launchedAt:  launchedAt,
		stdin:       send,
		stdout:      read,
		exited:      make(chan struct{}),
		processDone: make(chan struct{}),
		readerDone:  make(chan struct{}),
		exitErr:     nil,
		reapedErr:   nil,
		pending:     atomic.Pointer[rpcCall]{},
		epoch:       req.Epoch,
		events:      events,
	}
	stderrDone := make(chan stderrResult, 1)
	go func() {
		_, readErr := io.Copy(tail, diagnostics)
		stderrDone <- stderrResult{text: common.StderrText(tail), err: readErr}
	}()
	go h.reap(cmd, diagnostics, stderrDone)
	go h.readProtocol(ctx)
	return h, pipeErr
}

// stderrResult holds diagnostics separately from the native process exit status.
type stderrResult struct {
	text string
	err  error
}

// reap observes the leader independently of descendants that retain its diagnostics pipe.
func (h *handle) reap(cmd *exec.Cmd, diagnostics *os.File, stderrDone <-chan stderrResult) {
	defer close(h.processDone)
	err := cmd.Wait()
	close(h.exited)
	if err == nil {
		err = fmt.Errorf("exit status %d", cmd.ProcessState.ExitCode())
	}
	groupErr := signalGroup(h.process.Pid, syscall.SIGKILL)
	deadlineErr := diagnostics.SetReadDeadline(time.Now().Add(exitDrain))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, diagnostics.Close())
	}
	stderr := <-stderrDone
	var closeErr error
	if deadlineErr == nil {
		closeErr = diagnostics.Close()
	}
	h.reapedErr = errors.Join(groupErr, deadlineErr, closeErr)
	h.exitErr = fmt.Errorf("backend Pi RPC process exited: %w", errors.Join(err, h.reapedErr))
	if stderr.text != "" {
		h.exitErr = fmt.Errorf("%w\n%s", h.exitErr, stderr.text)
	}
	if stderr.err != nil {
		h.exitErr = errors.Join(h.exitErr, fmt.Errorf("read Pi stderr: %w", stderr.err))
	}
}

// Close terminates and reaps this handle and joins its protocol reader.
func (h *handle) Close() error {
	stdinErr := h.stdin.Close()
	var killErr error
	select {
	case <-h.processDone:
	default:
		killErr = signalGroup(h.process.Pid, syscall.SIGTERM)
		timer := time.NewTimer(terminateGrace)
		defer timer.Stop()
		select {
		case <-h.processDone:
		case <-timer.C:
			killErr = errors.Join(killErr, signalGroup(h.process.Pid, syscall.SIGKILL))
			<-h.processDone
		}
	}
	stdoutErr := h.stdout.Close()
	<-h.readerDone
	return errors.Join(stdinErr, killErr, h.reapedErr, stdoutErr)
}

// signalGroup signals only the launched POSIX group and tolerates a group already gone.
func signalGroup(pid int, signal syscall.Signal) error {
	if err := syscall.Kill(-pid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signal Pi group %d with %s: %w", pid, signal, err)
	}
	return nil
}
