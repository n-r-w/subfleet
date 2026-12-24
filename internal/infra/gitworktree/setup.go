package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Setup execution limits and environment names.
const (
	defaultSetupTimeout = 5 * time.Minute
	setupShell          = "/bin/sh"
	shellCommandFlag    = "-c"
	setupRootEnv        = "SUBFLEET_ROOT_PATH="
	setupWorktreeEnv    = "SUBFLEET_WORKTREE_PATH=" //nolint:gosec // G101: environment key, not a credential.
	setupBranchEnv      = "SUBFLEET_BRANCH="
	setupProjectEnv     = "SUBFLEET_PROJECT_NAME="
)

// RunSetupScript runs the operator's shell script in its own process group and streams its combined output.
func (s *Service) RunSetupScript(
	ctx context.Context,
	params wsuc.SetupScriptParams,
) error {
	ctx, cancel := context.WithTimeout(ctx, s.setupTimeout)
	defer cancel()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	//nolint:gosec // G204: setup scripts are explicitly authored by the local operator and run unchanged.
	cmd := exec.CommandContext(ctx, setupShell, shellCommandFlag, params.Script)
	cmd.Dir = params.WorktreePath
	cmd.Env = sanitizedEnv(cmd.Environ(), []string{
		setupRootEnv + params.RootPath, setupWorktreeEnv + params.WorktreePath,
		setupBranchEnv + params.Branch, setupProjectEnv + params.ProjectName,
	})
	killProcessGroupOnCancel(cmd)
	// A shared writer makes os/exec combine both streams without concurrent writes.
	cmd.Stdout, cmd.Stderr = params.Output, params.Output
	if err := errors.Join(cmd.Run(), ctx.Err()); err != nil {
		return fmt.Errorf("run setup script: %w", err)
	}
	return nil
}
