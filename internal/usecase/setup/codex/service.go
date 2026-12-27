package codex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const (
	// configFileName is Codex CLI's global TOML configuration file.
	configFileName = "config.toml"

	// hooksConfigFileName stores Codex CLI lifecycle hooks under CODEX_HOME.
	hooksConfigFileName = "hooks.json"

	// mcpCommandArg starts Subfleet's stdio MCP bridge.
	mcpCommandArg = "mcp"

	// hookSubcommand invokes Subfleet's lifecycle hook CLI command.
	hookSubcommand = "hook"

	// managedByHooksFlag hides discovery tools from tools/list and omits them from hook rules.
	managedByHooksFlag = "--managed-by-hooks"

	// mcpToolTimeoutSec sets Codex's tool timeout for Subfleet MCP calls.
	mcpToolTimeoutSec = 3600

	// Codex hooks.json event keys.
	eventKeySessionStart = "SessionStart"
	eventKeyPostToolUse  = "PostToolUse"
	eventKeyPreToolUse   = "PreToolUse"

	// Codex hook command properties.
	hookTimeoutSeconds          = 10
	sessionStartAdditionalLimit = 0
	postToolMatcher             = "^mcp__subfleet__"
)

// Service orchestrates Codex CLI MCP server, hooks, hook trust, and managed profile setup.
type Service struct {
	store        Store
	appServer    AppServer
	sessionIDEnv string // sessionIDEnv is the env var name forwarded to the Subfleet MCP server.
}

var _ setupuc.Installer = (*Service)(nil)

// New constructs a Codex setup use-case service.
func New(store Store, appServer AppServer, sessionIDEnv string) *Service {
	return &Service{
		store:        store,
		appServer:    appServer,
		sessionIDEnv: sessionIDEnv,
	}
}

// Name returns the CLI identifier for Codex.
func (*Service) Name() string {
	return client.Codex
}

// Setup configures or uninstalls Subfleet in Codex's config.toml, hooks.json, and managed profile files.
func (s *Service) Setup(ctx context.Context, opts setupuc.Options) ([]setupuc.Action, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	configDir, err := s.store.ResolveConfigDir(opts.ConfigDir)
	if err != nil {
		return nil, err
	}
	if opts.Uninstall {
		return s.runUninstall(ctx, configDir, opts)
	}
	return s.runInstall(ctx, configDir, opts)
}

// runInstall performs local pre-flight validation, plans files, and applies or previews Codex setup.
func (s *Service) runInstall(
	ctx context.Context,
	configDir string,
	opts setupuc.Options,
) ([]setupuc.Action, error) {
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return nil, errors.New("subfleet binary path is required")
	}

	profilePlan, err := s.prepareProfileInstall(configDir, opts)
	if err != nil {
		return nil, err
	}

	desiredMCP := s.buildDesiredMCPConfig(binaryPath, opts.Daemon)
	configPath := filepath.Join(configDir, configFileName)
	cfgSnap, err := s.store.ReadConfigSnapshot(configPath, mo.Some(desiredMCP))
	if err != nil {
		return nil, err
	}

	hooksPath := filepath.Join(configDir, hooksConfigFileName)
	hooksPlan, err := s.store.PlanHooksInstall(hooksPath, s.buildHooksInstallSpec(binaryPath, opts.Daemon))
	if err != nil {
		return nil, err
	}

	if opts.DryRun {
		return s.runInstallDryRun(ctx, configDir, configPath, cfgSnap, hooksPlan, profilePlan)
	}

	if mkdirErr := s.store.EnsureDir(configDir); mkdirErr != nil {
		return nil, mkdirErr
	}

	configUpdated, err := s.applyInstallRPCAndHooks(ctx, configDir, cfgSnap, hooksPlan, desiredMCP)
	if err != nil {
		return nil, err
	}

	if profilePlan.changed {
		if writeErr := s.store.WriteFile(profilePlan.path, profilePlan.rendered); writeErr != nil {
			return nil, writeErr
		}
	}

	return []setupuc.Action{
		{Kind: installAction(cfgSnap.Existed, configUpdated), Path: configPath},
		{Kind: installAction(hooksPlan.Existed, hooksPlan.Changed), Path: hooksPath},
		{Kind: installAction(profilePlan.existed, profilePlan.changed), Path: profilePlan.path},
	}, nil
}

// applyInstallRPCAndHooks writes hooks.json and applies minimal config/batchWrite edits via app-server.
func (s *Service) applyInstallRPCAndHooks(
	ctx context.Context,
	configDir string,
	cfgSnap ConfigSnapshot,
	hooksPlan HooksPlan,
	desiredMCP MCPServerSpec,
) (bool, error) {
	session, err := s.appServer.Start(ctx, configDir)
	if err != nil {
		return false, err
	}
	defer session.Close()

	preHooks, err := session.HooksList(ctx, configDir)
	if err != nil {
		return false, err
	}

	if hooksPlan.Changed {
		if writeErr := s.store.WriteFile(hooksPlan.Path, hooksPlan.Updated); writeErr != nil {
			return false, writeErr
		}
	}

	postHooks, err := session.HooksList(ctx, configDir)
	if err != nil {
		return false, err
	}
	if len(s.filterSubfleetHooks(postHooks)) == 0 {
		return false, fmt.Errorf("codex app-server returned no Subfleet user hooks after writing %s", hooksPlan.Path)
	}

	edits, err := s.buildInstallEdits(cfgSnap, desiredMCP, preHooks, postHooks)
	if err != nil {
		return false, err
	}
	if len(edits) > 0 {
		if writeErr := session.ConfigBatchWrite(ctx, edits); writeErr != nil {
			return false, writeErr
		}
	}
	session.Close()
	return len(edits) > 0, nil
}

// runInstallDryRun previews install actions using a disposable temp CODEX_HOME without touching configDir.
func (s *Service) runInstallDryRun(
	ctx context.Context,
	configDir, configPath string,
	cfgSnap ConfigSnapshot,
	hooksPlan HooksPlan,
	profilePlan plannedProfileInstall,
) ([]setupuc.Action, error) {
	tmpDir, canonTmpDir, cleanup, err := s.store.CreateDryRunTempDir()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	canonHooksPath := s.store.CanonicalHooksPath(filepath.Join(configDir, hooksConfigFileName))
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)

	session, err := s.appServer.Start(ctx, tmpDir)
	if err != nil {
		return nil, err
	}
	defer session.Close()

	var preHooks []HookEntry
	if hooksPlan.Existed && hooksPlan.Changed {
		if writeErr := s.store.WriteFile(tmpHooksPath, hooksPlan.Original); writeErr != nil {
			return nil, writeErr
		}
		listedPre, listErr := session.HooksList(ctx, tmpDir)
		if listErr != nil {
			return nil, listErr
		}
		preHooks = remapHookEntries(listedPre, tmpDir, canonTmpDir, canonHooksPath)
	}

	if writeErr := s.store.WriteFile(tmpHooksPath, hooksPlan.Updated); writeErr != nil {
		return nil, writeErr
	}
	listedPost, err := session.HooksList(ctx, tmpDir)
	if err != nil {
		return nil, err
	}
	postHooks := remapHookEntries(listedPost, tmpDir, canonTmpDir, canonHooksPath)
	if len(s.filterSubfleetHooks(postHooks)) == 0 {
		return nil, errors.New("codex app-server returned no Subfleet user hooks during dry-run")
	}
	if hooksPlan.Existed && !hooksPlan.Changed {
		preHooks = postHooks
	}
	session.Close()

	stateEdits, err := s.buildInstallHooksStateEdits(cfgSnap, preHooks, postHooks, true)
	if err != nil {
		return nil, err
	}
	configChanged := !cfgSnap.MatchesDesiredMCP || len(stateEdits) > 0
	return []setupuc.Action{
		{Kind: installAction(cfgSnap.Existed, configChanged), Path: configPath},
		{Kind: installAction(hooksPlan.Existed, hooksPlan.Changed), Path: hooksPlan.Path},
		{Kind: installAction(profilePlan.existed, profilePlan.changed), Path: profilePlan.path},
	}, nil
}

// runUninstall removes Subfleet config, hooks, hook trust entries, and managed profiles from Codex.
func (s *Service) runUninstall(
	ctx context.Context,
	configDir string,
	opts setupuc.Options,
) ([]setupuc.Action, error) {
	profilePlan, err := s.prepareProfileUninstall(configDir, opts)
	if err != nil {
		return nil, err
	}

	configPath := filepath.Join(configDir, configFileName)
	hooksPath := filepath.Join(configDir, hooksConfigFileName)

	exists, err := s.store.DirExists(configDir)
	if err != nil {
		return nil, err
	}
	if !exists {
		return uninstallUnchangedActions(configPath, hooksPath, profilePlan.targetPath), nil
	}

	cfgSnap, err := s.store.ReadConfigSnapshot(configPath, mo.None[MCPServerSpec]())
	if err != nil {
		return nil, err
	}

	hooksPlan, err := s.store.PlanHooksUninstall(hooksPath, s.buildHooksUninstallSpec())
	if err != nil {
		return nil, err
	}

	if !cfgSnap.HasMCP && !hooksPlan.Changed && len(profilePlan.managedPaths) == 0 {
		return uninstallUnchangedActions(configPath, hooksPath, profilePlan.targetPath), nil
	}

	if opts.DryRun {
		return s.runUninstallDryRun(ctx, configDir, configPath, cfgSnap, hooksPlan, profilePlan)
	}

	configUpdated, err := s.applyUninstallRPCAndHooks(ctx, configDir, cfgSnap, hooksPlan)
	if err != nil {
		return nil, err
	}

	for _, path := range profilePlan.managedPaths {
		if rmErr := s.store.RemoveFile(path); rmErr != nil {
			return nil, rmErr
		}
	}

	profileActions := profileUninstallActions(profilePlan)
	actions := make([]setupuc.Action, 0, 2+len(profileActions)) //nolint:mnd // Config, hooks, and profile actions.
	actions = append(actions,
		setupuc.Action{
			Kind: uninstallFileAction(configUpdated),
			Path: configPath,
		},
		setupuc.Action{
			Kind: uninstallFileAction(hooksPlan.Changed),
			Path: hooksPath,
		},
	)
	return append(actions, profileActions...), nil
}

// runUninstallDryRun verifies app-server reachability in a temp dir and returns planned uninstall actions.
func (s *Service) runUninstallDryRun(
	ctx context.Context,
	configDir, configPath string,
	cfgSnap ConfigSnapshot,
	hooksPlan HooksPlan,
	profilePlan plannedProfileUninstall,
) ([]setupuc.Action, error) {
	configChanged, err := s.checkUninstallDryRunConfigChanged(ctx, configDir, cfgSnap, hooksPlan)
	if err != nil {
		return nil, err
	}

	profileActions := profileUninstallActions(profilePlan)
	actions := make([]setupuc.Action, 0, 2+len(profileActions)) //nolint:mnd // Config, hooks, and profile actions.
	actions = append(actions,
		setupuc.Action{
			Kind: uninstallFileAction(configChanged),
			Path: configPath,
		},
		setupuc.Action{
			Kind: uninstallFileAction(hooksPlan.Changed),
			Path: hooksPlan.Path,
		},
	)
	return append(actions, profileActions...), nil
}

// checkUninstallDryRunConfigChanged verifies app-server reachability in a temp dir when config.toml may change.
func (s *Service) checkUninstallDryRunConfigChanged(
	ctx context.Context,
	configDir string,
	cfgSnap ConfigSnapshot,
	hooksPlan HooksPlan,
) (bool, error) {
	needRPC := cfgSnap.HasMCP || (hooksPlan.Changed && len(cfgSnap.HooksState) > 0)
	if !needRPC {
		return false, nil
	}
	tmpDir, canonTmpDir, cleanup, err := s.store.CreateDryRunTempDir()
	if err != nil {
		return false, err
	}
	defer cleanup()

	session, err := s.appServer.Start(ctx, tmpDir)
	if err != nil {
		return false, err
	}
	defer session.Close()

	if cfgSnap.HasMCP {
		session.Close()
		return true, nil
	}
	stateChanged, err := s.dryRunUninstallHooksStateChanged(
		ctx,
		session,
		tmpDir,
		canonTmpDir,
		configDir,
		hooksPlan,
		cfgSnap,
	)
	if err != nil {
		return false, err
	}
	session.Close()
	return stateChanged, nil
}

// applyUninstallRPCAndHooks updates hooks.json and config.toml via app-server, restoring hooks.json on RPC failure.
func (s *Service) applyUninstallRPCAndHooks(
	ctx context.Context,
	configDir string,
	cfgSnap ConfigSnapshot,
	hooksPlan HooksPlan,
) (bool, error) {
	needRPC := cfgSnap.HasMCP || (hooksPlan.Changed && len(cfgSnap.HooksState) > 0)
	if !needRPC {
		if hooksPlan.Changed {
			if err := s.store.WriteFile(hooksPlan.Path, hooksPlan.Updated); err != nil {
				return false, err
			}
		}
		return false, nil
	}

	session, err := s.appServer.Start(ctx, configDir)
	if err != nil {
		return false, err
	}
	defer session.Close()

	var beforeHooks []HookEntry
	if hooksPlan.Changed {
		beforeHooks, err = session.HooksList(ctx, configDir)
		if err != nil {
			return false, err
		}
	}

	hooksWritten := false
	if hooksPlan.Changed {
		if writeErr := s.store.WriteFile(hooksPlan.Path, hooksPlan.Updated); writeErr != nil {
			return false, writeErr
		}
		hooksWritten = true
	}

	edits, err := s.computeUninstallConfigEdits(ctx, session, configDir, cfgSnap, hooksPlan.Changed, beforeHooks)
	if err != nil {
		return false, s.restoreHooksOnError(hooksPlan, hooksWritten, err)
	}
	if len(edits) > 0 {
		if writeErr := session.ConfigBatchWrite(ctx, edits); writeErr != nil {
			return false, s.restoreHooksOnError(hooksPlan, hooksWritten, writeErr)
		}
	}
	session.Close()
	return len(edits) > 0, nil
}

// restoreHooksOnError restores original hooks.json bytes best-effort if uninstall fails after writing hooks.json.
func (s *Service) restoreHooksOnError(hooksPlan HooksPlan, hooksWritten bool, cause error) error {
	if !hooksWritten {
		return cause
	}
	if restoreErr := s.store.WriteFile(hooksPlan.Path, hooksPlan.Original); restoreErr != nil {
		return errors.Join(cause, fmt.Errorf("restore %s after failure: %w", hooksPlan.Path, restoreErr))
	}
	return cause
}

// dryRunUninstallHooksStateChanged determines in a disposable temp dir whether hooks.state edits would occur.
func (s *Service) dryRunUninstallHooksStateChanged(
	ctx context.Context,
	session RPCSession,
	tmpDir, canonTmpDir, configDir string,
	hooksPlan HooksPlan,
	cfgSnap ConfigSnapshot,
) (bool, error) {
	canonHooksPath := s.store.CanonicalHooksPath(filepath.Join(configDir, hooksConfigFileName))
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)

	if err := s.store.WriteFile(tmpHooksPath, hooksPlan.Original); err != nil {
		return false, err
	}
	beforeRaw, err := session.HooksList(ctx, tmpDir)
	if err != nil {
		return false, err
	}
	if writeErr := s.store.WriteFile(tmpHooksPath, hooksPlan.Updated); writeErr != nil {
		return false, writeErr
	}
	afterRaw, err := session.HooksList(ctx, tmpDir)
	if err != nil {
		return false, err
	}
	before := remapHookEntries(beforeRaw, tmpDir, canonTmpDir, canonHooksPath)
	after := remapHookEntries(afterRaw, tmpDir, canonTmpDir, canonHooksPath)
	edits, err := s.buildUninstallHooksStateEdits(before, after, cfgSnap.HooksState)
	if err != nil {
		return false, err
	}
	return len(edits) > 0, nil
}
