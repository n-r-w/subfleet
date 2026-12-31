package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Initial prompt numbering and SQL statements for session creation, updates, events, and turn results.
const (
	firstTurn     = 1 // firstTurn is the prompt number for initial submission.
	insertSession = `INSERT INTO sessions(
 id,orchestrator_id,local_session_id,agent,backend,driver,initiator,pending_run_id,
 cwd,physical_cwd,git_common_dir,description,
 status,prompt_number,execution_revision,attempt_id,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json,managed_agent_json)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,''))`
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
 WHERE id=? AND execution_revision=? AND attempt_id=?`
	insertEvent = `INSERT INTO session_events(session_id,seq,prompt_number,kind,payload_json,created_at_ms)
 VALUES(?,?,?,?,?,?)`
	insertResult = `INSERT INTO turn_results(
 session_id,prompt_number,outcome,response,failure_json,completed_at_ms,duration_ms,stopped_by)
 VALUES(?,?,?,?,?,?,?,?)`
	updateSessionMetrics = `UPDATE sessions SET context_used_tokens=?,context_limit_tokens=?,
 usage_total_tokens=?,usage_input_tokens=?,usage_output_tokens=?,usage_cached_input_tokens=?,
 usage_cost_amount=?,usage_cost_currency=? WHERE id=?`
)

// launchRecord is the common immutable portion of a saved launch.
type launchRecord struct {
	// Agent identifies the configured agent role name.
	Agent string `json:"agent"`
	// Backend identifies the execution backend backing the agent role.
	Backend string `json:"backend"`
	// Depth records the delegation depth of the session.
	Depth uint64 `json:"depth"`
	// IdleTTLSeconds is the idle timeout in seconds before releasing the runtime.
	IdleTTLSeconds int `json:"idle_ttl_seconds"`
	// Model is the configured model override, if any.
	Model string `json:"model"`
	// Thinking is the configured thinking/reasoning setting, if any.
	Thinking string `json:"thinking"`
	// Instructions holds inline role instructions captured at launch.
	Instructions string `json:"instructions"`
	// InstructionsFile holds the path to role instructions file captured at launch.
	InstructionsFile string `json:"instructions_file"`
	// Tools lists tools explicitly allowed for the session.
	Tools []string `json:"tools"`
	// ExcludeTools lists tools explicitly excluded from the session.
	ExcludeTools []string `json:"exclude_tools"`
}

// CreateSession atomically reserves owner-local and global identities and the first history entry.
func (s *Service) CreateSession(ctx context.Context, data executionuc.NewSession) (delegation.View, error) {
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
		return delegation.View{}, fmt.Errorf("encode immutable launch settings: %w", err)
	}
	var view delegation.View
	err = s.db.Transact(ctx, func(tx *sql.Tx) error {
		if fenceErr := ownerFence(ctx, tx, data.Owner); fenceErr != nil {
			return fenceErr
		}
		if checkoutErr := checkOwnerCheckout(ctx, tx, data.Owner, data.PhysicalCWD); checkoutErr != nil {
			return checkoutErr
		}
		if data.Reservation != "" {
			const promote = "DELETE FROM launch_reservations WHERE id=? AND owner=?"
			if _, promoteErr := tx.ExecContext(ctx, promote, data.Reservation, data.Owner); promoteErr != nil {
				return promoteErr
			}
		}
		globalID, localID, allocationErr := registration.ReserveSessionIDs(ctx, tx, data.Owner)
		if allocationErr != nil {
			return allocationErr
		}
		run, assigned := data.Assignment.Get()
		view = delegation.View{
			ResultAttempt:      mo.None[int64](),
			Delivered:          false,
			CandidateDelivered: false,

			State:       execution.Reserve(globalID),
			LocalID:     localID,
			Agent:       data.Settings.Agent,
			Description: data.Description,
		}
		ms := data.CreatedAt.UnixMilli()
		_, insertErr := tx.ExecContext(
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
			view.Version.Revision,
			view.Version.AttemptID,
			view.LastSeq,
			data.Prepared.HandlerID,
			data.Prepared.InstalledVersion,
			ms,
			ms,
			ms,
			string(settings),
			string(data.Prepared.Snapshot),
			data.Prepared.ManagedAgent,
		)
		if insertErr != nil {
			return fmt.Errorf("insert session %s: %w", view.ID, insertErr)
		}
		if effectErr := activity.Effect(ctx, tx, data.CallID, data.Owner, view.ID); effectErr != nil {
			return effectErr
		}
		view.LastSeq, insertErr = appendEvent(ctx, tx, view.ID, firstTurn, execution.SessionCreated, emptyPayload, ms)
		if insertErr != nil {
			return insertErr
		}
		if attemptErr := insertAttempt(ctx, tx, view.State, firstTurn); attemptErr != nil {
			return attemptErr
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
		return delegation.View{}, err
	}
	return view, nil
}

// CommitTurn returns the final history cursor only after the entire execution batch commits.
func (s *Service) CommitTurn(
	ctx context.Context, update executionuc.TurnUpdate, following ...executionuc.TurnUpdate,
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
func (s *Service) commitUpdate(ctx context.Context, tx *sql.Tx, update executionuc.TurnUpdate) (int64, error) {
	view := update.View
	if update.Event == execution.InputSent || update.Event == execution.LaunchBound {
		if err := sessionFence(ctx, tx, view.ID); err != nil {
			return 0, err
		}
	}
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
		update.Assignment != executionuc.AssignmentKeep,
		update.Assignment == executionuc.AssignmentDelivered,
		update.Assignment == executionuc.AssignmentDeferPending,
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
		view.Version.Revision-1,
		view.Version.AttemptID,
	)
	if updateErr != nil {
		return 0, fmt.Errorf("update session %s: %w", view.ID, updateErr)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, fmt.Errorf(
			"session %s missing or stale at execution revision %d attempt %d",
			view.ID,
			view.Version.Revision-1,
			view.Version.AttemptID,
		)
	}
	if terminal {
		if resultErr := s.appendResult(ctx, tx, update, failure); resultErr != nil {
			return 0, resultErr
		}
	}
	seq, err := appendEvent(ctx, tx, view.ID, update.EventPromptNumber, update.Event, body, ms)
	if err != nil {
		return 0, err
	}
	if attemptErr := advanceAttempt(ctx, tx, view.State, seq); attemptErr != nil {
		return 0, attemptErr
	}
	return seq, consumeTurnDelivery(ctx, tx, update, ms)
}

// sessionUsageBindings holds nullable SQLite parameter values for cumulative session usage columns.
type sessionUsageBindings struct {
	// total, input, output, and cachedInput bind cumulative token counts or NULL when unreported.
	total, input, output, cachedInput mo.Option[int64]
	// costAmount binds the cumulative cost amount or NULL when unreported.
	costAmount mo.Option[float64]
	// costCurrency binds the cumulative cost currency/unit or NULL when unreported.
	costCurrency mo.Option[string]
}

// newSessionUsageBindings unpacks an optional cumulative SessionUsage into SQLite nullable bindings.
func newSessionUsageBindings(usage mo.Option[execution.SessionUsage]) sessionUsageBindings {
	var b sessionUsageBindings
	u, known := usage.Get()
	if !known {
		return b
	}
	b.total = u.TotalTokens
	b.input = u.InputTokens
	b.output = u.OutputTokens
	b.cachedInput = u.CachedInputTokens
	if cost, hasCost := u.Cost.Get(); hasCost {
		b.costAmount = mo.Some(cost.Amount)
		b.costCurrency = mo.Some(cost.Currency)
	}
	return b
}

// UpdateSessionMetrics persists context window and cumulative session usage without advancing turn state or history.
func (s *Service) UpdateSessionMetrics(
	ctx context.Context,
	sessionID string,
	contextUsage mo.Option[execution.ContextUsage],
	sessionUsage mo.Option[execution.SessionUsage],
) error {
	snapshot, known := contextUsage.Get()
	var used mo.Option[int64]
	if known {
		used = snapshot.UsedTokens
	}
	su := newSessionUsageBindings(sessionUsage)
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			updateSessionMetrics,
			used,
			mo.TupleToOption(snapshot.LimitTokens, known),
			su.total,
			su.input,
			su.output,
			su.cachedInput,
			su.costAmount,
			su.costCurrency,
			sessionID,
		)
		if err != nil {
			return fmt.Errorf("update session %s metrics: %w", sessionID, err)
		}
		return nil
	})
}

// consumeTurnDelivery records delivery in the settlement transaction, using the same prompt owner as reads.
func consumeTurnDelivery(ctx context.Context, tx *sql.Tx, update executionuc.TurnUpdate, ms int64) error {
	if !update.ConsumeDelivery {
		return nil
	}
	view := update.View
	attempt := view.Version.AttemptID
	if view.CandidateStop.IsNone() {
		const promptOwner = "SELECT " + viewrow.PromptAttempt + " FROM sessions s WHERE s.id=?"
		if err := tx.QueryRowContext(ctx, promptOwner, view.ID).Scan(&attempt); err != nil {
			return fmt.Errorf("resolve stop result owner: %w", err)
		}
	}
	_, err := markAttemptDelivered(ctx, tx, view.ID, attempt, ms)
	return err
}

// appendResult records the terminal outcome and closes any unaccepted assignment.
func (s *Service) appendResult(
	ctx context.Context,
	tx *sql.Tx,
	update executionuc.TurnUpdate,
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
		view.StoppedBy,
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
	kind execution.EventKind,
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
