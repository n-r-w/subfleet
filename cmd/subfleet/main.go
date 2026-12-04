// Command subfleet runs the local Subfleet daemon.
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

	"github.com/n-r-w/subfleet-go/internal/app"
	"github.com/n-r-w/subfleet-go/internal/config"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

const (
	// serveCommand starts the local daemon.
	serveCommand = "serve"

	// configFlag overrides the process configuration path.
	configFlag = "config"

	// configFlagDescription describes the path accepted by the CLI.
	configFlagDescription = "path to the daemon YAML configuration"

	// usage describes the implemented command line.
	usage = "usage: subfleet serve [--config path]"

	// listening is the startup event emitted once the daemon is ready to accept connections.
	listening = "subfleet listening"

	// failed is the CLI failure event.
	failed = "subfleet failed"
)

// main ties daemon lifetime to process signals and reports startup or runtime errors.
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stderr)
	cancel()
	if err != nil {
		slog.ErrorContext(ctx, failed, "error", err)
		os.Exit(1)
	}
}

// run dispatches the serve command with configuration precedence CLI, environment, then default.
func run(ctx context.Context, args []string, output io.Writer) error {
	if len(args) == 0 || args[0] != serveCommand {
		return errors.New(usage)
	}
	env, err := config.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("load process configuration: %w", err)
	}
	flags := flag.NewFlagSet(serveCommand, flag.ContinueOnError)
	flags.SetOutput(output)
	path := flags.String(configFlag, env.ConfigPath, configFlagDescription)
	if parseErr := flags.Parse(args[1:]); parseErr != nil {
		if errors.Is(parseErr, flag.ErrHelp) {
			return nil
		}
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
	daemon, err := app.New(ctx, cfg, load, level)
	if err != nil {
		return errors.Join(err, closeLogging())
	}
	slog.InfoContext(ctx, listening, "address", daemon.Addr())
	return errors.Join(daemon.Serve(ctx), closeLogging())
}
