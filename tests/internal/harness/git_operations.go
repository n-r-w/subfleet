//go:build integration

package harness

import (
	_ "embed" // Embed the offline CLI fixtures.
	"os"
	"os/exec"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// reviewCLI simulates a hosting CLI with case-local state for one open review.
//
//go:embed git_review_cli.sh
var reviewCLI []byte

// writingCLI checks draft inputs and returns deterministic text without calling a model.
//
//go:embed git_writing_cli.sh
var writingCLI []byte

// PrepareGitOperationCLIs selects the shared daemon executable with a private PATH and no provider credentials.
func (h *Daemon) PrepareGitOperationCLIs(bin ClientExecutable) (map[string]string, error) {
	const binDir, git, node, gh, glab, pi = "git-operations-bin", "git", "node", "gh", "glab", "pi"
	path := filepath.Join(h.dir, binDir)
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, err
	}
	for _, name := range []string{git, node} {
		target, err := exec.LookPath(name)
		if err != nil {
			return nil, err
		}
		if err = os.Symlink(target, filepath.Join(path, name)); err != nil {
			return nil, err
		}
	}
	for name, script := range map[string][]byte{gh: reviewCLI, glab: reviewCLI, pi: writingCLI} {
		if err := testfs.WriteExecutable(filepath.Join(path, name), script); err != nil {
			return nil, err
		}
	}
	h.binary = bin.Path
	h.SetEnvironment(append([]string{"PATH=" + path, "HOME=" + h.dir, "TMPDIR=" + h.dir}, bin.Env...))
	return map[string]string{"path": path}, nil
}
