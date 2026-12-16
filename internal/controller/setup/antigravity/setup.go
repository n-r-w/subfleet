package antigravity

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	aghook "github.com/n-r-w/subfleet/internal/controller/hook/antigravity"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const (
	// defaultConfigRelDir is Antigravity's default configuration directory under the user's home.
	defaultConfigRelDir = ".gemini/config"

	// mcpConfigFileName stores Antigravity MCP server registrations.
	mcpConfigFileName = "mcp_config.json"

	// hooksConfigFileName stores Antigravity lifecycle hook groups.
	hooksConfigFileName = "hooks.json"

	// mcpServersKey is the top-level map of MCP servers in mcp_config.json.
	mcpServersKey = "mcpServers"

	// mcpCommandArg starts Subfleet's stdio MCP bridge.
	mcpCommandArg = "mcp"

	// managedByHooksFlag hides discovery tools from tools/list and omits them from hook rules.
	managedByHooksFlag = "--managed-by-hooks"

	// mcpTimeoutDisabled prevents Antigravity from timing out long subagent waits.
	mcpTimeoutDisabled = -1

	// backgroundAlways configures subagent_wait to run asynchronously in Antigravity.
	backgroundAlways = "always"

	// subagentWaitTool is the MCP tool configured to run in background mode.
	subagentWaitTool = "subagent_wait"

	// hookCommandType is Antigravity's shell command hook type.
	hookCommandType = "command"

	// hookTimeoutSeconds bounds hook execution in Antigravity.
	hookTimeoutSeconds = 10

	// postToolMatcher matches eager and lazy Subfleet MCP tool invocations.
	postToolMatcher = "mcp_subfleet_.*|call_mcp_tool"

	// hookSubcommandFormat builds a shell command invoking a Subfleet Antigravity hook.
	hookSubcommandFormat = "%s hook " + aghook.ClientName + " %s"

	// hookManagedSubcommandFormat builds a shell command invoking a hook with --managed-by-hooks.
	hookManagedSubcommandFormat = "%s hook " + aghook.ClientName + " %s " + managedByHooksFlag

	// jsonIndent formats generated JSON files with two-space indentation.
	jsonIndent = "  "

	// configDirPerm creates missing Antigravity config directories for the current user.
	configDirPerm os.FileMode = 0o750

	// configFilePerm preserves owner-writable permissions for updated config files.
	configFilePerm os.FileMode = 0o600

	// tempFilePattern creates same-directory temp files for atomic config replacement.
	tempFilePattern = ".subfleet-setup-*.tmp"

	// Setup action labels reported in output and dry-run previews.
	actionCreate    = "create"
	actionUpdate    = "update"
	actionRemove    = "remove"
	actionUnchanged = "unchanged"
	dryRunSuffix    = " (dry-run)"
)

// mcpServerEntry represents the mcpServers.subfleet entry in Antigravity's mcp_config.json.
type mcpServerEntry struct {
	Command        string                    `json:"command"`
	Args           []string                  `json:"args"`
	TimeoutSeconds int                       `json:"timeoutSeconds"`
	Tools          map[string]toolAnnotation `json:"tools"`
}

// toolAnnotation configures Antigravity's eager/background behavior for one MCP tool.
type toolAnnotation struct {
	Eager      bool   `json:"eager"`
	Background string `json:"background,omitempty"`
}

// hookGroupEntry represents the top-level "subfleet" group in Antigravity's hooks.json.
type hookGroupEntry struct {
	SessionStart  []commandHookEntry `json:"SessionStart"`
	PostToolUse   []matcherHookEntry `json:"PostToolUse"`
	PreInvocation []commandHookEntry `json:"PreInvocation"`
}

// matcherHookEntry binds a tool matcher to one or more command hooks.
type matcherHookEntry struct {
	Matcher string             `json:"matcher"`
	Hooks   []commandHookEntry `json:"hooks"`
}

// commandHookEntry represents one shell command hook in Antigravity's hooks.json.
type commandHookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// runSetup applies or removes Subfleet entries in Antigravity's mcp_config.json and hooks.json.
func runSetup(ctx context.Context, opts setup.Options, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	configDir, err := resolveConfigDir(opts.ConfigDir)
	if err != nil {
		return err
	}
	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	hooksPath := filepath.Join(configDir, hooksConfigFileName)

	if opts.Uninstall {
		agentPlan, planErr := prepareOrchestratorAgentUninstall(configDir, opts)
		if planErr != nil {
			return planErr
		}
		if uninstallErr := uninstallMCPConfig(mcpPath, opts.DryRun, out); uninstallErr != nil {
			return uninstallErr
		}
		if uninstallErr := uninstallHooksConfig(hooksPath, opts.DryRun, out); uninstallErr != nil {
			return uninstallErr
		}
		return applyOrchestratorAgentUninstall(agentPlan, opts.DryRun, out)
	}

	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return errors.New("subfleet binary path is required")
	}
	var (
		agentPlan  plannedAgentInstall
		hasAgentOp bool
	)
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		settings, settingsErr := decodeClientSettings(agent.ClientSettings)
		if settingsErr != nil {
			return settingsErr
		}
		if shouldMaterializeOrchestratorAgent(agent, settings) {
			plan, planErr := prepareOrchestratorAgentInstall(configDir, agent, settings)
			if planErr != nil {
				return planErr
			}
			agentPlan = plan
			hasAgentOp = true
		}
	}
	if setupErr := setupMCPConfig(mcpPath, binaryPath, opts.DryRun, out); setupErr != nil {
		return setupErr
	}
	if setupErr := setupHooksConfig(hooksPath, binaryPath, opts.DryRun, out); setupErr != nil {
		return setupErr
	}
	if hasAgentOp {
		return commitConfigFile(
			agentPlan.path,
			agentPlan.original,
			agentPlan.rendered,
			agentPlan.existed,
			opts.DryRun,
			out,
		)
	}
	return nil
}

// resolveConfigDir expands the explicit override or defaults to ~/.gemini/config.
func resolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		if rel, ok := strings.CutPrefix(trimmed, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("resolve home directory: %w", err)
			}
			return filepath.Join(home, rel), nil
		}
		return filepath.Clean(trimmed), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigRelDir), nil
}

// setupMCPConfig idempotently sets mcpServers.subfleet while preserving all other keys.
func setupMCPConfig(path, binaryPath string, dryRun bool, out io.Writer) error {
	doc, original, existed, err := readJSONObject(path)
	if err != nil {
		return err
	}
	servers := make(map[string]jsontext.Value)
	if rawServers, ok := doc[mcpServersKey]; ok && len(rawServers) > 0 {
		if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
			return fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
		}
		if servers == nil {
			return fmt.Errorf("parse %s in %s: expected JSON object, got null", mcpServersKey, path)
		}
	}
	entryRaw, err := json.Marshal(buildMCPServerEntry(binaryPath), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode subfleet MCP entry: %w", err)
	}
	servers[aghook.SubfleetServerKey] = jsontext.Value(entryRaw)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return fmt.Errorf("format %s: %w", path, err)
	}
	return commitConfigFile(path, original, updated, existed, dryRun, out)
}

// uninstallMCPConfig removes only mcpServers.subfleet if present.
func uninstallMCPConfig(path string, dryRun bool, out io.Writer) error {
	doc, _, existed, err := readJSONObject(path)
	if err != nil {
		return err
	}
	if !existed {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	rawServers, ok := doc[mcpServersKey]
	if !ok || len(rawServers) == 0 {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	servers := make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
		return fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
	}
	if servers == nil {
		return fmt.Errorf("parse %s in %s: expected JSON object, got null", mcpServersKey, path)
	}
	if _, present := servers[aghook.SubfleetServerKey]; !present {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	delete(servers, aghook.SubfleetServerKey)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return fmt.Errorf("format %s: %w", path, err)
	}
	return commitRemoval(path, updated, dryRun, out)
}

// setupHooksConfig idempotently sets the top-level "subfleet" group while preserving all other hook groups.
func setupHooksConfig(path, binaryPath string, dryRun bool, out io.Writer) error {
	doc, original, existed, err := readJSONObject(path)
	if err != nil {
		return err
	}
	groupRaw, err := json.Marshal(buildHookGroupEntry(binaryPath), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode subfleet hooks entry: %w", err)
	}
	doc[aghook.SubfleetServerKey] = jsontext.Value(groupRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return fmt.Errorf("format %s: %w", path, err)
	}
	return commitConfigFile(path, original, updated, existed, dryRun, out)
}

// uninstallHooksConfig removes only the top-level "subfleet" group if present.
func uninstallHooksConfig(path string, dryRun bool, out io.Writer) error {
	doc, _, existed, err := readJSONObject(path)
	if err != nil {
		return err
	}
	if !existed {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	if _, present := doc[aghook.SubfleetServerKey]; !present {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	delete(doc, aghook.SubfleetServerKey)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return fmt.Errorf("format %s: %w", path, err)
	}
	return commitRemoval(path, updated, dryRun, out)
}

// buildMCPServerEntry constructs the Subfleet server definition with the 10 exposed eager tools.
func buildMCPServerEntry(binaryPath string) mcpServerEntry {
	exposedTools := []string{
		"subagent_start",
		"subagent_send",
		subagentWaitTool,
		"subagent_stop",
		"subagent_status",
		"workflow_activate",
		"workflow_find",
		"workflow_inspect",
		"workflow_transition",
		"workflow_exit",
	}
	tools := make(map[string]toolAnnotation, len(exposedTools))
	for _, name := range exposedTools {
		bg := ""
		if name == subagentWaitTool {
			bg = backgroundAlways
		}
		tools[name] = toolAnnotation{
			Eager:      true,
			Background: bg,
		}
	}
	return mcpServerEntry{
		Command:        binaryPath,
		Args:           []string{mcpCommandArg, managedByHooksFlag},
		TimeoutSeconds: mcpTimeoutDisabled,
		Tools:          tools,
	}
}

// buildHookGroupEntry constructs the three Subfleet hook registrations for Antigravity.
func buildHookGroupEntry(binaryPath string) hookGroupEntry {
	cmd := shellQuoteCommand(binaryPath)
	return hookGroupEntry{
		SessionStart: []commandHookEntry{
			{
				Type:    hookCommandType,
				Command: fmt.Sprintf(hookManagedSubcommandFormat, cmd, aghook.EventSessionStart),
				Timeout: hookTimeoutSeconds,
			},
		},
		PostToolUse: []matcherHookEntry{
			{
				Matcher: postToolMatcher,
				Hooks: []commandHookEntry{
					{
						Type:    hookCommandType,
						Command: fmt.Sprintf(hookSubcommandFormat, cmd, aghook.EventPostTool),
						Timeout: hookTimeoutSeconds,
					},
				},
			},
		},
		PreInvocation: []commandHookEntry{
			{
				Type:    hookCommandType,
				Command: fmt.Sprintf(hookManagedSubcommandFormat, cmd, aghook.EventPreInvocation),
				Timeout: hookTimeoutSeconds,
			},
		},
	}
}

// shellQuoteCommand quotes binaryPath only when it contains shell metacharacters or whitespace.
func shellQuoteCommand(binaryPath string) string {
	if !strings.ContainsAny(binaryPath, " \t\n'\"\\$`!&;|<>()?*[]{}~#") {
		return binaryPath
	}
	return "'" + strings.ReplaceAll(binaryPath, "'", `'\''`) + "'"
}

// readJSONObject loads a top-level JSON object file, or returns an empty map when absent.
func readJSONObject(path string) (doc map[string]jsontext.Value, raw []byte, existed bool, err error) {
	//nolint:gosec // path is derived from the user-configured or default Antigravity config directory.
	raw, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]jsontext.Value), nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]jsontext.Value), raw, true, nil
	}
	doc = make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(raw, &doc); unmarshalErr != nil {
		return nil, nil, true, fmt.Errorf("parse JSON object in %s: %w", path, unmarshalErr)
	}
	if doc == nil {
		return nil, nil, true, fmt.Errorf("parse JSON object in %s: expected JSON object, got null", path)
	}
	return doc, raw, true, nil
}

// marshalFormatted encodes a JSON object deterministically with two-space indentation and trailing newline.
func marshalFormatted(doc map[string]jsontext.Value) ([]byte, error) {
	data, err := json.Marshal(doc, json.Deterministic(true), jsontext.WithIndent(jsonIndent))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// commitConfigFile writes updated content if changed or prints the dry-run status.
func commitConfigFile(path string, original, updated []byte, existed, dryRun bool, out io.Writer) error {
	if existed && bytes.Equal(original, updated) {
		reportAction(out, path, actionUnchanged, dryRun)
		return nil
	}
	action := actionUpdate
	if !existed {
		action = actionCreate
	}
	if dryRun {
		reportAction(out, path, action, true)
		return nil
	}
	if err := atomicWriteFile(path, updated); err != nil {
		return err
	}
	reportAction(out, path, action, false)
	return nil
}

// commitRemoval writes updated content after removing the Subfleet key or prints the dry-run status.
func commitRemoval(path string, updated []byte, dryRun bool, out io.Writer) error {
	if dryRun {
		reportAction(out, path, actionRemove, true)
		return nil
	}
	if err := atomicWriteFile(path, updated); err != nil {
		return err
	}
	reportAction(out, path, actionRemove, false)
	return nil
}

// atomicWriteFile creates parent directories and replaces path via a same-directory temporary file.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, configDirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	perm := configFilePerm
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, tempFilePattern)
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if chmodErr := tmp.Chmod(perm); chmodErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, chmodErr)
	}
	if _, writeErr := tmp.Write(data); writeErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpPath, writeErr)
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, closeErr)
	}
	if renameErr := os.Rename(tmpPath, path); renameErr != nil {
		return fmt.Errorf("replace %s: %w", path, renameErr)
	}
	cleanup = false
	return nil
}

// reportAction writes one human-readable status line to out when provided.
func reportAction(out io.Writer, path, action string, dryRun bool) {
	if out == nil {
		return
	}
	suffix := ""
	if dryRun {
		suffix = dryRunSuffix
	}
	_, _ = fmt.Fprintf(out, "%s: %s%s\n", action, path, suffix)
}
