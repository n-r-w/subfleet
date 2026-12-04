//go:build integration

package tests

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
	"github.com/n-r-w/subfleet-go/tests/internal/mcp"
)

// stdioConnector builds the bridge at most once when no shared race binary was provided.
func stdioConnector(t *testing.T) func(context.Context, *runtimeCase, mcp.StdioRequest) (any, error) {
	t.Helper()
	binary := sync.OnceValues(func() (string, error) {
		if *harness.BuiltDaemon != "" {
			return *harness.BuiltDaemon, nil
		}
		path := filepath.Join(t.TempDir(), "subfleet")
		const build = "build"
		cmd := exec.CommandContext(t.Context(), "go", build, "-race", "-o", path, "../cmd/subfleet")
		if output, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("build stdio fixture: %w: %s", err, output)
		}
		return path, nil
	})
	return func(ctx context.Context, h *runtimeCase, in mcp.StdioRequest) (any, error) {
		path, err := binary()
		if err != nil {
			return nil, err
		}
		return h.clients.ConnectStdio(ctx, h.dir, path, h.daemon.Endpoint(), in)
	}
}
