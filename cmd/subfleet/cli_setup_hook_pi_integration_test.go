//go:build integration

package main

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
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
	piinfra "github.com/n-r-w/subfleet/internal/infra/setup/pi"
)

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
		[]string{"setup", " Pi ", "--uninstall", "--config", orchCfgPath, "--config-dir", cfgDir},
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
//
//nolint:paralleltest // isolateHookCaller changes process-wide environment bindings.
func TestHookPiCLICommands(t *testing.T) {
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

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
				OrchestratorInstructions: nil,
				OrchestratorToken:        &tokStart,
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
				OrchestratorInstructions: nil,
				OrchestratorToken:        req.OrchestratorToken,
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
	// Arrange an external caller before applying scenario-specific bindings.
	isolateHookCaller(t)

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
				restoreSession = append(restoreSession, *req.SessionId)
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
