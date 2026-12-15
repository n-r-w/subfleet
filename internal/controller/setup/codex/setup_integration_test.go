//go:build integration

package codex

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const (
	envWantFakeCodex      = "GO_WANT_FAKE_CODEX"
	envFakeCodexRPCLog    = "FAKE_CODEX_RPC_LOG"
	envFakeCodexForbidden = "FAKE_CODEX_FORBIDDEN_HOME"
	envFakeCodexFailWrite = "FAKE_CODEX_FAIL_BATCH_WRITE"
)

// TestHelperFakeCodex acts as a fast in-binary fake `codex app-server --stdio` subprocess when GO_WANT_FAKE_CODEX=1.
func TestHelperFakeCodex(t *testing.T) {
	t.Parallel()
	if os.Getenv(envWantFakeCodex) != "1" {
		return
	}
	os.Exit(runFakeCodexAppServer(os.Args))
}

type fakeCodexOpts struct {
	rpcLogPath    string
	forbiddenHome string
	failWrite     bool
}

func makeFakeCodexShim(t *testing.T, opts fakeCodexOpts) string {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)

	dir := t.TempDir()
	shimPath := filepath.Join(dir, "codex")
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("export GORACE=atexit_sleep_ms=0\n")
	script.WriteString("export " + envWantFakeCodex + "=1\n")
	if opts.rpcLogPath != "" {
		script.WriteString("export " + envFakeCodexRPCLog + "=" + shellQuoteCommand(opts.rpcLogPath) + "\n")
	}
	if opts.forbiddenHome != "" {
		script.WriteString("export " + envFakeCodexForbidden + "=" + shellQuoteCommand(opts.forbiddenHome) + "\n")
	}
	if opts.failWrite {
		script.WriteString("export " + envFakeCodexFailWrite + "=1\n")
	}
	script.WriteString("exec " + shellQuoteCommand(exe) + " -test.run=^TestHelperFakeCodex$ -- \"$@\"\n")

	require.NoError(t, os.WriteFile(shimPath, []byte(script.String()), 0o700))
	return shimPath
}

func runFakeCodexAppServer(args []string) int {
	// Extract args after "--".
	var subArgs []string
	for i, arg := range args {
		if arg == "--" {
			subArgs = args[i+1:]
			break
		}
	}
	if len(subArgs) < 2 || subArgs[0] != "app-server" || subArgs[1] != "--stdio" {
		_, _ = fmt.Fprintf(os.Stderr, "unexpected codex args: %v\n", subArgs)
		return 2
	}
	// Emit a benign stderr warning matching codex-cli 0.177.4 under /tmp CODEX_HOME.
	_, _ = fmt.Fprintln(os.Stderr, "WARNING: fake codex stderr diagnostic")

	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		_, _ = fmt.Fprintln(os.Stderr, "CODEX_HOME is required")
		return 2
	}
	if _, err := os.Stat(codexHome); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: CODEX_HOME points to %q, but that path does not exist\n", codexHome)
		return 2
	}

	canonHome := evalSymlinksOrClean(codexHome)
	if forbidden := os.Getenv(envFakeCodexForbidden); forbidden != "" {
		if canonHome == evalSymlinksOrClean(forbidden) {
			_, _ = fmt.Fprintf(os.Stderr, "forbidden CODEX_HOME accessed during dry-run: %s\n", codexHome)
			return 2
		}
	}

	cwd, err := os.Getwd()
	if err != nil || evalSymlinksOrClean(cwd) != canonHome {
		_, _ = fmt.Fprintf(os.Stderr, "expected cmd.Dir=%s, got %s\n", canonHome, cwd)
		return 2
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if code := handleFakeRPCFrame(trimmed, codexHome, canonHome); code != 0 {
				return code
			}
		}
		if readErr != nil {
			return 0
		}
	}
}

func handleFakeRPCFrame(line []byte, codexHome, canonHome string) int {
	var req struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params jsontext.Value `json:"params"`
	}
	if err := json.Unmarshal(line, &req); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "invalid rpc json: %v\n", err)
		return 2
	}
	appendFakeRPCLog(req.Method)

	switch req.Method {
	case "initialize":
		// Emit an unsolicited notification before replying, and omit "jsonrpc" to match codex-cli 0.177.4.
		writeFakeStdout(map[string]any{
			"method": "remoteControl/status/changed",
			"params": map[string]any{"connected": false},
		})
		writeFakeStdout(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"userAgent": "fake-codex/0.177.4",
				"codexHome": canonHome,
			},
		})
	case "initialized":
		// Notification; no reply.
	case "hooks/list":
		hooks := fakeComputeHooksList(codexHome, canonHome)
		writeFakeStdout(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"data": []map[string]any{
					{
						"cwd":      canonHome,
						"hooks":    hooks,
						"warnings": []any{},
						"errors":   []any{},
					},
				},
			},
		})
	case "config/batchWrite":
		if os.Getenv(envFakeCodexFailWrite) == "1" {
			writeFakeStdout(map[string]any{
				"id": req.ID,
				"error": map[string]any{
					"code":    -32000,
					"message": "simulated batchWrite failure",
				},
			})
			return 0
		}
		if err := fakeApplyBatchWrite(codexHome, req.Params); err != nil {
			writeFakeStdout(map[string]any{
				"id": req.ID,
				"error": map[string]any{
					"code":    -32000,
					"message": err.Error(),
				},
			})
			return 0
		}
		writeFakeStdout(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"status":   "ok",
				"filePath": filepath.Join(codexHome, configFileName),
			},
		})
	default:
		writeFakeStdout(map[string]any{
			"id": req.ID,
			"error": map[string]any{
				"code":    -32601,
				"message": "unknown method " + req.Method,
			},
		})
	}
	return 0
}

func appendFakeRPCLog(method string) {
	logPath := os.Getenv(envFakeCodexRPCLog)
	if logPath == "" {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintln(f, method)
}

func writeFakeStdout(payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	_, _ = os.Stdout.Write(raw)
}

func fakeComputeHooksList(codexHome, canonHome string) []map[string]any {
	// Always include a project-scoped noise hook to verify setup/codex filters strictly to source == "user".
	result := []map[string]any{
		{
			"key":         "/some/project/.codex/hooks.json:session_start:0:0",
			"eventName":   "sessionStart",
			"handlerType": "command",
			"command":     "/usr/local/bin/subfleet hook codex session-start --managed-by-hooks",
			"sourcePath":  "/some/project/.codex/hooks.json",
			"source":      "project",
			"enabled":     true,
			"currentHash": "sha256:projectnoise",
			"trustStatus": "untrusted",
		},
	}

	hooksPath := filepath.Join(codexHome, hooksConfigFileName)
	rawHooks, err := os.ReadFile(hooksPath)
	if err != nil {
		return result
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
		return result
	}

	cfgSnap, _ := readCodexConfig(filepath.Join(codexHome, configFileName))
	canonHooksPath := filepath.Join(canonHome, hooksConfigFileName)

	eventOrder := []struct {
		jsonKey   string
		eventName string
		snakeName string
	}{
		{"SessionStart", "sessionStart", "session_start"},
		{"PostToolUse", "postToolUse", "post_tool_use"},
		{"PreToolUse", "preToolUse", "pre_tool_use"},
	}

	for _, ev := range eventOrder {
		groups := hooksDoc.Hooks[ev.jsonKey]
		for gIdx, group := range groups {
			for hIdx, handler := range group.Hooks {
				key := fmt.Sprintf("%s:%s:%d:%d", canonHooksPath, ev.snakeName, gIdx, hIdx)
				hash := fakeHookHash(ev.snakeName, group.Matcher, handler.Command)
				trustStatus := "untrusted"
				enabled := true
				if st, ok := cfgSnap.hooksState[key]; ok {
					enabled = st.Enabled
					if st.TrustedHash == hash {
						trustStatus = "trusted"
					} else {
						trustStatus = "modified"
					}
				}
				result = append(result, map[string]any{
					"key":         key,
					"eventName":   ev.eventName,
					"handlerType": handler.Type,
					"command":     handler.Command,
					"sourcePath":  canonHooksPath,
					"source":      "user",
					"enabled":     enabled,
					"currentHash": hash,
					"trustStatus": trustStatus,
				})
			}
		}
	}
	return result
}

func fakeHookHash(snakeEvent, matcher, command string) string {
	sum := sha256.Sum256([]byte(snakeEvent + "|" + matcher + "|" + command))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func fakeApplyBatchWrite(codexHome string, rawParams jsontext.Value) error {
	var params struct {
		Edits []struct {
			KeyPath       string         `json:"keyPath"`
			MergeStrategy string         `json:"mergeStrategy"`
			Value         jsontext.Value `json:"value"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return err
	}

	cfgPath := filepath.Join(codexHome, configFileName)
	var (
		leadingComments []string
		doc             = make(map[string]any)
	)
	if raw, err := os.ReadFile(cfgPath); err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "#") {
				leadingComments = append(leadingComments, line)
			}
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if unmarshalErr := toml.Unmarshal(raw, &doc); unmarshalErr != nil {
				return unmarshalErr
			}
		}
	}

	for _, edit := range params.Edits {
		if err := fakeApplySingleEdit(doc, edit.KeyPath, edit.Value); err != nil {
			return err
		}
	}

	encoded, err := toml.Marshal(doc)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	for _, comment := range leadingComments {
		out.WriteString(comment)
		out.WriteByte('\n')
	}
	out.Write(encoded)
	return os.WriteFile(cfgPath, out.Bytes(), 0o600)
}

func fakeApplySingleEdit(doc map[string]any, keyPath string, rawValue jsontext.Value) error {
	trimmed := bytes.TrimSpace(rawValue)
	isNull := len(trimmed) == 0 || string(trimmed) == "null"
	switch {
	case keyPath == mcpServerSubfleetKeyPath:
		return fakeApplyMCPEdit(doc, isNull, rawValue)
	case strings.HasPrefix(keyPath, hooksStateKeyPrefix):
		quoted := strings.TrimPrefix(keyPath, hooksStateKeyPrefix)
		return fakeApplyHooksStateEdit(doc, keyPath, quoted, isNull, rawValue)
	default:
		return fmt.Errorf("unsupported fake keyPath %q", keyPath)
	}
}

func fakeApplyMCPEdit(doc map[string]any, isNull bool, rawValue jsontext.Value) error {
	if isNull {
		if servers, ok := doc[mcpServersTableKey].(map[string]any); ok {
			delete(servers, subfleetServerKey)
			if len(servers) == 0 {
				delete(doc, mcpServersTableKey)
			}
		}
		return nil
	}
	var val map[string]any
	if err := json.Unmarshal(rawValue, &val); err != nil {
		return err
	}
	servers, _ := doc[mcpServersTableKey].(map[string]any)
	if servers == nil {
		servers = make(map[string]any)
		doc[mcpServersTableKey] = servers
	}
	servers[subfleetServerKey] = val
	return nil
}

func fakeApplyHooksStateEdit(
	doc map[string]any,
	keyPath, quoted string,
	isNull bool,
	rawValue jsontext.Value,
) error {
	key, err := strconv.Unquote(quoted)
	if err != nil {
		return fmt.Errorf("invalid hooks.state keyPath %q: %w", keyPath, err)
	}
	if isNull {
		deleteFakeHooksStateKey(doc, key)
		return nil
	}
	var val map[string]any
	if unmarshalErr := json.Unmarshal(rawValue, &val); unmarshalErr != nil {
		return unmarshalErr
	}
	hooksTbl, _ := doc[hooksRootKey].(map[string]any)
	if hooksTbl == nil {
		hooksTbl = make(map[string]any)
		doc[hooksRootKey] = hooksTbl
	}
	stateTbl, _ := hooksTbl[hooksStateTableKey].(map[string]any)
	if stateTbl == nil {
		stateTbl = make(map[string]any)
		hooksTbl[hooksStateTableKey] = stateTbl
	}
	stateTbl[key] = val
	return nil
}

func deleteFakeHooksStateKey(doc map[string]any, key string) {
	hooksTbl, ok := doc[hooksRootKey].(map[string]any)
	if !ok {
		return
	}
	stateTbl, ok := hooksTbl[hooksStateTableKey].(map[string]any)
	if !ok {
		return
	}
	delete(stateTbl, key)
	if len(stateTbl) == 0 {
		delete(hooksTbl, hooksStateTableKey)
	}
	if len(hooksTbl) == 0 {
		delete(doc, hooksRootKey)
	}
}

func countRPCCalls(t *testing.T, logPath, method string) int {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	count := 0
	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.TrimSpace(line) == method {
			count++
		}
	}
	return count
}

// TestCodexSetupInstallIdempotentAndPreservesExisting verifies clean install, preservation, and byte-identical re-run.
func TestCodexSetupInstallIdempotentAndPreservesExisting(t *testing.T) {
	t.Parallel()

	// Arrange existing config.toml with comments/unrelated tables and hooks.json with third-party hooks.
	cfgDir := t.TempDir()
	rpcLog := filepath.Join(t.TempDir(), "rpc.log")
	shim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    rpcLog,
		forbiddenHome: "",
		failWrite:     false,
	})
	adapter := newWithBinary(shim)
	binPath := "/usr/local/bin/subfleet"

	existingConfig := `# User Codex config comment
model = "gpt-5"

[projects."/work"]
trust_level = "trusted"
`
	existingHooks := `{
  "extraTop": "preserve",
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "echo existing-session", "timeout": 5}]}
    ]
  }
}
`
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(existingConfig), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, hooksConfigFileName), []byte(existingHooks), 0o600))

	clientRaw, err := NewConfigDecoder().DecodeClient(fieldsFromYAMLIntegration(t, `
sandbox_mode: workspace-write
approval_policy: on-request
web_search: cached
shell_tool: false
`))
	require.NoError(t, err)

	opts := setup.Options{
		BinaryPath: binPath,
		ConfigDir:  cfgDir,
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setup.OrchestratorAgent{
			Name:            "subfleet",
			HasInstructions: true,
			Body:            "Orchestrate \"carefully\" with C:\\path.\nSecond line.",
			ClientSettings:  mo.Some(clientRaw),
		}),
	}

	// Act: first install.
	var out bytes.Buffer
	require.NoError(t, adapter.Setup(t.Context(), opts, &out))

	// Assert actions, preserved comments/tables, trusted Subfleet hooks, and valid profile TOML.
	cfgPath := filepath.Join(cfgDir, configFileName)
	hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
	profPath := filepath.Join(cfgDir, "subfleet.config.toml")
	require.Contains(t, out.String(), "update: "+cfgPath+"\n")
	require.Contains(t, out.String(), "update: "+hooksPath+"\n")
	require.Contains(t, out.String(), "create: "+profPath+"\n")
	require.Equal(t, 1, countRPCCalls(t, rpcLog, "config/batchWrite"))

	cfgBytes1, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.Contains(t, string(cfgBytes1), "# User Codex config comment")
	snap, err := readCodexConfig(cfgPath)
	require.NoError(t, err)
	require.True(t, snap.matchesDesiredMCP(buildDesiredMCPConfig(binPath)))
	require.Len(t, snap.hooksState, 2)
	for key, st := range snap.hooksState {
		require.NotContains(t, key, "/some/project/.codex/hooks.json", "project hook noise must be filtered out")
		require.True(t, st.Enabled)
		require.NotEmpty(t, st.TrustedHash)
	}

	hooksBytes1, err := os.ReadFile(hooksPath)
	require.NoError(t, err)
	require.Contains(t, string(hooksBytes1), `"extraTop": "preserve"`)
	require.Contains(t, string(hooksBytes1), `"echo existing-session"`)
	require.Contains(t, string(hooksBytes1), `"additionalContextLimit": 0`)
	require.Contains(t, string(hooksBytes1), `"matcher": "^mcp__subfleet__"`)

	profBytes1, err := os.ReadFile(profPath)
	require.NoError(t, err)
	require.True(t, hasOwnershipMarker(profBytes1))
	var parsedProf map[string]any
	require.NoError(t, toml.Unmarshal(profBytes1, &parsedProf))
	require.Equal(t, "workspace-write", parsedProf["sandbox_mode"])
	require.Equal(t, "on-request", parsedProf["approval_policy"])
	require.Equal(t, "cached", parsedProf["web_search"])
	require.Equal(t, "Orchestrate \"carefully\" with C:\\path.\nSecond line.", parsedProf["developer_instructions"])
	require.Equal(t, false, parsedProf["agents"].(map[string]any)["enabled"])
	require.Equal(t, false, parsedProf["features"].(map[string]any)["shell_tool"])

	// Act: second install (idempotent re-run).
	out.Reset()
	require.NoError(t, adapter.Setup(t.Context(), opts, &out))

	// Assert all three files report unchanged, files are byte-identical, and zero extra batchWrite calls occurred.
	require.Contains(t, out.String(), "unchanged: "+cfgPath+"\n")
	require.Contains(t, out.String(), "unchanged: "+hooksPath+"\n")
	require.Contains(t, out.String(), "unchanged: "+profPath+"\n")
	require.Equal(t, 1, countRPCCalls(t, rpcLog, "config/batchWrite"))

	cfgBytes2, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	hooksBytes2, err := os.ReadFile(hooksPath)
	require.NoError(t, err)
	profBytes2, err := os.ReadFile(profPath)
	require.NoError(t, err)
	require.Equal(t, cfgBytes1, cfgBytes2)
	require.Equal(t, hooksBytes1, hooksBytes2)
	require.Equal(t, profBytes1, profBytes2)
}

// TestCodexSetupDryRunNeverTouchesConfigDir verifies --dry-run on missing and existing dirs without mutating configDir.
func TestCodexSetupDryRunNeverTouchesConfigDir(t *testing.T) {
	t.Parallel()

	// Arrange a non-existent configDir marked forbidden for the fake codex app-server.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist-codex")
	rpcLog := filepath.Join(t.TempDir(), "rpc-dry.log")
	dryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    rpcLog,
		forbiddenHome: missingDir,
		failWrite:     false,
	})
	dryAdapter := newWithBinary(dryShim)
	binPath := "/usr/local/bin/subfleet"

	// Act: run --dry-run against non-existent configDir.
	var out bytes.Buffer
	require.NoError(t, dryAdapter.Setup(t.Context(), setup.Options{
		BinaryPath:        binPath,
		ConfigDir:         missingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))

	// Assert planned creations reported, zero batchWrite calls, and missingDir still does not exist.
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, hooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, rpcLog, "config/batchWrite"))
	_, statErr := os.Stat(missingDir)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Arrange an installed existing configDir, then forbid fake codex from accessing it during dry-run.
	existingDir := t.TempDir()
	realShim := makeFakeCodexShim(t, fakeCodexOpts{})
	require.NoError(t, newWithBinary(realShim).Setup(t.Context(), setup.Options{
		BinaryPath:        binPath,
		ConfigDir:         existingDir,
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &bytes.Buffer{}))

	existingDryLog := filepath.Join(t.TempDir(), "rpc-existing-dry.log")
	existingDryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    existingDryLog,
		forbiddenHome: existingDir,
		failWrite:     false,
	})

	// Act: dry-run against already-installed existingDir with same binary reports unchanged.
	out.Reset()
	require.NoError(t, newWithBinary(existingDryShim).Setup(t.Context(), setup.Options{
		BinaryPath:        binPath,
		ConfigDir:         existingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, hooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, existingDryLog, "config/batchWrite"))

	// Act: dry-run with a new binary path reports update without touching files.
	out.Reset()
	require.NoError(t, newWithBinary(existingDryShim).Setup(t.Context(), setup.Options{
		BinaryPath:        "/opt/upgraded/subfleet",
		ConfigDir:         existingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "update: "+filepath.Join(existingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "update: "+filepath.Join(existingDir, hooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, existingDryLog, "config/batchWrite"))
}

// TestCodexSetupUninstallReKeyCollisionAndShortCircuit verifies uninstall, re-keying, restore, and short-circuit.
func TestCodexSetupUninstallReKeyCollisionAndShortCircuit(t *testing.T) {
	t.Parallel()

	// Arrange configDir with Subfleet at index 0 followed by third-party A (enabled) and B (disabled),
	// plus two managed profiles (current + renamed) and one foreign *.config.toml.
	cfgDir := t.TempDir()
	canonDir := evalSymlinksOrClean(cfgDir)
	canonHooks := filepath.Join(canonDir, hooksConfigFileName)
	binPath := "/usr/local/bin/subfleet"

	hooksJSON := fmt.Sprintf(`{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "%s hook codex session-start --managed-by-hooks",
        "timeout": 10,
        "additionalContextLimit": 0
      }]},
      {"hooks": [{"type": "command", "command": "echo third-party-A", "timeout": 5}]},
      {"hooks": [{"type": "command", "command": "echo third-party-B", "timeout": 5}]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "%s hook codex post-tool", "timeout": 10}]
      }
    ]
  }
}
`, binPath, binPath)
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, hooksConfigFileName), []byte(hooksJSON), 0o600))

	hashSubSS := fakeHookHash("session_start", "", binPath+" hook codex session-start --managed-by-hooks")
	hashA := fakeHookHash("session_start", "", "echo third-party-A")
	hashB := fakeHookHash("session_start", "", "echo third-party-B")
	hashSubPT := fakeHookHash("post_tool_use", "^mcp__subfleet__", binPath+" hook codex post-tool")

	k0 := canonHooks + ":session_start:0:0"
	k1 := canonHooks + ":session_start:1:0"
	k2 := canonHooks + ":session_start:2:0"
	kPT := canonHooks + ":post_tool_use:0:0"

	configTOML := fmt.Sprintf(`# Keep this comment
model = "gpt-5"

[mcp_servers.subfleet]
command = %q
args = ["mcp", "--managed-by-hooks"]
env_vars = ["SUBFLEET_SESSION_ID"]
tool_timeout_sec = 3600

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = false
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q
`, binPath, k0, hashSubSS, k1, hashA, k2, hashB, kPT, hashSubPT)
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(configTOML), 0o600))

	managed1 := filepath.Join(cfgDir, "subfleet.config.toml")
	managed2 := filepath.Join(cfgDir, "renamed-old.config.toml")
	foreignProf := filepath.Join(cfgDir, "custom.config.toml")
	require.NoError(t, os.WriteFile(managed1, []byte(profileOwnershipMarker+"\n[agents]\nenabled = false\n"), 0o600))
	require.NoError(t, os.WriteFile(managed2, []byte(profileOwnershipMarker+"\n[agents]\nenabled = false\n"), 0o600))
	require.NoError(t, os.WriteFile(foreignProf, []byte("# User custom profile\nmodel = \"gpt-5\"\n"), 0o600))

	// Act & Assert --uninstall --dry-run never touches configDir.
	dryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    "",
		forbiddenHome: cfgDir,
		failWrite:     false,
	})
	var out bytes.Buffer
	require.NoError(t, newWithBinary(dryShim).Setup(t.Context(), setup.Options{
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            true,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, hooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "remove: "+managed1+" (dry-run)\n")
	require.Contains(t, out.String(), "remove: "+managed2+" (dry-run)\n")
	require.NotContains(t, out.String(), foreignProf)

	// Act & Assert best-effort hooks.json restore when config/batchWrite fails during uninstall.
	failShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    "",
		forbiddenHome: "",
		failWrite:     true,
	})
	err := newWithBinary(failShim).Setup(t.Context(), setup.Options{
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &bytes.Buffer{})
	require.ErrorContains(t, err, "simulated batchWrite failure")
	restoredHooks, err := os.ReadFile(filepath.Join(cfgDir, hooksConfigFileName))
	require.NoError(t, err)
	require.True(t, bytes.Equal([]byte(hooksJSON), restoredHooks))
	_, statErr := os.Stat(managed1)
	require.NoError(t, statErr, "managed profile must remain intact when batchWrite fails")

	// Act: real uninstall succeeds, re-keys A (k1->k0) and B (k2->k1), deletes k2 and kPT, removes managed profiles.
	realShim := makeFakeCodexShim(t, fakeCodexOpts{})
	out.Reset()
	require.NoError(t, newWithBinary(realShim).Setup(t.Context(), setup.Options{
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))

	// Assert config.toml has no mcp_servers.subfleet, comment preserved, A at k0 (enabled=true), B at k1 (enabled=false).
	finalCfgRaw, err := os.ReadFile(filepath.Join(cfgDir, configFileName))
	require.NoError(t, err)
	require.Contains(t, string(finalCfgRaw), "# Keep this comment")
	snap, err := readCodexConfig(filepath.Join(cfgDir, configFileName))
	require.NoError(t, err)
	require.False(t, snap.hasMCP)
	require.Len(t, snap.hooksState, 2)
	require.True(t, snap.hooksState[k0].Enabled)
	require.Equal(t, hashA, snap.hooksState[k0].TrustedHash)
	require.False(t, snap.hooksState[k1].Enabled)
	require.Equal(t, hashB, snap.hooksState[k1].TrustedHash)
	require.NotContains(t, snap.hooksState, k2)
	require.NotContains(t, snap.hooksState, kPT)

	// Assert managed profiles were removed and foreign profile was preserved.
	_, err = os.Stat(managed1)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(managed2)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(foreignProf)
	require.NoError(t, err)

	// Act & Assert short-circuit when already clean AND when configDir does not exist (using invalid codex binary).
	deadAdapter := newWithBinary("/nonexistent/codex-must-not-run")
	out.Reset()
	require.NoError(t, deadAdapter.Setup(t.Context(), setup.Options{
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, configFileName)+"\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, hooksConfigFileName)+"\n")

	missingDir := filepath.Join(t.TempDir(), "absent-codex")
	out.Reset()
	require.NoError(t, deadAdapter.Setup(t.Context(), setup.Options{
		BinaryPath:        "",
		ConfigDir:         missingDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(missingDir, configFileName)+"\n")
}

// TestCodexSetupPreflightProtection verifies foreign profiles, symlinks, and invalid names fail before touching files.
func TestCodexSetupPreflightProtection(t *testing.T) {
	t.Parallel()

	// Use an invalid codex binary to prove pre-flight rejects locally before spawning codex app-server.
	deadAdapter := newWithBinary("/nonexistent/codex-must-not-run")
	binPath := "/usr/local/bin/subfleet"

	t.Run("foreign profile without ownership marker fails install and uninstall", func(t *testing.T) {
		t.Parallel()

		cfgDir := t.TempDir()
		foreignPath := filepath.Join(cfgDir, "subfleet.config.toml")
		require.NoError(t, os.WriteFile(foreignPath, []byte("model = \"gpt-5\"\n"), 0o600))

		for _, dryRun := range []bool{true, false} {
			err := deadAdapter.Setup(t.Context(), setup.Options{
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            dryRun,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, foreignPath)

			err = deadAdapter.Setup(t.Context(), setup.Options{
				BinaryPath:        "",
				ConfigDir:         cfgDir,
				DryRun:            dryRun,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, foreignPath)
		}

		// Assert config.toml and hooks.json were never created.
		_, err := os.Stat(filepath.Join(cfgDir, configFileName))
		require.ErrorIs(t, err, os.ErrNotExist)
		_, err = os.Stat(filepath.Join(cfgDir, hooksConfigFileName))
		require.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("symlink profile target fails pre-flight", func(t *testing.T) {
		t.Parallel()

		cfgDir := t.TempDir()
		target := filepath.Join(t.TempDir(), "real.toml")
		require.NoError(t, os.WriteFile(target, []byte(profileOwnershipMarker+"\n[agents]\nenabled = false\n"), 0o600))
		linkPath := filepath.Join(cfgDir, "subfleet.config.toml")
		require.NoError(t, os.Symlink(target, linkPath))

		err := deadAdapter.Setup(t.Context(), setup.Options{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "not a regular file")
	})

	t.Run("invalid codex profile name fails pre-flight in dry-run and real mode", func(t *testing.T) {
		t.Parallel()

		cfgDir := t.TempDir()
		for _, dryRun := range []bool{true, false} {
			err := deadAdapter.Setup(t.Context(), setup.Options{
				BinaryPath: binPath,
				ConfigDir:  cfgDir,
				DryRun:     dryRun,
				Uninstall:  false,
				OrchestratorAgent: mo.Some(setup.OrchestratorAgent{
					Name:            "my.agent",
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.None[[]byte](),
				}),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, "my.agent")
		}
	})
}

// TestResolveConfigDirPrecedence verifies --config-dir, $CODEX_HOME, and ~/.codex resolution with ~/ expansion.
func TestResolveConfigDirPrecedence(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	// Arrange $CODEX_HOME with ~/ prefix.
	t.Setenv(codexHomeEnvVar, "~/custom-codex")

	// Act & Assert explicit --config-dir overrides $CODEX_HOME and expands ~/.
	got, err := resolveConfigDir("~/override-codex")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "override-codex"), got)

	// Act & Assert $CODEX_HOME is used when --config-dir is empty.
	got, err = resolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "custom-codex"), got)

	// Act & Assert ~/.codex is used when both --config-dir and $CODEX_HOME are empty.
	t.Setenv(codexHomeEnvVar, "")
	got, err = resolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, defaultConfigRelDir), got)

	// Act & Assert bare "~" expands to home directory.
	got, err = resolveConfigDir("~")
	require.NoError(t, err)
	require.Equal(t, home, got)
}

// TestCodexSetupEdgeCases verifies duplicate collapse, hooks-only uninstall dry-run, profile-only uninstall, & errors.
func TestCodexSetupEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run(
		"install collapses duplicate subfleet hooks and cleans stale hooks.state in dry-run and real run",
		func(t *testing.T) {
			t.Parallel()

			// Arrange configDir with duplicate Subfleet SessionStart entries both trusted in config.toml.
			cfgDir := t.TempDir()
			canonHooks := filepath.Join(evalSymlinksOrClean(cfgDir), hooksConfigFileName)
			binPath := "/usr/local/bin/subfleet"
			dupHooks := fmt.Sprintf(`{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "%s hook codex session-start --managed-by-hooks",
        "timeout": 10,
        "additionalContextLimit": 0
      }]},
      {"hooks": [{
        "type": "command",
        "command": "/old/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "%s hook codex post-tool", "timeout": 10}]
      }
    ]
  }
}
`, binPath, binPath)
			require.NoError(t, os.WriteFile(filepath.Join(cfgDir, hooksConfigFileName), []byte(dupHooks), 0o600))

			k0 := canonHooks + ":session_start:0:0"
			kDup := canonHooks + ":session_start:1:0"
			kPT := canonHooks + ":post_tool_use:0:0"
			h0 := fakeHookHash("session_start", "", binPath+" hook codex session-start --managed-by-hooks")
			hDup := fakeHookHash("session_start", "", "/old/subfleet hook codex session-start --managed-by-hooks")
			hPT := fakeHookHash("post_tool_use", "^mcp__subfleet__", binPath+" hook codex post-tool")
			cfgTOML := fmt.Sprintf(`[mcp_servers.subfleet]
command = %q
args = ["mcp", "--managed-by-hooks"]
env_vars = ["SUBFLEET_SESSION_ID"]
tool_timeout_sec = 3600

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q
`, binPath, k0, h0, kDup, hDup, kPT, hPT)
			require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(cfgTOML), 0o600))

			shim := makeFakeCodexShim(t, fakeCodexOpts{})
			adapter := newWithBinary(shim)

			// Act: dry-run detects stale key cleanup without touching configDir.
			var dryOut bytes.Buffer
			require.NoError(t, adapter.Setup(t.Context(), setup.Options{
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            true,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
			}, &dryOut))
			require.Contains(t, dryOut.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")

			// Act: real install collapses duplicate hook and deletes stale kDup from config.toml.
			require.NoError(t, adapter.Setup(t.Context(), setup.Options{
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
			}, &bytes.Buffer{}))

			snap, err := readCodexConfig(filepath.Join(cfgDir, configFileName))
			require.NoError(t, err)
			require.Contains(t, snap.hooksState, k0)
			require.Contains(t, snap.hooksState, kPT)
			require.NotContains(t, snap.hooksState, kDup)
		},
	)

	t.Run("uninstall dry-run checks hooks.state when mcp_servers.subfleet is absent", func(t *testing.T) {
		t.Parallel()

		// Arrange configDir with hooks.json and [hooks.state] only (no mcp_servers.subfleet, no profile).
		cfgDir := t.TempDir()
		canonHooks := filepath.Join(evalSymlinksOrClean(cfgDir), hooksConfigFileName)
		hooksJSON := `{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "/bin/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]}
    ]
  }
}
`
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, hooksConfigFileName), []byte(hooksJSON), 0o600))
		k0 := canonHooks + ":session_start:0:0"
		cfgTOML := fmt.Sprintf("[hooks.state.%q]\nenabled = true\ntrusted_hash = \"sha256:abc\"\n", k0)
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(cfgTOML), 0o600))

		dryShim := makeFakeCodexShim(t, fakeCodexOpts{
			rpcLogPath:    "",
			forbiddenHome: cfgDir,
			failWrite:     false,
		})
		var out bytes.Buffer
		require.NoError(t, newWithBinary(dryShim).Setup(t.Context(), setup.Options{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &out))

		// Assert dry-run detects config.toml update via hooks.state inspection and unchanged profile target.
		require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")
		require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, hooksConfigFileName)+" (dry-run)\n")
		require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, "subfleet.config.toml")+" (dry-run)\n")
	})

	t.Run(
		"uninstall removes hooks.json and profile without spawning codex when config.toml has no subfleet state",
		func(t *testing.T) {
			t.Parallel()

			// Arrange hooks.json and managed profile with no config.toml.
			cfgDir := t.TempDir()
			hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
			profPath := filepath.Join(cfgDir, "subfleet.config.toml")
			hooksContent := `{"hooks":{"PostToolUse":[{"matcher":"^mcp__subfleet__",` +
				`"hooks":[{"type":"command","command":"/bin/subfleet hook codex post-tool","timeout":10}]}]}}`
			require.NoError(t, os.WriteFile(hooksPath, []byte(hooksContent), 0o600))
			require.NoError(
				t,
				os.WriteFile(profPath, []byte(profileOwnershipMarker+"\n[agents]\nenabled = false\n"), 0o600),
			)

			// Act: uninstall succeeds even with invalid codex binary because config.toml needs zero RPC edits.
			var out bytes.Buffer
			require.NoError(t, newWithBinary("/nonexistent/codex").Setup(t.Context(), setup.Options{
				BinaryPath:        "",
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
			}, &out))
			require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, configFileName)+"\n")
			require.Contains(t, out.String(), "update: "+hooksPath+"\n")
			require.Contains(t, out.String(), "remove: "+profPath+"\n")
		},
	)

	t.Run("rejects empty binary path, invalid TOML, and invalid hooks JSON before spawning codex", func(t *testing.T) {
		t.Parallel()

		deadAdapter := newWithBinary("/nonexistent/codex")
		require.ErrorContains(t, deadAdapter.Setup(t.Context(), setup.Options{
			BinaryPath:        "",
			ConfigDir:         t.TempDir(),
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &bytes.Buffer{}), "binary path")

		badTOMLDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(badTOMLDir, configFileName), []byte("[[[broken toml"), 0o600))
		require.ErrorContains(t, deadAdapter.Setup(t.Context(), setup.Options{
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         badTOMLDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &bytes.Buffer{}), "parse TOML")

		badJSONDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(badJSONDir, hooksConfigFileName), []byte("{broken json"), 0o600))
		require.ErrorContains(t, deadAdapter.Setup(t.Context(), setup.Options{
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         badJSONDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &bytes.Buffer{}), "parse JSON")
	})

	t.Run("surfaces codex app-server stderr on premature EOF and handles empty config.toml", func(t *testing.T) {
		t.Parallel()

		// Arrange a fake codex binary that prints to stderr and exits immediately before responding.
		dir := t.TempDir()
		eofBin := filepath.Join(dir, "codex-eof")
		require.NoError(
			t,
			os.WriteFile(eofBin, []byte("#!/bin/sh\necho 'boom on stderr' >&2\nexit 1\n"), 0o700),
		)

		cfgDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte("   \n"), 0o600))

		// Act & Assert initialize fails with stderr included in the error message.
		err := newWithBinary(eofBin).Setup(t.Context(), setup.Options{
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "boom on stderr")
	})
}

func fieldsFromYAMLIntegration(t *testing.T, raw string) fields.Fields {
	t.Helper()
	var doc map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(raw), &doc))
	return fields.New(t.TempDir(), doc)
}
