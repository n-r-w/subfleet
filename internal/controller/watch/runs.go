package watch

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
)

// runsDue schedules another run refresh independently of the session list.
type runsDue struct{}

// runCollection carries one completed workflow query.
type runCollection struct {
	runs []operator.WorkflowRun
	err  error
}

// runPane tracks the inspected run and its detail viewport in server order.
type runPane struct {
	open, loaded bool
	runs         []operator.WorkflowRun
	index, top   int
	err          error
}

// apply follows the selected ID through reordering and keeps the previous result on transient failure.
func (p *runPane) apply(msg runCollection) {
	p.loaded, p.err = true, msg.err
	if msg.err != nil && !denied(msg.err) {
		return
	}
	previous := p.runs
	p.runs = msg.runs
	if len(previous) > 0 {
		id := previous[p.index].RunId
		if i := slices.IndexFunc(p.runs, func(r operator.WorkflowRun) bool { return r.RunId == id }); i >= 0 {
			p.index = i
			return
		}
	}
	p.index, p.top = 0, 0
}

// move changes the inspected run without selecting its linked session.
func (p *runPane) move(delta int) {
	if i := p.index + delta; i >= 0 && i < len(p.runs) {
		p.index, p.top = i, 0
	}
}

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
	case len(p.runs) == 0:
		return none
	}
	active := 0
	latest := &p.runs[0]
	for i := range p.runs {
		run := &p.runs[i]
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
	if len(p.runs) == 0 {
		switch {
		case p.err != nil:
			return []string{unavailable}
		case !p.loaded:
			return []string{pending}
		default:
			return []string{empty}
		}
	}
	r := &p.runs[p.index]
	attribution := r.Initiator
	if r.Agent != nil {
		attribution = fmt.Sprintf(agents, r.Initiator, *r.Agent)
	}
	fields := []string{
		fmt.Sprintf(heading, p.index+1, len(p.runs), r.WorkflowId, r.StageId, r.Status),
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
	return strings.Split(ansi.Hardwrap(clean(strings.Join(fields, "\n")), width, true), "\n")
}

// page moves by one pane of detail rows while keeping the final page filled.
func (p *runPane) page(delta int, b bounds) {
	bottom := max(0, len(p.details(b.innerWidth()))-b.innerHeight())
	p.top = min(bottom, max(0, min(bottom, p.top)+delta))
}

// lines draws the visible page and its scrollbar at the current terminal size.
func (p *runPane) lines(b bounds, colors *Theme) ([]string, viewRange) {
	rows := p.details(b.innerWidth())
	height := b.innerHeight()
	top := min(p.top, max(0, len(rows)-height))
	rowsShown := rows[top:min(top+height, len(rows))]
	for i, line := range rowsShown {
		color := textTone
		if top+i == 0 {
			color = accent
		}
		rowsShown[i] = colors.tint(line, color)
	}
	return rowsShown, viewRange{
		top:      top,
		capacity: height,
		total:    len(rows),
	}
}
