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

var _ lifecycle.StopStore = (*Service)(nil)

// InspectLifecycleWork captures active work, retained resources and exact stop generations together.
func (s *Service) InspectLifecycleWork(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	managed bool,
) (lifecycle.Work, error) {
	var work lifecycle.Work
	work.Managed = managed
	gen := branch.Generation{
		ID:      id,
		Epoch:   0,
		Attempt: 0,
		Action:  "",
	}
	var running, preparing bool
	if managed {
		record, err := readChat(ctx, tx, id)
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
	if managed {
		// Even an idle actor must close if it still owns a handle.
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
		if fact.work {
			work.Counts.ActiveSubagents++
		}
		if fact.Active || fact.runtime {
			work.NeedsRelease = true
		}
		// Idle members are included so execution can inspect the in-memory actor registry.
		fact.Active = fact.Active || fact.runtime
		work.Members = append(work.Members, fact.Node)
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

// FenceLifecycleWork fences a managed stop through the same receipt and queue-hold path as Stop.
func (s *Service) FenceLifecycleWork(ctx context.Context, tx *sql.Tx, work *lifecycle.Work) error {
	if !work.Managed || len(work.Scope.Members) == 0 {
		return nil
	}
	id := work.Scope.Target.Task
	const stopping = `SELECT EXISTS(SELECT 1 FROM stop_members m JOIN stop_exclusions x ON x.operation=m.operation
 WHERE x.id=? AND m.disposition=?)`
	var alreadyStopping bool
	if err := tx.QueryRowContext(ctx, stopping, id, branch.Stopping).Scan(&alreadyStopping); err != nil {
		return err
	}
	if alreadyStopping {
		return branch.ErrFenced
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
