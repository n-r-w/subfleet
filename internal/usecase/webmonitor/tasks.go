package webmonitor

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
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

// taskScopeScan holds group-filtered view candidates and archive totals collected in one pass.
type taskScopeScan struct {
	projects       map[string]web.TaskProject // Visible projects discovered in the current view.
	active         map[string]bool            // Projects that own at least one non-archived task.
	candidates     []web.Task                 // Cards in the requested active or archived view.
	archivedIDs    []string                   // Archived card IDs matching the active group filter.
	total          int                        // Total cards in the requested view before text/stage filters.
	archivedCount  int32                      // Total archived cards in the active group scope.
	archiveMatches int32                      // Archived cards matching plain Archive search text.
}

// collectTaskScope applies the global group filter and partitions active vs archived cards.
func collectTaskScope(
	cards []web.Task,
	memberships map[string][]string,
	query web.TasksQuery,
	search string,
) taskScopeScan {
	scan := taskScopeScan{
		projects:       make(map[string]web.TaskProject),
		active:         make(map[string]bool),
		candidates:     make([]web.Task, 0, len(cards)),
		archivedIDs:    nil,
		total:          0,
		archivedCount:  0,
		archiveMatches: 0,
	}
	for i := range cards {
		card := &cards[i]
		if !query.GroupFilter.Matches(memberships[card.Project.Key]) {
			continue
		}
		isArchived := card.ArchivedAt.IsSome()
		if !isArchived {
			scan.active[card.Project.Key] = true
		} else {
			scan.archivedCount++
			if query.GroupFilter.Active() {
				scan.archivedIDs = append(scan.archivedIDs, card.ID)
			}
		}
		if query.Archived != isArchived {
			// The Archive hint uses the plain Archive text predicate across the active group scope,
			// ignoring active-only search_mode and stages so the count matches Archive 1-for-1.
			if !query.Archived && search != "" && matchesTask(card, search) {
				scan.archiveMatches++
			}
			continue
		}
		scan.total++
		scan.projects[card.Project.Key] = card.Project
		scan.candidates = append(scan.candidates, *card)
	}
	return scan
}

// ListTasks filters the unified navigation projection before grouping and paging.
func (s *Service) ListTasks(ctx context.Context, query web.TasksQuery) (web.TasksPage, error) {
	cut := s.source.FleetCut()
	nav, err := s.loadNavigation(ctx)
	if err != nil {
		return web.TasksPage{}, err
	}
	cards, checkouts, memberships := nav.cards, nav.checkouts, nav.memberships
	// Daemon-wide activity stays unfiltered across all projects and views.
	activity := fleetActivity(nav.rows, cards)
	search := normalizeTaskSearch(query.Search)
	mode := effectiveSearchMode(query.SearchMode)
	scan := collectTaskScope(cards, memberships, query, search)
	matches := filterTaskCandidates(scan.candidates, query, search, mode)
	empties := emptyProjects(checkouts, memberships, query, search, mode, scan.active, scan.projects)
	choices := lo.Values(scan.projects)
	rankProjectMatch := !query.Archived && query.Project.IsNone() && search != "" && mode == web.TaskSearchAll
	ordered, groups := groupTasks(matches, query, choices, empties, search, rankProjectMatch)
	start := min(query.Offset, len(ordered))
	end := start + min(query.Limit, len(ordered)-start)
	if !query.Archived {
		addSplitGroupTail(groups, ordered, start, end)
	}
	var archiveFingerprint mo.Option[string]
	if query.GroupFilter.Active() {
		archiveFingerprint = mo.Some(projectgroup.ArchiveScopeFingerprint(scan.archivedIDs))
	}
	return web.TasksPage{
		FleetCut:                cut.Format(),
		HomePath:                mo.EmptyableToOption(s.homeDir),
		HostUser:                s.hostUser,
		Activity:                activity,
		Tasks:                   ordered[start:end],
		Groups:                  groups,
		Projects:                choices,
		Total:                   scan.total,
		ArchivedCount:           scan.archivedCount,
		ArchiveMatches:          mo.TupleToOption(scan.archiveMatches, !query.Archived && search != ""),
		ArchiveScopeFingerprint: archiveFingerprint,
		Matching:                len(ordered),
		HasMore:                 end < len(ordered),
	}, nil
}

// effectiveSearchMode defaults unset search modes to All.
func effectiveSearchMode(mode web.TaskSearchMode) web.TaskSearchMode {
	if mode == "" {
		return web.TaskSearchAll
	}
	return mode
}

// filterTaskCandidates applies Archive, focused Board continuation, or sidebar search-mode predicates.
func filterTaskCandidates(
	candidates []web.Task,
	query web.TasksQuery,
	search string,
	mode web.TaskSearchMode,
) []web.Task {
	// Archive and Board focused continuation always use the exact per-card matchesTask predicate.
	if query.Archived || query.Project.IsSome() {
		return filterPerCardTasks(candidates, query, search)
	}
	stageEligible := filterStageEligibleTasks(candidates, query.StageFilter)
	if search == "" {
		return stageEligible
	}
	switch mode {
	case web.TaskSearchChats:
		return filterMatchingTasks(stageEligible, func(card *web.Task) bool { return chatMatchesSearch(card, search) })
	case web.TaskSearchProjects:
		return filterMatchingTasks(
			stageEligible,
			func(card *web.Task) bool { return projectMatchesSearch(card.Project, search) },
		)
	case web.TaskSearchAll:
		return filterSearchAllTasks(stageEligible, search)
	default:
		return nil
	}
}

// filterPerCardTasks applies exact project, stage, and per-card text matching for Archive and Board continuation.
func filterPerCardTasks(candidates []web.Task, query web.TasksQuery, search string) []web.Task {
	matches := make([]web.Task, 0, len(candidates))
	for i := range candidates {
		card := &candidates[i]
		if query.Project.IsSome() && query.Project.OrEmpty() != card.Project.Key {
			continue
		}
		if !matchesStageFilter(card.WorkStage, query.StageFilter) {
			continue
		}
		if search != "" && !matchesTask(card, search) {
			continue
		}
		matches = append(matches, *card)
	}
	return matches
}

// filterStageEligibleTasks retains cards matching the active work-stage filter.
func filterStageEligibleTasks(candidates []web.Task, filter web.StageFilter) []web.Task {
	stageEligible := make([]web.Task, 0, len(candidates))
	for i := range candidates {
		if matchesStageFilter(candidates[i].WorkStage, filter) {
			stageEligible = append(stageEligible, candidates[i])
		}
	}
	return stageEligible
}

// filterMatchingTasks returns cards satisfying a caller-provided predicate in original order.
func filterMatchingTasks(cards []web.Task, keep func(*web.Task) bool) []web.Task {
	matches := make([]web.Task, 0, len(cards))
	for i := range cards {
		if keep(&cards[i]) {
			matches = append(matches, cards[i])
		}
	}
	return matches
}

// filterSearchAllTasks prefers chat hits within matched projects and falls back to all stage-eligible cards.
func filterSearchAllTasks(stageEligible []web.Task, search string) []web.Task {
	hasChatMatch := make(map[string]bool)
	for i := range stageEligible {
		if chatMatchesSearch(&stageEligible[i], search) {
			hasChatMatch[stageEligible[i].Project.Key] = true
		}
	}
	return filterMatchingTasks(stageEligible, func(card *web.Task) bool {
		return chatMatchesSearch(card, search) ||
			(projectMatchesSearch(card.Project, search) && !hasChatMatch[card.Project.Key])
	})
}

// groupTasks orders the project choices and flattens matching groups for pagination.
func groupTasks(
	matches []web.Task,
	query web.TasksQuery,
	projects []web.TaskProject,
	empties map[string]bool,
	search string,
	rankProjectMatch bool,
) ([]web.Task, []web.TaskGroup) {
	byProject := lo.GroupBy(matches, func(task web.Task) string { return task.Project.Key })
	// Determine project recency before any within-project stage movement.
	sortTaskProjects(projects, byProject, query.ProjectSort, search, rankProjectMatch)
	groups := make([]web.TaskGroup, 0, len(projects))
	ordered := make([]web.Task, 0, len(matches))
	for _, project := range projects {
		cards := byProject[project.Key]
		if len(cards) == 0 && !empties[project.Key] {
			continue
		}
		groups = append(groups, countTaskGroup(project.Key, cards))
		if !query.Archived {
			sortActiveTasks(cards, query.TaskSort, query.ParkedLast)
		}
		ordered = append(ordered, cards...)
	}
	return ordered, groups
}

// addSplitGroupTail adds later matching IDs to the one group that opens on this page and continues beyond it.
func addSplitGroupTail(groups []web.TaskGroup, ordered []web.Task, start, end int) {
	var groupStart int
	for i := range groups {
		groupEnd := groupStart + groups[i].Count
		if start <= groupStart && groupStart < end && end < groupEnd {
			tail := ordered[end:groupEnd]
			remaining := make([]string, len(tail))
			for j := range tail {
				remaining[j] = tail[j].ID
			}
			groups[i].RemainingTaskIDs = remaining
			return
		}
		groupStart = groupEnd
	}
}

// sortTaskProjects orders the choices using pre-reorder creation-sorted matches.
func sortTaskProjects(
	projects []web.TaskProject,
	byProject map[string][]web.Task,
	projectSort web.ProjectSort,
	search string,
	rankProjectMatch bool,
) {
	slices.SortFunc(projects, func(a, b web.TaskProject) int {
		if rankProjectMatch {
			if order := comparePresence(projectMatchesSearch(a, search), projectMatchesSearch(b, search)); order != 0 {
				return order
			}
		}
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
}

// countTaskGroup counts matched parked work before the flat page is sliced.
func countTaskGroup(key string, cards []web.Task) web.TaskGroup {
	group := web.TaskGroup{
		Key:              key,
		Count:            len(cards),
		WaitingCount:     0,
		OnHoldCount:      0,
		RemainingTaskIDs: nil,
	}
	for i := range cards {
		switch cards[i].WorkStage.OrEmpty().Category {
		case workstage.CategoryWaiting:
			group.WaitingCount++
		case workstage.CategoryOnHold:
			group.OnHoldCount++
		case workstage.CategoryResearch, workstage.CategoryActive:
			// Non-parked categories contribute only to the overall group count.
		}
	}
	return group
}

// sortActiveTasks adds active-only stage order or a stable parked partition to creation order.
func sortActiveTasks(cards []web.Task, order web.TaskSort, parkedLast bool) {
	switch {
	case order == web.TaskSortStage:
		slices.SortFunc(cards, func(a, b web.Task) int {
			return cmp.Or(cmp.Compare(sidebarTier(a.WorkStage), sidebarTier(b.WorkStage)), compareCellCards(a, b))
		})
	case parkedLast:
		slices.SortStableFunc(cards, func(a, b web.Task) int {
			return comparePresence(
				!a.WorkStage.OrEmpty().Category.IsParked(),
				!b.WorkStage.OrEmpty().Category.IsParked(),
			)
		})
	}
}

// Sidebar stage tiers prioritize non-parked work independently of the board column order.
const (
	sidebarActive = iota
	sidebarResearch
	sidebarUnstaged
	sidebarWaiting
	sidebarOnHold
)

// sidebarTier is the navigation-specific priority, not the board's column order.
func sidebarTier(stage mo.Option[workstage.Stage]) int {
	switch stage.OrEmpty().Category {
	case workstage.CategoryActive:
		return sidebarActive
	case workstage.CategoryResearch:
		return sidebarResearch
	case workstage.CategoryWaiting:
		return sidebarWaiting
	case workstage.CategoryOnHold:
		return sidebarOnHold
	default:
		return sidebarUnstaged
	}
}

// compareCellCards makes board cells and the sidebar's category continuations identical.
func compareCellCards(a, b web.Task) int {
	return cmp.Or(cmp.Compare(a.WorkStage.OrEmpty().SortOrder, b.WorkStage.OrEmpty().SortOrder),
		compareTaskCreation(a.CreatedAt, a.ID, b.CreatedAt, b.ID))
}

// compareTaskCreation orders newest creation first, then descending ID.
func compareTaskCreation(a time.Time, aID string, b time.Time, bID string) int {
	return cmp.Or(b.Compare(a), cmp.Compare(bID, aID))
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

// matchesStageFilter applies an optional OR across stage IDs and the unstaged state.
func matchesStageFilter(assignment mo.Option[workstage.Stage], filter web.StageFilter) bool {
	if !filter.Active() {
		return true
	}
	if stage, assigned := assignment.Get(); assigned {
		return slices.Contains(filter.StageIDs, stage.ID)
	}
	return filter.IncludeUnstaged
}

// normalizeTaskSearch prepares the shared sidebar and board text search.
func normalizeTaskSearch(search mo.Option[string]) string {
	return strings.ToLower(strings.TrimSpace(search.OrEmpty()))
}

// projectMatchesSearch checks case-insensitive substring matches on project display name and path.
func projectMatchesSearch(project web.TaskProject, search string) bool {
	return strings.Contains(strings.ToLower(project.Name), search) ||
		strings.Contains(strings.ToLower(project.Path.OrEmpty()), search)
}

// chatMatchesSearch checks chat-specific metadata without matching project names, paths, or CWDs.
func chatMatchesSearch(card *web.Task, search string) bool {
	run := card.Workflow.OrEmpty()
	for _, value := range []string{
		card.Title, card.Configuration.OrEmpty(), card.Initiator.OrEmpty(),
		run.WorkflowID, run.StageID, run.Description.OrEmpty(), card.Worktree.OrEmpty().Branch.OrEmpty(),
	} {
		if strings.Contains(strings.ToLower(value), search) {
			return true
		}
	}
	return false
}

// matchesTask reports whether any searchable field on the task card contains the lowercased query.
func matchesTask(card *web.Task, search string) bool {
	if chatMatchesSearch(card, search) || projectMatchesSearch(card.Project, search) {
		return true
	}
	for _, value := range []string{card.CWD.OrEmpty(), card.PhysicalCWD.OrEmpty()} {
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
		MemoryExcluded: false,
		Key:            projectid.Key(row.GitCommonDir, row.PhysicalCWD),
		Name:           identity.Name,
		Path:           mo.EmptyableToOption(identity.Path),
		IsGit:          row.GitCommonDir != "",
		Registered:     false,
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
		WorkStage:        row.WorkStage,
		ActiveCount:      row.ActiveCount,
		CreatedAt:        row.CreatedAt,
		LatestActivityAt: row.LatestActivityAt,
		Workflow:         mo.TupleToOption(taskWorkflow(&current), ok),
	}
}

// activeBackground reads live telemetry only for the committed active task scope.
func (s *Service) activeBackground(taskID string, state mo.Option[chat.State]) mo.Option[chat.BackgroundProgress] {
	chatState, ok := state.Get()
	if !ok || !chatState.InFlight() || chatState.Stopping || chatState.Epoch <= 0 || chatState.Version.AttemptID <= 0 {
		return mo.None[chat.BackgroundProgress]()
	}
	return s.source.BackgroundProgress(taskID, chatState.Epoch, chatState.Version.AttemptID)
}

// activeStartupStatus reads ephemeral startup progress only while the managed chat is Starting.
func (s *Service) activeStartupStatus(taskID string, state mo.Option[chat.State]) mo.Option[string] {
	chatState, ok := state.Get()
	if !ok || chatState.Status != chat.Starting || chatState.Stopping || chatState.Epoch <= 0 {
		return mo.None[string]()
	}
	return s.source.StartupStatus(taskID, chatState.Epoch)
}

// overlayBackground applies active-turn live telemetry onto a task card.
func overlayBackground(card *web.Task, progress mo.Option[chat.BackgroundProgress]) {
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
func (s *Service) ListTaskOutcomes(ctx context.Context) (web.TaskOutcomes, error) {
	cut := s.source.OutcomesCut()
	rows, err := s.repo.ListOutcomeRows(ctx)
	if err != nil {
		return web.TaskOutcomes{}, err
	}
	return web.TaskOutcomes{
		Outcomes:    lo.Map(rows, func(row OutcomeRow, _ int) web.TaskOutcome { return web.TaskOutcome(row) }),
		OutcomesCut: cut.Format(),
	}, nil
}

// GetTask projects a consistent committed snapshot with the same version-checked fault overlay as Session.
func (s *Service) GetTask(ctx context.Context, query web.TaskQuery) (web.TaskSnapshot, error) {
	cut := s.source.FleetCut()
	faults := s.source.InspectLiveFaults()
	var record TaskRecord
	var page taskWindow
	var registry CheckoutRegistry
	var origins []CheckoutOrigin
	var outgoing taskOutgoingCut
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
		outgoing, err = readTaskOutgoing(ctx, read, query, record.Task.Chat)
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
	sessions := taskSessionSummaries(record.Sessions, faults)
	timeline := make([]web.TaskActivity, 0, len(page.rows))
	for i := range page.rows {
		row := &page.rows[i]
		s.prepareTaskActivityDisplay(query.ID, row.cwd, &row.activity)
		timeline = append(timeline, row.activity)
	}
	applyChatFault(&record.Task, s.source.ChatFaults())
	card, err := s.detailCheckout(ctx, &record.Task, registry, origins)
	if err != nil {
		return web.TaskSnapshot{}, err
	}
	progress := s.activeBackground(record.Task.ID, record.Task.Chat)
	overlayBackground(&card, progress)
	startupStatus := s.activeStartupStatus(record.Task.ID, record.Task.Chat)
	digest, err := computeTaskMetadataDigest(
		cut, record, progress, startupStatus, origins, sessions, card.Worktree.OrEmpty().Removed,
	)
	if err != nil {
		return web.TaskSnapshot{}, fmt.Errorf("hash task metadata: %w", err)
	}
	return web.TaskSnapshot{
		MetadataDigest:       formatTaskDigest(cut.BootID, digest),
		PendingOrigins:       projectPendingOrigins(outgoing.pendingOrigins),
		Steering:             projectSteering(record.Task.Chat.OrEmpty(), outgoing.steeringRevision, outgoing.steering),
		ReturnedAttemptID:    outgoing.returned,
		ResolvedAnchorCursor: page.resolvedAnchor,
		Chat:                 record.Task.Chat,
		StartupStatus:        startupStatus,
		Task:                 card,
		Cursor:               record.Task.Cursor,
		Sessions:             sessions,
		Workflows: lo.Map(
			record.Workflows,
			func(r RunRow, _ int) web.TaskWorkflow { return taskWorkflow(&r) },
		),
		Timeline:  timeline,
		Position:  page.position,
		HasBefore: page.hasBefore,
		HasAfter:  page.hasAfter,
	}, nil
}

// taskSessionSummaries projects the same live session view for both response and continuity checks.
func taskSessionSummaries(records []SessionRecord, faults map[string]delegation.View) []web.SessionSummary {
	sessions := make([]web.SessionSummary, len(records))
	for i := range records {
		sessions[i] = buildSessionSummary(&records[i], faults)
	}
	return sessions
}
