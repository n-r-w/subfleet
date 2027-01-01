package projectdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Browser inspects host and project paths and performs rooted project writes under the daemon's path policy.
type Browser struct {
	files    *hostfile.Service
	homePath string // Absolute home path, if known.
}

var (
	_ filebrowser.BrowserFS     = (*Browser)(nil)
	_ webfile.NavigationFS      = (*Browser)(nil)
	_ webfile.ProjectFileWriter = (*Browser)(nil)
)

// NewBrowser constructs a filesystem browser and rooted project writer over the daemon filesystem.
func NewBrowser(files *hostfile.Service, homePath string) *Browser {
	return &Browser{
		files:    files,
		homePath: homePath,
	}
}

// NavigationFile translates browser admission errors to the webfile boundary.
func (s *Browser) NavigationFile(ctx context.Context, root, relPath string) (string, error) {
	path, err := s.ValidateProjectFile(ctx, root, relPath)
	return path, projectFileError(err)
}

// ValidateProjectFile checks project containment before admitting a file open.
func (s *Browser) ValidateProjectFile(ctx context.Context, root, relPath string) (_ string, err error) {
	if !validProjectPath(relPath) {
		return "", filebrowser.ErrInvalidPath
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	dir, err := s.openProject(root)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, dir.root.Close()) }()
	info, err := dir.stat(relPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", filebrowser.ErrNotRegular
	}
	return filepath.Join(root, filepath.FromSlash(relPath)), nil
}

// validProjectPath requires slash-relative paths outside all Git metadata.
func validProjectPath(path string) bool {
	if path == "." || !fs.ValidPath(path) || strings.ContainsRune(path, 0) {
		return false
	}
	for component := range strings.SplitSeq(path, "/") {
		if component == gitDir {
			return false
		}
	}
	return true
}

// projectRoot confines metadata probes to a verified directory.
type projectRoot struct {
	root  *os.Root // Scope of relative filesystem operations.
	files *hostfile.Service
}

// openProject checks policy before accessing the supplied directory.
func (s *Browser) openProject(path string) (projectRoot, error) {
	if !filepath.IsAbs(path) {
		return projectRoot{}, filebrowser.ErrInvalidPath
	}
	if s.files.IsDenied(path) {
		return projectRoot{}, filebrowser.ErrProtected
	}
	info, err := os.Lstat(path)
	if err != nil {
		return projectRoot{}, err
	}
	if !info.IsDir() {
		return projectRoot{}, filebrowser.ErrNotDirectory
	}
	root, err := os.OpenRoot(path)
	return projectRoot{
		root:  root,
		files: s.files,
	}, err
}

// denied checks a relative candidate without probing the filesystem.
func (p projectRoot) denied(path string) bool {
	return p.files.IsDenied(filepath.Join(p.root.Name(), filepath.FromSlash(path)))
}

// stat rejects links and denied paths, including intermediate components, before traversal.
func (p projectRoot) stat(path string) (fs.FileInfo, error) {
	if p.denied(path) {
		return nil, filebrowser.ErrProtected
	}
	for i := range len(path) {
		if path[i] != '/' {
			continue
		}
		info, err := p.lstat(path[:i])
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, filebrowser.ErrNotDirectory
		}
	}
	return p.lstat(path)
}

// lstat checks one already-reached path without following its final component.
func (p projectRoot) lstat(path string) (fs.FileInfo, error) {
	if p.denied(path) {
		return nil, filebrowser.ErrProtected
	}
	info, err := p.root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, filebrowser.ErrNotRegular
	}
	return info, nil
}

// unavailableEntry identifies paths that should be omitted from discovery.
func unavailableEntry(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, filebrowser.ErrNotRegular) ||
		errors.Is(err, filebrowser.ErrProtected) || errors.Is(err, filebrowser.ErrNotDirectory)
}

// browserEntry projects already-validated metadata into a browser result.
func browserEntry(name, path, absPath string, info fs.FileInfo) filebrowser.Entry {
	kind, size := filebrowser.Directory, mo.None[int64]()
	if !info.IsDir() {
		kind, size = filebrowser.File, mo.Some(info.Size())
	}
	return filebrowser.Entry{
		Name:    name,
		Path:    path,
		AbsPath: absPath,
		Kind:    kind,
		Size:    size,
		Ignored: false,
	}
}
