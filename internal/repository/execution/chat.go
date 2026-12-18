package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// ReserveChat creates the owner, launch intent, operation and initial workflow as one unit.
func (s *Service) ReserveChat(
	ctx context.Context,
	i chat.Intent,
	r uc.Reservation,
	verifier string,
) (chat.Receipt, bool, error) {
	settings, encodeErr := json.Marshal(r.Settings)
	if encodeErr != nil {
		return chat.Receipt{}, false, encodeErr
	}
	return s.change(ctx, mo.Some(i), func(tx *sql.Tx) (chat.State, error) {
		origin := r.Origin
		id, err := registration.CreateManaged(ctx, tx, origin.CWD, origin.PhysicalCWD, origin.GitCommonDir, time.Now())
		if err != nil {
			return chat.State{}, err
		}
		const create = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES(?,?)`
		if _, err = tx.ExecContext(ctx, create, id, r.Configuration); err != nil {
			return chat.State{}, err
		}
		const reserve = `INSERT INTO managed_conversations(owner,settings,git_error,revision,attempt_id,status)
 VALUES(?,?,nullif(?,''),1,0,?)`
		if _, err = tx.ExecContext(ctx, reserve, id, string(settings), r.GitError, chat.Starting); err != nil {
			return chat.State{}, err
		}
		if run, ok := r.Run.Get(); ok {
			origin.CWD = origin.PhysicalCWD
			if writeErr := s.assignments.CreateStandalone(ctx, tx, id, origin, run); writeErr != nil {
				return chat.State{}, writeErr
			}
		}
		binding, err := registration.BindManaged(ctx, tx, id, verifier)
		return chat.State{
			ID:    id,
			Epoch: binding.Epoch,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 0,
			},
			Status:     chat.Starting,
			Delivery:   "",
			Outcome:    mo.None[execution.Outcome](),
			Diagnostic: "",
			Blocked:    false,
		}, err
	})
}

// ChangeChat makes evidence and admission decisions on the writer. Independent
// workflow and action appends never invalidate the execution revision.
func (s *Service) ChangeChat(
	ctx context.Context,
	id string,
	i mo.Option[chat.Intent],
	decide uc.ChatDecision,
) (chat.Receipt, bool, error) {
	return s.change(ctx, i, func(tx *sql.Tx) (chat.State, error) {
		r, err := readChat(ctx, tx, id)
		if err != nil {
			return chat.State{}, err
		}
		c, err := decide(r)
		if err != nil {
			return chat.State{}, err
		}
		if c.Record.State.ID == "" {
			return r.State, nil
		}
		return storeChat(ctx, tx, r, c)
	})
}

func readChat(ctx context.Context, tx *sql.Tx, id string) (uc.ManagedRecord, error) {
	const query = `SELECT o.physical_cwd,o.managed_epoch,c.settings,coalesce(c.prepared,''),coalesce(c.native_id,''),
 c.revision,c.attempt_id,c.status,coalesce(c.diagnostic,''),c.blocked,coalesce(a.prompt,''),
 coalesce(a.delivery,''),a.outcome,
 EXISTS(SELECT 1 FROM managed_calls t WHERE t.owner=c.owner AND t.attempt_id=c.attempt_id AND effect=1)
 FROM managed_conversations c JOIN orchestrators o ON o.id=c.owner
 LEFT JOIN managed_attempts a ON a.owner=c.owner AND a.id=c.attempt_id WHERE c.owner=?`
	var r uc.ManagedRecord
	var settings, prepared []byte
	v := &r.State
	v.ID = id
	err := tx.QueryRowContext(ctx, query, id).
		Scan(&r.CWD, &v.Epoch, &settings, &prepared, &r.NativeID, &v.Version.Revision, &v.Version.AttemptID,
			&v.Status, &v.Diagnostic, &v.Blocked, &r.Prompt, &v.Delivery, &v.Outcome, &r.Evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return r, chat.ErrUnknown
	}
	if err != nil {
		return r, err
	}
	if writeErr := json.Unmarshal(settings, &r.Settings); writeErr != nil {
		return r, writeErr
	}
	if len(prepared) > 0 {
		err = json.Unmarshal(prepared, &r.Prepared)
	}
	return r, err
}

func storeChat(ctx context.Context, tx *sql.Tx, prev uc.ManagedRecord, c uc.ManagedChange) (chat.State, error) {
	r := c.Record
	v := r.State
	id := v.ID
	if c.Bind != "" {
		binding, err := registration.BindManaged(ctx, tx, id, c.Bind)
		if err != nil {
			return v, err
		}
		v.Epoch = binding.Epoch
	}
	if c.Revoke {
		if err := registration.RevokeManaged(ctx, tx, delegation.ManagedBinding{
			Owner: id,
			Epoch: v.Epoch,
		}); err != nil {
			return v, err
		}
	}
	if c.Title != "" {
		const rename = `UPDATE managed_chats SET title=? WHERE orchestrator_id=?`
		// A title edit is independent of the current attempt and its live fault.
		_, err := tx.ExecContext(ctx, rename, c.Title, id)
		return v, err
	}
	if err := persistAttempt(ctx, tx, prev.State, r); err != nil {
		return v, err
	}
	return updateConversation(ctx, tx, prev.State, c, v)
}

// persistAttempt sets the initial title only when native delivery first becomes
// certain. A preceding explicit rename is already authoritative.
func persistAttempt(ctx context.Context, tx *sql.Tx, prev chat.State, r uc.ManagedRecord) error {
	v := r.State
	id := v.ID
	if v.Delivery == execution.Acknowledged && prev.Delivery != execution.Acknowledged {
		const initialTitle = `UPDATE managed_chats SET title=? WHERE orchestrator_id=? AND title IS NULL`
		if _, err := tx.ExecContext(ctx, initialTitle, chat.Title(r.Prompt), id); err != nil {
			return err
		}
	}
	if v.Version.AttemptID > prev.Version.AttemptID {
		const create = `INSERT INTO managed_attempts(owner,id,prompt,delivery) VALUES(?,?,?,?)`
		if _, err := tx.ExecContext(ctx, create, id, v.Version.AttemptID, r.Prompt, v.Delivery); err != nil {
			return err
		}
	} else if v.Delivery != prev.Delivery || v.Outcome != prev.Outcome {
		const update = `UPDATE managed_attempts SET delivery=?,outcome=? WHERE owner=? AND id=?`
		if _, err := tx.ExecContext(ctx, update, v.Delivery, v.Outcome, id, v.Version.AttemptID); err != nil {
			return err
		}
	}
	return nil
}

func updateConversation(
	ctx context.Context,
	tx *sql.Tx,
	prev chat.State,
	c uc.ManagedChange,
	v chat.State,
) (chat.State, error) {
	id := v.ID
	r := c.Record
	var prepared string
	if c.Event == execution.LaunchBound {
		b, err := json.Marshal(r.Prepared)
		if err != nil {
			return v, err
		}
		prepared = string(b)
	}
	const update = `UPDATE managed_conversations SET revision=revision+1,attempt_id=?,status=?,diagnostic=nullif(?,''),
 blocked=?,native_id=nullif(?,''),prepared=coalesce(nullif(?,''),prepared)
 WHERE owner=? AND revision=? AND attempt_id=?`
	res, err := tx.ExecContext(
		ctx,
		update,
		v.Version.AttemptID,
		v.Status,
		v.Diagnostic,
		v.Blocked,
		r.NativeID,
		prepared,
		id,
		prev.Version.Revision,
		prev.Version.AttemptID,
	)
	if err != nil {
		return v, err
	}
	if n, countErr := res.RowsAffected(); countErr != nil || n != 1 {
		return v, fmt.Errorf("stale chat %s: %w", id, errors.Join(uc.ErrStaleHandle, countErr))
	}
	if c.Event != "" {
		var outcome execution.Outcome
		if c.FinishInput != "" {
			outcome = v.Outcome.OrEmpty()
		} else if c.FinishOpen == chat.Failed {
			outcome = execution.Failed
		}
		if writeErr := activity.Managed(ctx, tx, id, c.Event, c.Item, outcome); writeErr != nil {
			return v, writeErr
		}
	}
	if writeErr := finishReceipts(ctx, tx, c); writeErr != nil {
		return v, writeErr
	}
	v.Version.Revision++
	return v, nil
}

// ActiveChats selects only handles and attempts requiring reconciliation.
func (s *Service) ActiveChats(ctx context.Context) (_ []string, err error) {
	const query = `SELECT owner FROM managed_conversations WHERE status IN (?,?,?)`
	rows, err := s.db.Reader.QueryContext(ctx, query, chat.Starting, chat.Working, chat.Ready)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var ids []string
	for rows.Next() {
		var id string
		if writeErr := rows.Scan(&id); writeErr != nil {
			return nil, writeErr
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
