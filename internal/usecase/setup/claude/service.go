package claude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const (
	// agentFileExtension is the Markdown file suffix for Claude Code agent definitions.
	agentFileExtension = ".md"

	// orchestratorOwnershipMarker identifies agent files managed by subfleet setup.
	orchestratorOwnershipMarker = "<!-- managed by subfleet setup; do not edit manually -->"

	// mcpCommandArg starts Subfleet's stdio MCP bridge.
	mcpCommandArg = "mcp"

	// hookSubcommand invokes Subfleet's lifecycle hook CLI command.
	hookSubcommand = "hook"

	// managedByHooksFlag hides discovery tools from tools/list and omits them from hook rules.
	managedByHooksFlag = "--managed-by-hooks"

	// mcpTransportStdio configures Claude Code's stdio MCP transport.
	mcpTransportStdio = "stdio"

	// mcpTimeoutMilliseconds sets a 60-minute stdio timeout to avoid colliding with subagent_wait's 1800s default.
	mcpTimeoutMilliseconds = 3600000

	// mcpAlwaysLoad exempts Subfleet tools from Claude Code's deferred tool search.
	mcpAlwaysLoad = true

	// hookTimeoutSeconds bounds lifecycle hook execution in Claude Code.
	hookTimeoutSeconds = 10

	// eventKeySessionStart is Claude Code's SessionStart hook event key in settings.json.
	eventKeySessionStart = "SessionStart"

	// eventKeyPostToolUse is Claude Code's PostToolUse hook event key in settings.json.
	eventKeyPostToolUse = "PostToolUse"

	// postToolMatcher matches Subfleet MCP tool calls in Claude Code.
	postToolMatcher = "^mcp__" + client.SubfleetServerKey + "__.*"

	// maxClaudeAgentNameLen is the maximum byte length accepted for Claude Code agent names.
	maxClaudeAgentNameLen = 256
)

// Service orchestrates Claude Code MCP, hooks, and orchestrator agent setup and uninstall.
type Service struct {
	store Store
}

var _ setupuc.Installer = (*Service)(nil)

// New constructs a Claude Code setup use-case service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Name returns the CLI identifier for Claude Code.
func (*Service) Name() string {
	return client.Claude
}

// Setup configures or uninstalls Subfleet in Claude Code's .claude.json, settings.json, and agents directory.
func (s *Service) Setup(ctx context.Context, opts setupuc.Options) ([]setupuc.Action, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	paths, err := s.store.ResolvePaths(opts.ConfigDir)
	if err != nil {
		return nil, err
	}
	agentName := resolveAgentName(opts)
	if nameErr := validateClaudeAgentName(agentName); nameErr != nil {
		return nil, nameErr
	}
	if opts.Uninstall {
		return s.runUninstall(paths, agentName, opts.DryRun)
	}
	return s.runInstall(paths, agentName, opts)
}

// runInstall validates settings, agent ownership, and JSON plans pre-flight before writing any file.
func (s *Service) runInstall(paths ResolvedPaths, agentName string, opts setupuc.Options) ([]setupuc.Action, error) {
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return nil, errors.New("subfleet binary path is required")
	}

	var (
		clientSettings mo.Option[[]byte]
		agentBody      string
	)
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		clientSettings = agent.ClientSettings
		agentBody = strings.TrimSpace(agent.Body)
	}

	settings, err := s.store.DecodeSettings(clientSettings)
	if err != nil {
		return nil, err
	}

	agentPath := filepath.Join(paths.AgentsDir, agentName+agentFileExtension)
	agentPlan, err := s.prepareAgentInstall(agentPath, agentName, agentBody, settings)
	if err != nil {
		return nil, err
	}

	mcpPlan, err := s.store.PlanMCPInstall(paths.MCPConfigPath, buildMCPServerSpec(binaryPath, opts.Daemon))
	if err != nil {
		return nil, err
	}
	hooksPlan, err := s.store.PlanHooksInstall(paths.SettingsPath, buildHooksInstallSpec(binaryPath, opts.Daemon))
	if err != nil {
		return nil, err
	}

	plans := []FilePlan{mcpPlan, hooksPlan, agentPlan}
	actions := make([]setupuc.Action, 0, len(plans))
	for _, plan := range plans {
		action, commitErr := s.commitInstallPlan(plan, opts.DryRun)
		if commitErr != nil {
			return nil, commitErr
		}
		actions = append(actions, action)
	}
	return actions, nil
}

// runUninstall validates target ownership and plans all changes before mutating or removing any file.
func (s *Service) runUninstall(paths ResolvedPaths, agentName string, dryRun bool) ([]setupuc.Action, error) {
	targetPath := filepath.Join(paths.AgentsDir, agentName+agentFileExtension)
	if err := s.validateUninstallTarget(targetPath); err != nil {
		return nil, err
	}

	candidates, err := s.store.ListAgentFiles(paths.AgentsDir)
	if err != nil {
		return nil, err
	}
	var managedPaths []string
	for _, candidate := range candidates {
		if hasOwnershipMarker(candidate.Content) {
			managedPaths = append(managedPaths, candidate.Path)
		}
	}

	mcpPlan, err := s.store.PlanMCPUninstall(paths.MCPConfigPath)
	if err != nil {
		return nil, err
	}
	hooksPlan, err := s.store.PlanHooksUninstall(paths.SettingsPath, buildHooksUninstallSpec())
	if err != nil {
		return nil, err
	}

	actions := make([]setupuc.Action, 0, 2+max(1, len(managedPaths))) //nolint:mnd // MCP + settings + agent files.
	mcpAction, err := s.commitUninstallPlan(mcpPlan, dryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, mcpAction)

	hooksAction, err := s.commitUninstallPlan(hooksPlan, dryRun)
	if err != nil {
		return nil, err
	}
	actions = append(actions, hooksAction)

	agentActions, err := s.applyAgentUninstall(targetPath, managedPaths, dryRun)
	if err != nil {
		return nil, err
	}
	return append(actions, agentActions...), nil
}

// prepareAgentInstall verifies target ownership and renders the orchestrator agent file.
func (s *Service) prepareAgentInstall(
	agentPath, agentName, body string,
	settings AgentSettings,
) (FilePlan, error) {
	state, err := s.store.InspectFile(agentPath)
	if err != nil {
		return FilePlan{}, err
	}
	if state.Exists {
		if !state.Regular {
			return FilePlan{}, fmt.Errorf(
				"agent file %s is not a regular file managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				agentPath,
			)
		}
		if !hasOwnershipMarker(state.Content) {
			return FilePlan{}, fmt.Errorf(
				"agent file %s exists and is not managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				agentPath,
			)
		}
	}

	rendered, err := s.store.RenderAgent(AgentRenderSpec{
		Name:            agentName,
		Description:     settings.Description,
		Tools:           settings.Tools,
		DisallowedTools: settings.DisallowedTools,
		Model:           settings.Model,
		Effort:          settings.Effort,
		PermissionMode:  settings.PermissionMode,
		OwnershipMarker: orchestratorOwnershipMarker,
		Body:            body,
	})
	if err != nil {
		return FilePlan{}, err
	}
	return FilePlan{
		Path:    agentPath,
		Existed: state.Exists,
		Changed: !state.Exists || !bytes.Equal(state.Content, rendered),
		Updated: rendered,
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

// commitInstallPlan writes updated bytes when changed and not dry-run, returning create/update/unchanged.
func (s *Service) commitInstallPlan(plan FilePlan, dryRun bool) (setupuc.Action, error) {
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

// commitUninstallPlan writes updated bytes for a shared config file when changed and not dry-run.
func (s *Service) commitUninstallPlan(plan FilePlan, dryRun bool) (setupuc.Action, error) {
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
		Kind: setupuc.ActionUpdate,
		Path: plan.Path,
	}, nil
}

// applyAgentUninstall removes discovered managed agent files or reports unchanged for targetPath when none exist.
func (s *Service) applyAgentUninstall(
	targetPath string,
	managedPaths []string,
	dryRun bool,
) ([]setupuc.Action, error) {
	if len(managedPaths) == 0 {
		return []setupuc.Action{{
			Kind: setupuc.ActionUnchanged,
			Path: targetPath,
		}}, nil
	}
	actions := make([]setupuc.Action, 0, len(managedPaths))
	for _, path := range managedPaths {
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

// resolveAgentName returns the configured orchestrator agent name or the default "subfleet".
func resolveAgentName(opts setupuc.Options) string {
	if agent, ok := opts.OrchestratorAgent.Get(); ok && agent.Name != "" {
		return agent.Name
	}
	return domainconfig.DefaultOrchestratorAgentName
}

// validateClaudeAgentName enforces Claude Code's agent filename and identifier rules.
func validateClaudeAgentName(name string) error {
	if name == "" || !utf8.ValidString(name) {
		return fmt.Errorf("invalid Claude orchestrator agent_name %q: must be non-empty valid UTF-8", name)
	}
	if len(name) > maxClaudeAgentNameLen {
		return fmt.Errorf(
			"invalid Claude orchestrator agent_name %q: length %d exceeds maximum %d",
			name, len(name), maxClaudeAgentNameLen,
		)
	}
	if name == "." || name == ".." {
		return fmt.Errorf("invalid Claude orchestrator agent_name %q: reserved path segment", name)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid Claude orchestrator agent_name %q: must not start with '-'", name)
	}
	if strings.ContainsAny(name, `:/\`) {
		return fmt.Errorf("invalid Claude orchestrator agent_name %q: must not contain ':', '/', or '\\'", name)
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf(
				"invalid Claude orchestrator agent_name %q: must not contain whitespace or control characters",
				name,
			)
		}
	}
	if filepath.Base(name) != name {
		return fmt.Errorf("invalid Claude orchestrator agent_name %q: must be a single path segment", name)
	}
	return nil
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

// buildMCPServerSpec constructs the desired Subfleet stdio MCP entry for Claude Code's .claude.json.
func buildMCPServerSpec(binaryPath string, daemon setupuc.Daemon) MCPServerSpec {
	return MCPServerSpec{
		Transport:  mcpTransportStdio,
		Command:    binaryPath,
		Args:       daemon.MCPArgs(mcpCommandArg, managedByHooksFlag),
		TimeoutMs:  mcpTimeoutMilliseconds,
		AlwaysLoad: mcpAlwaysLoad,
	}
}

// buildHooksInstallSpec constructs the desired SessionStart and PostToolUse hooks for settings.json.
func buildHooksInstallSpec(binaryPath string, daemon setupuc.Daemon) HooksInstallSpec {
	return HooksInstallSpec{
		Hooks: []HookSpec{
			{
				EventKey:   eventKeySessionStart,
				Matcher:    "",
				BinaryPath: binaryPath,
				Args: daemon.HookArgs(
					hookSubcommand,
					client.Claude,
					client.EventSessionStart,
					managedByHooksFlag,
				),
				Timeout:     hookTimeoutSeconds,
				MatchSubcmd: hookMatchSubcmd(client.EventSessionStart),
			},
			{
				EventKey:    eventKeyPostToolUse,
				Matcher:     postToolMatcher,
				BinaryPath:  binaryPath,
				Args:        daemon.HookArgs(hookSubcommand, client.Claude, client.EventPostTool),
				Timeout:     hookTimeoutSeconds,
				MatchSubcmd: hookMatchSubcmd(client.EventPostTool),
			},
		},
	}
}

// buildHooksUninstallSpec constructs the event matchers used to strip Subfleet hooks from settings.json.
func buildHooksUninstallSpec() HooksUninstallSpec {
	return HooksUninstallSpec{
		Events: []HookEventMatch{
			{
				EventKey:    eventKeySessionStart,
				MatchSubcmd: hookMatchSubcmd(client.EventSessionStart),
			},
			{
				EventKey:    eventKeyPostToolUse,
				MatchSubcmd: hookMatchSubcmd(client.EventPostTool),
			},
		},
	}
}

// hookMatchSubcmd returns the token-bounded subcommand fragment identifying a Subfleet Claude hook.
func hookMatchSubcmd(event string) string {
	return " " + hookSubcommand + " " + client.Claude + " " + event
}
