package web

import (
	"context"
	"encoding/json/v2"
	"errors"
)

// Distinct read projections may share a checkout slot, not each other's response.
const (
	automaticTaskChanges         = "task-changes"
	automaticTaskDiff            = "task-diff"
	automaticProjectChanges      = "project-changes"
	automaticProjectDiff         = "project-diff"
	automaticCheckoutStatus      = "checkout-status"
	automaticCheckoutObservation = "checkout-observation"
	automaticTaskDecorations     = "task-decorations"
	automaticProjectDecorations  = "project-decorations"
)

// AutomaticGitUsecase admits background projections independently of explicit user reads.
type AutomaticGitUsecase interface {
	// ReadAutomaticGit resolves the physical checkout and shares queued work for an identical projection.
	ReadAutomaticGit(context.Context, MonitorInterest, string, func(context.Context) (any, error)) (any, error)
}

// automaticTarget selects the owner for computing the physical checkout budget key.
func automaticTarget(target ReviewTarget, kind MonitorInterestKind) MonitorInterest {
	return MonitorInterest{
		WorktreePath: target.WorktreePath.OrEmpty(),
		Key:          "",
		Kind:         kind,
		ProjectKey:   target.ProjectKey,
		WorktreeID:   target.WorktreeID.OrEmpty(),
		TaskID:       target.TaskID,
		SessionID:    target.SessionID.OrEmpty(),
		Scope:        "",
		Path:         "",
		Token:        "",
	}
}

// fileDecorationTarget preserves the Files checkout selector for scheduling.
func fileDecorationTarget(target FileBrowserTarget) MonitorInterest {
	return MonitorInterest{
		WorktreePath: target.WorktreePath.OrEmpty(),
		Key:          "",
		Kind:         MonitorSearch,
		ProjectKey:   target.ProjectKey,
		WorktreeID:   target.WorktreeID.OrEmpty(),
		TaskID:       target.TaskID,
		SessionID:    target.SessionID.OrEmpty(),
		Scope:        "",
		Path:         "",
		Token:        "",
	}
}

// readGitProjection leaves manual reads immediate and schedules only explicitly automatic requests.
func readGitProjection[T any](ctx context.Context, s *Service, automatic bool, target MonitorInterest, operation string,
	request any, read func(context.Context) (T, error),
) (T, error) {
	if !automatic {
		return read(ctx)
	}
	var zero T
	encoded, err := json.Marshal(request)
	if err != nil {
		return zero, err
	}
	result, err := s.monitorDemand.ReadAutomaticGit(
		ctx,
		target,
		operation+":"+string(encoded),
		func(job context.Context) (any, error) {
			return read(job)
		},
	)
	if result == nil {
		return zero, err
	}
	value, ok := result.(T)
	if !ok {
		return zero, errors.New("unexpected automatic Git projection result")
	}
	return value, err
}
