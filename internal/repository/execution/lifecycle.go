package execution

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// InspectLifecycleWork captures active work, retained resources and exact stop generations together.
func (s *Service) InspectLifecycleWork(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	managed, archived bool,
) (lifecycle.Work, error) {
	var work lifecycle.Work
	work.Managed = managed && !archived
	gen := branch.Generation{
		ID:      id,
		Epoch:   0,
		Attempt: 0,
		Action:  "",
	}
	var running, preparing bool
	if managed {
		record, err := readChatRecord(ctx, tx, id, true)
		if err != nil {
			return work, err
		}
		gen = record.Generation()
		running = record.State.HasWork()
		preparing = record.State.StopPreparing()
		work.NeedsRelease = record.State.NeedsRelease()
		if running {
			work.Counts.RunningChats = 1
		}
	}
	root := branch.Node{
		Generation: gen,
		Name:       id,
		Parent:     "",
		Owner:      "",
		Local:      "",
		Active:     running,
		Preparing:  preparing,
	}
	if managed && (!archived || work.NeedsRelease) {
		// Idle active chats can retain a handle; archived chats already released it.
		work.Members = append(work.Members, root)
	}
	facts, err := lineageFacts(ctx, tx, id)
	if err != nil {
		return work, err
	}
	nodes := make([]branch.Node, 0, len(facts)+1)
	nodes = append(nodes, root)
	for i := range facts {
		nodes = append(nodes, addLifecycleMember(&work, &facts[i]))
	}
	if !managed && work.Counts.ActiveSubagents != 0 {
		work.Counts.ExternalActiveSessions = 1
	}
	work.Scope, err = branch.Review(branch.Target{
		Task:    id,
		Session: "",
	}, nodes)
	return work, err
}

// addLifecycleMember includes idle registry entries and expands cleanup to all saved runtimes.
func addLifecycleMember(work *lifecycle.Work, fact *uc.LineageFact) branch.Node {
	n := fact.Node
	active := fact.Phase.HasActiveWork(fact.Status)
	if active {
		work.Counts.ActiveSubagents++
	}
	retained := execution.HasRetainedWork(fact.Status, fact.HasRuntime, fact.HasRetainedStop)
	n.Active = active || retained || fact.HasRuntime
	work.NeedsRelease = work.NeedsRelease || n.Active
	work.Members = append(work.Members, n)
	return n
}

// FenceLifecycleWork fences a managed stop through the same receipt and queue-hold path as Stop.
func (s *Service) FenceLifecycleWork(ctx context.Context, tx *sql.Tx, work *lifecycle.Work) error {
	if !work.Managed {
		return nil
	}
	id := work.Scope.Target.Task
	// A child-only stop belongs to the managed root even without a root exclusion.
	const stopping = `SELECT EXISTS(SELECT 1 FROM managed_operations WHERE owner=? AND kind=? AND disposition=?)`
	var alreadyStopping bool
	if err := tx.QueryRowContext(ctx, stopping, id, branch.Stop, branch.Stopping).Scan(&alreadyStopping); err != nil {
		return err
	}
	if alreadyStopping {
		return branch.ErrFenced
	}
	if len(work.Scope.Members) == 0 {
		return nil
	}
	intent := chat.Intent{
		ID:     uuid.NewString(),
		Kind:   branch.Stop,
		Target: id,
		Digest: "",
	}
	_, err := changeTx(ctx, tx, mo.Some(intent), func(tx *sql.Tx, receipt *chat.Receipt) (chat.State, error) {
		record, err := readChat(ctx, tx, id)
		if err != nil {
			return chat.State{}, err
		}
		// The owner-wide check rules out any existing child drain.
		plan := branch.PlanFence(work.Scope, nil, true)
		state := record.State
		state.Hold(nil)
		state.Controls.SteeringRevision++
		return state, writeStopAdmission(ctx, tx, intent.ID, plan, record.State, state, receipt)
	})
	return err
}
