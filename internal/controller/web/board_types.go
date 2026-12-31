package web

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// BoardQuery selects and bounds a board read independently of the sidebar.
type BoardQuery struct {
	// Search optionally matches text on the task card.
	Search mo.Option[string]
	// Project restricts lanes and counts to the focused project when present.
	Project mo.Option[string]
	// GroupFilter restricts lanes, counts, and project choices by assigned project groups.
	GroupFilter projectgroup.Filter
	// ProjectSort selects the lane and project-choice ordering.
	ProjectSort ProjectSort
	// IncludeUnstaged includes the unstaged cell and unstaged-only lanes.
	IncludeUnstaged bool
	// CellLimit optionally bounds cards returned per cell; when absent, overview or focused defaults apply.
	CellLimit mo.Option[int]
	// LaneLimit bounds the number of lanes returned.
	LaneLimit int
	// LaneOffset skips included lanes.
	LaneOffset int
}

// BoardCategoryCounts contains complete match counts, including hidden unstaged tasks.
type BoardCategoryCounts struct {
	// Staged counts tasks by fixed work-stage category.
	Staged map[workstage.Category]int
	// Unstaged counts tasks without an assignment.
	Unstaged int
}

// BoardCell is the first page of cards in one lane and category.
type BoardCell struct {
	// Tasks holds cards in continuation order.
	Tasks []Task
	// Total is the count before slicing.
	Total int
	// HasMore indicates additional cards in the same cell.
	HasMore bool
}

// BoardLane is the bounded set of cells for one active project.
type BoardLane struct {
	// Project identifies the swimlane.
	Project TaskProject
	// Counts contains all matching tasks in the project.
	Counts BoardCategoryCounts
	// Staged contains a cell for each canonical category.
	Staged map[workstage.Category]BoardCell
	// Unstaged is absent when the query hides that column.
	Unstaged mo.Option[BoardCell]
}

// BoardView contains the active task overview and independent project choices.
type BoardView struct {
	// HomePath lets clients abbreviate host paths.
	HomePath mo.Option[string]
	// Counts includes all matching tasks in scope, even those not shown.
	Counts BoardCategoryCounts
	// Projects lists matching active projects and the focused registration when available.
	Projects []TaskProject
	// Lanes holds the requested page of included swimlanes.
	Lanes []BoardLane
	// TotalLanes counts included lanes before slicing.
	TotalLanes int
	// HasMoreLanes reports whether another lane page exists.
	HasMoreLanes bool
}
