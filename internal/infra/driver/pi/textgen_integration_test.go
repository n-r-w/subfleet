//go:build integration

package pi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// TestGenerateText verifies the isolated pi invocation and its I/O contract.
func TestGenerateText(t *testing.T) {
	t.Parallel()

	// Arrange a fake executable reachable only through the backend's PATH.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	capture := filepath.Join(dir, "args")
	req.Backend.Env["CAPTURE"] = capture
	writeDraftCLI(t, dir, `[ -z "$(/bin/ls -A)" ] || exit 4
printf '%s\n' "$PWD" "$@" > "$CAPTURE"
[ "$(/bin/cat)" = 'input prompt' ] || exit 5
printf '  draft answer  \n'`)

	// Act by drafting with explicit model and thinking preferences.
	got, err := New().GenerateText(t.Context(), req)

	// Assert output and argv reflect only the isolated one-shot invocation.
	require.NoError(t, err)
	require.Equal(t, "draft answer", got)
	data, err := os.ReadFile(capture)
	require.NoError(t, err)
	workdir, args, ok := strings.Cut(string(data), "\n")
	require.True(t, ok)
	require.NotEqual(t, dir, workdir)
	require.Equal(t, []string{
		"--print", "--no-session", "--no-tools", "--no-mcp", "--no-extensions", "--no-skills",
		"--no-prompt-templates", "--no-context-files", "--no-approve", "--system-prompt", "system rules",
		"--model", "test-model", "--thinking", "low",
	}, strings.Split(strings.TrimSuffix(args, "\n"), "\n"))
	require.NoDirExists(t, workdir)
}

// TestGenerateTextFailures preserves CLI stderr and honors an in-flight deadline.
func TestGenerateTextFailures(t *testing.T) {
	t.Parallel()

	// Arrange a non-zero CLI exit with diagnostics distinct from stdout.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	writeDraftCLI(t, dir, "printf 'bad configuration\\n' >&2; exit 7")
	svc := New()

	// Act by invoking the broken backend.
	_, err := svc.GenerateText(t.Context(), req)

	// Assert the native diagnostic survives inside a textgen.CommandError.
	cmdErr, isCmdErr := errors.AsType[*domaintextgen.CommandError](err)
	require.True(t, isCmdErr)
	require.Contains(t, cmdErr.Stderr, "bad configuration")
	require.ErrorContains(t, err, "bad configuration")

	// Arrange a live process that cannot finish before the request deadline.
	writeDraftCLI(t, dir, "printf 'draft started\\n' >&2; exec /bin/sleep 30")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()

	// Act with a deadline while the subprocess runs.
	_, err = svc.GenerateText(ctx, req)

	// Assert the process ran and the deadline remains identifiable.
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "draft started")
}

// draftTestRequest creates a backend without relying on the daemon environment.
func draftTestRequest(dir string) textgenuc.Request {
	return textgenuc.Request{
		Backend: config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       "pi",
			ExtraArgs: []string{"--do-not-forward"},
			Env:       map[string]string{"PATH": dir},
			Settings:  nil,
		},
		Model:        mo.Some("test-model"),
		Thinking:     mo.Some("low"),
		SystemPrompt: "system rules",
		Prompt:       "input prompt",
	}
}

// writeDraftCLI installs a stub in the test backend's PATH via a child shell so the test process
// never holds an open writable fd to the executable during concurrent parallel fork/exec (ETXTBSY).
func writeDraftCLI(t *testing.T, dir, script string) {
	t.Helper()
	target := filepath.Join(dir, "pi")
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `cat > "$1" && chmod 0700 "$1"`, "sh", target)
	cmd.Stdin = strings.NewReader("#!/bin/sh\n" + script + "\n")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
