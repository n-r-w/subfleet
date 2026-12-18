//go:build integration

package harness

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// InstallWatchLauncher places the real launcher beside the test's Subfleet executable.
func InstallWatchLauncher(dir, binary string) (string, error) {
	const launcher, executable = "sfw", "subfleet"
	data, err := os.ReadFile(filepath.Join("..", "scripts", launcher))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(binary) {
		return "", errors.New("watch fixture binary path must be absolute")
	}
	if err := os.Symlink(binary, filepath.Join(dir, executable)); err != nil {
		return "", err
	}
	path := filepath.Join(dir, launcher)
	return path, testfs.WriteExecutable(path, data)
}
