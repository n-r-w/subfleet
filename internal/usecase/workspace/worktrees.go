package workspace

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"

	"github.com/samber/mo"
	"golang.org/x/sync/errgroup"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// statusWorkers bounds per-project status inspection.
const statusWorkers = 4

// WorktreeView is the Workbench contract for this workspace operation.
type WorktreeView = web.WorktreeView

// ProjectWorktrees is the Workbench contract for this workspace operation.
type ProjectWorktrees = web.ProjectWorktrees

// ListAllWorktrees returns live ready choices without running any Git status commands.
func (s *Service) ListAllWorktrees(ctx context.Context) ([]WorktreeView, error) {
	trees, err := s.repo.ListAllReadyWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := s.repo.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]workspace.Project, len(projects))
	for i := range projects {
		byKey[projects[i].Key] = projects[i]
	}
	var result []WorktreeView
	for i := range trees {
		w := &trees[i]
		p, ok := byKey[w.ProjectKey]
		if !ok {
			continue
		}
		view, inspectErr := s.worktreeView(ctx, p, *w, false)
		if inspectErr != nil {
			return nil, inspectErr
		}
		if view.Checkout.MatchesLinked(w.Path, p.GitCommonDir) {
			result = append(result, view)
		}
	}
	return result, nil
}

// ListProjectWorktrees reads live checkout facts and optionally computes bounded Git previews.
func (s *Service) ListProjectWorktrees(ctx context.Context, key string, includeStatus bool) (ProjectWorktrees, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return ProjectWorktrees{}, err
	}
	main, err := s.observeMainCheckout(ctx, p)
	if err != nil {
		return ProjectWorktrees{}, err
	}
	result := ProjectWorktrees{
		Main: WorktreeView{
			Worktree:     mainCheckout(p),
			Checkout:     main,
			GitStatus:    mo.None[workspace.WorktreeGitStatus](),
			ChatCount:    0,
			RunningCount: 0,
		},
		Worktrees: nil,
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, key)
	if err != nil {
		return ProjectWorktrees{}, err
	}
	result.Worktrees, err = s.linkedViews(ctx, p, trees, includeStatus)
	if err != nil {
		return ProjectWorktrees{}, err
	}
	if countErr := s.countProjectCheckouts(ctx, p, &result); countErr != nil {
		return ProjectWorktrees{}, countErr
	}
	return result, nil
}

// mainCheckout supplies the canonical path without inventing a registered checkout identity.
func mainCheckout(p workspace.Project) workspace.Worktree {
	return workspace.Worktree{
		ID:                "",
		ProjectKey:        p.Key,
		Path:              p.RootPath,
		Ownership:         "",
		BaseRef:           mo.None[string](),
		LastKnownBranch:   mo.None[string](),
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       p.CreatedAtMs,
		UpdatedAtMs:       p.UpdatedAtMs,
		RemovedAtMs:       mo.None[int64](),
	}
}

// linkedViews fills views in registry order while limiting expensive status calls.
func (s *Service) linkedViews(
	ctx context.Context,
	p workspace.Project,
	trees []workspace.Worktree,
	withStatus bool,
) ([]WorktreeView, error) {
	var active []workspace.Worktree
	for i := range trees {
		w := &trees[i]
		if w.Status == workspace.WorktreeStatusReady || w.CleanupDiagnostic.IsSome() {
			active = append(active, *w)
		}
	}
	output := make([]WorktreeView, len(active))
	if !withStatus {
		for i := range active {
			view, err := s.worktreeView(ctx, p, active[i], false)
			if err != nil {
				return nil, err
			}
			output[i] = view
		}
		return output, nil
	}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(statusWorkers)
	for i := range active {
		group.Go(func() error {
			var err error
			output[i], err = s.worktreeView(ctx, p, active[i], true)
			return err
		})
	}
	return output, group.Wait()
}

// worktreeView reads HEAD and optionally the current removal preview.
func (s *Service) worktreeView(
	ctx context.Context,
	p workspace.Project,
	w workspace.Worktree,
	withStatus bool,
) (WorktreeView, error) {
	checkout, err := s.observeCheckout(ctx, w.Path)
	if err != nil {
		return WorktreeView{}, err
	}
	if !checkout.MatchesLinked(w.Path, p.GitCommonDir) {
		checkout = workspace.UnavailableCheckout()
	}
	view := checkoutView(w, checkout)
	if withStatus && !checkout.MissingOnDisk {
		status, statusErr := s.git.InspectWorktreeStatus(ctx, StatusParams{
			RepoRoot:     p.RootPath,
			WorktreePath: w.Path,
			BaseRef:      w.BaseRef,
		})
		if statusErr == nil {
			view.GitStatus = mo.Some(status)
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			return WorktreeView{}, ctxErr
		} else {
			slog.DebugContext(ctx, "inspect checkout status", "path", w.Path, "error", statusErr)
		}
	}
	return view, nil
}

// checkoutView builds the light view without status or navigation counts.
func checkoutView(w workspace.Worktree, checkout workspace.CheckoutInfo) WorktreeView {
	return WorktreeView{
		Worktree:     w,
		Checkout:     checkout,
		GitStatus:    mo.None[workspace.WorktreeGitStatus](),
		ChatCount:    0,
		RunningCount: 0,
	}
}

// countProjectCheckouts preserves durable bindings, using observed canonical roots only for unbound chats.
func (s *Service) countProjectCheckouts(ctx context.Context, p workspace.Project, result *ProjectWorktrees) error {
	chats, err := s.repo.ListProjectChats(ctx, p.Key)
	if err != nil {
		return err
	}
	views := make(map[string]*WorktreeView, len(result.Worktrees))
	trees := make([]workspace.Worktree, 0, len(result.Worktrees))
	for i := range result.Worktrees {
		view := &result.Worktrees[i]
		views[view.ID] = view
		trees = append(trees, view.Worktree)
	}
	index := workspace.NewCheckoutIndex(trees)
	checked := make(map[string]workspace.CheckoutInfo)
	for _, chat := range chats {
		var info workspace.CheckoutInfo
		if chat.WorktreeID.IsNone() && p.IsGit() {
			var inspectErr error
			info, inspectErr = s.chatCheckout(ctx, chat.PhysicalCWD, checked)
			if inspectErr != nil {
				return inspectErr
			}
		}
		association := index.Associate(p, chat.PhysicalCWD, chat.WorktreeID, info)
		view := views[association.Tree.OrEmpty().ID]
		if association.Main {
			view = &result.Main
		}
		if view == nil || (chat.WorktreeID.IsNone() && !association.Main && view.Checkout.MissingOnDisk) {
			continue
		}
		view.ChatCount++
		if chat.Running {
			view.RunningCount++
		}
	}
	return nil
}

// chatCheckout deduplicates checkout observations for legacy and externally registered roots.
func (s *Service) chatCheckout(
	ctx context.Context,
	path string,
	checked map[string]workspace.CheckoutInfo,
) (workspace.CheckoutInfo, error) {
	if info, ok := checked[path]; ok {
		return info, nil
	}
	info, err := s.observeCheckout(ctx, path)
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	checked[path] = info
	return info, nil
}

// observeMainCheckout isolates a missing or foreign Git main checkout from its sibling rows.
func (s *Service) observeMainCheckout(ctx context.Context, p workspace.Project) (workspace.CheckoutInfo, error) {
	if !p.IsGit() {
		return s.observeCheckout(ctx, p.RootPath)
	}
	info, err := s.inspectProjectMain(ctx, p)
	return checkoutObservation(ctx, p.RootPath, info, err)
}

// observeCheckout keeps a broken checkout from hiding sibling checkouts on reads.
func (s *Service) observeCheckout(
	ctx context.Context,
	path string,
) (workspace.CheckoutInfo, error) {
	info, err := s.git.InspectCheckout(ctx, path)
	return checkoutObservation(ctx, path, info, err)
}

// checkoutObservation preserves cancellation but treats per-checkout errors as unavailable facts.
func checkoutObservation(
	ctx context.Context,
	path string,
	info workspace.CheckoutInfo,
	err error,
) (workspace.CheckoutInfo, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return workspace.CheckoutInfo{}, ctxErr
	}
	if err == nil {
		return info, nil
	}
	slog.DebugContext(ctx, "inspect registered checkout", "path", path, "error", err)
	return workspace.UnavailableCheckout(), nil
}

// ValidateWorktreeForLaunch verifies project association, ready status, and a live physical working directory.
func (s *Service) ValidateWorktreeForLaunch(ctx context.Context, key, id, cwd string) (workspace.Worktree, error) {
	w, err := s.readyWorktree(ctx, key, id)
	if err != nil {
		return workspace.Worktree{}, err
	}
	if cwd == "" {
		cwd = w.Path
	}
	physical, err := s.dirs.ResolveWorkingDirectory(cwd)
	if errors.Is(err, fs.ErrNotExist) {
		return workspace.Worktree{}, workspace.ErrWorktreeRemoved
	}
	if err != nil {
		return workspace.Worktree{}, err
	}
	if originErr := s.validateWorktreeOrigin(ctx, w, physical, mo.None[string]()); originErr != nil {
		return workspace.Worktree{}, originErr
	}
	return w, nil
}

// readyWorktree checks the durable project association and availability before validating live identity.
func (s *Service) readyWorktree(ctx context.Context, key, id string) (workspace.Worktree, error) {
	w, err := s.repo.GetWorktree(ctx, id)
	if err != nil {
		return workspace.Worktree{}, err
	}
	if w.ProjectKey != key {
		return workspace.Worktree{}, workspace.ErrWorktreeNotFound
	}
	if w.Status == workspace.WorktreeStatusRemoved {
		return workspace.Worktree{}, workspace.ErrWorktreeRemoved
	}
	if w.Status != workspace.WorktreeStatusReady {
		return workspace.Worktree{}, workspace.ErrWorktreeBusy
	}
	return w, nil
}

// validateWorktreeOrigin checks membership and checkout identities for an already resolved physical directory.
func (s *Service) validateWorktreeOrigin(
	ctx context.Context,
	w workspace.Worktree,
	physical string,
	common mo.Option[string],
) error {
	if physical != w.Path && !workspace.IsStrictlyInside(physical, w.Path) {
		return workspace.ErrWorktreeNotFound
	}
	p, err := s.repo.GetProject(ctx, w.ProjectKey)
	if err != nil {
		return err
	}
	return s.verifyLinkedOrigin(ctx, p, w.Path, physical, common)
}

// verifyLinkedCheckout requires the registered path to remain a linked checkout of the same repository.
func (s *Service) verifyLinkedCheckout(ctx context.Context, p workspace.Project, path string) error {
	return s.verifyLinkedOrigin(ctx, p, path, path, mo.None[string]())
}

// verifyLinkedOrigin uses one observation to reject replaced roots, nested repositories, and stale member origins.
func (s *Service) verifyLinkedOrigin(
	ctx context.Context,
	p workspace.Project,
	root, cwd string,
	common mo.Option[string],
) error {
	checkout, err := s.git.InspectCheckout(ctx, cwd)
	if err != nil {
		return err
	}
	if !checkout.MatchesLinked(root, p.GitCommonDir) {
		return workspace.ErrWorktreeRemoved
	}
	return matchSessionGitIdentity(checkout, common)
}

// WorktreeRemovedForTask applies durable removal before checking the task's original physical directory.
func (s *Service) WorktreeRemovedForTask(ctx context.Context, id string) (bool, error) {
	checkout, err := s.repo.TaskCheckout(ctx, id)
	if err != nil || checkout.Removed || checkout.PhysicalCWD == "" {
		return checkout.Removed, err
	}
	if worktreeID, bound := checkout.WorktreeID.Get(); bound {
		_, err = s.ValidateWorktreeForLaunch(ctx, checkout.ProjectKey, worktreeID, checkout.PhysicalCWD)
		if errors.Is(err, workspace.ErrWorktreeRemoved) || errors.Is(err, workspace.ErrWorktreeNotFound) {
			return true, nil
		}
		return false, err
	}
	physical, err := s.dirs.ResolveWorkingDirectory(checkout.PhysicalCWD)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return err == nil && physical != checkout.PhysicalCWD, err
}

// ResolveCheckoutBinding finds the recorded base of the selected live checkout.
func (s *Service) ResolveCheckoutBinding(
	ctx context.Context, checkout workspace.CheckoutInfo,
) (projectKey, worktreeBaseRef mo.Option[string], err error) {
	if checkout.Root == "" || checkout.MissingOnDisk || checkout.Bare {
		return mo.None[string](), mo.None[string](), nil
	}
	key := projectid.Key(checkout.GitCommonDir.OrEmpty(), checkout.Root)
	projectKey = mo.Some(key)
	if !checkout.IsLinked {
		return projectKey, mo.None[string](), nil
	}
	project, err := s.repo.GetProject(ctx, key)
	if errors.Is(err, workspace.ErrProjectNotFound) {
		return projectKey, mo.None[string](), nil
	}
	if err != nil {
		return projectKey, mo.None[string](), err
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, key)
	if err != nil {
		return projectKey, mo.None[string](), err
	}
	// Passing no durable ID makes the live root and Git metadata the sole match criteria.
	binding := workspace.NewCheckoutIndex(trees).Associate(project, checkout.Root, mo.None[string](), checkout)
	return projectKey, binding.Tree.OrEmpty().BaseRef, nil
}
