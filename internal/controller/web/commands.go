package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// mapChat projects optional managed chat state into its Web API view.
func mapChat(c mo.Option[chat.State], removed bool) *webapi.WebChat {
	state, ok := c.Get()
	if !ok {
		return nil
	}
	var by *string
	if state.Outcome.OrEmpty() == execution.Stopped {
		by = new(branch.User)
	}
	return &webapi.WebChat{
		ContextUsage:  mapContextUsage(state.ContextUsage),
		Usage:         mapSessionUsage(state.SessionUsage),
		StartupStatus: nil,
		StoppedBy:     by,
		Stopping:      new(state.Stopping),
		Controls:      mapControls(state, removed),
		Status:        state.Status,
		Epoch:         state.Epoch,
		Revision:      state.Version.Revision,
		AttemptId:     mo.EmptyableToOption(state.Version.AttemptID).ToPointer(),
		Delivery:      mo.EmptyableToOption(string(state.Delivery)).ToPointer(),
		Outcome:       mo.EmptyableToOption(webapi.WebSessionOutcome(state.Outcome.OrEmpty())).ToPointer(),
		Error:         mo.EmptyableToOption(state.Diagnostic).ToPointer(),
		CanSend:       !removed && state.CanSend(),
		CanOpen:       !removed && state.CanOpen(),
		LaunchFailed:  new(state.LaunchFailed),
	}
}

// mapReceipt converts a durable command receipt into the Web API payload.
func mapReceipt(r chat.Receipt) webapi.WebReceipt {
	var text *string
	var images *[]webapi.WebImage
	if r.Hydrated {
		// A hydrated saved version can explicitly clear the text or attachments. Initial commits use the draft.
		text, images = new(r.Text), new(mapImages(r.Images))
	} else {
		text, images = mo.EmptyableToOption(r.Text).ToPointer(), optionalImages(r.Images)
	}
	return webapi.WebReceipt{
		AdmissionCursor: mo.EmptyableToOption(r.AdmissionCursor).ToPointer(),
		PlacementCursor: mo.EmptyableToOption(r.PlacementCursor).ToPointer(),
		AcceptedAt:      acceptedTime(r.AcceptedAtMS).ToPointer(),
		Binding:         mapBinding(r.Binding),
		EditRevision:    r.EditRevision.ToPointer(),
		QueueRevision:   mo.EmptyableToOption(r.QueueRevision).ToPointer(),
		Members:         mapMembers(r.Members),
		Images:          images,
		ItemId:          mo.EmptyableToOption(r.ItemID).ToPointer(),
		Revision:        mo.EmptyableToOption(r.Revision).ToPointer(),
		RunId:           mo.EmptyableToOption(r.RunID).ToPointer(),
		Text:            text,
		OperationId:     r.OperationID,
		TaskId:          r.TaskID,
		Kind:            r.Kind,
		Epoch:           r.Epoch,
		AttemptId:       mo.EmptyableToOption(r.AttemptID).ToPointer(),
		Disposition:     r.Disposition,
		Delivery:        mo.EmptyableToOption(string(r.Delivery)).ToPointer(),
		Error:           mo.EmptyableToOption(r.Diagnostic).ToPointer(),
	}
}

// commandError maps a command failure to its Web API detail and HTTP status code.
func commandError(err error) (message webapi.WebCommandError, code int) {
	detail := webapi.WebCommandError{
		Error:    err.Error(),
		Field:    nil,
		Recovery: "",
		Current:  nil,
	}
	if errors.Is(err, branch.ErrFenced) || errors.Is(err, workspace.ErrWorktreeRemoved) ||
		errors.Is(err, workspace.ErrProjectDeleting) || errors.Is(err, workspace.ErrWorktreeBusy) ||
		errors.Is(err, workspace.ErrWorktreeNotFound) {
		return detail, http.StatusConflict
	}
	if errors.Is(err, chat.ErrArchived) {
		const restore = "Restore the chat before sending commands."
		detail.Recovery = restore
		return detail, http.StatusConflict
	}
	if e, ok := errors.AsType[CommandError](err); ok {
		detail.Field = mo.EmptyableToOption(e.Field).ToPointer()
		detail.Current = mapChat(e.Current, errors.Is(err, workspace.ErrWorktreeRemoved))
		detail.Recovery = e.Recovery
		if e.Conflict {
			return detail, http.StatusConflict
		}
		return detail, http.StatusBadRequest
	}
	return detail, http.StatusInternalServerError
}

// commandConflictJSON describes the generated command conflict union.
type commandConflictJSON[T any] interface {
	*T
	FromWebCommandError(webapi.WebCommandError) error
	FromWebWorkspaceError(webapi.WebWorkspaceError) error
}

// commandConflict keeps ordinary command recovery separate from checkout and project conflicts.
func commandConflict[T any, P commandConflictJSON[T]](err error, detail webapi.WebCommandError) (T, error) {
	var result T
	switch {
	case errors.Is(err, workspace.ErrWorktreeRemoved),
		errors.Is(err, workspace.ErrWorktreeNotFound),
		errors.Is(err, workspace.ErrProjectDeleting),
		errors.Is(err, workspace.ErrWorktreeBusy):
		problem, _ := workspaceProblem(err)
		encodeErr := P(&result).FromWebWorkspaceError(problem)
		return result, encodeErr
	default:
		encodeErr := P(&result).FromWebCommandError(detail)
		return result, encodeErr
	}
}

// mapWorkflowOptions projects structured workflow options onto the generated Web API list.
func mapWorkflowOptions(options []WorkflowOption) []webapi.WebWorkflowOption {
	return lo.Map(options, func(w WorkflowOption, _ int) webapi.WebWorkflowOption {
		return webapi.WebWorkflowOption{
			Id:          w.ID,
			Description: w.Description,
		}
	})
}

// mapLaunchOrchestrator projects one orchestrator's cached catalog and defaults onto its Web API model.
func mapLaunchOrchestrator(o LaunchOrchestrator) webapi.WebLaunchOrchestrator {
	return webapi.WebLaunchOrchestrator{
		Name:                o.Name,
		Models:              mapModelChoices(o.Catalog.Models, o.Catalog.Images),
		DefaultSelection:    mapSelection(o.DefaultSelection),
		ConfiguredSelection: mapSelection(o.ConfiguredSelection),
		CanRefreshModels:    o.CanRefreshModels,
		CatalogUpdatedAt:    o.CatalogUpdatedAt.ToPointer(),
	}
}

// GetLaunchOptions returns named choices, never executable configuration.
func (s *Service) GetLaunchOptions(
	ctx context.Context,
	_ webapi.GetLaunchOptionsRequestObject,
) (webapi.GetLaunchOptionsResponseObject, error) {
	v, err := s.workbench.LaunchOptions(ctx)
	if err != nil {
		d, _ := commandError(err)
		return webapi.GetLaunchOptions500JSONResponse(d), nil
	}
	orchestrators := lo.Map(v.Orchestrators, func(o LaunchOrchestrator, _ int) webapi.WebLaunchOrchestrator {
		return mapLaunchOrchestrator(o)
	})
	workflowOptions := mapWorkflowOptions(v.WorkflowOptions)
	return webapi.GetLaunchOptions200JSONResponse{
		Configurations:  v.Configurations,
		Orchestrators:   new(orchestrators),
		Directories:     v.Directories,
		Revision:        v.Revision,
		Workflows:       v.Workflows,
		WorkflowOptions: new(workflowOptions),
	}, nil
}

// GetWorkflowOptions returns permitted workflows and descriptions without directory scans or probes.
func (s *Service) GetWorkflowOptions(
	ctx context.Context,
	_ webapi.GetWorkflowOptionsRequestObject,
) (webapi.GetWorkflowOptionsResponseObject, error) {
	v, err := s.workbench.WorkflowOptions(ctx)
	if err != nil {
		d, _ := commandError(err)
		return webapi.GetWorkflowOptions500JSONResponse(d), nil
	}
	return webapi.GetWorkflowOptions200JSONResponse{
		Revision:  v.Revision,
		Workflows: mapWorkflowOptions(v.Workflows),
	}, nil
}

// RefreshOrchestratorModels probes one orchestrator's model catalog against a revision-fenced publication.
func (s *Service) RefreshOrchestratorModels(
	ctx context.Context,
	req webapi.RefreshOrchestratorModelsRequestObject,
) (webapi.RefreshOrchestratorModelsResponseObject, error) {
	v, err := s.workbench.RefreshOrchestrator(ctx, req.Configuration, req.Body.Revision)
	if err == nil {
		return webapi.RefreshOrchestratorModels200JSONResponse(mapLaunchOrchestrator(v)), nil
	}
	detail, status := commandError(err)
	if errors.Is(err, ErrUnknownOrchestrator) {
		return webapi.RefreshOrchestratorModels404JSONResponse(detail), nil
	}
	if _, upstream := errors.AsType[UpstreamError](err); upstream {
		return webapi.RefreshOrchestratorModels502JSONResponse(detail), nil
	}
	switch status {
	case http.StatusBadRequest:
		return webapi.RefreshOrchestratorModels400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RefreshOrchestratorModels409JSONResponse(detail), nil
	default:
		return webapi.RefreshOrchestratorModels500JSONResponse(detail), nil
	}
}

// RefreshTaskModels refreshes one managed chat's model catalog via live or stateless discovery.
func (s *Service) RefreshTaskModels(
	ctx context.Context,
	req webapi.RefreshTaskModelsRequestObject,
) (webapi.RefreshTaskModelsResponseObject, error) {
	state, canRefresh, err := s.workbench.RefreshChatModels(ctx, req.Id)
	if err == nil {
		mapped := mapChat(mo.Some(state), false)
		mapped.Controls.CanRefreshModels = new(canRefresh)
		return webapi.RefreshTaskModels200JSONResponse(*mapped), nil
	}
	detail, status := commandError(err)
	if errors.Is(err, ErrUnknownTask) {
		return webapi.RefreshTaskModels404JSONResponse(detail), nil
	}
	if _, upstream := errors.AsType[UpstreamError](err); upstream {
		return webapi.RefreshTaskModels502JSONResponse(detail), nil
	}
	switch status {
	case http.StatusBadRequest:
		return webapi.RefreshTaskModels400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RefreshTaskModels409JSONResponse(detail), nil
	default:
		return webapi.RefreshTaskModels500JSONResponse(detail), nil
	}
}

// ResolveWorkspace reviews a host directory without starting an assistant.
func (s *Service) ResolveWorkspace(
	ctx context.Context,
	req webapi.ResolveWorkspaceRequestObject,
) (webapi.ResolveWorkspaceResponseObject, error) {
	b := req.Body
	v, err := s.workbench.ResolveWorkspace(ctx, Workspace{
		CWD:           b.Cwd,
		Configuration: b.Configuration,
		Revision:      b.Revision,
		WorktreeID:    mo.PointerToOption(b.WorktreeId),
	})
	if err == nil {
		workflowOptions := mapWorkflowOptions(v.WorkflowOptions)
		return webapi.ResolveWorkspace200JSONResponse{
			Cwd:             v.CWD,
			Configuration:   v.Configuration,
			Revision:        v.Revision,
			WorktreeId:      v.WorktreeID.ToPointer(),
			PhysicalCwd:     v.PhysicalCWD,
			Workflows:       v.Workflows,
			WorkflowOptions: new(workflowOptions),
		}, nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.ResolveWorkspace400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.ResolveWorkspace409JSONResponse](err, detail)
	default:
		return webapi.ResolveWorkspace500JSONResponse(detail), nil
	}
}

// GetOperation reconciles a lost reply independently of task creation.
func (s *Service) GetOperation(
	ctx context.Context,
	req webapi.GetOperationRequestObject,
) (webapi.GetOperationResponseObject, error) {
	r, err := s.workbench.Operation(ctx, req.OperationId)
	if err == nil {
		return webapi.GetOperation200JSONResponse(mapReceipt(r)), nil
	}
	detail, _ := commandError(err)
	if errors.Is(err, ErrUnknownTask) {
		return webapi.GetOperation404JSONResponse(detail), nil
	}
	return webapi.GetOperation500JSONResponse(detail), nil
}

// CreateTask returns the durable command receipt, not a native acknowledgement.
func (s *Service) CreateTask(
	ctx context.Context,
	req webapi.CreateTaskRequestObject,
) (webapi.CreateTaskResponseObject, error) {
	b := req.Body
	if b.Workflow != nil && strings.TrimSpace(*b.Workflow) == "" {
		const recovery = "Choose a workflow or leave it unselected."
		return webapi.CreateTask400JSONResponse{
			Error:    "empty workflow selection",
			Field:    new("workflow"),
			Recovery: recovery,
			Current:  nil,
		}, nil
	}
	if b.Model != nil && strings.TrimSpace(*b.Model) == "" {
		const recovery = "Choose a model or leave it unselected."
		return webapi.CreateTask400JSONResponse{
			Error:    "empty model selection",
			Field:    new("model"),
			Recovery: recovery,
			Current:  nil,
		}, nil
	}
	if b.Thinking != nil && strings.TrimSpace(*b.Thinking) == "" {
		const recovery = "Choose a thinking level or leave it unselected."
		return webapi.CreateTask400JSONResponse{
			Error:    "empty thinking selection",
			Field:    new("thinking"),
			Recovery: recovery,
			Current:  nil,
		}, nil
	}
	if b.Thinking != nil && b.Model == nil {
		const recovery = "Choose a model alongside the thinking level."
		return webapi.CreateTask400JSONResponse{
			Error:    "thinking selection requires a model",
			Field:    new("thinking"),
			Recovery: recovery,
			Current:  nil,
		}, nil
	}
	cmd := taskCommand(chat.Create, b.OperationId, "", "")
	cmd.Workspace = Workspace{
		CWD:           b.Cwd,
		Configuration: b.Configuration,
		Revision:      b.Revision,
		WorktreeID:    mo.PointerToOption(b.WorktreeId),
	}
	cmd.PhysicalCWD = b.PhysicalCwd
	cmd.Workflow = lo.FromPtr(b.Workflow)
	cmd.Choice = chat.Selection{
		Model:    lo.FromPtr(b.Model),
		Thinking: lo.FromPtr(b.Thinking),
	}
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.CreateTask202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.CreateTask400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.CreateTask409JSONResponse](err, detail)
	default:
		return webapi.CreateTask500JSONResponse(detail), nil
	}
}

// taskCommand builds a base Command carrying only operation identity, target, and text.
func taskCommand(kind, id, target, text string) Command {
	var request chat.Request
	request.Text = text
	return Command{
		Kind:        kind,
		ID:          id,
		Target:      target,
		Request:     request,
		Workspace:   Workspace{},
		PhysicalCWD: "",
	}
}

// OpenTask returns the durable command receipt, not a native acknowledgement.
func (s *Service) OpenTask(
	ctx context.Context,
	req webapi.OpenTaskRequestObject,
) (webapi.OpenTaskResponseObject, error) {
	b := req.Body
	receipt, err := s.workbench.Execute(ctx, taskCommand(chat.Open, b.OperationId, req.Id, ""))
	if err == nil {
		return webapi.OpenTask202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.OpenTask400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.OpenTask409JSONResponse](err, detail)
	default:
		return webapi.OpenTask500JSONResponse(detail), nil
	}
}

// RenameTask returns the durable command receipt, not a native acknowledgement.
func (s *Service) RenameTask(
	ctx context.Context,
	req webapi.RenameTaskRequestObject,
) (webapi.RenameTaskResponseObject, error) {
	b := req.Body
	receipt, err := s.workbench.Execute(ctx, taskCommand(chat.Rename, b.OperationId, req.Id, b.Title))
	if err == nil {
		return webapi.RenameTask202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.RenameTask400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RenameTask409JSONResponse(detail), nil
	default:
		return webapi.RenameTask500JSONResponse(detail), nil
	}
}

// SendMessage returns the durable command receipt, not a native acknowledgement.
func (s *Service) SendMessage(
	ctx context.Context,
	req webapi.SendMessageRequestObject,
) (webapi.SendMessageResponseObject, error) {
	var b webapi.WebMessage
	if err := readMetadata(req.Body, &b); err != nil {
		return webapi.SendMessage400JSONResponse(uploadError(fieldMetadata, err)), nil
	}
	cmd := taskCommand(chat.Send, b.OperationId, req.Id, b.Text)
	cmd.Binding = promptBinding(b.Binding)
	cmd.Epoch = lo.FromPtr(b.Epoch)
	cmd.CapabilityRevision = lo.FromPtr(b.CapabilityRevision)
	if b.SteerAttempt != nil {
		cmd.Kind = chat.Steer
		cmd.AttemptID = *b.SteerAttempt
	}
	if b.Command != nil {
		cmd.Kind = chat.Native
		cmd.Command = *b.Command
		if b.SteerAttempt != nil || cmd.Command == "" {
			return webapi.SendMessage400JSONResponse{
				Error:    "invalid command intent",
				Field:    new("command"),
				Recovery: "Select one advertised command.",
				Current:  nil,
			}, nil
		}
	}
	if issue := cmd.readImages(req.Body, nil); issue != nil {
		return webapi.SendMessage400JSONResponse(*issue), nil
	}
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.SendMessage202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.SendMessage400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.SendMessage409JSONResponse](err, detail)
	default:
		return webapi.SendMessage500JSONResponse(detail), nil
	}
}
