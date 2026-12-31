package web

import (
	"context"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// promptBinding converts an optional operator selection without inferring native syntax.
func promptBinding(b *webapi.WebPromptBinding) mo.Option[chat.PromptBinding] {
	if b == nil {
		return mo.None[chat.PromptBinding]()
	}
	return mo.Some(chat.PromptBinding{
		Token:              b.Token,
		Kind:               string(b.Kind),
		Epoch:              b.Epoch,
		CapabilityRevision: b.CapabilityRevision,
	})
}

// mapBinding retains the original guard for pending message edits.
func mapBinding(value mo.Option[chat.PromptBinding]) *webapi.WebPromptBinding {
	b, ok := value.Get()
	if !ok {
		return nil
	}
	return &webapi.WebPromptBinding{
		Token:              b.Token,
		Kind:               webapi.WebPromptBindingKind(b.Kind),
		Epoch:              b.Epoch,
		CapabilityRevision: b.CapabilityRevision,
	}
}

// mapSelection converts an optional model/thinking selection to its Web API pointer.
func mapSelection(value mo.Option[chat.Selection]) *webapi.WebSelection {
	v, ok := value.Get()
	if !ok {
		return nil
	}
	return &webapi.WebSelection{
		Model:    v.Model,
		Thinking: v.Thinking,
	}
}

// mapHoldNotice converts an optional pre-write queue hold notice to its Web API pointer.
func mapHoldNotice(value mo.Option[chat.HoldNotice]) *webapi.WebHoldNotice {
	v, ok := value.Get()
	if !ok {
		return nil
	}
	return &webapi.WebHoldNotice{
		Kind:      webapi.WebHoldNoticeKind(v.Kind),
		Reason:    v.Reason,
		Selection: mapSelection(v.Selection),
		ItemId:    v.ItemID,
	}
}

// mapModelChoices projects domain model choices and image support onto the generated Web API slice.
func mapModelChoices(models []chat.Model, images map[string]chat.ImageLimits) []webapi.WebModelChoice {
	out := make([]webapi.WebModelChoice, len(models))
	for i, m := range models {
		thinking := m.Thinking
		if thinking == nil {
			thinking = []string{}
		}
		out[i] = webapi.WebModelChoice{
			Model:     m.Name,
			Thinking:  thinking,
			Images:    images[m.Name].Supported,
			ModelOnly: new(m.ModelOnly),
		}
	}
	return out
}

// mapControls projects chat capabilities, revisions, and queued messages for the UI.
func mapControls(s chat.State, removed bool) *webapi.WebControls {
	c := s.Controls
	caps := c.Capabilities
	return &webapi.WebControls{
		EditItemId:          mo.EmptyableToOption(c.EditItemID).ToPointer(),
		Steering:            []webapi.WebSteeringItem{},
		SteeringTotal:       0,
		SteeringRevision:    c.SteeringRevision,
		HasMoreSteering:     false,
		Images:              imageLimits(s.ImageBudget(false)),
		SteerImages:         imageLimits(s.ImageBudget(true)),
		ActiveOperation:     mo.EmptyableToOption(s.Active.OrEmpty().ID).ToPointer(),
		Compact:             caps.Compact,
		CanCompact:          !removed && s.CanCompact(),
		Compacting:          mo.TupleToOption(true, s.Compacting()).ToPointer(),
		CanEditSettings:     new(!removed && s.CanEditSettings()),
		CanRefreshModels:    nil,
		CanQueue:            !removed && s.CanQueue(),
		CanResume:           !removed && s.CanResume(),
		CanSelectWorkflow:   !removed && s.CanSelectWorkflow(),
		CanSteer:            !removed && s.CanSteer(),
		CapabilityRevision:  caps.Revision,
		Steer:               caps.Steer,
		Pending:             c.Pending(),
		Paused:              c.Held(),
		Editing:             new(c.EditOwner != ""),
		Overflow:            mo.EmptyableToOption(s.Overflow()).ToPointer(),
		Provisional:         new(caps.Provisional),
		ConfiguredSelection: mapSelection(s.ConfiguredSelection),
		Hold:                mapHoldNotice(c.Hold),
		QueueRevision:       c.QueueRevision,
		SettingsRevision:    c.SettingsRevision,
		Effective:           mapSelection(caps.Effective),
		Desired:             mapSelection(c.Desired),
		Models:              mapModelChoices(caps.Models, caps.Images),
		Commands: lo.Map(caps.Commands, func(v chat.Command, _ int) webapi.WebNativeCommand {
			return webapi.WebNativeCommand{
				Name:        v.Name,
				Source:      v.Source,
				Description: v.Description,
				Kind:        webapi.WebNativeCommandKind(v.Kind),
			}
		}),
		Queue: lo.Map(s.Queue, func(v chat.Message, _ int) webapi.WebPendingMessage {
			return webapi.WebPendingMessage{
				OperationId: "",
				AcceptedAt:  nil,
				Images:      mapImages(v.Images),
				Binding:     mapBinding(v.Binding),
				Id:          v.ID,
				Text:        v.Text,
				Revision:    v.Revision,
			}
		}),
	}
}

// QueueMessage admits one versioned operator request.
func (s *Service) QueueMessage(
	ctx context.Context,
	req webapi.QueueMessageRequestObject,
) (webapi.QueueMessageResponseObject, error) {
	var b webapi.WebQueuedMessage
	if err := readMetadata(req.Body, &b); err != nil {
		return webapi.QueueMessage400JSONResponse(uploadError(fieldMetadata, err)), nil
	}
	cmd := taskCommand(chat.Queue, b.OperationId, req.Id, b.Text)
	cmd.Binding = promptBinding(b.Binding)
	if issue := cmd.readImages(req.Body, nil); issue != nil {
		return webapi.QueueMessage400JSONResponse(*issue), nil
	}
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.QueueMessage202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.QueueMessage400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.QueueMessage409JSONResponse](err, detail)
	default:
		return webapi.QueueMessage500JSONResponse(detail), nil
	}
}

// queueItemCommand builds a versioned Command targeting a single queued message.
func queueItemCommand(kind, operation, task, text string, item, revision int64) Command {
	cmd := taskCommand(kind, operation, task, text)
	cmd.ItemID = item
	cmd.Revision = revision
	return cmd
}

// EditQueuedMessage admits one versioned operator request.
func (s *Service) EditQueuedMessage(
	ctx context.Context,
	req webapi.EditQueuedMessageRequestObject,
) (webapi.EditQueuedMessageResponseObject, error) {
	var b webapi.WebEditMessage
	if err := readMetadata(req.Body, &b); err != nil {
		return webapi.EditQueuedMessage400JSONResponse(uploadError(fieldMetadata, err)), nil
	}
	cmd := queueItemCommand(chat.Edit, b.OperationId, req.Id, b.Text, req.Item, b.Revision)
	cmd.Binding = promptBinding(b.Binding)
	cmd.EditOwner = b.EditOwner
	if issue := cmd.readImages(req.Body, b.ImageIds); issue != nil {
		return webapi.EditQueuedMessage400JSONResponse(*issue), nil
	}
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.EditQueuedMessage202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.EditQueuedMessage400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.EditQueuedMessage409JSONResponse](err, detail)
	default:
		return webapi.EditQueuedMessage500JSONResponse(detail), nil
	}
}

// WithdrawMessage admits one versioned operator request.
func (s *Service) WithdrawMessage(
	ctx context.Context,
	req webapi.WithdrawMessageRequestObject,
) (webapi.WithdrawMessageResponseObject, error) {
	receipt, err := s.workbench.Execute(ctx, queueItemCommand(
		chat.Withdraw, req.Params.OperationId, req.Id, "", req.Item, req.Params.Revision,
	))
	if err == nil {
		return webapi.WithdrawMessage202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.WithdrawMessage400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.WithdrawMessage409JSONResponse(detail), nil
	default:
		return webapi.WithdrawMessage500JSONResponse(detail), nil
	}
}

// editGuard binds the tab's token to the versioned edit target.
func editGuard(kind, id string, b webapi.WebPauseQueue) Command {
	cmd := queueItemCommand(kind, b.OperationId, id, "", b.ItemId, b.Revision)
	cmd.EditOwner = b.EditOwner
	return cmd
}

// PauseQueue admits one versioned operator request.
func (s *Service) PauseQueue(
	ctx context.Context,
	req webapi.PauseQueueRequestObject,
) (webapi.PauseQueueResponseObject, error) {
	receipt, err := s.workbench.Execute(ctx, editGuard(chat.Pause, req.Id, *req.Body))
	if err == nil {
		return webapi.PauseQueue202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.PauseQueue400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.PauseQueue409JSONResponse(detail), nil
	default:
		return webapi.PauseQueue500JSONResponse(detail), nil
	}
}

// CancelEdit admits one versioned operator request.
func (s *Service) CancelEdit(
	ctx context.Context,
	req webapi.CancelEditRequestObject,
) (webapi.CancelEditResponseObject, error) {
	receipt, err := s.workbench.Execute(ctx, editGuard(chat.CancelEdit, req.Id, *req.Body))
	if err == nil {
		return webapi.CancelEdit202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.CancelEdit400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.CancelEdit409JSONResponse](err, detail)
	default:
		return webapi.CancelEdit500JSONResponse(detail), nil
	}
}

// ResumeQueue admits one versioned operator request.
func (s *Service) ResumeQueue(
	ctx context.Context,
	req webapi.ResumeQueueRequestObject,
) (webapi.ResumeQueueResponseObject, error) {
	b := req.Body
	cmd := taskCommand(chat.Resume, b.OperationId, req.Id, "")
	cmd.Revision = b.Revision
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.ResumeQueue202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.ResumeQueue400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.ResumeQueue409JSONResponse](err, detail)
	default:
		return webapi.ResumeQueue500JSONResponse(detail), nil
	}
}

// CompactTask admits native context compaction against the observed handle snapshot.
func (s *Service) CompactTask(
	ctx context.Context,
	req webapi.CompactTaskRequestObject,
) (webapi.CompactTaskResponseObject, error) {
	b := req.Body
	cmd := taskCommand(chat.Compact, b.OperationId, req.Id, "")
	cmd.Epoch = b.Epoch
	cmd.CapabilityRevision = b.CapabilityRevision
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.CompactTask202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.CompactTask400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.CompactTask409JSONResponse](err, detail)
	default:
		return webapi.CompactTask500JSONResponse(detail), nil
	}
}

// ChangeSettings admits one versioned operator request.
func (s *Service) ChangeSettings(
	ctx context.Context,
	req webapi.ChangeSettingsRequestObject,
) (webapi.ChangeSettingsResponseObject, error) {
	b := req.Body
	cmd := taskCommand(chat.Settings, b.OperationId, req.Id, "")
	cmd.Revision = b.Revision
	cmd.Epoch = b.Epoch
	cmd.CapabilityRevision = b.CapabilityRevision
	cmd.Choice = chat.Selection{
		Model:    b.Model,
		Thinking: b.Thinking,
	}
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.ChangeSettings202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.ChangeSettings400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.ChangeSettings409JSONResponse](err, detail)
	default:
		return webapi.ChangeSettings500JSONResponse(detail), nil
	}
}

// SelectWorkflow admits one versioned operator request.
func (s *Service) SelectWorkflow(
	ctx context.Context,
	req webapi.SelectWorkflowRequestObject,
) (webapi.SelectWorkflowResponseObject, error) {
	b := req.Body
	cmd := taskCommand(chat.Workflow, b.OperationId, req.Id, "")
	cmd.Workflow = b.Workflow
	cmd.CatalogRevision = b.CatalogRevision
	cmd.RunID = lo.FromPtr(b.RunId)
	cmd.Revision = lo.FromPtr(b.Revision)
	receipt, err := s.workbench.Execute(ctx, cmd)
	if err == nil {
		return webapi.SelectWorkflow202JSONResponse(mapReceipt(receipt)), nil
	}
	detail, status := commandError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.SelectWorkflow400JSONResponse(detail), nil
	case http.StatusConflict:
		return commandConflict[webapi.SelectWorkflow409JSONResponse](err, detail)
	default:
		return webapi.SelectWorkflow500JSONResponse(detail), nil
	}
}
