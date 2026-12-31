package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// projectProjection is the shared durable project representation.
const projectProjection = `SELECT key,name,display_name,root_path,git_common_dir,explicit,setup_script,
 created_at_ms,updated_at_ms,memory_excluded FROM projects`

// scanProject decodes a project projection with nullable settings.
func scanProject(row workspacetx.Scanner) (workspace.Project, error) {
	var p workspace.Project
	err := row.Scan(
		&p.Key,
		&p.Name,
		&p.DisplayName,
		&p.RootPath,
		&p.GitCommonDir,
		&p.Explicit,
		&p.SetupScript,
		&p.CreatedAtMs,
		&p.UpdatedAtMs,
		&p.MemoryExcluded,
	)
	return p, err
}

// ListProjects reads the persisted registry in canonical display order.
func (s *Service) ListProjects(ctx context.Context) ([]workspace.Project, error) {
	return selectMany(
		ctx,
		s.db.Reader,
		projectProjection+` ORDER BY lower(coalesce(display_name,name)),key`,
		scanProject,
	)
}

// GetProject reads a single registered project.
func (s *Service) GetProject(ctx context.Context, key string) (workspace.Project, error) {
	return getProject(ctx, s.db.Reader, key)
}

// GetProjectWithGroups reads one registered project and its sorted group IDs in one read snapshot.
func (s *Service) GetProjectWithGroups(ctx context.Context, key string) (workspace.Project, []string, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return workspace.Project{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	p, err := getProject(ctx, tx, key)
	if err != nil {
		return workspace.Project{}, nil, err
	}
	groupIDs, err := workspacetx.LoadProjectGroupIDsTx(ctx, tx, key)
	if err != nil {
		return workspace.Project{}, nil, err
	}
	return p, groupIDs, nil
}

// getProject shares the key lookup between reader and writer decisions.
func getProject(ctx context.Context, db queryer, key string) (workspace.Project, error) {
	p, err := scanProject(db.QueryRowContext(ctx, projectProjection+` WHERE key=?`, key))
	return p, replaceNoRows(err, workspace.ErrProjectNotFound)
}

// UpsertExplicitProject registers a project and optionally assigns group memberships in one transaction.
func (s *Service) UpsertExplicitProject(
	ctx context.Context,
	p workspace.Project,
	groupIDs []string,
	ignoreMissingGroups bool,
) (workspace.Project, []string, error) {
	var result workspace.Project
	var committedGroups []string
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := checkProjectWrite(ctx, tx, p.Key); err != nil {
			return err
		}
		existing, err := getProject(ctx, tx, p.Key)
		switch {
		case err == nil && existing.Explicit:
			return &workspace.ProjectAlreadyExistsError{Project: existing}
		case err != nil && !errors.Is(err, workspace.ErrProjectNotFound):
			return err
		}
		if ensureErr := ensureProject(ctx, tx, p); ensureErr != nil {
			return ensureErr
		}
		if p.DisplayName.IsSome() {
			if nameErr := setDisplayName(ctx, tx, p); nameErr != nil {
				return nameErr
			}
		}
		if len(groupIDs) > 0 {
			committedGroups, err = workspacetx.ReplaceProjectGroupsTx(
				ctx,
				tx,
				p.Key,
				groupIDs,
				currentMs(),
				ignoreMissingGroups,
			)
			if err != nil {
				return err
			}
		} else {
			committedGroups, err = workspacetx.LoadProjectGroupIDsTx(ctx, tx, p.Key)
			if err != nil {
				return err
			}
		}
		result, err = getProject(ctx, tx, p.Key)
		return err
	})
	return result, committedGroups, err
}

// checkProjectWrite rejects registry updates while project deletion holds admission.
func checkProjectWrite(ctx context.Context, tx *sql.Tx, key string) error {
	deleting, err := taskroot.CheckProjectDeleting(ctx, tx, key)
	if err == nil && deleting {
		return workspace.ErrProjectDeleting
	}
	return err
}

// ensureProject pins the supplied canonical project within the same transaction as the mutation.
func ensureProject(ctx context.Context, tx *sql.Tx, p workspace.Project) error {
	_, err := workspacetx.UpsertManagedProjectTx(ctx, tx, workspacetx.UpsertProjectParams{
		Key:          p.Key,
		Name:         p.Name,
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		NowMs:        currentMs(),
	})
	return err
}

// UpdateProjectGeneral atomically updates display_name, group memberships, or both.
func (s *Service) UpdateProjectGeneral(
	ctx context.Context,
	p workspace.Project,
	displayName mo.Option[string],
	groupIDs mo.Option[[]string],
) (workspace.Project, []string, error) {
	var result workspace.Project
	var committedGroups []string
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := checkProjectWrite(ctx, tx, p.Key); err != nil {
			return err
		}
		// Group memberships require an existing explicitly registered project row.
		if ids, updateGroups := groupIDs.Get(); updateGroups {
			existing, err := getProject(ctx, tx, p.Key)
			if errors.Is(err, workspace.ErrProjectNotFound) || (err == nil && !existing.Explicit) {
				return workspace.ErrProjectNotRegistered
			}
			if err != nil {
				return err
			}
			committedGroups, err = workspacetx.ReplaceProjectGroupsTx(ctx, tx, p.Key, ids, currentMs(), false)
			if err != nil {
				return err
			}
		}
		if rawName, updateName := displayName.Get(); updateName {
			p.DisplayName = mo.EmptyableToOption(strings.TrimSpace(rawName))
			if err := setDisplayName(ctx, tx, p); err != nil {
				return err
			}
		}
		if !groupIDs.IsSome() {
			var err error
			committedGroups, err = workspacetx.LoadProjectGroupIDsTx(ctx, tx, p.Key)
			if err != nil {
				return err
			}
		}
		var err error
		result, err = getProject(ctx, tx, p.Key)
		return err
	})
	return result, committedGroups, err
}

// setDisplayName also supports an active chat whose project is not yet registered.
func setDisplayName(ctx context.Context, tx *sql.Tx, p workspace.Project) error {
	const upsert = `INSERT INTO projects
 (key,name,root_path,git_common_dir,explicit,display_name,created_at_ms,updated_at_ms)
 VALUES(?,?,?,?,0,?,?,?) ON CONFLICT(key) DO UPDATE SET
 display_name=excluded.display_name,updated_at_ms=excluded.updated_at_ms`
	now := currentMs()
	_, err := tx.ExecContext(ctx, upsert, p.Key, p.Name, p.RootPath, p.GitCommonDir, p.DisplayName, now, now)
	return err
}

// UpdateMemoryExclusion saves the memory policy without promoting project registration.
func (s *Service) UpdateMemoryExclusion(
	ctx context.Context,
	p workspace.Project,
	excluded bool,
) (workspace.Project, error) {
	var result workspace.Project
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := checkProjectWrite(ctx, tx, p.Key); err != nil {
			return err
		}
		const upsert = `INSERT INTO projects
 (key,name,root_path,git_common_dir,explicit,memory_excluded,created_at_ms,updated_at_ms)
 VALUES(?,?,?,?,0,?,?,?) ON CONFLICT(key) DO UPDATE SET
 memory_excluded=excluded.memory_excluded,updated_at_ms=excluded.updated_at_ms`
		now := currentMs()
		if _, err := tx.ExecContext(
			ctx,
			upsert,
			p.Key,
			p.Name,
			p.RootPath,
			p.GitCommonDir.ToPointer(),
			excluded,
			now,
			now,
		); err != nil {
			return err
		}
		var err error
		result, err = getProject(ctx, tx, p.Key)
		return err
	})
	return result, err
}

// UpdateSetupScript registers the project and saves or clears its script atomically.
func (s *Service) UpdateSetupScript(
	ctx context.Context,
	p workspace.Project,
	script mo.Option[string],
) (workspace.Project, []string, error) {
	var result workspace.Project
	var committedGroups []string
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := ensureProject(ctx, tx, p); err != nil {
			return err
		}
		const update = `UPDATE projects SET setup_script=?,updated_at_ms=? WHERE key=?`
		if _, err := tx.ExecContext(ctx, update, script, currentMs(), p.Key); err != nil {
			return err
		}
		var err error
		result, err = getProject(ctx, tx, p.Key)
		if err != nil {
			return err
		}
		committedGroups, err = workspacetx.LoadProjectGroupIDsTx(ctx, tx, p.Key)
		return err
	})
	return result, committedGroups, err
}

// navigationOrigins is the shared projection of canonical root origins, not delegated session directories.
const navigationOrigins = `WITH ` + taskroot.NavigationCTE + `
 SELECT origin_git_common_dir,origin_physical_cwd,configuration IS NOT NULL,initialized_at_ms
 FROM navigation_roots WHERE origin_physical_cwd<>''`

// scanNavigationOrigin reads canonical evidence gathered during registration.
func scanNavigationOrigin(row workspacetx.Scanner) (wsuc.NavigationOrigin, error) {
	var origin wsuc.NavigationOrigin
	err := row.Scan(&origin.GitCommonDir, &origin.PhysicalCWD, &origin.Managed, &origin.InitializedAtMs)
	return origin, err
}

// FindProjectOrigin resolves a currently visible project that has not been explicitly registered.
func (s *Service) FindProjectOrigin(ctx context.Context, key string) (wsuc.NavigationOrigin, error) {
	return s.findProjectOrigin(ctx, key, navigationOrigins+` AND archived_at_ms IS NULL`)
}

// FindHistoricalProjectOrigin includes archived roots and does not consult the filesystem.
func (s *Service) FindHistoricalProjectOrigin(ctx context.Context, key string) (wsuc.NavigationOrigin, error) {
	return s.findProjectOrigin(ctx, key, navigationOrigins)
}

// findProjectOrigin matches an ordered set of canonical navigation roots against the opaque key.
func (s *Service) findProjectOrigin(ctx context.Context, key, query string) (wsuc.NavigationOrigin, error) {
	origins, err := selectMany(ctx, s.db.Reader, query+` ORDER BY initialized_at_ms DESC,id`, scanNavigationOrigin)
	if err != nil {
		return wsuc.NavigationOrigin{}, err
	}
	for _, origin := range origins {
		if projectid.Key(origin.GitCommonDir, origin.PhysicalCWD) == key {
			return origin, nil
		}
	}
	return wsuc.NavigationOrigin{}, workspace.ErrProjectNotFound
}

// ListNavigationOriginsForBackfill includes archived roots, unlike active project resolution.
func (s *Service) ListNavigationOriginsForBackfill(ctx context.Context) ([]wsuc.NavigationOrigin, error) {
	return selectMany(ctx, s.db.Reader, navigationOrigins, scanNavigationOrigin)
}

// BackfillProjects refreshes verified main roots without overriding operator settings or creation time.
func (s *Service) BackfillProjects(ctx context.Context, projects []wsuc.BackfillProject) error {
	const upsert = `INSERT INTO projects(key,name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET explicit=MAX(projects.explicit,excluded.explicit)`
	const verifiedMain = `, root_path=excluded.root_path, name=excluded.name, git_common_dir=excluded.git_common_dir,
 updated_at_ms=CASE WHEN (projects.root_path,projects.name,projects.git_common_dir) IS NOT
 (excluded.root_path,excluded.name,excluded.git_common_dir) THEN excluded.updated_at_ms ELSE projects.updated_at_ms END`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		for i := range projects {
			row := &projects[i]
			p := &row.Project
			if err := checkProjectWrite(ctx, tx, p.Key); err != nil {
				return err
			}
			query := upsert
			if row.ResolvedMain {
				query += verifiedMain
			}
			if _, err := tx.ExecContext(
				ctx,
				query,
				p.Key,
				p.Name,
				p.RootPath,
				p.GitCommonDir,
				p.Explicit,
				p.CreatedAtMs,
				p.UpdatedAtMs,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// projectChatRow keeps identity evidence alongside the use case's count inputs.
type projectChatRow struct {
	// chat is the decoded navigation root.
	chat wsuc.ProjectChat
	// gitDir is the originating common directory.
	gitDir string
	// managed records the presence of a managed conversation.
	managed bool
}

// scanProjectChat reads task association inputs before checkout inspection.
func scanProjectChat(row workspacetx.Scanner) (projectChatRow, error) {
	var r projectChatRow
	err := row.Scan(&r.chat.ID, &r.chat.PhysicalCWD, &r.chat.WorktreeID, &r.chat.Archived, &r.gitDir, &r.managed)
	return r, err
}

// ListProjectChats loads roots and managed activity in one read snapshot; blank key selects every project.
func (s *Service) ListProjectChats(ctx context.Context, key string) ([]wsuc.ProjectChat, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	const query = `WITH ` + taskroot.NavigationCTE + `
 SELECT n.id,n.origin_physical_cwd,o.worktree_id,n.archived_at_ms IS NOT NULL,
 n.origin_git_common_dir,c.owner IS NOT NULL
 FROM navigation_roots n LEFT JOIN orchestrators o ON o.id=n.id AND n.standalone=0
 LEFT JOIN managed_conversations c ON c.owner=o.id WHERE n.origin_physical_cwd<>''`
	rows, err := selectMany(ctx, tx, query, scanProjectChat)
	if err != nil {
		return nil, err
	}
	var result []wsuc.ProjectChat
	for _, r := range rows {
		r.chat.ProjectKey = projectid.Key(r.gitDir, r.chat.PhysicalCWD)
		if key != "" && r.chat.ProjectKey != key {
			continue
		}
		if r.managed && !r.chat.Archived {
			r.chat.Running, err = s.work.ManagedChatRunning(ctx, tx, r.chat.ID)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, r.chat)
	}
	return result, nil
}
