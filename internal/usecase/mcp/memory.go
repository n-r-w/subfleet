package mcp

import (
	"context"

	"github.com/samber/lo"
	"github.com/samber/mo"
	"github.com/samber/mo/option"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// managedMemoryActor resolves the project policy for a verified managed binding.
func (s *Service) managedMemoryActor(
	ctx context.Context,
	binding delegation.ManagedBinding,
) (delegation.Identity, error) {
	if binding.Owner == "" {
		return delegation.Identity{}, memory.ErrScopeDenied
	}
	project, excluded, err := s.orchestrators.ResolveManagedRoot(ctx, binding.Owner)
	if err != nil {
		return delegation.Identity{}, err
	}
	actor := managedActor(binding)
	actor.ManagedRootID, actor.RootProjectKey, actor.RootProjectExcluded = mo.Some(binding.Owner), project, excluded
	return actor, nil
}

// memoryCaller admits only accepted delegated sessions or verified managed request bindings.
func (s *Service) memoryCaller(ctx context.Context, caller mcpcontroller.Caller) (CallerContext, error) {
	var actor delegation.Identity
	var err error
	switch {
	case caller.Credentials.SessionID.IsSome():
		actor, err = s.orchestrators.Identify(ctx, caller.Credentials.SessionID)
	case caller.Binding.IsSome():
		actor, err = s.managedMemoryActor(ctx, caller.Binding.OrEmpty())
	default:
		return CallerContext{}, memory.ErrScopeDenied
	}
	if err != nil {
		return CallerContext{}, err
	}
	scope := s.catalog.MemoryAccess(actor)
	if scope == memory.ScopeNone {
		return CallerContext{}, memory.ErrScopeDenied
	}
	root := actor.ManagedRootID.OrEmpty()
	return CallerContext{
		ConversationKey:     actor.SessionID.OrElse(root),
		RootID:              root,
		RootProjectKey:      actor.RootProjectKey,
		RootProjectExcluded: actor.RootProjectExcluded,
		MaxScope:            scope,
	}, nil
}

// Recall resolves live caller access before reading memory.
func (s *Service) Recall(
	ctx context.Context,
	caller mcpcontroller.Caller,
	request mcpcontroller.RecallRequest,
) (mcpcontroller.RecallResponse, error) {
	actor, err := s.memoryCaller(ctx, caller)
	if err != nil {
		return mcpcontroller.RecallResponse{}, err
	}
	value, err := s.memory.Recall(ctx, actor, RecallRequest(request))
	if err != nil {
		return mcpcontroller.RecallResponse{}, err
	}
	return mapRecallResponse(value), nil
}

// Get resolves live caller access before reading memory.
func (s *Service) Get(
	ctx context.Context,
	caller mcpcontroller.Caller,
	request mcpcontroller.GetRequest,
) (mcpcontroller.GetResponse, error) {
	actor, err := s.memoryCaller(ctx, caller)
	if err != nil {
		return mcpcontroller.GetResponse{}, err
	}
	value, err := s.memory.Get(ctx, actor, GetRequest(request))
	if err != nil {
		return mcpcontroller.GetResponse{}, err
	}
	return mapGetResponse(value), nil
}

// Scan resolves live caller access before reading memory.
func (s *Service) Scan(
	ctx context.Context,
	caller mcpcontroller.Caller,
	request mcpcontroller.ScanRequest,
) (mcpcontroller.ScanResponse, error) {
	actor, err := s.memoryCaller(ctx, caller)
	if err != nil {
		return mcpcontroller.ScanResponse{}, err
	}
	value, err := s.memory.Scan(ctx, actor, ScanRequest(request))
	if err != nil {
		return mcpcontroller.ScanResponse{}, err
	}
	return mapScanResponse(value), nil
}

// Sessions resolves live caller access before reading memory.
func (s *Service) Sessions(
	ctx context.Context,
	caller mcpcontroller.Caller,
	request mcpcontroller.SessionsRequest,
) (mcpcontroller.SessionsResponse, error) {
	actor, err := s.memoryCaller(ctx, caller)
	if err != nil {
		return mcpcontroller.SessionsResponse{}, err
	}
	value, err := s.memory.Sessions(ctx, actor, SessionsRequest(request))
	if err != nil {
		return mcpcontroller.SessionsResponse{}, err
	}
	return mapSessionsResponse(value), nil
}

// Sketch resolves live caller access before reading memory.
func (s *Service) Sketch(
	ctx context.Context,
	caller mcpcontroller.Caller,
	request mcpcontroller.SketchRequest,
) (mcpcontroller.SketchResponse, error) {
	actor, err := s.memoryCaller(ctx, caller)
	if err != nil {
		return mcpcontroller.SketchResponse{}, err
	}
	value, err := s.memory.Sketch(ctx, actor, SketchRequest(request))
	if err != nil {
		return mcpcontroller.SketchResponse{}, err
	}
	return mapSketchResponse(value), nil
}

// mapRecallResponse maps the RecallResponse to the controller contract.
func mapRecallResponse(value RecallResponse) mcpcontroller.RecallResponse {
	return mcpcontroller.RecallResponse{
		Mode:    value.Mode,
		Total:   value.Total,
		HasMore: value.HasMore,
		Hits:    lo.Map(value.Hits, mapRecallHit),
	}
}

// mapRecallHit maps the RecallHit to the controller contract.
func mapRecallHit(value RecallHit, _ int) mcpcontroller.RecallHit {
	return mcpcontroller.RecallHit{
		TargetID:      value.TargetID,
		Title:         value.Title,
		Role:          value.Role,
		Archived:      value.Archived,
		BlockType:     value.BlockType,
		Turn:          value.Turn,
		Timestamp:     value.Timestamp,
		Snippet:       value.Snippet,
		ContextBefore: value.ContextBefore,
		ContextAfter:  value.ContextAfter,
	}
}

// mapSubagentRef maps the SubagentRef to the controller contract.
func mapSubagentRef(value SubagentRef) mcpcontroller.SubagentRef {
	return mcpcontroller.SubagentRef{
		TargetID:  value.TargetID,
		SessionID: value.SessionID,
	}
}

// mapGetResponse maps the GetResponse to the controller contract.
func mapGetResponse(value GetResponse) mcpcontroller.GetResponse {
	return mcpcontroller.GetResponse{
		TargetID:   value.TargetID,
		Title:      value.Title,
		Role:       value.Role,
		TotalTurns: value.TotalTurns,
		Turns:      lo.Map(value.Turns, mapGetTurn),
		Truncated:  value.Truncated,
		NextCursor: value.NextCursor,
	}
}

// mapGetTurn maps the GetTurn to the controller contract.
func mapGetTurn(value GetTurn, _ int) mcpcontroller.GetTurn {
	return mcpcontroller.GetTurn{
		Turn:      value.Turn,
		Timestamp: value.Timestamp,
		Blocks:    lo.Map(value.Blocks, mapGetBlock),
	}
}

// mapGetBlock maps the GetBlock to the controller contract.
func mapGetBlock(value GetBlock, _ int) mcpcontroller.GetBlock {
	return mcpcontroller.GetBlock{
		BlockType:   value.BlockType,
		Text:        value.Text,
		SubagentRef: option.Map(mapSubagentRef)(value.SubagentRef),
	}
}

// mapScanResponse maps the ScanResponse to the controller contract.
func mapScanResponse(value ScanResponse) mcpcontroller.ScanResponse {
	return mcpcontroller.ScanResponse{
		TargetID:     value.TargetID,
		TotalMatches: value.TotalMatches,
		Truncated:    value.Truncated,
		Hits:         lo.Map(value.Hits, mapScanHit),
	}
}

// mapScanHit maps the ScanHit to the controller contract.
func mapScanHit(value ScanHit, _ int) mcpcontroller.ScanHit {
	return mcpcontroller.ScanHit{
		Turn:      value.Turn,
		BlockType: value.BlockType,
		Timestamp: value.Timestamp,
		Snippet:   value.Snippet,
		GetFrom:   value.GetFrom,
		GetTo:     value.GetTo,
	}
}

// mapSessionsResponse maps the SessionsResponse to the controller contract.
func mapSessionsResponse(value SessionsResponse) mcpcontroller.SessionsResponse {
	return mcpcontroller.SessionsResponse{
		Total:    value.Total,
		HasMore:  value.HasMore,
		Sessions: lo.Map(value.Sessions, mapSessionEntry),
	}
}

// mapSessionEntry maps the SessionEntry to the controller contract.
func mapSessionEntry(value SessionEntry, _ int) mcpcontroller.SessionEntry {
	return mcpcontroller.SessionEntry{
		TargetID:      value.TargetID,
		Title:         value.Title,
		OpeningPrompt: value.OpeningPrompt,
		Project:       value.Project,
		WorkStage:     value.WorkStage,
		Archived:      value.Archived,
		CreatedAt:     value.CreatedAt,
		UpdatedAt:     value.UpdatedAt,
		Turns:         value.Turns,
		Subagents:     lo.Map(value.Subagents, mapSessionChild),
	}
}

// mapSessionChild maps the SessionChild to the controller contract.
func mapSessionChild(value SessionChild, _ int) mcpcontroller.SessionChild {
	return mcpcontroller.SessionChild{
		Role:          value.Role,
		SessionID:     value.SessionID,
		TargetID:      value.TargetID,
		OpeningPrompt: value.OpeningPrompt,
		Outcome:       value.Outcome,
	}
}

// mapSketchResponse maps the SketchResponse to the controller contract.
func mapSketchResponse(value SketchResponse) mcpcontroller.SketchResponse {
	return mcpcontroller.SketchResponse{
		TargetID:   value.TargetID,
		Title:      value.Title,
		TotalTurns: value.TotalTurns,
		Mode:       string(value.Mode),
		Entries:    lo.Map(value.Entries, mapSketchEntry),
	}
}

// mapSketchEntry maps the SketchEntry to the controller contract.
func mapSketchEntry(value SketchEntry, _ int) mcpcontroller.SketchEntry {
	return mcpcontroller.SketchEntry{
		Turn:      value.Turn,
		Timestamp: value.Timestamp,
		BlockType: value.BlockType,
		Excerpt:   value.Excerpt,
	}
}
