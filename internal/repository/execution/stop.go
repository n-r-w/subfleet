package execution

import (
	"context"
	"database/sql"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// InspectBranch pins both ancestry and attempt generations for a preview.
func (s *Service) InspectBranch(ctx context.Context, target branch.Target) (branch.Scope, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return branch.Scope{}, err
	}
	defer func() { _ = tx.Rollback() }()
	scope, _, err := review(ctx, tx, target)
	return scope, err
}

// review loads the task's current tree and stop exclusions to build a stop scope for target.
func review(ctx context.Context, tx *sql.Tx, target branch.Target) (branch.Scope, chat.State, error) {
	r, err := readChat(ctx, tx, target.Task)
	if err != nil {
		return branch.Scope{}, chat.State{}, err
	}
	state := r.State
	var root branch.Node
	root.Generation = r.Generation()
	root.Preparing = state.Status == chat.Starting
	root.Active = state.HasWork() &&
		(!root.Preparing || state.Delivery == execution.Preparing || state.Compaction.IsSome())
	const title = "SELECT coalesce(title,configuration) FROM managed_chats WHERE orchestrator_id=?"
	if readErr := tx.QueryRowContext(ctx, title, state.ID).Scan(&root.Name); readErr != nil {
		return branch.Scope{}, state, readErr
	}
	nodes, err := lineage(ctx, tx, root)
	if err != nil {
		return branch.Scope{}, state, err
	}
	scope, err := branch.Review(target, nodes)
	if err != nil {
		return branch.Scope{}, state, err
	}
	const ops = `SELECT x.operation,op.disposition FROM stop_exclusions x
 JOIN managed_operations op ON op.id=x.operation WHERE x.id=? ORDER BY x.operation`
	rows, err := tx.QueryContext(ctx, ops, target.ID())
	if err != nil {
		return scope, state, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, disposition string
		if readErr := rows.Scan(&id, &disposition); readErr != nil {
			return scope, state, readErr
		}
		scope.Operations = append(scope.Operations, id)
		scope.Stopping = scope.Stopping || disposition == branch.Stopping
	}
	return scope, state, rows.Err()
}

// stopNode distinguishes active work from handles retained without a running turn.
type stopNode struct {
	// Node identifies the exact generation reviewed for stop admission.
	branch.Node
	// work reports a pending or running session or reservation.
	work bool
	// runtime reports a saved runtime that must be released before archive.
	runtime bool
}

// lineage projects the membership used by the regular Stop flow.
func lineage(ctx context.Context, tx *sql.Tx, root branch.Node) ([]branch.Node, error) {
	facts, err := lineageFacts(ctx, tx, root)
	if err != nil {
		return nil, err
	}
	nodes := make([]branch.Node, 0, len(facts))
	for i := range facts {
		nodes = append(nodes, facts[i].Node)
	}
	return nodes, nil
}

// lineageFacts walks sessions and launch reservations rooted at root in breadth-first order.
func lineageFacts(ctx context.Context, tx *sql.Tx, root branch.Node) ([]stopNode, error) {
	const query = `WITH RECURSIVE tree(id,parent,depth) AS (
 SELECT ?, '',0
 UNION ALL SELECT s.id,t.id,t.depth+1 FROM tree t JOIN orchestrators o
 ON coalesce(o.parent_session_id,o.id)=t.id JOIN sessions s ON s.orchestrator_id=o.id
 )
 SELECT t.id,t.parent,s.orchestrator_id,s.local_session_id,s.description,s.attempt_id,s.status,
 a.phase,(s.runtime_json IS NOT NULL AND s.status=?) OR EXISTS(
 SELECT 1 FROM stop_members m WHERE m.id=s.id AND m.attempt=s.attempt_id AND m.retained=1),
 0,t.depth,s.runtime_json IS NOT NULL
 FROM tree t JOIN sessions s ON s.id=t.id JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 UNION ALL SELECT l.id,t.id,l.owner,'',l.name,0,?,'',0,1,t.depth+1,0 FROM tree t
 JOIN orchestrators o ON coalesce(o.parent_session_id,o.id)=t.id
 JOIN launch_reservations l ON l.owner=o.id
 ORDER BY 11,1`
	rows, err := tx.QueryContext(ctx, query, root.ID, execution.Error, execution.Starting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	nodes := []stopNode{{Node: root, work: root.Active, runtime: false}}
	for rows.Next() {
		var n stopNode
		var status execution.Status
		var phase execution.Attempt
		var depth int
		var retained bool
		if readErr := rows.Scan(
			&n.ID,
			&n.Parent,
			&n.Owner,
			&n.Local,
			&n.Name,
			&n.Attempt,
			&status,
			&phase,
			&retained,
			&n.Preparing,
			&depth,
			&n.runtime,
		); readErr != nil {
			return nil, readErr
		}
		n.work = phase.HasActiveWork(status)
		n.Active = n.work || retained
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// Fence claims the operation in the same writer decision as exclusions and the queue hold.
func (s *Service) Fence(ctx context.Context, i chat.Intent, reviewed branch.Scope) (chat.Receipt, branch.Scope, error) {
	var current branch.Scope
	result, err := s.change(ctx, mo.Some(i), func(tx *sql.Tx, r *chat.Receipt) (chat.State, error) {
		scope, state, e := review(ctx, tx, reviewed.Target)
		current = scope
		if e != nil {
			return state, e
		}
		if guardErr := taskroot.CheckGuard(ctx, tx, reviewed.Target.Task); guardErr != nil {
			return state, guardErr
		}
		if !reviewed.Covers(scope) || len(scope.Members) == 0 {
			return state, branch.ErrChanged
		}
		var admitted chat.State
		current, admitted, e = fenceScope(ctx, tx, i.ID, scope, state, scope.Target.Session == "", r)
		return admitted, e
	})
	return result.Receipt, current, err
}

// fenceScope writes the common stop admission records and holds the managed queue if requested.
func fenceScope(
	ctx context.Context,
	tx *sql.Tx,
	operation string,
	scope branch.Scope,
	state chat.State,
	holdQueue bool,
	r *chat.Receipt,
) (branch.Scope, chat.State, error) {
	if holdQueue {
		prev := state
		state.Hold(nil)
		state.Controls.SteeringRevision++
		if writeErr := storeControls(ctx, tx, uc.ManagedChange{}, prev, state); writeErr != nil {
			return branch.Scope{}, chat.State{}, writeErr
		}
	}
	for _, id := range scope.Excluded {
		const exclude = "INSERT INTO stop_exclusions(operation,id) VALUES(?,?)"
		if _, e := tx.ExecContext(ctx, exclude, operation, id); e != nil {
			return branch.Scope{}, chat.State{}, e
		}
	}
	current := scope
	current.Members = nil
	for _, n := range scope.Members {
		var stopping bool
		const exists = "SELECT EXISTS(SELECT 1 FROM stop_members WHERE id=? AND disposition=?)"
		if readErr := tx.QueryRowContext(ctx, exists, n.ID, branch.Stopping).Scan(&stopping); readErr != nil {
			return branch.Scope{}, chat.State{}, readErr
		}
		const insert = `INSERT INTO stop_members(operation,id,name,epoch,attempt,action_id,
 owner,local_id,preparing,disposition)
 VALUES(?,?,?,?,?,?,?,?,?,?)`
		if _, e := tx.ExecContext(
			ctx,
			insert,
			operation,
			n.ID,
			n.Name,
			n.Epoch,
			n.Attempt,
			n.Action,
			n.Owner,
			n.Local,
			n.Preparing,
			branch.Stopping,
		); e != nil {
			return branch.Scope{}, chat.State{}, e
		}
		if !stopping {
			current.Members = append(current.Members, n)
		}
		var member branch.Result
		member.ID, member.Name, member.Attempt, member.Disposition = n.ID, n.Name, n.Attempt, branch.Stopping
		r.Members = append(r.Members, member)
	}
	return current, state, nil
}

// FinishMember publishes a single drain to every overlapping operation. Only
// fully reconciled branches release their exclusions, never a shared ancestor's.
func (s *Service) FinishMember(ctx context.Context, n branch.Node, result branch.Result) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		const finish = `UPDATE stop_members SET disposition=?,stopped_by=?,diagnostic=?,retained=?
 WHERE id=? AND attempt=? AND epoch=? AND disposition=?`
		if _, err := tx.ExecContext(
			ctx,
			finish,
			result.Disposition,
			result.StoppedBy,
			result.Diagnostic,
			result.Retained,
			n.ID,
			n.Attempt,
			n.Epoch,
			branch.Stopping,
		); err != nil {
			return err
		}
		// A successful cleanup clears retention across retries without rewriting
		// the failed operation's disposition or original diagnostic.
		if !result.Retained {
			const cleared = `UPDATE stop_members SET retained=0 WHERE id=? AND attempt=? AND epoch=? AND retained=1`
			if _, err := tx.ExecContext(ctx, cleared, n.ID, n.Attempt, n.Epoch); err != nil {
				return err
			}
		}
		const settle = `UPDATE managed_operations SET disposition=CASE WHEN EXISTS(
 SELECT 1 FROM stop_members WHERE operation=managed_operations.id AND disposition=?) THEN ? ELSE ? END
 WHERE kind=? AND disposition=? AND NOT EXISTS(SELECT 1 FROM stop_members
 WHERE operation=managed_operations.id AND disposition=?)`
		if _, err := tx.ExecContext(
			ctx,
			settle,
			branch.Failed,
			chat.Failed,
			chat.Done,
			branch.Stop,
			branch.Stopping,
			branch.Stopping,
		); err != nil {
			return err
		}
		return releaseExclusions(ctx, tx)
	})
}

// releaseExclusions removes stop fences for operations with no remaining stopping or retained members.
func releaseExclusions(ctx context.Context, tx *sql.Tx) error {
	const release = `DELETE FROM stop_exclusions WHERE NOT EXISTS(
 SELECT 1 FROM stop_members WHERE operation=stop_exclusions.operation AND (disposition=? OR retained=1))`
	_, err := tx.ExecContext(ctx, release, branch.Stopping)
	return err
}

// Outstanding runs once during startup; no old eligibility probe can still execute.
func (s *Service) Outstanding(ctx context.Context) ([]branch.Node, error) {
	var nodes []branch.Node
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM launch_reservations"); err != nil {
			return err
		}
		// Restore runs first. Only a settled attempt whose resource is now
		// absent has verified cleanup; never schedule another failed interrupt.
		const cleared = `UPDATE stop_members AS m SET retained=0 WHERE retained=1 AND (EXISTS(
 SELECT 1 FROM sessions s JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 WHERE s.id=m.id AND s.attempt_id=m.attempt AND s.runtime_json IS NULL
 AND s.outcome IS NOT NULL AND a.phase NOT IN (?,?,?))
 OR EXISTS(SELECT 1 FROM managed_conversations c JOIN orchestrators o ON o.id=c.owner
 WHERE c.owner=m.id AND c.attempt_id=m.attempt AND o.managed_epoch=m.epoch AND c.status IN (?,?)))`
		if _, err := tx.ExecContext(ctx, cleared, execution.Preparing, execution.Dispatching, execution.Queued,
			chat.Failed, chat.Released); err != nil {
			return err
		}
		if err := releaseExclusions(ctx, tx); err != nil {
			return err
		}
		const read = `SELECT DISTINCT id,epoch,attempt,action_id,owner,local_id,preparing
 FROM stop_members WHERE disposition=?`
		rows, err := tx.QueryContext(ctx, read, branch.Stopping)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n branch.Node
			if readErr := rows.Scan(
				&n.ID,
				&n.Epoch,
				&n.Attempt,
				&n.Action,
				&n.Owner,
				&n.Local,
				&n.Preparing,
			); readErr != nil {
				return readErr
			}
			nodes = append(nodes, n)
		}
		return rows.Err()
	})
	return nodes, err
}

// excluded reports whether an entity ID is currently fenced by an active stop exclusion.
const excluded = `SELECT EXISTS(SELECT 1 FROM stop_exclusions WHERE id=?)`

// checkFence returns branch.ErrFenced when the queried stop-exclusion existence flag is true.
func checkFence(row *sql.Row) error {
	var fenced bool
	if err := row.Scan(&fenced); err != nil {
		return err
	}
	if fenced {
		return branch.ErrFenced
	}
	return nil
}

// Fenced checks a pending effect against committed exclusions.
func (s *Service) Fenced(ctx context.Context, id string) error {
	return checkFence(s.db.Reader.QueryRowContext(ctx, excluded, id))
}

// ownerFence checks whether the orchestrator's root task or parent session is fenced by a stop exclusion.
func ownerFence(ctx context.Context, tx *sql.Tx, owner string) error {
	if err := taskroot.CheckOwnerGuard(ctx, tx, owner); err != nil {
		return err
	}
	const query = `SELECT EXISTS(SELECT 1 FROM stop_exclusions x JOIN orchestrators o
 ON x.id=coalesce(o.parent_session_id,o.id) WHERE o.id=?)`
	return checkFence(tx.QueryRowContext(ctx, query, owner))
}

// sessionFence checks delegated admission against both branch and root lifecycle exclusions.
func sessionFence(ctx context.Context, tx *sql.Tx, id string) error {
	if err := checkFence(tx.QueryRowContext(ctx, excluded, id)); err != nil {
		return err
	}
	const query = `SELECT orchestrator_id FROM sessions WHERE id=?`
	var owner string
	if err := tx.QueryRowContext(ctx, query, id).Scan(&owner); err != nil {
		return err
	}
	return taskroot.CheckOwnerGuard(ctx, tx, owner)
}

// ReserveLaunch registers a cancellable eligibility probe before external work.
func (s *Service) ReserveLaunch(ctx context.Context, id, owner, name, physicalCWD string) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := ownerFence(ctx, tx, owner); err != nil {
			return err
		}
		if err := checkOwnerCheckout(ctx, tx, owner, physicalCWD); err != nil {
			return err
		}
		const reserve = "INSERT INTO launch_reservations(id,owner,name,physical_cwd) VALUES(?,?,?,?)"
		_, err := tx.ExecContext(ctx, reserve, id, owner, name, physicalCWD)
		return err
	})
}

// ForgetLaunch removes an abandoned reservation.
func (s *Service) ForgetLaunch(ctx context.Context, id string) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM launch_reservations WHERE id=?", id)
		return err
	})
}
