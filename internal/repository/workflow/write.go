package workflow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// Create commits the run and its activation together, declining an already occupied owner.
func (s *Service) Create(
	ctx context.Context,
	owner usecase.Owner,
	record usecase.Record,
	change usecase.Change,
) (bool, error) {
	var inserted bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var writeErr error
		inserted, writeErr = insert(ctx, tx, owner, record.Origin, record.Run)
		if writeErr != nil || !inserted {
			return writeErr
		}
		if err := activity.Effect(ctx, tx, change.CallID, owner.OrchestratorID.OrEmpty(), record.Run.ID); err != nil {
			return err
		}
		return appendChange(ctx, tx, owner, change)
	})
	return inserted && err == nil, err
}

// CreateStandalone activates the saved top-level graph inside chat creation.
func (s *Service) CreateStandalone(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	origin delegation.Origin,
	run workflow.Run,
) error {
	owner := usecase.Owner{
		SessionID:      mo.None[string](),
		OrchestratorID: mo.Some(id),
	}
	ok, err := insert(ctx, tx, owner, origin, run)
	if err != nil {
		return err
	}
	if !ok {
		return workflow.ErrActiveRun
	}
	return appendChange(ctx, tx, owner, usecase.Change{
		CallID:   mo.None[string](),
		Event:    workflow.NewStartEvent(run, workflow.EventActivate),
		Resident: false,
	})
}

// CreateAssignment adds the initial run to the session reservation.
func (s *Service) CreateAssignment(
	ctx context.Context,
	tx *sql.Tx,
	sessionID string,
	origin delegation.Origin,
	run workflow.Run,
	at time.Time,
) (int64, error) {
	owner := usecase.Owner{
		SessionID:      mo.Some(sessionID),
		OrchestratorID: mo.None[string](),
	}
	inserted, err := insert(ctx, tx, owner, origin, run)
	if err != nil {
		return 0, err
	}
	if !inserted {
		return 0, fmt.Errorf("session %s already has an active run", sessionID)
	}
	event := workflow.NewStartEvent(run, workflow.EventInitialWorkflow)
	if eventErr := insertEvent(ctx, tx, event); eventErr != nil {
		return 0, eventErr
	}
	return activity.Workflow(ctx, tx, sessionID, event, at, true)
}

// appendChange publishes the selected change in the owner's history.
func appendChange(ctx context.Context, tx *sql.Tx, owner usecase.Owner, change usecase.Change) error {
	if err := insertEvent(ctx, tx, change.Event); err != nil {
		return err
	}
	if id, delegated := owner.SessionID.Get(); delegated {
		_, err := activity.Workflow(ctx, tx, id, change.Event, change.Event.CreatedAt, change.Resident)
		return err
	}

	return activity.Standalone(ctx, tx, owner.OrchestratorID.OrEmpty(), change.Event)
}

// FailAssignment closes only the run reserved for this unaccepted session.
func (s *Service) FailAssignment(ctx context.Context, tx *sql.Tx, sessionID, runID string, at time.Time) error {
	const query = `UPDATE workflow_runs SET status=?,revision=revision+1,updated_at_ms=?
 WHERE id=? AND session_id=? AND status=?`
	result, err := tx.ExecContext(ctx, query, workflow.Failed, at.UnixMilli(), runID, sessionID, workflow.Active)
	if err != nil {
		return fmt.Errorf("close assignment %s: %w", runID, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("assignment %s is not active for session %s", runID, sessionID)
	}
	return nil
}

// insert stores the expanded graph once, alongside the searchable initial state.
func insert(
	ctx context.Context,
	tx *sql.Tx,
	owner usecase.Owner,
	origin delegation.Origin,
	run workflow.Run,
) (bool, error) {
	const query = `INSERT INTO workflow_runs(
 id,workflow_id,session_id,orchestrator_id,initiator,cwd,physical_cwd,git_common_dir,description,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(session_id) WHERE status='` + workflow.Active + `' DO NOTHING
 ON CONFLICT(orchestrator_id) WHERE status='` + workflow.Active + `' DO NOTHING`
	def, err := json.Marshal(run.Definition)
	if err != nil {
		return false, fmt.Errorf("encode workflow definition: %w", err)
	}
	route, visited, err := encodeProgress(run)
	if err != nil {
		return false, err
	}
	ms := run.UpdatedAt.UnixMilli()
	res, err := tx.ExecContext(
		ctx,
		query,
		run.ID,
		run.Definition.ID,
		owner.SessionID.ToPointer(),
		owner.OrchestratorID.ToPointer(),
		origin.Initiator,
		origin.CWD,
		origin.PhysicalCWD,
		origin.GitCommonDir.ToPointer(),
		run.TaskDescription,
		string(def),
		route,
		visited,
		run.Stage().ID,
		run.Revision,
		run.Status,
		ms,
		ms,
	)
	if err != nil {
		return false, fmt.Errorf("insert workflow run: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Save changes a single active revision and inserts any successor in the same commit.
func (s *Service) Save(
	ctx context.Context,
	owner usecase.Owner,
	record usecase.Record,
	change usecase.Change,
	next mo.Option[workflow.Run],
) (bool, error) {
	var changed bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var saveErr error
		changed, saveErr = saveRun(ctx, tx, owner, record, change, next)
		return saveErr
	})
	return changed && err == nil, err
}

// ReplaceStandalone uses the same revision check and history writes as an MCP replacement.
func (*Service) ReplaceStandalone(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	origin delegation.Origin,
	prior, next workflow.Run,
) error {
	changed, err := saveRun(ctx, tx, usecase.Owner{
		SessionID:      mo.None[string](),
		OrchestratorID: mo.Some(id),
	},
		usecase.Record{
			Origin: origin,
			Run:    prior,
		},
		usecase.Change{
			CallID:   mo.None[string](),
			Event:    workflow.NewReplaceEvent(prior, next),
			Resident: false,
		},
		mo.Some(next))
	if err == nil && !changed {
		return workflow.ErrRunUnavailable
	}
	return err
}

// saveRun applies an optimistic revision update, appends its event, and optionally inserts a successor run.
func saveRun(
	ctx context.Context,
	tx *sql.Tx,
	owner usecase.Owner,
	record usecase.Record,
	change usecase.Change,
	next mo.Option[workflow.Run],
) (bool, error) {
	const update = `UPDATE workflow_runs SET route_json=?,visited_json=?,stage_id=?,revision=?,status=?,
 last_ground=?,last_basis=?,reason=?,successor_id=?,updated_at_ms=?
 WHERE id=? AND session_id IS ? AND orchestrator_id IS ? AND status='` + workflow.Active + `' AND revision=?`
	run := record.Run
	route, visited, err := encodeProgress(run)
	if err != nil {
		return false, err
	}
	res, execErr := tx.ExecContext(
		ctx,
		update,
		route,
		visited,
		run.Stage().ID,
		run.Revision,
		run.Status,
		run.LastGround.ToPointer(),
		run.LastBasis.ToPointer(),
		run.Reason.ToPointer(),
		run.Successor.ToPointer(),
		run.UpdatedAt.UnixMilli(),
		run.ID,
		owner.SessionID.ToPointer(),
		owner.OrchestratorID.ToPointer(),
		run.Revision-1,
	)
	if execErr != nil {
		return false, fmt.Errorf("update workflow run: %w", execErr)
	}
	n, countErr := res.RowsAffected()
	if countErr != nil || n == 0 {
		return false, countErr
	}

	if effectErr := activity.Effect(ctx, tx, change.CallID, owner.OrchestratorID.OrEmpty(), run.ID); effectErr != nil {
		return false, effectErr
	}
	if eventErr := appendChange(ctx, tx, owner, change); eventErr != nil {
		return false, eventErr
	}
	if successor, ok := next.Get(); ok {
		created, writeErr := insert(ctx, tx, owner, record.Origin, successor)
		if writeErr != nil {
			return false, writeErr
		}
		if !created {
			return false, errors.New("replacement workflow was not inserted")
		}
		event := workflow.NewStartEvent(successor, workflow.EventActivate)
		// A delegated replacement already identifies its successor in session history.
		if owner.SessionID.IsSome() {
			return true, insertEvent(ctx, tx, event)
		}
		return true, appendChange(ctx, tx, owner, usecase.Change{
			CallID:   mo.None[string](),
			Event:    event,
			Resident: change.Resident,
		})
	}
	return true, nil
}

// encodeProgress serializes the route separately from all visits.
func encodeProgress(run workflow.Run) (routeJSON, visitedJSON string, err error) {
	route, err := json.Marshal(run.Route)
	if err != nil {
		return "", "", fmt.Errorf("encode route: %w", err)
	}
	visited, err := json.Marshal(run.Visited)
	if err != nil {
		return "", "", fmt.Errorf("encode visits: %w", err)
	}
	return string(route), string(visited), nil
}
