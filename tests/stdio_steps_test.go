//go:build integration

package tests

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
	"github.com/n-r-w/subfleet-go/tests/internal/mcp"
)

// clientExecutable describes the shared client binary and any coverage setting for its child processes.
type clientExecutable struct {
	path string
	env  []string
}

// fixtureBinary builds the client executable once when no shared race binary was provided.
func fixtureBinary(t *testing.T) func() (clientExecutable, error) {
	t.Helper()
	return sync.OnceValues(func() (clientExecutable, error) {
		if *harness.BuiltDaemon != "" {
			return clientExecutable{path: *harness.BuiltDaemon, env: nil}, nil
		}
		path := filepath.Join(t.TempDir(), "subfleet")
		const build, race, output, target = "build", "-race", "-o", "../cmd/subfleet"
		args := []string{build, race, output, path}
		var env []string
		const coverDirEnv, coverPkgEnv = "SUBFLEET_TEST_CLIENT_COVERDIR", "SUBFLEET_TEST_CLIENT_COVERPKG"
		if dir := os.Getenv(coverDirEnv); dir != "" && testing.CoverMode() != "" {
			const cover, coverPkg, goCoverDir = "-cover", "-coverpkg=", "GOCOVERDIR="
			args = append(args, cover, coverPkg+os.Getenv(coverPkgEnv))
			env = []string{goCoverDir + dir}
		}
		cmd := exec.CommandContext(t.Context(), "go", append(args, target)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			return clientExecutable{}, fmt.Errorf("build client fixture: %w: %s", err, output)
		}
		return clientExecutable{path: path, env: env}, nil
	})
}

// stdioConnector starts the bridge from the shared client executable.
func stdioConnector(
	binary func() (clientExecutable, error),
) func(context.Context, *runtimeCase, mcp.StdioRequest) (any, error) {
	return func(ctx context.Context, h *runtimeCase, in mcp.StdioRequest) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		return h.clients.ConnectStdio(ctx, h.dir, client.path, h.daemon.Endpoint(), in, client.env...)
	}
}
