package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/watch"
	"github.com/n-r-w/subfleet/internal/repository/projectdir"
)

const (
	watchCommand = "watch"  // watchCommand monitors project sessions on an existing daemon.
	callerFlag   = "caller" // callerFlag selects the Operator caller policy for watch only.
	// callerFlagDescription explains how the optional watch caller affects visibility.
	callerFlagDescription = "caller label to apply to session visibility"
	// listThemesFlag prints available monitor themes without starting watch.
	listThemesFlag = "list-themes"
	// listThemesDescription explains how to discover monitor themes.
	listThemesDescription = "print available watch themes and exit"
)

// runWatch parses the monitor options and gives the terminal to the watch client.
func runWatch(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet(watchCommand, flag.ContinueOnError)
	endpoint := flags.String(urlFlag, config.DefaultDaemonURL(), urlFlagDescription)
	caller := flags.String(callerFlag, "", callerFlagDescription)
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
	return watch.Run(ctx, projectdir.New(), *endpoint, *caller, theme, os.Stdin, os.Stdout)
}
