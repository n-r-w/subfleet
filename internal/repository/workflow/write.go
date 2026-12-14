package workflow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// Create declines a competing owner key or an occupied delegated session without consuming either.
func (s *Service) Create(
	ctx context.Context,
	sessionID mo.Option[string],
	origin session.Origin,
	key string,
	run workflow.Run,
) (bool, error) {
	var inserted bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var writeErr error
		inserted, writeErr = insert(ctx, tx, sessionID, origin, mo.Some(key), run)
		if writeErr != nil || !inserted {
			return writeErr
		}
		return insertEvent(ctx, tx, workflow.NewStartEvent(run, workflow.EventActivate))
	})
	return inserted && err == nil, err
}

// CreateAssignment adds the initial run to the session reservation.
func (s *Service) CreateAssignment(
	ctx context.Context,
	tx *sql.Tx,
	sessionID string,
	origin session.Origin,
	run workflow.Run,
) error {
	inserted, err := insert(ctx, tx, mo.Some(sessionID), origin, mo.None[string](), run)
	if err != nil {
		return err
	}
	if !inserted {
		return fmt.Errorf("session %s already has an active run", sessionID)
	}
	return insertEvent(ctx, tx, workflow.NewStartEvent(run, workflow.EventInitialWorkflow))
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
	sessionID mo.Option[string],
	origin session.Origin,
	key mo.Option[string],
	run workflow.Run,
) (bool, error) {
	const query = `INSERT INTO workflow_runs(
 id,workflow_id,session_id,initiator,cwd,physical_cwd,git_common_dir,start_key,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(start_key) WHERE session_id IS NULL DO NOTHING
 ON CONFLICT(session_id,start_key) DO NOTHING
 ON CONFLICT(session_id) WHERE status='` + workflow.Active + `' DO NOTHING`
	def, err := json.Marshal(run.Definition)
	if err != nil {
		return false, fmt.Errorf("encode workflow definition: %w", err)
	}
	route, visited, err := encodeProgress(run)
	if err != nil {
		return false, err
	}
	ms := run.UpdatedAt.UnixMilli()
	res, err := tx.ExecContext(ctx, query, run.ID, run.Definition.ID, sessionID.ToPointer(),
		origin.Initiator, origin.CWD, origin.PhysicalCWD, origin.GitCommonDir.ToPointer(), key.ToPointer(),
		string(def), route, visited, run.Stage().ID, run.Revision, run.Status, ms, ms)
	if err != nil {
		return false, fmt.Errorf("insert workflow run: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Save changes a single active revision and inserts any successor in the same commit.
func (s *Service) Save(
	ctx context.Context,
	sessionID mo.Option[string],
	record usecase.Record,
	event workflow.Event,
	next mo.Option[workflow.Run],
) (bool, error) {
	const update = `UPDATE workflow_runs SET route_json=?,visited_json=?,stage_id=?,revision=?,status=?,
 last_ground=?,last_basis=?,reason=?,successor_id=?,updated_at_ms=?
 WHERE id=? AND session_id IS ? AND status='` + workflow.Active + `' AND revision=?`
	run := record.Run
	route, visited, err := encodeProgress(run)
	if err != nil {
		return false, err
	}
	var changed bool
	err = s.db.Transact(ctx, func(tx *sql.Tx) error {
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
			sessionID.ToPointer(),
			run.Revision-1,
		)
		if execErr != nil {
			return fmt.Errorf("update workflow run: %w", execErr)
		}
		n, countErr := res.RowsAffected()
		if countErr != nil || n == 0 {
			return countErr
		}
		changed = true
		if eventErr := insertEvent(ctx, tx, event); eventErr != nil {
			return eventErr
		}
		if successor, ok := next.Get(); ok {
			created, writeErr := insert(ctx, tx, sessionID, record.Origin, mo.None[string](), successor)
			if writeErr != nil {
				return writeErr
			}
			if !created {
				return errors.New("replacement workflow was not inserted")
			}
			return insertEvent(ctx, tx, workflow.NewStartEvent(successor, workflow.EventActivate))
		}
		return nil
	})
	return changed && err == nil, err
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
