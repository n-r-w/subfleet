package antigravity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/client"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const (
	// mcpConfigFileName stores Antigravity MCP server registrations.
	mcpConfigFileName = "mcp_config.json"

	// hooksConfigFileName stores Antigravity lifecycle hook groups.
	hooksConfigFileName = "hooks.json"

	// agentsSubDir is Antigravity's custom agent definitions directory under the config directory.
	agentsSubDir = "agents"

	// agentFileExtension is the Markdown file suffix for Antigravity agent definitions.
	agentFileExtension = ".md"

	// orchestratorOwnershipMarker identifies agent files managed by subfleet setup.
	orchestratorOwnershipMarker = "<!-- managed by subfleet setup; do not edit manually -->"

	// mcpCommandArg starts Subfleet's stdio MCP bridge.
	mcpCommandArg = "mcp"

	// hookSubcommand invokes Subfleet's lifecycle hook CLI command.
	hookSubcommand = "hook"

	// managedByHooksFlag hides discovery tools from tools/list and omits them from hook rules.
	managedByHooksFlag = "--managed-by-hooks"

	// mcpTimeoutDisabled prevents Antigravity from timing out long subagent waits.
	mcpTimeoutDisabled = -1

	// backgroundAlways configures subagent_wait to run asynchronously in Antigravity.
	backgroundAlways = "always"

	// subagentWaitTool is the MCP tool configured to run in background mode.
	subagentWaitTool = "subagent_wait"

	// hookTimeoutSeconds bounds hook execution in Antigravity.
	hookTimeoutSeconds = 10

	// postToolMatcher matches eager and lazy Subfleet MCP tool invocations.
	postToolMatcher = "mcp_subfleet_.*|call_mcp_tool"
)

// plannedAgentInstall holds pre-validated install state for an orchestrator agent file.
type plannedAgentInstall struct {
	path     string // path is the target agent Markdown file path.
	original []byte // original holds the prior file bytes when the target existed.
	rendered []byte // rendered holds the newly rendered agent file bytes.
	existed  bool   // existed reports whether path was already present before install.
}

// plannedAgentUninstall holds pre-validated uninstall state for managed orchestrator agent files.
type plannedAgentUninstall struct {
	managedPaths []string // managedPaths lists discovered agent files carrying Subfleet's ownership marker.
	targetPath   string   // targetPath is the configured agent path validated for foreign-file conflicts.
	configured   bool     // configured reports whether current settings materialize an orchestrator agent file.
}

// Service orchestrates Antigravity MCP, hooks, and orchestrator agent setup and uninstall.
type Service struct {
	store Store
}

var _ setupuc.Installer = (*Service)(nil)

// New constructs an Antigravity setup use-case service backed by store.
func New(store Store) *Service {
	return &Service{
		store: store,
	}
}

// Name returns the CLI identifier for Antigravity.
func (*Service) Name() string {
	return client.Antigravity
}

// Setup configures or uninstalls Subfleet in Antigravity's mcp_config.json, hooks.json, and agent definitions.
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

// runInstall validates agent ownership pre-flight and applies or previews MCP, hooks, and agent changes.
func (s *Service) runInstall(configDir string, opts setupuc.Options) ([]setupuc.Action, error) {
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return nil, errors.New("subfleet binary path is required")
	}

	var (
		agentPlan  plannedAgentInstall
		hasAgentOp bool
	)
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		settings, settingsErr := s.store.DecodeSettings(agent.ClientSettings)
		if settingsErr != nil {
			return nil, settingsErr
		}
		if shouldMaterializeAgent(agent, settings) {
			plan, planErr := s.prepareAgentInstall(configDir, agent, settings)
			if planErr != nil {
				return nil, planErr
			}
			agentPlan = plan
			hasAgentOp = true
		}
	}

	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	hooksPath := filepath.Join(configDir, hooksConfigFileName)
	actions := make([]setupuc.Action, 0, 3) //nolint:mnd // Up to MCP, hooks, and agent file actions.

	mcpPlan, err := s.store.PlanMCPInstall(mcpPath, s.buildMCPServerSpec(binaryPath, opts.Daemon))
	if err != nil {
		return nil, err
	}
	mcpAction, err := s.commitConfigPlan(mcpPlan, opts.DryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, mcpAction)

	hooksPlan, err := s.store.PlanHooksInstall(hooksPath, s.buildHooksSpec(binaryPath, opts.Daemon))
	if err != nil {
		return nil, err
	}
	hooksAction, err := s.commitConfigPlan(hooksPlan, opts.DryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, hooksAction)

	if hasAgentOp {
		agentAction, agentErr := s.commitConfigPlan(ConfigPlan{
			Path:    agentPlan.path,
			Existed: agentPlan.existed,
			Changed: !agentPlan.existed || !bytes.Equal(agentPlan.original, agentPlan.rendered),
			Updated: agentPlan.rendered,
		}, opts.DryRun)
		if agentErr != nil {
			return nil, agentErr
		}
		actions = append(actions, agentAction)
	}
	return actions, nil
}

// runUninstall checks target ownership pre-flight and removes Subfleet entries from MCP, hooks, and managed agents.
func (s *Service) runUninstall(configDir string, opts setupuc.Options) ([]setupuc.Action, error) {
	agentPlan, err := s.prepareAgentUninstall(configDir, opts)
	if err != nil {
		return nil, err
	}

	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	hooksPath := filepath.Join(configDir, hooksConfigFileName)
	actions := make([]setupuc.Action, 0, 2+len(agentPlan.managedPaths)) //nolint:mnd // MCP + hooks + managed agents.

	mcpPlan, err := s.store.PlanMCPUninstall(mcpPath, client.SubfleetServerKey)
	if err != nil {
		return nil, err
	}
	mcpAction, err := s.commitRemovalPlan(mcpPlan, opts.DryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, mcpAction)

	hooksPlan, err := s.store.PlanHooksUninstall(hooksPath, client.SubfleetServerKey)
	if err != nil {
		return nil, err
	}
	hooksAction, err := s.commitRemovalPlan(hooksPlan, opts.DryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, hooksAction)

	agentActions, err := s.applyAgentUninstall(agentPlan, opts.DryRun)
	if err != nil {
		return nil, err
	}
	return append(actions, agentActions...), nil
}

// commitConfigPlan writes updated bytes when changed and not dry-run, returning the reported action.
func (s *Service) commitConfigPlan(plan ConfigPlan, dryRun bool) (setupuc.Action, error) {
	if !plan.Changed {
		return setupuc.Action{
			Kind: setupuc.ActionUnchanged,
			Path: plan.Path,
		}, nil
	}
	kind := setupuc.ActionUpdate
	if !plan.Existed {
		kind = setupuc.ActionCreate
	}
	if !dryRun {
		if err := s.store.WriteFile(plan.Path, plan.Updated); err != nil {
			return setupuc.Action{}, err
		}
	}
	return setupuc.Action{
		Kind: kind,
		Path: plan.Path,
	}, nil
}

// commitRemovalPlan writes updated bytes after removing the Subfleet key when changed and not dry-run.
func (s *Service) commitRemovalPlan(plan ConfigPlan, dryRun bool) (setupuc.Action, error) {
	if !plan.Changed {
		return setupuc.Action{
			Kind: setupuc.ActionUnchanged,
			Path: plan.Path,
		}, nil
	}
	if !dryRun {
		if err := s.store.WriteFile(plan.Path, plan.Updated); err != nil {
			return setupuc.Action{}, err
		}
	}
	return setupuc.Action{
		Kind: setupuc.ActionRemove,
		Path: plan.Path,
	}, nil
}

// prepareAgentInstall validates target ownership and renders the agent file before any writes.
func (s *Service) prepareAgentInstall(
	configDir string,
	agent setupuc.OrchestratorAgent,
	settings Settings,
) (plannedAgentInstall, error) {
	path := orchestratorAgentPath(configDir, agent.Name)
	state, err := s.store.InspectFile(path)
	if err != nil {
		return plannedAgentInstall{}, err
	}
	if state.Exists {
		if !state.Regular {
			return plannedAgentInstall{}, fmt.Errorf(
				"agent file %s is not a regular file managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				path,
			)
		}
		if !hasOwnershipMarker(state.Content) {
			return plannedAgentInstall{}, fmt.Errorf(
				"agent file %s exists and is not managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				path,
			)
		}
	}

	rendered, err := s.store.RenderAgent(AgentSpec{
		Name:            agent.Name,
		Description:     settings.Description,
		Tools:           settings.Tools,
		OwnershipMarker: orchestratorOwnershipMarker,
		Body:            strings.TrimSpace(agent.Body),
	})
	if err != nil {
		return plannedAgentInstall{}, err
	}
	return plannedAgentInstall{
		path:     path,
		original: state.Content,
		rendered: rendered,
		existed:  state.Exists,
	}, nil
}

// prepareAgentUninstall validates target ownership and filters discovered agent files by ownership marker.
func (s *Service) prepareAgentUninstall(configDir string, opts setupuc.Options) (plannedAgentUninstall, error) {
	configured := false
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		settings, err := s.store.DecodeSettings(agent.ClientSettings)
		if err != nil {
			return plannedAgentUninstall{}, err
		}
		configured = shouldMaterializeAgent(agent, settings)
	}

	targetPath := orchestratorAgentPath(configDir, resolveUninstallTargetName(opts))
	if err := s.validateUninstallTarget(targetPath); err != nil {
		return plannedAgentUninstall{}, err
	}

	candidates, err := s.store.ListAgentFiles(filepath.Join(configDir, agentsSubDir))
	if err != nil {
		return plannedAgentUninstall{}, err
	}
	var managedPaths []string
	for _, candidate := range candidates {
		if hasOwnershipMarker(candidate.Content) {
			managedPaths = append(managedPaths, candidate.Path)
		}
	}
	return plannedAgentUninstall{
		managedPaths: managedPaths,
		targetPath:   targetPath,
		configured:   configured,
	}, nil
}

// validateUninstallTarget fails when targetPath exists without Subfleet's ownership marker.
func (s *Service) validateUninstallTarget(targetPath string) error {
	state, err := s.store.InspectFile(targetPath)
	if err != nil {
		return err
	}
	if !state.Exists {
		return nil
	}
	if !state.Regular {
		return fmt.Errorf("refusing to remove %s: file is not a regular file managed by Subfleet", targetPath)
	}
	if !hasOwnershipMarker(state.Content) {
		return fmt.Errorf(
			"refusing to remove %s: file is not managed by Subfleet; remove or rename it manually, "+
				"or set a different orchestrator.agent_name",
			targetPath,
		)
	}
	return nil
}

// applyAgentUninstall removes discovered managed agent files or reports unchanged when configured.
func (s *Service) applyAgentUninstall(plan plannedAgentUninstall, dryRun bool) ([]setupuc.Action, error) {
	if len(plan.managedPaths) == 0 {
		if plan.configured {
			return []setupuc.Action{{Kind: setupuc.ActionUnchanged, Path: plan.targetPath}}, nil
		}
		return nil, nil
	}
	actions := make([]setupuc.Action, 0, len(plan.managedPaths))
	for _, path := range plan.managedPaths {
		if !dryRun {
			if err := s.store.RemoveFile(path); err != nil {
				return nil, err
			}
		}
		actions = append(actions, setupuc.Action{
			Kind: setupuc.ActionRemove,
			Path: path,
		})
	}
	return actions, nil
}

// shouldMaterializeAgent reports whether Antigravity should manage agents/<agent_name>.md.
func shouldMaterializeAgent(agent setupuc.OrchestratorAgent, settings Settings) bool {
	return agent.HasInstructions || settings.Tools.IsPresent()
}

// resolveUninstallTargetName determines the target agent name checked for foreign-file conflict on uninstall.
func resolveUninstallTargetName(opts setupuc.Options) string {
	if agent, ok := opts.OrchestratorAgent.Get(); ok && strings.TrimSpace(agent.Name) != "" {
		return agent.Name
	}
	return domainconfig.DefaultOrchestratorAgentName
}

// orchestratorAgentPath returns the target Markdown path for an orchestrator agent name.
func orchestratorAgentPath(configDir, name string) string {
	return filepath.Join(configDir, agentsSubDir, name+agentFileExtension)
}

// hasOwnershipMarker reports whether content contains the exact Subfleet setup ownership marker line.
func hasOwnershipMarker(content []byte) bool {
	for line := range strings.SplitSeq(string(content), "\n") {
		if strings.TrimSuffix(line, "\r") == orchestratorOwnershipMarker {
			return true
		}
	}
	return false
}

// buildMCPServerSpec constructs the desired Subfleet MCP server registration with its 10 eager tools.
func (s *Service) buildMCPServerSpec(binaryPath string, daemon setupuc.Daemon) MCPServerSpec {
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
	tools := make([]ToolSpec, len(exposedTools))
	for i, name := range exposedTools {
		bg := ""
		if name == subagentWaitTool {
			bg = backgroundAlways
		}
		tools[i] = ToolSpec{
			Name:       name,
			Eager:      true,
			Background: bg,
		}
	}
	return MCPServerSpec{
		ServerKey:      client.SubfleetServerKey,
		Command:        binaryPath,
		Args:           daemon.MCPArgs(mcpCommandArg, managedByHooksFlag),
		TimeoutSeconds: mcpTimeoutDisabled,
		Tools:          tools,
	}
}

// buildHooksSpec constructs the three Subfleet lifecycle hook registrations for Antigravity.
func (s *Service) buildHooksSpec(binaryPath string, daemon setupuc.Daemon) HooksSpec {
	return HooksSpec{
		GroupKey: client.SubfleetServerKey,
		SessionStart: []CommandHookSpec{
			{
				BinaryPath: binaryPath,
				Args: daemon.HookArgs(
					hookSubcommand,
					client.Antigravity,
					client.EventSessionStart,
					managedByHooksFlag,
				),
				Timeout: hookTimeoutSeconds,
			},
		},
		PostToolUse: []MatcherHookSpec{
			{
				Matcher: postToolMatcher,
				Hooks: []CommandHookSpec{
					{
						BinaryPath: binaryPath,
						Args: daemon.HookArgs(
							hookSubcommand,
							client.Antigravity,
							client.EventPostTool,
						),
						Timeout: hookTimeoutSeconds,
					},
				},
			},
		},
		PreInvocation: []CommandHookSpec{
			{
				BinaryPath: binaryPath,
				Args: daemon.HookArgs(
					hookSubcommand,
					client.Antigravity,
					client.EventPreInvocation,
					managedByHooksFlag,
				),
				Timeout: hookTimeoutSeconds,
			},
		},
	}
}
