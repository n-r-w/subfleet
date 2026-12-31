package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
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

// addWork accumulates independent task and delegated work counts.
func addWork(total *uc.WorkCounts, part uc.WorkCounts) {
	total.RunningChats += part.RunningChats
	total.ActiveSubagents += part.ActiveSubagents
	total.ExternalActiveSessions += part.ExternalActiveSessions
}

// AdmitArchive resolves and guards exact roots and durably admits any managed stops before drain.
func (s *Service) AdmitArchive(ctx context.Context, selection uc.Selection, stop bool) (uc.Admission, error) {
	return s.admit(ctx, selection, selectActive, stop, false)
}

// archiveFilter selects which archive states can be admitted for a lifecycle mutation.
type archiveFilter uint8

const (
	// selectActive admits only roots outside the Archive.
	selectActive archiveFilter = iota
	// selectArchived admits only roots inside the Archive.
	selectArchived
	// selectAll admits roots regardless of archive state.
	selectAll
)

// admit freezes the root IDs and shares the same stop admission for archive and deletion.
func (s *Service) admit(
	ctx context.Context,
	selection uc.Selection,
	filter archiveFilter,
	stop, requireEmpty bool,
) (uc.Admission, error) {
	var admitted uc.Admission
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		selected, err := rootsForAdmission(ctx, tx, selection, filter)
		if err != nil {
			return err
		}
		selected, err = applyArchiveScope(ctx, tx, selected, filter, selection)
		if err != nil {
			return err
		}
		deletingProject := filter == selectAll && selection.Project != "" && selection.Task == ""
		if deletingProject {
			// Empty-only consent cannot authorize deleting any newly visible history.
			if requireEmpty && len(selected) > 0 {
				return workspace.ErrProjectMembershipChanged
			}
			if guardErr := guardProjectDeletion(ctx, tx, selection.Project); guardErr != nil {
				return guardErr
			}
		}
		admission, admitErr := s.admitRoots(ctx, tx, selected, filter, stop)
		if admitErr != nil {
			return admitErr
		}
		admission.Groups = selection.Groups
		if selection.Project != "" && filter != selectActive {
			admission.ProjectKey = mo.Some(selection.Project)
			admission.DeleteProjectRecord = deletingProject
		}
		admitted = admission
		return nil
	})
	if txErr != nil {
		return uc.Admission{}, txErr
	}
	return admitted, nil
}

// rootsForAdmission recognizes registered zero-task projects for delete admission.
func rootsForAdmission(ctx context.Context, tx *sql.Tx, selection uc.Selection, filter archiveFilter) ([]root, error) {
	allProjects := filter == selectArchived && selection.Task == "" && selection.Project == ""
	selected, err := roots(ctx, tx, selection, allProjects)
	if errors.Is(err, uc.ErrUnknownProject) && selection.Project != "" && filter != selectActive {
		_, err = registeredProject(ctx, tx, selection.Project)
	}
	return selected, err
}

// applyArchiveScope narrows archived candidates to any requested group filter
// and verifies the confirmed archive snapshot fingerprint before admission guards are acquired.
func applyArchiveScope(
	ctx context.Context,
	tx *sql.Tx,
	selected []root,
	filter archiveFilter,
	selection uc.Selection,
) ([]root, error) {
	if filter != selectArchived || (!selection.Groups.Active() && selection.ScopeFingerprint.IsNone()) {
		return selected, nil
	}
	var memberships map[string][]string
	if selection.Groups.Active() {
		var err error
		memberships, err = workspacetx.LoadProjectGroupMembershipsTx(ctx, tx)
		if err != nil {
			return nil, err
		}
	}
	filtered := make([]root, 0, len(selected))
	archivedIDs := make([]string, 0, len(selected))
	for _, r := range selected {
		if !r.archived || (selection.Groups.Active() && !selection.Groups.Matches(memberships[r.project.Key])) {
			continue
		}
		filtered = append(filtered, r)
		archivedIDs = append(archivedIDs, r.id)
	}
	expected, present := selection.ScopeFingerprint.Get()
	if !present || archivescope.Fingerprint(archivedIDs) != expected {
		return nil, uc.ErrArchiveScopeChanged
	}
	return filtered, nil
}

// admitRoots guards the chosen roots and admits all stops only after confirmation.
func (s *Service) admitRoots(
	ctx context.Context, tx *sql.Tx, selected []root, filter archiveFilter, stop bool,
) (uc.Admission, error) {
	var admitted uc.Admission
	var counts uc.WorkCounts
	var work []Work
	for _, r := range selected {
		if filter == selectActive && r.archived {
			if guardErr := taskroot.CheckGuard(ctx, tx, r.id); guardErr != nil {
				return uc.Admission{}, guardErr
			}
			continue
		}
		if filter == selectArchived && !r.archived {
			continue
		}
		if guardErr := taskroot.Guard(ctx, tx, r.id); guardErr != nil {
			return uc.Admission{}, guardErr
		}
		admitted.IDs = append(admitted.IDs, r.id)
		if r.standalone {
			continue
		}
		execution, inspectErr := s.stops.InspectLifecycleWork(ctx, tx, r.id, r.managed, r.archived)
		if inspectErr != nil {
			return uc.Admission{}, inspectErr
		}
		addWork(&counts, execution.Counts)
		work = append(work, execution)
		admitted.Members = append(admitted.Members, execution.Members...)
	}
	if !stop && (counts.RunningChats != 0 || counts.ActiveSubagents != 0) {
		return uc.Admission{}, uc.ActiveWorkError(counts)
	}
	for i := range work {
		if fenceErr := s.stops.FenceLifecycleWork(ctx, tx, &work[i]); fenceErr != nil {
			return uc.Admission{}, fenceErr
		}
	}
	return admitted, nil
}

// FinalizeArchive rechecks the drained roots and commits the archive batch atomically.
func (s *Service) FinalizeArchive(ctx context.Context, admitted uc.Admission) ([]string, error) {
	at := time.Now().UnixMilli()
	ids := make([]string, 0, len(admitted.IDs))
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		for _, id := range admitted.IDs {
			r, err := lookupRoot(ctx, tx, id)
			if err != nil {
				return err
			}
			if !r.archived {
				if drainErr := s.ensureDrained(ctx, tx, r); drainErr != nil {
					return drainErr
				}
			}
			changed, err := taskroot.Archive(ctx, tx, id, r.standalone, at)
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

// ensureDrained rejects finalization when the writer snapshot still contains releasable work.
func (s *Service) ensureDrained(ctx context.Context, tx *sql.Tx, r root) error {
	if r.standalone {
		return nil
	}
	work, err := s.stops.InspectLifecycleWork(ctx, tx, r.id, r.managed, r.archived)
	if err != nil {
		return err
	}
	if work.NeedsRelease {
		return fmt.Errorf("task %s still owns active or retained work: %w", r.id, branch.ErrFenced)
	}
	return nil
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

// ProjectSummary counts all current roots and active work in one read snapshot.
func (s *Service) ProjectSummary(ctx context.Context, project string) (result uc.ProjectSummary, err error) {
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
		if r.archived {
			result.ArchivedCount++
			continue
		}
		result.ActiveCount++
		if !r.standalone {
			execution, inspectErr := s.stops.InspectLifecycleWork(ctx, tx, r.id, r.managed, r.archived)
			if inspectErr != nil {
				return uc.ProjectSummary{}, inspectErr
			}
			addWork(&result.Work, execution.Counts)
		}
	}
	return result, nil
}
