// Package ptyterm adapts host pseudo-terminals to the terminal registry.
package ptyterm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/terminal"
)

// Host shell defaults and the grace period before forced termination.
const (
	shellEnvironment = "SHELL"
	bash             = "/bin/bash"
	sh               = "/bin/sh"
	ptyTerm          = "TERM=xterm-256color"
	ptyColorTerm     = "COLORTERM=truecolor"
	terminationGrace = time.Second
	signalExitOffset = 128
)

// Service starts host shell terminals.
type Service struct{}

var _ terminal.PTYRunner = (*Service)(nil)

// New constructs the host PTY adapter.
func New() *Service { return &Service{} }

// Start launches a shell whose lifetime is independent of the admission context.
func (s *Service) Start(ctx context.Context, spec terminal.PTYSpec) (terminal.PTYProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	shell, err := findShell()
	if err != nil {
		return nil, err
	}
	// Shell lifetime belongs to the terminal registry, not the originating POST.
	//nolint:gosec,noctx // Shell is selected from executable host shell paths; lifetime is registry-owned.
	cmd := exec.Command(shell)
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(), ptyTerm, ptyColorTerm)
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: spec.Rows, Cols: spec.Cols, X: 0, Y: 0})
	if err != nil {
		return nil, fmt.Errorf("start shell: %w", err)
	}
	file, pollErr := pollableMaster(master)
	if pollErr != nil {
		file = master
	} else {
		_ = master.Close()
	}
	p := &process{
		master:    file,
		cmd:       cmd,
		done:      make(chan struct{}),
		signalMu:  sync.Mutex{},
		reaping:   false,
		code:      0,
		waitErr:   nil,
		closeOnce: sync.Once{},
		closeErr:  nil,
		writeMu:   sync.Mutex{},
	}
	go p.reap()
	if pollErr != nil {
		return nil, errors.Join(fmt.Errorf("configure PTY polling: %w", pollErr), p.Close())
	}
	return p, nil
}

// findShell returns a usable absolute shell executable.
func findShell() (string, error) {
	for _, shell := range []string{os.Getenv(shellEnvironment), bash, sh} {
		executable, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		if absolute, absErr := filepath.Abs(executable); absErr == nil {
			return absolute, nil
		}
	}

	return "", errors.New("no executable shell found")
}

// pollableMaster registers a master descriptor already in nonblocking mode with Go's poller.
func pollableMaster(master *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.SetNonblock(fd, true); err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	file := os.NewFile(
		uintptr(fd),
		master.Name(),
	)
	return file, nil
}

// process owns one shell leader, PTY master, and the sole reaper.
type process struct {
	// master is pollable so close and write cancellation interrupt I/O.
	master *os.File
	// cmd owns the leader whose process-group ID is its PID.
	cmd *exec.Cmd
	// done publishes the reaper's exit result.
	done chan struct{}
	// signalMu serializes group signaling with the transition to reaping.
	signalMu sync.Mutex
	// reaping prohibits all subsequent numeric group signals.
	reaping bool
	// code is the exit code published by done.
	code int
	// waitErr reports failures beyond an ordinary nonzero process exit.
	waitErr error
	// closeOnce serializes process termination and master close.
	closeOnce sync.Once
	// closeErr is the persistent termination result.
	closeErr error
	// writeMu serializes per-write deadline changes.
	writeMu sync.Mutex
}

var _ terminal.PTYProcess = (*process)(nil)

// Shell returns the executable selected at launch.
func (p *process) Shell() string { return p.cmd.Path }

// Read receives PTY output without taking the write lock.
func (p *process) Read(b []byte) (int, error) {
	n, err := p.master.Read(b)
	// Linux reports a closed slave as EIO; closing the master locally reports fs.ErrClosed.
	if errors.Is(err, io.EOF) || errors.Is(err, fs.ErrClosed) ||
		(runtime.GOOS == "linux" && errors.Is(err, unix.EIO)) {
		return n, io.EOF
	}
	return n, err
}

// Write interrupts a blocked write on cancellation without affecting PTY reads.
func (p *process) Write(ctx context.Context, b []byte) (int, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = p.master.SetWriteDeadline(time.Now())
		close(interrupted)
	})
	n, err := p.master.Write(b)
	if !stop() {
		<-interrupted
		err = errors.Join(err, ctx.Err(), p.master.SetWriteDeadline(time.Time{}))
	}
	return n, err
}

// Resize updates the terminal dimensions, notifying foreground programs.
func (p *process) Resize(cols, rows uint16) error {
	return pty.Setsize(p.master, &pty.Winsize{Rows: rows, Cols: cols, X: 0, Y: 0})
}

// Wait returns the already-reaped leader's status once it is available.
func (p *process) Wait() (int, error) { <-p.done; return p.code, p.waitErr }

// reap observes exit without releasing the PID, disables group signals, and then reaps.
func (p *process) reap() {
	defer close(p.done)
	observerErr := observeExit(p.cmd.Process.Pid)
	p.signalMu.Lock()
	if observerErr != nil {
		// Ownership is still known here, but an unavailable observer cannot guard a later signal.
		observerErr = errors.Join(observerErr, p.signalLocked(unix.SIGKILL))
	}
	p.reaping = true
	p.signalMu.Unlock()
	err := p.cmd.Wait()
	state := p.cmd.ProcessState
	p.code = state.ExitCode()
	if state != nil {
		if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			p.code = signalExitOffset + int(status.Signal())
		}
	}

	if _, ordinaryExit := errors.AsType[*exec.ExitError](err); !ordinaryExit {
		p.waitErr = err
	}
	p.waitErr = errors.Join(observerErr, p.waitErr)
}

// Close sends a bounded termination sequence and releases pending master I/O.
func (p *process) Close() error {
	p.closeOnce.Do(func() {
		p.signalMu.Lock()
		err := errors.Join(p.signalLocked(unix.SIGHUP), p.signalLocked(unix.SIGTERM))
		p.signalMu.Unlock()
		err = errors.Join(err, p.master.Close())
		timer := time.NewTimer(terminationGrace)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			p.signalMu.Lock()
			err = errors.Join(err, p.signalLocked(unix.SIGKILL))
			p.signalMu.Unlock()
		}
		_, waitErr := p.Wait()
		p.closeErr = errors.Join(err, waitErr)
	})
	return p.closeErr
}

// signalLocked requires signalMu and never uses a group ID that could have been reused.
func (p *process) signalLocked(sig unix.Signal) error {
	if p.reaping {
		return nil
	}
	err := unix.Kill(-p.cmd.Process.Pid, sig)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	return err
}
