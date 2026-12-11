package watch

import (
	"context"

	"github.com/samber/mo"
)

// ProjectDirResolver resolves working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}
