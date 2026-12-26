package web

import (
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// Work-stage request failures owned by the Workbench boundary.
var (
	ErrEmptyWorkStageUpdate  = errors.New("name or category is required")
	ErrWorkStageTaskArchived = errors.New("cannot assign a work stage to an archived task")
)

// WorkStageSummary describes a catalog stage and its assignment counts.
type WorkStageSummary struct {
	// Stage is the catalog entry.
	Stage workstage.Stage
	// ActiveTaskCount counts visible active assignments.
	ActiveTaskCount int
	// ArchivedTaskCount counts visible archived assignments.
	ArchivedTaskCount int
}

// CreateWorkStageRequest names a stage to append to its category.
type CreateWorkStageRequest struct {
	// Name is the requested display name.
	Name string
	// Category identifies the target column.
	Category workstage.Category
}

// UpdateWorkStageRequest changes a stage name, category, or both.
type UpdateWorkStageRequest struct {
	// ID identifies the existing catalog entry.
	ID string
	// Name replaces the display name when present.
	Name mo.Option[string]
	// Category moves the stage when present and different.
	Category mo.Option[workstage.Category]
}

// ReorderWorkStagesRequest supplies a complete ordering for one category.
type ReorderWorkStagesRequest struct {
	// Category identifies the column whose order changes.
	Category workstage.Category
	// StageIDs lists every stage in the category in desired order.
	StageIDs []string
}

// DeleteWorkStageResult describes the committed deletion.
type DeleteWorkStageResult struct {
	// DeletedID is the removed stage.
	DeletedID string
	// ClearedCount is the number of visible active and archived assignments cleared.
	ClearedCount int
}

// SetTaskWorkStageResult describes a committed task assignment or clearing.
type SetTaskWorkStageResult struct {
	// TaskID identifies the updated root.
	TaskID string
	// WorkStage is the newly assigned stage, if any.
	WorkStage mo.Option[workstage.Stage]
}
