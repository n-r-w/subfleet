// Package antigravity implements filesystem, JSON, and agent-definition adapters for Antigravity setup.
package antigravity

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	infraag "github.com/n-r-w/subfleet/internal/infra/antigravity"
	agconfig "github.com/n-r-w/subfleet/internal/infra/antigravity/config"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	aguc "github.com/n-r-w/subfleet/internal/usecase/setup/antigravity"
)

const (
	// defaultConfigRelDir is Antigravity's default configuration directory under the user's home.
	defaultConfigRelDir = ".gemini/config"

	// mcpServersKey is the top-level map of MCP servers in mcp_config.json.
	mcpServersKey = "mcpServers"

	// hookCommandType is Antigravity's shell command hook type.
	hookCommandType = "command"

	// jsonIndent formats generated JSON files with two-space indentation.
	jsonIndent = "  "
)

// mcpServerEntry represents the mcpServers.subfleet entry in Antigravity's mcp_config.json.
type mcpServerEntry struct {
	// Command is the executable path used to launch the MCP server.
	Command string `json:"command"`
	// Args lists command-line arguments passed to Command.
	Args []string `json:"args"`
	// TimeoutSeconds sets Antigravity's per-call timeout (-1 disables it).
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Tools maps MCP tool names to their eager/background annotations.
	Tools map[string]toolAnnotation `json:"tools"`
}

// toolAnnotation configures Antigravity's eager/background behavior for one MCP tool.
type toolAnnotation struct {
	// Eager requests immediate tool loading instead of deferred discovery.
	Eager bool `json:"eager"`
	// Background configures background execution mode (for example, "always").
	Background string `json:"background,omitempty"`
}

// hookGroupEntry represents the top-level "subfleet" group in Antigravity's hooks.json.
type hookGroupEntry struct {
	// SessionStart lists command hooks invoked when a session begins.
	SessionStart []commandHookEntry `json:"SessionStart"`
	// PostToolUse lists matcher-scoped hooks invoked after tool calls.
	PostToolUse []matcherHookEntry `json:"PostToolUse"`
	// PreInvocation lists command hooks invoked before model invocations.
	PreInvocation []commandHookEntry `json:"PreInvocation"`
}

// matcherHookEntry binds a tool matcher to one or more command hooks.
type matcherHookEntry struct {
	// Matcher is the regex pattern selecting which tool calls trigger Hooks.
	Matcher string `json:"matcher"`
	// Hooks lists the command hook handlers executed on a matcher hit.
	Hooks []commandHookEntry `json:"hooks"`
}

// commandHookEntry represents one shell command hook in Antigravity's hooks.json.
type commandHookEntry struct {
	// Type identifies the hook handler kind (always "command").
	Type string `json:"type"`
	// Command is the shell command string executed for the hook.
	Command string `json:"command"`
	// Timeout is the maximum execution time in seconds.
	Timeout int `json:"timeout"`
}

// Store implements Antigravity filesystem, JSON, and frontmatter operations for setup.
type Store struct{}

var _ aguc.Store = (*Store)(nil)

// NewStore constructs a stateless Antigravity setup store adapter.
func NewStore() *Store {
	return &Store{}
}

// ResolveConfigDir expands the explicit override or defaults to ~/.gemini/config.
func (*Store) ResolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return infrasetup.ExpandHomePath(trimmed)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigRelDir), nil
}

// DecodeSettings unmarshals Antigravity orchestrator client settings into usecase Settings.
func (*Store) DecodeSettings(raw mo.Option[[]byte]) (aguc.Settings, error) {
	decoded, err := agconfig.DecodeSettings(raw)
	if err != nil {
		return aguc.Settings{}, err
	}
	return aguc.Settings{
		Description: decoded.Description,
		Tools:       decoded.Tools,
	}, nil
}

// RenderAgent formats an Antigravity agent Markdown definition with YAML frontmatter and ownership marker.
func (*Store) RenderAgent(spec aguc.AgentSpec) ([]byte, error) {
	var tools *[]string
	if configuredTools, ok := spec.Tools.Get(); ok {
		copied := append([]string{}, configuredTools...)
		tools = &copied
	}
	rendered, err := infraag.RenderAgentDefinition(infraag.AgentDefinition{
		Name:          spec.Name,
		Description:   spec.Description,
		Tools:         tools,
		HeaderComment: spec.OwnershipMarker,
		Body:          spec.Body,
	})
	if err != nil {
		return nil, err
	}
	return []byte(rendered), nil
}

// PlanMCPInstall reads mcp_config.json and computes the updated JSON bytes setting mcpServers.<serverKey>.
func (*Store) PlanMCPInstall(path string, spec aguc.MCPServerSpec) (aguc.ConfigPlan, error) {
	doc, original, existed, err := readJSONObject(path)
	if err != nil {
		return aguc.ConfigPlan{}, err
	}
	servers := make(map[string]jsontext.Value)
	if rawServers, ok := doc[mcpServersKey]; ok && len(rawServers) > 0 {
		if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
			return aguc.ConfigPlan{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
		}
		if servers == nil {
			return aguc.ConfigPlan{}, fmt.Errorf("parse %s in %s: expected JSON object, got null", mcpServersKey, path)
		}
	}
	entryRaw, err := json.Marshal(buildMCPServerEntry(spec), json.Deterministic(true))
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("encode subfleet MCP entry: %w", err)
	}
	servers[spec.ServerKey] = jsontext.Value(entryRaw)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("format %s: %w", path, err)
	}
	return aguc.ConfigPlan{
		Path:    path,
		Existed: existed,
		Changed: !existed || !bytes.Equal(original, updated),
		Updated: updated,
	}, nil
}

// PlanMCPUninstall reads mcp_config.json and computes updated bytes removing only mcpServers.<serverKey>.
func (*Store) PlanMCPUninstall(path, serverKey string) (aguc.ConfigPlan, error) {
	doc, _, existed, err := readJSONObject(path)
	if err != nil {
		return aguc.ConfigPlan{}, err
	}
	if !existed {
		return aguc.ConfigPlan{
			Path:    path,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil
	}
	rawServers, ok := doc[mcpServersKey]
	if !ok || len(rawServers) == 0 {
		return aguc.ConfigPlan{
			Path:    path,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	servers := make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
	}
	if servers == nil {
		return aguc.ConfigPlan{}, fmt.Errorf("parse %s in %s: expected JSON object, got null", mcpServersKey, path)
	}
	if _, present := servers[serverKey]; !present {
		return aguc.ConfigPlan{
			Path:    path,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	delete(servers, serverKey)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("format %s: %w", path, err)
	}
	return aguc.ConfigPlan{
		Path:    path,
		Existed: true,
		Changed: true,
		Updated: updated,
	}, nil
}

// PlanHooksInstall reads hooks.json and computes updated bytes setting the top-level hook group.
func (*Store) PlanHooksInstall(path string, spec aguc.HooksSpec) (aguc.ConfigPlan, error) {
	doc, original, existed, err := readJSONObject(path)
	if err != nil {
		return aguc.ConfigPlan{}, err
	}
	groupRaw, err := json.Marshal(buildHookGroupEntry(spec), json.Deterministic(true))
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("encode subfleet hooks entry: %w", err)
	}
	doc[spec.GroupKey] = jsontext.Value(groupRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("format %s: %w", path, err)
	}
	return aguc.ConfigPlan{
		Path:    path,
		Existed: existed,
		Changed: !existed || !bytes.Equal(original, updated),
		Updated: updated,
	}, nil
}

// PlanHooksUninstall reads hooks.json and computes updated bytes removing only the top-level hook group.
func (*Store) PlanHooksUninstall(path, groupKey string) (aguc.ConfigPlan, error) {
	doc, _, existed, err := readJSONObject(path)
	if err != nil {
		return aguc.ConfigPlan{}, err
	}
	if !existed {
		return aguc.ConfigPlan{
			Path:    path,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil
	}
	if _, present := doc[groupKey]; !present {
		return aguc.ConfigPlan{
			Path:    path,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	delete(doc, groupKey)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return aguc.ConfigPlan{}, fmt.Errorf("format %s: %w", path, err)
	}
	return aguc.ConfigPlan{
		Path:    path,
		Existed: true,
		Changed: true,
		Updated: updated,
	}, nil
}

// InspectFile performs os.Lstat on path and reads its bytes when it is a regular file.
func (*Store) InspectFile(path string) (aguc.FileState, error) {
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return aguc.FileState{
				Exists:  true,
				Regular: false,
				Content: nil,
			}, nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved client config dir.
		if readErr != nil {
			return aguc.FileState{}, fmt.Errorf("read %s: %w", path, readErr)
		}
		return aguc.FileState{
			Exists:  true,
			Regular: true,
			Content: data,
		}, nil
	case errors.Is(statErr, os.ErrNotExist):
		return aguc.FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil
	default:
		return aguc.FileState{}, fmt.Errorf("stat %s: %w", path, statErr)
	}
}

// ListAgentFiles returns sorted regular Markdown files in agentsDir along with their contents.
func (*Store) ListAgentFiles(agentsDir string) ([]aguc.AgentFile, error) {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", agentsDir, err)
	}
	files := make([]aguc.AgentFile, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), infraag.DefinitionExtension) {
			continue
		}
		candidate := filepath.Join(agentsDir, entry.Name())
		data, readErr := os.ReadFile(candidate) //nolint:gosec // Direct child of resolved agentsDir.
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", candidate, readErr)
		}
		files = append(files, aguc.AgentFile{
			Path:    candidate,
			Content: data,
		})
	}
	return files, nil
}

// WriteFile writes data to path atomically, creating parent directories and preserving file permissions.
func (*Store) WriteFile(path string, data []byte) error {
	return infrasetup.AtomicWriteFile(path, data, infrasetup.DefaultFilePerm)
}

// RemoveFile deletes the file at path.
func (*Store) RemoveFile(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// buildMCPServerEntry converts a use-case MCPServerSpec into Antigravity's JSON wire DTO.
func buildMCPServerEntry(spec aguc.MCPServerSpec) mcpServerEntry {
	tools := make(map[string]toolAnnotation, len(spec.Tools))
	for _, tool := range spec.Tools {
		tools[tool.Name] = toolAnnotation{
			Eager:      tool.Eager,
			Background: tool.Background,
		}
	}
	return mcpServerEntry{
		Command:        spec.Command,
		Args:           spec.Args,
		TimeoutSeconds: spec.TimeoutSeconds,
		Tools:          tools,
	}
}

// buildHookGroupEntry converts a use-case HooksSpec into Antigravity's hooks.json DTO.
func buildHookGroupEntry(spec aguc.HooksSpec) hookGroupEntry {
	postTool := make([]matcherHookEntry, len(spec.PostToolUse))
	for i, group := range spec.PostToolUse {
		postTool[i] = matcherHookEntry{
			Matcher: group.Matcher,
			Hooks:   buildCommandHookEntries(group.Hooks),
		}
	}
	return hookGroupEntry{
		SessionStart:  buildCommandHookEntries(spec.SessionStart),
		PostToolUse:   postTool,
		PreInvocation: buildCommandHookEntries(spec.PreInvocation),
	}
}

// buildCommandHookEntries converts shell command hook specs into Antigravity JSON DTOs with shell-quoted binary paths.
func buildCommandHookEntries(specs []aguc.CommandHookSpec) []commandHookEntry {
	entries := make([]commandHookEntry, len(specs))
	for i, h := range specs {
		cmd := infrasetup.ShellQuoteCommand(h.BinaryPath)
		if len(h.Args) > 0 {
			cmd += " " + strings.Join(h.Args, " ")
		}
		entries[i] = commandHookEntry{
			Type:    hookCommandType,
			Command: cmd,
			Timeout: h.Timeout,
		}
	}
	return entries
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
