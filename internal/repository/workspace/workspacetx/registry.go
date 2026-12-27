// Package workspacetx shares registry operations across SQLite writer transactions.
package workspacetx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
)

// UpsertProjectParams describes the project established by a managed launch.
type UpsertProjectParams struct {
	// Key is the canonical project identity.
	Key string
	// Name is the project name.
	Name string
	// RootPath is the canonical project root.
	RootPath string
	// GitCommonDir is the shared Git metadata directory, or empty for a non-Git project.
	GitCommonDir string
	// NowMs is the write time in Unix milliseconds.
	NowMs int64
}

// UpsertManagedProjectTx explicitly registers a managed launch's project and reports registration or promotion.
func UpsertManagedProjectTx(ctx context.Context, tx *sql.Tx, params UpsertProjectParams) (bool, error) {
	deleting, err := taskroot.CheckProjectDeleting(ctx, tx, params.Key)
	if err != nil {
		return false, fmt.Errorf("check deletion guard for project %q: %w", params.Key, err)
	}
	if deleting {
		return false, workspace.ErrProjectDeleting
	}

	const wasExplicit = "SELECT EXISTS(SELECT 1 FROM projects WHERE key=? AND explicit=1)"
	var explicit bool
	if readErr := tx.QueryRowContext(ctx, wasExplicit, params.Key).Scan(&explicit); readErr != nil {
		return false, readErr
	}
	const query = `INSERT INTO projects(key, name, root_path, git_common_dir, explicit, created_at_ms, updated_at_ms)
 VALUES(?1, ?2, ?3, NULLIF(?4, ''), 1, ?5, ?5)
 ON CONFLICT(key) DO UPDATE SET
  name = excluded.name,
  root_path = excluded.root_path,
  git_common_dir = COALESCE(projects.git_common_dir, excluded.git_common_dir),
  explicit = 1,
  updated_at_ms = excluded.updated_at_ms`
	if _, err = tx.ExecContext(
		ctx,
		query,
		params.Key,
		params.Name,
		params.RootPath,
		params.GitCommonDir,
		params.NowMs,
	); err != nil {
		return false, fmt.Errorf("upsert managed project %q: %w", params.Key, err)
	}
	return !explicit, nil
}

// WorktreeProjection selects the durable checkout fields in ScanWorktree order.
const WorktreeProjection = `SELECT id, project_key, path, ownership, base_ref, last_known_branch, status,
 created_branch, created_branch_oid, cleanup_diagnostic, created_at_ms, updated_at_ms, removed_at_ms FROM worktrees`

// Scanner is implemented by SQL rows and row iterators.
type Scanner interface{ Scan(...any) error }

// ScanWorktree decodes a row of WorktreeProjection.
func ScanWorktree(row Scanner) (workspace.Worktree, error) {
	var tree workspace.Worktree
	err := row.Scan(
		&tree.ID, &tree.ProjectKey, &tree.Path, &tree.Ownership, &tree.BaseRef, &tree.LastKnownBranch, &tree.Status,
		&tree.CreatedBranch, &tree.CreatedBranchOID, &tree.CleanupDiagnostic,
		&tree.CreatedAtMs, &tree.UpdatedAtMs, &tree.RemovedAtMs,
	)
	return tree, err
}

// ValidateReadyWorktreeTx loads a worktree eligible for execution in the given project.
func ValidateReadyWorktreeTx(
	ctx context.Context,
	tx *sql.Tx,
	projectKey, worktreeID string,
) (workspace.Worktree, error) {
	const query = WorktreeProjection + ` WHERE id = ? AND project_key = ?`
	tree, err := ScanWorktree(tx.QueryRowContext(ctx, query, worktreeID, projectKey))
	if errors.Is(err, sql.ErrNoRows) {
		return workspace.Worktree{}, workspace.ErrWorktreeNotFound
	}
	if err != nil {
		return workspace.Worktree{}, fmt.Errorf("read worktree %q: %w", worktreeID, err)
	}
	switch tree.Status {
	case workspace.WorktreeStatusReady:
		return tree, nil
	case workspace.WorktreeStatusRemoved:
		return workspace.Worktree{}, workspace.ErrWorktreeRemoved
	case workspace.WorktreeStatusCreating:
		return workspace.Worktree{}, workspace.ErrWorktreeBusy
	default:
		return workspace.Worktree{}, fmt.Errorf("unknown status %q for worktree %q", tree.Status, worktreeID)
	}
}

// CountProjectWorktreesTx reports the worktree counts relevant to project lifecycle operations.
func CountProjectWorktreesTx(ctx context.Context, tx *sql.Tx, projectKey string) (managed, external int, err error) {
	const query = `SELECT count(*) FILTER (WHERE ownership = ?2 AND status IN (?3, ?4)),
 count(*) FILTER (WHERE ownership = ?5) FROM worktrees WHERE project_key = ?1`
	err = tx.QueryRowContext(
		ctx,
		query,
		projectKey,
		workspace.OwnershipManaged,
		workspace.WorktreeStatusCreating,
		workspace.WorktreeStatusReady,
		workspace.OwnershipExternal,
	).Scan(&managed, &external)
	return managed, external, err
}

// CheckProjectWorktreesTx rejects project deletion while managed worktrees are still present.
func CheckProjectWorktreesTx(ctx context.Context, tx *sql.Tx, projectKey string) error {
	managed, _, err := CountProjectWorktreesTx(ctx, tx, projectKey)
	if err != nil {
		return fmt.Errorf("count active managed worktrees for project %q: %w", projectKey, err)
	}
	if managed > 0 {
		return workspace.ProjectHasManagedWorktreesError{ManagedWorktreesCount: managed}
	}
	return nil
}

// DeleteProjectRegistryTx removes the project, checkouts, and settings if no active managed worktree remains.
func DeleteProjectRegistryTx(ctx context.Context, tx *sql.Tx, projectKey string) (bool, error) {
	if err := CheckProjectWorktreesTx(ctx, tx, projectKey); err != nil {
		return false, err
	}

	const deleteWorktrees = `DELETE FROM worktrees WHERE project_key = ?`
	if _, err := tx.ExecContext(ctx, deleteWorktrees, projectKey); err != nil {
		return false, fmt.Errorf("delete worktrees for project %q: %w", projectKey, err)
	}
	const deleteSettings = `DELETE FROM shared_settings WHERE scope = 'project' AND project_key = ?`
	if _, err := tx.ExecContext(ctx, deleteSettings, projectKey); err != nil {
		return false, fmt.Errorf("delete settings for project %q: %w", projectKey, err)
	}
	const deleteProject = `DELETE FROM projects WHERE key = ?`
	result, err := tx.ExecContext(ctx, deleteProject, projectKey)
	if err != nil {
		return false, fmt.Errorf("delete project %q: %w", projectKey, err)
	}
	rows, err := result.RowsAffected()
	return rows > 0, err
}
