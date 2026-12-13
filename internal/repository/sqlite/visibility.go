package sqlite

import (
	"strings"

	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// VisibilityFilter intersects recorded ownership and workspace on a session or run table aliased as s.
func VisibilityFilter(scope operator.Scope) (predicate string, args []any) {
	var filters []string
	if initiator, ok := scope.Initiator.Get(); ok {
		filters = append(filters, `s.initiator=?`)
		args = append(args, initiator)
	}
	if dir, ok := scope.GitCommonDir.Get(); ok {
		filters = append(filters, `s.git_common_dir=?`)
		args = append(args, dir)
	}
	if root, ok := scope.Root.Get(); ok {
		if root == "/" {
			filters = append(filters, `substr(s.physical_cwd,1,1)='/'`)
		} else {
			filters = append(filters, `(s.physical_cwd COLLATE BINARY = ? OR
 (s.physical_cwd COLLATE BINARY >= ? AND s.physical_cwd COLLATE BINARY < ?))`)
			args = append(args, root, root+"/", root+"0")
		}
	}
	if len(filters) == 0 {
		return "1", nil
	}
	return strings.Join(filters, " AND "), args
}
