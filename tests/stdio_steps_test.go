//go:build integration

package tests

import (
	"context"
	"slices"

	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/mcp"
)

// stdioConnector starts the bridge from the shared client executable.
func stdioConnector(
	binary func() (harness.ClientExecutable, error),
	managed bool,
) func(context.Context, *runtimeCase, mcp.StdioRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in mcp.StdioRequest) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		env := client.Env
		if managed {
			binding, err := h.codex.ManagedBridgeEnv()
			if err != nil {
				return nil, err
			}
			env = append(slices.Clone(env), binding)
		}
		return h.clients.ConnectStdio(ctx, h.dir, client.Path, h.daemon.Endpoint(), in, env...)
	}
}
