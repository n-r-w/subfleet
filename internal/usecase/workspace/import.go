package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"slices"
	"syscall"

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

// ImportExternalWorktree rechecks eligibility immediately before registering an operator-owned checkout.
func (s *Service) ImportExternalWorktree(ctx context.Context, key, path string) (WorktreeView, error) {
	p, err := s.resolveProject(ctx, key)
	if err != nil {
		return WorktreeView{}, err
	}
	if !p.IsGit() {
		return WorktreeView{}, workspace.ErrNotGitProject
	}
	path, err = s.dirs.ResolveWorkingDirectory(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return WorktreeView{}, errors.Join(workspace.ErrMissingWorkingDirectory, err)
	}
	if err != nil {
		return WorktreeView{}, err
	}
	candidate, err := s.liveWorktrees.VerifyImportCandidate(ctx, p.RootPath, p.GitCommonDir.OrEmpty(), path)
	if err != nil {
		return WorktreeView{}, err
	}
	registered, err := s.repo.ListActiveWorktreePaths(ctx)
	if err != nil {
		return WorktreeView{}, err
	}
	if slices.Contains(registered, path) {
		return WorktreeView{}, workspace.ErrImportNotEligible
	}
	now := s.options.Now().UnixMilli()
	w := workspace.Worktree{
		ID:                newWorktreeID(),
		ProjectKey:        p.Key,
		Path:              path,
		Ownership:         workspace.OwnershipExternal,
		BaseRef:           mo.None[string](),
		LastKnownBranch:   candidate.Info.Branch,
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       now,
		UpdatedAtMs:       now,
		RemovedAtMs:       mo.None[int64](),
	}
	view := checkoutView(w, candidate.Info)
	views := ProjectWorktrees{
		Unregistered:      nil,
		UnregisteredError: mo.None[string](),
		Main:              WorktreeView{},
		Worktrees:         []WorktreeView{view},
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
