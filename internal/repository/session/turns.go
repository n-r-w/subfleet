package session

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

const (
	sessionID      = state.IDPrefix + "%d" // sessionID formats both global and owner-local session identifiers.
	firstTurn      = 1                     // firstTurn is the prompt number for initial submission.
	allocateGlobal = `INSERT INTO sequences(name,last_value) VALUES('session',1)
 ON CONFLICT(name) DO UPDATE SET last_value=last_value+1 RETURNING last_value`
	allocateLocal = `UPDATE orchestrators SET last_local_seq=last_local_seq+1 WHERE id=? RETURNING last_local_seq`
	insertSession = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,pending_run_id,
 cwd,physical_cwd,git_common_dir,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json,managed_agent_json)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,'')) RETURNING execution_revision`
	advanceSession = `UPDATE sessions SET status=?, outcome=?,
 pending_run_id=CASE WHEN ? THEN NULL ELSE pending_run_id END,
 deferred_run_id=CASE WHEN ? THEN NULL
                      WHEN ? THEN COALESCE(pending_run_id,deferred_run_id)
                      ELSE deferred_run_id END,
 last_failure_json=?, execution_revision=execution_revision+1, prompt_number=?,
 backend_session_id=COALESCE(NULLIF(?,''),backend_session_id),
 handler_id=COALESCE(NULLIF(?,''),handler_id),installed_version=COALESCE(NULLIF(?,''),installed_version),
 runtime_json=CASE WHEN ? IS NULL THEN runtime_json ELSE NULLIF(?,'') END,
 observation_json=COALESCE(NULLIF(?,''),observation_json),
 turn_started_at_ms=COALESCE(?,turn_started_at_ms),last_turn_at_ms=COALESCE(?,last_turn_at_ms)
 WHERE id=? AND execution_revision=?`
	insertEvent = `INSERT INTO session_events(session_id,seq,prompt_number,kind,payload_json,created_at_ms)
 VALUES(?,?,?,?,?,?)`
	insertResult = `INSERT INTO turn_results(
 session_id,prompt_number,outcome,response,failure_json,completed_at_ms,duration_ms)
 VALUES(?,?,?,?,?,?,?)`
)

// launchRecord is the common immutable portion of a saved launch.
type launchRecord struct {
	Agent            string   `json:"agent"`
	Backend          string   `json:"backend"`
	Depth            uint64   `json:"depth"`
	IdleTTLSeconds   int      `json:"idle_ttl_seconds"`
	Model            string   `json:"model"`
	Thinking         string   `json:"thinking"`
	Instructions     string   `json:"instructions"`
	InstructionsFile string   `json:"instructions_file"`
	Tools            []string `json:"tools"`
	ExcludeTools     []string `json:"exclude_tools"`
}

// CreateSession atomically reserves owner-local and global identities and the first history entry.
func (s *Service) CreateSession(ctx context.Context, data session.NewSession) (state.View, error) {
	role := data.Settings.Role
	settings, err := json.Marshal(
		launchRecord{
			Agent:            data.Settings.Agent,
			Backend:          role.Backend,
			Depth:            data.Settings.Depth,
			IdleTTLSeconds:   data.Settings.IdleTTLSeconds,
			Model:            role.Model,
			Thinking:         role.Thinking,
			Instructions:     role.Instructions,
			InstructionsFile: role.InstructionsFile,
			Tools:            role.Tools,
			ExcludeTools:     role.ExcludeTools,
		},
	)
	if err != nil {
		return state.View{}, fmt.Errorf("encode immutable launch settings: %w", err)
	}
	var view state.View
	err = s.db.Transact(ctx, func(tx *sql.Tx) error {
		var global, local int64
		if allocationErr := tx.QueryRowContext(ctx, allocateGlobal).Scan(&global); allocationErr != nil {
			return fmt.Errorf("allocate global session ID: %w", allocationErr)
		}
		if allocationErr := tx.QueryRowContext(ctx, allocateLocal, data.Owner).Scan(&local); allocationErr != nil {
			return fmt.Errorf("allocate owner-local session ID: %w", allocationErr)
		}
		run, assigned := data.Assignment.Get()
		view = state.View{
			ID:          fmt.Sprintf(sessionID, global),
			LocalID:     fmt.Sprintf(sessionID, local),
			Agent:       data.Settings.Agent,
			Description: data.Description,
			Status:      state.Starting,
			Revision:    0,
			LastSeq:     0,
			HasRuntime:  false,
			Outcome:     mo.None[state.Outcome](),
			Response:    mo.None[string](),
			Failure:     mo.None[state.FailureError](),
		}
		ms := data.CreatedAt.UnixMilli()
		insertErr := tx.QueryRowContext(
			ctx,
			insertSession,
			view.ID,
			data.Owner,
			view.LocalID,
			view.Agent,
			role.Backend,
			data.Prepared.Driver,
			data.Settings.Initiator,
			mo.TupleToOption(run.ID, assigned).ToPointer(),
			data.CWD,
			data.PhysicalCWD,
			data.GitCommonDir.ToPointer(),
			view.Description,
			view.Status,
			firstTurn,
			view.LastSeq,
			data.Prepared.HandlerID,
			data.Prepared.InstalledVersion,
			ms,
			ms,
			ms,
			string(settings),
			string(data.Prepared.Snapshot),
			data.Prepared.ManagedAgent,
		).Scan(&view.Revision)
		if insertErr != nil {
			return fmt.Errorf("insert session %s: %w", view.ID, insertErr)
		}
		view.LastSeq, insertErr = appendEvent(ctx, tx, view.ID, firstTurn, state.SessionCreated, emptyPayload, ms)
		if insertErr != nil {
			return insertErr
		}
		if assigned {
			view.LastSeq, insertErr = s.assignments.CreateAssignment(
				ctx,
				tx,
				view.ID,
				data.Origin(),
				run,
				data.CreatedAt,
			)
		}
		return insertErr
	})
	if err != nil {
		return state.View{}, err
	}
	return view, nil
}

// CommitTurn returns the final history cursor only after the entire execution batch commits.
func (s *Service) CommitTurn(
	ctx context.Context, update session.TurnUpdate, following ...session.TurnUpdate,
) (int64, error) {
	var seq int64
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var err error
		seq, err = s.commitUpdate(ctx, tx, update)
		if err != nil {
			return err
		}
		for i := range following {
			seq, err = s.commitUpdate(ctx, tx, following[i])
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// commitUpdate checks execution state before allocating any history in the transaction.
func (s *Service) commitUpdate(ctx context.Context, tx *sql.Tx, update session.TurnUpdate) (int64, error) {
	view := update.View
	failure, err := encodeFailure(view.Failure)
	if err != nil {
		return 0, err
	}
	body, err := encodeEvent(update)
	if err != nil {
		return 0, fmt.Errorf("encode session history: %w", err)
	}
	ms := update.At.UnixMilli()
	var started, last sql.NullInt64
	if update.Event.RecordsTurnAcceptance() {
		started = sql.NullInt64{
			Int64: update.StartedAt.UnixMilli(),
			Valid: true,
		}
		last = started
	}
	terminal := update.RecordsResult()
	if terminal {
		last = sql.NullInt64{
			Int64: ms,
			Valid: true,
		}
	}
	result, updateErr := tx.ExecContext(
		ctx,
		advanceSession,
		view.Status,
		view.Outcome,
		update.Assignment != session.AssignmentKeep,
		update.Assignment == session.AssignmentDelivered,
		update.Assignment == session.AssignmentDeferPending,
		failure,
		update.PromptNumber,
		update.BackendID,
		update.Binding.HandlerID,
		update.Binding.InstalledVersion,
		update.DriverState.Runtime,
		update.DriverState.Runtime,
		update.DriverState.Observation,
		started,
		last,
		view.ID,
		view.Revision-1,
	)
	if updateErr != nil {
		return 0, fmt.Errorf("update session %s: %w", view.ID, updateErr)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, fmt.Errorf("session %s missing or stale at execution revision %d", view.ID, view.Revision-1)
	}
	if terminal {
		if resultErr := s.appendResult(ctx, tx, update, failure); resultErr != nil {
			return 0, resultErr
		}
	}
	return appendEvent(ctx, tx, view.ID, update.EventPromptNumber, update.Event, body, ms)
}

// appendResult records the terminal outcome and closes any unaccepted assignment.
func (s *Service) appendResult(
	ctx context.Context,
	tx *sql.Tx,
	update session.TurnUpdate,
	failure sql.NullString,
) error {
	view := update.View
	ms := update.At.UnixMilli()
	var duration int64
	if !update.StartedAt.IsZero() {
		duration = update.At.Sub(update.StartedAt).Milliseconds()
	}
	if _, resultErr := tx.ExecContext(
		ctx,
		insertResult,
		view.ID,
		update.PromptNumber,
		view.Outcome,
		view.Response,
		failure,
		ms,
		duration,
	); resultErr != nil {
		return fmt.Errorf("insert turn result for %s: %w", view.ID, resultErr)
	}
	if runID, failed := update.FailedAssignment.Get(); failed {
		return s.assignments.FailAssignment(ctx, tx, view.ID, runID, update.At)
	}
	return nil
}

// appendEvent extends the transaction's ordered session history.
func appendEvent(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	promptNumber int64,
	kind state.EventKind,
	body string,
	ms int64,
) (int64, error) {
	seq, err := activity.Execution(ctx, tx, id, ms)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, insertEvent, id, seq, promptNumber, kind, body, ms); err != nil {
		return 0, fmt.Errorf("append %s event %d for %s: %w", kind, seq, id, err)
	}
	return seq, nil
}
