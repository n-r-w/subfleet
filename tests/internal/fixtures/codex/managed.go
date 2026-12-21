//go:build integration

package codex

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// managedPIDFile records the managed app-server process in the private fixture directory.
const managedPIDFile = "managed-codex.pid"

// managedProofFile lets the public MCP probe reuse the case-local native bridge binding.
const managedProofFile = "managed-codex.proof"

// InstallManaged configures an isolated app-server and real bound MCP client.
func (h *Fixture) InstallManaged(client string, withWorker, gateCatalog bool) (any, error) {
	if gateCatalog {
		if err := h.openCatalogGate(); err != nil {
			return nil, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	const wrapper = `#!/bin/sh
if [ "$1" = --version ]; then echo 'codex-cli 0.178.0'; exit; fi
printf '%%s\n' "$$" > %q
if [ %t = true ]; then (umask 077; printf '%%s' "$%s" > %q); fi
GORACE=atexit_sleep_ms=0 CODEX_FIXTURE_PEER=1 exec %q -test.run='^TestCodexFixturePeer$' -- "$@"
`
	script := fmt.Appendf(nil, wrapper, filepath.Join(h.dir, managedPIDFile),
		withWorker, configenv.ManagedProofEnv, filepath.Join(h.dir, managedProofFile), exe)
	if err = testfs.WriteExecutable(filepath.Join(h.dir, "managed-codex"), script); err != nil {
		return nil, err
	}
	const config = `server: {port: 0, state_dir: state}
backends:
  root: {type: codex, bin: ./managed-codex, codex_home: %q, env: {MANAGED_CLIENT: %q}}
%sorchestrator:
  managed: {coding: {backend: root, model: fixture, thinking: high, instructions: Shared}}
%s`
	const workerBackend = "  pi: {type: pi, bin: ./pi-fixture, session_dir: native}\n"
	const workerRole = "  agents: [worker]\nagents: {worker: {backend: pi, description: Test worker}}\n"
	var backend, role string
	if withWorker {
		backend, role = workerBackend, workerRole
	}
	err = harness.WriteConfig(h.dir, fmt.Sprintf(config, h.dir, client, backend, role))
	return map[string]string{"cwd": h.dir}, err
}

// ManagedBridgeEnv configures a test bridge for the native launch's verified binding.
func (h *Fixture) ManagedBridgeEnv() (string, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, managedProofFile))
	if err != nil {
		return "", err
	}
	return configenv.ManagedProofEnv + "=" + string(raw), nil
}

// ObserveManagedProcess checks whether the last managed app-server process has exited.
func (h *Fixture) ObserveManagedProcess(_ context.Context, _ struct{}) (any, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, managedPIDFile))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(raw))
	return map[string]bool{"gone": gone}, err
}

// RunManagedPeer replays a managed item lifecycle selected by the submitted prompt.
func RunManagedPeer(t *testing.T) {
	t.Helper()
	// Arrange the effective CLI registration and connect to the private daemon.
	var config map[string]any
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "mcp_servers.subfleet=") {
			require.NoError(t, toml.Unmarshal([]byte(arg), &config))
		}
	}
	entry := config["mcp_servers"].(map[string]any)["subfleet"].(map[string]any)
	var args []string
	for _, arg := range entry["args"].([]any) {
		args = append(args, arg.(string))
	}
	cmd := exec.CommandContext(t.Context(), os.Getenv("MANAGED_CLIENT"), args...)
	//nolint:exhaustruct_v5 // The SDK defaults optional client metadata.
	sdk := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	var client *mcp.ClientSession
	scanner := bufio.NewScanner(os.Stdin)
	const thread, turn = "native", "turn"
	// Act on each ordered request using the actual bound tool inventory.
	for scanner.Scan() {
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		reply := func(result any) { codexFrame(t, map[string]any{"id": req.ID, "result": result}) }
		p := req.Params
		switch req.Method {
		case "initialize":
			reply(struct{}{})
		case "initialized":
		case "config/read":
			reply(map[string]any{"config": config})
		case "thread/start", "thread/resume":
			var err error
			client, err = sdk.Connect(
				t.Context(),
				&mcp.CommandTransport{Command: cmd, TerminateDuration: 0, MaxLineLength: 0},
				nil,
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			reply(map[string]any{
				"thread": map[string]any{
					"id":     thread,
					"cwd":    p["cwd"],
					"status": map[string]string{"type": "idle"},
				},
				"approvalPolicy":  "never",
				"cwd":             p["cwd"],
				"sandbox":         map[string]string{"type": "workspaceWrite"},
				"model":           "fixture",
				"modelProvider":   "fixture-provider",
				"reasoningEffort": "high",
			})
		case "model/list":
			reply(managedCatalog(t))
		case "mcpServerStatus/list":
			tools := map[string]any{}
			for tool, err := range client.Tools(t.Context(), nil) {
				require.NoError(t, err)
				tools[tool.Name] = tool
			}
			reply(map[string]any{"data": []any{map[string]any{
				"name": "subfleet", "runtimeStatus": "connected",
				"serverInfo": client.InitializeResult().ServerInfo, "tools": tools,
			}}})
		case "turn/start":
			reply(map[string]any{"turn": map[string]string{"id": turn}})
			codexItem(
				t,
				"item/started",
				thread,
				turn,
				map[string]any{
					"type":     "userMessage",
					"id":       "u",
					"clientId": p["clientUserMessageId"],
					"content":  p["input"],
				},
			)
			prompt := p["input"].([]any)[0].(map[string]any)["text"].(string)
			managedAnswer(t, thread, turn, prompt)
		case "turn/interrupt":
			reply(struct{}{})
			codexTerminal(t, thread, turn, "interrupted", "")
		default:
			t.Fatalf("unexpected method %s", req.Method)
		}
	}
	// Assert shutdown did not truncate the request stream.
	require.NoError(t, scanner.Err())
}

// managedAnswer keeps streamed items open until Stop or a separate failure.
func managedAnswer(t *testing.T, thread, turn, prompt string) {
	t.Helper()
	phase := "final_answer"
	if prompt == "commentary" {
		phase = "commentary"
	}
	body := ""
	if prompt == "snapshot" {
		body = "draft"
	}
	codexItem(t, "item/started", thread, turn, codexMessage("a", body, phase))
	if body == "" {
		codexFrame(t, map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{
			"threadId": thread, "turnId": turn, "itemId": "a", "delta": "draft",
		}})
	}
	switch prompt {
	case "snapshot":
		codexFrame(t, map[string]any{"method": "error", "params": map[string]any{
			"threadId": thread, "turnId": turn, "error": map[string]string{"message": "warning"},
		}})
	case "completed":
		codexItem(t, "item/completed", thread, turn, codexMessage("a", "complete", phase))
	default:
		return
	}
	codexTerminal(t, thread, turn, "failed", "")
}
