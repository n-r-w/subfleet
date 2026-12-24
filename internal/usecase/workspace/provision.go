package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

const (
	// operationDirectoryMode protects provision output and managed checkout parents.
	operationDirectoryMode = 0o700
	// operationOutputMode limits access to potentially private script output.
	operationOutputMode = 0o600
	// operationLogSuffix distinguishes provision output files in the temp directory.
	operationLogSuffix = ".log"
	// outputPreviewBytes bounds operation snapshot output.
	outputPreviewBytes = 4096
	// maxSlugBytes bounds generated directory name components.
	maxSlugBytes = 64
)

// safeOperationID admits simple client keys without permitting path traversal.
var safeOperationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// slugBoundary matches characters inappropriate in generated directory names.
var slugBoundary = regexp.MustCompile(`[^a-z0-9]+`)

// ErrOperationConflict indicates mismatched reuse of a client operation ID.
var ErrOperationConflict = workspace.ErrOperationConflict

// ProvisionRequest is the Workbench contract for this workspace operation.
type ProvisionRequest = web.ProvisionRequest

// provisionPlan freezes the registry row and branch decisions before Git mutation.
type provisionPlan struct {
	// Project is the canonical owning project.
	Project workspace.Project
	// Worktree is the creating registry row.
	Worktree workspace.Worktree
	// Add describes the intended Git worktree operation.
	Add AddWorktreeParams
	// Remote is the owning remote when the selected base should be fetched.
	Remote mo.Option[string]
}

// StartProvision admits an idempotent operation and schedules its background worker.
func (s *Service) StartProvision(ctx context.Context, request ProvisionRequest) (ProvisionOperation, error) {
	if !safeOperationID.MatchString(request.OperationID) {
		return ProvisionOperation{}, fmt.Errorf("%w: invalid operation identifier", workspace.ErrInvalidRequest)
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return ProvisionOperation{}, workspace.ErrDaemonShuttingDown
	}
	if op := s.operations[request.OperationID]; op != nil {
		if s.expired(op) {
			s.evictLocked(op)
		} else {
			s.mu.Unlock()
			if op.request != request {
				return ProvisionOperation{}, ErrOperationConflict
			}
			return s.waitAdmission(ctx, op)
		}
	}
	life, cancel := context.WithCancel(context.WithoutCancel(ctx))
	op := &provision{
		request: request,
		value: ProvisionOperation{
			ID:            request.OperationID,
			Phase:         workspace.ProvisionPhaseCreating,
			Worktree:      mo.None[workspace.Worktree](),
			Err:           nil,
			OutputBytes:   0,
			OutputPreview: "",
		},
		cancel:   cancel,
		admitted: make(chan struct{}),
		admitErr: nil,
		ended:    time.Time{},
	}
	s.operations[request.OperationID] = op
	s.wg.Add(1)
	s.mu.Unlock()
	stopOnDisconnect := context.AfterFunc(ctx, cancel)
	plan, err := s.prepareProvision(life, request)
	stopOnDisconnect()
	s.mu.Lock()
	op.admitErr = err
	if err != nil {
		delete(s.operations, request.OperationID)
	} else if plan.Remote.IsSome() {
		op.value.Phase = workspace.ProvisionPhaseFetching
	}
	value := op.value
	close(op.admitted)
	s.mu.Unlock()
	if err != nil {
		cancel()
		s.wg.Done()
		return ProvisionOperation{}, err
	}
	go s.runProvision(life, cancel, op, plan)
	return value, nil
}

// waitAdmission lets a retry observe the same initial result without duplicating work.
func (s *Service) waitAdmission(ctx context.Context, op *provision) (ProvisionOperation, error) {
	select {
	case <-op.admitted:
		s.mu.Lock()
		defer s.mu.Unlock()
		return op.value, op.admitErr
	case <-ctx.Done():
		return ProvisionOperation{}, ctx.Err()
	}
}

// prepareProvision performs local validation and reserves a durable creating row.
func (s *Service) prepareProvision(ctx context.Context, r ProvisionRequest) (provisionPlan, error) {
	p, err := s.provisionProject(ctx, r)
	if err != nil {
		return provisionPlan{}, err
	}
	if !p.IsGit() {
		return provisionPlan{}, workspace.ErrNotGitProject
	}
	if !workspace.DisjointDirectories(s.options.StorageRoot, p.RootPath) ||
		!workspace.DisjointDirectories(s.options.StorageRoot, p.GitCommonDir.OrEmpty()) {
		return provisionPlan{}, workspace.ErrWorktreeOutsideStorageRoot
	}
	if verifyErr := s.verifyProjectMain(ctx, p); verifyErr != nil {
		return provisionPlan{}, verifyErr
	}
	refs, err := s.projectRefs(ctx, p)
	if err != nil {
		return provisionPlan{}, err
	}
	ref, err := selectRef(refs.Refs, r.BaseRef)
	if err != nil {
		return provisionPlan{}, err
	}
	id := newWorktreeID()
	branch, mode, err := s.chooseBranch(ctx, r, refs, ref, strings.TrimPrefix(id, worktreeIDPrefix))
	if err != nil {
		return provisionPlan{}, err
	}
	path, err := s.newWorktreePath(p, branch, id)
	if err != nil {
		return provisionPlan{}, err
	}
	now := s.options.Now().UnixMilli()
	w := workspace.Worktree{
		ID:                id,
		ProjectKey:        p.Key,
		Path:              path,
		Ownership:         workspace.OwnershipManaged,
		BaseRef:           mo.Some(r.BaseRef),
		LastKnownBranch:   mo.None[string](),
		Status:            workspace.WorktreeStatusCreating,
		CreatedBranch:     mo.TupleToOption(branch, mode != AddLocalBranch),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       now,
		UpdatedAtMs:       now,
		RemovedAtMs:       mo.None[int64](),
	}
	if insertErr := s.repo.InsertCreatingWorktree(ctx, p, w); insertErr != nil {
		return provisionPlan{}, insertErr
	}
	remote := mo.None[string]()
	if r.FetchBeforeCreate {
		remote = ref.Remote
	}
	add := AddWorktreeParams{
		RepoRoot:   p.RootPath,
		TargetPath: path,
		Branch:     branch,
		BaseRef:    r.BaseRef,
		Mode:       mode,
	}
	return provisionPlan{
		Project:  p,
		Worktree: w,
		Add:      add,
		Remote:   remote,
	}, nil
}

// provisionProject resolves exactly one user-selected project key or folder.
func (s *Service) provisionProject(ctx context.Context, r ProvisionRequest) (workspace.Project, error) {
	if (r.ProjectKey == "") == (r.ProjectPath == "") {
		return workspace.Project{}, fmt.Errorf(
			"%w: select exactly one project key or path",
			workspace.ErrInvalidRequest,
		)
	}
	if r.ProjectKey != "" {
		p, _, err := s.resolveProject(ctx, r.ProjectKey)
		return p, err
	}
	p, err := s.resolvePath(ctx, r.ProjectPath)
	if err != nil {
		return workspace.Project{}, err
	}
	saved, err := s.repo.GetProject(ctx, p.Key)
	if errors.Is(err, workspace.ErrProjectNotFound) {
		return p, nil
	}
	return saved, err
}

// chooseBranch applies occupancy before local-name conflicts in direct checkout mode.
func (s *Service) chooseBranch(
	ctx context.Context,
	r ProvisionRequest,
	refs ProjectGitRefs,
	ref workspace.GitRef,
	id string,
) (string, AddWorktreeMode, error) {
	if r.CheckoutDirectly {
		branch, mode, err := directBranch(refs, ref)
		if err != nil {
			return "", mode, err
		}
		return branch, mode, s.git.CheckRefFormat(ctx, branch)
	}
	branch := strings.TrimSpace(r.BranchName)
	if branch == "" {
		prefix := s.config.WorktreeBranchPrefix()
		if err := workspace.ValidateBranchPrefix(prefix); err != nil {
			return "", AddNewBranch, err
		}
		branch = prefix + id
	}
	if hasLocalBranch(refs.Refs.Local, branch) {
		return "", AddNewBranch, workspace.ErrBranchAlreadyExists
	}
	return branch, AddNewBranch, s.git.CheckRefFormat(ctx, branch)
}

// directBranch resolves the approved direct checkout mode and checks occupancy first.
func directBranch(refs ProjectGitRefs, ref workspace.GitRef) (string, AddWorktreeMode, error) {
	branch, err := shortBranch(ref)
	if err != nil {
		return "", AddLocalBranch, err
	}
	if occupied, ok := refs.Occupancy[branch]; ok {
		return "", AddLocalBranch, &BranchOccupiedError{Occupancy: occupied}
	}
	if refs.Refs.DefaultBranch.OrEmpty() == branch {
		return "", AddLocalBranch, workspace.ErrWorktreeBranchProtected
	}
	if ref.Remote.IsNone() {
		return branch, AddLocalBranch, nil
	}
	if hasLocalBranch(refs.Refs.Local, branch) {
		return "", AddLocalBranch, workspace.ErrLocalBranchExists
	}
	return branch, AddRemoteBranch, nil
}

// hasLocalBranch checks the authoritative local branch inventory.
func hasLocalBranch(local []workspace.GitRef, branch string) bool {
	return slices.ContainsFunc(local, func(ref workspace.GitRef) bool { return ref.Name == branch })
}

// newWorktreePath builds a unique absent path inside the canonical managed storage root.
func (s *Service) newWorktreePath(p workspace.Project, branch, id string) (string, error) {
	parent := filepath.Join(s.options.StorageRoot, slug(p.Name)+"-"+strings.TrimPrefix(p.Key, "p_"))
	if err := os.MkdirAll(parent, operationDirectoryMode); err != nil {
		return "", err
	}
	physical, err := s.dirs.ResolveWorkingDirectory(parent)
	if err != nil {
		return "", err
	}
	if !workspace.IsStrictlyInside(physical, s.options.StorageRoot) ||
		!workspace.DisjointDirectories(
			physical,
			p.RootPath,
		) || !workspace.DisjointDirectories(physical, p.GitCommonDir.OrEmpty()) {
		return "", workspace.ErrWorktreeOutsideStorageRoot
	}
	path := filepath.Join(physical, slug(branch)+"-"+id)
	if _, statErr := os.Lstat(path); !errors.Is(statErr, fs.ErrNotExist) {
		if statErr == nil {
			return "", workspace.ErrWorktreeBusy
		}
		return "", statErr
	}
	return path, nil
}

// slug bounds generated path components without changing Git branch spelling.
func slug(s string) string {
	key := strings.Trim(slugBoundary.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if key == "" {
		return "checkout"
	}
	return key[:min(len(key), maxSlugBytes)]
}

// runProvision executes Git and setup, then publishes success or reconciles observed state.
func (s *Service) runProvision(ctx context.Context, cancel context.CancelFunc, op *provision, plan provisionPlan) {
	defer s.wg.Done()
	defer cancel()
	result, out, err := s.executeProvision(ctx, op, &plan)
	phase := workspace.ProvisionPhaseReady
	if err != nil {
		phase = workspace.ProvisionPhaseFailed
		if errors.Is(ctx.Err(), context.Canceled) {
			phase = workspace.ProvisionPhaseCanceled
		}
		err = errors.Join(err, s.rollbackWorktree(context.WithoutCancel(ctx), plan.Project, plan.Worktree))
	}
	s.completeOperation(op, phase, result, out, err)
	s.live.NotifyWorkspaceChanged()
}

// executeProvision records rollback intent before invoking mutating Git commands.
func (s *Service) executeProvision(
	ctx context.Context,
	op *provision,
	plan *provisionPlan,
) (mo.Option[workspace.Worktree], SetupScriptResult, error) {
	output, err := s.fetchForProvision(ctx, op, plan)
	if err != nil {
		return mo.None[workspace.Worktree](), output, err
	}
	s.setPhase(op, workspace.ProvisionPhaseCreating)
	if plan.Add.Mode != AddLocalBranch {
		oid, resolveErr := s.git.ResolveCommitOID(ctx, plan.Project.RootPath, plan.Add.BaseRef)
		if resolveErr != nil {
			return mo.None[workspace.Worktree](), output, resolveErr
		}
		if intentErr := s.repo.UpdateCreatingBranchIntent(
			ctx,
			plan.Worktree.ID,
			plan.Add.Branch,
			oid,
		); intentErr != nil {
			return mo.None[workspace.Worktree](), output, intentErr
		}
		plan.Worktree.CreatedBranchOID = mo.Some(oid)
		if plan.Add.Mode == AddNewBranch {
			plan.Add.BaseRef = oid
		}
	}
	if addErr := s.git.AddWorktree(ctx, plan.Add); addErr != nil {
		return mo.None[workspace.Worktree](), output, addErr
	}
	if verifyErr := s.verifyLinkedCheckout(ctx, plan.Project, plan.Worktree.Path); verifyErr != nil {
		return mo.None[workspace.Worktree](), output, verifyErr
	}
	if script, ok := plan.Project.SetupScript.Get(); ok && op.request.RunSetupScript.OrElse(true) {
		s.setPhase(op, workspace.ProvisionPhaseSetup)
		var scriptErr error
		output, scriptErr = s.git.RunSetupScript(ctx, SetupScriptParams{
			Script:       script,
			RootPath:     plan.Project.RootPath,
			WorktreePath: plan.Worktree.Path,
			Branch:       plan.Add.Branch,
			ProjectName:  plan.Project.Name,
			OutputPath:   s.operationPath(op.request.OperationID),
		})
		if scriptErr != nil {
			return mo.None[workspace.Worktree](), output, scriptErr
		}
		if verifyErr := s.verifyLinkedCheckout(ctx, plan.Project, plan.Worktree.Path); verifyErr != nil {
			return mo.None[workspace.Worktree](), output, verifyErr
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return mo.None[workspace.Worktree](), output, ctxErr
	}
	ready, err := s.repo.MarkWorktreeReady(ctx, plan.Worktree.ID, plan.Add.Branch)
	return mo.TupleToOption(ready, err == nil), output, err
}

// fetchForProvision validates the main checkout and separates compact failure polling from full Git output.
func (s *Service) fetchForProvision(
	ctx context.Context,
	op *provision,
	plan *provisionPlan,
) (SetupScriptResult, error) {
	if err := s.verifyProjectMain(ctx, plan.Project); err != nil {
		return SetupScriptResult{}, err
	}
	remote, requested := plan.Remote.Get()
	if !requested {
		return SetupScriptResult{}, nil
	}
	fetchErr := s.fetchRemote(ctx, plan.Project.RootPath, remote)
	if fetchErr == nil {
		return SetupScriptResult{}, s.verifyProjectMain(ctx, plan.Project)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return SetupScriptResult{}, ctxErr
	}
	output, writeErr := s.saveOperationOutput(op.request.OperationID, fetchErr.Error())
	if writeErr != nil {
		return output, errors.Join(fetchErr, writeErr)
	}
	return output, workspace.ErrGitFetchFailed
}
