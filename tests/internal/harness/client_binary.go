//go:build integration

package harness

import (
	"context"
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

// ClientBinary returns a function that caches one build in dir, or reuses the supplied executable.
func ClientBinary(dir, builtDaemon string) func(context.Context) (ClientExecutable, error) {
	var once sync.Once
	var client ClientExecutable
	var err error
	return func(ctx context.Context) (ClientExecutable, error) {
		once.Do(func() { client, err = buildClient(ctx, dir, builtDaemon) })
		return client, err
	}
}

// buildClient reuses an explicitly supplied executable or builds a race binary with the requested coverage.
func buildClient(ctx context.Context, dir, builtDaemon string) (ClientExecutable, error) {
	if builtDaemon != "" {
		return ClientExecutable{
			Path: builtDaemon,
			Env:  nil,
		}, nil
	}
	path := filepath.Join(dir, "subfleet")
	const goCommand, build, race, output, target = "go", "build", "-race", "-o", "../cmd/subfleet"
	args := []string{build, race, output, path}
	var env []string
	const coverDirEnv, coverPkgEnv = "SUBFLEET_TEST_CLIENT_COVERDIR", "SUBFLEET_TEST_CLIENT_COVERPKG"
	if coverDir := os.Getenv(coverDirEnv); coverDir != "" && testing.CoverMode() != "" {
		const cover, coverPkg, goCoverDir = "-cover", "-coverpkg=", "GOCOVERDIR="
		args = append(args, cover, coverPkg+os.Getenv(coverPkgEnv))
		env = []string{goCoverDir + coverDir}
	}
	cmd := exec.CommandContext(ctx, goCommand, append(args, target)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return ClientExecutable{}, fmt.Errorf("build client fixture: %w: %s", err, output)
	}
	return ClientExecutable{
		Path: path,
		Env:  env,
	}, nil
}
