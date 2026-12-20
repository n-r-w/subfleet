package execution

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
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
		preparing = record.State.Status == chat.Starting
		work.NeedsRelease = running || record.State.Status == chat.Ready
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
	facts, err := lineageFacts(ctx, tx, root)
	if err != nil {
		return work, err
	}
	nodes := make([]branch.Node, 0, len(facts))
	nodes = append(nodes, root)
	for i := 1; i < len(facts); i++ {
		fact := &facts[i]
		addLifecycleMember(&work, fact)
		nodes = append(nodes, fact.Node)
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

// addLifecycleMember includes idle members so teardown can inspect the in-memory registry.
func addLifecycleMember(work *lifecycle.Work, fact *stopNode) {
	if fact.work {
		work.Counts.ActiveSubagents++
	}
	fact.Active = fact.Active || fact.runtime
	work.NeedsRelease = work.NeedsRelease || fact.Active
	work.Members = append(work.Members, fact.Node)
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
	_, _, err := changeTx(ctx, tx, mo.Some(intent), func(tx *sql.Tx, receipt *chat.Receipt) (chat.State, error) {
		record, err := readChat(ctx, tx, id)
		if err != nil {
			return chat.State{}, err
		}
		_, state, err := fenceScope(ctx, tx, intent.ID, work.Scope, record.State, true, receipt)
		return state, err
	})
	return err
}
