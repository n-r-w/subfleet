// Command subfleet runs the local daemon, its MCP stdio bridge, and the watch monitor.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/client"
)

// version is populated at build time via -ldflags "-X main.version=...".
var version = ""

const (
	// appName is the CLI binary name displayed in help and errors.
	appName = "subfleet"

	// appDescription summarizes the Subfleet CLI in root help output.
	appDescription = "Local MCP daemon and CLI tools for heterogeneous coding subagents."
)

type cliRuntime struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

type earlyExitError struct{}

// Error implements error for clean non-failing exits such as --help and --version.
func (earlyExitError) Error() string {
	return ""
}

type helpFlag bool

// BeforeReset prints context-sensitive usage to stderr and exits cleanly without calling os.Exit.
func (helpFlag) BeforeReset(ctx *kong.Context) error {
	if err := ctx.PrintUsage(false); err != nil {
		return err
	}
	return earlyExitError{}
}

type versionFlag bool

// BeforeReset prints the resolved application version to stdout and exits cleanly.
func (versionFlag) BeforeReset(rt *cliRuntime) error {
	if _, err := fmt.Fprintln(rt.stdout, currentVersion()); err != nil {
		return err
	}
	return earlyExitError{}
}

type rootCLI struct {
	Help    helpFlag    `help:"Show context-sensitive help."            name:"help"    short:"h"`
	Version versionFlag `help:"Print the application version and exit." name:"version" short:"v"`

	Serve serveCmd `cmd:"" help:"Start the local Subfleet daemon."`
	MCP   mcpCmd   `cmd:"" help:"Run the MCP stdio bridge to a running daemon."`
	Watch watchCmd `cmd:"" help:"Monitor project sessions and workflow runs."`
	Setup setupCmd `cmd:"" help:"Configure an orchestrator client's MCP and hook files."`
	Hook  hookCmd  `cmd:"" help:"Process one orchestrator client lifecycle hook event."`
}

// main ties the selected mode to process signals and reports startup or runtime errors.
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runWithStdin(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	cancel()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run dispatches the selected mode with process stdin.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return runWithStdin(ctx, args, os.Stdin, stdout, stderr)
}

// runWithStdin parses arguments and dispatches the selected command without global stream mutations.
func runWithStdin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if stdin == nil {
		stdin = os.Stdin
	}
	rt := &cliRuntime{
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}

	var cli rootCLI
	parser, err := kong.New(
		&cli,
		kong.Name(appName),
		kong.Description(appDescription),
		kong.Writers(stderr, stderr),
		kong.NoDefaultHelp(),
		kong.Exit(func(int) {}),
		kong.Bind(rt),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Vars{
			"default_url":           config.DefaultDaemonURL(),
			"config_help":           configFlagDescription,
			"url_help":              urlFlagDescription,
			"managed_by_hooks_help": managedByHooksFlagDescription,
			"hook_managed_help":     hookManagedByHooksFlagDescription,
			"agent_help":            agentFlagDescription,
			"list_themes_help":      listThemesDescription,
			"dry_run_help":          dryRunFlagDescription,
			"uninstall_help":        uninstallFlagDescription,
			"config_dir_help":       configDirFlagDescription,
			"setup_config_help":     setupConfigFlagDescription,
			"state_dir_help":        stateDirFlagDescription,
		},
	)
	if err != nil {
		return err
	}

	parsed, err := parser.Parse(args)
	if err != nil {
		if errors.Is(err, earlyExitError{}) {
			return nil
		}
		if hookShouldFailOpen(err) {
			_, _ = io.WriteString(stdout, client.EmptyHookReply)
			return nil
		}
		return err
	}

	return parsed.Run()
}
