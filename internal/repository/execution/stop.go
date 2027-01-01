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

// ReadBranchSnapshot pins ancestry, attempts and target exclusions in one read.
func (s *Service) ReadBranchSnapshot(ctx context.Context, target branch.Target) (uc.BranchSnapshot, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return uc.BranchSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return readBranchSnapshot(ctx, tx, target)
}

// readBranchSnapshot loads facts without choosing interruptible members.
func readBranchSnapshot(ctx context.Context, tx *sql.Tx, target branch.Target) (uc.BranchSnapshot, error) {
	var snapshot uc.BranchSnapshot
	r, err := readChat(ctx, tx, target.Task)
	if err != nil {
		return snapshot, err
	}
	snapshot.State, snapshot.Generation = r.State, r.Generation()
	const title = "SELECT coalesce(title,configuration) FROM managed_chats WHERE orchestrator_id=?"
	if readErr := tx.QueryRowContext(ctx, title, target.Task).Scan(&snapshot.Name); readErr != nil {
		return snapshot, readErr
	}
	snapshot.Lineage, err = lineageFacts(ctx, tx, target.Task)
	if err != nil {
		return snapshot, err
	}
	const ops = `SELECT x.operation,op.disposition FROM stop_exclusions x
 JOIN managed_operations op ON op.id=x.operation WHERE x.id=? ORDER BY x.operation`
	rows, err := tx.QueryContext(ctx, ops, target.ID())
	if err != nil {
		return snapshot, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var op branch.OperationStatus
		if readErr := rows.Scan(&op.ID, &op.Disposition); readErr != nil {
			return snapshot, readErr
		}
		snapshot.Operations = append(snapshot.Operations, op)
	}
	return snapshot, rows.Err()
}

// lineageFacts loads sessions and reservations below the root in breadth-first order.
func lineageFacts(ctx context.Context, tx *sql.Tx, root string) ([]branch.LineageFact, error) {
	const query = `WITH RECURSIVE tree(id,parent,depth) AS (
 SELECT ?, '',0
 UNION ALL SELECT s.id,t.id,t.depth+1 FROM tree t JOIN orchestrators o
 ON coalesce(o.parent_session_id,o.id)=t.id JOIN sessions s ON s.orchestrator_id=o.id
 )
 SELECT t.id,t.parent,s.orchestrator_id,s.local_session_id,s.description,s.attempt_id,s.status,
 a.phase,EXISTS(
 SELECT 1 FROM stop_members m WHERE m.id=s.id AND m.attempt=s.attempt_id AND m.retained=1),
 0,t.depth,s.runtime_json IS NOT NULL
 FROM tree t JOIN sessions s ON s.id=t.id JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 UNION ALL SELECT l.id,t.id,l.owner,'',l.name,0,?,'',0,1,t.depth+1,0 FROM tree t
 JOIN orchestrators o ON coalesce(o.parent_session_id,o.id)=t.id
 JOIN launch_reservations l ON l.owner=o.id
 ORDER BY 11,1`
	rows, err := tx.QueryContext(ctx, query, root, execution.Starting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var facts []branch.LineageFact
	for rows.Next() {
		var fact branch.LineageFact
		n := &fact.Node
		var depth int
		if readErr := rows.Scan(&n.ID, &n.Parent, &n.Owner, &n.Local, &n.Name, &n.Attempt, &fact.Status, &fact.Phase,
			&fact.HasRetainedStop, &n.Preparing, &depth, &fact.HasRuntime); readErr != nil {
			return nil, readErr
		}
		facts = append(facts, fact)
	}
	return facts, rows.Err()
}

// TransactStop claims an intent and persists only a freshly validated plan.
func (s *Service) TransactStop(
	ctx context.Context,
	i chat.Intent,
	target branch.Target,
	decide uc.StopFenceDecision,
) (chat.Receipt, branch.Scope, error) {
	var current branch.Scope
	result, err := s.change(ctx, mo.Some(i), func(tx *sql.Tx, r *chat.Receipt) (chat.State, error) {
		snapshot, e := readBranchSnapshot(ctx, tx, target)
		if e != nil {
			return snapshot.State, e
		}
		snapshot.GuardErr = taskroot.CheckGuard(ctx, tx, target.Task)
		snapshot.AlreadyStopping, e = stoppingIDs(ctx, tx)
		if e != nil {
			return snapshot.State, e
		}
		var plan branch.FencePlan
		var state chat.State
		current, plan, state, e = decide(snapshot)
		if e != nil {
			return state, e
		}
		if writeErr := writeStopAdmission(ctx, tx, i.ID, plan, snapshot.State, state, r); writeErr != nil {
			return state, writeErr
		}
		current.Members = plan.Dispatch
		return state, nil
	})
	return result.Receipt, current, err
}

// stoppingIDs identifies drains shared by overlapping admissions.
func stoppingIDs(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT id FROM stop_members WHERE disposition=?", branch.Stopping)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make(map[string]bool)
	for rows.Next() {
		var id string
		if readErr := rows.Scan(&id); readErr != nil {
			return nil, readErr
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// writeStopAdmission persists the queue hold, exclusions and complete receipt membership together.
func writeStopAdmission(
	ctx context.Context,
	tx *sql.Tx,
	operation string,
	plan branch.FencePlan,
	prev, state chat.State,
	r *chat.Receipt,
) error {
	if plan.HoldRootQueue {
		if err := storeControls(ctx, tx, uc.ManagedChange{}, prev, state); err != nil {
			return err
		}
	}
	for _, id := range plan.Excluded {
		const exclude = "INSERT INTO stop_exclusions(operation,id) VALUES(?,?)"
		if _, err := tx.ExecContext(ctx, exclude, operation, id); err != nil {
			return err
		}
	}
	for _, n := range plan.Persisted {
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
			return e
		}

		var member branch.Result
		member.ID, member.Name, member.Attempt, member.Disposition = n.ID, n.Name, n.Attempt, branch.Stopping
		r.Members = append(r.Members, member)
	}

	return nil
}

// FinishStopMember publishes a single drain to every overlapping operation. Only
// fully reconciled branches release their exclusions, never a shared ancestor's.
func (s *Service) FinishStopMember(
	ctx context.Context,
	n branch.Node,
	result branch.Result,
	decide uc.StopSettlementDecision,
) error {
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
			if clearErr := clearRetention(ctx, tx, n.Generation); clearErr != nil {
				return clearErr
			}
		}
		const affected = `SELECT operation FROM stop_members WHERE id=? AND attempt=? AND epoch=?`
		groups, err := operationMembers(ctx, tx, affected, n.ID, n.Attempt, n.Epoch)
		if err != nil {
			return err
		}
		for id, members := range groups {
			disposition, settled, release := decide(members)
			if settled {
				const update = "UPDATE managed_operations SET disposition=? WHERE id=? AND disposition=?"
				if _, updateErr := tx.ExecContext(ctx, update, disposition, id, branch.Stopping); updateErr != nil {
					return updateErr
				}
			}
			if release {
				if releaseErr := releaseExclusions(ctx, tx, id); releaseErr != nil {
					return releaseErr
				}
			}
		}
		return nil
	})
}

// operationMembers groups complete operation membership before any writes.
func operationMembers(
	ctx context.Context,
	tx *sql.Tx,
	operations string,
	args ...any,
) (map[string][]branch.MemberStatus, error) {
	const query = "SELECT operation,disposition,retained FROM stop_members WHERE operation IN ("
	rows, err := tx.QueryContext(ctx, query+operations+")", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := make(map[string][]branch.MemberStatus)
	for rows.Next() {
		var id string
		var m branch.MemberStatus
		if readErr := rows.Scan(&id, &m.Disposition, &m.Retained); readErr != nil {
			return nil, readErr
		}
		groups[id] = append(groups[id], m)
	}
	return groups, rows.Err()
}

// releaseExclusions drops only the specified operation's fence.
func releaseExclusions(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM stop_exclusions WHERE operation=?", id)
	return err
}

// clearRestoredMembers matches only current generations after runtime restore.
func clearRestoredMembers(ctx context.Context, tx *sql.Tx, decide uc.StopRecoveryDecision) error {
	const query = `SELECT DISTINCT m.id,m.attempt,m.epoch,coalesce(a.phase,''),s.runtime_json IS NOT NULL,
 a.session_id IS NOT NULL AND s.outcome IS NOT NULL,coalesce(c.status,'')
 FROM stop_members m
 LEFT JOIN sessions s ON s.id=m.id AND s.attempt_id=m.attempt
 LEFT JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 LEFT JOIN orchestrators o ON o.id=m.id AND o.managed_epoch=m.epoch
 LEFT JOIN managed_conversations c ON c.owner=o.id AND c.attempt_id=m.attempt
 WHERE m.retained=1`
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var cleared []branch.Generation
	for rows.Next() {
		var g branch.Generation
		var phase execution.Attempt
		var runtime, outcome bool
		var status string
		if readErr := rows.Scan(&g.ID, &g.Attempt, &g.Epoch, &phase, &runtime, &outcome, &status); readErr != nil {
			return readErr
		}
		if decide.Clear(phase, runtime, outcome, status) {
			cleared = append(cleared, g)
		}
	}
	if readErr := rows.Err(); readErr != nil {
		return readErr
	}
	for _, g := range cleared {
		if clearErr := clearRetention(ctx, tx, g); clearErr != nil {
			return clearErr
		}
	}
	return nil
}

// clearRetention preserves failed receipts while clearing cleanup debt across retries.
func clearRetention(ctx context.Context, tx *sql.Tx, g branch.Generation) error {
	const update = "UPDATE stop_members SET retained=0 WHERE id=? AND attempt=? AND epoch=? AND retained=1"
	_, err := tx.ExecContext(ctx, update, g.ID, g.Attempt, g.Epoch)
	return err
}

// ReconcileOutstandingStops removes abandoned reservations and verified retention before resuming drains.
func (s *Service) ReconcileOutstandingStops(
	ctx context.Context,
	decide uc.StopRecoveryDecision,
) ([]branch.Node, error) {
	var nodes []branch.Node
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM launch_reservations"); err != nil {
			return err
		}
		if err := clearRestoredMembers(ctx, tx, decide); err != nil {
			return err
		}
		groups, err := operationMembers(ctx, tx, "SELECT operation FROM stop_exclusions")
		if err != nil {
			return err
		}
		for id, members := range groups {
			if decide.Release(members) {
				if releaseErr := releaseExclusions(ctx, tx, id); releaseErr != nil {
					return releaseErr
				}
			}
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
