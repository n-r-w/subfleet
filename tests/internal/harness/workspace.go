//go:build integration

package harness

import (
	"context"
	"os"
	"path/filepath"
)

// LinkWorkspace points a case-owned alias at the requested fixture directory.
func (h *Daemon) LinkWorkspace(ctx context.Context, in struct {
	Target string `json:"target"`
},
) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	alias := filepath.Join(h.dir, "workspace-alias")
	temp := alias + "-next"
	if err := os.Symlink(in.Target, temp); err != nil {
		return nil, err
	}
	return map[string]string{"cwd": alias}, os.Rename(temp, alias)
}
