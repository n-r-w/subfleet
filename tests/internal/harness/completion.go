//go:build integration

package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// CreateCompletionFolders populates a test-owned folder with numbered child directories.
func CreateCompletionFolders(ctx context.Context, path string, count int) error {
	const folderName = "folder-%03d"
	for i := range count {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(path, fmt.Sprintf(folderName, i)), 0o700); err != nil {
			return err
		}
	}
	return nil
}
