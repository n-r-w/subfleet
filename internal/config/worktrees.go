package config

import (
	"fmt"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Worktree YAML keys and defaults belong to the daemon configuration decoder.
const (
	// worktreesDirKey names the startup-bound managed storage directory setting.
	worktreesDirKey = "worktrees_dir"
	// worktreeBranchPrefixKey names the live-reloadable branch prefix setting.
	worktreeBranchPrefixKey = "worktree_branch_prefix"
	// defaultWorktreesDir is the managed storage subdirectory under the state directory.
	defaultWorktreesDir = "worktrees"
	// defaultWorktreeBranchPrefix separates generated branches from ordinary branches.
	defaultWorktreeBranchPrefix = "wt/"
)

// DefaultWorktreesPath locates managed checkout storage below the state directory.
func DefaultWorktreesPath(stateDir string) string {
	return filepath.Join(stateDir, defaultWorktreesDir)
}

// decodeWorktreeSettings consumes the built-in worktree keys before driver and unknown-key validation.
func decodeWorktreeSettings(server fields.Fields, stateDir string) (dir, prefix string, err error) {
	dir, prefix = DefaultWorktreesPath(stateDir), defaultWorktreeBranchPrefix
	if server.Has(worktreesDirKey) {
		if err = server.ReadPath(worktreesDirKey, &dir); err != nil {
			return "", "", fmt.Errorf("server.%w", err)
		}
	}
	if server.Has(worktreeBranchPrefixKey) {
		if err = server.Read(worktreeBranchPrefixKey, &prefix); err != nil {
			return "", "", fmt.Errorf("server.%s: %w", worktreeBranchPrefixKey, err)
		}
		if err = workspace.ValidateBranchPrefix(prefix); err != nil {
			return "", "", fmt.Errorf("server.%s: %w", worktreeBranchPrefixKey, err)
		}
	}
	return dir, prefix, nil
}
