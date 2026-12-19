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

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// version is populated at build time via -ldflags "-X main.version=...".
var version = ""

const (
	// appName is the CLI binary name displayed in help and errors.
	appName = "subfleet"

	// appDescription summarizes the Subfleet CLI in root help output.
	appDescription = "Local MCP daemon and CLI tools for heterogeneous coding subagents."
)

// cliRuntime carries the I/O streams bound to a single CLI invocation.
type cliRuntime struct {
	// stdin supplies input for commands such as hook.
	stdin io.Reader
	// stdout receives normal command output.
	stdout io.Writer
	// stderr receives help text and diagnostic output.
	stderr io.Writer
}

// earlyExitError signals a clean, non-failing exit such as --help or --version.
type earlyExitError struct{}

// Error implements error for clean non-failing exits such as --help and --version.
func (earlyExitError) Error() string {
	return ""
}

// helpFlag triggers context-sensitive usage output without calling os.Exit.
type helpFlag bool

// BeforeReset prints context-sensitive usage to stderr and exits cleanly without calling os.Exit.
func (helpFlag) BeforeReset(ctx *kong.Context) error {
	if err := ctx.PrintUsage(false); err != nil {
		return err
	}
	return earlyExitError{}
}

// versionFlag prints the resolved application version and exits cleanly.
type versionFlag bool

// BeforeReset prints the resolved application version to stdout and exits cleanly.
func (versionFlag) BeforeReset(rt *cliRuntime) error {
	if _, err := fmt.Fprintln(rt.stdout, currentVersion()); err != nil {
		return err
	}
	return earlyExitError{}
}

// rootCLI defines the top-level flags and subcommands of the subfleet binary.
type rootCLI struct {
	// Help prints context-sensitive usage text and exits cleanly.
	Help helpFlag `help:"Show context-sensitive help." name:"help" short:"h"`
	// Version prints the application version and exits cleanly.
	Version versionFlag `help:"Print the application version and exit." name:"version" short:"v"`

	// Serve starts the local Subfleet daemon.
	Serve serveCmd `cmd:"" help:"Start the local Subfleet daemon."`
	// MCP runs the MCP stdio bridge to a running daemon.
	MCP mcpCmd `cmd:"" help:"Run the MCP stdio bridge to a running daemon."`
	// Watch monitors project sessions and workflow runs.
	Watch watchCmd `cmd:"" help:"Monitor project sessions and workflow runs."`
	// Setup configures an orchestrator client's MCP and hook files.
	Setup setupCmd `cmd:"" help:"Configure an orchestrator client's MCP and hook files."`
	// Hook processes one orchestrator client lifecycle hook event.
	Hook hookCmd `cmd:"" help:"Process one orchestrator client lifecycle hook event."`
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
			"default_url":           env.DefaultDaemonURL(),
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
			_, _ = io.WriteString(stdout, hook.EmptyHookReply)
			return nil
		}
		return err
	}

	return parsed.Run()
}
