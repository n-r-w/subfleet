//go:build !integration

package workstage

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// TestCatalogEdits validates inputs and wakes observers only after successful storage operations.
func TestCatalogEdits(t *testing.T) {
	t.Parallel()
	// Arrange a repository and observers with ordered commit expectations.
	ctrl := gomock.NewController(t)
	repo, live := NewMockRepository(ctrl), NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()
	stage := workstage.Stage{
		ID:        "stage_0123456789abcdef",
		Name:      "Review",
		Category:  workstage.CategoryWaiting,
		SortOrder: 1,
	}
	record := StageRecord{
		Stage:             stage,
		ActiveTaskCount:   1,
		ArchivedTaskCount: 2,
	}
	repo.EXPECT().ListStages(ctx).Return([]StageRecord{record}, nil)
	create := repo.EXPECT().
		CreateStage(ctx, gomock.Any()).
		DoAndReturn(func(_ any, input CreateStageInput) (StageRecord, error) {
			require.Regexp(t, `^stage_[0-9a-f]{16}$`, input.ID)
			require.Equal(t, stage.Name, input.Name)
			require.Equal(t, stage.Category, input.Category)
			return record, nil
		})
	gomock.InOrder(create, live.EXPECT().NotifyWorkStagesChanged(),
		repo.EXPECT().UpdateStage(ctx, UpdateStageInput{
			ID:       stage.ID,
			Name:     mo.Some("New"),
			Category: mo.Some(workstage.CategoryActive),
		}).Return(record, nil),
		live.EXPECT().NotifyWorkStagesChanged(),
		repo.EXPECT().ReorderStages(ctx, ReorderStagesInput{
			Category: stage.Category,
			StageIDs: []string{stage.ID},
		}).
			Return([]StageRecord{record}, nil), live.EXPECT().NotifyWorkStagesChanged(),
		repo.EXPECT().DeleteStage(ctx, stage.ID).Return(DeleteStageOutput{ClearedCount: 3}, nil),
		live.EXPECT().NotifyWorkStagesChanged())

	// Act and assert input validation prior to storage.
	_, err := svc.CreateWorkStage(ctx, web.CreateWorkStageRequest{
		Name:     " ",
		Category: stage.Category,
	})
	require.ErrorIs(t, err, workstage.ErrInvalidName)
	_, err = svc.CreateWorkStage(ctx, web.CreateWorkStageRequest{
		Name:     "Review",
		Category: "unknown",
	})
	require.ErrorIs(t, err, workstage.ErrInvalidCategory)
	_, err = svc.UpdateWorkStage(ctx, web.UpdateWorkStageRequest{
		ID:       stage.ID,
		Name:     mo.None[string](),
		Category: mo.None[workstage.Category](),
	})
	require.ErrorIs(t, err, web.ErrEmptyWorkStageUpdate)
	_, err = svc.UpdateWorkStage(ctx, web.UpdateWorkStageRequest{
		ID:       stage.ID,
		Name:     mo.Some("\t"),
		Category: mo.None[workstage.Category](),
	})
	require.ErrorIs(t, err, workstage.ErrInvalidName)
	_, err = svc.UpdateWorkStage(ctx, web.UpdateWorkStageRequest{
		ID:       stage.ID,
		Name:     mo.None[string](),
		Category: mo.Some(workstage.Category("bad")),
	})
	require.ErrorIs(t, err, workstage.ErrInvalidCategory)
	_, err = svc.ReorderWorkStages(ctx, web.ReorderWorkStagesRequest{
		Category: "bad",
		StageIDs: nil,
	})
	require.ErrorIs(t, err, workstage.ErrInvalidCategory)

	// Act and assert each successful result keeps the repository's counts and metadata.
	summary := web.WorkStageSummary{
		Stage:             stage,
		ActiveTaskCount:   1,
		ArchivedTaskCount: 2,
	}
	catalog, err := svc.ListWorkStages(ctx)
	require.NoError(t, err)
	require.Equal(t, []web.WorkStageSummary{summary}, catalog)
	created, err := svc.CreateWorkStage(ctx, web.CreateWorkStageRequest{
		Name:     " Review ",
		Category: stage.Category,
	})
	require.NoError(t, err)
	require.Equal(t, summary, created)
	updated, err := svc.UpdateWorkStage(ctx, web.UpdateWorkStageRequest{
		ID:       stage.ID,
		Name:     mo.Some(" New "),
		Category: mo.Some(workstage.CategoryActive),
	})
	require.NoError(t, err)
	require.Equal(t, summary, updated)
	ordered, err := svc.ReorderWorkStages(ctx, web.ReorderWorkStagesRequest{
		Category: stage.Category,
		StageIDs: []string{stage.ID},
	})
	require.NoError(t, err)
	require.Equal(t, []web.WorkStageSummary{summary}, ordered)
	deleted, err := svc.DeleteWorkStage(ctx, stage.ID)
	require.NoError(t, err)
	require.Equal(t, web.DeleteWorkStageResult{
		DeletedID:    stage.ID,
		ClearedCount: 3,
	}, deleted)
}

// TestWorkStageFailures verifies failed persistence never invalidates observers or loses error classifications.
func TestWorkStageFailures(t *testing.T) {
	t.Parallel()
	// Arrange a failing repository with no live notifications expected.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	svc := New(repo, NewMockLive(ctrl))
	ctx := t.Context()
	name, id := "Review", "stage"
	stageID := mo.Some(id)
	failure := errors.New("commit failed")
	repo.EXPECT().ListStages(ctx).Return(nil, failure)
	repo.EXPECT().CreateStage(ctx, gomock.Any()).Return(StageRecord{}, workstage.ErrDuplicateName)
	repo.EXPECT().UpdateStage(ctx, gomock.Any()).Return(StageRecord{}, workstage.ErrUnknownStage)
	repo.EXPECT().ReorderStages(ctx, gomock.Any()).Return(nil, workstage.ErrOrderMismatch)
	repo.EXPECT().DeleteStage(ctx, id).Return(DeleteStageOutput{}, failure)

	// Act and assert catalog errors stay identifiable.
	_, err := svc.ListWorkStages(ctx)
	require.ErrorIs(t, err, failure)
	_, err = svc.CreateWorkStage(ctx, web.CreateWorkStageRequest{
		Name:     name,
		Category: workstage.CategoryWaiting,
	})
	require.ErrorIs(t, err, workstage.ErrDuplicateName)
	_, err = svc.UpdateWorkStage(ctx, web.UpdateWorkStageRequest{
		ID:       id,
		Name:     mo.Some(name),
		Category: mo.None[workstage.Category](),
	})
	require.ErrorIs(t, err, workstage.ErrUnknownStage)
	_, err = svc.ReorderWorkStages(ctx, web.ReorderWorkStagesRequest{
		Category: workstage.CategoryWaiting,
		StageIDs: nil,
	})
	require.ErrorIs(t, err, workstage.ErrOrderMismatch)
	_, err = svc.DeleteWorkStage(ctx, id)
	require.ErrorIs(t, err, failure)

	// Arrange each root failure, then act and assert distinct boundary classifications.
	for _, pair := range []struct{ cause, want error }{
		{ErrTaskNotFound, web.ErrUnknownTask},
		{ErrTaskArchived, web.ErrWorkStageTaskArchived},
		{workstage.ErrUnknownStage, workstage.ErrUnknownStage},
		{branch.ErrFenced, branch.ErrFenced},
		{failure, failure},
	} {
		repo.EXPECT().SetTaskStage(ctx, "task", stageID).Return(SetTaskStageOutput{}, pair.cause)
		_, err = svc.SetTaskWorkStage(ctx, "task", stageID)
		require.ErrorIs(t, err, pair.want)
		require.ErrorIs(t, err, pair.cause)
	}
}

// TestSetTaskWorkStage notifies after assigning and clearing, with the committed stage in the response.
func TestSetTaskWorkStage(t *testing.T) {
	t.Parallel()
	// Arrange the results of assignment and clearing.
	ctrl := gomock.NewController(t)
	repo, live := NewMockRepository(ctrl), NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()
	stage := workstage.Stage{
		ID:        "stage",
		Name:      "Track",
		Category:  workstage.CategoryActive,
		SortOrder: 0,
	}
	for _, assignment := range []mo.Option[workstage.Stage]{mo.Some(stage), mo.None[workstage.Stage]()} {
		stageID := mo.TupleToOption(assignment.OrEmpty().ID, assignment.IsSome())
		gomock.InOrder(
			repo.EXPECT().SetTaskStage(ctx, "task", stageID).Return(SetTaskStageOutput{WorkStage: assignment}, nil),
			live.EXPECT().NotifyWorkStagesChanged(),
		)
		// Act and assert the committed assignment is returned.
		out, err := svc.SetTaskWorkStage(ctx, "task", stageID)
		require.NoError(t, err)
		require.Equal(t, web.SetTaskWorkStageResult{
			TaskID:    "task",
			WorkStage: assignment,
		}, out)
	}
}
