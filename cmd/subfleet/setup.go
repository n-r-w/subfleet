package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/client"
	"github.com/n-r-w/subfleet/internal/controller/client/antigravity"
)

const (
	// setupCommand configures an orchestrator client's MCP and hook files.
	setupCommand = "setup"

	// dryRunFlag previews configuration changes without writing files.
	dryRunFlag            = "dry-run"
	dryRunFlagDescription = "show planned changes without modifying files"

	// uninstallFlag removes Subfleet entries from client configuration files.
	uninstallFlag            = "uninstall"
	uninstallFlagDescription = "remove Subfleet entries from client configuration"

	// configDirFlag overrides the client's default configuration directory.
	configDirFlag            = "config-dir"
	configDirFlagDescription = "override the client configuration directory"
)

// newClientRegistry returns the supported orchestrator client adapters.
func newClientRegistry() *client.Registry {
	return client.NewRegistry(antigravity.New())
}

// runSetup parses setup flags and dispatches to the selected client adapter.
func runSetup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var clientName string
	flagArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		clientName = args[0]
		flagArgs = args[1:]
	}

	flags := flag.NewFlagSet(setupCommand, flag.ContinueOnError)
	dryRun := flags.Bool(dryRunFlag, false, dryRunFlagDescription)
	uninstall := flags.Bool(uninstallFlag, false, uninstallFlagDescription)
	configDir := flags.String(configDirFlag, "", configDirFlagDescription)
	if ok, err := parseFlags(flags, flagArgs, stderr); !ok {
		return err
	}

	remaining := flags.Args()
	if clientName == "" && len(remaining) > 0 {
		clientName = remaining[0]
		remaining = remaining[1:]
	}
	if clientName == "" || len(remaining) != 0 {
		return fmt.Errorf("expected <client>; %s", usage)
	}

	binaryPath := ""
	if !*uninstall {
		exe, err := resolveSubfleetBinary()
		if err != nil {
			return fmt.Errorf("resolve subfleet executable path: %w", err)
		}
		binaryPath = exe
	}

	return newClientRegistry().RunSetup(ctx, clientName, client.SetupOptions{
		BinaryPath: binaryPath,
		ConfigDir:  *configDir,
		DryRun:     *dryRun,
		Uninstall:  *uninstall,
	}, stdout)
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
