// Package proc manages backend subprocesses, process groups, and bounded diagnostic capture.
package proc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/armon/circbuf"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
)

const (
	terminateGrace        = 500 * time.Millisecond // terminateGrace bounds graceful group exit.
	exitDrain             = time.Second            // exitDrain bounds pipe drain and exit diagnostics.
	pipeCloseTimeout      = time.Second            // pipeCloseTimeout bounds waiting on inherited pipes after exit.
	descendantReapTimeout = 2 * time.Second        // descendantReapTimeout bounds opt-in launch-marker teardown.
	descendantReapGrace   = 100 * time.Millisecond // descendantReapGrace bounds SIGTERM grace for detached children.

	// processLaunchMarkerEnv tags opt-in stdio process trees for descendant teardown.
	processLaunchMarkerEnv = "SUBFLEET_PROCESS_LAUNCH"

	agentCallerEnv    = "SUBFLEET_CALLER="           // agentCallerEnv passes the nested caller role name.
	agentSessionIDEnv = configenv.SessionIDEnv + "=" // agentSessionIDEnv passes the global session ID.
	agentDepthEnv     = "SUBFLEET_DEPTH="            // agentDepthEnv passes the current delegation depth.

	processStarted = "backend process started" // processStarted logs child process creation at debug level.
	processExited  = "backend process exited"  // processExited logs child process termination at debug level.

	// Structured log attribute keys for process lifecycle debug records.
	logKeySessionID  = "session_id"
	logKeyDriver     = "driver"
	logKeyProtocol   = "protocol"
	logKeyPID        = "pid"
	logKeyExecutable = "executable"
	logKeyCWD        = "cwd"
	logKeyExitCode   = "exit_code"
	logKeyError      = "error"
)

// processOptions configures optional behaviors on StartProcess.
type processOptions struct {
	// launchMarkerTeardown enables env-marker descendant reaping after the leader exits.
	launchMarkerTeardown bool
}

// ProcessOption customizes StartProcess behavior.
type ProcessOption func(*processOptions)

// WithLaunchMarkerTeardown enables OS-aware launch-marker descendant cleanup during process reap.
func WithLaunchMarkerTeardown() ProcessOption {
	return func(opts *processOptions) {
		opts.launchMarkerTeardown = true
	}
}

// syncedTail guards a bounded stderr ring buffer for concurrent live reads and pipe copies.
type syncedTail struct {
	// mu serializes ring-buffer writes and text snapshots.
	mu sync.Mutex
	// buf retains the most recent stderr bytes up to diagnosticLimit.
	buf *circbuf.Buffer
}

// syncedTail is the stderr writer for long-lived backend processes.
var _ io.Writer = (*syncedTail)(nil)

// Write appends stderr bytes to the bounded ring buffer under lock.
func (s *syncedTail) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

// Text returns a snapshot of the bounded stderr tail safe for concurrent callers.
func (s *syncedTail) Text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return stderrText(s.buf)
}

// Process owns an independent POSIX process group and its stdio pipes.
type Process struct {
	// Input is the parent write end of the child's stdin pipe.
	Input *os.File
	// Output is the parent read end of the child's stdout pipe.
	Output *os.File
	// LaunchedAt records the timestamp immediately before spawning the child.
	LaunchedAt time.Time
	// process is the spawned process group leader.
	process *os.Process
	// name is the backend display name used in diagnostics and logs.
	name string
	// protocol labels the child's transport protocol in diagnostics and logs.
	protocol string
	// sessionID is the global session ID attached to lifecycle logs.
	sessionID string
	// launchMarker tags the child environment for opt-in descendant reaping.
	launchMarker string
	// stderr captures the bounded, concurrency-safe stderr tail.
	stderr *syncedTail
	// exited closes as soon as the leader Wait call returns.
	exited chan struct{}
	// done closes after group cleanup, stderr drain, and exitErr assignment complete.
	done chan struct{}
	// exitErr holds the combined exit and diagnostic error published by closing done.
	exitErr error
	// cleanupErr holds any error from signaling, descendant reaping, or closing diagnostics.
	cleanupErr error
}

// Stderr returns a snapshot of the process's live bounded stderr tail.
func (p *Process) Stderr() string {
	if p == nil || p.stderr == nil {
		return ""
	}
	return p.stderr.Text()
}

// ProcessExitError wraps the diagnostics of a reaped leader.
type ProcessExitError struct {
	// cause is the underlying exit error and captured diagnostics.
	cause error
}

// Error returns the native exit diagnostic.
func (e ProcessExitError) Error() string { return e.cause.Error() }

// Unwrap exposes the original exit cause.
func (e ProcessExitError) Unwrap() error { return e.cause }

// ManagedBridge returns the non-secret stdio command for the current daemon listener.
func ManagedBridge(daemonURL string) (executable string, args []string, err error) {
	const mcp, urlFlag = "mcp", "--url"
	executable, err = os.Executable()
	if err != nil {
		return "", nil, fmt.Errorf("resolve Subfleet bridge: %w", err)
	}
	return executable, []string{mcp, urlFlag, daemonURL}, nil
}

// ManagedEnv passes the proof directly to a managed process, outside its saved snapshot.
func ManagedEnv(proof string) []string { return []string{configenv.ManagedProofEnv + "=" + proof} }

// LaunchEnvironment consumes a fresh command environment, discarding inherited and configured
// credentials before adding the launcher's binding. Probes receive neither credential.
func LaunchEnvironment(base []string, overrides map[string]string, binding []string) []string {
	for key, value := range overrides {
		base = append(base, key+"="+value)
	}
	base = slices.DeleteFunc(base, func(entry string) bool {
		return strings.HasPrefix(entry, agentSessionIDEnv) || strings.HasPrefix(entry, configenv.ManagedProofEnv+"=")
	})
	return append(base, binding...)
}

// AgentEnv gives a child the daemon's nested caller, global session ID and launch depth.
func AgentEnv(agent, id string, depth uint64) []string {
	return []string{agentCallerEnv + agent, agentSessionIDEnv + id, agentDepthEnv + strconv.FormatUint(depth, 10)}
}

// extractSessionID finds the global session ID injected via AgentEnv.
func extractSessionID(env []string) string {
	for _, entry := range env {
		if id, ok := strings.CutPrefix(entry, agentSessionIDEnv); ok {
			return id
		}
	}
	return ""
}

// StartProcess launches the configured CLI with pipes owned independently of os/exec's wait.
func StartProcess(
	ctx context.Context,
	name, protocol, executable, cwd string,
	args []string,
	overrides map[string]string,
	env []string,
	opts ...ProcessOption,
) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Close owns cancellation so the whole group is signaled, not just its leader.
	cmd, err := newCommand(context.WithoutCancel(ctx), executable, cwd, args, overrides, env)
	if err != nil {
		return nil, fmt.Errorf("spawn %s %s: %w", name, protocol, err)
	}
	var cfg processOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	tailBuf, err := newDiagnosticTail()
	if err != nil {
		return nil, fmt.Errorf("prepare %s stderr: %w", name, err)
	}
	tail := &syncedTail{
		mu:  sync.Mutex{},
		buf: tailBuf,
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
	var launchMarker string
	if cfg.launchMarkerTeardown {
		launchMarker = strings.ToLower(rand.Text())
		cmd.Env = append(cmd.Env, processLaunchMarkerEnv+"="+launchMarker)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	launchedAt := time.Now()
	startErr := cmd.Start()
	pipeErr := errors.Join(stdin.Close(), stdout.Close(), stderr.Close())
	if startErr != nil {
		return nil, errors.Join(fmt.Errorf("spawn %s %s: %w", name, protocol, startErr), pipeErr,
			send.Close(), read.Close(), diagnostics.Close())
	}
	sessionID := extractSessionID(env)
	p := &Process{
		Input:        send,
		Output:       read,
		LaunchedAt:   launchedAt,
		process:      cmd.Process,
		name:         name,
		protocol:     protocol,
		sessionID:    sessionID,
		launchMarker: launchMarker,
		stderr:       tail,
		exited:       make(chan struct{}),
		done:         make(chan struct{}),
		exitErr:      nil,
		cleanupErr:   nil,
	}
	slog.LogAttrs(ctx, slog.LevelDebug, processStarted,
		slog.String(logKeySessionID, sessionID),
		slog.String(logKeyDriver, name),
		slog.String(logKeyProtocol, protocol),
		slog.Int(logKeyPID, cmd.Process.Pid),
		slog.String(logKeyExecutable, cmd.Path),
		slog.String(logKeyCWD, cwd),
	)
	stderrDone := make(chan stderrResult, 1)
	go func() {
		_, readErr := io.Copy(tail, diagnostics)
		stderrDone <- stderrResult{
			text: tail.Text(),
			err:  readErr,
		}
	}()
	go p.reap(context.WithoutCancel(ctx), cmd, diagnostics, stderrDone)
	return p, pipeErr
}

// stderrResult holds diagnostics separately from the native process exit status.
type stderrResult struct {
	// text is the formatted bounded stderr snapshot captured on drain completion.
	text string
	// err is any pipe read error returned while draining stderr.
	err error
}

// reap observes the leader independently of descendants that retain its diagnostics pipe.
func (p *Process) reap(ctx context.Context, cmd *exec.Cmd, diagnostics *os.File, stderrDone <-chan stderrResult) {
	defer close(p.done)
	err := cmd.Wait()
	close(p.exited)
	if err == nil {
		err = fmt.Errorf("exit status %d", cmd.ProcessState.ExitCode())
	}
	groupErr := p.signalGroup(syscall.SIGKILL)
	var reapErr error
	if p.launchMarker != "" {
		reapCtx, cancel := context.WithTimeout(ctx, descendantReapTimeout)
		reapErr = ReapLaunchDescendants(reapCtx, ReapOptions{
			EnvName:      processLaunchMarkerEnv,
			EnvValue:     p.launchMarker,
			LiveLeader:   0,
			ExcludedPIDs: nil,
			Grace:        descendantReapGrace,
		})
		cancel()
	}
	deadlineErr := diagnostics.SetReadDeadline(time.Now().Add(exitDrain))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, diagnostics.Close())
	}
	stderr := <-stderrDone
	var closeErr error
	if deadlineErr == nil {
		closeErr = diagnostics.Close()
	}
	p.cleanupErr = errors.Join(groupErr, reapErr, deadlineErr, closeErr)
	p.exitErr = fmt.Errorf("backend %s %s process exited: %w", p.name, p.protocol, errors.Join(err, p.cleanupErr))
	if stderr.text != "" {
		p.exitErr = fmt.Errorf("%w\n%s", p.exitErr, stderr.text)
	}
	if stderr.err != nil {
		p.exitErr = errors.Join(p.exitErr, fmt.Errorf("read %s stderr: %w", p.name, stderr.err))
	}
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	slog.LogAttrs(ctx, slog.LevelDebug, processExited,
		slog.String(logKeySessionID, p.sessionID),
		slog.String(logKeyDriver, p.name),
		slog.String(logKeyProtocol, p.protocol),
		slog.Int(logKeyPID, p.process.Pid),
		slog.Int(logKeyExitCode, exitCode),
		slog.Any(logKeyError, p.cleanupErr),
	)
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

// CapturedOutput holds bounded stdout prefix and stderr tail captured from a command.
type CapturedOutput struct {
	// StdoutPrefix contains only complete leading stdout lines for version parsing.
	StdoutPrefix string
	// Stdout contains the formatted stdout prefix including any truncation marker.
	Stdout string
	// Stderr contains the formatted stderr tail including any truncation marker.
	Stderr string
}

// RunCaptured runs a command in its own process group with a timeout and bounded output capture.
func RunCaptured(
	ctx context.Context,
	path string,
	args []string,
	cwd string,
	env map[string]string,
	timeout time.Duration,
) (CapturedOutput, error) {
	stdout := stdoutPrefix{data: nil, written: 0, limit: diagnosticLimit}
	stderr, err := runCaptured(ctx, path, args, cwd, env, timeout, &stdout)
	return CapturedOutput{
		StdoutPrefix: stdout.versionText(),
		Stdout:       stdout.diagnosticText(),
		Stderr:       stderr,
	}, err
}

// RunWithStdout runs a probe with the same timeout and teardown as RunCaptured, but sends all stdout to dst.
func RunWithStdout(
	ctx context.Context,
	path string,
	args []string,
	cwd string,
	env map[string]string,
	timeout time.Duration,
	dst io.Writer,
) error {
	stderr, err := runCaptured(ctx, path, args, cwd, env, timeout, dst)
	if err != nil && stderr != "" {
		return fmt.Errorf("%w\n%s", err, stderr)
	}
	return err
}

// RunWithStdinStdout sends stdin to a one-shot command and captures bounded output.
// Stdout is the retained prefix; stderr retains the diagnostic tail. The caller owns the deadline.
func RunWithStdinStdout(
	ctx context.Context,
	name, binary, cwd string,
	args, env []string,
	stdin string,
	maxStdoutBytes int,
) (stdout, stderr string, exitCode int, err error) {
	cmd, err := newCommand(ctx, binary, cwd, args, nil, env)
	if err != nil {
		return "", "", -1, fmt.Errorf("prepare %s: %w", name, errors.Join(err, ctx.Err()))
	}
	prefix := stdoutPrefix{data: nil, written: 0, limit: max(0, maxStdoutBytes)}
	cmd.Stdin, cmd.Stdout = strings.NewReader(stdin), &prefix
	stderr, exitCode, err = runOneShot(ctx, cmd)
	if err != nil {
		err = fmt.Errorf("run %s: %w", name, err)
	}
	return string(prefix.data), stderr, exitCode, err
}

// runCaptured owns the process and bounded stderr capture for non-interactive probes.
func runCaptured(
	ctx context.Context,
	path string,
	args []string,
	cwd string,
	env map[string]string,
	timeout time.Duration,
	stdout io.Writer,
) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := newCommand(ctx, path, cwd, args, env, nil)
	if err != nil {
		return "", errors.Join(err, ctx.Err())
	}
	cmd.Stdout = stdout
	stderr, _, err := runOneShot(ctx, cmd)
	return stderr, err
}

// runOneShot runs a configured command with bounded diagnostics and process-group teardown.
func runOneShot(ctx context.Context, cmd *exec.Cmd) (diagnostics string, exitCode int, err error) {
	// A descendant may still own the command's pipes after the leader exits.
	killProcessGroup := func() error {
		killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(killErr, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return killErr
	}
	cmd.Cancel = killProcessGroup
	cmd.WaitDelay = pipeCloseTimeout
	stderr, err := newDiagnosticTail()
	if err != nil {
		return "", -1, fmt.Errorf("prepare captured stderr: %w", err)
	}
	cmd.Stderr = stderr
	runErr := cmd.Run()
	exitCode = -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	if runErr != nil {
		ctxErr := ctx.Err()
		if cmd.Process != nil {
			// A non-zero exit can mask ErrWaitDelay while descendants still hold the pipes.
			if killErr := killProcessGroup(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
				runErr = errors.Join(runErr, fmt.Errorf("kill one-shot process group: %w", killErr))
			}
		}
		return stderrText(stderr), exitCode, errors.Join(runErr, ctxErr)
	}
	return stderrText(stderr), exitCode, nil
}
