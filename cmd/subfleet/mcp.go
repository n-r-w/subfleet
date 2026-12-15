package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/bridge"
)

const (
	// urlFlagDescription identifies the local endpoint for client commands.
	urlFlagDescription = "URL of the running local daemon."

	// managedByHooksFlagDescription explains discovery tool filtering when lifecycle hooks are enabled.
	managedByHooksFlagDescription = "Hide discovery tools (init, subagent_list, workflow_list) from tools/list."
)

type mcpCmd struct {
	URL            string `default:"${default_url}" help:"${url_help}"              short:"u"`
	ManagedByHooks bool   `                         help:"${managed_by_hooks_help}"`
}

// Run serves protocol frames on stdout and leaves daemon state untouched.
func (c *mcpCmd) Run(ctx context.Context) error {
	sessionID, err := env.BridgeSessionID()
	if err != nil {
		return err
	}

	// Report a closed stdout as a write error so the bridge can still delete its HTTP session.
	signal.Ignore(syscall.SIGPIPE)
	transport := &mcp.IOTransport{Reader: os.Stdin, Writer: os.Stdout, MaxLineLength: 0}
	return bridge.Run(
		ctx,
		bridge.Options{
			Endpoint:       c.URL,
			SessionID:      sessionID,
			ManagedByHooks: c.ManagedByHooks,
		},
		transport,
	)
}
