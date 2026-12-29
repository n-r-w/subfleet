package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

const (
	// worktreeIDPrefix distinguishes worktree identities from projects and client operations.
	worktreeIDPrefix = "wt_"
	// worktreeIDBytes supplies a short, non-reusable random checkout suffix.
	worktreeIDBytes = 8
)

// newWorktreeID generates a server-owned checkout identity.
func newWorktreeID() string {
	var bytes [worktreeIDBytes]byte
	rand.Read(bytes[:])
	return worktreeIDPrefix + hex.EncodeToString(bytes[:])
}

// DiscoverExternalWorktrees lists operator-owned checkouts eligible for explicit import.
func (s *Service) DiscoverExternalWorktrees(ctx context.Context, key string) ([]workspace.LinkedWorktreeEntry, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return nil, err
	}
	candidates, err := s.discoverExternal(ctx, p, "")
	if err != nil {
		return nil, err
	}
	var entries []workspace.LinkedWorktreeEntry
	for i := range candidates {
		entries = append(entries, candidates[i].entry)
	}
	return entries, nil
}

// importCandidate pairs a Git inventory entry with its verified live checkout.
type importCandidate struct {
	// entry is Git's worktree inventory record.
	entry workspace.LinkedWorktreeEntry
	// observed is the physical checkout that passed eligibility checks.
	observed workspace.CheckoutInfo
}

// discoverExternal obtains fresh Git and registry evidence for both discovery and import.
func (s *Service) discoverExternal(
	ctx context.Context,
	p workspace.Project,
	candidatePath string,
) ([]importCandidate, error) {
	if !p.IsGit() {
		return nil, workspace.ErrNotGitProject
	}
	entries, err := s.git.ListLinkedWorktrees(ctx, p.RootPath)
	if err != nil {
		return nil, err
	}
	registeredPaths, err := s.repo.ListActiveWorktreePaths(ctx)
	if err != nil {
		return nil, err
	}
	registered := make(map[string]struct{}, len(registeredPaths))
	for _, path := range registeredPaths {
		registered[path] = struct{}{}
	}
	var result []importCandidate
	for _, e := range entries {
		if candidatePath != "" && e.Path != candidatePath {
			continue
		}
		observed, inspectErr := s.inspectImportCandidate(ctx, p, e, registered)
		if inspectErr != nil {
			return nil, inspectErr
		}
		if info, ok := observed.Get(); ok {
			result = append(result, importCandidate{
				entry:    e,
				observed: info,
			})
		}
	}
	return result, nil
}

// inspectImportCandidate is the single allowed policy for linking an existing checkout to the registry.
func (s *Service) inspectImportCandidate(
	ctx context.Context,
	p workspace.Project,
	e workspace.LinkedWorktreeEntry,
	registered map[string]struct{},
) (mo.Option[workspace.CheckoutInfo], error) {
	if e.IsMain || e.Bare || e.Prunable || e.Detached || e.Branch.OrEmpty() == "" {
		return mo.None[workspace.CheckoutInfo](), nil
	}
	if _, present := registered[e.Path]; present {
		return mo.None[workspace.CheckoutInfo](), nil
	}
	for _, pattern := range s.options.AgentScratchPatterns {
		if pattern != "" && strings.Contains(e.Path+"/", pattern) {
			return mo.None[workspace.CheckoutInfo](), nil
		}
	}
	observed, err := s.git.InspectCheckout(ctx, e.Path)
	if err != nil {
		return mo.None[workspace.CheckoutInfo](), err
	}
	return mo.TupleToOption(observed,
		observed.MatchesLinked(e.Path, p.GitCommonDir) && observed.Branch == e.Branch), nil
}

// ImportExternalWorktree rechecks eligibility immediately before registering an operator-owned checkout.
func (s *Service) ImportExternalWorktree(ctx context.Context, key, path string) (WorktreeView, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return WorktreeView{}, err
	}
	path, err = s.dirs.ResolveWorkingDirectory(path)
	if err != nil {
		return WorktreeView{}, err
	}
	candidates, err := s.discoverExternal(ctx, p, path)
	if err != nil {
		return WorktreeView{}, err
	}
	if len(candidates) == 0 {
		return WorktreeView{}, workspace.ErrImportNotEligible
	}
	now := s.options.Now().UnixMilli()
	w := workspace.Worktree{
		ID:                newWorktreeID(),
		ProjectKey:        p.Key,
		Path:              path,
		Ownership:         workspace.OwnershipExternal,
		BaseRef:           mo.None[string](),
		LastKnownBranch:   candidates[0].observed.Branch,
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       now,
		UpdatedAtMs:       now,
		RemovedAtMs:       mo.None[int64](),
	}
	view := checkoutView(w, candidates[0].observed)
	views := ProjectWorktrees{
		Main:      WorktreeView{},
		Worktrees: []WorktreeView{view},
	}
	if countErr := s.countProjectCheckouts(ctx, p, &views); countErr != nil {
		return WorktreeView{}, countErr
	}
	if insertErr := s.repo.InsertExternalWorktree(ctx, p, w); insertErr != nil {
		return WorktreeView{}, insertErr
	}
	s.live.NotifyWorkspaceChanged()
	return views.Worktrees[0], nil
}

// ForgetExternalWorktree removes the registration only; it deliberately does not resolve or inspect disk paths.
func (s *Service) ForgetExternalWorktree(ctx context.Context, key, id string) error {
	affected, orphanedPath, err := s.repo.DeleteExternalWorktree(ctx, key, id)
	if err != nil {
		return err
	}
	if path, ok := orphanedPath.Get(); ok {
		s.terminals.CloseDirectories(context.WithoutCancel(ctx), []string{path})
	}
	s.notifyCheckoutRemoved(key, id, affected)
	return nil
}

// notifyCheckoutRemoved emits the committed identity before the general workspace invalidation.
func (s *Service) notifyCheckoutRemoved(key, id string, affected []string) {
	s.live.NotifyOwnerRemoved(web.MonitorRemoved{
		Kind:       web.MonitorRemovedCheckout,
		ProjectKey: key,
		WorktreeID: id,
		TaskID:     "",
		SessionID:  "",
	})
	s.notifyCheckoutChange(affected)
}

// notifyCheckoutChange refreshes workspace and task views after a committed checkout change.
func (s *Service) notifyCheckoutChange(affected []string) {
	s.live.NotifyWorkspaceChanged()
	s.live.NotifyTasksChanged(affected)
}
