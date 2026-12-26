package workstage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// Stage ID format for operator-created catalog entries.
const (
	stageIDPrefix = "stage_"
	stageIDBytes  = 8
)

// Service coordinates validation, persistence and post-commit notifications.
type Service struct {
	repo Repository
	live Live
}

// Verify the controller-facing scenario contract.
var _ web.WorkStageUsecase = (*Service)(nil)

// New constructs the work-stage use case.
func New(repo Repository, live Live) *Service {
	return &Service{
		repo: repo,
		live: live,
	}
}

// ListWorkStages reads the catalog without notifying observers.
func (s *Service) ListWorkStages(ctx context.Context) ([]web.WorkStageSummary, error) {
	records, err := s.repo.ListStages(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work stages: %w", err)
	}
	return lo.Map(records, stageSummary), nil
}

// CreateWorkStage validates a stage and appends it with a new stable ID.
func (s *Service) CreateWorkStage(ctx context.Context, req web.CreateWorkStageRequest) (web.WorkStageSummary, error) {
	name, err := workstage.NormalizeName(req.Name)
	if err != nil {
		return web.WorkStageSummary{}, err
	}
	if categoryErr := workstage.ValidateCategory(req.Category); categoryErr != nil {
		return web.WorkStageSummary{}, categoryErr
	}
	var raw [stageIDBytes]byte
	rand.Read(raw[:])
	stage, err := s.repo.CreateStage(ctx, CreateStageInput{
		ID:       stageIDPrefix + hex.EncodeToString(raw[:]),
		Name:     name,
		Category: req.Category,
	})
	if err != nil {
		return web.WorkStageSummary{}, fmt.Errorf("create work stage: %w", err)
	}
	s.live.NotifyWorkStagesChanged()
	return stageSummary(stage, 0), nil
}

// UpdateWorkStage applies a non-empty catalog edit.
func (s *Service) UpdateWorkStage(ctx context.Context, req web.UpdateWorkStageRequest) (web.WorkStageSummary, error) {
	if req.Name.IsNone() && req.Category.IsNone() {
		return web.WorkStageSummary{}, web.ErrEmptyWorkStageUpdate
	}
	name := mo.None[string]()
	if raw, ok := req.Name.Get(); ok {
		normalized, err := workstage.NormalizeName(raw)
		if err != nil {
			return web.WorkStageSummary{}, err
		}
		name = mo.Some(normalized)
	}
	if category, ok := req.Category.Get(); ok {
		if err := workstage.ValidateCategory(category); err != nil {
			return web.WorkStageSummary{}, err
		}
	}
	stage, err := s.repo.UpdateStage(ctx, UpdateStageInput{
		ID:       req.ID,
		Name:     name,
		Category: req.Category,
	})
	if err != nil {
		return web.WorkStageSummary{}, fmt.Errorf("update work stage %q: %w", req.ID, err)
	}
	s.live.NotifyWorkStagesChanged()
	return stageSummary(stage, 0), nil
}

// ReorderWorkStages stores a new ordering for one category.
func (s *Service) ReorderWorkStages(
	ctx context.Context,
	req web.ReorderWorkStagesRequest,
) ([]web.WorkStageSummary, error) {
	if err := workstage.ValidateCategory(req.Category); err != nil {
		return nil, err
	}
	records, err := s.repo.ReorderStages(ctx, ReorderStagesInput{
		Category: req.Category,
		StageIDs: req.StageIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("reorder work stages: %w", err)
	}
	s.live.NotifyWorkStagesChanged()
	return lo.Map(records, stageSummary), nil
}

// DeleteWorkStage removes an entry and returns the assignment impact.
func (s *Service) DeleteWorkStage(ctx context.Context, id string) (web.DeleteWorkStageResult, error) {
	out, err := s.repo.DeleteStage(ctx, id)
	if err != nil {
		return web.DeleteWorkStageResult{}, fmt.Errorf("delete work stage %q: %w", id, err)
	}
	s.live.NotifyWorkStagesChanged()
	return web.DeleteWorkStageResult{
		DeletedID:    id,
		ClearedCount: out.ClearedCount,
	}, nil
}

// SetTaskWorkStage changes or clears an active root's assignment.
func (s *Service) SetTaskWorkStage(
	ctx context.Context,
	taskID string,
	stageID mo.Option[string],
) (web.SetTaskWorkStageResult, error) {
	out, err := s.repo.SetTaskStage(ctx, taskID, stageID)
	if err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			err = fmt.Errorf("%w: %w", web.ErrUnknownTask, err)
		case errors.Is(err, ErrTaskArchived):
			err = fmt.Errorf("%w: %w", web.ErrWorkStageTaskArchived, err)
		}
		return web.SetTaskWorkStageResult{}, fmt.Errorf("set work stage for task %q: %w", taskID, err)
	}
	s.live.NotifyWorkStagesChanged()
	return web.SetTaskWorkStageResult{
		TaskID:    taskID,
		WorkStage: out.WorkStage,
	}, nil
}

// stageSummary maps the repository counts and catalog entry to the Workbench contract.
func stageSummary(record StageRecord, _ int) web.WorkStageSummary {
	return web.WorkStageSummary{
		Stage:             record.Stage,
		ActiveTaskCount:   record.ActiveTaskCount,
		ArchivedTaskCount: record.ArchivedTaskCount,
	}
}
