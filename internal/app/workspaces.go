package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	configloader "github.com/n-r-w/subfleet/internal/config"

	workspaceuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// prepareWorktreeStorage creates and canonicalizes the startup-bound storage root.
func prepareWorktreeStorage(requested, stateDir string) (string, error) {
	if requested == "" {
		requested = configloader.DefaultWorktreesPath(stateDir)
	}
	const privateDirectoryMode = 0o700
	if err := os.MkdirAll(requested, privateDirectoryMode); err != nil {
		return "", fmt.Errorf("create worktree storage: %w", err)
	}
	root, err := filepath.EvalSymlinks(requested)
	if err != nil {
		return "", fmt.Errorf("resolve worktree storage: %w", err)
	}
	return root, nil
}

// recoverWorkspaces attempts registry backfill and reconciles interrupted provisions before serving HTTP.
func recoverWorkspaces(ctx context.Context, s *workspaceuc.Service) error {
	if err := s.BackfillProjects(ctx); err != nil {
		// An unavailable navigation projection must not prevent access to daemon diagnostics.
		slog.WarnContext(ctx, "Could not backfill Workbench projects", "error", err)
	}
	if err := s.SweepInterruptedWorktrees(ctx); err != nil {
		// Failed recoveries retain their diagnostic rows for inspection and retry in Workbench.
		slog.WarnContext(ctx, "Could not reconcile interrupted worktrees", "error", err)
	}
	return ctx.Err()
}

// workspaceOutputDir locates private output under daemon-owned temporary storage.
func workspaceOutputDir(stateDir string) string {
	const tempDirectory, operationDirectory = "tmp", "worktree-ops"
	return filepath.Join(stateDir, tempDirectory, operationDirectory)
}

// agentScratchPatterns identifies temporary agent checkouts.
func agentScratchPatterns() []string {
	const (
		claudeScratch   = "/.claude/worktrees/"
		codexScratch    = "/.codex/worktrees/"
		cursorScratch   = "/.cursor/worktrees/"
		opencodeScratch = "/.opencode/worktrees/"
		geminiScratch   = "/.gemini/worktrees/"
	)
	return []string{claudeScratch, codexScratch, cursorScratch, opencodeScratch, geminiScratch}
}

// workspaceOptions binds managed checkout storage.
func workspaceOptions(storageRoot string) workspaceuc.Options {
	return workspaceuc.Options{
		StorageRoot:  storageRoot,
		Now:          nil,
		OperationTTL: 0,
	}
}
