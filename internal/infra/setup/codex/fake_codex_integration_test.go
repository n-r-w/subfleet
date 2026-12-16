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

	"github.com/n-r-w/subfleet/internal/config/env"
	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
	infracodex "github.com/n-r-w/subfleet/internal/infra/codex"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	envWantFakeCodex             = "GO_WANT_FAKE_CODEX"
	envFakeCodexRPCLog           = "FAKE_CODEX_RPC_LOG"
	envFakeCodexForbidden        = "FAKE_CODEX_FORBIDDEN_HOME"
	envFakeCodexFailWrite        = "FAKE_CODEX_FAIL_BATCH_WRITE"
	testHooksConfigFileName      = "hooks.json"
	testIntegrationProfileMarker = "# managed by subfleet setup; do not edit manually"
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

func newTestCodexController(codexBinary string) *setupctrl.Service {
	installer := codexuc.New(NewStore(""), newAppServerWithBinary(codexBinary), codexuc.ClientSpec{
		ClientName:        infracodex.ClientName,
		EventSessionStart: infracodex.EventSessionStart,
		EventPostTool:     infracodex.EventPostTool,
		SessionIDEnv:      env.SessionIDEnv,
	})
	return setupctrl.New(setupuc.New(nil, installer))
}

func hasTestProfileOwnershipMarker(content []byte) bool {
	firstLine, _, _ := strings.Cut(string(content), "\n")
	return strings.TrimSuffix(firstLine, "\r") == testIntegrationProfileMarker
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
		script.WriteString("export " + envFakeCodexRPCLog + "=" + infrasetup.ShellQuoteCommand(opts.rpcLogPath) + "\n")
	}
	if opts.forbiddenHome != "" {
		script.WriteString(
			"export " + envFakeCodexForbidden + "=" + infrasetup.ShellQuoteCommand(opts.forbiddenHome) + "\n",
		)
	}
	if opts.failWrite {
		script.WriteString("export " + envFakeCodexFailWrite + "=1\n")
	}
	script.WriteString("exec " + infrasetup.ShellQuoteCommand(exe) + " -test.run=^TestHelperFakeCodex$ -- \"$@\"\n")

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

	hooksPath := filepath.Join(codexHome, testHooksConfigFileName)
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

	cfgSnap, _ := NewStore("").ReadConfigSnapshot(
		filepath.Join(codexHome, configFileName),
		mo.None[codexuc.MCPServerSpec](),
	)
	canonHooksPath := filepath.Join(canonHome, testHooksConfigFileName)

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
				if st, ok := cfgSnap.HooksState[key]; ok {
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
