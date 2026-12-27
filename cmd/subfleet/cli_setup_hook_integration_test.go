//go:build integration

package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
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

	// Act & Assert subfleet hook fails open with "{}\n" and empty stderr on malformed or non-loopback --url.
	for _, badURL := range []string{"http://example.com:7337", "://bad-url"} {
		stdout.Reset()
		stderr.Reset()
		require.NoError(t, runWithStdin(
			t.Context(),
			[]string{"hook", "antigravity", "session-start", "--url", badURL, "--state-dir", stateDir},
			strings.NewReader(`{"conversationId":"cli-bad-url"}`),
			&stdout,
			&stderr,
		))
		require.Equal(t, hook.EmptyHookReply, stdout.String())
		require.Empty(t, stderr.String())
	}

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

// TestResolveSetupAgent checks settings presence and instruction reads between loading and dispatch.
func TestResolveSetupAgent(t *testing.T) {
	t.Parallel()

	// Arrange a validated but empty instruction file and an explicitly empty client value.
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.md")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	cfgPath := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator:\n  instructions_file: agent.md\n"), 0o600))
	loaded, err := config.LoadSetup(cfgPath, nil, false)
	require.NoError(t, err)
	cfg := loaded.Agent.MustGet()
	cfg.Clients = map[string][]byte{"codex": {}}

	// Act: resolve the selected settings on install.
	agent, err := resolveSetupAgent(cfg, "codex", false)

	// Assert an empty body and a present empty value retain their respective presence flags.
	require.NoError(t, err)
	require.True(t, agent.HasInstructions)
	require.Empty(t, agent.Body)
	require.Empty(t, agent.ClientSettings.MustGet())

	// Act: lose the file after validation, then uninstall for another client.
	require.NoError(t, os.Remove(path))
	agent, err = resolveSetupAgent(cfg, "claude", true)

	// Assert uninstall skips the read and does not inherit another client's settings.
	require.NoError(t, err)
	require.True(t, agent.HasInstructions)
	require.Empty(t, agent.Body)
	require.True(t, agent.ClientSettings.IsNone())

	// Act & Assert installation preserves the read error and its distinct context.
	_, err = resolveSetupAgent(cfg, "codex", false)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "resolve orchestrator instructions")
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
		[]string{"setup", " AnTiGrAvItY ", "--config", cfgPath, "--config-dir", geminiDir},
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

	// Arrange a missing instructions file and an unsupported client.
	require.NoError(t, os.Remove(instrPath))

	// Act & Assert dry-run config validation fails before client dispatch.
	err = run(t.Context(), []string{"setup", " Unknown ", "-n", "--config", cfgPath}, &stdout, &stderr)
	require.ErrorContains(t, err, "load setup configuration")
	require.ErrorContains(t, err, instrPath)

	// Act & Assert uninstall skips the missing file, removes managed subfleet.md and preserves foreign main.md.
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

// newHookCLITestServer starts a loopback hook server returning tokStart on session-start and recording restore calls.
func newHookCLITestServer(t *testing.T, tokStart string) (*httptest.Server, func() operator.HookRestoreRequest) {
	t.Helper()
	var (
		mu             sync.Mutex
		lastRestoreReq operator.HookRestoreRequest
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
			resp := operator.HookSessionStartResponse{
				OrchestratorInstructions: nil,
				OrchestratorToken:        &tokStart,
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
				OrchestratorInstructions: nil,
				OrchestratorToken:        req.OrchestratorToken,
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
	return srv, func() operator.HookRestoreRequest {
		mu.Lock()
		defer mu.Unlock()
		return lastRestoreReq
	}
}

// assertHookCLIBoundSession verifies SUBFLEET_SESSION_ID forwarding for a client hook's startup and compact events.
func assertHookCLIBoundSession(t *testing.T, client, sessionID, boundID string) {
	t.Helper()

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
				OrchestratorInstructions: nil,
				OrchestratorToken:        nil,
				Subagents:                nil,
				Workflows:                nil,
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
				OrchestratorInstructions: nil,
				OrchestratorToken:        nil,
				Subagents:                nil,
				Workflows:                nil,
				WorkflowRun:              nil,
				Sessions:                 nil,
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
		[]string{"hook", client, "session-start", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"`+sessionID+`","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", client, "session-start", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"`+sessionID+`","cwd":"/tmp/work","source":"compact"}`),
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

// TestHookCodexCLICommands verifies subfleet hook codex session-start, post-tool, restore, and daemon-down fail-open.
func TestHookCodexCLICommands(t *testing.T) {
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

	// Arrange loopback daemon HTTP server recording hook requests and a real StateStore directory.
	const (
		tokStart = "sfo_cli_start"
		tokInit  = "sfo_cli_init"
	)
	srv, lastRestore := newHookCLITestServer(t, tokStart)

	stateDir := filepath.Join(t.TempDir(), "state")

	t.Run("managed hook does not initialize or restore", func(t *testing.T) {
		t.Setenv(env.ManagedProofEnv, "launch-proof")
		for _, source := range []string{"startup", "compact"} {
			// Act through the installed hook even when discovery would normally be hidden.
			var out bytes.Buffer
			require.NoError(t, runWithStdin(
				t.Context(),
				[]string{
					"hook",
					"codex",
					"session-start",
					"-u",
					srv.URL,
					"--state-dir",
					stateDir,
					"--managed-by-hooks",
				},
				strings.NewReader(`{"session_id":"managed","cwd":"/tmp/work","source":"`+source+`"}`),
				&out,
				new(bytes.Buffer),
			))
			// Assert no credentials are injected or remembered.
			require.Equal(t, hook.EmptyHookReply, out.String())
			require.NoDirExists(t, stateDir)
		}
	})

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

	restoreReq := lastRestore()
	require.NotNil(t, restoreReq.OrchestratorToken)
	require.Equal(t, tokInit, *restoreReq.OrchestratorToken)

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

// isolateHookCaller prevents the test runner's managed or delegated identity from reaching CLI hooks.
func isolateHookCaller(t *testing.T) {
	t.Helper()
	for _, key := range []string{env.ManagedProofEnv, env.SessionIDEnv} {
		// Setenv registers restoration; even an empty proof still selects managed mode.
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}
}

// TestHookCodexCLIBoundSession verifies SUBFLEET_SESSION_ID binding and PreToolUse policy in subfleet hook codex.
func TestHookCodexCLIBoundSession(t *testing.T) {
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

	// Act & Assert pre-tool allows async user-messaging tools when SUBFLEET_SESSION_ID is unset.
	for _, toolName := range []string{"send_message_to_user_async", "request_user_input_async"} {
		var stdout, stderr bytes.Buffer
		require.NoError(t, runWithStdin(
			t.Context(),
			[]string{"hook", "codex", "pre-tool", "-u", "http://127.0.0.1:1"},
			strings.NewReader(fmt.Sprintf(`{"session_id":"codex-top","tool_name":%q,"tool_input":{}}`, toolName)),
			&stdout,
			&stderr,
		))
		require.Equal(t, hook.EmptyHookReply, stdout.String())
	}

	// Arrange, Act & Assert delegated session binding for Codex hooks.
	const boundID = "sf-42"
	t.Setenv(env.SessionIDEnv, boundID)
	assertHookCLIBoundSession(t, "codex", "codex-leaf", boundID)

	// Act & Assert pre-tool denies async user-messaging tools when SUBFLEET_SESSION_ID is set.
	for _, toolName := range []string{"send_message_to_user_async", "request_user_input_async"} {
		var stdout, stderr bytes.Buffer
		require.NoError(t, runWithStdin(
			t.Context(),
			[]string{"hook", "codex", "pre-tool"},
			strings.NewReader(fmt.Sprintf(`{"session_id":"codex-leaf","tool_name":%q,"tool_input":{}}`, toolName)),
			&stdout,
			&stderr,
		))
		var denyReply struct {
			HookSpecificOutput struct {
				HookEventName            string `json:"hookEventName"`
				PermissionDecision       string `json:"permissionDecision"`
				PermissionDecisionReason string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &denyReply))
		require.Equal(t, "PreToolUse", denyReply.HookSpecificOutput.HookEventName)
		require.Equal(t, "deny", denyReply.HookSpecificOutput.PermissionDecision)
		require.NotEmpty(t, denyReply.HookSpecificOutput.PermissionDecisionReason)
	}

	// Act & Assert pre-tool fails open on malformed stdin even when SUBFLEET_SESSION_ID is set.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "codex", "pre-tool"},
		strings.NewReader(`{bad-json`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())
}

// TestHookClaudeCLICommands verifies subfleet hook claude session-start, post-tool, agent_id filtering,
// restore, daemon-down fail-open, and parse-time fail-open.
//
//nolint:paralleltest // isolateHookCaller changes process-wide environment bindings.
func TestHookClaudeCLICommands(t *testing.T) {
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

	// Arrange loopback daemon HTTP server recording hook requests and a real StateStore directory.
	const (
		tokStart = "sfo_claude_cli_start"
		tokInit  = "sfo_claude_cli_init"
	)
	srv, lastRestore := newHookCLITestServer(t, tokStart)

	stateDir := filepath.Join(t.TempDir(), "state")

	// Act: invoke subfleet hook claude session-start for startup.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"claude-cli-1","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))

	// Assert Claude hookSpecificOutput envelope contains startup token.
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

	// Act: invoke subfleet hook claude post-tool with mcp__subfleet__init updating token.
	stdout.Reset()
	stderr.Reset()
	postToolJSON := `{"session_id":"claude-cli-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
		`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"` + tokInit + `\"}"}]}}`
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "post-tool", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(postToolJSON),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act: invoke subfleet hook claude post-tool with non-empty agent_id (built-in subagent must not clobber token).
	stdout.Reset()
	stderr.Reset()
	subagentPostToolJSON := `{"session_id":"claude-cli-1","agent_id":"builtin-sub-1","tool_name":"mcp__subfleet__init",` +
		`"tool_input":{"orchestrator_token":"sfo_subagent_clobber"},` +
		`"tool_response":{"orchestrator_token":"sfo_subagent_clobber"}}`
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "post-tool", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(subagentPostToolJSON),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act: invoke subfleet hook claude session-start for compact and assert restore used tokInit (not subagent token).
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"claude-cli-1","cwd":"/tmp/work","source":"compact"}`),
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

	restoreReq := lastRestore()
	require.NotNil(t, restoreReq.OrchestratorToken)
	require.Equal(t, tokInit, *restoreReq.OrchestratorToken)

	// Act & Assert daemon-down fails open with "{}\n" and nil error.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "session-start", "-u", "http://127.0.0.1:1", "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"claude-cli-down","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act & Assert unknown flag after hook claude session-start fails open at parse time with "{}\n" and nil error.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "claude", "session-start", "--unknown-future-flag"},
		strings.NewReader(`{"session_id":"claude-cli-flag","cwd":"/tmp/work","source":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())
}

// TestHookClaudeCLIBoundSession verifies SUBFLEET_SESSION_ID binding is forwarded by subfleet hook claude.
func TestHookClaudeCLIBoundSession(t *testing.T) {
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

	// Arrange, Act & Assert delegated session binding for Claude hooks.
	const boundID = "sf-77"
	t.Setenv(env.SessionIDEnv, boundID)
	assertHookCLIBoundSession(t, "claude", "claude-leaf", boundID)
}

const envWantFakeCodexCLI = "GO_WANT_FAKE_CODEX_CLI"

// TestHelperFakeCodexCLI provides a fast in-binary fake codex app-server for CLI integration tests.
func TestHelperFakeCodexCLI(t *testing.T) {
	t.Parallel()
	if os.Getenv(envWantFakeCodexCLI) != "1" {
		return
	}
	os.Exit(runFakeCodexCLIAppServer())
}

// fakeCodexPath prepends the fixture directory to the subprocess search path.
func fakeCodexPath(t *testing.T) string {
	t.Helper()
	// Arrange a PATH shim pointing `codex` at this test binary's fake app-server helper.
	exe, err := os.Executable()
	require.NoError(t, err)
	binDir := t.TempDir()
	shimPath := filepath.Join(binDir, "codex")
	const shimFormat = "#!/bin/sh\n" + raceChildShell +
		"export %s=1\nexec %q -test.run=^TestHelperFakeCodexCLI$ -- \"$@\"\n"
	shimScript := fmt.Sprintf(shimFormat, envWantFakeCodexCLI, exe)
	require.NoError(t, testfs.WriteExecutable(shimPath, []byte(shimScript)))
	return binDir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// TestSetupDaemonSettings checks upgrades, repeat installation and removal with an ephemeral port.
func TestSetupDaemonSettings(t *testing.T) {
	t.Setenv("PATH", fakeCodexPath(t))
	for _, tc := range []struct {
		client, mcp, hooks string
		events             int
	}{
		{"antigravity", "mcp_config.json", "hooks.json", 3},
		{"claude", ".claude.json", "settings.json", 2},
		{"codex", "config.toml", "hooks.json", 3},
		{"pi", "mcp.json", "extensions/subfleet.ts", 1},
	} {
		t.Logf("Checking %s installation", tc.client)
		// Arrange an existing default installation.
		dir := t.TempDir()
		cfg := filepath.Join(dir, "daemon.yaml")
		invoke := func(extra ...string) error {
			var out bytes.Buffer
			return run(
				t.Context(),
				append([]string{"setup", tc.client, "--config", cfg, "--config-dir", dir}, extra...),
				&out,
				&out,
			)
		}
		read := func(file string) string {
			data, err := os.ReadFile(filepath.Join(dir, file))
			require.NoError(t, err)
			return string(data)
		}
		require.NoError(t, os.WriteFile(cfg, []byte("{}"), 0o600))
		require.NoError(t, invoke())
		require.NotContains(t, read(tc.mcp), "--url")
		require.NotContains(t, read(tc.hooks), "--state-dir")
		// Act with a non-default URL and a path requiring shell quoting.
		require.NoError(t, os.WriteFile(cfg, []byte("server: {port: 8345, state_dir: local state}"), 0o600))
		require.NoError(t, invoke())
		// Assert MCP receives only the URL and every hook receives both overrides.
		mcp, hooks := read(tc.mcp), read(tc.hooks)
		const url = "http://127.0.0.1:8345"
		require.Contains(t, mcp, url)
		require.NotContains(t, mcp, "--state-dir")
		require.Equal(t, tc.events, strings.Count(hooks, url))
		state := filepath.Join(dir, "local state")
		if tc.client != "pi" {
			state = "'" + state + "'"
		}
		require.Equal(t, tc.events, strings.Count(hooks, state))
		// Act and assert reinstallation is byte-stable.
		require.NoError(t, invoke())
		require.Equal(t, mcp, read(tc.mcp))
		require.Equal(t, hooks, read(tc.hooks))
		// Act and assert a dynamic port blocks installation but not removal.
		require.NoError(t, os.WriteFile(cfg, []byte("server: {port: 0}"), 0o600))
		require.ErrorContains(t, invoke(), "server.port")
		require.NoError(t, invoke("--uninstall"))
		require.NotContains(t, read(tc.mcp), url)
		if tc.client == "pi" {
			require.NoFileExists(t, filepath.Join(dir, tc.hooks))
		} else {
			require.NotContains(t, read(tc.hooks), url)
		}
	}
}

// TestSetupCodexCLICommands verifies subfleet setup codex end-to-end via PATH-injected fake codex binary.
func TestSetupCodexCLICommands(t *testing.T) {
	// Arrange the isolated Codex app-server.
	t.Setenv("PATH", fakeCodexPath(t))
	subfleetDir := t.TempDir()
	instrPath := filepath.Join(subfleetDir, "codex-orch.md")
	require.NoError(t, os.WriteFile(instrPath, []byte("Coordinate via Subfleet.\n"), 0o600))

	cfgPath := filepath.Join(subfleetDir, "config.yaml")
	cfgYAML := `
orchestrator:
  agent_name: team_orch
  instructions_file: codex-orch.md
  clients:
    antigravity:
      description: Antigravity orchestrator.
    codex:
      sandbox_mode: workspace-write
      approval_policy: on-request
      web_search: cached
      shell_tool: false
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))

	codexDir := filepath.Join(t.TempDir(), "codex-home")
	configTOMLPath := filepath.Join(codexDir, "config.toml")
	hooksJSONPath := filepath.Join(codexDir, "hooks.json")
	profileTOMLPath := filepath.Join(codexDir, "team_orch.config.toml")

	// Act & Assert --dry-run previews creation without creating codexDir or any files.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "codex", "--dry-run", "--config", cfgPath, "--config-dir", codexDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+configTOMLPath+" (dry-run)")
	require.Contains(t, stdout.String(), "create: "+hooksJSONPath+" (dry-run)")
	require.Contains(t, stdout.String(), "create: "+profileTOMLPath+" (dry-run)")
	_, statErr := os.Stat(codexDir)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert real install creates config.toml, hooks.json, and team_orch.config.toml.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "codex", "--config", cfgPath, "--config-dir", codexDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+configTOMLPath+"\n")
	require.Contains(t, stdout.String(), "create: "+hooksJSONPath+"\n")
	require.Contains(t, stdout.String(), "create: "+profileTOMLPath+"\n")

	profileBytes, err := os.ReadFile(profileTOMLPath)
	require.NoError(t, err)
	var parsedProfile map[string]any
	require.NoError(t, toml.Unmarshal(profileBytes, &parsedProfile))
	require.Equal(t, "workspace-write", parsedProfile["sandbox_mode"])
	require.Equal(t, "on-request", parsedProfile["approval_policy"])
	require.Equal(t, "cached", parsedProfile["web_search"])
	require.NotContains(t, parsedProfile, "developer_instructions")
	require.Equal(t, false, parsedProfile["agents"].(map[string]any)["enabled"])
	require.Equal(t, false, parsedProfile["features"].(map[string]any)["shell_tool"])

	hooksBytes, err := os.ReadFile(hooksJSONPath)
	require.NoError(t, err)
	require.Contains(t, string(hooksBytes), `"PreToolUse"`)
	require.Contains(t, string(hooksBytes), `"^(send_message_to_user_async|request_user_input_async)$"`)
	require.Contains(t, string(hooksBytes), `hook codex pre-tool`)

	// Act & Assert idempotent re-run reports unchanged for all files.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "codex", "--config", cfgPath, "--config-dir", codexDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "unchanged: "+configTOMLPath+"\n")
	require.Contains(t, stdout.String(), "unchanged: "+hooksJSONPath+"\n")
	require.Contains(t, stdout.String(), "unchanged: "+profileTOMLPath+"\n")

	// Act & Assert --uninstall cleans up MCP server, hooks, trust entries, and managed profile.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "codex", "--uninstall", "--config", cfgPath, "--config-dir", codexDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "update: "+configTOMLPath+"\n")
	require.Contains(t, stdout.String(), "update: "+hooksJSONPath+"\n")
	require.Contains(t, stdout.String(), "remove: "+profileTOMLPath+"\n")
	_, statErr = os.Stat(profileTOMLPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Arrange invalid orchestrator.clients.codex configuration files.
	badEnumCfg := filepath.Join(subfleetDir, "bad-enum.yaml")
	require.NoError(
		t,
		os.WriteFile(badEnumCfg, []byte("orchestrator: {clients: {codex: {sandbox_mode: invalid}}}\n"), 0o600),
	)
	badKeyCfg := filepath.Join(subfleetDir, "bad-key.yaml")
	require.NoError(
		t,
		os.WriteFile(badKeyCfg, []byte("orchestrator: {clients: {codex: {unknown_opt: true}}}\n"), 0o600),
	)

	// Act & Assert setup codex rejects invalid orchestrator.clients.codex settings.
	err = run(
		t.Context(),
		[]string{"setup", "codex", "--config", badEnumCfg, "--config-dir", codexDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "sandbox_mode")

	err = run(
		t.Context(),
		[]string{"setup", "codex", "--config", badKeyCfg, "--config-dir", codexDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "unknown_opt")
}

func runFakeCodexCLIAppServer() int {
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		return 2
	}
	if _, err := os.Stat(codexHome); err != nil {
		return 2
	}
	canonHome := codexHome
	if resolved, err := filepath.EvalSymlinks(codexHome); err == nil {
		canonHome = resolved
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var req struct {
				ID     jsontext.Value `json:"id"`
				Method string         `json:"method"`
				Params jsontext.Value `json:"params"`
			}
			if err := json.Unmarshal(trimmed, &req); err != nil {
				return 2
			}
			handleFakeCLIRPC(codexHome, canonHome, req.ID, req.Method, req.Params)
		}
		if readErr != nil {
			return 0
		}
	}
}

func handleFakeCLIRPC(codexHome, canonHome string, id jsontext.Value, method string, rawParams jsontext.Value) {
	writeReply := func(payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = os.Stdout.Write(append(raw, '\n'))
	}
	switch method {
	case "initialize":
		writeReply(map[string]any{"id": id, "result": map[string]any{"userAgent": "fake-codex/0.177.4"}})
	case "initialized":
	case "hooks/list":
		writeReply(map[string]any{
			"id": id,
			"result": map[string]any{
				"data": []map[string]any{{"cwd": canonHome, "hooks": fakeCLIHooksList(codexHome, canonHome)}},
			},
		})
	case "config/batchWrite":
		if err := fakeCLIApplyBatchWrite(codexHome, rawParams); err != nil {
			writeReply(map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
			return
		}
		writeReply(map[string]any{"id": id, "result": map[string]any{"status": "ok"}})
	}
}

func fakeCLIHooksList(codexHome, canonHome string) []map[string]any {
	rawHooks, err := os.ReadFile(filepath.Join(codexHome, "hooks.json"))
	if err != nil {
		return nil
	}
	var hooksDoc struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err = json.Unmarshal(rawHooks, &hooksDoc); err != nil {
		return nil
	}
	cfgDoc := make(map[string]any)
	if rawCfg, cfgErr := os.ReadFile(filepath.Join(codexHome, "config.toml")); cfgErr == nil {
		_ = toml.Unmarshal(rawCfg, &cfgDoc)
	}
	var stateTbl map[string]any
	if hooksTbl, ok := cfgDoc["hooks"].(map[string]any); ok {
		stateTbl, _ = hooksTbl["state"].(map[string]any)
	}
	canonHooksPath := filepath.Join(canonHome, "hooks.json")
	var out []map[string]any
	for _, ev := range []struct{ jsonKey, evName, snake string }{
		{"SessionStart", "sessionStart", "session_start"},
		{"PostToolUse", "postToolUse", "post_tool_use"},
		{"PreToolUse", "preToolUse", "pre_tool_use"},
	} {
		for gIdx, g := range hooksDoc.Hooks[ev.jsonKey] {
			for hIdx, h := range g.Hooks {
				key := fmt.Sprintf("%s:%s:%d:%d", canonHooksPath, ev.snake, gIdx, hIdx)
				sum := sha256.Sum256([]byte(ev.snake + "|" + g.Matcher + "|" + h.Command))
				hash := "sha256:" + hex.EncodeToString(sum[:])
				trustStatus := "untrusted"
				enabled := true
				if st, ok := stateTbl[key].(map[string]any); ok {
					if e, hasE := st["enabled"].(bool); hasE {
						enabled = e
					}
					if th, _ := st["trusted_hash"].(string); th == hash {
						trustStatus = "trusted"
					}
				}
				out = append(out, map[string]any{
					"key": key, "eventName": ev.evName, "handlerType": h.Type,
					"command": h.Command, "sourcePath": canonHooksPath, "source": "user",
					"enabled": enabled, "currentHash": hash, "trustStatus": trustStatus,
				})
			}
		}
	}
	return out
}

func fakeCLIApplyBatchWrite(codexHome string, rawParams jsontext.Value) error {
	var params struct {
		Edits []struct {
			KeyPath string         `json:"keyPath"`
			Value   jsontext.Value `json:"value"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return err
	}
	cfgPath := filepath.Join(codexHome, "config.toml")
	doc := make(map[string]any)
	if raw, err := os.ReadFile(cfgPath); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err = toml.Unmarshal(raw, &doc); err != nil {
			return err
		}
	}
	for _, edit := range params.Edits {
		if err := applyFakeCLIEdit(doc, edit.KeyPath, edit.Value); err != nil {
			return err
		}
	}
	encoded, err := toml.Marshal(doc)
	if err != nil {
		return err
	}
	return os.WriteFile(cfgPath, encoded, 0o600)
}

func applyFakeCLIEdit(doc map[string]any, keyPath string, rawValue jsontext.Value) error {
	trimmed := bytes.TrimSpace(rawValue)
	isNull := len(trimmed) == 0 || string(trimmed) == "null"
	if keyPath == "mcp_servers.subfleet" {
		return applyFakeCLIMCPEdit(doc, isNull, rawValue)
	}
	if quoted, ok := strings.CutPrefix(keyPath, "hooks.state."); ok {
		return applyFakeCLIHooksStateEdit(doc, quoted, isNull, rawValue)
	}
	return nil
}

func applyFakeCLIMCPEdit(doc map[string]any, isNull bool, rawValue jsontext.Value) error {
	if isNull {
		if servers, ok := doc["mcp_servers"].(map[string]any); ok {
			delete(servers, "subfleet")
		}
		return nil
	}
	var val map[string]any
	if err := json.Unmarshal(rawValue, &val); err != nil {
		return err
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	if servers == nil {
		servers = make(map[string]any)
		doc["mcp_servers"] = servers
	}
	servers["subfleet"] = val
	return nil
}

func applyFakeCLIHooksStateEdit(doc map[string]any, quoted string, isNull bool, rawValue jsontext.Value) error {
	key, err := strconv.Unquote(quoted)
	if err != nil {
		return err
	}
	if isNull {
		hooksTbl, ok1 := doc["hooks"].(map[string]any)
		if !ok1 {
			return nil
		}
		if stateTbl, ok2 := hooksTbl["state"].(map[string]any); ok2 {
			delete(stateTbl, key)
		}
		return nil
	}
	var val map[string]any
	if unmarshalErr := json.Unmarshal(rawValue, &val); unmarshalErr != nil {
		return unmarshalErr
	}
	hooksTbl, _ := doc["hooks"].(map[string]any)
	if hooksTbl == nil {
		hooksTbl = make(map[string]any)
		doc["hooks"] = hooksTbl
	}
	stateTbl, _ := hooksTbl["state"].(map[string]any)
	if stateTbl == nil {
		stateTbl = make(map[string]any)
		hooksTbl["state"] = stateTbl
	}
	stateTbl[key] = val
	return nil
}

// TestSetupClaudeCLICommands verifies `subfleet setup claude` end-to-end through the CLI:
// dry-run, clean install with full orchestrator.clients.claude settings, idempotency,
// foreign agent & invalid agent_name rejection, and uninstall.
func TestSetupClaudeCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange Subfleet config with full orchestrator.clients.claude settings and an isolated Claude config dir.
	subfleetDir := t.TempDir()
	instrDir := filepath.Join(subfleetDir, "agents")
	require.NoError(t, os.MkdirAll(instrDir, 0o750))
	instrPath := filepath.Join(instrDir, "lead.md")
	require.NoError(t, os.WriteFile(instrPath, []byte("File-based Claude rules.\n"), 0o600))

	cfgPath := filepath.Join(subfleetDir, "config.yaml")
	cfgYAML := `
orchestrator:
  agents: '*'
  agent_name: lead
  instructions: Inline Claude rules.
  instructions_file: agents/lead.md
  clients:
    claude:
      description: Main Claude orchestrator.
      tools: [Read, Edit]
      disallowed_tools: [Bash]
      model: opus
      effort: high
      permission_mode: acceptEdits
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))

	claudeDir := filepath.Join(t.TempDir(), "claude-cfg")
	mcpPath := filepath.Join(claudeDir, ".claude.json")
	settingsPath := filepath.Join(claudeDir, "settings.json")
	agentPath := filepath.Join(claudeDir, "agents", "lead.md")

	// Act & Assert --dry-run reports planned creations without creating any files.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--dry-run", "--config", cfgPath, "--config-dir", claudeDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+mcpPath+" (dry-run)\n")
	require.Contains(t, stdout.String(), "create: "+settingsPath+" (dry-run)\n")
	require.Contains(t, stdout.String(), "create: "+agentPath+" (dry-run)\n")
	_, statErr := os.Stat(mcpPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(settingsPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(agentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert real install creates .claude.json, settings.json, and agents/lead.md.
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", cfgPath, "--config-dir", claudeDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+mcpPath+"\n")
	require.Contains(t, stdout.String(), "create: "+settingsPath+"\n")
	require.Contains(t, stdout.String(), "create: "+agentPath+"\n")

	var mcpDoc map[string]any
	mcpBytes, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(mcpBytes, &mcpDoc))
	subfleetServer := mcpDoc["mcpServers"].(map[string]any)["subfleet"].(map[string]any)
	require.Equal(t, "stdio", subfleetServer["type"])
	require.Equal(t, []any{"mcp", "--managed-by-hooks"}, subfleetServer["args"])
	require.EqualValues(t, 3600000, subfleetServer["timeout"])
	require.Equal(t, true, subfleetServer["alwaysLoad"])

	var settingsDoc map[string]any
	settingsBytes, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(settingsBytes, &settingsDoc))
	require.NotContains(t, settingsDoc, "agent")
	hooksMap := settingsDoc["hooks"].(map[string]any)
	require.Contains(t, hooksMap, "SessionStart")
	require.Contains(t, hooksMap, "PostToolUse")

	agentBytes, err := os.ReadFile(agentPath)
	require.NoError(t, err)
	agentText := string(agentBytes)
	require.True(t, strings.HasPrefix(agentText, "---\n"))
	require.Contains(t, agentText, "name: lead\n")
	require.Contains(t, agentText, "description: Main Claude orchestrator.\n")
	require.Contains(t, agentText, "- Read\n")
	require.Contains(t, agentText, "- Edit\n")
	require.Contains(t, agentText, "- Bash\n")
	require.Contains(t, agentText, "- Agent\n")
	require.Contains(t, agentText, "model: opus\n")
	require.Contains(t, agentText, "effort: high\n")
	require.Contains(t, agentText, "permissionMode: acceptEdits\n")
	require.Contains(t, agentText, "<!-- managed by subfleet setup; do not edit manually -->\n")
	require.Contains(t, agentText, "Inline Claude rules.\n\nFile-based Claude rules.\n")

	// Act & Assert second install is idempotent.
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", cfgPath, "--config-dir", claudeDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "unchanged: "+mcpPath+"\n")
	require.Contains(t, stdout.String(), "unchanged: "+settingsPath+"\n")
	require.Contains(t, stdout.String(), "unchanged: "+agentPath+"\n")

	// Arrange a foreign agent file and a config targeting it.
	foreignPath := filepath.Join(claudeDir, "agents", "foreign.md")
	foreignContent := "---\nname: foreign\n---\nUser owned.\n"
	require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))
	conflictCfg := filepath.Join(subfleetDir, "conflict.yaml")
	require.NoError(t, os.WriteFile(conflictCfg, []byte("orchestrator:\n  agent_name: foreign\n"), 0o600))

	// Act & Assert install rejects foreign target agent without touching it.
	err = runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", conflictCfg, "--config-dir", claudeDir},
		strings.NewReader(""),
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, foreignPath)
	gotForeign, err := os.ReadFile(foreignPath)
	require.NoError(t, err)
	require.Equal(t, foreignContent, string(gotForeign))

	// Arrange configs with Claude-invalid agent names (-bad, bad:name).
	for _, badName := range []string{"-bad", "bad:name"} {
		badCfg := filepath.Join(subfleetDir, "bad-"+strings.ReplaceAll(badName, ":", "_")+".yaml")
		require.NoError(t, os.WriteFile(badCfg, []byte("orchestrator:\n  agent_name: "+badName+"\n"), 0o600))
		err = runWithStdin(
			t.Context(),
			[]string{"setup", "claude", "--config", badCfg, "--config-dir", claudeDir},
			strings.NewReader(""),
			&bytes.Buffer{},
			&bytes.Buffer{},
		)
		require.Error(t, err)
	}

	// Act & Assert --uninstall succeeds even after instructions_file is deleted,
	// removes managed lead.md, updates shared files, and preserves foreign.md.
	require.NoError(t, os.Remove(instrPath))
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--uninstall", "--config", cfgPath, "--config-dir", claudeDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "update: "+mcpPath+"\n")
	require.Contains(t, stdout.String(), "update: "+settingsPath+"\n")
	require.Contains(t, stdout.String(), "remove: "+agentPath+"\n")
	_, statErr = os.Stat(agentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	gotForeign, err = os.ReadFile(foreignPath)
	require.NoError(t, err)
	require.Equal(t, foreignContent, string(gotForeign))
}

// TestSetupClaudeCLIPathResolution verifies default $HOME/.claude.json vs CLAUDE_CONFIG_DIR vs --config-dir via CLI.
func TestSetupClaudeCLIPathResolution(t *testing.T) {
	// Arrange isolated HOME, empty Subfleet config, and unset CLAUDE_CONFIG_DIR.
	home := t.TempDir()
	emptyCfg := filepath.Join(t.TempDir(), "empty.yaml")
	require.NoError(t, os.WriteFile(emptyCfg, []byte(""), 0o600))
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	// Act & Assert default setup creates $HOME/.claude.json and $HOME/.claude/{settings.json,agents/subfleet.md}.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", emptyCfg},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+filepath.Join(home, ".claude.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(home, ".claude", "settings.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(home, ".claude", "agents", "subfleet.md")+"\n")

	// Act & Assert CLAUDE_CONFIG_DIR directs all three files under CLAUDE_CONFIG_DIR.
	envDir := filepath.Join(home, "custom-env-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", envDir)
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", emptyCfg},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+filepath.Join(envDir, ".claude.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(envDir, "settings.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(envDir, "agents", "subfleet.md")+"\n")

	// Act & Assert --config-dir takes precedence over CLAUDE_CONFIG_DIR.
	flagDir := filepath.Join(home, "custom-flag-claude")
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"setup", "claude", "--config", emptyCfg, "--config-dir", flagDir},
		strings.NewReader(""),
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+filepath.Join(flagDir, ".claude.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(flagDir, "settings.json")+"\n")
	require.Contains(t, stdout.String(), "create: "+filepath.Join(flagDir, "agents", "subfleet.md")+"\n")
}
