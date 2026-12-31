package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// Reviewer coordinates read-only Git review projections and checkout-authorized file saves.
type Reviewer struct {
	origins   ReviewOrigins
	files     ReviewFiles
	checkout  RootCheckoutReader
	tasks     TaskDirectoryVerifier
	git       GitInspector
	bindings  WorkspaceCheckouts
	fileSaver CheckoutFileSaver
	hostUser  mo.Option[string] // Daemon OS username resolved at startup.
}

// Reviewer authorizes checkout commands and supports Workbench reads.
var (
	_ web.ReviewUsecase           = (*Reviewer)(nil)
	_ gitopsuc.CheckoutAuthorizer = (*Reviewer)(nil)
)

// NewReviewer binds host reads and checkout-scoped file writes to durable origins.
func NewReviewer(
	origins ReviewOrigins,
	files ReviewFiles,
	checkout RootCheckoutReader,
	tasks TaskDirectoryVerifier,
	git GitInspector,
	bindings WorkspaceCheckouts,
	fileSaver CheckoutFileSaver,
	hostUser mo.Option[string],
) *Reviewer {
	return &Reviewer{
		origins:   origins,
		files:     files,
		checkout:  checkout,
		tasks:     tasks,
		git:       git,
		bindings:  bindings,
		fileSaver: fileSaver,
		hostUser:  hostUser,
	}
}

// Service coordinates reviewed choices and requests managed execution.
type Service struct {
	catalog    Catalog
	dirs       Directories
	reads      Inspection
	executor   Execution
	fleet      Fleet
	workspaces Workspaces
}

var _ web.WorkbenchUsecase = (*Service)(nil)

// New constructs the Workbench use case.
func New(c Catalog, d Directories, r Inspection, e Execution, f Fleet, w Workspaces) *Service {
	return &Service{
		catalog:    c,
		dirs:       d,
		reads:      r,
		executor:   e,
		fleet:      f,
		workspaces: w,
	}
}

// Operator recovery guidance messages returned in CommandError responses.
const (
	reviewSelection = "Review the current selection and try again."
	invalid         = "Correct this field and try again."
	conflict        = "Refresh this task and check the previous submission."
)

// textField identifies the submitted instruction in validation errors.
const textField = "text"

// reject wraps a cause in a web.CommandError carrying the offending field and recovery action.
func reject(field string, cause error, action string) error {
	return web.CommandError{
		Cause:    cause,
		Field:    field,
		Recovery: action,
		Conflict: action != invalid,
		Current:  mo.None[chat.State](),
	}
}

// LaunchOptions joins host origins with configured names and cached per-orchestrator catalogs.
func (s *Service) LaunchOptions(ctx context.Context) (web.LaunchOptions, error) {
	dirs, err := s.reads.KnownDirectories(ctx)
	if err != nil {
		return web.LaunchOptions{}, err
	}
	choices, err := s.executor.LaunchCatalog(ctx)
	if err != nil {
		return web.LaunchOptions{}, err
	}
	names := make([]string, len(choices.Orchestrators))
	orchestrators := make([]web.LaunchOrchestrator, len(choices.Orchestrators))
	for i := range choices.Orchestrators {
		names[i] = choices.Orchestrators[i].Name
		orchestrators[i] = mapLaunchOrchestrator(choices.Orchestrators[i])
	}
	return web.LaunchOptions{
		Configurations:  names,
		Orchestrators:   orchestrators,
		Revision:        choices.Revision,
		Directories:     s.dirs.FilterExistingDirectories(ctx, dirs),
		Workflows:       choices.Workflows,
		WorkflowOptions: mapWorkflowOptions(choices.WorkflowOptions),
	}, nil
}

// WorkflowOptions reads permitted workflows and descriptions from the active catalog without probes or directory scans.
func (s *Service) WorkflowOptions(ctx context.Context) (web.WorkflowOptions, error) {
	if err := ctx.Err(); err != nil {
		return web.WorkflowOptions{}, err
	}
	choices := s.catalog.LaunchOptions()
	return web.WorkflowOptions{
		Revision:  choices.Revision,
		Workflows: mapWorkflowOptions(choices.WorkflowOptions),
	}, nil
}

// RefreshOrchestrator probes one orchestrator's model catalog against a revision-fenced publication.
func (s *Service) RefreshOrchestrator(
	ctx context.Context,
	configuration, revision string,
) (web.LaunchOrchestrator, error) {
	orch, err := s.executor.RefreshOrchestrator(ctx, configuration, revision)
	if err != nil {
		return web.LaunchOrchestrator{}, mapRefreshError(err)
	}
	return mapLaunchOrchestrator(orch), nil
}

// RefreshChatModels refreshes one managed chat's model catalog and returns its updated state and refresh support.
func (s *Service) RefreshChatModels(ctx context.Context, taskID string) (chat.State, bool, error) {
	state, canRefresh, err := s.executor.RefreshChatModels(ctx, taskID)
	if err != nil {
		return chat.State{}, false, mapRefreshError(err)
	}
	return state, canRefresh, nil
}

// mapWorkflowOptions converts workbench workflow options to the web controller contract.
func mapWorkflowOptions(in []WorkflowOption) []web.WorkflowOption {
	out := make([]web.WorkflowOption, len(in))
	for i, w := range in {
		out[i] = web.WorkflowOption{
			ID:          w.ID,
			Description: w.Description,
		}
	}
	return out
}

// mapLaunchOrchestrator converts one execution orchestrator projection to the web controller contract.
func mapLaunchOrchestrator(o LaunchOrchestrator) web.LaunchOrchestrator {
	return web.LaunchOrchestrator{
		Name:                o.Name,
		Catalog:             o.Catalog,
		DefaultSelection:    o.DefaultSelection,
		ConfiguredSelection: o.ConfiguredSelection,
		CanRefreshModels:    o.CanRefreshModels,
		CatalogUpdatedAt:    o.CatalogUpdatedAt,
	}
}

// mapRefreshError translates execution refresh errors into web controller contract errors.
func mapRefreshError(err error) error {
	switch {
	case errors.Is(err, ErrUnknownOrchestrator):
		return web.ErrUnknownOrchestrator
	case errors.Is(err, chat.ErrUnknown):
		return web.ErrUnknownTask
	}
	if e, ok := errors.AsType[InvalidError](err); ok {
		return reject(e.Field, e.Cause, invalid)
	}
	if e, ok := errors.AsType[ConflictError](err); ok {
		return web.CommandError{
			Cause:    e,
			Field:    e.Field,
			Recovery: conflict,
			Conflict: true,
			Current:  e.Current,
		}
	}
	if e, ok := errors.AsType[UpstreamError](err); ok {
		return web.UpstreamError{Cause: e.Cause}
	}
	return err
}

// ResolveWorkspace previews a physical target without opening a session.
func (s *Service) ResolveWorkspace(ctx context.Context, w web.Workspace) (web.Resolution, error) {
	if err := ctx.Err(); err != nil {
		return web.Resolution{}, err
	}
	c := s.catalog.LaunchOptions()
	if c.Revision != w.Revision || !slices.Contains(c.Names, w.Configuration) {
		return web.Resolution{}, reject(
			"configuration",
			errors.New("configuration changed or unavailable"),
			reviewSelection,
		)
	}
	physical, err := s.dirs.ResolveWorkingDirectory(w.CWD)
	if err != nil {
		return web.Resolution{}, reject("cwd", err, invalid)
	}
	if id, selected := w.WorktreeID.Get(); selected {
		git, gitErr := s.dirs.ResolveGitCommonDir(ctx, physical)
		if gitErr != nil {
			return web.Resolution{}, gitErr
		}
		if _, worktreeErr := s.workspaces.ValidateWorktreeForLaunch(
			ctx,
			projectid.Key(git.OrEmpty(), physical),
			id,
			physical,
		); worktreeErr != nil {
			return web.Resolution{}, worktreeErr
		}
	}
	return web.Resolution{
		Workspace:       w,
		PhysicalCWD:     physical,
		Workflows:       c.Workflows,
		WorkflowOptions: mapWorkflowOptions(c.WorkflowOptions),
	}, nil
}

// Operation looks up a receipt even when the creation response was lost.
func (s *Service) Operation(ctx context.Context, id string) (chat.Receipt, error) {
	_, r, err := s.reads.ReadReceipt(ctx, id)
	if err == nil && r.OperationID == "" {
		return chat.Receipt{}, fmt.Errorf("%w: unknown operation %q", web.ErrUnknownTask, id)
	}
	return r, err
}

// Preview resolves the managed target before confirmation.
func (s *Service) Preview(ctx context.Context, target branch.Target) (branch.Scope, error) {
	return s.fleet.Preview(ctx, target)
}

// Stop binds an operation ID to one reviewed scope.
func (s *Service) Stop(
	ctx context.Context,
	id string,
	scope branch.Scope,
	token string,
) (chat.Receipt, branch.Scope, error) {
	if strings.TrimSpace(id) == "" {
		return chat.Receipt{}, branch.Scope{}, reject("operation_id", errors.New("operation ID required"), invalid)
	}
	digest := sha256.Sum256([]byte(token))
	i := chat.Intent{
		ID:     id,
		Kind:   branch.Stop,
		Target: scope.Target.ID(),
		Digest: hex.EncodeToString(digest[:]),
	}
	r, current, err := s.fleet.Stop(ctx, i, scope)
	switch {
	case errors.Is(err, chat.ErrConflict):
		err = reject("operation_id", err, conflict)
	case errors.Is(err, branch.ErrChanged), errors.Is(err, branch.ErrUnknown), errors.Is(err, chat.ErrUnknown):
		err = reject("scope_token", err, reviewSelection)
	}
	return r, current, err
}

// MessageImage resolves one immutable part under its owning conversation.
func (s *Service) MessageImage(ctx context.Context, id, part string) (chat.ImageBlob, error) {
	image, err := s.reads.ReadImage(ctx, id, part)
	if errors.Is(err, chat.ErrUnknown) {
		return chat.ImageBlob{}, web.ErrUnknownTask
	}
	return image, err
}

// intent computes the idempotency digest and chat.Intent for a workbench command.
func intent(c web.Command) chat.Intent {
	h := sha256.New()
	for _, v := range []string{
		c.Text, c.Workspace.CWD, c.Workspace.Configuration, c.Workspace.Revision, c.PhysicalCWD, c.Workflow,
	} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	if id, ok := c.Workspace.WorktreeID.Get(); ok {
		_, _ = fmt.Fprintf(h, ":worktree:%d:%s", len(id), id)
	}
	if b, ok := c.Binding.Get(); ok {
		_, _ = fmt.Fprintf(
			h,
			":binding:%d:%s:%d:%s:%d:%d",
			len(b.Token),
			b.Token,
			len(b.Kind),
			b.Kind,
			b.Epoch,
			b.CapabilityRevision,
		)
	}
	switch c.Kind {
	case chat.Create:
		if c.Choice.Model != "" {
			_, _ = fmt.Fprintf(
				h,
				":selection:%d:%s:%d:%s",
				len(c.Choice.Model),
				c.Choice.Model,
				len(c.Choice.Thinking),
				c.Choice.Thinking,
			)
		}
	case chat.Send, chat.Open, chat.Rename:
	default:
		for _, v := range []string{c.EditOwner, c.Command, c.RunID, c.CatalogRevision, c.Choice.Model, c.Choice.Thinking} {
			_, _ = fmt.Fprintf(h, "%d:%s", len(v), v)
		}
		_, _ = fmt.Fprintf(h, "%d:%d:%d:%d:%d", c.ItemID, c.Revision, c.AttemptID, c.Epoch, c.CapabilityRevision)
	}
	for _, part := range c.Images {
		if part.Data == nil {
			_, _ = fmt.Fprintf(h, ":ref:%d:%s", len(part.ID), part.ID)
		} else {
			_, _ = fmt.Fprintf(h, ":image:%d:", len(part.Data))
			_, _ = h.Write(part.Data)
		}
	}
	return chat.Intent{
		ID:     c.ID,
		Kind:   c.Kind,
		Target: c.Target,
		Digest: hex.EncodeToString(h.Sum(nil)),
	}
}

// Execute reconciles retries before revalidating a new intent.
func (s *Service) Execute(ctx context.Context, c web.Command) (chat.Receipt, error) {
	if strings.TrimSpace(c.ID) == "" {
		return chat.Receipt{}, reject("operation_id", errors.New("operation ID required"), invalid)
	}
	i := intent(c)
	prior, r, err := s.reads.ReadReceipt(ctx, c.ID)
	if err != nil {
		return chat.Receipt{}, err
	}
	if r.OperationID != "" {
		if prior != i.ForCorrection(c.CorrectionID) {
			return chat.Receipt{}, reject("operation_id", chat.ErrConflict, conflict)
		}
		return r, nil
	}
	if c.Kind == chat.Create {
		r, err = s.create(ctx, i, c)
	} else {
		r, err = s.command(ctx, i, c)
	}
	if errors.Is(err, chat.ErrUnknown) {
		return chat.Receipt{}, reject("task", err, conflict)
	}
	if errors.Is(err, chat.ErrConflict) {
		return chat.Receipt{}, reject("operation_id", err, conflict)
	}
	if e, ok := errors.AsType[ConflictError](err); ok {
		return chat.Receipt{}, web.CommandError{
			Cause:    e,
			Field:    e.Field,
			Recovery: conflict,
			Conflict: true,
			Current:  e.Current,
		}
	}
	return r, err
}

// command validates a new task intent after receipt reconciliation, before execution admission.
func (s *Service) command(ctx context.Context, i chat.Intent, c web.Command) (chat.Receipt, error) {
	switch c.Kind {
	case chat.Queue, chat.Edit, chat.Send, chat.Native, chat.Steer, chat.SteerSave:
		if chat.HasCompactPrefix(c.Text) || (c.Kind == chat.Native && chat.HasCompactPrefix(c.Command)) {
			return chat.Receipt{}, reject(textField, chat.ErrReservedCompact, invalid)
		}
	}
	if chat.MayExecute(c.Kind) {
		removed, err := s.workspaces.WorktreeRemovedForTask(ctx, c.Target)
		if err != nil {
			return chat.Receipt{}, err
		}
		if removed {
			return chat.Receipt{}, reject("task", workspace.ErrWorktreeRemoved, conflict)
		}
	}
	text := strings.TrimSpace(c.Text)
	if c.Kind == chat.Rename && text == "" {
		return chat.Receipt{}, reject("title", errors.New("title required"), invalid)
	}
	switch c.Kind {
	case chat.Queue, chat.Edit, chat.Send, chat.Native, chat.Steer, chat.SteerSave:
		if text == "" && len(c.Images) == 0 {
			return chat.Receipt{}, reject(textField, errors.New("enter an ordinary instruction"), invalid)
		}
	}
	return s.executor.CommandChat(ctx, i, c.Request)
}

// create revalidates workspace resolution, optional workflow, launch override, and Git scope before creating a chat.
func (s *Service) create(ctx context.Context, i chat.Intent, c web.Command) (chat.Receipt, error) {
	w, err := s.ResolveWorkspace(ctx, c.Workspace)
	if err != nil {
		return chat.Receipt{}, err
	}
	if w.PhysicalCWD != c.PhysicalCWD {
		return chat.Receipt{}, reject("cwd", errors.New("workspace target changed"), reviewSelection)
	}
	if c.Workflow != "" && !slices.Contains(w.Workflows, c.Workflow) {
		return chat.Receipt{}, reject("workflow", errors.New("workflow is not permitted"), reviewSelection)
	}
	project, err := s.workspaces.LaunchProject(ctx, w.PhysicalCWD)
	if err != nil {
		return chat.Receipt{}, err
	}
	return s.executor.CreateChat(ctx, i, Create{
		Project:    project,
		WorktreeID: w.WorktreeID,
		Origin: delegation.Origin{
			Initiator:    config.Orchestrator,
			CWD:          w.CWD,
			PhysicalCWD:  w.PhysicalCWD,
			GitCommonDir: project.GitCommonDir,
		},
		Configuration:  w.Configuration,
		Revision:       w.Revision,
		Workflow:       c.Workflow,
		LaunchOverride: mo.TupleToOption(c.Choice, c.Choice.Model != ""),
	})
}

// ConflictError reports the admission state against which a command was declined.
type ConflictError struct {
	Cause   error                 // Underlying error explaining why the command was declined.
	Field   string                // Command field implicated in the conflict.
	Current mo.Option[chat.State] // Current chat state observed during admission, when available.
}

// Error returns the underlying conflict cause message.
func (e ConflictError) Error() string { return e.Cause.Error() }

// Unwrap exposes the underlying conflict cause error.
func (e ConflictError) Unwrap() error { return e.Cause }
