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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/internal/config"
	"github.com/n-r-w/subfleet-go/internal/controller/bridge"
)

const (
	// mcpCommand attaches a stdio host to an already-running daemon.
	mcpCommand = "mcp"

	// urlFlag selects the daemon listener for the stdio bridge.
	urlFlag = "url"

	// urlFlagDescription describes the endpoint accepted by the bridge.
	urlFlagDescription = "URL of the running local daemon"
)

// runMCP serves protocol frames on stdout and leaves daemon state untouched.
func runMCP(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet(mcpCommand, flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String(urlFlag, config.DefaultDaemonURL(), urlFlagDescription)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected mcp arguments %q; %s", flags.Args(), usage)
	}
	identity, err := config.ReadBridgeEnvironment()
	if err != nil {
		return fmt.Errorf("load stdio bridge configuration: %w", err)
	}
	// Report a closed stdout as a write error so the bridge can still delete its HTTP session.
	signal.Ignore(syscall.SIGPIPE)
	transport := &mcp.IOTransport{Reader: os.Stdin, Writer: os.Stdout, MaxLineLength: 0}
	return bridge.Run(
		ctx,
		bridge.Options{Endpoint: *endpoint, Caller: identity.Caller, Depth: identity.Depth},
		transport,
	)
}
