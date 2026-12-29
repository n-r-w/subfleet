package fswatch

import (
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// targetHint matches native paths without surfacing unrelated siblings of guarded ancestors.
func targetHint(target liveworkspace.WatchTarget, path string) bool {
	if under(path, target.Path) {
		return true
	}
	switch target.Mode {
	case liveworkspace.WatchModeRecursive:
		return under(target.Path, path) && !skipTree(target, path, false)
	case liveworkspace.WatchModeNarrowDir:
		return filepath.Dir(path) == target.Path
	case liveworkspace.WatchModeNarrowFile:
		return false
	}
	return false
}
