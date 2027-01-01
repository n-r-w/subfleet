package lifecycle

import (
	"context"
	"database/sql"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// registeredProject returns metadata even when the project has no navigation roots.
func registeredProject(ctx context.Context, tx *sql.Tx, key string) (uc.Project, error) {
	const query = `SELECT key,coalesce(display_name,name),root_path,git_common_dir IS NOT NULL,memory_excluded
 FROM projects WHERE key=?`
	var project uc.Project
	err := tx.QueryRowContext(ctx, query, key).
		Scan(&project.Key, &project.Name, &project.Path, &project.IsGit, &project.MemoryExcluded)
	if errors.Is(err, sql.ErrNoRows) {
		return uc.Project{}, uc.ErrUnknownProject
	}
	return project, err
}

// projectGuardError reads the registry and worktree conflicts without mutation.
func projectGuardError(ctx context.Context, tx *sql.Tx, key string) error {
	deleting, err := taskroot.CheckProjectDeleting(ctx, tx, key)
	if err != nil {
		return err
	}
	if deleting {
		return workspace.ErrProjectDeleting
	}
	return workspacetx.CheckProjectWorktreesTx(ctx, tx, key)
}

// guardProjectDeletion excludes registry writes during teardown.
func guardProjectDeletion(ctx context.Context, tx *sql.Tx, key string) error {
	const insert = "INSERT INTO project_deletion_guards(project_key) VALUES(?)"
	_, err := tx.ExecContext(ctx, insert, key)
	return err
}

// projectRootIDs includes any history added since admission.
func projectRootIDs(ctx context.Context, tx *sql.Tx, key string) ([]string, error) {
	current, err := roots(ctx, tx, uc.Selection{
		Task:             "",
		Project:          key,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, false)
	if errors.Is(err, uc.ErrUnknownProject) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(current))
	for _, r := range current {
		ids = append(ids, r.id)
	}
	return ids, nil
}

// releaseDeletionGuards drops only the guards owned by the original admission.
func releaseDeletionGuards(ctx context.Context, tx *sql.Tx, admitted uc.Admission) error {
	if err := releaseGuards(ctx, tx, admitted.IDs); err != nil || !admitted.DeleteProjectRecord {
		return err
	}
	const release = "DELETE FROM project_deletion_guards WHERE project_key=?"
	_, err := tx.ExecContext(ctx, release, admitted.ProjectKey)
	return err
}
