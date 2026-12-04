package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/n-r-w/subfleet-go/internal/config"
	"github.com/n-r-w/subfleet-go/internal/controller/watch"
)

const (
	watchCommand = "watch"  // watchCommand monitors project sessions on an existing daemon.
	callerFlag   = "caller" // callerFlag selects the Operator caller policy for watch only.
	// callerFlagDescription explains how the optional watch caller affects visibility.
	callerFlagDescription = "caller label to apply to session visibility"
)

// runWatch parses the monitor options and gives the terminal to the watch client.
func runWatch(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet(watchCommand, flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String(urlFlag, config.DefaultDaemonURL(), urlFlagDescription)
	caller := flags.String(callerFlag, "", callerFlagDescription)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected watch arguments %q; %s", flags.Args(), usage)
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	return watch.Run(ctx, *endpoint, *caller, os.Stdin, os.Stdout)
}
