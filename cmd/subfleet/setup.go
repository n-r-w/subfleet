package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/setup"
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	aginfra "github.com/n-r-w/subfleet/internal/infra/setup/antigravity"
	claudeinfra "github.com/n-r-w/subfleet/internal/infra/setup/claude"
	codexinfra "github.com/n-r-w/subfleet/internal/infra/setup/codex"
	piinfra "github.com/n-r-w/subfleet/internal/infra/setup/pi"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	aguc "github.com/n-r-w/subfleet/internal/usecase/setup/antigravity"
	claudeuc "github.com/n-r-w/subfleet/internal/usecase/setup/claude"
	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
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

// newSetupController wires the host-client setup adapters, use cases, and CLI controller.
func newSetupController() *setup.Service {
	agInstaller := aguc.New(aginfra.NewStore())
	codexInstaller := codexuc.New(
		codexinfra.NewStore(os.Getenv(codexinfra.HomeEnvVar)),
		codexinfra.NewAppServer(),
		env.SessionIDEnv,
	)
	claudeInstaller := claudeuc.New(claudeinfra.NewStore(os.Getenv(claudeinfra.ConfigDirEnvVar)))
	piInstaller := piuc.New(piinfra.NewStore(os.Getenv(piinfra.HomeEnvVar)))
	return setup.New(setupuc.New(
		infrasetup.ResolveExecutablePath,
		agInstaller,
		claudeInstaller,
		codexInstaller,
		piInstaller,
	))
}

// Run dispatches client setup or uninstall to the selected client adapter.
func (c *setupCmd) Run(ctx context.Context, rt *cliRuntime) error {
	cfgEnv, err := env.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("read environment: %w", err)
	}
	configPath := cmp.Or(c.Config, cfgEnv.ConfigPath)
	var agentCfgOpt mo.Option[setup.OrchestratorConfig]
	if !c.Uninstall || !strings.EqualFold(strings.TrimSpace(c.Client), domainclient.Pi) {
		agentCfgOpt, err = loadOrchestratorConfig(configPath, c.Uninstall)
		if err != nil {
			return fmt.Errorf("load orchestrator agent configuration: %w", err)
		}
	}
	return newSetupController().RunCommand(ctx, setup.Command{
		Client:       c.Client,
		ConfigDir:    c.ConfigDir,
		DryRun:       c.DryRun,
		Uninstall:    c.Uninstall,
		Orchestrator: agentCfgOpt,
	}, rt.stdout)
}

// loadOrchestratorConfig loads the orchestrator section and maps it to the setup controller input DTO.
func loadOrchestratorConfig(configPath string, uninstall bool) (mo.Option[setup.OrchestratorConfig], error) {
	decoders := app.OrchestratorClientDecoders()
	var (
		agentCfgOpt mo.Option[config.OrchestratorAgent]
		err         error
	)
	if uninstall {
		agentCfgOpt, err = config.LoadOrchestratorAgentForUninstall(configPath, decoders)
	} else {
		agentCfgOpt, err = config.LoadOrchestratorAgent(configPath, decoders)
	}
	if err != nil {
		return mo.None[setup.OrchestratorConfig](), err
	}
	agentCfg, ok := agentCfgOpt.Get()
	if !ok {
		return mo.None[setup.OrchestratorConfig](), nil
	}
	return mo.Some(setup.OrchestratorConfig{
		Name:            agentCfg.AgentName,
		HasInstructions: agentCfg.HasInstructions(),
		ResolveBody:     agentCfg.ResolvedBody,
		Clients:         agentCfg.Clients,
	}), nil
}
