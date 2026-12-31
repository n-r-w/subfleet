//go:build integration

package pi

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// titleCLI simulates a deterministic one-shot Pi title generator without calling a real model.
//
//go:embed title_cli.sh
var titleCLI []byte

// PrepareChatTitle installs a managed Pi chat peer alongside a deterministic one-shot Pi title generator
// and two project subdirectories for per-project override testing.
func PrepareChatTitle(dir, client string) (any, error) {
	const config = `server: {port: 0, state_dir: state}
backends:
  root:
    type: pi
    bin: %q
    session_dir: %q
    env: {QUEUE_CLIENT: %q}
  titler:
    type: pi
    bin: %q
    env: {TITLE_FIXTURE_DIR: %q}
orchestrator:
  managed: {coding: {backend: root, instructions: Shared}}
`
	queueBin := filepath.Join(dir, "queue.mjs")
	titleBin := filepath.Join(dir, "title-cli.sh")
	paths := map[string]string{"cwd": dir}
	for _, sub := range []string{"c1", "c2", "c3", "c4", "c5", "c6", "alpha", "beta"} {
		subDir := filepath.Join(dir, sub)
		if err := os.MkdirAll(subDir, 0o700); err != nil {
			return nil, err
		}
		paths[sub] = subDir
	}
	if err := testfs.WriteExecutable(queueBin, queuePeer); err != nil {
		return nil, err
	}
	if err := testfs.WriteExecutable(titleBin, titleCLI); err != nil {
		return nil, err
	}
	cfg := fmt.Sprintf(config, queueBin, dir, client, titleBin, dir)
	return paths, harness.WriteConfig(dir, cfg)
}

// ObserveChatTitleCLI returns the recorded invocation count and isolated gate-started status for the title CLI fixture.
func ObserveChatTitleCLI(dir, gate string) (any, error) {
	calls := 0
	if raw, err := os.ReadFile(filepath.Join(dir, "title-cli-calls.log")); err == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
			if line != "" {
				calls++
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	started := false
	if gate != "" {
		_, startErr := os.Stat(filepath.Join(dir, "title-cli-started-"+gate))
		started = startErr == nil
		if startErr != nil && !os.IsNotExist(startErr) {
			return nil, startErr
		}
	}
	return map[string]any{
		"calls":   calls,
		"started": started,
	}, nil
}
