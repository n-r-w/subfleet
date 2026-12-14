package watch

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	runItemRows   = 2 // runItemRows gives each run a compact two-line summary in the left list.
	runHeaderRows = 2 // runHeaderRows reserves identity and attribution above the chronology divider.
)

// runsDue schedules another run refresh independently of the session list.
type runsDue struct{}

// runCollection carries one completed workflow query.
type runCollection struct {
	runs []operator.WorkflowRun
	err  error
}

// runPane shows the runs list on the left and the selected run's chronology on the right.
type runPane struct {
	workflowPane[operator.WorkflowRun]
}

// sameRun identifies a run even when its status or revision changes.
func sameRun(a, b *operator.WorkflowRun) bool { return a.RunId == b.RunId }

// selected returns the currently highlighted run, if any.
func (p *runPane) selected() (*operator.WorkflowRun, bool) {
	if len(p.items) == 0 || p.index < 0 || p.index >= len(p.items) {
		return nil, false
	}
	return &p.items[p.index], true
}

// selectIndex jumps directly to one run in the list and resets chronology scroll.
func (p *runPane) selectIndex(i int) {
	if i >= 0 && i < len(p.items) && i != p.index {
		p.index, p.top = i, 0
	}
}

// summary compares both status groups because the latest change may be a closure.
func (p *runPane) summary() string {
	const (
		pending      = " w runs… "
		unavailable  = " w runs ! "
		none         = " w runs: 0 active "
		activeFormat = " w %d active · %s: %s/%s "
		closedFormat = " w %d active · %s: %s/%s %s "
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
	owner := runOwner(latest)
	workflow := singleLine(latest.WorkflowId)
	stage := singleLine(latest.StageId)
	if latest.Status == operator.WorkflowRunStatusActive {
		return fmt.Sprintf(activeFormat, active, owner, workflow, stage)
	}
	return fmt.Sprintf(closedFormat, active, owner, workflow, stage, singleLine(string(latest.Status)))
}

// listRange keeps the selected run in view in the left pane.
func (p *runPane) listRange(b bounds) viewRange {
	capacity := max(1, b.bodyHeight()/runItemRows)
	return viewRange{
		top:      max(0, p.index-capacity+1),
		capacity: capacity,
		total:    len(p.items),
	}
}

// listLines renders the compact scrollable list of all workflow runs.
func (p *runPane) listLines(b bounds, focused bool, colors *Theme) ([]string, viewRange) {
	const (
		countLabel  = " Runs (%d)"
		unavailable = " Run list unavailable"
		pending     = " Loading runs…"
		empty       = " No runs"
	)
	var rows []string
	if b.headers > 0 {
		rows = append(rows, colors.tint(fmt.Sprintf(countLabel, len(p.items)), focusTone(focused)))
	}
	v := p.listRange(b)
	if len(p.items) == 0 {
		switch {
		case p.err != nil:
			return append(rows, colors.tint(unavailable, muted)), v
		case !p.loaded:
			return append(rows, colors.tint(pending, muted)), v
		default:
			return append(rows, colors.tint(empty, muted)), v
		}
	}
	width := b.innerWidth()
	for i := v.top; i < min(v.top+v.capacity, len(p.items)); i++ {
		rows = append(rows, colors.runListItem(&p.items[i], i == p.index, i == p.index && focused, width)...)
	}
	return rows, v
}

// detailLines renders the selected run's summary header and chronological transition history in the right pane.
func (p *runPane) detailLines(b bounds, focused, expand bool, colors *Theme) (rows []string, v viewRange) {
	const (
		emptyHeading = " Workflow Run"
		unavailable  = " Run list unavailable"
		pending      = " Loading runs…"
		empty        = " Select a run to inspect its history"
	)
	v = viewRange{
		top:      0,
		capacity: b.bodyHeight(),
		total:    0,
	}
	r, ok := p.selected()
	if !ok {
		rows = make([]string, b.headers, b.innerHeight())
		if len(rows) > 0 {
			rows[0] = colors.tint(emptyHeading, focusTone(focused))
		}
		msg := empty
		switch {
		case p.err != nil:
			msg = unavailable
		case !p.loaded:
			msg = pending
		}
		return append(rows, colors.tint(msg, muted)), v
	}
	width := b.innerWidth()
	body := p.chronologyRows(r, width, expand, colors)
	v = detailRange(p.top, b.bodyHeight(), len(body))
	rows = colors.runHeader(r, b, focused, v.below())
	if b.headers > runHeaderRows {
		rows = append(rows, colors.tint(strings.Repeat("─", width), divider))
	}
	rows = append(rows, body[v.top:min(v.top+v.capacity, v.total)]...)
	return rows, v
}

// scrollDetails moves the run chronology viewport by delta display rows.
func (p *runPane) scrollDetails(delta int, b bounds, expand bool, colors *Theme) {
	r, ok := p.selected()
	if !ok {
		return
	}
	body := p.chronologyRows(r, b.innerWidth(), expand, colors)
	v := detailRange(p.top, b.bodyHeight(), len(body))
	bottom := max(0, v.total-v.capacity)
	p.top = min(max(0, v.top+delta), bottom)
}

// pageDetails moves the run chronology viewport by one full page.
func (p *runPane) pageDetails(delta int, b bounds, expand bool, colors *Theme) {
	r, ok := p.selected()
	if !ok {
		return
	}
	body := p.chronologyRows(r, b.innerWidth(), expand, colors)
	p.top = detailRange(p.top, b.bodyHeight(), len(body)).page(delta)
}

// chronologyRows formats the selected run's transition events and optional expanded metadata.
func (p *runPane) chronologyRows(r *operator.WorkflowRun, width int, expand bool, colors *Theme) []string {
	const noEvents = " No transition history recorded"
	var rows []string
	if expand {
		for _, line := range wrapDetails(runExpandedMeta(r), width) {
			rows = append(rows, colors.tint(" "+line, muted))
		}
		rows = append(rows, "")
	}
	if len(r.Events) == 0 {
		return append(rows, colors.tint(noEvents, muted))
	}
	for i := range r.Events {
		if i > 0 {
			rows = append(rows, "")
		}
		rows = append(rows, colors.renderWorkflowEvent(&r.Events[i], width, expand, true, true)...)
	}
	return rows
}

func runExpandedMeta(r *operator.WorkflowRun) []string {
	const (
		runLabel          = "Run: "
		orchestratorLabel = "Orchestrator: "
		descriptionLabel  = "Description: "
		sessionLabel      = "Session: "
		successorLabel    = "Successor: "
		dirLabel          = "Directory: "
		physicalLabel     = "Physical: "
		gitLabel          = "Git: "
		createdLabel      = "Created: "
		updatedLabel      = "Updated: "
		timeLayout        = time.RFC3339
	)
	meta := []string{runLabel + singleLine(r.RunId)}
	if r.OrchestratorId != nil && *r.OrchestratorId != "" {
		meta = append(meta, orchestratorLabel+singleLine(*r.OrchestratorId))
	}
	if desc := runDescription(r); desc != "" {
		meta = append(meta, descriptionLabel+desc)
	}
	if r.SessionId != nil && *r.SessionId != "" {
		meta = append(meta, sessionLabel+singleLine(*r.SessionId))
	}
	if r.SuccessorId != nil && *r.SuccessorId != "" {
		meta = append(meta, successorLabel+singleLine(*r.SuccessorId))
	}
	meta = append(meta, dirLabel+singleLine(r.Cwd))
	if r.PhysicalCwd != r.Cwd {
		meta = append(meta, physicalLabel+singleLine(r.PhysicalCwd))
	}
	if r.GitCommonDir != nil && *r.GitCommonDir != "" {
		meta = append(meta, gitLabel+singleLine(*r.GitCommonDir))
	}
	return append(
		meta,
		createdLabel+r.CreatedAt.UTC().Format(timeLayout),
		updatedLabel+r.UpdatedAt.UTC().Format(timeLayout),
	)
}

// runListItem formats one compact two-line run entry in the left runs list.
func (p *Theme) runListItem(r *operator.WorkflowRun, selected, focused bool, width int) []string {
	const (
		selectedMarker = " ▸ "
		plainMarker    = "   "
		revTimeLayout  = "15:04"
	)
	marker := plainMarker
	if selected {
		marker = p.tint(selectedMarker, identifierTone(focused))
	}
	icon, color := runStatusIndicator(r.Status)
	line1 := marker + p.tint(icon, color) + " " +
		p.tint(singleLine(r.WorkflowId), identifierTone(focused)) +
		p.tint(workflowStageSep+singleLine(r.StageId), textTone)
	meta := runAttribution(r)
	if desc := runDescription(r); desc != "" {
		meta += headerSeparator + desc
	}
	meta += fmt.Sprintf(" · r%d · %s", r.Revision, r.UpdatedAt.Local().Format(revTimeLayout))
	line2 := plainMarker + p.tint(meta, muted)
	lines := []string{fit(line1, width), fit(line2, width)}
	if selected {
		background := selectedBackground
		if focused {
			background = focusedBackground
		}
		for i, line := range lines {
			lines[i] = p.fill(line, width, background)
		}
	}
	return lines
}

// runHeader formats the two-line header above the selected run's chronology.
func (p *Theme) runHeader(r *operator.WorkflowRun, b bounds, focused bool, below int) []string {
	const (
		belowFormat = " ↓ %d"
		sessionHint = " · Enter: session"
		revFormat   = " · r%d"
	)
	width := b.innerWidth()
	_, statusColor := runStatusIndicator(r.Status)
	statusText := p.tint(singleLine(string(r.Status)), statusColor)
	revText := p.tint(fmt.Sprintf(revFormat, r.Revision), muted)
	belowText := ""
	if below > 0 {
		belowText = p.tint(fmt.Sprintf(belowFormat, below), muted)
	}
	stage := singleLine(r.StageId)
	title := " " + bold(p.tint(singleLine(r.WorkflowId), focusTone(focused))) +
		p.tint(headerSeparator, muted) + p.tint(stage, textTone) +
		p.tint(headerSeparator, muted) + statusText + revText + belowText

	second := " " + p.tint(runAttribution(r), textTone)
	if desc := runDescription(r); desc != "" {
		second += p.tint(headerSeparator+desc, muted)
	}
	second += p.tint(headerSeparator+r.UpdatedAt.Local().Format(workflowTimeLayout), muted)
	if r.SessionId != nil && *r.SessionId != "" && ansi.StringWidth(second+sessionHint) <= width {
		second += p.tint(sessionHint, accent)
	}
	rows := []string{fit(title, width)}
	if b.headers >= runHeaderRows {
		rows = append(rows, fit(second, width))
	}
	return rows
}

func runOwner(r *operator.WorkflowRun) string {
	const standaloneOwner = "standalone"
	if r.Agent != nil {
		if agent := singleLine(*r.Agent); agent != "" {
			return agent
		}
	}
	if r.SessionId != nil {
		if session := singleLine(*r.SessionId); session != "" {
			return session
		}
	}
	if r.OrchestratorId != nil {
		if orch := singleLine(*r.OrchestratorId); orch != "" {
			return orch
		}
	}
	return standaloneOwner
}

func runDescription(r *operator.WorkflowRun) string {
	if r.Description == nil {
		return ""
	}
	return singleLine(*r.Description)
}

func runAttribution(r *operator.WorkflowRun) string {
	const (
		delegatedFormat  = "%s → %s · %s"
		agentOnlyFormat  = "%s → %s"
		standaloneFormat = "%s · standalone"
	)
	initiator := singleLine(r.Initiator)
	if r.Agent != nil && *r.Agent != "" {
		agent := singleLine(*r.Agent)
		if r.SessionId != nil && *r.SessionId != "" {
			return fmt.Sprintf(delegatedFormat, initiator, agent, singleLine(*r.SessionId))
		}
		return fmt.Sprintf(agentOnlyFormat, initiator, agent)
	}
	if r.SessionId != nil && *r.SessionId != "" {
		return initiator + headerSeparator + singleLine(*r.SessionId)
	}
	if r.OrchestratorId != nil && *r.OrchestratorId != "" {
		return fmt.Sprintf(standaloneFormat, singleLine(*r.OrchestratorId))
	}
	return fmt.Sprintf(standaloneFormat, initiator)
}

func runStatusIndicator(status operator.WorkflowRunStatus) (icon string, color tone) {
	switch status {
	case operator.WorkflowRunStatusActive:
		return "●", activity
	case operator.WorkflowRunStatusExited:
		return "✓", success
	case operator.WorkflowRunStatusReplaced:
		return "↻", muted
	case operator.WorkflowRunStatusFailed:
		return "×", failure
	default:
		return "•", muted
	}
}
