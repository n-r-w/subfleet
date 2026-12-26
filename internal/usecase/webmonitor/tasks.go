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
	navigation, err := s.repo.ListTaskRows(ctx, buildFaultOverrides(s.source.InspectLiveFaults()))
	if err != nil {
		return web.TasksPage{}, err
	}
	rows := navigation.Tasks
	paths := lo.Map(rows, func(row TaskRow, _ int) string { return row.PhysicalCWD })
	checkouts, err := s.inspectCheckouts(ctx, navigation.Registry, paths)
	if err != nil {
		return web.TasksPage{}, err
	}
	// Preserve this order within each section before pagination.
	slices.SortFunc(rows, func(a, b TaskRow) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	cards, keys := navigationCards(rows, s.source.ChatFaults(), checkouts)
	projects := make(map[string]web.TaskProject)
	active := make(map[string]bool)
	matches := make([]web.Task, 0, len(rows))
	search := strings.ToLower(strings.TrimSpace(query.Search.OrEmpty()))
	var total int
	var archivedCount, archiveMatches int32
	for i := range cards {
		card := &cards[i]
		isArchived := card.ArchivedAt.IsSome()
		if !isArchived {
			active[card.Project.Key] = true
		}
		if isArchived {
			archivedCount++
		}
		if query.Archived != isArchived {
			// The Archive hint is text-only; list filters apply only to the current view.
			if !query.Archived && search != "" && matchesTask(card, search) {
				archiveMatches++
			}
			continue
		}
		total++
		projects[card.Project.Key] = card.Project
		if matchesTaskQuery(card, query, search, keys[i].main) {
			s.overlayBackground(card, rows[i].Chat)
			matches = append(matches, *card)
		}
	}
	empties := emptyProjects(checkouts, query, search, active, projects)
	choices := lo.Values(projects)
	ordered, groups := groupTasks(matches, query.ProjectSort, choices, empties)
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

// groupTasks orders the project choices and flattens matching groups for pagination.
func groupTasks(
	matches []web.Task,
	projectSort web.ProjectSort,
	projects []web.TaskProject,
	empties map[string]bool,
) ([]web.Task, []web.TaskGroup) {
	byProject := lo.GroupBy(matches, func(task web.Task) string { return task.Project.Key })
	slices.SortFunc(projects, func(a, b web.TaskProject) int {
		if projectSort != web.ProjectSortName {
			// Cards already descend by creation time, so each first match is the newest.
			aa, bb := byProject[a.Key], byProject[b.Key]
			if order := comparePresence(len(aa) > 0, len(bb) > 0); order != 0 {
				return order
			}
			if len(aa) > 0 {
				return cmp.Or(bb[0].CreatedAt.Compare(aa[0].CreatedAt), compareProjectNames(a, b))
			}
		}
		return cmp.Or(comparePresence(a.Path.IsSome(), b.Path.IsSome()), compareProjectNames(a, b))
	})
	groups := make([]web.TaskGroup, 0, len(projects))
	ordered := make([]web.Task, 0, len(matches))
	for _, project := range projects {
		cards := byProject[project.Key]
		if len(cards) == 0 && !empties[project.Key] {
			continue
		}
		groups = append(groups, web.TaskGroup{
			Key:   project.Key,
			Count: len(cards),
		})
		ordered = append(ordered, cards...)
	}
	return ordered, groups
}

// comparePresence puts entries with the relevant value before entries without it.
func comparePresence(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

// compareProjectNames orders case-insensitively and uses keys to resolve equal names.
func compareProjectNames(a, b web.TaskProject) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Key, b.Key))
}

// matchesTaskQuery applies the filters for the current navigation view.
func matchesTaskQuery(card *web.Task, query web.TasksQuery, search string, main bool) bool {
	if query.HideExternal && card.Kind == web.TaskExternal ||
		query.Project.IsSome() && query.Project.OrEmpty() != card.Project.Key {
		return false
	}
	if checkout, ok := query.Checkout.Get(); ok {
		tree, present := card.Worktree.Get()
		if !present || (checkout == mainCheckoutFilter && !main) ||
			(checkout != mainCheckoutFilter && tree.ID.OrEmpty() != checkout) {
			return false
		}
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
		run.WorkflowID, run.StageID, run.Description.OrEmpty(), card.Worktree.OrEmpty().Branch.OrEmpty(),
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

// taskCard builds the navigation header, preserving the managed outcome separately from display status.
func taskCard(row *TaskRow) web.Task {
	identity := projectid.Identity(row.GitCommonDir, row.PhysicalCWD)
	origin := observedOrigin
	if row.Registered {
		origin = registeredOrigin
	} else if identity.Path == "" {
		origin = unknownOrigin
	}
	project := web.TaskProject{
		Key:        projectid.Key(row.GitCommonDir, row.PhysicalCWD),
		Name:       identity.Name,
		Path:       mo.EmptyableToOption(identity.Path),
		IsGit:      row.GitCommonDir != "",
		Registered: false,
	}
	current, ok := row.Workflow.Get()
	kind, status := web.TaskExternal, string(web.TaskExternal)
	outcome := mo.None[execution.Outcome]()
	title := cmp.Or(current.Description, row.Description, current.WorkflowID, externalTitle)
	if configuration, managed := row.Configuration.Get(); managed {
		kind, status = web.TaskManaged, createdStatus
		title = row.Title.OrElse(configuration)
		state := row.Chat.OrEmpty()
		outcome = state.Outcome
		switch {
		case state.Status == chat.Failed:
			status = chat.Failed
		case state.Compaction.IsSome():
			status = workingStatus
		case state.Outcome.OrEmpty() == execution.Failed:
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
		Background:       mo.None[chat.BackgroundProgress](),
		ID:               row.ID,
		Title:            title,
		Kind:             kind,
		Status:           status,
		Outcome:          outcome,
		Configuration:    row.Configuration,
		Origin:           origin,
		Initiator:        mo.EmptyableToOption(row.Initiator),
		CWD:              mo.EmptyableToOption(row.CWD),
		PhysicalCWD:      mo.EmptyableToOption(row.PhysicalCWD),
		Project:          project,
		Worktree:         mo.None[web.TaskWorktree](),
		ActiveCount:      row.ActiveCount,
		CreatedAt:        row.CreatedAt,
		LatestActivityAt: row.LatestActivityAt,
		Workflow:         mo.TupleToOption(taskWorkflow(&current), ok),
	}
}

// overlayBackground uses only live telemetry from the committed active task scope.
func (s *Service) overlayBackground(card *web.Task, state mo.Option[chat.State]) {
	chatState, ok := state.Get()
	if !ok || !chatState.InFlight() || chatState.Stopping || chatState.Epoch <= 0 || chatState.Version.AttemptID <= 0 {
		return
	}
	progress := s.source.BackgroundProgress(card.ID, chatState.Epoch, chatState.Version.AttemptID)
	if snapshot, found := progress.Get(); found {
		card.Background = progress
		card.Waiting = snapshot.Waiting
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
	var record TaskRecord
	var page taskWindow
	var registry CheckoutRegistry
	var origins []CheckoutOrigin
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		var found bool
		var err error
		record, found, err = read.ReadTask(ctx, TaskRead{
			ID:     query.ID,
			Faults: buildFaultOverrides(faults),
		})
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: %q", web.ErrUnknownTask, query.ID)
		}
		page, err = readTaskWindow(ctx, read, query)
		if err != nil {
			return err
		}
		registry, err = read.ReadCheckoutRegistry(ctx, projectid.Key(record.Task.GitCommonDir, record.Task.PhysicalCWD))
		if err != nil || record.Task.PhysicalCWD == "" {
			return err
		}
		origins, err = read.ReadCheckoutOrigins(ctx, record.Task.GitCommonDir, record.Task.PhysicalCWD)
		return err
	})
	if err != nil {
		return web.TaskSnapshot{}, err
	}
	sessions := make([]web.SessionSummary, len(record.Sessions))
	for i := range record.Sessions {
		sessions[i] = buildSessionSummary(&record.Sessions[i], faults)
	}
	timeline := make([]web.TaskActivity, 0, len(page.rows))
	for i := range page.rows {
		row := &page.rows[i]
		s.addTaskFileLinks(query.ID, row.cwd, &row.activity)
		timeline = append(timeline, row.activity)
	}
	applyChatFault(&record.Task, s.source.ChatFaults())
	card, err := s.detailCheckout(ctx, &record.Task, registry, origins)
	if err != nil {
		return web.TaskSnapshot{}, err
	}
	s.overlayBackground(&card, record.Task.Chat)
	return web.TaskSnapshot{
		Chat:      record.Task.Chat,
		Task:      card,
		Cursor:    record.Task.Cursor,
		Sessions:  sessions,
		Workflows: lo.Map(record.Workflows, func(r RunRow, _ int) web.TaskWorkflow { return taskWorkflow(&r) }),
		Timeline:  timeline,
		HasBefore: page.hasBefore,
		HasAfter:  page.hasAfter,
	}, nil
}
