package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// scpRemote recognizes Git's [user@]host:path spelling, not local paths or remote helpers.
var scpRemote = regexp.MustCompile(`^([[:alnum:]_.+-]+@)?[[:alnum:]_][[:alnum:]_.-]*:/?[^:/[:space:]][^[:space:]]*$`)

// validRemote accepts HTTPS and both common SSH spellings with an explicit repository path.
func validRemote(raw string) bool {
	if strings.ContainsAny(raw, "\x00\r\n\t ") || strings.HasPrefix(raw, "-") {
		return false
	}
	if scpRemote.MatchString(raw) {
		return true
	}
	const httpsScheme, sshScheme = "https", "ssh"
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != httpsScheme && u.Scheme != sshScheme) || u.Hostname() == "" ||
		strings.Trim(u.Path, "/") == "" {
		return false
	}
	_, password := u.User.Password()
	return !password
}

// StartProject schedules project creation under a client operation ID.
func (s *Service) StartProject(ctx context.Context, r web.CreateProjectRequest) (ProvisionOperation, error) {
	if !filepath.IsAbs(r.ParentPath) || !filepath.IsLocal(r.FolderName) || r.FolderName == "." ||
		filepath.Base(r.FolderName) != r.FolderName || strings.TrimSpace(r.FolderName) == "" {
		return ProvisionOperation{}, fmt.Errorf(
			"%w: choose a parent directory and one new folder name",
			workspace.ErrInvalidRequest,
		)
	}
	if r.InitializeGit && r.RepositoryURL.IsSome() {
		return ProvisionOperation{}, fmt.Errorf(
			"%w: choose either Git initialization or cloning",
			workspace.ErrInvalidRequest,
		)
	}
	if remote, clone := r.RepositoryURL.Get(); clone && !validRemote(remote) {
		return ProvisionOperation{}, fmt.Errorf(
			"%w: enter an HTTPS or SSH repository URL without an embedded password",
			workspace.ErrInvalidRequest,
		)
	}
	groupIDs, err := projectgroup.NormalizeIDs(r.GroupIDs)
	if err != nil {
		return ProvisionOperation{}, err
	}
	r.GroupIDs = groupIDs
	return s.startOperation(ctx, r.OperationID, operationRequest{
		worktree: ProvisionRequest{},
		project:  r,
	})
}

// runProject publishes the terminal result before notifying live project lists.
func (s *Service) runProject(ctx context.Context, cancel context.CancelFunc, op *provision) {
	defer s.wg.Done()
	defer cancel()
	summary, err := s.createProject(ctx, op.request.project)
	phase := workspace.ProvisionPhaseReady
	if err != nil {
		phase = workspace.ProvisionPhaseFailed
		if errors.Is(err, context.Canceled) && !errors.Is(err, ErrProjectCleanup) {
			phase = workspace.ProvisionPhaseCanceled
		}
	}
	s.completeOperation(
		op,
		phase,
		mo.None[workspace.Worktree](),
		mo.TupleToOption(summary, err == nil),
		OperationOutput{},
		err,
	)
	s.live.NotifyWorkspaceChanged()
}

// createProject prepares the requested contents before publishing the new directory.
func (s *Service) createProject(ctx context.Context, r web.CreateProjectRequest) (ProjectSummary, error) {
	parent, err := s.dirs.ResolveWorkingDirectory(r.ParentPath)
	if err != nil {
		return ProjectSummary{}, err
	}
	target := filepath.Join(parent, r.FolderName)
	err = s.dirs.CreateProjectDirectory(ctx, target, func(stage string) error {
		if remote, clone := r.RepositoryURL.Get(); clone {
			return s.git.CloneRepository(ctx, stage, remote)
		}
		if r.InitializeGit {
			return s.git.InitRepository(ctx, stage)
		}
		// A plain child of a checkout would register its enclosing repository instead.
		common, lookupErr := s.dirs.ResolveGitCommonDir(ctx, parent)
		if lookupErr != nil {
			return lookupErr
		}
		if common.IsSome() {
			return fmt.Errorf(
				"%w: this folder is inside a Git repository; initialize a separate repository or choose another parent folder",
				workspace.ErrInvalidRequest,
			)
		}
		return nil
	})
	if err != nil {
		return ProjectSummary{}, err
	}
	// Publication commits the filesystem change. Finish registration even on a late cancellation,
	// omitting any group deleted after admission rather than failing folder registration.
	project, err := s.registerProject(context.WithoutCancel(ctx), target, r.DisplayName, r.GroupIDs, true)
	if err != nil {
		return ProjectSummary{}, fmt.Errorf(
			"created %q but could not register it; add the existing folder: %w",
			target,
			err,
		)
	}
	return project, nil
}
