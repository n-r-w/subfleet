//go:build integration

package codex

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

// TestShadowConversation exercises isolated storage and delta-only continuation.
func TestShadowConversation(t *testing.T) {
	t.Parallel()
	// Arrange a native peer recording each request in its private working directory.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	req.Backend.Env["CAPTURE"] = filepath.Join(dir, "cwd")
	writeDraftCLI(t, dir, `printf '%s' "$PWD" > "$CAPTURE"
 input=$(/bin/cat)
 case "$*" in *"--sandbox read-only --ignore-user-config --ignore-rules --no-subagents"*"--json"*) ;; *) exit 5;; esac
 case "$*" in
 *"resume thread-abc -"*) [ "$input" = delta ] || exit 6;;
 *) [ "$input" = 'system rules

seed' ] || exit 7;;
 esac
 while [ "$1" != "-o" ]; do shift; done
 printf '%s' "$input" > "$2"
 printf '%s\n' '{"type":"thread.started","thread_id":"thread-abc"}'`)
	// Act on two successive turns of one epoch.
	epoch, err := New("test").OpenShadow(t.Context(), req)
	require.NoError(t, err)
	first, err := epoch.Append(t.Context(), "seed")
	require.NoError(t, err)
	second, err := epoch.Append(t.Context(), "delta")
	epoch.Close()
	// Assert the new reply contains only the delta and the private directory is gone.
	require.NoError(t, err)
	require.Contains(t, first, "seed")
	require.Equal(t, "delta", second)
	cwd, err := os.ReadFile(req.Backend.Env["CAPTURE"])
	require.NoError(t, err)
	require.NoDirExists(t, string(cwd))
}

// TestGenerateText verifies the isolated codex invocation and its I/O contract.
func TestGenerateText(t *testing.T) {
	t.Parallel()

	// Arrange a fake executable reachable only through the backend's PATH.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	capture := filepath.Join(dir, "args")
	req.Backend.Env["CAPTURE"] = capture
	writeDraftCLI(t, dir, `[ -z "$(/bin/ls -A)" ] || exit 4
printf '%s\n' "$PWD" "$@" > "$CAPTURE"
[ "$(/bin/cat)" = 'system rules

input prompt' ] || exit 5
[ "$CODEX_HOME" = "isolated-home" ] || exit 6
while [ "$1" != "-o" ]; do shift; done
printf '  draft answer  \n' > "$2"
printf 'not the last message\n'`)

	// Act by drafting with explicit model and thinking preferences.
	got, err := New("test").GenerateText(t.Context(), req)

	// Assert output and argv reflect only the isolated one-shot invocation.
	require.NoError(t, err)
	require.Equal(t, "draft answer", got)
	data, err := os.ReadFile(capture)
	require.NoError(t, err)
	workdir, args, ok := strings.Cut(string(data), "\n")
	require.True(t, ok)
	require.NotEqual(t, dir, workdir)
	require.Equal(t, []string{
		"exec", "--ephemeral", "--sandbox", "read-only", "--ignore-user-config", "--ignore-rules",
		"--no-subagents", "--skip-git-repo-check", "--color", "never", "-c", "project_doc_max_bytes=0",
		"-C", workdir, "-m", "test-model", "-c", "model_reasoning_effort=low", "-o",
		filepath.Join(workdir, "out.txt"), "-",
	}, strings.Split(strings.TrimSuffix(args, "\n"), "\n"))
	require.NoDirExists(t, workdir)

	// Arrange a CLI that does not write an output file.
	writeDraftCLI(t, dir, "printf '  fallback answer  \\n'")
	// Act by running the same request.
	got, err = New("test").GenerateText(t.Context(), req)
	// Assert stdout is used when the output file is unavailable.
	require.NoError(t, err)
	require.Equal(t, "fallback answer", got)

	// Arrange a CLI that writes more than 64 KiB to the output file.
	oversized := filepath.Join(dir, "oversized.txt")
	require.NoError(t, os.WriteFile(oversized, []byte(strings.Repeat("a", draftStdoutLimit+4096)), 0o600))
	req.Backend.Env["OVERSIZED"] = oversized
	writeDraftCLI(t, dir, `while [ "$1" != "-o" ]; do shift; done
/bin/cat "$OVERSIZED" > "$2"`)

	// Act by generating from the oversized output file.
	got, err = New("test").GenerateText(t.Context(), req)

	// Assert reading out.txt is bounded to 64 KiB.
	require.NoError(t, err)
	require.Len(t, got, draftStdoutLimit)
}

// TestGenerateTextFailures preserves CLI stderr and honors an in-flight deadline.
func TestGenerateTextFailures(t *testing.T) {
	t.Parallel()

	// Arrange a non-zero CLI exit with diagnostics distinct from stdout.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	writeDraftCLI(t, dir, "printf 'bad configuration\\n' >&2; exit 7")
	svc := New("test")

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
			Bin:       "codex",
			ExtraArgs: []string{"--do-not-forward"},
			Env:       map[string]string{"PATH": dir},
			Settings:  []byte(`{"codex_home":"isolated-home"}`),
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
	target := filepath.Join(dir, "codex")
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `cat > "$1" && chmod 0700 "$1"`, "sh", target)
	cmd.Stdin = strings.NewReader("#!/bin/sh\n" + script + "\n")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
