package execution

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	domain "github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

const (
	// Member kinds distinguish root records from sessions and in-flight reservations.
	checkoutRoot = iota
	checkoutSession
	checkoutReservation
)

// checkoutMember contains writer-side evidence for one matching record.
type checkoutMember struct {
	// kind identifies the originating table.
	kind int
	// id identifies the matching record.
	id string
	// owner and local identify a delegated session for checkout-local release.
	owner, local string
	// taskID identifies the containing navigation root.
	taskID string
	// managed indicates a managed chat's durable conversation is present.
	managed bool
	// archived excludes managed handles already drained by archive.
	archived bool
	// status records the current session status.
	status execution.Status
	// phase records the session's current attempt phase.
	phase execution.Attempt
	// retained indicates persisted runtime or unreleased stop retention.
	retained bool
	// guarded indicates conflicting root lifecycle or stop activity.
	guarded bool
}

// InspectCheckoutWork inspects execution targeting the guarded checkout.
func (*Service) InspectCheckoutWork(ctx context.Context, tx *sql.Tx, path, id string) (workspace.CheckoutWork, error) {
	members, err := readCheckoutMembers(ctx, tx, path, id)
	if err != nil {
		return workspace.CheckoutWork{}, err
	}
	return inspectCheckoutMembers(ctx, tx, members)
}

// inspectCheckoutMembers classifies matching records by the existing execution activity rules.
func inspectCheckoutMembers(ctx context.Context, tx *sql.Tx, members []checkoutMember) (workspace.CheckoutWork, error) {
	var work workspace.CheckoutWork
	tasks := make(map[string]struct{})
	for _, member := range members {
		if member.guarded {
			return workspace.CheckoutWork{}, domain.ErrWorktreeBusy
		}
		if _, present := tasks[member.taskID]; !present && member.taskID != "" {
			tasks[member.taskID] = struct{}{}
			work.AffectedTaskIDs = append(work.AffectedTaskIDs, member.taskID)
		}
		switch member.kind {
		case checkoutRoot:
			if err := inspectCheckoutRoot(ctx, tx, member, &work); err != nil {
				return workspace.CheckoutWork{}, err
			}
		case checkoutSession:
			if member.status == execution.Starting || member.status == execution.Running || member.phase.Pending() {
				work.ActiveSubagents++
			} else if member.retained {
				work.IdleSessionIDs = append(work.IdleSessionIDs, member.id)
			}
		case checkoutReservation:
			work.ActiveSubagents++
		}
	}
	slices.Sort(work.AffectedTaskIDs)
	return work, nil
}

// readCheckoutMembers matches independent physical paths without SQL wildcard interpretation.
func readCheckoutMembers(ctx context.Context, tx *sql.Tx, path, id string) ([]checkoutMember, error) {
	const query = `WITH matched(kind,id,owner,local,managed,archived,status,phase,retained) AS (
 SELECT ?6,o.id,o.id,'',c.owner IS NOT NULL,o.archived_at_ms IS NOT NULL,'','',0
 FROM orchestrators o LEFT JOIN managed_conversations c ON c.owner=o.id
 WHERE o.worktree_id=?1 OR o.physical_cwd=?2 OR instr(o.physical_cwd,?3)=1
 UNION ALL
 SELECT ?7,s.id,s.orchestrator_id,s.local_session_id,0,0,s.status,coalesce(a.phase,''),
  s.status=?9 OR s.runtime_json IS NOT NULL OR EXISTS(SELECT 1 FROM stop_members m
    WHERE m.id=s.id AND m.attempt=s.attempt_id AND m.retained=1)
 FROM sessions s LEFT JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id
 WHERE s.physical_cwd=?2 OR instr(s.physical_cwd,?3)=1
 UNION ALL
 SELECT ?8,l.id,l.owner,'',0,0,'','',0 FROM launch_reservations l
 WHERE l.physical_cwd=?2 OR instr(l.physical_cwd,?3)=1
 )
 SELECT m.kind,m.id,m.owner,m.local,coalesce(t.task_id,''),m.managed,m.archived,m.status,m.phase,m.retained,
  EXISTS(SELECT 1 FROM task_lifecycle_guards g WHERE g.id=t.task_id)
   OR EXISTS(SELECT 1 FROM managed_operations op WHERE op.owner=t.task_id AND op.kind=?4 AND op.disposition=?5)
 FROM matched m LEFT JOIN task_owners t ON t.owner_id=m.owner ORDER BY m.kind,m.id`
	sep := string(filepath.Separator)
	prefix := strings.TrimRight(path, sep) + sep
	rows, err := tx.QueryContext(ctx, query, id, path, prefix, branch.Stop, branch.Stopping,
		checkoutRoot, checkoutSession, checkoutReservation, execution.Idle)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var members []checkoutMember
	for rows.Next() {
		var m checkoutMember
		if scanErr := rows.Scan(&m.kind, &m.id, &m.owner, &m.local, &m.taskID, &m.managed, &m.archived, &m.status,
			&m.phase, &m.retained, &m.guarded); scanErr != nil {
			return nil, scanErr
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

// inspectCheckoutRoot uses the managed conversation's authoritative active-work predicate.
func inspectCheckoutRoot(ctx context.Context, tx *sql.Tx, member checkoutMember, work *workspace.CheckoutWork) error {
	if !member.managed {
		return nil
	}
	record, err := readChatRecord(ctx, tx, member.id, true)
	if err != nil {
		return err
	}
	if record.State.HasWork() {
		work.RunningChats++
	} else if !member.archived {
		switch record.State.Status {
		case chat.Ready:
			work.IdleTaskIDs = append(work.IdleTaskIDs, member.id)
		case chat.Failed:
			work.FailedTaskIDs = append(work.FailedTaskIDs, member.id)
		}
	}
	return nil
}

// CheckoutTaskIDs returns roots affected by registry changes without imposing stop admission rules.
func (*Service) CheckoutTaskIDs(ctx context.Context, tx *sql.Tx, path, id string) ([]string, error) {
	members, err := readCheckoutMembers(ctx, tx, path, id)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, member := range members {
		if member.taskID != "" {
			ids = append(ids, member.taskID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// ManagedChatRunning reports the authoritative managed activity used by workspace counts.
func (*Service) ManagedChatRunning(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	record, err := readChatRecord(ctx, tx, id, true)
	return record.State.HasWork(), err
}

// AdmitCheckoutDrain selects only idle members within a checkout that has no active work.
func (*Service) AdmitCheckoutDrain(ctx context.Context, tx *sql.Tx, path, id string) (wsuc.CheckoutDrain, error) {
	members, err := readCheckoutMembers(ctx, tx, path, id)
	if err != nil {
		return wsuc.CheckoutDrain{}, err
	}
	work, err := inspectCheckoutMembers(ctx, tx, members)
	if err != nil {
		return wsuc.CheckoutDrain{}, err
	}
	if idleErr := work.CheckIdle(); idleErr != nil {
		return wsuc.CheckoutDrain{}, idleErr
	}
	drain := wsuc.CheckoutDrain{
		TaskIDs:  append(work.IdleTaskIDs, work.FailedTaskIDs...),
		Sessions: nil,
	}
	for _, member := range members {
		if member.kind == checkoutSession && member.retained {
			drain.Sessions = append(drain.Sessions, wsuc.CheckoutSession{
				ID:      member.id,
				Owner:   member.owner,
				LocalID: member.local,
			})
		}
	}
	return drain, nil
}
