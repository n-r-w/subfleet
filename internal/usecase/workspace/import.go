package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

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
	return s.discoverExternal(ctx, p, "")
}

// discoverExternal obtains fresh Git and registry evidence for both discovery and import.
func (s *Service) discoverExternal(
	ctx context.Context,
	p workspace.Project,
	candidatePath string,
) ([]workspace.LinkedWorktreeEntry, error) {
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
	var result []workspace.LinkedWorktreeEntry
	for _, e := range entries {
		if candidatePath != "" && e.Path != candidatePath {
			continue
		}
		ok, inspectErr := s.isImportEligible(ctx, p, e, registered)
		if inspectErr != nil {
			return nil, inspectErr
		}
		if ok {
			result = append(result, e)
		}
	}
	return result, nil
}

// isImportEligible is the single allowed policy for linking an existing checkout to the registry.
func (s *Service) isImportEligible(
	ctx context.Context,
	p workspace.Project,
	e workspace.LinkedWorktreeEntry,
	registered map[string]struct{},
) (bool, error) {
	if e.IsMain || e.Bare || e.Prunable || e.Detached || e.Branch.OrEmpty() == "" {
		return false, nil
	}
	if _, present := registered[e.Path]; present {
		return false, nil
	}
	for _, pattern := range s.options.AgentScratchPatterns {
		if pattern != "" && strings.Contains(e.Path+"/", pattern) {
			return false, nil
		}
	}
	observed, err := s.git.InspectCheckout(ctx, e.Path, p.GitCommonDir)
	if err != nil {
		return false, err
	}
	return !observed.MissingOnDisk && observed.Root == e.Path && observed.IsLinked &&
		observed.Branch.OrEmpty() == e.Branch.OrEmpty(), nil
}

// ImportExternalWorktree rechecks eligibility immediately before registering an operator-owned checkout.
func (s *Service) ImportExternalWorktree(ctx context.Context, key, path string) (workspace.Worktree, error) {
	p, _, err := s.resolveProject(ctx, key)
	if err != nil {
		return workspace.Worktree{}, err
	}
	path, err = s.dirs.ResolveWorkingDirectory(path)
	if err != nil {
		return workspace.Worktree{}, err
	}
	candidates, err := s.discoverExternal(ctx, p, path)
	if err != nil {
		return workspace.Worktree{}, err
	}
	if len(candidates) == 0 {
		return workspace.Worktree{}, workspace.ErrImportNotEligible
	}
	now := s.options.Now().UnixMilli()
	w := workspace.Worktree{
		ID:                newWorktreeID(),
		ProjectKey:        p.Key,
		Path:              path,
		Ownership:         workspace.OwnershipExternal,
		BaseRef:           mo.None[string](),
		LastKnownBranch:   candidates[0].Branch,
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       now,
		UpdatedAtMs:       now,
		RemovedAtMs:       mo.None[int64](),
	}
	if insertErr := s.repo.InsertExternalWorktree(ctx, p, w); insertErr != nil {
		return workspace.Worktree{}, insertErr
	}
	s.live.NotifyWorkspaceChanged()
	return w, nil
}

// ForgetExternalWorktree removes the registration only; it deliberately does not resolve or inspect disk paths.
func (s *Service) ForgetExternalWorktree(ctx context.Context, key, id string) error {
	affected, err := s.repo.DeleteExternalWorktree(ctx, key, id)
	if err != nil {
		return err
	}
	s.notifyCheckoutChange(affected)
	return nil
}

// notifyCheckoutChange refreshes workspace and task views after a committed checkout change.
func (s *Service) notifyCheckoutChange(affected []string) {
	s.live.NotifyWorkspaceChanged()
	s.live.NotifyTasksChanged(affected)
}
