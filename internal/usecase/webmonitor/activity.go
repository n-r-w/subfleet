package webmonitor

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// fleetActivity projects daemon-wide active chats and subagents independently of list filters and pagination.
func fleetActivity(rows []TaskRow, cards []web.Task) web.FleetActivity {
	activity := web.FleetActivity{
		RunningChats:    0,
		ActiveSubagents: 0,
		Items:           make([]web.ActiveAgent, 0),
	}
	for i := range cards {
		card := &cards[i]
		if card.ArchivedAt.IsSome() {
			continue
		}
		runningChat := card.Kind == web.TaskManaged && rows[i].Chat.OrEmpty().HasWork()
		if !runningChat && card.ActiveCount == 0 {
			continue
		}
		if runningChat {
			activity.RunningChats++
		}
		activity.ActiveSubagents += card.ActiveCount
		activity.Items = append(activity.Items, activeAgentItem(card, runningChat))
	}
	return activity
}

// activeAgentItem converts one active navigation card into its compact activity-popover summary.
func activeAgentItem(card *web.Task, runningChat bool) web.ActiveAgent {
	worktree := mo.None[web.ActiveAgentWorktree]()
	if tree, ok := card.Worktree.Get(); ok && tree.IsLinked {
		worktree = mo.Some(web.ActiveAgentWorktree{
			Branch:  tree.Branch,
			Removed: tree.Removed,
		})
	}
	activeWorkflow := mo.None[web.ActiveAgentWorkflow]()
	if wf, ok := card.Workflow.Get(); ok && wf.Status == workflow.Active {
		activeWorkflow = mo.Some(web.ActiveAgentWorkflow{
			WorkflowID: wf.WorkflowID,
			StageID:    wf.StageID,
		})
	}
	return web.ActiveAgent{
		ID:              card.ID,
		Kind:            card.Kind,
		Title:           card.Title,
		Configuration:   card.Configuration,
		ProjectKey:      card.Project.Key,
		ProjectName:     card.Project.Name,
		Worktree:        worktree,
		Workflow:        activeWorkflow,
		RunningChat:     runningChat,
		ActiveSubagents: card.ActiveCount,
	}
}
