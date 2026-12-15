//go:build integration

package main

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// TestSetupAndHookCLICommands verifies CLI dispatching for setup and fail-open hook commands.
func TestSetupAndHookCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange temporary directories for Antigravity config, empty Subfleet config, and hook state.
	cfgDir := filepath.Join(t.TempDir(), "gemini")
	stateDir := filepath.Join(t.TempDir(), "state")
	emptyCfg := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(emptyCfg, []byte(""), 0o600))

	// Act & Assert subfleet setup accepts flags both before and after positional client name, including short aliases.
	var stdout, stderr bytes.Buffer
	require.NoError(
		t,
		run(t.Context(), []string{"setup", "-n", "-c", cfgDir, "--config", emptyCfg, "antigravity"}, &stdout, &stderr),
	)
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(
			t.Context(),
			[]string{"setup", "antigravity", "--config", emptyCfg, "--config-dir", cfgDir},
			&stdout,
			&stderr,
		),
	)
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(
			t.Context(),
			[]string{"setup", "antigravity", "--uninstall", "--config", emptyCfg, "--config-dir", cfgDir},
			&stdout,
			&stderr,
		),
	)
	require.Contains(t, stdout.String(), "remove:")

	// Act & Assert subfleet hook fails open with "{}\n" and nil error when the daemon is unavailable,
	// including with flags interleaved between positional arguments and --managed-by-hooks.
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{
			"hook", "antigravity", "-u", "http://127.0.0.1:1",
			"session-start", "--state-dir", stateDir, "--managed-by-hooks",
		},
		strings.NewReader(`{"conversationId":"cli-test"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act & Assert subfleet mcp --help advertises --managed-by-hooks.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, run(t.Context(), []string{"mcp", "--help"}, &stdout, &stderr))
	require.Contains(t, stderr.String(), "--managed-by-hooks")

	// Act & Assert subfleet hook fails open with "{}\n" on an unknown flag after <client> <event>.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "antigravity", "session-start", "--unknown-hook-flag"},
		strings.NewReader(`{}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())
	require.Empty(t, stderr.String())

	// Act & Assert subfleet hook still prints help on stderr without writing "{}\n" to stdout.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "antigravity", "session-start", "--help"},
		strings.NewReader(`{}`),
		&stdout,
		&stderr,
	))
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "Usage: "+appName+" "+hookCommand)
}

// TestSetupAntigravityOrchestratorAgentCLI verifies --config, dry-run, conflict protection, and uninstall end-to-end.
func TestSetupAntigravityOrchestratorAgentCLI(t *testing.T) {
	t.Parallel()

	// Arrange Subfleet config with orchestrator instructions_file, tools, and an isolated Antigravity config dir.
	subfleetDir := t.TempDir()
	instrDir := filepath.Join(subfleetDir, "agents")
	require.NoError(t, os.MkdirAll(instrDir, 0o750))
	instrPath := filepath.Join(instrDir, "main.md")
	require.NoError(t, os.WriteFile(instrPath, []byte("Follow orchestrator rules.\n"), 0o600))

	cfgPath := filepath.Join(subfleetDir, "config.yaml")
	cfgYAML := `
orchestrator:
  agents: '*'
  instructions_file: agents/main.md
  clients:
    antigravity:
      description: Main Antigravity orchestrator.
      tools: [read_file, edit_file]
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))

	geminiDir := filepath.Join(t.TempDir(), "gemini")
	managedAgentPath := filepath.Join(geminiDir, "agents", "subfleet.md")

	// Act & Assert --dry-run reports planned agent file creation without creating it.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--dry-run", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+managedAgentPath+" (dry-run)")
	_, statErr := os.Stat(managedAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert install creates the managed orchestrator agent definition.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+managedAgentPath+"\n")
	agentBytes, err := os.ReadFile(managedAgentPath)
	require.NoError(t, err)
	require.Contains(t, string(agentBytes), "Follow orchestrator rules.")
	require.Contains(t, string(agentBytes), "description: Main Antigravity orchestrator.")
	require.Contains(t, string(agentBytes), "<!-- managed by subfleet setup; do not edit manually -->")

	// Arrange a foreign main.md and a config targeting agent_name: main.
	foreignPath := filepath.Join(geminiDir, "agents", "main.md")
	foreignContent := "---\nname: main\n---\nUser owned.\n"
	require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))
	conflictCfgPath := filepath.Join(subfleetDir, "conflict.yaml")
	require.NoError(t, os.WriteFile(conflictCfgPath, []byte(`
orchestrator:
  agent_name: main
  instructions: Conflicting instructions
`), 0o600))

	// Act & Assert install fails on foreign agent file and leaves it untouched.
	stdout.Reset()
	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", conflictCfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	)
	require.ErrorContains(t, err, foreignPath)
	gotForeign, readErr := os.ReadFile(foreignPath)
	require.NoError(t, readErr)
	require.Equal(t, foreignContent, string(gotForeign))

	// Act & Assert --uninstall succeeds even after instructions_file is deleted, removing managed subfleet.md
	// and preserving foreign main.md.
	require.NoError(t, os.Remove(instrPath))
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--uninstall", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "remove: "+managedAgentPath+"\n")
	_, statErr = os.Stat(managedAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	gotForeign, readErr = os.ReadFile(foreignPath)
	require.NoError(t, readErr)
	require.Equal(t, foreignContent, string(gotForeign))

	// Arrange invalid config with legacy top-level tools and unknown client.
	legacyCfgPath := filepath.Join(subfleetDir, "legacy.yaml")
	require.NoError(t, os.WriteFile(legacyCfgPath, []byte("orchestrator: {tools: [read_file]}\n"), 0o600))
	unknownClientCfgPath := filepath.Join(subfleetDir, "unknown-client.yaml")
	require.NoError(t, os.WriteFile(unknownClientCfgPath, []byte("orchestrator: {clients: {unknown: {}}}\n"), 0o600))

	// Act & Assert setup rejects legacy top-level tools and unknown orchestrator.clients entries.
	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", legacyCfgPath, "--config-dir", geminiDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "tools")

	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", unknownClientCfgPath, "--config-dir", geminiDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "unknown")
}

// TestHookCodexCLICommands verifies subfleet hook codex session-start, post-tool, restore, and daemon-down fail-open.
func TestHookCodexCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange loopback daemon HTTP server recording hook requests and a real StateStore directory.
	var (
		mu             sync.Mutex
		lastRestoreReq operator.HookRestoreRequest
	)
	tokStart := "sfo_cli_start"
	tokInit := "sfo_cli_init"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/hooks/session-start":
			var req operator.HookSessionStartRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			resp := operator.HookSessionStartResponse{
				OrchestratorToken: &tokStart,
				Subagents: &[]operator.HookSubagent{
					{Name: "extractor", Description: "Collects facts"},
				},
				Workflows: nil,
			}
			_ = json.MarshalWrite(w, resp)
		case "/api/v1/hooks/restore":
			var req operator.HookRestoreRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			lastRestoreReq = req
			mu.Unlock()
			resp := operator.HookRestoreResponse{
				OrchestratorToken: req.OrchestratorToken,
				Subagents: &[]operator.HookSubagent{
					{Name: "extractor", Description: "Collects facts"},
				},
				Workflows:   nil,
				WorkflowRun: nil,
				Sessions:    nil,
			}
			_ = json.MarshalWrite(w, resp)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	stateDir := filepath.Join(t.TempDir(), "state")

	// Act: invoke subfleet hook codex session-start for startup.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"codex-cli-1","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))

	// Assert Codex hookSpecificOutput envelope contains startup token and persisted state matches.
	var startReply struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &startReply))
	require.Equal(t, "SessionStart", startReply.HookSpecificOutput.HookEventName)
	require.Contains(
		t,
		startReply.HookSpecificOutput.AdditionalContext,
		"<orchestrator_token>"+tokStart+"</orchestrator_token>",
	)

	// Act: invoke subfleet hook codex post-tool with mcp__subfleet__init CallToolResult updating token.
	stdout.Reset()
	stderr.Reset()
	postToolJSON := `{"session_id":"codex-cli-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
		`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"` + tokInit + `\"}"}]}}`
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "post-tool", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(postToolJSON),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act: invoke subfleet hook codex session-start for compact and assert restore used the updated token.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"codex-cli-1","cwd":"/tmp/work","source":"compact"}`),
		&stdout,
		&stderr,
	))
	var restoreReply struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &restoreReply))
	require.Equal(t, "SessionStart", restoreReply.HookSpecificOutput.HookEventName)
	require.Contains(t, restoreReply.HookSpecificOutput.AdditionalContext, "<subfleet_restored")
	require.Contains(
		t,
		restoreReply.HookSpecificOutput.AdditionalContext,
		"<orchestrator_token>"+tokInit+"</orchestrator_token>",
	)

	mu.Lock()
	require.NotNil(t, lastRestoreReq.OrchestratorToken)
	require.Equal(t, tokInit, *lastRestoreReq.OrchestratorToken)
	mu.Unlock()

	// Act & Assert daemon-down fails open with "{}\n" and nil error.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "session-start", "-u", "http://127.0.0.1:1", "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"codex-cli-down","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())
}

// TestHookCodexCLIBoundSession verifies SUBFLEET_SESSION_ID binding is forwarded by subfleet hook codex.
func TestHookCodexCLIBoundSession(t *testing.T) {
	// Arrange loopback daemon HTTP server capturing session_id from SessionStart and SUBFLEET_SESSION_ID env var.
	const boundID = "sf-42"
	t.Setenv(env.SessionIDEnv, boundID)

	var (
		mu             sync.Mutex
		gotSessionID   string
		gotRestoreSess string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/hooks/session-start":
			var req operator.HookSessionStartRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			if req.SessionId != nil {
				gotSessionID = *req.SessionId
			}
			mu.Unlock()
			_ = json.MarshalWrite(w, operator.HookSessionStartResponse{
				OrchestratorToken: nil,
				Subagents:         nil,
				Workflows:         nil,
			})
		case "/api/v1/hooks/restore":
			var req operator.HookRestoreRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			if req.SessionId != nil {
				gotRestoreSess = *req.SessionId
			}
			mu.Unlock()
			_ = json.MarshalWrite(w, operator.HookRestoreResponse{
				OrchestratorToken: nil,
				Subagents:         nil,
				Workflows:         nil,
				WorkflowRun:       nil,
				Sessions:          nil,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	stateDir := filepath.Join(t.TempDir(), "state")

	// Act: run startup and compact as a delegated leaf subagent.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "session-start", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"codex-leaf","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "session-start", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"codex-leaf","cwd":"/tmp/work","source":"compact"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Assert daemon received the bound session ID on both SessionStart and Restore.
	mu.Lock()
	require.Equal(t, boundID, gotSessionID)
	require.Equal(t, boundID, gotRestoreSess)
	mu.Unlock()
}
