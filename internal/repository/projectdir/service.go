// Package projectdir resolves authored working directories against the local filesystem.
package projectdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// Service provides physical working-directory paths without rewriting the authored path.
type Service struct{}

var _ session.ProjectDirResolver = (*Service)(nil)

// New constructs the local project-directory adapter.
func New() *Service { return &Service{} }

// ResolveWorkingDirectory verifies the requested directory and resolves its physical path.
func (*Service) ResolveWorkingDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("cwd must be an absolute directory")
	}
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	info, err := os.Stat(physical)
	if err != nil {
		return "", fmt.Errorf("inspect working directory: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("working directory %q is not a directory", path)
	}
	return physical, nil
}
