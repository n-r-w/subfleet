package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/setup"
	setupantigravity "github.com/n-r-w/subfleet/internal/controller/setup/antigravity"
	setupcodex "github.com/n-r-w/subfleet/internal/controller/setup/codex"
)

const (
	// dryRunFlagDescription describes the dry-run option for setup.
	dryRunFlagDescription = "Show planned changes without modifying files."

	// uninstallFlagDescription describes the uninstall option for setup.
	uninstallFlagDescription = "Remove Subfleet entries from client configuration."

	// configDirFlagDescription describes the configuration directory override for setup.
	configDirFlagDescription = "Override the client configuration directory."

	// setupConfigFlagDescription describes the Subfleet config file override for setup.
	setupConfigFlagDescription = "Path to the Subfleet configuration file."
)

type setupCmd struct {
	Client    string `arg:"" help:"Orchestrator client name."`
	DryRun    bool   `       help:"${dry_run_help}"           short:"n"`
	Uninstall bool   `       help:"${uninstall_help}"`
	ConfigDir string `       help:"${config_dir_help}"        short:"c" placeholder:"PATH"`
	Config    string `       help:"${setup_config_help}"                placeholder:"PATH"`
}

// newSetupRegistry returns the supported orchestrator client setup adapters.
func newSetupRegistry() *setup.Registry {
	return setup.NewRegistry(setupantigravity.New(), setupcodex.New())
}

// Run dispatches client setup or uninstall to the selected client adapter.
func (c *setupCmd) Run(ctx context.Context, rt *cliRuntime) error {
	cfgEnv, err := env.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("read environment: %w", err)
	}
	configPath := cmp.Or(c.Config, cfgEnv.ConfigPath)
	clientDecoders := app.OrchestratorClientDecoders()
	var agentCfgOpt mo.Option[config.OrchestratorAgent]
	if c.Uninstall {
		agentCfgOpt, err = config.LoadOrchestratorAgentForUninstall(configPath, clientDecoders)
	} else {
		agentCfgOpt, err = config.LoadOrchestratorAgent(configPath, clientDecoders)
	}
	if err != nil {
		return fmt.Errorf("load orchestrator agent configuration: %w", err)
	}

	binaryPath := ""
	if !c.Uninstall {
		exe, exeErr := resolveSubfleetBinary()
		if exeErr != nil {
			return fmt.Errorf("resolve subfleet executable path: %w", exeErr)
		}
		binaryPath = exe
	}

	agentOpt, err := buildOrchestratorSetupOptions(agentCfgOpt, c.Client, c.Uninstall)
	if err != nil {
		return err
	}

	return newSetupRegistry().RunSetup(ctx, c.Client, setup.Options{
		BinaryPath:        binaryPath,
		ConfigDir:         c.ConfigDir,
		DryRun:            c.DryRun,
		Uninstall:         c.Uninstall,
		OrchestratorAgent: agentOpt,
	}, rt.stdout)
}

// buildOrchestratorSetupOptions maps loaded orchestrator agent config into client setup options.
func buildOrchestratorSetupOptions(
	agentCfgOpt mo.Option[config.OrchestratorAgent],
	clientName string,
	uninstall bool,
) (mo.Option[setup.OrchestratorAgent], error) {
	agentCfg, ok := agentCfgOpt.Get()
	if !ok {
		return mo.None[setup.OrchestratorAgent](), nil
	}
	body := ""
	if !uninstall {
		resolvedBody, resolveErr := agentCfg.ResolvedBody()
		if resolveErr != nil {
			return mo.None[setup.OrchestratorAgent](),
				fmt.Errorf("resolve orchestrator instructions: %w", resolveErr)
		}
		body = resolvedBody
	}
	clientSettingsOpt := mo.None[[]byte]()
	if raw, hasClient := agentCfg.Clients[strings.ToLower(strings.TrimSpace(clientName))]; hasClient {
		clientSettingsOpt = mo.Some(raw)
	}
	return mo.Some(setup.OrchestratorAgent{
		Name:            agentCfg.AgentName,
		HasInstructions: agentCfg.HasInstructions(),
		Body:            body,
		ClientSettings:  clientSettingsOpt,
	}), nil
}

// resolveSubfleetBinary returns the absolute path of the current subfleet executable.
func resolveSubfleetBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		return resolved, nil
	}
	return exe, nil
}
