package pi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samber/mo"

	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const (
	// subfleetServerKey is the server entry key managed in Pi's mcp.json.
	subfleetServerKey = "subfleet"

	// mcpConfigFileName stores Pi MCP server registrations.
	mcpConfigFileName = "mcp.json"

	// extensionsSubDir is Pi's custom extensions directory under the config directory.
	extensionsSubDir = "extensions"

	// extensionFileName is the fixed filename of Subfleet's managed Pi extension.
	extensionFileName = "subfleet.ts"

	// mcpExposureDirect exposes Subfleet tools directly in Pi's tool catalog.
	mcpExposureDirect = "direct"

	// mcpExposureDeferred defers tool declarations until loaded via tool_search or codemode.
	mcpExposureDeferred = "deferred"

	// mcpMemoryToolsPattern matches Subfleet's memory retrieval tools in Pi's toolExposure map.
	mcpMemoryToolsPattern = "memory_*"

	// mcpTimeoutSeconds sets a one-hour timeout for long-running subagent waits in Pi.
	mcpTimeoutSeconds = 3600

	// mcpCommandArg starts Subfleet's stdio MCP bridge.
	mcpCommandArg = "mcp"

	// managedByHooksFlag hides discovery tools from tools/list and omits them from hook rules.
	managedByHooksFlag = "--managed-by-hooks"

	// extensionOwnershipMarker identifies the managed Pi extension file on line 1.
	extensionOwnershipMarker = "// managed by subfleet setup; do not edit manually"
)

// flagNamePattern validates generic CLI long-flag syntax for orchestrator.agent_name.
var flagNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Service orchestrates Pi CLI MCP and managed extension setup and uninstall.
type Service struct {
	store Store
}

var _ setupuc.Installer = (*Service)(nil)

// New constructs a Pi setup use-case service backed by store.
func New(store Store) *Service {
	return &Service{
		store: store,
	}
}

// Name returns the CLI identifier for Pi.
func (*Service) Name() string {
	return domainclient.Pi
}

// Setup configures or uninstalls Subfleet in Pi's mcp.json and extensions/subfleet.ts.
func (s *Service) Setup(ctx context.Context, opts setupuc.Options) ([]setupuc.Action, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	configDir, err := s.store.ResolveConfigDir(opts.ConfigDir)
	if err != nil {
		return nil, err
	}
	if opts.Uninstall {
		return s.runUninstall(configDir, opts)
	}
	return s.runInstall(configDir, opts)
}

// runInstall validates flag syntax, extension ownership, and extension rendering pre-flight before writing files.
func (s *Service) runInstall(configDir string, opts setupuc.Options) ([]setupuc.Action, error) {
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return nil, errors.New("subfleet binary path is required")
	}

	flagName := resolveFlagName(opts.OrchestratorAgent)
	if err := validateFlagName(flagName); err != nil {
		return nil, err
	}

	settings := Settings{
		Tools:               mo.None[[]string](),
		ExcludeTools:        mo.None[[]string](),
		ReplaceSystemPrompt: false,
	}
	instructions := ""
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		decoded, err := s.store.DecodeSettings(agent.ClientSettings)
		if err != nil {
			return nil, err
		}
		settings = decoded
		instructions = strings.TrimSpace(agent.Body)
	}

	extPath := extensionFilePath(configDir)
	extState, err := s.store.InspectFile(extPath)
	if err != nil {
		return nil, err
	}
	if ownErr := checkExtensionOwnership(extPath, extState, false); ownErr != nil {
		return nil, ownErr
	}

	renderedExt, err := s.store.RenderExtension(ExtensionSpec{
		HookArgs:            opts.Daemon.HookArgs(),
		BinaryPath:          binaryPath,
		ClientName:          domainclient.Pi,
		FlagName:            flagName,
		OwnershipMarker:     extensionOwnershipMarker,
		Instructions:        instructions,
		ReplaceSystemPrompt: settings.ReplaceSystemPrompt,
		Tools:               settings.Tools,
		ExcludeTools:        settings.ExcludeTools,
	})
	if err != nil {
		return nil, err
	}

	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	mcpPlan, err := s.store.PlanMCPInstall(mcpPath, MCPServerSpec{
		ServerKey:      subfleetServerKey,
		Command:        binaryPath,
		Args:           opts.Daemon.MCPArgs(mcpCommandArg, managedByHooksFlag),
		Exposure:       mcpExposureDirect,
		ToolExposure:   map[string]string{mcpMemoryToolsPattern: mcpExposureDeferred},
		TimeoutSeconds: mcpTimeoutSeconds,
	})
	if err != nil {
		return nil, err
	}

	extAction := determineExtensionInstallAction(extState, renderedExt)

	if writeErr := s.writeIfChanged(mcpPath, mcpPlan.Action, mcpPlan.Content, opts.DryRun); writeErr != nil {
		return nil, writeErr
	}
	if writeErr := s.writeIfChanged(extPath, extAction, renderedExt, opts.DryRun); writeErr != nil {
		return nil, writeErr
	}

	return []setupuc.Action{
		{Kind: mcpPlan.Action, Path: mcpPath},
		{Kind: extAction, Path: extPath},
	}, nil
}

// runUninstall checks extension ownership pre-flight and removes Subfleet from mcp.json and extensions/subfleet.ts.
func (s *Service) runUninstall(configDir string, opts setupuc.Options) ([]setupuc.Action, error) {
	extPath := extensionFilePath(configDir)
	extState, err := s.store.InspectFile(extPath)
	if err != nil {
		return nil, err
	}
	if ownErr := checkExtensionOwnership(extPath, extState, true); ownErr != nil {
		return nil, ownErr
	}

	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	mcpPlan, err := s.store.PlanMCPUninstall(mcpPath, subfleetServerKey)
	if err != nil {
		return nil, err
	}

	extAction := setupuc.ActionUnchanged
	if extState.Exists {
		extAction = setupuc.ActionRemove
	}

	if writeErr := s.writeIfChanged(mcpPath, mcpPlan.Action, mcpPlan.Content, opts.DryRun); writeErr != nil {
		return nil, writeErr
	}
	if removeErr := s.removeIfPlanned(extPath, extAction, opts.DryRun); removeErr != nil {
		return nil, removeErr
	}

	return []setupuc.Action{
		{Kind: mcpPlan.Action, Path: mcpPath},
		{Kind: extAction, Path: extPath},
	}, nil
}

// writeIfChanged writes content to path when action creates or updates the file and dryRun is false.
func (s *Service) writeIfChanged(path string, action setupuc.ActionKind, content []byte, dryRun bool) error {
	if dryRun || (action != setupuc.ActionCreate && action != setupuc.ActionUpdate) {
		return nil
	}
	return s.store.WriteFile(path, content)
}

// removeIfPlanned deletes path when action removes the file and dryRun is false.
func (s *Service) removeIfPlanned(path string, action setupuc.ActionKind, dryRun bool) error {
	if dryRun || action != setupuc.ActionRemove {
		return nil
	}
	return s.store.RemoveFile(path)
}

// resolveFlagName returns the configured orchestrator agent name or the default Pi flag name.
func resolveFlagName(agentOpt mo.Option[setupuc.OrchestratorAgent]) string {
	if agent, ok := agentOpt.Get(); ok && agent.Name != "" {
		return agent.Name
	}
	return domainconfig.DefaultOrchestratorAgentName
}

// validateFlagName checks that name is a valid Pi CLI long-flag identifier.
func validateFlagName(name string) error {
	if !flagNamePattern.MatchString(name) {
		return fmt.Errorf(
			"invalid orchestrator agent_name %q for Pi CLI flag: must match %s",
			name,
			flagNamePattern.String(),
		)
	}
	return nil
}

// extensionFilePath returns the fixed path to Subfleet's managed Pi extension under configDir.
func extensionFilePath(configDir string) string {
	return filepath.Join(configDir, extensionsSubDir, extensionFileName)
}

// checkExtensionOwnership fails if an existing extension path is non-regular or lacks the line-1 ownership marker.
func checkExtensionOwnership(path string, state FileState, uninstall bool) error {
	if !state.Exists {
		return nil
	}
	action := "overwrite"
	if uninstall {
		action = "remove"
	}
	if !state.Regular {
		return fmt.Errorf("refusing to %s %s: path is not a regular file managed by Subfleet", action, path)
	}
	if !hasOwnershipMarker(state.Content) {
		return fmt.Errorf(
			"refusing to %s %s: file is not managed by Subfleet; remove or rename it manually",
			action,
			path,
		)
	}
	return nil
}

// determineExtensionInstallAction computes whether the managed extension is created, updated, or unchanged.
func determineExtensionInstallAction(state FileState, rendered []byte) setupuc.ActionKind {
	if !state.Exists {
		return setupuc.ActionCreate
	}
	if bytes.Equal(state.Content, rendered) {
		return setupuc.ActionUnchanged
	}
	return setupuc.ActionUpdate
}

// hasOwnershipMarker reports whether line 1 of content matches the exact Subfleet setup ownership marker.
func hasOwnershipMarker(content []byte) bool {
	if len(content) == 0 {
		return false
	}
	firstLine, _, _ := strings.Cut(string(content), "\n")
	return strings.TrimSuffix(firstLine, "\r") == extensionOwnershipMarker
}
