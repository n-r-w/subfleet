// Command subfleet runs the local daemon, its MCP stdio bridge, and the watch monitor.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/config"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// version is populated at build time via -ldflags "-X main.version=...".
var version = ""

const (
	// serveCommand starts the local daemon.
	serveCommand = "serve"

	// versionFlag prints the application version and exits.
	versionFlag = "-version"

	// versionLongFlag is the double-dash alias for versionFlag.
	versionLongFlag = "--version"

	// configFlag overrides the process configuration path.
	configFlag = "config"

	// configFlagDescription describes the path accepted by the CLI.
	configFlagDescription = "path to the daemon YAML configuration"

	// usage describes the implemented command line.
	usage = "usage: subfleet serve [--config path] | subfleet mcp [--url daemon-url] | " +
		"subfleet watch [--url daemon-url] [--agent name] | subfleet watch --" + listThemesFlag +
		" | subfleet " + setupCommand + " <client> [--dry-run] [--uninstall] [--config-dir path]" +
		" | subfleet " + hookCommand + " <client> <event> [--url daemon-url]" +
		" | subfleet " + versionFlag

	// listening is the startup event emitted once the daemon is ready to accept connections.
	listening = "subfleet listening"
)

// main ties the selected mode to process signals and reports startup or runtime errors.
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run dispatches the selected mode without starting a daemon for client commands.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case serveCommand:
		return runServe(ctx, args[1:], stderr)
	case mcpCommand:
		return runMCP(ctx, args[1:], stderr)
	case watchCommand:
		return runWatch(ctx, args[1:], stderr)
	case setupCommand:
		return runSetup(ctx, args[1:], stdout, stderr)
	case hookCommand:
		return runHook(ctx, args[1:], os.Stdin, stdout, stderr)
	case versionFlag, versionLongFlag:
		if len(args) != 1 {
			return fmt.Errorf("unexpected version arguments %q; %s", args[1:], usage)
		}
		_, err := fmt.Fprintln(stdout, currentVersion())
		return err
	default:
		return errors.New(usage)
	}
}

// parseFlags reports whether the command should continue after parsing or printing help.
func parseFlags(flags *flag.FlagSet, args []string, output io.Writer) (bool, error) {
	// Let main print returned failures; only an explicit help request prints usage.
	flags.SetOutput(io.Discard)
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		flags.SetOutput(output)
		flags.Usage()
		return false, nil
	}
	return err == nil, err
}

// runServe selects the daemon configuration in CLI, environment, then default order.
func runServe(ctx context.Context, args []string, output io.Writer) error {
	env, err := config.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("load process configuration: %w", err)
	}
	flags := flag.NewFlagSet(serveCommand, flag.ContinueOnError)
	path := flags.String(configFlag, env.ConfigPath, configFlagDescription)
	if ok, parseErr := parseFlags(flags, args, output); !ok {
		return parseErr
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected serve arguments %q; %s", flags.Args(), usage)
	}
	configPath := cmp.Or(*path, config.DefaultPath)
	load := func() (policy.Config, error) { return app.LoadConfig(configPath) }
	cfg, err := load()
	if err != nil {
		return err
	}
	level, closeLogging, err := app.ConfigureLogging(cfg, output)
	if err != nil {
		return err
	}
	appVersion := currentVersion()
	daemon, err := app.New(ctx, cfg, load, level, appVersion)
	if err != nil {
		return errors.Join(err, closeLogging())
	}
	slog.InfoContext(
		ctx,
		listening,
		"address", daemon.Addr(),
		"version", appVersion,
		"config", configPath,
		"state_dir", cfg.StateDir,
		"log_level", cfg.LogLevel,
		"backends", len(cfg.Backends),
		"agents", len(cfg.Agents),
	)
	return errors.Join(daemon.Serve(ctx), closeLogging())
}
