package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"

	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// root contains the canonical identity and lifecycle state of one visible task.
type root struct {
	// id is the stable Workbench root identifier.
	id string
	// project is the same grouping hint used by the task list.
	project uc.Project
	// managed denotes a managed chat backed by a conversation.
	managed bool
	// archived indicates whether the root is already in Archive.
	archived bool
	// standalone indicates a workflow run without an owning orchestrator.
	standalone bool
}

// roots selects shared navigation membership and applies the canonical project key to its origins.
func roots(ctx context.Context, tx *sql.Tx, selection uc.Selection, allProjects bool) (_ []root, err error) {
	const query = `WITH ` + taskroot.NavigationCTE + `
 SELECT id,origin_git_common_dir,origin_physical_cwd,configuration IS NOT NULL,archived_at_ms IS NOT NULL,standalone
 FROM navigation_roots WHERE ?='' OR id=? ORDER BY id`
	rows, err := tx.QueryContext(ctx, query, selection.Task, selection.Task)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var selected []root
	for rows.Next() {
		var r root
		var gitDir, dir string
		if scanErr := rows.Scan(&r.id, &gitDir, &dir, &r.managed, &r.archived, &r.standalone); scanErr != nil {
			return nil, scanErr
		}
		key := projectid.Key(gitDir, dir)
		if !allProjects && selection.Task == "" && selection.Project != key {
			continue
		}
		identity := projectid.Identity(gitDir, dir)
		r.project = uc.Project{
			Key:            key,
			Name:           identity.Name,
			Path:           mo.EmptyableToOption(identity.Path),
			IsGit:          gitDir != "",
			MemoryExcluded: false,
		}
		selected = append(selected, r)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	if len(selected) != 0 || allProjects {
		return selected, nil
	}
	if selection.Task != "" {
		return nil, uc.ErrUnknownTask
	}
	return nil, uc.ErrUnknownProject
}

// lookupRoot rechecks a frozen ID's membership and state without resolving project origins.
func lookupRoot(ctx context.Context, tx *sql.Tx, id string) (root, error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `
 SELECT configuration IS NOT NULL,archived_at_ms IS NOT NULL,standalone FROM roots WHERE id=?`
	r := root{
		id:         id,
		project:    uc.Project{},
		managed:    false,
		archived:   false,
		standalone: false,
	}
	err := tx.QueryRowContext(ctx, query, id).Scan(&r.managed, &r.archived, &r.standalone)
	if errors.Is(err, sql.ErrNoRows) {
		return root{}, uc.ErrUnknownTask
	}
	return r, err
}

// Admit installs a writer-approved batch atomically.
func (s *Service) Admit(
	ctx context.Context,
	q uc.AdmissionQuery,
	decide func(uc.AdmissionSnapshot) (uc.AdmissionPlan, error),
) (uc.Admission, error) {
	var admitted uc.Admission
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		selected, err := rootsForAdmission(ctx, tx, q.Selection, q.Filter)
		if err != nil {
			return err
		}
		var snap uc.AdmissionSnapshot
		if q.DeletesProject() {
			snap.ProjectGuardErr = projectGuardError(ctx, tx, q.Selection.Project)
		}
		var groups map[string][]string
		if q.Selection.Groups.Active() {
			groups, err = workspacetx.LoadProjectGroupMembershipsTx(ctx, tx)
			if err != nil {
				return err
			}
		}
		for _, r := range selected {
			item, readErr := s.admissionRoot(ctx, tx, r, q.IncludesCandidate(r.archived, groups[r.project.Key]))
			if readErr != nil {
				return readErr
			}
			item.Groups = mo.Some(groups[r.project.Key])
			snap.Roots = append(snap.Roots, item)
		}
		plan, err := decide(snap)
		if err != nil {
			return err
		}
		admitted = plan.Admission
		return s.install(ctx, tx, plan)
	})
	if err != nil {
		return uc.Admission{}, err
	}
	return admitted, nil
}

// admissionRoot includes guard conflicts in the writer snapshot.
func (s *Service) admissionRoot(ctx context.Context, tx *sql.Tx, r root, withWork bool) (uc.RootSnapshot, error) {
	item, err := s.snapshot(ctx, tx, r, withWork)
	if err == nil {
		item.GuardErr = taskroot.CheckGuard(ctx, tx, r.id)
	}
	return item, err
}

// snapshot reads execution evidence for roots with an execution owner.
func (s *Service) snapshot(ctx context.Context, tx *sql.Tx, r root, withWork bool) (uc.RootSnapshot, error) {
	item := uc.RootSnapshot{
		ID:         r.id,
		Managed:    r.managed,
		Archived:   r.archived,
		Standalone: r.standalone,
		Groups:     mo.None[[]string](),
		GuardErr:   nil,
		Work:       uc.RootWork{},
	}
	if !withWork || r.standalone {
		return item, nil
	}
	work, err := s.stops.ReadLifecycleRoot(ctx, tx, r.id, r.managed, r.archived)
	item.Work = work
	return item, err
}

// install persists all approved guards and fences on the same writer.
func (s *Service) install(ctx context.Context, tx *sql.Tx, plan uc.AdmissionPlan) error {
	a := plan.Admission
	if a.DeleteProjectRecord {
		if err := guardProjectDeletion(ctx, tx, a.ProjectKey.OrEmpty()); err != nil {
			return err
		}
	}
	for _, id := range a.IDs {
		if err := taskroot.Guard(ctx, tx, id); err != nil {
			return err
		}
	}
	for i := range plan.Fences {
		if err := s.stops.WriteLifecycleFence(ctx, tx, plan.Fences[i]); err != nil {
			return err
		}
	}
	return nil
}

// finalRoots reloads only guarded identities in admission order.
func (s *Service) finalRoots(ctx context.Context, tx *sql.Tx, ids []string) ([]uc.RootSnapshot, error) {
	items := make([]uc.RootSnapshot, 0, len(ids))
	for _, id := range ids {
		r, err := lookupRoot(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		item, err := s.snapshot(ctx, tx, r, true)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// rootsForAdmission recognizes registered zero-task projects for delete admission.
func rootsForAdmission(ctx context.Context, tx *sql.Tx, selection uc.Selection, filter uc.Filter) ([]root, error) {
	allProjects := filter == uc.FilterArchived && selection.Task == "" && selection.Project == ""
	selected, err := roots(ctx, tx, selection, allProjects)
	if errors.Is(err, uc.ErrUnknownProject) && selection.Project != "" && filter != uc.FilterActive {
		_, err = registeredProject(ctx, tx, selection.Project)
	}
	return selected, err
}

// FinalizeArchive rechecks the drained roots and commits the archive batch atomically.
func (s *Service) FinalizeArchive(
	ctx context.Context,
	admitted uc.Admission,
	check func(uc.FinalizeArchiveSnapshot) error,
) ([]string, error) {
	at := time.Now().UnixMilli()
	ids := make([]string, 0, len(admitted.IDs))
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		items, readErr := s.finalRoots(ctx, tx, admitted.IDs)
		if readErr != nil {
			return readErr
		}
		if err := check(uc.FinalizeArchiveSnapshot{Roots: items}); err != nil {
			return err
		}
		for i := range items {
			r := &items[i]
			id := r.ID
			changed, err := taskroot.Archive(ctx, tx, id, r.Standalone, at)
			if err != nil {
				return err
			}
			if changed {
				ids = append(ids, id)
			}
		}
		return releaseGuards(ctx, tx, admitted.IDs)
	})
	if txErr != nil {
		return nil, txErr
	}
	return ids, nil
}

// Abort drops transitional guards while preserving durable stop and recovery information.
func (s *Service) Abort(ctx context.Context, admitted uc.Admission) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		return releaseDeletionGuards(ctx, tx, admitted)
	})
}

// releaseGuards removes the guards of the original admission, including roots skipped at commit.
func releaseGuards(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		if err := taskroot.Unguard(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// Restore clears archive state only for selected roots in the requested project or task.
func (s *Service) Restore(ctx context.Context, selection uc.Selection) ([]string, error) {
	at := time.Now().UnixMilli()
	ids := make([]string, 0)
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		selected, err := roots(ctx, tx, selection, false)
		if err != nil {
			return err
		}
		filter, limited := selection.RestoringIDs.Get()
		for _, r := range selected {
			if limited && !slices.Contains(filter, r.id) {
				continue
			}
			if guardErr := taskroot.CheckGuard(ctx, tx, r.id); guardErr != nil {
				return guardErr
			}
			if !r.archived {
				continue
			}
			changed, writeErr := taskroot.Restore(ctx, tx, r.id, r.standalone, at)
			if writeErr != nil {
				return writeErr
			}
			if changed {
				ids = append(ids, r.id)
			}
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return ids, nil
}

// ReadProjectSummary captures registry metadata and roots in one read snapshot.
func (s *Service) ReadProjectSummary(
	ctx context.Context,
	project string,
) (result uc.ProjectSummarySnapshot, err error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	registration, registryErr := registeredProject(ctx, tx, project)
	if registryErr != nil && !errors.Is(registryErr, uc.ErrUnknownProject) {
		return result, registryErr
	}
	selected, err := roots(ctx, tx, uc.Selection{
		Task:             "",
		Project:          project,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, false)
	if err != nil && (registryErr != nil || !errors.Is(err, uc.ErrUnknownProject)) {
		return result, err
	}
	if registryErr == nil {
		result.Registered = true
		result.Project = registration
		result.ManagedWorktreesCount, result.ExternalWorktreesCount, err = workspacetx.CountProjectWorktreesTx(
			ctx,
			tx,
			project,
		)
		if err != nil {
			return result, err
		}
	} else {
		result.Project = selected[0].project
	}
	for _, r := range selected {
		item, readErr := s.snapshot(ctx, tx, r, !r.archived)
		if readErr != nil {
			return uc.ProjectSummarySnapshot{}, readErr
		}
		result.Roots = append(result.Roots, item)
	}
	return result, nil
}
