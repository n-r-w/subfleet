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
const selectRecord = `SELECT id,initiator,cwd,physical_cwd,git_common_dir,description,revision,status,updated_at_ms,
 last_ground,last_basis,reason,successor_id,definition_json,route_json,visited_json
 FROM workflow_runs WHERE session_id IS ? AND orchestrator_id IS ?`

// ActiveStandalone selects the current revision in Execution's admission transaction.
func (*Service) ActiveStandalone(ctx context.Context, tx *sql.Tx, id string) (mo.Option[workflow.Run], error) {
	const query = selectRecord + " AND status=?"
	record, err := readRecord(tx.QueryRowContext(ctx, query, nil, id, workflow.Active))
	v, ok := record.Get()
	return mo.TupleToOption(v.Run, ok), err
}

// Read loads the addressed task under the verified owner check.
func (s *Service) Read(ctx context.Context, owner usecase.Owner, id string) (mo.Option[usecase.Record], error) {
	return readRecord(
		s.db.Reader.QueryRowContext(
			ctx,
			selectRecord+` AND id=?`,
			owner.SessionID.ToPointer(),
			owner.OrchestratorID.ToPointer(),
			id,
		),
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
		&run.TaskDescription,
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
	owner usecase.Owner,
	physicalCWD mo.Option[string],
) (_ []usecase.Candidate, err error) {
	const (
		candidates = `SELECT id,workflow_id,stage_id,cwd,description,updated_at_ms
 FROM workflow_runs WHERE status='` + workflow.Active + `' AND `
		standaloneAll = candidates + `session_id IS NULL AND orchestrator_id=? ORDER BY updated_at_ms DESC,id`
		standaloneDir = candidates +
			`session_id IS NULL AND orchestrator_id=? AND physical_cwd=? ORDER BY updated_at_ms DESC,id`
		delegated = candidates + `session_id=?`
	)
	var rows *sql.Rows
	switch {
	case owner.SessionID.IsSome():
		rows, err = s.db.Reader.QueryContext(ctx, delegated, owner.SessionID.OrEmpty())
	case physicalCWD.IsSome():
		rows, err = s.db.Reader.QueryContext(ctx, standaloneDir, owner.OrchestratorID.OrEmpty(), physicalCWD.OrEmpty())
	default:
		rows, err = s.db.Reader.QueryContext(ctx, standaloneAll, owner.OrchestratorID.OrEmpty())
	}
	if err != nil {
		return nil, fmt.Errorf("find workflow runs: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var result []usecase.Candidate
	for rows.Next() {
		var c usecase.Candidate
		var ms int64
		if err = rows.Scan(&c.ID, &c.WorkflowID, &c.StageID, &c.CWD, &c.Description, &ms); err != nil {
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
