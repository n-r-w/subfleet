// Package projectdir resolves authored working directories against the local filesystem.
package projectdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/infra/gitproject"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// Service provides physical working-directory paths without rewriting the authored path.
type Service struct{}

var (
	_ session.ProjectDirResolver  = (*Service)(nil)
	_ operator.ProjectDirResolver = (*Service)(nil)
)

// New constructs the local project-directory adapter.
func New() *Service { return &Service{} }

// ResolveGitCommonDir identifies the Git repository shared by a working directory's checkouts.
func (*Service) ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error) {
	return gitproject.CommonDir(ctx, cwd)
}

// ResolveWorkingDirectory verifies the requested directory and resolves its physical path.
func (*Service) ResolveWorkingDirectory(path string) (_ string, err error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("cwd must be an absolute directory")
	}
	//nolint:gosec // This path is the directory explicitly selected for local execution or inspection.
	dir, err := os.OpenFile(path, directoryOpenFlags, 0)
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
