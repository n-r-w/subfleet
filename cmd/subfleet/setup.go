package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/controller/client"
	"github.com/n-r-w/subfleet/internal/controller/client/antigravity"
)

const (
	// dryRunFlagDescription describes the dry-run option for setup.
	dryRunFlagDescription = "Show planned changes without modifying files."

	// uninstallFlagDescription describes the uninstall option for setup.
	uninstallFlagDescription = "Remove Subfleet entries from client configuration."

	// configDirFlagDescription describes the configuration directory override for setup.
	configDirFlagDescription = "Override the client configuration directory."
)

type setupCmd struct {
	Client    string `arg:"" help:"Orchestrator client name."`
	DryRun    bool   `       help:"${dry_run_help}"           short:"n"`
	Uninstall bool   `       help:"${uninstall_help}"`
	ConfigDir string `       help:"${config_dir_help}"        short:"c" placeholder:"PATH"`
}

// newClientRegistry returns the supported orchestrator client adapters.
func newClientRegistry() *client.Registry {
	return client.NewRegistry(antigravity.New())
}

// Run dispatches client setup or uninstall to the selected client adapter.
func (c *setupCmd) Run(ctx context.Context, rt *cliRuntime) error {
	binaryPath := ""
	if !c.Uninstall {
		exe, err := resolveSubfleetBinary()
		if err != nil {
			return fmt.Errorf("resolve subfleet executable path: %w", err)
		}
		binaryPath = exe
	}

	return newClientRegistry().RunSetup(ctx, c.Client, client.SetupOptions{
		BinaryPath: binaryPath,
		ConfigDir:  c.ConfigDir,
		DryRun:     c.DryRun,
		Uninstall:  c.Uninstall,
	}, rt.stdout)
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
