package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// root contains the canonical identity and lifecycle state of one visible task.
type root struct {
	// id is the stable Workbench root identifier.
	id string
	// project is the same grouping hint used by the task list.
	project web.TaskProject
	// managed denotes a managed chat backed by a conversation.
	managed bool
	// archived indicates whether the root is already in Archive.
	archived bool
	// standalone indicates a workflow run without an owning orchestrator.
	standalone bool
}

// roots selects shared navigation membership and applies the canonical project key to its origins.
func roots(ctx context.Context, tx *sql.Tx, selection uc.Selection) (_ []root, err error) {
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
		if selection.Task == "" && selection.Project != key {
			continue
		}
		identity := projectid.Identity(gitDir, dir)
		r.project = web.TaskProject{
			Key:  key,
			Name: identity.Name,
			Path: mo.EmptyableToOption(identity.Path),
		}
		selected = append(selected, r)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	if len(selected) != 0 {
		return selected, nil
	}
	if selection.Task != "" {
		return nil, web.ErrUnknownTask
	}
	return nil, web.ErrUnknownProject
}

// addWork accumulates independent task and delegated work counts.
func addWork(total *web.ActiveWork, part web.ActiveWork) {
	total.RunningChats += part.RunningChats
	total.ActiveSubagents += part.ActiveSubagents
	total.ExternalActiveSessions += part.ExternalActiveSessions
}

// AdmitArchive resolves and guards exact roots and durably admits any managed stops before drain.
func (s *Service) AdmitArchive(ctx context.Context, selection uc.Selection, stop bool) (uc.Admission, error) {
	var admitted uc.Admission
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		selected, err := roots(ctx, tx, selection)
		if err != nil {
			return err
		}
		var counts web.ActiveWork
		var work []Work
		for _, r := range selected {
			if r.archived {
				if guardErr := taskroot.CheckGuard(ctx, tx, r.id); guardErr != nil {
					return guardErr
				}
				continue
			}
			if guardErr := taskroot.Guard(ctx, tx, r.id); guardErr != nil {
				return guardErr
			}
			admitted.IDs = append(admitted.IDs, r.id)
			if r.standalone {
				continue
			}
			execution, inspectErr := s.stops.InspectLifecycleWork(ctx, tx, r.id, r.managed)
			if inspectErr != nil {
				return inspectErr
			}
			addWork(&counts, execution.Counts)
			work = append(work, execution)
			admitted.Members = append(admitted.Members, execution.Members...)
		}
		if !stop && (counts.RunningChats != 0 || counts.ActiveSubagents != 0) {
			return web.ActiveWorkConflictError(counts)
		}
		for i := range work {
			if fenceErr := s.stops.FenceLifecycleWork(ctx, tx, &work[i]); fenceErr != nil {
				return fenceErr
			}
		}
		return nil
	})
	if txErr != nil {
		return uc.Admission{}, txErr
	}
	return admitted, nil
}

// FinalizeArchive rechecks the drained roots and commits the archive batch atomically.
func (s *Service) FinalizeArchive(ctx context.Context, admitted uc.Admission) ([]string, error) {
	at := mo.Some(time.Now().UnixMilli())
	ids := make([]string, 0, len(admitted.IDs))
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		for _, id := range admitted.IDs {
			selected, err := roots(ctx, tx, uc.Selection{
				Task:         id,
				Project:      "",
				RestoringIDs: mo.None[[]string](),
			})
			if err != nil {
				return err
			}
			r := selected[0]
			if !r.standalone && !r.archived {
				work, inspectErr := s.stops.InspectLifecycleWork(ctx, tx, id, r.managed)
				if inspectErr != nil {
					return inspectErr
				}
				if work.NeedsRelease {
					return fmt.Errorf("task %s still owns active or retained work: %w", id, branch.ErrFenced)
				}
			}
			changed, err := taskroot.SetArchived(ctx, tx, id, r.standalone, at)
			if err != nil {
				return err
			}
			if changed {
				ids = append(ids, id)
			}
			if guardErr := taskroot.Unguard(ctx, tx, id); guardErr != nil {
				return guardErr
			}
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return ids, nil
}

// AbortArchive drops transitional guards while preserving durable stop and recovery information.
func (s *Service) AbortArchive(ctx context.Context, admitted uc.Admission) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		for _, id := range admitted.IDs {
			if err := taskroot.Unguard(ctx, tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// Restore clears archive state only for selected roots in the requested project or task.
func (s *Service) Restore(ctx context.Context, selection uc.Selection) ([]string, error) {
	ids := make([]string, 0)
	txErr := s.db.Transact(ctx, func(tx *sql.Tx) error {
		selected, err := roots(ctx, tx, selection)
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
			changed, writeErr := taskroot.SetArchived(ctx, tx, r.id, r.standalone, mo.None[int64]())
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
func (s *Service) ProjectSummary(ctx context.Context, project string) (result web.LifecycleSummary, err error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	selected, err := roots(ctx, tx, uc.Selection{
		Task:         "",
		Project:      project,
		RestoringIDs: mo.None[[]string](),
	})
	if err != nil {
		return result, err
	}
	result.Project = selected[0].project
	for _, r := range selected {
		if r.archived {
			result.ArchivedCount++
			continue
		}
		result.ActiveCount++
		if !r.standalone {
			execution, inspectErr := s.stops.InspectLifecycleWork(ctx, tx, r.id, r.managed)
			if inspectErr != nil {
				return web.LifecycleSummary{}, inspectErr
			}
			addWork(&result.ActiveWork, execution.Counts)
		}
	}
	return result, nil
}
