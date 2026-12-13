package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/controller/bridge"
)

const (
	// mcpCommand attaches a stdio host to an already-running daemon.
	mcpCommand = "mcp"

	// urlFlag selects the daemon listener for the stdio bridge.
	urlFlag = "url"

	// urlFlagDescription identifies the local endpoint for both clients.
	urlFlagDescription = "URL of the running local daemon"
)

// runMCP serves protocol frames on stdout and leaves daemon state untouched.
func runMCP(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet(mcpCommand, flag.ContinueOnError)
	const registrationURL = urlFlagDescription + " ending in /mcp?agent=name, /mcp?delegated=name or /mcp?delegated=*"
	endpoint := flags.String(urlFlag, "", registrationURL)
	if ok, err := parseFlags(flags, args, output); !ok {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected mcp arguments %q; %s", flags.Args(), usage)
	}

	// Report a closed stdout as a write error so the bridge can still delete its HTTP session.
	signal.Ignore(syscall.SIGPIPE)
	transport := &mcp.IOTransport{Reader: os.Stdin, Writer: os.Stdout, MaxLineLength: 0}
	return bridge.Run(
		ctx,
		bridge.Options{
			Endpoint: *endpoint,
		},
		transport,
	)
}
