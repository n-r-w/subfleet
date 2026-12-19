package main

import (
	"cmp"
	"context"
	"fmt"
	"os"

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

// setupCmd defines the arguments and flags for installing or removing client setup files.
type setupCmd struct {
	// Client is the target orchestrator client name.
	Client string `arg:"" help:"Orchestrator client name."`
	// DryRun reports planned changes without modifying files.
	DryRun bool `help:"${dry_run_help}" short:"n"`
	// Uninstall removes Subfleet entries from client configuration.
	Uninstall bool `help:"${uninstall_help}"`
	// ConfigDir overrides the client configuration directory when non-empty.
	ConfigDir string `help:"${config_dir_help}" short:"c" placeholder:"PATH"`
	// Config overrides the path to the Subfleet configuration file.
	Config string `help:"${setup_config_help}" placeholder:"PATH"`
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
	client := setup.NewClient(c.Client)
	var agentOpt mo.Option[setup.OrchestratorAgent]
	if !c.Uninstall || client.Key != domainclient.Pi {
		loaded, loadErr := loadOrchestratorConfig(cmp.Or(c.Config, cfgEnv.ConfigPath), c.Uninstall)
		if loadErr != nil {
			return fmt.Errorf("load orchestrator agent configuration: %w", loadErr)
		}
		if cfg, ok := loaded.Get(); ok {
			agent, resolveErr := resolveSetupAgent(cfg, client.Key, c.Uninstall)
			if resolveErr != nil {
				return resolveErr
			}
			agentOpt = mo.Some(agent)
		}
	}
	return newSetupController().Run(ctx, setup.Request{
		Client:            client,
		BinaryPath:        "",
		ConfigDir:         c.ConfigDir,
		DryRun:            c.DryRun,
		Uninstall:         c.Uninstall,
		OrchestratorAgent: agentOpt,
	}, rt.stdout)
}

// loadOrchestratorConfig skips installation-only validation during uninstall.
func loadOrchestratorConfig(configPath string, uninstall bool) (mo.Option[config.OrchestratorAgent], error) {
	if uninstall {
		return config.LoadOrchestratorAgentForUninstall(configPath)
	}
	return config.LoadOrchestratorAgent(configPath, app.OrchestratorClientDecoders())
}

// resolveSetupAgent prepares only the selected client's settings and installation instructions.
func resolveSetupAgent(cfg config.OrchestratorAgent, key string, uninstall bool) (setup.OrchestratorAgent, error) {
	var body string
	if !uninstall {
		resolved, err := cfg.ResolvedBody()
		if err != nil {
			return setup.OrchestratorAgent{}, fmt.Errorf("resolve orchestrator instructions: %w", err)
		}
		body = resolved
	}
	raw, present := cfg.Clients[key]
	return setup.OrchestratorAgent{
		Name:            cfg.AgentName,
		HasInstructions: cfg.HasInstructions(),
		Body:            body,
		ClientSettings:  mo.TupleToOption(raw, present),
	}, nil
}
