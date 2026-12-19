//go:build integration

package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// ClientExecutable describes the shared client binary and any coverage setting for its child processes.
type ClientExecutable struct {
	// Path is the filesystem path to the subfleet executable.
	Path string
	// Env holds extra environment variables, such as GOCOVERDIR, passed to child processes.
	Env []string
}

// ClientBinary builds the client executable once when no shared race binary was provided.
func ClientBinary(t *testing.T, builtDaemon string) func() (ClientExecutable, error) {
	t.Helper()
	return sync.OnceValues(func() (ClientExecutable, error) {
		if builtDaemon != "" {
			return ClientExecutable{
				Path: builtDaemon,
				Env:  nil,
			}, nil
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
			return ClientExecutable{}, fmt.Errorf("build client fixture: %w: %s", err, output)
		}
		return ClientExecutable{
			Path: path,
			Env:  env,
		}, nil
	})
}
