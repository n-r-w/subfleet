package projectdir

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// ResolveProjectDirectory verifies a directory without listing it or running Git.
func (s *Browser) ResolveProjectDirectory(
	ctx context.Context,
	root, rel string,
) (_ string, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if rel != "" && !validProjectPath(rel) {
		return "", filebrowser.ErrInvalidPath
	}
	dir, err := openProject(root)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, dir.root.Close()) }()
	if rel != "" {
		info, statErr := dir.stat(rel)
		if statErr != nil {
			return "", statErr
		}
		if !info.IsDir() {
			return "", filebrowser.ErrNotDirectory
		}
	}
	physical := filepath.Join(root, filepath.FromSlash(rel))
	return physical, nil
}

// ResolveHostDirectory verifies a narrow host directory without opening its descendants.
func (s *Browser) ResolveHostDirectory(rawPath string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		rawPath = cmp.Or(s.homePath, string(filepath.Separator))
	}
	expanded, err := s.expandHostPath(rawPath)
	if err != nil {
		return "", err
	}
	physical, _, err := s.hostDirectory(expanded)
	return physical, err
}
