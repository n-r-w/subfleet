package watch

import (
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/api/operator"
)

// runsDue schedules another run refresh independently of the session list.
type runsDue struct{}

// runCollection carries one completed workflow query.
type runCollection struct {
	runs []operator.WorkflowRun
	err  error
}

// runPane shows progress and attribution for the inspected run.
type runPane struct {
	workflowPane[operator.WorkflowRun]
}

// sameRun identifies a run even when its status or revision changes.
func sameRun(a, b *operator.WorkflowRun) bool { return a.RunId == b.RunId }

// summary compares both status groups because the latest change may be a closure.
func (p *runPane) summary() string {
	const (
		pending     = " w runs… "
		unavailable = " w runs ! "
		none        = " w runs: 0 active "
		format      = " w %d active · %s/%s %s %s "
	)
	switch {
	case p.err != nil:
		return unavailable
	case !p.loaded:
		return pending
	case len(p.items) == 0:
		return none
	}
	active := 0
	latest := &p.items[0]
	for i := range p.items {
		run := &p.items[i]
		if run.Status == operator.WorkflowRunStatusActive {
			active++
		}
		if run.UpdatedAt.After(latest.UpdatedAt) {
			latest = run
		}
	}
	return fmt.Sprintf(
		format,
		active,
		singleLine(latest.WorkflowId),
		singleLine(latest.StageId),
		singleLine(string(latest.Status)),
		singleLine(latest.RunId),
	)
}

// details wraps each field so even long identifiers and worktree paths remain accessible.
func (p *runPane) details(width int) []string {
	const (
		unavailable = " Run list unavailable"
		pending     = " Loading runs…"
		empty       = " No runs"
		heading     = "%d/%d %s · %s · %s"
		identity    = "Run %s · r%d"
		agents      = "%s → %s"
		session     = "Session "
		successor   = "Successor "
		cwd         = "Directory "
		physical    = "Physical "
		git         = "Git "
		created     = "Created "
		updated     = "Updated "
	)
	if len(p.items) == 0 {
		switch {
		case p.err != nil:
			return []string{unavailable}
		case !p.loaded:
			return []string{pending}
		default:
			return []string{empty}
		}
	}
	r := &p.items[p.index]
	attribution := r.Initiator
	if r.Agent != nil {
		attribution = fmt.Sprintf(agents, r.Initiator, *r.Agent)
	}
	fields := []string{
		fmt.Sprintf(heading, p.index+1, len(p.items), r.WorkflowId, r.StageId, r.Status),
		fmt.Sprintf(identity, r.RunId, r.Revision),
		attribution,
	}
	if r.SessionId != nil {
		fields = append(fields, session+*r.SessionId)
	}
	if r.SuccessorId != nil {
		fields = append(fields, successor+*r.SuccessorId)
	}
	fields = append(fields, cwd+r.Cwd)
	if r.PhysicalCwd != r.Cwd {
		fields = append(fields, physical+r.PhysicalCwd)
	}
	if r.GitCommonDir != nil {
		fields = append(fields, git+*r.GitCommonDir)
	}
	fields = append(fields, created+r.CreatedAt.Format(time.RFC3339Nano), updated+r.UpdatedAt.Format(time.RFC3339Nano))
	return wrapDetails(fields, width)
}
