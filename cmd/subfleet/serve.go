package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/config/env"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

const (
	// configFlagDescription describes the path accepted by the CLI.
	configFlagDescription = "Path to the daemon YAML configuration."

	// listening is the startup event emitted once the daemon is ready to accept connections.
	listening = "subfleet listening"
)

// serveCmd defines the flags for starting the local daemon.
type serveCmd struct {
	// Config overrides the path to the daemon YAML configuration file.
	Config string `help:"${config_help}" placeholder:"PATH" short:"c"`
}

// daemonConfigPath applies flag, environment and default precedence for daemon commands.
func daemonConfigPath(override string) (string, error) {
	cfgEnv, err := env.ReadEnvironment()
	if err != nil {
		return "", fmt.Errorf("load process configuration: %w", err)
	}
	return cmp.Or(override, cfgEnv.ConfigPath, env.DefaultPath), nil
}

// Run starts the daemon and keeps the selected path fixed for reloads.
func (c *serveCmd) Run(ctx context.Context, rt *cliRuntime) error {
	configPath, err := daemonConfigPath(c.Config)
	if err != nil {
		return err
	}
	load := func() (policy.Config, error) { return app.LoadConfig(configPath) }
	cfg, err := load()
	if err != nil {
		return err
	}
	level, closeLogging, err := app.ConfigureLogging(cfg, rt.stderr)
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
		"web_mode", daemon.WebMode(),
		"web_addr", daemon.WebAddr(),
		"version", appVersion,
		"config", configPath,
		"state_dir", cfg.StateDir,
		"log_level", cfg.LogLevel,
		"backends", len(cfg.Backends),
		"agents", len(cfg.Agents),
	)
	return errors.Join(daemon.Serve(ctx), closeLogging())
}
