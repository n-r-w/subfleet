//go:build integration

package tests

import (
	"context"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
	"github.com/n-r-w/subfleet-go/tests/internal/mcp"
)

// stdioConnector starts the bridge from the shared client executable.
func stdioConnector(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, mcp.StdioRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in mcp.StdioRequest) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		return h.clients.ConnectStdio(ctx, h.dir, client.Path, h.daemon.Endpoint(), in, client.Env...)
	}
}
