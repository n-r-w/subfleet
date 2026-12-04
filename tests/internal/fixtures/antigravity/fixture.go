//go:build integration

// Package antigravity provides the private terminal server and synthetic Antigravity CLI.
package antigravity

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"

	"github.com/stretchr/testify/require"
)

const (
	agySocketFile = "tmux-socket"
	agyNativeDir  = "native"
	agyRoleFile   = "role.md"
	agyUnrelated  = "unrelated"
)

// Fixture owns a private terminal server and its synthetic CLI.
type Fixture struct {
	dir string
	t   *testing.T
}

// New prepares Antigravity paths under the physical case directory.
func New(t *testing.T, dir string) *Fixture { return &Fixture{dir: dir, t: t} }

// PrepareRequest controls which private tmux commands can be faulted.
type PrepareRequest struct {
	TerminalFaults bool `json:"terminal_faults"`
}

// Prepare provisions one private tmux server and its synthetic CLI.
func (h *Fixture) Prepare(
	ctx context.Context,
	in PrepareRequest,
	yaml []byte,
	drain func(context.Context) error,
) (any, error) {
	bin, err := exec.LookPath("tmux")
	if errors.Is(err, exec.ErrNotFound) {
		h.t.Skip("private terminal fixture requires tmux on PATH")
	}
	if err != nil {
		return nil, err
	}
	if err := h.prepareAgySQLite(ctx); err != nil {
		return nil, err
	}
	socket := "subfleet-itest-" + strings.ToLower(rand.Text())
	h.t.Cleanup(func() {
		limit, cancel := context.WithTimeout(context.WithoutCancel(h.t.Context()), harness.Timeout)
		defer cancel()
		drainErr := drain(limit)
		_, cleanupErr := fixtureTmux(limit, bin, socket, "kill-server")
		require.NoError(h.t, errors.Join(drainErr, cleanupErr))
	})
	if _, err := fixtureTmux(
		ctx,
		bin,
		socket,
		"new-session",
		"-d",
		"-s",
		agyUnrelated,
		"--",
		"/bin/sleep",
		"90",
	); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(h.dir, agySocketFile), []byte(socket), 0o600); err != nil {
		return nil, err
	}
	config := strings.NewReplacer("${fixture_dir}", h.dir, "${fixture_socket}", socket).Replace(string(yaml))
	if in.TerminalFaults {
		if err := prepareAgyTmuxFault(h.dir, socket, bin); err != nil {
			return nil, err
		}
		config = strings.Replace(config, "env: {", fmt.Sprintf("env: {PATH: %q, ", h.dir+":"+os.Getenv("PATH")), 1)
	}
	if err := harness.WriteConfig(h.dir, config); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(h.dir, agyRoleFile), []byte("Original role evidence.\n"), 0o600); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	const wrapper = `#!/bin/sh
set -eu
[ "$AGY_FIXTURE_DIR" = %s ]
if [ "$#" = 1 ] && [ "$1" = --version ]; then
  printf 'agy version 1.5.22\n'
  exit
fi
[ "$SUBFLEET_CALLER" = worker ] && [ "$SUBFLEET_DEPTH" = 1 ] && [ -n "$SUBFLEET_SESSION_ID" ]
export GORACE=atexit_sleep_ms=0 AGY_FIXTURE_PEER=1
exec %s -test.run='^TestAntigravityFixturePeer$' -- "$@"
`
	return nil, os.WriteFile(filepath.Join(h.dir, "agy-fixture"),
		fmt.Appendf(nil, wrapper, quoteAgyArg(h.dir), quoteAgyArg(exe)), 0o700)
}

// quoteAgyArg quotes a literal argument for the test-owned POSIX wrapper.
func quoteAgyArg(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

// prepareAgyTmuxFault forwards only the private socket and can fail a single terminal phase.
func prepareAgyTmuxFault(dir, socket, bin string) error {
	const wrapper = `#!/bin/sh
set -eu
socket=%s
client=%s
fixture=%s
if [ "$1" != -L ] || [ "$2" != "$socket" ] || [ "$3" != -f ] || [ "$4" != /dev/null ]; then exit 90; fi
if [ "$5" = new-session ]; then printf 'new-session\n' >> "$fixture/tmux-spawn-attempts"; fi
if [ -f "$fixture/tmux-fault" ]; then
  mode=$(/bin/cat "$fixture/tmux-fault")
  case "$mode:$*" in
    load:*load-buffer*) printf 'Private load failure: retained cause!\n' >&2; exit 42 ;;
    paste:*paste-buffer*)
      "$client" -L "$socket" -f /dev/null list-buffers -F '#{buffer_name}' > "$fixture/tmux-paste-buffers"
      printf 'Private paste failure: retained cause!\n' >&2
      exit 42 ;;
    enter:*send-keys*Enter*) printf 'Private enter failure: retained cause!\n' >&2; exit 42 ;;
  esac
fi
exec "$client" "$@"
`
	return os.WriteFile(filepath.Join(dir, "tmux"), fmt.Appendf(nil, wrapper, quoteAgyArg(socket), quoteAgyArg(bin),
		quoteAgyArg(dir)), 0o700)
}

// fixtureTmux invokes only a socket reserved by the current fixture.
func fixtureTmux(ctx context.Context, bin, socket string, args ...string) (string, error) {
	if !strings.HasPrefix(socket, "subfleet-itest-") {
		return "", fmt.Errorf("invalid fixture socket %q", socket)
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, bin, append([]string{"-L", socket, "-f", "/dev/null"}, args...)...).
		CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("private tmux %q: %w: %s", args, err, output)
	}
	return string(output), nil
}

// Project creates a working directory owned by one simulated conversation.
func (h *Fixture) Project(_ context.Context, in struct {
	StartupExit bool `json:"startup_exit"`
	Symlink     bool `json:"symlink"`
},
) (any, error) {
	cwd, err := os.MkdirTemp(h.dir, "project-")
	if err != nil {
		return nil, err
	}
	if in.StartupExit {
		if err := os.WriteFile(filepath.Join(cwd, "startup-exit"), nil, 0o600); err != nil {
			return nil, err
		}
	}
	authored := cwd
	if in.Symlink {
		authored += "-link"
		if err := os.Symlink(cwd, authored); err != nil {
			return nil, err
		}
	}
	return map[string]string{"cwd": authored, "physical_cwd": cwd}, nil
}

// RetargetProject changes only the test-owned authored symlink after the original launch is saved.
func (h *Fixture) RetargetProject(_ context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	if filepath.Dir(in.CWD) != h.dir || !strings.HasSuffix(in.CWD, "-link") {
		return nil, fmt.Errorf("not a fixture project symlink: %q", in.CWD)
	}
	if _, err := os.Readlink(in.CWD); err != nil {
		return nil, err
	}
	dest, err := os.MkdirTemp(h.dir, "retarget-")
	if err != nil {
		return nil, err
	}
	temp := in.CWD + "-replacement"
	if err := os.Symlink(dest, temp); err != nil {
		return nil, err
	}
	return struct{}{}, os.Rename(temp, in.CWD)
}

// Workspaces reads the physical directories actually used by the private PTY peer.
func (*Fixture) Workspaces(_ context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(in.CWD, "launch-cwds"))
	return map[string]any{"paths": strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")}, err
}

// TerminalFault selects the fixture client's next failure phase.
func (h *Fixture) TerminalFault(_ context.Context, in struct {
	Phase string `json:"phase"`
},
) (any, error) {
	return nil, os.WriteFile(filepath.Join(h.dir, "tmux-fault"), []byte(in.Phase), 0o600)
}

// StartupExit signals only the controlled process that published its PID before readiness.
func (*Fixture) StartupExit(_ context.Context, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	data, err := os.ReadFile(filepath.Join(in.CWD, "startup-pid"))
	if err != nil {
		return nil, err
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil || pid <= 1 {
		return nil, fmt.Errorf("invalid fixture startup PID %q", data)
	}
	return nil, syscall.Kill(pid, syscall.SIGUSR1)
}

// agyTranscript returns the location of the fixture's native journal.
func agyTranscript(root, id string) string {
	return filepath.Join(root, agyNativeDir, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
}

// Evidence reads input actually delivered to the PTY and the launch's native identity.
func (*Fixture) Evidence(_ context.Context, in struct {
	CWD    string `json:"cwd"`
	Inputs int    `json:"inputs"`
},
) (any, error) {
	raw, err := os.ReadFile(filepath.Join(in.CWD, "inputs"))
	if err != nil && !(in.Inputs == 0 && errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	inputs := []string{}
	records := bufio.NewScanner(strings.NewReader(string(raw)))
	for records.Scan() {
		var input string
		if err := json.Unmarshal(records.Bytes(), &input); err != nil {
			return nil, err
		}
		inputs = append(inputs, input)
	}
	if err := records.Err(); err != nil {
		return nil, err
	}
	if len(inputs) < in.Inputs {
		return nil, fmt.Errorf("observed %d terminal inputs, want at least %d", len(inputs), in.Inputs)
	}
	id, err := os.ReadFile(filepath.Join(in.CWD, "conversation"))
	return map[string]any{"inputs": inputs, "id": string(id)}, err
}

// Native changes only the synthetic conversation's backend evidence.
func (h *Fixture) Native(ctx context.Context, in struct {
	ID     string `json:"id"`
	Action string `json:"action"`
},
) (any, error) {
	path := agyTranscript(h.dir, in.ID)
	switch in.Action {
	case "ack":
		return nil, appendAgyRecord(path, agyInputRecord)
	case "partial":
		return nil, appendAgyRecord(path, strings.TrimSuffix(agyInputRecord, "\n"))
	case "newline":
		return nil, appendAgyRecord(path, "\n")
	case "answer":
		return nil, appendAgyRecord(path, agyAnswer("controlled answer"))
	case "invalid-planner":
		return nil, appendAgyRecord(path, `{"type":"PLANNER_RESPONSE","source":"MODEL","content":{"not":"text"}}`+"\n")
	case "idle":
		return nil, updateAgySummary(ctx, h.dir, in.ID, agyIdle, 0)
	case "background-active":
		return nil, updateAgySummary(ctx, h.dir, in.ID, agyIdle, 1)
	case "running":
		return nil, updateAgySummary(ctx, h.dir, in.ID, agyRunning, 0)
	case "drop-summary":
		return nil, updateAgySummary(ctx, h.dir, in.ID, "", 0)
	case "wrong-resume":
		return nil, os.WriteFile(filepath.Join(h.dir, agyNativeDir, in.ID+agyWrongResume), nil, 0o600)
	case "shrink":
		return nil, os.Truncate(path, 0)
	case "remove":
		return nil, os.Remove(path)
	case "replace":
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		temp := path + ".replacement"
		if err := os.WriteFile(temp, data, 0o600); err != nil {
			return nil, err
		}
		return nil, os.Rename(temp, path)
	default:
		return nil, fmt.Errorf("unknown native action %q", in.Action)
	}
}

// Release verifies targeted cleanup without querying another server.
func (h *Fixture) Release(ctx context.Context, in struct {
	CWD              string `json:"cwd"`
	Sessions         int    `json:"sessions"`
	Gone             bool   `json:"gone"`
	ChildSignaled    bool   `json:"child_signaled"`
	RemoveDefinition bool   `json:"remove_definition"`
},
) (any, error) {
	socket, err := os.ReadFile(filepath.Join(h.dir, agySocketFile))
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return nil, err
	}
	out, err := fixtureTmux(ctx, bin, string(socket), "list-sessions", "-F", "#{session_name}")
	if err != nil {
		return nil, err
	}
	names := strings.Fields(out)
	if len(names) != in.Sessions || !strings.Contains("\n"+out, "\n"+agyUnrelated+"\n") {
		return nil, fmt.Errorf("private server sessions: %q, want %d including unrelated", names, in.Sessions)
	}
	if in.CWD != "" {
		pids, err := os.ReadFile(filepath.Join(in.CWD, "pids"))
		if err != nil {
			return nil, err
		}
		gone, err := harness.ProcessesGone(string(pids))
		if err != nil {
			return nil, err
		}
		if gone != in.Gone {
			return nil, fmt.Errorf("peer process release: %t, want %t", gone, in.Gone)
		}
	}
	if in.ChildSignaled {
		if _, err := os.Stat(filepath.Join(in.CWD, agyChildSignal)); err != nil {
			return nil, fmt.Errorf("pane child did not observe group termination: %w", err)
		}
	}
	if in.RemoveDefinition {
		paths, err := filepath.Glob(filepath.Join(h.dir, "definitions", "subfleet-*.md"))
		if err != nil {
			return nil, err
		}
		if len(paths) != 1 {
			return nil, fmt.Errorf("want one managed definition, got %v", paths)
		}
		if err := os.Remove(paths[0]); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(h.dir, agyRoleFile), []byte("Changed source file.\n"), 0o600)
	}
	return struct{}{}, nil
}
