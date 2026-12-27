//go:build integration

package pi

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

const (
	testMCPConfigFileName          = "mcp.json"
	testExtensionsSubDir           = "extensions"
	testExtensionFileName          = "subfleet.ts"
	testIntegrationOwnershipMarker = "// managed by subfleet setup; do not edit manually"
)

func newTestPiController(binaryPath, envConfigDir string) *setupctrl.Service {
	installer := piuc.New(NewStore(envConfigDir))
	return setupctrl.New(setupuc.New(func() (string, error) {
		return binaryPath, nil
	}, installer))
}

// TestSetupPiFilesystemLifecycle verifies real filesystem install, dry-run, idempotency, preservation,
// pre-flight protection, and uninstall through the full setup controller/usecase/store stack.
func TestSetupPiFilesystemLifecycle(t *testing.T) {
	t.Parallel()

	const binaryPath = "/usr/local/bin/subfleet"

	t.Run("preserve mcp.json, dry-run, install, idempotent re-run, update, and uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange config directory with pre-existing mcp.json containing $schema and another MCP server.
		cfgDir := t.TempDir()
		mcpPath := filepath.Join(cfgDir, testMCPConfigFileName)
		extPath := filepath.Join(cfgDir, testExtensionsSubDir, testExtensionFileName)
		initialMCP := []byte(
			"{\n  \"$schema\": \"https://example.com/mcp.json\",\n" +
				"  \"mcpServers\": {\n    \"other\": {\"command\": \"/bin/other\"}\n  }\n}\n",
		)
		require.NoError(t, os.WriteFile(mcpPath, initialMCP, 0o600))

		ctrl := newTestPiController(binaryPath, "")

		// Act: run dry-run install.
		var out bytes.Buffer
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			BinaryPath:        "",
			Client:            setupctrl.NewClient(domainclient.Pi),
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))

		// Assert dry-run reports update + create without modifying disk.
		require.Contains(t, out.String(), "update: "+mcpPath)
		require.Contains(t, out.String(), "create: "+extPath)
		gotMCP, err := os.ReadFile(mcpPath)
		require.NoError(t, err)
		require.Equal(t, initialMCP, gotMCP)
		_, statErr := os.Stat(extPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)

		// Act: run real install.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			BinaryPath:        "",
			Client:            setupctrl.NewClient(domainclient.Pi),
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))

		// Assert mcp.json preserves existing entries and adds subfleet, and extension starts with ownership marker.
		require.Contains(t, out.String(), "update: "+mcpPath)
		require.Contains(t, out.String(), "create: "+extPath)

		gotMCP, err = os.ReadFile(mcpPath)
		require.NoError(t, err)
		var parsed map[string]any
		require.NoError(t, json.Unmarshal(gotMCP, &parsed))
		require.Equal(t, "https://example.com/mcp.json", parsed["$schema"])
		servers := parsed["mcpServers"].(map[string]any)
		require.Contains(t, servers, "other")
		require.Contains(t, servers, "subfleet")
		subfleetEntry := servers["subfleet"].(map[string]any)
		require.Equal(t, map[string]any{"memory_*": "deferred"}, subfleetEntry["toolExposure"])

		gotExt, err := os.ReadFile(extPath)
		require.NoError(t, err)
		firstLine, _, _ := strings.Cut(string(gotExt), "\n")
		require.Equal(t, testIntegrationOwnershipMarker, firstLine)

		// Act: re-run install with identical inputs.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			BinaryPath:        "",
			Client:            setupctrl.NewClient(domainclient.Pi),
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))

		// Assert strict idempotency.
		require.Contains(t, out.String(), "unchanged: "+mcpPath)
		require.Contains(t, out.String(), "unchanged: "+extPath)

		// Act: uninstall even when orchestrator config has an invalid agent name and malformed settings.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:        "",
			StateDir:   "",
			BinaryPath: "",
			Client:     setupctrl.NewClient(domainclient.Pi),
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  true,
			OrchestratorAgent: mo.Some(setupctrl.OrchestratorAgent{
				Name:            "tools",
				HasInstructions: false,
				Body:            "",
				ClientSettings:  mo.Some([]byte("{bad-json")),
			}),
		}, &out))

		// Assert mcp.json keeps other server, removes subfleet, and extension file is deleted.
		require.Contains(t, out.String(), "update: "+mcpPath)
		require.Contains(t, out.String(), "remove: "+extPath)
		_, statErr = os.Stat(extPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)

		gotMCP, err = os.ReadFile(mcpPath)
		require.NoError(t, err)
		var afterUninstall map[string]any
		require.NoError(t, json.Unmarshal(gotMCP, &afterUninstall))
		afterServers := afterUninstall["mcpServers"].(map[string]any)
		require.Contains(t, afterServers, "other")
		require.NotContains(t, afterServers, "subfleet")

		// Act: repeat uninstall reports unchanged.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			BinaryPath:        "",
			Client:            setupctrl.NewClient(domainclient.Pi),
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))
		require.Contains(t, out.String(), "unchanged: "+mcpPath)
		require.Contains(t, out.String(), "unchanged: "+extPath)
	})

	t.Run(
		"foreign extension, symlink, and reserved flag fail pre-flight without touching mcp.json",
		func(t *testing.T) {
			t.Parallel()

			// Arrange config dir with foreign extensions/subfleet.ts.
			cfgDir := t.TempDir()
			mcpPath := filepath.Join(cfgDir, testMCPConfigFileName)
			extDir := filepath.Join(cfgDir, testExtensionsSubDir)
			extPath := filepath.Join(extDir, testExtensionFileName)
			require.NoError(t, os.MkdirAll(extDir, 0o750))
			require.NoError(t, os.WriteFile(extPath, []byte("// user custom extension\n"), 0o600))

			ctrl := newTestPiController(binaryPath, cfgDir)

			// Act & Assert install refuses foreign file without creating mcp.json.
			var out bytes.Buffer
			err := ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				BinaryPath:        "",
				Client:            setupctrl.NewClient(domainclient.Pi),
				ConfigDir:         "",
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &out)
			require.ErrorContains(t, err, "not managed by Subfleet")
			_, statErr := os.Stat(mcpPath)
			require.ErrorIs(t, statErr, os.ErrNotExist)

			// Arrange symlink at extensions/subfleet.ts.
			target := filepath.Join(t.TempDir(), "target.ts")
			require.NoError(t, os.WriteFile(target, []byte(testIntegrationOwnershipMarker+"\n"), 0o600))
			require.NoError(t, os.Remove(extPath))
			require.NoError(t, os.Symlink(target, extPath))

			// Act & Assert install and uninstall both refuse symlink without touching mcp.json.
			err = ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				BinaryPath:        "",
				Client:            setupctrl.NewClient(domainclient.Pi),
				ConfigDir:         "",
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &out)
			require.ErrorContains(t, err, "not a regular file")
			_, statErr = os.Stat(mcpPath)
			require.ErrorIs(t, statErr, os.ErrNotExist)

			err = ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				BinaryPath:        "",
				Client:            setupctrl.NewClient(domainclient.Pi),
				ConfigDir:         "",
				DryRun:            false,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &out)
			require.ErrorContains(t, err, "not a regular file")

			// Arrange clean dir and reserved Pi CLI flag name.
			cleanDir := t.TempDir()
			cleanMCPPath := filepath.Join(cleanDir, testMCPConfigFileName)
			err = ctrl.Run(t.Context(), setupctrl.Request{
				URL:        "",
				StateDir:   "",
				BinaryPath: "",
				Client:     setupctrl.NewClient(domainclient.Pi),
				ConfigDir:  cleanDir,
				DryRun:     false,
				Uninstall:  false,
				OrchestratorAgent: mo.Some(setupctrl.OrchestratorAgent{
					Name:            "agent-dir",
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.None[[]byte](),
				}),
			}, &out)
			require.ErrorContains(t, err, "--agent-dir")
			_, statErr = os.Stat(cleanMCPPath)
			require.ErrorIs(t, statErr, os.ErrNotExist)
		},
	)
}

// TestRenderedExtensionRuntimeBehavior executes the rendered extensions/subfleet.ts under Node to verify
// flag registration, prompt injection, tool filtering, delegated isolation, compaction retry, and post-tool hooks.
func TestRenderedExtensionRuntimeBehavior(t *testing.T) {
	t.Parallel()

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping JS/TS extension runtime verification")
	}

	// Arrange fake hook binary script recording invocations and returning valid hook JSON.
	tmpDir := t.TempDir()
	hookLogPath := filepath.Join(tmpDir, "hook-log.jsonl")
	fakeBinPath := filepath.Join(tmpDir, "fake-subfleet.mjs")
	fakeBin := `#!/usr/bin/env node
import fs from "node:fs";
const args = process.argv.slice(2);
let input = "";
for await (const chunk of process.stdin) { input += chunk; }
fs.appendFileSync(process.env.HOOK_LOG, JSON.stringify({ args, input: JSON.parse(input) }) + "\n");
if (args[2] === "session-start") {
  process.stdout.write(JSON.stringify({ content: "<subfleet>started</subfleet>" }));
} else if (args[2] === "compact") {
  process.stdout.write(JSON.stringify({ content: "<subfleet_restored>compacted</subfleet_restored>" }));
} else {
  process.stdout.write("{}");
}
`
	require.NoError(t, testfs.WriteExecutable(fakeBinPath, []byte(fakeBin)))

	store := NewStore("")

	// Render two extensions: one with tools: [] + replaceSystemPrompt: false, one with replaceSystemPrompt: true.
	extDefaultBytes, err := store.RenderExtension(piuc.ExtensionSpec{
		HookArgs:            []string{"--url", "http://127.0.0.1:8345", "--state-dir", "/local state"},
		BinaryPath:          fakeBinPath,
		ClientName:          domainclient.Pi,
		FlagName:            "subfleet",
		OwnershipMarker:     "// managed by subfleet setup; do not edit manually",
		Instructions:        "Orchestrate carefully.",
		ReplaceSystemPrompt: false,
		Tools:               mo.Some([]string{}),
		ExcludeTools:        mo.None[[]string](),
	})
	require.NoError(t, err)
	extDefaultPath := filepath.Join(tmpDir, "subfleet-default.ts")
	require.NoError(t, os.WriteFile(extDefaultPath, extDefaultBytes, 0o600))

	extReplaceBytes, err := store.RenderExtension(piuc.ExtensionSpec{
		HookArgs:            nil,
		BinaryPath:          fakeBinPath,
		ClientName:          domainclient.Pi,
		FlagName:            "custom-orch",
		OwnershipMarker:     "// managed by subfleet setup; do not edit manually",
		Instructions:        "Custom preamble.",
		ReplaceSystemPrompt: true,
		Tools:               mo.None[[]string](),
		ExcludeTools:        mo.Some([]string{"bash"}),
	})
	require.NoError(t, err)
	extReplacePath := filepath.Join(tmpDir, "subfleet-replace.ts")
	require.NoError(t, os.WriteFile(extReplacePath, extReplaceBytes, 0o600))

	// Arrange Node test harness exercising both rendered extensions.
	harnessPath := filepath.Join(tmpDir, "harness.mjs")
	harness := `import assert from "node:assert/strict";
import { pathToFileURL } from "node:url";

delete process.env.SUBFLEET_SESSION_ID;

function makeFakePi(flagValues, activeTools, allTools) {
  const handlers = new Map();
  const registeredFlags = new Map();
  let currentActive = [...activeTools];
  return {
    registeredFlags,
    get currentActive() { return currentActive; },
    registerFlag(name, def) { registeredFlags.set(name, def); },
    getFlag(name) { return flagValues[name] ?? false; },
    getActiveTools() { return [...currentActive]; },
    getAllTools() { return allTools; },
    setActiveTools(next) { currentActive = [...next]; },
    on(event, fn) { handlers.set(event, fn); },
    async emit(event, payload, ctx) {
      const fn = handlers.get(event);
      return fn ? fn(payload, ctx) : undefined;
    },
  };
}

const allTools = [
  { name: "bash", exposure: "direct" },
  { name: "read", exposure: "direct" },
  { name: "mcp__subfleet__subagent_start", exposure: "direct" },
  { name: "mcp__subfleet__deferred_tool", exposure: "codemode" },
];
const initialActive = ["bash", "read", "mcp__subfleet__subagent_start"];
const ctx = { cwd: "/tmp/work", sessionManager: { getSessionId: () => "pi-sess-1" } };

// 1. Test default extension with tools: [] and replaceSystemPrompt: false.
const modDefault = await import(pathToFileURL(process.env.EXT_DEFAULT).href);
const piOrch = makeFakePi({ subfleet: true }, initialActive, allTools);
modDefault.default(piOrch);
assert.equal(piOrch.registeredFlags.get("subfleet")?.type, "boolean");

await piOrch.emit("session_start", { reason: "startup" }, ctx);
const selectedBefore = ["bash", "read"];
const promptOpts = { sections: {}, selectedTools: [...selectedBefore] };
const startRes = await piOrch.emit("before_agent_start", { systemPromptOptions: promptOpts }, ctx);
assert.equal(promptOpts.sections["subfleet_orchestrator"], "Orchestrate carefully.");
assert.equal(promptOpts.customPrompt, undefined);
assert.deepEqual(promptOpts.selectedTools, selectedBefore);
assert.deepEqual(piOrch.currentActive, ["mcp__subfleet__subagent_start"]);
assert.equal(startRes?.message?.content, "<subfleet>started</subfleet>");

// tool_call blocks bash and allows mcp__subfleet__subagent_start.
assert.equal((await piOrch.emit("tool_call", { toolName: "bash" }, ctx))?.block, true);
assert.equal(await piOrch.emit("tool_call", { toolName: "mcp__subfleet__subagent_start" }, ctx), undefined);

// Compaction retry: session_compact -> context -> agent_end -> context.
await piOrch.emit("session_compact", {}, ctx);
const ctxRes1 = await piOrch.emit("context", { messages: [{ role: "user", content: "hi" }] }, ctx);
assert.equal(ctxRes1.messages.length, 2);
assert.equal(ctxRes1.messages[1].content, "<subfleet_restored>compacted</subfleet_restored>");
await piOrch.emit("agent_end", {}, ctx);
const ctxRes2 = await piOrch.emit("context", { messages: [] }, ctx);
assert.equal(ctxRes2, undefined);

// tool_result forwards structuredContent ?? content ?? null for mcp__subfleet__* only.
await piOrch.emit("tool_result", { toolName: "read", input: {}, content: "ignored" }, ctx);
await piOrch.emit("tool_result", {
  toolName: "mcp__subfleet__init",
  input: { a: 1 },
  structuredContent: { orchestrator_token: "tok_1" },
}, ctx);

// 2. Delegated isolation: SUBFLEET_SESSION_ID disables instructions and tool filtering even with flag=true.
process.env.SUBFLEET_SESSION_ID = "sf-99";
const piDelegated = makeFakePi({ subfleet: true }, initialActive, allTools);
modDefault.default(piDelegated);
const delOpts = { sections: {} };
await piDelegated.emit("before_agent_start", { systemPromptOptions: delOpts }, ctx);
assert.equal(delOpts.sections["subfleet_orchestrator"], undefined);
assert.deepEqual(piDelegated.currentActive, initialActive);
assert.equal(await piDelegated.emit("tool_call", { toolName: "bash" }, ctx), undefined);
delete process.env.SUBFLEET_SESSION_ID;

// 3. Replace system prompt + exclude_tools only.
const modReplace = await import(pathToFileURL(process.env.EXT_REPLACE).href);
const piReplace = makeFakePi({ "custom-orch": true }, initialActive, allTools);
modReplace.default(piReplace);
const repOpts = { sections: {} };
await piReplace.emit("before_agent_start", { systemPromptOptions: repOpts }, ctx);
assert.equal(repOpts.customPrompt, "Custom preamble.");
assert.equal(repOpts.sections["subfleet_orchestrator"], undefined);
assert.deepEqual(piReplace.currentActive, ["read", "mcp__subfleet__subagent_start"]);
`
	require.NoError(t, os.WriteFile(harnessPath, []byte(harness), 0o600))

	// Act: execute harness with Node.
	cmd := exec.CommandContext(t.Context(), nodePath, harnessPath)
	cmd.Env = append(os.Environ(),
		"HOOK_LOG="+hookLogPath,
		"EXT_DEFAULT="+extDefaultPath,
		"EXT_REPLACE="+extReplacePath,
	)
	output, runErr := cmd.CombinedOutput()
	require.NoError(t, runErr, "node harness failed: %s", string(output))

	// Assert hook binary received session-start, compact, and only mcp__subfleet__init post-tool.
	logBytes, err := os.ReadFile(hookLogPath)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	require.Len(t, lines, 3)
	for _, line := range lines {
		require.Contains(t, line, `"--url","http://127.0.0.1:8345","--state-dir","/local state"`)
	}
	require.Contains(t, lines[0], `"session-start"`)
	require.Contains(t, lines[1], `"compact"`)
	require.Contains(t, lines[2], `"post-tool"`)
	require.Contains(t, lines[2], `"tok_1"`)
}
