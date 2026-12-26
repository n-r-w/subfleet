// Package workstage orchestrates committed catalog edits and task stage assignment.
package workstage

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=workstage -build_constraint=!integration

// Assignment failures for root state, distinct from a missing catalog entry.
var (
	ErrTaskNotFound = errors.New("task root not found")
	ErrTaskArchived = errors.New("task root is archived")
)

// Repository applies catalog and root invariants against current durable state before committing.
type Repository interface {
	ListStages(context.Context) ([]StageRecord, error)
	CreateStage(context.Context, CreateStageInput) (StageRecord, error)
	UpdateStage(context.Context, UpdateStageInput) (StageRecord, error)
	ReorderStages(context.Context, ReorderStagesInput) ([]StageRecord, error)
	DeleteStage(context.Context, string) (DeleteStageOutput, error)
	SetTaskStage(context.Context, string, mo.Option[string]) (SetTaskStageOutput, error)
}

// Live invalidates Workbench observers after durable stage edits.
type Live interface {
	NotifyWorkStagesChanged()
}

// StageRecord describes a persisted catalog entry and its visible assignments.
type StageRecord struct {
	// Stage is the persisted catalog entry.
	Stage workstage.Stage
	// ActiveTaskCount counts active visible assignments.
	ActiveTaskCount int
	// ArchivedTaskCount counts archived visible assignments.
	ArchivedTaskCount int
}

// CreateStageInput carries a validated stage to append.
type CreateStageInput struct {
	// ID is the new stable catalog identifier.
	ID string
	// Name is the normalized stage name.
	Name string
	// Category identifies the target column.
	Category workstage.Category
}

// UpdateStageInput carries validated replacements for one stage.
type UpdateStageInput struct {
	// ID identifies the existing entry.
	ID string
	// Name replaces the normalized display name when present.
	Name mo.Option[string]
	// Category moves the stage when present and different.
	Category mo.Option[workstage.Category]
}

// ReorderStagesInput supplies the full ordering of one category.
type ReorderStagesInput struct {
	// Category identifies the affected column.
	Category workstage.Category
	// StageIDs is the requested order.
	StageIDs []string
}

// DeleteStageOutput records the usage affected by a committed deletion.
type DeleteStageOutput struct {
	// ClearedCount is the number of visible assignments cleared.
	ClearedCount int
}

// SetTaskStageOutput records a committed assignment.
type SetTaskStageOutput struct {
	// WorkStage is the new assignment, or none after clearing.
	WorkStage mo.Option[workstage.Stage]
}
