//go:build integration

package antigravity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
)

// prepareSocketDirs starts a decoy with the same label under a second, private tmux directory.
func (h *Fixture) prepareSocketDirs(ctx context.Context, bin, label string) (string, error) {
	original, first, err := h.privateSocketPath(label)
	if err != nil {
		return "", err
	}
	relocated, second, err := h.privateSocketPath(label)
	if err != nil {
		return "", err
	}
	if _, spawnErr := fixtureTmux(ctx, bin, second, "new-session", "-d", "-s", agyUnrelated,
		"--", "/bin/sleep", "90"); spawnErr != nil {
		return "", spawnErr
	}
	h.t.Cleanup(func() {
		limit, cancel := context.WithTimeout(context.WithoutCancel(h.t.Context()), harness.Timeout)
		defer cancel()
		_, cleanupErr := fixtureTmux(limit, bin, second, "kill-server")
		require.NoError(h.t, cleanupErr)
	})
	h.original, h.relocated, h.decoy = original, relocated, second
	return first, nil
}

// privateSocketPath reserves a short test-owned directory for tmux's Unix socket.
func (h *Fixture) privateSocketPath(label string) (string, string, error) {
	dir, err := os.MkdirTemp("", "sf-tmux-")
	if err != nil {
		return "", "", err
	}
	h.t.Cleanup(func() { require.NoError(h.t, os.RemoveAll(dir)) })
	parent := filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.Mkdir(parent, 0o700); err != nil {
		return "", "", err
	}
	return dir, filepath.Join(parent, label), nil
}

// TerminalDirectory returns one of the case's two private launcher directories.
func (h *Fixture) TerminalDirectory(relocated bool) string {
	if relocated {
		return h.relocated
	}
	return h.original
}

// CheckSocketDecoy observes the untouched peer on the other same-label socket.
func (h *Fixture) CheckSocketDecoy(ctx context.Context, _ struct{}) (any, error) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return nil, err
	}
	rows, err := fixtureTmux(ctx, bin, h.decoy, "list-panes", "-a", "-F", "#{session_name}|#{pane_pid}")
	if err != nil {
		return nil, err
	}
	return map[string]any{"panes": strings.Fields(rows)}, nil
}
