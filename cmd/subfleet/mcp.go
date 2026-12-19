package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/controller/bridge"
	"github.com/n-r-w/subfleet/internal/infra/mcpbridge"
	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

const (
	// urlFlagDescription identifies the local endpoint for client commands.
	urlFlagDescription = "URL of the running local daemon."

	// managedByHooksFlagDescription explains discovery tool filtering when lifecycle hooks are enabled.
	managedByHooksFlagDescription = "Hide discovery tools (init, subagent_list, workflow_list) from tools/list."
)

// mcpCmd defines the flags for the MCP stdio bridge subcommand.
type mcpCmd struct {
	// URL is the running local daemon base URL.
	URL string `default:"${default_url}" help:"${url_help}" short:"u"`
	// ManagedByHooks hides discovery tools from tools/list when hooks manage them.
	ManagedByHooks bool `help:"${managed_by_hooks_help}"`
}

// Run serves protocol frames on stdout and leaves daemon state untouched.
func (c *mcpCmd) Run(ctx context.Context) error {
	sessionID, err := env.BridgeSessionID()
	if err != nil {
		return err
	}

	proof := env.ManagedProof()
	if value, ok := proof.Get(); ok && (sessionID.IsSome() || strings.TrimSpace(value) == "") {
		return errors.New("invalid or conflicting Subfleet managed binding")
	}
	// Report a closed stdout as a write error so the bridge can still delete its HTTP session.
	signal.Ignore(syscall.SIGPIPE)
	transport := &mcp.IOTransport{Reader: os.Stdin, Writer: os.Stdout, MaxLineLength: 0}
	upstream := mcpbridge.New(mcpbridge.Options{
		Endpoint:       c.URL,
		SessionID:      sessionID,
		ManagedProof:   proof,
		ManagedByHooks: c.ManagedByHooks,
	})
	svc := bridge.New(bridgeuc.New(upstream, 0))
	return svc.Run(ctx, transport)
}
