package gitworktree

import (
	"context"
	"time"
)

// InitRepository creates an empty repository in a fresh directory.
func (*Service) InitRepository(ctx context.Context, path string) error {
	const initCommand = "init"
	_, err := gitAt(ctx, mutationTimeout, path, initCommand)
	return err
}

// CloneRepository checks out the remote's default branch without prompting.
func (*Service) CloneRepository(ctx context.Context, path, remote string) error {
	const (
		cloneTimeout     = 30 * time.Minute
		configFlag       = "-c"
		sshBatch         = "core.sshCommand=ssh -o BatchMode=yes"
		noInteractive    = "credential.interactive=false"
		cloneCommand     = "clone"
		currentDirectory = "."
	)
	scope := []string{gitChangeDirectory, path, configFlag, sshBatch, configFlag, noInteractive}
	_, err := runGit(ctx, cloneTimeout, scope, []string{cloneCommand, endOptions, remote, currentDirectory})
	return err
}
