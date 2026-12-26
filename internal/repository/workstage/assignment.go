package workstage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	workstageuc "github.com/n-r-w/subfleet/internal/usecase/workstage"
)

// SetTaskStage updates a visible, unfenced, active root.
func (s *Service) SetTaskStage(
	ctx context.Context,
	taskID string,
	stageID mo.Option[string],
) (workstageuc.SetTaskStageOutput, error) {
	var result workstageuc.SetTaskStageOutput
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const root = `WITH ` + taskroot.VisibleRootsCTE + `
 SELECT standalone,archived_at_ms IS NOT NULL FROM roots WHERE id=?`
		var standalone, archived bool
		if err := tx.QueryRowContext(ctx, root, taskID).Scan(&standalone, &archived); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return workstageuc.ErrTaskNotFound
			}
			return fmt.Errorf("inspect visible task root: %w", err)
		}
		if err := taskroot.CheckGuard(ctx, tx, taskID); err != nil {
			return fmt.Errorf("check task lifecycle guard: %w", err)
		}
		if archived {
			return workstageuc.ErrTaskArchived
		}
		if id, present := stageID.Get(); present {
			stage, err := readStage(ctx, tx, id)
			if err != nil {
				return err
			}
			result.WorkStage = mo.Some(stage)
		}
		update := `UPDATE orchestrators SET work_stage_id=? WHERE id=? AND parent_session_id IS NULL`
		if standalone {
			update = `UPDATE workflow_runs SET work_stage_id=? WHERE id=? AND orchestrator_id IS NULL AND session_id IS NULL`
		}
		if _, err := tx.ExecContext(ctx, update, stageID, taskID); err != nil {
			return fmt.Errorf("write task work stage: %w", err)
		}
		return nil
	})
	return result, err
}

// readStage resolves a target assignment in the same writer transaction.
func readStage(ctx context.Context, tx *sql.Tx, id string) (workstage.Stage, error) {
	const query = `SELECT id,name,category,sort_order FROM work_stages WHERE id=?`
	var stage workstage.Stage
	if err := tx.QueryRowContext(ctx, query, id).
		Scan(&stage.ID, &stage.Name, &stage.Category, &stage.SortOrder); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return workstage.Stage{}, workstage.ErrUnknownStage
		}
		return workstage.Stage{}, fmt.Errorf("read assignment stage: %w", err)
	}
	return stage, nil
}
