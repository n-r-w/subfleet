package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/watch"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/repository/projectdir"
)

const (
	watchCommand = "watch" // watchCommand monitors project sessions, runs and errors on an existing daemon.
	agentFlag    = "agent" // agentFlag selects the initiating agent for watch only.
	// agentFlagDescription explains how the optional watch agent affects visibility.
	agentFlagDescription = "filter sessions, runs and errors by exact initiator (orchestrator for external clients)"
	// listThemesFlag prints available monitor themes without starting watch.
	listThemesFlag = "list-themes"
	// listThemesDescription explains how to discover monitor themes.
	listThemesDescription = "print available watch themes and exit"
)

// runWatch parses the monitor options and gives the terminal to the watch client.
func runWatch(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet(watchCommand, flag.ContinueOnError)
	usageFlags := flags.Usage
	flags.Usage = func() {
		const controls = "\nw: workflow runs   e: recent workflow errors   p: expand/fold history   q: quit\n" +
			"Up/Down: select or scroll   Tab: switch panes   Page Up/Down: read details\n" +
			"Focus the journal to page through a storage error above the transcript."
		usageFlags()
		_, _ = fmt.Fprintln(flags.Output(), controls)
	}
	endpoint := flags.String(urlFlag, config.DefaultDaemonURL(), urlFlagDescription)
	var agent string
	flags.Func(agentFlag, agentFlagDescription, func(value string) error {
		if agent != "" || !policy.ValidAgentName(value) {
			return errors.New("expected a single valid agent name")
		}
		agent = value
		return nil
	})
	listThemes := flags.Bool(listThemesFlag, false, listThemesDescription)
	if ok, err := parseFlags(flags, args, output); !ok {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected watch arguments %q; %s", flags.Args(), usage)
	}
	if *listThemes {
		_, err := fmt.Fprintln(os.Stdout, strings.Join(watch.ThemeNames(), "\n"))
		return err
	}
	env, err := config.ReadEnvironment()
	if err != nil {
		return fmt.Errorf("load process configuration: %w", err)
	}
	preferences, err := config.LoadWatchTheme(env.ConfigPath)
	if err != nil {
		return err
	}
	theme, err := watch.SelectTheme(preferences.Theme.OrElse(watch.DefaultTheme))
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
	return watch.Run(ctx, projectdir.New(), *endpoint, agent, theme, os.Stdin, os.Stdout)
}
