package webmonitor

import (
	"context"
	"slices"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// unassignedCategory groups tasks with no assignment without introducing a catalog category.
const unassignedCategory workstage.Category = ""

// Default per-cell card limits for overview and focused board views.
const (
	defaultBoardCellLimit   = 20
	defaultFocusedCellLimit = 100
)

// GetBoard returns a bounded overview of matching active tasks.
func (s *Service) GetBoard(ctx context.Context, query web.BoardQuery) (web.BoardView, error) {
	nav, err := s.loadNavigation(ctx)
	if err != nil {
		return web.BoardView{}, err
	}
	cards, checkouts, memberships := nav.cards, nav.checkouts, nav.memberships
	search := normalizeTaskSearch(query.Search)
	focus := query.Project.OrEmpty()
	if focus != "" && !query.GroupFilter.Matches(memberships[focus]) {
		// Drop an out-of-scope focus immediately so filtered swimlanes and totals render without error.
		focus = ""
		query.Project = mo.None[string]()
	}
	cellLimit := query.CellLimit.OrElse(defaultBoardCellLimit)
	if query.CellLimit.IsNone() && focus != "" {
		cellLimit = defaultFocusedCellLimit
	}
	projects := make(map[string]web.TaskProject)
	byProject := make(map[string][]web.Task)
	if project, registered := checkouts.projects[focus]; focus != "" && registered {
		projects[focus] = taskProject(project, true)
	}
	for i := range cards {
		card := &cards[i]
		if card.ArchivedAt.IsSome() || !query.GroupFilter.Matches(memberships[card.Project.Key]) {
			continue
		}
		key := card.Project.Key
		if matchesTask(card, search) {
			byProject[key] = append(byProject[key], *card)
			projects[key] = card.Project
		} else if key == focus {
			projects[key] = card.Project
		}
	}
	choices := lo.Values(projects)
	sortTaskProjects(choices, byProject, query.ProjectSort, "", false)
	lanes, counts, total := boardLanes(choices, byProject, query, cellLimit)
	return web.BoardView{
		HomePath:     mo.EmptyableToOption(s.homeDir),
		Counts:       counts,
		Projects:     choices,
		Lanes:        lanes,
		TotalLanes:   total,
		HasMoreLanes: total-min(query.LaneOffset, total) > len(lanes),
	}, nil
}

// boardLanes counts all matches before column hiding, and projects only the requested lane page.
func boardLanes(projects []web.TaskProject, matches map[string][]web.Task, query web.BoardQuery, cellLimit int) (
	[]web.BoardLane, web.BoardCategoryCounts, int,
) {
	lanes := make([]web.BoardLane, 0, min(query.LaneLimit, len(projects)))
	counts := web.BoardCategoryCounts{
		Staged:   make(map[workstage.Category]int),
		Unstaged: 0,
	}
	var total int
	for _, project := range projects {
		cards := matches[project.Key]
		if len(cards) == 0 || query.Project.OrElse(project.Key) != project.Key {
			continue
		}
		laneCounts := countBoardCards(cards)
		for category, n := range laneCounts.Staged {
			counts.Staged[category] += n
		}
		counts.Unstaged += laneCounts.Unstaged
		if !query.IncludeUnstaged && laneCounts.Unstaged == len(cards) {
			continue
		}
		if total >= query.LaneOffset && len(lanes) < query.LaneLimit {
			lanes = append(lanes, boardLane(project, laneCounts, cards, query, cellLimit))
		}
		total++
	}
	return lanes, counts, total
}

// countBoardCards computes unsliced totals for one project.
func countBoardCards(cards []web.Task) web.BoardCategoryCounts {
	counts := web.BoardCategoryCounts{
		Staged:   make(map[workstage.Category]int),
		Unstaged: 0,
	}
	for i := range cards {
		if stage, ok := cards[i].WorkStage.Get(); ok {
			counts.Staged[stage.Category]++
		} else {
			counts.Unstaged++
		}
	}
	return counts
}

// boardLane projects the fixed category cells and an optional unstaged cell.
func boardLane(
	project web.TaskProject,
	counts web.BoardCategoryCounts,
	cards []web.Task,
	query web.BoardQuery,
	cellLimit int,
) web.BoardLane {
	cells := lo.GroupBy(cards, func(task web.Task) workstage.Category { return task.WorkStage.OrEmpty().Category })
	categories := workstage.AllCategories()
	staged := make(map[workstage.Category]web.BoardCell, len(categories))
	for _, category := range categories {
		staged[category] = boardCell(cells[category], cellLimit)
	}
	unstaged := mo.None[web.BoardCell]()
	if query.IncludeUnstaged {
		unstaged = mo.Some(boardCell(cells[unassignedCategory], cellLimit))
	}
	return web.BoardLane{
		Project:  project,
		Counts:   counts,
		Staged:   staged,
		Unstaged: unstaged,
	}
}

// boardCell orders matches like a sidebar category continuation before slicing.
func boardCell(cards []web.Task, limit int) web.BoardCell {
	slices.SortFunc(cards, compareCellCards)
	return web.BoardCell{
		Tasks:   cards[:min(limit, len(cards))],
		Total:   len(cards),
		HasMore: len(cards) > limit,
	}
}
