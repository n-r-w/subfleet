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
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/hook"
	piinfra "github.com/n-r-w/subfleet/internal/infra/setup/pi"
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

const envWantFakeCodexCLI = "GO_WANT_FAKE_CODEX_CLI"

// TestHelperFakeCodexCLI provides a fast in-binary fake codex app-server for CLI integration tests.
func TestHelperFakeCodexCLI(t *testing.T) {
	t.Parallel()
	if os.Getenv(envWantFakeCodexCLI) != "1" {
		return
	}
	os.Exit(runFakeCodexCLIAppServer())
}

// TestSetupCodexCLICommands verifies subfleet setup codex end-to-end via PATH-injected fake codex binary.
func TestSetupCodexCLICommands(t *testing.T) {
	// Arrange a PATH shim pointing `codex` at this test binary's fake app-server helper.
	exe, err := os.Executable()
	require.NoError(t, err)
	binDir := t.TempDir()
	shimPath := filepath.Join(binDir, "codex")
	shimScript := fmt.Sprintf(
		"#!/bin/sh\nexport GORACE=atexit_sleep_ms=0\nexport %s=1\nexec %q -test.run=^TestHelperFakeCodexCLI$ -- \"$@\"\n",
		envWantFakeCodexCLI,
		exe,
	)
	require.NoError(t, os.WriteFile(shimPath, []byte(shimScript), 0o700))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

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
	require.Equal(t, "Coordinate via Subfleet.", parsedProfile["developer_instructions"])
	require.Equal(t, false, parsedProfile["agents"].(map[string]any)["enabled"])
	require.Equal(t, false, parsedProfile["features"].(map[string]any)["shell_tool"])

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

// TestSetupPiCLICommands verifies subfleet setup pi install, dry-run, idempotency, pre-flight guards,
// config-dir resolution, and uninstall resilience end-to-end through the CLI entry point.
func TestSetupPiCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange temp config dir, empty Subfleet config, and explicit orchestrator config with instructions file.
	tmpDir := t.TempDir()
	cfgDir := filepath.Join(tmpDir, "pi-agent")
	emptyCfg := filepath.Join(tmpDir, "empty.yaml")
	require.NoError(t, os.WriteFile(emptyCfg, []byte(""), 0o600))

	mcpPath := filepath.Join(cfgDir, "mcp.json")
	extPath := filepath.Join(cfgDir, "extensions", "subfleet.ts")

	// Act: dry-run install with empty config.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--dry-run", "--config", emptyCfg, "--config-dir", cfgDir},
		&stdout,
		&stderr,
	))

	// Assert dry-run reports planned creates without writing files.
	require.Contains(t, stdout.String(), "create: "+mcpPath)
	require.Contains(t, stdout.String(), "create: "+extPath)
	_, err := os.Stat(mcpPath)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(extPath)
	require.ErrorIs(t, err, os.ErrNotExist)

	// Act: real install with empty config, then idempotent re-run.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--config", emptyCfg, "--config-dir", cfgDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+mcpPath)
	require.Contains(t, stdout.String(), "create: "+extPath)

	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--config", emptyCfg, "--config-dir", cfgDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "unchanged: "+mcpPath)
	require.Contains(t, stdout.String(), "unchanged: "+extPath)

	// Arrange explicit config with orchestrator.clients.pi and external instructions file.
	instructionsPath := filepath.Join(tmpDir, "orch.md")
	require.NoError(t, os.WriteFile(instructionsPath, []byte("Coordinate Pi subagents.\n"), 0o600))
	orchCfgPath := filepath.Join(tmpDir, "orch.yaml")
	orchYAML := fmt.Sprintf(
		"orchestrator:\n  agent_name: pi-orch\n  instructions_file: %q\n"+
			"  clients:\n    pi:\n      tools: [read, \"mcp__subfleet__*\"]\n"+
			"      exclude_tools: [bash]\n      replace_system_prompt: true\n",
		instructionsPath,
	)
	require.NoError(t, os.WriteFile(orchCfgPath, []byte(orchYAML), 0o600))

	// Act: update install using explicit orchestrator config.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--config", orchCfgPath, "--config-dir", cfgDir},
		&stdout,
		&stderr,
	))

	// Assert extension updated with custom flag and settings, and mcp.json has expected Pi fields.
	require.Contains(t, stdout.String(), "unchanged: "+mcpPath)
	require.Contains(t, stdout.String(), "update: "+extPath)

	mcpRaw, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	var mcpDoc struct {
		MCPServers map[string]struct {
			Command  string   `json:"command"`
			Args     []string `json:"args"`
			Exposure string   `json:"exposure"`
			Timeout  int      `json:"timeout"`
		} `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal(mcpRaw, &mcpDoc))
	subfleetEntry, ok := mcpDoc.MCPServers["subfleet"]
	require.True(t, ok)
	require.Equal(t, "direct", subfleetEntry.Exposure)
	require.Equal(t, 3600, subfleetEntry.Timeout)
	require.Equal(t, []string{"mcp", "--managed-by-hooks"}, subfleetEntry.Args)

	extRaw, err := os.ReadFile(extPath)
	require.NoError(t, err)
	require.Contains(t, string(extRaw), `"flagName":"pi-orch"`)
	require.Contains(t, string(extRaw), `"replaceSystemPrompt":true`)
	require.Contains(t, string(extRaw), `Coordinate Pi subagents.`)

	// Act & Assert reserved Pi CLI flag is rejected pre-flight before touching a fresh config dir.
	reservedDir := filepath.Join(tmpDir, "reserved")
	reservedCfg := filepath.Join(tmpDir, "reserved.yaml")
	require.NoError(t, os.WriteFile(reservedCfg, []byte("orchestrator:\n  agent_name: tools\n"), 0o600))
	stdout.Reset()
	err = run(
		t.Context(),
		[]string{"setup", "pi", "--config", reservedCfg, "--config-dir", reservedDir},
		&stdout,
		&stderr,
	)
	require.ErrorContains(t, err, "--tools")
	_, statErr := os.Stat(filepath.Join(reservedDir, "mcp.json"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert foreign file at extensions/subfleet.ts is refused pre-flight.
	foreignDir := filepath.Join(tmpDir, "foreign")
	foreignExt := filepath.Join(foreignDir, "extensions", "subfleet.ts")
	require.NoError(t, os.MkdirAll(filepath.Dir(foreignExt), 0o750))
	require.NoError(t, os.WriteFile(foreignExt, []byte("export default function() {}\n"), 0o600))
	stdout.Reset()
	err = run(
		t.Context(),
		[]string{"setup", "pi", "--config", emptyCfg, "--config-dir", foreignDir},
		&stdout,
		&stderr,
	)
	require.ErrorContains(t, err, "not managed by Subfleet")
	_, statErr = os.Stat(filepath.Join(foreignDir, "mcp.json"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Arrange broken orchestrator config (deleted instructions_file, invalid agent_name, and invalid clients.pi).
	require.NoError(t, os.Remove(instructionsPath))
	brokenYAML := fmt.Sprintf(
		"orchestrator:\n  agent_name: \"bad name\"\n  instructions_file: %q\n"+
			"  clients:\n    pi:\n      unknown_key: true\n      tools: [\"   \"]\n",
		instructionsPath,
	)
	require.NoError(t, os.WriteFile(orchCfgPath, []byte(brokenYAML), 0o600))

	// Act: uninstall succeeds despite deleted instructions_file, invalid agent_name, and invalid clients.pi.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--uninstall", "--config", orchCfgPath, "--config-dir", cfgDir},
		&stdout,
		&stderr,
	))

	// Assert mcp.json updated and extension removed.
	require.Contains(t, stdout.String(), "update: "+mcpPath)
	require.Contains(t, stdout.String(), "remove: "+extPath)
	_, statErr = os.Stat(extPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

// TestSetupPiCLIConfigDirEnvPrecedence verifies --config-dir overrides PI_CODING_AGENT_DIR.
func TestSetupPiCLIConfigDirEnvPrecedence(t *testing.T) {
	// Arrange PI_CODING_AGENT_DIR env var and an empty config file.
	envDir := filepath.Join(t.TempDir(), "from-env")
	overrideDir := filepath.Join(t.TempDir(), "from-flag")
	emptyCfg := filepath.Join(t.TempDir(), "empty.yaml")
	require.NoError(t, os.WriteFile(emptyCfg, []byte(""), 0o600))
	t.Setenv(piinfra.HomeEnvVar, envDir)

	// Act & Assert without --config-dir, setup pi targets PI_CODING_AGENT_DIR.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--dry-run", "--config", emptyCfg},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), filepath.Join(envDir, "mcp.json"))

	// Act & Assert with --config-dir, the explicit flag overrides PI_CODING_AGENT_DIR.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "pi", "--dry-run", "--config", emptyCfg, "--config-dir", overrideDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), filepath.Join(overrideDir, "mcp.json"))
}

// TestHookPiCLICommands verifies subfleet hook pi session-start, reload no-op, post-tool, compact, and fail-open.
func TestHookPiCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange loopback daemon HTTP server recording hook requests and a real StateStore directory.
	var (
		mu             sync.Mutex
		lastRestoreReq operator.HookRestoreRequest
	)
	tokStart := "sfo_pi_start"
	tokInit := "sfo_pi_init"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/hooks/session-start":
			var req operator.HookSessionStartRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_ = json.MarshalWrite(w, operator.HookSessionStartResponse{
				OrchestratorToken: &tokStart,
				Subagents: &[]operator.HookSubagent{
					{Name: "extractor", Description: "Collects facts"},
				},
				Workflows: nil,
			})
		case "/api/v1/hooks/restore":
			var req operator.HookRestoreRequest
			if err := json.UnmarshalRead(r.Body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			lastRestoreReq = req
			mu.Unlock()
			_ = json.MarshalWrite(w, operator.HookRestoreResponse{
				OrchestratorToken: req.OrchestratorToken,
				Subagents: &[]operator.HookSubagent{
					{Name: "extractor", Description: "Collects facts"},
				},
				Workflows:   nil,
				WorkflowRun: nil,
				Sessions:    nil,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	stateDir := filepath.Join(t.TempDir(), "state")

	// Act: invoke subfleet hook pi session-start for startup.
	var stdout, stderr bytes.Buffer
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "pi", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"pi-cli-1","cwd":"/tmp/work","reason":"startup"}`),
		&stdout,
		&stderr,
	))

	// Assert Pi content envelope contains startup token.
	var startReply struct {
		Content string `json:"content"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &startReply))
	require.Contains(t, startReply.Content, "<orchestrator_token>"+tokStart+"</orchestrator_token>")

	// Act & Assert reload reason is a no-op returning "{}\n".
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "pi", "session-start", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"pi-cli-1","cwd":"/tmp/work","reason":"reload"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act: invoke subfleet hook pi post-tool with mcp__subfleet__init updating token.
	stdout.Reset()
	stderr.Reset()
	postToolJSON := `{"session_id":"pi-cli-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
		`"tool_response":{"orchestrator_token":"` + tokInit + `"}}`
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "pi", "post-tool", "-u", srv.URL, "--state-dir", stateDir},
		strings.NewReader(postToolJSON),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())

	// Act: invoke subfleet hook pi compact and assert restore uses the updated token.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "pi", "compact", "-u", srv.URL, "--state-dir", stateDir, "--managed-by-hooks"},
		strings.NewReader(`{"session_id":"pi-cli-1","cwd":"/tmp/work"}`),
		&stdout,
		&stderr,
	))
	var compactReply struct {
		Content string `json:"content"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &compactReply))
	require.Contains(t, compactReply.Content, "<subfleet_restored")
	require.Contains(t, compactReply.Content, "<orchestrator_token>"+tokInit+"</orchestrator_token>")

	mu.Lock()
	require.NotNil(t, lastRestoreReq.OrchestratorToken)
	require.Equal(t, tokInit, *lastRestoreReq.OrchestratorToken)
	mu.Unlock()

	// Act & Assert daemon-down fails open with "{}\n" and nil error.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "pi", "session-start", "-u", "http://127.0.0.1:1", "--state-dir", stateDir},
		strings.NewReader(`{"session_id":"pi-cli-down","cwd":"/tmp/work","reason":"startup"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, hook.EmptyHookReply, stdout.String())
}

// TestHookPiCLIBoundSession verifies SUBFLEET_SESSION_ID binding is forwarded by subfleet hook pi.
func TestHookPiCLIBoundSession(t *testing.T) {
	// Arrange loopback daemon HTTP server capturing session_id on SessionStart and Restore.
	const boundID = "sf-77"
	t.Setenv(env.SessionIDEnv, boundID)

	var (
		mu             sync.Mutex
		startSessions  []string
		restoreSession []string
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
				startSessions = append(startSessions, *req.SessionId)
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
				restoreSession = append(restoreSession, *req.SessionId)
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

	// Act: run startup, reload (no-op), resume, and compact as a delegated leaf Pi subagent.
	invocations := []struct {
		event string
		stdin string
	}{
		{event: "session-start", stdin: `{"session_id":"pi-leaf","cwd":"/tmp/work","reason":"startup"}`},
		{event: "session-start", stdin: `{"session_id":"pi-leaf","cwd":"/tmp/work","reason":"reload"}`},
		{event: "session-start", stdin: `{"session_id":"pi-leaf","cwd":"/tmp/work","reason":"resume"}`},
		{event: "compact", stdin: `{"session_id":"pi-leaf","cwd":"/tmp/work"}`},
	}
	for _, inv := range invocations {
		var stdout, stderr bytes.Buffer
		require.NoError(t, runWithStdin(
			t.Context(),
			[]string{"hook", "pi", inv.event, "-u", srv.URL, "--state-dir", stateDir},
			strings.NewReader(inv.stdin),
			&stdout,
			&stderr,
		))
		require.Equal(t, hook.EmptyHookReply, stdout.String())
	}

	// Assert daemon received the bound session ID on startup, resume, and compact (and not on reload).
	mu.Lock()
	require.Equal(t, []string{boundID}, startSessions)
	require.Equal(t, []string{boundID, boundID}, restoreSession)
	mu.Unlock()
}
