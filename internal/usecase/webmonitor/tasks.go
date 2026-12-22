package webmonitor

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// Fallback display labels, origin tags, and task status names for task cards.
const (
	externalTitle    = "External activity"
	registeredOrigin = "registered"
	observedOrigin   = "observed"
	unknownOrigin    = "unknown"
	createdStatus    = "created"
	workingStatus    = "working"
	finishedStatus   = "finished"
)

// ListTasks filters the unified navigation projection before grouping and paging.
func (s *Service) ListTasks(ctx context.Context, query web.TasksQuery) (web.TasksPage, error) {
	rows, err := s.repo.ListTaskRows(ctx, buildFaultOverrides(s.source.InspectLiveFaults()))
	if err != nil {
		return web.TasksPage{}, err
	}
	// Preserve this order within each section before pagination.
	slices.SortFunc(rows, func(a, b TaskRow) int {
		if query.Grouping == web.GroupFeed {
			return cmp.Or(b.LatestActivityAt.Compare(a.LatestActivityAt), cmp.Compare(b.ID, a.ID))
		}
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	chatFaults := s.source.ChatFaults()
	projects := make(map[string]web.TaskProject)
	matches := make([]web.Task, 0, len(rows))
	search := strings.ToLower(strings.TrimSpace(query.Search.OrEmpty()))
	var total int
	var archivedCount, archiveMatches int32
	for i := range rows {
		applyChatFault(&rows[i], chatFaults)
		card := taskCard(&rows[i])
		isArchived := card.ArchivedAt.IsSome()
		if isArchived {
			archivedCount++
		}
		if query.Archived != isArchived {
			// The Archive hint is text-only; list filters apply only to the current view.
			if !query.Archived && search != "" && matchesTask(&card, search) {
				archiveMatches++
			}
			continue
		}
		total++
		projects[card.Project.Key] = card.Project
		if matchesTaskQuery(&card, query, search) {
			matches = append(matches, card)
		}
	}
	choices := lo.Values(projects)
	slices.SortFunc(choices, func(a, b web.TaskProject) int {
		if a.Path.IsNone() != b.Path.IsNone() {
			if a.Path.IsNone() {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	})
	ordered, groups := groupTasks(matches, query.Grouping, choices)
	start := min(query.Offset, len(ordered))
	end := start + min(query.Limit, len(ordered)-start)
	return web.TasksPage{
		HomePath:       mo.EmptyableToOption(s.homeDir),
		Tasks:          ordered[start:end],
		Groups:         groups,
		Projects:       choices,
		Total:          total,
		ArchivedCount:  archivedCount,
		ArchiveMatches: mo.TupleToOption(archiveMatches, !query.Archived && search != ""),
		Matching:       len(ordered),
		HasMore:        end < len(ordered),
	}, nil
}

// groupTasks organizes matched task cards into ordered sections according to the requested grouping mode.
func groupTasks(
	matches []web.Task,
	grouping web.Grouping,
	projects []web.TaskProject,
) ([]web.TaskCard, []web.TaskGroup) {
	byGroup := make(map[string][]web.TaskCard)
	keys := []string{string(web.GroupFeed)}
	switch grouping {
	case web.GroupProject:
		keys = lo.Map(projects, func(p web.TaskProject, _ int) string { return p.Key })
	case web.GroupActivity:
		keys = []string{workingStatus, chat.Failed, createdStatus, finishedStatus, string(web.TaskExternal)}
	case web.GroupFeed:
	}
	for i := range matches {
		key := string(web.GroupFeed)
		switch grouping {
		case web.GroupProject:
			key = matches[i].Project.Key
		case web.GroupActivity:
			key = matches[i].Status
		case web.GroupFeed:
		}
		byGroup[key] = append(byGroup[key], web.TaskCard{
			Task:     matches[i],
			GroupKey: key,
		})
	}
	groups := make([]web.TaskGroup, 0, len(keys))
	ordered := make([]web.TaskCard, 0, len(matches))
	for _, key := range keys {
		if len(byGroup[key]) == 0 {
			continue
		}
		groups = append(groups, web.TaskGroup{
			Key:   key,
			Count: len(byGroup[key]),
		})
		ordered = append(ordered, byGroup[key]...)
	}
	return ordered, groups
}

// matchesTaskQuery applies the filters for the current navigation view.
func matchesTaskQuery(card *web.Task, query web.TasksQuery, search string) bool {
	if query.HideExternal && card.Kind == web.TaskExternal ||
		query.Project.IsSome() && query.Project.OrEmpty() != card.Project.Key {
		return false
	}
	if query.ActiveWorkflow && card.Workflow.OrEmpty().Status != workflow.Active {
		return false
	}
	return search == "" || matchesTask(card, search)
}

// matchesTask reports whether any searchable field on the task card contains the lowercased query.
func matchesTask(card *web.Task, search string) bool {
	run := card.Workflow.OrEmpty()
	for _, value := range []string{
		card.Title, card.Configuration.OrEmpty(), card.Initiator.OrEmpty(),
		card.Project.Name, card.Project.Path.OrEmpty(), card.CWD.OrEmpty(), card.PhysicalCWD.OrEmpty(),
		run.WorkflowID, run.StageID, run.Description.OrEmpty(),
	} {
		if strings.Contains(strings.ToLower(value), search) {
			return true
		}
	}
	return false
}

// applyChatFault overlays a live chat fault when its version matches the persisted task chat state.
func applyChatFault(row *TaskRow, faults map[string]chat.State) {
	if f, ok := faults[row.ID]; ok && f.Version == row.Chat.OrEmpty().Version {
		row.Chat = mo.Some(f)
	}
}

// taskCard converts a TaskRow into its navigation card with derived project, origin, and status.
func taskCard(row *TaskRow) web.Task {
	identity := projectid.Identity(row.GitCommonDir, row.PhysicalCWD)
	origin := observedOrigin
	if row.Registered {
		origin = registeredOrigin
	} else if identity.Path == "" {
		origin = unknownOrigin
	}
	project := web.TaskProject{
		Key:  projectid.Key(row.GitCommonDir, row.PhysicalCWD),
		Name: identity.Name,
		Path: mo.EmptyableToOption(identity.Path),
	}
	current, ok := row.Workflow.Get()
	kind, status := web.TaskExternal, string(web.TaskExternal)
	title := cmp.Or(current.Description, row.Description, current.WorkflowID, externalTitle)
	if configuration, managed := row.Configuration.Get(); managed {
		kind, status = web.TaskManaged, createdStatus
		title = row.Title.OrElse(configuration)
		state := row.Chat.OrEmpty()
		switch {
		case state.Status == chat.Failed || state.Outcome.OrEmpty() == execution.Failed:
			status = chat.Failed
		case row.ActiveCount > 0 || state.Status == chat.Working || state.Status == chat.Starting:
			status = workingStatus
		case state.Outcome.IsSome():
			status = finishedStatus
		}
	}
	return web.Task{
		ArchivedAt:       row.ArchivedAt,
		Waiting:          row.Waiting && row.Chat.OrEmpty().Status == chat.Working,
		ID:               row.ID,
		Title:            title,
		Kind:             kind,
		Status:           status,
		Configuration:    row.Configuration,
		Origin:           origin,
		Initiator:        mo.EmptyableToOption(row.Initiator),
		CWD:              mo.EmptyableToOption(row.CWD),
		PhysicalCWD:      mo.EmptyableToOption(row.PhysicalCWD),
		Project:          project,
		ActiveCount:      row.ActiveCount,
		CreatedAt:        row.CreatedAt,
		LatestActivityAt: row.LatestActivityAt,
		Workflow:         mo.TupleToOption(taskWorkflow(&current), ok),
	}
}

// taskWorkflow converts a durable RunRow into controller workflow summary format.
func taskWorkflow(row *RunRow) web.TaskWorkflow {
	return web.TaskWorkflow{
		RunID:        row.ID,
		WorkflowID:   row.WorkflowID,
		StageID:      row.StageID,
		Status:       row.Status,
		Revision:     row.Revision,
		StageSummary: row.StageSummary,
		SessionID:    row.SessionID,
		Description:  mo.EmptyableToOption(row.Description),
		CWD:          row.CWD,
		PhysicalCWD:  row.PhysicalCWD,
		Reason:       row.Reason,
	}
}

// ListTaskOutcomes reads committed outcomes, never inferred client state or transient faults.
func (s *Service) ListTaskOutcomes(ctx context.Context) ([]web.TaskOutcome, error) {
	rows, err := s.repo.ListOutcomeRows(ctx)
	if err != nil {
		return nil, err
	}
	return lo.Map(rows, func(row OutcomeRow, _ int) web.TaskOutcome { return web.TaskOutcome(row) }), nil
}

// GetTask projects a consistent committed snapshot with the same version-checked fault overlay as Session.
func (s *Service) GetTask(ctx context.Context, query web.TaskQuery) (web.TaskSnapshot, error) {
	faults := s.source.InspectLiveFaults()
	record, found, err := s.repo.ReadTask(ctx, TaskRead{
		ID:     query.ID,
		Limit:  query.Limit,
		Before: query.Before,
		Faults: buildFaultOverrides(faults),
	})
	if err != nil {
		return web.TaskSnapshot{}, err
	}
	if !found {
		return web.TaskSnapshot{}, fmt.Errorf("%w: %q", web.ErrUnknownTask, query.ID)
	}
	sessions := make([]web.SessionSummary, len(record.Sessions))
	for i := range record.Sessions {
		sessions[i] = buildSessionSummary(&record.Sessions[i], faults)
	}
	timeline, more, err := s.visibleTaskPage(ctx, query, record.Timeline, faults)
	if err != nil {
		return web.TaskSnapshot{}, err
	}
	applyChatFault(&record.Task, s.source.ChatFaults())
	return web.TaskSnapshot{
		Chat:      record.Task.Chat,
		Task:      taskCard(&record.Task),
		Cursor:    record.Task.Cursor,
		Sessions:  sessions,
		Workflows: lo.Map(record.Workflows, func(r RunRow, _ int) web.TaskWorkflow { return taskWorkflow(&r) }),
		Timeline:  timeline,
		HasMore:   more,
	}, nil
}

// visibleTaskPage keeps older pages navigable even when native duplicates occupy the full requested page.
func (s *Service) visibleTaskPage(
	ctx context.Context, query web.TaskQuery, page ActivityPage, faults map[string]delegation.View,
) ([]web.TaskActivity, bool, error) {
	timeline, _ := s.projectTaskPage(query.ID, page)
	for page.More && len(timeline) != 0 && !slices.ContainsFunc(timeline, visibleActivity) {
		record, found, err := s.repo.ReadTask(ctx, TaskRead{
			ID:     query.ID,
			Limit:  query.Limit,
			Before: mo.Some(timeline[0].Cursor),
			Faults: buildFaultOverrides(faults),
		})
		if err != nil {
			return nil, false, err
		}
		if !found {
			return nil, false, fmt.Errorf("%w: %q", web.ErrUnknownTask, query.ID)
		}
		page = record.Timeline
		older, _ := s.projectTaskPage(query.ID, page)
		if len(older) == 0 {
			break
		}
		timeline = append(older, timeline...)
	}
	return timeline, page.More, nil
}

// visibleActivity identifies rows not suppressed by correlation.
func visibleActivity(row web.TaskActivity) bool { return !row.Hidden }
