// Package claude implements filesystem, JSON, and agent-definition adapters for Claude Code setup.
package claude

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

	"github.com/n-r-w/subfleet/internal/domain/client"
	infraclaude "github.com/n-r-w/subfleet/internal/infra/claude"
	claudeconfig "github.com/n-r-w/subfleet/internal/infra/claude/config"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	claudeuc "github.com/n-r-w/subfleet/internal/usecase/setup/claude"
)

const (
	// ConfigDirEnvVar is the environment variable Claude Code uses to override its configuration directory.
	ConfigDirEnvVar = "CLAUDE_CONFIG_DIR"

	// defaultConfigRelDir is Claude Code's default configuration directory under the user's home.
	defaultConfigRelDir = ".claude"

	// mcpConfigFileName stores Claude Code user-scoped MCP server registrations.
	mcpConfigFileName = ".claude.json"

	// settingsFileName stores Claude Code user settings and lifecycle hooks.
	settingsFileName = "settings.json"

	// agentsSubDir is Claude Code's custom agent definitions directory under the config directory.
	agentsSubDir = "agents"

	// mcpServersKey is the top-level map of MCP servers in .claude.json.
	mcpServersKey = "mcpServers"

	// jsonIndent formats generated JSON files with two-space indentation.
	jsonIndent = "  "
)

// mcpServerEntry represents the mcpServers.subfleet entry in Claude Code's .claude.json.
type mcpServerEntry struct {
	// Type identifies the MCP transport (for example, "stdio").
	Type string `json:"type"`
	// Command is the executable path used to launch the MCP server.
	Command string `json:"command"`
	// Args lists command-line arguments passed to Command.
	Args []string `json:"args"`
	// Timeout sets the server request timeout in milliseconds.
	Timeout int `json:"timeout"`
	// AlwaysLoad requests eager loading of the server's tools.
	AlwaysLoad bool `json:"alwaysLoad"`
}

// Store implements Claude Code filesystem, JSON, and Markdown agent operations for setup.
type Store struct {
	// envConfigDir is the captured CLAUDE_CONFIG_DIR value used when no explicit override is passed.
	envConfigDir string
}

var _ claudeuc.Store = (*Store)(nil)

// NewStore constructs a Claude Code setup store adapter using envConfigDir as fallback override.
func NewStore(envConfigDir string) *Store {
	return &Store{envConfigDir: envConfigDir}
}

// ResolvePaths resolves Claude Code's config directory, .claude.json, settings.json, and agents directory.
func (s *Store) ResolvePaths(configDir string) (claudeuc.ResolvedPaths, error) {
	override := strings.TrimSpace(configDir)
	if override == "" {
		override = strings.TrimSpace(s.envConfigDir)
	}
	if override != "" {
		expanded, err := infrasetup.ExpandHomePath(override)
		if err != nil {
			return claudeuc.ResolvedPaths{}, err
		}
		return claudeuc.ResolvedPaths{
			ConfigDir:     expanded,
			MCPConfigPath: filepath.Join(expanded, mcpConfigFileName),
			SettingsPath:  filepath.Join(expanded, settingsFileName),
			AgentsDir:     filepath.Join(expanded, agentsSubDir),
		}, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return claudeuc.ResolvedPaths{}, fmt.Errorf("resolve home directory: %w", err)
	}
	cfgDir := filepath.Join(home, defaultConfigRelDir)
	return claudeuc.ResolvedPaths{
		ConfigDir:     cfgDir,
		MCPConfigPath: filepath.Join(home, mcpConfigFileName),
		SettingsPath:  filepath.Join(cfgDir, settingsFileName),
		AgentsDir:     filepath.Join(cfgDir, agentsSubDir),
	}, nil
}

// DecodeSettings unmarshals Claude orchestrator client settings into usecase AgentSettings.
func (*Store) DecodeSettings(raw mo.Option[[]byte]) (claudeuc.AgentSettings, error) {
	decoded, err := claudeconfig.DecodeSettings(raw)
	if err != nil {
		return claudeuc.AgentSettings{}, err
	}
	return claudeuc.AgentSettings{
		Description:     decoded.Description,
		Tools:           decoded.Tools,
		DisallowedTools: decoded.DisallowedTools,
		Model:           decoded.Model,
		Effort:          decoded.Effort,
		PermissionMode:  decoded.PermissionMode,
	}, nil
}

// RenderAgent formats a Claude Code agent Markdown definition with YAML frontmatter and ownership marker.
func (*Store) RenderAgent(spec claudeuc.AgentRenderSpec) ([]byte, error) {
	var tools *[]string
	if configuredTools, ok := spec.Tools.Get(); ok {
		copied := append([]string{}, configuredTools...)
		tools = &copied
	}
	rendered, err := infraclaude.RenderAgentDefinition(infraclaude.AgentDefinition{
		Name:            spec.Name,
		Description:     spec.Description,
		Tools:           tools,
		DisallowedTools: spec.DisallowedTools.OrEmpty(),
		Model:           spec.Model,
		Effort:          spec.Effort,
		PermissionMode:  spec.PermissionMode,
		HeaderComment:   spec.OwnershipMarker,
		Body:            spec.Body,
	})
	if err != nil {
		return nil, err
	}
	return []byte(rendered), nil
}

// PlanMCPInstall reads .claude.json and computes updated JSON bytes setting mcpServers.subfleet.
func (*Store) PlanMCPInstall(path string, spec claudeuc.MCPServerSpec) (claudeuc.FilePlan, error) {
	original, existed, err := readOptionalFile(path)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	return planMCPInstall(path, original, existed, spec)
}

// PlanMCPUninstall reads .claude.json and computes updated bytes removing only mcpServers.subfleet.
func (*Store) PlanMCPUninstall(path string) (claudeuc.FilePlan, error) {
	original, existed, err := readOptionalFile(path)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	return planMCPUninstall(path, original, existed)
}

// InspectFile performs os.Lstat on path and reads its bytes when it is a regular file.
func (*Store) InspectFile(path string) (claudeuc.FileInspection, error) {
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return claudeuc.FileInspection{
				Exists:  true,
				Regular: false,
				Content: nil,
			}, nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved Claude config dir.
		if readErr != nil {
			return claudeuc.FileInspection{}, fmt.Errorf("read %s: %w", path, readErr)
		}
		return claudeuc.FileInspection{
			Exists:  true,
			Regular: true,
			Content: data,
		}, nil
	case errors.Is(statErr, os.ErrNotExist):
		return claudeuc.FileInspection{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil
	default:
		return claudeuc.FileInspection{}, fmt.Errorf("stat %s: %w", path, statErr)
	}
}

// ListAgentFiles returns sorted regular Markdown files in agentsDir along with their contents.
func (*Store) ListAgentFiles(agentsDir string) ([]claudeuc.ManagedAgentFile, error) {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", agentsDir, err)
	}
	files := make([]claudeuc.ManagedAgentFile, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), infraclaude.DefinitionExtension) {
			continue
		}
		candidate := filepath.Join(agentsDir, entry.Name())
		data, readErr := os.ReadFile(candidate) //nolint:gosec // Direct child of resolved agentsDir.
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", candidate, readErr)
		}
		files = append(files, claudeuc.ManagedAgentFile{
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

// planMCPInstall computes updated .claude.json bytes setting mcpServers.subfleet while preserving other keys.
func planMCPInstall(
	fileName string,
	original []byte,
	existed bool,
	spec claudeuc.MCPServerSpec,
) (claudeuc.FilePlan, error) {
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	servers := make(map[string]jsontext.Value)
	if rawServers, ok := doc[mcpServersKey]; ok && len(bytes.TrimSpace(rawServers)) > 0 {
		if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
			return claudeuc.FilePlan{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, fileName, unmarshalErr)
		}
		if servers == nil {
			return claudeuc.FilePlan{}, fmt.Errorf(
				"parse %s in %s: expected JSON object, got null",
				mcpServersKey,
				fileName,
			)
		}
	}

	entry := mcpServerEntry{
		Type:       spec.Transport,
		Command:    spec.Command,
		Args:       spec.Args,
		Timeout:    spec.TimeoutMs,
		AlwaysLoad: spec.AlwaysLoad,
	}
	entryRaw, err := json.Marshal(entry, json.Deterministic(true))
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("encode subfleet MCP entry: %w", err)
	}
	servers[client.SubfleetServerKey] = jsontext.Value(entryRaw)

	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return claudeuc.FilePlan{
		Path:    fileName,
		Existed: existed,
		Changed: !existed || !bytes.Equal(original, updated),
		Updated: updated,
	}, nil
}

// planMCPUninstall computes updated .claude.json bytes removing only mcpServers.subfleet.
func planMCPUninstall(fileName string, original []byte, existed bool) (claudeuc.FilePlan, error) {
	if !existed {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil
	}
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	rawServers, ok := doc[mcpServersKey]
	if !ok || len(bytes.TrimSpace(rawServers)) == 0 {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	servers := make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, fileName, unmarshalErr)
	}
	if servers == nil {
		return claudeuc.FilePlan{}, fmt.Errorf(
			"parse %s in %s: expected JSON object, got null",
			mcpServersKey,
			fileName,
		)
	}
	if _, present := servers[client.SubfleetServerKey]; !present {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	delete(servers, client.SubfleetServerKey)

	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return claudeuc.FilePlan{
		Path:    fileName,
		Existed: true,
		Changed: true,
		Updated: updated,
	}, nil
}

// readOptionalFile reads path if present and returns its bytes and existence flag.
func readOptionalFile(path string) (raw []byte, existed bool, err error) {
	content, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved Claude config dir.
	if errors.Is(readErr, os.ErrNotExist) {
		return nil, false, nil
	}
	if readErr != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, readErr)
	}
	return content, true, nil
}

// parseJSONObject parses a top-level JSON object or returns an empty map when raw is empty.
func parseJSONObject(fileName string, raw []byte) (map[string]jsontext.Value, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]jsontext.Value), nil
	}
	doc := make(map[string]jsontext.Value)
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse JSON object in %s: %w", fileName, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("parse JSON object in %s: expected JSON object, got null", fileName)
	}
	return doc, nil
}

// marshalFormattedJSON encodes a JSON object deterministically with two-space indentation and trailing newline.
func marshalFormattedJSON(doc map[string]jsontext.Value) ([]byte, error) {
	data, err := json.Marshal(doc, json.Deterministic(true), jsontext.WithIndent(jsonIndent))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
