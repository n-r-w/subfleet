//go:build integration

package antigravity

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWorkAuditDistinguishesGuardedInputFromCleanup checks which attempts the private wrapper records.
func TestWorkAuditDistinguishesGuardedInputFromCleanup(t *testing.T) {
	t.Parallel()

	// Arrange the wrapper with a no-op client so no command reaches tmux.
	const socket = "subfleet-itest-audit"
	dir := t.TempDir()
	endpoint := filepath.Join(dir, socket)
	require.NoError(t, prepareAgyTmuxFault(dir, socket, endpoint, "/bin/true"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tmux-fault"), []byte("audit-work"), 0o600))
	audit := filepath.Join(dir, "tmux-recovery-commands")
	run := func(args ...string) {
		t.Helper()
		argv := append([]string{"-S", endpoint, "-f", "/dev/null"}, args...)
		output, err := exec.CommandContext(t.Context(), filepath.Join(dir, "tmux"), argv...).CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	guard := func(branch string) {
		t.Helper()
		run("if-shell", "-F", "-t", "%1", "#{==:#{pane_id},%1}", branch, "display-message -p 'pane changed'")
	}

	// Act and assert: inspections and guarded cleanup do not count as attempted work.
	run("display-message", "-p", "send-keys")
	guard("kill-pane -t %1")
	_, err := os.Stat(audit)
	require.ErrorIs(t, err, os.ErrNotExist)

	// Act and assert: record both guarded input verbs and direct work without retaining arguments.
	guard("send-keys -t %1 Escape")
	guard("paste-buffer -p -r -d -b fixture -t %1")
	run("load-buffer", "-b", "fixture", "-")
	run("new-session", "-d")
	operations, err := os.ReadFile(audit)
	require.NoError(t, err)
	require.Equal(t, "send-keys\npaste-buffer\nload-buffer\nnew-session\n", string(operations))
}
