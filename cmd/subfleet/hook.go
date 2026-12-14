package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/client"
)

const (
	// hookCommand processes one orchestrator client lifecycle hook event.
	hookCommand = "hook"

	// stateDirFlag overrides the local hook state directory (primarily for tests).
	stateDirFlag            = "state-dir"
	stateDirFlagDescription = "override the local hook state directory"
)

type hookCLIOptions struct {
	clientName string
	event      string
	endpoint   string
	stateDir   string
	helpOnly   bool
	failOpen   bool
}

// parseHookArgs parses positional client/event arguments and optional flags.
func parseHookArgs(args []string, stderr io.Writer) (hookCLIOptions, error) {
	var opts hookCLIOptions
	flagArgs := args
	if len(args) >= 2 && !strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[1], "-") {
		opts.clientName = args[0]
		opts.event = args[1]
		flagArgs = args[2:]
	}

	flags := flag.NewFlagSet(hookCommand, flag.ContinueOnError)
	endpoint := flags.String(urlFlag, config.DefaultDaemonURL(), urlFlagDescription)
	stateDir := flags.String(stateDirFlag, "", stateDirFlagDescription)
	if ok, err := parseFlags(flags, flagArgs, stderr); !ok {
		if err == nil {
			opts.helpOnly = true
			return opts, nil
		}
		if opts.clientName != "" && opts.event != "" {
			opts.failOpen = true
			return opts, nil
		}
		return opts, err
	}

	remaining := flags.Args()
	if opts.clientName == "" && len(remaining) >= 2 {
		opts.clientName = remaining[0]
		opts.event = remaining[1]
		remaining = remaining[2:]
	}
	if opts.clientName == "" || opts.event == "" || len(remaining) != 0 {
		return opts, fmt.Errorf("expected <client> <event>; %s", usage)
	}
	opts.endpoint = *endpoint
	opts.stateDir = strings.TrimSpace(*stateDir)
	return opts, nil
}

// runHook executes a client hook with strict fail-open semantics.
func runHook(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	opts, err := parseHookArgs(args, stderr)
	if err != nil {
		return err
	}
	if opts.helpOnly {
		return nil
	}
	if opts.failOpen {
		_, _ = io.WriteString(stdout, client.EmptyHookReply)
		return nil
	}

	boundSession, err := config.BridgeSessionID()
	if err != nil {
		_, _ = io.WriteString(stdout, client.EmptyHookReply)
		//nolint:nilerr // Hooks fail open with {} on malformed session binding.
		return nil
	}

	if opts.stateDir == "" {
		if defDir, dirErr := config.DefaultStateDir(); dirErr == nil {
			opts.stateDir = defDir
		}
	}
	if stdin == nil {
		stdin = os.Stdin
	}
	env := client.HookEnv{
		Stdin:        stdin,
		BoundSession: boundSession,
		Daemon:       client.NewDaemon(opts.endpoint, 0),
		Store:        client.NewStateStore(opts.stateDir),
	}
	return newClientRegistry().RunHook(ctx, opts.clientName, opts.event, env, stdout)
}
