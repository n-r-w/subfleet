// Package pi implements Subfleet host setup orchestration for Pi CLI.
package pi

import (
	"github.com/samber/mo"

	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

// Settings holds decoded Pi-specific orchestrator settings.
type Settings struct {
	Tools               mo.Option[[]string]
	ExcludeTools        mo.Option[[]string]
	ReplaceSystemPrompt bool
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Pi's mcp.json.
type MCPServerSpec struct {
	ServerKey      string
	Command        string
	Args           []string
	Exposure       string
	TimeoutSeconds int
}

// ExtensionSpec describes the managed Pi TypeScript extension to render.
type ExtensionSpec struct {
	BinaryPath          string
	ClientName          string
	FlagName            string
	OwnershipMarker     string
	Instructions        string
	ReplaceSystemPrompt bool
	Tools               mo.Option[[]string]
	ExcludeTools        mo.Option[[]string]
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool
	Regular bool
	Content []byte
}

// PlannedWrite holds the pre-computed install or uninstall mutation plan for a config file.
type PlannedWrite struct {
	Action  setupuc.ActionKind
	Content []byte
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
