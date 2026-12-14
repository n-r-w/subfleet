//go:build integration

package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/watch"
)

// watchLauncher executes watch against the same isolated daemon as the case's MCP client.
func watchLauncher(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, watchRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in watchRequest) (any, error) {
		if h.watch != nil || h.daemon.Endpoint() == "" {
			return nil, errors.New("watch case requires one active private daemon and no previous monitor")
		}
		client, err := binary()
		if err != nil {
			return nil, err
		}
		h.watch, err = watch.StartTerminal(ctx, client, h.daemon.Endpoint(), in.CWD, in.Agent, h.daemon.ConfigPath())
		return struct{}{}, err
	}
}

// prepareWatchCheckout gives watch a nested directory whose project root must be discovered through Git.
func prepareWatchCheckout(ctx context.Context, _ *runtimeCase, in struct {
	Root string `json:"root"`
},
) (any, error) {
	if err := watch.InitCheckout(ctx, in.Root); err != nil {
		return nil, err
	}
	const nestedPrefix = "nested-"
	cwd, err := os.MkdirTemp(in.Root, nestedPrefix)
	const gitDirectory = ".git"
	return map[string]string{"cwd": cwd, "git_common_dir": filepath.Join(in.Root, gitDirectory)}, err
}

// addWatchWorktree adds a sibling checkout prepared for the controlled Pi peer.
func addWatchWorktree(ctx context.Context, _ *runtimeCase, in struct {
	Root      string `json:"root"`
	BeforeAck string `json:"before_ack"`
},
) (any, error) {
	const linkedSuffix = "-linked"
	cwd := in.Root + linkedSuffix
	if err := watch.AddWorktree(ctx, in.Root, cwd); err != nil {
		return nil, err
	}
	const fixtureMode = "before-ack"
	return map[string]string{"cwd": cwd}, harness.WriteFile(cwd, fixtureMode, in.BeforeAck+"\n")
}

// removeWatchWorktree deletes the checkout without touching the parent repository.
func removeWatchWorktree(ctx context.Context, _ *runtimeCase, in struct {
	Root string `json:"root"`
	CWD  string `json:"cwd"`
},
) (any, error) {
	return struct{}{}, watch.RemoveWorktree(ctx, in.Root, in.CWD)
}

// watchRequest chooses the checkout and agent for a PTY launch.
type watchRequest struct {
	CWD   string `json:"cwd"`
	Agent string `json:"agent"`
}

// checkTerminalModes compares the observed switches with the case expectations.
func checkTerminalModes(w *watch.Terminal, alternate, mouse bool) error {
	alt, tracking, sgr := w.Modes()
	if alt != alternate || tracking != mouse || sgr != mouse {
		return fmt.Errorf(
			"watch terminal modes: alternate=%t tracking=%t SGR=%t; want alternate=%t tracking and SGR=%t",
			alt,
			tracking,
			sgr,
			alternate,
			mouse,
		)
	}
	return nil
}

// checkWatchModes observes normal navigation or native selection without closing the PTY.
func checkWatchModes(_ context.Context, h *runtimeCase, in struct {
	Mouse bool `json:"mouse"`
},
) (any, error) {
	if h.watch == nil {
		return nil, errors.New("no open watch terminal")
	}
	return struct{}{}, checkTerminalModes(h.watch, true, in.Mouse)
}

// readWatch optionally types a key, then reports which markers have appeared in the PTY output.
func readWatch(ctx context.Context, h *runtimeCase, in struct {
	Until   string   `json:"until"`
	Observe []string `json:"observe"`
	Key     string   `json:"key"`
},
) (any, error) {
	if h.watch == nil {
		return nil, errors.New("no open watch terminal")
	}
	if in.Key != "" {
		if err := h.watch.Send(in.Key); err != nil {
			return nil, err
		}
	}
	text, err := h.watch.WaitForText(ctx, in.Until)
	if err != nil {
		return nil, err
	}
	seen := make([]string, 0, len(in.Observe))
	for _, marker := range in.Observe {
		if strings.Contains(text, marker) {
			seen = append(seen, marker)
		}
	}
	return map[string]any{"seen": seen}, nil
}

// closeWatch exits the client and checks restoration before closing the terminal master.
func closeWatch(ctx context.Context, h *runtimeCase, in struct {
	Signal string `json:"signal"`
},
) (any, error) {
	w := h.watch
	if w == nil {
		return nil, errors.New("no open watch terminal")
	}
	initial, active, err := w.Settings()
	if err != nil {
		return nil, err
	}
	if *active == *initial {
		return nil, errors.New("watch did not change the original terminal settings")
	}
	if err := checkTerminalModes(w, true, true); err != nil {
		return nil, err
	}
	if err := requestWatchExit(w, in.Signal); err != nil {
		return nil, err
	}
	processErr, waitErr := w.WaitForExit(ctx)
	if waitErr != nil {
		return nil, waitErr
	}
	h.watch = nil
	restoredErr := checkRestored(w)
	return map[string]any{"clean_exit": processErr == nil, "terminal_restored": restoredErr == nil},
		errors.Join(processErr, restoredErr, w.Release())
}

// requestWatchExit translates the case request into terminal input or a process signal.
func requestWatchExit(w *watch.Terminal, signal string) error {
	const quit, interrupt, terminate, hangup = "q", "INT", "TERM", "HUP"
	switch signal {
	case "":
		return w.Send(quit)
	case interrupt:
		return w.Signal(syscall.SIGINT)
	case terminate:
		return w.Signal(syscall.SIGTERM)
	case hangup:
		return w.Signal(syscall.SIGHUP)
	default:
		return fmt.Errorf("unknown watch exit signal %q", signal)
	}
}

// checkRestored verifies terminal settings after the child exits, with the original PTY master open.
func checkRestored(w *watch.Terminal) error {
	initial, current, err := w.Settings()
	if err != nil {
		return err
	}
	if *current != *initial {
		return fmt.Errorf("watch did not restore terminal settings: got %+v, want %+v", current, initial)
	}
	return checkTerminalModes(w, false, false)
}
