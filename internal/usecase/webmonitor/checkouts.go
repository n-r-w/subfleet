package webmonitor

import (
	"context"
	"log/slog"
	"slices"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// checkoutProjection joins durable registry facts with request-local observations.
type checkoutProjection struct {
	projects map[string]workspace.Project      // Registry metadata keyed by canonical project ID.
	observed map[string]workspace.CheckoutInfo // Liveness and checkout identity keyed by original working directory.
	index    workspace.CheckoutIndex           // Shared association rule for durable and observed ownership.
	visible  map[string]bool                   // Persisted projects visible without task membership.
}

// navigationSnapshot bundles unfiltered task rows, cards, checkout associations, and group memberships.
type navigationSnapshot struct {
	rows        []TaskRow           // Fault-adjusted task rows aligned with cards by index.
	cards       []web.Task          // Unfiltered navigation cards in creation order.
	keys        []checkoutKey       // Checkout identity aligned with cards by index.
	checkouts   checkoutProjection  // Registry and observed checkout metadata.
	memberships map[string][]string // Sorted project group IDs keyed by canonical project key.
}

// loadNavigation shares the read snapshot, checkout inspection, and creation baseline for list and board.
func (s *Service) loadNavigation(ctx context.Context) (navigationSnapshot, error) {
	navigation, err := s.repo.ListTaskRows(ctx, buildFaultOverrides(s.source.InspectLiveFaults()))
	if err != nil {
		return navigationSnapshot{}, err
	}
	rows := navigation.Tasks
	paths := lo.Map(rows, func(row TaskRow, _ int) string { return row.PhysicalCWD })
	checkouts, err := s.inspectCheckouts(ctx, navigation.Registry, paths)
	if err != nil {
		return navigationSnapshot{}, err
	}
	slices.SortFunc(rows, func(a, b TaskRow) int {
		return compareTaskCreation(a.CreatedAt, a.ID, b.CreatedAt, b.ID)
	})
	cards, keys := navigationCards(rows, s.source.ChatFaults(), checkouts)
	for i := range cards {
		overlayBackground(&cards[i], s.activeBackground(cards[i].ID, rows[i].Chat))
	}
	return navigationSnapshot{
		rows:        rows,
		cards:       cards,
		keys:        keys,
		checkouts:   checkouts,
		memberships: navigation.GroupMemberships,
	}, nil
}

// inspectCheckouts probes exact working directories and registered paths after the SQLite snapshot closes.
func (s *Service) inspectCheckouts(
	ctx context.Context, registry CheckoutRegistry, paths []string,
) (checkoutProjection, error) {
	p := checkoutProjection{
		projects: make(map[string]workspace.Project),
		observed: make(map[string]workspace.CheckoutInfo),
		index:    workspace.NewCheckoutIndex(registry.Worktrees),
		visible:  make(map[string]bool),
	}
	seen := make(map[string]bool)
	var unique []string
	addPath := func(path string) {
		if path != "" && !seen[path] {
			seen[path] = true
			unique = append(unique, path)
		}
	}
	for _, path := range paths {
		addPath(path)
	}
	for i := range registry.Projects {
		project := &registry.Projects[i]
		p.projects[project.Key] = *project
		p.visible[project.Key] = project.Explicit || project.SetupScript.IsSome()
		addPath(project.RootPath)
	}
	for i := range registry.Worktrees {
		tree := &registry.Worktrees[i]
		if tree.Status == workspace.WorktreeStatusReady {
			addPath(tree.Path)
		}
	}
	if len(unique) != 0 {
		observed, err := s.checkouts.InspectCheckouts(ctx, unique)
		if err != nil {
			return checkoutProjection{}, err
		}
		for i, path := range unique {
			p.observed[path] = observed[i]
		}
	}
	for i := range registry.Worktrees {
		tree := &registry.Worktrees[i]
		project := p.projects[tree.ProjectKey]
		if tree.Status == workspace.WorktreeStatusReady &&
			p.observed[tree.Path].MatchesLinked(tree.Path, project.GitCommonDir) {
			p.visible[tree.ProjectKey] = true
		}
	}
	return p, nil
}

// project resolves persisted metadata before falling back to the existing navigation identity.
func (p checkoutProjection) project(row *TaskRow) (workspace.Project, bool) {
	key := projectid.Key(row.GitCommonDir, row.PhysicalCWD)
	if registry, ok := p.projects[key]; ok {
		return registry, true
	}
	identity := projectid.Identity(row.GitCommonDir, row.PhysicalCWD)
	return workspace.Project{
		MemoryExcluded: false,
		Key:            key,
		Name:           identity.Name,
		RootPath:       identity.Path,
		GitCommonDir:   mo.EmptyableToOption(row.GitCommonDir),
		Explicit:       false,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    0,
		UpdatedAtMs:    0,
	}, false
}

// taskProject maps the canonical project and its registration state to navigation metadata.
func taskProject(p workspace.Project, registered bool) web.TaskProject {
	return web.TaskProject{
		Key:            p.Key,
		Name:           p.Label(),
		Path:           mo.EmptyableToOption(p.RootPath),
		IsGit:          p.IsGit(),
		Registered:     registered,
		MemoryExcluded: p.MemoryExcluded,
	}
}

// checkoutKey groups origins by their project and checkout, not by their working subdirectory.
type checkoutKey struct {
	project string // Project identity.
	id      string // Durable or observed registration, if any.
	path    string // Unregistered checkout root, including the main checkout.
	main    bool   // Whether the association matches the main checkout.
}

// taskCheckout maps an association to display facts and keeps the same identity for counts and filtering.
func (p checkoutProjection) taskCheckout(project workspace.Project, origin CheckoutOrigin) (
	web.TaskWorktree, workspace.Association, checkoutKey,
) {
	observed := p.observed[origin.PhysicalCWD]
	association := p.index.Associate(project, origin.PhysicalCWD, origin.WorktreeID, observed)
	result := web.TaskWorktree{
		ID:             origin.WorktreeID,
		Path:           p.checkoutDisplayPath(project.RootPath, origin.PhysicalCWD, observed, association.Main),
		Branch:         observed.Branch,
		IsLinked:       association.Linked,
		Ownership:      mo.None[workspace.Ownership](),
		ChatCount:      0,
		Removed:        observed.MissingOnDisk,
		BranchExists:   observed.Branch.IsSome(),
		BranchOccupied: false,
	}
	if tree, found := association.Tree.Get(); found {
		result.ID, result.Path, result.Ownership = mo.Some(tree.ID), tree.Path, mo.Some(tree.Ownership)
		result.Removed = result.Removed || tree.Status == workspace.WorktreeStatusRemoved ||
			!observed.MatchesLinked(tree.Path, project.GitCommonDir)
		if result.Removed {
			result.Branch, result.BranchExists = tree.LastKnownBranch, false
		}
	}
	key := checkoutKey{
		project: project.Key,
		id:      result.ID.OrEmpty(),
		path:    result.Path,
		main:    association.Main,
	}
	switch {
	case key.id != "":
		key.path = ""
	case association.Main:
		key.path = project.RootPath
	}
	return result, association, key
}

// checkoutDisplayPath distinguishes a missing subdirectory from a missing main checkout.
func (p checkoutProjection) checkoutDisplayPath(
	mainPath, cwd string,
	observed workspace.CheckoutInfo,
	main bool,
) string {
	if main {
		root, known := p.observed[mainPath]
		if observed.MissingOnDisk && known && !root.MissingOnDisk {
			return cwd
		}
		return mainPath
	}
	if observed.Root != "" {
		return observed.Root
	}
	return cwd
}

// navigationCards calculates unfiltered counts before sidebar filtering and pagination.
func navigationCards(rows []TaskRow, faults map[string]chat.State, projection checkoutProjection) (
	[]web.Task, []checkoutKey,
) {
	cards := make([]web.Task, len(rows))
	keys := make([]checkoutKey, len(rows))
	counts := make(map[checkoutKey]int)
	for i := range rows {
		row := &rows[i]
		applyChatFault(row, faults)
		cards[i] = taskCard(row)
		project, registered := projection.project(row)
		cards[i].Project = taskProject(project, registered)
		if row.PhysicalCWD != "" {
			worktree, _, key := projection.taskCheckout(project, CheckoutOrigin{
				PhysicalCWD: row.PhysicalCWD,
				WorktreeID:  row.WorktreeID,
			})
			cards[i].Worktree = mo.Some(worktree)
			keys[i] = key
			counts[key]++
		}
	}
	for i := range cards {
		if tree, ok := cards[i].Worktree.Get(); ok {
			tree.ChatCount = counts[keys[i]]
			cards[i].Worktree = mo.Some(tree)
		}
	}
	return cards, keys
}

// emptyProjects adds group-eligible visible registrations to project choices and sidebar sections.
func emptyProjects(
	projection checkoutProjection,
	memberships map[string][]string,
	query web.TasksQuery,
	search string,
	mode web.TaskSearchMode,
	active map[string]bool,
	projects map[string]web.TaskProject,
) map[string]bool {
	empty := make(map[string]bool)
	if query.Archived {
		return empty
	}
	for key, visible := range projection.visible {
		if !visible || !query.GroupFilter.Matches(memberships[key]) {
			continue
		}
		tp := taskProject(projection.projects[key], true)
		projects[key] = tp
		if query.Project.OrElse(key) != key {
			continue
		}
		if query.Project.IsNone() {
			switch mode {
			case web.TaskSearchChats:
				continue
			case web.TaskSearchProjects:
				empty[key] = search == "" || projectMatchesSearch(tp, search)
				continue
			case web.TaskSearchAll:
				// Zero-chat project inclusion in All mode follows standard stage-free rules below.
			}
		}
		if active[key] || query.StageFilter.Active() {
			continue
		}
		empty[key] = search == "" || projectMatchesSearch(tp, search)
	}
	return empty
}

// detailCheckout projects the selected task from the same associations used in the sidebar.
func (s *Service) detailCheckout(
	ctx context.Context, row *TaskRow, registry CheckoutRegistry, origins []CheckoutOrigin,
) (web.Task, error) {
	card := taskCard(row)
	if row.PhysicalCWD == "" {
		return card, nil
	}
	paths := make([]string, 0, len(origins)+1)
	paths = append(paths, row.PhysicalCWD)
	for _, origin := range origins {
		paths = append(paths, origin.PhysicalCWD)
	}
	projection, err := s.inspectCheckouts(ctx, registry, paths)
	if err != nil {
		return web.Task{}, err
	}
	project, registered := projection.project(row)
	tree, association, key := projection.taskCheckout(project, CheckoutOrigin{
		PhysicalCWD: row.PhysicalCWD,
		WorktreeID:  row.WorktreeID,
	})
	for _, origin := range origins {
		if _, _, other := projection.taskCheckout(project, origin); other == key {
			tree.ChatCount++
		}
	}
	s.observeTaskBranch(ctx, project, association, &tree)
	card.Project, card.Worktree = taskProject(project, registered), mo.Some(tree)
	return card, nil
}

// observeTaskBranch refreshes recovery flags and persists an observed live branch outside the reader.
func (s *Service) observeTaskBranch(
	ctx context.Context, project workspace.Project, association workspace.Association, task *web.TaskWorktree,
) {
	branch := task.Branch.OrEmpty()
	if branch == "" {
		return
	}
	if task.Removed {
		if common, ok := project.GitCommonDir.Get(); ok {
			state, err := s.checkouts.BranchAvailability(ctx, common, branch)
			if err != nil {
				slog.DebugContext(ctx, "observe removed checkout branch", "path", task.Path, "error", err)
				return
			}
			task.BranchExists, task.BranchOccupied = state.Exists, state.Occupied
		}
		return
	}
	tree, ok := association.Tree.Get()
	if ok && tree.Status == workspace.WorktreeStatusReady && tree.LastKnownBranch != task.Branch {
		if err := s.branches.UpdateLastKnownBranch(ctx, tree.ID, branch); err != nil {
			slog.WarnContext(ctx, "record live checkout branch", "worktree", tree.ID, "error", err)
		}
	}
}
