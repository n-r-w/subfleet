// Package projectdir resolves authored working directories and Git repositories against the local filesystem.
package projectdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	workbench "github.com/n-r-w/subfleet/internal/usecase/workbench"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

const (
	gitBinary  = "git"           // gitBinary names the Git executable used for discovery.
	gitTimeout = 2 * time.Second // gitTimeout bounds a local repository lookup.
)

// outsideRepository recognizes Git's non-repository diagnostic, including its mount-boundary form.
var outsideRepository = regexp.MustCompile(
	`^fatal: not a git repository \((or any of the parent directories\): \.git|` +
		`or any parent up to mount point [^\n]+\)\nStopping at filesystem boundary ` +
		`\(GIT_DISCOVERY_ACROSS_FILESYSTEM not set\)\.)\s*$`,
)

// Service provides physical working-directory paths and Git repository identities.
type Service struct{ files *hostfile.Service }

// Service implements host directory resolution for both launch and checkout verification.
var (
	_ workbench.Directories           = (*Service)(nil)
	_ checkout.DirResolver            = (*Service)(nil)
	_ wsuc.DirResolver                = (*Service)(nil)
	_ workflow.ProjectDirResolver     = (*Service)(nil)
	_ orchestrator.ProjectDirResolver = (*Service)(nil)
	_ executionuc.ProjectDirResolver  = (*Service)(nil)
	_ operator.ProjectDirResolver     = (*Service)(nil)
)

// New constructs the local project-directory adapter.
func New(files *hostfile.Service) *Service { return &Service{files: files} }

// ResolveGitCommonDir returns the policy-checked Git common directory, or no value outside a repository.
func (s *Service) ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	const absolute, commonDir = "--path-format=absolute", "--git-common-dir"
	cmd := exec.CommandContext(ctx, gitBinary, revParseCommand, absolute, commonDir)
	cmd.Dir = cwd
	cmd.Env = checkoutEnv(cmd)
	out, err := cmd.Output()
	if err != nil {
		if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() == 128 {
			if outsideRepository.Match(failed.Stderr) {
				return mo.None[string](), nil
			}
			return mo.None[string](), fmt.Errorf(
				"discover Git common directory: %w: %s",
				err,
				strings.TrimSpace(string(failed.Stderr)),
			)
		}
		return mo.None[string](), fmt.Errorf("discover Git common directory: %w", errors.Join(err, ctx.Err()))
	}
	path, _, err := s.files.ResolvePath(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return mo.None[string](), fmt.Errorf("resolve Git common directory: %w", err)
	}
	return mo.Some(path), nil
}

// ResolveWorkingDirectory verifies the requested directory and resolves its physical path.
func (s *Service) ResolveWorkingDirectory(path string) (_ string, err error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("cwd must be an absolute directory")
	}
	resolved, info, err := s.files.ResolvePath(path)
	if hostfile.IsProtected(err) {
		return "", errors.Join(workspace.ErrWorkingDirectoryProtected, err)
	}
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("working directory %q is not a directory: %w", path, syscall.ENOTDIR)
	}
	//nolint:gosec // ResolvePath checked the requested directory before it was opened.
	dir, err := os.OpenFile(resolved, directoryOpenFlags, 0)
	if errors.Is(err, syscall.ENOTDIR) {
		return "", fmt.Errorf("working directory %q is not a directory: %w", path, err)
	}
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	physical, err := directoryPath(dir)
	if err != nil {
		return "", fmt.Errorf("read physical path for working directory %q: %w", path, err)
	}
	return physical, nil
}
