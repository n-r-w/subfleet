package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/watch"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
)

const (
	// agentFlag selects the initiating agent for watch only.
	agentFlag = "agent"

	// agentFlagDescription explains how the optional watch agent affects visibility.
	agentFlagDescription = "Filter sessions, runs and errors by exact initiator (orchestrator for external clients)."

	// listThemesFlag prints available monitor themes without starting watch.
	listThemesFlag = "list-themes"

	// listThemesDescription explains how to discover monitor themes.
	listThemesDescription = "Print available watch themes and exit."

	// watchControlsHelp documents interactive keybindings in watch --help output.
	watchControlsHelp = "Controls:\n\n" +
		"  w: workflow runs   e: recent workflow errors   p: expand/fold history   q: quit\n" +
		"  Up/Down: select or scroll   Tab: switch panes   Page Up/Down: read details\n\n" +
		"Focus the journal to page through a storage error above the transcript."
)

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

type watchCmd struct {
	URL        string      `default:"${default_url}" help:"${url_help}"         short:"u"`
	Agent      agentFilter `                         help:"${agent_help}"       short:"a" placeholder:"NAME"`
	ListThemes bool        `                         help:"${list_themes_help}" short:"l"`
}

// Help appends interactive keybindings to the watch command help output.
func (watchCmd) Help() string {
	return watchControlsHelp
}

// Run prints available themes or gives the terminal to the watch client.
func (c *watchCmd) Run(ctx context.Context, rt *cliRuntime) error {
	if c.ListThemes {
		_, err := fmt.Fprintln(rt.stdout, strings.Join(theme.Names(), "\n"))
		return err
	}
	cfgEnv, err := env.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("load process configuration: %w", err)
	}
	preferences, err := watch.LoadThemePreference(cfgEnv.ConfigPath)
	if err != nil {
		return err
	}
	selectedTheme, err := theme.Select(preferences.Theme.OrElse(theme.Default))
	if err != nil {
		return fmt.Errorf(
			"configuration %q: %w; run sfw --%s to list available themes",
			preferences.Path,
			err,
			listThemesFlag,
		)
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	dirs := projectdir.New()
	resolveScope := func(ctx context.Context, cwd string) (string, mo.Option[string], error) {
		physical, resolveErr := dirs.ResolveWorkingDirectory(cwd)
		if resolveErr != nil {
			return "", mo.None[string](), fmt.Errorf("resolve watch directory: %w", resolveErr)
		}
		gitCommonDir, gitErr := dirs.ResolveGitCommonDir(ctx, physical)
		if gitErr != nil {
			return "", mo.None[string](), gitErr
		}
		return physical, gitCommonDir, nil
	}
	return watch.Run(ctx, resolveScope, c.URL, string(c.Agent), selectedTheme, os.Stdin, os.Stdout)
}
