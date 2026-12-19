package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"

	"github.com/n-r-w/subfleet/internal/config/env"
	watchcfg "github.com/n-r-w/subfleet/internal/config/watch"
	"github.com/n-r-w/subfleet/internal/controller/watch"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/operatorclient"
	projectdirwatch "github.com/n-r-w/subfleet/internal/infra/projectdir/watch"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

const (
	// agentFlag selects the initiating agent for watch only.
	agentFlag = "agent"

	// agentFlagDescription explains how the optional watch agent affects visibility.
	agentFlagDescription = "Filter sessions, runs and errors by exact initiator (orchestrator for external clients)."

	// listThemesDescription explains how to discover monitor themes.
	listThemesDescription = "Print available watch themes and exit."

	// watchControlsHelp documents interactive keybindings in watch --help output.
	watchControlsHelp = "Controls:\n\n" +
		"  w: workflow runs   e: recent workflow errors   p: expand/fold history   q: quit\n" +
		"  Up/Down: select or scroll   Tab: switch panes   Page Up/Down: read details\n\n" +
		"Focus the journal to page through a storage error above the transcript."
)

// agentFilter validates and stores the single optional --agent flag value for watch.
type agentFilter string

// Decode validates one --agent value and rejects empty or repeated values.
func (a *agentFilter) Decode(ctx *kong.DecodeContext) error {
	var value string
	if err := ctx.Scan.PopValueInto(agentFlag, &value); err != nil {
		return err
	}
	if *a != "" || !policy.ValidAgentName(value) {
		return errors.New("expected a single valid agent name")
	}
	*a = agentFilter(value)
	return nil
}

// watchCmd defines the flags for the interactive watch monitor subcommand.
type watchCmd struct {
	// URL is the running local daemon base URL.
	URL string `default:"${default_url}" help:"${url_help}" short:"u"`
	// Agent filters sessions, runs, and errors by exact initiator name.
	Agent agentFilter `help:"${agent_help}" short:"a" placeholder:"NAME"`
	// ListThemes prints available watch themes and exits.
	ListThemes bool `help:"${list_themes_help}" short:"l"`
}

// Help appends interactive keybindings to the watch command help output.
func (watchCmd) Help() string {
	return watchControlsHelp
}

// Run prints available themes or gives the terminal to the watch client.
func (c *watchCmd) Run(ctx context.Context, rt *cliRuntime) error {
	if c.ListThemes {
		return watch.ListThemes(rt.stdout)
	}
	cfgEnv, err := env.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("load process configuration: %w", err)
	}
	preferences, err := watchcfg.LoadThemePreference(cfgEnv.ConfigPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	uc := watchuc.New(projectdirwatch.New(), operatorclient.NewOpener(c.URL, string(c.Agent)))
	return watch.New(uc).Run(ctx, watch.ThemePreference{
		Theme:      preferences.Theme,
		ConfigPath: preferences.Path,
	}, os.Stdin, os.Stdout)
}
