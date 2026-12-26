//go:build integration

// Package antigravity provides the private terminal server and synthetic Antigravity CLI.
package antigravity

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/stretchr/testify/require"
)

// Fixture file and session names shared across the private Antigravity environment.
const (
	agySocketFile = "tmux-socket"
	agyNativeDir  = "native"
	agyRoleFile   = "role.md"
	agyUnrelated  = "unrelated"
)

// Fixture owns a private terminal server and its synthetic CLI.
type Fixture struct {
	// dir is the physical case directory containing native state and wrappers.
	dir string
	// t registers fixture cleanup and skips when prerequisites are missing.
	t *testing.T
	// original is the primary private tmux temporary directory.
	original string
	// relocated is the alternate private tmux directory for same-label isolation checks.
	relocated string
	// decoy is the socket path of the unrelated tmux server sharing the same label.
	decoy string
}

// New prepares Antigravity paths under the physical case directory.
func New(t *testing.T, dir string) *Fixture {
	return &Fixture{
		dir:       dir,
		t:         t,
		original:  "",
		relocated: "",
		decoy:     "",
	}
}

// PrepareRequest controls which private tmux commands can be faulted.
type PrepareRequest struct {
	// TerminalFaults installs a forwarding tmux wrapper that can inject faults and audit verbs.
	TerminalFaults bool `json:"terminal_faults"`
	// PrivateSocketDir starts a second decoy tmux server sharing the same socket label.
	PrivateSocketDir bool `json:"private_socket_dir"`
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
	label := "subfleet-itest-" + strings.ToLower(rand.Text())
	socket := label
	if in.PrivateSocketDir {
		socket, err = h.prepareSocketDirs(ctx, bin, label)
		if err != nil {
			return nil, err
		}
	}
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
	config := strings.NewReplacer("${fixture_dir}", h.dir, "${fixture_socket}", label).Replace(string(yaml))
	if in.TerminalFaults {
		endpoint, err := fixtureTmux(ctx, bin, socket, "display-message", "-p", "#{socket_path}")
		if err != nil {
			return nil, err
		}
		if faultErr := prepareAgyTmuxFault(h.dir, label, strings.TrimSpace(endpoint), bin); faultErr != nil {
			return nil, faultErr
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
printf '%%s' "$SUBFLEET_SESSION_ID" > session-id
export GORACE=atexit_sleep_ms=0 AGY_FIXTURE_PEER=1
exec %s -test.run='^TestAntigravityFixturePeer$' -- "$@"
`
	return nil, testfs.WriteExecutable(filepath.Join(h.dir, "agy-fixture"),
		fmt.Appendf(nil, wrapper, quoteAgyArg(h.dir), quoteAgyArg(exe)))
}

// quoteAgyArg quotes a literal argument for the test-owned POSIX wrapper.
func quoteAgyArg(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

// prepareAgyTmuxFault forwards only the private socket and can audit operations or fail a terminal phase.
func prepareAgyTmuxFault(dir, socket, endpoint, bin string) error {
	const wrapper = `#!/bin/sh
set -eu
socket=%s
endpoint=%s
client=%s
fixture=%s
case "$1:$2" in "-L:$socket"|"-S:$endpoint") ;; *) exit 90 ;; esac
if [ "$3" != -f ] || [ "$4" != /dev/null ]; then exit 90; fi
if [ "$5" = new-session ]; then printf 'new-session\n' >> "$fixture/tmux-spawn-attempts"; fi
if [ -f "$fixture/tmux-fault" ]; then
  mode=$(/bin/cat "$fixture/tmux-fault")
  case "$mode:$*" in
    audit:*) printf '%%s\n' "$5" >> "$fixture/tmux-recovery-commands" ;;
    audit-work:*)
      operation=$5
      if [ "$operation" = if-shell ] && [ "${6-}:${7-}" = -F:-t ]; then
        # guardPane passes the operative tmux command as one true-branch argument.
        operation=${10-}
        operation=${operation%%%% *}
      fi
      case "$operation" in
        new-session|load-buffer|paste-buffer|send-keys)
          printf '%%s\n' "$operation" >> "$fixture/tmux-recovery-commands" ;;
      esac ;;
    release-inspect:*display-message*) printf 'Private repeated release inspection refused!\n' >&2; exit 42 ;;
    close-watch:*pane_dead_status*)
      # Stop cancels the blocked watcher client before the close inspection runs.
      [ "$1" = -S ] || exit 91
      if [ ! -f "$fixture/close-watch-entered" ]; then
        : > "$fixture/close-watch-entered"
        exec /bin/cat "$fixture/close-watch-gate"
      fi
      printf 'Private attached close inspection refused!\n' >&2; exit 42 ;;
    close-retry:*) [ "$1" = -S ] || exit 91 ;;
    load:*load-buffer*) printf 'Private load failure: retained cause!\n' >&2; exit 42 ;;
    paste:*paste-buffer*)
      "$client" "$1" "$2" -f /dev/null list-buffers -F '#{buffer_name}' > "$fixture/tmux-paste-buffers"
      printf 'Private paste failure: retained cause!\n' >&2
      exit 42 ;;
    enter:*send-keys*Enter*) printf 'Private enter failure: retained cause!\n' >&2; exit 42 ;;
    inspect:*display-message*) printf 'Private pane inspection refused!\n' >&2; exit 42 ;;
    not-ready:*capture-pane*) printf 'Fixture terminal is waiting\n'; exit 0 ;;
    busy-screen:*capture-pane*) printf 'Model mentions ? for shortcuts in output.\n>\nesc to cancel\n'; exit 0 ;;
    quoted-startup-idle:*capture-pane*)
      printf 'The error message was Agent Not Found.\nSee Signing in... or esc to dismiss.\n>\n? for shortcuts\n'
      exit 0 ;;
    summary-after-verify:*pane_dead_status*)
      # The first inspection precedes checkpoint validation; the next precedes the interrupted sample.
      summary="$fixture/native/conversation_summaries.db"
      if [ ! -f "$fixture/summary-verification-started" ]; then
        : > "$fixture/summary-verification-started"
      elif [ ! -f "$summary.recovery-backup" ]; then
        /bin/mv "$summary" "$summary.recovery-backup"
        /bin/mkdir "$summary"
      fi ;;
    exit-evidence:*pane_dead_status*)
      if [ ! -f "$fixture/withheld-exit-evidence" ]; then
        evidence=$("$client" "$@")
        case "$evidence" in *'|1|'*)
          : > "$fixture/withheld-exit-evidence"
          printf '%%s|1||\n' "${evidence%%|1|*}"
          exit 0 ;;
        esac
      fi ;;
  esac
fi
exec "$client" "$@"
`
	return testfs.WriteExecutable(
		filepath.Join(dir, "tmux"),
		fmt.Appendf(nil, wrapper, quoteAgyArg(socket), quoteAgyArg(endpoint),
			quoteAgyArg(bin), quoteAgyArg(dir)),
	)
}

// fixtureTmux invokes only a socket reserved by the current fixture.
func fixtureTmux(ctx context.Context, bin, socket string, args ...string) (string, error) {
	if !strings.HasPrefix(filepath.Base(socket), "subfleet-itest-") {
		return "", fmt.Errorf("invalid fixture socket %q", socket)
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	flag := "-L"
	if filepath.IsAbs(socket) {
		flag = "-S"
	}
	output, err := exec.CommandContext(ctx, bin, append([]string{flag, socket, "-f", "/dev/null"}, args...)...).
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

// TerminalFault selects the fixture client's fault or audit phase.
func (h *Fixture) TerminalFault(_ context.Context, in struct {
	Phase string `json:"phase"`
},
) (any, error) {
	switch in.Phase {
	case "close-watch":
		if err := syscall.Mkfifo(filepath.Join(h.dir, "close-watch-gate"), 0o600); err != nil {
			return nil, err
		}
	case "await-close-watch":
		_, err := os.Stat(filepath.Join(h.dir, "close-watch-entered"))
		return struct{}{}, err
	}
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
	CWD            string `json:"cwd"`
	Inputs         int    `json:"inputs"`
	IncludeEnv     bool   `json:"include_env"`
	InspectSession bool   `json:"inspect_session"`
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
	result := map[string]any{"inputs": inputs, "id": string(id)}
	if in.InspectSession {
		global, readErr := os.ReadFile(filepath.Join(in.CWD, "session-id"))
		if readErr != nil {
			return nil, readErr
		}
		result["session_id"] = string(global)
	}
	if in.IncludeEnv {
		envData, envErr := os.ReadFile(filepath.Join(in.CWD, "auto-update-env"))
		if envErr != nil {
			return nil, envErr
		}
		result["auto_update_env"] = string(envData)
	}
	return result, err
}

// Native changes only the synthetic conversation's backend evidence.
func (h *Fixture) Native(ctx context.Context, in struct {
	ID     string `json:"id"`
	Action string `json:"action"`
},
) (any, error) {
	const token = "sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const oversizedToolResult = "oversized-tool-result"
	path := agyTranscript(h.dir, in.ID)
	switch in.Action {
	case "ack":
		return nil, appendAgyRecord(path, agyInputRecord)
	case "ack-step":
		const record = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT",` +
			`"content":"native UI normalized input"}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "retry-error":
		const record = `{"step_index":1,"type":"ERROR_MESSAGE","source":"SYSTEM","status":"DONE",` +
			`"error":"API error (attempt 1): transport error (Unavailable, HTTP 503): ` +
			`The service is currently unavailable."}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "terminal-db-error":
		return nil, writeAgyTerminalDBError(
			ctx, h.dir, in.ID, 1,
			"agent executor error: generating and executing: Service Unavailable",
		)
	case "partial-answer-step":
		const record = `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL",` +
			`"content":"Partial draft before error"}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "terminal-db-error-step2":
		return nil, writeAgyTerminalDBError(
			ctx, h.dir, in.ID, 2,
			"RESOURCE_EXHAUSTED: quota exceeded after partial text",
		)
	case "ack-step3":
		const record = `{"step_index":3,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"turn 2"}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "validation-db-error-step4":
		return nil, writeAgyRichDBError(
			ctx, h.dir, in.ID, 4,
			"VALIDATION_REQUIRED: please verify your account",
			"https://accounts.google.com/verify?e2e=1",
		)
	case "ack-step5":
		const record = `{"step_index":5,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"turn 3"}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "poisoned-error-step6":
		const record = `{"step_index":6,"type":"ERROR_MESSAGE","source":"SYSTEM","status":"DONE",` +
			`"error":"INVALID_THINKING_SIGNATURE: corrupted thought signature"}` + "\n"
		return nil, appendAgyRecord(path, record)
	case "bg-tool-scenario":
		records := "" +
			`{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL",` +
			`"tool_calls":[{"name":"run_command","args":{"CommandLine":"long-build"}}]}` + "\n" +
			fmt.Sprintf(
				`{"step_index":2,"type":"GENERIC","source":"MODEL","status":"RUNNING",`+
					`"content":"Tool is running as a background task with task id: %s/task-2"}`,
				in.ID,
			) + "\n" +
			`{"step_index":3,"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[` +
			`{"name":"read_file","args":{"Path":"exists.go"}},` +
			`{"name":"read_file","args":{"Path":"missing.go"}},` +
			`{"name":"run_command","args":{"CommandLine":"bg-tail"}}]}` + "\n" +
			`{"step_index":4,"type":"GENERIC","source":"MODEL","status":"DONE","content":"ok"}` + "\n" +
			`{"step_index":5,"type":"GENERIC","source":"MODEL","status":"ERROR","error":"file does not exist"}` + "\n" +
			fmt.Sprintf(
				`{"step_index":6,"type":"GENERIC","source":"MODEL","status":"RUNNING",`+
					`"content":"Tool is running as a background task with task id: %s/task-6"}`,
				in.ID,
			) + "\n" +
			fmt.Sprintf(
				`{"step_index":7,"type":"SYSTEM_MESSAGE","source":"SYSTEM","status":"DONE",`+
					`"content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-06T18:00:00Z sender=%s/task-2 `+
					`priority=MESSAGE_PRIORITY_HIGH content=Task id \"%s/task-2\" finished with result:\n`+
					`Command exited with code 0.\n</SYSTEM_MESSAGE>"}`,
				in.ID,
				in.ID,
			) + "\n" +
			`{"step_index":8,"type":"PLANNER_RESPONSE","source":"MODEL","content":"tools done"}` + "\n"
		return nil, appendAgyRecord(path, records)
	case "partial":
		return nil, appendAgyRecord(path, strings.TrimSuffix(agyInputRecord, "\n"))
	case "newline":
		return nil, appendAgyRecord(path, "\n")
	case "answer":
		return nil, appendAgyRecord(path, agyAnswer("controlled answer"))
	case oversizedToolResult:
		const prefix = `{"type":"GENERIC","source":"MODEL","status":"DONE","content":"`
		const suffix = `"}` + "\n"
		return nil, appendAgyRecord(path, prefix+strings.Repeat("x", 16<<20)+suffix)
	case "combined":
		const record = `{"type":"PLANNER_RESPONSE","source":"MODEL",` +
			`"thinking":"fixture reasoning","content":"fixture answer"}`
		return nil, appendAgyRecord(path, record+"\n")
	case "private-tool":
		const records = `{"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[` +
			`{"name":"mcp_subfleet_subagent_list","args":{"orchestrator_token":"%[1]s",` +
			`"nested":[{"keep":"case","orchestrator_token":"private","detail":"%[1]s"}]}}]}` + "\n" +
			`{"type":"GENERIC","source":"MODEL","status":"ERROR","error":"refused %[1]s",` +
			`"content":"AGY_RECOVERED_ERROR"}` + "\n" +
			`{"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[{"name":"read"}]}` + "\n" +
			`{"type":"GENERIC","source":"MODEL","status":"DONE",` +
			`"content":{"nested":{"orchestrator_token":"sfo_recovered"}}}` + "\n"
		return nil, appendAgyRecord(path, fmt.Sprintf(records, token))
	case "tool-calls":
		const calls = `{"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[` +
			`{"name":"run_command","args":{"CommandLine":"printf AGY_COMMAND","Cwd":"/fixture"}},` +
			`{"name":"read_file","args":{"Path":"docs/agy.md","StartLine":3}},` +
			`{"name":"mcp_fixture_lookup","args":{"ServerName":"fixture","ToolName":"lookup_record",` +
			`"Arguments":{"toolSummary":"lookup_record","exitCode":0,"exit_code":1,` +
			`"enabled":false,"id":47,"filters":["AGY_NESTED",null],` +
			`"orchestrator_token":"%s"}}},` +
			`{"name":"no_args"},{"name":"empty_args","args":{}}]}`
		return nil, appendAgyRecord(path, fmt.Sprintf(calls+"\n", token))
	case "tool-results":
		const done = `{"type":"GENERIC","source":"MODEL","status":"DONE"}` + "\n"
		const success = `{"type":"GENERIC","source":"MODEL","status":"DONE",` +
			`"content":{"content":[{"type":"text","text":"AGY_CONTENT"}],"isError":true}}` + "\n"
		const failed = `{"type":"GENERIC","source":"MODEL","status":"ERROR","content":"AGY_PARTIAL",` +
			`"error":{"message":"AGY_TOOL_ERROR %s"}}` + "\n"
		const noArgsFailure = `{"type":"GENERIC","source":"MODEL","status":"ERROR",` +
			`"error":"DETAIL_FREE_ERROR This first line is long enough to extend past the edge of the history pane ` +
			`and carry its own WRAPPED_TAIL\nDETAIL_FREE_SECOND_LINE"}` + "\n"
		return nil, appendAgyRecord(path, done+success+fmt.Sprintf(failed, token)+noArgsFailure+done)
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
	case "restore-summary-file":
		summary := filepath.Join(h.dir, agyNativeDir, "conversation_summaries.db")
		return nil, errors.Join(os.Remove(summary), os.Rename(summary+".recovery-backup", summary),
			os.Remove(filepath.Join(h.dir, "summary-verification-started")))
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

// writeAgyTerminalDBError writes one terminal step_type=17 row to the synthetic conversation SQLite database.
func writeAgyTerminalDBError(ctx context.Context, root, id string, idx int64, message string) (err error) {
	dir := filepath.Join(root, agyNativeDir, "conversations")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, id+".db")+"?_pragma=busy_timeout(1000)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB)`
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return err
	}
	var body []byte
	body = binary.AppendUvarint(body, 2<<3|2)
	body = binary.AppendUvarint(body, uint64(len(message)))
	body = append(body, message...)
	var errMsg []byte
	errMsg = binary.AppendUvarint(errMsg, 3<<3|2)
	errMsg = binary.AppendUvarint(errMsg, uint64(len(body)))
	errMsg = append(errMsg, body...)
	errMsg = binary.AppendUvarint(errMsg, 5<<3|0)
	errMsg = binary.AppendUvarint(errMsg, 1)
	var payload []byte
	payload = binary.AppendUvarint(payload, 24<<3|2)
	payload = binary.AppendUvarint(payload, uint64(len(errMsg)))
	payload = append(payload, errMsg...)
	_, err = db.ExecContext(
		ctx,
		`INSERT OR REPLACE INTO steps (idx, step_type, status, step_payload) VALUES (?, 17, 3, ?)`,
		idx, payload,
	)
	return err
}

// writeAgyRichDBError writes one terminal step_type=17 row with full_error and structured_error_parts URL.
func writeAgyRichDBError(ctx context.Context, root, id string, idx int64, fullErr, partURL string) (err error) {
	dir := filepath.Join(root, agyNativeDir, "conversations")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, id+".db")+"?_pragma=busy_timeout(1000)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB)`
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return err
	}
	var body []byte
	body = binary.AppendUvarint(body, 3<<3|2)
	body = binary.AppendUvarint(body, uint64(len(fullErr)))
	body = append(body, fullErr...)
	var part []byte
	part = binary.AppendUvarint(part, 4<<3|2)
	part = binary.AppendUvarint(part, uint64(len(partURL)))
	part = append(part, partURL...)
	body = binary.AppendUvarint(body, 8<<3|2)
	body = binary.AppendUvarint(body, uint64(len(part)))
	body = append(body, part...)

	var errMsg []byte
	errMsg = binary.AppendUvarint(errMsg, 3<<3|2)
	errMsg = binary.AppendUvarint(errMsg, uint64(len(body)))
	errMsg = append(errMsg, body...)
	errMsg = binary.AppendUvarint(errMsg, 5<<3|0)
	errMsg = binary.AppendUvarint(errMsg, 1)
	var payload []byte
	payload = binary.AppendUvarint(payload, 24<<3|2)
	payload = binary.AppendUvarint(payload, uint64(len(errMsg)))
	payload = append(payload, errMsg...)
	_, err = db.ExecContext(
		ctx,
		`INSERT OR REPLACE INTO steps (idx, step_type, status, step_payload) VALUES (?, 17, 3, ?)`,
		idx, payload,
	)
	return err
}
