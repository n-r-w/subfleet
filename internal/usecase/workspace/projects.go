package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// ProjectSummary is the Workbench contract for this workspace operation.
type ProjectSummary = web.ProjectSummary

// ListProjects reads project and live checkout counts without running Git status.
func (s *Service) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	projects, err := s.repo.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	worktrees, err := s.ListAllWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	chats, err := s.repo.ListProjectChats(ctx, "")
	if err != nil {
		return nil, err
	}
	summaries := make([]ProjectSummary, len(projects))
	index := make(map[string]int, len(projects))
	for i := range projects {
		p := &projects[i]
		summaries[i] = ProjectSummary{
			Project:        *p,
			Registered:     true,
			ActiveChats:    0,
			ArchivedChats:  0,
			ReadyWorktrees: 0,
			GroupIDs:       nil,
		}
		index[p.Key] = i
	}
	for j := range worktrees {
		if i, ok := index[worktrees[j].ProjectKey]; ok {
			summaries[i].ReadyWorktrees++
		}
	}
	for _, chat := range chats {
		if i, ok := index[chat.ProjectKey]; ok {
			countProjectChat(&summaries[i], chat)
		}
	}
	return summaries, nil
}

// countProjectChat partitions project counts by archive status.
func countProjectChat(p *ProjectSummary, chat ProjectChat) {
	if chat.Archived {
		p.ArchivedChats++
	} else {
		p.ActiveChats++
	}
}

// GetProject reads detail, group memberships, and counts for the selected registered or active project.
func (s *Service) GetProject(ctx context.Context, key string) (ProjectSummary, error) {
	p, groupIDs, registered, err := s.resolveProjectWithGroups(ctx, key)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary, err := s.projectSummary(ctx, p, registered)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary.GroupIDs = groupIDs
	return summary, nil
}

// projectSummary gathers counts for one workspace without unnecessary checkout probes.
func (s *Service) projectSummary(ctx context.Context, p workspace.Project, registered bool) (ProjectSummary, error) {
	result := ProjectSummary{
		Project:        p,
		Registered:     registered,
		ActiveChats:    0,
		ArchivedChats:  0,
		ReadyWorktrees: 0,
		GroupIDs:       nil,
	}
	trees, err := s.repo.ListProjectWorktrees(ctx, p.Key)
	if err != nil {
		return ProjectSummary{}, err
	}
	for i := range trees {
		tree := &trees[i]
		if tree.Status != workspace.WorktreeStatusReady {
			continue
		}
		checkout, inspectErr := s.observeCheckout(ctx, tree.Path)
		if inspectErr != nil {
			return ProjectSummary{}, inspectErr
		}
		if checkout.MatchesLinked(tree.Path, p.GitCommonDir) {
			result.ReadyWorktrees++
		}
	}
	chats, err := s.repo.ListProjectChats(ctx, p.Key)
	if err != nil {
		return ProjectSummary{}, err
	}
	for _, chat := range chats {
		countProjectChat(&result, chat)
	}
	return result, nil
}

// InspectPath resolves a folder and reads registry data without ever writing it.
func (s *Service) InspectPath(ctx context.Context, path string) (ProjectSummary, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return ProjectSummary{}, err
	}
	saved, err := s.repo.GetProject(ctx, p.Key)
	if err == nil {
		return s.projectSummary(ctx, saved, true)
	}
	if !errors.Is(err, workspace.ErrProjectNotFound) {
		return ProjectSummary{}, err
	}
	return s.projectSummary(ctx, p, false)
}

// AddProject explicitly registers the canonical main checkout or plain directory with optional groups.
func (s *Service) AddProject(ctx context.Context, path, displayName string, groupIDs []string) (ProjectSummary, error) {
	normalized, err := projectgroup.NormalizeIDs(groupIDs)
	if err != nil {
		return ProjectSummary{}, err
	}
	project, err := s.registerProject(ctx, path, displayName, normalized, false)
	if err == nil {
		s.live.NotifyWorkspaceChanged()
	}
	return project, err
}

// registerProject persists an explicit registration; the caller signals after its result is ready.
func (s *Service) registerProject(
	ctx context.Context,
	path, displayName string,
	groupIDs []string,
	ignoreMissingGroups bool,
) (ProjectSummary, error) {
	p, err := s.resolvePath(ctx, path)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary, err := s.projectSummary(ctx, p, true)
	if err != nil {
		return ProjectSummary{}, err
	}
	p.DisplayName = mo.EmptyableToOption(strings.TrimSpace(displayName))
	saved, committedGroups, err := s.repo.UpsertExplicitProject(ctx, p, groupIDs, ignoreMissingGroups)
	if duplicate, ok := errors.AsType[*workspace.ProjectAlreadyExistsError](err); ok {
		summary.Project = duplicate.Project
		return summary, err
	}
	if err != nil {
		return ProjectSummary{}, err
	}
	summary.Project = saved
	summary.GroupIDs = committedGroups
	return summary, nil
}

// UpdateProjectGeneral atomically changes a project's label, group memberships, or both.
func (s *Service) UpdateProjectGeneral(
	ctx context.Context,
	key string,
	req web.UpdateProjectGeneralRequest,
) (ProjectSummary, error) {
	if req.DisplayName.IsNone() && req.GroupIDs.IsNone() {
		return ProjectSummary{}, fmt.Errorf("%w: display_name or group_ids is required", workspace.ErrInvalidRequest)
	}
	groupIDs := mo.None[[]string]()
	if rawIDs, ok := req.GroupIDs.Get(); ok {
		normalized, err := projectgroup.NormalizeIDs(rawIDs)
		if err != nil {
			return ProjectSummary{}, err
		}
		groupIDs = mo.Some(normalized)
	}
	p, err := s.resolveProject(ctx, key)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary, err := s.projectSummary(ctx, p, true)
	if err != nil {
		return ProjectSummary{}, err
	}
	saved, committedGroups, err := s.repo.UpdateProjectGeneral(ctx, p, req.DisplayName, groupIDs)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary.Project = saved
	summary.GroupIDs = committedGroups
	s.live.NotifyWorkspaceChanged()
	return summary, nil
}

// UpdateSetupScript registers an active Git project and changes its optional multiline script.
func (s *Service) UpdateSetupScript(ctx context.Context, key, script string) (ProjectSummary, error) {
	p, err := s.resolveProject(ctx, key)
	if err != nil {
		return ProjectSummary{}, err
	}
	if !p.IsGit() {
		return ProjectSummary{}, workspace.ErrNotGitProject
	}
	summary, err := s.projectSummary(ctx, p, true)
	if err != nil {
		return ProjectSummary{}, err
	}
	saved, committedGroups, err := s.repo.UpdateSetupScript(
		ctx,
		p,
		mo.TupleToOption(script, strings.TrimSpace(script) != ""),
	)
	if err != nil {
		return ProjectSummary{}, err
	}
	summary.Project = saved
	summary.GroupIDs = committedGroups
	s.live.NotifyWorkspaceChanged()
	return summary, nil
}

// resolveProjectWithGroups reads a saved registration with its group memberships or falls back to an observed origin.
func (s *Service) resolveProjectWithGroups(
	ctx context.Context,
	key string,
) (project workspace.Project, groupIDs []string, registered bool, err error) {
	project, groupIDs, err = s.repo.GetProjectWithGroups(ctx, key)
	if !errors.Is(err, workspace.ErrProjectNotFound) {
		return project, groupIDs, err == nil, err
	}
	project, err = s.resolveObservedProject(ctx, key)
	if err != nil {
		return workspace.Project{}, nil, false, err
	}
	return project, []string{}, false, nil
}

// resolveProject reads a saved registration or canonicalizes a currently visible navigation origin.
func (s *Service) resolveProject(ctx context.Context, key string) (workspace.Project, error) {
	p, _, err := s.resolveProjectRegistration(ctx, key)
	return p, err
}

// resolveProjectRegistration distinguishes stored projects from navigation-only origins.
func (s *Service) resolveProjectRegistration(ctx context.Context, key string) (workspace.Project, bool, error) {
	p, err := s.repo.GetProject(ctx, key)
	if !errors.Is(err, workspace.ErrProjectNotFound) {
		return p, err == nil, err
	}
	p, err = s.resolveObservedProject(ctx, key)
	return p, false, err
}

// resolveObservedProject canonicalizes a visible navigation origin matching key.
func (s *Service) resolveObservedProject(ctx context.Context, key string) (workspace.Project, error) {
	origin, err := s.repo.FindProjectOrigin(ctx, key)
	if err != nil {
		return workspace.Project{}, err
	}
	p, err := s.resolvePath(ctx, origin.PhysicalCWD)
	if err == nil && p.Key != key {
		return workspace.Project{}, workspace.ErrProjectNotFound
	}
	return p, err
}

// LaunchProject resolves the canonical project to register atomically with a managed chat.
func (s *Service) LaunchProject(ctx context.Context, path string) (workspace.Project, error) {
	return s.resolvePath(ctx, path)
}

// ExplicitProjectKeys indexes explicitly registered projects by both repository and directory identity.
func (s *Service) ExplicitProjectKeys(ctx context.Context) (map[string]struct{}, error) {
	projects, err := s.repo.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]struct{})
	for i := range projects {
		p := &projects[i]
		if p.Explicit {
			keys[p.Key] = struct{}{}
			keys[projectid.Key("", p.RootPath)] = struct{}{}
		}
	}
	return keys, nil
}

// resolvePath canonicalizes project identity and rejects bare repositories.
func (s *Service) resolvePath(ctx context.Context, path string) (workspace.Project, error) {
	if !filepath.IsAbs(path) {
		return workspace.Project{}, fmt.Errorf("%w: project path must be absolute", workspace.ErrInvalidRequest)
	}
	dir, err := s.dirs.ResolveWorkingDirectory(path)
	if err != nil {
		return workspace.Project{}, err
	}
	gitDir, err := s.dirs.ResolveGitCommonDir(ctx, dir)
	if err != nil {
		return workspace.Project{}, err
	}
	if gitDir.IsSome() {
		main, resolveErr := s.git.ResolveMainCheckout(ctx, dir)
		if errors.Is(resolveErr, workspace.ErrMainCheckoutUnknown) {
			return s.findVerifiedMain(ctx, gitDir.OrEmpty(), resolveErr)
		}
		if resolveErr != nil {
			return workspace.Project{}, resolveErr
		}
		return s.newProject(main.GitCommonDir, main.RootPath, main.Name), nil
	}
	return s.newProject("", dir, projectid.Identity("", dir).Name), nil
}

// findVerifiedMain recovers the registered main root only for a repository whose linked checkout cannot report it.
func (s *Service) findVerifiedMain(ctx context.Context, common string, cause error) (workspace.Project, error) {
	p, err := s.repo.GetProject(ctx, projectid.Key(common, ""))
	if err != nil {
		return workspace.Project{}, errors.Join(cause, err)
	}
	if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
		return workspace.Project{}, errors.Join(cause, verifyErr)
	}
	return p, nil
}

// verifyProjectMain prevents repository operations through a moved or repointed registered main path.
func (s *Service) verifyProjectMain(ctx context.Context, p workspace.Project) error {
	_, err := s.inspectProjectMain(ctx, p)
	return err
}

// inspectProjectMain returns checkout facts only when they identify the registered Git main checkout.
func (s *Service) inspectProjectMain(ctx context.Context, p workspace.Project) (workspace.CheckoutInfo, error) {
	observed, err := s.git.InspectCheckout(ctx, p.RootPath)
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	if !observed.MatchesMain(p.RootPath, p.GitCommonDir.OrEmpty()) {
		return workspace.CheckoutInfo{}, fmt.Errorf(
			"%w: registered main checkout %q no longer identifies the project",
			workspace.ErrProjectNotFound,
			p.RootPath,
		)
	}
	return observed, nil
}

// newProject assigns a stable identity from canonical paths.
func (s *Service) newProject(common, root, name string) workspace.Project {
	now := s.options.Now().UnixMilli()
	return workspace.Project{
		MemoryExcluded: false,
		Key:            projectid.Key(common, root),
		Name:           name,
		RootPath:       root,
		GitCommonDir:   mo.EmptyableToOption(common),
		Explicit:       false,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    now,
		UpdatedAtMs:    now,
	}
}

// BackfillProject records a project and the provenance of its checkout path.
type BackfillProject struct {
	// Project is the reduced historical registry row.
	Project workspace.Project
	// ResolvedMain indicates Git verified the canonical main checkout.
	ResolvedMain bool
}

// BackfillProjects reduces navigation history by canonical key before writing the registry batch.
func (s *Service) BackfillProjects(ctx context.Context) error {
	origins, err := s.repo.ListNavigationOriginsForBackfill(ctx)
	if err != nil {
		return err
	}
	byKey := make(map[string][]NavigationOrigin)
	for _, origin := range origins {
		key := projectid.Key(origin.GitCommonDir, origin.PhysicalCWD)
		byKey[key] = append(byKey[key], origin)
	}
	projects := make([]BackfillProject, 0, len(byKey))
	for key, group := range byKey {
		p, resolvedMain, reduceErr := s.reduceOrigins(ctx, group)
		if reduceErr != nil {
			return fmt.Errorf("backfill project %q: %w", key, reduceErr)
		}
		projects = append(projects, BackfillProject{
			Project:      p,
			ResolvedMain: resolvedMain,
		})
	}
	return s.repo.BackfillProjects(ctx, projects)
}

// reduceOrigins combines timestamps and managed evidence, then finds a live main checkout if possible.
func (s *Service) reduceOrigins(ctx context.Context, group []NavigationOrigin) (workspace.Project, bool, error) {
	first := group[0]
	identity := projectid.Identity(first.GitCommonDir, first.PhysicalCWD)
	p := s.newProject(first.GitCommonDir, identity.Path, identity.Name)
	p.Key = projectid.Key(first.GitCommonDir, first.PhysicalCWD)
	p.CreatedAtMs = first.InitializedAtMs
	for _, origin := range group {
		p.Explicit = p.Explicit || origin.Managed
		p.CreatedAtMs = min(p.CreatedAtMs, origin.InitializedAtMs)
	}
	if !p.IsGit() {
		return p, false, nil
	}
	common := first.GitCommonDir
	if main, ok := s.backfillMainCheckout(ctx, common, group); ok {
		p.Name, p.RootPath = main.Name, main.RootPath
		return p, true, nil
	}
	if p.RootPath == common {
		p.RootPath = historicalCheckoutPath(group, common)
		if p.RootPath != "" {
			p.Name = filepath.Base(p.RootPath)
		}
	}
	return p, false, ctx.Err()
}

// backfillMainCheckout searches every usable origin for a verified root of the recorded project.
func (s *Service) backfillMainCheckout(
	ctx context.Context,
	common string,
	group []NavigationOrigin,
) (MainCheckoutInfo, bool) {
	for _, origin := range group {
		if ctx.Err() != nil {
			break
		}
		dir, err := s.dirs.ResolveWorkingDirectory(origin.PhysicalCWD)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				slog.WarnContext(
					ctx,
					"Could not inspect historical working directory",
					"path",
					origin.PhysicalCWD,
					"error",
					err,
				)
			}
			continue
		}
		main, err := s.git.ResolveMainCheckout(ctx, dir)
		if err != nil {
			slog.WarnContext(ctx, "Could not resolve historical main checkout", "path", dir, "error", err)
			continue
		}
		// The recorded path may now belong to another repository.
		if main.GitCommonDir == common && main.RootPath != "" && main.RootPath != common {
			return main, true
		}
	}
	return MainCheckoutInfo{}, false
}

// historicalCheckoutPath chooses a deterministic non-metadata fallback for separate Git directories.
func historicalCheckoutPath(group []NavigationOrigin, common string) string {
	var historical string
	for _, origin := range group {
		path := origin.PhysicalCWD
		if path != common && !workspace.IsStrictlyInside(path, common) && (historical == "" || path < historical) {
			historical = path
		}
	}
	return historical
}
