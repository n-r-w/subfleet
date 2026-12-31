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

// TestShadowConversation checks independent requests with stable cache inputs.
func TestShadowConversation(t *testing.T) {
	t.Parallel()
	// Arrange a native peer recording each request in its private working directory.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	req.Backend.Env["CAPTURE"] = filepath.Join(dir, "cwd")
	writeDraftCLI(t, dir, `printf '%s' "$PWD" > "$CAPTURE"
 input=$(/bin/cat)
 case "$*" in
 *"--no-tools --no-mcp"*"--system-prompt system rules"*"--session-dir $PWD/"*) ;;
 *) exit 5;; esac
 # Require an explicit empty source, distinct from a missing argument.
 check_append() {
   while [ "$#" -ge 2 ]; do
     if [ "$1" = "--append-system-prompt" ]; then [ -z "$2" ]; return; fi
     shift
   done
   return 1
 }
 check_append "$@" || exit 8
 while [ "$1" != "--session-id" ]; do shift; done
 [ ! -e "$4/prior" ] || exit 9
 : > "$4/prior"
 if [ -f args ]; then
 [ "$input" = delta ] && [ "$2" = "$(/bin/cat args)" ] || exit 6
 else
 [ "$input" = seed ] || exit 7
 [ "$3" = --session-dir ] && [ -n "$2" ] || exit 10
 printf '%s' "$2" > args
 fi
 printf '%s\n' '{"type":"message_end","message":{"role":"user","content":"request"}}'
 printf '{"type":"message_end","message":{"role":"assistant","content":[`+
		`{"type":"text","text":"draft","textSignature":"{\\"phase\\":\\"commentary\\"}"},`+
		`{"type":"text","text":"%s","textSignature":"{\\"phase\\":\\"final_answer\\"}"}]}}\n' "$input"`)
	// Act on two successive turns of one epoch.
	epoch, err := New().OpenShadow(t.Context(), req)
	require.NoError(t, err)
	first, err := epoch.Generate(t.Context(), "seed")
	require.NoError(t, err)
	second, err := epoch.Generate(t.Context(), "delta")
	epoch.Close()
	// Assert the reply uses the current request and the private directory is gone.
	require.NoError(t, err)
	require.Contains(t, first, "seed")
	require.Equal(t, "delta", second)
	cwd, err := os.ReadFile(req.Backend.Env["CAPTURE"])
	require.NoError(t, err)
	require.NoDirExists(t, string(cwd))
}

// TestDraftWithoutAnswer rejects partial commentary and failed turns even on a successful CLI exit.
func TestDraftWithoutAnswer(t *testing.T) {
	t.Parallel()
	// Arrange a CLI emitting a single terminal event.
	dir := t.TempDir()
	req := draftTestRequest(dir)
	for _, message := range []string{
		`{"role":"assistant","content":[{"type":"text","text":"draft","textSignature":"{\"phase\":\"commentary\"}"}]}`,
		`{"role":"assistant","stopReason":"error","errorMessage":"provider failure","content":[` +
			`{"type":"text","text":"partial"}]}`,
	} {
		writeDraftCLI(t, dir, `printf '%s\n' '{"type":"message_end","message":`+message+`}'`)
		// Act
		got, err := New().GenerateText(t.Context(), req)
		// Assert
		require.Error(t, err)
		require.Empty(t, got)
	}
}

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
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[`+
		`{"type":"text","text":"  draft\nanswer  ","textSignature":"opaque"}]}}'`)

	// Act by drafting with explicit model and thinking preferences.
	got, err := New().GenerateText(t.Context(), req)

	// Assert output and argv reflect only the isolated one-shot invocation.
	require.NoError(t, err)
	require.Equal(t, "draft\nanswer", got)
	data, err := os.ReadFile(capture)
	require.NoError(t, err)
	workdir, args, ok := strings.Cut(string(data), "\n")
	require.True(t, ok)
	require.NotEqual(t, dir, workdir)
	require.Equal(t, []string{
		"--print", "--no-session", "--mode", "json", "--no-tools", "--no-mcp", "--no-extensions", "--no-skills",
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
