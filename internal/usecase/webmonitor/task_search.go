package webmonitor

import (
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// filterTaskCandidates applies Archive, focused Board continuation, or sidebar search-mode predicates.
func filterTaskCandidates(
	candidates []web.Task,
	query web.TasksQuery,
	search string,
) []web.Task {
	// Archive and Board focused continuation always use the exact per-card matchesTask predicate.
	if query.Archived || query.Project.IsSome() {
		return filterPerCardTasks(candidates, query, search)
	}
	stageEligible := filterMatchingTasks(candidates, func(card *web.Task) bool {
		return matchesStageFilter(card.WorkStage, query.StageFilter)
	})
	if search == "" {
		return stageEligible
	}
	switch query.SearchMode {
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
	return filterMatchingTasks(candidates, func(card *web.Task) bool {
		if query.Project.IsSome() && query.Project.OrEmpty() != card.Project.Key {
			return false
		}
		if !matchesStageFilter(card.WorkStage, query.StageFilter) {
			return false
		}
		return search == "" || matchesTask(card, search)
	})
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
