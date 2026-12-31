package web

import (
	"context"
	"errors"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// SearchMemoryHistory searches history across an operator-selected scope.
func (s *Service) SearchMemoryHistory(
	ctx context.Context,
	req webapi.SearchMemoryHistoryRequestObject,
) (webapi.SearchMemoryHistoryResponseObject, error) {
	p := req.Params
	groups, groupErr := decodeGroupFilter(lo.FromPtr(p.Group))
	if groupErr != nil {
		//nolint:nilerr // Validation errors are returned in the generated HTTP response.
		return webapi.SearchMemoryHistory400JSONResponse{Error: groupErr.Error()}, nil
	}
	var scope memory.Scope
	if p.Scope == webapi.WebMemoryScopeGroups {
		if !groups.Active() {
			return webapi.SearchMemoryHistory400JSONResponse{Error: memory.ErrInvalidQuery.Error()}, nil
		}
		// Translate human-only groups scope to ScopeAll + GroupFilter without altering domain memory.Scope.
		scope = memory.ScopeAll
	} else {
		if groups.Active() {
			return webapi.SearchMemoryHistory400JSONResponse{Error: memory.ErrInvalidQuery.Error()}, nil
		}
		scope = webSearchScope(p.Scope)
	}
	if scope == memory.ScopeNone || p.Limit != nil && (*p.Limit < 1 || *p.Limit > 50) {
		return webapi.SearchMemoryHistory400JSONResponse{Error: memory.ErrInvalidQuery.Error()}, nil
	}
	out, err := s.memory.SearchHistory(ctx, SearchRequest{
		Query:            p.Q,
		Scope:            scope,
		TaskID:           mo.PointerToOption(p.TaskId),
		SessionID:        mo.PointerToOption(p.SessionId),
		ProjectKey:       mo.PointerToOption(p.ProjectKey),
		GroupFilter:      groups,
		IncludeArchived:  mo.PointerToOption(p.IncludeArchived),
		IncludeSubagents: mo.PointerToOption(p.IncludeSubagents),
		BlockKinds:       webBlockFilters(p.BlockKind),
		Period:           string(lo.FromPtr(p.Period)),
		Exact:            lo.FromPtr(p.Exact),
		Limit:            lo.FromPtr(p.Limit),
	})
	switch {
	case err == nil:
		return webapi.SearchMemoryHistory200JSONResponse{
			Mode:                    webapi.WebMemorySearchMode(out.Mode),
			DegradedReason:          out.DegradedReason.ToPointer(),
			ExcludedProjectsOmitted: out.ExcludedProjectsOmitted,
			Hits:                    lo.Map(out.Hits, memorySearchHit),
		}, nil
	case errors.Is(err, memory.ErrMemoryDisabled):
		return webapi.SearchMemoryHistory409JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, memory.ErrInvalidQuery), errors.Is(err, memory.ErrTargetNotFound):
		return webapi.SearchMemoryHistory400JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.SearchMemoryHistory500JSONResponse{Error: err.Error()}, nil
	}
}

// webSearchScope maps the operator's project scope to the durable workspace filter.
func webSearchScope(scope webapi.WebMemorySearchScope) memory.Scope {
	switch scope {
	case webapi.WebMemoryScopeCurrent:
		return memory.ScopeCurrent
	case webapi.WebMemoryScopeProject:
		return memory.ScopeWorkspace
	case webapi.WebMemoryScopeGroups, webapi.WebMemoryScopeAll:
		return memory.ScopeAll
	default:
		return memory.ScopeNone
	}
}

// webBlockFilters maps optional repeated block_kind query values while preserving omitted filters as nil.
func webBlockFilters(raw *[]webapi.WebMemoryBlockFilter) []memory.BlockFilter {
	if raw == nil {
		return nil
	}
	filters := make([]memory.BlockFilter, len(*raw))
	for i, value := range *raw {
		filters[i] = memory.BlockFilter(value)
	}
	return filters
}

// memoryEnabled reports whether the Web API can expose conversation references.
func (s *Service) memoryEnabled() bool {
	return s.memory != nil && s.memory.Enabled()
}

// memorySearchHit maps the display metadata and jump coordinates of a ranked or exact match.
func memorySearchHit(hit SearchHit, _ int) webapi.WebMemorySearchHit {
	return webapi.WebMemorySearchHit{
		MemoryRef:    hit.MemoryRef,
		Id:           hit.ID,
		TaskId:       hit.TaskID,
		SessionId:    hit.SessionID.ToPointer(),
		Title:        hit.Title,
		ProjectKey:   hit.ProjectKey,
		ProjectName:  hit.ProjectName,
		Role:         hit.Role.ToPointer(),
		Archived:     hit.Archived,
		BlockKind:    webapi.WebMemoryBlockKind(hit.BlockKind),
		TurnOrdinal:  hit.TurnOrdinal,
		AnchorCursor: hit.AnchorCursor,
		AnchorSlot:   hit.AnchorSlot,
		CreatedAt:    hit.CreatedAt,
		Snippet:      hit.Snippet,
		MatchRanges:  lo.Map(hit.MatchRanges, memoryMatchRange),
		SemanticOnly: hit.SemanticOnly,
	}
}

// memoryMatchRange preserves offsets in the snippet's UTF-16 coordinate space.
func memoryMatchRange(r MatchRange, _ int) webapi.WebMemoryMatchRange {
	return webapi.WebMemoryMatchRange{
		Start: r.Start,
		End:   r.End,
	}
}

// GetBlockReferences supplies the copy actions for one history row.
func (s *Service) GetBlockReferences(
	ctx context.Context,
	req webapi.GetBlockReferencesRequestObject,
) (webapi.GetBlockReferencesResponseObject, error) {
	p := req.Params
	refs, err := s.memory.BlockReferences(ctx, p.MemoryRef, p.AnchorCursor, int(p.AnchorSlot))
	switch {
	case err == nil:
		out := make(webapi.GetBlockReferences200JSONResponse, len(refs))
		for i, ref := range refs {
			out[i] = webapi.WebBlockReference{
				BlockKind: webapi.WebMemoryBlockKind(ref.Kind),
				MemoryRef: ref.Reference,
			}
		}
		return out, nil
	case errors.Is(err, memory.ErrInvalidQuery):
		return webapi.GetBlockReferences400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, memory.ErrTargetNotFound):
		return webapi.GetBlockReferences404JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, memory.ErrMemoryDisabled):
		return webapi.GetBlockReferences409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.GetBlockReferences500JSONResponse{Error: err.Error()}, nil
	}
}

// FindInConversation searches the local transcript of a single conversation.
func (s *Service) FindInConversation(
	ctx context.Context,
	req webapi.FindInConversationRequestObject,
) (webapi.FindInConversationResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 200) {
		return webapi.FindInConversation400JSONResponse{Error: memory.ErrInvalidQuery.Error()}, nil
	}
	out, err := s.memory.FindInConversation(ctx, FindRequest{
		TaskID:    mo.PointerToOption(p.TaskId),
		SessionID: mo.PointerToOption(p.SessionId),
		Query:     p.Q,
		Limit:     lo.FromPtr(p.Limit),
		Offset:    lo.FromPtr(p.Offset),
	})
	switch {
	case err == nil:
		return webapi.FindInConversation200JSONResponse{
			TotalEntries: out.TotalEntries,
			HasMore:      out.HasMore,
			Matches:      lo.Map(out.Matches, memoryFindMatch),
		}, nil
	case errors.Is(err, memory.ErrInvalidQuery):
		return webapi.FindInConversation400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, memory.ErrTargetNotFound):
		return webapi.FindInConversation404JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.FindInConversation500JSONResponse{Error: err.Error()}, nil
	}
}

// memoryFindMatch maps a matched display entry without expanding its transcript.
func memoryFindMatch(hit FindMatch, _ int) webapi.WebConversationFindMatch {
	return webapi.WebConversationFindMatch{
		AnchorCursor: hit.AnchorCursor,
		AnchorSlot:   hit.AnchorSlot,
		TurnOrdinal:  hit.TurnOrdinal,
		BlockKind:    webapi.WebMemoryBlockKind(hit.BlockKind),
		CreatedAt:    hit.CreatedAt,
		Snippet:      hit.Snippet,
		MatchRanges:  lo.Map(hit.MatchRanges, memoryMatchRange),
	}
}

// GetMemoryStatus reports memory availability and optional index diagnostics.
func (s *Service) GetMemoryStatus(
	ctx context.Context,
	req webapi.GetMemoryStatusRequestObject,
) (webapi.GetMemoryStatusResponseObject, error) {
	summary := lo.FromPtr(req.Params.Summary)
	status, err := s.memory.Status(ctx, summary, mo.PointerToOption(req.Params.ProjectKey))
	switch {
	case err == nil && summary:
		return webapi.GetMemoryStatus200JSONResponse(webapi.WebMemoryStatusResponse{
			Enabled:         status.Enabled,
			Embeddings:      nil,
			Reranker:        nil,
			InteractiveMode: nil,
			Index:           nil,
			Project:         nil,
		}), nil
	case err == nil:
		return webapi.GetMemoryStatus200JSONResponse(mapMemoryStatus(status)), nil
	default:
		return webapi.GetMemoryStatus500JSONResponse{Error: err.Error()}, nil
	}
}

// mapMemoryStatus preserves complete provider and index diagnostics for the operator.
func mapMemoryStatus(status StatusSnapshot) webapi.WebMemoryStatusResponse {
	index := status.Index
	var done, total *int
	if index.Rebuilding {
		done, total = new(index.RebuildDone), new(index.RebuildTotal)
	}
	var project *webapi.WebMemoryProjectStatus
	if value, ok := status.Project.Get(); ok {
		project = &webapi.WebMemoryProjectStatus{
			Excluded:           value.Excluded,
			IndexingQueued:     value.IndexingQueued,
			ChunksCount:        value.ChunksCount,
			ChatsCount:         value.ChatsCount,
			ArchivedChatsCount: value.ArchivedChatsCount,
		}
	}
	return webapi.WebMemoryStatusResponse{
		Enabled:         status.Enabled,
		InteractiveMode: new(webapi.WebMemoryInteractiveMode(status.InteractiveMode)),
		Embeddings:      new(mapMemoryProvider(status.Embeddings)),
		Reranker:        new(mapMemoryProvider(status.Reranker)),
		Index: &webapi.WebMemoryIndexStatus{
			ChunksTotal:          index.ChunksTotal,
			EmbeddingsPending:    index.EmbeddingsPending,
			Rebuilding:           index.Rebuilding,
			RebuildDone:          done,
			RebuildTotal:         total,
			RebuildEtaSeconds:    index.RebuildETASeconds.ToPointer(),
			EmbeddingsEtaSeconds: index.EmbeddingsETASeconds.ToPointer(),
			StorageError:         index.StorageError.ToPointer(),
		},
		Project: project,
	}
}

// mapMemoryProvider preserves a provider's health and optional diagnostic details.
func mapMemoryProvider(status ProviderStatus) webapi.WebMemoryProviderStatus {
	return webapi.WebMemoryProviderStatus{
		Status: webapi.WebMemoryProviderHealth(status.Status),
		Model:  status.Model.ToPointer(),
		Error:  status.Error.ToPointer(),
	}
}

// RebuildMemoryIndex requests a background rebuild of the derived index.
func (s *Service) RebuildMemoryIndex(
	ctx context.Context,
	_ webapi.RebuildMemoryIndexRequestObject,
) (webapi.RebuildMemoryIndexResponseObject, error) {
	err := s.memory.Rebuild(ctx)
	switch {
	case err == nil:
		return webapi.RebuildMemoryIndex202Response{}, nil
	case errors.Is(err, memory.ErrMemoryDisabled), errors.Is(err, memory.ErrRebuildInProgress):
		return webapi.RebuildMemoryIndex409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.RebuildMemoryIndex500JSONResponse{Error: err.Error()}, nil
	}
}
