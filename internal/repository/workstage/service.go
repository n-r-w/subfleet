// Package workstage persists the work-stage catalog and visible-root assignments.
package workstage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	workstageuc "github.com/n-r-w/subfleet/internal/usecase/workstage"
)

// Service reads the catalog and serializes catalog and root updates with other writers.
type Service struct {
	db *sqlite.Service
}

// Verify the work-stage repository contract.
var _ workstageuc.Repository = (*Service)(nil)

// New attaches the work-stage repository to daemon state.
func New(db *sqlite.Service) *Service { return &Service{db: db} }

// ListStages reads the catalog and visible assignment totals in a single snapshot.
func (s *Service) ListStages(ctx context.Context) ([]workstageuc.StageRecord, error) {
	return readStageRecords(ctx, s.db.Reader)
}

// CreateStage inserts a uniquely named stage at the end of its category.
func (s *Service) CreateStage(
	ctx context.Context,
	input workstageuc.CreateStageInput,
) (workstageuc.StageRecord, error) {
	var result workstageuc.StageRecord
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		records, err := readStageRecords(ctx, tx)
		if err != nil {
			return err
		}
		catalog := lo.Map(records, recordStage)
		if workstage.HasDuplicateName(catalog, input.Name, "") {
			return workstage.ErrDuplicateName
		}
		stage := workstage.Stage{
			ID:        input.ID,
			Name:      input.Name,
			Category:  input.Category,
			SortOrder: workstage.NextSortOrder(catalog, input.Category),
		}
		const insert = `INSERT INTO work_stages(id,name,category,sort_order,created_at_ms,updated_at_ms)
 VALUES (?,?,?,?,?5,?5)`
		if _, writeErr := tx.ExecContext(
			ctx,
			insert,
			stage.ID,
			stage.Name,
			stage.Category,
			stage.SortOrder,
			time.Now().UnixMilli(),
		); writeErr != nil {
			return fmt.Errorf("insert work stage: %w", writeErr)
		}
		result = workstageuc.StageRecord{
			Stage:             stage,
			ActiveTaskCount:   0,
			ArchivedTaskCount: 0,
		}
		return nil
	})
	return result, err
}

// UpdateStage edits a stage and compacts its former category when it moves.
func (s *Service) UpdateStage(
	ctx context.Context,
	input workstageuc.UpdateStageInput,
) (workstageuc.StageRecord, error) {
	var result workstageuc.StageRecord
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		records, err := readStageRecords(ctx, tx)
		if err != nil {
			return err
		}
		record, err := findStageRecord(records, input.ID)
		if err != nil {
			return err
		}
		catalog := lo.Map(records, recordStage)
		oldCategory := record.Stage.Category
		stage := &record.Stage
		stage.Name = input.Name.OrElse(stage.Name)
		if workstage.HasDuplicateName(catalog, stage.Name, stage.ID) {
			return workstage.ErrDuplicateName
		}
		stage.Category = input.Category.OrElse(oldCategory)
		if stage.Category != oldCategory {
			stage.SortOrder = workstage.NextSortOrder(catalog, stage.Category)
		}
		now := time.Now().UnixMilli()
		const update = `UPDATE work_stages SET name=?,category=?,sort_order=?,updated_at_ms=? WHERE id=?`
		if _, writeErr := tx.ExecContext(
			ctx,
			update,
			stage.Name,
			stage.Category,
			stage.SortOrder,
			now,
			stage.ID,
		); writeErr != nil {
			return fmt.Errorf("update work stage: %w", writeErr)
		}
		if stage.Category != oldCategory {
			if _, orderErr := persistOrder(
				ctx,
				tx,
				categoryStages(catalog, oldCategory, stage.ID),
				now,
			); orderErr != nil {
				return orderErr
			}
		}
		result = record
		return nil
	})
	return result, err
}

// ReorderStages atomically replaces the order of one category.
func (s *Service) ReorderStages(
	ctx context.Context,
	input workstageuc.ReorderStagesInput,
) ([]workstageuc.StageRecord, error) {
	var result []workstageuc.StageRecord
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		records, err := readStageRecords(ctx, tx)
		if err != nil {
			return err
		}
		current := categoryStages(lo.Map(records, recordStage), input.Category, "")
		byID := make(map[string]workstage.Stage, len(current))
		ids := make([]string, 0, len(current))
		for _, stage := range current {
			byID[stage.ID] = stage
			ids = append(ids, stage.ID)
		}
		if orderErr := workstage.ValidateReorder(ids, input.StageIDs); orderErr != nil {
			return orderErr
		}
		requested := lo.Map(input.StageIDs, func(id string, _ int) workstage.Stage { return byID[id] })
		dense, err := persistOrder(ctx, tx, requested, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		for _, stage := range dense {
			byID[stage.ID] = stage
		}
		for i := range records {
			if stage, ok := byID[records[i].Stage.ID]; ok {
				records[i].Stage = stage
			}
		}
		sortStageRecords(records)
		result = records
		return nil
	})
	return result, err
}

// DeleteStage clears assignments and compacts the remaining category in the same transaction.
func (s *Service) DeleteStage(ctx context.Context, id string) (workstageuc.DeleteStageOutput, error) {
	var result workstageuc.DeleteStageOutput
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		// Foreign-key updates aren't counted by DELETE, so count visible roots before it.
		records, err := readStageRecords(ctx, tx)
		if err != nil {
			return err
		}
		record, err := findStageRecord(records, id)
		if err != nil {
			return err
		}
		const deleteStage = `DELETE FROM work_stages WHERE id=?`
		if _, writeErr := tx.ExecContext(ctx, deleteStage, id); writeErr != nil {
			return fmt.Errorf("delete work stage: %w", writeErr)
		}
		remaining := categoryStages(lo.Map(records, recordStage), record.Stage.Category, id)
		if _, orderErr := persistOrder(ctx, tx, remaining, time.Now().UnixMilli()); orderErr != nil {
			return orderErr
		}
		result = workstageuc.DeleteStageOutput{ClearedCount: record.ActiveTaskCount + record.ArchivedTaskCount}
		return nil
	})
	return result, err
}

// catalogReader supports the same snapshot query in the reader pool and writer transactions.
type catalogReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// readStageRecords reads catalog metadata and exact visible assignment counts in one statement.
func readStageRecords(ctx context.Context, reader catalogReader) (_ []workstageuc.StageRecord, err error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `, usage AS (
 SELECT work_stage_id, count(*) FILTER (WHERE archived_at_ms IS NULL) AS active,
 count(*) FILTER (WHERE archived_at_ms IS NOT NULL) AS archived
 FROM roots WHERE work_stage_id IS NOT NULL GROUP BY work_stage_id
 )
 SELECT s.id,s.name,s.category,s.sort_order,coalesce(u.active,0),coalesce(u.archived,0)
 FROM work_stages s LEFT JOIN usage u ON u.work_stage_id=s.id`
	rows, err := reader.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query work stages: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	records := make([]workstageuc.StageRecord, 0)
	for rows.Next() {
		var r workstageuc.StageRecord
		if scanErr := rows.Scan(&r.Stage.ID, &r.Stage.Name, &r.Stage.Category, &r.Stage.SortOrder,
			&r.ActiveTaskCount, &r.ArchivedTaskCount); scanErr != nil {
			return nil, fmt.Errorf("scan work stage: %w", scanErr)
		}
		records = append(records, r)
	}
	sortStageRecords(records)
	return records, rows.Err()
}

// sortStageRecords orders catalog entries by canonical column, position and ID.
func sortStageRecords(records []workstageuc.StageRecord) {
	slices.SortFunc(records, func(a, b workstageuc.StageRecord) int {
		return cmp.Or(cmp.Compare(a.Stage.Category.ColumnOrder(), b.Stage.Category.ColumnOrder()),
			cmp.Compare(a.Stage.SortOrder, b.Stage.SortOrder), cmp.Compare(a.Stage.ID, b.Stage.ID))
	})
}

// recordStage extracts catalog metadata for application of the pure catalog rules.
func recordStage(r workstageuc.StageRecord, _ int) workstage.Stage { return r.Stage }

// findStageRecord finds a catalog entry without conflating it with a missing task.
func findStageRecord(records []workstageuc.StageRecord, id string) (workstageuc.StageRecord, error) {
	for _, record := range records {
		if record.Stage.ID == id {
			return record, nil
		}
	}
	return workstageuc.StageRecord{}, workstage.ErrUnknownStage
}

// categoryStages keeps the existing order within a single category, omitting a moved or deleted entry.
func categoryStages(catalog []workstage.Stage, category workstage.Category, excluding string) []workstage.Stage {
	return lo.Filter(catalog, func(stage workstage.Stage, _ int) bool {
		return stage.Category == category && stage.ID != excluding
	})
}

// persistOrder writes changed positions only and returns the dense order.
func persistOrder(ctx context.Context, tx *sql.Tx, stages []workstage.Stage, now int64) ([]workstage.Stage, error) {
	ordered := workstage.DenseOrder(stages)
	for i, stage := range ordered {
		if stage.SortOrder == stages[i].SortOrder {
			continue
		}
		const update = `UPDATE work_stages SET sort_order=?,updated_at_ms=? WHERE id=?`
		if _, err := tx.ExecContext(ctx, update, stage.SortOrder, now, stage.ID); err != nil {
			return nil, fmt.Errorf("set order for work stage %q: %w", stage.ID, err)
		}
	}
	return ordered, nil
}
