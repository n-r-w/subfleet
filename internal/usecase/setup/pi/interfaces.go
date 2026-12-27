// Package pi implements Subfleet host setup orchestration for Pi CLI.
package pi

import (
	"github.com/samber/mo"

	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

// Settings holds decoded Pi-specific orchestrator settings.
type Settings struct {
	Tools               mo.Option[[]string] // Tools holds an explicit allowlist of Pi tools when set.
	ExcludeTools        mo.Option[[]string] // ExcludeTools holds an explicit denylist of Pi tools when set.
	ReplaceSystemPrompt bool                // ReplaceSystemPrompt replaces Pi's system prompt when true.
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Pi's mcp.json.
type MCPServerSpec struct {
	ServerKey      string            // ServerKey is the map key under mcpServers.
	Command        string            // Command is the executable path invoked for the MCP bridge.
	Args           []string          // Args are command-line arguments passed to Command.
	Exposure       string            // Exposure selects how Pi exposes the server's tools.
	ToolExposure   map[string]string // ToolExposure overrides exposure for individual tools or glob patterns.
	TimeoutSeconds int               // TimeoutSeconds configures Pi's MCP call timeout.
}

// ExtensionSpec describes the managed Pi TypeScript extension to render.
type ExtensionSpec struct {
	HookArgs            []string            // HookArgs supplies daemon overrides shared by all hook events.
	BinaryPath          string              // BinaryPath is the path to the subfleet executable.
	ClientName          string              // ClientName is the hook client identifier passed to subfleet.
	FlagName            string              // FlagName is the long CLI flag registered by the extension.
	OwnershipMarker     string              // OwnershipMarker marks the rendered file as managed by Subfleet.
	Instructions        string              // Instructions is the trimmed orchestrator instruction text.
	ReplaceSystemPrompt bool                // ReplaceSystemPrompt replaces Pi's system prompt when true.
	Tools               mo.Option[[]string] // Tools holds an explicit allowlist of Pi tools when set.
	ExcludeTools        mo.Option[[]string] // ExcludeTools holds an explicit denylist of Pi tools when set.
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool   // Exists reports whether the target path is present on disk.
	Regular bool   // Regular reports whether the existing path is a regular file.
	Content []byte // Content holds file bytes when Exists and Regular are true.
}

// PlannedWrite holds the pre-computed install or uninstall mutation plan for a config file.
type PlannedWrite struct {
	Action  setupuc.ActionKind // Action classifies the planned file change.
	Content []byte             // Content holds the serialized file bytes to write when changed.
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=pi -build_constraint=!integration Store

// Store provides filesystem, settings decoding, JSON planning, and extension rendering I/O for Pi setup.
type Store interface {
	ResolveConfigDir(override string) (string, error)
	DecodeSettings(raw mo.Option[[]byte]) (Settings, error)
	RenderExtension(spec ExtensionSpec) ([]byte, error)
	PlanMCPInstall(path string, spec MCPServerSpec) (PlannedWrite, error)
	PlanMCPUninstall(path, serverKey string) (PlannedWrite, error)
	InspectFile(path string) (FileState, error)
	WriteFile(path string, content []byte) error
	RemoveFile(path string) error
}
