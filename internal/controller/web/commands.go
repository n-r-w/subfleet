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
	var usage *webapi.WebContextUsage
	if u, known := state.ContextUsage.Get(); known {
		usage = &webapi.WebContextUsage{
			UsedTokens:  u.UsedTokens.ToPointer(),
			LimitTokens: u.LimitTokens,
		}
	}
	return &webapi.WebChat{
		ContextUsage:  usage,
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
	return webapi.GetLaunchOptions200JSONResponse{
		Configurations: v.Configurations,
		Directories:    v.Directories,
		Revision:       v.Revision,
		Workflows:      v.Workflows,
	}, nil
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
		return webapi.ResolveWorkspace200JSONResponse{
			Cwd:           v.CWD,
			Configuration: v.Configuration,
			Revision:      v.Revision,
			WorktreeId:    v.WorktreeID.ToPointer(),
			PhysicalCwd:   v.PhysicalCWD,
			Workflows:     v.Workflows,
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
	cmd := taskCommand(chat.Create, b.OperationId, "", "")
	cmd.Workspace = Workspace{
		CWD:           b.Cwd,
		Configuration: b.Configuration,
		Revision:      b.Revision,
		WorktreeID:    mo.PointerToOption(b.WorktreeId),
	}
	cmd.PhysicalCWD = b.PhysicalCwd
	cmd.Workflow = lo.FromPtr(b.Workflow)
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
