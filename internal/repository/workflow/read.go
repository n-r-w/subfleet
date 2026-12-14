package workflow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	usecase "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// selectRecord restricts the immutable definition and progress to the owner.
const selectRecord = `SELECT id,initiator,cwd,physical_cwd,git_common_dir,revision,status,updated_at_ms,
 last_ground,last_basis,reason,successor_id,definition_json,route_json,visited_json
 FROM workflow_runs WHERE session_id IS ? AND `

// Started retrieves even a closed run when retrying the original start.
func (s *Service) Started(
	ctx context.Context,
	sessionID mo.Option[string],
	key string,
) (mo.Option[usecase.Record], error) {
	return readRecord(
		s.db.Reader.QueryRowContext(ctx, selectRecord+"start_key=?", sessionID.ToPointer(), key),
	)
}

// Read loads the addressed task under the same owner check as a retry.
func (s *Service) Read(ctx context.Context, sessionID mo.Option[string], id string) (mo.Option[usecase.Record], error) {
	return readRecord(
		s.db.Reader.QueryRowContext(ctx, selectRecord+"id=?", sessionID.ToPointer(), id),
	)
}

// readRecord retains known attribution if decoding a selected row fails.
func readRecord(row *sql.Row) (mo.Option[usecase.Record], error) {
	var record usecase.Record
	origin, run := &record.Origin, &record.Run
	var ms int64
	var def, route, visited []byte
	err := row.Scan(
		&run.ID,
		&origin.Initiator,
		&origin.CWD,
		&origin.PhysicalCWD,
		&origin.GitCommonDir,
		&run.Revision,
		&run.Status,
		&ms,
		&run.LastGround,
		&run.LastBasis,
		&run.Reason,
		&run.Successor,
		&def,
		&route,
		&visited,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return mo.None[usecase.Record](), nil
	}
	if err != nil {
		return mo.TupleToOption(record, origin.Initiator != ""), fmt.Errorf("read workflow: %w", err)
	}
	run.UpdatedAt = time.UnixMilli(ms).UTC()
	if err = json.Unmarshal(def, &run.Definition); err != nil {
		return mo.Some(record), fmt.Errorf("decode definition: %w", err)
	}
	if err = json.Unmarshal(route, &run.Route); err != nil {
		return mo.Some(record), fmt.Errorf("decode route: %w", err)
	}
	if err = json.Unmarshal(visited, &run.Visited); err != nil {
		return mo.Some(record), fmt.Errorf("decode visits: %w", err)
	}
	if len(run.Route) == 0 || run.Stage().ID == "" || run.Visited == nil {
		return mo.Some(record), errors.New("incomplete saved workflow progress")
	}
	return mo.Some(record), nil
}

// Find reads only selectable references, not private instructions.
func (s *Service) Find(
	ctx context.Context,
	sessionID mo.Option[string],
	physicalCWD string,
) (_ []usecase.Candidate, err error) {
	const (
		candidates = `SELECT id,workflow_id,stage_id,cwd,updated_at_ms
 FROM workflow_runs WHERE status='` + workflow.Active + `' AND `
		standalone = candidates + `session_id IS NULL AND physical_cwd=? ORDER BY updated_at_ms DESC,id`
		delegated  = candidates + `session_id=?`
	)
	query, scope := standalone, physicalCWD
	if id, ok := sessionID.Get(); ok {
		query, scope = delegated, id
	}
	rows, err := s.db.Reader.QueryContext(ctx, query, scope)
	if err != nil {
		return nil, fmt.Errorf("find workflow runs: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var result []usecase.Candidate
	for rows.Next() {
		var c usecase.Candidate
		var ms int64
		if err = rows.Scan(&c.ID, &c.WorkflowID, &c.StageID, &c.CWD, &ms); err != nil {
			return nil, fmt.Errorf("read workflow candidate: %w", err)
		}
		c.UpdatedAt = time.UnixMilli(ms).UTC()
		result = append(result, c)
	}
	return result, rows.Err()
}

// Current finds the session's active run and whether it still awaits its initial activation.
func (s *Service) Current(ctx context.Context, id string) (mo.Option[string], bool, error) {
	const query = `SELECT w.id, w.id IS s.deferred_run_id FROM workflow_runs w
 JOIN sessions s ON s.id=w.session_id WHERE w.status=? AND w.session_id=?`
	var runID string
	var deferred bool
	err := s.db.Reader.QueryRowContext(ctx, query, workflow.Active, id).Scan(&runID, &deferred)
	if errors.Is(err, sql.ErrNoRows) {
		return mo.None[string](), false, nil
	}
	if err != nil {
		return mo.None[string](), false, fmt.Errorf("read session workflow: %w", err)
	}
	return mo.Some(runID), deferred, nil
}
